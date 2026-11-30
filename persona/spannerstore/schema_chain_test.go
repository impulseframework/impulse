package spannerstore_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cloud.google.com/go/spanner"
	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse/db"
)

// schemaChain is the chain of numbered files the schema set was before it became one file,
// kept under testdata to prove the one file gives the schema the chain gave.
const schemaChain = "file://testdata/chain"

// TestSchemaSetMatchesChain proves the schema set's one file makes the schema its chain of
// numbered files made, as the database itself lists it; and that the listing tells an
// edit to the one file from the chain.
func TestSchemaSetMatchesChain(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	chain := schemaCatalog(ctx, t, newSchemaDatabase(ctx, t, "chain", schemaChain))
	oneFile := schemaCatalog(ctx, t, newSchemaDatabase(ctx, t, "onefile", schemaSet))
	writeCatalog(t, "persona-chain.txt", chain)
	writeCatalog(t, "persona-onefile.txt", oneFile)

	if diff := cmp.Diff(chain, oneFile); diff != "" {
		t.Errorf("the one file's schema differs from the chain's (-chain +one file):\n%s", diff)
	}

	replace, with := "ApplicationClientId STRING(128) NOT NULL", "ApplicationClientId STRING(64) NOT NULL"
	file := filepath.Join(strings.TrimPrefix(schemaSet, "file://"), "000001_Persona.up.sql")
	content, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("os.ReadFile(%s) error = %v", file, err)
	}
	if n := strings.Count(string(content), replace); n != 1 {
		t.Fatalf("%q stands %d times in %s, want once", replace, n, file)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, filepath.Base(file)), []byte(strings.Replace(string(content), replace, with, 1)), 0o600); err != nil {
		t.Fatalf("os.WriteFile() error = %v", err)
	}
	if edited := schemaCatalog(ctx, t, newSchemaDatabase(ctx, t, "edited", "file://"+dir)); edited == chain {
		t.Errorf("the listing does not tell the edit %q to %q from the chain", replace, with)
	}
}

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
func schemaCatalog(ctx context.Context, t *testing.T, database *db.SpannerDB) string {
	t.Helper()

	ddl, err := database.DDL(ctx)
	if err != nil {
		t.Fatalf("SpannerDB.DDL() error = %v", err)
	}
	slices.Sort(ddl)

	var b strings.Builder
	for _, statement := range ddl {
		b.WriteString("DDL: " + statement + "\n")
	}
	for _, read := range catalogReads {
		rows, err := catalogRows(ctx, database.Client, read)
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
				return fmt.Errorf("spanner.Row.Column(): %w", err)
			}
			values[i] = "NULL"
			if value.Valid {
				values[i] = value.StringVal
			}
		}
		rows = append(rows, strings.Join(values, " | "))

		return nil
	}); err != nil {
		return nil, fmt.Errorf("spanner.RowIterator.Do(): %w", err)
	}

	return rows, nil
}

// writeCatalog writes a listing to the directory SCHEMA_CATALOG_DIR names, when it names
// one, so a run can keep the listings it compared.
func writeCatalog(t *testing.T, name, listing string) {
	t.Helper()

	dir := os.Getenv("SCHEMA_CATALOG_DIR")
	if dir == "" {
		return
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(listing), 0o600); err != nil {
		t.Fatalf("os.WriteFile() error = %v", err)
	}
}
