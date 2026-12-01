package spanner

import (
	"context"
	"slices"
	"strings"
	"testing"

	"cloud.google.com/go/spanner"
	"github.com/go-playground/errors/v5"
	"github.com/google/go-cmp/cmp"
	initiator "github.com/impulseframework/impulse/db"
)

// The shipped schema sets, by directory.
const (
	baseSet          = "file://../../../schema/spanner/migrations"
	impersonationSet = "file://../../../schema/spanner/impersonation/migrations"
	authSet          = "file://../../../schema/spanner/auth/migrations"
)

// TestSchemaSetsDown proves each schema set's down file takes away what its up file made
// and nothing else: the base set leaves the runner's table alone, and the impersonation
// and auth sets leave the schema the sets under them made.
func TestSchemaSetsDown(t *testing.T) {
	t.Parallel()

	t.Run("the base set", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()

		db := prepareCatalogDatabase(ctx, t, "down", baseSet)
		if err := db.MigrateDown(baseSet); err != nil {
			t.Fatalf("db.MigrateDown() error = %v", err)
		}

		for _, line := range strings.Split(schemaCatalog(ctx, t, db), "\n") {
			view, row, ok := strings.Cut(line, ": ")
			if !ok || (view != "TABLES" && view != "INDEXES") {
				continue
			}
			if table, _, _ := strings.Cut(row, " | "); table != schemaMigrationsTable {
				t.Errorf("after the base set's down file the database holds %s", line)
			}
		}
	})

	tests := []struct {
		name string
		up   []string
		down string
		want []string
	}{
		{
			name: "the impersonation set",
			up:   []string{baseSet, impersonationSet},
			down: impersonationSet,
			want: []string{baseSet},
		},
		{
			name: "the auth set",
			up:   []string{baseSet, impersonationSet, authSet},
			down: authSet,
			want: []string{baseSet, impersonationSet},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()

			db := prepareCatalogDatabase(ctx, t, "down", tt.up...)
			if err := db.MigrateDown(tt.down); err != nil {
				t.Fatalf("db.MigrateDown() error = %v", err)
			}
			want := schemaCatalog(ctx, t, prepareCatalogDatabase(ctx, t, "want", tt.want...))

			if diff := cmp.Diff(want, schemaCatalog(ctx, t, db)); diff != "" {
				t.Errorf("after %s's down file (-the sets under it +up and down):\n%s", tt.name, diff)
			}
		})
	}
}

// schemaMigrationsTable is the migration runner's own table, which every database the
// tests make holds.
const schemaMigrationsTable = "SchemaMigrations"

// catalogRead is one view of the information schema as the catalog listing reads it: the
// columns written for each row, the column that holds the schema's name, and the order
// the rows are written in.
type catalogRead struct {
	view    string
	columns []string
	schema  string
	order   string
}

// catalogReads are the views of the information schema the catalog listing reads, each
// for the default schema.
var catalogReads = []catalogRead{
	{
		view:    "COLUMNS",
		columns: []string{"TABLE_NAME", "ORDINAL_POSITION", "COLUMN_NAME", "SPANNER_TYPE", "IS_NULLABLE", "COLUMN_DEFAULT", "IS_GENERATED", "GENERATION_EXPRESSION", "IS_STORED"},
		schema:  "TABLE_SCHEMA",
		order:   "TABLE_NAME, ORDINAL_POSITION",
	},
	{
		view:    "COLUMN_OPTIONS",
		columns: []string{"TABLE_NAME", "COLUMN_NAME", "OPTION_NAME", "OPTION_TYPE", "OPTION_VALUE"},
		schema:  "TABLE_SCHEMA",
		order:   "TABLE_NAME, COLUMN_NAME, OPTION_NAME",
	},
	{
		view:    "TABLES",
		columns: []string{"TABLE_NAME", "TABLE_TYPE", "PARENT_TABLE_NAME", "ON_DELETE_ACTION", "ROW_DELETION_POLICY_EXPRESSION"},
		schema:  "TABLE_SCHEMA",
		order:   "TABLE_NAME",
	},
	{
		view:    "INDEXES",
		columns: []string{"TABLE_NAME", "INDEX_NAME", "INDEX_TYPE", "PARENT_TABLE_NAME", "IS_UNIQUE", "IS_NULL_FILTERED"},
		schema:  "TABLE_SCHEMA",
		order:   "TABLE_NAME, INDEX_NAME",
	},
	{
		view:    "INDEX_COLUMNS",
		columns: []string{"TABLE_NAME", "INDEX_NAME", "COLUMN_NAME", "ORDINAL_POSITION", "COLUMN_ORDERING"},
		schema:  "TABLE_SCHEMA",
		order:   "TABLE_NAME, INDEX_NAME, ORDINAL_POSITION, COLUMN_NAME",
	},
	{
		view:    "TABLE_CONSTRAINTS",
		columns: []string{"TABLE_NAME", "CONSTRAINT_NAME", "CONSTRAINT_TYPE"},
		schema:  "TABLE_SCHEMA",
		order:   "TABLE_NAME, CONSTRAINT_NAME",
	},
	{
		view:    "CHECK_CONSTRAINTS",
		columns: []string{"CONSTRAINT_NAME", "CHECK_CLAUSE"},
		schema:  "CONSTRAINT_SCHEMA",
		order:   "CONSTRAINT_NAME",
	},
	{
		view:    "REFERENTIAL_CONSTRAINTS",
		columns: []string{"CONSTRAINT_NAME", "UNIQUE_CONSTRAINT_NAME", "UPDATE_RULE", "DELETE_RULE"},
		schema:  "CONSTRAINT_SCHEMA",
		order:   "CONSTRAINT_NAME",
	},
	{
		view:    "KEY_COLUMN_USAGE",
		columns: []string{"CONSTRAINT_NAME", "TABLE_NAME", "COLUMN_NAME", "ORDINAL_POSITION"},
		schema:  "TABLE_SCHEMA",
		order:   "CONSTRAINT_NAME, TABLE_NAME, ORDINAL_POSITION",
	},
}

// schemaCatalog renders a database's schema as text, one fact a line, from the database
// itself: the statements the database prints for its schema, sorted, and then every row
// of each view catalogReads names, in the view's order, its values apart by " | " and a
// null written as NULL. Two databases whose schemas are the same render the same text.
func schemaCatalog(ctx context.Context, t *testing.T, db *initiator.SpannerDB) string {
	t.Helper()

	ddl, err := db.DDL(ctx)
	if err != nil {
		t.Fatalf("db.DDL() error = %v", err)
	}
	slices.Sort(ddl)

	var b strings.Builder
	for _, statement := range ddl {
		b.WriteString("DDL: " + statement + "\n")
	}
	for _, read := range catalogReads {
		rows, err := catalogRows(ctx, db.Client, read)
		if err != nil {
			t.Fatalf("reading INFORMATION_SCHEMA.%s: %v", read.view, err)
		}
		for _, row := range rows {
			b.WriteString(read.view + ": " + row + "\n")
		}
	}

	return b.String()
}

// catalogRows reads one view of the information schema for the default schema, each row
// as its values in text apart by " | ".
func catalogRows(ctx context.Context, client *spanner.Client, read catalogRead) ([]string, error) {
	selected := make([]string, 0, len(read.columns))
	for _, column := range read.columns {
		selected = append(selected, "CAST("+column+" AS STRING)")
	}
	stmt := spanner.NewStatement("SELECT " + strings.Join(selected, ", ") + " FROM INFORMATION_SCHEMA." + read.view +
		" WHERE " + read.schema + " = '' ORDER BY " + read.order)

	var rows []string
	if err := client.Single().Query(ctx, stmt).Do(func(r *spanner.Row) error {
		values := make([]string, r.Size())
		for i := range values {
			var value spanner.NullString
			if err := r.Column(i, &value); err != nil {
				return errors.Wrap(err, "spanner.Row.Column()")
			}
			values[i] = "NULL"
			if value.Valid {
				values[i] = value.StringVal
			}
		}
		rows = append(rows, strings.Join(values, " | "))

		return nil
	}); err != nil {
		return nil, errors.Wrap(err, "spanner.RowIterator.Do()")
	}

	return rows, nil
}

// prepareCatalogDatabase makes a database for the test, named after the test and name,
// applies the sources to it in order, and drops it when the test ends: a test that
// compares two databases makes each under its own name.
func prepareCatalogDatabase(ctx context.Context, t *testing.T, name string, sourceURL ...string) *initiator.SpannerDB {
	t.Helper()

	db, err := container.CreateDatabase(ctx, t.Name()+"-"+name)
	if err != nil {
		t.Fatalf("container.CreateDatabase() error = %v", err)
	}
	t.Cleanup(func() {
		if err := db.DropDatabase(context.Background()); err != nil {
			t.Errorf("db.DropDatabase() error = %v", err)
		}
		if err := db.Close(); err != nil {
			t.Errorf("db.Close() error = %v", err)
		}
	})

	if err := db.MigrateUp(sourceURL...); err != nil {
		t.Fatalf("db.MigrateUp(%v) error = %v", sourceURL, err)
	}

	return db
}
