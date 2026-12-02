// places.go sorts a permission store's rows by the place each belongs to. A place is where
// the stores spell a row as held, (Kind, Axis, DomainId): the whole application, every
// tenant, or one tenant. A role, a grant, a role a person holds and a role a group holds
// belong to the scope their row names; a group belongs to the scope it is kept in; a
// person's place in a group belongs to that group's scope; a role on a record belongs to the
// record's tenant (RecordPlace). A store writes one changed row for each place a write
// touches, and an engine re-reads a place whose changed row moved, so both take a row's
// place from here.

package policy

import (
	"maps"
	"slices"
	"time"

	"github.com/impulseframework/impulse/accesstypes"
)

// PlacesReadApart is the most places a reader reads apart when an engine asks what changed;
// past it the reader reads the whole store. A place read apart is one read of each table, so
// many places read apart cost more than the whole store read once, and a server that sat
// idle while many tenants changed must still finish its read inside the engine's timeout.
const PlacesReadApart = 16

// Changes is a reader's answer to an engine that holds the store's rows by place. Changed is
// every place the table of changes lists, with the value its row holds. Places holds the
// rows of each place read: every place Moved answers, present even when it has no row left
// (an empty Records, never nil); or, when Whole is set, every place that has a row. Whole
// says the reader read the whole store, so what the engine held is replaced, not amended.
type Changes struct {
	Changed map[accesstypes.PolicyScope]time.Time
	Places  map[accesstypes.PolicyScope]*Records
	Whole   bool
}

// RecordPlace answers the place a role held on the record belongs to: the record's tenant.
func RecordPlace(at accesstypes.RecordScope) accesstypes.PolicyScope {
	return accesstypes.DomainPolicyScope(at.Domain())
}

// ByPlace answers each row of records under the place it belongs to, so a reader can hand an
// engine the rows of every place and the engine can replace one place's rows alone. A place
// with no row is not in the map. A member row whose group has no row among records.Groups
// belongs to no place and is left out: the compiler reads a group's members only through the
// group's own row. Rows keep the order they came in within a place. ByPlace(nil) and a
// Records with no rows answer an empty map, never nil.
func ByPlace(records *Records) map[accesstypes.PolicyScope]*Records {
	places := make(map[accesstypes.PolicyScope]*Records)
	if records == nil {
		return places
	}
	at := func(place accesstypes.PolicyScope) *Records {
		held, ok := places[place]
		if !ok {
			held = &Records{}
			places[place] = held
		}

		return held
	}

	for i := range records.Grants {
		held := at(records.Grants[i].Scope)
		held.Grants = append(held.Grants, records.Grants[i])
	}
	for i := range records.Memberships {
		held := at(records.Memberships[i].Scope)
		held.Memberships = append(held.Memberships, records.Memberships[i])
	}
	for _, role := range records.Roles {
		held := at(role.Scope)
		held.Roles = append(held.Roles, role)
	}
	kept := make(map[accesstypes.Group]accesstypes.PolicyScope, len(records.Groups))
	for _, group := range records.Groups {
		kept[group.ID] = group.Scope
		held := at(group.Scope)
		held.Groups = append(held.Groups, group)
	}
	for _, member := range records.GroupMembers {
		where, ok := kept[member.Group]
		if !ok {
			continue
		}
		held := at(where)
		held.GroupMembers = append(held.GroupMembers, member)
	}
	for i := range records.RecordMemberships {
		held := at(RecordPlace(records.RecordMemberships[i].Scope))
		held.RecordMemberships = append(held.RecordMemberships, records.RecordMemberships[i])
	}

	return places
}

// Join answers one Records of every row of every place, the places taken in CompareScopes
// order and each place's rows in the order held, so the same map always joins to the same
// slices: the rows an engine compiles from after it replaced the places that changed. Never
// nil.
func Join(places map[accesstypes.PolicyScope]*Records) *Records {
	joined := &Records{}
	for _, place := range slices.SortedFunc(maps.Keys(places), CompareScopes) {
		held := places[place]
		if held == nil {
			continue
		}
		joined.Grants = append(joined.Grants, held.Grants...)
		joined.Memberships = append(joined.Memberships, held.Memberships...)
		joined.Roles = append(joined.Roles, held.Roles...)
		joined.Groups = append(joined.Groups, held.Groups...)
		joined.GroupMembers = append(joined.GroupMembers, held.GroupMembers...)
		joined.RecordMemberships = append(joined.RecordMemberships, held.RecordMemberships...)
	}

	return joined
}

// Moved answers the places whose changed row is not the one held: a place changed lists with
// no value held or a value that is not the same instant, and a place held that changed no
// longer lists. They are the places a reader reads again. Sorted by CompareScopes; nil when
// none moved.
func Moved(held, changed map[accesstypes.PolicyScope]time.Time) []accesstypes.PolicyScope {
	var moved []accesstypes.PolicyScope
	for place, at := range changed {
		if was, ok := held[place]; !ok || !was.Equal(at) {
			moved = append(moved, place)
		}
	}
	for place := range held {
		if _, ok := changed[place]; !ok {
			moved = append(moved, place)
		}
	}
	slices.SortFunc(moved, CompareScopes)

	return moved
}
