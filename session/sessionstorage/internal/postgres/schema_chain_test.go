package postgres

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// The chains of numbered files the schema sets were before each became one file, kept
// under testdata to prove the one files give the schema the chains gave.
const (
	baseChain = "file://testdata/chain/base"
	authChain = "file://testdata/chain/auth"
)

// TestSchemaSetsMatchChain proves each schema set's one file makes the schema its chain of
// numbered files made, as the system catalogs list it, column order, types, defaults,
// collations, generated columns, constraints and indexes included; and that the listing
// tells an edit to a one file from its chain.
func TestSchemaSetsMatchChain(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		file  string
		chain []string
		sets  []string
	}{
		{
			name:  "the base set",
			file:  "base",
			chain: []string{baseChain},
			sets:  []string{baseSet},
		},
		{
			name:  "the base and auth sets",
			file:  "base-auth",
			chain: []string{baseChain, authChain},
			sets:  []string{baseSet, authSet},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()

			chain := schemaCatalog(ctx, t, prepareCatalogDatabase(ctx, t, "chain", tt.chain...))
			oneFile := schemaCatalog(ctx, t, prepareCatalogDatabase(ctx, t, "onefile", tt.sets...))
			writeCatalog(t, "postgres-"+tt.file+"-chain.txt", chain)
			writeCatalog(t, "postgres-"+tt.file+"-onefile.txt", oneFile)

			if diff := cmp.Diff(chain, oneFile); diff != "" {
				t.Errorf("the one files' schema differs from the chain's (-chain +one file):\n%s", diff)
			}
		})
	}

	t.Run("an edit to the one file is seen", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()

		chain := schemaCatalog(ctx, t, prepareCatalogDatabase(ctx, t, "chain", baseChain, authChain))

		newTenant := `    "NewTenant" character varying,` + "\n"
		everyTenant := `    "EveryTenant" boolean NOT NULL DEFAULT false,` + "\n"
		edits := []struct {
			name         string
			set          string
			replacements []replacement
		}{
			{
				name:         "a default",
				set:          authSet,
				replacements: []replacement{{`"Name" character varying NOT NULL DEFAULT ''`, `"Name" character varying NOT NULL`}},
			},
			{
				name:         "column order",
				set:          authSet,
				replacements: []replacement{{newTenant + everyTenant, everyTenant + newTenant}},
			},
			{
				name:         "a type's length",
				set:          authSet,
				replacements: []replacement{{`"Step" character varying(16) NOT NULL`, `"Step" character varying NOT NULL`}},
			},
			{
				name:         "not null",
				set:          authSet,
				replacements: []replacement{{`"OpenSignUp" boolean NOT NULL`, `"OpenSignUp" boolean`}},
			},
			{
				name:         "a check",
				set:          authSet,
				replacements: []replacement{{`('light', 'dark', 'device')`, `('light', 'dark')`}},
			},
			{
				name: "a delete rule",
				set:  authSet,
				replacements: []replacement{{
					`CONSTRAINT "SessionIdentities_UserId_fkey" FOREIGN KEY ("UserId") REFERENCES "SessionUsers" ("Id") ON DELETE CASCADE`,
					`CONSTRAINT "SessionIdentities_UserId_fkey" FOREIGN KEY ("UserId") REFERENCES "SessionUsers" ("Id")`,
				}},
			},
			{
				name:         "a generated column in the auth set",
				set:          authSet,
				replacements: []replacement{{`COALESCE("LockedUntil", "WindowEndsAt")`, `COALESCE("LockedUntil", "UpdatedAt")`}},
			},
			{
				name:         "a collation in the auth set",
				set:          authSet,
				replacements: []replacement{{`character varying COLLATE "C" GENERATED`, `character varying GENERATED`}},
			},
			{
				name: "a missing index",
				set:  authSet,
				replacements: []replacement{{
					`CREATE INDEX "SessionTokens_ExpiresAt_idx" ON "SessionTokens" USING btree ("ExpiresAt");` + "\n",
					"",
				}},
			},
			{
				name:         "an index's columns",
				set:          authSet,
				replacements: []replacement{{`("UserId", "RevokedAt", "ExpiresAt")`, `("UserId", "RevokedAt")`}},
			},
			{
				name: "a generated column in the base set",
				set:  baseSet,
				replacements: []replacement{
					{`    "UpdatedOn" date GENERATED ALWAYS AS (("UpdatedAt" AT TIME ZONE 'UTC')::date) STORED,` + "\n", ""},
					{`CREATE INDEX "Sessions_UpdatedOn_idx" ON "Sessions" USING btree ("UpdatedOn");` + "\n", ""},
				},
			},
			{
				name:         "a collation in the base set",
				set:          baseSet,
				replacements: []replacement{{`character varying COLLATE "pg_unicode_fast" GENERATED`, `character varying GENERATED`}},
			},
		}
		for _, edit := range edits {
			t.Run(edit.name, func(t *testing.T) {
				t.Parallel()
				ctx := t.Context()

				edited := editedSet(t, edit.set, edit.replacements...)
				sets := []string{baseSet, authSet}
				for i, set := range sets {
					if set == edit.set {
						sets[i] = edited
					}
				}

				if got := schemaCatalog(ctx, t, prepareCatalogDatabase(ctx, t, "edited", sets...)); got == chain {
					t.Errorf("the listing does not tell the edit %v from the chain", edit.replacements)
				}
			})
		}
	})
}

// replacement is one edit to a set's text: the text that stands in it, and what to write
// in its place.
type replacement struct {
	replace string
	with    string
}

// editedSet copies a shipped set's up files into a directory of the test's own, with each
// replacement written in them, and answers the directory as a source. The test fails
// unless the text of each replacement stands in the set exactly once.
func editedSet(t *testing.T, set string, replacements ...replacement) string {
	t.Helper()

	from := strings.TrimPrefix(set, "file://")
	files, err := filepath.Glob(filepath.Join(from, "*.up.sql"))
	if err != nil {
		t.Fatalf("filepath.Glob() error = %v", err)
	}
	texts := map[string]string{}
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("os.ReadFile(%s) error = %v", file, err)
		}
		texts[file] = string(content)
	}
	for _, r := range replacements {
		found := 0
		for file, text := range texts {
			found += strings.Count(text, r.replace)
			texts[file] = strings.ReplaceAll(text, r.replace, r.with)
		}
		if found != 1 {
			t.Fatalf("%q stands %d times in %s, want once", r.replace, found, from)
		}
	}
	dir := t.TempDir()
	for file, text := range texts {
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(file)), []byte(text), 0o600); err != nil {
			t.Fatalf("os.WriteFile() error = %v", err)
		}
	}

	return "file://" + dir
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
