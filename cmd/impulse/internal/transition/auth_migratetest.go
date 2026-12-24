package transition

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"strconv"
	"strings"

	"github.com/go-playground/errors/v5"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/authpkg"
)

// The declarations of the base's migrate test that a second inviting auth changes: the
// line a release prints when somebody holds the role, and the preparation that gives the
// first auth a holder.
const (
	roleHeldConst  = "roleHeld"
	withHolderFunc = "withHolder"
)

// freshInvitationCase is the name of the base's case that proves a fresh invitation of
// the first auth's first administrator is refused while the environment has no mailbox.
const freshInvitationCase = "a fresh invitation while the environment has no mailbox is refused, and the run says what to give"

// The name of the case impulse add auth writes for an auth it adds is these around the
// auth's name (Auth.freshInvitationName).
const (
	freshInvitationPrefix = "a fresh invitation for the "
	freshInvitationSuffix = " auth while the environment has no mailbox is refused, and the run says what to give"
)

// namedCase is a case of TestExecute's table and its name.
type namedCase struct {
	lit  *ast.CompositeLit
	name string
}

// migrateSource is the migrate command's test parsed, for the edits impulse add auth
// makes to it on its syntax tree.
type migrateSource struct {
	src  []byte
	fset *token.FileSet
	file *ast.File
}

// offset is a position's offset in the file.
func (m *migrateSource) offset(pos token.Pos) int {
	return m.fset.Position(pos).Offset
}

// source is the text of a node as the file writes it.
func (m *migrateSource) source(n ast.Node) string {
	return string(m.src[m.offset(n.Pos()):m.offset(n.End())])
}

// cases is TestExecute's table of cases, each with its name; nil where the test has no
// such table. A case whose name is not one interpreted string literal is listed with an
// empty name.
func (m *migrateSource) cases() []namedCase {
	test := m.function("TestExecute")
	if test == nil {
		return nil
	}
	table := testTable(test)
	if table == nil {
		return nil
	}
	var cases []namedCase
	for _, elt := range table.Elts {
		element, ok := elt.(*ast.CompositeLit)
		if !ok {
			continue
		}
		c := namedCase{lit: element}
		if name := keyOf(element, "name"); name != nil {
			if lit, ok := name.Value.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				c.name, _ = strconv.Unquote(lit.Value)
			}
		}
		cases = append(cases, c)
	}

	return cases
}

// caseNamed is the case of TestExecute's table whose name is the one given, nil where the
// table holds no such case, or more than one.
func (m *migrateSource) caseNamed(want string) *ast.CompositeLit {
	var found *ast.CompositeLit
	for _, c := range m.cases() {
		if c.name != want {
			continue
		}
		if found != nil {
			return nil
		}
		found = c.lit
	}

	return found
}

// administratorSetting is the last statement of TestExecute that names an auth's first
// administrator, t.Setenv(<auth>.AdministratorVariable, <constant>), and the top-level
// declaration of the constant it names, as the base and impulse add auth write them;
// nils where the test names the first auth's address other than once, or names an
// auth's some other way.
func (m *migrateSource) administratorSetting(first string) (*ast.ExprStmt, *ast.GenDecl) {
	test := m.function("TestExecute")
	if test == nil {
		return nil, nil
	}
	var setting *ast.ExprStmt
	var address string
	firsts := 0
	for _, stmt := range test.Body.List {
		expr, ok := stmt.(*ast.ExprStmt)
		if !ok {
			continue
		}
		call, ok := expr.X.(*ast.CallExpr)
		if !ok || !isSelector(call.Fun, "t", "Setenv") || len(call.Args) != 2 {
			continue
		}
		variable, ok := call.Args[0].(*ast.SelectorExpr)
		if !ok || variable.Sel.Name != "AdministratorVariable" {
			continue
		}
		value, ok := call.Args[1].(*ast.Ident)
		if !ok {
			return nil, nil
		}
		if isSelector(variable, first, "AdministratorVariable") {
			firsts++
		}
		setting, address = expr, value.Name
	}
	if firsts != 1 {
		return nil, nil
	}
	for _, decl := range m.file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			value, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for _, name := range value.Names {
				if name.Name == address {
					return setting, gen
				}
			}
		}
	}

	return nil, nil
}

// lastFreshInvitation is the last of the cases that prove a fresh invitation is refused
// while the environment has no mailbox: the base's, for the first auth, and the one
// impulse add auth writes for each auth it adds; nil where the base's is not in the
// table once.
func (m *migrateSource) lastFreshInvitation() *ast.CompositeLit {
	if m.caseNamed(freshInvitationCase) == nil {
		return nil
	}
	var last *ast.CompositeLit
	for _, c := range m.cases() {
		if c.name == freshInvitationCase || strings.HasPrefix(c.name, freshInvitationPrefix) && strings.HasSuffix(c.name, freshInvitationSuffix) {
			last = c.lit
		}
	}

	return last
}

// holdMigrateTest brings the migrate command's test to a release that invites the added
// auth's first administrator too, so the application the command leaves passes its own
// tests. The test is the application's own file, changed on its syntax tree where it is
// as the command writes it and nowhere else. The base's test, which declares roleHeld and
// withHolder, names the first auth's first administrator and gives the auth a holder of
// the Super Administrator role in the cases whose release goes to its end; it now names
// the added auth's first administrator too, proves a fresh invitation for it, and gives
// it a holder in those cases, which expect the line a release prints for each auth. The
// test of a start whose directory gives every role proves that a release invites nobody;
// a release now stops for the added auth's first administrator, so the case says that.
// Either way the test names the added auth's package, which it then imports. It returns
// what it did, or nothing where the test is neither.
func (au Auth) holdMigrateTest(a *app.App, src *authSource) (did string, err error) {
	data, mode, err := readFile(a, migrateTest)
	if err != nil {
		return "", err
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, migrateTest, data, parser.ParseComments)
	if err != nil {
		return "", errors.Wrapf(err, "parser.ParseFile(): %s", migrateTest)
	}
	m := &migrateSource{src: data, fset: fset, file: file}
	var edits []treeEdit
	if held, holder := m.roleHeld(), m.function(withHolderFunc); held != nil && holder != nil {
		edits, did = au.holderCases(m, held, holder, src)
	} else {
		edits, did = au.directoryCases(m, src)
	}
	if did == "" {
		return "", nil
	}
	written, err := applyEdits(migrateTest, data, edits)
	if err != nil {
		return "", err
	}
	written, err = app.AddImport(migrateTest, written, path.Join(modulePath(a), src.AuthDir, au.Name))
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(a.Abs(migrateTest), written, mode); err != nil {
		return "", errors.Wrap(err, "os.WriteFile()")
	}

	return did, nil
}

// roleHeld is the value the file's top-level constant roleHeld is declared with, nil
// where it declares none.
func (m *migrateSource) roleHeld() ast.Expr {
	for _, decl := range m.file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			value, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, name := range value.Names {
				if name.Name == roleHeldConst && i < len(value.Values) {
					return value.Values[i]
				}
			}
		}
	}

	return nil
}

// function is the file's top-level function of the name, with no receiver, nil where it
// declares none.
func (m *migrateSource) function(name string) *ast.FuncDecl {
	for _, decl := range m.file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == name && fn.Body != nil {
			return fn
		}
	}

	return nil
}

// isPreparation reports a function that takes the parameters a case's preparation takes,
// (t *testing.T, db *initiator.SpannerDB), and answers nothing.
func isPreparation(fn *ast.FuncDecl) bool {
	if fn.Type.Results != nil && len(fn.Type.Results.List) > 0 {
		return false
	}
	params := fn.Type.Params.List
	if len(params) != 2 || len(params[0].Names) != 1 || len(params[1].Names) != 1 {
		return false
	}
	isPointerTo := func(expr ast.Expr, pkg, name string) bool {
		star, ok := expr.(*ast.StarExpr)

		return ok && isSelector(star.X, pkg, name)
	}

	return params[0].Names[0].Name == "t" && isPointerTo(params[0].Type, "testing", "T") &&
		params[1].Names[0].Name == "db" && isPointerTo(params[1].Type, "initiator", "SpannerDB")
}

// preparationSource is the source of the preparation's body and of the body of each of
// the file's functions it calls by name: where the first auth is given a holder, through
// the account the preparation it builds on gives it.
func (m *migrateSource) preparationSource(fn *ast.FuncDecl) string {
	bodies := []string{m.source(fn.Body)}
	for _, stmt := range fn.Body.List {
		expr, ok := stmt.(*ast.ExprStmt)
		if !ok {
			continue
		}
		call, ok := expr.X.(*ast.CallExpr)
		if !ok {
			continue
		}
		if name, ok := call.Fun.(*ast.Ident); ok {
			if called := m.function(name.Name); called != nil && called != fn {
				bodies = append(bodies, m.source(called.Body))
			}
		}
	}

	return strings.Join(bodies, "\n")
}

// holderCases names the added auth's first administrator where the base's test names the
// first auth's, proves a fresh invitation for it, and gives the added auth a holder of the
// role wherever a case gives the first auth one; or it does nothing where the test is not
// as the base writes it: TestExecute names the first auth's address once, and every
// auth's by a constant; its table holds the case of a fresh invitation while the
// environment has no mailbox; roleHeld's value is one interpreted string literal that
// holds the first auth's line; and withHolder is a preparation that gives the first
// auth's account the role. The added auth's address is set after the last auth's, from a
// constant declared after that auth's with the words the command names the added auth's
// first administrator by; the case of its fresh invitation follows the last of those
// cases; the literal gains the added auth's line, withHolder calls the added auth's
// helper last, and the helper is appended to the file.
func (au Auth) holderCases(m *migrateSource, held ast.Expr, holder *ast.FuncDecl, src *authSource) (edits []treeEdit, did string) {
	setting, address := m.administratorSetting(src.Name)
	if setting == nil {
		return nil, ""
	}
	fresh := m.lastFreshInvitation()
	if fresh == nil {
		return nil, ""
	}
	line := "Somebody holds the Super Administrator role in the %s auth: no first administrator invited\n"
	lit, ok := held.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING || !strings.HasPrefix(lit.Value, `"`) {
		return nil, ""
	}
	if value, err := strconv.Unquote(lit.Value); err != nil || !strings.Contains(value, fmt.Sprintf(line, src.Name)) {
		return nil, ""
	}
	if !isPreparation(holder) {
		return nil, ""
	}
	body := m.preparationSource(holder)
	for _, anchor := range []string{
		fmt.Sprintf("spanner.Insert(%q, ", src.Pascal+"SessionUsers"),
		fmt.Sprintf("openData(t).%s().Access().UserManager()", src.Pascal),
		"accesstypes.User(someone), accesstypes.SuperAdministrator)",
	} {
		if !strings.Contains(body, anchor) {
			return nil, ""
		}
	}
	helper := "with" + au.Pascal() + "Holder"
	quoted := strconv.Quote(fmt.Sprintf(line, au.Name))
	// The added auth's line, escaped as the literal writes it, before its closing quote;
	// the helper's call as withHolder's last statement; and the helper at the file's end.
	added := inserted(m.offset(lit.End())-1, quoted[1:len(quoted)-1])
	call := inserted(m.offset(holder.Body.Rbrace), "\t"+helper+"(t, db)\n")
	if n := len(holder.Body.List); n > 0 {
		call = inserted(m.offset(holder.Body.List[n-1].End()), "\n\t"+helper+"(t, db)")
	}
	addressName, invitationName := au.Name+"Address", au.Name+"Invitation"
	edits = append(make([]treeEdit, 0, 6),
		inserted(m.offset(setting.End()), fmt.Sprintf("\n\tt.Setenv(%s.AdministratorVariable, %s)", au.Name, addressName)),
		inserted(m.offset(address.End()), fmt.Sprintf(`

// The %[1]s auth's first administrator: the address the foothold's setting names for
// it, as a deployment supplies it, and the words the command names it by.
const (
	%[2]s = %[3]q
	%[4]s = %[5]q
)`, au.Name, addressName, au.Name+"-administrator@lakeside.example", invitationName, fmt.Sprintf("the %s auth's first administrator (%s)", au.Name, authpkg.AdministratorVariable(au.Name)))),
		inserted(m.offset(fresh.End()), fmt.Sprintf(`,
		{
			name:     %[1]q,
			prepare:  migrated,
			args:     []string{"-reinvite-administrator", %[2]s.Name},
			wantCode: exitFailed,
			wantErr:  noMailbox,
			wantAlso: []string{%[3]s, mailboxHandStep},
			after:    nobodyInvited,
		}`, au.freshInvitationName(), au.Name, invitationName)),
		added, call, inserted(len(m.src), fmt.Sprintf(`
// %[1]s gives the %[2]s auth one user who holds the Super Administrator role, on the
// database withHolder migrated: somebody administers that auth too, so a release invites
// nobody to it and goes to its end.
func %[1]s(t *testing.T, db *initiator.SpannerDB) {
	t.Helper()

	mutation := spanner.Insert(%[3]q, []string{"Id", "Username", "CreatedAt"}, []any{someone, "someone", spanner.CommitTimestamp})
	if _, err := db.Apply(t.Context(), []*spanner.Mutation{mutation}); err != nil {
		t.Fatalf("spanner.Client.Apply() error = %%v", err)
	}
	manager := openData(t).%[4]s().Access().UserManager()
	if err := manager.AddUserRoles(t.Context(), accesstypes.GlobalPolicyScope(), accesstypes.User(someone), accesstypes.SuperAdministrator); err != nil {
		t.Fatalf("access.UserManager.AddUserRoles() error = %%v", err)
	}
}
`, helper, au.Name, au.Pascal()+"SessionUsers", au.Pascal())))

	return edits, fmt.Sprintf("%s: the test names the %s auth's first administrator (%s, %s) as it names the %s auth's, and a case proves that a fresh invitation for it is refused while the environment has no mailbox; the cases that give the %s auth a holder of the Super Administrator role give the %s auth one too (%s), and expect the line a release prints for each auth, since a release now invites the %s auth's first administrator and stops while nobody of the auth holds the role and %s names no address", migrateTest, au.Name, authpkg.AdministratorVariable(au.Name), addressName, src.Name, src.Name, au.Name, helper, au.Name, authpkg.AdministratorVariable(au.Name))
}

// freshInvitationName is the name of the case impulse add auth writes for the auth it
// adds: its fresh invitation is refused while the environment has no mailbox.
func (au Auth) freshInvitationName() string {
	return freshInvitationPrefix + au.Name + freshInvitationSuffix
}

// directoryCases says the case of a start whose directory gives every role for an
// application that now has an auth that invites one: in the table of TestExecute, the
// one case named as the start's template names it gains the release's refusal (the
// code, the error and the added auth's variable, after its args) under a name that says
// so. It changes nothing where the test holds no such case, or more than one.
func (au Auth) directoryCases(m *migrateSource, src *authSource) (edits []treeEdit, did string) {
	found := m.caseNamed(fmt.Sprintf("the migrations with the seed apply every schema and data migration and invite nobody: the %s auth's directory gives every role", src.Name))
	if found == nil {
		return nil, ""
	}
	args := keyOf(found, "args")
	if args == nil {
		return nil, ""
	}
	name := keyOf(found, "name").Value
	renamed := fmt.Sprintf("the migrations with the seed apply every schema and data migration; nobody is invited to the %[1]s auth, whose directory gives every role, and the release stops for the %[2]s auth's first administrator, whom nobody names", src.Name, au.Name)
	refusal := []string{"wantCode: exitFailed", fmt.Sprintf("wantErr: %q", "no first administrator is named"), fmt.Sprintf("wantAlso: []string{%s.AdministratorVariable}", au.Name)}
	// Each key on a line of its own where the case's keys are, on the line of args where
	// the case is written on one line.
	space := "\n"
	if m.fset.Position(found.Rbrace).Line == m.fset.Position(args.End()).Line {
		space = " "
	}
	edits = []treeEdit{
		{start: m.offset(name.Pos()), end: m.offset(name.End()), text: strconv.Quote(renamed)},
		inserted(m.offset(args.End()), ","+space+strings.Join(refusal, ","+space)),
	}

	return edits, fmt.Sprintf("%s: the case that proved a release invites nobody now proves it stops for the %s auth's first administrator while %s names no address, since the %s auth invites a first administrator and the %s auth's directory gives every role", migrateTest, au.Name, authpkg.AdministratorVariable(au.Name), au.Name, src.Name)
}
