package access

import (
	"context"
	"testing"
	"time"

	"github.com/impulseframework/impulse/access/internal/policy"
	"github.com/impulseframework/impulse/accesstypes"
)

// placeRows answers the rows of a custom role in the place, with a grant and the person's
// membership of it.
func placeRows(place accesstypes.PolicyScope, user accesstypes.User) *policy.Records {
	return &policy.Records{
		Roles:       []policy.Role{{Scope: place, Name: "Editor"}},
		Grants:      []policy.Grant{{Scope: place, Subject: policy.Subject{Kind: policy.SubjectRole, Name: "Editor"}, Perm: "Read", Resource: "employees"}},
		Memberships: []policy.Membership{{Scope: place, Member: userSubject(string(user)), Role: "Editor"}},
	}
}

// Test_policySource_with pins how the engine's rows follow a read of what changed: an
// answered place takes the rows read and every other place keeps its rows, the same rows
// and not a copy; an answered place with no row is dropped; a whole answer replaces
// everything; the changed rows held are the answer's; and the rows joined are the rows the
// store's whole read gives.
func Test_policySource_with(t *testing.T) {
	t.Parallel()

	global := accesstypes.GlobalPolicyScope()
	at := func(n int64) time.Time {
		return time.Unix(0, n)
	}
	first := newPolicySource(&policy.Changes{
		Changed: map[accesstypes.PolicyScope]time.Time{global: at(1), tenant1Policy: at(2), tenant2Policy: at(3)},
		Places:  map[accesstypes.PolicyScope]*policy.Records{global: placeRows(global, "ann"), tenant1Policy: placeRows(tenant1Policy, "bob"), tenant2Policy: placeRows(tenant2Policy, "cy")},
		Whole:   true,
	})

	// tenant1 changed; global and tenant2 did not.
	tenant1 := placeRows(tenant1Policy, "dee")
	second := first.with(&policy.Changes{
		Changed: map[accesstypes.PolicyScope]time.Time{global: at(1), tenant1Policy: at(4), tenant2Policy: at(3)},
		Places:  map[accesstypes.PolicyScope]*policy.Records{tenant1Policy: tenant1},
	})
	if second.places[tenant1Policy] != tenant1 {
		t.Error("the answered place does not hold the rows read")
	}
	if second.places[global] != first.places[global] || second.places[tenant2Policy] != first.places[tenant2Policy] {
		t.Error("a place not answered does not keep the same rows")
	}
	if !second.changed[tenant1Policy].Equal(at(4)) || len(second.changed) != 3 {
		t.Errorf("the changed rows held = %v, want the answer's", second.changed)
	}
	if first.places[tenant1Policy] == tenant1 {
		t.Error("the source read before was changed: a source is never changed once made")
	}

	// tenant2's last row went.
	third := second.with(&policy.Changes{
		Changed: map[accesstypes.PolicyScope]time.Time{global: at(1), tenant1Policy: at(4), tenant2Policy: at(5)},
		Places:  map[accesstypes.PolicyScope]*policy.Records{tenant2Policy: {}},
	})
	if _, ok := third.places[tenant2Policy]; ok || len(third.places) != 2 {
		t.Errorf("the places held after tenant2's last row went = %v, want global and tenant1", third.places)
	}

	// A whole answer replaces everything.
	whole := third.with(&policy.Changes{
		Changed: map[accesstypes.PolicyScope]time.Time{tenant2Policy: at(6)},
		Places:  map[accesstypes.PolicyScope]*policy.Records{tenant2Policy: placeRows(tenant2Policy, "eve")},
		Whole:   true,
	})
	if len(whole.places) != 1 || whole.places[tenant2Policy] == nil || len(whole.changed) != 1 {
		t.Errorf("after a whole answer: places %v, changed %v, want tenant2's alone", whole.places, whole.changed)
	}

	// An answer that lists no changed row still leaves a source that is not nil, so the
	// next read is not taken for a first one.
	if empty := newPolicySource(&policy.Changes{Whole: true}); empty.changed == nil {
		t.Error("a source made from an answer with no changed row holds nil")
	}

	// The rows joined are the rows the store's whole read gives, and are joined once.
	store := engineFakeStore(t)
	grantWidgets(t, store)
	if err := store.InsertUserRole(context.Background(), tenant2Policy, "fay", "Editor", accesstypes.Period{}, "", nil); err != nil {
		t.Fatalf("InsertUserRole() error = %v", err)
	}
	changes, err := store.ReadPolicyChanges(context.Background(), nil)
	if err != nil {
		t.Fatalf("ReadPolicyChanges() error = %v", err)
	}
	records, err := store.ReadPolicy(context.Background())
	if err != nil {
		t.Fatalf("ReadPolicy() error = %v", err)
	}
	source := newPolicySource(changes)
	if source.records().Hash() != records.Hash() {
		t.Error("records() does not join the rows ReadPolicy gives")
	}
	if first, again := source.records(), source.records(); first != again {
		t.Error("records() joined the rows again: they are joined once and kept")
	}
}
