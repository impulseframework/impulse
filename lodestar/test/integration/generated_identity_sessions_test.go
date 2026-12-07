// Demonstrates: auth.generated-identity, auth.trusted-device.
package integration

// generated_identity_sessions_test: the sessions as the generated management of the crew
// auth lists them for the Sessions page and for the list of live sessions under an
// account (CrewListedSessions), each saying whether it is live by the session library's
// own rule and who manages its account; a sector's list of its people's sessions
// (CrewSectorSessions) and the sector's end of one; and the count of the browsers
// remembered for each account on the accounts list (CrewListedUsers' trustedDevices), by
// the rule the person's own account page counts them by.
//
// The suites drive the lists as served, on the Spanner emulator: each is a query the
// generator writes in Spanner's SQL. The rows a sign-in does not make (a session idle
// past the timeout, one held as someone else, a remembered browser) are written straight
// to the tables with the times each case needs.

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/spanner"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/access/accesstest"
	"github.com/impulseframework/impulse/accesstypes"
	initiator "github.com/impulseframework/impulse/db"
	"github.com/impulseframework/impulse/lodestar/pkg/auth/crew"
	"github.com/impulseframework/impulse/resource"
	"github.com/impulseframework/impulse/session"
	"github.com/impulseframework/impulse/session/sessioninfo"
)

// The routes of the crew's two lists of its sessions.
const (
	// crewListedSessionsPath is the whole application's list, as a page lists it.
	crewListedSessionsPath = "crew-listed-sessions"
	// crewSectorSessionsPath is a sector's list of its people's sessions, under the sector.
	crewSectorSessionsPath = "crew-sector-sessions"
)

// writtenSession is a session a test writes straight to the crew's sessions table: the
// account's, under the username, last used the given time ago, and ended where it says
// so. A session with no account names none, and one with an id is written under it.
type writtenSession struct {
	id, userID, username string
	idle                 time.Duration
	ended                bool
}

// writeCrewSessions writes the sessions to the crew's sessions table and answers their
// ids in the same order.
func writeCrewSessions(ctx context.Context, t *testing.T, db *initiator.SpannerDB, sessions ...writtenSession) []string {
	t.Helper()

	now := time.Now().UTC()
	ids := make([]string, 0, len(sessions))
	rows := make([]*spanner.Mutation, 0, len(sessions))
	for _, written := range sessions {
		id := written.id
		if id == "" {
			id = impulse.Must(impulse.NewUUID()).String()
		}
		used := now.Add(-written.idle)
		rows = append(rows, spanner.InsertMap("CrewSessions", map[string]any{
			"Id": id, "Username": written.username, "UserId": spanner.NullString{StringVal: written.userID, Valid: written.userID != ""},
			"Expired": written.ended, "AuthenticatedAt": used, "CreatedAt": used, "UpdatedAt": used,
		}))
		ids = append(ids, id)
	}
	if _, err := db.Apply(ctx, rows); err != nil {
		t.Fatalf("writing the sessions: %v", err)
	}

	return ids
}

// listedSessions reads the crew's sessions as the browser's user, filtered by the
// filter where one is given, in the order served. A filter is posted in the request's
// body, as the browser library sends one that reaches personal data.
func listedSessions(ctx context.Context, t *testing.T, b *browser, filter string) []map[string]any {
	t.Helper()

	method, sent := http.MethodGet, []byte(nil)
	if filter != "" {
		method, sent = http.MethodPost, []byte(postedFilter(t, filter))
	}
	status, body := b.Do(ctx, method, consoleAPI+"/"+crewListedSessionsPath+"?limit=200", sent)
	assertStatus(t, status, http.StatusOK, body)

	return decodeRows(t, body)
}

// TestGeneratedIdentitySessionsSayWhichAreLive holds whether a session is live, on the
// served stack with the real session manager and its timeout: a session a sign-in made
// is live; one idle past the timeout is neither live nor ended; one ended is not live;
// one held as the person whose impersonation record has ended, or is past its time, is
// not live, and one whose record stands is. The list under a person reads the live ones
// alone, and the Sessions page filtered by the username reads every one of the person's,
// the most recently used first. A row offers the method that ends it, and once ended says
// so. A role that holds neither list of the sessions is refused the one a page shows as
// it is refused the table's.
func TestGeneratedIdentitySessionsSayWhichAreLive(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := newServed(ctx, t)

	hq := newBrowser(t, s, consoleAPI)
	hq.signIn(ctx, "governor")
	pilot := newBrowser(t, s, consoleAPI)
	pilot.signIn(ctx, "pilot")
	pilotID := crewAccountID(ctx, t, hq, "pilot")
	signedIn := listedSessions(ctx, t, hq, "userId:eq:"+pilotID)
	if len(signedIn) != 1 {
		t.Fatalf("the pilot's sessions after one sign-in = %v, want the one", signedIn)
	}
	signedInID := cell[string](t, signedIn[0], "id")

	// The rows no sign-in makes, each used a minute before the next: the session idle
	// past the stack's timeout, the one ended, and three held as the pilot by the
	// governor, whose records have ended, are past their time and stand.
	now := time.Now().UTC()
	type written struct {
		name     string
		used     time.Time
		expired  bool
		record   bool
		ended    bool
		lasts    time.Duration
		wantLive bool
	}
	cases := []written{
		{name: "ended", used: now.Add(-time.Minute), expired: true},
		{name: "held as the pilot, its record ended", used: now.Add(-2 * time.Minute), record: true, ended: true, lasts: time.Hour},
		{name: "held as the pilot, its record past its time", used: now.Add(-3 * time.Minute), record: true, lasts: -time.Minute},
		{name: "held as the pilot, its record standing", used: now.Add(-4 * time.Minute), record: true, lasts: time.Hour, wantLive: true},
		{name: "idle past the timeout", used: now.Add(-servedSessionTimeout - time.Minute)},
	}
	ids := make(map[string]string, len(cases))
	var rows []*spanner.Mutation
	for _, c := range cases {
		id := impulse.Must(impulse.NewUUID()).String()
		ids[c.name] = id
		rows = append(rows, spanner.InsertMap("CrewSessions", map[string]any{
			"Id": id, "Username": "pilot", "UserId": pilotID, "Expired": c.expired,
			"AuthenticatedAt": c.used, "CreatedAt": c.used, "UpdatedAt": c.used,
		}))
		if !c.record {
			continue
		}
		record := map[string]any{
			"SessionId": id, "ActorUsername": "governor", "PrincipalKind": "User", "PrincipalUserId": pilotID, "PrincipalUsername": "pilot",
			"Reason": "walkthrough", "StartedAt": c.used, "ExpiresAt": now.Add(c.lasts),
		}
		if c.ended {
			record["EndedAt"] = now.Add(-30 * time.Second)
			record["EndReason"] = string(sessioninfo.ImpersonationEndedByRelease)
		}
		rows = append(rows, spanner.InsertMap("CrewSessionImpersonations", record))
	}
	if _, err := s.db.Apply(ctx, rows); err != nil {
		t.Fatalf("writing the pilot's sessions: %v", err)
	}

	listed := rowsByID(t, listedSessions(ctx, t, hq, "userId:eq:"+pilotID), "id")
	if row := listed[signedInID]; row == nil || cell[bool](t, row, "live") != true || cell[bool](t, row, "expired") != false {
		t.Errorf("the session the pilot's sign-in made = %v, want live and not ended", row)
	}
	for _, c := range cases {
		row := listed[ids[c.name]]
		if row == nil {
			t.Errorf("the pilot's session %s is not listed", c.name)

			continue
		}
		if got := cell[bool](t, row, "live"); got != c.wantLive {
			t.Errorf("the pilot's session %s says live = %t, want %t", c.name, got, c.wantLive)
		}
		if got := cell[bool](t, row, "expired"); got != c.expired {
			t.Errorf("the pilot's session %s says expired = %t, want %t", c.name, got, c.expired)
		}
	}

	// The list under the pilot reads the live ones alone; the Sessions page filtered by
	// the username reads all six, the most recently used first.
	var live []string
	for _, row := range listedSessions(ctx, t, hq, "userId:eq:"+pilotID+",live:eq:true") {
		live = append(live, cell[string](t, row, "id"))
	}
	if want := []string{signedInID, ids["held as the pilot, its record standing"]}; !slices.Equal(live, want) {
		t.Errorf("the pilot's live sessions = %v, want %v", live, want)
	}
	var every []string
	for _, row := range listedSessions(ctx, t, hq, "username:eq:pilot") {
		every = append(every, cell[string](t, row, "id"))
	}
	want := []string{signedInID}
	for _, c := range cases {
		want = append(want, ids[c.name])
	}
	if !slices.Equal(every, want) {
		t.Errorf("the pilot's sessions on the Sessions page = %v, want %v, the most recently used first", every, want)
	}

	// The row offers headquarters the method that ends the session, and the session's
	// row says it ended once it has.
	status, body := hq.Do(ctx, http.MethodGet, consoleAPI+"/"+crewListedSessionsPath+"/"+signedInID+"?capabilities=Execute", nil)
	assertStatus(t, status, http.StatusOK, body)
	caps, _ := decodeRow(t, body)["zzCapabilities"].(map[string]any)
	if offered, _ := caps["Execute"].([]any); !slices.Contains(offered, any("EndCrewSession")) {
		t.Errorf("the pilot's live session offers headquarters %v, want EndCrewSession among them", offered)
	}
	status, body = hq.Do(ctx, http.MethodPost, consoleAPI+"/end-crew-session", []byte(`{"sessionId":"`+signedInID+`"}`))
	assertStatus(t, status, http.StatusNoContent, body)
	status, body = hq.Do(ctx, http.MethodGet, consoleAPI+"/"+crewListedSessionsPath+"/"+signedInID, nil)
	assertStatus(t, status, http.StatusOK, body)
	if row := decodeRow(t, body); cell[bool](t, row, "expired") != true || cell[bool](t, row, "live") != false {
		t.Errorf("the pilot's session after end-crew-session = %v, want ended and not live", row)
	}

	// The cadet's role holds neither list of the sessions: the list a page shows refuses
	// her as the table's does.
	cadet := newBrowser(t, s, consoleAPI)
	cadet.signIn(ctx, "cadet")
	table, _ := cadet.Do(ctx, http.MethodGet, consoleAPI+"/crew-sessions?limit=200", nil)
	status, body = cadet.Do(ctx, http.MethodGet, consoleAPI+"/"+crewListedSessionsPath+"?limit=200", nil)
	if status != http.StatusForbidden || table != http.StatusForbidden {
		t.Errorf("the cadet's list of the sessions: status %d, and of the table's %d, want both 403: %s", status, table, body)
	}
}

// TestGeneratedIdentityListedSessionsSayWhoManages holds who manages each session's
// account on the whole application's list of the sessions, and the end of one session
// held to it, on the served stack: a session of bosun, whom Bastion holds alone and so
// manages, says managedByTenant = true and names Bastion, its row offers headquarters no
// EndCrewSession, and the call is refused and leaves the session live; a session of the
// pilot, whom no sector manages, and a session that names no account say
// managedByTenant = false and name no sector, and headquarters ends both. Sorted by who
// manages the account, the session that names no account says the same; and the sessions
// filtered by their state are the same rows read plainly and sorted by who manages the
// account.
func TestGeneratedIdentityListedSessionsSayWhoManages(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := newServed(ctx, t)

	hq := newBrowser(t, s, consoleAPI)
	hq.signIn(ctx, "governor")
	pilotID, bosunID := crewAccountID(ctx, t, hq, "pilot"), crewAccountID(ctx, t, hq, "bosun")
	written := writeCrewSessions(ctx, t, s.db,
		writtenSession{userID: bosunID, username: "bosun"},
		writtenSession{userID: pilotID, username: "pilot"},
		writtenSession{username: "departed"},
	)
	bosuns, pilots, nobodys := written[0], written[1], written[2]
	ended := func(id string) bool {
		return readColumn[bool](ctx, t, s.db, "CrewSessions", spanner.Key{id}, "Expired")
	}

	listed := rowsByID(t, listedSessions(ctx, t, hq, "live:eq:true"), "id")
	if row := listed[bosuns]; row == nil || row["managedByTenant"] != true || text(row, "managingTenant") != bastion {
		t.Errorf("bosun's session = %v, want managedByTenant = true and Bastion in managingTenant", row)
	}
	for name, id := range map[string]string{"the pilot's": pilots, "the one that names no account": nobodys} {
		if row := listed[id]; row == nil || row["managedByTenant"] != false || row["managingTenant"] != nil {
			t.Errorf("%s session = %v, want managedByTenant = false and no managingTenant", name, row)
		}
	}

	// bosun's session is Bastion's to end: its row offers headquarters nothing, and the
	// call is refused.
	if offered := offeredOn(ctx, t, hq, crewListedSessionsPath+"/"+bosuns); slices.Contains(offered, any("EndCrewSession")) {
		t.Errorf("bosun's session offers headquarters %v, want no EndCrewSession while Bastion manages the account", offered)
	}
	if status, body := hq.Do(ctx, http.MethodPost, crewMethod("end-crew-session"), []byte(`{"sessionId":"`+bosuns+`"}`)); status != http.StatusForbidden {
		t.Errorf("the whole application's end of bosun's session: status %d, want 403: %s", status, body)
	}
	if ended(bosuns) {
		t.Error("bosun's session is ended after the refused call")
	}

	// The pilot's and the one that names no account are the application's to end.
	for name, id := range map[string]string{"the pilot's": pilots, "the one that names no account": nobodys} {
		if offered := offeredOn(ctx, t, hq, crewListedSessionsPath+"/"+id); !slices.Contains(offered, any("EndCrewSession")) {
			t.Errorf("%s session offers headquarters %v, want EndCrewSession among them", name, offered)
		}
		status, body := hq.Do(ctx, http.MethodPost, crewMethod("end-crew-session"), []byte(`{"sessionId":"`+id+`"}`))
		assertStatus(t, status, http.StatusNoContent, body)
		if !ended(id) {
			t.Errorf("%s session is not ended after end-crew-session", name)
		}
	}

	// sorted reads the list sorted by who manages the account, filtered by the filter
	// where one is given, posted as listedSessions posts it.
	sorted := func(filter string) []map[string]any {
		t.Helper()

		method, sent := http.MethodGet, []byte(nil)
		if filter != "" {
			method, sent = http.MethodPost, []byte(postedFilter(t, filter))
		}
		status, body := hq.Do(ctx, method, consoleAPI+"/"+crewListedSessionsPath+"?limit=200&sort=managingTenant:asc", sent)
		assertStatus(t, status, http.StatusOK, body)

		return decodeRows(t, body)
	}
	if row := rowsByID(t, sorted(""), "id")[nobodys]; row == nil || row["managedByTenant"] != false || row["managingTenant"] != nil {
		t.Errorf("sorted by managingTenant, the session that names no account = %v, want managedByTenant = false and no managingTenant", row)
	}
	for _, state := range []string{"live", "ended", "timedOut"} {
		filter := "state:eq:" + state
		plain, bySort := idsOf(t, listedSessions(ctx, t, hq, filter)), idsOf(t, sorted(filter))
		if !slices.Equal(plain, bySort) {
			t.Errorf("%s: read plainly %v, sorted by managingTenant %v; want the same rows", filter, plain, bySort)
		}
		if state == "ended" && (!slices.Contains(plain, pilots) || !slices.Contains(plain, nobodys)) {
			t.Errorf("%s answered %v, want the two sessions ended above among them", filter, plain)
		}
	}
}

// TestGeneratedIdentitySectorSessions holds a sector's list of its people's sessions and
// the sector's method that ends one, in the world of the sector's lists: under Anvil's
// address the Marshal is listed, as a person's page filters the list, the live sessions
// of ada, whom Anvil holds alone and so manages, and no session of bo, who holds a role at
// Bastion too, or of di, who is no person of Anvil's; ada's session that timed out and the
// one that was ended are rows that say they are not live. The end of one session goes
// through for ada's, which is then not live, is refused for bo's and does not find di's,
// and the row's Execute answer says the same before anything is asked. A Marshal whom
// Anvil manages finds her own session on the list, and the method warns her that ending
// it signs her out.
func TestGeneratedIdentitySectorSessions(t *testing.T) {
	t.Parallel()
	w := newTenantListsWorld(t)
	ctx := t.Context()

	// The grants this suite proves, pinned to the roles file (conditions-proven).
	accesstest.ProvesGrant(t, crew.Roles(), "SectorMarshal", "List", "CrewSectorSessions", "managedHere = true")
	accesstest.ProvesGrant(t, crew.Roles(), "SectorMarshal", "Read", "CrewSectorSessions", "managedHere = true")
	accesstest.ProvesGrant(t, crew.Roles(), "SectorMarshal", "Execute", "EndCrewSectorSession", "managedHere = true")

	// mara is a Marshal of Anvil, whom Anvil manages, in one session from here on.
	w.seat(ctx, t, "mara", "SectorMarshal", anvil)
	keepSession(t, "mara")
	maraSession, _ := keptSessionID(t, "mara")

	written := writeCrewSessions(ctx, t, w.db,
		writtenSession{userID: w.ids["ada"], username: "ada", idle: time.Minute},
		writtenSession{userID: w.ids["ada"], username: "ada", idle: servedSessionTimeout + time.Minute},
		writtenSession{userID: w.ids["ada"], username: "ada", idle: 2 * time.Minute, ended: true},
		writtenSession{userID: w.ids["bo"], username: "bo"},
		writtenSession{userID: w.ids["di"], username: "di"},
		writtenSession{id: maraSession.String(), userID: w.ids["mara"], username: "mara"},
	)
	adas, adasTimedOut, adasEnded, bos, dis, maras := written[0], written[1], written[2], written[3], written[4], written[5]
	// listed is Anvil's list as the user reads it, filtered by the filter, by the rows' ids.
	listed := func(user accesstypes.User, filter string) map[string]map[string]any {
		t.Helper()

		status, body := doRequestAs(t, w.h, user, http.MethodGet, sectorPath(anvil, crewSectorSessionsPath+"?limit=200&filter="+url.QueryEscape(filter)), "")
		assertStatus(t, status, http.StatusOK, body)

		return rowsByID(t, decodeRows(t, body), "id")
	}
	ended := func(id string) bool {
		return readColumn[bool](ctx, t, w.db, "CrewSessions", spanner.Key{id}, "Expired")
	}

	// As a person's page filters it, the list holds ada's live session alone.
	live := listed("marshal", "userId:eq:"+w.ids["ada"]+",live:eq:true")
	if got := slices.Collect(maps.Keys(live)); !slices.Equal(got, []string{adas}) {
		t.Errorf("ada's live sessions on Anvil's list = %v, want %v", got, []string{adas})
	}
	if row := live[adas]; row == nil || row["managedHere"] != true || cell[string](t, row, "userId") != w.ids["ada"] {
		t.Errorf("ada's live session on Anvil's list = %v, want ada's row, managedHere = true", row)
	}
	every := listed("marshal", "userId:eq:"+w.ids["ada"])
	for name, id := range map[string]string{"timed out": adasTimedOut, "ended": adasEnded} {
		if row := every[id]; row == nil || cell[bool](t, row, "live") != false {
			t.Errorf("ada's session that %s = %v, want a row that says it is not live", name, row)
		}
	}
	for name, id := range map[string]string{"bo": bos, "di": dis} {
		if row, found := listed("marshal", "live:eq:true")[id]; found {
			t.Errorf("Anvil's list holds %s's session: %v", name, row)
		}
	}

	// The row's Execute answer offers the end of ada's session.
	if methods := executeAnswer(t, w.h, "marshal", anvil, crewSectorSessionsPath, adas); !slices.Contains(methods, "EndCrewSectorSession") {
		t.Errorf("ada's session offers the Marshal %v, want EndCrewSectorSession among them", methods)
	}
	for _, tt := range []struct {
		name, session string
		want          int
	}{
		{"di, of another sector", dis, http.StatusNotFound},
		{"bo, whom Anvil does not manage", bos, http.StatusForbidden},
		{"ada, whom Anvil manages", adas, http.StatusNoContent},
	} {
		status, body := doRequestAs(t, w.h, "marshal", http.MethodPost, sectorPath(anvil, "end-crew-sector-session"), `{"sessionId":"`+tt.session+`"}`)
		assertStatus(t, status, tt.want, body)
	}
	for id, wantEnded := range map[string]bool{adas: true, bos: false, dis: false} {
		if got := ended(id); got != wantEnded {
			t.Errorf("session %s ended = %v, want %v", id, got, wantEnded)
		}
	}
	if row := listed("marshal", "userId:eq:"+w.ids["ada"])[adas]; row == nil || cell[bool](t, row, "live") != false {
		t.Errorf("ada's session after end-crew-sector-session = %v, want a row that says it is not live", row)
	}

	// mara's own session is on the list, and the method says ending it signs her out,
	// and ends nothing for asking.
	if row := listed("mara", "userId:eq:"+w.ids["mara"]+",live:eq:true")[maras]; row == nil {
		t.Error("mara's own session is not on Anvil's list as she reads it")
	}
	// The warning reads the id of the session the request came in (sessioninfo.IDFromCtx),
	// which the session middleware puts in the request's context beside the session and the
	// harness's synthetic session does not: this request carries mara's kept session's.
	req := httptest.NewRequestWithContext(
		context.WithValue(sessionContext(t, "mara"), sessioninfo.CTXSessionID, maraSession),
		http.MethodPost, sectorPath(anvil, "end-crew-sector-session"), strings.NewReader(`{"sessionId":"`+maras+`"}`),
	)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(resource.WarningHeader, "true")
	res := httptest.NewRecorder()
	w.h.ServeHTTP(res, req)
	assertStatus(t, res.Code, http.StatusOK, res.Body.Bytes())
	var said resource.Warning
	if err := json.Unmarshal(res.Body.Bytes(), &said); err != nil {
		t.Fatalf("the warning %s: %v", res.Body.Bytes(), err)
	}
	if want := "This is the session you are using. Ending it signs you out."; said.Consequence != want || said.Confirm != "End the session and sign out" {
		t.Errorf("the warning on mara's own session = %+v, want %q, confirmed by %q", said, want, "End the session and sign out")
	}
	if ended(maras) {
		t.Error("asking for the warning ended mara's session")
	}
}

// TestGeneratedIdentityEndSessionAsksFirst holds the question before a session is ended,
// on the served stack with the real session manager: asked for its warning, the method
// says of the session the request arrived on that ending it signs the caller out, and of
// another session that the browser or device it is on is signed out, and asking ends
// neither. Ending the caller's own session answers 204, and the next request on it is
// refused as signed out.
func TestGeneratedIdentityEndSessionAsksFirst(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := newServed(ctx, t)

	hq := newBrowser(t, s, consoleAPI)
	hq.signIn(ctx, "governor")
	pilot := newBrowser(t, s, consoleAPI)
	pilot.signIn(ctx, "pilot")
	// onlySession is the one live session of the account username.
	onlySession := func(username string) string {
		t.Helper()

		rows := listedSessions(ctx, t, hq, "userId:eq:"+crewAccountID(ctx, t, hq, username)+",live:eq:true")
		if len(rows) != 1 {
			t.Fatalf("the live sessions of %s = %v, want the one its sign-in made", username, rows)
		}

		return cell[string](t, rows[0], "id")
	}
	own, other := onlySession("governor"), onlySession("pilot")
	// warning asks the method what ending the session id would do.
	warning := func(id string) resource.Warning {
		t.Helper()

		res := hq.doWith(ctx, http.MethodPost, consoleAPI+"/end-crew-session", []byte(`{"sessionId":"`+id+`"}`), map[string]string{resource.WarningHeader: "true"})
		defer func() { _ = res.Body.Close() }()
		body, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatalf("reading the warning: %v", err)
		}
		assertStatus(t, res.StatusCode, http.StatusOK, body)
		var said resource.Warning
		if err := json.Unmarshal(body, &said); err != nil {
			t.Fatalf("the warning %s: %v", body, err)
		}

		return said
	}

	if got, want := warning(own), (resource.Warning{Consequence: "This is the session you are using. Ending it signs you out.", Confirm: "End the session and sign out"}); got.Consequence != want.Consequence || got.Confirm != want.Confirm || got.Names != nil || got.Also != nil {
		t.Errorf("the warning on the caller's own session = %+v, want %+v", got, want)
	}
	if got, want := warning(other), (resource.Warning{Consequence: "The browser or device this session is on is signed out.", Confirm: "End the session"}); got.Consequence != want.Consequence || got.Confirm != want.Confirm || got.Names != nil || got.Also != nil {
		t.Errorf("the warning on another's session = %+v, want %+v", got, want)
	}
	if onlySession("governor") != own || onlySession("pilot") != other {
		t.Error("a question ended a session, want both still live")
	}

	// The caller ends their own session: the next request on it is refused as signed out.
	status, body := hq.Do(ctx, http.MethodPost, consoleAPI+"/end-crew-session", []byte(`{"sessionId":"`+own+`"}`))
	assertStatus(t, status, http.StatusNoContent, body)
	status, body = hq.Do(ctx, http.MethodGet, consoleAPI+"/"+crewListedSessionsPath+"?limit=200", nil)
	assertStatus(t, status, http.StatusUnauthorized, body)
}

// TestGeneratedIdentityAccountsCountTrustedDevices holds the count of the browsers
// remembered for each account on the accounts list: a device that stands counts, and
// one revoked, one past its time, one remembered longer ago than the days the sign-in
// settings say and another person's do not; an account with none counts none; with
// browsers not remembered nobody counts any; and with no settings row the session
// library's 30 days hold. On the served stack the count is what the person's own account
// page says of their remembered browsers.
func TestGeneratedIdentityAccountsCountTrustedDevices(t *testing.T) {
	t.Parallel()

	t.Run("by the sign-in settings", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()
		w := newTenantListsWorld(t)

		now := time.Now().UTC()
		day := 24 * time.Hour
		var devices []*spanner.Mutation
		device := func(name string, remembered, expires time.Duration, revoked bool) {
			id := impulse.Must(impulse.NewUUID()).String()
			hash := sha256.Sum256([]byte(id))
			columns := map[string]any{
				"Id": id, "UserId": w.ids[name], "TokenHash": hash[:], "CreatedAt": now.Add(-remembered), "ExpiresAt": now.Add(expires),
			}
			if revoked {
				columns["RevokedAt"] = now.Add(-time.Hour)
			}
			devices = append(devices, spanner.InsertMap("CrewSessionTrustedDevices", columns))
		}
		// Ada's device that stands, one forgotten, one past its time and one remembered
		// eight days ago; bo's that stands; cy's remembered 29 and 31 days ago, neither
		// past its time; di has none.
		device("ada", day, 29*day, false)
		device("ada", day, 29*day, true)
		device("ada", 2*day, -time.Hour, false)
		device("ada", 8*day, 22*day, false)
		device("bo", day, 29*day, false)
		device("cy", 29*day, day, false)
		device("cy", 31*day, day, false)
		if _, err := w.db.Apply(ctx, devices); err != nil {
			t.Fatalf("writing the devices: %v", err)
		}
		settings := func(days int64) {
			t.Helper()
			if _, err := w.db.Apply(ctx, []*spanner.Mutation{spanner.InsertOrUpdateMap("CrewSessionSignInSettings", map[string]any{
				"Name": session.SignInSettingsRowName, "RequireSecondFactor": true, "RememberBrowserDays": days, "UpdatedAt": spanner.CommitTimestamp,
			})}); err != nil {
				t.Fatalf("writing the sign-in settings: %v", err)
			}
		}
		counts := func(when string, want map[string]float64) {
			t.Helper()
			listed := listedAccounts(t, w.h, "governor", "")
			for name, n := range want {
				row, ok := listed[name]
				if !ok {
					t.Fatalf("the accounts list does not carry %s", name)
				}
				if got := cell[float64](t, row, "trustedDevices"); got != n {
					t.Errorf("%s, %s's row counts %v trusted devices, want %v", when, name, got, n)
				}
			}
		}

		settings(7)
		counts("with a browser remembered for 7 days", map[string]float64{"ada": 1, "bo": 1, "cy": 0, "di": 0})
		settings(0)
		counts("with browsers not remembered", map[string]float64{"ada": 0, "bo": 0, "cy": 0, "di": 0})
		if _, err := w.db.Apply(ctx, []*spanner.Mutation{spanner.Delete("CrewSessionSignInSettings", spanner.Key{session.SignInSettingsRowName})}); err != nil {
			t.Fatalf("deleting the sign-in settings: %v", err)
		}
		counts("with no settings row", map[string]float64{"ada": 2, "bo": 1, "cy": 1, "di": 0})
	})

	t.Run("as the person's own account page counts them", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()
		s := newServed(ctx, t)

		// The cadet's first sign-in on the stack asks for her browser to be remembered.
		hq := newBrowser(t, s, consoleAPI)
		hq.signIn(ctx, "governor")
		cadet := newBrowser(t, s, consoleAPI)
		cadet.signIn(ctx, "cadet")
		// Her row, then where she is signed in as her own account page reads it, one
		// after the other.
		status, body := hq.Do(ctx, http.MethodPost, consoleAPI+"/"+crewListedAccountsPath+"?limit=200", []byte(postedFilter(t, "username:eq:cadet")))
		ownStatus, ownBody := cadet.Do(ctx, http.MethodGet, consoleAPI+"/user/sessions", nil)
		assertStatus(t, status, http.StatusOK, body)
		assertStatus(t, ownStatus, http.StatusOK, ownBody)
		rows := decodeRows(t, body)
		if len(rows) != 1 {
			t.Fatalf("the accounts filtered by the cadet's username = %v, want her row", rows)
		}
		got, own := cell[float64](t, rows[0], "trustedDevices"), cell[float64](t, decodeRow(t, ownBody), "rememberedBrowsers")
		if got != own || own != 1 {
			t.Errorf("the cadet's row counts %v trusted devices and her own account page %v, want 1 on both", got, own)
		}
	})
}
