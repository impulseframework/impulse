package access

import (
	"slices"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/access/internal/policy"
	"github.com/impulseframework/impulse/accesstypes"
)

// Tables whose rows each belong to one account in the compiled policy. Every account of
// the engine's auth holds its own rows of each such table with no role: the release's
// grants gain, for each table, what a global role would carry had its role file granted
// List, Read, Create, Update and Delete on all of the table's fields under the condition
// that the row's account is the person asking, each permission the collection registers
// for the table. They are the grants of a role named @account, held in the global scope,
// whom nobody is a member of: in the global partition every person answers their own
// grants and that role's (snapshot.userGrants). The @ is outside the role name grammar,
// so no role a file declares or a store keeps can carry the name, and no listing of roles
// or of what a person holds shows it.

// accountRecords is what a permission collection answers beside PermissionCollection
// when it marks tables whose rows each belong to one account.
type accountRecords interface {
	// AccountRecords lists, sorted, the tables of the whole application whose rows each
	// belong to one account of auth, as the auth's package names it. An empty auth lists
	// every such table.
	AccountRecords(auth string) []accesstypes.Resource
}

// accountRoleName is the name the snapshot holds the grants every account holds on its
// own rows under.
const accountRoleName accesstypes.Role = "@account"

// accountAttribute is the attribute of a table whose rows each belong to one account
// that names the account a row belongs to: resource.AccountAttribute's text.
const accountAttribute = "held_account"

// accountCondition is the condition every account's grant on its own rows carries: the
// row's account is the person asking. It is resource.AccountCondition's text.
const accountCondition = accountAttribute + " = subject"

// accountPermissions are the permissions every account holds on its own rows, each where
// the collection registers it for the table.
var accountPermissions = []accesstypes.Permission{
	accesstypes.List, accesstypes.Read, accesstypes.Create, accesstypes.Update, accesstypes.Delete,
}

// markedAccountRecords lists the tables store marks as ones whose rows each belong to one
// account of auth, none for a collection that does not answer.
func markedAccountRecords(store PermissionCollection, auth string) []accesstypes.Resource {
	marker, ok := store.(accountRecords)
	if !ok {
		return nil
	}

	return marker.AccountRecords(auth)
}

// accountRecordGrants renders the grants every account of the engine's auth holds on its
// own rows: for each table the collection marks for the auth, and each of the account
// permissions the collection registers for it, a grant on all of the table's fields under
// accountCondition, expanded as a global role's grant of the role file is, held by
// accountRoleName in the global scope. A collection that marks none gives none.
func accountRecordGrants(defaults *defaultRoles, collection PermissionCollection) ([]policy.Grant, error) {
	records := markedAccountRecords(collection, defaults.authName())
	if len(records) == 0 {
		return nil, nil
	}
	listed := collection.List()
	role := &Role{Name: accountRoleName, Permissions: make(map[accesstypes.Permission][]Grant)}
	for _, perm := range accountPermissions {
		for _, res := range records {
			if !slices.Contains(listed[perm], res) {
				continue
			}
			role.Permissions[perm] = append(role.Permissions[perm], Grant{Resource: res, Fields: []accesstypes.Tag{allFields}, Condition: accountCondition})
		}
	}
	set, err := expandRoleGrants(collection, role, accesstypes.GlobalPermissionScope)
	if err != nil {
		return nil, errors.Wrap(err, "the grants every account holds on its own rows")
	}

	return grantRecords(accesstypes.GlobalPolicyScope(), accountRoleName, set), nil
}

// joinAccountGrants gives every person of the global partition the grants every account
// holds on its own rows (accountRoleName's), merged once with each person's own grants
// there. It adds no person to the partition: one it holds no entry for answers the
// account grants alone (userGrants). It replaces what it joined before, so a snapshot
// whose global partition is compiled again joins it again (rebuilt).
func (s *snapshot) joinAccountGrants() {
	s.accountGrants = s.global.roleGrants[accountRoleName]
	s.accountUserGrants = nil
	if len(s.accountGrants) == 0 {
		return
	}
	s.accountUserGrants = make(map[accesstypes.User]grantMap, len(s.global.userGrants))
	for user, own := range s.global.userGrants {
		s.accountUserGrants[user] = mergeGrants([]grantMap{own, s.accountGrants})
	}
}
