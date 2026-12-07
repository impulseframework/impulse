//go:build skipAuth

package integration

import (
	"net/http"
	"testing"
	"time"

	"cloud.google.com/go/civil"
	"cloud.google.com/go/spanner"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/access/accesstest"
	"github.com/impulseframework/impulse/accesstypes"
)

// TestLogbook_sectorDelete proves, on the served stack, the logbook of the people a
// sector's delete reaches: the stoker holds a role in Kiln alone, so the account is
// Kiln's and goes with it, and the commuter holds a role in Kiln and one in Anvil, so the
// account stays. The question counts the stoker's entries beside the accounts and the
// roles; the delete takes them, and the commuter's entries stand.
func TestLogbook_sectorDelete(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	s := newServed(ctx, t)
	hq := newBrowser(t, s, consoleAPI)
	hq.signIn(ctx, "governor")

	const (
		closer          accesstypes.Role = "SectorCloser"
		sectorsResource                  = accesstypes.Resource("Sectors")
	)
	// No role the release ships deletes a sector: the governor is given one that does, as
	// in the tenant delete's tests.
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

	kiln := foundSector(ctx, t, s, hq, "Kiln", "Near frontier", "2226-11-02", "kiln-founder")
	seat := func(username string, sectors ...string) string {
		t.Helper()

		id := s.seedCrewAccount(ctx, t, username, nil).String()
		for _, sector := range sectors {
			status, body := hq.Do(ctx, http.MethodPost, consoleAPI+"/assign-crew-role", []byte(`{"userId":"`+id+`","role":"Cadet","domain":"`+sector+`"}`))
			assertStatus(t, status, http.StatusNoContent, body)
		}

		return id
	}
	stokerID := seat("kiln-stoker", kiln)
	commuterID := seat("kiln-commuter", kiln, anvil)

	// Each writes entries, put in the table as the logbook's route writes them.
	var entries []*spanner.Mutation
	for userID, n := range map[string]int{stokerID: 2, commuterID: 3} {
		for range n {
			entries = append(entries, spanner.InsertMap("LogbookEntries", map[string]any{
				"Id": newID(t), "UserId": userID, "WrittenOn": civil.Date{Year: 2226, Month: 11, Day: 20},
				"Title": "A watch at Kiln", "Entry": "Quiet.",
			}))
		}
	}
	if _, err := s.db.Apply(ctx, entries); err != nil {
		t.Fatalf("writing the logbook entries: %v", err)
	}

	setSectorDisabled(ctx, t, hq, kiln, true)
	status, body := hq.Do(ctx, http.MethodPatch, consoleAPI+"/resources", []byte(`[{"op":"remove","path":"/sectors/`+kiln+`"}]`))
	assertStatus(t, status, http.StatusPreconditionRequired, body)
	const counted = "Delete this sector and everything under it: 2 logbook entries, 2 accounts, 3 roles held. This can't be undone."
	if got := refusalMessage(t, body); got != counted {
		t.Errorf("the question = %q, want %q", got, counted)
	}
	if n := rowsWhere(ctx, t, s, "LogbookEntries", "UserId", stokerID); n != 2 {
		t.Errorf("the stoker has %d logbook entries after the question, want 2", n)
	}

	status, body = hq.Do(ctx, http.MethodPatch, consoleAPI+"/resources", []byte(`[{"op":"remove","path":"/sectors/`+kiln+`","value":{"everythingUnder":true,"token":"`+deleteToken(t, body)+`"}}]`))
	assertStatus(t, status, http.StatusOK, body)

	if crewAccountExists(t, s.db, stokerID) {
		t.Error("the stoker's account still exists, want it deleted with Kiln: it was Kiln's alone")
	}
	if n := rowsWhere(ctx, t, s, "LogbookEntries", "UserId", stokerID); n != 0 {
		t.Errorf("the stoker has %d logbook entries after Kiln's delete, want none: they go with the account", n)
	}
	if !crewAccountExists(t, s.db, commuterID) {
		t.Error("the commuter's account is gone, want it standing: the commuter holds a role in Anvil")
	}
	if n := rowsWhere(ctx, t, s, "LogbookEntries", "UserId", commuterID); n != 3 {
		t.Errorf("the commuter has %d logbook entries after Kiln's delete, want the 3 standing", n)
	}
}
