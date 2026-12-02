package access

import (
	"maps"
	"sync"
	"time"

	"github.com/impulseframework/impulse/access/internal/policy"
	"github.com/impulseframework/impulse/accesstypes"
)

// policySource is the store's rows as the engine holds them: the rows of each place, and the
// value of each place's changed row the rows were read at (Store.ReadPolicyChanges). A
// source is never changed once made: a reload that read some places makes a new one (with),
// which shares the rows of every place it did not read, and each snapshot keeps the source
// it was compiled from, so the next reload asks the store for what moved since.
type policySource struct {
	// places are the rows of each place that has a row: a place whose last row went is
	// not in it.
	places map[accesstypes.PolicyScope]*policy.Records
	// changed is the value of each place's changed row the rows were read at: the held
	// values of the next read. Never nil, so only an engine with no snapshot hands the
	// store nil.
	changed map[accesstypes.PolicyScope]time.Time

	// joinOnce guards joined, every place's rows in one Records, joined on first use.
	joinOnce sync.Once
	joined   *policy.Records

	// keptOnce guards keptAt, where each group is kept (kept), and membersOnce guards
	// members, the member rows of each group not kept in one tenant (membersOf): each
	// built on first use.
	keptOnce    sync.Once
	keptAt      map[accesstypes.Group]accesstypes.PolicyScope
	membersOnce sync.Once
	members     map[accesstypes.Group][]policy.GroupMember
}

// newPolicySource is the source of a first or a whole read: the rows of every place the
// answer holds, and the changed rows it lists.
func newPolicySource(changes *policy.Changes) *policySource {
	places := make(map[accesstypes.PolicyScope]*policy.Records, len(changes.Places))
	for place, records := range changes.Places {
		if holdsRows(records) {
			places[place] = records
		}
	}

	return &policySource{places: places, changed: changedRows(changes)}
}

// with answers the source after a read that answered changes: the places answered take
// the rows read, a place answered with no row is dropped, and every other place keeps the
// rows it had, shared and not copied. A whole answer replaces everything
// (newPolicySource).
func (s *policySource) with(changes *policy.Changes) *policySource {
	if changes.Whole {
		return newPolicySource(changes)
	}
	places := maps.Clone(s.places)
	if places == nil {
		places = make(map[accesstypes.PolicyScope]*policy.Records, len(changes.Places))
	}
	for place, records := range changes.Places {
		if !holdsRows(records) {
			delete(places, place)

			continue
		}
		places[place] = records
	}

	return &policySource{places: places, changed: changedRows(changes)}
}

// records answers every place's rows in one Records (policy.Join), joined once on first
// use and kept: the rows a snapshot of the source compiles from.
func (s *policySource) records() *policy.Records {
	s.joinOnce.Do(func() {
		s.joined = policy.Join(s.places)
	})

	return s.joined
}

// kept answers where each group of every place is kept, by its id: what a place compiled
// alone reads of a group another place keeps.
func (s *policySource) kept() map[accesstypes.Group]accesstypes.PolicyScope {
	s.keptOnce.Do(func() {
		s.keptAt = make(map[accesstypes.Group]accesstypes.PolicyScope)
		for _, records := range s.places {
			for _, group := range records.Groups {
				s.keptAt[group.ID] = group.Scope
			}
		}
	})

	return s.keptAt
}

// membersOf answers the member rows of each group kept for the whole application, or
// anywhere but one tenant, by group: the people a group's role held in a tenant gives the
// role to, where the tenant's own rows do not hold them.
func (s *policySource) membersOf() map[accesstypes.Group][]policy.GroupMember {
	s.membersOnce.Do(func() {
		kept := s.kept()
		s.members = make(map[accesstypes.Group][]policy.GroupMember)
		for _, records := range s.places {
			for _, member := range records.GroupMembers {
				if _, inTenant := kept[member.Group].Domain(); inTenant {
					continue
				}
				s.members[member.Group] = append(s.members[member.Group], member)
			}
		}
	})

	return s.members
}

// changedRows answers the changed rows an answer lists, never nil.
func changedRows(changes *policy.Changes) map[accesstypes.PolicyScope]time.Time {
	changed := maps.Clone(changes.Changed)
	if changed == nil {
		changed = make(map[accesstypes.PolicyScope]time.Time)
	}

	return changed
}

// holdsRows reports whether records holds a row of any table.
func holdsRows(records *policy.Records) bool {
	if records == nil {
		return false
	}

	return len(records.Grants) > 0 || len(records.Memberships) > 0 || len(records.Roles) > 0 ||
		len(records.Groups) > 0 || len(records.GroupMembers) > 0 || len(records.RecordMemberships) > 0
}
