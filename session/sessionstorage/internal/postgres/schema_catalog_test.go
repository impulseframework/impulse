package postgres

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/go-playground/errors/v5"
	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse/db"
)

// The shipped schema sets, by directory.
const (
	baseSet          = "file://../../../schema/postgresql/migrations"
	impersonationSet = "file://../../../schema/postgresql/impersonation/migrations"
	authSet          = "file://../../../schema/postgresql/auth/migrations"
)

// TestSchemaSetsDown proves each schema set's down file takes away what its up file made
// and nothing else: the base set leaves the runner's table alone, and the auth set leaves
// the schema the sets under it made.
func TestSchemaSetsDown(t *testing.T) {
	t.Parallel()

	t.Run("the base set", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()

		database := prepareCatalogDatabase(ctx, t, "down", baseSet)
		if err := database.MigrateDown(baseSet); err != nil {
			t.Fatalf("database.MigrateDown() error = %v", err)
		}

		for _, line := range strings.Split(schemaCatalog(ctx, t, database), "\n") {
			section, row, ok := strings.Cut(line, ": ")
			if !ok || (section != "COLUMNS" && section != "INDEXES") {
				continue
			}
			if table, _, _ := strings.Cut(row, " | "); !strings.HasSuffix(table, "."+schemaMigrationsTable) {
				t.Errorf("after the base set's down file the database holds %s", line)
			}
		}
	})

	t.Run("the auth set", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()

		database := prepareCatalogDatabase(ctx, t, "down", baseSet, impersonationSet, authSet)
		if err := database.MigrateDown(authSet); err != nil {
			t.Fatalf("database.MigrateDown() error = %v", err)
		}
		want := schemaCatalog(ctx, t, prepareCatalogDatabase(ctx, t, "want", baseSet, impersonationSet))

		if diff := cmp.Diff(want, schemaCatalog(ctx, t, database)); diff != "" {
			t.Errorf("after the auth set's down file (-the sets under it +up and down):\n%s", diff)
		}
	})
}

// schemaMigrationsTable is the migration runner's own table, which every database the
// tests make holds.
const schemaMigrationsTable = "schema_migrations"

// userSchemas is the condition, on a pg_namespace row n, that keeps every schema but
// PostgreSQL's own.
const userSchemas = `n.nspname <> 'information_schema' AND n.nspname NOT LIKE 'pg\_%'`

// extensionMember is the condition that holds for an object an extension owns, given the
// object's catalog and the column that holds its id. The listing leaves such objects out:
// the container gives every database the same extension, and the sets create none.
func extensionMember(catalog, id string) string {
	return `EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = '` + catalog + `'::regclass AND d.objid = ` + id + ` AND d.deptype = 'e')`
}

// catalogReads are the reads of the system catalogs the catalog listing writes, each a
// section of the listing and a query whose every column is text, in a fixed order. They
// read the logical schema: no object id, and none of the bookkeeping PostgreSQL keeps for
// a column added to a table that already holds rows.
var catalogReads = []struct {
	section string
	query   string
}{
	{
		section: "COLUMNS",
		query: `
			SELECT format('%I.%I', n.nspname, c.relname), a.attnum::text, a.attname::text,
				format_type(a.atttypid, a.atttypmod), a.attnotnull::text, coll.collname::text,
				a.attgenerated::text, a.attidentity::text, pg_get_expr(ad.adbin, ad.adrelid)
			FROM pg_attribute a
			JOIN pg_class c ON c.oid = a.attrelid
			JOIN pg_namespace n ON n.oid = c.relnamespace
			LEFT JOIN pg_collation coll ON coll.oid = a.attcollation
			LEFT JOIN pg_attrdef ad ON ad.adrelid = a.attrelid AND ad.adnum = a.attnum
			WHERE c.relkind = 'r' AND a.attnum > 0 AND NOT a.attisdropped AND ` + userSchemas + `
			ORDER BY n.nspname, c.relname, a.attnum`,
	},
	{
		section: "CONSTRAINTS",
		query: `
			SELECT format('%I.%I', n.nspname, c.relname), con.conname::text, con.contype::text,
				pg_get_constraintdef(con.oid, true)
			FROM pg_constraint con
			JOIN pg_class c ON c.oid = con.conrelid
			JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE ` + userSchemas + `
			ORDER BY n.nspname, c.relname, con.conname`,
	},
	{
		section: "INDEXES",
		query: `
			SELECT format('%I.%I', schemaname, tablename), indexname::text, indexdef
			FROM pg_indexes
			WHERE schemaname <> 'information_schema' AND schemaname NOT LIKE 'pg\_%'
			ORDER BY schemaname, tablename, indexname`,
	},
	{
		section: "RELATIONS",
		query: `
			SELECT c.relkind::text, format('%I.%I', n.nspname, c.relname)
			FROM pg_class c
			JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE c.relkind NOT IN ('r', 'i') AND ` + userSchemas + ` AND NOT ` + extensionMember("pg_class", "c.oid") + `
			ORDER BY 1, 2`,
	},
	{
		section: "FUNCTIONS",
		query: `
			SELECT format('%I.%I(%s)', n.nspname, p.proname, pg_get_function_identity_arguments(p.oid))
			FROM pg_proc p
			JOIN pg_namespace n ON n.oid = p.pronamespace
			WHERE ` + userSchemas + ` AND NOT ` + extensionMember("pg_proc", "p.oid") + `
			ORDER BY 1`,
	},
	{
		section: "TRIGGERS",
		query: `
			SELECT format('%I.%I', n.nspname, c.relname), tg.tgname::text
			FROM pg_trigger tg
			JOIN pg_class c ON c.oid = tg.tgrelid
			JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE NOT tg.tgisinternal AND ` + userSchemas + `
			ORDER BY 1, 2`,
	},
	{
		// A type other than a relation's row type (a composite type made on its own is
		// listed), and other than the array type of a row type or of an extension's type.
		section: "TYPES",
		query: `
			SELECT ty.typtype::text, format('%I.%I', n.nspname, ty.typname)
			FROM pg_type ty
			JOIN pg_namespace n ON n.oid = ty.typnamespace
			LEFT JOIN pg_class c ON c.oid = ty.typrelid
			WHERE ` + userSchemas + ` AND NOT ` + extensionMember("pg_type", "ty.oid") + `
				AND (c.oid IS NULL OR c.relkind = 'c')
				AND NOT EXISTS (
					SELECT 1 FROM pg_type el
					LEFT JOIN pg_class elc ON elc.oid = el.typrelid
					WHERE el.typarray = ty.oid
						AND ((elc.oid IS NOT NULL AND elc.relkind <> 'c') OR ` + extensionMember("pg_type", "el.oid") + `)
				)
			ORDER BY 1, 2`,
	},
}

// schemaCatalog renders a database's schema as text, one fact a line, from the system
// catalogs, for every schema that is not PostgreSQL's own: every row of each read
// catalogReads names, in the read's order, its values apart by " | " and a null written as
// NULL. Two databases whose schemas are the same render the same text.
func schemaCatalog(ctx context.Context, t *testing.T, database *db.PostgresDatabase) string {
	t.Helper()

	var b strings.Builder
	for _, read := range catalogReads {
		rows, err := catalogRows(ctx, database, read.query)
		if err != nil {
			t.Fatalf("reading the %s: %v", strings.ToLower(read.section), err)
		}
		for _, row := range rows {
			b.WriteString(read.section + ": " + row + "\n")
		}
	}

	return b.String()
}

// catalogRows runs one read of the catalog listing, each row as its values apart by " | ".
func catalogRows(ctx context.Context, database *db.PostgresDatabase, query string) ([]string, error) {
	rows, err := database.Query(ctx, query)
	if err != nil {
		return nil, errors.Wrap(err, "pgxpool.Pool.Query()")
	}
	defer rows.Close()

	var lines []string
	for rows.Next() {
		values, err := rows.Values()
		if err != nil {
			return nil, errors.Wrap(err, "pgx.Rows.Values()")
		}
		texts := make([]string, len(values))
		for i, value := range values {
			texts[i] = "NULL"
			if value != nil {
				texts[i] = fmt.Sprint(value)
			}
		}
		lines = append(lines, strings.Join(texts, " | "))
	}
	if err := rows.Err(); err != nil {
		return nil, errors.Wrap(err, "pgx.Rows.Err()")
	}

	return lines, nil
}

// prepareCatalogDatabase makes a database for the test, named after the test and name,
// applies the sources to it in order, and drops it when the test ends: a test that
// compares two databases makes each under its own name.
func prepareCatalogDatabase(ctx context.Context, t *testing.T, name string, sourceURL ...string) *db.PostgresDatabase {
	t.Helper()

	database, err := container.CreateDatabase(ctx, t.Name()+"-"+name)
	if err != nil {
		t.Fatalf("container.CreateDatabase() error = %v", err)
	}
	t.Cleanup(func() {
		if err := database.DropDatabase(context.Background()); err != nil {
			t.Errorf("database.DropDatabase() error = %v", err)
		}
	})

	if err := database.MigrateUp(sourceURL...); err != nil {
		t.Fatalf("database.MigrateUp(%v) error = %v", sourceURL, err)
	}

	return database
}
