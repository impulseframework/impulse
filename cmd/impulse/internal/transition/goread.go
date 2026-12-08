package transition

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"

	"github.com/go-playground/errors/v5"
)

// localStructOf reads, in the body of the top-level function, the first short declaration
// of the one variable whose right side is an empty literal of a named type taken by address
// (env := &T{}), and answers the type's name; "" where the function or the declaration is
// not there, or the file does not parse.
func localStructOf(rel string, src []byte, function, variable string) string {
	fd := topLevelFunc(rel, src, function)
	if fd == nil {
		return ""
	}
	name := ""
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		if name != "" {
			return false
		}
		assign, ok := n.(*ast.AssignStmt)
		if !ok || assign.Tok != token.DEFINE || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
			return true
		}
		if id, ok := assign.Lhs[0].(*ast.Ident); !ok || id.Name != variable {
			return true
		}
		if typeName, ok := emptyLiteralAddress(assign.Rhs[0]); ok {
			name = typeName
		}

		return true
	})

	return name
}

// emptyLiteralAddress reads &T{}: the address of a literal of a named type with no
// elements, and answers the type's name.
func emptyLiteralAddress(expr ast.Expr) (string, bool) {
	unary, ok := expr.(*ast.UnaryExpr)
	if !ok || unary.Op != token.AND {
		return "", false
	}
	lit, ok := unary.X.(*ast.CompositeLit)
	if !ok || len(lit.Elts) != 0 {
		return "", false
	}
	id, ok := lit.Type.(*ast.Ident)
	if !ok {
		return "", false
	}

	return id.Name, true
}

// topLevelFunc parses the file and finds its top-level function of the name, nil where
// the file does not parse or declares none with a body.
func topLevelFunc(rel string, src []byte, function string) *ast.FuncDecl {
	file, err := parser.ParseFile(token.NewFileSet(), rel, src, parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	for _, d := range file.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Recv == nil && fd.Name.Name == function && fd.Body != nil {
			return fd
		}
	}

	return nil
}

// readsAfterBuilding reports whether, in the body of the top-level function, a top-level
// statement that declares the variable in its init (if v := ...; ...) stands after the one
// that builds the type's literal: false where either is not there.
func readsAfterBuilding(rel string, src []byte, function, typeName, variable string) bool {
	fd := topLevelFunc(rel, src, function)
	if fd == nil {
		return false
	}
	built, read := -1, -1
	for i, stmt := range fd.Body.List {
		if built < 0 && buildsLiteral(stmt, typeName) {
			built = i
		}
		if read < 0 && declaresInInit(stmt, variable) {
			read = i
		}
	}

	return built >= 0 && read > built
}

// buildsLiteral reports whether the statement builds a literal of the named type taken by
// address (&T{...}) anywhere in it.
func buildsLiteral(stmt ast.Stmt, typeName string) bool {
	found := false
	ast.Inspect(stmt, func(n ast.Node) bool {
		unary, ok := n.(*ast.UnaryExpr)
		if found || !ok || unary.Op != token.AND {
			return !found
		}
		if lit, ok := unary.X.(*ast.CompositeLit); ok {
			if id, ok := lit.Type.(*ast.Ident); ok && id.Name == typeName {
				found = true
			}
		}

		return !found
	})

	return found
}

// declaresInInit reports whether the statement is an if whose init declares the variable.
func declaresInInit(stmt ast.Stmt, variable string) bool {
	ifStmt, ok := stmt.(*ast.IfStmt)
	if !ok {
		return false
	}
	assign, ok := ifStmt.Init.(*ast.AssignStmt)
	if !ok || assign.Tok != token.DEFINE {
		return false
	}
	for _, lhs := range assign.Lhs {
		if id, ok := lhs.(*ast.Ident); ok && id.Name == variable {
			return true
		}
	}

	return false
}

// identOrSelector reports whether the expression is an identifier or a selector of
// identifiers (db.ResourceClient), the value a literal gives a field from a variable.
func identOrSelector(text string) bool {
	expr, err := parser.ParseExpr(text)
	if err != nil {
		return false
	}
	for {
		switch e := expr.(type) {
		case *ast.Ident:
			return true
		case *ast.SelectorExpr:
			expr = e.X
		default:
			return false
		}
	}
}

// methodRange finds a method of the type (a pointer or a value receiver) by its declaration:
// the byte range from its doc comment, where it has one, to its end. It answers false where
// the file does not parse or declares no such method.
func methodRange(rel string, src []byte, recvType, name string) (start, end int, ok bool) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, rel, src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return 0, 0, false
	}
	for _, d := range file.Decls {
		fd, isFunc := d.(*ast.FuncDecl)
		if !isFunc || fd.Name.Name != name || receiverType(fd) != recvType {
			continue
		}
		from := fd.Pos()
		if fd.Doc != nil {
			from = fd.Doc.Pos()
		}

		return fset.Position(from).Offset, fset.Position(fd.End()).Offset, true
	}

	return 0, 0, false
}

// ifStatementRange finds, among the top-level statements of the function's own block, the
// if statement whose source text is the text (blanks before and after it aside), and answers
// its byte range.
func ifStatementRange(rel string, src []byte, function, text string) (start, end int, ok bool, err error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, rel, src, parser.SkipObjectResolution)
	if err != nil {
		return 0, 0, false, errors.Wrap(err, "parser.ParseFile()")
	}
	want := strings.TrimSpace(text)
	for _, d := range file.Decls {
		fd, isFunc := d.(*ast.FuncDecl)
		if !isFunc || fd.Recv != nil || fd.Name.Name != function || fd.Body == nil {
			continue
		}
		for _, stmt := range fd.Body.List {
			if _, isIf := stmt.(*ast.IfStmt); !isIf {
				continue
			}
			from, to := fset.Position(stmt.Pos()).Offset, fset.Position(stmt.End()).Offset
			if string(src[from:to]) == want {
				return from, to, true, nil
			}
		}
	}

	return 0, 0, false, nil
}

// sessionPermissions is the return statement of a function of the file that answers a
// session's permissions from the App's one engine, as the base's UserPermissions does:
// return <x>.SessionPermissions(<request>.Context(), <receiver>.<engine>.ForUser,
// <x>.<y>.ForRole, ...). It answers the statement, its request and receiver, and the
// arguments to replace, nil where the file has none.
type sessionPermissions struct {
	ret               *ast.ReturnStmt
	request, receiver string
	forUser, forRole  ast.Expr
}

// findSessionPermissions reads the file for the return statement sessionPermissions names,
// whose engine is the App's field engine; it also reports whether the file calls a method
// named engine.
func findSessionPermissions(file *ast.File, engine string) (found *sessionPermissions, callsEngine bool) {
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			if sel, ok := n.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "engine" {
				callsEngine = true
			}
		case *ast.ReturnStmt:
			if found == nil {
				found = sessionPermissionsOf(n, engine)
			}
		}

		return true
	})

	return found, callsEngine
}

// sessionPermissionsOf reads one return statement as sessionPermissions names it, nil where
// it is not one.
func sessionPermissionsOf(ret *ast.ReturnStmt, engine string) *sessionPermissions {
	if len(ret.Results) == 0 {
		return nil
	}
	call, ok := ret.Results[0].(*ast.CallExpr)
	if !ok || len(call.Args) < 3 {
		return nil
	}
	if sel, ok := call.Fun.(*ast.SelectorExpr); !ok || sel.Sel.Name != "SessionPermissions" {
		return nil
	}
	ctx, ok := call.Args[0].(*ast.CallExpr)
	if !ok || len(ctx.Args) != 0 {
		return nil
	}
	ctxSel, ok := ctx.Fun.(*ast.SelectorExpr)
	if !ok || ctxSel.Sel.Name != "Context" {
		return nil
	}
	request, ok := ctxSel.X.(*ast.Ident)
	if !ok {
		return nil
	}
	receiver, field := fieldSelector(call.Args[1], "ForUser")
	if receiver == "" || field != engine {
		return nil
	}
	if x, _ := fieldSelector(call.Args[2], "ForRole"); x == "" {
		return nil
	}

	return &sessionPermissions{ret: ret, request: request.Name, receiver: receiver, forUser: call.Args[1], forRole: call.Args[2]}
}

// fieldSelector reads <x>.<field>.<last> and answers x and field, "" where the expression is
// not one.
func fieldSelector(expr ast.Expr, last string) (x, field string) {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != last {
		return "", ""
	}
	inner, ok := sel.X.(*ast.SelectorExpr)
	if !ok {
		return "", ""
	}
	id, ok := inner.X.(*ast.Ident)
	if !ok {
		return "", ""
	}

	return id.Name, inner.Sel.Name
}

// fieldOfLocalType reads the struct the file declares under structName and answers the name
// of its first named field whose type is the file's own type typeName or a pointer to it;
// "" where there is none or the file does not parse.
func fieldOfLocalType(rel string, src []byte, structName, typeName string) string {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, rel, src, parser.SkipObjectResolution)
	if err != nil {
		return ""
	}
	for _, d := range file.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.TYPE {
			continue
		}
		for _, spec := range gd.Specs {
			ts, ok := spec.(*ast.TypeSpec)
			if !ok || ts.Name.Name != structName {
				continue
			}
			st, ok := ts.Type.(*ast.StructType)
			if !ok {
				return ""
			}
			for _, f := range st.Fields.List {
				if len(f.Names) > 0 && receiverTypeName(f.Type) == typeName {
					return f.Names[0].Name
				}
			}

			return ""
		}
	}

	return ""
}

// typeDeclEnd answers the offset where the declaration of the named type ends, -1 where the
// file declares no such type.
func typeDeclEnd(fset *token.FileSet, file *ast.File, name string) int {
	for _, d := range file.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.TYPE {
			continue
		}
		for _, spec := range gd.Specs {
			if ts, ok := spec.(*ast.TypeSpec); ok && ts.Name.Name == name {
				return fset.Position(gd.End()).Offset
			}
		}
	}

	return -1
}
