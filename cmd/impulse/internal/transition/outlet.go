package transition

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/go-playground/errors/v5"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/brand"
	"github.com/impulseframework/impulse/cmd/impulse/internal/check"
	"github.com/impulseframework/impulse/cmd/impulse/internal/htmledit"
	"github.com/impulseframework/impulse/cmd/impulse/internal/jsonedit"
	"github.com/impulseframework/impulse/cmd/impulse/internal/lines"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton"
)

// Outlet adds a router outlet to a flat application: a second URL space on the same
// host, either a browser surface bound to an auth (a session outlet, which gets its own
// generated client and browser project) or a machine surface whose requests carry the
// bearer tokens an auth issues (a machine outlet).
type Outlet struct {
	// Name is the outlet's lowerCamelCase name, as WithRouterOutlet and @outlet use it.
	Name string
	// Prefix is the outlet's URL prefix without slashes at either end: portal/api.
	Prefix string
	// Sessions marks a session outlet.
	Sessions bool
	// Auth names the auth package the outlet binds to, pkg/auth/<Auth>: the auth whose
	// sessions a session outlet serves, or the auth whose Auth issues a machine outlet's
	// tokens. Empty binds the outlet to the auth the default outlet declares: the
	// application's only auth when impulse new composes the outlet.
	Auth string
	// Fresh says impulse new composes the outlet into an application it rendered a moment
	// before. The command then renames the console's old API path itself, in the console's
	// browser files and in every line that names it; impulse add outlet hands that rename
	// to the agent, since nothing in the text tells the console's path from another
	// service's.
	Fresh bool
}

// ReferenceCandidate is the embedded skeleton with both outlet kinds wired.
const ReferenceCandidate = "outlets"

// readmeFile is the application's README, prose a transition edits where it names routes.
const readmeFile = "README.md"

var outletNameRE = regexp.MustCompile(`^[a-z][A-Za-z0-9]*$`)

// Command is the impulse command line for the transition.
func (o Outlet) Command() string {
	kind := "--tokens " + o.Auth
	if o.Sessions {
		kind = "--auth " + o.Auth
	}

	return fmt.Sprintf("impulse add outlet %s --prefix %s %s", o.Name, o.Prefix, kind)
}

// Validate checks the outlet against the application before anything is changed.
func (o Outlet) Validate(a *app.App) error {
	if !outletNameRE.MatchString(o.Name) || o.Name == defaultOutletName {
		return errors.Newf("outlet name %q: use a lowerCamelCase identifier other than default", o.Name)
	}
	if o.Prefix == "" || strings.HasPrefix(o.Prefix, "/") || strings.HasSuffix(o.Prefix, "/") {
		return errors.Newf("outlet prefix %q: name the URL prefix without slashes at either end, such as portal/api", o.Prefix)
	}
	p := a.Profile()
	switch {
	case len(p.Sites) == 0:
		return errors.New("no generator program emits handlers; the application has no site to add an outlet to")
	case len(p.Sites) > 1:
		return errors.New("adding an outlet to an application in the sites layout is not supported yet")
	}
	site := &p.Sites[0]
	g := site.Generator
	if g.RoutesDir() == "" {
		return errors.Newf("%s: an outlet needs GenerateRoutes", g.File)
	}
	for i := range site.Outlets {
		existing := &site.Outlets[i]
		if existing.Name == o.Name {
			return errors.Newf("%s: outlet %s is already declared", existing.Pos, o.Name)
		}
	}
	if o.Sessions && defaultTarget(g) == nil {
		return errors.Newf("%s: a session outlet's client is declared beside the default outlet's, but no GenerateTypescript target without ForOutlet names one", g.File)
	}
	if o.Sessions || o.Auth != "" || site.GeneratedRouter {
		if _, _, err := o.binding(a, site); err != nil {
			return err
		}
	}

	return nil
}

// binding resolves the auth the outlet binds to: the package --auth or --tokens names,
// or the auth the default outlet declares when none is named. A session outlet's comes
// with the methods its Auth registers, which its declaration carries; a machine outlet's
// is the auth whose Auth issues its tokens, which under the generated router a session
// outlet of the program must declare, since its people issue the tokens there. Under a
// hand-written router that declares no Auth there is nothing to bind to in the program,
// and both results are empty.
func (o Outlet) binding(a *app.App, site *app.Site) (name string, auth *app.OutletAuth, err error) {
	if o.Auth == "" {
		if site.Default.Auth == nil {
			if site.GeneratedRouter {
				return "", nil, errors.Newf("%s: the default outlet declares no Auth to bind the %s outlet to; under GenerateRouter the console's GenerateRoutes carries Auth(<package>, <methods>), or --auth names the auth", site.Generator.File, o.Name)
			}

			return "", nil, nil
		}

		return authName(a, site.Default.Auth.ImportPath), site.Default.Auth, nil
	}
	for i := range a.AuthPackages {
		p := &a.AuthPackages[i]
		if p.Name != o.Auth {
			continue
		}
		if !o.Sessions {
			if site.GeneratedRouter && !issuerDeclared(site, p.Path) {
				return "", nil, errors.Newf("%s: the %s auth serves no session outlet, so its Auth cannot issue the %s outlet's tokens; a machine outlet carries the tokens of an auth a session outlet binds to, where its people issue them, and those auths are %s", site.Generator.File, o.Auth, o.Name, sessionAuthNames(a, site))
			}

			return p.Name, &app.OutletAuth{ImportPath: p.Path}, nil
		}
		var registered *app.Auth
		for j := range a.Auths {
			if path.Dir(a.Auths[j].File) == p.Dir {
				registered = &a.Auths[j]

				break
			}
		}
		if registered == nil || len(registered.Methods) == 0 {
			return "", nil, errors.Newf("%s: the %s auth registers no sign-in method the scan reads (session.PasswordSignIn, azure.SignIn, google.SignIn), so an outlet cannot declare its methods", p.Dir, o.Auth)
		}
		auth := &app.OutletAuth{ImportPath: p.Path}
		for j := range registered.Methods {
			m := &registered.Methods[j]
			if app.MethodConstructor(m.Kind) == "" {
				return "", nil, errors.Newf("%s:%d: the %s auth registers a %s method, which the generated router does not compose", m.File, m.Line, o.Auth, m.Kind)
			}
			auth.Methods = append(auth.Methods, app.AuthMethodArg{Kind: m.Kind, Name: m.Name})
		}

		return p.Name, auth, nil
	}

	return "", nil, errors.Newf("no auth package pkg/auth/%s to bind the %s outlet to; the auths are %s (impulse add auth adds one)", o.Auth, o.Name, authNames(a))
}

// issuerDeclared reports whether a session outlet of the site binds to the auth package
// at importPath, so its Auth can issue a machine outlet's tokens.
func issuerDeclared(site *app.Site, importPath string) bool {
	all := site.AllOutlets()
	for i := range all {
		if all[i].Auth != nil && all[i].Auth.ImportPath == importPath {
			return true
		}
	}

	return false
}

// sessionAuthNames lists the auths the site's session outlets bind to, or says there
// are none.
func sessionAuthNames(a *app.App, site *app.Site) string {
	var names []string
	all := site.AllOutlets()
	for i := range all {
		if all[i].Auth != nil {
			names = append(names, authName(a, all[i].Auth.ImportPath))
		}
	}

	return listed(names)
}

// authName is the name of the auth package at an import path: the package's directory
// name, as the auths are named.
func authName(a *app.App, importPath string) string {
	for i := range a.AuthPackages {
		if a.AuthPackages[i].Path == importPath {
			return a.AuthPackages[i].Name
		}
	}

	return path.Base(importPath)
}

// authNames lists the application's auths, or says there are none.
func authNames(a *app.App) string {
	names := make([]string, 0, len(a.AuthPackages))
	for i := range a.AuthPackages {
		names = append(names, a.AuthPackages[i].Name)
	}

	return listed(names)
}

// Apply makes the deterministic half of the transition: the generator program gains the
// outlet and, for a session outlet, a generated client; the browser project is written
// from the skeleton's, rendered for the application's names and the outlet's auth, with
// its prefix, base path and port its own, and registered in the workspace and the
// Procfile as the skeleton registers its browser project; a console that was alone at the root moves under its
// own path, since no browser application is mounted at / beside another, and the
// application's own sources follow it; go generate emits the outlet's routes, handlers,
// and client; and, under the generated router, the App answers what the regenerated
// Handlers asks of it for the outlet, so the application builds and passes its own checks
// as the command leaves it. That last half is written after go generate, since it names
// the types the regenerated router declares. In the flat layout the README's Layout
// section lists the browser project and its Browser apps section speaks of it, and the
// comment at the head of the Procfile describes its process, where each is still the
// tool's (browserAccounts). The outlet's members and what the tests prove of it are the
// agent's.
func (o Outlet) Apply(ctx context.Context, a *app.App, exec check.Execer) (*Change, error) {
	if err := o.Validate(a); err != nil {
		return nil, err
	}
	site := &a.Profile().Sites[0]
	g := site.Generator
	var (
		name string
		auth *app.OutletAuth
	)
	if o.Sessions || o.Auth != "" || site.GeneratedRouter {
		var err error
		if name, auth, err = o.binding(a, site); err != nil {
			return nil, err
		}
		o.Auth = name
	}
	opening, err := readOpening(a)
	if err != nil {
		return nil, err
	}
	browsers, err := readBrowserAccounts(a)
	if err != nil {
		return nil, err
	}
	ch := &Change{Command: o.Command()}

	// The browser project is written from the tool's own rendering, made before anything
	// is written, so a rendering that fails refuses the command with nothing changed.
	var source *referenceProject
	if o.Sessions {
		ref, err := newReference(a, site, tenantSite(a), o.projectAuth(a), o.Name)
		if err != nil {
			return nil, err
		}
		defer ref.close()
		if source, err = ref.browserProject(); err != nil {
			return nil, err
		}
	}
	if err := o.editProgram(a, site, auth, ch); err != nil {
		return nil, err
	}
	var moved *consoleLines
	if o.Sessions {
		if err := o.renderProject(a, g, source, auth, ch); err != nil {
			return nil, err
		}
		// The README and the Procfile's comment speak of the workspace's browser
		// applications as they are now, before the console's move notes the lines of each
		// that name its old API by number.
		if err := browsers.retell(a, ch); err != nil {
			return nil, err
		}
		var err error
		if moved, err = o.moveConsole(a, site, ch); err != nil {
			return nil, err
		}
		if site.GeneratedRouter {
			if err := writeServerBrands(a, ch); err != nil {
				return nil, err
			}
		}
	}

	if err := generate(ctx, a, exec, ch, "go generate ./... failed, so the outlet's routes, handlers, and client are not generated yet; fix the cause and run it:", fmt.Sprintf("ran go generate ./..., which emitted the %s outlet's routes and handlers%s", o.Name, o.clientNote())); err != nil {
		return nil, err
	}
	if err := o.serve(a, site, auth, ch); err != nil {
		return nil, err
	}
	if _, err := opening.retell(a, ch); err != nil {
		return nil, err
	}
	// Nothing edits the application after this: the lines the move noted are named where
	// they are now.
	if err := moved.report(a, ch); err != nil {
		return nil, err
	}

	return ch, nil
}

func (o Outlet) clientNote() string {
	if o.Sessions {
		return " and its browser client"
	}

	return ""
}

// editProgram adds WithRouterOutlet after GenerateRoutes and, for a session outlet, a
// GenerateTypescript target for the outlet copied from the default outlet's. Under the
// generated router the declaration says how the outlet authenticates: a session outlet
// binds to its auth (the one --auth names, else the default outlet's) and serves its
// browser application at /<name>, a machine outlet declares Tokens with the import path
// of the auth whose Auth issues its tokens (the one --tokens names, else the default
// outlet's); under a hand-written router a session outlet declares ServesSessions and
// the brief names the auth.
func (o Outlet) editProgram(a *app.App, site *app.Site, auth *app.OutletAuth, ch *Change) error {
	g := site.Generator
	src, mode, err := readFile(a, g.File)
	if err != nil {
		return err
	}
	option := fmt.Sprintf("generation.WithRouterOutlet(%q, %q)", o.Name, o.Prefix)
	summary := option
	switch {
	case site.GeneratedRouter && o.Sessions:
		authText := authDeclaration(auth)
		webApp := fmt.Sprintf("generation.WebApp(%q)", "/"+o.Name)
		option = fmt.Sprintf("generation.WithRouterOutlet(%q, %q,\n\t\t\t%s,\n\t\t\t%s,\n\t\t)", o.Name, o.Prefix, authText, webApp)
		summary = fmt.Sprintf("generation.WithRouterOutlet(%q, %q, %s, %s)", o.Name, o.Prefix, authText, webApp)
	case site.GeneratedRouter:
		option = fmt.Sprintf("generation.WithRouterOutlet(%q, %q, generation.Tokens(%q))", o.Name, o.Prefix, auth.ImportPath)
		summary = option
	case o.Sessions:
		option = fmt.Sprintf("generation.WithRouterOutlet(%q, %q, generation.ServesSessions())", o.Name, o.Prefix)
		summary = option
	}
	edited, err := app.InsertOptions(g.File, src, "GenerateRoutes", []string{option})
	if err != nil {
		return err
	}
	bound := ""
	switch {
	case o.Sessions && !site.GeneratedRouter && o.Auth != "":
		bound = fmt.Sprintf("; the outlet binds to the %s auth, whose session group the hand-written router composes", o.Auth)
	case !o.Sessions && !site.GeneratedRouter && o.Auth != "":
		bound = fmt.Sprintf("; the outlet carries the %s auth's tokens, whose token check the hand-written router composes", o.Auth)
	}
	ch.didf("%s: added %s%s", g.File, strings.TrimPrefix(summary, "generation."), bound)

	if o.Sessions {
		target := defaultTarget(g)
		newDir := o.clientDir(a, target.Dir)
		forOutlet := fmt.Sprintf("generation.ForOutlet(%q)", o.Name)
		clone, err := app.CloneTypescriptOption(g.File, src, target.Dir, newDir, forOutlet)
		if err != nil {
			return err
		}
		options := "with the default target's options"
		if clone == "" {
			clone, options = fmt.Sprintf("generation.GenerateTypescript(%q, %s)", newDir, forOutlet), "with no options of its own"
		}
		edited, err = app.InsertOptions(g.File, edited, "GenerateTypescript", []string{clone})
		if err != nil {
			return err
		}
		ch.didf("%s: added GenerateTypescript(%q, ForOutlet(%q), ...) %s", g.File, newDir, o.Name, options)
	}

	if err := os.WriteFile(a.Abs(g.File), edited, mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}

	return nil
}

// clientDir is where the outlet's generated client goes: the default target's path with
// the browser project's directory replaced by the outlet's.
func (o Outlet) clientDir(a *app.App, defaultDir string) string {
	w, ok := a.WebAppFor(defaultDir)
	if !ok {
		return path.Join(path.Dir(path.Dir(defaultDir)), o.Name, path.Base(defaultDir))
	}
	rel := strings.TrimPrefix(strings.TrimPrefix(defaultDir, w.Dir), "/")
	_, inProject, _ := strings.Cut(rel, "/")
	if projects, err := a.ReadAngular(w.Dir); err == nil {
		if p, ok := app.ProjectFor(projects, rel); ok && p.Root != "" {
			inProject = strings.TrimPrefix(strings.TrimPrefix(rel, p.Root), "/")
		}
	}

	return path.Join(w.Dir, o.Name, inProject)
}

// defaultTarget is the GenerateTypescript target of the default outlet, or nil.
func defaultTarget(g *app.Generator) *app.TSTarget {
	for _, t := range g.TypescriptTargets() {
		if t.Outlet == "" {
			return &t
		}
	}

	return nil
}

// skippedNames are the directories a project copy leaves out: build products and the
// generated client, which go generate writes for the new target.
var skippedNames = map[string]bool{"node_modules": true, "dist": true, ".angular": true, ".yalc": true}

// projectAuth is the auth the outlet's browser project is written for: the one the
// outlet binds to, else the application's first auth by name, else none, which keeps the
// skeleton's placeholder auth.
func (o Outlet) projectAuth(a *app.App) string {
	if o.Auth != "" {
		return o.Auth
	}

	return firstAuthPackage(a)
}

// firstAuthPackage is the name of the application's first auth package by name, empty
// where it has none.
func firstAuthPackage(a *app.App) string {
	names := make([]string, 0, len(a.AuthPackages))
	for i := range a.AuthPackages {
		names = append(names, a.AuthPackages[i].Name)
	}
	if len(names) == 0 {
		return ""
	}

	return slices.Min(names)
}

// renderProject writes the outlet's browser project from the skeleton's (source, the
// reference rendering's browser project) into the workspace that holds the default
// outlet's client, with its API prefix, base path and names its own, and registers it in
// angular.json, the package scripts, and the Procfile as the skeleton registers its
// browser project. Nothing is read from the console's files. The project is fitted to the
// program and the auth (fitProject). Each registration it cannot make is recorded as
// skipped.
func (o Outlet) renderProject(a *app.App, g *app.Generator, source *referenceProject, auth *app.OutletAuth, ch *Change) error {
	target := defaultTarget(g)
	w, ok := a.WebAppFor(target.Dir)
	if !ok {
		ch.skipf("no browser workspace (angular.json) holds %s, so no browser project was written for %s; create one", target.Dir, o.Name)

		return nil
	}
	projects, err := a.ReadAngular(w.Dir)
	if err != nil {
		return err
	}
	rel := strings.TrimPrefix(strings.TrimPrefix(target.Dir, w.Dir), "/")
	project, ok := app.ProjectFor(projects, rel)
	if !ok || project.Root == "" {
		ch.skipf("%s/angular.json has no project rooted at a directory holding %s, so no browser project was written for %s; create one", w.Dir, rel, o.Name)

		return nil
	}
	newRoot := o.Name
	if _, err := os.Stat(a.Abs(path.Join(w.Dir, newRoot))); err == nil {
		return errors.Newf("%s/%s already exists; the %s browser project would be written there", w.Dir, newRoot, o.Name)
	}
	authName := o.projectAuth(a)
	rewrites := append(moveRewrites(source.prefix, source.mount, o.Prefix, "/"+o.Name), projectRewrites(source.workspace, source.root, newRoot)...)
	if cookie := declaredXSRFCookie(a, authName); cookie != "" && cookie != authName+"-xsrf" {
		// The skeleton names the cookie its auth issues by the auth's name; this auth's
		// construction names another.
		rewrites = append(rewrites, rewrite{"cookieName: '" + authName + "-xsrf'", "cookieName: '" + cookie + "'"})
	}
	if err := copyProject(source.dir, a.Abs(path.Join(w.Dir, newRoot)), rewrites); err != nil {
		return err
	}
	// The generator opens the client directory before it writes, and the copy left it
	// out when it held only generated files.
	if err := os.MkdirAll(a.Abs(o.clientDir(a, target.Dir)), 0o755); err != nil {
		return errors.Wrap(err, "os.MkdirAll()")
	}
	forAuth := ""
	if authName != "" {
		forAuth = "for the " + authName + " auth "
	}
	ch.didf("%s/%s: the %s browser project, rendered from the skeleton %sunder the name %s, with its API at /%s and its pages under /%s/", w.Dir, newRoot, o.Name, forAuth, source.title, o.Prefix, o.Name)

	if err := fitProject(a, g, path.Join(w.Dir, newRoot, source.sources), authName, auth, ch); err != nil {
		return err
	}

	port := 0
	for i := range projects {
		port = max(port, projects[i].DevPort)
	}
	if port > 0 {
		port++
	}
	if err := o.registerProject(a, w.Dir, project.Name, source, port, ch); err != nil {
		return err
	}
	o.registerScripts(a, w.Dir, project.Name, source, ch)
	o.registerProcess(a, project.Name, source, ch)

	return nil
}

// fitProject fits a browser project written from the skeleton for the auth (sources, its
// source root) to the program and the auth it serves: where the program generates no
// management of the auth, the project's pages of that management and their tests are
// taken out, as impulse add auth leaves an outlet's project for such a program; where the
// auth's directory gives every role, its test of the dialogs and its menu test are
// written as a Directory roles start writes the console's.
func fitProject(a *app.App, g *app.Generator, sources, authName string, auth *app.OutletAuth, ch *Change) error {
	bound := authName
	if bound == "" {
		bound = skeleton.PlaceholderAuth
	}
	if g.IdentityDir() == "" {
		if err := (Auth{Name: bound}).rebindPagesAndTests(a, sources, bound, false, ch); err != nil {
			return err
		}
	}
	if auth == nil || !slices.ContainsFunc(auth.Methods, func(m app.AuthMethodArg) bool { return m.SyncsRoles }) {
		return nil
	}
	start := &DirectoryStart{Auth: bound}
	if err := start.editMenuSpec(a, ch, path.Join(sources, appMenusSpecFile)); err != nil {
		return err
	}

	return start.writeDialogsSpec(a, ch, path.Join(sources, appDialogsSpecFile))
}

// projectRewrites are the substitutions that name a browser project written from another
// where the skeleton spells its project's name: the output directories of its build and
// its tests, and its brand declaration's path.
func projectRewrites(workspace, from, to string) []rewrite {
	return []rewrite{
		{"out-tsc/spec/" + from, "out-tsc/spec/" + to},
		{"out-tsc/" + from, "out-tsc/" + to},
		{path.Join(workspace, from, brand.DeclarationFile), path.Join(workspace, to, brand.DeclarationFile)},
	}
}

// declaredXSRFCookie is the XSRF cookie the named auth's own construction names
// (session.WithXSRFCookieName), empty where it names none or the auth is not read.
func declaredXSRFCookie(a *app.App, name string) string {
	for i := range a.AuthPackages {
		pkg := &a.AuthPackages[i]
		if pkg.Name != name {
			continue
		}
		for j := range a.Auths {
			if path.Dir(a.Auths[j].File) == pkg.Dir {
				return a.Auths[j].XSRFCookieName
			}
		}
	}

	return ""
}

// moveRewrites are the textual substitutions that move a browser project from one API
// prefix and mount path to another: the proxy and client prefix, the base element, the
// web app manifest's id (the mount path, which identifies the installed application),
// and the base URL, which an application at the root writes empty in development.
func moveRewrites(oldPrefix, oldMount, newPrefix, newMount string) []rewrite {
	oldBase, newBase := basePath(oldMount), basePath(newMount)
	rewrites := []rewrite{
		{"'/" + oldPrefix + "/'", "'/" + newPrefix + "/'"},
		{"'/" + oldPrefix + "'", "'/" + newPrefix + "'"},
		baseElementRewrite(oldMount, newMount),
		manifestIDRewrite(oldMount, newMount),
		{"baseUrl: '" + oldBase + "'", "baseUrl: '" + newBase + "'"},
	}
	if oldBase == "/" {
		rewrites = append(rewrites, rewrite{"baseUrl: ''", "baseUrl: '" + newBase + "'"})
	}

	return rewrites
}

type rewrite struct{ old, new string }

// baseElementRewrite is the rewrite of moveRewrites that moves a page's base element, which a
// project moved in place has made on the page's own reader (moveBaseElement).
func baseElementRewrite(oldMount, newMount string) rewrite {
	return rewrite{`<base href="` + basePath(oldMount) + `" />`, `<base href="` + basePath(newMount) + `" />`}
}

// indexFile is a browser project's entry page, from the project's root.
const indexFile = "src/index.html"

// moveBaseElement sets the href of the page's first base element at the old mount's base
// path to the new mount's, however the element is written. It reports whether it did; a
// page without one is left as it is.
func moveBaseElement(a *app.App, rel, oldMount, newMount string) (bool, error) {
	data, mode, err := readFile(a, rel)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, err
	}
	doc := htmledit.Parse(data)
	for _, t := range doc.Tokens() {
		if (t.Kind != htmledit.Start && t.Kind != htmledit.SelfClosing) || t.Name != "base" {
			continue
		}
		i := slices.IndexFunc(t.Attrs, func(attr htmledit.Attr) bool { return attr.Name == "href" && attr.Value == basePath(oldMount) })
		if i < 0 {
			continue
		}
		if err := os.WriteFile(a.Abs(rel), doc.Apply(htmledit.SetAttr(t, &t.Attrs[i], basePath(newMount))), mode); err != nil {
			return false, errors.Wrap(err, "os.WriteFile()")
		}

		return true, nil
	}

	return false, nil
}

// manifestIDRewrite is the rewrite of moveRewrites that moves a web app manifest's id, which
// a project moved in place has made on the manifest's own reader (moveManifest).
func manifestIDRewrite(oldMount, newMount string) rewrite {
	return rewrite{`"id": "` + basePath(oldMount) + `"`, `"id": "` + basePath(newMount) + `"`}
}

// manifestFile is a browser project's web app manifest, from the project's root.
const manifestFile = "public/manifest.webmanifest"

// moveManifest sets the id of the project's web app manifest, the base path that identifies
// the installed application, from the old mount's to the new one's, where it is the old. A
// project without a manifest, or with one that is not strict JSON, is left as it is.
func moveManifest(a *app.App, rel, oldMount, newMount string) (bool, error) {
	data, mode, err := readFile(a, rel)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, err
	}
	var id *jsonedit.Node
	doc, err := jsonedit.Parse(data)
	if err == nil {
		id = doc.At("id")
	}
	if id == nil || id.Kind != jsonedit.String || id.Str != basePath(oldMount) {
		return false, nil
	}
	edited, err := doc.Apply(jsonedit.SetString(id, basePath(newMount)))
	if err != nil {
		return false, err
	}
	if err := os.WriteFile(a.Abs(rel), edited, mode); err != nil {
		return false, errors.Wrap(err, "os.WriteFile()")
	}

	return true, nil
}

// copyProject copies a project directory, skipping build products and generated files,
// applying the rewrites to text files. Both trees are opened as roots, so the copy stays
// inside them however the project is laid out. With dst equal to src the project is
// rewritten in place, and a file the rewrites leave as it was is not written.
func copyProject(src, dst string, rewrites []rewrite) error {
	inPlace := src == dst
	from, err := os.OpenRoot(src)
	if err != nil {
		return errors.Wrap(err, "os.OpenRoot()")
	}
	defer from.Close()
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return errors.Wrap(err, "os.MkdirAll()")
	}
	to, err := os.OpenRoot(dst)
	if err != nil {
		return errors.Wrap(err, "os.OpenRoot()")
	}
	defer to.Close()

	err = fs.WalkDir(from.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return errors.Wrap(err, "fs.WalkDir()")
		}
		if d.IsDir() {
			if skippedNames[d.Name()] {
				return fs.SkipDir
			}
			if p != "." {
				if err := to.MkdirAll(filepath.FromSlash(p), 0o755); err != nil {
					return errors.Wrap(err, "os.Root.MkdirAll()")
				}
			}

			return nil
		}
		if strings.HasPrefix(d.Name(), "zz_gen_") {
			return nil
		}
		data, err := from.ReadFile(filepath.FromSlash(p))
		if err != nil {
			return errors.Wrap(err, "os.Root.ReadFile()")
		}
		out := data
		if utf8.Valid(data) {
			text := string(data)
			for _, r := range rewrites {
				text = strings.ReplaceAll(text, r.old, r.new)
			}
			out = []byte(text)
		}
		if inPlace && bytes.Equal(out, data) {
			return nil
		}
		// The mode carries over, so a script such as weblib.sh stays executable.
		info, err := d.Info()
		if err != nil {
			return errors.Wrap(err, "fs.DirEntry.Info()")
		}
		if err := to.WriteFile(filepath.FromSlash(p), out, info.Mode().Perm()); err != nil {
			return errors.Wrap(err, "os.Root.WriteFile()")
		}

		return nil
	})
	if err != nil {
		return errors.Wrap(err, "fs.WalkDir()")
	}

	return nil
}

// registerProject adds the outlet's project to angular.json as the skeleton declares its
// browser project (source's entry), serving under the outlet's base path on the next free
// port, after the default outlet's project (after).
func (o Outlet) registerProject(a *app.App, webDir, after string, source *referenceProject, port int, ch *Change) error {
	rel := path.Join(webDir, "angular.json")
	data, mode, err := readFile(a, rel)
	if err != nil {
		return err
	}
	out, err := cloneAngularProject(data, source.entry, source.name, after, o.Name, port)
	if err != nil {
		ch.skipf("%s: the %s project could not be added (%v); add the project by hand, serving under /%s with proxyConfig %s/proxy.conf.js", rel, o.Name, err, o.Name, o.Name)

		return nil
	}
	if err := os.WriteFile(a.Abs(rel), out, mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	ch.didf("%s: added the %s project as the skeleton declares its browser project, serving under /%s on port %d", rel, o.Name, o.Name, port)

	return nil
}

// registerScripts adds a start script for the outlet, the skeleton's for its browser
// project, after the default outlet project's (after) where the file has one, and
// extends the build, lint and test scripts the file has with the outlet's segment, which
// carries the flags of the skeleton's segment for its project.
func (o Outlet) registerScripts(a *app.App, webDir, after string, source *referenceProject, ch *Change) {
	rel := path.Join(webDir, "package.json")
	data, mode, err := readFile(a, rel)
	if err != nil {
		ch.skipf("%s: not read (%v); add start:%s, build, and lint scripts for the %s project", rel, err, o.Name, o.Name)

		return
	}
	doc, err := jsonedit.Parse(data)
	if err != nil {
		ch.skipf("%s: not read (%v); add start:%s, build, and lint scripts for the %s project", rel, err, o.Name, o.Name)

		return
	}
	scripts := doc.At("scripts")
	if scripts == nil || scripts.Kind != jsonedit.Object || len(scripts.Members) == 0 {
		ch.skipf("%s: it holds no scripts; add start:%s, build, and lint scripts for the %s project", rel, o.Name, o.Name)

		return
	}
	anchor := scripts.Member("start:" + after)
	if anchor == nil {
		anchor = &scripts.Members[len(scripts.Members)-1]
	}
	serve := "ng serve " + source.name
	start := "ng serve " + o.Name + strings.TrimPrefix(source.start, serve)
	edits := []jsonedit.Edit{jsonedit.InsertMemberAfter(scripts, anchor, "start:"+o.Name, quoteJSON(start))}
	var extended []string
	for _, script := range workspaceScripts {
		m := scripts.Member(script)
		flags, declared := source.flags[script]
		if m == nil || m.Value.Kind != jsonedit.String || !declared {
			continue
		}
		edits = append(edits, jsonedit.SetString(m.Value, m.Value.Str+" && ng "+script+" "+o.Name+flags))
		extended = append(extended, script)
	}
	text, err := doc.Apply(edits...)
	if err != nil {
		ch.skipf("%s: not written (%v)", rel, err)

		return
	}
	if err := os.WriteFile(a.Abs(rel), text, mode); err != nil {
		ch.skipf("%s: not written (%v)", rel, err)

		return
	}
	if len(extended) == 0 {
		ch.didf("%s: added start:%s for the %s project", rel, o.Name, o.Name)

		return
	}
	ch.didf("%s: added start:%s and extended %s to the %s project", rel, o.Name, joinAnd(extended), o.Name)
}

// workspaceScripts are the package scripts that run once per project and grow a segment
// per outlet: ng build, ng lint, and ng test, each project's segment carrying the flags
// the first project's does (ng test console --watch=false, so bun run test stays the
// single-run form).
var workspaceScripts = []string{"build", "lint", "test"}

// runsProject reports whether a segment of a workspace script (its value split at " && ")
// runs the script for the project: its words begin ng, the script and the project.
func runsProject(segment, script, project string) bool {
	words := strings.Fields(segment)

	return len(words) >= 3 && words[0] == "ng" && words[1] == script && words[2] == project
}

// segmentFlags are the flags a project's segment of a workspace script carries: the rest of
// the segment after its first three words (ng, the script, the project), bare flags
// (--watch=false) and a flag with a quoted value (--define "APP_VERSION='${VERSION:-dev}'")
// as they stand.
func segmentFlags(segment string) string {
	rest := segment
	for range 3 {
		rest = strings.TrimLeft(rest, " \t")
		end := strings.IndexAny(rest, " \t")
		if end < 0 {
			return ""
		}
		rest = rest[end:]
	}

	return rest
}

// joinAnd writes a list the way a sentence does: "build", "build and lint", "build,
// lint, and test".
func joinAnd(words []string) string {
	switch len(words) {
	case 0:
		return ""
	case 1:
		return words[0]
	case 2:
		return words[0] + " and " + words[1]
	default:
		return strings.Join(words[:len(words)-1], ", ") + ", and " + words[len(words)-1]
	}
}

// registerProcess adds a Procfile process for the outlet's dev server, the skeleton's
// process for its browser project running the outlet's start script, after the process
// named for the default outlet's project (after) where the file has one, else at its end.
func (o Outlet) registerProcess(a *app.App, after string, source *referenceProject, ch *Change) {
	data, mode, err := readFile(a, "Procfile")
	if err != nil {
		ch.skipf("Procfile: not read (%v); add a process running the %s dev server", err, o.Name)

		return
	}
	command := commandWithWord(source.process, "start:"+source.name, "start:"+o.Name)
	procfile := lines.ReadProcfile(string(data))
	text := ""
	for _, entry := range procfile.Entries() {
		if entry.Name == after {
			procfile.InsertAfter(entry.Index, o.Name, command)
			text = procfile.String()

			break
		}
	}
	if text == "" {
		text = string(data)
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		text += o.Name + ":" + command + "\n"
	}
	if err := os.WriteFile(a.Abs("Procfile"), []byte(text), mode); err != nil {
		ch.skipf("Procfile: not written (%v)", err)

		return
	}
	ch.didf("Procfile: added the %s process, running start:%s as the skeleton's browser process does", o.Name, o.Name)
}

// commandWithWord is a process's command with each of its words that is word written as
// replacement, where it stands, and every other byte kept. The words are split where
// lines.CommandWords splits them.
func commandWithWord(command, word, replacement string) string {
	var b strings.Builder
	for i := 0; i < len(command); {
		if commandSeparator(command[i]) {
			b.WriteByte(command[i])
			i++

			continue
		}
		end := i
		for end < len(command) && !commandSeparator(command[end]) {
			end++
		}
		if command[i:end] == word {
			b.WriteString(replacement)
		} else {
			b.WriteString(command[i:end])
		}
		i = end
	}

	return b.String()
}

// commandSeparator reports whether the byte ends a word of a process's command: a blank, a
// quote, ";", "&", "|", "(" or ")", as lines.CommandWords reads them.
func commandSeparator(c byte) bool {
	switch c {
	case ' ', '\t', '\'', '"', ';', '&', '|', '(', ')':
		return true
	}

	return false
}

// consoleName is the name the default outlet's browser application takes when no
// workspace project names it: the skeletons' project.
const consoleName = "console"

// apiSegment is the last segment of a browser outlet's API prefix in the one shape every
// browser outlet takes: its API under its application's mount path, <mount>/api.
const apiSegment = "api"

// consoleMount is the mount path of the default outlet's browser application: its WebApp,
// or the root under a hand-written router, which declares none.
func consoleMount(site *app.Site) string {
	if site.Default.WebApp == "" {
		return "/"
	}

	return site.Default.WebApp
}

// moveConsole takes the default outlet's browser application off the root when this
// outlet brings a second one: the generated router refuses an application at / beside
// another, since an installed application's scope is every URL under its start, so one
// at / would own the origin and the other would never get its own install prompt. The
// application moves to /<project>, named after its Angular project (console in the
// skeletons), and its API prefix to <project>/api: in the generator program
// (GenerateRoutes and its WebApp), the workspace (the project's baseHref and servePath),
// and the project's files (the proxy, the environments, the base element). The
// regenerated router then answers the root alone with a redirect to the application. The
// application's own sources follow: the App's served browser app, the login pages the
// console's auth is told, and the old prefix where hand-written Go and the prose name it
// as a path are rewritten, and what still names the old place after that is listed for
// the agent, each by file and line. Those lines are returned, not reported: the command
// has edits to make after the move, and reports each line where it leaves it.
func (o Outlet) moveConsole(a *app.App, site *app.Site, ch *Change) (*consoleLines, error) {
	if !site.GeneratedRouter || site.Default.WebApp != "/" {
		return nil, nil
	}
	g := site.Generator
	oldPrefix := site.Default.Prefix
	project, w, found, err := consoleProject(a, g)
	if err != nil {
		return nil, err
	}
	name := consoleName
	if found {
		name = project.Name
	}
	mount, prefix := "/"+name, name+"/"+apiSegment

	src, mode, err := readFile(a, g.File)
	if err != nil {
		return nil, err
	}
	edited, err := app.MoveDefaultOutlet(g.File, src, prefix, mount)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(a.Abs(g.File), edited, mode); err != nil {
		return nil, errors.Wrap(err, "os.WriteFile()")
	}
	ch.didf("%s: with two browser applications none is mounted at /, so the default outlet's application moves to %s and its API to /%s: GenerateRoutes(%q, %q, ..., WebApp(%q)) in place of %q and WebApp(\"/\"); the regenerated router answers the root alone with a redirect to %s/", g.File, mount, prefix, g.RoutesDir(), prefix, mount, oldPrefix, mount)

	if !found {
		ch.skipf("no browser project holds the default outlet's client, so nothing on the browser side moved; serve the application under %s/ with its API at /%s", mount, prefix)
	} else if err := o.mountProject(a, w.Dir, &project, oldPrefix, prefix, mount, ch); err != nil {
		return nil, err
	}

	console := &consoleLines{did: len(ch.Did), skipped: len(ch.Skipped)}
	if console.rewrite, err = followConsole(a, site, oldPrefix, prefix, mount, o.Fresh, ch); err != nil {
		return nil, err
	}
	if console.scan, err = listOldPrefix(a, oldPrefix, prefix, mount, !o.Fresh); err != nil {
		return nil, err
	}

	return console, nil
}

// consoleLines is what the console's move noted of the application's own sources by line:
// what it rewrote, and what still names the old place for the agent. The command reports
// them after its last edit, since the steps after the move add lines above some of them,
// and at the move's place in the change's lists, which keep the order of the command's
// steps.
type consoleLines struct {
	rewrite *consoleMove
	scan    *oldPrefixScan
	// did and skipped are where the lines go in the change's lists.
	did, skipped int
}

// report writes the lines into the change, each named where it is in the application
// now. A command whose console did not move noted none.
func (l *consoleLines) report(a *app.App, ch *Change) error {
	if l == nil {
		return nil
	}
	var noted Change
	if err := l.rewrite.report(a, &noted); err != nil {
		return err
	}
	if err := l.scan.report(a, &noted, l.rewrite.named); err != nil {
		return err
	}
	ch.Did = slices.Insert(ch.Did, l.did, noted.Did...)
	ch.Skipped = slices.Insert(ch.Skipped, l.skipped, noted.Skipped...)
	ch.ToRead = append(ch.ToRead, noted.ToRead...)
	ch.Handed = append(ch.Handed, noted.Handed...)

	return nil
}

// consoleProject finds the browser project holding the default outlet's generated client:
// the project of the workspace whose directory contains the default GenerateTypescript
// target's. It reports false when no target, workspace, or project does.
func consoleProject(a *app.App, g *app.Generator) (project app.AngularProject, w app.WebApp, found bool, err error) {
	target := defaultTarget(g)
	if target == nil {
		return app.AngularProject{}, app.WebApp{}, false, nil
	}
	w, ok := a.WebAppFor(target.Dir)
	if !ok {
		return app.AngularProject{}, app.WebApp{}, false, nil
	}
	projects, err := a.ReadAngular(w.Dir)
	if err != nil {
		return app.AngularProject{}, app.WebApp{}, false, err
	}
	rel := strings.TrimPrefix(strings.TrimPrefix(target.Dir, w.Dir), "/")
	project, ok = app.ProjectFor(projects, rel)
	if !ok || project.Root == "" {
		return app.AngularProject{}, app.WebApp{}, false, nil
	}

	return project, w, true, nil
}

// mountProject moves the default outlet's browser project from the root under the mount
// path: its angular.json entry (baseHref and servePath), the manifest's id and the base
// element. Inside impulse new (Fresh) the project's other files (the proxy, the
// environments) are rewritten in place too; impulse add outlet hands their rename to the
// agent.
func (o Outlet) mountProject(a *app.App, webDir string, project *app.AngularProject, oldPrefix, prefix, mount string, ch *Change) error {
	rel := path.Join(webDir, "angular.json")
	data, mode, err := readFile(a, rel)
	if err != nil {
		return err
	}
	out, err := mountAngularProject(data, project.Name, mount)
	if err != nil {
		ch.skipf("%s: the %s project could not be moved under %s (%v); set its baseHref to %s/ and its servePath to %s by hand", rel, project.Name, mount, err, mount, mount)
	} else if err := os.WriteFile(a.Abs(rel), out, mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	if o.Fresh {
		dir := a.Abs(path.Join(webDir, project.Root))
		manifest, base := manifestIDRewrite("/", mount), baseElementRewrite("/", mount)
		inPlace := slices.DeleteFunc(moveRewrites(oldPrefix, "/", prefix, mount), func(r rewrite) bool { return r == manifest || r == base })
		if err := copyProject(dir, dir, inPlace); err != nil {
			return err
		}
	}
	movedID, err := moveManifest(a, path.Join(webDir, project.Root, manifestFile), "/", mount)
	if err != nil {
		return err
	}
	moved, err := moveBaseElement(a, path.Join(webDir, project.Root, indexFile), "/", mount)
	if err != nil {
		return err
	}
	projectDir := path.Join(webDir, project.Root)
	if o.Fresh {
		places := "angular.json baseHref and servePath, the proxy, the environments"
		if moved {
			places += ", the base element"
		}
		ch.didf("%s: the %s project serves under %s/ with its API at /%s (%s)", projectDir, project.Name, mount, prefix, places)

		return nil
	}
	places := "angular.json baseHref and servePath"
	if movedID {
		places += ", the manifest's id"
	}
	if moved {
		places += ", the base element"
	}
	ch.didf("%s: the %s project serves under %s/ with its API at /%s (%s)", projectDir, project.Name, mount, prefix, places)
	ch.handf(projectDir, "", "the %[1]s project serves under `%[2]s/` now, with its API at `/%[3]s`. In `proxy.conf.js` the proxied prefix `'/%[4]s'` (and `'/%[4]s/'`) becomes `'/%[3]s'`; in `src/environments/environment.ts` and `environment.prod.ts`, `apiUrl: '/%[4]s'` becomes `apiUrl: '/%[3]s'` and `baseUrl: '/'` (or `''`) becomes `baseUrl: '%[2]s/'`. Any other file of the project that spells the old API prefix or the root base path as the console's own takes the new one.", project.Name, mount, prefix, oldPrefix)

	return nil
}

// mention is one file's lines that name something the move left for the agent.
type mention struct {
	file  string
	lines []int
}

// mentions collects line numbers per file and renders them sorted by file, one line each.
type mentions map[string][]int

func (m mentions) add(file string, line int) {
	m[file] = append(m[file], line)
}

func (m mentions) sorted() []mention {
	files := make([]string, 0, len(m))
	for f := range m {
		files = append(files, f)
	}
	sort.Strings(files)
	out := make([]mention, 0, len(files))
	for _, f := range files {
		out = append(out, mention{file: f, lines: m[f]})
	}

	return out
}

// lineList renders line numbers as "12" or "12, 40".
func lineList(numbers []int) string {
	parts := make([]string, 0, len(numbers))
	for _, l := range numbers {
		parts = append(parts, strconv.Itoa(l))
	}

	return strings.Join(parts, ", ")
}

// rootMountRE matches the App serving the console's bundle at the root: the resource
// package's served browser app built with "/" as its mount path
// (resource.NewBrowserApp(dir, "/")), or the older spaassets.DeepLink call rewriting to
// "/"; loginURLRE captures the login page a data level's construction names.
var (
	rootMountRE = regexp.MustCompile(`(?:DeepLink|NewBrowserApp)\(.*"/"\)`)
	loginURLRE  = regexp.MustCompile(`LoginURL:\s*"(/[^"]*)"`)
)

// oldPrefixScan collects what still names the console's old API prefix or its old place
// after the move and its rewrites, for the brief: the App serving the console's bundle at
// the root (the served browser app's mount path, which its DeepLink and Assets pair
// delegate to), a LoginURL naming a page outside the mount path, the hand-written Go
// naming the old prefix as a string literal (routes, hooks, tests), and the README,
// process files, and environment template naming it.
type oldPrefixScan struct {
	oldPrefix, prefix string
	// literal is the old prefix as a Go string literal opens it.
	literal string
	// proseRE matches the old prefix as a path in prose, not inside a longer path.
	proseRE *regexp.Regexp
	mount   string

	// hand says the command renamed no path, so the lines that name the old prefix are
	// handed to the agent in one edit, not listed each as a skipped line.
	hand bool

	literals, deepLinks, prose, loginURLs mentions
	// loginPages are the login pages a file's loginURLs lines name, in the lines' order.
	loginPages map[string][]string
	// read is each file the scan noted a line of, as it read it: the text the lines'
	// numbers are of, which the report places them from.
	read map[string][]byte
}

func newOldPrefixScan(oldPrefix, prefix, mount string, hand bool) *oldPrefixScan {
	return &oldPrefixScan{
		hand:       hand,
		oldPrefix:  oldPrefix,
		prefix:     prefix,
		literal:    `"/` + oldPrefix,
		proseRE:    regexp.MustCompile(`(^|[^A-Za-z0-9./_-])/` + regexp.QuoteMeta(oldPrefix) + `([^A-Za-z0-9_-]|$)`),
		mount:      mount,
		literals:   mentions{},
		deepLinks:  mentions{},
		prose:      mentions{},
		loginURLs:  mentions{},
		loginPages: map[string][]string{},
		read:       map[string][]byte{},
	}
}

// file reads one file's lines: hand-written Go for the deep link, the login page, and the
// literal; prose for the prefix as a path.
func (sc *oldPrefixScan) file(rel string, data []byte, isGo, isProse bool) {
	n := 0
	for line := range strings.Lines(string(data)) {
		n++
		switch {
		case isGo && rootMountRE.MatchString(line):
			sc.deepLinks.add(rel, n)
		case isGo && strings.Contains(line, sc.literal):
			sc.literals.add(rel, n)
		case isProse && sc.proseRE.MatchString(line):
			sc.prose.add(rel, n)
		}
		if m := loginURLRE.FindStringSubmatch(line); isGo && m != nil && !strings.HasPrefix(m[1], sc.mount+"/") {
			sc.loginURLs.add(rel, n)
			sc.loginPages[rel] = append(sc.loginPages[rel], m[1])
		}
	}
	if len(sc.deepLinks[rel])+len(sc.literals[rel])+len(sc.prose[rel])+len(sc.loginURLs[rel]) > 0 {
		sc.read[rel] = data
	}
}

// report records every mention as the agent's, deep links first, then login pages, Go
// literals, and prose, each file on one line. Each line is named where it is in the
// application now. Where the command renamed no path, the literals and the prose go into
// one handed edit with the lines the rename would have changed (named, placed already).
func (sc *oldPrefixScan) report(a *app.App, ch *Change, named mentions) error {
	if err := placeLines(a, sc.read, sc.deepLinks, sc.loginURLs, sc.literals, sc.prose); err != nil {
		return err
	}
	for _, m := range sc.deepLinks.sorted() {
		ch.skipf("%s:%s: serves the console's bundle at \"/\"; it moves to %q: resource.NewBrowserApp(cfg.ConsoleDist(), %q) serves it under the mount path, as a second browser application's does (a spaassets.DeepLink and Assets pair becomes that one type)", m.file, lineList(m.lines), sc.mount+"/", sc.mount)
	}
	for _, m := range sc.loginURLs.sorted() {
		for i, line := range m.lines {
			page := sc.loginPages[m.file][i]
			ch.skipf("%s:%d: LoginURL %q is the console's login page, which is now under %s/: %q", m.file, line, page, sc.mount, sc.mount+page)
		}
	}
	if sc.hand {
		sc.handRename(ch, named)

		return nil
	}
	for _, m := range sc.literals.sorted() {
		ch.skipf("%s:%s: names %q, the console's old prefix, in a string literal; the console's API is now /%s", m.file, lineList(m.lines), "/"+sc.oldPrefix, sc.prefix)
	}
	for _, m := range sc.prose.sorted() {
		ch.skipf("%s:%s: names /%s, the console's old prefix; the console's API is now /%s and its pages are under %s/", m.file, lineList(m.lines), sc.oldPrefix, sc.prefix, sc.mount)
	}

	return nil
}

// handRename hands the rename of the console's old prefix to the agent in one edit of the
// application: the lines the rename would have changed, and the Go literals and the prose
// lines the scan reads naming it, one line a file.
func (sc *oldPrefixScan) handRename(ch *Change, named mentions) {
	all := mentions{}
	for _, list := range []mentions{named, sc.literals, sc.prose} {
		for file, lines := range list {
			for _, line := range lines {
				all.add(file, line)
			}
		}
	}
	listed := make([]string, 0, len(all))
	for _, m := range all.sorted() {
		slices.Sort(m.lines)
		listed = append(listed, fmt.Sprintf("%s: lines %s", m.file, lineList(slices.Compact(m.lines))))
	}
	what := fmt.Sprintf("the console's API moved from `/%[1]s` to `/%[2]s`. Every place that names the old path as the console's API names the new one: a Go string or comment, a README, a process file, the environment template. These lines name it; change each that means the console's API and leave one that means another service's. A path written after a host or a format verb (`localhost:8080/%[1]s/...`, `\"%%s/%[1]s/...\"`), a callback through the dev proxy among them, is not in the list: search for `/%[1]s` as well.", sc.oldPrefix, sc.prefix)
	ch.handf(".", strings.Join(listed, "\n"), "%s", what)
}

// listOldPrefix walks the application for what still names the console's old prefix or
// its old place after the move and its rewrites, and returns each for the command to
// record as the agent's.
func listOldPrefix(a *app.App, oldPrefix, prefix, mount string, hand bool) (*oldPrefixScan, error) {
	scan := newOldPrefixScan(oldPrefix, prefix, mount, hand)
	err := walkOwnSources(a, func(root *os.Root, rel string, _ fs.FileMode, isGo, isProse bool) error {
		data, err := root.ReadFile(filepath.FromSlash(rel))
		if err != nil {
			return errors.Wrap(err, "os.Root.ReadFile()")
		}
		scan.file(rel, data, isGo, isProse)

		return nil
	})
	if err != nil {
		return nil, err
	}

	return scan, nil
}

// processFileRE matches the development process files, whose comments name the proxied
// prefix.
var processFileRE = regexp.MustCompile(`^(Procfile.*|process-compose.*\.ya?ml)$`)

// Meaning explains the outlet in this framework: what the command wired, and what is left
// to the author.
func (o Outlet) Meaning() string {
	pascal := strings.ToUpper(o.Name[:1]) + o.Name[1:]
	upper := strings.ToUpper(o.Name)
	var b strings.Builder
	fmt.Fprintf(&b, "A router outlet is a second URL space on the same host. Structs annotated `@outlet(%s)` are served under `/%s` by the generated `generated%sRoutes`; naming only the new outlet takes a struct off the default outlet, and `@outlet(default, %s)` keeps it on both. The generated router (`GenerateRouter`) mounts the outlet from its declaration: its group, its not-found handler, and, for a session outlet, its login routes and its browser application, with the chain documented at the top of `zz_gen_router.go` and proven by `zz_gen_router_test.go`; an application that kept a hand-written router composes the group there instead. The generated tests prove the outlets' URL spaces are disjoint.\n\n", o.Name, o.Prefix, pascal, o.Name)
	if o.Sessions {
		auth := "the auth the console uses"
		if o.Auth != "" {
			auth = "the " + o.Auth + " auth"
		}
		fmt.Fprintf(&b, "This is a session outlet: a browser surface bound to %s (the program declares it with that auth's `Auth` and `WebApp(\"/%s\")`), so its people sign in under `/%s/user/login` and the generated router serves its browser application from `/%s/`. Under the generated router the command gives the App what the generated `Handlers` now requires, in a new file of the App's package (`%s_outlet.go`): `%s()` returning the auth's session handlers (an auth's embedded session manager satisfies its handler interface, so the method returns it), and the `%sDeepLink` and `%sAssets` pair serving the outlet's built bundle through the resource package's served browser app, like the console's. The bundle's directory comes from configuration: the `Configurer` gains `%sDist()`, the site configuration reads it from `APP_%s_DIST` with the outlet's directory under the web workspace's `dist` as the default (`web/dist/%s`), the environment template names the variable, and the test configurers answer it with no directory, as they answer the console's. Where the application's own files do not read as the skeletons write them (no `Configurer` interface, an App that holds no handlers of the auth), the command writes nothing there, and the changes list what is missing under what it could not make; the compiler holds the App to it. A route of the outlet's own goes in the `%s` field of the application's `Hooks`, inside the outlet's guards. Decide which resources the %s outlet serves and annotate them; then run `go generate ./...`. Extend the integration tests: sign in under `/%s/user/login` and read `user-domains` and the permission digest there, and show a resource that is not a member answers not found under the prefix. If the outlet's audience is another population, add an auth for it (`impulse add auth`), point the outlet's `Auth` at it, and add its development login to the bootstrap identities. The new browser application is named for the application and the outlet (the application's name, then %s), in its titles and in the skeleton's brand declaration it carries (`brand.json` in its directory); under the generated router the command writes that brand into `pkg/brand` and hands it to the maintenance page in the main (`maintenance.Brands`, under `/%s`), and the lines above say what it wrote and handed. Give it its own logo and colors, and another name where it should have one, and run `impulse brand`, which writes them into the browser application and `pkg/brand` again.\n\n", auth, o.Name, o.Prefix, o.Name, o.Name, pascal, pascal, pascal, pascal, upper, o.Name, pascal, o.Name, o.Prefix, titleWords(o.Name), o.Name)
		fmt.Fprintf(&b, "The outlet serves the live routes (`/%s/live/renew`, `/%s/live/unsubscribe`, `/%s/live/token`) through the App's one `LiveService`, the live service the data level opens over the application's Firestore database, so it needs no live wiring of its own; its browser application's list and record pages opt in through the client packages' live option as the console's do.\n\n", o.Prefix, o.Prefix, o.Prefix)
		moved, renamed := "(the generator program, the project's `baseHref` and `servePath`, its proxy, environments, and base element)", "The hand-written Go (tests included), the README, the process files and the environment template that named `/api` name `/console/api`; that rewrite is of text, so read each line the changes list. "
		if !o.Fresh {
			// impulse add outlet renames the console's old API path nowhere: it hands the rename.
			moved = "(the generator program, the project's `baseHref` and `servePath`, its manifest's id and base element)"
			renamed = "The command renames the console's old API path in no other file, since nothing in the text tells the console's `/api` from another service's: the changes hand the rename to you in two edits, the project's proxy and environments, and every line of the hand-written Go (tests included), the README, the process files and the environment template that names `/api`. "
		}
		b.WriteString("Every browser outlet takes one shape: its API under its application's mount path (`/" + o.Name + "/api` under `/" + o.Name + "`), so the application's scope covers its own API, login, and callback routes; `impulse check` warns where an outlet's API sits elsewhere. With two browser applications none is mounted at `/`: an installed application's scope is every URL under its start, so one at `/` would own the origin and the other would never get its own install prompt, and the generator refuses the shape. A console that was alone at `/` therefore moved to `/console` with its API at `/console/api` " + moved + ", and the regenerated router answers the root alone with a redirect to `/console/`. The command follows the move through the application's own files and reports each by file and line. The App's `DeepLink` and `Assets` pair follows: the resource package's served browser app is built with the mount path (`resource.NewBrowserApp(cfg.ConsoleDist(), \"/console\")`, which strips the mount prefix and rewrites the application's routes to its entry document, as the portal's reads in the reference). The console's auth is told its pages where they are now: `LoginURL`, `MailLoginURL` and `DevicePage` of the auth's `Settings`, where the application builds them outside its tests, name the page under `/console`, and in the tests' constructions of the auth's `Settings` the page a mailed link opens, `MailLoginURL`, moves under `/console` too, the test's own scheme and host kept (`http://solo.test/login` becomes `http://solo.test/console/login`), and so does a device page a machine outlet named, `DevicePage`, while the tests' `LoginURL` stays where the suites expect a refused sign-in to return. " + renamed + "What the command leaves is yours, and `login-pages`, `installable` and the application's own tests hold it: a path after a host's port (`http://127.0.0.1:8090/api`), a login page named outside the auth's settings, or as a whole address outside the tests, a `LoginURL` a test's settings name, a deep link composed by hand (`spaassets.DeepLink(next, \"/\")`), and a test that asks for a page at the root.\n")

		return b.String()
	}
	auth := "the auth the console uses"
	if o.Auth != "" {
		auth = "the " + o.Auth + " auth"
	}
	fmt.Fprintf(&b, "This is a machine outlet: a surface with no browser, declared with `Tokens` naming %s, whose Auth issues the tokens its requests carry, so the generated router composes its group with no session handling and no XSRF guard: `NoCaching`, `CompressionMiddleware`, `ReleaseHeader`, the device flow's two endpoints (`POST /%s/oauth/device/authorize` and `POST /%s/oauth/token`, which a command-line client reaches before it holds a token), then the token check, `%s().ValidateToken`, in front of the outlet's routes. The auth's session outlet gains the token routes under its own prefix (`.../user/tokens`, `.../user/tokens/revoke`, `.../user/device`, `.../user/device/approve`, `.../user/device/deny`), where a signed-in person issues, lists and revokes their own application tokens and approves or denies a command-line client's device authorization; the auth package's handlers already carry them, and the outlet's generated client descriptor gains a `tokens` block naming those routes and the machine outlets the auth issues for. The console shows the two pages over that block: the person's own tokens through the library's frame, where Your API keys in the person's menu opens the frame's API keys page (`frameRoutes()`, at `<mount>/api-keys` in every place) composing `<impulse-tokens />` for every signed-in person, since each has tokens of their own; and a device page the console mounts at `<mount>/device` composing `<impulse-device-approval />` (`DeviceApprovalComponent` of `@impulseframework/resource-angular/tokens`), in no menu and outside every place, where the link a program prints (`<mount>/device?userCode=XXXX-XXXX`) lands behind the sign-in guard; the `outlets` skeleton's console shows both pages. The auth's settings name the device page: `DevicePage: \"<mount>/device\"`, which `New` passes as the device verification path (`session.WithDeviceVerificationURL`), so a device authorization sends the client's person there, and the `login-pages` check holds the page to the mount path. Under the generated router the command wires all of it and says so among the changes. The auth's file gains the outlet's name (`%sOutlet`, %q), the `DevicePage` setting passed to the Auth's construction, and the registration in `New`, once and before the first request, after the sign-in methods' (`session.RegisterMachineOutlet` over the Auth), with `%sTokens()` on its `Handlers` returning the registered outlet. Every construction of the auth's `Settings` names the device page, a test harness's too, since `New` refuses an empty one. The console gains the page (`app/components/ui/device/`, from the reference) and its route among the signed-in pages of its routes. A new file of the App's package (`%s_outlet.go`) declares what the generated `Handlers` now requires, `%s() router.%sTokens`, returning the auth's. Where a file does not read as the tool writes it (an auth file whose `New` is laid out otherwise, routes that do not open the frame's children as the skeletons do, an App that holds no handlers of the auth), the command writes nothing there, and the changes list what is missing under what it could not make. The token check requires `Authorization: Bearer <token>`, answers unauthorized with `WWW-Authenticate: Bearer realm=%q` without one, and binds the request to the person the token acts for, the way the session middleware binds a browser to its user, so the handlers behind it run the same fail-closed permission checks: a program holds a token its person issued, and holds that person's roles. There is no configured key; the application issues every token. A program the release ships to machines, a daemon or a command-line tool that runs where no Go toolchain is, is declared on this outlet with `ShipsProgram` naming its main package and the platforms it is compiled for (`generation.ShipsProgram(\"cmd/corral\", generation.Platforms(\"linux/amd64\"))`): the image build compiles it for each platform into the image, and the outlet serves the file with its checksum at `GET /%s/programs/<name>/<release>/<os>/<arch>`, behind the token check. A person installs the first copy on a machine from the release's assets or with `go install`; from then on the copy keeps itself at the outlet's release through `resource/shipped`: its `Follower` reads the server's release from every answer, fetches the new file with the token the copy already carries, verifies the checksum, swaps the file beside the running copy and leaves the program to exit for its service manager to start the new release. The `shipped-programs` check builds each declared program for each of its platforms. Decide which resources the %s outlet serves and annotate them; then run `go generate ./...`. Extend the integration tests: a signed-in person issues a token for the outlet on the auth's session outlet (`POST .../user/tokens` with `{\"name\", \"outlet\": %q}`) and it answers under the prefix, no token and a token the auth never issued answer unauthorized, and a resource that is not a member answers not found under the prefix.\n", auth, o.Prefix, o.Prefix, pascal, pascal, o.Name, pascal, o.Name, pascal, pascal, o.Name, o.Prefix, o.Name, o.Name)

	return b.String()
}

// readFile reads a root-relative file with its mode, so an edit keeps it.
func readFile(a *app.App, rel string) (data []byte, mode os.FileMode, err error) {
	abs := a.Abs(rel)
	info, err := os.Stat(abs)
	if err != nil {
		return nil, 0, errors.Wrap(err, "os.Stat()")
	}
	data, err = os.ReadFile(abs)
	if err != nil {
		return nil, 0, errors.Wrap(err, "os.ReadFile()")
	}

	return data, info.Mode().Perm(), nil
}

// authDeclaration writes an outlet's Auth option as a generator program carries it: the
// auth's import path and one declaration per method.
func authDeclaration(auth *app.OutletAuth) string {
	parts := make([]string, 0, 1+len(auth.Methods))
	parts = append(parts, fmt.Sprintf("%q", auth.ImportPath))
	for i := range auth.Methods {
		parts = append(parts, auth.Methods[i].Declaration())
	}

	return "generation.Auth(" + strings.Join(parts, ", ") + ")"
}
