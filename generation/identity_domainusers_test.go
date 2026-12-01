package generation

import "testing"

// Test_prepareIdentity_domainUsers pins the store's writes of the table of each domain's
// users: each method that writes a role or a role on a record buffers the person's row
// beside it, in the same transaction and worked out by the access package's rules, with
// the same shape of write: created unless it is there where the role is, its period set
// where the role's is, and its key deleted where the role is removed, an ended role by
// itself included.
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
			"\tif row, ok := access.DomainUserOf(*key, accesstypes.Period{}); ok {\n" +
			"\t\tif _, err := createDomainUser(ctx, txn, &row); err != nil {\n\t\t\treturn false, err\n\t\t}\n\t}\n\n\treturn !patch.RowSkipped(), nil",
		"return errors.Wrap(err, \"crewresources.CrewUserRoleUpdatePatch.Buffer()\")\n\t}\n" +
			"\tif row, ok := access.DomainUserOf(*key, period); ok {\n\t\treturn setDomainUser(ctx, txn, &row)\n\t}",
		"func (store) DeleteMembership(ctx context.Context, txn resource.ReadWriteTransaction, key *access.MembershipKey) error {\n" +
			"\tpatch := crewresources.NewCrewUserRoleDeletePatch(key.Kind, key.Axis, key.Domain, string(key.Role), string(key.User))\n" +
			"\tif err := patch.Buffer(ctx, txn); err != nil {\n\t\treturn errors.Wrap(err, \"crewresources.CrewUserRoleDeletePatch.Buffer()\")\n\t}\n" +
			"\tif row, ok := access.DomainUserOf(*key, accesstypes.Period{}); ok {\n\t\treturn deleteDomainUser(ctx, txn, &row)\n\t}",
		// A role that ended by itself takes its row with it.
		"if err := patch.Buffer(ctx, txn, eventsource.ProcessEvent(identity.EndedByItself)); err != nil {\n" +
			"\t\t\treturn errors.Wrap(err, \"crewresources.CrewUserRoleDeletePatch.Buffer()\")\n\t\t}\n" +
			"\t\tif row, ok := access.DomainUserOf(*key, accesstypes.Period{}); ok {\n" +
			"\t\t\tif err := deleteDomainUser(ctx, txn, &row); err != nil {\n\t\t\t\treturn err\n\t\t\t}\n\t\t}",
		// A role on a record: the row is written with the role's period, and goes with
		// the role.
		"func (store) SetRecordMembership(ctx context.Context, txn resource.ReadWriteTransaction, key *access.RecordMembershipKey, period accesstypes.Period) error {\n" +
			"\trow := access.DomainUserOnRecord(*key, period)\n\tif err := setDomainUser(ctx, txn, &row); err != nil {\n\t\treturn err\n\t}",
		"func (store) DeleteRecordMembership(ctx context.Context, txn resource.ReadWriteTransaction, key *access.RecordMembershipKey) error {\n" +
			"\trow := access.DomainUserOnRecord(*key, accesstypes.Period{})\n\tif err := deleteDomainUser(ctx, txn, &row); err != nil {\n\t\treturn err\n\t}",
	}), nil)

	// The members hold no role on a record: their roles write the rows, under their own
	// table's declaration.
	assertContains(t, "the members' store", readIdentityFile(t, "membersidentity/store.go"), squashEach([]string{
		"patch := membersresources.NewMembersDomainUserCreatePatch" + rowKey + ".",
		"if row, ok := access.DomainUserOf(*key, accesstypes.Period{}); ok {\n\t\tif _, err := createDomainUser(ctx, txn, &row); err != nil {",
		"if row, ok := access.DomainUserOf(*key, period); ok {\n\t\treturn setDomainUser(ctx, txn, &row)\n\t}",
	}), []string{"access.DomainUserOnRecord("})
}
