package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
)

// roleWriterMethods are the access.UserManager methods that change role membership.
var roleWriterMethods = map[string]bool{
	"AddUserRoles": true, "AddRoleUsers": true, "DeleteUserRoles": true, "DeleteRoleUsers": true,
}

// RoleWriters returns the lines of the file that assign or remove roles in the named
// auth's store: a role-writer call whose receiver reaches the auth's user manager through
// its accessor (<Name>()) or its variable (<name>Auth), a call handing that user manager
// to a function of the same file whose body calls a role writer, and the Roles of a
// deployment.Logins literal (the development bootstrap's) that answers that user manager,
// which the bootstrap gives the identities file's roles through. A file that cannot be
// parsed has none.
func RoleWriters(rel string, src []byte, authName string) []int {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, rel, src, parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	accessor := strings.ToUpper(authName[:1]) + authName[1:] + "(...)"
	variable := authName + "Auth"
	reaches := func(e ast.Expr) bool {
		text := exprText(e)

		return strings.Contains(text, accessor) || strings.Contains(text, variable+".")
	}

	// Functions of the file whose bodies call a role writer, by name.
	writerFuncs := map[string]bool{}
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Body == nil || fn.Recv != nil {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && roleWriterMethods[sel.Sel.Name] {
					writerFuncs[fn.Name.Name] = true
				}
			}

			return true
		})
	}

	logins := localImportName(f, deploymentImportPath)
	var lines []int
	ast.Inspect(f, func(n ast.Node) bool {
		if lit, ok := n.(*ast.CompositeLit); ok && logins != "" {
			for _, one := range loginsLiterals(lit, logins) {
				if kv := loginsRoles(one); kv != nil && answersReaching(kv.Value, reaches) {
					lines = append(lines, fset.Position(kv.Pos()).Line)
				}
			}

			return true
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		switch fun := call.Fun.(type) {
		case *ast.SelectorExpr:
			if roleWriterMethods[fun.Sel.Name] && reaches(fun.X) {
				lines = append(lines, fset.Position(call.Pos()).Line)
			}
		case *ast.Ident:
			if !writerFuncs[fun.Name] {
				return true
			}
			for _, arg := range call.Args {
				if reaches(arg) {
					lines = append(lines, fset.Position(call.Pos()).Line)

					break
				}
			}
		}

		return true
	})

	return lines
}

// loginsType is the deployment library's type of one list of the development identities,
// whose Roles answers the user manager the bootstrap gives the list's roles through.
const loginsType = "Logins"

// loginsLiterals are the deployment.Logins literals a composite literal is: itself, where
// its type is written, or its elements, which leave the type out, where it is a slice of
// them.
func loginsLiterals(lit *ast.CompositeLit, pkg string) []*ast.CompositeLit {
	if isDeploymentType(lit.Type, pkg, loginsType) {
		return []*ast.CompositeLit{lit}
	}
	slice, ok := lit.Type.(*ast.ArrayType)
	if !ok || !isDeploymentType(slice.Elt, pkg, loginsType) {
		return nil
	}
	var found []*ast.CompositeLit
	for _, elt := range lit.Elts {
		if one, ok := elt.(*ast.CompositeLit); ok && one.Type == nil {
			found = append(found, one)
		}
	}

	return found
}

// loginsRoles is the Roles key of a deployment.Logins literal, nil where it sets none.
func loginsRoles(lit *ast.CompositeLit) *ast.KeyValueExpr {
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "Roles" {
			return kv
		}
	}

	return nil
}

// answersReaching reports a value that reaches what reaches looks for: the expression
// itself, or, for a function literal, what one of its return statements answers.
func answersReaching(value ast.Expr, reaches func(ast.Expr) bool) bool {
	fn, ok := value.(*ast.FuncLit)
	if !ok {
		return reaches(value)
	}
	found := false
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if ret, ok := n.(*ast.ReturnStmt); ok {
			for _, result := range ret.Results {
				if reaches(result) {
					found = true
				}
			}
		}

		return !found
	})

	return found
}
