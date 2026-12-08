package skeleton

import (
	"bytes"
	"context"
	"go/format"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/go-playground/errors/v5"
	"github.com/google/go-cmp/cmp"
	"golang.org/x/mod/modfile"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/check"
	"github.com/impulseframework/impulse/cmd/impulse/internal/framework"
)

const targetModule = "example.com/acme/beacon"

// write puts content at a path under root, creating directories as needed.
func write(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRender(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		candidate string
		// script is a shell script that must come out executable.
		script string
		// static lists the checks that must not fail on the rendered tree. pins is left
		// out: the templates pin pseudo-versions on purpose while the framework is
		// mid-branch, and that check warns rather than fails anyway.
		static []string
	}{
		{name: "solo", candidate: "solo", script: "web/weblib.sh"},
		{name: "tenanted", candidate: "tenanted", script: "web/weblib.sh"},
		{name: "outlets", candidate: "outlets", script: "web/weblib.sh"},
		{name: "sites", candidate: "sites", script: "apps/console/web/weblib.sh"},
	}
	static := []string{"generator-program", "options", "tenancy-wired", "no-delete-cascade", "outlet-wired", "outlet-shape", "sites-wired", "web-wired", "login-pages", "session-tables", "migrations-reader", "auths-wired", "directory-admission", "first-administrator", "tenant-accounts", "emulator-version", "prettier-ignore", "eslint-ignore", "test-runner", "installable", "sites-generators", "env-template", "secret-holders", "framework-modules", "framework-linkname"}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := filepath.Join(t.TempDir(), "beacon")
			got, err := Render(&Options{Version: "v0.1.0", WebVersion: "0.1.0", Candidate: tt.candidate, Dir: dir, ModulePath: targetModule})
			if err != nil {
				t.Fatalf("Render() error = %v", err)
			}
			if got.Files == 0 || got.Replace != "" {
				t.Errorf("Render() = %+v, want files written and no workspace", got)
			}

			// go.mod is back under the target module path, and the template name is gone.
			goMod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(string(goMod), "module "+targetModule+"\n") {
				t.Errorf("go.mod starts %q, want module %s", firstLine(goMod), targetModule)
			}
			placeholder := modulePrefix + tt.candidate
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			err = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
				if err != nil {
					return errors.Wrap(err, "fs.WalkDir()")
				}
				if d.IsDir() {
					return nil
				}
				if d.Name() == ModFile {
					t.Errorf("%s: %s left in the rendered tree", tt.name, p)
				}
				data, err := fs.ReadFile(root.FS(), p)
				if err != nil {
					return errors.Wrap(err, "fs.ReadFile()")
				}
				if bytes.Contains(data, []byte(placeholder)) {
					t.Errorf("%s: placeholder module path survives in %s", tt.name, p)
				}
				if path.Ext(p) == ".go" {
					formatted, err := format.Source(data)
					if err != nil {
						return errors.Wrap(err, "format.Source()")
					}
					if !bytes.Equal(formatted, data) {
						t.Errorf("%s: %s is not gofmt-clean after the rewrite", tt.name, p)
					}
				}

				return nil
			})
			if err != nil {
				t.Fatal(err)
			}

			info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(tt.script)))
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode()&0o100 == 0 {
				t.Errorf("%s: %s is not executable (%v)", tt.name, tt.script, info.Mode())
			}

			// The rendered tree is a complete application the static checks accept.
			a, err := app.Discover(dir)
			if err != nil {
				t.Fatalf("app.Discover() error = %v", err)
			}
			checks, err := check.Select(static)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range check.Run(context.Background(), &check.Env{App: a}, checks) {
				if r.Status == check.Fail {
					t.Errorf("%s: check %s failed: %s\n%s", tt.name, r.Name, r.Summary, strings.Join(r.Details, "\n"))
				}
			}

			// The rendering carries no lockfile: the install that writes each web root's
			// is impulse new's, before the first commit. package-manager fails on the
			// tree as rendered, names every web root and the install, and passes once
			// each root holds the bun.lock the install writes.
			manager, err := check.Select([]string{"package-manager"})
			if err != nil {
				t.Fatal(err)
			}
			unlocked := check.Run(context.Background(), &check.Env{App: a}, manager)[0]
			if unlocked.Status != check.Fail || !strings.Contains(unlocked.Summary, "have no lockfile, and the workflows install from one: run bun install in each web root, which writes the bun.lock the repository keeps") {
				t.Errorf("%s: package-manager on the tree as rendered = %s %q, want a failure that names the install", tt.name, unlocked.Status, unlocked.Summary)
			}
			if len(unlocked.Details) != len(a.WebApps) || len(a.WebApps) == 0 {
				t.Errorf("%s: package-manager names %d web root(s) of %d: %v", tt.name, len(unlocked.Details), len(a.WebApps), unlocked.Details)
			}
			for _, w := range a.WebApps {
				if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(w.Dir), "bun.lock"), []byte("{}\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if locked := check.Run(context.Background(), &check.Env{App: a}, manager)[0]; locked.Status != check.Pass {
				t.Errorf("%s: package-manager once every web root holds its bun.lock = %s %q, want a pass\n%s", tt.name, locked.Status, locked.Summary, strings.Join(locked.Details, "\n"))
			}
		})
	}
}

// TestRenderAuth renders the base with its first auth named: the placeholder is gone from
// every path and every file in each of its cases (staff, Staff, and the STAFF of an
// environment variable), the named auth is where the placeholder was, its role file
// carries its name, and the static checks read the renamed auth as wired.
func TestRenderAuth(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(t.TempDir(), "beacon")
	if _, err := Render(&Options{Version: "v0.1.0", WebVersion: "0.1.0", Candidate: Base, Dir: dir, ModulePath: targetModule, Auth: "members"}); err != nil {
		t.Fatalf("Render() error = %v", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, rel := range []string{"pkg/auth/members/members.go", "pkg/auth/members/password.go", "pkg/auth/members/roles.json", "schema/migrations/000002_MembersAccess.up.sql", "schema/migrations/000003_MembersSessionUsers.up.sql", "schema/migrations/000004_MembersSessions.down.sql"} {
		if _, err := root.Stat(filepath.FromSlash(rel)); err != nil {
			t.Errorf("%s: %v", rel, err)
		}
	}
	placeholder := regexp.MustCompile(`(^|[^A-Za-z])staff([^a-z]|$)|Staff([^a-z]|$)|STAFF`)
	err = fs.WalkDir(root.FS(), ".", func(rel string, d fs.DirEntry, err error) error {
		if err != nil {
			return errors.Wrap(err, "fs.WalkDir()")
		}
		if strings.Contains(strings.ToLower(rel), "staff") {
			t.Errorf("%s: the placeholder auth is still in the path", rel)
		}
		if d.IsDir() {
			return nil
		}
		data, err := root.ReadFile(rel)
		if err != nil {
			return errors.Wrap(err, "os.Root.ReadFile()")
		}
		if !utf8.Valid(data) {
			return nil
		}
		if m := placeholder.FindString(string(data)); m != "" {
			t.Errorf("%s: the placeholder auth is still in the text: %q", rel, m)
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// The first administrator's address is read under the auth's own variable, in the
	// configuration, the environment template, the auth's foothold and the deploy step
	// alike, and no password is declared for them anywhere.
	for rel, want := range map[string]string{
		"pkg/config/data.go":           "MembersAdministrator string `env:\"APP_MEMBERS_ADMINISTRATOR\"`",
		".envrc.template":              "# export APP_MEMBERS_ADMINISTRATOR=",
		"pkg/auth/members/foothold.go": "const AdministratorVariable = \"APP_MEMBERS_ADMINISTRATOR\"",
		"pkg/auth/members/roles.json":  "{\n  \"auth\": \"members\",\n  \"roles\": {",
		"pkg/deploy/deploy.go":         "Email: data.MembersAdministrator(), Invite: data.Members().InviteAdministrator, Reinvite: data.Members().ReinviteAdministrator",
	} {
		data, err := root.ReadFile(filepath.FromSlash(rel))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), want) {
			t.Errorf("%s lacks %q", rel, want)
		}
	}
	pkg, err := root.ReadFile("pkg/auth/members/members.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"package members", `Name = "members"`, `TablePrefix = "Members"`, "// Package members is the members auth"} {
		if !strings.Contains(string(pkg), want) {
			t.Errorf("members.go lacks %q", want)
		}
	}

	a, err := app.Discover(dir)
	if err != nil {
		t.Fatalf("app.Discover() error = %v", err)
	}
	for _, name := range []string{"session-tables", "migrations-reader", "auths-wired", "roles-file", "env-template", "options"} {
		checks, err := check.Select([]string{name})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range check.Run(context.Background(), &check.Env{App: a, SkipGenerate: true}, checks) {
			if r.Status == check.Fail {
				t.Errorf("%s: %s %v", r.Name, r.Summary, r.Details)
			}
			if r.Name == "auths-wired" && r.Summary != "1 auth(s) constructed, roles handed to the engine, and bound: members" {
				t.Errorf("auths-wired summary = %q", r.Summary)
			}
		}
	}
}

func TestReserved(t *testing.T) {
	t.Parallel()

	reserved, err := Reserved(Base)
	if err != nil {
		t.Fatalf("Reserved() error = %v", err)
	}
	tests := []struct {
		name     string
		word     string
		reserved bool
	}{
		{name: "a directory", word: "config", reserved: true},
		{name: "an imported framework package", word: "session", reserved: true},
		{name: "an imported package by its local name", word: "cloudspanner", reserved: true},
		{name: "a declared package", word: "router", reserved: true},
		{name: "the placeholder auth", word: PlaceholderAuth, reserved: false},
		{name: "a population", word: "members", reserved: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := reserved[tt.word]; got != tt.reserved {
				t.Errorf("reserved[%q] = %v, want %v", tt.word, got, tt.reserved)
			}
		})
	}
}

func TestRenderRefusals(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		opts    func(t *testing.T) Options
		wantErr string
	}{
		{
			name: "unknown candidate",
			opts: func(t *testing.T) Options {
				t.Helper()
				return Options{Version: "v0.1.0", WebVersion: "0.1.0", Candidate: "ghost", Dir: t.TempDir(), ModulePath: targetModule}
			},
			wantErr: `unknown candidate "ghost"`,
		},
		{
			name: "invalid module path",
			opts: func(t *testing.T) Options {
				t.Helper()
				return Options{Version: "v0.1.0", WebVersion: "0.1.0", Candidate: "solo", Dir: t.TempDir(), ModulePath: "not a module"}
			},
			wantErr: "module path",
		},
		{
			name: "non-empty directory",
			opts: func(t *testing.T) Options {
				t.Helper()
				dir := t.TempDir()
				write(t, dir, "README.md", "an application already lives here\n")

				return Options{Version: "v0.1.0", WebVersion: "0.1.0", Candidate: "solo", Dir: dir, ModulePath: targetModule}
			},
			wantErr: "is not empty",
		},
		{
			name: "an application name that is not one",
			opts: func(t *testing.T) Options {
				t.Helper()
				return Options{Version: "v0.1.0", WebVersion: "0.1.0", Candidate: "solo", Dir: t.TempDir(), ModulePath: targetModule, Name: "Beacon"}
			},
			wantErr: `application name "Beacon"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			opts := tt.opts(t)
			_, err := Render(&opts)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Render() error = %v, want containing %q", err, tt.wantErr)
			}
		})
	}
}

// TestRenderDevRoot renders against a checkout of the framework: go.mod gains a replace
// of the framework module by the checkout, relative when the application lives under the
// checkout's parent directory and absolute otherwise, and the pin placeholder is still
// filled; a directory that is not a checkout of the framework is refused.
func TestRenderDevRoot(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// inside renders the application beside the checkout, where the replace is relative.
		inside bool
		// module is what the checkout's go.mod declares; "" writes no go.mod there.
		module string
		// wantReplace is the replace path; DEV stands for the absolute checkout path.
		wantReplace string
		wantErr     string
	}{
		{name: "beside the checkout's parent: an absolute path", module: framework.Module, wantReplace: "DEV"},
		{name: "beside the checkout: a relative path", module: framework.Module, inside: true, wantReplace: "../impulse"},
		{name: "no go.mod at the dev root", wantErr: "is not a checkout of the framework: no go.mod there"},
		{name: "another module at the dev root", module: "github.com/impulseframework/lantern", wantErr: `is not a checkout of the framework: its go.mod declares module "github.com/impulseframework/lantern", not ` + framework.Module},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			base := t.TempDir()
			devRoot := filepath.Join(base, "checkouts", "impulse")
			if err := os.MkdirAll(devRoot, 0o750); err != nil {
				t.Fatal(err)
			}
			if tt.module != "" {
				write(t, devRoot, "go.mod", "module "+tt.module+"\n\ngo 1.26\n")
			}
			dir := filepath.Join(base, "beacon")
			if tt.inside {
				dir = filepath.Join(base, "checkouts", "beacon")
			}

			got, err := Render(&Options{Version: "v0.1.0", WebVersion: "0.1.0", Candidate: "solo", Dir: dir, ModulePath: targetModule, DevRoot: devRoot})
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Render() error = %v, want containing %q", err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("Render() error = %v", err)
			}
			wantReplace := strings.Replace(tt.wantReplace, "DEV", devRoot, 1)
			if got.Replace != wantReplace {
				t.Errorf("Replace = %q, want %q", got.Replace, wantReplace)
			}
			goMod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
			if err != nil {
				t.Fatal(err)
			}
			mod, err := modfile.Parse("go.mod", goMod, nil)
			if err != nil {
				t.Fatalf("modfile.Parse() error = %v", err)
			}
			var replaces []string
			for _, r := range mod.Replace {
				replaces = append(replaces, r.Old.Path+" => "+r.New.Path+" "+r.New.Version)
			}
			if diff := cmp.Diff([]string{framework.Module + " => " + wantReplace + " "}, replaces); diff != "" {
				t.Errorf("go.mod replace lines mismatch (-want +got):\n%s", diff)
			}
			pinned := ""
			for _, r := range mod.Require {
				if r.Mod.Path == framework.Module {
					pinned = r.Mod.Version
				}
			}
			if pinned != "v0.1.0" {
				t.Errorf("go.mod requires %s at %q, want the rendered version v0.1.0", framework.Module, pinned)
			}
		})
	}
}

func firstLine(b []byte) string {
	line, _, _ := strings.Cut(string(b), "\n")

	return line
}

// Test_dropCoveredAllowEntry pins the depguard rule: the module's own allow entry
// goes when an org prefix already covers it, since depguard's sorted-adjacency match
// would let the module shadow every sibling sorting after it; a module under no
// listed prefix keeps its entry, and nothing else moves.
func Test_dropCoveredAllowEntry(t *testing.T) {
	t.Parallel()

	const config = `    depguard:
      rules:
        main:
          allow:
            - $gostd
            - MODULE
            - cloud.google.com/go/spanner
            - github.com/impulseframework
            - github.com/go-chi/chi/v5
`
	tests := []struct {
		name       string
		modulePath string
		wantEntry  bool
	}{
		{name: "a module under the org prefix loses its entry", modulePath: "github.com/impulseframework/lantern", wantEntry: false},
		{name: "the org prefix itself is not a covering of itself", modulePath: "github.com/impulseframework", wantEntry: true},
		{name: "a module under no listed prefix keeps its entry", modulePath: "example.com/acme/beacon", wantEntry: true},
		{name: "a sibling of a listed path is not covered", modulePath: "github.com/impulseframeworkx/app", wantEntry: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			text := strings.ReplaceAll(config, "MODULE", tt.modulePath)
			got := dropCoveredAllowEntry(text, tt.modulePath)
			if has := strings.Contains(got, "- "+tt.modulePath+"\n"); has != tt.wantEntry {
				t.Errorf("entry present = %v, want %v:\n%s", has, tt.wantEntry, got)
			}
			for _, keep := range []string{"- $gostd", "- cloud.google.com/go/spanner", "- github.com/impulseframework\n", "- github.com/go-chi/chi/v5"} {
				if !strings.Contains(got, keep) {
					t.Errorf("%q was dropped:\n%s", keep, got)
				}
			}
			if want := strings.Count(config, "\n") - map[bool]int{true: 0, false: 1}[tt.wantEntry]; strings.Count(got, "\n") != want {
				t.Errorf("line count = %d, want %d", strings.Count(got, "\n"), want)
			}
		})
	}
}

// TestRender_lintConfigUnderOrg renders the base under the org's own prefix and reads
// the lint config: the module's depguard entry is gone, the org prefix stands.
func TestRender_lintConfigUnderOrg(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(t.TempDir(), "cpie")
	if _, err := Render(&Options{Version: "v0.1.0", WebVersion: "0.1.0", Candidate: "solo", Dir: dir, ModulePath: "github.com/impulseframework/lantern"}); err != nil {
		t.Fatalf("Render() error = %v", err)
	}
	config, err := os.ReadFile(filepath.Join(dir, lintConfig))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(config), "- github.com/impulseframework/lantern\n") {
		t.Errorf("the module's own depguard entry survives beside the org prefix:\n%s", config)
	}
	if !strings.Contains(string(config), "- github.com/impulseframework\n") {
		t.Errorf("the org prefix is missing from the depguard allow list:\n%s", config)
	}
}

// TestRenderTitle holds a rendering given a title to it: the browser project's six places
// that say the application's name, the server's brands package and the auth package say the
// title, and the places that hold the name as written keep the name.
func TestRenderTitle(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(t.TempDir(), "beacon")
	if _, err := Render(&Options{Version: "v0.1.0", WebVersion: "0.1.0", Candidate: Base, Dir: dir, ModulePath: targetModule, Name: "beacon", Title: "Beacon Portal"}); err != nil {
		t.Fatalf("Render() error = %v", err)
	}
	slots := map[string][]string{
		"web/console/brand.json":                                    {`"name": "Beacon Portal",`},
		"web/console/public/manifest.webmanifest":                   {`"name": "Beacon Portal"`, `"short_name": "Beacon Portal"`},
		"web/console/src/index.html":                                {"<title>Beacon Portal</title>"},
		"web/console/src/app/app.component.ts":                      {"title = 'Beacon Portal';"},
		"web/console/src/app/brand.ts":                              {"export const brandName = 'Beacon Portal';"},
		"web/console/src/app/components/login/login.component.html": {"<mat-card-title>Beacon Portal</mat-card-title>"},
		"pkg/auth/staff/staff.go":                                   {"\tApplication = \"Beacon Portal\"\n"},
		"pkg/brand/brand.go":                                        {"const ConsoleName = \"Beacon Portal\"\n"},
		"web/package.json":                                          {`"name": "beacon-web"`},
		".envrc.template":                                           {"export APP_SERVICE_NAME=beacon\n", "export GOOGLE_CLOUD_SPANNER_PROJECT=beacon-dev\n"},
	}
	for rel, wants := range slots {
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range wants {
			if !strings.Contains(string(data), want) {
				t.Errorf("%s lacks %q", rel, want)
			}
		}
	}
}

func TestRenderName(t *testing.T) {
	t.Parallel()

	// The slots every template carries its name in, with what they must say under the
	// name beacon; the candidate name must be gone from each.
	common := map[string][]string{
		".envrc.template": {
			"# Development environment for beacon.",
			"export APP_SERVICE_NAME=beacon\n",
			"export GOOGLE_CLOUD_SPANNER_PROJECT=beacon-dev\n",
			"export GOOGLE_CLOUD_SPANNER_INSTANCE_ID=beacon\n",
			"export GOOGLE_CLOUD_SPANNER_DATABASE_NAME=beacon\n",
		},
	}
	// The web app manifest names the installed application in display form, the
	// portal's with its suffix; so does the name the frame draws, which the application
	// configuration reads from the brand file impulse brand writes (brand.ts).
	consoleManifest := []string{`"name": "Beacon"`, `"short_name": "Beacon"`}
	portalManifest := []string{`"name": "Beacon Portal"`, `"short_name": "Beacon Portal"`}
	consoleFrame := []string{"export const brandName = 'Beacon';\n"}
	portalFrame := []string{"export const brandName = 'Beacon Portal';\n"}
	// The auth packages' Application constant is the name the mail an auth sends says:
	// the name of the browser application its people sign in to, the portal's for the
	// portal's auth.
	authApplication := []string{"\tApplication = \"Beacon\"\n"}
	portalApplication := []string{"\tApplication = \"Beacon Portal\"\n"}
	// Each browser application declares its brand under the same name, and the server's
	// brands package, written from the declarations, says it as a constant.
	consoleBrand := []string{`"name": "Beacon",`}
	portalBrand := []string{`"name": "Beacon Portal",`}
	consoleServerBrand := "const ConsoleName = \"Beacon\"\n"
	portalServerBrand := "const PortalName = \"Beacon Portal\"\n"
	oneWorkspace := map[string][]string{
		"web/package.json":                        {`"name": "beacon-web"`},
		"web/console/public/manifest.webmanifest": consoleManifest,
		"web/console/src/app/brand.ts":            consoleFrame,
		"web/console/brand.json":                  consoleBrand,
		"pkg/brand/brand.go":                      {consoleServerBrand},
		"pkg/auth/staff/staff.go":                 authApplication,
	}
	tests := []struct {
		name      string
		candidate string
		slots     map[string][]string
	}{
		{name: "solo", candidate: "solo", slots: oneWorkspace},
		{name: "tenanted", candidate: "tenanted", slots: oneWorkspace},
		{name: "outlets", candidate: "outlets", slots: map[string][]string{
			"web/package.json":                        {`"name": "beacon-web"`},
			"web/console/public/manifest.webmanifest": consoleManifest,
			"web/portal/public/manifest.webmanifest":  portalManifest,
			"web/console/src/app/brand.ts":            consoleFrame,
			"web/portal/src/app/brand.ts":             portalFrame,
			"web/console/brand.json":                  consoleBrand,
			"web/portal/brand.json":                   portalBrand,
			"pkg/brand/brand.go":                      {consoleServerBrand, portalServerBrand},
			"pkg/auth/staff/staff.go":                 authApplication,
			"pkg/auth/members/members.go":             portalApplication,
		}},
		{name: "sites", candidate: "sites", slots: map[string][]string{
			"pkg/auth/staff/staff.go":                      authApplication,
			"pkg/brand/brand.go":                           {consoleServerBrand, portalServerBrand},
			"apps/console/web/brand.json":                  consoleBrand,
			"apps/portal/web/brand.json":                   portalBrand,
			"apps/console/web/package.json":                {`"name": "beacon-console-web"`},
			"apps/console/web/public/manifest.webmanifest": consoleManifest,
			"apps/console/web/src/app/brand.ts":            consoleFrame,
			"apps/portal/web/package.json":                 {`"name": "beacon-portal-web"`},
			"apps/portal/web/public/manifest.webmanifest":  portalManifest,
			"apps/portal/web/src/app/brand.ts":             portalFrame,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := filepath.Join(t.TempDir(), "beacon")
			if _, err := Render(&Options{Version: "v0.1.0", WebVersion: "0.1.0", Candidate: tt.candidate, Dir: dir, ModulePath: targetModule, Name: "beacon"}); err != nil {
				t.Fatalf("Render() error = %v", err)
			}
			candidate := regexp.MustCompile(`(^|[^a-z0-9-])` + tt.candidate + `([^a-z0-9-]|$)`)
			slots := map[string][]string{}
			for rel, wants := range common {
				slots[rel] = wants
			}
			for rel, wants := range tt.slots {
				slots[rel] = wants
			}
			for rel, wants := range slots {
				data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
				if err != nil {
					t.Fatal(err)
				}
				for _, want := range wants {
					if !strings.Contains(string(data), want) {
						t.Errorf("%s lacks %q", rel, want)
					}
				}
				// A Go file's prose uses the English words the candidates are named after
				// (the outlets an auth issues tokens to), so only the other slots are held
				// to naming the candidate nowhere.
				if m := candidate.FindString(string(data)); m != "" && !strings.HasSuffix(rel, ".go") {
					t.Errorf("%s still names the candidate: %q", rel, m)
				}
			}
			// A test the rendering carries is the application's own from its first run, so
			// none holds the candidate's name where the application says its own: a test
			// that reads the name out of a mail or off a page takes it from where the
			// application keeps it.
			display := regexp.MustCompile(`\b` + strings.ToUpper(tt.candidate[:1]) + tt.candidate[1:] + `\b`)
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatalf("os.OpenRoot() error = %v", err)
			}
			defer root.Close()
			err = fs.WalkDir(root.FS(), ".", func(rel string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if d.IsDir() {
					if d.Name() == "node_modules" {
						return fs.SkipDir
					}

					return nil
				}
				if !strings.HasSuffix(rel, "_test.go") && !strings.HasSuffix(rel, ".spec.ts") {
					return nil
				}
				data, err := root.ReadFile(rel)
				if err != nil {
					t.Fatalf("os.Root.ReadFile(%s) error = %v", rel, err)
				}
				if m := display.FindIndex(data); m != nil {
					line := 1 + strings.Count(string(data[:m[0]]), "\n")
					t.Errorf("%s:%d names the candidate (%s), so the test fails in an application of another name: take the name from where the application keeps it", rel, line, display)
				}

				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			readme, err := os.ReadFile(filepath.Join(dir, "README.md"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(string(readme), "# beacon\n") {
				t.Errorf("README.md starts %q, want the heading # beacon", firstLine(readme))
			}
		})
	}
}
