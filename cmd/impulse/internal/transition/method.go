package transition

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/go-playground/errors/v5"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cast"
	"github.com/impulseframework/impulse/cmd/impulse/internal/authpkg"
	"github.com/impulseframework/impulse/cmd/impulse/internal/check"
	"github.com/impulseframework/impulse/cmd/impulse/internal/lines"
	"github.com/impulseframework/impulse/cmd/impulse/internal/names"
)

// Method adds a sign-in method to an auth the application has: a registration on its
// Auth session, in a file of its own in the auth's package, with its settings read from
// the environment under the registration's variables, declared on every outlet bound to
// the auth so the generated router mounts its routes, and simulated in development
// (skipAuth) when it is a directory method. The login page renders from the methods
// route, so a method declared is a button offered; nothing else about the surface
// changes. The persona method, the sign-in of the test environments, also gets its cast
// (cast.json, the personas the deployment seeds and registers with the persona provider)
// and the file that reads and seeds it (cast.go). An organization's identity provider
// (oidc) is the same library method under the name the application gives the provider. A
// Google, Microsoft or identity-provider method is registered only where its client ID is
// set, so an environment whose deployment gives it no client never offers it.
type Method struct {
	// Auth is the name of the auth the method is added to.
	Auth string
	// Spec is the method: its kind, registration name, authority, slot and account rule.
	Spec authpkg.Method
}

// Command is the impulse command line for the transition.
func (m *Method) Command() string {
	cmd := fmt.Sprintf("impulse add method %s %s", m.Auth, m.Spec.Kind)
	if m.Spec.Kind != app.MethodPassword && (m.Spec.Kind != app.MethodPersona || (m.Spec.Name != "" && m.Spec.Name != authpkg.PersonaRegistration)) {
		cmd += " " + m.Spec.Name
	}
	if m.Spec.Authority != "" && m.Spec.Kind != app.MethodPersona {
		cmd += " --authority " + m.Spec.Authority
	}
	if m.Spec.Slot != "" {
		cmd += " --slot " + m.Spec.Slot
	}
	if m.Spec.UsernameIsEmail {
		cmd += " --username-is-email"
	}
	if m.Spec.Label != "" {
		cmd += " --label " + strconv.Quote(m.Spec.Label)
	}

	return cmd
}

// spec returns the method with its fixed names settled: the password method's, the
// persona method's default name and the application's authority, the one it takes.
func (m *Method) spec() *authpkg.Method {
	s := m.Spec
	s.SettleName()
	if s.Kind == app.MethodPersona && s.Authority == "" {
		s.Authority = app.AuthorityApplication
	}

	return &s
}

// Validate checks the transition against the application before anything is changed:
// the auth exists and constructs an Auth the scan reads, the method is well formed, and
// no method of that registration name is registered yet.
func (m *Method) Validate(a *app.App) error {
	pkg, auth, err := m.target(a)
	if err != nil {
		return err
	}
	spec := m.spec()
	if spec.Directory() && spec.Authority == "" {
		return errors.Newf("the %s method needs --authority: directory (the directory's roles are synchronized at every sign-in and roles it does not name are removed) or application (roles are assigned in the application)", spec.Name)
	}
	if err := spec.Validate(); err != nil {
		return err
	}
	for i := range auth.Methods {
		if auth.Methods[i].Name == spec.Name {
			return errors.Newf("%s: the %s auth registers %s already (%s:%d)", pkg.Dir, m.Auth, spec.Name, auth.Methods[i].File, auth.Methods[i].Line)
		}
	}
	// A registration whose directory writes the roles stands alone on its auth: the
	// directory is then the authority for everyone the auth holds, and a second way in
	// would be a second authority over the same people.
	for i := range auth.Methods {
		if r := &auth.Methods[i]; r.Authority == app.AuthorityDirectory {
			return errors.Newf("%s:%d: the %s auth's %s method %s writes the roles from its directory and stands alone on its auth: a second method would be a second authority over the same people. Add the %s method on an auth of its own (impulse add auth), or register %s with DisableRoleSync and declare it without .SyncsRoles() so the application assigns the roles", r.File, r.Line, m.Auth, r.Kind, r.Name, spec.Name, r.Name)
		}
	}
	if spec.SyncsRoles() && len(auth.Methods) > 0 {
		return errors.Newf("%s: the %s auth registers %d method(s) already, and a registration whose directory writes the roles stands alone on its auth: the directory would be the authority for everyone the auth holds. Add the %s method on an auth of its own (impulse add auth %s-%s --method %s:%s --authority directory), or take --authority application so the application assigns the roles", pkg.Dir, m.Auth, len(auth.Methods), spec.Name, m.Auth, spec.Name, spec.Kind, spec.Name)
	}
	if _, err := os.Stat(a.Abs(path.Join(pkg.Dir, spec.Name+".go"))); err == nil {
		return errors.Newf("%s/%s.go already exists", pkg.Dir, spec.Name)
	}

	return nil
}

// target finds the auth package and the Auth construction the method goes on.
func (m *Method) target(a *app.App) (*app.AuthPackage, *app.Auth, error) {
	for i := range a.AuthPackages {
		p := &a.AuthPackages[i]
		if p.Name != m.Auth {
			continue
		}
		for j := range a.Auths {
			if path.Dir(a.Auths[j].File) == p.Dir {
				return p, &a.Auths[j], nil
			}
		}

		return nil, nil, errors.Newf("%s: the %s auth constructs no session.NewAuth the scan reads, so a method cannot be registered on it", p.Dir, m.Auth)
	}

	return nil, nil, errors.Newf("no auth package pkg/auth/%s; the auths are %s (impulse add auth adds one)", m.Auth, authNames(a))
}

// Apply makes the deterministic half: the method's file, the Auth file's field,
// registration and settings, the data level's variables, the outlets' declarations, and
// the development environment for a directory method.
// Last, the README's opening is told again for the application the change leaves
// (retellingOpening).
func (m *Method) Apply(ctx context.Context, a *app.App, exec check.Execer) (*Change, error) {
	return retellingOpening(a, func() (*Change, error) {
		return m.apply(ctx, a, exec)
	})
}

// apply is Apply before the README's opening is told again.
func (m *Method) apply(ctx context.Context, a *app.App, exec check.Execer) (*Change, error) {
	if err := m.Validate(a); err != nil {
		return nil, err
	}
	pkg, auth, err := m.target(a)
	if err != nil {
		return nil, err
	}
	spec := m.spec()
	ch := &Change{Command: m.Command()}
	pkgSpec := &authpkg.Spec{Module: modulePath(a), AuthDir: path.Dir(pkg.Dir), Name: m.Auth, Methods: []authpkg.Method{*spec}}
	if auth.Opening != "" {
		pkgSpec.IdentityDir = identityDirOf(a, auth.Opening)
	}
	if err := m.writeFile(a, pkg, pkgSpec, ch); err != nil {
		return nil, err
	}
	if spec.Persona() {
		if err := m.writeCast(a, pkg, pkgSpec, ch); err != nil {
			return nil, err
		}
	}
	if err := m.editAuth(a, auth, spec, ch); err != nil {
		return nil, err
	}
	if spec.Directory() {
		if err := m.editConfig(a, pkg, spec, ch); err != nil {
			return nil, err
		}
	}
	if err := m.declare(a, pkg, spec, ch); err != nil {
		return nil, err
	}
	if spec.Directory() {
		if err := tagProcfile(a, m.Auth, ch); err != nil {
			return nil, err
		}
		if err := writeMethodEnv(a, m.Auth, spec, m.callback(a, pkg, spec), ch); err != nil {
			return nil, err
		}
		slotHandoff(ch, servedElsewhere(a, servingSites(a, pkg.Path)), m.Auth, spec, boundCallback(a, pkg.Path, spec.Name))
		declarationHandoff(ch, a, spec)
	}
	if err := generate(ctx, a, exec, ch, "go generate ./... failed; fix the cause and run it:", "ran go generate ./..., so the router mounts the method's routes and the login page offers it"); err != nil {
		return nil, err
	}

	return ch, nil
}

// writeFile renders the method's file into the auth package.
func (m *Method) writeFile(a *app.App, pkg *app.AuthPackage, pkgSpec *authpkg.Spec, ch *Change) error {
	data, err := authpkg.MethodFile(pkgSpec, &pkgSpec.Methods[0])
	if err != nil {
		return err
	}
	rel := path.Join(pkg.Dir, pkgSpec.Methods[0].Name+".go")
	if err := writeNew(a, rel, string(data)); err != nil {
		return err
	}
	spec := &pkgSpec.Methods[0]
	shape := ""
	if spec.Directory() {
		shape = fmt.Sprintf(" (%s, %s, role membership the %s's)", spec.Kind, slotSentence(spec), spec.Authority)
	} else if s := passwordShape(spec); s != "" {
		shape = " (" + s + ")"
	}
	registers := "register" + spec.Pascal()
	if pkgSpec.IdentityDir != "" {
		registers = "Settings.Register" + spec.Pascal()
	}
	ch.didf("%s: the %s method%s: its registration constant, its settings, and %s, which registers it on the Auth", rel, spec.Name, shape, registers)

	return nil
}

// writeCast writes the persona method's cast: cast.json, empty until the agent fills it,
// since a cast is the application's own and nothing stands in for it, and cast.go, which
// embeds it, reads it and seeds it. Where the application has the migrate command's test,
// the hand-off names its -seed case, which the seed changes: what the case must expect
// depends on the cast and on Seeded, which are the agent's to write, so it is not edited.
func (m *Method) writeCast(a *app.App, pkg *app.AuthPackage, pkgSpec *authpkg.Spec, ch *Change) error {
	castGo, err := authpkg.CastFile(pkgSpec, &pkgSpec.Methods[0])
	if err != nil {
		return err
	}
	if err := writeNew(a, path.Join(pkg.Dir, authpkg.CastGoFile), string(castGo)); err != nil {
		return err
	}
	if err := writeNew(a, path.Join(pkg.Dir, cast.CastFile), emptyCast); err != nil {
		return err
	}
	ch.didf("%s/%s and %s/%s: the cast of the persona sign-in, empty, and the file that embeds it, reads it (Cast) and seeds its accounts (SeedCast)", pkg.Dir, cast.CastFile, pkg.Dir, authpkg.CastGoFile)
	ch.skipf("%s/%s: name the personas (login, name, email, roles from roles.json); impulse check and bedrock check refuse an empty cast (persona-cast), since a persona sign-in with nobody to sign in as deploys nothing useful", pkg.Dir, cast.CastFile)
	ch.skipf("pkg/deploy/deploy.go: seed the cast under -seed by setting Seeded on the command, a function that calls data.%s().SeedCast(ctx, out), so the environments that take the seed hold the personas' accounts for the sign-in to link, and one whose cast gives a persona the Super Administrator role invites no first administrator and needs no mailbox. A persona seeded earlier is given the roles its entry names that it does not hold, each said on out, and nothing is taken: a role that left the cast stays on the account", names.Pascal(m.Auth))
	ch.skipf("%s: seed the cast in development too by setting AfterLogins on the bootstrap, a function that calls data.%s().SeedCast(ctx, out), so a development run holds the cast's accounts and the Persona button's page lists them", bootstrapMain, names.Pascal(m.Auth))
	if exists(a, migrateTest) {
		ch.skipf("%s: %s", migrateTest, m.seedCaseNote("Seeded", "-seed", "the case for a database where somebody already holds the role"))
	}
	ch.skipf("placement.json: name the persona provider under persona ({\"issuer\": the provider's URL, \"clientId\": the application's client ID root, both from the provider's registration of the application}), so bedrock sets %s in the first environment and its pull requests, derives %s and %s, and registers each deployment with the provider after traffic; without it the method is registered nowhere", methodVariables(m.Auth, &pkgSpec.Methods[0])[0], methodVariables(m.Auth, &pkgSpec.Methods[0])[1], methodVariables(m.Auth, &pkgSpec.Methods[0])[2])

	return nil
}

// seedCaseNote says how the migrate command's -seed case follows the seed once Seeded
// seeds the auth's cast. seeded and seedFlag are the command's field and flag as the
// text names them, and holderCase the test's case whose output the run then ends with.
func (m *Method) seedCaseNote(seeded, seedFlag, holderCase string) string {
	return fmt.Sprintf("once %s seeds the cast, the %s case expects what the run then does. Where the cast gives a persona the Super Administrator role, the %s auth invites nobody, so the run ends 0 (unless another auth still invites its first administrator) and prints the seed's lines, one for each role given, then the line %s expects: the case expects that output in place of the refusal for want of a mailbox. Where the cast gives the role to nobody, the case stands", seeded, seedFlag, m.Auth, holderCase)
}

// emptyCast is the cast file as written: no persona yet.
const emptyCast = "{\n  \"personas\": []\n}\n"

// passwordShape names what the password method takes beyond the default for a report:
// the username as the address, or nothing.
func passwordShape(m *authpkg.Method) string {
	if m.UsernameIsEmail {
		return "the sign-in name is the address"
	}

	return ""
}

// slotSentence names a method's organization slot for a report.
func slotSentence(m *authpkg.Method) string {
	if m.Persona() {
		return "the persona provider"
	}
	if m.Kind == app.MethodOIDC {
		return "one organization's identity provider"
	}
	switch m.Slot {
	case "", authpkg.SlotOne:
		if m.Kind == app.MethodGoogle {
			return "one Workspace"
		}

		return "one tenant"
	case authpkg.SlotListed:
		if m.Kind == app.MethodGoogle {
			return "named Workspaces"
		}

		return "named tenants"
	case authpkg.SlotAny:
		if m.Kind == app.MethodGoogle {
			return "any Google account"
		}

		return "any tenant"
	case authpkg.SlotPersonal:
		return "Microsoft personal accounts"
	case authpkg.SlotOnePersonal:
		return "one tenant and personal accounts"
	case authpkg.SlotAnyPersonal:
		return "any tenant and personal accounts"
	case authpkg.SlotAnyWorkspace:
		return "any Workspace"
	case authpkg.SlotMixed:
		return "one Workspace and any Google account"
	default:
		return m.Slot
	}
}

// editAuth adds the method to the Auth file: a directory method's settings field and the
// login page for the first directory method, each added on the file's syntax tree
// (app.AddStructField). The package comment is left as it is: it says who the auth's
// people are and that each method is its own file, which holds whatever methods the auth
// has. No method keeps a handle: the session library's Auth answers its handlers, a directory method's by its
// registration's name (session.Auth.SignInHandlers). An auth opened through its generated
// opening registers the method there, through the Register method the method's file
// declares on Settings, once go generate has written the opening again from the generate
// program's declaration; New is left as it is. An auth that opens itself is told what to
// write by hand.
func (m *Method) editAuth(a *app.App, auth *app.Auth, spec *authpkg.Method, ch *Change) error {
	rel := auth.File
	edited, mode, err := readFile(a, rel)
	if err != nil {
		return err
	}
	if spec.Directory() {
		edited, err = app.AddStructField(rel, edited, "Settings", fmt.Sprintf("// %s is the %s registration's settings: how the application is known to\n// %s, read from the environment (%s).\n%s %s", spec.Pascal(), spec.Name, spec.Provider(), strings.Join(methodVariables(m.Auth, spec), ", "), spec.Pascal(), spec.SettingsType()))
		if err != nil {
			return err
		}
		edited, err = app.AddStructField(rel, edited, "Settings", "// LoginURL is the browser page a refused or waiting sign-in returns to, with the\n// reason as a code in the query (?code=, never text, or ?pending= for a sign-in that\n// waits): the login page of the surface that binds to this auth.\nLoginURL string")
		if err != nil {
			return err
		}
	}
	if err := os.WriteFile(a.Abs(rel), edited, mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	if auth.Opening == "" {
		ch.didf("%s: the %s method%s", rel, spec.Name, settingsNote(spec))
		ch.skipf("%s: New opens the %s auth itself (it calls no generated opening, <name>identity.Open), so the %s method is not registered; register it in New after the Auth is built, before the first request: %s", rel, m.Auth, spec.Name, handRegistration(spec, auth.Var))

		return nil
	}
	ch.didf("%s: the generated opening (%s.Open) registers the %s method through Settings.Register%s, which the method's file declares%s", rel, path.Base(auth.Opening), spec.Name, spec.Pascal(), settingsNote(spec))

	return nil
}

// handRegistration is the call that registers a method on an Auth an application opens
// itself, as the method's file is written for such an auth: its register function, over
// the Auth (named as New names it) and, for a directory method, the auth's permission
// engine and settings.
func handRegistration(spec *authpkg.Method, session string) string {
	if session == "" {
		session = "authSession"
	}
	if spec.Directory() {
		return fmt.Sprintf("register%s(%s, accessClient, settings)", spec.Pascal(), session)
	}

	return fmt.Sprintf("register%s(%s)", spec.Pascal(), session)
}

// identityDirOf is the tree an auth's generated identity package is written into,
// root-relative, from the package's import path (<module>/<tree>/<name>identity): the
// IdentityDir the auth package is rendered with, which makes its methods register
// through the opening.
func identityDirOf(a *app.App, identityPackage string) string {
	return strings.TrimPrefix(path.Dir(identityPackage), modulePath(a)+"/")
}

func settingsNote(spec *authpkg.Method) string {
	if !spec.Directory() {
		return ""
	}

	return ", and Settings carries its " + spec.SettingsType() + " and the LoginURL"
}

func lowerFirst(s string) string {
	if s == "" {
		return ""
	}

	return strings.ToLower(s[:1]) + s[1:]
}

// editConfig reads the method's settings from the environment on the data level: the
// environment struct gains the registration's variables, and the auth's Settings
// literal gains the method's settings and, when it has none yet, the login page: that of
// the browser application the auth is served on, as the login-pages check reads it, or
// /login, left for the agent, where no one browser application serves the auth. The
// literal is in the auth's settings function on the environment struct
// (<auth>Settings, the skeleton's shape), or inline in NewDataConfiguration in an
// application composed before the function; the did line says which.
func (m *Method) editConfig(a *app.App, pkg *app.AuthPackage, spec *authpkg.Method, ch *Change) error {
	rel, data, mode, err := findDeclaringFile(a, "DataConfiguration")
	if err != nil {
		return err
	}
	if rel == "" {
		ch.skipf("no file declares a DataConfiguration struct, so the %s method's settings (%s) are not read from the environment; read them where the %s auth is constructed and pass them in %s.Settings.%s", spec.Name, strings.Join(methodVariables(m.Auth, spec), ", "), m.Auth, m.Auth, spec.Pascal())

		return nil
	}
	structName := localStructOf(rel, data, dataConstructor, "env")
	if structName == "" {
		ch.skipf("%s: no environment struct (env := &T{}) to add the %s method's variables to; read %s and pass them in %s.Settings.%s", rel, spec.Name, strings.Join(methodVariables(m.Auth, spec), ", "), m.Auth, spec.Pascal())

		return nil
	}
	literal, edited, err := addMethodEnv(rel, data, structName, m.Auth, spec)
	if err != nil {
		return err
	}
	place := settingsPlace(rel, edited, structName, m.Auth)
	page, served := servedLoginPage(a, pkg.Path)
	if !served {
		page = unservedLoginPage
	}
	passed, err := place.add(edited, fmt.Sprintf("LoginURL: %q", page))
	reads := fmt.Sprintf("%s: %s reads the %s auth's %s registration from %s", rel, structName, m.Auth, spec.Name, strings.Join(methodVariables(m.Auth, spec), ", "))
	switch {
	case errors.Is(err, app.ErrNoAnchor):
		ch.didf("%s", reads)
		ch.skipf("%s: %s has no %sSettings method and NewDataConfiguration builds no %s.Settings{...} literal, so the %s method's settings are read into %s but not passed; set %s.Settings.%s from them", rel, structName, m.Auth, m.Auth, spec.Name, structName, m.Auth, spec.Pascal())
	case err != nil:
		return err
	default:
		added := !bytes.Equal(passed, edited)
		edited, err = place.add(passed, spec.Pascal()+": "+m.Auth+"."+literal)
		if err != nil {
			return err
		}
		ch.didf("%s, and %s passes them", reads, place.name)
		switch {
		case added && served:
			ch.didf("%s: LoginURL is %s, the login page of the browser application the %s auth is served on", rel, page, m.Auth)
		case added:
			ch.skipf("%s: LoginURL is set to /login when the construction had none; make it the login page of the surface bound to the %s auth", rel, m.Auth)
		}
	}
	if err := os.WriteFile(a.Abs(rel), edited, mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}

	return nil
}

// addMethodEnv adds the method's variables to the environment struct, each a field
// named <Auth><Method><Field> under the registration's variable, and returns the
// method's settings literal reading them (<Pascal>Settings{Field: env.<...>, ...}) and
// the edited source.
func addMethodEnv(rel string, src []byte, structName, auth string, spec *authpkg.Method) (literal string, edited []byte, err error) {
	edited = src
	authPascal := names.Pascal(auth)
	var b strings.Builder
	fmt.Fprintf(&b, "%s{\n", spec.SettingsType())
	fields := spec.Fields()
	// The fields' tags align: the application's lint (tagalign) wants a second tag at one
	// column across the block, so the secret marker is padded past the longest env tag.
	longest := 0
	for i := range fields {
		longest = max(longest, len(fmt.Sprintf("env:%q", spec.Variable(auth, &fields[i]))))
	}
	for i := range fields {
		f := &fields[i]
		envTag := fmt.Sprintf("env:%q", spec.Variable(auth, f))
		field := fmt.Sprintf("%s%s%s string `%s%s`", authPascal, spec.Pascal(), f.Name, envTag, secretTag(f, longest-len(envTag)))
		if i == 0 {
			field = fmt.Sprintf("// The %s auth's %s registration (pkg/auth/%s/%s.go): %s, under the registration's\n// variables (APP_<AUTH>_<REGISTRATION>_*). Under the session library's skipAuth build tag\n// the directory is simulated and only what the simulated sign-in presents is read.\n", auth, spec.Name, auth, spec.Name, fieldsSentence(spec)) + field
		}
		edited, err = app.AddStructField(rel, edited, structName, field)
		if err != nil {
			return "", nil, err
		}
		fmt.Fprintf(&b, "\t%s: env.%s%s%s,\n", f.Name, authPascal, spec.Pascal(), f.Name)
	}
	b.WriteString("}")

	return b.String(), edited, nil
}

// secretTag is the secret marker a credential field carries, set pad spaces further
// from its env tag than the one space between tags, so it aligns with the block's.
func secretTag(f *authpkg.Field, pad int) string {
	if f.Secret {
		return strings.Repeat(" ", pad+1) + `secret:"true"`
	}

	return ""
}

// fieldsSentence lists a method's settings for a comment.
func fieldsSentence(spec *authpkg.Method) string {
	fields := spec.Fields()
	parts := make([]string, 0, len(fields))
	for i := range fields {
		parts = append(parts, fields[i].Doc)
	}

	return strings.Join(parts, "; ")
}

// methodVariables lists a method's environment variables.
func methodVariables(auth string, spec *authpkg.Method) []string {
	fields := spec.Fields()
	vars := make([]string, 0, len(fields))
	for i := range fields {
		vars = append(vars, spec.Variable(auth, &fields[i]))
	}

	return vars
}

// declare adds the method's declaration to every outlet bound to the auth in the
// generator programs, so the generated router mounts its routes and the methods route
// offers it.
func (m *Method) declare(a *app.App, pkg *app.AuthPackage, spec *authpkg.Method, ch *Change) error {
	declaration := spec.Declaration()
	edited := 0
	var files []string
	for _, g := range a.SiteGenerators() {
		src, mode, err := readFile(a, g.File)
		if err != nil {
			return err
		}
		out, n, err := app.AddAuthMethod(g.File, src, pkg.Path, spec.Name, declaration)
		if err != nil {
			return err
		}
		if n == 0 {
			continue
		}
		if err := os.WriteFile(a.Abs(g.File), out, mode); err != nil {
			return errors.Wrap(err, "os.WriteFile()")
		}
		edited += n
		files = append(files, g.File)
	}
	if edited == 0 {
		ch.skipf("no outlet declares Auth(%q, ...), so the %s method's routes are mounted nowhere; add %s to the Auth option of the outlet that serves the %s auth, or bind one with impulse add outlet", pkg.Path, spec.Name, declaration, m.Auth)

		return nil
	}
	ch.didf("%s: %s declared on %d outlet Auth option(s) bound to the %s auth, so the generated router mounts user/%s/login%s and the methods route offers it%s", strings.Join(files, ", "), declaration, edited, m.Auth, spec.Name, callbackNote(spec), configuredNote(spec))
	if spec.Kind == app.MethodOIDC {
		ch.didf("%s", wordsLine(strings.Join(files, ", "), spec))
	}

	return nil
}

// wordsLine says what people read for an organization's identity provider and names the
// file that holds the words: the generator program, on the method's declaration. The
// registration name is the key in routes, variables and stored links, and is never what
// a person should have to read.
func wordsLine(files string, spec *authpkg.Method) string {
	if spec.Label != "" {
		return fmt.Sprintf("%s: people read the %s method as %q, on the login page's button (Sign in with %s) and in the lists of a person's ways to sign in; the words are the declaration's .Labeled(%q), so change them there and run go generate ./...", files, spec.Name, spec.Label, spec.Label, spec.Label)
	}

	return fmt.Sprintf("%s: people read the %s method as %q, words made from its registration name, on the login page's button (Sign in with %s) and in the lists of a person's ways to sign in; to show the provider's own name, chain .Labeled(\"<words>\") on the declaration (generation.OIDCMethod(%q).Labeled(\"Lakeside ID\")) and run go generate ./...", files, spec.Name, spec.DefaultWords(), spec.DefaultWords(), spec.Name)
}

func callbackNote(spec *authpkg.Method) string {
	switch spec.Kind {
	case app.MethodAzure:
		return ", the callback and the front-channel logout"
	case app.MethodGoogle, app.MethodOIDC, app.MethodPersona:
		return " and the callback"
	default:
		return ""
	}
}

// configuredNote qualifies the routes of a method the Auth registers only where the
// deployment configures it: the generated router mounts and offers them where the persona
// provider is configured (the issuer set) or the registration has a client ID, nowhere
// else.
func configuredNote(spec *authpkg.Method) string {
	switch spec.Kind {
	case app.MethodPersona:
		return ", where the provider is configured"
	case app.MethodAzure, app.MethodGoogle, app.MethodOIDC:
		return ", where the registration has a client ID"
	default:
		return ""
	}
}

// Meaning explains the method and names the wiring left to do.
func (m *Method) Meaning() string {
	spec := m.spec()
	var b strings.Builder
	fmt.Fprintf(&b, "A sign-in method is a registration on an auth's Auth session: the %[1]s auth now offers %[2]s beside its other methods, in `pkg/auth/%[1]s/%[3]s.go`, which holds the registration's constant, its settings, its handlers and the `register%[4]s` call New makes before the first request. ", m.Auth, methodSentence(spec), spec.Name, spec.Pascal())
	switch {
	case spec.Persona():
		b.WriteString("It is the sign-in of the test environments: the method is registered only where the persona provider is configured (an empty issuer leaves it unregistered, so a later environment never offers it and nothing in the build differs between environments), the application is a public client of the provider with PKCE and no secret, a person who signed in to the provider picks a persona of this deployment's cast and comes back as that persona, and the method is left invite only, linking the persona's identity to the account the migrate command seeded under its login. Role membership stays the application's: the provider says which persona signed in and the cast says what it may do. ")
		fmt.Fprintf(&b, "The data level reads its settings from the environment under the registration's variables (%s), which bedrock sets in the first environment and its pull requests from the placement's persona block and leaves empty beyond them, and the Procfile builds with the session library's `skipAuth` tag, %s", strings.Join(methodVariables(m.Auth, spec), ", "), developmentPage("the provider", spec))
	case spec.Directory():
		if spec.Kind == app.MethodOIDC {
			fmt.Fprintf(&b, "It signs in through %s, a provider known by its issuer alone, such as Okta or Keycloak: the provider is named in the registration's settings and its registration in the method file, so it serves the whole application and changes with a release. A sign-in whose token says a second factor was used (its `amr` claim names `mfa`) carries that proof, and any other is asked for the sign-in code the Auth mails. ", slotSentence(spec))
		} else {
			fmt.Fprintf(&b, "Its organization slot is %s, which is how wide the method is. ", slotSentence(spec))
		}
		if spec.Authority == AuthorityDirectory {
			b.WriteString("Role membership is the directory's: every sign-in reconciles the person's roles to what the directory asserts and removes any it does not name, so nothing in the application assigns roles in this store for people who sign in this way. ")
		} else {
			b.WriteString("Role membership stays the application's: the directory proves who someone is and the application decides what they may do. ")
		}
		b.WriteString("The method is registered only where its client ID is set (the session library registers nothing for an empty client ID, whatever the registration's other settings hold, and the method file holds no check of its own), so an environment whose deployment gives the registration no client has no button for it on the login page and no route, and nothing in the build differs between environments. ")
		fmt.Fprintf(&b, "The data level reads its settings from the environment under the registration's variables (%s), the convention bedrock supplies them under per environment, and the Procfile builds with the session library's `skipAuth` tag, %s", strings.Join(methodVariables(m.Auth, spec), ", "), developmentPage("the directory", spec))
		b.WriteString("The environment template sets a placeholder client ID, since the rule holds under the tag too. ")
	}
	b.WriteString("Every outlet bound to the auth declares the method on its `Auth` option, so the generated router mounts its routes and the methods route the login page renders from offers it; a person is one user whichever way they sign in, linked to the identity the directory verifies.\n\nLeft to wire:\n\n")
	items := []string{
		fmt.Sprintf("Look at the login page. The surface bound to the %s auth renders its sign-in methods from `GET <prefix>/user/methods`; a page on the library's login component (the skeleton's) offers %s by itself, and a page that lists the methods itself gains the %s button (`<prefix>/user/%s/login?returnUrl=<page>`)%s.", m.Auth, spec.Name, spec.Name, spec.Name, passwordFormNote(spec)),
	}
	switch {
	case spec.Persona():
		items = append(items,
			fmt.Sprintf("Name the cast in `pkg/auth/%s/cast.json`: each persona's login, name, email and roles (roles the role file defines; a global role is held in the global partition, a domain role in every tenant domain). The deploy registers the cast with the provider, the picker shows it, and the migrate command seeds its accounts.", m.Auth),
			fmt.Sprintf("Seed the cast in `pkg/deploy/deploy.go`: set `Seeded` on the command to a function that calls `data.%[1]s().SeedCast(ctx, out)`. The migrate command runs it under `-seed`, once the data level is open and before it invites a first administrator, so the environments that take the seed hold the personas' accounts for the sign-in to link. The first administrator is invited while nobody of the auth holds the Super Administrator role, so an environment whose cast gives a persona that role invites nobody and needs no mailbox; one whose cast gives it to nobody invites, and needs the address and the mailbox. A persona seeded earlier is given the roles its entry names that it does not hold, each said on `out`, and nothing is taken: a role that left the cast stays on the account. Seed it in development too: set `AfterLogins` on the bootstrap in `cmd/bootstrap/main.go` to a function that calls `data.%[1]s().SeedCast(ctx, out)`, so a development run holds the cast's accounts and the Persona button's page lists them.", names.Pascal(m.Auth)),
			"Bring the migrate command's test (`"+migrateTest+"`, where the application has one) up to the seed: "+m.seedCaseNote("`Seeded`", "`-seed`", "its case for a database where somebody already holds the role")+".",
			"Name the provider in `placement.json`: a `persona` block with `issuer` (the provider's URL) and `clientId` (the application's client ID root), both from the provider's registration of the application. bedrock sets the issuer in the first environment and its pull requests and derives the deployment's client ID and the callback; the method is registered nowhere without the block, and `bedrock check` says so.",
			fmt.Sprintf("Prove it under `-tags skipAuth` with the library's simulated sign-in (`sessiontest.Browser.SignInThroughDirectory`), naming the %s registration and a persona's login; in a pull-request environment, open the login page, sign in through the provider as a persona, and read the persona's roles on the user page.", spec.Name),
		)
	case spec.Directory():
		items = append(items,
			fmt.Sprintf("Register it with %s and fill in %s in the environment template, with the client ID in the placeholder's place and the redirect URL the browser-facing callback under the prefix of the outlet bound to the auth (`<base>/<the outlet's prefix>/user/%s/callback`); drop the `skipAuth` tag to sign in through the directory for real. An environment with no client ID for the registration has no button for the method.", spec.Provider(), strings.Join(methodVariables(m.Auth, spec), ", "), spec.Name),
			fmt.Sprintf("Prove it under `-tags skipAuth` with the library's simulated sign-in (`sessiontest.Browser.SignInThroughDirectory`), naming the %s registration.", spec.Name),
		)
		if spec.Authority == AuthorityDirectory {
			items = append(items, "Seed no roles for people who sign in this way; define the roles in the role file and assign them in the directory. The declaration chains `.SyncsRoles()` (the method file's `RoleSync`), so the generated management shows these people's roles as the directory's and never writes them.")
		}
		if spec.Kind == app.MethodOIDC {
			items = append(items, wordsItem(spec))
		}
		if spec.Kind == app.MethodOIDC && spec.Authority == AuthorityDirectory {
			items = append(items, "Have the provider send the roles. The method reads a person's roles from the ID token's `roles` claim, a list of role names at the top level of the token, and nowhere else: set the provider up to add that claim for this client (a custom claim on Okta, a mapper on Keycloak), with the names the role file defines. A sign-in whose token names no role the file defines is refused.")
		}
		if !spec.SyncsRoles() {
			items = append(items, signUpItem(m.Auth))
		}
	default:
		items = append(items,
			fmt.Sprintf("Give the %s auth its development logins with passwords in the bootstrap identities (a `password` for each entry of its list in `cmd/bootstrap/users.json`, and `Passwords: true` on the list's element of the bootstrap's `Logins`), and the test harness a login that posts to `user/password/login`.", m.Auth),
			signUpItem(m.Auth),
		)
		if spec.UsernameIsEmail {
			items = append(items, fmt.Sprintf("Mind the sign-in name. The %s auth's password method takes the person's email address as the username (`session.UsernameIsEmail()`, and `.UsernameIsEmail()` on the declaration), so the generated management derives the address from the username and carries no method that renames a user or sets an address by hand; the session library renames the user when a verified change of address completes, and the roles, which are held by the id of the account, stay as they are; the development logins and the first administrator are addresses.", m.Auth))
		}
	}
	for i, item := range items {
		fmt.Fprintf(&b, "%d. %s\n", i+1, item)
	}
	b.WriteString("\nData consequence: none. An existing person who signs in through the new method is linked to their user when the sign-in finds them under the name the directory presents (or confirms the link with their password; a person who has no password and has never signed in, in an application whose tenants have directories, is linked only through the directory of the one tenant they belong to or with their own invitation). A newcomer needs an invitation until an administrator opens the method to sign-up, unless the method's directory gives the roles, which admits everyone the directory signs in.\n")

	return b.String()
}

// wordsItem is the brief's item for what people read for an organization's identity
// provider: the words the method was added with, or, when none were given, the words
// made from its registration name and where the provider's own name goes. The file is
// named by the change's own line (wordsLine), written where an outlet declares the auth.
func wordsItem(spec *authpkg.Method) string {
	if spec.Label != "" {
		return fmt.Sprintf("Read the method's name where people do. The login page's button says \"Sign in with %[1]s\", and the lists of a person's ways to sign in name the method the same way. The words are the declaration's `.Labeled(%[2]q)` in the generator program (the change's lines above name the file, where an outlet declares the auth): change them there and run `go generate ./...`. The registration name (`%[3]s`) stays the key in the routes, the variables and the stored links, whatever the words are.", spec.Label, spec.Label, spec.Name)
	}

	return fmt.Sprintf("Give the method the name its people know. Nothing said what to call the provider, so the login page's button says \"Sign in with %[1]s\", words made from the registration name, and the lists of a person's ways to sign in say the same. Chain `.Labeled(\"<words>\")` on the method's declaration in the generator program (`generation.OIDCMethod(%[2]q).Labeled(\"Lakeside ID\")`; the change's lines above name the file, where an outlet declares the auth) and run `go generate ./...`; adding the method with `--label \"<words>\"` writes the same. The registration name (`%[2]s`) stays the key in the routes, the variables and the stored links, whatever the words are.", spec.DefaultWords(), spec.Name)
}

// signUpItem is the brief's item for an auth whose roles the application assigns: every
// method starts invite only, and who may open one to sign-up is a grant in the role
// file, on the methods the generator emits for the choice.
func signUpItem(auth string) string {
	pascal := names.Pascal(auth)

	return fmt.Sprintf("Decide who may open a sign-in method to sign-up. Every method of the %[1]s auth starts invite only: a person with no account signs in once they follow an invitation, and the generated management of the %[1]s auth sends it (the `Invite%[2]sUser` method), so grant Execute on it to the role that invites in the role file, with List on `%[2]sGivableRoles` and the fields its dialog filters by (`method`, and in an application with tenants `domain` and `everyDomain`), the roles its dialog offers that role to give. Whether a method admits a person with no invitation is chosen in the running application, for each method, on the application's Sign-in page: `Open%[2]sSignUp` opens one, after a warning that says who that admits for a method this wide, and `Make%[2]sInviteOnly` closes it again. Grant List on `%[2]sSignInMethods` to the roles that may see the choice, and Execute on the two methods to the role that may make it; a role without the grant sees no action. Without tenants a person who signs up gets the default role the method was opened with, picked from `%[2]sSignUpRoles` (grant List on it beside the method); with tenants they hold no role and create a tenant of their own through the generated create-your-tenant route, which refuses while no method is open. The password method's sign-up routes (`user/sign-up`, `/open`, `/complete`) are served whenever the auth has the method, and answer 404 while it is invite only.", auth, pascal)
}

// mailItem is the brief's item for the mail an auth sends: the sender it shares with the
// other auths and the login page its links open, and, where the generated management
// invites the auth's people (invites: its roles are the application's), the grants an
// invitation is sent, seen and withdrawn by. An auth whose roles a directory writes has
// no invite method and invites nobody: the item names its address verifications alone,
// and no grant.
func mailItem(auth, outlet string, invites bool) string {
	mails, grants := "its address verifications", "."
	if invites {
		mails = "its invitations and address verifications"
		grants = fmt.Sprintf("; grant the role that invites Execute on `Invite%[1]sUser` in the role file, List on `%[1]sListedMailLinks` to see the invitations that stand, and Execute on `Withdraw%[1]sInvitation` to withdraw one.", names.Pascal(auth))
	}

	return fmt.Sprintf("Mail. The %[1]s auth mails %[4]s through the application's sender, which the data level hands every auth (`Settings.Mail`: the log in development, where nothing is sent and a developer follows the link from the log, and the Google Workspace relay where the deployment names a mailbox, `APP_MAIL_MAILBOX`, its app password `APP_MAIL_APP_PASSWORD` and, where the mail is from an alias of that account rather than the account itself, `APP_MAIL_FROM`), and every link opens the login page `Settings.MailLoginURL` names: the command sets it to the %[2]s outlet's login page, the application's public address (`APP_PUBLIC_URL`) and the outlet's login path, where the outlet serves a browser application (in an application of several sites the address is the outlet's site's own, `APP_PUBLIC_URL_<SITE>`, which the command declares on the data level and sets in the environment template, so the link opens that site whichever process mails it, and the auth the outlet declared before is given the address of a site that still signs it in), and where it serves none the first skipped line says to set it before the next release%[3]s", auth, outlet, grants, mails)
}

func passwordFormNote(spec *authpkg.Method) string {
	if spec.Kind == app.MethodPassword {
		return " (a form posting the username and password to `<prefix>/user/password/login`)"
	}

	return ""
}

// tagProcfile builds the development processes with the session library's skipAuth tag,
// which simulates the directory an auth's directory methods sign in through, so the
// application can be signed in to before it is registered with one. The Procfile's
// processes are read for their Go runs: where none has a -tags, every `go run ` of the file
// takes -tags skipAuth; where every one is tagged already, nothing is written; and where a
// Go run carries a -tags without the tag, nothing is written and the tagging is handed to
// the agent, since a second -tags would leave the go command with only the last.
func tagProcfile(a *app.App, auth string, ch *Change) error {
	data, mode, err := readFile(a, "Procfile")
	if err != nil {
		ch.skipf("Procfile: not read (%v); build the development server with -tags skipAuth so the %s auth's directory is simulated", err, auth)

		return nil
	}
	runs := procfileGoRuns(string(data))
	untagged := []string{}
	hasTags := false
	for _, run := range runs {
		hasTags = hasTags || run.hasTags
		if !run.tagged && !slices.Contains(untagged, run.process) {
			untagged = append(untagged, run.process)
		}
	}
	switch {
	case len(runs) == 0:
		ch.handf("Procfile", "", "no `go run` to tag; build the development server with -tags skipAuth so the %s auth's directory is simulated", auth)
	case len(untagged) == 0:
		ch.didf("Procfile: already builds with -tags skipAuth, so the %s auth's directory is simulated in development", auth)
	case !hasTags:
		n := 0
		text := goRunRE.ReplaceAllStringFunc(string(data), func(string) string {
			n++

			return "go run -tags skipAuth "
		})
		var missed []string
		for _, run := range procfileGoRuns(text) {
			if !run.tagged && !slices.Contains(missed, run.process) {
				missed = append(missed, run.process)
			}
		}
		if len(missed) > 0 {
			ch.handf("Procfile", "", "the %s auth's directory is simulated in development by the session library's `skipAuth` build tag, and %d process(es) run Go without it (%s): give each of their `go run` commands `-tags skipAuth`, or add `skipAuth` to the `-tags` it already has (`-tags dev,skipAuth`).", auth, len(missed), strings.Join(missed, ", "))

			return nil
		}
		if err := os.WriteFile(a.Abs("Procfile"), []byte(text), mode); err != nil {
			return errors.Wrap(err, "os.WriteFile()")
		}
		ch.didf("Procfile: %d go run command(s) build with -tags skipAuth, so the %s auth's directory is simulated in development", n, auth)
	default:
		ch.handf("Procfile", "", "the %s auth's directory is simulated in development by the session library's `skipAuth` build tag, and %d process(es) run Go without it (%s): give each of their `go run` commands `-tags skipAuth`, or add `skipAuth` to the `-tags` it already has (`-tags dev,skipAuth`).", auth, len(untagged), strings.Join(untagged, ", "))
	}

	return nil
}

// goRun is one Go run of a Procfile process: the words `go` and `run` and the words after
// them up to the next Go run or the process's end. It has tags where one of those words is
// -tags or begins -tags=, and it is tagged where the tags it names hold skipAuth.
type goRun struct {
	process         string
	hasTags, tagged bool
}

// procfileGoRuns reads the Go runs of every process of a Procfile, in order.
func procfileGoRuns(procfile string) []goRun {
	entries := lines.ReadProcfile(procfile).Entries()
	runs := make([]goRun, 0, len(entries))
	for _, entry := range entries {
		words := lines.CommandWords(entry.Command)
		var starts []int
		for i := range words {
			if goRunAt(words, i) {
				starts = append(starts, i)
			}
		}
		for k, start := range starts {
			end := len(words)
			if k+1 < len(starts) {
				end = starts[k+1]
			}
			run := goRun{process: entry.Name}
			after := words[start+2 : end]
			for i, word := range after {
				var named string
				switch {
				case word == "-tags":
					if i+1 < len(after) {
						named = after[i+1]
					}
				case strings.HasPrefix(word, "-tags="):
					named = strings.TrimPrefix(word, "-tags=")
				default:
					continue
				}
				run.hasTags = true
				run.tagged = run.tagged || slices.Contains(strings.Split(named, ","), "skipAuth")
			}
			runs = append(runs, run)
		}
	}

	return runs
}

// goRunAt reports whether a command's words run the go command's run at i: the word go
// directly followed by the word run.
func goRunAt(words []string, i int) bool {
	return i+1 < len(words) && words[i] == "go" && words[i+1] == "run"
}

var goRunRE = regexp.MustCompile(`\bgo run `)

// devCallback is the development address of a directory method's callback: the dev
// server of the browser project that serves the outlet bound to the auth, which proxies
// the outlet's prefix to the server, so the directory (simulated or real) returns the
// browser to a page the project serves.
type devCallback struct {
	// URL is the callback as the browser reaches it in development:
	// http://127.0.0.1:<development port>/<outlet prefix>/user/<method>/callback.
	URL string
	// Project is the browser project whose dev server answers it, as angular.json names
	// it (console).
	Project string
}

// outletCallback is the development callback of a method registered on the auth the
// outlet binds to: the outlet's browser project (the GenerateTypescript target the
// outlet declares, the default outlet's being the one without ForOutlet) and the port of
// its development serve configuration in angular.json, with the callback under the
// outlet's prefix, which the project's dev server proxies to the server. nil when the
// outlet has no browser project with a development port.
func outletCallback(a *app.App, site *app.Site, outlet *app.Outlet, method string) *devCallback {
	for _, t := range site.Generator.TypescriptTargets() {
		target := t.Outlet
		if target == "" {
			target = app.DefaultOutletName
		}
		if target != outlet.Name {
			continue
		}
		w, ok := a.WebAppFor(t.Dir)
		if !ok {
			continue
		}
		projects, err := a.ReadAngular(w.Dir)
		if err != nil {
			continue
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(t.Dir, w.Dir), "/")
		p, ok := app.ProjectFor(projects, rel)
		if !ok || p.DevPort == 0 {
			continue
		}

		return &devCallback{URL: fmt.Sprintf("http://127.0.0.1:%d%s", p.DevPort, callbackPath(outlet.Prefix, method)), Project: p.Name}
	}

	return nil
}

// callback is the method's development callback on the first outlet bound to the auth
// with a browser project in development, the default outlet first, or nil when none has
// one.
func (m *Method) callback(a *app.App, pkg *app.AuthPackage, spec *authpkg.Method) *devCallback {
	sites := a.Profile().Sites
	for i := range sites {
		outlets := sites[i].AllOutlets()
		for j := range outlets {
			if outlets[j].Auth == nil || outlets[j].Auth.ImportPath != pkg.Path {
				continue
			}
			if cb := outletCallback(a, &sites[i], &outlets[j], spec.Name); cb != nil {
				return cb
			}
		}
	}

	return nil
}

// callbackPath is the path of a directory method's callback, which the router of the
// outlet bound to the auth serves under the outlet's prefix:
// /<prefix>/user/<method>/callback.
func callbackPath(prefix, method string) string {
	return path.Join("/", prefix, "user", method, "callback")
}

// boundCallback is the callback path of the method on the first outlet bound to the
// auth (authPath), in the order of the sites and of their outlets, or "" where no
// outlet binds to the auth.
func boundCallback(a *app.App, authPath, method string) string {
	sites := a.Profile().Sites
	for i := range sites {
		outlets := sites[i].AllOutlets()
		for j := range outlets {
			if outlets[j].Auth != nil && outlets[j].Auth.ImportPath == authPath {
				return callbackPath(outlets[j].Prefix, method)
			}
		}
	}

	return ""
}

// servedLoginPage is the login page of the browser application the auth at authPath is
// served on, as the login-pages check reads it (/login at the root, <mount>/login
// elsewhere), and false where no browser outlet declares the auth or the ones that do
// serve their applications under different mounts.
func servedLoginPage(a *app.App, authPath string) (string, bool) {
	var pages []string
	sites := a.Profile().Sites
	for i := range sites {
		outlets := sites[i].AllOutlets()
		for j := range outlets {
			o := &outlets[j]
			if o.Auth == nil || o.Auth.ImportPath != authPath {
				continue
			}
			if page := outletLoginPage(o); page != "" && !slices.Contains(pages, page) {
				pages = append(pages, page)
			}
		}
	}
	if len(pages) != 1 {
		return "", false
	}

	return pages[0], true
}

// developmentPage says what a registration's button does in a development build, after
// the words that name the skipAuth tag: the tag simulates the provider or the directory
// (simulated), and the button opens the development sign-in page, where a developer
// picks a person or types a name, and where the directory gives the roles ticks the
// roles too; a script or a test names them in the login route's address.
func developmentPage(simulated string, spec *authpkg.Method) string {
	if spec.Authority == AuthorityDirectory {
		return fmt.Sprintf("which simulates %s in development: the method's button opens the development sign-in page, where a developer picks a person or types a name and ticks the roles the person holds, and a script or a test names both in the address (`<prefix>/user/%s/login?as=<person>&roles=<role>,<role>`). ", simulated, spec.Name)
	}

	return fmt.Sprintf("which simulates %s in development: the method's button opens the development sign-in page, where a developer picks a person or types a name, and a script or a test names the person in the address (`<prefix>/user/%s/login?as=<person>`). ", simulated, spec.Name)
}

// writeMethodEnv adds a directory method's variables to the development environment
// template, under a header that says what the registration's button does in a
// development build. The callback variable is set to the development callback when the
// surface bound to the auth has one, and left to fill in otherwise.
func writeMethodEnv(a *app.App, auth string, spec *authpkg.Method, callback *devCallback, ch *Change) error {
	if a.EnvTemplate == "" {
		ch.skipf("no environment template (.envrc.template, .env.template, .env.example) to add the %s method's variables to (%s)", spec.Name, strings.Join(methodVariables(auth, spec), ", "))

		return nil
	}
	data, mode, err := readFile(a, a.EnvTemplate)
	if err != nil {
		return err
	}
	env := lines.ReadEnv(string(data))
	var b strings.Builder
	fmt.Fprintf(&b, "\n# --- %s auth, %s method: %s over OpenID Connect (pkg/auth/%s/%s.go) ---\n", auth, spec.Name, spec.Provider(), auth, spec.Name)
	fmt.Fprintf(&b, "# The Procfile builds with the session library's skipAuth tag, which simulates %s:\n# this registration's button opens the development sign-in page, where you pick a person\n", spec.Provider())
	if spec.Authority == AuthorityDirectory {
		b.WriteString("# or type a name and tick the roles they hold (a script or a test names both in the\n# address), and only\n")
	} else {
		b.WriteString("# or type a name (a script or a test names the person in the address), and only\n")
	}
	if spec.Persona() {
		fmt.Fprintf(&b, "# the settings marked below are read. Register the application with %s, fill the rest\n# in, and drop the tag to use it.\n", spec.Provider())
	} else {
		// The method is registered only where its client ID is set, so the client ID the
		// simulated directory never reads is set to a placeholder, and the header says why.
		fmt.Fprintf(&b, "# the settings marked below are read. The client ID set below is a placeholder: with none,\n# the method is not registered and the login page has no button for it. Register the\n# application with %s, put its client ID and the rest in, and drop the tag to use it.\n", spec.Provider())
	}
	callbackNote := ""
	fields := spec.Fields()
	for i := range fields {
		f := &fields[i]
		variable := spec.Variable(auth, f)
		switch {
		case f.Name == authpkg.FieldRedirectURL && callback != nil:
			fmt.Fprintf(&b, "# %s is the browser-facing callback of the surface that binds to the %s auth: in\n# development the %s project's dev server (its development port in angular.json), which\n# proxies the callback's path to the server; a deployment sets the served address. Read\n# under the simulated directory too, since it is where the simulated sign-in returns.\nexport %s=%s\n", variable, auth, callback.Project, variable, callback.URL)
			callbackNote = fmt.Sprintf("; %s is set to the %s project's development callback, %s", variable, callback.Project, callback.URL)
		case f.Name == authpkg.FieldRedirectURL:
			fmt.Fprintf(&b, "# %s is the browser-facing callback of the surface that binds to the %s auth, such as\n# http://127.0.0.1:4300/api/user/%s/callback through the dev proxy; read under the\n# simulated directory too, since it is where the simulated sign-in returns.\nexport %s=\n", variable, auth, spec.Name, variable)
		case f.Simulated:
			fmt.Fprintf(&b, "# %s: %s. Read under the simulated directory too.\nexport %s=%s\n", variable, f.Doc, variable, devValue(spec, f, auth))
		default:
			fmt.Fprintf(&b, "# %s: %s.\n# export %s=\n", variable, f.Doc, variable)
		}
	}
	env.Append(b.String())
	if err := os.WriteFile(a.Abs(a.EnvTemplate), []byte(env.String()), mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	ch.didf("%s: the %s method's variables (%s), to fill in%s", a.EnvTemplate, spec.Name, strings.Join(methodVariables(auth, spec), ", "), callbackNote)

	return nil
}

// placeholderTenant is a well-formed tenant id for the simulated directory: the Entra
// method validates its organization slot at registration whether or not the directory
// is simulated, so the development template names a tenant that is nobody's.
const placeholderTenant = "00000000-0000-0000-0000-000000000000"

// slotHandoff names the test wiring a Microsoft, Google or identity-provider method needs:
// the registration is made only where its client ID is set, so every test that signs in
// through it hands it one, as the development template does. A method with an
// organization slot needs more: the session library validates the slot at registration
// whether or not the directory is simulated, so every test that constructs the auth hands
// the registration a well-formed placeholder that is nobody's, as the development
// template does. An organization's identity provider has no slot, and its issuer is
// validated the same way, so the obligation names the issuer. A Google method under the
// directory's authority validates its role groups' prefix the same way (google.RoleSync
// refuses an empty prefix, the only filter separating role groups from the rest of the
// directory), so the obligation names the prefix beside the slot; the group lookup needs
// no naming, since an empty setting is the direct lookup. The Entra method's role
// synchronization validates nothing the harness does not already pass (signin.RoleSync
// takes the user manager alone). In the sites layout the served harness builds the first
// site's App: for an auth another site serves, the line names the migrate command's test
// alone and says that no served harness opens the auth (servedElsewhere). The
// registration's RedirectURL is the callback's path (callback, callbackPath) under the
// address of the harness's test server, which the harness builds when it serves the
// outlet; with no outlet bound to the auth the path is named by its parts.
func slotHandoff(ch *Change, elsewhere bool, auth string, spec *authpkg.Method, callback string) {
	switch spec.Kind {
	case app.MethodAzure, app.MethodGoogle, app.MethodOIDC:
	default:
		return
	}
	fields := spec.Fields()
	var clientID, slot, prefix *authpkg.Field
	for i := range fields {
		f := &fields[i]
		switch f.Name {
		case authpkg.FieldClientID:
			clientID = f
		case authpkg.FieldTenantID, authpkg.FieldTenants, authpkg.FieldHostedDomain, authpkg.FieldWorkspaces:
			slot = f
		case authpkg.FieldIssuer:
			if spec.Kind == app.MethodOIDC {
				slot = f
			}
		case authpkg.FieldGroupPrefix:
			prefix = f
		}
	}
	if clientID == nil {
		return
	}
	literal := fmt.Sprintf("%s: %q", clientID.Name, devValue(spec, clientID, auth))
	variables := []string{fmt.Sprintf("%s=%s", spec.Variable(auth, clientID), devValue(spec, clientID, auth))}
	validated := ""
	if slot != nil {
		validated = "its organization slot"
		if spec.Kind == app.MethodOIDC {
			validated = "its issuer"
		}
		literal += fmt.Sprintf(", %s: %q", slot.Name, devValue(spec, slot, auth))
		variables = append(variables, fmt.Sprintf("%s=%s", spec.Variable(auth, slot), devValue(spec, slot, auth)))
	}
	if callback == "" {
		callback = callbackPath("<the outlet's prefix>", spec.Name)
	}
	literal += fmt.Sprintf(", RedirectURL: <the URL of the harness's test server> + %q", callback)
	if prefix != nil {
		validated = "its organization slot and its role groups' prefix"
		literal += fmt.Sprintf(", %s: %q", prefix.Name, devValue(spec, prefix, auth))
		variables = append(variables, fmt.Sprintf("%s=%s", spec.Variable(auth, prefix), devValue(spec, prefix, auth)))
	}
	made := "is made only where its client ID is set"
	if validated != "" {
		made += ", and then validates " + validated + " whether or not the directory is simulated"
	}
	set := joinVariables(variables)
	if elsewhere {
		ch.skipf("cmd/deployment/migrate/main_test.go: the %[1]s registration %[2]s, so set %[3]s where the migrate run's environment is. test/integration/harness_test.go serves another site and opens no %[4]s auth; a harness that comes to open the auth gives its construction %[5]s: %[4]s.%[6]s{%[7]s}", spec.Name, made, set, auth, spec.Pascal(), spec.SettingsType(), literal)

		return
	}
	ch.skipf("test/integration/harness_test.go and cmd/deployment/migrate/main_test.go: the %s registration %s, so give the %s auth's construction in the harness %s: %s.%s{%s} and set %s where the migrate run's environment is", spec.Name, made, auth, spec.Pascal(), auth, spec.SettingsType(), literal, set)
}

// joinVariables writes the variables a handoff names as prose: one alone, two joined by
// "and", three as "A, B and C".
func joinVariables(variables []string) string {
	if len(variables) < 2 {
		return strings.Join(variables, "")
	}

	return strings.Join(variables[:len(variables)-1], ", ") + " and " + variables[len(variables)-1]
}

// servedElsewhere reports a served harness that builds another site's App than the sites
// serving an auth: integrationHarness imports the handlers package of none of them and of
// some site of the application. In a flat application the one site serves every auth and
// the harness imports its handlers, so it is never so.
func servedElsewhere(a *app.App, serving []app.Site) bool {
	module := modulePath(a)
	if len(serving) == 0 || module == "" {
		return false
	}
	data, err := os.ReadFile(a.Abs(integrationHarness))
	if err != nil {
		return false
	}
	importsHandlers := func(site *app.Site) bool {
		if site.Generator == nil || site.Generator.HandlersDir() == "" {
			return false
		}
		imported, err := app.HasImport(integrationHarness, data, path.Join(module, site.Generator.HandlersDir()))

		return err == nil && imported
	}
	for i := range serving {
		if importsHandlers(&serving[i]) {
			return false
		}
	}
	sites := a.Profile().Sites
	for i := range sites {
		if importsHandlers(&sites[i]) {
			return true
		}
	}

	return false
}

// servingSites are the sites one of whose outlets declares the auth at the import path.
func servingSites(a *app.App, authPath string) []app.Site {
	var serving []app.Site
	sites := a.Profile().Sites
	for i := range sites {
		outlets := sites[i].AllOutlets()
		for j := range outlets {
			if outlets[j].Auth != nil && outlets[j].Auth.ImportPath == authPath {
				serving = append(serving, sites[i])

				break
			}
		}
	}

	return serving
}

// declarationHandoff names what a tenanted application's tenants need before they can
// admit their people through an organization's identity provider. The session library's
// tenant policy (signin.TenantPolicy) reads a sign-in through the generic OpenID Connect
// method as a directory's, method oidc under the registration's connection, and a
// session reaches a tenant whose declaration admits the way it was established
// (resource.UserPermissions.Reaches): a tenant that is not directory only admits
// everyone it seats, and a directory-only tenant the people who sign in through its own
// directory, which the provider becomes once the tenant's administrator, signed in
// through it, makes it the tenant's. The directories record impulse composes admits
// google, azure, workos and oidc in its method column; a table composed with fewer
// refuses the row, so the obligation names the column's check and what the console's
// Sign-in page calls the method's directory.
func declarationHandoff(ch *Change, a *app.App, spec *authpkg.Method) {
	if spec.Kind != app.MethodOIDC {
		return
	}
	for i := range a.TenantDirectories {
		record := &a.TenantDirectories[i]
		ch.skipf("%s: the tenants declare the directory their people enter through (%s), and a sign-in through %s is a directory's to the sign-in policy, method oidc under the connection %q: a tenant's administrator who is signed in through it makes it the tenant's directory on the console's Sign-in page, and a tenant that is directory only then admits the people who sign in through it and nobody else, while a tenant that is not admits everyone it seats, however they signed in. The record's method column must admit oidc for a tenant to take the provider: add tenancy composes the column's check with google, azure, workos and oidc, so a table whose check names fewer needs a migration that adds oidc, and the Sign-in page names the directory by what its directoryKinds calls the method", record.File, record.Name, spec.Name, spec.Name)
	}
}

// devValue is what the development template sets for a field of the method the simulated
// directory reads: a placeholder that lets the simulation run.
func devValue(spec *authpkg.Method, f *authpkg.Field, auth string) string {
	switch f.Name {
	case authpkg.FieldTenantID:
		return placeholderTenant
	case authpkg.FieldTenants:
		return "lab-a=" + placeholderTenant
	case authpkg.FieldHostedDomain:
		return "example.com"
	case authpkg.FieldWorkspaces:
		return "lab=example.com"
	case authpkg.FieldGroupPrefix:
		return auth + "-"
	case authpkg.FieldIssuer:
		if spec.Kind == app.MethodOIDC {
			return placeholderProviderIssuer
		}

		return placeholderIssuer
	case authpkg.FieldClientID:
		return auth + "-dev"
	default:
		return ""
	}
}

// placeholderIssuer is the persona provider's issuer for the simulated provider: the
// method registers with an absolute URL whether or not the provider is simulated, so the
// development template names one nobody serves, and the simulated sign-in never calls it.
const placeholderIssuer = "https://persona.example.com"

// placeholderProviderIssuer is the same placeholder for an organization's identity
// provider, whose registration checks its issuer's shape in every build.
const placeholderProviderIssuer = "https://provider.example.com"

// literalPlace is where an auth's Settings literal is built on the data level: add
// appends an element to it, and name is how a did line names it. method is the settings
// function's name where the literal is built in one, empty where it stands inline in
// NewDataConfiguration.
type literalPlace struct {
	name   string
	method string
	add    func(src []byte, element string) ([]byte, error)
}

// settingsPlace finds where the auth's Settings literal is built: the auth's settings
// function on the environment struct (<auth>Settings, the shape the skeleton carries) when
// the struct has one, the literal inline in NewDataConfiguration otherwise (an
// application composed before the function). A level with neither has add fail with
// app.ErrNoAnchor.
func settingsPlace(rel string, src []byte, structName, auth string) literalPlace {
	settingsType := auth + ".Settings"
	method := auth + "Settings"
	if methods, err := app.MethodNames(rel, src, structName); err == nil && slices.Contains(methods, method) {
		return literalPlace{
			name:   fmt.Sprintf("%s.%s", structName, method),
			method: method,
			add: func(src []byte, element string) ([]byte, error) {
				return app.AddMethodLiteralElement(rel, src, structName, method, settingsType, element)
			},
		}
	}

	return literalPlace{
		name: "the " + settingsType + " literal in NewDataConfiguration (an application composed before the " + method + " method)",
		add: func(src []byte, element string) ([]byte, error) {
			return app.AddLiteralElement(rel, src, "NewDataConfiguration", settingsType, element)
		},
	}
}
