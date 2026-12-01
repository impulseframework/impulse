package integration

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/impulseframework/impulse/accesstypes"
)

// TestGeneratedIdentityPersonalDataFilterTravelsInTheBody pins that a person's username is
// personal data on the crew's generated management: on the users table's declaration, the
// accounts, the sessions, the held roles, the watch desk, the audit log, and a sector's
// people, roles held and audit log; and so is an email address (the accounts', the mailed
// links', a sector's invitations'), the failed sign-ins' subject and the audit log's
// subjectName, which hold a username or an address. A list filtered by one of these in
// its URL is refused, so no address, bookmark or request log holds one; the same filter in
// the request's body, posted to the same route, is answered.
func TestGeneratedIdentityPersonalDataFilterTravelsInTheBody(t *testing.T) {
	t.Parallel()

	_, h, _ := sharedWorld(t)
	tests := []struct {
		name  string
		user  accesstypes.User
		route string
		field string
	}{
		{name: "the users table's declaration", user: "governor", route: consoleAPI + "/" + crewAccountsPath, field: "username"},
		{name: "the accounts", user: "governor", route: consoleAPI + "/" + crewListedAccountsPath, field: "username"},
		{name: "the sessions", user: "governor", route: consoleAPI + "/" + crewListedSessionsPath, field: "username"},
		{name: "the roles held", user: "governor", route: consoleAPI + "/" + heldRolesPath, field: "username"},
		{name: "the watch desk, by whom a session is held as", user: "governor", route: watchDeskList, field: "principalUsername"},
		{name: "the audit log, by who acted", user: "governor", route: consoleAPI + "/" + crewAuditPath, field: "actorUsername"},
		{name: "Anvil's people", user: "governor", route: sectorPath(anvil, sectorPeoplePath), field: "username"},
		{name: "the roles held at Anvil", user: "governor", route: sectorPath(anvil, sectorRolesPath), field: "username"},
		{name: "Anvil's audit log, by who acted", user: "governor", route: sectorPath(anvil, crewSectorAuditPath), field: "actorUsername"},
		{name: "the accounts, by the email address", user: "governor", route: consoleAPI + "/" + crewListedAccountsPath, field: "email"},
		{name: "the mailed links, by the address", user: "governor", route: consoleAPI + "/crew-listed-mail-links", field: "email"},
		{name: "Anvil's invitations, by the address", user: "governor", route: sectorPath(anvil, sectorInvitationsPath), field: "email"},
		{name: "the failed sign-ins, by the name typed", user: "governor", route: consoleAPI + "/crew-listed-sign-in-attempts", field: "subject"},
		{name: "the audit log, by whom or what an act was done to", user: "governor", route: consoleAPI + "/" + crewAuditPath, field: "subjectName"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			status, body := doRequestAs(t, h, tt.user, http.MethodGet, tt.route+"?limit=1&filter="+tt.field+":eq:governor", "")
			assertStatus(t, status, http.StatusBadRequest, body)
			if want := "cannot filter on sensitive field in URL: " + tt.field; !strings.Contains(string(body), want) {
				t.Errorf("the refusal = %s, want it to say %q", body, want)
			}
			status, body = doRequestAs(t, h, tt.user, http.MethodPost, tt.route+"?limit=1", postedFilter(t, tt.field+":eq:governor"))
			assertStatus(t, status, http.StatusOK, body)
		})
	}
}

// postedFilter is the body of a list's request that carries the filter, {"filter": "..."},
// as the browser library posts a filter that reaches personal data.
func postedFilter(t *testing.T, filter string) string {
	t.Helper()

	body, err := json.Marshal(map[string]string{"filter": filter})
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}

	return string(body)
}
