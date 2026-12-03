package generation

import "testing"

// Test_prepareIdentity_domainUsers pins the store's writes of the table of each domain's
// users: each method that writes a role, a role on a record, a place in a group or a
// group's role buffers the rows that follow it beside it, in the same transaction and
// worked out by the access package's rules, with the same shape of write: created unless
// there where the row they follow is, their period set where its is, and their keys
// deleted where it is removed, an ended role or place included. A place and a group's role
// read where the group is kept and, for a group kept for the whole application, its other
// rows; their removals read the group's rows by the index by group. A group's delete is
// handed the group's rows as a kind that counts none of them.
func Test_prepareIdentity_domainUsers(t *testing.T) {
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

	const rowKey = "(row.Kind, row.Axis, row.Domain, string(row.User), string(row.Group), string(row.Role), row.Resource, row.Record)"
	assertContains(t, "the crew's store", readIdentityFile(t, "crewidentity/store.go"), squashEach([]string{
		// The three writes of a row, by its key in the table's key order.
		"func createDomainUser(ctx context.Context, txn resource.ReadWriteTransaction, row *access.DomainUser) (bool, error) {\n" +
			"\tpatch := crewresources.NewCrewDomainUserCreatePatch" + rowKey + ".\n" +
			"\t\tSetStartsAt(row.Period.StartPtr()).\n\t\tSetEndsAt(row.Period.EndPtr()).\n\t\tOrSkip()",
		"func setDomainUser(ctx context.Context, txn resource.ReadWriteTransaction, row *access.DomainUser) error {\n" +
			"\tcreated, err := createDomainUser(ctx, txn, row)\n\tif err != nil || created {\n\t\treturn err\n\t}\n" +
			"\tpatch := crewresources.NewCrewDomainUserUpdatePatch" + rowKey + ".\n" +
			"\t\tSetStartsAt(row.Period.StartPtr()).\n\t\tSetEndsAt(row.Period.EndPtr())",
		"func deleteDomainUser(ctx context.Context, txn resource.ReadWriteTransaction, row *access.DomainUser) error {\n" +
			"\tpatch := crewresources.NewCrewDomainUserDeletePatch" + rowKey + "\n",
		// A role: the row is created with it, with no period until the role is given one,
		// takes the role's period, and goes with it. A role held across the application
		// has none.
		"return false, errors.Wrap(err, \"crewresources.CrewUserRoleCreatePatch.Buffer()\")\n\t}\n" +
			"\tif !patch.RowSkipped() {\n\t\tif err := policyChanged(ctx, txn, key.Kind, key.Axis, key.Domain); err != nil {\n\t\t\treturn false, err\n\t\t}\n\t}\n" +
			"\tif row, ok := access.DomainUserOf(key, accesstypes.Period{}); ok {\n" +
			"\t\tif _, err := createDomainUser(ctx, txn, &row); err != nil {\n\t\t\treturn false, err\n\t\t}\n\t}\n\n\treturn !patch.RowSkipped(), nil",
		"return errors.Wrap(err, \"crewresources.CrewUserRoleUpdatePatch.Buffer()\")\n\t}\n" +
			"\tif err := policyChanged(ctx, txn, key.Kind, key.Axis, key.Domain); err != nil {\n\t\treturn err\n\t}\n" +
			"\tif row, ok := access.DomainUserOf(key, period); ok {\n\t\treturn setDomainUser(ctx, txn, &row)\n\t}",
		"func (store) DeleteMembership(ctx context.Context, txn resource.ReadWriteTransaction, key *access.MembershipKey) error {\n" +
			"\tpatch := crewresources.NewCrewUserRoleDeletePatch(key.Kind, key.Axis, key.Domain, string(key.Role), string(key.User))\n" +
			"\tif err := patch.Buffer(ctx, txn); err != nil {\n\t\treturn errors.Wrap(err, \"crewresources.CrewUserRoleDeletePatch.Buffer()\")\n\t}\n" +
			"\tif err := policyChanged(ctx, txn, key.Kind, key.Axis, key.Domain); err != nil {\n\t\treturn err\n\t}\n" +
			"\tif row, ok := access.DomainUserOf(key, accesstypes.Period{}); ok {\n\t\treturn deleteDomainUser(ctx, txn, &row)\n\t}",
		// A role that ended by itself takes its row with it.
		"if err := patch.Buffer(ctx, txn, eventsource.ProcessEvent(identity.EndedByItself)); err != nil {\n" +
			"\t\t\treturn errors.Wrap(err, \"crewresources.CrewUserRoleDeletePatch.Buffer()\")\n\t\t}\n" +
			"\t\tif err := policyChanged(ctx, txn, key.Kind, key.Axis, key.Domain); err != nil {\n\t\t\treturn err\n\t\t}\n" +
			"\t\tif row, ok := access.DomainUserOf(key, accesstypes.Period{}); ok {\n" +
			"\t\t\tif err := deleteDomainUser(ctx, txn, &row); err != nil {\n\t\t\t\treturn err\n\t\t\t}\n\t\t}",
		// A role on a record: the row is written with the role's period, and goes with
		// the role.
		"func (store) SetRecordMembership(ctx context.Context, txn resource.ReadWriteTransaction, key *access.RecordMembershipKey, period accesstypes.Period) error {\n" +
			"\tif err := policyChangedOnRecord(ctx, txn, key.Axis, key.Domain); err != nil {\n\t\treturn err\n\t}\n" +
			"\trow := access.DomainUserOnRecord(key, period)\n\tif err := setDomainUser(ctx, txn, &row); err != nil {\n\t\treturn err\n\t}",
		"func (store) DeleteRecordMembership(ctx context.Context, txn resource.ReadWriteTransaction, key *access.RecordMembershipKey) error {\n" +
			"\tif err := policyChangedOnRecord(ctx, txn, key.Axis, key.Domain); err != nil {\n\t\treturn err\n\t}\n" +
			"\trow := access.DomainUserOnRecord(key, accesstypes.Period{})\n\tif err := deleteDomainUser(ctx, txn, &row); err != nil {\n\t\treturn err\n\t}",
	}), nil)

	assertContains(t, "the crew's groups", readIdentityFile(t, "crewidentity/store.go"), squashEach([]string{
		// Where the group is kept, and for a group of the whole application its places and
		// roles with their periods.
		"func keptForTheApplication(group *identity.Group) bool {\n\teverywhere := access.NewGroupRoleKey(\"\", accesstypes.GlobalPolicyScope(), \"\")\n\n\treturn group.Kind == everywhere.Kind\n}",
		"func (s store) groupKept(ctx context.Context, txn resource.ReadWriteTransaction, id impulse.UUID) (*identity.Group, *identity.GroupPeriods, bool, error) {\n" +
			"\tgroup, found, err := s.Group(ctx, txn, id)",
		"if keptForTheApplication(group) {\n\t\tif periods, err = s.GroupPeriods(ctx, txn, id); err != nil {",
		"return access.DomainUsersOfPlace(group.Kind, group.Axis, group.Domain, key, period, periods.Roles), nil",
		"return access.DomainUsersOfGroupRole(group.Kind, group.Axis, group.Domain, key, period, periods.Members), nil",
		// The group's rows, by the index by group, one person's where a user is named.
		"clause := crewresources.NewCrewDomainUserQueryClause().GroupID().Equal(id.String())\n\tif user != \"\" {\n\t\tclause = clause.And().UserID().Equal(string(user))\n\t}",
		// A place: its rows are created with it where it is created, take its period, and
		// go with it, an ended one too.
		"if patch.RowSkipped() {\n\t\treturn false, nil\n\t}\n" +
			"\tif err := s.policyChangedWhereKept(ctx, txn, id); err != nil {\n\t\treturn false, err\n\t}\n" +
			"\trows, err := s.placeDomainUsers(ctx, txn, id, key, accesstypes.Period{})\n\tif err != nil {\n\t\treturn false, err\n\t}\n" +
			"\tfor i := range rows {\n\t\tif err := setDomainUser(ctx, txn, &rows[i]); err != nil {\n\t\t\treturn false, err\n\t\t}\n\t}\n\n\treturn true, nil",
		"if err := crewresources.NewCrewGroupMemberDeletePatch(id, string(key.User)).Buffer(ctx, txn); err != nil {\n" +
			"\t\treturn errors.Wrap(err, \"crewresources.CrewGroupMemberDeletePatch.Buffer()\")\n\t}\n" +
			"\tif err := s.policyChangedWhereKept(ctx, txn, id); err != nil {\n\t\treturn err\n\t}\n\n\treturn deletePlaceDomainUsers(ctx, txn, id, key.User)",
		"return errors.Wrap(err, \"crewresources.CrewGroupMemberUpdatePatch.Buffer()\")\n\t}\n" +
			"\tif err := s.policyChangedWhereKept(ctx, txn, id); err != nil {\n\t\treturn err\n\t}\n" +
			"\trows, err := s.placeDomainUsers(ctx, txn, id, key, period)\n\tif err != nil {\n\t\treturn err\n\t}\n" +
			"\tfor i := range rows {\n\t\tif err := setDomainUser(ctx, txn, &rows[i]); err != nil {",
		"crewresources.NewCrewGroupMemberDeletePatch(id, string(place.User)).Buffer(ctx, txn, eventsource.ProcessEvent(identity.EndedByItself)); err != nil {\n" +
			"\t\t\treturn errors.Wrap(err, \"crewresources.CrewGroupMemberDeletePatch.Buffer()\")\n\t\t}\n" +
			"\t\tif err := s.policyChangedWhereKept(ctx, txn, id); err != nil {\n\t\t\treturn err\n\t\t}\n" +
			"\t\tif err := deletePlaceDomainUsers(ctx, txn, id, place.User); err != nil {",
		// A group's role: the same, with the group's members, and its removal takes the
		// group's rows that name it where it is held.
		"if patch.RowSkipped() {\n\t\treturn false, nil\n\t}\n" +
			"\tif err := policyChanged(ctx, txn, key.Kind, key.Axis, key.Domain); err != nil {\n\t\treturn false, err\n\t}\n" +
			"\trows, err := s.groupRoleDomainUsers(ctx, txn, id, key, accesstypes.Period{})\n\tif err != nil {\n\t\treturn false, err\n\t}\n" +
			"\tfor i := range rows {\n\t\tif err := setDomainUser(ctx, txn, &rows[i]); err != nil {\n\t\t\treturn false, err\n\t\t}\n\t}\n\n\treturn true, nil",
		"return errors.Wrap(err, \"crewresources.CrewGroupRoleUpdatePatch.Buffer()\")\n\t}\n" +
			"\tif err := policyChanged(ctx, txn, key.Kind, key.Axis, key.Domain); err != nil {\n\t\treturn err\n\t}\n" +
			"\trows, err := s.groupRoleDomainUsers(ctx, txn, id, key, period)",
		"func (s store) DeleteGroupRole(ctx context.Context, txn resource.ReadWriteTransaction, key *access.GroupRoleKey) error {",
		"group, found, err := s.Group(ctx, txn, id)\n\tif err != nil || !found || !keptForTheApplication(group) {\n\t\treturn err\n\t}\n" +
			"\trows, _, err := groupDomainUserRows(ctx, txn, id, \"\", -1)",
		"if row.Kind != key.Kind || row.Axis != key.Axis || row.Domain != key.Domain || row.Role != key.Role {\n\t\t\tcontinue\n\t\t}",
		// A group's delete is handed its rows, which count none, check nothing, and are
		// taken as many as fit, answering their cost and no rows.
		"patch := crewresources.NewCrewGroupDeletePatch(id).DeleteAlso(groupDomainUsers{id: id})",
		"patch := crewresources.NewCrewGroupDeletePatch(id).WithEverythingUnder().WithLibraryRowsAlone().DeleteAlso(groupDomainUsers{id: id})",
		"func (groupDomainUsers) Count(context.Context, resource.ReadWriteTransaction) (int64, error) {\n\treturn 0, nil\n}",
		"func (groupDomainUsers) Check(context.Context, resource.ReadWriteTransaction) error {\n\treturn nil\n}",
		"func (k groupDomainUsers) Take(ctx context.Context, txn resource.ReadWriteTransaction, budget int, _ ...eventsource.EventSource) (int64, int, bool, error) {\n" +
			"\tcost := store{}.DeleteCosts().DomainUser\n\theld, more, err := groupDomainUserRows(ctx, txn, k.id, \"\", budget/cost)",
		"if i > 0 && resource.DeleteRemoveOver(ctx) {\n\t\t\treturn 0, mutations, true, nil\n\t\t}",
		"return 0, mutations, more, nil",
		// What one row of the table costs, and a place with it.
		"DomainUser: resource.DeleteCost{IndexEntries: 0}.Mutations(0),",
	}), nil)

	// The members hold no role on a record: their roles write the rows, under their own
	// table's declaration.
	assertContains(t, "the members' store", readIdentityFile(t, "membersidentity/store.go"), squashEach([]string{
		"patch := membersresources.NewMembersDomainUserCreatePatch" + rowKey + ".",
		"if row, ok := access.DomainUserOf(key, accesstypes.Period{}); ok {\n\t\tif _, err := createDomainUser(ctx, txn, &row); err != nil {",
		"if row, ok := access.DomainUserOf(key, period); ok {\n\t\treturn setDomainUser(ctx, txn, &row)\n\t}",
	}), []string{"access.DomainUserOnRecord(", "groupDomainUsers", "keptForTheApplication"})
}
