package transition

import (
	"go/format"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/go-playground/errors/v5"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/names"
)

// The flat site's hand-written files in the base's shape, minimal. The main package
// imports pkg/config beside pkg/router: the promotion moves the router under
// apps/console/pkg/router, which sorts before pkg/config, so the import block's order
// flips under the rewrite.
const (
	siteMain = `// main serves beacon.
package main

import (
	"example.com/acme/beacon/app"
	"example.com/acme/beacon/pkg/config"
	"example.com/acme/beacon/pkg/router"
)

func main() {
	conf, _ := config.NewSiteConfiguration(nil)
	_ = router.New(app.New(conf))
}
`
	siteApp = `// Package app contains the http handlers for beacon.
package app

import (
	"example.com/acme/beacon/pkg/auth/staff"
	"example.com/acme/beacon/pkg/router"
)

type Configurer interface {
	Staff() *staff.Auth
	ConsoleDist() string
}

type App struct {
	consoleDist string
	collection  any
}

func New(cfg Configurer) *App { return &App{consoleDist: cfg.ConsoleDist(), collection: router.Collection()} }
`
	siteRouter = `package router

import "example.com/acme/beacon/app"

func New(a *app.App) any { return generatedRoutes(a) }
`
	siteLevel = `package config

// SiteConfiguration is the third level: the served site.
type SiteConfiguration struct {
	env *siteConfig
}

func NewSiteConfiguration(ctx any) (*SiteConfiguration, error) {
	return &SiteConfiguration{}, nil
}

func (c *SiteConfiguration) ConsoleDist() string {
	return c.env.ConsoleDist
}

type siteConfig struct {
	Port        string ` + "`" + `env:"PORT,default=8080"` + "`" + `
	ConsoleDist string ` + "`" + `env:"APP_CONSOLE_DIST,default=web/dist/console"` + "`" + `
}
`
	siteDeploy = `package deploy

import (
	"context"

	"github.com/impulseframework/impulse/access"
)

func CheckRoles(ctx context.Context, client *access.Client, name string) error {
	_, err := client.CheckPolicy(ctx)

	return err
}
`
	siteAuthz = `package authz

import (
	"example.com/acme/beacon/app"
	"example.com/acme/beacon/pkg/router"
)

var _ = router.New
var _ = app.New
`
	siteEnv = `# --- site: the served site ---
export PORT=8090
# export APP_CONSOLE_DIST=web/dist/console
`
	siteProcfile = `spanner: podman run --rm -p 127.0.0.1:${SPANNER_EMULATOR_PORT}:9010 gcr.io/cloud-spanner-emulator/emulator:1.5.56
server: bash -c 'for i in {1..300}; do (echo > /dev/tcp/127.0.0.1/${SPANNER_EMULATOR_PORT}) >/dev/null 2>&1 && break || sleep 0.1; done; go run ./cmd/bootstrap && go run .'
console: bash -c 'for i in {1..600}; do (echo > /dev/tcp/127.0.0.1/${PORT}) >/dev/null 2>&1 && break || sleep 0.5; done; cd web && bun install && API_PORT=${PORT} env -u PORT bun run start:console'
`
)

// siteData is the flat data level handing the staff auth the one router's collection.
func siteData() string {
	text := strings.Replace(authConfig, "\t\"example.com/acme/beacon/pkg/auth/staff\"\n", "\t\"example.com/acme/beacon/pkg/auth/staff\"\n\t\"example.com/acme/beacon/pkg/router\"\n", 1)

	return strings.Replace(text, "staff.Settings{CookieKey: cookieKey}", "staff.Settings{Collection: router.Collection(), CookieKey: cookieKey}", 1)
}

// flatSite is the beacon application with a flat site's hand-written files.
func flatSite(t *testing.T) *app.App {
	t.Helper()

	return beacon(t, flatSiteFiles(t))
}

// generatedRouterSite is the beacon application with a flat site whose router package is
// generated code alone, as a skeleton's pkg/router is: no hand-written file for add site
// to copy, while the main package and the authorization harness import the package.
func generatedRouterSite(t *testing.T) *app.App {
	t.Helper()

	a := beacon(t, flatSiteFiles(t))
	if err := os.Remove(a.Abs("pkg/router/router.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.Abs("pkg/router/zz_gen_router.go"), []byte("package router\n\nimport \"example.com/acme/beacon/app\"\n\nfunc New(a *app.App) any { return generatedRoutes(a) }\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	return mustDiscover(t, a.Root)
}

// flatSiteFiles is the flat site's file set over the auth's.
func flatSiteFiles(t *testing.T) map[string]string {
	t.Helper()

	files := authFiles(t)
	files["main.go"] = siteMain
	files["app/app.go"] = siteApp
	files["pkg/router/router.go"] = siteRouter
	files["pkg/router/zz_gen_routes.go"] = "package router\n\nfunc generatedRoutes(any) any { return nil }\n"
	files["pkg/config/site.go"] = siteLevel
	files["pkg/config/data.go"] = siteData()
	files["pkg/deploy/deploy.go"] = siteDeploy
	files["test/authz/harness_test.go"] = siteAuthz
	files["test/authz/zz_gen_authz_test.go"] = "package authz\n"
	files[".envrc.template"] = siteEnv
	files["Procfile"] = siteProcfile
	files["web/go.mod"] = "module example.com/acme/beacon/web\n\ngo 1.26\n"
	files["web/console/src/app/core/service/zz_gen_resources.ts"] = "// generated\n"
	files["web/console/src/main.ts"] = "// main\n"
	files["web/.yalc/@impulseframework/resource/package.json"] = "{}\n"
	files["web/bun.lock"] = "{\n  \"workspaces\": {\n    \"\": {\n      \"name\": \"beacon-web\",\n    },\n  },\n}\n"

	return files
}

// siteRegenerated is the command sequence add site runs: bun asked for, the new site's
// browser packages installed, the new site's generate program alone, so its router package
// exists, then the module is made whole, then everything is regenerated.
func siteRegenerated(site string) []string {
	return append([]string{"bun --version", "bun install", "go run ./" + site + "generator"}, regenerated...)
}

func TestSiteValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		site    Site
		wantErr string
	}{
		{name: "promotion", site: Site{Name: "portal", Existing: "console"}},
		{name: "the longest name allowed", site: Site{Name: strings.Repeat("s", 25), Existing: "console"}},
		{name: "promotion without --existing", site: Site{Name: "portal"}, wantErr: "--existing is required"},
		{name: "a bad name", site: Site{Name: "Portal", Existing: "console"}, wantErr: `site name "Portal": ` + names.SiteGuidance},
		{name: "a bad name is refused before --existing is missed", site: Site{Name: "Portal"}, wantErr: `site name "Portal": ` + names.SiteGuidance},
		{name: "a hyphenated name", site: Site{Name: "my-site", Existing: "console"}, wantErr: `site name "my-site": ` + names.SiteGuidance},
		{name: "a name over the cap", site: Site{Name: strings.Repeat("s", 26), Existing: "console"}, wantErr: "is 26 characters, and 25 is the most a site name may take"},
		{name: "a bad existing name", site: Site{Name: "portal", Existing: "Console"}, wantErr: `site name "Console": ` + names.SiteGuidance},
		{name: "an existing name over the cap", site: Site{Name: "portal", Existing: strings.Repeat("c", 26)}, wantErr: "is 26 characters, and 25 is the most a site name may take"},
		{name: "the same name twice", site: Site{Name: "portal", Existing: "portal"}, wantErr: "names the new site too"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tt.site.Validate(flatSite(t))
			switch {
			case tt.wantErr == "" && err != nil:
				t.Errorf("Validate() error = %v", err)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Errorf("Validate() error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestSiteApplyPromotes(t *testing.T) {
	t.Parallel()

	a := flatSite(t)
	exec := &fakeExec{}
	ch, err := Site{Name: "portal", Existing: "console"}.Apply(t.Context(), a, exec)
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if len(ch.Skipped) != 2 {
		t.Errorf("Skipped = %q, want the integration suite and the deployment notes only", ch.Skipped)
	}

	// The flat site moved under apps/console and its imports followed.
	for _, rel := range []string{
		"apps/console/main.go", "apps/console/app/app.go", "apps/console/pkg/router/router.go", "apps/console/pkg/router/zz_gen_routes.go",
		"apps/console/pkg/resources/doc.go", "apps/console/test/authz/harness_test.go", "apps/console/web/angular.json", "apps/console/web/console/src/main.ts",
		"cmd/generate/consolegenerator/main.go", "pkg/config/site.go", "pkg/sharedresources/sharedresources.go", "cmd/generate/sharedgenerator/main.go",
	} {
		if _, err := os.Stat(a.Abs(rel)); err != nil {
			t.Errorf("%s: missing after the promotion", rel)
		}
	}
	for _, rel := range []string{"main.go", "app", "pkg/router", "pkg/resources", "test/authz", "web", "cmd/generate/resourcegenerator"} {
		if _, err := os.Stat(a.Abs(rel)); err == nil {
			t.Errorf("%s: still at the root after the promotion", rel)
		}
	}
	main := read(t, a, "apps/console/main.go")
	for _, want := range []string{`"example.com/acme/beacon/apps/console/app"`, `"example.com/acme/beacon/apps/console/pkg/router"`, `"example.com/acme/beacon/pkg/config"`, "config.NewSiteConfiguration("} {
		if !strings.Contains(main, want) {
			t.Errorf("apps/console/main.go lacks %q:\n%s", want, main)
		}
	}
	// Every Go file the promotion rewrote is written as gofmt leaves it: the moved
	// packages' imports now sort elsewhere in their blocks.
	if want := "import (\n\t\"example.com/acme/beacon/apps/console/app\"\n\t\"example.com/acme/beacon/apps/console/pkg/router\"\n\t\"example.com/acme/beacon/pkg/config\"\n)\n"; !strings.Contains(main, want) {
		t.Errorf("apps/console/main.go's import block is not sorted:\n%s", main)
	}
	for _, rel := range []string{
		"apps/console/main.go", "apps/console/app/app.go", "apps/console/pkg/router/router.go", "apps/console/test/authz/harness_test.go",
		"apps/portal/main.go", "apps/portal/app/app.go", "apps/portal/test/authz/harness_test.go",
		"cmd/generate/consolegenerator/main.go", "cmd/generate/portalgenerator/generator.go", "pkg/config/data.go", "pkg/deploy/deploy.go",
	} {
		assertFormatted(t, a, rel)
	}
	if got := read(t, a, "apps/console/web/go.mod"); !strings.Contains(got, "module example.com/acme/beacon/apps/console/web\n") {
		t.Errorf("web boundary module = %q", got)
	}

	// The generator program is the console site's.
	gen := read(t, a, "cmd/generate/consolegenerator/main.go")
	for _, want := range []string{`"apps/console/pkg/resources"`, `GenerateHandlers("apps/console/app")`, `GenerateRoutes("apps/console/pkg/router", "api")`, `GenerateHandlerTests("apps/console/test/authz")`, `GenerateTypescript("apps/console/web/console/src/app/core/service"`} {
		if !strings.Contains(gen, want) {
			t.Errorf("consolegenerator lacks %q:\n%s", want, gen)
		}
	}
	if got := read(t, a, "cmd/generate/generate.go"); !strings.Contains(got, "//go:generate go run ./consolegenerator\n//go:generate go run ./portalgenerator\n//go:generate go run ./sharedgenerator\n") {
		t.Errorf("generate.go = %q", got)
	}

	// The site level.
	site := read(t, a, "pkg/config/site.go")
	for _, want := range []string{"type SiteConfiguration struct", "func NewSiteConfiguration(", "func (c *SiteConfiguration) Dist() string {\n\treturn c.env.Dist\n}", `env:"APP_DIST,required"`} {
		if !strings.Contains(site, want) {
			t.Errorf("site.go lacks %q:\n%s", want, site)
		}
	}
	if appGo := read(t, a, "apps/console/app/app.go"); !strings.Contains(appGo, "Dist() string") || strings.Contains(appGo, "consoleDist") {
		t.Errorf("app.go = %q", appGo)
	}
	// The App's own use of its router's collection, for its session masks, is the site's
	// and stays: the union is the data level's.
	if appGo := read(t, a, "apps/console/app/app.go"); !strings.Contains(appGo, "collection: router.Collection()") || !strings.Contains(appGo, "\t\"example.com/acme/beacon/apps/console/pkg/router\"\n") {
		t.Errorf("apps/console/app/app.go lost its own router's collection:\n%s", appGo)
	}

	// The union and the shared generator cover both sites.
	data := read(t, a, "pkg/config/data.go")
	for _, want := range []string{`consolerouter "example.com/acme/beacon/apps/console/pkg/router"`, `portalrouter "example.com/acme/beacon/apps/portal/pkg/router"`, "\tcollection, err := Collection()\n\tif err != nil {\n\t\treturn nil, err\n\t}\n\n\tstaffAuth, err := staff.New(ctx, spannerClient, &staff.Settings{Collection: collection, CookieKey: cookieKey})", `"github.com/impulseframework/impulse/access"`, `"github.com/go-playground/errors/v5"`, "access.UnionCollection(consolerouter.Collection(), portalrouter.Collection())"} {
		if !strings.Contains(data, want) {
			t.Errorf("data.go lacks %q:\n%s", want, data)
		}
	}
	shared := read(t, a, "cmd/generate/sharedgenerator/generator.go")
	for _, want := range []string{`"pkg/sharedresources"`, `GenerateTypescript("apps/console/web/console/src/app/core/service/shared"`, `GenerateTypescript("apps/portal/web/portal/src/app/core/service/shared"`, `WithSpannerEmulatorVersion("1.5.56")`} {
		if !strings.Contains(shared, want) {
			t.Errorf("sharedgenerator lacks %q:\n%s", want, shared)
		}
	}

	// The portal site, the skeleton's: its router is generated code alone.
	for _, rel := range []string{"apps/portal/main.go", "apps/portal/app/app.go", "apps/portal/pkg/resources/resources.go", "apps/portal/test/authz/harness_test.go", "apps/portal/web/angular.json", "apps/portal/web/portal/src/main.ts", "cmd/generate/portalgenerator/main.go", "cmd/generate/portalgenerator/generator.go", "apps/portal/web/portal/src/app/core/service/shared"} {
		if _, err := os.Stat(a.Abs(rel)); err != nil {
			t.Errorf("%s: missing", rel)
		}
	}
	for _, rel := range []string{"apps/portal/pkg/router/zz_gen_routes.go", "apps/portal/test/authz/zz_gen_authz_test.go", "apps/portal/web/.yalc", "apps/portal/web/portal/src/app/core/service/zz_gen_resources.ts"} {
		if _, err := os.Stat(a.Abs(rel)); err == nil {
			t.Errorf("%s: copied, but generated files and attachments are not copied", rel)
		}
	}
	portalMain := read(t, a, "apps/portal/main.go")
	if !strings.Contains(portalMain, `"example.com/acme/beacon/apps/portal/app"`) || strings.Contains(portalMain, "apps/console") {
		t.Errorf("apps/portal/main.go = %q", portalMain)
	}
	if got := read(t, a, "apps/portal/pkg/resources/resources.go"); !strings.Contains(got, "the portal site") || !strings.Contains(got, "func defaultConfig() resource.Config") {
		t.Errorf("portal resources.go = %q", got)
	}
	portalGen := read(t, a, "cmd/generate/portalgenerator/generator.go")
	for _, want := range []string{`"apps/portal/pkg/resources"`, `GenerateHandlers("apps/portal/app")`, `GenerateTypescript("apps/portal/web/portal/src/app/core/service"`} {
		if !strings.Contains(portalGen, want) {
			t.Errorf("portalgenerator lacks %q:\n%s", want, portalGen)
		}
	}
	angular := read(t, a, "apps/portal/web/angular.json")
	for _, want := range []string{`"portal": {`, `"root": "portal"`, `"sourceRoot": "portal/src"`, `"port": 4301`, `"buildTarget": "portal:build:development"`} {
		if !strings.Contains(angular, want) {
			t.Errorf("portal angular.json lacks %q", want)
		}
	}
	// The scripts are renamed for the project, the test script with its flags kept, and the
	// spec tsconfig came along with the project copy.
	pkg := read(t, a, "apps/portal/web/package.json")
	for _, want := range []string{`"start:portal": "ng serve portal --no-hmr"`, `"test": "ng test portal --watch=false"`} {
		if !strings.Contains(pkg, want) {
			t.Errorf("portal package.json lacks %s:\n%s", want, pkg)
		}
	}
	if _, err := os.Stat(a.Abs("apps/portal/web/portal/tsconfig.spec.json")); err != nil {
		t.Errorf("the portal site's spec tsconfig: %v", err)
	}
	// Each site's workspace is named for it, in the manifest and the lockfile alike. The
	// portal takes no lock file of its console's: the install writes its own.
	for rel, want := range map[string]string{
		"apps/console/web/package.json": `"name": "beacon-console-web"`,
		"apps/console/web/bun.lock":     `"name": "beacon-console-web"`,
		"apps/portal/web/package.json":  `"name": "beacon-portal-web"`,
	} {
		if got := read(t, a, rel); !strings.Contains(got, want) {
			t.Errorf("%s lacks %s:\n%s", rel, want, got)
		}
	}
	if exists(a, "apps/portal/web/bun.lock") {
		t.Error("apps/portal/web/bun.lock was written, and no install wrote it")
	}

	// The processes and the environment.
	procfile := read(t, a, "Procfile")
	for _, want := range []string{
		"console: bash -c 'for i in {1..300}; do (echo > /dev/tcp/127.0.0.1/${SPANNER_EMULATOR_PORT}) >/dev/null 2>&1 && break || sleep 0.1; done; go run ./cmd/bootstrap && APP_SERVICE_NAME=console PORT=8090 APP_DIST=apps/console/web/dist/console go run ./apps/console'\n",
		"console-web: bash -c 'for i in {1..600}; do (echo > /dev/tcp/127.0.0.1/8090) >/dev/null 2>&1 && break || sleep 0.5; done; cd apps/console/web && bun install && API_PORT=8090 env -u PORT bun run start:console'\n",
		"portal: bash -c 'for i in {1..300}; do (echo > /dev/tcp/127.0.0.1/8090) >/dev/null 2>&1 && break || sleep 0.1; done; APP_SERVICE_NAME=portal PORT=8091 APP_PUBLIC_URL=http://127.0.0.1:4301 APP_DIST=apps/portal/web/dist/portal go run ./apps/portal'\n",
		"portal-web: bash -c 'for i in {1..600}; do (echo > /dev/tcp/127.0.0.1/8091) >/dev/null 2>&1 && break || sleep 0.5; done; cd apps/portal/web && bun install && API_PORT=8091 env -u PORT bun run start:portal'\n",
	} {
		if !strings.Contains(procfile, want) {
			t.Errorf("Procfile lacks %q:\n%s", want, procfile)
		}
	}
	env := read(t, a, ".envrc.template")
	if strings.Contains(env, "export PORT=8090") || !strings.Contains(env, "# export PORT=\n") || !strings.Contains(env, "# export APP_DIST=\n") || !strings.Contains(env, "# --- site: one served site") {
		t.Errorf(".envrc.template = %q", env)
	}

	// The CI workflow is rewritten from the code with a browser job per site.
	workflow := read(t, a, ".github/workflows/ci.yml")
	for _, want := range []string{"\n  angular-console:\n", "\n  angular-portal:\n", "working-directory: apps/console/web\n", "working-directory: apps/portal/web\n"} {
		if !strings.Contains(workflow, want) {
			t.Errorf("ci.yml lacks %q", want)
		}
	}
	if strings.Contains(workflow, "angular-web:") {
		t.Errorf("ci.yml still carries the flat workspace's job:\n%s", workflow)
	}
	if !slices.Contains(ch.Did, ".github/workflows/ci.yml: rewritten from the code (an angular-portal job for apps/portal/web)") {
		t.Errorf("Did lacks the workflow rewrite: %q", ch.Did)
	}

	// The profile reads two sites.
	after, err := app.Discover(a.Root)
	if err != nil {
		t.Fatal(err)
	}
	p := after.Profile()
	if p.Layout != app.LayoutSites || len(p.Sites) != 2 || p.Sites[0].Name != "console" || p.Sites[1].Name != "portal" || len(p.Shared) != 1 {
		t.Errorf("profile = %+v", p)
	}
	if want := siteRegenerated("portal"); !slices.Equal(want, exec.calls) {
		t.Errorf("exec calls = %q, want %q", exec.calls, want)
	}
}

// TestSiteApplyPromotesEveryAuth: a data level that constructs two auths, each handed the
// one router's collection as impulse add auth leaves it, hands both the union.
func TestSiteApplyPromotesEveryAuth(t *testing.T) {
	t.Parallel()

	files := flatSiteFiles(t)
	files["pkg/config/data.go"] = strings.Replace(siteData(), "\treturn &DataConfiguration{", "\tsecond, err := staff.New(ctx, spannerClient, &staff.Settings{Collection: router.Collection(), CookieKey: cookieKey})\n\tif err != nil {\n\t\treturn nil, err\n\t}\n\t_ = second\n\n\treturn &DataConfiguration{", 1)
	a := beacon(t, files)
	if _, err := (Site{Name: "portal", Existing: "console"}).Apply(t.Context(), a, &fakeExec{}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	data := read(t, a, "pkg/config/data.go")
	if got := strings.Count(data, "&staff.Settings{Collection: collection, CookieKey: cookieKey}"); got != 2 || strings.Contains(data, "Collection: router.Collection()") {
		t.Errorf("%d of the two auths take the union, want both, and none the router package the promotion aliased:\n%s", got, data)
	}
}

// TestSiteApplyPromotesIdentityTree pins what the promotion does with the tree the
// generator writes each auth's management into: it moves under the first site with the
// site's other packages, every import of its packages follows, and the first site's
// program names it there. The new site takes none of it: an auth's package builds its
// identity client from one tree, so one program generates an auth's management, and the
// copy is laid in without the option, without the code that names the tree, and without
// the pages.
func TestSiteApplyPromotesIdentityTree(t *testing.T) {
	t.Parallel()

	files := managedSiteFiles(t)
	const routes = "web/console/src/app/app.routes.ts"
	files[routes] = "import { identityRoutes } from '@impulseframework/resource-angular/identity-pages';\n\nexport const routes = [\n  // The staff's accounts.\n  ...identityRoutes(api, meta, { auth: 'Staff', scope: 'global' }),\n  { path: '**', redirectTo: 'dashboard' },\n];\n"
	const menus = "web/console/src/app/app.menus.ts"
	files[menus] = "import { identityMenuPages } from '@impulseframework/resource-angular/identity-pages';\n\nexport const appMenus = [\n  {\n    label: 'System',\n    groups: [\n      {\n        entries: [\n          // The staff's accounts.\n          ...identityMenuPages(api, meta, { auth: 'Staff', scope: 'global' }),\n        ],\n      },\n    ],\n  },\n];\n"
	a := beacon(t, files)
	ch, err := Site{Name: "portal", Existing: "console"}.Apply(t.Context(), a, &fakeExec{})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}

	for _, rel := range []string{"apps/console/pkg/identity/internal/staffresources/resources.go", "apps/console/pkg/identity/staffidentity/client.go", "apps/console/pkg/identity/staffhandlers/handlers.go"} {
		if _, err := os.Stat(a.Abs(rel)); err != nil {
			t.Errorf("%s: missing after the promotion", rel)
		}
	}
	if _, err := os.Stat(a.Abs("pkg/identity")); err == nil {
		t.Error("pkg/identity: still at the root after the promotion")
	}
	for rel, want := range map[string]string{
		"apps/console/pkg/identity/staffidentity/client.go":   `"example.com/acme/beacon/apps/console/pkg/identity/internal/staffresources"`,
		"apps/console/pkg/identity/staffhandlers/handlers.go": `"example.com/acme/beacon/apps/console/pkg/identity/staffidentity"`,
		"apps/console/app/identity.go":                        `"example.com/acme/beacon/apps/console/pkg/identity/staffidentity"`,
		"cmd/generate/consolegenerator/main.go":               `generation.GenerateIdentity("apps/console/pkg/identity")`,
		"apps/console/web/console/src/app/app.routes.ts":      "...identityRoutes(api, meta, { auth: 'Staff', scope: 'global' }),",
		"apps/console/web/console/src/app/app.menus.ts":       "...identityMenuPages(api, meta, { auth: 'Staff', scope: 'global' }),",
	} {
		if got := read(t, a, rel); !strings.Contains(got, want) {
			t.Errorf("%s lacks %s:\n%s", rel, want, got)
		}
	}

	// The new site: no tree, no option, nothing that names the first site's tree, no pages.
	for _, rel := range []string{"apps/portal/pkg/identity", "apps/portal/app/identity.go"} {
		if _, err := os.Stat(a.Abs(rel)); err == nil {
			t.Errorf("%s: laid into the new site, which serves none of the management", rel)
		}
	}
	program := read(t, a, "cmd/generate/portalgenerator/generator.go")
	if strings.Contains(program, "GenerateIdentity") || strings.Contains(program, "The management of the auth's people.") {
		t.Errorf("the portal site's program still generates the management, or keeps the option's comment:\n%s", program)
	}
	if !strings.Contains(program, `generation.GenerateHandlers("apps/portal/app"),`) {
		t.Errorf("the portal site's program lost an option beside the one removed:\n%s", program)
	}
	// The portal's routes and menu file are the skeleton's, without the pages of the
	// management, whatever the console's place.
	for rel, refused := range map[string]string{"apps/portal/web/portal/src/app/app.routes.ts": "identityRoutes", "apps/portal/web/portal/src/app/app.menus.ts": "identityMenuPages"} {
		if got := read(t, a, rel); strings.Contains(got, refused) || strings.Contains(got, "@impulseframework/resource-angular/identity-pages") {
			t.Errorf("%s asks for the management's pages:\n%s", rel, got)
		}
	}
	did := strings.Join(ch.Did, "\n")
	for _, want := range []string{
		"apps/portal: the portal site serves none of the management of the auths' people: the console site's program generates it into apps/console/pkg/identity, an auth's package builds its identity client from that one tree, and the site is laid in without what names it (StaffIdentity)",
		"apps/portal/web/portal/src/app/app.routes.ts: without the pages of the auths' generated management (the identityRoutes spreads",
		"apps/portal/web/portal/src/app/app.menus.ts: without the pages of the auths' generated management (the identityMenuPages spreads",
	} {
		if !strings.Contains(did, want) {
			t.Errorf("Did lacks %q:\n%s", want, did)
		}
	}
	for _, h := range ch.Handed {
		if strings.Contains(h.What, "still calls") {
			t.Errorf("Handed names a call the tool took out: %+v", h)
		}
	}
}

// managedSiteFiles is the flat site's file set with a program that generates the
// management of the auth's people into pkg/identity, and the tree it generates there.
func managedSiteFiles(t *testing.T) map[string]string {
	t.Helper()

	files := flatSiteFiles(t)
	files[programFile] = strings.Replace(beaconProgram, "\t\tgeneration.GenerateHandlers(\"app\"),\n", "\t\tgeneration.GenerateHandlers(\"app\"),\n\t\t// The management of the auth's people.\n\t\tgeneration.GenerateIdentity(\"pkg/identity\"),\n", 1)
	if !strings.Contains(files[programFile], "GenerateIdentity") {
		t.Fatal("the fixture program took no GenerateIdentity option: its GenerateHandlers line is not where the test looks")
	}
	files["pkg/identity/internal/staffresources/resources.go"] = "package staffresources\n"
	files["pkg/identity/staffidentity/client.go"] = "package staffidentity\n\nimport _ \"example.com/acme/beacon/pkg/identity/internal/staffresources\"\n\n// Client is the staff auth's management.\ntype Client struct{}\n"
	files["pkg/identity/staffhandlers/handlers.go"] = "package staffhandlers\n\nimport _ \"example.com/acme/beacon/pkg/identity/staffidentity\"\n"
	files["app/identity.go"] = "package app\n\nimport \"example.com/acme/beacon/pkg/identity/staffidentity\"\n\n// StaffIdentity hands the generated handlers the staff auth's management.\nfunc (a *App) StaffIdentity() *staffidentity.Client {\n\treturn nil\n}\n"

	return files
}

// siteWebFiles are the files of the console's browser project that place the pages of
// the auth's management, and their tests, by their path under the project's source root.
var siteWebFiles = []string{appRoutesFile, appMenusFile, appMenusSpecFile, appDialogsSpecFile}

// TestSiteApplyWebAsksForNoManagedPage holds a second site made beside a console whose
// browser application places the pages of the auth's management, the base skeleton's and
// one with tenants as impulse add tenancy writes it, to a browser application that asks
// the library for none of them, so it loads: no page of the management among its routes
// or in its menu file, no group or menu left empty, and the console's files as they were.
func TestSiteApplyWebAsksForNoManagedPage(t *testing.T) {
	t.Parallel()

	const (
		portal  = "apps/portal/web/portal/src/"
		console = "apps/console/web/console/src/"
	)
	// The base skeleton's console, with its test of the dialogs as dialogs makes it.
	baseWeb := func(dialogs func(t *testing.T) string) func(t *testing.T) map[string]string {
		return func(t *testing.T) map[string]string {
			t.Helper()

			web := map[string]string{}
			for _, rel := range siteWebFiles {
				web[rel] = skeletonWeb(t, rel)
			}
			if dialogs != nil {
				web[appDialogsSpecFile] = dialogs(t)
			}

			return web
		}
	}
	// The outlets reference's test of the dialogs for an auth: no test of the dialog that
	// invites a person.
	reference := func(auth string) func(t *testing.T, console string) string {
		return func(t *testing.T, _ string) string {
			t.Helper()

			text, err := referenceText(ReferenceCandidate, appDialogsSpecFile)
			if err != nil {
				t.Fatalf("referenceText() error = %v", err)
			}

			return forAuth(text, auth)
		}
	}
	asItWas := func(_ *testing.T, console string) string {
		return console
	}
	baseDid := []string{
		portal + appRoutesFile + ": without the pages of the auths' generated management (the identityRoutes spreads and what they alone used), which the portal site does not serve",
		portal + appMenusFile + ": without the pages of the auths' generated management (the identityMenuPages spreads and what they alone used, and the groups and menus that were left empty), which the portal site does not serve",
	}
	const (
		dialogsDid = portal + appDialogsSpecFile + ": written again without its test of the dialog that invites a person: the portal site's program generates no management, so its API description names no such page, and the library refuses a request for one"
	)
	tests := []struct {
		name string
		web  func(t *testing.T) map[string]string
		// tenants marks an application with a tenant record, whose new site is written
		// tenanted.
		tenants bool
		wantDid []string
		// wantDialogs is the portal's test of the dialogs, from the console's; the did or
		// skipped line that names it, when one does.
		wantDialogs                func(t *testing.T, console string) string
		dialogsDid, dialogsSkipped string
	}{
		{
			name:        "the base skeleton's console",
			web:         baseWeb(nil),
			wantDid:     baseDid,
			wantDialogs: reference("staff"),
			dialogsDid:  dialogsDid,
		},
		{
			name: "a console with tenants, as impulse add tenancy writes it",
			web: func(t *testing.T) map[string]string {
				t.Helper()

				a, _ := applyTenancy(t, "Tenants", tenancyWithBrowser(t, func(files map[string]string) {
					for _, rel := range []string{appMenusSpecFile, appDialogsSpecFile} {
						files["web/console/src/"+rel] = skeletonWeb(t, rel)
					}
				}))
				web := map[string]string{}
				for _, rel := range siteWebFiles {
					web[rel] = read(t, a, "web/console/src/"+rel)
				}

				return web
			},
			tenants: true,
			wantDid: []string{
				portal + appRoutesFile + ": without the pages of the auths' generated management (the identityRoutes spreads, tenantsRoute, tenantSignInRoute and what they alone used), which the portal site does not serve",
				portal + appMenusFile + ": without the pages of the auths' generated management (the identityMenuPages spreads, tenantsPage, inviteTenantAction, tenantSignInPage and what they alone used, and the groups and menus that were left empty), which the portal site does not serve",
			},
			// The tenanted skeleton's test of the dialogs has no test of the invitation.
			wantDialogs: asItWas,
		},
		{
			// The portal's test is the skeleton's, whatever the console's holds.
			name: "a console whose test of the dialogs was edited",
			web: baseWeb(func(t *testing.T) string {
				t.Helper()

				return skeletonWeb(t, appDialogsSpecFile) + "// edited\n"
			}),
			wantDid:     baseDid,
			wantDialogs: reference("staff"),
			dialogsDid:  dialogsDid,
		},
		{
			name: "a console whose test of the dialogs the skeleton rendered for another auth",
			web: baseWeb(func(t *testing.T) string {
				t.Helper()

				return forAuth(skeletonWeb(t, appDialogsSpecFile), "members")
			}),
			wantDid:     baseDid,
			wantDialogs: reference("staff"),
			dialogsDid:  dialogsDid,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			web := tt.web(t)
			files := managedSiteFiles(t)
			for rel, text := range web {
				files["web/console/src/"+rel] = text
			}
			if tt.tenants {
				// The records impulse add tenancy writes: the tenant record and its directories.
				files["pkg/resources/tenants.go"] = "package resources\n\ntype (\n\t// Tenant is the tenant record.\n\t//\n\t// @resource\n\t// @tenant\n\tTenant struct {\n\t\tID string `spanner:\"Id\"`\n\t}\n)\n"
				files["pkg/resources/tenant_directories.go"] = "package resources\n\ntype (\n\t// @resource\n\t// @permissionScope(domain)\n\t// @tenantDirectory\n\tTenantDirectory struct {\n\t\t// @domain\n\t\tTenantID string `spanner:\"TenantId\"`\n\t\t// @directoryMethod\n\t\tMethod string `spanner:\"Method\"`\n\t\t// @directoryConnection\n\t\tConnection string `spanner:\"Connection\"`\n\t}\n)\n"
			}
			a := beacon(t, files)
			ch, err := Site{Name: "portal", Existing: "console"}.Apply(t.Context(), a, &fakeExec{})
			if err != nil {
				t.Fatalf("Apply() error = %v", err)
			}

			routes, menus := read(t, a, portal+appRoutesFile), read(t, a, portal+appMenusFile)
			never := []string{"identity-pages", "apiDescriptor"}
			for _, call := range identityPagesCalls {
				never = append(never, call+"(")
			}
			for rel, text := range map[string]string{appRoutesFile: routes, appMenusFile: menus} {
				for _, word := range never {
					if strings.Contains(text, word) {
						t.Errorf("the portal site's %s still names %s:\n%s", rel, word, text)
					}
				}
			}
			if emptyArrayRE.MatchString(menus) {
				t.Errorf("the portal site's menu file keeps an array the removal left empty:\n%s", menus)
			}
			wantText := map[string][]string{
				appMenusFile:  {"label: 'System'", "featureFlagsPage(resourceMeta)"},
				appRoutesFile: {"featureFlagsRoute(resourceMeta)"},
			}
			neverText := map[string][]string{}
			if tt.tenants {
				wantText[appRoutesFile] = append(wantText[appRoutesFile], "path: DomainRoutePath,")
				neverText[appRoutesFile] = []string{"underTenant"}
				neverText[appMenusFile] = []string{"label: 'Tenants'", "label: 'Tenant'"}
			}
			texts := map[string]string{appRoutesFile: routes, appMenusFile: menus}
			for rel, wants := range wantText {
				for _, want := range wants {
					if !strings.Contains(texts[rel], want) {
						t.Errorf("the portal site's %s lacks %s:\n%s", rel, want, texts[rel])
					}
				}
			}
			for rel, nevers := range neverText {
				for _, word := range nevers {
					if strings.Contains(texts[rel], word) {
						t.Errorf("the portal site's %s still holds %s:\n%s", rel, word, texts[rel])
					}
				}
			}
			for rel, text := range web {
				if got := read(t, a, console+rel); got != text {
					t.Errorf("the console site's %s changed:\n%s\nwant\n%s", rel, got, text)
				}
			}
			// The copied menu test keeps its test that every routed page is placed, and loses
			// the one that expected the pages taken out.
			spec := read(t, a, portal+appMenusSpecFile)
			if !strings.Contains(spec, "places every page the routes carry") || strings.Contains(spec, "names a page the routes carry and no menu places") || !strings.HasSuffix(spec, "  });\n});\n") {
				t.Errorf("the portal site's %s keeps the test of a page no menu places, or lost the other:\n%s", appMenusSpecFile, spec)
			}
			wantDid := append(slices.Clone(tt.wantDid), portal+appMenusSpecFile+": without its test of a page the routes carry and no menu places: it expected pages of the auths' generated management, which the portal site does not serve; its test that every page the routes carry is placed stays")
			for _, want := range wantDid {
				if !slices.Contains(ch.Did, want) {
					t.Errorf("Did lacks %q:\n%s", want, strings.Join(ch.Did, "\n"))
				}
			}
			for _, h := range ch.Handed {
				if strings.Contains(h.What, "still calls") {
					t.Errorf("Handed names a call the tool took out: %+v", h)
				}
			}
			// The copied test of the dialogs asks for no page of the management, or is named
			// for the agent where somebody edited it.
			dialogs := read(t, a, portal+appDialogsSpecFile)
			if want := tt.wantDialogs(t, web[appDialogsSpecFile]); dialogs != want {
				t.Errorf("the portal site's %s =\n%s\nwant\n%s", appDialogsSpecFile, dialogs, want)
			}
			if tt.dialogsSkipped == "" && strings.Contains(dialogs, "identityPages") {
				t.Errorf("the portal site's %s still asks for the pages of the management:\n%s", appDialogsSpecFile, dialogs)
			}
			for _, said := range []struct {
				lines []string
				want  string
			}{{ch.Did, tt.dialogsDid}, {ch.Skipped, tt.dialogsSkipped}} {
				for _, line := range said.lines {
					if strings.Contains(line, portal+appDialogsSpecFile) && line != said.want {
						t.Errorf("a line names the portal site's %s: %q", appDialogsSpecFile, line)
					}
				}
				if said.want != "" && !slices.Contains(said.lines, said.want) {
					t.Errorf("no line says %q:\n%s", said.want, strings.Join(said.lines, "\n"))
				}
			}
		})
	}
}

// TestSiteApplyHandsWhatItCouldNotTakeOut holds a second site made beside a console whose
// program generates the management, and whose routes and menu test are laid out otherwise
// than the skeleton writes them, to the skeleton's browser files: the drop takes the pages
// and their test out of those whole, and nothing of the console's is carried, so nothing is
// handed.
func TestSiteApplyHandsWhatItCouldNotTakeOut(t *testing.T) {
	t.Parallel()

	const (
		portal     = "apps/portal/web/portal/src/"
		staffPages = "      ...identityRoutes(apiDescriptor, resourceMeta, { auth: 'Staff', scope: 'global' }),\n"
	)
	routes := skeletonWeb(t, appRoutesFile)
	shared := strings.Replace(routes, staffPages, strings.TrimSuffix(staffPages, "\n")+" { path: 'orders', redirectTo: 'dashboard' },\n", 1)
	spec := skeletonWeb(t, appMenusSpecFile)
	quoted := strings.Replace(spec, unplacedTestOpening, "  it(\""+unplacedTestName+"\", () => {\n", 1)
	if shared == routes || quoted == spec {
		t.Fatal("the skeleton's routes or menu spec no longer read as this test changes them")
	}
	files := managedSiteFiles(t)
	for _, rel := range siteWebFiles {
		files["web/console/src/"+rel] = skeletonWeb(t, rel)
	}
	files["web/console/src/"+appRoutesFile] = shared
	files["web/console/src/"+appMenusSpecFile] = quoted
	a := beacon(t, files)
	ch, err := Site{Name: "portal", Existing: "console"}.Apply(t.Context(), a, &fakeExec{})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}

	if got := read(t, a, portal+appRoutesFile); strings.Contains(got, "identityRoutes") || strings.Contains(got, "'orders'") {
		t.Errorf("the portal site's routes carry the console's or the management's:\n%s", got)
	}
	if got := read(t, a, portal+appMenusSpecFile); strings.Contains(got, unplacedTestName) {
		t.Errorf("the portal site's menu spec keeps the test of a page no menu places:\n%s", got)
	}
	for _, h := range ch.Handed {
		if strings.HasPrefix(h.File, portal) {
			t.Errorf("the portal site's file is handed: %+v", h)
		}
	}
	did := strings.Join(ch.Did, "\n")
	for _, want := range []string{
		portal + appRoutesFile + ": without the pages of the auths' generated management (the identityRoutes spreads",
		portal + appMenusFile + ": without the pages of the auths' generated management (the identityMenuPages spreads",
		portal + appMenusSpecFile + ": without its test of a page the routes carry and no menu places",
	} {
		if !strings.Contains(did, want) {
			t.Errorf("Did lacks %q:\n%s", want, did)
		}
	}
}

// TestSiteApplyUnmanagedWebAsItWas holds a second site made beside a console whose
// program generates no management: the site's browser files are the skeleton's without
// the pages of the management, which its program does not generate either, and nothing
// says the console's program generates it.
func TestSiteApplyUnmanagedWebAsItWas(t *testing.T) {
	t.Parallel()

	files := flatSiteFiles(t)
	for _, rel := range siteWebFiles {
		files["web/console/src/"+rel] = skeletonWeb(t, rel)
	}
	a := beacon(t, files)
	ch, err := Site{Name: "portal", Existing: "console"}.Apply(t.Context(), a, &fakeExec{})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}

	for _, rel := range []string{appRoutesFile, appMenusFile} {
		if got := read(t, a, "apps/portal/web/portal/src/"+rel); strings.Contains(got, "identity-pages") {
			t.Errorf("the portal site's %s asks for the management's pages:\n%s", rel, got)
		}
	}
	for _, line := range ch.Did {
		if strings.Contains(line, "serves none of the management") {
			t.Errorf("a line speaks of the console's management, which its program does not generate: %q", line)
		}
	}
}

// assertFormatted fails when gofmt would change the file.
func assertFormatted(t *testing.T, a *app.App, rel string) {
	t.Helper()

	text := read(t, a, rel)
	formatted, err := format.Source([]byte(text))
	if err != nil {
		t.Fatalf("%s: format.Source() error = %v", rel, err)
	}
	if string(formatted) != text {
		t.Errorf("%s: gofmt would change it after the promotion:\n%s", rel, text)
	}
}

func TestSiteApplyAddsToSites(t *testing.T) {
	t.Parallel()

	a := flatSite(t)
	if _, err := (Site{Name: "portal", Existing: "console"}).Apply(t.Context(), a, &fakeExec{}); err != nil {
		t.Fatalf("promotion: %v", err)
	}
	promoted, err := app.Discover(a.Root)
	if err != nil {
		t.Fatal(err)
	}
	if err := (Site{Name: "kiosk", Existing: "console"}).Validate(promoted); err == nil || !strings.Contains(err.Error(), "--existing is for promotion") {
		t.Errorf("Validate() with --existing on an application in the sites layout error = %v", err)
	}
	ch, err := Site{Name: "kiosk"}.Apply(t.Context(), promoted, &fakeExec{})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if len(ch.Skipped) != 2 {
		t.Errorf("Skipped = %q", ch.Skipped)
	}
	for _, rel := range []string{"apps/kiosk/main.go", "apps/kiosk/web/kiosk/src/main.ts", "cmd/generate/kioskgenerator/main.go"} {
		if _, err := os.Stat(promoted.Abs(rel)); err != nil {
			t.Errorf("%s: missing", rel)
		}
	}
	if got := read(t, promoted, "cmd/generate/generate.go"); !strings.Contains(got, "./portalgenerator\n//go:generate go run ./kioskgenerator\n//go:generate go run ./sharedgenerator\n") {
		t.Errorf("generate.go = %q", got)
	}
	if got := read(t, promoted, "pkg/config/data.go"); !strings.Contains(got, "access.UnionCollection(consolerouter.Collection(), portalrouter.Collection(), kioskrouter.Collection())") || !strings.Contains(got, `kioskrouter "example.com/acme/beacon/apps/kiosk/pkg/router"`) {
		t.Errorf("data.go = %q", got)
	}
	if got := read(t, promoted, "cmd/generate/sharedgenerator/generator.go"); !strings.Contains(got, `GenerateTypescript("apps/kiosk/web/kiosk/src/app/core/service/shared"`) {
		t.Errorf("sharedgenerator = %q", got)
	}
	if got := read(t, promoted, "Procfile"); !strings.Contains(got, "APP_SERVICE_NAME=kiosk PORT=8092 APP_PUBLIC_URL=http://127.0.0.1:4302 APP_DIST=apps/kiosk/web/dist/kiosk go run ./apps/kiosk'") || !strings.Contains(got, "cd apps/kiosk/web && bun install && API_PORT=8092 env -u PORT bun run start:kiosk'") {
		t.Errorf("Procfile = %q", got)
	}
	if got := read(t, promoted, "apps/kiosk/web/angular.json"); !strings.Contains(got, `"port": 4302`) {
		t.Errorf("kiosk angular.json lacks the next port")
	}
	if got := read(t, promoted, "apps/kiosk/web/package.json"); !strings.Contains(got, `"name": "beacon-kiosk-web"`) {
		t.Errorf("kiosk package.json is not named for the site:\n%s", got)
	}
	// The kiosk takes no lock file of the console's: the install writes its own.
	if exists(promoted, "apps/kiosk/web/bun.lock") {
		t.Error("apps/kiosk/web/bun.lock was written, and no install wrote it")
	}
	if got := read(t, promoted, ".github/workflows/ci.yml"); !strings.Contains(got, "\n  angular-kiosk:\n") || !strings.Contains(got, "working-directory: apps/kiosk/web\n") {
		t.Errorf("ci.yml lacks the kiosk site's job:\n%s", got)
	}
	if !slices.Contains(ch.Did, ".github/workflows/ci.yml: rewritten from the code (an angular-kiosk job for apps/kiosk/web)") {
		t.Errorf("Did lacks the workflow rewrite: %q", ch.Did)
	}
	p := mustDiscover(t, a.Root).Profile()
	sites := siteNames(p)
	if len(p.Sites) != 3 || !strings.Contains(sites, "kiosk") {
		t.Errorf("profile sites = %s", sites)
	}
}

// TestSiteApplyPromotedProcfileHeldToWhatItWrote holds the promotion's edit of the
// Procfile to what it means to write: the serve process the existing site's and its
// browser process the site's. Where both are, the did line says so; where the author
// renamed the serve process, the browser process is made, and the serve process's half of
// the edit is handed to the agent.
func TestSiteApplyPromotedProcfileHeldToWhatItWrote(t *testing.T) {
	t.Parallel()

	const (
		served  = "Procfile: the console process runs ./apps/console with PORT=8090, APP_DIST=apps/console/web/dist/console, and APP_SERVICE_NAME=console inline"
		browser = "the browser process, console-web, changes into apps/console/web"
	)
	renamed := strings.Replace(siteProcfile, "\nserver: ", "\napi: ", 1)
	if renamed == siteProcfile {
		t.Fatal("the fixture Procfile no longer names a server process")
	}
	tests := []struct {
		name       string
		procfile   string
		wantDid    string
		wantHanded []Handed
	}{
		{name: "the skeleton's processes are both made the site's", procfile: siteProcfile, wantDid: served + "; " + browser},
		{
			name: "a serve process the author renamed: the browser process is made, the serve process handed", procfile: renamed,
			wantDid:    "Procfile: " + browser,
			wantHanded: []Handed{{File: "Procfile", What: "name the process `server` `console`; in the serve process, `go run .` (with its flags) becomes `APP_SERVICE_NAME=console PORT=8090 APP_DIST=apps/console/web/dist/console go run ./apps/console`."}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			files := flatSiteFiles(t)
			files["Procfile"] = tt.procfile
			a := beacon(t, files)
			ch, err := Site{Name: "portal", Existing: "console"}.Apply(t.Context(), a, &fakeExec{})
			if err != nil {
				t.Fatalf("Apply() error = %v", err)
			}
			promoted := slices.DeleteFunc(slices.Clone(ch.Did), func(line string) bool {
				return !strings.HasPrefix(line, "Procfile: the console") && !strings.HasPrefix(line, "Procfile: the browser")
			})
			if diff := cmp.Diff([]string{tt.wantDid}, promoted); diff != "" {
				t.Errorf("the promotion's did line mismatch (-want +got):\n%s", diff)
			}
			procfileHanded := slices.DeleteFunc(slices.Clone(ch.Handed), func(h Handed) bool { return h.File != "Procfile" })
			if diff := cmp.Diff(tt.wantHanded, procfileHanded, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("Handed mismatch (-want +got):\n%s", diff)
			}
			if got := read(t, a, "Procfile"); !strings.Contains(got, "\nconsole-web: bash -c 'for i in {1..600}; do (echo > /dev/tcp/127.0.0.1/8090) >/dev/null 2>&1 && break || sleep 0.5; done; cd apps/console/web && bun install && API_PORT=8090 env -u PORT bun run start:console'\n") {
				t.Errorf("the browser process is not the console site's:\n%s", got)
			}
		})
	}
}

// TestSiteApplyLaterProcessesHeldToWhatTheyWrite holds a later site's processes to what
// they are to be before a line is written: copied from a Procfile as the promotion leaves
// it, both are appended, byte for byte. A copy that would run the first site's program (a
// bundle path ahead of the program spelled ./apps/console) or wait on no port (a first
// site's PORT that is no number) is not written, and the whole edit is handed; with no
// browser process to copy, the serve process is written and the browser process handed.
func TestSiteApplyLaterProcessesHeldToWhatTheyWrite(t *testing.T) {
	t.Parallel()

	const (
		kiosk    = "kiosk: bash -c 'for i in {1..300}; do (echo > /dev/tcp/127.0.0.1/8090) >/dev/null 2>&1 && break || sleep 0.1; done; APP_SERVICE_NAME=kiosk PORT=8092 APP_PUBLIC_URL=http://127.0.0.1:4302 APP_DIST=apps/kiosk/web/dist/kiosk go run ./apps/kiosk'\n"
		kioskWeb = "kiosk-web: bash -c 'for i in {1..600}; do (echo > /dev/tcp/127.0.0.1/8092) >/dev/null 2>&1 && break || sleep 0.5; done; cd apps/kiosk/web && bun install && API_PORT=8092 env -u PORT bun run start:kiosk'\n"
		upDid    = "Procfile: the kiosk process serves ./apps/kiosk on PORT=8092 after the console site is up, with APP_PUBLIC_URL=http://127.0.0.1:4302, the address the links it mails open"
		whole    = "add the kiosk site's two processes after the others. `kiosk` is the `console` site's serve process with `./apps/console` written `./apps/kiosk`, `APP_SERVICE_NAME=kiosk`, a `PORT` no other process uses (the first above the console site's), `APP_DIST=apps/kiosk/web/dist/kiosk`, `APP_PUBLIC_URL=http://127.0.0.1:4302` (the address the links it mails open), set or added after `PORT`, without `go run ./cmd/bootstrap &&`, and waiting on the console site's port where the copy waits on `${SPANNER_EMULATOR_PORT}`. `kiosk-web` is the `console-web` process with `cd apps/kiosk/web`, the same port as its `PORT`, its `API_PORT` and the port it waits on, and `start:kiosk`."
		webAlone = "add the kiosk site's browser process after the others. `kiosk-web` is the `console-web` process with `cd apps/kiosk/web`, the kiosk process's port, 8092, as its `PORT`, its `API_PORT` and the port it waits on, and `start:kiosk`."
		dist     = "APP_DIST=apps/console/web/dist/console"
		port     = "APP_SERVICE_NAME=console PORT=8090 "
	)
	consoleWebRE := regexp.MustCompile(`(?m)^console-web:.*\n`)
	tests := []struct {
		name string
		// edit changes the Procfile the promotion left.
		edit func(procfile string) string
		// wantAdded is what the Procfile gains; wantDid the did line, empty where none.
		wantAdded, wantDid string
		wantHanded         []Handed
	}{
		{name: "as the promotion leaves it", edit: func(p string) string { return p }, wantAdded: kiosk + kioskWeb, wantDid: upDid + ", and kiosk-web serves its browser application on 4302"},
		{
			name:      "a browser process that runs the workspace's own start script, as the sites skeleton's does",
			edit:      func(p string) string { return strings.Replace(p, "bun run start:console'", "bun run start'", 1) },
			wantAdded: kiosk + strings.Replace(kioskWeb, "bun run start:kiosk'", "bun run start'", 1),
			wantDid:   upDid + ", and kiosk-web serves its browser application on 4302",
		},
		{
			name:       "a bundle path spelled ./apps/console ahead of the program",
			edit:       func(p string) string { return strings.Replace(p, dist, "APP_DIST=./apps/console/web/dist/console", 1) },
			wantHanded: []Handed{{File: "Procfile", What: whole}},
		},
		{
			name: "a first site's port that is no number",
			edit: func(p string) string {
				return strings.Replace(p, port, "APP_SERVICE_NAME=console PORT=${CONSOLE_PORT} ", 1)
			},
			wantHanded: []Handed{{File: "Procfile", What: whole}},
		},
		{
			name:       "no browser process to copy",
			edit:       func(p string) string { return consoleWebRE.ReplaceAllString(p, "") },
			wantAdded:  kiosk,
			wantDid:    upDid,
			wantHanded: []Handed{{File: "Procfile", What: webAlone}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := beacon(t, flatSiteFiles(t))
			if _, err := (Site{Name: "portal", Existing: "console"}).Apply(t.Context(), a, &fakeExec{}); err != nil {
				t.Fatalf("promotion: %v", err)
			}
			promoted := read(t, a, "Procfile")
			if strings.Count(promoted, dist) != 1 || strings.Count(promoted, port) != 1 || len(consoleWebRE.FindAllString(promoted, -1)) != 1 {
				t.Fatalf("the promoted Procfile no longer reads as this test changes it:\n%s", promoted)
			}
			before := tt.edit(promoted)
			if err := os.WriteFile(a.Abs("Procfile"), []byte(before), 0o644); err != nil {
				t.Fatal(err)
			}
			ch, err := Site{Name: "kiosk"}.Apply(t.Context(), mustDiscover(t, a.Root), &fakeExec{})
			if err != nil {
				t.Fatalf("Apply() error = %v", err)
			}
			if diff := cmp.Diff(before+tt.wantAdded, read(t, a, "Procfile")); diff != "" {
				t.Errorf("Procfile mismatch (-want +got):\n%s", diff)
			}
			var wantDid []string
			if tt.wantDid != "" {
				wantDid = []string{tt.wantDid}
			}
			gotDid := slices.DeleteFunc(slices.Clone(ch.Did), func(line string) bool { return !strings.HasPrefix(line, "Procfile:") })
			if diff := cmp.Diff(wantDid, gotDid, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("the Procfile's did lines mismatch (-want +got):\n%s", diff)
			}
			gotHanded := slices.DeleteFunc(slices.Clone(ch.Handed), func(h Handed) bool { return h.File != "Procfile" })
			if diff := cmp.Diff(tt.wantHanded, gotHanded, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("the Procfile's handed edits mismatch (-want +got):\n%s", diff)
			}
			for _, line := range ch.Skipped {
				if strings.HasPrefix(line, "Procfile:") {
					t.Errorf("Skipped speaks of the Procfile: %q", line)
				}
			}
		})
	}
}

// TestSiteApplyWorkspaceFilesItDoesNotEdit holds the new site's workspace to the
// skeleton's files where the first site's workspace holds its own: its lock file, its
// TypeScript configuration and its lint configuration are not carried, and nothing of the
// new workspace is handed to the agent.
func TestSiteApplyWorkspaceFilesItDoesNotEdit(t *testing.T) {
	t.Parallel()

	const (
		lock     = "{\n  \"lockfileVersion\": 1,\n}\n"
		tsconfig = "{\n  \"compilerOptions\": { \"paths\": { \"@console/*\": [\"console/src/*\"] } }\n}\n"
		eslint   = "export default [{ rules: { 'no-console': 'warn' } }];\n"
	)
	files := flatSiteFiles(t)
	files["web/bun.lock"] = lock
	files["web/tsconfig.json"] = tsconfig
	files["web/eslint.config.js"] = eslint
	a := beacon(t, files)
	ch, err := Site{Name: "portal", Existing: "console"}.Apply(t.Context(), a, &fakeExec{})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if exists(a, "apps/portal/web/bun.lock") {
		t.Error("apps/portal/web/bun.lock was written, and no install wrote it")
	}
	for rel, theirs := range map[string]string{"apps/portal/web/tsconfig.json": tsconfig, "apps/portal/web/eslint.config.js": eslint} {
		if got := read(t, a, rel); got == theirs {
			t.Errorf("%s is the console's", rel)
		}
	}
	gotHanded := slices.DeleteFunc(slices.Clone(ch.Handed), func(h Handed) bool { return !strings.HasPrefix(h.File, "apps/portal/web") })
	if diff := cmp.Diff([]Handed(nil), gotHanded); diff != "" {
		t.Errorf("the new workspace's handed edits mismatch (-want +got):\n%s", diff)
	}
	for _, skipped := range ch.Skipped {
		if strings.HasPrefix(skipped, "apps/portal/web/") {
			t.Errorf("a skipped line names the new workspace: %q", skipped)
		}
	}
}

// TestSiteApplyMarksTheFirstSitesAddress holds the environment template to the address it
// exports: once a second site's process sets its own APP_PUBLIC_URL, the template's is the
// first site's, and a comment above the export says so, once however many sites follow. A
// template with no export is left as the promotion writes it.
func TestSiteApplyMarksTheFirstSitesAddress(t *testing.T) {
	t.Parallel()

	const promoted = "# --- site: one served site; per process, set by the Procfile ---\n" +
		"# PORT and APP_DIST differ per site, so the Procfile sets them per process.\n" +
		"# export PORT=\n" +
		"# export APP_DIST=\n"
	const comment = "# The console site's dev server; the Procfile hands each other site its own.\n"
	const export = "export APP_PUBLIC_URL=http://127.0.0.1:4300\n"

	files := flatSiteFiles(t)
	files[".envrc.template"] = siteEnv + export
	a := beacon(t, files)
	ch, err := Site{Name: "portal", Existing: "console"}.Apply(t.Context(), a, &fakeExec{})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if got, want := read(t, a, ".envrc.template"), promoted+comment+export; got != want {
		t.Errorf(".envrc.template after the promotion = %q, want %q", got, want)
	}
	if want := ".envrc.template: APP_PUBLIC_URL is marked as the console site's dev server, since the Procfile hands each other site its own"; !slices.Contains(ch.Did, want) {
		t.Errorf("Did lacks %q:\n%s", want, strings.Join(ch.Did, "\n"))
	}
	if want := "Procfile: the portal process serves ./apps/portal on PORT=8091 after the console site is up, with APP_PUBLIC_URL=http://127.0.0.1:4301, the address the links it mails open, and portal-web serves its browser application on 4301"; !slices.Contains(ch.Did, want) {
		t.Errorf("Did lacks %q:\n%s", want, strings.Join(ch.Did, "\n"))
	}

	ch, err = Site{Name: "kiosk"}.Apply(t.Context(), mustDiscover(t, a.Root), &fakeExec{})
	if err != nil {
		t.Fatalf("Apply() of a third site error = %v", err)
	}
	if got, want := read(t, a, ".envrc.template"), promoted+comment+export; got != want {
		t.Errorf(".envrc.template after a third site = %q, want %q", got, want)
	}
	for _, did := range ch.Did {
		if strings.HasPrefix(did, ".envrc.template:") {
			t.Errorf("a third site reported the template again: %q", did)
		}
	}

	plain := flatSite(t)
	ch, err = Site{Name: "portal", Existing: "console"}.Apply(t.Context(), plain, &fakeExec{})
	if err != nil {
		t.Fatalf("Apply() over the fixture's template error = %v", err)
	}
	if got := read(t, plain, ".envrc.template"); got != promoted {
		t.Errorf(".envrc.template with no export = %q, want %q", got, promoted)
	}
	for _, did := range ch.Did {
		if strings.Contains(did, "is marked as") {
			t.Errorf("a template with no export reported a mark: %q", did)
		}
	}
}

// secretDeploy is the base's deploy package, minimal: the migrate command's declaration,
// whose SecretHolders names the first site's resources package's holders, as the base
// writes it.
const secretDeploy = `package deploy

import (
	"example.com/acme/beacon/pkg/config"
	"example.com/acme/beacon/pkg/resources"
	"github.com/impulseframework/impulse/deployment"
)

// Command is the application's migrate command.
func Command() *deployment.Command[*config.DataConfiguration] {
	return &deployment.Command[*config.DataConfiguration]{
		Open:          config.NewDataConfiguration,
		SecretHolders: resources.SecretHolders(),
	}
}
`

// secretSite is the flat site whose deploy package declares the migrate command.
func secretSite(t *testing.T) *app.App {
	t.Helper()

	files := flatSiteFiles(t)
	files["pkg/deploy/deploy.go"] = secretDeploy

	return beacon(t, files)
}

// secretHoldersDid is the line add site writes for each package it hands the retirement.
func secretHoldersDid(dir, name string) string {
	return "pkg/deploy/deploy.go: the retirement of a secret version reads the " + dir + " package too (" + name + ".SecretHolders() joins the command's SecretHolders), so a secret a resource of that package comes to store is written again when a version is retired"
}

// retirementPackages answers the packages the application's one declaration of the
// holders a retirement reads names, as impulse check reads them, failing on holders it
// cannot read.
func retirementPackages(t *testing.T, a *app.App) []string {
	t.Helper()

	retirements := mustDiscover(t, a.Root).SecretRetirements
	if len(retirements) != 1 {
		t.Fatalf("SecretRetirements = %+v, want the one declaration", retirements)
	}
	if retirements[0].Unread {
		t.Errorf("the retirement at %s:%d takes holders the check cannot read", retirements[0].File, retirements[0].Line)
	}

	return retirements[0].Packages
}

// TestSiteApplyHandsSecretHolders: the promotion joins the shared package and the new
// site's resources package to the SecretHolders of the migrate command's declaration, and
// a site added later appends its own, so the made application passes secret-holders.
func TestSiteApplyHandsSecretHolders(t *testing.T) {
	t.Parallel()

	a := secretSite(t)
	ch, err := Site{Name: "portal", Existing: "console"}.Apply(t.Context(), a, &fakeExec{})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	for _, want := range []string{secretHoldersDid("pkg/sharedresources", "sharedresources"), secretHoldersDid("apps/portal/pkg/resources", "portalresources")} {
		if !slices.Contains(ch.Did, want) {
			t.Errorf("Did lacks %q; got:\n%s", want, strings.Join(ch.Did, "\n"))
		}
	}
	if len(ch.Skipped) != 2 {
		t.Errorf("Skipped = %q, want the integration suite and the deployment notes only", ch.Skipped)
	}
	deploy := read(t, a, "pkg/deploy/deploy.go")
	for _, want := range []string{
		"\t\tSecretHolders: slices.Concat(resources.SecretHolders(), sharedresources.SecretHolders(), portalresources.SecretHolders()),\n",
		"import (\n\t\"slices\"\n\n",
		"\t\"example.com/acme/beacon/pkg/sharedresources\"\n",
		"\tportalresources \"example.com/acme/beacon/apps/portal/pkg/resources\"\n",
		"\t\"example.com/acme/beacon/apps/console/pkg/resources\"\n",
	} {
		if !strings.Contains(deploy, want) {
			t.Errorf("pkg/deploy/deploy.go lacks %q:\n%s", want, deploy)
		}
	}
	assertFormatted(t, a, "pkg/deploy/deploy.go")
	if diff := cmp.Diff([]string{
		"example.com/acme/beacon/apps/console/pkg/resources",
		"example.com/acme/beacon/apps/portal/pkg/resources",
		"example.com/acme/beacon/pkg/sharedresources",
	}, retirementPackages(t, a)); diff != "" {
		t.Errorf("the retirement's packages mismatch (-want +got):\n%s", diff)
	}

	// A site added to the sites appends its own package, once.
	ch, err = Site{Name: "kiosk"}.Apply(t.Context(), mustDiscover(t, a.Root), &fakeExec{})
	if err != nil {
		t.Fatalf("Apply() of kiosk error = %v", err)
	}
	if want := secretHoldersDid("apps/kiosk/pkg/resources", "kioskresources"); !slices.Contains(ch.Did, want) {
		t.Errorf("Did lacks %q; got:\n%s", want, strings.Join(ch.Did, "\n"))
	}
	deploy = read(t, a, "pkg/deploy/deploy.go")
	if want := "\t\tSecretHolders: slices.Concat(resources.SecretHolders(), sharedresources.SecretHolders(), portalresources.SecretHolders(), kioskresources.SecretHolders()),\n"; !strings.Contains(deploy, want) {
		t.Errorf("pkg/deploy/deploy.go lacks %q:\n%s", want, deploy)
	}
	if !strings.Contains(deploy, "\tkioskresources \"example.com/acme/beacon/apps/kiosk/pkg/resources\"\n") {
		t.Errorf("pkg/deploy/deploy.go does not import the kiosk site's resources:\n%s", deploy)
	}
	assertFormatted(t, a, "pkg/deploy/deploy.go")
	if got := retirementPackages(t, a); len(got) != 4 {
		t.Errorf("the retirement's packages = %q, want the three sites' and the shared one", got)
	}
}

// TestSiteApplyLeavesSecretHoldersInAnotherShape: a declaration whose SecretHolders the
// base does not write in that shape, and an application made before the library's migrate
// command that retires a version itself, are left as they are, each with the line that
// says what to add.
func TestSiteApplyLeavesSecretHoldersInAnotherShape(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		held string
		want string
	}{
		{
			name: "the command's SecretHolders is a variable",
			held: `package deploy

import (
	"example.com/acme/beacon/apps/console/pkg/resources"
	"example.com/acme/beacon/pkg/config"
	"github.com/impulseframework/impulse/deployment"
)

// Command is the application's migrate command.
func Command() *deployment.Command[*config.DataConfiguration] {
	holders := resources.SecretHolders()

	return &deployment.Command[*config.DataConfiguration]{
		SecretHolders: holders,
	}
}
`,
			want: "pkg/deploy/deploy.go: the command's SecretHolders is not written as the base writes it (one package's SecretHolders(), or several joined by slices.Concat), so apps/kiosk/pkg/resources was not added; join kioskresources.SecretHolders() to it, which impulse check holds it to (secret-holders)",
		},
		{
			name: "the application retires a version itself and declares no command",
			held: `package deploy

import (
	"context"

	"example.com/acme/beacon/apps/console/pkg/resources"
	"github.com/impulseframework/impulse/resource"
)

func RetireSecret(ctx context.Context, client resource.Client, variable string) error {
	_, err := resource.RetireSecretVersion(ctx, client, variable, resources.SecretHolders()...)

	return err
}
`,
			want: "pkg/deploy/deploy.go: the application retires a secret version itself (resource.RetireSecretVersion) and declares no deployment.Command, so apps/kiosk/pkg/resources was not added; hand the call kioskresources.SecretHolders() too, which impulse check holds it to (secret-holders)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := secretSite(t)
			if _, err := (Site{Name: "portal", Existing: "console"}).Apply(t.Context(), a, &fakeExec{}); err != nil {
				t.Fatalf("promotion: %v", err)
			}
			if err := os.WriteFile(a.Abs("pkg/deploy/deploy.go"), []byte(tt.held), 0o644); err != nil {
				t.Fatal(err)
			}
			ch, err := Site{Name: "kiosk"}.Apply(t.Context(), mustDiscover(t, a.Root), &fakeExec{})
			if err != nil {
				t.Fatalf("Apply() error = %v", err)
			}
			if got := read(t, a, "pkg/deploy/deploy.go"); got != tt.held {
				t.Errorf("pkg/deploy/deploy.go changed:\n%s", got)
			}
			if !slices.Contains(ch.Skipped, tt.want) {
				t.Errorf("Skipped lacks %q; got:\n%s", tt.want, strings.Join(ch.Skipped, "\n"))
			}
			for _, did := range ch.Did {
				if strings.HasPrefix(did, "pkg/deploy/deploy.go") {
					t.Errorf("Did carries %q", did)
				}
			}
		})
	}
}

// TestSiteApplyGeneratesRouterFirst: the new site's router package is generated code
// alone, so nothing is copied into it and the site's generate program runs before go mod
// tidy, which otherwise refuses the module for the site's imports of a package that does
// not exist.
func TestSiteApplyGeneratesRouterFirst(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// promoted adds the site to an application already in the sites layout: the
		// flat application is promoted first, with portal beside console.
		promoted bool
		site     Site
		// router is the new site's router package, which the program lays in.
		router string
		// fails makes the program fail.
		fails   bool
		wantErr string
	}{
		{
			name:   "a flat application whose router is generated gains a second site",
			site:   Site{Name: "portal", Existing: "console"},
			router: "apps/portal/pkg/router",
		},
		{
			name:     "an application in the sites layout gains a third site",
			promoted: true,
			site:     Site{Name: "kiosk"},
			router:   "apps/kiosk/pkg/router",
		},
		{
			name:    "the program fails before the tidy",
			site:    Site{Name: "portal", Existing: "console"},
			router:  "apps/portal/pkg/router",
			fails:   true,
			wantErr: "go run ./portalgenerator failed in cmd/generate, so the portal site's router package is not generated and go mod tidy cannot resolve the site's imports; fix the cause and run it there, then go mod tidy and go generate ./...:\ngeneration: boom",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := generatedRouterSite(t)
			if tt.promoted {
				first := &fakeExec{program: layRouter(a, "apps/portal/pkg/router")}
				if _, err := (Site{Name: "portal", Existing: "console"}).Apply(t.Context(), a, first); err != nil {
					t.Fatalf("promotion: %v", err)
				}
				a = mustDiscover(t, a.Root)
			}
			// What the program and the tidy see of the router package when each runs.
			routerBeforeProgram, routerAtTidy := true, false
			exec := &fakeExec{
				program: func() error {
					_, err := os.Stat(a.Abs(tt.router))
					routerBeforeProgram = err == nil
					if tt.fails {
						return errors.New("boom")
					}

					return layRouter(a, tt.router)()
				},
				tidy: func() error {
					_, err := os.Stat(a.Abs(path.Join(tt.router, "zz_gen_router.go")))
					routerAtTidy = err == nil

					return nil
				},
			}
			ch, err := tt.site.Apply(t.Context(), a, exec)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Apply() error = %v, want %q", err, tt.wantErr)
				}
				if want := []string{"bun --version", "bun install", "go run ./" + tt.site.Name + "generator"}; !slices.Equal(want, exec.calls) {
					t.Errorf("exec calls = %q, want %q: a failed program refuses the transition before the tidy", exec.calls, want)
				}

				return
			}
			if err != nil {
				t.Fatalf("Apply() error = %v", err)
			}
			if want := siteRegenerated(tt.site.Name); !slices.Equal(want, exec.calls) {
				t.Errorf("exec calls = %q, want %q", exec.calls, want)
			}
			if routerBeforeProgram {
				t.Errorf("%s: exists before the program ran; the copy lays no generated file in", tt.router)
			}
			if !routerAtTidy {
				t.Errorf("%s: missing when go mod tidy ran", tt.router)
			}
			// The site imports the package the program laid in, and nothing else of the
			// first site's router came along.
			if got := read(t, a, path.Join(sitesDir, tt.site.Name, "main.go")); !strings.Contains(got, `"example.com/acme/beacon/`+tt.router+`"`) {
				t.Errorf("main.go lacks the router import:\n%s", got)
			}
			entries, err := os.ReadDir(a.Abs(tt.router))
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 1 || entries[0].Name() != "zz_gen_router.go" {
				t.Errorf("%s holds %d entries, want the program's zz_gen_router.go alone", tt.router, len(entries))
			}
			if want := "cmd/generate: ran ./" + tt.site.Name + "generator before go mod tidy, so the " + tt.site.Name + " site's router package, generated code alone, exists when tidy reads the site's imports"; !slices.Contains(ch.Did, want) {
				t.Errorf("Did lacks %q:\n%s", want, strings.Join(ch.Did, "\n"))
			}
		})
	}
}

// layRouter is a generate program's script: it writes the site's router package, as the
// generator does on a run.
func layRouter(a *app.App, router string) func() error {
	return func() error {
		if err := os.MkdirAll(a.Abs(router), 0o755); err != nil {
			return errors.Wrap(err, "os.MkdirAll()")
		}
		if err := os.WriteFile(a.Abs(path.Join(router, "zz_gen_router.go")), []byte("package router\n"), 0o644); err != nil {
			return errors.Wrap(err, "os.WriteFile()")
		}

		return nil
	}
}

func mustDiscover(t *testing.T, root string) *app.App {
	t.Helper()

	a, err := app.Discover(root)
	if err != nil {
		t.Fatal(err)
	}

	return a
}

// Test_siteBrowserStart: a flat application's browser process is given the site's port
// in the shape it has. The skeletons hand the proxy its target as API_PORT and take PORT
// out of the process, since Angular's development server takes PORT for its own port; a
// process file from before that keeps the bare command with PORT.
func Test_siteBrowserStart(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		procfile string
		want     string
	}{
		{
			name:     "the skeleton's process: the port goes to the proxy and PORT stays out",
			procfile: "console: bash -c 'cd web && bun install && API_PORT=${PORT} env -u PORT bun run start:console'\n",
			want:     "console: bash -c 'cd web && bun install && API_PORT=8094 env -u PORT bun run start:console'\n",
		},
		{
			name:     "a process from before API_PORT keeps its shape",
			procfile: "console: bash -c 'cd web && bun install && bun run start:console'\n",
			want:     "console: bash -c 'cd web && bun install && PORT=8094 bun run start:console'\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := siteBrowserStart(tt.procfile, 8094); got != tt.want {
				t.Errorf("siteBrowserStart() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestSite_webProcess: a new site's browser process is the first site's with the new
// site's directory, project and port, the port handed to the proxy among them.
func TestSite_webProcess(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		web  string
		want string
	}{
		{
			name: "the proxy's port is the new site's",
			web:  "console-web: bash -c 'for i in {1..600}; do (echo > /dev/tcp/127.0.0.1/8094) >/dev/null 2>&1 && break || sleep 0.5; done; cd apps/console/web && bun install && API_PORT=8094 env -u PORT bun run start:console'",
			want: "portal-web: bash -c 'for i in {1..600}; do (echo > /dev/tcp/127.0.0.1/8095) >/dev/null 2>&1 && break || sleep 0.5; done; cd apps/portal/web && bun install && API_PORT=8095 env -u PORT bun run start:portal'",
		},
		{
			name: "a process from before API_PORT keeps its shape",
			web:  "console-web: bash -c 'for i in {1..600}; do (echo > /dev/tcp/127.0.0.1/8094) >/dev/null 2>&1 && break || sleep 0.5; done; cd apps/console/web && bun install && PORT=8094 bun run start:console'",
			want: "portal-web: bash -c 'for i in {1..600}; do (echo > /dev/tcp/127.0.0.1/8095) >/dev/null 2>&1 && break || sleep 0.5; done; cd apps/portal/web && bun install && PORT=8095 bun run start:portal'",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := Site{Name: "portal"}.webProcess(tt.web, "apps/console/web", "apps/console", "apps/portal", "portal", 8094, 8095)
			if got != tt.want {
				t.Errorf("Site.webProcess() = %q, want %q", got, tt.want)
			}
		})
	}
}

// Test_withPublicURL: a new site's serve process sets the address its mailed links open to
// its browser application's development server, beside its own PORT, in place of any the
// copied line carried; with no browser workspace the line is as it was copied.
func Test_withPublicURL(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		serve   string
		webPort int
		want    string
	}{
		{
			name:    "no address on the copied line",
			serve:   "portal: bash -c 'for i in {1..300}; do (echo > /dev/tcp/127.0.0.1/8090) >/dev/null 2>&1 && break || sleep 0.1; done; APP_SERVICE_NAME=portal PORT=8091 APP_DIST=apps/portal/web/dist/portal go run ./apps/portal'",
			webPort: 4301,
			want:    "portal: bash -c 'for i in {1..300}; do (echo > /dev/tcp/127.0.0.1/8090) >/dev/null 2>&1 && break || sleep 0.1; done; APP_SERVICE_NAME=portal PORT=8091 APP_PUBLIC_URL=http://127.0.0.1:4301 APP_DIST=apps/portal/web/dist/portal go run ./apps/portal'",
		},
		{
			name:    "the copied line's address is replaced",
			serve:   "kiosk: bash -c 'for i in {1..600}; do (echo > /dev/tcp/127.0.0.1/8094) >/dev/null 2>&1 && break || sleep 0.5; done; APP_SERVICE_NAME=kiosk PORT=8096 APP_PUBLIC_URL=http://127.0.0.1:4305 APP_DIST=apps/kiosk/web/dist go run ./apps/kiosk'",
			webPort: 4306,
			want:    "kiosk: bash -c 'for i in {1..600}; do (echo > /dev/tcp/127.0.0.1/8094) >/dev/null 2>&1 && break || sleep 0.5; done; APP_SERVICE_NAME=kiosk PORT=8096 APP_PUBLIC_URL=http://127.0.0.1:4306 APP_DIST=apps/kiosk/web/dist go run ./apps/kiosk'",
		},
		{
			name:    "no browser workspace",
			serve:   "portal: bash -c 'for i in {1..300}; do (echo > /dev/tcp/127.0.0.1/8090) >/dev/null 2>&1 && break || sleep 0.1; done; APP_SERVICE_NAME=portal PORT=8091 APP_DIST=apps/portal/dist go run ./apps/portal'",
			webPort: 0,
			want:    "portal: bash -c 'for i in {1..300}; do (echo > /dev/tcp/127.0.0.1/8090) >/dev/null 2>&1 && break || sleep 0.1; done; APP_SERVICE_NAME=portal PORT=8091 APP_DIST=apps/portal/dist go run ./apps/portal'",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := withPublicURL(tt.serve, tt.webPort); got != tt.want {
				t.Errorf("withPublicURL() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestSiteMeaningServesTheSiteInTheSuite holds the brief's item for the integration suite to
// what the reference shows and the command knows: the reference's harness serves both of
// its sites, and what is to be proven is said in the words of the outlets.
func TestSiteMeaningServesTheSiteInTheSuite(t *testing.T) {
	t.Parallel()

	meaning := Site{Name: "kiosk"}.Meaning()
	if want := "2. Serve it in the integration suite: serve the kiosk site in `test/integration`, over the same database as the sites it serves, as the reference's harness serves both of its sites, and prove that a session started on one site is accepted on the other only where both sites' outlets name the same auth.\n"; !strings.Contains(meaning, want) {
		t.Errorf("Meaning() lacks %q:\n%s", want, meaning)
	}
	for _, never := range []string{"serves the first site only", "as the reference's harness does", "a login on one site opens the other"} {
		if strings.Contains(meaning, never) {
			t.Errorf("Meaning() carries %q:\n%s", never, meaning)
		}
	}
}

// TestSiteApplyWritesTheSkeletonsBrandDeclaration holds the brief of a new site to the
// brand: the site's browser workspace is the skeleton's, named for the application and the
// site, so its brand declaration is the skeleton's whatever the first site's declares, and the
// brief says what to do about it.
func TestSiteApplyWritesTheSkeletonsBrandDeclaration(t *testing.T) {
	t.Parallel()

	files := flatSiteFiles(t)
	files["web/console/brand.json"] = "{\n  \"name\": \"Harbor Lights\",\n  \"logo\": \"logo.png\",\n  \"primaryColor\": \"#aa0000\"\n}\n"
	a := beacon(t, files)
	if _, err := (Site{Name: "portal", Existing: "console"}).Apply(t.Context(), a, &fakeExec{}); err != nil {
		t.Fatalf("promotion: %v", err)
	}
	promoted, err := app.Discover(a.Root)
	if err != nil {
		t.Fatal(err)
	}
	site := Site{Name: "kiosk"}
	if _, err := site.Apply(t.Context(), promoted, &fakeExec{}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if got := read(t, promoted, "apps/kiosk/web/kiosk/brand.json"); strings.Contains(got, "Harbor Lights") || !strings.Contains(got, "\"name\": \"Beacon Kiosk\"") {
		t.Errorf("the kiosk site's brand.json is not the skeleton's under the name Beacon Kiosk:\n%s", got)
	}
	meaning := site.Meaning()
	for _, want := range []string{"named for the application and the site (the application's name, then Kiosk), in its titles and in the brand declaration it carries (`brand.json`). The command writes", "Give it the site's own logo and colors, and another name where it should have one", "run `impulse brand`", "The command writes that brand into `pkg/brand` and hands it to the maintenance page in the site's main (`maintenance.Brands`); the lines above say what it wrote and handed", "which writes them into the browser application and `pkg/brand` again"} {
		if !strings.Contains(meaning, want) {
			t.Errorf("Meaning() lacks %q:\n%s", want, meaning)
		}
	}
}
