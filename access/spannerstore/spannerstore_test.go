package spannerstore

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"cloud.google.com/go/spanner"
	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/access/internal/storetest"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/auditlog"
	"google.golang.org/api/iterator"
	"google.golang.org/grpc/codes"
)

func TestNew_naming(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		opts      []Option
		wantTable string
		wantErr   bool
	}{
		{name: "defaults", wantTable: "AccessRoles"},
		{name: "store name", opts: []Option{WithStore("AdminPortal")}, wantTable: "AccessAdminPortalRoles"},
		{name: "prefix override", opts: []Option{WithPrefix("Acl"), WithStore("Portal")}, wantTable: "AclPortalRoles"},
		{name: "invalid prefix", opts: []Option{WithPrefix("bad prefix")}, wantErr: true},
		{name: "empty prefix", opts: []Option{WithPrefix("")}, wantErr: true},
		{name: "invalid store name", opts: []Option{WithStore("drop table")}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			store, err := New(nil, tt.opts...)
			if (err != nil) != tt.wantErr {
				t.Fatalf("New() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil {
				return
			}
			ddl := strings.Join(store.DDL(), "\n")
			if !strings.Contains(ddl, "CREATE TABLE "+tt.wantTable+" (") {
				t.Errorf("DDL() does not create table %s:\n%s", tt.wantTable, ddl)
			}
			// The roles held on a record are named by the same rule.
			base := strings.TrimSuffix(tt.wantTable, "Roles")
			for _, table := range []string{base + "RecordUserRoles", base + "RecordGroupRoles"} {
				if !strings.Contains(ddl, "CREATE TABLE "+table+" (") {
					t.Errorf("DDL() does not create table %s:\n%s", table, ddl)
				}
			}
		})
	}
}

func TestStore_conformance(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	store, database := prepareStore(ctx, t)
	storetest.Run(t, store, roleWriter(database, store))
}

func TestStore_conformance_namedStore(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	store, database := prepareStore(ctx, t, WithStore("AdminPortal"))
	storetest.Run(t, store, roleWriter(database, store))
}

// TestStore_domainUsers runs the shared sequence of the table of each domain's users on
// Spanner, reading the table straight from the database.
func TestStore_domainUsers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	store, database := prepareStore(ctx, t)
	storetest.RunDomainUsers(t, store, func(t *testing.T) []access.DomainUser {
		t.Helper()
		iter := database.Single().Query(t.Context(), spanner.Statement{SQL: "SELECT Kind, Axis, DomainId, UserId, GroupId, Role, Resource, RecordId, StartsAt, EndsAt FROM " + store.names.domainUsers})
		defer iter.Stop()
		var rows []access.DomainUser
		for {
			row, err := iter.Next()
			if errors.Is(err, iterator.Done) {
				return rows
			}
			if err != nil {
				t.Fatalf("read the domain users: %v", err)
			}
			var r access.DomainUser
			var user, group, role string
			var start, end spanner.NullTime
			if err := row.Columns(&r.Kind, &r.Axis, &r.Domain, &user, &group, &role, &r.Resource, &r.Record, &start, &end); err != nil {
				t.Fatalf("read the domain users: %v", err)
			}
			r.User, r.Group, r.Role, r.Period = accesstypes.User(user), accesstypes.Group(group), accesstypes.Role(role), periodOf(start, end)
			rows = append(rows, r)
		}
	})
}

// TestStore_policyChanges runs the shared sequence of the table of changes on Spanner:
// after every write, the rows read by place through ReadPolicyChanges are the store's rows.
func TestStore_policyChanges(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	store, _ := prepareStore(ctx, t)
	storetest.RunPolicyChanges(t, store)
}

// TestStore_auditRecords runs the shared audit phase on Spanner: the store named the
// audit records table, made by auditlog.SpannerDDL in the store's own migration, and a
// store of the same tables that names none.
func TestStore_auditRecords(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	const table = "SessionAuditRecords"
	database, err := container.CreateDatabase(ctx, strings.ToLower(t.Name()))
	if err != nil {
		t.Fatalf("db.SpannerContainer.CreateDatabase(): %v", err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Logf("db.SpannerDB.Close(): %v", err)
		}
	})
	recording, err := New(database.Client, WithAuditRecords(table))
	if err != nil {
		t.Fatalf("spannerstore.New(): %v", err)
	}
	if err := applyDDL(t, database, recording, auditlog.SpannerDDL(table, auditlog.KeepForever())...); err != nil {
		t.Fatalf("applying DDL: %v", err)
	}
	plain, err := New(database.Client)
	if err != nil {
		t.Fatalf("spannerstore.New(): %v", err)
	}

	storetest.RunAuditRecords(t, recording, plain, func(t *testing.T) []storetest.AuditRow {
		t.Helper()
		iter := database.Single().Query(t.Context(), spanner.Statement{SQL: `SELECT Act, IFNULL(Process, ''), IFNULL(Directory, ''), SubjectId,
			IFNULL(RoleName, '') FROM ` + table + ` ORDER BY CreatedAt`})
		defer iter.Stop()
		var rows []storetest.AuditRow
		for {
			row, err := iter.Next()
			if errors.Is(err, iterator.Done) {
				return rows
			}
			if err != nil {
				t.Fatalf("read the audit records: %v", err)
			}
			var r storetest.AuditRow
			if err := row.Columns(&r.Act, &r.Process, &r.Directory, &r.SubjectID, &r.RoleName); err != nil {
				t.Fatalf("read the audit records: %v", err)
			}
			rows = append(rows, r)
		}
	})
}

// TestStore_isolation proves separate stores in one database cannot see each
// other's rows: cross-store leakage is structurally impossible, not filtered.
func TestStore_isolation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	adminStore, db := prepareStore(ctx, t, WithStore("AdminPortal"))
	partnerStore, err := New(db.Client, WithStore("PartnerPortal"))
	if err != nil {
		t.Fatalf("spannerstore.New(): %v", err)
	}
	if err := applyDDL(t, db, partnerStore); err != nil {
		t.Fatalf("applying DDL: %v", err)
	}

	if err := adminStore.InsertRole(ctx, accesstypes.DomainPolicyScope("tenant1"), "Editor", "Edits the records of the tenant."); err != nil {
		t.Fatalf("InsertRole() error = %v", err)
	}
	if err := adminStore.InsertUserRole(ctx, accesstypes.DomainPolicyScope("tenant1"), "alice", "Editor", accesstypes.Period{}, "", nil); err != nil {
		t.Fatalf("InsertUserRole() error = %v", err)
	}

	if exists, err := partnerStore.RoleExists(ctx, accesstypes.DomainPolicyScope("tenant1"), "Editor"); err != nil || exists {
		t.Errorf("RoleExists() on sibling store = (%v, %v), want (false, nil)", exists, err)
	}
	records, err := partnerStore.ReadPolicy(ctx)
	if err != nil {
		t.Fatalf("ReadPolicy() error = %v", err)
	}
	if len(records.Roles) != 0 || len(records.Grants) != 0 || len(records.Memberships) != 0 {
		t.Errorf("ReadPolicy() on sibling store returned rows: %+v", records)
	}
}

// TestStore_readsUnderATransactionsContext pins what the store's reads do under the
// context of a read-write transaction of the application's: the Spanner client refuses
// them (FailedPrecondition, "Cloud Spanner does not support nested transactions"),
// whichever client the transaction is on, since it marks the context it hands the
// transaction's function. The store reads on a client of its own, outside any
// transaction, so a caller reads the policy and lists roles before it opens one. It is
// why the permission engine never reads the store under a caller's context: a check
// made inside a transaction is answered from a reload on the engine's own
// (TestEngine_checksInsideAnOpenTransaction).
func TestStore_readsUnderATransactionsContext(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	store, db := prepareStore(ctx, t)
	scope := accesstypes.DomainPolicyScope("tenant1")
	if err := store.InsertRole(ctx, scope, "Editor", "Edits the records of the tenant."); err != nil {
		t.Fatalf("InsertRole() error = %v", err)
	}
	if _, err := store.ReadPolicy(ctx); err != nil {
		t.Fatalf("ReadPolicy() outside a transaction error = %v", err)
	}

	var readErr, listErr error
	if _, err := db.ReadWriteTransaction(ctx, func(ctx context.Context, _ *spanner.ReadWriteTransaction) error {
		_, readErr = store.ReadPolicy(ctx)
		_, listErr = store.ListRoles(ctx, scope)

		return nil
	}); err != nil {
		t.Fatalf("ReadWriteTransaction() error = %v", err)
	}
	for name, err := range map[string]error{"ReadPolicy()": readErr, "ListRoles()": listErr} {
		if spanner.ErrCode(err) != codes.FailedPrecondition || !strings.Contains(err.Error(), "does not support nested transactions") {
			t.Errorf("%s under a transaction's context error = %v, want the client's refusal of a nested transaction (FailedPrecondition)", name, err)
		}
	}
}

// TestEngine_checksInsideAnOpenTransaction runs the engine's suite on Spanner: a role
// is taken away, and the first check after the engine learns of it is made inside an
// open read-write transaction of another request, under the context the Spanner client
// refuses a read of the store's under. The check sees the role gone, since the engine
// reloads on its own context, beside the transaction and not under it.
func TestEngine_checksInsideAnOpenTransaction(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	store, database := prepareStore(ctx, t)
	storetest.RunEngine(t, store, openTransaction(database))
}

// TestDDL_keys pins the shape of the tables: Kind leads every key and is
// checked against the three values the store writes; Axis is the second key
// column of every table, declared NOT NULL and written "" for the default
// axis — a Spanner primary key cannot change after the fact, so the key order
// shipped here is what lets a single-axis application's rows stay correct
// unchanged when it later declares an axis; UserRoles stands alone, indexed by
// user, since a membership names a role with no row; and RoleGrants stays
// interleaved in Roles so a custom role's grants go with it.
func TestDDL_keys(t *testing.T) {
	t.Parallel()

	store, err := New(nil)
	if err != nil {
		t.Fatalf("New(): %v", err)
	}
	ddl := store.DDL()

	tests := []struct {
		name string
		stmt int
		want []string
	}{
		{name: "roles", stmt: 0, want: []string{
			"Kind STRING(16) NOT NULL", "Axis STRING(128) NOT NULL", "Description STRING(MAX) NOT NULL",
			"CONSTRAINT AccessRolesKind CHECK (Kind IN ('global', 'domain', 'every'))",
			"PRIMARY KEY (Kind, Axis, DomainId, Role)",
		}},
		{name: "user roles stand alone", stmt: 1, want: []string{
			"Kind STRING(16) NOT NULL", "Axis STRING(128) NOT NULL",
			"CONSTRAINT AccessUserRolesKind CHECK (Kind IN ('global', 'domain', 'every'))",
			"PRIMARY KEY (Kind, Axis, DomainId, Role, UserId)",
		}},
		{name: "user roles by user", stmt: 2, want: []string{"CREATE INDEX AccessUserRolesByUserId ON AccessUserRoles (UserId, Kind, Axis, DomainId) STORING (StartsAt, EndsAt)"}},
		{name: "role grants interleaved in roles", stmt: 3, want: []string{
			"Kind STRING(16) NOT NULL", "Axis STRING(128) NOT NULL",
			"CONSTRAINT AccessRoleGrantsKind CHECK (Kind IN ('global', 'domain', 'every'))",
			"PRIMARY KEY (Kind, Axis, DomainId, Role, Permission, Resource, Field, Condition)",
			"INTERLEAVE IN PARENT AccessRoles ON DELETE CASCADE",
		}},
		{name: "groups are kept globally or in one domain", stmt: 4, want: []string{
			"Id STRING(36) NOT NULL", "Name STRING(128) NOT NULL", "Description STRING(MAX) NOT NULL",
			"CONSTRAINT AccessGroupsKind CHECK (Kind IN ('global', 'domain'))",
			"PRIMARY KEY (Id)",
		}},
		{name: "a group's name is one group's where it is kept", stmt: 5, want: []string{"CREATE UNIQUE INDEX AccessGroupsByName ON AccessGroups (Kind, Axis, DomainId, Name) STORING (Description)"}},
		{name: "a member needs the group", stmt: 6, want: []string{
			"CONSTRAINT AccessGroupMembersGroup FOREIGN KEY (GroupId) REFERENCES AccessGroups (Id)",
			"PRIMARY KEY (GroupId, UserId)",
		}},
		{name: "group members by user", stmt: 7, want: []string{"CREATE INDEX AccessGroupMembersByUserId ON AccessGroupMembers (UserId, GroupId) STORING (StartsAt, EndsAt)"}},
		{name: "a group's role needs the group", stmt: 8, want: []string{
			"CONSTRAINT AccessGroupRolesKind CHECK (Kind IN ('global', 'domain', 'every'))",
			"CONSTRAINT AccessGroupRolesGroup FOREIGN KEY (GroupId) REFERENCES AccessGroups (Id)",
			"PRIMARY KEY (GroupId, Kind, Axis, DomainId, Role)",
		}},
		{name: "group roles by where they are held", stmt: 9, want: []string{"CREATE INDEX AccessGroupRolesByScope ON AccessGroupRoles (Kind, Axis, DomainId, Role) STORING (StartsAt, EndsAt)"}},
		{name: "a person's roles on a record lead with the record", stmt: 10, want: []string{
			"CREATE TABLE AccessRecordUserRoles (",
			"Resource STRING(128) NOT NULL", "RecordId STRING(MAX) NOT NULL", "UserId STRING(320) NOT NULL",
			"PRIMARY KEY (Axis, DomainId, Resource, RecordId, Role, UserId)",
		}},
		{name: "a person's roles on records by user", stmt: 11, want: []string{"CREATE INDEX AccessRecordUserRolesByUserId ON AccessRecordUserRoles (UserId, Axis, DomainId) STORING (StartsAt, EndsAt)"}},
		{name: "a group's role on a record needs the group", stmt: 12, want: []string{
			"CREATE TABLE AccessRecordGroupRoles (",
			"GroupId STRING(36) NOT NULL",
			"CONSTRAINT AccessRecordGroupRolesGroup FOREIGN KEY (GroupId) REFERENCES AccessGroups (Id)",
			"PRIMARY KEY (Axis, DomainId, Resource, RecordId, Role, GroupId)",
		}},
		{name: "a group's roles on records by group", stmt: 13, want: []string{"CREATE INDEX AccessRecordGroupRolesByGroupId ON AccessRecordGroupRoles (GroupId)"}},
		{name: "a domain's users lead with the domain, then the user", stmt: 14, want: []string{
			"CREATE TABLE AccessDomainUsers (",
			"UserId STRING(320) NOT NULL", "GroupId STRING(36) NOT NULL", "Role STRING(128) NOT NULL",
			"Resource STRING(128) NOT NULL", "RecordId STRING(MAX) NOT NULL", "StartsAt TIMESTAMP,", "EndsAt TIMESTAMP,",
			"CONSTRAINT AccessDomainUsersKind CHECK (Kind IN ('domain', 'every'))",
			"PRIMARY KEY (Kind, Axis, DomainId, UserId, GroupId, Role, Resource, RecordId)",
		}},
		{name: "a domain's users by group", stmt: 15, want: []string{"CREATE INDEX AccessDomainUsersByGroupId ON AccessDomainUsers (GroupId, UserId)"}},
		{name: "a place's changed row is keyed by the place", stmt: 16, want: []string{
			"CREATE TABLE AccessPolicyChanges (",
			"Kind STRING(16) NOT NULL", "Axis STRING(128) NOT NULL", "DomainId STRING(128) NOT NULL",
			"ChangedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true)",
			"CONSTRAINT AccessPolicyChangesKind CHECK (Kind IN ('global', 'domain', 'every'))",
			"PRIMARY KEY (Kind, Axis, DomainId)",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			for _, want := range tt.want {
				if !strings.Contains(ddl[tt.stmt], want) {
					t.Errorf("DDL()[%d] lacks %q:\n%s", tt.stmt, want, ddl[tt.stmt])
				}
			}
		})
	}
}

// TestStatements_nameNoIndex holds that no statement the store sends carries a
// hint: the database chooses how to read each one. It reads every string the
// Store holds, and every string of its statement sets, by reflection, so a
// statement added later is covered without a change here.
func TestStatements_nameNoIndex(t *testing.T) {
	t.Parallel()

	store, err := New(nil)
	if err != nil {
		t.Fatalf("New(): %v", err)
	}

	seen := 0
	var walk func(path string, v reflect.Value)
	walk = func(path string, v reflect.Value) {
		switch v.Kind() {
		case reflect.String:
			seen++
			if strings.Contains(v.String(), "@{") {
				t.Errorf("%s carries a hint:\n%s", path, v.String())
			}
		case reflect.Slice:
			for i := range v.Len() {
				walk(fmt.Sprintf("%s[%d]", path, i), v.Index(i))
			}
		case reflect.Struct:
			for i := range v.NumField() {
				walk(path+"."+v.Type().Field(i).Name, v.Field(i))
			}
		default:
		}
	}
	walk("Store", reflect.ValueOf(store).Elem())
	if seen == 0 {
		t.Fatal("found no statement in Store")
	}
}
