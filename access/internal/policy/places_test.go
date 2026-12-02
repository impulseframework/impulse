package policy

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse/accesstypes"
)

// The places the tests below hold rows in: the whole application, every tenant, and two
// tenants.
var (
	placeApp    = accesstypes.GlobalPolicyScope()
	placeEvery  = accesstypes.EveryDomainPolicyScope()
	placeAcme   = accesstypes.DomainPolicyScope("acme")
	placeGlobex = accesstypes.DomainPolicyScope("globex")
)

// placesRecords answers, as the rows of each place, a custom role with a grant and a
// person's membership in each of the four places; a group kept for the whole application
// with two members, a role in acme and a role in every tenant; a group kept in acme with one
// member and a role there; and a person's role and the first group's role on one record of
// globex. It answers the places' rows one by one; placesStore joins them in an order no place
// keeps.
func placesRecords() map[accesstypes.PolicyScope]*Records {
	custom := func(place accesstypes.PolicyScope, user accesstypes.User) *Records {
		return &Records{
			Roles:       []Role{{Scope: place, Name: "Custom"}},
			Grants:      []Grant{{Scope: place, Subject: Subject{Kind: SubjectRole, Name: "Custom"}, Perm: "Read", Resource: "Tasks"}},
			Memberships: []Membership{{Scope: place, Member: Subject{Kind: SubjectUser, Name: string(user)}, Role: "Custom"}},
		}
	}
	app := custom(placeApp, "ana")
	app.Groups = []Group{{ID: "staff", Scope: placeApp}}
	app.GroupMembers = []GroupMember{{Group: "staff", User: "ben"}, {Group: "staff", User: "cleo", Period: between(jan, mar)}}

	every := custom(placeEvery, "dan")
	every.Memberships = append(every.Memberships, Membership{Scope: placeEvery, Member: Subject{Kind: SubjectGroup, Name: "staff"}, Role: "Viewer"})

	acme := custom(placeAcme, "eve")
	acme.Memberships = append(acme.Memberships,
		Membership{Scope: placeAcme, Member: Subject{Kind: SubjectGroup, Name: "staff"}, Role: "Editor"},
		Membership{Scope: placeAcme, Member: Subject{Kind: SubjectGroup, Name: "acme-crew"}, Role: "Viewer"},
	)
	acme.Groups = []Group{{ID: "acme-crew", Scope: placeAcme}}
	acme.GroupMembers = []GroupMember{{Group: "acme-crew", User: "fay"}}

	record := accesstypes.NewRecordScope("globex", "Tasks", "t-1")
	globex := custom(placeGlobex, "gus")
	globex.RecordMemberships = []RecordMembership{
		{Scope: record, Member: Subject{Kind: SubjectUser, Name: "hal"}, Role: "Owner"},
		{Scope: record, Member: Subject{Kind: SubjectGroup, Name: "staff"}, Role: "Owner", Period: between(feb, apr)},
	}

	return map[accesstypes.PolicyScope]*Records{placeApp: app, placeEvery: every, placeAcme: acme, placeGlobex: globex}
}

// placesStore answers the rows of placesRecords as a store reads them: each table's rows
// together, the places in an order no place keeps (globex, acme, the whole application,
// every tenant), with one more member row whose group has no row.
func placesStore() *Records {
	places := placesRecords()
	store := &Records{}
	for _, place := range []accesstypes.PolicyScope{placeGlobex, placeAcme, placeApp, placeEvery} {
		held := places[place]
		store.Grants = append(store.Grants, held.Grants...)
		store.Memberships = append(store.Memberships, held.Memberships...)
		store.Roles = append(store.Roles, held.Roles...)
		store.Groups = append(store.Groups, held.Groups...)
		store.GroupMembers = append(store.GroupMembers, held.GroupMembers...)
		store.RecordMemberships = append(store.RecordMemberships, held.RecordMemberships...)
	}
	store.GroupMembers = append(store.GroupMembers, GroupMember{Group: "gone", User: "ivy"})

	return store
}

// allowScopes lets cmp read the places and records the rows are held in.
var allowScopes = cmp.AllowUnexported(accesstypes.PolicyScope{}, accesstypes.RecordScope{})

// rowCount answers how many rows of every table records holds.
func rowCount(records *Records) int {
	return len(records.Grants) + len(records.Memberships) + len(records.Roles) + len(records.Groups) + len(records.GroupMembers) + len(records.RecordMemberships)
}

func TestByPlace(t *testing.T) {
	t.Parallel()

	store := placesStore()
	got := ByPlace(store)
	if diff := cmp.Diff(placesRecords(), got, allowScopes); diff != "" {
		t.Errorf("ByPlace() (-want +got):\n%s", diff)
	}
	var placed int
	for _, held := range got {
		placed += rowCount(held)
	}
	// Every row but the member of the group that has no row is in exactly one place.
	if want := rowCount(store) - 1; placed != want {
		t.Errorf("ByPlace() placed %d rows, want %d: every row but the orphan member, once", placed, want)
	}

	for name, records := range map[string]*Records{"nil": nil, "no rows": {}} {
		if got := ByPlace(records); got == nil || len(got) != 0 {
			t.Errorf("ByPlace(%s) = %v, want an empty map that is not nil", name, got)
		}
	}
}

func TestJoin(t *testing.T) {
	t.Parallel()

	store := placesStore()
	places := ByPlace(store)
	// The store's rows less the member of the group that has no row, which belongs to no place.
	store.GroupMembers = store.GroupMembers[:len(store.GroupMembers)-1]
	if got, want := Join(places).Hash(), store.Hash(); got != want {
		t.Errorf("Join(ByPlace(r)).Hash() = %x, want r.Hash() = %x", got, want)
	}

	// The same content in a map filled in another order joins to the same slices.
	again := make(map[accesstypes.PolicyScope]*Records, len(places))
	keys := slices.SortedFunc(maps.Keys(places), CompareScopes)
	slices.Reverse(keys)
	for _, place := range keys {
		again[place] = places[place]
	}
	if diff := cmp.Diff(Join(places), Join(again), allowScopes); diff != "" {
		t.Errorf("Join() of two maps with the same content (-first +second):\n%s", diff)
	}

	if diff := cmp.Diff(&Records{}, Join(nil), allowScopes); diff != "" {
		t.Errorf("Join(nil) (-want +got):\n%s", diff)
	}
}

func TestMoved(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, time.December, 1, 15, 4, 5, 6000, time.UTC)
	later := at.Add(time.Microsecond)
	elsewhere := at.In(time.FixedZone("UTC-7", -7*60*60))

	tests := []struct {
		name          string
		held, changed map[accesstypes.PolicyScope]time.Time
		want          []accesstypes.PolicyScope
	}{
		{
			name:    "nothing held and two places listed answers both",
			changed: map[accesstypes.PolicyScope]time.Time{placeAcme: at, placeGlobex: at},
			want:    []accesstypes.PolicyScope{placeAcme, placeGlobex},
		},
		{
			name:    "the same values answer none",
			held:    map[accesstypes.PolicyScope]time.Time{placeAcme: at, placeGlobex: at},
			changed: map[accesstypes.PolicyScope]time.Time{placeAcme: at, placeGlobex: at},
		},
		{
			name:    "one value later answers that place",
			held:    map[accesstypes.PolicyScope]time.Time{placeAcme: at, placeGlobex: at},
			changed: map[accesstypes.PolicyScope]time.Time{placeAcme: at, placeGlobex: later},
			want:    []accesstypes.PolicyScope{placeGlobex},
		},
		{
			name:    "a place held that is no longer listed answers that place",
			held:    map[accesstypes.PolicyScope]time.Time{placeAcme: at, placeGlobex: at},
			changed: map[accesstypes.PolicyScope]time.Time{placeAcme: at},
			want:    []accesstypes.PolicyScope{placeGlobex},
		},
		{
			name:    "the same instant in two locations answers none",
			held:    map[accesstypes.PolicyScope]time.Time{placeAcme: at},
			changed: map[accesstypes.PolicyScope]time.Time{placeAcme: elsewhere},
		},
		{
			name:    "the answer is in CompareScopes order",
			held:    map[accesstypes.PolicyScope]time.Time{placeApp: at},
			changed: map[accesstypes.PolicyScope]time.Time{placeEvery: at, placeGlobex: at, placeAcme: at},
			want:    []accesstypes.PolicyScope{placeAcme, placeGlobex, placeEvery, placeApp},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := Moved(tt.held, tt.changed)
			if diff := cmp.Diff(tt.want, got, allowScopes); diff != "" {
				t.Errorf("Moved() (-want +got):\n%s", diff)
			}
		})
	}
}

func TestRecordPlace(t *testing.T) {
	t.Parallel()

	record := accesstypes.NewRecordScope("acme", "Tasks", "t-1")
	kind, axis, domain := ScopeColumns(RecordPlace(record))
	recordAxis, recordDomain, _, _ := RecordColumns(record)
	if kind != KindDomain || axis != recordAxis || domain != recordDomain {
		t.Errorf("ScopeColumns(RecordPlace(%v)) = (%q, %q, %q), want (%q, %q, %q)", record, kind, axis, domain, KindDomain, recordAxis, recordDomain)
	}
}
