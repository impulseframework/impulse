package transition

import (
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/lines"
)

// procfileHeader is the comment at the head of the application's Procfile.
func procfileHeader(t *testing.T, a *app.App) string {
	t.Helper()

	procfile := read(t, a, "Procfile")

	return procfile[:procfileHeaderEnd(procfile)]
}

// TestSitePromotion_theProcfileComment holds the promotion to the comment at the head of
// the Procfile, which describes the processes the promotion renames: where it is still the
// one impulse new wrote it is the sites layout's, which names no process the Procfile
// lacks, and a comment the author changed is left byte for byte and handed over.
func TestSitePromotion_theProcfileComment(t *testing.T) {
	t.Parallel()

	const did = "Procfile: the comment at its head describes the sites layout's processes: each site's server is the process named for the site, and its first browser application's dev server <site>-web"
	promoted := func(t *testing.T, a *app.App, sites string) {
		t.Helper()

		header := procfileHeader(t, a)
		for _, unwanted := range []string{"# server:", "# console:", "spanner,firestore,server"} {
			if strings.Contains(header, unwanted) {
				t.Errorf("the Procfile's comment still describes the one-site layout's processes (%q):\n%s", unwanted, header)
			}
		}
		for _, want := range []string{"# <site>:", "# *-web:", "overmind start -l spanner,firestore," + sites + "\n"} {
			if !strings.Contains(header, want) {
				t.Errorf("the Procfile's comment lacks %q:\n%s", want, header)
			}
		}
		var processes []string
		for _, e := range lines.ReadProcfile(read(t, a, "Procfile")).Entries() {
			processes = append(processes, e.Name)
		}
		for _, site := range strings.Split(sites, ",") {
			if !slices.Contains(processes, site) {
				t.Errorf("the Procfile's comment starts the process %s, which the Procfile does not declare: %v", site, processes)
			}
		}
	}

	t.Run("the starting application's comment", func(t *testing.T) {
		t.Parallel()

		a := skeletonSiteApp(t, nil)
		ch := addPortalSite(t, a)
		promoted(t, a, "console,portal")
		wantDid(t, ch, did)
	})
	t.Run("after impulse add outlet", func(t *testing.T) {
		t.Parallel()

		a, _ := addPortal(t, skeletonSiteApp(t, nil), portalOutlet)
		ch := addKioskSite(t, mustDiscover(t, a.Root))
		promoted(t, a, "console,kiosk")
		wantDid(t, ch, did)
	})
	t.Run("after an outlet impulse new laid in", func(t *testing.T) {
		t.Parallel()

		// impulse new writes the comment for both browser applications, as impulse add
		// outlet does, so the comment is the tool's in that form.
		laid := portalOutlet
		laid.Fresh = true
		a, _ := addPortal(t, skeletonSiteApp(t, nil), laid)
		if header := procfileHeader(t, a); !strings.Contains(header, "# portal:") {
			t.Fatalf("the Procfile's comment has no entry for the portal's process:\n%s", header)
		}
		ch := addKioskSite(t, mustDiscover(t, a.Root))
		promoted(t, a, "console,kiosk")
		wantDid(t, ch, did)
	})
	t.Run("after an outlet of an earlier release", func(t *testing.T) {
		t.Parallel()

		// An earlier release left the starting comment, its API renamed, after an outlet,
		// so the comment is the tool's in that form too.
		a := skeletonSiteApp(t, nil)
		starting := procfileHeader(t, a)
		a, _ = addPortal(t, a, portalOutlet)
		procfile := read(t, a, "Procfile")
		earlier := strings.Replace(starting, "with /api proxied to it", "with /console/api proxied to it", 1)
		if err := os.WriteFile(a.Abs("Procfile"), []byte(earlier+procfile[procfileHeaderEnd(procfile):]), 0o644); err != nil {
			t.Fatal(err)
		}
		ch := addKioskSite(t, mustDiscover(t, a.Root))
		promoted(t, a, "console,kiosk")
		wantDid(t, ch, did)
	})
	t.Run("a comment the author changed", func(t *testing.T) {
		t.Parallel()

		a := skeletonSiteApp(t, func(t *testing.T, root string) {
			t.Helper()
			rewriteRooted(t, root, "Procfile", "# server:    waits for both emulators", "# server:    our server waits for both emulators")
		})
		before := procfileHeader(t, a)
		ch := addPortalSite(t, a)
		if got := procfileHeader(t, a); got != before {
			t.Errorf("the author's comment was rewritten:\n%s", got)
		}
		if !slices.ContainsFunc(ch.Handed, func(h Handed) bool {
			return h.File == "Procfile" && strings.HasPrefix(h.What, "the comment at its head is not the one impulse new writes") && strings.Contains(h.Text, "# <site>:")
		}) {
			t.Errorf("the handed edits = %+v, want the sites layout's comment handed over", ch.Handed)
		}
	})
}

// The entries of the comment at the head of the Procfile that the tool writes for the
// console and the portal under the generated router, and the console's alone in the
// starting application and where it stays under its own path.
const (
	consoleStartingComment = "# console:   waits for the server, then ng serve with /api proxied to it. Browse\n" +
		"#            http://127.0.0.1:4300.\n"
	consoleMovedComment = "# console:   waits for the server, then ng serve with /console/api proxied to it. Browse\n" +
		"#            http://127.0.0.1:4300/console/.\n"
	consoleComment = "# console:   waits for the server, then ng serve with its API proxied to it. Browse\n" +
		"#            http://127.0.0.1:4300/console/.\n"
	portalComment = "# portal:    waits for the server, then ng serve with its API proxied to it. Browse\n" +
		"#            http://127.0.0.1:4300/portal/, which the console's dev server forwards to it.\n"
)

// portalProcfileComment is the comment at the head of the Procfile after impulse add
// outlet portal on the starting application, under the generated router.
const portalProcfileComment = `# Development process file for overmind (https://github.com/DarthSim/overmind):
#
#     cp .envrc.template .envrc && direnv allow && overmind start
#
# spanner:   a fresh Spanner emulator (--rm, so every start bootstraps from scratch).
# firestore: a fresh Firestore emulator, the live service in development: the subscriptions
#            the server registers, the change sets the browser listens to and the signals
#            document its instances tell each other through, under the rules in
#            schema/firestore. Firestore needs no schema, so nothing bootstraps it.
# server:    waits for both emulators, bootstraps the database (schema, roles, development
#            logins), then serves the application. Bootstrap and serve share one process
#            so the server never races the bootstrap.
# console:   waits for the server, then ng serve with its API proxied to it. Browse
#            http://127.0.0.1:4300/console/.
# portal:    waits for the server, then ng serve with its API proxied to it. Browse
#            http://127.0.0.1:4300/portal/, which the console's dev server forwards to it.
#
# The browser processes need the web workspace installed once first (README, "Browser
# apps"); until then start the Go side alone: overmind start -l spanner,firestore,server
#
# The browser processes are handed the server's port as API_PORT, which the proxy reads,
# and run without PORT: Angular's development server takes PORT for its own port.
#
# .envrc sets OVERMIND_NO_PORT so PORT reaches each process as written; without it overmind
# reassigns PORT per process (base, base+100, ...) and the server binds the wrong port.
`

// procfileCommentEntries are the entries of the comment at the head of the application's
// Procfile by the process they name: a line "# <name>:" and the lines after it that start
// with "#" and two spaces.
func procfileCommentEntries(t *testing.T, a *app.App) map[string]string {
	t.Helper()

	entryRE := regexp.MustCompile(`^# ([A-Za-z0-9_-]+): `)
	entries := map[string]string{}
	name := ""
	for line := range strings.Lines(procfileHeader(t, a)) {
		if m := entryRE.FindStringSubmatch(line); m != nil {
			name = m[1]
			entries[name] = line

			continue
		}
		if name != "" && strings.HasPrefix(line, "#  ") {
			entries[name] += line

			continue
		}
		name = ""
	}

	return entries
}

// wantCommentHeldToFiles holds the comment at the head of the Procfile to the files it
// describes: each entry names a process the Procfile declares, each process that runs a
// start: script has an entry, and each browser application's address ends with the path
// angular.json serves the project under.
func wantCommentHeldToFiles(t *testing.T, a *app.App) {
	t.Helper()

	entries := procfileCommentEntries(t, a)
	var processes []string
	for _, e := range lines.ReadProcfile(read(t, a, "Procfile")).Entries() {
		processes = append(processes, e.Name)
		starts := slices.ContainsFunc(lines.CommandWords(e.Command), func(w string) bool {
			return strings.HasPrefix(w, "start:")
		})
		if starts && entries[e.Name] == "" {
			t.Errorf("the Procfile's comment has no entry for the browser process %s:\n%s", e.Name, procfileHeader(t, a))
		}
	}
	for name := range entries {
		if !slices.Contains(processes, name) {
			t.Errorf("the Procfile's comment describes the process %s, which the Procfile does not declare: %v", name, processes)
		}
	}
	a = mustDiscover(t, a.Root)
	projects, err := a.ReadAngular(a.WebApps[0].Dir)
	if err != nil {
		t.Fatal(err)
	}
	addressRE := regexp.MustCompile(`http://127\.0\.0\.1:4300[^\s,]*`)
	for i := range projects {
		p := &projects[i]
		entry, ok := entries[p.Name]
		if !ok {
			continue
		}
		address := strings.TrimSuffix(addressRE.FindString(entry), ".")
		want := "http://127.0.0.1:4300"
		if served := strings.Trim(p.ServePath, "/"); served != "" {
			want += "/" + served + "/"
		}
		if address != want {
			t.Errorf("the Procfile's comment gives %s the address %q, want %q, where angular.json serves it (%q):\n%s", p.Name, address, want, p.ServePath, entry)
		}
	}
}

// TestProcfileCommentFollowsTheBrowserApplications holds the comment at the head of the
// Procfile to the browser applications impulse add outlet and impulse remove outlet leave
// in the one-site layout: where it is the tool's it describes each browser process, at the
// address its application is served under, and a comment the author changed is left byte
// for byte with the tool's handed over.
func TestProcfileCommentFollowsTheBrowserApplications(t *testing.T) {
	t.Parallel()

	const did = "Procfile: the comment at its head describes the browser processes: console and portal"
	handRouted := func(t *testing.T, root string) {
		t.Helper()
		rewriteRooted(t, root, "cmd/generate/resourcegenerator/generator.go", "\t\tgeneration.GenerateRouter(),\n", "")
	}
	removed := func(t *testing.T, a *app.App) *Change {
		t.Helper()

		ch, err := RemoveOutlet{Name: "portal"}.Apply(t.Context(), mustDiscover(t, a.Root), &fakeExec{})
		if err != nil {
			t.Fatalf("RemoveOutlet.Apply() error = %v", err)
		}

		return ch
	}
	// moved is the starting application's comment with the console's entry as it reads
	// where the console stays under its own path.
	moved := func(t *testing.T, starting string) string {
		t.Helper()

		if !strings.Contains(starting, consoleStartingComment) {
			t.Fatalf("the starting application's comment has no console entry %q:\n%s", consoleStartingComment, starting)
		}

		return strings.Replace(starting, consoleStartingComment, consoleMovedComment, 1)
	}

	t.Run("impulse add outlet", func(t *testing.T) {
		t.Parallel()

		a, ch := addPortal(t, skeletonSiteApp(t, nil), portalOutlet)
		if diff := cmp.Diff(portalProcfileComment, procfileHeader(t, a)); diff != "" {
			t.Errorf("the Procfile's comment mismatch (-want +got):\n%s", diff)
		}
		wantDid(t, ch, did)
		wantCommentHeldToFiles(t, a)
	})
	t.Run("the same outlet laid in by impulse new", func(t *testing.T) {
		t.Parallel()

		laid := portalOutlet
		laid.Fresh = true
		a, ch := addPortal(t, skeletonSiteApp(t, nil), laid)
		if diff := cmp.Diff(portalProcfileComment, procfileHeader(t, a)); diff != "" {
			t.Errorf("the Procfile's comment mismatch (-want +got):\n%s", diff)
		}
		wantDid(t, ch, did)
		for _, d := range ch.Did {
			if strings.Contains(d, "rewritten as text") && strings.Contains(d, "Procfile:") {
				t.Errorf("a line says the Procfile was rewritten as text: %s", d)
			}
		}
		for _, line := range ch.ToRead {
			if strings.Contains(line, "rewritten as text") && strings.Contains(line, "Procfile") {
				t.Errorf("a line to read says the Procfile was rewritten as text: %s", line)
			}
		}
		wantCommentHeldToFiles(t, a)
	})
	t.Run("under a hand-written router", func(t *testing.T) {
		t.Parallel()

		a, ch := addPortal(t, skeletonSiteApp(t, handRouted), portalOutlet)
		header := procfileHeader(t, a)
		atRoot := strings.Replace(consoleComment, "http://127.0.0.1:4300/console/.", "http://127.0.0.1:4300.", 1)
		if !strings.Contains(header, atRoot+portalComment) {
			t.Errorf("the Procfile's comment lacks the console at the root and the portal under its path:\n%s", header)
		}
		wantDid(t, ch, did)
		wantCommentHeldToFiles(t, a)
	})
	t.Run("a second outlet after the first", func(t *testing.T) {
		t.Parallel()

		a, _ := addPortal(t, skeletonSiteApp(t, nil), portalOutlet)
		a, ch := addPortal(t, mustDiscover(t, a.Root), Outlet{Name: "partners", Prefix: "partners/api", Sessions: true, Auth: "staff"})
		partners := "# partners:  waits for the server, then ng serve with its API proxied to it. Browse\n" +
			"#            http://127.0.0.1:4300/partners/, which the console's dev server forwards to it.\n"
		// The first is the default outlet's, and the others follow in the order the
		// workspace's projects are read, by name.
		if header := procfileHeader(t, a); !strings.Contains(header, consoleComment+partners+portalComment) {
			t.Errorf("the Procfile's comment lacks the three entries in the workspace's order:\n%s", header)
		}
		wantDid(t, ch, "Procfile: the comment at its head describes the browser processes: console, partners, and portal")
		wantCommentHeldToFiles(t, a)
	})
	t.Run("impulse remove outlet after it", func(t *testing.T) {
		t.Parallel()

		a := skeletonSiteApp(t, nil)
		starting := procfileHeader(t, a)
		a, _ = addPortal(t, a, portalOutlet)
		ch := removed(t, a)
		if diff := cmp.Diff(moved(t, starting), procfileHeader(t, a)); diff != "" {
			t.Errorf("the Procfile's comment mismatch (-want +got):\n%s", diff)
		}
		wantDid(t, ch, "Procfile: removed the portal process", "Procfile: the comment at its head describes the browser processes: console")
		wantCommentHeldToFiles(t, a)
	})
	t.Run("impulse remove outlet after it, under a hand-written router", func(t *testing.T) {
		t.Parallel()

		a := skeletonSiteApp(t, handRouted)
		starting := procfileHeader(t, a)
		a, _ = addPortal(t, a, portalOutlet)
		ch := removed(t, a)
		if diff := cmp.Diff(starting, procfileHeader(t, a)); diff != "" {
			t.Errorf("the Procfile's comment is not the starting one again (-want +got):\n%s", diff)
		}
		wantDid(t, ch, "Procfile: removed the portal process", "Procfile: the comment at its head describes the browser processes: console")
		wantCommentHeldToFiles(t, a)
	})
	t.Run("a comment the author changed", func(t *testing.T) {
		t.Parallel()

		a := skeletonSiteApp(t, func(t *testing.T, root string) {
			t.Helper()
			rewriteRooted(t, root, "Procfile", "# server:    waits for both emulators", "# server:    our server waits for both emulators")
		})
		before := procfileHeader(t, a)
		a, ch := addPortal(t, a, portalOutlet)
		if got := procfileHeader(t, a); got != before {
			t.Errorf("the author's comment was rewritten:\n%s", got)
		}
		if !slices.ContainsFunc(ch.Handed, func(h Handed) bool {
			return h.File == "Procfile" && strings.HasPrefix(h.What, "the comment at its head is not the one impulse writes for the browser applications the workspace had") && strings.Contains(h.Text, "# portal:")
		}) {
			t.Errorf("the handed edits = %+v, want the tool's comment handed over", ch.Handed)
		}
		// The comment's line that names the console's old API is still listed for the
		// agent's rename.
		line := strconv.Itoa(lineOf(t, a, "Procfile", "with /api proxied to it"))
		if !slices.ContainsFunc(ch.Handed, func(h Handed) bool {
			return h.File == "." && slices.ContainsFunc(strings.Split(h.Text, "\n"), func(l string) bool {
				places, ok := strings.CutPrefix(l, "Procfile: lines ")

				return ok && slices.Contains(strings.Split(places, ", "), line)
			})
		}) {
			t.Errorf("the rename's hand-off does not list the comment's line %s that names /api: %+v", line, ch.Handed)
		}
	})
	t.Run("an application of an earlier release", func(t *testing.T) {
		t.Parallel()

		// An earlier release left the starting comment, its API renamed, after an outlet.
		a := skeletonSiteApp(t, nil)
		starting := procfileHeader(t, a)
		a, _ = addPortal(t, a, portalOutlet)
		procfile := read(t, a, "Procfile")
		earlier := strings.Replace(starting, "with /api proxied to it", "with /console/api proxied to it", 1)
		if err := os.WriteFile(a.Abs("Procfile"), []byte(earlier+procfile[procfileHeaderEnd(procfile):]), 0o644); err != nil {
			t.Fatal(err)
		}
		ch := removed(t, a)
		if diff := cmp.Diff(moved(t, starting), procfileHeader(t, a)); diff != "" {
			t.Errorf("the Procfile's comment mismatch (-want +got):\n%s", diff)
		}
		wantDid(t, ch, "Procfile: the comment at its head describes the browser processes: console")
		wantCommentHeldToFiles(t, a)
	})
}
