package authz

import (
	"encoding/base64"
	"net/http"
	"testing"

	"github.com/go-playground/validator/v10"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/access/accesstest"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/auth/members"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/auth/staff"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/identity/membersidentity"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/identity/staffidentity"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/router"
	initiator "github.com/impulseframework/impulse/db"
	"github.com/impulseframework/impulse/identity"
	"github.com/impulseframework/impulse/identity/identitytest"
	"github.com/impulseframework/impulse/logger"
	"github.com/impulseframework/impulse/resource"
	"github.com/impulseframework/impulse/resource/live"
	"github.com/impulseframework/impulse/session/sessiontest"
)

// testUser is the assumed identity every request carries; the suites script what it is
// permitted to do per test via grants. The generated matrix addresses one tenant, the
// generated router's TestDomain, which newTestHandler adds to the test application's
// tenant roster. testAccount is the id of the person's account, which a signed-in session
// carries beside the username and the permission store names the person by: a create of a
// row that belongs to the account that creates it is stamped with it before the
// permission check refuses or admits the create, as a real person's is.
const (
	testUser    = "authz-user"
	testAccount = "7e57ac00-0000-4000-8000-000000000000"
)

// testConfigurer implements app.Configurer over the test dependencies, so the App is
// assembled through the same seam main assembles it through. Session is nil: the App
// owns no router, these suites compose the API surface through router.NewTestRouter,
// and nothing on that path touches the session.
type testConfigurer struct {
	db      *initiator.SpannerDB
	g       grants
	live    *live.Fake
	tenants *resource.TenantRoster
}

func (c *testConfigurer) ResourceClient() resource.Client {
	return resource.NewSpannerClient(c.db.Client)
}

// CursorKey seals the cursors the suites' paged lists issue; any key serves a test process.
func (c *testConfigurer) CursorKey() *resource.CursorKey {
	key, err := resource.NewCursorKey(base64.StdEncoding.EncodeToString([]byte("skeleton-test-cursor-key-material!!")))
	if err != nil {
		panic(err)
	}

	return key
}

func (c *testConfigurer) Access() access.Controller {
	_, tenantAdministrators := staff.AdministratorRoles()

	return accesstest.Scripted(c.g, tenantAdministrators)
}

func (c *testConfigurer) Staff() *staff.Auth { return nil }

// StaffIdentity is the staff auth's identity client over the scripted engine: the matrix
// drives the generated methods' routes as it drives every other, and a denied case is
// answered before any of them runs. The client makes the tenants, so it takes the
// generated maker over the suites' roster, and the roles a tenant's administrator holds,
// as the staff auth names them: what reaches the maker is the check of the details an
// invitation that makes a tenant carries, in a transaction that is rolled back.
func (c *testConfigurer) StaffIdentity() *staffidentity.Client {
	_, tenantAdministrators := staff.AdministratorRoles()
	client, err := staffidentity.NewClient(c.Access(), identitytest.NoSessions{}, app.NewTenantMaker(c.TenantRoster(), c.Live()), identity.WithAdministratorRoles(tenantAdministrators))
	if err != nil {
		panic(err)
	}

	return client
}

func (c *testConfigurer) Members() *members.Auth { return nil }

// MembersIdentity is the members auth's identity client over the scripted engine: the matrix
// drives the generated methods' routes as it drives every other, and a denied case is
// answered before any of them runs.
func (c *testConfigurer) MembersIdentity() *membersidentity.Client {
	client, err := membersidentity.NewClient(c.Access(), identitytest.NoSessions{})
	if err != nil {
		panic(err)
	}

	return client
}

func (c *testConfigurer) Validator() *validator.Validate {
	return validator.New()
}

func (c *testConfigurer) LogExporter() logger.Exporter {
	return logger.NewConsoleExporter()
}

// AppVersion is dev: the matrix drives the bare test router, which checks no version.
func (c *testConfigurer) AppVersion() string {
	return "dev"
}

// Environment is none: the suites run as production does, which names no environment.
func (c *testConfigurer) Environment() string {
	return ""
}

func (c *testConfigurer) ConsoleDist() string { return "" }

func (c *testConfigurer) PortalDist() string { return "" }

// Live is an in-memory live service: the live service is required in every
// application, so the suites' App starts with a fake nothing subscribes through.
func (c *testConfigurer) Live() live.Service {
	if c.live == nil {
		c.live = live.NewFake()
	}

	return c.live
}

// LiveOrigins names no change feed origin: the suites serve no live pages.
func (c *testConfigurer) LiveOrigins() []string {
	return nil
}

// TenantRoster is the suites' tenant roster: the generated matrix's one domain value,
// added rather than read, since the empty test schema holds no tenant row and nothing
// starts the roster. resource.SessionPermissions filters it by the case's grants, and
// under concealed domains a case carrying no grants has no foothold and is answered as
// if the domain did not exist, which the scripted engine's UserHasGrants decides.
func (c *testConfigurer) TenantRoster() *resource.TenantRoster {
	return c.tenants
}

// TenantDeclarations is nil in the suites: the matrix asks the engines' answers, and
// with no declarations every tenant admits every session.
func (c *testConfigurer) TenantDeclarations() resource.TenantDeclarations {
	return nil
}

// newTestHandler composes the pipeline under test: the application's generated
// handlers served through the generated test router, behind an identity-seeding
// wrapper that stands in for the session middleware.
func newTestHandler(t *testing.T, db *initiator.SpannerDB, g grants) http.Handler {
	t.Helper()

	roster := app.NewTenantRoster(resource.NewSpannerClient(db.Client))
	roster.Add(router.TestDomain)
	a := app.New(&testConfigurer{db: db, g: g, tenants: roster})
	// The App reads its feature flags as it is built, so a suite that flips a flag
	// before newTestHandler drives the App in that state; Start reports a copy that
	// could not be read and follows the table until the test ends.
	if err := a.Start(t.Context()); err != nil {
		t.Fatalf("app.Start() error = %v", err)
	}

	account, err := impulse.UUIDFromString(testAccount)
	if err != nil {
		t.Fatalf("impulse.UUIDFromString(%s) error = %v", testAccount, err)
	}

	return sessiontest.SignedIn(testUser, account, router.NewTestRouter(a))
}
