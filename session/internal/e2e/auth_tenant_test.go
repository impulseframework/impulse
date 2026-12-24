//go:build !skipAuth

// The tenant policy through the real sign-in flow on both backends: the person's
// memberships from a role store, each tenant's declaration read by the application's
// reader in the sign-in's transaction, and the application's own rule chained after
// the policy.

package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/go-playground/errors/v5"
	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/session"
	"github.com/impulseframework/impulse/session/azure"
	"github.com/impulseframework/impulse/session/google"
	"github.com/impulseframework/impulse/session/internal/oidctest"
	"github.com/impulseframework/impulse/session/mail"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/sessionstorage"
	"github.com/impulseframework/impulse/session/signin"
)

// The tenants of these scenarios, as the access store names them, and the directories
// they may declare: the Lakeside Entra tenant by its tenant id, the Lakeside Workspace
// by the name the registration gives it.
const (
	tenantLakeside  = "lakeside"
	tenantRiverside = "riverside"
)

var (
	lakesideEntra     = signin.Directory{Method: sessioninfo.MethodAzure, Connection: azureTenant}
	lakesideWorkspace = signin.Directory{Method: sessioninfo.MethodGoogle, Connection: "lakeside"}
	member            = []accesstypes.Role{"Member"}
)

// tenantRoles stands in for the access library's user manager: the memberships each
// user holds, granted per scenario and held under the id of the user's account, as the
// permission store holds them. The tenant policy reads them and never writes.
type tenantRoles struct {
	mu   sync.Mutex
	held map[accesstypes.User]accesstypes.RoleCollection
	// seated is what the directory seat hook granted, by username.
	seated map[string][]signin.DirectorySeat
}

// seatIn is the directory seat hook over a backend's transaction. The memberships
// here are held in memory, as an application's permission engine holds its policy, so
// the hook writes nothing through the transaction it is handed and has the store told
// once that transaction has committed (seat), which is when an application's engine is
// told that the rows the hook wrote have landed.
func seatIn[Tx any](r *tenantRoles) session.DirectorySeatedHook[Tx] {
	return session.DirectorySeatedHook[Tx]{
		Seat: func(_ context.Context, _ Tx, userID impulse.UUID, username string, seats []signin.DirectorySeat) (func(ctx context.Context), error) {
			return func(context.Context) { r.seat(userID, username, seats) }, nil
		},
		OnlyIn: func(_ context.Context, _ Tx, userID impulse.UUID, tenant accesstypes.Domain) (bool, error) {
			return r.onlyIn(accesstypes.User(userID.String()), tenant), nil
		},
	}
}

// onlyIn reports whether tenant is the only place the user holds anything: a role in
// tenant itself, and none in another tenant, in every tenant or outside the tenants.
func (r *tenantRoles) onlyIn(user accesstypes.User, tenant accesstypes.Domain) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	own := accesstypes.DomainPolicyScope(tenant)
	for scope, roles := range r.held[user] {
		if len(roles) > 0 && scope != own {
			return false
		}
	}

	return len(r.held[user][own]) > 0
}

// seat grants each seat as a membership in its tenant, held by the user's account,
// where the account holds nothing in the tenant yet, as an application's hook gives a
// seat it is handed at every sign-in through the directory, and records what was
// granted under the name the scenarios read.
func (r *tenantRoles) seat(userID impulse.UUID, username string, seats []signin.DirectorySeat) {
	user := accesstypes.User(userID.String())
	for _, s := range seats {
		scope := accesstypes.DomainPolicyScope(s.Tenant)
		if r.holdsIn(user, scope) {
			continue
		}
		r.grant(user, scope, s.Role)
		r.record(username, s)
	}
}

// holdsIn reports whether user holds a role in scope.
func (r *tenantRoles) holdsIn(user accesstypes.User, scope accesstypes.PolicyScope) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return len(r.held[user][scope]) > 0
}

// record records that the hook granted username seat.
func (r *tenantRoles) record(username string, seat signin.DirectorySeat) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.seated == nil {
		r.seated = make(map[string][]signin.DirectorySeat)
	}
	r.seated[username] = append(r.seated[username], seat)
}

// seatsOf reads the seats the hook granted username, nil for none.
func (r *tenantRoles) seatsOf(username string) []signin.DirectorySeat {
	r.mu.Lock()
	defer r.mu.Unlock()

	return slices.Clone(r.seated[username])
}

// grant gives user, the id of an account, the roles in scope.
func (r *tenantRoles) grant(user accesstypes.User, scope accesstypes.PolicyScope, roles ...accesstypes.Role) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.held == nil {
		r.held = make(map[accesstypes.User]accesstypes.RoleCollection)
	}
	if r.held[user] == nil {
		r.held[user] = make(accesstypes.RoleCollection)
	}
	r.held[user][scope] = append(r.held[user][scope], roles...)
}

func (r *tenantRoles) UserRoles(_ context.Context, user accesstypes.User, scopes ...accesstypes.PolicyScope) (accesstypes.RoleCollection, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if len(scopes) > 0 {
		return nil, errors.Newf("the tenant policy reads every membership the user holds, not %v", scopes)
	}

	return r.held[user], nil
}

// TenantsAdministered answers that nobody administers a tenant: the cases here are of
// members.
func (r *tenantRoles) TenantsAdministered(context.Context, accesstypes.User) ([]accesstypes.Domain, error) {
	return nil, nil
}

func (r *tenantRoles) ResolveRole(context.Context, accesstypes.PolicyScope, string) (accesstypes.Role, bool, error) {
	return "", false, errors.New("the tenant policy never resolves a role")
}

func (r *tenantRoles) RoleNames(context.Context, accesstypes.PolicyScope) ([]accesstypes.Role, error) {
	return nil, errors.New("the tenant policy never lists the roles")
}

func (r *tenantRoles) AddUserRoles(context.Context, accesstypes.PolicyScope, accesstypes.User, ...accesstypes.Role) error {
	return errors.New("the tenant policy never writes a membership")
}

func (r *tenantRoles) DeleteUserRoles(context.Context, accesstypes.PolicyScope, accesstypes.User, ...accesstypes.Role) error {
	return errors.New("the tenant policy never removes a membership")
}

// tenantApp is an application of the tenanted shape: password sign-in, the Entra method
// serving the Lakeside and Riverside tenants and the Google method serving the Lakeside
// Workspace, under the tenant policy over roles and the backend's declaration rows,
// with the hooks' policy chained after it as the application's own rule.
type tenantApp[Tx any] struct {
	*authApp[Tx]
	entra, google *oidctest.FakeIDP
	roles         *tenantRoles
	store         *sessionstorage.Auth[Tx]
}

func newTenantApp[Tx any](ctx context.Context, t *testing.T, be backend[Tx], opts ...signin.TenantPolicyOption) *tenantApp[Tx] {
	t.Helper()

	h := &hooks[Tx]{rows: be.rows}
	db, store := be.newStore(ctx, t)
	roles := &tenantRoles{}
	entraIDP := oidctest.NewFakeEntra(t, "entra-client")
	googleIDP := oidctest.NewFakeIDP(t, "google-client")

	recorder := &mail.Recorder{}
	auth, err := session.NewAuth[appSessionData, appUserData](withCustomData(t, store, h), cookieKey, session.NoSuperAdministrators(),
		session.MailSettings{Sender: recorder, Application: "Lakeside", LoginURL: "https://app.example/login"},
		session.WithIdentityLinked(h.identityLinked), session.WithPendingHook(h.pendingHook))
	if err != nil {
		t.Fatalf("session.NewAuth() error = %v", err)
	}
	auth.SetSignInPolicy(signin.TenantPolicy(roles, be.rows.tenantDeclaration, opts...).Then(h.signInPolicy))
	auth.SetDirectoryAdmission(be.rows.directoryLookup, seatIn[Tx](roles))

	password := session.PasswordSignIn(auth)
	entra := azure.SignIn(auth, "entra", nil, &azure.Config{
		RoleSync: signin.DisableRoleSync(), Authority: entraIDP.Server.URL,
		Tenants:  azure.Tenants(azure.NamedTenant(azureTenant, tenantLakeside), azure.Tenant(riversideTenant)),
		ClientID: "entra-client", ClientSecret: "secret", RedirectURL: "https://app.example/entra/callback",
	})
	googleIssuerMu.Lock()
	issuer := google.IssuerURL
	google.IssuerURL = googleIDP.Server.URL
	workspace := google.SignIn(auth, "google", nil, &google.Config{
		RoleSync: google.DisableRoleSync(), Workspaces: google.Workspace("lakeside", hostedDomain),
		ClientID: "google-client", ClientSecret: "secret", RedirectURL: "https://app.example/google/callback",
	})
	google.IssuerURL = issuer
	googleIssuerMu.Unlock()
	// An administrator opened both directories to sign-up: a person no tenant's
	// declaration decides gets an account.
	openMethod(ctx, t, store, auth.API(), "entra", "")
	openMethod(ctx, t, store, auth.API(), "google", "")

	r := chi.NewRouter()
	mountAuth(r, auth, func(r chi.Router) {
		r.With(auth.ValidateXSRFToken).Post("/login", password.Login())
		r.Get("/entra/login", entra.Login())
		r.Get("/entra/callback", entra.Callback())
		r.Get("/google/login", workspace.Login())
		r.Get("/google/callback", workspace.Callback())
	})
	server := httptest.NewTLSServer(r)
	t.Cleanup(server.Close)

	return &tenantApp[Tx]{
		authApp: &authApp[Tx]{db: db, rows: be.rows, server: server, api: auth.API(), hooks: h, mail: recorder},
		entra:   entraIDP, google: googleIDP, roles: roles, store: store,
	}
}

// grant gives the person of username the roles in scope. A role is held by an account,
// so a person given one ahead of their first sign-in has a user: the one under the
// name, or one created here without a password, which their first sign-in through the
// directory of the one tenant they belong to links.
func (a *tenantApp[Tx]) grant(ctx context.Context, t *testing.T, username string, scope accesstypes.PolicyScope, roles ...accesstypes.Role) {
	t.Helper()

	var id impulse.UUID
	if user, err := a.api.UserByUsername(ctx, username); err == nil {
		id = user.ID
	} else {
		id = a.createUser(ctx, t, username)
	}
	a.roles.grant(accesstypes.User(id.String()), scope, roles...)
}

// entraSignIn runs an Entra round trip with claims in b and returns where the completed
// sign-in sent the browser. Entra does not vouch for an address, so a person the policy
// lets through whose account holds no confirmed one is held for a mailed code first: the
// helper answers it with the address in claims, as the person would. A sign-in the
// policy refuses is not held, and is returned as the callback answered it.
func (a *tenantApp[Tx]) entraSignIn(ctx context.Context, b *browser, claims map[string]any) *url.URL {
	b.t.Helper()

	return a.throughAddressHold(ctx, b, b.oidcSignIn(ctx, a.entra, "/entra", claims), claims)
}

// googleSignIn runs a Google round trip with claims in b and returns where the
// callback sent the browser.
func (a *tenantApp[Tx]) googleSignIn(ctx context.Context, b *browser, claims map[string]any) *url.URL {
	b.t.Helper()

	return b.oidcSignIn(ctx, a.google, "/google", claims)
}

// passwordSignIn signs username in by password in b and returns the status and the
// refusal code the login answered, "" when it signed in.
func (a *tenantApp[Tx]) passwordSignIn(ctx context.Context, b *browser, username, password string) (status int, code string) {
	b.t.Helper()

	b.prime(ctx)
	status, body := b.do(ctx, http.MethodPost, "/login", map[string]string{"username": username, "password": password})
	var answer struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(body, &answer)

	return status, answer.Code
}

// assertPasswordSignIn fails unless username's password sign-in answers wantStatus
// and wantCode.
func (a *tenantApp[Tx]) assertPasswordSignIn(ctx context.Context, t *testing.T, username string, wantStatus int, wantCode string) {
	t.Helper()

	b := a.browser(t)
	if status, code := a.passwordSignIn(ctx, b, username, seedPassword); status != wantStatus || code != wantCode {
		t.Errorf("password sign-in of %s = %d %q, want %d %q", username, status, code, wantStatus, wantCode)
	}
}

// TestAuthSeams_TenantPolicy runs the tenant policy scenarios on each backend.
func TestAuthSeams_TenantPolicy(t *testing.T) {
	t.Parallel()

	t.Run(postgresBackend.name, func(t *testing.T) {
		t.Parallel()
		runTenantPolicySeams(t, postgresBackend)
	})
	t.Run(spannerBackend.name, func(t *testing.T) {
		t.Parallel()
		runTenantPolicySeams(t, spannerBackend)
	})
}

func runTenantPolicySeams[Tx any](t *testing.T, be backend[Tx]) {
	tests := []struct {
		name string
		run  func(ctx context.Context, t *testing.T, be backend[Tx])
	}{
		{
			name: "a member of a tenant that declares the Entra directory signs in through it, and by password since the tenant admits passwords; the directory is read from the tenant's row in the sign-in's transaction",
			run:  seamTenantAdmitted[Tx],
		},
		{
			name: "a sign-in through a directory is refused with connection_not_in_tenant when every tenant of the person is directory only and none has it, from the Workspace and from the other Entra tenant, and the account the rule made stays; a second tenant that sets nothing admits it",
			run:  seamTenantConnectionNotInTenant[Tx],
		},
		{
			name: "a person who is a member of no tenant is refused with no_tenant",
			run:  seamTenantNoTenant[Tx],
		},
		{
			name: "a person who is a member of no tenant signs in when the policy admits people without a tenant",
			run:  seamTenantAdmitWithoutTenant[Tx],
		},
		{
			name: "a password sign-in by a person whose every tenant is directory only is refused with directory_only; a second tenant that admits passwords admits it, and the directory-only tenant admits its own directory",
			run:  seamTenantDirectoryOnly[Tx],
		},
		{
			name: "a person holding a global role is the application's staff: admitted through a directory no tenant declares",
			run:  seamTenantStaff[Tx],
		},
		{
			name: "the store answers the directories an account signs in through with the tenants that declare each, read by the Auth's directory reader; a nil reader and an account with no link answer none",
			run:  seamTenantUserDirectories[Tx],
		},
		{
			name: "an account created ahead that has never signed in is linked through the directory of the one tenant it belongs to and through no other: its name through another directory is refused as a stranger's, a global role's holder included",
			run:  seamTenantFirstLink[Tx],
		},
		{
			name: "the application's own rule is asked after the tenant policy allows, and its answer is the decision; it is not asked after the tenant policy denies",
			run:  seamTenantChainedRule[Tx],
		},
		{
			name: "a stranger from a directory a tenant declares with a default seat is created and seated with it before the policy decides, through either method, and reaches the tenant; a second tenant declaring the directory without a seat gives nothing; a second sign-in seats nothing more",
			run:  seamDirectoryDefaultSeat[Tx],
		},
		{
			name: "a stranger from a directory a tenant declares with no default seat is refused with invitation_only and no account is created, though the method is open to sign-up; a directory no tenant declares falls to what was chosen for the method",
			run:  seamDirectoryInvitationOnly[Tx],
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tt.run(t.Context(), t, be)
		})
	}
}

// seamDirectoryDefaultSeat is the scenario "a stranger from a directory a tenant declares with a default seat is created and seated with it".
func seamDirectoryDefaultSeat[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newTenantApp(ctx, t, be)
	a.db.declareTenant(ctx, t, tenantLakeside, false, lakesideWorkspace, lakesideEntra)
	a.db.seatDirectory(ctx, t, tenantLakeside, lakesideWorkspace, "Member")
	a.db.seatDirectory(ctx, t, tenantLakeside, lakesideEntra, "Member")
	a.db.declareTenant(ctx, t, tenantRiverside, false, lakesideWorkspace)
	// Each seat names the directory the person signed in through.
	want := []signin.DirectorySeat{{Tenant: tenantLakeside, Role: "Member", Directory: lakesideWorkspace}}
	wantEntra := []signin.DirectorySeat{{Tenant: tenantLakeside, Role: "Member", Directory: lakesideEntra}}

	// The Workspace stranger: created, seated in lakeside alone (riverside declares
	// the directory without a seat), and admitted by the policy on that membership.
	workspace := a.browser(t)
	assertRedirect(t, a.googleSignIn(ctx, workspace, googleClaims("sub-pat", "pat@lakeside.edu")), "/home", url.Values{})
	signedInAs(ctx, t, workspace, "pat@lakeside.edu")
	if got := a.roles.seatsOf("pat@lakeside.edu"); !slices.Equal(got, want) {
		t.Errorf("seats granted to the Workspace stranger = %v, want %v", got, want)
	}

	// The Entra stranger, the same through the other method.
	entra := a.browser(t)
	assertRedirect(t, a.entraSignIn(ctx, entra, azureClaims(azureTenant, "oid-sam", "sam@lakeside.edu")), "/home", url.Values{})
	signedInAs(ctx, t, entra, "sam@lakeside.edu")
	if got := a.roles.seatsOf("sam@lakeside.edu"); !slices.Equal(got, wantEntra) {
		t.Errorf("seats granted to the Entra stranger = %v, want %v", got, wantEntra)
	}

	// A second sign-in finds the link and hands the hook the seat again, which gives
	// nothing more: the person holds it.
	again := a.browser(t)
	assertRedirect(t, a.googleSignIn(ctx, again, googleClaims("sub-pat", "pat@lakeside.edu")), "/home", url.Values{})
	if got := a.roles.seatsOf("pat@lakeside.edu"); !slices.Equal(got, want) {
		t.Errorf("seats granted after a second sign-in = %v, want the first sign-in's alone %v", got, want)
	}
}

// seamDirectoryInvitationOnly is the scenario "a stranger from a directory a tenant declares with no default seat is refused with invitation_only".
func seamDirectoryInvitationOnly[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newTenantApp(ctx, t, be)
	a.db.declareTenant(ctx, t, tenantLakeside, false, lakesideWorkspace)

	// The method is open to sign-up; the tenant's declaration
	// decides first, and writes nothing.
	stranger := a.browser(t)
	assertRedirect(t, a.googleSignIn(ctx, stranger, googleClaims("sub-pat", "pat@lakeside.edu")), "/login", url.Values{"code": {"invitation_only"}})
	stranger.expect(ctx, http.StatusUnauthorized, http.MethodGet, "/whoami", nil)
	if a.db.hasUser(ctx, t, "pat@lakeside.edu") {
		t.Error("an account was created for the refused stranger, want none: invitation only writes nothing")
	}
	if got := a.roles.seatsOf("pat@lakeside.edu"); got != nil {
		t.Errorf("seats granted to the refused stranger = %v, want none", got)
	}

	// A directory no tenant declares falls to the registration's rule: the stranger
	// from the other Entra tenant is provisioned as a member of the directory, then
	// refused by the policy as a member of no tenant, and the account stays.
	other := a.browser(t)
	assertRedirect(t, a.entraSignIn(ctx, other, azureClaims(riversideTenant, "oid-sam", "sam@riverside.edu")), "/login", url.Values{"code": {"no_tenant"}})
	if !a.db.hasUser(ctx, t, "sam@riverside.edu") {
		t.Error("the member of an undeclared directory was not provisioned, want the registration's rule applied as before")
	}
}

// seamTenantAdmitted is the scenario "a member of a tenant that declares the Entra directory signs in through it".
func seamTenantAdmitted[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newTenantApp(ctx, t, be)
	a.db.declareTenant(ctx, t, tenantLakeside, false, lakesideEntra)
	a.seed(ctx, t, "kim@lakeside.edu")
	a.grant(ctx, t, "pat@lakeside.edu", accesstypes.DomainPolicyScope(tenantLakeside), member...)
	a.grant(ctx, t, "kim@lakeside.edu", accesstypes.DomainPolicyScope(tenantLakeside), member...)

	b := a.browser(t)
	assertRedirect(t, a.entraSignIn(ctx, b, azureClaims(azureTenant, "oid-pat", "pat@lakeside.edu")), "/home", url.Values{})
	v := signedInAs(ctx, t, b, "pat@lakeside.edu")
	// The fake Entra asserts mfa in every token: the session records the evidence
	// after the sign-in's own event, and then the code that confirmed Pat's address.
	assertEventsSeen(t, v, "azure:"+azureTenant, "attested-by-evidence:"+azureTenant, "email-code")

	a.assertPasswordSignIn(ctx, t, "kim@lakeside.edu", http.StatusOK, "")
}

// seamTenantUserDirectories is the scenario "the store answers the directories an account signs in through".
func seamTenantUserDirectories[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newTenantApp(ctx, t, be)
	a.db.declareTenant(ctx, t, tenantLakeside, false, lakesideEntra)
	kim := a.seed(ctx, t, "kim@lakeside.edu")
	a.grant(ctx, t, "pat@lakeside.edu", accesstypes.DomainPolicyScope(tenantLakeside), member...)
	assertRedirect(t, a.entraSignIn(ctx, a.browser(t), azureClaims(azureTenant, "oid-pat", "pat@lakeside.edu")), "/home", url.Values{})
	pat, err := a.api.UserByUsername(ctx, "pat@lakeside.edu")
	if err != nil {
		t.Fatalf("UserByUsername(pat) error = %v", err)
	}

	want := []sessioninfo.UserDirectory{{Method: lakesideEntra.Method, Connection: lakesideEntra.Connection, Tenants: []accesstypes.Domain{tenantLakeside}}}
	got, err := a.store.UserDirectories(ctx, pat.ID, be.rows.directoryLookup)
	if err != nil {
		t.Fatalf("UserDirectories(pat) error = %v", err)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("UserDirectories(pat) (-want +got):\n%s", diff)
	}
	if got, err := a.store.UserDirectories(ctx, pat.ID, nil); err != nil || len(got) != 0 {
		t.Errorf("UserDirectories(pat) with no reader = %v, %v, want none", got, err)
	}
	if got, err := a.store.UserDirectories(ctx, kim, be.rows.directoryLookup); err != nil || len(got) != 0 {
		t.Errorf("UserDirectories(kim), a password and no link, = %v, %v, want none", got, err)
	}
}

// seamTenantConnectionNotInTenant is the scenario "a sign-in through a directory is refused only when every tenant of the person is directory only and none has it".
func seamTenantConnectionNotInTenant[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newTenantApp(ctx, t, be)
	a.db.declareTenant(ctx, t, tenantLakeside, true, lakesideEntra)
	// Each person signed in once before any tenant seated them, through the directory
	// they come through below, which no tenant has: the registration's rule made the
	// account and its link, and the policy refused a member of no tenant.
	assertRedirect(t, a.googleSignIn(ctx, a.browser(t), googleClaims("sub-pat", "pat@lakeside.edu")), "/login", url.Values{"code": {"no_tenant"}})
	assertRedirect(t, a.entraSignIn(ctx, a.browser(t), azureClaims(riversideTenant, "oid-sam", "sam@riverside.edu")), "/login", url.Values{"code": {"no_tenant"}})
	assertRedirect(t, a.entraSignIn(ctx, a.browser(t), azureClaims(riversideTenant, "oid-lee", "lee@riverside.edu")), "/login", url.Values{"code": {"no_tenant"}})
	a.grant(ctx, t, "pat@lakeside.edu", accesstypes.DomainPolicyScope(tenantLakeside), member...)
	a.grant(ctx, t, "sam@riverside.edu", accesstypes.DomainPolicyScope(tenantLakeside), member...)
	a.grant(ctx, t, "lee@riverside.edu", accesstypes.DomainPolicyScope(tenantLakeside), member...)
	a.grant(ctx, t, "lee@riverside.edu", accesstypes.DomainPolicyScope(tenantRiverside), member...)

	// Lakeside is directory only and is all that seats Pat and Sam: a sign-in through
	// the Workspace, or through another Entra tenant, reaches nothing and is refused.
	workspace := a.browser(t)
	assertRedirect(t, a.googleSignIn(ctx, workspace, googleClaims("sub-pat", "pat@lakeside.edu")), "/login", url.Values{"code": {"connection_not_in_tenant"}})
	workspace.expect(ctx, http.StatusUnauthorized, http.MethodGet, "/whoami", nil)
	if !a.db.hasUser(ctx, t, "pat@lakeside.edu") {
		t.Error("the account the role is held by is gone, want it kept: the policy decides sessions, not accounts")
	}

	other := a.browser(t)
	assertRedirect(t, a.entraSignIn(ctx, other, azureClaims(riversideTenant, "oid-sam", "sam@riverside.edu")), "/login", url.Values{"code": {"connection_not_in_tenant"}})
	other.expect(ctx, http.StatusUnauthorized, http.MethodGet, "/whoami", nil)

	// Lee is seated in Riverside too, which sets nothing: Lakeside's switch closes
	// Lakeside alone, and the same sign-in through the other Entra tenant is admitted.
	seated := a.browser(t)
	assertRedirect(t, a.entraSignIn(ctx, seated, azureClaims(riversideTenant, "oid-lee", "lee@riverside.edu")), "/home", url.Values{})
	signedInAs(ctx, t, seated, "lee@riverside.edu")
}

// seamTenantNoTenant is the scenario "a person who is a member of no tenant is refused with no_tenant".
func seamTenantNoTenant[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newTenantApp(ctx, t, be)

	stranger := a.browser(t)
	assertRedirect(t, a.entraSignIn(ctx, stranger, azureClaims(azureTenant, "oid-new", "new@lakeside.edu")), "/login", url.Values{"code": {"no_tenant"}})
	stranger.expect(ctx, http.StatusUnauthorized, http.MethodGet, "/whoami", nil)
}

// seamTenantAdmitWithoutTenant is the scenario "a person who is a member of no tenant signs in when the policy admits people without a tenant".
func seamTenantAdmitWithoutTenant[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newTenantApp(ctx, t, be, signin.AdmitWithoutTenant())

	stranger := a.browser(t)
	assertRedirect(t, a.entraSignIn(ctx, stranger, azureClaims(azureTenant, "oid-new", "new@lakeside.edu")), "/home", url.Values{})
	signedInAs(ctx, t, stranger, "new@lakeside.edu")
}

// seamTenantDirectoryOnly is the scenario "a password sign-in by a person whose every tenant is directory only is refused".
func seamTenantDirectoryOnly[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newTenantApp(ctx, t, be)
	a.db.declareTenant(ctx, t, tenantLakeside, true, lakesideEntra)
	a.seed(ctx, t, "kim@lakeside.edu")
	a.seed(ctx, t, "lee@lakeside.edu")
	a.grant(ctx, t, "kim@lakeside.edu", accesstypes.DomainPolicyScope(tenantLakeside), member...)
	a.grant(ctx, t, "lee@lakeside.edu", accesstypes.DomainPolicyScope(tenantLakeside), member...)
	a.grant(ctx, t, "lee@lakeside.edu", accesstypes.DomainPolicyScope(tenantRiverside), member...)
	a.grant(ctx, t, "pat@lakeside.edu", accesstypes.DomainPolicyScope(tenantLakeside), member...)

	a.assertPasswordSignIn(ctx, t, "kim@lakeside.edu", http.StatusUnauthorized, "directory_only")
	a.assertPasswordSignIn(ctx, t, "lee@lakeside.edu", http.StatusOK, "")

	b := a.browser(t)
	assertRedirect(t, a.entraSignIn(ctx, b, azureClaims(azureTenant, "oid-pat", "pat@lakeside.edu")), "/home", url.Values{})
	signedInAs(ctx, t, b, "pat@lakeside.edu")
}

// seamTenantStaff is the scenario "a person holding a global role is the application's staff".
func seamTenantStaff[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newTenantApp(ctx, t, be)
	// The person signed in once before the role was given, through the Workspace no
	// tenant has: the registration's rule made the account and its link, and the policy
	// refused a member of no tenant.
	assertRedirect(t, a.googleSignIn(ctx, a.browser(t), googleClaims("sub-ops", "ops@lakeside.edu")), "/login", url.Values{"code": {"no_tenant"}})
	a.grant(ctx, t, "ops@lakeside.edu", accesstypes.GlobalPolicyScope(), "Administrator")

	b := a.browser(t)
	assertRedirect(t, a.googleSignIn(ctx, b, googleClaims("sub-ops", "ops@lakeside.edu")), "/home", url.Values{})
	v := signedInAs(ctx, t, b, "ops@lakeside.edu")
	assertEventsSeen(t, v, "google:lakeside")
}

// seamTenantFirstLink is the scenario "an account created ahead that has never signed in is linked through the directory of the one tenant it belongs to and through no other".
func seamTenantFirstLink[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newTenantApp(ctx, t, be)
	a.db.declareTenant(ctx, t, tenantLakeside, false, lakesideEntra)
	// Pat is created ahead, with no password, and seated in Lakeside, which is not
	// directory only: it admits everyone it seats, however they signed in.
	a.grant(ctx, t, "pat@lakeside.edu", accesstypes.DomainPolicyScope(tenantLakeside), member...)
	// Ops is the application's own staff, created ahead with a global role.
	a.grant(ctx, t, "ops@lakeside.edu", accesstypes.GlobalPolicyScope(), "Administrator")

	// Pat's name through a directory that is not Lakeside's links nothing: nothing but
	// the name ties the account to whoever signs in, and a directory asserts the names
	// it likes. The refusal is a stranger's, and the session reaches nothing.
	workspace := a.browser(t)
	assertRedirect(t, a.googleSignIn(ctx, workspace, googleClaims("sub-claimed", "pat@lakeside.edu")), "/login", url.Values{"code": {"not_invited"}})
	workspace.expect(ctx, http.StatusUnauthorized, http.MethodGet, "/whoami", nil)
	other := a.browser(t)
	assertRedirect(t, a.entraSignIn(ctx, other, azureClaims(riversideTenant, "oid-claimed", "pat@lakeside.edu")), "/login", url.Values{"code": {"not_invited"}})
	other.expect(ctx, http.StatusUnauthorized, http.MethodGet, "/whoami", nil)

	// Staff hold no role in any one tenant, so no tenant's directory vouches for them:
	// an account created ahead for one, with no password, is not linked by its name.
	staff := a.browser(t)
	assertRedirect(t, a.googleSignIn(ctx, staff, googleClaims("sub-ops", "ops@lakeside.edu")), "/login", url.Values{"code": {"not_invited"}})
	staff.expect(ctx, http.StatusUnauthorized, http.MethodGet, "/whoami", nil)

	// Lakeside's own directory vouches for Lakeside's own people: Pat's first sign-in
	// through it is linked to the account, and the refused sign-ins left nothing that
	// stands in its way.
	b := a.browser(t)
	assertRedirect(t, a.entraSignIn(ctx, b, azureClaims(azureTenant, "oid-pat", "pat@lakeside.edu")), "/home", url.Values{})
	signedInAs(ctx, t, b, "pat@lakeside.edu")
}

// seamTenantChainedRule is the scenario "the application's own rule is asked after the tenant policy allows".
func seamTenantChainedRule[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newTenantApp(ctx, t, be)
	a.db.declareTenant(ctx, t, tenantLakeside, false, lakesideEntra)
	a.grant(ctx, t, "pat@lakeside.edu", accesstypes.DomainPolicyScope(tenantLakeside), member...)
	var asked atomic.Int32
	a.hooks.set(func(h *hooks[Tx]) {
		h.policy = func(*sessioninfo.NewSessionRequest) *signin.Decision {
			asked.Add(1)

			return signin.Deny("app_denied")
		}
	})

	b := a.browser(t)
	assertRedirect(t, a.entraSignIn(ctx, b, azureClaims(azureTenant, "oid-pat", "pat@lakeside.edu")), "/login", url.Values{"code": {"app_denied"}})
	b.expect(ctx, http.StatusUnauthorized, http.MethodGet, "/whoami", nil)
	if got := asked.Load(); got != 1 {
		t.Errorf("the application's own rule was asked %d times after the tenant policy allowed, want once", got)
	}

	// A stranger from a directory no tenant declares (the lakeside declaration would
	// refuse them by invitation only before any policy ran) is provisioned by the
	// registration's rule and denied by the tenant policy, which the own rule never
	// sees.
	stranger := a.browser(t)
	assertRedirect(t, a.entraSignIn(ctx, stranger, azureClaims(riversideTenant, "oid-new", "new@riverside.edu")), "/login", url.Values{"code": {"no_tenant"}})
	if got := asked.Load(); got != 1 {
		t.Errorf("the application's own rule was asked %d times in all, want still once: it is not asked after the tenant policy denies", got)
	}
}
