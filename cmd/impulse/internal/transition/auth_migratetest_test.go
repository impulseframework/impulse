package transition

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/impulseframework/impulse/app"
)

// staffBase is the base with its first auth named staff.
func staffBase(t *testing.T) *app.App {
	t.Helper()

	return newBase(t, "staff")
}

// TestAuth_Apply_leavesAMigrateTestNotAsWritten holds impulse add auth to reading the
// migrate command's test on its syntax tree: a test whose declarations are not as the
// command writes them is left as it is, with nothing said of it as written, and the
// change hands the test to the author.
func TestAuth_Apply_leavesAMigrateTestNotAsWritten(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		app  func(t *testing.T) *app.App
		old  string
		new  string
	}{
		{
			name: "the base's test whose roleHeld is a raw string",
			app:  staffBase,
			old:  "\troleHeld        = \"Somebody holds the Super Administrator role in the staff auth: no first administrator invited\\n\"\n",
			new:  "\troleHeld        = `Somebody holds the Super Administrator role in the staff auth: no first administrator invited\n`\n",
		},
		{
			name: "the base's test whose withHolder takes other parameters",
			app:  staffBase,
			old:  "func withHolder(t *testing.T, db *initiator.SpannerDB) {\n",
			new:  "func withHolder(t testing.TB, db *initiator.SpannerDB) {\n",
		},
		{
			name: "the base's test that names the first administrator's address some other way",
			app:  staffBase,
			old:  "\tt.Setenv(staff.AdministratorVariable, administratorAddress)\n",
			new:  "\tt.Setenv(staff.AdministratorVariable, \"ada@lakeside.example\")\n",
		},
		{
			name: "the base's test whose case of a fresh invitation without a mailbox is renamed",
			app:  staffBase,
			old:  "\t\t\tname:     \"a fresh invitation while the environment has no mailbox is refused, and the run says what to give\",\n",
			new:  "\t\t\tname:     \"a fresh invitation with no mailbox is refused\",\n",
		},
		{
			name: "a directory start's test whose case is renamed",
			app:  directoryRoles,
			old:  "apply every schema and data migration and invite nobody: the staff auth's directory gives every role",
			new:  "apply every schema and data migration and invite nobody at all: the staff auth's directory gives every role",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := tt.app(t)
			rewriteOnce(t, a, migrateTest, tt.old, tt.new)
			changed := read(t, a, migrateTest)
			ch := added(t, withDeskOutlet(t, a), &Auth{Name: "partners", Outlet: app.DefaultOutletName})

			if got := read(t, a, migrateTest); got != changed {
				t.Errorf("%s was written, and it is not as the command writes it (-want +got):\n%s", migrateTest, cmp.Diff(changed, got))
			}
			if got := linesWith(ch.Did, migrateTest+":", nil); len(got) != 0 {
				t.Errorf("the change says it changed %s: %q", migrateTest, got)
			}
			once(t, ch.Skipped, partnersTestLeft)
		})
	}
}
