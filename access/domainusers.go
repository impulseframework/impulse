// domainusers.go is what an application needs of the policy store to keep the table of
// each domain's users (<Prefix><Store>DomainUsers) in a transaction of its own: the rows a
// write of a role, a place in a group, a group's role or a role on a record writes with
// it, worked out by the rules the stores' own writes follow.

package access

import (
	"github.com/impulseframework/impulse/access/internal/policy"
	"github.com/impulseframework/impulse/accesstypes"
)

// DomainUser is one row of the table of each domain's users (<Prefix><Store>DomainUsers):
// one way a user belongs to a domain, with the period that way counts in. The columns of
// its key are Kind, Axis, Domain, User, Group, Role, Resource and Record, in that order,
// and a part of the key a way does not use is empty.
type DomainUser = policy.DomainUser

// DomainUserOf answers the row a user's own role writes, from the membership's key and
// its period: a role in one domain or in every domain makes the user one of its users,
// and a global role writes no row (false).
func DomainUserOf(key *MembershipKey, period accesstypes.Period) (DomainUser, bool) {
	return policy.DomainUserOf(key.Kind, key.Axis, key.Domain, key.User, key.Role, period)
}

// DomainUsersOfPlace answers the rows a person's place in a group writes, in the order of
// the table's key. kind, axis and domain are the columns of where the group is kept, as
// its row holds them, period is the place's, and roles are the roles the group holds, each
// with its period. A place in a group kept in one domain is one row there; a place in an
// application-wide group is one row for each role it holds in one domain or in every
// domain, with the period in which the role and the place both count.
func DomainUsersOfPlace(kind, axis, domain string, place *GroupMemberKey, period accesstypes.Period, roles map[GroupRoleKey]accesstypes.Period) []DomainUser {
	held := make([]policy.GroupRoleRow, 0, len(roles))
	for key, rolePeriod := range roles {
		held = append(held, groupRoleRow(&key, rolePeriod))
	}

	return policy.DomainUsersOfPlace(kind, axis, domain, &policy.GroupMember{Group: place.Group, User: place.User, Period: period}, held)
}

// DomainUsersOfGroupRole answers the rows a group's role writes, in the order of the
// table's key. kind, axis and domain are the columns of where the group is kept, period is
// the role's, and members are the people with a place in the group, each with the place's
// period. A role an application-wide group holds in one domain or in every domain is one
// row a member, with the period in which the role and the place both count; any other
// role of a group writes none.
func DomainUsersOfGroupRole(kind, axis, domain string, role *GroupRoleKey, period accesstypes.Period, members map[accesstypes.User]accesstypes.Period) []DomainUser {
	places := make([]policy.GroupMember, 0, len(members))
	for user, placePeriod := range members {
		places = append(places, policy.GroupMember{Group: role.Group, User: user, Period: placePeriod})
	}

	held := groupRoleRow(role, period)

	return policy.DomainUsersOfGroupRole(kind, axis, domain, &held, places)
}

// DomainUserOnRecord answers the row a person's role on a record writes, from the key of
// the role's row and its period: one row in the record's domain.
func DomainUserOnRecord(key *RecordMembershipKey, period accesstypes.Period) DomainUser {
	return policy.DomainUserOnRecord(key.Axis, key.Domain, key.Resource, key.Record, key.User, key.Role, period)
}

// groupRoleRow spells a group's role by its key and its period as the rules of the table
// take it.
func groupRoleRow(key *GroupRoleKey, period accesstypes.Period) policy.GroupRoleRow {
	return policy.GroupRoleRow{Group: key.Group, Kind: key.Kind, Axis: key.Axis, Domain: key.Domain, Role: key.Role, Period: period}
}
