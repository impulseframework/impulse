package transition

import (
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/impulseframework/impulse/cmd/impulse/internal/names"
)

// The names a copy of an auth's wiring reads: its Settings type and the keys of the pages
// its people sign in on.
const (
	settingsName    = "Settings"
	loginURLKey     = "LoginURL"
	mailLoginURLKey = "MailLoginURL"
)

// snippet is Go text parsed on its own inside a head that makes it a file, so a node's
// offset less the head's length is its offset in the text, and the edits made at nodes'
// positions.
type snippet struct {
	text  string
	head  int
	fset  *token.FileSet
	file  *ast.File
	edits []snippetEdit
}

// snippetEdit replaces the text from start up to end.
type snippetEdit struct {
	start, end int
	text       string
}

// parseSnippet parses the text after the head and before the tail, nil where it does not
// parse.
func parseSnippet(head, text, tail string) *snippet {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", head+text+tail, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil
	}

	return &snippet{text: text, head: len(head), fset: fset, file: file}
}

// off is a position's offset in the text.
func (s *snippet) off(pos token.Pos) int {
	return s.fset.Position(pos).Offset - s.head
}

// replace writes the text in place of the node.
func (s *snippet) replace(n ast.Node, text string) {
	s.edits = append(s.edits, snippetEdit{start: s.off(n.Pos()), end: s.off(n.End()), text: text})
}

// cut takes out the text from start up to end, offsets in the text.
func (s *snippet) cut(start, end int) {
	s.edits = append(s.edits, snippetEdit{start: start, end: end})
}

// cutRuns takes out the listed elements of a list, each run of them with the comma that
// joined it to the elements kept: from the end of the kept element before it, or, where it
// leads the list, up to the kept element after it, or, where nothing is kept, everything
// between the list's brackets.
func cutRuns[T ast.Node](s *snippet, elems []T, cut func(i int) bool, open, closing token.Pos) {
	for i := 0; i < len(elems); {
		if !cut(i) {
			i++

			continue
		}
		last := i
		for last+1 < len(elems) && cut(last+1) {
			last++
		}
		switch {
		case i > 0:
			s.cut(s.off(elems[i-1].End()), s.off(elems[last].End()))
		case last+1 < len(elems):
			s.cut(s.off(elems[i].Pos()), s.off(elems[last+1].Pos()))
		default:
			s.cut(s.off(open)+1, s.off(closing))
		}
		i = last + 1
	}
}

// result is the text with the edits made; an edit inside one made already, a rename in a
// cut element, is not made.
func (s *snippet) result() string {
	edits := slices.Clone(s.edits)
	slices.SortStableFunc(edits, func(a, b snippetEdit) int {
		if a.start != b.start {
			return a.start - b.start
		}

		return b.end - a.end
	})
	var b strings.Builder
	at := 0
	for _, e := range edits {
		if e.start < at {
			continue
		}
		b.WriteString(s.text[at:e.start])
		b.WriteString(e.text)
		at = e.end
	}
	b.WriteString(s.text[at:])

	return b.String()
}

// authCopy is how the first auth's wiring is copied for the new auth: the first auth's name
// and the name the data level imports its package under, the new auth's name, whether a
// tenant is made through the new auth, its login page and the field of its site's address.
type authCopy struct {
	from, pkg, to string
	makes         bool
	page, address string
}

// construction finds the first auth's construction in the data level's
// NewDataConfiguration, "<v>, err := <pkg>.New(...)" and the "if err != nil" directly
// after it, statements of the function's own block, and answers its text as the new auth's
// copy reads, and the variable a call of the first auth's settings method is made on among
// New's arguments ("" where it makes none). It answers false where there is no such pair.
func (c *authCopy) construction(rel string, src []byte) (text, receiver string, ok bool) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, rel, src, parser.SkipObjectResolution)
	if err != nil {
		return "", "", false
	}
	var fd *ast.FuncDecl
	for _, d := range file.Decls {
		if f, isFunc := d.(*ast.FuncDecl); isFunc && f.Recv == nil && f.Name.Name == dataConstructor && f.Body != nil {
			fd = f
		}
	}
	if fd == nil {
		return "", "", false
	}
	variable := ""
	for i, stmt := range fd.Body.List {
		if variable = c.constructs(stmt); variable == "" {
			continue
		}
		if i+1 >= len(fd.Body.List) || !checksErr(fd.Body.List[i+1]) {
			return "", "", false
		}
		from, to := fset.Position(stmt.Pos()).Offset, fset.Position(fd.Body.List[i+1].End()).Offset
		lines := strings.Split(string(src[from:to]), "\n")
		for j := range lines {
			lines[j] = strings.TrimPrefix(lines[j], "\t")
		}
		text = strings.Join(lines, "\n")

		break
	}
	if variable == "" {
		return "", "", false
	}
	s := parseSnippet("package p\n\nfunc _() {\n", text, "\n}\n")
	if s == nil {
		return "", "", false
	}
	receiver = c.edit(s, variable, false)

	return s.result(), receiver, true
}

// constructs answers the variable of a statement "<v>, err := <pkg>.New(...)", "" for any
// other statement.
func (c *authCopy) constructs(stmt ast.Stmt) string {
	assign, ok := stmt.(*ast.AssignStmt)
	if !ok || assign.Tok != token.DEFINE || len(assign.Lhs) != 2 || len(assign.Rhs) != 1 {
		return ""
	}
	v, ok := assign.Lhs[0].(*ast.Ident)
	if e, isErr := assign.Lhs[1].(*ast.Ident); !ok || !isErr || e.Name != "err" {
		return ""
	}
	call, ok := assign.Rhs[0].(*ast.CallExpr)
	if !ok {
		return ""
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "New" {
		return ""
	}
	if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != c.pkg {
		return ""
	}

	return v.Name
}

// checksErr reports whether the statement is "if err != nil { ... }".
func checksErr(stmt ast.Stmt) bool {
	ifStmt, ok := stmt.(*ast.IfStmt)
	if !ok || ifStmt.Init != nil {
		return false
	}
	cond, ok := ifStmt.Cond.(*ast.BinaryExpr)
	if !ok || cond.Op != token.NEQ {
		return false
	}
	x, xOK := cond.X.(*ast.Ident)
	y, yOK := cond.Y.(*ast.Ident)

	return xOK && yOK && x.Name == "err" && y.Name == nilValue
}

// method answers the copy of the first auth's settings method, its doc comment kept word
// for word, as the new auth's reads: its name, the package's name in every selector, the
// maker of a tenant's parameter and element cut where no tenant is made through the new
// auth, the first auth's directory registrations and their login page cut from the Settings
// literal, and the mailed links' page and address. The text comes back as it is where it
// does not parse.
func (c *authCopy) method(text string) string {
	s := parseSnippet(methodHeader, text, "")
	if s == nil || len(s.file.Decls) != 1 {
		return text
	}
	fd, ok := s.file.Decls[0].(*ast.FuncDecl)
	if !ok {
		return text
	}
	s.replace(fd.Name, c.to+settingsName)
	if fd.Doc != nil {
		s.replace(fd.Doc, c.comment(s.text[s.off(fd.Doc.Pos()):s.off(fd.Doc.End())]))
	}
	if params := fd.Type.Params; !c.makes && params != nil {
		cutRuns(s, params.List, func(i int) bool { return isTenantMaker(params.List[i].Type) }, params.Opening, params.Closing)
	}
	c.edit(s, "", true)

	return s.result()
}

// makerCommentRE is the paragraph of a settings method's comment on the maker of a tenant,
// with every comment line after it, as the skeletons write it.
var makerCommentRE = regexp.MustCompile(`(?m)^//\n// tenants is what makes a tenant[^\n]*\n(?://[^\n]*\n)*`)

// comment is the copied settings method's doc comment, renamed as the base commit renamed
// it: the first auth's name is the new auth's, and, where no tenant is made through the new
// auth, its paragraph on the maker of a tenant is cut with the comment lines after it.
func (c *authCopy) comment(doc string) string {
	doc = names.Rename(doc, c.from, c.to)
	if c.makes {
		return doc
	}

	return strings.TrimSuffix(makerCommentRE.ReplaceAllString(doc+"\n", ""), "\n")
}

// edit makes the edits a copy of the first auth's wiring takes, everywhere in the snippet:
// the variable named the new auth's (where one is given), the package's name in every
// selector, the error's "<from>.New()", the settings method's call, the maker of a tenant
// cut where no tenant is made through the new auth, and, in a Settings literal, the login
// page and the site's address. It answers the variable the settings method is called on, ""
// where it is not called. In a settings method's copy (method), the first auth's directory
// registrations and their login page are cut from the Settings literal too.
func (c *authCopy) edit(s *snippet, variable string, method bool) (receiver string) {
	selected := map[*ast.Ident]bool{}
	ast.Inspect(s.file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			selected[n.Sel] = true
			if x, ok := n.X.(*ast.Ident); ok && x.Name == c.pkg {
				s.replace(x, c.to)
			}
		case *ast.Ident:
			if variable != "" && n.Name == variable && !selected[n] {
				s.replace(n, c.to+"Auth")
			}
		case *ast.BasicLit:
			if n.Kind == token.STRING && n.Value == strconv.Quote(c.from+".New()") {
				s.replace(n, strconv.Quote(c.to+".New()"))
			}
		case *ast.CallExpr:
			receiver = c.call(s, n, receiver)
		case *ast.CompositeLit:
			if isSettingsOf(n.Type, c.pkg) {
				c.settingsLiteral(s, n, method)
			}
		}

		return true
	})

	return receiver
}

// call renames a call of the first auth's settings method and answers the variable it is
// called on, and cuts the maker of a tenant from the call's arguments where no tenant is
// made through the new auth.
func (c *authCopy) call(s *snippet, call *ast.CallExpr, receiver string) string {
	if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == c.from+settingsName {
		s.replace(sel.Sel, c.to+settingsName)
		if x, ok := sel.X.(*ast.Ident); ok && receiver == "" {
			receiver = x.Name
		}
	}
	if !c.makes {
		cutRuns(s, call.Args, func(i int) bool {
			inner, ok := call.Args[i].(*ast.CallExpr)

			return ok && makerName.MatchString(calledName(inner.Fun))
		}, call.Lparen, call.Rparen)
	}

	return receiver
}

// settingsLiteral makes the edits of the first auth's Settings literal: the maker of a
// tenant cut where no tenant is made through the new auth, and in a settings method's copy
// the directory registrations and their login page, all in one cut so neighbors join
// right; the login page its people sign in on as LoginURL and as the path the mailed links
// open, and the field of its site's address as the address those links are joined to.
func (c *authCopy) settingsLiteral(s *snippet, lit *ast.CompositeLit, method bool) {
	cutRuns(s, lit.Elts, func(i int) bool {
		kv, ok := lit.Elts[i].(*ast.KeyValueExpr)
		if !ok {
			return false
		}

		return !c.makes && keyName(kv) == makerAccessor || method && (keyName(kv) == loginURLKey || c.isRegistration(kv.Value))
	}, lit.Lbrace, lit.Rbrace)
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		switch keyName(kv) {
		case loginURLKey:
			if value, ok := kv.Value.(*ast.BasicLit); ok && value.Kind == token.STRING && c.page != "" {
				s.replace(value, strconv.Quote(c.page))
			}
		case mailLoginURLKey:
			if last := lastString(kv.Value); last != nil && c.page != "" && strings.HasPrefix(last.Value, `"/`) {
				s.replace(last, strconv.Quote(c.page))
			}
			if sel := addressSelector(kv.Value); sel != nil && c.address != "" {
				s.replace(sel.Sel, c.address)
			}
		}
	}
}

// isRegistration reports whether a Settings element's value is one of the first auth's
// directory registrations: a literal, or its address, of a type <pkg>.<X>Settings.
func (c *authCopy) isRegistration(value ast.Expr) bool {
	if unary, ok := value.(*ast.UnaryExpr); ok && unary.Op == token.AND {
		value = unary.X
	}
	lit, ok := value.(*ast.CompositeLit)
	if !ok {
		return false
	}
	sel, ok := lit.Type.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name == settingsName || !strings.HasSuffix(sel.Sel.Name, settingsName) {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)

	return ok && pkg.Name == c.pkg
}

// isTenantMaker reports whether a parameter's type is identity.TenantMaker.
func isTenantMaker(typ ast.Expr) bool {
	sel, ok := typ.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "TenantMaker" {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)

	return ok && pkg.Name == "identity"
}

// keyName is a keyed element's key, "" where it is not a name.
func keyName(kv *ast.KeyValueExpr) string {
	if id, ok := kv.Key.(*ast.Ident); ok {
		return id.Name
	}

	return ""
}
