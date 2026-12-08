package transition

import (
	"strings"
	"testing"
)

// consoleDistLevel is a site level as the base writes its bundle variable, with a name that holds
// the bundle's name inside a longer one and a comment that spells the old name, which the
// promotion renames as it renames the field.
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
			name:  "the base's field: renamed with its uses and in the comment, the longer name left, nothing handed",
			level: consoleDistLevel,
			want:  "package config\n\n// siteEnv reads the site's variables; Dist is the bundle.\ntype siteEnv struct {\n\tDist            string `env:\"APP_DIST,required\"`\n\tConsoleDistance int\n}\n\nfunc (c *SiteConfiguration) Dist() string {\n\treturn c.env.Dist\n}\n",
		},
		{
			name:  "a comment that holds the name inside a longer word is left",
			level: strings.Replace(consoleDistLevel, "\tConsoleDistance int\n", "\t// ConsoleDistance and consoleDistance are no bundle.\n\tConsoleDistance int\n", 1),
			want:  "package config\n\n// siteEnv reads the site's variables; Dist is the bundle.\ntype siteEnv struct {\n\tDist string `env:\"APP_DIST,required\"`\n\t// ConsoleDistance and consoleDistance are no bundle.\n\tConsoleDistance int\n}\n\nfunc (c *SiteConfiguration) Dist() string {\n\treturn c.env.Dist\n}\n",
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

// TestSitePromotionHandsNothingForTheComments holds the first site's promotion of an
// application as the skeleton writes it to renaming the bundle's old name in the comments too:
// nothing is handed, no Go file of the configuration still says ConsoleDist, and what is left
// is the two lines the promotion lists on such an application (the integration suite, the
// deployment outside the repository).
func TestSitePromotionHandsNothingForTheComments(t *testing.T) {
	t.Parallel()

	a := newBase(t, "staff")
	ch, err := Site{Name: "portal", Existing: "console"}.Apply(t.Context(), a, &fakeExec{})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if len(ch.Handed) != 0 || len(ch.Left) != 0 {
		t.Errorf("Handed = %+v, Left = %q, want none", ch.Handed, ch.Left)
	}
	if len(ch.Skipped) != 2 || !strings.HasPrefix(ch.Skipped[0], "test/integration serves the console site only") || !strings.HasPrefix(ch.Skipped[1], "deployment configuration outside the repository") {
		t.Errorf("Skipped = %q, want the two lines the promotion lists on such an application", ch.Skipped)
	}
	if got := read(t, a, "pkg/config/site.go"); strings.Contains(got, "ConsoleDist") || strings.Contains(got, "consoleDist") || !strings.Contains(got, "// Dist returns the directory the default outlet's built Angular bundle is served from.\n") {
		t.Errorf("pkg/config/site.go still names the old accessor, or its comment was not renamed to the skeleton's words for any site:\n%s", got)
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
