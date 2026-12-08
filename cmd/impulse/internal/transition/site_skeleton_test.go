package transition

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/impulseframework/impulse/app"
)

// beaconLock is a lock file of the flat browser workspace beacon-web.
const beaconLock = "{\n  \"lockfileVersion\": 1,\n  \"workspaces\": {\n    \"\": {\n      \"name\": \"beacon-web\",\n    },\n  },\n}\n"

// skeletonSiteApp is an application rendered from the base skeleton for beacon, with a lock
// file in its browser workspace and the edits given, as root-relative rewrites of a file
// (old, new) or new files.
func skeletonSiteApp(t *testing.T, edits func(t *testing.T, root string)) *app.App {
	t.Helper()

	return renderedApp(t, &beaconOptions, func(root string) {
		writeRooted(t, root, "web/bun.lock", beaconLock)
		if edits != nil {
			edits(t, root)
		}
	})
}

// writeRooted writes a file under a root by its root-relative path.
func writeRooted(t *testing.T, root, rel, text string) {
	t.Helper()

	abs := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// rewriteRooted replaces one text of a file under a root, which must hold it.
func rewriteRooted(t *testing.T, root, rel, old, replacement string) {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), old) {
		t.Fatalf("%s no longer holds %q", rel, old)
	}
	writeRooted(t, root, rel, strings.Replace(string(data), old, replacement, 1))
}

// addPortalSite promotes the application and adds the portal site beside the console.
func addPortalSite(t *testing.T, a *app.App) *Change {
	t.Helper()

	ch, err := Site{Name: "portal", Existing: "console"}.Apply(t.Context(), a, &fakeExec{})
	if err != nil {
		t.Fatalf("Site.Apply() error = %v", err)
	}

	return ch
}

// adminBeforeConsole makes, of a flat application, the application of two sites whose
// first site in the profile's order declares no tenant record: tenancy laid in, desk (when
// given) applied to the flat application, then the site admin added with the existing site
// named console, and the application read again. It holds the result to that shape (the
// sites admin then console, admin with no tenant record and console with the record
// Tenant), and fails the test where it does not read so.
func adminBeforeConsole(t *testing.T, a *app.App, desk func(t *testing.T, a *app.App) *app.App) *app.App {
	t.Helper()

	if _, err := (Tenancy{Table: "Tenants"}).Apply(t.Context(), a, &fakeExec{}); err != nil {
		t.Fatalf("Tenancy.Apply() error = %v", err)
	}
	a = mustDiscover(t, a.Root)
	if desk != nil {
		a = desk(t, a)
	}
	if _, err := (Site{Name: "admin", Existing: "console"}).Apply(t.Context(), a, &fakeExec{}); err != nil {
		t.Fatalf("Site.Apply() error = %v", err)
	}
	a = mustDiscover(t, a.Root)
	p := a.Profile()
	if got := siteNames(p); got != "admin, console" {
		t.Fatalf("the profile's sites are %s, want admin, console", got)
	}
	if p.Sites[0].Tenanted() || !p.Sites[1].Tenanted() || p.Sites[1].TenantRecord.Name != "Tenant" {
		t.Fatalf("admin declares a tenant record (%v), or console does not declare Tenant (%+v)", p.Sites[0].Tenanted(), p.Sites[1].TenantRecord)
	}

	return a
}

// TestSiteApplyRendersTheSkeletonsSite pins the new site impulse add site writes: the base
// skeleton's site under the first site's names, with nothing of what the first site's own
// code added, and of the first site's program the schema, the emulator and the shared
// auth's methods alone.
func TestSiteApplyRendersTheSkeletonsSite(t *testing.T) {
	t.Parallel()

	const program = "cmd/generate/resourcegenerator/generator.go"
	t.Run("a first site the author changed: none of it reaches the new site", func(t *testing.T) {
		t.Parallel()

		a := skeletonSiteApp(t, func(t *testing.T, root string) {
			t.Helper()
			writeRooted(t, root, "app/harbor.go", "package app\n\n// Harbor is a handler of the console's own.\nfunc (a *App) Harbor() {}\n")
			rewriteRooted(t, root, "app/app.go", "type App struct {\n", "type App struct {\n\t// harbor is the console's own.\n\tharbor string\n")
			rewriteRooted(t, root, "main.go", "func main() {\n", "// harborHook is the console's own.\nvar harborHook = true\n\nfunc main() {\n")
			writeRooted(t, root, "web/console/src/app/harbor/harbor.component.ts", "export class HarborComponent {}\n")
			rewriteRooted(t, root, "web/package.json", "\"dependencies\": {\n", "\"dependencies\": {\n    \"harbor-charts\": \"1.0.0\",\n")
			rewriteRooted(t, root, program, "\t\tgeneration.WithSpannerEmulatorVersion(", "\t\tgeneration.WithPluralOverrides(map[string]string{\"Harbor\": \"Harbors\"}),\n\t\tgeneration.WithSpannerEmulatorVersion(")
		})
		addPortalSite(t, a)
		for _, rel := range []string{"apps/portal/app/harbor.go", "apps/portal/web/portal/src/app/harbor", "apps/portal/web/bun.lock"} {
			if exists(a, rel) {
				t.Errorf("%s was written: the console's own", rel)
			}
		}
		for rel, refused := range map[string]string{
			"apps/portal/app/app.go":                    "harbor",
			"apps/portal/main.go":                       "harborHook",
			"apps/portal/web/package.json":              "harbor-charts",
			"cmd/generate/portalgenerator/generator.go": "WithPluralOverrides",
		} {
			if got := read(t, a, rel); strings.Contains(got, refused) {
				t.Errorf("%s holds the console's %s", rel, refused)
			}
		}
	})

	t.Run("the first program's schema, emulator and sign-in methods", func(t *testing.T) {
		t.Parallel()

		a := skeletonSiteApp(t, func(t *testing.T, root string) {
			t.Helper()
			rewriteRooted(t, root, program, `[]string{"file://schema/migrations"}`, `[]string{"file://schema/migrations", "file://schema/extra"}`)
			rewriteRooted(t, root, program, `generation.WithSpannerEmulatorVersion("1.5.56")`, `generation.WithSpannerEmulatorVersion("1.5.99")`)
			rewriteRooted(t, root, program, "/pkg/auth/staff\", generation.PasswordMethod())", "/pkg/auth/staff\", generation.PasswordMethod(), generation.GoogleMethod(\"google\"))")
		})
		addPortalSite(t, a)
		got := read(t, a, "cmd/generate/portalgenerator/generator.go")
		for _, want := range []string{
			`[]string{"file://schema/migrations", "file://schema/extra"}`,
			`generation.WithSpannerEmulatorVersion("1.5.99")`,
			`generation.Auth("example.com/acme/beacon/pkg/auth/staff", generation.PasswordMethod(), generation.GoogleMethod("google"))`,
			`generation.GenerateHandlers("apps/portal/app")`,
		} {
			if !strings.Contains(got, want) {
				t.Errorf("the portal's program lacks %s:\n%s", want, got)
			}
		}
	})

	t.Run("a tenanted application: the tenanted site, without the management's pages", func(t *testing.T) {
		t.Parallel()

		a := skeletonSiteApp(t, nil)
		if _, err := (Tenancy{Table: "Tenants"}).Apply(t.Context(), a, &fakeExec{}); err != nil {
			t.Fatalf("Tenancy.Apply() error = %v", err)
		}
		a = mustDiscover(t, a.Root)
		ch := addPortalSite(t, a)
		if got := read(t, a, "cmd/generate/portalgenerator/generator.go"); !strings.Contains(got, "generation.WithConcealedDomains()") || strings.Contains(got, "GenerateIdentity") {
			t.Errorf("the portal's program is not the tenanted one without the management:\n%s", got)
		}
		const start, end = "apps/portal/pkg/resources: the portal site declares no tenant record yet, and the application has one, Tenant, which the console site declares (apps/console/pkg/resources/tenants.go:", "); declare Tenant there as the console site declares it and regenerate (go generate ./...): impulse check holds every site to the same tenant record (options), and impulse add auth refuses an outlet of the portal site until it is declared"
		var lines []string
		for _, line := range ch.Skipped {
			if strings.HasPrefix(line, start) {
				lines = append(lines, line)
			}
		}
		if len(lines) != 1 || !strings.HasSuffix(lines[0], end) {
			t.Errorf("the lines that start %q are %q, want one that ends %q", start, lines, end)
		}
		routes := read(t, a, "apps/portal/web/portal/src/app/app.routes.ts")
		if !strings.Contains(routes, "path: DomainRoutePath,") || strings.Contains(routes, "identityRoutes") || strings.Contains(routes, "tenantsRoute") {
			t.Errorf("the portal's routes are not the tenanted ones without the management's pages:\n%s", routes)
		}
		if got := read(t, a, "apps/portal/app/app.go"); !strings.Contains(got, "TenantRoster") {
			t.Errorf("the portal's App is not the tenanted one:\n%s", got)
		}
	})

	t.Run("a tenanted application whose first site declares no tenant record: the next site is the tenanted one", func(t *testing.T) {
		t.Parallel()

		a := adminBeforeConsole(t, skeletonSiteApp(t, nil), nil)
		ch, err := (Site{Name: "kiosk"}).Apply(t.Context(), a, &fakeExec{})
		if err != nil {
			t.Fatalf("Site.Apply() error = %v", err)
		}
		const start = "apps/kiosk/pkg/resources: the kiosk site declares no tenant record yet, and the application has one, Tenant, which the console site declares (apps/console/pkg/resources/tenants.go:"
		var lines []string
		for _, line := range ch.Skipped {
			if strings.HasPrefix(line, start) {
				lines = append(lines, line)
			}
		}
		if len(lines) != 1 {
			t.Errorf("the lines that start %q are %q, want one", start, lines)
		}
		if got := read(t, a, "cmd/generate/kioskgenerator/generator.go"); !strings.Contains(got, "generation.WithConcealedDomains()") || strings.Contains(got, "GenerateIdentity") {
			t.Errorf("the kiosk's program is not the tenanted one without the management:\n%s", got)
		}
		if routes := read(t, a, "apps/kiosk/web/kiosk/src/app/app.routes.ts"); !strings.Contains(routes, "path: DomainRoutePath,") {
			t.Errorf("the kiosk's routes are not the tenanted ones:\n%s", routes)
		}
		if got := read(t, a, "apps/kiosk/app/app.go"); !strings.Contains(got, "TenantRoster") {
			t.Errorf("the kiosk's App is not the tenanted one:\n%s", got)
		}
	})

	t.Run("a first site not named console: each workspace is named for its own site", func(t *testing.T) {
		t.Parallel()

		a := skeletonSiteApp(t, nil)
		ch, err := (Site{Name: "portal", Existing: "main"}).Apply(t.Context(), a, &fakeExec{})
		if err != nil {
			t.Fatalf("Site.Apply() error = %v", err)
		}
		for _, line := range ch.Skipped {
			if strings.Contains(line, "tenant record") {
				t.Errorf("a line of an application without tenants names a tenant record: %s", line)
			}
		}
		if _, err := (Site{Name: "kiosk"}).Apply(t.Context(), mustDiscover(t, a.Root), &fakeExec{}); err != nil {
			t.Fatalf("Site.Apply() error = %v", err)
		}
		for _, site := range []string{"main", "portal", "kiosk"} {
			want := `"name": "beacon-` + site + `-web"`
			if got := read(t, a, "apps/"+site+"/web/package.json"); !strings.Contains(got, want) {
				t.Errorf("apps/%s/web/package.json lacks %s:\n%s", site, want, got)
			}
		}
	})
}

// TestSiteApplyCallsNothingOfTheSiteTheConsole holds a new site to the skeleton's words
// for any site: no comment of its main package, of the hand-written files of its App and
// its authorization suite, or of its generator program calls its browser application the
// console, and its browser workspace's module boundary, library script and global styles
// do not name the console at all: the boundary is named for the site's own workspace.
func TestSiteApplyCallsNothingOfTheSiteTheConsole(t *testing.T) {
	t.Parallel()

	a := skeletonSiteApp(t, nil)
	addPortalSite(t, a)
	for _, dir := range []string{"apps/portal", "apps/portal/app", "apps/portal/test/authz", "cmd/generate/portalgenerator"} {
		entries, err := os.ReadDir(a.Abs(dir))
		if err != nil {
			t.Fatal(err)
		}
		handWritten := 0
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
				continue
			}
			rel := dir + "/" + e.Name()
			f, err := parser.ParseFile(token.NewFileSet(), a.Abs(rel), nil, parser.ParseComments)
			if err != nil {
				t.Fatal(err)
			}
			if ast.IsGenerated(f) {
				continue
			}
			handWritten++
			for _, cg := range f.Comments {
				text := strings.ToLower(strings.Join(strings.Fields(cg.Text()), " "))
				if strings.Contains(text, "the console") || strings.Contains(text, "console's") {
					t.Errorf("a comment of %s calls the site's browser application the console: %q", rel, cg.Text())
				}
			}
		}
		if handWritten == 0 {
			t.Errorf("%s holds no hand-written Go file to read", dir)
		}
	}
	for _, rel := range []string{"apps/portal/web/go.mod", "apps/portal/web/weblib.sh", "apps/portal/web/portal/src/styles.scss"} {
		if got := read(t, a, rel); strings.Contains(strings.ToLower(got), "console") {
			t.Errorf("%s names the console:\n%s", rel, got)
		}
	}
	if got := read(t, a, "apps/portal/web/go.mod"); !strings.Contains(got, "\nmodule example.com/acme/beacon/apps/portal/web\n") {
		t.Errorf("the portal's module boundary is not named for its own workspace:\n%s", got)
	}
}
