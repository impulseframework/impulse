package transition

import (
	"go/ast"
	"go/parser"
	"go/token"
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
