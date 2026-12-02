package generation

import (
	"go/ast"
	goparser "go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Test_prepareIdentity_policyChanges pins the store's writes of the permission store's
// table of changes: the declaration over the table, which serves no route, the four
// writes of a place's row, and each method that writes a permission row writing its
// place's row in the same transaction. A role, a role a person holds and a role a group
// holds write the place their row names; a group and a person's place in it where the
// group is kept; a role on a record its record's tenant. A group's delete writes every
// place the group has a row in, before the delete is buffered.
func Test_prepareIdentity_policyChanges(t *testing.T) { //nolint:paralleltest // t.Chdir: the working directory belongs to the whole process
	if !ownProcess(t) {
		return
	}

	// As Test_prepareIdentity: the working directory is the process's, no t.Parallel.
	t.Chdir(t.TempDir())

	writeResourcesPackage(t, "pkg/resources", map[string]string{"ships.go": voyageRecordSource})
	writeRoleFile(t, crewAuthPath, navigatorOnVoyages)
	writeRoleFile(t, membersAuthPath, deckhandOnNothing)
	if err := heldRecordsGenerator(t).prepareIdentity(); err != nil {
		t.Fatalf("prepareIdentity() error = %v", err)
	}

	assertContains(t, "the table's declaration", readIdentityFile(t, "internal/crewresources/crew_policy_changes.go"), squashEach([]string{
		"// @resource", "// @suppress(listHandler)", "// @suppress(readHandler)", "// @suppress(patchHandler)", "// @outlet(default)",
		"// CrewPolicyChange is one row of CrewPolicyChanges, the permission\n\t// store's table of changes",
		"CrewPolicyChange struct {",
		"Kind string `spanner:\"Kind\"`", "Axis string `spanner:\"Axis\"`", "DomainID string `spanner:\"DomainId\"`", "ChangedAt time.Time `spanner:\"ChangedAt\"`",
	}), nil)

	store := readIdentityFile(t, "crewidentity/store.go")
	assertContains(t, "the crew's writes of a place's row", store, squashEach([]string{
		// A place's row is created with the commit's timestamp, or takes it where it is
		// there.
		"func policyChanged(ctx context.Context, txn resource.ReadWriteTransaction, kind, axis, domain string) error {\n" +
			"\tcreate := crewresources.NewCrewPolicyChangeCreatePatch(kind, axis, domain).\n\t\tSetChangedAt(spanner.CommitTimestamp).\n\t\tOrSkip()",
		"if !create.RowSkipped() {\n\t\treturn nil\n\t}\n" +
			"\tupdate := crewresources.NewCrewPolicyChangeUpdatePatch(kind, axis, domain).\n\t\tSetChangedAt(spanner.CommitTimestamp)",
		// A record's place is its tenant's.
		"func policyChangedOnRecord(ctx context.Context, txn resource.ReadWriteTransaction, axis, domain string) error {\n" +
			"\ttenant := access.NewMembershipKey(accesstypes.DomainPolicyScope(accesstypes.Domain(domain)), \"\", \"\")\n\n" +
			"\treturn policyChanged(ctx, txn, tenant.Kind, axis, tenant.Domain)\n}",
		// A place in a group is where the group is kept.
		"func (s store) policyChangedWhereKept(ctx context.Context, txn resource.ReadWriteTransaction, id impulse.UUID) error {\n" +
			"\tgroup, found, err := s.Group(ctx, txn, id)\n\tif err != nil || !found {\n\t\treturn err\n\t}\n\n" +
			"\treturn policyChanged(ctx, txn, group.Kind, group.Axis, group.Domain)\n}",
		// A group's delete: where it is kept, each place it holds a role in, the tenant of
		// each record it holds a role on, each once; it answers how many it wrote, none for
		// a group that is gone.
		"func (s store) policyChangedOfGroup(ctx context.Context, txn resource.ReadWriteTransaction, id impulse.UUID) (int, error) {\n" +
			"\tgroup, found, err := s.Group(ctx, txn, id)\n\tif err != nil || !found {\n\t\treturn 0, err\n\t}",
		"roles, err := s.GroupRoles(ctx, txn, id)",
		"Where(crewresources.NewCrewRecordGroupRoleQueryClause().GroupID().Equal(id))",
		"if written[at] {\n\t\t\tcontinue\n\t\t}\n\t\twritten[at] = true\n\t\tif err := policyChanged(ctx, txn, at.kind, at.axis, at.domain); err != nil {\n\t\t\treturn 0, err\n\t\t}\n\t}\n\n\treturn len(written), nil\n}",
	}), nil)

	const keyPlace = "if err := policyChanged(ctx, txn, key.Kind, key.Axis, key.Domain); err != nil {"
	assertContains(t, "the crew's permission writes", store, squashEach([]string{
		// A membership: where it is created, where it goes, where its period is set.
		"return false, errors.Wrap(err, \"crewresources.CrewUserRoleCreatePatch.Buffer()\")\n\t}\n" +
			"\tif !patch.RowSkipped() {\n\t\t" + keyPlace + "\n\t\t\treturn false, err\n\t\t}\n\t}",
		"return errors.Wrap(err, \"crewresources.CrewUserRoleDeletePatch.Buffer()\")\n\t}\n\t" + keyPlace + "\n\t\treturn err\n\t}",
		"return errors.Wrap(err, \"crewresources.CrewUserRoleUpdatePatch.Buffer()\")\n\t}\n\t" + keyPlace + "\n\t\treturn err\n\t}",
		// A tenant's roles: the tenant, where one went.
		"if len(rolePatches) != 0 {\n\t\tif err := policyChanged(ctx, txn, at.Kind, at.Axis, at.Domain); err != nil {\n\t\t\treturn 0, err\n\t\t}\n\t}",
		// A group: where it is kept, as it is made; every place it has a row in, before
		// each remove of its delete is buffered.
		"return impulse.NilUUID, errors.Wrap(err, \"crewresources.CrewGroupCreatePatch.Buffer()\")\n\t}\n" +
			"\tif err := policyChanged(ctx, txn, group.Kind, group.Axis, group.Domain); err != nil {\n\t\treturn impulse.NilUUID, err\n\t}",
		// The group's own delete leaves room in every remove for the rows it wrote and for
		// what the rule writes beside it; the delete with its tenant leaves none, the
		// tenant's delete counting them in the group's cost.
		"func (s store) DeleteGroup(ctx context.Context, txn resource.ReadWriteTransaction, id impulse.UUID, everythingUnder bool, leaving int) (*resource.DeleteLeft, error) {",
		"places, err := s.policyChangedOfGroup(ctx, txn, id)\n\tif err != nil {\n\t\treturn nil, err\n\t}\n" +
			"\tpatch := crewresources.NewCrewGroupDeletePatch(id).DeleteAlso(groupDomainUsers{id: id}).Leaving(leaving + places*s.DeleteCosts().PolicyChange)\n",
		"func (s store) DeleteGroupWithTenant(ctx context.Context, txn resource.ReadWriteTransaction, id impulse.UUID) (*resource.DeleteLeft, error) {",
		"if _, err := s.policyChangedOfGroup(ctx, txn, id); err != nil {\n\t\treturn nil, err\n\t}\n" +
			"\tpatch := crewresources.NewCrewGroupDeletePatch(id).WithEverythingUnder().WithLibraryRowsAlone().DeleteAlso(groupDomainUsers{id: id})\n",
		// An account's delete leaves room in every remove for what the rule writes beside
		// it.
		"func (store) DeleteUser(ctx context.Context, txn resource.ReadWriteTransaction, id impulse.UUID, everythingUnder bool, leaving int) (*resource.DeleteLeft, error) {",
		"patch := crewresources.NewCrewSessionUserDeletePatch(id).Leaving(leaving)\n",
		// A place in a group: where the group is kept, where the place is created, where
		// it goes, where its period is set.
		"if patch.RowSkipped() {\n\t\treturn false, nil\n\t}\n" +
			"\tif err := s.policyChangedWhereKept(ctx, txn, id); err != nil {\n\t\treturn false, err\n\t}\n" +
			"\trows, err := s.placeDomainUsers(ctx, txn, id, key, accesstypes.Period{})",
		"func (s store) DeleteGroupMember(ctx context.Context, txn resource.ReadWriteTransaction, key *access.GroupMemberKey) error {",
		"return errors.Wrap(err, \"crewresources.CrewGroupMemberDeletePatch.Buffer()\")\n\t}\n" +
			"\tif err := s.policyChangedWhereKept(ctx, txn, id); err != nil {\n\t\treturn err\n\t}\n\n\treturn deletePlaceDomainUsers(ctx, txn, id, key.User)",
		"return errors.Wrap(err, \"crewresources.CrewGroupMemberUpdatePatch.Buffer()\")\n\t}\n" +
			"\tif err := s.policyChangedWhereKept(ctx, txn, id); err != nil {\n\t\treturn err\n\t}",
		// A group's role: the place it names, where it is created, where it goes, where its
		// period is set.
		"if patch.RowSkipped() {\n\t\treturn false, nil\n\t}\n\t" + keyPlace + "\n\t\treturn false, err\n\t}\n" +
			"\trows, err := s.groupRoleDomainUsers(ctx, txn, id, key, accesstypes.Period{})",
		"return errors.Wrap(err, \"crewresources.CrewGroupRoleDeletePatch.Buffer()\")\n\t}\n\t" + keyPlace + "\n\t\treturn err\n\t}",
		"return errors.Wrap(err, \"crewresources.CrewGroupRoleUpdatePatch.Buffer()\")\n\t}\n\t" + keyPlace + "\n\t\treturn err\n\t}",
		// What ended by itself: each membership's place, and where each place's group is
		// kept.
		"func (s store) RemoveEnded(ctx context.Context, txn resource.ReadWriteTransaction, memberships []access.MembershipKey, places []access.GroupMemberKey) error {",
		"if err := patch.Buffer(ctx, txn, eventsource.ProcessEvent(identity.EndedByItself)); err != nil {\n" +
			"\t\t\treturn errors.Wrap(err, \"crewresources.CrewUserRoleDeletePatch.Buffer()\")\n\t\t}\n\t\t" + keyPlace + "\n\t\t\treturn err\n\t\t}",
		"crewresources.NewCrewGroupMemberDeletePatch(id, string(place.User)).Buffer(ctx, txn, eventsource.ProcessEvent(identity.EndedByItself)); err != nil {\n" +
			"\t\t\treturn errors.Wrap(err, \"crewresources.CrewGroupMemberDeletePatch.Buffer()\")\n\t\t}\n" +
			"\t\tif err := s.policyChangedWhereKept(ctx, txn, id); err != nil {\n\t\t\treturn err\n\t\t}",
		// A role on a record, a person's or a group's: the record's tenant, first.
		"func (store) SetRecordMembership(ctx context.Context, txn resource.ReadWriteTransaction, key *access.RecordMembershipKey, period accesstypes.Period) error {\n" +
			"\tif err := policyChangedOnRecord(ctx, txn, key.Axis, key.Domain); err != nil {\n\t\treturn err\n\t}",
		"func (store) DeleteRecordMembership(ctx context.Context, txn resource.ReadWriteTransaction, key *access.RecordMembershipKey) error {\n" +
			"\tif err := policyChangedOnRecord(ctx, txn, key.Axis, key.Domain); err != nil {\n\t\treturn err\n\t}",
		"func (store) SetRecordGroupRole(ctx context.Context, txn resource.ReadWriteTransaction, key *access.RecordGroupRoleKey, period accesstypes.Period) error {\n" +
			"\tid, err := groupID(key.Group)\n\tif err != nil {\n\t\treturn err\n\t}\n" +
			"\tif err := policyChangedOnRecord(ctx, txn, key.Axis, key.Domain); err != nil {\n\t\treturn err\n\t}",
		"func (store) DeleteRecordGroupRole(ctx context.Context, txn resource.ReadWriteTransaction, key *access.RecordGroupRoleKey) error {\n" +
			"\tid, err := groupID(key.Group)\n\tif err != nil {\n\t\treturn err\n\t}\n" +
			"\tif err := policyChangedOnRecord(ctx, txn, key.Axis, key.Domain); err != nil {\n\t\treturn err\n\t}",
	}), nil)

	// The members keep no groups and hold no role on a record: their memberships write
	// their places, under their own table's declaration, and the writes of a group's and
	// a record's places are not there.
	assertContains(t, "the members' store", readIdentityFile(t, "membersidentity/store.go"), squashEach([]string{
		"create := membersresources.NewMembersPolicyChangeCreatePatch(kind, axis, domain).",
		"return errors.Wrap(err, \"membersresources.MembersUserRoleDeletePatch.Buffer()\")\n\t}\n\t" + keyPlace,
	}), []string{"policyChangedOnRecord", "policyChangedWhereKept", "policyChangedOfGroup"})
}

// Test_prepareIdentity_policyChanges_everyWrite holds the emitted stores to the rule
// whole: a function that buffers a patch of a permission table writes a place's row of
// the table of changes, through one of the four writes. A patch of the domain users, the
// table of changes or a table outside the permission store is not held to it.
func Test_prepareIdentity_policyChanges_everyWrite(t *testing.T) { //nolint:paralleltest // t.Chdir: the working directory belongs to the whole process
	if !ownProcess(t) {
		return
	}

	// As Test_prepareIdentity: the working directory is the process's, no t.Parallel.
	t.Chdir(t.TempDir())

	writeResourcesPackage(t, "pkg/resources", map[string]string{"ships.go": voyageRecordSource})
	writeRoleFile(t, crewAuthPath, navigatorOnVoyages)
	writeRoleFile(t, membersAuthPath, deckhandOnNothing)
	if err := heldRecordsGenerator(t).prepareIdentity(); err != nil {
		t.Fatalf("prepareIdentity() error = %v", err)
	}

	// excused are the functions that buffer a permission table's patch and write no
	// place's row, each with its reason.
	excused := map[string]string{
		// A group's description is not a permission: no rule reads it, and the
		// permission engine's rows of a group do not hold it.
		"DescribeGroup": "the description is read by no permission rule",
	}
	writes := []string{"policyChanged", "policyChangedOnRecord", "policyChangedWhereKept", "policyChangedOfGroup"}
	for _, auth := range []struct {
		file, resources, name string
	}{
		{file: "crewidentity/store.go", resources: "crewresources", name: "Crew"},
		{file: "membersidentity/store.go", resources: "membersresources", name: "Members"},
	} {
		var patches []string
		for _, declaration := range []string{"UserRole", "Role", "Group", "GroupMember", "GroupRole", "RecordUserRole", "RecordGroupRole"} {
			for _, patch := range []string{"CreatePatch", "UpdatePatch", "DeletePatch"} {
				patches = append(patches, "New"+auth.name+declaration+patch)
			}
		}
		source, err := os.ReadFile(filepath.Join("pkg", "identity", auth.file))
		if err != nil {
			t.Fatalf("os.ReadFile(%s) error = %v", auth.file, err)
		}
		file, err := goparser.ParseFile(token.NewFileSet(), auth.file, source, 0)
		if err != nil {
			t.Fatalf("parser.ParseFile(%s) error = %v", auth.file, err)
		}
		held := 0
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			var buffered string
			written := false
			ast.Inspect(fn.Body, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				switch fun := call.Fun.(type) {
				case *ast.SelectorExpr:
					if pkg, ok := fun.X.(*ast.Ident); ok && pkg.Name == auth.resources && slices.Contains(patches, fun.Sel.Name) && buffered == "" {
						buffered = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(strings.TrimPrefix(fun.Sel.Name, "New"), "CreatePatch"), "UpdatePatch"), "DeletePatch")
					}
					if slices.Contains(writes, fun.Sel.Name) {
						written = true
					}
				case *ast.Ident:
					if slices.Contains(writes, fun.Name) {
						written = true
					}
				}

				return true
			})
			if buffered == "" {
				continue
			}
			held++
			if _, ok := excused[fn.Name.Name]; ok {
				continue
			}
			if !written {
				t.Errorf("%s: %s buffers a %s patch and writes no changed row", auth.file, fn.Name.Name, buffered)
			}
		}
		if held == 0 {
			t.Errorf("%s: no function buffers a permission table's patch; the test reads nothing", auth.file)
		}
	}
}

// Test_prepareIdentity_policyChanges_schema pins that the table of changes comes with the
// memberships table: every write of a membership writes its place's row there.
func Test_prepareIdentity_policyChanges_schema(t *testing.T) {
	t.Parallel()

	tables := slices.DeleteFunc(slices.Concat(crewIdentityTables, membersIdentityTables), func(table string) bool {
		return table == "CrewPolicyChanges"
	})
	_, err := identityFixtureGenerator(t, tables...).identityInstances()
	want := `Auth("example.com/acme/beacon/pkg/auth/crew"): the schema holds one of CrewUserRoles and CrewPolicyChanges and not the other; ` +
		"they are the permission store's tables under the auth's prefix and are migrated together"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("identityInstances() error = %v, want one containing %q", err, want)
	}
}

// Test_identityDeleteCosts_policyChanges pins that the delete of a permission row through
// the store costs its place's row of the table of changes too, at what an update of the
// row's ChangedAt costs: the delete of a membership, a place in a group, a group's role, a
// role, a role on a record, a person's or a group's, and a group, whose delete writes the
// row of where it is kept. The rows outside the permission store do not. The row's own
// cost is PolicyChange, for the instance that holds the table of changes alone.
func Test_identityDeleteCosts_policyChanges(t *testing.T) {
	t.Parallel()

	tables := tenantCostTables()
	tables["CrewRecordUserRoles"] = tenantKindsTable("Axis", []indexMeta{indexOn("CrewRecordUserRolesByUserId", []string{"UserId"})})
	tables["CrewRecordGroupRoles"] = tenantKindsTable("Axis", []indexMeta{indexOn("CrewRecordGroupRolesByGroupId", []string{"GroupId"})})
	// The table's key is the place's three columns, and it has no index besides.
	tables["CrewPolicyChanges"] = &tableMetadata{
		Columns: map[string]columnMeta{
			"Kind":      {IsPrimaryKey: true, KeyOrdinalPosition: 1},
			"Axis":      {IsPrimaryKey: true, KeyOrdinalPosition: 2},
			"DomainId":  {IsPrimaryKey: true, KeyOrdinalPosition: 3},
			"ChangedAt": {},
		},
		Indexes: []indexMeta{{Name: "PRIMARY_KEY", PrimaryKey: true}},
	}
	c := &client{tableMap: tables}
	every := crewTablesInstance(t, identityUsers, identitySessions, identityMemberships, identityRoles, identityGroups, identityGroupMembers,
		identityGroupRoles, identityDomainUser, identityRecordUserRoles, identityRecordGroupRoles, identityPolicyChange)
	// The three columns of the key and ChangedAt.
	const change = " + 4"
	want := map[string]string{
		"PolicyChange":     "4",
		"Membership":       "resource.DeleteCost{IndexEntries: 1}.Mutations(0) + resource.DeleteCost{IndexEntries: 1}.Mutations(0)" + change,
		"Group":            "resource.DeleteCost{IndexEntries: 1}.Mutations(0)" + change,
		"GroupMember":      "resource.DeleteCost{IndexEntries: 2}.Mutations(0) + resource.DeleteCost{IndexEntries: 1}.Mutations(0)" + change,
		"GroupRole":        "resource.DeleteCost{IndexEntries: 1}.Mutations(0)" + change,
		"Role":             "resource.DeleteCost{IndexEntries: 0}.Mutations(0)" + change,
		"User":             "resource.DeleteCost{IndexEntries: 2}.Mutations(0)",
		"DomainUser":       "resource.DeleteCost{IndexEntries: 1}.Mutations(0)",
		"RecordMembership": "resource.DeleteCost{IndexEntries: 1}.Mutations(resource.ChangeRecordMutations()) + resource.DeleteCost{IndexEntries: 1}.Mutations(0)" + change,
		"RecordGroupRole":  "resource.DeleteCost{IndexEntries: 1}.Mutations(resource.ChangeRecordMutations())" + change,
	}
	got := map[string]string{}
	for _, cost := range c.identityDeleteCosts(every) {
		if cost.Field != "SessionEnd" {
			got[cost.Field] = cost.Cost
		}
	}
	for field, cost := range want {
		if got[field] != cost {
			t.Errorf("identityDeleteCosts() %s = %q, want %q", field, got[field], cost)
		}
	}
	if len(got) != len(want) {
		t.Errorf("identityDeleteCosts() fields = %v, want those of %v", got, want)
	}

	// An instance without the table of changes costs no row of it.
	without := crewTablesInstance(t, identityUsers, identitySessions, identityMemberships, identityRoles, identityGroups, identityGroupMembers,
		identityGroupRoles, identityDomainUser, identityRecordUserRoles, identityRecordGroupRoles)
	for _, cost := range c.identityDeleteCosts(without) {
		if cost.Field == "PolicyChange" {
			t.Errorf("identityDeleteCosts() of an instance without the table of changes = %q for PolicyChange, want no field", cost.Cost)
		}
	}
}
