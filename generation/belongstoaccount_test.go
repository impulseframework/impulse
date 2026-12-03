package generation

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse/generation/parser"
	"github.com/impulseframework/impulse/resource"
)

// belongsToAccountTables is the schema of belongstoaccountfixture: a group's members and
// roles name it, the accounts table stands, and beside them the application's tables name
// an account, a group or nothing, each by a foreign key the database does not follow.
func belongsToAccountTables() map[string]*tableMetadata {
	pk := columnMeta{IsPrimaryKey: true}
	key := func(ordinal int64) columnMeta {
		return columnMeta{IsPrimaryKey: true, OrdinalPosition: ordinal, KeyOrdinalPosition: ordinal}
	}
	fk := func(column, table string) foreignKeyMeta {
		return foreignKeyMeta{Name: "FK_" + column, Columns: []string{column}, ReferencedTable: table, ReferencedColumns: []string{"Id"}, DeleteRule: "NO ACTION"}
	}
	names := func(table string, ordinal int64) columnMeta {
		return columnMeta{IsForeignKey: true, ReferencedTable: table, ReferencedColumn: "Id", OrdinalPosition: ordinal}
	}
	// filter is a table keyed by Id whose columns each name an account.
	filter := func(columns ...string) *tableMetadata {
		tab := &tableMetadata{PkCount: 1, Columns: map[string]columnMeta{"Id": pk}}
		for i, column := range columns {
			tab.ForeignKeys = append(tab.ForeignKeys, fk(column, "CrewSessionUsers"))
			tab.Columns[column] = names("CrewSessionUsers", int64(i+1))
		}

		return tab
	}
	saved := filter("UserId")
	saved.Columns["Name"] = columnMeta{OrdinalPosition: 2}
	loose := filter("UserId")
	userID := loose.Columns["UserId"]
	userID.IsNullable = true
	loose.Columns["UserId"] = userID
	tenants := filter("UserId")
	tenants.Columns["TenantId"] = columnMeta{OrdinalPosition: 2}
	keyed := &tableMetadata{
		PkCount:     1,
		ForeignKeys: []foreignKeyMeta{fk("UserId", "CrewSessionUsers")},
		Columns: map[string]columnMeta{
			"UserId": {IsPrimaryKey: true, IsForeignKey: true, ReferencedTable: "CrewSessionUsers", ReferencedColumn: "Id"},
			"Name":   {OrdinalPosition: 1},
		},
	}
	groups := &tableMetadata{PkCount: 1, ForeignKeys: []foreignKeyMeta{fk("GroupId", "CrewGroups")}, Columns: map[string]columnMeta{"Id": pk, "GroupId": names("CrewGroups", 1)}}
	// naming adds to a table a column that names a row of another by a foreign key.
	naming := func(tab *tableMetadata, column, table string) *tableMetadata {
		tab.ForeignKeys = append(tab.ForeignKeys, fk(column, table))
		tab.Columns[column] = names(table, int64(len(tab.Columns)))

		return tab
	}

	return map[string]*tableMetadata{
		"CrewGroups":       {PkCount: 1, Columns: map[string]columnMeta{"Id": pk, "Name": {OrdinalPosition: 1}}},
		"CrewSessionUsers": {PkCount: 1, Columns: map[string]columnMeta{"Id": pk, "Username": {OrdinalPosition: 1}}},
		"CrewGroupMembers": {PkCount: 2, ForeignKeys: []foreignKeyMeta{fk("GroupId", "CrewGroups")}, Columns: map[string]columnMeta{"GroupId": key(0), "UserId": key(1)}},
		"CrewGroupRoles":   {PkCount: 2, ForeignKeys: []foreignKeyMeta{fk("GroupId", "CrewGroups")}, Columns: map[string]columnMeta{"GroupId": key(0), "Role": key(1)}},
		"SavedFilters":     saved,
		"Manifests":        {PkCount: 1, Columns: map[string]columnMeta{"Id": pk, "Name": {OrdinalPosition: 1}}},
		"LooseFilters":     loose,
		"SharedFilters":    filter("UserId", "OwnerId"),
		"TenantFilters":    tenants,
		"WithFilters":      filter("UserId"),
		"KeyedFilters":     keyed,
		"FixedFilters":     filter("UserId"),
		"FilledFilters":    filter("UserId"),
		"GroupFilters":     groups,
		"LevelFilters":     {PkCount: 1, Columns: map[string]columnMeta{"Id": pk, "UserId": {OrdinalPosition: 1}}},
		"ColumnedFilters":  filter("UserId"),
		"FilterColumns":    naming(&tableMetadata{PkCount: 1, Columns: map[string]columnMeta{"Id": pk}}, "FilterId", "ColumnedFilters"),
		"GroupNotes":       naming(filter("UserId"), "GroupId", "CrewGroups"),
		"Boards":           filter("OwnerId"),
		"BoardPins":        naming(filter("UserId"), "BoardId", "Boards"),
		"Companies":        {PkCount: 1, Columns: map[string]columnMeta{"Id": pk, "Name": {OrdinalPosition: 1}}},
		"Invoices":         naming(&tableMetadata{PkCount: 1, Columns: map[string]columnMeta{"Id": pk}}, "CompanyId", "Companies"),
		"Bookmarks":        naming(filter("UserId"), "InvoiceId", "Invoices"),
		"CoFilters":        filter("UserId", "OwnerId"),
		"PlainNotes":       naming(filter("UserId"), "GroupId", "CrewGroups"),
	}
}

// belongsToAccountRun reads belongstoaccountfixture as a run reads it, over
// belongsToAccountTables: the crew's declarations through the instance, and the
// application's records the test names with none, which edit may change before the
// account's description is written a second time over them (resolveLibraryDeleteTrees).
// It answers the client, the run's resources by name, and the first refusal: the
// extraction's or the resolution's.
func belongsToAccountRun(t *testing.T, records []string, edit func(map[string]*resourceInfo)) (c *client, run map[string]*resourceInfo, err error) {
	t.Helper()

	c = &client{tableMap: belongsToAccountTables(), resource: "pkg/resources"}
	var crewStructs, applicationStructs []*parser.Struct
	for _, s := range loadFixture(t, "belongstoaccountfixture").Structs {
		switch {
		case strings.HasPrefix(s.Name(), "Crew"):
			crewStructs = append(crewStructs, s)
		case slices.Contains(records, s.Name()):
			applicationStructs = append(applicationStructs, s)
		}
	}
	declared, err := c.instanceResources(&identityInstance{auth: "Crew", importPath: "example.com/acme/auth/crew"}, crewStructs)
	if err != nil {
		t.Fatalf("instanceResources() error = %v", err)
	}
	own, err := c.structsToResources(applicationStructs)
	if err != nil {
		return c, nil, err
	}
	run = make(map[string]*resourceInfo)
	for _, res := range slices.Concat(declared, own) {
		run[res.Name()] = res
	}
	if edit != nil {
		edit(run)
	}
	resources := slices.Concat(declared, own)
	sortResources(resources)

	return c, run, (&resourceGenerator{client: c}).resolveLibraryDeleteTrees(resources)
}

// Test_belongsToAccount_generates pins what @belongsToAccount gives a table: its account
// column hidden from the create and patch wire and read as any column; the collection's
// mark with the column and the auth, and the attribute the grants every account holds
// read; no picker for the column; the browser metadata's word; and the account's delete
// taking the table's rows. A column that may be empty generates the same, and a table
// that says nothing of an account gets none of it.
func Test_belongsToAccount_generates(t *testing.T) {
	t.Parallel()

	c, run, err := belongsToAccountRun(t, []string{"SavedFilter", "LooseFilter", "Manifest"}, nil)
	if err != nil {
		t.Fatalf("belongsToAccountRun() error = %v", err)
	}
	userStep := link("UserId", "CrewSessionUsers")

	for _, name := range []string{"SavedFilter", "LooseFilter"} {
		res := run[name]
		field := res.fieldNamed("UserID")
		if !field.IsAccountKey || !field.IsOutputOnly() {
			t.Errorf("%s.UserID: IsAccountKey %v, IsOutputOnly %v, want both", name, field.IsAccountKey, field.IsOutputOnly())
		}
		if got := field.JSONTagForPatch(); got != `json:"-"` {
			t.Errorf("%s.UserID's tag on the create and patch wire = %s, want json:\"-\"", name, got)
		}
		if got := field.JSONTag(); got != `json:"userId"` {
			t.Errorf("%s.UserID's tag on the read = %s, want json:\"userId\"", name, got)
		}
		bindings := collectionBindings(res)
		if diff := cmp.Diff(&resource.AccountBindingData{Column: "UserId", Auth: "crew"}, bindings.Account); diff != "" {
			t.Errorf("%s's collection mark (-want +got):\n%s", name, diff)
		}
		if !slices.ContainsFunc(bindings.Attributes, func(attr resource.AttributeData) bool {
			return cmp.Equal(attr, resource.AttributeData{Name: resource.AccountAttribute, Column: "UserId", Type: resource.AttributeTypeString})
		}) {
			t.Errorf("%s's attributes = %+v, want held_account over UserId, of text", name, bindings.Attributes)
		}
		if reason, refused := fieldGateRefusal(res, field); !refused || reason != "the account column: it says whose row it is" {
			t.Errorf("fieldGateRefusal(%s.UserID) = %q, %v, want the account column's refusal", name, reason, refused)
		}
	}
	manifest := collectionBindings(run["Manifest"])
	if manifest.Account != nil || len(manifest.Attributes) != 0 {
		t.Errorf("Manifest's collection bindings = %+v, want no mark and no attribute", manifest)
	}

	r := &resourceGenerator{client: c}
	r.genRoutes = true
	byName, lists := r.namedRowKinds(slices.Collect(maps.Values(run)))
	field := run["SavedFilter"].fieldNamed("UserID")
	if row := r.namedRowOf(run["SavedFilter"], field, byName, lists); row != nil {
		t.Errorf("namedRowOf(SavedFilter.UserID) = %+v, want none: the request stamps the column", row)
	}
	unmarked := *field
	unmarked.IsAccountKey = false
	if row := r.namedRowOf(run["SavedFilter"], &unmarked, byName, lists); row == nil {
		t.Error("namedRowOf(SavedFilter.UserID unmarked) = nil: the fixture no longer shows what the mark leaves out")
	}

	for _, res := range run {
		for _, f := range res.Fields {
			f.typescriptType = "string"
		}
	}
	c.resources = []*resourceInfo{run["SavedFilter"], run["Manifest"]}
	g := &typescriptGenerator{client: c}
	out, err := g.generateTemplateOutput(typescriptResourcesTemplate, typescriptResourcesTemplate, tsResourcesData{
		File:      g,
		Resources: c.resources,
		GenPrefix: "zz_gen",
	})
	if err != nil {
		t.Fatalf("generateTemplateOutput() error = %v", err)
	}
	if got := strings.Count(string(out), "belongsToAccount: true,"); got != 1 || !strings.Contains(string(out), "route: 'saved-filters',") {
		t.Errorf("the metadata writes belongsToAccount %d time(s), want once, for SavedFilters:\n%s", got, out)
	}
	if _, after, _ := strings.Cut(string(out), "[Resources.SavedFilters]: {"); !strings.Contains(strings.SplitN(after, "[Resources.", 2)[0], "belongsToAccount: true,") {
		t.Errorf("SavedFilters' entry lacks belongsToAccount: true:\n%s", out)
	}
	// A save on a table whose rows each belong to one account is published like any other
	// table's, so its metadata says live: true beside belongsToAccount: true, from which the
	// browser keeps its pages plain unless they ask.
	for _, resource := range []string{"SavedFilters", "Manifests"} {
		_, after, _ := strings.Cut(string(out), "[Resources."+resource+"]: {")
		if !strings.Contains(strings.SplitN(after, "[Resources.", 2)[0], "live: true,") {
			t.Errorf("%s' entry lacks live: true:\n%s", resource, out)
		}
	}

	tree := run["CrewSessionUser"].DeleteTree
	if tree == nil {
		t.Fatal("the account has no description of its delete")
	}
	var taken []string
	for _, kind := range tree.Taken {
		if len(kind.Paths) != 1 || len(kind.Paths[0]) != 1 || !slices.Equal(kind.Paths[0][0].Columns, userStep.Columns) || kind.Paths[0][0].Table != userStep.Table {
			t.Errorf("the account's taken kind %s goes up by %v, want the account column", kind.Name, kind.Paths)
		}
		taken = append(taken, kind.Name)
	}
	slices.Sort(taken)
	if want := []string{"LooseFilter", "SavedFilter"}; !slices.Equal(taken, want) {
		t.Errorf("the account's taken kinds = %v, want %v", taken, want)
	}
}

// Test_belongsToAccount_refusals pins the places @belongsToAccount is refused, each in the
// sentence that says what to write.
func Test_belongsToAccount_refusals(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		records []string
		edit    func(map[string]*resourceInfo)
		wantErr string
	}{
		{
			name:    "a second field",
			records: []string{"SharedFilter"},
			wantErr: "@belongsToAccount on SharedFilter.OwnerID: SharedFilter.UserID says it already, and a row belongs to one account. Keep @belongsToAccount on the column that says whose row it is and remove the other.",
		},
		{
			name:    "a tenant's table",
			records: []string{"TenantFilter"},
			wantErr: "@belongsToAccount on TenantFilter.UserID: TenantFilter is a tenant's table (@permissionScope(domain)), and a row that belongs to an account is reached in every tenant. Take the tenant column and @permissionScope(domain) off TenantFilter, or remove @belongsToAccount: a role of the tenant can open each person's rows of a tenant's table with a condition on this column.",
		},
		{
			name:    "the tenant record",
			records: []string{"SavedFilter"},
			edit:    func(run map[string]*resourceInfo) { run["SavedFilter"].IsTenant = true },
			wantErr: "@belongsToAccount on SavedFilter.UserID: SavedFilter is the tenant record, and a tenant belongs to no one account. Remove @belongsToAccount.",
		},
		{
			name:    "a read-only table",
			records: []string{"SavedFilter"},
			edit:    func(run map[string]*resourceInfo) { run["SavedFilter"].EnumerationType = "FilterKind" },
			wantErr: "@belongsToAccount on SavedFilter.UserID: SavedFilter is a read-only table (@enumerate): nobody adds a row to it. Remove @belongsToAccount.",
		},
		{
			name:    "beside @deletedWith",
			records: []string{"WithFilter"},
			wantErr: "@belongsToAccount on WithFilter.UserID: the column also says @deletedWith. A row that belongs to an account goes with it already. Remove @deletedWith.",
		},
		{
			name:    "a conditions tag",
			records: []string{"FixedFilter"},
			wantErr: "@belongsToAccount fills the account column from the person who creates the row and never lets it change; remove the conditions tag — behavior is never stated twice",
		},
		{
			name:    "a default_create_fn tag",
			records: []string{"FilledFilter"},
			wantErr: "@belongsToAccount fills the account column from the person who creates the row; remove the default_create_fn tag — behavior is never stated twice",
		},
		{
			name:    "a column of the primary key",
			records: []string{"KeyedFilter"},
			wantErr: "@belongsToAccount on KeyedFilter.UserID: UserID is part of the table's primary key, and a row of a table that belongs to accounts is addressed by an id of its own. Give KeyedFilter a key that does not hold the account, and a unique index where each person may have one row of a kind.",
		},
		{
			name:    "a column that names a group",
			records: []string{"GroupFilter"},
			wantErr: "@belongsToAccount on GroupFilter.GroupID: GroupID names a group, and a row belongs to an account. Put @belongsToAccount on the column that names the account, or say @deletedWith here if the row should go with the group.",
		},
		{
			name:    "a column the schema holds to no account",
			records: []string{"LevelFilter"},
			wantErr: "@belongsToAccount on LevelFilter.UserID: the schema holds UserId to no account of an auth by a foreign key. @belongsToAccount goes on the column that names the account the row belongs to; add the foreign key to the key of the auth's users table, or remove @belongsToAccount.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, _, err := belongsToAccountRun(t, tt.records, tt.edit)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("the run = %v, want the refusal %q", err, tt.wantErr)
			}
		})
	}
}

// Test_rejectBelongsToAccount pins that a field of a kind with no rows of a table refuses
// @belongsToAccount, in the sentence that says where it goes, and that a struct with no
// such field passes.
func Test_rejectBelongsToAccount(t *testing.T) {
	t.Parallel()

	structs := fixtureStructs(loadFixture(t, "belongstoaccountfixture"))
	pStruct, annotations := scanFixtureStruct(t, structs, "SavedFilter")
	for _, what := range []string{"a view (@virtual)", "a computed resource (@computed)", "a method (@rpc)"} {
		want := "@belongsToAccount on SavedFilter.UserID: SavedFilter is " + what + ", and only a row of a table belongs to an account. Put @belongsToAccount on the column of the table's own @resource struct, or remove it."
		if err := rejectBelongsToAccount(pStruct, annotations, what); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("rejectBelongsToAccount(SavedFilter, %s) error = %v, want %q", what, err, want)
		}
	}
	pStruct, annotations = scanFixtureStruct(t, structs, "Manifest")
	if err := rejectBelongsToAccount(pStruct, annotations, "a view (@virtual)"); err != nil {
		t.Errorf("rejectBelongsToAccount(Manifest) error = %v, want none: a struct with no such field passes", err)
	}
}

// ownMarks is a kind of a description as Test_belongsToAccount_deletes reads it: its
// table and its marks.
type ownMarks struct {
	Table                               string
	Own, Trusted, AsCaller, WithinReach bool
}

// marksOf is each kind's marks, by table.
func marksOf(kinds []*deleteKind) []ownMarks {
	marks := make([]ownMarks, 0, len(kinds))
	for _, kind := range kinds {
		marks = append(marks, ownMarks{Table: kind.Table, Own: kind.Own, Trusted: kind.Trusted, AsCaller: kind.AsCaller, WithinReach: kind.WithinReach})
	}
	slices.SortFunc(marks, func(a, b ownMarks) int { return strings.Compare(a.Table, b.Table) })

	return marks
}

// waysOf is the ways up of the kind of table in kinds, none where kinds hold no such kind.
func waysOf(kinds []*deleteKind, table string) [][]deleteLink {
	i := slices.IndexFunc(kinds, func(kind *deleteKind) bool { return kind.Table == table })
	if i < 0 {
		return nil
	}

	return kinds[i].Paths
}

// takenEntries is each taken kind of a description's literal, by table: the text of its
// value from its Resource to its end.
func takenEntries(literal string) map[string]string {
	_, taken, _ := strings.Cut(literal, "Taken:")
	taken, _, _ = strings.Cut(taken, "RefusedBy:")
	taken, _, _ = strings.Cut(taken, "Under:")
	entries := make(map[string]string)
	for _, entry := range strings.Split(taken, "{\nResource: ")[1:] {
		table, _, _ := strings.Cut(strings.TrimPrefix(entry, `"`), `"`)
		entries[table] = entry
	}

	return entries
}

// Test_belongsToAccount_deletes pins the one rule the delete descriptions follow for a
// person's own table: its rows go with the account, with a group the table names and with a
// record that lists it, whoever deletes. In an account's and in a group's description the
// table's kind is Own, and so is a kind under it by its @deleteCascade; a person's own table
// that a record which is no person's own also takes stays Own, and a kind under a person's
// own table that also comes from such a record keeps the mark it would have without it. A
// second account column that says @deletedWith adds its way to the one kind. A record of the
// application's that lists the table in its @deleteCascade takes it Trusted, and the tenant
// record's delete takes it Trusted by its way through a tenant's record. A table that is no
// person's own keeps WithinReach and AsCaller, and two kinds of one table joined are Own only
// where both are, which is the rule for a kind under a person's own table. Written, an Own
// kind says Own alone; a kind of the description's own package marked Own is never armed;
// no Own kind asks its record's questions as a removal; and an account's description whose
// taken kinds are all Own names no tenants.
func Test_belongsToAccount_deletes(t *testing.T) {
	t.Parallel()

	c, run, err := belongsToAccountRun(t, []string{"ColumnedFilter", "FilterColumn", "GroupNote", "Board", "BoardPin", "CoFilter", "PlainNote"}, nil)
	if err != nil {
		t.Fatalf("belongsToAccountRun() error = %v", err)
	}
	account, group := run["CrewSessionUser"].DeleteTree, run["CrewGroup"].DeleteTree
	if account == nil || group == nil {
		t.Fatal("the account or the group has no description of its delete")
	}

	wantAccount := []ownMarks{
		{Table: "BoardPins", Own: true},
		{Table: "Boards", WithinReach: true},
		{Table: "CoFilters", Own: true},
		{Table: "ColumnedFilters", Own: true},
		{Table: "FilterColumns", Own: true},
		{Table: "GroupNotes", Own: true},
		{Table: "PlainNotes", WithinReach: true},
	}
	if diff := cmp.Diff(wantAccount, marksOf(account.Taken)); diff != "" {
		t.Errorf("the account's taken kinds (-want +got):\n%s", diff)
	}
	wantGroup := []ownMarks{
		{Table: "CrewGroupMembers", Trusted: true},
		{Table: "CrewGroupRoles", Trusted: true},
		{Table: "GroupNotes", Own: true},
		{Table: "PlainNotes", AsCaller: true},
	}
	if diff := cmp.Diff(wantGroup, marksOf(group.Taken)); diff != "" {
		t.Errorf("the group's taken kinds (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]ownMarks{{Table: "BoardPins", Trusted: true}}, marksOf(run["Board"].DeleteTree.Taken)); diff != "" {
		t.Errorf("the board's taken kinds (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]ownMarks{{Table: "FilterColumns"}}, marksOf(run["ColumnedFilter"].DeleteTree.Taken)); diff != "" {
		t.Errorf("the person's filter's taken kinds (-want +got):\n%s", diff)
	}

	user, owner := link("UserId", "CrewSessionUsers"), link("OwnerId", "CrewSessionUsers")
	for _, tt := range []struct {
		name  string
		kinds []*deleteKind
		table string
		want  [][]deleteLink
	}{
		{name: "the account's", kinds: account.Taken, table: "CoFilters", want: [][]deleteLink{{user}, {owner}}},
		{name: "the account's", kinds: account.Taken, table: "FilterColumns", want: [][]deleteLink{{link("FilterId", "ColumnedFilters"), user}}},
		{name: "the group's", kinds: group.Taken, table: "GroupNotes", want: [][]deleteLink{{link("GroupId", "CrewGroups")}}},
	} {
		if diff := cmp.Diff(tt.want, waysOf(tt.kinds, tt.table)); diff != "" {
			t.Errorf("the ways of %s %s (-want +got):\n%s", tt.name, tt.table, diff)
		}
	}

	for _, own := range [][2]bool{{true, false}, {false, true}, {true, true}} {
		kinds := addLibraryKind(nil, &deleteKind{Table: "BoardPins", Own: own[0]})
		kinds = addLibraryKind(kinds, &deleteKind{Table: "BoardPins", Own: own[1]})
		if want := own[0] && own[1]; len(kinds) != 1 || kinds[0].Own != want {
			t.Errorf("a kind marked Own %v joined by one marked Own %v: %d kinds, Own %v, want one, Own %v", own[0], own[1], len(kinds), kinds[0].Own, want)
		}
	}

	entries := takenEntries(run["CrewSessionUser"].DeleteTreeLiteral())
	for _, mark := range wantAccount {
		entry, ok := entries[mark.Table]
		if !ok {
			t.Errorf("the account's literal writes no taken kind %s", mark.Table)

			continue
		}
		written := ownMarks{
			Table: mark.Table, Own: strings.Contains(entry, "Own: true,"), Trusted: strings.Contains(entry, "Trusted: true,"),
			AsCaller: strings.Contains(entry, "AsCaller: true,"), WithinReach: strings.Contains(entry, "WithinReach: true,"),
		}
		if written != mark {
			t.Errorf("the account's literal writes %s with %+v, want %+v:\n%s", mark.Table, written, mark, entry)
		}
	}

	for _, rule := range []bool{false, true} {
		var b strings.Builder
		writeTakenRowsValue(&b, &deleteKind{Name: "ColumnedFilter", Rule: rule, Own: true})
		if got := b.String(); strings.Contains(got, "Enforce") || !strings.Contains(got, "*resource.Caller) {") || strings.Contains(got, "caller *resource.Caller") {
			t.Errorf("the rows of an Own kind with rule %v are written armed:\n%s", rule, got)
		}
	}

	r := &resourceGenerator{client: c}
	r.resources = slices.Collect(maps.Values(run))
	for _, name := range []string{"ColumnedFilter", "FilterColumn", "GroupNote", "PlainNote"} {
		run[name].subjectReadThroughs = []subjectReadThrough{{}}
	}
	r.attachSubjectKinds()
	for description, tree := range map[string]*deleteTree{"account": account, "group": group} {
		for _, kind := range tree.Taken {
			if want := kind.Table == "PlainNotes"; kind.Subject != want {
				t.Errorf("the %s's kind %s: Subject %v, want %v", description, kind.Table, kind.Subject, want)
			}
		}
	}

	if strings.Contains(run["CrewSessionUser"].DeleteTreeLiteral(), "Tenants:") {
		t.Error("the account's description names tenants with no tenant record")
	}
}

// Test_belongsToAccount_tenantDelete pins that the tenant record's delete takes a person's
// own table that names a tenant's record by a foreign key, Trusted, by its way through that
// record; that the account's description then names the tenants only where a taken kind
// of it is within reach, none where every one is Own.
func Test_belongsToAccount_tenantDelete(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name        string
		records     []string
		wantTenants bool
	}{
		{name: "every taken kind of the account is Own", records: []string{"Company", "Invoice", "Bookmark"}},
		{name: "a taken kind of the account is within reach", records: []string{"Company", "Invoice", "Bookmark", "PlainNote"}, wantTenants: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c, run, err := belongsToAccountRun(t, tt.records, func(run map[string]*resourceInfo) {
				company := run["Company"]
				company.IsTenant, company.DeleteTree = true, nil
			})
			if err != nil {
				t.Fatalf("belongsToAccountRun() error = %v", err)
			}
			var application []*resourceInfo
			for _, name := range tt.records {
				application = append(application, run[name])
			}
			if err := c.resolveDeleteTrees(application); err != nil {
				t.Fatalf("resolveDeleteTrees() error = %v", err)
			}
			tenant := run["Company"].DeleteTree
			if tenant == nil {
				t.Fatal("the tenant record has no description after resolveDeleteTrees()")
			}
			if diff := cmp.Diff([]ownMarks{{Table: "Bookmarks", Trusted: true}}, marksOf(slices.DeleteFunc(slices.Clone(tenant.Taken), func(kind *deleteKind) bool { return kind.Table != "Bookmarks" }))); diff != "" {
				t.Errorf("the tenant's kind of bookmarks (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff([][]deleteLink{{link("InvoiceId", "Invoices"), link("CompanyId", "Companies")}}, waysOf(tenant.Taken, "Bookmarks")); diff != "" {
				t.Errorf("the ways of the tenant's kind of bookmarks (-want +got):\n%s", diff)
			}

			want := `Tenants: &resource.DeleteTenants{Table: "Companies", Key: "Id", Name: "", Word: "company"},`
			if got := strings.Contains(run["CrewSessionUser"].DeleteTreeLiteral(), want); got != tt.wantTenants {
				t.Errorf("the account's description names the tenants: %v, want %v:\n%s", got, tt.wantTenants, run["CrewSessionUser"].DeleteTreeLiteral())
			}
		})
	}
}
