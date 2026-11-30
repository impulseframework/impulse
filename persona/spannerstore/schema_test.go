package spannerstore_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"testing"

	"cloud.google.com/go/spanner"
	"github.com/impulseframework/impulse/db"
)

// schemaSet is persona's shipped schema set, by directory.
const schemaSet = "file://../schema/spanner/migrations"

// schemaMigrationsTable is the migration runner's own table, which every database the
// tests make holds.
const schemaMigrationsTable = "SchemaMigrations"

// TestSchemaSetDown proves the schema set's down file takes away every table and index its
// up file made: the runner's table is all that is left.
func TestSchemaSetDown(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	database := newSchemaDatabase(ctx, t, "down", schemaSet)
	if err := database.MigrateDown(schemaSet); err != nil {
		t.Fatalf("SpannerDB.MigrateDown() error = %v", err)
	}

	for _, query := range []string{
		"SELECT TABLE_NAME, '' FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA = '' ORDER BY TABLE_NAME",
		"SELECT TABLE_NAME, INDEX_NAME FROM INFORMATION_SCHEMA.INDEXES WHERE TABLE_SCHEMA = '' ORDER BY TABLE_NAME, INDEX_NAME",
	} {
		if err := database.Client.Single().Query(ctx, spanner.NewStatement(query)).Do(func(r *spanner.Row) error {
			var table, index string
			if err := r.Columns(&table, &index); err != nil {
				return fmt.Errorf("spanner.Row.Columns(): %w", err)
			}
			if table != schemaMigrationsTable {
				t.Errorf("after the down file the database holds %s %s", table, index)
			}

			return nil
		}); err != nil {
			t.Fatalf("Query(%s) error = %v", query, err)
		}
	}
}

// newSchemaDatabase makes a database for the test, named after the test and name, applies
// the sources to it in order, and drops it when the test ends: a test that compares two
// databases makes each under its own name.
func newSchemaDatabase(ctx context.Context, t *testing.T, name string, sourceURL ...string) *db.SpannerDB {
	t.Helper()

	sum := sha256.Sum256([]byte(t.Name() + "/" + name))
	database, err := container.CreateDatabase(ctx, "t"+hex.EncodeToString(sum[:])[:24])
	if err != nil {
		t.Fatalf("SpannerContainer.CreateDatabase() error = %v", err)
	}
	t.Cleanup(func() {
		if err := database.DropDatabase(context.Background()); err != nil {
			t.Errorf("SpannerDB.DropDatabase() error = %v", err)
		}
		if err := database.Close(); err != nil {
			t.Errorf("SpannerDB.Close() error = %v", err)
		}
	})
	if err := database.MigrateUp(sourceURL...); err != nil {
		t.Fatalf("SpannerDB.MigrateUp(%v) error = %v", sourceURL, err)
	}

	return database
}
