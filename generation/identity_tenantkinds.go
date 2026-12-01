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
// statement that counts the table's rows under the user (@userId), the same count under
// each person of the second statement of TenantHoldings (heldPerson), and the number of
// its indexes besides its key, each of which loses an entry for each row.
type identityUserCascade struct {
	Table        string
	Count        string
	PersonCount  string
	IndexEntries int
}

// heldPerson is the id of one person the second statement of the store's TenantHoldings
// reads, each a row of the people the first found (TenantHoldingsSessionsSQL). It is
// written with the people's alias, as the first statement writes it: a bare name is read
// as a column of that name of the table a count reads, where the table has one, and the
// count would compare each row with itself.
const heldPerson = "p.UserId"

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
// (updateMutations).
func (c *client) identityDeleteCosts(inst *identityInstance) []identityDeleteCost {
	// withRow is what the delete of the row of the table of each domain's users a
	// membership, a person's role on a record or a place takes with it adds to the row's
	// cost.
	withRow := ""
	if table, ok := c.tableMap[inst.tableName(identityDomainUser)]; ok && inst.has(identityDomainUser) {
		withRow = fmt.Sprintf(" + resource.DeleteCost{IndexEntries: %d}.Mutations(0)", table.secondaryIndexes())
	}
	var costs []identityDeleteCost
	for _, field := range []struct {
		name    string
		kind    identityTable
		withRow string
	}{
		{"Membership", identityMemberships, withRow},
		{"Group", identityGroups, ""},
		{"GroupMember", identityGroupMembers, withRow},
		{"GroupRole", identityGroupRoles, ""},
		{"Role", identityRoles, ""},
		{"Identity", identityIdentities, ""},
		{"User", identityUsers, ""},
		{"DomainUser", identityDomainUser, ""},
	} {
		table, ok := c.tableMap[inst.tableName(field.kind)]
		if !ok || !inst.has(field.kind) {
			continue
		}
		costs = append(costs, identityDeleteCost{Field: field.name, Cost: fmt.Sprintf("resource.DeleteCost{IndexEntries: %d}.Mutations(0)", table.secondaryIndexes()) + field.withRow})
	}
	// The declarations of the roles held on a record write a change record with each write
	// (identityRecordUserRolesTemplate), so a row's delete costs its change record too,
	// counted at the most a record can cost: the generated store decides who it names.
	for _, field := range []struct {
		name    string
		kind    identityTable
		withRow string
	}{
		{"RecordMembership", identityRecordUserRoles, withRow},
		{"RecordGroupRole", identityRecordGroupRoles, ""},
	} {
		table, ok := c.tableMap[inst.tableName(field.kind)]
		if !ok || !inst.has(field.kind) {
			continue
		}
		costs = append(costs, identityDeleteCost{
			Field: field.name,
			Cost:  fmt.Sprintf("resource.DeleteCost{IndexEntries: %d}.Mutations(resource.ChangeRecordMutations())", table.secondaryIndexes()) + field.withRow,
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
			Count:        walk.count(name, key, "@userId"),
			PersonCount:  walk.count(name, key, heldPerson),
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
// of the user the expression user names (@userId, or a person of TenantHoldings), written
// from the user down: one route counts the rows its joins reach, and several count the
// table's key columns (key) of the rows any of them reaches, each row once.
func (w *userCascadeWalk) count(table string, key []string, user string) string {
	routes := w.routes(table)
	if len(routes) == 1 {
		return "(SELECT COUNT(*) " + w.from(table, routes[0], user) + ")"
	}
	columns := "c0." + strings.Join(key, ", c0.")
	selects := make([]string, 0, len(routes))
	for _, route := range routes {
		selects = append(selects, "SELECT "+columns+" "+w.from(table, route, user))
	}

	return "(SELECT COUNT(*) FROM (" + strings.Join(selects, " UNION DISTINCT ") + "))"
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
// under it joined by the link that leads up from it, the table itself last as c0, and the
// condition that the top's row is the user's. The top is the table whose link names the
// user's key by one column, held to user; any other last link joins the users table as
// the top, its key held to user.
func (w *userCascadeWalk) from(table string, route []deleteLink, user string) string {
	tables := make([]string, 0, len(route)+1)
	tables = append(tables, table)
	for _, link := range route {
		tables = append(tables, link.Table)
	}
	last := route[len(route)-1]
	top := len(route)
	condition := "c" + strconv.Itoa(top) + "." + w.key[0] + " = " + user
	if len(last.Columns) == 1 && slices.Equal(last.References, w.key) {
		top = len(route) - 1
		condition = "c" + strconv.Itoa(top) + "." + last.Columns[0] + " = " + user
	}
	statement := "FROM " + tables[top] + " c" + strconv.Itoa(top)
	for i := top - 1; i >= 0; i-- {
		link := route[i]
		match := make([]string, 0, len(link.Columns))
		for j, column := range link.Columns {
			match = append(match, "c"+strconv.Itoa(i)+"."+column+" = c"+strconv.Itoa(i+1)+"."+link.References[j])
		}
		statement += " JOIN " + tables[i] + " c" + strconv.Itoa(i) + " ON " + strings.Join(match, " AND ")
	}

	return statement + " WHERE " + condition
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

// TenantHoldingsSQL is the statement the store's TenantHoldings reads a tenant's people
// by, as a Go string literal, "" where the instance keeps no table a person holds
// something in a tenant by. The people come from the tenant's key, their ids read distinct
// from one branch for each way to hold something there, so a person who holds two things
// one way is one of the people once: a membership under the tenant's scope, a place in a
// group kept in the tenant, a role on one of its records, and a sign-in identity that came
// through its directory. Each person's holdings are a column each, reached by its
// table's column of the user, which the table has an index on: the username, every
// membership, every place with its group, every role on a record with its end, and every
// identity link with the tenants whose directory it came through. No read names an
// index: each of the three indexes by user holds every column its read uses, and the
// database chooses how to read. Left to choose on 2026-11-26, it read the group
// members' table whole for each person; left to choose on 2026-11-30, over 23,000
// places in groups, it read no table whole, on a database just loaded and on one with
// statistics. Each branch and each column is there where the store keeps the table its
// own per-person read reads. Nothing reads the tenant's list of its people.
func (d *identitySourceData) TenantHoldingsSQL() string {
	var people []string
	columns := []string{"p.UserId", "(SELECT u.Username FROM " + d.Tables.Users + " u WHERE u.Id = p.UserId) AS Username"}
	if d.has(identityMemberships) {
		people = append(people, "SELECT m.UserId FROM "+d.Policy.UserRoles+" m WHERE m.Kind = @kind AND m.Axis = @axis AND m.DomainId = @domain")
		columns = append(columns, "ARRAY(SELECT AS STRUCT m.Kind, m.Axis, m.DomainId, m.Role FROM "+d.Policy.UserRoles+
			" m WHERE m.UserId = p.UserId) AS Memberships")
	}
	if d.keepsGroups() {
		people = append(people, "SELECT gm.UserId FROM "+d.Policy.Groups+" g JOIN "+d.Policy.GroupMembers+" gm ON gm.GroupId = g.Id"+
			" WHERE g.Kind = @groupKind AND g.Axis = @groupAxis AND g.DomainId = @groupDomain")
		columns = append(columns, "ARRAY(SELECT AS STRUCT g.Id, g.Kind, g.Axis, g.DomainId FROM "+d.Policy.GroupMembers+
			" gm JOIN "+d.Policy.Groups+" g ON g.Id = gm.GroupId WHERE gm.UserId = p.UserId) AS Places")
	}
	if d.holdsRecordRoles() {
		people = append(people, "SELECT r.UserId FROM "+d.Policy.RecordUserRoles+" r WHERE r.Axis = @recordAxis AND r.DomainId = @recordDomain")
		columns = append(columns, "ARRAY(SELECT AS STRUCT r.Axis, r.DomainId, r.Resource, r.RecordId, r.Role, r.EndsAt FROM "+d.Policy.RecordUserRoles+
			" r WHERE r.UserId = p.UserId) AS RecordRoles")
	}
	if d.HasIdentities() {
		links := "ARRAY(SELECT AS STRUCT i.Id, i.Method, i.Connection"
		if directory := d.TenantDirectory(); directory != nil {
			people = append(people, "SELECT i.UserId FROM "+directory.Table+" d JOIN "+d.Tables.Identities+" i"+
				" ON i.Method = d."+directory.MethodColumn+" AND i.Connection = d."+directory.ConnectionColumn+" WHERE d."+directory.TenantColumn+" = @tenant")
			links += ", ARRAY(SELECT d." + directory.TenantColumn + " FROM " + directory.Table + " d" +
				" WHERE d." + directory.MethodColumn + " = i.Method AND d." + directory.ConnectionColumn + " = i.Connection) AS Tenants"
		}
		columns = append(columns, links+" FROM "+d.Tables.Identities+" i WHERE i.UserId = p.UserId) AS Links")
	}
	if len(people) == 0 {
		return ""
	}

	return strconv.Quote("SELECT " + strings.Join(columns, ", ") + " FROM (SELECT DISTINCT q.UserId FROM (" + strings.Join(people, " UNION ALL ") + ") q) p ORDER BY p.UserId")
}

// TenantHoldingsSessionsSQL is the second statement the store's TenantHoldings reads by,
// as a Go string literal, over the people the first found (@people, each heldPerson):
// each person's sessions that have not ended, by the sessions table's column of the user,
// each with whether its impersonation record stands, by the record's key; the records the
// person holds as actor that have not ended, by the impersonations table's column of the
// actor's name joined to the person's username, each with whether its session stands, by
// the session's key; and what the database removes with the person's row, a count for
// each table of UserCascades (WithUser0 on), as RowsWithUser counts them. The records are
// read where the store keeps the impersonations table, as its own reads of them are.
func (d *identitySourceData) TenantHoldingsSessionsSQL() string {
	sessions := "ARRAY(SELECT AS STRUCT s.Id"
	if d.has(identityImpersonations) {
		sessions += ", EXISTS (SELECT 1 FROM " + d.Tables.Impersonations + " r WHERE r.SessionId = s.Id AND r.EndedAt IS NULL) AS Record"
	}
	columns := []string{
		heldPerson,
		sessions + " FROM " + d.Tables.Sessions + " s WHERE s.UserId = " + heldPerson + " AND s.Expired = FALSE) AS Sessions",
	}
	if d.has(identityImpersonations) {
		columns = append(columns, "ARRAY(SELECT AS STRUCT r.SessionId, EXISTS (SELECT 1 FROM "+d.Tables.Sessions+" s WHERE s.Id = r.SessionId AND s.Expired = FALSE) AS Session"+
			" FROM "+d.Tables.Users+" u JOIN "+d.Tables.Impersonations+" r ON r.ActorUsername = u.Username"+
			" WHERE u.Id = "+heldPerson+" AND r.ActorRealm IS NULL AND r.EndedAt IS NULL) AS Held")
	}
	for i, cascade := range d.userCascades {
		columns = append(columns, cascade.PersonCount+" AS WithUser"+strconv.Itoa(i))
	}

	return strconv.Quote("SELECT " + strings.Join(columns, ", ") + " FROM (SELECT id AS UserId FROM UNNEST(@people) AS id) p ORDER BY " + heldPerson)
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
