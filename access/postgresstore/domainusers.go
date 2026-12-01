package postgresstore

import (
	"context"
	"fmt"
	"time"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/access/internal/policy"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/jackc/pgx/v5"
)

// The table of each domain's users, named {Prefix}{Store}DomainUsers: one row for each way
// a user belongs to a domain (access.DomainUser), with the period that way counts in. Its
// key leads with the domain and then the user, the order its readers ask in. Its one
// index, led by the group, serves the writers alone: a removal that follows a group. It
// holds no foreign key and no CreatedAt: every write of a row it follows writes or removes
// its rows in the same transaction. The writers that work rows out from a group's other
// rows (a place, a group's role) read the group's row for no key update before they read
// those rows, and so do the removals of a place and of a group's role before they delete,
// so two of them changing one group take turns, and the second reads what the first
// committed.

// domainUserStatements are the statements of the table of each domain's users, built once
// with the store's table names.
type domainUserStatements struct {
	write         string
	delete        string
	deletePlace   string
	deleteRole    string
	deleteRecord  string
	deleteEnded   string
	endedInDomain string
	changeGroup   string
	groupKept     string
	groupRoles    string
	groupPlaces   string
}

func newDomainUserStatements(n *tableNames) domainUserStatements {
	return domainUserStatements{
		write: fmt.Sprintf(`insert into %s ("Kind", "Axis", "DomainId", "UserId", "GroupId", "Role", "Resource", "RecordId", "StartsAt", "EndsAt") values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
on conflict ("Kind", "Axis", "DomainId", "UserId", "GroupId", "Role", "Resource", "RecordId") do update set %s`, n.domainUsers, replacePeriod),
		delete: fmt.Sprintf(`delete from %s where "Kind" = $1 and "Axis" = $2 and "DomainId" = $3 and "UserId" = $4 and "GroupId" = $5 and "Role" = $6 and "Resource" = $7 and "RecordId" = $8`,
			n.domainUsers),
		deletePlace:  fmt.Sprintf(`delete from %s where "GroupId" = $1 and "UserId" = $2`, n.domainUsers),
		deleteRole:   fmt.Sprintf(`delete from %s where "GroupId" = $1 and "Kind" = $2 and "Axis" = $3 and "DomainId" = $4 and "Role" = $5`, n.domainUsers),
		deleteRecord: fmt.Sprintf(`delete from %s where "Kind" = '%s' and "Axis" = $1 and "DomainId" = $2 and "GroupId" = '' and "Resource" = $3 and "RecordId" = $4`, n.domainUsers, policy.KindDomain),
		// The rows of the ended holdings a role's deletion takes with it: in the role's
		// scope, and for a role held in every domain the ones held in one domain that read
		// its row.
		deleteEnded:   fmt.Sprintf(`delete from %s where "Kind" = $1 and "Axis" = $2 and "DomainId" = $3 and "Role" = $4 and "Resource" = '' and %s`, n.domainUsers, ended),
		endedInDomain: fmt.Sprintf(`delete from %s u where %s and u."Resource" = '' and u.%s`, n.domainUsers, readsEveryDomainRow(n.roles), ended),
		changeGroup:   fmt.Sprintf(`select 1 from %s where "Id" = $1 for no key update`, n.groups),
		groupKept:     fmt.Sprintf(`select "Kind", "Axis", "DomainId" from %s where "Id" = $1`, n.groups),
		groupRoles:    fmt.Sprintf(`select "Kind", "Axis", "DomainId", "Role", "StartsAt", "EndsAt" from %s where "GroupId" = $1`, n.groupRoles),
		groupPlaces:   fmt.Sprintf(`select "UserId", "StartsAt", "EndsAt" from %s where "GroupId" = $1`, n.groupMembers),
	}
}

// domainUsersDDL returns the schema statements of the table of each domain's users. Its
// rows are held in one domain or in every domain, never globally, and the database checks
// the kind against the two.
func (s *Store) domainUsersDDL() []string {
	n := s.names
	quote := func(name string) string { return pgx.Identifier{name}.Sanitize() }

	return []string{
		fmt.Sprintf(`CREATE TABLE %s (
  "Kind" TEXT NOT NULL,
  "Axis" TEXT NOT NULL,
  "DomainId" TEXT NOT NULL,
  "UserId" TEXT NOT NULL,
  "GroupId" TEXT NOT NULL,
  "Role" TEXT NOT NULL,
  "Resource" TEXT NOT NULL,
  "RecordId" TEXT NOT NULL,
  "StartsAt" TIMESTAMPTZ,
  "EndsAt" TIMESTAMPTZ,
  PRIMARY KEY ("Kind", "Axis", "DomainId", "UserId", "GroupId", "Role", "Resource", "RecordId"),
  CONSTRAINT %s CHECK ("Kind" IN ('%s', '%s'))
)`, n.domainUsers, quote(n.rawDomainUsers+"Kind"), policy.KindDomain, policy.KindEvery),
		fmt.Sprintf(`CREATE INDEX %s ON %s ("GroupId", "UserId")`, quote(n.rawDomainUsersIndex), n.domainUsers),
	}
}

// domainUsersFor answers, inside the transaction of an assignment's write, the rows of the
// table the assignment writes: the rules of the table (policy.DomainUserOf and its
// siblings) given what the assignment follows, read in the same transaction.
type domainUsersFor func(ctx context.Context, tx pgx.Tx) ([]policy.DomainUser, error)

// domainUserKey is the arguments of the table's key, in key order.
func domainUserKey(row *policy.DomainUser) []any {
	return []any{row.Kind, row.Axis, row.Domain, row.User, row.Group, row.Role, row.Resource, row.Record}
}

// writeDomainUsers writes the rows, each with its period, where its key is free or taken
// alike, inside tx.
func (s *Store) writeDomainUsers(ctx context.Context, tx pgx.Tx, rows []policy.DomainUser) error {
	for i := range rows {
		if _, err := tx.Exec(ctx, s.domainUsers.write, append(domainUserKey(&rows[i]), rows[i].Period.StartPtr(), rows[i].Period.EndPtr())...); err != nil {
			return errors.Wrap(err, "pgx.Tx.Exec() write domain user")
		}
	}

	return nil
}

// deleteDomainUsers deletes the rows by their keys, inside tx.
func (s *Store) deleteDomainUsers(ctx context.Context, tx pgx.Tx, rows []policy.DomainUser) error {
	for i := range rows {
		if _, err := tx.Exec(ctx, s.domainUsers.delete, domainUserKey(&rows[i])...); err != nil {
			return errors.Wrap(err, "pgx.Tx.Exec() delete domain user")
		}
	}

	return nil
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

// rowsOf answers rows as an assignment's rows, which need nothing read.
func rowsOf(rows []policy.DomainUser) domainUsersFor {
	return func(context.Context, pgx.Tx) ([]policy.DomainUser, error) {
		return rows, nil
	}
}

// placeDomainUsers answers the rows a person's place in a group writes: it reads where the
// group is kept and, for an application-wide group, the roles the group holds. The
// writer has read the group's row for no key update first (changedGroup).
func (s *Store) placeDomainUsers(group accesstypes.Group, user accesstypes.User, period accesstypes.Period) domainUsersFor {
	return func(ctx context.Context, tx pgx.Tx) ([]policy.DomainUser, error) {
		kind, axis, domain, err := s.groupKept(ctx, tx, group)
		if err != nil {
			return nil, err
		}
		var roles []policy.GroupRoleRow
		if kind == policy.KindGlobal {
			if roles, err = s.readGroupRoleRows(ctx, tx, group); err != nil {
				return nil, err
			}
		}

		return policy.DomainUsersOfPlace(kind, axis, domain, &policy.GroupMember{Group: group, User: user, Period: period}, roles), nil
	}
}

// groupRoleDomainUsers answers the rows a group's role writes: it reads where the group is
// kept and, for an application-wide group, the group's members. The writer has read the
// group's row for no key update first (changedGroup).
func (s *Store) groupRoleDomainUsers(group accesstypes.Group, scope accesstypes.PolicyScope, role accesstypes.Role, period accesstypes.Period) domainUsersFor {
	return func(ctx context.Context, tx pgx.Tx) ([]policy.DomainUser, error) {
		kind, axis, domain, err := s.groupKept(ctx, tx, group)
		if err != nil {
			return nil, err
		}
		var members []policy.GroupMember
		if kind == policy.KindGlobal {
			if members, err = s.readGroupPlaces(ctx, tx, group); err != nil {
				return nil, err
			}
		}
		roleKind, roleAxis, roleDomain := policy.ScopeColumns(scope)
		held := policy.GroupRoleRow{Group: group, Kind: roleKind, Axis: roleAxis, Domain: roleDomain, Role: role, Period: period}

		return policy.DomainUsersOfGroupRole(kind, axis, domain, &held, members), nil
	}
}

// changedGroup is the parent of a group's member and of a group's role written by a
// writer that works the table's rows out from the group's other rows: the group's row,
// read for no key update, so two such writers of one group take turns, as a group's
// deletion, which locks the row for update, takes its turn with each.
func (s *Store) changedGroup(group accesstypes.Group) parent {
	return parent{
		sql:  s.domainUsers.changeGroup,
		args: []any{group},
		gone: func() error {
			return errors.Wrapf(policy.ErrNoGroup, "group %s", group)
		},
	}
}

// groupKept reads where the group is kept, as its row's columns hold it. Where the group
// is not there it answers policy.ErrNoGroup wrapped.
func (s *Store) groupKept(ctx context.Context, tx pgx.Tx, group accesstypes.Group) (kind, axis, domain string, err error) {
	switch err := tx.QueryRow(ctx, s.domainUsers.groupKept, group).Scan(&kind, &axis, &domain); {
	case errors.Is(err, pgx.ErrNoRows):
		return "", "", "", errors.Wrapf(policy.ErrNoGroup, "group %s", group)
	case err != nil:
		return "", "", "", errors.Wrap(err, "pgx.Tx.QueryRow() group")
	}

	return kind, axis, domain, nil
}

// readGroupRoleRows reads the roles the group holds, each with its period.
func (s *Store) readGroupRoleRows(ctx context.Context, tx pgx.Tx, group accesstypes.Group) ([]policy.GroupRoleRow, error) {
	rows, err := tx.Query(ctx, s.domainUsers.groupRoles, group)
	if err != nil {
		return nil, errors.Wrap(err, "pgx.Tx.Query() group roles")
	}
	roles, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (policy.GroupRoleRow, error) {
		r := policy.GroupRoleRow{Group: group}
		var start, end *time.Time
		if err := row.Scan(&r.Kind, &r.Axis, &r.Domain, &r.Role, &start, &end); err != nil {
			return policy.GroupRoleRow{}, errors.Wrap(err, "pgx.CollectableRow.Scan()")
		}
		r.Period = periodOf(start, end)

		return r, nil
	})
	if err != nil {
		return nil, errors.Wrap(err, "pgx.CollectRows() group roles")
	}

	return roles, nil
}

// readGroupPlaces reads the group's members, each with their place's period.
func (s *Store) readGroupPlaces(ctx context.Context, tx pgx.Tx, group accesstypes.Group) ([]policy.GroupMember, error) {
	rows, err := tx.Query(ctx, s.domainUsers.groupPlaces, group)
	if err != nil {
		return nil, errors.Wrap(err, "pgx.Tx.Query() group members")
	}
	members, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (policy.GroupMember, error) {
		m := policy.GroupMember{Group: group}
		var start, end *time.Time
		if err := row.Scan(&m.User, &start, &end); err != nil {
			return policy.GroupMember{}, errors.Wrap(err, "pgx.CollectableRow.Scan()")
		}
		m.Period = periodOf(start, end)

		return m, nil
	})
	if err != nil {
		return nil, errors.Wrap(err, "pgx.CollectRows() group members")
	}

	return members, nil
}

// statement is one statement of a write with its arguments.
type statement struct {
	sql  string
	args []any
}

// inOneTransaction runs the statements in order in one read-committed transaction,
// whatever the database's default, as writeUnder does: a write of a row and its rows of
// the table of each domain's users commit together or not at all.
func (s *Store) inOneTransaction(ctx context.Context, what string, statements ...statement) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return errors.Wrapf(err, "pgxpool.Pool.BeginTx() %s", what)
	}
	defer func() {
		_ = tx.Rollback(context.WithoutCancel(ctx))
	}()
	for _, st := range statements {
		if _, err := tx.Exec(ctx, st.sql, st.args...); err != nil {
			return errors.Wrapf(err, "pgx.Tx.Exec() %s", what)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return errors.Wrapf(err, "pgx.Tx.Commit() %s", what)
	}

	return nil
}

// domainUserDeletes answers the statements that delete the rows by their keys.
func (s *Store) domainUserDeletes(rows []policy.DomainUser) []statement {
	statements := make([]statement, 0, len(rows))
	for i := range rows {
		statements = append(statements, statement{sql: s.domainUsers.delete, args: domainUserKey(&rows[i])})
	}

	return statements
}
