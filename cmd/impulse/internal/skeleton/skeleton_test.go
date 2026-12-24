package skeleton

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/go-playground/errors/v5"
	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse/cmd/impulse/internal/advise"
	"github.com/impulseframework/impulse/cmd/impulse/internal/framework"
	"github.com/impulseframework/impulse/cmd/impulse/internal/handoff"
	"github.com/impulseframework/impulse/cmd/impulse/internal/lines"
	"golang.org/x/mod/modfile"
)

const modulePrefix = "github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/"

func TestCandidates(t *testing.T) {
	t.Parallel()

	got, err := Candidates()
	if err != nil {
		t.Fatalf("Candidates() error = %v", err)
	}

	want := []Candidate{
		{Name: "outlets", ModulePath: modulePrefix + "outlets"},
		{Name: "sites", ModulePath: modulePrefix + "sites"},
		{Name: "solo", ModulePath: modulePrefix + "solo"},
		{Name: "tenanted", ModulePath: modulePrefix + "tenanted"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Candidates() mismatch (-want +got):\n%s", diff)
	}
}

// TestCandidatesIgnoreTheBriefs holds every candidate's .gitignore to the briefs the
// commands write at the application root: the handoff's (handoff.File) and the advice's
// (advise.File), each on a line of its own. Both briefs are transient: an application that
// did not ignore one showed it as a change to commit, and the next impulse add, handoff
// or upgrade refused the tree until it was deleted.
func TestCandidatesIgnoreTheBriefs(t *testing.T) {
	t.Parallel()

	candidates, err := Candidates()
	if err != nil {
		t.Fatalf("Candidates() error = %v", err)
	}
	for _, candidate := range candidates {
		tree, err := FS(candidate.Name)
		if err != nil {
			t.Fatalf("FS(%s) error = %v", candidate.Name, err)
		}
		ignored, err := fs.ReadFile(tree, ".gitignore")
		if err != nil {
			t.Fatalf("%s: reading .gitignore: %v", candidate.Name, err)
		}
		for _, brief := range []string{handoff.File, advise.File} {
			found := false
			for line := range strings.Lines(string(ignored)) {
				if strings.TrimSpace(line) == brief {
					found = true
				}
			}
			if !found {
				t.Errorf("%s: .gitignore does not ignore %s, a brief a command writes at the application root:\n%s", candidate.Name, brief, ignored)
			}
		}
	}
}

// TestCandidatesNameNobodyToSignInAs holds every candidate's development template to
// naming no person and no roles: no line assigns or offers a variable whose name ends in
// _USERNAME or _ROLES. In a development build a provider's button opens the development
// sign-in page, where a person is picked or a name typed, and a script or a test names
// the person in the address, so nothing reads such a variable.
func TestCandidatesNameNobodyToSignInAs(t *testing.T) {
	t.Parallel()

	candidates, err := Candidates()
	if err != nil {
		t.Fatalf("Candidates() error = %v", err)
	}
	for _, candidate := range candidates {
		tree, err := FS(candidate.Name)
		if err != nil {
			t.Fatalf("FS(%s) error = %v", candidate.Name, err)
		}
		template, err := fs.ReadFile(tree, ".envrc.template")
		if err != nil {
			t.Fatalf("%s: reading .envrc.template: %v", candidate.Name, err)
		}
		for _, l := range lines.ReadEnv(string(template)).Lines() {
			if l.Kind != lines.Assigned && l.Kind != lines.Offered {
				continue
			}
			if strings.HasSuffix(l.Name, "_USERNAME") || strings.HasSuffix(l.Name, "_ROLES") {
				t.Errorf("%s: .envrc.template names %s, which nothing reads: %q", candidate.Name, l.Name, l.Text)
			}
		}
	}
}

// TestBunfigSaysWhosePackagesAreExempt holds the comment over a browser workspace's
// release-age exemptions to whose packages they are, in every candidate: the framework's
// own. An application is rendered for anyone, so the comment names no organization.
func TestBunfigSaysWhosePackagesAreExempt(t *testing.T) {
	t.Parallel()

	const want = "# The framework's own packages are exempt from the release-age guard: the guard is against the registry at large."
	candidates, err := Candidates()
	if err != nil {
		t.Fatalf("Candidates() error = %v", err)
	}
	for _, candidate := range candidates {
		tree, err := FS(candidate.Name)
		if err != nil {
			t.Fatalf("FS(%s) error = %v", candidate.Name, err)
		}
		workspaces := 0
		err = fs.WalkDir(tree, ".", func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return errors.Wrap(err, "fs.WalkDir()")
			}
			if d.IsDir() || d.Name() != "bunfig.toml" {
				return nil
			}
			workspaces++
			data, err := fs.ReadFile(tree, p)
			if err != nil {
				return errors.Wrap(err, "fs.ReadFile()")
			}
			lines := strings.Split(string(data), "\n")
			for i, line := range lines {
				if !strings.HasPrefix(line, "minimumReleaseAgeExcludes") {
					continue
				}
				if i == 0 || lines[i-1] != want {
					t.Errorf("%s/%s: the line over minimumReleaseAgeExcludes is %q, want %q", candidate.Name, p, lines[max(i-1, 0)], want)
				}
			}

			return nil
		})
		if err != nil {
			t.Fatalf("%s: %v", candidate.Name, err)
		}
		if workspaces == 0 {
			t.Errorf("%s: no bunfig.toml found, want one in each browser workspace", candidate.Name)
		}
	}
}

func TestFS(t *testing.T) {
	t.Parallel()

	// A template is a complete application minus its build products: these files must
	// be present in every candidate, and nothing from these directories may be embedded.
	required := []string{ModFile, "go.sum", ".gitignore", ".golangci.yml", ".envrc.template", "Procfile", "README.md", "pkg/auth/staff/roles.json", "pkg/auth/staff/staff.go", ".github/workflows/ci.yml", ".github/workflows/ci-cache.yml", ".github/workflows/security-scan.yml", "schema/firestore/firestore.rules", "schema/firestore/firestore.indexes.json"}
	forbiddenDirs := []string{"node_modules", ".angular", "dist", ".impulse-cache", ".yalc", ".git"}
	// codeql-config.yml left with the CodeQL job: nothing reads it.
	// bun.lock is among them: the browser packages' versions in a candidate's package.json
	// are placeholders the render fills, so the lockfile is the first install's to write.
	forbiddenFiles := []string{"go.mod", "go.work", "go.work.sum", ".envrc", ".overmind.sock", "bun.lock", "yalc.lock", "package-lock.json", "yarn.lock", "pnpm-lock.yaml", "codeql-config.yml"}

	tests := []struct {
		name    string
		wantErr bool
		// entry is the file that proves the layout: main.go at the root for a
		// flat template, the apps directory for the sites layout. web is the (first)
		// browser workspace, where bunfig.toml and weblib.sh sit.
		entry, web string
	}{
		{name: "solo", entry: "main.go", web: "web"},
		{name: "tenanted", entry: "main.go", web: "web"},
		{name: "outlets", entry: "main.go", web: "web"},
		{name: "sites", entry: "apps/console/main.go", web: "apps/console/web"},
		{name: "unknown", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			sub, err := FS(tt.name)
			if (err != nil) != tt.wantErr {
				t.Fatalf("FS() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}

			for _, rel := range append(required, tt.entry, path.Join(tt.web, "bunfig.toml"), path.Join(tt.web, "weblib.sh"), path.Join(tt.web, "package.json")) {
				if _, err := fs.Stat(sub, rel); err != nil {
					t.Errorf("%s: missing %s: %v", tt.name, rel, err)
				}
			}

			err = fs.WalkDir(sub, ".", func(p string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				for _, dir := range forbiddenDirs {
					if d.IsDir() && d.Name() == dir {
						t.Errorf("%s: build product embedded at %s", tt.name, p)

						return fs.SkipDir
					}
				}
				for _, file := range forbiddenFiles {
					if !d.IsDir() && d.Name() == file {
						t.Errorf("%s: %s embedded at %s", tt.name, file, p)
					}
				}
				if !d.IsDir() && path.Ext(p) == ".go" {
					if err := checkImports(sub, p, tt.name); err != nil {
						t.Error(err)
					}
				}

				return nil
			})
			if err != nil {
				t.Fatalf("fs.WalkDir() error = %v", err)
			}
		})
	}
}

// TestModFileCarriesTheImpulseTool pins the framework pin's home: every candidate's go.mod
// carries the tool directive for impulse and requires the framework module at the version
// placeholder the render fills, so a rendered application runs go tool impulse check at a
// version go.mod names and Go's checksum database verifies.
func TestModFileCarriesTheImpulseTool(t *testing.T) {
	t.Parallel()

	const impulseModule = framework.Tool
	tests := []struct {
		name string
	}{
		{name: "solo"}, {name: "tenanted"}, {name: "outlets"}, {name: "sites"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			sub, err := FS(tt.name)
			if err != nil {
				t.Fatalf("FS() error = %v", err)
			}
			data, err := fs.ReadFile(sub, ModFile)
			if err != nil {
				t.Fatalf("fs.ReadFile(%s) error = %v", ModFile, err)
			}
			mod, err := modfile.Parse(ModFile, data, nil)
			if err != nil {
				t.Fatalf("modfile.Parse() error = %v", err)
			}
			held := false
			for _, tool := range mod.Tool {
				if tool.Path == impulseModule {
					held = true
				}
			}
			if !held {
				t.Errorf("%s: no tool directive for %s", tt.name, impulseModule)
			}
			pinned := ""
			for _, r := range mod.Require {
				if r.Mod.Path == framework.Module {
					pinned = r.Mod.Version
				}
			}
			if pinned != VersionPlaceholder {
				t.Errorf("%s: requires %s at %q, want the placeholder %s", tt.name, framework.Module, pinned, VersionPlaceholder)
			}
		})
	}
}

// checkImports fails when a Go file imports a template by any path other than its own
// placeholder module path (another candidate's, or a path under the skeleton package that
// is no candidate's), which rendering would then fail to rewrite. The framework's own
// packages are imported by their module path and are not the template's.
func checkImports(sub fs.FS, p, name string) error {
	src, err := fs.ReadFile(sub, p)
	if err != nil {
		return errors.Wrap(err, "fs.ReadFile()")
	}
	for _, line := range strings.Split(string(src), "\n") {
		line = strings.TrimSpace(line)
		if !strings.Contains(line, `"`+framework.Module+"/cmd/impulse/internal/skeleton") {
			continue
		}
		if !strings.Contains(line, modulePrefix+name) {
			return &importError{candidate: name, file: p, line: line}
		}
	}

	return nil
}

type importError struct {
	candidate, file, line string
}

func (e *importError) Error() string {
	return e.candidate + ": " + e.file + " imports the template by a stale path: " + e.line
}

// TestDataLevelConstructor pins the data level's shape: every auth the level holds
// (a *<auth>.Auth field of DataConfiguration) has its settings built by a method of the
// environment struct, <auth>Settings, which NewDataConfiguration calls once in place of
// a Settings literal, so the constructor stays under the lint configuration's funlen
// limit as registrations accumulate; impulse add method extends the method, and
// impulse add auth copies it.
func TestDataLevelConstructor(t *testing.T) {
	t.Parallel()

	const (
		dataFile    = "pkg/config/data.go"
		constructor = "NewDataConfiguration"
		envStruct   = "dataConfig"
	)
	tests := []struct {
		name string
		// auths are the auths the candidate's data level constructs.
		auths []string
	}{
		{name: "solo", auths: []string{"staff"}},
		{name: "tenanted", auths: []string{"staff"}},
		{name: "outlets", auths: []string{"staff", "members"}},
		{name: "sites", auths: []string{"staff"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			sub, err := FS(tt.name)
			if err != nil {
				t.Fatalf("FS() error = %v", err)
			}
			src, err := fs.ReadFile(sub, dataFile)
			if err != nil {
				t.Fatalf("fs.ReadFile(%s) error = %v", dataFile, err)
			}
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, dataFile, src, parser.SkipObjectResolution)
			if err != nil {
				t.Fatalf("parser.ParseFile() error = %v", err)
			}
			limit := funlenLimit(t, sub)
			decls := map[string]*ast.FuncDecl{}
			for _, d := range file.Decls {
				if fd, ok := d.(*ast.FuncDecl); ok {
					decls[funcKey(fd)] = fd
				}
			}
			fd := decls[constructor]
			if fd == nil {
				t.Fatalf("%s declares no %s", dataFile, constructor)
			}
			if length := fset.Position(fd.End()).Line - fset.Position(fd.Pos()).Line + 1; length > limit {
				t.Errorf("%s is %d lines, over the lint configuration's funlen limit of %d", constructor, length, limit)
			}
			if got := authFields(file); !cmp.Equal(tt.auths, got) {
				t.Fatalf("DataConfiguration holds the auths %v, want %v", got, tt.auths)
			}
			for _, auth := range tt.auths {
				method := auth + "Settings"
				settings, ok := decls[envStruct+"."+method]
				if !ok {
					t.Errorf("%s declares no %s method on %s", dataFile, method, envStruct)

					continue
				}
				if want := "*" + auth + ".Settings"; settings.Type.Results == nil || len(settings.Type.Results.List) != 1 || exprString(settings.Type.Results.List[0].Type) != want {
					t.Errorf("%s.%s does not return %s", envStruct, method, want)
				}
				if n := countCalls(fd.Body, "env."+method); n != 1 {
					t.Errorf("%s calls env.%s %d time(s), want once", constructor, method, n)
				}
				if countLiterals(fd.Body, auth+".Settings") != 0 {
					t.Errorf("%s builds a %s.Settings literal inline; the literal belongs in %s", constructor, auth, method)
				}
			}
		})
	}
}

// funlenLimit reads the funlen lines limit the candidate's lint configuration sets.
func funlenLimit(t *testing.T, sub fs.FS) int {
	t.Helper()

	data, err := fs.ReadFile(sub, lintConfig)
	if err != nil {
		t.Fatalf("fs.ReadFile(%s) error = %v", lintConfig, err)
	}
	m := regexp.MustCompile(`(?m)^\s*funlen:\n\s*lines: (\d+)$`).FindSubmatch(data)
	if m == nil {
		t.Fatalf("%s sets no funlen lines limit", lintConfig)
	}
	limit, err := strconv.Atoi(string(m[1]))
	if err != nil {
		t.Fatal(err)
	}

	return limit
}

// funcKey names a function, or a method as <Type>.<name>.
func funcKey(fd *ast.FuncDecl) string {
	if fd.Recv == nil || len(fd.Recv.List) != 1 {
		return fd.Name.Name
	}
	recv := fd.Recv.List[0].Type
	if star, ok := recv.(*ast.StarExpr); ok {
		recv = star.X
	}

	return exprString(recv) + "." + fd.Name.Name
}

// authFields lists the auths DataConfiguration holds, in field order: each field whose
// type is *<auth>.Auth.
func authFields(file *ast.File) []string {
	var auths []string
	ast.Inspect(file, func(n ast.Node) bool {
		ts, ok := n.(*ast.TypeSpec)
		if !ok || ts.Name.Name != "DataConfiguration" {
			return true
		}
		st, ok := ts.Type.(*ast.StructType)
		if !ok {
			return false
		}
		for _, f := range st.Fields.List {
			if typ := exprString(f.Type); strings.HasSuffix(typ, ".Auth") && strings.HasPrefix(typ, "*") {
				auths = append(auths, strings.TrimSuffix(strings.TrimPrefix(typ, "*"), ".Auth"))
			}
		}

		return false
	})

	return auths
}

// countCalls counts the calls to the dotted name under a node.
func countCalls(n ast.Node, callee string) int {
	count := 0
	ast.Inspect(n, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok && exprString(c.Fun) == callee {
			count++
		}

		return true
	})

	return count
}

// countLiterals counts the composite literals of the named type under a node.
func countLiterals(n ast.Node, typeName string) int {
	count := 0
	ast.Inspect(n, func(n ast.Node) bool {
		if cl, ok := n.(*ast.CompositeLit); ok && exprString(cl.Type) == typeName {
			count++
		}

		return true
	})

	return count
}

// exprString renders an identifier, a selector chain or a pointer to one as the source
// writes it; any other expression renders empty.
func exprString(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		if base := exprString(e.X); base != "" {
			return base + "." + e.Sel.Name
		}
	case *ast.StarExpr:
		if inner := exprString(e.X); inner != "" {
			return "*" + inner
		}
	}

	return ""
}
