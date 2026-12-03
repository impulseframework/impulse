package resource

import (
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse/accesstypes"
)

// copiesAuth is the auth of the collection the copies test builds, and copiesRole the
// role of the record sets it asks for.
const (
	copiesAuth = "staff"
	copiesRole = accesstypes.Role("ProjectEditor")
)

// copiesData is the collection data of the copies test: every list and pointer the
// collection hands a caller holds something in some answer. Each call makes all of it
// new, so two collections built from two calls share nothing.
func copiesData() CollectionData {
	domain, global := accesstypes.DomainPermissionScope, accesstypes.GlobalPermissionScope
	execute := []accesstypes.Permission{accesstypes.Execute}
	toClient := func() []BindingHop {
		return []BindingHop{{Table: "Projects", JoinColumn: "Id", Column: "ClientId"}}
	}

	return CollectionData{
		Auths: []string{copiesAuth},
		Resources: []CollectionResource{
			{
				Name: "Projects", Scope: domain,
				Permissions: []accesstypes.Permission{accesstypes.Create, accesstypes.Read, accesstypes.Update},
				Tags: []TagData{
					{Name: "Name", Permissions: []accesstypes.Permission{accesstypes.Create, accesstypes.Read, accesstypes.Update}},
					{Name: "Status", Permissions: []accesstypes.Permission{accesstypes.Read}},
				},
				ImmutableTags: []accesstypes.Tag{"Name"},
				Order:         []accesstypes.Tag{"Name"},
				QueryKeys:     []accesstypes.Tag{"Status"},
				RequiredTags:  []accesstypes.Tag{"Name"},
				Domain:        &DomainBindingData{Column: "ClientId", Path: []BindingHop{{Table: "Clients", JoinColumn: "Id", Column: "DomainId"}}},
				Attributes: []AttributeData{
					{Name: "region", Column: "ClientId", Type: AttributeTypeString, Path: []BindingHop{
						{Table: "Clients", JoinColumn: "Id", Column: "RegionId"},
						{Table: "Regions", JoinColumn: "Id", Column: "Name"},
					}},
					{Name: RecordWayAttribute("Projects", 0), Column: "Id", Type: AttributeTypeString},
				},
				SubjectSets:  []SubjectBindingData{{Name: "ownProjects", UserColumn: "OwnerId", Column: "Id", Type: AttributeTypeString}},
				WriteClasses: []WriteClassData{{Permission: accesstypes.Update, Classes: []accesstypes.ActionClass{accesstypes.ClassAccess}}},
				HoldsRoles: &RecordData{
					Key: "Id", One: "project", Many: "projects",
					Names: []RecordNameData{{Resource: "Clients", Column: "ClientId", Attribute: RecordNameAttribute("Projects", 0), One: "client", Many: "clients"}},
				},
				Under: []RecordWayData{{Record: "Projects", Attribute: RecordWayAttribute("Projects", 0), Self: true}},
			},
			{
				Name: "Assignments", Scope: global, Permissions: []accesstypes.Permission{accesstypes.Read},
				SubjectSets: []SubjectBindingData{{
					Name: "assignedClients", UserColumn: "UserId", Column: "ProjectId", Type: AttributeTypeString, Path: toClient(),
					Who: []SubjectWhoData{{Column: "UserId"}, {Column: "GroupId", Set: "staffGroups"}},
					Where: &SubjectWhereData{Condition: recordPeriodWhere, Columns: []SubjectColumnData{
						{Name: "EndsAt", Column: "EndsAt", Type: AttributeTypeTimestamp},
						{Name: "StartsAt", Column: "StartsAt", Type: AttributeTypeTimestamp},
					}},
					Domain: &DomainBindingData{Column: "ProjectId", Path: []BindingHop{
						{Table: "Projects", JoinColumn: "Id", Column: "ClientId"},
						{Table: "Clients", JoinColumn: "Id", Column: "DomainId"},
					}},
					Auth: copiesAuth,
				}},
				SubjectValues: []SubjectBindingData{{Name: "homeClient", UserColumn: "UserId", Column: "ProjectId", Type: AttributeTypeString, Path: toClient()}},
			},
			{
				Name: "SavedFilters", Scope: global, Permissions: []accesstypes.Permission{accesstypes.Create, accesstypes.Read},
				Attributes: []AttributeData{{Name: AccountAttribute, Column: "UserId", Type: AttributeTypeString}},
				Account:    &AccountBindingData{Column: "UserId", Auth: copiesAuth},
			},
			{
				Name: "CloseProject", Scope: domain, Permissions: execute,
				Transition: &TransitionData{Target: "Projects", From: []string{"open", "paused"}, To: "closed"},
				Classes:    []accesstypes.ActionClass{accesstypes.ClassAccess, accesstypes.ClassCredential},
			},
			{Name: "ArchiveProjects", Scope: domain, Permissions: execute, OfferedOn: []accesstypes.Resource{"Projects"}},
		},
		Permissions: []accesstypes.Permission{"ExportReports"},
		RecordRoleStores: []RecordRoleStoreData{
			{Auth: copiesAuth, UserRoles: "StaffRecordUserRoles", GroupRoles: "StaffRecordGroupRoles", GroupSet: "staffGroups", GroupMembers: "StaffGroupMembers", Groups: "StaffGroups"},
		},
	}
}

// copiesCollection builds a collection from new data of the copies test.
func copiesCollection(t *testing.T) *GeneratedCollection {
	t.Helper()

	g, err := NewGeneratedCollection(copiesData())
	if err != nil {
		t.Fatalf("NewGeneratedCollection() error = %v", err)
	}

	return g
}

// copiesWriter writes into every part of what the collection hands out, and notes for
// every field of a struct that is a list or a pointer whether some answer held something
// in it.
type copiesWriter struct {
	t    *testing.T
	held map[string]bool
	seen map[uintptr]bool
}

// writeAnswer writes into every part of one answer: a pointer met twice in it is written
// into once.
func (w *copiesWriter) writeAnswer(t *testing.T, name string, answer any) {
	t.Helper()

	w.t, w.seen = t, make(map[uintptr]bool)
	value := reflect.New(reflect.TypeOf(answer)).Elem()
	value.Set(reflect.ValueOf(answer))
	w.write(value, name)
}

// write writes into v: into what a pointer points at, each element of a list and each
// field of a struct; a string becomes a different string and a bool the other value.
func (w *copiesWriter) write(v reflect.Value, where string) {
	w.t.Helper()

	switch v.Kind() {
	case reflect.String:
		v.SetString(v.String() + "-written")
	case reflect.Bool:
		v.SetBool(!v.Bool())
	case reflect.Pointer:
		if v.IsNil() || w.seen[v.Pointer()] {
			return
		}
		w.seen[v.Pointer()] = true
		w.write(v.Elem(), where)
	case reflect.Slice:
		for i := range v.Len() {
			w.write(v.Index(i), where)
		}
	case reflect.Struct:
		typ := v.Type()
		for i := range typ.NumField() {
			field, name := v.Field(i), typ.Name()+"."+typ.Field(i).Name
			switch field.Kind() {
			case reflect.Slice:
				w.held[name] = w.held[name] || field.Len() > 0
			case reflect.Pointer:
				w.held[name] = w.held[name] || !field.IsNil()
			default:
			}
			w.write(field, name)
		}
	default:
		w.t.Fatalf("%s holds a %s, which this test cannot write into: teach it to, and check that the collection copies it", where, v.Kind())
	}
}

// TestGeneratedCollection_handsOutCopies holds that what the collection's methods hand a
// caller is the caller's own: a write into every part of an answer leaves the same
// question, and the collection's Data, answering as they do in a twin collection nobody
// wrote into. The writing goes by reflection, so a list or a pointer added to one of
// these types is written into with no change here; one that no answer of the test's data
// fills fails the test.
func TestGeneratedCollection_handsOutCopies(t *testing.T) {
	t.Parallel()

	twin, declared := copiesCollection(t), copiesData()
	for i := range declared.Resources {
		res := &declared.Resources[i]
		want := Bindings{Attributes: res.Attributes, Domain: res.Domain, Account: res.Account, SubjectSets: res.SubjectSets, SubjectValues: res.SubjectValues}
		if want.isZero() {
			continue
		}
		got, _ := twin.Bindings(res.Scope, res.Name)
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("Bindings(%s) is not what the data declares (-declared +got):\n%s", res.Name, diff)
		}
	}
	if anchor, _ := twin.SubjectSet("assignedClients"); anchor.Domain != anchor.Binding.Domain {
		t.Errorf("SubjectSet(%s) holds its own way to a tenant twice: the anchor's Domain and its Binding's are one binding in the collection, and one copy in the answer", "assignedClients")
	}

	type question struct {
		name string
		ask  func(g *GeneratedCollection) (any, bool)
	}
	subjectSet := func(name string) question {
		return question{name: "SubjectSet(" + name + ")", ask: func(g *GeneratedCollection) (any, bool) { return g.SubjectSet(name) }}
	}
	var questions []question
	for i := range declared.Resources {
		res := declared.Resources[i]
		if (&Bindings{Attributes: res.Attributes, Domain: res.Domain, Account: res.Account, SubjectSets: res.SubjectSets, SubjectValues: res.SubjectValues}).isZero() {
			continue
		}
		questions = append(questions, question{
			name: "Bindings(" + string(res.Name) + ")",
			ask:  func(g *GeneratedCollection) (any, bool) { return g.Bindings(res.Scope, res.Name) },
		})
	}
	questions = append(questions,
		subjectSet("assignedClients"),
		subjectSet("ownProjects"),
		question{name: "SubjectValue(homeClient)", ask: func(g *GeneratedCollection) (any, bool) { return g.SubjectValue("homeClient") }},
		question{name: "ActionClasses(CloseProject)", ask: func(g *GeneratedCollection) (any, bool) {
			return g.ActionClasses(accesstypes.DomainPermissionScope, "CloseProject"), true
		}},
		question{name: "WriteClasses(Update, Projects)", ask: func(g *GeneratedCollection) (any, bool) {
			return g.WriteClasses(accesstypes.DomainPermissionScope, accesstypes.Update, "Projects"), true
		}},
		question{name: "MethodsTargeting(Projects)", ask: func(g *GeneratedCollection) (any, bool) { return g.MethodsTargeting("Projects"), true }},
		question{name: "TransitionsOnto(Projects)", ask: func(g *GeneratedCollection) (any, bool) { return g.TransitionsOnto("Projects"), true }},
		question{name: "Data()", ask: func(g *GeneratedCollection) (any, bool) { return g.Data(), true }},
		subjectSet(recordSetName(-1, false, copiesAuth, copiesRole, "Projects")),
		subjectSet(recordSetName(0, true, copiesAuth, copiesRole, "Projects")),
		subjectSet("staffGroups"),
	)

	w := &copiesWriter{held: make(map[string]bool)}
	for _, q := range questions {
		t.Run(q.name, func(t *testing.T) {
			// Each question is asked of a collection of its own, so what one shows does not
			// depend on the questions before it.
			written := copiesCollection(t)
			answer, ok := q.ask(written)
			if !ok {
				t.Fatalf("%s answers nothing: the test's data must declare what it asks", q.name)
			}
			w.writeAnswer(t, q.name, answer)

			untouched, _ := q.ask(twin)
			again, _ := q.ask(written)
			if diff := cmp.Diff(untouched, again); diff != "" {
				t.Errorf("%s answers differently after a write into what it handed out (-untouched +asked again):\n%s", q.name, diff)
			}
			if diff := cmp.Diff(twin.Data(), written.Data()); diff != "" {
				t.Errorf("a write into what %s handed out changed the collection (-untouched +written):\n%s", q.name, diff)
			}
		})
	}

	for _, field := range slices.Sorted(maps.Keys(w.held)) {
		if !w.held[field] {
			t.Errorf("no answer in this test holds anything in %s, so nothing shows that it is copied: fill it in the test's data", field)
		}
	}
}
