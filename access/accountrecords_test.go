package access

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/impulseframework/impulse/access/internal/policy"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/accesstypes/condition"
)

// accountRecordsRelease is the release of the tests of a table whose rows each belong to
// one account: SavedFilters is one, of the crew auth, registered for List, Read, Create
// and Update and not Delete; Manifests is a table of the whole application that belongs
// to nobody.
type accountRecordsRelease struct {
	*stubCollection
}

func newAccountRecordsRelease() accountRecordsRelease {
	return accountRecordsRelease{stubCollection: &stubCollection{
		list: registry(
			"List", "SavedFilters", "List", "SavedFilters.name",
			"Read", "SavedFilters", "Read", "SavedFilters.name",
			"Create", "SavedFilters", "Create", "SavedFilters.name",
			"Update", "SavedFilters", "Update", "SavedFilters.name",
			"List", "Manifests", "List", "Tasks",
		),
		scopes: map[accesstypes.Resource]accesstypes.PermissionScope{
			"SavedFilters": accesstypes.GlobalPermissionScope, "SavedFilters.name": accesstypes.GlobalPermissionScope,
			"Manifests": accesstypes.GlobalPermissionScope,
		},
		attributes: map[string]accesstypes.AttributeType{
			"SavedFilters." + accountAttribute: accesstypes.AttributeTypeString,
			"SavedFilters.kind":                accesstypes.AttributeTypeString,
		},
		columns: []string{"SavedFilters." + accountAttribute, "SavedFilters.kind"},
	}}
}

func (accountRecordsRelease) AccountRecords(auth string) []accesstypes.Resource {
	if auth != "" && auth != fixtureAuth {
		return nil
	}

	return []accesstypes.Resource{"SavedFilters"}
}

// accountRecordsRoles is the role file of the tests, for the auth it names: FilterAuditor
// lists every saved filter, ScopedAuditor lists the shared ones, and ManifestReader lists
// the manifests.
const accountRecordsRoles = `{
  "auth": "%s",
  "roles": {
    "global": [
      {"name": "FilterAuditor", "description": "Lists every saved filter.", "permissions": {"List": [{"resource": "SavedFilters", "fields": ["*"]}]}},
      {"name": "ScopedAuditor", "description": "Lists the shared saved filters.", "permissions": {"List": [{"resource": "SavedFilters", "fields": ["*"], "condition": "kind = 'shared'"}]}},
      {"name": "ManifestReader", "description": "Lists the manifests.", "permissions": {"List": [{"resource": "Manifests"}]}}
    ],
    "domain": [
      {"name": "Clerk", "description": "Lists the tasks.", "permissions": {"List": [{"resource": "Tasks"}]}}
    ]
  }
}`

// accountRecordsClient is a Client over store with the tests' release and role file,
// for the people of auth.
func accountRecordsClient(t *testing.T, store *fakeStore, collection PermissionCollection, auth string) *Client {
	t.Helper()
	client := newPolicyClient(t, store, collection, WithDefaultRoles(RoleFile(fmt.Sprintf(accountRecordsRoles, auth)), auth))
	if err := client.WaitReady(t.Context()); err != nil {
		t.Fatalf("WaitReady() error = %v", err)
	}

	return client
}

// TestClient_accountRecords pins what every account holds on its own rows of a table whose
// rows each belong to one account: List, Read, Create and Update on the table and on each
// of its fields, each the collection registers, under the one condition that the row's
// account is the person asking, held with no role in the whole application's scope and in
// no tenant; a global role's unconditional grant on the table settles it as granted; a
// global role on another table keeps its grants beside them; and a role is checked as it
// was, with none of them.
func TestClient_accountRecords(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	store := newFakeStore()
	for user, role := range map[accesstypes.User]accesstypes.Role{"sam": "FilterAuditor", "mia": "ManifestReader"} {
		if err := store.InsertUserRole(ctx, globalPolicy, user, role, accesstypes.Period{}, "", nil); err != nil {
			t.Fatalf("InsertUserRole(%s) error = %v", user, err)
		}
	}
	client := accountRecordsClient(t, store, newAccountRecordsRelease(), fixtureAuth)
	env := accesstypes.NewEnvironment()
	global := accesstypes.GlobalScope()
	own := []string{accountCondition}

	tests := []struct {
		name  string
		user  accesstypes.User
		scope accesstypes.Scope
		perm  accesstypes.Permission
		res   accesstypes.Resource
		want  string
		conds []string
	}{
		{name: "a person with no role lists their own rows", user: "dana", scope: global, perm: "List", res: "SavedFilters", want: "conditional", conds: own},
		{name: "a person with no role reads their own rows", user: "dana", scope: global, perm: "Read", res: "SavedFilters", want: "conditional", conds: own},
		{name: "a person with no role creates their own rows", user: "dana", scope: global, perm: "Create", res: "SavedFilters", want: "conditional", conds: own},
		{name: "a person with no role updates their own rows", user: "dana", scope: global, perm: "Update", res: "SavedFilters", want: "conditional", conds: own},
		{name: "a field of the table is the person's on their own rows", user: "dana", scope: global, perm: "Update", res: "SavedFilters.name", want: "conditional", conds: own},
		{name: "a permission the collection does not register gives nothing", user: "dana", scope: global, perm: "Delete", res: "SavedFilters", want: "denied"},
		{name: "in a tenant the person holds nothing of the table", user: "dana", scope: tenant1Scope, perm: "List", res: "SavedFilters", want: "denied"},
		{name: "a table that belongs to nobody gives nothing", user: "dana", scope: global, perm: "List", res: "Manifests", want: "denied"},
		{name: "a global role's unconditional grant settles it", user: "sam", scope: global, perm: "List", res: "SavedFilters", want: "granted"},
		{name: "a global role on another table keeps its grant", user: "mia", scope: global, perm: "List", res: "Manifests", want: "granted"},
		{name: "a global role on another table gains the person's own rows", user: "mia", scope: global, perm: "Read", res: "SavedFilters", want: "conditional", conds: own},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := decisionAt(t, client, env, tt.user, tt.scope, tt.perm, tt.res)
			if got.String() != tt.want {
				t.Fatalf("%s %s on %s in %s = %s, want %s", tt.user, tt.perm, tt.res, tt.scope, got, tt.want)
			}
			if !slices.Equal(tt.conds, conditionTexts(got)) {
				t.Errorf("the decision's conditions = %q, want %q", conditionTexts(got), tt.conds)
			}
		})
	}

	for _, role := range []accesstypes.Role{"ManifestReader", "FilterAuditor"} {
		decisions, err := client.CheckRoleResources(ctx, env, role, global, "Read", "SavedFilters")
		if err != nil {
			t.Fatalf("CheckRoleResources(%s) error = %v", role, err)
		}
		if got := decisions["SavedFilters"]; !got.IsDenied() {
			t.Errorf("CheckRoleResources(%s, Read, SavedFilters) = %s, want denied: a role holds none of a person's own rows", role, got)
		}
	}
	if got, err := client.CheckRole(ctx, env, "ManifestReader", global, "List"); err != nil || !got.IsDenied() {
		t.Errorf("CheckRole(ManifestReader, List) = (%s, %v), want denied", got, err)
	}
	if has, err := client.UserHasGrants(ctx, "dana", global); err != nil || has {
		t.Errorf("UserHasGrants(dana, global) = (%v, %v), want false: what every account holds is no foothold", has, err)
	}
	if has, err := client.UserHasGrants(ctx, "mia", global); err != nil || !has {
		t.Errorf("UserHasGrants(mia, global) = (%v, %v), want true", has, err)
	}
}

// TestClient_accountRecords_besideAnotherCondition pins where the condition every account
// holds sits in a decision that carries another: a person whose global role lists the
// table under a condition of its own is decided under both, the account's alternative
// among the decision's alternatives as its own text, on the table and on a field of it;
// the role itself is decided under its own condition alone.
func TestClient_accountRecords_besideAnotherCondition(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	store := newFakeStore()
	if err := store.InsertUserRole(ctx, globalPolicy, "ola", "ScopedAuditor", accesstypes.Period{}, "", nil); err != nil {
		t.Fatalf("InsertUserRole() error = %v", err)
	}
	client := accountRecordsClient(t, store, newAccountRecordsRelease(), fixtureAuth)
	env := accesstypes.NewEnvironment()
	global := accesstypes.GlobalScope()

	alternatives := func(t *testing.T, d accesstypes.Decision) []string {
		t.Helper()
		if !d.IsConditional() || len(d.ConditionGroups()) != 1 {
			t.Fatalf("decision = %s with %d condition groups, want conditional with one", d, len(d.ConditionGroups()))
		}
		var texts []string
		for _, alternative := range condition.Disjuncts(d.ConditionGroups()[0].Condition.Expr()) {
			texts = append(texts, alternative.String())
		}

		return texts
	}

	for _, res := range []accesstypes.Resource{"SavedFilters", "SavedFilters.name"} {
		got := alternatives(t, decisionAt(t, client, env, "ola", global, "List", res))
		if !slices.Contains(got, accountCondition) || len(got) != 2 {
			t.Errorf("ola's List on %s: the alternatives = %q, want two, one of them %q", res, got, accountCondition)
		}
	}

	decisions, err := client.CheckRoleResources(ctx, env, "ScopedAuditor", global, "List", "SavedFilters")
	if err != nil {
		t.Fatalf("CheckRoleResources() error = %v", err)
	}
	if got := alternatives(t, decisions["SavedFilters"]); slices.Contains(got, accountCondition) {
		t.Errorf("ScopedAuditor's List on SavedFilters: the alternatives = %q, want none of them %q", got, accountCondition)
	}
}

// TestClient_accountRecords_notListed pins that nobody holds the grants every account holds
// as a role: the roles of the whole application, what a person holds and the permissions a
// person is listed with name no such role and none of its grants.
func TestClient_accountRecords_notListed(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	store := newFakeStore()
	if err := store.InsertUserRole(ctx, globalPolicy, "mia", "ManifestReader", accesstypes.Period{}, "", nil); err != nil {
		t.Fatalf("InsertUserRole() error = %v", err)
	}
	client := accountRecordsClient(t, store, newAccountRecordsRelease(), fixtureAuth)
	manager := client.UserManager()

	roles, err := manager.Roles(ctx, globalPolicy)
	if err != nil {
		t.Fatalf("Roles() error = %v", err)
	}
	for _, role := range roles {
		if strings.HasPrefix(string(role.Name), "@") {
			t.Errorf("Roles(global) lists %q", role.Name)
		}
	}
	for _, user := range []accesstypes.User{"mia", "dana"} {
		held, err := manager.UserRolesHeld(ctx, user)
		if err != nil {
			t.Fatalf("UserRolesHeld(%s) error = %v", user, err)
		}
		for _, h := range held {
			if h.Role == accountRoleName {
				t.Errorf("UserRolesHeld(%s) lists %q", user, h.Role)
			}
		}
		listed, err := manager.UserPermissions(ctx, user, accesstypes.GlobalScope())
		if err != nil {
			t.Fatalf("UserPermissions(%s) error = %v", user, err)
		}
		for scope, perms := range listed {
			if _, ok := perms.Resources["SavedFilters"]; ok {
				t.Errorf("UserPermissions(%s) lists SavedFilters in %s: %v", user, scope, perms.Resources["SavedFilters"])
			}
		}
	}
}

// TestClient_accountRecords_otherCollections pins that a collection that marks no table
// compiles the snapshot it compiled before, and that a Client of another auth gives its
// people none of the auth's tables.
func TestClient_accountRecords_otherCollections(t *testing.T) {
	t.Parallel()

	env := accesstypes.NewEnvironment()
	global := accesstypes.GlobalScope()

	plain := accountRecordsClient(t, newFakeStore(), newAccountRecordsRelease().stubCollection, fixtureAuth)
	if got := decisionAt(t, plain, env, "dana", global, "List", "SavedFilters"); !got.IsDenied() {
		t.Errorf("a collection that marks no table: dana's List on SavedFilters = %s, want denied", got)
	}
	members := accountRecordsClient(t, newFakeStore(), newAccountRecordsRelease(), "members")
	if got := decisionAt(t, members, env, "dana", global, "List", "SavedFilters"); !got.IsDenied() {
		t.Errorf("a Client of another auth: dana's List on SavedFilters = %s, want denied", got)
	}

	release := newAccountRecordsRelease()
	defaults, err := compileDefaultRoles(release, nil, nil, fixtureAuth)
	if err != nil {
		t.Fatalf("compileDefaultRoles() error = %v", err)
	}
	marked, err := accountRecordGrants(defaults, release)
	if err != nil {
		t.Fatalf("accountRecordGrants() error = %v", err)
	}
	for _, g := range marked {
		if g.Subject != (policy.Subject{Kind: policy.SubjectRole, Name: string(accountRoleName)}) || g.Scope != globalPolicy || g.Condition != accountCondition {
			t.Errorf("a grant every account holds = %+v, want %s's, in the global scope, under %q", g, accountRoleName, accountCondition)
		}
	}
	if none, err := accountRecordGrants(defaults, release.stubCollection); err != nil || none != nil {
		t.Errorf("accountRecordGrants() of a collection that marks none = (%v, %v), want none", none, err)
	}
}
