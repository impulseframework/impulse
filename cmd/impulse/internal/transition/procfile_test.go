package transition

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton"
)

// candidateFile reads one file of a skeleton candidate.
func candidateFile(t *testing.T, candidate, rel string) string {
	t.Helper()

	sub, err := skeleton.FS(candidate)
	if err != nil {
		t.Fatal(err)
	}
	data, err := fs.ReadFile(sub, rel)
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

// TestProcfileEdits holds the three edits of the Procfile by its processes and their
// commands' words: an outlet's process copied from the console's, a removed outlet's
// process taken out, and a removed site's two processes taken out; a script or a process
// whose name only begins as the one meant is left as it is.
func TestProcfileEdits(t *testing.T) {
	t.Parallel()

	base := skeletonFile(t, "Procfile")
	console, _, found := strings.Cut(base[strings.Index(base, "\nconsole:")+1:], "\n")
	if !found {
		t.Fatal("the skeleton's Procfile has no console process")
	}
	portal := "portal:" + strings.Replace(strings.TrimPrefix(console, "console:"), "bun run start:console", "bun run start:portal", 1)
	admin := "portalAdmin:" + strings.Replace(strings.TrimPrefix(console, "console:"), "bun run start:console", "bun run start:portalAdmin", 1)
	both := strings.Replace(base, "bun run start:console'", "bun run start:console-admin && bun run start:console'", 1)
	sites := candidateFile(t, "sites", "Procfile")
	var sitesWithoutPortal []string
	for line := range strings.Lines(sites) {
		if !strings.HasPrefix(line, "portal:") && !strings.HasPrefix(line, "portal-web:") {
			sitesWithoutPortal = append(sitesWithoutPortal, line)
		}
	}
	tests := []struct {
		name     string
		procfile string
		edit     func(ch *Change, a *app.App)
		want     string
		wantDid  []string
	}{
		{
			name:     "an outlet's process copied from the console's, in the skeleton's Procfile",
			procfile: base,
			edit: func(ch *Change, a *app.App) {
				Outlet{Name: "portal"}.registerProcess(a, "console", ch)
			},
			want:    base + portal + "\n",
			wantDid: []string{"Procfile: added the portal process, a copy of console running start:portal"},
		},
		{
			name:     "an outlet's process copied from a console that also runs a script whose name begins the same",
			procfile: both,
			edit: func(ch *Change, a *app.App) {
				Outlet{Name: "portal"}.registerProcess(a, "console", ch)
			},
			want:    both + "portal:" + strings.Replace(strings.TrimPrefix(console, "console:"), "bun run start:console'", "bun run start:console-admin && bun run start:portal'", 1) + "\n",
			wantDid: []string{"Procfile: added the portal process, a copy of console running start:portal"},
		},
		{
			name:     "a removed outlet's process taken out, and not the process of an outlet whose name begins the same",
			procfile: base + portal + "\n" + admin + "\n",
			edit: func(ch *Change, a *app.App) {
				RemoveOutlet{Name: "portal"}.unregisterProcess(a, "portal", ch)
			},
			want:    base + admin + "\n",
			wantDid: []string{"Procfile: removed the portal process; the comments that describe it are still there"},
		},
		{
			name:     "a removed site's server and browser processes taken out, in the sites skeleton's Procfile",
			procfile: sites,
			edit: func(ch *Change, a *app.App) {
				RemoveSite{Name: "portal"}.removeProcesses(a, "apps/portal", ch)
			},
			want:    strings.Join(sitesWithoutPortal, ""),
			wantDid: []string{"Procfile: removed the portal and portal-web process(es); the comments that describe them are still there"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := beacon(t, map[string]string{"Procfile": tt.procfile})
			var ch Change
			tt.edit(&ch, a)
			if diff := cmp.Diff(tt.want, read(t, a, "Procfile")); diff != "" {
				t.Errorf("Procfile mismatch (-want +got):\n%s", diff)
			}
			if !cmp.Equal(tt.wantDid, ch.Did) || len(ch.Skipped) > 0 {
				t.Errorf("Did = %q, Skipped = %q, want Did %q", ch.Did, ch.Skipped, tt.wantDid)
			}
		})
	}
}
