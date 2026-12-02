package postgresstore

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/access/internal/policy"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/jackc/pgx/v5"
)

// The table of changes, named {Prefix}{Store}PolicyChanges: one row for each place a
// permission row is held (the whole application, every domain, or one domain), with when
// a row of that place last changed. A row belongs to the place policy.ByPlace puts it in.
// Every write of a permission row writes its place's row in the same transaction, and an
// engine that holds the store's rows by place reads again only the places whose row is
// not the one it holds (ReadPolicyChanges). No write deletes a row of the table.
//
// The engine tells a change by the value differing, so each write leaves a value strictly
// later than the one it replaces: the database's clock, or the value replaced and one
// microsecond where two writes fall inside one tick of the clock. A write's changed rows
// are the last statements of its transaction, in policy.CompareScopes order: every write
// takes the locks on those rows after its other locks and in one order, so two writes
// never wait on each other.

// changeStatements are the statements of the table of changes, built once with the
// store's table names.
type changeStatements struct {
	// policyChanged writes the changed row of one place, and policyChangedOfGroup the
	// changed row of where a group is kept: none where the group is not there.
	policyChanged        string
	policyChangedOfGroup string
	// read reads every row of the table.
	read string
}

func newChangeStatements(n *tableNames) changeStatements {
	later := fmt.Sprintf(`on conflict ("Kind", "Axis", "DomainId") do update set "ChangedAt" = greatest(clock_timestamp(), %s."ChangedAt" + interval '1 microsecond')`, n.policyChanges)

	return changeStatements{
		policyChanged: fmt.Sprintf(`insert into %s ("Kind", "Axis", "DomainId", "ChangedAt") values ($1, $2, $3, clock_timestamp())
%s`, n.policyChanges, later),
		policyChangedOfGroup: fmt.Sprintf(`insert into %s ("Kind", "Axis", "DomainId", "ChangedAt") select g."Kind", g."Axis", g."DomainId", clock_timestamp() from %s g where g."Id" = $1
%s`, n.policyChanges, n.groups, later),
		read: fmt.Sprintf(`select "Kind", "Axis", "DomainId", "ChangedAt" from %s`, n.policyChanges),
	}
}

// policyChangesDDL returns the schema statement of the table of changes. Its rows are held
// where a permission row is held, and the database checks the kind against the three.
func (s *Store) policyChangesDDL() []string {
	n := s.names
	quote := func(name string) string { return pgx.Identifier{name}.Sanitize() }

	return []string{
		fmt.Sprintf(`CREATE TABLE %s (
  "Kind" TEXT NOT NULL,
  "Axis" TEXT NOT NULL,
  "DomainId" TEXT NOT NULL,
  "ChangedAt" TIMESTAMPTZ NOT NULL,
  PRIMARY KEY ("Kind", "Axis", "DomainId"),
  CONSTRAINT %s CHECK ("Kind" IN ('%s', '%s', '%s'))
)`, n.policyChanges, quote(n.rawPolicyChanges+"Kind"), policy.KindGlobal, policy.KindDomain, policy.KindEvery),
	}
}

// policyChangedStatements answers the statements that write the changed row of each place,
// once for each place however often it is named, in policy.CompareScopes order.
func (s *Store) policyChangedStatements(places ...accesstypes.PolicyScope) []statement {
	places = slices.Clone(places)
	slices.SortFunc(places, policy.CompareScopes)
	places = slices.CompactFunc(places, func(a, b accesstypes.PolicyScope) bool { return policy.CompareScopes(a, b) == 0 })
	statements := make([]statement, 0, len(places))
	for _, place := range places {
		kind, axis, domain := policy.ScopeColumns(place)
		statements = append(statements, statement{sql: s.changes.policyChanged, args: []any{kind, axis, domain}})
	}

	return statements
}

// groupChanged is the statement that writes the changed row of where the group is kept,
// read from the group's row in the same statement.
func (s *Store) groupChanged(group accesstypes.Group) statement {
	return statement{sql: s.changes.policyChangedOfGroup, args: []any{group}}
}

// placesDeleted runs a delete inside tx and answers the places its returning clause names
// as ("Kind", "Axis", "DomainId"): none for a delete that returns nothing. A place a
// delete cannot know before it runs comes from the delete itself, since a read before it,
// at read committed, can miss a row the delete then takes.
func placesDeleted(ctx context.Context, tx pgx.Tx, sql string, args ...any) ([]accesstypes.PolicyScope, error) {
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, errors.Wrap(err, "pgx.Tx.Query() delete")
	}
	places, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (accesstypes.PolicyScope, error) {
		var kind, axis, domain string
		if err := row.Scan(&kind, &axis, &domain); err != nil {
			return accesstypes.PolicyScope{}, errors.Wrap(err, "pgx.CollectableRow.Scan()")
		}
		place, err := policy.ScopeFromColumns(kind, axis, domain)
		if err != nil {
			return accesstypes.PolicyScope{}, errors.Wrap(err, "policy.ScopeFromColumns()")
		}

		return place, nil
	})
	if err != nil {
		return nil, errors.Wrap(err, "pgx.CollectRows() places")
	}

	return places, nil
}

// execAll runs the statements in order inside tx.
func execAll(ctx context.Context, tx pgx.Tx, what string, statements []statement) error {
	for _, st := range statements {
		if _, err := tx.Exec(ctx, st.sql, st.args...); err != nil {
			return errors.Wrapf(err, "pgx.Tx.Exec() %s", what)
		}
	}

	return nil
}

// policyReads are the statements one read of the policy runs, one for each table: the
// whole store's (wholeReads), or the rows of one place (placeReads). A place that is not
// one domain holds no role on a record, so its read of the two record tables is none (an
// empty statement).
type policyReads struct {
	roles, grants, memberships        statement
	groups, groupMembers, groupRoles  statement
	recordUserRoles, recordGroupRoles statement
}

// wholeReads are the statements that read every row of the store.
func (s *Store) wholeReads() *policyReads {
	return &policyReads{
		roles:            statement{sql: s.sqlReadRoles},
		grants:           statement{sql: s.sqlReadGrants},
		memberships:      statement{sql: s.sqlReadMemberships},
		groups:           statement{sql: s.groups.readGroups},
		groupMembers:     statement{sql: s.groups.readMembers},
		groupRoles:       statement{sql: s.groups.readRoles},
		recordUserRoles:  statement{sql: s.recordRoles.readUsers},
		recordGroupRoles: statement{sql: s.recordRoles.readGroups},
	}
}

// placeReads are the statements that read the rows of one place, as policy.ByPlace places
// them: the rows whose own columns name it, the members of the groups kept there, and, for
// one domain, the roles held on its records. Each reads by a key or an index that leads
// with the place's columns.
func (s *Store) placeReads(place accesstypes.PolicyScope) *policyReads {
	kind, axis, domain := policy.ScopeColumns(place)
	args := []any{kind, axis, domain}
	reads := &policyReads{
		roles:        statement{sql: s.sqlReadRolesAt, args: args},
		grants:       statement{sql: s.sqlReadGrantsAt, args: args},
		memberships:  statement{sql: s.sqlReadMembershipsAt, args: args},
		groups:       statement{sql: s.groups.readGroupsAt, args: args},
		groupMembers: statement{sql: s.groups.readMembersAt, args: args},
		groupRoles:   statement{sql: s.groups.readRolesAt, args: args},
	}
	if kind == policy.KindDomain {
		reads.recordUserRoles = statement{sql: s.recordRoles.readUsersAt, args: []any{axis, domain}}
		reads.recordGroupRoles = statement{sql: s.recordRoles.readGroupsAt, args: []any{axis, domain}}
	}

	return reads
}

// ReadPolicyChanges answers which places changed since the values held, with their rows,
// in one repeatable-read transaction, so the table of changes and the rows read observe
// the same store state. It reads the table of changes, and then the rows of only the
// places whose row is not the one held (policy.Moved). Where held is nil, an engine's
// first read, or more than policy.PlacesReadApart places moved, it reads the whole store
// as ReadPolicy does and says so (Whole).
func (s *Store) ReadPolicyChanges(ctx context.Context, held map[accesstypes.PolicyScope]time.Time) (*policy.Changes, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, errors.Wrap(err, "pgxpool.Pool.BeginTx()")
	}
	defer func() {
		_ = tx.Rollback(context.WithoutCancel(ctx))
	}()

	rows, err := tx.Query(ctx, s.changes.read)
	if err != nil {
		return nil, errors.Wrap(err, "pgx.Tx.Query() policy changes")
	}
	changed := make(map[accesstypes.PolicyScope]time.Time)
	var kind, axis, domain string
	var at time.Time
	_, err = pgx.ForEachRow(rows, []any{&kind, &axis, &domain, &at}, func() error {
		place, err := policy.ScopeFromColumns(kind, axis, domain)
		if err != nil {
			return errors.Wrap(err, "policy.ScopeFromColumns()")
		}
		changed[place] = at

		return nil
	})
	if err != nil {
		return nil, errors.Wrap(err, "pgx.ForEachRow() policy changes")
	}

	changes := &policy.Changes{Changed: changed}
	moved := policy.Moved(held, changed)
	if held == nil || len(moved) > policy.PlacesReadApart {
		records, err := s.readPolicy(ctx, tx, s.wholeReads())
		if err != nil {
			return nil, err
		}
		changes.Places, changes.Whole = policy.ByPlace(records), true
	} else {
		changes.Places = make(map[accesstypes.PolicyScope]*policy.Records, len(moved))
		for _, place := range moved {
			records, err := s.readPolicy(ctx, tx, s.placeReads(place))
			if err != nil {
				return nil, err
			}
			changes.Places[place] = records
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, errors.Wrap(err, "pgx.Tx.Commit()")
	}

	return changes, nil
}
