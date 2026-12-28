package transition

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/impulseframework/impulse/cmd/impulse/internal/authpkg"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/names"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton"
)

// staffPackage is the base's staff auth package, read from the embedded skeleton: the
// auth the new one is written beside.
func staffPackage(t *testing.T, file string) string {
	t.Helper()

	sub, err := skeleton.FS("solo")
	if err != nil {
		t.Fatal(err)
	}
	data, err := fs.ReadFile(sub, "pkg/auth/staff/"+file)
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

// leavesNew holds the auth file a command changed to the base's New, word for word: the
// auth opens through its generated opening, which the regeneration writes from the
// generate program's declarations, so no command edits New.
func leavesNew(t *testing.T, src string) {
	t.Helper()

	if got, want := funcSource(t, src, "New"), funcSource(t, staffPackage(t, "staff.go"), "New"); got != want {
		t.Errorf("New changed; want the base's, which no command edits:\n%s\nwant:\n%s", got, want)
	}
}

// funcSource is the source of the file's top-level function of that name, read on its
// syntax tree, empty where it declares none.
func funcSource(t *testing.T, src, name string) string {
	t.Helper()

	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "auth.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parser.ParseFile() error = %v", err)
	}
	for _, decl := range f.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == name {
			return src[fset.Position(fn.Pos()).Offset:fset.Position(fn.End()).Offset]
		}
	}

	return ""
}

// authConfig is a data level constructing the staff auth.
const authConfig = `package config

import (
	"context"

	cloudspanner "cloud.google.com/go/spanner"
	"github.com/go-playground/errors/v5"

	"example.com/acme/beacon/pkg/auth/staff"
)

// DataConfiguration is the second level.
type DataConfiguration struct {
	spannerClient *cloudspanner.Client
	staff         *staff.Auth
}

// NewDataConfiguration opens the clients.
func NewDataConfiguration(ctx context.Context) (*DataConfiguration, error) {
	spannerClient, cookieKey, err := open(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "open()")
	}

	staffAuth, err := staff.New(ctx, spannerClient, &staff.Settings{CookieKey: cookieKey})
	if err != nil {
		return nil, errors.Wrap(err, "staff.New()")
	}

	return &DataConfiguration{
		spannerClient: spannerClient,
		staff:         staffAuth,
	}, nil
}
`

// authConfigEnv is a data level reading its settings from an environment struct, as the
// base does.
const authConfigEnv = `package config

import (
	"context"
	"time"

	cloudspanner "cloud.google.com/go/spanner"
	"github.com/go-playground/errors/v5"

	"example.com/acme/beacon/pkg/auth/staff"
)

// DataConfiguration is the second level.
type DataConfiguration struct {
	spannerClient *cloudspanner.Client
	staff         *staff.Auth
}

// NewDataConfiguration opens the clients.
func NewDataConfiguration(ctx context.Context) (*DataConfiguration, error) {
	env := &dataConfig{}
	spannerClient, cookieKey, err := open(ctx, env)
	if err != nil {
		return nil, errors.Wrap(err, "open()")
	}

	staffAuth, err := staff.New(ctx, spannerClient, &staff.Settings{CookieKey: cookieKey, SessionTimeout: env.SessionTimeout})
	if err != nil {
		return nil, errors.Wrap(err, "staff.New()")
	}

	return &DataConfiguration{
		spannerClient: spannerClient,
		staff:         staffAuth,
	}, nil
}

// dataConfig holds the environment every database-opening process reads.
type dataConfig struct {
	// SessionTimeout is the idle timeout of a browser session.
	SessionTimeout time.Duration ` + "`" + `env:"APP_DEFAULT_SESSION_TIMEOUT,default=10m"` + "`" + `
}
`

// authConfigSettings is a data level building the staff auth's settings in a method of
// its environment struct, as the base does.
const authConfigSettings = `package config

import (
	"context"
	"time"

	cloudspanner "cloud.google.com/go/spanner"
	"github.com/go-playground/errors/v5"

	"example.com/acme/beacon/pkg/auth/staff"
)

// DataConfiguration is the second level.
type DataConfiguration struct {
	spannerClient *cloudspanner.Client
	staff         *staff.Auth
}

// NewDataConfiguration opens the clients.
func NewDataConfiguration(ctx context.Context) (*DataConfiguration, error) {
	env := &dataConfig{}
	spannerClient, cookieKey, err := open(ctx, env)
	if err != nil {
		return nil, errors.Wrap(err, "open()")
	}

	staffAuth, err := staff.New(ctx, spannerClient, env.staffSettings(cookieKey))
	if err != nil {
		return nil, errors.Wrap(err, "staff.New()")
	}

	return &DataConfiguration{
		spannerClient: spannerClient,
		staff:         staffAuth,
	}, nil
}

// dataConfig holds the environment every database-opening process reads.
type dataConfig struct {
	// SessionTimeout is the idle timeout of a browser session.
	SessionTimeout time.Duration ` + "`" + `env:"APP_DEFAULT_SESSION_TIMEOUT,default=10m"` + "`" + `
}

// staffSettings builds the staff auth's settings: the cookie key and the session
// timeout. A directory registration's settings join the literal here.
func (env *dataConfig) staffSettings(cookieKey string) *staff.Settings {
	return &staff.Settings{CookieKey: cookieKey, SessionTimeout: env.SessionTimeout}
}
`

// authConfigSkeleton is a data level in the base skeleton's shape: the environment struct
// its settings methods are declared on, the names the skeleton's construction of an auth
// reads (ctx, db, env, liveService, cookieKey, sender), and the staff auth's settings
// built by a method of the struct.
const authConfigSkeleton = `package config

import (
	"context"
	"time"

	cloudspanner "cloud.google.com/go/spanner"
	"github.com/go-playground/errors/v5"

	"example.com/acme/beacon/pkg/auth/staff"
	"example.com/acme/beacon/pkg/router"
)

// DataConfiguration is the second level.
type DataConfiguration struct {
	spannerClient *cloudspanner.Client
	staff         *staff.Auth
}

// NewDataConfiguration opens the clients.
func NewDataConfiguration(ctx context.Context) (*DataConfiguration, error) {
	env := &dataConfig{}
	db, liveService, cookieKey, sender, err := open(ctx, env)
	if err != nil {
		return nil, errors.Wrap(err, "open()")
	}

	staffAuth, err := staff.New(ctx, db.SpannerClient, env.staffSettings(router.Collection(), liveService, cookieKey, sender))
	if err != nil {
		return nil, errors.Wrap(err, "staff.New()")
	}

	return &DataConfiguration{
		spannerClient: db.SpannerClient,
		staff:         staffAuth,
	}, nil
}

// dataConfig holds the environment every database-opening process reads.
type dataConfig struct {
	// SessionTimeout is the idle timeout of a browser session.
	SessionTimeout time.Duration ` + "`" + `env:"APP_DEFAULT_SESSION_TIMEOUT,default=10m"` + "`" + `
}

// staffSettings builds the staff auth's settings: the cookie key and the session
// timeout. A directory registration's settings join the literal here.
func (env *dataConfig) staffSettings(collection access.PermissionCollection, signals staff.Signals, cookieKey string, sender mail.Sender) *staff.Settings {
	return &staff.Settings{Collection: collection, Signals: signals, CookieKey: cookieKey, SessionTimeout: env.SessionTimeout, Mail: sender}
}
`

// authRouterProgram is a generator program under the generated router: the console on
// the default outlet, a portal outlet, both bound to the staff auth, and an API-key
// outlet.
const authRouterProgram = `// Package main is the beacon resource generator program.
package main

import (
	"context"
	"log"

	"github.com/impulseframework/impulse/generation"
)

func main() {
	if err := run(context.Background()); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) error {
	generator, err := generation.NewResourceGenerator(
		ctx,
		"pkg/resources",
		[]string{"file://schema/migrations"},
		generation.GenerateHandlers("app"),
		generation.GenerateRouter(),
		generation.GenerateRoutes("pkg/router", "console/api",
			generation.Auth("example.com/acme/beacon/pkg/auth/staff", generation.PasswordMethod()),
			generation.WebApp("/console"),
		),
		generation.WithRouterOutlet("machines", "machines", generation.Tokens("example.com/acme/beacon/pkg/auth/staff")),
		generation.WithRouterOutlet("portal", "portal/api",
			generation.Auth("example.com/acme/beacon/pkg/auth/staff", generation.PasswordMethod()),
			generation.WebApp("/portal"),
		),
		generation.GenerateHandlerTests("test/authz"),
		generation.WithSpannerEmulatorVersion("1.5.56"),
		generation.GenerateTypescript("web/console/src/app/core/service",
			generation.GenerateMetadata(),
			generation.GeneratePermissions(),
			generation.GenerateEnums(),
		),
	)
	if err != nil {
		return err
	}
	defer generator.Close()

	return generator.Generate()
}
`

// programFile is the generator program's path in the beacon fixture.
const programFile = "cmd/generate/resourcegenerator/main.go"

func authFiles(t *testing.T) map[string]string {
	t.Helper()

	return map[string]string{
		"pkg/auth/staff/staff.go":                             staffPackage(t, "staff.go"),
		"pkg/auth/staff/password.go":                          staffPackage(t, "password.go"),
		"pkg/config/data.go":                                  authConfig,
		"pkg/auth/staff/roles.json":                           "{\n  \"auth\": \"staff\",\n  \"roles\": {\n    \"global\": [],\n    \"domain\": []\n  }\n}\n",
		"schema/migrations/000001_DataChangeEvents.up.sql":    "CREATE TABLE DataChangeEvents (Id STRING(36) NOT NULL) PRIMARY KEY (Id);\n",
		"schema/migrations/000002_StaffAccess.up.sql":         "CREATE TABLE StaffRoles (\n  Role STRING(128) NOT NULL,\n) PRIMARY KEY (Role);\n\nCREATE TABLE StaffUserRoles (\n  Role STRING(128) NOT NULL,\n) PRIMARY KEY (Role);\n",
		"schema/migrations/000002_StaffAccess.down.sql":       "DROP TABLE StaffUserRoles;\nDROP TABLE StaffRoles;\n",
		"schema/migrations/000003_StaffSessionUsers.up.sql":   "CREATE TABLE StaffSessionUsers (Id STRING(36) NOT NULL) PRIMARY KEY (Id);\n",
		"schema/migrations/000003_StaffSessionUsers.down.sql": "DROP TABLE StaffSessionUsers;\n",
		"schema/migrations/000004_StaffSessions.up.sql":       "CREATE TABLE StaffSessions (Id STRING(36) NOT NULL) PRIMARY KEY (Id);\nCREATE TABLE StaffSessionIdentities (Id STRING(36) NOT NULL) PRIMARY KEY (Id);\n",
		"schema/migrations/000004_StaffSessions.down.sql":     "DROP TABLE StaffSessionIdentities;\nDROP TABLE StaffSessions;\n",
	}
}

func TestAuthCommand(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		auth Auth
		want string
	}{
		{name: "password", auth: Auth{Name: "partners", Outlet: "default"}, want: "impulse add auth partners --outlet default"},
		{name: "directory methods with their authority", auth: Auth{Name: "members", Methods: []authpkg.Method{{Kind: app.MethodPassword}, {Kind: app.MethodGoogle, Name: "workspace", Authority: AuthorityApplication}}, Outlet: "portal"}, want: "impulse add auth members --method password --method google:workspace --authority application --outlet portal"},
		{name: "a directory method whose directory gives the roles", auth: Auth{Name: "members", Methods: []authpkg.Method{{Kind: app.MethodAzure, Name: "directory", Authority: AuthorityDirectory}}, Outlet: "portal"}, want: "impulse add auth members --method azure:directory --authority directory --outlet portal"},
		{name: "a starting point, which is what says the slot its method was written with", auth: Auth{Name: "members", Methods: []authpkg.Method{{Kind: app.MethodGoogle, Name: "google", Authority: AuthorityApplication, Slot: authpkg.SlotAny}}, Outlet: "portal", Shape: "open-sign-up"}, want: "impulse add auth members --method google:google --authority application --outlet portal --shape open-sign-up"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.auth.Command(); got != tt.want {
				t.Errorf("Command() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestAuthMeaning(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		auth  Auth
		wants []string
		never []string
	}{
		{
			name: "a password auth starts invite only, and the brief names the grants the choice needs",
			auth: Auth{Name: "partners", Outlet: "default"},
			wants: []string{
				"generation.PasswordMethod()",
				"Decide who may open a sign-in method to sign-up. Every method of the partners auth starts invite only",
				"`OpenPartnersSignUp` opens one, after a warning that says who that admits for a method this wide, and `MakePartnersInviteOnly` closes it again",
				"Grant List on `PartnersSignInMethods` to the roles that may see the choice, and Execute on the two methods to the role that may make it; a role without the grant sees no action",
				"The password method's sign-up routes (`user/sign-up`, `/open`, `/complete`) are served whenever the auth has the method, and answer 404 while it is invite only",
				"and every test configurer that builds that App answers the new accessors (the did lines say what was written, and the skipped lines what an App that is not the base's still needs). In the sites layout the App is the one of the outlet's site, and no other site is touched. The default outlet's session surface is the App's embedded `*<auth>.Handlers`: where the outlet is the only one of its program that declares an auth and the program generated no management before (a site `impulse add site` laid in), the command points the embedded handlers, the App's permission engine and its identity client at the partners auth; anywhere else it stays yours to change.",
			},
			never: []string{".InvitedUsers()", ".OpenSignUp()", "--accounts", "@tenant(creation", "only where its client ID is set", "`PartnersInvitations`"},
		},
		{
			name: "the mail item names the generated invite method and the lists an invitation is seen and withdrawn by",
			auth: Auth{Name: "partners", Outlet: "default"},
			wants: []string{
				"grant the role that invites Execute on `InvitePartnersUser` in the role file, List on `PartnersListedMailLinks` to see the invitations that stand, and Execute on `WithdrawPartnersInvitation` to withdraw one.",
			},
			never: []string{"`PartnersInvitations`"},
		},
		{
			name:  "a directory auth admitting members of the directory",
			auth:  Auth{Name: "partners", Methods: []authpkg.Method{{Kind: app.MethodAzure, Name: "directory", Authority: AuthorityDirectory}}, Outlet: "portal"},
			wants: []string{`generation.AzureMethod("directory").SyncsRoles())`, "(`azure.SignIn`), role membership the directory's", "The partners auth mails its address verifications through the application's sender", "its declaration chains `.SyncsRoles()` (the method file's `RoleSync`)", "The data level now constructs it beside the other auths, reading each directory method's settings from the environment under the registration's variables (`APP_<AUTH>_<REGISTRATION>_*`), the convention bedrock supplies them under per environment, and registering a Google, Microsoft or identity-provider method only where its client ID is set, so an environment with no client for one has no button for it.\n"},
			// The directory decides who the auth's people are: nobody opens its method, and
			// the generated management has no invite method to grant.
			never: []string{"Decide who may open a sign-in method to sign-up", ".InvitedUsers()", "InvitePartnersUser", "`PartnersInvitations`", "grant the role that invites", "mails its invitations"},
		},
		{
			name: "the role check and the directory's proof credit the deploy command and the reference with what they hold",
			auth: Auth{Name: "partners", Methods: []authpkg.Method{{Kind: app.MethodAzure, Name: "directory", Authority: AuthorityApplication}}, Outlet: "portal"},
			wants: []string{
				"a release and the development bootstrap both check the role policy of every auth the `Auths` of `pkg/deploy`'s `Command` name, and print what the store holds that the release cannot use as written; the lines above say whether the command named the partners auth there.",
				"the reference's `test/integration/outlets_test.go` signs in through the simulated directory with the round trip under that helper (`sessiontest.Browser.DirectoryRoundTrip`, in its harness's `loginPortal`);",
			},
			never: []string{"the partners auth among them", "as the reference's `test/integration/outlets_test.go` does"},
		},
		{
			name:  "a directory auth whose roles the application assigns names the grants the invitations need",
			auth:  Auth{Name: "partners", Methods: []authpkg.Method{{Kind: app.MethodGoogle, Name: "workspace", Authority: AuthorityApplication}}, Outlet: "portal"},
			wants: []string{`generation.GoogleMethod("workspace"))`, "(`google.SignIn`), role membership the application's", "Every method of the partners auth starts invite only", "the generated management of the partners auth sends it (the `InvitePartnersUser` method), so grant Execute on it to the role that invites in the role file"},
			never: []string{".InvitedUsers()", "signin.InvitedUsersOnly"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			meaning := tt.auth.Meaning()
			for _, want := range tt.wants {
				if !strings.Contains(meaning, want) {
					t.Errorf("Meaning() lacks %q:\n%s", want, meaning)
				}
			}
			for _, unwanted := range tt.never {
				if strings.Contains(meaning, unwanted) {
					t.Errorf("Meaning() carries %q:\n%s", unwanted, meaning)
				}
			}
		})
	}
}

func TestAuthValidate(t *testing.T) {
	t.Parallel()

	routed := map[string]string{programFile: authRouterProgram}
	// A program that generates each auth's management, the same with the portal declaring
	// an auth of its own, and that one under a hand-written router.
	withIdentity := strings.Replace(authRouterProgram, "\t\tgeneration.GenerateRouter(),\n", "\t\tgeneration.GenerateRouter(),\n\t\tgeneration.GenerateIdentity(\"pkg/identity\"),\n", 1)
	membersPortal := strings.Replace(withIdentity, "generation.WithRouterOutlet(\"portal\", \"portal/api\",\n\t\t\tgeneration.Auth(\"example.com/acme/beacon/pkg/auth/staff\"", "generation.WithRouterOutlet(\"portal\", \"portal/api\",\n\t\t\tgeneration.Auth(\"example.com/acme/beacon/pkg/auth/members\"", 1)
	handWritten := strings.Replace(membersPortal, "\t\tgeneration.GenerateRouter(),\n", "", 1)
	tests := []struct {
		name    string
		auth    Auth
		bare    bool
		extra   map[string]string
		wantErr string
		wantEnd string
	}{
		{name: "a password auth", auth: Auth{Name: "partners", Outlet: "default"}},
		{name: "a password auth, said so", auth: Auth{Name: "partners", Methods: []authpkg.Method{{Kind: app.MethodPassword}}, Outlet: "default"}},
		{name: "a bad name", auth: Auth{Name: "Partners", Outlet: "default"}, wantErr: `auth name "Partners"`},
		{name: "a directory-authority method beside the password method", auth: Auth{Name: "partners", Methods: []authpkg.Method{{Kind: app.MethodPassword}, {Kind: app.MethodGoogle, Name: "workspace", Authority: AuthorityDirectory}}, Outlet: "default"}, wantErr: "a registration whose directory writes the roles stands alone on its auth"},
		{name: "two directory-authority methods", auth: Auth{Name: "partners", Methods: []authpkg.Method{{Kind: app.MethodAzure, Name: "directory", Authority: AuthorityDirectory}, {Kind: app.MethodGoogle, Name: "workspace", Authority: AuthorityDirectory}}, Outlet: "default"}, wantErr: "stands alone on its auth"},
		{name: "a directory auth with the directory as authority", auth: Auth{Name: "partners", Methods: []authpkg.Method{{Kind: app.MethodAzure, Name: "directory", Authority: AuthorityDirectory}}, Outlet: "default"}},
		{name: "a directory auth with the application as authority", auth: Auth{Name: "partners", Methods: []authpkg.Method{{Kind: app.MethodAzure, Name: "directory", Authority: AuthorityApplication}}, Outlet: "default"}},
		{name: "a directory auth without an authority", auth: Auth{Name: "partners", Methods: []authpkg.Method{{Kind: app.MethodAzure, Name: "directory"}}, Outlet: "default"}, wantErr: "the directory method needs --authority"},
		{name: "a directory auth with a made-up authority", auth: Auth{Name: "partners", Methods: []authpkg.Method{{Kind: app.MethodAzure, Name: "directory", Authority: "nobody"}}, Outlet: "default"}, wantErr: `authority "nobody"`},
		{name: "two methods", auth: Auth{Name: "partners", Methods: []authpkg.Method{{Kind: app.MethodPassword}, {Kind: app.MethodGoogle, Name: "google", Authority: AuthorityApplication}}, Outlet: "default"}},
		{name: "a registration given twice", auth: Auth{Name: "partners", Methods: []authpkg.Method{{Kind: app.MethodAzure, Name: "directory", Authority: AuthorityApplication}, {Kind: app.MethodGoogle, Name: "directory", Authority: AuthorityApplication}}, Outlet: "default"}, wantErr: "given twice"},
		{name: "an unknown method", auth: Auth{Name: "partners", Methods: []authpkg.Method{{Kind: "ldap", Name: "ldap", Authority: AuthorityApplication}}, Outlet: "default"}, wantErr: `"ldap" is not a sign-in method`},
		{name: "the auth exists", auth: Auth{Name: "staff", Outlet: "default"}, wantErr: "the staff auth already exists"},
		{name: "no auth package to write beside", auth: Auth{Name: "partners", Outlet: "default"}, bare: true, wantErr: "no auth package to write beside"},
		{name: "no outlet", auth: Auth{Name: "partners"}, extra: routed, wantErr: "--outlet is required: the outlet the partners auth serves, whose declaration is pointed at the auth; the outlets are default, portal (impulse add outlet adds one)"},
		{name: "an outlet the program does not declare", auth: Auth{Name: "partners", Outlet: "kiosk"}, extra: routed, wantErr: "no kiosk outlet for the partners auth to serve; the outlets are default, portal (impulse add outlet adds one)"},
		{name: "a machine outlet", auth: Auth{Name: "partners", Outlet: "machines"}, extra: routed, wantErr: "the machines outlet is a machine outlet (Tokens()), a surface with no sign-in; an auth serves a session outlet, and the outlets are default, portal"},
		{name: "a session outlet under the generated router", auth: Auth{Name: "partners", Outlet: "portal"}, extra: routed},
		{name: "the default outlet under the generated router", auth: Auth{Name: "partners", Outlet: "default"}, extra: routed},
		{name: "the one declaration of an auth whose management the program generates", auth: Auth{Name: "partners", Outlet: "portal"}, extra: map[string]string{programFile: membersPortal}, wantErr: "the portal outlet is the only outlet of its program that declares the members auth, and the program generates the management of that auth's people (generation.GenerateIdentity(\"pkg/identity\")), which the members auth's package builds its identity client from: pointed at the partners auth, the outlet would leave the members auth nothing to build on, and the application would no longer compile. The command moves no auth's management to another program and takes no auth out; the outlets that can take the partners auth are none (impulse add outlet adds one)"},
		{name: "the default outlet as the one declaration of its auth", auth: Auth{Name: "partners", Outlet: "default"}, extra: map[string]string{programFile: membersPortal}, wantErr: "the default outlet is the only outlet of its program that declares the staff auth", wantEnd: "are none (impulse add outlet adds one)"},
		{name: "a session outlet whose auth another outlet declares too", auth: Auth{Name: "partners", Outlet: "portal"}, extra: map[string]string{programFile: withIdentity}},
		{name: "the default outlet whose auth another outlet declares too", auth: Auth{Name: "partners", Outlet: "default"}, extra: map[string]string{programFile: withIdentity}},
		{name: "the one declaration of an auth under a hand-written router", auth: Auth{Name: "partners", Outlet: "portal"}, extra: map[string]string{programFile: handWritten}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var files map[string]string
			if !tt.bare {
				files = authFiles(t)
				for rel, content := range tt.extra {
					files[rel] = content
				}
			}
			err := tt.auth.Validate(beacon(t, files))
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate() error = %v", err)
				}

				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Validate() error = %v, want %q", err, tt.wantErr)
			}
			if err != nil && !strings.HasSuffix(err.Error(), tt.wantEnd) {
				t.Errorf("Validate() error = %v, want one that ends %q", err, tt.wantEnd)
			}
		})
	}
}

// TestAuthValidate_sitesLayoutKeepsManagement holds the refusal in the sites layout: the
// first site's program generates the management of the staff auth's people and its
// outlet is the one that declares the auth, so it is refused, and the second site's
// outlet, whose program generates none, takes the auth.
func TestAuthValidate_sitesLayoutKeepsManagement(t *testing.T) {
	t.Parallel()

	err := Auth{Name: "partners", Outlet: "console"}.Validate(sitesApp(t, nil))
	const want, end = "the console outlet is the only outlet of its program that declares the staff auth", "the outlets that can take the partners auth are portal (impulse add site adds a site, with an outlet of its own)"
	if err == nil || !strings.Contains(err.Error(), want) || !strings.HasSuffix(err.Error(), end) {
		t.Errorf("Validate() error = %v, want one that holds %q and ends %q", err, want, end)
	}
	if err := (Auth{Name: "partners", Outlet: "portal"}).Validate(sitesApp(t, nil)); err != nil {
		t.Errorf("Validate() of the portal error = %v, want none", err)
	}
}

// TestAuthApply_refusalWritesNothing holds the refusal to coming before anything is
// written: no command is run, no auth package is laid in, and the program is as it was.
func TestAuthApply_refusalWritesNothing(t *testing.T) {
	t.Parallel()

	withIdentity := strings.Replace(authRouterProgram, "\t\tgeneration.GenerateRouter(),\n", "\t\tgeneration.GenerateRouter(),\n\t\tgeneration.GenerateIdentity(\"pkg/identity\"),\n", 1)
	membersPortal := strings.Replace(withIdentity, "generation.WithRouterOutlet(\"portal\", \"portal/api\",\n\t\t\tgeneration.Auth(\"example.com/acme/beacon/pkg/auth/staff\"", "generation.WithRouterOutlet(\"portal\", \"portal/api\",\n\t\t\tgeneration.Auth(\"example.com/acme/beacon/pkg/auth/members\"", 1)
	files := authFiles(t)
	files[programFile] = membersPortal
	a := beacon(t, files)
	exec := &fakeExec{}
	_, err := (Auth{Name: "partners", Outlet: "portal"}).Apply(t.Context(), a, exec)
	if err == nil || !strings.Contains(err.Error(), "the portal outlet is the only outlet of its program that declares the members auth") {
		t.Fatalf("Apply() error = %v, want the refusal", err)
	}
	if len(exec.calls) != 0 {
		t.Errorf("exec calls = %q, want none", exec.calls)
	}
	if _, err := os.Stat(a.Abs("pkg/auth/partners")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("pkg/auth/partners: Stat() error = %v, want that it does not exist", err)
	}
	if got := read(t, a, programFile); got != membersPortal {
		t.Errorf("%s changed:\n%s", programFile, got)
	}
}

// In the sites layout an outlet comes with a site, and impulse add outlet refuses, so the
// refusals of a missing outlet name impulse add site.
func TestAuthValidate_sitesLayoutNamesAddSite(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		auth    Auth
		wantErr string
	}{
		{name: "no outlet", auth: Auth{Name: "partners"}, wantErr: "the outlets are console, portal (impulse add site adds a site, with an outlet of its own)"},
		{name: "an outlet no site declares", auth: Auth{Name: "partners", Outlet: "kiosk"}, wantErr: "no kiosk outlet for the partners auth to serve; the outlets are console, portal (impulse add site adds a site, with an outlet of its own)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tt.auth.Validate(sitesApp(t, nil))
			if err == nil || !strings.HasSuffix(err.Error(), tt.wantErr) {
				t.Errorf("Validate() error = %v, want one that ends %q", err, tt.wantErr)
			}
		})
	}
}

func TestAuthApply(t *testing.T) {
	t.Parallel()

	// A data level that builds the staff auth's settings inline and keeps no environment
	// struct (an application composed before the settings method): the auth is declared
	// and imported, its settings method has no struct to go on, and its construction,
	// which reads names the level does not declare, is handed.
	wantConfig := strings.Replace(authConfig, "\t\"example.com/acme/beacon/pkg/auth/staff\"\n", "\t\"example.com/acme/beacon/pkg/auth/partners\"\n\t\"example.com/acme/beacon/pkg/auth/staff\"\n", 1)
	wantConfig = strings.Replace(wantConfig, "\tstaff         *staff.Auth\n}", "\tstaff         *staff.Auth\n\tpartners      *partners.Auth\n}", 1)
	const unwrittenSettings = "pkg/config/data.go: the construction reads the partners auth's settings from env.partnersSettings(...), but no env := &T{} names the struct the method is declared on, so partnersSettings was not written; write it for the partners auth beside staffSettings, and pass the partners auth's directory registrations in it"
	const handedConstruction = "NewDataConfiguration does not declare db, env, liveService, and sender, which the construction of the partners auth reads as the skeleton writes it, so the auth is declared on DataConfiguration and not constructed: write the construction with the application's own names, before the DataConfiguration is built, and set the field. The skeleton's:"

	// The data level after add tenancy: WrapReturn assigned the literal and inserted the
	// roster load, so the constructor no longer ends in "return &DataConfiguration{...}, nil".
	tenantedConfig := strings.Replace(authConfigSkeleton,
		"\treturn &DataConfiguration{\n\t\tspannerClient: db.SpannerClient,\n\t\tstaff:         staffAuth,\n\t}, nil\n",
		"\tconf := &DataConfiguration{\n\t\tspannerClient: db.SpannerClient,\n\t\tstaff:         staffAuth,\n\t}\n\tif err := conf.loadTenants(ctx); err != nil {\n\t\treturn nil, errors.Wrap(err, \"loadTenants()\")\n\t}\n\n\treturn conf, nil\n", 1)

	// What is left of releasing the partners auth when the data level closes: the fixtures'
	// data levels declare no Close, so the change says where to release it; a Close that
	// releases the staff auth, as the skeleton's does, is named with the release to add;
	// and a Close that releases the partners auth already, as an application may before
	// the command declares it, leaves nothing to add.
	const noClose = "pkg/config/data.go declares no Close of DataConfiguration, so nothing the command read releases the partners auth: release it where the data level is closed, beside the staff auth (its Close())"
	const staffClose = "\n// Close releases the level's clients.\nfunc (c *DataConfiguration) Close() {\n\tif err := c.staff.Close(); err != nil {\n\t\tlog.Print(errors.Wrap(err, \"staff.Auth.Close()\"))\n\t}\n\tc.spannerClient.Close()\n}\n"
	closingConfig := strings.Replace(authConfigSkeleton, "\t\"context\"\n", "\t\"context\"\n\t\"log\"\n", 1) + staffClose
	closedConfig := strings.Replace(closingConfig, "\tc.spannerClient.Close()\n", "\tif err := c.partners.Close(); err != nil {\n\t\tlog.Print(errors.Wrap(err, \"partners.Auth.Close()\"))\n\t}\n\tc.spannerClient.Close()\n", 1)

	// The data level of a tenanted application: the staff auth's settings carry the
	// generated reader of the tenant record's declaration, and the level holds the
	// tenant roster the maker of a tenant is built over.
	declaredConfig := strings.Replace(authConfigSkeleton, "SessionTimeout: env.SessionTimeout, Mail: sender}", "SessionTimeout: env.SessionTimeout, Mail: sender, TenantDeclarations: app.NewTenantDeclarationReader()}", 1)
	declaredConfig = strings.Replace(declaredConfig, "\tdb, liveService, cookieKey, sender, err := open(ctx, env)\n", "\tdb, liveService, cookieKey, sender, tenants, err := open(ctx, env)\n", 1)
	declaredConfig = strings.Replace(declaredConfig, "\t\"example.com/acme/beacon/pkg/auth/staff\"\n", "\t\"example.com/acme/beacon/app\"\n\t\"example.com/acme/beacon/pkg/auth/staff\"\n", 1)
	const tenantRecord = "package resources\n\ntype (\n\t// Tenant is the tenant record.\n\t//\n\t// @resource\n\t// @tenant\n\tTenant struct {\n\t\tID string `spanner:\"Id\"`\n\t}\n)\n"
	// tenantDirectoriesRecord is the directories record of an application whose tenants
	// can have a directory of their own.
	const tenantDirectoriesRecord = "package resources\n\ntype (\n\t// @resource\n\t// @permissionScope(domain)\n\t// @tenantDirectory\n\tTenantDirectory struct {\n\t\t// @domain\n\t\tTenantID string `spanner:\"TenantId\"`\n\t\t// @directoryMethod\n\t\tMethod string `spanner:\"Method\"`\n\t\t// @directoryConnection\n\t\tConnection string `spanner:\"Connection\"`\n\t}\n)\n"

	// A data level whose constructor builds no literal at all: the auth can be declared
	// and imported, but not constructed.
	builtElsewhereConfig := strings.Replace(authConfigSkeleton,
		"\treturn &DataConfiguration{\n\t\tspannerClient: db.SpannerClient,\n\t\tstaff:         staffAuth,\n\t}, nil\n",
		"\treturn assemble(db.SpannerClient, staffAuth), nil\n", 1)

	// What the foothold file leaves its author: the roles of the first administrator's
	// invitation where the application generates the auth's management, whose
	// acceptance hook gives the invitation's roles, and no first administrator where it
	// generates none. What invites one outside the package is the command's to write,
	// and a data level that keeps no environment struct, as this application's, gets
	// none of it and the account of what to write by hand.
	const (
		invited    = "pkg/auth/partners/foothold.go: the first administrator the migrate command invites while nobody of the auth holds the Super Administrator role, by an invitation mailed to the address the placement names (APP_PARTNERS_ADMINISTRATOR) that gives the Super Administrator role and the first administrator's roles; no account and no password are made ahead of the person, who signs in from the link by a method of the auth. Author AdministratorRoles (the roles whose holder can give a role back) and FirstAdministratorRoles (what the invitation gives) with the role file"
		notInvited = "pkg/auth/partners/foothold.go: AdministratorRoles, the roles whose holder can give a role back, to author with the role file. The deployment invites no first administrator for the partners auth: the application generates no management of the auth's people, so nothing would give an accepted invitation its roles. impulse check refuses the auth as it stands (first-administrator), since nobody can be invited as its first administrator and an account seeded by hand is refused too: have the program generate the management (generation.GenerateIdentity), build the auth's identity client from it in New, and invite the first administrator as the tool writes foothold.go for such an auth"
	)
	const handed = "pkg/config/data.go: DataConfiguration keeps no environment struct (a field env *T) to read the address into, so nothing that invites the partners auth's first administrator was written outside its package, and no release invites one. Read the address on the data level (APP_PARTNERS_ADMINISTRATOR, a setting with no secret tag, behind a PartnersAdministrator() accessor) and name the auth with its Administrator in the Auths of pkg/deploy's Command, as impulse new writes them for the auth an application starts with"
	const packageDid = "pkg/auth/partners: the partners auth package (foothold.go, partners.go, password.go), rendered from the skeleton's auth source: the Auth session over tables prefixed Partners, the partners permission store, and the methods password, each in its own file"
	const migrationsDid = "schema/migrations: 000005_PartnersAccess, 000006_PartnersSessionUsers, 000007_PartnersSessions, the partners auth's tables under the Partners prefix: the access tables as the permission store declares them, and the Auth session tables as the session library declares them (sessions, users with their addresses, identities, auth events, pending sign-ins, sign-in attempts, sign-in methods, mail links)"
	const rolesDid = "pkg/auth/partners/roles.json: the partners auth's role file, empty: author its roles when its surfaces are bound"
	const configDid = "pkg/config/data.go: the partners auth constructed on DataConfiguration beside the staff auth (field, construction, import); pkg/config/partners.go: its accessor Partners()"
	const configSettingsDid = "pkg/config/data.go: the partners auth constructed on DataConfiguration beside the staff auth (field, construction, import), its settings built by dataConfig.partnersSettings, as the skeleton writes an auth's; pkg/config/partners.go: its accessor Partners()"
	// declaredDid and declaredSettingsDid are the data level's did lines where the
	// construction was not written: handed, or no literal to set the field in.
	const declaredDid = "pkg/config/data.go: the partners auth declared on DataConfiguration beside the staff auth (field, import); pkg/config/partners.go: its accessor Partners()"
	const declaredSettingsDid = "pkg/config/data.go: the partners auth declared on DataConfiguration beside the staff auth (field, import), its settings built by dataConfig.partnersSettings, as the skeleton writes an auth's; pkg/config/partners.go: its accessor Partners()"

	// The data level in the skeleton's shape after add auth: the construction and the
	// settings method the skeleton writes for the partners auth, the method after the staff
	// auth's.
	wantSettingsConfig := strings.Replace(authConfigSkeleton, "\t\"example.com/acme/beacon/pkg/auth/staff\"\n", "\t\"example.com/acme/beacon/pkg/auth/partners\"\n\t\"example.com/acme/beacon/pkg/auth/staff\"\n", 1)
	wantSettingsConfig = strings.Replace(wantSettingsConfig, "\tstaff         *staff.Auth\n}", "\tstaff         *staff.Auth\n\tpartners      *partners.Auth\n}", 1)
	wantSettingsConfig = strings.Replace(wantSettingsConfig,
		"\treturn &DataConfiguration{\n\t\tspannerClient: db.SpannerClient,\n\t\tstaff:         staffAuth,\n\t}, nil\n",
		partnersConstruction+"\n\treturn &DataConfiguration{\n\t\tspannerClient: db.SpannerClient,\n\t\tstaff:         staffAuth,\n\t\tpartners:      partnersAuth,\n\t}, nil\n", 1)
	wantSettingsConfig += "\n" + partnersMethod

	// A settings call whose receiver the level never builds with env := &T{}: the struct
	// the function is declared on is unknown, so the method is the agent's.
	unnamedSettingsConfig := strings.Replace(authConfigSkeleton, "\tenv := &dataConfig{}\n\tdb, liveService, cookieKey, sender, err := open(ctx, env)\n", "\tenv, db, liveService, cookieKey, sender, err := open(ctx)\n", 1)

	routed := map[string]string{programFile: authRouterProgram}
	tests := []struct {
		name        string
		auth        Auth
		extra       map[string]string
		wantDid     []string
		wantSkipped []string
		// neverDid are words no did line carries.
		neverDid []string
		// neverSkipped are words no skipped line carries.
		neverSkipped []string
		// wantHanded are what the change hands, by its words.
		wantHanded []string
		check      func(t *testing.T, a *app.App)
		// tidiedGoMod is the go.mod the tidy script leaves; empty leaves go.mod as it is.
		tidiedGoMod string
		generateErr error
		wantErr     string
	}{
		{
			name:       "a password auth written beside staff",
			auth:       Auth{Name: "partners", Outlet: "default"},
			wantDid:    []string{packageDid, migrationsDid, rolesDid, declaredDid, "ran go generate ./..."},
			neverDid:   []string{"constructed on DataConfiguration"},
			wantHanded: []string{handedConstruction},
			wantSkipped: []string{
				notInvited,
				unwrittenSettings,
				noClose,
				programFile + ": the default outlet is served by a hand-written router, so its declaration carries no Auth to point at the partners auth; mount the auth's session group under /api in the router",
			},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				if got, want := read(t, a, "pkg/auth/partners/roles.json"), "{\n  \"auth\": \"partners\",\n  \"roles\": {\n    \"global\": [],\n    \"domain\": []\n  }\n}\n"; got != want {
					t.Errorf("pkg/auth/partners/roles.json = %q, want %q: the new auth's empty file, carrying its name", got, want)
				}
				pkg := read(t, a, "pkg/auth/partners/partners.go")
				for _, want := range []string{"package partners", `Name = "partners"`, `TablePrefix = "Partners"`, "session.NewAuth[session.NoCustomData, session.NoCustomData](", "\t\tsession.WithTablePrefix(TablePrefix),\n", "\thandlers := &Handlers{Session: authSession}\n\tregisterPassword(authSession)\n"} {
					if !strings.Contains(pkg, want) {
						t.Errorf("partners.go lacks %q", want)
					}
				}
				if strings.Contains(pkg, "staff") || strings.Contains(pkg, "Staff") {
					t.Error("partners.go still mentions staff")
				}
				if got := read(t, a, "pkg/auth/partners/password.go"); !strings.Contains(got, "func registerPassword(authSession *Session) {\n\tsession.PasswordSignIn(authSession)\n}") {
					t.Errorf("password.go = %q", got)
				}
				if diff := cmp.Diff(wantConfig, read(t, a, "pkg/config/data.go")); diff != "" {
					t.Errorf("data.go mismatch (-want +got):\n%s", diff)
				}
				if got := read(t, a, "schema/migrations/000007_PartnersSessions.up.sql"); !strings.Contains(got, "CREATE TABLE PartnersSessions") || !strings.Contains(got, "CREATE TABLE PartnersSessionPendingSignIns") || !strings.Contains(got, "CREATE TABLE PartnersSessionSignInAttempts") {
					t.Errorf("sessions migration = %q", got)
				}
				if got := read(t, a, "schema/migrations/000006_PartnersSessionUsers.down.sql"); !strings.Contains(got, "DROP TABLE PartnersSessionUsers;") {
					t.Errorf("users down migration = %q", got)
				}
				if got := read(t, a, "schema/migrations/000005_PartnersAccess.down.sql"); !strings.Contains(got, "DROP TABLE PartnersRoles;") {
					t.Errorf("access down migration = %q", got)
				}
				if got := read(t, a, "pkg/config/partners.go"); !strings.Contains(got, "func (c *DataConfiguration) Partners() *partners.Auth") {
					t.Errorf("accessor = %q", got)
				}
			},
		},
		{
			// A table of the application whose name begins with the staff auth's prefix
			// is not one of its permission store's tables, so its migration is not copied.
			name:    "a migration of the application's own beside staff is not copied",
			auth:    Auth{Name: "partners", Outlet: "default"},
			extra:   map[string]string{"schema/migrations/000005_StaffNotes.up.sql": "CREATE TABLE StaffNotes (\n  Id STRING(36) NOT NULL,\n) PRIMARY KEY (Id);\n\nCREATE TABLE StaffingRoles (\n  Role STRING(128) NOT NULL,\n) PRIMARY KEY (Role);\n"},
			wantDid: []string{"schema/migrations: 000006_PartnersAccess, 000007_PartnersSessionUsers, 000008_PartnersSessions, the partners auth's tables under the Partners prefix: the access tables as the permission store declares them, and the Auth session tables as the session library declares them (sessions, users with their addresses, identities, auth events, pending sign-ins, sign-in attempts, sign-in methods, mail links)"},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				entries, err := os.ReadDir(a.Abs("schema/migrations"))
				if err != nil {
					t.Fatal(err)
				}
				for _, e := range entries {
					if e.Name() == "000005_StaffNotes.up.sql" {
						continue
					}
					if strings.Contains(e.Name(), "Notes") {
						t.Errorf("schema/migrations/%s was written: the application's own table is not the staff auth's to copy", e.Name())
					}
					text := read(t, a, "schema/migrations/"+e.Name())
					for _, never := range []string{"PartnersNotes", "PartnersingRoles"} {
						if strings.Contains(text, never) {
							t.Errorf("schema/migrations/%s holds %q", e.Name(), never)
						}
					}
				}
			},
		},
		{
			name:    "a password auth written beside staff takes the skeleton's settings function and construction",
			auth:    Auth{Name: "partners", Outlet: "default"},
			extra:   map[string]string{"pkg/config/data.go": authConfigSkeleton},
			wantDid: []string{packageDid, migrationsDid, rolesDid, configSettingsDid, "ran go generate ./..."},
			wantSkipped: []string{
				noClose,
			},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				if diff := cmp.Diff(wantSettingsConfig, read(t, a, "pkg/config/data.go")); diff != "" {
					t.Errorf("data.go mismatch (-want +got):\n%s", diff)
				}
			},
		},
		{
			name:         "a Close that releases the staff auth is named with the partners auth's release to add",
			auth:         Auth{Name: "partners", Outlet: "default"},
			extra:        map[string]string{"pkg/config/data.go": closingConfig},
			wantDid:      []string{configSettingsDid},
			wantSkipped:  []string{"pkg/config/data.go: Close releases the staff auth and not the partners auth; release it beside the staff auth (c.partners.Close())"},
			neverSkipped: []string{"declares no Close", "Close releases the staff auth only"},
		},
		{
			name:         "a Close that releases the partners auth already leaves nothing to add",
			auth:         Auth{Name: "partners", Outlet: "default"},
			extra:        map[string]string{"pkg/config/data.go": closedConfig},
			wantDid:      []string{configSettingsDid},
			neverSkipped: []string{"Close"},
		},
		{
			name:  "a directory auth's registration joins the skeleton's settings function",
			auth:  Auth{Name: "partners", Methods: []authpkg.Method{{Kind: app.MethodAzure, Name: "directory", Authority: AuthorityApplication}}, Outlet: "default"},
			extra: map[string]string{"pkg/config/data.go": authConfigSkeleton},
			wantDid: []string{
				"pkg/config/data.go: dataConfig reads the partners auth's directory registration from APP_PARTNERS_DIRECTORY_TENANT_ID, APP_PARTNERS_DIRECTORY_ADMINISTERED_TENANTS, APP_PARTNERS_DIRECTORY_CLIENT_ID, APP_PARTNERS_DIRECTORY_CLIENT_SECRET, APP_PARTNERS_DIRECTORY_REDIRECT_URL",
				configSettingsDid,
			},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				got := read(t, a, "pkg/config/data.go")
				for _, want := range []string{
					partnersConstruction,
					"\tPartnersDirectoryTenantID            string `env:\"APP_PARTNERS_DIRECTORY_TENANT_ID\"`\n",
					"\tPartnersDirectoryClientSecret        string `env:\"APP_PARTNERS_DIRECTORY_CLIENT_SECRET\"        secret:\"true\"`\n",
					strings.Replace(partnersMethod, "\t\tMailLoginURL:   env.PublicURL + \"/login\",\n", "\t\tMailLoginURL:   env.PublicURL + \"/login\",\n\t\tLoginURL:       \"/login\",\n\t\tDirectory: partners.DirectorySettings{\n\t\t\tTenantID:            env.PartnersDirectoryTenantID,\n\t\t\tAdministeredTenants: env.PartnersDirectoryAdministeredTenants,\n\t\t\tClientID:            env.PartnersDirectoryClientID,\n\t\t\tClientSecret:        env.PartnersDirectoryClientSecret,\n\t\t\tRedirectURL:         env.PartnersDirectoryRedirectURL,\n\t\t},\n", 1),
				} {
					if !strings.Contains(got, want) {
						t.Errorf("data.go lacks %q:\n%s", want, got)
					}
				}
				// The staff auth's function is as it was: one line, no registration.
				if !strings.Contains(got, "func (env *dataConfig) staffSettings(collection access.PermissionCollection, signals staff.Signals, cookieKey string, sender mail.Sender) *staff.Settings {\n\treturn &staff.Settings{Collection: collection, Signals: signals, CookieKey: cookieKey, SessionTimeout: env.SessionTimeout, Mail: sender}\n}\n") {
					t.Errorf("the staff settings function changed:\n%s", got)
				}
			},
		},
		{
			name:        "a settings call whose struct the level does not name leaves the method to the agent",
			auth:        Auth{Name: "partners", Outlet: "default"},
			extra:       map[string]string{"pkg/config/data.go": unnamedSettingsConfig},
			wantDid:     []string{configDid},
			wantSkipped: []string{unwrittenSettings},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				got := read(t, a, "pkg/config/data.go")
				if !strings.Contains(got, partnersConstruction) || strings.Contains(got, "func (env *dataConfig) partnersSettings") {
					t.Errorf("data.go = %q", got)
				}
			},
		},
		{
			name:        "a password auth added after tenancy is constructed before the assigned literal",
			auth:        Auth{Name: "partners", Outlet: "default"},
			extra:       map[string]string{"pkg/config/data.go": tenantedConfig},
			wantDid:     []string{packageDid, migrationsDid, rolesDid, configSettingsDid, "ran go generate ./..."},
			wantSkipped: []string{noClose},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				got := read(t, a, "pkg/config/data.go")
				if !strings.Contains(got, partnersConstruction+"\n\tconf := &DataConfiguration{\n\t\tspannerClient: db.SpannerClient,\n\t\tstaff:         staffAuth,\n\t\tpartners:      partnersAuth,\n\t}\n") {
					t.Errorf("data.go = %q", got)
				}
			},
		},
		{
			name: "a password auth serving a tenanted site sets the sign-in rule over the record's declaration",
			auth: Auth{Name: "partners", Outlet: "default"},
			// The program generates each auth's management, so the auth opens through its
			// generated opening, which builds its identity client and sets the hooks a sign-in
			// gives roles through from it. The site has tenant directories, so the opening
			// sets the directory admission over the directory reader the settings carry.
			extra: map[string]string{"pkg/config/data.go": declaredConfig, "pkg/resources/tenants.go": tenantRecord, "pkg/resources/tenant_directories.go": tenantDirectoriesRecord, programFile: strings.Replace(authRouterProgram, "\t\tgeneration.GenerateRouter(),\n", "\t\tgeneration.GenerateRouter(),\n\t\tgeneration.GenerateIdentity(\"pkg/identity\"),\n", 1)},
			wantDid: []string{
				packageDid + ", and the sign-in rule over the Tenant record's declaration (signin.TenantPolicy through the reader its settings carry, app.NewTenantDeclarationReader), admitting a person who holds no tenant yet (signin.AdmitWithoutTenant), since a person who signs up through a method an administrator opened creates their own, and the directory admission over the record's directory rows (session.Auth.SetDirectoryAdmission through the directory reader its settings carry, app.NewTenantDirectoryReader: a stranger from a declared directory gets the row's default seat or is refused by invitation only), and what makes a tenant from an accepted invitation (TenantMaker in its settings, app.NewTenantMaker, which the opening refuses nil and hands the identity client: staff of this auth bring a tenant in by inviting one person); New opens the auth through its generated opening (partnersidentity.Open), which the regeneration writes from the program's declarations and which sets the rule and the hooks",
				migrationsDid, rolesDid, configSettingsDid, "ran go generate ./...",
			},
			// The default outlet serves the tenant record, so a tenant is made through the
			// auth bound there now: the construction as the skeleton writes it hands the new
			// auth the maker over the level's roster.
			neverSkipped: []string{"a tenant is made through the partners auth"},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				// The facts are the generated opening's, which the regeneration writes from the
				// program's declarations: New hands it the settings, which carry the readers and
				// the maker.
				pkg := read(t, a, "pkg/auth/partners/partners.go")
				for _, want := range []string{
					"\tTenantDeclarations signin.DeclarationReader[*cloudspanner.ReadWriteTransaction]\n",
					"\tTenantDirectories signin.DirectoryReader[*cloudspanner.ReadWriteTransaction]\n",
					"\tTenantMaker identity.TenantMaker\n}",
					"\topened, err := partnersidentity.Open(ctx, db, &partnersidentity.Opening{\n",
					"\t\tTenantDeclarations: settings.TenantDeclarations,\n\t\tTenantDirectories:  settings.TenantDirectories,\n\t\tTenantMaker:        settings.TenantMaker,\n",
					"\t\tEngine:             engineOptions(),\n\t\tClient:             clientOptions(),\n",
					"func (a *Auth) Identity() *partnersidentity.Client {\n\treturn a.identity\n}\n",
					"\t\"github.com/impulseframework/impulse/session/signin\"\n",
				} {
					if !strings.Contains(pkg, want) {
						t.Errorf("partners.go lacks %q:\n%s", want, pkg)
					}
				}
				if foothold := read(t, a, "pkg/auth/partners/foothold.go"); !strings.Contains(foothold, "\treturn []access.Option{access.WithTenantAdministratorRoles(tenantAdministrators...)}\n") || !strings.Contains(foothold, "\treturn []identity.Option{identity.WithFirstAdministratorRoles(FirstAdministratorRoles()), identity.WithAdministratorRoles(tenantAdministrators)}\n") {
					t.Errorf("foothold.go answers no engine and client options:\n%s", foothold)
				}
				got := read(t, a, "pkg/config/data.go")
				for _, want := range []string{"env.partnersSettings(router.Collection(), liveService, cookieKey, sender, app.NewTenantMaker(tenants, liveService)))\n", "\t\tTenantDeclarations: app.NewTenantDeclarationReader(),\n", "\t\tTenantDirectories:  app.NewTenantDirectoryReader(),\n", "\t\tTenantMaker:        tenants,\n"} {
					if !strings.Contains(got, want) {
						t.Errorf("data.go lacks %q:\n%s", want, got)
					}
				}
			},
		},
		{
			name: "a password auth serving a tenanted site whose tenants have no directories carries no directory reader and sets no directory admission",
			auth: Auth{Name: "partners", Outlet: "default"},
			// The resource package declares a tenant record and no directories record: the
			// application is one of the invite-only shapes, whatever methods its auths have.
			extra: map[string]string{"pkg/config/data.go": declaredConfig, "pkg/resources/tenants.go": tenantRecord, programFile: strings.Replace(authRouterProgram, "\t\tgeneration.GenerateRouter(),\n", "\t\tgeneration.GenerateRouter(),\n\t\tgeneration.GenerateIdentity(\"pkg/identity\"),\n", 1)},
			wantDid: []string{
				packageDid + ", and the sign-in rule over the Tenant record's declaration (signin.TenantPolicy through the reader its settings carry, app.NewTenantDeclarationReader), admitting a person who holds no tenant yet (signin.AdmitWithoutTenant), since a person who signs up through a method an administrator opened creates their own, and what makes a tenant from an accepted invitation (TenantMaker in its settings, app.NewTenantMaker, which the opening refuses nil and hands the identity client: staff of this auth bring a tenant in by inviting one person); New opens the auth through its generated opening (partnersidentity.Open), which the regeneration writes from the program's declarations and which sets the rule and the hooks",
				migrationsDid, rolesDid, configSettingsDid, "ran go generate ./...",
			},
			neverSkipped: []string{"a tenant is made through the partners auth"},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				pkg := read(t, a, "pkg/auth/partners/partners.go")
				for _, want := range []string{
					"\tTenantDeclarations signin.DeclarationReader[*cloudspanner.ReadWriteTransaction]\n",
					"\t// (app.NewTenantDeclarationReader), which reads whether each tenant is disabled and\n\t// nothing else, since the application has no tenant directories. Required; New\n\t// refuses nil.\n",
					"\tTenantMaker identity.TenantMaker\n}",
					"\topened, err := partnersidentity.Open(ctx, db, &partnersidentity.Opening{\n",
				} {
					if !strings.Contains(pkg, want) {
						t.Errorf("partners.go lacks %q:\n%s", want, pkg)
					}
				}
				// The settings carry a directory reader in every application, empty here, and
				// the opening sets no admission: nothing of the auth's own names one.
				for _, unwanted := range []string{"SetDirectoryAdmission", "DirectorySeated"} {
					if strings.Contains(pkg, unwanted) {
						t.Errorf("partners.go names %s in an application whose tenants have no directories", unwanted)
					}
				}
			},
		},
		{
			name:     "a constructor that builds no literal keeps the file and its earlier edits",
			auth:     Auth{Name: "partners", Outlet: "default"},
			extra:    map[string]string{"pkg/config/data.go": builtElsewhereConfig},
			wantDid:  []string{packageDid, migrationsDid, rolesDid, declaredSettingsDid, "ran go generate ./..."},
			neverDid: []string{"constructed on DataConfiguration"},
			wantSkipped: []string{
				"pkg/config/data.go: NewDataConfiguration builds no &DataConfiguration{...} literal, so the partners auth is declared but not constructed; construct it beside the staff auth and set the field",
				noClose,
			},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				got := read(t, a, "pkg/config/data.go")
				if !strings.Contains(got, "\tpartners      *partners.Auth\n") || !strings.Contains(got, "return assemble(db.SpannerClient, staffAuth), nil") || strings.Contains(got, "partnersAuth") {
					t.Errorf("data.go = %q", got)
				}
			},
		},
		{
			name:  "a directory auth, the application its authority, read from the environment struct",
			auth:  Auth{Name: "partners", Methods: []authpkg.Method{{Kind: app.MethodAzure, Name: "directory", Authority: AuthorityApplication}}, Outlet: "default"},
			extra: map[string]string{"pkg/config/data.go": authConfigSkeleton},
			wantDid: []string{
				"pkg/auth/partners: the partners auth package (directory.go, foothold.go, partners.go), rendered from the skeleton's auth source: the Auth session over tables prefixed Partners, the partners permission store, and the methods directory (azure, role membership the application's), each in its own file",
				migrationsDid, rolesDid,
				"pkg/config/data.go: dataConfig reads the partners auth's directory registration from APP_PARTNERS_DIRECTORY_TENANT_ID, APP_PARTNERS_DIRECTORY_ADMINISTERED_TENANTS, APP_PARTNERS_DIRECTORY_CLIENT_ID, APP_PARTNERS_DIRECTORY_CLIENT_SECRET, APP_PARTNERS_DIRECTORY_REDIRECT_URL",
				configSettingsDid,
				"Procfile: 2 go run command(s) build with -tags skipAuth, so the partners auth's directory is simulated in development",
				"ran go generate ./...",
			},
			wantSkipped: []string{
				notInvited,
				noClose,
				"no environment template (.envrc.template, .env.template, .env.example) to add the directory method's variables to (APP_PARTNERS_DIRECTORY_TENANT_ID, APP_PARTNERS_DIRECTORY_ADMINISTERED_TENANTS, APP_PARTNERS_DIRECTORY_CLIENT_ID, APP_PARTNERS_DIRECTORY_CLIENT_SECRET, APP_PARTNERS_DIRECTORY_REDIRECT_URL)",
			},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				pkg := read(t, a, "pkg/auth/partners/directory.go")
				for _, want := range []string{`const DirectoryRegistration = "directory"`, "type DirectorySettings struct", "azure.Tenant(settings.Directory.TenantID)", "signin.DisableRoleSync()", "the method is invite only until an administrator opens it to sign-up", "func registerDirectory(authSession *Session, accessClient *access.Client, settings *Settings) {\n"} {
					if !strings.Contains(pkg, want) {
						t.Errorf("directory.go lacks %q", want)
					}
				}
				main := read(t, a, "pkg/auth/partners/partners.go")
				for _, want := range []string{"\tregisterDirectory(authSession, accessClient, settings)\n", "\tLoginURL string\n", "\tDirectory DirectorySettings\n"} {
					if !strings.Contains(main, want) {
						t.Errorf("partners.go lacks %q", want)
					}
				}
				for _, unwanted := range []string{"handlers.directory", "*azure.Method", "session/azure"} {
					if strings.Contains(main, unwanted) {
						t.Errorf("partners.go holds %q: the method keeps no handle, its handlers read from the Auth by the registration's name", unwanted)
					}
				}
				got := read(t, a, "pkg/config/data.go")
				for _, want := range []string{
					"\tPartnersDirectoryTenantID            string `env:\"APP_PARTNERS_DIRECTORY_TENANT_ID\"`\n",
					"\tPartnersDirectoryClientSecret        string `env:\"APP_PARTNERS_DIRECTORY_CLIENT_SECRET\"        secret:\"true\"`\n",
					partnersConstruction,
					"\t\tLoginURL:       \"/login\",\n\t\tDirectory: partners.DirectorySettings{\n\t\t\tTenantID:            env.PartnersDirectoryTenantID,\n\t\t\tAdministeredTenants: env.PartnersDirectoryAdministeredTenants,\n\t\t\tClientID:            env.PartnersDirectoryClientID,\n\t\t\tClientSecret:        env.PartnersDirectoryClientSecret,\n\t\t\tRedirectURL:         env.PartnersDirectoryRedirectURL,\n\t\t},\n\t}\n}\n",
				} {
					if !strings.Contains(got, want) {
						t.Errorf("data.go lacks %q:\n%s", want, got)
					}
				}
				if procfile := read(t, a, "Procfile"); strings.Count(procfile, "go run -tags skipAuth ") != 2 {
					t.Errorf("Procfile = %q", procfile)
				}
			},
		},
		{
			name:  "a directory auth served by the default outlet gets its callback as the console's development address",
			auth:  Auth{Name: "partners", Methods: []authpkg.Method{{Kind: app.MethodAzure, Name: "directory", Authority: AuthorityApplication}}, Outlet: "default"},
			extra: map[string]string{programFile: authRouterProgram, ".envrc.template": "export PORT=8090\n"},
			wantDid: []string{
				".envrc.template: the directory method's variables (APP_PARTNERS_DIRECTORY_TENANT_ID, APP_PARTNERS_DIRECTORY_ADMINISTERED_TENANTS, APP_PARTNERS_DIRECTORY_CLIENT_ID, APP_PARTNERS_DIRECTORY_CLIENT_SECRET, APP_PARTNERS_DIRECTORY_REDIRECT_URL), to fill in; APP_PARTNERS_DIRECTORY_REDIRECT_URL is set to the console project's development callback, http://127.0.0.1:4300/console/api/user/directory/callback",
			},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				if env := read(t, a, ".envrc.template"); !strings.Contains(env, "export APP_PARTNERS_DIRECTORY_REDIRECT_URL=http://127.0.0.1:4300/console/api/user/directory/callback\n") {
					t.Errorf(".envrc.template lacks the callback:\n%s", env)
				}
			},
		},
		{
			name:  "a Google directory auth with the directory as authority reads roles from the groups, served by the portal outlet",
			auth:  Auth{Name: "partners", Methods: []authpkg.Method{{Kind: app.MethodGoogle, Name: "workspace", Authority: AuthorityDirectory}}, Outlet: "portal"},
			extra: routed,
			wantDid: []string{
				"pkg/auth/partners: the partners auth package (partners.go, workspace.go), rendered from the skeleton's auth source: the Auth session over tables prefixed Partners, the partners permission store, and the methods workspace (google, role membership the directory's), each in its own file",
				programFile + `: the portal outlet's declaration names the partners auth with its methods, generation.Auth("example.com/acme/beacon/pkg/auth/partners", generation.GoogleMethod("workspace").SyncsRoles()), in place of the staff auth's, so the regenerated router mounts the auth's session group under /portal/api: one login route per method, the methods route its login page renders from, and the pending sign-in routes`,
			},
			// The flat layout's browser projects are left as they were: rebinding the
			// portal's is the agent's, as the brief says.
			neverDid: []string{"app.routes.ts", "XSRF cookie"},
			wantSkipped: []string{
				unwrittenSettings,
				`test/integration/harness_test.go and cmd/deployment/migrate/main_test.go: the workspace registration is made only where its client ID is set, and then validates its organization slot and its role groups' prefix whether or not the directory is simulated, so give the partners auth's construction in the harness Workspace: partners.WorkspaceSettings{ClientID: "partners-dev", HostedDomain: "example.com", RedirectURL: <the URL of the harness's test server> + "/portal/api/user/workspace/callback", GroupPrefix: "partners-"} and set APP_PARTNERS_WORKSPACE_CLIENT_ID=partners-dev, APP_PARTNERS_WORKSPACE_HOSTED_DOMAIN=example.com and APP_PARTNERS_WORKSPACE_GROUP_PREFIX=partners- where the migrate run's environment is`,
			},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				pkg := read(t, a, "pkg/auth/partners/workspace.go")
				for _, want := range []string{"google.Workspace(WorkspaceRegistration, settings.Workspace.HostedDomain)", "google.RoleSync(accessClient.UserManager(), settings.Workspace.GroupPrefix, google.GroupLookupSetting(settings.Workspace.GroupLookup))", ".Administered(settings.Workspace.AdministeredWorkspaces)", "\tGroupPrefix string\n"} {
					if !strings.Contains(pkg, want) {
						t.Errorf("workspace.go lacks %q", want)
					}
				}
				for _, unwanted := range []string{"google.ParseGroupLookup(settings.Workspace.GroupLookup)", ", lookup)"} {
					if strings.Contains(pkg, unwanted) {
						t.Errorf("workspace.go reads its own group lookup, %q", unwanted)
					}
				}
				if got := read(t, a, "pkg/config/data.go"); strings.Contains(got, "partnersAuth") {
					t.Errorf("data.go constructs the partners auth, though it declares no names the construction reads:\n%s", got)
				}
				program := read(t, a, programFile)
				if want := "\t\tgeneration.WithRouterOutlet(\"portal\", \"portal/api\",\n\t\t\tgeneration.Auth(\"example.com/acme/beacon/pkg/auth/partners\", generation.GoogleMethod(\"workspace\").SyncsRoles()),\n\t\t\tgeneration.WebApp(\"/portal\"),\n\t\t),"; !strings.Contains(program, want) {
					t.Errorf("program lacks %q:\n%s", want, program)
				}
				if want := "\t\tgeneration.GenerateRoutes(\"pkg/router\", \"console/api\",\n\t\t\tgeneration.Auth(\"example.com/acme/beacon/pkg/auth/staff\", generation.PasswordMethod()),"; !strings.Contains(program, want) {
					t.Errorf("the console's declaration moved:\n%s", program)
				}
			},
		},
		{
			// The program generates each auth's management: the new auth's packages come
			// with the regeneration, and the accessor the generated contract asks for is
			// named as the agent's to write.
			name:  "an auth bound under a program that generates each auth's management names the accessor left to write",
			auth:  Auth{Name: "partners", Outlet: "portal"},
			extra: map[string]string{programFile: strings.Replace(authRouterProgram, "\t\tgeneration.GenerateRouter(),\n", "\t\tgeneration.GenerateRouter(),\n\t\tgeneration.GenerateIdentity(\"pkg/identity\"),\n", 1)},
			wantSkipped: []string{
				invited,
				handed,
				"no file declares a Configurer interface, so the App is not given the partners auth: the generated router's Handlers requires the portal outlet's session handlers from the partners auth (partners.Auth.Handlers()), and the generated contract asks the handlers for PartnersIdentity() *partnersidentity.Client (partners.Auth.Identity()), and the library answers a request the router binds to the partners auth only from that auth's permission engine; the application does not compile until the App holds them",
			},
			// The default outlet still declares the staff auth, so its management stays.
			neverSkipped: []string{"no outlet declares"},
		},
		{
			name:  "a Google auth whose roles the application assigns declares no account rule, and its method file names none",
			auth:  Auth{Name: "partners", Methods: []authpkg.Method{{Kind: app.MethodGoogle, Name: "workspace", Authority: AuthorityApplication}}, Outlet: "portal"},
			extra: routed,
			wantDid: []string{
				"pkg/auth/partners: the partners auth package (foothold.go, partners.go, workspace.go), rendered from the skeleton's auth source: the Auth session over tables prefixed Partners, the partners permission store, and the methods workspace (google, role membership the application's), each in its own file",
				programFile + `: the portal outlet's declaration names the partners auth with its methods, generation.Auth("example.com/acme/beacon/pkg/auth/partners", generation.GoogleMethod("workspace")), in place of the staff auth's, so the regenerated router mounts the auth's session group under /portal/api: one login route per method, the methods route its login page renders from, and the pending sign-in routes`,
			},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				pkg := read(t, a, "pkg/auth/partners/workspace.go")
				for _, want := range []string{"the method is invite only until an administrator opens it to sign-up", "google.DisableRoleSync()", "google.Workspace(WorkspaceRegistration, settings.Workspace.HostedDomain)"} {
					if !strings.Contains(pkg, want) {
						t.Errorf("workspace.go lacks %q", want)
					}
				}
				for _, retired := range []string{"Accounts:", "signin.MembersOfDirectory", "signin.InvitedUsersOnly", "signin.OpenSignUp"} {
					if strings.Contains(pkg, retired) {
						t.Errorf("workspace.go names an account rule (%s), which no registration takes:\n%s", retired, pkg)
					}
				}
				program := read(t, a, programFile)
				if want := "\t\tgeneration.WithRouterOutlet(\"portal\", \"portal/api\",\n\t\t\tgeneration.Auth(\"example.com/acme/beacon/pkg/auth/partners\", generation.GoogleMethod(\"workspace\")),\n\t\t\tgeneration.WebApp(\"/portal\"),\n\t\t),"; !strings.Contains(program, want) {
					t.Errorf("program lacks %q:\n%s", want, program)
				}
			},
		},
		{
			name: "an identity provider's auth whose token names the roles, where the tenants declare their directories",
			auth: Auth{Name: "employees", Methods: []authpkg.Method{{Kind: app.MethodOIDC, Name: "company-sso", Authority: AuthorityDirectory}}, Outlet: "portal"},
			extra: map[string]string{
				programFile:                           authRouterProgram,
				"pkg/resources/tenant_directories.go": tenantDirectoriesRecord,
			},
			wantDid: []string{
				// The auth's identity provider was given no words: the brief says what people
				// read for it and names the file where its own name goes.
				programFile + `: people read the company-sso method as "Company Sso", words made from its registration name, on the login page's button (Sign in with Company Sso) and in the lists of a person's ways to sign in; to show the provider's own name, chain .Labeled("<words>") on the declaration (generation.OIDCMethod("company-sso").Labeled("Lakeside ID")) and run go generate ./...`,
			},
			wantSkipped: []string{
				`test/integration/harness_test.go and cmd/deployment/migrate/main_test.go: the company-sso registration is made only where its client ID is set, and then validates its issuer whether or not the directory is simulated, so give the employees auth's construction in the harness CompanySso: employees.CompanySsoSettings{ClientID: "employees-dev", Issuer: "https://provider.example.com", RedirectURL: <the URL of the harness's test server> + "/portal/api/user/company-sso/callback"} and set APP_EMPLOYEES_COMPANY_SSO_CLIENT_ID=employees-dev and APP_EMPLOYEES_COMPANY_SSO_ISSUER=https://provider.example.com where the migrate run's environment is`,
				`pkg/resources/tenant_directories.go: the tenants declare the directory their people enter through (TenantDirectory), and a sign-in through company-sso is a directory's to the sign-in policy, method oidc under the connection "company-sso": a tenant's administrator who is signed in through it makes it the tenant's directory on the console's Sign-in page, and a tenant that is directory only then admits the people who sign in through it and nobody else, while a tenant that is not admits everyone it seats, however they signed in. The record's method column must admit oidc for a tenant to take the provider: add tenancy composes the column's check with google, azure, workos and oidc, so a table whose check names fewer needs a migration that adds oidc, and the Sign-in page names the directory by what its directoryKinds calls the method`,
			},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				pkg := read(t, a, "pkg/auth/employees/company-sso.go")
				for _, want := range []string{`const CompanySsoRegistration = "company-sso"`, "ClientSecret: settings.CompanySso.ClientSecret,", "RoleSync:     signin.RoleSync(accessClient.UserManager()),", "the provider decides who\n// the method's people are, so the method has no invite-only or open choice"} {
					if !strings.Contains(pkg, want) {
						t.Errorf("company-sso.go lacks %q:\n%s", want, pkg)
					}
				}
				program := read(t, a, programFile)
				if want := `generation.Auth("example.com/acme/beacon/pkg/auth/employees", generation.OIDCMethod("company-sso").SyncsRoles())`; !strings.Contains(program, want) {
					t.Errorf("program lacks %q:\n%s", want, program)
				}
			},
		},
		{
			name:  "a password auth served by the default outlet under the generated router",
			auth:  Auth{Name: "partners", Outlet: "default"},
			extra: routed,
			wantDid: []string{
				programFile + `: the default outlet's declaration names the partners auth with its methods, generation.Auth("example.com/acme/beacon/pkg/auth/partners", generation.PasswordMethod()), in place of the staff auth's, so the regenerated router mounts the auth's session group under /console/api: one login route per method, the methods route its login page renders from, and the pending sign-in routes`,
			},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				program := read(t, a, programFile)
				if want := "\t\tgeneration.GenerateRoutes(\"pkg/router\", \"console/api\",\n\t\t\tgeneration.Auth(\"example.com/acme/beacon/pkg/auth/partners\", generation.PasswordMethod()),\n\t\t\tgeneration.WebApp(\"/console\"),\n\t\t),"; !strings.Contains(program, want) {
					t.Errorf("program lacks %q:\n%s", want, program)
				}
				if strings.Count(program, "pkg/auth/staff") != 2 {
					t.Errorf("the staff auth is named %d times, want twice (the portal's Auth and the machines outlet's Tokens):\n%s", strings.Count(program, "pkg/auth/staff"), program)
				}
			},
		},
		{
			name:        "a directory auth on a module that never required the OIDC library",
			auth:        Auth{Name: "partners", Methods: []authpkg.Method{{Kind: app.MethodGoogle, Name: "workspace", Authority: AuthorityApplication}}, Outlet: "portal"},
			extra:       routed,
			tidiedGoMod: beaconGoMod + "\nrequire github.com/coreos/go-oidc/v3 v3.21.0 // indirect\n",
			wantDid: []string{
				"go.mod: requires github.com/coreos/go-oidc/v3 v3.21.0, the OIDC library the session library's directory methods sign in through (go mod tidy)",
				"ran go generate ./...",
			},
		},
		{
			name:        "generation fails",
			auth:        Auth{Name: "partners", Methods: []authpkg.Method{{Kind: app.MethodGoogle, Name: "workspace", Authority: AuthorityApplication}}, Outlet: "portal"},
			extra:       routed,
			generateErr: errors.New("exit status 1"),
			wantErr:     "go generate ./... failed, so the outlet's routes for the auth are not generated yet; fix the cause and run it:\ngeneration: boom",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			files := authFiles(t)
			for rel, content := range tt.extra {
				files[rel] = content
			}
			a := beacon(t, files)
			exec := &fakeExec{err: tt.generateErr}
			if tt.tidiedGoMod != "" {
				exec.tidy = tidied(a, tt.tidiedGoMod)
			}
			ch, err := tt.auth.Apply(t.Context(), a, exec)
			// An auth rendered with its identity client imports a package the regeneration
			// writes, so the generators run between a tidy that tolerates the missing
			// package and the one that holds the module whole.
			wantCalls := regenerated
			if strings.Contains(files[programFile], "GenerateIdentity") {
				wantCalls = []string{"go mod tidy -e", "go generate ./...", "go mod tidy"}
			}
			if diff := cmp.Diff(wantCalls, exec.calls); diff != "" {
				t.Errorf("exec calls mismatch (-want +got):\n%s", diff)
			}
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Apply() error = %v, want %q", err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("Apply() error = %v", err)
			}
			for _, want := range tt.wantDid {
				if !slices.Contains(ch.Did, want) {
					t.Errorf("Did lacks %q; got:\n%s", want, strings.Join(ch.Did, "\n"))
				}
			}
			for _, want := range tt.wantSkipped {
				if !slices.Contains(ch.Skipped, want) {
					t.Errorf("Skipped lacks %q; got:\n%s", want, strings.Join(ch.Skipped, "\n"))
				}
			}
			for _, want := range tt.wantHanded {
				if !slices.ContainsFunc(ch.Handed, func(h Handed) bool { return h.What == want }) {
					t.Errorf("Handed lacks %q; got:\n%+v", want, ch.Handed)
				}
			}
			for _, never := range tt.neverSkipped {
				for _, skipped := range ch.Skipped {
					if strings.Contains(skipped, never) {
						t.Errorf("Skipped carries %q: %s", never, skipped)
					}
				}
			}
			for _, never := range tt.neverDid {
				for _, did := range ch.Did {
					if strings.Contains(did, never) {
						t.Errorf("Did carries %q: %s", never, did)
					}
				}
			}
			if tt.tidiedGoMod == "" {
				noGoModLine(t, ch.Did)
			}
			if tt.check != nil {
				tt.check(t, a)
			}
		})
	}
}

// siteRouterProgram is a site's generator program in the sites layout: the generated
// router, the site's default outlet bound to the staff auth and serving its browser
// application at the root, and the generated client in the site's workspace.
func siteRouterProgram(site string) string {
	return strings.ReplaceAll(`// Package main is the <site> site's resource generator program.
package main

import (
	"context"
	"log"

	"github.com/impulseframework/impulse/generation"
)

func main() {
	if err := run(context.Background()); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) error {
	generator, err := generation.NewResourceGenerator(
		ctx,
		"apps/<site>/pkg/resources",
		[]string{"file://schema/migrations"},
		generation.GenerateHandlers("apps/<site>/app"),
		generation.GenerateRouter(),
		generation.GenerateRoutes("apps/<site>/pkg/router", "api",
			generation.Auth("example.com/acme/beacon/pkg/auth/staff", generation.PasswordMethod()),
			generation.WebApp("/"),
		),
		generation.GenerateHandlerTests("apps/<site>/test/authz"),
		generation.WithSpannerEmulatorVersion("1.5.56"),
		generation.GenerateTypescript("apps/<site>/web/<site>/src/app/core/service",
			generation.GenerateMetadata(),
			generation.GeneratePermissions(),
			generation.GenerateEnums(),
		),
	)
	if err != nil {
		return err
	}
	defer generator.Close()

	return generator.Generate()
}
`, "<site>", site)
}

// The browser files bound to an auth, by their path under a project's source root: the
// application configuration, which names the auth's XSRF cookie, the routes, which ask
// the library for the pages of the auth's generated management, and the menu file, which
// places them.
var boundWebFiles = []string{
	"app/app.config.ts",
	"app/app.routes.ts",
	"app/app.menus.ts",
}

// skeletonWeb reads one file of the base skeleton's console project by its path under
// the project's source root, as the skeleton renders it for the staff auth.
func skeletonWeb(t *testing.T, rel string) string {
	t.Helper()

	sub, err := skeleton.FS(skeleton.Base)
	if err != nil {
		t.Fatal(err)
	}
	data, err := fs.ReadFile(sub, "web/console/src/"+rel)
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

// sitesApp writes an application in the sites layout, the console and the portal, each
// with its generator program bound to the staff auth, its browser workspace with the
// project named for the site, and the skeleton's routes and application configuration:
// the console's as the skeleton renders them, its program generating the management of
// the auth's people, and the portal's as impulse add site lays a copy in, without the
// management and its pages; plus the staff auth's files, and with the edits applied to
// the named files. Then it discovers the application.
func sitesApp(t *testing.T, edits map[string]func(text string) string) *app.App {
	t.Helper()

	files := authFiles(t)
	files["go.mod"] = "module example.com/acme/beacon\n\ngo 1.26\n"
	for _, site := range []string{"console", "portal"} {
		files["cmd/generate/"+site+"generator/main.go"] = siteRouterProgram(site)
		if site == "console" {
			// The first site's program generates the management; the copy does not.
			files["cmd/generate/consolegenerator/main.go"] = strings.Replace(siteRouterProgram(site), "\t\tgeneration.GenerateRouter(),\n", "\t\tgeneration.GenerateIdentity(\"apps/console/pkg/identity\"),\n\t\tgeneration.GenerateRouter(),\n", 1)
		}
		files["apps/"+site+"/pkg/resources/doc.go"] = "package resources\n"
		files["apps/"+site+"/app/doc.go"] = "package app\n"
		files["apps/"+site+"/pkg/router/router.go"] = "package router\n"
		files["apps/"+site+"/web/angular.json"] = strings.ReplaceAll(beaconAngular, "console", site)
		files["apps/"+site+"/web/package.json"] = strings.ReplaceAll(beaconPackage, "console", site)
		source := "apps/" + site + "/web/" + site + "/src/"
		files[source+"app/core/service/zz_gen_api.ts"] = "// generated\n"
		for _, rel := range boundWebFiles {
			files[source+rel] = skeletonWeb(t, rel)
		}
		if site == "portal" {
			// As impulse add site lays the copy in: without the pages of the management.
			for _, rel := range []string{appRoutesFile, appMenusFile} {
				edited, drop := dropIdentityRoutes(files[source+rel])
				if len(drop.taken) == 0 {
					t.Fatalf("the base skeleton's %s asks for no pages of the auth's management: the fixture is not the copy add site makes", rel)
				}
				files[source+rel] = edited
			}
		}
	}
	for rel, edit := range edits {
		files[rel] = edit(files[rel])
	}
	root := t.TempDir()
	for rel, content := range files {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a, err := app.Discover(root)
	if err != nil {
		t.Fatalf("app.Discover() error = %v", err)
	}

	return a
}

func TestAuthApplyRebindsSiteWeb(t *testing.T) {
	t.Parallel()

	const (
		portalSource  = "apps/portal/web/portal/src/"
		portalRoutes  = portalSource + "app/app.routes.ts"
		portalMenus   = portalSource + "app/app.menus.ts"
		portalConfig  = portalSource + "app/app.config.ts"
		portalProgram = "cmd/generate/portalgenerator/main.go"
		consoleSource = "apps/console/web/console/src/"
		consoleRoutes = consoleSource + "app/app.routes.ts"
		consoleMenus  = consoleSource + "app/app.menus.ts"
		consoleConfig = consoleSource + "app/app.config.ts"
		portalSpec    = portalSource + appMenusSpecFile
	)
	members := Auth{Name: "members", Methods: []authpkg.Method{{Kind: app.MethodGoogle, Name: "google", Authority: AuthorityApplication}}, Outlet: "portal"}
	partners := Auth{Name: "partners", Outlet: "console"}
	const (
		renderedConfig = portalConfig + ": its HttpClient names the members auth's XSRF cookie (members-xsrf) in place of the staff auth's; the rest of the file is as it was"
		ownTreeDid     = portalProgram + `: generation.GenerateIdentity("apps/portal/pkg/identity") added: the program generated no management, and the members auth is the only auth it declares, so the management of the auth's people is generated into apps/portal/pkg/identity and the auth's package builds its identity client from it`
		staffPages     = "      ...identityRoutes(apiDescriptor, resourceMeta, { auth: 'Staff', scope: 'global' }),\n"
		// noLongerServed is why a call for the staff auth's pages goes from the portal once
		// its program generates no management of the members auth.
		noLongerServed = "take it out, since the outlet's program generates no management of the members auth and its API description names no such page"
	)
	noPages := Handed{File: portalRoutes, What: "asks the library for no pages of the staff auth's management, so nothing was rewritten and the members auth's people have no page; spread identityRoutes(apiDescriptor, resourceMeta, { auth: 'Members', scope: 'global' }) among the routes behind the login guard, as the base skeleton's routes do: the library builds the accounts, the invitations, the sessions and the failed sign-ins from the API description"}
	noMenuPages := Handed{File: portalMenus, What: "asks the library for no pages of the staff auth's management, so nothing was rewritten and the members auth's people have no page; spread identityMenuPages(apiDescriptor, resourceMeta, { auth: 'Members', scope: 'global' }) among a menu's entries, as the base skeleton's menu file does: the library builds the accounts, the invitations, the sessions and the failed sign-ins from the API description"}
	// A provider of the site's own in its application configuration, and a page of the
	// site's own among its routes: the files are no longer the skeleton's.
	provider := func(text string) string {
		return strings.Replace(text, "\n  ],\n};\n", "\n    providePortalTheme(),\n  ],\n};\n", 1)
	}
	page := func(text string) string {
		return strings.Replace(text, "      { path: '**', redirectTo: 'dashboard' },\n", "      { path: 'orders', loadComponent: () => import('./orders').then((comp) => comp.Orders) },\n      { path: '**', redirectTo: 'dashboard' },\n", 1)
	}
	// A portal whose program declares the staff auth on a second outlet too, and whose
	// routes still ask for the staff's pages: the program gains no tree for the members,
	// since it would generate the staff's management a second time.
	secondOutlet := func(text string) string {
		return strings.Replace(text, "\t\tgeneration.GenerateHandlerTests(", "\t\tgeneration.WithRouterOutlet(\"desk\", \"desk/api\",\n\t\t\tgeneration.Auth(\"example.com/acme/beacon/pkg/auth/staff\", generation.PasswordMethod()),\n\t\t),\n\t\tgeneration.GenerateHandlerTests(", 1)
	}
	keptPages := func(string) string {
		return skeletonWeb(t, appRoutesFile)
	}
	keptMenus := func(string) string {
		return skeletonWeb(t, appMenusFile)
	}
	menusSpec := skeletonWeb(t, appMenusSpecFile)
	keptSpec := func(string) string {
		return menusSpec
	}
	// The skeleton's routes with the spread of the staff's pages sharing its line with a
	// route of the application's own, which the drop does not take apart.
	sharedLine := strings.Replace(skeletonWeb(t, appRoutesFile), staffPages, strings.TrimSuffix(staffPages, "\n")+" { path: 'orders', redirectTo: 'dashboard' },\n", 1)
	sharedPages := func(string) string {
		return sharedLine
	}
	// The skeleton's menu spec with the test of a page no menu places named in double
	// quotes, which the drop does not find.
	quotedSpec := strings.Replace(menusSpec, unplacedTestOpening, "  it(\""+unplacedTestName+"\", () => {\n", 1)
	quotedTest := func(string) string {
		return quotedSpec
	}
	for name, changed := range map[string][2]string{"the routes": {sharedLine, skeletonWeb(t, appRoutesFile)}, "the spec": {quotedSpec, menusSpec}} {
		if changed[0] == changed[1] {
			t.Fatalf("the skeleton's %s no longer reads as this test changes it", name)
		}
	}

	tests := []struct {
		name        string
		auth        Auth
		edits       map[string]func(text string) string
		wantDid     []string
		wantSkipped []string
		wantHanded  []Handed
		// wantText and neverText are the substrings each file carries and lacks after
		// the change.
		wantText  map[string][]string
		neverText map[string][]string
	}{
		{
			name:       "the portal, a copy of the console that serves no management, takes a tree of its own and the auth's cookie",
			auth:       members,
			edits:      map[string]func(string) string{portalSpec: keptSpec},
			wantDid:    []string{ownTreeDid, renderedConfig},
			wantHanded: []Handed{noPages, noMenuPages},
			wantText: map[string][]string{
				portalProgram:                 {"\t\tgeneration.GenerateHandlers(\"apps/portal/app\"),\n\t\t// The management of the members auth's people is generated into apps/portal/pkg/identity, a tree this\n", "\t\tgeneration.GenerateIdentity(\"apps/portal/pkg/identity\"),\n"},
				portalConfig:                  {"withXsrfConfiguration({ cookieName: 'members-xsrf' })", "the members auth's (pkg/auth/members, XSRFCookie)"},
				"pkg/auth/members/members.go": {`"example.com/acme/beacon/apps/portal/pkg/identity/membersidentity"`, "opened, err := membersidentity.Open(ctx, db, &membersidentity.Opening{"},
				consoleRoutes:                 {staffPages},
				consoleConfig:                 {"cookieName: 'staff-xsrf'"},
				// Pages are asked for, not taken out: the menu test stays as it was.
				portalSpec: {menusSpec},
			},
			neverText: map[string][]string{
				portalConfig: {"staff"},
				portalRoutes: {"identityRoutes"},
				portalMenus:  {"identityMenuPages"},
			},
		},
		{
			name:    "an application configuration with providers of its own keeps them and names the auth's cookie",
			auth:    members,
			edits:   map[string]func(string) string{portalConfig: provider},
			wantDid: []string{portalConfig + ": its HttpClient names the members auth's XSRF cookie (members-xsrf) in place of the staff auth's; the rest of the file is as it was"},
			wantText: map[string][]string{
				portalConfig: {"    providePortalTheme(),\n", "withXsrfConfiguration({ cookieName: 'members-xsrf' })", "the members auth's (pkg/auth/members, XSRFCookie)"},
			},
			neverText: map[string][]string{portalConfig: {"staff"}},
		},
		{
			name:       "an application configuration naming no cookie of the auth is left to the agent",
			auth:       members,
			edits:      map[string]func(string) string{portalConfig: func(string) string { return "export const appConfig = { providers: [] };\n" }},
			wantHanded: []Handed{{File: portalConfig, What: "names no XSRF cookie of the staff auth, so nothing was rewritten; name the members auth's (members-xsrf) in withXsrfConfiguration, since the browser echoes that cookie in X-XSRF-TOKEN and the server verifies the echo"}},
		},
		{
			name:  "a call for the pages of the auth it no longer serves that shares its line is left, and handed",
			auth:  members,
			edits: map[string]func(string) string{portalProgram: secondOutlet, portalRoutes: sharedPages, portalMenus: keptMenus, portalSpec: keptSpec},
			wantDid: []string{
				portalMenus + ": without the pages of the staff auth's management (the identityMenuPages spreads and what they alone used, and the groups and menus that were left empty): the outlet's program generates no management of the members auth, so its API description names no such page, and the library refuses a request for one when the application loads",
			},
			wantHanded: []Handed{{File: portalRoutes, What: "still calls identityRoutes where the tool does not rewrite it (a call that shares its line with other code); " + noLongerServed}},
			wantText:   map[string][]string{portalRoutes: {sharedLine}},
		},
		{
			name:       "a test of a page no menu places laid out otherwise is left, and its taking out handed",
			auth:       members,
			edits:      map[string]func(string) string{portalProgram: secondOutlet, portalRoutes: keptPages, portalMenus: keptMenus, portalSpec: quotedTest},
			wantHanded: []Handed{{File: portalSpec, What: "its test named 'names a page the routes carry and no menu places' is not laid out as the skeleton writes it, so it was left: take it out, since the routes carry no such page now."}},
			wantText:   map[string][]string{portalSpec: {quotedSpec}},
			neverText:  map[string][]string{portalRoutes: {"identityRoutes"}, portalMenus: {"identityMenuPages"}},
		},
		{
			name:  "a program that declares another auth gains no tree, and the pages of the auth it no longer serves are taken out",
			auth:  members,
			edits: map[string]func(string) string{portalProgram: secondOutlet, portalRoutes: keptPages, portalMenus: keptMenus, portalSpec: keptSpec},
			wantDid: []string{
				portalRoutes + ": without the pages of the staff auth's management (the identityRoutes spreads and what they alone used): the outlet's program generates no management of the members auth, so its API description names no such page, and the library refuses a request for one when the application loads",
				portalMenus + ": without the pages of the staff auth's management (the identityMenuPages spreads and what they alone used, and the groups and menus that were left empty): the outlet's program generates no management of the members auth, so its API description names no such page, and the library refuses a request for one when the application loads",
				portalSpec + ": without its test of a page the routes carry and no menu places: it expected pages of the staff auth's management, which were taken out of the routes and the menu file; its test that every page the routes carry is placed stays",
				renderedConfig,
			},
			wantSkipped: []string{portalProgram + ": the program generates no management of its auths' people (no generation.GenerateIdentity) and declares another auth beside the members auth, so the tool adds none: the members auth is rendered without an identity client, and nothing creates its people, gives them a role or invites an address until the application does; impulse check refuses an auth whose roles the application gives while it builds no identity client (first-administrator). To have it generated, add generation.GenerateIdentity with a tree of the program's own: it generates the management of every auth the program declares, and each auth's package builds its client from that tree in New, as an auth the tool renders for such a program does"},
			// The generated metadata stays imported: the Feature flags page, which is no page
			// of the management, reads it in both files.
			wantText: map[string][]string{
				portalRoutes: {"import { resourceMeta } from '@app/service/zz_gen_resources';\n", "      featureFlagsRoute(resourceMeta),\n"},
				portalMenus:  {"import { resourceMeta } from '@app/service/zz_gen_resources';\n", "            featureFlagsPage(resourceMeta),\n"},
				portalSpec:   {"places every page the routes carry"},
			},
			neverText: map[string][]string{
				portalProgram:                 {"GenerateIdentity"},
				portalRoutes:                  {"identityRoutes", "apiDescriptor"},
				portalMenus:                   {"identityMenuPages", "apiDescriptor"},
				portalSpec:                    {"names a page the routes carry and no menu places"},
				"pkg/auth/members/members.go": {"identityClient", "membersidentity"},
			},
		},
		{
			name:  "the console's outlet rebound rewrites the console's browser application and leaves the portal's",
			auth:  partners,
			edits: map[string]func(string) string{"cmd/generate/consolegenerator/main.go": secondOutlet},
			wantDid: []string{
				consoleRoutes + ": rendered again from the skeleton's for the partners auth: it asks the library for the pages of the partners auth's management (identityRoutes(apiDescriptor, resourceMeta, { auth: 'Partners', scope: 'global' })) in place of the staff auth's",
				consoleMenus + ": rendered again from the skeleton's for the partners auth: it asks the library for the pages of the partners auth's management (identityMenuPages(apiDescriptor, resourceMeta, { auth: 'Partners', scope: 'global' })) in place of the staff auth's",
				consoleConfig + ": its HttpClient names the partners auth's XSRF cookie (partners-xsrf) in place of the staff auth's; the rest of the file is as it was",
			},
			wantText: map[string][]string{
				consoleRoutes:                   {"      ...identityRoutes(apiDescriptor, resourceMeta, { auth: 'Partners', scope: 'global' }),\n", "// The partners's accounts"},
				consoleMenus:                    {"            ...identityMenuPages(apiDescriptor, resourceMeta, { auth: 'Partners', scope: 'global' }),\n", "// The partners's accounts"},
				consoleConfig:                   {"cookieName: 'partners-xsrf'"},
				portalConfig:                    {"cookieName: 'staff-xsrf'"},
				"pkg/auth/partners/partners.go": {`"example.com/acme/beacon/apps/console/pkg/identity/partnersidentity"`},
			},
			neverText: map[string][]string{consoleRoutes: {"Staff", "staff"}, consoleMenus: {"Staff", "staff"}},
		},
		{
			name:    "routes edited since the skeleton rendered them are rewritten in place",
			auth:    partners,
			edits:   map[string]func(string) string{consoleRoutes: page, "cmd/generate/consolegenerator/main.go": secondOutlet},
			wantDid: []string{consoleRoutes + ": its requests for the pages of an auth's management name the partners auth (auth: 'Partners') in place of the staff auth's; the rest of the file, edited since the skeleton rendered it, is as it was"},
			wantText: map[string][]string{
				consoleRoutes: {"      ...identityRoutes(apiDescriptor, resourceMeta, { auth: 'Partners', scope: 'global' }),\n", "{ path: 'orders', loadComponent: () => import('./orders').then((comp) => comp.Orders) },"},
			},
			neverText: map[string][]string{consoleRoutes: {"auth: 'Staff'"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := sitesApp(t, tt.edits)
			ch, err := tt.auth.Apply(t.Context(), a, &fakeExec{})
			if err != nil {
				t.Fatalf("Apply() error = %v", err)
			}
			for _, want := range tt.wantDid {
				if !slices.Contains(ch.Did, want) {
					t.Errorf("Did lacks %q; got:\n%s", want, strings.Join(ch.Did, "\n"))
				}
			}
			for _, want := range tt.wantSkipped {
				if !slices.Contains(ch.Skipped, want) {
					t.Errorf("Skipped lacks %q; got:\n%s", want, strings.Join(ch.Skipped, "\n"))
				}
			}
			for _, want := range tt.wantHanded {
				if !slices.Contains(ch.Handed, want) {
					t.Errorf("Handed lacks %+v; got:\n%+v", want, ch.Handed)
				}
				for _, line := range ch.Skipped {
					if strings.HasPrefix(line, want.File+":") {
						t.Errorf("Skipped speaks of %s beside the handed edit: %q", want.File, line)
					}
				}
			}
			for rel, wants := range tt.wantText {
				text := read(t, a, rel)
				for _, want := range wants {
					if !strings.Contains(text, want) {
						t.Errorf("%s lacks %q:\n%s", rel, want, text)
					}
				}
			}
			for rel, nevers := range tt.neverText {
				text := read(t, a, rel)
				for _, never := range nevers {
					if strings.Contains(text, never) {
						t.Errorf("%s still carries %q:\n%s", rel, never, text)
					}
				}
			}
		})
	}
}

// TestAuthApplyDirectoryRolesMenuSpec holds impulse add auth, for an auth whose roles a
// directory owns on a browser project bound to another auth, to the menu file's test the
// project's routes pass: the generator builds such an auth no Break glass page, so the
// page leaves the list the skeleton's test expects, as a Directory roles start's does.
func TestAuthApplyDirectoryRolesMenuSpec(t *testing.T) {
	t.Parallel()

	const portalMenuSpec = "apps/portal/web/portal/src/" + appMenusSpecFile
	base := skeletonWeb(t, appMenusSpecFile)
	if !strings.Contains(base, "      'Break glass',\n") {
		t.Fatalf("the base skeleton's %s names no Break glass page on a line of its own: the fixture is not the test this one pins", appMenusSpecFile)
	}
	directory := Auth{Name: "members", Methods: []authpkg.Method{{Kind: app.MethodGoogle, Name: "workspace", Authority: AuthorityDirectory}}, Outlet: "portal"}
	a := sitesApp(t, map[string]func(string) string{portalMenuSpec: func(string) string {
		return base
	}})
	ch, err := directory.Apply(t.Context(), a, &fakeExec{})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if diff := cmp.Diff(strings.Replace(base, "      'Break glass',\n", "", 1), read(t, a, portalMenuSpec)); diff != "" {
		t.Errorf("menu file test mismatch (-want +got):\n%s", diff)
	}
	if want := portalMenuSpec + ": the pages the menu file's test expects of the routes lose the ones the members auth has no route for: Break glass (where a person takes a role for a set time, and the directory gives every role)"; !slices.Contains(ch.Did, want) {
		t.Errorf("Did lacks %q; got:\n%s", want, strings.Join(ch.Did, "\n"))
	}
}

// TestAuthApplyRebindsDialogsSpec pins what add auth does to the test of the dialogs in
// the browser application it rebinds. The base skeleton's test of the dialog that invites
// a person asks the library for the pages of the base auth's management and expects that
// auth's invite method. Where nobody edited it, it is rendered again for the new auth, or
// written as the outlets reference's, which has no test of that dialog, where the outlet's
// program generates no management of the new auth or the new auth's roles are a
// directory's. One edited since is never rewritten in place: where it still asks for the
// base auth's pages it is left and a skipped line says what to change, and any other is
// left without a word.
func TestAuthApplyRebindsDialogsSpec(t *testing.T) {
	t.Parallel()

	const (
		portalSpec    = "apps/portal/web/portal/src/" + appDialogsSpecFile
		portalProgram = "cmd/generate/portalgenerator/main.go"
	)
	members := Auth{Name: "members", Methods: []authpkg.Method{{Kind: app.MethodGoogle, Name: "google", Authority: AuthorityApplication}}, Outlet: "portal"}
	// The same auth with its roles a directory's: the generator writes it no invite method.
	directory := Auth{Name: "members", Methods: []authpkg.Method{{Kind: app.MethodGoogle, Name: "workspace", Authority: AuthorityDirectory}}, Outlet: "portal"}
	base := skeletonWeb(t, appDialogsSpecFile)
	staffRequest := "auth: 'Staff'"
	if !strings.Contains(base, staffRequest) {
		t.Fatalf("the base skeleton's %s holds no %s: the fixture is not the test this one pins", appDialogsSpecFile, staffRequest)
	}
	reference, err := referenceText(ReferenceCandidate, appDialogsSpecFile)
	if err != nil {
		t.Fatal(err)
	}
	// A portal whose program declares the staff auth on a second outlet too, so the
	// program gains no tree for the members and generates no management of them.
	unmanaged := func(text string) string {
		return strings.Replace(text, "\t\tgeneration.GenerateHandlerTests(", "\t\tgeneration.WithRouterOutlet(\"desk\", \"desk/api\",\n\t\t\tgeneration.Auth(\"example.com/acme/beacon/pkg/auth/staff\", generation.PasswordMethod()),\n\t\t),\n\t\tgeneration.GenerateHandlerTests(", 1)
	}
	spec := func(text string) func(string) string {
		return func(string) string {
			return text
		}
	}
	edited := "// The portal's own case, added after the skeleton rendered the file.\n" + base
	own := "// the application's own dialogs test\n"

	tests := []struct {
		name string
		// auth is the auth added, members where nil.
		auth        *Auth
		edits       map[string]func(text string) string
		wantText    string
		wantDid     string
		wantSkipped string
	}{
		{
			name: "no test of the dialogs is left without a word",
		},
		{
			name:     "the skeleton's test, where the program generates the auth's management, is rendered again for the auth",
			edits:    map[string]func(string) string{portalSpec: spec(base)},
			wantText: names.Rename(base, skeleton.PlaceholderAuth, "members"),
			wantDid:  portalSpec + ": rendered again from the skeleton's for the members auth: its test of the dialog that invites a person asks the library for the pages of the members auth's management (identityPages(apiDescriptor, resourceMeta, { auth: 'Members', scope: 'global' })) and expects that auth's invite method, in place of the staff auth's",
		},
		{
			name:     "the skeleton's test, where the program generates no management of the auth, is written without the test of the invite dialog",
			edits:    map[string]func(string) string{portalSpec: spec(base), portalProgram: unmanaged},
			wantText: reference,
			wantDid:  portalSpec + ": written again without its test of the dialog that invites a person: the outlet's program generates no management of the members auth, so its API description names no such page, and the library refuses a request for one",
		},
		{
			name:        "an edited test that asks for the old auth's pages, where the program generates the auth's management, is left with what to change",
			edits:       map[string]func(string) string{portalSpec: spec(edited)},
			wantText:    edited,
			wantSkipped: portalSpec + " was edited since the skeleton rendered it, so it was left as it is: it asks the library for the pages of the staff auth's management (auth: 'Staff'), which the outlet's API description no longer carries; name the members auth there (auth: 'Members') and expect its methods, or take the test out: the web-wired check refuses the application until then",
		},
		{
			name:        "an edited test that asks for the old auth's pages, where the program generates no management of the auth, is left with what to take out",
			edits:       map[string]func(string) string{portalSpec: spec(edited), portalProgram: unmanaged},
			wantText:    edited,
			wantSkipped: portalSpec + " was edited since the skeleton rendered it, so it was left as it is: it asks the library for the pages of the staff auth's management (auth: 'Staff'), which the outlet's API description no longer carries, and the outlet's program generates no management of the members auth to ask for in its place; take the test of those pages out: the web-wired check refuses the application until then",
		},
		{
			name:     "the skeleton's test, for an auth whose roles a directory owns, is written without the test of the invite dialog",
			auth:     &directory,
			edits:    map[string]func(string) string{portalSpec: spec(base)},
			wantText: reference,
			wantDid:  portalSpec + ": written again without its test of the dialog that invites a person: the members auth's roles are its directory's, so the generator writes no invite method for it (InviteMembersUser)",
		},
		{
			name:        "an edited test that asks for the old auth's pages, for an auth whose roles a directory owns, is left with what to change",
			auth:        &directory,
			edits:       map[string]func(string) string{portalSpec: spec(edited)},
			wantText:    edited,
			wantSkipped: portalSpec + " was edited since the skeleton rendered it, so it was left as it is: it asks the library for the pages of the staff auth's management (auth: 'Staff'), which the outlet's API description no longer carries; name the members auth there (auth: 'Members') and take its test of the dialog that invites a person out, since the members auth's roles are its directory's and the generator writes no invite method for it, or take the test out: the web-wired check refuses the application until then",
		},
		{
			name:     "a test of the application's own that asks for no auth's pages is left without a word",
			edits:    map[string]func(string) string{portalSpec: spec(own)},
			wantText: own,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := sitesApp(t, tt.edits)
			added := members
			if tt.auth != nil {
				added = *tt.auth
			}
			ch, err := added.Apply(t.Context(), a, &fakeExec{})
			if err != nil {
				t.Fatalf("Apply() error = %v", err)
			}
			if invite := "Invite" + added.Pascal() + "User"; added.rolesSynced() && tt.wantText == reference && strings.Contains(read(t, a, portalSpec), invite) {
				t.Errorf("%s names %s, which the generator does not write for an auth whose roles a directory owns", portalSpec, invite)
			}
			if tt.wantText == "" {
				if _, err := os.Stat(a.Abs(portalSpec)); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("%s was written where the application had none (stat error %v)", portalSpec, err)
				}
			} else if diff := cmp.Diff(tt.wantText, read(t, a, portalSpec)); diff != "" {
				t.Errorf("dialogs test mismatch (-want +got):\n%s", diff)
			}
			var said []string
			for _, line := range slices.Concat(ch.Did, ch.Skipped) {
				if strings.Contains(line, appDialogsSpecFile) {
					said = append(said, line)
				}
			}
			var want []string
			for _, line := range []string{tt.wantDid, tt.wantSkipped} {
				if line != "" {
					want = append(want, line)
				}
			}
			if diff := cmp.Diff(want, said); diff != "" {
				t.Errorf("what the brief says of the dialogs test mismatch (-want +got):\n%s", diff)
			}
			if tt.wantDid != "" && !slices.Contains(ch.Did, tt.wantDid) {
				t.Errorf("Did lacks %q; got:\n%s", tt.wantDid, strings.Join(ch.Did, "\n"))
			}
			if tt.wantSkipped != "" && !slices.Contains(ch.Skipped, tt.wantSkipped) {
				t.Errorf("Skipped lacks %q; got:\n%s", tt.wantSkipped, strings.Join(ch.Skipped, "\n"))
			}
		})
	}
}

// TestOutletMoveLeavesDialogsSpec pins that an outlet's move leaves the base skeleton's
// test of the dialogs as it is: in the console the default outlet's move rewrites in
// place, and in the project an outlet's copy makes from that console. The commands that
// write the file again compare it with the base's as rendered, so the file a move leaves
// must still be that text: the test names its API URL through the application's
// environment, which the move rewrites in its place.
func TestOutletMoveLeavesDialogsSpec(t *testing.T) {
	t.Parallel()

	base := skeletonWeb(t, appDialogsSpecFile)
	console := moveRewrites(apiSegment, "/", "console/"+apiSegment, "/console")
	copied := moveRewrites("console/"+apiSegment, "/console", "partners/"+apiSegment, "/partners")
	for _, tt := range []struct {
		name  string
		moves [][]rewrite
	}{
		{name: "the console the default outlet's move rewrites in place", moves: [][]rewrite{console}},
		{name: "the project an outlet's copy makes from that console", moves: [][]rewrite{console, copied}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Each move applies its rewrites in order, as copyProject does.
			moved := base
			for _, rewrites := range tt.moves {
				for _, r := range rewrites {
					moved = strings.ReplaceAll(moved, r.old, r.new)
				}
			}
			if diff := cmp.Diff(base, moved); diff != "" {
				t.Errorf("an outlet's move rewrites the base skeleton's %s (-base +moved):\n%s\nimpulse add tenancy, impulse add auth and a Directory start compare this file with the base's as rendered, so it must name its API URL through the environment (environment.apiUrl), never as a prefix of its own", appDialogsSpecFile, diff)
			}
		})
	}
}

// Test_servesTenantRecord pins which auth's people create a tenant of their own: the
// auth bound to an outlet the tenant record is served on, which is the default outlet
// when the record names none. An auth bound to any other outlet has nobody who signs
// up, so its sign-in rule refuses a person who holds no tenant.
func Test_servesTenantRecord(t *testing.T) {
	t.Parallel()

	record := &app.TenantRecord{File: "pkg/resources/tenants.go", Name: "Tenant"}
	tests := []struct {
		name    string
		members []app.OutletMember
		site    *app.Site
		outlet  string
		want    bool
	}{
		{name: "the default outlet, the record naming none", site: &app.Site{TenantRecord: record}, outlet: app.DefaultOutletName, want: true},
		{name: "another outlet, the record naming none", site: &app.Site{TenantRecord: record}, outlet: "portal"},
		{
			name:    "an outlet the record names",
			members: []app.OutletMember{{File: "pkg/resources/tenants.go", Name: "Tenant", Outlets: []string{"default", "portal"}}},
			site:    &app.Site{TenantRecord: record}, outlet: "portal", want: true,
		},
		{
			name:    "an outlet the record does not name",
			members: []app.OutletMember{{File: "pkg/resources/tenants.go", Name: "Tenant", Outlets: []string{"portal"}}},
			site:    &app.Site{TenantRecord: record}, outlet: app.DefaultOutletName,
		},
		{
			name:    "another struct's outlets say nothing of the record",
			members: []app.OutletMember{{File: "pkg/resources/ships.go", Name: "Ship", Outlets: []string{"portal"}}},
			site:    &app.Site{TenantRecord: record}, outlet: "portal",
		},
		{name: "a site without tenants", site: &app.Site{}, outlet: app.DefaultOutletName},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := &app.App{OutletMembers: tt.members}
			if got := servesTenantRecord(a, tt.site, &app.Outlet{Name: tt.outlet}); got != tt.want {
				t.Errorf("servesTenantRecord() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestAuthCopyWithoutRegistrations pins what a copy of the settings method of an auth that
// signs in through a directory leaves behind: the login page the directory sends a person
// back to and the registration's settings, elements of the method's Settings literal as the
// outlets skeleton's data level writes them for its members auth. The Settings of an auth
// with no directory method have neither field, so a copy that kept them would not compile.
// Everything else of the copy stands, the page a mailed link opens among it, and the doc
// comment names the partners auth where it named the members auth.
func TestAuthCopyWithoutRegistrations(t *testing.T) {
	t.Parallel()

	sub, err := skeleton.FS("outlets")
	if err != nil {
		t.Fatal(err)
	}
	data, err := fs.ReadFile(sub, "pkg/config/data.go")
	if err != nil {
		t.Fatal(err)
	}
	method := methodText(t, string(data), "membersSettings")
	const (
		page         = "\t\tLoginURL:       \"/portal/login\",\n"
		registration = "\t\tDirectory: members.DirectorySettings{\n\t\t\tTenantID:            env.MembersDirectoryTenantID,\n\t\t\tAdministeredTenants: env.MembersDirectoryAdministeredTenants,\n\t\t\tClientID:            env.MembersDirectoryClientID,\n\t\t\tClientSecret:        env.MembersDirectoryClientSecret,\n\t\t\tRedirectURL:         env.MembersDirectoryRedirectURL,\n\t\t},\n"
		before       = "\t\tMailLoginURL:   env.PublicURL + \"/portal/login\",\n"
		after        = "\t\tTenantDeclarations: app.NewTenantDeclarationReader(),\n"
	)
	if carried := before + page + registration + after; !strings.Contains(method, carried) {
		t.Fatalf("the outlets skeleton's membersSettings no longer carries the registration as %q, which the copy cuts", carried)
	}

	got := (&authCopy{from: "members", pkg: "members", to: "members", makes: true}).method(method)
	want := strings.Replace(method, page+registration, "", 1)
	if got != want {
		t.Errorf("method() took out more or less than the page and the registration (-want +got):\n%s", cmp.Diff(want, got))
	}
}

// methodText is a method's text in a Go file, its doc comment included.
func methodText(t *testing.T, src, name string) string {
	t.Helper()

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "data.go", src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range file.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Name.Name == name {
			start := fd.Pos()
			if fd.Doc != nil {
				start = fd.Doc.Pos()
			}

			return src[fset.Position(start).Offset:fset.Position(fd.End()).Offset]
		}
	}
	t.Fatalf("no method %s", name)

	return ""
}

// TestAuthApply_settingsBesideADirectoryAuth holds the settings function impulse add auth
// copies for the new auth from an auth that signs in through a directory, in an
// application started with Directory roles: the copy carries nothing of the staff auth's
// registration, and the new auth's own registration joins it once, so the data level
// compiles whichever way the new auth signs in. The staff auth's function keeps its own.
func TestAuthApply_settingsBesideADirectoryAuth(t *testing.T) {
	t.Parallel()

	const base = "func (env *dataConfig) partnersSettings(collection access.PermissionCollection, signals partners.Signals, cookieKey string, sender mail.Sender) *partners.Settings {\n\treturn &partners.Settings{\n\t\tCollection:     collection,\n\t\tSignals:        signals,\n\t\tCookieKey:      cookieKey,\n\t\tSessionTimeout: env.SessionTimeout,\n\t\tMail:           sender,\n\t\tMailLoginURL:   env.PublicURL + \"/login\",\n"
	tests := []struct {
		name    string
		methods []authpkg.Method
		// want is the function's Settings literal after the elements every auth has.
		want string
	}{
		{
			name: "an auth whose people sign in with a password takes no registration",
			want: "\t}\n}\n",
		},
		{
			name:    "an auth with a registration of its own takes its own alone",
			methods: []authpkg.Method{{Kind: app.MethodGoogle, Name: "workspace", Authority: AuthorityApplication}},
			want:    "\t\tLoginURL:       \"/login\",\n\t\tWorkspace: partners.WorkspaceSettings{\n\t\t\tHostedDomain:           env.PartnersWorkspaceHostedDomain,\n\t\t\tAdministeredWorkspaces: env.PartnersWorkspaceAdministeredWorkspaces,\n\t\t\tClientID:               env.PartnersWorkspaceClientID,\n\t\t\tClientSecret:           env.PartnersWorkspaceClientSecret,\n\t\t\tRedirectURL:            env.PartnersWorkspaceRedirectURL,\n\t\t},\n\t}\n}\n",
		},
		{
			name:    "an auth with a registration named as the staff auth's takes its own once, with its own fields",
			methods: []authpkg.Method{{Kind: app.MethodGoogle, Name: "google", Authority: AuthorityApplication}},
			want:    "\t\tLoginURL:       \"/login\",\n\t\tGoogle: partners.GoogleSettings{\n\t\t\tHostedDomain:           env.PartnersGoogleHostedDomain,\n\t\t\tAdministeredWorkspaces: env.PartnersGoogleAdministeredWorkspaces,\n\t\t\tClientID:               env.PartnersGoogleClientID,\n\t\t\tClientSecret:           env.PartnersGoogleClientSecret,\n\t\t\tRedirectURL:            env.PartnersGoogleRedirectURL,\n\t\t},\n\t}\n}\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := directoryRoles(t)
			staffs := "\t\tLoginURL:       \"/login\",\n\t\tGoogle: staff.GoogleSettings{\n\t\t\tHostedDomain:           env.StaffGoogleHostedDomain,\n"
			if level := read(t, a, baseDataLevel); !strings.Contains(level, staffs) {
				t.Fatalf("the start's data level does not carry the staff auth's registration as %q:\n%s", staffs, level)
			}
			added(t, withDeskOutlet(t, a), &Auth{Name: "partners", Methods: tt.methods, Outlet: app.DefaultOutletName})

			level := read(t, a, baseDataLevel)
			if want := base + tt.want; !strings.Contains(level, want) {
				t.Errorf("%s does not hold the partners auth's settings as %q:\n%s", baseDataLevel, want, level)
			}
			if !strings.Contains(level, staffs) {
				t.Errorf("%s lost the staff auth's registration:\n%s", baseDataLevel, level)
			}
			wellFormed(t, a, baseDataLevel)
		})
	}
}

// TestAuthCopyWithoutMaker pins what the wiring of the auth a tenant is made through, as
// the tenanted skeleton's data level writes it, leaves behind when it is written for an
// auth that makes none: the settings method's parameter, the element of its Settings
// literal, and the construction's argument, and the paragraph of the method's doc comment
// that names it, with the comment lines after it. The Settings of an auth a tenant is not
// made through have no TenantMaker field, so wiring that kept any of them would not
// compile. Everything else stands as written.
func TestAuthCopyWithoutMaker(t *testing.T) {
	t.Parallel()

	sub, err := skeleton.FS("tenanted")
	if err != nil {
		t.Fatal(err)
	}
	data, err := fs.ReadFile(sub, "pkg/config/data.go")
	if err != nil {
		t.Fatal(err)
	}
	level := string(data)
	method := methodText(t, level, "staffSettings")
	for _, carried := range []string{
		"//\n// tenants is what makes a tenant from an accepted invitation",
		"sender mail.Sender, tenants identity.TenantMaker) *staff.Settings {",
		"\t\tTenantMaker:        tenants,\n",
	} {
		if !strings.Contains(method, carried) {
			t.Fatalf("the tenanted skeleton's staffSettings no longer carries the maker as %q, which the copy cuts", carried)
		}
	}
	copied := &authCopy{from: "staff", pkg: "staff", to: "staff"}
	got := copied.method(method)
	at := strings.Index(got, "func ")
	if at < 0 {
		t.Fatalf("method() = %q, want a method", got)
	}
	for _, left := range []string{"TenantMaker", "identity."} {
		if strings.Contains(got[at:], left) {
			t.Errorf("method() left %q behind:\n%s", left, got)
		}
	}
	paragraph := strings.Index(method, "//\n// tenants is what makes a tenant")
	if paragraph < 0 {
		t.Fatal("the tenanted skeleton's staffSettings comment no longer holds the maker's paragraph")
	}
	if want := method[:paragraph]; got[:at] != want {
		t.Errorf("method()'s doc comment is not the skeleton's up to the maker's paragraph (-want +got):\n%s", cmp.Diff(want, got[:at]))
	}
	if want := "func (env *dataConfig) staffSettings(collection access.PermissionCollection, signals staff.Signals, cookieKey string, sender mail.Sender) *staff.Settings {\n"; !strings.Contains(got, want) {
		t.Errorf("method() lacks %q:\n%s", want, got)
	}
	construction, receiver, ok := copied.construction("data.go", data)
	if !ok || receiver != "env" {
		t.Fatalf("construction() = %v, %q, want the staff auth's construction, its settings called on env", ok, receiver)
	}
	if want := "staffAuth, err := staff.New(ctx, db.SpannerClient, env.staffSettings(router.Collection(), liveService, cookieKey, sender))\nif err != nil {\n\treturn nil, errors.Wrap(err, \"staff.New()\")\n}"; construction != want {
		t.Errorf("construction() = %q, want %q", construction, want)
	}
}

// TestAuthApply_accessTablesAsTheStoreDeclares adds an auth beside one whose access
// migration carries a comment an author added: the new auth's access migration is the
// permission store's statements under its prefix, as the base renders it for an auth of
// that name, and carries nothing of the first auth's file.
func TestAuthApply_accessTablesAsTheStoreDeclares(t *testing.T) {
	t.Parallel()

	const comment = "-- The staff's roles are audited every quarter.\n"
	a := newBase(t, "staff")
	rewriteOnce(t, a, "schema/migrations/000002_StaffAccess.up.sql", "CREATE TABLE StaffRoles (", comment+"CREATE TABLE StaffRoles (")
	added(t, withDeskOutlet(t, a), &Auth{Name: "partners", Outlet: app.DefaultOutletName})

	written, err := filepath.Glob(a.Abs("schema/migrations/*_PartnersAccess.up.sql"))
	if err != nil || len(written) != 1 {
		t.Fatalf("the migrations named _PartnersAccess written: %v (%v), want one", written, err)
	}
	stem := strings.TrimSuffix(filepath.Base(written[0]), ".up.sql")
	want := newBase(t, "partners")
	for _, suffix := range []string{".up.sql", ".down.sql"} {
		got := read(t, a, "schema/migrations/"+stem+suffix)
		if diff := cmp.Diff(read(t, want, "schema/migrations/000002_PartnersAccess"+suffix), got); diff != "" {
			t.Errorf("%s%s mismatch (-want +got):\n%s", stem, suffix, diff)
		}
		if strings.Contains(got, "audited") {
			t.Errorf("%s%s carries the first auth's comment", stem, suffix)
		}
	}
}

// TestAuthApply_accessTablesBesideMembers adds an auth to the real base whose first auth
// is named members, a word inside a table name of its permission store: the access
// migration written for the new auth is the one the base carries for an auth of that
// name, since it holds no word of the auth but the table prefix.
func TestAuthApply_accessTablesBesideMembers(t *testing.T) {
	t.Parallel()

	a := newBase(t, "members")
	if _, err := (Outlet{Name: "partners", Prefix: "partners/api", Sessions: true, Auth: "members"}).Apply(t.Context(), a, &fakeExec{}); err != nil {
		t.Fatalf("Outlet.Apply() error = %v", err)
	}
	a = mustDiscover(t, a.Root)
	added(t, a, &Auth{Name: "partners", Outlet: "partners"})

	want := newBase(t, "partners")
	entries, err := os.ReadDir(a.Abs("schema/migrations"))
	if err != nil {
		t.Fatal(err)
	}
	var found int
	for _, e := range entries {
		stem, ok := strings.CutSuffix(e.Name(), "_PartnersAccess.up.sql")
		if !ok {
			continue
		}
		found++
		for _, suffix := range []string{".up.sql", ".down.sql"} {
			got := read(t, a, "schema/migrations/"+stem+"_PartnersAccess"+suffix)
			if diff := cmp.Diff(read(t, want, "schema/migrations/000002_PartnersAccess"+suffix), got); diff != "" {
				t.Errorf("%s_PartnersAccess%s mismatch (-want +got):\n%s", stem, suffix, diff)
			}
		}
	}
	if found != 1 {
		t.Errorf("%d migrations named _PartnersAccess written, want 1", found)
	}
}
