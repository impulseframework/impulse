package generation

import (
	"go/ast"
	goparser "go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse/generation/parser"
)

// The sort-filter query of a view: the fields a view marks @usesSortFilterQuery, the
// kinds and the fields that may not carry the mark, the mark and the SortFilterSubquery
// method held to each other, the tables of both queries read for the view's live pages,
// the generated SortFilterQueryFields, and the generated line that holds the view to the
// library's interface.

// fixtureSortFilterView builds a virtual resource from its fixture struct as extraction
// would, the @changedBy declared and the @usesSortFilterQuery marks recorded.
func fixtureSortFilterView(t *testing.T, structs map[string]*parser.Struct, name string) *resourceInfo {
	t.Helper()

	res := fixtureVirtualPublished(t, structs, name)
	pStruct, annotations := scanFixtureStruct(t, structs, name)
	if err := declareSortFilterQuery(pStruct, res.Fields, annotations); err != nil {
		t.Fatalf("declareSortFilterQuery(%s) error = %v", name, err)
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

// TestSortFilterQuery_rejectedOnOtherKinds pins that a struct that is not a view may
// not mark a field @usesSortFilterQuery: it has no query to write a second way.
func TestSortFilterQuery_rejectedOnOtherKinds(t *testing.T) {
	t.Parallel()

	_, parsed := loadFixturePackage(t, "changedbyfixture")
	structs := fixtureStructs(parsed)

	tests := []struct {
		name       string
		structName string
		wantErr    string
	}{
		{name: "a struct that is not a view, whatever its kind", structName: "Marked", wantErr: "Marked is not a view, so its field Name cannot be marked @usesSortFilterQuery. Remove the annotation."},
		{name: "a struct that marks nothing passes", structName: "Berth"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pStruct, annotations := scanFixtureStruct(t, structs, tt.structName)
			err := rejectSortFilterQuery(pStruct, annotations)
			if (err != nil) != (tt.wantErr != "") {
				t.Fatalf("rejectSortFilterQuery() error = %v, wantErr %v", err, tt.wantErr != "")
			}
			if err != nil && !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("rejectSortFilterQuery() error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

// TestSortFilterQuery_declared pins what a view's fields declare: the marked fields in
// the struct's order, and a field of the key refused.
func TestSortFilterQuery_declared(t *testing.T) {
	t.Parallel()

	_, parsed := loadFixturePackage(t, "changedbyfixture")
	structs := fixtureStructs(parsed)

	t.Run("two fields marked, in the struct's order", func(t *testing.T) {
		t.Parallel()

		res := fixtureSortFilterView(t, structs, "Crowded")
		if diff := cmp.Diff([]string{"Visits", "Name"}, fieldNames(res.SortFilterQueryFields())); diff != "" {
			t.Errorf("SortFilterQueryFields() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("a field of the key is refused", func(t *testing.T) {
		t.Parallel()

		res := fixtureVirtualView(t, structs, "KeyMarked")
		pStruct, annotations := scanFixtureStruct(t, structs, "KeyMarked")
		err := declareSortFilterQuery(pStruct, res.Fields, annotations)
		const want = "KeyMarked cannot mark its key field ID @usesSortFilterQuery. Remove the annotation."
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("declareSortFilterQuery() error = %v, want it to contain %q", err, want)
		}
		if marked := res.SortFilterQueryFields(); len(marked) != 0 {
			t.Errorf("SortFilterQueryFields() = %v, want none", fieldNames(marked))
		}
	})
}

// TestSortFilterQuery_method pins the marks and the SortFilterSubquery method held to
// each other: a view that marks a field has the method, and a view with the method
// marks a field.
func TestSortFilterQuery_method(t *testing.T) {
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
			wantErr:    "Methodless marks Visits @usesSortFilterQuery with no query named and has no SortFilterSubquery method. Name a query in the annotation, or write the method.",
		},
		{
			name:       "the method, with no field marked",
			structName: "Unmarked",
			wantErr:    "Unmarked has a SortFilterSubquery method and marks no field @usesSortFilterQuery. Mark the fields its query works out, or remove the method.",
		},
		{name: "marked, with the method", structName: "Crowded"},
		{name: "neither", structName: "Literal"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := changedByClient(loaded)
			err := c.resolveSortFilterQueries([]*resourceInfo{fixtureSortFilterView(t, structs, tt.structName)})
			if (err != nil) != (tt.wantErr != "") {
				t.Fatalf("resolveSortFilterQueries() error = %v, wantErr %v", err, tt.wantErr != "")
			}
			if err != nil && !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("resolveSortFilterQueries() error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

// TestSortFilterQuery_published pins the tables a view's changes come from where it
// gives a sort-filter query: the tables of both queries, each query refused under its
// own method where the walk cannot read it, and a declaration compared with the two
// together.
func TestSortFilterQuery_published(t *testing.T) {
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
			name:       "a table only the sort-filter query reads is in the set",
			structName: "Crowded",
			want:       &publishedSet{Tables: []string{"Berths", "Docks", "Visits"}},
		},
		{
			name:       "a sort-filter query built at run time with no declaration is refused",
			structName: "SortFilterRunTime",
			wantErr:    "struct SortFilterRunTime: the query behind SortFilterSubquery is built at run time, so the generator cannot read which tables it reads and cannot publish the resource's changes to live pages; keep the query an embedded file or a string literal, or declare the tables it reads with @changedBy(Table, ...)",
		},
		{
			name:         "a declaration is compared with both queries together",
			structName:   "SortFilterDeclared",
			want:         &publishedSet{Tables: []string{"Docks", "Visits"}},
			wantValues:   []Warning{ChangedByWarning{Resource: "SortFilterDeclared", Declared: []string{"Docks", "Visits"}, Undeclared: []string{"Berths"}, Unread: []string{"Visits"}, Methods: []string{"SortFilterSubquery"}}},
			wantWarnings: []string{"SortFilterDeclared publishes its changes from @changedBy(Docks, Visits), which differs from what the queries behind Subquery and SortFilterSubquery name between them: the queries name Berths, which the declaration leaves out; the declaration names Visits, which neither query does"},
		},
		{
			name:       "a declaration of what the two queries read between them is taken without a word",
			structName: "SortFilterCovered",
			want:       &publishedSet{Tables: []string{"Berths", "Docks"}},
		},
		{
			name:       "a declaration beside a sort-filter query built at run time is taken without a word",
			structName: "SortFilterRunTimeDeclared",
			want:       &publishedSet{Tables: []string{"Docks", "Visits"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := changedByClient(loaded)
			res := fixtureSortFilterView(t, structs, tt.structName)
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

// TestSortFilterQuery_changedByWarningLine pins the line of the @changedBy warning of a
// view that gives a sort-filter query: it names both queries, either finding left out
// where it is empty.
func TestSortFilterQuery_changedByWarningLine(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		warning ChangedByWarning
		want    string
	}{
		{
			name:    "both findings",
			warning: ChangedByWarning{Resource: "Extra", Declared: []string{"Berths", "Visits"}, Undeclared: []string{"Docks"}, Unread: []string{"Visits"}, Methods: []string{"SortFilterSubquery"}},
			want:    "Extra publishes its changes from @changedBy(Berths, Visits), which differs from what the queries behind Subquery and SortFilterSubquery name between them: the queries name Docks, which the declaration leaves out; the declaration names Visits, which neither query does",
		},
		{
			name:    "a table the declaration leaves out alone",
			warning: ChangedByWarning{Resource: "Extra", Declared: []string{"Berths"}, Undeclared: []string{"Docks"}, Methods: []string{"SortFilterSubquery"}},
			want:    "Extra publishes its changes from @changedBy(Berths), which differs from what the queries behind Subquery and SortFilterSubquery name between them: the queries name Docks, which the declaration leaves out",
		},
		{
			name:    "a declared table neither query names alone",
			warning: ChangedByWarning{Resource: "Extra", Declared: []string{"Berths", "Docks", "Visits"}, Unread: []string{"Visits"}, Methods: []string{"SortFilterSubquery"}},
			want:    "Extra publishes its changes from @changedBy(Berths, Docks, Visits), which differs from what the queries behind Subquery and SortFilterSubquery name between them: the declaration names Visits, which neither query does",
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

// TestSortFilterQuery_generatedFields pins the generated SortFilterQueryFields: the
// marked fields in the struct's order, and no such method on a view that marks none.
func TestSortFilterQuery_generatedFields(t *testing.T) {
	t.Parallel()

	loaded, parsed := loadFixturePackage(t, "changedbyfixture")
	structs := fixtureStructs(parsed)
	r := &resourceGenerator{client: changedByClient(loaded)}

	const want = `// SortFilterQueryFields names the fields the view marks @usesSortFilterQuery (Visits, Name):
// a list that has to know one of them for every row reads the view's sort-filter query
// (SortFilterSubquery).
func (Crowded) SortFilterQueryFields() []accesstypes.Field {
	return []accesstypes.Field{
		"Visits",
		"Name",
	}
}`
	output, err := r.generateTemplateOutput("resourceFileTemplate", resourceFileTemplate, &resourceFileData{Source: "fixture", Package: "resources", Resource: fixtureSortFilterView(t, structs, "Crowded")})
	if err != nil {
		t.Fatalf("generateTemplateOutput(Crowded) error = %v", err)
	}
	if !strings.Contains(string(output), want) {
		t.Errorf("rendered Crowded =\n%s\nwant it to contain:\n%s", output, want)
	}

	output, err = r.generateTemplateOutput("resourceFileTemplate", resourceFileTemplate, &resourceFileData{Source: "fixture", Package: "resources", Resource: fixtureSortFilterView(t, structs, "Literal")})
	if err != nil {
		t.Fatalf("generateTemplateOutput(Literal) error = %v", err)
	}
	if strings.Contains(string(output), "SortFilterQueryFields") {
		t.Errorf("rendered Literal =\n%s\nwant no SortFilterQueryFields", output)
	}
}

// TestSortFilterQuery_generatedAssertion pins the generated line that holds a view that
// marks a field to resource.SortFilterSubqueryer, with its comment, written once, and
// no such line on a view that marks none.
func TestSortFilterQuery_generatedAssertion(t *testing.T) {
	t.Parallel()

	loaded, parsed := loadFixturePackage(t, "changedbyfixture")
	structs := fixtureStructs(parsed)
	r := &resourceGenerator{client: changedByClient(loaded)}

	const (
		line = `var _ resource.SortFilterSubqueryer = Crowded{}`
		want = `// The view gives its sort-filter query the way the library reads it: SortFilterSubquery
// on the view's value, with the signature of resource.SortFilterSubqueryer. A build that
// fails on this line has the method written another way, with a pointer receiver or
// another signature: correct the method.
` + line
	)
	output, err := r.generateTemplateOutput("resourceFileTemplate", resourceFileTemplate, &resourceFileData{Source: "fixture", Package: "resources", Resource: fixtureSortFilterView(t, structs, "Crowded")})
	if err != nil {
		t.Fatalf("generateTemplateOutput(Crowded) error = %v", err)
	}
	if !strings.Contains(string(output), want) {
		t.Errorf("rendered Crowded =\n%s\nwant it to contain:\n%s", output, want)
	}
	if got := strings.Count(string(output), line); got != 1 {
		t.Errorf("rendered Crowded holds %q %d times, want 1", line, got)
	}

	output, err = r.generateTemplateOutput("resourceFileTemplate", resourceFileTemplate, &resourceFileData{Source: "fixture", Package: "resources", Resource: fixtureSortFilterView(t, structs, "Literal")})
	if err != nil {
		t.Fatalf("generateTemplateOutput(Literal) error = %v", err)
	}
	if strings.Contains(string(output), "SortFilterSubqueryer") {
		t.Errorf("rendered Literal =\n%s\nwant no SortFilterSubqueryer", output)
	}
}

// The sort-filter queries the library joins: the declarations a view writes
// (@sortFilterQuery) and the marks that name them, what the generator refuses of them,
// their methods held to the declarations, the tables of every query read for the view's
// live pages, the @changedBy warning that names every method, and the generated
// SortFilterQueries.

// fixtureJoinedView builds a virtual resource from its fixture struct as extraction
// would, the @changedBy declared and its sort-filter queries recorded.
func fixtureJoinedView(t *testing.T, structs map[string]*parser.Struct, name string) *resourceInfo {
	t.Helper()

	res := fixtureVirtualPublished(t, structs, name)
	pStruct, annotations := scanFixtureStruct(t, structs, name)
	if err := declareSortFilterQueries(pStruct, res, annotations); err != nil {
		t.Fatalf("declareSortFilterQueries(%s) error = %v", name, err)
	}

	return res
}

// joinedDecl is what a test expects of one declared query: its method, the fields it is
// joined on, and the fields marked for it.
type joinedDecl struct {
	Method string
	On     []string
	Fields []string
}

// joinedDecls renders a view's recorded declarations for comparison.
func joinedDecls(res *resourceInfo) []joinedDecl {
	var decls []joinedDecl
	for _, decl := range res.SortFilterQueries() {
		decls = append(decls, joinedDecl{Method: decl.Method, On: decl.On, Fields: fieldNames(decl.Fields)})
	}

	return decls
}

// TestSortFilterQueries_declared pins what a view records of its sort-filter queries: the
// form told by what it writes, each declaration in the order written with its on: fields
// as written and the fields marked for it in the struct's order, and each marked field's
// query; and that a field of each type a row the query gives nothing for can read passes.
func TestSortFilterQueries_declared(t *testing.T) {
	t.Parallel()

	_, parsed := loadFixturePackage(t, "changedbyfixture")
	structs := fixtureStructs(parsed)

	t.Run("two declarations, in the order written", func(t *testing.T) {
		t.Parallel()

		res := fixtureJoinedView(t, structs, "Tallied")
		want := []joinedDecl{
			{Method: "VisitsQuery", On: []string{"ID"}, Fields: []string{"Visits"}},
			{Method: "BerthsQuery", On: []string{"DockID", "ID"}, Fields: []string{"Berths", "Slot"}},
		}
		if diff := cmp.Diff(want, joinedDecls(res)); diff != "" {
			t.Errorf("SortFilterQueries() mismatch (-want +got):\n%s", diff)
		}
		if res.sortFilterForm != joinedSortFilterForm {
			t.Errorf("sortFilterForm = %d, want the joined form", res.sortFilterForm)
		}
		var queries []string
		for _, field := range res.Fields {
			queries = append(queries, field.Name()+":"+field.sortFilterQueryName)
		}
		if diff := cmp.Diff([]string{"ID:", "DockID:", "Berths:BerthsQuery", "Visits:VisitsQuery", "Slot:BerthsQuery"}, queries); diff != "" {
			t.Errorf("each field's query mismatch (-want +got):\n%s", diff)
		}
		if marked := res.SortFilterQueryFields(); len(marked) != 0 {
			t.Errorf("SortFilterQueryFields() = %v, want none: the whole second query's marks", fieldNames(marked))
		}
	})

	t.Run("each type a row the query gives nothing for can read", func(t *testing.T) {
		t.Parallel()

		res := fixtureJoinedView(t, structs, "KindsMarked")
		want := []joinedDecl{{Method: "VisitsQuery", On: []string{"ID"}, Fields: []string{"Pointer", "List", "Null", "Flag", "Count", "Ratio", "Code"}}}
		if diff := cmp.Diff(want, joinedDecls(res)); diff != "" {
			t.Errorf("SortFilterQueries() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("the whole form and no form", func(t *testing.T) {
		t.Parallel()

		for name, want := range map[string]sortFilterForm{"Crowded": wholeSortFilterForm, "Literal": noSortFilterForm} {
			res := fixtureJoinedView(t, structs, name)
			if res.sortFilterForm != want {
				t.Errorf("%s: sortFilterForm = %d, want %d", name, res.sortFilterForm, want)
			}
			if len(res.SortFilterQueries()) != 0 {
				t.Errorf("%s: SortFilterQueries() = %v, want none", name, joinedDecls(res))
			}
		}
		if diff := cmp.Diff([]string{"Visits", "Name"}, fieldNames(fixtureJoinedView(t, structs, "Crowded").SortFilterQueryFields())); diff != "" {
			t.Errorf("Crowded's SortFilterQueryFields() mismatch (-want +got):\n%s", diff)
		}
	})
}

// TestSortFilterQueries_refusedWhenRead pins each refusal of a view's sort-filter queries
// made when the struct is read, the whole sentence, and that a view that mixes the two
// kinds is refused with that sentence alone.
func TestSortFilterQueries_refusedWhenRead(t *testing.T) {
	t.Parallel()

	_, parsed := loadFixturePackage(t, "changedbyfixture")
	structs := fixtureStructs(parsed)

	tests := []struct {
		name       string
		structName string
		want       []string
		// alone says the struct's name stands in the error once: no other sentence of it.
		alone bool
	}{
		{
			name:       "a view that mixes the two kinds, among other faults",
			structName: "MixedForms",
			want:       []string{"MixedForms mixes the two kinds of sort-filter query, which cannot be mixed. Use one kind or the other."},
			alone:      true,
		},
		{
			name:       "a view that marks one field with no query named and another with one",
			structName: "MixedMarks",
			want:       []string{"MixedMarks mixes the two kinds of sort-filter query, which cannot be mixed. Use one kind or the other."},
			alone:      true,
		},
		{
			name:       "a view that declares a query and marks its field with no query named",
			structName: "BareWithDeclaration",
			want:       []string{"BareWithDeclaration mixes the two kinds of sort-filter query, which cannot be mixed. Use one kind or the other."},
			alone:      true,
		},
		{
			name:       "a view that marks its field with a query's name and declares none",
			structName: "NamedWithNoDeclaration",
			want:       []string{"NamedWithNoDeclaration does not declare the sort-filter query VisitsQuery, which its field Visits names. Declare it with @sortFilterQuery, or correct the name."},
			alone:      true,
		},
		{
			name:       "a declaration whose arguments cannot be read",
			structName: "DeclarationWithoutOn",
			want:       []string{`DeclarationWithoutOn has a @sortFilterQuery annotation that cannot be read (missing required argument "on" in "VisitsQuery"). Write it as @sortFilterQuery(Method, on: Field).`},
			alone:      true,
		},
		{
			name:       "a mark whose arguments cannot be read",
			structName: "MarkNamesTwo",
			want:       []string{`MarkNamesTwo has a @usesSortFilterQuery annotation on its field Visits that cannot be read (expected at most 1 positional argument(s), found 2 in "VisitsQuery, BerthsQuery"). Name one query, or none.`},
			alone:      true,
		},
		{
			name:       "a query declared twice",
			structName: "DeclaredTwice",
			want:       []string{"DeclaredTwice declares the sort-filter query VisitsQuery twice. Declare it once."},
		},
		{
			name:       "a query joined on a name that is no field",
			structName: "JoinedOnNoField",
			want:       []string{"JoinedOnNoField joins the sort-filter query VisitsQuery on Dock, which is not a field of JoinedOnNoField. After on:, name fields of the view."},
		},
		{
			name:       "a query named as a field",
			structName: "QueryNamedAsField",
			want:       []string{"QueryNamedAsField declares a sort-filter query named Visits, which is also one of its fields. Give the query another name."},
		},
		{
			name:       "a mark that names a query the view does not declare",
			structName: "UndeclaredQuery",
			want:       []string{"UndeclaredQuery does not declare the sort-filter query HoursQuery, which its field Berths names. Declare it with @sortFilterQuery, or correct the name."},
		},
		{
			name:       "a mark that names a query on a field of the key",
			structName: "KeyNamed",
			want:       []string{"KeyNamed cannot mark its key field ID @usesSortFilterQuery. Remove the annotation."},
		},
		{
			name:       "a time and a date that are not pointers",
			structName: "TimeMarked",
			want: []string{
				"TimeMarked cannot mark its field At @usesSortFilterQuery, because time.Time has no empty value. Make the field a pointer (*time.Time), or remove the annotation.",
				"TimeMarked cannot mark its field Day @usesSortFilterQuery, because civil.Date has no empty value. Make the field a pointer (*civil.Date), or remove the annotation.",
			},
		},
		{
			name:       "a declaration no field is marked for",
			structName: "UnmarkedDeclaration",
			want:       []string{"UnmarkedDeclaration declares the sort-filter query BerthsQuery and marks no field for it. Mark a field @usesSortFilterQuery(BerthsQuery), or remove the declaration."},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			res := fixtureVirtualView(t, structs, tt.structName)
			pStruct, annotations := scanFixtureStruct(t, structs, tt.structName)
			err := declareSortFilterQueries(pStruct, res, annotations)
			if err == nil {
				t.Fatalf("declareSortFilterQueries() error = nil, want %q", tt.want)
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("declareSortFilterQueries() error = %v, want it to contain %q", err, want)
				}
			}
			if got := strings.Count(err.Error(), tt.structName); tt.alone && got != 1 {
				t.Errorf("declareSortFilterQueries() error = %v, want the one sentence alone, which names %s once (%d)", err, tt.structName, got)
			}
			if len(res.SortFilterQueries()) != 0 {
				t.Errorf("SortFilterQueries() = %v, want none recorded of a refused view", joinedDecls(res))
			}
		})
	}

	t.Run("a struct that is not a view declares a query and marks a field with its name", func(t *testing.T) {
		t.Parallel()

		pStruct, annotations := scanFixtureStruct(t, structs, "DeclaringTable")
		err := rejectSortFilterQuery(pStruct, annotations)
		for _, want := range []string{
			"DeclaringTable is not a view, so it cannot declare a sort-filter query. Remove the @sortFilterQuery annotation.",
			"DeclaringTable is not a view, so its field Visits cannot be marked @usesSortFilterQuery. Remove the annotation.",
		} {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("rejectSortFilterQuery() error = %v, want it to contain %q", err, want)
			}
		}
	})
}

// TestSortFilterQueries_methods pins the declarations held to the view's methods once its
// package is loaded: a declared query's method is on the struct, and a view that declares
// queries has no SortFilterSubquery method.
func TestSortFilterQueries_methods(t *testing.T) {
	t.Parallel()

	loaded, parsed := loadFixturePackage(t, "changedbyfixture")
	structs := fixtureStructs(parsed)

	tests := []struct {
		name       string
		structName string
		wantErr    string
	}{
		{
			name:       "a SortFilterSubquery method beside a declaration",
			structName: "JoinedWithWhole",
			wantErr:    "JoinedWithWhole mixes the two kinds of sort-filter query, which cannot be mixed. Use one kind or the other.",
		},
		{
			name:       "a declared query with no method of its name",
			structName: "QueryMethodless",
			wantErr:    "QueryMethodless declares the sort-filter query VisitsQuery and has no method of that name. Write func (QueryMethodless) VisitsQuery() (query string, params map[string]any), or correct the name.",
		},
		{name: "every declared query with its method", structName: "Tallied"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := changedByClient(loaded)
			err := c.resolveSortFilterQueries([]*resourceInfo{fixtureJoinedView(t, structs, tt.structName)})
			if (err != nil) != (tt.wantErr != "") {
				t.Fatalf("resolveSortFilterQueries() error = %v, wantErr %v", err, tt.wantErr != "")
			}
			if err != nil && !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("resolveSortFilterQueries() error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

// TestSortFilterQueries_published pins the tables a view's changes come from where it
// declares sort-filter queries: the tables of its own query and of each declared query,
// a declared query refused under its own method where the walk cannot read it, the
// @rowsOf root looked for in the view's own query alone, and a declaration compared with
// every query together.
func TestSortFilterQueries_published(t *testing.T) {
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
			name:       "the tables of the own query and of each declared query",
			structName: "Tallied",
			want:       &publishedSet{Tables: []string{"Berths", "Docks", "Visits"}},
		},
		{
			name:       "a declared query built at run time with no declaration is refused under its method",
			structName: "JoinedRunTime",
			wantErr:    "struct JoinedRunTime: the query behind VisitsQuery is built at run time, so the generator cannot read which tables it reads and cannot publish the resource's changes to live pages; keep the query an embedded file or a string literal, or declare the tables it reads with @changedBy(Table, ...)",
		},
		{
			name:       "a declared query that does not read the @rowsOf table is not refused for it",
			structName: "JoinedRowsOf",
			want:       &publishedSet{Root: "Docks", Tables: []string{"Visits"}},
		},
		{
			name:       "an own query that does not read the @rowsOf table is refused",
			structName: "JoinedRowsOfMissed",
			wantErr:    "struct JoinedRowsOfMissed: the query behind Subquery names no table called Docks, the table @rowsOf says the resource carries the rows of",
		},
		{
			name:         "a declaration is compared with every query together",
			structName:   "JoinedDeclared",
			want:         &publishedSet{Tables: []string{"Docks", "Visits"}},
			wantValues:   []Warning{ChangedByWarning{Resource: "JoinedDeclared", Declared: []string{"Docks", "Visits"}, Undeclared: []string{"Berths"}, Methods: []string{"VisitsQuery", "BerthsQuery"}}},
			wantWarnings: []string{"JoinedDeclared publishes its changes from @changedBy(Docks, Visits), which differs from what the queries behind Subquery, VisitsQuery and BerthsQuery name between them: the queries name Berths, which the declaration leaves out"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := changedByClient(loaded)
			res := fixtureJoinedView(t, structs, tt.structName)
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

// TestSortFilterQueries_changedByWarningLine pins the line of the @changedBy warning of a
// view that declares sort-filter queries: with one, it names Subquery and that query's
// method, as the line of a whole second query does; with two or more, every method, the
// last after "and", and the declared tables none of the queries names.
func TestSortFilterQueries_changedByWarningLine(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		warning ChangedByWarning
		want    string
	}{
		{
			name:    "one sort-filter query",
			warning: ChangedByWarning{Resource: "Tallied", Declared: []string{"Berths", "Visits"}, Undeclared: []string{"Docks"}, Unread: []string{"Visits"}, Methods: []string{"VisitsQuery"}},
			want:    "Tallied publishes its changes from @changedBy(Berths, Visits), which differs from what the queries behind Subquery and VisitsQuery name between them: the queries name Docks, which the declaration leaves out; the declaration names Visits, which neither query does",
		},
		{
			name:    "two sort-filter queries",
			warning: ChangedByWarning{Resource: "Tallied", Declared: []string{"Berths", "Visits"}, Undeclared: []string{"Docks"}, Unread: []string{"Visits"}, Methods: []string{"VisitsQuery", "BerthsQuery"}},
			want:    "Tallied publishes its changes from @changedBy(Berths, Visits), which differs from what the queries behind Subquery, VisitsQuery and BerthsQuery name between them: the queries name Docks, which the declaration leaves out; the declaration names Visits, which none of the queries does",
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

// TestSortFilterQueries_generated pins the generated SortFilterQueries of a view that
// declares sort-filter queries, its comment and one line for each query in the declared
// order, and that a view of each form generates its own half and not the other's.
func TestSortFilterQueries_generated(t *testing.T) {
	t.Parallel()

	loaded, parsed := loadFixturePackage(t, "changedbyfixture")
	structs := fixtureStructs(parsed)
	r := &resourceGenerator{client: changedByClient(loaded)}

	const want = `// SortFilterQueries names the view's sort-filter queries (@sortFilterQuery): for each, the
// method that gives it, the fields whose columns it is joined on, and the fields it works
// out for every row at once (@usesSortFilterQuery). A list that has to know one of those
// fields for every row joins the query to the view's own. Each method is taken from the
// view's value: a build that fails on one of these lines has the method written with a
// pointer receiver or with another signature, so correct the method.
func (Tallied) SortFilterQueries() []resource.SortFilterQuery {
	return []resource.SortFilterQuery{
		{Name: "VisitsQuery", Query: Tallied{}.VisitsQuery, On: []accesstypes.Field{"ID"}, Fields: []accesstypes.Field{"Visits"}},
		{Name: "BerthsQuery", Query: Tallied{}.BerthsQuery, On: []accesstypes.Field{"DockID", "ID"}, Fields: []accesstypes.Field{"Berths", "Slot"}},
	}
}`
	render := func(t *testing.T, name string) string {
		t.Helper()

		output, err := r.generateTemplateOutput("resourceFileTemplate", resourceFileTemplate, &resourceFileData{Source: "fixture", Package: "resources", Resource: fixtureJoinedView(t, structs, name)})
		if err != nil {
			t.Fatalf("generateTemplateOutput(%s) error = %v", name, err)
		}

		return string(output)
	}

	tallied := render(t, "Tallied")
	if !strings.Contains(tallied, want) {
		t.Errorf("rendered Tallied =\n%s\nwant it to contain:\n%s", tallied, want)
	}
	for _, other := range []string{"SortFilterQueryFields", "SortFilterSubqueryer"} {
		if strings.Contains(tallied, other) {
			t.Errorf("rendered Tallied =\n%s\nwant no %s, the whole second query's half", tallied, other)
		}
	}
	for _, name := range []string{"Crowded", "Literal"} {
		if output := render(t, name); strings.Contains(output, "SortFilterQueries") {
			t.Errorf("rendered %s =\n%s\nwant no SortFilterQueries", name, output)
		}
	}
}

// TestSortFilterQueries_compilerRefuses pins what the generated SortFilterQueries leaves
// to Go's compiler: each line takes the query's method from the view's value into a field
// of type func() (query string, params map[string]any), so a method on the value with
// that signature compiles, and one on a pointer, or with another result, fails with an
// error that names the method. Each source is type-checked in the test's own process.
func TestSortFilterQueries_compilerRefuses(t *testing.T) {
	t.Parallel()

	const set = "\n\nvar _ func() (query string, params map[string]any) = Tasks{}.HoursQuery\n"
	tests := []struct {
		name    string
		method  string
		wantErr bool
	}{
		{name: "a method on the value", method: "func (Tasks) HoursQuery() (query string, params map[string]any) { return \"\", nil }"},
		{name: "a method on a pointer", method: "func (*Tasks) HoursQuery() (query string, params map[string]any) { return \"\", nil }", wantErr: true},
		{name: "a method with another result", method: "func (Tasks) HoursQuery() (query string) { return \"\" }", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fset := token.NewFileSet()
			file, err := goparser.ParseFile(fset, "tasks.go", "package tasks\n\ntype Tasks struct{}\n\n"+tt.method+set, 0)
			if err != nil {
				t.Fatalf("ParseFile() error = %v", err)
			}
			var checked []error
			conf := types.Config{Error: func(err error) { checked = append(checked, err) }}
			_, _ = conf.Check("tasks", fset, []*ast.File{file}, nil)
			if !tt.wantErr {
				if len(checked) != 0 {
					t.Errorf("type-check errors = %v, want none", checked)
				}

				return
			}
			if len(checked) == 0 {
				t.Fatalf("type-check errors = none, want one that names the method")
			}
			if !strings.Contains(checked[0].Error(), "HoursQuery") {
				t.Errorf("type-check error = %v, want it to name HoursQuery", checked[0])
			}
		})
	}
}
