package transition

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/authpkg"
	"github.com/impulseframework/impulse/cmd/impulse/internal/lines"
)

// TestEnvTemplateWholeNames holds the edits of the environment template to the variables a
// line assigns or offers, read whole: a longer name that ends in the variable's letters does
// not name it, and a sentence that mentions a bundle variable is not followed.
func TestEnvTemplateWholeNames(t *testing.T) {
	t.Parallel()

	template := skeletonFile(t, baseEnvTemplate)
	const longer = "# A variable of another application, whose name ends in the letters of ours.\n"
	tests := []struct {
		name string
		// extra is written at the end of the skeleton's template.
		extra string
		edit  func(t *testing.T, a *app.App, ch *Change)
		// want is a line the template holds after the edit.
		want string
	}{
		{
			name:  "the first administrator's variable beside a longer name",
			extra: longer + "export MYAPP_PARTNERS_ADMINISTRATOR=first@other.example\n",
			edit: func(t *testing.T, a *app.App, ch *Change) {
				t.Helper()
				if err := (Auth{Name: "partners"}).administratorEnv(a, &authSource{AuthDir: "pkg/auth"}, ch); err != nil {
					t.Fatal(err)
				}
			},
			want: "\n# export APP_PARTNERS_ADMINISTRATOR=\n",
		},
		{
			name:  "a site's address beside a longer name",
			extra: longer + "export MYAPP_PUBLIC_URL_PORTAL=http://127.0.0.1:4400\n",
			edit: func(t *testing.T, a *app.App, ch *Change) {
				t.Helper()
				if err := (&siteAddresses{}).setInTemplate(a, []string{"portal"}, ch); err != nil {
					t.Fatal(err)
				}
			},
			want: "\n# export APP_PUBLIC_URL_PORTAL=\n",
		},
		{
			name:  "an outlet's bundle directory beside a longer name",
			extra: longer + "# export MYAPP_PORTAL_DIST=web/dist/other\n",
			edit: func(t *testing.T, a *app.App, ch *Change) {
				t.Helper()
				if err := (Outlet{Name: "portal"}).documentDist(a, "web/dist/portal", ch); err != nil {
					t.Fatal(err)
				}
			},
			want: "\n# export APP_CONSOLE_DIST=web/dist/console\n# export APP_PORTAL_DIST=web/dist/portal\n",
		},
		{
			name:  "an outlet's bundle directory after a sentence that mentions the console's",
			extra: "# The console's bundle is read from APP_CONSOLE_DIST=web/dist/console when it is set.\n",
			edit: func(t *testing.T, a *app.App, ch *Change) {
				t.Helper()
				if err := (Outlet{Name: "portal"}).documentDist(a, "web/dist/portal", ch); err != nil {
					t.Fatal(err)
				}
			},
			want: "\n# export APP_CONSOLE_DIST=web/dist/console\n# export APP_PORTAL_DIST=web/dist/portal\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := beacon(t, map[string]string{baseEnvTemplate: template + tt.extra})
			var ch Change
			tt.edit(t, a, &ch)
			if got := read(t, a, baseEnvTemplate); !strings.Contains(got, tt.want) {
				t.Errorf("%s does not hold %q:\n%s", baseEnvTemplate, tt.want, got)
			}
		})
	}
}

// namesNoPerson holds a development template to naming nobody to sign in as: no line
// assigns or offers a variable whose name ends in _USERNAME or _ROLES. In a development
// build a provider's button opens the development sign-in page, and a script or a test
// names the person in the address, so nothing reads such a variable.
func namesNoPerson(t *testing.T, env string) {
	t.Helper()

	for _, l := range lines.ReadEnv(env).Lines() {
		if l.Kind != lines.Assigned && l.Kind != lines.Offered {
			continue
		}
		if strings.HasSuffix(l.Name, "_USERNAME") || strings.HasSuffix(l.Name, "_ROLES") {
			t.Errorf("the development template names %s, which nothing reads: %q", l.Name, l.Text)
		}
	}
}

// TestEnvTemplateLastLine holds the template's PORT read and moved where it is the file's
// last line and has no line end.
func TestEnvTemplateLastLine(t *testing.T) {
	t.Parallel()

	template, _, found := strings.Cut(skeletonFile(t, baseEnvTemplate), "export PORT=8090\n")
	if !found {
		t.Fatalf("the skeleton's %s does not export PORT=8090", baseEnvTemplate)
	}
	template += "# export APP_CONSOLE_DIST=web/dist/console\nexport PORT=8090"
	a := beacon(t, map[string]string{baseEnvTemplate: template})
	if got := (Site{}).templatePort(a); got != 8090 {
		t.Errorf("templatePort() = %d, want 8090", got)
	}
	var ch Change
	Site{}.promoteEnvTemplate(a, &ch)
	want := strings.Replace(template, "# --- site: the served site ---\n", "# --- site: one served site; per process, set by the Procfile ---\n", 1)
	want = strings.Replace(want, "# export APP_CONSOLE_DIST=web/dist/console\nexport PORT=8090", "# export APP_DIST=\n# PORT and APP_DIST differ per site, so the Procfile sets them per process.\n# export PORT=\n", 1)
	if diff := cmp.Diff(want, read(t, a, baseEnvTemplate)); diff != "" {
		t.Errorf("%s mismatch (-want +got):\n%s", baseEnvTemplate, diff)
	}
	if want := []string{".envrc.template: PORT and APP_DIST are per site now, set by the Procfile per process"}; !cmp.Equal(want, ch.Did) {
		t.Errorf("Did = %q, want %q", ch.Did, want)
	}
}

// TestEnvTemplateRows holds edits of the skeleton's template line by line: the first
// administrator's block taken out whole, and left where the template names the variable
// another way; the first site's address marked once; an organization named only in the
// placeholder's place.
func TestEnvTemplateRows(t *testing.T) {
	t.Parallel()

	template := skeletonFile(t, baseEnvTemplate)
	from := strings.Index(template, "# APP_STAFF_ADMINISTRATOR is the email address")
	to := strings.Index(template, "# export APP_STAFF_ADMINISTRATOR=\n") + len("# export APP_STAFF_ADMINISTRATOR=\n")
	if from < 0 || to < from {
		t.Fatalf("the skeleton's %s holds no block of the staff auth's first administrator", baseEnvTemplate)
	}
	withoutAdministrator := template[:from] + template[to:]
	marked := strings.Replace(template, "export APP_PUBLIC_URL=", "# The console site's dev server; the Procfile hands each other site its own.\nexport APP_PUBLIC_URL=", 1)
	const notAsTheBase = "export APP_STAFF_ADMINISTRATOR=first@depot.example\n"
	tests := []struct {
		name        string
		template    string
		edit        func(t *testing.T, a *app.App, ch *Change)
		want        string
		wantDid     []string
		wantSkipped []string
	}{
		{
			name:     "the first administrator's block taken out",
			template: template,
			edit: func(t *testing.T, a *app.App, ch *Change) {
				t.Helper()
				if removed, err := withoutAdministratorEnv(a, "APP_STAFF_ADMINISTRATOR", ch); err != nil || !removed {
					t.Fatalf("withoutAdministratorEnv() = %v, %v, want the block removed", removed, err)
				}
			},
			want: withoutAdministrator,
		},
		{
			name:     "the first administrator named another way is left",
			template: withoutAdministrator + notAsTheBase,
			edit: func(t *testing.T, a *app.App, ch *Change) {
				t.Helper()
				if removed, err := withoutAdministratorEnv(a, "APP_STAFF_ADMINISTRATOR", ch); err != nil || removed {
					t.Fatalf("withoutAdministratorEnv() = %v, %v, want nothing removed", removed, err)
				}
			},
			want:        withoutAdministrator + notAsTheBase,
			wantSkipped: []string{".envrc.template: it names APP_STAFF_ADMINISTRATOR, which nothing reads now, and not as the base writes it, so it was left as it is; take the variable out"},
		},
		{
			name:     "the first site's address marked",
			template: template,
			edit: func(t *testing.T, a *app.App, ch *Change) {
				t.Helper()
				Site{}.markFirstSiteAddress(a, &app.Site{Name: "console"}, 4300, ch)
			},
			want:    marked,
			wantDid: []string{".envrc.template: APP_PUBLIC_URL is marked as the console site's dev server, since the Procfile hands each other site its own"},
		},
		{
			name:     "the first site's address marked already",
			template: marked,
			edit: func(t *testing.T, a *app.App, ch *Change) {
				t.Helper()
				Site{}.markFirstSiteAddress(a, &app.Site{Name: "console"}, 4300, ch)
			},
			want: marked,
		},
		{
			name:     "no placeholder of the organization to name",
			template: template,
			edit: func(t *testing.T, a *app.App, ch *Change) {
				t.Helper()
				d := &DirectoryStart{Auth: "staff", Organization: "fleet.example"}
				env := lines.ReadEnv(read(t, a, baseEnvTemplate))
				d.nameOrganization(a, env, &authpkg.Method{Kind: app.MethodGoogle, Name: "google"}, ch)
				if got := env.String(); got != template {
					t.Errorf("nameOrganization() changed the template:\n%s", cmp.Diff(template, got))
				}
			},
			want:        template,
			wantSkipped: []string{".envrc.template: the google method's organization setting was not found as the tool writes it, so fleet.example is not named there; set it by hand"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := beacon(t, map[string]string{baseEnvTemplate: tt.template})
			var ch Change
			tt.edit(t, a, &ch)
			if diff := cmp.Diff(tt.want, read(t, a, baseEnvTemplate)); diff != "" {
				t.Errorf("%s mismatch (-want +got):\n%s", baseEnvTemplate, diff)
			}
			if !cmp.Equal(tt.wantDid, ch.Did) || !cmp.Equal(tt.wantSkipped, ch.Skipped) {
				t.Errorf("Did = %q, Skipped = %q, want %q, %q", ch.Did, ch.Skipped, tt.wantDid, tt.wantSkipped)
			}
		})
	}
}
