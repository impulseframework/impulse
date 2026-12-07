package app

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse/session"
)

// TestDefaultTablesAreTheLibrarys holds the table names the scan assumes for an Auth
// constructed without a table-name option to the session library's own, so the two
// cannot drift apart.
func TestDefaultTablesAreTheLibrarys(t *testing.T) {
	t.Parallel()

	got := session.Tables{
		Sessions: DefaultSessionTable, Users: DefaultUserTable, Identities: DefaultIdentitiesTable,
		PendingSignIns: DefaultPendingTable, SignInAttempts: DefaultAttemptsTable, SignInMethods: DefaultSignInMethodsTable,
		SignInSettings: DefaultSignInSettingsTable, MailLinks: DefaultMailLinksTable,
		FactorCodes: DefaultFactorCodesTable, TrustedDevices: DefaultTrustedDevicesTable,
		Tokens: DefaultTokensTable, DeviceCodes: DefaultDeviceCodesTable,
		AuthEvents: DefaultAuthEventsTable, Impersonations: DefaultImpersonationTable,
		AuditRecords: DefaultAuditRecordsTable,
	}
	if diff := cmp.Diff(session.DefaultTables(), got); diff != "" {
		t.Errorf("the scan's default table names differ from session.DefaultTables() (-library +scan):\n%s", diff)
	}
}

// TestParseAuths_tablePrefix holds the scan of an Auth constructed with a table prefix
// (session.WithTablePrefix) to the names the session library gives under it: every table
// the Auth names from the prefix, a table option beside it naming its one table, and the
// auth events table the storage attaches read from the library's prefixed tables
// (tables.AuthEvents after tables, err := session.TablesWithPrefix(TablePrefix)).
func TestParseAuths_tablePrefix(t *testing.T) {
	t.Parallel()

	const src = `package crew

import (
	"github.com/impulseframework/impulse/session"
	"github.com/impulseframework/impulse/session/sessionstorage"
)

const TablePrefix = "Crew"

func New(db any, key string) error {
	tables, err := session.TablesWithPrefix(TablePrefix)
	if err != nil {
		return err
	}
	events, err := sessionstorage.NewAuthEventsTable(tables.AuthEvents)
	if err != nil {
		return err
	}
	_, err = session.NewAuth[session.NoCustomData, session.NoCustomData](
		sessionstorage.NewSpannerAuth(db, sessionstorage.WithAuthEvents(events)),
		key,
		session.WithMailLinksTableName("CrewLetters"),
		session.WithTablePrefix(TablePrefix),
	)

	return err
}
`
	auths, _, err := parseAuths("pkg/auth/crew/crew.go", []byte(src), "example.com/fleet/pkg/auth/crew")
	if err != nil || len(auths) != 1 {
		t.Fatalf("parseAuths() = %d auths, error %v; want the one", len(auths), err)
	}
	a := auths[0]
	want, err := session.TablesWithPrefix("Crew")
	if err != nil {
		t.Fatal(err)
	}
	want.MailLinks = "CrewLetters"
	got := session.Tables{
		Sessions: a.SessionTable, Users: a.UserTable, Identities: a.IdentitiesTable,
		PendingSignIns: a.PendingTable, SignInAttempts: a.AttemptsTable, SignInMethods: a.SignInMethodsTable,
		SignInSettings: a.SignInSettingsTable, MailLinks: a.MailLinksTable,
		FactorCodes: a.FactorCodesTable, TrustedDevices: a.TrustedDevicesTable,
		Tokens: a.TokensTable, DeviceCodes: a.DeviceCodesTable,
		AuthEvents: a.AuthEventsTable, Impersonations: want.Impersonations,
		AuditRecords: a.AuditRecordsTable,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("the scanned table names differ from session.TablesWithPrefix(%q) with the mail links named (-want +scan):\n%s", "Crew", diff)
	}
	if !a.AuthEvents {
		t.Error("the scan does not see the storage attach the auth events table")
	}
}
