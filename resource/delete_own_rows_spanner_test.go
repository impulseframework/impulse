package resource

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"cloud.google.com/go/spanner"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/eventsource"
	"github.com/impulseframework/impulse/httpio"
)

// ownColumn is a CascadeFilterColumns row, a column of a filter, whose changes are
// recorded.
type ownColumn struct {
	ID       string             `spanner:"Id"`
	FilterID spanner.NullString `spanner:"FilterId"`
}

func (ownColumn) Resource() accesstypes.Resource {
	return "CascadeFilterColumns"
}

func (ownColumn) Config() Config {
	return Config{}.SetTrackChanges(true)
}

func (ownColumn) DefaultConfig() Config {
	return Config{}
}

// ownRowsAccount is a CascadeAccounts record of the library's whose delete takes its
// filters and their columns, both marked Own, the columns first.
type ownRowsAccount struct {
	ID string `spanner:"Id"`
}

func (ownRowsAccount) Resource() accesstypes.Resource {
	return "CascadeAccounts"
}

func (ownRowsAccount) DeleteTree() *DeleteTree {
	columns := DeleteKind{
		Resource: "CascadeFilterColumns", Words: DeleteWords{One: "column", Many: "columns"}, Key: []string{"Id"},
		Paths: []DeletePath{{{Columns: []string{"FilterId"}, Table: "CascadeFilters", References: []string{"Id"}}, byAccount[0]}},
		Own:   true, Rows: NewTakenRows(func(*PatchSet[ownColumn], *Caller) {}),
	}
	filters := filterKind(own)
	filters.Rows = NewTakenRows(armOwnFilter)

	return accountTree(nil, columns, filters)
}

// filterColumn is a column of a filter.
func filterColumn(id, filter string) *spanner.Mutation {
	return spanner.InsertMap("CascadeFilterColumns", map[string]any{"Id": id, "FilterId": filter})
}

// ownRowsOn runs each in one read-write transaction over the database with the kinds
// OwnRows answers for the accounts, a fresh set, and how many statements they have sent
// (ownRowsDelete.refuses). It answers how many they sent, and what each answered.
func ownRowsOn(t *testing.T, db *spanner.Client, accounts []string, each func(ctx context.Context, txn ReadWriteTransaction, kinds []TakenKind, sent func() int) error) (statements int, err error) {
	t.Helper()

	kinds := OwnRows[ownRowsAccount](func(context.Context, ReadWriteTransaction) ([]string, error) {
		return accounts, nil
	})
	if len(kinds) != 2 {
		t.Fatalf("OwnRows() answered %d kinds, want 2", len(kinds))
	}
	own, ok := kinds[0].(*ownKind)
	if !ok {
		t.Fatalf("OwnRows()'s first kind is a %T, want *ownKind", kinds[0])
	}
	own.rows.refuses = func(string) error {
		statements++

		return nil
	}
	err = NewSpannerClient(db).ExecuteFunc(t.Context(), func(ctx context.Context, txn ReadWriteTransaction) error {
		return each(ctx, txn, kinds, func() int { return statements })
	})

	return statements, err
}

// TestOwnRows holds, over the emulator, the kinds of a tenant's delete that take the rows
// of tables whose rows each belong to one account, for many accounts at once: the columns
// of the filters, then the filters, each counted under the accounts named and no others;
// a filter the kind's rule refuses refuses at Check in the rule's sentence; a Take with
// room takes both kinds' rows of the accounts, the columns first, writes a change record
// for each column, and leaves another account's rows; a Take with a small budget says rows
// are left and a second transaction finishes; a budget below one row takes nothing and says
// rows are left, with no error; no accounts send no statement; 200 accounts send as many as
// 2; and a record whose description marks no kind Own answers no kinds.
func TestOwnRows(t *testing.T) {
	t.Parallel()

	// column is what the delete of a column costs, with its change record; dee has two
	// filters more than a budget of one column takes.
	column := 1 + ChangeRecordMutations(eventsource.ProcessEvent("test"))
	dee := []*spanner.Mutation{spanner.InsertMap("CascadeAccounts", map[string]any{"Id": "dee"})}
	var deeFilters []string
	for i := range column + 2 {
		deeFilters = append(deeFilters, fmt.Sprintf("dee-%d", i))
		dee = append(dee, filter(deeFilters[i], "dee"))
	}
	db := reachDatabase(t, "own-rows", append([]*spanner.Mutation{
		spanner.InsertMap("CascadeAccounts", map[string]any{"Id": "ann"}),
		filter("ann-1", "ann"), filter("ann-2", "ann"), filterColumn("ann-1-x", "ann-1"), filterColumn("ann-1-y", "ann-1"),
		spanner.InsertMap("CascadeAccounts", map[string]any{"Id": "bo"}),
		filter("bo-1", "bo"), filterColumn("bo-1-x", "bo-1"),
		spanner.InsertMap("CascadeAccounts", map[string]any{"Id": "cy"}),
		filter("cy-1", "cy"), filterColumn("cy-1-x", "cy-1"),
		spanner.InsertMap("CascadeAccounts", map[string]any{"Id": "ruled"}),
		filter("ruled-1", "ruled"),
	}, dee...)...)
	two := []string{"ann", "bo"}
	many := []string{"ann", "bo"}
	for i := range 198 {
		many = append(many, fmt.Sprintf("nobody-%d", i))
	}

	counts := func(accounts []string) (columns, filters int64, statements int) {
		t.Helper()

		statements, err := ownRowsOn(t, db, accounts, func(ctx context.Context, txn ReadWriteTransaction, kinds []TakenKind, sent func() int) error {
			var err error
			if columns, err = kinds[0].Count(ctx, txn); err != nil {
				return fmt.Errorf("the columns' Count: %w", err)
			}
			first := sent()
			if filters, err = kinds[1].Count(ctx, txn); err != nil {
				return fmt.Errorf("the filters' Count: %w", err)
			}
			if more := sent() - first; more != 0 {
				t.Errorf("the second kind's Count on the transaction sent %d statements, want none: the first's count answers it", more)
			}
			for _, kind := range kinds {
				if err := kind.Check(ctx, txn); err != nil {
					return fmt.Errorf("a kind's Check: %w", err)
				}
			}

			return nil
		})
		if err != nil {
			t.Fatalf("counting and checking %d accounts = %v", len(accounts), err)
		}

		return columns, filters, statements
	}
	columns, filters, twoSent := counts(two)
	if columns != 3 || filters != 3 {
		t.Errorf("the counts under ann and bo = %d columns and %d filters, want 3 and 3", columns, filters)
	}
	if columns, filters, manySent := counts(many); columns != 3 || filters != 3 || manySent != twoSent {
		t.Errorf("200 accounts counted %d columns and %d filters in %d statements, want 3, 3 and the %d of 2 accounts", columns, filters, manySent, twoSent)
	}
	if columns, filters, sent := counts(nil); columns != 0 || filters != 0 || sent != 0 {
		t.Errorf("no accounts counted %d columns and %d filters in %d statements, want none", columns, filters, sent)
	}

	_, err := ownRowsOn(t, db, []string{"ann", "ruled"}, func(ctx context.Context, txn ReadWriteTransaction, kinds []TakenKind, _ func() int) error {
		if err := kinds[0].Check(ctx, txn); err != nil {
			t.Errorf("the columns' Check = %v, want nil: their delete asks nothing", err)
		}

		return kinds[1].Check(ctx, txn)
	})
	if want := "This filter is ruled out of a delete."; !httpio.HasBadRequest(err) || !strings.Contains(err.Error(), want) {
		t.Errorf("the filters' Check over a filter the rule refuses = %v, want the rule's %q", err, want)
	}

	var sqls []string
	_, err = ownRowsOn(t, db, two, func(ctx context.Context, txn ReadWriteTransaction, kinds []TakenKind, _ func() int) error {
		own, ok := kinds[0].(*ownKind)
		if !ok {
			return fmt.Errorf("OwnRows()'s first kind is a %T, want *ownKind", kinds[0])
		}
		own.rows.refuses = func(sql string) error {
			sqls = append(sqls, sql)

			return nil
		}
		rows, mutations, more, err := kinds[0].Take(ctx, txn, DeleteMutationLimit, eventsource.ProcessEvent("test"))
		if err != nil {
			return fmt.Errorf("the first kind's Take: %w", err)
		}
		if want := 3*column + 3; rows != 6 || mutations != want || more {
			t.Errorf("the first kind's Take with room = %d rows, %d mutations, more %v, want 6, %d, false", rows, mutations, more, want)
		}
		rows, mutations, more, err = kinds[1].Take(ctx, txn, DeleteMutationLimit, eventsource.ProcessEvent("test"))
		if rows != 0 || mutations != 0 || more || err != nil {
			t.Errorf("the second kind's Take = %d rows, %d mutations, more %v, %v, want nothing and none left", rows, mutations, more, err)
		}
		if err != nil {
			return fmt.Errorf("the second kind's Take: %w", err)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("the Take with room = %v", err)
	}
	if gone := rowsStanding(t, db, "CascadeFilterColumns", "ann-1-x", "ann-1-y", "bo-1-x") + rowsStanding(t, db, "CascadeFilters", "ann-1", "ann-2", "bo-1"); gone != 0 {
		t.Errorf("the Take with room left %d of ann's and bo's rows, want none", gone)
	}
	if rowsStanding(t, db, "CascadeFilterColumns", "cy-1-x") != 1 || rowsStanding(t, db, "CascadeFilters", "cy-1") != 1 {
		t.Error("the Take with room took cy's rows, want them standing")
	}
	first := -1
	for i, sql := range sqls {
		if strings.Contains(sql, "CascadeFilterColumns") || strings.Contains(sql, "CascadeFilters") {
			first = i

			break
		}
	}
	if first < 0 || !strings.Contains(sqls[first], "CascadeFilterColumns") {
		t.Errorf("the Take with room read the filters before their columns: %q", sqls)
	}
	var recorded int64
	if err := db.Single().Query(t.Context(), spanner.Statement{SQL: "SELECT COUNT(*) FROM DataChangeEvents WHERE TableName = 'CascadeFilterColumns' AND RowId IN UNNEST(@ids)", Params: map[string]any{"ids": []string{"ann-1-x", "ann-1-y", "bo-1-x"}}}).Do(func(row *spanner.Row) error {
		return row.Column(0, &recorded)
	}); err != nil {
		t.Fatalf("counting the change records: %v", err)
	}
	if recorded != 3 {
		t.Errorf("the Take with room wrote %d change records of the columns, want 3", recorded)
	}

	take := func(accounts []string, budget int) (rows int64, mutations int, more bool) {
		t.Helper()

		if _, err := ownRowsOn(t, db, accounts, func(ctx context.Context, txn ReadWriteTransaction, kinds []TakenKind, _ func() int) error {
			var err error
			rows, mutations, more, err = kinds[0].Take(ctx, txn, budget, eventsource.ProcessEvent("test"))
			if err != nil {
				return fmt.Errorf("the Take: %w", err)
			}

			return nil
		}); err != nil {
			t.Fatalf("the Take of %v with budget %d = %v", accounts, budget, err)
		}

		return rows, mutations, more
	}
	if rows, mutations, more := take([]string{"dee"}, column); rows != int64(column) || mutations != column || !more {
		t.Errorf("the Take of dee's filters with a budget of %d = %d rows, %d mutations, more %v, want %d, %d, true", column, rows, mutations, more, column, column)
	}
	if rows, _, more := take([]string{"dee"}, DeleteMutationLimit); rows != 2 || more || rowsStanding(t, db, "CascadeFilters", deeFilters...) != 0 {
		t.Errorf("the second transaction's Take of dee's filters = %d rows, more %v, want 2 and none left", rows, more)
	}
	if rows, mutations, more := take([]string{"cy"}, 1); rows != 0 || mutations != 0 || !more || rowsStanding(t, db, "CascadeFilterColumns", "cy-1-x") != 1 {
		t.Errorf("the Take of cy's rows with a budget below a column = %d rows, %d mutations, more %v, want nothing taken and rows left", rows, mutations, more)
	}
	sentNone, err := ownRowsOn(t, db, nil, func(ctx context.Context, txn ReadWriteTransaction, kinds []TakenKind, _ func() int) error {
		rows, mutations, more, err := kinds[0].Take(ctx, txn, DeleteMutationLimit)
		if rows != 0 || mutations != 0 || more {
			t.Errorf("the Take of no accounts = %d rows, %d mutations, more %v, want nothing and none left", rows, mutations, more)
		}
		if err != nil {
			return fmt.Errorf("the Take of no accounts: %w", err)
		}

		return nil
	})
	if err != nil || sentNone != 0 {
		t.Errorf("the Take of no accounts = %v in %d statements, want nil in none", err, sentNone)
	}

	if kinds := OwnRows[reachAccount](func(context.Context, ReadWriteTransaction) ([]string, error) { return two, nil }); kinds != nil {
		t.Errorf("OwnRows() of a record that marks no kind Own = %d kinds, want none", len(kinds))
	}
}
