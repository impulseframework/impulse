package transition

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/go-playground/errors/v5"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/authpkg"
	"github.com/impulseframework/impulse/cmd/impulse/internal/lines"
	"github.com/impulseframework/impulse/cmd/impulse/internal/names"
)

// The addresses an auth's mailed links open under in an application of several sites:
// the sending process's own (the site the process serves, the first site's on a process
// that serves none), the prefix of a site's variable, which the site's name in upper case
// follows, and the prefix of the field the command declares for a site's address, which
// the site's name in Pascal case follows.
const (
	publicURLVariable   = "APP_PUBLIC_URL"
	sitePublicURLPrefix = "APP_PUBLIC_URL_"
	sitePublicURLField  = "PublicURL"
)

// The reasons an auth's MailLoginURL is not given a site's address: a value the command
// cannot read, and a data level with no environment struct to declare the address on.
const (
	unreadAddress   = `its settings do not write the address as a field of the environment struct joined with the page's path (env.PublicURL + "/login")`
	noAddressStruct = "DataConfiguration keeps no environment struct (a field env *T) to declare the address on"
)

// siteMailLoginRE is a MailLoginURL element that joins a field of a struct to the page's
// path, the shape whose field the command points at a site's address.
var siteMailLoginRE = regexp.MustCompile(`(\bMailLoginURL:\s*\w+\.)\w+(\s*\+\s*")`)

// siteAddresses is what impulse add auth gives the auths of an application of several
// sites, read from the profile and the data level as the command finds them, before the
// outlet is pointed at the new auth. An auth that only some of the sites sign in takes
// the address of one of its own sites, the same in every process, so the links it mails
// open a site that signs it in whichever process mails them: the new auth its outlet's
// site's, and the auth the outlet declared before the first of the sites that still sign
// it in, where its settings no longer hold.
type siteAddresses struct {
	// sites are the application's sites, in the profile's order.
	sites []app.Site
	// rel is the data level's file, and env the struct its DataConfiguration reads the
	// environment into, empty where it keeps none declared in that file.
	rel string
	env string
	// fields are the environment struct's fields by the variable their env tags name.
	fields map[string]string
	// site is the new auth's site, empty where the outlet serves no browser application.
	site string
	// before is the auth the outlet declared before, nil where its declaration is not
	// pointed at the new auth, and beforeSites the sites that sign it in after the change.
	before      *app.OutletAuth
	beforeSites []string
	// given are the sites an auth was given the address of in this run.
	given []string
}

// configureWithAddresses constructs the new auth on the data level (editConfig) with the
// addresses of an application of several sites: an auth that only some of the sites
// sign in takes one of its own sites' addresses, read before the copy, which gives the
// new auth its site's, and finished after it (giveSiteAddresses).
func (au Auth) configureWithAddresses(a *app.App, src *authSource, spec *authpkg.Spec, outlet *OutletChoice, ch *Change) error {
	addresses, err := siteAddressesOf(a, outlet)
	if err != nil {
		return err
	}
	if err := au.editConfig(a, src, spec, outletLoginPage(&outlet.Outlet), addresses, ch); err != nil {
		return err
	}

	return au.giveSiteAddresses(a, addresses, ch)
}

// siteAddressesOf reads what the command gives the auths of the application: nil outside
// an application of several sites, and where no file declares the data level.
func siteAddressesOf(a *app.App, choice *OutletChoice) (*siteAddresses, error) {
	p := a.Profile()
	if p.Layout != app.LayoutSites || len(p.Sites) < 2 {
		return nil, nil
	}
	rel, data, _, err := findDeclaringFile(a, "DataConfiguration")
	if err != nil {
		return nil, err
	}
	if rel == "" {
		return nil, nil
	}
	sa := &siteAddresses{sites: p.Sites, rel: rel}
	if env := environmentStruct(rel, data); env != "" {
		if fields, ok := structEnvFields(rel, data, env); ok {
			sa.env, sa.fields = env, fields
		}
	}
	if choice.Outlet.WebApp == "" {
		return sa, nil
	}
	sa.site = choice.Site.Name
	// The auth the outlet declared before loses the outlet's site where bindOutlet points
	// the declaration at the new auth: under a generated router, with a module path.
	if before := choice.Outlet.Auth; before != nil && choice.Site.GeneratedRouter && modulePath(a) != "" {
		sa.before = before
		sa.beforeSites = sitesSigningIn(p, before.ImportPath, choice)
	}

	return sa, nil
}

// sitesSigningIn lists the sites whose browser outlets declare the auth, in the profile's
// order, each once, without the chosen outlet, which the command points at the new auth.
func sitesSigningIn(p app.Profile, importPath string, choice *OutletChoice) []string {
	var sites []string
	for i := range p.Sites {
		site := &p.Sites[i]
		outlets := site.AllOutlets()
		for j := range outlets {
			o := &outlets[j]
			if o.WebApp == "" || o.Auth == nil || o.Auth.ImportPath != importPath {
				continue
			}
			if site.Name == choice.Site.Name && o.Name == choice.Outlet.Name {
				continue
			}
			if !slices.Contains(sites, site.Name) {
				sites = append(sites, site.Name)
			}
		}
	}

	return sites
}

// structEnvFields reads the fields of the named struct the file declares by the variable
// their env tags name (the tag's text up to the first comma), the first field of each.
// It reports false where the file declares no such struct.
func structEnvFields(rel string, src []byte, structName string) (map[string]string, bool) {
	file, err := parser.ParseFile(token.NewFileSet(), rel, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, false
	}
	var fields map[string]string
	ast.Inspect(file, func(n ast.Node) bool {
		spec, ok := n.(*ast.TypeSpec)
		if !ok || spec.Name.Name != structName || fields != nil {
			return true
		}
		declared, ok := spec.Type.(*ast.StructType)
		if !ok {
			return false
		}
		fields = tagFields(declared, map[string]string{})

		return false
	})

	return fields, fields != nil
}

// fileEnvFields reads the variable the env tag of each field of the struct types the file
// declares names, by the field's name, the first field of a name in file order: how the
// login-pages check reads the address a mailed links' field takes.
func fileEnvFields(file *ast.File) map[string]string {
	byField := map[string]string{}
	ast.Inspect(file, func(n ast.Node) bool {
		spec, ok := n.(*ast.TypeSpec)
		if !ok {
			return true
		}
		declared, ok := spec.Type.(*ast.StructType)
		if !ok {
			return true
		}
		for _, field := range declared.Fields.List {
			variable := envVariable(field)
			if variable == "" {
				continue
			}
			for _, name := range field.Names {
				if _, ok := byField[name.Name]; !ok {
					byField[name.Name] = variable
				}
			}
		}

		return true
	})

	return byField
}

// envVariable is the variable a struct field's env tag names, the tag's text up to the
// first comma; empty for a field with no env tag.
func envVariable(field *ast.Field) string {
	if field.Tag == nil {
		return ""
	}
	tag, err := strconv.Unquote(field.Tag.Value)
	if err != nil {
		return ""
	}
	variable, _, _ := strings.Cut(reflect.StructTag(tag).Get("env"), ",")

	return variable
}

// tagFields adds the struct's fields to the map by the variable their env tags name,
// keeping a variable's first field.
func tagFields(declared *ast.StructType, fields map[string]string) map[string]string {
	for _, field := range declared.Fields.List {
		variable := envVariable(field)
		if variable == "" {
			continue
		}
		for _, name := range field.Names {
			if _, ok := fields[variable]; !ok {
				fields[variable] = name.Name
			}
		}
	}

	return fields
}

// siteVariable is the variable a site's address is read from: APP_PUBLIC_URL_<SITE>.
func siteVariable(site string) string {
	return sitePublicURLPrefix + strings.ToUpper(site)
}

// field is the field of the environment struct that reads the site's address: the one
// whose env tag names the site's variable, under whatever name, or PublicURL<Site>, the
// field the command declares.
func (sa *siteAddresses) field(site string) string {
	if field, ok := sa.fields[siteVariable(site)]; ok {
		return field
	}

	return sitePublicURLField + names.Pascal(site)
}

// newAuthField is the field the new auth's copied MailLoginURL reads: its site's, empty
// where it takes none (outside an application of several sites, where the outlet serves
// no browser application, and where no environment struct can declare it).
func (sa *siteAddresses) newAuthField() string {
	if sa == nil || sa.site == "" || sa.env == "" {
		return ""
	}

	return sa.field(sa.site)
}

// give records that an auth was given the site's address, so the site's address is
// declared, once.
func (sa *siteAddresses) give(site string) {
	if !slices.Contains(sa.given, site) {
		sa.given = append(sa.given, site)
	}
}

// siteNamed returns the application's site of the name, or nil.
func (sa *siteAddresses) siteNamed(name string) *app.Site {
	for i := range sa.sites {
		if sa.sites[i].Name == name {
			return &sa.sites[i]
		}
	}

	return nil
}

// withSiteAddress is copied settings with the MailLoginURL pointed at the site's address:
// the field a MailLoginURL joins to the page's path becomes the one named. With no field,
// or a MailLoginURL of another shape, the settings come back as they are.
func withSiteAddress(text, field string) string {
	if field == "" {
		return text
	}

	return siteMailLoginRE.ReplaceAllString(text, "${1}"+field+"${2}")
}

// reportSiteAddress says where the links the new auth mails open in an application of
// several sites: under its site's own address, where the copy was given it, in place of
// the line reportLoginPage says, which it reports it said. Where the copy was not given
// it, the line that says what to do leads what is left, and reportLoginPage says the rest.
func (au Auth) reportSiteAddress(before, after []byte, src *authSource, page string, sa *siteAddresses, ch *Change) bool {
	if sa == nil || sa.site == "" || page == "" {
		return false
	}
	if sa.env == "" {
		ch.Skipped = append([]string{notGivenLine(sa.rel, au.Name, sa.site, noAddressStruct, []string{sa.site})}, ch.Skipped...)

		return false
	}
	reads := regexp.MustCompile(`\.` + regexp.QuoteMeta(sa.field(sa.site)) + `\s*\+\s*"` + regexp.QuoteMeta(page) + `"`)
	if len(reads.FindAll(after, -1)) <= len(reads.FindAll(before, -1)) {
		ch.Skipped = append([]string{notGivenLine(sa.rel, au.Name, sa.site, unreadAddress, []string{sa.site})}, ch.Skipped...)

		return false
	}
	sa.give(sa.site)
	ch.didf("%s: the %s auth's MailLoginURL is the %s outlet's login page under the %s site's own address (%s, and %s), so every link the auth mails opens where its people sign in, whichever process mails it; its Mail is the application's one sender, as the %s auth's is", sa.rel, au.Name, au.Outlet, sa.site, siteVariable(sa.site), page, src.Name)

	return true
}

// notGivenLine says that an auth's MailLoginURL was not given the site's address, why,
// and what to do.
func notGivenLine(rel, auth, site, reason string, sites []string) string {
	only := onlySites(sites)

	return fmt.Sprintf("%s: the %s auth's MailLoginURL was not given the %s site's address: %s. %s, so the links it mails must open a site that signs it in, whichever process mails them: declare %s%s (%s, required) on the data level, set the variable in the environment template, and begin MailLoginURL with the field; impulse check holds it (login-pages)", rel, auth, site, reason, strings.ToUpper(only[:1])+only[1:], sitePublicURLField, names.Pascal(site), siteVariable(site))
}

// onlySites says which sites alone sign an auth in, the sites joined as the login-pages
// check joins them.
func onlySites(sites []string) string {
	if len(sites) == 1 {
		return "only the " + sites[0] + " site signs the auth in"
	}

	return "only the " + siteList(sites) + " sites sign the auth in"
}

// siteList lists sites' names in a sentence: two joined with "and", three or more with
// commas and "and" before the last.
func siteList(sites []string) string {
	if len(sites) < 2 {
		return strings.Join(sites, "")
	}

	return strings.Join(sites[:len(sites)-1], ", ") + " and " + sites[len(sites)-1]
}

// giveSiteAddresses finishes what the new auth's copy began: the auth the outlet declared
// before is given the address of the first of the sites that still sign it in, where its
// settings no longer hold, and each site an auth was given the address of is declared on
// the data level, in the environment template and in the migrate command's test.
func (au Auth) giveSiteAddresses(a *app.App, sa *siteAddresses, ch *Change) error {
	if sa == nil {
		return nil
	}
	if err := sa.pointBefore(a, ch); err != nil {
		return err
	}
	var sites []string
	for i := range sa.sites {
		if slices.Contains(sa.given, sa.sites[i].Name) {
			sites = append(sites, sa.sites[i].Name)
		}
	}
	if len(sites) == 0 {
		return nil
	}
	if err := sa.declareFields(a, sites, ch); err != nil {
		return err
	}
	if err := sa.setInTemplate(a, sites, ch); err != nil {
		return err
	}

	return sa.setInMigrateTest(a, sites, ch)
}

// pointBefore holds the auth the outlet declared before to the sites that still sign it
// in: where every site still does, or none, nothing is done; where its MailLoginURL takes
// the sending process's address, or the address of a site that no longer signs it in, it
// takes the first of its sites' instead. A MailLoginURL the command cannot read, or one
// with no environment struct to declare the address on, is left with a line that says so.
func (sa *siteAddresses) pointBefore(a *app.App, ch *Change) error {
	if sa.before == nil || len(sa.beforeSites) == 0 || len(sa.beforeSites) == len(sa.sites) {
		return nil
	}
	data, mode, err := readFile(a, sa.rel)
	if err != nil {
		return err
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, sa.rel, data, parser.SkipObjectResolution)
	if err != nil {
		return errors.Wrap(err, "parser.ParseFile()")
	}
	name := authName(a, sa.before.ImportPath)
	site := sa.beforeSites[0]
	values := mailLoginValues(file, sa.before.ImportPath)
	if len(values) == 0 {
		ch.skipf("%s", notGivenLine(sa.rel, name, site, unreadAddress, sa.beforeSites))

		return nil
	}
	byField := fileEnvFields(file)
	type rewrite struct {
		start, end int
		was        string
	}
	var rewrites []rewrite
	for _, value := range values {
		sel := addressSelector(value)
		variable := ""
		if sel != nil {
			variable = byField[sel.Sel.Name]
		}
		switch {
		case variable == publicURLVariable:
		case strings.HasPrefix(variable, sitePublicURLPrefix) && !slices.Contains(sa.beforeSites, strings.ToLower(strings.TrimPrefix(variable, sitePublicURLPrefix))):
		case strings.HasPrefix(variable, sitePublicURLPrefix):
			continue
		default:
			ch.skipf("%s", notGivenLine(sa.rel, name, site, unreadAddress, sa.beforeSites))

			continue
		}
		if sa.env == "" {
			ch.skipf("%s", notGivenLine(sa.rel, name, site, noAddressStruct, sa.beforeSites))

			continue
		}
		rewrites = append(rewrites, rewrite{start: fset.Position(sel.Sel.Pos()).Offset, end: fset.Position(sel.Sel.End()).Offset, was: variable})
	}
	if len(rewrites) == 0 {
		return nil
	}
	field := sa.field(site)
	edited := slices.Clone(data)
	for i := len(rewrites) - 1; i >= 0; i-- {
		r := rewrites[i]
		edited = slices.Concat(edited[:r.start], []byte(field), edited[r.end:])
	}
	if err := os.WriteFile(a.Abs(sa.rel), edited, mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	sa.give(site)
	for _, r := range rewrites {
		ch.didf("%s: the %s auth's MailLoginURL takes the %s site's own address (%s) in place of %s: %s", sa.rel, name, site, siteVariable(site), wasAddress(r.was), nowSites(sa.beforeSites))
	}

	return nil
}

// mailLoginValues are the MailLoginURL values of every literal of the auth's Settings the
// file builds, in file order. A literal that names the page another way (the LoginURL of
// a Mail literal) has none here, and the command leaves it with a line that says so.
func mailLoginValues(file *ast.File, importPath string) []ast.Expr {
	local := ""
	for _, imp := range file.Imports {
		if p, err := strconv.Unquote(imp.Path.Value); err == nil && p == importPath {
			local = path.Base(p)
			if imp.Name != nil {
				local = imp.Name.Name
			}
		}
	}
	if local == "" {
		return nil
	}
	var values []ast.Expr
	ast.Inspect(file, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		sel, ok := lit.Type.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Settings" {
			return true
		}
		if id, ok := sel.X.(*ast.Ident); !ok || id.Name != local {
			return true
		}
		for _, elt := range lit.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "MailLoginURL" {
				values = append(values, kv.Value)
			}
		}

		return true
	})

	return values
}

// addressSelector is the field a mailed links' value joins the page's path to
// (env.PublicURL + "/login"), or nil for a value of any other shape.
func addressSelector(value ast.Expr) *ast.SelectorExpr {
	sum, ok := ast.Unparen(value).(*ast.BinaryExpr)
	if !ok || sum.Op != token.ADD {
		return nil
	}
	sel, ok := ast.Unparen(sum.X).(*ast.SelectorExpr)
	if !ok {
		return nil
	}
	if _, ok := sel.X.(*ast.Ident); !ok {
		return nil
	}

	return sel
}

// wasAddress names the address an auth's MailLoginURL took before: the sending process's,
// or a site's.
func wasAddress(variable string) string {
	if variable == publicURLVariable {
		return "the sending process's (APP_PUBLIC_URL)"
	}

	return fmt.Sprintf("the %s site's (%s)", strings.ToLower(strings.TrimPrefix(variable, sitePublicURLPrefix)), variable)
}

// nowSites says which sites sign an auth in after the change, and so which site its
// links open.
func nowSites(sites []string) string {
	if len(sites) == 1 {
		return fmt.Sprintf("the %s site alone signs the auth in now, so its links open that site whichever process mails them", sites[0])
	}

	return fmt.Sprintf("the %s sites sign the auth in now, and not every site, so its links open the %s site, the first of them, whichever process mails them", siteList(sites), sites[0])
}

// declareFields declares each site's address on the data level's environment struct,
// unless a field of the name, or one whose env tag names the variable, is there already.
func (sa *siteAddresses) declareFields(a *app.App, sites []string, ch *Change) error {
	data, mode, err := readFile(a, sa.rel)
	if err != nil {
		return err
	}
	edited := data
	var did []string
	for _, site := range sites {
		variable := siteVariable(site)
		if _, ok := sa.fields[variable]; ok {
			continue
		}
		pascal := names.Pascal(site)
		field := fmt.Sprintf("\n// PublicURL%[1]s is the %[2]s site's address as a browser reaches it, scheme and host\n// with no path, the same in every process: the links of an auth that the %[2]s site\n// signs in, and not every site, open the login page under it whichever process mails\n// them (PublicURL is the address of the site the process serves). The site's\n// development server in development; a deployment sets the site's served hostname,\n// which the stack derives.\nPublicURL%[1]s string `env:\"%[3]s,required\"`", pascal, site, variable)
		added, err := app.AddStructField(sa.rel, edited, sa.env, field)
		if err != nil {
			return err
		}
		if bytes.Equal(added, edited) {
			continue
		}
		edited = added
		did = append(did, fmt.Sprintf("%s: %s reads the %s site's address from %s (the field PublicURL%s, required), the same in every process", sa.rel, sa.env, site, variable, pascal))
	}
	if len(did) == 0 {
		return nil
	}
	if err := os.WriteFile(a.Abs(sa.rel), edited, mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	ch.Did = append(ch.Did, did...)

	return nil
}

// setInTemplate sets each site's address in the environment template to the development
// server of the site's browser application, unless the template names the variable
// already.
func (sa *siteAddresses) setInTemplate(a *app.App, sites []string, ch *Change) error {
	if a.EnvTemplate == "" {
		for _, site := range sites {
			ch.skipf("no environment template (.envrc.template, .env.template, .env.example) to set %s in; development needs it set to the %s site's address", siteVariable(site), site)
		}

		return nil
	}
	data, mode, err := readFile(a, a.EnvTemplate)
	if err != nil {
		return err
	}
	env := lines.ReadEnv(string(data))
	for _, site := range sites {
		variable := siteVariable(site)
		if env.Names(variable) {
			continue
		}
		port := sa.devPort(a, site)
		export := fmt.Sprintf("export %s=http://127.0.0.1:%d", variable, port)
		if port == 0 {
			export = "# export " + variable + "="
		}
		block := fmt.Sprintf("# %[1]s is the %[2]s site's address as a browser reaches it, scheme and host with no\n# path, the same in every process: the links of an auth that the %[2]s site signs in,\n# and not every site, open the login page under it whichever process mails them\n# (APP_PUBLIC_URL is the address of the site the process serves). The site's dev server\n# here; a deployment sets the site's served hostname.\n%[3]s\n", variable, site, export)
		env.Append(block)
		if port == 0 {
			ch.skipf("%s: %s is left unset: the %s site's browser workspace names no development port to read its address from; set it to the address the site's browser application is served on in development", a.EnvTemplate, variable, site)

			continue
		}
		ch.didf("%s: %s, the %s site's address, set to the development server of its browser application (http://127.0.0.1:%d)", a.EnvTemplate, variable, site, port)
	}
	if env.String() == string(data) {
		return nil
	}
	if err := os.WriteFile(a.Abs(a.EnvTemplate), []byte(env.String()), mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}

	return nil
}

// devPort is the development port of the site's browser workspace, the workspace of its
// default TypeScript target: the port of its first project that names one, 0 where none
// does.
func (sa *siteAddresses) devPort(a *app.App, name string) int {
	site := sa.siteNamed(name)
	if site == nil || site.Generator == nil {
		return 0
	}
	target := defaultTarget(site.Generator)
	if target == nil {
		return 0
	}
	w, ok := a.WebAppFor(target.Dir)
	if !ok {
		return 0
	}
	projects, err := a.ReadAngular(w.Dir)
	if err != nil {
		return 0
	}
	for i := range projects {
		if projects[i].DevPort > 0 {
			return projects[i].DevPort
		}
	}

	return 0
}

// setInMigrateTest sets each site's address for the runs of the migrate command's test,
// directly after each statement that sets the sending process's, since the data level
// the command opens now requires it: a statement that calls Setenv with APP_PUBLIC_URL
// as its first argument is followed by a call of Setenv on the same receiver for each
// site's variable no call of Setenv names already. An application with no such test is
// left as it is.
func (sa *siteAddresses) setInMigrateTest(a *app.App, sites []string, ch *Change) error {
	if !exists(a, migrateTest) {
		return nil
	}
	data, mode, err := readFile(a, migrateTest)
	if err != nil {
		return err
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, migrateTest, data, parser.ParseComments)
	if err != nil {
		return errors.Wrapf(err, "parser.ParseFile(): %s", migrateTest)
	}
	offset := func(pos token.Pos) int {
		return fset.Position(pos).Offset
	}
	// set are the variables some call of Setenv names, and publicURL the statements that
	// set the sending process's address: where each ends, and its receiver's source.
	set := map[string]bool{}
	type statement struct {
		end      int
		receiver string
	}
	var publicURL []statement
	ast.Inspect(file, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if variable, _, ok := setenvOf(call); ok {
				set[variable] = true
			}
		}
		if stmt, ok := n.(*ast.ExprStmt); ok {
			if call, ok := stmt.X.(*ast.CallExpr); ok {
				if variable, receiver, ok := setenvOf(call); ok && variable == publicURLVariable {
					publicURL = append(publicURL, statement{end: offset(stmt.End()), receiver: string(data[offset(receiver.Pos()):offset(receiver.End())])})
				}
			}
		}

		return true
	})
	var unset []string
	for _, site := range sites {
		variable := siteVariable(site)
		if set[variable] {
			continue
		}
		if len(publicURL) == 0 {
			ch.skipf("%s: sets no APP_PUBLIC_URL for its runs, so %s was not set beside it; the data level now requires the variable, so set it where the test sets the environment the migrate command runs with", migrateTest, variable)

			continue
		}
		unset = append(unset, site)
	}
	if len(unset) == 0 {
		return nil
	}
	edits := make([]treeEdit, 0, len(publicURL))
	for _, stmt := range publicURL {
		var b strings.Builder
		for _, site := range unset {
			fmt.Fprintf(&b, "\n%s.Setenv(%q, %q)", stmt.receiver, siteVariable(site), "http://"+site+".test")
		}
		edits = append(edits, inserted(stmt.end, b.String()))
	}
	written, err := applyEdits(migrateTest, data, edits)
	if err != nil {
		return err
	}
	if err := os.WriteFile(a.Abs(migrateTest), written, mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	for _, site := range unset {
		ch.didf("%s: the runs set %s, which the data level now requires", migrateTest, siteVariable(site))
	}

	return nil
}

// setenvOf answers the variable a call of Setenv sets and the receiver it is called on,
// where its first argument is a string literal.
func setenvOf(call *ast.CallExpr) (variable string, receiver ast.Expr, ok bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Setenv" || len(call.Args) == 0 {
		return "", nil, false
	}
	lit, ok := call.Args[0].(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", nil, false
	}
	variable, err := strconv.Unquote(lit.Value)
	if err != nil {
		return "", nil, false
	}

	return variable, sel.X, true
}
