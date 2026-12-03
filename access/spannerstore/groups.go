package spannerstore

import (
	"context"
	"fmt"
	"slices"

	"cloud.google.com/go/spanner"
	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/access/internal/policy"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/internal/spannertxn"
	"google.golang.org/grpc/codes"
)

// The groups of people: three tables beside the memberships, named
// {Prefix}{Store}{Groups|GroupMembers|GroupRoles}. A group is a row under the
// id its creator generated, kept in the global partition or in one domain
// (Kind, Axis, DomainId, as a membership spells where it is held, less the
// every-domain kind); its name is held to one group where it is kept by a
// unique index. A member is a (group, user) row and a group's role a (group,
// scope, role) row; each names its group by a foreign key, so a member or a
// role of a group that is not there cannot be written and a group with either
// cannot be deleted.

// Column and query-parameter names of the group tables.
const (
	colID      = "Id"
	colName    = "Name"
	colGroupID = "GroupId"

	paramGroup       = "group"
	paramDescription = "description"
)

// groupStatements are the group tables' statements, built once with the
// store's table names.
type groupStatements struct {
	setDescription string
	deleteGroup    string
	deleteHeld     []string
	group          string
	listGroups     string
	listMembers    string
	listUserGroups string
	listRoles      string
	listUserRoles  string
	listRoleGroups string
	countMembersIn string
	listRolesIn    string
	roleHeld       string
	deleteEndedOf  string
	heldInDomain   string
	endedInDomain  string
	readGroups     string
	readMembers    string
	readRoles      string

	// endedInDomainPlaces selects the places of the rows endedInDomain deletes, and
	// rolePlaces and recordRolePlaces the places of a group's roles and of its roles on
	// records, which a group's deletion deletes: each read before its delete, so the
	// changed rows of those places are written with it.
	endedInDomainPlaces string
	rolePlaces          string
	recordRolePlaces    string

	// readGroupsAt, readMembersAt and readRolesAt read the rows of one place
	// (placeReads): the groups kept there, their members, and the roles groups hold there.
	readGroupsAt  string
	readMembersAt string
	readRolesAt   string
}

func newGroupStatements(n *tableNames) groupStatements {
	return groupStatements{
		setDescription: fmt.Sprintf("UPDATE %s SET Description = @description, UpdatedAt = PENDING_COMMIT_TIMESTAMP() WHERE Id = @group", n.groups),
		deleteGroup:    fmt.Sprintf("DELETE FROM %s WHERE Id = @group", n.groups),
		deleteHeld: []string{
			fmt.Sprintf("DELETE FROM %s WHERE GroupId = @group", n.groupMembers),
			fmt.Sprintf("DELETE FROM %s WHERE GroupId = @group", n.groupRoles),
			fmt.Sprintf("DELETE FROM %s WHERE GroupId = @group", n.recordGroupRoles),
			fmt.Sprintf("DELETE FROM %s WHERE GroupId = @group", n.domainUsers),
		},
		group: fmt.Sprintf("SELECT Id, Kind, Axis, DomainId, Name, Description FROM %s WHERE Id = @group", n.groups),
		listGroups: fmt.Sprintf("SELECT Id, Kind, Axis, DomainId, Name, Description FROM %s WHERE Kind = @kind AND Axis = @axis AND DomainId = @domain ORDER BY Name",
			n.groups),
		listMembers: fmt.Sprintf("SELECT UserId FROM %s WHERE GroupId = @group AND %s ORDER BY UserId", n.groupMembers, counting("")),
		listUserGroups: fmt.Sprintf("SELECT g.Id, g.Kind, g.Axis, g.DomainId, g.Name, g.Description FROM %s m JOIN %s g ON g.Id = m.GroupId WHERE m.UserId = @user AND %s ORDER BY g.Id",
			n.groupMembers, n.groups, counting("m.")),
		listRoles: fmt.Sprintf("SELECT Kind, Axis, DomainId, Role, StartsAt, EndsAt FROM %s WHERE GroupId = @group AND %s ORDER BY Kind, Axis, DomainId, Role", n.groupRoles, counting("")),
		listUserRoles: fmt.Sprintf(`SELECT g.Id, g.Kind, g.Axis, g.DomainId, r.Kind, r.Axis, r.DomainId, r.Role
FROM %s m JOIN %s g ON g.Id = m.GroupId JOIN %s r ON r.GroupId = m.GroupId
WHERE m.UserId = @user AND %s AND %s ORDER BY r.Kind, r.Axis, r.DomainId, r.Role, g.Id`, n.groupMembers, n.groups, n.groupRoles, counting("m."), counting("r.")),
		listRoleGroups: fmt.Sprintf(`SELECT g.Id, g.Kind, g.Axis, g.DomainId, g.Name, g.Description
FROM %s r JOIN %s g ON g.Id = r.GroupId
WHERE r.Kind = @kind AND r.Axis = @axis AND r.DomainId = @domain AND r.Role = @role AND %s ORDER BY g.Name, g.Id`, n.groupRoles, n.groups, counting("r.")),
		countMembersIn: fmt.Sprintf(`SELECT m.GroupId, COUNT(*)
FROM %s g JOIN %s m ON m.GroupId = g.Id
WHERE g.Kind = @kind AND g.Axis = @axis AND g.DomainId = @domain AND %s GROUP BY m.GroupId`, n.groups, n.groupMembers, standing("m.")),
		listRolesIn: fmt.Sprintf(`SELECT r.GroupId, r.Kind, r.Axis, r.DomainId, r.Role, r.StartsAt, r.EndsAt
FROM %s g JOIN %s r ON r.GroupId = g.Id
WHERE g.Kind = @kind AND g.Axis = @axis AND g.DomainId = @domain AND %s ORDER BY r.GroupId, r.Kind, r.Axis, r.DomainId, r.Role`, n.groups, n.groupRoles, standing("r.")),
		roleHeld: fmt.Sprintf("SELECT 1 FROM %s WHERE Kind = @kind AND Axis = @axis AND DomainId = @domain AND Role = @role AND %s LIMIT 1",
			n.groupRoles, standing("")),
		deleteEndedOf: fmt.Sprintf("DELETE FROM %s WHERE Kind = @kind AND Axis = @axis AND DomainId = @domain AND Role = @role AND %s", n.groupRoles, ended),
		// The group roles held in one domain that read a role's every-domain row.
		heldInDomain:  fmt.Sprintf("SELECT u.DomainId FROM %s u WHERE %s AND %s ORDER BY u.DomainId LIMIT 1", n.groupRoles, readsEveryDomainRow(n.roles), standing("u.")),
		endedInDomain: "DELETE " + endedInDomain(n.groupRoles, n.roles),
		readGroups:    fmt.Sprintf("SELECT Id, Kind, Axis, DomainId FROM %s", n.groups),
		readMembers:   fmt.Sprintf("SELECT GroupId, UserId, StartsAt, EndsAt FROM %s", n.groupMembers),
		readRoles:     fmt.Sprintf("SELECT GroupId, Kind, Axis, DomainId, Role, StartsAt, EndsAt FROM %s", n.groupRoles),

		endedInDomainPlaces: "SELECT DISTINCT u.Kind, u.Axis, u.DomainId " + endedInDomain(n.groupRoles, n.roles),
		rolePlaces:          fmt.Sprintf("SELECT DISTINCT Kind, Axis, DomainId FROM %s WHERE GroupId = @group", n.groupRoles),
		recordRolePlaces:    fmt.Sprintf("SELECT DISTINCT '%s' AS Kind, Axis, DomainId FROM %s WHERE GroupId = @group", policy.KindDomain, n.recordGroupRoles),

		readGroupsAt: fmt.Sprintf("SELECT Id, Kind, Axis, DomainId FROM %s %s", n.groups, wherePlace),
		readMembersAt: fmt.Sprintf("SELECT m.GroupId, m.UserId, m.StartsAt, m.EndsAt FROM %s m JOIN %s g ON g.Id = m.GroupId WHERE g.Kind = @kind AND g.Axis = @axis AND g.DomainId = @domain",
			n.groupMembers, n.groups),
		readRolesAt: fmt.Sprintf("SELECT GroupId, Kind, Axis, DomainId, Role, StartsAt, EndsAt FROM %s %s", n.groupRoles, wherePlace),
	}
}

// groupDDL returns the group tables' schema statements. A group's Kind is
// checked against the two places a group is kept, and a group's role's against
// the three a role is held in.
func (s *Store) groupDDL() []string {
	n := s.names

	return []string{
		fmt.Sprintf(`CREATE TABLE %s (
  Id STRING(36) NOT NULL,
  Kind STRING(16) NOT NULL,
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  Name STRING(128) NOT NULL,
  Description STRING(MAX) NOT NULL,
  UpdatedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT %sKind CHECK (Kind IN ('%s', '%s')),
) PRIMARY KEY (Id)`, n.groups, n.groups, policy.KindGlobal, policy.KindDomain),
		fmt.Sprintf(`CREATE UNIQUE INDEX %s ON %s (Kind, Axis, DomainId, Name) STORING (Description)`, n.groupsByName, n.groups),
		fmt.Sprintf(`CREATE TABLE %s (
  GroupId STRING(36) NOT NULL,
  UserId STRING(320) NOT NULL,
  StartsAt TIMESTAMP,
  EndsAt TIMESTAMP,
  CreatedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT %sGroup FOREIGN KEY (GroupId) REFERENCES %s (Id),
) PRIMARY KEY (GroupId, UserId)`, n.groupMembers, n.groupMembers, n.groups),
		fmt.Sprintf(`CREATE INDEX %s ON %s (UserId, GroupId) STORING (StartsAt, EndsAt)`, n.groupMembersIndex, n.groupMembers),
		fmt.Sprintf(`CREATE TABLE %s (
  GroupId STRING(36) NOT NULL,
  Kind STRING(16) NOT NULL,
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  Role STRING(128) NOT NULL,
  StartsAt TIMESTAMP,
  EndsAt TIMESTAMP,
  CreatedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT %sKind CHECK (Kind IN ('%s', '%s', '%s')),
  CONSTRAINT %sGroup FOREIGN KEY (GroupId) REFERENCES %s (Id),
) PRIMARY KEY (GroupId, Kind, Axis, DomainId, Role)`, n.groupRoles, n.groupRoles, policy.KindGlobal, policy.KindDomain, policy.KindEvery, n.groupRoles, n.groups),
		fmt.Sprintf(`CREATE INDEX %s ON %s (Kind, Axis, DomainId, Role) STORING (StartsAt, EndsAt)`, n.groupRolesIndex, n.groupRoles),
	}
}

// readGroups reads the groups, their members and the roles they hold into the
// records, inside the policy read's transaction, by the statements of reads.
func (s *Store) readGroups(ctx context.Context, txn *spanner.ReadOnlyTransaction, reads *policyReads, records *policy.Records) error {
	err := txn.Query(ctx, reads.groups).Do(func(row *spanner.Row) error {
		var id, kind, axis, domain string
		if err := row.Columns(&id, &kind, &axis, &domain); err != nil {
			return errors.Wrap(err, "spanner.Row.Columns()")
		}
		scope, err := policy.GroupFromColumns(kind, axis, domain)
		if err != nil {
			return errors.Wrap(err, "policy.GroupFromColumns()")
		}
		records.Groups = append(records.Groups, policy.Group{ID: accesstypes.Group(id), Scope: scope})

		return nil
	})
	if err != nil {
		return errors.Wrap(err, "spanner.ReadOnlyTransaction.Query() groups")
	}

	err = txn.Query(ctx, reads.groupMembers).Do(func(row *spanner.Row) error {
		var group, user string
		var start, end spanner.NullTime
		if err := row.Columns(&group, &user, &start, &end); err != nil {
			return errors.Wrap(err, "spanner.Row.Columns()")
		}
		records.GroupMembers = append(records.GroupMembers, policy.GroupMember{Group: accesstypes.Group(group), User: accesstypes.User(user), Period: periodOf(start, end)})

		return nil
	})
	if err != nil {
		return errors.Wrap(err, "spanner.ReadOnlyTransaction.Query() group members")
	}

	err = txn.Query(ctx, reads.groupRoles).Do(func(row *spanner.Row) error {
		var group, kind, axis, domain, role string
		var start, end spanner.NullTime
		if err := row.Columns(&group, &kind, &axis, &domain, &role, &start, &end); err != nil {
			return errors.Wrap(err, "spanner.Row.Columns()")
		}
		scope, err := policy.ScopeFromColumns(kind, axis, domain)
		if err != nil {
			return errors.Wrap(err, "policy.ScopeFromColumns()")
		}
		records.Memberships = append(records.Memberships, policy.Membership{
			Scope:  scope,
			Member: policy.Subject{Kind: policy.SubjectGroup, Name: group},
			Role:   accesstypes.Role(role),
			Period: periodOf(start, end),
		})

		return nil
	})
	if err != nil {
		return errors.Wrap(err, "spanner.ReadOnlyTransaction.Query() group roles")
	}

	return nil
}

// InsertGroup creates the group's row, with the changed row of where it is kept. An id
// already taken, or a name another group kept in the same place holds, is reported as
// taken and writes nothing.
func (s *Store) InsertGroup(ctx context.Context, group *policy.GroupRow) (bool, error) {
	kind, axis, domain, err := policy.GroupColumns(group.Scope)
	if err != nil {
		return false, errors.Wrap(err, "policy.GroupColumns()")
	}
	m := spanner.Insert(s.names.groups,
		[]string{colID, colKind, colAxis, colDomain, colName, colDescription, colUpdatedAt},
		[]any{string(group.ID), kind, axis, domain, group.Name, group.Description, spanner.CommitTimestamp})
	if _, err := s.client.Apply(ctx, append([]*spanner.Mutation{m}, s.policyChanged(group.Scope)...)); err != nil {
		if spanner.ErrCode(err) == codes.AlreadyExists {
			return true, nil
		}

		return false, errors.Wrap(err, "spanner.Client.Apply() insert group")
	}

	return false, nil
}

// SetGroupDescription replaces the group's description and reports whether
// the group was there.
func (s *Store) SetGroupDescription(ctx context.Context, group accesstypes.Group, description string) (bool, error) {
	var found bool
	_, err := spannertxn.Serializable(ctx, s.client, func(ctx context.Context, txn *spanner.ReadWriteTransaction) error {
		count, err := txn.Update(ctx, spanner.Statement{SQL: s.groups.setDescription, Params: map[string]any{paramGroup: string(group), paramDescription: description}})
		if err != nil {
			return errors.Wrap(err, "spanner.ReadWriteTransaction.Update()")
		}
		found = count > 0

		return nil
	})
	if err != nil {
		return false, errors.Wrap(err, "spannertxn.Serializable() describe group")
	}

	return found, nil
}

// DeleteGroup deletes the group with its members and the roles it holds, in a tenant and
// on records, and its rows of the table of each domain's users, in one transaction,
// whatever their periods, and reports whether the group was there. It writes the changed
// row of every place it deletes a row of: where the group is kept, each place it holds a
// role in, and the domain of each record it holds a role on, read before the deletes.
func (s *Store) DeleteGroup(ctx context.Context, group accesstypes.Group) (bool, error) {
	params := map[string]any{paramGroup: string(group)}
	var deleted bool
	_, err := spannertxn.Serializable(ctx, s.client, func(ctx context.Context, txn *spanner.ReadWriteTransaction) error {
		var changed []accesstypes.PolicyScope
		kept, found, err := s.groupKeptPlace(ctx, txn, group)
		if err != nil {
			return err
		}
		if found {
			changed = append(changed, kept)
		}
		for _, sql := range []string{s.groups.rolePlaces, s.groups.recordRolePlaces} {
			places, err := readPlaces(ctx, txn, spanner.Statement{SQL: sql, Params: params})
			if err != nil {
				return errors.Wrap(err, "the group's roles")
			}
			changed = append(changed, places...)
		}
		for _, sql := range s.groups.deleteHeld {
			if _, err := txn.Update(ctx, spanner.Statement{SQL: sql, Params: params}); err != nil {
				return errors.Wrap(err, "spanner.ReadWriteTransaction.Update() the group's members and roles")
			}
		}
		count, err := txn.Update(ctx, spanner.Statement{SQL: s.groups.deleteGroup, Params: params})
		if err != nil {
			return errors.Wrap(err, "spanner.ReadWriteTransaction.Update()")
		}
		deleted = count > 0
		if err := txn.BufferWrite(s.policyChanged(changed...)); err != nil {
			return errors.Wrap(err, "spanner.ReadWriteTransaction.BufferWrite()")
		}

		return nil
	})
	if err != nil {
		return false, errors.Wrap(err, "spannertxn.Serializable() delete group")
	}

	return deleted, nil
}

// Group returns the group kept under the id; found is false where none is.
func (s *Store) Group(ctx context.Context, group accesstypes.Group) (*policy.GroupRow, bool, error) {
	rows, err := s.queryGroups(ctx, spanner.Statement{SQL: s.groups.group, Params: map[string]any{paramGroup: string(group)}})
	if err != nil {
		return nil, false, err
	}
	if len(rows) == 0 {
		return nil, false, nil
	}

	return &rows[0], true, nil
}

// ListGroups returns the groups kept in scope, sorted by name; the index of the
// groups' names serves it.
func (s *Store) ListGroups(ctx context.Context, scope accesstypes.PolicyScope) ([]policy.GroupRow, error) {
	kind, axis, domain := policy.ScopeColumns(scope)

	return s.queryGroups(ctx, spanner.Statement{SQL: s.groups.listGroups, Params: map[string]any{paramKind: kind, paramAxis: axis, paramDomain: domain}})
}

// ListUserGroups returns the groups the user is in, sorted by id.
func (s *Store) ListUserGroups(ctx context.Context, user accesstypes.User) ([]policy.GroupRow, error) {
	return s.queryGroups(ctx, spanner.Statement{SQL: s.groups.listUserGroups, Params: map[string]any{paramUser: string(user)}})
}

// ListRoleGroups returns the groups that hold the role in scope now, sorted by
// name then id, which the group roles' index by scope serves.
func (s *Store) ListRoleGroups(ctx context.Context, scope accesstypes.PolicyScope, role accesstypes.Role) ([]policy.GroupRow, error) {
	kind, axis, domain := policy.ScopeColumns(scope)

	return s.queryGroups(ctx, spanner.Statement{
		SQL:    s.groups.listRoleGroups,
		Params: map[string]any{paramKind: kind, paramAxis: axis, paramDomain: domain, paramRole: string(role)},
	})
}

// queryGroups runs a statement that selects whole group rows.
func (s *Store) queryGroups(ctx context.Context, stmt spanner.Statement) ([]policy.GroupRow, error) {
	groups := make([]policy.GroupRow, 0)
	err := s.client.Single().Query(ctx, stmt).Do(func(row *spanner.Row) error {
		var id, kind, axis, domain, name, description string
		if err := row.Columns(&id, &kind, &axis, &domain, &name, &description); err != nil {
			return errors.Wrap(err, "spanner.Row.Columns()")
		}
		scope, err := policy.GroupFromColumns(kind, axis, domain)
		if err != nil {
			return errors.Wrap(err, "policy.GroupFromColumns()")
		}
		groups = append(groups, policy.GroupRow{Group: policy.Group{ID: accesstypes.Group(id), Scope: scope}, Name: name, Description: description})

		return nil
	})
	if err != nil {
		return nil, errors.Wrap(err, "spanner.Client.Single().Query() groups")
	}

	return groups, nil
}

// InsertGroupMember gives one person's place in a group its period: the person
// is added where they are not in the group, and their place given the new
// period where they are. The group's row must exist: it is read first, and where
// it is not there policy.ErrNoGroup is wrapped and nothing is written. The place's
// rows of the table of each domain's users are written with it, worked out from
// where the group is kept and, for an application-wide group, the roles it holds,
// read in the same transaction, and so is the changed row of where the group is kept.
func (s *Store) InsertGroupMember(ctx context.Context, group accesstypes.Group, user accesstypes.User, period accesstypes.Period) error {
	return s.assign(ctx, s.names.groupMembers,
		[]string{colGroupID, colUser},
		spanner.Key{string(group), string(user)},
		period, []requirement{s.groupHeld(group)}, s.placeDomainUsers(group, user, period), s.groupPlace(group), nil, "spannertxn.Serializable() assign group member")
}

// groupHeld is the requirement of a group's member or role: the group's row. Where it
// is not there it answers policy.ErrNoGroup wrapped.
func (s *Store) groupHeld(group accesstypes.Group) requirement {
	return func(ctx context.Context, txn *spanner.ReadWriteTransaction) error {
		switch _, err := txn.ReadRow(ctx, s.names.groups, spanner.Key{string(group)}, []string{colID}); {
		case spanner.ErrCode(err) == codes.NotFound:
			return errors.Wrapf(policy.ErrNoGroup, "group %s", group)
		case err != nil:
			return errors.Wrap(err, "spanner.ReadWriteTransaction.ReadRow() group")
		}

		return nil
	}
}

// DeleteGroupMember removes one person from a group, with the place's rows of the table
// of each domain's users, which it reads by the table's index led by the group, and the
// changed row of where the group is kept, which it reads too; removing one who is not
// there is a no-op.
func (s *Store) DeleteGroupMember(ctx context.Context, group accesstypes.Group, user accesstypes.User) error {
	key := spanner.Key{string(group), string(user)}
	_, err := spannertxn.Serializable(ctx, s.client, func(ctx context.Context, txn *spanner.ReadWriteTransaction) error {
		rows, err := s.readGroupDomainUsers(ctx, txn, key)
		if err != nil {
			return err
		}
		changed, err := s.groupPlace(group)(ctx, txn)
		if err != nil {
			return err
		}
		ms := slices.Concat(s.deleteDomainUsers(rows), []*spanner.Mutation{spanner.Delete(s.names.groupMembers, key)}, s.policyChanged(changed...))
		if err := txn.BufferWrite(ms); err != nil {
			return errors.Wrap(err, "spanner.ReadWriteTransaction.BufferWrite()")
		}

		return nil
	})
	if err != nil {
		return errors.Wrap(err, "spannertxn.Serializable() delete group member")
	}

	return nil
}

// ListGroupMembers returns the people in the group now, sorted.
func (s *Store) ListGroupMembers(ctx context.Context, group accesstypes.Group) ([]accesstypes.User, error) {
	values, err := s.queryStrings(ctx, spanner.Statement{SQL: s.groups.listMembers, Params: map[string]any{paramGroup: string(group)}})
	if err != nil {
		return nil, err
	}
	users := make([]accesstypes.User, 0, len(values))
	for _, v := range values {
		users = append(users, accesstypes.User(v))
	}

	return users, nil
}

// InsertGroupRole gives one role a group holds in scope its period: the role is
// added where the group does not hold it there, and given the new period where
// it does. The group's row must exist: it is read first, and where it is not
// there policy.ErrNoGroup is wrapped and nothing is written. The role is named by
// name alone.
func (s *Store) InsertGroupRole(ctx context.Context, group accesstypes.Group, scope accesstypes.PolicyScope, role accesstypes.Role, period accesstypes.Period) error {
	return s.assignGroupRole(ctx, group, scope, role, period, []requirement{s.groupHeld(group)})
}

// InsertCustomGroupRole writes what InsertGroupRole writes, only while the roles
// table holds a row of the custom role where the group's role reads it, as
// InsertCustomUserRole reads it, and wraps policy.ErrNoRole where it holds none.
// The role is read before the group, so where neither is there the answer is
// policy.ErrNoRole.
func (s *Store) InsertCustomGroupRole(ctx context.Context, group accesstypes.Group, scope accesstypes.PolicyScope, role accesstypes.Role, period accesstypes.Period) error {
	return s.assignGroupRole(ctx, group, scope, role, period, []requirement{s.customRoleHeld(scope, role), s.groupHeld(group)})
}

// assignGroupRole writes one role a group holds in scope with its period once each
// of needs is there, and the role's rows of the table of each domain's users with it,
// worked out from where the group is kept and, for an application-wide group, its
// members, read in the same transaction.
func (s *Store) assignGroupRole(ctx context.Context, group accesstypes.Group, scope accesstypes.PolicyScope, role accesstypes.Role, period accesstypes.Period, needs []requirement) error {
	kind, axis, domain := policy.ScopeColumns(scope)

	return s.assign(ctx, s.names.groupRoles,
		[]string{colGroupID, colKind, colAxis, colDomain, colRole},
		spanner.Key{string(group), kind, axis, domain, string(role)},
		period, needs, s.groupRoleDomainUsers(group, scope, role, period), placesAt(scope), nil, "spannertxn.Serializable() assign group role")
}

// DeleteGroupRole removes one role a group holds in scope, with the role's rows of the
// table of each domain's users: the group's rows, read by the table's index led by the
// group, that name the role where it is held; and with the changed row of scope.
// Removing one it does not hold there is a no-op.
func (s *Store) DeleteGroupRole(ctx context.Context, group accesstypes.Group, scope accesstypes.PolicyScope, role accesstypes.Role) error {
	kind, axis, domain := policy.ScopeColumns(scope)
	_, err := spannertxn.Serializable(ctx, s.client, func(ctx context.Context, txn *spanner.ReadWriteTransaction) error {
		rows, err := s.readGroupDomainUsers(ctx, txn, spanner.Key{string(group)})
		if err != nil {
			return err
		}
		rows = slices.DeleteFunc(rows, func(r policy.DomainUser) bool {
			return r.Kind != kind || r.Axis != axis || r.Domain != domain || r.Role != role
		})
		m := spanner.Delete(s.names.groupRoles, spanner.Key{string(group), kind, axis, domain, string(role)})
		if err := txn.BufferWrite(slices.Concat(s.deleteDomainUsers(rows), []*spanner.Mutation{m}, s.policyChanged(scope))); err != nil {
			return errors.Wrap(err, "spanner.ReadWriteTransaction.BufferWrite()")
		}

		return nil
	})
	if err != nil {
		return errors.Wrap(err, "spannertxn.Serializable() delete group role")
	}

	return nil
}

// ListGroupRoles returns the roles the group holds now, sorted by scope then
// role.
func (s *Store) ListGroupRoles(ctx context.Context, group accesstypes.Group) ([]policy.Membership, error) {
	roles := make([]policy.Membership, 0)
	stmt := spanner.Statement{SQL: s.groups.listRoles, Params: map[string]any{paramGroup: string(group)}}
	err := s.client.Single().Query(ctx, stmt).Do(func(row *spanner.Row) error {
		var kind, axis, domain, role string
		var start, end spanner.NullTime
		if err := row.Columns(&kind, &axis, &domain, &role, &start, &end); err != nil {
			return errors.Wrap(err, "spanner.Row.Columns()")
		}
		scope, err := policy.ScopeFromColumns(kind, axis, domain)
		if err != nil {
			return errors.Wrap(err, "policy.ScopeFromColumns()")
		}
		roles = append(roles, policy.Membership{
			Scope:  scope,
			Member: policy.Subject{Kind: policy.SubjectGroup, Name: string(group)},
			Role:   accesstypes.Role(role),
			Period: periodOf(start, end),
		})

		return nil
	})
	if err != nil {
		return nil, errors.Wrap(err, "spanner.Client.Single().Query() group roles")
	}

	return roles, nil
}

// CountGroupMembersIn returns how many people each group kept in scope has: the
// places in it that have not ended, the ones that count now and the ones that
// have not begun. A group with none is not in the answer.
func (s *Store) CountGroupMembersIn(ctx context.Context, scope accesstypes.PolicyScope) (map[accesstypes.Group]int, error) {
	kind, axis, domain, err := policy.GroupColumns(scope)
	if err != nil {
		return nil, errors.Wrap(err, "policy.GroupColumns()")
	}
	counts := make(map[accesstypes.Group]int)
	stmt := spanner.Statement{SQL: s.groups.countMembersIn, Params: map[string]any{paramKind: kind, paramAxis: axis, paramDomain: domain}}
	err = s.client.Single().Query(ctx, stmt).Do(func(row *spanner.Row) error {
		var group string
		var count int64
		if err := row.Columns(&group, &count); err != nil {
			return errors.Wrap(err, "spanner.Row.Columns()")
		}
		counts[accesstypes.Group(group)] = int(count)

		return nil
	})
	if err != nil {
		return nil, errors.Wrap(err, "spanner.Client.Single().Query() group member counts")
	}

	return counts, nil
}

// ListGroupRolesIn returns the roles the groups kept in scope hold that have
// not ended, each with its group and its period, sorted by group, then by
// where the role is held, then by role.
func (s *Store) ListGroupRolesIn(ctx context.Context, scope accesstypes.PolicyScope) ([]policy.Membership, error) {
	kind, axis, domain, err := policy.GroupColumns(scope)
	if err != nil {
		return nil, errors.Wrap(err, "policy.GroupColumns()")
	}
	roles := make([]policy.Membership, 0)
	stmt := spanner.Statement{SQL: s.groups.listRolesIn, Params: map[string]any{paramKind: kind, paramAxis: axis, paramDomain: domain}}
	err = s.client.Single().Query(ctx, stmt).Do(func(row *spanner.Row) error {
		var group, kind, axis, domain, role string
		var start, end spanner.NullTime
		if err := row.Columns(&group, &kind, &axis, &domain, &role, &start, &end); err != nil {
			return errors.Wrap(err, "spanner.Row.Columns()")
		}
		held, err := policy.ScopeFromColumns(kind, axis, domain)
		if err != nil {
			return errors.Wrap(err, "policy.ScopeFromColumns()")
		}
		roles = append(roles, policy.Membership{
			Scope:  held,
			Member: policy.Subject{Kind: policy.SubjectGroup, Name: group},
			Role:   accesstypes.Role(role),
			Period: periodOf(start, end),
		})

		return nil
	})
	if err != nil {
		return nil, errors.Wrap(err, "spanner.Client.Single().Query() group roles in a scope")
	}

	return roles, nil
}

// ListUserGroupRoles returns every role held now by a group the user is in
// now, each with its group, which the members' index by user serves.
func (s *Store) ListUserGroupRoles(ctx context.Context, user accesstypes.User) ([]policy.GroupRole, error) {
	roles := make([]policy.GroupRole, 0)
	stmt := spanner.Statement{SQL: s.groups.listUserRoles, Params: map[string]any{paramUser: string(user)}}
	err := s.client.Single().Query(ctx, stmt).Do(func(row *spanner.Row) error {
		var id, groupKind, groupAxis, groupDomain, kind, axis, domain, role string
		if err := row.Columns(&id, &groupKind, &groupAxis, &groupDomain, &kind, &axis, &domain, &role); err != nil {
			return errors.Wrap(err, "spanner.Row.Columns()")
		}
		kept, err := policy.GroupFromColumns(groupKind, groupAxis, groupDomain)
		if err != nil {
			return errors.Wrap(err, "policy.GroupFromColumns()")
		}
		scope, err := policy.ScopeFromColumns(kind, axis, domain)
		if err != nil {
			return errors.Wrap(err, "policy.ScopeFromColumns()")
		}
		roles = append(roles, policy.GroupRole{Group: policy.Group{ID: accesstypes.Group(id), Scope: kept}, Scope: scope, Role: accesstypes.Role(role)})

		return nil
	})
	if err != nil {
		return nil, errors.Wrap(err, "spanner.Client.Single().Query() user group roles")
	}

	return roles, nil
}
