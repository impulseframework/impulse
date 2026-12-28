package drivertest

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-playground/errors/v5"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/auditlog"
	"github.com/impulseframework/impulse/httpio"
	"github.com/impulseframework/impulse/session/internal/dbtype"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/signin"
)

// A user's email address is held in two states, unverified and verified, and is unique
// among every address held; the mail links table holds the single-use links the
// library mails. These cases pin both on every backend, and the sign-in flow's
// acceptance of an invitation: consumed and granted in one transaction, the
// resolution's for an external identity, so the invitation is spent and what it names
// given together or neither is.

// mailLinkOpts compares mail links, nil and empty slices alike, leaving out the two
// times the database writes.
var mailLinkOpts = cmp.Options{cmpopts.EquateEmpty(), cmpopts.IgnoreFields(dbtype.MailLink{}, "CreatedAt", "ConsumedAt")}

// newMailLink is a link of kind to email that expires in an hour, its CreatedAt and
// ConsumedAt carrying values the insert must ignore.
func newMailLink(kind dbtype.MailLinkKind, email string, hash []byte) *dbtype.MailLink {
	ignored := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

	return &dbtype.MailLink{
		ID: impulse.Must(impulse.NewUUID()), TokenHash: hash, Kind: kind, Email: email,
		CreatedAt: ignored, ExpiresAt: time.Now().Add(time.Hour).Truncate(time.Microsecond), ConsumedAt: &ignored,
	}
}

// insertInvitation inserts an invitation to email, into tenant with roles.
func insertInvitation(ctx context.Context, t *testing.T, d AuthDriver, email, tenant string, roles []string, hash []byte) *dbtype.MailLink {
	t.Helper()

	link := newMailLink(dbtype.MailLinkInvitation, email, hash)
	link.TenantID, link.RoleNames = tenant, roles
	if err := d.InsertMailLink(ctx, link, nil); err != nil {
		t.Fatalf("InsertMailLink() error = %v", err)
	}

	return link
}

// invitationOf is the invitation a sign-in carries for link.
func invitationOf(link *dbtype.MailLink) *sessioninfo.Invitation {
	return &sessioninfo.Invitation{
		ID: link.ID, Email: link.Email, TenantID: link.TenantID, EveryTenant: link.EveryTenant, RoleNames: link.RoleNames, InvitedByUserID: link.InvitedByUserID,
		ExpiresAt: link.ExpiresAt, NewTenant: link.NewTenant,
	}
}

// testInvitationPlaceRoundTrip pins, on every backend, that an invitation's row keeps
// the place its roles are held in: one tenant, every tenant, or neither, which is the
// application's global surface. The acceptance gives each role in that place and
// nowhere else, so a backend that dropped the mark for every tenant would turn such an
// invitation into one for the global surface. Every other kind of link reads false.
func testInvitationPlaceRoundTrip(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true})

	inTenant := insertInvitation(ctx, t, in.Driver, "alex@lakeside.edu", "lakeside", []string{"Teacher"}, tokenHash(1))
	everyTenant := newMailLink(dbtype.MailLinkInvitation, "sam@lakeside.edu", tokenHash(2))
	everyTenant.EveryTenant, everyTenant.RoleNames = true, []string{"Reader"}
	if err := in.Driver.InsertMailLink(ctx, everyTenant, nil); err != nil {
		t.Fatalf("InsertMailLink() error = %v", err)
	}
	global := insertInvitation(ctx, t, in.Driver, "pat@lakeside.edu", "", []string{"Reader"}, tokenHash(3))
	signUp := newMailLink(dbtype.MailLinkSignUp, "lee@lakeside.edu", tokenHash(4))
	if err := in.Driver.InsertMailLink(ctx, signUp, nil); err != nil {
		t.Fatalf("InsertMailLink() error = %v", err)
	}

	places := []struct {
		link        *dbtype.MailLink
		tenantID    string
		everyTenant bool
	}{
		{link: inTenant, tenantID: "lakeside"},
		{link: everyTenant, everyTenant: true},
		{link: global},
		{link: signUp},
	}
	for _, tt := range places {
		got, err := in.Driver.MailLinkByToken(ctx, tt.link.TokenHash, time.Now())
		if err != nil {
			t.Fatalf("MailLinkByToken(%s) error = %v", tt.link.Email, err)
		}
		if got.TenantID != tt.tenantID || got.EveryTenant != tt.everyTenant {
			t.Errorf("MailLinkByToken(%s) holds its roles in tenant %q, every tenant %t; want tenant %q, every tenant %t", tt.link.Email, got.TenantID, got.EveryTenant, tt.tenantID, tt.everyTenant)
		}
	}

	live, err := in.Driver.LiveMailLinks(ctx, dbtype.MailLinkInvitation, time.Now())
	if err != nil {
		t.Fatalf("LiveMailLinks() error = %v", err)
	}
	if diff := cmp.Diff([]*dbtype.MailLink{inTenant, everyTenant, global}, live, mailLinkOpts); diff != "" {
		t.Errorf("LiveMailLinks() mismatch (-want +got):\n%s", diff)
	}
}

// acceptances records what the invitation acceptor was handed, the way an application
// gives a role: the acceptor runs inside the transaction that consumes the invitation
// and writes through it, so its row is committed with the consumption or not at all,
// and what it knows in memory (an application's permission engine) it is told once the
// transaction has committed.
type acceptances struct {
	mu  sync.Mutex
	got map[string]string
}

func newAcceptances() *acceptances {
	return &acceptances{got: map[string]string{}}
}

// hook is the acceptor: it writes who accepted what to HookRecords under
// accepted:<address>, through the transaction it is handed, and asks to have the same
// recorded in memory once that transaction has committed.
func (a *acceptances) hook(ctx context.Context, tx HookTx, userID impulse.UUID, username string, inv *sessioninfo.Invitation) (func(ctx context.Context), error) {
	key, value := "accepted:"+inv.Email, userID.String()+" "+username+" "+inv.TenantID+" "+strings.Join(inv.RoleNames, ",")
	if err := tx.Record(ctx, key, value); err != nil {
		return nil, errors.Wrap(err, "HookTx.Record()")
	}

	return func(context.Context) {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.got[key] = value
	}, nil
}

// recorded answers what the acceptor was handed under key.
func (a *acceptances) recorded(key string) (value string, found bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	value, found = a.got[key]

	return value, found
}

// assertAccepted fails unless the acceptor was handed key=want.
func assertAccepted(t *testing.T, a *acceptances, key, want string) {
	t.Helper()

	got, found := a.recorded(key)
	if !found || got != want {
		t.Errorf("acceptances[%q] = %q (found %v), want %q", key, got, found, want)
	}
}

// mustUser reads a user by id.
func mustUser(ctx context.Context, t *testing.T, d AuthDriver, id impulse.UUID) *dbtype.SessionUser {
	t.Helper()

	user, err := d.User(ctx, id)
	if err != nil {
		t.Fatalf("User() error = %v", err)
	}

	return user
}

// assertEmail fails unless user holds email in the verified state wanted; a nil email
// means none.
func assertEmail(t *testing.T, what string, user *dbtype.SessionUser, email *string, verified bool) {
	t.Helper()

	switch {
	case email == nil && user.Email != nil:
		t.Errorf("%s: Email = %q, want none", what, *user.Email)
	case email != nil && (user.Email == nil || *user.Email != *email):
		t.Errorf("%s: Email = %v, want %q", what, user.Email, *email)
	}
	if got := user.EmailVerifiedAt != nil; got != verified {
		t.Errorf("%s: EmailVerifiedAt = %v, want verified %v", what, user.EmailVerifiedAt, verified)
	}
}

func testUserEmail(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true})

	// An operator creates a user with an address: stored as given, unverified, and
	// found without regard to case.
	pat, err := in.Driver.CreateUser(ctx, &dbtype.InsertSessionUser{Username: "pat", Email: strPtr("Pat.Lee@Lakeside.edu")}, nil)
	if err != nil {
		t.Fatalf("CreateUser() with an address error = %v", err)
	}
	assertEmail(t, "CreateUser()", pat, strPtr("Pat.Lee@Lakeside.edu"), false)
	if found, err := in.Driver.UserByEmail(ctx, "pat.lee@lakeside.edu"); err != nil || found.ID != pat.ID {
		t.Errorf("UserByEmail() = %v, %v; want pat", found, err)
	}
	if _, err := in.Driver.UserByEmail(ctx, "nobody@lakeside.edu"); !httpio.HasNotFound(err) {
		t.Errorf("UserByEmail() of an address nobody holds error = %v, want NotFound", err)
	}

	// The address is unique among every address held, verified or not, whatever the
	// case; a verified mark needs an address.
	if _, err := in.Driver.CreateUser(ctx, &dbtype.InsertSessionUser{Username: "alex", Email: strPtr("PAT.LEE@lakeside.edu")}, nil); !httpio.HasConflict(err) {
		t.Errorf("CreateUser() with an address another user holds error = %v, want Conflict", err)
	}
	if _, err := in.Driver.CreateUser(ctx, &dbtype.InsertSessionUser{Username: "alex", EmailVerified: true}, nil); !httpio.HasBadRequest(err) {
		t.Errorf("CreateUser() with a verified mark and no address error = %v, want BadRequest", err)
	}
	alex := createUser(ctx, t, in.Driver, "alex")
	assertEmail(t, "CreateUser() without an address", alex, nil, false)

	// An entry by hand reserves an address, unverified; one another user holds is
	// refused; nil takes it off; an unknown user is NotFound.
	if err := in.Driver.SetUserEmail(ctx, alex.ID, strPtr("alex@lakeside.edu"), nil); err != nil {
		t.Fatalf("SetUserEmail() error = %v", err)
	}
	assertEmail(t, "User() after SetUserEmail()", mustUser(ctx, t, in.Driver, alex.ID), strPtr("alex@lakeside.edu"), false)
	if err := in.Driver.SetUserEmail(ctx, alex.ID, strPtr("pat.lee@lakeside.edu"), nil); !httpio.HasConflict(err) {
		t.Errorf("SetUserEmail() to an address another user holds error = %v, want Conflict", err)
	}
	if err := in.Driver.SetUserEmail(ctx, alex.ID, nil, nil); err != nil {
		t.Fatalf("SetUserEmail(nil) error = %v", err)
	}
	assertEmail(t, "User() after SetUserEmail(nil)", mustUser(ctx, t, in.Driver, alex.ID), nil, false)
	if err := in.Driver.SetUserEmail(ctx, impulse.Must(impulse.NewUUID()), strPtr("x@lakeside.edu"), nil); !httpio.HasNotFound(err) {
		t.Errorf("SetUserEmail() of an unknown user error = %v, want NotFound", err)
	}

	// A sign-up creates the user with the address verified, at the database's time, and
	// the list reads the columns.
	w := startWindow(h.ClockLead)
	sam, err := in.Driver.CreateUser(ctx, &dbtype.InsertSessionUser{Username: "sam", Email: strPtr("sam@lakeside.edu"), EmailVerified: true}, nil)
	w.done()
	if err != nil {
		t.Fatalf("CreateUser() with a verified address error = %v", err)
	}
	assertEmail(t, "CreateUser() verified", sam, strPtr("sam@lakeside.edu"), true)
	w.assertStamped(t, "CreateUser().EmailVerifiedAt", *sam.EmailVerifiedAt)
	users, err := in.Driver.Users(ctx)
	if err != nil || len(users) != 3 {
		t.Fatalf("Users() = %d users, %v; want 3", len(users), err)
	}
	for _, u := range users {
		if u.ID == sam.ID {
			assertEmail(t, "Users()[sam]", u, strPtr("sam@lakeside.edu"), true)
		}
	}
}

func testUserEmailVerified(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true})
	pat := createUser(ctx, t, in.Driver, "pat")
	alex, err := in.Driver.CreateUser(ctx, &dbtype.InsertSessionUser{Username: "alex", Email: strPtr("alex@lakeside.edu")}, nil)
	if err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}

	// The person proved they read the address: written verified at the database's time.
	w := startWindow(h.ClockLead)
	if err := in.Driver.VerifyUserEmail(ctx, pat.ID, "pat@lakeside.edu"); err != nil {
		t.Fatalf("VerifyUserEmail() error = %v", err)
	}
	w.done()
	verified := mustUser(ctx, t, in.Driver, pat.ID)
	assertEmail(t, "User() after VerifyUserEmail()", verified, strPtr("pat@lakeside.edu"), true)
	w.assertStamped(t, "User().EmailVerifiedAt", *verified.EmailVerifiedAt)

	// A later verification replaces the address; the time moves.
	if err := in.Driver.VerifyUserEmail(ctx, pat.ID, "pat.lee@lakeside.edu"); err != nil {
		t.Fatalf("second VerifyUserEmail() error = %v", err)
	}
	replaced := mustUser(ctx, t, in.Driver, pat.ID)
	assertEmail(t, "User() after the second VerifyUserEmail()", replaced, strPtr("pat.lee@lakeside.edu"), true)
	if replaced.EmailVerifiedAt.Before(*verified.EmailVerifiedAt) {
		t.Errorf("EmailVerifiedAt = %v after the second verification, want no earlier than %v", *replaced.EmailVerifiedAt, *verified.EmailVerifiedAt)
	}

	// An address another user holds, even unverified, is refused; its holder verifies
	// it; an unknown user is NotFound.
	if err := in.Driver.VerifyUserEmail(ctx, pat.ID, "ALEX@lakeside.edu"); !httpio.HasConflict(err) {
		t.Errorf("VerifyUserEmail() of an address another user holds error = %v, want Conflict", err)
	}
	if err := in.Driver.VerifyUserEmail(ctx, alex.ID, "alex@lakeside.edu"); err != nil {
		t.Fatalf("VerifyUserEmail() of the user's own reserved address error = %v", err)
	}
	assertEmail(t, "User() after the holder verified", mustUser(ctx, t, in.Driver, alex.ID), strPtr("alex@lakeside.edu"), true)
	if err := in.Driver.VerifyUserEmail(ctx, impulse.Must(impulse.NewUUID()), "x@lakeside.edu"); !httpio.HasNotFound(err) {
		t.Errorf("VerifyUserEmail() of an unknown user error = %v, want NotFound", err)
	}

	// An entry by hand over a verified address leaves it unverified: the operator typed it.
	if err := in.Driver.SetUserEmail(ctx, alex.ID, strPtr("alex.new@lakeside.edu"), nil); err != nil {
		t.Fatalf("SetUserEmail() error = %v", err)
	}
	assertEmail(t, "User() after SetUserEmail() over a verified address", mustUser(ctx, t, in.Driver, alex.ID), strPtr("alex.new@lakeside.edu"), false)
}

func testClaimVerifiedEmail(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true})
	pat := createUser(ctx, t, in.Driver, "pat")
	alex, err := in.Driver.CreateUser(ctx, &dbtype.InsertSessionUser{Username: "alex", Email: strPtr("alex@lakeside.edu")}, nil)
	if err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}
	sam := createUser(ctx, t, in.Driver, "sam")

	// A user without an address takes the method's verified one.
	if claimed, err := in.Driver.ClaimVerifiedEmail(ctx, pat.ID, "pat@lakeside.edu", nil); err != nil || !claimed {
		t.Fatalf("ClaimVerifiedEmail() = %v, %v; want claimed", claimed, err)
	}
	assertEmail(t, "User() after the claim", mustUser(ctx, t, in.Driver, pat.ID), strPtr("pat@lakeside.edu"), true)

	// A verified address stays: another claim changes nothing.
	if claimed, err := in.Driver.ClaimVerifiedEmail(ctx, pat.ID, "other@lakeside.edu", nil); err != nil || claimed {
		t.Errorf("ClaimVerifiedEmail() over a verified address = %v, %v; want not claimed", claimed, err)
	}
	assertEmail(t, "User() after the second claim", mustUser(ctx, t, in.Driver, pat.ID), strPtr("pat@lakeside.edu"), true)

	// An address another user holds, even unverified, is never taken.
	if claimed, err := in.Driver.ClaimVerifiedEmail(ctx, sam.ID, "ALEX@lakeside.edu", nil); err != nil || claimed {
		t.Errorf("ClaimVerifiedEmail() of another user's address = %v, %v; want not claimed", claimed, err)
	}
	assertEmail(t, "User() of the claimer", mustUser(ctx, t, in.Driver, sam.ID), nil, false)
	assertEmail(t, "User() of the holder", mustUser(ctx, t, in.Driver, alex.ID), strPtr("alex@lakeside.edu"), false)

	// The holder's own unverified address is verified by the claim.
	if claimed, err := in.Driver.ClaimVerifiedEmail(ctx, alex.ID, "alex@lakeside.edu", nil); err != nil || !claimed {
		t.Errorf("ClaimVerifiedEmail() of the user's own reserved address = %v, %v; want claimed", claimed, err)
	}
	assertEmail(t, "User() after the holder's claim", mustUser(ctx, t, in.Driver, alex.ID), strPtr("alex@lakeside.edu"), true)
	if claimed, err := in.Driver.ClaimVerifiedEmail(ctx, impulse.Must(impulse.NewUUID()), "x@lakeside.edu", nil); err != nil || claimed {
		t.Errorf("ClaimVerifiedEmail() of an unknown user = %v, %v; want not claimed and no error", claimed, err)
	}
}

func testUsernameIsEmail(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, AuthUsernameIsEmail, AuthConfig{Auth: true})

	// The address is the username, derived by the database, unverified until proven.
	pat := createUser(ctx, t, in.Driver, "Pat@lakeside.edu")
	assertEmail(t, "CreateUser()", pat, strPtr("Pat@lakeside.edu"), false)
	if found, err := in.Driver.UserByEmail(ctx, "pat@LAKESIDE.edu"); err != nil || found.ID != pat.ID {
		t.Errorf("UserByEmail() = %v, %v; want pat", found, err)
	}
	if _, err := in.Driver.CreateUser(ctx, &dbtype.InsertSessionUser{Username: "alex@lakeside.edu", Email: strPtr("other@lakeside.edu")}, nil); !httpio.HasBadRequest(err) {
		t.Errorf("CreateUser() with an address that is not the username error = %v, want BadRequest", err)
	}
	alex, err := in.Driver.CreateUser(ctx, &dbtype.InsertSessionUser{Username: "alex@lakeside.edu", Email: strPtr("ALEX@lakeside.edu"), EmailVerified: true}, nil)
	if err != nil {
		t.Fatalf("CreateUser() with the username as the address error = %v", err)
	}
	assertEmail(t, "CreateUser() verified", alex, strPtr("alex@lakeside.edu"), true)

	// A rename and an entry by hand are refused: the address changes through a link.
	if err := in.Driver.SetUserUsername(ctx, pat.ID, "patricia@lakeside.edu", nil); !httpio.HasConflict(err) {
		t.Errorf("SetUserUsername() error = %v, want Conflict", err)
	}
	if err := in.Driver.SetUserEmail(ctx, pat.ID, strPtr("patricia@lakeside.edu"), nil); !httpio.HasConflict(err) {
		t.Errorf("SetUserEmail() error = %v, want Conflict", err)
	}

	// A verified address renames the user, with its live sessions, at the database's time.
	sessionID, err := in.Driver.InsertSession(ctx, newInsertSession(pat.Username), &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonLogin, Username: pat.Username, UserID: pat.ID})
	if err != nil {
		t.Fatalf("InsertSession() error = %v", err)
	}
	w := startWindow(h.ClockLead)
	if err := in.Driver.VerifyUserEmail(ctx, pat.ID, "patricia@lakeside.edu"); err != nil {
		t.Fatalf("VerifyUserEmail() error = %v", err)
	}
	w.done()
	renamed := mustUser(ctx, t, in.Driver, pat.ID)
	if renamed.Username != "patricia@lakeside.edu" {
		t.Errorf("User().Username = %q after the verification, want the address", renamed.Username)
	}
	assertEmail(t, "User() after the verification", renamed, strPtr("patricia@lakeside.edu"), true)
	w.assertStamped(t, "User().EmailVerifiedAt", *renamed.EmailVerifiedAt)
	if sess := mustSession(ctx, t, in.Driver, sessionID); sess.Username != "patricia@lakeside.edu" {
		t.Errorf("Session().Username = %q after the verification, want the new name", sess.Username)
	}
	if err := in.Driver.VerifyUserEmail(ctx, pat.ID, "alex@lakeside.edu"); !httpio.HasConflict(err) {
		t.Errorf("VerifyUserEmail() of another user's address error = %v, want Conflict", err)
	}

	// A method's verified address is claimed only when it is the username.
	sam := createUser(ctx, t, in.Driver, "sam@lakeside.edu")
	if claimed, err := in.Driver.ClaimVerifiedEmail(ctx, sam.ID, "other@lakeside.edu", nil); err != nil || claimed {
		t.Errorf("ClaimVerifiedEmail() of an address that is not the username = %v, %v; want not claimed", claimed, err)
	}
	// The claim writes only that the address is confirmed, so the account keeps its own
	// spelling, and the claim's row says the address confirmed, not changed, whatever the
	// case the method spelled it in.
	vouched := accountRow(auditlog.ActAddressChanged, sam)
	vouched.NewValue = "SAM@lakeside.edu"
	if claimed, err := in.Driver.ClaimVerifiedEmail(ctx, sam.ID, "SAM@lakeside.edu", vouched); err != nil || !claimed {
		t.Errorf("ClaimVerifiedEmail() of the username = %v, %v; want claimed", claimed, err)
	}
	assertEmail(t, "User() after the claim", mustUser(ctx, t, in.Driver, sam.ID), strPtr("sam@lakeside.edu"), true)
	confirmed := *vouched
	confirmed.OldValue, confirmed.NewValue = "sam@lakeside.edu", "sam@lakeside.edu"
	wantAuditRows(ctx, t, h, in, "ClaimVerifiedEmail() of the username spelled otherwise", &confirmed)
}

func testMailLinkRoundTrip(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true})
	user := createUser(ctx, t, in.Driver, "pat@lakeside.edu")
	inviter := createUser(ctx, t, in.Driver, "admin@lakeside.edu")

	invitation := newMailLink(dbtype.MailLinkInvitation, "new@lakeside.edu", tokenHash(1))
	invitation.TenantID, invitation.RoleNames, invitation.InvitedByUserID = "lakeside", []string{"Teacher", "Coach"}, impulse.NullUUIDFromUUID(inviter.ID)
	invitation.Name = "Noor Haddad"
	verification := newMailLink(dbtype.MailLinkVerification, "pat.lee@lakeside.edu", tokenHash(2))
	verification.UserID = impulse.NullUUIDFromUUID(user.ID)
	signUp := newMailLink(dbtype.MailLinkSignUp, "someone@example.com", tokenHash(3))
	firstPassword := newMailLink(dbtype.MailLinkFirstPassword, "pat@lakeside.edu", tokenHash(5))
	firstPassword.UserID = impulse.NullUUIDFromUUID(user.ID)
	passwordReset := newMailLink(dbtype.MailLinkPasswordReset, "pat@lakeside.edu", tokenHash(6))
	passwordReset.UserID = impulse.NullUUIDFromUUID(user.ID)
	addressChange := newMailLink(dbtype.MailLinkAddressChange, "pat.new@lakeside.edu", tokenHash(7))
	addressChange.UserID = impulse.NullUUIDFromUUID(user.ID)

	for _, tt := range []struct {
		name string
		link *dbtype.MailLink
	}{
		{name: "an invitation with its tenant, roles, sender and the person's name", link: invitation},
		{name: "a verification of an address for a user", link: verification},
		{name: "a sign-up", link: signUp},
		{name: "the code of a first password for a user", link: firstPassword},
		{name: "a password reset for a user, at the address it was mailed to", link: passwordReset},
		{name: "an address an administrator asked to put on a user", link: addressChange},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := startWindow(h.ClockLead)
			if err := in.Driver.InsertMailLink(ctx, tt.link, nil); err != nil {
				t.Fatalf("InsertMailLink() error = %v", err)
			}
			w.done()

			got, err := in.Driver.MailLinkByToken(ctx, tt.link.TokenHash, time.Now())
			if err != nil {
				t.Fatalf("MailLinkByToken() error = %v", err)
			}
			if diff := cmp.Diff(tt.link, got, mailLinkOpts); diff != "" {
				t.Errorf("MailLinkByToken() mismatch (-want +got):\n%s", diff)
			}
			w.assertStamped(t, "MailLinkByToken().CreatedAt", got.CreatedAt)
			if got.ConsumedAt != nil {
				t.Errorf("MailLinkByToken().ConsumedAt = %v, want nil", got.ConsumedAt)
			}
		})
	}
	if _, err := in.Driver.MailLinkByToken(ctx, tokenHash(9), time.Now()); !httpio.HasNotFound(err) {
		t.Errorf("MailLinkByToken() of an unknown token error = %v, want NotFound", err)
	}
	if err := in.Driver.InsertMailLink(ctx, newMailLink("reminder", "x@lakeside.edu", tokenHash(4)), nil); err == nil {
		t.Error("InsertMailLink() of an unknown kind error = nil, want a refusal")
	}
}

func testMailLinkConsumedOnce(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true})
	first := insertInvitation(ctx, t, in.Driver, "first@lakeside.edu", "lakeside", nil, tokenHash(1))
	second := insertInvitation(ctx, t, in.Driver, "second@lakeside.edu", "", []string{"Admin"}, tokenHash(2))
	verification := newMailLink(dbtype.MailLinkVerification, "pat@lakeside.edu", tokenHash(3))
	verification.UserID = impulse.NullUUIDFromUUID(createUser(ctx, t, in.Driver, "pat").ID)
	if err := in.Driver.InsertMailLink(ctx, verification, nil); err != nil {
		t.Fatalf("InsertMailLink() error = %v", err)
	}

	// The live invitations are listed, oldest first, and no other kind.
	live, err := in.Driver.LiveMailLinks(ctx, dbtype.MailLinkInvitation, time.Now())
	if err != nil || len(live) != 2 || live[0].ID != first.ID || live[1].ID != second.ID {
		t.Fatalf("LiveMailLinks() = %v, %v; want the two invitations, oldest first", live, err)
	}

	// Consumed by token, once, at the database's time.
	w := startWindow(h.ClockLead)
	if err := in.Driver.ConsumeMailLink(ctx, first.TokenHash, time.Now()); err != nil {
		t.Fatalf("ConsumeMailLink() error = %v", err)
	}
	w.done()
	if consumedAt := h.MailLinkConsumedAt(ctx, t, in.Raw, first.TokenHash); consumedAt == nil {
		t.Error("ConsumedAt = nil after ConsumeMailLink(), want the database's time")
	} else {
		w.assertStamped(t, "ConsumedAt", *consumedAt)
	}
	if err := in.Driver.ConsumeMailLink(ctx, first.TokenHash, time.Now()); !httpio.HasNotFound(err) {
		t.Errorf("second ConsumeMailLink() error = %v, want NotFound: a link is consumed once", err)
	}
	if _, err := in.Driver.MailLinkByToken(ctx, first.TokenHash, time.Now()); !httpio.HasNotFound(err) {
		t.Errorf("MailLinkByToken() of a consumed link error = %v, want NotFound", err)
	}

	// Revoked by id, once.
	if err := in.Driver.RevokeMailLink(ctx, second.ID, time.Now(), nil); err != nil {
		t.Fatalf("RevokeMailLink() error = %v", err)
	}
	if err := in.Driver.RevokeMailLink(ctx, second.ID, time.Now(), nil); !httpio.HasNotFound(err) {
		t.Errorf("second RevokeMailLink() error = %v, want NotFound", err)
	}
	if err := in.Driver.RevokeMailLink(ctx, impulse.Must(impulse.NewUUID()), time.Now(), nil); !httpio.HasNotFound(err) {
		t.Errorf("RevokeMailLink() of an unknown id error = %v, want NotFound", err)
	}
	if live, err := in.Driver.LiveMailLinks(ctx, dbtype.MailLinkInvitation, time.Now()); err != nil || len(live) != 0 {
		t.Errorf("LiveMailLinks() after both ended = %v, %v; want none", live, err)
	}
	if live, err := in.Driver.LiveMailLinks(ctx, dbtype.MailLinkVerification, time.Now()); err != nil || len(live) != 1 {
		t.Errorf("LiveMailLinks() of verifications = %v, %v; want the one", live, err)
	}
}

func testMailLinkMailFailed(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true})
	unmailed := insertInvitation(ctx, t, in.Driver, "unmailed@lakeside.edu", "lakeside", nil, tokenHash(1))
	withdrawn := insertInvitation(ctx, t, in.Driver, "withdrawn@lakeside.edu", "lakeside", nil, tokenHash(2))
	followed := insertInvitation(ctx, t, in.Driver, "followed@lakeside.edu", "lakeside", nil, tokenHash(3))
	expired := insertInvitation(ctx, t, in.Driver, "expired@lakeside.edu", "lakeside", nil, tokenHash(4))

	// A standing link says nothing of its mail.
	if failedAt := h.MailLinkMailFailedAt(ctx, t, in.Raw, unmailed.TokenHash); failedAt != nil {
		t.Errorf("MailFailedAt of a standing link = %v, want nil", failedAt)
	}

	// The link whose message could not be mailed is ended and says so, in one write at
	// the database's time.
	w := startWindow(h.ClockLead)
	if err := in.Driver.FailMailLink(ctx, unmailed.ID, time.Now()); err != nil {
		t.Fatalf("FailMailLink() error = %v", err)
	}
	w.done()
	failedAt, consumedAt := h.MailLinkMailFailedAt(ctx, t, in.Raw, unmailed.TokenHash), h.MailLinkConsumedAt(ctx, t, in.Raw, unmailed.TokenHash)
	if failedAt == nil || consumedAt == nil {
		t.Fatalf("MailFailedAt, ConsumedAt after FailMailLink() = %v, %v; want the database's time in both", failedAt, consumedAt)
	}
	w.assertStamped(t, "MailFailedAt", *failedAt)
	if !failedAt.Equal(*consumedAt) {
		t.Errorf("MailFailedAt = %v and ConsumedAt = %v, want one time: one write stamps both", failedAt, consumedAt)
	}
	if _, err := in.Driver.MailLinkByToken(ctx, unmailed.TokenHash, time.Now()); !httpio.HasNotFound(err) {
		t.Errorf("MailLinkByToken() of a link that could not be mailed error = %v, want NotFound", err)
	}

	// Once: a link that ended is not ended again, and neither is one nobody stored or
	// one that has expired.
	if err := in.Driver.FailMailLink(ctx, unmailed.ID, time.Now()); !httpio.HasNotFound(err) {
		t.Errorf("second FailMailLink() error = %v, want NotFound", err)
	}
	if err := in.Driver.FailMailLink(ctx, impulse.Must(impulse.NewUUID()), time.Now()); !httpio.HasNotFound(err) {
		t.Errorf("FailMailLink() of an unknown id error = %v, want NotFound", err)
	}
	if err := in.Driver.FailMailLink(ctx, expired.ID, expired.ExpiresAt.Add(time.Second)); !httpio.HasNotFound(err) {
		t.Errorf("FailMailLink() after expiry error = %v, want NotFound", err)
	}

	// A link withdrawn by hand and one that was followed are consumed and say nothing
	// of their mail, and neither is marked afterwards.
	if err := in.Driver.RevokeMailLink(ctx, withdrawn.ID, time.Now(), nil); err != nil {
		t.Fatalf("RevokeMailLink() error = %v", err)
	}
	if err := in.Driver.ConsumeMailLink(ctx, followed.TokenHash, time.Now()); err != nil {
		t.Fatalf("ConsumeMailLink() error = %v", err)
	}
	for _, link := range []*dbtype.MailLink{withdrawn, followed, expired} {
		if err := in.Driver.FailMailLink(ctx, link.ID, time.Now().Add(365*24*time.Hour)); !httpio.HasNotFound(err) {
			t.Errorf("FailMailLink() of the link to %s, which is not live, error = %v, want NotFound", link.Email, err)
		}
		if failedAt := h.MailLinkMailFailedAt(ctx, t, in.Raw, link.TokenHash); failedAt != nil {
			t.Errorf("MailFailedAt of the link to %s = %v, want nil: its mail did not fail", link.Email, failedAt)
		}
	}
}

func testMailLinkWithdrawn(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true})
	withdrawn := insertInvitation(ctx, t, in.Driver, "withdrawn@lakeside.edu", "lakeside", nil, tokenHash(1))
	followed := insertInvitation(ctx, t, in.Driver, "followed@lakeside.edu", "lakeside", nil, tokenHash(2))
	unmailed := insertInvitation(ctx, t, in.Driver, "unmailed@lakeside.edu", "lakeside", nil, tokenHash(3))

	// A standing link says nothing of a withdrawal.
	if withdrawnAt := h.MailLinkWithdrawnAt(ctx, t, in.Raw, withdrawn.TokenHash); withdrawnAt != nil {
		t.Errorf("WithdrawnAt of a standing link = %v, want nil", withdrawnAt)
	}

	// The link taken back is consumed and marked withdrawn, in one write at the
	// database's time.
	w := startWindow(h.ClockLead)
	if err := in.Driver.RevokeMailLink(ctx, withdrawn.ID, time.Now(), nil); err != nil {
		t.Fatalf("RevokeMailLink() error = %v", err)
	}
	w.done()
	withdrawnAt, consumedAt := h.MailLinkWithdrawnAt(ctx, t, in.Raw, withdrawn.TokenHash), h.MailLinkConsumedAt(ctx, t, in.Raw, withdrawn.TokenHash)
	if withdrawnAt == nil || consumedAt == nil {
		t.Fatalf("WithdrawnAt, ConsumedAt after RevokeMailLink() = %v, %v; want the database's time in both", withdrawnAt, consumedAt)
	}
	w.assertStamped(t, "WithdrawnAt", *withdrawnAt)
	if !withdrawnAt.Equal(*consumedAt) {
		t.Errorf("WithdrawnAt = %v and ConsumedAt = %v, want one time: one write stamps both", withdrawnAt, consumedAt)
	}

	// Once: a second withdrawal is NotFound and moves neither time.
	if err := in.Driver.RevokeMailLink(ctx, withdrawn.ID, time.Now(), nil); !httpio.HasNotFound(err) {
		t.Errorf("second RevokeMailLink() error = %v, want NotFound", err)
	}
	if again := h.MailLinkWithdrawnAt(ctx, t, in.Raw, withdrawn.TokenHash); again == nil || !again.Equal(*withdrawnAt) {
		t.Errorf("WithdrawnAt after a second RevokeMailLink() = %v, want %v unchanged", again, withdrawnAt)
	}
	if again := h.MailLinkConsumedAt(ctx, t, in.Raw, withdrawn.TokenHash); again == nil || !again.Equal(*consumedAt) {
		t.Errorf("ConsumedAt after a second RevokeMailLink() = %v, want %v unchanged", again, consumedAt)
	}

	// A link that was followed and one whose message could not be mailed are ended and
	// say nothing of a withdrawal.
	if err := in.Driver.ConsumeMailLink(ctx, followed.TokenHash, time.Now()); err != nil {
		t.Fatalf("ConsumeMailLink() error = %v", err)
	}
	if err := in.Driver.FailMailLink(ctx, unmailed.ID, time.Now()); err != nil {
		t.Fatalf("FailMailLink() error = %v", err)
	}
	for _, link := range []*dbtype.MailLink{followed, unmailed} {
		if h.MailLinkConsumedAt(ctx, t, in.Raw, link.TokenHash) == nil {
			t.Errorf("ConsumedAt of the link to %s = nil, want the time it ended", link.Email)
		}
		if withdrawnAt := h.MailLinkWithdrawnAt(ctx, t, in.Raw, link.TokenHash); withdrawnAt != nil {
			t.Errorf("WithdrawnAt of the link to %s = %v, want nil: it was not taken back", link.Email, withdrawnAt)
		}
	}
}

func testMailLinkExpired(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true})
	link := insertInvitation(ctx, t, in.Driver, "pat@lakeside.edu", "lakeside", nil, tokenHash(1))
	later := link.ExpiresAt.Add(time.Second)

	if _, err := in.Driver.MailLinkByToken(ctx, link.TokenHash, later); !httpio.HasNotFound(err) {
		t.Errorf("MailLinkByToken() after expiry error = %v, want NotFound", err)
	}
	if err := in.Driver.ConsumeMailLink(ctx, link.TokenHash, later); !httpio.HasNotFound(err) {
		t.Errorf("ConsumeMailLink() after expiry error = %v, want NotFound", err)
	}
	if err := in.Driver.RevokeMailLink(ctx, link.ID, later, nil); !httpio.HasNotFound(err) {
		t.Errorf("RevokeMailLink() after expiry error = %v, want NotFound", err)
	}
	if live, err := in.Driver.LiveMailLinks(ctx, dbtype.MailLinkInvitation, later); err != nil || len(live) != 0 {
		t.Errorf("LiveMailLinks() after expiry = %v, %v; want none", live, err)
	}
	// The row is still live before its expiry.
	if _, err := in.Driver.MailLinkByToken(ctx, link.TokenHash, time.Now()); err != nil {
		t.Errorf("MailLinkByToken() before expiry error = %v", err)
	}
}

// testMailLinksByEmail pins the read of one address's live links of a kind: the address
// is matched with its ASCII capital letters folded and nothing else, so an address that
// differs by the Kelvin sign for its K is another address, and so is one stored with a
// space before it, which nothing trims; links of another kind are left out, and so are
// those that were withdrawn, used or have run out; the rest come oldest first.
func testMailLinksByEmail(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true})
	first := insertInvitation(ctx, t, in.Driver, "dana@example.com", "lakeside", []string{"Teacher"}, tokenHash(1))
	second := insertInvitation(ctx, t, in.Driver, "dana@example.com", "harbor", []string{"Reader"}, tokenHash(2))
	third := insertInvitation(ctx, t, in.Driver, "Dana@Example.COM", "", []string{"Admin"}, tokenHash(3))
	kim := insertInvitation(ctx, t, in.Driver, "kim@example.com", "lakeside", nil, tokenHash(4))
	kelvin := insertInvitation(ctx, t, in.Driver, "\u212aim@example.com", "lakeside", nil, tokenHash(5))
	spaced := insertInvitation(ctx, t, in.Driver, " pat@example.com", "lakeside", nil, tokenHash(10))
	verification := newMailLink(dbtype.MailLinkVerification, "dana@example.com", tokenHash(6))
	verification.UserID = impulse.NullUUIDFromUUID(createUser(ctx, t, in.Driver, "dana").ID)
	if err := in.Driver.InsertMailLink(ctx, verification, nil); err != nil {
		t.Fatalf("InsertMailLink() error = %v", err)
	}
	withdrawn := insertInvitation(ctx, t, in.Driver, "dana@example.com", "lakeside", nil, tokenHash(7))
	if err := in.Driver.RevokeMailLink(ctx, withdrawn.ID, time.Now(), nil); err != nil {
		t.Fatalf("RevokeMailLink() error = %v", err)
	}
	used := insertInvitation(ctx, t, in.Driver, "dana@example.com", "lakeside", nil, tokenHash(8))
	if err := in.Driver.ConsumeMailLink(ctx, used.TokenHash, time.Now()); err != nil {
		t.Fatalf("ConsumeMailLink() error = %v", err)
	}
	runOut := newMailLink(dbtype.MailLinkInvitation, "dana@example.com", tokenHash(9))
	runOut.TenantID, runOut.ExpiresAt = "lakeside", time.Now().Add(-time.Minute).Truncate(time.Microsecond)
	if err := in.Driver.InsertMailLink(ctx, runOut, nil); err != nil {
		t.Fatalf("InsertMailLink() error = %v", err)
	}

	for _, tt := range []struct {
		email string
		want  []*dbtype.MailLink
	}{
		{email: "dana@example.com", want: []*dbtype.MailLink{first, second, third}},
		{email: "DANA@example.Com", want: []*dbtype.MailLink{first, second, third}},
		{email: "kim@example.com", want: []*dbtype.MailLink{kim}},
		{email: "\u212aim@example.com", want: []*dbtype.MailLink{kelvin}},
		{email: "pat@example.com"},
		{email: " pat@example.com", want: []*dbtype.MailLink{spaced}},
		{email: "lee@example.com"},
	} {
		got, err := in.Driver.LiveMailLinksByEmail(ctx, dbtype.MailLinkInvitation, tt.email, time.Now())
		if err != nil {
			t.Fatalf("LiveMailLinksByEmail(%q) error = %v", tt.email, err)
		}
		if diff := cmp.Diff(tt.want, got, mailLinkOpts); diff != "" {
			t.Errorf("LiveMailLinksByEmail(%q) mismatch (-want +got):\n%s", tt.email, diff)
		}
	}
}

func testMailLinkCascade(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true})
	gone := createUser(ctx, t, in.Driver, "gone@lakeside.edu")
	verification := newMailLink(dbtype.MailLinkVerification, "gone.new@lakeside.edu", tokenHash(1))
	verification.UserID = impulse.NullUUIDFromUUID(gone.ID)
	if err := in.Driver.InsertMailLink(ctx, verification, nil); err != nil {
		t.Fatalf("InsertMailLink() error = %v", err)
	}
	invitation := insertInvitation(ctx, t, in.Driver, "other@lakeside.edu", "", nil, tokenHash(2))

	if err := in.Driver.DeleteUser(ctx, gone.ID, nil); err != nil {
		t.Fatalf("DeleteUser() error = %v", err)
	}
	if _, err := in.Driver.MailLinkByToken(ctx, verification.TokenHash, time.Now()); !httpio.HasNotFound(err) {
		t.Errorf("MailLinkByToken() of the deleted user's verification error = %v, want NotFound: the link goes with its user", err)
	}
	if _, err := in.Driver.MailLinkByToken(ctx, invitation.TokenHash, time.Now()); err != nil {
		t.Errorf("MailLinkByToken() of an invitation error = %v, want it kept: it belongs to no user", err)
	}
}

func testInvitationSignIn(ctx context.Context, t *testing.T, h *AuthHarness) {
	rec := newAcceptances()
	in := h.New(ctx, t, AuthWithAppTables, AuthConfig{Auth: true, Accounts: InviteOnly, Accept: rec.hook})

	// A stranger with an invitation is provisioned through a method that is invite only,
	// with the invitation's address verified, and the hook's grant is committed with the
	// user and the consumption.
	const name = "pat.lee@lakeside.edu"
	link := insertInvitation(ctx, t, in.Driver, name, "lakeside", []string{"Teacher"}, tokenHash(1))
	identity := entra("oid-pat", name)
	req := &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonLogin, Username: name, Identity: identity, Invitation: invitationOf(link)}
	err := signInRequest(ctx, in, req)
	assertProvisioned(ctx, t, in.Driver, err, req, identity, "tenant-1")
	if !req.Invitation.Accepted {
		t.Error("Invitation.Accepted = false after the sign-in, want accepted")
	}
	pat := mustUser(ctx, t, in.Driver, req.UserID)
	assertEmail(t, "the provisioned user", pat, strPtr(name), true)
	assertAccepted(t, rec, "accepted:"+name, pat.ID.String()+" "+name+" lakeside Teacher")
	assertRecorded(ctx, t, h, in.Raw, "accepted:"+name, pat.ID.String()+" "+name+" lakeside Teacher")
	if consumedAt := h.MailLinkConsumedAt(ctx, t, in.Raw, link.TokenHash); consumedAt == nil {
		t.Error("the invitation's ConsumedAt = nil after the sign-in, want consumed")
	}

	// An existing user signing in with an invitation to their directory address accepts
	// it too, and takes the address when they hold none. The request names no username,
	// as the Auth sends an external identity's: the grant is handed the linked user's.
	alex := createUser(ctx, t, in.Driver, "alex@lakeside.edu")
	alexIdentity := entra("oid-alex", "alex@lakeside.edu")
	mustLink(ctx, t, in.Driver, alex.ID, alexIdentity)
	alexLink := insertInvitation(ctx, t, in.Driver, "alex@lakeside.edu", "", []string{"Admin"}, tokenHash(2))
	alexReq := &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonLogin, Identity: alexIdentity, Invitation: invitationOf(alexLink)}
	if err := signInRequest(ctx, in, alexReq); err != nil {
		t.Fatalf("sign-in of a linked user with an invitation error = %v", err)
	}
	if !alexReq.Invitation.Accepted {
		t.Error("Invitation.Accepted = false for the linked user, want accepted")
	}
	assertEmail(t, "the linked user", mustUser(ctx, t, in.Driver, alex.ID), strPtr("alex@lakeside.edu"), true)
	assertAccepted(t, rec, "accepted:alex@lakeside.edu", alex.ID.String()+" alex@lakeside.edu  Admin")

	// An invitation to an address another user holds grants, but writes no address: the
	// directory names the invited address for the person (unverified, so the
	// provisioning is not refused for it) under a sign-in name of its own, and the row
	// is written without it.
	if _, err := in.Driver.CreateUser(ctx, &dbtype.InsertSessionUser{Username: "sam", Email: strPtr("taken@lakeside.edu")}, nil); err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}
	takenLink := insertInvitation(ctx, t, in.Driver, "taken@lakeside.edu", "lakeside", []string{"Coach"}, tokenHash(3))
	takenIdentity := &sessioninfo.Identity{
		Method: sessioninfo.MethodAzure, Connection: "tenant-1", Subject: "oid-taken", Email: "taken@lakeside.edu", SignInName: "taken@tenant-1.example",
	}
	takenReq := &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonLogin, Username: takenIdentity.SignInName, Identity: takenIdentity, Invitation: invitationOf(takenLink)}
	err = signInRequest(ctx, in, takenReq)
	assertProvisioned(ctx, t, in.Driver, err, takenReq, takenIdentity, "tenant-1")
	if !takenReq.Invitation.Accepted {
		t.Error("Invitation.Accepted = false when the address is held elsewhere, want accepted")
	}
	assertEmail(t, "the user provisioned by an invitation to a held address", mustUser(ctx, t, in.Driver, takenReq.UserID), nil, false)
	assertAccepted(t, rec, "accepted:taken@lakeside.edu", takenReq.UserID.String()+" taken@tenant-1.example lakeside Coach")
}

func testInvitationDead(ctx context.Context, t *testing.T, h *AuthHarness) {
	const name = "pat.lee@lakeside.edu"

	// Through an open method a person signs in whatever became of the invitation:
	// nothing is granted and no address written.
	rec := newAcceptances()
	member := h.New(ctx, t, AuthWithAppTables, AuthConfig{Auth: true, Accounts: Open, Accept: rec.hook})
	link := insertInvitation(ctx, t, member.Driver, name, "lakeside", []string{"Teacher"}, tokenHash(1))
	if err := member.Driver.ConsumeMailLink(ctx, link.TokenHash, time.Now()); err != nil {
		t.Fatalf("ConsumeMailLink() error = %v", err)
	}
	identity := entra("oid-pat", name)
	req := &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonLogin, Username: name, Identity: identity, Invitation: invitationOf(link)}
	err := signInRequest(ctx, member, req)
	assertProvisioned(ctx, t, member.Driver, err, req, identity, "tenant-1")
	if req.Invitation.Accepted {
		t.Error("Invitation.Accepted = true for a dead invitation, want false")
	}
	assertEmail(t, "the member provisioned beside a dead invitation", mustUser(ctx, t, member.Driver, req.UserID), nil, false)
	if _, found := rec.recorded("accepted:" + name); found {
		t.Error("the hook ran for a dead invitation, want nothing granted")
	}

	// Through an invite-only method the invitation was the admission: a dead one
	// refuses the sign-in and provisions nothing.
	invited := h.New(ctx, t, AuthWithAppTables, AuthConfig{Auth: true, Accounts: InviteOnly, Accept: rec.hook})
	deadLink := insertInvitation(ctx, t, invited.Driver, name, "lakeside", []string{"Teacher"}, tokenHash(2))
	if err := invited.Driver.ConsumeMailLink(ctx, deadLink.TokenHash, time.Now()); err != nil {
		t.Fatalf("ConsumeMailLink() error = %v", err)
	}
	deadReq := &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonLogin, Username: name, Identity: identity, Invitation: invitationOf(deadLink)}
	err = signInRequest(ctx, invited, deadReq)
	assertRefused(t, err, sessioninfo.RefusedInvitationExpired, signin.ErrInvitationExpired)
	assertNoUser(ctx, t, invited.Driver, name)
	assertNoLink(ctx, t, invited.Driver, identity)
	if _, found := rec.recorded("accepted:" + name); found {
		t.Error("the hook ran for a dead invitation, want nothing granted")
	}
}

// assertInvitationKept fails unless link is still live, nothing was granted for it and
// the sign-in did not accept it: what a sign-in that was refused or held before the
// acceptance leaves behind.
func assertInvitationKept(ctx context.Context, t *testing.T, in *AuthInstance, rec *acceptances, link *dbtype.MailLink, inv *sessioninfo.Invitation) {
	t.Helper()

	if _, err := in.Driver.MailLinkByToken(ctx, link.TokenHash, time.Now()); err != nil {
		t.Errorf("MailLinkByToken() after the refused sign-in error = %v, want the invitation still live", err)
	}
	if _, found := rec.recorded("accepted:" + link.Email); found {
		t.Error("the hook ran for a refused sign-in, want nothing granted")
	}
	if inv.Accepted {
		t.Error("Invitation.Accepted = true after a refused sign-in, want false")
	}
}

func testInvitationKeptOnRefusal(ctx context.Context, t *testing.T, h *AuthHarness) {
	const name = "pat.lee@lakeside.edu"
	identity := entra("oid-pat", name)

	// A sign-in held for the user's password (the standard rule's confirmation of a
	// pre-created user with a password) has accepted nothing yet.
	rec := newAcceptances()
	held := h.New(ctx, t, AuthWithAppTables, AuthConfig{Auth: true, Accounts: Open, Accept: rec.hook})
	passwordUser(ctx, t, held.Driver, name)
	link := insertInvitation(ctx, t, held.Driver, name, "lakeside", []string{"Teacher"}, tokenHash(1))
	req := &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonLogin, Identity: identity, Invitation: invitationOf(link)}
	var pending *signin.PendingSignInError
	if err := signInRequest(ctx, held, req); !errors.As(err, &pending) {
		t.Fatalf("sign-in of a pre-created password user error = %v, want a pending confirmation", err)
	}
	assertInvitationKept(ctx, t, held, rec, link, req.Invitation)

	// A sign-in the account rule rejects keeps the invitation.
	rejected := h.New(ctx, t, AuthWithAppTables, AuthConfig{
		Auth: true, Accept: rec.hook,
		Resolve: func(context.Context, HookTx, *sessioninfo.NewSessionRequest) (*signin.Resolution, error) {
			return signin.Reject(""), nil
		},
	})
	link = insertInvitation(ctx, t, rejected.Driver, name, "lakeside", []string{"Teacher"}, tokenHash(2))
	req = &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonLogin, Identity: identity, Invitation: invitationOf(link)}
	assertRefused(t, signInRequest(ctx, rejected, req), sessioninfo.RefusedIdentityRejected, signin.ErrIdentityRejected)
	assertInvitationKept(ctx, t, rejected, rec, link, req.Invitation)

	// An untrusted link from another connection to a password-less user is refused,
	// and keeps the invitation. The rule names the user it is given once sam exists.
	var samID impulse.UUID
	crossing := h.New(ctx, t, AuthWithAppTables, AuthConfig{
		Auth: true, Accept: rec.hook,
		Resolve: func(context.Context, HookTx, *sessioninfo.NewSessionRequest) (*signin.Resolution, error) {
			return signin.Link(samID, false), nil
		},
	})
	samID = createUser(ctx, t, crossing.Driver, "sam@lakeside.edu").ID
	mustLink(ctx, t, crossing.Driver, samID, riverside("idp_sam"))
	link = insertInvitation(ctx, t, crossing.Driver, "idp_sam2@lakeside.edu", "", []string{"Admin"}, tokenHash(3))
	req = &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonLogin, Identity: lakeside("idp_sam2"), Invitation: invitationOf(link)}
	assertRefused(t, signInRequest(ctx, crossing, req), sessioninfo.RefusedIdentityRejected, signin.ErrLinkCrossConnection)
	assertInvitationKept(ctx, t, crossing, rec, link, req.Invitation)

	// A disabled user whose identity is linked is refused, and keeps the invitation:
	// nothing is consumed and nothing granted for a sign-in that ends in no session.
	disabled := h.New(ctx, t, AuthWithAppTables, AuthConfig{Auth: true, Accounts: Open, Accept: rec.hook})
	gone := createUser(ctx, t, disabled.Driver, "gone@lakeside.edu")
	goneIdentity := entra("oid-gone", "gone@lakeside.edu")
	mustLink(ctx, t, disabled.Driver, gone.ID, goneIdentity)
	if err := disabled.Driver.DeactivateUser(ctx, gone.ID, nil); err != nil {
		t.Fatalf("DeactivateUser() error = %v", err)
	}
	link = insertInvitation(ctx, t, disabled.Driver, "gone@lakeside.edu", "", []string{"Admin"}, tokenHash(4))
	req = &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonLogin, Identity: goneIdentity, Invitation: invitationOf(link)}
	assertRefused(t, signInRequest(ctx, disabled, req), sessioninfo.RefusedUserDisabled, signin.ErrUserDisabled)
	assertInvitationKept(ctx, t, disabled, rec, link, req.Invitation)

	// A directory sign-in as another address than the invited one is refused before
	// anything is resolved, and keeps the invitation: it is accepted only as the invited
	// address, by whoever the directory says holds it, so nothing is provisioned.
	other := h.New(ctx, t, AuthWithAppTables, AuthConfig{Auth: true, Accounts: InviteOnly, Accept: rec.hook})
	link = insertInvitation(ctx, t, other.Driver, name, "lakeside", []string{"Teacher"}, tokenHash(5))
	kim := entra("oid-kim", "kim@lakeside.edu")
	req = &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonLogin, Username: "kim@lakeside.edu", Identity: kim, Invitation: invitationOf(link)}
	assertRefused(t, signInRequest(ctx, other, req), sessioninfo.RefusedInvitationAddress, signin.ErrInvitationAddress)
	assertInvitationKept(ctx, t, other, rec, link, req.Invitation)
	assertNoUser(ctx, t, other.Driver, "kim@lakeside.edu")
	assertNoLink(ctx, t, other.Driver, kim)
}

// failingAcceptor is an acceptor that writes through the transaction it is handed
// (granted:<address>) and then fails with fail's error while fail holds one, answering
// a committed function all the same, which the flow must never run for a hook that
// failed. committed counts the committed function's runs.
type failingAcceptor struct {
	mu        sync.Mutex
	fail      error
	committed int
}

func (f *failingAcceptor) hook(ctx context.Context, tx HookTx, _ impulse.UUID, _ string, inv *sessioninfo.Invitation) (func(ctx context.Context), error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := tx.Record(ctx, "granted:"+inv.Email, strings.Join(inv.RoleNames, ",")); err != nil {
		return nil, errors.Wrap(err, "HookTx.Record()")
	}

	return func(context.Context) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.committed++
	}, f.fail
}

// set makes the acceptor fail with err, or work when err is nil.
func (f *failingAcceptor) set(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail = err
}

// committedRuns answers how often the acceptor's committed function ran.
func (f *failingAcceptor) committedRuns() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.committed
}

// assertNothingGiven fails unless the acceptance the failing acceptor refused left
// everything as it was: the acceptor's error is the sign-in's (not a refusal, and not
// taken for a dead invitation), the invitation stands unconsumed, the acceptor's own
// write through the transaction is not committed, and its committed function never ran.
func assertNothingGiven(ctx context.Context, t *testing.T, h *AuthHarness, in *AuthInstance, f *failingAcceptor, err, want error, link *dbtype.MailLink, inv *sessioninfo.Invitation) {
	t.Helper()

	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want the acceptor's failure %v", err, want)
	}
	var refusal *sessioninfo.LoginRefusal
	if errors.As(err, &refusal) {
		t.Errorf("error = %v, want the acceptor's error, not a refusal", err)
	}
	if errors.Is(err, signin.ErrInvitationExpired) {
		t.Errorf("error = %v, want the acceptor's error, not a dead invitation's", err)
	}
	if inv.Accepted {
		t.Error("Invitation.Accepted = true after the acceptor failed, want false")
	}
	if _, err := in.Driver.MailLinkByToken(ctx, link.TokenHash, time.Now()); err != nil {
		t.Errorf("MailLinkByToken() after the acceptor failed error = %v, want the invitation still live", err)
	}
	if consumedAt := h.MailLinkConsumedAt(ctx, t, in.Raw, link.TokenHash); consumedAt != nil {
		t.Errorf("the invitation's ConsumedAt = %v after the acceptor failed, want nil: the consumption was not committed", consumedAt)
	}
	if value, found := h.Recorded(ctx, t, in.Raw, "granted:"+link.Email); found {
		t.Errorf("HookRecords[granted:%s] = %q after the acceptor failed, want nothing committed", link.Email, value)
	}
	if committed := f.committedRuns(); committed != 0 {
		t.Errorf("the committed function ran %d time(s) for a transaction that did not commit, want 0", committed)
	}
}

func testInvitationHookFails(ctx context.Context, t *testing.T, h *AuthHarness) {
	const name = "pat.lee@lakeside.edu"
	// The acceptor's error is a NotFound, as a role that no longer exists is: it must
	// not be taken for the invitation's own NotFound, a link that died.
	failure := httpio.NewNotFoundMessage("the role the invitation names no longer exists")
	acceptor := &failingAcceptor{fail: failure}
	in := h.New(ctx, t, AuthWithAppTables, AuthConfig{Auth: true, Accounts: InviteOnly, Accept: acceptor.hook})

	// A stranger the invitation alone admits. The acceptor runs inside the
	// resolution's transaction and fails it: the sign-in ends with its error, and
	// nothing was committed, not the user, not the link, not the consumption and not
	// the acceptor's own write.
	link := insertInvitation(ctx, t, in.Driver, name, "lakeside", []string{"Teacher"}, tokenHash(1))
	identity := entra("oid-pat", name)
	req := &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonLogin, Username: name, Identity: identity, Invitation: invitationOf(link)}
	err := signInRequest(ctx, in, req)
	assertNothingGiven(ctx, t, h, in, acceptor, err, failure, link, req.Invitation)
	assertNoUser(ctx, t, in.Driver, name)
	assertNoLink(ctx, t, in.Driver, identity)

	// A user whose identity is linked already: the invitation stands, and the address
	// the acceptance would have set on them is not set.
	alex := createUser(ctx, t, in.Driver, "alex@lakeside.edu")
	alexIdentity := entra("oid-alex", "alex@lakeside.edu")
	mustLink(ctx, t, in.Driver, alex.ID, alexIdentity)
	alexLink := insertInvitation(ctx, t, in.Driver, "alex@lakeside.edu", "", []string{"Admin"}, tokenHash(2))
	alexReq := &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonLogin, Identity: alexIdentity, Invitation: invitationOf(alexLink)}
	err = signInRequest(ctx, in, alexReq)
	assertNothingGiven(ctx, t, h, in, acceptor, err, failure, alexLink, alexReq.Invitation)
	assertEmail(t, "the linked user after the acceptor failed", mustUser(ctx, t, in.Driver, alex.ID), nil, false)

	// A password sign-in that carries the code mailed to the invited address, whose
	// acceptance has a transaction of its own: the sign-in ends with the acceptor's
	// error instead of going on as it does past a dead invitation, and the address the
	// acceptance would have written on the account is not written. The same by hand,
	// for a person signed in whose account holds the invited address confirmed.
	sam := passwordUser(ctx, t, in.Driver, "sam")
	samLink := insertInvitation(ctx, t, in.Driver, "sam@lakeside.edu", "lakeside", []string{"Coach"}, tokenHash(3))
	samReq := invitedPasswordSignIn(sam, samLink, true)
	err = signInRequest(ctx, in, samReq)
	assertNothingGiven(ctx, t, h, in, acceptor, err, failure, samLink, samReq.Invitation)
	assertEmail(t, "the password user after the acceptor failed", mustUser(ctx, t, in.Driver, sam.ID), nil, false)
	kim := userHolding(ctx, t, in.Driver, "kim", "kim@lakeside.edu", true)
	kimLink := insertInvitation(ctx, t, in.Driver, "kim@lakeside.edu", "lakeside", []string{"Coach"}, tokenHash(4))
	byHand := invitationOf(kimLink)
	err = in.Accept(ctx, kim.ID, kim.Username, "kim@lakeside.edu", byHand)
	assertNothingGiven(ctx, t, h, in, acceptor, err, failure, kimLink, byHand)

	// The invitation stood through all of it: once the acceptor works, the stranger's
	// next attempt at the same link is provisioned, the invitation consumed, the
	// acceptor's write committed and its committed function run, once.
	acceptor.set(nil)
	before := acceptor.committedRuns()
	retry := &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonLogin, Username: name, Identity: identity, Invitation: invitationOf(link)}
	err = signInRequest(ctx, in, retry)
	assertProvisioned(ctx, t, in.Driver, err, retry, identity, "tenant-1")
	if !retry.Invitation.Accepted {
		t.Error("Invitation.Accepted = false once the acceptor works, want accepted")
	}
	assertRecorded(ctx, t, h, in.Raw, "granted:"+name, "Teacher")
	if consumedAt := h.MailLinkConsumedAt(ctx, t, in.Raw, link.TokenHash); consumedAt == nil {
		t.Error("the invitation's ConsumedAt = nil once the acceptor works, want consumed")
	}
	if committed := acceptor.committedRuns(); committed-before != 1 {
		t.Errorf("the committed function ran %d time(s) for the acceptance that committed, want 1", committed-before)
	}
}

// commitOrder notes the steps of a sign-in as the hooks and the policy see them.
type commitOrder struct {
	mu    sync.Mutex
	steps []string
}

func (o *commitOrder) note(step string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.steps = append(o.steps, step)
}

// count answers how many of the noted steps start with prefix.
func (o *commitOrder) count(prefix string) int {
	o.mu.Lock()
	defer o.mu.Unlock()

	n := 0
	for _, step := range o.steps {
		if strings.HasPrefix(step, prefix) {
			n++
		}
	}

	return n
}

// tail answers the last n steps noted.
func (o *commitOrder) tail(n int) []string {
	o.mu.Lock()
	defer o.mu.Unlock()

	return slices.Clone(o.steps[max(len(o.steps)-n, 0):])
}

func testInvitationHookCommitted(ctx context.Context, t *testing.T, h *AuthHarness) {
	const name = "pat.lee@lakeside.edu"
	var (
		order = &commitOrder{}
		in    *AuthInstance
		link  *dbtype.MailLink
	)
	in = h.New(ctx, t, AuthWithAppTables, AuthConfig{
		Auth: true, Accounts: InviteOnly,
		Accept: func(ctx context.Context, tx HookTx, userID impulse.UUID, username string, inv *sessioninfo.Invitation) (func(ctx context.Context), error) {
			order.note("hook")
			if err := tx.Record(ctx, "granted:"+username, strings.Join(inv.RoleNames, ",")); err != nil {
				return nil, errors.Wrap(err, "HookTx.Record()")
			}

			return func(ctx context.Context) {
				// The transaction has committed: a read outside it finds the hook's
				// write, the user it provisioned and the invitation consumed.
				value, _ := h.Recorded(ctx, t, in.Raw, "granted:"+username)
				_, userErr := in.Driver.UserByUserName(ctx, username)
				consumed := h.MailLinkConsumedAt(ctx, t, in.Raw, link.TokenHash) != nil
				order.note(fmt.Sprintf("committed: granted=%q user=%t consumed=%t", value, userErr == nil, consumed))
			}, nil
		},
		Policy: func(ctx context.Context, tx HookTx, req *sessioninfo.NewSessionRequest) (*signin.Decision, error) {
			value, _, err := tx.Recorded(ctx, "granted:"+req.Username)
			if err != nil {
				return nil, errors.Wrap(err, "HookTx.Recorded()")
			}
			order.note(fmt.Sprintf("policy: granted=%q after %d committed", value, order.count("committed")))

			return signin.Allow(), nil
		},
	})
	link = insertInvitation(ctx, t, in.Driver, name, "lakeside", []string{"Teacher"}, tokenHash(1))
	identity := entra("oid-pat", name)
	req := &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonLogin, Username: name, Identity: identity, Invitation: invitationOf(link)}

	err := signInRequest(ctx, in, req)
	assertProvisioned(ctx, t, in.Driver, err, req, identity, "tenant-1")

	// The acceptor ran in the transaction, its committed function once the transaction
	// had committed and before the policy decided, and exactly once.
	want := []string{"hook", `committed: granted="Teacher" user=true consumed=true`, `policy: granted="Teacher" after 1 committed`}
	if diff := cmp.Diff(want, order.tail(3)); diff != "" {
		t.Errorf("the last steps of the sign-in (-want +got):\n%s", diff)
	}
	if n := order.count("committed"); n != 1 {
		t.Errorf("the committed function ran %d time(s), want exactly 1", n)
	}

	// The acceptance of a password sign-in that carries the code mailed to the invited
	// address, in its own transaction, and one by hand by the account that then holds
	// the address confirmed: the same, once each.
	sam := passwordUser(ctx, t, in.Driver, "sam")
	link = insertInvitation(ctx, t, in.Driver, "sam@lakeside.edu", "lakeside", []string{"Coach"}, tokenHash(2))
	samReq := invitedPasswordSignIn(sam, link, true)
	if err := signInRequest(ctx, in, samReq); err != nil {
		t.Fatalf("password sign-in with an invitation error = %v", err)
	}
	want = []string{"hook", `committed: granted="Coach" user=true consumed=true`, `policy: granted="Coach" after 2 committed`}
	if diff := cmp.Diff(want, order.tail(3)); diff != "" {
		t.Errorf("the last steps of the password sign-in (-want +got):\n%s", diff)
	}
	link = insertInvitation(ctx, t, in.Driver, "sam@lakeside.edu", "", []string{"Admin"}, tokenHash(3))
	if err := in.Accept(ctx, sam.ID, sam.Username, "sam@lakeside.edu", invitationOf(link)); err != nil {
		t.Fatalf("Accept() error = %v", err)
	}
	want = []string{"hook", `committed: granted="Admin" user=true consumed=true`}
	if diff := cmp.Diff(want, order.tail(2)); diff != "" {
		t.Errorf("the last steps of the acceptance by hand (-want +got):\n%s", diff)
	}
	if n := order.count("committed"); n != 3 {
		t.Errorf("the committed function ran %d time(s) over three acceptances, want 3", n)
	}
}

// invitedPasswordSignIn is the password sign-in of user that carries the invitation link:
// the first step, with nothing proven of the invited address, or, when proven says so,
// the sign-in that completes the wait with the code mailed to that address.
func invitedPasswordSignIn(user *dbtype.SessionUser, link *dbtype.MailLink, proven bool) *sessioninfo.NewSessionRequest {
	identity := &sessioninfo.Identity{Method: sessioninfo.MethodPassword, Subject: user.ID.String()}
	if user.Email != nil {
		identity.Email = *user.Email
	}
	req := &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonLogin, Username: user.Username, UserID: user.ID, Identity: identity, Invitation: invitationOf(link)}
	req.Invitation.AddressProven = proven

	return req
}

// assertWaitsForCodeAs fails unless err is the wait of an account that named itself and
// has not shown the invited address to be its own: held for the mailed code alone,
// naming the account.
func assertWaitsForCodeAs(t *testing.T, what string, err error, user *dbtype.SessionUser) {
	t.Helper()

	var wait *signin.PendingSignInError
	if !errors.As(err, &wait) || wait.Reason != sessioninfo.PendingMFA || !wait.UserID.Valid || wait.UserID.UUID != user.ID || wait.Username != user.Username {
		t.Fatalf("%s: sign-in error = %v, want the sign-in held for the code, naming the account", what, err)
	}
	if len(wait.Factors) != 1 || wait.Factors[0] != sessioninfo.MethodEmailCode {
		t.Errorf("%s: the wait accepts %v, want the mailed code alone", what, wait.Factors)
	}
}

// testInvitationAcceptedByHand holds the acceptance of an invitation by an account that
// names itself, with its password or by hand in its session, to the invited address.
// The link proves nothing, since a mailed link can be forwarded: the account accepts at
// once only where it holds the invited address confirmed, and otherwise by the code
// mailed to that address, which a sign-in waits for and an acceptance by hand, which
// cannot wait, is refused for.
func testInvitationAcceptedByHand(ctx context.Context, t *testing.T, h *AuthHarness) {
	rec := newAcceptances()
	in := h.New(ctx, t, AuthWithAppTables, AuthConfig{Auth: true, Accept: rec.hook})

	// A password sign-in by an account with no address accepts nothing on the link
	// alone: it waits for the code, the invitation standing and no address written.
	pat := passwordUser(ctx, t, in.Driver, "pat")
	link := insertInvitation(ctx, t, in.Driver, "pat@lakeside.edu", "lakeside", []string{"Teacher"}, tokenHash(1))
	req := invitedPasswordSignIn(pat, link, false)
	assertWaitsForCodeAs(t, "a password sign-in by an account with no address", signInRequest(ctx, in, req), pat)
	assertInvitationKept(ctx, t, in, rec, link, req.Invitation)
	assertEmail(t, "the password user held for the code", mustUser(ctx, t, in.Driver, pat.ID), nil, false)

	// The sign-in that carries the code accepts the invitation, in a transaction of its
	// own, and the account takes the invited address, confirmed.
	req = invitedPasswordSignIn(pat, link, true)
	if err := signInRequest(ctx, in, req); err != nil {
		t.Fatalf("password sign-in that carries the code error = %v", err)
	}
	if !req.Invitation.Accepted {
		t.Error("Invitation.Accepted = false after the password sign-in that carries the code, want accepted")
	}
	assertEmail(t, "the password user", mustUser(ctx, t, in.Driver, pat.ID), strPtr("pat@lakeside.edu"), true)
	assertAccepted(t, rec, "accepted:pat@lakeside.edu", pat.ID.String()+" pat lakeside Teacher")
	if _, err := in.Driver.MailLinkByToken(ctx, link.TokenHash, time.Now()); !httpio.HasNotFound(err) {
		t.Errorf("MailLinkByToken() after the acceptance error = %v, want NotFound", err)
	}

	// An account that holds the invited address and has not confirmed it waits for the
	// code as well, by its password; by hand, where a session cannot wait, it is refused
	// with the cause that says to sign in again from the invitation. So is an account
	// with no address. Nothing is consumed, nothing granted and no address written.
	lee := userHolding(ctx, t, in.Driver, "lee", "lee@lakeside.edu", false)
	leeLink := insertInvitation(ctx, t, in.Driver, "lee@lakeside.edu", "", []string{"Admin"}, tokenHash(5))
	req = invitedPasswordSignIn(lee, leeLink, false)
	assertWaitsForCodeAs(t, "a password sign-in by an account that has not confirmed the invited address", signInRequest(ctx, in, req), lee)
	assertInvitationKept(ctx, t, in, rec, leeLink, req.Invitation)
	unconfirmed := invitationOf(leeLink)
	err := in.Accept(ctx, lee.ID, lee.Username, "lee@lakeside.edu", unconfirmed)
	assertRefused(t, err, sessioninfo.RefusedInvitationAddress, signin.ErrInvitationCode)
	assertInvitationKept(ctx, t, in, rec, leeLink, unconfirmed)
	assertEmail(t, "the user who has not confirmed the invited address", mustUser(ctx, t, in.Driver, lee.ID), strPtr("lee@lakeside.edu"), false)
	dana := createUser(ctx, t, in.Driver, "dana")
	danaLink := insertInvitation(ctx, t, in.Driver, "dana@lakeside.edu", "", []string{"Admin"}, tokenHash(6))
	none := invitationOf(danaLink)
	assertRefused(t, in.Accept(ctx, dana.ID, dana.Username, "", none), sessioninfo.RefusedInvitationAddress, signin.ErrInvitationCode)
	assertInvitationKept(ctx, t, in, rec, danaLink, none)
	assertEmail(t, "the user with no address refused by hand", mustUser(ctx, t, in.Driver, dana.ID), nil, false)

	// An acceptance by hand, for a person signed in whose account holds the invited
	// address confirmed, accepts in a transaction of its own, once.
	alex := userHolding(ctx, t, in.Driver, "alex", "alex@lakeside.edu", true)
	alexLink := insertInvitation(ctx, t, in.Driver, "alex@lakeside.edu", "", []string{"Admin"}, tokenHash(2))
	inv := invitationOf(alexLink)
	if err := in.Accept(ctx, alex.ID, alex.Username, "alex@lakeside.edu", inv); err != nil {
		t.Fatalf("Accept() error = %v", err)
	}
	if !inv.Accepted {
		t.Error("Invitation.Accepted = false after Accept(), want accepted")
	}
	assertEmail(t, "the user who accepted by hand", mustUser(ctx, t, in.Driver, alex.ID), strPtr("alex@lakeside.edu"), true)
	assertAccepted(t, rec, "accepted:alex@lakeside.edu", alex.ID.String()+" alex  Admin")
	if err := in.Accept(ctx, alex.ID, alex.Username, "alex@lakeside.edu", invitationOf(alexLink)); !httpio.HasNotFound(err) {
		t.Errorf("second Accept() error = %v, want NotFound: an invitation is accepted once", err)
	}

	// An account that holds an address accepts only an invitation to that address, by
	// hand and by a password sign-in alike: one mailed to another address is refused
	// (invitation_address) with no word of a code, nothing consumed and nothing
	// granted; the account's own confirmed address, in any letter case, is accepted.
	kim := userHolding(ctx, t, in.Driver, "kim", "kim@lakeside.edu", true)
	otherLink := insertInvitation(ctx, t, in.Driver, "sam@lakeside.edu", "", []string{"Admin"}, tokenHash(3))
	other := invitationOf(otherLink)
	err = in.Accept(ctx, kim.ID, kim.Username, "kim@lakeside.edu", other)
	assertRefused(t, err, sessioninfo.RefusedInvitationAddress, signin.ErrInvitationAddress)
	if errors.Is(err, signin.ErrInvitationCode) {
		t.Errorf("Accept() of an invitation to another address error = %v, want no word of a code: no code would make this account the invited one", err)
	}
	assertInvitationKept(ctx, t, in, rec, otherLink, other)
	req = invitedPasswordSignIn(kim, otherLink, false)
	assertRefused(t, signInRequest(ctx, in, req), sessioninfo.RefusedInvitationAddress, signin.ErrInvitationAddress)
	assertInvitationKept(ctx, t, in, rec, otherLink, req.Invitation)
	assertEmail(t, "the user refused for another address", mustUser(ctx, t, in.Driver, kim.ID), strPtr("kim@lakeside.edu"), true)
	ownLink := insertInvitation(ctx, t, in.Driver, "Kim@Lakeside.edu", "", []string{"Admin"}, tokenHash(4))
	own := invitationOf(ownLink)
	if err := in.Accept(ctx, kim.ID, kim.Username, "kim@lakeside.edu", own); err != nil {
		t.Fatalf("Accept() of the account's own address error = %v", err)
	}
	if !own.Accepted {
		t.Error("Invitation.Accepted = false for the account's own address, want accepted")
	}
	assertAccepted(t, rec, "accepted:Kim@Lakeside.edu", kim.ID.String()+" kim  Admin")
}
