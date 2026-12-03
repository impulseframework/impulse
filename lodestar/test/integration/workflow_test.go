// Demonstrates: @state, @transition, @transition.loop, transition-owned-timestamp, @enumerate, rpc.as-role, test-suffixed-method, workflow.state-table, client-supplied-key, compound-key, interleaved-table, @stateRoot, @domain.join-path.
package integration

// This suite pins the stateful-resource pattern's structural half with a scripted
// permission engine (the grants-only half lives in the persona suites against the
// real engine): the state column is unwritable from the wire, transitions run only
// through the Execute-gated RPC methods and enforce edge legality, launching creates
// the first sortie, completing settles and brings the sorties home, and the refit
// workflow's join-path tenancy answers NotFound across sectors.

import (
	"fmt"
	"net/http"
	"testing"

	"cloud.google.com/go/spanner"
	"github.com/impulseframework/impulse/accesstypes"
)

// workflowGrants scripts everything the mission walk needs; enforcement nuances are
// not under test here.
func workflowGrants() grants {
	return grants{
		accesstypes.Create: withFields(missionsResource, "clientId", "kindId", "title", "hazard", "fee", "deadline"),
		accesstypes.Read:   withFields(missionsResource, "statusId", "bookedByUserId", "title", "settlement", "assignedSquadronId"),
		// HoldMission and CompleteMission write the notes AS THE CALLER (an armed
		// body), so the walk needs the Update grant the routes would need.
		accesstypes.Update: withFields(missionsResource, "notes", "settlement"),
		// A mission names its client, picked from the sector's roster, a claim names a
		// squadron, and a launch names a ship and a pilot, each picked from its list (the
		// pilot from the sector's people), so the walk lists all four.
		accesstypes.List: append(withFields("Sorties", "missionId", "shipId", "pilotUserId", "returnedAt"), "ClientRosters", "Squadrons", "Ships", "CrewSectorUsers"),
		accesstypes.Execute: {
			"ClaimMission", "LaunchMission", "HoldMission", "ResumeMission", "CompleteMission", "FailMission", "StandDownMission",
			"InspectShip", "BeginRefit", "StartFlightTest", "PassFlightTest", "FailFlightTest", "ScrapShip",
		},
	}
}

func TestMissionWorkflow(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	db, err := prepareDatabase(ctx, t, migrationsSource, demoSeedSource)
	if err != nil {
		t.Fatal(err)
	}
	// A launch's pilot is picked from Anvil's people (CrewSectorUsers), so the lead is made
	// one of them, as the bootstrap makes them: their account, and the FlightLead's role in
	// Anvil.
	if err := seedCastAccounts(ctx, db); err != nil {
		t.Fatal(err)
	}
	pilot := account(t, "lead")
	seatInSector(ctx, t, db, pilot, "FlightLead", anvil)
	h := newTestApp(db, workflowGrants())

	// Deliberately not a table: the walk mutates one mission through its lifecycle,
	// so each section depends on the state the previous one left behind.

	// The wire cannot express a state write: the patch decode is closed over statusId.
	status, body := doRequest(t, h, http.MethodPatch, "/console/api/resources",
		fmt.Sprintf(`[{"op":"add","path":%q,"value":{"clientId":%q,"kindId":"rescue","title":"Smuggled state","hazard":1,"fee":100,"deadline":%q,"statusId":"completed"}}]`, opPath(anvil, "missions"), clientHalvardID, deadline(365)))
	if status != http.StatusBadRequest {
		t.Fatalf("statusId on the wire: status = %d, want 400: %s", status, body)
	}

	// Create as a specific user, the booking agent: BookedByUserID is server-stamped from the
	// session with the id of her account, which is how the permission store names her,
	// BookedByName with her username as a page shows it, and the initial state comes from
	// the @state default, never the client.
	status, body = doRequestAs(t, h, "booking", http.MethodPatch, "/console/api/resources",
		fmt.Sprintf(`[{"op":"add","path":%q,"value":{"clientId":%q,"kindId":"rescue","title":"Drifting lifeboat","hazard":2,"fee":5000,"deadline":%q}}]`, opPath(anvil, "missions"), clientHalvardID, deadline(365)))
	assertStatus(t, status, http.StatusOK, body)
	ids, _ := decodeRow(t, body)["missions"].([]any)
	if len(ids) != 1 {
		t.Fatalf("created ids = %v, want one mission id: %s", ids, body)
	}
	missionID, _ := ids[0].(string)

	if got, want := readColumn[string](ctx, t, db, "Missions", spanner.Key{missionID}, "BookedByUserId"), string(account(t, "booking")); got != want {
		t.Errorf("BookedByUserID = %q, want %q, the id of the session user's account", got, want)
	}
	if got := readColumn[string](ctx, t, db, "Missions", spanner.Key{missionID}, "BookedByName"); got != "booking" {
		t.Errorf("BookedByName = %q, want the session user's username", got)
	}
	if got := readColumn[string](ctx, t, db, "Missions", spanner.Key{missionID}, "StatusId"); got != "open" {
		t.Errorf("StatusId = %q, want the @state default open", got)
	}

	// Illegal edge: an open mission cannot launch. The declared transition answers
	// one uniform Forbidden that says the record in a person's words.
	status, body = doRequest(t, h, http.MethodPost, sectorPath(anvil, "launch-mission"),
		fmt.Sprintf(`{"missionId":%q,"shipId":%q,"pilotUserId":%q}`, missionID, shipKingfisherID, pilot))
	if status != http.StatusForbidden {
		t.Fatalf("launch an open mission: status = %d, want 403: %s", status, body)
	}
	if got, want := refusalMessage(t, body), "You may not do this to this mission."; got != want {
		t.Fatalf("launch an open mission: refusal = %q, want %q: the record, and neither the method nor the row", got, want)
	}

	// Legal walk: claim -> launch -> hold -> resume -> complete.
	status, body = doRequest(t, h, http.MethodPost, sectorPath(anvil, "claim-mission"),
		fmt.Sprintf(`{"missionId":%q,"squadronId":%q}`, missionID, squadronHammerID))
	assertStatus(t, status, http.StatusOK, body)
	if got := readColumn[spanner.NullString](ctx, t, db, "Missions", spanner.Key{missionID}, "AssignedSquadronId"); got.StringVal != squadronHammerID {
		t.Errorf("AssignedSquadronId after claim = %v, want Hammer", got)
	}

	status, body = doRequest(t, h, http.MethodPost, sectorPath(anvil, "launch-mission"),
		fmt.Sprintf(`{"missionId":%q,"shipId":%q,"pilotUserId":%q}`, missionID, shipKingfisherID, pilot))
	assertStatus(t, status, http.StatusOK, body)

	// Launching created the first sortie in the same transaction.
	status, body = doRequest(t, h, http.MethodGet, sectorPath(anvil, "sorties?filter=missionId:eq:"+missionID), "")
	assertStatus(t, status, http.StatusOK, body)
	sorties := decodeRows(t, body)
	if len(sorties) != 1 || sorties[0]["pilotUserId"] != string(pilot) {
		t.Fatalf("sorties after launch = %v, want one flown by the lead's account %s", sorties, pilot)
	}

	status, body = doRequest(t, h, http.MethodPost, sectorPath(anvil, "hold-mission"),
		fmt.Sprintf(`{"missionId":%q,"reason":"solar weather"}`, missionID))
	assertStatus(t, status, http.StatusOK, body)
	if got := readColumn[string](ctx, t, db, "Missions", spanner.Key{missionID}, "StatusId"); got != "on_hold" {
		t.Errorf("StatusId after hold = %q, want on_hold", got)
	}

	// The loop: on_hold is left again.
	status, body = doRequest(t, h, http.MethodPost, sectorPath(anvil, "resume-mission"),
		fmt.Sprintf(`{"missionId":%q}`, missionID))
	assertStatus(t, status, http.StatusOK, body)

	status, body = doRequest(t, h, http.MethodPost, sectorPath(anvil, "complete-mission"),
		fmt.Sprintf(`{"missionId":%q}`, missionID))
	assertStatus(t, status, http.StatusOK, body)

	if got := readColumn[string](ctx, t, db, "Missions", spanner.Key{missionID}, "StatusId"); got != "completed" {
		t.Errorf("StatusId after the walk = %q, want completed", got)
	}
	// Completing settles: fee minus (no) expenses, and the sortie came home.
	if got := readColumn[spanner.NullNumeric](ctx, t, db, "Missions", spanner.Key{missionID}, "Settlement"); !got.Valid || got.Numeric.FloatString(0) != "5000" {
		t.Errorf("Settlement = %v, want 5000", got)
	}
	sortieID, _ := sorties[0]["id"].(string)
	if got := readColumn[spanner.NullTime](ctx, t, db, "Sorties", spanner.Key{sortieID}, "ReturnedAt"); !got.Valid {
		t.Error("Sorties.ReturnedAt not stamped by CompleteMission")
	}

	// A completed mission has no edges left.
	status, body = doRequest(t, h, http.MethodPost, sectorPath(anvil, "stand-down-mission"),
		fmt.Sprintf(`{"missionId":%q}`, missionID))
	if status != http.StatusForbidden {
		t.Fatalf("stand down a completed mission: status = %d, want 403: %s", status, body)
	}
}

func TestRefitWorkflow(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	db, err := prepareDatabase(ctx, t, migrationsSource, demoSeedSource)
	if err != nil {
		t.Fatal(err)
	}
	h := newTestApp(db, workflowGrants())

	// Deliberately not a table: the walk moves the Lantern's refit bay by bay.

	// Inspect stamps InspectedAt explicitly — transition-owned domain data.
	if got := readColumn[spanner.NullTime](ctx, t, db, "Refits", spanner.Key{refitLanternID}, "InspectedAt"); got.Valid {
		t.Fatalf("seeded InspectedAt = %v, want unset", got)
	}
	status, body := doRequest(t, h, http.MethodPost, sectorPath(anvil, "inspect-ship"), fmt.Sprintf(`{"refitId":%q}`, refitLanternID))
	assertStatus(t, status, http.StatusOK, body)
	if got := readColumn[spanner.NullTime](ctx, t, db, "Refits", spanner.Key{refitLanternID}, "InspectedAt"); !got.Valid {
		t.Error("Refits.InspectedAt not stamped by InspectShip")
	}

	status, body = doRequest(t, h, http.MethodPost, sectorPath(anvil, "begin-refit"), fmt.Sprintf(`{"refitId":%q}`, refitLanternID))
	assertStatus(t, status, http.StatusOK, body)
	status, body = doRequest(t, h, http.MethodPost, sectorPath(anvil, "start-flight-test"), fmt.Sprintf(`{"refitId":%q}`, refitLanternID))
	assertStatus(t, status, http.StatusOK, body)

	// The backward edge: a failed test slides the ship back a bay, then forward again.
	status, body = doRequest(t, h, http.MethodPost, sectorPath(anvil, "fail-flight-test"), fmt.Sprintf(`{"refitId":%q}`, refitLanternID))
	assertStatus(t, status, http.StatusOK, body)
	if got := readColumn[string](ctx, t, db, "Refits", spanner.Key{refitLanternID}, "StatusId"); got != "in_refit" {
		t.Errorf("StatusId after a failed test = %q, want in_refit", got)
	}
	status, body = doRequest(t, h, http.MethodPost, sectorPath(anvil, "start-flight-test"), fmt.Sprintf(`{"refitId":%q}`, refitLanternID))
	assertStatus(t, status, http.StatusOK, body)

	// Pass stamps the ship's LastRefitAt — the edge is the field's only writer.
	if got := readColumn[spanner.NullTime](ctx, t, db, "Ships", spanner.Key{shipLanternID}, "LastRefitAt"); got.Valid {
		t.Fatalf("seeded LastRefitAt = %v, want unset", got)
	}
	status, body = doRequest(t, h, http.MethodPost, sectorPath(anvil, "pass-flight-test"), fmt.Sprintf(`{"refitId":%q}`, refitLanternID))
	assertStatus(t, status, http.StatusOK, body)
	if got := readColumn[string](ctx, t, db, "Refits", spanner.Key{refitLanternID}, "StatusId"); got != "cleared" {
		t.Errorf("StatusId after the walk = %q, want cleared", got)
	}
	if got := readColumn[spanner.NullTime](ctx, t, db, "Ships", spanner.Key{shipLanternID}, "LastRefitAt"); !got.Valid {
		t.Error("Ships.LastRefitAt not stamped by PassFlightTest")
	}

	// Join-path tenancy on a transition root (c2b62ab): a Bastion refit addressed
	// through Anvil's route is NotFound, never Forbidden, even with every grant.
	status, body = doRequest(t, h, http.MethodPost, sectorPath(anvil, "pass-flight-test"), fmt.Sprintf(`{"refitId":%q}`, refitBastionWatchID))
	if status != http.StatusNotFound {
		t.Fatalf("cross-sector refit: status = %d, want 404: %s", status, body)
	}
	if got := readColumn[string](ctx, t, db, "Refits", spanner.Key{refitBastionWatchID}, "StatusId"); got != "flight_test" {
		t.Errorf("Bastion Watch refit moved to %q through Anvil's route", got)
	}
}
