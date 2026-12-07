package check

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/impulseframework/impulse/app"
)

// authsWired verifies that every auth package is wired through the application: the data
// level constructs it, the package itself hands its embedded role file to its own
// permission engine under its own name (access.WithDefaultRoles(Roles(), Name) among the
// options of access.New), and a surface binds to it, either an outlet declaring it
// (Auth, under the generated router) with the sign-in methods the package registers, or
// a hand-written surface taking its type, so a population the application declares can
// sign in somewhere and holds roles. A package that hands its role file over declares its
// Name as a constant written out as a string, equal to its directory's name, since a role
// file handed over under another auth's name is held to that auth's subject sets.
// session-tables holds each Auth to its tables; this holds each auth to the application
// around it.
type authsWired struct{}

// authsWiredName is the check's name.
const authsWiredName = "auths-wired"

func (authsWired) Name() string { return authsWiredName }

func (authsWired) Describe() string {
	return "every auth package is constructed by the data level, embeds its role file and hands it to its own permission engine in the package itself, under its own name (access.WithDefaultRoles(Roles(), Name) among the options of access.New), and is bound by a surface (an outlet's Auth declaration naming the methods the package registers, or a hand-written surface taking its type); no two auths share a session, XSRF or trusted-device cookie; an auth with a directory-run method has no role writers in the application; and a role file handed to the engine is validated by a test (WARN)"
}

// The identifiers an auth package exports that the wiring is read from.
const (
	authNew   = "New"
	authRoles = "Roles"
	authName  = "Name"
	authType  = "Auth"
)

func (c authsWired) Run(_ context.Context, env *Env) Result {
	a := env.App
	if len(a.AuthPackages) == 0 {
		if len(a.Auths) == 0 {
			return skip(c.Name(), "no session Auth is constructed")
		}

		return warn(c.Name(), "no auth package: the Auths are constructed outside pkg/auth/<name> packages, so the auths cannot be told apart", authFiles(a)...)
	}

	profile := a.Profile()
	var details, warnings, summaries []string
	for i := range a.AuthPackages {
		p := &a.AuthPackages[i]
		found, warned := c.packageFindings(a, profile, p)
		details = append(details, found...)
		warnings = append(warnings, warned...)
		summaries = append(summaries, p.Name)
	}
	details = append(details, unknownAuthBindings(a, profile)...)
	details = append(details, rolesOfNoAuthPackage(a)...)
	details = append(details, cookieCollisions(a.Auths)...)
	if len(details) > 0 {
		return fail(c.Name(), fmt.Sprintf("%d auth wiring problem(s)", len(details)), append(details, warnings...)...)
	}
	wired := fmt.Sprintf("%d auth(s) constructed, roles handed to the engine, and bound: %s", len(summaries), strings.Join(summaries, ", "))
	if len(warnings) > 0 {
		return warn(c.Name(), fmt.Sprintf("%s; %d role file(s) without a validation test", wired, len(warnings)), warnings...)
	}

	return pass(c.Name(), wired)
}

// packageFindings checks one auth against the application: the findings that fail the
// check, and the warnings that do not (a role file in the engine that no test validates).
func (authsWired) packageFindings(a *app.App, profile app.Profile, p *app.AuthPackage) (details, warnings []string) {
	if len(p.References(authNew, isTestFile)) == 0 {
		details = append(details, fmt.Sprintf("%s: nothing outside tests calls %s.New; the %s auth is never constructed", p.Dir, p.Name, p.Name))
	}

	exported, embedded := rolesExport(a, p)
	switch {
	case !exported:
		details = append(details, fmt.Sprintf("%s: the package exports no %s(); the %s auth's role file reaches the permission engine as %s.%s() handed to access.WithDefaultRoles", p.Dir, authRoles, p.Name, p.Name, authRoles))
	case !embedded:
		details = append(details, fmt.Sprintf("%s: no //go:embed %s directive in the package; the %s auth's role file does not travel with the release", p.Dir, app.RolesFileName, p.Name))
	case len(defaultRolesOf(a, p)) == 0:
		details = append(details, fmt.Sprintf("%s: nothing outside tests hands %s.%s() to access.WithDefaultRoles; the %s auth's default roles never reach its permission engine", p.Dir, p.Name, authRoles, p.Name))
	case !validated(a, p):
		warnings = append(warnings, fmt.Sprintf("%s: no test validates the %s auth's role file (access.ValidateRoles over the collection, parsing %s.%s()), so a warning the deploy prints is accepted nowhere in code; add the %s row to %s with its expected warnings empty", p.Dir, p.Name, p.Name, authRoles, p.Name, ValidationTestFile(a)))
	}
	details = append(details, rolesUnderAnotherName(a, p)...)
	if len(defaultRolesOf(a, p)) > 0 {
		switch name, written := nameConstant(a, p); {
		case !written:
			details = append(details, fmt.Sprintf("%s: the package declares no constant %s written out as a string; it is the name the %s auth's role file is handed over under, and impulse check reads it where it is declared, so declare it: const %s = %q", p.Dir, authName, p.Name, authName, p.Name))
		case name != p.Name:
			details = append(details, fmt.Sprintf("%s: the package's %s is %q, and the package is the %s auth; a role file handed over under another auth's name is held to that auth's subject sets, so write %s = %q, the directory's name, which generation knows the auth by, or rename the directory", p.Dir, authName, name, p.Name, authName, p.Name))
		}
	}
	if rolesFile := rolesFileOf(p); exported {
		if _, err := os.Stat(a.Abs(rolesFile)); err != nil {
			details = append(details, fmt.Sprintf("%s: %s does not exist; the %s auth embeds its role file from there", p.Dir, rolesFile, p.Name))
		}
	}

	bound := p.References(authType, func(file string) bool {
		return isTestFile(file) || isDataLevel(file) || strings.HasPrefix(file, "cmd/")
	})
	declared := outletBindings(profile, p.Path)
	if len(bound) == 0 && len(declared) == 0 {
		details = append(details, fmt.Sprintf("%s: no outlet declares Auth(%q, ...) and no surface takes *%s.Auth; nothing binds to the %s auth, so its people can sign in nowhere", p.Dir, p.Path, p.Name, p.Name))
	}
	if auth := authOf(a, p); auth != nil {
		for i := range declared {
			details = append(details, methodMismatches(&declared[i], p, auth)...)
		}
		for j := range auth.Methods {
			m := &auth.Methods[j]
			if m.Authority != app.AuthorityDirectory {
				continue
			}
			details = append(details, directoryWriters(a, p, m)...)
			details = append(details, standsAlone(p, auth, m)...)
		}
	}

	return details, warnings
}

// validated reports whether a test calls access.ValidateRoles while parsing the auth
// package's Roles(): the roles validation test with the auth's row.
func validated(a *app.App, p *app.AuthPackage) bool {
	for i := range a.RoleValidations {
		if slices.Contains(a.RoleValidations[i].RolesPackages, p.Path) {
			return true
		}
	}

	return false
}

// skeletonValidationTest is where the skeletons keep the roles validation test.
const skeletonValidationTest = "pkg/deploy/deploy_test.go"

// ValidationTestFile is where the roles validation test lives: beside a library file of
// the application's that calls CheckPolicy on the engine, named after its package, or the
// skeletons' file in pkg/deploy, which declares the auths whose roles the library's migrate
// command checks, when none does or only a main package does.
func ValidationTestFile(a *app.App) string {
	for _, c := range a.PolicyChecks {
		dir := path.Dir(c.File)
		if slices.Contains(a.MainPackages, dir) {
			continue
		}

		return path.Join(dir, path.Base(dir)+"_test.go")
	}

	return skeletonValidationTest
}

// defaultRolesOf lists the access.WithDefaultRoles calls handing the auth package's
// Roles() to the engine.
func defaultRolesOf(a *app.App, p *app.AuthPackage) []app.DefaultRoles {
	var calls []app.DefaultRoles
	for _, d := range a.DefaultRoles {
		if d.RolesPackage == p.Path {
			calls = append(calls, d)
		}
	}

	return calls
}

// rolesUnderAnotherName lists the access.WithDefaultRoles calls that hand the auth
// package's Roles() over anywhere but in the package itself, among the options of the
// access.New call that opens its engine, under the package's own Name: one finding a
// call, the first that applies. Where the call is written is judged first
// (rolesHandedElsewhere), and then the name. The engine holds a role file to the auth it
// is handed over for (a grant may read that auth's subject sets alone), and another
// auth's name is one it knows, so nothing at run time can tell the file was handed over
// under the wrong one. A name written some other way (a literal, a variable, a call) is
// tied to no package, so nothing here can tell whose it is, and the own Name is the one
// way to hand the file over: a call under it passes, one under another package's Name
// fails with that package named, and one under anything else fails with the argument
// quoted as the source writes it.
func rolesUnderAnotherName(a *app.App, p *app.AuthPackage) []string {
	var details []string
	for _, d := range defaultRolesOf(a, p) {
		if finding, ok := rolesHandedElsewhere(p, &d); ok {
			details = append(details, finding)

			continue
		}
		switch d.NamePackage {
		case p.Path:
			continue
		case "":
			details = append(details, fmt.Sprintf("%s: %s:%d hands %s() to access.WithDefaultRoles under %s, and impulse check takes only the package's own %s there; a role file is held to the auth it is handed over for, so hand the %s auth's file over under its own name: access.WithDefaultRoles(%s(), %s)",
				p.Dir, d.File, d.Line, authRoles, d.NameText, authName, p.Name, authRoles, authName))
		default:
			details = append(details, fmt.Sprintf("%s: %s:%d hands %s() to access.WithDefaultRoles under %s.%s; a role file is held to the auth it is handed over for, so hand the %s auth's file over under its own name: access.WithDefaultRoles(%s(), %s)",
				p.Dir, d.File, d.Line, authRoles, path.Base(d.NamePackage), authName, p.Name, authRoles, authName))
		}
	}

	return details
}

// rolesHandedElsewhere is the finding for a call handing the auth package's Roles() over
// where nothing ties the file to the engine the package opens, or false for one written
// in the package itself among the options of an access.New call. An engine holds the
// roles of one auth, and the auth's own package opens it: a hand-over written in another
// package (the data level, another auth's package) can give the file to any engine, one
// outside an access.New call goes wherever the option is passed on, and a Name the
// function declares for itself hides the package's, whatever it holds.
func rolesHandedElsewhere(p *app.AuthPackage, d *app.DefaultRoles) (string, bool) {
	switch {
	case path.Dir(d.File) != p.Dir:
		return fmt.Sprintf("%s: %s:%d hands %s.%s() to access.WithDefaultRoles outside the %s auth's own package, where nothing ties the call to the engine it opens; an auth's role file is handed over in the auth's own package, among the options of the access.New call that opens its engine, so no other auth's engine can be given it: write access.WithDefaultRoles(%s(), %s) there and take this call out",
			p.Dir, d.File, d.Line, p.Name, authRoles, p.Name, authRoles, authName), true
	case !d.InEngine:
		return fmt.Sprintf("%s: %s:%d hands %s() to access.WithDefaultRoles outside an access.New call, so impulse check cannot tell which engine is given the %s auth's role file; write the option among the arguments of the access.New call that opens the auth's engine: access.New(store, collection, access.WithDefaultRoles(%s(), %s))",
			p.Dir, d.File, d.Line, authRoles, p.Name, authRoles, authName), true
	case d.NamePackage == "" && d.NameText == authName:
		return fmt.Sprintf("%s: %s:%d hands %s() to access.WithDefaultRoles under a %s the function declares for itself, which hides the package's own; rename the function's, and hand the %s auth's file over under the package's: access.WithDefaultRoles(%s(), %s)",
			p.Dir, d.File, d.Line, authRoles, authName, p.Name, authRoles, authName), true
	default:
		return "", false
	}
}

// rolesOfNoAuthPackage lists the access.WithDefaultRoles calls outside tests that hand the
// engine a role file other than an auth package's own Roles() call: a variable, a
// parameter, a field, another call, a Roles the function declares for itself, or the
// Roles() of a package that is no auth package. The engine holds a role file to the auth
// it is handed over for, and nothing at run time can tell whose file such an argument
// holds, so nothing here can tell either: the auth package's own Roles() is the one way
// to hand its file over, and rolesUnderAnotherName judges where such a call is written
// and the name it hands the file over under.
func rolesOfNoAuthPackage(a *app.App) []string {
	auths := make(map[string]bool, len(a.AuthPackages))
	for i := range a.AuthPackages {
		auths[a.AuthPackages[i].Path] = true
	}
	var details []string
	for _, d := range a.DefaultRoles {
		if auths[d.RolesPackage] {
			continue
		}
		details = append(details, fmt.Sprintf("%s:%d hands access.WithDefaultRoles a role file that is not an auth package's own %s() call, so impulse check cannot tell whose roles it holds; a role file is held to the auth it is handed over for, so hand each auth's file over in the auth's own package, as the package gives it and under its own name: access.WithDefaultRoles(%s(), %s)",
			d.File, d.Line, authRoles, authRoles, authName))
	}

	return details
}

// rolesFileOf is the auth package's role file, root-relative: the file beside its source
// that Roles() embeds.
func rolesFileOf(p *app.AuthPackage) string {
	return path.Join(p.Dir, app.RolesFileName)
}

// rolesExport reads the auth package's source for the two halves of its role file: a
// package-level Roles() function, and a //go:embed directive naming the file.
func rolesExport(a *app.App, p *app.AuthPackage) (exported, embedded bool) {
	entries, err := os.ReadDir(a.Abs(p.Dir))
	if err != nil {
		return false, false
	}
	for _, e := range entries {
		if e.IsDir() || !app.GoToolReads(e.Name()) || isTestFile(e.Name()) {
			continue
		}
		rel := path.Join(p.Dir, e.Name())
		src, err := os.ReadFile(a.Abs(rel))
		if err != nil {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), rel, src, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			continue
		}
		for _, decl := range f.Decls {
			if fd, ok := decl.(*ast.FuncDecl); ok && fd.Recv == nil && fd.Name.Name == authRoles {
				exported = true
			}
		}
		for _, group := range f.Comments {
			for _, c := range group.List {
				if strings.TrimSpace(c.Text) == "//go:embed "+app.RolesFileName {
					embedded = true
				}
			}
		}
	}

	return exported, embedded
}

// nameConstant reads the auth package's source for its Name: the string a top-level const
// declaration writes out for it, and whether one does. A Name declared any other way (a
// var, a sum, another constant, a call, or no Name at all) is not written out, and the
// name the role file is handed over under cannot be read from it.
func nameConstant(a *app.App, p *app.AuthPackage) (name string, written bool) {
	entries, err := os.ReadDir(a.Abs(p.Dir))
	if err != nil {
		return "", false
	}
	for _, e := range entries {
		if e.IsDir() || !app.GoToolReads(e.Name()) || isTestFile(e.Name()) {
			continue
		}
		rel := path.Join(p.Dir, e.Name())
		src, err := os.ReadFile(a.Abs(rel))
		if err != nil {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), rel, src, parser.SkipObjectResolution)
		if err != nil {
			continue
		}
		if value, found := declaredName(f); found {
			return stringLiteral(value)
		}
	}

	return "", false
}

// declaredName finds the top-level declaration of Name in the file: the value a const
// declaration gives it (nil when it gives none, or when Name is a var), and whether the
// file declares it.
func declaredName(f *ast.File) (value ast.Expr, found bool) {
	for _, decl := range f.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || (gen.Tok != token.CONST && gen.Tok != token.VAR) {
			continue
		}
		for _, spec := range gen.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, n := range vs.Names {
				if n.Name != authName {
					continue
				}
				if gen.Tok == token.CONST && i < len(vs.Values) {
					return vs.Values[i], true
				}

				return nil, true
			}
		}
	}

	return nil, false
}

// stringLiteral is the string a single string literal writes out, and whether value is one.
func stringLiteral(value ast.Expr) (string, bool) {
	lit, ok := value.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(lit.Value)
	if err != nil {
		return "", false
	}

	return s, true
}

// The session library's cookie names when a construction leaves them unset: the trusted
// device cookie is named after the session cookie (<name>-trusted), auth-trusted where
// the session cookie is unnamed too.
const (
	defaultSessionCookie      = "auth"
	defaultXSRFCookie         = "XSRF-TOKEN"
	trustedDeviceCookieSuffix = "-trusted"
)

// cookieCollisions finds two auth packages issuing the same cookie: the session cookie or
// the XSRF token cookie. The browser holds one cookie of a name per host, so a login to
// one auth then overwrites the other's, and a name left unset is the library default,
// which every other unset auth shares. A construction that forwards its callers' options
// is not judged, since its names are not visible.
func cookieCollisions(auths []app.Auth) []string {
	type cookie struct{ kind, name string }
	holders := map[cookie][]string{}
	for i := range auths {
		auth := &auths[i]
		if app.AuthPackageName(auth.File) == "" || auth.OptionsForwarded {
			continue
		}
		pkg := path.Dir(auth.File)
		session, xsrf, trusted := auth.CookieName, auth.XSRFCookieName, auth.TrustedDeviceCookieName
		if session == "" {
			session = defaultSessionCookie
		}
		if xsrf == "" {
			xsrf = defaultXSRFCookie
		}
		if trusted == "" {
			trusted = session + trustedDeviceCookieSuffix
		}
		for _, c := range []cookie{{"session", session}, {"xsrf", xsrf}, {"trusted", trusted}} {
			if !slices.Contains(holders[c], pkg) {
				holders[c] = append(holders[c], pkg)
			}
		}
	}

	var details []string
	for c, pkgs := range holders {
		if len(pkgs) < 2 {
			continue
		}
		sort.Strings(pkgs)
		switch c.kind {
		case "session":
			details = append(details, fmt.Sprintf("%s: both ride their sessions in the cookie %s, so a login to one ends the other's session in the browser; name each auth's cookie (session.WithCookieName)", strings.Join(pkgs, ", "), c.name))
		case "trusted":
			details = append(details, fmt.Sprintf("%s: both remember a browser in the cookie %s, so a browser one auth remembers after a sign-in code forgets the other's remembered browsers; name each auth's cookie (session.WithTrustedDeviceCookieName, the skeletons' <name>-trusted)", strings.Join(pkgs, ", "), c.name))
		default:
			details = append(details, fmt.Sprintf("%s: both issue their XSRF token in the cookie %s, so a login to one overwrites the other's token in the browser; name each auth's cookie (session.WithXSRFCookieName) and the same name in the web app that binds to it (withXsrfConfiguration)", strings.Join(pkgs, ", "), c.name))
		}
	}
	sort.Strings(details)

	return details
}

// outletBindings lists the outlets whose Auth declaration names the package.
func outletBindings(profile app.Profile, importPath string) []app.Outlet {
	var outlets []app.Outlet
	for i := range profile.Sites {
		all := profile.Sites[i].AllOutlets()
		for j := range all {
			o := &all[j]
			if o.Auth != nil && o.Auth.ImportPath == importPath {
				outlets = append(outlets, *o)
			}
		}
	}

	return outlets
}

// unknownAuthBindings finds outlets bound by Auth to a package that is not one of the
// application's auth packages: the generated router would compile against a package
// exporting no session handlers the App can hand it.
func unknownAuthBindings(a *app.App, profile app.Profile) []string {
	known := map[string]bool{}
	for i := range a.AuthPackages {
		known[a.AuthPackages[i].Path] = true
	}
	var details []string
	for i := range profile.Sites {
		all := profile.Sites[i].AllOutlets()
		for j := range all {
			o := &all[j]
			if o.Auth != nil && !known[o.Auth.ImportPath] {
				details = append(details, fmt.Sprintf("%s: outlet %s binds to Auth(%q, ...), which is not one of the application's auth packages (%s)", o.Pos, o.Name, o.Auth.ImportPath, strings.Join(slices.Sorted(maps.Keys(known)), ", ")))
			}
		}
	}

	return details
}

// authOf returns the Auth the package constructs, or nil when it constructs none the scan
// reads.
func authOf(a *app.App, p *app.AuthPackage) *app.Auth {
	for i := range a.Auths {
		if path.Dir(a.Auths[i].File) == p.Dir {
			return &a.Auths[i]
		}
	}

	return nil
}

// genericMethodNote says how the two registrations of the generic OpenID Connect method
// are told apart, for a finding that takes one for the other: both call oidc.SignIn, and
// the scan reads the configuration (app.MethodOIDC, app.MethodPersona).
func genericMethodNote(declared, registered string) string {
	generic := func(kind string) bool { return kind == app.MethodOIDC || kind == app.MethodPersona }
	if !generic(declared) || !generic(registered) {
		return ""
	}

	return " (both register with oidc.SignIn: a configuration that sets ClientSecret is an organization's identity provider, generation.OIDCMethod, and one that sets none is the persona method, generation.PersonaMethod)"
}

// methodMismatches compares an outlet's declared methods with the methods the package
// registers: a declaration the package does not register would mount routes to handlers
// the App cannot supply, and a registration the outlet does not declare has routes
// nowhere. The two must agree in name and method, and in the options the generated
// management reads from the declaration: for the password method, a declaration chaining
// .UsernameIsEmail() has the management derive the address from the username, which the
// registration does only with session.UsernameIsEmail(); for a directory method, a declaration chaining .SyncsRoles()
// has the management leave the person's roles to the directory, which is right only
// where the registration's RoleSync writes them.
func methodMismatches(o *app.Outlet, p *app.AuthPackage, auth *app.Auth) []string {
	var details []string
	registered := map[string]*app.Method{}
	for i := range auth.Methods {
		registered[auth.Methods[i].Name] = &auth.Methods[i]
	}
	declared := map[string]bool{}
	for i := range o.Auth.Methods {
		m := &o.Auth.Methods[i]
		declared[m.Name] = true
		reg, ok := registered[m.Name]
		switch {
		case !ok:
			details = append(details, fmt.Sprintf("%s: outlet %s declares the %s method %s on the %s auth, but %s registers no such method; the generated router would mount routes to handlers the App cannot supply (register it, or drop the declaration)", o.Pos, o.Name, m.Kind, m.Name, p.Name, p.Dir))
		case reg.Kind != m.Kind:
			details = append(details, fmt.Sprintf("%s: outlet %s declares %s as a %s method on the %s auth, but %s registers it as %s; the generated router would mount the wrong routes%s", o.Pos, o.Name, m.Name, m.Kind, p.Name, p.Dir, reg.Kind, genericMethodNote(m.Kind, reg.Kind)))
		case m.Kind == app.MethodPassword:
			details = append(details, passwordMismatches(o, p, m, reg)...)
		default:
			details = append(details, roleSyncMismatches(o, p, m, reg)...)
		}
	}
	for i := range auth.Methods {
		m := &auth.Methods[i]
		if !declared[m.Name] {
			details = append(details, fmt.Sprintf("%s:%d: the %s auth registers the %s method %s, but outlet %s (%s) does not declare it, so its login route is mounted nowhere; declare generation.%s on the outlet's Auth option", m.File, m.Line, p.Name, m.Kind, m.Name, o.Name, o.Pos, strings.TrimPrefix(app.MethodDeclaration(m.Kind, m.Name, ""), "generation.")))
		}
	}

	return details
}

// passwordMismatches compares the password method's declaration with its registration:
// the username as the address is said in both places or neither.
func passwordMismatches(o *app.Outlet, p *app.AuthPackage, declared *app.AuthMethodArg, registered *app.Method) []string {
	var details []string
	switch {
	case declared.UsernameIsEmail && !registered.UsernameIsEmail:
		details = append(details, fmt.Sprintf("%s: outlet %s declares the password method with .UsernameIsEmail() on the %s auth, but %s:%d registers it without session.UsernameIsEmail(); the generated management would derive the address from a username the method does not hold to one (register it with the option, or drop .UsernameIsEmail())", o.Pos, o.Name, p.Name, registered.File, registered.Line))
	case !declared.UsernameIsEmail && registered.UsernameIsEmail:
		details = append(details, fmt.Sprintf("%s:%d: the %s auth registers the password method with session.UsernameIsEmail(), but outlet %s (%s) does not declare .UsernameIsEmail(), so the generated management would hold an address apart from the username that is the address; chain .UsernameIsEmail() on the declaration", registered.File, registered.Line, p.Name, o.Name, o.Pos))
	}

	return details
}

// roleSyncMismatches compares a directory method's declaration with its registration:
// the directory writing the person's roles is said in both places or neither. The
// declaration's .SyncsRoles() has the generated management show the roles the
// registration's RoleSync writes as the directory's and never write them; without it the
// management offers them as roles an administrator may remove, which the directory puts
// back at the next sign-in. A registration whose RoleSync the scan does not read is
// not compared.
func roleSyncMismatches(o *app.Outlet, p *app.AuthPackage, declared *app.AuthMethodArg, registered *app.Method) []string {
	switch {
	case declared.SyncsRoles && registered.Authority == app.AuthorityApplication:
		return []string{fmt.Sprintf("%s: outlet %s declares the %s method %s with .SyncsRoles() on the %s auth, but %s:%d registers it with DisableRoleSync; the generated management would leave these people's roles to a directory that writes none (register it with RoleSync, or drop .SyncsRoles())", o.Pos, o.Name, declared.Kind, declared.Name, p.Name, registered.File, registered.Line)}
	case !declared.SyncsRoles && registered.Authority == app.AuthorityDirectory:
		return []string{fmt.Sprintf("%s:%d: the %s auth registers the %s method %s with RoleSync, but outlet %s (%s) does not declare .SyncsRoles(), so the generated management would offer the roles the directory writes as roles an administrator may remove, which the directory puts back at the next sign-in; chain .SyncsRoles() on the declaration", registered.File, registered.Line, p.Name, registered.Kind, registered.Name, o.Name, o.Pos)}
	default:
		return nil
	}
}

// RoleSyncUndeclared is a directory method registered with RoleSync whose declaration on
// an outlet's Auth option does not chain .SyncsRoles().
type RoleSyncUndeclared struct {
	// Outlet is the outlet declaring the method without the flag.
	Outlet *app.Outlet
	// Package is the auth package registering the method.
	Package *app.AuthPackage
	// Method is the registration, with the file and line of its register call.
	Method *app.Method
}

// RoleSyncUndeclaredMethods lists, outlet by outlet, the directory methods registered with
// RoleSync whose declaration on the outlet's Auth option does not chain .SyncsRoles():
// what auths-wired reports, and what impulse upgrade's syncs-roles recipe chains the
// flag on. A declaration of another kind than the registration is left to auths-wired.
func RoleSyncUndeclaredMethods(a *app.App) []RoleSyncUndeclared {
	profile := a.Profile()
	var found []RoleSyncUndeclared
	for i := range a.AuthPackages {
		p := &a.AuthPackages[i]
		auth := authOf(a, p)
		if auth == nil {
			continue
		}
		outlets := outletBindings(profile, p.Path)
		for k := range outlets {
			o := &outlets[k]
			for j := range auth.Methods {
				m := &auth.Methods[j]
				if m.Authority != app.AuthorityDirectory {
					continue
				}
				declared := o.Auth.Method(m.Name)
				if declared == nil || declared.Kind != m.Kind || declared.SyncsRoles {
					continue
				}
				found = append(found, RoleSyncUndeclared{Outlet: o, Package: p, Method: m})
			}
		}
	}

	return found
}

// standsAlone holds the rule that a registration whose directory writes the roles stands
// alone on its auth: the directory is then the authority for everyone the auth holds,
// and a second way in is a second authority over the same people (a person it
// provisions holds nothing, and the generated management refuses to give them a role
// because the directory will not). The session library refuses the registration at construction;
// this names it before the application starts.
func standsAlone(p *app.AuthPackage, auth *app.Auth, m *app.Method) []string {
	if len(auth.Methods) < 2 {
		return nil
	}
	others := make([]string, 0, len(auth.Methods)-1)
	for i := range auth.Methods {
		if o := &auth.Methods[i]; o.Name != m.Name {
			others = append(others, o.Name)
		}
	}

	return []string{fmt.Sprintf("%s:%d: the %s auth registers the %s method %s with RoleSync beside %s: a registration whose directory writes the roles stands alone on its auth, since the directory is then the authority for everyone the auth holds, and session.NewAuth refuses the second registration; give %s an auth of its own, or register it with DisableRoleSync and declare it without .SyncsRoles() so the application assigns the roles", m.File, m.Line, p.Name, m.Kind, m.Name, strings.Join(others, ", "), m.Name)}
}

// directoryWriters finds role assignments in the store of an auth whose membership is the
// directory's: a role assigned in the application is removed at the person's next login,
// so the two cannot coexist. It reads every non-test file for a role-writer call
// (AddUserRoles, AddRoleUsers, DeleteUserRoles, DeleteRoleUsers) whose receiver is the
// auth's user manager, reached through the auth's accessor (<Name>()) or its variable
// (<name>Auth), and for the user manager handed to a function of the same file that
// calls a role writer.
func directoryWriters(a *app.App, p *app.AuthPackage, m *app.Method) []string {
	var details []string
	for _, rel := range a.GoFiles() {
		src, err := os.ReadFile(a.Abs(rel))
		if err != nil {
			continue
		}
		for _, line := range app.RoleWriters(rel, src, p.Name) {
			details = append(details, fmt.Sprintf("%s:%d: the %s auth's %s method hands role membership to the directory (RoleSync), but this assigns roles in its store; the directory removes them at the next sign-in. Assign the roles in the directory, or hand membership to the application (DisableRoleSync)", rel, line, p.Name, m.Name))
		}
	}

	return details
}

func isTestFile(file string) bool { return strings.HasSuffix(file, "_test.go") }

// isDataLevel reports a file of a config package: the level that constructs the auths
// rather than a surface that binds to one.
func isDataLevel(file string) bool { return path.Base(path.Dir(file)) == "config" }

// authFiles lists where Auths are constructed, for the warning.
func authFiles(a *app.App) []string {
	files := make([]string, 0, len(a.Auths))
	for i := range a.Auths {
		auth := &a.Auths[i]
		files = append(files, fmt.Sprintf("%s:%d: %s", auth.File, auth.Line, methodSummary(auth)))
	}

	return files
}
