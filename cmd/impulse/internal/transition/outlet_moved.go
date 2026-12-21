package transition

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/go-playground/errors/v5"

	"github.com/impulseframework/impulse/app"
)

// The application's own sources after its console moved off the root. The generator
// program, the workspace and the project's files move with the declaration; what the
// application wrote around them named the old place still, so an application that was
// made with a second browser application did not serve its console where the router
// mounted it, mailed links to a login page that was gone, and failed its own tests on
// every path under the old prefix. The command rewrites what it can read for certain:
// the App's served browser app built at the root, the login pages the default outlet's
// auth is told, the page the tests' mail links open, and the old prefix where the
// application's Go and prose name it as a path. What it cannot read is listed for the
// author as before.

// programAtRootRE matches the generator program's comment saying where the default
// outlet's browser application is, as the base writes it.
var programAtRootRE = regexp.MustCompile(`(browser application\s+(?://\s*)?at )/\.`)

// bundleAtRoot is how the base's App says where the console's bundle is served.
const bundleAtRoot = "built bundle at /:"

// consoleMove rewrites the application's own sources for a console that moved from the
// root to its mount path, and keeps what it rewrote for the change.
type consoleMove struct {
	oldPrefix, prefix, mount string
	// rename says the old prefix is renamed where a line names it as a path: inside
	// impulse new alone (Outlet.Fresh).
	rename bool
	// bundleWorded says a hand-written Go file said the console's bundle is served at the
	// root, and programWorded that the generator program said where its browser
	// application is, as the skeleton's do: the rewrite rewords them.
	bundleWorded, programWorded bool
	// mounted are the lines that built the console's served browser app at the root,
	// renamed the lines that named the old prefix as a path, and named those lines where
	// the old prefix is not renamed (without rename), for the agent.
	mounted, renamed, named mentions
	// left is each file those lines are in, as the rewrite left it: the text their numbers
	// are of, which the report places them from.
	left map[string][]byte
}

// followConsole brings the application's own sources after the console: the App's served
// browser app is built under the mount path, the login pages the default outlet's auth is
// told are under it, and hand-written Go, the README, the process files and the
// environment template name the new prefix where they named the old one as a path. It
// returns the rewrite, whose lines the command reports after its last edit.
func followConsole(a *app.App, site *app.Site, oldPrefix, prefix, mount string, rename bool, ch *Change) (*consoleMove, error) {
	mv := &consoleMove{oldPrefix: oldPrefix, prefix: prefix, mount: mount, rename: rename, mounted: mentions{}, renamed: mentions{}, named: mentions{}, left: map[string][]byte{}}
	programSeen := false
	err := walkOwnSources(a, func(root *os.Root, rel string, mode fs.FileMode, isGo, _ bool) error {
		local := filepath.FromSlash(rel)
		data, err := root.ReadFile(local)
		if err != nil {
			return errors.Wrap(err, "os.Root.ReadFile()")
		}
		isProgram := rel == site.Generator.File
		programSeen = programSeen || isProgram
		out := mv.rewrite(rel, data, isGo, isProgram)
		if len(mv.mounted[rel])+len(mv.renamed[rel])+len(mv.named[rel]) > 0 {
			mv.left[rel] = out
		}
		if bytes.Equal(out, data) {
			return nil
		}
		if err := root.WriteFile(local, out, mode); err != nil {
			return errors.Wrap(err, "os.Root.WriteFile()")
		}

		return nil
	})
	if err != nil {
		return nil, err
	}
	if !mv.bundleWorded {
		for _, m := range mv.mounted.sorted() {
			ch.handf(m.file, "", "no comment here says the console's bundle is served \"at /\" as the skeleton's does, so none was reworded: where one still says so, it is served under `%s` now.", mount)
		}
	}
	if programSeen && !mv.programWorded {
		ch.handf(site.Generator.File, "", "its comment does not say the default outlet's browser application is \"at /.\" as the skeleton's does, so it was not reworded: where it still says the application is at the root, it is at `%s` now. Change the comment and nothing else in the file.", mount)
	}

	return mv, moveLoginPages(a, site, mount, ch)
}

// mountBrowserApps serves under the mount path each browser app a hand-written Go file
// builds at the root: a call of NewBrowserApp whose last argument is the string "/", however
// the call is laid out. Each is noted by the call's line; a file that does not parse is left
// as it is.
func (mv *consoleMove) mountBrowserApps(rel string, data []byte) []byte {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, rel, data, parser.SkipObjectResolution)
	if err != nil {
		return data
	}
	var roots []*ast.BasicLit
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || calledName(call.Fun) != "NewBrowserApp" || len(call.Args) == 0 {
			return true
		}
		if last, ok := call.Args[len(call.Args)-1].(*ast.BasicLit); ok && last.Kind == token.STRING && last.Value == `"/"` {
			roots = append(roots, last)
			mv.mounted.add(rel, fset.Position(call.Pos()).Line)
		}

		return true
	})
	for i := len(roots) - 1; i >= 0; i-- {
		at, end := fset.Position(roots[i].Pos()).Offset, fset.Position(roots[i].End()).Offset
		data = slices.Concat(data[:at], []byte(strconv.Quote(mv.mount)), data[end:])
	}

	return data
}

// rewrite is one file after the move. Hand-written Go outside the tests builds the
// console's served browser app under the mount path where it built it at the root, every
// file names the new prefix where it named the old one as a path (inside impulse new
// alone), and the generator program's comment says where the browser application is now.
func (mv *consoleMove) rewrite(rel string, data []byte, isGo, isProgram bool) []byte {
	served := isGo && !inTestFile(rel)
	if served {
		data = mv.mountBrowserApps(rel, data)
	}
	var b strings.Builder
	n := 0
	for line := range strings.Lines(string(data)) {
		n++
		renamed, changed := renamePath(line, "/"+mv.oldPrefix, "/"+mv.prefix)
		switch {
		case changed && mv.rename:
			line = renamed
			mv.renamed.add(rel, n)
		case changed:
			mv.named.add(rel, n)
		}
		b.WriteString(line)
	}
	out := b.String()
	if served && strings.Contains(out, bundleAtRoot) {
		mv.bundleWorded = true
		out = strings.ReplaceAll(out, bundleAtRoot, "built bundle under "+mv.mount+":")
	}
	if isProgram && programAtRootRE.MatchString(out) {
		mv.programWorded = true
		out = programAtRootRE.ReplaceAllString(out, "${1}"+mv.mount+".")
	}

	return []byte(out)
}

// renamePath writes a path in place of another wherever a line names the other on its
// own: not inside a longer path or a name, which is how the scan reads the old prefix in
// prose (/portal/api and google.golang.org/api do not name /api). A root, which is every
// path's start, is not rewritten.
func renamePath(line, old, renamed string) (string, bool) {
	if old == "/" {
		return line, false
	}
	var b strings.Builder
	at, changed := 0, false
	for {
		i := strings.Index(line[at:], old)
		if i < 0 {
			break
		}
		i += at
		end := i + len(old)
		b.WriteString(line[at:i])
		if (i == 0 || !partOfPath(line[i-1], true)) && (end == len(line) || !partOfPath(line[end], false)) {
			b.WriteString(renamed)
			changed = true
		} else {
			b.WriteString(old)
		}
		at = end
	}
	b.WriteString(line[at:])

	return b.String(), changed
}

// partOfPath reports whether a byte beside a path continues it: a letter, a digit, an
// underscore or a hyphen on either side, and a dot or a slash before it.
func partOfPath(c byte, before bool) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_', c == '-':
		return true
	default:
		return before && (c == '.' || c == '/')
	}
}

// report records what the move rewrote: the served browser app by file and line, and the
// old prefix's lines in one entry, since they were rewritten as text and are to be read,
// with the count of them and their files to read (ToRead). Each line is named where it is
// in the application now.
func (mv *consoleMove) report(a *app.App, ch *Change) error {
	if err := placeLines(a, mv.left, mv.mounted, mv.renamed, mv.named); err != nil {
		return err
	}
	for _, m := range mv.mounted.sorted() {
		ch.didf("%s:%s: the App builds the console's served browser app under %s, where the generated router mounts it now: NewBrowserApp(..., %q) in place of \"/\"", m.file, lineList(m.lines), mv.mount, mv.mount)
	}
	renamed := mv.renamed.sorted()
	if len(renamed) == 0 {
		return nil
	}
	lines := make([]string, 0, len(renamed))
	files := make([]string, 0, len(renamed))
	count := 0
	for _, m := range renamed {
		lines = append(lines, m.file+":"+lineList(m.lines))
		files = append(files, m.file)
		count += len(m.lines)
	}
	ch.didf("the console's API was under /%s and is under /%s, and the application's own Go, README, process files and environment template say so where they named the old path; they were rewritten as text, so read each line: %s", mv.oldPrefix, mv.prefix, strings.Join(lines, "; "))
	ch.ToRead = append(ch.ToRead, fmt.Sprintf("%d line(s) that named /%s were rewritten as text to name /%s; read them (git show): %s", count, mv.oldPrefix, mv.prefix, strings.Join(files, "; ")))

	return nil
}

// inTestFile reports whether a file is one of a package's tests.
func inTestFile(file string) bool {
	return strings.HasSuffix(file, "_test.go")
}

// The settings of an auth that name a page of the browser application that binds to it:
// the login page a refused sign-in returns to, the login page a mailed link opens, and
// the device page.
var pageSettings = []string{loginURLKey, mailLoginURLKey, devicePageKey}

// The settings of pageSettings that move in the application's own tests: all but the login
// page a refused sign-in returns to, which the suites expect where it was.
var testPageSettings = []string{mailLoginURLKey, devicePageKey}

// moveLoginPages moves the pages the default outlet's auth is told under the console's
// mount path, in every construction of the auth's settings outside the tests: the login
// page a refused sign-in returns to, the one a mailed link opens, and the device page. In
// the application's own tests it moves the page a mailed link opens, in the test's own
// address as in a path, so a suite that follows a mailed link reaches the login page where
// it is now, and the device page (nameDevicePage names it where a machine outlet asks), so
// the tests name it where the console serves it; the login page a refused sign-in returns
// to stays as the suites expect it.
func moveLoginPages(a *app.App, site *app.Site, mount string, ch *Change) error {
	if site.Default.Auth == nil {
		return nil
	}
	pkg, _ := authFileAt(a, site.Default.Auth.ImportPath)
	if pkg == nil {
		return nil
	}
	for _, rel := range pkg.References("Settings", inTestFile) {
		src, mode, err := readFile(a, rel)
		if err != nil {
			return err
		}
		out, moved, err := pagesUnder(rel, src, pkg.Path, mount)
		if err != nil {
			return err
		}
		if len(moved) == 0 {
			continue
		}
		if err := os.WriteFile(a.Abs(rel), out, mode); err != nil {
			return errors.Wrap(err, "os.WriteFile()")
		}
		ch.didf("%s: the %s auth is told the console's pages where they are now, under %s: %s", rel, pkg.Name, mount, joinAnd(moved))
	}

	return moveMailAndDevicePagesInTests(a, pkg, mount, ch)
}

// moveMailAndDevicePagesInTests moves the page a mailed link opens and the device page
// under the mount path in every construction of the auth's settings in the application's
// own tests (mailAndDevicePagesUnder).
func moveMailAndDevicePagesInTests(a *app.App, pkg *app.AuthPackage, mount string, ch *Change) error {
	return walkOwnSources(a, func(root *os.Root, rel string, mode fs.FileMode, isGo, _ bool) error {
		if !isGo || !inTestFile(rel) {
			return nil
		}
		local := filepath.FromSlash(rel)
		src, err := root.ReadFile(local)
		if err != nil {
			return errors.Wrap(err, "os.Root.ReadFile()")
		}
		out, moved, err := mailAndDevicePagesUnder(rel, src, pkg.Path, mount)
		if err != nil || len(moved) == 0 {
			return err
		}
		if err := root.WriteFile(local, out, mode); err != nil {
			return errors.Wrap(err, "os.Root.WriteFile()")
		}
		ch.didf("%s: in the tests the %s auth is told the console's pages where they are now, under %s: %s", rel, pkg.Name, mount, joinAnd(moved))

		return nil
	})
}

// pagesUnder rewrites the pages an auth's settings name, in every literal of the settings
// the file builds, to the same pages under the mount path. A page is read as the
// login-pages check reads it: the string that ends the setting's value, so the public
// address a mailed link's page is joined to stays as it is. A page under the mount path
// already, and a value that ends in no string or in a whole address, are left alone.
func pagesUnder(rel string, src []byte, authPath, mount string) (out []byte, moved []string, err error) {
	return settingsPagesUnder(rel, src, authPath, pageSettings, func(named string) (string, bool) {
		return pathUnder(named, mount)
	})
}

// mailAndDevicePagesUnder rewrites the page a mailed link opens, MailLoginURL, and the
// device page, DevicePage, in every literal of the auth's settings a test builds, to the
// same page under the mount path: the string that ends the setting's value, a path as
// pagesUnder reads one, or a whole address of the test's own, whose scheme and host stay
// (http://solo.test/login becomes http://solo.test/console/login). A page under the mount
// path already, and an address with no path, are left alone.
func mailAndDevicePagesUnder(rel string, src []byte, authPath, mount string) (out []byte, moved []string, err error) {
	return settingsPagesUnder(rel, src, authPath, testPageSettings, func(named string) (string, bool) {
		u, err := url.Parse(named)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return pathUnder(named, mount)
		}
		page, ok := pathUnder(u.Path, mount)
		if !ok {
			return "", false
		}
		u.Path = page

		return u.String(), true
	})
}

// pathUnder is a page under the mount path, and false for a page that is no path or is
// under the mount path already.
func pathUnder(page, mount string) (string, bool) {
	if !strings.HasPrefix(page, "/") || page == mount || strings.HasPrefix(page, mount+"/") {
		return "", false
	}

	return mount + page, true
}

// settingsPagesUnder rewrites the string that ends each of the keys' values in every
// literal of the auth's settings the file builds to what under says, where it says one:
// the rewrite pagesUnder and mailAndDevicePagesUnder make. moved names each value written.
func settingsPagesUnder(rel string, src []byte, authPath string, keys []string, under func(named string) (string, bool)) (out []byte, moved []string, err error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, rel, src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, nil, errors.Wrap(err, "parser.ParseFile()")
	}
	local, err := app.ImportName(rel, src, authPath)
	if err != nil || local == "" {
		return src, nil, err
	}
	type page struct {
		start, end int
		text       string
	}
	var pages []page
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok || !isSettingsOf(lit.Type, local) {
			return true
		}
		for _, elt := range lit.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			key, ok := kv.Key.(*ast.Ident)
			if !ok || !slices.Contains(keys, key.Name) {
				continue
			}
			value := lastString(kv.Value)
			if value == nil {
				continue
			}
			named, err := strconv.Unquote(value.Value)
			if err != nil {
				continue
			}
			written, ok := under(named)
			if !ok {
				continue
			}
			pages = append(pages, page{fset.Position(value.Pos()).Offset, fset.Position(value.End()).Offset, strconv.Quote(written)})
			moved = append(moved, fmt.Sprintf("%s %q", key.Name, written))
		}

		return true
	})
	if len(pages) == 0 {
		return src, nil, nil
	}
	out = slices.Clone(src)
	for _, p := range slices.Backward(pages) {
		out = slices.Concat(out[:p.start], []byte(p.text), out[p.end:])
	}
	out, err = format.Source(out)
	if err != nil {
		return nil, nil, errors.Wrapf(err, "format.Source(): %s after the edit", rel)
	}

	return out, moved, nil
}

// isSettingsOf reports whether a literal's type is the Settings of the package the file
// knows by the given name.
func isSettingsOf(expr ast.Expr, local string) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Settings" {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)

	return ok && pkg.Name == local
}

// lastString is the string literal that ends an expression: the literal itself, or the
// last operand of a concatenation.
func lastString(expr ast.Expr) *ast.BasicLit {
	switch e := expr.(type) {
	case *ast.ParenExpr:
		return lastString(e.X)
	case *ast.BinaryExpr:
		if e.Op == token.ADD {
			return lastString(e.Y)
		}
	case *ast.BasicLit:
		if e.Kind == token.STRING {
			return e
		}
	}

	return nil
}

// walkOwnSources visits the files of the application that may name the console's place:
// hand-written Go, and the prose that names routes (the README, the process files and the
// environment template). Generated files, build products, and the repository's own
// directory are not visited; the tree is opened as a root, so the walk stays inside it.
func walkOwnSources(a *app.App, visit func(root *os.Root, rel string, mode fs.FileMode, isGo, isProse bool) error) error {
	root, err := os.OpenRoot(a.Root)
	if err != nil {
		return errors.Wrap(err, "os.OpenRoot()")
	}
	defer root.Close()

	err = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return errors.Wrap(err, "fs.WalkDir()")
		}
		if d.IsDir() {
			if p != "." && (skippedNames[d.Name()] || d.Name() == ".git") {
				return fs.SkipDir
			}

			return nil
		}
		name := d.Name()
		isGo := strings.HasSuffix(name, ".go") && !strings.HasPrefix(name, "zz_gen_")
		isProse := name == readmeFile || processFileRE.MatchString(name) || (a.EnvTemplate != "" && p == a.EnvTemplate)
		if !isGo && !isProse {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return errors.Wrap(err, "fs.DirEntry.Info()")
		}

		return visit(root, p, info.Mode().Perm(), isGo, isProse)
	})
	if err != nil {
		return errors.Wrap(err, "fs.WalkDir()")
	}

	return nil
}
