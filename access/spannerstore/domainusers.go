package spannerstore

import (
	"context"
	"fmt"
	"slices"

	"cloud.google.com/go/spanner"
	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/access/internal/policy"
	"github.com/impulseframework/impulse/accesstypes"
	"google.golang.org/grpc/codes"
)

// The table of each domain's users, named {Prefix}{Store}DomainUsers: one row for each way
// a user belongs to a domain (access.DomainUser), with the period that way counts in. Its
// key leads with the domain and then the user, the order its readers ask in, so they read
// it by key. Its one index, led by the group, serves the writers alone: a removal that
// follows a group. It holds no foreign key and no CreatedAt: every write of a row it
// follows writes or removes its rows in the same transaction.

// domainUsersDDL returns the schema statements of the table of each domain's users. Its
// rows are held in one domain or in every domain, never globally, and the database checks
// the kind against the two.
func (s *Store) domainUsersDDL() []string {
	n := s.names

	return []string{
		fmt.Sprintf(`CREATE TABLE %s (
  Kind STRING(16) NOT NULL,
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  UserId STRING(320) NOT NULL,
  GroupId STRING(36) NOT NULL,
  Role STRING(128) NOT NULL,
  Resource STRING(128) NOT NULL,
  RecordId STRING(MAX) NOT NULL,
  StartsAt TIMESTAMP,
  EndsAt TIMESTAMP,
  CONSTRAINT %sKind CHECK (Kind IN ('%s', '%s')),
) PRIMARY KEY (Kind, Axis, DomainId, UserId, GroupId, Role, Resource, RecordId)`, n.domainUsers, n.domainUsers, policy.KindDomain, policy.KindEvery),
		fmt.Sprintf(`CREATE INDEX %s ON %s (GroupId, UserId)`, n.domainUsersIndex, n.domainUsers),
	}
}

// domainUserKeyColumns are the columns of the table's key, in key order.
var domainUserKeyColumns = []string{colKind, colAxis, colDomain, colUser, colGroupID, colRole, colResource, colRecord}

// domainUsersFor answers, inside the transaction of an assignment's write, the rows of the
// table the assignment writes: the rules of the table (policy.DomainUserOf and its
// siblings) given what the assignment follows, read in the same transaction.
type domainUsersFor func(ctx context.Context, txn *spanner.ReadWriteTransaction) ([]policy.DomainUser, error)

// domainUserKey is the key of one row of the table.
func domainUserKey(row *policy.DomainUser) spanner.Key {
	return spanner.Key{row.Kind, row.Axis, row.Domain, string(row.User), string(row.Group), string(row.Role), row.Resource, row.Record}
}

// writeDomainUsers answers the mutations that write the rows, each with its period,
// where its key is free or taken alike.
func (s *Store) writeDomainUsers(rows []policy.DomainUser) []*spanner.Mutation {
	columns := append(slices.Clone(domainUserKeyColumns), colStartsAt, colEndsAt)
	ms := make([]*spanner.Mutation, 0, len(rows))
	for i := range rows {
		values := append([]any(domainUserKey(&rows[i])), rows[i].Period.StartPtr(), rows[i].Period.EndPtr())
		ms = append(ms, spanner.InsertOrUpdate(s.names.domainUsers, columns, values))
	}

	return ms
}

// deleteDomainUsers answers the mutations that delete the rows by their keys.
func (s *Store) deleteDomainUsers(rows []policy.DomainUser) []*spanner.Mutation {
	ms := make([]*spanner.Mutation, 0, len(rows))
	for i := range rows {
		ms = append(ms, spanner.Delete(s.names.domainUsers, domainUserKey(&rows[i])))
	}

	return ms
}

// ownDomainUser is the row a person's own role in scope writes, none for a global role.
func ownDomainUser(scope accesstypes.PolicyScope, user accesstypes.User, role accesstypes.Role, period accesstypes.Period) []policy.DomainUser {
	kind, axis, domain := policy.ScopeColumns(scope)
	if row, ok := policy.DomainUserOf(kind, axis, domain, user, role, period); ok {
		return []policy.DomainUser{row}
	}

	return nil
}

// recordDomainUser is the row a person's role on a record writes.
func recordDomainUser(at accesstypes.RecordScope, user accesstypes.User, role accesstypes.Role, period accesstypes.Period) []policy.DomainUser {
	axis, domain, resource, record := policy.RecordColumns(at)

	return []policy.DomainUser{policy.DomainUserOnRecord(axis, domain, resource, record, user, role, period)}
}

// placeDomainUsers answers the rows a person's place in a group writes: it reads where the
// group is kept and, for an application-wide group, the roles the group holds.
func (s *Store) placeDomainUsers(group accesstypes.Group, user accesstypes.User, period accesstypes.Period) domainUsersFor {
	return func(ctx context.Context, txn *spanner.ReadWriteTransaction) ([]policy.DomainUser, error) {
		kind, axis, domain, err := s.groupKept(ctx, txn, group)
		if err != nil {
			return nil, err
		}
		var roles []policy.GroupRoleRow
		if kind == policy.KindGlobal {
			if roles, err = s.readGroupRoleRows(ctx, txn, group); err != nil {
				return nil, err
			}
		}

		return policy.DomainUsersOfPlace(kind, axis, domain, &policy.GroupMember{Group: group, User: user, Period: period}, roles), nil
	}
}

// groupRoleDomainUsers answers the rows a group's role writes: it reads where the group is
// kept and, for an application-wide group, the group's members.
func (s *Store) groupRoleDomainUsers(group accesstypes.Group, scope accesstypes.PolicyScope, role accesstypes.Role, period accesstypes.Period) domainUsersFor {
	return func(ctx context.Context, txn *spanner.ReadWriteTransaction) ([]policy.DomainUser, error) {
		kind, axis, domain, err := s.groupKept(ctx, txn, group)
		if err != nil {
			return nil, err
		}
		var members []policy.GroupMember
		if kind == policy.KindGlobal {
			if members, err = s.readGroupPlaces(ctx, txn, group); err != nil {
				return nil, err
			}
		}
		roleKind, roleAxis, roleDomain := policy.ScopeColumns(scope)
		held := policy.GroupRoleRow{Group: group, Kind: roleKind, Axis: roleAxis, Domain: roleDomain, Role: role, Period: period}

		return policy.DomainUsersOfGroupRole(kind, axis, domain, &held, members), nil
	}
}

// groupKept reads where the group is kept, as its row's columns hold it. Where the group
// is not there it answers policy.ErrNoGroup wrapped.
func (s *Store) groupKept(ctx context.Context, txn *spanner.ReadWriteTransaction, group accesstypes.Group) (kind, axis, domain string, err error) {
	row, err := txn.ReadRow(ctx, s.names.groups, spanner.Key{string(group)}, []string{colKind, colAxis, colDomain})
	switch {
	case spanner.ErrCode(err) == codes.NotFound:
		return "", "", "", errors.Wrapf(policy.ErrNoGroup, "group %s", group)
	case err != nil:
		return "", "", "", errors.Wrap(err, "spanner.ReadWriteTransaction.ReadRow() group")
	}
	if err := row.Columns(&kind, &axis, &domain); err != nil {
		return "", "", "", errors.Wrap(err, "spanner.Row.Columns()")
	}

	return kind, axis, domain, nil
}

// readGroupRoleRows reads the roles the group holds, each with its period, by the key of
// the group's roles.
func (s *Store) readGroupRoleRows(ctx context.Context, txn *spanner.ReadWriteTransaction, group accesstypes.Group) ([]policy.GroupRoleRow, error) {
	var roles []policy.GroupRoleRow
	iter := txn.Read(ctx, s.names.groupRoles, spanner.Key{string(group)}.AsPrefix(), []string{colKind, colAxis, colDomain, colRole, colStartsAt, colEndsAt})
	err := iter.Do(func(row *spanner.Row) error {
		r := policy.GroupRoleRow{Group: group}
		var role string
		var start, end spanner.NullTime
		if err := row.Columns(&r.Kind, &r.Axis, &r.Domain, &role, &start, &end); err != nil {
			return errors.Wrap(err, "spanner.Row.Columns()")
		}
		r.Role, r.Period = accesstypes.Role(role), periodOf(start, end)
		roles = append(roles, r)

		return nil
	})
	if err != nil {
		return nil, errors.Wrap(err, "spanner.ReadWriteTransaction.Read() group roles")
	}

	return roles, nil
}

// readGroupPlaces reads the group's members, each with their place's period, by the key
// of the group's members.
func (s *Store) readGroupPlaces(ctx context.Context, txn *spanner.ReadWriteTransaction, group accesstypes.Group) ([]policy.GroupMember, error) {
	var members []policy.GroupMember
	iter := txn.Read(ctx, s.names.groupMembers, spanner.Key{string(group)}.AsPrefix(), []string{colUser, colStartsAt, colEndsAt})
	err := iter.Do(func(row *spanner.Row) error {
		var user string
		var start, end spanner.NullTime
		if err := row.Columns(&user, &start, &end); err != nil {
			return errors.Wrap(err, "spanner.Row.Columns()")
		}
		members = append(members, policy.GroupMember{Group: group, User: accesstypes.User(user), Period: periodOf(start, end)})

		return nil
	})
	if err != nil {
		return nil, errors.Wrap(err, "spanner.ReadWriteTransaction.Read() group members")
	}

	return members, nil
}

// readGroupDomainUsers reads the keys of the table's rows that follow a group, through the
// index led by the group: prefix is the group, or the group and one member.
func (s *Store) readGroupDomainUsers(ctx context.Context, txn *spanner.ReadWriteTransaction, prefix spanner.Key) ([]policy.DomainUser, error) {
	var rows []policy.DomainUser
	iter := txn.ReadUsingIndex(ctx, s.names.domainUsers, s.names.domainUsersIndex, prefix.AsPrefix(), domainUserKeyColumns)
	err := iter.Do(func(row *spanner.Row) error {
		var r policy.DomainUser
		var user, group, role string
		if err := row.Columns(&r.Kind, &r.Axis, &r.Domain, &user, &group, &role, &r.Resource, &r.Record); err != nil {
			return errors.Wrap(err, "spanner.Row.Columns()")
		}
		r.User, r.Group, r.Role = accesstypes.User(user), accesstypes.Group(group), accesstypes.Role(role)
		rows = append(rows, r)

		return nil
	})
	if err != nil {
		return nil, errors.Wrap(err, "spanner.ReadWriteTransaction.ReadUsingIndex() domain users")
	}

	return rows, nil
}
