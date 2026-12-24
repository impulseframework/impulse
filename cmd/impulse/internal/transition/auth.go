package transition

import (
	"bytes"
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/go-playground/errors/v5"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/authpkg"
	"github.com/impulseframework/impulse/cmd/impulse/internal/brand"
	"github.com/impulseframework/impulse/cmd/impulse/internal/check"
	"github.com/impulseframework/impulse/cmd/impulse/internal/jsonedit"
	"github.com/impulseframework/impulse/cmd/impulse/internal/names"
)

// Auth adds an auth to the application: a population that holds roles in its own
// permission store and signs in through the methods registered on its Auth session. An
// auth is a package, pkg/auth/<name>, rendered from the same source as the skeleton's
// auths (authpkg), so the new one owns its own tables, cookie, store prefix and role file
// from the start, with one file per sign-in method. Its access and session tables are
// written as migrations under its prefix, as the permission store and the session library
// declare them, and the data level constructs it beside that auth, reading each directory method's
// settings from the environment. The outlet the auth serves is pointed at it: its
// declaration in the generator program names the new auth with its methods, so the
// regenerated router mounts the auth's session group under the outlet's prefix. The App's
// handlers that router then requires, the users the auth starts with, and the tests that
// prove its people are strangers to the other auths are the agent's.
type Auth struct {
	// Name is the auth's lowercase name, the population it serves: partners, learners.
	Name string
	// Methods are the sign-in methods the Auth starts with, at least one; the password
	// method when none is given. A directory method here takes one organization, with the
	// authority add auth takes once for all of them; impulse add method composes the other
	// slots, and so does a starting point that needs a wider one (Shape).
	Methods []authpkg.Method
	// Shape is the name of the sign-in shape the command started from (--shape), which
	// filled in the methods' choices; empty without one. The transition reads the
	// methods, never the shape: it is kept for the command line the change records,
	// since add auth has no flag of its own for a method's slot.
	Shape string
	// Outlet is the outlet the auth serves, by the key OutletChoices gives it: the
	// outlet's name in the flat layout (default for the one GenerateRoutes declares), the
	// site's name for a site's default outlet in the sites layout. Required: an auth is
	// reachable only through the outlet bound to it, and the tool cannot know which
	// population an outlet is for.
	Outlet string
}

// The authorities for a directory method's role membership.
const (
	AuthorityDirectory   = app.AuthorityDirectory
	AuthorityApplication = app.AuthorityApplication
)

// authNameRE is the shape of an auth name.
var authNameRE = regexp.MustCompile(`^[a-z][a-z0-9]*$`)

// Command is the impulse command line for the transition.
func (au Auth) Command() string {
	cmd := "impulse add auth " + au.Name
	for i := range au.Methods {
		cmd += " --method " + methodFlag(&au.Methods[i])
	}
	if authority := au.authority(); authority != "" {
		cmd += " --authority " + authority
	}
	if au.usernameIsEmail() {
		cmd += " --username-is-email"
	}
	if au.Outlet != "" {
		cmd += " --outlet " + au.Outlet
	}
	if au.Shape != "" {
		cmd += " --shape " + au.Shape
	}

	return cmd
}

// methodFlag writes a method as the --method flag takes it: password, or
// <kind>:<registration>.
func methodFlag(m *authpkg.Method) string {
	if m.Kind == app.MethodPassword {
		return app.MethodPassword
	}

	return m.Kind + ":" + m.Name
}

// authority is the directory methods' authority, which add auth takes once for all of
// them, or empty without a directory method.
func (au Auth) authority() string {
	for i := range au.Methods {
		if au.Methods[i].Directory() {
			return au.Methods[i].Authority
		}
	}

	return ""
}

// usernameIsEmail reports a password method whose sign-in name is the address.
func (au Auth) usernameIsEmail() bool {
	for i := range au.Methods {
		if au.Methods[i].UsernameIsEmail {
			return true
		}
	}

	return false
}

// rolesSynced reports an auth with a method whose directory writes the roles: the
// directory decides who its people are and what they hold, so nobody is invited, and no
// method of the auth is opened to sign-up.
func (au Auth) rolesSynced() bool {
	for _, m := range au.methods() {
		if m.SyncsRoles() {
			return true
		}
	}

	return false
}

// Pascal is the auth's table prefix and accessor name.
func (au Auth) Pascal() string { return names.Pascal(au.Name) }

// directory reports an auth with a method whose people sign in through a directory.
func (au Auth) directory() bool { return au.authority() != "" }

// methods returns the methods with the password method's name settled.
func (au Auth) methods() []authpkg.Method {
	methods := make([]authpkg.Method, 0, len(au.Methods))
	for _, m := range au.Methods {
		if m.Kind == app.MethodPassword {
			m.Name = app.PasswordRegistration
		}
		methods = append(methods, m)
	}
	if len(methods) == 0 {
		methods = append(methods, authpkg.Method{Kind: app.MethodPassword, Name: app.PasswordRegistration})
	}

	return methods
}

// authSource is the auth the new one is written beside: the first auth by name, whose
// package's directory the new package goes beside and whose settings method on the data
// level the new auth's follows.
type authSource struct {
	// Name and Pascal are the source auth's name and table prefix.
	Name, Pascal string
	// Dir is the package's directory, root-relative.
	Dir string
	// AuthDir is the application's auth directory, where the new package goes.
	AuthDir string
}

// Validate checks the transition against the application before anything is changed.
func (au Auth) Validate(a *app.App) error {
	if !authNameRE.MatchString(au.Name) {
		return errors.Newf("auth name %q: %s", au.Name, names.Guidance)
	}
	methods := au.methods()
	seen := map[string]bool{}
	for i := range methods {
		m := &methods[i]
		if m.Directory() && m.Authority == "" {
			return errors.Newf("the %s method needs --authority: directory (the directory's roles are synchronized at every sign-in and roles it does not name are removed) or application (roles are assigned in the application)", m.Name)
		}
		if err := m.Validate(); err != nil {
			return errors.Wrapf(err, "--method %s", methodFlag(m))
		}
		if seen[m.Name] {
			return errors.Newf("--method %s: the %s registration is given twice", methodFlag(m), m.Name)
		}
		seen[m.Name] = true
	}
	for i := range methods {
		m := &methods[i]
		if m.SyncsRoles() && len(methods) > 1 {
			return errors.Newf("--method %s --authority directory beside %d other method(s): a registration whose directory writes the roles stands alone on its auth, since the directory is then the authority for everyone the auth holds; give it an auth of its own, or take --authority application so the application assigns the roles", methodFlag(m), len(methods)-1)
		}
	}
	if _, err := au.source(a); err != nil {
		return err
	}
	choice, err := au.target(a)
	if err != nil {
		return err
	}
	if err := au.declaresTenant(a, choice); err != nil {
		return err
	}

	return au.keepsManagement(a, choice)
}

// keepsManagement refuses an outlet whose binding would leave the auth it declares without
// its generated management: the outlet is the one declaration of that auth in a program
// that generates each auth's management (soleDeclaration), under the generated router, so
// pointed at the new auth it would have the regeneration remove the packages the old
// auth's package builds its identity client from. The refusal lists the outlets that can
// take the new auth. It is nil where there is none.
func (au Auth) keepsManagement(a *app.App, choice *OutletChoice) error {
	declared := retiredByBinding(choice)
	if declared == nil {
		return nil
	}
	var takers []string
	choices := OutletChoices(a)
	for i := range choices {
		if c := &choices[i]; !c.Outlet.Machine() && retiredByBinding(c) == nil {
			takers = append(takers, c.Key)
		}
	}
	p := a.Profile()

	return errors.Newf("%[1]s: the %[2]s outlet is the only outlet of its program that declares the %[3]s auth, and the program generates the management of that auth's people (generation.GenerateIdentity(%[4]q)), which the %[3]s auth's package builds its identity client from: pointed at the %[5]s auth, the outlet would leave the %[3]s auth nothing to build on, and the application would no longer compile. The command moves no auth's management to another program and takes no auth out; the outlets that can take the %[5]s auth are %[6]s (%[7]s)", choice.Outlet.Pos, choice.Key, authName(a, declared.ImportPath), choice.Site.Generator.IdentityDir(), au.Name, listed(takers), outletAdder(&p))
}

// declaresTenant refuses an outlet of a site whose resources package declares no tenant
// record in an application where another site declares one. The new auth's sign-in rule
// and settings are written for the tenant record of its outlet's site (outletTenant), and
// every site of an application declares the same record, so the site declares it before an
// auth is added for it. It is nil where no site declares a tenant record and where the
// outlet's site declares one.
func (au Auth) declaresTenant(a *app.App, choice *OutletChoice) error {
	tenant := tenantSite(a)
	if tenant == nil || choice.Site.Tenanted() {
		return nil
	}

	return errors.Newf("%[1]s: the %[2]s outlet is on the %[3]s site, whose resources package (%[4]s) declares no tenant record, and the application has one: %[5]s, which the %[6]s site declares (%[7]s:%[8]d). An auth's sign-in rule and settings are written for the tenant record of its outlet's site, so the %[9]s auth is not added for a site that has yet to declare it: declare %[5]s in %[4]s as the %[6]s site declares it, regenerate (go generate ./...), and run the command again. impulse check holds every site to the same tenant record (options)",
		choice.Outlet.Pos, choice.Key, choice.Site.Name, choice.Site.Generator.ResourcePackageDir, tenant.TenantRecord.Name, tenant.Name, tenant.TenantRecord.File, tenant.TenantRecord.Line, au.Name)
}

// retiredByBinding is the auth a binding of the outlet to another auth would leave with no
// declaration in a program that generates its management (soleDeclaration), nil where
// there is none. Under a hand-written router the command points no declaration, so it
// retires nothing.
func retiredByBinding(choice *OutletChoice) *app.OutletAuth {
	if !choice.Site.GeneratedRouter {
		return nil
	}

	return soleDeclaration(&choice.Site, choice.Outlet.Name)
}

// OutletChoice is one outlet of the application, by the key --outlet takes.
type OutletChoice struct {
	// Key is what --outlet takes: the outlet's name in the flat layout (default for the
	// one GenerateRoutes declares), the site's name for a site's default outlet in the
	// sites layout and <site>/<outlet> for another outlet of that site.
	Key string
	// Site is the site declaring the outlet.
	Site app.Site
	// Outlet is the declaration as the profile reads it. An API-key outlet is listed so
	// a person sees why it is not a choice: a machine surface has no sign-in.
	Outlet app.Outlet
}

// OutletChoices lists the application's outlets in declaration order, by the key
// --outlet takes, the ones an auth may serve and the API-key outlets it may not.
func OutletChoices(a *app.App) []OutletChoice {
	p := a.Profile()
	var choices []OutletChoice
	for i := range p.Sites {
		site := &p.Sites[i]
		outlets := site.AllOutlets()
		for j := range outlets {
			o := &outlets[j]
			if o.Name == "" {
				continue
			}
			key := o.Name
			if p.Layout == app.LayoutSites {
				key = site.Name
				if o.Name != app.DefaultOutletName {
					key += "/" + o.Name
				}
			}
			choices = append(choices, OutletChoice{Key: key, Site: *site, Outlet: *o})
		}
	}

	return choices
}

// sessionOutletKeys lists the keys of the outlets an auth may serve, or says there are
// none.
func sessionOutletKeys(choices []OutletChoice) string {
	var keys []string
	for i := range choices {
		if !choices[i].Outlet.Machine() {
			keys = append(keys, choices[i].Key)
		}
	}

	return listed(keys)
}

// target finds the outlet the auth serves: a session outlet of the application, by its
// key.
func (au Auth) target(a *app.App) (*OutletChoice, error) {
	choices := OutletChoices(a)
	if au.Outlet == "" {
		p := a.Profile()

		return nil, errors.Newf("--outlet is required: the outlet the %s auth serves, whose declaration is pointed at the auth; the outlets are %s (%s)", au.Name, sessionOutletKeys(choices), outletAdder(&p))
	}
	for i := range choices {
		c := &choices[i]
		if c.Key != au.Outlet {
			continue
		}
		if c.Outlet.Machine() {
			return nil, errors.Newf("%s: the %s outlet is a machine outlet (Tokens()), a surface with no sign-in; an auth serves a session outlet, and the outlets are %s", c.Outlet.Pos, au.Outlet, sessionOutletKeys(choices))
		}

		return c, nil
	}

	p := a.Profile()

	return nil, errors.Newf("no %s outlet for the %s auth to serve; the outlets are %s (%s)", au.Outlet, au.Name, sessionOutletKeys(choices), outletAdder(&p))
}

// outletTenant is the site whose tenant record the rendering a new auth is written from is
// laid with: the outlet's own site, which the auth package's sign-in rule is read from, nil
// where that site declares no tenant record.
func outletTenant(outlet *OutletChoice) *app.Site {
	if outlet.Site.Tenanted() {
		return &outlet.Site
	}

	return nil
}

// outletAdder names the command that adds an outlet: impulse add outlet, except in the
// sites layout, where impulse add outlet refuses and an outlet comes with a site.
func outletAdder(p *app.Profile) string {
	if p.Layout == app.LayoutSites {
		return "impulse add site adds a site, with an outlet of its own"
	}

	return "impulse add outlet adds one"
}

// source finds the auth the new one is written beside: the first auth package by name.
func (au Auth) source(a *app.App) (*authSource, error) {
	var sources []authSource
	seen := map[string]bool{}
	for i := range a.Auths {
		existing := &a.Auths[i]
		name := app.AuthPackageName(existing.File)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		if name == au.Name {
			return nil, errors.Newf("%s: the %s auth already exists", path.Dir(existing.File), au.Name)
		}
		dir := path.Dir(existing.File)
		sources = append(sources, authSource{Name: name, Pascal: names.Pascal(name), Dir: dir, AuthDir: path.Dir(dir)})
	}
	if len(sources) == 0 {
		return nil, errors.New("no auth package to write beside: an auth is pkg/auth/<name> constructing its Auth session and store, and the application has none (impulse new lays the first one in)")
	}
	sort.Slice(sources, func(i, j int) bool { return sources[i].Name < sources[j].Name })

	return &sources[0], nil
}

// appMigrationsDir is the application's first file:// migration source, or empty.
func appMigrationsDir(a *app.App) string {
	p := a.Profile()
	if len(p.Sites) == 0 || len(p.Sites[0].Generator.MigrationSources) == 0 || !strings.HasPrefix(p.Sites[0].Generator.MigrationSources[0], fileScheme) {
		return ""
	}

	return strings.TrimPrefix(p.Sites[0].Generator.MigrationSources[0], fileScheme)
}

// fileScheme prefixes a migration source on disk.
const fileScheme = "file://"

// Apply makes the deterministic half: the package, its migrations, its role file, its
// construction on the data level, the invitation of its first administrator where it
// invites one, and the development environment for its directory methods.
// Last, the README's opening is told again for the application the change leaves
// (retellingOpening).
func (au Auth) Apply(ctx context.Context, a *app.App, exec check.Execer) (*Change, error) {
	return retellingOpening(a, func() (*Change, error) {
		return au.apply(ctx, a, exec)
	})
}

// apply is Apply before the README's opening is told again.
func (au Auth) apply(ctx context.Context, a *app.App, exec check.Execer) (*Change, error) {
	if err := au.Validate(a); err != nil {
		return nil, err
	}
	src, err := au.source(a)
	if err != nil {
		return nil, err
	}
	outlet, err := au.target(a)
	if err != nil {
		return nil, err
	}
	ch := &Change{Command: au.Command()}
	// The new auth's construction and settings are written from the tool's own rendering,
	// made before anything is written, so a rendering that fails refuses the command with
	// nothing changed.
	ref, err := newReference(a, &outlet.Site, outletTenant(outlet), au.Name, "")
	if err != nil {
		return nil, err
	}
	defer ref.close()
	// The tree the site's generator program writes its auths' management into: the auth
	// builds its identity client from the tree's package for it, which the regeneration
	// below writes. A program that generates none gains a tree for the new auth where the
	// auth is the only one its outlets will declare (ownTree); otherwise the auth is
	// rendered without a client, as it is under a hand-written router.
	identityDir := ""
	if outlet.Site.Generator != nil {
		identityDir = outlet.Site.Generator.IdentityDir()
	}
	module := modulePath(a)
	if identityDir == "" && module != "" {
		identityDir = ownTree(outlet)
	}
	application, err := outletApplication(a, outlet)
	if err != nil {
		return nil, err
	}
	if application == "" {
		application = applicationName(a, src)
	}
	spec := &authpkg.Spec{Module: module, AuthDir: src.AuthDir, Name: au.Name, Methods: au.methods(), TenantPolicy: tenantPolicy(a, &outlet.Site, !au.rolesSynced() && servesTenantRecord(a, &outlet.Site, &outlet.Outlet)), Application: application, IdentityDir: identityDir}
	if err := au.writePackage(a, src, spec, ch); err != nil {
		return nil, err
	}
	if err := au.writeMigrations(a, ch); err != nil {
		return nil, err
	}
	if err := au.writeRoles(a, src, ch); err != nil {
		return nil, err
	}
	if err := au.configureWithAddresses(a, ref, src, spec, outlet, ch); err != nil {
		return nil, err
	}
	if authpkg.InvitesAdministrator(spec) {
		if err := au.inviteAdministrator(a, src, ch); err != nil {
			return nil, err
		}
	} else if err := au.checkRolesOnRelease(a, src, ch); err != nil {
		return nil, err
	}
	if err := au.bindOutlet(a, outlet, spec, ch); err != nil {
		return nil, err
	}
	if err := au.wire(a, outlet, src, spec, ch); err != nil {
		return nil, err
	}
	if err := au.rebindWeb(a, outlet, src, spec.IdentityDir != "", ch); err != nil {
		return nil, err
	}
	if err := au.developDirectories(a, outlet, spec, ch); err != nil {
		return nil, err
	}
	// An auth rendered with its identity client imports a package the regeneration
	// writes, so the generators run before the module is held whole.
	regenerate := generate
	if spec.IdentityDir != "" {
		regenerate = generateFirst
	}
	if err := regenerate(ctx, a, exec, ch, "go generate ./... failed, so the outlet's routes for the auth are not generated yet; fix the cause and run it:", "ran go generate ./..."); err != nil {
		return nil, err
	}

	return ch, nil
}

// developDirectories gives an auth with directory methods its development environment:
// the Procfile's go run commands build with the simulated directory, and each directory
// method's variables are named, with what is left of its slot and its declaration.
func (au Auth) developDirectories(a *app.App, outlet *OutletChoice, spec *authpkg.Spec, ch *Change) error {
	if !au.directory() {
		return nil
	}
	if err := tagProcfile(a, au.Name, ch); err != nil {
		return err
	}
	for i := range spec.Methods {
		if spec.Methods[i].Directory() {
			if err := writeMethodEnv(a, au.Name, &spec.Methods[i], outletCallback(a, &outlet.Site, &outlet.Outlet, spec.Methods[i].Name), ch); err != nil {
				return err
			}
			slotHandoff(ch, servedElsewhere(a, []app.Site{outlet.Site}), au.Name, &spec.Methods[i], callbackPath(outlet.Outlet.Prefix, spec.Methods[i].Name))
			declarationHandoff(ch, a, &spec.Methods[i])
		}
	}

	return nil
}

// ownTree is the tree the outlet's program gains for the management of the new auth's
// people, or empty where it gains none. A program generates the management of every auth
// its outlets declare into one tree (GenerateIdentity), and an auth's package builds its
// identity client from one tree, so the option is added only where the new auth will be
// the only auth the program declares: a site laid in as a copy serves none of the first
// site's management, and takes its own when it is bound to an auth of its own. Where
// another outlet of the program declares an auth, the option would generate that auth's
// management a second time, or for an application that chose to write its own, and it is
// left out. The tree lies beside the program's resources package, as the base's does.
func ownTree(choice *OutletChoice) string {
	site := &choice.Site
	g := site.Generator
	if g == nil || !site.GeneratedRouter || g.IdentityDir() != "" || g.ResourcePackageDir == "" {
		return ""
	}
	outlets := site.AllOutlets()
	for i := range outlets {
		if o := &outlets[i]; o.Name != choice.Outlet.Name && o.Auth != nil {
			return ""
		}
	}

	return path.Join(path.Dir(g.ResourcePackageDir), "identity")
}

// bindOutlet points the outlet's declaration at the new auth: its Auth option names the
// package and the methods the Auth starts with, in place of the auth it declared, so the
// regenerated router mounts the auth's session group under the outlet's prefix. Under a
// hand-written router the program declares no Auth to point, and mounting the group is
// the agent's.
func (au Auth) bindOutlet(a *app.App, choice *OutletChoice, spec *authpkg.Spec, ch *Change) error {
	site := &choice.Site
	file := site.Generator.File
	prefix := "/" + choice.Outlet.Prefix
	if !site.GeneratedRouter {
		ch.skipf("%s: the %s outlet is served by a hand-written router, so its declaration carries no Auth to point at the %s auth; mount the auth's session group under %s in the router", file, choice.Key, au.Name, prefix)

		return nil
	}
	if spec.Module == "" {
		ch.skipf("%s: no module path in go.mod, so the %s outlet's Auth declaration cannot name the %s auth's package; point it at the package", file, choice.Key, au.Name)

		return nil
	}
	auth := &app.OutletAuth{ImportPath: path.Join(spec.Module, spec.AuthDir, au.Name)}
	for i := range spec.Methods {
		m := &spec.Methods[i]
		auth.Methods = append(auth.Methods, m.Arg())
	}
	declaration := authDeclaration(auth)
	src, mode, err := readFile(a, file)
	if err != nil {
		return err
	}
	out, _, err := app.BindOutletAuth(file, src, choice.Outlet.Name, declaration)
	if err != nil {
		return err
	}
	tree := site.Generator.IdentityDir()
	if tree == "" && spec.IdentityDir != "" {
		// The program gains the tree the auth was rendered against (ownTree).
		tree = spec.IdentityDir
		option := fmt.Sprintf("// The management of the %s auth's people is generated into %s, a tree this\n// program owns: its lists and the methods that change them, served on the outlet\n// behind the role file's grants.\ngeneration.GenerateIdentity(%q)", au.Name, tree, tree)
		if out, err = app.InsertOptions(file, out, "GenerateHandlers", []string{option}); err != nil {
			return err
		}
	}
	if err := os.WriteFile(a.Abs(file), out, mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	was := "which declared no auth before"
	if choice.Outlet.Auth != nil {
		was = fmt.Sprintf("in place of the %s auth's", authName(a, choice.Outlet.Auth.ImportPath))
	}
	ch.didf("%s: the %s outlet's declaration names the %s auth with its methods, %s, %s, so the regenerated router mounts the auth's session group under %s: one login route per method, the methods route its login page renders from, and the pending sign-in routes", file, choice.Key, au.Name, declaration, was, prefix)
	for i := range spec.Methods {
		// An identity provider declared here carries no words of its own: the brief says
		// what people read for it and names this file, where its own name goes.
		if m := &spec.Methods[i]; m.Kind == app.MethodOIDC {
			ch.didf("%s", wordsLine(file, m))
		}
	}
	switch {
	case tree == "":
		ch.skipf("%[1]s: the program generates no management of its auths' people (no generation.GenerateIdentity) and declares another auth beside the %[2]s auth, so the tool adds none: the %[2]s auth is rendered without an identity client, and nothing creates its people, gives them a role or invites an address until the application does; impulse check refuses an auth whose roles the application gives while it builds no identity client (first-administrator). To have it generated, add generation.GenerateIdentity with a tree of the program's own: it generates the management of every auth the program declares, and each auth's package builds its client from that tree in New, as an auth the tool renders for such a program does", file, au.Name)
	case site.Generator.IdentityDir() == "":
		ch.didf("%[1]s: generation.GenerateIdentity(%[2]q) added: the program generated no management, and the %[3]s auth is the only auth it declares, so the management of the auth's people is generated into %[2]s and the auth's package builds its identity client from it", file, tree, au.Name)
	}
	if tree != "" && !site.GeneratedRouter {
		ch.skipf("%[1]s: the program generates each auth's management (GenerateIdentity(%[2]q)), so the regeneration writes the %[3]s auth's packages under %[2]s and the generated contract asks the handlers for %[4]sIdentity() *%[3]sidentity.Client, which the tool does not write. The auth builds its client when it opens (%[3]s.Auth.Identity(), with the hooks a sign-in gives roles through set in New): hand it to the App through the Configurer, and add the accessor where the App is declared and on every test configurer; the application does not compile until it holds", file, tree, au.Name, au.Pascal())
	}

	return nil
}

// outletApplication is the name the browser application of the outlet declares, which an
// auth serving the outlet mails under: the name of the brand declaration (brand.json) in
// the directory of the browser project that holds the first of the outlet's generated
// clients, with the blanks around it cut. impulse brand writes the same name into the
// auth's Application constant. "" where the outlet's site has no generator, no browser
// project holds a client of the outlet, or the project declares no name.
func outletApplication(a *app.App, outlet *OutletChoice) (string, error) {
	if outlet.Site.Generator == nil {
		return "", nil
	}
	for _, t := range outletTargets(outlet.Site.Generator, &outlet.Outlet) {
		w, ok := a.WebAppFor(t.Dir)
		if !ok {
			continue
		}
		projects, err := a.ReadAngular(w.Dir)
		if err != nil {
			return "", err
		}
		project, ok := app.ProjectFor(projects, strings.TrimPrefix(strings.TrimPrefix(t.Dir, w.Dir), "/"))
		if !ok {
			continue
		}

		return declaredName(a, path.Join(w.Dir, project.Root, brand.DeclarationFile)), nil
	}

	return "", nil
}

// declaredName is the name the application's brand declaration at rel declares, with the
// blanks around it cut: "" where the file cannot be read, is not JSON, or names nothing.
func declaredName(a *app.App, rel string) string {
	data, err := os.ReadFile(a.Abs(rel))
	if err != nil {
		return ""
	}
	doc, err := jsonedit.Parse(data)
	if err != nil {
		return ""
	}
	if name := doc.At("name"); name != nil && name.Kind == jsonedit.String {
		return strings.TrimSpace(name.Str)
	}

	return ""
}

// applicationName is the application's name as its mail says it: what the source auth's
// Application constant holds, so every auth of the application mails under one name, or
// empty for the rendering's default (the module path's last element) where the source
// auth predates the constant.
func applicationName(a *app.App, src *authSource) string {
	rel := path.Join(src.Dir, src.Name+".go")
	data, err := os.ReadFile(a.Abs(rel))
	if err != nil {
		return ""
	}
	if lit := applicationConstant(rel, data); lit != nil {
		if value, err := strconv.Unquote(lit.Value); err == nil {
			return value
		}
	}

	return ""
}

// applicationConstant is the string literal of an auth package's const named Application,
// found by its declaration; nil where the file declares none or does not parse.
func applicationConstant(rel string, src []byte) *ast.BasicLit {
	file, err := parser.ParseFile(token.NewFileSet(), rel, src, parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	for _, d := range file.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, spec := range gd.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, name := range vs.Names {
				if name.Name != "Application" || i >= len(vs.Values) {
					continue
				}
				if lit, ok := vs.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
					return lit
				}
			}
		}
	}

	return nil
}

// modulePath is the application's module path, or empty.
func modulePath(a *app.App) string {
	if a.GoMod != nil && a.GoMod.Module != nil {
		return a.GoMod.Module.Mod.Path
	}

	return ""
}

// writePackage renders the auth package: the Auth file and one file per method.
// tenantPolicy is the sign-in rule of an auth serving a tenanted site: the library's
// tenant policy over the site's tenant record's declaration, read through the generated
// reader the data level hands in (the settings the skeleton writes carry it),
// admitting a person who holds no tenant where the auth's people create a tenant of
// their own (admitWithoutTenant): a person who signs up through a method an
// administrator opened signs in first and creates one. The policy says whether the
// application has tenant directories, which decides whether the auth carries the
// directory reader and sets the directory admission. Nil for a site without tenants.
func tenantPolicy(a *app.App, site *app.Site, admitWithoutTenant bool) *authpkg.TenantPolicy {
	if !site.Tenanted() {
		return nil
	}
	record := site.TenantRecord.Name

	return &authpkg.TenantPolicy{
		Record:             record,
		Reader:             packageNameOf(a, site.Generator.HandlersDir()) + ".New" + record + "DeclarationReader",
		Directories:        hasTenantDirectories(a),
		AdmitWithoutTenant: admitWithoutTenant,
	}
}

// hasTenantDirectories reports whether the application's tenants can have directories:
// some site's resource package declares a directories record (@tenantDirectory). It is
// asked of the application and not of one site, as impulse audit asks it: a site that
// declares the tenant record another site serves declares no directories record of its
// own, and its auths carry that site's readers all the same.
func hasTenantDirectories(a *app.App) bool {
	profile := a.Profile()

	return slices.ContainsFunc(profile.Sites, func(site app.Site) bool { return site.Directories != nil })
}

// servesTenantRecord reports whether the site's tenant record is served on the outlet:
// the record's @outlet names it, or names none and the outlet is the default one. The
// auth bound to such an outlet is the one whose people create a tenant of their own,
// through the create-your-tenant route the generator writes for the record.
func servesTenantRecord(a *app.App, site *app.Site, outlet *app.Outlet) bool {
	if !site.Tenanted() {
		return false
	}
	record := site.TenantRecord
	for i := range a.OutletMembers {
		member := &a.OutletMembers[i]
		if member.File == record.File && member.Name == record.Name {
			return slices.Contains(member.Outlets, outlet.Name)
		}
	}

	return outlet.Name == app.DefaultOutletName
}

func (au Auth) writePackage(a *app.App, src *authSource, spec *authpkg.Spec, ch *Change) error {
	dir := path.Join(src.AuthDir, au.Name)
	if _, err := os.Stat(a.Abs(dir)); err == nil {
		return errors.Newf("%s already exists", dir)
	}
	files, err := authpkg.Files(spec)
	if err != nil {
		return err
	}
	for _, name := range authpkg.FileNames(spec) {
		if err := writeNew(a, path.Join(dir, name), string(files[name])); err != nil {
			return err
		}
	}
	var described []string
	for i := range spec.Methods {
		m := &spec.Methods[i]
		desc := m.Name
		if m.Directory() {
			desc += " (" + m.Kind + ", role membership the " + m.Authority + "'s)"
		} else if shape := passwordShape(m); shape != "" {
			desc += " (" + shape + ")"
		}
		described = append(described, desc)
	}
	rule := ""
	if spec.TenantPolicy != nil {
		rule = fmt.Sprintf(", and the sign-in rule over the %s record's declaration (signin.TenantPolicy through the reader its settings carry, %s)", spec.TenantPolicy.Record, spec.TenantPolicy.Reader)
		if spec.TenantPolicy.AdmitWithoutTenant {
			rule += ", admitting a person who holds no tenant yet (signin.AdmitWithoutTenant), since a person who signs up through a method an administrator opened creates their own"
		}
		if spec.DirectoryAdmission() {
			rule += fmt.Sprintf(", and the directory admission over the record's directory rows (session.Auth.SetDirectoryAdmission through the directory reader its settings carry, %s: a stranger from a declared directory gets the row's default seat or is refused by invitation only)", spec.TenantPolicy.DirectoryReader())
		}
		if spec.MakesTenants() {
			rule += fmt.Sprintf(", and what makes a tenant from an accepted invitation (TenantMaker in its settings, %s, which the opening refuses nil and hands the identity client: staff of this auth bring a tenant in by inviting one person)", spec.TenantPolicy.Maker())
		}
	}
	if spec.IdentityDir != "" {
		rule += fmt.Sprintf("; New opens the auth through its generated opening (%sidentity.Open), which the regeneration writes from the program's declarations and which sets the rule and the hooks", au.Name)
	}
	ch.didf("%s: the %s auth package (%s), rendered from the skeleton's auth source: the Auth session over tables prefixed %s, the %s permission store, and the methods %s, each in its own file%s", dir, au.Name, strings.Join(authpkg.FileNames(spec), ", "), au.Pascal(), au.Name, strings.Join(described, ", "), rule)
	switch {
	case authpkg.InvitesAdministrator(spec):
		variable := authpkg.AdministratorVariable(au.Name)
		ch.skipf("%[1]s/foothold.go: the first administrator the migrate command invites while nobody of the auth holds the Super Administrator role, by an invitation mailed to the address the placement names (%[2]s) that gives the Super Administrator role and the first administrator's roles; no account and no password are made ahead of the person, who signs in from the link by a method of the auth. Author AdministratorRoles (the roles whose holder can give a role back) and FirstAdministratorRoles (what the invitation gives) with the role file", dir, variable)
	case authpkg.Foothold(spec):
		ch.skipf("%s/foothold.go: AdministratorRoles, the roles whose holder can give a role back, to author with the role file. The deployment invites no first administrator for the %s auth: the application generates no management of the auth's people, so nothing would give an accepted invitation its roles. impulse check refuses the auth as it stands (first-administrator), since nobody can be invited as its first administrator and an account seeded by hand is refused too: have the program generate the management (generation.GenerateIdentity), build the auth's identity client from it in New, and invite the first administrator as the tool writes foothold.go for such an auth", dir, au.Name)
	}

	return nil
}

// writeMigrations writes the auth's tables under its prefix, as the libraries declare
// them: the access tables as the permission store declares them, and the Auth session
// tables as the session library declares them (authpkg.Migrations), numbered from the
// next free sequence number.
func (au Auth) writeMigrations(a *app.App, ch *Change) error {
	dir := appMigrationsDir(a)
	if dir == "" {
		ch.skipf("no file:// migration source names the schema, so the %s auth's tables were not written; write its access and session table migrations under the %s prefix", au.Name, au.Pascal())

		return nil
	}
	next, err := nextMigration(a.Abs(dir))
	if err != nil {
		return err
	}
	migrations, err := authpkg.Migrations(au.Pascal(), au.Name, au.usernameIsEmail())
	if err != nil {
		return errors.Wrap(err, "authpkg.Migrations()")
	}
	written := make([]string, 0, len(migrations))
	for _, m := range migrations {
		base := fmt.Sprintf("%06d_%s", next, m.Stem)
		next++
		if err := writeNew(a, path.Join(dir, base+".up.sql"), m.Up); err != nil {
			return err
		}
		if err := writeNew(a, path.Join(dir, base+".down.sql"), m.Down); err != nil {
			return err
		}
		written = append(written, base)
	}
	ch.didf("%s: %s, the %s auth's tables under the %s prefix: the access tables as the permission store declares them, and the Auth session tables as the session library declares them (sessions, users with their addresses, identities, auth events, pending sign-ins, sign-in attempts, sign-in methods, mail links)", dir, strings.Join(written, ", "), au.Name, au.Pascal())

	return nil
}

// writeRoles writes the auth's role file, empty, in the package: the file its Roles()
// embeds, carrying the auth's name, the name the package hands it over under.
func (au Auth) writeRoles(a *app.App, src *authSource, ch *Change) error {
	rel := path.Join(src.AuthDir, au.Name, app.RolesFileName)
	if _, err := os.Stat(a.Abs(rel)); err == nil {
		ch.skipf("%s already exists and was left alone", rel)

		return nil
	}
	if err := writeNew(a, rel, fmt.Sprintf("{\n  \"auth\": %q,\n  \"roles\": {\n    \"global\": [],\n    \"domain\": []\n  }\n}\n", au.Name)); err != nil {
		return err
	}
	ch.didf("%s: the %s auth's role file, empty: author its roles when its surfaces are bound", rel, au.Name)

	return nil
}

// editConfig constructs the auth on the data level beside the source auth: an import, a
// field, the construction before the return, the literal element, and the settings
// method, the construction and the method as the skeleton writes them for the auth (the
// reference's data level). An accessor goes in a new file. Each directory method's
// settings are read from the environment under the registration's variables. In an
// application of several sites the MailLoginURL reads the address of the auth's site
// (addresses).
func (au Auth) editConfig(a *app.App, ref *reference, src *authSource, spec *authpkg.Spec, page string, addresses *siteAddresses, ch *Change) error {
	rel, data, mode, err := findDeclaringFile(a, "DataConfiguration")
	if err != nil {
		return err
	}
	if rel == "" {
		ch.skipf("no file declares a DataConfiguration struct, so the %s auth is not constructed anywhere; construct it where the %s auth is and hand its session manager and store to the surface that binds to it", au.Name, src.Name)

		return nil
	}
	refRel, refData, _, err := findDeclaringFile(ref.app, "DataConfiguration")
	if err != nil {
		return err
	}
	written := &authCopy{from: au.Name, pkg: au.Name, to: au.Name, makes: spec.MakesTenants(), page: page, address: addresses.newAuthField()}
	statements, receiver, ok := written.construction(refRel, refData)
	if !ok || receiver == "" {
		return errors.Newf("the reference rendering's %s constructs no %s.New(...) reading its settings method", refRel, au.Name)
	}
	pkgPath := path.Join(modulePath(a), src.AuthDir, au.Name)
	edited, err := app.AddImport(rel, data, pkgPath)
	if err != nil {
		return err
	}
	edited, err = app.AddStructField(rel, edited, "DataConfiguration", au.Name+" *"+au.Name+".Auth")
	if err != nil {
		return err
	}
	settings, edited, err := au.writeSettings(rel, edited, refRel, refData, src, receiver, written, spec, page, ch)
	if err != nil {
		return err
	}
	constructs := func(stmt ast.Stmt) bool { return written.constructs(stmt) != "" }
	// constructed says whether the construction's statements were written into
	// NewDataConfiguration, which the did line says.
	constructed := false
	if missing := undeclaredNames(refRel, refData, rel, data, statements, constructs); len(missing) > 0 {
		ch.handf(rel, statements, "NewDataConfiguration does not declare %s, which the construction of the %s auth reads as the skeleton writes it, so the auth is declared on DataConfiguration and not constructed: write the construction with the application's own names, before the DataConfiguration is built, and set the field. The skeleton's:", joinAnd(missing), au.Name)
	} else {
		if spec.MakesTenants() && !strings.Contains(statements, "Maker(") {
			ch.skipf("%s: a tenant is made through the %s auth, whose outlet serves the %s record, and the construction as the skeleton writes it hands it nothing to make one with, so it refuses to start (%s.Settings.%s is nil); build the roster before the auth and pass %s(<the roster>, <the live service>) in its Settings", rel, au.Name, spec.TenantPolicy.Record, au.Name, makerAccessor, spec.TenantPolicy.Maker())
		}
		// An anchor miss leaves the file as edited so far: the working copy is only
		// replaced by a result the editor produced.
		withConstruction, err := app.AddStatementsBeforeConstruction(rel, edited, "NewDataConfiguration", "DataConfiguration", statements)
		switch {
		case errors.Is(err, app.ErrNoAnchor):
			ch.skipf("%s: NewDataConfiguration builds no &DataConfiguration{...} literal, so the %s auth is declared but not constructed; construct it beside the %s auth and set the field", rel, au.Name, src.Name)
		case err != nil:
			return err
		default:
			edited, err = app.AddLiteralElement(rel, withConstruction, "NewDataConfiguration", "DataConfiguration", au.Name+": "+au.Name+"Auth")
			if err != nil {
				return err
			}
			constructed = true
		}
	}
	if err := os.WriteFile(a.Abs(rel), edited, mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	pkg, err := app.PackageName(rel, data)
	if err != nil {
		return err
	}
	accessor := path.Join(path.Dir(rel), au.Name+".go")
	if err := writeNew(a, accessor, fmt.Sprintf(`package %[1]s

import %[2]q

// %[3]s returns the %[4]s auth: its session manager and permission store, for the
// surface that binds to it.
func (c *DataConfiguration) %[3]s() *%[4]s.Auth {
	return c.%[4]s
}
`, pkg, pkgPath, au.Pascal(), au.Name)); err != nil {
		return err
	}
	if constructed {
		ch.didf("%s: the %s auth constructed on DataConfiguration beside the %s auth (field, construction, import)%s; %s: its accessor %s()", rel, au.Name, src.Name, settings, accessor, au.Pascal())
	} else {
		ch.didf("%s: the %s auth declared on DataConfiguration beside the %s auth (field, import)%s; %s: its accessor %s()", rel, au.Name, src.Name, settings, accessor, au.Pascal())
	}
	if err := au.reportClose(rel, edited, src.Name, ch); err != nil {
		return err
	}
	if !au.reportSiteAddress(data, edited, src, page, addresses, ch) {
		au.reportLoginPage(rel, data, edited, src, page, ch)
	}

	return nil
}

// writeSettings writes the new auth's settings method into the application's data level,
// as the skeleton writes it for the auth (the reference's, read from refData, the
// construction calling it on receiver): under the auth's name, without a directory
// registration of the skeleton's, and, unless a tenant is made through the auth, without
// the maker of an invited tenant and its doc comment's paragraph on the maker
// (authCopy.method), its receiver's type the application's environment struct, after the
// source auth's method (app.InsertMethod). The directory methods' settings then join its
// literal. It returns the words the did line names the settings by, and the file.
func (au Auth) writeSettings(rel string, edited []byte, refRel string, refData []byte, src *authSource, receiver string, written *authCopy, spec *authpkg.Spec, page string, ch *Change) (settings string, file []byte, err error) {
	srcMethod, method := src.Name+"Settings", au.Name+"Settings"
	structName := localStructOf(rel, edited, dataConstructor, receiver)
	if structName == "" {
		ch.skipf("%s: the construction reads the %s auth's settings from %s.%s(...), but no %s := &T{} names the struct the method is declared on, so %s was not written; write it for the %s auth beside %s, and pass the %s auth's directory registrations in it", rel, au.Name, receiver, method, receiver, method, au.Name, srcMethod, au.Name)

		return "", edited, nil
	}
	refStruct := localStructOf(refRel, refData, dataConstructor, receiver)
	start, end, ok := methodRange(refRel, refData, refStruct, method)
	if !ok {
		return "", nil, errors.Newf("the reference rendering's %s declares no %s of %s", refRel, method, refStruct)
	}
	text := written.method(string(refData[start:end]))
	if structName != refStruct {
		text = withReceiverType(text, structName)
	}
	edited, err = app.InsertMethod(rel, edited, structName, srcMethod, text)
	if err != nil {
		return "", nil, err
	}
	fields, edited, err := au.directoryFields(rel, edited, structName, spec, page, ch)
	if err != nil {
		return "", nil, err
	}
	for _, field := range fields {
		edited, err = app.AddMethodLiteralElement(rel, edited, structName, method, au.Name+".Settings", field)
		if err != nil {
			return "", nil, err
		}
	}

	return fmt.Sprintf(", its settings built by %s.%s, as the skeleton writes an auth's", structName, method), edited, nil
}

// outletLoginPage is the login page of the browser application the outlet serves, as the
// login-pages check reads it: /login at the root, <mount>/login elsewhere. It is empty
// where the outlet serves no browser application.
func outletLoginPage(o *app.Outlet) string {
	if o.WebApp == "" {
		return ""
	}

	return path.Join("/", o.WebApp, "login")
}

// reportClose says what is left of releasing the added auth when the data level closes,
// from the Close of DataConfiguration in the file the auth was declared in (src, as
// edited): nothing where Close releases it already; where it does not, that Close
// releases the source auth (from) and not this one, or that it releases neither; where
// the file declares no Close, where to release it.
func (au Auth) reportClose(rel string, src []byte, from string, ch *Change) error {
	receiver, err := receiverName(rel, src, dataConfigType, closeMethod)
	if errors.Is(err, app.ErrNoAnchor) {
		ch.skipf("%s declares no %s of %s, so nothing the command read releases the %s auth: release it where the data level is closed, beside the %s auth (its %s())", rel, closeMethod, dataConfigType, au.Name, from, closeMethod)

		return nil
	}
	if err != nil {
		return err
	}
	releases, err := app.HasCall(rel, src, dataConfigType, closeMethod, receiver+"."+au.Name+"."+closeMethod)
	if err != nil || releases {
		return err
	}
	call := receiver + "." + au.Name + "." + closeMethod + "()"
	releasesFrom, err := app.HasCall(rel, src, dataConfigType, closeMethod, receiver+"."+from+"."+closeMethod)
	if err != nil {
		return err
	}
	if releasesFrom {
		ch.skipf("%s: %s releases the %s auth and not the %s auth; release it beside the %s auth (%s)", rel, closeMethod, from, au.Name, from, call)
	} else {
		ch.skipf("%s: %s releases neither the %s auth nor the %s auth; release the %s auth there (%s)", rel, closeMethod, from, au.Name, au.Name, call)
	}

	return nil
}

// reportLoginPage says where the links the added auth mails open. Where the outlet
// serves a browser application the auth's settings name its login page, and the change
// says so. Where they do not, because the outlet serves none or the settings method
// was not written, the line leads what is left: the invitation the next release mails
// to the auth's first administrator opens no page that signs the auth's people in,
// until the setting names one.
func (au Auth) reportLoginPage(rel string, before, after []byte, src *authSource, page string, ch *Change) {
	quoted := []byte(`"` + page + `"`)
	if page != "" && bytes.Count(after, quoted) > bytes.Count(before, quoted) {
		ch.didf("%s: the %s auth's MailLoginURL is the %s outlet's login page (the application's public address, APP_PUBLIC_URL, and %s), so every link the auth mails opens where its people sign in; its Mail is the application's one sender, as the %s auth's is", rel, au.Name, au.Outlet, page, src.Name)

		return
	}
	why := fmt.Sprintf("the %s outlet serves no browser application, so the auth has no login page of its own", au.Outlet)
	if page != "" {
		why = fmt.Sprintf("its settings method was not written, so nothing names the %s outlet's login page (%s)", au.Outlet, page)
	}
	line := fmt.Sprintf("%[1]s: the %[2]s auth's MailLoginURL does not open a page that signs the %[2]s auth's people in: %[3]s. Set MailLoginURL in the %[2]s auth's settings (%[2]s.Settings.MailLoginURL) before the next release: the invitation that release mails to the auth's first administrator will not open until the setting names the page that signs the %[2]s auth's people in, the application's public address (APP_PUBLIC_URL) and that page's path", rel, au.Name, why)
	ch.Skipped = append([]string{line}, ch.Skipped...)
}

// directoryFields reads the auth's directory methods' settings from the environment:
// the environment struct gains each method's variables, and the returned elements are
// the login page and one settings literal per method, for the auth's Settings literal.
// An auth with no directory method takes none; without an environment struct
// (structName empty) the login page alone.
func (au Auth) directoryFields(rel string, edited []byte, structName string, spec *authpkg.Spec, page string, ch *Change) (fields []string, file []byte, err error) {
	if !au.directory() {
		return nil, edited, nil
	}
	if page == "" {
		page = unservedLoginPage
	}
	fields = []string{fmt.Sprintf("LoginURL: %q", page)}
	if structName == "" {
		return fields, edited, nil
	}
	for i := range spec.Methods {
		method := &spec.Methods[i]
		if !method.Directory() {
			continue
		}
		literal, edited2, err := addMethodEnv(rel, edited, structName, au.Name, method)
		if err != nil {
			return nil, nil, err
		}
		edited = edited2
		fields = append(fields, method.Pascal()+": "+au.Name+"."+literal)
		ch.didf("%s: %s reads the %s auth's %s registration from %s", rel, structName, au.Name, method.Name, strings.Join(methodVariables(au.Name, method), ", "))
	}

	return fields, edited, nil
}

// Meaning explains an auth in this framework and names the wiring left to do.
func (au Auth) Meaning() string {
	var b strings.Builder
	methods := au.methods()
	listed := make([]string, 0, len(methods))
	declarations := make([]string, 0, len(methods))
	for i := range methods {
		m := &methods[i]
		listed = append(listed, methodSentence(m))
		declarations = append(declarations, m.Declaration())
	}
	fmt.Fprintf(&b, "An auth is a population that holds roles in its own permission store and signs in through the methods registered on its Auth session, and it is a package: `pkg/auth/%[1]s` owns the %[1]s session manager (one `session.Auth` over the tables `%[2]sSessions`, `%[2]sSessionUsers`, `%[2]sSessionIdentities`, `%[2]sSessionAuthEvents`, `%[2]sSessionPendingSignIns`, `%[2]sSessionSignInAttempts`, `%[2]sSessionSignInMethods` and `%[2]sSessionMailLinks`; cookie `%[1]s`), the %[1]s permission store (tables prefixed `%[2]s`), and the role file `pkg/auth/%[1]s/roles.json`, embedded in the package and handed to the permission engine as the release's default roles (`access.WithDefaultRoles`). The engine signals its policy writes to the application's other instances through the live service (`access.WithChangeSignal` over `resource.KindPolicy`, built by the library's `identity.PolicySignal` from the `Settings.Signals` the data level passes), which the `change-signal` check holds every engine to. Its methods, each in its own file named for the registration: %[3]s. A person in two auths is two unrelated principals. The data level now constructs it beside the other auths%[4]s.\n\n", au.Name, au.Pascal(), strings.Join(listed, "; "), au.registrationNote())
	b.WriteString("Left to wire:\n\n")
	items := []string{
		fmt.Sprintf("Serve it from the %[3]s outlet. The outlet's declaration now names the auth with its methods (`generation.Auth(\"<module>/pkg/auth/%[1]s\", %[2]s)` on its `WithRouterOutlet`, or on `GenerateRoutes` for the default outlet), so the regenerated router mounts the %[1]s auth's session group under the outlet's prefix with one login route per method (`user/<registration>/login`, the callback and front-channel logout of a directory method, the password method's `user/password/login`), the methods route the login page renders from (`user/methods`), the pending sign-in routes, the invitation routes (`user/invitation`, which the login page opens a mailed invitation through) and the address routes (`user/email`), and with two auths declared binds the group's requests to the auth (`resource.BindAuth(%[1]s.Name)`) so permission checks and tenant visibility answer from the %[1]s store, and the library refuses a request asked of another auth's permission engine. The command gives the App what the generated `Handlers` and the generated contract now require, where the App is the base's: the Configurer hands it the %[1]s auth and the auth's identity client, the App holds the auth's session handlers, its identity client and its permission engine and answers a session's permissions from the engine of the auth the request came through, an additional outlet's `<Outlet>()` returns the %[1]s auth's `*%[1]s.Handlers` in place of the handlers of the auth the outlet served before, and every test configurer that builds that App answers the new accessors (the did lines say what was written, and the skipped lines what an App that is not the base's still needs). In the sites layout the App is the one of the outlet's site, and no other site is touched. The default outlet's session surface is the App's embedded `*<auth>.Handlers`: where the outlet is the only one of its program that declares an auth and the program generated no management before (a site `impulse add site` laid in), the command points the embedded handlers, the App's permission engine and its identity client at the %[1]s auth; anywhere else it stays yours to change. The outlet's web app names the auth's XSRF cookie, `%[1]s.XSRFCookie` (`%[1]s-xsrf`), in its HttpClient configuration (`withXsrfConfiguration`), since the browser echoes that cookie in the X-XSRF-TOKEN header, and its login page renders from the methods route. %[4]s Under a hand-written router the declaration carries no Auth to point, and the skipped list above says to mount the group in the router.", au.Name, strings.Join(declarations, ", "), au.Outlet, webPlan()),
		fmt.Sprintf("Check its roles. The package hands its role file to the engine when the data level constructs it; a release and the development bootstrap both check the role policy of every auth the `Auths` of `pkg/deploy`'s `Command` name, and print what the store holds that the release cannot use as written; the lines above say whether the command named the %[1]s auth there.%[2]s Add the %[1]s auth's row to the roles validation test in `pkg/deploy` (`access.ValidateRoles` over the collection, parsing `%[1]s.Roles()`), its expected warnings empty, so a warning the deploy would print is accepted in code or fixed in the role; `impulse check` warns while the row is missing.", au.Name, au.identitiesNote()),
		mailItem(au.Name, au.Outlet, !au.rolesSynced()),
	}
	if !au.rolesSynced() {
		items = append(items, signUpItem(au.Name))
	}
	if au.directory() {
		items = append(items, fmt.Sprintf("Register it. The environment template now carries each directory method's variables (`APP_%s_<REGISTRATION>_*`): set the redirect URL to the browser-facing callback under the %s outlet's prefix (through the dev proxy in development), and fill the rest in when the application is registered with its directory. Until then the Procfile builds with the session library's `skipAuth` tag, which simulates the directory: a registration's button opens the development sign-in page, where a developer picks a person or types a name, and a script or a test names the person in the address (`<prefix>/user/<registration>/login?as=<person>`).", strings.ToUpper(au.Name), au.Outlet))
	}
	items = append(items,
		fmt.Sprintf("Release it. Close the %s auth where the data level closes the others.", au.Name),
		fmt.Sprintf("Prove the segmentation in the integration tests: a %[1]s sign-in is refused by every other auth's surface, another auth's session is refused by the %[1]s surface, and a username that exists in two auths is two principals with separate roles.%[2]s", au.Name, au.skipAuthTests()),
	)
	for i, item := range items {
		fmt.Fprintf(&b, "%d. %s\n", i+1, item)
	}
	b.WriteString("\nData consequence: none for existing people, since the new auth starts empty. If people are to move from another auth into this one, their accounts and roles are re-created here by a migration a person reviews, and the old auth keeps or deletes them by decision, never by default.\n")

	return b.String()
}

// methodSentence describes one method for the brief.
func methodSentence(m *authpkg.Method) string {
	switch m.Kind {
	case app.MethodPassword:
		sentence := "`password`, a username and password checked against the users table"
		if shape := passwordShape(m); shape != "" {
			sentence += " (" + shape + ")"
		}

		return sentence
	case app.MethodAzure:
		return fmt.Sprintf("`%s`, Microsoft Entra over OpenID Connect (`azure.SignIn`), role membership the %s's", m.Name, m.Authority)
	case app.MethodGoogle:
		return fmt.Sprintf("`%s`, Google Workspace over OpenID Connect (`google.SignIn`), role membership the %s's", m.Name, m.Authority)
	case app.MethodOIDC:
		return fmt.Sprintf("`%s`, an organization's identity provider over OpenID Connect (`oidc.SignIn`, the generic method: a provider known by its issuer alone, such as Okta or Keycloak), role membership the %s's", m.Name, m.Authority)
	case app.MethodPersona:
		return fmt.Sprintf("`%s`, the persona sign-in of the test environments over OpenID Connect (`oidc.SignIn` against the persona provider, registered only where the provider is configured), role membership the application's", m.Name)
	default:
		return "`" + m.Name + "`"
	}
}

// registrationNote says how the data level reads a directory method's settings.
func (au Auth) registrationNote() string {
	if !au.directory() {
		return ""
	}

	return ", reading each directory method's settings from the environment under the registration's variables (`APP_<AUTH>_<REGISTRATION>_*`), the convention bedrock supplies them under per environment, and registering a Google, Microsoft or identity-provider method only where its client ID is set, so an environment with no client for one has no button for it"
}

// identitiesNote says what the bootstrap does with development identities for the
// methods' authorities.
func (au Auth) identitiesNote() string {
	if au.authority() == AuthorityDirectory {
		return " Seed no role assignments for the directory-run method: the directory assigns them, and the role file defines what each role may do; its declaration chains `.SyncsRoles()` (the method file's `RoleSync`), so the generated management shows these people's roles as the directory's and never writes them."
	}

	return fmt.Sprintf(" Give the %[1]s auth its development identities: a list of its own in the bootstrap identities file (`cmd/bootstrap/users.json`), kept apart from the other auths' identities, with a login with a password for the password method and role assignments by username under `global`, `everyDomain` and `domains` for a directory method; and an element for that list in the `Logins` of the bootstrap's `deployment.Bootstrap` (`cmd/bootstrap/main.go`): the list's key, what a printed line and an error call one of its entries, whether its entries carry a password, and the %[1]s auth's session API and user manager.", au.Name)
}

// skipAuthTests says how a directory method is proven in the tests.
func (au Auth) skipAuthTests() string {
	if !au.directory() {
		return ""
	}

	return " Prove the directory methods under `-tags skipAuth` with the library's simulated sign-in (`sessiontest.Browser.SignInThroughDirectory`, which names the registration and the person, and follows the login route to the callback); the reference's `test/integration/outlets_test.go` signs in through the simulated directory with the round trip under that helper (`sessiontest.Browser.DirectoryRoundTrip`, in its harness's `loginPortal`); under the default build it skips the test and says why, so `go test ./...` without the tag skips them visibly and CI runs with it."
}
