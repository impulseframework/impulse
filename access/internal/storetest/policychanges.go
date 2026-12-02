package storetest

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/access/internal/policy"
	"github.com/impulseframework/impulse/accesstypes"
)

// PolicyChangesStore is a store held to the table of changes: access.Store, and its read
// of the places that changed with their rows.
type PolicyChangesStore interface {
	access.Store
	ReadPolicyChanges(ctx context.Context, held map[accesstypes.PolicyScope]time.Time) (*policy.Changes, error)
}

// The fixtures of the table of changes: a third tenant, a group kept for the whole
// application and one kept in the second tenant, and one record in each tenant.
var (
	tenant3 = accesstypes.DomainPolicyScope("tenant3")

	pcAppGroup = policy.GroupRow{
		Group: policy.Group{ID: "7f2f6a52-6c63-4a7a-9c1e-0000000000a0", Scope: globalScope}, Name: "Everyone", Description: "Everyone who works for the application.",
	}
	pcTenantGroup = policy.GroupRow{
		Group: policy.Group{ID: "7f2f6a52-6c63-4a7a-9c1e-0000000000a1", Scope: tenant2}, Name: "Second crew", Description: "The people who work in the second tenant.",
	}

	pcRecord1 = accesstypes.NewRecordScope("tenant1", "Projects", "p-1")
	pcRecord2 = accesstypes.NewRecordScope("tenant2", "Projects", "p-2")
	pcRecord3 = accesstypes.NewRecordScope("tenant3", "Projects", "p-3")
)

// writePrefixes begin the names of the methods of access.Store that write a row.
var writePrefixes = []string{"Insert", "Delete", "Set", "Change"}

// policyChangeStep is one write of the sequence: the method of access.Store it calls, what
// it does, and the call.
type policyChangeStep struct {
	write string
	what  string
	do    func(ctx context.Context) error
}

// RunPolicyChanges holds a store to the table of changes, against an empty, ready store.
// It holds a follower: the store's rows by place and the changed values, as an engine
// holds them, kept up to date through ReadPolicyChanges alone. After every write of the
// sequence, which calls every write of access.Store at least once, the follower's rows must
// be the store's rows as ReadPolicy reads them: a write that leaves the changed row of a
// place it wrote unwritten leaves the follower with that place's old rows. Then: a role
// given in one tenant is answered with that tenant alone; a read with nothing written since
// the last answers no place; and writes in more than policy.PlacesReadApart tenants are
// answered with the whole store.
func RunPolicyChanges(t *testing.T, store PolicyChangesStore) {
	t.Helper()

	steps := policyChangeSteps(store, newPeriods())
	t.Run("the table names every write", func(t *testing.T) { runPolicyChangesNamesEveryWrite(t, steps) })
	t.Run("every write", func(t *testing.T) { runPolicyChangesSteps(t, store, steps) })
	t.Run("one place", func(t *testing.T) { runPolicyChangesOnePlace(t, store) })
	t.Run("nothing written", func(t *testing.T) { runPolicyChangesNothingWritten(t, store) })
	t.Run("many places", func(t *testing.T) { runPolicyChangesManyPlaces(t, store) })
}

// policyChangeSteps answers the sequence of writes: a person's role given and taken in the
// whole application, in every tenant and in a tenant; a custom role made, granted to in
// every way, given, taken and deleted; a custom role of every tenant held with an ended
// period in one tenant, by a person and by a group, and deleted; a group kept for the whole
// application and one kept in a tenant, made, described, a member in and out, roles in each
// kind of place and on records; roles on records given and taken one by one and together;
// and each group deleted while it holds members, roles in two tenants and a role on a
// record.
func policyChangeSteps(store PolicyChangesStore, p periods) []policyChangeStep {
	app, crew := pcAppGroup.ID, pcTenantGroup.ID
	deleteRole := func(scope accesstypes.PolicyScope, role accesstypes.Role) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			deleted, err := store.DeleteRole(ctx, scope, role)
			if err == nil && !deleted {
				return errors.Newf("DeleteRole(%s, %q) deleted no row", scope, role)
			}

			return err
		}
	}
	deleteGroup := func(group accesstypes.Group) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			deleted, err := store.DeleteGroup(ctx, group)
			if err == nil && !deleted {
				return errors.Newf("DeleteGroup(%s) deleted no group", group)
			}

			return err
		}
	}
	insertGroup := func(group *policy.GroupRow) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			taken, err := store.InsertGroup(ctx, group)
			if err == nil && taken {
				return errors.Newf("InsertGroup(%s) found the group taken", group.ID)
			}

			return err
		}
	}

	return []policyChangeStep{
		{"InsertUserRole", "a person's role given in the whole application", func(ctx context.Context) error {
			return store.InsertUserRole(ctx, globalScope, alice, chief, accesstypes.Period{}, "", nil)
		}},
		{"InsertUserRole", "a person's role given in every tenant", func(ctx context.Context) error {
			return store.InsertUserRole(ctx, everyDomain, alice, chief, accesstypes.Period{}, "", nil)
		}},
		{"InsertUserRole", "a person's role given in a tenant", func(ctx context.Context) error {
			return store.InsertUserRole(ctx, tenant1, alice, chief, accesstypes.Period{}, "", nil)
		}},
		{"InsertUserRole", "a period replaced on a role already held", func(ctx context.Context) error {
			return store.InsertUserRole(ctx, tenant1, alice, chief, p.current, "", nil)
		}},
		{"DeleteUserRole", "a person's role taken in the whole application", func(ctx context.Context) error {
			return store.DeleteUserRole(ctx, globalScope, alice, chief, nil)
		}},
		{"DeleteUserRole", "a person's role taken in every tenant", func(ctx context.Context) error {
			return store.DeleteUserRole(ctx, everyDomain, alice, chief, nil)
		}},
		{"DeleteUserRole", "a person's role taken in a tenant", func(ctx context.Context) error {
			return store.DeleteUserRole(ctx, tenant1, alice, chief, nil)
		}},
		{"InsertRole", "a custom role made in a tenant", func(ctx context.Context) error {
			return store.InsertRole(ctx, tenant1, editor, editorDescription)
		}},
		{"InsertGrant", "a grant to the custom role", func(ctx context.Context) error {
			return store.InsertGrant(ctx, tenant1, editor, readPerm, widgets, "", "")
		}},
		{"InsertGrants", "grants to the custom role", func(ctx context.Context) error {
			return store.InsertGrants(ctx, tenant1, editor, []policy.RoleGrant{
				{Perm: updatePerm, Resource: widgets, Field: priceField},
				{Perm: readPerm, Resource: employees, Field: nameField, Condition: ownerCondition},
			})
		}},
		{"ChangeGrants", "a grant's condition changed", func(ctx context.Context) error {
			return store.ChangeGrants(ctx, tenant1, editor,
				[]policy.RoleGrant{{Perm: readPerm, Resource: employees, Field: nameField, Condition: ownerCondition}},
				[]policy.RoleGrant{{Perm: readPerm, Resource: employees, Field: nameField, Condition: priceCondition}})
		}},
		{"DeleteGrant", "a grant deleted", func(ctx context.Context) error {
			return store.DeleteGrant(ctx, tenant1, editor, readPerm, widgets, "", "")
		}},
		{"DeleteGrants", "a permission's grants deleted", func(ctx context.Context) error {
			return store.DeleteGrants(ctx, tenant1, editor, updatePerm, widgets, priceField)
		}},
		{"InsertCustomUserRole", "the custom role given", func(ctx context.Context) error {
			return store.InsertCustomUserRole(ctx, tenant1, bob, editor, accesstypes.Period{}, "", nil)
		}},
		{"DeleteUserRole", "the custom role taken", func(ctx context.Context) error {
			return store.DeleteUserRole(ctx, tenant1, bob, editor, nil)
		}},
		{"DeleteRole", "the custom role deleted", deleteRole(tenant1, editor)},
		{"InsertRole", "a custom role of every tenant made", func(ctx context.Context) error {
			return store.InsertRole(ctx, everyDomain, viewer, viewerDescription)
		}},
		{"InsertGroup", "a group kept for the whole application made", insertGroup(&pcAppGroup)},
		{"InsertGroup", "a group kept in a tenant made", insertGroup(&pcTenantGroup)},
		{"SetGroupDescription", "a group described", func(ctx context.Context) error {
			found, err := store.SetGroupDescription(ctx, app, "Everyone the application employs.")
			if err == nil && !found {
				return errors.Newf("SetGroupDescription(%s) found no group", app)
			}

			return err
		}},
		{"InsertCustomUserRole", "the role of every tenant held with an ended period in one tenant by a person", func(ctx context.Context) error {
			return store.InsertCustomUserRole(ctx, tenant2, carol, viewer, p.ended, "", nil)
		}},
		{"InsertCustomGroupRole", "the role of every tenant held with an ended period in one tenant by a group", func(ctx context.Context) error {
			return store.InsertCustomGroupRole(ctx, app, tenant3, viewer, p.ended)
		}},
		{"DeleteRole", "the role of every tenant deleted with its ended holdings in one tenant", deleteRole(everyDomain, viewer)},
		{"InsertGroupMember", "a member in a group kept for the whole application", func(ctx context.Context) error {
			return store.InsertGroupMember(ctx, app, alice, accesstypes.Period{})
		}},
		{"InsertGroupMember", "a member in a group kept in a tenant", func(ctx context.Context) error {
			return store.InsertGroupMember(ctx, crew, bob, p.current)
		}},
		{"DeleteGroupMember", "a member out", func(ctx context.Context) error {
			return store.DeleteGroupMember(ctx, app, alice)
		}},
		{"InsertGroupRole", "a group's role in a tenant", func(ctx context.Context) error {
			return store.InsertGroupRole(ctx, app, tenant1, chief, accesstypes.Period{})
		}},
		{"InsertGroupRole", "a group's role in every tenant", func(ctx context.Context) error {
			return store.InsertGroupRole(ctx, app, everyDomain, chief, accesstypes.Period{})
		}},
		{"InsertGroupRole", "a group's role in the whole application", func(ctx context.Context) error {
			return store.InsertGroupRole(ctx, app, globalScope, chief, accesstypes.Period{})
		}},
		{"InsertRole", "a custom role made in the second tenant", func(ctx context.Context) error {
			return store.InsertRole(ctx, tenant2, editor, editorDescription)
		}},
		{"InsertCustomGroupRole", "the custom role given to the tenant's group", func(ctx context.Context) error {
			return store.InsertCustomGroupRole(ctx, crew, tenant2, editor, accesstypes.Period{})
		}},
		{"DeleteGroupRole", "a group's role taken", func(ctx context.Context) error {
			return store.DeleteGroupRole(ctx, app, globalScope, chief)
		}},
		{"InsertRecordUserRole", "a person's role on a record", func(ctx context.Context) error {
			return store.InsertRecordUserRole(ctx, pcRecord1, alice, chief, accesstypes.Period{})
		}},
		{"InsertRecordGroupRole", "a group's role on a record", func(ctx context.Context) error {
			return store.InsertRecordGroupRole(ctx, app, pcRecord1, chief, accesstypes.Period{})
		}},
		{"DeleteRecordUserRole", "a person's role on a record taken", func(ctx context.Context) error {
			return store.DeleteRecordUserRole(ctx, pcRecord1, alice, chief)
		}},
		{"DeleteRecordGroupRole", "a group's role on a record taken", func(ctx context.Context) error {
			return store.DeleteRecordGroupRole(ctx, app, pcRecord1, chief)
		}},
		{"InsertRecordUserRole", "a person's role on the second tenant's record", func(ctx context.Context) error {
			return store.InsertRecordUserRole(ctx, pcRecord2, carol, chief, p.current)
		}},
		{"InsertRecordGroupRole", "the tenant's group's role on its record", func(ctx context.Context) error {
			return store.InsertRecordGroupRole(ctx, crew, pcRecord2, chief, accesstypes.Period{})
		}},
		{"DeleteRecordRoles", "the record's roles deleted together", func(ctx context.Context) error {
			return store.DeleteRecordRoles(ctx, pcRecord2)
		}},
		{"InsertGroupMember", "a member in the group kept for the whole application again", func(ctx context.Context) error {
			return store.InsertGroupMember(ctx, app, alice, accesstypes.Period{})
		}},
		{"InsertGroupRole", "the group's role in a second tenant", func(ctx context.Context) error {
			return store.InsertGroupRole(ctx, app, tenant2, chief, p.upcoming)
		}},
		{"InsertRecordGroupRole", "the group's role on a record of a third tenant", func(ctx context.Context) error {
			return store.InsertRecordGroupRole(ctx, app, pcRecord3, chief, accesstypes.Period{})
		}},
		{"DeleteGroup", "the group kept for the whole application deleted with its members and roles", deleteGroup(app)},
		{"InsertGroupRole", "the tenant's group's role in another tenant", func(ctx context.Context) error {
			return store.InsertGroupRole(ctx, crew, tenant1, chief, accesstypes.Period{})
		}},
		{"InsertRecordGroupRole", "the tenant's group's role on a record of a third tenant", func(ctx context.Context) error {
			return store.InsertRecordGroupRole(ctx, crew, pcRecord3, chief, accesstypes.Period{})
		}},
		{"DeleteGroup", "the group kept in a tenant deleted with its members and roles", deleteGroup(crew)},
	}
}

// runPolicyChangesNamesEveryWrite fails for a write of access.Store the sequence does not
// call, so a write added to the interface is held to the table of changes too.
func runPolicyChangesNamesEveryWrite(t *testing.T, steps []policyChangeStep) {
	t.Helper()

	stores := reflect.TypeFor[access.Store]()
	named := make(map[string]bool, len(steps))
	for _, step := range steps {
		if _, ok := stores.MethodByName(step.write); !ok {
			t.Errorf("the step %q names %s, which is not a method of access.Store", step.what, step.write)
		}
		named[step.write] = true
	}
	for i := range stores.NumMethod() {
		name := stores.Method(i).Name
		if !slices.ContainsFunc(writePrefixes, func(prefix string) bool { return strings.HasPrefix(name, prefix) }) {
			continue
		}
		if !named[name] {
			t.Errorf("the write %s is not in the table of RunPolicyChanges", name)
		}
	}
}

// runPolicyChangesSteps makes the sequence's writes, following the store after each.
func runPolicyChangesSteps(t *testing.T, store PolicyChangesStore, steps []policyChangeStep) {
	t.Helper()

	f := newFollower(t, store)
	for _, step := range steps {
		if err := step.do(t.Context()); err != nil {
			t.Fatalf("%s (%s): error = %v", step.what, step.write, err)
		}
		f.follow(step.what)
	}
}

// runPolicyChangesOnePlace holds the answer to a role given in one tenant to that tenant.
func runPolicyChangesOnePlace(t *testing.T, store PolicyChangesStore) {
	t.Helper()

	f := newFollower(t, store)
	if err := store.InsertUserRole(t.Context(), tenant1, carol, chief, accesstypes.Period{}, "", nil); err != nil {
		t.Fatalf("InsertUserRole() error = %v", err)
	}
	changes := f.follow("a role given in one tenant")
	if changes.Whole {
		t.Errorf("after a role given in one tenant: the answer is the whole store, want the tenant alone")
	}
	if got := slices.SortedFunc(maps.Keys(changes.Places), policy.CompareScopes); !slices.Equal(got, []accesstypes.PolicyScope{tenant1}) {
		t.Errorf("after a role given in one tenant: the answer holds %v, want %v alone", got, tenant1)
	}
}

// runPolicyChangesNothingWritten holds a read with nothing written since the last to no
// place.
func runPolicyChangesNothingWritten(t *testing.T, store PolicyChangesStore) {
	t.Helper()

	f := newFollower(t, store)
	changes := f.follow("nothing written")
	if changes.Whole || len(changes.Places) != 0 {
		t.Errorf("with nothing written: the answer holds %d places (whole: %v), want none", len(changes.Places), changes.Whole)
	}
}

// runPolicyChangesManyPlaces holds writes in more than policy.PlacesReadApart tenants to
// one read of the whole store, which the follower still follows.
func runPolicyChangesManyPlaces(t *testing.T, store PolicyChangesStore) {
	t.Helper()

	f := newFollower(t, store)
	for i := range policy.PlacesReadApart + 1 {
		tenant := accesstypes.DomainPolicyScope(accesstypes.Domain(fmt.Sprintf("many-%02d", i)))
		if err := store.InsertUserRole(t.Context(), tenant, alice, chief, accesstypes.Period{}, "", nil); err != nil {
			t.Fatalf("InsertUserRole(%s) error = %v", tenant, err)
		}
	}
	if changes := f.follow(fmt.Sprintf("roles given in %d tenants", policy.PlacesReadApart+1)); !changes.Whole {
		t.Errorf("after roles given in %d tenants: the answer reads %d places apart, want the whole store", policy.PlacesReadApart+1, len(changes.Places))
	}
}

// follower holds the store's rows by place and the changed value of each place, as an
// engine holds them, and keeps them up to date through ReadPolicyChanges alone.
type follower struct {
	t       *testing.T
	store   PolicyChangesStore
	rows    map[accesstypes.PolicyScope]*policy.Records
	changed map[accesstypes.PolicyScope]time.Time
}

// newFollower starts a follower from the store's first read, which is the whole store.
func newFollower(t *testing.T, store PolicyChangesStore) *follower {
	t.Helper()

	f := &follower{t: t, store: store}
	changes := f.read(nil)
	if !changes.Whole {
		t.Fatal("ReadPolicyChanges(nil) did not read the whole store")
	}
	f.take(changes)
	f.check("the first read")

	return f
}

// follow reads what changed since the values the follower holds, takes it, and fails the
// test where the rows it then holds are not the store's rows. after says what was written
// last. It answers what the store answered.
func (f *follower) follow(after string) *policy.Changes {
	f.t.Helper()

	changes := f.read(f.changed)
	f.take(changes)
	f.check(after)

	return changes
}

// read asks the store what changed since held.
func (f *follower) read(held map[accesstypes.PolicyScope]time.Time) *policy.Changes {
	f.t.Helper()

	changes, err := f.store.ReadPolicyChanges(f.t.Context(), held)
	if err != nil {
		f.t.Fatalf("ReadPolicyChanges() error = %v", err)
	}

	return changes
}

// take replaces the places answered, or everything where the answer is the whole store,
// and holds the answer's changed values.
func (f *follower) take(changes *policy.Changes) {
	f.t.Helper()

	if changes.Whole {
		f.rows = make(map[accesstypes.PolicyScope]*policy.Records, len(changes.Places))
	}
	for place, rows := range changes.Places {
		if rows == nil {
			f.t.Fatalf("ReadPolicyChanges() answered the place %s with nil rows", place)
		}
		f.rows[place] = rows
	}
	f.changed = changes.Changed
}

// check fails the test where the rows the follower holds are not the store's rows as
// ReadPolicy reads them, and names the places whose rows differ.
func (f *follower) check(after string) {
	f.t.Helper()

	records, err := f.store.ReadPolicy(f.t.Context())
	if err != nil {
		f.t.Fatalf("after %s: ReadPolicy() error = %v", after, err)
	}
	if policy.Join(f.rows).Hash() == records.Hash() {
		return
	}
	want := policy.ByPlace(records)
	places := make(map[accesstypes.PolicyScope]bool, len(want)+len(f.rows))
	for place := range want {
		places[place] = true
	}
	for place := range f.rows {
		places[place] = true
	}
	var differ []string
	for _, place := range slices.SortedFunc(maps.Keys(places), policy.CompareScopes) {
		if placeHash(want[place]) != placeHash(f.rows[place]) {
			differ = append(differ, place.String())
		}
	}
	f.t.Fatalf("after %s: the rows read by place are not the store's rows (the places that differ: %s)", after, strings.Join(differ, ", "))
}

// placeHash answers the hash of one place's rows, a place with none as no rows.
func placeHash(rows *policy.Records) [32]byte {
	if rows == nil {
		rows = &policy.Records{}
	}

	return rows.Hash()
}
