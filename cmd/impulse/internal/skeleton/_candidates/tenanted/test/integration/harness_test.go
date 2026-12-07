package integration

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/access/accesstest"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/tenanted/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/tenanted/pkg/auth/staff"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/tenanted/pkg/identity/staffidentity"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/tenanted/pkg/router"
	initiator "github.com/impulseframework/impulse/db"
	"github.com/impulseframework/impulse/db/dbtest"
	"github.com/impulseframework/impulse/logger"
	"github.com/impulseframework/impulse/resource"
	"github.com/impulseframework/impulse/resource/live"
	"github.com/impulseframework/impulse/session"
	"github.com/impulseframework/impulse/session/mail"
	"github.com/impulseframework/impulse/session/sessiontest"
)

const (
	migrationsSource = "file://../../schema/migrations"
	devSeedSource    = "file://../../schema/devseed"

	// The development tenants, matching schema/devseed: a tenant's key is an id, and
	// the seed gives the two fixed ones.
	north = "11111111-1111-4111-8111-111111111111"
	south = "22222222-2222-4222-8222-222222222222"

	// The development logins the served suites sign in as, by the usernames they sign in
	// with: admin holds Administrator and TenantAdministrator in every tenant, member
	// holds TenantAdministrator in north only. The roles are held by the ids of the
	// logins' accounts (served.adminID, served.memberID), which is how the permission
	// store names a person.
	adminUser     = "admin"
	memberUser    = "member"
	adminPassword = "open-the-console-first"
)

// servedConfigurer implements app.Configurer over the real dependencies: the test
// database, the real permission engine, and a real session manager, so the suites
// exercise the same served stack main composes.
type servedConfigurer struct {
	db      *initiator.SpannerDB
	auth    *staff.Auth
	live    *live.Fake
	tenants *resource.TenantRoster
}

// TenantRoster is the tenant roster over the test database, read from the Tenants table
// the development seed filled and kept current as production's data level keeps it: a
// tenant written through the API reaches it after the commit, and the served stack
// filters it by the engine's foothold answer.
func (c *servedConfigurer) TenantRoster() *resource.TenantRoster {
	return c.tenants
}

// TenantDeclarations is the roster's copy of what each tenant declares about who may
// enter it, as production's data level answers: a declaration the suites write through
// the API decides the next request.
func (c *servedConfigurer) TenantDeclarations() resource.TenantDeclarations {
	return c.tenants.Declarations
}

func (c *servedConfigurer) ResourceClient() resource.Client {
	return resource.NewSpannerClient(c.db.Client)
}

// CursorKey seals the cursors the suites' paged lists issue; any key serves a test process.
func (c *servedConfigurer) CursorKey() *resource.CursorKey {
	key, err := resource.NewCursorKey(base64.StdEncoding.EncodeToString([]byte("skeleton-test-cursor-key-material!!")))
	if err != nil {
		panic(err)
	}

	return key
}

func (c *servedConfigurer) Access() access.Controller { return c.auth.Access() }

func (c *servedConfigurer) Staff() *staff.Auth { return c.auth }

// StaffIdentity is the staff auth's identity client, which the test auth built when it
// opened as the served application's does, so the suites drive the generated management
// as the served application does.
func (c *servedConfigurer) StaffIdentity() *staffidentity.Client { return c.auth.Identity() }

func (c *servedConfigurer) Validator() *validator.Validate { return validator.New() }

func (c *servedConfigurer) LogExporter() logger.Exporter { return logger.NewConsoleExporter() }

// AppVersion is dev: the served stack's version check answers every release, so no
// suite's request is refused for the release it carries.
func (c *servedConfigurer) AppVersion() string {
	return "dev"
}

// Environment is none: the suites run as production does, which names no environment.
func (c *servedConfigurer) Environment() string {
	return ""
}

func (c *servedConfigurer) ConsoleDist() string { return "" }

// Live is the in-memory live service the auths' permission engines signal policy
// changes through: the live service is required in every application.
func (c *servedConfigurer) Live() live.Service {
	return c.live
}

// LiveOrigins names no change feed origin: the suites serve no live pages.
func (c *servedConfigurer) LiveOrigins() []string {
	return nil
}

// served is one running instance of the application under test.
type served struct {
	server *httptest.Server
	access *access.Client
	// auth is the staff auth the instance binds to, for a suite that creates a login of
	// its own beside the development ones.
	auth *staff.Auth
	// adminID and memberID are the ids of the development logins' accounts: what the
	// permission store holds their roles under and what the methods of the auth's
	// generated management name them by. The usernames are what they sign in with.
	adminID, memberID string
	// db is the test database, for a suite that reads what the stack recorded.
	db *initiator.SpannerDB
	// mail is the recorder the staff auth sends its mail to, where a suite reads the
	// sign-in code a sign-in waits for.
	mail *mail.Recorder
	// codeMu lets one sign-in at a time run its second factor on the stack, so the code a
	// browser reads from the recorder is its own, and trusted holds, per login, the token
	// of the browser the login asked to be remembered at their first sign-in, which their
	// later sign-ins carry (browser.signIn).
	codeMu  sync.Mutex
	trusted map[string]*http.Cookie
}

// newServed provisions the database the way the deployment does (the schema and the
// development tenants, then the auth opened over it with its embedded role file validated
// against the collection), creates the development logins as the bootstrap does (each
// user, then its roles, held by the id of the user's account), and serves the full
// router.
func newServed(ctx context.Context, t *testing.T) *served {
	t.Helper()

	db, err := dbtest.Prepare(ctx, t, migrationsSource, devSeedSource)
	if err != nil {
		t.Fatal(err)
	}

	// The live service the engine signals policy changes through, the App follows its
	// feature flags from, and the tenant roster reloads on: in-memory in the suites.
	svc := live.NewFake()
	// The tenant roster, started over the seeded tenants as production's data level
	// starts it; a tenant an invitation makes in a suite reaches it after the commit.
	roster := app.NewTenantRoster(resource.NewSpannerClient(db.Client), resource.WithTenantSignals(svc))
	if err := roster.Start(ctx); err != nil {
		t.Fatalf("resource.TenantRoster.Start() error = %v", err)
	}
	// The server is made before the auth so the google registration's redirect URL can
	// name its callback, the one setting of the registration the simulated directory
	// reads (the suites build with the skipAuth tag); it starts once the router exists.
	server := httptest.NewUnstartedServer(nil)
	// The recorder the staff auth's mail goes to: the suites read the sign-in codes from it.
	sent := &mail.Recorder{}
	auth, err := staff.New(ctx, db.Client, &staff.Settings{
		Collection:     router.Collection(),
		Signals:        svc,
		CookieKey:      testCookieKey,
		SessionTimeout: time.Minute,
		Mail:           sent,
		MailLoginURL:   "http://tenanted.test/login",
		LoginURL:       "/login",
		Google:         staff.GoogleSettings{ClientID: "tenanted-test", RedirectURL: "http://" + server.Listener.Addr().String() + "/api/user/google/callback"},
		// The sign-in rule reads what each tenant declares in the sign-in's transaction,
		// through the generated reader, as production does.
		TenantDeclarations: app.NewTenantDeclarationReader(),
		TenantDirectories:  app.NewTenantDirectoryReader(),
		// What makes a tenant from an accepted invitation, over the stack's roster and
		// live service, as production's data level hands it in.
		TenantMaker: app.NewTenantMaker(roster, svc),
	})
	if err != nil {
		t.Fatalf("staff.New() error = %v", err)
	}
	t.Cleanup(func() {
		if err := auth.Close(); err != nil {
			t.Errorf("staff.Auth.Close() error = %v", err)
		}
	})
	accessClient := auth.Access()

	// The development logins, each user first: a role is held by an account, and the
	// permission store names a person by the id of theirs, never by the username.
	passwordAuth := auth.Session()
	password := adminPassword
	ids := make(map[string]string, 2)
	for _, login := range []string{adminUser, memberUser} {
		id, err := passwordAuth.API().CreateSessionUser(ctx, &session.CreateUserRequest{Username: login, Password: &password})
		if err != nil {
			t.Fatalf("CreateSessionUser(%s) error = %v", login, err)
		}
		ids[login] = id.String()
	}
	// The memberships as the bootstrap identities hold them, under the ids of the
	// accounts: the administrator's domain role in every tenant domain, one membership,
	// and the member's in north alone.
	assignments := []struct {
		login string
		scope accesstypes.PolicyScope
		role  accesstypes.Role
	}{
		{adminUser, accesstypes.GlobalPolicyScope(), accesstypes.SuperAdministrator},
		{adminUser, accesstypes.GlobalPolicyScope(), "Administrator"},
		{adminUser, accesstypes.GlobalPolicyScope(), "FeatureAdministrator"},
		{adminUser, accesstypes.EveryDomainPolicyScope(), "TenantAdministrator"},
		{memberUser, accesstypes.DomainPolicyScope(north), "TenantAdministrator"},
	}
	for _, a := range assignments {
		if err := accessClient.UserManager().AddUserRoles(ctx, a.scope, accesstypes.User(ids[a.login]), a.role); err != nil {
			t.Fatalf("AddUserRoles(%s, %v) error = %v", a.login, a.scope, err)
		}
	}

	// The snapshot swap is asynchronous: wait until the last-provisioned assignment is
	// visible to the engine before serving.
	accesstest.WaitForDomains(ctx, t, accessClient, accesstypes.User(ids[memberUser]), []accesstypes.Domain{north})

	a := app.New(&servedConfigurer{db: db, auth: auth, live: svc, tenants: roster})
	// The App reads its feature flags as it is built; Start reports a copy that could
	// not be read and follows the table until the test ends.
	if err := a.Start(ctx); err != nil {
		t.Fatalf("app.Start() error = %v", err)
	}
	server.Config.Handler = router.New(a, router.Hooks{})
	server.Start()
	t.Cleanup(server.Close)

	return &served{server: server, access: accessClient, auth: auth, adminID: ids[adminUser], memberID: ids[memberUser], db: db, mail: sent, trusted: map[string]*http.Cookie{}}
}

// testCookieKey signs session cookies in the suites; any 32 bytes will do.
const testCookieKey = "dGVzdC1jb29raWUta2V5LXRlc3QtY29va2llLWtleS0xMjM0NTY="

// browser is one browser's view of the served application: a cookie jar and the XSRF
// token the session middleware issued into it.
type browser struct {
	*sessiontest.Browser
	t    *testing.T
	base string
	// served is the stack the browser is on, whose recorder holds the code a sign-in
	// waits for and whose trusted tokens a remembered browser carries.
	served *served
}

func newBrowser(t *testing.T, s *served) *browser {
	t.Helper()

	return &browser{Browser: sessiontest.NewBrowser(t, s.server.URL, staff.XSRFCookie), t: t, base: s.server.URL, served: s}
}

// login posts the credentials to the login route and returns the status.
func (b *browser) login(ctx context.Context, user, password string) (status int, body []byte) {
	b.t.Helper()

	credentials, err := json.Marshal(map[string]string{"username": user, "password": password})
	if err != nil {
		b.t.Fatal(err)
	}

	return b.Do(ctx, http.MethodPost, "/api/user/password/login", credentials)
}

// signedIn returns a browser signed in as the development login, through the password
// and the second factor the auth's sign-in setting requires (browser.signIn).
func signedIn(ctx context.Context, t *testing.T, s *served, user string) *browser {
	t.Helper()

	b := newBrowser(t, s)
	b.signIn(ctx, user)

	return b
}
