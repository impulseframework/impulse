package resource

import (
	"context"
	"slices"

	"cloud.google.com/go/spanner"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/eventsource"
)

// OwnRows answers, as kinds handed to another delete (TakenKind), the rows of the tables
// whose rows each belong to one account (DeleteKind.Own) that a delete of each record keys
// answers would take: a tenant's delete takes with them the rows of every account it
// deletes, all at once, by a fixed number of statements, none for each account. keys
// answers, as text, the keys of the records whose rows are meant, as the transaction it
// is handed reads them; R's key is one column.
//
// It reads R's description as the metadata reads it, and answers one kind for each kind
// of its Taken marked Own, in the description's order, all sharing one cut of the
// description: the record with no cost of its own (its row is not this delete's to take),
// Taken the Own kinds alone, nothing refusing, nothing under it, no tenants. It answers nil
// where R declares no description, or none of its taken kinds is marked Own.
//
// Each kind's Count is its rows under any of the records, counted as one record's delete
// counts the kind, by statements whose number does not grow with the number of records:
// the top of each way is held to the keys with IN UNNEST. The count is made once for a
// transaction and answers every kind's Count on it. Check asks every row of the kind
// what the row's own delete armed against nobody asks (its registered question, its
// delete rule), where it asks anything, and answers the first refusal as the row's delete
// answers it. The first kind's Take runs one round over the cut description as a remove
// that asks nothing runs it, with the budget as its size and the clock the context
// carries (DeleteRemoveOver): deepest level first, each row through its own delete
// armed against nobody, so its change record, its files and its events are written as
// any taken row's. It answers the rows it buffered, what they cost, and whether rows are
// left; the other kinds' Take answer nothing and none left, their rows having gone in that
// round. A budget that holds no row answers nothing taken and rows left, with no error:
// the delete the kinds are handed to refuses where its whole remove took nothing.
//
// With no keys a kind counts nothing, asks nothing and takes nothing, and sends no
// statement. On a transaction that is not Spanner's it does nothing either, as the delete
// of one record takes nothing there.
func OwnRows[R Resourcer](keys func(ctx context.Context, txn ReadWriteTransaction) ([]string, error)) []TakenKind {
	tree := ownCut(NewMetadata[R]().deleteTree)
	if tree == nil {
		return nil
	}
	tracked, ok := takenTracked(tree, false)
	if !ok {
		return nil
	}
	rows := &ownRowsDelete{tree: tree, tracked: tracked, keys: keys, refuses: nil, asked: nil, held: nil, counted: nil, walker: nil}
	kinds := make([]TakenKind, 0, len(tree.Taken))
	for i := range tree.Taken {
		kinds = append(kinds, &ownKind{rows: rows, kind: &tree.Taken[i], first: i == 0})
	}

	return kinds
}

// ownCut is the part of a record's description OwnRows takes: the record with no cost of
// its own, its taken kinds marked Own alone, in their order, nothing refusing, nothing
// under it, and no tenants. It is nil where the record has no description, is keyed by
// more than one column, or takes no kind marked Own.
func ownCut(tree *DeleteTree) *DeleteTree {
	if tree == nil || len(tree.Key) != 1 {
		return nil
	}
	own := slices.DeleteFunc(slices.Clone(tree.Taken), func(kind DeleteKind) bool { return !kind.Own })
	if len(own) == 0 {
		return nil
	}

	return &DeleteTree{
		Record: tree.Record, Words: tree.Words, Key: tree.Key, Cost: DeleteCost{IndexEntries: 0, Files: 0},
		Taken: own, RefusedBy: nil, Under: nil, Tenant: nil, Tenants: nil,
	}
}

// ownRowsDelete is what the kinds OwnRows answers share: the cut description, whether each
// kind's changes are recorded, the records' keys, and what was read of them on the
// transaction last asked (asked): the keys (held), and the count of every kind (counted)
// with the delete that made it (walker), whose second walk asks the rows (Check). A
// retried save runs on a new transaction, which reads them anew.
type ownRowsDelete struct {
	tree    *DeleteTree
	tracked map[accesstypes.Resource]bool
	keys    func(ctx context.Context, txn ReadWriteTransaction) ([]string, error)
	// refuses is asked about every statement the kinds send, before it is sent, as
	// PatchSet.deleteRefuses is: a test counts the statements by it. It is nil outside
	// tests.
	refuses func(sql string) error
	asked   *SpannerReadWriteTransaction
	held    []string
	counted *takenStart
	walker  *takingDelete
}

// keysOn are the records' keys as the transaction reads them, read once for it.
func (o *ownRowsDelete) keysOn(ctx context.Context, txn *SpannerReadWriteTransaction) ([]string, error) {
	if o.asked == txn {
		return o.held, nil
	}
	keys, err := o.keys(ctx, txn)
	if err != nil {
		return nil, err
	}
	o.asked, o.held, o.counted, o.walker = txn, keys, nil, nil

	return keys, nil
}

// deleteOn is the delete of the records' rows on the transaction over the cut
// description, started from the keys (heldKeys) and armed against nobody, and how it
// sends its counts (takingDelete.sendsOn).
func (o *ownRowsDelete) deleteOn(txn *SpannerReadWriteTransaction, keys []string) (*takingDelete, rowCounter) {
	key := map[string]any{o.tree.Key[0]: heldKeys(keys)}
	d := &takingDelete{
		asked:    &recordedDelete{tree: o.tree, key: key, caller: nil},
		query:    &takenQuery{tree: o.tree, key: key, under: nil},
		txn:      txn,
		caller:   nil,
		page:     nil,
		byTenant: nil,
		size:     0,
		also:     nil,
		pageRows: 0,
		unasked:  false,
		limit:    0,
		clock:    nil,
		buffered: false,
		first:    0,
		handed:   true,
	}
	count := d.sendsOn(txn, o.refuses)

	return d, count
}

// walked is the count of every kind on the transaction, made once for it (the first walk
// of one record's delete, takingDelete.count), and the delete that made it: none where the
// transaction is not Spanner's or the keys name no record.
func (o *ownRowsDelete) walked(ctx context.Context, txn ReadWriteTransaction) (*takingDelete, *takenStart, error) {
	spannerTxn, ok := txn.(*SpannerReadWriteTransaction)
	if !ok {
		return nil, nil, nil
	}
	keys, err := o.keysOn(ctx, spannerTxn)
	if err != nil || len(keys) == 0 {
		return nil, nil, err
	}
	if o.counted != nil {
		return o.walker, o.counted, nil
	}
	d, count := o.deleteOn(spannerTxn, keys)
	d.clock = newRemoveClock(d.limit)
	start, err := reaching(func(reach int) (*takenStart, error) {
		return d.count(ctx, count, reach)
	})
	if err != nil {
		return nil, nil, err
	}
	o.walker, o.counted = d, start

	return d, start, nil
}

// take runs one round of the cut description on the transaction as a remove that asks
// nothing runs it, with the budget as its size, on the clock the context carries: the
// rows it buffered, what they cost, and whether rows are left.
func (o *ownRowsDelete) take(ctx context.Context, txn ReadWriteTransaction, budget int, eventSource ...eventsource.EventSource) (rows int64, mutations int, more bool, err error) {
	spannerTxn, ok := txn.(*SpannerReadWriteTransaction)
	if !ok {
		return 0, 0, false, nil
	}
	keys, err := o.keysOn(ctx, spannerTxn)
	if err != nil || len(keys) == 0 {
		return 0, 0, false, err
	}
	if budget <= 0 {
		return 0, 0, true, nil
	}
	d, count := o.deleteOn(spannerTxn, keys)
	d.size, d.unasked = budget, true
	if clock, ok := removeClockFrom(ctx); ok {
		d.clock = clock
	}
	round, err := d.run(ctx, count, o.tracked, true, eventSource...)
	if err != nil {
		return 0, 0, false, err
	}

	return round.deleted, round.mutations, !round.finished, nil
}

// ownKind is one kind OwnRows answers: a kind of the cut description, and whether it is
// the first, whose Take takes every kind's rows.
type ownKind struct {
	rows  *ownRowsDelete
	kind  *DeleteKind
	first bool
}

// Words are the kind's words.
func (k *ownKind) Words() DeleteWords {
	return k.kind.Words
}

// Count is the kind's rows under any of the records, as the transaction reads them.
func (k *ownKind) Count(ctx context.Context, txn ReadWriteTransaction) (int64, error) {
	_, start, err := k.rows.walked(ctx, txn)
	if err != nil || start == nil {
		return 0, err
	}

	return start.total(k.kind), nil
}

// Check asks every row of the kind under the records what its own delete armed against
// nobody asks, where it asks anything, and answers the first refusal as the row's delete
// answers it. A kind with no rows, or whose delete asks its rows nothing, reads none.
func (k *ownKind) Check(ctx context.Context, txn ReadWriteTransaction) error {
	d, start, err := k.rows.walked(ctx, txn)
	if err != nil || start == nil || start.total(k.kind) == 0 {
		return err
	}
	dbType := d.txn.DBType()
	armed := k.kind.Rows.kind(nil)
	if err := armed.checkPermissions(ctx, dbType); err != nil {
		return d.asked.refuseRow(ctx, k.kind, false, err)
	}
	asks, err := armed.takenAsks(dbType)
	if err != nil {
		return err
	}
	if !asks.asksRows() {
		return nil
	}
	_, err = d.walk(ctx, start, func(at *takenStart) (bool, error) {
		for level := at.levels.deepest; level >= 0; level-- {
			if at.levels.at(k.kind, level) == 0 {
				continue
			}
			if err := d.rowsAt(ctx, at.query, k.kind, level, at.levels.below(), asks, func(taken takenDelete, answers []spanner.NullBool) error {
				byRule, err := taken.row.checkTaken(ctx, d.txn, asks, answers)
				if err != nil {
					return d.asked.refuseRow(ctx, k.kind, byRule, err)
				}

				return nil
			}); err != nil {
				return false, err
			}
		}

		return false, nil
	})

	return err
}

// Take takes, for the first kind, what fits the budget of every kind's rows under the
// records (ownRowsDelete.take); every other kind answers nothing and none left.
func (k *ownKind) Take(ctx context.Context, txn ReadWriteTransaction, budget int, eventSource ...eventsource.EventSource) (rows int64, mutations int, more bool, err error) {
	if !k.first {
		return 0, 0, false, nil
	}

	return k.rows.take(ctx, txn, budget, eventSource...)
}
