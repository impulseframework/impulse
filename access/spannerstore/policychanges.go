package spannerstore

import (
	"context"
	"fmt"
	"slices"
	"time"

	"cloud.google.com/go/spanner"
	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/access/internal/policy"
	"github.com/impulseframework/impulse/accesstypes"
)

// The table of changes, named {Prefix}{Store}PolicyChanges: one row for each place a
// permission row is held (the whole application, every domain, or one domain), with when
// a row of that place last changed. A row belongs to the place policy.ByPlace puts it in.
// Every write of a permission row writes its place's row in the same transaction, with the
// commit's timestamp, and an engine that holds the store's rows by place reads again only
// the places whose row is not the one it holds (ReadPolicyChanges). No write deletes a row
// of the table: a place that has no permission row left keeps its row.

// colChangedAt is the column of the table of changes that holds when a place last changed.
const colChangedAt = "ChangedAt"

// policyChangesDDL returns the schema statement of the table of changes. Its rows are held
// where a permission row is held, and the database checks the kind against the three.
func (s *Store) policyChangesDDL() []string {
	n := s.names

	return []string{
		fmt.Sprintf(`CREATE TABLE %s (
  Kind STRING(16) NOT NULL,
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  ChangedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT %sKind CHECK (Kind IN ('%s', '%s', '%s')),
) PRIMARY KEY (Kind, Axis, DomainId)`, n.policyChanges, n.policyChanges, policy.KindGlobal, policy.KindDomain, policy.KindEvery),
	}
}

// policyChanged answers the mutations that write the changed row of each place, once for
// each place however often it is named, in policy.CompareScopes order, each with the
// commit's timestamp. It reads nothing, so a write that applies blind stays blind.
func (s *Store) policyChanged(places ...accesstypes.PolicyScope) []*spanner.Mutation {
	places = slices.Clone(places)
	slices.SortFunc(places, policy.CompareScopes)
	places = slices.CompactFunc(places, func(a, b accesstypes.PolicyScope) bool { return policy.CompareScopes(a, b) == 0 })
	ms := make([]*spanner.Mutation, 0, len(places))
	for _, place := range places {
		kind, axis, domain := policy.ScopeColumns(place)
		ms = append(ms, spanner.InsertOrUpdate(s.names.policyChanges, []string{colKind, colAxis, colDomain, colChangedAt}, []any{kind, axis, domain, spanner.CommitTimestamp}))
	}

	return ms
}

// placesFor answers, inside the transaction of a write, the places whose changed row the
// write writes.
type placesFor func(ctx context.Context, txn *spanner.ReadWriteTransaction) ([]accesstypes.PolicyScope, error)

// placesAt answers the places a write names itself, with nothing to read.
func placesAt(places ...accesstypes.PolicyScope) placesFor {
	return func(context.Context, *spanner.ReadWriteTransaction) ([]accesstypes.PolicyScope, error) {
		return places, nil
	}
}

// groupPlace answers the place of a write of the group's members: where the group is kept,
// read in the write's transaction. A group that is not there has no place: none is
// answered, and a write that needs the group refuses before it gets here.
func (s *Store) groupPlace(group accesstypes.Group) placesFor {
	return func(ctx context.Context, txn *spanner.ReadWriteTransaction) ([]accesstypes.PolicyScope, error) {
		place, found, err := s.groupKeptPlace(ctx, txn, group)
		if err != nil || !found {
			return nil, err
		}

		return []accesstypes.PolicyScope{place}, nil
	}
}

// groupKeptPlace reads where the group is kept, as a place; found is false where the group
// is not there.
func (s *Store) groupKeptPlace(ctx context.Context, txn *spanner.ReadWriteTransaction, group accesstypes.Group) (place accesstypes.PolicyScope, found bool, err error) {
	kind, axis, domain, err := s.groupKept(ctx, txn, group)
	switch {
	case errors.Is(err, policy.ErrNoGroup):
		return accesstypes.PolicyScope{}, false, nil
	case err != nil:
		return accesstypes.PolicyScope{}, false, err
	}
	place, err = policy.GroupFromColumns(kind, axis, domain)
	if err != nil {
		return accesstypes.PolicyScope{}, false, errors.Wrap(err, "policy.GroupFromColumns()")
	}

	return place, true, nil
}

// readPlaces reads, inside a write's transaction, the distinct places a statement selects
// as (Kind, Axis, DomainId) columns.
func readPlaces(ctx context.Context, txn *spanner.ReadWriteTransaction, stmt spanner.Statement) ([]accesstypes.PolicyScope, error) {
	var places []accesstypes.PolicyScope
	err := txn.Query(ctx, stmt).Do(func(row *spanner.Row) error {
		var kind, axis, domain string
		if err := row.Columns(&kind, &axis, &domain); err != nil {
			return errors.Wrap(err, "spanner.Row.Columns()")
		}
		place, err := policy.ScopeFromColumns(kind, axis, domain)
		if err != nil {
			return errors.Wrap(err, "policy.ScopeFromColumns()")
		}
		places = append(places, place)

		return nil
	})
	if err != nil {
		return nil, errors.Wrap(err, "spanner.ReadWriteTransaction.Query() places")
	}

	return places, nil
}

// policyReads are the statements one read of the policy runs, one for each table: the
// whole store's (wholeReads), or the rows of one place (placeReads). A place that is not
// one domain holds no role on a record, so its read of the two record tables is none (an
// empty statement).
type policyReads struct {
	roles, grants, memberships        spanner.Statement
	groups, groupMembers, groupRoles  spanner.Statement
	recordUserRoles, recordGroupRoles spanner.Statement
}

// wholeReads are the statements that read every row of the store.
func (s *Store) wholeReads() *policyReads {
	return &policyReads{
		roles:            spanner.Statement{SQL: s.sqlReadRoles},
		grants:           spanner.Statement{SQL: s.sqlReadGrants},
		memberships:      spanner.Statement{SQL: s.sqlReadMemberships},
		groups:           spanner.Statement{SQL: s.groups.readGroups},
		groupMembers:     spanner.Statement{SQL: s.groups.readMembers},
		groupRoles:       spanner.Statement{SQL: s.groups.readRoles},
		recordUserRoles:  spanner.Statement{SQL: s.records.readUsers},
		recordGroupRoles: spanner.Statement{SQL: s.records.readGroups},
	}
}

// placeReads are the statements that read the rows of one place, as policy.ByPlace places
// them: the rows whose own columns name it, the members of the groups kept there, and, for
// one domain, the roles held on its records.
func (s *Store) placeReads(place accesstypes.PolicyScope) *policyReads {
	kind, axis, domain := policy.ScopeColumns(place)
	params := map[string]any{paramKind: kind, paramAxis: axis, paramDomain: domain}
	reads := &policyReads{
		roles:        spanner.Statement{SQL: s.sqlReadRolesAt, Params: params},
		grants:       spanner.Statement{SQL: s.sqlReadGrantsAt, Params: params},
		memberships:  spanner.Statement{SQL: s.sqlReadMembershipsAt, Params: params},
		groups:       spanner.Statement{SQL: s.groups.readGroupsAt, Params: params},
		groupMembers: spanner.Statement{SQL: s.groups.readMembersAt, Params: params},
		groupRoles:   spanner.Statement{SQL: s.groups.readRolesAt, Params: params},
	}
	if kind == policy.KindDomain {
		at := map[string]any{paramAxis: axis, paramDomain: domain}
		reads.recordUserRoles = spanner.Statement{SQL: s.records.readUsersAt, Params: at}
		reads.recordGroupRoles = spanner.Statement{SQL: s.records.readGroupsAt, Params: at}
	}

	return reads
}

// ReadPolicyChanges answers which places changed since the values held, with their rows,
// in one read-only transaction, so the table of changes and the rows read observe the same
// store state. It reads the table of changes, and then the rows of only the places whose
// row is not the one held (policy.Moved). Where held is nil, an engine's first read, or
// more than policy.PlacesReadApart places moved, it reads the whole store as ReadPolicy
// does and says so (Whole).
func (s *Store) ReadPolicyChanges(ctx context.Context, held map[accesstypes.PolicyScope]time.Time) (*policy.Changes, error) {
	txn := s.client.ReadOnlyTransaction()
	defer txn.Close()

	changed := make(map[accesstypes.PolicyScope]time.Time)
	err := txn.Query(ctx, spanner.Statement{SQL: s.sqlReadChanged}).Do(func(row *spanner.Row) error {
		var kind, axis, domain string
		var at time.Time
		if err := row.Columns(&kind, &axis, &domain, &at); err != nil {
			return errors.Wrap(err, "spanner.Row.Columns()")
		}
		place, err := policy.ScopeFromColumns(kind, axis, domain)
		if err != nil {
			return errors.Wrap(err, "policy.ScopeFromColumns()")
		}
		changed[place] = at

		return nil
	})
	if err != nil {
		return nil, errors.Wrap(err, "spanner.ReadOnlyTransaction.Query() policy changes")
	}

	moved := policy.Moved(held, changed)
	if held == nil || len(moved) > policy.PlacesReadApart {
		records, err := s.readPolicy(ctx, txn, s.wholeReads())
		if err != nil {
			return nil, err
		}

		return &policy.Changes{Changed: changed, Places: policy.ByPlace(records), Whole: true}, nil
	}

	places := make(map[accesstypes.PolicyScope]*policy.Records, len(moved))
	for _, place := range moved {
		records, err := s.readPolicy(ctx, txn, s.placeReads(place))
		if err != nil {
			return nil, err
		}
		places[place] = records
	}

	return &policy.Changes{Changed: changed, Places: places}, nil
}
