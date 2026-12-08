package names

import (
	"strings"
	"testing"
)

func TestApp(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		modulePath string
		want       string
	}{
		{name: "the last segment", modulePath: "example.com/acme/beacon", want: "beacon"},
		{name: "before a major version suffix", modulePath: "example.com/acme/beacon/v2", want: "beacon"},
		{name: "lowercased", modulePath: "github.com/CCCTeam/Beacon", want: "beacon"},
		{name: "a hyphenated segment", modulePath: "github.com/impulseframework/field-ops", want: "field-ops"},
		{name: "a bare host", modulePath: "example.com", want: "example.com"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := App(tt.modulePath); got != tt.want {
				t.Errorf("App() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestValidateApp(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		app     string
		wantErr bool
	}{
		{name: "a word", app: "beacon"},
		{name: "hyphens inside", app: "field-ops"},
		{name: "digits after the first letter", app: "tier2"},
		{name: "the longest allowed", app: strings.Repeat("a", 26)},
		{name: "empty", app: "", wantErr: true},
		{name: "uppercase", app: "Beacon", wantErr: true},
		{name: "a dot", app: "beacon.service", wantErr: true},
		{name: "an underscore", app: "beacon_web", wantErr: true},
		{name: "a leading hyphen", app: "-beacon", wantErr: true},
		{name: "a trailing hyphen", app: "beacon-", wantErr: true},
		{name: "a leading digit", app: "2beacon", wantErr: true},
		{name: "one over the limit", app: strings.Repeat("a", 27), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := ValidateApp(tt.app)
			if (err != nil) != tt.wantErr {
				t.Errorf("ValidateApp() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil && !strings.Contains(err.Error(), "application name") {
				t.Errorf("ValidateApp() error = %v, want it to name the application name", err)
			}
		})
	}
}

func TestRenameApp(t *testing.T) {
	t.Parallel()

	const env = "# Development environment for solo. Copy to .envrc and run `direnv allow`.\n" +
		"export APP_SERVICE_NAME=solo\n" +
		"export GOOGLE_CLOUD_SPANNER_PROJECT=solo-dev\n" +
		"export GOOGLE_CLOUD_SPANNER_INSTANCE_ID=solo\n" +
		"export PORT=8090\n" +
		"export SPANNER_EMULATOR_HOST=127.0.0.1:${SPANNER_EMULATOR_PORT}\n" +
		"# solo is the emulator's project too\n"
	const envWant = "# Development environment for beacon. Copy to .envrc and run `direnv allow`.\n" +
		"export APP_SERVICE_NAME=beacon\n" +
		"export GOOGLE_CLOUD_SPANNER_PROJECT=beacon-dev\n" +
		"export GOOGLE_CLOUD_SPANNER_INSTANCE_ID=beacon\n" +
		"export PORT=8090\n" +
		"export SPANNER_EMULATOR_HOST=127.0.0.1:${SPANNER_EMULATOR_PORT}\n" +
		"# solo is the emulator's project too\n"

	tests := []struct {
		name string
		rel  string
		text string
		want string
		// to is the name the candidate's is renamed to, beacon where empty, and title
		// the title the display slots take.
		to, title string
	}{
		{name: "the workspace name in package.json", rel: "web/package.json", text: "{\n  \"name\": \"solo-web\",\n  \"scripts\": { \"build\": \"ng build console\" }\n}\n", want: "{\n  \"name\": \"beacon-web\",\n  \"scripts\": { \"build\": \"ng build console\" }\n}\n"},
		{name: "a site's workspace name", rel: "apps/console/web/package.json", text: `"name": "solo-console-web"`, want: `"name": "beacon-console-web"`},
		{name: "the workspace name in bun.lock", rel: "web/bun.lock", text: "  \"workspaces\": {\n    \"\": {\n      \"name\": \"solo-web\",\n", want: "  \"workspaces\": {\n    \"\": {\n      \"name\": \"beacon-web\",\n"},
		{name: "another package's name is not the application's", rel: "web/package.json", text: `"name": "solomon-web"`, want: `"name": "solomon-web"`},
		{name: "the environment template's values and heading", rel: ".envrc.template", text: env, want: envWant},
		{name: "an env.example spells the same slots", rel: ".env.example", text: "export APP_SERVICE_NAME=solo\n", want: "export APP_SERVICE_NAME=beacon\n"},
		{name: "the root README heading", rel: "README.md", text: "# solo\n\nAn application. Runs solo.\n", want: "# beacon\n\nAn application. Runs solo.\n"},
		{name: "the page title", rel: "web/console/src/index.html", text: "<title>Solo</title>\n", want: "<title>Beacon</title>\n"},
		{name: "the component's title field", rel: "web/console/src/app/app.component.ts", text: "  title = 'Solo';\n", want: "  title = 'Beacon';\n"},
		{name: "the name the frame draws", rel: "web/console/src/app/app.config.ts", text: "    provideFrame({ name: 'Solo', home: 'dashboard', menus: appMenus }),\n", want: "    provideFrame({ name: 'Beacon', home: 'dashboard', menus: appMenus }),\n"},
		{name: "the portal's frame keeps its suffix", rel: "web/portal/src/app/app.config.ts", text: "      name: 'Solo Portal',\n", want: "      name: 'Beacon Portal',\n"},
		{name: "the name the brand file holds", rel: "web/console/src/app/brand.ts", text: "export const brandName = 'Solo';\n", want: "export const brandName = 'Beacon';\n"},
		{name: "the portal's brand file keeps its suffix", rel: "web/portal/src/app/brand.ts", text: "export const brandName = 'Solo Portal';\n", want: "export const brandName = 'Beacon Portal';\n"},
		{name: "the portal's login heading keeps its suffix", rel: "apps/portal/web/src/app/components/login/login.component.html", text: "<mat-card-title>Solo Portal</mat-card-title>", want: "<mat-card-title>Beacon Portal</mat-card-title>"},
		{name: "the login card's heading", rel: "web/console/src/app/components/login/login.component.html", text: "      <mat-card-title>Solo</mat-card-title>\n", want: "      <mat-card-title>Beacon</mat-card-title>\n"},
		{name: "a word that only starts with the name is not the title", rel: "web/console/src/index.html", text: "<title>Solomon</title> 'Solo'", want: "<title>Solomon</title> 'Beacon'"},
		{name: "the manifest's name and short name", rel: "web/console/public/manifest.webmanifest", text: "{\n  \"name\": \"Solo\",\n  \"short_name\": \"Solo\",\n  \"id\": \"/\",\n  \"icons\": [{ \"src\": \"icons/icon-192.png\", \"sizes\": \"192x192\" }]\n}\n", want: "{\n  \"name\": \"Beacon\",\n  \"short_name\": \"Beacon\",\n  \"id\": \"/\",\n  \"icons\": [{ \"src\": \"icons/icon-192.png\", \"sizes\": \"192x192\" }]\n}\n"},
		{name: "the portal's manifest keeps its suffix", rel: "web/portal/public/manifest.webmanifest", text: "  \"name\": \"Solo Portal\",\n  \"short_name\": \"Solo Portal\",\n", want: "  \"name\": \"Beacon Portal\",\n  \"short_name\": \"Beacon Portal\",\n"},
		{name: "a site's manifest", rel: "apps/console/web/public/manifest.webmanifest", text: `"short_name": "Solo"`, want: `"short_name": "Beacon"`},
		{name: "a manifest name that only starts with the title is not the application's", rel: "web/console/public/manifest.webmanifest", text: `"name": "Solomon"`, want: `"name": "Solomon"`},
		{name: "a source file that is not a page or a component keeps its text", rel: "web/console/src/app/solo.service.ts", text: "const x = 'Solo';\n", want: "const x = 'Solo';\n"},
		{name: "a README elsewhere", rel: "apps/console/README.md", text: "# solo\n", want: "# solo\n"},
		{name: "a Go file", rel: "main.go", text: "// main serves solo.\n", want: "// main serves solo.\n"},
		{name: "the auth package's application constant", rel: "pkg/auth/staff/staff.go", text: "\tName = \"staff\"\n\tApplication = \"Solo\"\n", want: "\tName = \"staff\"\n\tApplication = \"Beacon\"\n"},
		{name: "a second auth's constant", rel: "pkg/auth/members/members.go", text: "\tApplication = \"Solo\"\n", want: "\tApplication = \"Beacon\"\n"},
		{name: "the portal's auth keeps its suffix", rel: "pkg/auth/members/members.go", text: "\tApplication = \"Solo Portal\"\n", want: "\tApplication = \"Beacon Portal\"\n"},
		{name: "an application constant that is not the candidate's name keeps its text", rel: "pkg/auth/staff/staff.go", text: "\tApplication = \"Solomon\"\n", want: "\tApplication = \"Solomon\"\n"},
		{name: "a Go file outside the auth packages keeps the constant", rel: "pkg/config/data.go", text: "\tApplication = \"Solo\"\n", want: "\tApplication = \"Solo\"\n"},
		{name: "angular.json", rel: "web/angular.json", text: `"name": "solo-web"`, want: `"name": "solo-web"`},
		{name: "the brand declaration's name", rel: "web/console/brand.json", text: "{\n  \"name\": \"Solo\",\n  \"logo\": \"logo.png\",\n  \"primaryColor\": \"#005cbb\"\n}\n", want: "{\n  \"name\": \"Beacon\",\n  \"logo\": \"logo.png\",\n  \"primaryColor\": \"#005cbb\"\n}\n"},
		{name: "the portal's brand declaration keeps its suffix", rel: "apps/portal/web/brand.json", text: `"name": "Solo Portal",`, want: `"name": "Beacon Portal",`},
		{name: "a brand name that only starts with the title is not the application's", rel: "web/console/brand.json", text: `"name": "Solomon",`, want: `"name": "Solomon",`},
		{name: "the server's brands package", rel: "pkg/brand/brand.go", text: "// ConsoleName is the name web/console/brand.json declares.\nconst ConsoleName = \"Solo\"\n\nconst PortalName = \"Solo Portal\"\n", want: "// ConsoleName is the name web/console/brand.json declares.\nconst ConsoleName = \"Beacon\"\n\nconst PortalName = \"Beacon Portal\"\n"},
		{name: "a name constant of another package keeps its text", rel: "pkg/config/brand.go", text: "const ConsoleName = \"Solo\"\n", want: "const ConsoleName = \"Solo\"\n"},
		{name: "a title in the brand declaration", rel: "web/console/brand.json", text: `"name": "Solo",`, title: "Beacon Portal", want: `"name": "Beacon Portal",`},
		{name: "a title in the page title", rel: "web/console/src/index.html", text: "<title>Solo</title>\n", title: "Beacon Portal", want: "<title>Beacon Portal</title>\n"},
		{name: "a title in the manifest", rel: "web/console/public/manifest.webmanifest", text: "  \"name\": \"Solo\",\n  \"short_name\": \"Solo\",\n", title: "Beacon Portal", want: "  \"name\": \"Beacon Portal\",\n  \"short_name\": \"Beacon Portal\",\n"},
		{name: "a title in the auth package's application constant", rel: "pkg/auth/staff/staff.go", text: "\tApplication = \"Solo\"\n", title: "Beacon Portal", want: "\tApplication = \"Beacon Portal\"\n"},
		{name: "a title in the server's brands package", rel: "pkg/brand/brand.go", text: "const ConsoleName = \"Solo\"\n", title: "Beacon Portal", want: "const ConsoleName = \"Beacon Portal\"\n"},
		{name: "the workspace takes the name and not the title", rel: "web/package.json", text: `"name": "solo-web"`, title: "Beacon Portal", want: `"name": "beacon-web"`},
		{name: "the environment template takes the name and not the title", rel: ".env.example", text: "export APP_SERVICE_NAME=solo\n", title: "Beacon Portal", want: "export APP_SERVICE_NAME=beacon\n"},
		{name: "a title that ends in the suffix is written once", rel: "web/console/src/app/app.component.ts", text: "  title = 'Solo';\n", to: "solo", title: "Solo Portal", want: "  title = 'Solo Portal';\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			to := tt.to
			if to == "" {
				to = "beacon"
			}
			if got := RenameApp(tt.rel, tt.text, "solo", to, tt.title); got != tt.want {
				t.Errorf("RenameApp() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRenameWorkspace(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		text string
		want string
	}{
		{name: "the workspace", text: `"name": "beacon-web"`, want: `"name": "beacon-console-web"`},
		{name: "any spacing", text: `"name":"beacon-web"`, want: `"name":"beacon-console-web"`},
		{name: "another name", text: `"name": "beacon-web-tools"`, want: `"name": "beacon-web-tools"`},
		{name: "a script that says the name", text: `"build": "echo beacon-web"`, want: `"build": "echo beacon-web"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := RenameWorkspace(tt.text, "beacon-web", "beacon-console-web"); got != tt.want {
				t.Errorf("RenameWorkspace() = %q, want %q", got, tt.want)
			}
		})
	}
}
