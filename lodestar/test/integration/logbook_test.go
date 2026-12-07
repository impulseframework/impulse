package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/spanner"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/access/accesstest"
	"github.com/impulseframework/impulse/accesstypes"
	initiator "github.com/impulseframework/impulse/db"
	"github.com/impulseframework/impulse/lodestar/pkg/auth/crew"
	"github.com/impulseframework/impulse/resource/live"
)

// The logbook is each crew member's own: LogbookEntries is a table whose rows each belong
// to one account (@belongsToAccount on UserId). Its routes are the whole application's,
// at the address with no sector in it, and no role of the crew names it: every account
// reaches its own entries with no role, the server fills the account from whoever writes
// the row, and nobody else reaches them unless a role of the whole application names the
// table. An entry may continue an earlier one (ContinuesID, whose picker lists the
// logbook), and its change history keeps the continued entry's title with the account it
// belonged to, so the crew member reads that title in the history, still after the
// earlier entry is deleted.
//
// Demonstrates: @belongsToAccount, change-history.own-row-names.

const (
	logbookRoute = consoleAPI + "/logbook-entries"
	logbookTable = "LogbookEntries"
)

// logbookFields are the logbook's fields as a grant names them.
var logbookFields = []string{"userId", "writtenOn", "title", "continuesId", "entry"}

// logbookEntry writes one entry as user through the consolidated route, with the value's
// fields, and answers its id.
func logbookEntry(t *testing.T, h http.Handler, user accesstypes.User, value string) string {
	t.Helper()

	status, body := logbookOp(t, h, user, "add", "/logbook-entries", value)
	assertStatus(t, status, http.StatusOK, body)

	return createdEntry(t, body)
}

// createdEntry reads the id of the one entry a consolidated write created.
func createdEntry(t *testing.T, body []byte) string {
	t.Helper()

	ids, _ := decodeRow(t, body)["logbookEntries"].([]any)
	if len(ids) != 1 {
		t.Fatalf("the write's created entries = %v, want one: %s", ids, body)
	}
	id, _ := ids[0].(string)

	return id
}

// logbookOp sends one operation on the logbook as user through the consolidated route.
func logbookOp(t *testing.T, h http.Handler, user accesstypes.User, op, path, value string) (status int, body []byte) {
	t.Helper()

	return doRequestAs(t, h, user, http.MethodPatch, "/console/api/resources", operations(op, path, value))
}

// operations is the consolidated route's body of one operation.
func operations(op, path, value string) string {
	if value == "" {
		return fmt.Sprintf(`[{"op":%q,"path":%q}]`, op, path)
	}

	return fmt.Sprintf(`[{"op":%q,"path":%q,"value":%s}]`, op, path, value)
}

// entryValue is the body of an entry with the title, written on the first of December,
// continuing the entry continues names ("" for none).
func entryValue(title, continues string) string {
	value := fmt.Sprintf(`{"writtenOn":"2226-12-01","title":%q,"entry":"What happened on %s."`, title, title)
	if continues != "" {
		value += fmt.Sprintf(`,"continuesId":%q`, continues)
	}

	return value + "}"
}

// logbookList reads the logbook's list as user, by id.
func logbookList(t *testing.T, h http.Handler, user accesstypes.User) map[string]map[string]any {
	t.Helper()

	status, body := doRequestAs(t, h, user, http.MethodGet, logbookRoute+"?limit=all", "")
	assertStatus(t, status, http.StatusOK, body)

	return rowsByID(t, decodeRows(t, body), "id")
}

// entriesOf counts the entries that belong to the account, read past the API.
func entriesOf(ctx context.Context, t *testing.T, db *initiator.SpannerDB, userID string) int64 {
	t.Helper()

	stmt := spanner.NewStatement("SELECT COUNT(*) FROM LogbookEntries WHERE UserId = @user")
	stmt.Params["user"] = userID
	var n int64
	if err := db.Single().Query(ctx, stmt).Do(func(row *spanner.Row) error {
		return row.Column(0, &n)
	}); err != nil {
		t.Fatalf("counting the logbook entries of %s: %v", userID, err)
	}

	return n
}

// TestLogbook_ownRows proves who reaches a crew member's logbook: the member, who holds a
// role in two sectors, writes an entry at the address with no sector in it and lists it,
// the server filling the account; a write that names another account is answered as one
// that names a sector's tenant column; another member lists none of it, and a read, the
// history, an update and a delete of it by its id are each answered as for a row that is
// not there, leaving it as it was; a member who holds no role anywhere writes and lists
// their own; the role file names the table nowhere; and the global digest of a person with
// no role lists the table under a condition.
func TestLogbook_ownRows(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	w := newTenantListsWorld(t)
	// nell holds no role anywhere.
	w.ids["nell"] = string(makeCrewAccount(ctx, t, w.db, "nell"))

	// bo is a Pilot at Anvil and at Bastion.
	entry := logbookEntry(t, w.h, "bo", entryValue("Bastion approach", ""))
	listed := logbookList(t, w.h, "bo")
	if row := listed[entry]; len(listed) != 1 || row == nil || row["userId"] != w.ids["bo"] || row["title"] != "Bastion approach" {
		t.Errorf("bo's list = %v, want the one entry, which belongs to bo's account", listed)
	}

	t.Run("a write that names another account is answered as one that names a sector's tenant column", func(t *testing.T) {
		// ada is a Cadet at Anvil, who files Anvil's distress calls.
		status, body := logbookOp(t, w.h, "ada", "add", "/logbook-entries",
			fmt.Sprintf(`{"writtenOn":"2226-12-01","title":"Not mine","entry":"x","userId":%q}`, w.ids["bo"]))
		sectorStatus, sectorBody := doRequestAs(t, w.h, "ada", http.MethodPatch, "/console/api/resources",
			operations("add", opPath(anvil, "distress-calls"), fmt.Sprintf(`{"summary":"Not mine","severity":2,"sectorId":%q}`, anvil)))
		if status != http.StatusBadRequest || status != sectorStatus {
			t.Errorf("the create naming another account = %d %s, want 400 as the create naming its sector = %d %s", status, body, sectorStatus, sectorBody)
		}
		if got, want := refusalMessage(t, body), strings.ReplaceAll(refusalMessage(t, sectorBody), "sectorId", "userId"); got != want {
			t.Errorf("the create naming another account says %q, want the sector's words for its tenant column, %q", got, want)
		}
		if n := entriesOf(ctx, t, w.db, w.ids["bo"]); n != 1 {
			t.Errorf("bo's account holds %d entries, want his one", n)
		}
		if n := entriesOf(ctx, t, w.db, w.ids["ada"]); n != 0 {
			t.Errorf("ada's account holds %d entries, want none", n)
		}
	})

	t.Run("another member lists none of it, and a read, the history, an update and a delete of it by its id are answered as for a row that is not there", func(t *testing.T) {
		if listed := logbookList(t, w.h, "ada"); len(listed) != 0 {
			t.Errorf("ada's list = %v, want none of bo's entries", listed)
		}
		nowhere, err := impulse.NewUUID()
		if err != nil {
			t.Fatalf("impulse.NewUUID: %v", err)
		}
		for _, tt := range []struct {
			name string
			ask  func(id string) (int, []byte)
		}{
			{name: "a read", ask: func(id string) (int, []byte) {
				return doRequestAs(t, w.h, "ada", http.MethodGet, logbookRoute+"/"+id, "")
			}},
			{name: "the history", ask: func(id string) (int, []byte) {
				return doRequestAs(t, w.h, "ada", http.MethodGet, logbookRoute+"/"+id+"/changes", "")
			}},
			{name: "an update", ask: func(id string) (int, []byte) {
				return logbookOp(t, w.h, "ada", "patch", "/logbook-entries/"+id, `{"title":"Taken"}`)
			}},
			{name: "a delete", ask: func(id string) (int, []byte) {
				return logbookOp(t, w.h, "ada", "remove", "/logbook-entries/"+id, "")
			}},
		} {
			status, body := tt.ask(entry)
			wantStatus, wantBody := tt.ask(nowhere.String())
			if status != wantStatus || status != http.StatusNotFound || string(body) != strings.ReplaceAll(string(wantBody), nowhere.String(), entry) {
				t.Errorf("%s of bo's entry by ada = %d %s, want 404 as of an id that is no entry: %d %s", tt.name, status, body, wantStatus, wantBody)
			}
		}
		if got := readColumn[string](ctx, t, w.db, logbookTable, spanner.Key{entry}, "Title"); got != "Bastion approach" {
			t.Errorf("bo's entry is titled %q after ada's requests, want it as bo wrote it", got)
		}
	})

	t.Run("a member who holds no role anywhere writes and lists their own", func(t *testing.T) {
		own := logbookEntry(t, w.h, "nell", entryValue("First watch", ""))
		listed := logbookList(t, w.h, "nell")
		if len(listed) != 1 || listed[own] == nil || listed[own]["userId"] != w.ids["nell"] {
			t.Errorf("nell's list = %v, want her one entry", listed)
		}
	})

	t.Run("the role file names the table nowhere", func(t *testing.T) {
		roles, err := os.ReadFile("../../pkg/auth/crew/roles.json")
		if err != nil {
			t.Fatalf("reading the crew's role file: %v", err)
		}
		if strings.Contains(string(roles), logbookTable) {
			t.Errorf("the crew's role file names %s", logbookTable)
		}
	})

	t.Run("the global digest of a person with no role lists the table under a condition", func(t *testing.T) {
		digest := digestAs(t, w.h, "nell", "/console/api/permission-digest")
		if got := digest[logbookTable]["List"]; got != accesstypes.DigestConditional {
			t.Errorf("nell's global digest says List on %s is %q, want %q: %v", logbookTable, got, accesstypes.DigestConditional, digest)
		}
	})
}

// giveLogbookRole makes a role of the whole application at run time that grants each
// permission on LogbookEntries and on every field of it with no condition, gives it to
// the person, and waits until the engine answers the person's Read on the table.
func (w *tenantListsWorld) giveLogbookRole(ctx context.Context, t *testing.T, name string, role accesstypes.Role, permissions ...accesstypes.Permission) {
	t.Helper()

	manager := w.engine.UserManager()
	global := accesstypes.GlobalPolicyScope()
	if err := manager.AddRole(ctx, global, role, "Reads every crew member's logbook."); err != nil {
		t.Fatalf("access.UserManager.AddRole(%s) error = %v", role, err)
	}
	var rows []access.GrantRow
	for _, permission := range permissions {
		for _, res := range withFields(logbookTable, logbookFields...) {
			rows = append(rows, access.GrantRow{Permission: permission, Resource: res})
		}
	}
	if err := manager.AddRoleGrants(ctx, global, role, rows...); err != nil {
		t.Fatalf("access.UserManager.AddRoleGrants(%s) error = %v", role, err)
	}
	user := accesstypes.User(w.ids[name])
	if err := manager.AddUserRoles(ctx, global, user, role); err != nil {
		t.Fatalf("access.UserManager.AddUserRoles(%s, %s) error = %v", name, role, err)
	}
	if d := accesstest.Decision(ctx, t, w.engine.ForUser(user), accesstypes.GlobalScope(), accesstypes.Read, logbookTable, time.Now().Add(15*time.Second)); !d.IsGranted() {
		t.Fatalf("Read on %s for %s holding %s = %s, want granted", logbookTable, name, role, d)
	}
}

// TestLogbook_aRoleOfTheWholeApplication proves who else reaches the logbook: the holder
// of a role of the whole application made at run time, which grants List and Read on the
// table and every field of it with no condition, lists every person's entries.
func TestLogbook_aRoleOfTheWholeApplication(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	w := newTenantListsWorld(t)
	w.ids["nell"] = string(makeCrewAccount(ctx, t, w.db, "nell"))
	w.ids["keeper"] = string(makeCrewAccount(ctx, t, w.db, "keeper"))
	bos := logbookEntry(t, w.h, "bo", entryValue("Bastion approach", ""))
	nells := logbookEntry(t, w.h, "nell", entryValue("First watch", ""))

	w.giveLogbookRole(ctx, t, "keeper", "LogbookKeeper", accesstypes.List, accesstypes.Read)
	if listed := logbookList(t, w.h, "keeper"); listed[bos] == nil || listed[nells] == nil {
		t.Errorf("the keeper's list = %v, want bo's entry and nell's", listed)
	}
}

// logbookHistory reads the history of an entry as user, and the raw page with it.
func logbookHistory(t *testing.T, h http.Handler, user accesstypes.User, id string) (page changeHistoryPage, raw []byte) {
	t.Helper()

	status, body := doRequestAs(t, h, user, http.MethodGet, logbookRoute+"/"+id+"/changes", "")
	assertStatus(t, status, http.StatusOK, body)

	return decodeHistory(t, body), body
}

// decodeHistory decodes a page of a record's history.
func decodeHistory(t *testing.T, body []byte) changeHistoryPage {
	t.Helper()

	var page changeHistoryPage
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatalf("json.Unmarshal() error = %v: %s", err, body)
	}

	return page
}

// continuesChanges reads the continuesId change of each record of a page, oldest first,
// as the old and the new value, each the name where the page gives one and the id where
// it does not, beside each other; a record that changed no continuesId reads "-".
func continuesChanges(t *testing.T, page changeHistoryPage) []string {
	t.Helper()

	shown := func(raw json.RawMessage, name string) string {
		if name != "" {
			return name
		}
		if len(raw) == 0 {
			return ""
		}
		if text := jsonText(t, raw); text != "null" {
			return text
		}

		return ""
	}
	var changes []string
	for i := len(page.Changes) - 1; i >= 0; i-- {
		change, ok := page.Changes[i].field("continuesId")
		if !ok {
			changes = append(changes, "-")

			continue
		}
		changes = append(changes, shown(change.Old, change.OldName)+" > "+shown(change.New, change.NewName))
	}

	return changes
}

// TestLogbook_keptNames proves the name a change record keeps of a row of the logbook: a
// member who holds no role anywhere writes Day one, Day two continuing Day one, and Day
// three, then points Day two at Day three. The list draws Continues by the title; the
// stored records keep each title with the member's account beside it; the member's history
// of Day two names both entries, and no field of the page carries an account; once Day one
// is deleted the history still names it. Another member who names the first member's entry
// is answered as for a row that is not there. The holder of a role of the whole application
// that lists the logbook reads every name; the holder of one that reads it and does not
// list it reads the ids.
func TestLogbook_keptNames(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	w := newTenantListsWorld(t)
	for _, name := range []string{"nell", "lister", "reader"} {
		w.ids[name] = string(makeCrewAccount(ctx, t, w.db, accesstypes.User(name)))
	}
	dayOne := logbookEntry(t, w.h, "nell", entryValue("Day one", ""))
	dayTwo := logbookEntry(t, w.h, "nell", entryValue("Day two", dayOne))
	dayThree := logbookEntry(t, w.h, "nell", entryValue("Day three", ""))
	status, body := logbookOp(t, w.h, "nell", "patch", "/logbook-entries/"+dayTwo, fmt.Sprintf(`{"continuesId":%q}`, dayThree))
	assertStatus(t, status, http.StatusOK, body)

	if got := logbookList(t, w.h, "nell")[dayTwo]["continuesName"]; got != "Day three" {
		t.Errorf("nell's list answers continuesName %v for Day two, want Day three", got)
	}

	nell := w.ids["nell"]
	changeSets := storedChangeSets(t, w.db, logbookTable, dayTwo)
	if len(changeSets) != 2 {
		t.Fatalf("Day two has %d change records, want its create's and its update's", len(changeSets))
	}
	for i, want := range []storedChange{
		{Old: nil, New: dayOne, OldName: "", NewName: "Day one", OldNameAccount: "", NewNameAccount: nell},
		{Old: dayOne, New: dayThree, OldName: "Day one", NewName: "Day three", OldNameAccount: nell, NewNameAccount: nell},
	} {
		if got := changeSets[i]["ContinuesID"]; got != want {
			t.Errorf("record %d's ContinuesID entry = %+v, want %+v", i, got, want)
		}
	}

	named := []string{" > Day one", "Day one > Day three"}
	page, raw := logbookHistory(t, w.h, "nell", dayTwo)
	if got := continuesChanges(t, page); !slices.Equal(got, named) {
		t.Errorf("nell reads Day two's history as %v, want %v", got, named)
	}
	if strings.Contains(string(raw), "oldNameAccount") || strings.Contains(string(raw), "newNameAccount") {
		t.Errorf("the history page carries an account: %s", raw)
	}

	t.Run("still after Day one is deleted", func(t *testing.T) {
		status, body := logbookOp(t, w.h, "nell", "remove", "/logbook-entries/"+dayOne, "")
		assertStatus(t, status, http.StatusOK, body)
		page, _ := logbookHistory(t, w.h, "nell", dayTwo)
		if got := continuesChanges(t, page); !slices.Equal(got, named) {
			t.Errorf("nell reads Day two's history as %v after Day one is deleted, want %v", got, named)
		}
	})

	t.Run("another member who names the entry is answered as for a row that is not there", func(t *testing.T) {
		const refused = "A record this one refers to does not exist."
		status, body := logbookOp(t, w.h, "bo", "add", "/logbook-entries", entryValue("Borrowed", dayThree))
		if status != http.StatusNotFound || refusalMessage(t, body) != refused {
			t.Errorf("bo's create naming nell's entry = %d %s, want 404, %q", status, body, refused)
		}
		own := logbookEntry(t, w.h, "bo", entryValue("Bastion approach", ""))
		status, body = logbookOp(t, w.h, "bo", "patch", "/logbook-entries/"+own, fmt.Sprintf(`{"continuesId":%q}`, dayThree))
		if status != http.StatusNotFound || refusalMessage(t, body) != refused {
			t.Errorf("bo's update naming nell's entry = %d %s, want 404, %q", status, body, refused)
		}
		if got := readColumn[spanner.NullString](ctx, t, w.db, logbookTable, spanner.Key{own}, "ContinuesId"); got.Valid {
			t.Errorf("bo's entry continues %s, want none", got.StringVal)
		}
		if n := entriesOf(ctx, t, w.db, w.ids["bo"]); n != 1 {
			t.Errorf("bo's account holds %d entries, want the one he wrote naming nothing", n)
		}
	})

	t.Run("the holder of a role that lists the logbook reads every name, and of one that only reads it the ids", func(t *testing.T) {
		w.giveLogbookRole(ctx, t, "lister", "LogbookLister", accesstypes.List, accesstypes.Read)
		w.giveLogbookRole(ctx, t, "reader", "LogbookReader", accesstypes.Read)
		page, _ := logbookHistory(t, w.h, "lister", dayTwo)
		if got := continuesChanges(t, page); !slices.Equal(got, named) {
			t.Errorf("the lister reads Day two's history as %v, want %v", got, named)
		}
		status, body := doRequestAs(t, w.h, "reader", http.MethodGet, logbookRoute+"/"+dayTwo, "")
		assertStatus(t, status, http.StatusOK, body)
		page, _ = logbookHistory(t, w.h, "reader", dayTwo)
		if got, want := continuesChanges(t, page), []string{" > " + dayOne, dayOne + " > " + dayThree}; !slices.Equal(got, want) {
			t.Errorf("the reader reads Day two's history as %v, want the ids alone, %v", got, want)
		}
	})
}

// TestLogbook_accountDelete proves the logbook goes with the account: Cinder's Marshal
// deletes an account Cinder manages that has entries; the question counts them, and the
// delete told to take everything under the account takes them.
func TestLogbook_accountDelete(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	w := newTenantListsWorld(t)
	w.seat(ctx, t, "cora", "SectorMarshal", cinder)
	// quin signs in through Cinder's directory and holds nothing anywhere.
	w.directoryPerson(ctx, t, "quin")
	// The delete on the question's token is sent in the session the question was asked in.
	keepSession(t, "cora")
	for _, title := range []string{"Day one", "Day two", "Day three", "Day four"} {
		logbookEntry(t, w.h, "quin", entryValue(title, ""))
	}

	post := func(body string) (int, []byte) {
		return doRequestAs(t, w.h, "cora", http.MethodPost, sectorPath(cinder, "delete-crew-sector-user"), body)
	}
	status, body := post(fmt.Sprintf(`{"userId":%q}`, w.ids["quin"]))
	assertStatus(t, status, http.StatusPreconditionRequired, body)
	const question = "Delete this account and everything under it: 4 logbook entries. This can't be undone."
	if got := refusalMessage(t, body); got != question {
		t.Errorf("the question = %q, want %q", got, question)
	}
	if n := entriesOf(ctx, t, w.db, w.ids["quin"]); n != 4 {
		t.Errorf("quin's account holds %d entries after the question, want 4", n)
	}

	status, body = post(fmt.Sprintf(`{"userId":%q,"everythingUnder":true,"token":%q}`, w.ids["quin"], deleteToken(t, body)))
	assertStatus(t, status, http.StatusNoContent, body)
	if crewAccountExists(t, w.db, w.ids["quin"]) {
		t.Error("quin's account is still there after Cinder deleted it")
	}
	if n := entriesOf(ctx, t, w.db, w.ids["quin"]); n != 0 {
		t.Errorf("quin's account held %d entries after its delete, want none", n)
	}
}

// TestLogbook_sessionsAsSomeone proves, on the served stack, the logbook of a session that
// is not the person's own: the marshal viewing as the cadet lists the cadet's entries,
// reads in the history of one the title it kept of the entry it continues, and is refused
// a write; the governor acting as the role Dispatcher holds nothing of the logbook in the
// global digest.
func TestLogbook_sessionsAsSomeone(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	s := newServed(ctx, t)
	write := func(b *browser, value string) (int, []byte) {
		t.Helper()

		return b.Do(ctx, http.MethodPatch, "/console/api/resources", []byte(operations("add", "/logbook-entries", value)))
	}

	cadet := newBrowser(t, s, consoleAPI)
	cadet.signIn(ctx, "cadet")
	status, body := write(cadet, entryValue("Day one", ""))
	assertStatus(t, status, http.StatusOK, body)
	dayOne := createdEntry(t, body)
	status, body = write(cadet, entryValue("Day two", dayOne))
	assertStatus(t, status, http.StatusOK, body)
	dayTwo := createdEntry(t, body)

	viewing := newBrowser(t, s, consoleAPI)
	viewing.signIn(ctx, "marshal")
	if status, body := viewing.impersonate(ctx, viewAs(t, "cadet", "walkthrough")); status != http.StatusOK {
		t.Fatalf("the marshal viewing as the cadet: status %d: %s", status, body)
	}
	status, body = viewing.Do(ctx, http.MethodGet, logbookRoute+"?limit=all", nil)
	assertStatus(t, status, http.StatusOK, body)
	if got, want := idsOf(t, decodeRows(t, body)), slices.Sorted(slices.Values([]string{dayOne, dayTwo})); !slices.Equal(got, want) {
		t.Errorf("the marshal viewing as the cadet lists %v, want the cadet's entries %v", got, want)
	}
	status, body = viewing.Do(ctx, http.MethodGet, logbookRoute+"/"+dayTwo+"/changes", nil)
	assertStatus(t, status, http.StatusOK, body)
	if got, want := continuesChanges(t, decodeHistory(t, body)), []string{" > Day one"}; !slices.Equal(got, want) {
		t.Errorf("the marshal viewing as the cadet reads Day two's history as %v, want %v", got, want)
	}
	if status, body := write(viewing, entryValue("Viewed", "")); status == http.StatusOK {
		t.Errorf("the marshal viewing as the cadet wrote an entry: %s", body)
	}

	acting := newBrowser(t, s, consoleAPI)
	acting.signIn(ctx, "governor")
	if status, body := acting.impersonate(ctx, `{"kind":"role","principal":"Dispatcher","reason":"walkthrough"}`); status != http.StatusOK {
		t.Fatalf("the governor acting as the role Dispatcher: status %d: %s", status, body)
	}
	status, body = acting.Do(ctx, http.MethodGet, "/console/api/permission-digest", nil)
	assertStatus(t, status, http.StatusOK, body)
	var digest accesstypes.PermissionDigest
	if err := json.Unmarshal(body, &digest); err != nil {
		t.Fatalf("decoding the digest %s: %v", body, err)
	}
	if entry, ok := digest[logbookTable]; ok {
		t.Errorf("the governor acting as the role Dispatcher holds %v on %s, want nothing", entry, logbookTable)
	}
}

// TestLogbook_tellsThePagesThatAsked follows three saves of a crew member's own entries
// while her tab holds the logbook's list and her first entry live, and another crew
// member's tab holds the list live: a save on a table whose rows each belong to one
// account is published like a save on any other table, so each tab is told of what it
// holds and the write's answer names the writer's own documents. The logbook's own pages
// do not ask to be live; these requests are what a page that asked would send.
func TestLogbook_tellsThePagesThatAsked(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	fake := live.NewFake()
	w := newIdentityWorldWithLive(t, fake)
	// Neither holds a role anywhere.
	nell := crew.Name + live.AuthSeparator + string(makeCrewAccount(ctx, t, w.db, "nell"))
	keeper := crew.Name + live.AuthSeparator + string(makeCrewAccount(ctx, t, w.db, "keeper"))

	first := logbookEntry(t, w.h, "nell", entryValue("First watch", ""))
	// One tab of nell's asks for the list and for the first entry, one of keeper's for the
	// list. The entry's request also registers the list, for the title of the entry it
	// continues, which is the same subscription of the same tab.
	const nellTab, keeperTab = "tab-logbook-1", "tab-logbook-2"
	for _, ask := range []struct {
		user   accesstypes.User
		tab    string
		target string
	}{
		{user: "nell", tab: nellTab, target: logbookRoute},
		{user: "nell", tab: nellTab, target: logbookRoute + "/" + first},
		{user: "keeper", tab: keeperTab, target: logbookRoute},
	} {
		rr := doRequestRecordedWithHeaders(t, w.h, ask.user, http.MethodGet, versioned(ask.target, liveSeed), "", liveHeaders(ask.tab))
		assertStatus(t, rr.Code, http.StatusOK, rr.Body.Bytes())
	}
	wantSubs := []string{
		nell + "|" + nellTab + "|" + logbookTable + "||",
		nell + "|" + nellTab + "|" + logbookTable + "|" + first + "|",
		keeper + "|" + keeperTab + "|" + logbookTable + "||",
	}
	slices.Sort(wantSubs)
	if got := subscriptionNames(fake.Subscriptions()); !slices.Equal(got, wantSubs) {
		t.Fatalf("subscriptions = %v, want %v", got, wantSubs)
	}

	list := live.ChangeDocument{Kind: live.ListChange, Resource: logbookTable}
	row := live.ChangeDocument{Kind: live.RowChange, Resource: logbookTable, Key: first}
	deleted := live.ChangeDocument{Kind: live.RowChange, Resource: logbookTable, Key: first, Deleted: true}
	for _, save := range []struct {
		name            string
		op, path, value string
		want            []live.ChangeDocument
	}{
		{name: "a change of the entry", op: "patch", path: "/logbook-entries/" + first, value: `{"title":"First watch, amended"}`, want: []live.ChangeDocument{list, row}},
		{name: "another entry", op: "add", path: "/logbook-entries", value: entryValue("Second watch", ""), want: []live.ChangeDocument{list}},
		{name: "the delete of the first", op: "remove", path: "/logbook-entries/" + first, want: []live.ChangeDocument{list, deleted}},
	} {
		rr := doRequestRecordedAs(t, w.h, "nell", http.MethodPatch, "/console/api/resources", operations(save.op, save.path, save.value))
		assertStatus(t, rr.Code, http.StatusOK, rr.Body.Bytes())
		answer := answeredChanges(t, rr)
		switch {
		case answer == nil:
			t.Errorf("%s answers no %s header, want one naming %+v", save.name, live.ChangesHeader, save.want)
			answer = &live.Answer{}
		case answer.Write == "":
			t.Errorf("%s answers %s naming no write", save.name, live.ChangesHeader)
		case !slices.Equal(answer.Changes, save.want) || answer.All:
			t.Errorf("%s answers %+v (all %t), want %+v", save.name, answer.Changes, answer.All, save.want)
		}
		// Every document the answer names is in nell's set, written by this write; keeper's
		// set holds the list's, and never a row.
		hers := fake.Changes(nell)
		for _, doc := range save.want {
			if !slices.ContainsFunc(hers, func(change live.FakeChange) bool {
				return change.ChangeDocument == doc && change.Write == answer.Write
			}) {
				t.Errorf("after %s, nell's change set %v holds no %+v written by %q", save.name, changeNames(hers), doc, answer.Write)
			}
		}
		his := fake.Changes(keeper)
		if !slices.ContainsFunc(his, func(change live.FakeChange) bool {
			return change.ChangeDocument == list && change.Write == answer.Write
		}) {
			t.Errorf("after %s, keeper's change set %v holds no %+v written by %q", save.name, changeNames(his), list, answer.Write)
		}
		if slices.ContainsFunc(his, func(change live.FakeChange) bool {
			return change.Kind == live.RowChange
		}) {
			t.Errorf("after %s, keeper's change set %v holds a row, want the list alone", save.name, changeNames(his))
		}
	}
	if n := entriesOf(ctx, t, w.db, strings.TrimPrefix(nell, crew.Name+live.AuthSeparator)); n != 1 {
		t.Errorf("nell's account holds %d entries, want the second alone", n)
	}
}
