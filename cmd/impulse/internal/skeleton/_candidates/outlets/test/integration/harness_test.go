package integration

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/access/accesstest"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/auth/members"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/auth/staff"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/identity/membersidentity"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/identity/staffidentity"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/router"
	initiator "github.com/impulseframework/impulse/db"
	"github.com/impulseframework/impulse/db/dbtest"
	"github.com/impulseframework/impulse/logger"
	"github.com/impulseframework/impulse/resource"
	"github.com/impulseframework/impulse/resource/live"
	"github.com/impulseframework/impulse/session"
	"github.com/impulseframework/impulse/session/mail"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/sessiontest"
)

const (
	migrationsSource = "file://../../schema/migrations"
	devSeedSource    = "file://../../schema/devseed"

	// The development tenants, matching schema/devseed: a tenant's key is an id, and
	// the seed gives the two fixed ones.
	north = "11111111-1111-4111-8111-111111111111"
	south = "22222222-2222-4222-8222-222222222222"

	// The development identities the served suites act as, by the usernames they sign
	// in with: the staff logins admin (Administrator, and TenantAdministrator in every
	// tenant) and member (TenantAdministrator and DeviceOperator in north only, so a
	// token of theirs reads the readings there through the devices outlet); and the
	// portal's client, a member of the members auth who signs in through the simulated
	// directory and holds TenantAdministrator in north. The roles are held by the ids of
	// their accounts (served.adminID, served.memberID, served.clientID), which is how a
	// permission store names a person.
	adminUser     = "admin"
	memberUser    = "member"
	clientUser    = "client"
	adminPassword = "open-the-console-first"

	// The browser outlets' API prefixes.
	consoleAPI = "/console/api"
	portalAPI  = "/portal/api"

	// directoryTenant is the Microsoft tenant the portal's directory registration admits
	// in the served suites, by its tenant id: the connection of a member's identity link.
	directoryTenant = "00000000-0000-0000-0000-000000000000"
)

// servedConfigurer implements app.Configurer over the real dependencies: the test
// database, the real permission engine, and a real session manager, so the suites
// exercise the same served stack main composes.
type servedConfigurer struct {
	db      *initiator.SpannerDB
	auth    *staff.Auth
	members *members.Auth
	live    *live.Fake
	tenants *resource.TenantRoster
}

// TenantRoster is the tenant roster over the test database, read from the Tenants table
// the development seed filled and kept current as production's data level keeps it: a
// tenant written through the API reaches it after the commit, and the served stack
// filters it by the foothold answer of the engine of the auth the request came through.
func (c *servedConfigurer) TenantRoster() *resource.TenantRoster {
	return c.tenants
}

// TenantDeclarations is the roster's copy of what each tenant declares about who may
// enter it, as the served application reads it.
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

func (c *servedConfigurer) Members() *members.Auth { return c.members }

// MembersIdentity is the members auth's identity client, which the test members auth
// built the same way.
func (c *servedConfigurer) MembersIdentity() *membersidentity.Client { return c.members.Identity() }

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

func (c *servedConfigurer) PortalDist() string { return "" }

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
	// access is the staff auth's engine, members the members auth's, and membersAuth
	// the members auth itself, for a suite that creates a member as an operator would;
	// staffAuth is the staff auth, for a suite that creates a staff login of its own
	// beside the development ones.
	access      *access.Client
	members     *access.Client
	membersAuth *members.Auth
	staffAuth   *staff.Auth
	// adminID and memberID are the ids of the staff logins' accounts, and clientID the
	// id of the portal's client's account in the members auth: what each auth's
	// permission store holds their roles under and what the methods of the auth's
	// generated management name them by. The usernames are what they sign in with.
	adminID, memberID, clientID string
	// db is the test database, for the suites that read a table directly.
	db *initiator.SpannerDB
	// tenants is the roster the stack serves from, for a suite that writes what a
	// tenant declares in code, as a sign-in would, and reloads it as a write path does.
	tenants *resource.TenantRoster
	// membersMail is the recorder the members auth sends its mail to: the code that
	// confirms the address a member gives at their first sign-in through the directory.
	membersMail *mail.Recorder
	// console and portal are the two session-serving outlets the browsers reach: each
	// under its prefix, with its auth's cookies and the codes its auth's recorder holds,
	// which a sign-in waits for.
	console, portal *sessiontest.Outlet
}

// newServed provisions the database the way the deployment does (the schema and the
// development tenants, then each auth opened over it with its embedded role file validated
// against the collection), creates the development identities as the bootstrap does (each
// user, then its roles, held by the id of the user's account), and serves the full router.
// The server is allocated before the members auth so the auth's directory callback can
// name the server's own address.
func newServed(ctx context.Context, t *testing.T) *served {
	t.Helper()

	db, err := dbtest.Prepare(ctx, t, migrationsSource, devSeedSource)
	if err != nil {
		t.Fatal(err)
	}

	// The live service both engines signal policy changes through, the App follows its
	// feature flags from, and the tenant roster reloads on: in-memory in the suites.
	svc := live.NewFake()
	// The tenant roster, started over the seeded tenants as production's data level
	// starts it; a tenant an invitation makes in a suite reaches it after the commit.
	roster := app.NewTenantRoster(resource.NewSpannerClient(db.Client), resource.WithTenantSignals(svc))
	if err := roster.Start(ctx); err != nil {
		t.Fatalf("resource.TenantRoster.Start() error = %v", err)
	}
	// The recorder the auths' mail goes to: the suites read the sign-in codes from it.
	sent := &mail.Recorder{}
	staffAuth, err := staff.New(ctx, db.Client, &staff.Settings{
		Collection:         router.Collection(),
		Signals:            svc,
		CookieKey:          testCookieKey,
		SessionTimeout:     time.Minute,
		Mail:               sent,
		MailLoginURL:       "http://outlets.test/console/login",
		DevicePage:         "/console/device",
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
		if err := staffAuth.Close(); err != nil {
			t.Errorf("staff.Auth.Close() error = %v", err)
		}
	})
	accessClient := staffAuth.Access()

	server := httptest.NewUnstartedServer(nil)
	t.Cleanup(server.Close)

	// The members auth: under the skipAuth build tag the directory is simulated and a
	// login that names the person returns straight to the callback, so the callback is
	// the registration detail that matters, beside a well-formed tenant id, which the
	// method validates at registration whether or not the directory is simulated. The
	// tenant is declared as one the deployment administers, so a sign-in through the
	// directory carries the tenant's own second factor and opens its session at the
	// callback, with no sign-in code asked, once the person's account holds a confirmed
	// address: the directory vouches for none, so their first sign-in waits for the code
	// that confirms one, mailed to the members auth's own recorder (served.membersMail).
	membersSent := &mail.Recorder{}
	membersAuth, err := members.New(ctx, db.Client, &members.Settings{
		Collection:     router.Collection(),
		Signals:        svc,
		CookieKey:      testCookieKey,
		SessionTimeout: time.Minute,
		Mail:           membersSent,
		MailLoginURL:   "http://outlets.test/portal/login",
		LoginURL:       "/portal/login",
		Directory:      members.DirectorySettings{ClientID: "outlets-test", TenantID: directoryTenant, AdministeredTenants: directoryTenant, RedirectURL: "http://" + server.Listener.Addr().String() + portalAPI + "/user/directory/callback"},
		// The declaration reader the sign-in rule reads with; the development seed
		// makes the directory above north's.
		TenantDeclarations: app.NewTenantDeclarationReader(),
		TenantDirectories:  app.NewTenantDirectoryReader(),
	})
	if err != nil {
		t.Fatalf("members.New() error = %v", err)
	}
	t.Cleanup(func() {
		if err := membersAuth.Close(); err != nil {
			t.Errorf("members.Auth.Close() error = %v", err)
		}
	})
	membersAccess := membersAuth.Access()
	// The portal's client is a member: the directory proves who they are, so they hold
	// no password here. A role is held by an account, so the client is created as the
	// bootstrap creates a member: a user without a password under the name the directory
	// will present, which their first sign-in links to, and then the membership, held by
	// the id of that user's account, in the members store.
	client, err := membersAuth.Session().API().CreateSessionUser(ctx, &session.CreateUserRequest{Username: clientUser})
	if err != nil {
		t.Fatalf("CreateSessionUser(%s) in the members auth error = %v", clientUser, err)
	}
	clientID := client.String()
	if err := membersAccess.UserManager().AddUserRoles(ctx, accesstypes.DomainPolicyScope(north), accesstypes.User(clientID), "TenantAdministrator"); err != nil {
		t.Fatalf("AddUserRoles(%s, north) error = %v", clientUser, err)
	}

	// The staff logins, each user first: a role is held by an account, and the
	// permission store names a person by the id of theirs, never by the username.
	passwordAuth := staffAuth.Session()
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
	// the others in north alone.
	assignments := []struct {
		login string
		scope accesstypes.PolicyScope
		role  accesstypes.Role
	}{
		{adminUser, accesstypes.GlobalPolicyScope(), accesstypes.SuperAdministrator},
		{adminUser, accesstypes.GlobalPolicyScope(), "Administrator"},
		{adminUser, accesstypes.EveryDomainPolicyScope(), "TenantAdministrator"},
		{memberUser, accesstypes.DomainPolicyScope(north), "TenantAdministrator"},
		{memberUser, accesstypes.DomainPolicyScope(north), "DeviceOperator"},
	}
	for _, a := range assignments {
		if err := accessClient.UserManager().AddUserRoles(ctx, a.scope, accesstypes.User(ids[a.login]), a.role); err != nil {
			t.Fatalf("AddUserRoles(%s, %v) error = %v", a.login, a.scope, err)
		}
	}

	// The snapshot swap is asynchronous: wait until the last-provisioned assignment is
	// visible to the engine before serving.
	accesstest.WaitForDomains(ctx, t, accessClient, accesstypes.User(ids[memberUser]), []accesstypes.Domain{north})
	accesstest.WaitForDomains(ctx, t, membersAccess, accesstypes.User(clientID), []accesstypes.Domain{north})

	a := app.New(&servedConfigurer{db: db, auth: staffAuth, members: membersAuth, live: svc, tenants: roster})
	// The App reads its feature flags as it is built; Start reports a copy that could
	// not be read and follows the table until the test ends.
	if err := a.Start(ctx); err != nil {
		t.Fatalf("app.Start() error = %v", err)
	}
	server.Config.Handler = router.New(a, router.Hooks{})
	server.Start()

	return &served{
		server: server, access: accessClient, tenants: roster, members: membersAccess, membersAuth: membersAuth, staffAuth: staffAuth, adminID: ids[adminUser], memberID: ids[memberUser], clientID: clientID, db: db, membersMail: membersSent,
		console: &sessiontest.Outlet{BaseURL: server.URL, API: consoleAPI, SessionCookie: staff.Name, XSRFCookie: staff.XSRFCookie, Codes: sessiontest.NewCodes(sent)},
		portal:  &sessiontest.Outlet{BaseURL: server.URL, API: portalAPI, SessionCookie: members.Name, XSRFCookie: members.XSRFCookie, Codes: sessiontest.NewCodes(membersSent)},
	}
}

// testCookieKey encrypts and authenticates session cookies in the suites; any 32 bytes will do.
const testCookieKey = "dGVzdC1jb29raWUta2V5LXRlc3QtY29va2llLWtleS0xMjM0NTY="

// loginPortal signs the browser in on the portal as user through the simulated directory
// and returns the callback's status and where it sent the browser: the page the login
// named. A directory vouches for no address, so the first sign-in of a person whose
// account holds none waits at the login page for the code that confirms one: the helper
// gives the address and answers the code as the person would, and returns the page the
// sign-in then goes on to. A sign-in held for anything else is returned as the callback
// left it. Under the default build the round trip skips the test.
func loginPortal(ctx context.Context, t *testing.T, b *sessiontest.Browser, user string) (status int, location string) {
	t.Helper()

	status, location = b.DirectoryRoundTrip(ctx, "directory", user, portalPage)
	held, err := url.Parse(location)
	if err != nil {
		t.Fatalf("the callback sent the browser to %q: %v", location, err)
	}
	if status != http.StatusFound || held.Query().Get("pending") != string(sessioninfo.PendingMFA) {
		return status, location
	}
	if pending := b.Pending(ctx); pending.EmailCode == nil || !pending.EmailCode.EnrollEmail {
		return status, location
	}
	if status, body := b.EnterCode(ctx, user, false); status != http.StatusOK {
		t.Fatalf("verifying the code that confirms the address of %s: status %d: %s", user, status, body)
	}

	return http.StatusFound, held.Query().Get("returnUrl")
}

// machine issues one request as a machine client carrying the bearer key (empty for an
// unauthenticated probe).
func machine(ctx context.Context, t *testing.T, s *served, token, method, path string) (status int, body []byte) {
	t.Helper()

	req, err := http.NewRequestWithContext(ctx, method, s.server.URL+path, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	body, err = io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}

	return resp.StatusCode, body
}
