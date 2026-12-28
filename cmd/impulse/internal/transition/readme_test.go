package transition

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/authpkg"
)

// The opening's forms, as the tests below pin them: the starting application's, and the
// first line every application's opening starts with.
const (
	startingOpening = "An application on the Impulse Framework.\nOne site, one browser application, no tenancy."
	leadLine        = "An application on the Impulse Framework.\n"
)

// readmeOpeningOf is the README's opening paragraph: the text between the heading's
// blank line and the next.
func readmeOpeningOf(t *testing.T, a *app.App) string {
	t.Helper()

	parts := strings.SplitN(read(t, a, readmeFile), "\n\n", 3)
	if len(parts) < 3 {
		t.Fatalf("%s has no paragraph after its heading:\n%s", readmeFile, read(t, a, readmeFile))
	}

	return parts[1]
}

// setOpening writes the paragraph given as the README's opening.
func setOpening(t *testing.T, a *app.App, paragraph string) {
	t.Helper()

	parts := strings.SplitN(read(t, a, readmeFile), "\n\n", 3)
	writeRooted(t, a.Root, readmeFile, parts[0]+"\n\n"+paragraph+"\n\n"+parts[2])
}

// TestOpeningForms pins the paragraph the tool writes for each set of facts the opening
// states: the sites, the browser applications and the tenancy, in the words the README
// carries.
func TestOpeningForms(t *testing.T) {
	t.Parallel()

	tenants := &Tenancy{Table: "Tenants"}
	areas := &Tenancy{Table: "ServiceAreas"}
	tests := []struct {
		name  string
		facts openingFacts
		want  string
	}{
		{
			name:  "the starting application",
			facts: openingFacts{browsers: []string{"console"}},
			want:  startingOpening,
		},
		{
			name:  "a second browser application",
			facts: openingFacts{browsers: []string{"console", "portal"}},
			want:  leadLine + "One site, two browser applications (`console` and `portal`), no tenancy.",
		},
		{
			name:  "tenancy",
			facts: openingFacts{browsers: []string{"console"}, tenancy: tenants, prefix: "api"},
			want: leadLine + "One site, one browser application, tenancy as data: the `Tenant` record (`@tenant`) over\n" +
				"the `Tenants` table is the domain universe, a tenant's key is an id the server generates,\n" +
				"and tenant-scoped routes live under `/api/tenants/{tenantID}/`.",
		},
		{
			name:  "tenancy under a moved API, with a second browser application",
			facts: openingFacts{browsers: []string{"console", "portal"}, tenancy: areas, prefix: "console/api"},
			want: leadLine + "One site, two browser applications (`console` and `portal`), tenancy as data: the\n" +
				"`ServiceArea` record (`@tenant`) over the `ServiceAreas` table is the domain universe, a\n" +
				"tenant's key is an id the server generates, and tenant-scoped routes live under\n" +
				"`/console/api/service-areas/{serviceAreaID}/`.",
		},
		{
			name:  "two sites",
			facts: openingFacts{sites: []string{"console", "portal"}, browsers: []string{"console", "portal"}},
			want:  leadLine + "Two sites (`console` and `portal`), two browser applications (`console` and `portal`), no\ntenancy.",
		},
		{
			name:  "one site left in the sites layout",
			facts: openingFacts{sites: []string{"console"}, browsers: []string{"console"}},
			want:  leadLine + "One site (`console`), one browser application, no tenancy.",
		},
		{
			name:  "three tenanted sites",
			facts: openingFacts{sites: []string{"console", "portal", "kiosk"}, browsers: []string{"console", "portal", "kiosk"}, tenancy: tenants, prefix: "api"},
			want: leadLine + "Three sites (`console`, `portal` and `kiosk`), three browser applications (`console`,\n" +
				"`portal` and `kiosk`), tenancy as data: the `Tenant` record (`@tenant`) over the `Tenants`\n" +
				"table is the domain universe, a tenant's key is an id the server generates, and\n" +
				"tenant-scoped routes live under `/api/tenants/{tenantID}/`.",
		},
		{
			name:  "no browser application",
			facts: openingFacts{},
			want:  leadLine + "One site, no browser application, no tenancy.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := tt.facts.paragraph(); got != tt.want {
				t.Errorf("paragraph() =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

// TestOpeningOfTheStartingApplication holds the starting application's README to the
// paragraph the tool writes for it, so a command that finds it finds its own words.
func TestOpeningOfTheStartingApplication(t *testing.T) {
	t.Parallel()

	a := skeletonSiteApp(t, nil)
	if got, want := readmeOpeningOf(t, a), openingFactsOf(a).paragraph(); got != want {
		t.Errorf("the starting application's opening =\n%s\nwant the tool's paragraph for it\n%s", got, want)
	}
	if got := readmeOpeningOf(t, a); got != startingOpening {
		t.Errorf("the starting application's opening =\n%s\nwant\n%s", got, startingOpening)
	}
}

// TestOpeningFollowsEachCommand holds each command that changes what the application is,
// and each that changes how its people sign in, to the README's opening: the command that
// changes a fact the opening states rewrites a paragraph the tool wrote, and every one of
// them brings the opening impulse new wrote before this form up to it. The fixtures are
// rendered from the base skeleton, so the opening each finds is the one a rendered
// application carries.
func TestOpeningFollowsEachCommand(t *testing.T) {
	t.Parallel()

	tenancy := leadLine + "One site, one browser application, tenancy as data: the `Tenant` record (`@tenant`) over\n" +
		"the `Tenants` table is the domain universe, a tenant's key is an id the server generates,\n" +
		"and tenant-scoped routes live under `/api/tenants/{tenantID}/`."
	twoBrowsers := leadLine + "One site, two browser applications (`console` and `portal`), no tenancy."
	twoSites := leadLine + "Two sites (`console` and `portal`), two browser applications (`console` and `portal`), no\ntenancy."
	tests := []struct {
		name string
		// command applies the command to the application made by setup.
		setup   func(t *testing.T) *app.App
		command func(t *testing.T, a *app.App) *Change
		// legacy starts the command from the opening impulse new wrote before this form.
		legacy bool
		want   string
	}{
		{
			name: "impulse add outlet",
			setup: func(t *testing.T) *app.App {
				t.Helper()

				return skeletonSiteApp(t, nil)
			},
			command: func(t *testing.T, a *app.App) *Change {
				t.Helper()
				_, ch := addPortal(t, a, portalOutlet)

				return ch
			},
			want: twoBrowsers,
		},
		{
			name: "impulse add outlet, to an application whose opening add tenancy wrote before this form",
			setup: func(t *testing.T) *app.App {
				t.Helper()
				a := skeletonSiteApp(t, nil)
				if _, err := (Tenancy{Table: "Tenants"}).Apply(t.Context(), a, &fakeExec{}); err != nil {
					t.Fatalf("Tenancy.Apply() error = %v", err)
				}
				a = mustDiscover(t, a.Root)
				setOpening(t, a, "An application on the Impulse Framework: the smallest one a person can sign in to.\n"+
					"One site, one browser application, tenancy as data: the `Tenant` record (`@tenant`) over the\n"+
					"`Tenants` table is the domain universe, a tenant's key is an id the server generates, and\n"+
					"tenant-scoped routes live under `/api/tenants/{tenantID}/`.")

				return a
			},
			command: func(t *testing.T, a *app.App) *Change {
				t.Helper()
				_, ch := addPortal(t, a, portalOutlet)

				return ch
			},
			want: leadLine + "One site, two browser applications (`console` and `portal`), tenancy as data: the `Tenant`\n" +
				"record (`@tenant`) over the `Tenants` table is the domain universe, a tenant's key is an\n" +
				"id the server generates, and tenant-scoped routes live under\n" +
				"`/console/api/tenants/{tenantID}/`.",
		},
		{
			name: "impulse remove outlet",
			setup: func(t *testing.T) *app.App {
				t.Helper()
				a, _ := addPortal(t, skeletonSiteApp(t, nil), portalOutlet)

				return mustDiscover(t, a.Root)
			},
			command: func(t *testing.T, a *app.App) *Change {
				t.Helper()
				ch, err := RemoveOutlet{Name: "portal"}.Apply(t.Context(), a, &fakeExec{})
				if err != nil {
					t.Fatalf("RemoveOutlet.Apply() error = %v", err)
				}

				return ch
			},
			want: startingOpening,
		},
		{
			name: "impulse add tenancy",
			setup: func(t *testing.T) *app.App {
				t.Helper()

				return skeletonSiteApp(t, nil)
			},
			command: func(t *testing.T, a *app.App) *Change {
				t.Helper()
				ch, err := Tenancy{Table: "Tenants"}.Apply(t.Context(), a, &fakeExec{})
				if err != nil {
					t.Fatalf("Tenancy.Apply() error = %v", err)
				}

				return ch
			},
			want: tenancy,
		},
		{
			name: "impulse add site",
			setup: func(t *testing.T) *app.App {
				t.Helper()

				return skeletonSiteApp(t, nil)
			},
			command: addPortalSite,
			want:    twoSites,
		},
		{
			name: "impulse remove site",
			setup: func(t *testing.T) *app.App {
				t.Helper()
				a := skeletonSiteApp(t, nil)
				addPortalSite(t, a)
				if _, err := (Site{Name: "kiosk"}).Apply(t.Context(), mustDiscover(t, a.Root), &fakeExec{}); err != nil {
					t.Fatalf("Site.Apply() error = %v", err)
				}

				return mustDiscover(t, a.Root)
			},
			command: func(t *testing.T, a *app.App) *Change {
				t.Helper()
				ch, err := RemoveSite{Name: "kiosk"}.Apply(t.Context(), a, &fakeExec{})
				if err != nil {
					t.Fatalf("RemoveSite.Apply() error = %v", err)
				}

				return ch
			},
			want: twoSites,
		},
		{
			name: "impulse add auth",
			setup: func(t *testing.T) *app.App {
				t.Helper()
				a, _ := addPortal(t, skeletonSiteApp(t, nil), portalOutlet)

				return mustDiscover(t, a.Root)
			},
			command: func(t *testing.T, a *app.App) *Change {
				t.Helper()

				return added(t, a, &Auth{Name: "members", Outlet: "portal"})
			},
			legacy: true,
			want:   twoBrowsers,
		},
		{
			name: "impulse add method",
			setup: func(t *testing.T) *app.App {
				t.Helper()

				return skeletonSiteApp(t, nil)
			},
			command: func(t *testing.T, a *app.App) *Change {
				t.Helper()
				ch, err := (&Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodGoogle, Name: "workspace", Authority: AuthorityApplication}}).Apply(t.Context(), a, &fakeExec{})
				if err != nil {
					t.Fatalf("Method.Apply() error = %v", err)
				}

				return ch
			},
			legacy: true,
			want:   startingOpening,
		},
		{
			name: "impulse new from Directory roles",
			setup: func(t *testing.T) *app.App {
				t.Helper()

				return newBase(t, "staff")
			},
			command: func(t *testing.T, a *app.App) *Change {
				t.Helper()
				start := directoryRolesStart(app.MethodGoogle, "fleet.example")
				ch, err := start.Apply(t.Context(), a, &fakeExec{})
				if err != nil {
					t.Fatalf("DirectoryStart.Apply() error = %v", err)
				}

				return ch
			},
			legacy: true,
			want:   startingOpening,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := tt.setup(t)
			if tt.legacy {
				setOpening(t, a, legacyStartingOpening)
			}
			ch := tt.command(t, a)
			if got := readmeOpeningOf(t, a); got != tt.want {
				t.Errorf("the opening after the command =\n%s\nwant\n%s", got, tt.want)
			}
			said := slices.ContainsFunc(ch.Did, func(line string) bool {
				return strings.HasPrefix(line, readmeFile+": the opening says what the application is now: ")
			})
			if !said {
				t.Errorf("Did names no rewrite of the opening; got:\n%s", strings.Join(ch.Did, "\n"))
			}
		})
	}
}

// TestOpeningInTheAuthorsWords holds a command to an opening the author wrote: it is left
// as it is, and the tool's paragraph for the application is handed over where the command
// changed what the opening states, and not where it changed nothing of it.
func TestOpeningInTheAuthorsWords(t *testing.T) {
	t.Parallel()

	const own = "The lighthouse keepers' rota."
	t.Run("a command that changes what the opening states", func(t *testing.T) {
		t.Parallel()

		a := skeletonSiteApp(t, nil)
		setOpening(t, a, own)
		_, ch := addPortal(t, a, portalOutlet)
		if got := readmeOpeningOf(t, a); got != own {
			t.Errorf("the author's opening was rewritten:\n%s", got)
		}
		want := []Handed{{
			File: readmeFile,
			What: "its opening is not the paragraph impulse writes, so it was left as it is: where it no longer says what the application is, say it. The tool's paragraph for the application as it is now:",
			Text: leadLine + "One site, two browser applications (`console` and `portal`), no tenancy.",
		}}
		got := slices.DeleteFunc(slices.Clone(ch.Handed), func(h Handed) bool {
			return h.File != readmeFile
		})
		if !slices.Equal(got, want) {
			t.Errorf("the README's handed edits = %q, want %q", got, want)
		}
	})
	t.Run("a command that changes nothing it states", func(t *testing.T) {
		t.Parallel()

		a := skeletonSiteApp(t, nil)
		setOpening(t, a, own)
		ch, err := (&Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodGoogle, Name: "workspace", Authority: AuthorityApplication}}).Apply(t.Context(), a, &fakeExec{})
		if err != nil {
			t.Fatalf("Method.Apply() error = %v", err)
		}
		if got := readmeOpeningOf(t, a); got != own {
			t.Errorf("the author's opening was rewritten:\n%s", got)
		}
		for _, h := range ch.Handed {
			if h.File == readmeFile {
				t.Errorf("a README edit is handed where the opening's facts did not change: %+v", h)
			}
		}
	})
}

// layoutSection is the README's section from its Layout heading to the next heading.
func layoutSection(t *testing.T, readme string) string {
	t.Helper()

	start := strings.Index(readme, "\n## Layout\n")
	if start < 0 {
		t.Fatalf("the README has no Layout section:\n%s", readme)
	}
	section := readme[start+1:]
	if end := strings.Index(section[1:], "\n## "); end >= 0 {
		section = section[:end+2]
	}

	return section
}

// pathExtRE matches a name in backticks that names a file by its extension.
var pathExtRE = regexp.MustCompile(`\.(go|json|ts|mod|md|sql|sh|template|toml|ya?ml)$`)

// optionalLayoutPaths are the paths the Layout section names as ones an application may
// not have: "an application without the directory has nothing to apply".
var optionalLayoutPaths = []string{"schema/devseed"}

// layoutPaths are the paths the Layout section names in backticks, each with the paths it
// may stand for in the application: a bullet's leading name; a name with a slash that is
// not a route (no leading slash) and not a flag; a file named by its extension. A name
// under apps/<site>/ is the first site's, and a name in the bullet that leads with
// apps/<site>/ is under that site too.
func layoutPaths(section, firstSite string) map[string][]string {
	paths := map[string][]string{}
	tick := regexp.MustCompile("`([^`]+)`")
	var bullet []string
	flush := func() {
		if len(bullet) == 0 {
			return
		}
		text := strings.Join(bullet, "\n")
		head := ""
		if m := regexp.MustCompile("^- `([^`]+)`").FindStringSubmatch(text); m != nil {
			head = m[1]
		}
		for _, m := range tick.FindAllStringSubmatch(text, -1) {
			name := m[1]
			isPath := name == head || (strings.Contains(name, "/") && !strings.HasPrefix(name, "/")) || pathExtRE.MatchString(name)
			if !isPath || strings.ContainsAny(name, " =") || strings.HasPrefix(name, "-") || slices.Contains(optionalLayoutPaths, name) {
				continue
			}
			siteDir := path.Join("apps", firstSite)
			candidates := []string{strings.ReplaceAll(name, "<site>", firstSite)}
			if strings.HasPrefix(head, "apps/<site>/") && name != head {
				candidates = append(candidates, path.Join(siteDir, name))
			}
			paths[name] = candidates
		}
		bullet = nil
	}
	for line := range strings.Lines(section) {
		if strings.HasPrefix(line, "- ") || !strings.HasPrefix(line, " ") {
			flush()
		}
		if strings.HasPrefix(line, "- ") || strings.HasPrefix(line, " ") {
			bullet = append(bullet, line)
		}
	}
	flush()

	return paths
}

// TestReadmeLayoutNamesWhatIsThere holds the README's Layout section to the tree it
// describes: every path it names in backticks is in the application, for the starting
// application and for one promoted to two sites.
func TestReadmeLayoutNamesWhatIsThere(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		app   func(t *testing.T) *app.App
		least int
	}{
		{name: "the starting application", app: func(t *testing.T) *app.App {
			t.Helper()

			return skeletonSiteApp(t, nil)
		}, least: 15},
		{
			name: "promoted to two sites",
			app: func(t *testing.T) *app.App {
				t.Helper()
				a := skeletonSiteApp(t, nil)
				addPortalSite(t, a)

				return mustDiscover(t, a.Root)
			},
			least: 15,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := tt.app(t)
			first := a.Profile().Sites[0].Name
			paths := layoutPaths(layoutSection(t, read(t, a, readmeFile)), first)
			if len(paths) < tt.least {
				t.Fatalf("the Layout section names %d paths, want at least %d: %v", len(paths), tt.least, paths)
			}
			var missing []string
			for name, candidates := range paths {
				if !slices.ContainsFunc(candidates, func(rel string) bool {
					return exists(a, rel)
				}) {
					missing = append(missing, name)
				}
			}
			slices.Sort(missing)
			if len(missing) > 0 {
				t.Errorf("the Layout section names paths the application does not have: %s", strings.Join(missing, ", "))
			}
		})
	}
}

// TestSitePromotion_theReadmeLayout holds the promotion to the README's Layout section:
// the starting application's section becomes the sites layout's, which names where the
// identity tree is now, and a section the author changed is left and handed over.
func TestSitePromotion_theReadmeLayout(t *testing.T) {
	t.Parallel()

	t.Run("the starting application's section", func(t *testing.T) {
		t.Parallel()

		a := skeletonSiteApp(t, nil)
		ch := addPortalSite(t, a)
		section := layoutSection(t, read(t, a, readmeFile))
		for _, want := range []string{"`apps/<site>/` is one site", "`apps/console/pkg/identity`", "`pkg/sharedresources`", "`cmd/generate/<site>generator`"} {
			if !strings.Contains(section, want) {
				t.Errorf("the Layout section lacks %s:\n%s", want, section)
			}
		}
		if !slices.Contains(ch.Did, "README.md: the Layout section describes the sites layout: each site under apps/<site>/, the shared packages at the root, and the staff auth's management under apps/console/pkg/identity") {
			t.Errorf("Did names no rewrite of the Layout section; got:\n%s", strings.Join(ch.Did, "\n"))
		}
	})
	t.Run("a section the author changed", func(t *testing.T) {
		t.Parallel()

		a := skeletonSiteApp(t, func(t *testing.T, root string) {
			t.Helper()
			rewriteRooted(t, root, readmeFile, "- `main.go` serves the API", "- `main.go` serves our API")
		})
		ch := addPortalSite(t, a)
		section := layoutSection(t, read(t, a, readmeFile))
		if !strings.Contains(section, "- `main.go` serves our API") {
			t.Errorf("the author's Layout section was rewritten:\n%s", section)
		}
		var handed []Handed
		for _, h := range ch.Handed {
			if h.File == readmeFile {
				handed = append(handed, h)
			}
		}
		if len(handed) != 1 || !strings.HasPrefix(handed[0].What, "its Layout section is not the one impulse new writes, so it was left as it is") || !strings.Contains(handed[0].Text, "`apps/<site>/` is one site") {
			t.Errorf("the README's handed edits = %+v, want the sites layout's section handed over", handed)
		}
	})
}
