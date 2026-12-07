package check

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/impulseframework/impulse/app"
)

// staffAuth is a minimal auth package: it embeds its role file, hands it to the
// permission engine itself, and tells its Auth who holds the Super Administrator role by
// that engine.
const staffAuth = `package staff

import (
	"context"
	_ "embed"

	cloudspanner "cloud.google.com/go/spanner"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/resource"
	"github.com/impulseframework/impulse/session"
	"github.com/impulseframework/impulse/session/sessionstorage"
	"github.com/impulseframework/impulse/session/signin"
)

const (
	Name        = "staff"
	TablePrefix = "Staff"
)

//go:embed roles.json
var roleFile access.RoleFile

// Roles is the release's default roles for the staff auth.
func Roles() access.RoleFile { return roleFile }

type Session = session.Auth[session.NoCustomData, session.NoCustomData, *cloudspanner.ReadWriteTransaction]

type Auth struct {
	session *Session
}

func New(ctx context.Context, db *cloudspanner.Client, key string, collection access.PermissionCollection, mail session.MailSettings) (*Auth, error) {
	engine, err := access.New(nil, collection, access.WithDefaultRoles(Roles(), Name))
	if err != nil {
		return nil, err
	}
	s, err := session.NewAuth[session.NoCustomData, session.NoCustomData](sessionstorage.NewSpannerAuth(db), key, session.SuperAdministratorsBy(signin.SuperAdministrators(resource.SignInRoles(engine.UserManager()))), mail,
		session.WithSessionTableName(TablePrefix+"Sessions"), session.WithUserTableName(TablePrefix+"SessionUsers"))
	if err != nil {
		return nil, err
	}
	session.PasswordSignIn(s)

	return &Auth{session: s}, nil
}

func (a *Auth) Session() *Session { return a.session }
`

// staffSuperAdministrators is what the staff auth's Auth is told about its super
// administrators: the check over the engine the package opens, as add auth writes it.
const staffSuperAdministrators = "session.SuperAdministratorsBy(signin.SuperAdministrators(resource.SignInRoles(engine.UserManager())))"

// The staff auth package in other shapes: handing its role file to nobody (it opens no
// engine, so its Auth is told of no super administrators), exporting no Roles(), and
// reading its role file without embedding it.
var (
	staffAuthUnhanded = strings.Replace(strings.Replace(staffAuth, "\tengine, err := access.New(nil, collection, access.WithDefaultRoles(Roles(), Name))\n\tif err != nil {\n\t\treturn nil, err\n\t}\n", "", 1),
		staffSuperAdministrators, "session.NoSuperAdministrators()", 1)
	staffAuthNoRoles = strings.Replace(staffAuthUnhanded, "//go:embed roles.json\nvar roleFile access.RoleFile\n\n// Roles is the release's default roles for the staff auth.\nfunc Roles() access.RoleFile { return roleFile }\n\n", "", 1)
	staffAuthNoEmbed = strings.Replace(staffAuth, "//go:embed roles.json\nvar roleFile access.RoleFile\n", "var roleFile access.RoleFile\n", 1)
)

const (
	staffConfig = `package config

import (
	"context"

	"example.com/harbor/pkg/auth/staff"
	"example.com/harbor/pkg/router"
)

type DataConfiguration struct {
	staff *staff.Auth
}

func New(ctx context.Context) (*DataConfiguration, error) {
	s, err := staff.New(ctx, nil, "", router.Collection())
	if err != nil {
		return nil, err
	}

	return &DataConfiguration{staff: s}, nil
}

func (c *DataConfiguration) Staff() *staff.Auth { return c.staff }
`
	// staffConfigHanding is a data level handing the staff auth's role file to the engine
	// itself, for an auth package that does not.
	staffConfigHanding = `package config

import (
	"context"

	"github.com/impulseframework/impulse/access"

	"example.com/harbor/pkg/auth/staff"
	"example.com/harbor/pkg/router"
)

type DataConfiguration struct {
	staff *staff.Auth
}

func New(ctx context.Context) (*DataConfiguration, error) {
	if _, err := access.New(nil, router.Collection(), access.WithDefaultRoles(staff.Roles(), staff.Name)); err != nil {
		return nil, err
	}
	s, err := staff.New(ctx, nil, "", router.Collection())
	if err != nil {
		return nil, err
	}

	return &DataConfiguration{staff: s}, nil
}

func (c *DataConfiguration) Staff() *staff.Auth { return c.staff }
`
	// staffDeploy is the deploy package's policy check over an auth's engine.
	staffDeploy = `package deploy

import (
	"context"
	"fmt"

	"github.com/impulseframework/impulse/access"
)

func CheckRoles(ctx context.Context, client *access.Client, name string) error {
	warnings, err := client.CheckPolicy(ctx)
	if err != nil {
		return err
	}
	for _, w := range warnings {
		fmt.Printf("Warning: %s\n", w)
	}

	return nil
}
`
	staffBootstrap = `package main

import (
	"context"

	"github.com/impulseframework/impulse/access"

	"example.com/harbor/pkg/auth/staff"
	"example.com/harbor/pkg/deploy"
)

func run(ctx context.Context, client *access.Client) error {
	return deploy.CheckRoles(ctx, client, staff.Name)
}
`
	staffApp = `package app

import "example.com/harbor/pkg/auth/staff"

type Configurer interface {
	Staff() *staff.Auth
}
`
	rolesJSON = "{\"auth\": \"staff\", \"roles\": {\"global\": [], \"domain\": []}}\n"
	// membersRolesJSON is the members auth's empty role file.
	membersRolesJSON = "{\"auth\": \"members\", \"roles\": {\"global\": [], \"domain\": []}}\n"
	// rolesValidation is the roles validation test with the staff row: it parses the
	// staff auth's role file and runs access.ValidateRoles over the collection.
	rolesValidation = `package deploy_test

import (
	"testing"

	"github.com/impulseframework/impulse/access"

	"example.com/harbor/pkg/auth/staff"
)

func TestRoles(t *testing.T) {
	roles, err := staff.Roles().Parse()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := access.ValidateRoles(nil, roles, staff.Name); err != nil {
		t.Fatal(err)
	}
}
`
	// noValidation is a test that calls access.ValidateRoles for some other role file.
	noValidation = `package deploy_test

import (
	"testing"

	"github.com/impulseframework/impulse/access"
)

func TestRoles(t *testing.T) {
	if _, err := access.ValidateRoles(nil, nil, "staff"); err != nil {
		t.Fatal(err)
	}
}
`
)

// membersAuth is a directory auth package with the role-synchronization slot left to
// fill in.
const membersAuth = `package members

import (
	"context"
	_ "embed"

	cloudspanner "cloud.google.com/go/spanner"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/resource"
	"github.com/impulseframework/impulse/session"
	"github.com/impulseframework/impulse/session/azure"
	"github.com/impulseframework/impulse/session/sessionstorage"
	"github.com/impulseframework/impulse/session/signin"
)

const (
	Name        = "members"
	TablePrefix = "Members"
)

//go:embed roles.json
var roleFile access.RoleFile

func Roles() access.RoleFile { return roleFile }

type Session = session.Auth[session.NoCustomData, session.NoCustomData, *cloudspanner.ReadWriteTransaction]

type Auth struct {
	session *Session
}

func New(ctx context.Context, db *cloudspanner.Client, key string, collection access.PermissionCollection, mail session.MailSettings) (*Auth, error) {
	engine, err := access.New(nil, collection, access.WithDefaultRoles(Roles(), Name))
	if err != nil {
		return nil, err
	}
	s, err := session.NewAuth[session.NoCustomData, session.NoCustomData](sessionstorage.NewSpannerAuth(db), key, session.SuperAdministratorsBy(signin.SuperAdministrators(resource.SignInRoles(engine.UserManager()))), mail,
		session.WithSessionTableName(TablePrefix+"Sessions"), session.WithUserTableName(TablePrefix+"SessionUsers"))
	if err != nil {
		return nil, err
	}
	if _, err := azure.SignIn(s, "directory", nil, &azure.Config{Tenants: azure.Tenant(""), RoleSync: %s}); err != nil {
		return nil, err
	}

	return &Auth{session: s}, nil
}

func (a *Auth) Session() *Session { return a.session }
`

// membersAuthBeside is membersAuth with the password method registered beside the
// directory's registration.
const membersAuthBeside = `package members

import (
	"context"
	_ "embed"

	cloudspanner "cloud.google.com/go/spanner"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/resource"
	"github.com/impulseframework/impulse/session"
	"github.com/impulseframework/impulse/session/azure"
	"github.com/impulseframework/impulse/session/sessionstorage"
	"github.com/impulseframework/impulse/session/signin"
)

const (
	Name        = "members"
	TablePrefix = "Members"
)

//go:embed roles.json
var roleFile access.RoleFile

func Roles() access.RoleFile { return roleFile }

type Session = session.Auth[session.NoCustomData, session.NoCustomData, *cloudspanner.ReadWriteTransaction]

type Auth struct {
	session *Session
}

func New(ctx context.Context, db *cloudspanner.Client, key string, collection access.PermissionCollection, mail session.MailSettings) (*Auth, error) {
	engine, err := access.New(nil, collection, access.WithDefaultRoles(Roles(), Name))
	if err != nil {
		return nil, err
	}
	s, err := session.NewAuth[session.NoCustomData, session.NoCustomData](sessionstorage.NewSpannerAuth(db), key, session.SuperAdministratorsBy(signin.SuperAdministrators(resource.SignInRoles(engine.UserManager()))), mail,
		session.WithSessionTableName(TablePrefix+"Sessions"), session.WithUserTableName(TablePrefix+"SessionUsers"))
	if err != nil {
		return nil, err
	}
	session.PasswordSignIn(s)
	if _, err := azure.SignIn(s, "directory", nil, &azure.Config{Tenants: azure.Tenant(""), RoleSync: %s}); err != nil {
		return nil, err
	}

	return &Auth{session: s}, nil
}

func (a *Auth) Session() *Session { return a.session }
`

const (
	membersConfig = `package config

import (
	"context"

	"example.com/harbor/pkg/auth/members"
	"example.com/harbor/pkg/router"
)

type DataConfiguration struct {
	members *members.Auth
}

func New(ctx context.Context) (*DataConfiguration, error) {
	m, err := members.New(ctx, nil, "", router.Collection())
	if err != nil {
		return nil, err
	}

	return &DataConfiguration{members: m}, nil
}

func (c *DataConfiguration) Members() *members.Auth { return c.members }
`
	// membersBootstrap checks the members roles and assigns a development member.
	membersBootstrap = `package main

import (
	"context"

	"example.com/harbor/pkg/auth/members"
	"example.com/harbor/pkg/config"
	"example.com/harbor/pkg/deploy"
)

func run(ctx context.Context, data *config.DataConfiguration) error {
	if err := deploy.CheckRoles(ctx, data.Members().Access(), members.Name); err != nil {
		return err
	}

	return data.Members().Access().UserManager().AddUserRoles(ctx, nil, "client", "TenantAdministrator")
}
`
	// membersLibraryBootstrap is the development bootstrap of the deployment library,
	// whose members list gives the identities file's roles through the members store.
	membersLibraryBootstrap = `package main

import (
	"example.com/harbor/pkg/config"
	"example.com/harbor/pkg/deploy"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/deployment"
)

func main() {
	deployment.BootstrapMain(&deployment.Bootstrap[*config.DataConfiguration]{
		Command: deploy.Command(),
		Logins: []deployment.Logins[*config.DataConfiguration]{
			{
				Key: "members",
				Roles: func(data *config.DataConfiguration) access.UserManager {
					return data.Members().Access().UserManager()
				},
			},
		},
	})
}
`
	membersApp = `package app

import "example.com/harbor/pkg/auth/members"

type Configurer interface {
	Members() *members.Auth
}
`
	// membersValidation is the roles validation test with the members row.
	membersValidation = `package deploy_test

import (
	"testing"

	"github.com/impulseframework/impulse/access"

	"example.com/harbor/pkg/auth/members"
)

func TestRoles(t *testing.T) {
	roles, err := members.Roles().Parse()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := access.ValidateRoles(nil, roles, members.Name); err != nil {
		t.Fatal(err)
	}
}
`
)

// handedUnderNameText is the finding for the staff auth's role file handed over by its
// own package, among the options of the engine it opens, at line of
// pkg/auth/staff/staff.go, under text: anything but a package's Name.
func handedUnderNameText(line int, text string) string {
	return fmt.Sprintf("pkg/auth/staff: pkg/auth/staff/staff.go:%d hands Roles() to access.WithDefaultRoles under %s, and impulse check takes only the package's own Name there; a role file is held to the auth it is handed over for, so hand the staff auth's file over under its own name: access.WithDefaultRoles(Roles(), Name)", line, text)
}

// handedNoRolesCall is the finding for a role file handed to access.WithDefaultRoles at
// line of pkg/config/data.go as anything but an auth package's own Roles() call.
func handedNoRolesCall(line int) string {
	return fmt.Sprintf("pkg/config/data.go:%d hands access.WithDefaultRoles a role file that is not an auth package's own Roles() call, so impulse check cannot tell whose roles it holds; a role file is held to the auth it is handed over for, so hand each auth's file over in the auth's own package, as the package gives it and under its own name: access.WithDefaultRoles(Roles(), Name)", line)
}

// handedOutside is the finding for an auth's role file handed over at file:line, outside
// the auth's own package.
func handedOutside(auth, file string, line int) string {
	return fmt.Sprintf("pkg/auth/%s: %s:%d hands %s.Roles() to access.WithDefaultRoles outside the %s auth's own package, where nothing ties the call to the engine it opens; an auth's role file is handed over in the auth's own package, among the options of the access.New call that opens its engine, so no other auth's engine can be given it: write access.WithDefaultRoles(Roles(), Name) there and take this call out", auth, file, line, auth, auth)
}

// staffHanding is the staff auth package with its engine's role file option written as
// handOver, and with lead written at the start of New.
func staffHanding(lead, handOver string) string {
	return strings.Replace(staffAuth, "\tengine, err := access.New(nil, collection, access.WithDefaultRoles(Roles(), Name))\n", lead+"\tengine, err := access.New(nil, collection, "+handOver+")\n", 1)
}

// staffNamed is the staff auth package with its Name declared as decl, and its
// TablePrefix in a declaration of its own.
func staffNamed(decl string) string {
	return strings.Replace(staffAuth, "const (\n\tName        = \"staff\"\n\tTablePrefix = \"Staff\"\n)\n", decl+"\n\nconst TablePrefix = \"Staff\"\n", 1)
}

// staffNameNotWritten is the finding for a staff auth package that hands its role file
// over and declares no constant Name written out as a string.
const staffNameNotWritten = `pkg/auth/staff: the package declares no constant Name written out as a string; it is the name the staff auth's role file is handed over under, and impulse check reads it where it is declared, so declare it: const Name = "staff"`

// staffImportingMembers is the staff auth package importing the members auth's package.
func staffImportingMembers(auth string) string {
	return strings.Replace(auth, "\t\"github.com/impulseframework/impulse/session/signin\"\n", "\t\"github.com/impulseframework/impulse/session/signin\"\n\n\t\"example.com/harbor/pkg/auth/members\"\n", 1)
}

func TestAuthsWired(t *testing.T) {
	t.Parallel()

	wired := map[string]string{
		"pkg/auth/staff/staff.go":   staffAuth,
		"pkg/auth/staff/roles.json": rolesJSON,
		"pkg/config/data.go":        staffConfig,
		"pkg/deploy/deploy.go":      staffDeploy,
		"cmd/bootstrap/main.go":     staffBootstrap,
		"app/app.go":                staffApp,
		"pkg/deploy/deploy_test.go": rolesValidation,
	}
	without := func(keys ...string) map[string]string {
		files := map[string]string{}
		for k, v := range wired {
			files[k] = v
		}
		for _, k := range keys {
			delete(files, k)
		}

		return files
	}
	with := func(files map[string]string, k, v string) map[string]string {
		files[k] = v

		return files
	}
	const noValidationTest = "pkg/auth/staff: no test validates the staff auth's role file (access.ValidateRoles over the collection, parsing staff.Roles()), so a warning the deploy prints is accepted nowhere in code; add the staff row to pkg/deploy/deploy_test.go with its expected warnings empty"

	tests := []struct {
		name        string
		files       map[string]string
		wantStatus  Status
		wantSummary string
		wantDetails []string
	}{
		{
			name: "wired", files: wired,
			wantStatus: Pass, wantSummary: "1 auth(s) constructed, roles handed to the engine, and bound: staff",
		},
		{
			name: "never constructed, never bound", files: without("pkg/config/data.go", "app/app.go"),
			wantStatus: Fail, wantSummary: "2 auth wiring problem(s)",
			wantDetails: []string{
				"pkg/auth/staff: nothing outside tests calls staff.New; the staff auth is never constructed",
				`pkg/auth/staff: no outlet declares Auth("example.com/harbor/pkg/auth/staff", ...) and no surface takes *staff.Auth; nothing binds to the staff auth, so its people can sign in nowhere`,
			},
		},
		{
			name: "the role file has no validation test", files: without("pkg/deploy/deploy_test.go"),
			wantStatus: Warn, wantSummary: "1 auth(s) constructed, roles handed to the engine, and bound: staff; 1 role file(s) without a validation test",
			wantDetails: []string{noValidationTest},
		},
		{
			name: "a validation test that parses another role file", files: with(without(), "pkg/deploy/deploy_test.go", noValidation),
			wantStatus: Warn, wantSummary: "1 auth(s) constructed, roles handed to the engine, and bound: staff; 1 role file(s) without a validation test",
			wantDetails: []string{noValidationTest},
		},
		{
			name: "the validation test is named after the package checking the policy", files: with(without("pkg/deploy/deploy.go", "pkg/deploy/deploy_test.go"), "pkg/release/release.go", staffDeploy),
			wantStatus: Warn, wantSummary: "1 auth(s) constructed, roles handed to the engine, and bound: staff; 1 role file(s) without a validation test",
			wantDetails: []string{strings.Replace(noValidationTest, "pkg/deploy/deploy_test.go", "pkg/release/release_test.go", 1)},
		},
		{
			name: "a wiring failure lists the missing validation test beneath it", files: without("pkg/deploy/deploy_test.go", "pkg/auth/staff/roles.json"),
			wantStatus: Fail, wantSummary: "1 auth wiring problem(s)",
			wantDetails: []string{
				"pkg/auth/staff: pkg/auth/staff/roles.json does not exist; the staff auth embeds its role file from there",
				noValidationTest,
			},
		},
		{
			name: "the role file never reaches the engine", files: with(without(), "pkg/auth/staff/staff.go", staffAuthUnhanded),
			wantStatus: Fail, wantSummary: "1 auth wiring problem(s)",
			wantDetails: []string{"pkg/auth/staff: nothing outside tests hands staff.Roles() to access.WithDefaultRoles; the staff auth's default roles never reach its permission engine"},
		},
		{
			name: "the role file handed over by the data level", files: with(with(without(), "pkg/auth/staff/staff.go", staffAuthUnhanded), "pkg/config/data.go", staffConfigHanding),
			wantStatus: Fail, wantSummary: "1 auth wiring problem(s)",
			wantDetails: []string{handedOutside("staff", "pkg/config/data.go", 17)},
		},
		{
			name: "an auth's engine handed another auth's role file beside its own",
			files: with(with(with(without(), "pkg/auth/members/members.go", fmt.Sprintf(membersAuth, "signin.DisableRoleSync()")), "pkg/auth/members/roles.json", membersRolesJSON),
				"pkg/auth/staff/staff.go", staffImportingMembers(staffHanding("", "access.WithDefaultRoles(Roles(), Name), access.WithDefaultRoles(members.Roles(), members.Name)"))),
			wantStatus: Fail, wantSummary: "6 auth wiring problem(s)",
			wantDetails: []string{
				"pkg/auth/members: nothing outside tests calls members.New; the members auth is never constructed",
				handedOutside("members", "pkg/auth/staff/staff.go", 35),
				`pkg/auth/members: no outlet declares Auth("example.com/harbor/pkg/auth/members", ...) and no surface takes *members.Auth; nothing binds to the members auth, so its people can sign in nowhere`,
				"pkg/auth/members, pkg/auth/staff: both issue their XSRF token in the cookie XSRF-TOKEN, so a login to one overwrites the other's token in the browser; name each auth's cookie (session.WithXSRFCookieName) and the same name in the web app that binds to it (withXsrfConfiguration)",
				"pkg/auth/members, pkg/auth/staff: both remember a browser in the cookie auth-trusted, so a browser one auth remembers after a sign-in code forgets the other's remembered browsers; name each auth's cookie (session.WithTrustedDeviceCookieName, the skeletons' <name>-trusted)",
				"pkg/auth/members, pkg/auth/staff: both ride their sessions in the cookie auth, so a login to one ends the other's session in the browser; name each auth's cookie (session.WithCookieName)",
				"pkg/auth/members: no test validates the members auth's role file (access.ValidateRoles over the collection, parsing members.Roles()), so a warning the deploy prints is accepted nowhere in code; add the members row to pkg/deploy/deploy_test.go with its expected warnings empty",
			},
		},
		{
			name: "an auth's engine handed another auth's role file beside its own, with a comment before each option's parenthesis",
			files: with(with(with(without(), "pkg/auth/members/members.go", fmt.Sprintf(membersAuth, "signin.DisableRoleSync()")), "pkg/auth/members/roles.json", membersRolesJSON),
				"pkg/auth/staff/staff.go", staffImportingMembers(staffHanding("", "access.WithDefaultRoles /* its own */ (Roles(), Name), access.WithDefaultRoles /* the roles */ (members.Roles(), members.Name)"))),
			wantStatus: Fail, wantSummary: "6 auth wiring problem(s)",
			wantDetails: []string{
				"pkg/auth/members: nothing outside tests calls members.New; the members auth is never constructed",
				handedOutside("members", "pkg/auth/staff/staff.go", 35),
				`pkg/auth/members: no outlet declares Auth("example.com/harbor/pkg/auth/members", ...) and no surface takes *members.Auth; nothing binds to the members auth, so its people can sign in nowhere`,
				"pkg/auth/members, pkg/auth/staff: both issue their XSRF token in the cookie XSRF-TOKEN, so a login to one overwrites the other's token in the browser; name each auth's cookie (session.WithXSRFCookieName) and the same name in the web app that binds to it (withXsrfConfiguration)",
				"pkg/auth/members, pkg/auth/staff: both remember a browser in the cookie auth-trusted, so a browser one auth remembers after a sign-in code forgets the other's remembered browsers; name each auth's cookie (session.WithTrustedDeviceCookieName, the skeletons' <name>-trusted)",
				"pkg/auth/members, pkg/auth/staff: both ride their sessions in the cookie auth, so a login to one ends the other's session in the browser; name each auth's cookie (session.WithCookieName)",
				"pkg/auth/members: no test validates the members auth's role file (access.ValidateRoles over the collection, parsing members.Roles()), so a warning the deploy prints is accepted nowhere in code; add the members row to pkg/deploy/deploy_test.go with its expected warnings empty",
			},
		},
		{
			name:       "the package's Name is another auth's",
			files:      with(without(), "pkg/auth/staff/staff.go", staffNamed(`const Name = "members"`)),
			wantStatus: Fail, wantSummary: "1 auth wiring problem(s)",
			wantDetails: []string{`pkg/auth/staff: the package's Name is "members", and the package is the staff auth; a role file handed over under another auth's name is held to that auth's subject sets, so write Name = "staff", the directory's name, which generation knows the auth by, or rename the directory`},
		},
		{
			name:       "the package's Name is a variable",
			files:      with(without(), "pkg/auth/staff/staff.go", staffNamed(`var Name = "staff"`)),
			wantStatus: Fail, wantSummary: "1 auth wiring problem(s)",
			wantDetails: []string{staffNameNotWritten},
		},
		{
			name:       "the package's Name is a sum",
			files:      with(without(), "pkg/auth/staff/staff.go", staffNamed(`const Name = "st" + "aff"`)),
			wantStatus: Fail, wantSummary: "1 auth wiring problem(s)",
			wantDetails: []string{staffNameNotWritten},
		},
		{
			name:       "the package's Name is a typed constant of the directory's name",
			files:      with(without(), "pkg/auth/staff/staff.go", staffNamed(`const Name string = "staff"`)),
			wantStatus: Pass, wantSummary: "1 auth(s) constructed, roles handed to the engine, and bound: staff",
		},
		{
			name:       "a package that hands no role file over and declares no Name",
			files:      with(without(), "pkg/auth/staff/staff.go", strings.Replace(staffAuthUnhanded, "\tName        = \"staff\"\n", "", 1)),
			wantStatus: Fail, wantSummary: "1 auth wiring problem(s)",
			wantDetails: []string{"pkg/auth/staff: nothing outside tests hands staff.Roles() to access.WithDefaultRoles; the staff auth's default roles never reach its permission engine"},
		},
		{
			name:       "the role file handed over in the auth's package, outside the access.New call",
			files:      with(without(), "pkg/auth/staff/staff.go", staffHanding("\toption := access.WithDefaultRoles(Roles(), Name)\n", "option")),
			wantStatus: Fail, wantSummary: "1 auth wiring problem(s)",
			wantDetails: []string{"pkg/auth/staff: pkg/auth/staff/staff.go:33 hands Roles() to access.WithDefaultRoles outside an access.New call, so impulse check cannot tell which engine is given the staff auth's role file; write the option among the arguments of the access.New call that opens the auth's engine: access.New(store, collection, access.WithDefaultRoles(Roles(), Name))"},
		},
		{
			name:       "the role file handed over under a Name the function declares for itself",
			files:      with(without(), "pkg/auth/staff/staff.go", staffHanding("\tName := TablePrefix\n", "access.WithDefaultRoles(Roles(), Name)")),
			wantStatus: Fail, wantSummary: "1 auth wiring problem(s)",
			wantDetails: []string{"pkg/auth/staff: pkg/auth/staff/staff.go:34 hands Roles() to access.WithDefaultRoles under a Name the function declares for itself, which hides the package's own; rename the function's, and hand the staff auth's file over under the package's: access.WithDefaultRoles(Roles(), Name)"},
		},
		{
			name:       "the role file handed over under another package's name",
			files:      with(without(), "pkg/auth/staff/staff.go", staffImportingMembers(staffHanding("", "access.WithDefaultRoles(Roles(), members.Name)"))),
			wantStatus: Fail, wantSummary: "1 auth wiring problem(s)",
			wantDetails: []string{"pkg/auth/staff: pkg/auth/staff/staff.go:35 hands Roles() to access.WithDefaultRoles under members.Name; a role file is held to the auth it is handed over for, so hand the staff auth's file over under its own name: access.WithDefaultRoles(Roles(), Name)"},
		},
		{
			name:       "the role file handed over under the auth's name written out",
			files:      with(without(), "pkg/auth/staff/staff.go", staffHanding("", `access.WithDefaultRoles(Roles(), "staff")`)),
			wantStatus: Fail, wantSummary: "1 auth wiring problem(s)",
			wantDetails: []string{handedUnderNameText(33, `"staff"`)},
		},
		{
			name:       "the role file handed over under no name",
			files:      with(without(), "pkg/auth/staff/staff.go", staffHanding("", `access.WithDefaultRoles(Roles(), "")`)),
			wantStatus: Fail, wantSummary: "1 auth wiring problem(s)",
			wantDetails: []string{handedUnderNameText(33, `""`)},
		},
		{
			name:       "the role file handed over under a variable that holds the package's Name",
			files:      with(without(), "pkg/auth/staff/staff.go", staffHanding("\tname := Name\n", "access.WithDefaultRoles(Roles(), name)")),
			wantStatus: Fail, wantSummary: "1 auth wiring problem(s)",
			wantDetails: []string{handedUnderNameText(34, "name")},
		},
		{
			name: "beside the auth package's own call, a role file handed over in a variable that holds the package's Roles()",
			files: with(without(), "pkg/config/data.go",
				strings.Replace(strings.Replace(staffConfigHanding, "staff.Roles(), staff.Name", "roles, staff.Name", 1),
					"func New(ctx context.Context) (*DataConfiguration, error) {\n", "func New(ctx context.Context) (*DataConfiguration, error) {\n\troles := staff.Roles()\n", 1)),
			wantStatus: Fail, wantSummary: "1 auth wiring problem(s)",
			wantDetails: []string{handedNoRolesCall(18)},
		},
		{
			name: "beside the auth package's own call, a wrapper that takes the role file and the name as parameters",
			files: with(without(), "pkg/config/data.go",
				strings.Replace(staffConfigHanding, "access.New(nil, router.Collection(), access.WithDefaultRoles(staff.Roles(), staff.Name))", "engine(router.Collection(), staff.Roles(), staff.Name)", 1)+
					"\nfunc engine(collection access.PermissionCollection, roles access.RoleFile, name string) (*access.Client, error) {\n\treturn access.New(nil, collection, access.WithDefaultRoles(roles, name))\n}\n"),
			wantStatus: Fail, wantSummary: "1 auth wiring problem(s)",
			wantDetails: []string{handedNoRolesCall(31)},
		},
		{
			name: "the package exports no Roles()", files: with(without(), "pkg/auth/staff/staff.go", staffAuthNoRoles),
			wantStatus: Fail, wantSummary: "1 auth wiring problem(s)",
			wantDetails: []string{"pkg/auth/staff: the package exports no Roles(); the staff auth's role file reaches the permission engine as staff.Roles() handed to access.WithDefaultRoles"},
		},
		{
			name: "the role file is not embedded", files: with(without(), "pkg/auth/staff/staff.go", staffAuthNoEmbed),
			wantStatus: Fail, wantSummary: "1 auth wiring problem(s)",
			wantDetails: []string{"pkg/auth/staff: no //go:embed roles.json directive in the package; the staff auth's role file does not travel with the release"},
		},
		{
			name: "the role file is missing", files: without("pkg/auth/staff/roles.json"),
			wantStatus: Fail, wantSummary: "1 auth wiring problem(s)",
			wantDetails: []string{"pkg/auth/staff: pkg/auth/staff/roles.json does not exist; the staff auth embeds its role file from there"},
		},
		{
			name: "an application-run directory auth assigns roles in the bootstrap",
			files: map[string]string{
				"pkg/auth/members/members.go": fmt.Sprintf(membersAuth, "signin.DisableRoleSync()"),
				"pkg/auth/members/roles.json": membersRolesJSON,
				"pkg/config/data.go":          membersConfig,
				"pkg/deploy/deploy.go":        staffDeploy,
				"cmd/bootstrap/main.go":       membersBootstrap,
				"app/app.go":                  membersApp,
				"pkg/deploy/deploy_test.go":   membersValidation,
			},
			wantStatus: Pass, wantSummary: "1 auth(s) constructed, roles handed to the engine, and bound: members",
		},
		{
			name: "a directory-run auth with a role writer in the bootstrap",
			files: map[string]string{
				"pkg/auth/members/members.go": fmt.Sprintf(membersAuth, "signin.RoleSync(nil)"),
				"pkg/auth/members/roles.json": membersRolesJSON,
				"pkg/config/data.go":          membersConfig,
				"pkg/deploy/deploy.go":        staffDeploy,
				"cmd/bootstrap/main.go":       membersBootstrap,
				"app/app.go":                  membersApp,
				"pkg/deploy/deploy_test.go":   membersValidation,
			},
			wantStatus: Fail, wantSummary: "1 auth wiring problem(s)",
			wantDetails: []string{"cmd/bootstrap/main.go:16: the members auth's directory method hands role membership to the directory (RoleSync), but this assigns roles in its store; the directory removes them at the next sign-in. Assign the roles in the directory, or hand membership to the application (DisableRoleSync)"},
		},
		{
			name: "a directory-run auth whose roles the library's bootstrap gives",
			files: map[string]string{
				"pkg/auth/members/members.go": fmt.Sprintf(membersAuth, "signin.RoleSync(nil)"),
				"pkg/auth/members/roles.json": membersRolesJSON,
				"pkg/config/data.go":          membersConfig,
				"pkg/deploy/deploy.go":        staffDeploy,
				"cmd/bootstrap/main.go":       membersLibraryBootstrap,
				"app/app.go":                  membersApp,
				"pkg/deploy/deploy_test.go":   membersValidation,
			},
			wantStatus: Fail, wantSummary: "1 auth wiring problem(s)",
			wantDetails: []string{"cmd/bootstrap/main.go:16: the members auth's directory method hands role membership to the directory (RoleSync), but this assigns roles in its store; the directory removes them at the next sign-in. Assign the roles in the directory, or hand membership to the application (DisableRoleSync)"},
		},
		{
			name:       "two auths leave their cookies at the library defaults",
			files:      with(with(without(), "pkg/auth/members/members.go", fmt.Sprintf(membersAuth, "signin.DisableRoleSync()")), "pkg/auth/members/roles.json", membersRolesJSON),
			wantStatus: Fail, wantSummary: "5 auth wiring problem(s)",
			wantDetails: []string{
				"pkg/auth/members: nothing outside tests calls members.New; the members auth is never constructed",
				`pkg/auth/members: no outlet declares Auth("example.com/harbor/pkg/auth/members", ...) and no surface takes *members.Auth; nothing binds to the members auth, so its people can sign in nowhere`,
				"pkg/auth/members, pkg/auth/staff: both issue their XSRF token in the cookie XSRF-TOKEN, so a login to one overwrites the other's token in the browser; name each auth's cookie (session.WithXSRFCookieName) and the same name in the web app that binds to it (withXsrfConfiguration)",
				"pkg/auth/members, pkg/auth/staff: both remember a browser in the cookie auth-trusted, so a browser one auth remembers after a sign-in code forgets the other's remembered browsers; name each auth's cookie (session.WithTrustedDeviceCookieName, the skeletons' <name>-trusted)",
				"pkg/auth/members, pkg/auth/staff: both ride their sessions in the cookie auth, so a login to one ends the other's session in the browser; name each auth's cookie (session.WithCookieName)",
				"pkg/auth/members: no test validates the members auth's role file (access.ValidateRoles over the collection, parsing members.Roles()), so a warning the deploy prints is accepted nowhere in code; add the members row to pkg/deploy/deploy_test.go with its expected warnings empty",
			},
		},
		{
			name: "bound by the program's Auth declaration under the generated router",
			files: with(without("app/app.go"), "cmd/generate/main.go", program("pkg/resources",
				`generation.GenerateHandlers("app"),`,
				`generation.GenerateRouter(),`,
				`generation.GenerateRoutes("pkg/router", "api", generation.Auth("example.com/harbor/pkg/auth/staff", generation.PasswordMethod()), generation.WebApp("/")),`,
			)),
			wantStatus: Pass, wantSummary: "1 auth(s) constructed, roles handed to the engine, and bound: staff",
		},
		{
			name: "the program declares a method the package does not register",
			files: with(without(), "cmd/generate/main.go", program("pkg/resources",
				`generation.GenerateHandlers("app"),`,
				`generation.GenerateRouter(),`,
				`generation.GenerateRoutes("pkg/router", "api", generation.Auth("example.com/harbor/pkg/auth/staff", generation.AzureMethod("directory"))),`,
			)),
			wantStatus: Fail, wantSummary: "2 auth wiring problem(s)",
			wantDetails: []string{
				"cmd/generate/main.go:15: outlet default declares the azure method directory on the staff auth, but pkg/auth/staff registers no such method; the generated router would mount routes to handlers the App cannot supply (register it, or drop the declaration)",
				"pkg/auth/staff/staff.go:42: the staff auth registers the password method password, but outlet default (cmd/generate/main.go:15) does not declare it, so its login route is mounted nowhere; declare generation.PasswordMethod() on the outlet's Auth option",
			},
		},
		{
			name: "an identity provider declared and registered with its client secret",
			files: with(with(without(), "pkg/auth/staff/okta.go", staffIdentityProvider("ClientID: settings.Okta.ClientID, ClientSecret: settings.Okta.ClientSecret")), "cmd/generate/main.go", program("pkg/resources",
				`generation.GenerateHandlers("app"),`,
				`generation.GenerateRouter(),`,
				`generation.GenerateRoutes("pkg/router", "api", generation.Auth("example.com/harbor/pkg/auth/staff", generation.PasswordMethod(), generation.OIDCMethod("okta"))),`,
			)),
			wantStatus: Pass, wantSummary: "1 auth(s) constructed, roles handed to the engine, and bound: staff",
		},
		{
			name: "an identity provider declared, registered without a client secret, which is the persona method's shape",
			files: with(with(without(), "pkg/auth/staff/okta.go", staffIdentityProvider("ClientID: settings.Okta.ClientID")), "cmd/generate/main.go", program("pkg/resources",
				`generation.GenerateHandlers("app"),`,
				`generation.GenerateRouter(),`,
				`generation.GenerateRoutes("pkg/router", "api", generation.Auth("example.com/harbor/pkg/auth/staff", generation.PasswordMethod(), generation.OIDCMethod("okta"))),`,
			)),
			wantStatus: Fail, wantSummary: "1 auth wiring problem(s)",
			wantDetails: []string{
				"cmd/generate/main.go:15: outlet default declares okta as a oidc method on the staff auth, but pkg/auth/staff registers it as persona; the generated router would mount the wrong routes (both register with oidc.SignIn: a configuration that sets ClientSecret is an organization's identity provider, generation.OIDCMethod, and one that sets none is the persona method, generation.PersonaMethod)",
			},
		},
		{
			name: "the program declares the username as the address and the package does not register it",
			files: with(without(), "cmd/generate/main.go", program("pkg/resources",
				`generation.GenerateHandlers("app"),`,
				`generation.GenerateRouter(),`,
				`generation.GenerateRoutes("pkg/router", "api", generation.Auth("example.com/harbor/pkg/auth/staff", generation.PasswordMethod().UsernameIsEmail())),`,
			)),
			wantStatus: Fail, wantSummary: "1 auth wiring problem(s)",
			wantDetails: []string{
				"cmd/generate/main.go:15: outlet default declares the password method with .UsernameIsEmail() on the staff auth, but pkg/auth/staff/staff.go:42 registers it without session.UsernameIsEmail(); the generated management would derive the address from a username the method does not hold to one (register it with the option, or drop .UsernameIsEmail())",
			},
		},
		{
			name: "the program declares a directory method without .SyncsRoles() while the package syncs roles",
			files: map[string]string{
				"pkg/auth/members/members.go": fmt.Sprintf(membersAuth, "signin.RoleSync(nil)"),
				"pkg/auth/members/roles.json": membersRolesJSON,
				"pkg/config/data.go":          membersConfig,
				"pkg/deploy/deploy.go":        staffDeploy,
				"pkg/deploy/deploy_test.go":   membersValidation,
				"cmd/generate/main.go": program("pkg/resources",
					`generation.GenerateHandlers("app"),`,
					`generation.GenerateRouter(),`,
					`generation.GenerateRoutes("pkg/router", "api", generation.Auth("example.com/harbor/pkg/auth/members", generation.AzureMethod("directory"))),`,
				),
			},
			wantStatus: Fail, wantSummary: "1 auth wiring problem(s)",
			wantDetails: []string{
				"pkg/auth/members/members.go:42: the members auth registers the azure method directory with RoleSync, but outlet default (cmd/generate/main.go:15) does not declare .SyncsRoles(), so the generated management would offer the roles the directory writes as roles an administrator may remove, which the directory puts back at the next sign-in; chain .SyncsRoles() on the declaration",
			},
		},
		{
			name: "the program declares .SyncsRoles() on a directory method the package leaves to the application",
			files: map[string]string{
				"pkg/auth/members/members.go": fmt.Sprintf(membersAuth, "signin.DisableRoleSync()"),
				"pkg/auth/members/roles.json": membersRolesJSON,
				"pkg/config/data.go":          membersConfig,
				"pkg/deploy/deploy.go":        staffDeploy,
				"pkg/deploy/deploy_test.go":   membersValidation,
				"cmd/generate/main.go": program("pkg/resources",
					`generation.GenerateHandlers("app"),`,
					`generation.GenerateRouter(),`,
					`generation.GenerateRoutes("pkg/router", "api", generation.Auth("example.com/harbor/pkg/auth/members", generation.AzureMethod("directory").SyncsRoles())),`,
				),
			},
			wantStatus: Fail, wantSummary: "1 auth wiring problem(s)",
			wantDetails: []string{
				"cmd/generate/main.go:15: outlet default declares the azure method directory with .SyncsRoles() on the members auth, but pkg/auth/members/members.go:42 registers it with DisableRoleSync; the generated management would leave these people's roles to a directory that writes none (register it with RoleSync, or drop .SyncsRoles())",
			},
		},
		{
			name: "a directory method registered with RoleSync beside the password method is named: it stands alone on its auth",
			files: map[string]string{
				"pkg/auth/members/members.go": fmt.Sprintf(membersAuthBeside, "signin.RoleSync(nil)"),
				"pkg/auth/members/roles.json": membersRolesJSON,
				"pkg/config/data.go":          membersConfig,
				"pkg/deploy/deploy.go":        staffDeploy,
				"pkg/deploy/deploy_test.go":   membersValidation,
				"cmd/generate/main.go": program("pkg/resources",
					`generation.GenerateHandlers("app"),`,
					`generation.GenerateRouter(),`,
					`generation.GenerateRoutes("pkg/router", "api", generation.Auth("example.com/harbor/pkg/auth/members", generation.PasswordMethod(), generation.AzureMethod("directory").SyncsRoles())),`,
				),
			},
			wantStatus: Fail, wantSummary: "1 auth wiring problem(s)",
			wantDetails: []string{
				"pkg/auth/members/members.go:43: the members auth registers the azure method directory with RoleSync beside password: a registration whose directory writes the roles stands alone on its auth, since the directory is then the authority for everyone the auth holds, and session.NewAuth refuses the second registration; give directory an auth of its own, or register it with DisableRoleSync and declare it without .SyncsRoles() so the application assigns the roles",
			},
		},
		{
			name: "the program declares .SyncsRoles() on the directory method the package syncs roles for",
			files: map[string]string{
				"pkg/auth/members/members.go": fmt.Sprintf(membersAuth, "signin.RoleSync(nil)"),
				"pkg/auth/members/roles.json": membersRolesJSON,
				"pkg/config/data.go":          membersConfig,
				"pkg/deploy/deploy.go":        staffDeploy,
				"pkg/deploy/deploy_test.go":   membersValidation,
				"cmd/generate/main.go": program("pkg/resources",
					`generation.GenerateHandlers("app"),`,
					`generation.GenerateRouter(),`,
					`generation.GenerateRoutes("pkg/router", "api", generation.Auth("example.com/harbor/pkg/auth/members", generation.AzureMethod("directory").SyncsRoles())),`,
				),
			},
			wantStatus: Pass, wantSummary: "1 auth(s) constructed, roles handed to the engine, and bound: members",
		},
		{
			name: "an outlet bound to a package that is no auth",
			files: with(without(), "cmd/generate/main.go", program("pkg/resources",
				`generation.GenerateHandlers("app"),`,
				`generation.GenerateRouter(),`,
				`generation.GenerateRoutes("pkg/router", "api", generation.Auth("example.com/harbor/pkg/auth/staff", generation.PasswordMethod())),`,
				`generation.WithRouterOutlet("portal", "portal/api", generation.Auth("example.com/harbor/pkg/config", generation.PasswordMethod())),`,
			)),
			wantStatus: Fail, wantSummary: "1 auth wiring problem(s)",
			wantDetails: []string{`cmd/generate/main.go:16: outlet portal binds to Auth("example.com/harbor/pkg/config", ...), which is not one of the application's auth packages (example.com/harbor/pkg/auth/staff)`},
		},
		{
			name: "an Auth outside an auth package", files: map[string]string{"pkg/config/session.go": authFile(defaultAuth)},
			wantStatus: Warn, wantSummary: "no auth package: the Auths are constructed outside pkg/auth/<name> packages, so the auths cannot be told apart",
			wantDetails: []string{"pkg/config/session.go:12: methods password"},
		},
		{
			name: "no Auth", files: map[string]string{"pkg/config/doc.go": "package config\n"},
			wantStatus: Skip, wantSummary: "no session Auth is constructed",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			write := func(rel, content string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0o750); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, rel), []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			write("go.mod", "module example.com/harbor\n\ngo 1.26.6\n")
			for rel, content := range tt.files {
				write(rel, content)
			}
			a, err := app.Discover(root)
			if err != nil {
				t.Fatalf("app.Discover() error = %v", err)
			}
			got := authsWired{}.Run(context.Background(), &Env{App: a})
			want := Result{Name: "auths-wired", Status: tt.wantStatus, Summary: tt.wantSummary, Details: tt.wantDetails}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("Run() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestCookieCollisions(t *testing.T) {
	t.Parallel()

	// auth is a construction naming its session and XSRF cookies, and its trusted-device
	// cookie after the session one, or leaving every cookie at the library's default.
	auth := func(file, cookie, xsrf string) app.Auth {
		trusted := ""
		if cookie != "" {
			trusted = cookie + "-trusted"
		}

		return app.Auth{File: file, CookieName: cookie, XSRFCookieName: xsrf, TrustedDeviceCookieName: trusted}
	}
	tests := []struct {
		name  string
		auths []app.Auth
		want  []string
	}{
		{name: "one auth", auths: []app.Auth{auth("pkg/auth/staff/staff.go", "", "")}},
		{
			name:  "two auths, every cookie named",
			auths: []app.Auth{auth("pkg/auth/staff/staff.go", "staff", "staff-xsrf"), auth("pkg/auth/members/members.go", "members", "members-xsrf")},
		},
		{
			name:  "two auths sharing both defaults",
			auths: []app.Auth{auth("pkg/auth/staff/staff.go", "", ""), auth("pkg/auth/members/members.go", "", "")},
			want: []string{
				"pkg/auth/members, pkg/auth/staff: both issue their XSRF token in the cookie XSRF-TOKEN, so a login to one overwrites the other's token in the browser; name each auth's cookie (session.WithXSRFCookieName) and the same name in the web app that binds to it (withXsrfConfiguration)",
				"pkg/auth/members, pkg/auth/staff: both remember a browser in the cookie auth-trusted, so a browser one auth remembers after a sign-in code forgets the other's remembered browsers; name each auth's cookie (session.WithTrustedDeviceCookieName, the skeletons' <name>-trusted)",
				"pkg/auth/members, pkg/auth/staff: both ride their sessions in the cookie auth, so a login to one ends the other's session in the browser; name each auth's cookie (session.WithCookieName)",
			},
		},
		{
			name:  "two auths naming the same cookie",
			auths: []app.Auth{auth("pkg/auth/staff/staff.go", "staff", "token"), auth("pkg/auth/members/members.go", "members", "token")},
			want: []string{
				"pkg/auth/members, pkg/auth/staff: both issue their XSRF token in the cookie token, so a login to one overwrites the other's token in the browser; name each auth's cookie (session.WithXSRFCookieName) and the same name in the web app that binds to it (withXsrfConfiguration)",
			},
		},
		{
			name: "two auths naming their session cookies and leaving the trusted-device cookie to follow them",
			auths: []app.Auth{
				{File: "pkg/auth/staff/staff.go", CookieName: "staff", XSRFCookieName: "staff-xsrf"},
				{File: "pkg/auth/members/members.go", CookieName: "members", XSRFCookieName: "members-xsrf"},
			},
		},
		{
			name: "two auths naming the same session cookie, the trusted-device cookie following it",
			auths: []app.Auth{
				{File: "pkg/auth/staff/staff.go", CookieName: "people", XSRFCookieName: "staff-xsrf"},
				{File: "pkg/auth/members/members.go", CookieName: "people", XSRFCookieName: "members-xsrf"},
			},
			want: []string{
				"pkg/auth/members, pkg/auth/staff: both remember a browser in the cookie people-trusted, so a browser one auth remembers after a sign-in code forgets the other's remembered browsers; name each auth's cookie (session.WithTrustedDeviceCookieName, the skeletons' <name>-trusted)",
				"pkg/auth/members, pkg/auth/staff: both ride their sessions in the cookie people, so a login to one ends the other's session in the browser; name each auth's cookie (session.WithCookieName)",
			},
		},
		{
			name:  "a construction forwarding its options is not judged",
			auths: []app.Auth{auth("pkg/auth/staff/staff.go", "", ""), {File: "pkg/auth/members/members.go", OptionsForwarded: true}},
		},
		{
			name:  "constructions outside auth packages are not judged",
			auths: []app.Auth{auth("pkg/config/session.go", "", ""), auth("pkg/config/other.go", "", "")},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if diff := cmp.Diff(tt.want, cookieCollisions(tt.auths)); diff != "" {
				t.Errorf("cookieCollisions() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// staffIdentityProvider is a method file of the staff auth registering the generic OpenID
// Connect method under okta, its configuration naming the issuer and the client fields
// given.
func staffIdentityProvider(client string) string {
	return `package staff

import (
	"github.com/impulseframework/impulse/session/oidc"
	"github.com/impulseframework/impulse/session/signin"
)

func registerOkta(authSession *Session, settings *Settings) *oidc.Method {
	return oidc.SignIn(authSession, "okta", nil, &oidc.Config{Issuer: settings.Okta.Issuer, ` + client + `, RoleSync: signin.DisableRoleSync()})
}
`
}
