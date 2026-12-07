package transition

import (
	"strings"
	"testing"
)

// consoleDistLevel is a site level as the base writes its bundle variable, with a name that holds
// the bundle's name inside a longer one and a comment that spells the old name.
const consoleDistLevel = "package config\n\n// siteEnv reads the site's variables; ConsoleDist is the bundle.\ntype siteEnv struct {\n\tConsoleDist string `env:\"APP_CONSOLE_DIST,default=web/dist/console\"`\n\tConsoleDistance int\n}\n\nfunc (c *SiteConfiguration) ConsoleDist() string {\n\treturn c.env.ConsoleDist\n}\n"

func TestSiteDistBySyntax(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		level       string
		want        string
		wantHanded  int
		wantSkipped string
	}{
		{
			name:       "the base's field: renamed with its uses, the longer name and the comment left, the comment handed",
			level:      consoleDistLevel,
			want:       "package config\n\n// siteEnv reads the site's variables; ConsoleDist is the bundle.\ntype siteEnv struct {\n\tDist            string `env:\"APP_DIST,required\"`\n\tConsoleDistance int\n}\n\nfunc (c *SiteConfiguration) Dist() string {\n\treturn c.env.Dist\n}\n",
			wantHanded: 1,
		},
		{
			name:        "a field whose default the author changed: nothing renamed, and listed",
			level:       strings.Replace(consoleDistLevel, "default=web/dist/console", "default=build/console", 1),
			want:        strings.Replace(consoleDistLevel, "default=web/dist/console", "default=build/console", 1),
			wantSkipped: "no field reads APP_CONSOLE_DIST with the default web/dist/console, so the bundle's variable was left as it is; make SiteConfiguration read the bundle from APP_DIST, required per site process, and name the field and its accessor Dist",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := beacon(t, map[string]string{"pkg/config/site.go": tt.level})
			var ch Change
			Site{}.siteDist(a, &ch)
			if got := read(t, a, "pkg/config/site.go"); got != tt.want {
				t.Errorf("pkg/config/site.go = %q, want %q", got, tt.want)
			}
			if len(ch.Handed) != tt.wantHanded {
				t.Errorf("Handed = %+v, want %d", ch.Handed, tt.wantHanded)
			}
			if tt.wantSkipped != "" && (len(ch.Skipped) != 1 || ch.Skipped[0] != tt.wantSkipped) {
				t.Errorf("Skipped = %q, want %q", ch.Skipped, tt.wantSkipped)
			}
		})
	}
}

// TestUnionPastAComment holds the union to the code's call of the router's Collection(): a
// comment that names it ahead of the statement is not taken for it.
func TestUnionPastAComment(t *testing.T) {
	t.Parallel()

	const data = "package config\n\nimport (\n\t\"context\"\n\n\t\"example.com/acme/beacon/apps/console/pkg/router\"\n)\n\n// NewDataConfiguration hands the auths router.Collection().\nfunc NewDataConfiguration(ctx context.Context) (*DataConfiguration, error) {\n\t// Each auth takes router.Collection() for its engine.\n\tstaffAuth, err := staff.New(ctx, router.Collection())\n\tif err != nil {\n\t\treturn nil, err\n\t}\n\n\treturn &DataConfiguration{staff: staffAuth, collection: router.Collection()}, nil\n}\n"
	a := beacon(t, map[string]string{"pkg/config/data.go": data})
	var ch Change
	if err := (Site{}).union(a, "example.com/acme/beacon", "console", &ch); err != nil {
		t.Fatalf("union() error = %v", err)
	}
	got := read(t, a, "pkg/config/data.go")
	for _, want := range []string{
		"consolerouter \"example.com/acme/beacon/apps/console/pkg/router\"",
		"\t// Each auth takes router.Collection() for its engine.\n\tcollection, err := Collection()\n\tif err != nil {\n\t\treturn nil, err\n\t}\n\n\tstaffAuth, err := staff.New(ctx, collection)\n",
		"collection: collection}",
		"access.UnionCollection(consolerouter.Collection())",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("pkg/config/data.go lacks %q:\n%s", want, got)
		}
	}
}
