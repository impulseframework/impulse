package deploy_test

import (
	"bytes"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/access/spannerstore"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/auditlog"
	"github.com/impulseframework/impulse/lodestar/pkg/auth/crew"
	"github.com/impulseframework/impulse/lodestar/pkg/auth/members"
	"github.com/impulseframework/impulse/lodestar/pkg/router"
	"github.com/impulseframework/impulse/resource"
)

// The archivist's Missions grants: the row fields on every closed state, the money
// fields on completed only. Completed is one of the closed states, so the renderer
// proves the second grant implies the first (condition.Implies) and every key the
// closed-states grant covers prunes its CASE; the fee, granted on the narrower
// condition, is the genuine case and keeps its own.
const (
	closedStates = "state IN ('completed', 'failed', 'stood_down')"
	completed    = "state = 'completed'"
)

// archivistFee is the one warning the deploy prints: the fee is a filter key of
// Missions the archivist lists under completed, and the closed-states rows she also
// lists are not all completed, so the row filter does not prove the fee's condition.
var archivistFee = access.ConcealingKeyWarning{
	Role:       "Archivist",
	Scope:      accesstypes.DomainPermissionScope,
	Resource:   "Missions",
	Field:      "fee",
	Conditions: []string{completed},
	Uncovered:  []string{closedStates},
}

// TestRoles_validateAgainstTheCollection runs each auth's embedded role file
// through the validation the permission engine performs when the auth opens:
// the grammar holds, every condition resolves against the generated
// collection, and the warnings the deploy's role check would print are exactly
// the ones pinned here. Every subject set the application declares describes the crew's
// people (auth: crew), the set of a person's groups that the generator declares among them,
// and is read by a role of the crew, so no set is flagged as unread,
// and the members' check looks at none of them: each auth's file is validated with its
// auth's name. No role holds a conditional write on a row it can
// neither Read nor List, and no role may create a resource without a field every
// create of it must be given. The archivist's Missions grants raise the concealing-key warning on
// the fee filter key alone: her completed grant implies her closed-states
// grant, so the six indexed keys granted on the closed states are covered by
// implication and prune their CASE, while the fee's condition is the narrower
// one and a page she sorts or filters by fee sorts the partition. Deadline,
// the default order, is declared positional and raises nothing: her every
// page orders on the real column.
//
// Demonstrates: warning.concealing-key, masking.positional, warning.required-field, @subjectSet.auth.
func TestRoles_validateAgainstTheCollection(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		roles        access.RoleFile
		wantWarnings []access.Warning
	}{
		{name: crew.Name, roles: crew.Roles(), wantWarnings: []access.Warning{archivistFee}},
		{name: members.Name, roles: members.Roles()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			roles, err := tt.roles.Parse()
			if err != nil {
				t.Fatalf("access.RoleFile.Parse() error = %v", err)
			}

			// The file is validated as its auth's: the check looks at the subject sets
			// that describe that auth's people, and at no other auth's.
			warnings, err := access.ValidateRoles(router.Collection(), roles, tt.name)
			if err != nil {
				t.Fatalf("access.ValidateRoles() error = %v", err)
			}
			if len(warnings) == 0 && len(tt.wantWarnings) == 0 {
				return
			}
			if !reflect.DeepEqual(tt.wantWarnings, warnings) {
				t.Errorf("access.ValidateRoles() warnings = %d, want %d:", len(warnings), len(tt.wantWarnings))
				for _, w := range warnings {
					t.Logf("got:  %s", w)
				}
				for _, w := range tt.wantWarnings {
					t.Logf("want: %s", w)
				}
			}
		})
	}
}

// TestCollection_secondSiteReadsTheGroupSetFromTheStore pins that a site that does not
// generate the crew auth's management reads the set of a person's groups from the auth's
// store as the generated declaration defines it: the generated collection with the
// declaration of crewGroups taken out, its resource left, still builds, though the hangar
// passes test a column against crewGroups, and answers crewGroups as the whole collection
// does. Were the two ever to part, a person would be granted in one site and not in the
// other, and the union of two sites, which compares only the sets a person wrote, would
// not say so.
func TestCollection_secondSiteReadsTheGroupSetFromTheStore(t *testing.T) {
	t.Parallel()

	collection := router.Collection()
	data := collection.Data()
	removed := false
	for i := range data.Resources {
		before := len(data.Resources[i].SubjectSets)
		data.Resources[i].SubjectSets = slices.DeleteFunc(data.Resources[i].SubjectSets, func(set resource.SubjectBindingData) bool {
			return set.Name == "crewGroups"
		})
		removed = removed || len(data.Resources[i].SubjectSets) < before
	}
	if !removed {
		t.Fatal("no resource of the generated collection declares crewGroups")
	}
	second, err := resource.NewGeneratedCollection(data)
	if err != nil {
		t.Fatalf("resource.NewGeneratedCollection() without the declaration of crewGroups: error = %v", err)
	}
	declared, ok := collection.SubjectSet("crewGroups")
	if !ok {
		t.Fatal("router.Collection() does not answer crewGroups")
	}
	read, ok := second.SubjectSet("crewGroups")
	if !ok {
		t.Fatal("the collection without the declaration of crewGroups does not answer it from the store")
	}
	if !reflect.DeepEqual(declared, read) {
		t.Errorf("SubjectSet(crewGroups) read from the store = %+v, want the generated declaration's %+v", read, declared)
	}
	if got, want := second.SubjectSetDefinition("crewGroups"), collection.SubjectSetDefinition("crewGroups"); !reflect.DeepEqual(got, want) {
		t.Errorf("SubjectSetDefinition(crewGroups) read from the store = %q, want the generated declaration's %q", got, want)
	}
}

// TestCollection_isBuiltOnce pins that the generated router builds the permission
// collection once for the process: asked once, then from sixteen goroutines at once,
// router.Collection() answers the same collection every time, so the decoder of each
// generated handler points at one collection, not at a copy of its own.
func TestCollection_isBuiltOnce(t *testing.T) {
	t.Parallel()

	first := router.Collection()
	answers := make([]*resource.GeneratedCollection, 16)
	var wg sync.WaitGroup
	for i := range answers {
		wg.Go(func() {
			answers[i] = router.Collection()
		})
	}
	wg.Wait()
	for i, got := range answers {
		if got != first {
			t.Errorf("router.Collection() call %d returned another collection: the generated router builds one for the process and hands it to every caller", i+2)
		}
	}
}

// TestRoles_theAuthsTheCollectionKnows pins that the generated collection names the
// application's two auths, and that a role file handed over under any other name is
// refused: the name of the auth's cookie where an application gives it another, and the
// auth's name in another case. The role-file check ties a file to its auth's subject sets
// by this name, so under a name no set is labeled for it would look at none of them.
func TestRoles_theAuthsTheCollectionKnows(t *testing.T) {
	t.Parallel()

	collection := router.Collection()
	if got, want := collection.Auths(), []string{crew.Name, members.Name}; !reflect.DeepEqual(got, want) {
		t.Fatalf("router.Collection().Auths() = %v, want %v", got, want)
	}
	roles, err := crew.Roles().Parse()
	if err != nil {
		t.Fatalf("access.RoleFile.Parse() error = %v", err)
	}
	for _, name := range []string{"__Host-" + crew.Name, crew.TablePrefix} {
		_, err := access.ValidateRoles(collection, roles, name)
		want := "the role file is handed over as the roles of \"" + name + "\", and the application's generation knew no auth of that name: the auths it knew are crew, members."
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("access.ValidateRoles() under the name %q: error = %v, want it to contain %q", name, err, want)
		}
	}
}

// TestFeatureFlagsMigration pins the schema's feature flags tables to the library's statements:
// the tables the deploy's MigrateFeatures and the generated handlers read are the ones
// resource.FeatureFlagsDDL declares, copied into the schema as every application copies
// them.
func TestFeatureFlagsMigration(t *testing.T) {
	t.Parallel()

	migration, err := os.ReadFile("../../schema/migrations/000001_Baseline.up.sql")
	if err != nil {
		t.Fatalf("os.ReadFile() error = %v", err)
	}
	statements := resource.FeatureFlagsDDL(resource.SpannerDBType)
	if len(statements) == 0 {
		t.Fatal("resource.FeatureFlagsDDL(SpannerDBType) declares no statement")
	}
	for _, stmt := range statements {
		if !strings.Contains(string(migration), stmt+";") {
			t.Errorf("the migration does not carry the statement:\n%s", stmt)
		}
	}
}

// TestDeleteTokensMigration pins the schema's delete tokens table to the library's
// statements.
func TestDeleteTokensMigration(t *testing.T) {
	t.Parallel()

	migration, err := os.ReadFile("../../schema/migrations/000001_Baseline.up.sql")
	if err != nil {
		t.Fatalf("os.ReadFile() error = %v", err)
	}
	statements := resource.DeleteTokensDDL(resource.SpannerDBType)
	if len(statements) == 0 {
		t.Fatal("resource.DeleteTokensDDL(SpannerDBType) declares no statement")
	}
	for _, stmt := range statements {
		if !strings.Contains(string(migration), stmt+";") {
			t.Errorf("the migration does not carry the statement:\n%s", stmt)
		}
	}
}

// TestChangeHistoryMigration pins the schema's change history table to the library's
// statements, with the period Lodestar keeps its change records for: 365 days.
func TestChangeHistoryMigration(t *testing.T) {
	t.Parallel()

	migration, err := os.ReadFile("../../schema/migrations/000001_Baseline.up.sql")
	if err != nil {
		t.Fatalf("os.ReadFile() error = %v", err)
	}
	statements := resource.DataChangeEventsDDL(resource.SpannerDBType, resource.KeepChangeHistoryDays(365))
	if len(statements) != 2 {
		t.Fatalf("resource.DataChangeEventsDDL(SpannerDBType, KeepChangeHistoryDays(365)) declares %d statements, want 2", len(statements))
	}
	for _, stmt := range statements {
		if !strings.Contains(string(migration), stmt+";") {
			t.Errorf("the migration does not carry the statement:\n%s", stmt)
		}
	}
}

// TestAuditRecordsMigration pins the audit records table of each of Lodestar's two auths
// to the library's statements for it, under the auth's prefix, kept forever.
func TestAuditRecordsMigration(t *testing.T) {
	t.Parallel()

	migration, err := os.ReadFile("../../schema/migrations/000001_Baseline.up.sql")
	if err != nil {
		t.Fatalf("os.ReadFile() error = %v", err)
	}
	for _, prefix := range []string{"Crew", "Members"} {
		statements := auditlog.SpannerDDL(prefix+"SessionAuditRecords", auditlog.KeepForever())
		if len(statements) != 3 {
			t.Fatalf("auditlog.SpannerDDL(%sSessionAuditRecords, KeepForever()) declares %d statements, want 3", prefix, len(statements))
		}
		for _, stmt := range statements {
			if !strings.Contains(string(migration), stmt+";") {
				t.Errorf("the migration does not carry the statement:\n%s", stmt)
			}
		}
	}
}

// TestAccessMigration pins the permission tables of each of Lodestar's two auths to the
// library's statements for them, under the auth's prefix, so that a change of the
// store's DDL cannot leave the schema's copy behind: an index left as an earlier
// release rendered it answers every read, and no error shows it.
func TestAccessMigration(t *testing.T) {
	t.Parallel()

	migration, err := os.ReadFile("../../schema/migrations/000001_Baseline.up.sql")
	if err != nil {
		t.Fatalf("os.ReadFile() error = %v", err)
	}
	for _, prefix := range []string{"Crew", "Members"} {
		store, err := spannerstore.New(nil, spannerstore.WithPrefix(prefix))
		if err != nil {
			t.Fatalf("spannerstore.New(nil, WithPrefix(%q)) error = %v", prefix, err)
		}
		statements := store.DDL()
		if len(statements) == 0 {
			t.Fatalf("spannerstore's DDL() under the prefix %q declares no statement", prefix)
		}
		for _, stmt := range statements {
			if !strings.Contains(string(migration), stmt+";") {
				t.Errorf("the migration does not carry the permission store's statement:\n%s\ncopy the statements of spannerstore's DDL() into it", stmt)
			}
		}
	}
}

// TestSessionRowDeletionPolicies pins the row deletion policy of each session table of
// Lodestar's two auths that would otherwise keep every row ever written, as the generator
// writes them for an auth.
func TestSessionRowDeletionPolicies(t *testing.T) {
	t.Parallel()

	migration, err := os.ReadFile("../../schema/migrations/000001_Baseline.up.sql")
	if err != nil {
		t.Fatalf("os.ReadFile() error = %v", err)
	}
	for _, stmt := range []string{
		"ALTER TABLE CrewSessions ADD ROW DELETION POLICY (OLDER_THAN(UpdatedAt, INTERVAL 30 DAY))",
		"ALTER TABLE CrewSessionSignInAttempts ADD ROW DELETION POLICY (OLDER_THAN(EndsAt, INTERVAL 1 DAY))",
		"ALTER TABLE CrewSessionMailLinks ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 30 DAY))",
		"ALTER TABLE CrewSessionTokens ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 30 DAY))",
		"ALTER TABLE CrewSessionTrustedDevices ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 30 DAY))",
		"ALTER TABLE CrewSessionDeviceCodes ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 1 DAY))",
		"ALTER TABLE CrewSessionPendingSignIns ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 1 DAY))",
		"ALTER TABLE MembersSessions ADD ROW DELETION POLICY (OLDER_THAN(UpdatedAt, INTERVAL 30 DAY))",
		"ALTER TABLE MembersSessionSignInAttempts ADD ROW DELETION POLICY (OLDER_THAN(EndsAt, INTERVAL 1 DAY))",
		"ALTER TABLE MembersSessionMailLinks ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 30 DAY))",
		"ALTER TABLE MembersSessionTrustedDevices ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 30 DAY))",
		"ALTER TABLE MembersSessionPendingSignIns ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 1 DAY))",
	} {
		if !strings.Contains(string(migration), stmt+";") {
			t.Errorf("the migration does not carry the statement:\n%s", stmt)
		}
	}
}

// TestSessionsByLastUse pins the index of the sessions by last use on each of Lodestar's two
// auths, which a page of the whole application's Sessions page is read through, as the
// session library declares it, and its drop before its table's.
func TestSessionsByLastUse(t *testing.T) {
	t.Parallel()

	up, err := os.ReadFile("../../schema/migrations/000001_Baseline.up.sql")
	if err != nil {
		t.Fatalf("os.ReadFile() error = %v", err)
	}
	down, err := os.ReadFile("../../schema/migrations/000001_Baseline.down.sql")
	if err != nil {
		t.Fatalf("os.ReadFile() error = %v", err)
	}
	for _, stmt := range []string{
		"CREATE INDEX CrewSessionsByUpdatedAt ON CrewSessions(UpdatedAt DESC) STORING (Username, Expired, UserId, AuthenticatedAt, Browser, CreatedAt)",
		"CREATE INDEX MembersSessionsByUpdatedAt ON MembersSessions(UpdatedAt DESC) STORING (Username, Expired, UserId, AuthenticatedAt, Browser, CreatedAt)",
	} {
		if !strings.Contains(string(up), stmt+";") {
			t.Errorf("the migration does not carry the statement:\n%s", stmt)
		}
	}
	for drop, table := range map[string]string{
		"DROP INDEX CrewSessionsByUpdatedAt;":    "DROP TABLE CrewSessions;",
		"DROP INDEX MembersSessionsByUpdatedAt;": "DROP TABLE MembersSessions;",
	} {
		if i := bytes.Index(down, []byte(drop)); i < 0 || i > bytes.Index(down, []byte(table)) {
			t.Errorf("the down migration does not carry the statement before %q:\n%s", table, drop)
		}
	}
}

// TestMailLinksByAddress pins the mail links table's address column and its index by
// address and kind on each of Lodestar's two auths, which a person's invitations are read
// through, as the session library declares them, and the index's drop before its table's.
func TestMailLinksByAddress(t *testing.T) {
	t.Parallel()

	up, err := os.ReadFile("../../schema/migrations/000001_Baseline.up.sql")
	if err != nil {
		t.Fatalf("os.ReadFile() error = %v", err)
	}
	down, err := os.ReadFile("../../schema/migrations/000001_Baseline.down.sql")
	if err != nil {
		t.Fatalf("os.ReadFile() error = %v", err)
	}
	const column = "    NormalizedEmail STRING(MAX) AS (CAST(LOWER(CAST(Email AS BYTES)) AS STRING)) STORED,\n"
	for _, auth := range []string{"Crew", "Members"} {
		_, table, found := strings.Cut(string(up), "CREATE TABLE "+auth+"SessionMailLinks (")
		if !found {
			t.Errorf("the migration makes no %sSessionMailLinks table", auth)
			continue
		}
		table, _, _ = strings.Cut(table, ") PRIMARY KEY (Id);")
		if !strings.Contains(table, column) {
			t.Errorf("the %sSessionMailLinks table lacks %q", auth, column)
		}
		stmt := "CREATE INDEX " + auth + "SessionMailLinksByNormalizedEmail ON " + auth + "SessionMailLinks(NormalizedEmail, Kind)"
		if !strings.Contains(string(up), stmt+";") {
			t.Errorf("the migration does not carry the statement:\n%s", stmt)
		}
		drop, dropTable := "DROP INDEX "+auth+"SessionMailLinksByNormalizedEmail;", "DROP TABLE "+auth+"SessionMailLinks;"
		if i := bytes.Index(down, []byte(drop)); i < 0 || i > bytes.Index(down, []byte(dropTable)) {
			t.Errorf("the down migration does not carry the statement before %q:\n%s", dropTable, drop)
		}
	}
}
