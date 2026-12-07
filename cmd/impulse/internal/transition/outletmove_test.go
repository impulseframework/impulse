package transition

import (
	"strings"
	"testing"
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

// TestReadDistOfAnotherField holds the copy of the console's bundle accessor to the field it
// reads: one that reads a field of another name is not copied, and the line says what to
// write.
func TestReadDistOfAnotherField(t *testing.T) {
	t.Parallel()

	const level = "package config\n\ntype siteEnv struct {\n\tBundle string `env:\"APP_CONSOLE_DIST,default=web/dist/console\"`\n}\n\ntype SiteConfiguration struct {\n\tenv *siteEnv\n}\n\nfunc NewSiteConfiguration() (*SiteConfiguration, error) {\n\tenv := &siteEnv{}\n\n\treturn &SiteConfiguration{env: env}, nil\n}\n\n// ConsoleDist returns the directory the console's built Angular bundle is served from.\nfunc (c *SiteConfiguration) ConsoleDist() string {\n\treturn c.env.Bundle\n}\n"
	a := beacon(t, map[string]string{"pkg/config/site.go": level})
	var ch Change
	if err := (Outlet{Name: "portal"}).readDist(a, "web/dist/portal", &ch); err != nil {
		t.Fatalf("readDist() error = %v", err)
	}
	if got := read(t, a, "pkg/config/site.go"); strings.Contains(got, "PortalDist()") {
		t.Errorf("PortalDist() was written:\n%s", got)
	}
	want := "pkg/config/site.go: ConsoleDist() reads no field named ConsoleDist, so PortalDist() was not written as its copy; return the PortalDist field, the directory the portal's built bundle is served from"
	if !strings.Contains(strings.Join(ch.Skipped, "\n"), want) {
		t.Errorf("Skipped = %q, want it to hold %q", ch.Skipped, want)
	}
}
