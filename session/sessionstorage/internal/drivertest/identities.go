package drivertest

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-playground/errors/v5"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/httpio"
	"github.com/impulseframework/impulse/securehash"
	"github.com/impulseframework/impulse/session/internal/dbtype"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/signin"
)

// lakeside is an external identity at the WorkOS connection conn_lakeside.
func lakeside(subject string) *sessioninfo.Identity {
	return &sessioninfo.Identity{
		Method: sessioninfo.MethodWorkOS, Connection: "conn_lakeside", Subject: subject,
		Email: subject + "@lakeside.edu", IDPAMR: []string{"mfa"},
	}
}

// riverside is an external identity at another WorkOS connection, conn_riverside.
func riverside(subject string) *sessioninfo.Identity {
	return &sessioninfo.Identity{
		Method: sessioninfo.MethodWorkOS, Connection: "conn_riverside", Subject: subject,
		Email: subject + "@lakeside.edu",
	}
}

// signIn establishes a session for identity with reason through the instance's sign-in
// flow, as a sign-in method would.
func signIn(ctx context.Context, in *AuthInstance, identity *sessioninfo.Identity, reason sessioninfo.NewSessionReason) (impulse.UUID, *sessioninfo.NewSessionRequest, error) {
	return signInWithEvents(ctx, in, identity, reason, nil)
}

// signInWithEvents is signIn with the auth events the session records: a step-up
// completion's, for the policy to decide against.
func signInWithEvents(
	ctx context.Context, in *AuthInstance, identity *sessioninfo.Identity, reason sessioninfo.NewSessionReason, events []sessioninfo.AuthEvent,
) (impulse.UUID, *sessioninfo.NewSessionRequest, error) {
	req := &sessioninfo.NewSessionRequest{Reason: reason, Username: identity.Email, Identity: identity, AuthEvents: events}

	id, err := in.SignIn(ctx, newInsertSession(identity.Email), req)
	if err != nil {
		return impulse.NilUUID, req, errors.Wrap(err, "AuthInstance.SignIn()")
	}

	return id, req, nil
}

// passwordSignIn establishes a session for user's password identity with reason through
// the instance's sign-in flow.
func passwordSignIn(ctx context.Context, in *AuthInstance, user *dbtype.SessionUser, reason sessioninfo.NewSessionReason) (*sessioninfo.NewSessionRequest, error) {
	req := &sessioninfo.NewSessionRequest{
		Reason: reason, Username: user.Username, UserID: user.ID,
		Identity: &sessioninfo.Identity{Method: sessioninfo.MethodPassword, Subject: user.ID.String()},
	}
	if _, err := in.SignIn(ctx, newInsertSession(user.Username), req); err != nil {
		return req, errors.Wrap(err, "AuthInstance.SignIn()")
	}

	return req, nil
}

// passwordUser creates a user that has a password.
func passwordUser(ctx context.Context, t *testing.T, d AuthDriver, username string) *dbtype.SessionUser {
	t.Helper()

	hash, err := securehash.New(securehash.Argon2()).Hash("password")
	if err != nil {
		t.Fatal(err)
	}
	user, err := d.CreateUser(ctx, &dbtype.InsertSessionUser{Username: username, PasswordHash: hash}, nil)
	if err != nil {
		t.Fatalf("CreateUser(%q) error = %v", username, err)
	}

	return user
}

// linkIDs are the ids of the identities linked to userID: what a caller that judged
// every one of them a means of sign-in names to a removal of the user's password.
func linkIDs(ctx context.Context, d AuthDriver, userID impulse.UUID) ([]impulse.UUID, error) {
	links, err := d.IdentitiesByUser(ctx, userID)
	if err != nil {
		return nil, errors.Wrap(err, "IdentitiesByUser()")
	}
	ids := make([]impulse.UUID, len(links))
	for i, link := range links {
		ids[i] = link.ID
	}

	return ids, nil
}

// everyLinkSignsIn judges every identity a means of sign-in, as a caller does whose
// login page offers each one's method and takes its connection.
func everyLinkSignsIn(sessioninfo.AuthMethod, string) bool {
	return true
}

// lakesideSignsIn judges the identities of conn_lakeside a means of sign-in and no
// other, as a caller does whose login page no longer takes conn_riverside.
func lakesideSignsIn(_ sessioninfo.AuthMethod, connection string) bool {
	return connection == "conn_lakeside"
}

// standingLinks is linkIDs for a test that fails without them.
func standingLinks(ctx context.Context, t *testing.T, d AuthDriver, userID impulse.UUID) []impulse.UUID {
	t.Helper()

	ids, err := linkIDs(ctx, d, userID)
	if err != nil {
		t.Fatal(err)
	}

	return ids
}

// removeStanding removes userID's password as an administrator's removal does when
// every identity linked to the user counts as a means of sign-in.
func removeStanding(ctx context.Context, d AuthDriver, userID impulse.UUID) error {
	standing, err := linkIDs(ctx, d, userID)
	if err != nil {
		return err
	}
	if err := d.RemoveUserPassword(ctx, userID, standing, nil); err != nil {
		return errors.Wrap(err, "AuthDriver.RemoveUserPassword()")
	}

	return nil
}

func mustLink(ctx context.Context, t *testing.T, d AuthDriver, userID impulse.UUID, identity *sessioninfo.Identity) *dbtype.SessionIdentity {
	t.Helper()

	link, err := d.LinkIdentity(ctx, userID, identity, "")
	if err != nil {
		t.Fatalf("LinkIdentity() error = %v", err)
	}

	return link
}

// assertNoLink fails unless identity is unlinked.
func assertNoLink(ctx context.Context, t *testing.T, d AuthDriver, identity *sessioninfo.Identity) {
	t.Helper()

	if _, err := d.Identity(ctx, identity.Method, identity.Connection, identity.Subject); !httpio.HasNotFound(err) {
		t.Errorf("Identity() error = %v, want NotFound: nothing may be linked", err)
	}
}

// assertRefused fails unless err is a refusal with code and cause.
func assertRefused(t *testing.T, err error, code sessioninfo.LoginRefusalCode, cause error) {
	t.Helper()

	if err == nil {
		t.Fatal("sign-in error = nil, want a refusal")
	}
	if got := sessioninfo.LoginRefusalCodeOf(err); got != code {
		t.Errorf("refusal code = %q, want %q: %v", got, code, err)
	}
	if !errors.Is(err, cause) {
		t.Errorf("sign-in error = %v, want cause %v", err, cause)
	}
	if !httpio.HasUnauthorized(err) {
		t.Errorf("sign-in error = %v, want Unauthorized", err)
	}
}

func testLinkedIdentitySignsIn(ctx context.Context, t *testing.T, h *AuthHarness) {
	var resolverCalls atomic.Int32
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true, AuthEvents: true, Resolve: func(context.Context, HookTx, *sessioninfo.NewSessionRequest) (*signin.Resolution, error) {
		resolverCalls.Add(1)

		return nil, nil
	}})
	user := createUser(ctx, t, in.Driver, "jane@lakeside.edu")
	identity := lakeside("idp_jane")
	link := mustLink(ctx, t, in.Driver, user.ID, identity)

	id, req, err := signIn(ctx, in, identity, sessioninfo.ReasonLogin)
	if err != nil {
		t.Fatalf("sign-in of a linked identity error = %v", err)
	}

	if resolverCalls.Load() != 0 {
		t.Errorf("the account rule ran %d times for a linked identity, want 0", resolverCalls.Load())
	}
	if req.UserID != user.ID {
		t.Errorf("req.UserID = %v, want the linked user %v", req.UserID, user.ID)
	}
	sess := mustSession(ctx, t, in.Driver, id)
	if sess.UserID != impulse.NullUUIDFromUUID(user.ID) || sess.Username != user.Username {
		t.Errorf("Session() = UserID %v, Username %q; want the linked user %v, %q", sess.UserID, sess.Username, user.ID, user.Username)
	}
	want := []sessioninfo.AuthEvent{{Method: sessioninfo.MethodWorkOS, Connection: "conn_lakeside", IDPAMR: []string{"mfa"}, At: sess.CreatedAt}}
	if diff := cmp.Diff(want, sess.AuthEvents, eventsOpts); diff != "" {
		t.Errorf("Session().AuthEvents mismatch (-want +got):\n%s", diff)
	}
	// The resolution touches the link and commits before the session is inserted.
	touched, err := in.Driver.Identity(ctx, identity.Method, identity.Connection, identity.Subject)
	if err != nil {
		t.Fatalf("Identity() error = %v", err)
	}
	if !touched.LastUsedAt.After(link.LastUsedAt) || touched.LastUsedAt.After(sess.CreatedAt) {
		t.Errorf("Identity().LastUsedAt = %v, want it moved past %v by the sign-in's resolution, no later than the session's creation %v", touched.LastUsedAt, link.LastUsedAt, sess.CreatedAt)
	}
}

func testResolverOutcomes(_ context.Context, t *testing.T, h *AuthHarness) {
	tests := []struct {
		name string
		// resolve answers for the unlinked identity, given the seeded users.
		resolve func(passwordless, withPassword *dbtype.SessionUser, provisioned *[]impulse.UUID) *signin.Resolution
		// check asserts the outcome.
		check func(t *testing.T, d AuthDriver, err error, req *sessioninfo.NewSessionRequest, passwordless, withPassword *dbtype.SessionUser, provisioned []impulse.UUID)
	}{
		{
			name: "ProvisionUser creates a password-less user, links the identity with its tenant, and signs in",
			resolve: func(_, _ *dbtype.SessionUser, provisioned *[]impulse.UUID) *signin.Resolution {
				return signin.Provision(&signin.NewUser{Username: "new@lakeside.edu"}, func(_ context.Context, userID impulse.UUID) error {
					*provisioned = append(*provisioned, userID)

					return nil
				}, signin.Tenant("partner-1"))
			},
			check: func(t *testing.T, d AuthDriver, err error, req *sessioninfo.NewSessionRequest, _, _ *dbtype.SessionUser, provisioned []impulse.UUID) {
				t.Helper()
				if err != nil {
					t.Fatalf("sign-in error = %v", err)
				}
				user, uerr := d.UserByUserName(t.Context(), "new@lakeside.edu")
				if uerr != nil {
					t.Fatalf("UserByUserName() error = %v, want the provisioned user", uerr)
				}
				if user.PasswordHash != nil || req.UserID != user.ID || req.Username != user.Username {
					t.Errorf("provisioned user = %+v, req = (%v, %q); want password-less, signed in", user, req.UserID, req.Username)
				}
				if len(provisioned) == 0 || provisioned[len(provisioned)-1] != user.ID {
					t.Errorf("OnProvisioned received %v, want the new user %v", provisioned, user.ID)
				}
				link, lerr := d.Identity(t.Context(), sessioninfo.MethodWorkOS, "conn_lakeside", "idp_unknown")
				if lerr != nil {
					t.Fatalf("Identity() error = %v", lerr)
				}
				if link.UserID != user.ID || link.Tenant == nil || *link.Tenant != "partner-1" || link.EmailAtLink == nil || *link.EmailAtLink != "idp_unknown@lakeside.edu" {
					t.Errorf("Identity() = %+v, want the link to the new user with tenant and email", link)
				}
			},
		},
		{
			name: "an OnProvisioned failure writes nothing",
			resolve: func(_, _ *dbtype.SessionUser, _ *[]impulse.UUID) *signin.Resolution {
				return signin.Provision(&signin.NewUser{Username: "new@lakeside.edu"}, func(context.Context, impulse.UUID) error { return errors.New("app rows failed") })
			},
			check: func(t *testing.T, d AuthDriver, err error, _ *sessioninfo.NewSessionRequest, _, _ *dbtype.SessionUser, _ []impulse.UUID) {
				t.Helper()
				if err == nil {
					t.Fatal("sign-in error = nil, want the OnProvisioned failure")
				}
				if _, uerr := d.UserByUserName(t.Context(), "new@lakeside.edu"); !httpio.HasNotFound(uerr) {
					t.Errorf("UserByUserName() error = %v, want NotFound: the user must not be created", uerr)
				}
				assertNoLink(t.Context(), t, d, lakeside("idp_unknown"))
			},
		},
		{
			name: "LinkIdentity links a password-less user and signs in",
			resolve: func(passwordless, _ *dbtype.SessionUser, _ *[]impulse.UUID) *signin.Resolution {
				return signin.Link(passwordless.ID, false)
			},
			check: func(t *testing.T, d AuthDriver, err error, req *sessioninfo.NewSessionRequest, passwordless, _ *dbtype.SessionUser, _ []impulse.UUID) {
				t.Helper()
				if err != nil {
					t.Fatalf("sign-in error = %v", err)
				}
				if req.UserID != passwordless.ID {
					t.Errorf("req.UserID = %v, want %v", req.UserID, passwordless.ID)
				}
				if link, lerr := d.Identity(t.Context(), sessioninfo.MethodWorkOS, "conn_lakeside", "idp_unknown"); lerr != nil || link.UserID != passwordless.ID {
					t.Errorf("Identity() = %+v, %v; want the link to %v", link, lerr, passwordless.ID)
				}
			},
		},
		{
			name: "LinkIdentity is refused for a user that has a password",
			resolve: func(_, withPassword *dbtype.SessionUser, _ *[]impulse.UUID) *signin.Resolution {
				return signin.Link(withPassword.ID, false)
			},
			check: func(t *testing.T, d AuthDriver, err error, _ *sessioninfo.NewSessionRequest, _, _ *dbtype.SessionUser, _ []impulse.UUID) {
				t.Helper()
				assertRefused(t, err, sessioninfo.RefusedIdentityRejected, signin.ErrLinkRequiresConfirmation)
				assertNoLink(t.Context(), t, d, lakeside("idp_unknown"))
			},
		},
		{
			name: "LinkIdentity links a user that has a password when the connection is trusted for linking",
			resolve: func(_, withPassword *dbtype.SessionUser, _ *[]impulse.UUID) *signin.Resolution {
				return signin.Link(withPassword.ID, true)
			},
			check: func(t *testing.T, _ AuthDriver, err error, req *sessioninfo.NewSessionRequest, _, withPassword *dbtype.SessionUser, _ []impulse.UUID) {
				t.Helper()
				if err != nil || req.UserID != withPassword.ID {
					t.Errorf("sign-in = %v, %v; want the user %v", req.UserID, err, withPassword.ID)
				}
			},
		},
		{
			name: "RequireConfirmation reports the pending confirmation and writes nothing",
			resolve: func(_, withPassword *dbtype.SessionUser, _ *[]impulse.UUID) *signin.Resolution {
				return signin.Confirm(withPassword.ID, signin.Tenant("partner-1"))
			},
			check: func(t *testing.T, d AuthDriver, err error, _ *sessioninfo.NewSessionRequest, _, withPassword *dbtype.SessionUser, _ []impulse.UUID) {
				t.Helper()
				var pending *signin.PendingSignInError
				if !errors.As(err, &pending) {
					t.Fatalf("sign-in error = %v, want a PendingSignInError", err)
				}
				want := signin.PendingSignInError{Reason: sessioninfo.PendingConfirmation, UserID: impulse.NullUUIDFromUUID(withPassword.ID), Username: withPassword.Username, Tenant: "partner-1"}
				if diff := cmp.Diff(want, *pending, cmpopts.EquateEmpty()); diff != "" {
					t.Errorf("PendingSignInError mismatch (-want +got):\n%s", diff)
				}
				assertNoLink(t.Context(), t, d, lakeside("idp_unknown"))
			},
		},
		{
			name: "RejectIdentity refuses with the resolver's code and writes nothing",
			resolve: func(_, _ *dbtype.SessionUser, _ *[]impulse.UUID) *signin.Resolution {
				return signin.Reject("not_invited")
			},
			check: func(t *testing.T, d AuthDriver, err error, _ *sessioninfo.NewSessionRequest, _, _ *dbtype.SessionUser, _ []impulse.UUID) {
				t.Helper()
				assertRefused(t, err, "not_invited", signin.ErrIdentityRejected)
				assertNoLink(t.Context(), t, d, lakeside("idp_unknown"))
			},
		},
		{
			name: "an empty Resolution rejects with the default code",
			resolve: func(_, _ *dbtype.SessionUser, _ *[]impulse.UUID) *signin.Resolution {
				return nil
			},
			check: func(t *testing.T, _ AuthDriver, err error, _ *sessioninfo.NewSessionRequest, _, _ *dbtype.SessionUser, _ []impulse.UUID) {
				t.Helper()
				assertRefused(t, err, sessioninfo.RefusedIdentityRejected, signin.ErrIdentityRejected)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()

			var (
				passwordless, withPassword *dbtype.SessionUser
				provisioned                []impulse.UUID
				mu                         sync.Mutex
			)
			in := h.New(ctx, t, Auth, AuthConfig{Auth: true, Resolve: func(context.Context, HookTx, *sessioninfo.NewSessionRequest) (*signin.Resolution, error) {
				mu.Lock()
				defer mu.Unlock()

				return tt.resolve(passwordless, withPassword, &provisioned), nil
			}})
			passwordless = createUser(ctx, t, in.Driver, "sso@lakeside.edu")
			withPassword = passwordUser(ctx, t, in.Driver, "pat@lakeside.edu")

			_, req, err := signIn(ctx, in, lakeside("idp_unknown"), sessioninfo.ReasonLogin)

			mu.Lock()
			defer mu.Unlock()
			tt.check(t, in.Driver, err, req, passwordless, withPassword, provisioned)
		})
	}
}

func testLinkAcrossConnections(ctx context.Context, t *testing.T, h *AuthHarness) {
	var (
		user    *dbtype.SessionUser
		trusted bool
		mu      sync.Mutex
	)
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true, Resolve: func(context.Context, HookTx, *sessioninfo.NewSessionRequest) (*signin.Resolution, error) {
		mu.Lock()
		defer mu.Unlock()

		return signin.Link(user.ID, trusted), nil
	}})
	user = createUser(ctx, t, in.Driver, "cross@lakeside.edu")
	if _, err := in.Driver.LinkIdentity(ctx, user.ID, lakeside("idp_cross"), ""); err != nil {
		t.Fatalf("LinkIdentity() error = %v", err)
	}

	// An identity from another connection, untrusted: refused, nothing linked. The user
	// has no password, so nothing could confirm the link.
	_, _, err := signIn(ctx, in, riverside("idp_cross_other"), sessioninfo.ReasonLogin)
	assertRefused(t, err, sessioninfo.RefusedIdentityRejected, signin.ErrLinkCrossConnection)
	assertNoLink(ctx, t, in.Driver, riverside("idp_cross_other"))

	// A second identity on the connection the user already signs in through links: the
	// provider keeps its subjects unique.
	if _, req, err := signIn(ctx, in, lakeside("idp_cross_second"), sessioninfo.ReasonLogin); err != nil || req.UserID != user.ID {
		t.Errorf("same-connection sign-in = (%v, %v), want the user %v linked", req.UserID, err, user.ID)
	}

	// The other connection, trusted: the resolver vouches, so it links.
	mu.Lock()
	trusted = true
	mu.Unlock()
	if _, req, err := signIn(ctx, in, riverside("idp_cross_other"), sessioninfo.ReasonLogin); err != nil || req.UserID != user.ID {
		t.Errorf("trusted cross-connection sign-in = (%v, %v), want the user %v linked", req.UserID, err, user.ID)
	}

	// With links on two connections now, an untrusted identity on either of them still
	// links: the connection adds nothing the user does not sign in through already.
	mu.Lock()
	trusted = false
	mu.Unlock()
	if _, req, err := signIn(ctx, in, lakeside("idp_cross_third"), sessioninfo.ReasonLogin); err != nil || req.UserID != user.ID {
		t.Errorf("same-connection sign-in with two connections linked = (%v, %v), want the user %v linked", req.UserID, err, user.ID)
	}

	links, err := in.Driver.IdentitiesByUser(ctx, user.ID)
	if err != nil {
		t.Fatalf("IdentitiesByUser() error = %v", err)
	}
	if len(links) != 4 {
		t.Errorf("IdentitiesByUser() = %d links, want 4: the seeded one, two on the same connection and the trusted one", len(links))
	}
}

func testConcurrentCrossConnectionLinks(ctx context.Context, t *testing.T, h *AuthHarness) {
	// Each racing pair signs in with its own subject, which names the user it links.
	var (
		mu    sync.Mutex
		users = map[string]impulse.UUID{}
	)
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true, Resolve: func(_ context.Context, _ HookTx, req *sessioninfo.NewSessionRequest) (*signin.Resolution, error) {
		// Hold the sign-ins together, so their link decisions race.
		time.Sleep(100 * time.Millisecond)
		mu.Lock()
		defer mu.Unlock()

		return signin.Link(users[req.Identity.Subject], false), nil
	}})

	const n = 6
	subjects := make([]string, n)
	for i := range n {
		subjects[i] = fmt.Sprintf("idp_pair_%d", i)
		user := createUser(ctx, t, in.Driver, subjects[i]+"@lakeside.edu")
		mu.Lock()
		users[subjects[i]] = user.ID
		mu.Unlock()
	}

	var wg sync.WaitGroup
	errs := make([][2]error, n)
	for i := range n {
		for j, identity := range []*sessioninfo.Identity{lakeside(subjects[i]), riverside(subjects[i])} {
			wg.Go(func() {
				_, _, errs[i][j] = signIn(ctx, in, identity, sessioninfo.ReasonLogin)
			})
		}
	}
	wg.Wait()

	for i, pair := range errs {
		linked := 0
		for _, err := range pair {
			if err == nil {
				linked++

				continue
			}
			assertRefused(t, err, sessioninfo.RefusedIdentityRejected, signin.ErrLinkCrossConnection)
		}
		if linked != 1 {
			t.Errorf("pair %d: %d sign-ins linked, want exactly one of the two connections", i, linked)
		}
		links, err := in.Driver.IdentitiesByUser(ctx, users[subjects[i]])
		if err != nil {
			t.Fatalf("IdentitiesByUser() error = %v", err)
		}
		if len(links) != 1 {
			t.Errorf("pair %d: IdentitiesByUser() = %d links, want 1", i, len(links))
		}
	}
}

func testSignInPolicy(_ context.Context, t *testing.T, h *AuthHarness) {
	tests := []struct {
		name     string
		decision *signin.Decision
		reason   sessioninfo.NewSessionReason
		password bool
		// provision makes the identity unlinked and provisioned by the resolver.
		provision bool
		// events are the auth events the request carries: a step-up completion's.
		events []sessioninfo.AuthEvent
		check  func(t *testing.T, d AuthDriver, err error, user *dbtype.SessionUser)
	}{
		{
			name:     "AllowSignIn signs in",
			decision: signin.Allow(),
			reason:   sessioninfo.ReasonLogin,
			check: func(t *testing.T, _ AuthDriver, err error, _ *dbtype.SessionUser) {
				t.Helper()
				if err != nil {
					t.Errorf("sign-in error = %v, want allowed", err)
				}
			},
		},
		{
			name:     "DenySignIn refuses with the policy's code",
			decision: signin.Deny("sso_required"),
			reason:   sessioninfo.ReasonLogin,
			check: func(t *testing.T, _ AuthDriver, err error, _ *dbtype.SessionUser) {
				t.Helper()
				assertRefused(t, err, "sso_required", signin.ErrSignInDenied)
			},
		},
		{
			name:   "no decision denies with the default code",
			reason: sessioninfo.ReasonLogin,
			check: func(t *testing.T, _ AuthDriver, err error, _ *dbtype.SessionUser) {
				t.Helper()
				assertRefused(t, err, sessioninfo.RefusedByPolicy, signin.ErrSignInDenied)
			},
		},
		{
			name:     "the policy decides a password sign-in too",
			decision: signin.Deny(""),
			reason:   sessioninfo.ReasonLogin,
			password: true,
			check: func(t *testing.T, _ AuthDriver, err error, _ *dbtype.SessionUser) {
				t.Helper()
				assertRefused(t, err, sessioninfo.RefusedByPolicy, signin.ErrSignInDenied)
			},
		},
		{
			name:     "RequireMFA reports the pending MFA for the user, with the factors the policy accepts",
			decision: signin.RequireMFA("email-otp", "totp"),
			reason:   sessioninfo.ReasonLogin,
			check: func(t *testing.T, _ AuthDriver, err error, user *dbtype.SessionUser) {
				t.Helper()
				var pending *signin.PendingSignInError
				if !errors.As(err, &pending) {
					t.Fatalf("sign-in error = %v, want a PendingSignInError", err)
				}
				want := signin.PendingSignInError{Reason: sessioninfo.PendingMFA, UserID: impulse.NullUUIDFromUUID(user.ID), Username: user.Username, Factors: []sessioninfo.AuthMethod{"email-otp", "totp"}}
				if diff := cmp.Diff(want, *pending, cmpopts.EquateEmpty()); diff != "" {
					t.Errorf("PendingSignInError mismatch (-want +got):\n%s", diff)
				}
			},
		},
		{
			name:      "a denied provisioning sign-in keeps the user and its link: the resolver's decision stands",
			decision:  signin.Deny(""),
			reason:    sessioninfo.ReasonLogin,
			provision: true,
			check: func(t *testing.T, d AuthDriver, err error, _ *dbtype.SessionUser) {
				t.Helper()
				assertRefused(t, err, sessioninfo.RefusedByPolicy, signin.ErrSignInDenied)
				user, uerr := d.UserByUserName(t.Context(), "fresh@lakeside.edu")
				if uerr != nil {
					t.Fatalf("UserByUserName() error = %v, want the provisioned user", uerr)
				}
				if link, lerr := d.Identity(t.Context(), sessioninfo.MethodWorkOS, "conn_lakeside", "idp_fresh"); lerr != nil || link.UserID != user.ID {
					t.Errorf("Identity() = %+v, %v; want the link to the provisioned user %v", link, lerr, user.ID)
				}
			},
		},
		{
			name:      "an MFA wait on a provisioning sign-in names the user it provisioned, so the application can send its code",
			decision:  signin.RequireMFA(),
			reason:    sessioninfo.ReasonLogin,
			provision: true,
			check: func(t *testing.T, d AuthDriver, err error, _ *dbtype.SessionUser) {
				t.Helper()
				var pending *signin.PendingSignInError
				if !errors.As(err, &pending) || pending.Reason != sessioninfo.PendingMFA {
					t.Fatalf("sign-in error = %v, want a PendingSignInError for MFA", err)
				}
				user, uerr := d.UserByUserName(t.Context(), "fresh@lakeside.edu")
				if uerr != nil {
					t.Fatalf("UserByUserName() error = %v, want the provisioned user", uerr)
				}
				want := signin.PendingSignInError{Reason: sessioninfo.PendingMFA, UserID: impulse.NullUUIDFromUUID(user.ID), Username: user.Username}
				if diff := cmp.Diff(want, *pending, cmpopts.EquateEmpty()); diff != "" {
					t.Errorf("PendingSignInError mismatch (-want +got):\n%s", diff)
				}
			},
		},
		{
			name:     "a step-up completion is decided again: a RequireMFA naming no factor is satisfied by the completion",
			decision: signin.RequireMFA(),
			reason:   sessioninfo.ReasonStepUp,
			events:   []sessioninfo.AuthEvent{{Method: sessioninfo.MethodWorkOS, Connection: "conn_lakeside"}, {Method: "email-otp"}},
			check: func(t *testing.T, _ AuthDriver, err error, _ *dbtype.SessionUser) {
				t.Helper()
				if err != nil {
					t.Errorf("step-up sign-in error = %v, want the session", err)
				}
			},
		},
		{
			name:     "a step-up completion is decided again: a RequireMFA naming the factor the person gave proceeds",
			decision: signin.RequireMFA("totp", "email-otp"),
			reason:   sessioninfo.ReasonStepUp,
			events:   []sessioninfo.AuthEvent{{Method: sessioninfo.MethodWorkOS, Connection: "conn_lakeside"}, {Method: "email-otp"}},
			check: func(t *testing.T, _ AuthDriver, err error, _ *dbtype.SessionUser) {
				t.Helper()
				if err != nil {
					t.Errorf("step-up sign-in error = %v, want the session", err)
				}
			},
		},
		{
			name:     "a step-up completion is decided again: a RequireMFA for a factor the person did not give holds the sign-in again",
			decision: signin.RequireMFA("totp"),
			reason:   sessioninfo.ReasonStepUp,
			events:   []sessioninfo.AuthEvent{{Method: sessioninfo.MethodWorkOS, Connection: "conn_lakeside"}, {Method: "email-otp"}},
			check: func(t *testing.T, _ AuthDriver, err error, user *dbtype.SessionUser) {
				t.Helper()
				var pending *signin.PendingSignInError
				if !errors.As(err, &pending) {
					t.Fatalf("step-up sign-in error = %v, want a PendingSignInError for the other factor", err)
				}
				want := signin.PendingSignInError{Reason: sessioninfo.PendingMFA, UserID: impulse.NullUUIDFromUUID(user.ID), Username: user.Username, Factors: []sessioninfo.AuthMethod{"totp"}}
				if diff := cmp.Diff(want, *pending, cmpopts.EquateEmpty()); diff != "" {
					t.Errorf("PendingSignInError mismatch (-want +got):\n%s", diff)
				}
			},
		},
		{
			name:     "a step-up completion is decided again: a Deny refuses it with no session",
			decision: signin.Deny("tenant_disabled"),
			reason:   sessioninfo.ReasonStepUp,
			events:   []sessioninfo.AuthEvent{{Method: sessioninfo.MethodWorkOS, Connection: "conn_lakeside"}, {Method: "email-otp"}},
			check: func(t *testing.T, _ AuthDriver, err error, _ *dbtype.SessionUser) {
				t.Helper()
				assertRefused(t, err, "tenant_disabled", signin.ErrSignInDenied)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()

			in := h.New(ctx, t, Auth, AuthConfig{
				Auth: true,
				Resolve: func(context.Context, HookTx, *sessioninfo.NewSessionRequest) (*signin.Resolution, error) {
					return signin.Provision(&signin.NewUser{Username: "fresh@lakeside.edu"}, nil), nil
				},
				Policy: func(_ context.Context, _ HookTx, req *sessioninfo.NewSessionRequest) (*signin.Decision, error) {
					if req.UserID.IsNil() {
						return nil, errors.New("the policy ran before the user was known")
					}

					return tt.decision, nil
				},
			})
			user := createUser(ctx, t, in.Driver, "jane@lakeside.edu")

			var err error
			switch {
			case tt.provision:
				_, _, err = signIn(ctx, in, lakeside("idp_fresh"), tt.reason)
			case tt.password:
				_, err = passwordSignIn(ctx, in, user, tt.reason)
			default:
				mustLink(ctx, t, in.Driver, user.ID, lakeside("idp_jane"))
				_, _, err = signInWithEvents(ctx, in, lakeside("idp_jane"), tt.reason, tt.events)
			}

			tt.check(t, in.Driver, err, user)
		})
	}
}

func testDisabledUserRefused(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true})
	user := createUser(ctx, t, in.Driver, "gone@lakeside.edu")
	mustLink(ctx, t, in.Driver, user.ID, lakeside("idp_gone"))
	if err := in.Driver.DeactivateUser(ctx, user.ID, nil); err != nil {
		t.Fatalf("DeactivateUser() error = %v", err)
	}

	_, _, err := signIn(ctx, in, lakeside("idp_gone"), sessioninfo.ReasonLogin)

	assertRefused(t, err, sessioninfo.RefusedUserDisabled, signin.ErrUserDisabled)
}

func testProvisionUsernameTaken(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true, Resolve: func(context.Context, HookTx, *sessioninfo.NewSessionRequest) (*signin.Resolution, error) {
		return signin.Provision(&signin.NewUser{Username: "taken@lakeside.edu"}, nil), nil
	}})
	createUser(ctx, t, in.Driver, "taken@lakeside.edu")

	_, _, err := signIn(ctx, in, lakeside("idp_dup"), sessioninfo.ReasonLogin)

	if !httpio.HasConflict(err) {
		t.Errorf("sign-in error = %v, want Conflict for the taken username", err)
	}
	assertNoLink(ctx, t, in.Driver, lakeside("idp_dup"))
}

func testConcurrentFirstSignIn(ctx context.Context, t *testing.T, h *AuthHarness) {
	var user *dbtype.SessionUser
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true, Resolve: func(context.Context, HookTx, *sessioninfo.NewSessionRequest) (*signin.Resolution, error) {
		// Hold the window between the lookup and the link open, so the sign-ins race.
		time.Sleep(100 * time.Millisecond)

		return signin.Link(user.ID, false), nil
	}})
	user = createUser(ctx, t, in.Driver, "race@lakeside.edu")

	const n = 4
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := range n {
		wg.Go(func() {
			_, req, err := signIn(ctx, in, lakeside("idp_race"), sessioninfo.ReasonLogin)
			if err == nil && req.UserID != user.ID {
				err = errors.Newf("signed in to %v, want %v", req.UserID, user.ID)
			}
			errs[i] = err
		})
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Errorf("sign-in %d error = %v, want every racing sign-in to succeed", i, err)
		}
	}
	links, err := in.Driver.IdentitiesByUser(ctx, user.ID)
	if err != nil {
		t.Fatalf("IdentitiesByUser() error = %v", err)
	}
	if len(links) != 1 {
		t.Errorf("IdentitiesByUser() = %d links, want exactly 1", len(links))
	}
}

func testConcurrentFirstProvision(ctx context.Context, t *testing.T, h *AuthHarness) {
	const username = "provisioned-race@lakeside.edu"
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true, Resolve: func(context.Context, HookTx, *sessioninfo.NewSessionRequest) (*signin.Resolution, error) {
		// Hold the window between the lookup and the insert open, so the sign-ins race.
		time.Sleep(100 * time.Millisecond)

		return signin.Provision(&signin.NewUser{Username: username}, nil), nil
	}})

	const n = 4
	var wg sync.WaitGroup
	ids := make([]impulse.UUID, n)
	errs := make([]error, n)
	for i := range n {
		wg.Go(func() {
			_, req, err := signIn(ctx, in, lakeside("idp_provision_race"), sessioninfo.ReasonLogin)
			if err == nil {
				ids[i] = req.UserID
			}
			errs[i] = err
		})
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Errorf("sign-in %d error = %v, want every racing sign-in to succeed: the loser finds the winner's link", i, err)
		}
	}
	user, err := in.Driver.UserByUserName(ctx, username)
	if err != nil {
		t.Fatalf("UserByUserName() error = %v", err)
	}
	for i, id := range ids {
		if errs[i] == nil && id != user.ID {
			t.Errorf("sign-in %d signed in to %v, want the one provisioned user %v", i, id, user.ID)
		}
	}
	links, err := in.Driver.IdentitiesByUser(ctx, user.ID)
	if err != nil {
		t.Fatalf("IdentitiesByUser() error = %v", err)
	}
	if len(links) != 1 {
		t.Errorf("IdentitiesByUser() = %d links, want exactly 1", len(links))
	}
}

// firstSignInRacer is the context key of a racing sign-in's number.
type firstSignInRacer struct{}

// firstSignInRace orders racing first sign-ins of one identity, from inside a hook each
// of them runs, into the race a database loses whose transactions read what others
// committed meanwhile. Every sign-in has read the identity as linked to no user before
// any of them is decided: the first to reach the hook waits there until every racer
// has, and then goes on alone. The others wait until they are let go (letGo), by when
// the first has written what they are to read. A sign-in is held once: where its
// resolution runs once more, of the flow's own accord or because the database ended its
// transaction, the hook answers at once.
//
// Under a driver whose transactions run at read committed (AuthHarness.ReadCommitted)
// the racers are all held inside their transactions together, so the waits are long,
// and check fails the case where one of them ran out: the case would have passed
// without the race it is for. Of any other driver nothing is asked: each wait ends by
// itself after a short while, so a database under which the sign-ins do not all reach
// the hook together cannot stall the case, and whichever commits first, the others
// find its link.
type firstSignInRace struct {
	racers int
	// together is how long the first racer waits for the others, apart how long the
	// others wait to be let go, and must says the race has to happen.
	together time.Duration
	apart    time.Duration
	must     bool
	mu       sync.Mutex
	held     map[int]bool
	all      chan struct{}
	gone     chan struct{}
	once     sync.Once
	missed   atomic.Bool
}

func newFirstSignInRace(h *AuthHarness, racers int) *firstSignInRace {
	r := &firstSignInRace{racers: racers, together: 2 * time.Second, apart: 5 * time.Second, held: make(map[int]bool, racers), all: make(chan struct{}), gone: make(chan struct{})}
	if h.ReadCommitted {
		r.together, r.apart, r.must = 30*time.Second, 30*time.Second, true
	}

	return r
}

// racing is ctx for the racing sign-in numbered racer: its hooks are called with it,
// which is how hold tells the sign-ins apart.
func (r *firstSignInRace) racing(ctx context.Context, racer int) context.Context {
	return context.WithValue(ctx, firstSignInRacer{}, racer)
}

// hold is what a racer's hook waits out before it answers, the first time the racer
// reaches it: the first racer to reach it waits until every racer has, and the others
// until they are let go.
func (r *firstSignInRace) hold(ctx context.Context) error {
	racer, ok := ctx.Value(firstSignInRacer{}).(int)
	if !ok {
		return errors.New("the hook was not called with its sign-in's context")
	}
	r.mu.Lock()
	again := r.held[racer]
	r.held[racer] = true
	first := !again && len(r.held) == 1
	if !again && len(r.held) == r.racers {
		close(r.all)
	}
	r.mu.Unlock()

	met := true
	switch {
	case again:
	case first:
		met = waitAWhile(r.all, r.together)
	default:
		met = waitAWhile(r.gone, r.apart)
	}
	if !met {
		r.missed.Store(true)
	}

	return nil
}

// letGo lets the racers go that wait for the first: it has written what they are to
// read, or its sign-in has returned.
func (r *firstSignInRace) letGo() {
	r.once.Do(func() {
		close(r.gone)
	})
}

// check fails t where the race had to happen and a racer waited out its limit instead.
func (r *firstSignInRace) check(t *testing.T) {
	t.Helper()

	if r.must && r.missed.Load() {
		t.Errorf("the racing sign-ins were not held inside their transactions together: a wait ran out, so the case did not see the race it is for")
	}
}

// waitAWhile waits for done, and no longer than limit: false where the limit came
// first.
func waitAWhile(done <-chan struct{}, limit time.Duration) bool {
	select {
	case <-done:
		return true
	case <-time.After(limit):
		return false
	}
}

// testFirstSignInRaceReadsTheWinner races first Google sign-ins of one person so that
// the losers' rules read the winner's account, committed since they read the identity
// as unlinked. That account is the person's own, made a moment ago through this very
// identity, so no loser is refused beside it: each runs once more and finds the
// winner's link. Without the second read of the link a loser is refused where its
// transaction reads what the winner committed: by the rule that provisions under the
// vouched address, as beside an account the address names, and by the standard rule,
// as a second identity on the name.
func testFirstSignInRaceReadsTheWinner(ctx context.Context, t *testing.T, h *AuthHarness) {
	const address = "race@lakeside.edu"
	tests := []struct {
		name     string
		accounts Accounts
		answer   func(req *sessioninfo.NewSessionRequest) *signin.Resolution
	}{
		{
			name:     "through a registration's own rule that names the new account by the address Google vouches for",
			accounts: NoStandardRule,
			answer: func(req *sessioninfo.NewSessionRequest) *signin.Resolution {
				return signin.Provision(&signin.NewUser{Username: req.Identity.Email}, nil)
			},
		},
		{
			name:     "through the standard rule of a method open to sign-up",
			accounts: Open,
			answer: func(*sessioninfo.NewSessionRequest) *signin.Resolution {
				return signin.Standard()
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			const racers = 3
			race := newFirstSignInRace(h, racers)
			in := h.New(ctx, t, Auth, AuthConfig{Auth: true, Accounts: tt.accounts, Resolve: func(ctx context.Context, _ HookTx, req *sessioninfo.NewSessionRequest) (*signin.Resolution, error) {
				if err := race.hold(ctx); err != nil {
					return nil, err
				}

				return tt.answer(req), nil
			}})

			var wg sync.WaitGroup
			ids := make([]impulse.UUID, racers)
			errs := make([]error, racers)
			for i := range racers {
				wg.Go(func() {
					// The first sign-in to return is the one that was decided alone: its
					// account stands, for the others' rules to read.
					defer race.letGo()

					_, req, err := signIn(race.racing(ctx, i), in, google("google-race", address), sessioninfo.ReasonLogin)
					if err == nil {
						ids[i] = req.UserID
					}
					errs[i] = err
				})
			}
			wg.Wait()

			race.check(t)
			for i, err := range errs {
				if err != nil {
					t.Errorf("sign-in %d error = %v, want every racing sign-in to succeed: the loser finds the winner's link", i, err)
				}
			}
			user, err := in.Driver.UserByUserName(ctx, address)
			if err != nil {
				t.Fatalf("UserByUserName() error = %v", err)
			}
			for i, id := range ids {
				if errs[i] == nil && id != user.ID {
					t.Errorf("sign-in %d signed in to %v, want the one account made %v", i, id, user.ID)
				}
			}
			links, err := in.Driver.IdentitiesByUser(ctx, user.ID)
			if err != nil {
				t.Fatalf("IdentitiesByUser() error = %v", err)
			}
			if len(links) != 1 {
				t.Errorf("IdentitiesByUser() = %d links, want exactly 1", len(links))
			}
		})
	}
}

// testInvitedFirstSignInRace races the two first sign-ins of an invited person through
// a method that is invite only, both carrying the invitation, so that the loser finds
// the invitation used by the winner. Both have read that no account stands under the
// sign-in name when the winner is decided: the standard rule then asks for the
// directory's declaration, which is where they are held. The loser is let go once the
// winner has consumed the invitation and made its account, and its own consumption
// finds no live invitation once the winner has committed. The invitation was accepted
// for this very person, a moment ago, so the loser is not told that it has expired: it
// runs once more and finds the winner's link. The identity is a directory's that does
// not vouch for its address, under a sign-in name that is no address of the account's,
// so nothing the loser reads but the invitation is the winner's, early or late.
func testInvitedFirstSignInRace(ctx context.Context, t *testing.T, h *AuthHarness) {
	const (
		address = "invited-race@lakeside.edu"
		racers  = 2
	)
	race := newFirstSignInRace(h, racers)
	in := h.New(ctx, t, Auth, AuthConfig{
		Auth: true, Accounts: InviteOnly,
		Admission: &DirectoryAdmission{Directories: func(ctx context.Context, _ HookTx, _ signin.Directory) ([]signin.DeclaredDirectory, error) {
			// No tenant declares the directory, so the method decides: invite only.
			return nil, race.hold(ctx)
		}},
		Accept: func(context.Context, HookTx, impulse.UUID, string, *sessioninfo.Invitation) (func(context.Context), error) {
			// The winner has consumed the invitation and written its account and link,
			// and has not committed.
			race.letGo()

			return nil, nil
		},
	})
	link := insertInvitation(ctx, t, in.Driver, address, "lakeside", []string{"Teacher"}, tokenHash(1))
	username := unverifiedAddress(address).SignInName

	var wg sync.WaitGroup
	ids := make([]impulse.UUID, racers)
	errs := make([]error, racers)
	for i := range racers {
		wg.Go(func() {
			defer race.letGo()

			identity := unverifiedAddress(address)
			req := &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonLogin, Username: identity.SignInName, Identity: identity, Invitation: invitationOf(link)}
			errs[i] = signInRequest(race.racing(ctx, i), in, req)
			ids[i] = req.UserID
		})
	}
	wg.Wait()

	race.check(t)
	for i, err := range errs {
		if err != nil {
			t.Errorf("sign-in %d error = %v, want both racing sign-ins of the invited person signed in: the loser finds the winner's link", i, err)
		}
	}
	user, err := in.Driver.UserByUserName(ctx, username)
	if err != nil {
		t.Fatalf("UserByUserName() error = %v", err)
	}
	for i, id := range ids {
		if errs[i] == nil && id != user.ID {
			t.Errorf("sign-in %d signed in to %v, want the one account made %v", i, id, user.ID)
		}
	}
	links, err := in.Driver.IdentitiesByUser(ctx, user.ID)
	if err != nil {
		t.Fatalf("IdentitiesByUser() error = %v", err)
	}
	if len(links) != 1 {
		t.Errorf("IdentitiesByUser() = %d links, want exactly 1", len(links))
	}
	if h.MailLinkConsumedAt(ctx, t, in.Raw, tokenHash(1)) == nil {
		t.Errorf("the invitation is still live, want it accepted by the sign-in that won")
	}
}

// testWaitingFirstSignInRace races the two first sign-ins through Google of an invited
// person through a method that is invite only, as testInvitedFirstSignInRace does, where
// neither sign-in carries the invitation and each is handed it as one that waits for the
// address Google vouched for (signinflow.Rules.Waiting): each takes it as its own. Both
// are held where the standard rule asks for the directory's declaration, and the loser
// is let go once the winner has consumed the invitation and made its account. Whatever
// the loser's run then meets (the invitation used, the winner's address or link, or a
// conflict), the resolution runs again and finds the winner's link: both are signed in
// to the one account, which has one link, and the invitation is accepted.
func testWaitingFirstSignInRace(ctx context.Context, t *testing.T, h *AuthHarness) {
	const (
		address = "waiting-race@lakeside.edu"
		racers  = 2
	)
	race := newFirstSignInRace(h, racers)
	var link *dbtype.MailLink
	in := h.New(ctx, t, Auth, AuthConfig{
		Auth: true, Accounts: InviteOnly,
		Admission: &DirectoryAdmission{Directories: func(ctx context.Context, _ HookTx, _ signin.Directory) ([]signin.DeclaredDirectory, error) {
			// No tenant declares the directory, so the method decides: invite only.
			return nil, race.hold(ctx)
		}},
		Accept: func(context.Context, HookTx, impulse.UUID, string, *sessioninfo.Invitation) (func(context.Context), error) {
			// The winner has consumed the invitation and written its account and link,
			// and has not committed.
			race.letGo()

			return nil, nil
		},
		Waiting: func() []*sessioninfo.Invitation {
			return []*sessioninfo.Invitation{invitationOf(link)}
		},
	})
	link = insertInvitation(ctx, t, in.Driver, address, "lakeside", []string{"Teacher"}, tokenHash(1))

	var wg sync.WaitGroup
	ids := make([]impulse.UUID, racers)
	errs := make([]error, racers)
	for i := range racers {
		wg.Go(func() {
			defer race.letGo()

			identity := google("g-waiting", address)
			req := &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonLogin, Username: identity.SignInName, Identity: identity}
			errs[i] = signInRequest(race.racing(ctx, i), in, req)
			ids[i] = req.UserID
		})
	}
	wg.Wait()

	race.check(t)
	for i, err := range errs {
		if err != nil {
			t.Errorf("sign-in %d error = %v, want both racing sign-ins of the invited person signed in: the loser finds the winner's link", i, err)
		}
	}
	user, err := in.Driver.UserByUserName(ctx, address)
	if err != nil {
		t.Fatalf("UserByUserName() error = %v", err)
	}
	for i, id := range ids {
		if errs[i] == nil && id != user.ID {
			t.Errorf("sign-in %d signed in to %v, want the one account made %v", i, id, user.ID)
		}
	}
	links, err := in.Driver.IdentitiesByUser(ctx, user.ID)
	if err != nil {
		t.Fatalf("IdentitiesByUser() error = %v", err)
	}
	if len(links) != 1 {
		t.Errorf("IdentitiesByUser() = %d links, want exactly 1", len(links))
	}
	if h.MailLinkConsumedAt(ctx, t, in.Raw, tokenHash(1)) == nil {
		t.Errorf("the invitation is still live, want it accepted by the sign-in that won")
	}
}

func testLinkManagement(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true})
	sso := createUser(ctx, t, in.Driver, "sso@lakeside.edu")
	pat := passwordUser(ctx, t, in.Driver, "pat@lakeside.edu")

	first := mustLink(ctx, t, in.Driver, sso.ID, lakeside("idp_a"))
	if _, err := in.Driver.LinkIdentity(ctx, pat.ID, lakeside("idp_a"), ""); !httpio.HasConflict(err) {
		t.Errorf("LinkIdentity() of a linked identity error = %v, want Conflict", err)
	}
	if _, err := in.Driver.LinkIdentity(ctx, sso.ID, &sessioninfo.Identity{Method: sessioninfo.MethodPassword, Subject: sso.ID.String()}, ""); !httpio.HasBadRequest(err) {
		t.Errorf("LinkIdentity() of a password identity error = %v, want BadRequest", err)
	}

	err := in.Driver.UnlinkIdentity(ctx, first.ID, everyLinkSignsIn, nil)
	if !errors.Is(err, dbtype.ErrLastSignInMethod) || !httpio.HasConflict(err) {
		t.Errorf("UnlinkIdentity() of a password-less user's only identity error = %v, want ErrLastSignInMethod (Conflict)", err)
	}

	second := mustLink(ctx, t, in.Driver, sso.ID, &sessioninfo.Identity{Method: sessioninfo.MethodAzure, Connection: "tenant-1", Subject: "oid-1"})
	links, err := in.Driver.IdentitiesByUser(ctx, sso.ID)
	if err != nil || len(links) != 2 || links[0].ID != first.ID || links[1].ID != second.ID {
		t.Fatalf("IdentitiesByUser() = %v, %v; want both links, oldest first", links, err)
	}
	// A link is read by its id, as the list holds it.
	if got, err := in.Driver.IdentityByID(ctx, second.ID); err != nil || got.ID != second.ID || got.UserID != sso.ID || got.Method != sessioninfo.MethodAzure || got.Connection != "tenant-1" {
		t.Errorf("IdentityByID() = %+v, %v; want the Entra link of the account", got, err)
	}
	if _, err := in.Driver.IdentityByID(ctx, impulse.Must(impulse.NewUUID())); !httpio.HasNotFound(err) {
		t.Errorf("IdentityByID() of an id no link holds error = %v, want NotFound", err)
	}
	if err := in.Driver.UnlinkIdentity(ctx, first.ID, everyLinkSignsIn, nil); err != nil {
		t.Errorf("UnlinkIdentity() with another identity left error = %v", err)
	}
	if err := in.Driver.UnlinkIdentity(ctx, second.ID, everyLinkSignsIn, nil); !errors.Is(err, dbtype.ErrLastSignInMethod) {
		t.Errorf("UnlinkIdentity() of the remaining identity error = %v, want ErrLastSignInMethod", err)
	}

	patLink := mustLink(ctx, t, in.Driver, pat.ID, lakeside("idp_pat"))
	if err := in.Driver.UnlinkIdentity(ctx, patLink.ID, everyLinkSignsIn, nil); err != nil {
		t.Errorf("UnlinkIdentity() of a user that has a password error = %v, want removed", err)
	}
	if err := in.Driver.UnlinkIdentity(ctx, patLink.ID, everyLinkSignsIn, nil); !httpio.HasNotFound(err) {
		t.Errorf("UnlinkIdentity() of a removed link error = %v, want NotFound", err)
	}
	if _, err := in.Driver.IdentityByID(ctx, patLink.ID); !httpio.HasNotFound(err) {
		t.Errorf("IdentityByID() of a removed link error = %v, want NotFound", err)
	}
}

// testUnlinkKeepsAMeansOfSignIn pins the judgment UnlinkIdentity holds a user that has
// no password to: the link goes only while another identity linked to the user is one
// the caller judges a means of sign-in. The last one that counts stays while only
// identities that sign nobody in would remain, however many of those there are; one
// that signs nobody in goes from beside one that counts; and a user that has a password
// may lose any of them, since the password signs them in.
func testUnlinkKeepsAMeansOfSignIn(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true})

	assertKept := func(what string, userID impulse.UUID, err error, want ...*dbtype.SessionIdentity) {
		t.Helper()

		if !errors.Is(err, dbtype.ErrLastSignInMethod) || !httpio.HasConflict(err) {
			t.Errorf("UnlinkIdentity() of %s error = %v, want ErrLastSignInMethod (Conflict)", what, err)
		}
		links := standingLinks(ctx, t, in.Driver, userID)
		if len(links) != len(want) {
			t.Fatalf("IdentitiesByUser() after the refused unlink = %v, want the %d identities the user had", links, len(want))
		}
		for _, link := range want {
			if !slices.Contains(links, link.ID) {
				t.Fatalf("IdentitiesByUser() after the refused unlink = %v, want %v among them", links, link.ID)
			}
		}
	}

	// A user with no password, one identity that still signs them in and one that
	// signs nobody in any more.
	sso := createUser(ctx, t, in.Driver, "sso@lakeside.edu")
	counts := mustLink(ctx, t, in.Driver, sso.ID, lakeside("idp_sso"))
	stale := mustLink(ctx, t, in.Driver, sso.ID, riverside("idp_sso_stale"))
	assertKept("the last identity that signs a password-less user in, with one that signs nobody in remaining",
		sso.ID, in.Driver.UnlinkIdentity(ctx, counts.ID, lakesideSignsIn, nil), counts, stale)
	assertKept("an identity of a password-less user for whom the caller judges nothing", sso.ID, in.Driver.UnlinkIdentity(ctx, stale.ID, nil, nil), counts, stale)

	// Another user's identity that counts is no means of sign-in of this one.
	other := createUser(ctx, t, in.Driver, "other@lakeside.edu")
	mustLink(ctx, t, in.Driver, other.ID, lakeside("idp_other"))
	mustLink(ctx, t, in.Driver, other.ID, lakeside("idp_other_second"))
	assertKept("the last identity that signs a password-less user in, while another user holds ones that count",
		sso.ID, in.Driver.UnlinkIdentity(ctx, counts.ID, lakesideSignsIn, nil), counts, stale)

	// The one that signs nobody in goes from beside the one that counts, which is then
	// the user's last means of sign-in.
	if err := in.Driver.UnlinkIdentity(ctx, stale.ID, lakesideSignsIn, nil); err != nil {
		t.Errorf("UnlinkIdentity() of an identity that signs nobody in, beside one that counts, error = %v", err)
	}
	assertKept("a password-less user's one identity", sso.ID, in.Driver.UnlinkIdentity(ctx, counts.ID, lakesideSignsIn, nil), counts)

	// Identities that sign nobody in keep nobody's way in, however many there are.
	lost := createUser(ctx, t, in.Driver, "lost@lakeside.edu")
	first := mustLink(ctx, t, in.Driver, lost.ID, riverside("idp_lost_a"))
	second := mustLink(ctx, t, in.Driver, lost.ID, riverside("idp_lost_b"))
	assertKept("an identity of a password-less user none of whose others signs them in", lost.ID, in.Driver.UnlinkIdentity(ctx, first.ID, lakesideSignsIn, nil), first, second)

	// A password signs its user in, so the last identity that counts goes, and the one
	// that signs nobody in after it: the judgment is asked about neither.
	pat := passwordUser(ctx, t, in.Driver, "pat@lakeside.edu")
	patCounts := mustLink(ctx, t, in.Driver, pat.ID, lakeside("idp_pat"))
	patStale := mustLink(ctx, t, in.Driver, pat.ID, riverside("idp_pat_stale"))
	if err := in.Driver.UnlinkIdentity(ctx, patCounts.ID, lakesideSignsIn, nil); err != nil {
		t.Errorf("UnlinkIdentity() of the last identity that signs in a user that has a password error = %v, want it removed", err)
	}
	if err := in.Driver.UnlinkIdentity(ctx, patStale.ID, nil, nil); err != nil {
		t.Errorf("UnlinkIdentity() of the one identity of a user that has a password error = %v, want it removed", err)
	}
	if links := standingLinks(ctx, t, in.Driver, pat.ID); len(links) != 0 {
		t.Errorf("IdentitiesByUser() of the user that has a password = %v, want none left", links)
	}
}

// testUnlinksRace holds two unlinks to each other. A user with no password and two
// identities that sign them in may lose either, and never both: each unlink reads the
// other identity, so the two, asked at once, must run one at a time. One goes through,
// the other is refused as the user's last means of sign-in, and the user keeps exactly
// one identity. Several users are raced, since one race may fall the right way by
// chance.
func testUnlinksRace(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true})

	const rounds = 12
	for round := range rounds {
		user := createUser(ctx, t, in.Driver, fmt.Sprintf("unlinks-%d@lakeside.edu", round))
		links := []*dbtype.SessionIdentity{
			mustLink(ctx, t, in.Driver, user.ID, lakeside(fmt.Sprintf("idp_unlinks_a_%d", round))),
			mustLink(ctx, t, in.Driver, user.ID, lakeside(fmt.Sprintf("idp_unlinks_b_%d", round))),
		}

		var wg sync.WaitGroup
		errs := make([]error, len(links))
		for i, link := range links {
			wg.Go(func() {
				errs[i] = in.Driver.UnlinkIdentity(ctx, link.ID, lakesideSignsIn, nil)
			})
		}
		wg.Wait()

		refused := 0
		for _, err := range errs {
			if errors.Is(err, dbtype.ErrLastSignInMethod) {
				refused++
			} else if err != nil {
				t.Fatalf("round %d: UnlinkIdentity() errors = %v; want each to go through or be refused as the last means of sign-in", round, errs)
			}
		}
		if refused != 1 {
			t.Errorf("round %d: UnlinkIdentity() errors = %v; want exactly one of the two refused", round, errs)
		}
		if left := standingLinks(ctx, t, in.Driver, user.ID); len(left) != 1 {
			t.Errorf("round %d: IdentitiesByUser() = %v, want exactly one identity left", round, left)
		}
	}
}

// testPasswordRemoval pins RemoveUserPassword: a password goes from a user that has an
// identity, with the mark that the user must change it, and the user's sessions and
// identities stand; a user with no identity keeps the password (ErrLastSignInMethod, a
// Conflict), since nothing else signs them in; and once the password is gone the
// identity is the last means of sign-in, which an unlink refuses in turn.
func testPasswordRemoval(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true})
	temporary, err := securehash.New(securehash.Argon2()).Hash("temporary")
	if err != nil {
		t.Fatal(err)
	}
	pat, err := in.Driver.CreateUser(ctx, &dbtype.InsertSessionUser{Username: "pat@lakeside.edu", PasswordHash: temporary}, nil)
	if err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}
	h.RequirePasswordChange(ctx, t, in.Raw, pat.ID)
	session, err := in.Driver.InsertSession(ctx, newInsertSession(pat.Username), &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonLogin, Username: pat.Username, UserID: pat.ID})
	if err != nil {
		t.Fatalf("InsertSession() error = %v", err)
	}

	assertKept := func(what string, err error) {
		t.Helper()

		if !errors.Is(err, dbtype.ErrLastSignInMethod) || !httpio.HasConflict(err) {
			t.Errorf("RemoveUserPassword() of %s error = %v, want ErrLastSignInMethod (Conflict)", what, err)
		}
		if kept, err := in.Driver.User(ctx, pat.ID); err != nil || !sameHash(kept.PasswordHash, temporary) || !kept.PasswordChangeRequired {
			t.Fatalf("User() after the refused removal = %+v, %v; want the password and its mark as they were", kept, err)
		}
	}

	// No identity: the password is the user's one means of sign-in, and it stays.
	assertKept("a user with no identity", in.Driver.RemoveUserPassword(ctx, pat.ID, nil, nil))

	// An identity counts only when the caller names it: the caller judges which of the
	// user's identities can still sign them in, and the driver holds the removal to
	// those. One it does not name is no means of sign-in, an identity that does not
	// exist is none, and neither is another user's.
	stale := mustLink(ctx, t, in.Driver, pat.ID, riverside("idp_pat_stale"))
	other := createUser(ctx, t, in.Driver, "other@lakeside.edu")
	others := mustLink(ctx, t, in.Driver, other.ID, lakeside("idp_other"))
	assertKept("a user whose one identity the caller does not name", in.Driver.RemoveUserPassword(ctx, pat.ID, nil, nil))
	assertKept("a user for whom the caller names an identity that does not exist", in.Driver.RemoveUserPassword(ctx, pat.ID, []impulse.UUID{impulse.Must(impulse.NewUUID())}, nil))
	assertKept("a user for whom the caller names another user's identity", in.Driver.RemoveUserPassword(ctx, pat.ID, []impulse.UUID{others.ID}, nil))
	assertKept("a user whose one identity the caller does not name, on proof of the password",
		in.Driver.RemoveProvenUserPassword(ctx, pat.ID, mustUser(ctx, t, in.Driver, pat.ID).PasswordHash, []impulse.UUID{others.ID}, nil))
	// The identity the caller names was unlinked since the caller read it.
	gone := mustLink(ctx, t, in.Driver, pat.ID, riverside("idp_pat_gone"))
	if err := in.Driver.UnlinkIdentity(ctx, gone.ID, everyLinkSignsIn, nil); err != nil {
		t.Fatalf("UnlinkIdentity() error = %v", err)
	}
	assertKept("a user whose named identity was unlinked meanwhile", in.Driver.RemoveUserPassword(ctx, pat.ID, []impulse.UUID{gone.ID}, nil))
	if err := in.Driver.UnlinkIdentity(ctx, stale.ID, everyLinkSignsIn, nil); err != nil {
		t.Fatalf("UnlinkIdentity() error = %v", err)
	}

	// One named identity that still stands is enough, whatever else is named.
	link := mustLink(ctx, t, in.Driver, pat.ID, lakeside("idp_pat"))
	if err := in.Driver.RemoveUserPassword(ctx, pat.ID, []impulse.UUID{gone.ID, link.ID}, nil); err != nil {
		t.Fatalf("RemoveUserPassword() of a user with an identity the caller names error = %v", err)
	}
	removed, err := in.Driver.User(ctx, pat.ID)
	if err != nil {
		t.Fatalf("User() error = %v", err)
	}
	if removed.PasswordHash != nil || removed.PasswordChangeRequired || !removed.CreatedAt.Equal(pat.CreatedAt) {
		t.Errorf("User() after the removal = %+v, want no password, no mark and the creation time kept", removed)
	}
	if standing := mustSession(ctx, t, in.Driver, session); standing.Expired {
		t.Error("the user's session ended with the password, want it to stand")
	}
	if links, err := in.Driver.IdentitiesByUser(ctx, pat.ID); err != nil || len(links) != 1 || links[0].ID != link.ID {
		t.Errorf("IdentitiesByUser() after the removal = %v, %v; want the one identity", links, err)
	}

	// The identity is now the last means of sign-in, and there is no password left to remove.
	if err := in.Driver.UnlinkIdentity(ctx, link.ID, everyLinkSignsIn, nil); !errors.Is(err, dbtype.ErrLastSignInMethod) {
		t.Errorf("UnlinkIdentity() of the identity left after the removal error = %v, want ErrLastSignInMethod", err)
	}
	if err := in.Driver.RemoveUserPassword(ctx, pat.ID, []impulse.UUID{link.ID}, nil); !httpio.HasBadRequest(err) {
		t.Errorf("RemoveUserPassword() of a user that has no password error = %v, want BadRequest", err)
	}
	if err := in.Driver.RemoveUserPassword(ctx, impulse.Must(impulse.NewUUID()), []impulse.UUID{link.ID}, nil); !httpio.HasNotFound(err) {
		t.Errorf("RemoveUserPassword() of an unknown user error = %v, want NotFound", err)
	}
}

// testPasswordRemovalRacesUnlink holds the two refusals to each other. A user who holds
// a password and one identity may lose either, and never both: the removal of the
// password reads the identities and the unlinking reads the password, so the two, asked
// at once, must run one at a time. One goes through, the other is refused as the user's
// last means of sign-in, and the user is left with exactly one of the two. Several users
// are raced, since one race may fall the right way by chance.
func testPasswordRemovalRacesUnlink(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true})

	const rounds = 12
	for round := range rounds {
		user := passwordUser(ctx, t, in.Driver, fmt.Sprintf("race-%d@lakeside.edu", round))
		link := mustLink(ctx, t, in.Driver, user.ID, lakeside(fmt.Sprintf("idp_race_%d", round)))

		var (
			wg        sync.WaitGroup
			removeErr error
			unlinkErr error
		)
		wg.Go(func() {
			removeErr = in.Driver.RemoveUserPassword(ctx, user.ID, []impulse.UUID{link.ID}, nil)
		})
		wg.Go(func() {
			unlinkErr = in.Driver.UnlinkIdentity(ctx, link.ID, everyLinkSignsIn, nil)
		})
		wg.Wait()

		refused := 0
		for _, err := range []error{removeErr, unlinkErr} {
			if errors.Is(err, dbtype.ErrLastSignInMethod) {
				refused++
			} else if err != nil {
				t.Fatalf("round %d: RemoveUserPassword() error = %v, UnlinkIdentity() error = %v; want each to go through or be refused as the last means of sign-in", round, removeErr, unlinkErr)
			}
		}
		if refused != 1 {
			t.Errorf("round %d: RemoveUserPassword() error = %v, UnlinkIdentity() error = %v; want exactly one of the two refused", round, removeErr, unlinkErr)
		}
		left, err := in.Driver.User(ctx, user.ID)
		if err != nil {
			t.Fatalf("User() error = %v", err)
		}
		links, err := in.Driver.IdentitiesByUser(ctx, user.ID)
		if err != nil {
			t.Fatalf("IdentitiesByUser() error = %v", err)
		}
		if means := len(links); left.PasswordHash != nil && means != 0 || left.PasswordHash == nil && means != 1 {
			t.Errorf("round %d: the user is left with a password = %t and %d identities, want exactly one means of sign-in", round, left.PasswordHash != nil, means)
		}
	}
}

func testDeleteUserDeletesLinks(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true})
	sso := createUser(ctx, t, in.Driver, "gone@lakeside.edu")
	other := createUser(ctx, t, in.Driver, "stays@lakeside.edu")
	mustLink(ctx, t, in.Driver, sso.ID, lakeside("idp_gone"))
	mustLink(ctx, t, in.Driver, sso.ID, &sessioninfo.Identity{Method: sessioninfo.MethodAzure, Connection: "tenant-1", Subject: "oid-gone"})
	kept := mustLink(ctx, t, in.Driver, other.ID, lakeside("idp_stays"))

	if err := in.Driver.DeleteUser(ctx, sso.ID, nil); err != nil {
		t.Fatalf("DeleteUser() of a linked user error = %v", err)
	}

	assertNoLink(ctx, t, in.Driver, lakeside("idp_gone"))
	if links, err := in.Driver.IdentitiesByUser(ctx, sso.ID); err != nil || len(links) != 0 {
		t.Errorf("IdentitiesByUser() of the deleted user = %v, %v; want none", links, err)
	}
	if link, err := in.Driver.Identity(ctx, sessioninfo.MethodWorkOS, "conn_lakeside", "idp_stays"); err != nil || link.ID != kept.ID {
		t.Errorf("Identity() of another user's link = %v, %v; want it kept", link, err)
	}
	if err := in.Driver.DeleteUser(ctx, sso.ID, nil); !httpio.HasNotFound(err) {
		t.Errorf("DeleteUser() of a deleted user error = %v, want NotFound", err)
	}
}

func testDestroyUserSessions(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true, Impersonation: true})
	jane := createUser(ctx, t, in.Driver, "jane@lakeside.edu")
	other := createUser(ctx, t, in.Driver, "other@lakeside.edu")

	start := func(user *dbtype.SessionUser, username string) impulse.UUID {
		t.Helper()
		id, err := in.Driver.InsertSession(ctx, newInsertSession(username), &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonLogin, Username: username, UserID: user.ID})
		if err != nil {
			t.Fatalf("InsertSession() error = %v", err)
		}

		return id
	}
	impersonate := func(actor string, principal accesstypes.Principal, userID impulse.UUID, username string) impulse.UUID {
		t.Helper()
		imp := dbtype.NewInsertImpersonation(&sessioninfo.Impersonation{Actor: actor, Principal: principal, ExpiresAt: time.Now().Add(time.Hour)})
		id, err := in.Driver.InsertImpersonatedSession(ctx, newInsertSession(username), &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonImpersonation, Username: username, UserID: userID}, imp)
		if err != nil {
			t.Fatalf("InsertImpersonatedSession() error = %v", err)
		}

		return id
	}

	// A session row carrying jane's username but another user's ID (a rename in
	// flight, a recycled name) is not jane's: the key is UserId.
	janeOwn := start(jane, jane.Username)
	janeRenamed := start(jane, "jane-old@lakeside.edu")
	borrowedName := start(other, jane.Username)
	ofJane := impersonate("admin@lakeside.edu", accesstypes.UserPrincipal(accesstypes.User(jane.ID.String())), jane.ID, jane.Username)
	byJane := impersonate(jane.Username, accesstypes.RolePrincipal("Viewer"), impulse.NilUUID, jane.Username)

	if err := in.Driver.DestroyUserSessions(ctx, jane.ID); err != nil {
		t.Fatalf("DestroyUserSessions() error = %v", err)
	}

	for _, tc := range []struct {
		name        string
		id          impulse.UUID
		wantExpired bool
	}{
		{"jane's own session", janeOwn, true},
		{"jane's session under an old username", janeRenamed, true},
		{"the user-principal impersonation of jane", ofJane, true},
		{"the session jane holds as a local actor", byJane, true},
		{"another user's session under jane's username", borrowedName, false},
	} {
		if got := mustSession(ctx, t, in.Driver, tc.id).Expired; got != tc.wantExpired {
			t.Errorf("%s: Expired = %v, want %v", tc.name, got, tc.wantExpired)
		}
	}
	for _, id := range []impulse.UUID{ofJane, byJane} {
		imp := mustSession(ctx, t, in.Driver, id).Impersonation
		if imp == nil || imp.EndReason == nil || *imp.EndReason != string(sessioninfo.ImpersonationEndedByRevocation) {
			t.Errorf("impersonation record of %v = %+v, want ended Revoked", id, imp)
		}
	}
}

func testAppendAuthEvent(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true, AuthEvents: true})
	user := createUser(ctx, t, in.Driver, "jane@lakeside.edu")
	mustLink(ctx, t, in.Driver, user.ID, lakeside("idp_jane"))

	id, _, err := signIn(ctx, in, lakeside("idp_jane"), sessioninfo.ReasonLogin)
	if err != nil {
		t.Fatalf("sign-in error = %v", err)
	}

	signedIn := mustSession(ctx, t, in.Driver, id)

	// A step-up with a time (a past one: the database refuses a future one) is recorded
	// at that time, which becomes the session's authentication time.
	stepUp := time.Now().Add(-time.Minute).Truncate(time.Millisecond)
	if err := in.Driver.AppendAuthEvent(ctx, id, &sessioninfo.AuthEvent{Method: "email-otp", At: stepUp}); err != nil {
		t.Fatalf("AppendAuthEvent() error = %v", err)
	}
	sess := mustSession(ctx, t, in.Driver, id)
	want := []sessioninfo.AuthEvent{
		{Method: sessioninfo.MethodWorkOS, Connection: "conn_lakeside", IDPAMR: []string{"mfa"}, At: signedIn.CreatedAt},
		{Method: "email-otp", At: stepUp},
	}
	if diff := cmp.Diff(want, sess.AuthEvents, eventsOpts); diff != "" {
		t.Errorf("Session().AuthEvents mismatch (-want +got):\n%s", diff)
	}
	if sess.AuthenticatedAt == nil || !sess.AuthenticatedAt.Equal(stepUp) {
		t.Errorf("Session().AuthenticatedAt = %v, want the step-up time %v", sess.AuthenticatedAt, stepUp)
	}

	// A step-up without a time is recorded at the database's, and so is the session.
	w := startWindow(h.ClockLead)
	if err := in.Driver.AppendAuthEvent(ctx, id, &sessioninfo.AuthEvent{Method: "totp"}); err != nil {
		t.Fatalf("AppendAuthEvent() without a time error = %v", err)
	}
	w.done()
	sess = mustSession(ctx, t, in.Driver, id)
	if len(sess.AuthEvents) != 3 || sess.AuthEvents[2].Method != "totp" {
		t.Fatalf("Session().AuthEvents = %v, want the step-up appended third", sess.AuthEvents)
	}
	w.assertStamped(t, "Session().AuthEvents[2].At", sess.AuthEvents[2].At)
	if sess.AuthenticatedAt == nil {
		t.Fatal("Session().AuthenticatedAt = nil, want the step-up's time")
	}
	assertSameTime(t, "Session().AuthenticatedAt", *sess.AuthenticatedAt, sess.AuthEvents[2].At)

	h.DeleteSession(ctx, t, in.Raw, id)
	if err := in.Driver.AppendAuthEvent(ctx, id, &sessioninfo.AuthEvent{Method: "email-otp"}); !httpio.HasNotFound(err) {
		t.Errorf("AppendAuthEvent() on a missing session error = %v, want NotFound", err)
	}
}
