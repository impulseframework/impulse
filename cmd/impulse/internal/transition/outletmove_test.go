package transition

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton"
)

// TestMountBrowserAppsOverSeveralLines holds the console's move to its served browser app
// however the call is laid out.
func TestMountBrowserAppsOverSeveralLines(t *testing.T) {
	t.Parallel()

	mv := &consoleMove{mount: "/console", mounted: mentions{}, renamed: mentions{}, left: map[string][]byte{}}
	src := []byte("package app\n\nfunc assets() {\n\tbrowser := resource.NewBrowserApp(\n\t\tdir,\n\t\t\"/\",\n\t)\n\t_ = browser\n}\n")
	got := string(mv.mountBrowserApps("app/assets.go", src))
	if want := "resource.NewBrowserApp(\n\t\tdir,\n\t\t\"/console\",\n\t)"; !strings.Contains(got, want) {
		t.Errorf("mountBrowserApps() = %q, want it to hold %q", got, want)
	}
}

// TestReadDistWritesTheAccessor holds the outlet's bundle accessor to the text the
// command writes itself, after the configuration's last method, reading the field of the
// environment struct the configuration holds: whatever the console's accessor reads or
// says, with the receiver the configuration's first method names. A configuration that
// holds no field of the environment struct gets no accessor, and the skipped line says
// so.
func TestReadDistWritesTheAccessor(t *testing.T) {
	t.Parallel()

	const (
		header = "package config\n\ntype siteEnv struct {\n\tPort string `env:\"PORT\"`\n}\n\n"
		build  = "func NewSiteConfiguration() (*SiteConfiguration, error) {\n\tenv := &siteEnv{}\n\n\treturn &SiteConfiguration{settings: env}, nil\n}\n\n"
		// console is a console accessor the author rewrote: another body, another comment.
		console  = "// ConsoleDist names the bundle the console ships.\nfunc (c *SiteConfiguration) ConsoleDist() string {\n\treturn \"web/dist/\" + \"console\"\n}\n"
		accessor = "\n// PortalDist returns the directory the portal's built Angular bundle is served from.\nfunc (c *SiteConfiguration) PortalDist() string {\n\treturn c.settings.PortalDist\n}\n"
		left     = "pkg/config/site.go: SiteConfiguration holds no field of the environment struct, so PortalDist() is not declared; return the directory read from APP_PORTAL_DIST, which the app's Configurer asks for"
	)
	tests := []struct {
		name        string
		level       string
		want        string
		wantSkipped []string
	}{
		{
			name:  "a console accessor the author rewrote: the accessor is the command's own",
			level: header + "type SiteConfiguration struct {\n\tsettings *siteEnv\n}\n\n" + build + console,
			want:  "type SiteConfiguration struct {\n\tsettings *siteEnv\n}\n\n" + build + console + accessor,
		},
		{
			name:  "a receiver named otherwise is followed, and a field of the struct's own type is read",
			level: header + "type SiteConfiguration struct {\n\tsettings siteEnv\n}\n\n" + build + "// Addr is the address.\nfunc (s SiteConfiguration) Addr() string {\n\treturn \":\" + s.settings.Port\n}\n",
			want: "// Addr is the address.\nfunc (s SiteConfiguration) Addr() string {\n\treturn \":\" + s.settings.Port\n}\n" +
				"\n// PortalDist returns the directory the portal's built Angular bundle is served from.\nfunc (s *SiteConfiguration) PortalDist() string {\n\treturn s.settings.PortalDist\n}\n",
		},
		{
			name:        "no field of the environment struct: nothing is written",
			level:       header + "type SiteConfiguration struct {\n\tport string\n}\n\n" + build + console,
			wantSkipped: []string{left},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := beacon(t, map[string]string{"pkg/config/site.go": tt.level})
			var ch Change
			if err := (Outlet{Name: "portal"}).readDist(a, "web/dist/portal", &ch); err != nil {
				t.Fatalf("readDist() error = %v", err)
			}
			got := read(t, a, "pkg/config/site.go")
			if tt.wantSkipped != nil {
				if strings.Contains(got, "PortalDist()") {
					t.Errorf("PortalDist() was written:\n%s", got)
				}
			} else if !strings.Contains(got, tt.want) {
				t.Errorf("pkg/config/site.go =\n%s\nwant it to hold\n%s", got, tt.want)
			}
			if diff := cmp.Diff(tt.wantSkipped, ch.Skipped); diff != "" {
				t.Errorf("Skipped mismatch (-want +got):\n%s", diff)
			}
			if len(ch.Handed) > 0 || len(ch.ToRead) > 0 {
				t.Errorf("Handed = %q, ToRead = %q, want nothing", ch.Handed, ch.ToRead)
			}
		})
	}
}

// TestReadDistOnTheBaseSkeleton holds the accessor the command writes into the base
// skeleton's site configuration to the outlets sample's for its portal outlet, after the
// console's accessor as the sample has it.
func TestReadDistOnTheBaseSkeleton(t *testing.T) {
	t.Parallel()

	const rel = "pkg/config/site.go"
	a := beacon(t, map[string]string{rel: candidateFile(t, skeleton.Base, rel)})
	var ch Change
	if err := (Outlet{Name: "portal"}).readDist(a, "web/dist/portal", &ch); err != nil {
		t.Fatalf("readDist() error = %v", err)
	}
	sample := candidateFile(t, ReferenceCandidate, rel)
	start := strings.Index(sample, "// ConsoleDist returns")
	end := strings.Index(sample, "// siteConfig holds")
	if start < 0 || end < start {
		t.Fatalf("the outlets sample's %s has no ConsoleDist and PortalDist accessors before siteConfig:\n%s", rel, sample)
	}
	if got := read(t, a, rel); !strings.Contains(got, sample[start:end]) {
		t.Errorf("%s =\n%s\nwant it to hold the sample's accessors\n%s", rel, got, sample[start:end])
	}
	if want := []string{"pkg/config/site.go: siteConfig reads APP_PORTAL_DIST (web/dist/portal by default) and SiteConfiguration answers PortalDist()"}; !cmp.Equal(want, ch.Did) || len(ch.Skipped) > 0 {
		t.Errorf("Did = %q, Skipped = %q, want Did %q", ch.Did, ch.Skipped, want)
	}
}
