package spanner

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// columnPosition is the ordinal position of a column in its table, the second value of a
// COLUMNS row: the sets add columns to a table the base set made, where Migrations
// declares each table whole, so the position is set aside.
var columnPosition = regexp.MustCompile(`^(COLUMNS: [^|]+ \| )\d+( \| )`)

// comparableCatalog is a database's catalog without the two things the sets and
// Migrations write in another order: the statements the database prints for its schema,
// and the position of a column in its table. Its lines are sorted, so the columns of a
// table are compared whatever their order.
func comparableCatalog(catalog string) string {
	// The statements come first, each over as many lines as it takes, then the views,
	// the columns first.
	if at := strings.Index(catalog, "\n"+catalogReads[0].view+": "); at >= 0 {
		catalog = catalog[at+1:]
	}
	var lines []string
	for _, line := range strings.Split(catalog, "\n") {
		if line == "" {
			continue
		}
		lines = append(lines, columnPosition.ReplaceAllString(line, "${1}_${2}"))
	}
	// Without the position, a table's columns are compared as a set: sorted.
	slices.Sort(lines)

	return strings.Join(lines, "\n")
}

// TestMigrations_declareWhatTheSetsDeclare holds the statements Migrations renders to the
// library's schema sets, for the plain shape and for the shape whose sign-in name is the
// address: a database that takes the base and auth sets (and the test migration of the
// address shape) and a database that takes Migrations written out as migration files answer
// the same rows for every view of the catalog listing, but for the position of a column in
// its table and the statements the database prints, which carry that order.
func TestMigrations_declareWhatTheSetsDeclare(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		usernameIsEmail bool
		sets            []string
	}{
		{name: "the plain shape", sets: []string{baseSet, authSet}},
		{name: "the address shape", usernameIsEmail: true, sets: []string{baseSet, authSet, "file://testdata/auth_test/username_is_email"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()

			dir := t.TempDir()
			for i, m := range Migrations("", "auth", tt.usernameIsEmail) {
				base := filepath.Join(dir, fmt.Sprintf("%06d_%s", i+1, m.Stem))
				if err := os.WriteFile(base+".up.sql", []byte(m.Up), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(base+".down.sql", []byte(m.Down), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			sets := prepareCatalogDatabase(ctx, t, "sets", tt.sets...)
			rendered := prepareCatalogDatabase(ctx, t, "rendered", "file://"+dir)

			if diff := cmp.Diff(comparableCatalog(schemaCatalog(ctx, t, sets)), comparableCatalog(schemaCatalog(ctx, t, rendered))); diff != "" {
				t.Errorf("the rendered migrations declare otherwise than the sets (-sets +rendered):\n%s", diff)
			}
		})
	}
}
