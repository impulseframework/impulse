package transition

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/brand"
	"github.com/impulseframework/impulse/cmd/impulse/internal/jsonedit"
	"github.com/impulseframework/impulse/cmd/impulse/internal/lines"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton"
)

// beaconOptions are the names the applications of these tests are rendered under.
var beaconOptions = skeleton.Options{Candidate: skeleton.Base, ModulePath: "example.com/acme/beacon", Name: "beacon", Auth: "staff"}

// portalOutlet is impulse add outlet portal --prefix portal/api --auth staff.
var portalOutlet = Outlet{Name: "portal", Prefix: "portal/api", Sessions: true, Auth: "staff"}

// addPortal adds the portal outlet to the application and returns it read again.
func addPortal(t *testing.T, a *app.App, outlet Outlet) (*app.App, *Change) {
	t.Helper()

	ch, err := outlet.Apply(t.Context(), a, &fakeExec{})
	if err != nil {
		t.Fatalf("Outlet.Apply() error = %v", err)
	}

	return a, ch
}

// registrations are the three registrations of the portal project: its entry in
// angular.json, its scripts in package.json, and its Procfile process.
func registrations(t *testing.T, a *app.App) []string {
	t.Helper()

	angular, err := jsonedit.Parse([]byte(read(t, a, "web/angular.json")))
	if err != nil {
		t.Fatal(err)
	}
	entry := angular.At("projects", "portal")
	if entry == nil {
		t.Fatal("angular.json has no portal project")
	}
	got := []string{read(t, a, "web/angular.json")[entry.Start:entry.End]}
	pkg, err := jsonedit.Parse([]byte(read(t, a, "web/package.json")))
	if err != nil {
		t.Fatal(err)
	}
	if start := pkg.At("scripts", "start:portal"); start != nil {
		got = append(got, "start:portal: "+start.Str)
	}
	for _, script := range workspaceScripts {
		value := pkg.At("scripts", script)
		if value == nil {
			t.Fatalf("package.json has no %s script", script)
		}
		_, segment, _ := strings.Cut(value.Str, "ng "+script+" portal")
		got = append(got, script+": "+segment)
	}
	for _, entry := range lines.ReadProcfile(read(t, a, "Procfile")).Entries() {
		if entry.Name == "portal" {
			got = append(got, entry.Command)
		}
	}

	return got
}

// TestRemoveOutletTakesTheBrandBack adds the portal outlet to the rendered application and
// removes it again: the main hands the maintenance page the console's brand alone, the
// server's package holds no brand of the portal and no logo of it, the change says so, and
// impulse brand over the result changes neither the main nor the package.
func TestRemoveOutletTakesTheBrandBack(t *testing.T) {
	t.Parallel()

	a, _ := addPortal(t, renderedApp(t, &beaconOptions, nil), portalOutlet)
	ch, err := RemoveOutlet{Name: "portal"}.Apply(t.Context(), mustDiscover(t, a.Root), &fakeExec{})
	if err != nil {
		t.Fatalf("RemoveOutlet.Apply() error = %v", err)
	}
	wantHolds(t, a, "main.go", `maintenance.Brands{"/": brand.Console()}`)
	if got := read(t, a, "pkg/brand/brand.go"); strings.Contains(got, "Portal") {
		t.Errorf("pkg/brand/brand.go still declares the portal's brand:\n%s", got)
	}
	if exists(a, "pkg/brand/portal.png") {
		t.Error("pkg/brand/portal.png is still there, the logo of a brand whose browser application is gone")
	}
	wantDid(t, ch, "main.go: no longer hands the maintenance page brand.Portal() under /portal, the brand of a browser application that is gone")

	main, server := read(t, a, "main.go"), read(t, a, "pkg/brand/brand.go")
	if _, err := brand.Apply(t.Context(), mustDiscover(t, a.Root), &fakeExec{}); err != nil {
		t.Fatalf("brand.Apply() error = %v", err)
	}
	if got := read(t, a, "main.go"); got != main {
		t.Errorf("impulse brand changed main.go after the removal (-want +got):\n%s", cmp.Diff(main, got))
	}
	if got := read(t, a, "pkg/brand/brand.go"); got != server {
		t.Errorf("impulse brand changed pkg/brand/brand.go after the removal (-want +got):\n%s", cmp.Diff(server, got))
	}
}

// TestOutletRendersTheSkeletonsProject pins the browser project impulse add outlet writes:
// the base skeleton's browser project rendered for the application's names, with the
// outlet's prefix, base path and name, whatever the application's console holds.
func TestOutletRendersTheSkeletonsProject(t *testing.T) {
	t.Parallel()

	t.Run("the skeleton's project with the outlet's prefix, base path and names", func(t *testing.T) {
		t.Parallel()

		a, _ := addPortal(t, renderedApp(t, &beaconOptions, nil), portalOutlet)
		// The skeleton's console as impulse new renders it for the application's names,
		// titled for the application and the outlet.
		titled := beaconOptions
		titled.Title = "Beacon Portal"
		skeletonApp := renderedApp(t, &titled, nil)
		rewrites := append(moveRewrites("api", "/", "portal/api", "/portal"), projectRewrites("web", "console", "portal")...)
		want := map[string]string{}
		for rel, text := range projectFiles(t, skeletonApp, "web/console") {
			if strings.HasPrefix(path.Base(rel), "zz_gen_") {
				continue
			}
			for _, r := range rewrites {
				text = strings.ReplaceAll(text, r.old, r.new)
			}
			want["web/portal/"+strings.TrimPrefix(rel, "web/console/")] = text
		}
		got := projectFiles(t, a, "web/portal")
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("the portal project is not the skeleton's console with the outlet's names (-want +got):\n%s", diff)
		}
		if got := read(t, a, "web/portal/src/styles.scss"); !strings.Contains(got, "/* Global styles for this browser application. */") {
			t.Errorf("the portal's global styles do not say they are this browser application's:\n%s", got)
		}
		word := regexp.MustCompile(`\bconsole\b`)
		for rel, text := range got {
			for _, line := range strings.Split(text, "\n") {
				if word.MatchString(strings.ReplaceAll(line, "console.error", "")) {
					t.Errorf("%s names the console: %s", rel, line)
				}
			}
		}
	})

	t.Run("the outlet's brand is written for the server and handed to the main under its mount", func(t *testing.T) {
		t.Parallel()

		a, ch := addPortal(t, renderedApp(t, &beaconOptions, nil), portalOutlet)
		wantHolds(t, a, "main.go", `maintenance.Brands{"/": brand.Console(), "/portal": brand.Portal()}`)
		wantHolds(t, a, "pkg/brand/brand.go", "const PortalName = \"Beacon Portal\"\n", "func Portal() maintenance.Brand {\n")
		if !exists(a, "pkg/brand/portal.png") {
			t.Error("pkg/brand/portal.png is not there: the server shows no logo of the portal's")
		}
		wantDid(t, ch, "main.go: hands the maintenance page the brand of web/portal under /portal (brand.Portal())")
	})

	t.Run("the project is named for the application and the outlet, and the console keeps its name", func(t *testing.T) {
		t.Parallel()

		a, ch := addPortal(t, renderedApp(t, &beaconOptions, nil), portalOutlet)
		slots := map[string]string{
			"brand.json":                                    `"name": "%s",`,
			"public/manifest.webmanifest":                   `"short_name": "%s"`,
			"src/index.html":                                "<title>%s</title>",
			"src/app/app.component.ts":                      "title = '%s';",
			"src/app/brand.ts":                              "export const brandName = '%s';",
			"src/app/components/login/login.component.html": "<mat-card-title>%s</mat-card-title>",
		}
		for rel, slot := range slots {
			if got, want := read(t, a, "web/portal/"+rel), fmt.Sprintf(slot, "Beacon Portal"); !strings.Contains(got, want) {
				t.Errorf("web/portal/%s lacks %s:\n%s", rel, want, got)
			}
			if got, want := read(t, a, "web/console/"+rel), fmt.Sprintf(slot, "Beacon"); !strings.Contains(got, want) {
				t.Errorf("web/console/%s lacks %s:\n%s", rel, want, got)
			}
		}
		if got := read(t, a, "web/portal/public/manifest.webmanifest"); !strings.Contains(got, `"name": "Beacon Portal"`) {
			t.Errorf("the portal's manifest is not named Beacon Portal:\n%s", got)
		}
		if !slices.ContainsFunc(ch.Did, func(did string) bool {
			return strings.HasPrefix(did, "web/portal: ") && strings.Contains(did, "under the name Beacon Portal,")
		}) {
			t.Errorf("no did line names the portal project Beacon Portal: %q", ch.Did)
		}
	})

	t.Run("a console the application changed is not carried", func(t *testing.T) {
		t.Parallel()

		untouched, _ := addPortal(t, renderedApp(t, &beaconOptions, nil), portalOutlet)
		changed := renderedApp(t, &beaconOptions, func(root string) {
			edit := func(rel string, change func(string) string) {
				abs := filepath.Join(root, filepath.FromSlash(rel))
				data, err := os.ReadFile(abs)
				if err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(abs, []byte(change(string(data))), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			replace := func(old, replacement string) func(string) string {
				return func(text string) string {
					if !strings.Contains(text, old) {
						t.Fatalf("the skeleton no longer holds %q", old)
					}

					return strings.Replace(text, old, replacement, 1)
				}
			}
			edit("web/console/src/index.html", replace("<title>Beacon</title>", "<title>Harbor Lights</title>"))
			edit("web/console/src/app/harbor.component.ts", func(string) string { return "export class HarborComponent {}\n" })
			edit("web/console/src/app/app.routes.ts", replace("export const routes", "// The harbor's own route.\nexport const harborPath = 'harbor';\n\nexport const routes"))
			edit("web/console/public/harbor.svg", func(string) string { return "<svg></svg>\n" })
			edit("web/package.json", replace(`"start:console": "ng serve console --no-hmr"`, `"start:console": "ng serve console --no-hmr --open"`))
			edit("web/angular.json", replace(`"maximumWarning": "`, `"maximumWarning": "9`))
			edit("Procfile", replace("bun run start:console'", "bun run start:console --verbose'"))
		})
		changed, _ = addPortal(t, changed, portalOutlet)

		if diff := cmp.Diff(projectFiles(t, untouched, "web/portal"), projectFiles(t, changed, "web/portal")); diff != "" {
			t.Errorf("the portal project follows the changed console (-untouched +changed):\n%s", diff)
		}
		if diff := cmp.Diff(registrations(t, untouched), registrations(t, changed)); diff != "" {
			t.Errorf("the portal's registrations follow the changed console (-untouched +changed):\n%s", diff)
		}
	})

	t.Run("a tenanted application: the tenanted routes and menu file", func(t *testing.T) {
		t.Parallel()

		a := renderedApp(t, &beaconOptions, nil)
		if _, err := (Tenancy{Table: "Tenants"}).Apply(t.Context(), a, &fakeExec{}); err != nil {
			t.Fatalf("Tenancy.Apply() error = %v", err)
		}
		tenanted, err := rediscover(a)
		if err != nil {
			t.Fatal(err)
		}
		tenanted, _ = addPortal(t, tenanted, portalOutlet)
		for _, file := range []string{appRoutesFile, appMenusFile} {
			console, portal := read(t, tenanted, "web/console/src/"+file), read(t, tenanted, "web/portal/src/"+file)
			if !strings.Contains(portal, "tenantGuard") && file == appRoutesFile {
				t.Errorf("the portal's %s has no tenantGuard:\n%s", file, portal)
			}
			if diff := cmp.Diff(console, portal); diff != "" {
				t.Errorf("the portal's %s is not the tenanted console's (-console +portal):\n%s", file, diff)
			}
		}
	})

	t.Run("an auth whose directory gives every role: no invite method in the dialogs' test", func(t *testing.T) {
		t.Parallel()

		a := renderedApp(t, &beaconOptions, func(root string) {
			program := filepath.Join(root, "cmd", "generate", "resourcegenerator", "generator.go")
			data, err := os.ReadFile(program)
			if err != nil {
				t.Fatal(err)
			}
			text := strings.Replace(string(data), "/pkg/auth/staff\", generation.PasswordMethod())", "/pkg/auth/staff\", generation.GoogleMethod(\"google\").SyncsRoles())", 1)
			if text == string(data) {
				t.Fatal("the skeleton's program no longer declares the staff auth's password method")
			}
			if err := os.WriteFile(program, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		})
		a, ch := addPortal(t, a, Outlet{Name: "portal", Prefix: "portal/api", Sessions: true})
		if spec := read(t, a, "web/console/src/"+appDialogsSpecFile); !strings.Contains(spec, "InviteStaffUser") {
			t.Fatalf("the console's dialogs' test names no invite method, so this case shows nothing:\n%s", spec)
		}
		if spec := read(t, a, "web/portal/src/"+appDialogsSpecFile); strings.Contains(spec, "InviteStaffUser") {
			t.Errorf("the portal's dialogs' test names the invite method:\n%s", spec)
		}
		if spec := read(t, a, "web/portal/src/"+appMenusSpecFile); strings.Contains(spec, "'Break glass'") {
			t.Errorf("the portal's menu test expects the Break glass page:\n%s", spec)
		}
		want := "web/portal/src/" + appDialogsSpecFile + ": written again without its test of the dialog that invites a person: the staff auth's directory gives every role, so the generator writes no method that invites a person, and the base's test names one"
		if !strings.Contains(strings.Join(ch.Did, "\n"), want) {
			t.Errorf("Did lacks %q:\n%s", want, strings.Join(ch.Did, "\n"))
		}
	})
}
