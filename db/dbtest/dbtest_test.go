package dbtest_test

import (
	"slices"
	"strings"
	"testing"

	"cloud.google.com/go/spanner"

	"github.com/impulseframework/impulse/db/dbtest"
)

func TestMain(m *testing.M) {
	dbtest.Main(m, "1.5.56")
}

// TestPrepare_givesEachTestItsOwnMigratedDatabase holds Prepare to a database of the
// test's own on the emulator Main started, migrated with the sources named: two tests
// each write the same row, and neither sees the other's.
func TestPrepare_givesEachTestItsOwnMigratedDatabase(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"first", "second"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			ctx := t.Context()
			db, err := dbtest.Prepare(ctx, t, "file://testdata/migrations")
			if err != nil {
				t.Fatalf("Prepare() error = %v", err)
			}
			ddl, err := db.DDL(ctx)
			if err != nil {
				t.Fatalf("DDL() error = %v", err)
			}
			if !slices.ContainsFunc(ddl, func(statement string) bool { return strings.Contains(statement, "CREATE TABLE Tasks") }) {
				t.Fatalf("the database was not migrated with the sources named: %q", ddl)
			}
			if _, err := db.Apply(ctx, []*spanner.Mutation{spanner.Insert("Tasks", []string{"TaskId", "Title"}, []any{"one", name})}); err != nil {
				t.Fatalf("Apply() error = %v: the row is the test's own, in a database of its own", err)
			}
			var title string
			if err := db.Single().Query(ctx, spanner.NewStatement("SELECT Title FROM Tasks WHERE TaskId = 'one'")).Do(func(r *spanner.Row) error {
				return r.Column(0, &title)
			}); err != nil {
				t.Fatalf("Query() error = %v", err)
			}
			if title != name {
				t.Errorf("the row reads %q, want %q, the test's own", title, name)
			}
		})
	}
}
