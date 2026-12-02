package resource

import (
	"context"
	"slices"
	"strings"
	"testing"

	"cloud.google.com/go/spanner"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/eventsource"
	"github.com/impulseframework/impulse/httpio"
)

// own is the mark of a kind of a table whose rows each belong to one account.
func own(kind *DeleteKind) { kind.Own = true }

// ownFilter is a CascadeFilters row whose delete asks a rule, which refuses a filter whose
// id starts with "ruled", and, armed, the caller's grant.
type ownFilter struct {
	ID        string             `spanner:"Id"`
	AccountID spanner.NullString `spanner:"AccountId"`
}

func (ownFilter) Resource() accesstypes.Resource {
	return "CascadeFilters"
}

// armOwnFilter arms a filter's delete as the generator arms a kind a record takes.
func armOwnFilter(patchSet *PatchSet[ownFilter], caller *Caller) {
	patchSet.RegisterValidateDeleteFunc(func(context.Context, ReadWriteTransaction) error {
		if strings.HasPrefix(patchSet.PrimaryKey().RowID(), "ruled") {
			return httpio.NewBadRequestMessage("This filter is ruled out of a delete.")
		}

		return nil
	})
	if caller.IsZero() {
		return
	}
	patchSet.Enforce(caller, newDeleteSet[ownFilter](), accesstypes.Delete)
}

// ownAccount is a CascadeAccounts record of the library's whose delete takes its filters,
// which are no tenant's, marked Own.
type ownAccount struct {
	ID string `spanner:"Id"`
}

func (ownAccount) Resource() accesstypes.Resource {
	return "CascadeAccounts"
}

func (ownAccount) DeleteTree() *DeleteTree {
	kind := filterKind(own)
	kind.Rows = NewTakenRows(armOwnFilter)

	return accountTree(reachCompanies, kind)
}

// reachFilterAccount is ownAccount with its filters marked WithinReach in place of Own.
type reachFilterAccount struct {
	ID string `spanner:"Id"`
}

func (reachFilterAccount) Resource() accesstypes.Resource {
	return "CascadeAccounts"
}

func (reachFilterAccount) DeleteTree() *DeleteTree {
	kind := filterKind(withinReach)
	kind.Rows = NewTakenRows(armOwnFilter)

	return accountTree(reachCompanies, kind)
}

// TestPatchSet_deleteTaken_own holds, over the emulator, an account of the library's
// deleted by a patch that is not armed, in a context that carries a caller checked in
// Acme whose grants deny everything, with its filters, which are no tenant's, marked Own:
// the question counts every filter though the caller may list none; confirmed, the
// filters and the account go, with no grant asked and nothing refused for being beyond
// the caller's reach. The same description with the filters marked WithinReach is
// refused in the sentence for rows of no tenant. A filter the kind's rule refuses refuses
// in the rule's sentence, with nothing gone. A delete told to take the library's rows
// alone leaves the filters standing, counts none and sends no statement that names them.
func TestPatchSet_deleteTaken_own(t *testing.T) {
	t.Parallel()

	db := reachDatabase(t, "delete-own",
		spanner.InsertMap("CascadeAccounts", map[string]any{"Id": "dana"}),
		filter("dana-1", "dana"), filter("dana-2", "dana"), filter("dana-3", "dana"),
		spanner.InsertMap("CascadeAccounts", map[string]any{"Id": "within"}),
		filter("within-1", "within"),
		spanner.InsertMap("CascadeAccounts", map[string]any{"Id": "ruled"}),
		filter("ruled-1", "ruled"),
		spanner.InsertMap("CascadeAccounts", map[string]any{"Id": "alone"}),
		filter("alone-1", "alone"),
	)
	acme := acmeCaller(t)
	standing := func(id string) bool {
		return rowsStanding(t, db, "CascadeAccounts", id) == 1
	}

	err := deleteUnarmed[ownAccount](t, db, acme, "dana", false)
	if want := "Delete this account and everything under it: 3 filters. This can't be undone."; !httpio.HasPreconditionRequired(err) || !strings.Contains(err.Error(), want) {
		t.Errorf("the asking delete = %v, want the question %q", err, want)
	}
	if err := deleteUnarmed[ownAccount](t, db, acme, "dana", true); err != nil {
		t.Fatalf("the confirmed delete = %v", err)
	}
	if standing("dana") || rowsStanding(t, db, "CascadeFilters", "dana-1", "dana-2", "dana-3") != 0 {
		t.Error("the confirmed delete left rows, want the account and its filters gone")
	}

	err = deleteUnarmed[reachFilterAccount](t, db, acme, "within", true)
	if want := "This account still has 1 filter that is not part of any company. Only someone who manages accounts for the whole application can delete it."; !httpio.HasConflict(err) || !strings.Contains(err.Error(), want) {
		t.Errorf("the delete of the description that marks the filters WithinReach = %v, want 409 %q", err, want)
	}
	if !standing("within") || rowsStanding(t, db, "CascadeFilters", "within-1") != 1 {
		t.Error("the refused delete deleted rows, want none")
	}

	err = deleteUnarmed[ownAccount](t, db, acme, "ruled", true)
	if want := "This filter is ruled out of a delete."; !httpio.HasBadRequest(err) || !strings.Contains(err.Error(), want) {
		t.Errorf("the delete over a row the rule refuses = %v, want the rule's %q", err, want)
	}
	if !standing("ruled") || rowsStanding(t, db, "CascadeFilters", "ruled-1") != 1 {
		t.Error("the delete the rule refused deleted rows, want none")
	}

	if err := NewSpannerClient(db).ExecuteFunc(t.Context(), func(ctx context.Context, txn ReadWriteTransaction) error {
		record := NewPatchSet(NewMetadata[ownAccount]()).SetPatchType(DeletePatchType).DeleteEverythingUnder().DeleteLibraryRowsAlone()
		record.SetKey("ID", "alone")

		return record.Buffer(WithCaller(ctx, acme), txn, eventsource.ProcessEvent("test"))
	}); err != nil {
		t.Fatalf("the delete told to take the library's rows alone = %v", err)
	}
	if standing("alone") || rowsStanding(t, db, "CascadeFilters", "alone-1") != 1 {
		t.Error("the delete told to take the library's rows alone: want the account gone and its filter standing")
	}
	alone := NewPatchSet(NewMetadata[ownAccount]()).SetPatchType(DeletePatchType).DeleteLibraryRowsAlone()
	run := runTakingFor(t, db, alone.deleteDescription(), map[string]any{"Id": "alone"}, cascadeRows{}, false, 0, acme)
	if run.err != nil {
		t.Fatalf("the delete the record reads = %v", run.err)
	}
	if named := slices.IndexFunc(run.statements, func(sql string) bool { return strings.Contains(sql, "CascadeFilters") }); named >= 0 {
		t.Errorf("the delete told to take the library's rows alone sent %q, want no statement naming the filters", run.statements[named])
	}
}
