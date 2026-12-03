package storetest

import (
	"context"
	"testing"

	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/accesstypes"
)

const (
	// savedFilters is the suite's table whose rows each belong to one account.
	savedFilters = accesstypes.Resource("savedFilters")

	// filterAuditor is the global role the suite gives a person on savedFilters.
	filterAuditor = accesstypes.Role("FilterAuditor")

	// dana is the person the store holds no row for until the suite gives her a role.
	dana = accesstypes.User("dana")
)

// accountRecordsCollection is the suite's collection with savedFilters beside what it
// declares: a table of the whole application whose rows each belong to one account,
// named by the attribute held_account, registered for List.
type accountRecordsCollection struct {
	declared
}

// newAccountRecordsCollection returns the suite's collection with savedFilters registered.
func newAccountRecordsCollection() accountRecordsCollection {
	list := make(declared, len(suiteCollection.List())+1)
	for perm, resources := range suiteCollection.List() {
		list[perm] = append([]accesstypes.Resource(nil), resources...)
	}
	list["List"] = append(list["List"], savedFilters)

	return accountRecordsCollection{declared: list}
}

// Scope implements access.PermissionCollection: savedFilters is the whole application's.
func (c accountRecordsCollection) Scope(res accesstypes.Resource) accesstypes.PermissionScope {
	if res == savedFilters {
		return accesstypes.GlobalPermissionScope
	}

	return c.declared.Scope(res)
}

// AttributeComparisonType implements access.PermissionCollection: savedFilters declares
// held_account, of text.
func (c accountRecordsCollection) AttributeComparisonType(scope accesstypes.PermissionScope, res accesstypes.Resource, name string) (accesstypes.AttributeType, bool) {
	if res == savedFilters && name == "held_account" {
		return accesstypes.AttributeTypeString, true
	}

	return c.declared.AttributeComparisonType(scope, res, name)
}

// AttributeIsColumn implements access.PermissionCollection: held_account is a column of
// savedFilters.
func (c accountRecordsCollection) AttributeIsColumn(scope accesstypes.PermissionScope, res accesstypes.Resource, name string) bool {
	if res == savedFilters && name == "held_account" {
		return true
	}

	return c.declared.AttributeIsColumn(scope, res, name)
}

// AccountRecords marks savedFilters for every auth.
func (accountRecordsCollection) AccountRecords(string) []accesstypes.Resource {
	return []accesstypes.Resource{savedFilters}
}

// runEngineAccountRecords: over a collection that marks savedFilters, a person the store
// holds no row for is decided conditional on it, under the condition that the row's
// account is theirs; once the store gives her a global role with an unconditional List on
// it, an engine that reads the store decides her granted.
func runEngineAccountRecords(t *testing.T, store access.Store) {
	t.Helper()
	ctx := t.Context()

	if got := listsSavedFilters(ctx, t, store); !got.IsConditional() || len(got.ConditionGroups()) != 1 || got.ConditionGroups()[0].Condition.Source() != "held_account = subject" {
		t.Fatalf("%s's List on %s before any role = %s %v, want conditional under held_account = subject", dana, savedFilters, got, got.ConditionGroups())
	}

	if err := store.InsertRole(ctx, globalScope, filterAuditor, "Lists every saved filter."); err != nil {
		t.Fatalf("InsertRole() error = %v", err)
	}
	if err := store.InsertGrant(ctx, globalScope, filterAuditor, "List", string(savedFilters), "", ""); err != nil {
		t.Fatalf("InsertGrant() error = %v", err)
	}
	if err := store.InsertUserRole(ctx, globalScope, dana, filterAuditor, accesstypes.Period{}, "", nil); err != nil {
		t.Fatalf("InsertUserRole() error = %v", err)
	}
	if got := listsSavedFilters(ctx, t, store); !got.IsGranted() {
		t.Errorf("%s's List on %s with the role = %s, want granted", dana, savedFilters, got)
	}
}

// listsSavedFilters asks a new engine over store, with the collection that marks
// savedFilters, for dana's List on it in the whole application's scope.
func listsSavedFilters(ctx context.Context, t *testing.T, store access.Store) accesstypes.Decision {
	t.Helper()

	client, err := access.New(store, newAccountRecordsCollection())
	if err != nil {
		t.Fatalf("access.New() error = %v", err)
	}
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Client.Close() error = %v", err)
		}
	}()
	decisions, err := client.CheckUserResources(ctx, accesstypes.NewEnvironment(), dana, accesstypes.GlobalScope(), "List", savedFilters)
	if err != nil {
		t.Fatalf("CheckUserResources() error = %v", err)
	}

	return decisions[savedFilters]
}
