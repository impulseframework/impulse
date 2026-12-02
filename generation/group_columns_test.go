package generation

import (
	"go/format"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/resource"
)

// staffGroupsStore is where the fixture's auth staff keeps its groups and the roles held
// on records, as recordRoleStore reads it from a schema that holds the auth's group
// tables: the store every site whose program declares the auth knows (client.authStores).
func staffGroupsStore() resource.RecordRoleStoreData {
	return resource.RecordRoleStoreData{
		Auth: "staff", UserRoles: "StaffRecordUserRoles", GroupRoles: "StaffRecordGroupRoles", GroupSet: "staffGroups",
		GroupMembers: "StaffGroupMembers", Groups: "StaffGroups",
	}
}

// TestNameGroupColumns pins which columns a run declares as naming a group of people of
// an auth, driven through structsToResources and the run's resolution as a generation
// run drives them: on a tenant's resource, a column a who: tests against the set of a
// person's groups of an auth the run's program serves, once however many sets test it,
// with the resource's own way to its tenant and the tenant record's word for a tenant;
// the same in a run that generates the auth's management and in one that does not,
// which reads the set from the auth's store; and none on a table that is no tenant's,
// for a column tested against another set, or in a run that serves no auth.
func TestNameGroupColumns(t *testing.T) {
	t.Parallel()

	structs := fixtureStructs(loadFixture(t, "subjectsetfixture"))
	staff := func(tenant *identityTenant) []*identityInstance {
		return []*identityInstance{{auth: "Staff", policy: access.Tables{Groups: "StaffGroups"}, groupSet: "staffGroups", tenant: tenant}}
	}
	stores := []resource.RecordRoleStoreData{staffGroupsStore()}

	tests := []struct {
		name     string
		structs  []string
		identity []*identityInstance
		stores   []resource.RecordRoleStoreData
		want     map[string][]string
	}{
		{
			name:     "a tenant's row that carries its tenant",
			structs:  []string{"Realm", "StaffGroup", "StaffGroupMember", "Depot", "DepotPass"},
			identity: staff(&identityTenant{word: "realm"}),
			stores:   stores,
			want: map[string][]string{
				"DepotPass": {`{Field: "GroupID", Name: "groupId", Tenant: "TenantID", Groups: "StaffGroups", Key: "Id", Kept: "DomainId", TenantWord: "realm"}`},
			},
		},
		{
			name:     "a tenant's row that finds its tenant through a parent",
			structs:  []string{"Realm", "StaffGroup", "StaffGroupMember", "Depot", "DepotVisit"},
			identity: staff(&identityTenant{word: "realm"}),
			stores:   stores,
			want: map[string][]string{
				"DepotVisit": {`{Field: "GroupID", Name: "groupId", Tenant: "DepotID", Path: []resource.BindingHop{{Table: "Depots", JoinColumn: "Id", Column: "TenantId"}}, Groups: "StaffGroups", Key: "Id", Kept: "DomainId", TenantWord: "realm"}`},
			},
		},
		{
			name:     "an application with no tenant record gives no word for one",
			structs:  []string{"StaffGroup", "StaffGroupMember", "Depot", "DepotPass"},
			identity: staff(nil),
			stores:   stores,
			want: map[string][]string{
				"DepotPass": {`{Field: "GroupID", Name: "groupId", Tenant: "TenantID", Groups: "StaffGroups", Key: "Id", Kept: "DomainId"}`},
			},
		},
		{
			name:     "a table that is no tenant's declares none",
			structs:  []string{"Realm", "StaffGroup", "StaffGroupMember", "Depot", "OpenPass"},
			identity: staff(&identityTenant{word: "realm"}),
			stores:   stores,
			want:     map[string][]string{},
		},
		{
			name:     "a column tested against a set that is not an auth's groups declares none",
			structs:  []string{"Realm", "StaffGroup", "StaffGroupMember", "TeamMember", "Assignment"},
			identity: staff(&identityTenant{word: "realm"}),
			stores:   stores,
			want:     map[string][]string{},
		},
		{
			name:    "a run that serves no auth declares none",
			structs: []string{"StaffGroup", "StaffGroupMember", "Depot", "DepotPass"},
			want:    map[string][]string{},
		},
		{
			name:    "a second site's tenant's row that carries its tenant",
			structs: []string{"Realm", "Depot", "DepotPass"},
			stores:  stores,
			want: map[string][]string{
				"DepotPass": {`{Field: "GroupID", Name: "groupId", Tenant: "TenantID", Groups: "StaffGroups", Key: "Id", Kept: "DomainId", TenantWord: "realm"}`},
			},
		},
		{
			name:    "a second site's tenant's row that finds its tenant through a parent",
			structs: []string{"Realm", "Depot", "DepotVisit"},
			stores:  stores,
			want: map[string][]string{
				"DepotVisit": {`{Field: "GroupID", Name: "groupId", Tenant: "DepotID", Path: []resource.BindingHop{{Table: "Depots", JoinColumn: "Id", Column: "TenantId"}}, Groups: "StaffGroups", Key: "Id", Kept: "DomainId", TenantWord: "realm"}`},
			},
		},
		{
			name:    "a second site's table that is no tenant's declares none",
			structs: []string{"Realm", "Depot", "OpenPass"},
			stores:  stores,
			want:    map[string][]string{},
		},
		{
			name:    "a second site that declares no set of a person's groups declares none",
			structs: []string{"Realm", "Depot"},
			stores:  stores,
			want:    map[string][]string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := subjectSetFixtureClient(t, structs)
			c.identity = tt.identity
			c.authStores = tt.stores
			resources, err := c.structsToResources(subjectSetStructs(t, structs, tt.structs...))
			if err != nil {
				t.Fatalf("structsToResources() error = %v", err)
			}
			if err := c.resolveRunSubjectSets(resources); err != nil {
				t.Fatalf("resolveRunSubjectSets() error = %v", err)
			}
			got := map[string][]string{}
			for _, res := range resources {
				for _, column := range res.GroupColumns() {
					got[res.Name()] = append(got[res.Name()], column.Literal())
				}
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("the group columns declared mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// Test_resourceFileTemplate_groupColumns pins the generated GroupColumns method: a
// resource whose row names a group declares the column for the library, and one that
// names none declares no such method.
func Test_resourceFileTemplate_groupColumns(t *testing.T) {
	t.Parallel()

	structs := fixtureStructs(loadFixture(t, "subjectsetfixture"))
	c := subjectSetFixtureClient(t, structs)
	c.identity = []*identityInstance{{auth: "Staff", policy: access.Tables{Groups: "StaffGroups"}, groupSet: "staffGroups", tenant: &identityTenant{word: "realm"}}}
	c.authStores = []resource.RecordRoleStoreData{staffGroupsStore()}
	resources, err := c.structsToResources(subjectSetStructs(t, structs, "Realm", "StaffGroup", "StaffGroupMember", "Depot", "DepotPass"))
	if err != nil {
		t.Fatalf("structsToResources() error = %v", err)
	}
	if err := c.resolveRunSubjectSets(resources); err != nil {
		t.Fatalf("resolveRunSubjectSets() error = %v", err)
	}

	rendered := make(map[string]string)
	for _, res := range resources {
		out, err := (&client{}).generateTemplateOutput("resourceFile", resourceFileTemplate, &resourceFileData{Source: "fixture", Package: "resources", Resource: res})
		if err != nil {
			t.Fatalf("generateTemplateOutput(%s) error = %v", res.Name(), err)
		}
		formatted, err := format.Source(out)
		if err != nil {
			t.Fatalf("format.Source(%s) error = %v on:\n%s", res.Name(), err, out)
		}
		rendered[res.Name()] = string(formatted)
	}

	want := "// GroupColumns names the columns that name a group of people (GroupID): a row is\n" +
		"// written only with a group its own tenant keeps, so the library refuses a create or an\n" +
		"// update that names another tenant's group, or a group kept for the whole application,\n" +
		"// whoever writes it.\n" +
		"func (DepotPass) GroupColumns() []resource.GroupColumn {\n" +
		"\treturn []resource.GroupColumn{\n" +
		"\t\t{Field: \"GroupID\", Name: \"groupId\", Tenant: \"TenantID\", Groups: \"StaffGroups\", Key: \"Id\", Kept: \"DomainId\", TenantWord: \"realm\"},\n" +
		"\t}\n" +
		"}"
	if !strings.Contains(rendered["DepotPass"], want) {
		t.Errorf("resource file mismatch: want\n%s\nin\n%s", want, rendered["DepotPass"])
	}
	if strings.Contains(rendered["Depot"], "GroupColumns") {
		t.Errorf("Depot, which names no group, declares GroupColumns:\n%s", rendered["Depot"])
	}
}

// TestNameGroupColumns_offered pins which subject sets the generator marks as its own:
// the set of a person's groups an auth declares, and no set the application wrote.
func TestNameGroupColumns_offered(t *testing.T) {
	t.Parallel()

	members := &resourceInfo{SubjectSets: []*subjectBinding{{Name: "staffGroups"}}}
	passes := &resourceInfo{SubjectSets: []*subjectBinding{{Name: "depotsOpen"}, {Name: "groups"}}}
	c := &client{identity: []*identityInstance{
		{auth: "Staff", policy: access.Tables{Groups: "StaffGroups"}, groupSet: "staffGroups"},
		{auth: "Guests"},
	}}
	c.nameGroupColumns([]*resourceInfo{members, passes})

	if !members.SubjectSets[0].Offered {
		t.Error("the auth's set of a person's groups is not marked as the generator's own")
	}
	for _, set := range passes.SubjectSets {
		if set.Offered {
			t.Errorf("the application's set %s is marked as the generator's own", set.Name)
		}
	}
}

// TestSecondSiteGroupSet_collectionBuilds pins that a site whose program serves an auth
// that keeps groups and does not generate the auth's management generates a collection
// that builds, as the application starts it: the stores the run reads for the auths its
// program declares on an outlet (readAuthStores) let a who: name the set of a person's
// groups, and the collection the run registers carries the store, so both the site's
// own set and the set of a person's groups answer.
func TestSecondSiteGroupSet_collectionBuilds(t *testing.T) {
	t.Parallel()

	structs := fixtureStructs(loadFixture(t, "subjectsetfixture"))
	c := subjectSetFixtureClient(t, structs)
	for _, table := range []string{"StaffUserRoles", "StaffGroupRoles"} {
		c.tableMap[table] = &tableMetadata{Columns: map[string]columnMeta{}}
	}
	r := &resourceGenerator{client: c}
	r.defaultOutlet = routerOutlet{name: defaultOutletName, auth: &outletAuth{importPath: "example.com/app/pkg/auth/staff"}}
	stores, err := r.readAuthStores()
	if err != nil {
		t.Fatalf("readAuthStores() error = %v", err)
	}
	if diff := cmp.Diff([]resource.RecordRoleStoreData{staffGroupsStore()}, stores); diff != "" {
		t.Fatalf("the stores the run knows mismatch (-want +got):\n%s", diff)
	}
	c.authStores = stores
	resources, err := c.structsToResources(subjectSetStructs(t, structs, "Realm", "Depot", "DepotPass"))
	if err != nil {
		t.Fatalf("structsToResources() error = %v", err)
	}
	r.resources = resources

	b := resource.NewCollectionBuilder()
	for _, res := range r.resources {
		if err := b.AddResource(scopeOrGlobal(res.PermissionScope), accesstypes.Read, accesstypes.Resource(r.pluralize(res.Name()))); err != nil {
			t.Fatalf("AddResource(%s) error = %v", res.Name(), err)
		}
	}
	r.collectBindingRegistrations(b)
	if err := r.collectRecordRoleRegistrations(b); err != nil {
		t.Fatalf("collectRecordRoleRegistrations() error = %v", err)
	}
	collection, err := resource.NewGeneratedCollection(b.Data())
	if err != nil {
		t.Fatalf("resource.NewGeneratedCollection() error = %v", err)
	}
	for _, name := range []string{"depotsOpen", "staffGroups"} {
		if _, ok := collection.SubjectSet(name); !ok {
			t.Errorf("SubjectSet(%s) does not answer in the second site's collection", name)
		}
	}
}
