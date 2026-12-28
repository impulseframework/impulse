package transition

import (
	"fmt"
	"go/format"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/authpkg"
)

// portalOutletFile is the file add outlet writes into the base's App package for a session
// outlet named portal: the three methods the generated router's Handlers requires.
const portalOutletFile = `package app

import (
	"net/http"

	"example.com/acme/depot/pkg/router"
)

// Portal returns the portal outlet's session handlers (router.PortalSession): the staff auth's,
// the auth the outlet binds to, whose people sign in under the outlet's prefix.
func (a *App) Portal() router.PortalSession {
	if a.Handlers == nil {
		return nil
	}

	return a.Handlers
}

// PortalDeepLink rewrites the portal's Angular routes under /portal/ to its entry document, so
// a bookmarked frontend route loads the single-page application: a request whose last
// segment has no extension is served index.html, and a path with an extension is a file
// or a 404.
func (a *App) PortalDeepLink(next http.Handler) http.Handler {
	return a.portalApp.DeepLink(next)
}

// PortalAssets serves the portal's built Angular application: a hashed file is immutable for
// a year, every other file (the entry document, the worker files, the manifest, the
// icons) is revalidated on each use, which is what the service worker needs under any
// cache.
func (a *App) PortalAssets() http.HandlerFunc {
	return a.portalApp.Assets()
}
`

// applied applies an outlet to the application with a go generate that writes nothing, and
// returns the application read again with the change.
func applied(t *testing.T, a *app.App, o Outlet) (*app.App, *Change) {
	t.Helper()

	ch, err := o.Apply(t.Context(), a, &fakeExec{})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	a, err = app.Discover(a.Root)
	if err != nil {
		t.Fatalf("app.Discover() error = %v", err)
	}

	return a, ch
}

// wantHolds fails the test for each text the file lacks.
func wantHolds(t *testing.T, a *app.App, rel string, wants ...string) {
	t.Helper()

	wantContains(t, a, rel, wants, nil)
}

// wantDid fails the test for each line the change does not report as made.
func wantDid(t *testing.T, ch *Change, wants ...string) {
	t.Helper()

	for _, want := range wants {
		if !slices.Contains(ch.Did, want) {
			t.Errorf("Did lacks %q; it is:\n%s", want, strings.Join(ch.Did, "\n"))
		}
	}
}

// lineOf is the number of the one line of the application's file that holds the text. The
// test fails where no line holds it, or more than one.
func lineOf(t *testing.T, a *app.App, rel, text string) int {
	t.Helper()

	at, n := 0, 0
	for line := range strings.Lines(read(t, a, rel)) {
		n++
		if !strings.Contains(line, text) {
			continue
		}
		if at != 0 {
			t.Fatalf("%s holds %q on lines %d and %d, want it on one line", rel, text, at, n)
		}
		at = n
	}
	if at == 0 {
		t.Fatalf("%s holds %q on no line", rel, text)
	}

	return at
}

// wantLinesHold fails the test for each line a report names that does not hold the text
// in the application's file. The places are as a report lists them: each file with its
// line numbers, "README.md:3, 5", the files parted by "; ".
func wantLinesHold(t *testing.T, a *app.App, places, text string) {
	t.Helper()

	for place := range strings.SplitSeq(places, "; ") {
		rel, numbers, found := strings.Cut(place, ":")
		if !found {
			t.Fatalf("the place %q names no line", place)
		}
		lines := strings.Split(read(t, a, rel), "\n")
		for number := range strings.SplitSeq(numbers, ", ") {
			n, err := strconv.Atoi(number)
			if err != nil || n < 1 || n > len(lines) {
				t.Fatalf("%s: %q is no line of the file, which has %d", rel, number, len(lines))
			}
			if !strings.Contains(lines[n-1], text) {
				t.Errorf("%s:%d does not hold %q; the line is %q", rel, n, text, lines[n-1])
			}
		}
	}
}

// wantGoAsGofmtWritesIt holds every hand-written Go file of the application to parsing and
// to gofmt's layout, which impulse check holds a new application to.
func wantGoAsGofmtWritesIt(t *testing.T, a *app.App) {
	t.Helper()

	root, err := os.OpenRoot(a.Root)
	if err != nil {
		t.Fatalf("os.OpenRoot() error = %v", err)
	}
	defer root.Close()

	err = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") {
			return err
		}
		src, err := root.ReadFile(p)
		if err != nil {
			t.Fatalf("os.Root.ReadFile(%s) error = %v", p, err)
		}
		formatted, err := format.Source(src)
		if err != nil {
			t.Errorf("%s does not parse: %v", p, err)

			return nil
		}
		if diff := cmp.Diff(string(formatted), string(src)); diff != "" {
			t.Errorf("%s is not as gofmt writes it (-want +got):\n%s", p, diff)
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestOutletApplyServesASessionOutlet pins what add outlet writes for a session outlet
// beyond the declaration, on the application impulse new renders: the App answers what
// the regenerated router's Handlers asks of it for the outlet, and the application's own
// sources follow the console off the root, so the application builds, serves the console
// where the router mounts it, mails links to a login page that is there, and its tests
// ask the API where it is. Nothing is left for the author.
func TestOutletApplyServesASessionOutlet(t *testing.T) {
	t.Parallel()

	a, ch := applied(t, newBase(t, "staff"), Outlet{Name: "portal", Prefix: "portal/api", Sessions: true, Fresh: true})

	if diff := cmp.Diff([]string(nil), ch.Skipped); diff != "" {
		t.Errorf("Skipped mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]Handed(nil), ch.Handed); diff != "" {
		t.Errorf("Handed mismatch (-want +got):\n%s", diff)
	}
	if n := ch.Obligations(); n != 0 {
		t.Errorf("Obligations() = %d, want none on an application as the skeleton writes it", n)
	}
	// The change names the line of app/app.go that builds the console's served browser app
	// by its number in the file as the command leaves it, which is where the author opens
	// it: the same command adds the outlet's accessor and field above the line.
	mounted := lineOf(t, a, "app/app.go", `resource.NewBrowserApp(cfg.ConsoleDist(), "/console")`)
	wantDid(t, ch,
		fmt.Sprintf(`app/app.go:%d: the App builds the console's served browser app under /console, where the generated router mounts it now: NewBrowserApp(..., "/console") in place of "/"`, mounted),
		`pkg/config/data.go: the staff auth is told the console's pages where they are now, under /console: MailLoginURL "/console/login"`,
		`app/app.go: Configurer asks for PortalDist(), App holds portalApp, and New builds it (resource.NewBrowserApp(cfg.PortalDist(), "/portal")), so the App serves the portal's built bundle under /portal`,
		"app/portal_outlet.go: App declares Portal(), PortalDeepLink, and PortalAssets, which the generated router's Handlers requires of it for the portal outlet",
		"pkg/config/site.go: siteConfig reads APP_PORTAL_DIST (web/dist/portal by default) and SiteConfiguration answers PortalDist()",
		".envrc.template: names APP_PORTAL_DIST, the directory the portal's built bundle is served from, with its default web/dist/portal",
		"the test configurers answer PortalDist() with no directory, as they answer the console's, since no suite serves a built bundle: test/authz/harness_test.go (testConfigurer); test/integration/harness_test.go (servedConfigurer)",
	)
	// The rewrite of the old prefix is reported as one line that names every line it
	// changed, for the author to read: the prose and the tests are in it.
	renamed := slices.IndexFunc(ch.Did, func(d string) bool {
		return strings.HasPrefix(d, "the console's API was under /api and is under /console/api, and the application's own Go, README, process files and environment template say so where they named the old path; they were rewritten as text, so read each line: README.md:")
	})
	if renamed < 0 {
		t.Fatalf("Did reports no rewrite of the old prefix; it is:\n%s", strings.Join(ch.Did, "\n"))
	}
	for _, want := range []string{"; cmd/generate/resourcegenerator/generator.go:", "; test/integration/harness_test.go:", "; test/integration/login_test.go:"} {
		if !strings.Contains(ch.Did[renamed], want) {
			t.Errorf("the rewrite's line lacks %q: %s", want, ch.Did[renamed])
		}
	}
	// Each line it names is the line as the command leaves the file: it names the new
	// prefix there.
	_, places, _ := strings.Cut(ch.Did[renamed], "read each line: ")
	wantLinesHold(t, a, places, "/console/api")

	if diff := cmp.Diff(portalOutletFile, read(t, a, "app/portal_outlet.go")); diff != "" {
		t.Errorf("app/portal_outlet.go mismatch (-want +got):\n%s", diff)
	}
	wantHolds(t, a, "app/app.go",
		"\tConsoleDist() string\n\tPortalDist() string\n}\n",
		"\t// console serves the default outlet's built bundle under /console: the resource package's served\n",
		"\t// portalApp serves the portal's built bundle under /portal, as the console's is served: the\n\t// resource package's served browser app holds the deep-link rewrite, the prefix strip,\n\t// and the two cache classes a service worker needs.\n\tportalApp *resource.BrowserApp\n}\n",
		"\t\tconsole:       resource.NewBrowserApp(cfg.ConsoleDist(), \"/console\"),\n",
		"\t\tportalApp:     resource.NewBrowserApp(cfg.PortalDist(), \"/portal\"),\n\t}\n",
	)
	wantHolds(t, a, "pkg/config/site.go",
		"// PortalDist returns the directory the portal's built Angular bundle is served from.\nfunc (c *SiteConfiguration) PortalDist() string {\n\treturn c.env.PortalDist\n}\n",
		"\t// PortalDist is the directory holding the portal's built Angular bundle.\n\tPortalDist string `env:\"APP_PORTAL_DIST,default=web/dist/portal\"`\n}\n",
	)
	wantHolds(t, a, ".envrc.template", "# export APP_CONSOLE_DIST=web/dist/console\n# export APP_PORTAL_DIST=web/dist/portal\n")
	wantHolds(t, a, "test/authz/harness_test.go", "func (c *testConfigurer) ConsoleDist() string { return \"\" }\n\nfunc (c *testConfigurer) PortalDist() string { return \"\" }\n")
	// The login page a mailed link opens moves with the console where the server builds
	// the auth's settings, and in the harness's, whose host stays its own.
	wantHolds(t, a, "pkg/config/data.go", "\t\tMailLoginURL:   env.PublicURL + \"/console/login\",\n")
	wantHolds(t, a, "test/integration/harness_test.go",
		"func (c *servedConfigurer) ConsoleDist() string { return \"\" }\n\nfunc (c *servedConfigurer) PortalDist() string { return \"\" }\n",
		"MailLoginURL: \"http://solo.test/console/login\"",
		`API: "/console/api", SessionCookie: staff.Name`,
	)
	wantDid(t, ch, `test/integration/harness_test.go: in the tests the staff auth is told the console's pages where they are now, under /console: MailLoginURL "http://solo.test/console/login"`)
	wantHolds(t, a, "cmd/generate/resourcegenerator/generator.go",
		"\t\t// the staff auth's password sessions under /console/api, with its browser application at /console.\n",
	)
	// The Browser apps section is the tool's, so it speaks of both browser applications now,
	// the console at its new path.
	wantHolds(t, a, "README.md", "`GET /console/api/features` lists what is on", "`console` at http://127.0.0.1:4300/console/.")
	// The Procfile's comment is the tool's, so it describes both browser processes, naming
	// no API path, the console at its new address.
	wantHolds(t, a, "Procfile", consoleComment+portalComment)
	for _, rel := range []string{"test/integration/login_test.go", "test/integration/harness_test.go", "README.md", "Procfile"} {
		if got := read(t, a, rel); strings.Contains(got, "\"/api/") || strings.Contains(got, " /api ") || strings.Contains(got, "`/api") {
			t.Errorf("%s still names /api, the console's old prefix", rel)
		}
	}
	wantGoAsGofmtWritesIt(t, a)
}

// TestOutletApplyNamesWhatItLeavesWhereItIs pins the line number of what the console's
// move leaves for the author: the number of the line in the file as the command leaves
// it. The application names a path the rewrite does not read as the console's old prefix,
// at the foot of the file whose test configurer the same command gives the outlet's
// accessor, above it.
func TestOutletApplyNamesWhatItLeavesWhereItIs(t *testing.T) {
	t.Parallel()

	const harness = "test/integration/harness_test.go"
	base := newBase(t, "staff")
	if err := os.WriteFile(base.Abs(harness), []byte(read(t, base, harness)+"\nconst olderRoute = \"/api-v1/ping\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	base, err := app.Discover(base.Root)
	if err != nil {
		t.Fatalf("app.Discover() error = %v", err)
	}
	a, ch := applied(t, base, Outlet{Name: "portal", Prefix: "portal/api", Sessions: true, Fresh: true})

	if !strings.Contains(read(t, a, harness), "func (c *servedConfigurer) PortalDist() string { return \"\" }\n") {
		t.Fatalf("%s gained no accessor for the outlet, so nothing moved the line the case is about", harness)
	}
	want := []string{fmt.Sprintf(`%s:%d: names "/api", the console's old prefix, in a string literal; the console's API is now /console/api`, harness, lineOf(t, a, harness, `"/api-v1/ping"`))}
	if diff := cmp.Diff(want, ch.Skipped); diff != "" {
		t.Errorf("Skipped mismatch (-want +got):\n%s", diff)
	}
}

// TestOutletApplyHandsTheConsolesRename pins the console's move as impulse add outlet makes
// it, on the application impulse new renders: the program, the workspace, the manifest, the
// base element, the App's served browser app, the login pages and the two comments move as
// they do inside impulse new, and nothing that names the old API path is renamed, in the
// console's project or in a Go file, the README, a process file or the environment
// template. The rename is handed to the agent in two edits: the project's, with its values,
// and the application's, naming each line that names the old path where it is in the file
// as the command leaves it.
func TestOutletApplyHandsTheConsolesRename(t *testing.T) {
	t.Parallel()

	const harness = "test/integration/harness_test.go"
	base := newBase(t, "staff")
	kept := map[string]string{}
	for _, rel := range []string{"web/console/proxy.conf.js", "web/console/src/environments/environment.ts", "web/console/src/environments/environment.prod.ts", "test/integration/login_test.go"} {
		kept[rel] = read(t, base, rel)
	}
	a, ch := applied(t, base, Outlet{Name: "portal", Prefix: "portal/api", Sessions: true})

	for rel, was := range kept {
		if got := read(t, a, rel); got != was {
			t.Errorf("%s changed; the rename is the agent's:\n%s", rel, got)
		}
	}
	// What names the old path stays as it was. The Browser apps section is the tool's, so it
	// speaks of both browser applications now, naming no API path, the console at its new one.
	wantHolds(t, a, "README.md", "`GET /api/features` lists what is on", "`console` at http://127.0.0.1:4300/console/.")
	// The Procfile's comment is the tool's too, so it describes both browser processes,
	// naming no API path, the console at its new address.
	wantHolds(t, a, "Procfile", consoleComment+portalComment)
	wantHolds(t, a, harness, `API: "/api", SessionCookie: staff.Name`)
	for _, rel := range []string{"README.md", "Procfile", ".envrc.template", harness, "test/integration/login_test.go", "cmd/generate/resourcegenerator/generator.go"} {
		if got := read(t, a, rel); strings.Contains(got, "/console/api") {
			t.Errorf("%s names /console/api; the rename is the agent's:\n%s", rel, got)
		}
	}
	// What moves with the console moves as it does inside impulse new.
	wantHolds(t, a, "app/app.go", "\t\tconsole:       resource.NewBrowserApp(cfg.ConsoleDist(), \"/console\"),\n", "\t// console serves the default outlet's built bundle under /console: the resource package's served\n")
	wantHolds(t, a, "pkg/config/data.go", "\t\tMailLoginURL:   env.PublicURL + \"/console/login\",\n")
	wantHolds(t, a, harness, "MailLoginURL: \"http://solo.test/console/login\"")
	wantHolds(t, a, "cmd/generate/resourcegenerator/generator.go", "browser application at /console.\n")
	wantHolds(t, a, "web/console/src/index.html", `<base href="/console/" />`)
	for _, line := range ch.ToRead {
		if strings.Contains(line, "were rewritten as text") {
			t.Errorf("ToRead names a rewrite of the old path: %q", line)
		}
	}
	wantDid(t, ch, "web/console: the console project serves under /console/ with its API at /console/api (angular.json baseHref and servePath, the manifest's id, the base element)")
	for _, d := range ch.Did {
		if strings.Contains(d, "were rewritten as text") {
			t.Errorf("Did names a rewrite of the old path: %q", d)
		}
	}

	if len(ch.Handed) != 2 {
		t.Fatalf("Handed = %+v, want the two edits of the console's move", ch.Handed)
	}
	wantProject := Handed{File: "web/console", What: "the console project serves under `/console/` now, with its API at `/console/api`. In `proxy.conf.js` the proxied prefix `'/api'` (and `'/api/'`) becomes `'/console/api'`; in `src/environments/environment.ts` and `environment.prod.ts`, `apiUrl: '/api'` becomes `apiUrl: '/console/api'` and `baseUrl: '/'` (or `''`) becomes `baseUrl: '/console/'`. Any other file of the project that spells the old API prefix or the root base path as the console's own takes the new one."}
	if diff := cmp.Diff(wantProject, ch.Handed[0]); diff != "" {
		t.Errorf("the project's handed edit mismatch (-want +got):\n%s", diff)
	}
	rename := ch.Handed[1]
	const wantWhat = "the console's API moved from `/api` to `/console/api`. Every place that names the old path as the console's API names the new one: a Go string or comment, a README, a process file, the environment template. These lines name it; change each that means the console's API and leave one that means another service's. A path written after a host or a format verb (`localhost:8080/api/...`, `\"%s/api/...\"`), a callback through the dev proxy among them, is not in the list: search for `/api` as well."
	if rename.File != "." || rename.What != wantWhat {
		t.Errorf("the rename's handed edit = %+v, want file . and %q", rename, wantWhat)
	}
	// Every line it names names the old path, in the file as the command leaves it: the
	// harness's line among them, below the accessor the same command adds above it.
	var places []string
	for line := range strings.SplitSeq(rename.Text, "\n") {
		file, numbers, ok := strings.Cut(line, ": lines ")
		if !ok {
			t.Fatalf("the rename's line %q names no lines", line)
		}
		places = append(places, file+":"+numbers)
	}
	wantLinesHold(t, a, strings.Join(places, "; "), "/api")
	listed := strings.Join(places, "; ")
	for _, want := range []string{"README.md:", "cmd/generate/resourcegenerator/generator.go:", "test/integration/login_test.go:", fmt.Sprintf("%s:", harness)} {
		if !strings.Contains(listed, want) {
			t.Errorf("the rename's lines name no line of %s: %s", strings.TrimSuffix(want, ":"), listed)
		}
	}
	if !strings.Contains(listed, fmt.Sprintf("%s:", harness)) || !strings.Contains(listed, strconv.Itoa(lineOf(t, a, harness, `API: "/api", SessionCookie: staff.Name`))) {
		t.Errorf("the rename's lines do not name the harness's API line where it is now (%d): %s", lineOf(t, a, harness, `API: "/api", SessionCookie: staff.Name`), listed)
	}
	wantGoAsGofmtWritesIt(t, a)
}

// TestOutletApplyIssuesAMachineOutletsTokens pins what add outlet writes for a machine
// outlet beyond the declaration, on the application impulse new renders: the auth file is
// left as the tool rendered it, its generated opening registering the outlet, every construction
// of the auth's settings names the device page (the Auth's construction refuses an empty
// one), the console mounts that page, and the App answers the token check the regenerated
// router's Handlers asks of it. Nothing is left for the author.
func TestOutletApplyIssuesAMachineOutletsTokens(t *testing.T) {
	t.Parallel()

	a, ch := applied(t, newBase(t, "staff"), Outlet{Name: "devices", Prefix: "devices/api"})

	if diff := cmp.Diff([]string(nil), ch.Skipped); diff != "" {
		t.Errorf("Skipped mismatch (-want +got):\n%s", diff)
	}
	wantDid(t, ch,
		"pkg/auth/staff/staff.go: the staff auth's package is left as it is: its generated opening (staffidentity.Open) registers the devices outlet on the Auth, passes the auth's DevicePage as the device verification path, and answers the outlet's token check from DevicesTokens(), from the outlet's Tokens declaration, once go generate has run",
		`pkg/config/data.go, test/integration/harness_test.go: every staff.Settings names the device page, DevicePage: "/device", the page of the console where a signed-in person approves a command-line client`,
		"web/console/src/app/app.routes.ts: the console mounts the device page at /device, among its signed-in pages, where a command-line client sends the person who approves it; the page is web/console/src/app/components/ui/device/, from the reference: the library's device approval component, which reads the code the client printed, shows which program asks and for which outlet, and posts the person's answer",
		"app/devices_outlet.go: App declares Devices(), which the generated router's Handlers requires of it for the devices outlet",
	)

	// The auth file is left as the tool rendered it: the generated opening registers the
	// outlet, from the outlet's Tokens declaration.
	spec := authpkg.FirstAuth("example.com/acme/depot", "staff")
	// The test's base is rendered under no name of its own, so its mail says the
	// skeleton's.
	spec.Application = "Solo"
	rendered, err := authpkg.Files(&spec)
	if err != nil {
		t.Fatalf("authpkg.Files() error = %v", err)
	}
	if diff := cmp.Diff(string(rendered["staff.go"]), read(t, a, "pkg/auth/staff/staff.go")); diff != "" {
		t.Errorf("pkg/auth/staff/staff.go is not the file the tool rendered for the auth (-want +got):\n%s", diff)
	}
	wantHolds(t, a, "pkg/config/data.go", "\t\tMailLoginURL:   env.PublicURL + \"/login\",\n\t\tDevicePage:     \"/device\",\n\t}\n")
	wantHolds(t, a, "test/integration/harness_test.go", "MailLoginURL: \"http://solo.test/login\", DevicePage: \"/device\"})")
	wantHolds(t, a, "app/devices_outlet.go",
		"import (\n\t\"example.com/acme/depot/pkg/router\"\n)\n",
		// The App embeds the auth's handlers, so the token check is the App's own method, as
		// the base's reference writes it: a selector through the embedded field is what the
		// application's own lint refuses.
		"func (a *App) Devices() router.DevicesTokens {\n\tif a.Handlers == nil {\n\t\treturn nil\n\t}\n\n\treturn a.DevicesTokens()\n}\n",
	)
	wantHolds(t, a, "web/console/src/app/app.routes.ts",
		"    canActivate: [LoginAuthenticationGuard],\n    children: [\n"+
			"      // The device page, where a command-line client sends the person for approval\n"+
			"      // (/device?userCode=..., the staff auth's DevicePage). It is no menu's and\n"+
			"      // no place's: the link lands here whichever place the person works in.\n"+
			"      {\n        path: 'device',\n"+
			"        loadComponent: () => import('./components/ui/device/device.component').then((comp) => comp.DeviceComponent),\n"+
			"      },\n      {\n        path: 'dashboard',\n",
	)
	for _, name := range deviceFiles {
		want, err := referenceText(ReferenceCandidate, deviceDir+name)
		if err != nil {
			t.Fatal(err)
		}
		if diff := cmp.Diff(want, read(t, a, "web/console/src/"+deviceDir+name)); diff != "" {
			t.Errorf("%s is not the reference's (-want +got):\n%s", name, diff)
		}
	}
	wantGoAsGofmtWritesIt(t, a)
}

// TestOutletApplyReadsTheTokenCheckWhereTheAppHoldsIt pins the body of the method add
// outlet declares on the App for a machine outlet, by how the App holds the auth's
// handlers. Embedded, as the base's App holds them, their methods are the App's own and the
// token check is read as one, which is what the base's reference writes and what the
// application's lint passes: a selector through the embedded field is refused there. A
// field with a name is read through the name, since nothing is promoted from it.
func TestOutletApplyReadsTheTokenCheckWhereTheAppHoldsIt(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// field is what the App's struct holds the handlers as, in place of the base's
		// embedded field; empty leaves the base's.
		field string
		want  string
	}{
		{
			name: "the App embeds the handlers",
			want: "func (a *App) Devices() router.DevicesTokens {\n\tif a.Handlers == nil {\n\t\treturn nil\n\t}\n\n\treturn a.DevicesTokens()\n}\n",
		},
		{
			name:  "the App holds them in a field with a name",
			field: "staffAuth",
			want:  "func (a *App) Devices() router.DevicesTokens {\n\tif a.staffAuth == nil {\n\t\treturn nil\n\t}\n\n\treturn a.staffAuth.DevicesTokens()\n}\n",
		},
		{
			name:  "the App holds them in a field the author named Handlers",
			field: "Handlers",
			want:  "func (a *App) Devices() router.DevicesTokens {\n\tif a.Handlers == nil {\n\t\treturn nil\n\t}\n\n\treturn a.Handlers.DevicesTokens()\n}\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := newBase(t, "staff")
			if tt.field != "" {
				src := read(t, a, "app/app.go")
				held := strings.Replace(src, "\t*staff.Handlers\n", "\t"+tt.field+" *staff.Handlers\n", 1)
				if held == src {
					t.Fatal("the base's App does not embed *staff.Handlers, which the case renames")
				}
				held = strings.ReplaceAll(held, "a.Handlers = ", "a."+tt.field+" = ")
				if err := os.WriteFile(a.Abs("app/app.go"), []byte(held), 0o644); err != nil {
					t.Fatal(err)
				}
				discovered, err := app.Discover(a.Root)
				if err != nil {
					t.Fatal(err)
				}
				a = discovered
			}

			a, _ = applied(t, a, Outlet{Name: "devices", Prefix: "devices/api"})

			wantHolds(t, a, "app/devices_outlet.go", tt.want)
		})
	}
}

// TestOutletApplyBothKinds pins a machine outlet added to an application whose console
// left the root for a second browser application, which is what impulse new makes of
// --outlet with --api-outlet: the device page is the console's where the console is now,
// and an application under an auth of another name gets its own names throughout.
func TestOutletApplyBothKinds(t *testing.T) {
	t.Parallel()

	a, _ := applied(t, newBase(t, "members"), Outlet{Name: "portal", Prefix: "portal/api", Sessions: true})
	a, ch := applied(t, a, Outlet{Name: "devices", Prefix: "devices/api"})

	if diff := cmp.Diff([]string(nil), ch.Skipped); diff != "" {
		t.Errorf("Skipped mismatch (-want +got):\n%s", diff)
	}
	wantDid(t, ch, `pkg/config/data.go, test/integration/harness_test.go: every members.Settings names the device page, DevicePage: "/console/device", the page of the console where a signed-in person approves a command-line client`)
	wantHolds(t, a, "pkg/config/data.go", "\t\tMailLoginURL:   env.PublicURL + \"/console/login\",\n\t\tDevicePage:     \"/console/device\",\n\t}\n")
	wantHolds(t, a, "test/integration/harness_test.go", "DevicePage: \"/console/device\"})")
	wantHolds(t, a, "web/console/src/app/app.routes.ts", "      // (/console/device?userCode=..., the members auth's DevicePage). It is no menu's and\n")
	wantHolds(t, a, "web/console/src/"+deviceDir+"device.component.ts", "the members auth names the page as its DevicePage")
	wantHolds(t, a, "app/devices_outlet.go", "// members auth registered under the outlet's name,")
	wantHolds(t, a, "app/portal_outlet.go", "(router.PortalSession): the members auth's,")
	wantGoAsGofmtWritesIt(t, a)

	// The portal's copy was taken before the console had the device page, and the device
	// page is the console's alone.
	if exists(a, "web/portal/src/"+deviceDir+"device.component.ts") {
		t.Error("the portal carries the device page, which is the console's")
	}
}

// TestOutletApplyMovesTheTestsDevicePage pins the other order: a machine outlet first,
// which names the device page in every construction of the auth's settings, the tests'
// among them, then a session outlet, which moves the console under its own path. The
// tests name the device page where the console serves it now, as the server's settings
// do, and the login page a refused sign-in returns to stays as the suites expect it.
func TestOutletApplyMovesTheTestsDevicePage(t *testing.T) {
	t.Parallel()

	a, _ := applied(t, newBase(t, "staff"), Outlet{Name: "devices", Prefix: "devices/api"})
	a, ch := applied(t, a, Outlet{Name: "portal", Prefix: "portal/api", Sessions: true})

	wantDid(t, ch,
		`pkg/config/data.go: the staff auth is told the console's pages where they are now, under /console: MailLoginURL "/console/login" and DevicePage "/console/device"`,
		`test/integration/harness_test.go: in the tests the staff auth is told the console's pages where they are now, under /console: MailLoginURL "http://solo.test/console/login" and DevicePage "/console/device"`,
	)
	wantHolds(t, a, "pkg/config/data.go", "\t\tMailLoginURL:   env.PublicURL + \"/console/login\",\n\t\tDevicePage:     \"/console/device\",\n\t}\n")
	wantHolds(t, a, "test/integration/harness_test.go", "MailLoginURL: \"http://solo.test/console/login\", DevicePage: \"/console/device\"})")
	if got := read(t, a, "test/integration/harness_test.go"); strings.Contains(got, `DevicePage: "/device"`) {
		t.Error(`test/integration/harness_test.go still names DevicePage "/device", where the console no longer serves it`)
	}
	wantGoAsGofmtWritesIt(t, a)
}

// TestOutletApplyKeepsWhatIsThere pins that the Go half writes over nothing: an outlet
// whose file of the App's package is there already leaves it as it is and says what the
// App still lacks, and a console that routes to a device page already keeps its routes.
func TestOutletApplyKeepsWhatIsThere(t *testing.T) {
	t.Parallel()

	a := newBase(t, "staff")
	const theirs = "package app\n\n// The author's own file.\n"
	if err := os.WriteFile(a.Abs("app/devices_outlet.go"), []byte(theirs), 0o644); err != nil {
		t.Fatal(err)
	}
	routes := strings.Replace(read(t, a, "web/console/src/app/app.routes.ts"), "      {\n        path: 'dashboard',\n", "      { path: 'device', redirectTo: 'dashboard' },\n      {\n        path: 'dashboard',\n", 1)
	if err := os.WriteFile(a.Abs("web/console/src/app/app.routes.ts"), []byte(routes), 0o644); err != nil {
		t.Fatal(err)
	}
	a, err := app.Discover(a.Root)
	if err != nil {
		t.Fatal(err)
	}

	a, ch := applied(t, a, Outlet{Name: "devices", Prefix: "devices/api"})

	want := []string{"app/devices_outlet.go: the file is there already and App declares no Devices(), so nothing was written; declare what is missing, which the generated router's Handlers requires for the devices outlet"}
	if diff := cmp.Diff(want, ch.Skipped); diff != "" {
		t.Errorf("Skipped mismatch (-want +got):\n%s", diff)
	}
	if got := read(t, a, "app/devices_outlet.go"); got != theirs {
		t.Errorf("app/devices_outlet.go = %q, want it left as it was", got)
	}
	if got := read(t, a, "web/console/src/app/app.routes.ts"); got != routes {
		t.Errorf("the routes changed, though they route to a device page already:\n%s", got)
	}
	if exists(a, "web/console/src/"+deviceDir+"device.component.ts") {
		t.Error("a device page was written beside the routes' own")
	}
}

// deviceRouteAtDevice is the device route the reference declares, for the page at /device,
// as a handed edit carries it.
const deviceRouteAtDevice = "// The device page, where a command-line client sends the person for approval\n" +
	"// (/device?userCode=..., the staff auth's DevicePage). It is no menu's and\n" +
	"// no place's: the link lands here whichever place the person works in.\n" +
	"{\n" +
	"  path: 'device',\n" +
	"  loadComponent: () => import('./components/ui/device/device.component').then((comp) => comp.DeviceComponent),\n" +
	"},"

// TestMountDevicePage pins where the command leaves the console's device page to the
// author, and what it keeps: the page of another outlet's browser application, a console
// with no routes file and one whose routes do not open their signed-in pages as the
// skeletons write them are left as they are, and the route is handed to the agent with
// what to mount, an auth no browser application binds to is said nothing here (the device
// page's setting says it), and a console that has the page's component already keeps it
// and gains the route alone.
func TestMountDevicePage(t *testing.T) {
	t.Parallel()

	const (
		routesFile = "web/console/src/app/app.routes.ts"
		component  = "web/console/src/" + deviceDir + "device.component.ts"
		left       = "mount the library's device approval page (DeviceApprovalComponent of @impulseframework/resource-angular/tokens) at %s, among the signed-in pages of the browser application that binds to the staff auth, as the reference's console does (app/components/ui/device/device.component.ts and the device route of its app/app.routes.ts)"
		theirs     = "// The author's own device page.\n"
		route      = "        path: 'device',\n"
		// atPortal is the device route the reference declares, for the page under /portal.
		atPortal = "// The device page, where a command-line client sends the person for approval\n" +
			"// (/portal/device?userCode=..., the staff auth's DevicePage). It is no menu's and\n" +
			"// no place's: the link lands here whichever place the person works in.\n" +
			"{\n" +
			"  path: 'device',\n" +
			"  loadComponent: () => import('./components/ui/device/device.component').then((comp) => comp.DeviceComponent),\n" +
			"},"
	)
	tests := []struct {
		name string
		// prepare changes the base, and the site as the command read it, before the page
		// is mounted.
		prepare       func(t *testing.T, a *app.App, site *app.Site)
		wantDid       []string
		wantHanded    []Handed
		wantRoute     bool
		wantComponent string
	}{
		{
			name: "the page of another outlet's browser application",
			prepare: func(_ *testing.T, _ *app.App, site *app.Site) {
				staff := site.Default.Auth
				site.Default.Auth = nil
				site.Outlets = append(site.Outlets, app.Outlet{Name: "portal", Prefix: "portal/api", ServesSessions: true, Auth: staff, WebApp: "/portal"})
			},
			// The portal outlet's generated client goes to no browser project the command
			// reads, so the edit is the application's.
			wantHanded: []Handed{{File: ".", What: "the device page is the portal outlet's browser application's, and the command mounts it in the default outlet's alone, so it is not mounted: " + fmt.Sprintf(left, "/portal/device"), Text: atPortal}},
		},
		{
			name: "routes that do not open the frame's children as the skeletons write them",
			prepare: func(t *testing.T, a *app.App, _ *app.Site) {
				t.Helper()

				routes := strings.Replace(read(t, a, routesFile), "canActivate: [LoginAuthenticationGuard],\n", "canActivate: [LoginAuthenticationGuard, SecondGuard],\n", 1)
				if err := os.WriteFile(a.Abs(routesFile), []byte(routes), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			wantHanded: []Handed{{File: routesFile, What: "the routes do not open their signed-in pages as the skeletons write them (the children of the frame behind LoginAuthenticationGuard), so the device page is not mounted: " + fmt.Sprintf(left, "/device"), Text: deviceRouteAtDevice}},
		},
		{
			name: "a console with no routes file",
			prepare: func(t *testing.T, a *app.App, _ *app.Site) {
				t.Helper()

				if err := os.Remove(a.Abs(routesFile)); err != nil {
					t.Fatal(err)
				}
			},
			wantHanded: []Handed{{File: routesFile, What: "the default outlet's browser project has no routes the command reads (app/app.routes.ts under its source root), so the device page is not mounted: " + fmt.Sprintf(left, "/device"), Text: deviceRouteAtDevice}},
		},
		{
			name: "an auth no browser application binds to",
			prepare: func(_ *testing.T, _ *app.App, site *app.Site) {
				site.Default.WebApp = ""
			},
		},
		{
			name: "a console that has the page's component already",
			prepare: func(t *testing.T, a *app.App, _ *app.Site) {
				t.Helper()

				if err := os.MkdirAll(filepath.Dir(a.Abs(component)), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(a.Abs(component), []byte(theirs), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			wantDid:       []string{routesFile + ": the console mounts the device page at /device, among its signed-in pages, where a command-line client sends the person who approves it"},
			wantRoute:     true,
			wantComponent: theirs,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := newBase(t, "staff")
			site := a.Profile().Sites[0]
			pkg, _ := authFileAt(a, site.Default.Auth.ImportPath)
			if pkg == nil {
				t.Fatal("the base has no staff auth package")
			}
			tt.prepare(t, a, &site)
			var before string
			if exists(a, routesFile) {
				before = read(t, a, routesFile)
			}

			ch := &Change{}
			if err := (Outlet{Name: "devices", Prefix: "devices/api", Auth: "staff"}).mountDevicePage(a, &site, pkg, ch); err != nil {
				t.Fatalf("mountDevicePage() error = %v", err)
			}

			if diff := cmp.Diff(tt.wantDid, ch.Did); diff != "" {
				t.Errorf("Did mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff([]string(nil), ch.Skipped); diff != "" {
				t.Errorf("Skipped mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantHanded, ch.Handed); diff != "" {
				t.Errorf("Handed mismatch (-want +got):\n%s", diff)
			}
			var after string
			if exists(a, routesFile) {
				after = read(t, a, routesFile)
			}
			if got := strings.Contains(after, route); got != tt.wantRoute {
				t.Errorf("the routes hold the device route: %v, want %v", got, tt.wantRoute)
			}
			if !tt.wantRoute && after != before {
				t.Errorf("the routes changed, though the page is not mounted:\n%s", after)
			}
			var got string
			if exists(a, component) {
				got = read(t, a, component)
			}
			if got != tt.wantComponent {
				t.Errorf("%s = %q, want %q", component, got, tt.wantComponent)
			}
			for _, name := range deviceFiles[1:] {
				if rel := "web/console/src/" + deviceDir + name; exists(a, rel) {
					t.Errorf("%s was written, though the page was not copied", rel)
				}
			}
		})
	}
}

func TestRenamePath(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		line        string
		old         string
		want        string
		wantChanged bool
	}{
		{name: "a string literal that opens with the path", line: `	b.do(ctx, http.MethodGet, "/api/user/session", nil)`, old: "/api", want: `	b.do(ctx, http.MethodGet, "/console/api/user/session", nil)`, wantChanged: true},
		{name: "the path alone in prose", line: "The console on `/api`.", old: "/api", want: "The console on `/console/api`.", wantChanged: true},
		{name: "after a host's port, which reads as a longer path's segment", line: "GET http://127.0.0.1:8090/api/features", old: "/api", want: "GET http://127.0.0.1:8090/api/features"},
		{name: "twice on a line", line: "/api and /api/x", old: "/api", want: "/console/api and /console/api/x", wantChanged: true},
		{name: "at the end of a line", line: "proxied to /api\n", old: "/api", want: "proxied to /console/api\n", wantChanged: true},
		{name: "inside a longer path", line: "the portal on `/portal/api`", old: "/api", want: "the portal on `/portal/api`"},
		{name: "inside a module path", line: "google.golang.org/api is not it", old: "/api", want: "google.golang.org/api is not it"},
		{name: "a longer name", line: "/apiary and /api-keys and /api_v2", old: "/api", want: "/apiary and /api-keys and /api_v2"},
		{name: "one that names it beside one that does not", line: "/portal/api, /api", old: "/api", want: "/portal/api, /console/api", wantChanged: true},
		{name: "the root is every path's start", line: `resource.NewBrowserApp(dist, "/")`, old: "/", want: `resource.NewBrowserApp(dist, "/")`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, changed := renamePath(tt.line, tt.old, "/console"+tt.old)
			if got != tt.want || changed != tt.wantChanged {
				t.Errorf("renamePath(%q) = %q, %v; want %q, %v", tt.line, got, changed, tt.want, tt.wantChanged)
			}
		})
	}
}

func TestPagesUnder(t *testing.T) {
	t.Parallel()

	const src = `package config

import (
	"example.com/acme/depot/pkg/auth/members"
	"example.com/acme/depot/pkg/auth/staff"
)

func settings(public string) (*staff.Settings, *members.Settings, *staff.Settings) {
	return &staff.Settings{
		LoginURL:     "/login",
		MailLoginURL: public + "/login",
		DevicePage:   "/device",
		Name:         "/login",
	}, &members.Settings{
		LoginURL: "/login",
	}, &staff.Settings{
		LoginURL:     "/console/login",
		MailLoginURL: "https://depot.example/login",
		DevicePage:   public,
	}
}
`
	const want = `package config

import (
	"example.com/acme/depot/pkg/auth/members"
	"example.com/acme/depot/pkg/auth/staff"
)

func settings(public string) (*staff.Settings, *members.Settings, *staff.Settings) {
	return &staff.Settings{
		LoginURL:     "/console/login",
		MailLoginURL: public + "/console/login",
		DevicePage:   "/console/device",
		Name:         "/login",
	}, &members.Settings{
		LoginURL: "/login",
	}, &staff.Settings{
		LoginURL:     "/console/login",
		MailLoginURL: "https://depot.example/login",
		DevicePage:   public,
	}
}
`
	got, moved, err := pagesUnder("pkg/config/data.go", []byte(src), "example.com/acme/depot/pkg/auth/staff", "/console")
	if err != nil {
		t.Fatalf("pagesUnder() error = %v", err)
	}
	if diff := cmp.Diff(want, string(got)); diff != "" {
		t.Errorf("pagesUnder() mismatch (-want +got):\n%s", diff)
	}
	wantMoved := []string{`LoginURL "/console/login"`, `MailLoginURL "/console/login"`, `DevicePage "/console/device"`}
	if diff := cmp.Diff(wantMoved, moved); diff != "" {
		t.Errorf("moved mismatch (-want +got):\n%s", diff)
	}

	// In a test the page a mailed link opens moves, in an address of the test's own as in
	// a path, and so does the device page; LoginURL stays, since a refused sign-in in the
	// suites returns where it names, which they expect, and an address under the mount
	// already is left.
	const harness = `package integration

import "example.com/acme/depot/pkg/auth/staff"

func settings(public string) []*staff.Settings {
	return []*staff.Settings{
		&staff.Settings{LoginURL: "/login", MailLoginURL: "http://solo.test/login", DevicePage: "/device"},
		&staff.Settings{MailLoginURL: public + "/login"},
		&staff.Settings{MailLoginURL: "http://solo.test/console/login"},
		&staff.Settings{MailLoginURL: "http://solo.test"},
	}
}
`
	const harnessWant = `package integration

import "example.com/acme/depot/pkg/auth/staff"

func settings(public string) []*staff.Settings {
	return []*staff.Settings{
		&staff.Settings{LoginURL: "/login", MailLoginURL: "http://solo.test/console/login", DevicePage: "/console/device"},
		&staff.Settings{MailLoginURL: public + "/console/login"},
		&staff.Settings{MailLoginURL: "http://solo.test/console/login"},
		&staff.Settings{MailLoginURL: "http://solo.test"},
	}
}
`
	got, moved, err = mailAndDevicePagesUnder("test/integration/harness_test.go", []byte(harness), "example.com/acme/depot/pkg/auth/staff", "/console")
	if err != nil {
		t.Fatalf("mailAndDevicePagesUnder() error = %v", err)
	}
	if diff := cmp.Diff(harnessWant, string(got)); diff != "" {
		t.Errorf("mailAndDevicePagesUnder() mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{`MailLoginURL "http://solo.test/console/login"`, `DevicePage "/console/device"`, `MailLoginURL "/console/login"`}, moved); diff != "" {
		t.Errorf("mailAndDevicePagesUnder() moved mismatch (-want +got):\n%s", diff)
	}

	// A file that does not import the auth builds none of its settings.
	got, moved, err = pagesUnder("pkg/config/data.go", []byte(src), "example.com/acme/depot/pkg/auth/partners", "/console")
	if err != nil || string(got) != src || moved != nil {
		t.Errorf("pagesUnder() for an auth the file does not import = %q, %v, %v; want the file as it was", got, moved, err)
	}
}
