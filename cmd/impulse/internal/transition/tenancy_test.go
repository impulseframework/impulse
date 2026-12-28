package transition

import (
	"errors"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/authpkg"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton"
)

const beaconConfig = `package config

import (
	"context"

	cloudspanner "cloud.google.com/go/spanner"
	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/access"
)

// DataConfiguration is the second level.
type DataConfiguration struct {
	spannerClient *cloudspanner.Client
	access        *access.Client
}

// NewDataConfiguration opens the clients.
func NewDataConfiguration(ctx context.Context) (*DataConfiguration, error) {
	spannerClient, accessClient, err := open(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "open()")
	}

	return &DataConfiguration{
		spannerClient: spannerClient,
		access:        accessClient,
	}, nil
}
`

const beaconApp = `package app

// Configurer carries the dependencies for an App.
type Configurer interface {
	Access() string
	ConsoleDist() string
}

// App implements the handlers.
type App struct {
	access      string
	consoleDist string
}

// New constructs an App.
func New(cfg Configurer) *App {
	return &App{
		access:      cfg.Access(),
		consoleDist: cfg.ConsoleDist(),
	}
}
`

// liveConfig is the base's data level: a resource client and the live service the roster
// is handed as its signals.
const liveConfig = `package config

import (
	"context"

	cloudspanner "cloud.google.com/go/spanner"
	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/resource"
	livefirestore "github.com/impulseframework/impulse/resource/live/firestore"
)

// DataConfiguration is the second level.
type DataConfiguration struct {
	spannerClient  *cloudspanner.Client
	resourceClient *resource.SpannerClient
	live           *livefirestore.Service
}

// NewDataConfiguration opens the clients.
func NewDataConfiguration(ctx context.Context) (*DataConfiguration, error) {
	spannerClient, liveService, err := open(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "open()")
	}

	return &DataConfiguration{
		spannerClient:  spannerClient,
		resourceClient: resource.NewSpannerClient(spannerClient),
		live:           liveService,
	}, nil
}
`

// permissionsApp is the base's App: its UserPermissions passes no roster, since an
// untenanted application lists no domain.
const permissionsApp = `package app

import (
	"net/http"

	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/resource"
)

// Configurer carries the dependencies for an App.
type Configurer interface {
	Access() access.Controller
	ConsoleDist() string
}

// App implements the handlers.
type App struct {
	access      access.Controller
	consoleDist string
	collection  *resource.GeneratedCollection
}

// New constructs an App.
func New(cfg Configurer) *App {
	return &App{
		access:      cfg.Access(),
		consoleDist: cfg.ConsoleDist(),
	}
}

// UserPermissions returns the permission checker for a request.
func (a *App) UserPermissions(r *http.Request) resource.UserPermissions {
	return resource.SessionPermissions(r.Context(), a.access.ForUser, a.access.ForRole, nil, nil, a.collection)
}
`

func tenancyFiles() map[string]string {
	return map[string]string{
		"pkg/config/data.go": beaconConfig,
		"app/app.go":         beaconApp,
		"schema/migrations/000001_Sessions.up.sql":   "CREATE TABLE Sessions (Id STRING(36) NOT NULL) PRIMARY KEY (Id);\n",
		"schema/migrations/000001_Sessions.down.sql": "DROP TABLE Sessions;\n",
		"schema/migrations/000002_Users.up.sql":      "CREATE TABLE SessionUsers (Id STRING(36) NOT NULL) PRIMARY KEY (Id);\n",
		"schema/migrations/000002_Users.down.sql":    "DROP TABLE SessionUsers;\n",
		"web/console/src/app/core/api/api.ts":        "export const api = 1;\n",
	}
}

func TestTenancyValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		table   string
		wantErr string
	}{
		{name: "the default table", table: "Tenants"},
		{name: "a two-word table", table: "BusinessUnits"},
		{name: "a singular table", table: "Tenant", wantErr: `table "Tenant"`},
		{name: "a lower-case table", table: "tenants", wantErr: `table "tenants"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := Tenancy{Table: tt.table}.Validate(beacon(t, tenancyFiles()))
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate() error = %v", err)
				}

				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Validate() error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestTenancyNames(t *testing.T) {
	t.Parallel()

	tests := []struct {
		table, name, segment, record string
	}{
		{"Tenants", "", "tenants", "Tenant"},
		{"BusinessUnits", "", "business-units", "BusinessUnit"},
		{"Companies", "", "companies", "Company"},
		{"Addresses", "", "addresses", "Address"},
		{"Branches", "", "branches", "Branch"},
		{"People", "Person", "people", "Person"},
	}
	for _, tt := range tests {
		t.Run(tt.table, func(t *testing.T) {
			t.Parallel()

			tn := Tenancy{Table: tt.table, recordName: tt.name}
			if got := tn.Segment(); got != tt.segment {
				t.Errorf("Segment() = %q, want %q", got, tt.segment)
			}
			if got := tn.Record(); got != tt.record {
				t.Errorf("Record() = %q, want %q", got, tt.record)
			}
		})
	}
}

func TestTenancyApply(t *testing.T) {
	t.Parallel()

	const program = "cmd/generate/resourcegenerator/main.go"
	wantProgram := strings.Replace(beaconProgram,
		"\t\tgeneration.GenerateRoutes(\"pkg/router\", \"api\"),\n",
		"\t\tgeneration.GenerateRoutes(\"pkg/router\", \"api\"),\n\t\tgeneration.WithConcealedDomains(),\n", 1)
	// The data level gains the roster field (and the resource import its type needs) and
	// the start where the configuration is built.
	withRosterField := func(config string) string {
		config = strings.Replace(config, "\t\"github.com/impulseframework/impulse/access\"\n", "\t\"github.com/impulseframework/impulse/access\"\n\t\"github.com/impulseframework/impulse/resource\"\n", 1)

		return strings.Replace(config, "\taccess        *access.Client\n}", "\taccess        *access.Client\n\ttenants       *resource.TenantRoster\n}", 1)
	}
	wantConfig := strings.Replace(withRosterField(beaconConfig),
		"\treturn &DataConfiguration{\n\t\tspannerClient: spannerClient,\n\t\taccess:        accessClient,\n\t}, nil\n",
		"\tconf := &DataConfiguration{\n\t\tspannerClient: spannerClient,\n\t\taccess:        accessClient,\n\t}\n\tif err := conf.startTenants(ctx); err != nil {\n\t\treturn nil, errors.Wrap(err, \"startTenants()\")\n\t}\n\n\treturn conf, nil\n", 1)
	wantApp := strings.Replace(beaconApp, "package app\n\n", "package app\n\nimport \"github.com/impulseframework/impulse/resource\"\n\n", 1)
	wantApp = strings.Replace(wantApp, "\tConsoleDist() string\n}", "\tConsoleDist() string\n\tTenancyConfigurer\n}", 1)
	wantApp = strings.Replace(wantApp, "\taccess      string\n\tconsoleDist string\n}", "\taccess       string\n\tconsoleDist  string\n\ttenants      *resource.TenantRoster\n\tdeclarations resource.TenantDeclarations\n}", 1)
	wantApp = strings.Replace(wantApp, "\t\taccess:      cfg.Access(),\n\t\tconsoleDist: cfg.ConsoleDist(),\n\t}", "\t\taccess:       cfg.Access(),\n\t\tconsoleDist:  cfg.ConsoleDist(),\n\t\ttenants:      cfg.TenantRoster(),\n\t\tdeclarations: cfg.TenantDeclarations(),\n\t}", 1)
	// The fixtures' data level holds no live service and their App composes no session
	// permissions, so the two edits that need them are recorded as the agent's.
	noSignals := "pkg/config/tenancy.go: DataConfiguration holds no *firestore.Service field (resource/live/firestore), so the roster is built without resource.WithTenantSignals and reloads at its backstop alone; pass the live service the level opens, so a tenant made on another instance reaches this one at once"
	noMenus := "web/console/src/app/app.menus.ts does not exist, so the tenant menus were not written: the Tenants menu (All tenants) and Tenant (Sign-in settings) ahead of the others, and the tenant's side of the auth's people in the System menu"
	noPermissions := "app/app.go: UserPermissions passes no nil roster to resource.SessionPermissions, so the roster's Domains and the declarations were not handed to it; pass a.tenants.Domains and a.declarations where the session permissions are composed, so a login's tenant list is the roster filtered by its footholds and by what each tenant declares"
	// The fixtures construct no auth, so the sign-in rule is the agent's.
	noAuth := "no auth package constructs a session.Auth, so no sign-in rule was set; where one is, set signin.TenantPolicy(resource.SignInRoles(<engine>.UserManager()), <handlers>.NewTenantDeclarationReader()) on the session with SetSignInPolicy before the first request, so a sign-in is admitted by what the person's tenants declare, and set signin.PasswordsDisabledByTenants(<engine>.UserManager(), resource.OutsideSignIn(<the Spanner client>, <handlers>.NewTenantDeclarationReader())) on it with SetPasswordDisabledCheck, which the account page's Password line follows"
	// Without an auth whose roles the application assigns, the roles of a person who
	// creates a tenant of their own are the agent's too.
	noSeatAuth := "no auth whose roles the application assigns constructs a session.Auth the scan reads, so the roles a person who creates a tenant of their own holds in it were not exposed on the app; the generated create-your-own route of the Tenant record asks the handlers for TenantAdministratorRoles() []accesstypes.Role (the domain roles that person holds in the new tenant, the auth's AdministratorRoles held in every tenant) beside the auth's identity client (<Auth>Identity()); add them where the App is declared"

	tests := []struct {
		name        string
		files       map[string]string
		wantDid     []string
		wantSkipped []string
		check       func(t *testing.T, a *app.App)
	}{
		{
			name:  "the base's seams without a live service or session permissions",
			files: tenancyFiles(),
			wantDid: []string{
				"cmd/generate/resourcegenerator/main.go: added WithConcealedDomains(); the tenant segment /tenants derives from the Tenant record",
				"schema/migrations/000003_Tenants.up.sql and .down.sql: the Tenants table (a generated id as its primary key, a unique Name, CreatedAt, when the tenant was made, DirectoryOnly and Disabled) and the TenantDirectories table (a tenant's directory with its DefaultSeat and AsksSecondFactor, held to one for a tenant and to one tenant by its two unique indexes)",
				"schema/devseed/000001_dev_tenants.up.sql and .down.sql: the development tenants North and South under fixed ids, a data migration for the bootstrap to apply before the logins",
				"pkg/resources/tenants.go: the Tenant resource struct, global, keyed by a generated id, listed in name order (@order(Name asc)), with CreatedAt for when each tenant was made (@tenantSince), its declaration's flag (DirectoryOnly), the column that says a tenant is disabled (Disabled) and change tracking",
				"pkg/resources/tenant_directories.go: the TenantDirectory resource struct, a tenant's directory, set from a sign-in and never typed, tenant-scoped under /tenants/{tenantID}/tenant-directories",
				"pkg/config/tenancy.go: the tenant roster (startTenants builds it with app.NewTenantRoster and starts it), TenantRoster() and TenantDeclarations() on DataConfiguration; pkg/config/data.go gained the field and the start",
				"app/tenancy.go: TenancyConfigurer (embedded in Configurer, asking TenantRoster() and TenantDeclarations()) and App.TenantRoster(); app/app.go gained the fields and their assignments",
				"ran go generate ./..., which emitted the Tenant and TenantDirectory resources, the tenant segment pair under /tenants/{tenantID}, the roster constructor NewTenantRoster and the declaration reader NewTenantDeclarationReader",
			},
			wantSkipped: []string{noSignals, noAuth, noSeatAuth, noPermissions, noMenus},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				if diff := cmp.Diff(wantConfig, read(t, a, "pkg/config/data.go")); diff != "" {
					t.Errorf("data.go mismatch (-want +got):\n%s", diff)
				}
				if diff := cmp.Diff(wantApp, read(t, a, "app/app.go")); diff != "" {
					t.Errorf("app.go mismatch (-want +got):\n%s", diff)
				}
				for rel, want := range map[string]string{
					"schema/migrations/000003_Tenants.up.sql":   "CREATE TABLE TenantDirectories (",
					"schema/migrations/000003_Tenants.down.sql": "DROP INDEX TenantDirectoriesByMethodConnection;\nDROP INDEX TenantDirectoriesByTenantId;\nDROP TABLE TenantDirectories;\nDROP INDEX TenantsByName;\nDROP TABLE Tenants;",
					"schema/devseed/000001_dev_tenants.up.sql":  "INSERT INTO Tenants (Id, Name, CreatedAt) VALUES ('11111111-1111-4111-8111-111111111111', 'North', PENDING_COMMIT_TIMESTAMP());",
					"pkg/resources/tenants.go":                  "package resources\n\nimport (\n\t\"time\"\n\n\t\"github.com/impulseframework/impulse\"\n\t\"github.com/impulseframework/impulse/resource\"\n)\n\ntype (\n\t// Tenant is the tenant record (@tenant)",
					"pkg/resources/tenant_directories.go":       "\t// @resource\n\t// @permissionScope(domain)\n\t// @tenantDirectory\n\t// @order(Method asc, Connection asc)\n\tTenantDirectory struct {\n\t\tID impulse.UUID `spanner:\"Id\"`\n\t\t// @domain\n\t\tTenantID impulse.UUID `spanner:\"TenantId\"`\n\t\t// @directoryMethod\n\t\tMethod string `spanner:\"Method\"`\n\t\t// @directoryConnection\n\t\tConnection string `spanner:\"Connection\"`\n\t\t// @directoryDefaultSeat\n\t\tDefaultSeat *string `spanner:\"DefaultSeat\"`\n\t\t// @directorySecondFactor\n\t\tAsksSecondFactor bool `spanner:\"AsksSecondFactor\"`\n\t}",
					"pkg/config/tenancy.go":                     "package config\n",
					"app/tenancy.go":                            "package app\n",
				} {
					if got := read(t, a, rel); !strings.Contains(got, want) {
						t.Errorf("%s lacks %q:\n%s", rel, want, got)
					}
				}
				// A directory's role is given at every sign-in, and again after a removal: the
				// table's comment and the record's say so, and neither says it is given once.
				for rel, wants := range map[string][]string{
					"schema/migrations/000003_Tenants.up.sql": {
						"-- DefaultSeat names the role the tenant gives a person who signs in through the\n-- directory and holds nothing in the tenant, at every sign-in,",
						"tied to the directory before the tenant took it, and\n-- whatever they hold in other tenants; a person an administrator removes from the\n-- tenant is given it again the next time they sign in through the directory.",
					},
					"pkg/resources/tenant_directories.go": {
						"\t// DefaultSeat is the role the tenant gives a person who signs in through the\n\t// directory and holds nothing in the tenant, at every sign-in:",
						"A person an administrator\n\t// removes from the tenant is given the role again the next time they sign in\n\t// through the directory: disabling their account keeps one person out while\n\t// the tenant is open, and making the tenant invite only keeps everyone out who\n\t// is not invited.",
					},
				} {
					got := read(t, a, rel)
					for _, want := range wants {
						if !strings.Contains(got, want) {
							t.Errorf("%s lacks %q:\n%s", rel, want, got)
						}
					}
					for _, old := range []string{"at their first sign-in", "given once"} {
						if strings.Contains(got, old) {
							t.Errorf("%s still says %q of the directory's role", rel, old)
						}
					}
				}
				wantNoTenantPageFiles(t, a)
				config := read(t, a, "pkg/config/tenancy.go")
				for _, want := range []string{"c.tenants = app.NewTenantRoster(resource.NewSpannerClient(c.spannerClient))", "// No live service field was found on DataConfiguration", "c.tenants.Start(ctx)", "func (c *DataConfiguration) TenantRoster() *resource.TenantRoster"} {
					if !strings.Contains(config, want) {
						t.Errorf("tenancy.go lacks %q:\n%s", want, config)
					}
				}
				resources := read(t, a, "pkg/resources/tenants.go")
				for _, want := range []string{"\t// @resource\n\t// @tenant\n\t// @order(Name asc)\n\tTenant struct {", "\t\t// @directoryOnly\n\t\tDirectoryOnly bool `spanner:\"DirectoryOnly\"`\n", "func (Tenant) Config() resource.Config {\n\treturn resource.Config{TrackChanges: true}\n}"} {
					if !strings.Contains(resources, want) {
						t.Errorf("tenants.go lacks %q:\n%s", want, resources)
					}
				}
				if config := read(t, a, "pkg/config/tenancy.go"); !strings.Contains(config, "func (c *DataConfiguration) TenantDeclarations() resource.TenantDeclarations {\n\treturn c.tenants.Declarations\n}") {
					t.Errorf("tenancy.go lacks the declarations accessor:\n%s", config)
				}
				if application := read(t, a, "app/tenancy.go"); !strings.Contains(application, "\tTenantDeclarations() resource.TenantDeclarations\n}") {
					t.Errorf("app/tenancy.go lacks the declarations in TenancyConfigurer:\n%s", application)
				}
			},
		},
		{
			name: "the skeleton's data level and app",
			files: func() map[string]string {
				files := tenancyFiles()
				files["pkg/config/data.go"] = liveConfig
				files["app/app.go"] = permissionsApp

				return files
			}(),
			wantDid: []string{
				"cmd/generate/resourcegenerator/main.go: added WithConcealedDomains(); the tenant segment /tenants derives from the Tenant record",
				"schema/migrations/000003_Tenants.up.sql and .down.sql: the Tenants table (a generated id as its primary key, a unique Name, CreatedAt, when the tenant was made, DirectoryOnly and Disabled) and the TenantDirectories table (a tenant's directory with its DefaultSeat and AsksSecondFactor, held to one for a tenant and to one tenant by its two unique indexes)",
				"schema/devseed/000001_dev_tenants.up.sql and .down.sql: the development tenants North and South under fixed ids, a data migration for the bootstrap to apply before the logins",
				"pkg/resources/tenants.go: the Tenant resource struct, global, keyed by a generated id, listed in name order (@order(Name asc)), with CreatedAt for when each tenant was made (@tenantSince), its declaration's flag (DirectoryOnly), the column that says a tenant is disabled (Disabled) and change tracking",
				"pkg/resources/tenant_directories.go: the TenantDirectory resource struct, a tenant's directory, set from a sign-in and never typed, tenant-scoped under /tenants/{tenantID}/tenant-directories",
				"pkg/config/tenancy.go: the tenant roster (startTenants builds it with app.NewTenantRoster and starts it), TenantRoster() and TenantDeclarations() on DataConfiguration; pkg/config/data.go gained the field and the start",
				"app/tenancy.go: TenancyConfigurer (embedded in Configurer, asking TenantRoster() and TenantDeclarations()) and App.TenantRoster(); app/app.go gained the fields and their assignments",
				"app/app.go: UserPermissions passes the roster's Domains and the declarations to resource.SessionPermissions",
				"ran go generate ./..., which emitted the Tenant and TenantDirectory resources, the tenant segment pair under /tenants/{tenantID}, the roster constructor NewTenantRoster and the declaration reader NewTenantDeclarationReader",
			},
			wantSkipped: []string{noAuth, noSeatAuth, noMenus},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				config := read(t, a, "pkg/config/tenancy.go")
				if want := "c.tenants = app.NewTenantRoster(c.resourceClient, resource.WithTenantSignals(c.live))"; !strings.Contains(config, want) {
					t.Errorf("tenancy.go lacks %q:\n%s", want, config)
				}
				data := read(t, a, "pkg/config/data.go")
				for _, want := range []string{"\ttenants        *resource.TenantRoster\n", "\tif err := conf.startTenants(ctx); err != nil {\n\t\treturn nil, errors.Wrap(err, \"startTenants()\")\n\t}\n"} {
					if !strings.Contains(data, want) {
						t.Errorf("data.go lacks %q:\n%s", want, data)
					}
				}
				application := read(t, a, "app/app.go")
				for _, want := range []string{"\tTenancyConfigurer\n}", "\ttenants      *resource.TenantRoster\n", "\tdeclarations resource.TenantDeclarations\n", "\t\ttenants:      cfg.TenantRoster(),\n", "\t\tdeclarations: cfg.TenantDeclarations(),\n", "resource.SessionPermissions(r.Context(), a.access.ForUser, a.access.ForRole, a.tenants.Domains, a.declarations, a.collection)"} {
					if !strings.Contains(application, want) {
						t.Errorf("app.go lacks %q:\n%s", want, application)
					}
				}
			},
		},
		{
			name: "an application without the skeleton's seams",
			files: map[string]string{
				"schema/migrations/000001_Sessions.up.sql":   "CREATE TABLE Sessions (Id STRING(36) NOT NULL) PRIMARY KEY (Id);\n",
				"schema/migrations/000001_Sessions.down.sql": "DROP TABLE Sessions;\n",
				"schema/devseed/000001_seed.up.sql":          "INSERT INTO Sessions (Id) VALUES ('x');\n",
			},
			wantDid: []string{
				"cmd/generate/resourcegenerator/main.go: added WithConcealedDomains(); the tenant segment /tenants derives from the Tenant record",
				"schema/migrations/000002_Tenants.up.sql and .down.sql: the Tenants table (a generated id as its primary key, a unique Name, CreatedAt, when the tenant was made, DirectoryOnly and Disabled) and the TenantDirectories table (a tenant's directory with its DefaultSeat and AsksSecondFactor, held to one for a tenant and to one tenant by its two unique indexes)",
				"pkg/resources/tenants.go: the Tenant resource struct, global, keyed by a generated id, listed in name order (@order(Name asc)), with CreatedAt for when each tenant was made (@tenantSince), its declaration's flag (DirectoryOnly), the column that says a tenant is disabled (Disabled) and change tracking",
				"pkg/resources/tenant_directories.go: the TenantDirectory resource struct, a tenant's directory, set from a sign-in and never typed, tenant-scoped under /tenants/{tenantID}/tenant-directories",
				"ran go generate ./..., which emitted the Tenant and TenantDirectory resources, the tenant segment pair under /tenants/{tenantID}, the roster constructor NewTenantRoster and the declaration reader NewTenantDeclarationReader",
			},
			wantSkipped: []string{
				"schema/devseed already exists, so no development tenants were seeded; add two to it",
				"no file declares a DataConfiguration struct, so the tenant roster was not added to the data level; build it where the database is opened with app.NewTenantRoster(client, resource.WithTenantSignals(<the live service>)), start it (Start) and fail the start on its error, and expose it as TenantRoster()",
				noAuth,
				"no file declares a Configurer interface, so the tenant roster was not exposed on the app; the generated code needs TenantRoster() *resource.TenantRoster on the handlers, answering the roster the data level built",
				"web/angular.json has no project rooted over console/src/app/core/service, so the browser was left as it was: the tenant menus and the tenant segment in the routes",
			},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				if _, err := os.Stat(a.Abs("pkg/config/tenancy.go")); !errors.Is(err, os.ErrNotExist) {
					t.Error("pkg/config/tenancy.go was written without a DataConfiguration")
				}
			},
		},
	}
	// The base as impulse new renders it: the data level holds the engine through the
	// auth package (*staff.Auth), not an *access.Client field.
	authShape := tenancyFiles()
	authShape["pkg/config/data.go"] = authConfig
	authShape["pkg/auth/staff/staff.go"] = staffPackage(t, "staff.go")
	// The auth package is left as it is (its Settings carry the readers, and its generated
	// opening sets the rule), and the data level's settings literal passes the reader in.
	withAuthDid := slices.Clone(tests[0].wantDid)
	withAuthDid[6] = "app/tenancy.go: TenancyConfigurer (embedded in Configurer, asking TenantRoster() and TenantDeclarations()), App.TenantRoster() and App.TenantAdministratorRoles() (the staff auth's AdministratorRoles held in every tenant: the domain roles the Tenant record's generated create-your-own route gives the person who creates a tenant of their own, through the auth's identity client, which the generated contract asks the handlers for); app/app.go gained the fields and their assignments"
	withAuthDid = slices.Insert(withAuthDid, 6,
		"pkg/auth/staff: the staff auth's package is left as it is: its generated opening (staffidentity.Open) sets the sign-in rule (signin.TenantPolicy over the declaration reader its Settings carry) with the password-disabled check beside it and the directory admission over the directory reader, from the generate program's declarations, once go generate has run",
		"pkg/config/data.go: the staff.Settings literal in NewDataConfiguration (an application composed before the staffSettings method) passes the declaration reader (app.NewTenantDeclarationReader()) and the directory reader (app.NewTenantDirectoryReader()) to the staff auth",
	)
	tests = append(tests, struct {
		name        string
		files       map[string]string
		wantDid     []string
		wantSkipped []string
		check       func(t *testing.T, a *app.App)
	}{
		name:    "the base with an auth package",
		files:   authShape,
		wantDid: withAuthDid,
		// The fixture's auth package has no foothold, so the role a tenant's
		// administrator holds is left to the author, with the step.
		wantSkipped: []string{noSignals, noPermissions, noMenus, "pkg/auth/staff/foothold.go: not there, so the role a tenant's administrator holds was not written: " + Tenancy{Table: "Tenants"}.roleHandStep("staff")},
		check: func(t *testing.T, a *app.App) {
			t.Helper()
			config := read(t, a, "pkg/config/tenancy.go")
			if want := "c.tenants = app.NewTenantRoster(resource.NewSpannerClient(c.spannerClient))"; !strings.Contains(config, want) {
				t.Errorf("tenancy.go lacks %q:\n%s", want, config)
			}
			data := read(t, a, "pkg/config/data.go")
			for _, want := range []string{"\ttenants       *resource.TenantRoster\n", "conf.startTenants(ctx)", "&staff.Settings{CookieKey: cookieKey, TenantDeclarations: app.NewTenantDeclarationReader(), TenantDirectories: app.NewTenantDirectoryReader()}", "\t\"example.com/acme/beacon/app\"\n"} {
				if !strings.Contains(data, want) {
					t.Errorf("data.go lacks %q:\n%s", want, data)
				}
			}
			tenancy := read(t, a, "app/tenancy.go")
			for _, want := range []string{
				"\t\"github.com/impulseframework/impulse/accesstypes\"\n\t\"github.com/impulseframework/impulse/resource\"\n\t\"example.com/acme/beacon/pkg/auth/staff\"\n",
				"func (a *App) TenantAdministratorRoles() []accesstypes.Role {\n\t_, everyDomain := staff.AdministratorRoles()\n\n\treturn everyDomain\n}\n",
			} {
				if !strings.Contains(tenancy, want) {
					t.Errorf("app/tenancy.go lacks %q:\n%s", want, tenancy)
				}
			}
			// The auth's package is the base's: its Settings carry the readers already, and
			// its generated opening sets the rule and the directory admission.
			if staff := read(t, a, "pkg/auth/staff/staff.go"); staff != staffPackage(t, "staff.go") {
				t.Errorf("staff.go changed; impulse add tenancy leaves an auth opened through its generated opening as it is:\n%s", staff)
			}
		},
	})
	// A data level whose constructor returns a configuration built elsewhere: the roster
	// field is added, the load is an obligation, and the file keeps its contents.
	builtElsewhere := tenancyFiles()
	builtElsewhere["pkg/config/data.go"] = strings.Replace(beaconConfig,
		"\treturn &DataConfiguration{\n\t\tspannerClient: spannerClient,\n\t\taccess:        accessClient,\n\t}, nil\n",
		"\treturn assemble(spannerClient, accessClient), nil\n", 1)
	wantBuiltElsewhere := withRosterField(builtElsewhere["pkg/config/data.go"])
	wantBuiltElsewhereDid := slices.Clone(tests[0].wantDid)
	wantBuiltElsewhereDid[5] = strings.Replace(wantBuiltElsewhereDid[5], "gained the field and the start", "gained the field", 1)
	tests = append(tests, struct {
		name        string
		files       map[string]string
		wantDid     []string
		wantSkipped []string
		check       func(t *testing.T, a *app.App)
	}{
		name:    "a constructor without the returned literal keeps the file and gains the field",
		files:   builtElsewhere,
		wantDid: wantBuiltElsewhereDid,
		wantSkipped: []string{
			"pkg/config/data.go: NewDataConfiguration does not end in \"return &DataConfiguration{...}, nil\", so the roster's start was not inserted; call conf.startTenants(ctx) once the configuration is built, and fail the start on its error",
			noSignals,
			noAuth,
			noSeatAuth,
			noPermissions,
			noMenus,
		},
		check: func(t *testing.T, a *app.App) {
			t.Helper()
			if diff := cmp.Diff(wantBuiltElsewhere, read(t, a, "pkg/config/data.go")); diff != "" {
				t.Errorf("data.go mismatch (-want +got):\n%s", diff)
			}
		},
	})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := beacon(t, tt.files)
			if tt.name == "an application without the skeleton's seams" {
				// A workspace whose project does not own the client target.
				if err := os.WriteFile(a.Abs("web/angular.json"), []byte(`{"version": 1, "projects": {"other": {"root": "other", "sourceRoot": "other/src"}}}`), 0o600); err != nil {
					t.Fatal(err)
				}
				var err error
				if a, err = app.Discover(a.Root); err != nil {
					t.Fatal(err)
				}
			}
			exec := &fakeExec{}
			ch, err := Tenancy{Table: "Tenants"}.Apply(t.Context(), a, exec)
			if err != nil {
				t.Fatalf("Apply() error = %v", err)
			}
			if diff := cmp.Diff(tt.wantDid, ch.Did); diff != "" {
				t.Errorf("Did mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantSkipped, ch.Skipped); diff != "" {
				t.Errorf("Skipped mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(wantProgram, read(t, a, program)); diff != "" {
				t.Errorf("program mismatch (-want +got):\n%s", diff)
			}
			if tt.check != nil {
				tt.check(t, a)
			}
		})
	}
}

// TestClientExpression names the client the roster reads through, by what the data level
// holds: the database driver's resource client, a resource client of the level's own, a
// Spanner client wrapped as one, or nothing.
func TestClientExpression(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "the database driver",
			src:  "package config\n\nimport \"github.com/impulseframework/impulse/resource/database/spanner\"\n\ntype DataConfiguration struct {\n\tdatabase *spanner.Driver\n}\n",
			want: "c.database.ResourceClient",
		},
		{
			name: "the database driver under the alias the skeleton binds it by",
			src:  "package config\n\nimport database \"github.com/impulseframework/impulse/resource/database/spanner\"\n\ntype DataConfiguration struct {\n\tdatabase *database.Driver\n}\n",
			want: "c.database.ResourceClient",
		},
		{
			name: "a resource client of the level's own",
			src:  "package config\n\nimport \"github.com/impulseframework/impulse/resource\"\n\ntype DataConfiguration struct {\n\tresourceClient *resource.SpannerClient\n}\n",
			want: "c.resourceClient",
		},
		{
			name: "a Spanner client wrapped as a resource client",
			src:  "package config\n\nimport cloudspanner \"cloud.google.com/go/spanner\"\n\ntype DataConfiguration struct {\n\tspannerClient *cloudspanner.Client\n}\n",
			want: "resource.NewSpannerClient(c.spannerClient)",
		},
		{
			name: "neither",
			src:  "package config\n\ntype DataConfiguration struct {\n\tname string\n}\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := clientExpression("pkg/config/data.go", []byte(tt.src))
			if err != nil {
				t.Fatalf("clientExpression() error = %v", err)
			}
			if got != tt.want {
				t.Errorf("clientExpression() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestTenancyApply_theRecordThereAlready pins what the command says where the tenant
// record's file is there already: it writes no record and leaves the file as it is, and
// says what the record must hold for the table the migration writes, the time the
// database writes when a tenant is made among it.
func TestTenancyApply_theRecordThereAlready(t *testing.T) {
	t.Parallel()

	a := newBase(t, "staff")
	const rel, mine = "pkg/resources/tenants.go", "package resources\n"
	if err := os.WriteFile(a.Abs(rel), []byte(mine), 0o600); err != nil {
		t.Fatalf("os.WriteFile() error = %v", err)
	}
	ch := &Change{}
	if err := (Tenancy{Table: "Tenants"}).writeRecord(a, "pkg/resources", ch); err != nil {
		t.Fatalf("Tenancy.writeRecord() error = %v", err)
	}
	want := rel + " already exists, so the Tenant resource struct was not written; make sure it is a global @resource annotated @tenant and @order, keyed by a generated id (ID impulse.UUID), with a Name marked @tenantName and a CreatedAt marked @tenantSince (time.Time, conditions:\"output_only\", default_create_fn:\"resource.CommitTimestamp\"), which the tenant table's migration makes a column the database writes"
	if !slices.Equal(ch.Skipped, []string{want}) || len(ch.Did) != 0 {
		t.Errorf("Tenancy.writeRecord() did %q and skipped %q, want nothing done and the skip %q", ch.Did, ch.Skipped, want)
	}
	if got := read(t, a, rel); got != mine {
		t.Errorf("%s was changed:\n%s", rel, got)
	}
}

// TestTenancyMeaningSaysToFormat holds the brief to the one step the command cannot take:
// it writes browser files under the record's and the auth's names without wrapping them
// again, so the brief says to format them once the web root's packages are installed.
func TestTenancyMeaningSaysToFormat(t *testing.T) {
	t.Parallel()

	meaning := Tenancy{Table: "ServiceAreas"}.Meaning()
	for _, want := range []string{"after the install, run `impulse check --only prettier --fix` once", "which wraps again any line those names made longer or shorter and changes nothing where they left every line as it was", "a file that needs it fails the `prettier` check until then"} {
		if !strings.Contains(meaning, want) {
			t.Errorf("Meaning() lacks %q:\n%s", want, meaning)
		}
	}
}

// TestTenancyMeaningIn_installedRootsAreFormatted holds the brief written for an
// application to what the command's check did: where every web root's packages are
// installed, the check it ends in formatted the files it wrote, so the brief says so and
// gives no step to format them; where a root is not installed, it says to format them
// once after the install, as the general account does.
func TestTenancyMeaningIn_installedRootsAreFormatted(t *testing.T) {
	t.Parallel()

	const formatted = "The files this command wrote carry the record's and the auth's own names; the web root's packages are installed, so the check this command ends in wrapped them again with the prettier the web root pins, and its `prettier` line names any file it could not format."
	toFormat := []string{"after the install, run `impulse check --only prettier --fix` once", "which wraps again any line those names made longer or shorter and changes nothing where they left every line as it was", "a file that needs it fails the `prettier` check until then"}

	a := newBase(t, "staff")
	notInstalled := Tenancy{Table: "Customers"}.MeaningIn(a)
	for _, want := range toFormat {
		if !strings.Contains(notInstalled, want) {
			t.Errorf("MeaningIn() of an application whose web root is not installed lacks %q:\n%s", want, notInstalled)
		}
	}
	if strings.Contains(notInstalled, formatted) {
		t.Errorf("MeaningIn() of an application whose web root is not installed says the check formatted the files:\n%s", notInstalled)
	}

	bin := a.Abs("web/node_modules/.bin")
	if err := os.MkdirAll(bin, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.Abs("web/node_modules/.bin/prettier"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	installed := Tenancy{Table: "Customers"}.MeaningIn(a)
	if !strings.Contains(installed, formatted) {
		t.Errorf("MeaningIn() of an application whose web root is installed lacks %q:\n%s", formatted, installed)
	}
	if strings.Contains(installed, "after the install, run") {
		t.Errorf("MeaningIn() of an application whose web root is installed still says to format after the install:\n%s", installed)
	}
}

// TestTenancyMeaning_tenantPagesAreTheLibrarys holds the brief's browser item to the
// tenant pages being the browser package's: the routes carry its tenants page, the menu
// file places its list of tenants and its invitation, which it names with the article
// the record's word takes, and the dashboard opens its dialog. Nothing is said of a file
// copied for them.
func TestTenancyMeaning_tenantPagesAreTheLibrarys(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		table, invite string
	}{
		{table: "Tenants", invite: "Invite a tenant…, `inviteTenantAction`"},
		{table: "Offices", invite: "Invite an office…, `inviteTenantAction`"},
		{table: "Units", invite: "Invite a unit…, `inviteTenantAction`"},
	} {
		meaning := Tenancy{Table: tt.table}.Meaning()
		for _, want := range []string{
			"among them (`tenantsRoute(apiDescriptor, resourceMeta, { auth })`, the library's page)",
			"`tenantsPage(apiDescriptor, resourceMeta, { auth })`, the library's page, which lists each ",
			tt.invite + ", which opens the invitation from the menu; the list draws no Create button,",
			"the library's dialog (`openCreateTenantDialog(dialog, apiDescriptor)`)",
		} {
			if !strings.Contains(meaning, want) {
				t.Errorf("%s: Meaning() lacks %q:\n%s", tt.table, want, meaning)
			}
		}
		for _, old := range []string{"tenantsConfig", "openNewTenantDialog", "copied dialog"} {
			if strings.Contains(meaning, old) {
				t.Errorf("%s: Meaning() still says %q", tt.table, old)
			}
		}
	}
}

// TestTenancyApply_theReadme holds the README's opening to the change: the base's says
// the application has no tenancy, which add tenancy makes untrue, so the opening says what
// the application is now, its tenancy in the record's own names, and the change says the
// rest of the README is the application's to bring up. The fixture is the base skeleton's
// own README, so the paragraph the transition reads is the one a rendered application
// carries, and the one impulse new wrote before the opening said only what the commands
// keep true is brought up the same way. A README in the application's own words is left
// alone.
func TestTenancyApply_theReadme(t *testing.T) {
	t.Parallel()

	tree, err := skeleton.FS(skeleton.Base)
	if err != nil {
		t.Fatalf("skeleton.FS() error = %v", err)
	}
	base, err := fs.ReadFile(tree, "README.md")
	if err != nil {
		t.Fatalf("reading the base's README: %v", err)
	}
	const (
		did     = "README.md: the opening says what the application is now: one site, one browser application, tenancy (the ServiceArea record over the ServiceAreas table)"
		left    = "README.md describes the application as it was rendered beyond its opening: say what its service areas hold and who its people are as the tenant-scoped resources arrive (the reference's README is the pattern)"
		own     = "# beacon\n\nThe lighthouse keepers' rota.\n"
		opening = "An application on the Impulse Framework.\nOne site, one browser application, tenancy as data: the `ServiceArea` record (`@tenant`)\nover the `ServiceAreas` table is the domain universe, a tenant's key is an id the server\ngenerates, and tenant-scoped routes live under `/api/service-areas/{serviceAreaID}/`."
	)
	// The base's opening as an author rewrote it: still saying the application has no
	// tenancy, in words the tool does not write.
	reworded := strings.Replace(string(base), "One site, one browser application", "A single site and one browser application", 1)
	if reworded == string(base) {
		t.Fatal("the base's README no longer opens with the words this test rewrites")
	}
	// What is handed where the opening is not the tool's: the file, the sentence and the
	// tool's paragraph for the application.
	handed := []Handed{{
		File: "README.md",
		What: "its opening is not the paragraph impulse writes, so it was left as it is: where it no longer says what the application is, say it. The tool's paragraph for the application as it is now:",
		Text: opening,
	}}
	tests := []struct {
		name       string
		readme     string
		want       string
		wantSaid   bool
		wantHanded []Handed
	}{
		{name: "the base's opening", readme: string(base), wantSaid: true, want: "\n\n" + opening + "\n\n## Layout\n"},
		{name: "the base's opening before this form", readme: strings.Replace(string(base), startingOpening, legacyStartingOpening, 1), wantSaid: true, want: "\n\n" + opening + "\n\n## Layout\n"},
		{name: "a README in the application's own words", readme: own, want: own, wantHanded: handed},
		{name: "the base's opening as the author rewrote it", readme: reworded, want: reworded, wantHanded: handed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			files := tenancyFiles()
			files["README.md"] = tt.readme
			a := beacon(t, files)
			ch, err := Tenancy{Table: "ServiceAreas"}.Apply(t.Context(), a, &fakeExec{})
			if err != nil {
				t.Fatalf("Apply() error = %v", err)
			}
			got := read(t, a, "README.md")
			if !strings.Contains(got, tt.want) {
				t.Errorf("README.md lacks %q:\n%s", tt.want, got[:min(len(got), 700)])
			}
			if strings.Contains(got, "no tenancy") != (!tt.wantSaid && strings.Contains(tt.readme, "no tenancy")) {
				t.Errorf("README.md says the application has no tenancy = %t after the change:\n%s", strings.Contains(got, "no tenancy"), got[:min(len(got), 700)])
			}
			if got := slices.Contains(ch.Did, did); got != tt.wantSaid {
				t.Errorf("Did names the README's opening = %t, want %t; got:\n%s", got, tt.wantSaid, strings.Join(ch.Did, "\n"))
			}
			if got := slices.Contains(ch.Skipped, left); got != tt.wantSaid {
				t.Errorf("Skipped says the rest of the README is the application's = %t, want %t; got:\n%s", got, tt.wantSaid, strings.Join(ch.Skipped, "\n"))
			}
			readmeHanded := slices.DeleteFunc(slices.Clone(ch.Handed), func(h Handed) bool { return h.File != "README.md" })
			if diff := cmp.Diff(tt.wantHanded, readmeHanded, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("the README's handed edits mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// passwordDisabledCheck is what add tenancy and the auth package's template write directly
// after the tenant policy, on the session authSession over the settings' declaration
// reader: a blank line, the comment and the check that says whose password the tenants'
// sign-in settings disable.
const passwordDisabledCheck = "\n" +
	"\t// The same rule, asked outside a sign-in, says whose password is disabled: a person\n" +
	"\t// the rule would refuse a sign-in with a password as directory only. Their account\n" +
	"\t// page draws no Password line and they are refused a first password\n" +
	"\t// (SetPasswordDisabledCheck). The declarations are read with the sign-in's reader,\n" +
	"\t// each in a transaction of its own (resource.OutsideSignIn).\n" +
	"\tauthSession.SetPasswordDisabledCheck(signin.PasswordsDisabledByTenants(accessClient.UserManager(), resource.OutsideSignIn(db, settings.TenantDeclarations)))\n"

// TestTenancyApply_anAuthThatOpensItself pins what add tenancy does with an auth whose New
// opens it itself, as an application made before the generated opening does: nothing of
// its package is changed, and the change says what to write by hand, the readers, the
// rule and the check beside it. An auth opened through its generated opening is pinned by
// TestTenancyApply: its package is left as it is too, and the opening sets the rule.
func TestTenancyApply_anAuthThatOpensItself(t *testing.T) {
	t.Parallel()

	rendered, err := authpkg.Files(&authpkg.Spec{Module: "example.com/acme/beacon", AuthDir: "pkg/auth", Name: "staff", Methods: []authpkg.Method{{Kind: app.MethodPassword}}})
	if err != nil {
		t.Fatalf("authpkg.Files() error = %v", err)
	}
	staff := string(rendered["staff.go"])
	if !strings.Contains(staff, "session.NewAuth[") || strings.Contains(staff, "identity.Open(") {
		t.Fatal("an auth package rendered without generated management no longer opens itself: the fixture of this test")
	}
	files := tenancyFiles()
	files["pkg/config/data.go"] = authConfig
	files["pkg/auth/staff/staff.go"] = staff
	a := beacon(t, files)
	ch, err := Tenancy{Table: "Tenants"}.Apply(t.Context(), a, &fakeExec{})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if got := read(t, a, "pkg/auth/staff/staff.go"); got != staff {
		t.Errorf("staff.go changed; impulse add tenancy leaves an auth that opens itself as it is:\n%s", got)
	}
	want := "pkg/auth/staff/staff.go: New opens the staff auth itself (it calls no generated opening, <name>identity.Open), so its package was left as it is; give its Settings a TenantDeclarations signin.DeclarationReader field (app.NewTenantDeclarationReader), refused when nil, a TenantDirectories signin.DirectoryReader field (app.NewTenantDirectoryReader), refused when nil, with authSession.SetDirectoryAdmission(settings.TenantDirectories, identityClient.DirectorySeated()), and set the sign-in rule on its session before the first request: authSession.SetSignInPolicy(signin.TenantPolicy(resource.SignInRoles(accessClient.UserManager()), settings.TenantDeclarations)) and authSession.SetPasswordDisabledCheck(signin.PasswordsDisabledByTenants(accessClient.UserManager(), resource.OutsideSignIn(db, settings.TenantDeclarations)))"
	if !slices.Contains(ch.Skipped, want) {
		t.Errorf("Skipped lacks %q; got:\n%s", want, strings.Join(ch.Skipped, "\n"))
	}
}

// TestTenancyApply_theCommentFollowsTheDeclarations holds the UserPermissions comment to
// what the function was handed: it is retold as the reference's once the roster and the
// declarations are passed, and it is left as it was where the declarations could not be
// handed over, since a comment saying a tenant is offered by its declaration would not
// be true of that function. A comment in the author's own words is left, and its
// retelling is handed to the agent with the skeleton's words for it.
func TestTenancyApply_theCommentFollowsTheDeclarations(t *testing.T) {
	t.Parallel()

	tree, err := skeleton.FS(skeleton.Base)
	if err != nil {
		t.Fatal(err)
	}
	data, err := fs.ReadFile(tree, "app/app.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(data)
	start, end := strings.Index(src, "// UserPermissions returns"), strings.Index(src, "func (a *App) UserPermissions(")
	if start < 0 || end < start {
		t.Fatal("the base skeleton's app/app.go carries no UserPermissions comment")
	}
	const plain, untenanted, retold = "// UserPermissions returns the permission checker for a request.\n", "The application has no tenants", "A tenant is offered only when the"
	both := strings.Replace(permissionsApp, plain, src[start:end], 1)
	if both == permissionsApp || !strings.Contains(both, untenanted) {
		t.Fatal("the fixture App no longer carries the comment this test replaces with the base's")
	}
	rosterAlone := strings.Replace(both, "a.access.ForRole, nil, nil, a.collection)", "a.access.ForRole, nil, a.collection)", 1)
	if rosterAlone == both {
		t.Fatal("the fixture App no longer passes the two nils this test reduces to one")
	}
	// The base's comment as an author rewrote it: still saying the application has no
	// tenants, in words the pattern does not find.
	reworded := strings.Replace(both, "The application has no tenants, so\n// it passes", "This application has no tenants, so\n// it passes", 1)
	if reworded == both {
		t.Fatal("the base's comment no longer reads as this test rewrites it")
	}
	const handedWhat = "the comment over `UserPermissions` is not the skeleton's, so it was left as it is: where it still says the application has no tenants, say what holds now. The skeleton's words for it:"
	tests := []struct {
		name          string
		app           string
		noDirectories bool
		wantRetold    bool
		// wantHanded is the text handed with the comment, empty where none is.
		wantHanded string
	}{
		{name: "the roster and the declarations are handed over", app: both, wantRetold: true},
		{name: "the declarations could not be handed over", app: rosterAlone},
		{name: "a comment the author rewrote is handed", app: reworded, wantHanded: tenantedPermissions},
		{name: "a comment the author rewrote is handed in the words of tenants with no directories", app: reworded, noDirectories: true, wantHanded: tenantedOpenPermissions},
		{name: "a comment in the author's own words is handed", app: permissionsApp, wantHanded: tenantedPermissions},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			files := tenancyFiles()
			files["app/app.go"] = tt.app
			a := beacon(t, files)
			ch, err := Tenancy{Table: "Tenants", NoDirectories: tt.noDirectories}.Apply(t.Context(), a, &fakeExec{})
			if err != nil {
				t.Fatalf("Apply() error = %v", err)
			}
			got := read(t, a, "app/app.go")
			if strings.Contains(got, retold) != tt.wantRetold || strings.Contains(got, untenanted) != (!tt.wantRetold && strings.Contains(tt.app, untenanted)) {
				t.Errorf("the comment is retold = %t and says the application has no tenants = %t, want retold = %t:\n%s", strings.Contains(got, retold), strings.Contains(got, untenanted), tt.wantRetold, got)
			}
			if tt.wantHanded != "" {
				start, end := strings.Index(tt.app, "// UserPermissions returns"), strings.Index(tt.app, "func (a *App) UserPermissions(")
				if !strings.Contains(got, tt.app[start:end]) {
					t.Errorf("the author's comment was changed:\n%s", got)
				}
			}
			left := slices.ContainsFunc(ch.Skipped, func(line string) bool { return strings.Contains(line, "so the declarations were not handed to it") })
			if left != (tt.app == rosterAlone) {
				t.Errorf("the change says the declarations were not handed over = %t, want %t; got:\n%s", left, tt.app == rosterAlone, strings.Join(ch.Skipped, "\n"))
			}
			var want []Handed
			if tt.wantHanded != "" {
				want = []Handed{{File: "app/app.go", What: handedWhat, Text: tt.wantHanded}}
			}
			appHanded := slices.DeleteFunc(slices.Clone(ch.Handed), func(h Handed) bool { return h.File != "app/app.go" })
			if diff := cmp.Diff(want, appHanded, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("the App's handed edits mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestTenancyApply_whoIsAdmittedWithoutATenant pins which auth's sign-in rule admits a
// person who holds no tenant once add tenancy has written the record: the auth the
// default outlet binds, since the record is served there and a person who signs up to
// it creates a tenant of their own through the generated route. The rule is its
// generated opening's, so the auth's package is left as it is and the change says so. An auth no outlet binds
// keeps the refusal (TestTenancyApply pins it, on a program that declares no Auth).
func TestTenancyApply_whoIsAdmittedWithoutATenant(t *testing.T) {
	t.Parallel()

	files := tenancyFiles()
	files["pkg/config/data.go"] = authConfig
	files["pkg/auth/staff/staff.go"] = staffPackage(t, "staff.go")
	bound := strings.Replace(beaconProgram,
		"\t\tgeneration.GenerateRoutes(\"pkg/router\", \"api\"),\n",
		"\t\tgeneration.GenerateRoutes(\"pkg/router\", \"api\", generation.Auth(\"example.com/acme/beacon/pkg/auth/staff\", generation.PasswordMethod())),\n", 1)
	if bound == beaconProgram {
		t.Fatal("the fixture program no longer declares its routes as this test rewrites them")
	}
	files["cmd/generate/resourcegenerator/main.go"] = bound

	a := beacon(t, files)
	ch, err := (Tenancy{Table: "Tenants"}).Apply(t.Context(), a, &fakeExec{})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	// The auth's package is left as it is: its generated opening admits a person who
	// holds no tenant, from the generate program's declarations.
	if staff := read(t, a, "pkg/auth/staff/staff.go"); staff != staffPackage(t, "staff.go") {
		t.Errorf("staff.go changed; impulse add tenancy leaves an auth opened through its generated opening as it is:\n%s", staff)
	}
	said := false
	for _, did := range ch.Did {
		if strings.HasPrefix(did, "pkg/auth/staff: ") && strings.Contains(did, "admits a person who holds no tenant yet (signin.AdmitWithoutTenant)") {
			said = true
		}
	}
	if !said {
		t.Errorf("Did says nothing of the opening admitting a person who holds no tenant: %q", ch.Did)
	}
}

// makerConfig is a data level in the skeleton's shape: the database driver, the live
// service, and the staff auth built from the settings function on the environment struct.
const makerConfig = `package config

import (
	"context"

	"github.com/go-playground/errors/v5"
	database "github.com/impulseframework/impulse/resource/database/spanner"
	livefirestore "github.com/impulseframework/impulse/resource/live/firestore"

	"example.com/acme/beacon/pkg/auth/staff"
)

// DataConfiguration is the second level.
type DataConfiguration struct {
	database *database.Driver
	staff    *staff.Auth
	live     *livefirestore.Service
}

// NewDataConfiguration opens the clients.
func NewDataConfiguration(ctx context.Context) (*DataConfiguration, error) {
	env := &dataConfig{}
	db, liveService, cookieKey, err := open(ctx, env)
	if err != nil {
		return nil, errors.Wrap(err, "open()")
	}

	staffAuth, err := staff.New(ctx, db.SpannerClient, env.staffSettings(liveService, cookieKey))
	if err != nil {
		return nil, errors.Wrap(err, "staff.New()")
	}

	return &DataConfiguration{
		database: db,
		staff:    staffAuth,
		live:     liveService,
	}, nil
}

// staffSettings builds the staff auth's settings.
func (env *dataConfig) staffSettings(signals staff.Signals, cookieKey string) *staff.Settings {
	return &staff.Settings{
		Signals:   signals,
		CookieKey: cookieKey,
	}
}
`

// boundProgram is the fixture program with the staff auth bound to its default outlet,
// which serves the tenant record: a tenant is made through that auth.
func boundProgram(t *testing.T) string {
	t.Helper()

	bound := strings.Replace(beaconProgram,
		"\t\tgeneration.GenerateRoutes(\"pkg/router\", \"api\"),\n",
		"\t\tgeneration.GenerateRoutes(\"pkg/router\", \"api\", generation.Auth(\"example.com/acme/beacon/pkg/auth/staff\", generation.PasswordMethod())),\n", 1)
	if bound == beaconProgram {
		t.Fatal("the fixture program no longer declares its routes as this test rewrites them")
	}

	return bound
}

// TestTenancyApply_theAuthATenantIsMadeThrough pins what add tenancy gives the auth whose
// outlets serve the tenant record, where the application assigns its roles and generates
// its management: nobody creates a tenant directly, staff of that auth invite one person
// and that person's first sign-in makes the tenant, so the auth's Settings carry the
// generated maker, which the auth's generated opening refuses nil and hands to the
// identity client as the generated client's third argument: the auth's package is left as
// it is, and the data level hands the maker in. On a data level in the skeleton's shape the roster
// is built ahead of the auth, the maker is passed through the settings function, and
// startTenants only starts the roster. On a level the tool cannot follow (here one with
// no live service, which the maker is constructed over) the roster is built in
// startTenants as before and handing the maker in is recorded as the agent's, since the
// auth refuses to start without it. An auth no outlet binds makes no tenant and gains
// none of it.
func TestTenancyApply_theAuthATenantIsMadeThrough(t *testing.T) {
	t.Parallel()

	carried := "pkg/auth/staff: the staff auth's package is left as it is: its generated opening (staffidentity.Open) sets"
	made := "hands what makes a tenant from an accepted invitation to the identity client"
	obligation := "the staff auth is not handed what makes a tenant from an accepted invitation, and refuses to start without it (staff.Settings.TenantMaker is nil): a tenant is made through this auth, by the first sign-in of a person its staff invited, so build the roster before the auth where the data level is opened (app.NewTenantRoster(<the client>, resource.WithTenantSignals(<the live service>)), which startTenants then only starts) and pass app.NewTenantMaker(<the roster>, <the live service>) in the auth's Settings"

	t.Run("the skeleton's data level builds the roster ahead of the auth and passes the maker", func(t *testing.T) {
		t.Parallel()

		files := tenancyFiles()
		files["pkg/config/data.go"] = makerConfig
		files["pkg/auth/staff/staff.go"] = staffPackage(t, "staff.go")
		files["cmd/generate/resourcegenerator/main.go"] = boundProgram(t)
		a := beacon(t, files)
		ch, err := Tenancy{Table: "Tenants"}.Apply(t.Context(), a, &fakeExec{})
		if err != nil {
			t.Fatalf("Apply() error = %v", err)
		}
		if staff := read(t, a, "pkg/auth/staff/staff.go"); staff != staffPackage(t, "staff.go") {
			t.Errorf("staff.go changed; impulse add tenancy leaves an auth opened through its generated opening as it is:\n%s", staff)
		}
		data := read(t, a, "pkg/config/data.go")
		for _, want := range []string{
			"\t// The tenant roster is built ahead of the staff auth: a tenant is made through that\n",
			"\ttenants := app.NewTenantRoster(db.ResourceClient, resource.WithTenantSignals(liveService))\n\n\tstaffAuth, err := staff.New(ctx, db.SpannerClient, env.staffSettings(liveService, cookieKey, app.NewTenantMaker(tenants, liveService)))\n",
			"\t\ttenants:  tenants,\n",
			"\tif err := conf.startTenants(ctx); err != nil {\n",
			"func (env *dataConfig) staffSettings(signals staff.Signals, cookieKey string, tenants identity.TenantMaker) *staff.Settings {\n",
			"\t\tTenantMaker:        tenants,\n",
			"\t\"github.com/impulseframework/impulse/identity\"\n",
			"\t\"example.com/acme/beacon/app\"\n",
		} {
			if !strings.Contains(data, want) {
				t.Errorf("data.go lacks %q:\n%s", want, data)
			}
		}
		// startTenants starts the roster the level built and constructs none, so its file
		// imports no handlers package.
		tenancy := read(t, a, "pkg/config/tenancy.go")
		for _, want := range []string{
			"// startTenants starts the tenant roster, built over the Tenant record with the generated\n// constructor where the level is opened, ahead of the auth a tenant is made through",
			// The function builds nothing here, and opens with the start: no blank line
			// stands after its brace, which the application's own lint refuses.
			"func (c *DataConfiguration) startTenants(ctx context.Context) error {\n\tif err := c.tenants.Start(ctx); err != nil {\n",
			"\tc.staff.Session().SetTenantNames(c.tenants)\n",
		} {
			if !strings.Contains(tenancy, want) {
				t.Errorf("tenancy.go lacks %q:\n%s", want, tenancy)
			}
		}
		for _, notWant := range []string{"NewTenantRoster(", "example.com/acme/beacon/app"} {
			if strings.Contains(tenancy, notWant) {
				t.Errorf("tenancy.go holds %q, want the roster built in NewDataConfiguration alone:\n%s", notWant, tenancy)
			}
		}
		for _, want := range []string{
			"pkg/config/tenancy.go: the tenant roster (NewDataConfiguration builds it with app.NewTenantRoster ahead of the staff auth, through which a tenant is made, and startTenants starts it), TenantRoster() and TenantDeclarations() on DataConfiguration; pkg/config/data.go gained the field and the start and the roster's construction",
			"pkg/config/data.go: dataConfig.staffSettings passes the declaration reader (app.NewTenantDeclarationReader()), the directory reader (app.NewTenantDirectoryReader()) and what makes a tenant from an accepted invitation (app.NewTenantMaker(tenants, liveService), over the roster built ahead of the auth) to the staff auth",
		} {
			if !slices.Contains(ch.Did, want) {
				t.Errorf("Did lacks %q; got:\n%s", want, strings.Join(ch.Did, "\n"))
			}
		}
		if !slices.ContainsFunc(ch.Did, func(did string) bool { return strings.HasPrefix(did, carried) && strings.Contains(did, made) }) {
			t.Errorf("Did lacks a line starting %q; got:\n%s", carried, strings.Join(ch.Did, "\n"))
		}
		if slices.Contains(ch.Skipped, obligation) {
			t.Errorf("Skipped records the maker as the agent's on a level the command wired:\n%s", strings.Join(ch.Skipped, "\n"))
		}
	})

	t.Run("a data level with no live service leaves handing the maker in to the agent", func(t *testing.T) {
		t.Parallel()

		files := tenancyFiles()
		files["pkg/config/data.go"] = authConfig
		files["pkg/auth/staff/staff.go"] = staffPackage(t, "staff.go")
		files["cmd/generate/resourcegenerator/main.go"] = boundProgram(t)
		a := beacon(t, files)
		ch, err := Tenancy{Table: "Tenants"}.Apply(t.Context(), a, &fakeExec{})
		if err != nil {
			t.Fatalf("Apply() error = %v", err)
		}
		if staff := read(t, a, "pkg/auth/staff/staff.go"); staff != staffPackage(t, "staff.go") {
			t.Errorf("staff.go changed; impulse add tenancy leaves an auth opened through its generated opening as it is:\n%s", staff)
		}
		if !slices.Contains(ch.Skipped, obligation) {
			t.Errorf("Skipped lacks %q; got:\n%s", obligation, strings.Join(ch.Skipped, "\n"))
		}
		if data := read(t, a, "pkg/config/data.go"); strings.Contains(data, "TenantMaker") || strings.Contains(data, "tenants := ") {
			t.Errorf("data.go was handed a maker over a roster the level does not build ahead of the auth:\n%s", data)
		}
		if tenancy := read(t, a, "pkg/config/tenancy.go"); !strings.Contains(tenancy, "c.tenants = app.NewTenantRoster(resource.NewSpannerClient(c.spannerClient))") {
			t.Errorf("tenancy.go does not build the roster in startTenants:\n%s", tenancy)
		}
	})

	t.Run("an auth no outlet binds makes no tenant", func(t *testing.T) {
		t.Parallel()

		files := tenancyFiles()
		files["pkg/config/data.go"] = makerConfig
		files["pkg/auth/staff/staff.go"] = staffPackage(t, "staff.go")
		a := beacon(t, files)
		ch, err := Tenancy{Table: "Tenants"}.Apply(t.Context(), a, &fakeExec{})
		if err != nil {
			t.Fatalf("Apply() error = %v", err)
		}
		// The auth's Settings carry the maker in every application, empty where none is
		// made through it: the data level passes it none.
		for rel, notWant := range map[string]string{"pkg/config/data.go": "TenantMaker"} {
			if got := read(t, a, rel); strings.Contains(got, notWant) {
				t.Errorf("%s holds %q for an auth a tenant is not made through:\n%s", rel, notWant, got)
			}
		}
		if tenancy := read(t, a, "pkg/config/tenancy.go"); !strings.Contains(tenancy, "c.tenants = app.NewTenantRoster(c.database.ResourceClient, resource.WithTenantSignals(c.live))") {
			t.Errorf("tenancy.go does not build the roster in startTenants:\n%s", tenancy)
		}
		if slices.Contains(ch.Skipped, obligation) {
			t.Errorf("Skipped records a maker for an auth a tenant is not made through:\n%s", strings.Join(ch.Skipped, "\n"))
		}
	})
}

// TestTenancyApply_theMakerIsPassedOnTheTree pins where add tenancy passes the maker
// through the auth's settings method on a data level in the skeleton's shape that is
// written otherwise: the method and the auth's construction are found on the file's
// syntax tree, so a method with no parameter, a construction with one more argument
// after the settings call, and a signature and a construction wrapped over lines are each
// edited; a level whose construction does not call the settings method is left, and the
// maker is the agent's.
func TestTenancyApply_theMakerIsPassedOnTheTree(t *testing.T) {
	t.Parallel()

	obligation := "the staff auth is not handed what makes a tenant from an accepted invitation, and refuses to start without it"
	// written is makerConfig with each pair's first text replaced by its second.
	written := func(t *testing.T, pairs ...string) string {
		t.Helper()

		config := makerConfig
		for i := 0; i < len(pairs); i += 2 {
			edited := strings.Replace(config, pairs[i], pairs[i+1], 1)
			if edited == config {
				t.Fatalf("makerConfig no longer holds %q", pairs[i])
			}
			config = edited
		}

		return config
	}
	tests := []struct {
		name    string
		config  func(t *testing.T) string
		want    []string
		notWant []string
		unmade  bool
	}{
		{
			name: "a settings method with no parameter gains the one parameter",
			config: func(t *testing.T) string {
				return written(t,
					"db, liveService, cookieKey, err := open(ctx, env)", "db, liveService, _, err := open(ctx, env)",
					"env.staffSettings(liveService, cookieKey))", "env.staffSettings())",
					"staffSettings(signals staff.Signals, cookieKey string) *staff.Settings {\n\treturn &staff.Settings{\n\t\tSignals:   signals,\n\t\tCookieKey: cookieKey,\n\t}", "staffSettings() *staff.Settings {\n\treturn &staff.Settings{\n\t\tCookieKey: \"key\",\n\t}",
				)
			},
			want: []string{
				"staffAuth, err := staff.New(ctx, db.SpannerClient, env.staffSettings(app.NewTenantMaker(tenants, liveService)))\n",
				"func (env *dataConfig) staffSettings(tenants identity.TenantMaker) *staff.Settings {\n",
				"\t\tTenantMaker:        tenants,\n",
			},
		},
		{
			name: "the maker goes inside the settings call, not the argument after it",
			config: func(t *testing.T) string {
				return written(t, "env.staffSettings(liveService, cookieKey))", "env.staffSettings(liveService, cookieKey), clock.New(now))")
			},
			want: []string{
				"staffAuth, err := staff.New(ctx, db.SpannerClient, env.staffSettings(liveService, cookieKey, app.NewTenantMaker(tenants, liveService)), clock.New(now))\n",
				"func (env *dataConfig) staffSettings(signals staff.Signals, cookieKey string, tenants identity.TenantMaker) *staff.Settings {\n",
			},
			notWant: []string{"clock.New(now, "},
		},
		{
			name: "a signature and a construction wrapped over lines",
			config: func(t *testing.T) string {
				return written(t,
					"staff.New(ctx, db.SpannerClient, env.staffSettings(liveService, cookieKey))", "staff.New(\n\t\tctx,\n\t\tdb.SpannerClient,\n\t\tenv.staffSettings(\n\t\t\tliveService,\n\t\t\tcookieKey,\n\t\t),\n\t)",
					"staffSettings(signals staff.Signals, cookieKey string) *staff.Settings {", "staffSettings(\n\tsignals staff.Signals,\n\tcookieKey string,\n) *staff.Settings {",
				)
			},
			want: []string{
				"\t\tenv.staffSettings(\n\t\t\tliveService,\n\t\t\tcookieKey,\n\t\t\tapp.NewTenantMaker(tenants, liveService),\n\t\t),\n\t)\n",
				"func (env *dataConfig) staffSettings(\n\tsignals staff.Signals,\n\tcookieKey string,\n\ttenants identity.TenantMaker,\n) *staff.Settings {\n",
			},
		},
		{
			name: "a construction that does not call the settings method is left",
			config: func(t *testing.T) string {
				return written(t, "\tstaffAuth, err := staff.New(ctx, db.SpannerClient, env.staffSettings(liveService, cookieKey))", "\tsettings := env.staffSettings(liveService, cookieKey)\n\tstaffAuth, err := staff.New(ctx, db.SpannerClient, settings)")
			},
			want: []string{
				"\tsettings := env.staffSettings(liveService, cookieKey)\n",
				"func (env *dataConfig) staffSettings(signals staff.Signals, cookieKey string) *staff.Settings {\n",
			},
			notWant: []string{"TenantMaker"},
			unmade:  true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			files := tenancyFiles()
			files["pkg/config/data.go"] = tt.config(t)
			files["pkg/auth/staff/staff.go"] = staffPackage(t, "staff.go")
			files["cmd/generate/resourcegenerator/main.go"] = boundProgram(t)
			a := beacon(t, files)
			ch, err := Tenancy{Table: "Tenants"}.Apply(t.Context(), a, &fakeExec{})
			if err != nil {
				t.Fatalf("Apply() error = %v", err)
			}
			data := read(t, a, "pkg/config/data.go")
			if _, err := parser.ParseFile(token.NewFileSet(), "data.go", data, 0); err != nil {
				t.Errorf("data.go does not parse after the edit: %v\n%s", err, data)
			}
			for _, want := range tt.want {
				if !strings.Contains(data, want) {
					t.Errorf("data.go lacks %q:\n%s", want, data)
				}
			}
			for _, notWant := range tt.notWant {
				if strings.Contains(data, notWant) {
					t.Errorf("data.go holds %q:\n%s", notWant, data)
				}
			}
			unmade := slices.ContainsFunc(ch.Skipped, func(s string) bool { return strings.HasPrefix(s, obligation) })
			if unmade != tt.unmade {
				t.Errorf("Skipped records the maker as the agent's = %t, want %t; got:\n%s", unmade, tt.unmade, strings.Join(ch.Skipped, "\n"))
			}
		})
	}
}

// TestTenancyApply_oneTenantPerPerson pins what add tenancy writes when a person belongs
// to one tenant: every auth whose roles the application assigns hands its identity client
// the identity package's option, as the last of the options its foothold answers
// (clientOptions, which New hands the generated opening), added on the file's syntax
// tree. Without the choice the options are left as they were, so a person can be in
// several tenants. An auth whose options are not written as the tool writes them is
// recorded as the agent's, with the rule the option holds.
func TestTenancyApply_oneTenantPerPerson(t *testing.T) {
	t.Parallel()

	const (
		option = "identity.WithOneTenantPerPerson()"
		did    = "pkg/auth/staff/foothold.go: the staff auth's identity client is built with identity.WithOneTenantPerPerson() (clientOptions, which New hands its generated opening), so a person belongs to one tenant: a role in a second tenant is refused however it would be given, and the application's own people, who hold a role for the whole application or in every tenant, are outside the rule"
	)
	fixture := func(t *testing.T, foothold string) *app.App {
		t.Helper()

		files := tenancyFiles()
		files["pkg/config/data.go"] = makerConfig
		files["pkg/auth/staff/staff.go"] = staffPackage(t, "staff.go")
		files["pkg/auth/staff/foothold.go"] = foothold
		files["cmd/generate/resourcegenerator/main.go"] = boundProgram(t)

		return beacon(t, files)
	}

	t.Run("each auth whose roles the application assigns hands its identity client the option", func(t *testing.T) {
		t.Parallel()

		a := fixture(t, staffPackage(t, "foothold.go"))
		tn := Tenancy{Table: "Tenants", OneTenantPerPerson: true}
		ch, err := tn.Apply(t.Context(), a, &fakeExec{})
		if err != nil {
			t.Fatalf("Apply() error = %v", err)
		}
		foothold := read(t, a, "pkg/auth/staff/foothold.go")
		if want := "\treturn []identity.Option{identity.WithFirstAdministratorRoles(FirstAdministratorRoles()), identity.WithAdministratorRoles(tenantAdministrators), " + option + "}\n"; !strings.Contains(foothold, want) {
			t.Errorf("foothold.go lacks %q:\n%s", want, foothold)
		}
		if staff := read(t, a, "pkg/auth/staff/staff.go"); staff != staffPackage(t, "staff.go") {
			t.Errorf("staff.go changed; the option goes in the foothold's clientOptions:\n%s", staff)
		}
		if !slices.Contains(ch.Did, did) {
			t.Errorf("Did lacks %q; got:\n%s", did, strings.Join(ch.Did, "\n"))
		}
		if want := "impulse add tenancy --tenant-table Tenants --one-tenant-per-person"; ch.Command != want {
			t.Errorf("Command = %q, want %q", ch.Command, want)
		}
		if want := "One tenant per person. This command declared it where it could"; !strings.Contains(tn.Meaning(), want) {
			t.Errorf("Meaning() lacks %q", want)
		}
	})

	t.Run("without the choice a person can be in several tenants", func(t *testing.T) {
		t.Parallel()

		a := fixture(t, staffPackage(t, "foothold.go"))
		tn := Tenancy{Table: "Tenants"}
		ch, err := tn.Apply(t.Context(), a, &fakeExec{})
		if err != nil {
			t.Fatalf("Apply() error = %v", err)
		}
		if foothold := read(t, a, "pkg/auth/staff/foothold.go"); strings.Contains(foothold, option) {
			t.Errorf("foothold.go holds %q, which nobody chose:\n%s", option, foothold)
		}
		if want := "impulse add tenancy --tenant-table Tenants"; ch.Command != want {
			t.Errorf("Command = %q, want %q", ch.Command, want)
		}
		if strings.Contains(tn.Meaning(), "One tenant per person.") {
			t.Error("Meaning() speaks of one tenant per person, which nobody chose")
		}
	})

	t.Run("an auth whose options are written another way is the agent's", func(t *testing.T) {
		t.Parallel()

		written := "\treturn []identity.Option{"
		foothold := staffPackage(t, "foothold.go")
		if !strings.Contains(foothold, written) {
			t.Fatal("the skeleton's staff auth no longer answers its client options as this test rewrites them")
		}
		a := fixture(t, strings.Replace(foothold, written, "\toptions := []identity.Option{", 1)+"")
		// The rewritten function answers the variable, which the tool does not read.
		src := read(t, a, "pkg/auth/staff/foothold.go")
		src = strings.Replace(src, "identity.WithAdministratorRoles(tenantAdministrators)}\n}", "identity.WithAdministratorRoles(tenantAdministrators)}\n\n\treturn options\n}", 1)
		if err := os.WriteFile(a.Abs("pkg/auth/staff/foothold.go"), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		ch, err := Tenancy{Table: "Tenants", OneTenantPerPerson: true}.Apply(t.Context(), a, &fakeExec{})
		if err != nil {
			t.Fatalf("Apply() error = %v", err)
		}
		if got := read(t, a, "pkg/auth/staff/foothold.go"); strings.Contains(got, option) {
			t.Errorf("foothold.go holds %q in options the tool does not read:\n%s", option, got)
		}
		want := "pkg/auth/staff: the staff auth declares no clientOptions answering its identity client's options as the tool writes it (a function whose one return is a []identity.Option literal or nil), so one tenant per person was not declared on it; add identity.WithOneTenantPerPerson() to the options New hands its generated opening as Client: a role in a second tenant is refused however it would be given, and the application's own people, who hold a role for the whole application or in every tenant, are outside the rule"
		if !slices.Contains(ch.Skipped, want) {
			t.Errorf("Skipped lacks %q; got:\n%s", want, strings.Join(ch.Skipped, "\n"))
		}
		if slices.Contains(ch.Did, did) {
			t.Errorf("Did says the option was declared:\n%s", strings.Join(ch.Did, "\n"))
		}
	})
}

// TestTenancy_testsItem holds the brief's item for the integration tests to one sentence,
// whether a tenant can have a directory or not: the application's own pass brought to its
// tenants, and no test of what the framework proves.
func TestTenancy_testsItem(t *testing.T) {
	t.Parallel()

	withDirectories := Tenancy{Table: "Tenants"}.testsItem()
	if without := (Tenancy{Table: "Tenants", NoDirectories: true}).testsItem(); without != withDirectories {
		t.Errorf("testsItem() differs with no directories:\n%s\nwant\n%s", without, withDirectories)
	}
	for _, want := range []string{"bring the application's pass (`test/integration/login_test.go`) to its tenants", "the application writes no test of it"} {
		if !strings.Contains(withDirectories, want) {
			t.Errorf("testsItem() does not say %q:\n%s", want, withDirectories)
		}
	}
	if strings.Contains(withDirectories, "invited_tenant_test.go") || strings.Contains(withDirectories, "an invitation (the generated") {
		t.Errorf("testsItem() still asks for a test of a tenant's invitation:\n%s", withDirectories)
	}
}
