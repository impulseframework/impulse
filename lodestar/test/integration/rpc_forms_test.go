package integration

// rpc_forms_test (design plan §9): the client-form method runs with no transaction and
// refuses dry-run with 400; its armed reads return the caller's own view (the marshal's
// fees, the archivist's redactions, the cadet's refusal); the release's armed manifest
// read answers a typed receipt for the supercargo and the droid alike, and refuses a
// caller with no Read on the manifest; CompleteMission's settlement lands through the
// Paymaster role and its change record names the lead and the method, and no role.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"cloud.google.com/go/spanner"
	"github.com/impulseframework/impulse/access/accesstest"
	"github.com/impulseframework/impulse/accesstypes"
	initiator "github.com/impulseframework/impulse/db"
	"github.com/impulseframework/impulse/lodestar/pkg/auth/crew"
)

// briefingBody is CompileBriefing's answer as the wire carries it.
type briefingBody struct {
	Sector          string   `json:"sector"`
	Missions        int64    `json:"missions"`
	OpenMissions    int64    `json:"openMissions"`
	WorstHazard     int64    `json:"worstHazard"`
	FeesOutstanding string   `json:"feesOutstanding"`
	FeesRedacted    int64    `json:"feesRedacted"`
	Overdue         []string `json:"overdue"`
	HazardBoard     []struct {
		ShipName     string  `json:"shipName"`
		Subsystem    string  `json:"subsystem"`
		WorstReading float64 `json:"worstReading"`
	} `json:"hazardBoard"`
	HazardWithheld bool `json:"hazardWithheld"`
}

// TestCompileBriefing_clientForm drives the one method that runs outside a transaction.
//
// Demonstrates: rpc.client-form, rpc.armed-read, rpc.decision-as-data, rpc.dry-run, cell-masking.
func TestCompileBriefing_clientForm(t *testing.T) {
	t.Parallel()

	_, h, _ := sharedWorld(t)

	tests := []struct {
		name         string
		user         accesstypes.User
		body         string
		wantStatus   int
		wantMissions int64
		wantOpen     int64
		wantRedacted int64
		wantOverdue  int
		wantHazards  bool
		wantWithheld bool
	}{
		{
			// Every Anvil mission, every fee, one overdue (the quarantine courier; the
			// Corvid's deadline is a day ahead in the shared world), and the board the marshal may read.
			name: "the marshal's sheet carries every fee and the hazard board", user: "marshal",
			body: `{"includeHazards":true}`, wantStatus: http.StatusOK,
			wantMissions: 30, wantOpen: 23, wantRedacted: 0, wantOverdue: 1, wantHazards: true,
		},
		{
			// The dispatcher's grant admits the live missions; the board is not hers,
			// so the sheet says so instead of folding it.
			name: "the dispatcher's sheet is the live board, hazards withheld", user: "dispatcher",
			body: `{"includeHazards":true}`, wantStatus: http.StatusOK,
			wantMissions: 23, wantOpen: 23, wantRedacted: 0, wantOverdue: 1, wantWithheld: true,
		},
		{
			// The archivist's grant admits the seven closed missions and shows the fee on
			// the three completed ones: four redactions, counted by the body from the row
			// envelope, with no masking code of its own.
			name: "the archivist's sheet counts the redactions her grant makes", user: "archivist",
			body: `{}`, wantStatus: http.StatusOK,
			wantMissions: 7, wantOpen: 0, wantRedacted: 4,
		},
		{name: "a caller without the Execute grant is refused", user: "cadet", body: `{}`, wantStatus: http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			status, body := doRequestAs(t, h, tt.user, http.MethodPost, sectorPath(anvil, "compile-briefing"), tt.body)
			assertStatus(t, status, tt.wantStatus, body)
			if status != http.StatusOK {
				return
			}
			var got briefingBody
			if err := json.Unmarshal(body, &got); err != nil {
				t.Fatalf("json.Unmarshal(%s) error = %v", body, err)
			}
			if got.Sector != anvil || got.Missions != tt.wantMissions || got.OpenMissions != tt.wantOpen || got.FeesRedacted != tt.wantRedacted {
				t.Errorf("briefing = %+v, want %d missions, %d open, %d redacted in %s", got, tt.wantMissions, tt.wantOpen, tt.wantRedacted, anvil)
			}
			if len(got.Overdue) != tt.wantOverdue {
				t.Errorf("overdue = %v, want %d", got.Overdue, tt.wantOverdue)
			}
			if (len(got.HazardBoard) > 0) != tt.wantHazards || got.HazardWithheld != tt.wantWithheld {
				t.Errorf("hazard board = %d lines, withheld %v; want lines %v, withheld %v", len(got.HazardBoard), got.HazardWithheld, tt.wantHazards, tt.wantWithheld)
			}
		})
	}

	t.Run("a dry run is refused: there is no transaction to roll back", func(t *testing.T) {
		t.Parallel()

		status, body := doDryRunAs(t, h, "marshal", sectorPath(anvil, "compile-briefing"), `{}`)
		assertStatus(t, status, http.StatusBadRequest, body)
	})
}

// releasedBody is ReleaseConsignment's receipt as the wire carries it.
type releasedBody struct {
	ConsignmentID string `json:"consignmentId"`
	BondCode      string `json:"bondCode"`
	ReleasedAt    string `json:"releasedAt"`
}

// TestReleaseConsignment_armedManifest drives the release's armed read: the supercargo
// and the droid both get the receipt, from a manifest read under their own grants; a
// caller who may Execute but holds no Read on the manifest is refused before anything is
// stamped.
//
// Demonstrates: rpc.armed-read, rpc.typed-result, execute-condition, machine-identity.
func TestReleaseConsignment_armedManifest(t *testing.T) {
	t.Parallel()

	// The droid's grant this suite proves through its own outlet, pinned to the roles file (conditions-proven).
	accesstest.ProvesGrant(t, crew.Roles(), "DroidIngest", "Execute", "ReleaseConsignment", "releasedAt IS NULL")

	tests := []struct {
		name        string
		user        accesstypes.User
		prefix      string
		consignment string
		wantStatus  int
	}{
		{name: "the supercargo releases bond and gets the receipt", user: "supercargo", prefix: consoleAPI, consignment: consignmentPodID, wantStatus: http.StatusOK},
		{name: "the droid releases bond through its own outlet and gets the receipt", user: droidUser, prefix: "/droids", consignment: consignmentDronesID, wantStatus: http.StatusOK},
		{name: "a second release is the frame's refusal: the grant carries releasedAt IS NULL", user: "supercargo", prefix: consoleAPI, consignment: consignmentBullionID, wantStatus: http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, db, h := demoWorld(t)
			target := tt.prefix + "/sectors/" + anvil + "/release-consignment"
			status, body := doRequestAs(t, h, tt.user, http.MethodPost, target, fmt.Sprintf(`{"consignmentId":%q}`, tt.consignment))
			assertStatus(t, status, tt.wantStatus, body)
			if status != http.StatusOK {
				return
			}
			var got releasedBody
			if err := json.Unmarshal(body, &got); err != nil {
				t.Fatalf("json.Unmarshal(%s) error = %v", body, err)
			}
			if got.ConsignmentID != tt.consignment || !strings.HasPrefix(got.BondCode, "BND-ANV-") || got.ReleasedAt == "" {
				t.Errorf("receipt = %+v, want the bond code and the release instant", got)
			}
			if stamped := readColumn[spanner.NullTime](ctx, t, db, "Consignments", spanner.Key{tt.consignment}, "ReleasedAt"); !stamped.Valid {
				t.Error("ReleasedAt not stamped")
			}
		})
	}

	t.Run("an Execute grant without a Read on the manifest is refused by the armed read", func(t *testing.T) {
		t.Parallel()

		ctx := t.Context()
		db, err := prepareDatabase(ctx, t, migrationsSource, demoSeedSource)
		if err != nil {
			t.Fatal(err)
		}
		h := newTestApp(db, grants{accesstypes.Execute: {"ReleaseConsignment"}})
		status, body := doRequest(t, h, http.MethodPost, sectorPath(anvil, "release-consignment"), fmt.Sprintf(`{"consignmentId":%q}`, consignmentPodID))
		assertStatus(t, status, http.StatusForbidden, body)
		if stamped := readColumn[spanner.NullTime](ctx, t, db, "Consignments", spanner.Key{consignmentPodID}, "ReleasedAt"); stamped.Valid {
			t.Error("ReleasedAt stamped although the manifest read was refused")
		}
	})
}

// TestReleaseConsignment_onceForEveryRole holds the once-only rule where every role meets
// it. The Sector Marshal's Execute grant carries no condition, and the governor holds the
// marshal's role in every sector, so the frame lets both through to the body on cargo
// already released: the method itself refuses it, with a sentence that names the bond and
// when it left, and the release keeps the time it was first stamped with.
//
// Demonstrates: execute-condition, rpc.armed-read.
func TestReleaseConsignment_onceForEveryRole(t *testing.T) {
	t.Parallel()

	ctx, db, h := demoWorld(t)
	released := readColumn[spanner.NullTime](ctx, t, db, "Consignments", spanner.Key{consignmentBullionID}, "ReleasedAt")
	if !released.Valid {
		t.Fatal("the seed's bullion is not released: this suite needs cargo that already left bond")
	}

	tests := []struct {
		name string
		user accesstypes.User
	}{
		{name: "the marshal, whose grant carries no condition", user: "marshal"},
		{name: "the governor, who holds the marshal's role in every sector", user: "governor"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			status, body := doRequestAs(t, h, tt.user, http.MethodPost, sectorPath(anvil, "release-consignment"), fmt.Sprintf(`{"consignmentId":%q}`, consignmentBullionID))
			assertStatus(t, status, http.StatusConflict, body)
			for _, want := range []string{"BND-ANV-", "was already released, on ", "Cargo is released once."} {
				if !strings.Contains(string(body), want) {
					t.Errorf("refusal = %s, want it to say %q", body, want)
				}
			}
			if after := readColumn[spanner.NullTime](ctx, t, db, "Consignments", spanner.Key{consignmentBullionID}, "ReleasedAt"); !after.Valid || !after.Time.Equal(released.Time) {
				t.Errorf("ReleasedAt = %v, want the first release's %v kept", after, released)
			}
		})
	}
}

// TestCompleteMission_asPaymaster pins the role a body borrows: the Flight Lead holds no
// Update on Missions.settlement, so the settlement is posted through caller.As over the
// Paymaster role, and the settlement's change record names the lead by username and by
// her account's id, with her session and the method, CompleteMission, and names no role:
// the session acts as nobody else.
//
// Demonstrates: rpc.as-role, event-source.
func TestCompleteMission_asPaymaster(t *testing.T) {
	t.Parallel()

	ctx, db, h := demoWorld(t)

	status, body := doRequestAs(t, h, "lead", http.MethodPost, sectorPath(anvil, "complete-mission"), fmt.Sprintf(`{"missionId":%q}`, missionConvoyID))
	assertStatus(t, status, http.StatusOK, body)

	settled := readColumn[spanner.NullNumeric](ctx, t, db, "Missions", spanner.Key{missionConvoyID}, "Settlement")
	if !settled.Valid || settled.Numeric.FloatString(0) != "13500" {
		t.Errorf("Settlement = %v, want 13500 (fee 15000 less 1500 of expenses)", settled)
	}
	who, keys := latestChangeEventTouching(t, db, "Missions", missionConvoyID, "Settlement")
	if differs := who.differs(map[string]string{"ActorUsername": "lead", "ActorUserId": string(account(t, "lead")), "SessionId": columnSet, "Rpc": "CompleteMission"}); differs != "" {
		t.Errorf("who posted the settlement, as its change record says: %s; want the lead by username and account id, her session and the method, and no role", differs)
	}
	if len(keys) != 1 || keys[0] != "Settlement" {
		t.Errorf("the settlement's change record changed %v, want exactly [Settlement]", keys)
	}
	// The frame's stamp of the mission's state is the method's too.
	if who, _ := latestChangeEventTouching(t, db, "Missions", missionConvoyID, "StatusID"); who.RPC.StringVal != "CompleteMission" || who.ActorUsername.StringVal != "lead" {
		t.Errorf("the state's change record names %q through %q, want lead through CompleteMission", who.ActorUsername.StringVal, who.RPC.StringVal)
	}

	// The convoy's history, read through its route, names the lead and the method.
	posted := false
	var sources []string
	for _, change := range readHistory(t, h, "marshal", missionHistory(missionConvoyID, "")).Changes {
		sources = append(sources, change.Source)
		if change.Source == "lead, through the RPC CompleteMission" {
			posted = true
		}
		if strings.Contains(change.Source, "Paymaster") {
			t.Errorf("a change of the convoy's history says %q, want no role named", change.Source)
		}
	}
	if !posted {
		t.Errorf("who made the convoy's changes = %q, want a change by %q", sources, "lead, through the RPC CompleteMission")
	}
}

// latestChangeEventTouching returns the newest DataChangeEvents row for the table and
// row whose change set carries the field: who made the change, and the fields it changed.
func latestChangeEventTouching(t *testing.T, db *initiator.SpannerDB, tableName, rowID, field string) (who changeRecordWho, changeSetKeys []string) {
	t.Helper()

	iter := db.Single().Query(t.Context(), spanner.Statement{
		SQL: `SELECT ` + changeRecordWhoColumns + `, ChangeSet FROM DataChangeEvents
		       WHERE TableName = @table AND RowId = @row ORDER BY EventTime DESC, Sequence DESC`,
		Params: map[string]any{"table": tableName, "row": rowID},
	})
	defer iter.Stop()
	for {
		row, err := iter.Next()
		if err != nil {
			t.Fatalf("no change record touching %s.%s on %s: %v", tableName, field, rowID, err)
		}
		var changeSet spanner.NullJSON
		who, err := scanChangeRecordWho(row, &changeSet)
		if err != nil {
			t.Fatal(err)
		}
		set, _ := changeSet.Value.(map[string]any)
		if _, ok := set[field]; !ok {
			continue
		}
		keys := make([]string, 0, len(set))
		for k := range set {
			keys = append(keys, k)
		}

		return who, keys
	}
}
