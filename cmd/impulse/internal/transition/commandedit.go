package transition

import (
	"bytes"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/go-playground/errors/v5"

	"github.com/impulseframework/impulse/app"
)

// deploymentImport is the library package an application's pkg/deploy declares its
// migrate command with (deployment.Command).
const deploymentImport = "github.com/impulseframework/impulse/deployment"

// commandSource is a Go file of the application parsed for the composite literal of one
// of the library's types it holds, the Command of pkg/deploy or the Bootstrap of
// cmd/bootstrap: what impulse add auth, a directory start and impulse add and remove site
// edit, each on the file's syntax tree.
type commandSource struct {
	rel  string
	src  []byte
	fset *token.FileSet
	file *ast.File
	// lit is the literal, nil where the file holds none.
	lit *ast.CompositeLit
}

// parseCommandSource parses a file and finds the first composite literal of the library's
// Command in it: the type Command, with or without its type argument, of the package the
// file imports the deployment library as, behind & or not.
func parseCommandSource(rel string, src []byte) (*commandSource, error) {
	return parseDeploymentLiteral(rel, src, "Command")
}

// parseDeploymentLiteral parses a file and finds the first composite literal of the
// library's type of the name in it, as parseCommandSource finds the Command.
func parseDeploymentLiteral(rel string, src []byte, typeName string) (*commandSource, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, rel, src, parser.ParseComments)
	if err != nil {
		return nil, errors.Wrapf(err, "parser.ParseFile(): %s", rel)
	}
	c := &commandSource{rel: rel, src: src, fset: fset, file: file}
	name := importedAs(file, deploymentImport)
	if name == "" {
		return c, nil
	}
	ast.Inspect(file, func(n ast.Node) bool {
		if c.lit != nil {
			return false
		}
		if lit, ok := n.(*ast.CompositeLit); ok && isDeploymentType(lit.Type, name, typeName) {
			c.lit = lit

			return false
		}

		return true
	})

	return c, nil
}

// importedAs is the name a file imports a package path under, its alias or the path's
// last element, empty where it does not import it.
func importedAs(file *ast.File, importPath string) string {
	if spec := importSpec(file, importPath); spec != nil {
		return importName(spec, importPath)
	}

	return ""
}

// importSpec is the file's import of a package path, nil where it does not import it.
func importSpec(file *ast.File, importPath string) *ast.ImportSpec {
	for _, spec := range file.Imports {
		if p, err := strconv.Unquote(spec.Path.Value); err == nil && p == importPath {
			return spec
		}
	}

	return nil
}

// isDeploymentType reports a composite literal's type written as the library's type of the
// name, with or without its type argument, qualified by the name the file imports the
// library as.
func isDeploymentType(expr ast.Expr, pkg, typeName string) bool {
	if index, ok := expr.(*ast.IndexExpr); ok {
		expr = index.X
	}
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != typeName {
		return false
	}
	id, ok := sel.X.(*ast.Ident)

	return ok && id.Name == pkg
}

// field is the value of a key of the literal, nil where the literal sets none.
func (c *commandSource) field(key string) *ast.KeyValueExpr {
	if c.lit == nil {
		return nil
	}

	return keyOf(c.lit, key)
}

// text is an expression as gofmt writes it.
func (c *commandSource) text(expr ast.Expr) string {
	var b bytes.Buffer
	if err := format.Node(&b, c.fset, expr); err != nil {
		return ""
	}

	return b.String()
}

// offset is a position's offset in the file.
func (c *commandSource) offset(pos token.Pos) int {
	return c.fset.Position(pos).Offset
}

// splice replaces src[start:end] with text and formats the file.
func (c *commandSource) splice(start, end int, text string) ([]byte, error) {
	var b bytes.Buffer
	b.Write(c.src[:start])
	b.WriteString(text)
	b.Write(c.src[end:])
	out, err := format.Source(b.Bytes())
	if err != nil {
		return nil, errors.Wrapf(err, "format.Source(): %s after the edit", c.rel)
	}

	return out, nil
}

// treeEdit replaces a span of a file, found on its syntax tree, with text: an insertion
// where the span is empty.
type treeEdit struct {
	start, end int
	text       string
}

// inserted is the edit that adds text at an offset.
func inserted(at int, text string) treeEdit {
	return treeEdit{start: at, end: at, text: text}
}

// applyEdits makes each edit, the last in the file first so the earlier ones' offsets
// hold, and formats the file. The edits' spans do not overlap.
func applyEdits(rel string, src []byte, edits []treeEdit) ([]byte, error) {
	sorted := slices.Clone(edits)
	slices.SortStableFunc(sorted, func(x, y treeEdit) int { return y.start - x.start })
	out := slices.Clone(src)
	for _, e := range sorted {
		out = slices.Concat(out[:e.start], []byte(e.text), out[e.end:])
	}
	formatted, err := format.Source(out)
	if err != nil {
		return nil, errors.Wrapf(err, "format.Source(): %s after the edit", rel)
	}

	return formatted, nil
}

// authsList is the composite literal the Command's Auths key holds, nil where the key is
// not set or holds anything else.
func (c *commandSource) authsList() *ast.CompositeLit {
	return c.list("Auths")
}

// list is the composite literal a key of the literal holds, nil where the key is not set
// or holds anything else.
func (c *commandSource) list(key string) *ast.CompositeLit {
	kv := c.field(key)
	if kv == nil {
		return nil
	}
	list, _ := kv.Value.(*ast.CompositeLit)

	return list
}

// authElement is the element of the Auths list whose Name is <auth>.Name, nil where none
// is.
func (c *commandSource) authElement(auth string) *ast.CompositeLit {
	return c.listElement("Auths", "Name", auth+".Name")
}

// listElement is the element of the list under listKey whose field holds the text, as
// gofmt writes it; nil where none does.
func (c *commandSource) listElement(listKey, field, text string) *ast.CompositeLit {
	list := c.list(listKey)
	if list == nil {
		return nil
	}
	for _, elt := range list.Elts {
		element, ok := elt.(*ast.CompositeLit)
		if !ok {
			continue
		}
		if kv := keyOf(element, field); kv != nil && c.text(kv.Value) == text {
			return element
		}
	}

	return nil
}

// keyOf is a key of a composite literal, nil where the literal does not set it.
func keyOf(lit *ast.CompositeLit, key string) *ast.KeyValueExpr {
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		if id, ok := kv.Key.(*ast.Ident); ok && id.Name == key {
			return kv
		}
	}

	return nil
}

// dataType is the type argument of the Command literal, the application's data level as
// the file writes it (*config.DataConfiguration), empty where the literal names none.
func (c *commandSource) dataType() string {
	if c.lit == nil {
		return ""
	}
	if index, ok := c.lit.Type.(*ast.IndexExpr); ok {
		return c.text(index.Index)
	}

	return ""
}

// addAuthElement appends element to the Command literal's Auths list. An element whose
// Name is already <auth>.Name is left as it is, and the source comes back unchanged.
func (c *commandSource) addAuthElement(auth, element string) ([]byte, error) {
	list := c.authsList()
	if list == nil {
		return nil, errors.New("it declares no deployment.Command literal with an Auths list")
	}
	if c.authElement(auth) != nil {
		return c.src, nil
	}
	rbrace := c.offset(list.Rbrace)
	text := element + ",\n"
	if n := len(list.Elts); n > 0 && !bytes.Contains(c.src[c.offset(list.Elts[n-1].End()):rbrace], []byte(",")) {
		text = ",\n" + text
	}

	return c.splice(rbrace, rbrace, text)
}

// removeAdministrator takes the Administrator key out of the Auths element of auth, with
// the comma after it. An element that sets none is left as it is.
func (c *commandSource) removeAdministrator(auth string) ([]byte, error) {
	element := c.authElement(auth)
	if element == nil {
		return nil, errors.Newf("its Command names no auth %s.Name in its Auths", auth)
	}

	return c.withoutKey(element, "Administrator")
}

// withoutKey takes a key out of an element of the literal, with the comma after it, and
// its whole line where nothing else stands on it. An element that sets none is left as
// it is.
func (c *commandSource) withoutKey(element *ast.CompositeLit, key string) ([]byte, error) {
	kv := keyOf(element, key)
	if kv == nil {
		return c.src, nil
	}
	from, to := c.offset(kv.Pos()), c.offset(kv.End())
	if to < len(c.src) && c.src[to] == ',' {
		to++
	}
	if line := bytes.LastIndexByte(c.src[:from], '\n'); line >= 0 && len(bytes.TrimSpace(c.src[line:from])) == 0 {
		from = line
	}

	return c.splice(from, to, "")
}

// commandHoldersKey is the key of the Command literal that names the secret holders a
// retirement of a version of the application secret reads.
const commandHoldersKey = "SecretHolders"

// commandHoldersFile finds the file that declares the application's migrate command with
// its secret holders: the first Go file, neither a test nor generated, whose syntax tree
// holds a composite literal of the library's Command with a SecretHolders key
// (pkg/deploy/deploy.go in an application the tool made), parsed, with its mode; nil where
// no file does. A file whose bytes name neither the library nor the key is not parsed.
func commandHoldersFile(a *app.App) (command *commandSource, mode os.FileMode, err error) {
	_, _, mode, err = goFileWhere(a, "", func(rel string, data []byte) (bool, error) {
		if !bytes.Contains(data, []byte(deploymentImport)) || !bytes.Contains(data, []byte(commandHoldersKey)) {
			return false, nil
		}
		parsed, err := parseCommandSource(rel, data)
		if err != nil {
			return false, err
		}
		if parsed.field(commandHoldersKey) == nil {
			return false, nil
		}
		command = parsed

		return true, nil
	})
	if err != nil || command == nil {
		return nil, 0, err
	}

	return command, mode, nil
}

// holdersArguments are the holders the Command literal's SecretHolders names, in a shape
// the tool edits: the one call of an imported package's SecretHolders(), or the arguments
// of slices.Concat; concat is that call where the value is one. ok is false in any other
// shape.
func (c *commandSource) holdersArguments() (arguments []ast.Expr, concat *ast.CallExpr, ok bool) {
	kv := c.field(commandHoldersKey)
	if kv == nil {
		return nil, nil, false
	}
	call, isCall := kv.Value.(*ast.CallExpr)
	if !isCall {
		return nil, nil, false
	}
	if len(call.Args) == 0 && isHoldersCall(call) {
		return []ast.Expr{call}, nil, true
	}
	if slicesName := importedAs(c.file, "slices"); slicesName != "" && isSelector(call.Fun, slicesName, "Concat") && !call.Ellipsis.IsValid() {
		return call.Args, call, true
	}

	return nil, nil, false
}

// names reports whether the holders the arguments name hold element, as the file writes it.
func (c *commandSource) names(arguments []ast.Expr, element string) bool {
	for _, arg := range arguments {
		if c.text(arg) == element {
			return true
		}
	}

	return false
}

// joinHolders names element among the Command literal's SecretHolders, on the file's
// syntax tree: one package's SecretHolders() becomes slices.Concat of it and element,
// with slices imported where the file does not import it, and element is the last
// argument of a slices.Concat. ok is false where the value is in another shape; edited is
// nil where the value names element already.
func (c *commandSource) joinHolders(element string) (edited []byte, ok bool, err error) {
	arguments, concat, ok := c.holdersArguments()
	if !ok {
		return nil, false, nil
	}
	if c.names(arguments, element) {
		return nil, true, nil
	}
	if concat != nil {
		rparen := c.offset(concat.Rparen)
		text := element
		if n := len(arguments); n > 0 {
			text = ", " + element
			if bytes.Contains(c.src[c.offset(arguments[n-1].End()):rparen], []byte(",")) {
				text = element + ",\n"
			}
		}
		edited, err = c.splice(rparen, rparen, text)

		return edited, true, err
	}
	single := arguments[0]
	slicesName := importedAs(c.file, "slices")
	if slicesName == "" {
		slicesName = "slices"
	}
	edited, err = c.splice(c.offset(single.Pos()), c.offset(single.End()), slicesName+".Concat("+c.text(single)+", "+element+")")
	if err != nil {
		return nil, true, err
	}
	edited, err = addStandardImport(c.rel, edited, "slices")

	return edited, true, err
}

// leaveHolders takes element out of the slices.Concat the Command literal's SecretHolders
// is, on the file's syntax tree, the rest staying inside it; an import the file read from
// before and reads from no more goes too (finishSource). ok is false where the value is
// not a slices.Concat naming element.
func (c *commandSource) leaveHolders(element string) (edited []byte, ok bool, err error) {
	arguments, concat, ok := c.holdersArguments()
	if !ok || concat == nil || !c.names(arguments, element) {
		return nil, false, nil
	}
	i := slices.IndexFunc(arguments, func(arg ast.Expr) bool { return c.text(arg) == element })
	from, to := c.offset(arguments[i].Pos()), c.offset(arguments[i].End())
	switch {
	case i < len(arguments)-1:
		to = c.offset(arguments[i+1].Pos())
	case i > 0:
		from = c.offset(arguments[i-1].End())
	}
	edited, err = c.splice(from, to, "")
	if err != nil {
		return nil, true, err
	}
	edited, err = finishSource(c.rel, c.src, edited)

	return edited, true, err
}

// addStandardImport adds a package of the standard library to the file's imports on its
// syntax tree: at the top of its first import block, among the standard library's
// packages, or as a group of its own where the block opens with another; where the file
// imports it already, or has no import block, the source comes back as it is. The result
// is formatted.
func addStandardImport(rel string, src []byte, importPath string) ([]byte, error) {
	c, err := parseCommandSource(rel, src)
	if err != nil {
		return nil, err
	}
	if importSpec(c.file, importPath) != nil {
		return src, nil
	}
	for _, decl := range c.file.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.IMPORT || !gd.Lparen.IsValid() || len(gd.Specs) == 0 {
			continue
		}
		first, ok := gd.Specs[0].(*ast.ImportSpec)
		if !ok {
			continue
		}
		text := strconv.Quote(importPath) + "\n"
		if firstPath, err := strconv.Unquote(first.Path.Value); err == nil && strings.Contains(strings.Split(firstPath, "/")[0], ".") {
			text += "\n"
		}
		at := c.offset(first.Pos())

		return c.splice(at, at, text)
	}

	return src, nil
}

// addKey appends a key to the literal, as text writes it (a comment above it, the key and
// its value), before the literal's closing brace.
func (c *commandSource) addKey(text string) ([]byte, error) {
	if c.lit == nil {
		return nil, errors.New("no literal to add a key to")
	}
	rbrace := c.offset(c.lit.Rbrace)
	insert := text + ",\n"
	if n := len(c.lit.Elts); n > 0 && !bytes.Contains(c.src[c.offset(c.lit.Elts[n-1].End()):rbrace], []byte(",")) {
		insert = ",\n" + insert
	}

	return c.splice(rbrace, rbrace, insert)
}
