package transition

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/impulseframework/impulse/app"
)

const beaconProgram = `// Package main is the beacon resource generator program.
package main

import (
	"context"
	"log"

	"github.com/impulseframework/impulse/generation"
)

func main() {
	if err := run(context.Background()); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) error {
	generator, err := generation.NewResourceGenerator(
		ctx,
		"pkg/resources",
		[]string{"file://schema/migrations"},
		generation.GenerateHandlers("app"),
		generation.GenerateRoutes("pkg/router", "api"),
		generation.GenerateHandlerTests("test/authz"),
		generation.WithSpannerEmulatorVersion("1.5.56"),
		generation.GenerateTypescript("web/console/src/app/core/service",
			generation.GenerateMetadata(),
			generation.GeneratePermissions(),
			generation.GenerateEnums(),
		),
	)
	if err != nil {
		return err
	}
	defer generator.Close()

	return generator.Generate()
}
`

const beaconAngular = `{
  "$schema": "./node_modules/@angular/cli/lib/config/schema.json",
  "version": 1,
  "newProjectRoot": "projects",
  "projects": {
    "console": {
      "projectType": "application",
      "root": "console",
      "sourceRoot": "console/src",
      "prefix": "app",
      "architect": {
        "build": {
          "builder": "@angular-devkit/build-angular:application",
          "options": {
            "outputPath": {
              "base": "dist/console",
              "browser": ""
            },
            "index": "console/src/index.html",
            "browser": "console/src/main.ts",
            "tsConfig": "console/tsconfig.app.json",
            "styles": [
              "@angular/material/prebuilt-themes/azure-blue.css",
              "console/src/styles.scss"
            ],
            "scripts": []
          },
          "configurations": {
            "production": {
              "fileReplacements": [
                {
                  "replace": "console/src/environments/environment.ts",
                  "with": "console/src/environments/environment.prod.ts"
                }
              ]
            }
          }
        },
        "serve": {
          "builder": "@angular-devkit/build-angular:dev-server",
          "options": {
            "servePath": "/",
            "proxyConfig": "console/proxy.conf.js"
          },
          "configurations": {
            "production": {
              "buildTarget": "console:build:production"
            },
            "development": {
              "host": "127.0.0.1",
              "port": 4300,
              "buildTarget": "console:build:development"
            }
          },
          "defaultConfiguration": "development"
        },
        "test": {
          "builder": "@angular/build:unit-test",
          "options": {
            "tsConfig": "console/tsconfig.spec.json"
          }
        }
      }
    }
  },
  "cli": {
    "analytics": false
  }
}
`

const beaconPackage = `{
  "name": "beacon-web",
  "version": "0.0.0",
  "scripts": {
    "ng": "ng",
    "start:console": "ng serve console --no-hmr",
    "build": "ng build console --define \"APP_VERSION='${VERSION:-dev}'\"",
    "lint": "ng lint console",
    "test": "ng test console --watch=false",
    "weblib:local": "./weblib.sh local"
  },
  "private": true
}
`

const beaconProcfile = `# Development processes.
# console: ng serve with /api proxied.
spanner: podman run --rm -p 127.0.0.1:${SPANNER_EMULATOR_PORT}:9010 gcr.io/cloud-spanner-emulator/emulator:1.5.56
server: bash -c 'go run ./cmd/bootstrap && go run .'
console: bash -c 'cd web && bun install && API_PORT=${PORT} env -u PORT bun run start:console'
`

// beaconGoMod is the fixture's go.mod: a module requiring nothing, so a tidy script
// shows what a change made it require.
const beaconGoMod = "module example.com/acme/beacon\n\ngo 1.26\n"

// beacon writes a flat application with one console project, plus any extra files, and
// discovers it.
func beacon(t *testing.T, extra map[string]string) *app.App {
	t.Helper()

	root := t.TempDir()
	files := map[string]string{
		"go.mod":                                         beaconGoMod,
		"cmd/generate/generate.go":                       "package generate\n\n//go:generate go run ./resourcegenerator\n",
		"cmd/generate/resourcegenerator/main.go":         beaconProgram,
		"pkg/resources/doc.go":                           "package resources\n",
		"app/doc.go":                                     "package app\n",
		"pkg/router/router.go":                           "package router\n",
		"Procfile":                                       beaconProcfile,
		"web/angular.json":                               beaconAngular,
		"web/package.json":                               beaconPackage,
		"web/console/proxy.conf.js":                      "module.exports = {\n  '/api/': {\n    target: 'http://127.0.0.1:8090',\n  },\n};\n",
		"web/console/tsconfig.app.json":                  "{\n  \"compilerOptions\": {\n    \"outDir\": \"../out-tsc/console\"\n  }\n}\n",
		"web/console/tsconfig.spec.json":                 "{\n  \"extends\": \"./tsconfig.app.json\",\n  \"include\": [\"src/**/*.spec.ts\"]\n}\n",
		"web/console/src/app/app.component.spec.ts":      "// the spec the copy carries over\n",
		"web/console/src/index.html":                     "<html>\n  <head>\n    <title>Beacon</title>\n    <base href=\"/\" />\n  </head>\n</html>\n",
		"web/console/src/environments/environment.ts":    "export const environment = {\n  production: false,\n  baseUrl: '',\n  apiUrl: '/api',\n};\n",
		"web/console/src/app/core/api/api.ts":            "import { Api } from '@app/service/zz_gen_api';\nexport const api = new Api();\n",
		"web/console/src/app/core/service/zz_gen_api.ts": "// generated\n",
		"web/console/node_modules/left/index.js":         "// installed\n",
	}
	for rel, content := range extra {
		files[rel] = content
	}
	for rel, content := range files {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a, err := app.Discover(root)
	if err != nil {
		t.Fatalf("app.Discover() error = %v", err)
	}

	return a
}

// fakeExec answers the go commands a transition runs. go mod tidy edits go.mod as its
// script says (nothing, without one) or fails as the script does; a generate program run
// alone (go run ./<site>generator) writes what its script says, or fails as the script
// does; go generate prints out, or fails with err and its output.
type fakeExec struct {
	calls []string
	// dirs are the directories the calls ran in, by the calls' order.
	dirs []string
	out  string
	err  error
	// bun stands in for bun, run in dir with args; where it is nil bun succeeds and
	// writes nothing.
	bun func(dir string, args []string) ([]byte, error)
	// tidy stands in for go mod tidy's edit of go.mod, or its failure.
	tidy func() error
	// program stands in for what a site's generate program writes when it runs alone,
	// or its failure.
	program func() error
	// tolerant stands in for go mod tidy -e, the tidy that leaves a package the
	// regeneration is yet to write be, or its failure.
	tolerant func() error
}

func (f *fakeExec) Run(_ context.Context, dir string, _ []string, name string, args ...string) ([]byte, error) {
	call := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, call)
	f.dirs = append(f.dirs, dir)
	if name == "bun" {
		if f.bun != nil {
			return f.bun(dir, args)
		}

		return []byte{}, nil
	}
	if call == "go mod tidy" {
		if f.tidy != nil {
			if err := f.tidy(); err != nil {
				return []byte("go: tidy: boom\n"), err
			}
		}

		return []byte{}, nil
	}
	if call == "go mod tidy -e" {
		if f.tolerant != nil {
			if err := f.tolerant(); err != nil {
				return []byte("go: tidy -e: boom\n"), err
			}
		}

		return []byte{}, nil
	}
	if name == "go" && len(args) > 0 && args[0] == "run" {
		if f.program != nil {
			if err := f.program(); err != nil {
				return []byte("generation: boom\n"), err
			}
		}

		return []byte{}, nil
	}
	if f.err != nil {
		return []byte("generation: boom\n"), f.err
	}

	return []byte(f.out), nil
}

// tidied is a tidy script that leaves go.mod as go mod tidy would: goMod.
func tidied(a *app.App, goMod string) func() error {
	return func() error {
		return os.WriteFile(a.Abs("go.mod"), []byte(goMod), 0o644)
	}
}

// regenerated is the command sequence a transition that regenerates runs: the module is
// made whole, then the programs run.
var regenerated = []string{"go mod tidy", "go generate ./..."}

// noGoModLine fails the test when a did line reports a go.mod change, for a change whose
// tidy changed nothing.
func noGoModLine(t *testing.T, did []string) {
	t.Helper()

	for _, d := range did {
		if strings.HasPrefix(d, "go.mod:") {
			t.Errorf("Did reports a go.mod change the tidy did not make: %q", d)
		}
	}
}

func read(t *testing.T, a *app.App, rel string) string {
	t.Helper()

	data, err := os.ReadFile(a.Abs(rel))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}

	return string(data)
}

func TestOutletValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		outlet  Outlet
		wantErr string
	}{
		{name: "a session outlet", outlet: Outlet{Name: "portal", Prefix: "portal/api", Sessions: true}},
		{name: "an API-key outlet", outlet: Outlet{Name: "machines", Prefix: "machines"}},
		{name: "the reserved name", outlet: Outlet{Name: "default", Prefix: "x"}, wantErr: `outlet name "default"`},
		{name: "a name that is not an identifier", outlet: Outlet{Name: "my-portal", Prefix: "x"}, wantErr: `outlet name "my-portal"`},
		{name: "a prefix with a leading slash", outlet: Outlet{Name: "portal", Prefix: "/portal"}, wantErr: `outlet prefix "/portal"`},
		{name: "an empty prefix", outlet: Outlet{Name: "portal"}, wantErr: `outlet prefix ""`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tt.outlet.Validate(beacon(t, nil))
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate() error = %v", err)
				}

				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Validate() error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestOutletApply(t *testing.T) {
	t.Parallel()

	const program = "cmd/generate/resourcegenerator/main.go"
	sessionsProgram := strings.Replace(beaconProgram,
		"\t\tgeneration.GenerateRoutes(\"pkg/router\", \"api\"),\n",
		"\t\tgeneration.GenerateRoutes(\"pkg/router\", \"api\"),\n\t\tgeneration.WithRouterOutlet(\"portal\", \"portal/api\", generation.ServesSessions()),\n", 1)
	sessionsProgram = strings.Replace(sessionsProgram,
		"\t\t\tgeneration.GenerateEnums(),\n\t\t),\n\t)\n",
		"\t\t\tgeneration.GenerateEnums(),\n\t\t),\n"+
			"\t\tgeneration.GenerateTypescript(\"web/portal/src/app/core/service\",\n"+
			"\t\t\tgeneration.ForOutlet(\"portal\"),\n"+
			"\t\t\tgeneration.GenerateMetadata(),\n"+
			"\t\t\tgeneration.GeneratePermissions(),\n"+
			"\t\t\tgeneration.GenerateEnums(),\n"+
			"\t\t),\n\t)\n", 1)
	// sessionDid is what a session outlet on the fixture does: its browser project is the
	// skeleton's, rendered for the placeholder auth since the fixture has none, and its
	// program generates no management of an auth, so the project's pages of that
	// management are taken out.
	sessionDid := []string{
		`cmd/generate/resourcegenerator/main.go: added WithRouterOutlet("portal", "portal/api", generation.ServesSessions())`,
		`cmd/generate/resourcegenerator/main.go: added GenerateTypescript("web/portal/src/app/core/service", ForOutlet("portal"), ...) with the default target's options`,
		"web/portal: the portal browser project, rendered from the skeleton under the name Beacon Portal, with its API at /portal/api and its pages under /portal/",
		"web/portal/src/app/app.routes.ts: without the pages of the staff auth's management (the identityRoutes spreads and what they alone used): the outlet's program generates no management of the staff auth, so its API description names no such page, and the library refuses a request for one when the application loads",
		"web/portal/src/app/app.menus.ts: without the pages of the staff auth's management (the identityMenuPages spreads and what they alone used, and the groups and menus that were left empty): the outlet's program generates no management of the staff auth, so its API description names no such page, and the library refuses a request for one when the application loads",
		"web/portal/src/app/app.menus.spec.ts: without its test of a page the routes carry and no menu places: it expected pages of the staff auth's management, which were taken out of the routes and the menu file; its test that every page the routes carry is placed stays",
		"web/portal/src/app/app.dialogs.spec.ts: written again without its test of the dialog that invites a person: the outlet's program generates no management of the staff auth, so its API description names no such page, and the library refuses a request for one",
		"web/angular.json: added the portal project as the skeleton declares its browser project, serving under /portal on port 4301",
		"web/package.json: added start:portal and extended build, lint, and test to the portal project",
		"Procfile: added the portal process, running start:portal as the skeleton's browser process does",
		"ran go generate ./..., which emitted the portal outlet's routes and handlers and its browser client",
	}
	machinesProgram := strings.Replace(beaconProgram,
		"\t\tgeneration.GenerateRoutes(\"pkg/router\", \"api\"),\n",
		"\t\tgeneration.GenerateRoutes(\"pkg/router\", \"api\"),\n\t\tgeneration.WithRouterOutlet(\"machines\", \"machines\"),\n", 1)

	tests := []struct {
		name   string
		outlet Outlet
		// files are further files of the fixture, by path.
		files        map[string]string
		generateErr  error
		wantErr      string
		generateOut  string
		wantWarnings []string
		wantProgram  string
		wantDid      []string
		wantSkipped  []string
		wantToRead   []string
		check        func(t *testing.T, a *app.App)
	}{
		{
			// The console's brand, title, component and start script are its own: none
			// reaches the new project or its registrations.
			name:   "a session outlet beside a console of its own: nothing of the console's is carried",
			outlet: Outlet{Name: "portal", Prefix: "portal/api", Sessions: true},
			files: map[string]string{
				"web/console/brand.json":                  "{\n  \"name\": \"Harbor Lights\",\n  \"logo\": \"logo.png\",\n  \"primaryColor\": \"#aa0000\"\n}\n",
				"web/console/src/app/harbor.component.ts": "export class HarborComponent {}\n",
				"web/console/src/index.html":              "<html>\n  <head>\n    <title>Harbor Lights</title>\n    <base href=\"/\" />\n  </head>\n</html>\n",
			},
			wantProgram: sessionsProgram,
			wantDid:     sessionDid,
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				if got := read(t, a, "web/portal/brand.json"); strings.Contains(got, "Harbor Lights") || !strings.Contains(got, "\"name\": \"Beacon Portal\"") {
					t.Errorf("the portal's brand.json is not the skeleton's under the name Beacon Portal:\n%s", got)
				}
				if got := read(t, a, "web/portal/src/index.html"); strings.Contains(got, "Harbor Lights") || !strings.Contains(got, "<title>Beacon Portal</title>") {
					t.Errorf("the portal's index.html is not the skeleton's under the name Beacon Portal:\n%s", got)
				}
				if _, err := os.Stat(a.Abs("web/portal/src/app/harbor.component.ts")); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("the console's component reached the portal: %v", err)
				}
			},
		},
		{
			name:        "a session outlet",
			outlet:      Outlet{Name: "portal", Prefix: "portal/api", Sessions: true},
			wantProgram: sessionsProgram,
			wantDid:     sessionDid,
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				if got := read(t, a, "web/portal/proxy.conf.js"); !strings.Contains(got, "'/portal/api/': {") {
					t.Errorf("proxy.conf.js = %q", got)
				}
				if got := read(t, a, "web/portal/src/index.html"); !strings.Contains(got, `<base href="/portal/" />`) {
					t.Errorf("index.html = %q", got)
				}
				if got := read(t, a, "web/portal/src/environments/environment.ts"); !strings.Contains(got, "baseUrl: '/portal/',\n  apiUrl: '/portal/api',") {
					t.Errorf("environment.ts = %q", got)
				}
				if got := read(t, a, "web/portal/tsconfig.app.json"); !strings.Contains(got, "out-tsc/portal") {
					t.Errorf("tsconfig.app.json = %q", got)
				}
				// The spec tsconfig and the specs are the skeleton's: the project tests as the skeleton's does.
				if got := read(t, a, "web/portal/tsconfig.spec.json"); !strings.Contains(got, "./tsconfig.app.json") || !strings.Contains(got, "out-tsc/spec/portal") {
					t.Errorf("tsconfig.spec.json = %q", got)
				}
				if _, err := os.Stat(a.Abs("web/portal/src/app/app.component.spec.ts")); err != nil {
					t.Errorf("the skeleton's spec was not written: %v", err)
				}
				if got := read(t, a, "web/portal/src/app/core/api/api.ts"); !strings.Contains(got, "zz_gen_api") {
					t.Errorf("api.ts = %q", got)
				}
				for _, absent := range []string{"web/portal/src/app/core/service/zz_gen_api.ts", "web/portal/node_modules/left/index.js"} {
					if _, err := os.Stat(a.Abs(absent)); !errors.Is(err, os.ErrNotExist) {
						t.Errorf("%s exists in the copy", absent)
					}
				}

				var workspace struct {
					Projects map[string]struct {
						Root       string `json:"root"`
						SourceRoot string `json:"sourceRoot"`
						Architect  struct {
							Build struct {
								Options struct {
									BaseHref   string `json:"baseHref"`
									OutputPath struct {
										Base string `json:"base"`
									} `json:"outputPath"`
									TsConfig string `json:"tsConfig"`
								} `json:"options"`
							} `json:"build"`
							Serve struct {
								Options struct {
									ServePath   string `json:"servePath"`
									ProxyConfig string `json:"proxyConfig"`
								} `json:"options"`
								Configurations struct {
									Development struct {
										Port        int    `json:"port"`
										BuildTarget string `json:"buildTarget"`
									} `json:"development"`
								} `json:"configurations"`
							} `json:"serve"`
							Test struct {
								Builder string `json:"builder"`
								Options struct {
									TsConfig string `json:"tsConfig"`
								} `json:"options"`
							} `json:"test"`
						} `json:"architect"`
					} `json:"projects"`
				}
				if err := json.Unmarshal([]byte(read(t, a, "web/angular.json")), &workspace); err != nil {
					t.Fatalf("angular.json after the addition is not JSON: %v", err)
				}
				portal, ok := workspace.Projects["portal"]
				if !ok {
					t.Fatalf("angular.json has no portal project: %v", workspace.Projects)
				}
				got := []string{
					portal.Root, portal.SourceRoot, portal.Architect.Build.Options.BaseHref, portal.Architect.Build.Options.OutputPath.Base,
					portal.Architect.Build.Options.TsConfig, portal.Architect.Serve.Options.ServePath, portal.Architect.Serve.Options.ProxyConfig,
					portal.Architect.Serve.Configurations.Development.BuildTarget,
					portal.Architect.Test.Builder, portal.Architect.Test.Options.TsConfig,
				}
				want := []string{"portal", "portal/src", "/portal/", "dist/portal", "portal/tsconfig.app.json", "/portal", "portal/proxy.conf.js", "portal:build:development", "@angular/build:unit-test", "portal/tsconfig.spec.json"}
				if diff := cmp.Diff(want, got); diff != "" {
					t.Errorf("portal project mismatch (-want +got):\n%s", diff)
				}
				if portal.Architect.Serve.Configurations.Development.Port != 4301 {
					t.Errorf("portal port = %d, want 4301", portal.Architect.Serve.Configurations.Development.Port)
				}
				if console := workspace.Projects["console"]; console.Root != "console" || console.Architect.Serve.Options.ServePath != "/" {
					t.Errorf("console project changed: %+v", console)
				}

				pkg := read(t, a, "web/package.json")
				for _, want := range []string{
					"    \"start:console\": \"ng serve console --no-hmr\",\n    \"start:portal\": \"ng serve portal --no-hmr\",\n",
					`"build": "ng build console --define \"APP_VERSION='${VERSION:-dev}'\" && ng build portal --define \"APP_VERSION='${VERSION:-dev}'\""`,
					`"lint": "ng lint console && ng lint portal"`,
					`"test": "ng test console --watch=false && ng test portal --watch=false"`,
				} {
					if !strings.Contains(pkg, want) {
						t.Errorf("package.json lacks %q:\n%s", want, pkg)
					}
				}
				if got := read(t, a, "Procfile"); !strings.Contains(got, "console: bash -c 'cd web && bun install && API_PORT=${PORT} env -u PORT bun run start:console'\nportal: bash -c 'for i in {1..600}; do (echo > /dev/tcp/127.0.0.1/${PORT}) >/dev/null 2>&1 && break || sleep 0.5; done; cd web && bun install && API_PORT=${PORT} env -u PORT bun run start:portal'\n") {
					t.Errorf("Procfile = %q", got)
				}
			},
		},
		{
			name:        "an API-key outlet",
			outlet:      Outlet{Name: "machines", Prefix: "machines"},
			wantProgram: machinesProgram,
			wantDid: []string{
				`cmd/generate/resourcegenerator/main.go: added WithRouterOutlet("machines", "machines")`,
				"ran go generate ./..., which emitted the machines outlet's routes and handlers",
			},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				if _, err := os.Stat(a.Abs("web/machines")); !errors.Is(err, os.ErrNotExist) {
					t.Error("an API-key outlet got a browser project")
				}
			},
		},
		{
			name:   "generation prints schema warnings",
			outlet: Outlet{Name: "machines", Prefix: "machines"},
			generateOut: "2026/09/22 10:00:00 Finished Resource generation in 1s\n" +
				"Warning: Reading lists in TenantId, RecordedAt DESC order with no index leading with those columns, so every page sorts the tenant's partition; wanted: CREATE INDEX ReadingsByTenantIdRecordedAt ON Readings(TenantId, RecordedAt DESC)\n" +
				"Warning: Comment resolves its tenant through AnnouncementId, Announcements.TenantId, so its lists scan all of Comments, every tenant, and no index on Comments changes that; a table listed at volume carries the tenant key on the row\n",
			wantProgram: machinesProgram,
			wantDid: []string{
				`cmd/generate/resourcegenerator/main.go: added WithRouterOutlet("machines", "machines")`,
				"ran go generate ./..., which emitted the machines outlet's routes and handlers",
			},
			wantWarnings: []string{
				"Reading lists in TenantId, RecordedAt DESC order with no index leading with those columns, so every page sorts the tenant's partition; wanted: CREATE INDEX ReadingsByTenantIdRecordedAt ON Readings(TenantId, RecordedAt DESC)",
				"Comment resolves its tenant through AnnouncementId, Announcements.TenantId, so its lists scan all of Comments, every tenant, and no index on Comments changes that; a table listed at volume carries the tenant key on the row",
			},
		},
		{
			name:        "generation fails",
			outlet:      Outlet{Name: "machines", Prefix: "machines"},
			generateErr: errors.New("exit status 1"),
			wantProgram: machinesProgram,
			wantErr:     "go generate ./... failed, so the outlet's routes, handlers, and client are not generated yet; fix the cause and run it:\ngeneration: boom",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := beacon(t, tt.files)
			exec := &fakeExec{err: tt.generateErr, out: tt.generateOut}
			ch, err := tt.outlet.Apply(t.Context(), a, exec)
			if diff := cmp.Diff(regenerated, exec.calls); diff != "" {
				t.Errorf("commands mismatch (-want +got):\n%s", diff)
			}
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Apply() error = %v, want %q", err, tt.wantErr)
				}
				// The refusal leaves the edits on disk for the author to build on.
				if diff := cmp.Diff(tt.wantProgram, read(t, a, program)); diff != "" {
					t.Errorf("program mismatch (-want +got):\n%s", diff)
				}

				return
			}
			if err != nil {
				t.Fatalf("Apply() error = %v", err)
			}
			if diff := cmp.Diff(tt.wantWarnings, ch.Warnings); diff != "" {
				t.Errorf("Warnings mismatch (-want +got):\n%s", diff)
			}
			if len(tt.wantWarnings) > 0 && !strings.Contains(ch.Text(), "go generate printed these schema warnings; each is fixed in the schema or accepted by pinning its typed value in the program's warnings test:\n\n- "+tt.wantWarnings[0]+"\n") {
				t.Errorf("Text() does not carry the warnings:\n%s", ch.Text())
			}
			if diff := cmp.Diff(tt.wantDid, ch.Did); diff != "" {
				t.Errorf("Did mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantSkipped, ch.Skipped); diff != "" {
				t.Errorf("Skipped mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantToRead, ch.ToRead); diff != "" {
				t.Errorf("ToRead mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantProgram, read(t, a, program)); diff != "" {
				t.Errorf("program mismatch (-want +got):\n%s", diff)
			}
			if tt.check != nil {
				tt.check(t, a)
			}
		})
	}
}

// beaconRouterProgram is beaconProgram with the generated router declared: the console
// is the default outlet on the staff auth with its browser application at /.
var beaconRouterProgram = strings.Replace(beaconProgram,
	"\t\tgeneration.GenerateRoutes(\"pkg/router\", \"api\"),\n",
	"\t\tgeneration.GenerateRouter(),\n\t\tgeneration.GenerateRoutes(\"pkg/router\", \"api\",\n\t\t\tgeneration.Auth(\"example.com/acme/beacon/pkg/auth/staff\", generation.PasswordMethod()),\n\t\t\tgeneration.WebApp(\"/\"),\n\t\t),\n", 1)

// TestOutletApplyGeneratedRouter pins the declaration add outlet writes under the
// generated router: a session outlet binds to the auth --auth names (the console's when
// none is named) and serves its browser application at /<name>, a machine outlet declares
// Tokens naming the auth whose Auth issues its tokens (the console's when none is named).
// The fixture has the staff auth (the console's) and a members auth to bind to.
func TestOutletApplyGeneratedRouter(t *testing.T) {
	t.Parallel()

	// movedConsole is the GenerateRoutes a console that left the root reads afterwards.
	const movedConsole = "\t\tgeneration.GenerateRoutes(\"pkg/router\", \"console/api\",\n\t\t\tgeneration.Auth(\"example.com/acme/beacon/pkg/auth/staff\", generation.PasswordMethod()),\n\t\t\tgeneration.WebApp(\"/console\"),\n\t\t),\n"
	// rootConsole is the console's GenerateRoutes as the fixture declares it.
	const rootConsole = "\t\tgeneration.GenerateRoutes(\"pkg/router\", \"api\",\n\t\t\tgeneration.Auth(\"example.com/acme/beacon/pkg/auth/staff\", generation.PasswordMethod()),\n\t\t\tgeneration.WebApp(\"/\"),\n\t\t),\n"
	moveDid := []string{
		`cmd/generate/resourcegenerator/main.go: with two browser applications none is mounted at /, so the default outlet's application moves to /console and its API to /console/api: GenerateRoutes("pkg/router", "console/api", ..., WebApp("/console")) in place of "api" and WebApp("/"); the regenerated router answers the root alone with a redirect to /console/`,
		"web/console: the console project serves under /console/ with its API at /console/api (angular.json baseHref and servePath, the proxy, the environments, the base element)",
		`app/assets.go:11: the App builds the console's served browser app under /console, where the generated router mounts it now: NewBrowserApp(..., "/console") in place of "/"`,
		"the console's API was under /api and is under /console/api, and the application's own Go, README, process files and environment template say so where they named the old path; they were rewritten as text, so read each line: Procfile:2; README.md:3, 5; test/integration/login_test.go:5, 9",
	}
	// What a move wrote without reading the code: the lines that named the old prefix,
	// rewritten as text. The portal is the skeleton's, so nothing of it is to be read.
	moveToRead := []string{
		"5 line(s) that named /api were rewritten as text to name /console/api; read them (git show): Procfile; README.md; test/integration/login_test.go",
	}
	// What the fixture leaves for the agent: a login page named outside the settings of
	// the console's auth, which the command does not read, and an App that is not the
	// base's, so the command has no Configurer to ask for the outlet's bundle on and no
	// handlers of the auth to return, and no main, so nothing serves the maintenance page
	// the portal's brand would be handed to.
	const loginPageSkipped = `pkg/config/site.go:5: LoginURL "/login" is the console's login page, which is now under /console/: "/console/login"`
	const brandSkipped = `main.go is not there, so nothing hands the maintenance page the brand of web/portal: add it to the brands the main serving it gives maintenance.Serve (maintenance.Brands{"/portal": brand.Portal()})`
	const portalSkipped = `no file declares a Configurer interface, so the App does not serve the portal outlet yet: the generated router's Handlers requires Portal() returning the %s auth's session handlers (router.PortalSession), and PortalDeepLink and PortalAssets serving the outlet's built bundle from a directory the configuration names (resource.NewBrowserApp(<directory>, "/portal"), with web/dist/portal as the directory by default)`
	machinesSkipped := []string{
		"app/assets.go: App holds no *staff.Handlers, so Machines() is not declared: the generated router's Handlers requires Machines() returning the outlet's token check (MachinesTokens), which the staff auth's handlers return from MachinesTokens()",
	}
	// The device page a machine outlet's auth names, handed where the console has no routes.
	machinesHanded := []Handed{{
		File: "web/console/src/app/app.routes.ts",
		What: "the default outlet's browser project has no routes the command reads (app/app.routes.ts under its source root), so the device page is not mounted: mount the library's device approval page (DeviceApprovalComponent of @impulseframework/resource-angular/tokens) at /device, among the signed-in pages of the browser application that binds to the staff auth, as the reference's console does (app/components/ui/device/device.component.ts and the device route of its app/app.routes.ts)",
		Text: deviceRouteAtDevice,
	}}
	// What the fixture's own comments leave to the agent: the App and the program say
	// nothing of the console at the root in the skeleton's words, so none is reworded.
	moveHanded := []Handed{
		// The fixture's Procfile opens with a comment of its own, so the tool's comment
		// for the two browser processes is handed over.
		{
			File: "Procfile",
			What: "the comment at its head is not the one impulse writes for the browser applications the workspace had, so it was left as it is: where it no longer describes the browser processes as they are, say so. The tool's comment for them now:",
			Text: strings.TrimSuffix(portalProcfileComment, "\n"),
		},
		{File: "app/assets.go", What: "no comment here says the console's bundle is served \"at /\" as the skeleton's does, so none was reworded: where one still says so, it is served under `/console` now."},
		{File: "cmd/generate/resourcegenerator/main.go", What: "its comment does not say the default outlet's browser application is \"at /.\" as the skeleton's does, so it was not reworded: where it still says the application is at the root, it is at `/console` now. Change the comment and nothing else in the file."},
		// The fixture's README opens in its own words, so the opening for two browser
		// applications is handed over.
		{
			File: "README.md",
			What: "its opening is not the paragraph impulse writes, so it was left as it is: where it no longer says what the application is, say it. The tool's paragraph for the application as it is now:",
			Text: "An application on the Impulse Framework.\nOne site, two browser applications (`console` and `portal`), no tenancy.",
		},
	}

	tests := []struct {
		name        string
		outlet      Outlet
		wantErr     string
		wantCommand string
		wantDid     string
		// wantMoved pins the console's move: the Did lines after the project copy, the
		// application's own sources rewritten after it, and the program.
		wantMoved bool
		// wantSkipped is what the fixture, which is not the base, leaves for the agent;
		// wantToRead what the change wrote without reading the code.
		wantSkipped []string
		wantToRead  []string
		wantHanded  []Handed
		wantProgram []string
		wantAbsent  []string
		wantCookie  string
		// refuse is a word no file of the outlet's browser project holds.
		refuse []string
		// edit changes the fixture's files before the command.
		edit func(files map[string]string)
	}{
		{
			name:        "a session outlet on the console's auth",
			outlet:      Outlet{Name: "portal", Prefix: "portal/api", Sessions: true, Fresh: true},
			wantCommand: "impulse add outlet portal --prefix portal/api --auth staff",
			wantDid:     `cmd/generate/resourcegenerator/main.go: added WithRouterOutlet("portal", "portal/api", generation.Auth("example.com/acme/beacon/pkg/auth/staff", generation.PasswordMethod()), generation.WebApp("/portal"))`,
			wantMoved:   true,
			wantProgram: []string{
				"\t\tgeneration.GenerateRouter(),\n",
				movedConsole,
				"\t\tgeneration.WithRouterOutlet(\"portal\", \"portal/api\",\n\t\t\tgeneration.Auth(\"example.com/acme/beacon/pkg/auth/staff\", generation.PasswordMethod()),\n\t\t\tgeneration.WebApp(\"/portal\"),\n\t\t),\n",
			},
			wantSkipped: []string{loginPageSkipped, brandSkipped, fmt.Sprintf(portalSkipped, "staff")},
			wantToRead:  moveToRead,
			wantHanded:  moveHanded,
			wantAbsent:  []string{"ServesSessions", rootConsole},
			wantCookie:  "cookieName: 'staff-xsrf'",
		},
		{
			name:        "a session outlet bound to a named auth",
			outlet:      Outlet{Name: "portal", Prefix: "portal/api", Sessions: true, Auth: "members", Fresh: true},
			wantCommand: "impulse add outlet portal --prefix portal/api --auth members",
			wantDid:     `cmd/generate/resourcegenerator/main.go: added WithRouterOutlet("portal", "portal/api", generation.Auth("example.com/acme/beacon/pkg/auth/members", generation.PasswordMethod()), generation.WebApp("/portal"))`,
			wantMoved:   true,
			wantProgram: []string{
				movedConsole,
				"\t\tgeneration.WithRouterOutlet(\"portal\", \"portal/api\",\n\t\t\tgeneration.Auth(\"example.com/acme/beacon/pkg/auth/members\", generation.PasswordMethod()),\n\t\t\tgeneration.WebApp(\"/portal\"),\n\t\t),\n",
			},
			wantSkipped: []string{loginPageSkipped, brandSkipped, fmt.Sprintf(portalSkipped, "members")},
			wantToRead:  moveToRead,
			wantHanded:  moveHanded,
			wantAbsent:  []string{"ServesSessions", rootConsole},
			wantCookie:  "cookieName: 'members-xsrf'",
			refuse:      []string{"staff", "Staff"},
		},
		{
			name:        "a session outlet bound to an auth whose construction names a cookie of its own",
			outlet:      Outlet{Name: "portal", Prefix: "portal/api", Sessions: true, Auth: "members", Fresh: true},
			wantCommand: "impulse add outlet portal --prefix portal/api --auth members",
			wantDid:     `cmd/generate/resourcegenerator/main.go: added WithRouterOutlet("portal", "portal/api", generation.Auth("example.com/acme/beacon/pkg/auth/members", generation.PasswordMethod()), generation.WebApp("/portal"))`,
			wantMoved:   true,
			wantSkipped: []string{loginPageSkipped, brandSkipped, fmt.Sprintf(portalSkipped, "members")},
			wantToRead:  moveToRead,
			wantHanded:  moveHanded,
			wantCookie:  "cookieName: 'members-token'",
			refuse:      []string{"members-xsrf", "staff"},
			edit: func(files map[string]string) {
				files["pkg/auth/members/members.go"] = strings.Replace(files["pkg/auth/members/members.go"], `XSRFCookie = Name + "-xsrf"`, `XSRFCookie = "members-token"`, 1)
			},
		},
		{
			name:    "a session outlet bound to an auth the application lacks",
			outlet:  Outlet{Name: "portal", Prefix: "portal/api", Sessions: true, Auth: "partners"},
			wantErr: "no auth package pkg/auth/partners to bind the portal outlet to; the auths are members, staff",
		},
		{
			// No second browser application arrives, so the console stays at the root.
			name:        "a machine outlet carrying the console's auth's tokens",
			outlet:      Outlet{Name: "machines", Prefix: "machines"},
			wantCommand: "impulse add outlet machines --prefix machines --tokens staff",
			wantDid:     `cmd/generate/resourcegenerator/main.go: added WithRouterOutlet("machines", "machines", generation.Tokens("example.com/acme/beacon/pkg/auth/staff"))`,
			wantProgram: []string{"\t\tgeneration.WithRouterOutlet(\"machines\", \"machines\", generation.Tokens(\"example.com/acme/beacon/pkg/auth/staff\")),\n", rootConsole},
			wantSkipped: machinesSkipped,
			wantHanded:  machinesHanded,
			wantAbsent:  []string{"ServesSessions", "console/api", "APIKey"},
		},
		{
			name:    "a machine outlet carrying the tokens of an auth no session outlet binds to",
			outlet:  Outlet{Name: "machines", Prefix: "machines", Auth: "members"},
			wantErr: "the members auth serves no session outlet, so its Auth cannot issue the machines outlet's tokens; a machine outlet carries the tokens of an auth a session outlet binds to, where its people issue them, and those auths are staff",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			files := authFiles(t)
			files["cmd/generate/resourcegenerator/main.go"] = beaconRouterProgram
			files["pkg/auth/members/members.go"] = strings.ReplaceAll(strings.ReplaceAll(files["pkg/auth/staff/staff.go"], "staff", "members"), "Staff", "Members")
			files["pkg/auth/members/password.go"] = strings.ReplaceAll(strings.ReplaceAll(files["pkg/auth/staff/password.go"], "staff", "members"), "Staff", "Members")
			files["web/console/src/app/app.config.ts"] = "provideHttpClient(withXsrfConfiguration({ cookieName: 'staff-xsrf' }));\n"
			// What a move leaves for the agent: the App's bundle served at the root (the
			// resource package's served browser app, as the skeletons build it), a login page,
			// a test naming the prefix, and the prose; a generated file naming it is not read.
			files["app/assets.go"] = "package app\n\nimport (\n\t\"net/http\"\n\n\t\"github.com/impulseframework/impulse/resource\"\n)\n\ntype App struct{ console *resource.BrowserApp }\n\nfunc New(dist string) *App { return &App{console: resource.NewBrowserApp(dist, \"/\")} }\n\nfunc (a *App) DeepLink(next http.Handler) http.Handler { return a.console.DeepLink(next) }\n"
			files["pkg/config/site.go"] = "package config\n\n// Settings for the console's auth.\nvar settings = struct{ LoginURL string }{\n\tLoginURL: \"/login\",\n}\n"
			files["test/integration/login_test.go"] = "package integration\n\nimport \"testing\"\n\nconst session = \"/api/user/session\"\n\nfunc TestLogin(t *testing.T) {\n\tt.Log(session)\n\tt.Log(\"/api/permission-digest\")\n}\n"
			files["pkg/router/zz_gen_router.go"] = "package router\n\nconst prefix = \"/api/\"\n"
			files["README.md"] = "# beacon\n\nThe console on `/api`.\n\nRoutes under `/api/tenants/{tenantID}/`; the portal on `/portal/api`; the Go API package google.golang.org/api is not it.\n"
			if tt.edit != nil {
				tt.edit(files)
			}
			a := beacon(t, files)
			ch, err := tt.outlet.Apply(t.Context(), a, &fakeExec{})
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Apply() error = %v, want %q", err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("Apply() error = %v", err)
			}
			if ch.Command != tt.wantCommand {
				t.Errorf("Command = %q, want %q", ch.Command, tt.wantCommand)
			}
			if len(ch.Did) == 0 || ch.Did[0] != tt.wantDid {
				t.Errorf("Did[0] = %q, want %q", ch.Did, tt.wantDid)
			}
			if tt.wantCookie != "" {
				if got := read(t, a, "web/"+tt.outlet.Name+"/src/app/app.config.ts"); !strings.Contains(got, tt.wantCookie) {
					t.Errorf("app.config.ts = %q, want %q", got, tt.wantCookie)
				}
			}
			for _, word := range tt.refuse {
				for rel, text := range projectFiles(t, a, "web/"+tt.outlet.Name) {
					if strings.Contains(text, word) {
						t.Errorf("%s holds %q", rel, word)
					}
				}
			}
			var wantMoveDid []string
			if tt.wantMoved {
				wantMoveDid = moveDid
			}
			gotMoveDid := []string(nil)
			for _, d := range ch.Did {
				if strings.Contains(d, "moves to /console") || strings.Contains(d, "serves under /console/") || strings.Contains(d, "served browser app under /console") || strings.Contains(d, "is under /console/api") {
					gotMoveDid = append(gotMoveDid, d)
				}
			}
			if diff := cmp.Diff(wantMoveDid, gotMoveDid); diff != "" {
				t.Errorf("the move's Did lines mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantSkipped, ch.Skipped); diff != "" {
				t.Errorf("Skipped mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantToRead, ch.ToRead); diff != "" {
				t.Errorf("ToRead mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantHanded, ch.Handed, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("Handed mismatch (-want +got):\n%s", diff)
			}
			// The application's own sources after the move: the App's bundle, the tests and
			// the prose name the console's new place; a longer path, another module's and
			// a generated file are as they were, and so is the login page the command does
			// not read.
			ownFiles := map[string]string{
				"app/assets.go":                  "func New(dist string) *App { return &App{console: resource.NewBrowserApp(dist, \"/\")} }\n",
				"test/integration/login_test.go": "const session = \"/api/user/session\"\n\nfunc TestLogin(t *testing.T) {\n\tt.Log(session)\n\tt.Log(\"/api/permission-digest\")\n}\n",
				"README.md":                      "The console on `/api`.\n\nRoutes under `/api/tenants/{tenantID}/`; the portal on `/portal/api`; the Go API package google.golang.org/api is not it.\n",
				"Procfile":                       "# console: ng serve with /api proxied.\n",
				"pkg/router/zz_gen_router.go":    "const prefix = \"/api/\"\n",
				"pkg/config/site.go":             "\tLoginURL: \"/login\",\n",
			}
			if tt.wantMoved {
				ownFiles["app/assets.go"] = "func New(dist string) *App { return &App{console: resource.NewBrowserApp(dist, \"/console\")} }\n"
				ownFiles["test/integration/login_test.go"] = "const session = \"/console/api/user/session\"\n\nfunc TestLogin(t *testing.T) {\n\tt.Log(session)\n\tt.Log(\"/console/api/permission-digest\")\n}\n"
				ownFiles["README.md"] = "The console on `/console/api`.\n\nRoutes under `/console/api/tenants/{tenantID}/`; the portal on `/portal/api`; the Go API package google.golang.org/api is not it.\n"
				ownFiles["Procfile"] = "# console: ng serve with /console/api proxied.\n"
			} else {
				// A machine outlet's tokens are the console's auth's: its generated opening
				// registers the outlet, so its file is left as it is, and the data level names
				// the device page.
				ownFiles["pkg/auth/staff/staff.go"] = "\topened, err := staffidentity.Open(ctx, db, &staffidentity.Opening{\n"
				ownFiles["pkg/config/data.go"] = "&staff.Settings{CookieKey: cookieKey, DevicePage: \"/device\"}"
			}
			for rel, want := range ownFiles {
				if got := read(t, a, rel); !strings.Contains(got, want) {
					t.Errorf("%s = %q, want %q", rel, got, want)
				}
			}
			consoleFiles := map[string]string{
				"web/console/proxy.conf.js":                   "'/api/': {",
				"web/console/src/index.html":                  `<base href="/" />`,
				"web/console/src/environments/environment.ts": "baseUrl: '',\n  apiUrl: '/api',",
			}
			if tt.wantMoved {
				consoleFiles = map[string]string{
					"web/console/proxy.conf.js":                   "'/console/api/': {",
					"web/console/src/index.html":                  `<base href="/console/" />`,
					"web/console/src/environments/environment.ts": "baseUrl: '/console/',\n  apiUrl: '/console/api',",
				}
			}
			for rel, want := range consoleFiles {
				if got := read(t, a, rel); !strings.Contains(got, want) {
					t.Errorf("%s = %q, want %q", rel, got, want)
				}
			}
			var workspace struct {
				Projects map[string]struct {
					Architect struct {
						Build struct {
							Options struct {
								BaseHref string `json:"baseHref"`
							} `json:"options"`
						} `json:"build"`
						Serve struct {
							Options struct {
								ServePath string `json:"servePath"`
							} `json:"options"`
						} `json:"serve"`
					} `json:"architect"`
				} `json:"projects"`
			}
			if err := json.Unmarshal([]byte(read(t, a, "web/angular.json")), &workspace); err != nil {
				t.Fatalf("angular.json is not JSON: %v", err)
			}
			console := workspace.Projects["console"]
			wantBase, wantServe := "", "/"
			if tt.wantMoved {
				wantBase, wantServe = "/console/", "/console"
			}
			if console.Architect.Build.Options.BaseHref != wantBase || console.Architect.Serve.Options.ServePath != wantServe {
				t.Errorf("console baseHref %q, servePath %q; want %q, %q", console.Architect.Build.Options.BaseHref, console.Architect.Serve.Options.ServePath, wantBase, wantServe)
			}
			if tt.wantMoved {
				// The copy was taken before the move, so the portal reads as its own.
				if got := read(t, a, "web/portal/src/environments/environment.ts"); !strings.Contains(got, "baseUrl: '/portal/',\n  apiUrl: '/portal/api',") {
					t.Errorf("portal environment.ts = %q", got)
				}
			}
			for _, absent := range tt.wantAbsent {
				if got := read(t, a, "cmd/generate/resourcegenerator/main.go"); strings.Contains(got, absent) {
					t.Errorf("program has %q:\n%s", absent, got)
				}
			}
			for _, want := range tt.wantProgram {
				if got := read(t, a, "cmd/generate/resourcegenerator/main.go"); !strings.Contains(got, want) {
					t.Errorf("program lacks %q:\n%s", want, got)
				}
			}
		})
	}
}

func TestChangeText(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		change Change
		want   string
	}{
		{
			name:   "everything done",
			change: Change{Command: "impulse add outlet portal --prefix portal/api --auth staff", Did: []string{"a", "b"}},
			want:   "`impulse add outlet portal --prefix portal/api --auth staff` made these changes and staged them:\n\n- a\n- b\n",
		},
		{
			name:   "with skips",
			change: Change{Command: "impulse add outlet machines --prefix machines --tokens staff", Did: []string{"a"}, Skipped: []string{"s"}},
			want:   "`impulse add outlet machines --prefix machines --tokens staff` made these changes and staged them:\n\n- a\n\nIt could not make these; they are yours:\n\n- s\n",
		},
		{
			name:   "committed by the command",
			change: Change{Command: "impulse new", Did: []string{"a"}, Skipped: []string{"s"}, Committed: true},
			want:   "`impulse new` made these changes and committed them:\n\n- a\n\nIt could not make these; they are yours:\n\n- s\n",
		},
		{
			name: "handed edits stand after the skipped and before the left, a text fenced under its item",
			change: Change{
				Command: "impulse add tenancy",
				Did:     []string{"a"},
				Skipped: []string{"s"},
				Handed: []Handed{
					{File: "web/console/src/app/app.menus.ts", What: "In the menu list, add the Tenants entry after the Users entry:", Text: "{ label: 'Tenants', route: 'tenants' },\n{ label: 'Plans', route: 'plans' },"},
					{File: "README.md", What: "In the opening paragraph, say the application is tenanted."},
				},
				Left:     []string{"u"},
				LeftNote: "The uses are yours.",
			},
			want: "`impulse add tenancy` made these changes and staged them:\n\n- a\n\n" +
				"It could not make these; they are yours:\n\n- s\n\n" +
				"It leaves these edits to you: it did not find the place it writes in, or saw that what it would write is wrong there, or cannot tell from the text what is meant. Each names the file, the place and the text:\n\n" +
				"- `web/console/src/app/app.menus.ts`: In the menu list, add the Tenants entry after the Users entry:\n\n" +
				"  ```\n  { label: 'Tenants', route: 'tenants' },\n  { label: 'Plans', route: 'plans' },\n  ```\n\n" +
				"- `README.md`: In the opening paragraph, say the application is tenanted.\n\n" +
				"The uses are yours.\n\n- u\n",
		},
		{
			name: "a handed text's empty line is written empty",
			change: Change{
				Command: "impulse add site portal",
				Handed:  []Handed{{File: "Procfile", What: "After the console's line, add:", Text: "portal: run\n\nportal-web: run\n"}},
			},
			want: "`impulse add site portal` made these changes and staged them:\n\n\n" +
				"It leaves these edits to you: it did not find the place it writes in, or saw that what it would write is wrong there, or cannot tell from the text what is meant. Each names the file, the place and the text:\n\n" +
				"- `Procfile`: After the console's line, add:\n\n" +
				"  ```\n  portal: run\n\n  portal-web: run\n  ```\n\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if diff := cmp.Diff(tt.want, tt.change.Text()); diff != "" {
				t.Errorf("Text() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestOutletApplyConsoleUnderPath pins the project written beside a console that already
// lives under its own path, the shape every browser outlet takes once there are two: the
// new outlet's project reads its own prefix and base path, from the skeleton's and not
// from the console's, and the console, off the root already, does not move. The console
// declares a brand of its own, which the new project does not carry.
func TestOutletApplyConsoleUnderPath(t *testing.T) {
	t.Parallel()

	program := strings.Replace(beaconRouterProgram,
		"\t\tgeneration.GenerateRoutes(\"pkg/router\", \"api\",\n\t\t\tgeneration.Auth(\"example.com/acme/beacon/pkg/auth/staff\", generation.PasswordMethod()),\n\t\t\tgeneration.WebApp(\"/\"),\n\t\t),\n",
		"\t\tgeneration.GenerateRoutes(\"pkg/router\", \"console/api\",\n\t\t\tgeneration.Auth(\"example.com/acme/beacon/pkg/auth/staff\", generation.PasswordMethod()),\n\t\t\tgeneration.WebApp(\"/console\"),\n\t\t),\n"+
			"\t\tgeneration.WithRouterOutlet(\"portal\", \"portal/api\",\n\t\t\tgeneration.Auth(\"example.com/acme/beacon/pkg/auth/staff\", generation.PasswordMethod()),\n\t\t\tgeneration.WebApp(\"/portal\"),\n\t\t),\n", 1)
	files := authFiles(t)
	files["cmd/generate/resourcegenerator/main.go"] = program
	files["web/angular.json"] = strings.Replace(strings.Replace(beaconAngular, `"servePath": "/",`, `"servePath": "/console",`, 1), "\"scripts\": []\n", "\"scripts\": [],\n            \"baseHref\": \"/console/\"\n", 1)
	files["web/console/proxy.conf.js"] = "module.exports = {\n  '/console/api/': {\n    target: 'http://127.0.0.1:8090',\n  },\n};\n"
	files["web/console/src/index.html"] = "<html>\n  <head>\n    <base href=\"/console/\" />\n  </head>\n</html>\n"
	files["web/console/src/environments/environment.ts"] = "export const environment = {\n  production: false,\n  baseUrl: '/console/',\n  apiUrl: '/console/api',\n};\n"
	files["web/console/public/manifest.webmanifest"] = "{\n  \"name\": \"Beacon\",\n  \"id\": \"/console/\",\n  \"scope\": \"./\",\n  \"start_url\": \"./\"\n}\n"
	files["web/console/brand.json"] = "{\n  \"name\": \"Harbor Lights\",\n  \"logo\": \"logo.png\",\n  \"primaryColor\": \"#005cbb\"\n}\n"
	files["app/assets.go"] = "package app\n\nimport (\n\t\"net/http\"\n\n\t\"github.com/jtwatson/spaassets\"\n)\n\nfunc (a *App) DeepLink(next http.Handler) http.Handler { return spaassets.DeepLink(next, \"/console/\") }\n"
	a := beacon(t, files)

	ch, err := Outlet{Name: "kiosk", Prefix: "kiosk/api", Sessions: true}.Apply(t.Context(), a, &fakeExec{})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	wantDid := []string{
		`cmd/generate/resourcegenerator/main.go: added WithRouterOutlet("kiosk", "kiosk/api", generation.Auth("example.com/acme/beacon/pkg/auth/staff", generation.PasswordMethod()), generation.WebApp("/kiosk"))`,
		`cmd/generate/resourcegenerator/main.go: added GenerateTypescript("web/kiosk/src/app/core/service", ForOutlet("kiosk"), ...) with the default target's options`,
		"web/kiosk: the kiosk browser project, rendered from the skeleton for the staff auth under the name Beacon Kiosk, with its API at /kiosk/api and its pages under /kiosk/",
		"web/kiosk/src/app/app.routes.ts: without the pages of the staff auth's management (the identityRoutes spreads and what they alone used): the outlet's program generates no management of the staff auth, so its API description names no such page, and the library refuses a request for one when the application loads",
		"web/kiosk/src/app/app.menus.ts: without the pages of the staff auth's management (the identityMenuPages spreads and what they alone used, and the groups and menus that were left empty): the outlet's program generates no management of the staff auth, so its API description names no such page, and the library refuses a request for one when the application loads",
		"web/kiosk/src/app/app.menus.spec.ts: without its test of a page the routes carry and no menu places: it expected pages of the staff auth's management, which were taken out of the routes and the menu file; its test that every page the routes carry is placed stays",
		"web/kiosk/src/app/app.dialogs.spec.ts: written again without its test of the dialog that invites a person: the outlet's program generates no management of the staff auth, so its API description names no such page, and the library refuses a request for one",
		"web/angular.json: added the kiosk project as the skeleton declares its browser project, serving under /kiosk on port 4301",
		"web/package.json: added start:kiosk and extended build, lint, and test to the kiosk project",
		"Procfile: added the kiosk process, running start:kiosk as the skeleton's browser process does",
		"ran go generate ./..., which emitted the kiosk outlet's routes and handlers and its browser client",
	}
	if diff := cmp.Diff(wantDid, ch.Did); diff != "" {
		t.Errorf("Did mismatch (-want +got):\n%s", diff)
	}
	// The fixture's App is not the base's: it has no Configurer to ask for the kiosk's
	// bundle on, so the Go half is the agent's, and the change says what it is.
	wantSkipped := []string{
		// The fixture's console names a logo it does not carry, so no brand is written for
		// the server until it does.
		"pkg/brand: the brands were not written for the server, since a brand does not read (web/console/brand.json names the logo logo.png, and no file is there: put a square PNG at least 512 pixels a side at web/console/logo.png); fix it and run impulse brand, which writes the server's brands and hands each to the main that serves it",
		`no file declares a Configurer interface, so the App does not serve the kiosk outlet yet: the generated router's Handlers requires Kiosk() returning the staff auth's session handlers (router.KioskSession), and KioskDeepLink and KioskAssets serving the outlet's built bundle from a directory the configuration names (resource.NewBrowserApp(<directory>, "/kiosk"), with web/dist/kiosk as the directory by default)`,
	}
	if diff := cmp.Diff(wantSkipped, ch.Skipped); diff != "" {
		t.Errorf("Skipped mismatch (-want +got):\n%s", diff)
	}
	// The console does not move, and the kiosk's project is the skeleton's: nothing is to
	// be read.
	if diff := cmp.Diff([]string(nil), ch.ToRead); diff != "" {
		t.Errorf("ToRead mismatch (-want +got):\n%s", diff)
	}
	for rel, want := range map[string]string{
		"web/kiosk/proxy.conf.js":                     "'/kiosk/api/': {",
		"web/kiosk/src/index.html":                    `<base href="/kiosk/" />`,
		"web/kiosk/public/manifest.webmanifest":       "\"id\": \"/kiosk/\",\n  \"scope\": \"./\",\n  \"start_url\": \"./\"",
		"web/kiosk/brand.json":                        "\"name\": \"Beacon Kiosk\",",
		"web/kiosk/src/environments/environment.ts":   "baseUrl: '/kiosk/',\n  apiUrl: '/kiosk/api',",
		"web/console/src/environments/environment.ts": "baseUrl: '/console/',\n  apiUrl: '/console/api',",
		"cmd/generate/resourcegenerator/main.go":      "\t\tgeneration.GenerateRoutes(\"pkg/router\", \"console/api\",\n",
	} {
		if got := read(t, a, rel); !strings.Contains(got, want) {
			t.Errorf("%s = %q, want %q", rel, got, want)
		}
	}
}

// TestRootMount pins the two shapes of an App serving the console's bundle at the root
// that a move lists for the agent: the resource package's served browser app built with
// "/" as its mount path, and the older spaassets deep link rewriting to "/". A bundle
// already under a mount path is not one.
func TestRootMount(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		line string
		want bool
	}{
		{name: "the served browser app at the root", line: `		console: resource.NewBrowserApp(cfg.ConsoleDist(), "/"),`, want: true},
		{name: "the older deep link at the root", line: `	return spaassets.DeepLink(next, "/")`, want: true},
		{name: "the served browser app under a mount path", line: `		console: resource.NewBrowserApp(cfg.ConsoleDist(), "/console"),`, want: false},
		{name: "the older deep link under a mount path", line: `	return spaassets.DeepLink(next, "/console/")`, want: false},
		{name: "a delegating handler names no mount path", line: `	return a.console.DeepLink(next)`, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := rootMountRE.MatchString(tt.line); got != tt.want {
				t.Errorf("rootMountRE.MatchString(%q) = %v, want %v", tt.line, got, tt.want)
			}
		})
	}
}

// TestOutletMeaningSaysWhoRenamesTheOldPath holds the brief of a session outlet to what
// the console's move did with the old API path: renamed as text inside impulse new, and
// handed to the agent by impulse add outlet.
func TestOutletMeaningSaysWhoRenamesTheOldPath(t *testing.T) {
	t.Parallel()

	const (
		rewritten = "The hand-written Go (tests included), the README, the process files and the environment template that named `/api` name `/console/api`; that rewrite is of text, so read each line the changes list."
		handed    = "The command renames the console's old API path in no other file, since nothing in the text tells the console's `/api` from another service's: the changes hand the rename to you in two edits, the project's proxy and environments, and every line of the hand-written Go (tests included), the README, the process files and the environment template that names `/api`."
		freshMove = "(the generator program, the project's `baseHref` and `servePath`, its proxy, environments, and base element)"
		addedMove = "(the generator program, the project's `baseHref` and `servePath`, its manifest's id and base element)"
	)
	for _, tt := range []struct {
		name         string
		fresh        bool
		want, refuse []string
	}{
		{name: "inside impulse new", fresh: true, want: []string{rewritten, freshMove}, refuse: []string{handed, addedMove}},
		{name: "by impulse add outlet", want: []string{handed, addedMove}, refuse: []string{rewritten, freshMove}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			meaning := Outlet{Name: "portal", Prefix: "portal/api", Sessions: true, Fresh: tt.fresh}.Meaning()
			for _, want := range tt.want {
				if !strings.Contains(meaning, want) {
					t.Errorf("Meaning() lacks %q", want)
				}
			}
			for _, refuse := range tt.refuse {
				if strings.Contains(meaning, refuse) {
					t.Errorf("Meaning() holds %q", refuse)
				}
			}
		})
	}
}

// TestOutletMeaningSaysToBrand holds the brief of a session outlet to saying what to do
// about the skeleton's brand the new browser application declares.
func TestOutletMeaningSaysToBrand(t *testing.T) {
	t.Parallel()

	meaning := Outlet{Name: "portal", Prefix: "portal/api", Sessions: true}.Meaning()
	for _, want := range []string{"is named for the application and the outlet (the application's name, then Portal), in its titles and in the skeleton's brand declaration it carries (`brand.json` in its directory)", "another name where it should have one", "run `impulse brand`", "the command writes that brand into `pkg/brand` and hands it to the maintenance page in the main (`maintenance.Brands`, under `/portal`), and the lines above say what it wrote and handed", "which writes them into the browser application and `pkg/brand` again"} {
		if !strings.Contains(meaning, want) {
			t.Errorf("Meaning() lacks %q:\n%s", want, meaning)
		}
	}
}

// projectFiles reads every file of a browser project by its root-relative path.
func projectFiles(t *testing.T, a *app.App, dir string) map[string]string {
	t.Helper()

	root, err := os.OpenRoot(a.Abs(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	files := map[string]string{}
	err = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			t.Fatal(err)
		}
		if d.IsDir() {
			return nil
		}
		data, err := root.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		files[path.Join(dir, p)] = string(data)

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	return files
}
