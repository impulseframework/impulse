package skeleton

import (
	"fmt"
	"io/fs"
	"strings"
	"testing"

	"github.com/impulseframework/impulse/access/spannerstore"
	"github.com/impulseframework/impulse/auditlog"
	"github.com/impulseframework/impulse/cmd/impulse/internal/names"
	"github.com/impulseframework/impulse/resource"
)

// TestCandidateChangeHistoryMigration holds every candidate's first migration to the
// change history table's statements as the resource package declares them, with what a
// new application starts with: every record kept. A candidate's migration carries no row
// deletion policy on the change history table.
func TestCandidateChangeHistoryMigration(t *testing.T) {
	t.Parallel()

	candidates, err := Candidates()
	if err != nil {
		t.Fatalf("Candidates() error = %v", err)
	}
	statements := resource.DataChangeEventsDDL(resource.SpannerDBType, resource.KeepChangeHistoryForever())
	if len(statements) != 1 {
		t.Fatalf("resource.DataChangeEventsDDL(SpannerDBType, KeepChangeHistoryForever()) declares %d statements, want 1", len(statements))
	}

	for _, candidate := range candidates {
		t.Run(candidate.Name, func(t *testing.T) {
			t.Parallel()

			sub, err := FS(candidate.Name)
			if err != nil {
				t.Fatalf("FS() error = %v", err)
			}
			migration, err := fs.ReadFile(sub, "schema/migrations/000001_DataChangeEvents.up.sql")
			if err != nil {
				t.Fatalf("fs.ReadFile() error = %v", err)
			}
			for _, stmt := range statements {
				if !strings.Contains(string(migration), stmt+";") {
					t.Errorf("the candidate's schema/migrations/000001_DataChangeEvents.up.sql does not carry the statement:\n%s\ncopy the statements of resource.DataChangeEventsDDL into it", stmt)
				}
			}
			if strings.Contains(string(migration), "ALTER TABLE DataChangeEvents ADD ROW DELETION POLICY") {
				t.Errorf("the candidate's schema/migrations/000001_DataChangeEvents.up.sql carries a row deletion policy; a new application keeps its change history forever until its author declares a period")
			}
		})
	}
}

// TestCandidateDeleteTokensMigration holds every candidate's first migration to the delete
// tokens table's statements as the resource package declares them: the table the question
// a delete asks first leaves its token in. No candidate keeps the table in a migration of
// its own.
func TestCandidateDeleteTokensMigration(t *testing.T) {
	t.Parallel()

	candidates, err := Candidates()
	if err != nil {
		t.Fatalf("Candidates() error = %v", err)
	}
	statements := resource.DeleteTokensDDL(resource.SpannerDBType)
	if len(statements) == 0 {
		t.Fatal("resource.DeleteTokensDDL(SpannerDBType) declares no statement")
	}

	for _, candidate := range candidates {
		t.Run(candidate.Name, func(t *testing.T) {
			t.Parallel()

			sub, err := FS(candidate.Name)
			if err != nil {
				t.Fatalf("FS() error = %v", err)
			}
			migration, err := fs.ReadFile(sub, "schema/migrations/000001_DataChangeEvents.up.sql")
			if err != nil {
				t.Fatalf("fs.ReadFile() error = %v", err)
			}
			for _, stmt := range statements {
				if !strings.Contains(string(migration), stmt+";") {
					t.Errorf("the candidate's schema/migrations/000001_DataChangeEvents.up.sql does not carry the statement:\n%s\ncopy the statements of resource.DeleteTokensDDL into it", stmt)
				}
			}
			found, err := fs.Glob(sub, "schema/migrations/*_DeleteTokens.up.sql")
			if err != nil {
				t.Fatalf("fs.Glob() error = %v", err)
			}
			if len(found) != 0 {
				t.Errorf("the candidate keeps the delete tokens table in %v: its statements belong in schema/migrations/000001_DataChangeEvents.up.sql", found)
			}
		})
	}
}

// TestCandidateAuditRecordsMigration holds each auth's sessions migration in every
// candidate to the audit records table's statements as the auditlog package declares them,
// under the auth's prefix and kept forever: the table a new application's auth writes its
// audit log to.
func TestCandidateAuditRecordsMigration(t *testing.T) {
	t.Parallel()

	for candidate, specs := range candidateAuths {
		for i := range specs {
			spec := specs[i]
			t.Run(candidate+"/"+spec.Name, func(t *testing.T) {
				t.Parallel()

				sub, err := FS(candidate)
				if err != nil {
					t.Fatalf("FS() error = %v", err)
				}
				prefix := names.Pascal(spec.Name)
				file := fmt.Sprintf("schema/migrations/%06d_%sSessions.up.sql", candidateMigrations[candidate][spec.Name][1], prefix)
				migration, err := fs.ReadFile(sub, file)
				if err != nil {
					t.Fatalf("fs.ReadFile(%s) error = %v", file, err)
				}
				statements := auditlog.SpannerDDL(prefix+"SessionAuditRecords", auditlog.KeepForever())
				if len(statements) == 0 {
					t.Fatal("auditlog.SpannerDDL() declares no statement")
				}
				for _, stmt := range statements {
					if !strings.Contains(string(migration), stmt+";") {
						t.Errorf("the candidate's %s does not carry the statement:\n%s\ncopy the statements of auditlog.SpannerDDL into it", file, stmt)
					}
				}
			})
		}
	}
}

// TestCandidateAccessMigration holds each auth's access migration in every candidate to
// the permission store's statements as spannerstore declares them, under the auth's
// prefix: the tables and indexes a new application's auth reads its permissions through.
// The access migration is the one before the auth's users migration.
func TestCandidateAccessMigration(t *testing.T) {
	t.Parallel()

	for candidate, specs := range candidateAuths {
		for i := range specs {
			spec := specs[i]
			t.Run(candidate+"/"+spec.Name, func(t *testing.T) {
				t.Parallel()

				sub, err := FS(candidate)
				if err != nil {
					t.Fatalf("FS() error = %v", err)
				}
				prefix := names.Pascal(spec.Name)
				file := fmt.Sprintf("schema/migrations/%06d_%sAccess.up.sql", candidateMigrations[candidate][spec.Name][0]-1, prefix)
				migration, err := fs.ReadFile(sub, file)
				if err != nil {
					t.Fatalf("fs.ReadFile(%s) error = %v", file, err)
				}
				store, err := spannerstore.New(nil, spannerstore.WithPrefix(prefix))
				if err != nil {
					t.Fatalf("spannerstore.New(nil, WithPrefix(%q)) error = %v", prefix, err)
				}
				statements := store.DDL()
				if len(statements) == 0 {
					t.Fatal("spannerstore's DDL() declares no statement")
				}
				for _, stmt := range statements {
					if !strings.Contains(string(migration), stmt+";") {
						t.Errorf("the candidate's %s does not carry the permission store's statement:\n%s\ncopy the statements of spannerstore's DDL() into it", file, stmt)
					}
				}
			})
		}
	}
}
