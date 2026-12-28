//go:build !skipAuth

// The invitations that wait for an address Google vouches for, through the real sign-in
// flow on both backends. A person with no account who signs in through Google, with the
// address an invitation was mailed to, is signed in as if they had opened its link, and
// every other invitation waiting for that address is accepted at that sign-in too, on
// Google's word. An account made ahead for the person, with no password and no sign-in
// linked to it, that nobody has signed in to, counts as no account. A person who already
// has an account accepts each invitation from its link alone, and so does everybody
// signing in any other way: through another
// provider, or through a Google account whose address Google does not answer for. The
// invitation mail says so where the application offers sign-in through Google. The
// skipAuth build tag swaps the verifiers for simulators, so these run against the
// production ones only.

package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/session"
	"github.com/impulseframework/impulse/session/azure"
	"github.com/impulseframework/impulse/session/google"
	"github.com/impulseframework/impulse/session/internal/oidctest"
	"github.com/impulseframework/impulse/session/mail"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/signin"
)

// The tenants the scenarios' invitations seat a person in, and the role they give.
const (
	tenantNorth         = "north"
	tenantSouth         = "south"
	tenantAdministrator = "TenantAdministrator"
	// closedTenant is a tenant the application's acceptance hook seats nobody in: an
	// invitation into it cannot be accepted.
	closedTenant = "closed"
)

// The sentence of the invitation mail that tells a person who did not expect it what
// ignoring it does: where the application offers sign-in through Google, and where it
// does not.
const (
	ignoredWithGoogle    = "If you were not expecting an invitation, ignore this message. Nothing changes, unless you sign in to Lakeside with Google for the first time. That accepts the invitation.\n"
	ignoredWithoutGoogle = "If you were not expecting an invitation, ignore this message. Nothing changes.\n"
)

// waitingShape is what one scenario's application is built with. The zero value is an
// application whose methods are invite only, whose tenants have no directories, and
// which decides every sign-in by the standard account rule.
type waitingShape struct {
	// open says an administrator opened the Google method to sign-up, with the default
	// role Member.
	open bool
	// directories says the application's tenants have directories: the directory
	// admission is set, and the Lakeside tenant has the Lakeside Workspace as its own,
	// with no default seat, so it admits its people by invitation.
	directories bool
	// googleRule says the Google registration has an account rule of the application's
	// own (the hooks' Google resolver).
	googleRule bool
	// noGoogle says the application registers no Google method: it offers sign-in
	// through Microsoft Entra ID and with a password alone.
	noGoogle bool
}

// acceptance is one role the application's acceptance hook gave: to the account named
// username, in tenant.
type acceptance struct {
	username string
	tenant   string
	role     string
}

// waitingApp is an application of one shape: the password method, an Entra registration
// at /entra for one tenant, invite only, and a Google registration at /google that
// admits the Lakeside Workspace and any other Google account. Its acceptance hook gives
// each role of an invitation unless the person holds it already, once the acceptance
// has committed, and seats nobody in the closed tenant.
type waitingApp[Tx any] struct {
	*authApp[Tx]
	entra, google *oidctest.FakeIDP

	mu sync.Mutex
	// handed is how many invitations the hook was handed in acceptances that committed.
	handed int
	// held are the roles the hook gave, in the order it gave them.
	held []acceptance
}

func newWaitingApp[Tx any](ctx context.Context, t *testing.T, be backend[Tx], shape waitingShape) *waitingApp[Tx] {
	t.Helper()

	h := &hooks[Tx]{rows: be.rows}
	db, store := be.newStore(ctx, t)
	entraIDP := oidctest.NewFakeEntra(t, "entra-client")
	googleIDP := oidctest.NewFakeIDP(t, "google-client")
	recorder := &mail.Recorder{}
	auth, err := session.NewAuth[appSessionData, appUserData](withCustomData(t, store, h), cookieKey, session.NoSuperAdministrators(),
		session.MailSettings{Sender: recorder, Application: "Lakeside", LoginURL: "https://app.example/login"})
	if err != nil {
		t.Fatalf("session.NewAuth() error = %v", err)
	}
	a := &waitingApp[Tx]{entra: entraIDP, google: googleIDP}
	auth.SetSignInPolicy(h.signInPolicy)
	auth.SetInvitationAccepted(a.accepted)
	// The default role of an open method is written as the new user's membership row,
	// in the transaction that makes the account, where the session's custom data
	// resolver reads it back for the first session.
	auth.SetSignUpSeated(func(ctx context.Context, tx Tx, userID impulse.UUID, _, _, role string) (func(ctx context.Context), error) {
		return nil, be.rows.addMember(ctx, tx, userID, role)
	})
	if shape.directories {
		auth.SetDirectoryAdmission(be.rows.directoryLookup, seatIn[Tx](&tenantRoles{}))
	}
	password := session.PasswordSignIn(auth)
	entra := azure.SignIn[Tx](auth, "entra", nil, &azure.Config{
		RoleSync: signin.DisableRoleSync(), Authority: entraIDP.Server.URL, Tenants: azure.Tenant(azureTenant),
		ClientID: "entra-client", ClientSecret: "secret", RedirectURL: "https://app.example/entra/callback",
	})
	var workspace *google.Method
	if !shape.noGoogle {
		var rule google.AccountRule[Tx]
		if shape.googleRule {
			rule = h.googleResolver
		}
		googleIssuerMu.Lock()
		issuer := google.IssuerURL
		google.IssuerURL = googleIDP.Server.URL
		workspace = google.SignIn(auth, "google", rule, &google.Config{
			RoleSync: google.DisableRoleSync(), Workspaces: google.Workspaces(google.Workspace("lakeside", hostedDomain), google.AnyGoogleAccount()),
			ClientID: "google-client", ClientSecret: "secret", RedirectURL: "https://app.example/google/callback",
		})
		google.IssuerURL = issuer
		googleIssuerMu.Unlock()
	}

	r := chi.NewRouter()
	mountAuth(r, auth, func(r chi.Router) {
		r.With(auth.ValidateXSRFToken).Post("/login", password.Login())
		r.Get("/entra/login", entra.Login())
		r.Get("/entra/callback", entra.Callback())
		if workspace != nil {
			r.Get("/google/login", workspace.Login())
			r.Get("/google/callback", workspace.Callback())
		}
	})
	server := httptest.NewTLSServer(r)
	t.Cleanup(server.Close)
	a.authApp = &authApp[Tx]{db: db, rows: be.rows, server: server, api: auth.API(), hooks: h, mail: recorder, verified: store.VerifyUserEmail, setEmail: store.SetUserEmail}
	if shape.open {
		openMethod(ctx, t, store, a.api, "google", "Member")
	}
	if shape.directories {
		db.declareTenant(ctx, t, tenantLakeside, false, lakesideWorkspace)
	}

	return a
}

// accepted is the application's acceptance hook. It seats nobody in the closed tenant,
// and refuses with an error the transaction ends on, as a hook does that cannot give
// what the invitation names. Otherwise it gives each of the invitation's roles in the
// invitation's tenant, unless the person holds it there already, once the acceptance has
// committed: a run of the sign-in that was undone gives nothing.
func (a *waitingApp[Tx]) accepted(_ context.Context, _ Tx, _ impulse.UUID, username string, inv *sessioninfo.Invitation) (func(context.Context), error) {
	if inv.TenantID == closedTenant {
		return nil, errors.Newf("the application seats nobody in the tenant %q", closedTenant)
	}
	tenant, roles := inv.TenantID, slices.Clone(inv.RoleNames)

	return func(context.Context) {
		a.mu.Lock()
		defer a.mu.Unlock()

		a.handed++
		for _, role := range roles {
			given := acceptance{username: username, tenant: tenant, role: role}
			if !slices.Contains(a.held, given) {
				a.held = append(a.held, given)
			}
		}
	}, nil
}

// given are how many invitations the hook was handed in acceptances that committed, and
// the roles it gave, in the order it gave them.
func (a *waitingApp[Tx]) given() (handed int, held []acceptance) {
	a.mu.Lock()
	defer a.mu.Unlock()

	return a.handed, slices.Clone(a.held)
}

// assertGiven fails unless the hook was handed handed invitations, and gave exactly the
// roles want, in that order.
func (a *waitingApp[Tx]) assertGiven(t *testing.T, when string, handed int, want ...acceptance) {
	t.Helper()

	gotHanded, held := a.given()
	if gotHanded != handed {
		t.Errorf("invitations the acceptance hook was handed %s = %d, want %d", when, gotHanded, handed)
	}
	if !slices.Equal(held, want) {
		t.Errorf("the roles the acceptance hook gave %s = %+v, want %+v", when, held, want)
	}
}

// invite mails email an invitation into tenant as its administrator, and returns the
// invitation and the token its link carries.
func (a *waitingApp[Tx]) invite(ctx context.Context, t *testing.T, email, tenant string) (inv *sessioninfo.Invitation, token string) {
	t.Helper()

	inv, err := a.api.Invite(ctx, &session.InvitationRequest{Email: email, TenantID: tenant, RoleNames: []string{tenantAdministrator}})
	if err != nil {
		t.Fatalf("Invite(%s into %s) error = %v", email, tenant, err)
	}

	return inv, lastInvitationToken(t, a.mail)
}

// open opens the invitation whose link carries token in b, as the person who follows
// the link does: b carries the invitation from here on.
func (a *waitingApp[Tx]) open(ctx context.Context, b *browser, token string) {
	b.t.Helper()

	b.expect(ctx, http.StatusOK, http.MethodPost, "/invitation", map[string]string{"token": token}, b.xsrfToken())
}

// googleSignIn runs a Google round trip with claims in b and returns where the
// callback sent the browser.
func (a *waitingApp[Tx]) googleSignIn(ctx context.Context, b *browser, claims map[string]any) *url.URL {
	b.t.Helper()

	return b.oidcSignIn(ctx, a.google, "/google", claims)
}

// entraSignIn runs an Entra round trip with claims in b and returns where the callback
// sent the browser.
func (a *waitingApp[Tx]) entraSignIn(ctx context.Context, b *browser, claims map[string]any) *url.URL {
	b.t.Helper()

	return b.oidcSignIn(ctx, a.entra, "/entra", claims)
}

// danaClaims are the ID token claims of Dana's Google account, a Workspace account at
// example.com whose address Google vouches for, under subject sub.
func danaClaims(sub string) map[string]any {
	return googleClaimsAt("example.com", sub, vouchedAddress)
}

// invitedTenant reads the tenant the session read names as the one an invitation the
// person has just accepted seated them in, "" for none. It is told once, so this is the
// first read of the session after the sign-in.
func (b *browser) invitedTenant(ctx context.Context) string {
	b.t.Helper()

	var body struct {
		InvitedTenant string `json:"invitedTenant"`
	}
	if err := json.Unmarshal(b.expect(ctx, http.StatusOK, http.MethodGet, "/authenticated", nil), &body); err != nil {
		b.t.Fatalf("json.Unmarshal() error = %v", err)
	}

	return body.InvitedTenant
}

// TestAuthSeams_WaitingInvitations runs the scenarios of the invitations that wait for an
// address Google vouches for, on each backend.
func TestAuthSeams_WaitingInvitations(t *testing.T) {
	t.Parallel()

	t.Run(postgresBackend.name, func(t *testing.T) {
		t.Parallel()
		runWaitingInvitationSeams(t, postgresBackend)
	})
	t.Run(spannerBackend.name, func(t *testing.T) {
		t.Parallel()
		runWaitingInvitationSeams(t, spannerBackend)
	})
}

func runWaitingInvitationSeams[Tx any](t *testing.T, be backend[Tx]) {
	tests := []struct {
		name string
		run  func(ctx context.Context, t *testing.T, be backend[Tx])
	}{
		{
			name: "a new person's Google sign-in through a method open to sign-up, with an invitation waiting for the address and its link not opened: the account is made with the invitation's roles and the invited address, sign-up's role is not given, the invitation is spent and the application opens in its tenant",
			run:  seamWaitingOpenMethod[Tx],
		},
		{
			name: "a new person's Google sign-in through a method that is invite only, and through a tenant's own directory that admits by invitation, with an invitation waiting and its link not opened: let in with the invitation's roles, where a person nobody invited is still refused",
			run:  seamWaitingInviteOnly[Tx],
		},
		{
			name: "an account that exists accepts nothing without the link: a Google sign-in already linked to it, an account with a password found by the address and confirmed with it, and an account that signs in through another Google account linked a second sign-in each sign in as before, the invitation standing and the hook not run, and the same sign-in accepts it with the link opened",
			run:  seamWaitingAccountStands[Tx],
		},
		{
			name: "a new person with several invitations waiting accepts every one at the sign-in that makes the account, and the application opens in the oldest one's tenant; two that give the same role in the same tenant are both spent and the role is held once; one whose acceptance fails stands while the others are accepted",
			run:  seamWaitingSeveral[Tx],
		},
		{
			name: "the oldest invitation waiting cannot be accepted: with another waiting the person is let in by that one, and with no other the sign-in is refused as it is with none waiting, with no account left behind, the invitation that could not be accepted standing",
			run:  seamWaitingOldestRefused[Tx],
		},
		{
			name: "a provider that does not vouch for the address, and a Google account whose address Google does not answer for, accept nothing: the sign-in is refused as it is with none waiting, and the invitation stands",
			run:  seamWaitingNotVouched[Tx],
		},
		{
			name: "a disabled account made ahead, and an account the application's rule makes disabled, accept nothing: the sign-in is refused and the invitations stand",
			run:  seamWaitingDisabled[Tx],
		},
		{
			name: "a new person who opened one invitation's link, with another waiting, accepts both, and the application opens in the opened one's tenant",
			run:  seamWaitingOpenedOne[Tx],
		},
		{
			name: "an account made ahead with no password and no sign-in, that nobody has signed in to, counts as no account: where tenants have directories it is linked and accepts every invitation waiting at its first Google sign-in, where with none waiting it is not invited, and where tenants have none the link is made as it is with none waiting and the invitations are accepted",
			run:  seamWaitingMadeAhead[Tx],
		},
		{
			name: "an account made ahead that holds another address of the person's, confirmed, accepts every invitation waiting at its first Google sign-in, on Google's word, and keeps its own address, with tenants' directories and without",
			run:  seamWaitingMadeAheadOtherAddress[Tx],
		},
		{
			name: "an account with no password and no sign-in linked to it that the application signs people in to itself is an account: its first Google sign-in accepts nothing without the link, answered as the same sign-in is with no invitation waiting, and the same sign-in accepts it from its link",
			run:  seamWaitingAccountSignedInTo[Tx],
		},
		{
			name: "a sign-in that completes a wait is given no invitation: a first sign-in held for the mailed code has accepted at its first pass, and an invitation sent while it waits still stands after the code completes it",
			run:  seamWaitingHeldSignIn[Tx],
		},
		{
			name: "the invitation mail tells a person who did not expect it that a first sign-in with Google accepts it, where the application offers sign-in through Google, and that nothing changes where it does not",
			run:  seamWaitingMailSentence[Tx],
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tt.run(t.Context(), t, be)
		})
	}
}

// seamWaitingOpenMethod is the scenario "a new person's Google sign-in through a method
// open to sign-up, with an invitation waiting".
func seamWaitingOpenMethod[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newWaitingApp(ctx, t, be, waitingShape{open: true})
	a.invite(ctx, t, vouchedAddress, tenantNorth)

	b := a.browser(t)
	b.prime(ctx)
	assertRedirect(t, a.googleSignIn(ctx, b, danaClaims("g-sub-dana")), "/home", url.Values{})
	signedInAs(ctx, t, b, vouchedAddress)
	if got := b.invitedTenant(ctx); got != tenantNorth {
		t.Errorf("the tenant the session read names = %q, want the invitation's %q", got, tenantNorth)
	}
	if email, verified := b.authenticatedEmail(ctx); email != vouchedAddress || !verified {
		t.Errorf("the account's address = %q (confirmed %v), want the invited %s, confirmed", email, verified, vouchedAddress)
	}
	if got := b.sessionData(ctx).Partner; got != "" {
		t.Errorf("the new account holds %q, want what the invitation gives and not sign-up's default role", got)
	}
	a.assertGiven(t, "after the sign-in", 1, acceptance{username: vouchedAddress, tenant: tenantNorth, role: tenantAdministrator})
	if standing := a.standingInvitations(ctx, t); len(standing) != 0 {
		t.Errorf("standing invitations after the sign-in = %d, want none: it is spent", len(standing))
	}
}

// seamWaitingInviteOnly is the scenario "a new person's Google sign-in through a method
// that is invite only, and through a tenant's own directory that admits by invitation".
func seamWaitingInviteOnly[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	t.Run("a method that is invite only", func(t *testing.T) {
		a := newWaitingApp(ctx, t, be, waitingShape{})
		a.invite(ctx, t, vouchedAddress, tenantNorth)

		stranger := a.browser(t)
		stranger.prime(ctx)
		assertRedirect(t, a.googleSignIn(ctx, stranger, googleClaimsAt("example.com", "g-sub-lee", "lee@example.com")), "/login", url.Values{"code": {"not_invited"}})
		a.assertNoRow(ctx, t, stranger, "lee@example.com")

		b := a.browser(t)
		b.prime(ctx)
		assertRedirect(t, a.googleSignIn(ctx, b, danaClaims("g-sub-dana")), "/home", url.Values{})
		signedInAs(ctx, t, b, vouchedAddress)
		if got := b.invitedTenant(ctx); got != tenantNorth {
			t.Errorf("the tenant the session read names = %q, want the invitation's %q", got, tenantNorth)
		}
		a.assertGiven(t, "after the sign-in", 1, acceptance{username: vouchedAddress, tenant: tenantNorth, role: tenantAdministrator})
		if standing := a.standingInvitations(ctx, t); len(standing) != 0 {
			t.Errorf("standing invitations after the sign-in = %d, want none", len(standing))
		}
	})
	t.Run("a tenant's own directory that admits by invitation", func(t *testing.T) {
		a := newWaitingApp(ctx, t, be, waitingShape{directories: true})
		const dana = "dana@lakeside.edu"
		a.invite(ctx, t, dana, tenantLakeside)

		stranger := a.browser(t)
		stranger.prime(ctx)
		assertRedirect(t, a.googleSignIn(ctx, stranger, googleClaims("sub-grace", sameDirectory)), "/login", url.Values{"code": {"invitation_only"}})
		a.assertNoRow(ctx, t, stranger, sameDirectory)

		b := a.browser(t)
		b.prime(ctx)
		assertRedirect(t, a.googleSignIn(ctx, b, googleClaims("sub-dana", dana)), "/home", url.Values{})
		v := signedInAs(ctx, t, b, dana)
		assertOneLink(t, a.links(ctx, t, v.UserID), "lakeside", tenantLakeside)
		if got := b.invitedTenant(ctx); got != tenantLakeside {
			t.Errorf("the tenant the session read names = %q, want the invitation's %q", got, tenantLakeside)
		}
		a.assertGiven(t, "after the sign-in", 1, acceptance{username: dana, tenant: tenantLakeside, role: tenantAdministrator})
		if standing := a.standingInvitations(ctx, t); len(standing) != 0 {
			t.Errorf("standing invitations after the sign-in = %d, want none", len(standing))
		}
	})
}

// seamWaitingAccountStands is the scenario "an account that exists accepts nothing
// without the link". Each account is in before the invitation is sent, and signs in
// again with it waiting: the sign-in goes as it did, and the invitation waits for its
// link. Then the person opens the link, and the same sign-in accepts it, as it always
// did.
func seamWaitingAccountStands[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	// assertWaits fails unless the sign-in in b accepted nothing: the session read names
	// no tenant, the hook was handed nothing more than handed, and inv stands.
	assertWaits := func(ctx context.Context, t *testing.T, a *waitingApp[Tx], b *browser, inv *sessioninfo.Invitation, handed int, held ...acceptance) {
		t.Helper()

		if got := b.invitedTenant(ctx); got != "" {
			t.Errorf("the tenant the session read names = %q, want none: nothing was accepted", got)
		}
		a.assertGiven(t, "after the sign-in without the link", handed, held...)
		a.assertStanding(ctx, t, "after the sign-in without the link", inv)
	}
	// assertAcceptsFromLink opens inv's link in a browser of its own, signs in through
	// Google with claims, and fails unless that sign-in accepted it.
	assertAcceptsFromLink := func(ctx context.Context, t *testing.T, a *waitingApp[Tx], token string, claims map[string]any, handed int, held ...acceptance) {
		t.Helper()

		b := a.browser(t)
		b.prime(ctx)
		a.open(ctx, b, token)
		assertRedirect(t, a.googleSignIn(ctx, b, claims), "/home", url.Values{})
		if got := b.invitedTenant(ctx); got != tenantSouth {
			t.Errorf("the tenant the session read names after the sign-in from the link = %q, want %q", got, tenantSouth)
		}
		a.assertGiven(t, "after the sign-in from the link", handed, held...)
		a.assertStanding(ctx, t, "after the sign-in from the link")
	}
	north := acceptance{username: vouchedAddress, tenant: tenantNorth, role: tenantAdministrator}
	south := acceptance{username: vouchedAddress, tenant: tenantSouth, role: tenantAdministrator}

	t.Run("a Google sign-in already linked to the account", func(t *testing.T) {
		a := newWaitingApp(ctx, t, be, waitingShape{})
		_, northToken := a.invite(ctx, t, vouchedAddress, tenantNorth)
		first := a.browser(t)
		first.prime(ctx)
		a.open(ctx, first, northToken)
		assertRedirect(t, a.googleSignIn(ctx, first, danaClaims("g-sub-dana")), "/home", url.Values{})
		inv, token := a.invite(ctx, t, vouchedAddress, tenantSouth)

		b := a.browser(t)
		b.prime(ctx)
		assertRedirect(t, a.googleSignIn(ctx, b, danaClaims("g-sub-dana")), "/home", url.Values{})
		signedInAs(ctx, t, b, vouchedAddress)
		assertWaits(ctx, t, a, b, inv, 1, north)
		assertAcceptsFromLink(ctx, t, a, token, danaClaims("g-sub-dana"), 2, north, south)
	})
	t.Run("an account with a password found by the address", func(t *testing.T) {
		a := newWaitingApp(ctx, t, be, waitingShape{})
		dana := a.seed(ctx, t, vouchedAddress)
		inv, token := a.invite(ctx, t, vouchedAddress, tenantSouth)

		b := a.browser(t)
		b.prime(ctx)
		if v := confirmWithPassword(ctx, t, b, a.googleSignIn(ctx, b, danaClaims("g-sub-dana")), seedPassword); v.UserID != dana.String() {
			t.Errorf("the confirmed sign-in's user = %s, want the account %s", v.UserID, dana)
		}
		assertWaits(ctx, t, a, b, inv, 0)
		assertAcceptsFromLink(ctx, t, a, token, danaClaims("g-sub-dana"), 1, south)
	})
	t.Run("an account that signs in another way, linked a second sign-in", func(t *testing.T) {
		a := newWaitingApp(ctx, t, be, waitingShape{})
		dana := a.createUser(ctx, t, vouchedAddress)
		first := a.browser(t)
		first.prime(ctx)
		assertRedirect(t, a.googleSignIn(ctx, first, danaClaims("g-sub-dana-first")), "/home", url.Values{})
		if email, verified := first.authenticatedEmail(ctx); email != vouchedAddress || !verified {
			t.Fatalf("the account's address after its first sign-in = %q (confirmed %v), want %s confirmed", email, verified, vouchedAddress)
		}
		inv, token := a.invite(ctx, t, vouchedAddress, tenantSouth)

		b := a.browser(t)
		b.prime(ctx)
		assertRedirect(t, a.googleSignIn(ctx, b, danaClaims("g-sub-dana-second")), "/home", url.Values{})
		if v := signedInAs(ctx, t, b, vouchedAddress); v.UserID != dana.String() {
			t.Errorf("the second sign-in's user = %s, want the account %s", v.UserID, dana)
		}
		if links := a.links(ctx, t, dana.String()); len(links) != 2 {
			t.Errorf("the account's links = %d, want the second sign-in linked beside the first", len(links))
		}
		assertWaits(ctx, t, a, b, inv, 0)
		assertAcceptsFromLink(ctx, t, a, token, danaClaims("g-sub-dana-second"), 1, south)
	})
}

// seamWaitingSeveral is the scenario "a new person with several invitations waiting".
func seamWaitingSeveral[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	t.Run("into two tenants", func(t *testing.T) {
		a := newWaitingApp(ctx, t, be, waitingShape{})
		a.invite(ctx, t, vouchedAddress, tenantNorth)
		a.invite(ctx, t, vouchedAddress, tenantSouth)

		b := a.browser(t)
		b.prime(ctx)
		assertRedirect(t, a.googleSignIn(ctx, b, danaClaims("g-sub-dana")), "/home", url.Values{})
		signedInAs(ctx, t, b, vouchedAddress)
		if got := b.invitedTenant(ctx); got != tenantNorth {
			t.Errorf("the tenant the session read names = %q, want the oldest invitation's %q", got, tenantNorth)
		}
		a.assertGiven(t, "after the sign-in", 2,
			acceptance{username: vouchedAddress, tenant: tenantNorth, role: tenantAdministrator},
			acceptance{username: vouchedAddress, tenant: tenantSouth, role: tenantAdministrator})
		a.assertStanding(ctx, t, "after the sign-in")
	})
	t.Run("the same role in the same tenant", func(t *testing.T) {
		a := newWaitingApp(ctx, t, be, waitingShape{})
		a.invite(ctx, t, vouchedAddress, tenantNorth)
		a.invite(ctx, t, vouchedAddress, tenantNorth)

		b := a.browser(t)
		b.prime(ctx)
		assertRedirect(t, a.googleSignIn(ctx, b, danaClaims("g-sub-dana")), "/home", url.Values{})
		a.assertGiven(t, "after the sign-in", 2, acceptance{username: vouchedAddress, tenant: tenantNorth, role: tenantAdministrator})
		a.assertStanding(ctx, t, "after the sign-in")
	})
	t.Run("one whose acceptance fails", func(t *testing.T) {
		a := newWaitingApp(ctx, t, be, waitingShape{})
		a.invite(ctx, t, vouchedAddress, tenantNorth)
		closed, _ := a.invite(ctx, t, vouchedAddress, closedTenant)
		a.invite(ctx, t, vouchedAddress, tenantSouth)

		b := a.browser(t)
		b.prime(ctx)
		assertRedirect(t, a.googleSignIn(ctx, b, danaClaims("g-sub-dana")), "/home", url.Values{})
		signedInAs(ctx, t, b, vouchedAddress)
		if got := b.invitedTenant(ctx); got != tenantNorth {
			t.Errorf("the tenant the session read names = %q, want the oldest invitation's %q", got, tenantNorth)
		}
		a.assertGiven(t, "after the sign-in", 2,
			acceptance{username: vouchedAddress, tenant: tenantNorth, role: tenantAdministrator},
			acceptance{username: vouchedAddress, tenant: tenantSouth, role: tenantAdministrator})
		a.assertStanding(ctx, t, "after the sign-in", closed)
	})
}

// seamWaitingOldestRefused is the scenario "the oldest invitation waiting cannot be
// accepted". The application's hook seats nobody in the closed tenant, so the run of
// the sign-in that takes that invitation is undone, and the next one is taken.
func seamWaitingOldestRefused[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	t.Run("with another waiting", func(t *testing.T) {
		a := newWaitingApp(ctx, t, be, waitingShape{})
		closed, _ := a.invite(ctx, t, vouchedAddress, closedTenant)
		a.invite(ctx, t, vouchedAddress, tenantSouth)

		b := a.browser(t)
		b.prime(ctx)
		assertRedirect(t, a.googleSignIn(ctx, b, danaClaims("g-sub-dana")), "/home", url.Values{})
		signedInAs(ctx, t, b, vouchedAddress)
		if got := b.invitedTenant(ctx); got != tenantSouth {
			t.Errorf("the tenant the session read names = %q, want the one accepted, %q", got, tenantSouth)
		}
		a.assertGiven(t, "after the sign-in", 1, acceptance{username: vouchedAddress, tenant: tenantSouth, role: tenantAdministrator})
		a.assertStanding(ctx, t, "after the sign-in", closed)
	})
	t.Run("with none other", func(t *testing.T) {
		a := newWaitingApp(ctx, t, be, waitingShape{})
		closed, _ := a.invite(ctx, t, vouchedAddress, closedTenant)

		b := a.browser(t)
		b.prime(ctx)
		assertRedirect(t, a.googleSignIn(ctx, b, danaClaims("g-sub-dana")), "/login", url.Values{"code": {"not_invited"}})
		a.assertNoRow(ctx, t, b, vouchedAddress)
		a.assertGiven(t, "after the refusal", 0)
		a.assertStanding(ctx, t, "after the refusal", closed)
	})
}

// seamWaitingNotVouched is the scenario "a provider that does not vouch for the address,
// and a Google account whose address Google does not answer for, accept nothing".
func seamWaitingNotVouched[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newWaitingApp(ctx, t, be, waitingShape{})
	// Entra answers for no address: the invited one in its token is the directory's
	// word alone.
	const entraAddress = "dana@lakeside.edu"
	viaEntra, _ := a.invite(ctx, t, entraAddress, tenantNorth)
	e := a.browser(t)
	e.prime(ctx)
	assertRedirect(t, a.entraSignIn(ctx, e, azureClaims(azureTenant, "oid-dana", entraAddress)), "/login", url.Values{"code": {"not_invited"}})
	a.assertNoRow(ctx, t, e, entraAddress)

	// A Google account made with an address from outside Google, which Google does not
	// answer for.
	const outside = "dana@outside.example"
	viaGoogle, _ := a.invite(ctx, t, outside, tenantSouth)
	g := a.browser(t)
	g.prime(ctx)
	assertRedirect(t, a.googleSignIn(ctx, g, personalGoogleClaims("g-sub-outside", outside)), "/login", url.Values{"code": {"not_invited"}})
	a.assertNoRow(ctx, t, g, outside)

	a.assertGiven(t, "after the refusals", 0)
	a.assertStanding(ctx, t, "after the refusals", viaEntra, viaGoogle)
}

// seamWaitingDisabled is the scenario "a disabled account made ahead, and an account the
// application's rule makes disabled, accept nothing".
func seamWaitingDisabled[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	t.Run("a disabled account made ahead", func(t *testing.T) {
		a := newWaitingApp(ctx, t, be, waitingShape{})
		a.db.disableUser(ctx, t, a.createUser(ctx, t, vouchedAddress))
		north, _ := a.invite(ctx, t, vouchedAddress, tenantNorth)
		south, _ := a.invite(ctx, t, vouchedAddress, tenantSouth)

		b := a.browser(t)
		b.prime(ctx)
		assertRedirect(t, a.googleSignIn(ctx, b, danaClaims("g-sub-dana")), "/login", url.Values{"code": {"user_disabled"}})
		b.expect(ctx, http.StatusUnauthorized, http.MethodGet, "/whoami", nil)
		a.assertGiven(t, "after the refusal", 0)
		a.assertStanding(ctx, t, "after the refusal", north, south)
	})
	t.Run("an account the application's rule makes disabled", func(t *testing.T) {
		a := newWaitingApp(ctx, t, be, waitingShape{googleRule: true})
		a.hooks.set(func(h *hooks[Tx]) {
			h.resolveGoogle = func(identity *google.Identity) *signin.Resolution {
				return signin.Provision(&signin.NewUser{Username: identity.Email, Disabled: true}, nil)
			}
		})
		north, _ := a.invite(ctx, t, vouchedAddress, tenantNorth)
		south, _ := a.invite(ctx, t, vouchedAddress, tenantSouth)

		b := a.browser(t)
		b.prime(ctx)
		assertRedirect(t, a.googleSignIn(ctx, b, danaClaims("g-sub-dana")), "/login", url.Values{"code": {"user_disabled"}})
		b.expect(ctx, http.StatusUnauthorized, http.MethodGet, "/whoami", nil)
		a.assertGiven(t, "after the refusal", 0)
		a.assertStanding(ctx, t, "after the refusal", north, south)
	})
}

// seamWaitingOpenedOne is the scenario "a new person who opened one invitation's link,
// with another waiting".
func seamWaitingOpenedOne[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newWaitingApp(ctx, t, be, waitingShape{})
	a.invite(ctx, t, vouchedAddress, tenantNorth)
	_, token := a.invite(ctx, t, vouchedAddress, tenantSouth)

	b := a.browser(t)
	b.prime(ctx)
	a.open(ctx, b, token)
	assertRedirect(t, a.googleSignIn(ctx, b, danaClaims("g-sub-dana")), "/home", url.Values{})
	signedInAs(ctx, t, b, vouchedAddress)
	if got := b.invitedTenant(ctx); got != tenantSouth {
		t.Errorf("the tenant the session read names = %q, want the opened invitation's %q", got, tenantSouth)
	}
	a.assertGiven(t, "after the sign-in", 2,
		acceptance{username: vouchedAddress, tenant: tenantSouth, role: tenantAdministrator},
		acceptance{username: vouchedAddress, tenant: tenantNorth, role: tenantAdministrator})
	a.assertStanding(ctx, t, "after the sign-in")
}

// seamWaitingMadeAhead is the scenario "an account made ahead with no password and no
// sign-in, that nobody has signed in to, counts as no account". The application's own
// code made the account under the person's address, with no password, before she ever
// signed in. Two invitations wait
// for her: the link takes the older, which puts the invited address on the account,
// and the other is accepted after it, as for an account the sign-in made.
func seamWaitingMadeAhead[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	for _, tt := range []struct {
		name  string
		shape waitingShape
	}{
		{name: "where tenants have directories", shape: waitingShape{directories: true}},
		{name: "where tenants have none", shape: waitingShape{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := newWaitingApp(ctx, t, be, tt.shape)
			dana := a.createUser(ctx, t, vouchedAddress)
			a.invite(ctx, t, vouchedAddress, tenantNorth)
			a.invite(ctx, t, vouchedAddress, tenantSouth)

			b := a.browser(t)
			b.prime(ctx)
			assertRedirect(t, a.googleSignIn(ctx, b, danaClaims("g-sub-dana")), "/home", url.Values{})
			if v := signedInAs(ctx, t, b, vouchedAddress); v.UserID != dana.String() {
				t.Errorf("the sign-in's user = %s, want the account made ahead, %s", v.UserID, dana)
			}
			if got := b.invitedTenant(ctx); got != tenantNorth {
				t.Errorf("the tenant the session read names = %q, want the oldest invitation's %q", got, tenantNorth)
			}
			if email, verified := b.authenticatedEmail(ctx); email != vouchedAddress || !verified {
				t.Errorf("the account's address = %q (confirmed %v), want the invited %s, confirmed", email, verified, vouchedAddress)
			}
			a.assertGiven(t, "after the sign-in", 2,
				acceptance{username: vouchedAddress, tenant: tenantNorth, role: tenantAdministrator},
				acceptance{username: vouchedAddress, tenant: tenantSouth, role: tenantAdministrator})
			a.assertStanding(ctx, t, "after the sign-in")
			if links := a.links(ctx, t, dana.String()); len(links) != 1 {
				t.Errorf("the account's links = %d, want the one sign-in linked", len(links))
			}
		})
	}
}

// seamWaitingMadeAheadOtherAddress is the scenario "an account made ahead that holds
// another address of the person's, confirmed". The application made the account under the
// invited address, with no password, and confirmed another address of hers on it before
// she ever signed in.
func seamWaitingMadeAheadOtherAddress[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	const own = "dana@home.example"
	for _, tt := range []struct {
		name  string
		shape waitingShape
	}{
		{name: "where tenants have directories", shape: waitingShape{directories: true}},
		{name: "where tenants have none", shape: waitingShape{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := newWaitingApp(ctx, t, be, tt.shape)
			dana := a.createUser(ctx, t, vouchedAddress)
			if err := a.verified(ctx, dana, own); err != nil {
				t.Fatalf("VerifyUserEmail(%s) error = %v", own, err)
			}
			a.invite(ctx, t, vouchedAddress, tenantNorth)
			a.invite(ctx, t, vouchedAddress, tenantSouth)

			b := a.browser(t)
			b.prime(ctx)
			assertRedirect(t, a.googleSignIn(ctx, b, danaClaims("g-sub-dana")), "/home", url.Values{})
			if v := signedInAs(ctx, t, b, vouchedAddress); v.UserID != dana.String() {
				t.Errorf("the sign-in's user = %s, want the account made ahead, %s", v.UserID, dana)
			}
			if got := b.invitedTenant(ctx); got != tenantNorth {
				t.Errorf("the tenant the session read names = %q, want the oldest invitation's %q", got, tenantNorth)
			}
			if email, verified := b.authenticatedEmail(ctx); email != own || !verified {
				t.Errorf("the account's address = %q (confirmed %v), want its own %s, confirmed, kept", email, verified, own)
			}
			a.assertGiven(t, "after the sign-in", 2,
				acceptance{username: vouchedAddress, tenant: tenantNorth, role: tenantAdministrator},
				acceptance{username: vouchedAddress, tenant: tenantSouth, role: tenantAdministrator})
			a.assertStanding(ctx, t, "after the sign-in")
		})
	}
}

// seamWaitingAccountSignedInTo is the scenario "an account with no password and no
// sign-in linked to it that the application signs people in to itself is an account".
// The application made the account under the invited address, with no password, and has
// started a session for it itself (StartAuthenticatedSession, as a sign-in by a link the
// application mails does), before the invitation was sent.
func seamWaitingAccountSignedInTo[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	for _, tt := range []struct {
		name  string
		shape waitingShape
	}{
		{name: "where tenants have directories", shape: waitingShape{directories: true}},
		{name: "where tenants have none", shape: waitingShape{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := newWaitingApp(ctx, t, be, tt.shape)
			dana := a.createUser(ctx, t, vouchedAddress)
			if _, err := a.api.StartAuthenticatedSession(ctx, httptest.NewRecorder(), dana, []sessioninfo.AuthEvent{{Method: "magic-link"}}); err != nil {
				t.Fatalf("StartAuthenticatedSession() error = %v", err)
			}

			b := a.browser(t)
			b.prime(ctx)
			if tt.shape.directories {
				// No tenant's directory vouches for the link, so the sign-in with nothing
				// waiting is refused, and writes nothing: it is what the sign-in with an
				// invitation waiting is answered with.
				without := a.googleSignIn(ctx, b, danaClaims("g-sub-dana"))
				north, token := a.invite(ctx, t, vouchedAddress, tenantNorth)
				b.prime(ctx)
				if got := a.googleSignIn(ctx, b, danaClaims("g-sub-dana")); got.String() != without.String() {
					t.Errorf("the sign-in with the invitation waiting went to %s, want %s, as the same sign-in with none waiting", got, without)
				}
				b.expect(ctx, http.StatusUnauthorized, http.MethodGet, "/whoami", nil)
				a.assertGiven(t, "after the sign-in without the link", 0)
				a.assertStanding(ctx, t, "after the sign-in without the link", north)

				opened := a.browser(t)
				opened.prime(ctx)
				a.open(ctx, opened, token)
				assertRedirect(t, a.googleSignIn(ctx, opened, danaClaims("g-sub-dana")), "/home", url.Values{})
				if v := signedInAs(ctx, t, opened, vouchedAddress); v.UserID != dana.String() {
					t.Errorf("the sign-in's user = %s, want the account, %s", v.UserID, dana)
				}
				a.assertGiven(t, "after the sign-in from the link", 1, acceptance{username: vouchedAddress, tenant: tenantNorth, role: tenantAdministrator})
				a.assertStanding(ctx, t, "after the sign-in from the link")

				return
			}
			north, token := a.invite(ctx, t, vouchedAddress, tenantNorth)
			assertRedirect(t, a.googleSignIn(ctx, b, danaClaims("g-sub-dana")), "/home", url.Values{})
			if v := signedInAs(ctx, t, b, vouchedAddress); v.UserID != dana.String() {
				t.Errorf("the sign-in's user = %s, want the account, %s", v.UserID, dana)
			}
			if got := b.invitedTenant(ctx); got != "" {
				t.Errorf("the tenant the session read names = %q, want none: nothing was accepted", got)
			}
			a.assertGiven(t, "after the sign-in without the link", 0)
			a.assertStanding(ctx, t, "after the sign-in without the link", north)

			opened := a.browser(t)
			opened.prime(ctx)
			a.open(ctx, opened, token)
			assertRedirect(t, a.googleSignIn(ctx, opened, danaClaims("g-sub-dana")), "/home", url.Values{})
			if got := opened.invitedTenant(ctx); got != tenantNorth {
				t.Errorf("the tenant the session read names after the link = %q, want the invitation's %q", got, tenantNorth)
			}
			a.assertGiven(t, "after the sign-in from the link", 1, acceptance{username: vouchedAddress, tenant: tenantNorth, role: tenantAdministrator})
			a.assertStanding(ctx, t, "after the sign-in from the link")
		})
	}
}

// seamWaitingHeldSignIn is the scenario "a sign-in that completes a wait is given no
// invitation". The application asks everyone for the mailed code.
func seamWaitingHeldSignIn[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newWaitingApp(ctx, t, be, waitingShape{})
	a.hooks.set(func(h *hooks[Tx]) { h.policy = requireEmailCodeTx })
	a.invite(ctx, t, vouchedAddress, tenantNorth)
	north := acceptance{username: vouchedAddress, tenant: tenantNorth, role: tenantAdministrator}

	b := a.browser(t)
	b.prime(ctx)
	assertRedirect(t, a.googleSignIn(ctx, b, danaClaims("g-sub-dana")), "/login", url.Values{"pending": {"mfa"}, "returnUrl": {"/home"}})
	b.expect(ctx, http.StatusUnauthorized, http.MethodGet, "/whoami", nil)
	// The first pass made the account and accepted the invitation before the policy
	// held the sign-in.
	a.assertGiven(t, "while the sign-in waits for the code", 1, north)
	a.assertStanding(ctx, t, "while the sign-in waits for the code")

	south, _ := a.invite(ctx, t, vouchedAddress, tenantSouth)
	b.expect(ctx, http.StatusOK, http.MethodPost, "/pending/code/send", nil)
	code := a.lastCode(t, vouchedAddress)
	if body := b.expect(ctx, http.StatusOK, http.MethodPost, "/pending/code/verify", map[string]any{"code": code}); !strings.Contains(string(body), `"mfaIsRequired":false`) {
		t.Fatalf("code verification = %s, want the sign-in completed", body)
	}
	signedInAs(ctx, t, b, vouchedAddress)
	if got := b.invitedTenant(ctx); got != tenantNorth {
		t.Errorf("the tenant the session read names = %q, want the invitation accepted at the first pass, %q", got, tenantNorth)
	}
	a.assertGiven(t, "after the code", 1, north)
	a.assertStanding(ctx, t, "after the code", south)
}

// seamWaitingMailSentence is the scenario "the invitation mail tells a person who did not
// expect it that a first sign-in with Google accepts it".
func seamWaitingMailSentence[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	for _, tt := range []struct {
		name  string
		shape waitingShape
		want  string
	}{
		{name: "an application that offers sign-in through Google", shape: waitingShape{}, want: ignoredWithGoogle},
		{name: "an application that does not", shape: waitingShape{noGoogle: true}, want: ignoredWithoutGoogle},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := newWaitingApp(ctx, t, be, tt.shape)
			a.invite(ctx, t, vouchedAddress, tenantNorth)

			sent := a.mail.Messages()
			if len(sent) != 1 || sent[0].To != vouchedAddress {
				t.Fatalf("mail after the invitation = %d message(s), want the one invitation to %s", len(sent), vouchedAddress)
			}
			if !strings.Contains(sent[0].Text, "Didn't expect this?\n"+tt.want) {
				t.Errorf("the invitation's text does not hold %q under \"Didn't expect this?\"", tt.want)
			}
		})
	}
}
