// domainusers.go works out the rows of the table of each domain's users from the rows
// they follow: a person's own role, a place in a group, a group's role and a person's role
// on a record. Every writer of the table (the two stores and the generated identity store)
// takes its rows from here, so the three cannot disagree on who a domain's users are.

package policy

import (
	"slices"
	"strings"

	"github.com/impulseframework/impulse/accesstypes"
)

// DomainUser is one way a user belongs to a domain: a role of their own, a place in one of
// the domain's groups, a place in an application-wide group that holds a role there, or a
// role on one of the domain's records. The store keeps a row for each, with the period that
// way counts in, so one read answers who a domain's users are.
//
// Kind, Axis and Domain spell the domain in the stores' encoding of a scope: KindDomain
// for one domain, or KindEvery, with no domain, for a role held in every domain. The way is
// told by which of Group, Role and Resource are empty: a role of the user's own sets Role;
// a place in a group kept in the domain sets Group; a place in an application-wide group
// sets Group and the Role the group holds there; a role on a record sets Resource, Record
// and Role. A part of the key a way does not use is empty, never absent.
type DomainUser struct {
	Kind     string
	Axis     string
	Domain   string
	User     accesstypes.User
	Group    accesstypes.Group
	Role     accesstypes.Role
	Resource string
	Record   string
	// Period is when the way counts. Where a group's role and a place in the group meet
	// it is where both count, which may never be: the row is written all the same, and
	// never counts.
	Period accesstypes.Period
}

// GroupRoleRow is one role a group holds as the stores keep its row: the group, where the
// role is held in the stores' encoding of a scope, the role, and the period the group
// holds it for.
type GroupRoleRow struct {
	Group  accesstypes.Group
	Kind   string
	Axis   string
	Domain string
	Role   accesstypes.Role
	Period accesstypes.Period
}

// DomainUserOf answers the row a user's own role in the scope kind, axis and domain spell
// writes, with the role's period: a role in one domain or in every domain makes the user
// one of its users, and a global role writes no row (false).
func DomainUserOf(kind, axis, domain string, user accesstypes.User, role accesstypes.Role, period accesstypes.Period) (DomainUser, bool) {
	if !makesDomainUsers(kind) {
		return DomainUser{}, false
	}

	return DomainUser{Kind: kind, Axis: axis, Domain: domain, User: user, Role: role, Period: period}, true
}

// DomainUsersOfPlace answers the rows a user's place in a group writes. kind, axis and
// domain are where the group is kept, and roles the roles the group holds, each with its
// period. A place in a group kept in one domain is one row in that domain, with the
// place's period. A place in an application-wide group is one row for each role the group
// holds in one domain or in every domain, with the period in which the role and the place
// both count; its global roles write none.
func DomainUsersOfPlace(kind, axis, domain string, place *GroupMember, roles []GroupRoleRow) []DomainUser {
	if kind == KindDomain {
		return []DomainUser{{Kind: kind, Axis: axis, Domain: domain, User: place.User, Group: place.Group, Period: place.Period}}
	}
	if kind != KindGlobal {
		return nil
	}
	var rows []DomainUser
	for i := range roles {
		if row, ok := throughGroupRole(&roles[i], place); ok {
			rows = append(rows, row)
		}
	}
	sortDomainUsers(rows)

	return rows
}

// DomainUsersOfGroupRole answers the rows a group's role writes. kind, axis and domain
// are where the group is kept, and members the group's places, each with its period. A
// role in one domain or in every domain held by an application-wide group is one row for
// each member, with the period in which the role and the member's place both count. A
// global role writes none, and so does a group kept in one domain, whose members are its
// domain's users by their places.
func DomainUsersOfGroupRole(kind, axis, domain string, role *GroupRoleRow, members []GroupMember) []DomainUser {
	if kind != KindGlobal {
		return nil
	}
	var rows []DomainUser
	for i := range members {
		if row, ok := throughGroupRole(role, &members[i]); ok {
			rows = append(rows, row)
		}
	}
	sortDomainUsers(rows)

	return rows
}

// DomainUserOnRecord answers the row a user's role on a record writes: one row in the
// record's domain, naming the record's resource and key and the role, with the role's
// period.
func DomainUserOnRecord(axis, domain, resource, record string, user accesstypes.User, role accesstypes.Role, period accesstypes.Period) DomainUser {
	return DomainUser{Kind: KindDomain, Axis: axis, Domain: domain, User: user, Role: role, Resource: resource, Record: record, Period: period}
}

// throughGroupRole answers the row a place in an application-wide group writes for one
// role the group holds: the role's scope, the group and the role named, and the period in
// which the role and the place both count. A global role writes none.
func throughGroupRole(role *GroupRoleRow, place *GroupMember) (DomainUser, bool) {
	if !makesDomainUsers(role.Kind) {
		return DomainUser{}, false
	}

	return DomainUser{
		Kind: role.Kind, Axis: role.Axis, Domain: role.Domain,
		User: place.User, Group: role.Group, Role: role.Role,
		Period: role.Period.Intersect(place.Period),
	}, true
}

// makesDomainUsers reports whether a role held in the kind makes its holder one of a
// domain's users: a role in one domain or in every domain does, a global role does not.
func makesDomainUsers(kind string) bool {
	return kind == KindDomain || kind == KindEvery
}

// sortDomainUsers puts rows in the order of the table's key, so a writer writes them in a
// stable order.
func sortDomainUsers(rows []DomainUser) {
	slices.SortFunc(rows, func(a, b DomainUser) int {
		return cmpChain(
			strings.Compare(a.Kind, b.Kind),
			strings.Compare(a.Axis, b.Axis),
			strings.Compare(a.Domain, b.Domain),
			strings.Compare(string(a.User), string(b.User)),
			strings.Compare(string(a.Group), string(b.Group)),
			strings.Compare(string(a.Role), string(b.Role)),
			strings.Compare(a.Resource, b.Resource),
			strings.Compare(a.Record, b.Record),
		)
	})
}
