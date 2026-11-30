package spanner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse/session/sessionstorage/internal/drivertest"
)

// The chains of numbered files the schema sets were before each became one file, kept
// under testdata to prove the one files give the schema the chains gave.
const (
	baseChain          = "file://testdata/chain/base"
	impersonationChain = "file://testdata/chain/impersonation"
	authChain          = "file://testdata/chain/auth"
)

// TestSchemaSetsMatchChain proves each schema set's one file makes the schema its chain of
// numbered files made, as the database itself lists it, column order, options, defaults,
// policies and stored columns included; and that the listing tells an edit to a one file
// from its chain.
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
			name:  "the base, impersonation and auth sets",
			file:  "base-impersonation-auth",
			chain: []string{baseChain, impersonationChain, authChain},
			sets:  authSources(drivertest.Auth),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()

			chain := schemaCatalog(ctx, t, prepareCatalogDatabase(ctx, t, "chain", tt.chain...))
			oneFile := schemaCatalog(ctx, t, prepareCatalogDatabase(ctx, t, "onefile", tt.sets...))
			writeCatalog(t, "spanner-"+tt.file+"-chain.txt", chain)
			writeCatalog(t, "spanner-"+tt.file+"-onefile.txt", oneFile)

			if diff := cmp.Diff(chain, oneFile); diff != "" {
				t.Errorf("the one files' schema differs from the chain's (-chain +one file):\n%s", diff)
			}
		})
	}

	t.Run("an edit to the one file is seen", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()

		chain := schemaCatalog(ctx, t, prepareCatalogDatabase(ctx, t, "chain", baseChain, impersonationChain, authChain))

		newTenant := "    NewTenant  STRING(MAX),\n"
		everyTenant := "    EveryTenant BOOL NOT NULL DEFAULT (false),\n"
		edits := []struct {
			name    string
			set     string
			replace string
			with    string
		}{
			{
				name:    "an option in the auth set",
				set:     authSet,
				replace: "AuthenticatedAt TIMESTAMP OPTIONS (allow_commit_timestamp = true)",
				with:    "AuthenticatedAt TIMESTAMP",
			},
			{
				name:    "a default",
				set:     authSet,
				replace: "NOT NULL DEFAULT ('')",
				with:    "NOT NULL",
			},
			{
				name:    "column order",
				set:     authSet,
				replace: newTenant + everyTenant,
				with:    everyTenant + newTenant,
			},
			{
				name:    "a stored column",
				set:     authSet,
				replace: "CreatedAt, LastSignInAt, Name);",
				with:    "CreatedAt, LastSignInAt);",
			},
			{
				name:    "a check",
				set:     authSet,
				replace: "('light', 'dark', 'device')",
				with:    "('light', 'dark')",
			},
			{
				name:    "a delete rule",
				set:     authSet,
				replace: "CONSTRAINT FK_SessionIdentities_SessionUsers FOREIGN KEY (UserId) REFERENCES SessionUsers (Id) ON DELETE CASCADE,",
				with:    "CONSTRAINT FK_SessionIdentities_SessionUsers FOREIGN KEY (UserId) REFERENCES SessionUsers (Id),",
			},
			{
				name:    "a policy's period",
				set:     authSet,
				replace: "ALTER TABLE SessionTokens ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 30 DAY));",
				with:    "ALTER TABLE SessionTokens ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 31 DAY));",
			},
			{
				name:    "a generated column",
				set:     authSet,
				replace: "IFNULL(LockedUntil, WindowEndsAt)",
				with:    "COALESCE(LockedUntil, WindowEndsAt)",
			},
			{
				name:    "a null filter",
				set:     authSet,
				replace: "CREATE UNIQUE NULL_FILTERED INDEX SessionUsersByNormalizedEmail",
				with:    "CREATE UNIQUE INDEX SessionUsersByNormalizedEmail",
			},
			{
				name:    "a missing index",
				set:     authSet,
				replace: "CREATE INDEX SessionsByProviderSessionId ON Sessions(ProviderSessionId);\n",
				with:    "",
			},
			{
				name:    "an option in the base set",
				set:     baseSet,
				replace: "UpdatedAt  TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),",
				with:    "UpdatedAt  TIMESTAMP NOT NULL,",
			},
			{
				name:    "an option in the impersonation set",
				set:     impersonationSet,
				replace: "EndedAt          TIMESTAMP OPTIONS (allow_commit_timestamp = true),",
				with:    "EndedAt          TIMESTAMP,",
			},
		}
		for _, edit := range edits {
			t.Run(edit.name, func(t *testing.T) {
				t.Parallel()
				ctx := t.Context()

				edited := editedSet(t, edit.set, edit.replace, edit.with)
				sets := []string{baseSet, impersonationSet, authSet}
				for i, set := range sets {
					if set == edit.set {
						sets[i] = edited
					}
				}

				if got := schemaCatalog(ctx, t, prepareCatalogDatabase(ctx, t, "edited", sets...)); got == chain {
					t.Errorf("the listing does not tell the edit %q to %q from the chain", edit.replace, edit.with)
				}
			})
		}
	})
}

// editedSet copies a shipped set's up files into a directory of the test's own, with the
// one place the text replace stands in them written as with, and answers the directory as
// a source. The test fails unless replace stands in the set exactly once.
func editedSet(t *testing.T, set, replace, with string) string {
	t.Helper()

	from := strings.TrimPrefix(set, "file://")
	files, err := filepath.Glob(filepath.Join(from, "*.up.sql"))
	if err != nil {
		t.Fatalf("filepath.Glob() error = %v", err)
	}
	dir := t.TempDir()
	found := 0
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("os.ReadFile(%s) error = %v", file, err)
		}
		text := string(content)
		found += strings.Count(text, replace)
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(file)), []byte(strings.ReplaceAll(text, replace, with)), 0o600); err != nil {
			t.Fatalf("os.WriteFile() error = %v", err)
		}
	}
	if found != 1 {
		t.Fatalf("%q stands %d times in %s, want once", replace, found, from)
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
