package generation

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse/generation/parser"
)

// The whole-list query of a view: the fields a view marks @wholeListQuery, the kinds and
// the fields that may not carry the mark, the mark and the WholeListSubquery method held
// to each other, the tables of both queries read for the view's live pages, and the
// generated WholeListFields.

// fixtureWholeListView builds a virtual resource from its fixture struct as extraction
// would, the @changedBy declared and the @wholeListQuery marks recorded.
func fixtureWholeListView(t *testing.T, structs map[string]*parser.Struct, name string) *resourceInfo {
	t.Helper()

	res := fixtureVirtualPublished(t, structs, name)
	pStruct, annotations := scanFixtureStruct(t, structs, name)
	if err := declareWholeListQuery(pStruct, res.Fields, annotations); err != nil {
		t.Fatalf("declareWholeListQuery(%s) error = %v", name, err)
	}

	return res
}

// fieldNames names the fields, in order.
func fieldNames(fields []*resourceField) []string {
	var names []string
	for _, field := range fields {
		names = append(names, field.Name())
	}

	return names
}

// TestWholeListQuery_rejectedOnOtherKinds pins that a struct that is not a view may not
// mark a field @wholeListQuery: it has no query to write a second way.
func TestWholeListQuery_rejectedOnOtherKinds(t *testing.T) {
	t.Parallel()

	_, parsed := loadFixturePackage(t, "changedbyfixture")
	structs := fixtureStructs(parsed)

	tests := []struct {
		name       string
		structName string
		kind       string
		wantErr    string
	}{
		{name: "a table-backed resource", structName: "Marked", kind: "table-backed resource", wantErr: "struct Marked field Name: @wholeListQuery is only valid on a field of a view (@virtual), which has a query to write a second way; this table-backed resource has none, so remove the annotation"},
		{name: "a computed resource", structName: "Marked", kind: "computed resource", wantErr: "struct Marked field Name: @wholeListQuery is only valid on a field of a view (@virtual), which has a query to write a second way; this computed resource has none, so remove the annotation"},
		{name: "an RPC method", structName: "Marked", kind: "RPC method", wantErr: "struct Marked field Name: @wholeListQuery is only valid on a field of a view (@virtual), which has a query to write a second way; this RPC method has none, so remove the annotation"},
		{name: "a struct that marks nothing passes", structName: "Berth", kind: "table-backed resource"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pStruct, annotations := scanFixtureStruct(t, structs, tt.structName)
			err := rejectWholeListQuery(pStruct, annotations, tt.kind)
			if (err != nil) != (tt.wantErr != "") {
				t.Fatalf("rejectWholeListQuery() error = %v, wantErr %v", err, tt.wantErr != "")
			}
			if err != nil && !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("rejectWholeListQuery() error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

// TestWholeListQuery_declared pins what a view's fields declare: the marked fields in the
// struct's order, and a field of the key refused.
func TestWholeListQuery_declared(t *testing.T) {
	t.Parallel()

	_, parsed := loadFixturePackage(t, "changedbyfixture")
	structs := fixtureStructs(parsed)

	t.Run("two fields marked, in the struct's order", func(t *testing.T) {
		t.Parallel()

		res := fixtureWholeListView(t, structs, "Crowded")
		if diff := cmp.Diff([]string{"Visits", "Name"}, fieldNames(res.WholeListFields())); diff != "" {
			t.Errorf("WholeListFields() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("a field of the key is refused", func(t *testing.T) {
		t.Parallel()

		res := fixtureVirtualView(t, structs, "KeyMarked")
		pStruct, annotations := scanFixtureStruct(t, structs, "KeyMarked")
		err := declareWholeListQuery(pStruct, res.Fields, annotations)
		const want = "struct KeyMarked field ID: @wholeListQuery on a field of the key; every list's order ends with the key, so every list would read the whole-list query and none the view's own; write the view's query that way, or remove the annotation"
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("declareWholeListQuery() error = %v, want it to contain %q", err, want)
		}
		if marked := res.WholeListFields(); len(marked) != 0 {
			t.Errorf("WholeListFields() = %v, want none", fieldNames(marked))
		}
	})
}

// TestWholeListQuery_method pins the marks and the WholeListSubquery method held to each
// other: a view that marks a field has the method, and a view with the method marks a
// field.
func TestWholeListQuery_method(t *testing.T) {
	t.Parallel()

	loaded, parsed := loadFixturePackage(t, "changedbyfixture")
	structs := fixtureStructs(parsed)

	tests := []struct {
		name       string
		structName string
		wantErr    string
	}{
		{
			name:       "marked, with no method",
			structName: "Methodless",
			wantErr:    "struct Methodless: field Visits is marked @wholeListQuery and Methodless has no WholeListSubquery method; write the method beside Subquery, returning the view's query with the marked columns worked out for the whole list at once, or remove the annotation",
		},
		{
			name:       "the method, with no field marked",
			structName: "Unmarked",
			wantErr:    "struct Unmarked: the WholeListSubquery method is read only where a list has to know a field marked @wholeListQuery for every row, and Unmarked marks none; mark the fields the query works out for the whole list at once, or remove the method",
		},
		{name: "marked, with the method", structName: "Crowded"},
		{name: "neither", structName: "Literal"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := changedByClient(loaded)
			err := c.resolveWholeListQueries([]*resourceInfo{fixtureWholeListView(t, structs, tt.structName)})
			if (err != nil) != (tt.wantErr != "") {
				t.Fatalf("resolveWholeListQueries() error = %v, wantErr %v", err, tt.wantErr != "")
			}
			if err != nil && !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("resolveWholeListQueries() error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

// TestWholeListQuery_published pins the tables a view's changes come from where it gives a
// whole-list query: the tables of both queries, each query refused under its own method
// where the walk cannot read it, and a declaration compared with the two together.
func TestWholeListQuery_published(t *testing.T) {
	t.Parallel()

	loaded, parsed := loadFixturePackage(t, "changedbyfixture")
	structs := fixtureStructs(parsed)

	tests := []struct {
		name         string
		structName   string
		want         *publishedSet
		wantValues   []Warning
		wantWarnings []string
		wantErr      string
	}{
		{
			name:       "a table only the whole-list query reads is in the set",
			structName: "Crowded",
			want:       &publishedSet{Tables: []string{"Berths", "Docks", "Visits"}},
		},
		{
			name:       "a whole-list query built at run time with no declaration is refused",
			structName: "WholeRunTime",
			wantErr:    "struct WholeRunTime: the query behind WholeListSubquery is built at run time, so the generator cannot read which tables it reads and cannot publish the resource's changes to live pages; keep the query an embedded file or a string literal, or declare the tables it reads with @changedBy(Table, ...)",
		},
		{
			name:         "a declaration is compared with both queries together",
			structName:   "WholeDeclared",
			want:         &publishedSet{Tables: []string{"Docks", "Visits"}},
			wantValues:   []Warning{ChangedByWarning{Resource: "WholeDeclared", Declared: []string{"Docks", "Visits"}, Undeclared: []string{"Berths"}, Unread: []string{"Visits"}, WholeListQuery: true}},
			wantWarnings: []string{"WholeDeclared publishes its changes from @changedBy(Docks, Visits), which differs from what the queries behind Subquery and WholeListSubquery name between them: the queries name Berths, which the declaration leaves out; the declaration names Visits, which neither query does"},
		},
		{
			name:       "a declaration of what the two queries read between them is taken without a word",
			structName: "WholeCovered",
			want:       &publishedSet{Tables: []string{"Berths", "Docks"}},
		},
		{
			name:       "a declaration beside a whole-list query built at run time is taken without a word",
			structName: "WholeRunTimeDeclared",
			want:       &publishedSet{Tables: []string{"Docks", "Visits"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := changedByClient(loaded)
			res := fixtureWholeListView(t, structs, tt.structName)
			err := c.resolvePublished([]*resourceInfo{res}, nil)
			if (err != nil) != (tt.wantErr != "") {
				t.Fatalf("resolvePublished() error = %v, wantErr %v", err, tt.wantErr != "")
			}
			if err != nil {
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("resolvePublished() error = %v, want it to contain %q", err, tt.wantErr)
				}

				return
			}
			if diff := cmp.Diff(tt.want, res.published, cmp.AllowUnexported(publishedSet{})); diff != "" {
				t.Errorf("published set mismatch (-want +got):\n%s", diff)
			}
			if tt.wantValues != nil {
				if diff := cmp.Diff(tt.wantValues, res.publishWarnings); diff != "" {
					t.Errorf("warning values mismatch (-want +got):\n%s", diff)
				}
			}
			var warnings []string
			for _, warning := range res.publishWarnings {
				warnings = append(warnings, warning.String())
			}
			if diff := cmp.Diff(tt.wantWarnings, warnings); diff != "" {
				t.Errorf("warnings mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestWholeListQuery_changedByWarningLine pins the line of the @changedBy warning of a view
// that gives a whole-list query: it names both queries, either finding left out where it
// is empty.
func TestWholeListQuery_changedByWarningLine(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		warning ChangedByWarning
		want    string
	}{
		{
			name:    "both findings",
			warning: ChangedByWarning{Resource: "Extra", Declared: []string{"Berths", "Visits"}, Undeclared: []string{"Docks"}, Unread: []string{"Visits"}, WholeListQuery: true},
			want:    "Extra publishes its changes from @changedBy(Berths, Visits), which differs from what the queries behind Subquery and WholeListSubquery name between them: the queries name Docks, which the declaration leaves out; the declaration names Visits, which neither query does",
		},
		{
			name:    "a table the declaration leaves out alone",
			warning: ChangedByWarning{Resource: "Extra", Declared: []string{"Berths"}, Undeclared: []string{"Docks"}, WholeListQuery: true},
			want:    "Extra publishes its changes from @changedBy(Berths), which differs from what the queries behind Subquery and WholeListSubquery name between them: the queries name Docks, which the declaration leaves out",
		},
		{
			name:    "a declared table neither query names alone",
			warning: ChangedByWarning{Resource: "Extra", Declared: []string{"Berths", "Docks", "Visits"}, Unread: []string{"Visits"}, WholeListQuery: true},
			want:    "Extra publishes its changes from @changedBy(Berths, Docks, Visits), which differs from what the queries behind Subquery and WholeListSubquery name between them: the declaration names Visits, which neither query does",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := tt.warning.String(); got != tt.want {
				t.Errorf("String() =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

// TestWholeListQuery_generatedFields pins the generated WholeListFields: the marked fields
// in the struct's order, and no such method on a view that marks none.
func TestWholeListQuery_generatedFields(t *testing.T) {
	t.Parallel()

	loaded, parsed := loadFixturePackage(t, "changedbyfixture")
	structs := fixtureStructs(parsed)
	r := &resourceGenerator{client: changedByClient(loaded)}

	const want = `// WholeListFields names the fields the view marks @wholeListQuery (Visits, Name):
// a list that has to know one of them for every row reads the view's whole-list query
// (WholeListSubquery).
func (Crowded) WholeListFields() []accesstypes.Field {
	return []accesstypes.Field{
		"Visits",
		"Name",
	}
}`
	output, err := r.generateTemplateOutput("resourceFileTemplate", resourceFileTemplate, &resourceFileData{Source: "fixture", Package: "resources", Resource: fixtureWholeListView(t, structs, "Crowded")})
	if err != nil {
		t.Fatalf("generateTemplateOutput(Crowded) error = %v", err)
	}
	if !strings.Contains(string(output), want) {
		t.Errorf("rendered Crowded =\n%s\nwant it to contain:\n%s", output, want)
	}

	output, err = r.generateTemplateOutput("resourceFileTemplate", resourceFileTemplate, &resourceFileData{Source: "fixture", Package: "resources", Resource: fixtureWholeListView(t, structs, "Literal")})
	if err != nil {
		t.Fatalf("generateTemplateOutput(Literal) error = %v", err)
	}
	if strings.Contains(string(output), "WholeListFields") {
		t.Errorf("rendered Literal =\n%s\nwant no WholeListFields", output)
	}
}
