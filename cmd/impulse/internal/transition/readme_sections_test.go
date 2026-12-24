package transition

import (
	"io/fs"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/lines"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton"
)

// readmeSection is the README's section under the heading given ("## Running it", "###
// Browser apps"): from the heading's line to the next heading of the same level or a
// higher one, or the end.
func readmeSection(t *testing.T, readme, heading string) string {
	t.Helper()

	start := strings.Index(readme, "\n"+heading+"\n")
	if start < 0 {
		t.Fatalf("the README has no %q section:\n%s", heading, readme)
	}
	section := readme[start+1:]
	level := strings.Index(heading, " ")
	offset := len(heading) + 1
	for line := range strings.Lines(section[offset:]) {
		if hashes := strings.Index(line, " "); hashes > 0 && hashes <= level && strings.Trim(line[:hashes], "#") == "" {
			return section[:offset]
		}
		offset += len(line)
	}

	return section
}

// baseReadmeSection is the base skeleton's README section under the heading, its
// placeholder auth as the base renders it.
func baseReadmeSection(t *testing.T, heading string) string {
	t.Helper()

	tree, err := skeleton.FS(skeleton.Base)
	if err != nil {
		t.Fatal(err)
	}
	data, err := fs.ReadFile(tree, readmeFile)
	if err != nil {
		t.Fatal(err)
	}

	return readmeSection(t, string(data), heading)
}

// readmeTick is a name the README writes as code.
var readmeTick = regexp.MustCompile("`([^`\n]+)`")

// readmeFileRE matches a name in backticks that names a file by its extension.
var readmeFileRE = regexp.MustCompile(`\.(go|json|ts|js|mod|md|sql|sh|template|toml|ya?ml|scss|lock|png|svg|webmanifest)$`)

// readmeNotOnDisk are the names the README gives that a made application does not hold,
// each for its reason.
var readmeNotOnDisk = map[string]string{
	"resource/README.md":     "the framework's own README",
	"application/signals":    "a Firestore document",
	"ngsw.json":              "a production build's output",
	"src/_theme-colors.scss": "impulse brand writes it once the workspace's packages are installed",
	"schema/devseed":         "an application without the directory has nothing to apply",
	"schema/devseed/<n>_dev_feature_flags.up.sql": "impulse add feature writes it",
}

// readmeRelativeNames are the names the README gives relative to a directory it names in
// the same sentence: each is under some directory of the application.
var readmeRelativeNames = []string{"icons/", "public/"}

// readmeProblems are what the README names that the application does not hold: a path in
// backticks that is not there, a directory a command line changes into that is not there,
// a process an overmind line names that the Procfile does not declare, and a browser
// process of the Procfile (one that starts a development server) that the line restarting
// the dev servers leaves out. The Layout
// section's paths are read as TestReadmeLayoutNamesWhatIsThere reads them (layoutPaths);
// elsewhere a path under apps/<site>/, or one the sentence calls a site's, is read under
// the first site.
func readmeProblems(t *testing.T, a *app.App) []string {
	t.Helper()

	readme := read(t, a, readmeFile)
	var files, dirs []string
	err := filepath.WalkDir(a.Root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(a.Root, p)
		if d.IsDir() {
			dirs = append(dirs, filepath.ToSlash(rel)+"/")
		} else {
			files = append(files, filepath.ToSlash(rel))
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	first := ""
	if p := a.Profile(); p.Layout == app.LayoutSites {
		first = p.Sites[0].Name
	}
	holds := func(name string) bool {
		pattern := regexp.MustCompile(`<[^>]+>`).ReplaceAllString(strings.ReplaceAll(name, "<site>", first), "*")
		matches, _ := filepath.Glob(filepath.Join(a.Root, filepath.FromSlash(strings.TrimSuffix(pattern, "/"))))

		return len(matches) > 0
	}
	var problems []string
	layoutStart := strings.Index(readme, "\n## Layout\n") + 1
	layout := ""
	if layoutStart > 0 {
		layout = layoutSection(t, readme)
		for name, candidates := range layoutPaths(layout, first) {
			if !slices.ContainsFunc(candidates, func(rel string) bool {
				return exists(a, rel)
			}) {
				problems = append(problems, "no "+name+" (Layout)")
			}
		}
	}
	for _, m := range readmeTick.FindAllStringSubmatchIndex(readme, -1) {
		if layoutStart > 0 && m[0] >= layoutStart && m[0] < layoutStart+len(layout) {
			continue
		}
		name := readme[m[2]:m[3]]
		if strings.ContainsAny(name, " =:") || strings.HasPrefix(name, "/") || strings.HasPrefix(name, "@") || strings.HasPrefix(name, "-") {
			continue
		}
		if _, ok := readmeNotOnDisk[name]; ok {
			continue
		}
		switch {
		case slices.Contains(readmeRelativeNames, name):
			if !slices.ContainsFunc(dirs, func(d string) bool {
				return strings.HasSuffix(d, "/"+name)
			}) {
				problems = append(problems, "no directory "+name)
			}
		case strings.Contains(name, "/"):
			siteOwn := first != "" && strings.HasSuffix(readme[:m[0]], "site's ")
			if !holds(name) && (!siteOwn || !holds(path.Join("apps", first, name))) {
				problems = append(problems, "no "+name)
			}
		case readmeFileRE.MatchString(name):
			if !slices.ContainsFunc(files, func(f string) bool {
				return path.Base(f) == name
			}) {
				problems = append(problems, "no file named "+name)
			}
		}
	}
	procfile := lines.ReadProcfile(read(t, a, "Procfile"))
	var processes, browsers []string
	for _, e := range procfile.Entries() {
		processes = append(processes, e.Name)
		if strings.Contains(e.Command, "bun run start:") {
			browsers = append(browsers, e.Name)
		}
	}
	cdRE := regexp.MustCompile(`\bcd ("[^"]+"|[^ )&;]+)`)
	loopRE := regexp.MustCompile(`\bfor (\w+) in (\S+); do`)
	for line := range strings.Lines(readme) {
		if !strings.HasPrefix(line, "    ") {
			continue
		}
		code := strings.TrimSpace(line)
		loops := map[string]string{}
		for _, m := range loopRE.FindAllStringSubmatch(code, -1) {
			loops[m[1]] = m[2]
			if !holds(m[2]) {
				problems = append(problems, "no directory "+m[2]+" for the loop of: "+code)
			}
		}
		for _, m := range cdRE.FindAllStringSubmatch(code, -1) {
			dir := strings.Trim(m[1], `"`)
			if variable, ok := strings.CutPrefix(dir, "$"); ok && loops[variable] != "" {
				continue
			}
			if !holds(dir) {
				problems = append(problems, "no directory "+dir+" to change into: "+code)
			}
		}
		named := []string{}
		if rest, ok := strings.CutPrefix(code, "overmind start -l "); ok {
			named = strings.Split(strings.Fields(rest)[0], ",")
		}
		if rest, ok := strings.CutPrefix(code, "overmind restart "); ok {
			named = strings.Fields(rest)
			for _, process := range browsers {
				if !slices.Contains(named, process) {
					problems = append(problems, "the dev server "+process+" is not restarted: "+code)
				}
			}
		}
		for _, process := range named {
			if !slices.Contains(processes, process) {
				problems = append(problems, "no process "+process+" in the Procfile: "+code)
			}
		}
	}

	return problems
}

// TestReadmeNamesWhatIsThere holds the whole README to the application it describes: every
// path it names in backticks, every directory a command line changes into, and every
// process an overmind line names is in the application, for the starting application and
// after each command that changes where things are.
func TestReadmeNamesWhatIsThere(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		app  func(t *testing.T) *app.App
	}{
		{name: "the starting application", app: func(t *testing.T) *app.App {
			t.Helper()

			return skeletonSiteApp(t, nil)
		}},
		{name: "a second browser application", app: func(t *testing.T) *app.App {
			t.Helper()
			a, _ := addPortal(t, skeletonSiteApp(t, nil), portalOutlet)

			return mustDiscover(t, a.Root)
		}},
		{name: "promoted to two sites", app: func(t *testing.T) *app.App {
			t.Helper()
			a := skeletonSiteApp(t, nil)
			addPortalSite(t, a)

			return mustDiscover(t, a.Root)
		}},
		{name: "a second browser application, then promoted to two sites", app: func(t *testing.T) *app.App {
			t.Helper()
			a, _ := addPortal(t, skeletonSiteApp(t, nil), portalOutlet)
			addKioskSite(t, mustDiscover(t, a.Root))

			return mustDiscover(t, a.Root)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if problems := readmeProblems(t, tt.app(t)); len(problems) > 0 {
				t.Errorf("the README names what the application does not hold:\n%s", strings.Join(problems, "\n"))
			}
		})
	}
}

// addKioskSite adds a site named kiosk to a flat application, its existing site named
// console: the promotion of an application whose console is not alone in its workspace.
func addKioskSite(t *testing.T, a *app.App) *Change {
	t.Helper()

	ch, err := Site{Name: "kiosk", Existing: "console"}.Apply(t.Context(), a, &fakeExec{})
	if err != nil {
		t.Fatalf("Site.Apply() error = %v", err)
	}

	return ch
}

// containsWords reports whether the text says the words of want in order, however the
// lines of either are broken; a want that holds a line break holds the text's lines as they
// are.
func containsWords(text, want string) bool {
	if strings.Contains(want, "\n") {
		return strings.Contains(text, want)
	}

	return strings.Contains(strings.Join(strings.Fields(text), " "), strings.Join(strings.Fields(want), " "))
}

// readmeHanded are the README's handed edits.
func readmeHanded(ch *Change) []Handed {
	var handed []Handed
	for _, h := range ch.Handed {
		if h.File == readmeFile {
			handed = append(handed, h)
		}
	}

	return handed
}

// The web/ bullet of the Layout section, as the tool writes it for the starting
// application's one project and for the console and the portal.
const (
	consoleWebBullet = "- `web/` is the Angular workspace, one project per browser application (`console`).\n" +
		"  `web/go.mod` exists only to keep Go tooling out of `node_modules`.\n"
	portalWebBullet = "- `web/` is the Angular workspace, one project per browser application (`console`,\n" +
		"  `portal`); each has its own generated client (`GenerateTypescript` per outlet).\n" +
		"  `web/go.mod` exists only to keep Go tooling out of `node_modules`.\n"
)

// TestReadmeFollowsTheBrowserApplications holds impulse add outlet and remove outlet to
// the README's word on the workspace's browser applications: the Layout section's web/
// bullet and the Browser apps section are written for the projects the command leaves,
// where each is still the tool's for the projects it found, and the promotion after them
// still knows the sections as the tool's.
func TestReadmeFollowsTheBrowserApplications(t *testing.T) {
	t.Parallel()

	t.Run("impulse add outlet", func(t *testing.T) {
		t.Parallel()

		a, ch := addPortal(t, skeletonSiteApp(t, nil), portalOutlet)
		readme := read(t, a, readmeFile)
		if layout := layoutSection(t, readme); !strings.Contains(layout, portalWebBullet) {
			t.Errorf("the Layout section does not list both projects:\n%s", layout)
		}
		apps := readmeSection(t, readme, "### Browser apps")
		for _, unwanted := range []string{"The console is an Angular workspace", "The brand is declared once, in `web/console/brand.json`", "The console installs as a progressive web app", "The console's component specs", "    overmind restart console\n"} {
			if strings.Contains(apps, unwanted) {
				t.Errorf("the Browser apps section still speaks of the console alone (%q):\n%s", unwanted, apps)
			}
		}
		for _, want := range []string{"one project each (`console` and `portal`)", "(`web/console/brand.json` and `web/portal/brand.json`)", "\n\n    (cd web && ./weblib.sh push)\n    overmind restart console portal\n\n", "`bun ng test console` or `bun ng test portal` watches one", "`console` at http://127.0.0.1:4300/console/"} {
			if !containsWords(apps, want) {
				t.Errorf("the Browser apps section lacks %q:\n%s", want, apps)
			}
		}
		wantDid(t, ch,
			"README.md: the Layout section's web/ bullet lists the workspace's projects: console and portal",
			"README.md: the Browser apps section speaks of the workspace's browser applications: console and portal",
		)
	})
	t.Run("impulse add outlet under a hand-written router", func(t *testing.T) {
		t.Parallel()

		// A hand-written router leaves the console at the root, so the section gives its
		// address there.
		a, _ := addPortal(t, skeletonSiteApp(t, func(t *testing.T, root string) {
			t.Helper()
			rewriteRooted(t, root, "cmd/generate/resourcegenerator/generator.go", "\t\tgeneration.GenerateRouter(),\n", "")
		}), portalOutlet)
		apps := readmeSection(t, read(t, a, readmeFile), "### Browser apps")
		if !containsWords(apps, "`console` at http://127.0.0.1:4300. Every other browser application") {
			t.Errorf("the Browser apps section does not give the console's address at the root, where a hand-written router leaves it:\n%s", apps)
		}
	})
	t.Run("impulse remove outlet after it", func(t *testing.T) {
		t.Parallel()

		a, _ := addPortal(t, skeletonSiteApp(t, nil), portalOutlet)
		ch, err := RemoveOutlet{Name: "portal"}.Apply(t.Context(), mustDiscover(t, a.Root), &fakeExec{})
		if err != nil {
			t.Fatalf("RemoveOutlet.Apply() error = %v", err)
		}
		readme := read(t, a, readmeFile)
		if layout := layoutSection(t, readme); !strings.Contains(layout, consoleWebBullet) {
			t.Errorf("the Layout section's web/ bullet is not the starting one:\n%s", layout)
		}
		// The console stays under its own path, so its address and its API are named where
		// they are now.
		want := strings.Replace(baseReadmeSection(t, "### Browser apps"), "http://127.0.0.1:4300 proxying `/api` to the server", "http://127.0.0.1:4300/console/ proxying `/console/api` to the server", 1)
		if got := readmeSection(t, readme, "### Browser apps"); got != want {
			t.Errorf("the Browser apps section =\n%s\nwant the starting one, the console's API where it is now:\n%s", got, want)
		}
		wantDid(t, ch,
			"README.md: the Layout section's web/ bullet lists the workspace's projects: console",
			"README.md: the Browser apps section speaks of the workspace's browser applications: console",
		)
	})
	t.Run("impulse add site after an outlet", func(t *testing.T) {
		t.Parallel()

		a, _ := addPortal(t, skeletonSiteApp(t, nil), portalOutlet)
		ch := addKioskSite(t, mustDiscover(t, a.Root))
		readme := read(t, a, readmeFile)
		if layout := layoutSection(t, readme); !strings.Contains(layout, "`apps/<site>/` is one site") {
			t.Errorf("the Layout section is not the sites layout's:\n%s", layout)
		}
		running := readmeSection(t, readme, "## Running it")
		if !strings.Contains(running, "overmind start -l spanner,firestore,console,kiosk\n") {
			t.Errorf("the Running it section is not the sites layout's:\n%s", running)
		}
		// The portal's dev server keeps the process named for its project, beside the
		// console site's first, so the line restarting the dev servers names it too.
		if !strings.Contains(running, "    overmind restart console-web portal kiosk-web\n") {
			t.Errorf("the Running it section does not restart every dev server:\n%s", running)
		}
		if handed := readmeHanded(ch); len(handed) != 0 {
			t.Errorf("the README's sections were handed over, where they are the tool's: %+v", handed)
		}
	})
	t.Run("a web/ bullet the author changed", func(t *testing.T) {
		t.Parallel()

		const own = "- `web/` is our Angular workspace, one project per browser application (`console`).\n"
		a := skeletonSiteApp(t, func(t *testing.T, root string) {
			t.Helper()
			rewriteRooted(t, root, readmeFile, "- `web/` is the Angular workspace, one project per browser application (`console`).\n", own)
		})
		before := layoutSection(t, read(t, a, readmeFile))
		a, ch := addPortal(t, a, portalOutlet)
		if got := layoutSection(t, read(t, a, readmeFile)); got != before {
			t.Errorf("the author's Layout section was rewritten:\n%s", got)
		}
		handed := readmeHanded(ch)
		if !slices.ContainsFunc(handed, func(h Handed) bool {
			return strings.HasPrefix(h.What, "its Layout section's `web/` bullet is not the one impulse writes") && h.Text == strings.TrimSuffix(portalWebBullet, "\n")
		}) {
			t.Errorf("the README's handed edits = %+v, want the tool's web/ bullet for both projects handed over", handed)
		}
	})
	t.Run("a Browser apps section the author changed", func(t *testing.T) {
		t.Parallel()

		a := skeletonSiteApp(t, func(t *testing.T, root string) {
			t.Helper()
			rewriteRooted(t, root, readmeFile, "The console is an Angular workspace under `web/`", "Our console is an Angular workspace under `web/`")
		})
		before := readmeSection(t, read(t, a, readmeFile), "### Browser apps")
		a, ch := addPortal(t, a, portalOutlet)
		if got := readmeSection(t, read(t, a, readmeFile), "### Browser apps"); got != before {
			t.Errorf("the author's Browser apps section was rewritten:\n%s", got)
		}
		handed := readmeHanded(ch)
		if !slices.ContainsFunc(handed, func(h Handed) bool {
			return strings.HasPrefix(h.What, "its Browser apps section is not the one impulse writes") && containsWords(h.Text, "one project each (`console` and `portal`)")
		}) {
			t.Errorf("the README's handed edits = %+v, want the tool's Browser apps section handed over", handed)
		}
	})
}

// TestSitePromotion_theReadmeSections holds the promotion to the README's other sections
// the one-site layout wrote: Running it, with its Browser apps, and Checks are the sites
// layout's, the phrase in Feature flags names a site's package, and a section the author
// changed is left byte for byte and handed over.
func TestSitePromotion_theReadmeSections(t *testing.T) {
	t.Parallel()

	t.Run("the starting application's sections", func(t *testing.T) {
		t.Parallel()

		a := skeletonSiteApp(t, nil)
		ch := addPortalSite(t, a)
		readme := read(t, a, readmeFile)
		running := readmeSection(t, readme, "## Running it")
		for _, want := range []string{
			"    overmind start -l spanner,firestore,console,portal\n",
			"Each site has its own Angular workspace, `apps/<site>/web`",
			"    for w in apps/*/web; do (cd \"$w\" && ./weblib.sh local); done\n",
			"    overmind restart console-web portal-web\n",
		} {
			if !strings.Contains(running, want) {
				t.Errorf("the Running it section lacks %q:\n%s", want, running)
			}
		}
		checks := readmeSection(t, readme, "## Checks")
		if want := "    for w in apps/*/web; do (cd \"$w\" && bun run build && bun run lint && bun run test); done\n"; !strings.Contains(checks, want) {
			t.Errorf("the Checks section lacks %q:\n%s", want, checks)
		}
		if flags := readmeSection(t, readme, "## Feature flags"); !strings.Contains(flags, "a `resource.Feature` constant in a site's `pkg/resources`") {
			t.Errorf("the Feature flags section does not name a site's package:\n%s", flags)
		}
		wantDid(t, ch,
			"README.md: the Running it section describes the sites layout: each site's server is the process named for the site, its first browser application's dev server <site>-web, and its workspace apps/<site>/web",
			"README.md: the Checks section checks each site's workspace, apps/<site>/web",
			"README.md: the Feature flags section says a flag's constant is in a site's pkg/resources",
		)
	})
	for _, tt := range []struct {
		name, heading, old, own, what string
	}{
		{
			name:    "a Running it section the author changed",
			heading: "## Running it",
			old:     "    overmind start -l spanner,firestore,server\n",
			own:     "    overmind start -l spanner,firestore,server # ours\n",
			what:    "its Running it section is not the one impulse new writes, so it was left as it is",
		},
		{
			name:    "a Checks section the author changed",
			heading: "## Checks",
			old:     "    golangci-lint-v2 run\n",
			own:     "    golangci-lint-v2 run ./...\n",
			what:    "its Checks section is not the one impulse new writes, so it was left as it is",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := skeletonSiteApp(t, func(t *testing.T, root string) {
				t.Helper()
				rewriteRooted(t, root, readmeFile, tt.old, tt.own)
			})
			before := readmeSection(t, read(t, a, readmeFile), tt.heading)
			ch := addPortalSite(t, a)
			if got := readmeSection(t, read(t, a, readmeFile), tt.heading); got != before {
				t.Errorf("the author's section was rewritten:\n%s", got)
			}
			handed := readmeHanded(ch)
			if !slices.ContainsFunc(handed, func(h Handed) bool {
				return strings.HasPrefix(h.What, tt.what) && strings.Contains(h.Text, "apps/*/web")
			}) {
				t.Errorf("the README's handed edits = %+v, want the sites layout's %s handed over", handed, tt.heading)
			}
		})
	}
}
