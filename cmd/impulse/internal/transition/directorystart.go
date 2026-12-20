package transition

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/ettle/strcase"
	"github.com/go-playground/errors/v5"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cast"
	"github.com/impulseframework/impulse/cmd/impulse/internal/authpkg"
	"github.com/impulseframework/impulse/cmd/impulse/internal/check"
	"github.com/impulseframework/impulse/cmd/impulse/internal/jsonedit"
	"github.com/impulseframework/impulse/cmd/impulse/internal/lines"
	"github.com/impulseframework/impulse/cmd/impulse/internal/names"
)

// DirectoryStart makes a new application's first auth one with no password method: the
// auth impulse new rendered is written again with the methods of the shape the
// application starts from in the password's place. Two shapes have no password sign-in.
// In Directory roles one directory gives every role, so the auth registers that
// directory's method and nothing beside it. In Tenant-owned users, by directory, every
// person of a tenant signs in through the tenant's own directory, so the auth registers
// a Google method open to any Google Workspace and a Microsoft method open to any
// Microsoft Entra tenant, neither with personal accounts, and the persona method beside
// them, the sign-in of the test environments, which is how a development run signs its
// administrator in.
//
// It is a step of impulse new alone, applied before any other composed option: no
// command removes a sign-in method from an application that has one.
type DirectoryStart struct {
	// Auth is the application's first auth, as impulse new named it.
	Auth string
	// Methods are the methods the auth registers in the password's place, in order.
	Methods []authpkg.Method
	// Organization is the one organization of a method that admits one: a Google
	// Workspace by its domain, a Microsoft Entra tenant by its tenant id, another
	// identity provider by its issuer, an https URL. It is written as the development
	// value of the method's organization setting; a deployment sets its own per
	// environment. Empty keeps the placeholder.
	Organization string
	// ShapeKey and ShapeName are the shape the application starts from, as --shape takes
	// it and by number and name.
	ShapeKey  string
	ShapeName string
	// Tenants is the tenancy impulse new composes after this step, where the application
	// starts with tenants: the application's tests are written for it, since the step
	// that gives the application its tenants writes no test. Nil where the application
	// starts with none, or where the step is applied alone.
	Tenants *Tenancy
}

// DevelopmentPersona is the login of the persona a development run signs its
// administrator in as, where the first auth registers the persona method.
const DevelopmentPersona = "admin"

// Command is the impulse command line the step is part of.
func (d *DirectoryStart) Command() string {
	cmd := "impulse new --shape " + d.ShapeKey
	if d.syncsRoles() {
		m := d.methods()[0]
		cmd += " --method " + m.Kind + ":" + m.Name
		if d.Organization != "" {
			cmd += " --organization " + d.Organization
		}
	}

	return cmd
}

// methods are the step's methods with each registration named: a Google or a Microsoft
// method is registered under its kind where no name was given, as --method google
// names it, and the persona method under its fixed name.
func (d *DirectoryStart) methods() []authpkg.Method {
	methods := append([]authpkg.Method(nil), d.Methods...)
	for i := range methods {
		m := &methods[i]
		m.SettleName()
		if m.Name == "" && (m.Kind == app.MethodGoogle || m.Kind == app.MethodAzure) {
			m.Name = m.Kind
		}
	}

	return methods
}

// syncsRoles reports the start whose one directory gives the roles.
func (d *DirectoryStart) syncsRoles() bool {
	return len(d.Methods) == 1 && d.Methods[0].SyncsRoles()
}

// persona reports whether the auth registers the persona method.
func (d *DirectoryStart) persona() bool {
	for i := range d.Methods {
		if d.Methods[i].Persona() {
			return true
		}
	}

	return false
}

// Validate checks the step against the application before anything is changed: what the
// author chose is well formed (ValidateChoices), and the auth is the base's, registering
// the password method and nothing else.
func (d *DirectoryStart) Validate(a *app.App) error {
	if err := d.ValidateChoices(); err != nil {
		return err
	}
	_, auth, err := (&Method{Auth: d.Auth}).target(a)
	if err != nil {
		return err
	}
	if len(auth.Methods) != 1 || auth.Methods[0].Kind != app.MethodPassword {
		registered := make([]string, 0, len(auth.Methods))
		for i := range auth.Methods {
			registered = append(registered, auth.Methods[i].Name)
		}

		return errors.Newf("%s: the %s auth registers %s, and an application starts from %s only when it is new: its first auth is then the base's, with the password method alone, which this step writes again with the shape's methods. No command removes a sign-in method from an application that has one", auth.File, d.Auth, strings.Join(registered, ", "), d.ShapeName)
	}

	return nil
}

// ValidateChoices checks what the author chose, which needs no application to judge, so
// impulse new refuses it before it renders anything: the methods that take the
// password's place are well formed and none of them a password, and the one organization
// of a start whose directory gives the roles is what its provider knows one by.
func (d *DirectoryStart) ValidateChoices() error {
	if len(d.Methods) == 0 {
		return errors.Newf("%s names no sign-in method to write in the password's place", d.ShapeName)
	}
	for _, m := range d.methods() {
		if m.Kind == app.MethodPassword {
			return errors.Newf("%s has no password sign-in, and the %s auth was given the password method", d.ShapeName, d.Auth)
		}
		if err := m.Validate(); err != nil {
			return errors.Wrapf(err, "the %s auth's %s method", d.Auth, m.Name)
		}
	}
	if d.syncsRoles() {
		return validOrganization(&d.Methods[0], d.Organization)
	}

	return nil
}

// googleDomainRE and tenantIDRE are the shapes of the one organization a Google or a
// Microsoft method admits: a Google Workspace's domain and a Microsoft Entra tenant's id.
// Another identity provider is named by its issuer (validIssuer).
var (
	googleDomainRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)
	tenantIDRE     = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

// validOrganization refuses an organization that is not what the method's provider
// knows one by. Empty is no organization named, which keeps the placeholder.
func validOrganization(m *authpkg.Method, organization string) error {
	switch {
	case organization == "":
		return nil
	case m.Kind == app.MethodGoogle && !googleDomainRE.MatchString(organization):
		return errors.Newf("--organization %s: a Google method's one organization is a Google Workspace, named by its domain in lowercase (fleet.example)", organization)
	case m.Kind == app.MethodAzure && !tenantIDRE.MatchString(organization):
		return errors.Newf("--organization %s: a Microsoft method's one organization is a Microsoft Entra tenant, named by its tenant id (a GUID, as the Entra admin center shows it)", organization)
	case m.Kind == app.MethodOIDC && !validIssuer(organization):
		return errors.Newf("--organization %s: another identity provider's one organization is the provider, named by its issuer: an https URL with a host and no query or fragment (https://id.fleet.example), where the provider's configuration is read (<issuer>/.well-known/openid-configuration)", organization)
	}

	return nil
}

// validIssuer reports whether issuer is what names another identity provider: an
// absolute https URL with a host and no query or fragment, the shape OpenID Connect
// discovery requires of an issuer. The session library's registration takes an http
// issuer too, for a provider run beside a test; the command takes none, since what it
// writes is the value a development run and every environment after it start from.
func validIssuer(issuer string) bool {
	u, err := url.Parse(issuer)

	return err == nil && u.Scheme == "https" && u.Host != "" && u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" && !strings.HasSuffix(issuer, "#")
}

// Apply makes the deterministic half: the auth package written again with the methods,
// the generator program's declarations, the data level's settings, the development
// environment and its logins, the regeneration, and the role file brought down to what
// the auth's generated management still serves.
// Last, the README's opening is told again for the application the change leaves
// (retellingOpening).
func (d *DirectoryStart) Apply(ctx context.Context, a *app.App, exec check.Execer) (*Change, error) {
	return retellingOpening(a, func() (*Change, error) {
		return d.apply(ctx, a, exec)
	})
}

// apply is Apply before the README's opening is told again.
func (d *DirectoryStart) apply(ctx context.Context, a *app.App, exec check.Execer) (*Change, error) {
	if err := d.Validate(a); err != nil {
		return nil, err
	}
	step := &Method{Auth: d.Auth}
	pkg, auth, err := step.target(a)
	if err != nil {
		return nil, err
	}
	ch := &Change{Command: d.Command()}
	spec := d.spec(a, pkg)
	if err := d.writePackage(a, pkg, auth, spec, ch); err != nil {
		return nil, err
	}
	if err := d.declare(a, pkg, spec, ch); err != nil {
		return nil, err
	}
	for i := range spec.Methods {
		m := &spec.Methods[i]
		if err := step.editConfig(a, pkg, m, ch); err != nil {
			return nil, err
		}
	}
	if err := tagProcfile(a, d.Auth, ch); err != nil {
		return nil, err
	}
	for i := range spec.Methods {
		m := &spec.Methods[i]
		if err := writeMethodEnv(a, d.Auth, m, step.callback(a, pkg, m), ch); err != nil {
			return nil, err
		}
	}
	if err := d.developmentLogins(a, pkg, spec, ch); err != nil {
		return nil, err
	}
	if !authpkg.Foothold(spec) {
		if err := d.inviteNobody(a, ch); err != nil {
			return nil, err
		}
	}
	handlers := path.Join(spec.IdentityDir, d.Auth+"handlers")
	before := generatedHandlers(a, handlers)
	if err := generate(ctx, a, exec, ch, "go generate ./... failed, so the router and the auth's management still serve the password method; fix the cause and run it:", "ran go generate ./..., so the router mounts the methods' routes in the password's place and the auth's generated management serves nothing of a password"); err != nil {
		return nil, err
	}
	if err := d.pruneRoles(a, pkg, before, generatedHandlers(a, handlers), ch); err != nil {
		return nil, err
	}
	settled, err := d.writeSuites(a, ch)
	if err != nil {
		return nil, err
	}
	if d.syncsRoles() {
		if err := d.editMenuSpec(a, ch, menuSpec); err != nil {
			return nil, err
		}
		if err := d.writeDialogsSpec(a, ch, dialogsSpec); err != nil {
			return nil, err
		}
	}
	if !settled[integrationHarness] || !settled[migrateTest] {
		// The tests were not written for the methods, so what each registration
		// validates is still the author's to give them.
		for i := range spec.Methods {
			slotHandoff(ch, servedElsewhere(a, servingSites(a, pkg.Path)), d.Auth, &spec.Methods[i], boundCallback(a, pkg.Path, spec.Methods[i].Name))
		}
	}
	d.noteBaseSuites(a, ch, settled)
	// Each method's settings are passed by the same step, which says the same of the
	// login page every time: once is enough.
	ch.Skipped = distinct(ch.Skipped)

	return ch, nil
}

// spec is the first auth as impulse new renders it, with the step's methods in the
// password's place. The package comment says who the auth's people are and not how they
// sign in, so it is the first auth's as it is.
func (d *DirectoryStart) spec(a *app.App, pkg *app.AuthPackage) *authpkg.Spec {
	spec := authpkg.FirstAuth(modulePath(a), d.Auth)
	spec.AuthDir = path.Dir(pkg.Dir)
	spec.Application = applicationName(a, &authSource{Name: d.Auth, Dir: pkg.Dir})
	spec.Methods = d.methods()

	return &spec
}

// writePackage writes the auth package again from its description: the Auth file, the
// foothold where the application gives the roles, one file for each method, and the
// cast of the persona method. The password method's file goes, and the foothold with it
// where a directory gives the roles.
func (d *DirectoryStart) writePackage(a *app.App, pkg *app.AuthPackage, auth *app.Auth, spec *authpkg.Spec, ch *Change) error {
	files, err := authpkg.Files(spec)
	if err != nil {
		return err
	}
	_, mode, err := readFile(a, auth.File)
	if err != nil {
		return err
	}
	for _, name := range authpkg.FileNames(spec) {
		if err := os.WriteFile(a.Abs(path.Join(pkg.Dir, name)), files[name], mode); err != nil {
			return errors.Wrap(err, "os.WriteFile()")
		}
	}
	removed := []string{app.PasswordRegistration + ".go"}
	if !authpkg.Foothold(spec) {
		removed = append(removed, "foothold.go")
	}
	for _, name := range removed {
		if err := os.Remove(a.Abs(path.Join(pkg.Dir, name))); err != nil && !errors.Is(err, os.ErrNotExist) {
			return errors.Wrap(err, "os.Remove()")
		}
	}
	var described []string
	for i := range spec.Methods {
		m := &spec.Methods[i]
		described = append(described, fmt.Sprintf("%s (%s, %s, role membership the %s's)", m.Name, m.Kind, slotSentence(m), m.Authority))
	}
	registered := "registered in New"
	if spec.IdentityDir != "" {
		registered = "each registered through the Register method its file declares on Settings, which the generated opening calls"
	}
	ch.didf("%s: the %s auth written again with no password method, as %s starts: %s, each in its own file, %s (%s); %s removed", pkg.Dir, d.Auth, d.ShapeName, strings.Join(described, ", "), registered, strings.Join(authpkg.FileNames(spec), ", "), strings.Join(removed, " and "))
	if !d.persona() {
		return nil
	}
	rel := path.Join(pkg.Dir, cast.CastFile)
	if err := writeNew(a, rel, developmentCast(spec)); err != nil {
		return err
	}
	ch.didf("%s: the cast of the persona sign-in, with one persona, %s, who holds the Super Administrator role and the first administrator's roles: the persona a development run signs its administrator in as, and the one a test environment seeds, so such an environment invites no first administrator and needs no mailbox", rel, DevelopmentPersona)

	return nil
}

// developmentCast is the cast a new application's persona method starts with: one
// administrator, holding the framework's Super Administrator role and the roles the
// auth's first administrator is given.
func developmentCast(spec *authpkg.Spec) string {
	roles := append([]string{"SuperAdministrator"}, spec.FirstAdministratorRoles.Global...)
	quoted := make([]string, 0, len(roles))
	for _, role := range roles {
		quoted = append(quoted, fmt.Sprintf("%q", role))
	}

	return fmt.Sprintf("{\n  \"personas\": [\n    {\"login\": %q, \"name\": \"Development Administrator\", \"email\": \"%s@example.com\", \"roles\": [%s]}\n  ]\n}\n", DevelopmentPersona, DevelopmentPersona, strings.Join(quoted, ", "))
}

// declare puts the methods' declarations in the password's place on every outlet bound
// to the auth in the generator programs, so the generated router mounts their routes
// and the auth's generated management serves nothing of a password.
func (d *DirectoryStart) declare(a *app.App, pkg *app.AuthPackage, spec *authpkg.Spec, ch *Change) error {
	var files []string
	declaredIn := 0
	declared := make([]string, 0, len(spec.Methods))
	for i := range spec.Methods {
		declared = append(declared, spec.Methods[i].Declaration())
	}
	for _, g := range a.SiteGenerators() {
		src, mode, err := readFile(a, g.File)
		if err != nil {
			return err
		}
		out, edited := src, 0
		for i := range spec.Methods {
			m := &spec.Methods[i]
			var n int
			if out, n, err = app.AddAuthMethod(g.File, out, pkg.Path, m.Name, m.Declaration()); err != nil {
				return err
			}
			edited += n
		}
		if edited == 0 {
			continue
		}
		var removed int
		if out, removed, err = app.RemoveAuthMethod(g.File, out, pkg.Path, app.PasswordRegistration); err != nil {
			return err
		}
		if err := os.WriteFile(a.Abs(g.File), out, mode); err != nil {
			return errors.Wrap(err, "os.WriteFile()")
		}
		declaredIn++
		if removed == 0 {
			ch.skipf("%s: generation.PasswordMethod() is still declared on the %s auth's outlet; take it out", g.File, d.Auth)

			continue
		}
		files = append(files, g.File)
	}
	if declaredIn == 0 {
		ch.skipf("no outlet declares Auth(%q, ...), so the methods' routes are mounted nowhere; declare %s on the Auth option of the outlet that serves the %s auth, in the password method's place", pkg.Path, strings.Join(declared, ", "), d.Auth)

		return nil
	}
	if len(files) > 0 {
		ch.didf("%s: the %s auth's outlets declare %s in the place of generation.PasswordMethod(), so the generated router mounts each method's login and callback and the methods route offers them", strings.Join(files, ", "), d.Auth, strings.Join(declared, ", "))
	}

	return nil
}

// baseLoginsKey is the list of the identities file the base's bootstrap creates its
// development logins from, with their passwords (deployment.Logins under "users").
const baseLoginsKey = "users"

// bootstrapUsers is the development identities file of the base, by its path, and
// bootstrapMain the program that reads it.
const (
	bootstrapUsers = "cmd/bootstrap/users.json"
	bootstrapMain  = "cmd/bootstrap/main.go"
)

// developmentLogins brings the development logins to an auth with no password: the
// bootstrap's identities file seeds no account (an account made ahead with a password
// is what it held), the bootstrap gives no account a password, and the development
// people sign in through what the auth registers. Where the auth registers the persona
// method the bootstrap seeds the cast, and the development administrator is its
// persona; where a directory gives the roles nobody is seeded, and the simulated
// directory asserts the roles the environment template names.
func (d *DirectoryStart) developmentLogins(a *app.App, pkg *app.AuthPackage, spec *authpkg.Spec, ch *Change) error {
	if err := d.emptyIdentities(a, ch); err != nil {
		return err
	}
	if err := d.editBootstrap(a, ch); err != nil {
		return err
	}
	if a.EnvTemplate == "" {
		return nil
	}
	data, mode, err := readFile(a, a.EnvTemplate)
	if err != nil {
		return err
	}
	env := lines.ReadEnv(string(data))
	switch {
	case d.persona():
		variable := "APP_" + strings.ToUpper(authpkg.PersonaRegistration) + "_USERNAME"
		env.Append(fmt.Sprintf("\n# The development administrator is the persona %[1]s (%[2]s/%[3]s), whose account the\n# bootstrap seeds with the cast: press the persona button on the login page. The persona\n# method reads its own variable, so the directory methods keep APP_USERNAME for the\n# person a tenant's directory signs in.\nexport %[4]s=%[1]s\n", DevelopmentPersona, pkg.Dir, cast.CastFile, variable))
		ch.didf("%s: %s=%s, so a development run signs its administrator in as the cast's persona", a.EnvTemplate, variable, DevelopmentPersona)
	case d.syncsRoles():
		roles := strings.Join(append([]string{"SuperAdministrator"}, spec.FirstAdministratorRoles.Global...), ",")
		at := assignedLine(env, "APP_ROLES", "")
		if at < 0 {
			ch.skipf("%s: no empty APP_ROLES to fill in; set APP_ROLES to the roles the simulated directory asserts for the development person (%s), since nothing in the application gives a role", a.EnvTemplate, roles)

			break
		}
		env.Replace(at, "export APP_ROLES="+roles+"\n")
		ch.didf("%s: APP_ROLES=%s, the roles the simulated directory asserts for the development person (APP_USERNAME): the directory gives every role, so no account is seeded and nothing in the application gives one", a.EnvTemplate, roles)
	}
	if d.syncsRoles() && d.Organization != "" {
		d.nameOrganization(a, env, &spec.Methods[0], ch)
	}
	if err := os.WriteFile(a.Abs(a.EnvTemplate), []byte(env.String()), mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}

	return nil
}

// nameOrganization writes the one organization the author named as the development
// value of the method's organization setting, in the placeholder's place: a Workspace's
// domain, an Entra tenant's id, or another identity provider's issuer.
func (d *DirectoryStart) nameOrganization(a *app.App, env *lines.Env, m *authpkg.Method, ch *Change) {
	fields := m.Fields()
	for i := range fields {
		f := &fields[i]
		if f.Name != authpkg.FieldHostedDomain && f.Name != authpkg.FieldTenantID && (f.Name != authpkg.FieldIssuer || m.Kind != app.MethodOIDC) {
			continue
		}
		variable := m.Variable(d.Auth, f)
		at := assignedLine(env, variable, devValue(m, f, d.Auth))
		if at < 0 {
			break
		}
		ch.didf("%s: %s=%s, the one organization whose directory gives the roles; a deployment names its own per environment", a.EnvTemplate, variable, d.Organization)
		env.Replace(at, "export "+variable+"="+d.Organization+"\n")

		return
	}
	ch.skipf("%s: the %s method's organization setting was not found as the tool writes it, so %s is not named there; set it by hand", a.EnvTemplate, m.Name, d.Organization)
}

// assignedLine is the index of the first line of the environment template that exports the
// variable set to the value, -1 where no line does.
func assignedLine(env *lines.Env, variable, value string) int {
	for _, l := range env.Lines() {
		if l.Kind == lines.Assigned && l.Exported && l.Name == variable && l.Value == value {
			return l.Index
		}
	}

	return -1
}

// emptyIdentities leaves the bootstrap's identities file with no account: the base's
// one development login is an account made ahead with a password.
func (d *DirectoryStart) emptyIdentities(a *app.App, ch *Change) error {
	data, mode, err := readFile(a, bootstrapUsers)
	if err != nil {
		ch.skipf("%s: not read (%v); seed no account with a password, since the %s auth has no password method", bootstrapUsers, errors.Cause(err), d.Auth)

		return nil
	}
	if !seedsAPassword(data) {
		ch.skipf("%s: no development login with a password as the base writes it; seed no account with a password, since the %s auth has no password method", bootstrapUsers, d.Auth)

		return nil
	}
	if err := os.WriteFile(a.Abs(bootstrapUsers), []byte("{\n  \"users\": []\n}\n"), mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	ch.didf("%s: no account is seeded: the base's development login was an account made ahead with a password, and the %s auth has no password method", bootstrapUsers, d.Auth)

	return nil
}

// seedsAPassword reports whether the bootstrap's identities file seeds an account with a
// password: an element of its users with a member password.
func seedsAPassword(data []byte) bool {
	doc, err := jsonedit.Parse(data)
	if err != nil {
		return false
	}
	users := doc.At("users")
	if users == nil || users.Kind != jsonedit.Array {
		return false
	}

	return slices.ContainsFunc(users.Elems, func(u *jsonedit.Node) bool { return u.Member("password") != nil })
}

// editBootstrap takes the password out of the bootstrap's development logins, and has the
// bootstrap seed the cast after the logins where the auth registers the persona method,
// each an edit of the deployment.Bootstrap literal on the file's syntax tree.
func (d *DirectoryStart) editBootstrap(a *app.App, ch *Change) error {
	data, mode, err := readFile(a, bootstrapMain)
	if err != nil {
		ch.skipf("%s: not read (%v); give no development account a password%s", bootstrapMain, errors.Cause(err), d.seedCastByHand())

		return nil
	}
	bootstrap, err := parseDeploymentLiteral(bootstrapMain, data, "Bootstrap")
	if err != nil {
		ch.skipf("%s: not read (%v); give no development account a password%s", bootstrapMain, errors.Cause(err), d.seedCastByHand())

		return nil
	}
	out := data
	var did []string
	logins := bootstrap.listElement("Logins", "Key", strconv.Quote(baseLoginsKey))
	if logins == nil || keyOf(logins, "Passwords") == nil {
		ch.skipf("%s: does not create its development logins as the base's does (the Logins under %q of its deployment.Bootstrap, with Passwords); give no development account a password", bootstrapMain, baseLoginsKey)
	} else {
		if out, err = bootstrap.withoutKey(logins, "Passwords"); err != nil {
			return err
		}
		did = append(did, fmt.Sprintf("a development login carries no password (Passwords is gone from the bootstrap's %s logins), so an account the file names is made with its username alone and signs in through a method of the auth", baseLoginsKey))
	}
	if d.persona() {
		seeded, err := d.seedCastAfterLogins(out)
		if err != nil {
			return err
		}
		if seeded == nil {
			ch.skipf("%s: declares no deployment.Bootstrap as the base writes it, so the cast is not seeded; set AfterLogins on the bootstrap to a function that calls data.%s().SeedCast(ctx, out)", bootstrapMain, names.Pascal(d.Auth))
		} else {
			out = seeded
			did = append(did, fmt.Sprintf("the bootstrap seeds the cast (data.%s().SeedCast), so the development administrator's account is there for the persona sign-in to link", names.Pascal(d.Auth)))
		}
	}
	if len(did) == 0 {
		return nil
	}
	if err := os.WriteFile(a.Abs(bootstrapMain), out, mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	ch.didf("%s: %s", bootstrapMain, strings.Join(did, ", and "))

	return nil
}

// seedCastAfterLogins is the bootstrap with AfterLogins set on its deployment.Bootstrap
// literal to a function that seeds the auth's cast, with the imports it reads; nil where
// the file declares no literal, or one that sets AfterLogins already.
func (d *DirectoryStart) seedCastAfterLogins(src []byte) ([]byte, error) {
	bootstrap, err := parseDeploymentLiteral(bootstrapMain, src, "Bootstrap")
	if err != nil {
		return nil, err
	}
	dataType := bootstrap.dataType()
	if bootstrap.lit == nil || dataType == "" || bootstrap.field("AfterLogins") != nil {
		return nil, nil
	}
	out, err := bootstrap.addKey(fmt.Sprintf("// The cast of the persona sign-in: a development run signs its administrator in as\n// the cast's persona, whose account this seeds.\nAfterLogins: func(ctx context.Context, data %[3]s, out io.Writer) error {\nif _, err := data.%[1]s().SeedCast(ctx, out); err != nil {\nreturn errors.Wrap(err, \"%[2]s.Auth.SeedCast()\")\n}\n\nreturn nil\n}", names.Pascal(d.Auth), d.Auth, dataType))
	if err != nil {
		return nil, err
	}
	for _, std := range []string{"context", "io"} {
		if out, err = addStandardImport(bootstrapMain, out, std); err != nil {
			return nil, err
		}
	}

	return app.AddNamedImport(bootstrapMain, out, "", "github.com/go-playground/errors/v5")
}

// seedCastByHand names the cast's seeding for a bootstrap the step could not edit.
func (d *DirectoryStart) seedCastByHand() string {
	if !d.persona() {
		return ""
	}

	return fmt.Sprintf(", and seed the cast after the development logins (AfterLogins on the bootstrap, a function that calls data.%s().SeedCast(ctx, out)), so the development administrator's account is there for the persona sign-in to link", names.Pascal(d.Auth))
}

// generatedHandlers lists the generated handler files of an auth's management, by name,
// or nothing where the directory is not there.
func generatedHandlers(a *app.App, dir string) map[string]bool {
	entries, err := os.ReadDir(a.Abs(dir))
	if err != nil {
		return nil
	}
	files := map[string]bool{}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasPrefix(entry.Name(), "zz_gen_") {
			files[entry.Name()] = true
		}
	}

	return files
}

// pruneRoles takes out of the auth's role file every grant on a resource or a method
// the auth's generated management served before the regeneration and serves no more:
// what set, removed or reset a password, and, where a directory gives the roles, what
// gave a role or invited a person. The permission engine refuses a file that grants a
// resource the application does not serve, so the application would not start with
// them. Every other grant is left as it is.
func (d *DirectoryStart) pruneRoles(a *app.App, pkg *app.AuthPackage, before, after map[string]bool, ch *Change) error {
	gone := removedHandlers(before, after)
	rel := path.Join(pkg.Dir, app.RolesFileName)
	if len(gone) == 0 {
		ch.skipf("%s: the regeneration removed no handler of the %s auth's management, so no grant was taken out of the role file; a grant on a resource the application no longer serves stops it at start (impulse check, auths-wired)", rel, d.Auth)

		return nil
	}
	pruned, err := pruneGrants(a, rel, gone, administratorMailsNoResets)
	if err != nil || len(pruned) == 0 {
		return err
	}
	ch.didf("%s: %d grant(s) taken out, on what the %s auth's generated management no longer serves (%s): the permission engine refuses a role file that grants a resource the application does not serve", rel, len(pruned), d.Auth, strings.Join(pruned, ", "))

	return nil
}

// administratorMailsNoResets brings the description of the role named Administrator among
// a role file's global roles up to the grants a start left it: where it ends saying the
// role mails password reset links, it ends saying the role keeps groups of people.
func administratorMailsNoResets(doc *jsonedit.Doc) []jsonedit.Edit {
	const was, now = ", keeps groups of people, and mails password reset links.", ", and keeps groups of people."
	roles := doc.At("roles", "global")
	if roles == nil || roles.Kind != jsonedit.Array {
		return nil
	}
	for _, role := range roles.Elems {
		name, description := role.Member("name"), role.Member("description")
		if name == nil || name.Value.Str != "Administrator" || description == nil || description.Value.Kind != jsonedit.String {
			continue
		}
		if stem, ok := strings.CutSuffix(description.Value.Str, was); ok {
			return []jsonedit.Edit{jsonedit.SetString(description.Value, stem+now)}
		}
	}

	return nil
}

// removedHandlers are the generated handler files a regeneration removed: the ones
// listed before it and not after.
func removedHandlers(before, after map[string]bool) map[string]bool {
	gone := map[string]bool{}
	for name := range before {
		if !after[name] {
			gone[name] = true
		}
	}

	return gone
}

// pruneGrants takes out of a role file every grant on a resource or a method whose
// generated handler is gone, named by the handler's file, and returns the resources
// whose grants were taken out, each once and in order. A grant is an element of the grants
// of a permission of a role, global or held in a tenant: an object whose resource is the
// resource, however its members are ordered and whatever they nest; it goes with the comma
// that joined it, and no other byte of the file changes. retell, where one is given, brings
// the file's own words up to what is left. A file that carries no such grant is left as it
// is.
func pruneGrants(a *app.App, rel string, gone map[string]bool, retell func(doc *jsonedit.Doc) []jsonedit.Edit) ([]string, error) {
	data, mode, err := readFile(a, rel)
	if err != nil {
		return nil, err
	}
	doc, err := jsonedit.Parse(data)
	if err != nil {
		return nil, err
	}
	var pruned []string
	var edits []jsonedit.Edit
	for _, scope := range []string{"global", domainKey} {
		roles := doc.At("roles", scope)
		if roles == nil || roles.Kind != jsonedit.Array {
			continue
		}
		for _, role := range roles.Elems {
			permissions := role.Member("permissions")
			if permissions == nil || permissions.Value.Kind != jsonedit.Object {
				continue
			}
			for _, p := range permissions.Value.Members {
				if p.Value.Kind != jsonedit.Array {
					continue
				}
				edits = append(edits, removedElements(p.Value, func(grant *jsonedit.Node) bool {
					resource := grant.Member("resource")
					if resource == nil || resource.Value.Kind != jsonedit.String || !gone["zz_gen_"+strcase.ToSnake(resource.Value.Str)+".go"] {
						return false
					}
					pruned = append(pruned, resource.Value.Str)

					return true
				})...)
			}
		}
	}
	if len(pruned) == 0 {
		return nil, nil
	}
	out, err := doc.Apply(edits...)
	if err != nil {
		return nil, err
	}
	if retell != nil {
		told, err := jsonedit.Parse(out)
		if err != nil {
			return nil, err
		}
		if out, err = told.Apply(retell(told)...); err != nil {
			return nil, err
		}
	}
	if err := os.WriteFile(a.Abs(rel), out, mode); err != nil {
		return nil, errors.Wrap(err, "os.WriteFile()")
	}
	sort.Strings(pruned)

	return distinct(pruned), nil
}

// removedElements are the edits that take out of an array the elements remove says go,
// each run of them with the comma that joined it to the elements kept: from the end of the
// kept element before it, or, where it leads the array, up to the kept element after it, or,
// where nothing is kept, everything inside the brackets but what follows the last.
func removedElements(array *jsonedit.Node, remove func(element *jsonedit.Node) bool) []jsonedit.Edit {
	elems := array.Elems
	var edits []jsonedit.Edit
	for i := 0; i < len(elems); {
		if elems[i].Kind != jsonedit.Object || !remove(elems[i]) {
			i++

			continue
		}
		last := i
		for last+1 < len(elems) && elems[last+1].Kind == jsonedit.Object && remove(elems[last+1]) {
			last++
		}
		switch {
		case i > 0:
			edits = append(edits, jsonedit.Edit{Start: elems[i-1].End, End: elems[last].End})
		case last+1 < len(elems):
			edits = append(edits, jsonedit.Edit{Start: elems[i].Start, End: elems[last+1].Start})
		default:
			edits = append(edits, jsonedit.Edit{Start: array.Start + 1, End: elems[last].End})
		}
		i = last + 1
	}

	return edits
}

// distinct drops the repeats of a list, keeping each line where it first stood.
func distinct(items []string) []string {
	seen := make(map[string]bool, len(items))
	out := make([]string, 0, len(items))
	for _, line := range items {
		if seen[line] {
			continue
		}
		seen[line] = true
		out = append(out, line)
	}

	return out
}

// passwordSuites are the tests a new application starts with that prove its password
// sign-in, sign in with a password to prove something else, or name what an auth whose
// directory gives the roles does not have, each with what becomes of it in an
// application whose first auth has no password method. They are written against the
// base's harness and its first auth, so they stop compiling or stop holding with this
// change. The start writes them for the sign-in the auth has (writeSuites), the spec of
// the browser application's login page among them; the change lists the ones it did not
// settle, and says what to do with each before the first compile error is met.
// fate holds for every such start; directory is added where a directory gives the roles
// and application where the application does, and a test with nothing to say of a start
// is left out of it. {auth} stands for the first auth's name.
var passwordSuites = []struct{ file, fate, directory, application string }{
	{file: integrationHarness, fate: "signs a person in by posting a username and a password, which no route takes now; sign in through a method of the auth with the library's simulated sign-in (sessiontest.Browser.SignInThroughDirectory), which runs under -tags skipAuth and skips the test, saying so, under the default build"},
	{file: "test/authz/harness_test.go", fate: "signs each generated authorization case in with a password; sign in the same way the integration harness now does"},
	{file: "test/integration/login_test.go", fate: "proves the password login and its refusals; remove it, and prove the sign-in through each method the auth registers"},
	{
		file: migrateTest, fate: "constructs the auth with the base's settings; give the construction each registration's settings, as the change's lines above say",
		directory: "it also names the first administrator's address by {auth}.AdministratorVariable, which the auth no longer has, so it does not compile: take out the cases that invite or reinvite a first administrator, the refusals of -reinvite-administrator among them, since the command has no such flag now",
	},
	{
		file:      deployTest,
		directory: "holds the first administrator's roles to the role file ({auth}.FirstAdministratorRoles, {auth}.AdministratorRoles), which an auth whose directory gives the roles does not have, so the package's tests do not compile: take TestFirstAdministratorRoles_areInTheRoleFile and TestAdministratorRoles_areHeldByTheFirstAdministrator out, and keep the test that validates the role file",
	},
	{file: loginPageSpec, fate: "answers the methods route with the password method and expects its form; answer it with the methods the auth registers and expect their buttons and no password form"},
}

// noteBaseSuites records, for each of the base's tests the application still carries
// that this start breaks and did not settle, what becomes of it. They are obligations
// the check cannot see whole: a test that signs in with a password still compiles where
// it posts one, and fails when it runs, which the check does not do. So the change lists
// them as left to the author, and is handed on even when the check is clean.
func (d *DirectoryStart) noteBaseSuites(a *app.App, ch *Change, settled map[string]bool) {
	for _, suite := range passwordSuites {
		if settled[suite.file] {
			continue
		}
		if _, err := os.Stat(a.Abs(suite.file)); err != nil {
			continue
		}
		fates := []string{suite.fate, suite.application}
		if d.syncsRoles() {
			fates = []string{suite.fate, suite.directory}
		}
		fates = slices.DeleteFunc(fates, func(fate string) bool {
			return fate == ""
		})
		if len(fates) == 0 {
			continue
		}
		ch.Left = append(ch.Left, suite.file+" "+strings.ReplaceAll(strings.Join(fates, "; "), "{auth}", d.Auth))
	}
	switch {
	case len(ch.Left) == 0:
	case len(settled) > 0:
		ch.LeftNote = fmt.Sprintf("The application's tests were written for the sign-in the %s auth has, which has no password. What the start did not bring to it is yours:", d.Auth)
	default:
		ch.LeftNote = fmt.Sprintf("The tests the application started with were written for a first auth that signs in with a password, and the %s auth has none now. Each of these is yours to bring to the sign-in the auth has, the harness first, since the others sign in through it:", d.Auth)
	}
}

// Meaning explains the start and names the wiring left to do, as it is for a new
// application, whose tests the start writes for the sign-in the auth has.
func (d *DirectoryStart) Meaning() string {
	set, _ := d.suiteSet()

	return d.meaning(set)
}

// MeaningIn is Meaning for the application the start was applied to: it says the tests
// were written where they were, which the integration harness among the application's
// tests shows, and hands them on where they were not.
func (d *DirectoryStart) MeaningIn(a *app.App) string {
	set, _ := d.suiteSet()
	if !exists(a, integrationHarness) {
		set = ""
	}

	return d.meaning(set)
}

// mailboxItem is what a Directory roles start leaves the author to do about the mailbox.
// Such an application invites nobody, and it mails all the same: the sign-in code is the
// second factor of every sign-in the directory does not answer for, and it goes to the
// address on the person's account. A directory that vouches for no address (Microsoft
// Entra ID, and another identity provider whatever its token says of the address) leaves
// the person to give theirs at the first sign-in and to prove it with that code, whatever
// the directory says of a second factor. A deployed environment does not start without
// its mailbox, so the item names the settings that give an environment one.
func (d *DirectoryStart) mailboxItem() string {
	m := d.methods()[0]
	const (
		opens = "Give each deployed environment its mailbox (`APP_MAIL_MAILBOX`, with the secret `APP_MAIL_APP_PASSWORD`) before its first release: a deployed environment does not start without its mailbox. Nobody is invited, and the application mails all the same: a sign-in waits for a code mailed to the person's address unless "
	)
	if m.Kind == app.MethodOIDC {
		// The provider is no organization a deployment declares it administers: its
		// token alone says whether a second factor was passed.
		return opens + "the provider's token says a second factor was passed (its `amr` claim names `mfa`), or the browser is one the person asked to be remembered. Each person's first sign-in waits for one whatever the token says, of a second factor or of their address (`email_verified`): the provider's word confirms no address, so the login page asks the person for theirs where the account holds none, and the code proves it."
	}
	organization, unless := "Workspace", "or"
	first := ""
	if m.Kind == app.MethodAzure {
		organization, unless = "tenant", "the directory's token says a second factor was passed, or"
		first = " Each person's first sign-in waits for one whatever the directory says of a second factor: Microsoft Entra ID vouches for no address, so the login page asks the person for theirs, and the code proves it."
	}
	administered := ""
	fields := m.Fields()
	for i := range fields {
		if f := &fields[i]; f.Name == authpkg.FieldAdministeredTenants || f.Name == authpkg.FieldAdministeredWorkspaces {
			administered = fmt.Sprintf(" (`%s`)", m.Variable(d.Auth, f))
		}
	}

	return fmt.Sprintf("%sthe %s is one the deployment administers%s, %s the browser is one the person asked to be remembered.%s", opens, organization, administered, unless, first)
}

// meaning is the start's account, given the tests it wrote (a tree of suiteFiles, or
// none).
func (d *DirectoryStart) meaning(set string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "The application starts from %s, a shape with no password sign-in, so its first auth, %s, was written again with no password method: no password form on the login page, no forgotten-password link, no password section on a person's account page, and nothing in the generated management that sets, resets or removes a password. ", d.ShapeName, d.Auth)
	if d.syncsRoles() {
		m := d.methods()[0]
		fmt.Fprintf(&b, "It registers one method, %s, through %s, and that directory gives every role, the Super Administrator's included: every sign-in reconciles the person's roles to what the directory asserts, everyone the directory signs in with a role the role file defines becomes a user, nobody is invited, and nothing in the application gives or takes a role. The method stands alone in its auth: a second method would be a second authority over the same people, and impulse check refuses it. ", m.Name, slotSentence(&m))
		b.WriteString("The deployment invites no first administrator for it: nothing in the deployment package, the migrate command or the data level speaks of one, and `impulse add auth` writes the invitation for an auth added later that invites one. A development run signs in the person APP_USERNAME names with the roles APP_ROLES lists, which stand in for the directory's under the session library's skipAuth tag.")
	} else {
		var named []string
		for _, m := range d.methods() {
			if m.Persona() {
				continue
			}
			named = append(named, fmt.Sprintf("%s (%s)", m.Name, slotSentence(&m)))
		}
		fmt.Fprintf(&b, "It registers %s, each open to any organization and to no personal account, with the application giving the roles: a tenant is the directory of whichever organization its founder signs in from, at Google or at Microsoft, and the application's own people come by invitation and accept it through either. Before the application deploys to an environment whose people sign in through Google or Microsoft it is registered with that provider, since each method needs its own client id and secret there; an environment with no client for a method has no button for it. ", strings.Join(named, " and "))
		if d.persona() {
			fmt.Fprintf(&b, "Beside them it registers the persona method, the sign-in of the test environments, which is part of no shape and is registered only where the persona provider is configured: its cast (`pkg/auth/%[1]s/cast.json`) holds one persona, `%[2]s`, with the Super Administrator role and the first administrator's roles. A development run seeds the cast in the bootstrap and signs its administrator in as that persona (`APP_PERSONA_USERNAME`), since an account made ahead with no password is linked to a directory's identity only through the directory of the one tenant it belongs to or by its own invitation; a deployed environment whose placement names the persona provider seeds the same cast and invites no first administrator, and any other invites one, who accepts through Google or Microsoft.", d.Auth, DevelopmentPersona)
		}
	}
	b.WriteString("\n\nLeft to wire:\n\n")
	tests := "Bring the tests to the sign-in the auth has. The change names each of the base's tests that signs in with a password or names what the auth no longer has, with what becomes of it; the harness comes first, since the others sign in through it."
	if set != "" {
		tests = "Read the tests the start wrote. The application's Go tests sign in through the simulated directory, so run them as the Procfile and CI do, with `go test -tags skipAuth ./...`: under the default build the cases that sign in are skipped. The spec of the browser application's login page (`" + loginPageSpec + "`) is the start's too: it answers the methods route with the methods the auth registers, and expects a button for each and no password form. The change lists any test it left as it found it."
	}
	readme := "the development login, the first administrator's password"
	if d.syncsRoles() {
		readme = "the development login, the first administrator's password, and the first administrator a release invites, with the migrate command's `-reinvite-administrator`, which the start took out of the application"
	}
	items := []string{
		tests,
		fmt.Sprintf("Read the role file (`pkg/auth/%s/roles.json`). The grants on what the generated management no longer serves were taken out; read what the roles' descriptions say of passwords, and what the remaining grants give.", d.Auth),
		"Bring the README's account of signing in (" + readme + ") to what the application does now, and the comments that still speak of a password: the generator program's (`cmd/generate/resourcegenerator/generator.go`), the bootstrap's (`cmd/bootstrap/main.go`) and `app/users.go`'s.",
	}
	if d.syncsRoles() {
		items = append(items,
			"Define the roles in the role file and assign them in the directory: nothing is seeded for people who sign in this way, and the development person holds what `APP_ROLES` lists.",
			d.mailboxItem(),
		)
	} else if d.persona() {
		items = append(items,
			fmt.Sprintf("Seed the cast where a deployment takes the seed: in `pkg/deploy/deploy.go`, set `Seeded` on the command to a function that calls `data.%s().SeedCast(ctx, out)`. The migrate command runs it under `-seed`, before it invites a first administrator.", names.Pascal(d.Auth)),
			"Name the persona provider in `placement.json` (a `persona` block with `issuer` and `clientId`) for the environments that sign in as a persona, or leave it out: the method is then registered nowhere but a development run.",
		)
	}
	for i, item := range items {
		fmt.Fprintf(&b, "%d. %s\n", i+1, item)
	}
	b.WriteString("\nData consequence: none; the application is new.\n")

	return b.String()
}
