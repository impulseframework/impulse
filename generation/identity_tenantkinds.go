package generation

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// What a tenant's delete costs its rows by in an auth's tables. The identity package
// takes what the auth holds for a tenant as kinds of the tenant's delete
// (identity.Manager.TenantKinds), each taking its rows while their cost fits what the
// remove has left; the generated store answers what one row of each table costs
// (identity.Store.DeleteCosts) and what the database removes with a user's row
// (identity.Store.RowsWithUser), both read off the schema here.

// identityDeleteCost is one field of the store's DeleteCosts: the field of
// identity.TenantDeleteCosts, and the Go expression of what the delete of one row of its
// table costs.
type identityDeleteCost struct {
	Field string
	Cost  string
}

// identityUserCascade is a table whose rows the database removes with a user's row by a
// foreign key declared ON DELETE CASCADE, straight or through another such table: the
// statement that counts the table's rows under the user (@userId), the statement that
// counts them under each of the people the store's TenantHoldings found (@people), a row
// for each person who has any, and the number of its indexes besides its key, each of
// which loses an entry for each row.
type identityUserCascade struct {
	Table        string
	Count        string
	PeopleCount  string
	IndexEntries int
}

// withdrawnColumns are the columns of the mail links table the withdrawal of an
// invitation writes (the store's ConsumeMailLink).
var withdrawnColumns = []string{"ConsumedAt", "WithdrawnAt"}

// sessionEndColumns are the columns of the sessions table the ending of a session writes
// (the store's EndSession), and impersonationEndColumns those of the impersonations table
// the ending of an impersonation record writes (the store's EndImpersonation).
var (
	sessionEndColumns       = []string{"Expired", "UpdatedAt"}
	impersonationEndColumns = []string{"EndedAt", "EndReason"}
)

// identityDeleteCosts reads what the delete of one row of each of the instance's tables
// a tenant's delete takes costs, for the tables the schema holds: the delete and an entry
// out of each of the table's indexes besides its key, with no change record, since the
// instance's declarations write none (defaultConfig), but for the roles held on a record,
// whose declarations write one. A membership's delete, a person's role on a record's and
// a place's each take the person's row of the table of each domain's users with them, and
// cost its delete too: a place a tenant's delete takes is in one of the tenant's groups,
// which writes one row a place. An invitation's withdrawal, a session's end and an
// impersonation record's end each cost what an update of the columns they write costs
// (updateMutations). A delete of a permission row through the store, a membership, a
// place, a group's role, a role or a role on a record, writes its place's row of the table
// of changes beside it (policyChanged), and costs what an update of the row's ChangedAt
// costs, at the most once a row: rows of one place a remove deletes write the one row. A
// group's delete writes the row of every place the group has a row in, before the delete
// is buffered (policyChangedOfGroup), and a group's cost carries one: the row of where the
// group is kept. A tenant's delete counts a group at its cost and its members', its roles'
// and its roles on records' costs, each of which carries a row too, so its count covers
// every row the group's delete writes. The remove of a group's own delete counts none of
// them: the store's delete leaves room for them in every remove, at PolicyChange a place
// (resource.PatchSet.DeleteLeaving).
func (c *client) identityDeleteCosts(inst *identityInstance) []identityDeleteCost {
	// withRow is what the delete of the row of the table of each domain's users a
	// membership, a person's role on a record or a place takes with it adds to the row's
	// cost.
	withRow := ""
	if table, ok := c.tableMap[inst.tableName(identityDomainUser)]; ok && inst.has(identityDomainUser) {
		withRow = fmt.Sprintf(" + resource.DeleteCost{IndexEntries: %d}.Mutations(0)", table.secondaryIndexes())
	}
	// change is what the write of a place's row of the table of changes costs, and
	// withChange what the one a permission row's delete writes beside it adds to the row's
	// cost; neither where the instance holds no such table.
	change, withChange := "", ""
	if table, ok := c.tableMap[inst.tableName(identityPolicyChange)]; ok && inst.has(identityPolicyChange) {
		change = strconv.Itoa(table.updateMutations([]string{"ChangedAt"}))
		withChange = " + " + change
	}
	var costs []identityDeleteCost
	for _, field := range []struct {
		name     string
		kind     identityTable
		withRows string
	}{
		{"Membership", identityMemberships, withRow + withChange},
		{"Group", identityGroups, withChange},
		{"GroupMember", identityGroupMembers, withRow + withChange},
		{"GroupRole", identityGroupRoles, withChange},
		{"Role", identityRoles, withChange},
		{"Identity", identityIdentities, ""},
		{"User", identityUsers, ""},
		{"DomainUser", identityDomainUser, ""},
	} {
		table, ok := c.tableMap[inst.tableName(field.kind)]
		if !ok || !inst.has(field.kind) {
			continue
		}
		costs = append(costs, identityDeleteCost{Field: field.name, Cost: fmt.Sprintf("resource.DeleteCost{IndexEntries: %d}.Mutations(0)", table.secondaryIndexes()) + field.withRows})
	}
	// The declarations of the roles held on a record write a change record with each write
	// (identityRecordUserRolesTemplate), so a row's delete costs its change record too,
	// counted at the most a record can cost: the generated store decides who it names.
	for _, field := range []struct {
		name     string
		kind     identityTable
		withRows string
	}{
		{"RecordMembership", identityRecordUserRoles, withRow + withChange},
		{"RecordGroupRole", identityRecordGroupRoles, withChange},
	} {
		table, ok := c.tableMap[inst.tableName(field.kind)]
		if !ok || !inst.has(field.kind) {
			continue
		}
		costs = append(costs, identityDeleteCost{
			Field: field.name,
			Cost:  fmt.Sprintf("resource.DeleteCost{IndexEntries: %d}.Mutations(resource.ChangeRecordMutations())", table.secondaryIndexes()) + field.withRows,
		})
	}
	for _, field := range []struct {
		name    string
		kind    identityTable
		columns []string
	}{
		{"Invitation", identityMailLinks, withdrawnColumns},
		{"SessionEnd", identitySessions, sessionEndColumns},
		{"ImpersonationEnd", identityImpersonations, impersonationEndColumns},
	} {
		table, ok := c.tableMap[inst.tableName(field.kind)]
		if !ok || !inst.has(field.kind) {
			continue
		}
		costs = append(costs, identityDeleteCost{Field: field.name, Cost: strconv.Itoa(table.updateMutations(field.columns))})
	}
	if change != "" {
		costs = append(costs, identityDeleteCost{Field: "PolicyChange", Cost: change})
	}

	return costs
}

// updateMutations is what an update of the columns on one row of the table costs in a
// commit, as Spanner was measured to count it on the real service: one for each column of
// the table's key, one for each column the update writes, and for each index besides the
// key that holds a written column, two where a written column is in the index's key, since
// its entry is deleted and written again, and otherwise one and one more for each written
// column the index stores, since its entry is updated. The withdrawal of an invitation,
// which writes two columns of a table with one index keyed on one of them and one index
// that stores both, was counted eight.
func (t *tableMetadata) updateMutations(columns []string) int {
	mutations := len(t.keyColumns()) + len(columns)
	for _, index := range t.Indexes {
		if index.PrimaryKey {
			continue
		}
		keyed := slices.ContainsFunc(index.Key, func(column indexColumn) bool {
			return slices.Contains(columns, column.Column)
		})
		stored := 0
		for _, column := range index.Storing {
			if slices.Contains(columns, column) {
				stored++
			}
		}
		switch {
		case keyed:
			mutations += 2
		case stored > 0:
			mutations += 1 + stored
		}
	}

	return mutations
}

// identityUserCascades reads the tables whose rows the database removes with a row of
// the users table, in name order: each with a foreign key declared ON DELETE CASCADE to
// the users table, and each with one to such a table, nearest first. A table's foreign
// keys to itself, and to a table found no nearer to the users than it, are not followed.
func (c *client) identityUserCascades(users string) []identityUserCascade {
	usersTable, ok := c.tableMap[users]
	if !ok || len(usersTable.keyColumns()) != 1 {
		return nil
	}
	names := make([]string, 0, len(c.tableMap))
	for name := range c.tableMap {
		names = append(names, name)
	}
	slices.Sort(names)

	walk := &userCascadeWalk{users: users, key: usersTable.keyColumns(), depth: map[string]int{users: 0}, links: map[string][]deleteLink{}}
	for depth := 1; ; depth++ {
		var found []string
		for _, name := range names {
			if _, reached := walk.depth[name]; reached {
				continue
			}
			for _, foreignKey := range c.tableMap[name].ForeignKeys {
				_, reached := walk.depth[foreignKey.ReferencedTable]
				if foreignKey.DeleteRule != cascadeDeleteAction || foreignKey.ReferencedTable == name || !reached {
					continue
				}
				walk.links[name] = append(walk.links[name], foreignKey.link(c.tableMap[name]))
			}
			if len(walk.links[name]) > 0 {
				found = append(found, name)
			}
		}
		if len(found) == 0 {
			break
		}
		for _, name := range found {
			walk.depth[name] = depth
		}
	}

	var cascades []identityUserCascade
	for _, name := range names {
		if len(walk.links[name]) == 0 {
			continue
		}
		key := c.tableMap[name].keyColumns()
		cascades = append(cascades, identityUserCascade{
			Table:        name,
			Count:        walk.count(name, key),
			PeopleCount:  walk.peopleCount(name, key),
			IndexEntries: c.tableMap[name].secondaryIndexes(),
		})
	}

	return cascades
}

// userCascadeWalk is the tables found to hang on the users table by foreign keys declared
// ON DELETE CASCADE: how many such keys each is from the users table, and the keys that
// lead nearer.
type userCascadeWalk struct {
	users string
	key   []string
	depth map[string]int
	links map[string][]deleteLink
}

// count is the statement that counts the rows of table the database removes with the row
// of the user @userId names, written from the user down: one route counts the rows its
// joins reach, and several count the table's key columns (key) of the rows any of them
// reaches, each row once.
func (w *userCascadeWalk) count(table string, key []string) string {
	routes := w.routes(table)
	if len(routes) == 1 {
		from, user := w.from(table, routes[0])

		return "(SELECT COUNT(*) " + from + " WHERE " + user + " = @userId)"
	}
	columns := "c0." + strings.Join(key, ", c0.")
	selects := make([]string, 0, len(routes))
	for _, route := range routes {
		from, user := w.from(table, route)
		selects = append(selects, "SELECT "+columns+" "+from+" WHERE "+user+" = @userId")
	}

	return "(SELECT COUNT(*) FROM (" + strings.Join(selects, " UNION DISTINCT ") + "))"
}

// peopleCount is the statement that counts the rows of table the database removes with
// the rows of the users @people names, as count counts them for one, in one statement for
// all of them: a row for each user who has any, the user's id (UserId) and the count
// (WithUser). One route groups the rows its joins reach by the user; several read the
// table's key columns (key) of the rows each reaches with the user it was reached from
// (OfUser), and group them by the user, so a row two routes reach for one user is counted
// once for that user.
func (w *userCascadeWalk) peopleCount(table string, key []string) string {
	routes := w.routes(table)
	if len(routes) == 1 {
		from, user := w.from(table, routes[0])

		return "SELECT " + user + " AS UserId, COUNT(*) AS WithUser " + from + " WHERE " + user + " IN UNNEST(@people) GROUP BY " + user
	}
	columns := "c0." + strings.Join(key, ", c0.")
	selects := make([]string, 0, len(routes))
	for _, route := range routes {
		from, user := w.from(table, route)
		selects = append(selects, "SELECT "+user+" AS OfUser, "+columns+" "+from+" WHERE "+user+" IN UNNEST(@people)")
	}

	return "SELECT c.OfUser AS UserId, COUNT(*) AS WithUser FROM (" + strings.Join(selects, " UNION DISTINCT ") + ") c GROUP BY c.OfUser"
}

// routes lists the ways a row of table hangs on the users table: each the links from the
// table up, one at each table, the last of which leads to the users table, in the order
// of each table's links.
func (w *userCascadeWalk) routes(table string) [][]deleteLink {
	var routes [][]deleteLink
	for _, link := range w.links[table] {
		if link.Table == w.users {
			routes = append(routes, []deleteLink{link})

			continue
		}
		for _, above := range w.routes(link.Table) {
			routes = append(routes, append([]deleteLink{link}, above...))
		}
	}

	return routes
}

// from is one route of table written from the user down: the route's top, then each table
// under it joined by the link that leads up from it, the table itself last as c0; and
// user, the column of the top that holds the user's id. The top is the table whose link
// names the user's key by one column, and user that column; any other last link joins the
// users table as the top, and user is its key.
func (w *userCascadeWalk) from(table string, route []deleteLink) (from, user string) {
	tables := make([]string, 0, len(route)+1)
	tables = append(tables, table)
	for _, link := range route {
		tables = append(tables, link.Table)
	}
	last := route[len(route)-1]
	top := len(route)
	user = "c" + strconv.Itoa(top) + "." + w.key[0]
	if len(last.Columns) == 1 && slices.Equal(last.References, w.key) {
		top = len(route) - 1
		user = "c" + strconv.Itoa(top) + "." + last.Columns[0]
	}
	from = "FROM " + tables[top] + " c" + strconv.Itoa(top)
	for i := top - 1; i >= 0; i-- {
		link := route[i]
		match := make([]string, 0, len(link.Columns))
		for j, column := range link.Columns {
			match = append(match, "c"+strconv.Itoa(i)+"."+column+" = c"+strconv.Itoa(i+1)+"."+link.References[j])
		}
		from += " JOIN " + tables[i] + " c" + strconv.Itoa(i) + " ON " + strings.Join(match, " AND ")
	}

	return from, user
}

// DeleteCosts are the fields of the store's DeleteCosts (identityDeleteCosts).
func (d *identitySourceData) DeleteCosts() []identityDeleteCost {
	return d.deleteCosts
}

// UserCascades are the tables the database removes rows of with a user's
// (identityUserCascades).
func (d *identitySourceData) UserCascades() []identityUserCascade {
	return d.userCascades
}

// The store's TenantHoldings reads a tenant's people by one statement from the tenant's
// key, then what they hold by one statement for each kind, each over all of them at once:
// the ids the first statement read are the parameter people, and each statement reads its
// table's rows of those people by the table's column of the user (IN UNNEST(@people)),
// each row carrying the person's id (UserId) so the store matches it to the person. A
// lookup for each person, a subquery a statement makes for each of its rows, is a call to
// another server for each person once the database has spread a table's rows over several
// servers, which it does as the table grows; one statement over all the people makes one
// call to each server that holds some of their rows. No statement names an index: the
// database chooses how to read. Each statement is there where the store keeps the tables
// it reads, as the store's own read of the same kind for one person is, and answers ""
// where it is not.

// TenantHoldingsSQL is the statement the store's TenantHoldings finds a tenant's people
// by, as a Go string literal, "" where the instance keeps no table a person holds
// something in a tenant by. The people come from the tenant's key, their ids read distinct
// from one branch for each way to hold something there, so a person who holds two things
// one way is one of the people once: a membership under the tenant's scope, a place in a
// group kept in the tenant, a role on one of its records, and a sign-in identity that came
// through its directory. Nothing reads the tenant's list of its people.
func (d *identitySourceData) TenantHoldingsSQL() string {
	var people []string
	if d.has(identityMemberships) {
		people = append(people, "SELECT m.UserId FROM "+d.Policy.UserRoles+" m WHERE m.Kind = @kind AND m.Axis = @axis AND m.DomainId = @domain")
	}
	if d.keepsGroups() {
		people = append(people, "SELECT gm.UserId FROM "+d.Policy.Groups+" g JOIN "+d.Policy.GroupMembers+" gm ON gm.GroupId = g.Id"+
			" WHERE g.Kind = @groupKind AND g.Axis = @groupAxis AND g.DomainId = @groupDomain")
	}
	if d.holdsRecordRoles() {
		people = append(people, "SELECT r.UserId FROM "+d.Policy.RecordUserRoles+" r WHERE r.Axis = @recordAxis AND r.DomainId = @recordDomain")
	}
	if directory := d.TenantDirectory(); directory != nil && d.HasIdentities() {
		people = append(people, "SELECT i.UserId FROM "+directory.Table+" d JOIN "+d.Tables.Identities+" i"+
			" ON i.Method = d."+directory.MethodColumn+" AND i.Connection = d."+directory.ConnectionColumn+" WHERE d."+directory.TenantColumn+" = @tenant")
	}
	if len(people) == 0 {
		return ""
	}

	return strconv.Quote("SELECT DISTINCT p.UserId FROM (" + strings.Join(people, " UNION ALL ") + ") p ORDER BY p.UserId")
}

// TenantHoldingsAccountsSQL is the statement the store's TenantHoldings reads the people's
// accounts by, as a Go string literal: the username of each whose row stands, by the users
// table's key.
func (d *identitySourceData) TenantHoldingsAccountsSQL() string {
	return strconv.Quote("SELECT u.Id AS UserId, u.Username FROM " + d.Tables.Users + " u WHERE u.Id IN UNNEST(@people)")
}

// TenantHoldingsMembershipsSQL is the statement the store's TenantHoldings reads every
// membership of the people by, wherever held, as a Go string literal, "" where the
// instance keeps no memberships.
func (d *identitySourceData) TenantHoldingsMembershipsSQL() string {
	if !d.has(identityMemberships) {
		return ""
	}

	return strconv.Quote("SELECT m.UserId, m.Kind, m.Axis, m.DomainId, m.Role FROM " + d.Policy.UserRoles + " m WHERE m.UserId IN UNNEST(@people)")
}

// TenantHoldingsPlacesSQL is the statement the store's TenantHoldings reads every place of
// the people in a group by, with where the group is kept, as a Go string literal, "" where
// the instance keeps no groups.
func (d *identitySourceData) TenantHoldingsPlacesSQL() string {
	if !d.keepsGroups() {
		return ""
	}

	return strconv.Quote("SELECT gm.UserId, g.Id, g.Kind, g.Axis, g.DomainId FROM " + d.Policy.GroupMembers + " gm JOIN " + d.Policy.Groups +
		" g ON g.Id = gm.GroupId WHERE gm.UserId IN UNNEST(@people)")
}

// TenantHoldingsRecordRolesSQL is the statement the store's TenantHoldings reads every
// role of the people on a record by, with its end, as a Go string literal, "" where the
// instance keeps no roles held on a record.
func (d *identitySourceData) TenantHoldingsRecordRolesSQL() string {
	if !d.holdsRecordRoles() {
		return ""
	}

	return strconv.Quote("SELECT r.UserId, r.Axis, r.DomainId, r.Resource, r.RecordId, r.Role, r.EndsAt FROM " + d.Policy.RecordUserRoles +
		" r WHERE r.UserId IN UNNEST(@people)")
}

// TenantHoldingsLinksSQL is the statement the store's TenantHoldings reads every identity
// link of the people by, as a Go string literal, "" where the instance keeps no
// identities.
func (d *identitySourceData) TenantHoldingsLinksSQL() string {
	if !d.HasIdentities() {
		return ""
	}

	return strconv.Quote("SELECT i.UserId, i.Id, i.Method, i.Connection FROM " + d.Tables.Identities + " i WHERE i.UserId IN UNNEST(@people)")
}

// TenantHoldingsDirectoryTenantsSQL is the statement the store's TenantHoldings reads the
// tenants whose directory one of the people's identity links came through by, a row for
// each link and tenant, as a Go string literal, "" where the tenant record declares no
// directory or the instance keeps no identities.
func (d *identitySourceData) TenantHoldingsDirectoryTenantsSQL() string {
	directory := d.TenantDirectory()
	if directory == nil || !d.HasIdentities() {
		return ""
	}

	return strconv.Quote("SELECT i.UserId, d." + directory.TenantColumn + " AS Tenant FROM " + d.Tables.Identities + " i JOIN " + directory.Table +
		" d ON d." + directory.MethodColumn + " = i.Method AND d." + directory.ConnectionColumn + " = i.Connection WHERE i.UserId IN UNNEST(@people)")
}

// TenantHoldingsSessionsSQL is the statement the store's TenantHoldings reads the people's
// sessions that have not ended by, as a Go string literal, each with whether its
// impersonation record stands where the instance keeps the impersonations table. The
// record is joined by its key, which is its session's id, so a session is one row with
// its record or with none (LEFT JOIN); that the record has not ended is a condition of the
// join, so a session whose record has ended is read with Record false, not left out.
func (d *identitySourceData) TenantHoldingsSessionsSQL() string {
	if !d.has(identityImpersonations) {
		return strconv.Quote("SELECT s.UserId, s.Id FROM " + d.Tables.Sessions + " s WHERE s.UserId IN UNNEST(@people) AND s.Expired = FALSE")
	}

	return strconv.Quote("SELECT s.UserId, s.Id, r.SessionId IS NOT NULL AS Record FROM " + d.Tables.Sessions + " s LEFT JOIN " + d.Tables.Impersonations +
		" r ON r.SessionId = s.Id AND r.EndedAt IS NULL WHERE s.UserId IN UNNEST(@people) AND s.Expired = FALSE")
}

// TenantHoldingsHeldSQL is the statement the store's TenantHoldings reads the
// impersonation records the people hold as actor that have not ended by, as a Go string
// literal, "" where the instance keeps no impersonations table: by the records' column of
// the actor's name joined to each person's username, an actor another realm signed in
// being someone else, each with whether its session stands. The session is joined by its
// key, its id, so a record is one row with its session or with none (LEFT JOIN); that the
// session has not ended is a condition of the join, so a record whose session has ended
// is read with Session false, not left out.
func (d *identitySourceData) TenantHoldingsHeldSQL() string {
	if !d.has(identityImpersonations) {
		return ""
	}

	return strconv.Quote("SELECT u.Id AS UserId, r.SessionId, s.Id IS NOT NULL AS Session FROM " + d.Tables.Users + " u JOIN " + d.Tables.Impersonations +
		" r ON r.ActorUsername = u.Username LEFT JOIN " + d.Tables.Sessions + " s ON s.Id = r.SessionId AND s.Expired = FALSE" +
		" WHERE u.Id IN UNNEST(@people) AND r.ActorRealm IS NULL AND r.EndedAt IS NULL")
}

// TenantHoldingsWithUserSQL is the statement the store's TenantHoldings reads what the
// database removes with the people's account rows by, as a Go string literal, "" where it
// removes nothing: for each table of UserCascades, each person's count of its rows
// (PeopleCount), with the table's place among them (CascadeAt, 0 on), the tables' counts
// one after another (UNION ALL).
func (d *identitySourceData) TenantHoldingsWithUserSQL() string {
	counts := make([]string, 0, len(d.userCascades))
	for i, cascade := range d.userCascades {
		counts = append(counts, "SELECT "+strconv.Itoa(i)+" AS CascadeAt, w.UserId, w.WithUser FROM ("+cascade.PeopleCount+") w")
	}
	if len(counts) == 0 {
		return ""
	}

	return strconv.Quote(strings.Join(counts, " UNION ALL "))
}

// RowsWithUserSQL is the statement the store's RowsWithUser counts by, as a Go string
// literal: one count for each table of UserCascades, in their order.
func (d *identitySourceData) RowsWithUserSQL() string {
	counts := make([]string, 0, len(d.userCascades))
	for _, cascade := range d.userCascades {
		counts = append(counts, cascade.Count)
	}

	return strconv.Quote("SELECT " + strings.Join(counts, ", "))
}
