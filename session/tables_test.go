package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse/auditlog"
)

// TestTablesWithPrefix pins the one rule for the names of an Auth kept under a prefix:
// the library's own name for each table, led by the prefix, and a prefix that leaves no
// plain identifier refused.
func TestTablesWithPrefix(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		prefix  string
		want    Tables
		wantErr string
	}{
		{
			name:   "no prefix answers the library's own names",
			prefix: "",
			want:   DefaultTables(),
		},
		{
			name:   "a prefix leads every name",
			prefix: "Crew",
			want: Tables{
				Sessions: "CrewSessions", Users: "CrewSessionUsers", Identities: "CrewSessionIdentities",
				PendingSignIns: "CrewSessionPendingSignIns", SignInAttempts: "CrewSessionSignInAttempts", SignInMethods: "CrewSessionSignInMethods",
				SignInSettings: "CrewSessionSignInSettings", MailLinks: "CrewSessionMailLinks", FactorCodes: "CrewSessionFactorCodes", TrustedDevices: "CrewSessionTrustedDevices",
				Tokens: "CrewSessionTokens", DeviceCodes: "CrewSessionDeviceCodes",
				AuthEvents: "CrewSessionAuthEvents", Impersonations: "CrewSessionImpersonations",
				AuditRecords: "CrewSessionAuditRecords",
			},
		},
		{
			name:    "a prefix that starts with a digit is refused",
			prefix:  "1Crew",
			wantErr: `table prefix "1Crew"`,
		},
		{
			name:    "a prefix with a character no identifier carries is refused",
			prefix:  "Crew-",
			wantErr: `table prefix "Crew-"`,
		},
		{
			name:    "a prefix that leaves a name over the identifier's length is refused",
			prefix:  strings.Repeat("A", 120),
			wantErr: "table prefix",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := TablesWithPrefix(tt.prefix)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("TablesWithPrefix(%q) error = %v, want one naming %s", tt.prefix, err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("TablesWithPrefix(%q) error = %v", tt.prefix, err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("TablesWithPrefix(%q) (-want +got):\n%s", tt.prefix, diff)
			}
		})
	}
}

// TestDefaultTables pins the library's own names: the ones its schema sets create.
func TestDefaultTables(t *testing.T) {
	t.Parallel()

	want := Tables{
		Sessions: "Sessions", Users: "SessionUsers", Identities: "SessionIdentities",
		PendingSignIns: "SessionPendingSignIns", SignInAttempts: "SessionSignInAttempts", SignInMethods: "SessionSignInMethods",
		SignInSettings: "SessionSignInSettings", MailLinks: "SessionMailLinks", FactorCodes: "SessionFactorCodes", TrustedDevices: "SessionTrustedDevices",
		Tokens: "SessionTokens", DeviceCodes: "SessionDeviceCodes",
		AuthEvents: "SessionAuthEvents", Impersonations: "SessionImpersonations",
		AuditRecords: "SessionAuditRecords",
	}
	if diff := cmp.Diff(want, DefaultTables()); diff != "" {
		t.Errorf("DefaultTables() (-want +got):\n%s", diff)
	}
}

// TestAuditRecordsSchema holds each auth schema set's statements for the audit records
// table to the auditlog package's statements for the table, comments, blank lines and the
// PostgreSQL transaction's BEGIN and COMMIT aside: the files are what an application that
// applies the library's schema sets gets, and the functions are what every other carrier
// copies.
func TestAuditRecordsSchema(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		file string
		want []string
	}{
		{
			name: "Spanner",
			file: filepath.Join("schema", "spanner", "auth", "migrations", "000001_Auth.up.sql"),
			want: auditlog.SpannerDDL(DefaultTables().AuditRecords, auditlog.KeepForever()),
		},
		{
			name: "PostgreSQL",
			file: filepath.Join("schema", "postgresql", "auth", "migrations", "000001_Auth.up.sql"),
			want: auditlog.PostgresDDL(DefaultTables().AuditRecords),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var got []string
			for _, statement := range migrationStatements(t, tt.file) {
				if strings.Contains(statement, DefaultTables().AuditRecords) {
					got = append(got, statement)
				}
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("%s (-auditlog +file):\n%s", tt.file, diff)
			}
		})
	}
}

// TestSessionsByLastUseSchema holds the two auth sets' indexes of the sessions by last use
// to one index: the PostgreSQL statement is the Spanner one with each column's name in
// double quotes, and its key names the id after the Spanner key's columns, as Spanner adds
// a table's key to every index by itself.
func TestSessionsByLastUseSchema(t *testing.T) {
	t.Parallel()

	spannerStatement := onlyStatement(t, filepath.Join("schema", "spanner", "auth", "migrations", "000001_Auth.up.sql"), "CREATE INDEX SessionsByUpdatedAt ")
	postgresStatement := onlyStatement(t, filepath.Join("schema", "postgresql", "auth", "migrations", "000001_Auth.up.sql"), `CREATE INDEX "Sessions_UpdatedAt_idx" `)

	spannerKey, spannerStored := indexColumns(t, spannerStatement, " ON Sessions(", ") STORING (")
	postgresKey, postgresIncluded := indexColumns(t, postgresStatement, ` ON "Sessions" USING btree (`, ") INCLUDE (")

	if want := quotedColumns(spannerKey) + `, "Id"`; postgresKey != want {
		t.Errorf(`the PostgreSQL index of the sessions by last use has the key %s, want %s: the Spanner key's columns and then "Id", which Spanner adds by itself`, postgresKey, want)
	}
	if want := quotedColumns(spannerStored); postgresIncluded != want {
		t.Errorf("the PostgreSQL index of the sessions by last use includes %s, want %s: the columns the Spanner index stores, in its order", postgresIncluded, want)
	}
}

// onlyStatement answers the one statement of a migration file that begins with prefix.
func onlyStatement(t *testing.T, file, prefix string) string {
	t.Helper()

	var found []string
	for _, statement := range migrationStatements(t, file) {
		if strings.HasPrefix(statement, prefix) {
			found = append(found, statement)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%s holds %d statements that begin %q, want 1", file, len(found), prefix)
	}

	return found[0]
}

// indexColumns answers an index statement's key, the text between on and carried, and the
// columns the index carries, the text between carried and the statement's closing
// parenthesis.
func indexColumns(t *testing.T, statement, on, carried string) (key, stored string) {
	t.Helper()

	_, columns, ok := strings.Cut(statement, on)
	if !ok {
		t.Fatalf("%s is not on %q", statement, strings.TrimSpace(on))
	}
	key, stored, ok = strings.Cut(columns, carried)
	if !ok || !strings.HasSuffix(stored, ")") {
		t.Fatalf("%s does not end in %q, the columns it carries and a closing parenthesis", statement, carried)
	}

	return key, strings.TrimSuffix(stored, ")")
}

// quotedColumns answers a list of an index's columns with each column's name in double
// quotes, as PostgreSQL's statements name them, and a direction after a name as it is.
func quotedColumns(list string) string {
	columns := strings.Split(list, ", ")
	for i, column := range columns {
		name, direction, ok := strings.Cut(column, " ")
		columns[i] = `"` + name + `"`
		if ok {
			columns[i] += " " + direction
		}
	}

	return strings.Join(columns, ", ")
}

// migrationStatements answers the statements of a migration file, each without its
// semicolon: its comment lines, its blank lines and a transaction's BEGIN and COMMIT left
// out.
func migrationStatements(t *testing.T, file string) []string {
	t.Helper()

	content, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("os.ReadFile(%s) error = %v", file, err)
	}
	var kept []string
	for _, line := range strings.Split(string(content), "\n") {
		switch trimmed := strings.TrimSpace(line); {
		case trimmed == "", strings.HasPrefix(trimmed, "--"), trimmed == "BEGIN;", trimmed == "COMMIT;":
		default:
			kept = append(kept, line)
		}
	}
	var statements []string
	for _, statement := range strings.Split(strings.Join(kept, "\n"), ";") {
		if statement = strings.TrimSpace(statement); statement != "" {
			statements = append(statements, statement)
		}
	}

	return statements
}
