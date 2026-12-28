package postgres

import (
	"strings"
	"testing"

	"github.com/impulseframework/impulse/session/sessionstorage/internal/drivertest"
	"github.com/jackc/pgx/v5"
)

// TestAuth_AddressLookupsUseTheUniqueIndex proves that a lookup by address can use the
// address's unique index, on both store shapes: PostgreSQL uses an index only for a
// comparison under the index's own collation, and every lookup compares the column under
// the collation addressFold gives it. Sequential scans are switched off for the plan, so
// the planner takes the index wherever it can, and a plan that still reads the whole
// table shows that it cannot.
func TestAuth_AddressLookupsUseTheUniqueIndex(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name   string
		schema drivertest.AuthSchema
	}{
		{name: "a store with an address column", schema: drivertest.Auth},
		{name: "a store whose usernames are the addresses", schema: drivertest.AuthUsernameIsEmail},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()

			db, err := prepareDatabase(ctx, t, authSources(tt.schema)...)
			if err != nil {
				t.Fatalf("prepareDatabase() error = %v", err)
			}
			tx, err := db.Begin(ctx)
			if err != nil {
				t.Fatalf("Begin() error = %v", err)
			}
			// Rolled back on every path: the transaction only reads a plan.
			defer func() { _ = tx.Rollback(ctx) }()
			if _, err := tx.Exec(ctx, "SET LOCAL enable_seqscan = off"); err != nil {
				t.Fatalf("SET LOCAL enable_seqscan error = %v", err)
			}

			// A literal in place of the parameter: the comparison's collation is the same.
			rows, err := tx.Query(ctx, `EXPLAIN (COSTS OFF) SELECT "Id" FROM "SessionUsers" WHERE "NormalizedEmail" = `+addressFold("'kim@lakeside.edu'"))
			if err != nil {
				t.Fatalf("EXPLAIN error = %v", err)
			}
			lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				t.Fatalf("pgx.CollectRows() error = %v", err)
			}
			if plan := strings.Join(lines, "\n"); !strings.Contains(plan, "SessionUsers_NormalizedEmail_idx") {
				t.Errorf("a lookup by address does not use the index SessionUsers_NormalizedEmail_idx; the plan:\n%s", plan)
			}
		})
	}
}

// TestAuth_MailLinksByAddressUseTheirIndex proves that the read of one address's live
// links of a kind can use the mail links table's index by address and kind: the
// driver's own statement, with literals in place of its three parameters, under
// sequential scans switched off. A column, or a comparison, under another collation
// than the index's leaves the index unused, as for the users table.
func TestAuth_MailLinksByAddressUseTheirIndex(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	db, err := prepareDatabase(ctx, t, authSources(drivertest.Auth)...)
	if err != nil {
		t.Fatalf("prepareDatabase() error = %v", err)
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatalf("Begin() error = %v", err)
	}
	// Rolled back on every path: the transaction only reads a plan.
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SET LOCAL enable_seqscan = off"); err != nil {
		t.Fatalf("SET LOCAL enable_seqscan error = %v", err)
	}

	query := strings.NewReplacer("$1", "'Dana@Example.COM'", "$2", "'invitation'", "$3", "now()").Replace(NewSessionStorageDriver(db.Pool).liveMailLinksByEmailQuery())
	rows, err := tx.Query(ctx, "EXPLAIN (COSTS OFF) "+query)
	if err != nil {
		t.Fatalf("EXPLAIN error = %v", err)
	}
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("pgx.CollectRows() error = %v", err)
	}
	if plan := strings.Join(lines, "\n"); !strings.Contains(plan, "SessionMailLinks_NormalizedEmail_idx") {
		t.Errorf("the read of an address's links does not use the index SessionMailLinks_NormalizedEmail_idx; the plan:\n%s", plan)
	}
}
