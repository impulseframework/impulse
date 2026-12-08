package transition

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/go-playground/errors/v5"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/authpkg"
	"github.com/impulseframework/impulse/cmd/impulse/internal/names"
)

// authWiring is the Go side of an application that an added auth is wired into: what the
// regenerated router and the generated contract ask of the App once an outlet names the
// auth, written where the application is the base's still.
type authWiring struct {
	au     Auth
	src    *authSource
	outlet *app.Outlet
	// others are the sites the outlet does not belong to, whose handlers and test
	// configurers are not the added auth's to wire.
	others []app.Site
	// sole reports an App pointed at the added auth alone (repoint): it answers every
	// request from its one engine, the auth's, so it chooses no engine by request.
	sole bool
	// authPath is the import path of the auth's package.
	authPath string
	// identityDir is the tree the program generates the auth's management into, and
	// identityPath the import path of the auth's package in it; both are empty where the
	// program generates none.
	identityDir, identityPath string
	// srcPath is the import path of the first auth's package, and appPath of the package
	// that declares the Configurer: a harness that opens the first auth and builds the App
	// over it imports both.
	srcPath, appPath string
	// page is the login page of the browser application the auth's outlet serves, empty
	// where it serves none, and tenantSettings are the settings of the application's
	// tenant record that the auth's New refuses nil.
	page           string
	tenantSettings []string
}

// tenantSettingsOf names the settings an auth's Settings carry over the application's
// tenant record, each of which its New refuses nil: the reader of what a tenant
// declares, the reader of the tenants' directories and what makes a tenant.
func tenantSettingsOf(spec *authpkg.Spec) []string {
	var settings []string
	if spec.TenantPolicy != nil {
		settings = append(settings, "TenantDeclarations")
	}
	if spec.DirectoryAdmission() {
		settings = append(settings, "TenantDirectories")
	}
	if spec.MakesTenants() {
		settings = append(settings, "TenantMaker")
	}

	return settings
}

// wire gives the application's Go side what the regeneration asks of it for the added
// auth, so the application the command leaves builds and serves the auth at its outlet.
// The Configurer hands the App the auth and its identity client, the App holds the
// auth's session handlers, its identity client and its permission engine and answers a
// session's permissions from the engine of the auth the request came through, which the
// regenerated router binds each outlet's requests to (resource.BoundAuth), the outlet's
// accessor returns the added auth's handlers in place of the auth the outlet served
// before, the data level answers the identity client, and every test configurer answers
// both, from the added auth where the harness opens the first auth and serves the
// application (openInHarness). An application whose App is not the base's keeps what it
// has, and the change lists what is left to its author.
func (au Auth) wire(a *app.App, choice *OutletChoice, src *authSource, spec *authpkg.Spec, ch *Change) error {
	if !choice.Site.GeneratedRouter {
		return nil
	}
	module := modulePath(a)
	w := &authWiring{
		au: au, src: src, outlet: &choice.Outlet, others: otherSites(a, &choice.Site),
		authPath: path.Join(module, src.AuthDir, au.Name),
		srcPath:  path.Join(module, src.Dir), page: outletLoginPage(&choice.Outlet), tenantSettings: tenantSettingsOf(spec),
	}
	if spec.IdentityDir != "" {
		w.identityDir, w.identityPath = spec.IdentityDir, path.Join(module, spec.IdentityDir, au.Name+"identity")
	}
	rel, data, mode, err := siteDeclaringFile(a, &choice.Site, configurerType)
	if err != nil {
		return err
	}
	if rel == "" {
		ch.skipf("no file declares a %[1]s interface, so the App is not given the %[2]s auth: the generated router's Handlers requires the %[3]s outlet's session handlers from the %[2]s auth (%[2]s.Auth.Handlers())%[4]s, and the library answers a request the router binds to the %[2]s auth only from that auth's permission engine; the application does not compile until the App holds them", configurerType, au.Name, au.Outlet, w.identityLeft())

		return nil
	}
	previous := ""
	if choice.Outlet.Auth != nil {
		if previous, _, err = handlersField(rel, data, choice.Outlet.Auth.ImportPath); err != nil {
			return err
		}
	}
	w.appPath = path.Join(module, path.Dir(rel))
	e := &sourceEdit{rel: rel, src: data}
	methods, err := methodsOfType(a, path.Dir(rel), appType)
	if err != nil {
		return err
	}
	if soleAuth(choice) && choice.Site.Generator != nil && choice.Site.Generator.IdentityDir() == "" {
		if err := w.repoint(a, choice, e, mode, methods, ch); err != nil {
			return err
		}
		if err := w.answerOnData(a, ch); err != nil {
			return err
		}

		return w.answerInHarnesses(a, ch)
	}
	if err := w.ask(e); err != nil {
		return err
	}
	engine, err := w.hold(e, methods)
	if err != nil {
		return err
	}
	if len(e.gained) > 0 {
		if err := os.WriteFile(a.Abs(rel), e.src, mode); err != nil {
			return errors.Wrap(err, "os.WriteFile()")
		}
		ch.didf("%s: %s, so the App serves the %s auth and answers its sessions from its own store", rel, joinAnd(e.gained), au.Name)
	}
	e.report(ch)
	if err := w.declare(a, e, methods, engine, ch); err != nil {
		return err
	}
	if err := w.serveOutlet(a, choice, path.Dir(rel), previous, ch); err != nil {
		return err
	}
	if err := w.answerOnData(a, ch); err != nil {
		return err
	}

	return w.answerInHarnesses(a, ch)
}

// identityLeft is the words a skipped line says the identity client's accessor in, or
// nothing where the program generates no management of the auth.
func (w *authWiring) identityLeft() string {
	if w.identityPath == "" {
		return ""
	}

	return fmt.Sprintf(", and the generated contract asks the handlers for %sIdentity() *%sidentity.Client (%s.Auth.Identity())", w.au.Pascal(), w.au.Name, w.au.Name)
}

// ask gives the Configurer the two accessors the App is built from: the auth, and its
// identity client where the program generates the auth's management.
func (w *authWiring) ask(e *sourceEdit) error {
	name, pascal := w.au.Name, w.au.Pascal()
	if err := e.apply(app.AddImport(e.rel, e.src, w.authPath)); err != nil {
		return err
	}
	out, err := app.AddInterfaceLine(e.rel, e.src, configurerType, fmt.Sprintf("// %[1]s returns the %[2]s auth, whose session handlers the App serves the %[3]s outlet's\n// session group from and whose permission engine answers for the group's requests.\n%[1]s() *%[2]s.Auth", pascal, name, w.au.Outlet))
	if err := e.gain(out, err, configurerType+" asks for "+pascal+"()", fmt.Sprintf("no %s interface to ask for %s() *%s.Auth on", configurerType, pascal, name)); err != nil {
		return err
	}
	if w.identityPath == "" {
		return nil
	}
	if err := e.apply(app.AddImport(e.rel, e.src, w.identityPath)); err != nil {
		return err
	}
	out, err = app.AddInterfaceLine(e.rel, e.src, configurerType, fmt.Sprintf("// %[1]sIdentity is the %[2]s auth's identity client (%[3]s/%[2]sidentity, generated): what\n// the generated methods that manage the auth's people run over. The data level builds\n// it over the auth's permission engine and its session manager.\n%[1]sIdentity() *%[2]sidentity.Client", pascal, name, w.identityDir))

	return e.gain(out, err, configurerType+" asks for "+pascal+"Identity()", fmt.Sprintf("no %s interface to ask for %sIdentity() *%sidentity.Client on", configurerType, pascal, name))
}

// hold gives the App the auth's session handlers, its identity client and its permission
// engine, set where the App is built, and answers a session's permissions from the
// engine of the auth the request came through. It returns the App's field for the
// default auth's engine, empty where the App holds none the command can read.
func (w *authWiring) hold(e *sourceEdit, methods []string) (engine string, err error) {
	name, pascal := w.au.Name, w.au.Pascal()
	if err := e.apply(app.AddImport(e.rel, e.src, accessImport)); err != nil {
		return "", err
	}
	access, err := app.ImportName(e.rel, e.src, accessImport)
	if err != nil {
		return "", err
	}
	engine, err = app.StructFieldOfValueType(e.rel, e.src, appType, accessImport, "Controller")
	if err != nil {
		return "", err
	}
	out, err := app.AddStructField(e.rel, e.src, appType, fmt.Sprintf("// %[1]sHandlers is the %[1]s auth's session handlers, which the %[2]s outlet's session\n// group is served from.\n%[1]sHandlers *%[1]s.Handlers", name, w.au.Outlet))
	if err := e.gain(out, err, appType+" holds "+name+"Handlers", fmt.Sprintf("no %s struct to hold the %s auth's session handlers in (*%s.Handlers)", appType, name, name)); err != nil {
		return "", err
	}
	out, err = app.AddStructField(e.rel, e.src, appType, fmt.Sprintf("// engines holds the permission engine of every auth beside the default one, by the\n// auth's name, for the requests of a session group bound to that auth.\nengines map[string]%s.Controller", access))
	if err := e.gain(out, err, appType+" holds engines", fmt.Sprintf("no %s struct to hold the %s auth's permission engine in", appType, name)); err != nil {
		return "", err
	}
	if w.identityPath != "" {
		out, err = app.AddStructField(e.rel, e.src, appType, w.identityField())
		if err := e.gain(out, err, appType+" holds "+name+"Identity", fmt.Sprintf("no %s struct to hold the %s auth's identity client in (*%sidentity.Client)", appType, name, name)); err != nil {
			return "", err
		}
	}
	cfg, err := parameterOfType(e.rel, e.src, appConstructor, configurerType)
	if err != nil {
		return "", err
	}
	variable, err := app.ConstructionVariable(e.rel, e.src, appConstructor, appType)
	if err != nil {
		return "", err
	}
	left := fmt.Sprintf("%[1]s builds no %[2]s literal from a %[3]s, so the App is not given the %[4]s auth; where it is built, set %[4]sHandlers to the auth's Handlers() and engines[%[4]s.Name] to its Access() when the %[3]s's %[5]s() is not nil%[6]s", appConstructor, appType, configurerType, name, pascal, w.identityLeft())
	if cfg == "" || variable == "" {
		e.skipped = append(e.skipped, e.rel+": "+left)

		return engine, nil
	}
	out, err = app.AddLiteralElement(e.rel, e.src, appConstructor, appType, fmt.Sprintf("engines: map[string]%s.Controller{}", access))
	if err := e.gain(out, err, appConstructor+" makes engines", left); err != nil {
		return "", err
	}
	if w.identityPath != "" {
		out, err = app.AddLiteralElement(e.rel, e.src, appConstructor, appType, fmt.Sprintf("%sIdentity: %s.%sIdentity()", name, cfg, pascal))
		if err := e.gain(out, err, fmt.Sprintf("%s sets %sIdentity (%s.%sIdentity())", appConstructor, name, cfg, pascal), left); err != nil {
			return "", err
		}
	}
	statements := fmt.Sprintf("if %[1]sAuth := %[2]s.%[3]s(); %[1]sAuth != nil {\n%[4]s.%[1]sHandlers = %[1]sAuth.Handlers()\n%[4]s.engines[%[1]s.Name] = %[1]sAuth.Access()\n}\n", name, cfg, pascal, variable)
	out, err = app.AddStatementsBeforeCall(e.rel, e.src, "", appConstructor, cfg+"."+w.src.Pascal, statements)
	if err == nil && !readsAfterBuilding(e.rel, out, appConstructor, appType, name+"Auth") {
		err = errors.Wrapf(app.ErrNoAnchor, "%s: %s reads %s.%s() before it builds the %s", e.rel, appConstructor, cfg, w.src.Pascal, appType)
	}
	if err := e.gain(out, err, fmt.Sprintf("%s takes the auth's handlers and its engine from %s.%s()", appConstructor, cfg, pascal), fmt.Sprintf("%[1]s reads the %[2]s auth from %[3]s.%[4]s() in no statement after it builds the %[5]s, so the %[6]s auth's handlers and engine are not set; set %[6]sHandlers to the auth's Handlers() and engines[%[6]s.Name] to its Access() when %[3]s.%[7]s() is not nil", appConstructor, w.src.Name, cfg, w.src.Pascal, appType, name, pascal)); err != nil {
		return "", err
	}

	return engine, w.answerPermissions(e, methods, engine)
}

// identityField is the App's field holding the added auth's identity client.
func (w *authWiring) identityField() string {
	return fmt.Sprintf("// %[1]sIdentity is the %[1]s auth's identity client, which the generated handlers of\n// %[2]s read through %[3]sIdentity.\n%[1]sIdentity *%[1]sidentity.Client", w.au.Name, w.identityDir, w.au.Pascal())
}

// answerPermissions makes the base's UserPermissions answer from the engine of the auth
// the request came through, where it answers from the App's one engine and the App has,
// or is about to gain, the method that finds the engine.
func (w *authWiring) answerPermissions(e *sourceEdit, methods []string, engine string) error {
	if engine == "" && !slices.Contains(methods, "engine") {
		return nil
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, e.rel, e.src, parser.SkipObjectResolution)
	var found *sessionPermissions
	callsEngine := false
	if err == nil {
		found, callsEngine = findSessionPermissions(file, engine)
	}
	if found == nil {
		if !callsEngine {
			e.skipped = append(e.skipped, fmt.Sprintf("%s: no UserPermissions answers a session's permissions from the App's one engine as the base's does, so a request of the %s auth may be asked of the default auth's engine, which the library refuses; answer from the engine of the auth the request came through (engine(ctx), over resource.BoundAuth)", e.rel, w.au.Name))
		}

		return nil
	}
	off := func(pos token.Pos) int { return fset.Position(pos).Offset }
	at := off(found.ret.Pos())
	indent := string(e.src[bytes.LastIndexByte(e.src[:at], '\n')+1 : at])
	out := slices.Concat(
		e.src[:at], []byte("engine := "+found.receiver+".engine("+found.request+".Context())\n\n"+indent),
		e.src[at:off(found.forUser.Pos())], []byte("engine.ForUser"),
		e.src[off(found.forUser.End()):off(found.forRole.Pos())], []byte("engine.ForRole"),
		e.src[off(found.forRole.End()):],
	)

	return e.gain(out, nil, "UserPermissions answers from the engine of the auth the request came through", "")
}

// declare writes the methods the App lacks for the auth into a file of its own beside
// the App: the engine of the auth a request came through, which the regenerated router
// binds each outlet's requests to (resource.BoundAuth), and the identity client's
// accessor the generated contract asks for.
func (w *authWiring) declare(a *app.App, e *sourceEdit, methods []string, engine string, ch *Change) error {
	name, pascal, dir := w.au.Name, w.au.Pascal(), path.Dir(e.rel)
	access, err := app.ImportName(e.rel, e.src, accessImport)
	if err != nil {
		return err
	}
	file := &appMethods{}
	switch {
	case w.sole:
		// The App answers every request from its one engine, the added auth's.
	case slices.Contains(methods, "engine"):
		// The App chooses a request's engine itself.
	case engine != "" && access != "":
		file.imports = append(file.imports, "context", accessImport, resourceImport)
		file.declare("engine", fmt.Sprintf("\n// engine returns the permission engine of the auth the request came through, which\n// the generated router binds each outlet's requests to (resource.BoundAuth). A request\n// bound to no auth gets the default auth's engine.\nfunc (a *%[1]s) engine(ctx context.Context) %[2]s.Controller {\n\tif engine, ok := a.engines[resource.BoundAuth(ctx)]; ok {\n\t\treturn engine\n\t}\n\n\treturn a.%[3]s\n}\n", appType, access, engine))
	default:
		ch.skipf("%s: %s holds no default permission engine the command can read, so engine is not declared; answer a request from the engine of the auth it came through (resource.BoundAuth names it): the library refuses a request of the %s auth asked of another auth's engine", e.rel, appType, name)
	}
	if w.identityPath != "" && !slices.Contains(methods, pascal+"Identity") {
		file.imports = append(file.imports, w.identityPath)
		file.declare(pascal+"Identity", fmt.Sprintf("\n// %[1]sIdentity returns the %[2]s auth's identity client, the generated contract's\n// accessor: what the generated handlers of %[3]s manage the auth's people through.\nfunc (a *%[4]s) %[1]sIdentity() *%[2]sidentity.Client {\n\treturn a.%[2]sIdentity\n}\n", pascal, name, w.identityDir, appType))
	}
	if len(file.declared) == 0 {
		return nil
	}
	rel := path.Join(dir, name+"_auth.go")
	if exists(a, rel) {
		ch.skipf("%s: the file is there already and %s declares no %s, so nothing was written; declare what is missing, which the regenerated router and the generated contract require for the %s auth", rel, appType, joinAnd(file.declared), name)

		return nil
	}
	pkg, err := app.PackageName(e.rel, e.src)
	if err != nil {
		return err
	}
	slices.Sort(file.imports)
	if err := writeGo(a, rel, goFile(pkg, slices.Compact(file.imports), file.body.String())); err != nil {
		return err
	}
	ch.didf("%s: %s declares %s, which the regenerated router and the generated contract require of it for the %s auth", rel, appType, joinAnd(file.declared), name)

	return nil
}

// serveOutlet makes the outlet's accessor on the App return the added auth's session
// handlers, in place of the handlers of the auth the outlet served before: the accessor
// impulse add outlet wrote is written again for the auth. An accessor somebody changed,
// and the default outlet's session surface, which is the handlers the App embeds, are
// left as they are, and the change says what to return.
func (w *authWiring) serveOutlet(a *app.App, choice *OutletChoice, dir, previous string, ch *Change) error {
	name := w.au.Name
	o := Outlet{Name: choice.Outlet.Name}
	file := outletFile(dir, o.Name)
	left := fmt.Sprintf("the %[1]s outlet still serves the session handlers of the auth it served before, so the %[2]s auth's people cannot sign in there; serve the outlet's session group from the %[2]s auth's handlers (the App's %[2]sHandlers)", w.au.Outlet, name)
	if choice.Outlet.Name == app.DefaultOutletName || choice.Outlet.Auth == nil || previous == "" || !exists(a, file) {
		ch.skipf("%s: no accessor of the outlet's session handlers as impulse add outlet writes one, so %s", dir, left)

		return nil
	}
	data, mode, err := readFile(a, file)
	if err != nil {
		return err
	}
	router, _ := routerQualifier(a, choice.Site.Generator, dir)
	before := sessionAccessor(o.pascal(), o.Name, path.Base(choice.Outlet.Auth.ImportPath), previous, router)
	start, end, found := methodRange(file, data, appType, o.pascal())
	if !found || string(data[start:end]) != strings.TrimSpace(before) {
		ch.skipf("%s: %s() is not as impulse add outlet writes it, so %s", file, o.pascal(), left)

		return nil
	}
	after := sessionAccessor(o.pascal(), o.Name, name, name+"Handlers", router)
	if err := os.WriteFile(a.Abs(file), slices.Concat(data[:start], []byte(strings.TrimSpace(after)), data[end:]), mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	ch.didf("%s: %s() returns the %s auth's session handlers, so the people of the %s auth sign in at the %s outlet and nobody else's session opens there", file, o.pascal(), name, name, w.au.Outlet)

	return nil
}

// soleAuth reports an outlet choice whose App itself serves the auth the outlet is given:
// the program's default outlet, which declares an auth, while no other outlet of the
// program declares one or issues tokens for one. The generated router then binds no auth
// to a request, and the generated Handlers embeds the default outlet's session handlers,
// so the App holds that outlet's auth's handlers and answers every request from one engine.
func soleAuth(choice *OutletChoice) bool {
	if choice.Outlet.Name != app.DefaultOutletName || choice.Outlet.Auth == nil {
		return false
	}
	outlets := choice.Site.AllOutlets()
	for i := range outlets {
		if o := &outlets[i]; o.Name != choice.Outlet.Name && (o.Auth != nil || o.Tokens != "") {
			return false
		}
	}

	return true
}

// soleApp is what an App's file holds where it is as the base writes it for a site whose
// App serves its one auth: the Configurer's parameter of New, the variable New builds the
// App into, the App's permission engine, and the statement of New setting the embedded
// handlers from the Configurer.
type soleApp struct {
	cfg, variable, engine string
	statement             string
	// start and end are the statement's byte range in New.
	start, end int
}

// repoint points the App of a site whose program declares one auth (soleAuth) at the
// added auth, in place of the auth its default outlet served: the App embeds the added
// auth's session handlers, answers every request from its permission engine and holds its
// identity client, and the Configurer asks for it in place of the auth it served. An App
// that is not as the base writes it is left as it is, nothing is declared beside it, and
// a skipped line says what to change.
func (w *authWiring) repoint(a *app.App, choice *OutletChoice, e *sourceEdit, mode os.FileMode, methods []string, ch *Change) error {
	name, pascal := w.au.Name, w.au.Pascal()
	previousPath := choice.Outlet.Auth.ImportPath
	previous, err := app.ImportName(e.rel, e.src, previousPath)
	if err != nil {
		return err
	}
	if previous == "" {
		previous = authName(a, previousPath)
	}
	previousPascal := names.Pascal(authName(a, previousPath))
	found, reason, err := readSoleApp(e, previousPath, previous, previousPascal)
	if err != nil {
		return err
	}
	if reason != "" {
		identity := ""
		if w.identityPath != "" {
			identity = fmt.Sprintf(", hold the auth's identity client from %[1]sIdentity() and return it from %[1]sIdentity() *%[2]sidentity.Client, which the generated contract asks for", pascal, name)
		}
		ch.skipf("%[1]s: the %[2]s outlet is the only outlet of its program that declares an auth, so the App itself serves the %[3]s auth, and the App is not as the base writes it (%[4]s), so nothing in it was changed: embed *%[3]s.Handlers in place of *%[5]s.Handlers, set them and the App's permission engine from the Configurer's %[6]s() where %[7]s sets the %[5]s auth's handlers (the auth's Handlers() and its Access()), and have the Configurer ask for %[6]s() *%[3]s.Auth in place of %[8]s()%[9]s; the application does not compile until the App holds them", e.rel, choice.Key, name, reason, previous, pascal, appConstructor, previousPascal, identity)

		return nil
	}
	// The statement first, where readSoleApp found it.
	statement := fmt.Sprintf("\tif auth := %[1]s.%[2]s(); auth != nil {\n\t\t%[3]s.Handlers = auth.Handlers()\n\t\t// The site's requests are answered from the %[4]s auth's own engine, whichever engine\n\t\t// the configuration's Access() is.\n\t\t%[3]s.%[5]s = auth.Access()\n\t}\n", found.cfg, pascal, found.variable, name, found.engine)
	e.src = slices.Concat(e.src[:found.start], []byte(strings.TrimSpace(statement)), e.src[found.end:])
	if err := e.apply(withoutInterfaceMethod(e.rel, e.src, configurerType, previousPascal)); err != nil {
		return err
	}
	if err := w.ask(e); err != nil {
		return err
	}
	local, err := app.ImportName(e.rel, e.src, w.authPath)
	if err != nil {
		return err
	}
	if err := e.apply(withEmbeddedHandlers(e.rel, e.src, appType, previous, local)); err != nil {
		return err
	}
	if w.identityPath != "" {
		if err := e.apply(app.AddStructField(e.rel, e.src, appType, w.identityField())); err != nil {
			return err
		}
		if err := e.apply(app.AddLiteralElement(e.rel, e.src, appConstructor, appType, fmt.Sprintf("%sIdentity: %s.%sIdentity()", name, found.cfg, pascal))); err != nil {
			return err
		}
	}
	if err := e.apply(withoutUnusedImport(e.rel, e.src, previousPath)); err != nil {
		return err
	}
	formatted, err := format.Source(e.src)
	if err != nil {
		return errors.Wrapf(err, "format.Source(): %s after the edit", e.rel)
	}
	if err := os.WriteFile(a.Abs(e.rel), formatted, mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	e.src = formatted
	if w.identityPath != "" {
		ch.didf("%[1]s: the App serves the %[2]s auth alone: it embeds the auth's session handlers in place of the %[3]s auth's, answers every request from the auth's permission engine and holds its identity client, and the Configurer asks for %[4]s() and %[4]sIdentity() in place of %[5]s(), so the people of the %[2]s auth sign in at the %[6]s outlet and nobody else's session opens there", e.rel, name, previous, pascal, previousPascal, choice.Key)
	} else {
		ch.didf("%[1]s: the App serves the %[2]s auth alone: it embeds the auth's session handlers in place of the %[3]s auth's and answers every request from the auth's permission engine, and the Configurer asks for %[4]s() in place of %[5]s(), so the people of the %[2]s auth sign in at the %[6]s outlet and nobody else's session opens there", e.rel, name, previous, pascal, previousPascal, choice.Key)
	}
	e.report(ch)
	w.sole = true

	return w.declare(a, e, methods, "", ch)
}

// readSoleApp reads the App's file for what repoint changes, the previous auth imported
// as previous with the Pascal name previousPascal. The reason is the first of them the
// file does not hold, empty where it holds all.
func readSoleApp(e *sourceEdit, previousPath, previous, previousPascal string) (found soleApp, reason string, err error) {
	_, embedded, err := handlersField(e.rel, e.src, previousPath)
	if err != nil {
		return soleApp{}, "", err
	}
	if !embedded {
		return soleApp{}, fmt.Sprintf("it embeds no *%s.Handlers", previous), nil
	}
	asks, err := asksForAuth(e.rel, e.src, configurerType, previousPascal, previous)
	if err != nil {
		return soleApp{}, "", err
	}
	if !asks {
		return soleApp{}, fmt.Sprintf("its %s asks for no %s() *%s.Auth", configurerType, previousPascal, previous), nil
	}
	unread := fmt.Sprintf("%s sets the embedded handlers from the %s's %s() in no statement the command reads", appConstructor, configurerType, previousPascal)
	if found.cfg, err = parameterOfType(e.rel, e.src, appConstructor, configurerType); err != nil {
		return soleApp{}, "", err
	}
	if found.variable, err = app.ConstructionVariable(e.rel, e.src, appConstructor, appType); err != nil {
		return soleApp{}, "", err
	}
	if found.cfg == "" || found.variable == "" {
		return soleApp{}, unread, nil
	}
	found.statement = fmt.Sprintf("\tif auth := %s.%s(); auth != nil {\n\t\t%s.Handlers = auth.Handlers()\n\t}\n", found.cfg, previousPascal, found.variable)
	var holds bool
	found.start, found.end, holds, err = ifStatementRange(e.rel, e.src, appConstructor, found.statement)
	if err != nil {
		return soleApp{}, "", err
	}
	if !holds {
		return soleApp{}, unread, nil
	}
	if found.engine, err = app.StructFieldOfValueType(e.rel, e.src, appType, accessImport, "Controller"); err != nil {
		return soleApp{}, "", err
	}
	if found.engine == "" {
		return soleApp{}, "it holds no permission engine the command can read", nil
	}

	return found, "", nil
}

// asksForAuth reports an interface declaring the method that takes nothing and returns
// *<pkg>.Auth.
func asksForAuth(rel string, src []byte, typeName, method, pkg string) (bool, error) {
	f, err := parser.ParseFile(token.NewFileSet(), rel, src, parser.SkipObjectResolution)
	if err != nil {
		return false, errors.Wrap(err, "parser.ParseFile()")
	}
	it := interfaceNamed(f, typeName)
	if it == nil {
		return false, nil
	}
	for _, field := range it.Methods.List {
		fn, ok := field.Type.(*ast.FuncType)
		if !ok || len(field.Names) != 1 || field.Names[0].Name != method {
			continue
		}
		if fn.Params.NumFields() != 0 || fn.Results.NumFields() != 1 {
			return false, nil
		}
		star, ok := fn.Results.List[0].Type.(*ast.StarExpr)

		return ok && isSelector(star.X, pkg, "Auth"), nil
	}

	return false, nil
}

// interfaceNamed is the file's interface type of the name, nil where it declares none.
func interfaceNamed(f *ast.File, typeName string) *ast.InterfaceType {
	var found *ast.InterfaceType
	ast.Inspect(f, func(n ast.Node) bool {
		if ts, ok := n.(*ast.TypeSpec); ok && ts.Name.Name == typeName {
			found, _ = ts.Type.(*ast.InterfaceType)
		}

		return found == nil
	})

	return found
}

// withoutInterfaceMethod takes the method, with the comment lines directly above it, out
// of the named interface.
func withoutInterfaceMethod(rel string, src []byte, typeName, method string) ([]byte, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, rel, src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, errors.Wrap(err, "parser.ParseFile()")
	}
	it := interfaceNamed(f, typeName)
	if it == nil {
		return src, nil
	}
	for _, field := range it.Methods.List {
		if len(field.Names) != 1 || field.Names[0].Name != method {
			continue
		}
		start := field.Pos()
		if field.Doc != nil {
			start = field.Doc.Pos()
		}
		from := bytes.LastIndexByte(src[:fset.Position(start).Offset], '\n') + 1
		to := fset.Position(field.End()).Offset
		if end := bytes.IndexByte(src[to:], '\n'); end >= 0 {
			to += end + 1
		}

		return slices.Concat(src[:from], src[to:]), nil
	}

	return src, nil
}

// withEmbeddedHandlers makes the struct's embedded *<from>.Handlers a *<to>.Handlers.
func withEmbeddedHandlers(rel string, src []byte, structName, from, to string) ([]byte, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, rel, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, errors.Wrap(err, "parser.ParseFile()")
	}
	var embedded ast.Expr
	ast.Inspect(f, func(n ast.Node) bool {
		ts, ok := n.(*ast.TypeSpec)
		if !ok || ts.Name.Name != structName {
			return embedded == nil
		}
		if st, ok := ts.Type.(*ast.StructType); ok {
			for _, field := range st.Fields.List {
				if star, ok := field.Type.(*ast.StarExpr); ok && len(field.Names) == 0 && isSelector(star.X, from, "Handlers") {
					embedded = field.Type
				}
			}
		}

		return false
	})
	if embedded == nil {
		return src, nil
	}
	start, end := fset.Position(embedded.Pos()).Offset, fset.Position(embedded.End()).Offset

	return slices.Concat(src[:start], []byte("*"+to+".Handlers"), src[end:]), nil
}

// withoutUnusedImport takes the import of the path out of the file where nothing in the
// file selects from the package any more.
func withoutUnusedImport(rel string, src []byte, importPath string) ([]byte, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, rel, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, errors.Wrap(err, "parser.ParseFile()")
	}
	for _, spec := range f.Imports {
		if p, err := strconv.Unquote(spec.Path.Value); err != nil || p != importPath {
			continue
		}
		local := importName(spec, importPath)
		used := false
		ast.Inspect(f, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				if id, ok := sel.X.(*ast.Ident); ok && id.Name == local {
					used = true
				}
			}

			return !used
		})
		if used {
			return src, nil
		}
		from := bytes.LastIndexByte(src[:fset.Position(spec.Pos()).Offset], '\n') + 1
		to := fset.Position(spec.End()).Offset
		if end := bytes.IndexByte(src[to:], '\n'); end >= 0 {
			to += end + 1
		}

		return slices.Concat(src[:from], src[to:]), nil
	}

	return src, nil
}

// answerOnData gives the data level the accessor of the auth's identity client, beside
// the accessor of the auth: what the Configurer asks for.
func (w *authWiring) answerOnData(a *app.App, ch *Change) error {
	if w.identityPath == "" {
		return nil
	}
	name, pascal := w.au.Name, w.au.Pascal()
	rel, _, _, err := findDeclaringFile(a, "DataConfiguration")
	if err != nil {
		return err
	}
	file := path.Join(path.Dir(rel), name+".go")
	if rel == "" || !exists(a, file) {
		ch.skipf("no data level answers %[1]sIdentity() *%[2]sidentity.Client, which the %[3]s now asks for; return the %[2]s auth's identity client (%[2]s.Auth.Identity()) where the auth is held", pascal, name, configurerType)

		return nil
	}
	data, mode, err := readFile(a, file)
	if err != nil {
		return err
	}
	declared, err := app.MethodNames(file, data, dataConfigType)
	if err != nil {
		return err
	}
	if slices.Contains(declared, pascal+"Identity") {
		return nil
	}
	accessor := fmt.Sprintf("\n// %[1]sIdentity returns the %[2]s auth's identity client, which the auth built when it\n// opened: what the generated methods that manage the auth's people run over.\nfunc (c *DataConfiguration) %[1]sIdentity() *%[2]sidentity.Client {\n\treturn c.%[2]s.Identity()\n}\n", pascal, name)
	text := strings.TrimRight(string(data), "\n") + "\n" + accessor
	if _, end, beside := methodRange(file, data, dataConfigType, pascal); beside {
		if end < len(data) && data[end] == '\n' {
			end++
		}
		text = string(data[:end]) + accessor + string(data[end:])
	}
	out, err := app.AddImport(file, []byte(text), w.identityPath)
	if err != nil {
		return err
	}
	if err := os.WriteFile(a.Abs(file), out, mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	ch.didf("%s: the data level answers %sIdentity(), the %s auth's identity client", file, pascal, name)

	return nil
}

// answerInHarnesses gives every test configurer the two accessors the Configurer gained,
// so every test package compiles and its suites run. A harness whose configurer holds the
// first auth serves what the application serves, the added auth's outlet with it, and the
// router asks the App for that outlet's session handlers as it mounts the outlet: there
// the command opens the added auth beside the first one (openInHarness), and the
// configurer answers the auth and its identity client from it. A configurer that holds no
// auth answers none (answerNone). A harness that holds the first auth where the command
// cannot read how it is opened is left answering none too, and a Skipped line says what
// its suites need.
func (w *authWiring) answerInHarnesses(a *app.App, ch *Change) error {
	pascal := w.au.Pascal()
	harnesses, err := starterWiring{}.harnessFiles(a)
	if err != nil {
		return err
	}
	accessors := pascal + "()"
	if w.identityPath != "" {
		accessors += " and " + pascal + "Identity()"
	}
	donor, err := w.identityDonor(a, harnesses)
	if err != nil {
		return err
	}
	var answered []string
	for i := range harnesses {
		h := &harnesses[i]
		if slices.Contains(h.methods, pascal) {
			continue
		}
		src, mode, err := readFile(a, h.file)
		if err != nil {
			return err
		}
		another, err := w.ofAnotherSite(a, h.file, src)
		if err != nil {
			return err
		}
		if another {
			continue
		}
		e := &sourceEdit{rel: h.file, src: src}
		held, err := app.StructFieldOfType(h.file, src, h.typeName, w.srcPath, "Auth")
		if err != nil {
			return err
		}
		opened := false
		if held != "" {
			if opened, err = w.openInHarness(h, e); err != nil {
				return err
			}
		}
		// A configurer that holds no auth may build the identity client as another
		// harness builds the first auth's; one that holds an auth is not given a builder.
		var built *donation
		if !opened {
			from := donor
			if held != "" {
				from = nil
			}
			if built, err = w.answerNone(h, e, from); err != nil {
				return err
			}
		}
		if err := os.WriteFile(a.Abs(h.file), e.src, mode); err != nil {
			return errors.Wrap(err, "os.WriteFile()")
		}
		if w.reportHarness(h, opened, held != "", built, accessors, ch) {
			answered = append(answered, fmt.Sprintf("%s (%s)", h.file, h.typeName))
		}
		e.report(ch)
	}
	if len(answered) > 0 {
		ch.didf("the test configurers that hold no auth answer %s() with none, and its identity client as they build the %s auth's where they build one without an auth: %s", pascal, w.src.Name, strings.Join(answered, "; "))
	}

	return nil
}

// reportHarness says what answerInHarnesses did in one test configurer: it opened the
// added auth there (opened), left a configurer that holds the first auth answering none
// (held), or built the identity client as another configurer builds the first auth's
// (built). It reports true for a configurer that only answers none, which the caller
// lists in one line.
func (w *authWiring) reportHarness(h *harness, opened, held bool, built *donation, accessors string, ch *Change) (answeredNone bool) {
	name, pascal := w.au.Name, w.au.Pascal()
	switch {
	case opened:
		links := ""
		if w.page != "" {
			links = fmt.Sprintf(", and its links open the %s outlet's login page, %s", w.au.Outlet, w.page)
		}
		ch.didf("%s: the harness opens the %s auth beside the %s auth, over the same database and with its own settings (its mail goes to a recorder of its own, %sSent%s), and %s answers %s from it, so the suites serve the %s outlet's session group as the application does", h.file, name, w.src.Name, name, links, h.typeName, accessors, w.au.Outlet)
	case held:
		ch.skipf("%[1]s (%[2]s): the configurer holds the %[3]s auth, and the command does not read how the harness opens it: it reads a function that opens the auth with %[3]s.New(..., &%[3]s.Settings{...}) and then builds the App from a %[2]s literal, where every function that builds the App from one does so. It opened no %[4]s auth there and the configurer answers none. The router asks the App for the %[5]s outlet's session handlers as it mounts the outlet, so the suites there that build the router stop with a nil pointer until the harness opens the %[4]s auth as the %[3]s auth is opened, with its own Mail and MailLoginURL, and answers %[6]s from it", h.file, h.typeName, w.src.Name, name, w.au.Outlet, accessors)
	case built != nil && built.from != "":
		copiedWith := ""
		if len(built.types) > 0 {
			copiedWith = " (" + joinAnd(built.types) + " copied with it)"
		}
		ch.didf("%s (%s): answers %s() with none, and builds the %s auth's identity client as %s builds the %s auth's, over the scripted engine%s, so the authorization matrix drives the routes of the %s auth's generated management", h.file, h.typeName, pascal, name, built.from, w.src.Name, copiedWith, name)
	default:
		switch {
		case built != nil && built.wantsMaker:
			ch.skipf("%s (%s): answers no identity client for the %s auth: a tenant is made through the %s auth, so its client is not built without what makes a tenant, and no test configurer of the application builds one with it for the command to copy. A route of the %s auth's generated management that reaches the client stops at a nil pointer in this suite until the configurer builds one (%sidentity.NewClient over the suite's engine, a stand-in for the session manager and the maker of a tenant)", h.file, h.typeName, name, name, name, name)
		case built != nil && built.unserved:
			ch.skipf("%s (%s): answers no identity client for the %s auth: no test configurer of the application builds one without an auth for the command to copy. A route of the %s auth's generated management that reaches the client stops at a nil pointer in this suite until the configurer builds one (%sidentity.NewClient over the suite's engine and a stand-in for the session manager)", h.file, h.typeName, name, name, name)
		}

		return true
	}

	return false
}

// ofAnotherSite reports a test configurer that belongs to a site the outlet does not: its
// file does not import the package that declares the Configurer being wired, and it lies
// under another site's directory or imports another site's handlers. It answers what that
// site's Configurer asks, which the added auth does not change. A file that imports the
// wired package builds that App wherever it is kept, so it is answered.
func (w *authWiring) ofAnotherSite(a *app.App, rel string, src []byte) (bool, error) {
	if importsWired, err := app.HasImport(rel, src, w.appPath); err != nil || importsWired {
		return false, err
	}
	module := modulePath(a)
	for i := range w.others {
		site := &w.others[i]
		if strings.HasPrefix(rel, site.Dir+"/") {
			return true, nil
		}
		handlers := site.Generator.HandlersDir()
		if handlers == "" {
			continue
		}
		importsHandlers, err := app.HasImport(rel, src, path.Join(module, handlers))
		if err != nil {
			return false, err
		}
		if importsHandlers {
			return true, nil
		}
	}

	return false, nil
}

// donation is how answerNone built the added auth's identity client: from the file of
// another test configurer (from, with the types copied with it), or not at all where the
// program generates the auth's management and no harness builds one to copy (unserved).
// wantsMaker says why none was copied where a builder stood: a tenant is made through
// the added auth, whose client is not built without the maker of a tenant, and the
// builder hands NewClient none.
type donation struct {
	from       string
	types      []string
	unserved   bool
	wantsMaker bool
}

// answerNone gives a test configurer the two accessors where its harness opens no added
// auth: the auth is nil, and the identity client is built as the harness builds the
// first auth's where it builds one without an auth, and is nil where the harness reads
// it from an auth. A configurer whose own file builds none, as the harness of a site
// impulse add site laid in, builds it as the donor's file builds the first auth's, where
// the copy holds (copyBuilder).
func (w *authWiring) answerNone(h *harness, e *sourceEdit, donor *harnessSource) (*donation, error) {
	name, pascal := w.au.Name, w.au.Pascal()
	own := w.identityBuilder(h, e.src)
	copied := w.identityPath != "" && bytes.Contains(own, []byte("NewClient("))
	var built *donation
	if copied && w.wantsMaker(own) {
		copied, built = false, &donation{unserved: true, wantsMaker: true}
	}
	if copied {
		f, err := parser.ParseFile(token.NewFileSet(), h.file, e.src, parser.ImportsOnly)
		if err != nil {
			return nil, errors.Wrap(err, "parser.ParseFile()")
		}
		imports := w.builderImports(f)
		if err := e.apply(app.CopyMethod(h.file, e.src, h.typeName, w.src.Pascal+"Identity", func(text string) string {
			return w.copiedBuilder(text, imports)
		})); err != nil {
			return nil, err
		}
	}
	switch {
	case w.identityPath == "" || copied || built != nil:
	case donor != nil && w.wantsMaker(w.identityBuilder(&donor.h, donor.src)):
		built = &donation{unserved: true, wantsMaker: true}
	default:
		types, ok, err := w.copyBuilder(h, e, donor)
		if err != nil {
			return nil, err
		}
		built = &donation{unserved: !ok}
		if ok {
			copied, built.from, built.types = true, donor.h.file, types
		}
	}
	text := strings.TrimRight(string(e.src), "\n") + fmt.Sprintf("\n\n// %[1]s answers no %[2]s auth: the harness opens none. The router asks the App for the\n// %[3]s outlet's session handlers as it mounts the outlet, so a suite that builds the\n// router needs the harness to open the %[2]s auth and answer it here.\nfunc (%[4]s) %[1]s() *%[2]s.Auth {\n\treturn nil\n}\n", pascal, name, w.au.Outlet, h.receiver)
	if w.identityPath != "" && !copied {
		text += fmt.Sprintf("\n// %[1]sIdentity answers no identity client: the harness opens no %[2]s auth to build one.\nfunc (%[3]s) %[1]sIdentity() *%[2]sidentity.Client {\n\treturn nil\n}\n", pascal, name, h.receiver)
	}
	if err := e.apply(app.AddImport(h.file, []byte(text), w.authPath)); err != nil {
		return nil, err
	}
	if w.identityPath == "" {
		return built, nil
	}

	return built, e.apply(app.AddImport(h.file, e.src, w.identityPath))
}

// identityBuilder is the configurer's method that builds the first auth's identity client
// in the file, as its text from func to its closing brace, read on the file's syntax tree,
// or nil where the file declares none or is not Go.
func (w *authWiring) identityBuilder(h *harness, src []byte) []byte {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, h.file, src, parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	for _, d := range f.Decls {
		fd, isFunc := d.(*ast.FuncDecl)
		if isFunc && fd.Body != nil && fd.Name.Name == w.src.Pascal+"Identity" && receiverType(fd) == h.typeName && fd.Type.Params.NumFields() == 0 {
			return src[fset.Position(fd.Pos()).Offset:fset.Position(fd.End()).Offset]
		}
	}

	return nil
}

// harnessSource is a test configurer with its file's source.
type harnessSource struct {
	h   harness
	src []byte
}

// identityDonor is the first test configurer, in harnessFiles' order, whose file builds
// the first auth's identity client without an auth (a <Src>Identity method that calls
// NewClient), nil where none does or the program generates no management of the added
// auth.
func (w *authWiring) identityDonor(a *app.App, harnesses []harness) (*harnessSource, error) {
	if w.identityPath == "" {
		return nil, nil
	}
	for i := range harnesses {
		src, _, err := readFile(a, harnesses[i].file)
		if err != nil {
			return nil, err
		}
		if bytes.Contains(w.identityBuilder(&harnesses[i], src), []byte("NewClient(")) {
			return &harnessSource{h: harnesses[i], src: src}, nil
		}
	}

	return nil, nil
}

// copyBuilder copies the donor's builder of the first auth's identity client into the
// configurer's file, after its last declaration, for the added auth: every type of the
// donor's file the builder names and the file does not declare, with its doc comment and
// its methods, in the donor's order and unchanged; the builder, renamed as renamed renders
// it; and the imports of the donor's file they use that the file lacks, under the donor's
// names. ok is false, and nothing is written, where there is no donor, the donor's
// receiver is not written as this configurer's, a name of the donor's file they use is
// neither copied nor declared in the file, or an import would take a name the file gives
// another path.
func (w *authWiring) copyBuilder(h *harness, e *sourceEdit, donor *harnessSource) (types []string, ok bool, err error) {
	if donor == nil || donor.h.receiver != h.receiver {
		return nil, false, nil
	}
	c, ok, err := w.readBuilderCopy(h, e, donor)
	if err != nil || !ok {
		return nil, false, err
	}
	texts, added, ok := w.copiedTexts(h, c)
	if !ok {
		return nil, false, nil
	}
	src := []byte(strings.TrimRight(string(e.src), "\n") + "\n\n" + strings.Join(texts, "\n\n") + "\n")
	if src, err = withCopiedImports(h.file, src, added); err != nil {
		return nil, false, err
	}
	formatted, err := format.Source(src)
	if err != nil {
		return nil, false, errors.Wrapf(err, "format.Source(): %s after the edit", h.file)
	}
	e.src = formatted

	return c.types, true, nil
}

// builderCopy is what copyBuilder copies: the donor's file and the configurer's, parsed,
// the donor's builder of the first auth's identity client, the types of the donor's file
// it names that the configurer's file does not declare, and the declarations copied, in
// the donor's order.
type builderCopy struct {
	fset    *token.FileSet
	donor   *harnessSource
	df, own *ast.File
	builder *ast.FuncDecl
	types   []string
	decls   []ast.Decl
}

// readBuilderCopy reads what copyBuilder copies. ok is false where the donor's file
// declares no builder for its configurer, or a type to copy shares its declaration with
// another.
func (w *authWiring) readBuilderCopy(h *harness, e *sourceEdit, donor *harnessSource) (c *builderCopy, ok bool, err error) {
	c = &builderCopy{fset: token.NewFileSet(), donor: donor}
	if c.df, err = parser.ParseFile(c.fset, donor.h.file, donor.src, parser.ParseComments|parser.SkipObjectResolution); err != nil {
		return nil, false, errors.Wrap(err, "parser.ParseFile()")
	}
	if c.own, err = parser.ParseFile(token.NewFileSet(), h.file, e.src, parser.SkipObjectResolution); err != nil {
		return nil, false, errors.Wrap(err, "parser.ParseFile()")
	}
	for _, d := range c.df.Decls {
		if fd, isFunc := d.(*ast.FuncDecl); isFunc && fd.Name.Name == w.src.Pascal+"Identity" && receiverType(fd) == donor.h.typeName {
			c.builder = fd
		}
	}
	if c.builder == nil {
		return nil, false, nil
	}
	// A maker the copy leaves out names nothing the copy needs: neither a type to copy
	// nor an import.
	if client, at := tenantMaker(c.builder); at >= 0 && !w.makesTenants() {
		client.Args = slices.Delete(slices.Clone(client.Args), at, at+1)
	}
	if c.types, ok = copiedTypes(c.df, c.builder, packageNames(c.own)); !ok {
		return nil, false, nil
	}
	for _, d := range c.df.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if d == c.builder || (d.Recv != nil && slices.Contains(c.types, receiverType(d))) {
				c.decls = append(c.decls, d)
			}
		case *ast.GenDecl:
			if name, single := singleTypeName(d); single && slices.Contains(c.types, name) {
				c.decls = append(c.decls, d)
			}
		}
	}

	return c, true, nil
}

// copiedTypes are the types of the donor's file the builder names and the configurer's
// file does not declare, in the donor's order. ok is false where one of them shares its
// declaration with another type.
func copiedTypes(df *ast.File, builder *ast.FuncDecl, ownDeclared map[string]bool) (types []string, ok bool) {
	named := identifiers(builder.Body)
	for _, d := range df.Decls {
		gd, isGen := d.(*ast.GenDecl)
		if !isGen || gd.Tok != token.TYPE {
			continue
		}
		for _, spec := range gd.Specs {
			ts, isType := spec.(*ast.TypeSpec)
			if !isType || !named[ts.Name.Name] || ownDeclared[ts.Name.Name] {
				continue
			}
			if len(gd.Specs) != 1 {
				return nil, false
			}
			types = append(types, ts.Name.Name)
		}
	}

	return types, true
}

// singleTypeName is the name of the one type a declaration declares, false where it
// declares other than one type.
func singleTypeName(d *ast.GenDecl) (string, bool) {
	if d.Tok != token.TYPE || len(d.Specs) != 1 {
		return "", false
	}
	ts, isType := d.Specs[0].(*ast.TypeSpec)
	if !isType {
		return "", false
	}

	return ts.Name.Name, true
}

// copiedTexts are the copied declarations' texts, the builder's as copiedBuilder writes it
// for the added auth, and the imports of the donor's file they use that the configurer's
// file lacks, but for the first auth's two packages, which the builder's copy no longer
// selects from. ok is false where a name of the donor's file they use is neither copied nor
// declared in the configurer's file, or an import would take a name the file gives another
// path, or the file imports a path they use under another name.
func (w *authWiring) copiedTexts(h *harness, c *builderCopy) (texts []string, added []*ast.ImportSpec, ok bool) {
	declared, ownDeclared := packageNames(c.df), packageNames(c.own)
	donorImports, ownImports := importsByName(c.df), importsByName(c.own)
	first := w.builderImports(c.df)
	ownPaths := map[string]string{}
	for local, spec := range ownImports {
		if importPath, err := strconv.Unquote(spec.Path.Value); err == nil {
			ownPaths[importPath] = local
		}
	}
	for _, d := range c.decls {
		for name := range identifiers(d) {
			if declared[name] && !slices.Contains(c.types, name) && !ownDeclared[name] && name != h.typeName {
				return nil, nil, false
			}
		}
		for local := range selectedNames(d) {
			spec := donorImports[local]
			if spec == nil || (d == c.builder && (local == first.auth || local == first.identity)) {
				continue
			}
			importPath, _ := strconv.Unquote(spec.Path.Value)
			if have, imported := ownPaths[importPath]; imported {
				if have != local {
					return nil, nil, false
				}

				continue
			}
			if _, taken := ownImports[local]; taken {
				return nil, nil, false
			}
			if !slices.Contains(added, spec) {
				added = append(added, spec)
			}
		}
		start := d.Pos()
		if doc := declDoc(d); doc != nil {
			start = doc.Pos()
		}
		text := string(c.donor.src[c.fset.Position(start).Offset:c.fset.Position(d.End()).Offset])
		if d == c.builder {
			text = w.copiedBuilder(text, first)
		}
		texts = append(texts, text)
	}

	return texts, added, true
}

// withCopiedImports adds the imports copyBuilder copies to the file, under the donor's
// names.
func withCopiedImports(file string, src []byte, added []*ast.ImportSpec) ([]byte, error) {
	for _, spec := range added {
		importPath, _ := strconv.Unquote(spec.Path.Value)
		alias := ""
		if spec.Name != nil {
			alias = spec.Name.Name
		}
		// A package of the standard library joins the block's first group, where the
		// file's other standard imports stand; AddNamedImport appends to the last.
		if standard := alias == "" && !strings.Contains(strings.SplitN(importPath, "/", 2)[0], "."); standard {
			text, atTop, err := withStandardImport(file, src, importPath)
			if err != nil {
				return nil, err
			}
			if atTop {
				src = text

				continue
			}
		}
		var err error
		if src, err = app.AddNamedImport(file, src, alias, importPath); err != nil {
			return nil, err
		}
	}

	return src, nil
}

// withStandardImport adds a package of the standard library to the first group of the
// file's first parenthesized import block, read on the file's syntax tree, where the
// file's other standard imports stand, and formats the file, which sorts the group. ok is
// false, and the file unchanged, where it has no such block.
func withStandardImport(file string, src []byte, importPath string) (edited []byte, ok bool, err error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, src, parser.ImportsOnly|parser.ParseComments)
	if err != nil {
		return nil, false, errors.Wrapf(err, "parser.ParseFile(): %s", file)
	}
	for _, spec := range f.Imports {
		if have, _ := strconv.Unquote(spec.Path.Value); have == importPath {
			return src, true, nil
		}
	}
	for _, d := range f.Decls {
		gd, isGen := d.(*ast.GenDecl)
		if !isGen || gd.Tok != token.IMPORT || !gd.Lparen.IsValid() {
			continue
		}
		at := fset.Position(gd.Lparen).Offset + 1
		var b bytes.Buffer
		b.Write(src[:at])
		b.WriteString("\n\t" + strconv.Quote(importPath))
		b.Write(src[at:])
		formatted, err := format.Source(b.Bytes())
		if err != nil {
			return nil, false, errors.Wrapf(err, "format.Source(): %s after the edit", file)
		}

		return formatted, true, nil
	}

	return src, false, nil
}

// packageNames are the names a file declares at package level: its types, functions,
// variables and constants, methods left out.
func packageNames(f *ast.File) map[string]bool {
	declared := map[string]bool{}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if d.Recv == nil {
				declared[d.Name.Name] = true
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch spec := spec.(type) {
				case *ast.TypeSpec:
					declared[spec.Name.Name] = true
				case *ast.ValueSpec:
					for _, n := range spec.Names {
						declared[n.Name] = true
					}
				}
			}
		}
	}

	return declared
}

// importsByName are a file's imports by the name the file refers to each by.
func importsByName(f *ast.File) map[string]*ast.ImportSpec {
	imports := map[string]*ast.ImportSpec{}
	for _, spec := range f.Imports {
		if importPath, err := strconv.Unquote(spec.Path.Value); err == nil {
			imports[importName(spec, importPath)] = spec
		}
	}

	return imports
}

// identifiers are the names a node uses on their own, the selected half of a selector
// (pkg.Name, x.field) left out.
func identifiers(n ast.Node) map[string]bool {
	used := map[string]bool{}
	var visit func(ast.Node) bool
	visit = func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			ast.Inspect(n.X, visit)

			return false
		case *ast.Ident:
			used[n.Name] = true
		}

		return true
	}
	ast.Inspect(n, visit)

	return used
}

// selectedNames are the names a node selects from (the pkg of pkg.Name).
func selectedNames(n ast.Node) map[string]bool {
	from := map[string]bool{}
	ast.Inspect(n, func(n ast.Node) bool {
		if sel, isSel := n.(*ast.SelectorExpr); isSel {
			if id, isIdent := sel.X.(*ast.Ident); isIdent {
				from[id.Name] = true
			}
		}

		return true
	})

	return from
}

// declDoc is a declaration's doc comment, nil where it has none.
func declDoc(d ast.Decl) *ast.CommentGroup {
	switch d := d.(type) {
	case *ast.FuncDecl:
		return d.Doc
	case *ast.GenDecl:
		return d.Doc
	}

	return nil
}

// builderImports are the names a test configurer's file imports the first auth's two
// packages under, which the builder of the first auth's identity client selects from: the
// auth's package (auth) and its identity package (identity), empty where the file imports
// none.
type builderImports struct {
	auth, identity string
}

// builderImports reads the names from the file's import declarations: the import of the
// first auth's package (srcPath), and the import in the application's module whose path
// ends in /<first>identity.
func (w *authWiring) builderImports(f *ast.File) builderImports {
	module := strings.TrimSuffix(w.srcPath, "/"+w.src.Dir)
	var first builderImports
	for local, spec := range importsByName(f) {
		importPath, err := strconv.Unquote(spec.Path.Value)
		switch {
		case err != nil:
		case importPath == w.srcPath:
			first.auth = local
		case strings.HasPrefix(importPath, module+"/") && strings.HasSuffix(importPath, "/"+w.src.Name+"identity"):
			first.identity = local
		}
	}

	return first
}

// makesTenants reports whether a tenant is made through the added auth, whose generated
// NewClient then takes the maker of a tenant.
func (w *authWiring) makesTenants() bool {
	return slices.Contains(w.tenantSettings, "TenantMaker")
}

// wantsMaker reports whether the builder of the first auth's identity client (a method's
// text) cannot be copied for the added auth: a tenant is made through the added auth, so
// its NewClient takes the maker of a tenant, and the builder hands NewClient none.
func (w *authWiring) wantsMaker(builder []byte) bool {
	if !w.makesTenants() {
		return false
	}
	fd := parsedMethod(string(builder))
	if fd == nil {
		return false
	}
	_, at := tenantMaker(fd)

	return at < 0
}

// copiedBuilder is the text of the first auth's identity builder, its doc comment
// included, as the added auth's copy reads, written on its syntax tree: the method is named
// for the added auth, and every selector of its signature and body whose left side is the
// name the builder's file imports the first auth's package under (first.auth) or its
// identity package under (first.identity) selects from the added auth's package of the
// kind; no string, comment or other name changes. Where it hands NewClient the maker of a
// tenant and no tenant is made through the added auth, whose NewClient takes none, the
// argument is taken out. The doc comment is the command's own.
func (w *authWiring) copiedBuilder(text string, first builderImports) string {
	s := parseSnippet(methodHeader, text, "")
	if s == nil || len(s.file.Decls) != 1 {
		return text
	}
	fd, isFunc := s.file.Decls[0].(*ast.FuncDecl)
	if !isFunc {
		return text
	}
	s.replace(fd.Name, w.au.Pascal()+"Identity")
	ast.Inspect(fd, func(n ast.Node) bool {
		sel, isSel := n.(*ast.SelectorExpr)
		if !isSel {
			return true
		}
		if id, isIdent := sel.X.(*ast.Ident); isIdent {
			switch id.Name {
			case first.auth:
				s.replace(id, w.au.Name)
			case first.identity:
				s.replace(id, w.au.Name+"identity")
			}
		}

		return true
	})
	doc := fmt.Sprintf("// %[1]sIdentity is the %[2]s auth's identity client, built as %[3]sIdentity builds the\n// %[4]s auth's.", w.au.Pascal(), w.au.Name, w.src.Pascal, w.src.Name)
	if client, at := tenantMaker(fd); at >= 0 && !w.makesTenants() {
		from, to := s.off(client.Args[at].Pos()), s.off(client.Args[at].End())
		switch {
		case at > 0:
			from = s.off(client.Args[at-1].End())
		case len(client.Args) > 1:
			to = s.off(client.Args[1].Pos())
		}
		s.cut(from, to)
		doc = fmt.Sprintf("// %[1]sIdentity is the %[2]s auth's identity client, built as %[3]sIdentity builds the\n// %[4]s auth's but without what makes a tenant: no tenant is made through the %[2]s auth.", w.au.Pascal(), w.au.Name, w.src.Pascal, w.src.Name)
	}
	if fd.Doc != nil {
		s.replace(fd.Doc, doc)

		return s.result()
	}

	return doc + "\n" + s.result()
}

// methodHeader opens the file a method's text is parsed in on its own.
const methodHeader = "package p\n\n"

// parsedMethod is the declaration of the method whose text is given, nil where the text
// is not one function declaration.
func parsedMethod(text string) *ast.FuncDecl {
	return parsedMethodIn(token.NewFileSet(), text)
}

// parsedMethodIn parses the method's text, its doc comment kept, in a file of its own
// that opens with methodHeader, so a position's offset less the header's length is its
// offset in the text.
func parsedMethodIn(fset *token.FileSet, text string) *ast.FuncDecl {
	f, err := parser.ParseFile(fset, "", methodHeader+text, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil || len(f.Decls) != 1 {
		return nil
	}
	fd, isFunc := f.Decls[0].(*ast.FuncDecl)
	if !isFunc {
		return nil
	}

	return fd
}

// makerName is the name of the function that makes the maker of a tenant, as the data
// level qualifies the generated one (app.NewCustomerMaker).
var makerName = regexp.MustCompile(`^New\w+Maker$`)

// tenantMaker finds the argument of the builder's call of NewClient that is the maker of a
// tenant: a call of a function makerName matches, by its bare name or the name a selector
// ends in. It answers the NewClient call and the argument's index, -1 where the builder
// hands none.
func tenantMaker(fd *ast.FuncDecl) (client *ast.CallExpr, at int) {
	at = -1
	if fd.Body == nil {
		return nil, at
	}
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		call, isCall := n.(*ast.CallExpr)
		if !isCall || at >= 0 {
			return at < 0
		}
		if sel, isSel := call.Fun.(*ast.SelectorExpr); !isSel || sel.Sel.Name != "NewClient" {
			return true
		}
		for i, arg := range call.Args {
			if inner, isCall := arg.(*ast.CallExpr); isCall && makerName.MatchString(calledName(inner.Fun)) {
				client, at = call, i

				return false
			}
		}

		return true
	})

	return client, at
}

// calledName is the name a call's function is written by: a bare name, or the name a
// selector ends in.
func calledName(fun ast.Expr) string {
	switch fun := fun.(type) {
	case *ast.Ident:
		return fun.Name
	case *ast.SelectorExpr:
		return fun.Sel.Name
	}

	return ""
}
