// Demonstrates: execute-condition, @target, capability-envelope, @transition.join-path-root, @attribute.join-path.
package integration

// execute_conditions_test (design plan §9): for each conditional Execute grant in §7,
// the row's Execute list carries the method exactly when the condition holds; firing
// it on a row where it does not yields the uniform refusal, which says the record in a
// person's words and nothing else (no method's name, no id, no from-set or condition
// detail on the wire); HailShip and ReleaseConsignment prove the plain @target(Root)
// form, including NotFound for a cross-sector key.

import (
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/impulseframework/impulse/access/accesstest"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/lodestar/pkg/auth/crew"
)

func TestExecuteConditionsOnRows(t *testing.T) {
	t.Parallel()

	_, h, _ := sharedWorld(t)

	// The Execute grants this suite proves, each pinned to the roles file (conditions-proven).
	accesstest.ProvesGrant(t, crew.Roles(), "Cadet", "Execute", "ClaimMission", "hazard IN (1, 2)")
	accesstest.ProvesGrant(t, crew.Roles(), "Pilot", "Execute", "ClaimMission", "hazard <= subject.clearance AND (requiredCert IS NULL OR requiredCert IN subject.certifications)")
	accesstest.ProvesGrant(t, crew.Roles(), "Pilot", "Execute", "HailShip", "hangarZone != 'quarantine'")
	accesstest.ProvesGrant(t, crew.Roles(), "FlightLead", "Execute", "CompleteMission", "assignedSquadron IN subject.squadrons")
	accesstest.ProvesGrant(t, crew.Roles(), "FlightLead", "Execute", "FailMission", "assignedSquadron IN subject.squadrons")
	accesstest.ProvesGrant(t, crew.Roles(), "BookingAgent", "Execute", "StandDownMission", "bookedBy = subject")
	accesstest.ProvesGrant(t, crew.Roles(), "Supercargo", "Execute", "ReleaseConsignment", "releasedAt IS NULL")

	// Each case: the persona's per-row Execute envelope over one list, pinned for the
	// rows the persona can see, followed by one refused fire on a row whose condition
	// (or from-set) fails and one admitted fire where both hold.
	envelopes := []struct {
		name   string
		user   accesstypes.User
		target string
		want   map[string][]any
	}{
		{
			// Cadet's ClaimMission grant carries hazard IN (1, 2): Claim lights on the
			// open low-hazard rows only (the courier is on hold, the tow failed).
			name:   "cadet: Claim lights per row by hazard and from-set",
			user:   "cadet",
			target: sectorPath(anvil, "missions?capabilities=Execute"),
			want: map[string][]any{
				missionHaulerID:     {"ClaimMission"},
				missionQuarantineID: {"ClaimMission"},
				missionCourierID:    {},
				missionTowID:        {},
			},
		},
		{
			// Pilot's grant carries the clearance and certification rule; the hauler
			// (hazard 2, no cert) is claimable, the Corvid is already claimed.
			name:   "pilot: Claim follows clearance and certification",
			user:   "pilot",
			target: sectorPath(anvil, "missions?capabilities=Execute"),
			want: map[string][]any{
				missionHaulerID:     {"ClaimMission"},
				missionQuarantineID: {"ClaimMission"},
				missionCorvidID:     {},
			},
		},
		{
			// Flight Lead holds Launch/Hold/Resume unconditionally and Complete/Fail
			// under assignedSquadron IN subject.squadrons: on Hammer's underway convoy
			// every edge from underway lights; on Hammer's claimed Corvid only Launch.
			name:   "lead: Complete and Fail light on own squadron's underway mission",
			user:   "lead",
			target: sectorPath(anvil, "missions?capabilities=Execute"),
			want: map[string][]any{
				missionConvoyID: {"CompleteMission", "FailMission", "HoldMission"},
				missionCorvidID: {"LaunchMission"},
				missionPodID:    {},
			},
		},
		{
			// Booking Agent's StandDown grant carries bookedBy = subject: it lights on
			// Bex's own open/claimed/on-hold bookings and never on the Marshal's convoy.
			name:   "booking: Stand Down lights on own bookings from the three sources",
			user:   "booking",
			target: sectorPath(anvil, "missions?capabilities=Execute"),
			want: map[string][]any{
				missionHaulerID:     {"StandDownMission"},
				missionCorvidID:     {"StandDownMission"},
				missionCourierID:    {"StandDownMission"},
				missionQuarantineID: {"StandDownMission"},
				missionConvoyID:     {},
				missionBullionID:    {},
			},
		},
		{
			// Pilot's HailShip grant carries hangarZone != 'quarantine' on the plain
			// @target(Ship) form; the Lantern is in Quarantine Bay and out of view.
			name:   "pilot: Hail lights on ships outside quarantine",
			user:   "pilot",
			target: sectorPath(anvil, "ships?capabilities=Execute"),
			want: map[string][]any{
				shipKingfisherID:   {"HailShip"},
				shipStubbornMuleID: {"HailShip"},
			},
		},
		{
			// Supercargo's ReleaseConsignment grant carries releasedAt IS NULL.
			name:   "supercargo: Release lights while in bond only",
			user:   "supercargo",
			target: sectorPath(anvil, "consignments?capabilities=Execute&limit=100"),
			want: map[string][]any{
				consignmentPodID:     {"ReleaseConsignment"},
				consignmentDronesID:  {"ReleaseConsignment"},
				consignmentBullionID: {},
			},
		},
		{
			// The Marshal's grants are unconditional: every legal edge lights, the
			// contrast row to the Pilot's. AttachMissionDocument is a plain @target
			// method with no transition, so it lights on every row, and so do the four
			// that give and take a role on the mission, a person's or a group's.
			name:   "marshal: every legal edge lights",
			user:   "marshal",
			target: sectorPath(anvil, "missions?capabilities=Execute"),
			want: map[string][]any{
				missionHaulerID:  {"AttachMissionDocument", "ClaimMission", "GiveCrewGroupRoleOnMission", "GiveCrewRoleOnMission", "StandDownMission", "TakeCrewGroupRoleOnMission", "TakeCrewRoleOnMission"},
				missionCorvidID:  {"AttachMissionDocument", "GiveCrewGroupRoleOnMission", "GiveCrewRoleOnMission", "LaunchMission", "StandDownMission", "TakeCrewGroupRoleOnMission", "TakeCrewRoleOnMission"},
				missionConvoyID:  {"AttachMissionDocument", "CompleteMission", "FailMission", "GiveCrewGroupRoleOnMission", "GiveCrewRoleOnMission", "HoldMission", "TakeCrewGroupRoleOnMission", "TakeCrewRoleOnMission"},
				missionCourierID: {"AttachMissionDocument", "GiveCrewGroupRoleOnMission", "GiveCrewRoleOnMission", "ResumeMission", "StandDownMission", "TakeCrewGroupRoleOnMission", "TakeCrewRoleOnMission"},
				missionPodID:     {"AttachMissionDocument", "GiveCrewGroupRoleOnMission", "GiveCrewRoleOnMission", "TakeCrewGroupRoleOnMission", "TakeCrewRoleOnMission"},
			},
		},
		{
			name:   "marshal: Scrap lights from its three bays",
			user:   "marshal",
			target: sectorPath(anvil, "refits?capabilities=Execute"),
			want: map[string][]any{
				refitLanternID:     {"InspectShip"},
				refitMuleID:        {"BeginRefit", "ScrapShip"},
				refitSamaritanID:   {"ScrapShip", "StartFlightTest"},
				refitRustyAnchorID: {},
			},
		},
	}
	for _, tt := range envelopes {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			status, body := doRequestAs(t, h, tt.user, http.MethodGet, tt.target, "")
			assertStatus(t, status, http.StatusOK, body)
			seen := make(map[string]bool, len(tt.want))
			for _, row := range decodeRows(t, body) {
				id, _ := row["id"].(string)
				want, pinned := tt.want[id]
				if !pinned {
					continue
				}
				seen[id] = true
				caps, _ := row["zzCapabilities"].(map[string]any)
				got, _ := caps["Execute"].([]any)
				if got == nil {
					got = []any{}
				}
				slices.SortFunc(got, func(a, b any) int { return strings.Compare(fmt.Sprint(a), fmt.Sprint(b)) })
				if !reflect.DeepEqual(got, want) {
					t.Errorf("row %s Execute = %v, want %v", id, got, want)
				}
			}
			for id := range tt.want {
				if !seen[id] {
					t.Errorf("row %s missing from the response", id)
				}
			}
		})
	}
}

// TestExecuteConditionsFired fires the same grants against rows on both sides of
// each condition; the refusals never name the reason.
func TestExecuteConditionsFired(t *testing.T) {
	t.Parallel()

	_, _, h := demoWorld(t)

	fires := []struct {
		name       string
		user       accesstypes.User
		sector     string
		route      string
		body       string
		wantStatus int
		// wantSaid is the whole sentence a refused caller is told.
		wantSaid string
	}{
		{
			name:       "cadet claims a hazard-2 mission",
			user:       "cadet",
			sector:     anvil,
			route:      "claim-mission",
			body:       fmt.Sprintf(`{"missionId":%q,"squadronId":%q}`, missionQuarantineID, squadronTongsID),
			wantStatus: http.StatusOK,
		},
		{
			name:       "pilot is refused the hazard-4 convoy by the grant, not the body",
			user:       "pilot",
			sector:     anvil,
			route:      "claim-mission",
			body:       fmt.Sprintf(`{"missionId":%q,"squadronId":%q}`, missionConvoyID, squadronTongsID),
			wantStatus: http.StatusForbidden,
			wantSaid:   "You may not do this to this mission.",
		},
		{
			name:       "booking may not stand down the marshal's booking",
			user:       "booking",
			sector:     anvil,
			route:      "stand-down-mission",
			body:       fmt.Sprintf(`{"missionId":%q}`, missionConvoyID),
			wantStatus: http.StatusForbidden,
			wantSaid:   "You may not do this to this mission.",
		},
		{
			name:       "lead may not complete another squadron's mission",
			user:       "lead",
			sector:     anvil,
			route:      "complete-mission",
			body:       fmt.Sprintf(`{"missionId":%q}`, missionCourierID),
			wantStatus: http.StatusForbidden,
			wantSaid:   "You may not do this to this mission.",
		},
		{
			name:       "pilot hails a docked ship (plain located-row form): a touch answers No Content",
			user:       "pilot",
			sector:     anvil,
			route:      "hail-ship",
			body:       fmt.Sprintf(`{"shipId":%q}`, shipKingfisherID),
			wantStatus: http.StatusNoContent,
		},
		{
			name:       "pilot may not hail the quarantined Lantern",
			user:       "pilot",
			sector:     anvil,
			route:      "hail-ship",
			body:       fmt.Sprintf(`{"shipId":%q}`, shipLanternID),
			wantStatus: http.StatusForbidden,
			wantSaid:   "You may not do this to this ship.",
		},
		{
			name:       "a Bastion ship through Anvil's route is NotFound, never Forbidden",
			user:       "marshal",
			sector:     anvil,
			route:      "hail-ship",
			body:       fmt.Sprintf(`{"shipId":%q}`, shipBastionWatchID),
			wantStatus: http.StatusNotFound,
			wantSaid:   "This ship does not exist.",
		},
		{
			name:       "a ship that is nowhere is NotFound in the same words, so neither says a row is there",
			user:       "marshal",
			sector:     anvil,
			route:      "hail-ship",
			body:       `{"shipId":"70000000-0000-4000-8000-0000000000ff"}`,
			wantStatus: http.StatusNotFound,
			wantSaid:   "This ship does not exist.",
		},
		{
			name:       "supercargo releases a consignment once",
			user:       "supercargo",
			sector:     anvil,
			route:      "release-consignment",
			body:       fmt.Sprintf(`{"consignmentId":%q}`, consignmentPodID),
			wantStatus: http.StatusOK,
		},
		{
			name:       "the second release is the frame's uniform Forbidden",
			user:       "supercargo",
			sector:     anvil,
			route:      "release-consignment",
			body:       fmt.Sprintf(`{"consignmentId":%q}`, consignmentBullionID),
			wantStatus: http.StatusForbidden,
			wantSaid:   "You may not do this to this consignment.",
		},
		{
			name:       "a Bastion consignment through Anvil's route is NotFound",
			user:       "supercargo",
			sector:     anvil,
			route:      "release-consignment",
			body:       fmt.Sprintf(`{"consignmentId":%q}`, consignmentRelayID),
			wantStatus: http.StatusNotFound,
			wantSaid:   "This consignment does not exist.",
		},
	}
	for _, tt := range fires {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			status, body := doRequestAs(t, h, tt.user, http.MethodPost, sectorPath(tt.sector, tt.route), tt.body)
			if status != tt.wantStatus {
				t.Fatalf("status = %d, want %d: %s", status, tt.wantStatus, body)
			}
			if tt.wantStatus == http.StatusNotFound {
				if got := refusalMessage(t, body); got != tt.wantSaid {
					t.Errorf("answer = %q, want %q: the record in a person's words, and neither its struct's name nor the row's id", got, tt.wantSaid)
				}
			}
			if tt.wantStatus == http.StatusForbidden {
				if got := refusalMessage(t, body); got != tt.wantSaid {
					t.Errorf("refusal = %q, want %q: the record in a person's words, and neither the method nor the row", got, tt.wantSaid)
				}
				for _, leak := range []string{"hazard", "subject", "IN (", "from", "condition"} {
					if strings.Contains(string(body), leak) {
						t.Errorf("refusal leaks %q: %s", leak, body)
					}
				}
			}
		})
	}
}
