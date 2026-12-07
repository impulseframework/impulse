package transition

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/go-playground/errors/v5"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/lines"
)

// The Go half of add outlet under the generated router. The regenerated router's Handlers
// asks the App for more the moment the program declares an outlet: a session outlet's
// session handlers and the pair serving its browser application, a machine outlet's token
// check. An application that did not answer stopped building, and with it every check it
// has, so the command writes the answer where the application has the base's anchors: the
// Configurer and the App, the site's configuration, the test configurers, and the auth
// file. An anchor that is not there is left to the author, and the brief says what to
// write in its place.

// consoleDistAccessor is the accessor the base's configuration serves the console's
// bundle directory through, which an outlet's is copied from.
const consoleDistAccessor = "ConsoleDist"

// pascal is the outlet's name as the generated router's identifiers open with it.
func (o Outlet) pascal() string {
	return strings.ToUpper(o.Name[:1]) + o.Name[1:]
}

// outletFile is the file of the App's package that declares what the generated router
// asks of the App for an outlet. The outlet's name leads, so the Go tool reads no build
// constraint from a name that is an operating system's or an architecture's.
func outletFile(dir, name string) string {
	return path.Join(dir, strings.ToLower(name)+"_outlet.go")
}

// gain takes an edit's result: it records what the edit gained the file where it changed
// it, and what is left to the author where the file has no anchor for it.
func (e *sourceEdit) gain(src []byte, err error, gained, left string) error {
	switch {
	case errors.Is(err, app.ErrNoAnchor):
		e.skipped = append(e.skipped, e.rel+": "+left)

		return nil
	case err != nil:
		return err
	case !bytes.Equal(src, e.src):
		e.gained = append(e.gained, gained)
	}
	e.src = src

	return nil
}

// serve writes what the generated router's Handlers asks of the application for the
// outlet, after go generate wrote the router that asks: the served browser application of
// a session outlet, or the registration and the token check of a machine outlet. Under a
// hand-written router the App is asked nothing, and nothing is written.
func (o Outlet) serve(a *app.App, site *app.Site, auth *app.OutletAuth, ch *Change) error {
	if !site.GeneratedRouter || auth == nil {
		return nil
	}
	if o.Sessions {
		return o.serveBrowserApp(a, site, auth, ch)
	}

	return o.issueTokens(a, site, auth, ch)
}

// serveBrowserApp wires a session outlet's browser application into the Go side: the
// Configurer asks for the bundle's directory and the App serves it under the outlet's
// mount path, a new file declares the three methods the generated Handlers requires, the
// site's configuration reads the directory from the environment, the environment template
// names the variable, and every test configurer answers it.
func (o Outlet) serveBrowserApp(a *app.App, site *app.Site, auth *app.OutletAuth, ch *Change) error {
	pascal, dist := o.pascal(), o.distDir(a, site.Generator)
	rel, src, mode, err := findDeclaringFile(a, configurerType)
	if err != nil {
		return err
	}
	if rel == "" {
		ch.skipf("no file declares a %s interface, so the App does not serve the %s outlet yet: the generated router's Handlers requires %s() returning the %s auth's session handlers (router.%sSession), and %sDeepLink and %sAssets serving the outlet's built bundle from a directory the configuration names (resource.NewBrowserApp(<directory>, %q), with %s as the directory by default)", configurerType, o.Name, pascal, o.Auth, pascal, pascal, pascal, "/"+o.Name, dist)

		return nil
	}
	edit := &sourceEdit{rel: rel, src: src}
	field, err := o.holdBundle(edit)
	if err != nil {
		return err
	}
	if len(edit.gained) > 0 {
		if err := os.WriteFile(a.Abs(rel), edit.src, mode); err != nil {
			return errors.Wrap(err, "os.WriteFile()")
		}
		ch.didf("%s: %s, so the App serves the %s's built bundle under /%s", rel, joinAnd(edit.gained), o.Name, o.Name)
	}
	edit.report(ch)
	if err := o.declareSessionMethods(a, site, auth, edit, field, ch); err != nil {
		return err
	}
	if err := o.readDist(a, dist, ch); err != nil {
		return err
	}
	if err := o.documentDist(a, dist, ch); err != nil {
		return err
	}

	return o.answerDistInHarnesses(a, ch)
}

// distDir is the directory the outlet's built bundle is served from by default: the
// project's output in the workspace the console's project is in, as the console's is.
func (o Outlet) distDir(a *app.App, g *app.Generator) string {
	webDir := "web"
	if target := defaultTarget(g); target != nil {
		if w, ok := a.WebAppFor(target.Dir); ok {
			webDir = w.Dir
		}
	}

	return path.Join(webDir, "dist", o.Name)
}

// distVariable is the environment variable the outlet's bundle directory is read from.
func (o Outlet) distVariable() string {
	return "APP_" + strings.ToUpper(o.Name) + "_DIST"
}

// holdBundle gives the App the outlet's served browser application: the Configurer asks
// the configuration for the bundle's directory, the App carries the resource package's
// served browser app, and New builds it over the directory under the outlet's mount
// path. It returns the App's field.
func (o Outlet) holdBundle(e *sourceEdit) (string, error) {
	pascal, field, mount := o.pascal(), o.Name+"App", "/"+o.Name
	out, err := app.AddInterfaceLine(e.rel, e.src, configurerType, pascal+"Dist() string")
	if err := e.gain(out, err, configurerType+" asks for "+pascal+"Dist()", "no "+configurerType+" interface to ask for "+pascal+"Dist() string on"); err != nil {
		return "", err
	}
	if err := e.apply(app.AddImport(e.rel, e.src, resourceImportPath)); err != nil {
		return "", err
	}
	resource, err := app.ImportName(e.rel, e.src, resourceImportPath)
	if err != nil {
		return "", err
	}
	browserApp := fmt.Sprintf("%s.NewBrowserApp(<the directory>, %q)", resource, mount)
	out, err = app.AddStructField(e.rel, e.src, appType, fmt.Sprintf("// %[1]s serves the %[2]s's built bundle under %[3]s, as the console's is served: the\n// resource package's served browser app holds the deep-link rewrite, the prefix strip,\n// and the two cache classes a service worker needs.\n%[1]s *%[4]s.BrowserApp", field, o.Name, mount, resource))
	if err := e.gain(out, err, appType+" holds "+field, fmt.Sprintf("no %s struct to hold the %s's served browser application in; hold a *%s.BrowserApp built as %s", appType, o.Name, resource, browserApp)); err != nil {
		return "", err
	}
	cfg, err := parameterOfType(e.rel, e.src, appConstructor, configurerType)
	if err != nil {
		return "", err
	}
	left := fmt.Sprintf("%s builds no %s literal from a %s, so the %s field is not set; set it to %s, the directory being the configuration's %sDist()", appConstructor, appType, configurerType, field, browserApp, pascal)
	if cfg == "" {
		e.skipped = append(e.skipped, e.rel+": "+left)

		return field, nil
	}
	out, err = app.AddLiteralElement(e.rel, e.src, appConstructor, appType, fmt.Sprintf("%s: %s.NewBrowserApp(%s.%sDist(), %q)", field, resource, cfg, pascal, mount))
	if err := e.gain(out, err, fmt.Sprintf("%s builds it (%s.NewBrowserApp(%s.%sDist(), %q))", appConstructor, resource, cfg, pascal, mount), left); err != nil {
		return "", err
	}

	return field, nil
}

// declareSessionMethods writes the three methods the generated Handlers requires of the
// App for a session outlet, where the App declares none of the name already: the outlet's
// session handlers, which are the handlers of the auth the outlet binds to, and the pair
// serving its browser application.
func (o Outlet) declareSessionMethods(a *app.App, site *app.Site, auth *app.OutletAuth, e *sourceEdit, field string, ch *Change) error {
	dir, pascal := path.Dir(e.rel), o.pascal()
	methods, err := methodsOfType(a, dir, appType)
	if err != nil {
		return err
	}
	holder, _, err := handlersField(e.rel, e.src, auth.ImportPath)
	if err != nil {
		return err
	}
	file := &appMethods{}
	router, routerPath := routerQualifier(a, site.Generator, dir)
	switch {
	case slices.Contains(methods, pascal):
	case holder == "":
		ch.skipf("%s: %s holds no *%s.Handlers, so %s() is not declared; return the %s auth's session handlers from it (%s%sSession), which the generated router's Handlers requires", e.rel, appType, path.Base(auth.ImportPath), pascal, o.Auth, router, pascal)
	default:
		file.imports = append(file.imports, routerPath...)
		file.declare(pascal+"()", sessionAccessor(pascal, o.Name, o.Auth, holder, router))
	}
	if !slices.Contains(methods, pascal+"DeepLink") {
		file.imports = append(file.imports, "net/http")
		file.declare(pascal+"DeepLink", fmt.Sprintf("\n// %[1]sDeepLink rewrites the %[2]s's Angular routes under /%[2]s/ to its entry document, so\n// a bookmarked frontend route loads the single-page application: a request whose last\n// segment has no extension is served index.html, and a path with an extension is a file\n// or a 404.\nfunc (a *%[4]s) %[1]sDeepLink(next http.Handler) http.Handler {\n\treturn a.%[3]s.DeepLink(next)\n}\n", pascal, o.Name, field, appType))
	}
	if !slices.Contains(methods, pascal+"Assets") {
		file.imports = append(file.imports, "net/http")
		file.declare(pascal+"Assets", fmt.Sprintf("\n// %[1]sAssets serves the %[2]s's built Angular application: a hashed file is immutable for\n// a year, every other file (the entry document, the worker files, the manifest, the\n// icons) is revalidated on each use, which is what the service worker needs under any\n// cache.\nfunc (a *%[4]s) %[1]sAssets() http.HandlerFunc {\n\treturn a.%[3]s.Assets()\n}\n", pascal, o.Name, field, appType))
	}

	return o.writeAppMethods(a, e, file, ch)
}

// sessionAccessor is the App's accessor of a session outlet's handlers as the command
// writes it: the handlers of the auth the outlet binds to, read from the App's field
// that holds them. impulse add outlet writes it for the auth the outlet is laid in with,
// and impulse add auth writes it again for the auth it binds the outlet to.
func sessionAccessor(pascal, outlet, auth, holder, router string) string {
	return fmt.Sprintf("\n// %[1]s returns the %[2]s outlet's session handlers (%[5]s%[1]sSession): the %[3]s auth's,\n// the auth the outlet binds to, whose people sign in under the outlet's prefix.\nfunc (a *%[6]s) %[1]s() %[5]s%[1]sSession {\n\tif a.%[4]s == nil {\n\t\treturn nil\n\t}\n\n\treturn a.%[4]s\n}\n", pascal, outlet, auth, holder, router, appType)
}

// appMethods collects the methods an outlet asks of the App that the App lacks, for the
// file that declares them.
type appMethods struct {
	imports  []string
	body     strings.Builder
	declared []string
}

// declare adds a method to the file, under the name the change reports it by.
func (m *appMethods) declare(name, text string) {
	m.declared = append(m.declared, name)
	m.body.WriteString(text)
}

// routerQualifier is how a file of the App's package names the generated router's types:
// by the router package's name, with the import the file then needs, or by nothing where
// the router is generated into the App's own package.
func routerQualifier(a *app.App, g *app.Generator, dir string) (qualifier string, imports []string) {
	routes := g.RoutesDir()
	if routes == dir {
		return "", nil
	}

	return path.Base(routes) + ".", []string{modulePath(a) + "/" + routes}
}

// writeAppMethods writes the collected methods into the outlet's file of the App's
// package. A file of that name that is there already is left as it is, and the brief names
// the methods the App still lacks.
func (o Outlet) writeAppMethods(a *app.App, e *sourceEdit, m *appMethods, ch *Change) error {
	if len(m.declared) == 0 {
		return nil
	}
	file := outletFile(path.Dir(e.rel), o.Name)
	if exists(a, file) {
		ch.skipf("%s: the file is there already and %s declares no %s, so nothing was written; declare what is missing, which the generated router's Handlers requires for the %s outlet", file, appType, strings.Join(m.declared, ", no "), o.Name)

		return nil
	}
	pkg, err := app.PackageName(e.rel, e.src)
	if err != nil {
		return err
	}
	slices.Sort(m.imports)
	if err := writeGo(a, file, goFile(pkg, slices.Compact(m.imports), m.body.String())); err != nil {
		return err
	}
	ch.didf("%s: %s declares %s, which the generated router's Handlers requires of it for the %s outlet", file, appType, joinAnd(m.declared), o.Name)

	return nil
}

// readDist gives the site's configuration the outlet's bundle directory: a field of the
// site's environment struct, read from the outlet's variable with the project's output
// as its default, and the accessor the Configurer asks for, copied from the console's.
func (o Outlet) readDist(a *app.App, dist string, ch *Change) error {
	pascal, variable := o.pascal(), o.distVariable()
	rel, src, mode, err := findDeclaringFile(a, siteConfigType)
	if err != nil {
		return err
	}
	if rel == "" {
		ch.skipf("no file declares a %s struct, so the configuration does not answer %sDist() yet: return the directory the %s's built bundle is served from, read from %s and %s by default", siteConfigType, pascal, o.Name, variable, dist)

		return nil
	}
	edit := &sourceEdit{rel: rel, src: src}
	field := fmt.Sprintf("// %[1]sDist is the directory holding the %[2]s's built Angular bundle.\n%[1]sDist string `env:\"%[3]s,default=%[4]s\"`", pascal, o.Name, variable, dist)
	leftField := fmt.Sprintf("the site's environment struct is not built as the base builds it (env := &<type>{}), so %s is not read; read the directory the %s's built bundle is served from, %s by default", variable, o.Name, dist)
	if env := localStructOf(rel, src, siteConstructor, "env"); env != "" {
		out, err := app.AddStructField(rel, edit.src, env, field)
		if err := edit.gain(out, err, fmt.Sprintf("%s reads %s (%s by default)", env, variable, dist), leftField); err != nil {
			return err
		}
	} else {
		edit.skipped = append(edit.skipped, rel+": "+leftField)
	}
	declared, err := app.MethodNames(rel, edit.src, siteConfigType)
	if err != nil {
		return err
	}
	if !slices.Contains(declared, pascal+"Dist") {
		start, end, declares := methodRange(rel, edit.src, siteConfigType, consoleDistAccessor)
		switch {
		case declares && !readsField(string(edit.src[start:end]), consoleDistAccessor):
			edit.skipped = append(edit.skipped, fmt.Sprintf("%s: %s() reads no field named %s, so %sDist() was not written as its copy; return the %sDist field, the directory the %s's built bundle is served from", rel, consoleDistAccessor, consoleDistAccessor, pascal, pascal, o.Name))
		default:
			out, err := app.CopyMethod(rel, edit.src, siteConfigType, consoleDistAccessor, func(text string) string {
				return copiedDistAccessor(text, pascal+"Dist", o.Name)
			})
			if err := edit.gain(out, err, fmt.Sprintf("%s answers %sDist()", siteConfigType, pascal), fmt.Sprintf("%s declares no %s() to copy, so %sDist() is not declared; return the directory read from %s, which the app's %s asks for", siteConfigType, consoleDistAccessor, pascal, variable, configurerType)); err != nil {
				return err
			}
		}
	}
	if len(edit.gained) > 0 {
		if err := os.WriteFile(a.Abs(rel), edit.src, mode); err != nil {
			return errors.Wrap(err, "os.WriteFile()")
		}
		ch.didf("%s: %s", rel, joinAnd(edit.gained))
	}
	edit.report(ch)

	return nil
}

// documentDist names the outlet's bundle directory in the environment template, after the
// line that names the console's and written as that line is, or at the end.
func (o Outlet) documentDist(a *app.App, dist string, ch *Change) error {
	variable := o.distVariable()
	if a.EnvTemplate == "" {
		ch.skipf("no environment template (.envrc.template, .env.template, .env.example) to name %s in; the variable is the directory the %s's built bundle is served from, %s by default", variable, o.Name, dist)

		return nil
	}
	data, mode, err := readFile(a, a.EnvTemplate)
	if err != nil {
		return err
	}
	env := lines.ReadEnv(string(data))
	if env.Names(variable) {
		return nil
	}
	last := -1
	var opening string
	for _, l := range env.Lines() {
		if (l.Kind == lines.Assigned || l.Kind == lines.Offered) && bundleVariable(l.Name) {
			last, opening = l.Index, lineOpening(&l)
		}
	}
	if last >= 0 {
		// The new line opens as the last one does, commented out or set.
		env.InsertBefore(last+1, opening+variable+"="+dist+"\n")
	} else {
		env.Append("\n# " + variable + " is the directory the " + o.Name + "'s built bundle is served from.\n# export " + variable + "=" + dist + "\n")
	}
	if err := os.WriteFile(a.Abs(a.EnvTemplate), []byte(env.String()), mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	ch.didf("%s: names %s, the directory the %s's built bundle is served from, with its default %s", a.EnvTemplate, variable, o.Name, dist)

	return nil
}

// bundleVariable reports whether the name is a browser application's bundle directory as
// the base names the console's: APP_, then letters, digits or underscores, then _DIST.
func bundleVariable(name string) bool {
	middle, ok := strings.CutPrefix(name, "APP_")
	if !ok {
		return false
	}
	middle, ok = strings.CutSuffix(middle, "_DIST")
	if !ok || middle == "" {
		return false
	}
	for _, c := range middle {
		if c != '_' && (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
			return false
		}
	}

	return true
}

// lineOpening is what an environment template's line writes before the variable it assigns
// or offers: "# export " or "# " where it is offered, "export " or nothing where it is set.
func lineOpening(l *lines.EnvLine) string {
	opening := ""
	if l.Kind == lines.Offered {
		opening = "# "
	}
	if l.Exported {
		opening += "export "
	}

	return opening
}

// readsField reports whether a method's text reads a field of the name: a selector of it.
func readsField(text, field string) bool {
	s := parseSnippet(methodHeader, text, "")
	if s == nil {
		return false
	}
	found := false
	ast.Inspect(s.file, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == field {
			found = true
		}

		return !found
	})

	return found
}

// copiedDistAccessor is the console's bundle accessor copied for an outlet, on a parse of
// its text: the method's name, and every selector of the console's field, the outlet's; in
// its doc comment, and nowhere else, ConsoleDist is the outlet's accessor and "the
// console's" the outlet's, as the base commit renamed them.
func copiedDistAccessor(text, name, outlet string) string {
	s := parseSnippet(methodHeader, text, "")
	if s == nil || len(s.file.Decls) != 1 {
		return text
	}
	fd, ok := s.file.Decls[0].(*ast.FuncDecl)
	if !ok {
		return text
	}
	s.replace(fd.Name, name)
	if fd.Doc != nil {
		// The doc comment is renamed as the base commit renamed it, in the comment alone.
		doc := s.text[s.off(fd.Doc.Pos()):s.off(fd.Doc.End())]
		s.replace(fd.Doc, strings.NewReplacer(consoleDistAccessor, name, "the console's", "the "+outlet+"'s").Replace(doc))
	}
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == consoleDistAccessor {
			s.replace(sel.Sel, name)
		}

		return true
	})

	return s.result()
}

// answerNoDist writes the accessor into the configurer's file, answering no directory: on
// one line after the configurer's last accessor that answers a bundle's directory
// with none on one line, and at the end of the file, with a doc comment, where it has none.
// The file is read and edited on its syntax tree.
func answerNoDist(h harness, src []byte, accessor string) ([]byte, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, h.file, src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, errors.Wrapf(err, "parser.ParseFile(): %s", h.file)
	}
	at, text := -1, "\n\nfunc ("+h.receiver+") "+accessor+"() string { return \"\" }"
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && answersNoDirectory(fset, fd, h.typeName) {
			at = fset.Position(fd.End()).Offset
		}
	}
	if at < 0 {
		at = fset.Position(f.FileEnd).Offset
		text = "\n\n// " + accessor + " is empty: no suite serves a built bundle.\nfunc (" + h.receiver + ") " + accessor + "() string {\n\treturn \"\"\n}\n"
	}
	var b bytes.Buffer
	b.Write(src[:at])
	b.WriteString(text)
	b.Write(src[at:])
	out, err := format.Source(b.Bytes())
	if err != nil {
		return nil, errors.Wrapf(err, "format.Source(): %s after the edit", h.file)
	}

	return out, nil
}

// answersNoDirectory reports a method of the configurer that answers a bundle's directory
// with none, written on one line: func (c config) ConsoleDist() string { return "" }.
func answersNoDirectory(fset *token.FileSet, fd *ast.FuncDecl, typeName string) bool {
	if fd.Recv == nil || len(fd.Recv.List) != 1 || receiverTypeName(fd.Recv.List[0].Type) != typeName {
		return false
	}
	if !strings.HasSuffix(fd.Name.Name, "Dist") || fd.Name.Name == "Dist" || fd.Type.Params.NumFields() != 0 || fd.Body == nil || len(fd.Body.List) != 1 {
		return false
	}
	results := fd.Type.Results
	if results == nil || len(results.List) != 1 || len(results.List[0].Names) != 0 {
		return false
	}
	if id, ok := results.List[0].Type.(*ast.Ident); !ok || id.Name != "string" {
		return false
	}
	ret, ok := fd.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return false
	}
	lit, ok := ret.Results[0].(*ast.BasicLit)

	return ok && lit.Kind == token.STRING && lit.Value == `""` && fset.Position(fd.Pos()).Line == fset.Position(fd.End()).Line
}

// answerDistInHarnesses gives every test configurer the accessor the Configurer gained,
// answering no directory as it answers the console's, since no suite serves a built
// bundle: beside the configurer's other empty directory where it has one, written as that
// one is.
func (o Outlet) answerDistInHarnesses(a *app.App, ch *Change) error {
	harnesses, err := starterWiring{}.harnessFiles(a)
	if err != nil {
		return err
	}
	accessor := o.pascal() + "Dist"
	var edited []string
	for _, h := range harnesses {
		if slices.Contains(h.methods, accessor) {
			continue
		}
		src, mode, err := readFile(a, h.file)
		if err != nil {
			return err
		}
		out, err := answerNoDist(h, src, accessor)
		if err != nil {
			return err
		}
		if err := os.WriteFile(a.Abs(h.file), out, mode); err != nil {
			return errors.Wrap(err, "os.WriteFile()")
		}
		edited = append(edited, fmt.Sprintf("%s (%s)", h.file, h.typeName))
	}
	if len(edited) > 0 {
		ch.didf("the test configurers answer %s() with no directory, as they answer the console's, since no suite serves a built bundle: %s", accessor, strings.Join(edited, "; "))
	}

	return nil
}

// handlersField names the field of the App struct that holds an auth's handlers, a
// *<auth>.Handlers: Handlers where the App embeds them, as the base's App does, or the
// field's own name. It is empty where the App holds none. embedded says the App embeds
// them, so their methods are the App's own: a field the author named Handlers holds them
// under the same name without that.
func handlersField(rel string, src []byte, authPath string) (name string, embedded bool, err error) {
	local, err := app.ImportName(rel, src, authPath)
	if err != nil || local == "" {
		return "", false, err
	}
	f, err := parser.ParseFile(token.NewFileSet(), rel, src, parser.SkipObjectResolution)
	if err != nil {
		return "", false, errors.Wrap(err, "parser.ParseFile()")
	}
	var found string
	ast.Inspect(f, func(n ast.Node) bool {
		ts, ok := n.(*ast.TypeSpec)
		if !ok || ts.Name.Name != appType {
			return found == ""
		}
		st, ok := ts.Type.(*ast.StructType)
		if !ok {
			return false
		}
		for _, field := range st.Fields.List {
			star, ok := field.Type.(*ast.StarExpr)
			if !ok {
				continue
			}
			sel, ok := star.X.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Handlers" {
				continue
			}
			if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != local {
				continue
			}
			found, embedded = "Handlers", true
			if len(field.Names) > 0 {
				found, embedded = field.Names[0].Name, false
			}

			break
		}

		return false
	})

	return found, embedded, nil
}

// parameterOfType names the parameter of the function that has the type, itself or
// through a pointer. It is empty where the function takes none or does not name it.
func parameterOfType(rel string, src []byte, funcName, typeName string) (string, error) {
	f, err := parser.ParseFile(token.NewFileSet(), rel, src, parser.SkipObjectResolution)
	if err != nil {
		return "", errors.Wrap(err, "parser.ParseFile()")
	}
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Recv != nil || fd.Name.Name != funcName {
			continue
		}
		for _, p := range fd.Type.Params.List {
			if receiverTypeName(p.Type) == typeName && len(p.Names) > 0 {
				return p.Names[0].Name, nil
			}
		}
	}

	return "", nil
}

// issueTokens wires a machine outlet into the application: the auth whose tokens the
// outlet carries registers it on its Auth and passes the device page to it, in its
// generated opening, from the outlet's Tokens declaration, once go generate has run;
// every construction of the auth's settings sets that page, the console mounts it, and a
// new file of the App's package declares the token check the generated Handlers
// requires. The auth's package is left as it is; an auth that opens itself is told what
// to write by hand.
func (o Outlet) issueTokens(a *app.App, site *app.Site, auth *app.OutletAuth, ch *Change) error {
	pkg, file := authFileAt(a, auth.ImportPath)
	if file == "" {
		ch.skipf("no file of the %s auth constructs its Auth (session.NewAuth), so the %s outlet is not registered on it: register it once, before the first request (session.RegisterMachineOutlet over the Auth, under the outlet's name %q), pass the device page to the construction (session.WithDeviceVerificationURL), and return the registered outlet from the App's %s(), which the generated router's Handlers requires", o.Auth, o.Name, o.Name, o.pascal())

		return nil
	}
	if opening := authOpening(a, pkg); opening == "" {
		ch.skipf("%s: New opens the %s auth itself (it calls no generated opening, <name>identity.Open), so the %s outlet is not registered on it: register it once, before the first request (session.RegisterMachineOutlet over the Auth, under the outlet's name %q), give its Settings a DevicePage and pass it to the Auth's construction (session.WithDeviceVerificationURL), and return the registered outlet from a %sTokens() method of its handlers", file, o.Auth, o.Name, o.Name, o.pascal())
	} else {
		ch.didf("%s: the %s auth's package is left as it is: its generated opening (%s.Open) registers the %s outlet on the Auth, passes the auth's DevicePage as the device verification path, and answers the outlet's token check from %sTokens(), from the outlet's Tokens declaration, once go generate has run", file, o.Auth, path.Base(opening), o.Name, o.pascal())
	}
	if err := o.nameDevicePage(a, site, pkg, ch); err != nil {
		return err
	}
	if err := o.mountDevicePage(a, site, pkg, ch); err != nil {
		return err
	}

	return o.declareTokenCheck(a, site, auth, ch)
}

// authOpening is the import path of the generated identity package whose Open the auth
// package's New calls, empty for an auth that opens itself.
func authOpening(a *app.App, pkg *app.AuthPackage) string {
	for j := range a.Auths {
		if path.Dir(a.Auths[j].File) == pkg.Dir {
			return a.Auths[j].Opening
		}
	}

	return ""
}

// authFileAt finds the auth package at an import path and the file that constructs its
// Auth, which is empty where the scan read none.
func authFileAt(a *app.App, importPath string) (pkg *app.AuthPackage, file string) {
	for i := range a.AuthPackages {
		if a.AuthPackages[i].Path != importPath {
			continue
		}
		pkg = &a.AuthPackages[i]
		for j := range a.Auths {
			if path.Dir(a.Auths[j].File) == pkg.Dir {
				return pkg, a.Auths[j].File
			}
		}

		return pkg, ""
	}

	return nil, ""
}

// nameDevicePage sets the device page in every construction of the auth's settings the
// application's own Go makes, the data level's and a test harness's alike: New passes the
// page to the Auth's construction, which refuses an empty one, so a construction left
// without it would stop the server and every suite that builds the auth.
func (o Outlet) nameDevicePage(a *app.App, site *app.Site, pkg *app.AuthPackage, ch *Change) error {
	page := devicePage(site, pkg.Path)
	if page == "" {
		ch.skipf("no outlet that binds to the %s auth serves a browser application, so no construction of %s.Settings names the device page: set DevicePage to the page where a signed-in person approves a command-line client, a path of the application (New refuses an empty one)", o.Auth, pkg.Name)

		return nil
	}
	element := fmt.Sprintf("DevicePage: %q", page)
	var set []string
	err := walkOwnSources(a, func(root *os.Root, rel string, mode fs.FileMode, isGo, _ bool) error {
		if !isGo {
			return nil
		}
		file := filepath.FromSlash(rel)
		src, err := root.ReadFile(file)
		if err != nil {
			return errors.Wrap(err, "os.Root.ReadFile()")
		}
		if !bytes.Contains(src, []byte(pkg.Path)) {
			return nil
		}
		local, err := app.ImportName(rel, src, pkg.Path)
		if err != nil || local == "" {
			return err
		}
		out, err := app.AddLiteralElementToEachOfType(rel, src, local+".Settings", element)
		switch {
		case errors.Is(err, app.ErrNoAnchor):
			return nil
		case err != nil:
			return err
		case bytes.Equal(out, src):
			return nil
		}
		if err := root.WriteFile(file, out, mode); err != nil {
			return errors.Wrap(err, "os.Root.WriteFile()")
		}
		set = append(set, rel)

		return nil
	})
	if err != nil {
		return err
	}
	if len(set) == 0 {
		ch.skipf("no file builds a %s.Settings literal, so the device page is not set: set DevicePage to %q where the auth's settings are built, the tests' included (New refuses an empty one)", pkg.Name, page)

		return nil
	}
	ch.didf("%s: every %s.Settings names the device page, DevicePage: %q, the page of the console where a signed-in person approves a command-line client", strings.Join(set, ", "), pkg.Name, page)

	return nil
}

// declareTokenCheck writes the method the generated Handlers requires of the App for a
// machine outlet, where the App declares none of the name already: the token check of the
// outlet the auth registered, read from the auth's handlers the App holds.
func (o Outlet) declareTokenCheck(a *app.App, site *app.Site, auth *app.OutletAuth, ch *Change) error {
	pascal := o.pascal()
	required := fmt.Sprintf("the generated router's Handlers requires %[1]s() returning the outlet's token check (%[1]sTokens), which the %[2]s auth's handlers return from %[1]sTokens()", pascal, o.Auth)
	rel, src, _, err := findDeclaringFile(a, appType)
	if err != nil {
		return err
	}
	if rel == "" {
		ch.skipf("no file declares an %s struct, so the %s outlet's token check is not declared on it: %s", appType, o.Name, required)

		return nil
	}
	dir := path.Dir(rel)
	methods, err := methodsOfType(a, dir, appType)
	if err != nil {
		return err
	}
	if slices.Contains(methods, pascal) {
		return nil
	}
	holder, embedded, err := handlersField(rel, src, auth.ImportPath)
	if err != nil {
		return err
	}
	if holder == "" {
		ch.skipf("%s: %s holds no *%s.Handlers, so %s() is not declared: %s", rel, appType, path.Base(auth.ImportPath), pascal, required)

		return nil
	}
	// Handlers the App embeds give it the token check as a method of its own, which is how
	// the base's reference reads it and what the application's lint asks for (a selector
	// through the embedded field is refused); a field with a name is read through the name.
	tokens := "a." + holder + "." + pascal + "Tokens()"
	if embedded {
		tokens = "a." + pascal + "Tokens()"
	}
	router, routerPath := routerQualifier(a, site.Generator, dir)
	file := &appMethods{imports: routerPath}
	file.declare(pascal+"()", fmt.Sprintf("\n// %[1]s returns the %[2]s outlet's token check (%[5]s%[1]sTokens): the machine outlet the\n// %[3]s auth registered under the outlet's name, whose check requires \"Authorization: Bearer\n// <token>\", answers a request without one with the challenge naming the outlet, and binds\n// the request to the person the token acts for, the way the session middleware binds a\n// browser request to its user, so the handlers behind it run the same fail-closed\n// permission checks. A person signed in through the %[3]s auth issues an application token\n// for the outlet, or approves a command-line client's device authorization; the token\n// holds that person's roles. There is no configured key: the application issues every\n// token.\nfunc (a *%[6]s) %[1]s() %[5]s%[1]sTokens {\n\tif a.%[4]s == nil {\n\t\treturn nil\n\t}\n\n\treturn %[7]s\n}\n", pascal, o.Name, o.Auth, holder, router, appType, tokens))

	return o.writeAppMethods(a, &sourceEdit{rel: rel, src: src}, file, ch)
}
