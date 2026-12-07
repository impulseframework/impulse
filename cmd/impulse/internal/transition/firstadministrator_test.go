package transition

import (
	"os"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse/app"
)

// rewriteOnce replaces one text of an application's file, which must hold it once.
func rewriteOnce(t *testing.T, a *app.App, rel, old, replacement string) {
	t.Helper()

	text := read(t, a, rel)
	if strings.Count(text, old) != 1 {
		t.Fatalf("%s holds %q %d times, want once", rel, old, strings.Count(text, old))
	}
	if err := os.WriteFile(a.Abs(rel), []byte(strings.Replace(text, old, replacement, 1)), 0o644); err != nil {
		t.Fatalf("os.WriteFile() error = %v", err)
	}
}

// once holds a change to saying a line once, among its did lines or its skipped lines.
func once(t *testing.T, lines []string, want string) {
	t.Helper()

	count := 0
	for _, line := range lines {
		if line == want {
			count++
		}
	}
	if count != 1 {
		t.Errorf("the change says %q %d times, want once; it says:\n%s", want, count, strings.Join(lines, "\n"))
	}
}

// leftStart applies a Directory roles start to a new base somebody edited first, and
// returns the application, the change, and what the files that hold the first
// administrator held before the start ran.
func leftStart(t *testing.T, edit func(t *testing.T, a *app.App)) (a *app.App, ch *Change, before map[string]string) {
	t.Helper()

	before = map[string]string{}
	start := directoryRolesStart(app.MethodGoogle, "fleet.example")
	a, ch = startedOver(t, &start, func(a *app.App) {
		edit(t, a)
		for _, rel := range []string{deployFile, migrateCommandFile, baseDataLevel, baseEnvTemplate} {
			if exists(a, rel) {
				before[rel] = read(t, a, rel)
			}
		}
	}, "send_staff_user_password_reset_link", "assign_staff_role", "remove_staff_role", "invite_staff_user", "withdraw_staff_invitation")

	return a, ch, before
}

// TestDirectoryStart_Apply_administratorLeft holds the all or nothing of what a start
// whose directory gives every role takes out: where pkg/deploy's Command or the data
// level is not as the base writes it, none of what invites a first administrator is taken
// out of either, and the change says which file stopped it and what to take out by hand.
func TestDirectoryStart_Apply_administratorLeft(t *testing.T) {
	t.Parallel()

	const handStep = ", so what invites a first administrator was left as it is. The staff auth invites nobody, since its directory gives every role, the Super Administrator's included, and the application does not compile while its deployment invites one: take the staff auth's Administrator out of the Auths of pkg/deploy's Command, and the APP_STAFF_ADMINISTRATOR setting and its accessor out of the data level"
	tests := []struct {
		name    string
		edit    func(t *testing.T, a *app.App)
		wantWhy string
	}{
		{
			name: "the command's Auths name the auth some other way",
			edit: func(t *testing.T, a *app.App) {
				t.Helper()
				rewriteOnce(t, a, deployFile, "\t\t\t\tName: staff.Name,\n", "\t\t\t\tName: \"staff\",\n")
			},
			wantWhy: "pkg/deploy/deploy.go is not as the base writes it (its Command names no auth staff.Name in its Auths)",
		},
		{
			name: "the deployment package declares no command",
			edit: func(t *testing.T, a *app.App) {
				t.Helper()
				rewriteOnce(t, a, deployFile, "\treturn &deployment.Command[*config.DataConfiguration]{\n", "\treturn &command{\n")
			},
			wantWhy: "pkg/deploy/deploy.go is not as the base writes it (its Command names no auth staff.Name in its Auths)",
		},
		{
			name: "the deployment package is not there",
			edit: func(t *testing.T, a *app.App) {
				t.Helper()
				if err := os.Remove(a.Abs(deployFile)); err != nil {
					t.Fatalf("os.Remove() error = %v", err)
				}
			},
			wantWhy: "pkg/deploy/deploy.go is not there",
		},
		{
			name: "the data level has no accessor of the name",
			edit: func(t *testing.T, a *app.App) {
				t.Helper()
				rewriteOnce(t, a, baseDataLevel, "func (c *DataConfiguration) StaffAdministrator() string {", "func (c *DataConfiguration) FirstAdministrator() string {")
			},
			wantWhy: "pkg/config/data.go is not as the base writes it (it declares no StaffAdministrator)",
		},
		{
			name: "the data level keeps the address in a field of another name",
			edit: func(t *testing.T, a *app.App) {
				t.Helper()
				rewriteOnce(t, a, baseDataLevel, "\tStaffAdministrator string `env:", "\tFirstAdministrator string `env:")
			},
			wantWhy: "pkg/config/data.go is not as the base writes it (it declares no field StaffAdministrator)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a, ch, before := leftStart(t, tt.edit)

			once(t, ch.Skipped, tt.wantWhy+handStep)
			for _, rel := range []string{deployFile, migrateCommandFile} {
				held, had := before[rel]
				if !had {
					continue
				}
				if got := read(t, a, rel); got != held {
					t.Errorf("%s changed, and what invites a first administrator was to be left as it is (-before +after):\n%s", rel, cmp.Diff(held, got))
				}
			}
			level := read(t, a, baseDataLevel)
			for _, kept := range []string{"Administrator string `env:\"APP_STAFF_ADMINISTRATOR\"`\n", "\treturn c.env.StaffAdministrator\n"} {
				if !strings.Contains(level, kept) {
					t.Errorf("%s lost %q, and what invites a first administrator was to be left as it is", baseDataLevel, kept)
				}
			}
			if template := read(t, a, baseEnvTemplate); !strings.Contains(template, "# export APP_STAFF_ADMINISTRATOR=\n") {
				t.Errorf("%s lost the variable, and what invites a first administrator was to be left as it is", baseEnvTemplate)
			}
			if got := linesWith(ch.Did, "", []string{"what invites a first administrator was taken out"}); len(got) != 0 {
				t.Errorf("the change says it took out what invites a first administrator, and it left it: %q", got)
			}
		})
	}
}

// TestDirectoryStart_Apply_administratorNotTheBases holds what the start does about the
// two files it takes the first administrator out of only where they are the base's: each
// is left as it is where somebody changed it, the change says what to take out of it,
// and the rest is taken out all the same.
func TestDirectoryStart_Apply_administratorNotTheBases(t *testing.T) {
	t.Parallel()

	const taken = "pkg/deploy/deploy.go, pkg/config/data.go"

	t.Run("an environment template that names the variable another way", func(t *testing.T) {
		t.Parallel()

		a, ch, _ := leftStart(t, func(t *testing.T, a *app.App) {
			t.Helper()
			rewriteOnce(t, a, baseEnvTemplate, "# export APP_STAFF_ADMINISTRATOR=\n", "export APP_STAFF_ADMINISTRATOR=first@fleet.example\n")
		})

		if template := read(t, a, baseEnvTemplate); !strings.Contains(template, "export APP_STAFF_ADMINISTRATOR=first@fleet.example\n") {
			t.Errorf("%s lost a variable somebody had set:\n%s", baseEnvTemplate, template)
		}
		once(t, ch.Skipped, ".envrc.template: it names APP_STAFF_ADMINISTRATOR, which nothing reads now, and not as the base writes it, so it was left as it is; take the variable out")
		if got := linesWith(ch.Did, taken+": what invites a first administrator was taken out", nil); len(got) != 1 {
			t.Errorf("the change does not say once that it took the rest out, the template not among the files: %q", ch.Did)
		}
		if got := linesWith(ch.Did, "", []string{"the environment template's variable"}); len(got) != 0 {
			t.Errorf("the change says it took the variable out of the template, which it left: %q", got)
		}
		if strings.Contains(read(t, a, baseDataLevel), "StaffAdministrator") {
			t.Errorf("%s reads the address still", baseDataLevel)
		}
	})
}
