package access

import (
	"regexp"

	"github.com/go-playground/errors/v5"
)

// DefaultTablePrefix leads a policy store's table names when no prefix is given, which
// keeps every access table contiguous in a sorted listing.
const DefaultTablePrefix = "Access"

var (
	// tablePrefixPattern keeps concatenated table names valid identifiers in both
	// supported stores without quoting (Spanner cannot quote its way around an invalid
	// identifier, and the two stores must accept the same names).
	tablePrefixPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*$`)
	tableStorePattern  = regexp.MustCompile(`^[A-Za-z0-9]*$`)
)

// Tables names the tables one policy store keeps: the custom roles, the memberships and
// the custom roles' grants, with the index the memberships are listed by user through,
// the groups of people with their members and the roles each group holds, the roles
// held on one record of a tenant, a person's and a group's, each domain's users, and when
// each place's permission rows last changed.
type Tables struct {
	Roles      string
	UserRoles  string
	RoleGrants string
	// UserRolesByUserID is the index on the memberships that leads with the user.
	UserRolesByUserID string
	// Groups are the groups of people, GroupMembers each person's place in one and
	// GroupRoles the roles a group holds.
	Groups       string
	GroupMembers string
	GroupRoles   string
	// GroupsByName is the unique index that holds a group's name to one group where the
	// group is kept, GroupMembersByUserID the index on the members that leads with the
	// user, and GroupRolesByScope the index on the groups' roles that leads with where a
	// role is held, as the memberships' key does.
	GroupsByName         string
	GroupMembersByUserID string
	GroupRolesByScope    string
	// RecordUserRoles are the roles people hold on one record of a tenant, and
	// RecordGroupRoles the roles groups hold on one, each keyed by the record first.
	// RecordUserRolesByUserID is the index on a person's that leads with the user, and
	// RecordGroupRolesByGroupID the index on a group's that leads with the group.
	RecordUserRoles           string
	RecordGroupRoles          string
	RecordUserRolesByUserID   string
	RecordGroupRolesByGroupID string
	// DomainUsers holds one row for each way a person belongs to a domain, with the
	// period that way counts in (DomainUser).
	DomainUsers string
	// PolicyChanges holds one row for each place a permission row is held, with when a
	// row of that place last changed: every write of a permission row writes it in the same
	// transaction, and an engine re-reads only the places whose row changed.
	PolicyChanges string
}

// TablesWithPrefix answers the names of the policy store kept under prefix and store:
// {prefix}{store}Roles, {prefix}{store}UserRoles and {prefix}{store}RoleGrants, and
// {prefix}{store}Groups, {prefix}{store}GroupMembers and {prefix}{store}GroupRoles, and
// {prefix}{store}RecordUserRoles and {prefix}{store}RecordGroupRoles, and
// {prefix}{store}DomainUsers and {prefix}{store}PolicyChanges. It is the one rule both
// stores name their tables by, exported so whatever else names them (an application's
// migrations, the code generator declaring the management resources over them) cannot
// spell them another way. An application with several independent policy stores in one
// database gives each its own store name; the default is the empty name.
func TablesWithPrefix(prefix, store string) (Tables, error) {
	if !tablePrefixPattern.MatchString(prefix) {
		return Tables{}, errors.Newf("invalid table prefix %q: must match %s", prefix, tablePrefixPattern)
	}
	if !tableStorePattern.MatchString(store) {
		return Tables{}, errors.Newf("invalid store name %q: must match %s", store, tableStorePattern)
	}
	base := prefix + store

	return Tables{
		Roles:             base + "Roles",
		UserRoles:         base + "UserRoles",
		RoleGrants:        base + "RoleGrants",
		UserRolesByUserID: base + "UserRolesByUserId",

		Groups:               base + "Groups",
		GroupMembers:         base + "GroupMembers",
		GroupRoles:           base + "GroupRoles",
		GroupsByName:         base + "GroupsByName",
		GroupMembersByUserID: base + "GroupMembersByUserId",
		GroupRolesByScope:    base + "GroupRolesByScope",

		RecordUserRoles:           base + "RecordUserRoles",
		RecordGroupRoles:          base + "RecordGroupRoles",
		RecordUserRolesByUserID:   base + "RecordUserRolesByUserId",
		RecordGroupRolesByGroupID: base + "RecordGroupRolesByGroupId",

		DomainUsers:   base + "DomainUsers",
		PolicyChanges: base + "PolicyChanges",
	}, nil
}
