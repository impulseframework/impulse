//go:build skipAuth

package integration

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"maps"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/civil"
	"cloud.google.com/go/spanner"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/access/accesstest"
	"github.com/impulseframework/impulse/accesstypes"
	"google.golang.org/grpc/codes"
)

// TestTenantDelete_aDeletedSectorTakesItsRolesAndInvitations proves a sector that is
// deleted leaves nothing of itself behind in either auth, on the served stack. The
// generated delete of the Sector record takes, as kinds of its own delete, what each
// auth holds for the sector: the roles people held in it, its groups with their members
// and roles, the custom role made in it with its grants, the invitations into it that
// still stood, which are withdrawn, and the accounts that were the sector's alone, all in
// the transaction that deletes the row, so nothing is left for a later sector to pick
// up. An account is the sector's alone where it held roles there and nowhere else, or
// where the sector's directory signs the person in and they hold nothing: it goes with
// its sign-in identities, and its sessions are ended, their rows left for the timed
// removal. A person who holds a role elsewhere stays, in the crew and among the members
// alike, and so does a person another sector's directory signs in. The sector is made
// the way every sector is, by an invitation: its founder, the first marshal, holds roles
// there alone and goes with it.
//
// The sector's directory goes with it in the same request, though the sector is
// directory only by then: nothing is turned off or removed first, the directory's
// removal leaves its change event, another sector's directory stands, and the directory
// is free for another sector, which the schema refused while Ember had it. The marshal,
// seated in Ember and in Anvil, signs in afterwards as before and reaches Anvil.
// Ember's rows go with it too: one in each of the tables that carry a sector's key (a
// wing, a hangar, a pass into it in the name of Ember's group, a mission, a consignment, a
// droid's report, a distress call and a relay of it), while the rows of the sectors
// beside it stand. The pass goes with the group too (@deletedWith), and is counted and
// taken once, as one of the sector's. And one in
// each of the eight tables that reach their sector through another row: a squadron in
// Ember's wing with a member, a ship in Ember's hangar with a refit and its task, a
// sortie of Ember's mission with an expense, and a document of that mission. The
// sector's delete takes each of them in code, through its kind's own delete, so a kind
// that keeps a change record keeps one of the row that went. Each such record carries
// Ember's key and the governor who sent the delete, and the sector's own earlier records
// stand as they were. The ship flew Ember's own
// sortie and the droid's report is of it: those two references say nothing of a delete,
// and hold nothing here, since what names the ship goes in the same transaction.
//
// A sector that is not disabled is not deleted: the remove is refused, saying to
// disable it first, and nothing is gone. A sector with rows under it is not deleted by
// a request that does not say so: the plain remove is answered with the question a
// person is asked first, which counts every kind of the sector's rows and of what the
// auths hold for it, for whoever may delete the sector, and nothing is gone. The request
// that goes ahead says it takes everything under the sector, with the token the question
// gave, in the session it was asked in: the remove that says so with no token, or with
// the token another person's question gave, is answered with the question again, and
// nothing is gone.
//
// No role the release ships deletes a sector, so the suite makes one that does: a custom
// role of the whole application holding Delete on Sectors, given to the governor.
//
// Demonstrates: tenancy.deleted-tenant.
func TestTenantDelete_aDeletedSectorTakesItsRolesAndInvitations(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	s := newServed(ctx, t)
	hq := newBrowser(t, s, consoleAPI)
	hq.signIn(ctx, "governor")
	marshal := newBrowser(t, s, consoleAPI)
	marshal.signIn(ctx, "marshal")

	const (
		closer          accesstypes.Role = "SectorCloser"
		watch           accesstypes.Role = "EmberWatch"
		hand            accesstypes.User = "emberhand"
		drifter         accesstypes.User = "ember-drifter"
		commuter        accesstypes.User = "ember-commuter"
		local           accesstypes.User = "ember-local"
		visitor         accesstypes.User = "ember-visitor"
		sectorsResource                  = accesstypes.Resource("Sectors")
	)
	crewManager, membersManager := s.access.UserManager(), s.members.UserManager()
	global := accesstypes.GlobalPolicyScope()
	if err := crewManager.AddRole(ctx, global, closer, "Closes a sector the fleet has left."); err != nil {
		t.Fatalf("access.UserManager.AddRole(%s) error = %v", closer, err)
	}
	if err := crewManager.AddRoleGrants(ctx, global, closer, access.GrantRow{Permission: accesstypes.Delete, Resource: sectorsResource}); err != nil {
		t.Fatalf("access.UserManager.AddRoleGrants(%s) error = %v", closer, err)
	}
	// The permission store names a person by the id of their account: the governor's and
	// the marshal's are the cast's fixed ids.
	governorUser, marshalUser := account(t, "governor"), account(t, "marshal")
	if err := crewManager.AddUserRoles(ctx, global, governorUser, closer); err != nil {
		t.Fatalf("access.UserManager.AddUserRoles(governor, %s) error = %v", closer, err)
	}
	if d := accesstest.Decision(ctx, t, s.access.ForUser(governorUser), accesstypes.GlobalScope(), accesstypes.Delete, sectorsResource, time.Now().Add(15*time.Second)); !d.IsGranted() {
		t.Fatalf("Delete on Sectors for the governor holding %s = %s, want granted before the sector is made", closer, d)
	}

	// Headquarters invites Ember's founder, whose first sign-in makes the sector and
	// seats them as its marshal.
	ember := foundSector(ctx, t, s, hq, "Ember", "Near frontier", "2226-10-20", "ember-founder")
	founderID := crewAccountID(ctx, t, hq, "ember-founder")
	founderUser := accesstypes.User(founderID)
	emberScope := accesstypes.DomainPolicyScope(accesstypes.Domain(ember))
	anvilScope := accesstypes.DomainPolicyScope(anvil)

	// The crew in Ember: the marshal of Anvil is given a role there; a person whose
	// account is there already is given a role there and holds one nowhere else; a
	// person Cinder's directory signs in is given a role there; an invitation into Ember
	// stands; a custom role is made in Ember; and a group of Ember's holds a role there,
	// with the marshal and the person seated in Ember alone in it.
	status, body := hq.Do(ctx, http.MethodPost, consoleAPI+"/assign-crew-role", []byte(`{"userId":"`+string(marshalUser)+`","role":"Pilot","domain":"`+ember+`"}`))
	assertStatus(t, status, http.StatusNoContent, body)
	handAddress := "hand@example.com"
	handID := s.seedCrewAccount(ctx, t, string(hand), &handAddress).String()
	handUser := accesstypes.User(handID)
	status, body = hq.Do(ctx, http.MethodPost, consoleAPI+"/assign-crew-role", []byte(`{"userId":"`+handID+`","role":"Cadet","domain":"`+ember+`"}`))
	assertStatus(t, status, http.StatusNoContent, body)
	visitorID := s.seedCrewAccount(ctx, t, string(visitor), nil).String()
	status, body = hq.Do(ctx, http.MethodPost, consoleAPI+"/assign-crew-role", []byte(`{"userId":"`+visitorID+`","role":"Cadet","domain":"`+ember+`"}`))
	assertStatus(t, status, http.StatusNoContent, body)
	status, body = hq.Do(ctx, http.MethodPost, sectorPath(ember, "create-crew-sector-group"), []byte(`{"name":"Ember watch","description":"Keeps Ember's lights on."}`))
	assertStatus(t, status, http.StatusOK, body)
	emberGroup := cell[string](t, decodeRow(t, body), "id")
	for _, member := range []string{string(marshalUser), handID} {
		status, body = hq.Do(ctx, http.MethodPost, sectorPath(ember, "add-crew-sector-group-member"), []byte(`{"groupId":"`+emberGroup+`","userId":"`+member+`"}`))
		assertStatus(t, status, http.StatusNoContent, body)
	}
	status, body = hq.Do(ctx, http.MethodPost, sectorPath(ember, "give-crew-sector-group-role"), []byte(`{"groupId":"`+emberGroup+`","role":"Cadet"}`))
	assertStatus(t, status, http.StatusNoContent, body)
	// What a sign-in left of each: an identity, under the fleet's own connection, which
	// is no sector's directory, or under Cinder's directory for the person it signs in,
	// and a session.
	founderSession := leftBySignIn(ctx, t, s, "ember-founder", founderID, "google", "fleet")
	handSession := leftBySignIn(ctx, t, s, hand, handID, "google", "fleet")
	visitorSession := leftBySignIn(ctx, t, s, visitor, visitorID, "google", "example")
	status, body = hq.Do(ctx, http.MethodPost, sectorPath(ember, "invite-crew-sector-user"), []byte(`{"email":"invited@example.com","roles":["Cadet"]}`))
	assertStatus(t, status, http.StatusOK, body)
	var invitation invited
	if err := json.Unmarshal(body, &invitation); err != nil || invitation.ID == "" {
		t.Fatalf("invite-crew-sector-user answered %s (%v), want the invitation's id", body, err)
	}
	if err := crewManager.AddRole(ctx, emberScope, watch, "Stands watch over Ember."); err != nil {
		t.Fatalf("access.UserManager.AddRole(%s) error = %v", watch, err)
	}

	// The members in Ember: the drifter holds the portal's role there and nowhere else,
	// the commuter holds it there and in Anvil, and an invitation into Ember stands.
	drifterID, commuterID, memberLink := newID(t), newID(t), newID(t)
	drifterUser, commuterUser := accesstypes.User(drifterID), accesstypes.User(commuterID)
	hash := sha256.Sum256([]byte(memberLink))
	if _, err := s.db.Apply(ctx, []*spanner.Mutation{
		spanner.Insert("MembersSessionUsers", []string{"Id", "Username", "CreatedAt"}, []any{drifterID, string(drifter), spanner.CommitTimestamp}),
		spanner.Insert("MembersSessionUsers", []string{"Id", "Username", "CreatedAt"}, []any{commuterID, string(commuter), spanner.CommitTimestamp}),
		spanner.InsertMap("MembersSessionMailLinks", map[string]any{
			"Id": memberLink, "TokenHash": hash[:], "Kind": "invitation", "Email": "member@example.com", "TenantId": ember,
			"RoleNames": []string{"ClientPortal"}, "CreatedAt": spanner.CommitTimestamp, "ExpiresAt": time.Now().Add(time.Hour),
		}),
	}); err != nil {
		t.Fatalf("writing the members: %v", err)
	}
	if err := membersManager.AddUserRoles(ctx, emberScope, drifterUser, "ClientPortal"); err != nil {
		t.Fatalf("access.UserManager.AddUserRoles(%s, Ember) error = %v", drifter, err)
	}
	if err := membersManager.AddUserRoles(ctx, emberScope, commuterUser, "ClientPortal"); err != nil {
		t.Fatalf("access.UserManager.AddUserRoles(%s, Ember) error = %v", commuter, err)
	}
	if err := membersManager.AddUserRoles(ctx, anvilScope, commuterUser, "ClientPortal"); err != nil {
		t.Fatalf("access.UserManager.AddUserRoles(%s, Anvil) error = %v", commuter, err)
	}

	// Before the delete, Ember holds what the suite gave it.
	if got := marshal.domains(ctx); !slices.Contains(got, ember) {
		t.Fatalf("the marshal's sectors once given a role in Ember = %v, want Ember among them", got)
	}
	if !crewAccountExists(t, s.db, handID) {
		t.Fatal("the person seated in Ember alone has no account")
	}
	if n := rowsWhere(ctx, t, s, "CrewGroupMembers", "GroupId", emberGroup) + rowsWhere(ctx, t, s, "CrewGroupRoles", "GroupId", emberGroup); n != 3 {
		t.Fatalf("Ember's group holds %d member(s) and role(s) before the delete, want the two members and the role", n)
	}
	for _, held := range []struct {
		name    string
		manager access.UserManager
		user    accesstypes.User
	}{
		{name: "Ember's founder, its first marshal", manager: crewManager, user: founderUser},
		{name: "the marshal", manager: crewManager, user: marshalUser},
		{name: "the person seated in Ember alone", manager: crewManager, user: handUser},
		{name: "the person Cinder's directory signs in", manager: crewManager, user: accesstypes.User(visitorID)},
		{name: "the drifter, a member", manager: membersManager, user: drifterUser},
		{name: "the commuter, a member", manager: membersManager, user: commuterUser},
	} {
		if roles := rolesHeldIn(ctx, t, held.manager, held.user, emberScope); len(roles) == 0 {
			t.Fatalf("%s holds no role in Ember before the delete, want one", held.name)
		}
	}

	if !hasRole(ctx, t, crewManager, emberScope, watch) {
		t.Fatalf("the custom role %s made in Ember does not exist before the delete", watch)
	}
	if readColumn[spanner.NullTime](ctx, t, s.db, "CrewSessionMailLinks", spanner.Key{invitation.ID}, "ConsumedAt").Valid {
		t.Fatal("the crew's invitation into Ember does not stand before the delete")
	}
	if readColumn[spanner.NullTime](ctx, t, s.db, "MembersSessionMailLinks", spanner.Key{memberLink}, "ConsumedAt").Valid {
		t.Fatal("the members' invitation into Ember does not stand before the delete")
	}

	// Ember is directory only by now, with an organization's directory, written here as
	// rows: what its marshal would have declared on the sector's Sign-in page. While
	// Ember has the directory no other sector takes it, which the schema holds.
	const entra = "6f2c1b7e-0000-4000-8000-0000000000e1"
	directoryRow := func(sector string) []*spanner.Mutation {
		return []*spanner.Mutation{spanner.Insert("SectorDirectories", []string{"Id", "SectorId", "Method", "Connection"}, []any{newID(t), sector, "azure", entra})}
	}
	if _, err := s.db.Apply(ctx, append(directoryRow(ember), spanner.Update("Sectors", []string{"Id", "DirectoryOnly"}, []any{ember, true}))); err != nil {
		t.Fatalf("making Ember directory only with a directory: %v", err)
	}
	if _, err := s.db.Apply(ctx, directoryRow(anvil)); spanner.ErrCode(err) != codes.AlreadyExists {
		t.Fatalf("giving Anvil the directory Ember has: err = %v, want the unique index to refuse it", err)
	}
	// A person Ember's directory signed in, who holds nothing: the account is Ember's
	// alone.
	localID := s.seedCrewAccount(ctx, t, string(local), nil).String()
	localSession := leftBySignIn(ctx, t, s, local, localID, "azure", entra)
	// Ember holds rows of its own by now, written here as rows: one in each table that
	// carries a sector's key, and one in each table that reaches its sector through
	// another row. The pass is into Ember's own hangar, in the name of Ember's group,
	// which it says it goes with (@deletedWith): the sector's delete takes it once, among
	// the sector's passes, before the group. The ship is in that hangar, flew the sortie of
	// Ember's mission, and is the one the droid read.
	emberWing, emberHangar, emberMission := newID(t), newID(t), newID(t)
	emberSquadron, emberShip, emberRefit, emberSortie := newID(t), newID(t), newID(t), newID(t)
	if _, err := s.db.Apply(ctx, []*spanner.Mutation{
		spanner.Insert("Wings", []string{"Id", "SectorId", "Name"}, []any{emberWing, ember, "Ember Wing"}),
		spanner.Insert("Hangars", []string{"Id", "SectorId", "Name", "Zone"}, []any{emberHangar, ember, "Ember Dock", "dock"}),
		spanner.Insert("HangarPasses", []string{"Id", "SectorId", "HangarId", "GroupId", "LevelId"}, []any{newID(t), ember, emberHangar, emberGroup, "visit"}),
		spanner.InsertMap("Missions", map[string]any{
			"Id": emberMission, "SectorId": ember, "ClientId": clientHalvardID, "KindId": "courier", "Title": "Ember's last run", "Hazard": 1,
			"Fee": *big.NewRat(100, 1), "Deadline": time.Now().Add(24 * time.Hour), "BookedByUserId": string(governorUser), "BookedByName": "governor", "StatusId": "open",
		}),
		spanner.InsertMap("Consignments", map[string]any{
			"Id": newID(t), "SectorId": ember, "ClientId": clientHalvardID, "BondCode": "EMBER-0001", "Description": "Ash samples", "Mass": 1.5, "ExpiresOn": civil.DateOf(time.Now().AddDate(0, 1, 0)),
		}),
		spanner.InsertMap("DistressCalls", map[string]any{
			"Id": newID(t), "SectorId": ember, "Summary": "Lights out in Ember", "Severity": 1, "CaseNumber": "EMBER-CASE-0001", "FiledByUserId": string(governorUser), "FiledByName": "governor",
		}),
		// A relay names its call by the case number, with no delete rule on that key: it
		// goes with the sector by its own key to it.
		spanner.InsertMap("DistressRelays", map[string]any{
			"Id": newID(t), "SectorId": ember, "CaseNumber": "EMBER-CASE-0001", "Message": "Ember has gone dark", "RelayedByName": "governor", "RelayedAt": spanner.CommitTimestamp,
		}),
		spanner.Insert("Squadrons", []string{"Id", "WingId", "Name"}, []any{emberSquadron, emberWing, "Cinderfall"}),
		spanner.Insert("SquadronMemberships", []string{"SquadronId", "UserId"}, []any{emberSquadron, string(marshalUser)}),
		spanner.Insert("Ships", []string{"Id", "HangarId", "ClassId", "Registry", "Name"}, []any{emberShip, emberHangar, shipClassKestrelID, "EMB-001", "Last Light"}),
		spanner.InsertMap("Refits", map[string]any{
			"Id": emberRefit, "ShipId": emberShip, "StatusId": "docked", "OpenedByUserId": string(governorUser), "OpenedByName": "governor",
		}),
		spanner.Insert("RefitTasks", []string{"Id", "TaskNumber", "Instructions"}, []any{emberRefit, 1, "Check the running lights"}),
		spanner.InsertMap("Sorties", map[string]any{
			"Id": emberSortie, "MissionId": emberMission, "ShipId": emberShip, "PilotUserId": string(marshalUser), "LaunchedAt": time.Now(),
		}),
		spanner.InsertMap("SortieExpenses", map[string]any{
			"Id": newID(t), "SortieId": emberSortie, "Category": "fuel", "Amount": *big.NewRat(50, 1),
		}),
		spanner.InsertMap("MissionDocuments", map[string]any{
			"Id": newID(t), "MissionId": emberMission, "Title": "Ember's manifest", "FileName": "manifest.txt", "ContentType": "text/plain", "Size": 0,
			"StoreKey": newID(t), "UploadedByUserId": string(governorUser), "UploadedByName": "governor", "UploadedAt": time.Now(), "Digest": make([]byte, sha256.Size),
		}),
		spanner.InsertMap("DroidReports", map[string]any{
			"Id": newID(t), "SectorId": ember, "ShipId": emberShip, "Subsystem": "hull", "Reading": 0.5, "RecordedAt": time.Now(),
		}),
	}); err != nil {
		t.Fatalf("writing Ember's rows: %v", err)
	}
	rowsBefore := map[string]int64{}
	for _, table := range sectorKeyedTables {
		if n := sectorRows(ctx, t, s, table, ember); n != 1 {
			t.Fatalf("%s holds %d row(s) of Ember before the delete, want the one written", table, n)
		}
		rowsBefore[table] = sectorRows(ctx, t, s, table, "")
	}
	// Each row that reaches Ember through another row, by the table, the column and
	// the value that finds it.
	throughEmber := []struct{ table, column, value string }{
		{"Squadrons", "Id", emberSquadron},
		{"SquadronMemberships", "SquadronId", emberSquadron},
		{"Ships", "Id", emberShip},
		{"Refits", "Id", emberRefit},
		{"RefitTasks", "Id", emberRefit},
		{"Sorties", "Id", emberSortie},
		{"SortieExpenses", "SortieId", emberSortie},
		{"MissionDocuments", "MissionId", emberMission},
	}
	throughBefore := map[string]int64{}
	for _, row := range throughEmber {
		if n := rowsWhere(ctx, t, s, row.table, row.column, row.value); n != 1 {
			t.Fatalf("%s holds %d row(s) of Ember before the delete, want the one written", row.table, n)
		}
		throughBefore[row.table] = rowsWhere(ctx, t, s, row.table, "", "")
	}
	directoriesBefore := sectorDirectoryRows(ctx, t, s, "")
	// The kinds of Ember's rows that keep a change record, each with one row of Ember's.
	tracked := []string{"SectorDirectories", "Missions", "Ships", "Refits"}
	eventsBefore := changeEvents(ctx, t, s, tracked...)
	// nothingGone fails the test unless Ember, its directory and each of its rows stand
	// after the refused request, and no change event was written.
	nothingGone := func(after string) {
		t.Helper()
		if n := rowsWhere(ctx, t, s, "Sectors", "Id", ember); n != 1 {
			t.Fatalf("Sectors holds %d row(s) of Ember after %s, want the one: a refused delete deletes nothing", n, after)
		}
		if n := sectorDirectoryRows(ctx, t, s, ember); n != 1 {
			t.Errorf("Ember's directory after %s: %d row(s), want the one", after, n)
		}
		for _, table := range sectorKeyedTables {
			if n := sectorRows(ctx, t, s, table, ember); n != 1 {
				t.Errorf("%s holds %d row(s) of Ember after %s, want the one written", table, n, after)
			}
		}
		for _, row := range throughEmber {
			if n := rowsWhere(ctx, t, s, row.table, row.column, row.value); n != 1 {
				t.Errorf("%s holds %d row(s) of Ember after %s, want the one written", row.table, n, after)
			}
		}
		if events := changeEvents(ctx, t, s, tracked...); !maps.Equal(events, eventsBefore) {
			t.Errorf("change events after %s: %v, want %v: nothing was deleted", after, events, eventsBefore)
		}
		if n := rowsWhere(ctx, t, s, "CrewGroups", "Id", emberGroup); n != 1 {
			t.Errorf("Ember's group after %s: %d row(s), want the one", after, n)
		}
		for _, id := range []string{founderID, handID, localID, visitorID} {
			if !crewAccountExists(t, s.db, id) {
				t.Errorf("the account %s is gone after %s, want it standing", id, after)
			}
		}
		for _, session := range []string{founderSession, handSession, localSession, visitorSession} {
			if n := rowsWhere(ctx, t, s, "CrewSessions", "Id", session); n != 1 || readColumn[bool](ctx, t, s.db, "CrewSessions", spanner.Key{session}, "Expired") {
				t.Errorf("the session %s after %s is ended or gone, want it standing", session, after)
			}
		}
	}

	// A sector that is not disabled is not deleted, whether or not the request says it
	// takes what is under the sector: each is refused, saying to disable it first.
	remove := []byte(`[{"op":"remove","path":"/sectors/` + ember + `"}]`)
	everythingUnder := []byte(`[{"op":"remove","path":"/sectors/` + ember + `","value":{"everythingUnder":true}}]`)
	const disableFirst = "Disable this sector before deleting it."
	for _, refused := range []struct {
		name string
		body []byte
	}{
		{name: "the plain remove", body: remove},
		{name: "the remove that says it takes everything under the sector", body: everythingUnder},
	} {
		status, body = hq.Do(ctx, http.MethodPatch, consoleAPI+"/resources", refused.body)
		assertStatus(t, status, http.StatusConflict, body)
		if got := refusalMessage(t, body); got != disableFirst {
			t.Errorf("%s of Ember while it is not disabled: the refusal = %q, want %q", refused.name, got, disableFirst)
		}
		nothingGone(refused.name + " of a sector that is not disabled")
	}
	// Ember is disabled, by the record's update, by the governor, who holds
	// Headquarters.
	setSectorDisabled(ctx, t, hq, ember, true)

	// A request that does not say it takes what is under the sector is asked the
	// question, and nothing is gone: not the sector, not its directory, not a row.
	//
	// The question counts every kind of the sector's rows, and then what the two auths
	// hold for it, for whoever may delete the sector, whatever they may list there: one
	// of each of Ember's rows, the kind nearest the sector first, a droid's report among
	// them; the four accounts that were Ember's alone (its founder's, the person's seated
	// there alone, the one its directory signed in, and the drifter's among the members);
	// the six roles held in it; its group; its custom role; and the crew's invitation
	// and the members'. The governor, a super administrator, is asked it.
	status, body = hq.Do(ctx, http.MethodPatch, consoleAPI+"/resources", remove)
	assertStatus(t, status, http.StatusPreconditionRequired, body)
	const counted = "Delete this sector and everything under it: 1 consignment, 1 distress call, 1 hangar, 1 sector directory, " +
		"1 wing, 1 distress relay, 1 ship, 1 squadron, 1 droid report, 1 hangar pass, 1 mission, 1 refit, " +
		"1 squadron membership, 1 mission document, 1 refit task, 1 sortie, 1 sortie expense, " +
		"4 accounts, 6 roles held, 1 group, 1 custom role, 2 invitations. This can't be undone."
	if got := refusalMessage(t, body); got != counted {
		t.Errorf("the governor's question = %q, want %q", got, counted)
	}
	token := deleteToken(t, body)
	// So is a person who may list none of the sector's kinds there: the deckhand, given
	// the closing role, may delete the sector, and holds no role in Ember or in every
	// sector.
	deckhand := newBrowser(t, s, consoleAPI)
	deckhand.signIn(ctx, "deckhand")
	deckhandUser := account(t, "deckhand")
	if err := crewManager.AddUserRoles(ctx, global, deckhandUser, closer); err != nil {
		t.Fatalf("access.UserManager.AddUserRoles(deckhand, %s) error = %v", closer, err)
	}
	if d := accesstest.Decision(ctx, t, s.access.ForUser(deckhandUser), accesstypes.GlobalScope(), accesstypes.Delete, sectorsResource, time.Now().Add(15*time.Second)); !d.IsGranted() {
		t.Fatalf("Delete on Sectors for the deckhand holding %s = %s, want granted before the question", closer, d)
	}
	status, body = deckhand.Do(ctx, http.MethodPatch, consoleAPI+"/resources", remove)
	assertStatus(t, status, http.StatusPreconditionRequired, body)
	if got := refusalMessage(t, body); got != counted {
		t.Errorf("the deckhand's question = %q, want %q", got, counted)
	}
	deckhandToken := deleteToken(t, body)
	nothingGone("the question")

	// The remove that says it takes everything under the sector goes ahead only on the
	// token the governor's own question gave: with none, and with the deckhand's, it is
	// answered with the question again, and nothing is gone.
	onToken := func(token string) []byte {
		return []byte(`[{"op":"remove","path":"/sectors/` + ember + `","value":{"everythingUnder":true,"token":"` + token + `"}}]`)
	}
	for _, asked := range []struct {
		name string
		body []byte
	}{
		{name: "the remove that says so with no token", body: everythingUnder},
		{name: "the remove that says so on the deckhand's token", body: onToken(deckhandToken)},
	} {
		status, body = hq.Do(ctx, http.MethodPatch, consoleAPI+"/resources", asked.body)
		assertStatus(t, status, http.StatusPreconditionRequired, body)
		if got := refusalMessage(t, body); got != counted {
			t.Errorf("%s: the answer = %q, want the question %q", asked.name, got, counted)
		}
		nothingGone(asked.name)
	}

	// One request that says so on the question's token, with nothing before it but the
	// disable: directory only is not turned off and the directory is not removed first.
	status, body = hq.Do(ctx, http.MethodPatch, consoleAPI+"/resources", onToken(token))
	assertStatus(t, status, http.StatusOK, body)

	// The directory went with the sector and every other sector's directory stands.
	if n := sectorDirectoryRows(ctx, t, s, ember); n != 0 {
		t.Errorf("Ember's directory after the delete: %d row(s), want none: the directory goes with its sector", n)
	}
	if n := sectorDirectoryRows(ctx, t, s, ""); n != directoriesBefore-1 {
		t.Errorf("SectorDirectories holds %d row(s) after the delete, want %d: Ember's alone is gone", n, directoriesBefore-1)
	}
	// Each row of a kind that keeps a change record left one, the directory's among
	// them: the sector's delete took the row through its kind's own delete.
	eventsAfter := changeEvents(ctx, t, s, tracked...)
	for _, table := range tracked {
		if eventsAfter[table] != eventsBefore[table]+1 {
			t.Errorf("change events of %s: %d before the delete and %d after, want one more: the removal of Ember's row is in the audit", table, eventsBefore[table], eventsAfter[table])
		}
	}
	// The record of each row's removal carries Ember's key, the ship's and the refit's,
	// which reach it through a parent the same delete took, among them, and the governor
	// who sent the delete.
	for _, row := range []struct{ table, id string }{{"Missions", emberMission}, {"Ships", emberShip}, {"Refits", emberRefit}} {
		records := rowChangeRecords(ctx, t, s, row.table, row.id)
		if len(records) != 1 {
			t.Errorf("%s %s has %d change record(s) after the sector's delete, want %d", row.table, row.id, len(records), 1)

			continue
		}
		record := records[0]
		if record.tenant.StringVal != ember {
			t.Errorf("the change record of the delete of %s %s carries the tenant %q, want Ember's key: a row that goes with its sector is still recorded as the sector's", row.table, row.id, record.tenant.StringVal)
		}
		if record.who.Operation != "delete" || record.who.ActorUsername.StringVal != "governor" || !record.who.SessionID.Valid {
			t.Errorf("the change record of %s %s is a %q by %q (session set %t), want a delete by the governor in his session", row.table, row.id, record.who.Operation, record.who.ActorUsername.StringVal, record.who.SessionID.Valid)
		}
	}
	// The sector's own history stands: the founding and the disabling, and the delete,
	// each with Ember's key.
	sectorRecords := rowChangeRecords(ctx, t, s, "Sectors", ember)
	if len(sectorRecords) < 3 {
		t.Errorf("%s %s has %d change record(s) after the sector's delete, want %d", "Sectors", ember, len(sectorRecords), 3)
	}
	for i, record := range sectorRecords {
		if record.tenant.StringVal != ember {
			t.Errorf("the sector's own history after its delete: record %d carries the tenant %q, want Ember's key on every record, the earlier ones among them", i, record.tenant.StringVal)
		}
	}
	if n := len(sectorRecords); n > 0 && (sectorRecords[n-1].who.Operation != "delete" || sectorRecords[n-1].who.ActorUsername.StringVal != "governor") {
		t.Errorf("the sector's newest record is a %q by %q, want a delete by the governor", sectorRecords[n-1].who.Operation, sectorRecords[n-1].who.ActorUsername.StringVal)
	}
	// Ember's rows went with it, in every table that carries a sector's key, and the rows
	// of the sectors beside it stand.
	for _, table := range sectorKeyedTables {
		if n := sectorRows(ctx, t, s, table, ember); n != 0 {
			t.Errorf("%s holds %d row(s) of Ember after the delete, want none: a sector's rows go with it", table, n)
		}
		if n := sectorRows(ctx, t, s, table, ""); n != rowsBefore[table]-1 {
			t.Errorf("%s holds %d row(s) after the delete, want %d: Ember's alone is gone", table, n, rowsBefore[table]-1)
		}
	}
	// So did the rows that reach Ember through another row, each through its kind's own
	// delete, and the rows of the same tables that are other sectors' stand.
	for _, row := range throughEmber {
		if n := rowsWhere(ctx, t, s, row.table, row.column, row.value); n != 0 {
			t.Errorf("%s holds %d row(s) of Ember after the delete, want none: a row that reaches its sector through another row goes with the sector", row.table, n)
		}
		if n := rowsWhere(ctx, t, s, row.table, "", ""); n != throughBefore[row.table]-1 {
			t.Errorf("%s holds %d row(s) after the delete, want %d: Ember's alone is gone", row.table, n, throughBefore[row.table]-1)
		}
	}
	// The directory is free for another sector.
	if _, err := s.db.Apply(ctx, directoryRow(anvil)); err != nil {
		t.Errorf("giving Anvil the directory Ember had: %v, want it free once Ember is deleted", err)
	}
	// The marshal signs in as before and reaches Anvil.
	again := newBrowser(t, s, consoleAPI)
	again.signIn(ctx, "marshal")
	if got := again.domains(ctx); !slices.Equal(got, []string{anvil}) {
		t.Errorf("the marshal's sectors at a sign-in after Ember is deleted = %v, want Anvil alone", got)
	}

	// Gone at once, for the governor and for the marshal alike.
	for name, b := range map[string]*browser{"the governor": hq, "the marshal": marshal} {
		if status, body := b.Do(ctx, http.MethodGet, sectorPath(ember, "missions"), nil); status != http.StatusNotFound {
			t.Errorf("GET Ember's missions as %s after the sector is deleted: status %d, want 404: %s", name, status, body)
		}
	}
	if got := marshal.domains(ctx); !slices.Equal(got, []string{anvil}) {
		t.Errorf("the marshal's sectors after Ember is deleted = %v, want Anvil alone", got)
	}

	// Neither auth's permission store holds a role in the deleted sector: not the
	// founder's, not the marshal's, not the person's who was created there, and not
	// the members'.
	for _, gone := range []struct {
		name    string
		manager access.UserManager
		user    accesstypes.User
	}{
		{name: "the crew's store, for Ember's founder", manager: crewManager, user: founderUser},
		{name: "the crew's store, for the marshal", manager: crewManager, user: marshalUser},
		{name: "the crew's store, for the person seated in Ember alone", manager: crewManager, user: handUser},
		{name: "the members' store, for the drifter", manager: membersManager, user: drifterUser},
		{name: "the members' store, for the commuter", manager: membersManager, user: commuterUser},
	} {
		if roles := rolesHeldIn(ctx, t, gone.manager, gone.user, emberScope); len(roles) != 0 {
			t.Errorf("%s holds %v in the deleted sector, want none", gone.name, roles)
		}
	}
	// The custom role made in Ember went with it.
	if hasRole(ctx, t, crewManager, emberScope, watch) {
		t.Errorf("the custom role %s made in Ember still exists, want it deleted with the sector", watch)
	}
	// So did Ember's group, with its members and its role.
	for _, table := range []struct{ name, column string }{{"CrewGroups", "Id"}, {"CrewGroupMembers", "GroupId"}, {"CrewGroupRoles", "GroupId"}} {
		if n := rowsWhere(ctx, t, s, table.name, table.column, emberGroup); n != 0 {
			t.Errorf("%s holds %d row(s) of Ember's group after the delete, want none", table.name, n)
		}
	}

	// A person who holds a role elsewhere stays, with that role, and so does the person
	// Cinder's directory signs in, with the identity and the session, holding nothing in
	// Ember.
	if got := crewHolds(t, s.db, "marshal"); !slices.Contains(got, "domain/"+anvil+" SectorMarshal") {
		t.Errorf("the marshal holds %v after the delete, want Anvil's marshal role kept", got)
	}
	if !crewAccountExists(t, s.db, visitorID) {
		t.Error("the account of the person Cinder's directory signs in is gone, want it standing: Cinder manages it")
	}
	if got := crewHolds(t, s.db, string(visitor)); len(got) != 0 {
		t.Errorf("the person Cinder's directory signs in holds %v after the delete, want nothing", got)
	}
	if n := rowsWhere(ctx, t, s, "CrewSessionIdentities", "UserId", visitorID); n != 1 {
		t.Errorf("the person Cinder's directory signs in has %d sign-in identities after the delete, want the one", n)
	}
	if n := rowsWhere(ctx, t, s, "CrewSessions", "Id", visitorSession); n != 1 || readColumn[bool](ctx, t, s.db, "CrewSessions", spanner.Key{visitorSession}, "Expired") {
		t.Error("the session of the person Cinder's directory signs in is ended or gone after the delete, want it standing")
	}
	// The accounts that were Ember's alone are gone with their sign-in identities: its
	// founder's, the person's seated in Ember alone, and the one Ember's directory signed
	// in, who held nothing. Their sessions are ended, and the sessions' rows stand until
	// the timed removal takes them.
	for _, gone := range []struct{ name, id, session string }{
		{name: "Ember's founder", id: founderID, session: founderSession},
		{name: "the person seated in Ember alone", id: handID, session: handSession},
		{name: "the person Ember's directory signed in", id: localID, session: localSession},
	} {
		if crewAccountExists(t, s.db, gone.id) {
			t.Errorf("the account of %s still exists, want it deleted with the sector: it was Ember's alone", gone.name)
		}
		if n := rowsWhere(ctx, t, s, "CrewSessionIdentities", "UserId", gone.id); n != 0 {
			t.Errorf("%s has %d sign-in identities after the delete, want none: they go with the account", gone.name, n)
		}
		if n := rowsWhere(ctx, t, s, "CrewSessions", "Id", gone.session); n != 1 {
			t.Errorf("%s's session: %d row(s) after the delete, want the row left for the timed removal", gone.name, n)
		} else if !readColumn[bool](ctx, t, s.db, "CrewSessions", spanner.Key{gone.session}, "Expired") {
			t.Errorf("%s's session is not ended after the account was deleted", gone.name)
		}
	}
	if got := rolesHeldIn(ctx, t, membersManager, commuterUser, anvilScope); !slices.Equal(got, []accesstypes.Role{"ClientPortal"}) {
		t.Errorf("the commuter holds %v in Anvil after the delete, want ClientPortal kept", got)
	}
	if _, err := s.db.Single().ReadRow(ctx, "MembersSessionUsers", spanner.Key{commuterID}, []string{"Id"}); err != nil {
		t.Errorf("the commuter's account after the delete: %v, want it kept: the commuter holds a role in Anvil", err)
	}
	if _, err := s.db.Single().ReadRow(ctx, "MembersSessionUsers", spanner.Key{drifterID}, []string{"Id"}); spanner.ErrCode(err) != codes.NotFound {
		t.Errorf("the account of the member who held roles in Ember alone: err = %v, want not found: it was Ember's alone", err)
	}

	// The invitations into Ember are withdrawn, the crew's and the members': each link
	// is consumed.
	if !readColumn[spanner.NullTime](ctx, t, s.db, "CrewSessionMailLinks", spanner.Key{invitation.ID}, "ConsumedAt").Valid {
		t.Error("the crew's invitation into the deleted sector still stands, want it withdrawn")
	}
	if !readColumn[spanner.NullTime](ctx, t, s.db, "MembersSessionMailLinks", spanner.Key{memberLink}, "ConsumedAt").Valid {
		t.Error("the members' invitation into the deleted sector still stands, want it withdrawn")
	}
}

// TestTenantDelete_theAccountsThatGoAndThatStay proves, on the served stack, which
// accounts a sector's delete takes from the one read of the sector's people, in the two
// cases the test above does not hold: a person whose one place in the sector is in a
// group kept there, and a person who holds a role there with two live sessions and a
// sign-in identity. Each is the sector's alone and goes with it, as its founder does: the
// question counts the three accounts and the delete takes each. Both live sessions are
// ended, their rows left for the timed removal, and the sign-in identity goes with the
// account. The test above holds the other cases: a person who holds a role in the sector
// alone goes, one who holds a role in another sector stays and keeps it, one another
// sector's directory signs in stays, and one the sector's own directory signs in, who
// holds nothing, goes.
func TestTenantDelete_theAccountsThatGoAndThatStay(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	s := newServed(ctx, t)
	hq := newBrowser(t, s, consoleAPI)
	hq.signIn(ctx, "governor")

	const (
		closer          accesstypes.Role = "SectorCloser"
		rostered        accesstypes.User = "kiln-rostered"
		stoker          accesstypes.User = "kiln-stoker"
		sectorsResource                  = accesstypes.Resource("Sectors")
	)
	// No role the release ships deletes a sector: the governor is given one that does, as
	// in the test above.
	crewManager := s.access.UserManager()
	global := accesstypes.GlobalPolicyScope()
	if err := crewManager.AddRole(ctx, global, closer, "Closes a sector the fleet has left."); err != nil {
		t.Fatalf("access.UserManager.AddRole(%s) error = %v", closer, err)
	}
	if err := crewManager.AddRoleGrants(ctx, global, closer, access.GrantRow{Permission: accesstypes.Delete, Resource: sectorsResource}); err != nil {
		t.Fatalf("access.UserManager.AddRoleGrants(%s) error = %v", closer, err)
	}
	governorUser := account(t, "governor")
	if err := crewManager.AddUserRoles(ctx, global, governorUser, closer); err != nil {
		t.Fatalf("access.UserManager.AddUserRoles(governor, %s) error = %v", closer, err)
	}
	if d := accesstest.Decision(ctx, t, s.access.ForUser(governorUser), accesstypes.GlobalScope(), accesstypes.Delete, sectorsResource, time.Now().Add(15*time.Second)); !d.IsGranted() {
		t.Fatalf("Delete on Sectors for the governor holding %s = %s, want granted before the sector is made", closer, d)
	}

	// Headquarters invites Kiln's founder, whose first sign-in makes the sector and seats
	// them as its marshal.
	kiln := foundSector(ctx, t, s, hq, "Kiln", "Near frontier", "2226-11-02", "kiln-founder")
	founderID := crewAccountID(ctx, t, hq, "kiln-founder")

	// A person who holds nothing anywhere is put in a group of Kiln's, through the whole
	// fleet's form, and is given nothing else.
	rosteredID := s.seedCrewAccount(ctx, t, string(rostered), nil).String()
	status, body := hq.Do(ctx, http.MethodPost, sectorPath(kiln, "create-crew-sector-group"), []byte(`{"name":"Kiln roster","description":"Who Kiln calls on."}`))
	assertStatus(t, status, http.StatusOK, body)
	group := cell[string](t, decodeRow(t, body), "id")
	status, body = hq.Do(ctx, http.MethodPost, consoleAPI+"/add-crew-group-member", []byte(`{"groupId":"`+group+`","userId":"`+rosteredID+`"}`))
	assertStatus(t, status, http.StatusNoContent, body)

	// A person given a role in Kiln, with what a sign-in left, an identity and a session,
	// and a second session beside it, both live.
	stokerID := s.seedCrewAccount(ctx, t, string(stoker), nil).String()
	status, body = hq.Do(ctx, http.MethodPost, consoleAPI+"/assign-crew-role", []byte(`{"userId":"`+stokerID+`","role":"Cadet","domain":"`+kiln+`"}`))
	assertStatus(t, status, http.StatusNoContent, body)
	sessions := []string{leftBySignIn(ctx, t, s, stoker, stokerID, "google", "fleet"), newID(t)}
	if _, err := s.db.Apply(ctx, []*spanner.Mutation{spanner.InsertMap("CrewSessions", map[string]any{
		"Id": sessions[1], "Username": string(stoker), "Expired": false, "UserId": stokerID,
		"CreatedAt": spanner.CommitTimestamp, "UpdatedAt": spanner.CommitTimestamp,
	})}); err != nil {
		t.Fatalf("writing %s's second session: %v", stoker, err)
	}

	goers := []struct{ name, id string }{
		{name: "Kiln's founder", id: founderID},
		{name: "the person whose one place is in Kiln's group", id: rosteredID},
		{name: "the person with a role in Kiln and two live sessions", id: stokerID},
	}
	// standing fails the test unless each of the three accounts, the identity and both
	// sessions stand, the sessions live.
	standing := func(after string) {
		t.Helper()
		for _, goer := range goers {
			if !crewAccountExists(t, s.db, goer.id) {
				t.Errorf("the account of %s is gone %s, want it standing", goer.name, after)
			}
		}
		if n := rowsWhere(ctx, t, s, "CrewSessionIdentities", "UserId", stokerID); n != 1 {
			t.Errorf("the person with two live sessions has %d sign-in identities %s, want the one", n, after)
		}
		for _, session := range sessions {
			if n := rowsWhere(ctx, t, s, "CrewSessions", "Id", session); n != 1 || readColumn[bool](ctx, t, s.db, "CrewSessions", spanner.Key{session}, "Expired") {
				t.Errorf("the session %s is ended or gone %s, want it live", session, after)
			}
		}
	}

	// Before the delete, the person in the group holds no role, and is in the group.
	if got := crewHolds(t, s.db, string(rostered)); len(got) != 0 {
		t.Fatalf("the person whose one place is in Kiln's group holds %v before the delete, want nothing", got)
	}
	if n := rowsWhere(ctx, t, s, "CrewGroupMembers", "UserId", rosteredID); n != 1 {
		t.Fatalf("the person whose one place is in Kiln's group has %d place(s) before the delete, want the one", n)
	}
	standing("before the delete")

	// Kiln is disabled, and the delete that does not say it takes what is under the sector
	// is asked the question, which counts the three accounts: nothing is gone.
	setSectorDisabled(ctx, t, hq, kiln, true)
	status, body = hq.Do(ctx, http.MethodPatch, consoleAPI+"/resources", []byte(`[{"op":"remove","path":"/sectors/`+kiln+`"}]`))
	assertStatus(t, status, http.StatusPreconditionRequired, body)
	const counted = "Delete this sector and everything under it: 3 accounts, 2 roles held, 1 group. This can't be undone."
	if got := refusalMessage(t, body); got != counted {
		t.Errorf("the question = %q, want %q", got, counted)
	}
	standing("after the question")

	// The delete that says so, on the question's token.
	status, body = hq.Do(ctx, http.MethodPatch, consoleAPI+"/resources", []byte(`[{"op":"remove","path":"/sectors/`+kiln+`","value":{"everythingUnder":true,"token":"`+deleteToken(t, body)+`"}}]`))
	assertStatus(t, status, http.StatusOK, body)

	for _, goer := range goers {
		if crewAccountExists(t, s.db, goer.id) {
			t.Errorf("the account of %s still exists, want it deleted with the sector: it was Kiln's alone", goer.name)
		}
	}
	if n := rowsWhere(ctx, t, s, "CrewGroupMembers", "UserId", rosteredID); n != 0 {
		t.Errorf("the person whose one place was in Kiln's group has %d place(s) after the delete, want none", n)
	}
	if n := rowsWhere(ctx, t, s, "CrewSessionIdentities", "UserId", stokerID); n != 0 {
		t.Errorf("the person with two live sessions has %d sign-in identities after the delete, want none: they go with the account", n)
	}
	for _, session := range sessions {
		if n := rowsWhere(ctx, t, s, "CrewSessions", "Id", session); n != 1 {
			t.Errorf("the session %s: %d row(s) after the delete, want the row left for the timed removal", session, n)
		} else if !readColumn[bool](ctx, t, s.db, "CrewSessions", spanner.Key{session}, "Expired") {
			t.Errorf("the session %s is not ended after the account was deleted", session)
		}
	}
}

// TestTenantDelete_whatEachPersonHolds proves, on the served stack, that a sector's
// delete weighs every kind of thing its people hold, in the cases the two tests above do
// not reach. A person whose one holding in the sector is a role on one of its missions
// is the sector's alone and goes, with no role on a record left. A person who holds a
// role on another sector's mission stays and keeps it, and a person with a place in a
// group of the whole application stays and keeps that place; neither keeps anything in
// the sector. A person others acted as goes: each of their live sessions is ended, its
// row left for the timed removal, and the impersonation record that stood on one is
// ended with it, while a record that had ended already is left as it was. A person who
// acted as others goes: each impersonation record they hold as an actor of this
// application is ended, with the live session it stood on, whosever that is, and so is
// one whose session no row holds; a record whose actor another realm signed in is
// someone else's, and stands with its session. The question counts the four accounts that
// go, the founder's among them, and nothing is gone until the delete that says so.
func TestTenantDelete_whatEachPersonHolds(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	s := newServed(ctx, t)
	hq := newBrowser(t, s, consoleAPI)
	hq.signIn(ctx, "governor")
	marshal := newBrowser(t, s, consoleAPI)
	marshal.signIn(ctx, "marshal")

	const (
		closer          accesstypes.Role = "SectorCloser"
		observer        accesstypes.User = "quarry-observer"
		visitor         accesstypes.User = "quarry-visitor"
		grouped         accesstypes.User = "quarry-grouped"
		actedAs         accesstypes.User = "quarry-acted-as"
		actor           accesstypes.User = "quarry-actor"
		sectorsResource                  = accesstypes.Resource("Sectors")
		// watcher is the actor of the records on the sessions of the person acted as: a
		// username no account carries. outpost is the realm that signed in the actor of
		// one record, and released what an earlier ending of a record wrote.
		watcher  = "quarry-watcher"
		outpost  = "quarry-outpost"
		released = "Released"
	)
	// No role the release ships deletes a sector: the governor is given one that does, as
	// in the first test of the file.
	crewManager := s.access.UserManager()
	global := accesstypes.GlobalPolicyScope()
	if err := crewManager.AddRole(ctx, global, closer, "Closes a sector the fleet has left."); err != nil {
		t.Fatalf("access.UserManager.AddRole(%s) error = %v", closer, err)
	}
	if err := crewManager.AddRoleGrants(ctx, global, closer, access.GrantRow{Permission: accesstypes.Delete, Resource: sectorsResource}); err != nil {
		t.Fatalf("access.UserManager.AddRoleGrants(%s) error = %v", closer, err)
	}
	governorUser := account(t, "governor")
	if err := crewManager.AddUserRoles(ctx, global, governorUser, closer); err != nil {
		t.Fatalf("access.UserManager.AddUserRoles(governor, %s) error = %v", closer, err)
	}
	if d := accesstest.Decision(ctx, t, s.access.ForUser(governorUser), accesstypes.GlobalScope(), accesstypes.Delete, sectorsResource, time.Now().Add(15*time.Second)); !d.IsGranted() {
		t.Fatalf("Delete on Sectors for the governor holding %s = %s, want granted before the sector is made", closer, d)
	}

	// Headquarters invites Quarry's founder, whose first sign-in makes the sector and
	// seats them as its marshal. Quarry's one mission is written as a row.
	quarry := foundSector(ctx, t, s, hq, "Quarry", "Near frontier", "2226-11-30", "quarry-founder")
	quarryScope := accesstypes.DomainPolicyScope(accesstypes.Domain(quarry))
	anvilScope := accesstypes.DomainPolicyScope(anvil)
	mission := newID(t)
	if _, err := s.db.Apply(ctx, []*spanner.Mutation{spanner.InsertMap("Missions", map[string]any{
		"Id": mission, "SectorId": quarry, "ClientId": clientHalvardID, "KindId": "courier", "Title": "Quarry's first haul", "Hazard": 1,
		"Fee": *big.NewRat(100, 1), "Deadline": time.Now().Add(24 * time.Hour), "BookedByUserId": string(governorUser), "BookedByName": "governor", "StatusId": "open",
	})}); err != nil {
		t.Fatalf("writing Quarry's mission: %v", err)
	}

	ids := make(map[accesstypes.User]string)
	for _, name := range []accesstypes.User{observer, visitor, grouped, actedAs, actor} {
		ids[name] = s.seedCrewAccount(ctx, t, string(name), nil).String()
	}
	// sent sends a method's request as the browser's person and holds it to 204.
	sent := func(b *browser, path, body string) {
		t.Helper()
		status, answer := b.Do(ctx, http.MethodPost, path, []byte(body))
		assertStatus(t, status, http.StatusNoContent, answer)
	}
	// seated gives the person a Cadet's role in the sector, through the whole fleet's form.
	seated := func(name accesstypes.User, sector string) {
		t.Helper()
		sent(hq, consoleAPI+"/assign-crew-role", `{"userId":"`+ids[name]+`","role":"Cadet","domain":"`+sector+`"}`)
	}

	// The observer holds a role on Quarry's mission and nothing else: seated in Quarry, given
	// the role on the mission, then their own role there taken.
	seated(observer, quarry)
	sent(hq, sectorPath(quarry, "give-crew-role-on-mission"), `{"recordId":"`+mission+`","userId":"`+ids[observer]+`","role":"MissionObserver"}`)
	sent(hq, sectorPath(quarry, "remove-crew-sector-role"), `{"userId":"`+ids[observer]+`","role":"Cadet"}`)

	// The visitor is seated in Quarry, and holds a role on a mission of Anvil's and nothing
	// else in Anvil: seated in Anvil, then Anvil's marshal gives the role on the mission and
	// takes their own role there.
	seated(visitor, quarry)
	seated(visitor, anvil)
	sent(marshal, sectorPath(anvil, "give-crew-role-on-mission"), `{"recordId":"`+missionHaulerID+`","userId":"`+ids[visitor]+`","role":"MissionObserver"}`)
	sent(marshal, sectorPath(anvil, "remove-crew-sector-role"), `{"userId":"`+ids[visitor]+`","role":"Cadet"}`)

	// The grouped person has a place in a group of Quarry's and one in a group of the whole
	// fleet's, each given through the whole fleet's form, and holds nothing else.
	status, body := hq.Do(ctx, http.MethodPost, sectorPath(quarry, "create-crew-sector-group"), []byte(`{"name":"Quarry blasters","description":"Who Quarry calls on to clear the face."}`))
	assertStatus(t, status, http.StatusOK, body)
	quarryGroup := cell[string](t, decodeRow(t, body), "id")
	sent(hq, consoleAPI+"/add-crew-group-member", `{"groupId":"`+quarryGroup+`","userId":"`+ids[grouped]+`"}`)
	status, body = hq.Do(ctx, http.MethodPost, consoleAPI+"/create-crew-group", []byte(`{"name":"Fleet surveyors","description":"Headquarters' surveyors, sent where the fleet digs."}`))
	assertStatus(t, status, http.StatusOK, body)
	fleetGroup := cell[string](t, decodeRow(t, body), "id")
	sent(hq, consoleAPI+"/add-crew-group-member", `{"groupId":"`+fleetGroup+`","userId":"`+ids[grouped]+`"}`)

	// The person acted as and the actor each hold a role in Quarry alone.
	seated(actedAs, quarry)
	seated(actor, quarry)

	// The sessions and impersonation records, written as rows. live writes a live session
	// of the person's and answers its id; impersonation is an impersonation record on the
	// session, its actor the username, signed in by the realm where one is given, acting as
	// the person, and not ended.
	live := func(name accesstypes.User) string {
		t.Helper()
		session := newID(t)
		if _, err := s.db.Apply(ctx, []*spanner.Mutation{spanner.InsertMap("CrewSessions", map[string]any{
			"Id": session, "Username": string(name), "Expired": false, "UserId": ids[name],
			"CreatedAt": spanner.CommitTimestamp, "UpdatedAt": spanner.CommitTimestamp,
		})}); err != nil {
			t.Fatalf("writing a session of %s: %v", name, err)
		}

		return session
	}
	impersonation := func(session, actorName, realm string, as accesstypes.User) map[string]any {
		row := map[string]any{
			"SessionId": session, "ActorUsername": actorName, "PrincipalKind": "User", "PrincipalUserId": ids[as], "PrincipalUsername": string(as),
			"StartedAt": spanner.CommitTimestamp, "ExpiresAt": time.Now().Add(time.Hour),
		}
		if realm != "" {
			row["ActorRealm"] = realm
		}

		return row
	}
	// The person acted as has three live sessions: the first under a record that has not
	// ended, the second under none, the third under a record that ended earlier.
	actedOn, plain, endedOn := live(actedAs), live(actedAs), live(actedAs)
	endedAt := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	endedRecord := impersonation(endedOn, watcher, "", actedAs)
	endedRecord["EndedAt"], endedRecord["EndReason"] = endedAt, released
	// The actor holds three records, none ended: one on a live session of the visitor's,
	// one on a session no row holds, and one signed in by another realm, on a live session
	// of the grouped person's.
	visitorSession, goneSession, groupedSession := live(visitor), newID(t), live(grouped)
	if _, err := s.db.Apply(ctx, []*spanner.Mutation{
		spanner.InsertMap("CrewSessionImpersonations", impersonation(actedOn, watcher, "", actedAs)),
		spanner.InsertMap("CrewSessionImpersonations", endedRecord),
		spanner.InsertMap("CrewSessionImpersonations", impersonation(visitorSession, string(actor), "", visitor)),
		spanner.InsertMap("CrewSessionImpersonations", impersonation(goneSession, string(actor), "", visitor)),
		spanner.InsertMap("CrewSessionImpersonations", impersonation(groupedSession, string(actor), outpost, grouped)),
	}); err != nil {
		t.Fatalf("writing the impersonation records: %v", err)
	}

	// Before the delete each person holds what the test gave them.
	if roles := rolesHeldIn(ctx, t, crewManager, accesstypes.User(ids[observer]), quarryScope); len(roles) != 0 {
		t.Fatalf("the observer holds %v in Quarry before the delete, want nothing but the role on its mission", roles)
	}
	for _, name := range []accesstypes.User{observer, visitor} {
		if n := rowsWhere(ctx, t, s, "CrewRecordUserRoles", "UserId", ids[name]); n != 1 {
			t.Fatalf("%s holds %d role(s) on a record before the delete, want the one", name, n)
		}
	}
	if roles := rolesHeldIn(ctx, t, crewManager, accesstypes.User(ids[visitor]), anvilScope); len(roles) != 0 {
		t.Fatalf("the visitor holds %v in Anvil before the delete, want nothing but the role on its mission", roles)
	}
	if n := rowsWhere(ctx, t, s, "CrewGroupMembers", "UserId", ids[grouped]); n != 2 {
		t.Fatalf("the grouped person has %d place(s) before the delete, want the two", n)
	}
	// standing fails the test unless each of the five accounts stands.
	standing := func(after string) {
		t.Helper()
		for _, name := range []accesstypes.User{observer, visitor, grouped, actedAs, actor} {
			if !crewAccountExists(t, s.db, ids[name]) {
				t.Errorf("the account of %s is gone %s, want it standing", name, after)
			}
		}
	}
	standing("before the delete")

	// Quarry is disabled, and the delete that does not say it takes what is under the
	// sector is asked the question, which counts the four accounts that go: the
	// observer's, the person acted as's, the actor's and the founder's. Nothing is gone.
	setSectorDisabled(ctx, t, hq, quarry, true)
	status, body = hq.Do(ctx, http.MethodPatch, consoleAPI+"/resources", []byte(`[{"op":"remove","path":"/sectors/`+quarry+`"}]`))
	assertStatus(t, status, http.StatusPreconditionRequired, body)
	if got := refusalMessage(t, body); !strings.Contains(got, " 4 accounts") {
		t.Errorf("the question = %q, want it to count 4 accounts", got)
	}
	standing("after the question")

	// The delete that says so, on the question's token.
	status, body = hq.Do(ctx, http.MethodPatch, consoleAPI+"/resources", []byte(`[{"op":"remove","path":"/sectors/`+quarry+`","value":{"everythingUnder":true,"token":"`+deleteToken(t, body)+`"}}]`))
	assertStatus(t, status, http.StatusOK, body)

	// The observer goes, and no role on a record names them.
	if crewAccountExists(t, s.db, ids[observer]) {
		t.Error("the account of the observer still exists, want it deleted with the sector: a role on its mission was all they held")
	}
	if n := rowsWhere(ctx, t, s, "CrewRecordUserRoles", "UserId", ids[observer]); n != 0 {
		t.Errorf("the observer holds %d role(s) on a record after the delete, want none", n)
	}

	// The visitor stays, with the role on Anvil's mission and nothing in Quarry.
	if !crewAccountExists(t, s.db, ids[visitor]) {
		t.Error("the account of the visitor is gone, want it standing: they hold a role on a mission of Anvil's")
	}
	if n := rowsWhere(ctx, t, s, "CrewRecordUserRoles", "UserId", ids[visitor]); n != 1 {
		t.Errorf("the visitor holds %d role(s) on a record after the delete, want the one on Anvil's mission", n)
	}
	if roles := rolesHeldIn(ctx, t, crewManager, accesstypes.User(ids[visitor]), quarryScope); len(roles) != 0 {
		t.Errorf("the visitor holds %v in the deleted sector, want nothing", roles)
	}

	// The grouped person stays, with the place in the fleet's group and none in Quarry's.
	if !crewAccountExists(t, s.db, ids[grouped]) {
		t.Error("the account of the grouped person is gone, want it standing: they have a place in a group of the whole fleet's")
	}
	if n := rowsWhere(ctx, t, s, "CrewGroupMembers", "GroupId", fleetGroup); n != 1 {
		t.Errorf("the fleet's group holds %d place(s) after the delete, want the grouped person's", n)
	}
	if n := rowsWhere(ctx, t, s, "CrewGroupMembers", "GroupId", quarryGroup); n != 0 {
		t.Errorf("the deleted sector's group holds %d place(s) after the delete, want none", n)
	}

	// ended fails the test unless the session's row stands, ended; recordEnded reads
	// whether the record on the session has ended.
	ended := func(whose, session string) {
		t.Helper()
		if n := rowsWhere(ctx, t, s, "CrewSessions", "Id", session); n != 1 {
			t.Errorf("%s session %s: %d row(s) after the delete, want the row left for the timed removal", whose, session, n)
		} else if !readColumn[bool](ctx, t, s.db, "CrewSessions", spanner.Key{session}, "Expired") {
			t.Errorf("%s session %s is not ended after the delete", whose, session)
		}
	}
	recordEnded := func(session string) bool {
		t.Helper()

		return readColumn[spanner.NullTime](ctx, t, s.db, "CrewSessionImpersonations", spanner.Key{session}, "EndedAt").Valid
	}

	// The person acted as goes: each session is ended, the record that stood on one is
	// ended with it, and the record that ended earlier is as it was.
	if crewAccountExists(t, s.db, ids[actedAs]) {
		t.Error("the account of the person acted as still exists, want it deleted with the sector")
	}
	for _, session := range []string{actedOn, plain, endedOn} {
		ended("the person acted as's", session)
	}
	if !recordEnded(actedOn) {
		t.Error("the impersonation record on the person acted as's session is not ended after the delete")
	}
	if got := readColumn[spanner.NullTime](ctx, t, s.db, "CrewSessionImpersonations", spanner.Key{endedOn}, "EndedAt"); !got.Valid || !got.Time.Equal(endedAt) {
		t.Errorf("the record that ended earlier ended at %v after the delete, want %v as it was", got, endedAt)
	}
	if got := readColumn[spanner.NullString](ctx, t, s.db, "CrewSessionImpersonations", spanner.Key{endedOn}, "EndReason"); got.StringVal != released {
		t.Errorf("the record that ended earlier ended for %v after the delete, want %q as it was", got, released)
	}

	// The actor goes: the records they held as an actor of this application are ended, with
	// the visitor's session under one, and the record another realm's actor holds stands,
	// with the grouped person's session under it.
	if crewAccountExists(t, s.db, ids[actor]) {
		t.Error("the account of the actor still exists, want it deleted with the sector")
	}
	if !recordEnded(visitorSession) {
		t.Error("the actor's record on the visitor's session is not ended after the delete")
	}
	ended("the visitor's", visitorSession)
	if !recordEnded(goneSession) {
		t.Error("the actor's record on a session no row holds is not ended after the delete")
	}
	if recordEnded(groupedSession) {
		t.Error("the record another realm's actor holds on the grouped person's session is ended after the delete, want it standing: it names someone else")
	}
	if readColumn[bool](ctx, t, s.db, "CrewSessions", spanner.Key{groupedSession}, "Expired") {
		t.Error("the grouped person's session is ended after the delete, want it live")
	}
}

// TestTenantDelete_overSeveralRemovesOnOneToken proves a sector whose rows take more than
// one remove is deleted over several requests on the one token its question gave, on the
// served stack. The stack's removes end at a time limit of a nanosecond, so each takes the
// first page of rows it reads, or one row of a kind the library hands the delete, and no
// more: every request but the last answers 202 with the rows it deleted, and the sector
// stands until the last, which answers 200, takes it, and deletes the token. The token's
// row stands while the sector does, and the removes before the last delete no more records
// than the question counted.
func TestTenantDelete_overSeveralRemovesOnOneToken(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	s := newServedWith(ctx, t, servedOptions{deleteRemoveTime: time.Nanosecond})
	hq := newBrowser(t, s, consoleAPI)
	hq.signIn(ctx, "governor")

	const (
		closer          accesstypes.Role = "SectorCloser"
		sectorsResource                  = accesstypes.Resource("Sectors")
	)
	// No role the release ships deletes a sector: the governor is given one that does, as
	// in the tests above.
	crewManager := s.access.UserManager()
	global := accesstypes.GlobalPolicyScope()
	if err := crewManager.AddRole(ctx, global, closer, "Closes a sector the fleet has left."); err != nil {
		t.Fatalf("access.UserManager.AddRole(%s) error = %v", closer, err)
	}
	if err := crewManager.AddRoleGrants(ctx, global, closer, access.GrantRow{Permission: accesstypes.Delete, Resource: sectorsResource}); err != nil {
		t.Fatalf("access.UserManager.AddRoleGrants(%s) error = %v", closer, err)
	}
	governorUser := account(t, "governor")
	if err := crewManager.AddUserRoles(ctx, global, governorUser, closer); err != nil {
		t.Fatalf("access.UserManager.AddUserRoles(governor, %s) error = %v", closer, err)
	}
	if d := accesstest.Decision(ctx, t, s.access.ForUser(governorUser), accesstypes.GlobalScope(), accesstypes.Delete, sectorsResource, time.Now().Add(15*time.Second)); !d.IsGranted() {
		t.Fatalf("Delete on Sectors for the governor holding %s = %s, want granted before the sector is made", closer, d)
	}

	// Slag is founded, given three wings and a hangar, and disabled.
	slag := foundSector(ctx, t, s, hq, "Slag", "Far frontier", "2226-12-08", "slag-founder")
	mutations := []*spanner.Mutation{spanner.Insert("Hangars", []string{"Id", "SectorId", "Name", "Zone"}, []any{newID(t), slag, "Slag Dock", "dock"})}
	for _, name := range []string{"Cinder Wing", "Ash Wing", "Clinker Wing"} {
		mutations = append(mutations, spanner.Insert("Wings", []string{"Id", "SectorId", "Name"}, []any{newID(t), slag, name}))
	}
	if _, err := s.db.Apply(ctx, mutations); err != nil {
		t.Fatalf("writing Slag's wings and hangar: %v", err)
	}
	setSectorDisabled(ctx, t, hq, slag, true)

	status, body := hq.Do(ctx, http.MethodPatch, consoleAPI+"/resources", []byte(`[{"op":"remove","path":"/sectors/`+slag+`"}]`))
	assertStatus(t, status, http.StatusPreconditionRequired, body)
	var asked struct {
		Records int64  `json:"records"`
		Token   string `json:"token"`
	}
	if err := json.Unmarshal(body, &asked); err != nil || asked.Token == "" {
		t.Fatalf("the question answered %s (%v), want its count and a token", body, err)
	}

	onToken := []byte(`[{"op":"remove","path":"/sectors/` + slag + `","value":{"everythingUnder":true,"token":"` + asked.Token + `"}}]`)
	var deleted int64
	removes := 0
	for ; removes < 100; removes++ {
		status, body = hq.Do(ctx, http.MethodPatch, consoleAPI+"/resources", onToken)
		if status != http.StatusAccepted {
			break
		}
		var left struct {
			Deleted int64 `json:"deleted"`
		}
		if err := json.Unmarshal(body, &left); err != nil || left.Deleted <= 0 {
			t.Fatalf("remove %d answered %s (%v), want the rows it deleted", removes+1, body, err)
		}
		deleted += left.Deleted
		if n := rowsWhere(ctx, t, s, "Sectors", "Id", slag); n != 1 {
			t.Fatalf("Slag holds %d row(s) after remove %d, which left rows under it, want the one", n, removes+1)
		}
		if n := rowsWhere(ctx, t, s, "DeleteTokens", "Id", asked.Token); n != 1 {
			t.Fatalf("the token's row: %d after remove %d, want it standing while the sector does", n, removes+1)
		}
	}
	assertStatus(t, status, http.StatusOK, body)
	if removes == 0 {
		t.Error("Slag went in one request, want it over several removes")
	}
	if n := rowsWhere(ctx, t, s, "Sectors", "Id", slag); n != 0 {
		t.Errorf("Slag holds %d row(s) after the last remove, want none", n)
	}
	for _, table := range []string{"Wings", "Hangars"} {
		if n := sectorRows(ctx, t, s, table, slag); n != 0 {
			t.Errorf("%s holds %d row(s) of Slag after the last remove, want none", table, n)
		}
	}
	if n := rowsWhere(ctx, t, s, "DeleteTokens", "Id", asked.Token); n != 0 {
		t.Errorf("the token's row: %d after the sector went, want it deleted with the sector", n)
	}
	if deleted > asked.Records {
		t.Errorf("the removes that left rows deleted %d records, more than the %d the question counted", deleted, asked.Records)
	}
}

// leftBySignIn writes what a sign-in leaves of a person of the crew: an identity under
// the method and the connection, and a session. It answers the session's id.
func leftBySignIn(ctx context.Context, t *testing.T, s *served, username accesstypes.User, userID, method, connection string) string {
	t.Helper()

	identity, session := newID(t), newID(t)
	if _, err := s.db.Apply(ctx, []*spanner.Mutation{
		spanner.InsertMap("CrewSessionIdentities", map[string]any{
			"Id": identity, "UserId": userID, "Method": method, "Connection": connection, "Subject": "subject-of-" + string(username),
			"CreatedAt": spanner.CommitTimestamp, "LastUsedAt": spanner.CommitTimestamp,
		}),
		spanner.InsertMap("CrewSessions", map[string]any{
			"Id": session, "Username": string(username), "Expired": false, "UserId": userID,
			"CreatedAt": spanner.CommitTimestamp, "UpdatedAt": spanner.CommitTimestamp,
		}),
	}); err != nil {
		t.Fatalf("writing %s's sign-in identity and session: %v", username, err)
	}

	return session
}

// sectorKeyedTables are Lodestar's tables that carry a sector's key on the row itself,
// the directories record apart: a sector's delete takes each one's rows of the sector.
var sectorKeyedTables = []string{"Wings", "Hangars", "HangarPasses", "Missions", "Consignments", "DroidReports", "DistressCalls", "DistressRelays"}

// sectorDirectoryRows counts the rows of the directories record, a sector's own or, for
// an empty sector, every one, as committed.
func sectorDirectoryRows(ctx context.Context, t *testing.T, s *served, sector string) int64 {
	t.Helper()

	return sectorRows(ctx, t, s, "SectorDirectories", sector)
}

// sectorRows counts the rows of a table that carries a sector's key, a sector's own or,
// for an empty sector, every one, as committed.
func sectorRows(ctx context.Context, t *testing.T, s *served, table, sector string) int64 {
	t.Helper()

	if sector == "" {
		return rowsWhere(ctx, t, s, table, "", "")
	}

	return rowsWhere(ctx, t, s, table, "SectorId", sector)
}

// rowsWhere counts the rows of a table whose column holds the value or, for an empty
// column, every one, as committed. The table and the column are the test's own words.
func rowsWhere(ctx context.Context, t *testing.T, s *served, table, column, value string) int64 {
	t.Helper()

	statement := spanner.Statement{SQL: "SELECT COUNT(*) FROM " + table}
	if column != "" {
		statement = spanner.Statement{SQL: "SELECT COUNT(*) FROM " + table + " WHERE " + column + " = @value", Params: map[string]any{"value": value}}
	}
	iter := s.db.Single().Query(ctx, statement)
	defer iter.Stop()
	row, err := iter.Next()
	if err != nil {
		t.Fatalf("counting the rows of %s: %v", table, err)
	}
	var n int64
	if err := row.Columns(&n); err != nil {
		t.Fatalf("reading the count of %s: %v", table, err)
	}

	return n
}

// rolesHeldIn reads the roles the user holds in the one scope, as the auth's permission
// store holds them.
func rolesHeldIn(ctx context.Context, t *testing.T, manager access.UserManager, user accesstypes.User, scope accesstypes.PolicyScope) []accesstypes.Role {
	t.Helper()

	held, err := manager.UserRoles(ctx, user, scope)
	if err != nil {
		t.Fatalf("access.UserManager.UserRoles(%s) error = %v", user, err)
	}

	return held[scope]
}

// hasRole reports whether the role exists in the scope, as the auth's permission store
// lists the scope's roles.
func hasRole(ctx context.Context, t *testing.T, manager access.UserManager, scope accesstypes.PolicyScope, role accesstypes.Role) bool {
	t.Helper()

	roles, err := manager.Roles(ctx, scope)
	if err != nil {
		t.Fatalf("access.UserManager.Roles() error = %v", err)
	}

	return slices.ContainsFunc(roles, func(held access.RoleInfo) bool {
		return held.Name == role
	})
}

// newID answers a new id's text.
func newID(t *testing.T) string {
	t.Helper()

	id, err := impulse.NewUUID()
	if err != nil {
		t.Fatalf("impulse.NewUUID() error = %v", err)
	}

	return id.String()
}

// rowChangeRecord is one change record of a row as the table holds it: what kind of write
// it was and who made it, and the tenant it carries.
type rowChangeRecord struct {
	who    changeRecordWho
	tenant spanner.NullString
}

// rowChangeRecords reads the change records of one row past the library, oldest first.
func rowChangeRecords(ctx context.Context, t *testing.T, s *served, table, rowID string) []rowChangeRecord {
	t.Helper()

	iter := s.db.Single().Query(ctx, spanner.Statement{
		SQL:    "SELECT " + changeRecordWhoColumns + ", TenantId FROM DataChangeEvents WHERE TableName = @table AND RowId = @row ORDER BY EventTime, Sequence",
		Params: map[string]any{"table": table, "row": rowID},
	})
	var records []rowChangeRecord
	if err := iter.Do(func(row *spanner.Row) error {
		var record rowChangeRecord
		who, err := scanChangeRecordWho(row, &record.tenant)
		if err != nil {
			return err
		}
		record.who = who
		records = append(records, record)

		return nil
	}); err != nil {
		t.Fatalf("reading the change records of %s %s: %v", table, rowID, err)
	}

	return records
}
