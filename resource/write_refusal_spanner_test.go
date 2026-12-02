package resource

import (
	"context"
	"strings"
	"testing"

	"cloud.google.com/go/spanner"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/httpio"
	"google.golang.org/grpc/codes"
)

// writeRefusalCollection is the record fixture's collection with two more attributes of a
// task, the project it is in and the project it came from, for a grant's condition on a
// write of a task to read by name.
func writeRefusalCollection(t *testing.T) *GeneratedCollection {
	t.Helper()

	data := onRecordConditionData()
	for i := range data.Resources {
		if data.Resources[i].Name == "Tasks" {
			data.Resources[i].Attributes = append(data.Resources[i].Attributes,
				AttributeData{Name: "project", Column: "ProjectId", Type: AttributeTypeString},
				AttributeData{Name: "formerProject", Column: "FormerProjectId", Type: AttributeTypeString},
			)
		}
	}
	g, err := NewGeneratedCollection(data)
	if err != nil {
		t.Fatalf("NewGeneratedCollection() error = %v", err)
	}

	return g
}

// heldUnder is a decision on tasks held under one condition.
func heldUnder(source string) accesstypes.Decision {
	return accesstypes.Conditional(accesstypes.ConditionGroup{Resources: []accesstypes.Resource{"Tasks"}, Condition: mustCondition(source)})
}

// TestPatchSet_writeRefusal_onSpanner pins which sentence a write its grant's condition
// refuses is told. Where a value the write sends is what the condition read and the row
// would take another, it is the value's ("but not to this value."), naming the fields
// whose values the condition read; where the stored row refuses the write whatever it
// sends, it is the row's ("but not of this one."); and a write that fails both ways is
// told the row's.
func TestPatchSet_writeRefusal_onSpanner(t *testing.T) {
	t.Parallel()

	client := namedRowsDatabase(t, "write-refusal")
	db := NewSpannerClient(client)
	collection := writeRefusalCollection(t)
	ctx := context.Background()
	project := func(id string) *string { return &id }

	const (
		theValue = "You may change the project id of this named task, but not to this value."
		theRow   = "You may change the project id of some tasks here, but not of this one."
	)
	// t2 is in p2 and came from p1; t3 is in p2 and came from no project. Each write
	// sends the project a task is in.
	tests := []struct {
		name      string
		condition string
		task      string
		sent      string
		said      string
	}{
		{name: "the value alone is read, and fails", condition: "new.project = 'p1'", task: "t3", sent: "p3", said: theValue},
		{name: "the stored row alone is read, and fails", condition: "formerProject = 'p1'", task: "t3", sent: "p1", said: theRow},
		{name: "the row and the value, the value failing", condition: "formerProject = 'p1' AND new.project = 'p1'", task: "t2", sent: "p3", said: theValue},
		{name: "the row and the value, the row failing", condition: "formerProject = 'p1' AND new.project = 'p1'", task: "t3", sent: "p1", said: theRow},
		{name: "the row and the value, both failing", condition: "formerProject = 'p1' AND new.project = 'p1'", task: "t3", sent: "p3", said: theRow},
		{name: "the row or the value, both failing", condition: "formerProject = 'p1' OR new.project = 'p1'", task: "t3", sent: "p3", said: theValue},
		{name: "a value the write does not send, read off the stored row", condition: "new.formerProject = 'p1'", task: "t3", sent: "p1", said: theRow},
		{name: "a value that may not be sent", condition: "NOT (new.project = 'p1')", task: "t3", sent: "p1", said: theValue},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			caller := listsEveryProject()
			caller.update = map[accesstypes.Resource]accesstypes.Decision{"Tasks": heldUnder(tt.condition)}
			w := &namedWrite{patchType: UpdatePatchType, caller: caller, id: tt.task, columns: map[accesstypes.Field]any{"ProjectID": project(tt.sent)}}
			err := taskPatch(t, collection, w).Apply(ctx, db)
			if !httpio.HasForbidden(err) {
				t.Fatalf("error = %v, want a forbidden", err)
			}
			if got := httpio.Message(err); got != tt.said {
				t.Errorf("the refusal reads %q, want %q", got, tt.said)
			}
		})
	}

	t.Run("a new row whose value fails", func(t *testing.T) {
		t.Parallel()

		caller := listsEveryProject()
		caller.create = map[accesstypes.Resource]accesstypes.Decision{"Tasks": heldUnder("project = 'p1'")}
		columns := map[accesstypes.Field]any{"ProjectID": project("p2"), "FormerProjectID": project("p1")}
		err := taskPatch(t, collection, &namedWrite{patchType: CreatePatchType, caller: caller, id: "wr-new", columns: columns}).Apply(ctx, db)
		if !httpio.HasForbidden(err) {
			t.Fatalf("error = %v, want a forbidden", err)
		}
		if got, want := httpio.Message(err), "You may add tasks here, but not with this value for the project id."; got != want {
			t.Errorf("the refusal reads %q, want %q: the field the condition reads, and none of the others", got, want)
		}
		if _, found := storedColumn(t, client, "wr-new", "ProjectId"); found {
			t.Error("the refused task is stored")
		}
	})
}

// ownChartRequest is the wire of a chart's update: its title.
type ownChartRequest struct {
	ID    string  `json:"id"    perm:"-"`
	Title *string `json:"title"`
}

// ownChartsCollection registers the charts as a table of the whole application whose rows
// each belong to one account, the sailor's, with the chart's title as an attribute a
// role's condition may read.
func ownChartsCollection(t *testing.T) *GeneratedCollection {
	t.Helper()

	g, err := NewGeneratedCollection(CollectionData{Resources: []CollectionResource{{
		Name:        "Charts",
		Scope:       accesstypes.GlobalPermissionScope,
		Permissions: []accesstypes.Permission{accesstypes.Read, accesstypes.Update, accesstypes.Delete},
		Attributes: []AttributeData{
			{Name: AccountAttribute, Column: "SailorId", Type: AttributeTypeString},
			{Name: "title", Column: "Title", Type: AttributeTypeString},
		},
		Account: &AccountBindingData{Column: "SailorId", Auth: "crew"},
	}}})
	if err != nil {
		t.Fatalf("NewGeneratedCollection() error = %v", err)
	}

	return g
}

// ownRowsCaller is a sailor whose Update and Delete on the charts are held under one
// condition, and who is granted everything else.
type ownRowsCaller struct {
	*namedRowsCaller

	held accesstypes.Decision
}

func (c ownRowsCaller) Check(_ context.Context, _ accesstypes.Environment, _ accesstypes.Scope, perm accesstypes.Permission, resources ...accesstypes.Resource) (accesstypes.Decisions, error) {
	decisions := make(accesstypes.Decisions, len(resources))
	for _, res := range resources {
		decisions[res] = accesstypes.Granted()
		if perm == accesstypes.Update || perm == accesstypes.Delete {
			decisions[res] = c.held
		}
	}

	return decisions, nil
}

// ownChartPatch builds sailor A's update of a chart's title, or delete of a chart, armed
// in the whole application under the condition given.
func ownChartPatch(t *testing.T, collection *GeneratedCollection, source string, patchType PatchType, id string) *PatchSet[namedChart] {
	t.Helper()

	held := accesstypes.Conditional(accesstypes.ConditionGroup{Resources: []accesstypes.Resource{"Charts"}, Condition: mustCondition(source)})
	caller := ownRowsCaller{namedRowsCaller: &namedRowsCaller{user: sailorA}, held: held}
	p := NewPatchSet(NewMetadata[namedChart]()).SetPatchType(patchType)
	p.SetKey("ID", id)
	perm, set := accesstypes.Delete, newDeleteSet[namedChart]()
	if patchType == UpdatePatchType {
		title := "Renamed by sailor A"
		p.Set("Title", &title)
		updates, err := NewSet[namedChart, ownChartRequest](accesstypes.Update)
		if err != nil {
			t.Fatalf("NewSet() error = %v", err)
		}
		perm, set = accesstypes.Update, updates
	}
	p.querySet.collection = collection
	p.querySet.EnableUserPermissionEnforcement(set, caller, accesstypes.GlobalScope(), perm)
	p.querySet.env = accesstypes.EnvironmentAt(onRecordNow)

	return p
}

// storedChartTitle reads one chart's title past the library, found false where the chart
// is not there.
func storedChartTitle(t *testing.T, client *spanner.Client, id string) (title string, found bool) {
	t.Helper()

	row, err := client.Single().ReadRow(context.Background(), "Charts", spanner.Key{id}, []string{"Title"})
	if err != nil {
		if spanner.ErrCode(err) == codes.NotFound {
			return "", false
		}
		t.Fatalf("spanner.ReadOnlyTransaction.ReadRow(Charts %s) error = %v", id, err)
	}
	var held spanner.NullString
	if err := row.Columns(&held); err != nil {
		t.Fatalf("spanner.Row.Columns(Charts %s) error = %v", id, err)
	}

	return held.StringVal, true
}

// TestPatchSet_writeRefusal_ownRows_onSpanner pins, on the emulator, the answer to a
// change or a delete of another person's row of a table whose rows each belong to one
// account: where the person's only reach is the condition every account holds its own
// rows under, it is answered exactly as the same request for a key no row has, and the
// row stands as it was; the person's own row is changed and deleted; and a person whose
// grant joins that condition with one of its own is told today's sentence of the row.
func TestPatchSet_writeRefusal_ownRows_onSpanner(t *testing.T) {
	t.Parallel()

	client := chartsDatabase(t, "write-refusal-own-rows")
	db := NewSpannerClient(client)
	collection := ownChartsCollection(t)
	ctx := context.Background()
	const withATitle = AccountCondition + " OR title = 'Open chart'"

	for _, tt := range []struct {
		name      string
		patchType PatchType
	}{
		{name: "a change", patchType: UpdatePatchType},
		{name: "a delete", patchType: DeletePatchType},
	} {
		t.Run(tt.name+" of another sailor's chart is answered as for a chart that is not there", func(t *testing.T) {
			t.Parallel()

			missing := ownChartPatch(t, collection, AccountCondition, tt.patchType, "chart-missing").Apply(ctx, db)
			if !httpio.HasNotFound(missing) {
				t.Fatalf("the same request for a chart no row is = %v, want a not found", missing)
			}
			err := ownChartPatch(t, collection, AccountCondition, tt.patchType, "chart-b").Apply(ctx, db)
			if !httpio.HasNotFound(err) || httpio.Message(err) != httpio.Message(missing) {
				t.Errorf("error = %v (%q), want the not found of a chart no row is (%q)", err, httpio.Message(err), httpio.Message(missing))
			}
			if title, found := storedChartTitle(t, client, "chart-b"); !found || title != "South chart" {
				t.Errorf("sailor B's chart after the refused write = %q, found %v, want %q", title, found, "South chart")
			}
		})
		t.Run(tt.name+" of another sailor's chart under a role's own condition as well is told today's sentence", func(t *testing.T) {
			t.Parallel()

			err := ownChartPatch(t, collection, withATitle, tt.patchType, "chart-b").Apply(ctx, db)
			if !httpio.HasForbidden(err) {
				t.Fatalf("error = %v, want a forbidden", err)
			}
			if got := httpio.Message(err); !strings.HasPrefix(got, "You may ") || !strings.HasSuffix(got, " this one.") {
				t.Errorf("the refusal reads %q, want the sentence of a row the condition refuses", got)
			}
			if title, found := storedChartTitle(t, client, "chart-b"); !found || title != "South chart" {
				t.Errorf("sailor B's chart after the refused write = %q, found %v, want %q", title, found, "South chart")
			}
		})
	}

	t.Run("sailor A's own chart is changed and deleted", func(t *testing.T) {
		t.Parallel()

		if err := ownChartPatch(t, collection, AccountCondition, UpdatePatchType, "chart-a").Apply(ctx, db); err != nil {
			t.Fatalf("the change of sailor A's chart: error = %v", err)
		}
		if title, _ := storedChartTitle(t, client, "chart-a"); title != "Renamed by sailor A" {
			t.Errorf("sailor A's chart is titled %q after the change, want %q", title, "Renamed by sailor A")
		}
		if err := ownChartPatch(t, collection, AccountCondition, DeletePatchType, "chart-renamed").Apply(ctx, db); err != nil {
			t.Fatalf("the delete of sailor A's chart: error = %v", err)
		}
		if _, found := storedChartTitle(t, client, "chart-renamed"); found {
			t.Error("sailor A's chart is there after its delete")
		}
	})
}
