package resource

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"cloud.google.com/go/spanner"
	"github.com/go-playground/errors/v5"
	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/eventsource"
	"github.com/impulseframework/impulse/httpio"
)

// cascadeRows is how the tests of a delete that takes rows reach a kind's rows: the
// fields its key is held in, what the kind asks of its rows, and the rows it asked and
// deleted, in order.
type cascadeRows struct {
	// refused answers a row's check by the row's key: the error, and whether it is the
	// row's rule that refuses.
	refused map[string]cascadeRefusal
	// denied is what the caller's grants on the kind answer; nil passes.
	denied error
	// asks is what the kind asks of its rows; nil asks nothing.
	asks  *takenAsks
	asked *[]string
	made  *[]string
	// onMade is called with each row's name as the row is buffered; nil calls nothing.
	onMade func(name string)
}

// cascadeRefusal is what a row's check answers.
type cascadeRefusal struct {
	err    error
	byRule bool
}

func (cascadeRows) columns(DBType) map[string]takenColumn {
	return map[string]takenColumn{
		"Id":        {field: "ID", typ: reflect.TypeFor[string]()},
		"ProjectId": {field: "ProjectID", typ: reflect.TypeFor[string]()},
		"Lane":      {field: "Lane", typ: reflect.TypeFor[*string]()},
	}
}

func (r cascadeRows) row(fields []accesstypes.Field, values []any, caller *Caller) takenRow {
	name := make([]string, 0, len(fields))
	for i, field := range fields {
		name = append(name, fmt.Sprintf("%s=%v", field, values[i]))
	}
	who := "trusted"
	if !caller.IsZero() {
		who = "armed"
	}
	row := &cascadeRow{name: strings.Join(name, ",") + " " + who, asked: r.asked, made: r.made, onMade: r.onMade}
	if refusal, ok := r.refused[fmt.Sprint(values...)]; ok {
		row.refusal = refusal
	}

	return row
}

func (r cascadeRows) kind(*Caller) takenKind {
	return &cascadeKind{denied: r.denied, asks: r.asks}
}

func (cascadeRows) tracked() bool {
	return false
}

// cascadeKind is the delete of a test kind's rows as one.
type cascadeKind struct {
	denied error
	asks   *takenAsks
}

func (k *cascadeKind) checkPermissions(context.Context, DBType) error {
	return k.denied
}

func (k *cascadeKind) takenAsks(DBType) (*takenAsks, error) {
	if k.asks == nil {
		return &takenAsks{}, nil
	}

	return k.asks, nil
}

// cascadeRow is the delete of one row a test's delete takes. Its check answers its
// refusal, and refuses as the grant's condition does where a term the page read of it
// answered false.
type cascadeRow struct {
	name    string
	refusal cascadeRefusal
	asked   *[]string
	made    *[]string
	onMade  func(name string)
}

func (r *cascadeRow) checkTaken(_ context.Context, _ ReadWriteTransaction, _ *takenAsks, answers []spanner.NullBool) (byRule bool, err error) {
	if r.asked != nil {
		*r.asked = append(*r.asked, r.name)
	}
	if r.refusal.err != nil {
		return r.refusal.byRule, r.refusal.err
	}
	for _, answer := range answers {
		if !answer.Valid || !answer.Bool {
			return false, httpio.NewForbiddenMessage("the condition does not hold for " + r.name)
		}
	}

	return false, nil
}

func (r *cascadeRow) bufferTaken(context.Context, ReadWriteTransaction, ...eventsource.EventSource) error {
	*r.made = append(*r.made, r.name)
	if r.onMade != nil {
		r.onMade(r.name)
	}

	return nil
}

// projectTree describes a record whose delete takes three kinds: its tasks, which name
// it and may be under another task, the comments on its tasks, and its labels, which
// name it by its code and not by its key.
func projectTree() *DeleteTree {
	return &DeleteTree{
		Record: "CascadeProjects",
		Words:  DeleteWords{One: "project", Many: "projects"},
		Key:    []string{"Id"},
		Taken: []DeleteKind{
			{
				Resource: "CascadeComments",
				Words:    DeleteWords{One: "comment", Many: "comments"},
				Key:      []string{"Id"},
				Paths: []DeletePath{{
					{Columns: []string{"TaskId"}, Table: "CascadeTasks", References: []string{"Id"}},
					{Columns: []string{"ProjectId"}, Table: "CascadeProjects", References: []string{"Id"}},
				}},
			},
			{
				Resource: "CascadeLabels",
				Words:    DeleteWords{One: "label", Many: "labels"},
				Key:      []string{"Id"},
				Paths:    []DeletePath{{{Columns: []string{"ProjectCode"}, Table: "CascadeProjects", References: []string{"Code"}}}},
			},
			{
				Resource: "CascadeTasks",
				Words:    DeleteWords{One: "task", Many: "tasks"},
				Key:      []string{"Id"},
				Paths:    []DeletePath{{{Columns: []string{"ProjectId"}, Table: "CascadeProjects", References: []string{"Id"}}}},
				Within:   []DeleteLink{{Columns: []string{"ParentTaskId"}, Table: "CascadeTasks", References: []string{"Id"}}},
			},
		},
	}
}

// cascadeFolderTree describes a folder whose delete takes the folders in it, each of which may
// hold folders of its own: the record's own kind, nested under itself.
func cascadeFolderTree() *DeleteTree {
	return &DeleteTree{
		Record: "CascadeFolders", Words: DeleteWords{One: "folder", Many: "folders"}, Key: []string{"Id"},
		Taken: []DeleteKind{{
			Resource: "CascadeFolders", Words: DeleteWords{One: "folder", Many: "folders"}, Key: []string{"Id"},
			Paths: []DeletePath{{{Columns: []string{"ParentId"}, Table: "CascadeFolders", References: []string{"Id"}}}},
		}},
	}
}

// deepSectionsTree describes a project whose delete takes its sections, each of which may
// sit under another section of the same project: a table keyed by several columns that
// nests.
func deepSectionsTree() *DeleteTree {
	return &DeleteTree{
		Record: "CascadeProjects", Words: DeleteWords{One: "project", Many: "projects"}, Key: []string{"Id"},
		Taken: []DeleteKind{{
			Resource: "CascadeSections", Words: DeleteWords{One: "section", Many: "sections"}, Key: []string{"ProjectId", "Id"},
			Paths:  []DeletePath{{{Columns: []string{"ProjectId"}, Table: "CascadeProjects", References: []string{"Id"}}}},
			Within: []DeleteLink{{Columns: []string{"ProjectId", "ParentId"}, Table: "CascadeSections", References: []string{"ProjectId", "Id"}}},
		}},
	}
}

// deepRepliesTree describes a project whose delete takes the replies on its tasks, each
// of which may answer another reply in the same lane: a table that nests by a link to a
// column outside its key.
func deepRepliesTree() *DeleteTree {
	return &DeleteTree{
		Record: "CascadeProjects", Words: DeleteWords{One: "project", Many: "projects"}, Key: []string{"Id"},
		Taken: []DeleteKind{{
			Resource: "CascadeReplies", Words: DeleteWords{One: "reply", Many: "replies"}, Key: []string{"Id"},
			Paths: []DeletePath{{
				{Columns: []string{"TaskId"}, Table: "CascadeTasks", References: []string{"Id"}},
				{Columns: []string{"ProjectId"}, Table: "CascadeProjects", References: []string{"Id"}},
			}},
			Within: []DeleteLink{{Columns: []string{"AnswersId", "Lane"}, Table: "CascadeReplies", References: []string{"Id", "Lane"}}},
		}},
	}
}

// assignedTree is projectTree with the assignments on the project's tasks in place of its
// comments and labels. An assignment is a tenant's by a column of its own and goes on the
// permission the request was let in by (WithinReach), so one in a tenant that permission
// does not reach refuses the project's delete.
func assignedTree() *DeleteTree {
	tree := projectTree()
	tree.Taken = []DeleteKind{
		{
			Resource: "CascadeAssignments", Words: DeleteWords{One: "assignment", Many: "assignments"}, Key: []string{"Id"},
			Paths: tree.Taken[0].Paths, Tenant: &DomainBindingData{Column: "TenantId"}, WithinReach: true,
		},
		tree.Taken[2],
	}

	return tree
}

// threadedTree describes a project whose delete takes its tasks, each of which may be
// under another task, the replies on them, each of which may answer another reply, and
// the reactions to the replies: two tables that nest, one under the other, with a kind
// under the lower.
func threadedTree() *DeleteTree {
	tree := projectTree()
	tree.Taken = []DeleteKind{
		{
			Resource: "CascadeReactions", Words: DeleteWords{One: "reaction", Many: "reactions"}, Key: []string{"Id"},
			Paths: []DeletePath{{
				{Columns: []string{"ReplyId"}, Table: "CascadeReplies", References: []string{"Id"}},
				{Columns: []string{"TaskId"}, Table: "CascadeTasks", References: []string{"Id"}},
				{Columns: []string{"ProjectId"}, Table: "CascadeProjects", References: []string{"Id"}},
			}},
		},
		deepRepliesTree().Taken[0],
		tree.Taken[2],
	}

	return tree
}

// invoicedTree is projectTree with two kinds that refuse the project's delete: an
// invoice, which names a task and may name a second one it was checked against, and a
// timesheet, which names a task.
func invoicedTree() *DeleteTree {
	underTask := func(column string) DeletePath {
		return DeletePath{
			{Columns: []string{column}, Table: "CascadeTasks", References: []string{"Id"}},
			{Columns: []string{"ProjectId"}, Table: "CascadeProjects", References: []string{"Id"}},
		}
	}
	tree := projectTree()
	tree.RefusedBy = []DeleteKind{
		{
			Resource: "CascadeInvoices",
			Words:    DeleteWords{One: "invoice", Many: "invoices"},
			Key:      []string{"Id"},
			Paths:    []DeletePath{underTask("TaskId"), underTask("CheckedTaskId")},
		},
		{
			Resource: "CascadeTimesheets",
			Words:    DeleteWords{One: "timesheet", Many: "timesheets"},
			Key:      []string{"Id"},
			Paths:    []DeletePath{underTask("TaskId")},
		},
	}

	return tree
}

// TestRecordedDelete_refuseRow pins what a kind or a row that may not go answers the
// whole delete with: its rule's own sentence where its rule refuses; where the person
// may not delete it, or may not reach it, a 403 that names the kind if they may list it
// and says only that there are records if they may not; and anything else as the
// failure it is.
func TestRecordedDelete_refuseRow(t *testing.T) {
	t.Parallel()

	tree := projectTree()
	tasks := &tree.Taken[2]

	tests := []struct {
		name        string
		refusal     cascadeRefusal
		caller      *Caller
		wantStatus  int
		wantMessage string
		wantFailure bool
	}{
		{
			name:        "a row its rule refuses answers in the rule's sentence",
			refusal:     cascadeRefusal{byRule: true, err: httpio.NewBadRequestMessage("A task that is being worked on can't be deleted.")},
			wantStatus:  http.StatusBadRequest,
			wantMessage: "A task that is being worked on can't be deleted.",
		},
		{
			name:        "a row the person may not delete",
			refusal:     cascadeRefusal{err: httpio.NewForbiddenMessage("user (u1) does not have (Delete) on CascadeTasks")},
			caller:      whoLists(nil),
			wantStatus:  http.StatusForbidden,
			wantMessage: "This project has tasks that you can't delete, so it can't be deleted.",
		},
		{
			name:        "a row the person may not reach",
			refusal:     cascadeRefusal{err: httpio.NewNotFoundMessage("CascadeTasks t9 not found")},
			caller:      whoLists(nil),
			wantStatus:  http.StatusForbidden,
			wantMessage: "This project has tasks that you can't delete, so it can't be deleted.",
		},
		{
			name:        "a row of a kind the person may not list is not named",
			refusal:     cascadeRefusal{err: httpio.NewForbiddenMessage("user (u1) does not have (Delete) on CascadeTasks")},
			caller:      whoLists(accesstypes.Decisions{"CascadeTasks": accesstypes.Denied()}),
			wantStatus:  http.StatusForbidden,
			wantMessage: "This project has records under it that you can't delete, so it can't be deleted.",
		},
		{
			name:        "a check that fails is a failure, not a refusal",
			refusal:     cascadeRefusal{err: errors.New("the database is away")},
			wantFailure: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			asked := &recordedDelete{tree: tree, key: map[string]any{"Id": "p1"}, caller: tt.caller}
			err := asked.refuseRow(t.Context(), tasks, tt.refusal.byRule, tt.refusal.err)
			if tt.wantFailure {
				if err == nil || httpio.Message(err) != "" {
					t.Fatalf("refuseRow() error = %v, want a failure with no sentence for the person", err)
				}

				return
			}
			if got := statusOf(err); got != tt.wantStatus {
				t.Errorf("refuseRow() status = %d, want %d (%v)", got, tt.wantStatus, err)
			}
			if got := httpio.Message(err); got != tt.wantMessage {
				t.Errorf("refuseRow() message = %q, want %q", got, tt.wantMessage)
			}
		})
	}
}

// statusOf is the status a refusal answers with, 0 for an error that is no refusal.
func statusOf(err error) int {
	for status, has := range map[int]func(error) bool{
		http.StatusBadRequest:           httpio.HasBadRequest,
		http.StatusForbidden:            httpio.HasForbidden,
		http.StatusConflict:             httpio.HasConflict,
		http.StatusPreconditionRequired: httpio.HasPreconditionRequired,
	} {
		if has(err) {
			return status
		}
	}

	return 0
}

// TestRecordedDelete_question pins what a person is asked before a delete takes the
// rows under a record: the record's kind, then each kind counted with its rows at every
// level, the kind nearest the record first; a kind the person may not list is not counted for them, and
// the sentence then says there are records they can't see; with no kind they may list it
// only asks. The kinds code handed the delete follow the description's, each told to
// whoever asks. A trusted kind is counted for a person who may not list it, and an armed
// kind beside it is not.
func TestRecordedDelete_question(t *testing.T) {
	t.Parallel()

	tree := projectTree()
	levels := &takenLevels{deepest: 1, rows: map[*DeleteKind][]int64{&tree.Taken[2]: {1, 2}, &tree.Taken[0]: {1, 0}, &tree.Taken[1]: {0}}}
	trusted := projectTree()
	trusted.Taken[2].Trusted = true
	trustedLevels := &takenLevels{deepest: 1, rows: map[*DeleteKind][]int64{&trusted.Taken[2]: {1, 2}, &trusted.Taken[0]: {1, 0}, &trusted.Taken[1]: {0}}}
	handed := []kindRows{
		{kind: &DeleteKind{Words: DeleteWords{One: "role", Many: "roles"}, Trusted: true}, rows: 5},
		{kind: &DeleteKind{Words: DeleteWords{One: "invitation", Many: "invitations"}, Trusted: true}, rows: 1},
	}
	listsNothing := whoLists(accesstypes.Decisions{"CascadeComments": accesstypes.Denied(), "CascadeTasks": accesstypes.Denied()})

	tests := []struct {
		name   string
		tree   *DeleteTree
		levels *takenLevels
		handed []kindRows
		caller *Caller
		want   string
	}{
		{
			name: "a trusted call is told every kind",
			want: "Delete this project and everything under it: 3 tasks, 1 comment. This can't be undone.",
		},
		{
			name:   "a person who may list every kind",
			caller: whoLists(nil),
			want:   "Delete this project and everything under it: 3 tasks, 1 comment. This can't be undone.",
		},
		{
			name:   "a kind the person may not list is not counted for them",
			caller: whoLists(accesstypes.Decisions{"CascadeComments": accesstypes.Denied()}),
			want:   "Delete this project and everything under it: 3 tasks, and records you can't see. This can't be undone.",
		},
		{
			name:   "a person who may list none of the kinds is only asked",
			caller: listsNothing,
			want:   "Delete this project and everything under it? This can't be undone.",
		},
		{
			name:   "the kinds code handed the delete follow the description's",
			handed: handed,
			caller: whoLists(nil),
			want:   "Delete this project and everything under it: 3 tasks, 1 comment, 5 roles, 1 invitation. This can't be undone.",
		},
		{
			name:   "the kinds code handed the delete are told to a person who may list none of the description's",
			handed: handed,
			caller: listsNothing,
			want:   "Delete this project and everything under it: 5 roles, 1 invitation, and records you can't see. This can't be undone.",
		},
		{
			name: "a trusted kind is counted for a person who may not list it, and an armed kind beside it is not", tree: trusted, levels: trustedLevels,
			caller: listsNothing,
			want:   "Delete this project and everything under it: 3 tasks, and records you can't see. This can't be undone.",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tree, levels := tree, levels
			if tt.tree != nil {
				tree, levels = tt.tree, tt.levels
			}
			asked := &recordedDelete{tree: tree, key: map[string]any{"Id": "p1"}, caller: tt.caller}
			got, err := asked.question(t.Context(), levels, tt.handed)
			if err != nil {
				t.Fatalf("question() error = %v", err)
			}
			if got != tt.want {
				t.Errorf("question() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestDecoder_readsWhatARemoveSays pins a remove operation's value: "everythingUnder":
// true makes the delete one that goes on the token beside it (DeleteWithToken), and never
// one code told to take the rows (DeleteEverythingUnder); a token beside a value that does
// not say everythingUnder is not looked at; a remove that says nothing of it takes the
// record's row alone; and a value that is not an object, or says it with anything but
// true or false, is a 400.
func TestDecoder_readsWhatARemoveSays(t *testing.T) {
	t.Parallel()

	rSet, err := NewSet[tenancyResource, tenancyCreateRequest](accesstypes.Create, accesstypes.Update, accesstypes.Delete)
	if err != nil {
		t.Fatalf("NewSet() error = %v", err)
	}
	decoder, err := NewDecoder[tenancyResource, tenancyCreateRequest](rSet)
	if err != nil {
		t.Fatalf("NewDecoder() error = %v", err)
	}

	tests := []struct {
		name      string
		value     string
		wantToken string
		wantBad   bool
	}{
		{name: "a remove that says so, with its token", value: `{"everythingUnder":true,"token":"t-1"}`, wantToken: "t-1"},
		{name: "a remove that says so, with no token", value: `{"everythingUnder":true}`},
		{name: "a token with no everythingUnder", value: `{"token":"t-1"}`},
		{name: "a token that is not text", value: `{"everythingUnder":true,"token":7}`, wantBad: true},
		{name: "a remove that says no", value: `{"everythingUnder":false}`},
		{name: "a remove with the value an operation without one is given", value: `{}`},
		{name: "a remove with no value at all"},
		{name: "a remove whose value says something else", value: `{"name":"dock four"}`},
		{name: "a remove that says it with a word", value: `{"everythingUnder":"yes"}`, wantBad: true},
		{name: "a remove whose value is a list", value: `[true]`, wantBad: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			for name, decode := range map[string]func(oper *Operation) (*PatchSet[tenancyResource], error){
				"DecodeOperation": func(oper *Operation) (*PatchSet[tenancyResource], error) {
					return decoder.DecodeOperation(oper, renderStubPermissions{}, accesstypes.GlobalScope())
				},
				"DecodeOperationWithoutPermissions": decoder.DecodeOperationWithoutPermissions,
			} {
				oper := &Operation{Type: OperationDelete, Req: &http.Request{Body: io.NopCloser(strings.NewReader(tt.value))}}
				patchSet, err := decode(oper)
				if tt.wantBad {
					if err == nil || !httpio.HasBadRequest(err) {
						t.Fatalf("%s() error = %v, want a 400", name, err)
					}

					continue
				}
				if err != nil {
					t.Fatalf("%s() error = %v", name, err)
				}
				if patchSet.everythingUnder || patchSet.deleteToken != tt.wantToken {
					t.Errorf("%s(): the delete is code's word = %v, on the token %q, want false and %q", name, patchSet.everythingUnder, patchSet.deleteToken, tt.wantToken)
				}
			}
		})
	}
}

// Test_takenQuery pins a kind's path statement as Spanner takes it: the keys of the
// kind's rows, read under their table's name, one SELECT for each of the kind's ways at
// the level, each written from the record's key, or the page's keys, down to the kind; a
// kind three steps under the record starts from the table under the record, held to the
// record's key; above level 0 the rows the record's key reaches by a declared way are left
// to level 0, and below the deepest level the next level's rows are taken out (EXCEPT
// DISTINCT); a page reads each row's key and the answers asked of it, in key order, after
// the rows of the pages before it; a read of whether there is a row joins its ways by
// UNION ALL and stops at the first; and the count by tenant reads each row's tenant. A
// page's keys are bound as rows, for a key of one column too.
func Test_takenQuery(t *testing.T) {
	t.Parallel()

	tree := projectTree()
	replies := DeleteKind{
		Resource: "CascadeReplies",
		Words:    DeleteWords{One: "reply", Many: "replies"},
		Key:      []string{"Id"},
		Paths: []DeletePath{{
			{Columns: []string{"CommentId"}, Table: "CascadeComments", References: []string{"Id"}},
			{Columns: []string{"TaskId"}, Table: "CascadeTasks", References: []string{"Id"}},
			{Columns: []string{"ProjectId"}, Table: "CascadeProjects", References: []string{"Id"}},
		}},
	}
	query := &takenQuery{tree: tree, key: map[string]any{"Id": "p1"}}

	// With the deepest level 0, a level leaves nothing out.
	statement, ok := query.count(&replies, 0, 0)
	if !ok {
		t.Fatal("count() of the replies wrote no statement")
	}
	if want := "SELECT COUNT(*) FROM (SELECT `CascadeReplies`.`Id` AS k1 FROM `CascadeTasks` AS w0_2 JOIN `CascadeComments` AS w0_1 ON w0_1.`TaskId` = w0_2.`Id` " +
		"JOIN `CascadeReplies` ON `CascadeReplies`.`CommentId` = w0_1.`Id` WHERE w0_2.`ProjectId` = @d1) AS u"; statement.SQL != want {
		t.Errorf("count() of the replies =\n%s\nwant\n%s", statement.SQL, want)
	}
	if diff := cmp.Diff([]any{"p1"}, statement.Args); diff != "" {
		t.Errorf("count() of the replies names values other than the record's key (-want +got):\n%s", diff)
	}

	// With the deepest level 2, a level below it leaves out what the next level finds, and
	// level 1 compares nothing of the task's own project.
	tasks, labels := &tree.Taken[2], &tree.Taken[1]
	asks := &takenAsks{groups: [][]accesstypes.Resource{{"CascadeTasks"}}, terms: []string{"(CascadeTasks.Title != @_c1)"}, params: map[string]any{"_c1": "secret"}}
	page, ok := query.page(tasks, 1, 2, asks, takenPageRows, takenPageRows)
	if !ok {
		t.Fatal("page() of the tasks at level 1 wrote no read")
	}
	if want := "SELECT u.k1, u.a1 FROM ((SELECT `CascadeTasks`.`Id` AS k1, (CascadeTasks.Title != @_c1) AS a1 FROM `CascadeTasks` AS w0_1 " +
		"JOIN `CascadeTasks` ON `CascadeTasks`.`ParentTaskId` = w0_1.`Id` WHERE w0_1.`ProjectId` = @d1) " +
		"EXCEPT DISTINCT (SELECT `CascadeTasks`.`Id` AS k1, (CascadeTasks.Title != @_c1) AS a1 FROM `CascadeTasks` AS w1_2 " +
		"JOIN `CascadeTasks` AS w1_1 ON w1_1.`ParentTaskId` = w1_2.`Id` JOIN `CascadeTasks` ON `CascadeTasks`.`ParentTaskId` = w1_1.`Id` " +
		"WHERE w1_2.`ProjectId` = @d2)) AS u ORDER BY u.k1 LIMIT 1000 OFFSET 1000"; page.SQL != want {
		t.Errorf("page() of the tasks at level 1 =\n%s\nwant\n%s", page.SQL, want)
	}
	if diff := cmp.Diff(map[string]any{"_c1": "secret", "d1": "p1", "d2": "p1"}, page.spannerStatement().Params); diff != "" {
		t.Errorf("page() of the tasks at level 1 values (-want +got):\n%s", diff)
	}
	if page, ok := query.page(tasks, 2, 2, nil, takenPageRows, 0); !ok || strings.Contains(page.SQL, "EXCEPT") {
		t.Errorf("page() of the tasks at the deepest level = %q (written %t), want a read that leaves nothing out", page.SQL, ok)
	}
	statement, ok = query.count(tasks, 0, 2)
	if !ok {
		t.Fatal("count() of the tasks at level 0 wrote no statement")
	}
	if want := "SELECT COUNT(*) FROM ((SELECT `CascadeTasks`.`Id` AS k1 FROM `CascadeTasks` WHERE `CascadeTasks`.`ProjectId` = @d1) " +
		"EXCEPT DISTINCT (SELECT `CascadeTasks`.`Id` AS k1 FROM `CascadeTasks` AS w1_1 JOIN `CascadeTasks` ON `CascadeTasks`.`ParentTaskId` = w1_1.`Id` " +
		"WHERE w1_1.`ProjectId` = @d2)) AS u"; statement.SQL != want {
		t.Errorf("count() of the tasks at level 0 =\n%s\nwant\n%s", statement.SQL, want)
	}
	if statement, ok := query.count(tasks, 0, 0); !ok || strings.Contains(statement.SQL, "EXCEPT") {
		t.Errorf("count() of the tasks at level 0 with the deepest level 0 = %q (written %t), want a count that leaves nothing out", statement.SQL, ok)
	}
	for _, deepest := range []int{0, 2} {
		if statement, ok := query.count(labels, 0, deepest); !ok || strings.Contains(statement.SQL, "EXCEPT") {
			t.Errorf("count() of the labels at level 0 with the deepest level %d = %q (written %t), want a count that leaves nothing out", deepest, statement.SQL, ok)
		}
	}
	if _, ok := query.count(labels, 1, 2); ok {
		t.Error("count() of the labels at level 1 wrote a statement, want none: no way of theirs has a place for a link to a row of the same table")
	}

	// A read of whether there is a row joins the ways by UNION ALL, and stops at the first.
	invoices := DeleteKind{
		Resource: "CascadeInvoices", Words: DeleteWords{One: "invoice", Many: "invoices"}, Key: []string{"Id"},
		Paths: []DeletePath{
			{{Columns: []string{"TaskId"}, Table: "CascadeTasks", References: []string{"Id"}}, {Columns: []string{"ProjectId"}, Table: "CascadeProjects", References: []string{"Id"}}},
			{{Columns: []string{"CheckedTaskId"}, Table: "CascadeTasks", References: []string{"Id"}}, {Columns: []string{"ProjectId"}, Table: "CascadeProjects", References: []string{"Id"}}},
		},
	}
	statement, ok = query.exists(&invoices, 0, 0)
	if !ok {
		t.Fatal("exists() of the invoices wrote no read")
	}
	if want := "SELECT COUNT(*) FROM (SELECT 1 FROM (SELECT `CascadeInvoices`.`Id` AS k1 FROM `CascadeTasks` AS w0_1 " +
		"JOIN `CascadeInvoices` ON `CascadeInvoices`.`TaskId` = w0_1.`Id` WHERE w0_1.`ProjectId` = @d1 " +
		"UNION ALL SELECT `CascadeInvoices`.`Id` AS k1 FROM `CascadeTasks` AS w1_1 " +
		"JOIN `CascadeInvoices` ON `CascadeInvoices`.`CheckedTaskId` = w1_1.`Id` WHERE w1_1.`ProjectId` = @d2) AS u LIMIT 1)"; statement.SQL != want {
		t.Errorf("exists() of the invoices =\n%s\nwant\n%s", statement.SQL, want)
	}

	// The count by tenant reads each row's tenant as text beside its key.
	bySector := &DomainBindingData{Column: "SectorId"}
	calls := &DeleteTree{Record: "Calls", Key: []string{"Id"}}
	relays := DeleteKind{
		Resource: "Relays", Words: DeleteWords{One: "relay", Many: "relays"}, Key: []string{"Id"}, Tenant: bySector,
		Paths: []DeletePath{{{Columns: []string{"CaseNumber"}, Table: "Calls", References: []string{"CaseNumber"}}}},
	}
	statement, ok = (&takenQuery{tree: calls, key: map[string]any{"Id": "c1"}}).byTenant(&relays, 0, 0)
	if !ok {
		t.Fatal("byTenant() of the relays wrote no statement")
	}
	if want := "SELECT u.tenant, COUNT(*) FROM (SELECT `Relays`.`Id` AS k1, CAST(`Relays`.`SectorId` AS STRING) AS tenant " +
		"FROM `Calls` AS w0_r JOIN `Relays` ON `Relays`.`CaseNumber` = w0_r.`CaseNumber` WHERE w0_r.`Id` = @d1) AS u GROUP BY u.tenant"; statement.SQL != want {
		t.Errorf("byTenant() of the relays =\n%s\nwant\n%s", statement.SQL, want)
	}

	// Under the tenant record, a kind nested under itself is read at level 0 by its way to
	// its tenant alone, with no tenant's condition, and what level 1 finds is left out as
	// before; at level 1 both ways are written, each with the tenant's condition.
	sectors := &DeleteTree{Record: "Sectors", Key: []string{"Id"}, Tenant: &DomainBindingData{Column: "Id"}}
	nested := DeleteKind{
		Resource: "Relays", Words: DeleteWords{One: "relay", Many: "relays"}, Key: []string{"Id"}, Tenant: bySector,
		Paths: []DeletePath{
			{
				{Columns: []string{"SectorId", "CaseNumber"}, Table: "Calls", References: []string{"SectorId", "CaseNumber"}},
				{Columns: []string{"SectorId"}, Table: "Sectors", References: []string{"Id"}},
			},
			{{Columns: []string{"SectorId"}, Table: "Sectors", References: []string{"Id"}}},
		},
		Within: []DeleteLink{{Columns: []string{"AnswersRelayId", "SectorId"}, Table: "Relays", References: []string{"Id", "SectorId"}}},
	}
	sectors.Taken = []DeleteKind{nested}
	inSector := &takenQuery{tree: sectors, key: map[string]any{"Id": "anvil"}}
	statement, ok = inSector.count(&sectors.Taken[0], 0, 1)
	if !ok {
		t.Fatal("count() of the relays at level 0 under the tenant record wrote no statement")
	}
	if want := "SELECT COUNT(*) FROM ((SELECT `Relays`.`Id` AS k1 FROM `Relays` WHERE `Relays`.`SectorId` = @d1) " +
		"EXCEPT DISTINCT (SELECT `Relays`.`Id` AS k1 FROM `Calls` AS w1_2 JOIN `Relays` AS w1_1 ON w1_1.`SectorId` = w1_2.`SectorId` AND w1_1.`CaseNumber` = w1_2.`CaseNumber` " +
		"JOIN `Relays` ON `Relays`.`AnswersRelayId` = w1_1.`Id` AND `Relays`.`SectorId` = w1_1.`SectorId` WHERE w1_2.`SectorId` = @d2 " +
		"UNION ALL SELECT `Relays`.`Id` AS k1 FROM `Relays` AS w2_1 JOIN `Relays` ON `Relays`.`AnswersRelayId` = w2_1.`Id` AND `Relays`.`SectorId` = w2_1.`SectorId` " +
		"WHERE w2_1.`SectorId` = @d3)) AS u"; statement.SQL != want {
		t.Errorf("count() of the relays at level 0 under the tenant record =\n%s\nwant\n%s", statement.SQL, want)
	}
	if diff := cmp.Diff([]any{"anvil", "anvil", "anvil"}, statement.Args); diff != "" {
		t.Errorf("count() of the relays at level 0 under the tenant record values (-want +got):\n%s", diff)
	}
	statement, ok = inSector.count(&sectors.Taken[0], 1, 1)
	if !ok {
		t.Fatal("count() of the relays at level 1 under the tenant record wrote no statement")
	}
	if want := "SELECT COUNT(*) FROM (SELECT `Relays`.`Id` AS k1 FROM `Calls` AS w0_2 JOIN `Relays` AS w0_1 ON w0_1.`SectorId` = w0_2.`SectorId` AND w0_1.`CaseNumber` = w0_2.`CaseNumber` " +
		"JOIN `Relays` ON `Relays`.`AnswersRelayId` = w0_1.`Id` AND `Relays`.`SectorId` = w0_1.`SectorId` WHERE w0_2.`SectorId` = @d1 AND `Relays`.`SectorId` = @d2 " +
		"UNION DISTINCT SELECT `Relays`.`Id` AS k1 FROM `Relays` AS w1_1 JOIN `Relays` ON `Relays`.`AnswersRelayId` = w1_1.`Id` AND `Relays`.`SectorId` = w1_1.`SectorId` " +
		"WHERE w1_1.`SectorId` = @d3 AND `Relays`.`SectorId` = @d4) AS u"; statement.SQL != want {
		t.Errorf("count() of the relays at level 1 under the tenant record =\n%s\nwant\n%s", statement.SQL, want)
	}

	// A page's statements start from the page's keys, bound once by name as rows, and join
	// the first step of each way to them: a key of one column too.
	ids := []struct{ C1 string }{{"t1"}, {"t2"}}
	underTasks := &takenQuery{tree: tree, key: map[string]any{"Id": "p1"}, under: &takenUnder{table: "CascadeTasks", key: []string{"Id"}, ids: ids}}
	statement, ok = underTasks.count(tasks, 0, 1)
	if !ok {
		t.Fatal("count() of the tasks under a page of tasks wrote no statement")
	}
	if want := "SELECT COUNT(*) FROM ((SELECT `CascadeTasks`.`Id` AS k1 FROM UNNEST(@ids) AS pg JOIN `CascadeTasks` ON `CascadeTasks`.`ParentTaskId` = pg.C1) " +
		"EXCEPT DISTINCT (SELECT `CascadeTasks`.`Id` AS k1 FROM UNNEST(@ids) AS pg JOIN `CascadeTasks` AS w1_1 ON w1_1.`ParentTaskId` = pg.C1 " +
		"JOIN `CascadeTasks` ON `CascadeTasks`.`ParentTaskId` = w1_1.`Id`)) AS u"; statement.SQL != want {
		t.Errorf("count() of the tasks under a page of tasks =\n%s\nwant\n%s", statement.SQL, want)
	}
	if diff := cmp.Diff(map[string]any{"ids": ids}, statement.spannerStatement().Params); diff != "" {
		t.Errorf("count() of the tasks under a page of tasks values (-want +got):\n%s", diff)
	}
	comments := &tree.Taken[0]
	statement, ok = underTasks.count(comments, 0, 0)
	if !ok {
		t.Fatal("count() of the comments under a page of tasks wrote no statement")
	}
	if want := "SELECT COUNT(*) FROM (SELECT `CascadeComments`.`Id` AS k1 FROM UNNEST(@ids) AS pg JOIN `CascadeComments` ON `CascadeComments`.`TaskId` = pg.C1) AS u"; statement.SQL != want {
		t.Errorf("count() of the comments under a page of tasks =\n%s\nwant\n%s", statement.SQL, want)
	}
	page, ok = underTasks.page(tasks, 1, 1, asks, takenPageRows, 0)
	if !ok {
		t.Fatal("page() of the tasks under a page of tasks wrote no read")
	}
	if want := "SELECT u.k1, u.a1 FROM (SELECT `CascadeTasks`.`Id` AS k1, (CascadeTasks.Title != @_c1) AS a1 FROM UNNEST(@ids) AS pg " +
		"JOIN `CascadeTasks` AS w0_1 ON w0_1.`ParentTaskId` = pg.C1 JOIN `CascadeTasks` ON `CascadeTasks`.`ParentTaskId` = w0_1.`Id`) AS u " +
		"ORDER BY u.k1 LIMIT 1000"; page.SQL != want {
		t.Errorf("page() of the tasks under a page of tasks =\n%s\nwant\n%s", page.SQL, want)
	}
	if diff := cmp.Diff(map[string]any{"_c1": "secret", "ids": ids}, page.spannerStatement().Params); diff != "" {
		t.Errorf("page() of the tasks under a page of tasks values (-want +got):\n%s", diff)
	}
	// Under a crossed page, a comment counts only with a link of the tasks between it and
	// the page: the comments on the page's own tasks were counted where the page was read.
	crossed := &takenQuery{tree: tree, key: map[string]any{"Id": "p1"}, under: &takenUnder{table: "CascadeTasks", key: []string{"Id"}, ids: ids, crossed: true}}
	if statement, ok := crossed.count(comments, 0, 1); ok {
		t.Errorf("count() of the comments at level 0 under a crossed page = %q, want none", statement.SQL)
	}
	statement, ok = crossed.count(comments, 1, 1)
	if !ok {
		t.Fatal("count() of the comments at level 1 under a crossed page wrote no statement")
	}
	if want := "SELECT COUNT(*) FROM (SELECT `CascadeComments`.`Id` AS k1 FROM UNNEST(@ids) AS pg JOIN `CascadeTasks` AS w0_1 ON w0_1.`ParentTaskId` = pg.C1 " +
		"JOIN `CascadeComments` ON `CascadeComments`.`TaskId` = w0_1.`Id`) AS u"; statement.SQL != want {
		t.Errorf("count() of the comments at level 1 under a crossed page =\n%s\nwant\n%s", statement.SQL, want)
	}
	// Where a page's terms name a value ids, the page's keys take another name.
	named := &takenAsks{terms: []string{"(CascadeTasks.Title != @ids)"}, params: map[string]any{"ids": "secret"}}
	page, ok = underTasks.page(tasks, 0, 0, named, takenPageRows, 0)
	if !ok {
		t.Fatal("page() of the tasks with a term that names ids wrote no read")
	}
	if want := "SELECT u.k1, u.a1 FROM (SELECT `CascadeTasks`.`Id` AS k1, (CascadeTasks.Title != @ids) AS a1 FROM UNNEST(@ids2) AS pg " +
		"JOIN `CascadeTasks` ON `CascadeTasks`.`ParentTaskId` = pg.C1) AS u ORDER BY u.k1 LIMIT 1000"; page.SQL != want {
		t.Errorf("page() of the tasks with a term that names ids =\n%s\nwant\n%s", page.SQL, want)
	}
	if diff := cmp.Diff(map[string]any{"ids": "secret", "ids2": ids}, page.spannerStatement().Params); diff != "" {
		t.Errorf("page() of the tasks with a term that names ids values (-want +got):\n%s", diff)
	}

	// A key of several columns: the step's columns, in the key's order, each joined to the
	// field of the page's keys that holds it.
	sections := deepSectionsTree()
	keys := []struct{ C1, C2 string }{{"p1", "s1"}}
	underSections := &takenQuery{tree: sections, key: map[string]any{"Id": "p1"}, under: &takenUnder{table: "CascadeSections", key: []string{"ProjectId", "Id"}, ids: keys}}
	statement, ok = underSections.count(&sections.Taken[0], 0, 0)
	if !ok {
		t.Fatal("count() of the sections under a page of sections wrote no statement")
	}
	if want := "SELECT COUNT(*) FROM (SELECT `CascadeSections`.`ProjectId` AS k1, `CascadeSections`.`Id` AS k2 FROM UNNEST(@ids) AS pg " +
		"JOIN `CascadeSections` ON `CascadeSections`.`ProjectId` = pg.C1 AND `CascadeSections`.`ParentId` = pg.C2) AS u"; statement.SQL != want {
		t.Errorf("count() of the sections under a page of sections =\n%s\nwant\n%s", statement.SQL, want)
	}
	if diff := cmp.Diff(map[string]any{"ids": keys}, statement.spannerStatement().Params); diff != "" {
		t.Errorf("count() of the sections under a page of sections values (-want +got):\n%s", diff)
	}
	// A link that references part of the page's key is joined straight to the field that
	// holds it.
	noted := deepSectionsTree()
	noted.Taken = append(noted.Taken, DeleteKind{
		Resource: "CascadeNotes", Words: DeleteWords{One: "note", Many: "notes"}, Key: []string{"Id"},
		Paths: []DeletePath{{
			{Columns: []string{"SectionId"}, Table: "CascadeSections", References: []string{"Id"}},
			{Columns: []string{"ProjectId"}, Table: "CascadeProjects", References: []string{"Id"}},
		}},
	})
	underNoted := &takenQuery{tree: noted, key: map[string]any{"Id": "p1"}, under: &takenUnder{table: "CascadeSections", key: []string{"ProjectId", "Id"}, ids: keys}}
	statement, ok = underNoted.count(&noted.Taken[1], 0, 0)
	if !ok {
		t.Fatal("count() of the notes under a page of sections wrote no statement")
	}
	if want := "SELECT COUNT(*) FROM (SELECT `CascadeNotes`.`Id` AS k1 FROM UNNEST(@ids) AS pg JOIN `CascadeNotes` ON `CascadeNotes`.`SectionId` = pg.C2) AS u"; statement.SQL != want {
		t.Errorf("count() of the notes under a page of sections =\n%s\nwant\n%s", statement.SQL, want)
	}

	// A link to a column outside the key, on a page that carries nothing: the page's own
	// row is read by the page's keys, and the step joined from there.
	answers := deepRepliesTree()
	underReplies := &takenQuery{tree: answers, key: map[string]any{"Id": "p1"}, under: &takenUnder{table: "CascadeReplies", key: []string{"Id"}, ids: []struct{ C1 string }{{"r1"}}}}
	page, ok = underReplies.page(&answers.Taken[0], 0, 0, nil, takenPageRows, 0)
	if !ok {
		t.Fatal("page() of the replies under a page of replies that carries nothing wrote no read")
	}
	if want := "SELECT u.k1 FROM (SELECT `CascadeReplies`.`Id` AS k1 FROM UNNEST(@ids) AS pg JOIN `CascadeReplies` AS w0_r ON w0_r.`Id` = pg.C1 " +
		"JOIN `CascadeReplies` ON `CascadeReplies`.`AnswersId` = w0_r.`Id` AND `CascadeReplies`.`Lane` = w0_r.`Lane`) AS u ORDER BY u.k1 LIMIT 1000"; page.SQL != want {
		t.Errorf("page() of the replies under a page of replies that carries nothing =\n%s\nwant\n%s", page.SQL, want)
	}
	// The same link on a page that carries the column: joined straight to the page's
	// fields, in their order.
	carrying := &takenQuery{tree: answers, key: map[string]any{"Id": "p1"}, under: &takenUnder{
		table: "CascadeReplies", key: []string{"Id"}, carried: []string{"Lane"}, ids: []struct{ C1, C2 string }{{"r1", "open"}},
	}}
	page, ok = carrying.page(&answers.Taken[0], 0, 0, nil, takenPageRows, 0)
	if !ok {
		t.Fatal("page() of the replies under a page of replies that carries their lane wrote no read")
	}
	if want := "SELECT u.k1 FROM (SELECT `CascadeReplies`.`Id` AS k1 FROM UNNEST(@ids) AS pg " +
		"JOIN `CascadeReplies` ON `CascadeReplies`.`AnswersId` = pg.C1 AND `CascadeReplies`.`Lane` = pg.C2) AS u ORDER BY u.k1 LIMIT 1000"; page.SQL != want {
		t.Errorf("page() of the replies under a page of replies that carries their lane =\n%s\nwant\n%s", page.SQL, want)
	}
	// A frontier's read takes, after each row's key, the columns its page carries; with
	// none carried it is the page read with no terms.
	fromRecord := &takenQuery{tree: answers, key: map[string]any{"Id": "p1"}}
	page, ok = fromRecord.frontierPage(&answers.Taken[0], 0, 0, []string{"Lane"}, takenPageRows, 0)
	if !ok {
		t.Fatal("frontierPage() of the replies wrote no read")
	}
	if want := "SELECT u.k1, u.r1 FROM (SELECT `CascadeReplies`.`Id` AS k1, `CascadeReplies`.`Lane` AS r1 FROM `CascadeTasks` AS w0_1 " +
		"JOIN `CascadeReplies` ON `CascadeReplies`.`TaskId` = w0_1.`Id` WHERE w0_1.`ProjectId` = @d1) AS u ORDER BY u.k1 LIMIT 1000"; page.SQL != want {
		t.Errorf("frontierPage() of the replies =\n%s\nwant\n%s", page.SQL, want)
	}
	plain, _ := query.page(tasks, 1, 2, nil, takenPageRows, takenPageRows)
	if frontier, ok := query.frontierPage(tasks, 1, 2, nil, takenPageRows, takenPageRows); !ok || frontier.SQL != plain.SQL {
		t.Errorf("frontierPage() of the tasks carrying nothing = %q (written %t), want page()'s %q", frontier.SQL, ok, plain.SQL)
	}
}

// Test_pageKeys holds a page's keys as a statement binds them: rows, each with a field for
// each key column in key order (C1, C2 and on), for a key of one column too.
func Test_pageKeys(t *testing.T) {
	t.Parallel()

	one, _, err := pageKeys([]takenPageRow{{key: []any{"t1"}}, {key: []any{"t2"}}})
	if err != nil {
		t.Fatalf("pageKeys() of a key of one column error = %v", err)
	}
	if diff := cmp.Diff([]struct {
		C1 string `spanner:"C1"`
	}{{"t1"}, {"t2"}}, one); diff != "" {
		t.Errorf("pageKeys() of a key of one column (-want +got):\n%s", diff)
	}
	two, _, err := pageKeys([]takenPageRow{{key: []any{"p1", int64(1)}}, {key: []any{"p1", int64(2)}}})
	if err != nil {
		t.Fatalf("pageKeys() of a key of two columns error = %v", err)
	}
	if diff := cmp.Diff([]struct {
		C1 string `spanner:"C1"`
		C2 int64  `spanner:"C2"`
	}{{"p1", 1}, {"p1", 2}}, two); diff != "" {
		t.Errorf("pageKeys() of a key of two columns (-want +got):\n%s", diff)
	}

	// A row's carried values follow its key; a pointer is bound as what it points to.
	open, closed := "open", "closed"
	carried, carries, err := pageKeys([]takenPageRow{{key: []any{"r1"}, carried: []any{&open}}, {key: []any{"r2"}, carried: []any{&closed}}})
	if err != nil {
		t.Fatalf("pageKeys() of a page that carries a column error = %v", err)
	}
	if !carries {
		t.Error("pageKeys() of a page every row of which holds its carried value carries nothing, want its column carried")
	}
	if diff := cmp.Diff([]struct {
		C1 string `spanner:"C1"`
		C2 string `spanner:"C2"`
	}{{"r1", "open"}, {"r2", "closed"}}, carried); diff != "" {
		t.Errorf("pageKeys() of a page that carries a column (-want +got):\n%s", diff)
	}

	// A page one of whose rows has no value in a carried column carries nothing.
	for _, empty := range []struct {
		name  string
		value any
	}{
		{name: "a nil pointer", value: (*string)(nil)},
		{name: "a null", value: spanner.NullString{}},
		{name: "a value whose encoder answers nil", value: nilEncoder{}},
	} {
		keys, carries, err := pageKeys([]takenPageRow{{key: []any{"r1"}, carried: []any{&open}}, {key: []any{"r2"}, carried: []any{empty.value}}})
		if err != nil {
			t.Fatalf("pageKeys() of a page with %s error = %v", empty.name, err)
		}
		if carries {
			t.Errorf("pageKeys() of a page with %s carries its column, want nothing carried", empty.name)
		}
		if diff := cmp.Diff([]struct {
			C1 string `spanner:"C1"`
		}{{"r1"}, {"r2"}}, keys); diff != "" {
			t.Errorf("pageKeys() of a page with %s (-want +got):\n%s", empty.name, diff)
		}
	}
}

// nilEncoder is a value whose encoder answers nil, as an empty value of a type of the
// application's own may.
type nilEncoder struct{}

func (nilEncoder) EncodeSpanner() (any, error) {
	return nil, nil
}

// TestDeleteRemoveSize holds the most mutations one remove takes to Spanner's limit of a
// commit less one in a hundred: the margin kept for a write the count missed.
func TestDeleteRemoveSize(t *testing.T) {
	t.Parallel()

	if DeleteRemoveSize != 79_200 {
		t.Errorf("DeleteRemoveSize = %d, want 79200", DeleteRemoveSize)
	}
	if margin := DeleteMutationLimit - DeleteRemoveSize; margin != DeleteMutationLimit/100 {
		t.Errorf("DeleteMutationLimit - DeleteRemoveSize = %d, want a hundredth of DeleteMutationLimit, %d", margin, DeleteMutationLimit/100)
	}
}

// TestPatchSet_removeSize holds the one place a remove's size is worked out: the size a test
// set, used as set, or DeleteRemoveSize where none was set, less the token's write where
// the delete goes on a token, and less the room the delete was told to leave
// (DeleteLeaving), none where that is below one.
func TestPatchSet_removeSize(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		size    int
		onToken bool
		room    int
		want    int
	}{
		{name: "no size set, no token", size: 0, onToken: false, want: DeleteRemoveSize},
		{name: "no size set, on a token", size: 0, onToken: true, want: DeleteRemoveSize - tokenWriteMutations},
		{name: "a size set, no token", size: 50, onToken: false, want: 50},
		{name: "a size set, on a token", size: 50, onToken: true, want: 50 - tokenWriteMutations},
		{name: "no size set, no token, room left", size: 0, onToken: false, room: 12, want: DeleteRemoveSize - 12},
		{name: "no size set, on a token, room left", size: 0, onToken: true, room: 12, want: DeleteRemoveSize - tokenWriteMutations - 12},
		{name: "a size set, on a token, room left", size: 50, onToken: true, room: 12, want: 50 - tokenWriteMutations - 12},
		{name: "a room below one leaves nothing", size: 0, onToken: false, room: -3, want: DeleteRemoveSize},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			p := NewPatchSet(NewMetadata[forkRow]()).SetPatchType(DeletePatchType).DeleteLeaving(tt.room)
			p.deleteRemoveSize = tt.size
			if got := p.removeSize(tt.onToken); got != tt.want {
				t.Errorf("removeSize(%t) with %d left = %d, want %d", tt.onToken, tt.room, got, tt.want)
			}
		})
	}
}
