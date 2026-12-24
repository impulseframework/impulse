package transition

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/go-playground/errors/v5"
	"golang.org/x/mod/modfile"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/ci"
	"github.com/impulseframework/impulse/cmd/impulse/internal/brand"
	"github.com/impulseframework/impulse/cmd/impulse/internal/check"
	"github.com/impulseframework/impulse/cmd/impulse/internal/jsonedit"
	"github.com/impulseframework/impulse/cmd/impulse/internal/lines"
	"github.com/impulseframework/impulse/cmd/impulse/internal/names"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton"
)

// Site adds a site: a stand-alone application on a host of its own, with its own main
// package, handlers, router, resources, authorization suite, and browser workspace under
// apps/<name>/, served by a process of its own and known to the permission engine through
// the union of every site's permission collection. On a flat application the first site
// added promotes the layout: the existing site moves under apps/<existing>/ (its import paths
// change), the generator program becomes that site's, a shared generator is laid in for
// what every site's browser application needs in the same shape, the site level's bundle
// variable becomes the per-site APP_DIST, and the deployment's collection becomes the union.
// Everything existing belongs to the first site; the shared package starts empty.
type Site struct {
	// Name is the new site's lowercase name and directory under apps/.
	Name string
	// Existing is the name the existing site takes under apps/ when the application is
	// still flat. Required then, since the name is the site's directory for good;
	// refused once the application has sites.
	Existing string
}

// The sites directory and the shared resource package of an application in the sites layout.
const (
	sitesDir       = "apps"
	sharedPackage  = "pkg/sharedresources"
	generateDir    = "cmd/generate"
	sharedGenName  = "sharedgenerator"
	sharedTSSubdir = "shared"
	// SitesReference is the candidate a site transition hands the agent as its model.
	SitesReference = "sites"
)

// Command is the impulse command line for the transition.
func (s Site) Command() string {
	cmd := "impulse add site " + s.Name
	if s.Existing != "" {
		cmd += " --existing " + s.Existing
	}

	return cmd
}

// Validate checks the transition against the application before anything is changed.
// The names come first: the new site's and, on a promotion, the existing site's, since
// each becomes the second segment of every per-site resource name bedrock renders
// (names.ValidateSite).
func (s Site) Validate(a *app.App) error {
	if err := names.ValidateSite(s.Name); err != nil {
		return err
	}
	if s.Existing != "" {
		if err := names.ValidateSite(s.Existing); err != nil {
			return errors.Wrap(err, "--existing")
		}
	}
	p := a.Profile()
	if len(p.Sites) == 0 {
		return errors.New("no site generator: a site is a generator program that emits handlers, and the application has none")
	}
	for i := range p.Sites {
		if p.Sites[i].Name == s.Name {
			return errors.Newf("%s: the %s site already exists", p.Sites[i].Dir, s.Name)
		}
	}
	if _, err := os.Stat(a.Abs(path.Join(sitesDir, s.Name))); err == nil {
		return errors.Newf("%s/%s already exists", sitesDir, s.Name)
	}
	switch p.Layout {
	case app.LayoutFlat:
		if len(p.Sites) != 1 {
			return errors.Newf("%d site generators in a flat layout; promotion moves one site", len(p.Sites))
		}
		if s.Existing == "" {
			return errors.New("--existing is required on a flat application: the existing site moves under apps/<existing>/ and the name is its directory for good, so it is asked rather than defaulted (the console it serves is a natural answer)")
		}
		if s.Existing == s.Name {
			return errors.Newf("--existing %s names the new site too; the existing site and the new one are two sites", s.Existing)
		}
		if _, err := os.Stat(a.Abs(sitesDir)); err == nil {
			return errors.Newf("%s/ already exists on a flat application; promotion creates it", sitesDir)
		}
		if err := s.promotable(a, &p.Sites[0]); err != nil {
			return err
		}
	case app.LayoutSites:
		if s.Existing != "" {
			return errors.Newf("--existing is for promotion, and the application already has sites (%s); the new site is rendered from the skeleton", siteNames(p))
		}
	}

	return nil
}

// promotable checks that the flat site's parts are where the move expects them: under
// the root, not already under apps/.
func (Site) promotable(a *app.App, site *app.Site) error {
	g := site.Generator
	for _, dir := range []string{g.ResourcePackageDir, g.HandlersDir(), g.RoutesDir()} {
		if dir == "" || dir == "." || strings.HasPrefix(dir, sitesDir+"/") {
			return errors.Newf("%s: the generator's directories (%q, %q, %q) are not root-relative packages a promotion can move", g.File, g.ResourcePackageDir, g.HandlersDir(), g.RoutesDir())
		}
		if _, err := os.Stat(a.Abs(dir)); err != nil {
			return errors.Newf("%s: %s does not exist, so the site cannot be moved", g.File, dir)
		}
	}

	return nil
}

func siteNames(p app.Profile) string {
	list := make([]string, len(p.Sites))
	for i := range p.Sites {
		list[i] = p.Sites[i].Name
	}

	return strings.Join(list, ", ")
}

// Apply makes the deterministic half: the promotion when the application is flat, then
// the new site beside the first.
// Last, the README's opening is told again for the application the change leaves
// (retellingOpening).
func (s Site) Apply(ctx context.Context, a *app.App, exec check.Execer) (*Change, error) {
	return retellingOpening(a, func() (*Change, error) {
		return s.apply(ctx, a, exec)
	})
}

// apply is Apply before the README's opening is told again.
func (s Site) apply(ctx context.Context, a *app.App, exec check.Execer) (*Change, error) {
	if err := s.Validate(a); err != nil {
		return nil, err
	}
	ch := &Change{Command: s.Command()}
	p := a.Profile()
	first := p.Sites[0]
	if err := s.askForBun(ctx, a, &first, exec); err != nil {
		return nil, err
	}
	if p.Layout == app.LayoutFlat {
		if err := s.promote(a, &first, ch); err != nil {
			return nil, err
		}
		// The tree moved, so the application is read again before what reads it.
		moved, err := rediscover(a)
		if err != nil {
			return nil, err
		}
		p = moved.Profile()
		if len(p.Sites) != 1 || p.Layout != app.LayoutSites {
			return nil, errors.Newf("after the promotion the profile reads %d site(s) in the %s layout; the move did not land where the generator reads", len(p.Sites), p.Layout)
		}
		if err := s.union(moved, moved.GoMod.Module.Mod.Path, p.Sites[0].Name, ch); err != nil {
			return nil, err
		}
		if err := s.sharedGenerator(moved, ch); err != nil {
			return nil, err
		}
		if err := s.handSecretHolders(moved, sharedPackage, path.Base(sharedPackage), ch); err != nil {
			return nil, err
		}
		a, err = rediscover(moved)
		if err != nil {
			return nil, err
		}
		first = a.Profile().Sites[0]
	}
	// The new site is written from the tool's own rendering, promoted under the first
	// site's name, so its directories are the first site's.
	tenant := tenantSite(a)
	ref, err := newReference(a, &first, tenant, siteAuth(a, &first), s.Name)
	if err != nil {
		return nil, err
	}
	defer ref.close()
	program, webDir, err := s.copySite(a, ref, &first, ch)
	if err != nil {
		return nil, err
	}
	if err := writeServerBrands(a, ch); err != nil {
		return nil, err
	}
	if err := s.install(ctx, a, exec, webDir, ch); err != nil {
		return nil, err
	}
	if err := s.generateSite(ctx, a, exec, program, ch); err != nil {
		return nil, err
	}
	writeCI(a, ch, fmt.Sprintf("an angular-%s job for %s", s.Name, path.Join(sitesDir, s.Name, "web")))
	if err := generate(ctx, a, exec, ch, "go generate ./... failed; fix the cause and run it:", fmt.Sprintf("ran go generate ./...: the %s site's generated code, and every site's at its place", s.Name)); err != nil {
		return nil, err
	}
	if tenant != nil {
		ch.skipf("%[1]s/%[2]s/pkg/resources: the %[2]s site declares no tenant record yet, and the application has one, %[3]s, which the %[4]s site declares (%[5]s:%[6]d); declare %[3]s there as the %[4]s site declares it and regenerate (go generate ./...): impulse check holds every site to the same tenant record (options), and impulse add auth refuses an outlet of the %[2]s site until it is declared",
			sitesDir, s.Name, tenant.TenantRecord.Name, tenant.Name, tenant.TenantRecord.File, tenant.TenantRecord.Line)
	}
	ch.skipf("test/integration: serve the %s site in the integration suite, over the same database as the sites it serves, as the reference's harness serves both of its sites, and prove that a session started on one site is accepted on the other only where both sites' outlets name the same auth", s.Name)
	ch.skipf("deployment configuration outside the repository (Cloud Build path filters, Cloud Run source directories) now has %s/%s to build and a host for the %s site to serve", sitesDir, s.Name, s.Name)

	return ch, nil
}

// rediscover reads the application again after its tree changed.
func rediscover(a *app.App) (*app.App, error) {
	fresh, err := app.Discover(a.Root)
	if err != nil {
		return nil, errors.Wrap(err, "app.Discover()")
	}

	return fresh, nil
}

// promote moves the flat site under apps/<existing>/: its packages, main package, and
// browser workspace, with every import following; the generator program under the site's
// name; the site level's bundle variable as the per-site APP_DIST; and the processes and
// environment template.
func (s Site) promote(a *app.App, site *app.Site, ch *Change) error {
	g := site.Generator
	base := path.Join(sitesDir, s.Existing)
	modulePath := a.GoMod.Module.Mod.Path
	// What the README says of the workspace's browser applications is read before the
	// workspace moves.
	flat := flatBrowsersOf(a, site)

	// The site's packages, its main package, and its browser workspace move.
	dirs := []string{g.ResourcePackageDir, g.HandlersDir(), g.RoutesDir()}
	if tests := g.HandlerTestsDir(); tests != "" {
		dirs = append(dirs, tests)
	}
	// The tree the generator writes each auth's management into (GenerateIdentity) goes
	// with the site: a tree belongs to one program, which removes from it what it no
	// longer writes, so the next site's program gets a tree of its own under its own
	// directory, as the copy of this program names it.
	if tree := g.IdentityDir(); tree != "" {
		dirs = append(dirs, tree)
	}
	webDir := ""
	if target := defaultTarget(g); target != nil {
		if w, ok := a.WebAppFor(target.Dir); ok && w.Dir != "." {
			webDir = w.Dir
			dirs = append(dirs, w.Dir)
		}
	}
	sort.Strings(dirs)
	moved := []string{}
	for _, dir := range dirs {
		if err := moveTree(a, dir, path.Join(base, dir)); err != nil {
			return err
		}
		moved = append(moved, dir)
	}
	mains, err := rootMainFiles(a)
	if err != nil {
		return err
	}
	for _, f := range mains {
		if err := moveTree(a, f, path.Join(base, f)); err != nil {
			return err
		}
	}
	if len(mains) == 0 {
		ch.skipf("no main package at the root to move to %s; give the %s site its main.go there", base, s.Existing)
	}
	ch.didf("%s: the %s site, moved from the root: %s%s", base, s.Existing, strings.Join(moved, ", "), mainsNote(mains))

	// Every import of a moved package follows it.
	movedImport := func(importPath string) (string, bool) {
		for _, dir := range dirs {
			old := modulePath + "/" + dir
			if dir != webDir && (importPath == old || strings.HasPrefix(importPath, old+"/")) {
				return modulePath + "/" + path.Join(base, dir) + strings.TrimPrefix(importPath, old), true
			}
		}

		return "", false
	}
	rewritten, err := eachGoFile(a, func(rel string, data []byte) ([]byte, error) {
		out, _, err := app.RewriteImports(rel, data, movedImport)

		return out, err
	})
	if err != nil {
		return err
	}
	ch.didf("%d Go file(s): imports of the moved packages now name %s/%s/...", rewritten, modulePath, base)
	if webDir != "" {
		if err := s.rewriteWebBoundary(a, modulePath, webDir, base, ch); err != nil {
			return err
		}
		s.nameWorkspace(a, path.Join(base, webDir), ch)
	}

	// The generator program becomes the site's.
	if err := s.moveGenerator(a, g, base, dirs, ch); err != nil {
		return err
	}
	// The site level's bundle variable becomes the per-site APP_DIST.
	s.siteDist(a, ch)
	// The development processes and the environment template follow.
	s.promoteProcfile(a, base, webDir, flat, ch)
	s.promoteEnvTemplate(a, ch)

	// The README's sections that say where things are follow the tree.
	return s.promoteReadme(a, site, base, flat, ch)
}

func mainsNote(mains []string) string {
	if len(mains) == 0 {
		return ""
	}

	return ", " + strings.Join(mains, ", ")
}

// moveTree moves a file or directory to a new root-relative path, creating the parents.
func moveTree(a *app.App, from, to string) error {
	if err := os.MkdirAll(filepath.Dir(a.Abs(to)), 0o755); err != nil {
		return errors.Wrap(err, "os.MkdirAll()")
	}
	if err := os.Rename(a.Abs(from), a.Abs(to)); err != nil {
		return errors.Wrapf(err, "os.Rename(%s, %s)", from, to)
	}

	return nil
}

// rootMainFiles lists the non-test Go files of the root's main package, when the root is
// one: what serves the flat site.
func rootMainFiles(a *app.App) ([]string, error) {
	entries, err := os.ReadDir(a.Root)
	if err != nil {
		return nil, errors.Wrap(err, "os.ReadDir()")
	}
	var files []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") {
			continue
		}
		data, err := os.ReadFile(a.Abs(name))
		if err != nil {
			return nil, errors.Wrap(err, "os.ReadFile()")
		}
		if pkg, err := app.PackageName(name, data); err == nil && pkg == "main" {
			files = append(files, name)
		}
	}

	return files, nil
}

// eachGoFile hands every Go file of the application to edit and writes back the ones it
// changed, returning how many.
func eachGoFile(a *app.App, edit func(rel string, data []byte) ([]byte, error)) (int, error) {
	root, err := os.OpenRoot(a.Root)
	if err != nil {
		return 0, errors.Wrap(err, "os.OpenRoot()")
	}
	defer root.Close()
	changed := 0
	err = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return errors.Wrap(err, "fs.WalkDir()")
		}
		if d.IsDir() {
			if p != "." && skippedNames[d.Name()] {
				return fs.SkipDir
			}

			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}
		name := filepath.FromSlash(p)
		data, err := root.ReadFile(name)
		if err != nil {
			return errors.Wrap(err, "os.Root.ReadFile()")
		}
		edited, err := edit(p, data)
		if err != nil {
			return err
		}
		if bytes.Equal(edited, data) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return errors.Wrap(err, "fs.DirEntry.Info()")
		}
		if err := root.WriteFile(name, edited, info.Mode()); err != nil {
			return errors.Wrap(err, "os.Root.WriteFile()")
		}
		changed++

		return nil
	})
	if err != nil {
		return 0, errors.Wrap(err, "fs.WalkDir()")
	}

	return changed, nil
}

// consoleDistTags are the tags of the file's struct fields whose env tag is the console's
// bundle variable with the base's default.
func consoleDistTags(rel string, src []byte) []*ast.BasicLit {
	file, err := parser.ParseFile(token.NewFileSet(), rel, src, parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	var tags []*ast.BasicLit
	ast.Inspect(file, func(n ast.Node) bool {
		field, ok := n.(*ast.Field)
		if !ok || field.Tag == nil {
			return true
		}
		if tag, err := strconv.Unquote(field.Tag.Value); err == nil && reflect.StructTag(tag).Get("env") == consoleDistTag {
			tags = append(tags, field.Tag)
		}

		return true
	})

	return tags
}

// renamedDist is the file with the console's bundle field tagged per site, every identifier
// of the console's bundle name renamed the site's, and, in its comments, each whole word
// ConsoleDist Dist and consoleDist dist (a longer word that holds the name is left). A
// file that does not parse comes back as it is.
func renamedDist(rel string, src []byte) []byte {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, rel, src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return src
	}
	type span struct {
		start, end int
		text       string
	}
	var spans []span
	off := func(pos token.Pos) int { return fset.Position(pos).Offset }
	tags := consoleDistTags(rel, src)
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Ident:
			if to, ok := siteDistNames[n.Name]; ok {
				spans = append(spans, span{off(n.Pos()), off(n.End()), to})
			}
		case *ast.BasicLit:
			for _, tag := range tags {
				if off(n.Pos()) == off(tag.Pos()) {
					spans = append(spans, span{off(n.Pos()), off(n.End()), siteDistTag})
				}
			}
		}

		return true
	})
	for _, group := range file.Comments {
		for _, c := range group.List {
			renamed := renameWord(renameWord(c.Text, "ConsoleDist", "Dist"), "consoleDist", "dist")
			if renamed != c.Text {
				spans = append(spans, span{off(c.Pos()), off(c.End()), renamed})
			}
		}
	}
	if len(spans) == 0 {
		return src
	}
	slices.SortFunc(spans, func(x, y span) int { return x.start - y.start })
	var b bytes.Buffer
	at := 0
	for _, s := range spans {
		b.Write(src[at:s.start])
		b.WriteString(s.text)
		at = s.end
	}
	b.Write(src[at:])
	formatted, err := formatRewritten(rel, b.String())
	if err != nil {
		return src
	}

	return formatted
}

// renameWord writes a name in place of another wherever a comment holds the other as a word
// of its own: no letter, digit or "_" on either side of it.
func renameWord(text, name, to string) string {
	var b strings.Builder
	from := 0
	for {
		at := strings.Index(text[from:], name)
		if at < 0 {
			break
		}
		at += from
		end := at + len(name)
		b.WriteString(text[from:at])
		if (at == 0 || !wordChar(text[at-1])) && (end == len(text) || !wordChar(text[end])) {
			b.WriteString(to)
		} else {
			b.WriteString(name)
		}
		from = end
	}
	b.WriteString(text[from:])

	return b.String()
}

// wordChar reports whether the byte is a letter, a digit or "_".
func wordChar(c byte) bool {
	return c == '_' || ('A' <= c && c <= 'Z') || ('a' <= c && c <= 'z') || ('0' <= c && c <= '9')
}

// formatRewritten formats a Go file whose import paths were rewritten textually, so it
// is written as gofmt leaves it: a rewrite that changes where an import sorts (pkg/router
// to apps/console/pkg/router, now before pkg/config) leaves the block out of order
// otherwise, and gofmt and the lint refuse the promoted tree.
func formatRewritten(rel, text string) ([]byte, error) {
	formatted, err := format.Source([]byte(text))
	if err != nil {
		return nil, errors.Wrapf(err, "%s: format.Source()", rel)
	}

	return formatted, nil
}

// exists reports whether a root-relative path is there.
func exists(a *app.App, rel string) bool {
	_, err := os.Stat(a.Abs(rel))

	return err == nil
}

// rewriteWebBoundary renames the browser workspace's module boundary (its go.mod, there
// only to keep Go tooling out of node_modules) after the move, where its module is the
// workspace's path under the application's module; one named otherwise is listed.
func (Site) rewriteWebBoundary(a *app.App, modulePath, webDir, base string, ch *Change) error {
	rel := path.Join(base, webDir, "go.mod")
	if !exists(a, rel) {
		return nil // no boundary module: nothing to rename
	}
	data, mode, err := readFile(a, rel)
	if err != nil {
		return err
	}
	was, now := modulePath+"/"+webDir, modulePath+"/"+path.Join(base, webDir)
	f, unread := modfile.Parse(rel, data, nil)
	if unread == nil && f.Module != nil && f.Module.Mod.Path == was {
		return writeModuleLine(a, rel, f, now, mode)
	}
	ch.skipf("%s: its module line is not %s, so it was left as it is; name the module %s", rel, was, now)

	return nil
}

// writeModuleLine writes the go.mod with its module line naming the path.
func writeModuleLine(a *app.App, rel string, f *modfile.File, now string, mode os.FileMode) error {
	if err := f.AddModuleStmt(now); err != nil {
		return errors.Wrap(err, "modfile.File.AddModuleStmt()")
	}
	text, err := f.Format()
	if err != nil {
		return errors.Wrap(err, "modfile.File.Format()")
	}
	if err := os.WriteFile(a.Abs(rel), text, mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}

	return nil
}

// moveGenerator makes the flat generator program the first site's: its directory takes
// the site's name, its string arguments follow the moved directories, and the directive
// runs it under the new name.
func (s Site) moveGenerator(a *app.App, g *app.Generator, base string, dirs []string, ch *Change) error {
	oldDir := path.Dir(g.File)
	newDir := path.Join(path.Dir(oldDir), s.Existing+"generator")
	if oldDir != newDir {
		if _, err := os.Stat(a.Abs(newDir)); err == nil {
			return errors.Newf("%s already exists; the %s site's generator would move there", newDir, s.Existing)
		}
		if err := moveTree(a, oldDir, newDir); err != nil {
			return err
		}
	}
	file := path.Join(newDir, path.Base(g.File))
	data, mode, err := readFile(a, file)
	if err != nil {
		return err
	}
	formatted, _, err := app.MoveGeneratorDirs(file, data, func(dir string) (string, bool) {
		for _, moved := range dirs {
			if dir == moved || strings.HasPrefix(dir, moved+"/") {
				return path.Join(base, dir), true
			}
		}

		return "", false
	})
	if err != nil {
		return err
	}
	if err := os.WriteFile(a.Abs(file), formatted, mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	ch.didf("%s: the %s site's generator (was %s), reading and writing under %s", file, s.Existing, g.File, base)

	// The directive follows the directory.
	if oldDir != newDir {
		return moveDirectives(a, "./"+path.Base(oldDir), "./"+path.Base(newDir), ch)
	}

	return nil
}

// moveDirectives points the generate directives the scanner found running the old
// directory at the new one: in each file that holds one, on each line that is such a
// directive, the word that is the old directory, between blanks, is the new one. A line
// that is no directive is not read.
func moveDirectives(a *app.App, old, moved string, ch *Change) error {
	done := map[string]bool{}
	for _, d := range a.GoGenerate {
		if done[d.File] || !slices.Contains(strings.Fields(d.Command), old) {
			continue
		}
		done[d.File] = true
		src, mode, err := readFile(a, d.File)
		if err != nil {
			return err
		}
		fileLines := strings.SplitAfter(string(src), "\n")
		for i, line := range fileLines {
			if strings.HasPrefix(strings.TrimLeft(line, " \t"), "//go:generate ") {
				fileLines[i] = withBlankWord(line, old, moved)
			}
		}
		if err := os.WriteFile(a.Abs(d.File), []byte(strings.Join(fileLines, "")), mode); err != nil {
			return errors.Wrap(err, "os.WriteFile()")
		}
		ch.didf("%s: runs %s", d.File, moved)
	}

	return nil
}

// withBlankWord is the line with each word between blanks that is old written as new.
func withBlankWord(line, old, replacement string) string {
	var b strings.Builder
	for i := 0; i < len(line); {
		if line[i] == ' ' || line[i] == '\t' || line[i] == '\n' || line[i] == '\r' {
			b.WriteByte(line[i])
			i++

			continue
		}
		end := i
		for end < len(line) && line[end] != ' ' && line[end] != '\t' && line[end] != '\n' && line[end] != '\r' {
			end++
		}
		if line[i:end] == old {
			b.WriteString(replacement)
		} else {
			b.WriteString(line[i:end])
		}
		i = end
	}

	return b.String()
}

// The site level's bundle variable in the base and in the sites layout. The level is
// SiteConfiguration in both; the base names the console's bundle (APP_CONSOLE_DIST, with a
// default under web/), and a site names its own (APP_DIST, required), since the level is
// declared once and every site's process supplies its own values.
const (
	consoleDistTag = "APP_CONSOLE_DIST,default=web/dist/console"
	siteDistTag    = "`env:\"APP_DIST,required\"`"
)

// siteDistNames are the names the bundle's field and its accessor's variable take: the
// console's, and the site's.
var siteDistNames = map[string]string{"ConsoleDist": "Dist", "consoleDist": "dist"}

// siteDist makes the site level's bundle variable the per-site APP_DIST across the Go files:
// the field whose env tag reads APP_CONSOLE_DIST with the base's default takes the per-site
// tag, and every identifier that is the console's name for the bundle takes the site's, and
// so does that name where a comment spells it as a word of its own.
func (Site) siteDist(a *app.App, ch *Change) {
	tagged := 0
	if _, err := eachGoFile(a, func(rel string, data []byte) ([]byte, error) {
		tagged += len(consoleDistTags(rel, data))

		return data, nil
	}); err != nil || tagged == 0 {
		ch.skipf("no field reads APP_CONSOLE_DIST with the default web/dist/console, so the bundle's variable was left as it is; make SiteConfiguration read the bundle from APP_DIST, required per site process, and name the field and its accessor Dist")

		return
	}
	changed, err := eachGoFile(a, func(rel string, data []byte) ([]byte, error) {
		return renamedDist(rel, data), nil
	})
	if err != nil {
		ch.skipf("the site level's bundle variable could not be rewritten (%v); make SiteConfiguration read the bundle from APP_DIST, required per site process, in place of APP_CONSOLE_DIST", err)

		return
	}
	ch.didf("%d file(s): the site level reads the bundle from APP_DIST, required per site process (was APP_CONSOLE_DIST with a default under web/)", changed)
}

var (
	// goRunRootRE is the flat Procfile's serve command.
	goRunRootRE = regexp.MustCompile(`(\bgo run(?: -[^ ]+)* )\.(['"\s]|$)`)
	// portOnLineRE finds a PORT assignment on a process line, and apiPortOnLineRE the
	// port a browser process hands its proxy.
	portOnLineRE    = regexp.MustCompile(`\bPORT=(\d+)`)
	apiPortOnLineRE = regexp.MustCompile(`\bAPI_PORT=(\d+)`)
	// cdWebRE is a process line's change into the browser workspace.
	cdWebRE = regexp.MustCompile(`\bcd ([A-Za-z0-9_./-]+) && `)
	// serverProcessRE is the base's serve process name, and webProcessRE its browser
	// process's: on a promotion the first becomes the existing site's name and the second
	// that name with -web, as every later site's browser process is named.
	serverProcessRE = regexp.MustCompile(`(?m)^server:`)
	webProcessRE    = regexp.MustCompile(`(?m)^console:`)
	// distAssignRE and startScriptRE are what a copied process line carries of the first site.
	distAssignRE  = regexp.MustCompile(`APP_DIST=[^ ]+`)
	startScriptRE = regexp.MustCompile(`start:\w+`)
	// publicURLAssignRE is the address a process line hands the links its site mails.
	publicURLAssignRE = regexp.MustCompile(`\bAPP_PUBLIC_URL=[^ ]+`)
)

// flatBrowserStart is how a flat application's browser process starts its development
// server: the proxy's target under API_PORT, and no PORT.
const flatBrowserStart = "API_PORT=${PORT} env -u PORT bun run start:"

// siteBrowserStart gives a flat application's browser process the site's port. The
// process hands its proxy the port as API_PORT and runs without PORT, which Angular's
// development server would take for its own. A process file from before API_PORT has
// the bare start command and a proxy that reads PORT, and keeps that shape.
func siteBrowserStart(procfile string, port int) string {
	if strings.Contains(procfile, flatBrowserStart) {
		return strings.ReplaceAll(procfile, flatBrowserStart, fmt.Sprintf("API_PORT=%d env -u PORT bun run start:", port))
	}

	return strings.ReplaceAll(procfile, "&& bun run start:", fmt.Sprintf("&& PORT=%d bun run start:", port))
}

// promoteProcfile makes the flat serve process the first site's: it runs apps/<first>
// with the site's PORT, APP_DIST, and APP_SERVICE_NAME inline, and the browser process
// changes into the moved workspace. The comment at the head of the file follows where it
// is still the one impulse new wrote (promoteProcfileHeader); flat is what the workspace
// held before the promotion moved it.
func (s Site) promoteProcfile(a *app.App, base, webDir string, flat *flatBrowsers, ch *Change) {
	data, mode, err := readFile(a, "Procfile")
	if err != nil {
		ch.skipf("Procfile: not read (%v); run the %s site with go run ./%s and its PORT, APP_DIST, and APP_SERVICE_NAME", err, s.Existing, base)

		return
	}
	port := s.templatePort(a)
	text := string(data)
	dist := path.Join(base, "dist")
	if webDir != "" {
		dist = path.Join(base, webDir, "dist", s.webProject(a, base, webDir))
	}
	edited := goRunRootRE.ReplaceAllString(text, fmt.Sprintf("APP_SERVICE_NAME=%s PORT=%d APP_DIST=%s ${1}./%s${2}", s.Existing, port, dist, base))
	// The browser process is renamed before the serve process takes the site's name, so
	// an existing site called console does not rename both lines twice.
	edited = webProcessRE.ReplaceAllString(edited, s.Existing+"-web:")
	edited = serverProcessRE.ReplaceAllString(edited, s.Existing+":")
	if webDir != "" {
		edited = cdWebRE.ReplaceAllStringFunc(edited, func(m string) string {
			sm := cdWebRE.FindStringSubmatch(m)
			if path.Clean(sm[1]) != webDir {
				return m
			}

			return fmt.Sprintf("cd %s && ", path.Join(base, webDir))
		})
		edited = siteBrowserStart(edited, port)
		edited = strings.ReplaceAll(edited, "/dev/tcp/127.0.0.1/${PORT})", fmt.Sprintf("/dev/tcp/127.0.0.1/%d)", port))
	}
	edited, header, headerWritten, err := s.promoteProcfileHeader(edited, flat)
	if err != nil {
		ch.skipf("Procfile: not written (%v)", err)

		return
	}
	if edited != text {
		if err := os.WriteFile(a.Abs("Procfile"), []byte(edited), mode); err != nil {
			ch.skipf("Procfile: not written (%v)", err)

			return
		}
	}
	s.reportPromotedProcfile(edited, base, webDir, dist, port, ch)
	switch {
	case headerWritten:
		ch.didf("Procfile: the comment at its head describes the sites layout's processes: each site's server is the process named for the site, and its first browser application's dev server <site>-web")
	case header != "":
		ch.handf("Procfile", strings.TrimSuffix(header, "\n"), "the comment at its head is not the one impulse new writes, so it was left as it is: where it still describes the processes `server` and `console`, each site's server is the process named for the site now, and its first browser application's dev server `<site>-web`. The sites layout's comment, in the tool's words:")
	}
}

// reportPromotedProcfile holds the Procfile, as promoteProcfile left it, to what the
// promotion means to write: the serve process is the existing site's (named for it, running
// ./<base> with its APP_SERVICE_NAME and PORT), and, where the site has a browser
// workspace, the browser process is the site's (named <site>-web, changing into the moved
// workspace). What holds is said done; what does not is handed to the agent.
func (s Site) reportPromotedProcfile(procfile, base, webDir, dist string, port int, ch *Change) {
	served := fmt.Sprintf("the %s process runs ./%s with PORT=%d, APP_DIST=%s, and APP_SERVICE_NAME=%s inline", s.Existing, base, port, dist, s.Existing)
	serveHalf := fmt.Sprintf("name the process `server` `%s`; in the serve process, `go run .` (with its flags) becomes `APP_SERVICE_NAME=%s PORT=%d APP_DIST=%s go run ./%s`", s.Existing, s.Existing, port, dist, base)
	opening := fmt.Sprintf("the application is in the sites layout now and the Procfile still runs it from the root. Make its processes the %s site's: ", s.Existing)
	serveHeld, webHeld := false, false
	for _, entry := range lines.ReadProcfile(procfile).Entries() {
		words := lines.CommandWords(entry.Command)
		switch entry.Name {
		case s.Existing:
			serveHeld = serveHeld || (slices.Contains(words, "./"+base) && slices.Contains(words, "APP_SERVICE_NAME="+s.Existing) && slices.Contains(words, fmt.Sprintf("PORT=%d", port)))
		case s.Existing + "-web":
			webHeld = webHeld || followedBy(words, "cd", path.Join(base, webDir))
		}
	}
	if webDir == "" {
		if serveHeld {
			ch.didf("Procfile: %s", served)

			return
		}
		ch.handf("Procfile", "", "%s%s. A comment that describes the processes follows them.", opening, serveHalf)

		return
	}
	moved := path.Join(base, webDir)
	webHalf := fmt.Sprintf("name the process `console` `%s-web`; in the browser process, `cd %s` becomes `cd %s`, `API_PORT=${PORT}` becomes `API_PORT=%d`, and the wait on `/dev/tcp/127.0.0.1/${PORT}` waits on `%d`", s.Existing, webDir, moved, port, port)
	switch {
	case serveHeld && webHeld:
		ch.didf("Procfile: %s; the browser process, %s-web, changes into %s", served, s.Existing, moved)
	case serveHeld:
		ch.didf("Procfile: %s", served)
		ch.handf("Procfile", "", "%s.", webHalf)
	case webHeld:
		ch.didf("Procfile: the browser process, %s-web, changes into %s", s.Existing, moved)
		ch.handf("Procfile", "", "%s.", serveHalf)
	default:
		ch.handf("Procfile", "", "%sname the process `server` `%s` and the process `console` `%s-web`; in the serve process, `go run .` (with its flags) becomes `APP_SERVICE_NAME=%s PORT=%d APP_DIST=%s go run ./%s`; in the browser process, `cd %s` becomes `cd %s`, `API_PORT=${PORT}` becomes `API_PORT=%d`, and the wait on `/dev/tcp/127.0.0.1/${PORT}` waits on `%d`. A comment that describes the processes follows them.", opening, s.Existing, s.Existing, s.Existing, port, dist, base, webDir, moved, port, port)
	}
}

// followedBy reports whether a word of the command is first directly followed by second.
func followedBy(words []string, first, second string) bool {
	for i := 0; i+1 < len(words); i++ {
		if words[i] == first && words[i+1] == second {
			return true
		}
	}

	return false
}

// templatePort reads the flat PORT from the environment template, or the base's default.
func (Site) templatePort(a *app.App) int {
	if a.EnvTemplate == "" {
		return 8080
	}
	data, _, err := readFile(a, a.EnvTemplate)
	if err != nil {
		return 8080
	}
	if value, ok := lines.ReadEnv(string(data)).Value("PORT"); ok {
		if p, err := strconv.Atoi(value); err == nil {
			return p
		}
	}

	return 8080
}

// webProject is the name of the site's browser project: the one its generator writes into.
func (Site) webProject(a *app.App, base, webDir string) string {
	if webDir == "" {
		return ""
	}
	projects, err := a.ReadAngular(path.Join(base, webDir))
	if err != nil || len(projects) == 0 {
		return ""
	}

	return projects[0].Name
}

// promoteEnvTemplate moves PORT and the bundle directory out of the shared template: they
// differ per site, so each site's process sets them.
func (s Site) promoteEnvTemplate(a *app.App, ch *Change) {
	if a.EnvTemplate == "" {
		return
	}
	data, mode, err := readFile(a, a.EnvTemplate)
	if err != nil {
		return
	}
	env := lines.ReadEnv(string(data))
	// Each line is replaced by one or two, so the lines are walked from the last.
	all := env.Lines()
	for i := len(all) - 1; i >= 0; i-- {
		l := all[i]
		switch {
		case l.Kind == lines.Assigned && l.Exported && l.Name == "PORT" && digits(l.Value):
			env.Replace(i, "# PORT and APP_DIST differ per site, so the Procfile sets them per process.\n# export PORT=\n")
		case l.Kind == lines.Offered && l.Name == "APP_CONSOLE_DIST":
			env.Replace(i, "# export APP_DIST=\n")
		case l.Kind == lines.Heading && l.Level == "site" && strings.TrimLeft(l.Text, " \t") == "# --- site: the served site ---":
			env.Replace(i, "# --- site: one served site; per process, set by the Procfile ---\n")
		}
	}
	edited := env.String()
	if edited == string(data) {
		return
	}
	if err := os.WriteFile(a.Abs(a.EnvTemplate), []byte(edited), mode); err != nil {
		ch.skipf("%s: not written (%v)", a.EnvTemplate, err)

		return
	}
	ch.didf("%s: PORT and APP_DIST are per site now, set by the Procfile per process", a.EnvTemplate)
}

// digits reports whether the value is a number written in digits alone.
func digits(value string) bool {
	if value == "" {
		return false
	}
	for _, c := range value {
		if c < '0' || c > '9' {
			return false
		}
	}

	return true
}

// collectionFunc is the generated router's function that answers its permission collection.
const collectionFunc = "Collection"

// unionAnchor is the base data level's use of the one router's collection: the
// expression the auths' settings take the collection they hand the permission engine
// from.
const unionAnchor = "router.Collection()"

// secretRetirementNeedle is the call an application made before the library's migrate
// command retires a version of the application secret through, handed the secret holders
// of every resources package by name.
const secretRetirementNeedle = "RetireSecretVersion("

// The packages the generated Collection() needs: the engine's collection type and the
// error package it wraps with.
const (
	accessImport = "github.com/impulseframework/impulse/access"
	errorsImport = "github.com/go-playground/errors/v5"
)

// resourceImport is the package whose BoundAuth names the auth a request came through,
// which the engine impulse add auth declares reads.
const resourceImport = "github.com/impulseframework/impulse/resource"

// union makes the collection the auths hand to the permission engine the union of every
// named site's router collection: the aliased import, Collection() over
// access.UnionCollection, and the construction reading Collection() before it hands the
// collection on; the tests outside the sites that read the router's collection read
// Collection() too (unionTests). The construction is looked for outside the sites: a
// site's App reads its own router's collection for its session masks, and that use is the
// site's.
func (s Site) union(a *app.App, modulePath, first string, ch *Change) error {
	routerPath := modulePath + "/" + path.Join(sitesDir, first, "pkg/router")
	rel, data, mode, err := goFileWhere(a, sitesDir, func(rel string, data []byte) (bool, error) {
		return len(routerCollectionCalls(rel, data, routerPath).calls) > 0, nil
	})
	if err != nil {
		return err
	}
	if rel == "" {
		// Which line to say is read from the text: a file that passes the expression and
		// imports no router at the moved path.
		if rel, _, _, err = findFileCallingOutside(a, unionAnchor, sitesDir); err != nil {
			return err
		}
		if rel != "" {
			ch.skipf("%s: does not import %s, so the collection was not made the union; hand the auths access.UnionCollection over every site's router collection", rel, strconv.Quote(routerPath))

			return nil
		}
		ch.skipf("no package passes router.Collection() to an auth, so the collection was not made the union; hand the auths access.UnionCollection over every site's router collection, as the reference's pkg/config does")

		return nil
	}
	found := routerCollectionCalls(rel, data, routerPath)
	if found.functions > 1 {
		ch.skipf("%s: more than one function reads router.Collection(), so the collection was not made the union; hand the auths access.UnionCollection over every site's router collection", rel)

		return nil
	}
	alias := first + "router"
	text, ok := readCollectionBefore(data, found, alias)
	if !ok {
		ch.skipf("%s: the function passing router.Collection() returns no error to hand Collection()'s to, so the collection was not made the union; hand the auths access.UnionCollection over every site's router collection", rel)

		return nil
	}
	for _, importPath := range []string{accessImport, errorsImport} {
		if text, err = app.AddImport(rel, text, importPath); err != nil {
			return err
		}
	}
	text = []byte(strings.TrimRight(string(text), "\n") + fmt.Sprintf(`

// Collection is the application's whole permission registry: the union of every site's
// generated collection. The sites share one policy store, so the permission engine holds
// every grant, the role file's and a stored one alike, to everything any site registers;
// a resource several sites serve is declared identically in each and appears once, and
// access.UnionCollection refuses sites that disagree on one.
func Collection() (access.PermissionCollection, error) {
	collection, err := access.UnionCollection(%s.Collection())
	if err != nil {
		return nil, errors.Wrap(err, "access.UnionCollection()")
	}

	return collection, nil
}
`, alias))
	formatted, err := format.Source(text)
	if err != nil {
		return errors.Wrap(err, "format.Source()")
	}
	if err := os.WriteFile(a.Abs(rel), formatted, mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	ch.didf("%s: the auths take Collection(), access.UnionCollection over every site's router collection (the %s site's to start)", rel, first)

	return s.unionTests(a, modulePath, first, rel, ch)
}

// unionTests has the tests outside the sites that read the first site's router collection
// read Collection(), the union the auths take, as the two-site starting application's own
// tests do: the role test validates each auth's role file against it, and the served
// suite's harness constructs the auth over it, so an auth whose grants name another
// site's resources validates in the tests as it does at start. The statement that holds
// the first call is preceded by the read, its error failing the test, and every call from
// there to the end of the function becomes the read's result; the union's package
// (unionRel's) is imported, and the router's import goes where nothing else names it. A
// test that reads the collection in more than one function, outside a test's function, or
// beside a name collection of its own is left as it is, and a skipped line names the call
// to change.
func (Site) unionTests(a *app.App, modulePath, first, unionRel string, ch *Change) error {
	routerPath := modulePath + "/" + path.Join(sitesDir, first, "pkg/router")
	unionPath := modulePath + "/" + path.Dir(unionRel)
	var tests []string
	err := walkOwnSources(a, func(_ *os.Root, rel string, _ fs.FileMode, isGo, _ bool) error {
		if isGo && strings.HasSuffix(rel, "_test.go") && !strings.HasPrefix(rel, sitesDir+"/") {
			tests = append(tests, rel)
		}

		return nil
	})
	if err != nil {
		return err
	}
	for _, rel := range tests {
		data, mode, err := readFile(a, rel)
		if err != nil {
			return err
		}
		found := routerCollectionCalls(rel, data, routerPath)
		if len(found.calls) == 0 {
			continue
		}
		local := path.Base(routerPath)
		if found.spec.Name != nil {
			local = found.spec.Name.Name
		}
		call := local + "." + collectionFunc + "()"
		qualifier := unionQualifier(found.file, rel, unionRel, unionPath)
		text, why := readUnionInTest(data, found, local, qualifier, unionPath)
		if why != "" {
			ch.skipf("%s: %s the %s site's router collection (%s), so the test was left as it is; read Collection() of %s there, the union of every site's router collection the auths take, with its error handled", rel, why, first, call, unionPath)

			continue
		}
		if qualifier != "" {
			if text, err = app.AddImport(rel, text, unionPath); err != nil {
				return err
			}
		}
		formatted, err := format.Source(text)
		if err != nil {
			return errors.Wrapf(err, "format.Source(): %s after the edit", rel)
		}
		if err := os.WriteFile(a.Abs(rel), formatted, mode); err != nil {
			return errors.Wrap(err, "os.WriteFile()")
		}
		ch.didf("%s: reads Collection(), the union of every site's router collection the auths take, in place of the %s site's router collection", rel, first)
	}

	return nil
}

// collectionCalls are a file's calls of Collection on the name the file imports a router
// under, in code: the import's spec, the calls, and how many functions hold one.
type collectionCalls struct {
	fset      *token.FileSet
	file      *ast.File
	spec      *ast.ImportSpec
	calls     []*ast.CallExpr
	functions int
}

// routerCollectionCalls parses the file and finds its calls of Collection() on the name it
// imports the router path under; none where it does not import the path or does not parse.
func routerCollectionCalls(rel string, src []byte, routerPath string) collectionCalls {
	found := collectionCalls{fset: token.NewFileSet()}
	file, err := parser.ParseFile(found.fset, rel, src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return found
	}
	found.file = file
	local := ""
	for _, spec := range file.Imports {
		if p, err := strconv.Unquote(spec.Path.Value); err == nil && p == routerPath {
			found.spec, local = spec, path.Base(p)
			if spec.Name != nil {
				local = spec.Name.Name
			}
		}
	}
	if found.spec == nil {
		return found
	}
	for _, d := range file.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		before := len(found.calls)
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 0 {
				return true
			}
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == collectionFunc {
				if x, ok := sel.X.(*ast.Ident); ok && x.Name == local {
					found.calls = append(found.calls, call)
				}
			}

			return true
		})
		if len(found.calls) > before {
			found.functions++
		}
	}

	return found
}

// readCollectionBefore rewrites the statement holding the first call of the router's
// Collection() to read Collection() first: the statement is preceded by the read and its
// error check at the same indentation, below any comment over it, returning the enclosing
// function's zero results with the error, and every call of the router's Collection() from
// that statement to the end of its function becomes the read's result: the data level
// hands it to each auth it constructs, and each takes the union. The router's import takes
// the alias. ok is false when the function returns no error to hand Collection()'s to.
func readCollectionBefore(src []byte, found collectionCalls, alias string) (edited []byte, ok bool) {
	fset := found.fset
	off := func(pos token.Pos) int { return fset.Position(pos).Offset }
	fn, stmt := enclosingStatement(found.file, found.calls[0].Pos())
	if fn == nil || stmt == nil {
		return src, true
	}
	results := zeroResults(fn.Type.Results)
	if results == "" {
		return src, false
	}
	text := string(src)
	offset := off(stmt.Pos())
	lineStart := strings.LastIndex(text[:offset], "\n") + 1
	line := text[lineStart:]
	indent := line[:len(line)-len(strings.TrimLeft(line, "\t "))]
	read := indent + "collection, err := Collection()\n" +
		indent + "if err != nil {\n" +
		indent + "\treturn " + results + "\n" +
		indent + "}\n\n"
	type span struct {
		start, end int
		text       string
	}
	spans := []span{{off(found.spec.Pos()), off(found.spec.End()), alias + " " + found.spec.Path.Value}, {lineStart, lineStart, read}}
	for _, call := range found.calls {
		if call.Pos() >= stmt.Pos() && call.End() <= fn.End() {
			spans = append(spans, span{off(call.Pos()), off(call.End()), "collection"})
		}
	}
	var b strings.Builder
	at := 0
	for _, s := range spans {
		b.WriteString(text[at:s.start])
		b.WriteString(s.text)
		at = s.end
	}
	b.WriteString(text[at:])

	return []byte(b.String()), true
}

// enclosingStatement finds the function declaration and the innermost statement of a
// block that hold the position.
func enclosingStatement(f *ast.File, pos token.Pos) (*ast.FuncDecl, ast.Stmt) {
	for _, decl := range f.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Body == nil || pos < fd.Body.Pos() || pos >= fd.Body.End() {
			continue
		}
		var stmt ast.Stmt
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			block, ok := n.(*ast.BlockStmt)
			if !ok {
				return true
			}
			for _, s := range block.List {
				if pos >= s.Pos() && pos < s.End() {
					stmt = s // the innermost block's statement is visited last
				}
			}

			return true
		})

		return fd, stmt
	}

	return nil, nil
}

// zeroResults renders the return a function's error path makes, "nil, err" for a
// function returning a value and an error: each result's zero value, with the last one
// err. It is empty when the last result is not an error.
func zeroResults(results *ast.FieldList) string {
	if results == nil || len(results.List) == 0 {
		return ""
	}
	var values []string
	for _, field := range results.List {
		for range max(len(field.Names), 1) {
			values = append(values, zeroValue(field.Type))
		}
	}
	last, ok := results.List[len(results.List)-1].Type.(*ast.Ident)
	if !ok || last.Name != "error" {
		return ""
	}
	values[len(values)-1] = plainErr

	return strings.Join(values, ", ")
}

// nilValue is the zero value of every type that has one.
const nilValue = "nil"

// zeroValue renders the zero value of a type as written.
func zeroValue(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.Ident:
		switch t.Name {
		case "string":
			return `""`
		case "bool":
			return "false"
		case "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64", "uintptr", "float32", "float64", "complex64", "complex128", "byte", "rune":
			return "0"
		case "error", "any":
			return nilValue
		default:
			return t.Name + "{}"
		}
	case *ast.SelectorExpr:
		if pkg, ok := t.X.(*ast.Ident); ok {
			return pkg.Name + "." + t.Sel.Name + "{}"
		}

		return nilValue
	default:
		return nilValue
	}
}

// unionCall is the access.UnionCollection call of a file, as its parse holds it.
type unionCall struct {
	fset *token.FileSet
	file *ast.File
	call *ast.CallExpr
}

// unionCallOf parses the file and finds its first call of UnionCollection on the name it
// imports the access package under, in code; nil where it has none or does not parse.
func unionCallOf(rel string, src []byte) *unionCall {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, rel, src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	local := ""
	for _, spec := range file.Imports {
		if p, err := strconv.Unquote(spec.Path.Value); err == nil && p == accessImport {
			local = path.Base(p)
			if spec.Name != nil {
				local = spec.Name.Name
			}
		}
	}
	if local == "" {
		return nil
	}
	var found *ast.CallExpr
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || found != nil {
			return found == nil
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "UnionCollection" {
			if x, ok := sel.X.(*ast.Ident); ok && x.Name == local {
				found = call
			}
		}

		return found == nil
	})
	if found == nil {
		return nil
	}

	return &unionCall{fset: fset, file: file, call: found}
}

// findUnionFile finds the first hand-written Go file that calls access.UnionCollection in
// code, with its contents, its mode and the call.
func findUnionFile(a *app.App) (rel string, data []byte, mode os.FileMode, union *unionCall, err error) {
	rel, data, mode, err = goFileWhere(a, "", func(rel string, data []byte) (bool, error) {
		return unionCallOf(rel, data) != nil, nil
	})
	if err != nil || rel == "" {
		return rel, data, mode, nil, err
	}

	return rel, data, mode, unionCallOf(rel, data), nil
}

// appendedArgument is the file with the argument appended to the call's arguments, after
// the last one, a call written an argument a line included.
func (u *unionCall) appendedArgument(src []byte, argument string) []byte {
	rparen := u.fset.Position(u.call.Rparen).Offset
	text := argument
	if n := len(u.call.Args); n > 0 {
		text = ", " + argument
		if bytes.Contains(src[u.fset.Position(u.call.Args[n-1].End()).Offset:rparen], []byte(",")) {
			text = argument + ",\n"
		}
	}

	return slices.Concat(src[:rparen], []byte(text), src[rparen:])
}

// withoutArgument is the file with the call's argument that is a call of Collection() on
// the alias cut, with the comma that joined it, the other arguments left on the lines they
// stand on; false where the call has no such argument.
func (u *unionCall) withoutArgument(src []byte, alias string) ([]byte, bool) {
	args := u.call.Args
	i := slices.IndexFunc(args, func(arg ast.Expr) bool {
		call, ok := arg.(*ast.CallExpr)
		if !ok || len(call.Args) != 0 {
			return false
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != collectionFunc {
			return false
		}
		x, ok := sel.X.(*ast.Ident)

		return ok && x.Name == alias
	})
	if i < 0 {
		return src, false
	}
	off := func(pos token.Pos) int { return u.fset.Position(pos).Offset }
	from, to := off(args[i].Pos()), off(args[i].End())
	switch {
	case i < len(args)-1:
		to = off(args[i+1].Pos())
	case i > 0:
		from = off(args[i-1].End())
	}

	return slices.Concat(src[:from], src[to:]), true
}

// aliasesSiteRouter reports whether the file imports a site's router under an alias.
func aliasesSiteRouter(file *ast.File) bool {
	for _, spec := range file.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err == nil && spec.Name != nil && strings.HasSuffix(spec.Name.Name, "router") && strings.HasSuffix(p, "/pkg/router") {
			return true
		}
	}

	return false
}

// extendUnion adds a site's router collection to an existing union.
func (s Site) extendUnion(a *app.App, modulePath string, ch *Change) error {
	rel, data, mode, union, err := findUnionFile(a)
	if err != nil {
		return err
	}
	if rel == "" {
		ch.skipf("no package calls access.UnionCollection, so the %s site's router collection is not in the roles' registry; add %s/%s/pkg/router's Collection() to the union", s.Name, sitesDir, s.Name)

		return nil
	}
	alias := s.Name + "router"
	if !aliasesSiteRouter(union.file) {
		ch.skipf("%s: no aliased site router import to add %s beside; import %s/%s/pkg/router and add its Collection() to the union", rel, alias, sitesDir, s.Name)

		return nil
	}
	edited, unformed := app.AddNamedImport(rel, union.appendedArgument(data, alias+".Collection()"), alias, modulePath+"/"+path.Join(sitesDir, s.Name, "pkg/router"))
	switch {
	case unformed != nil:
		ch.skipf("%s: the access.UnionCollection call is not in the shape the tool edits; add %s.Collection() to it by hand", rel, alias)
	default:
		if err := os.WriteFile(a.Abs(rel), edited, mode); err != nil {
			return errors.Wrap(err, "os.WriteFile()")
		}
		ch.didf("%s: the %s site's router collection joins the union", rel, s.Name)
	}

	return nil
}

// directiveLine is one go:generate directive of a file: its words after the directive, and
// the byte range of its line, the line end included.
type directiveLine struct {
	words      []string
	start, end int
}

// runs reports whether the directive is "go run ./<dir>".
func (d directiveLine) runs(dir string) bool {
	return len(d.words) == 3 && goRunAt(d.words, 0) && d.words[2] == "./"+dir
}

// goGenerateLines reads a Go file's go:generate directives from the comments its parse
// holds.
func goGenerateLines(rel string, src []byte) ([]directiveLine, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, rel, src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, errors.Wrap(err, "parser.ParseFile()")
	}
	var directives []directiveLine
	for _, group := range file.Comments {
		for _, c := range group.List {
			command, ok := strings.CutPrefix(c.Text, "//go:generate ")
			if !ok {
				continue
			}
			start := fset.Position(c.Pos()).Offset
			start = bytes.LastIndexByte(src[:start], '\n') + 1
			end := fset.Position(c.End()).Offset
			if end < len(src) && src[end] == '\n' {
				end++
			}
			directives = append(directives, directiveLine{words: strings.Fields(command), start: start, end: end})
		}
	}

	return directives, nil
}

// findFileCallingOutside finds the first non-test, non-generated Go file, not under the
// root-relative directory dir (an empty dir leaves none out), whose text contains needle,
// with its contents and mode: a read that decides what a line says.
func findFileCallingOutside(a *app.App, needle, dir string) (rel string, data []byte, mode os.FileMode, err error) {
	return goFileWhere(a, dir, func(_ string, data []byte) (bool, error) {
		return strings.Contains(string(data), needle), nil
	})
}

// goFileWhere finds the first Go file of the application, neither a test nor generated
// nor under the root-relative directory dir (an empty dir leaves none out), that match
// takes, with its contents and mode.
func goFileWhere(a *app.App, dir string, match func(rel string, data []byte) (bool, error)) (rel string, data []byte, mode os.FileMode, err error) {
	for _, f := range a.GoFiles() {
		if strings.HasSuffix(f, "_test.go") || strings.HasPrefix(path.Base(f), "zz_gen_") {
			continue
		}
		if dir != "" && strings.HasPrefix(f, dir+"/") {
			continue
		}
		if _, err := os.Stat(a.Abs(f)); err != nil {
			continue // moved since the scan
		}
		d, m, err := readFile(a, f)
		if err != nil {
			return "", nil, 0, err
		}
		matched, err := match(f, d)
		if err != nil {
			return "", nil, 0, err
		}
		if matched {
			return f, d, m, nil
		}
	}

	return "", nil, 0, nil
}

// handSecretHolders hands the retirement of a secret version the secret holders of the
// resources package in dir: <name>.SecretHolders() joins the SecretHolders of the Command
// the application declares its migrate command with, where name is how the file imports
// the package, or the given name, under which the import is added when the file has none.
// The value is edited on the file's syntax tree, in the shapes the base writes alone; in
// any other, the file is left and a skipped line says what to add. An application made
// before the library's migrate command, which retires a version itself, is left with a
// skipped line too; one that retires no version is left to impulse check, which says what
// that means.
func (Site) handSecretHolders(a *app.App, dir, name string, ch *Change) error {
	command, mode, err := commandHoldersFile(a)
	if err != nil {
		return err
	}
	if command == nil {
		rel, err := retiringFile(a)
		if err != nil {
			return err
		}
		if rel != "" {
			ch.skipf("%s: the application retires a secret version itself (resource.RetireSecretVersion) and declares no deployment.Command, so %s was not added; hand the call %s.SecretHolders() too, which impulse check holds it to (secret-holders)", rel, dir, name)
		}

		return nil
	}
	rel := command.rel
	importPath := a.GoMod.Module.Mod.Path + "/" + dir
	if imported := importedAs(command.file, importPath); imported != "" {
		name = imported
	}
	element := name + ".SecretHolders()"
	edited, ok, err := command.joinHolders(element)
	if err != nil {
		return err
	}
	if !ok {
		ch.skipf("%s: the command's SecretHolders is not written as the base writes it (one package's SecretHolders(), or several joined by slices.Concat), so %s was not added; join %s.SecretHolders() to it, which impulse check holds it to (secret-holders)", rel, dir, name)

		return nil
	}
	if edited == nil {
		return nil
	}
	alias := ""
	if name != importName(&ast.ImportSpec{}, importPath) {
		alias = name
	}
	if edited, err = app.AddNamedImport(rel, edited, alias, importPath); err != nil {
		return err
	}
	if err := os.WriteFile(a.Abs(rel), edited, mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	ch.didf("%s: the retirement of a secret version reads the %s package too (%s joins the command's SecretHolders), so a secret a resource of that package comes to store is written again when a version is retired", rel, dir, element)

	return nil
}

// retiringFile is the first Go file of the application, neither a test nor generated, that
// calls resource.RetireSecretVersion itself, as the migrate command of an application made
// before the library's did; empty where none does.
func retiringFile(a *app.App) (string, error) {
	rel, _, _, err := goFileWhere(a, "", func(rel string, data []byte) (bool, error) {
		if !strings.Contains(string(data), secretRetirementNeedle) {
			return false, nil
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, rel, data, parser.SkipObjectResolution)
		if err != nil {
			return false, errors.Wrap(err, "parser.ParseFile()")
		}
		resourceName := importedAs(f, resourceImport)
		if resourceName == "" {
			return false, nil
		}
		found := false
		ast.Inspect(f, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok && isSelector(call.Fun, resourceName, strings.TrimSuffix(secretRetirementNeedle, "(")) {
				found = true
			}

			return !found
		})

		return found, nil
	})

	return rel, err
}

// isHoldersCall reports a call of an imported package's SecretHolders().
func isHoldersCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "SecretHolders" {
		return false
	}
	_, ok = sel.X.(*ast.Ident)

	return ok
}

// sharedGenerator lays in the shared resource package and its generator: it reads
// pkg/sharedresources and emits its TypeScript into every site's browser application, and
// the directive runs it after the sites'.
func (s Site) sharedGenerator(a *app.App, ch *Change) error {
	if err := writeNew(a, path.Join(sharedPackage, "sharedresources.go"), `// Package sharedresources holds what every site's browser application needs in the
// same shape: the enumerations. The shared generator reads this package and emits its
// TypeScript into each site's web application; no handlers or routes are generated
// from it, since each site serves its own resources from its own package. It starts
// empty: a type both sites' pages spell the same way moves here.
package sharedresources
`); err != nil {
		return err
	}
	migrations := "file://schema/migrations"
	if dir := appMigrationsDir(a); dir != "" {
		migrations = fileScheme + dir
	}
	p := a.Profile()
	var targets strings.Builder
	var sites []string
	for i := range p.Sites {
		target := defaultTarget(p.Sites[i].Generator)
		if target == nil {
			continue
		}
		dir := sharedTargetOf(target.Dir)
		if err := os.MkdirAll(a.Abs(dir), 0o755); err != nil {
			return errors.Wrap(err, "os.MkdirAll()")
		}
		fmt.Fprintf(&targets, "\t\tgeneration.GenerateTypescript(%q,\n\t\t\tgeneration.GenerateEnums(),\n\t\t),\n", dir)
		sites = append(sites, p.Sites[i].Name)
	}
	emulator := ""
	if len(p.Sites) > 0 && p.Sites[0].Generator.EmulatorVersion() != "" {
		emulator = fmt.Sprintf("\t\tgeneration.WithSpannerEmulatorVersion(%q),\n", p.Sites[0].Generator.EmulatorVersion())
	}
	declaration := fmt.Sprintf(`package main

import (
	"context"

	"github.com/impulseframework/impulse/generation"
	"github.com/go-playground/errors/v5"
)

// newGenerator declares the shared generator: it reads %[1]s and emits its TypeScript
// into every site's web application, so the sites agree on the shared vocabulary. It
// generates no handlers or routes: each site serves its own resources. The generate
// program (main.go) runs it and warnings_test.go runs it in-process, so the two never
// drift.
func newGenerator(ctx context.Context) (generation.Generator, error) {
	generator, err := generation.NewResourceGenerator(
		ctx,
		%[1]q,
		[]string{%[2]q},
%[3]s		// One TypeScript target per site: adding a site means adding its target here, and
		// impulse check fails the build if a site is missed.
%[4]s	)
	if err != nil {
		return nil, errors.Wrap(err, "generation.NewResourceGenerator()")
	}

	return generator, nil
}
`, sharedPackage, migrations, emulator, targets.String())
	dir := path.Join(generateDir, sharedGenName)
	if err := writeNew(a, path.Join(dir, "generator.go"), declaration); err != nil {
		return err
	}
	if err := writeNew(a, path.Join(dir, "main.go"), fmt.Sprintf(runnerProgram, "the shared vocabulary")); err != nil {
		return err
	}
	if err := writeNew(a, path.Join(dir, "warnings_test.go"), warningsTest); err != nil {
		return err
	}
	file := path.Join(dir, "generator.go")
	if err := s.addDirective(a, sharedGenName, ch); err != nil {
		return err
	}
	ch.didf("%s: the shared generator over %s (empty to start), emitting TypeScript into the %s site's browser application", file, sharedPackage, strings.Join(sites, " and "))

	return nil
}

// sharedTargetOf is where the shared generator writes a site's TypeScript: beside the
// site's own generated client, under shared/.
func sharedTargetOf(clientDir string) string {
	return path.Join(clientDir, sharedTSSubdir)
}

// addDirective appends a go:generate directive for a generator directory to the file that
// runs the others.
func (s Site) addDirective(a *app.App, genDir string, ch *Change) error {
	if len(a.GoGenerate) == 0 {
		ch.skipf("no //go:generate directive runs the generators; run ./%s from %s", genDir, generateDir)

		return nil
	}
	rel := a.GoGenerate[0].File
	data, mode, err := readFile(a, rel)
	if err != nil {
		return err
	}
	line := "//go:generate go run ./" + genDir
	directives, err := goGenerateLines(rel, data)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(directives, func(d directiveLine) bool { return d.runs(genDir) }) {
		return nil
	}
	// The shared generator runs last; a site's generator goes before it.
	text := strings.TrimRight(string(data), "\n") + "\n" + line + "\n"
	if i := slices.IndexFunc(directives, func(d directiveLine) bool { return d.runs(sharedGenName) }); genDir != sharedGenName && i >= 0 {
		at := directives[i].start
		text = string(data[:at]) + line + "\n" + string(data[at:])
	}
	if err := os.WriteFile(a.Abs(rel), []byte(text), mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	ch.didf("%s: runs ./%s", rel, genDir)

	return nil
}

// siteAuth is the auth a new site's rendering is made for: the one the first site's default
// outlet declares, else the application's first auth by name, else none.
func siteAuth(a *app.App, first *app.Site) string {
	if first.Default.Auth != nil {
		return authName(a, first.Default.Auth.ImportPath)
	}

	return firstAuthPackage(a)
}

// copySite lays in the new site beside the first, written from the reference rendering's
// first site (ref), whose directories are the first site's: its hand-written Go files with
// the imports renamed, an empty resources package, its browser workspace, its generator and
// directive, and, on the application, its processes and its place in the shared generator
// and the union. Returns the root-relative directory of the site's generate program, and
// that of the site's browser workspace where one was written ("" where none was).
func (s Site) copySite(a *app.App, ref *reference, first *app.Site, ch *Change) (program, webDir string, err error) {
	modulePath := a.GoMod.Module.Mod.Path
	from, to := first.Dir, path.Join(sitesDir, s.Name)
	model := ref.app.Profile().Sites[0]
	g := model.Generator
	rewrites := []rewrite{
		{`"` + modulePath + "/" + from + "/", `"` + modulePath + "/" + to + "/"},
		{"the " + first.Name + " site", "the " + s.Name + " site"},
	}
	// Hand-written Go files of the site's packages, the resources kept back: every
	// resource belongs to the first site until someone moves it. So does the management of
	// the auths' people the first site's program generates (GenerateIdentity): an auth's
	// package builds its identity client from one tree, so one program generates an auth's
	// management, and the site is laid in without what names the tree the rendering's
	// program generates, which its own program does not.
	managed := ""
	if tree := g.IdentityDir(); tree != "" {
		managed = modulePath + "/" + tree
	}
	var dropped, left []string
	for _, dir := range []string{g.HandlersDir(), g.RoutesDir(), g.HandlerTestsDir(), from} {
		if dir == "" {
			continue
		}
		toDir := strings.Replace(dir, from, to, 1)
		without, err := copyGoFiles(ref.app, a, dir, toDir, rewrites, managed)
		if err != nil {
			return "", "", err
		}
		for _, name := range without.Dropped {
			if !slices.Contains(dropped, name) {
				dropped = append(dropped, name)
			}
		}
		for _, line := range without.Left {
			left = append(left, path.Join(toDir, line))
		}
	}
	resourcesDir := strings.Replace(g.ResourcePackageDir, from, to, 1)
	if err := writeNew(a, path.Join(resourcesDir, "resources.go"), fmt.Sprintf(`// Package resources provides the resource types for the %s site. Each struct annotated
// with @resource describes one table of the schema; the generator derives the handlers,
// routes, permission collection, and TypeScript client from them. The site starts with
// none: a resource it serves is declared here (and identically in any other site that
// serves it).
package resources

import "github.com/impulseframework/impulse/resource"

func defaultConfig() resource.Config {
	return resource.Config{
		TrackChanges: false,
	}
}
`, s.Name)); err != nil {
		return "", "", err
	}
	ch.didf("%s: the %s site, its main package, handlers and authorization harness rendered from the skeleton, and an empty resources package (every resource stays the %s site's until it is moved or declared in both)", to, s.Name, first.Name)
	// The rendering names its program's tree wherever the first site's program has one or
	// not; the management is reported where the first site's program generates it.
	if tree := first.Generator.IdentityDir(); tree != "" {
		s.reportManagement(first, tree, to, dropped, left, ch)
	}

	// The browser workspace, where the first site has one.
	firstWeb, project, port := "", "", 0
	if target := defaultTarget(first.Generator); target != nil {
		if w, ok := a.WebAppFor(target.Dir); ok {
			firstWeb = w.Dir
			newWeb := strings.Replace(w.Dir, from, to, 1)
			if project, port = s.copyWorkspace(ref.app, a, w.Dir, newWeb, ref.title, managed != "", ch); project != "" {
				webDir = newWeb
			}
		}
	}
	// The generator.
	program, err = s.copyGenerator(ref.app, a, g, first, from, to, firstWeb, project, ch)
	if err != nil {
		return "", "", err
	}
	// The processes, and the template's word on whose address it exports.
	s.addProcesses(a, first, from, to, firstWeb, project, port, ch)
	s.markFirstSiteAddress(a, first, port, ch)
	// The shared generator's target and the union, when the application had sites already.
	if shared := a.SharedGenerators(); len(shared) > 0 {
		if err := s.addSharedTarget(a, shared[0], s.newClientDir(ref.app, g, from, to, firstWeb, project), ch); err != nil {
			return "", "", err
		}
		if err := s.extendUnion(a, modulePath, ch); err != nil {
			return "", "", err
		}
	}
	// The retirement of a secret version, which reads the packages it names alone.
	if err := s.handSecretHolders(a, resourcesDir, s.Name+"resources", ch); err != nil {
		return "", "", err
	}

	return program, webDir, nil
}

// askForBun runs bun --version in the application's root before anything is written, where
// the command will install the new site's browser packages: the first site's default
// outlet's client lies in a browser workspace, and the application is not built against a
// framework checkout. It refuses the command where bun cannot run, as impulse new does.
func (s Site) askForBun(ctx context.Context, a *app.App, first *app.Site, exec check.Execer) error {
	target := defaultTarget(first.Generator)
	if target == nil || check.FrameworkCheckout(a) != "" {
		return nil
	}
	if _, ok := a.WebAppFor(target.Dir); !ok {
		return nil
	}
	if out, err := exec.Run(ctx, a.Root, nil, "bun", "--version"); err != nil {
		return errors.Newf("bun could not run (bun --version: %s): impulse add site installs the new site's browser packages, so its workspace is committed with the bun.lock the workflows install from; install bun (https://bun.sh) or put it on PATH, and run the command again; nothing was written", strings.TrimSpace(lastLine(out)+" "+errors.Cause(err).Error()))
	}

	return nil
}

// install installs the new site's browser packages in its workspace (webDir, root-relative,
// "" where none was written) with bun install, which writes the bun.lock the workflows
// install from, as impulse new installs a web root's. A failed install stops the command.
// An application built against a framework checkout is not installed: its browser packages
// are the checkout's, which weblib.sh links.
func (s Site) install(ctx context.Context, a *app.App, exec check.Execer, webDir string, ch *Change) error {
	if webDir == "" {
		return nil
	}
	if checkout := check.FrameworkCheckout(a); checkout != "" {
		ch.didf("%s: no browser packages installed and no bun.lock written, since go.mod replaces the framework module with the checkout at %s, whose browser packages a web root links: run ./weblib.sh local there", webDir, checkout)

		return nil
	}
	if out, err := exec.Run(ctx, a.Abs(webDir), nil, "bun", "install"); err != nil {
		return errors.Newf("bun install in %s could not install the %s site's browser packages (%v), and the site is committed with the bun.lock the install writes. Nothing is committed: the tree was clean when the command started, so discard what it wrote, fix the cause and run the command again:\n%s", webDir, s.Name, errors.Cause(err), strings.TrimSpace(string(out)))
	}
	ch.didf("%s: bun install installed the %s site's browser packages and wrote bun.lock", webDir, s.Name)

	return nil
}

// lastLine is the last line of a command's output, with the blanks around it cut.
func lastLine(out []byte) string {
	said := strings.Split(strings.TrimSpace(string(out)), "\n")

	return strings.TrimSpace(said[len(said)-1])
}

// generateSite runs the new site's generate program alone, from the generators'
// directory as its directive runs it, before the module is made whole. The site's router
// is generated code alone (a skeleton's pkg/router holds no hand-written file), so the
// copy laid no router package in, while the site's main package, handlers and
// authorization harness import it, and go mod tidy refuses a module whose packages import
// what does not exist. The program builds without the tidy: it is the first site's
// program with the site's directories, and imports nothing go.mod does not require
// already. The regeneration after the tidy runs it again with every other program, and
// that run records the warnings. A failed run refuses the transition, as a failed tidy
// does: the site is laid in, but its router is not.
func (s Site) generateSite(ctx context.Context, a *app.App, exec check.Execer, program string, ch *Change) error {
	dir, name := path.Dir(program), "./"+path.Base(program)
	out, err := exec.Run(ctx, a.Abs(dir), nil, "go", "run", name)
	if err != nil {
		return errors.Newf("go run %s failed in %s, so the %s site's router package is not generated and go mod tidy cannot resolve the site's imports; fix the cause and run it there, then go mod tidy and go generate ./...:\n%s", name, dir, s.Name, strings.TrimSpace(string(out)))
	}
	ch.didf("%s: ran %s before go mod tidy, so the %s site's router package, generated code alone, exists when tidy reads the site's imports", dir, name, s.Name)

	return nil
}

// newClientDir is where the new site's generator writes its TypeScript client: the client
// directory of the program it is written from (g, read on src) carried over, with the
// browser project renamed.
func (Site) newClientDir(a *app.App, g *app.Generator, from, to, webDir, project string) string {
	t := defaultTarget(g)
	if t == nil {
		return ""
	}
	dir := strings.Replace(t.Dir, from, to, 1)
	if webDir == "" || project == "" {
		return dir
	}
	if olds, err := a.ReadAngular(webDir); err == nil && len(olds) > 0 && olds[0].Root != project {
		newWeb := strings.Replace(webDir, from, to, 1)
		dir = strings.Replace(dir, path.Join(newWeb, olds[0].Root)+"/", path.Join(newWeb, project)+"/", 1)
	}

	return dir
}

// addSharedTarget gives the shared generator a TypeScript target in the new site's
// browser application, and creates the directory the generator opens before it writes.
func (s Site) addSharedTarget(a *app.App, shared *app.Generator, clientDir string, ch *Change) error {
	if clientDir == "" {
		ch.skipf("%s: the %s site has no TypeScript client directory to emit the shared TypeScript into; add its target", shared.File, s.Name)

		return nil
	}
	target := sharedTargetOf(clientDir)
	src, mode, err := readFile(a, shared.File)
	if err != nil {
		return err
	}
	if there, err := app.OptionText(shared.File, src, "GenerateTypescript", target); err != nil || there == "" {
		option := fmt.Sprintf("generation.GenerateTypescript(%q, generation.GenerateEnums())", target)
		edited, err := app.InsertOptions(shared.File, src, "GenerateTypescript", []string{option})
		switch {
		case err != nil:
			ch.skipf("%s: the %s site's TypeScript target was not added (%v); add %s", shared.File, s.Name, err, option)
		default:
			if err := os.WriteFile(a.Abs(shared.File), edited, mode); err != nil {
				return errors.Wrap(err, "os.WriteFile()")
			}
			ch.didf("%s: emits the shared TypeScript into the %s site too (%s)", shared.File, s.Name, target)
		}
	}
	if err := os.MkdirAll(a.Abs(target), 0o755); err != nil {
		return errors.Wrap(err, "os.MkdirAll()")
	}

	return nil
}

// copyGoFiles copies the hand-written, non-test-generated Go files of one directory of src
// to another of dst, rewriting their text, and returns what the copy left out. Where without
// names a module path, the declarations that name a package imported from under it are not
// copied (dropPackages): what the first site's program generates there is not the new
// site's.
func copyGoFiles(src, dst *app.App, from, to string, rewrites []rewrite, without string) (*withoutPackages, error) {
	entries, err := os.ReadDir(src.Abs(from))
	if err != nil {
		return nil, errors.Wrap(err, "os.ReadDir()")
	}
	files := map[string]string{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasPrefix(name, "zz_gen_") {
			continue
		}
		data, err := os.ReadFile(src.Abs(path.Join(from, name)))
		if err != nil {
			return nil, errors.Wrap(err, "os.ReadFile()")
		}
		files[name] = string(data)
	}
	copied := &withoutPackages{Files: files}
	if without != "" {
		if copied, err = dropPackages(files, without); err != nil {
			return nil, errors.Wrapf(err, "%s", from)
		}
	}
	written := make([]string, 0, len(copied.Files))
	for name := range copied.Files {
		written = append(written, name)
	}
	sort.Strings(written)
	for _, name := range written {
		text := copied.Files[name]
		for _, r := range rewrites {
			text = strings.ReplaceAll(text, r.old, r.new)
		}
		formatted, err := formatRewritten(path.Join(to, name), text)
		if err != nil {
			return nil, err
		}
		if err := writeNew(dst, path.Join(to, name), string(formatted)); err != nil {
			return nil, err
		}
	}

	return copied, nil
}

// reportManagement records that the new site was laid in without the management of the
// auths' people, which stays the first site's, and what is left where hand-written code
// that was kept still calls for it.
func (s Site) reportManagement(first *app.Site, tree, to string, dropped, left []string, ch *Change) {
	what := "nothing of it is named in the site's packages"
	if len(dropped) > 0 {
		what = "the site is laid in without what names it (" + strings.Join(dropped, ", ") + ")"
	}
	ch.didf("%s: the %s site serves none of the management of the auths' people: the %s site's program generates it into %s, an auth's package builds its identity client from that one tree, and %s. People are managed on the %s site; a site that signs in an auth of its own generates that auth's management in its own program (impulse add auth)", to, s.Name, first.Name, tree, what, first.Name)
	for _, line := range left {
		ch.skipf("%s: still calls the method, which the %s site's App no longer carries (the management stays the %s site's); decide what the caller does on the %s site", line, s.Name, first.Name, s.Name)
	}
}

// copyWorkspace writes the new site's browser workspace (to, on dst) from the reference
// rendering's (from, on src), renaming its project after the site: the project directory,
// and the project's name where the workspace configuration spells it. The rendering's
// browser application says title. The first site's workspace (first, on dst) is read for
// its project, which a site without one has none of. No lock file is written: the
// rendering has none, and the install the command runs writes the workspace's. Returns the
// project's new name and dev port.
func (s Site) copyWorkspace(src, dst *app.App, first, to, title string, managed bool, ch *Change) (project string, port int) {
	from := first
	if theirs, err := dst.ReadAngular(first); err != nil || len(theirs) == 0 {
		ch.skipf("%s: no Angular project to model the %s site's on (%v); create its browser workspace at %s", first, s.Name, err, to)

		return "", 0
	}
	projects, err := src.ReadAngular(from)
	if err != nil || len(projects) == 0 {
		ch.skipf("%s: no Angular project to model the %s site's on (%v); create its browser workspace at %s", first, s.Name, err, to)

		return "", 0
	}
	old := projects[0]
	port = 0
	for _, w := range dst.WebApps {
		ps, err := dst.ReadAngular(w.Dir)
		if err != nil {
			continue
		}
		for i := range ps {
			port = max(port, ps[i].DevPort)
		}
	}
	if port > 0 {
		port++
	}
	if err := copyProject(src.Abs(from), dst.Abs(to), nil); err != nil {
		ch.skipf("%s: not written (%v); create the %s site's browser workspace", to, err, s.Name)

		return "", 0
	}
	nameBoundary(src, dst, from, to, ch)
	s.nameCopiedWorkspace(src, dst, to, ch)
	// The project takes the site's name: its directory, and its name in the workspace
	// configuration (not in the sources, where the word may mean something else).
	project = old.Name
	if old.Name != s.Name && old.Root != "" && old.Root != "." && s.renameProject(dst, to, &old, port, ch) {
		project = s.Name
	}
	ch.didf("%s: the %s site's browser workspace, rendered from the skeleton under the name %s, with its project named %s on port %d", to, s.Name, title, project, port)
	if managed {
		s.dropIdentityPages(dst, to, ch)
	}

	return project, port
}

// nameCopiedWorkspace names the new site's browser workspace for the site, as the
// sites skeleton spells a site's workspace (<app>-<site>-web), where the rendering's
// is named for the site it was promoted under (<app>-<first>-web). A workspace named
// another way keeps its name.
func (s Site) nameCopiedWorkspace(src, dst *app.App, to string, ch *Change) {
	pkg, _, err := readFile(dst, path.Join(to, "package.json"))
	if err != nil {
		return
	}
	from := workspaceName(pkg)
	stem, ok := strings.CutSuffix(from, "-"+src.Profile().Sites[0].Name+"-web")
	if !ok {
		return
	}
	renameWorkspaceFiles(dst, to, from, stem+"-"+s.Name+"-web", ch)
}

// nameBoundary names the new workspace's module boundary (its go.mod, there only to keep Go
// tooling out of node_modules) for the workspace's own path under the application's module,
// where the rendering named it for the workspace it was rendered at; one named otherwise is
// listed.
func nameBoundary(src, dst *app.App, from, to string, ch *Change) {
	rel := path.Join(to, "go.mod")
	if !exists(dst, rel) {
		return // no boundary module: nothing to name
	}
	data, mode, err := readFile(dst, rel)
	if err != nil {
		ch.skipf("%s: not read (%v); name its module %s", rel, err, dst.GoMod.Module.Mod.Path+"/"+to)

		return
	}
	was, now := src.GoMod.Module.Mod.Path+"/"+from, dst.GoMod.Module.Mod.Path+"/"+to
	f, unread := modfile.Parse(rel, data, nil)
	if unread != nil || f.Module == nil || f.Module.Mod.Path != was {
		ch.skipf("%s: its module line is not %s, so it was left as it is; name the module %s", rel, was, now)

		return
	}
	if err := writeModuleLine(dst, rel, f, now, mode); err != nil {
		ch.skipf("%s: its module line was not written (%v); name the module %s", rel, err, now)
	}
}

// dropIdentityPages takes the pages of the auths' generated management out of the new site's
// workspace's routes and menu file: the new site's program generates none, so its API
// description names no such page. A project they were taken out of loses the test of its
// menu file that expected them. The projects are read again, since the rename moved one.
func (s Site) dropIdentityPages(a *app.App, webDir string, ch *Change) {
	projects, err := a.ReadAngular(webDir)
	if err != nil {
		ch.skipf("%s: its projects could not be read (%v); take the pages of the auths' generated management out of the %s site's routes (the identityRoutes spreads, tenantsRoute, tenantSignInRoute) and out of its menu file (the identityMenuPages spreads, tenantsPage, inviteTenantAction, tenantSignInPage), since its program generates no management", webDir, err, s.Name)

		return
	}
	for i := range projects {
		source := projects[i].SourceRoot
		if source == "" {
			source = path.Join(projects[i].Root, "src")
		}
		dropped := false
		for _, bound := range pagesFiles {
			if s.dropFrom(a, path.Join(webDir, source, bound.file), ch) {
				dropped = true
			}
		}
		if dropped {
			s.dropUnplacedTest(a, path.Join(webDir, source, appMenusSpecFile), ch)
		}
		s.dropInviteTest(a, path.Join(webDir, source, appDialogsSpecFile), ch)
	}
}

// dropInviteTest takes out of the new site's test of the dialogs its test of the dialog that
// invites a person, which asks the library for the pages of an auth's management and names
// a method of it: the new site's program generates no management. Where nobody edited the
// file since the skeleton rendered it for the auth it names, it is written as the outlets
// reference's for that auth, as impulse add auth writes it for a program that generates no
// management; one edited since is left, and a skipped line says what to take out. A project
// with no such file, or one that asks for no such page, is left without a word.
func (s Site) dropInviteTest(a *app.App, rel string, ch *Change) {
	data, mode, err := readFile(a, rel)
	if err != nil {
		return // a project with no test of its dialogs asks for no page
	}
	text := string(data)
	if !strings.Contains(text, "identityPages(") {
		return
	}
	written, edited, err := withoutInviteTest(text)
	if err == nil && edited {
		ch.skipf("%s was edited since the skeleton rendered it, so it was left as it is: it asks the library for the pages of an auth's management (identityPages), which the %s site's API description does not carry, since the site's program generates no management; take the test of those pages out: the web-wired check refuses the application until then", rel, s.Name)

		return
	}
	if err == nil {
		err = os.WriteFile(a.Abs(rel), []byte(written), mode)
	}
	if err != nil {
		ch.skipf("%s: not rewritten (%v); take its test of the dialog that invites a person out, since the %s site's program generates no management", rel, err, s.Name)

		return
	}
	ch.didf("%s: written again without its test of the dialog that invites a person: the %s site's program generates no management, so its API description names no such page, and the library refuses a request for one", rel, s.Name)
}

// withoutInviteTest returns the outlets reference's test of the dialogs, for the auth a
// test of the dialogs asks the pages of, where that test is the base skeleton's as rendered
// for the auth. Edited where it is not, or names no auth in its request for the pages.
func withoutInviteTest(text string) (written string, edited bool, err error) {
	m := identityAuthRE.FindStringSubmatch(text)
	if m == nil {
		return "", true, nil
	}
	auth := lowerFirst(m[1])
	base, err := referenceText(skeleton.Base, appDialogsSpecFile)
	if err != nil {
		return "", false, err
	}
	if text != forAuth(base, auth) {
		return "", true, nil
	}
	reference, err := referenceText(ReferenceCandidate, appDialogsSpecFile)
	if err != nil {
		return "", false, err
	}

	return forAuth(reference, auth), false, nil
}

// dropFrom takes the pages of the auths' generated management out of one file of the
// copy, and reports whether it took any out.
func (s Site) dropFrom(a *app.App, rel string, ch *Change) bool {
	data, mode, err := readFile(a, rel)
	if err != nil {
		return false // a project with no such file names no page
	}
	edited, drop := dropIdentityRoutes(string(data))
	if len(drop.left) > 0 {
		ch.handf(rel, "", "still calls %s where the tool does not rewrite it (a call that shares its line with other code); take it out, since the %s site's program generates no management and its API description names no such page", strings.Join(drop.left, ", "), s.Name)
	}
	if len(drop.taken) == 0 {
		return false
	}
	if err := os.WriteFile(a.Abs(rel), []byte(edited), mode); err != nil {
		ch.skipf("%s: not rewritten (%v); take %s out of it, since the %s site's program generates no management", rel, err, callsNamed(drop.taken), s.Name)

		return false
	}
	ch.didf("%s: without the pages of the auths' generated management (%s and what they alone used%s), which the %s site does not serve", rel, callsNamed(drop.taken), drop.emptiedClause(), s.Name)

	return true
}

// dropUnplacedTest takes out of a project's test of its menu file the test of a page the
// routes carry and no menu places, which expected the pages taken out of the routes and the
// menu file. A project with no such spec or no such test in it is left without a word.
func (s Site) dropUnplacedTest(a *app.App, rel string, ch *Change) {
	data, mode, err := readFile(a, rel)
	if err != nil {
		return // a project with no spec of its menu file expects no page
	}
	edited, held := withoutUnplacedTest(string(data))
	if !held {
		handUnplacedTest(rel, string(data), ch)

		return
	}
	if err := os.WriteFile(a.Abs(rel), []byte(edited), mode); err != nil {
		ch.skipf("%s: not rewritten (%v); take its test of a page the routes carry and no menu places out, since it expects pages the %s site does not serve", rel, err, s.Name)

		return
	}
	ch.didf("%s: without its test of a page the routes carry and no menu places: it expected pages of the auths' generated management, which the %s site does not serve; its test that every page the routes carry is placed stays", rel, s.Name)
}

// writeCI rewrites the owned workflows from the code once the browser workspaces changed:
// the files are impulse's, the pull request workflow rendered with one job per workspace
// (angular-<site> for a site's workspace at apps/<site>/web), so no job is edited into
// it. The application is read again first, since the workspaces moved or appeared on disk
// after it was read. A tree the workflows cannot be written in is the agent's, and the
// ci-workflow check names it. The other transitions (add outlet, remove outlet, add auth,
// add method, add tenancy) change no workspace, so they do not call it; the command flow
// writes the owned files once more before the check either way.
func writeCI(a *app.App, ch *Change, note string) {
	fresh, err := rediscover(a)
	if err != nil {
		ch.skipf("%s: not rewritten (%v); run impulse render", ci.File, err)

		return
	}
	outcome, err := ci.Write(fresh)
	if err != nil {
		ch.skipf("%s: not rewritten (%v); run impulse render", ci.File, err)

		return
	}
	for _, file := range outcome.WrittenFiles() {
		ch.didf("%s: rewritten from the code (%s)", file, note)
	}
}

// nameWorkspace gives the promoted site's browser workspace the site's name the way the
// sites skeleton spells it: <app>-web becomes <app>-<site>-web in package.json and bun.lock,
// so the second site's copy takes its own name from it. A workspace named some other way,
// or already for the site, keeps its name.
func (s Site) nameWorkspace(a *app.App, webDir string, ch *Change) {
	pkg, _, err := readFile(a, path.Join(webDir, "package.json"))
	if err != nil {
		return
	}
	from := workspaceName(pkg)
	stem, ok := strings.CutSuffix(from, "-web")
	if !ok || strings.HasSuffix(stem, "-"+s.Existing) {
		return
	}
	to := stem + "-" + s.Existing + "-web"
	renamed := renameWorkspaceFiles(a, webDir, from, to, ch)
	if len(renamed) > 0 {
		ch.didf("%s: the workspace is named %s (was %s)", strings.Join(renamed, ", "), to, from)
	}
}

// renameWorkspaceFiles renames the workspace in package.json, where its top object's name
// is the workspace's, and in bun.lock, returning the files it changed.
func renameWorkspaceFiles(a *app.App, webDir, from, to string, ch *Change) []string {
	var renamed []string
	for _, name := range []string{"package.json", "bun.lock"} {
		rel := path.Join(webDir, name)
		data, mode, err := readFile(a, rel)
		if err != nil {
			continue
		}
		edited := []byte(names.RenameWorkspace(string(data), from, to))
		if name == "package.json" {
			if edited, err = withWorkspaceName(data, from, to); err != nil {
				ch.skipf("%s: not written (%v); name the workspace %s", rel, err, to)

				continue
			}
		}
		if bytes.Equal(edited, data) {
			continue
		}
		if err := os.WriteFile(a.Abs(rel), edited, mode); err != nil {
			ch.skipf("%s: not written (%v); name the workspace %s", rel, err, to)

			continue
		}
		renamed = append(renamed, rel)
	}

	return renamed
}

// withWorkspaceName answers package.json with its top object's name set to the new one,
// where it is the old.
func withWorkspaceName(data []byte, from, to string) ([]byte, error) {
	doc, err := jsonedit.Parse(data)
	if err != nil {
		return nil, err
	}
	if name := doc.At("name"); name != nil && name.Kind == jsonedit.String && name.Str == from {
		return doc.Apply(jsonedit.SetString(name, to))
	}

	return data, nil
}

// renamedPackage answers a new site's workspace's package.json with the project renamed where
// it names it: each part of its name between hyphens that is the old project's name, the
// key of each script that ends :<old>, and in each script's value each word, between
// blanks, that is the old name or ends :<old>. Nothing else in the file is read.
func renamedPackage(data []byte, from, to string) ([]byte, error) {
	doc, err := jsonedit.Parse(data)
	if err != nil {
		return nil, err
	}
	var edits []jsonedit.Edit
	if name := doc.At("name"); name != nil && name.Kind == jsonedit.String {
		parts := strings.Split(name.Str, "-")
		for i, part := range parts {
			if part == from {
				parts[i] = to
			}
		}
		if renamed := strings.Join(parts, "-"); renamed != name.Str {
			edits = append(edits, jsonedit.SetString(name, renamed))
		}
	}
	if scripts := doc.At("scripts"); scripts != nil && scripts.Kind == jsonedit.Object {
		for i := range scripts.Members {
			m := &scripts.Members[i]
			if word, ok := strings.CutSuffix(m.Key, ":"+from); ok {
				edits = append(edits, jsonedit.RenameKey(m, word+":"+to))
			}
			if m.Value.Kind != jsonedit.String {
				continue
			}
			if renamed := renameScriptWords(m.Value.Str, from, to); renamed != m.Value.Str {
				edits = append(edits, jsonedit.SetString(m.Value, renamed))
			}
		}
	}

	return doc.Apply(edits...)
}

// renameScriptWords writes each word of a script, between blanks, that is from or ends
// :<from> with to in from's place, every other byte kept.
func renameScriptWords(script, from, to string) string {
	var b strings.Builder
	for i := 0; i < len(script); {
		if script[i] == ' ' || script[i] == '\t' {
			b.WriteByte(script[i])
			i++

			continue
		}
		end := i
		for end < len(script) && script[end] != ' ' && script[end] != '\t' {
			end++
		}
		word := script[i:end]
		if stem, ok := strings.CutSuffix(word, ":"+from); ok {
			word = stem + ":" + to
		} else if word == from {
			word = to
		}
		b.WriteString(word)
		i = end
	}

	return b.String()
}

// renamedIgnore answers a new site's workspace's .prettierignore with each line whose first
// path segment is the old project's name led by the new one.
func renamedIgnore(data []byte, from, to string) []byte {
	ignore := lines.ReadIgnore(string(data))
	for i, line := range ignore.Lines() {
		first, rest, under := strings.Cut(line, "/")
		switch {
		case first != from:
		case under:
			ignore.Replace(i, to+"/"+rest)
		default:
			ignore.Replace(i, to)
		}
	}

	return []byte(ignore.String())
}

// workspaceName reads the name field of a package.json, or "" when it has none.
func workspaceName(pkg []byte) string {
	var manifest struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(pkg, &manifest); err != nil {
		return ""
	}

	return manifest.Name
}

// renameProject moves the new site's project's directory to the site's name and renames the
// project where the workspace configuration spells it, with the next dev port in
// angular.json, and reports whether the move succeeded; an angular.json it could not edit
// is listed. The workspace holds no lockfile: the install the command runs writes one under
// the name package.json then carries.
func (s Site) renameProject(a *app.App, to string, old *app.AngularProject, port int, ch *Change) bool {
	if err := moveTree(a, path.Join(to, old.Root), path.Join(to, s.Name)); err != nil {
		return false
	}
	if rel := path.Join(to, "angular.json"); exists(a, rel) {
		if err := s.renameInAngular(a, rel, old, port); err != nil {
			ch.skipf("%s: the %s project was not renamed %s there (%v); rename it by hand", rel, old.Name, s.Name, errors.Cause(err))
		}
	}
	if rel := path.Join(to, "package.json"); exists(a, rel) {
		if data, mode, err := readFile(a, rel); err == nil {
			edited, err := renamedPackage(data, old.Name, s.Name)
			if err == nil && !bytes.Equal(edited, data) {
				err = os.WriteFile(a.Abs(rel), edited, mode)
			}
			if err != nil {
				ch.skipf("%s: the %s project was not renamed %s there (%v); rename it by hand", rel, old.Name, s.Name, errors.Cause(err))
			}
		}
	}
	if rel := path.Join(to, ".prettierignore"); exists(a, rel) {
		if data, mode, err := readFile(a, rel); err == nil {
			if edited := renamedIgnore(data, old.Name, s.Name); !bytes.Equal(edited, data) {
				if err := os.WriteFile(a.Abs(rel), edited, mode); err != nil {
					ch.skipf("%s: the %s project was not renamed %s there (%v); rename it by hand", rel, old.Name, s.Name, errors.Cause(err))
				}
			}
		}
	}
	word := regexp.MustCompile(`\b` + regexp.QuoteMeta(old.Name) + `\b`)
	for _, name := range []string{"tsconfig.json", "eslint.config.js"} {
		rel := path.Join(to, name)
		data, _, err := readFile(a, rel)
		if err != nil || !word.Match(data) {
			continue
		}
		if name == "tsconfig.json" {
			ch.skipf("%s: it names the %s project, and the command does not edit a file of this kind; rename it to %s where it means the project", rel, old.Name, s.Name)

			continue
		}
		ch.skipf("%s: it names the %s project, and the command does not edit a file of this kind; rename it to %s where it means the project, yourself: the handoff's verification refuses an agent's change of a lint configuration", rel, old.Name, s.Name)
	}

	return true
}

// renameInAngular renames the project in the new site's workspace's angular.json, with its
// development server on the next port.
func (s Site) renameInAngular(a *app.App, rel string, old *app.AngularProject, port int) error {
	data, mode, err := readFile(a, rel)
	if err != nil {
		return err
	}
	edited, err := renameAngularProject(data, old.Name, s.Name, old.DevPort, port)
	if err != nil {
		return err
	}
	if err := os.WriteFile(a.Abs(rel), edited, mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}

	return nil
}

// copyGenerator writes the new site's generator program from the program the reference
// rendering's first site has (g, read on src) with the site's directories, into dst, and
// runs it from the directive. Of the first site's program (first's, on dst) it takes the
// schema, the emulator and the default outlet's auth (fitProgram), and nothing else.
// Returns the program's root-relative directory.
func (s Site) copyGenerator(src, dst *app.App, g *app.Generator, first *app.Site, from, to, webDir, project string, ch *Change) (string, error) {
	modulePath := dst.GoMod.Module.Mod.Path
	var oldRoot, newWeb string
	if webDir != "" && project != "" {
		oldProjects, err := src.ReadAngular(webDir)
		if err == nil && len(oldProjects) > 0 && oldProjects[0].Root != "" && oldProjects[0].Root != project {
			oldRoot = oldProjects[0].Root
			newWeb = strings.Replace(webDir, from, to, 1)
		}
	}
	rewrite := func(text string) string {
		text = strings.ReplaceAll(text, `"`+from+"/", `"`+to+"/")
		text = strings.ReplaceAll(text, `"`+from+`"`, `"`+to+`"`)
		text = strings.ReplaceAll(text, `"`+modulePath+"/"+from+"/", `"`+modulePath+"/"+to+"/")
		if oldRoot != "" {
			text = strings.ReplaceAll(text, `"`+path.Join(newWeb, oldRoot)+"/", `"`+path.Join(newWeb, project)+"/")
		}

		return strings.ReplaceAll(text, "the "+path.Base(from)+" site", "the "+s.Name+" site")
	}

	// The program is its directory: the declaration, the runner beside it, and the
	// warnings test, every one written with the same rewrite.
	srcDir := path.Dir(g.File)
	entries, err := os.ReadDir(src.Abs(srcDir))
	if err != nil {
		return "", errors.Wrap(err, "os.ReadDir()")
	}
	genDir := s.Name + "generator"
	dstDir := path.Join(path.Dir(srcDir), genDir)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		data, _, err := readFile(src, path.Join(srcDir, entry.Name()))
		if err != nil {
			return "", err
		}
		// The management of the auths' people stays the first site's: the tree is one
		// program's, and an auth's package builds its client from it.
		if tree := g.IdentityDir(); tree != "" && entry.Name() == path.Base(g.File) {
			if data, _, err = app.RemoveOptions(g.File, data, optGenerateIdentity, tree); err != nil {
				return "", err
			}
		}
		if err := writeNew(dst, path.Join(dstDir, entry.Name()), rewrite(string(data))); err != nil {
			return "", err
		}
	}
	file := path.Join(dstDir, path.Base(g.File))
	if err := fitProgram(dst, file, first); err != nil {
		return "", err
	}
	if err := s.addDirective(dst, genDir, ch); err != nil {
		return "", err
	}
	ch.didf("%s: the %s site's generator, rendered from the skeleton, reading and writing under %s, with the schema, the emulator and the %s auth's sign-in methods as %s declares them", file, s.Name, to, siteAuth(dst, first), first.Generator.File)

	return dstDir, nil
}

// fitProgram gives a new site's program (file, on a) what it takes from the first site's,
// each on the program's syntax tree: the migration sources NewResourceGenerator reads, as
// the first program writes them; WithSpannerEmulatorVersion's version, where the first
// program has the option; and the default outlet's Auth, written from the first site's
// declaration, so the new site signs in the same people by the same methods.
func fitProgram(a *app.App, file string, first *app.Site) error {
	src, mode, err := readFile(a, file)
	if err != nil {
		return err
	}
	firstSrc, _, err := readFile(a, first.Generator.File)
	if err != nil {
		return err
	}
	theirs := generatorParts(first.Generator.File, firstSrc)
	ours := generatorParts(file, src)
	if theirs == nil || ours == nil {
		return errors.Newf("%s or %s makes no NewResourceGenerator call the tool reads", file, first.Generator.File)
	}
	// The two ranges are replaced from the last, so the first's offsets hold.
	out := slices.Clone(src)
	if theirs.emulator != "" && ours.emulator != "" {
		out = slices.Concat(out[:ours.emulatorAt[0]], []byte(theirs.emulator), out[ours.emulatorAt[1]:])
	}
	if theirs.migrations != "" && ours.migrations != "" {
		out = slices.Concat(out[:ours.migrationsAt[0]], []byte(theirs.migrations), out[ours.migrationsAt[1]:])
	}
	if out, err = format.Source(out); err != nil {
		return errors.Wrapf(err, "format.Source(): %s after the first site's schema and emulator", file)
	}
	if first.Default.Auth != nil {
		if out, _, err = app.BindOutletAuth(file, out, app.DefaultOutletName, authDeclaration(first.Default.Auth)); err != nil {
			return err
		}
	}
	if err := os.WriteFile(a.Abs(file), out, mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}

	return nil
}

// generatorCall is what fitProgram reads of a program's NewResourceGenerator call: the
// text of its migration sources (its positional argument after the resource package's
// directory, app.Generator.MigrationSources) and of WithSpannerEmulatorVersion's
// argument, with their byte ranges, empty where the call has none.
type generatorCall struct {
	migrations, emulator     string
	migrationsAt, emulatorAt [2]int
}

// generatorParts reads a program's NewResourceGenerator call, nil where the file does not
// parse or makes no such call.
func generatorParts(rel string, src []byte) *generatorCall {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, rel, src, parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	var call *ast.CallExpr
	ast.Inspect(file, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok && call == nil && calledName(c.Fun) == "NewResourceGenerator" {
			call = c
		}

		return call == nil
	})
	if call == nil {
		return nil
	}
	span := func(e ast.Expr) (string, [2]int) {
		at := [2]int{fset.Position(e.Pos()).Offset, fset.Position(e.End()).Offset}

		return string(src[at[0]:at[1]]), at
	}
	// The arguments are ctx, the resource package's directory and the migration sources,
	// then the options.
	parts := &generatorCall{}
	if len(call.Args) > 2 {
		parts.migrations, parts.migrationsAt = span(call.Args[2])
	}
	for _, arg := range call.Args {
		if option, ok := arg.(*ast.CallExpr); ok && calledName(option.Fun) == "WithSpannerEmulatorVersion" && len(option.Args) == 1 {
			parts.emulator, parts.emulatorAt = span(option.Args[0])
		}
	}

	return parts
}

// addProcesses adds the new site's serve process and browser process to the Procfile,
// copied from the first site's with the site's port and directories, and the serve
// process with the site's own address: it waits for the first site (so the bootstrap is
// done) instead of running the bootstrap itself.
func (s Site) addProcesses(a *app.App, first *app.Site, from, to, webDir, project string, webPort int, ch *Change) {
	data, mode, err := readFile(a, "Procfile")
	if err != nil {
		ch.skipf("Procfile: not read (%v); add a process running go run ./%s with its own PORT, APP_DIST, APP_SERVICE_NAME, and APP_PUBLIC_URL (the address the links it mails open)", err, to)

		return
	}
	processes, err := processLinesOf(string(data))
	if err != nil {
		ch.skipf("Procfile: %v", err)

		return
	}
	serve, web, firstPort, port := firstSiteProcesses(processes, from, webDir)
	newWebDir := strings.Replace(webDir, from, to, 1)
	dist := path.Join(to, strings.TrimPrefix(webDir, from+"/"), "dist", project)
	wanted := siteProcesses{site: s.Name, first: first.Name, from: from, to: to, webDir: newWebDir, project: project, dist: dist, port: port, webPort: webPort, namesScript: web == "" || startScriptRE.MatchString(web)}
	if serve == "" {
		ch.handf("Procfile", "", "%s", wanted.sentence(webDir != ""))

		return
	}
	newServe := strings.Replace(serve, "./"+from, "./"+to, 1)
	newServe = strings.Replace(newServe, "APP_SERVICE_NAME="+first.Name, "APP_SERVICE_NAME="+s.Name, 1)
	newServe = portOnLineRE.ReplaceAllString(newServe, fmt.Sprintf("PORT=%d", port))
	newServe = distAssignRE.ReplaceAllString(newServe, "APP_DIST="+dist)
	newServe = withPublicURL(newServe, webPort)
	newServe = strings.Replace(newServe, "go run ./cmd/bootstrap && ", "", 1)
	newServe = strings.Replace(newServe, "${SPANNER_EMULATOR_PORT}", strconv.Itoa(firstPort), 1)
	name, _, _ := strings.Cut(newServe, ":")
	newServe = s.Name + strings.TrimPrefix(newServe, strings.TrimSpace(name))
	if firstPort <= 0 || !wanted.serveRight(newServe) {
		ch.handf("Procfile", "", "%s", wanted.sentence(webDir != ""))

		return
	}
	added := []string{newServe}
	webAdded := false
	if web != "" {
		if newWeb := s.webProcess(web, webDir, from, to, project, firstPort, port); wanted.webRight(newWeb) {
			added = append(added, newWeb)
			webAdded = true
		}
	}
	text := strings.TrimRight(string(data), "\n") + "\n" + strings.Join(added, "\n") + "\n"
	if err := os.WriteFile(a.Abs("Procfile"), []byte(text), mode); err != nil {
		ch.skipf("Procfile: not written (%v)", err)

		return
	}
	did := fmt.Sprintf("Procfile: the %s process serves ./%s on PORT=%d after the %s site is up", s.Name, to, port, first.Name)
	if webPort > 0 {
		did += fmt.Sprintf(", with APP_PUBLIC_URL=http://127.0.0.1:%d, the address the links it mails open", webPort)
	}
	if webAdded {
		did += fmt.Sprintf(", and %s-web serves its browser application on %d", s.Name, webPort)
	}
	ch.didf("%s", did)
	if webDir != "" && !webAdded {
		ch.handf("Procfile", "", "%s", wanted.webSentence())
	}
}

// siteProcesses is what a new site's two processes are to be, as addProcesses copies them
// from the first site's: the site, the first site, their directories, the new site's
// browser workspace, project and bundle, its port and its browser application's.
type siteProcesses struct {
	site, first, from, to, webDir, project, dist string
	port, webPort                                int
	// namesScript says the first site's browser process starts a script named for its
	// project (start:<project>), as a flat application's promoted process does, where one
	// that runs the workspace's own start script names none.
	namesScript bool
}

// serveRight reports whether the new serve process line is the new site's: named for it,
// its last go run running ./<to>, no word naming the first site's directory, and its PORT
// and APP_SERVICE_NAME the new site's.
func (p *siteProcesses) serveRight(line string) bool {
	entries := lines.ReadProcfile(line).Entries()
	if len(entries) != 1 || entries[0].Name != p.site {
		return false
	}
	words := lines.CommandWords(entries[0].Command)
	target := ""
	for i := range words {
		if !goRunAt(words, i) {
			continue
		}
		j := i + 2
		for j < len(words) && strings.HasPrefix(words[j], "-") {
			j++
		}
		if j < len(words) {
			target = words[j]
		}
	}
	if target != "./"+p.to {
		return false
	}
	for _, word := range words {
		if word == "./"+p.from || strings.HasPrefix(word, "./"+p.from+"/") {
			return false
		}
		if _, value, ok := strings.Cut(word, "="); ok && strings.Contains(value, p.from+"/") {
			return false
		}
	}

	return slices.Contains(words, fmt.Sprintf("PORT=%d", p.port)) && slices.Contains(words, "APP_SERVICE_NAME="+p.site)
}

// webRight reports whether the new browser process line is the new site's: named
// <site>-web, changing into the new site's workspace, and starting its project where the
// project is known and the first site's process names its own.
func (p *siteProcesses) webRight(line string) bool {
	entries := lines.ReadProcfile(line).Entries()
	if len(entries) != 1 || entries[0].Name != p.site+"-web" {
		return false
	}
	words := lines.CommandWords(entries[0].Command)

	return followedBy(words, "cd", p.webDir) && (p.startScript() == "" || slices.Contains(words, "start:"+p.project))
}

// sentence is the edit of the new site's processes handed whole: the serve process, and
// the browser process where the site has a browser workspace.
func (p *siteProcesses) sentence(web bool) string {
	address := ""
	if p.webPort > 0 {
		address = fmt.Sprintf(", `APP_PUBLIC_URL=http://127.0.0.1:%d` (the address the links it mails open), set or added after `PORT`", p.webPort)
	}
	serve := fmt.Sprintf("`%[1]s` is the `%[2]s` site's serve process with `./%[3]s` written `./%[4]s`, `APP_SERVICE_NAME=%[1]s`, a `PORT` no other process uses (the first above the %[2]s site's), `APP_DIST=%[5]s`%[6]s, without `go run ./cmd/bootstrap &&`, and waiting on the %[2]s site's port where the copy waits on `${SPANNER_EMULATOR_PORT}`.", p.site, p.first, p.from, p.to, p.dist, address)
	if !web {
		return fmt.Sprintf("add the %s site's process after the others. %s", p.site, serve)
	}

	return fmt.Sprintf("add the %s site's two processes after the others. %s `%s-web` is the `%s-web` process with `cd %s`, the same port as its `PORT`, its `API_PORT` and the port it waits on%s.", p.site, serve, p.site, p.first, p.webDir, p.startScript())
}

// webSentence is the edit of the new site's browser process handed alone, once its serve
// process is written.
func (p *siteProcesses) webSentence() string {
	return fmt.Sprintf("add the %[1]s site's browser process after the others. `%[1]s-web` is the `%[2]s-web` process with `cd %[3]s`, the %[1]s process's port, %[4]d, as its `PORT`, its `API_PORT` and the port it waits on%[5]s.", p.site, p.first, p.webDir, p.port, p.startScript())
}

// startScript is the clause naming the script the browser process starts, where the
// project is known and the first site's process names its own.
func (p *siteProcesses) startScript() string {
	if p.project == "" || !p.namesScript {
		return ""
	}

	return fmt.Sprintf(", and `start:%s`", p.project)
}

// markFirstSiteAddress says in the environment template whose address its APP_PUBLIC_URL
// is once a later site's process sets its own: the first site's development server. A
// template with no export of the address, or one that says so already, is left as it is.
func (Site) markFirstSiteAddress(a *app.App, first *app.Site, webPort int, ch *Change) {
	if webPort <= 0 || a.EnvTemplate == "" {
		return
	}
	data, mode, err := readFile(a, a.EnvTemplate)
	if err != nil {
		ch.skipf("%s: not read (%v)", a.EnvTemplate, err)

		return
	}
	env := lines.ReadEnv(string(data))
	at, marked := -1, false
	for _, l := range env.Lines() {
		switch {
		case l.Kind == lines.Assigned && l.Exported && l.Name == publicURLVariable && at < 0:
			at = l.Index
		case l.Kind == lines.Comment && strings.HasPrefix(strings.TrimLeft(l.Text, " \t"), "# The "+first.Name+" site's dev server;"):
			marked = true
		}
	}
	if at < 0 || marked {
		return
	}
	env.InsertBefore(at, fmt.Sprintf("# The %s site's dev server; the Procfile hands each other site its own.\n", first.Name))
	if err := os.WriteFile(a.Abs(a.EnvTemplate), []byte(env.String()), mode); err != nil {
		ch.skipf("%s: not written (%v)", a.EnvTemplate, err)

		return
	}
	ch.didf("%s: APP_PUBLIC_URL is marked as the %s site's dev server, since the Procfile hands each other site its own", a.EnvTemplate, first.Name)
}

// firstSiteProcesses finds the first site's serve and browser process lines, its port,
// and the next port no process uses.
func firstSiteProcesses(processLines []string, from, webDir string) (serve, web string, firstPort, next int) {
	used := map[int]bool{}
	for _, l := range processLines {
		if m := portOnLineRE.FindStringSubmatch(l); m != nil {
			p, _ := strconv.Atoi(m[1])
			used[p] = true
		}
	}
	for _, l := range processLines {
		if strings.HasPrefix(strings.TrimSpace(l), "#") {
			continue
		}
		if strings.Contains(l, "go run ./"+from+"'") || strings.Contains(l, "go run ./"+from+" ") || strings.HasSuffix(strings.TrimSpace(l), "go run ./"+from) {
			serve = l
			if m := portOnLineRE.FindStringSubmatch(l); m != nil {
				firstPort, _ = strconv.Atoi(m[1])
			}
		}
		if webDir != "" && strings.Contains(l, "cd "+webDir+" ") {
			web = l
		}
	}
	next = firstPort + 1
	for used[next] {
		next++
	}

	return serve, web, firstPort, next
}

// webProcess is the new site's browser process line, copied from the first site's.
func (s Site) webProcess(web, webDir, from, to, project string, firstPort, port int) string {
	newWeb := strings.Replace(web, "cd "+webDir+" ", "cd "+strings.Replace(webDir, from, to, 1)+" ", 1)
	newWeb = portOnLineRE.ReplaceAllString(newWeb, fmt.Sprintf("PORT=%d", port))
	newWeb = apiPortOnLineRE.ReplaceAllString(newWeb, fmt.Sprintf("API_PORT=%d", port))
	newWeb = strings.Replace(newWeb, "/"+strconv.Itoa(firstPort)+")", "/"+strconv.Itoa(port)+")", 1)
	if project != "" {
		newWeb = startScriptRE.ReplaceAllString(newWeb, "start:"+project)
	}
	name, _, _ := strings.Cut(newWeb, ":")

	return s.Name + "-web" + strings.TrimPrefix(newWeb, strings.TrimSpace(name))
}

// withPublicURL gives a new site's serve process line the address the links it mails
// open, its browser application's development server on webPort: in place of the address
// the copied line carries, or directly after its PORT. With no browser workspace (webPort
// 0) the line is as it was copied.
func withPublicURL(serve string, webPort int) string {
	if webPort <= 0 {
		return serve
	}
	assign := fmt.Sprintf("APP_PUBLIC_URL=http://127.0.0.1:%d", webPort)
	if publicURLAssignRE.MatchString(serve) {
		return publicURLAssignRE.ReplaceAllLiteralString(serve, assign)
	}
	loc := portOnLineRE.FindStringIndex(serve)
	if loc == nil {
		return serve
	}

	return serve[:loc[1]] + " " + assign + serve[loc[1]:]
}

// processLinesOf splits a process file into lines, refusing binary content.
func processLinesOf(text string) ([]string, error) {
	if !utf8.ValidString(text) {
		return nil, errors.New("not a text file")
	}

	return strings.Split(text, "\n"), nil
}

// Meaning explains a site in this framework and names the wiring left to do.
func (s Site) Meaning() string {
	var b strings.Builder
	b.WriteString("A site is a stand-alone application on a host of its own: its own main package, handlers, router, resources, authorization suite, and browser workspace under `apps/<site>/`, served by a process of its own (its own `PORT`, `APP_DIST`, `APP_SERVICE_NAME`, and `APP_PUBLIC_URL`, the address the links it mails open, over the shared data level) and known to the permission engine through the union of every site's permission collection. The sites layout is several hosts from one repository: the sites share the schema, the configuration levels, the auths, and `pkg/sharedresources`, whose TypeScript the shared generator emits into every site's browser application so they agree on the shared vocabulary. They share the live service too: the data level opens it once over the one Firestore database, and every site's App serves the live routes on its session outlet through the same `LiveService`, so a new site needs no live wiring of its own.\n\n")
	if s.Existing != "" {
		fmt.Fprintf(&b, "The application was flat, so adding the %s site promoted the layout: the existing site moved under `apps/%s/` (every import of its packages changed), its generator became `cmd/generate/%sgenerator`, the site level's bundle variable became `APP_DIST` (set per site process, as `PORT` is), the deployment's collection became the union, and the shared generator was laid in over an empty `pkg/sharedresources`. Everything existing belongs to the %s site.\n\n", s.Name, s.Existing, s.Existing, s.Existing)
	}
	b.WriteString("Left to wire:\n\n")
	items := []string{
		fmt.Sprintf("Give the %s site its resources. Declare what it serves in `apps/%s/pkg/resources` (a resource another site serves too is declared identically in both; a type every site's pages spell the same way moves to `pkg/sharedresources`), and regenerate.", s.Name, s.Name),
		fmt.Sprintf("Serve it in the integration suite: serve the %s site in `test/integration`, over the same database as the sites it serves, as the reference's harness serves both of its sites, and prove that a session started on one site is accepted on the other only where both sites' outlets name the same auth.", s.Name),
		fmt.Sprintf("Make the %s site's browser application its own: it is the skeleton's, named for the application and the site (the application's name, then %s), in its titles and in the brand declaration it carries (`brand.json`). The command writes that brand into `pkg/brand` and hands it to the maintenance page in the site's main (`maintenance.Brands`); the lines above say what it wrote and handed. Give it the site's own logo and colors, and another name where it should have one, and run `impulse brand`, which writes them into the browser application and `pkg/brand` again.", s.Name, titleWords(s.Name)),
		fmt.Sprintf("Register it outside the repository: the deployment's build (Cloud Build path filters, Cloud Run source directories) has `apps/%s` to build and a host for the %s site to serve%s. The CI workflow needs nothing: it is rendered from the code, and its `angular-%s` job builds, lints and tests the site's browser workspace.", s.Name, s.Name, s.deployNote(), s.Name),
	}
	for i, item := range items {
		fmt.Fprintf(&b, "%d. %s\n", i+1, item)
	}
	b.WriteString("\nData consequence: none in the database. The sites share one schema, one policy store per auth, and one role configuration; a login is one identity across the sites an auth serves.\n")

	return b.String()
}

func (s Site) deployNote() string {
	if s.Existing == "" {
		return ""
	}

	return fmt.Sprintf(", and what built the root now builds `apps/%s`", s.Existing)
}

// unionQualifier is the name a test reaches Collection() by: none in a test of the
// union's own package, the local name of the union's import where the test has one, and
// the package's name otherwise, which the test then imports.
func unionQualifier(file *ast.File, rel, unionRel, unionPath string) string {
	if path.Dir(rel) == path.Dir(unionRel) && !strings.HasSuffix(file.Name.Name, "_test") {
		return ""
	}
	if name := importedAs(file, unionPath); name != "" {
		return name
	}

	return path.Base(unionPath)
}

// readUnionInTest rewrites a test that reads the router's collection (found, the router
// imported as local) to read Collection() through the qualifier (none in the union's own
// package) before the statement that holds the first call, above any comment over it, in
// a paragraph of its own: the read and a check that fails the test with its error. Every
// call becomes the read's result, and the router's import is dropped where nothing else
// in the file names it. why says what kept the test as it is: the calls are in more than
// one function or before that statement, the function is not a test's (no t *testing.T),
// it names collection already, or the qualifier is another import's name.
func readUnionInTest(src []byte, found collectionCalls, local, qualifier, unionPath string) (edited []byte, why string) {
	fset := found.fset
	off := func(pos token.Pos) int {
		return fset.Position(pos).Offset
	}
	fn := innermostFunc(found.file, found.calls[0].Pos())
	_, stmt := enclosingStatement(found.file, found.calls[0].Pos())
	switch {
	case found.functions > 1:
		return src, "more than one function reads"
	case fn == nil || stmt == nil || !takesTestingT(fn.Type.Params):
		return src, "a function that is not a test's (it takes no t *testing.T) reads"
	case namesIdent(fn.Body, "collection"):
		return src, "the function that reads it names collection already, and it reads"
	case qualifier != "" && importedAs(found.file, unionPath) == "" && importsName(found.file, qualifier):
		return src, fmt.Sprintf("the test imports another package as %s, and it reads", qualifier)
	}
	for _, call := range found.calls {
		if call.Pos() < stmt.Pos() || call.End() > fn.Body.End() {
			return src, "more than one place reads"
		}
	}
	text := string(src)
	at := aboveComments(text, strings.LastIndex(text[:off(stmt.Pos())], "\n")+1)
	line := text[at:]
	indent := line[:len(line)-len(strings.TrimLeft(line, "\t "))]
	union := collectionFunc + "()"
	if qualifier != "" {
		union = qualifier + "." + union
	}
	read := indent + "// The sites share one policy store, so the auths take the union of every site's\n" +
		indent + "// collection, as the data level hands it to them.\n" +
		indent + "collection, err := " + union + "\n" +
		indent + "if err != nil {\n" +
		indent + "\tt.Fatalf(\"" + union + " error = %v\", err)\n" +
		indent + "}\n\n"
	// The read is a paragraph of its own: a blank line ends the code above it.
	if before := text[:at]; !strings.HasSuffix(before, "\n\n") && !strings.HasSuffix(strings.TrimRight(before, "\n"), "{") {
		read = "\n" + read
	}
	edits := []treeEdit{inserted(at, read)}
	for _, call := range found.calls {
		edits = append(edits, treeEdit{start: off(call.Pos()), end: off(call.End()), text: "collection"})
	}
	if selectorsOf(found.file, local) == len(found.calls) {
		start, end := importSpan(text, found, off)
		edits = append(edits, treeEdit{start: start, end: end})
	}
	slices.SortFunc(edits, func(x, y treeEdit) int {
		return y.start - x.start
	})
	out := text
	for _, e := range edits {
		out = out[:e.start] + e.text + out[e.end:]
	}

	return []byte(out), ""
}

// aboveComments is the start of the comment lines directly above the line that starts at
// lineStart, or lineStart where none is.
func aboveComments(text string, lineStart int) int {
	for lineStart > 0 {
		prev := strings.LastIndex(text[:lineStart-1], "\n") + 1
		if !strings.HasPrefix(strings.TrimLeft(text[prev:lineStart], "\t "), "//") {
			break
		}
		lineStart = prev
	}

	return lineStart
}

// innermostFunc is the innermost function, declared or literal, whose body holds the
// position: its type and body; nil where no function holds it.
func innermostFunc(f *ast.File, pos token.Pos) *ast.FuncLit {
	var fn *ast.FuncLit
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncDecl:
			if n.Body != nil && pos >= n.Body.Pos() && pos < n.Body.End() {
				fn = &ast.FuncLit{Type: n.Type, Body: n.Body}
			}
		case *ast.FuncLit:
			if pos >= n.Body.Pos() && pos < n.Body.End() {
				fn = n
			}
		}

		return true
	})

	return fn
}

// takesTestingT reports a parameter list that holds t *testing.T.
func takesTestingT(params *ast.FieldList) bool {
	for _, field := range params.List {
		star, ok := field.Type.(*ast.StarExpr)
		if !ok || !isSelector(star.X, "testing", "T") {
			continue
		}
		for _, name := range field.Names {
			if name.Name == "t" {
				return true
			}
		}
	}

	return false
}

// namesIdent reports whether the name is an identifier anywhere in the node.
func namesIdent(n ast.Node, name string) bool {
	named := false
	ast.Inspect(n, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Name == name {
			named = true
		}

		return !named
	})

	return named
}

// importsName reports whether the file imports a package under the name, its own or an
// alias.
func importsName(f *ast.File, name string) bool {
	for _, spec := range f.Imports {
		if p, err := strconv.Unquote(spec.Path.Value); err == nil && importName(spec, p) == name {
			return true
		}
	}

	return false
}

// selectorsOf counts the file's selector expressions on the name: its uses of the
// package imported under it.
func selectorsOf(f *ast.File, name string) int {
	uses := 0
	ast.Inspect(f, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if x, ok := sel.X.(*ast.Ident); ok && x.Name == name {
				uses++
			}
		}

		return true
	})

	return uses
}

// importSpan is the text the found import takes up: its line in an import block, or the
// whole declaration where it is imported on its own.
func importSpan(text string, found collectionCalls, off func(token.Pos) int) (start, end int) {
	for _, decl := range found.file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.IMPORT || !slices.Contains(gen.Specs, ast.Spec(found.spec)) {
			continue
		}
		if !gen.Lparen.IsValid() {
			return off(gen.Pos()), off(gen.End())
		}
	}
	start = strings.LastIndex(text[:off(found.spec.Pos())], "\n") + 1
	end = off(found.spec.End())
	if next := strings.Index(text[end:], "\n"); next >= 0 {
		end += next + 1
	}

	return start, end
}

// writeServerBrands writes the server's brand package from every browser application's
// declaration and hands each brand to the main that serves it (brand.WriteServer), after a
// command laid in a browser application or took one out: a new one's brand is then the
// server's too, and the main that serves it shows it on the maintenance page, and a gone
// one's brand leaves the package and the mains' brands. A brand that does not read stops
// nothing: the change says to fix it and run impulse brand, which does the same.
func writeServerBrands(a *app.App, ch *Change) error {
	fresh, err := rediscover(a)
	if err != nil {
		return err
	}
	result, err := brand.WriteServer(fresh)
	if err != nil {
		ch.skipf("%s: the brands were not written for the server, since a brand does not read (%v); fix it and run impulse brand, which writes the server's brands and hands each to the main that serves it", brand.ServerPackage, errors.Cause(err))

		return nil
	}
	var written, removed []string
	for _, w := range result.Server {
		switch {
		case w.State == brand.Written && strings.HasPrefix(w.File, brand.ServerPackage+"/"):
			written = append(written, w.File)
		case w.State == brand.Removed && strings.HasPrefix(w.File, brand.ServerPackage+"/"):
			removed = append(removed, w.File)
		case w.State == brand.Left:
			ch.skipf("%s: %s", w.File, w.Note)
		}
	}
	if len(written) > 0 {
		ch.didf("%s: the server's brands, from every browser application's %s: %s", brand.ServerPackage, brand.DeclarationFile, joinAnd(written))
	}
	if len(removed) > 0 {
		ch.didf("%s: deleted the logo of a brand whose browser application is gone: %s", brand.ServerPackage, joinAnd(removed))
	}
	for _, gone := range result.Withdrawn {
		ch.didf("%s: no longer hands the maintenance page %s under %s, the brand of a browser application that is gone", gone.Main, gone.Call, gone.Mount)
	}
	for _, served := range result.Served {
		ch.didf("%s: hands the maintenance page the brand of %s under %s (%s)", served.Main, served.Dir, served.Mount, served.Call)
	}
	for _, sentence := range result.Unserved {
		ch.skipf("%s", sentence)
	}

	return nil
}

// runnerProgram is the generate program in the skeletons' shape, with the program's
// subject as its one argument: it runs the declaration beside it and prints the schema
// warnings, and under -audit the audit findings, one line each to standard error.
const runnerProgram = `// Package main is %s's generate program: it runs the resource generator
// generator.go declares (newGenerator) and prints what a successful run raised, one line
// each, to standard error with a fixed prefix and no timestamp, so a tool that reads the
// lines has one contract per prefix. Every run prints the schema warnings as
// "Warning: <text>": a finding about the schema, never a refusal (most are about
// performance, one is about access: a table a fact about people is read through that no
// resource declares), and the run has written its output when the lines print;
// warnings_test.go pins the accepted set. Run with -audit, it also prints the audit
// pass's findings as "Audit: <text>": advisory findings about shapes the framework
// handles under a stated limitation, which a normal generation (go generate passes no
// flag) never prints; impulse audit runs every program that way.
package main

import "github.com/impulseframework/impulse/generation"

func main() {
	generation.Main(newGenerator)
}
`

// warningsTest pins the schema warnings a program raises, none to start, in the
// skeletons' shape: the library's test of them (generationtest.Warnings), which takes
// the module's generation lock before it regenerates.
const warningsTest = `package main

import (
	"testing"

	"github.com/impulseframework/impulse/generation/generationtest"
)

// TestSchemaWarnings pins the schema warnings the generator raises over this
// application: none. A warning is a finding about the schema, printed by every
// generation and never a refusal. Most are about performance: an index a listed
// tenant-scoped resource wants (generation.IndexWarning), a list across tenants wants
// (generation.AcrossTenantsIndexWarning) or a subject set's lookup wants
// (generation.SubjectSetIndexWarning), a tenant resolved through a join path
// (generation.JoinPathWarning), a search index that is not partitioned by the tenant
// (generation.SearchPartitionWarning) or that does not store the key a search of a
// child's rows joins through (generation.SearchBranchStoringWarning), an enumeration
// table too large to bake (generation.EnumerationSizeWarning). One is about access: a
// table a fact about people is read through that no resource declares, so nothing
// generated guards its changes (generation.SubjectPathWarning). And one is about what a
// virtual resource's changes are published from: a @changedBy declaration that differs
// from the tables its query reads (generation.ChangedByWarning). This test makes the
// accepted set explicit, so a new one fails CI until it is either fixed as its line says
// (add the index it names, carry the tenant key on the row, declare the table) or
// accepted by listing its typed value in the last argument, which records the acceptance
// in code. Runs the generator in-process, so it regenerates the tree like go generate
// does. Requires the Spanner emulator (podman/docker), like the rest of this module's
// tests.
func TestSchemaWarnings(t *testing.T) {
	generationtest.Warnings(t, newGenerator, nil)
}
`
