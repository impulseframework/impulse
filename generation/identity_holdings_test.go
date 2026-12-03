package generation

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/accesstypes"
)

// listedRolesColumn is the Roles column of the whole application's list of the accounts,
// in the file's query: from the start of the array to its alias.
func listedRolesColumn(t *testing.T, listed string) string {
	t.Helper()

	start := strings.Index(listed, "  ARRAY(\n    SELECT DISTINCT hr.Line")
	end := strings.Index(listed, ") AS Roles")
	if start < 0 || end < start {
		t.Fatalf("the accounts' query holds no Roles column read over the lines:\n%s", listed)
	}

	return listed[start:end]
}

// losingSQL is the count of the people who lose a group's role, as a list of the roles
// groups hold selects it for the row read under r of the group read under g, over the
// fixture's Crew tables.
func losingSQL() string {
	gives := func(group, role string) string {
		return role + ".Role != 'SuperAdministrator' AND (" + group + ".Kind = 'global' OR (" + role + ".Kind = " + group + ".Kind AND " + role + ".Axis = " + group + ".Axis AND " + role + ".DomainId = " + group + ".DomainId))"
	}
	where := func(held string) string {
		return held + ".Axis = r.Axis AND ((" + held + ".Kind = r.Kind AND " + held + ".DomainId = r.DomainId) OR (r.Kind = 'domain' AND " + held + ".Kind = 'every'))"
	}

	return strings.Join([]string{
		"  (SELECT COUNT(*) FROM CrewGroupMembers lm",
		"   WHERE lm.GroupId = r.GroupId",
		"     AND " + countingSQL("lm"),
		"     AND " + countingSQL("r"),
		"     AND " + gives("g", "r"),
		"     AND NOT EXISTS (",
		"       SELECT 1 FROM CrewUserRoles lo",
		"       WHERE lo.UserId = lm.UserId AND lo.Role = r.Role",
		"         AND " + countingSQL("lo"),
		"         AND " + where("lo"),
		"     )",
		"     AND NOT EXISTS (",
		"       SELECT 1 FROM CrewGroupMembers lp",
		"       JOIN CrewGroupRoles lr ON lr.GroupId = lp.GroupId",
		"       JOIN CrewGroups lg ON lg.Id = lp.GroupId",
		"       WHERE lp.UserId = lm.UserId AND lr.Role = r.Role",
		"         AND " + countingSQL("lp"),
		"         AND " + countingSQL("lr"),
		"         AND " + where("lr"),
		"         AND " + gives("lg", "lr"),
		"         AND NOT (lr.GroupId = r.GroupId AND lr.Kind = r.Kind AND lr.Axis = r.Axis AND lr.DomainId = r.DomainId)",
		"     )",
		"  ) AS Losing",
	}, "\n")
}

// Test_prepareIdentity_holdings pins what an auth is written of what is held and why,
// for the whole application: the reason on the declaration over the memberships and on
// the method that gives a role, with the store's write of it; a person's roles as one
// list, a role of their own beside one that comes through a group, the group part of
// what names a row; the groups listed with how many people each has and the roles each holds,
// over what has not ended, which the whole application's methods name a group by; a
// group's roles with how many people lose each, counted among what counts now; the roles
// held for a set time with a reason; and the taking of a role with the two lists its
// form picks from. An auth whose directory writes its roles takes none and keeps no
// groups: its people's roles are one list all the same.
func Test_prepareIdentity_holdings(t *testing.T) {
	if !ownProcess(t) {
		return
	}

	// As Test_prepareIdentity: the working directory is the process's, no t.Parallel.
	t.Chdir(t.TempDir())

	r := identityFixtureGenerator(t, slices.Concat(crewEveryTable, crewGroupTables, membersIdentityTables, membersGroupTables)...)
	r.extraOutlets[1].auth = &outletAuth{importPath: membersAuthPath, methods: []AuthMethod{AzureMethod("directory").SyncsRoles()}}
	if err := r.prepareIdentity(); err != nil {
		t.Fatalf("prepareIdentity() error = %v", err)
	}

	requireLines(t, map[string][]string{
		"internal/crewresources/crew_user_roles.go": {"Reason    *string    `spanner:\"Reason\"`", "Reason is why the role was given"},
		"crewidentity/assign_crew_role.go": {
			"\t// Reason says why the role is given: one line of plain text, kept with the role and\n\t// shown wherever the person's roles are listed. Left out, the role carries none.\n\tReason *string\n}",
			"identity.RequestReason(m.Reason)",
		},
		"crewidentity/store.go": {
			"func (store) SetMembershipPeriod(ctx context.Context, txn resource.ReadWriteTransaction, key *access.MembershipKey, period accesstypes.Period, reason string) error {\n\tvar why *string\n\tif reason != \"\" {\n\t\twhy = &reason\n\t}",
			"SetStartsAt(period.StartPtr()).\n\t\tSetEndsAt(period.EndPtr()).\n\t\tSetReason(why)",
			"if row.Data.Reason != nil && *row.Data.Reason != \"\" {\n\t\t\tperiods.Reasons[key] = *row.Data.Reason\n\t\t}",
		},
		"internal/crewresources/crew_held_roles.go": {
			"// @virtual\n\t// @suppress(readHandler)\n\t// @outlet(default)\n\t// @order(Username asc, Role asc, GroupName asc)",
			"Username string       `spanner:\"Username\" index:\"true\" conditions:\"pii\"`",
			"// @primarykey\n\t\t// @roleOf(Crew)\n\t\tRole string `spanner:\"Role\" index:\"true\"`",
			"// @enumerate(CrewListedGroups)\n\t\t// @primarykey\n\t\tGroupID   string     `spanner:\"GroupId\"   index:\"true\"`",
			"Reason    *string    `spanner:\"Reason\"`",
			"  m.Role AS Role,\n  '' AS GroupId,\n  '' AS GroupName,",
			"  m.Reason AS Reason\nFROM CrewUserRoles m\nJOIN CrewSessionUsers u ON u.Id = m.UserId\nWHERE " + standingSQL("m") + "\nUNION ALL\nSELECT",
			"  h.Role AS Role,\n  h.GroupId AS GroupId,\n  h.GroupName AS GroupName,",
			"  CAST(NULL AS STRING) AS Reason\nFROM (` + crewUserGroupRoleQuery + `) h\n`",
		},
		"internal/crewresources/crew_user_group_roles.go": {
			"CreatedAt time.Time  `spanner:\"CreatedAt\"`",
			"  GREATEST(r.CreatedAt, m.CreatedAt) AS CreatedAt,\n",
		},
		"internal/crewresources/crew_listed_groups.go": {
			"// @virtual\n\t// @outlet(default)\n\t// @order(Name asc)",
			"// @primarykey\n\t\t// @attribute(group)\n\t\tID          impulse.UUID `spanner:\"Id\"          index:\"true\"`",
			"People      int64        `spanner:\"People\"`\n\t\t// @roleOf(Crew)\n\t\tRoles []string `spanner:\"Roles\"`",
			"  (SELECT COUNT(*) FROM CrewGroupMembers cm WHERE cm.GroupId = g.Id AND " + standingSQL("cm") + ") AS People,\n",
			// An application with no tenant record holds every role where its groups are kept.
			"  ARRAY(SELECT cr.Role FROM CrewGroupRoles cr WHERE cr.GroupId = g.Id AND " + standingSQL("cr") + " ORDER BY cr.Role) AS Roles\nFROM CrewGroups g\n`",
		},
		// The accounts with what each holds: the account's columns, the four a list filters
		// by, a line for each role the person holds as the one list of their roles has it,
		// read over the tables from the person's own memberships and the roles of the groups
		// the person has a place in, and the lock of an auth whose schema counts failed
		// sign-ins. An application with no tenant record holds every role in the whole
		// application: a line is the role's name, and the query joins no tenant. The count
		// of the browsers remembered for each account follows the lock
		// (Test_prepareIdentity_trustedDevices).
		"internal/crewresources/crew_listed_users.go": {
			"// @virtual\n\t// @outlet(default)\n\t// @order(Username asc)\n\t// @page(default: 25, max: 200)\n\t// @rowWord(account)\n\tCrewListedUser struct {",
			"// @primarykey\n\t\tID                     impulse.UUID `spanner:\"Id\"                     index:\"true\"`\n\t\tUsername               string       `spanner:\"Username\"               index:\"true\" conditions:\"pii\"`\n\t\tName                   *string      `spanner:\"Name\"                   index:\"true\"`\n\t\tEmail                  *string      `spanner:\"Email\"                  index:\"true\" conditions:\"pii\"`\n\t\tEmailVerifiedAt        *time.Time   `spanner:\"EmailVerifiedAt\"`",
			"// @roleOf(Crew)\n\t\tRoles          []string   `spanner:\"Roles\"`\n\t\tLockedUntil    *time.Time `spanner:\"LockedUntil\"`\n\t\tTrustedDevices int64      `spanner:\"TrustedDevices\"`\n\t}",
			"  u.LastSignInAt AS LastSignInAt,\n  ARRAY(\n    SELECT DISTINCT hr.Line AS Line\n    FROM (\n      SELECT o.Role AS Line\n      FROM CrewUserRoles o\n      WHERE o.UserId = u.Id AND " + standingSQL("o") + "\n" +
				"      UNION ALL\n      SELECT gl AS Line\n      FROM CrewGroupMembers gm, UNNEST(ARRAY(\n        SELECT r.Role FROM CrewGroupRoles r\n        WHERE r.GroupId = gm.GroupId\n          AND " + standingSQL("r") + "\n" +
				"          AND EXISTS (\n            SELECT 1 FROM CrewGroups hg\n" +
				"            WHERE hg.Id = gm.GroupId AND r.Role != 'SuperAdministrator' AND (hg.Kind = 'global' OR (r.Kind = hg.Kind AND r.Axis = hg.Axis AND r.DomainId = hg.DomainId))\n          )\n" +
				"  AND " + standingSQL("gm") + "\n  AND (r.EndsAt IS NULL OR gm.StartsAt IS NULL OR gm.StartsAt < r.EndsAt)\n  AND (gm.EndsAt IS NULL OR r.StartsAt IS NULL OR r.StartsAt < gm.EndsAt)\n" +
				"      )) AS gl\n      WHERE gm.UserId = u.Id\n    ) hr\n    ORDER BY Line\n  ) AS Roles,\n" +
				"  (SELECT MAX(la.LockedUntil) FROM CrewSessionSignInAttempts la\n   WHERE la.Name IN (u.NormalizedUsername, CONCAT('FIRST-PASSWORD:', u.Id), CONCAT('CODE-GUESS:', u.Id))\n     AND la.LockedUntil > CURRENT_TIMESTAMP()) AS LockedUntil,\n  (SELECT COUNT(*) FROM CrewSessionTrustedDevices td\n",
			"func (CrewListedUser) Subquery() (query string, params map[string]any) {\n\treturn crewListedUserQuery, nil\n}",
		},
		"internal/crewresources/crew_listed_group_roles.go": {
			"// @virtual\n\t// @suppress(readHandler)",
			"Losing    int64      `spanner:\"Losing\"`",
			"  r.EndsAt AS EndsAt,\n" + losingSQL() + "\nFROM CrewGroupRoles r\nJOIN CrewGroups g ON g.Id = r.GroupId\nWHERE " + standingSQL("r") + "\n`",
		},
		"internal/crewresources/crew_taken_roles.go": {
			"// @virtual\n\t// @suppress(readHandler)\n\t// @outlet(default)\n\t// @order(EndsAt desc, Username asc)",
			"Username string       `spanner:\"Username\" index:\"true\" conditions:\"pii\"`",
			"Reason   string     `spanner:\"Reason\"`",
			"Ended    bool       `spanner:\"Ended\"    index:\"true\"`",
			"  (m.EndsAt <= CURRENT_TIMESTAMP()) AS Ended\nFROM CrewUserRoles m\nJOIN CrewSessionUsers u ON u.Id = m.UserId\nWHERE m.EndsAt IS NOT NULL AND m.Reason IS NOT NULL AND m.Reason != ''\n`",
		},
		// With no tenant record the taking names no tenant: the role is the whole
		// application's.
		"crewidentity/take_crew_role.go": {
			"// @rpc\n// @outlet(default)\n// @answers(204)\n// @class(access)\ntype TakeCrewRole struct {\n\t// Role is the role taken",
			"// @attribute(role)\n\t// @enumerate(CrewTakeableRoles)\n\tRole string `validate:\"required\"`",
			"// @enumerate(CrewTakeLengths)\n\tLength string `validate:\"required\"`",
			"Reason string `validate:\"required\"`\n}",
			"scope := accesstypes.GlobalPolicyScope()\n\tif err := client.manager.TakeRole(ctx, txn, scope, accesstypes.Role(m.Role), identity.TakeLength(m.Length), m.Reason); err != nil {",
		},
		"crewidentity/crew_takeable_roles.go": {
			"// @computed\n// @suppress(readHandler)\n// @outlet(default)\n// @order(Name asc)\n// @rowWord(role)\ntype CrewTakeableRole struct {",
			"roles, err := client.manager.RolesToTake(ctx, AssignCrewRole{}.Method(), false)",
		},
		"crewidentity/crew_take_lengths.go": {
			"// @order(Minutes asc)\n// @rowWord(length of time, plural: lengths of time)\ntype CrewTakeLength struct {\n\t// @primarykey\n\tName    string `spanner:\"Name\"`\n\tMinutes int64  `spanner:\"Minutes\"`",
			"for _, length := range identity.TakeLengths() {",
		},
		// The taking is judged as the role given directly, so the client is handed the role
		// file's answers.
		"crewidentity/client.go": {"identity.WithRoleGrants(grants{})"},
		// A directory writes the Members auth's roles: a person's roles are one list, with
		// no group to come through and nothing taken by hand.
		"internal/membersresources/members_held_roles.go": {
			"  m.Reason AS Reason\nFROM MembersUserRoles m\nJOIN MembersSessionUsers u ON u.Id = m.UserId\nWHERE " + standingSQL("m") + "\n`",
		},
	})
	// The lines are read over the tables: the query takes no list of the roles held in
	// (its comment names the list, which it is held to), and the column joins nothing, so
	// the database reads the roles of the person's own groups alone.
	accounts := readTreeFile(t, "internal/crewresources/crew_listed_users.go")
	if column := listedRolesColumn(t, accounts); strings.Contains(accounts, "` + crewHeldRoleQuery + `") || strings.Contains(column, " JOIN ") {
		t.Errorf("the accounts' lines take the one list of the roles held in, or join a table:\n%s", accounts)
	}
	// The Members auth's schema holds no sign-in attempts table: its accounts carry no lock.
	if listed := readTreeFile(t, "internal/membersresources/members_listed_users.go"); !strings.Contains(listed, "  ) AS Roles\nFROM MembersSessionUsers u\n`") || strings.Contains(listed, "LockedUntil") {
		t.Errorf("the Members auth's accounts are not listed with their roles alone, and its schema counts no failed sign-in:\n%s", listed)
	}
	// With no tenant record no tenant manages an account: the accounts say nothing of who
	// does, and the whole application has no list of the sign-in identities beside the
	// table's own.
	if listed := readTreeFile(t, "internal/crewresources/crew_listed_users.go"); strings.Contains(listed, "ManagedByTenant") || strings.Contains(listed, "ManagingTenant") {
		t.Errorf("the accounts of an application with no tenant record say who manages each:\n%s", listed)
	}
	if got := identitySource(t, "internal/crewresources/crew_listed_identities.go"); got != "" {
		t.Errorf("crew_listed_identities.go is written, and the application has no tenant record:\n%s", got)
	}
	if held := readTreeFile(t, "internal/membersresources/members_held_roles.go"); strings.Contains(held, "UNION ALL") || strings.Contains(held, "@enumerate") {
		t.Errorf("the Members auth's one list of roles reads roles through a group or links to one, and the auth keeps none:\n%s", held)
	}
	for _, file := range identityTreeFiles(t, "pkg/identity") {
		for _, taken := range []string{"members_taken_roles", "take_members_role", "members_takeable_roles", "members_take_lengths", "members_listed_group"} {
			if strings.Contains(file, taken) {
				t.Errorf("%s is written, and a directory writes the Members auth's roles: nobody takes one by hand and it keeps no groups", file)
			}
		}
	}
	// The whole application's methods name a group by the list a page shows.
	for _, file := range []string{"add_crew_group_member.go", "give_crew_group_role.go", "describe_crew_group.go", "delete_crew_group.go"} {
		if content := readTreeFile(t, "crewidentity/"+file); !strings.Contains(content, "// @target(CrewListedGroup)\n\tGroupID") {
			t.Errorf("crewidentity/%s does not name its group by a row of CrewListedGroup:\n%s", file, content)
		}
	}
}

// Test_prepareIdentity_listedRoleGrants pins the list of the custom roles' grants a page
// reads: a computed list in the methods package, keyed by the whole grant as the role
// grants table is, each row with the permission engine's word on it, the engine asked of
// every row read in one call. The table's own declaration loses its list route, and says
// which list is its rows'. An auth whose schema holds no grants table is written no such
// list.
func Test_prepareIdentity_listedRoleGrants(t *testing.T) {
	if !ownProcess(t) {
		return
	}

	// As Test_prepareIdentity: the working directory is the process's, no t.Parallel.
	t.Chdir(t.TempDir())

	r := identityFixtureGenerator(t, slices.Concat(crewEveryTable, membersIdentityTables)...)
	if err := r.prepareIdentity(); err != nil {
		t.Fatalf("prepareIdentity() error = %v", err)
	}

	listed := identitySource(t, "crewidentity/crew_listed_role_grants.go")
	assertContains(t, "crewidentity/crew_listed_role_grants.go", listed, []string{
		"// @computed\n// @suppress(readHandler)\n// @outlet(default)\n// @order(Role asc)\n// @page(default: 25, max: 200)\n// @rowWord(role grant)\ntype CrewListedRoleGrant struct {",
		"// @primarykey\n Kind string `spanner:\"Kind\"`\n" +
			" // @primarykey\n Axis string `spanner:\"Axis\"`\n" +
			" // @primarykey\n DomainID string `spanner:\"DomainId\"`\n" +
			" // @primarykey\n Role string `spanner:\"Role\"`\n" +
			" // @primarykey\n Permission string `spanner:\"Permission\"`\n" +
			" // @primarykey\n ResourceName string `spanner:\"Resource\"`\n" +
			" // @primarykey\n Field string `spanner:\"Field\"`\n" +
			" // @primarykey\n Condition string `spanner:\"Condition\"`\n" +
			" UpdatedAt time.Time `spanner:\"UpdatedAt\"`\n" +
			" Skipped string `spanner:\"Skipped\"`\n}",
		"func (CrewListedRoleGrant) Resource() accesstypes.Resource {\n return \"CrewListedRoleGrants\"\n}",
		"func ListCrewListedRoleGrant(ctx context.Context, _ *resource.QuerySet[CrewListedRoleGrant], reader resource.Client, client *Client) iter.Seq2[*CrewListedRoleGrant, error] {",
		// Every row of the table, its nine columns, with no filter.
		"crewresources.NewCrewRoleGrantQuery().\n AddColumns(crewresources.NewCrewRoleGrantColumns().Kind().Axis().DomainID().Role().Permission().ResourceName().Field().Condition().UpdatedAt())",
		"for row, err := range query.List(ctx, reader) {",
		"yield(nil, errors.Wrap(err, \"crewresources.CrewRoleGrantQuery.List()\"))",
		// The engine is asked of all of them at once, and each row carries its answer.
		"if len(grants) == 0 {\n return\n }\n skipped, err := client.manager.SkippedStoredGrants(grants)",
		"yield(nil, errors.Wrap(err, \"identity.Manager.SkippedStoredGrants()\"))",
		"row.Skipped = skipped[i]",
	}, nil)
	if keys := strings.Count(listed, "// @primarykey"); keys != 8 {
		t.Errorf("crewidentity/crew_listed_role_grants.go declares %d keys, want the 8 of the whole grant:\n%s", keys, listed)
	}

	table := identitySource(t, "internal/crewresources/crew_role_grants.go")
	assertContains(t, "internal/crewresources/crew_role_grants.go", table, []string{
		"// @resource\n // @suppress(listHandler)\n // @suppress(readHandler)\n // @suppress(patchHandler)\n",
		"// here changes one. No route lists the table: CrewListedRoleGrant is the list of\n // its rows, which says of each whether its role holds it.\n",
	}, nil)

	for _, file := range identityTreeFiles(t, "pkg/identity") {
		if strings.Contains(file, "members_listed_role_grant") {
			t.Errorf("%s is written, and the schema holds no grants table of the Members auth", file)
		}
	}
}

// Test_prepareIdentity_holdings_noGroups pins what an auth that keeps no groups is
// written of what is held, where the application gives the roles by hand and its schema
// holds no group tables: no list of the groups with what each holds and none of a
// group's roles with who loses each, a person's roles as one list that names no group to
// come through, and the taking of a role all the same.
func Test_prepareIdentity_holdings_noGroups(t *testing.T) {
	if !ownProcess(t) {
		return
	}

	// As Test_prepareIdentity: the working directory is the process's, no t.Parallel.
	t.Chdir(t.TempDir())

	r := identityFixtureGenerator(t, slices.Concat(crewEveryTable, membersIdentityTables)...)
	if err := r.prepareIdentity(); err != nil {
		t.Fatalf("prepareIdentity() error = %v", err)
	}

	for _, file := range identityTreeFiles(t, "pkg/identity") {
		if strings.Contains(file, "listed_group") {
			t.Errorf("%s is written, and the schema holds no group tables: neither auth keeps groups", file)
		}
	}
	if held := readTreeFile(t, "internal/crewresources/crew_held_roles.go"); strings.Contains(held, "UNION ALL") || strings.Contains(held, "@enumerate") {
		t.Errorf("the Crew auth's one list of roles reads roles through a group or links to one, and the auth keeps none:\n%s", held)
	}
	// The accounts' lines are the person's own memberships alone.
	if column := listedRolesColumn(t, readTreeFile(t, "internal/crewresources/crew_listed_users.go")); !strings.Contains(column, "      WHERE o.UserId = u.Id AND "+standingSQL("o")+"\n    ) hr\n") ||
		strings.Contains(column, "UNION ALL") || strings.Contains(column, "GroupMembers") {
		t.Errorf("the Crew auth's accounts read their lines through a group, and the auth keeps none:\n%s", column)
	}
	// The comment of the accounts' query says the same, and speaks of no group.
	if listed := readTreeFile(t, "internal/crewresources/crew_listed_users.go"); !strings.Contains(listed, "// memberships, and are the lines crewHeldRoleQuery makes for the person.\nconst crewListedUserQuery = `") ||
		strings.Contains(listed, "groups the person has a place in") {
		t.Errorf("the comment of the Crew auth's accounts' query speaks of groups, and the auth keeps none:\n%s", listed)
	}
	requireLines(t, map[string][]string{
		"internal/crewresources/crew_held_roles.go": {"  m.Reason AS Reason\nFROM CrewUserRoles m\nJOIN CrewSessionUsers u ON u.Id = m.UserId\nWHERE " + standingSQL("m") + "\n`"},
		"crewidentity/take_crew_role.go":            {"Reason string `validate:\"required\"`\n}"},
	})
}

// Test_prepareIdentity_holdings_tenant pins the same for an application with a tenant
// record: a tenant has one list of the roles held there, a list of its own beside the
// roles people hold themselves, a row named by its person, its role and the group it
// comes through and never read by its key alone, which the tenant's removal names its
// row by and refuses for a role that comes through a group; the tenant's roles carry the
// reason each was given for; a tenant's groups carry what each holds, and its groups' roles how many people lose each; the
// whole application's list of groups says where a role is held when that is not where
// the group is kept, in the application's word for a tenant; and the taking names the
// tenant and picks from the roles that exist in every one.
func Test_prepareIdentity_holdings_tenant(t *testing.T) {
	if !ownProcess(t) {
		return
	}

	// As Test_prepareIdentity: the working directory is the process's, no t.Parallel.
	t.Chdir(t.TempDir())

	r := identityFixtureGenerator(t, slices.Concat(crewEveryTable, crewGroupTables, membersIdentityTables)...)
	r.resource = "pkg/resources"
	r.tableMap["Ships"] = shipsTable()
	writeResourcesPackage(t, "pkg/resources", map[string]string{"ships.go": shipTenantSource})
	if err := r.prepareIdentity(); err != nil {
		t.Fatalf("prepareIdentity() error = %v", err)
	}

	requireLines(t, map[string][]string{
		"internal/crewresources/crew_ship_held_roles.go": {
			"// @virtual\n\t// @suppress(readHandler)\n\t// @permissionScope(domain)\n",
			"Username string       `spanner:\"Username\" index:\"true\" conditions:\"pii\"`",
			"// @primarykey\n\t\t// @attribute(role)\n\t\t// @roleOf(Crew)\n\t\tRole string `spanner:\"Role\" index:\"true\"`",
			"// @primarykey\n\t\tGroupID     string `spanner:\"GroupId\"     index:\"true\"`\n\t\tGroupName   string `spanner:\"GroupName\"   index:\"true\"`\n\t\tGlobalGroup bool   `spanner:\"GlobalGroup\"`",
			// A row opens the page of a group the tenant keeps, and no other.
			"// @enumerate(CrewShipGroups)\n\t\tGroupPage string     `spanner:\"GroupPage\"`",
			"  o.Role AS Role,\n  o.EveryDomain AS EveryDomain,\n  '' AS GroupId,\n  '' AS GroupName,\n  FALSE AS GlobalGroup,\n  '' AS GroupPage,",
			"  o.Reason AS Reason\nFROM (` + crewShipUserRoleQuery + `) o\nUNION ALL\nSELECT",
			"  IF(h.GlobalGroup, '', h.GroupId) AS GroupPage,",
			"  h.Role AS Role,\n  h.EveryDomain AS EveryDomain,\n  h.GroupId AS GroupId,",
			"  CAST(NULL AS STRING) AS Reason\nFROM (` + crewShipUserGroupRoleQuery + `) h\n`",
		},
		// The tenant's own list of the roles people hold themselves stays as it was, a row
		// named by its person and its role, with the reason beside the period.
		"internal/crewresources/crew_ship_user_roles.go": {
			"// @primarykey\n\t\t// @attribute(role)\n\t\t// @roleOf(Crew)\n\t\tRole string `spanner:\"Role\" index:\"true\"`\n\t\t// @attribute(everyDomain)\n\t\tEveryDomain bool       `spanner:\"EveryDomain\" index:\"true\"`\n\t\tCreatedAt",
			"EndsAt      *time.Time `spanner:\"EndsAt\"`\n\t\tReason      *string    `spanner:\"Reason\"`\n\t}",
			"  t.EndsAt AS EndsAt,\n  t.Reason AS Reason\nFROM (",
		},
		"internal/crewresources/crew_ship_user_group_roles.go": {"  GREATEST(t.CreatedAt, m.CreatedAt) AS CreatedAt,\n"},
		"crewidentity/remove_crew_ship_role.go": {
			"// @target(CrewShipHeldRole, key: UserID)\n\tUserID impulse.UUID\n\t// @target(CrewShipHeldRole, key: Role)\n\tRole string `validate:\"required\"`",
			"// @target(CrewShipHeldRole, key: GroupID)\n\tGroupID string\n}",
			"const removeCrewShipRoleThroughGroup = \"That role comes to the person through a group, so it is not taken away from the person. Take the role away",
			"if m.GroupID != \"\" {\n\t\treturn httpio.NewBadRequestMessage(removeCrewShipRoleThroughGroup)",
		},
		"crewidentity/assign_crew_ship_role.go": {"\tReason *string\n}", "identity.RequestReason(m.Reason)"},
		"internal/crewresources/crew_ship_groups.go": {
			"People      int64     `spanner:\"People\"`\n\t\t// @roleOf(Crew)\n\t\tRoles []string `spanner:\"Roles\"`",
			"  (SELECT COUNT(*) FROM CrewGroupMembers cm WHERE cm.GroupId = g.Id AND " + standingSQL("cm") + ") AS People,\n",
			"      WHEN cr.Kind = g.Kind AND cr.Axis = g.Axis AND cr.DomainId = g.DomainId THEN cr.Role\n",
			"    WHERE cr.GroupId = g.Id AND " + standingSQL("cr") + "\n    ORDER BY cr.Role, cr.Kind, cr.DomainId\n  ) AS Roles\nFROM CrewGroups g\nWHERE g.Kind = 'domain' AND g.Axis = ''",
		},
		"internal/crewresources/crew_listed_groups.go": {
			"// @enumerate(Ships)\n\t\tDomainID",
			"      WHEN cr.Kind = 'every' THEN CONCAT(cr.Role, ' in every ship')\n      WHEN cr.Kind = 'domain' THEN CONCAT(cr.Role, ' in ship ', cr.DomainId)\n      ELSE CONCAT(cr.Role, ' for the whole application')\n    END\n    FROM CrewGroupRoles cr\n",
		},
		// A line of the whole application's accounts says where a role is held, in the words
		// the groups list uses, of a membership of the person's own and of a group's role;
		// the tenant record marks no name, so the line names the key and the column reads
		// no tenant.
		"internal/crewresources/crew_listed_users.go": {
			"    SELECT DISTINCT hr.Line AS Line\n    FROM (\n      SELECT CASE WHEN o.Kind = 'every' THEN CONCAT(o.Role, ' in every ship') WHEN o.Kind = 'domain' THEN CONCAT(o.Role, ' in ship ', o.DomainId) ELSE o.Role END AS Line\n      FROM CrewUserRoles o\n",
			"        SELECT CASE WHEN r.Kind = 'every' THEN CONCAT(r.Role, ' in every ship') WHEN r.Kind = 'domain' THEN CONCAT(r.Role, ' in ship ', r.DomainId) ELSE r.Role END FROM CrewGroupRoles r\n",
		},
		"internal/crewresources/crew_ship_group_roles.go": {
			"Losing    int64      `spanner:\"Losing\"`",
			"  r.EndsAt AS EndsAt,\n" + losingSQL() + "\nFROM CrewGroups g\nJOIN CrewGroupRoles r ON r.GroupId = g.Id\n",
		},
		"crewidentity/take_crew_role.go": {
			"type TakeCrewRole struct {\n\t// Domain is the ship the role is taken in",
			"Domain string `validate:\"required\"`\n\t// Role is the role taken",
			"scope := accesstypes.DomainPolicyScope(accesstypes.Domain(m.Domain))\n\tif err := client.manager.TakeRole(ctx, txn, scope, accesstypes.Role(m.Role), identity.TakeLength(m.Length), m.Reason); err != nil {",
		},
		"crewidentity/crew_takeable_roles.go": {"a role that exists in every ship", "roles, err := client.manager.RolesToTake(ctx, AssignCrewRole{}.Method(), true)"},
		// The whole application's lists that say which tenant a row is held in point that id
		// to the tenant record, so a list shows the tenant by its name (as the list of groups
		// does for the tenant a group is kept in, above).
		"internal/crewresources/crew_held_roles.go":         {"// @primarykey\n\t\t// @enumerate(Ships)\n\t\tDomainID string"},
		"internal/crewresources/crew_listed_group_roles.go": {"// @primarykey\n\t\t// @enumerate(Ships)\n\t\tDomainID string"},
		"internal/crewresources/crew_taken_roles.go":        {"// @primarykey\n\t\t// @enumerate(Ships)\n\t\tDomainID string"},
		"internal/crewresources/crew_user_group_roles.go":   {"// @primarykey\n\t\t// @enumerate(Ships)\n\t\tDomainID string"},
		"internal/crewresources/crew_session_mail_links.go": {"// @enumerate(Ships)\n\t\tTenantID"},
	})
	if column := listedRolesColumn(t, readTreeFile(t, "internal/crewresources/crew_listed_users.go")); strings.Contains(column, "Ships") {
		t.Errorf("the accounts' lines read the ships' table, and the ship record marks no name:\n%s", column)
	}
}

// Test_prepareIdentity_whoManagesEachAccount pins what the whole application's lists say
// of who manages each account, where the application has a tenant record: the accounts'
// list carries the two facts after its own columns, each under its attribute and a
// filter key, ManagedByTenant read off ManagingTenant, and ManagingTenant the tenant
// whose list says ManagedHere on the person's row, worked out from one read of each kind
// of row the person holds (the memberships, the places in groups, the roles on records
// and, where the tenant record declares a directory and the auth keeps identities, the
// identities with the directories each signs in through), never asked of each tenant;
// the tenants' own lists keep their facts. The sign-in identities are a list of their own
// with the same two facts, written only where the schema holds the identities, and
// answering TenantsToEnter where the record declares the directory-only switch. The
// accounts' ManagingTenant points to the tenant record where every outlet of the auth's
// management serves it, so the list carries the tenant's name; the identities' points to
// nothing. Both lists declare the sort-filter query ManagingTenantsQuery, on the
// account's key, mark the two facts for it, and give it: who manages every account, a row
// for each, which a list joins in place of the column worked out for each account. The
// list's own query keeps the column.
func Test_prepareIdentity_whoManagesEachAccount(t *testing.T) { //nolint:tparallel // ownProcess: the subtests run one after another, in the one working directory of the test's own process
	if !ownProcess(t) {
		return
	}

	facts := "LockedUntil *time.Time `spanner:\"LockedUntil\"`\n" +
		" TrustedDevices int64 `spanner:\"TrustedDevices\"`\n" +
		" // @attribute(managedByTenant)\n // @usesSortFilterQuery(ManagingTenantsQuery)\n ManagedByTenant bool `spanner:\"ManagedByTenant\" index:\"true\"`\n" +
		" // @attribute(managingTenant)\n // @enumerate(Ships)\n // @usesSortFilterQuery(ManagingTenantsQuery)\n ManagingTenant *string `spanner:\"ManagingTenant\" index:\"true\"`\n }\n)"
	wrapped := "const crewListedUserQuery = `\nSELECT\n  *,\n  ManagingTenant IS NOT NULL AS ManagedByTenant\nFROM (\nSELECT\n  u.Id AS Id,\n"
	// The one tenant the person holds something in, nothing in a second and nothing wider,
	// once something they hold there has begun.
	heldInOne := "IF(COUNT(DISTINCT mh.Held) = 1 AND COUNTIF(mh.Wider) = 0, MIN(mh.HeldNow), NULL)"
	// The reads of what the person holds, each a row of the four columns: the memberships,
	// and the places in groups with each group's row unnested beside the place's. Each
	// tests the user and the period alone; the kind and the axis are told in the select.
	// Where the statement reads the directories, each ends with a Directory that is none.
	held := func(noDirectory string) string {
		return "    SELECT\n" +
			"      IF(mm.Kind = 'domain' AND mm.Axis = '', mm.DomainId, NULL) AS Held,\n" +
			"      IF(mm.Kind = 'domain' AND mm.Axis = '' AND " + countingSQL("mm") + ", mm.DomainId, NULL) AS HeldNow,\n" +
			"      (mm.Kind = 'global' OR (mm.Kind = 'every' AND mm.Axis = '')) AS Wider" + noDirectory + "\n" +
			"    FROM CrewUserRoles mm\n" +
			"    WHERE mm.UserId = u.Id AND " + standingSQL("mm") + "\n" +
			"    UNION ALL\n" +
			"    SELECT\n" +
			"      IF(mg.Kind = 'domain' AND mg.Axis = '', mg.DomainId, NULL) AS Held,\n" +
			"      IF(mg.Kind = 'domain' AND mg.Axis = '' AND " + countingSQL("mp") + ", mg.DomainId, NULL) AS HeldNow,\n" +
			"      (mg.Kind = 'global') AS Wider" + noDirectory + "\n" +
			"    FROM CrewGroupMembers mp, UNNEST(ARRAY(\n" +
			"      SELECT AS STRUCT g.Kind AS Kind, g.Axis AS Axis, g.DomainId AS DomainId FROM CrewGroups g\n" +
			"      WHERE g.Id = mp.GroupId\n" +
			"    )) AS mg\n" +
			"    WHERE mp.UserId = u.Id AND " + standingSQL("mp") + "\n"
	}
	ending := "  ) mh) AS ManagingTenant\nFROM CrewSessionUsers u\n) p\n`"
	// The same reads for every account: the user selected first, and not tested.
	heldOfAll := func(noDirectory string) string {
		return "    SELECT\n" +
			"      mm.UserId AS UserId,\n" +
			"      IF(mm.Kind = 'domain' AND mm.Axis = '', mm.DomainId, NULL) AS Held,\n" +
			"      IF(mm.Kind = 'domain' AND mm.Axis = '' AND " + countingSQL("mm") + ", mm.DomainId, NULL) AS HeldNow,\n" +
			"      (mm.Kind = 'global' OR (mm.Kind = 'every' AND mm.Axis = '')) AS Wider" + noDirectory + "\n" +
			"    FROM CrewUserRoles mm\n" +
			"    WHERE " + standingSQL("mm") + "\n" +
			"    UNION ALL\n" +
			"    SELECT\n" +
			"      mp.UserId AS UserId,\n" +
			"      IF(mg.Kind = 'domain' AND mg.Axis = '', mg.DomainId, NULL) AS Held,\n" +
			"      IF(mg.Kind = 'domain' AND mg.Axis = '' AND " + countingSQL("mp") + ", mg.DomainId, NULL) AS HeldNow,\n" +
			"      (mg.Kind = 'global') AS Wider" + noDirectory + "\n" +
			"    FROM CrewGroupMembers mp, UNNEST(ARRAY(\n" +
			"      SELECT AS STRUCT g.Kind AS Kind, g.Axis AS Axis, g.DomainId AS DomainId FROM CrewGroups g\n" +
			"      WHERE g.Id = mp.GroupId\n" +
			"    )) AS mg\n" +
			"    WHERE " + standingSQL("mp") + "\n"
	}
	groupedOfAll := ") mh\nGROUP BY mh.UserId"
	// The facts of a tenant's list, asked of each tenant, are not the whole application's.
	asked := []string{"HeldElsewhere", "HeldGlobally", "ThroughHere", "mt.ManagedHere", "MIN(mt.DomainId)", " JOIN CrewGroups"}
	identities := []string{
		"// @virtual\n // @sortFilterQuery(ManagingTenantsQuery, on: UserID)\n // @outlet(default)\n // @order(CreatedAt desc)\n // @page(default: 25, max: 200)\n // @rowWord(sign-in identity)\n CrewListedIdentity struct {",
		"// @primarykey\n ID impulse.UUID `spanner:\"Id\" index:\"true\"`\n UserID impulse.UUID `spanner:\"UserId\" index:\"true\"`\n Username string `spanner:\"Username\" index:\"true\" conditions:\"pii\"`\n Method string `spanner:\"Method\" index:\"true\"`\n",
		"LastUsedAt time.Time `spanner:\"LastUsedAt\"`\n // @attribute(managedByTenant)\n // @usesSortFilterQuery(ManagingTenantsQuery)\n ManagedByTenant bool `spanner:\"ManagedByTenant\" index:\"true\"`\n // @attribute(managingTenant)\n // @usesSortFilterQuery(ManagingTenantsQuery)\n ManagingTenant *string `spanner:\"ManagingTenant\" index:\"true\"`\n }",
		"func (CrewListedIdentity) Subquery() (query string, params map[string]any) {\n return crewListedIdentityQuery, nil\n}",
	}
	identitiesQuery := "const crewListedIdentityQuery = `\nSELECT\n  *,\n  ManagingTenant IS NOT NULL AS ManagedByTenant\nFROM (\nSELECT\n  i.Id AS Id,\n  u.Id AS UserId,\n  u.Username AS Username,\n"
	identitiesEnding := "  ) mh) AS ManagingTenant\nFROM CrewSessionIdentities i\nJOIN CrewSessionUsers u ON u.Id = i.UserId\n) p\n`"

	t.Run("a tenant record with no directory", func(t *testing.T) {
		// As Test_prepareIdentity: the working directory is the process's, no t.Parallel.
		t.Chdir(t.TempDir())

		r := identityFixtureGenerator(t, slices.Concat(crewEveryTable, crewGroupTables, membersIdentityTables)...)
		r.resource = "pkg/resources"
		r.tableMap["Ships"] = shipsTable()
		writeResourcesPackage(t, "pkg/resources", map[string]string{"ships.go": shipTenantSource})
		if err := r.prepareIdentity(); err != nil {
			t.Fatalf("prepareIdentity() error = %v", err)
		}

		listed := identitySource(t, "internal/crewresources/crew_listed_users.go")
		assertContains(t, "crew_listed_users.go", listed, []string{
			facts,
			"// ManagedByTenant (managedByTenant) says a ship manages the account, and\n // ManagingTenant (managingTenant) is that ship's key, empty where none does.",
			"They answer what each ship's own list answers as ManagedHere (CrewShipUser), so the\n // two agree.",
			"// The list filters by the username, the name and the email address, and by the two\n // facts of who manages the account.",
			"// ManagingTenant points to the Ship record, so where the record marks its name a",
		}, []string{"The list filters by the username, the name and the email address.\n"})
		// Nobody signs in through a ship's directory: the ship manages the account of the
		// person it holds alone.
		query := readTreeFile(t, "internal/crewresources/crew_listed_users.go")
		assertContains(t, "crew_listed_users.go", query, []string{
			wrapped,
			"  (SELECT " + heldInOne + "\n   FROM (\n" + held("") + ending,
		}, append(slices.Clone(asked), "AS Directory", "Directories"))

		assertContains(t, "crew_listed_identities.go", identitySource(t, "internal/crewresources/crew_listed_identities.go"), identities, []string{"TenantsToEnter"})
		assertContains(t, "crew_listed_identities.go", readTreeFile(t, "internal/crewresources/crew_listed_identities.go"),
			[]string{identitiesQuery, "  (SELECT " + heldInOne + "\n   FROM (\n" + held("") + identitiesEnding}, append(slices.Clone(asked), "AS Directory"))
		// A ship's own list still asks its facts of the ship.
		assertContains(t, "crew_ship_users.go", readTreeFile(t, "internal/crewresources/crew_ship_users.go"), []string{") AS HeldElsewhere,", " AS HeldGlobally"}, nil)
		// The members' schema holds no identities: their accounts say who manages each,
		// and they have no list of identities.
		if got := identitySource(t, "internal/membersresources/members_listed_identities.go"); got != "" {
			t.Errorf("members_listed_identities.go is written, and the members' schema holds no identities table:\n%s", got)
		}
		members := identitySource(t, "internal/membersresources/members_listed_users.go")
		if !strings.Contains(members, "ManagingTenant *string `spanner:\"ManagingTenant\" index:\"true\"`") {
			t.Errorf("the members' accounts do not say who manages each:\n%s", members)
		}
		// The members' management is served on the portal too, which does not serve the
		// record: their accounts point to no ship.
		assertContains(t, "members_listed_users.go", members, nil, []string{"@enumerate(Ships)", "points to the Ship record"})
		// Their schema keeps no groups: the fact reads no place in one.
		assertContains(t, "members_listed_users.go", managingTenantColumn(t, readTreeFile(t, "internal/membersresources/members_listed_users.go")),
			[]string{"    FROM MembersUserRoles mm\n    WHERE mm.UserId = u.Id AND " + standingSQL("mm") + "\n  ) mh) AS ManagingTenant"}, []string{"GroupMembers", "UNNEST"})

		// A list sorted or filtered by who manages the account joins the same reads for
		// every account at once, each table read once.
		ofAll := "SELECT mh.UserId AS UserId, " + heldInOne + " AS ManagingTenant\nFROM (\n" + heldOfAll("") + groupedOfAll
		assertManagingTenantsQuery(t, "crew_listed_users.go", readTreeFile(t, "internal/crewresources/crew_listed_users.go"), "crewListedUser", "Id", ofAll)
		assertManagingTenantsQueryMethod(t, "crew_listed_users.go", listed, "CrewListedUser", "crewListedUser", "ID")
		assertContains(t, "crew_listed_users.go", listed, []string{
			"// Both are marked @usesSortFilterQuery: a list sorted or filtered by either, or read\n // under a grant whose condition reads one, joins ManagingTenantsQuery, which works them\n // out for every account together; every other read works them out for the accounts it\n // reads.",
			"// crewListedUserManagingTenantsQuery is the list's sort-filter query\n// (ManagingTenantsQuery): who manages every account, under the account's key (Id),\n// worked out from the reads of crewListedUserQuery's column without the user, each table\n// once, grouped by the user. The two answer the same, and a served test holds them to\n// each other.",
		}, nil)
		assertManagingTenantsQuery(t, "crew_listed_identities.go", readTreeFile(t, "internal/crewresources/crew_listed_identities.go"), "crewListedIdentity", "UserId", ofAll)
		assertManagingTenantsQueryMethod(t, "crew_listed_identities.go", identitySource(t, "internal/crewresources/crew_listed_identities.go"), "CrewListedIdentity", "crewListedIdentity", "UserID")
		// The members keep no groups: the query reads their memberships alone.
		assertManagingTenantsQuery(t, "members_listed_users.go", readTreeFile(t, "internal/membersresources/members_listed_users.go"), "membersListedUser", "Id",
			"SELECT mh.UserId AS UserId, "+heldInOne+" AS ManagingTenant\nFROM (\n"+
				"    SELECT\n"+
				"      mm.UserId AS UserId,\n"+
				"      IF(mm.Kind = 'domain' AND mm.Axis = '', mm.DomainId, NULL) AS Held,\n"+
				"      IF(mm.Kind = 'domain' AND mm.Axis = '' AND "+countingSQL("mm")+", mm.DomainId, NULL) AS HeldNow,\n"+
				"      (mm.Kind = 'global' OR (mm.Kind = 'every' AND mm.Axis = '')) AS Wider\n"+
				"    FROM MembersUserRoles mm\n"+
				"    WHERE "+standingSQL("mm")+"\n"+groupedOfAll)
		assertManagingTenantsQueryMethod(t, "members_listed_users.go", members, "MembersListedUser", "membersListedUser", "ID")
	})

	t.Run("a tenant record with a directory", func(t *testing.T) {
		t.Chdir(t.TempDir())

		withGroups := func(r *resourceGenerator) {
			for _, table := range crewGroupTables {
				r.tableMap[table] = &tableMetadata{}
			}
		}
		if err := citadelGenerator(t, citadelTenantSource, withGroups).prepareIdentity(); err != nil {
			t.Fatalf("prepareIdentity() error = %v", err)
		}

		// A person of a citadel's directory is managed by that citadel, whatever they hold
		// there, the lower key of two: the directories the person signs in through are read
		// last, and decide first.
		directory := "    UNION ALL\n" +
			"    SELECT\n" +
			"      CAST(NULL AS STRING) AS Held,\n" +
			"      CAST(NULL AS STRING) AS HeldNow,\n" +
			"      FALSE AS Wider,\n" +
			"      md AS Directory\n" +
			"    FROM CrewSessionIdentities mi, UNNEST(ARRAY(\n" +
			"      SELECT d.CitadelId FROM CitadelDirectories d\n" +
			"      WHERE d.Method = mi.Method AND d.Connection = mi.Connection\n" +
			"    )) AS md\n" +
			"    WHERE mi.UserId = u.Id\n"
		managed := "  (SELECT COALESCE(MIN(mh.Directory), " + heldInOne + ")\n   FROM (\n" + held(",\n      CAST(NULL AS STRING) AS Directory") + directory
		// A line names the citadel by its name, read by the citadels' key in the line itself.
		assertContains(t, "crew_listed_users.go", readTreeFile(t, "internal/crewresources/crew_listed_users.go"), []string{
			wrapped, managed + ending,
			"COALESCE((SELECT CAST(pt.Name AS STRING) FROM Citadels pt WHERE pt.Id = o.DomainId), o.DomainId)",
			"COALESCE((SELECT CAST(pt.Name AS STRING) FROM Citadels pt WHERE pt.Id = r.DomainId), r.DomainId)",
		}, append(slices.Clone(asked), "LEFT JOIN Citadels"))
		assertContains(t, "crew_listed_identities.go", readTreeFile(t, "internal/crewresources/crew_listed_identities.go"), []string{
			identitiesQuery, managed + identitiesEnding,
		}, asked)
		assertContains(t, "crew_listed_identities.go", identitySource(t, "internal/crewresources/crew_listed_identities.go"), append(identities,
			"func (CrewListedIdentity) TenantsToEnter() resource.TenantsToEnter {\n return crewSessionUserTenantsToEnter(\"UserId\")\n}",
			"Tenant is the link's own column, the organization its directory\n // vouched for, and is not the citadel that manages the account.",
		), nil)

		// For every account at once, the directories decide first as they do for one.
		ofAll := "SELECT mh.UserId AS UserId, COALESCE(MIN(mh.Directory), " + heldInOne + ") AS ManagingTenant\nFROM (\n" +
			heldOfAll(",\n      CAST(NULL AS STRING) AS Directory") +
			"    UNION ALL\n" +
			"    SELECT\n" +
			"      mi.UserId AS UserId,\n" +
			"      CAST(NULL AS STRING) AS Held,\n" +
			"      CAST(NULL AS STRING) AS HeldNow,\n" +
			"      FALSE AS Wider,\n" +
			"      md AS Directory\n" +
			"    FROM CrewSessionIdentities mi, UNNEST(ARRAY(\n" +
			"      SELECT d.CitadelId FROM CitadelDirectories d\n" +
			"      WHERE d.Method = mi.Method AND d.Connection = mi.Connection\n" +
			"    )) AS md\n" + groupedOfAll
		assertManagingTenantsQuery(t, "crew_listed_users.go", readTreeFile(t, "internal/crewresources/crew_listed_users.go"), "crewListedUser", "Id", ofAll)
		assertManagingTenantsQueryMethod(t, "crew_listed_users.go", identitySource(t, "internal/crewresources/crew_listed_users.go"), "CrewListedUser", "crewListedUser", "ID")
		assertManagingTenantsQuery(t, "crew_listed_identities.go", readTreeFile(t, "internal/crewresources/crew_listed_identities.go"), "crewListedIdentity", "UserId", ofAll)
		assertManagingTenantsQueryMethod(t, "crew_listed_identities.go", identitySource(t, "internal/crewresources/crew_listed_identities.go"), "CrewListedIdentity", "crewListedIdentity", "UserID")
	})

	t.Run("a tenant record whose people hold roles on records", func(t *testing.T) {
		t.Chdir(t.TempDir())

		writeResourcesPackage(t, "pkg/resources", map[string]string{"ships.go": voyageRecordSource})
		writeRoleFile(t, crewAuthPath, navigatorOnVoyages)
		writeRoleFile(t, membersAuthPath, deckhandOnNothing)
		if err := sharingGenerator(t).prepareIdentity(); err != nil {
			t.Fatalf("prepareIdentity() error = %v", err)
		}

		// A role of the person's own on a record is held in the record's tenant, and in no
		// wider place: read by the user, the axis and the period.
		assertContains(t, "crew_listed_users.go", managingTenantColumn(t, readTreeFile(t, "internal/crewresources/crew_listed_users.go")), []string{
			"    UNION ALL\n    SELECT\n      mr.DomainId AS Held,\n      IF(" + countingSQL("mr") + ", mr.DomainId, NULL) AS HeldNow,\n      FALSE AS Wider\n",
			"    FROM CrewRecordUserRoles mr\n    WHERE mr.UserId = u.Id AND mr.Axis = '' AND " + standingSQL("mr") + "\n",
		}, asked)

		// For every account at once, the same read with the user selected first.
		join := assertManagingTenantsQuery(t, "crew_listed_users.go", readTreeFile(t, "internal/crewresources/crew_listed_users.go"), "crewListedUser", "Id", "")
		assertContains(t, "crew_listed_users.go", join, []string{
			"    UNION ALL\n    SELECT\n      mr.UserId AS UserId,\n      mr.DomainId AS Held,\n      IF(" + countingSQL("mr") + ", mr.DomainId, NULL) AS HeldNow,\n      FALSE AS Wider\n",
			"    FROM CrewRecordUserRoles mr\n    WHERE mr.Axis = '' AND " + standingSQL("mr") + "\n",
		}, asked)
		assertManagingTenantsQueryMethod(t, "crew_listed_users.go", identitySource(t, "internal/crewresources/crew_listed_users.go"), "CrewListedUser", "crewListedUser", "ID")
		assertManagingTenantsQuery(t, "crew_listed_identities.go", readTreeFile(t, "internal/crewresources/crew_listed_identities.go"), "crewListedIdentity", "UserId", join)
	})
}

// managingTenantColumn is the column of who manages an account in a file's query: from
// the start of its select to its alias.
func managingTenantColumn(t *testing.T, query string) string {
	t.Helper()

	end := strings.Index(query, ") AS ManagingTenant")
	start := strings.LastIndex(query[:max(end, 0)], "\n  (SELECT ")
	if start < 0 || end < 0 {
		t.Fatalf("the query holds no column of who manages an account:\n%s", query)
	}

	return query[start : end+len(") AS ManagingTenant")]
}

// queryConstant is the text of a query constant of a written source, between its quotes.
func queryConstant(t *testing.T, source, name string) string {
	t.Helper()

	head := "const " + name + " = `"
	start := strings.Index(source, head)
	if start < 0 {
		t.Fatalf("the source declares no %s:\n%s", name, source)
	}
	body := source[start+len(head):]
	end := strings.Index(body, "`")
	if end < 0 {
		t.Fatalf("%s never closes:\n%s", name, source)
	}

	return body[:end]
}

// managingTenantsQueryOf is a list's sort-filter query of who manages every account as
// its constant writes it, over the text of who manages every account given: the shared
// select under a head that names the account's id as the list does (key: Id on the
// accounts, UserId on the lists joined on the account), and nothing else.
func managingTenantsQueryOf(key, managingTenants string) string {
	return "\nSELECT mt.UserId AS " + key + ", mt.ManagingTenant AS ManagingTenant, mt.ManagingTenant IS NOT NULL AS ManagedByTenant\nFROM (\n" +
		managingTenants + "\n) mt\n"
}

// assertManagingTenantsQuery holds a list's sort-filter query, out of the written source,
// to who manages every account under the head that names key and nothing else
// (managingTenantsQueryOf); to no read of it that tests the account, and no column of it
// asked of each row; and to no table the column of who manages the account in the list's
// own query does not read. The own query keeps that column, inside the select that says
// ManagedByTenant. Where managingTenants is not empty the query holds that text, which is
// who manages every account in the application. It answers the query's text of who
// manages every account.
func assertManagingTenantsQuery(t *testing.T, file, source, list, key, managingTenants string) string {
	t.Helper()

	own := queryConstant(t, source, list+"Query")
	query := queryConstant(t, source, list+"ManagingTenantsQuery")
	head := managingTenantsQueryOf(key, "")
	head = head[:strings.Index(head, "\n) mt\n")]
	joined, found := strings.CutPrefix(query, head)
	join, closed := strings.CutSuffix(joined, "\n) mt\n")
	if !found || !closed {
		t.Fatalf("%s: the sort-filter query is not one select of who manages every account under %q:\n%s", file, head, query)
	}
	if managingTenants != "" {
		if diff := cmp.Diff(managingTenants, join); diff != "" {
			t.Errorf("%s: who manages every account in the sort-filter query (-want +got):\n%s", file, diff)
		}
	}
	if diff := cmp.Diff(managingTenantsQueryOf(key, join), query); diff != "" {
		t.Errorf("%s: the sort-filter query (-want +got):\n%s", file, diff)
	}
	for _, unwanted := range []string{"(SELECT COALESCE(", "(SELECT IF(", "u.Id"} {
		if strings.Contains(query, unwanted) {
			t.Errorf("%s: the sort-filter query asks %q of the account read:\n%s", file, unwanted, query)
		}
	}
	column := managingTenantColumn(t, own)
	if !strings.HasPrefix(own, "\nSELECT\n  *,\n  ManagingTenant IS NOT NULL AS ManagedByTenant\nFROM (\n") || !strings.HasSuffix(own, "\n) p\n") ||
		!strings.Contains(column, "UserId = u.Id") {
		t.Errorf("%s: the list's own query does not work who manages the account out for the account read:\n%s", file, own)
	}
	ownTables, read := tablesRead(t, file, column), tablesRead(t, file, query)
	if len(read) == 0 {
		t.Errorf("%s: the sort-filter query reads no table:\n%s", file, query)
	}
	for _, table := range read {
		if !slices.Contains(ownTables, table) {
			t.Errorf("%s: the sort-filter query reads %s, which the own query's column of who manages the account (%v) does not", file, table, ownTables)
		}
	}

	return join
}

// tablesRead is the tables a text of a query reads, each name it holds in a table
// position taken for a table (queryTables, over a schema that grows by each name it
// refuses).
func tablesRead(t *testing.T, file, query string) []string {
	t.Helper()

	tables := map[string]string{}
	for range 64 {
		read, err := queryTables(query, tables)
		var unknown tablePositionError
		if !errors.As(err, &unknown) {
			if err != nil {
				t.Fatalf("%s: queryTables() error = %v", file, err)
			}

			return read
		}
		tables[strings.ToLower(unknown.Name)] = unknown.Name
	}
	t.Fatalf("%s: the query names more than 64 tables:\n%s", file, query)

	return nil
}

// tenantSortFilterQueryOf is a tenant's list's own query as its sort-filter query writes
// it: the person's facts, from the line after lastColumn to the line before the people's
// FROM, become factsOfAll, and the people's FROM, from that FROM to the account's JOIN
// line, becomes withFactsFrom.
func tenantSortFilterQueryOf(t *testing.T, own, lastColumn, factsOfAll, withFactsFrom string) string {
	t.Helper()

	head, rest, found := strings.Cut(own, "\n"+lastColumn+"\n")
	if !found {
		t.Fatalf("the query has no line %q:\n%s", lastColumn, own)
	}
	_, from, found := strings.Cut(rest, "\nFROM (\n")
	if !found {
		t.Fatalf("the query selects its people from no FROM after %q:\n%s", lastColumn, own)
	}
	_, account, found := strings.Cut(from, "\n) t\nJOIN ")
	if !found {
		t.Fatalf("the query joins no account to its people:\n%s", own)
	}
	_, tail, found := strings.Cut(account, "\n")
	if !found {
		t.Fatalf("the query ends at the account's JOIN line:\n%s", own)
	}

	return head + "\n" + lastColumn + "\n" + factsOfAll + "\n" + withFactsFrom + "\n" + tail
}

// assertTenantSortFilterQuery holds a tenant's list's sort-filter query, out of the
// written source, to the list's own query with two changes and no other
// (tenantSortFilterQueryOf), the facts' columns and the people's FROM rendered alone from
// the same data; to facts asked of no row, no EXISTS and no u.Id between lastColumn and
// the people's FROM; and to the tables the list's own query reads, which queryTables
// answers the same for the two.
func assertTenantSortFilterQuery(t *testing.T, file, source, list, lastColumn string, data *identitySourceData, tables map[string]string) {
	t.Helper()

	c := &client{}
	render := func(name, text string) string {
		t.Helper()

		out, err := c.generateTemplateOutput(name, text, data)
		if err != nil {
			t.Fatalf("generateTemplateOutput(%s) error = %v", name, err)
		}

		return string(out)
	}
	own := queryConstant(t, source, list+"Query")
	sortFilter := queryConstant(t, source, list+"SortFilterQuery")
	want := tenantSortFilterQueryOf(t, own, lastColumn,
		render("identityTenantPersonFactsOfAll", identityTenantPersonFactsOfAll),
		render("identityTenantPeopleWithFactsFrom", identityTenantPeopleWithFactsFrom))
	if diff := cmp.Diff(want, sortFilter); diff != "" {
		t.Errorf("%s: the sort-filter query is not the list's own query with the facts and the people's FROM changed (-want +got):\n%s", file, diff)
	}
	_, facts, _ := strings.Cut(sortFilter, "\n"+lastColumn+"\n")
	facts, _, _ = strings.Cut(facts, "\nFROM (\n")
	for _, unwanted := range []string{"EXISTS", "u.Id"} {
		if strings.Contains(facts, unwanted) {
			t.Errorf("%s: the sort-filter query's facts hold %q, asked of each row:\n%s", file, unwanted, facts)
		}
	}
	ownTables, err := queryTables(own, tables)
	if err != nil {
		t.Fatalf("%s: queryTables(the list's own query) error = %v", file, err)
	}
	sortFilterTables, err := queryTables(sortFilter, tables)
	if err != nil {
		t.Fatalf("%s: queryTables(the sort-filter query) error = %v", file, err)
	}
	if len(ownTables) == 0 || !slices.Equal(ownTables, sortFilterTables) {
		t.Errorf("%s: the list's own query reads %v, its sort-filter query %v; want the same", file, ownTables, sortFilterTables)
	}
}

// assertManagingTenantsQueryMethod holds a written source to the list's declaration of
// its sort-filter query, on the field that holds the account's id (on: ID on the
// accounts, UserID on the lists joined on the account), the two facts' marks, and the
// method that gives the query; and to no whole second query.
func assertManagingTenantsQueryMethod(t *testing.T, file, source, listType, list, on string) {
	t.Helper()

	assertContains(t, file, squashSpace(source), squashEach([]string{
		"// @virtual\n // @sortFilterQuery(ManagingTenantsQuery, on: " + on + ")\n // @outlet(",
		"// @usesSortFilterQuery(ManagingTenantsQuery)\n ManagedByTenant bool",
		"// @usesSortFilterQuery(ManagingTenantsQuery)\n ManagingTenant *string",
		"// ManagingTenantsQuery is the list's sort-filter query: who manages every account, a row\n// for each account that holds anything or signs in through a directory. The list joins it\n// where it has to know the fact for every account; an account it gives no row for is\n// managed by no tenant.\nfunc (" + listType + ") ManagingTenantsQuery() (query string, params map[string]any) {\n return " + list + "ManagingTenantsQuery, nil\n}",
	}), []string{"SortFilterSubquery", "SortFilterSubqueryer", list + "SortFilterQuery", "@usesSortFilterQuery\n"})
}

// TestIdentityManagingTenants pins who manages every account as one select: each read of
// who manages one account (identityManagingTenant) with the user selected first and the
// test of the user taken out of its WHERE, the reads the application does not keep left
// out as they are there, grouped by the user under identityManagedBy.
func TestIdentityManagingTenants(t *testing.T) {
	t.Parallel()

	// An auth with memberships alone, under a tenant record that declares no directory.
	memberships := announceData(false, identityUsers, identityMemberships)
	memberships.tenant = &identityTenant{name: "Sector", table: "Sectors", key: "Id", word: "sector"}
	// The fullest application the data can say: an auth that keeps groups, roles on a
	// record and identities, under a tenant record that declares a directory.
	fullest := announceData(false, identityUsers, identityMemberships, identityGroups, identityRecordUserRoles, identityIdentities)
	fullest.tenant = &identityTenant{
		name: "Sector", table: "Sectors", key: "Id", word: "sector",
		directory: &identityTenantDirectory{OnlyColumn: "DirectoryOnly", Table: "SectorDirectories", TenantColumn: "SectorId", MethodColumn: "Method", ConnectionColumn: "Connection"},
	}
	fullest.heldRecords = []identityHeldRecord{{}}
	fullest.Policy = access.Tables{UserRoles: "CrewUserRoles", Groups: "CrewGroups", GroupMembers: "CrewGroupMembers", RecordUserRoles: "CrewRecordUserRoles"}

	heldInOne := "IF(COUNT(DISTINCT mh.Held) = 1 AND COUNTIF(mh.Wider) = 0, MIN(mh.HeldNow), NULL)"
	tests := []struct {
		name  string
		data  *identitySourceData
		reads int
		want  string
	}{
		{
			name:  "an auth with memberships alone and a tenant record with no directory reads the memberships",
			data:  memberships,
			reads: 1,
			want: "SELECT mh.UserId AS UserId, " + heldInOne + " AS ManagingTenant\n" +
				"FROM (\n" +
				"    SELECT\n" +
				"      mm.UserId AS UserId,\n" +
				"      IF(mm.Kind = 'domain' AND mm.Axis = '', mm.DomainId, NULL) AS Held,\n" +
				"      IF(mm.Kind = 'domain' AND mm.Axis = '' AND " + countingSQL("mm") + ", mm.DomainId, NULL) AS HeldNow,\n" +
				"      (mm.Kind = 'global' OR (mm.Kind = 'every' AND mm.Axis = '')) AS Wider\n" +
				"    FROM CrewUserRoles mm\n" +
				"    WHERE " + standingSQL("mm") + "\n" +
				") mh\n" +
				"GROUP BY mh.UserId",
		},
		{
			name:  "an auth with groups, roles on records and identities and a tenant record with a directory reads all four",
			data:  fullest,
			reads: 4,
			want: "SELECT mh.UserId AS UserId, COALESCE(MIN(mh.Directory), " + heldInOne + ") AS ManagingTenant\n" +
				"FROM (\n" +
				"    SELECT\n" +
				"      mm.UserId AS UserId,\n" +
				"      IF(mm.Kind = 'domain' AND mm.Axis = '', mm.DomainId, NULL) AS Held,\n" +
				"      IF(mm.Kind = 'domain' AND mm.Axis = '' AND " + countingSQL("mm") + ", mm.DomainId, NULL) AS HeldNow,\n" +
				"      (mm.Kind = 'global' OR (mm.Kind = 'every' AND mm.Axis = '')) AS Wider,\n" +
				"      CAST(NULL AS STRING) AS Directory\n" +
				"    FROM CrewUserRoles mm\n" +
				"    WHERE " + standingSQL("mm") + "\n" +
				"    UNION ALL\n" +
				"    SELECT\n" +
				"      mp.UserId AS UserId,\n" +
				"      IF(mg.Kind = 'domain' AND mg.Axis = '', mg.DomainId, NULL) AS Held,\n" +
				"      IF(mg.Kind = 'domain' AND mg.Axis = '' AND " + countingSQL("mp") + ", mg.DomainId, NULL) AS HeldNow,\n" +
				"      (mg.Kind = 'global') AS Wider,\n" +
				"      CAST(NULL AS STRING) AS Directory\n" +
				"    FROM CrewGroupMembers mp, UNNEST(ARRAY(\n" +
				"      SELECT AS STRUCT g.Kind AS Kind, g.Axis AS Axis, g.DomainId AS DomainId FROM CrewGroups g\n" +
				"      WHERE g.Id = mp.GroupId\n" +
				"    )) AS mg\n" +
				"    WHERE " + standingSQL("mp") + "\n" +
				"    UNION ALL\n" +
				"    SELECT\n" +
				"      mr.UserId AS UserId,\n" +
				"      mr.DomainId AS Held,\n" +
				"      IF(" + countingSQL("mr") + ", mr.DomainId, NULL) AS HeldNow,\n" +
				"      FALSE AS Wider,\n" +
				"      CAST(NULL AS STRING) AS Directory\n" +
				"    FROM CrewRecordUserRoles mr\n" +
				"    WHERE mr.Axis = '' AND " + standingSQL("mr") + "\n" +
				"    UNION ALL\n" +
				"    SELECT\n" +
				"      mi.UserId AS UserId,\n" +
				"      CAST(NULL AS STRING) AS Held,\n" +
				"      CAST(NULL AS STRING) AS HeldNow,\n" +
				"      FALSE AS Wider,\n" +
				"      md AS Directory\n" +
				"    FROM CrewSessionIdentities mi, UNNEST(ARRAY(\n" +
				"      SELECT d.SectorId FROM SectorDirectories d\n" +
				"      WHERE d.Method = mi.Method AND d.Connection = mi.Connection\n" +
				"    )) AS md\n" +
				") mh\n" +
				"GROUP BY mh.UserId",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := &client{}
			out, err := c.generateTemplateOutput("identityManagingTenants", identityManagingTenants, tt.data)
			if err != nil {
				t.Fatalf("generateTemplateOutput() error = %v", err)
			}
			got := string(out)
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("who manages every account (-want +got):\n%s", diff)
			}
			if strings.Contains(got, "u.Id") {
				t.Errorf("who manages every account reads an account u.Id:\n%s", got)
			}
			// Each read starts at a SELECT of its own line, four spaces in, and selects
			// the user first.
			reads := strings.Split(got, "\n    SELECT\n")[1:]
			if len(reads) != tt.reads {
				t.Errorf("who manages every account has %d reads, want %d:\n%s", len(reads), tt.reads, got)
			}
			for _, read := range reads {
				if first, _, _ := strings.Cut(read, "\n"); !strings.HasPrefix(first, "      m") || !strings.HasSuffix(first, ".UserId AS UserId,") {
					t.Errorf("a read selects %q first, want its UserId:\n%s", first, read)
				}
			}
		})
	}
}

// TestIdentityTenantPeopleWithFacts pins the people of every tenant with their facts as
// one select: the people identityTenantPeopleFrom selects, each left-joined to the reads
// of who manages one account (identityManagingTenant) with the person in the account's
// place and Everywhere selected first, grouped by the tenant and the person, the reads
// the application does not keep left out as they are there.
func TestIdentityTenantPeopleWithFacts(t *testing.T) {
	t.Parallel()

	// An auth with memberships alone, under a tenant record that declares no directory.
	memberships := announceData(false, identityUsers, identityMemberships)
	memberships.tenant = &identityTenant{name: "Sector", table: "Sectors", key: "Id", word: "sector"}
	memberships.Policy.DomainUsers = "CrewDomainUsers"
	// The fullest application the data can say: an auth that keeps groups, roles on a
	// record and identities, under a tenant record that declares a directory.
	fullest := announceData(false, identityUsers, identityMemberships, identityGroups, identityRecordUserRoles, identityIdentities)
	fullest.tenant = &identityTenant{
		name: "Sector", table: "Sectors", key: "Id", word: "sector",
		directory: &identityTenantDirectory{OnlyColumn: "DirectoryOnly", Table: "SectorDirectories", TenantColumn: "SectorId", MethodColumn: "Method", ConnectionColumn: "Connection"},
	}
	fullest.heldRecords = []identityHeldRecord{{}}
	fullest.Policy = access.Tables{UserRoles: "CrewUserRoles", Groups: "CrewGroups", GroupMembers: "CrewGroupMembers", RecordUserRoles: "CrewRecordUserRoles", DomainUsers: "CrewDomainUsers"}

	people := "FROM (\n" +
		"  SELECT p.DomainId AS DomainId, p.UserId AS UserId\n" +
		"  FROM CrewDomainUsers p\n" +
		"  WHERE p.Kind = 'domain' AND p.Axis = '' AND " + countingSQL("p") + "\n" +
		"  UNION DISTINCT\n" +
		"  SELECT s.Id AS DomainId, eu AS UserId\n" +
		"  FROM Sectors s, UNNEST(ARRAY(\n" +
		"    SELECT e.UserId FROM CrewDomainUsers e\n" +
		"    WHERE e.Kind = 'every' AND e.Axis = '' AND " + countingSQL("e") + "\n" +
		"  )) AS eu\n"
	heldFacts := "SELECT\n" +
		"  tp.DomainId AS DomainId,\n" +
		"  tp.UserId AS UserId,\n" +
		"  COUNTIF(ph.Everywhere OR ph.Held != tp.DomainId) > 0 AS HeldElsewhere,\n" +
		"  COUNTIF(ph.Wider AND NOT ph.Everywhere) > 0 AS HeldGlobally,\n" +
		"  COUNTIF(ph.Held = tp.DomainId) > 0 AS HeldHere"
	tests := []struct {
		name  string
		data  *identitySourceData
		reads int
		want  string
	}{
		{
			name:  "an auth with memberships alone and a tenant record with no directory reads the memberships",
			data:  memberships,
			reads: 1,
			want: heldFacts + "\n" +
				people +
				") tp\n" +
				"LEFT JOIN UNNEST(ARRAY(\n" +
				"  SELECT AS STRUCT mh.Everywhere AS Everywhere, mh.Held AS Held, mh.Wider AS Wider\n" +
				"  FROM (\n" +
				"    SELECT\n" +
				"      (mm.Kind = 'every' AND mm.Axis = '') AS Everywhere,\n" +
				"      IF(mm.Kind = 'domain' AND mm.Axis = '', mm.DomainId, NULL) AS Held,\n" +
				"      IF(mm.Kind = 'domain' AND mm.Axis = '' AND " + countingSQL("mm") + ", mm.DomainId, NULL) AS HeldNow,\n" +
				"      (mm.Kind = 'global' OR (mm.Kind = 'every' AND mm.Axis = '')) AS Wider\n" +
				"    FROM CrewUserRoles mm\n" +
				"    WHERE mm.UserId = tp.UserId AND " + standingSQL("mm") + "\n" +
				"  ) mh\n" +
				")) AS ph ON TRUE\n" +
				"GROUP BY tp.DomainId, tp.UserId",
		},
		{
			name:  "an auth with groups, roles on records and identities and a tenant record with a directory reads all four",
			data:  fullest,
			reads: 4,
			want: heldFacts + ",\n" +
				"  COUNTIF(ph.Directory = tp.DomainId) > 0 AS ThroughHere,\n" +
				"  COUNTIF(ph.Directory != tp.DomainId) > 0 AS ThroughAnother\n" +
				people +
				"  UNION DISTINCT\n" +
				"  SELECT dr.SectorId AS DomainId, du AS UserId\n" +
				"  FROM SectorDirectories dr, UNNEST(ARRAY(\n" +
				"    SELECT dl.UserId FROM CrewSessionIdentities dl\n" +
				"    WHERE dl.Method = dr.Method AND dl.Connection = dr.Connection\n" +
				"  )) AS du\n" +
				") tp\n" +
				"LEFT JOIN UNNEST(ARRAY(\n" +
				"  SELECT AS STRUCT mh.Everywhere AS Everywhere, mh.Held AS Held, mh.Wider AS Wider, mh.Directory AS Directory\n" +
				"  FROM (\n" +
				"    SELECT\n" +
				"      (mm.Kind = 'every' AND mm.Axis = '') AS Everywhere,\n" +
				"      IF(mm.Kind = 'domain' AND mm.Axis = '', mm.DomainId, NULL) AS Held,\n" +
				"      IF(mm.Kind = 'domain' AND mm.Axis = '' AND " + countingSQL("mm") + ", mm.DomainId, NULL) AS HeldNow,\n" +
				"      (mm.Kind = 'global' OR (mm.Kind = 'every' AND mm.Axis = '')) AS Wider,\n" +
				"      CAST(NULL AS STRING) AS Directory\n" +
				"    FROM CrewUserRoles mm\n" +
				"    WHERE mm.UserId = tp.UserId AND " + standingSQL("mm") + "\n" +
				"    UNION ALL\n" +
				"    SELECT\n" +
				"      FALSE AS Everywhere,\n" +
				"      IF(mg.Kind = 'domain' AND mg.Axis = '', mg.DomainId, NULL) AS Held,\n" +
				"      IF(mg.Kind = 'domain' AND mg.Axis = '' AND " + countingSQL("mp") + ", mg.DomainId, NULL) AS HeldNow,\n" +
				"      (mg.Kind = 'global') AS Wider,\n" +
				"      CAST(NULL AS STRING) AS Directory\n" +
				"    FROM CrewGroupMembers mp, UNNEST(ARRAY(\n" +
				"      SELECT AS STRUCT g.Kind AS Kind, g.Axis AS Axis, g.DomainId AS DomainId FROM CrewGroups g\n" +
				"      WHERE g.Id = mp.GroupId\n" +
				"    )) AS mg\n" +
				"    WHERE mp.UserId = tp.UserId AND " + standingSQL("mp") + "\n" +
				"    UNION ALL\n" +
				"    SELECT\n" +
				"      FALSE AS Everywhere,\n" +
				"      mr.DomainId AS Held,\n" +
				"      IF(" + countingSQL("mr") + ", mr.DomainId, NULL) AS HeldNow,\n" +
				"      FALSE AS Wider,\n" +
				"      CAST(NULL AS STRING) AS Directory\n" +
				"    FROM CrewRecordUserRoles mr\n" +
				"    WHERE mr.UserId = tp.UserId AND mr.Axis = '' AND " + standingSQL("mr") + "\n" +
				"    UNION ALL\n" +
				"    SELECT\n" +
				"      FALSE AS Everywhere,\n" +
				"      CAST(NULL AS STRING) AS Held,\n" +
				"      CAST(NULL AS STRING) AS HeldNow,\n" +
				"      FALSE AS Wider,\n" +
				"      md AS Directory\n" +
				"    FROM CrewSessionIdentities mi, UNNEST(ARRAY(\n" +
				"      SELECT d.SectorId FROM SectorDirectories d\n" +
				"      WHERE d.Method = mi.Method AND d.Connection = mi.Connection\n" +
				"    )) AS md\n" +
				"    WHERE mi.UserId = tp.UserId\n" +
				"  ) mh\n" +
				")) AS ph ON TRUE\n" +
				"GROUP BY tp.DomainId, tp.UserId",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := &client{}
			out, err := c.generateTemplateOutput("identityTenantPeopleWithFacts", identityTenantPeopleWithFacts, tt.data)
			if err != nil {
				t.Fatalf("generateTemplateOutput() error = %v", err)
			}
			got := string(out)
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("the people of every tenant with their facts (-want +got):\n%s", diff)
			}
			if strings.Contains(got, "u.Id") {
				t.Errorf("the people of every tenant with their facts read an account u.Id:\n%s", got)
			}
			// Each read starts at a SELECT of its own line, four spaces in, selects
			// Everywhere first and tests the person of the row in its WHERE.
			reads := strings.Split(got, "\n    SELECT\n")[1:]
			if len(reads) != tt.reads {
				t.Errorf("the people of every tenant with their facts have %d reads, want %d:\n%s", len(reads), tt.reads, got)
			}
			for _, read := range reads {
				if first, _, _ := strings.Cut(read, "\n"); !strings.HasPrefix(first, "      ") || !strings.HasSuffix(first, " AS Everywhere,") {
					t.Errorf("a read selects %q first, want Everywhere:\n%s", first, read)
				}
				if !strings.Contains(read, "\n    WHERE m") || !strings.Contains(read, ".UserId = tp.UserId") {
					t.Errorf("a read does not test the person of the row in its WHERE:\n%s", read)
				}
			}
		})
	}
}

// Test_prepareIdentity_statementsNameNoIndex pins that no file generated for the two
// fixtures carries a hint, and that the reads of one person's memberships, places in
// groups and roles on records are still written: the tenant's list of its people holds
// each of them, plain. The reads a tenant's people are selected by read the table of each
// domain's users.
func Test_prepareIdentity_statementsNameNoIndex(t *testing.T) { //nolint:tparallel // ownProcess: the subtests run one after another, in the one working directory of the test's own process
	if !ownProcess(t) {
		return
	}

	named := []string{"@{"}
	// The reads a tenant's people are selected by: by the tenant, not by the person.
	selected := []string{"FROM CrewDomainUsers p\n", "SELECT e.UserId FROM CrewDomainUsers e\n"}
	withGroups := func(r *resourceGenerator) {
		for _, table := range crewGroupTables {
			r.tableMap[table] = &tableMetadata{}
		}
	}
	tests := []struct {
		name     string
		generate func(t *testing.T) *resourceGenerator
		// people is the tenant's list of its people, which reads every table the fixture
		// keeps for one person.
		people string
		// reads are the reads of one person's rows that people holds.
		reads []string
		// alone are the reads a tenant's two lists hold that select the tenant's people.
		alone map[string][]string
	}{
		{
			name: "groups and roles on records",
			generate: func(t *testing.T) *resourceGenerator {
				t.Helper()

				writeResourcesPackage(t, "pkg/resources", map[string]string{"ships.go": voyageRecordSource})
				writeRoleFile(t, crewAuthPath, navigatorOnVoyages)
				writeRoleFile(t, membersAuthPath, deckhandOnNothing)

				return sharingGenerator(t)
			},
			people: "internal/crewresources/crew_ship_users.go",
			reads:  []string{"FROM CrewUserRoles o\n", "FROM CrewGroupMembers gm\n", "FROM CrewRecordUserRoles o\n"},
			alone: map[string][]string{
				"internal/crewresources/crew_ship_users.go":      selected,
				"internal/crewresources/crew_ship_identities.go": selected,
			},
		},
		{
			name: "a directory and groups",
			generate: func(t *testing.T) *resourceGenerator {
				t.Helper()

				return citadelGenerator(t, citadelTenantSource, withGroups)
			},
			people: "internal/crewresources/crew_citadel_users.go",
			reads:  []string{"FROM CrewUserRoles o\n", "FROM CrewGroupMembers gm\n"},
			alone: map[string][]string{
				// The tenant's own administrator's check fixes kind, axis, tenant and role,
				// and reads the members by their group: the keys find the rows.
				"internal/crewresources/crew_citadel_users.go":      append(slices.Clone(selected), "FROM CrewUserRoles ta\n", "JOIN CrewGroupMembers tm ON tm.GroupId = tr.GroupId"),
				"internal/crewresources/crew_citadel_identities.go": selected,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// As Test_prepareIdentity: the working directory is the process's, no t.Parallel.
			t.Chdir(t.TempDir())

			if err := tt.generate(t).prepareIdentity(); err != nil {
				t.Fatalf("prepareIdentity() error = %v", err)
			}
			for _, file := range identityTreeFiles(t, "pkg/identity") {
				assertContains(t, file, readTreeFile(t, file), nil, named)
			}
			assertContains(t, tt.people, readTreeFile(t, tt.people), tt.reads, nil)
			for file, alone := range tt.alone {
				assertContains(t, file, readTreeFile(t, file), alone, nil)
			}
		})
	}
}

// Test_prepareIdentity_unlinkNamesTheListedIdentity pins the row the whole application's
// unlink of a sign-in identity names: the list of the identities that says who manages
// each account where the application has a tenant record, so a grant's condition reads
// the person's facts off the row, and the identities table's declaration where it has
// none. A tenant's unlink names the tenant's list, as before.
func Test_prepareIdentity_unlinkNamesTheListedIdentity(t *testing.T) { //nolint:tparallel // ownProcess: the subtests run one after another, in the one working directory of the test's own process
	if !ownProcess(t) {
		return
	}

	t.Run("a tenant record", func(t *testing.T) {
		// As Test_prepareIdentity: the working directory is the process's, no t.Parallel.
		t.Chdir(t.TempDir())

		r := identityFixtureGenerator(t, slices.Concat(crewEveryTable, membersIdentityTables)...)
		r.resource = "pkg/resources"
		r.tableMap["Ships"] = shipsTable()
		writeResourcesPackage(t, "pkg/resources", map[string]string{"ships.go": shipTenantSource})
		if err := r.prepareIdentity(); err != nil {
			t.Fatalf("prepareIdentity() error = %v", err)
		}

		requireLines(t, map[string][]string{
			"crewidentity/unlink_crew_session_identity.go":      {"// @target(CrewListedIdentity)\n"},
			"crewidentity/unlink_crew_ship_session_identity.go": {"// @target(CrewShipIdentity)\n"},
		})
	})

	t.Run("no tenant record", func(t *testing.T) {
		t.Chdir(t.TempDir())

		if err := identityFixtureGenerator(t, slices.Concat(crewEveryTable, membersIdentityTables)...).prepareIdentity(); err != nil {
			t.Fatalf("prepareIdentity() error = %v", err)
		}

		requireLines(t, map[string][]string{"crewidentity/unlink_crew_session_identity.go": {"// @target(CrewSessionIdentity)\n"}})
	})
}

// Test_identityOn_identities pins the whole application's identities in the generated API
// description: the list that says who manages each account where the application has a
// tenant record and the schema holds the accounts, the memberships and the identities,
// the identities table's declaration where it has no tenant record, and a tenant's own
// list on the tenant's side.
func Test_identityOn_identities(t *testing.T) {
	t.Parallel()

	tables := map[identityTable]bool{identityUsers: true, identityMemberships: true, identityIdentities: true}
	tenanted := &identityInstance{auth: "Crew", outlets: []string{"console"}, tables: tables, tenant: &identityTenant{name: "Sector", table: "Sectors", key: "Id"}}
	solo := &identityInstance{auth: "Staff", outlets: []string{"console"}, tables: tables}
	data := &tsAPIData{}
	// A side is described where the outlet serves its list of people, so each list of
	// people is served with the identities.
	for _, name := range []string{
		"CrewListedUsers", "CrewSectorUsers", "StaffListedUsers",
		"CrewListedIdentities", "CrewSessionIdentities", "CrewSectorIdentities", "StaffSessionIdentities",
	} {
		data.Resources = append(data.Resources, &tsAPIResource{Name: name})
	}
	generator := &typescriptGenerator{client: &client{identity: []*identityInstance{tenanted, solo}}, outletName: "console"}

	got := make(map[string]string)
	for _, identity := range generator.identityOn(data) {
		for _, side := range identity.Sides {
			for _, list := range side.Lists {
				if list.Key == identityListIdentities {
					got[identity.Auth+" "+string(side.Scope)] = list.Name
				}
			}
		}
	}
	want := map[string]string{
		"Crew " + string(accesstypes.GlobalPermissionScope):  "CrewListedIdentities",
		"Crew " + string(accesstypes.DomainPermissionScope):  "CrewSectorIdentities",
		"Staff " + string(accesstypes.GlobalPermissionScope): "StaffSessionIdentities",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("identityOn() names the identities (-want +got):\n%s", diff)
	}
}

// Test_identityInstance_rolesFrom pins the words of the directories that decide an
// auth's roles: the labels of the registrations that write the roles of the people they
// sign in, each once and in declaration order, joined as a sentence says them, and
// nothing for an auth whose roles the application gives by hand.
func Test_identityInstance_rolesFrom(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		signIns []identitySignIn
		want    string
	}{
		{name: "roles given by hand", signIns: []identitySignIn{{Name: "password", Label: "Password"}, {Name: "google", Label: "Google"}}},
		{name: "one directory", signIns: []identitySignIn{{Name: "password", Label: "Password"}, {Name: "google", Label: "Google", syncsRoles: true}}, want: "Google"},
		{
			name:    "two directories",
			signIns: []identitySignIn{{Name: "google", Label: "Google", syncsRoles: true}, {Name: "entra", Label: "Microsoft", syncsRoles: true}},
			want:    "Google or Microsoft",
		},
		{
			name: "three, one label twice",
			signIns: []identitySignIn{
				{Name: "google", Label: "Google", syncsRoles: true},
				{Name: "lakeside", Label: "Google", syncsRoles: true},
				{Name: "entra", Label: "Microsoft", syncsRoles: true},
				{Name: "okta", Label: "Okta", syncsRoles: true},
			},
			want: "Google, Microsoft or Okta",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			inst := &identityInstance{signIns: tt.signIns}
			if diff := cmp.Diff(tt.want, inst.rolesFrom()); diff != "" {
				t.Errorf("rolesFrom() (-want +got):\n%s", diff)
			}
		})
	}
}

// Test_identityOn_holdings pins what the generated API description says of what is held
// and why: the whole application's side names its accounts, the groups and their roles
// by the lists that say what each holds, a person's roles by the one list, and the roles
// held for a set time with the method that takes one, each only where the outlet serves
// it; an auth whose directory writes its roles names the directory, in the words of its
// login page, a quote in them written so the description still reads; and an auth whose
// schema holds no memberships names its accounts by the users table's list.
func Test_identityOn_holdings(t *testing.T) {
	t.Parallel()

	tables := map[identityTable]bool{identityUsers: true, identityMemberships: true, identityGroups: true, identityGroupMembers: true, identityGroupRoles: true}
	crew := &identityInstance{auth: "Crew", outlets: []string{"console"}, tables: tables}
	members := &identityInstance{
		auth: "Members", outlets: []string{"console"}, rolesSynced: true,
		tables:  map[identityTable]bool{identityUsers: true, identityMemberships: true},
		signIns: []identitySignIn{{Name: "google", Label: "Lakeside's Google", syncsRoles: true}, {Name: "entra", Label: "Microsoft", syncsRoles: true}},
	}
	// With no memberships table nothing is held: the accounts are the users table's list.
	guests := &identityInstance{auth: "Guests", outlets: []string{"console"}, tables: map[identityTable]bool{identityUsers: true}}
	served := []string{
		"CrewSessionUsers", "CrewListedUsers", "CrewUserRoles", "CrewHeldRoles", "CrewGroups", "CrewListedGroups", "CrewGroupRoles", "CrewListedGroupRoles", "CrewTakenRoles",
		"MembersSessionUsers", "MembersListedUsers", "MembersUserRoles", "MembersHeldRoles",
		"GuestsSessionUsers",
	}
	data := &tsAPIData{Methods: []*tsAPIMethod{{Name: "TakeCrewRole"}, {Name: "DeleteCrewGroup"}}}
	for _, name := range served {
		data.Resources = append(data.Resources, &tsAPIResource{Name: name})
	}
	part := func(key, name string) identityPart {
		return identityPart{Key: key, Name: name}
	}

	generator := &typescriptGenerator{client: &client{identity: []*identityInstance{crew, members, guests}}, outletName: "console"}
	want := []*tsAPIIdentity{
		{
			Auth: "Crew", Label: "Crew",
			Sides: []*tsAPIIdentitySide{{
				Scope: accesstypes.GlobalPermissionScope,
				Lists: []identityPart{
					part("users", "CrewListedUsers"), part("roles", "CrewHeldRoles"), part("groups", "CrewListedGroups"),
					part("groupRoles", "CrewListedGroupRoles"), part("takenRoles", "CrewTakenRoles"),
				},
				Methods: []identityPart{part("deleteGroup", "DeleteCrewGroup"), part("takeRole", "TakeCrewRole")},
			}},
		},
		{
			Auth: "Members", Label: "Members", RolesFrom: `Lakeside\'s Google or Microsoft`,
			Sides: []*tsAPIIdentitySide{{
				Scope: accesstypes.GlobalPermissionScope,
				Lists: []identityPart{part("users", "MembersListedUsers"), part("roles", "MembersHeldRoles")},
			}},
		},
		{
			Auth: "Guests", Label: "Guests",
			Sides: []*tsAPIIdentitySide{{
				Scope: accesstypes.GlobalPermissionScope,
				Lists: []identityPart{part("users", "GuestsSessionUsers")},
			}},
		},
	}
	if diff := cmp.Diff(want, generator.identityOn(data), cmp.AllowUnexported(identityPart{})); diff != "" {
		t.Errorf("identityOn() (-want +got):\n%s", diff)
	}
}
