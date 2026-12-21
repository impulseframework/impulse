package transition

import (
	"slices"
	"strings"
	"testing"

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

		// impulse new renames the console's API in the comment itself, so the comment is
		// the tool's in that form too.
		laid := portalOutlet
		laid.Fresh = true
		a, _ := addPortal(t, skeletonSiteApp(t, nil), laid)
		if header := procfileHeader(t, a); !strings.Contains(header, "with /console/api proxied to it") {
			t.Fatalf("the Procfile's comment does not name the console's API where impulse new moved it:\n%s", header)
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
