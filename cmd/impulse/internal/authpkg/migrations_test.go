package authpkg

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/impulseframework/impulse/auditlog"
)

// TestMigrations_listIndexes holds the three indexes a tenant's generated lists read
// through: the users by the exact username, the identities by their person and the mail
// links by tenant, each carrying the columns its list shows. Without them the same lists
// are served by reading the tables whole (measured on Cloud Spanner, 2026-11-13), so a
// change that drops a column from one is a change to what a page reads.
func TestMigrations_listIndexes(t *testing.T) {
	t.Parallel()

	const usersIndex = "CREATE UNIQUE INDEX StaffSessionUsersByUsername ON StaffSessionUsers(Username) STORING (Name, Email, EmailVerifiedAt, Disabled, PasswordChangeRequired, CreatedAt, LastSignInAt);"
	tests := []struct {
		name            string
		usernameIsEmail bool
		// address is the address column as the users table declares it.
		address string
	}{
		{
			name:    "an address held apart from the username is a column a person or an operator writes",
			address: "  Email              STRING(MAX),\n  NormalizedEmail    STRING(MAX) AS (CAST(LOWER(CAST(Email AS BYTES)) AS STRING)) STORED,\n",
		},
		{
			// The session library reads Email on every user it reads, and so does the
			// generated management: the column is there in this shape too, derived.
			name:            "where the username is the address the database derives the address column from it",
			usernameIsEmail: true,
			address:         "  Email              STRING(MAX) AS (Username) STORED,\n  NormalizedEmail    STRING(MAX) AS (CAST(LOWER(CAST(Username AS BYTES)) AS STRING)) STORED,\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var up, down strings.Builder
			for _, m := range Migrations("Staff", "staff", tt.usernameIsEmail) {
				up.WriteString(m.Up)
				down.WriteString(m.Down)
			}
			for _, statement := range []string{
				tt.address,
				usersIndex,
				"CREATE INDEX StaffSessionIdentitiesByUserId ON StaffSessionIdentities(UserId) STORING (Method, Connection, Subject, Tenant, EmailAtLink, CreatedAt, LastUsedAt);",
				"CREATE NULL_FILTERED INDEX StaffSessionMailLinksByTenantId ON StaffSessionMailLinks(TenantId, Kind, CreatedAt DESC) STORING (Email, Name, RoleNames, InvitedByUserId, ExpiresAt, ConsumedAt, MailFailedAt, WithdrawnAt);",
				// The pending sign-ins keep the proof of the password a sign-in rests on,
				// which the session library reads and writes on every row.
				"    Username              STRING(MAX) NOT NULL,\n    PasswordProof         BYTES(32),\n",
			} {
				if !strings.Contains(up.String(), statement) {
					t.Errorf("the migrations lack %q", statement)
				}
			}
			for _, statement := range []string{
				"DROP INDEX StaffSessionUsersByUsername;",
				"DROP INDEX StaffSessionIdentitiesByUserId;",
				"DROP INDEX StaffSessionMailLinksByTenantId;",
			} {
				if !strings.Contains(down.String(), statement) {
					t.Errorf("the down migrations lack %q", statement)
				}
			}
			// Each index is dropped before its table.
			for index, table := range map[string]string{
				"DROP INDEX StaffSessionUsersByUsername;":     "DROP TABLE StaffSessionUsers;",
				"DROP INDEX StaffSessionMailLinksByTenantId;": "DROP TABLE StaffSessionMailLinks;",
				"DROP INDEX StaffSessionIdentitiesByUserId;":  "DROP TABLE StaffSessionIdentities;",
			} {
				if strings.Index(down.String(), index) > strings.Index(down.String(), table) {
					t.Errorf("%q comes after %q", index, table)
				}
			}
		})
	}
}

// TestMigrations_normalizedUsername holds the form a username is unique in and looked up
// by, for both shapes of the address columns: one with an @ in it by the case of its
// ASCII letters alone, as the session library compares two addresses, and any other in
// Unicode's normalization and case folding, the session library's own schema letter for
// letter.
func TestMigrations_normalizedUsername(t *testing.T) {
	t.Parallel()

	file := filepath.Join("..", "..", "..", "..", "session", "schema", "spanner", "migrations", "000001_Sessions.up.sql")
	library, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("os.ReadFile(%s) error = %v", file, err)
	}
	var columns []string
	for _, line := range strings.SplitAfter(string(library), "\n") {
		if strings.HasPrefix(line, "  NormalizedUsername ") {
			columns = append(columns, line)
		}
	}
	if len(columns) != 1 {
		t.Fatalf("%s has %d lines of the NormalizedUsername column, want 1", file, len(columns))
	}
	column := columns[0]
	for _, tt := range []struct {
		name            string
		usernameIsEmail bool
	}{
		{name: "an address held apart from the username"},
		{name: "where the username is the address", usernameIsEmail: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var up strings.Builder
			for _, m := range Migrations("Staff", "staff", tt.usernameIsEmail) {
				up.WriteString(m.Up)
			}
			if !strings.Contains(up.String(), column) {
				t.Errorf("the migrations lack %q", column)
			}
		})
	}
}

// TestMigrations_rowDeletionPolicies holds the row deletion policies of the seven tables
// that would otherwise keep every row ever written, and the column the sign-in attempts
// table's policy is counted from: the same statements as the session library's shipped
// sets, under the auth's prefix.
func TestMigrations_rowDeletionPolicies(t *testing.T) {
	t.Parallel()

	var up strings.Builder
	for _, m := range Migrations("Staff", "staff", false) {
		up.WriteString(m.Up)
	}
	for _, statement := range []string{
		"ALTER TABLE StaffSessions ADD ROW DELETION POLICY (OLDER_THAN(UpdatedAt, INTERVAL 30 DAY));",
		"    EndsAt       TIMESTAMP AS (GREATEST(WindowEndsAt, IFNULL(LockedUntil, WindowEndsAt))) STORED,\n) PRIMARY KEY (Name);",
		"ALTER TABLE StaffSessionSignInAttempts ADD ROW DELETION POLICY (OLDER_THAN(EndsAt, INTERVAL 1 DAY));",
		"ALTER TABLE StaffSessionMailLinks ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 30 DAY));",
		"ALTER TABLE StaffSessionPendingSignIns ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 1 DAY));",
		"ALTER TABLE StaffSessionTokens ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 30 DAY));",
		"ALTER TABLE StaffSessionDeviceCodes ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 1 DAY));",
		"ALTER TABLE StaffSessionTrustedDevices ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 30 DAY));",
	} {
		if !strings.Contains(up.String(), statement) {
			t.Errorf("the migrations lack %q", statement)
		}
	}
}

// TestMigrations_signInSettings holds the sign-in settings table beside the sign-in
// methods table: the session library's sign-in settings table under the auth's prefix,
// its one name held by its CHECK, and its DROP directly before the methods table's.
func TestMigrations_signInSettings(t *testing.T) {
	t.Parallel()

	var up, down strings.Builder
	for _, m := range Migrations("Staff", "staff", false) {
		up.WriteString(m.Up)
		down.WriteString(m.Down)
	}
	const table = `CREATE TABLE StaffSessionSignInSettings (
    Name                STRING(MAX) NOT NULL,
    RequireSecondFactor BOOL NOT NULL,
    RememberBrowserDays INT64 NOT NULL,
    UpdatedAt           TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    CONSTRAINT CK_StaffSessionSignInSettingsName CHECK (Name = 'auth'),
) PRIMARY KEY (Name);`
	if !strings.Contains(up.String(), table) {
		t.Errorf("the migrations lack %q", table)
	}
	if methods, settings := strings.Index(up.String(), "CREATE TABLE StaffSessionSignInMethods ("), strings.Index(up.String(), table); settings < methods {
		t.Errorf("the sign-in settings table is created at %d, before the sign-in methods table at %d, want it directly after", settings, methods)
	}
	const drops = "DROP TABLE StaffSessionSignInSettings;\nDROP TABLE StaffSessionSignInMethods;"
	if !strings.Contains(down.String(), drops) {
		t.Errorf("the down migrations lack %q", drops)
	}
}

// TestMigrations_auditRecords holds the audit records table to the auditlog package's
// statements for it under the auth's prefix, kept forever, as the session library's schema
// sets create it: made directly after the sign-in settings table, and dropped, indexes
// first, directly before it.
func TestMigrations_auditRecords(t *testing.T) {
	t.Parallel()

	var up, down strings.Builder
	for _, m := range Migrations("Staff", "staff", false) {
		up.WriteString(m.Up)
		down.WriteString(m.Down)
	}
	statements := auditlog.SpannerDDL("StaffSessionAuditRecords", auditlog.KeepForever())
	if len(statements) == 0 {
		t.Fatal("auditlog.SpannerDDL() declares no statement")
	}
	for _, statement := range statements {
		if !strings.Contains(up.String(), statement+";") {
			t.Errorf("the migrations lack %q", statement+";")
		}
	}
	settings := strings.Index(up.String(), "CREATE TABLE StaffSessionSignInSettings (")
	audit := strings.Index(up.String(), statements[0])
	mailLinks := strings.Index(up.String(), "CREATE TABLE StaffSessionMailLinks (")
	if settings < 0 || audit < settings || mailLinks < audit {
		t.Errorf("the audit records table is created at %d, want it between the sign-in settings table at %d and the mail links table at %d", audit, settings, mailLinks)
	}
	const drops = "DROP INDEX StaffSessionAuditRecordsByTenant;\nDROP INDEX StaffSessionAuditRecordsByCreatedAt;\nDROP TABLE StaffSessionAuditRecords;\nDROP TABLE StaffSessionSignInSettings;"
	if !strings.Contains(down.String(), drops) {
		t.Errorf("the down migrations lack %q", drops)
	}
}

// TestMigrations_withdrawnLinks holds the column a mail link that was taken back is
// marked in: the session library's WithdrawnAt column, in the mail links table under the
// auth's prefix, where the generator asks for it.
func TestMigrations_withdrawnLinks(t *testing.T) {
	t.Parallel()

	var up strings.Builder
	for _, m := range Migrations("Staff", "staff", false) {
		up.WriteString(m.Up)
	}
	const column = "    WithdrawnAt TIMESTAMP OPTIONS (allow_commit_timestamp = true),\n"
	_, table, found := strings.Cut(up.String(), "CREATE TABLE StaffSessionMailLinks (")
	if !found {
		t.Fatal("the migrations make no mail links table")
	}
	table, _, _ = strings.Cut(table, ") PRIMARY KEY (Id);")
	if !strings.Contains(table, column) {
		t.Errorf("the mail links table lacks %q:\n%s", column, table)
	}
}

// TestMigrations_sessionsNameTheirUser holds that the sessions table names its user with
// no foreign key: a deleted user's sessions are ended in code, and their rows stay until
// the timed removal takes them, so nothing of the user's delete reaches them.
func TestMigrations_sessionsNameTheirUser(t *testing.T) {
	t.Parallel()

	var up strings.Builder
	for _, m := range Migrations("Staff", "staff", false) {
		up.WriteString(m.Up)
	}
	_, table, found := strings.Cut(up.String(), "CREATE TABLE StaffSessions (")
	if !found {
		t.Fatal("the migrations make no sessions table")
	}
	table, _, _ = strings.Cut(table, ") PRIMARY KEY (Id);")
	if !strings.Contains(table, "    UserId                STRING(36),\n") {
		t.Errorf("the sessions table lacks its UserId column:\n%s", table)
	}
	if strings.Contains(table, "FOREIGN KEY") {
		t.Errorf("the sessions table holds a foreign key, want none:\n%s", table)
	}
	if strings.Contains(up.String(), "ALTER TABLE StaffSessions ADD CONSTRAINT") {
		t.Error("the migrations add a constraint to the sessions table, want none")
	}
}

// TestMigrations_sessionsByLastUse holds the sessions' index by last use, which the whole
// application's list of the sessions is read through, to the session library's statement
// letter for letter under the auth's prefix, and its drop to coming before the sessions
// table's.
func TestMigrations_sessionsByLastUse(t *testing.T) {
	t.Parallel()

	file := filepath.Join("..", "..", "..", "..", "session", "schema", "spanner", "auth", "migrations", "000001_Auth.up.sql")
	library, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("os.ReadFile(%s) error = %v", file, err)
	}
	var statements []string
	for _, line := range strings.SplitAfter(string(library), "\n") {
		if strings.HasPrefix(line, "CREATE INDEX SessionsByUpdatedAt ON Sessions(") {
			statements = append(statements, line)
		}
	}
	if len(statements) != 1 {
		t.Fatalf("%s has %d lines of the SessionsByUpdatedAt index, want 1", file, len(statements))
	}
	statement := strings.Replace(statements[0], "SessionsByUpdatedAt ON Sessions(", "StaffSessionsByUpdatedAt ON StaffSessions(", 1)

	var up, down strings.Builder
	for _, m := range Migrations("Staff", "staff", false) {
		up.WriteString(m.Up)
		down.WriteString(m.Down)
	}
	if !strings.Contains(up.String(), statement) {
		t.Errorf("the migrations lack %q", statement)
	}
	const index, table = "DROP INDEX StaffSessionsByUpdatedAt;", "DROP TABLE StaffSessions;"
	if !strings.Contains(down.String(), index) {
		t.Errorf("the down migrations lack %q", index)
	} else if strings.Index(down.String(), index) > strings.Index(down.String(), table) {
		t.Errorf("%q comes after %q", index, table)
	}
}
