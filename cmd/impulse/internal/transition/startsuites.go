package transition

import (
	"bytes"
	"embed"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	// The templates render the tests of an application, Go and TypeScript source files and
	// never HTML, so text/template is the right package.
	"text/template" // nosemgrep: go.lang.security.audit.xss.import-text-template.import-text-template

	"github.com/ettle/strcase"
	"github.com/go-playground/errors/v5"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/authpkg"
	"github.com/impulseframework/impulse/cmd/impulse/internal/names"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton"
)

// suiteFiles are the tests the command writes in the place of the base's, in trees: each
// file is the base's test of the same name, proving what the base's proves in the
// application the command made of it. A start with no password sign-in signs in through
// the simulated directory where the base's posts a password, and an application with
// tenants builds what its tenants need. They are written as the base candidate's files
// are, against its module path and its placeholder auth, and rendered the same way. What
// a file takes from the application is written between double square brackets, since a
// Go file has braces of its own in pairs.
//
//go:embed all:suites
var suiteFiles embed.FS

// The sets of tests the command writes: for the start whose one directory gives the
// roles, for the start whose people sign in through their tenant's own directory, and
// for an application with a password sign-in that gains tenants.
const (
	directoryRolesSuites  = "directoryroles"
	byDirectorySuites     = "bydirectory"
	passwordTenantsSuites = "tenants"
)

// tenantedSuites is the tree of what every application with tenants takes, whatever its
// sign-in: the authorization suite's harness and the test that holds each role file's
// grants to the engine, neither of which signs anybody in.
const tenantedSuites = "tenanted"

// tenantPeopleSuites is the set, and the tree, of the one test that proves the conditions
// on the grants of the role a tenant's administrator holds. It is written with the role,
// after the regeneration, and never with a start's other tests.
const tenantPeopleSuites = "tenantpeople"

// suiteTrees are the trees of suiteFiles a set is rendered from.
var suiteTrees = map[string][]string{
	directoryRolesSuites:  {directoryRolesSuites},
	byDirectorySuites:     {tenantedSuites, byDirectorySuites},
	passwordTenantsSuites: {tenantedSuites, passwordTenantsSuites},
	tenantPeopleSuites:    {tenantPeopleSuites},
}

// The base's tests a start reads or writes again by name.
const (
	integrationHarness = "test/integration/harness_test.go"
	deployTest         = "pkg/deploy/deploy_test.go"
	migrateTest        = "cmd/deployment/migrate/main_test.go"
	loginPageSpec      = "web/console/src/app/components/login/login.component.spec.ts"
)

// suiteData is what a start's tests are written from.
type suiteData struct {
	// Method is the registration of the one directory method of a start whose directory
	// gives the roles, Field its name as the auth's Settings carry it, and Upper its name
	// as the simulated directory's variables carry it (APP_<Upper>_USERNAME).
	Method, Field, Upper string
	// Google reports that method a Google one and Provider another identity provider's
	// (oidc); it is a Microsoft one otherwise. Kind is the method's kind as the methods
	// route names it, and Label the words the login page shows for it.
	Google, Provider bool
	Kind, Label      string
	// MethodEnvironment is the lines that give the migrate command's test the settings of
	// that method (methodEnvironment), written for the placeholder auth as the rest of the
	// template is, with no line break after the last.
	MethodEnvironment string
	// Record is the tenant record of an application with tenants, OneTenant whether a
	// person belongs to one tenant, Directories whether a tenant can have a directory of
	// its own, and North the id the development seed gives its first tenant.
	Record      string
	OneTenant   bool
	Directories bool
	North       string
	// What the test of a tenant administrator's conditions takes beside them: Kebab is
	// the record as a method's route spells it and Segment the tenant segment of the
	// routes, South is the id the development seed gives its second tenant, and Password
	// reports that the auth whose people make tenants has the password method. The test
	// that founds a tenant takes Kebab and Segment too.
	Kebab, Segment, South string
	Password              bool
	// Camel is the record as the invitation's request spells its fields (tenant for
	// Tenant): the field that names the new tenant is Camel followed by Name.
	Camel string
	// Administrator is the application's own administrator role where the test of a
	// tenant administrator's conditions proves that role's too (managedByTenant = false on
	// the whole application's methods that act on an account), and empty where the test
	// proves the tenant's role alone: a person belongs to one tenant, or the role's grants
	// were left as they were.
	Administrator string
}

// suiteSet names the tests the start writes: the tree, and what it is rendered from. It
// names none where the start is neither of the two the tool knows whole: a start with
// tenants that was not told its tenancy, or one whose tenants have no directories.
func (d *DirectoryStart) suiteSet() (set string, data *suiteData) {
	switch {
	case d.syncsRoles():
		m := d.methods()[0]

		return directoryRolesSuites, &suiteData{
			Method: m.Name, Field: m.Pascal(), Upper: m.Upper(),
			Google: m.Kind == app.MethodGoogle, Provider: m.Kind == app.MethodOIDC, Kind: m.Kind, Label: methodLabel(&m),
			MethodEnvironment: strings.TrimSuffix(methodEnvironment(skeleton.PlaceholderAuth, &m), "\n"),
		}
	case d.persona() && d.Tenants != nil && !d.Tenants.NoDirectories:
		record := d.Tenants.Record()

		return byDirectorySuites, &suiteData{
			Record: record, OneTenant: d.Tenants.OneTenantPerPerson, Directories: true, North: devTenantNorth,
			Kebab: strcase.ToKebab(record), Camel: strcase.ToCamel(record), Segment: d.Tenants.Segment(),
		}
	}

	return "", nil
}

// writeSuites writes the application's tests for the sign-in the auth has, in the place of
// the base's, which sign in with a password: an application impulse new just made passes
// its own tests. It returns the files it settled, written or left as they compile and
// hold, so the change lists what is left of the base's tests alone. It writes nothing
// where the start is not one it knows whole or the application's tests are not the
// base's. It takes no test of the application out.
func (d *DirectoryStart) writeSuites(a *app.App, ch *Change) (map[string]bool, error) {
	set, data := d.suiteSet()
	if set == "" {
		return nil, nil
	}
	if !exists(a, integrationHarness) {
		return nil, nil
	}
	files, err := renderSuites(set, data, modulePath(a), d.Auth)
	if err != nil {
		return nil, err
	}
	settled := map[string]bool{}
	if err := d.writeLoginPageSpec(a, ch, files[loginPageSpec], settled); err != nil {
		return nil, err
	}
	written := make([]string, 0, len(files))
	for rel := range files {
		// The login page's spec and the migrate command's test are each written where the
		// application's is the base's still, below.
		if rel != loginPageSpec && rel != migrateTest {
			written = append(written, rel)
		}
	}
	sort.Strings(written)
	for _, rel := range written {
		if err := os.MkdirAll(filepath.Dir(a.Abs(rel)), 0o755); err != nil {
			return nil, errors.Wrap(err, "os.MkdirAll()")
		}
		if err := os.WriteFile(a.Abs(rel), files[rel], 0o644); err != nil {
			return nil, errors.Wrap(err, "os.WriteFile()")
		}
		settled[rel] = true
	}
	ch.didf("%s: the tests written for the sign-in the %s auth has, each proving what the base's test of its name proves and signing in through the simulated directory (the session library's skipAuth build tag) where the base's posts a password; under the default build the cases that sign in are skipped, and say so", strings.Join(written, ", "), d.Auth)
	if set == directoryRolesSuites {
		if err := d.deriveDeployTest(a, ch, settled); err != nil {
			return nil, err
		}
		if err := d.writeMigrateTest(a, ch, files[migrateTest], settled); err != nil {
			return nil, err
		}
		// The generated authorization matrix signs nobody in, and its harness builds the
		// auth's identity client as the base's does, so it holds as it is.
		settled["test/authz/harness_test.go"] = true
	}
	if set == byDirectorySuites {
		// The migrate command's test opens the auth through the data level, which gives
		// each registration its settings, and invites the first administrator as the
		// base's does, so it holds as it is.
		settled[migrateTest] = true
	}
	// The cases that hold a grant to the role file read the engine alone, and sign nobody in.
	settled["test/integration/grants_test.go"] = true

	return settled, nil
}

// writeLoginPageSpec writes the spec of the browser application's login page for the
// sign-in the auth has, in the place of the base's, which answers the methods route with
// the password method and expects its form. The Go tests prove the sign-in on the served
// stack; the spec proves what the page draws of it, and it runs in the application's
// browser tests, so the base's would fail there as the application was made. It is
// written where the application's spec is the base's still: one somebody changed is left
// as it is, and the change lists it among what is left.
func (d *DirectoryStart) writeLoginPageSpec(a *app.App, ch *Change, spec []byte, settled map[string]bool) error {
	if spec == nil || !asTheBaseRenders(a, loginPageSpec, d.Auth) {
		return nil
	}
	if err := os.WriteFile(a.Abs(loginPageSpec), spec, 0o644); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	settled[loginPageSpec] = true
	methods := d.methods()
	labels := make([]string, 0, len(methods))
	for i := range methods {
		labels = append(labels, methodLabel(&methods[i]))
	}
	ch.didf("%s: the spec of the browser application's login page written for the sign-in the %s auth has: it answers the methods route with what the auth registers (%s), and expects a button for each and no password form, where the base's answers it with the password method and expects its form", loginPageSpec, d.Auth, strings.Join(labels, ", "))

	return nil
}

// menuSpec is the test of the browser application's menu file. The base's names the
// pages its routes carry and the System menu alone places, which are the pages the
// library builds for the auth.
const menuSpec = "web/console/src/" + appMenusSpecFile

// dialogsSpec is the test of the dialogs the library draws for the browser application's
// generated methods. The base's also tests the dialog that invites a person, by the
// auth's invite method.
const dialogsSpec = "web/console/src/" + appDialogsSpecFile

// absentPage is a page the base's routes carry and a start's do not, with what the page
// is for and why the start has none.
type absentPage struct{ label, why string }

// directoryRolesAbsentPages are the pages of the base that an application whose
// directory gives every role has no route for. The library builds each page of an auth
// over a list the generated API description names, and the generator names none of
// these lists for such an auth, so its routes carry none of the pages. The Sign-in page
// is not among them: every auth has it, since whether everyone is asked for a second
// factor is set there.
var directoryRolesAbsentPages = []absentPage{
	{"Break glass", "where a person takes a role for a set time, and the directory gives every role"},
}

// editMenuSpec takes the pages a Directory roles start's routes do not carry out of the
// menu file's test at rel (the console's, or the one of a browser project impulse add
// outlet wrote for an auth whose directory gives every role), where the test names each on a line of its own as the base's does.
// The test pins the pages the routes carry and no menu places, and it runs in the
// application's browser tests, so the base's list would fail there as the application
// was made. A test that names such a page some other way is left as it is, and taking the
// page out is handed to the agent. A test that names none of them, and
// an application with no such test, are left without a word.
func (d *DirectoryStart) editMenuSpec(a *app.App, ch *Change, rel string) error {
	data, mode, err := readFile(a, rel)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	text := string(data)
	var gone []string
	for _, page := range directoryRolesAbsentPages {
		quoted := "'" + page.label + "'"
		if !strings.Contains(text, quoted) {
			continue
		}
		line := regexp.MustCompile(`(?m)^[ \t]*` + regexp.QuoteMeta(quoted) + `,\n`)
		edited := line.ReplaceAllString(text, "")
		if strings.Contains(edited, quoted) {
			ch.handf(rel, "", "names the %s page, which the application's routes do not carry (%s): take the page out of the ones the test expects", page.label, page.why)

			continue
		}
		text = edited
		gone = append(gone, fmt.Sprintf("%s (%s)", page.label, page.why))
	}
	if len(gone) == 0 {
		return nil
	}
	if err := os.WriteFile(a.Abs(rel), []byte(text), mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	ch.didf("%s: the pages the menu file's test expects of the routes lose the ones the %s auth has no route for: %s", rel, d.Auth, strings.Join(gone, "; "))

	return nil
}

// writeDialogsSpec writes the test of the dialogs at rel (the console's, or the one of a
// browser project impulse add outlet wrote) again without its test of the dialog that
// invites a person, where the directory gives every role and the application's test is
// the base's console's still. The generator writes no invite method for such an auth, and the
// base's test names the auth's, so it would not compile in the application's browser
// tests as the application was made. It is written as the outlets reference's, which
// holds every generated method's dialog and invites nobody. A test somebody changed that
// still names the invite method is left as it is, and the change lists it among what is
// left; any other, and an application with no such test, are left without a word.
func (d *DirectoryStart) writeDialogsSpec(a *app.App, ch *Change, rel string) error {
	data, mode, err := readFile(a, rel)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !asTheBaseRendersAt(a, rel, dialogsSpec, d.Auth) {
		if strings.Contains(string(data), "Invite"+names.Pascal(d.Auth)+"User") {
			ch.Left = append(ch.Left, fmt.Sprintf("%s names the %s auth's invite method (Invite%sUser), which the generator does not write where the directory gives every role: take the test of the dialog that invites a person out of it", rel, d.Auth, names.Pascal(d.Auth)))
		}

		return nil
	}
	reference, err := referenceText(ReferenceCandidate, appDialogsSpecFile)
	if err != nil {
		return err
	}
	if err := os.WriteFile(a.Abs(rel), []byte(forAuth(reference, d.Auth)), mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	ch.didf("%s: written again without its test of the dialog that invites a person: the %s auth's directory gives every role, so the generator writes no method that invites a person, and the base's test names one", rel, d.Auth)

	return nil
}

// methodLabel is the words the login page shows for a method of a start: the label the
// generator gives a method of its kind.
func methodLabel(m *authpkg.Method) string {
	switch m.Kind {
	case app.MethodGoogle:
		return "Google"
	case app.MethodAzure:
		return "Microsoft"
	case app.MethodPersona:
		return "Persona"
	case app.MethodOIDC:
		return m.Words()
	}

	return m.Name
}

// renderSuites renders a set of suiteFiles for an application, each of the set's trees:
// each file by its path in the application. A file is rendered as the base candidate's
// are: the candidate's module path gives way to the application's and the placeholder
// auth to the first auth's name, and a Go file is formatted.
func renderSuites(set string, data *suiteData, module, auth string) (map[string][]byte, error) {
	candidate, err := baseModulePath()
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{}
	for _, tree := range suiteTrees[set] {
		root := path.Join("suites", tree)
		err = fs.WalkDir(suiteFiles, root, func(p string, entry fs.DirEntry, err error) error {
			if err != nil {
				return errors.Wrapf(err, "fs.WalkDir(): %s", p)
			}
			if entry.IsDir() {
				return nil
			}
			rel := strings.TrimSuffix(strings.TrimPrefix(p, root+"/"), ".tmpl")
			tmpl, err := template.New(rel).Delims("[[", "]]").ParseFS(suiteFiles, p)
			if err != nil {
				return errors.Wrapf(err, "template.ParseFS(): %s", p)
			}
			var b bytes.Buffer
			if err := tmpl.ExecuteTemplate(&b, path.Base(p), data); err != nil {
				return errors.Wrapf(err, "template.Execute(): %s", p)
			}
			out, err := renderedAs(rel, b.String(), candidate, module, auth)
			if err != nil {
				return errors.Wrapf(err, "format.Source(): %s", rel)
			}
			files[rel] = out

			return nil
		})
		if err != nil {
			return nil, errors.Wrapf(err, "fs.WalkDir(): %s", root)
		}
	}

	return files, nil
}

// renderedAs is a test written against the base candidate's module path and its
// placeholder auth, as impulse new renders it for an application: the module path the
// application's, the auth its first auth's name, and a Go file formatted. A spec of the
// browser application is left as it is written, as impulse new leaves the base's.
func renderedAs(rel, text, candidate, module, auth string) ([]byte, error) {
	text = strings.ReplaceAll(text, candidate, module)
	if auth != skeleton.PlaceholderAuth {
		text = names.Rename(text, skeleton.PlaceholderAuth, auth)
	}
	if path.Ext(rel) != ".go" {
		return []byte(text), nil
	}
	out, err := format.Source([]byte(text))
	if err != nil {
		return nil, errors.Wrap(err, "format.Source()")
	}

	return out, nil
}

// baseRendering is a test of the base candidate as impulse new renders it for an
// application of that module path whose first auth has that name: what the file holds
// until somebody changes it. A test names the application nowhere else, so the name the
// application was given does not change it.
func baseRendering(rel, module, auth string) ([]byte, error) {
	candidate, err := baseModulePath()
	if err != nil {
		return nil, err
	}
	base, err := skeleton.FS(skeleton.Base)
	if err != nil {
		return nil, err
	}
	src, err := fs.ReadFile(base, rel)
	if err != nil {
		return nil, errors.Wrapf(err, "fs.ReadFile(): %s", rel)
	}

	return renderedAs(rel, string(src), candidate, module, auth)
}

// asTheBaseRenders reports whether a test of the application is the base's still, byte
// for byte: one the command may write again or take out without losing anybody's work.
func asTheBaseRenders(a *app.App, rel, auth string) bool {
	return asTheBaseRendersAt(a, rel, rel, auth)
}

// asTheBaseRendersAt reports whether the application's file at rel is the base's file at
// templateRel still, byte for byte: a browser project written from the console's template
// at another place is held to the console's file.
func asTheBaseRendersAt(a *app.App, rel, templateRel, auth string) bool {
	held, err := os.ReadFile(a.Abs(rel))
	if err != nil {
		return false
	}
	rendered, err := baseRendering(templateRel, modulePath(a), auth)

	return err == nil && bytes.Equal(held, rendered)
}

// baseModulePath is the module path the base candidate's files import their own packages
// by, which rendering replaces with the application's.
func baseModulePath() (string, error) {
	candidates, err := skeleton.Candidates()
	if err != nil {
		return "", err
	}
	for _, candidate := range candidates {
		if candidate.Name == skeleton.Base {
			return candidate.ModulePath, nil
		}
	}

	return "", errors.Newf("no candidate named %s is embedded", skeleton.Base)
}

// deriveDeployTest brings the deployment package's test to an auth whose directory gives
// every role, which invites no first administrator and has no foothold: the test loses
// the two tests that hold the first administrator's roles to the role file. It is derived
// from the application's own file, so everything else it proves stands as the base wrote
// it; a file that is not as the base writes it is left alone, and listed.
func (d *DirectoryStart) deriveDeployTest(a *app.App, ch *Change, settled map[string]bool) error {
	if !exists(a, deployTest) {
		return nil
	}
	src, mode, err := readFile(a, deployTest)
	if err != nil {
		return err
	}
	out, err := d.derivedDeployTest(src)
	if err != nil {
		ch.skipf("%s: not as the base writes it (%v), so it was left as it is; it is listed among what is left", deployTest, errors.Cause(err))

		return nil
	}
	if err := os.WriteFile(a.Abs(deployTest), out, mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	settled[deployTest] = true
	ch.didf("%s: the two tests that hold the first administrator's roles to the role file were taken out, since the auth has no foothold; the test that validates the role file stands", deployTest)

	return nil
}

// derivedDeployTest is the deployment package's test without the tests of a foothold.
func (d *DirectoryStart) derivedDeployTest(src []byte) ([]byte, error) {
	out, err := cutSource(deployTest, src, []string{"TestFirstAdministratorRoles_areInTheRoleFile", "TestAdministratorRoles_areHeldByTheFirstAdministrator"})
	if err != nil {
		return nil, err
	}

	return finishSource(deployTest, src, out)
}

// writeMigrateTest writes the migrate command's test for an auth whose directory gives
// every role, rendered whole with the start's other tests (test): it has none of the
// base's cases that invite or reinvite a first administrator, a case proves that a
// release invites nobody, and the run is given the method's settings, which the
// registration validates as the data level opens. It is written where the application's
// test is the base's still; one somebody changed is left as it is, and listed among what
// is left.
func (d *DirectoryStart) writeMigrateTest(a *app.App, ch *Change, test []byte, settled map[string]bool) error {
	if test == nil || !exists(a, migrateTest) {
		return nil
	}
	if !asTheBaseRenders(a, migrateTest, d.Auth) {
		ch.skipf("%s: not as the base writes it, so it was left as it is; it is listed among what is left", migrateTest)

		return nil
	}
	if err := os.WriteFile(a.Abs(migrateTest), test, 0o644); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	settled[migrateTest] = true
	ch.didf("%s: the cases that invite or reinvite a first administrator were taken out, a case proves that a release invites nobody, and the run is given the method's settings, which the registration validates as the data level opens", migrateTest)

	return nil
}

// methodEnvironment is the lines that give a test's process the settings of an auth's
// one method that its registration needs, as a deployment's environment does: the client
// ID, without which the registration is not made, the one organization (another identity
// provider's is its issuer), the callback and, where the directory's groups carry the
// roles, their prefix.
func methodEnvironment(auth string, m *authpkg.Method) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\t// The %s auth's %s registration is made only where its client ID is set, and then validates\n\t// its settings as the data level opens, so the run names them, as a deployment's environment does.\n", auth, m.Name)
	fields := m.Fields()
	for i := range fields {
		f := &fields[i]
		var value string
		switch f.Name {
		case authpkg.FieldHostedDomain:
			value = "fleet.example"
		case authpkg.FieldTenantID:
			value = "5b6c1f0e-2d7a-4c3b-9e8f-1a2b3c4d5e6f"
		case authpkg.FieldIssuer:
			value = "https://id.fleet.example"
		case authpkg.FieldClientID:
			value = auth + "-test"
		case authpkg.FieldRedirectURL:
			value = "http://solo.test/api/user/" + m.Name + "/callback"
		case authpkg.FieldGroupPrefix:
			value = auth + "-"
		default:
			continue
		}
		fmt.Fprintf(&b, "\tt.Setenv(%s, %s)\n", strconv.Quote(m.Variable(auth, f)), strconv.Quote(value))
	}

	return b.String()
}

// cutSource takes out of a Go source file every top-level declaration that declares one of
// the names, with its comment. It refuses a file that declares none of a name: the file
// is then not what the caller knows.
func cutSource(rel string, src []byte, gone []string) ([]byte, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, rel, src, parser.ParseComments)
	if err != nil {
		return nil, errors.Wrapf(err, "parser.ParseFile(): %s", rel)
	}
	offset := func(pos token.Pos) int {
		return fset.Position(pos).Offset
	}
	want := map[string]bool{}
	for _, name := range gone {
		want[name] = true
	}
	var cuts []span
	for _, decl := range file.Decls {
		declared, from := declaredNames(decl)
		for _, name := range declared {
			if want[name] {
				delete(want, name)
				cuts = append(cuts, span{start: offset(from), end: lineEnd(src, offset(decl.End()))})

				break
			}
		}
	}
	if len(want) > 0 {
		missing := make([]string, 0, len(want))
		for name := range want {
			missing = append(missing, name)
		}
		sort.Strings(missing)

		return nil, errors.Newf("it declares no %s", strings.Join(missing, ", "))
	}

	return cutSpans(src, cuts), nil
}

// declaredNames lists the names a top-level declaration declares, a function's own or a
// const, var or type declaration's, and where the declaration begins, its comment
// included.
func declaredNames(decl ast.Decl) (declared []string, from token.Pos) {
	from = decl.Pos()
	switch decl := decl.(type) {
	case *ast.FuncDecl:
		declared = []string{decl.Name.Name}
		if decl.Doc != nil {
			from = decl.Doc.Pos()
		}
	case *ast.GenDecl:
		if decl.Doc != nil {
			from = decl.Doc.Pos()
		}
		for _, spec := range decl.Specs {
			switch spec := spec.(type) {
			case *ast.ValueSpec:
				for _, name := range spec.Names {
					declared = append(declared, name.Name)
				}
			case *ast.TypeSpec:
				declared = append(declared, spec.Name.Name)
			}
		}
	}

	return declared, from
}

// cutSpans is a source file without the spans.
func cutSpans(src []byte, cuts []span) []byte {
	sort.Slice(cuts, func(i, j int) bool {
		return cuts[i].start > cuts[j].start
	})
	out := append([]byte(nil), src...)
	for _, cut := range cuts {
		out = append(out[:cut.start], out[cut.end:]...)
	}

	return out
}

// testTable is the composite literal a test function assigns to tests, or nil.
func testTable(fn *ast.FuncDecl) *ast.CompositeLit {
	var table *ast.CompositeLit
	ast.Inspect(fn, func(n ast.Node) bool {
		assign, ok := n.(*ast.AssignStmt)
		if !ok || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
			return table == nil
		}
		if name, ok := assign.Lhs[0].(*ast.Ident); ok && name.Name == "tests" {
			table, _ = assign.Rhs[0].(*ast.CompositeLit)
		}

		return table == nil
	})

	return table
}

// lineStart is the offset where the line holding offset begins, and lineEnd the offset
// after the line break that ends it.
func lineStart(src []byte, offset int) int {
	return bytes.LastIndexByte(src[:offset], '\n') + 1
}

func lineEnd(src []byte, offset int) int {
	if i := bytes.IndexByte(src[offset:], '\n'); i >= 0 {
		return offset + i + 1
	}

	return len(src)
}

// finishSource drops the imports a cut left unused and formats the file: an import the
// file read before the cut and reads no more.
func finishSource(rel string, before, after []byte) ([]byte, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, rel, after, parser.ParseComments)
	if err != nil {
		return nil, errors.Wrapf(err, "parser.ParseFile(): %s after the cut", rel)
	}
	original, err := parser.ParseFile(token.NewFileSet(), rel, before, parser.SkipObjectResolution)
	if err != nil {
		return nil, errors.Wrapf(err, "parser.ParseFile(): %s", rel)
	}
	was, used := selected(original), selected(file)
	out := append([]byte(nil), after...)
	for i := len(file.Imports) - 1; i >= 0; i-- {
		spec := file.Imports[i]
		name := ""
		if spec.Name != nil {
			name = spec.Name.Name
		} else if p, err := strconv.Unquote(spec.Path.Value); err == nil {
			name = path.Base(p)
		}
		if !was[name] || used[name] {
			continue
		}
		from, to := fset.Position(spec.Pos()).Offset, fset.Position(spec.End()).Offset
		out = append(out[:lineStart(out, from)], out[lineEnd(out, to):]...)
	}
	formatted, err := format.Source(out)
	if err != nil {
		return nil, errors.Wrapf(err, "format.Source(): %s after the cut", rel)
	}

	return formatted, nil
}

// selected lists the names a file selects from: the packages it reads, among them.
func selected(file *ast.File) map[string]bool {
	read := map[string]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if pkg, ok := sel.X.(*ast.Ident); ok {
				read[pkg.Name] = true
			}
		}

		return true
	})

	return read
}
