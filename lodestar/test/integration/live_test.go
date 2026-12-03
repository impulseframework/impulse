// Demonstrates: live.pages, live.derived.
package integration

// This suite pins live pages over the seeded world through an in-memory live service
// (live.Fake): the harbormaster's fleet board and one ship open register two
// subscriptions before their queries run and answer cacheable when they carry the
// version parameter; the engineer's refit commits exactly two change documents into
// her set, the row and the list; a pilot watching another sector's fleet receives
// nothing; and a refused request registers nothing. The walkthrough plays the same
// scenario against the Firestore emulator.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/spanner"
	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/lodestar/pkg/auth/crew"
	"github.com/impulseframework/impulse/resource/live"
)

// The live suite's cast: who watches what, and who commits.
const (
	liveHarbormaster accesstypes.User = "live-harbormaster"
	liveBastionPilot accesstypes.User = "live-bastion-pilot"
	liveEngineer     accesstypes.User = "live-engineer"
	liveTabAnvil                      = "tab-anvil-1"
	liveTabBastion                    = "tab-bastion-1"
	liveSeed                          = "seed-0001"
)

// principalID is a console user's live principal id: the console's sessions come from
// the crew auth, so the id is the auth's name and the person as the permission store
// names them joined by the separator, the uid of the person's change set and browser
// identity. A persona of the cast is named by the id of its account
// (crew|f0000000-0000-4000-8000-000000000024); a person a suite made up, who has no
// account, by the username (crew|live-harbormaster).
func principalID(user accesstypes.User) string {
	if id, ok := accountID(user); ok {
		return crew.Name + live.AuthSeparator + id.String()
	}

	return crew.Name + live.AuthSeparator + string(user)
}

// liveHeaders is what a live request carries: the tab in the subscribe header.
func liveHeaders(tab string) map[string]string {
	return map[string]string{live.SubscribeHeader: tab}
}

// versioned appends the version parameter to a target.
func versioned(target, version string) string {
	return target + "?" + live.VersionParam + "=" + version
}

// subscriptionNames spells the fake's record the way the walkthrough reads the
// emulator's: principal, tab, resource, key and domain.
func subscriptionNames(subs []live.Subscription) []string {
	names := make([]string, 0, len(subs))
	for _, sub := range subs {
		names = append(names, fmt.Sprintf("%s|%s|%s|%s|%s", sub.Principal, sub.Tab, sub.Resource, sub.Key, sub.Domain))
	}
	slices.Sort(names)

	return names
}

// changeNames spells a change set: kind, resource, key, domain and the deleted flag.
func changeNames(changes []live.FakeChange) []string {
	names := make([]string, 0, len(changes))
	for i := range changes {
		names = append(names, changeName(&changes[i]))
	}
	slices.Sort(names)

	return names
}

// changeName spells one change document: kind, resource, key, domain and the deleted flag.
func changeName(change *live.FakeChange) string {
	return fmt.Sprintf("%s|%s|%s|%s|%t", change.Kind, change.Resource, change.Key, change.Domain, change.Deleted)
}

// TestLivePages_subscribeRefitPublish plays the scenario in order: the subscriptions
// land before any commit, the refit publishes, and each set holds what its viewer was
// subscribed to.
func TestLivePages_subscribeRefitPublish(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	db, err := prepareDatabase(ctx, t, migrationsSource, demoSeedSource)
	if err != nil {
		t.Fatal(err)
	}
	fake := live.NewFake()
	h := newTestAppWithLive(db, grants{
		accesstypes.List:    {"Ships"},
		accesstypes.Read:    {"Ships"},
		accesstypes.Execute: {"StartFlightTest", "PassFlightTest"},
	}, fake)

	// The harbormaster's fleet board at Anvil and the Patient Heron open, the pilot's
	// fleet board at Bastion, and a cadet's request the grants refuse: each live request
	// is one row of the table, in the order a browser would send them.
	requests := []struct {
		name       string
		user       accesstypes.User
		tab        string
		target     string
		wantStatus int
		wantCache  string
	}{
		{
			name:       "the harbormaster's fleet board at Anvil, by the seed",
			user:       liveHarbormaster,
			tab:        liveTabAnvil,
			target:     versioned(sectorPath(anvil, "ships"), liveSeed),
			wantStatus: http.StatusOK,
			wantCache:  live.CacheControl,
		},
		{
			name:       "the Patient Heron open on her board, by the seed",
			user:       liveHarbormaster,
			tab:        liveTabAnvil,
			target:     versioned(sectorPath(anvil, "ships/"+shipPatientHeronID), liveSeed),
			wantStatus: http.StatusOK,
			wantCache:  live.CacheControl,
		},
		{
			name:       "the pilot's fleet board at Bastion, without a version",
			user:       liveBastionPilot,
			tab:        liveTabBastion,
			target:     sectorPath(bastion, "ships"),
			wantStatus: http.StatusOK,
			wantCache:  "",
		},
		{
			name:       "a request the grants refuse registers nothing",
			user:       liveHarbormaster,
			tab:        liveTabAnvil,
			target:     versioned(sectorPath(anvil, "refits"), liveSeed),
			wantStatus: http.StatusForbidden,
			wantCache:  "",
		},
	}
	for _, tt := range requests {
		rr := doRequestRecordedWithHeaders(t, h, tt.user, http.MethodGet, tt.target, "", liveHeaders(tt.tab))
		assertStatus(t, rr.Code, tt.wantStatus, rr.Body.Bytes())
		if got := rr.Header().Get("Cache-Control"); got != tt.wantCache {
			t.Errorf("%s: Cache-Control = %q, want %q", tt.name, got, tt.wantCache)
		}
	}

	wantSubscriptions := []string{
		fmt.Sprintf("%s|%s|Ships|%s|%s", principalID(liveHarbormaster), liveTabAnvil, shipPatientHeronID, anvil),
		fmt.Sprintf("%s|%s|Ships||%s", principalID(liveHarbormaster), liveTabAnvil, anvil),
		fmt.Sprintf("%s|%s|Ships||%s", principalID(liveBastionPilot), liveTabBastion, bastion),
	}
	slices.Sort(wantSubscriptions)
	if got := subscriptionNames(fake.Subscriptions()); !slices.Equal(got, wantSubscriptions) {
		t.Fatalf("subscriptions after the live requests = %v, want %v", got, wantSubscriptions)
	}

	// The engineer takes the Heron's refit from in_refit through the flight test; the
	// pass stamps the ship's LastRefitAt over the seeded one, so the commit touches the
	// Ships row the harbormaster watches and the Ships list in Anvil she watches, and
	// nothing else anyone subscribed to.
	before := readColumn[spanner.NullTime](ctx, t, db, "Ships", spanner.Key{shipPatientHeronID}, "LastRefitAt")
	for _, transition := range []string{"start-flight-test", "pass-flight-test"} {
		status, body := doRequestAs(t, h, liveEngineer, http.MethodPost, sectorPath(anvil, transition), fmt.Sprintf(`{"refitId":%q}`, refitHeronID))
		assertStatus(t, status, http.StatusOK, body)
	}

	changeSets := []struct {
		name string
		user accesstypes.User
		want []string
	}{
		{
			name: "the harbormaster's set holds the row and the list, one document each",
			user: liveHarbormaster,
			want: []string{
				"list|Ships||" + anvil + "|false",
				"row|Ships|" + shipPatientHeronID + "||false",
			},
		},
		{
			name: "the pilot watching Bastion's fleet receives nothing",
			user: liveBastionPilot,
			want: []string{},
		},
		{
			name: "the engineer subscribed to nothing and receives nothing",
			user: liveEngineer,
			want: []string{},
		},
	}
	for _, tt := range changeSets {
		if got := changeNames(fake.Changes(principalID(tt.user))); !slices.Equal(got, tt.want) {
			t.Errorf("%s: change set = %v, want %v", tt.name, got, tt.want)
		}
	}

	// The browser answers each document by asking again with the change's timestamp as
	// the version: the refetch is a plain live request, cacheable like the first.
	for _, target := range []string{sectorPath(anvil, "ships"), sectorPath(anvil, "ships/"+shipPatientHeronID)} {
		rr := doRequestRecordedWithHeaders(t, h, liveHarbormaster, http.MethodGet, versioned(target, "1700000000000000"), "", liveHeaders(liveTabAnvil))
		assertStatus(t, rr.Code, http.StatusOK, rr.Body.Bytes())
		if got := rr.Header().Get("Cache-Control"); got != live.CacheControl {
			t.Errorf("refetch of %s: Cache-Control = %q, want %q", target, got, live.CacheControl)
		}
	}
	after := readColumn[spanner.NullTime](ctx, t, db, "Ships", spanner.Key{shipPatientHeronID}, "LastRefitAt")
	if !after.Valid || !before.Valid || !after.Time.After(before.Time) {
		t.Errorf("the Heron's LastRefitAt = %v, want later than the seeded %v: the pass stamped nothing, so the row document reports no change", after, before)
	}
}

// TestLivePages_leaveAndLogout pins the two ways a tab's subscriptions end: the page
// leaving deletes the tab's, the logout deletes every one of the principal's and
// revokes the browser's identity, and both answer No Content whether or not anything
// was there.
func TestLivePages_leaveAndLogout(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	db, err := prepareDatabase(ctx, t, migrationsSource, demoSeedSource)
	if err != nil {
		t.Fatal(err)
	}
	fake := live.NewFake()
	h := newTestAppWithLive(db, grants{accesstypes.List: {"Ships"}, accesstypes.Read: {"Ships"}}, fake)

	for _, tab := range []string{"tab-one", "tab-two"} {
		rr := doRequestRecordedWithHeaders(t, h, liveHarbormaster, http.MethodGet, sectorPath(anvil, "ships"), "", liveHeaders(tab))
		assertStatus(t, rr.Code, http.StatusOK, rr.Body.Bytes())
	}
	if got := len(fake.Subscriptions()); got != 2 {
		t.Fatalf("two tabs registered %d subscriptions, want 2", got)
	}

	steps := []struct {
		name         string
		body         string
		wantSubs     int
		wantRevoked  []string
		wantIdentity bool
	}{
		{name: "the first tab leaves", body: `{"tab":"tab-one","all":false}`, wantSubs: 1, wantRevoked: nil},
		{name: "the logout ends every subscription and the identity", body: `{"tab":"tab-two","all":true}`, wantSubs: 0, wantRevoked: []string{principalID(liveHarbormaster)}},
		{name: "a logout with nothing left still answers", body: `{"tab":"tab-two","all":true}`, wantSubs: 0, wantRevoked: []string{principalID(liveHarbormaster), principalID(liveHarbormaster)}},
	}
	for _, tt := range steps {
		rr := doRequestRecordedWithHeaders(t, h, liveHarbormaster, http.MethodPost, consoleAPI+"/"+live.UnsubscribeRoute, tt.body, liveHeaders("tab-two"))
		assertStatus(t, rr.Code, http.StatusNoContent, rr.Body.Bytes())
		if got := len(fake.Subscriptions()); got != tt.wantSubs {
			t.Errorf("%s: %d subscriptions remain, want %d", tt.name, got, tt.wantSubs)
		}
		if got := fake.Revoked(); !slices.Equal(got, tt.wantRevoked) {
			t.Errorf("%s: revoked = %v, want %v", tt.name, got, tt.wantRevoked)
		}
	}
}

// TestLivePages_renewRechecksGrants pins the renewal: the subscriptions the grants still
// cover are kept with a fresh expiry, a row of a domain-scoped resource re-checked in the
// domain it was read in, and one the grants do not cover is dropped, never refused. A row
// is kept only where a read registered it: the Heron, which the tab read live, is kept,
// and a ship's id the tab never read is dropped and written nowhere.
func TestLivePages_renewRechecksGrants(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	db, err := prepareDatabase(ctx, t, migrationsSource, demoSeedSource)
	if err != nil {
		t.Fatal(err)
	}
	fake := live.NewFake()
	h := newTestAppWithLive(db, grants{accesstypes.List: {"Ships"}, accesstypes.Read: {"Ships"}}, fake)
	unread, err := impulse.NewUUID()
	if err != nil {
		t.Fatalf("impulse.NewUUID: %v", err)
	}

	read := doRequestRecordedWithHeaders(t, h, liveHarbormaster, http.MethodGet, versioned(sectorPath(anvil, "ships/"+shipPatientHeronID), liveSeed), "", liveHeaders(liveTabAnvil))
	assertStatus(t, read.Code, http.StatusOK, read.Body.Bytes())

	body := fmt.Sprintf(`{"tab":%q,"subscriptions":[{"resource":"Ships","domain":%q},{"resource":"Ships","key":%q,"domain":%q},{"resource":"Ships","key":%q,"domain":%q},{"resource":"Refits","domain":%q}]}`,
		liveTabAnvil, anvil, shipPatientHeronID, anvil, unread, anvil, anvil)
	rr := doRequestRecordedWithHeaders(t, h, liveHarbormaster, http.MethodPost, consoleAPI+"/"+live.RenewRoute, body, liveHeaders(liveTabAnvil))
	assertStatus(t, rr.Code, http.StatusOK, rr.Body.Bytes())

	var renewed live.RenewResponse
	if err := decodeJSON(rr.Body.Bytes(), &renewed); err != nil {
		t.Fatal(err)
	}
	wantKept := []live.SubscriptionRequest{{Resource: "Ships", Domain: anvil}, {Resource: "Ships", Key: shipPatientHeronID, Domain: anvil}}
	wantDropped := []live.SubscriptionRequest{{Resource: "Refits", Domain: anvil}, {Resource: "Ships", Key: unread.String(), Domain: anvil}}
	if !slices.Equal(renewed.Kept, wantKept) {
		t.Errorf("kept = %v, want %v", renewed.Kept, wantKept)
	}
	if !slices.Equal(renewed.Dropped, wantDropped) {
		t.Errorf("dropped = %v, want %v", renewed.Dropped, wantDropped)
	}
	if renewed.ExpiresAt.IsZero() {
		t.Error("expiresAt is unset")
	}

	// The record keeps the two, the row under the sector it was read in.
	want := []string{
		fmt.Sprintf("%s|%s|Ships|%s|%s", principalID(liveHarbormaster), liveTabAnvil, shipPatientHeronID, anvil),
		fmt.Sprintf("%s|%s|Ships||%s", principalID(liveHarbormaster), liveTabAnvil, anvil),
	}
	slices.Sort(want)
	if got := subscriptionNames(fake.Subscriptions()); !slices.Equal(got, want) {
		t.Errorf("subscriptions after the renewal = %v, want %v", got, want)
	}
}

// answeredChanges reads the changes header off a write's answer: what the write tells
// the tab that wrote. nil is an answer that carries none.
func answeredChanges(t *testing.T, rr *httptest.ResponseRecorder) *live.Answer {
	t.Helper()

	value := rr.Header().Get(live.ChangesHeader)
	if value == "" {
		return nil
	}
	decoded, err := url.PathUnescape(value)
	if err != nil {
		t.Fatalf("url.PathUnescape(%q) error = %v", value, err)
	}
	var answer live.Answer
	if err := decodeJSON([]byte(decoded), &answer); err != nil {
		t.Fatal(err)
	}

	return &answer
}

// TestLivePages_writeAnswer follows what a write's answer tells the tab that wrote,
// through each write path the generator emits: an RPC method, the consolidated patch,
// and a resource's own patch route. The engineer has the fleet board at Anvil, the
// Patient Heron, the clients and the mission board at Anvil open, and the harbormaster
// the fleet board and the Heron. Each of the engineer's writes answers the id of the
// write and the documents it put into her own change set, so her tab fetches them at
// once; the documents carry the same id in her set and in the harbormaster's, which is
// how her tab knows the change for its own when the set reports it and his takes it for
// somebody else's; and a write that reaches nothing she holds live answers no header.
func TestLivePages_writeAnswer(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	db, err := prepareDatabase(ctx, t, migrationsSource, demoSeedSource)
	if err != nil {
		t.Fatal(err)
	}
	fake := live.NewFake()
	h := newTestAppWithLive(db, grants{
		accesstypes.List:    {"Ships", "Clients", "MissionBoards", fieldResource("MissionBoards", "clientId"), fieldResource("ClientRosters", "name")},
		accesstypes.Read:    {"Ships"},
		accesstypes.Execute: {"StartFlightTest", "PassFlightTest"},
		accesstypes.Update:  slices.Concat(withFields("Missions", "brief"), withFields("Clients", "insured"), withFields("Ships", "cargoBays")),
	}, fake)

	subscribe := []struct {
		user   accesstypes.User
		tab    string
		target string
	}{
		{liveEngineer, liveTabBoards, versioned(sectorPath(anvil, "ships"), liveSeed)},
		{liveEngineer, liveTabBoards, versioned(sectorPath(anvil, "ships/"+shipPatientHeronID), liveSeed)},
		{liveEngineer, liveTabBoards, versioned(consoleAPI+"/clients", liveSeed)},
		{liveEngineer, liveTabBoards, versioned(sectorPath(anvil, "mission-boards"), liveSeed)},
		{liveHarbormaster, liveTabAnvil, versioned(sectorPath(anvil, "ships"), liveSeed)},
		{liveHarbormaster, liveTabAnvil, versioned(sectorPath(anvil, "ships/"+shipPatientHeronID), liveSeed)},
	}
	for _, s := range subscribe {
		rr := doRequestRecordedWithHeaders(t, h, s.user, http.MethodGet, s.target, "", liveHeaders(s.tab))
		assertStatus(t, rr.Code, http.StatusOK, rr.Body.Bytes())
	}

	writes := []struct {
		name   string
		method string
		target string
		body   string
		// want is the documents the answer names; nil is an answer with no header.
		want []live.ChangeDocument
		// harbormaster is what the same write put into the harbormaster's set.
		harbormaster []string
	}{
		{
			name:   "an RPC method that writes nothing she holds live: the refit alone starts its flight test",
			method: http.MethodPost,
			target: sectorPath(anvil, "start-flight-test"),
			body:   fmt.Sprintf(`{"refitId":%q}`, refitHeronID),
		},
		{
			name:   "an RPC method: the pass stamps the Heron, a row and a list she holds",
			method: http.MethodPost,
			target: sectorPath(anvil, "pass-flight-test"),
			body:   fmt.Sprintf(`{"refitId":%q}`, refitHeronID),
			want: []live.ChangeDocument{
				{Kind: live.ListChange, Resource: "Ships", Domain: anvil},
				{Kind: live.RowChange, Resource: "Ships", Key: shipPatientHeronID},
			},
			harbormaster: []string{"list|Ships||" + anvil + "|false", "row|Ships|" + shipPatientHeronID + "||false"},
		},
		{
			name:         "the consolidated patch: another ship's bays, the list she holds and not the row she does not",
			method:       http.MethodPatch,
			target:       consoleAPI + "/resources",
			body:         fmt.Sprintf(`[{"op":"patch","path":%q,"value":{"cargoBays":[12,8]}}]`, opPath(anvil, "ships/"+shipKingfisherID)),
			want:         []live.ChangeDocument{{Kind: live.ListChange, Resource: "Ships", Domain: anvil}},
			harbormaster: []string{"list|Ships||" + anvil + "|false"},
		},
		{
			name:   "the consolidated patch reaching a derived resource: a mission's brief, the board's list",
			method: http.MethodPatch,
			target: consoleAPI + "/resources",
			body:   fmt.Sprintf(`[{"op":"patch","path":%q,"value":{"brief":"Reroute through the Anvil lanes."}}]`, opPath(anvil, "missions/"+missionHaulerID)),
			want: []live.ChangeDocument{
				{Kind: live.ListChange, Resource: "MissionBoards", Domain: anvil},
				{Kind: live.ResourceChange, Resource: "ClientRosters"},
			},
		},
		{
			name:   "a resource's own patch route: a client is insured, the clients she holds and the client rosters her board's names are read from, wholesale",
			method: http.MethodPatch,
			target: consoleAPI + "/clients",
			body:   fmt.Sprintf(`[{"op":"patch","path":"/%s","value":{"insured":true}}]`, clientMeridianID),
			want: []live.ChangeDocument{
				{Kind: live.ListChange, Resource: "Clients"},
				{Kind: live.ResourceChange, Resource: "ClientRosters"},
			},
		},
	}
	seen := make(map[string]string)
	for _, tt := range writes {
		before := len(fake.Changes(principalID(liveHarbormaster)))
		rr := doRequestRecordedAs(t, h, liveEngineer, tt.method, tt.target, tt.body)
		assertStatus(t, rr.Code, http.StatusOK, rr.Body.Bytes())

		answer := answeredChanges(t, rr)
		if tt.want == nil {
			if answer != nil {
				t.Errorf("%s: the answer carries %s = %+v, want no header", tt.name, live.ChangesHeader, *answer)
			}

			continue
		}
		if answer == nil {
			t.Fatalf("%s: the answer carries no %s header, want one naming %v", tt.name, live.ChangesHeader, tt.want)
		}
		if !slices.Equal(answer.Changes, tt.want) || answer.All {
			t.Errorf("%s: the answer names %+v (all %t), want %+v", tt.name, answer.Changes, answer.All, tt.want)
		}
		if answer.Write == "" {
			t.Fatalf("%s: the answer names no write", tt.name)
		}
		if earlier, ok := seen[answer.Write]; ok {
			t.Errorf("%s: the answer names the write %q, which %q named too", tt.name, answer.Write, earlier)
		}
		seen[answer.Write] = tt.name

		// Every document the answer names is in her set, written by this write.
		hers := fake.Changes(principalID(liveEngineer))
		for _, doc := range tt.want {
			at := slices.IndexFunc(hers, func(change live.FakeChange) bool {
				return change.ChangeDocument == doc && change.Write == answer.Write
			})
			if at < 0 {
				t.Errorf("%s: her change set %v holds no %+v written by %q", tt.name, changeNames(hers), doc, answer.Write)
			}
		}
		// The harbormaster's documents of the same write carry the same id, which his
		// tab never learned: to him they are somebody else's change. Two writes within
		// one second share a document, so the count is of documents this write wrote.
		var his []string
		all := fake.Changes(principalID(liveHarbormaster))
		for i := range all {
			if all[i].Write == answer.Write {
				his = append(his, changeName(&all[i]))
			}
		}
		slices.Sort(his)
		if !slices.Equal(his, tt.harbormaster) {
			t.Errorf("%s: the harbormaster's documents of this write = %v, want %v (his set held %d documents before it)", tt.name, his, tt.harbormaster, before)
		}
	}
}

// decodeJSON decodes a response body into v.
func decodeJSON(body []byte, v any) error {
	if err := json.Unmarshal(body, v); err != nil {
		return errors.Wrapf(err, "json.Unmarshal(%s)", body)
	}

	return nil
}

// The derived resources' cast: who watches a board, and who writes the tables behind it.
const (
	liveDispatcher    accesstypes.User = "live-dispatcher"
	liveQuartermaster accesstypes.User = "live-quartermaster"
	liveAnalyst       accesstypes.User = "live-analyst"
	liveBooking       accesstypes.User = "live-booking"
	liveTabBoards                      = "tab-boards-1"
)

// TestLivePages_derivedResources plays the publish through the virtual and computed
// resources: a mission's write reaches the mission board, whose rows are Missions' rows
// (@rowsOf), under the mission's own key and as the sector's list, exactly as Missions'
// own subscribers are reached, and the client rosters the board's names are read from,
// which count a client's missions; a client's write, a global table the rosters read,
// reaches every subscriber of the rosters in every sector as one resource document, a
// board that shows its clients by name among them;
// a ship's write reaches the hazard board, a computed resource that declares Ships with
// @changedBy, in its sector alone; and the expense manifests, a computed resource that
// declares nothing although its body reads Missions, hear nothing at all.
func TestLivePages_derivedResources(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	db, err := prepareDatabase(ctx, t, migrationsSource, demoSeedSource)
	if err != nil {
		t.Fatal(err)
	}
	fake := live.NewFake()
	h := newTestAppWithLive(db, grants{
		accesstypes.List:   {"MissionBoards", "ExpenseManifests", "SectorHazardBoards", fieldResource("MissionBoards", "clientId"), fieldResource("ClientRosters", "name")},
		accesstypes.Read:   {"MissionBoards"},
		accesstypes.Update: slices.Concat(withFields("Missions", "brief"), withFields("Clients", "insured"), withFields("Ships", "cargoBays")),
	}, fake)

	// The dispatcher's mission board at Anvil with the Hauler open, the pilot's board and
	// hazard board at Bastion, the quartermaster's expense manifests at Anvil, and the
	// analyst's hazard board at Anvil.
	subscribe := []struct {
		user   accesstypes.User
		tab    string
		target string
	}{
		{liveDispatcher, liveTabBoards, versioned(sectorPath(anvil, "mission-boards"), liveSeed)},
		{liveDispatcher, liveTabBoards, versioned(sectorPath(anvil, "mission-boards/"+missionHaulerID), liveSeed)},
		{liveBastionPilot, liveTabBastion, sectorPath(bastion, "mission-boards")},
		{liveBastionPilot, liveTabBastion, sectorPath(bastion, "sector-hazard-boards")},
		{liveQuartermaster, liveTabBoards, sectorPath(anvil, "expense-manifests")},
		{liveAnalyst, liveTabBoards, sectorPath(anvil, "sector-hazard-boards")},
	}
	for _, s := range subscribe {
		rr := doRequestRecordedWithHeaders(t, h, s.user, http.MethodGet, s.target, "", liveHeaders(s.tab))
		assertStatus(t, rr.Code, http.StatusOK, rr.Body.Bytes())
	}
	wantSubscriptions := []string{
		fmt.Sprintf("%s|%s|MissionBoards||%s", principalID(liveDispatcher), liveTabBoards, anvil),
		fmt.Sprintf("%s|%s|MissionBoards|%s|%s", principalID(liveDispatcher), liveTabBoards, missionHaulerID, anvil),
		fmt.Sprintf("%s|%s|ClientRosters||%s", principalID(liveDispatcher), liveTabBoards, anvil),
		fmt.Sprintf("%s|%s|MissionBoards||%s", principalID(liveBastionPilot), liveTabBastion, bastion),
		fmt.Sprintf("%s|%s|ClientRosters||%s", principalID(liveBastionPilot), liveTabBastion, bastion),
		fmt.Sprintf("%s|%s|SectorHazardBoards||%s", principalID(liveBastionPilot), liveTabBastion, bastion),
		fmt.Sprintf("%s|%s|ExpenseManifests||%s", principalID(liveQuartermaster), liveTabBoards, anvil),
		fmt.Sprintf("%s|%s|SectorHazardBoards||%s", principalID(liveAnalyst), liveTabBoards, anvil),
	}
	slices.Sort(wantSubscriptions)
	if got := subscriptionNames(fake.Subscriptions()); !slices.Equal(got, wantSubscriptions) {
		t.Fatalf("subscriptions after the live requests = %v, want %v", got, wantSubscriptions)
	}

	steps := []struct {
		name   string
		target string
		body   string
		want   map[accesstypes.User][]string
	}{
		{
			name:   "the Hauler's brief is rewritten: the board's row and the sector's list, as Missions' own, and the client rosters the board's names are read from; the manifests, undeclared, hear nothing",
			target: "/console/api/resources",
			body:   fmt.Sprintf(`[{"op":"patch","path":%q,"value":{"brief":"Reroute through the Anvil lanes."}}]`, opPath(anvil, "missions/"+missionHaulerID)),
			want: map[accesstypes.User][]string{
				liveDispatcher: {
					"list|MissionBoards||" + anvil + "|false",
					"resource|ClientRosters|||false",
					"row|MissionBoards|" + missionHaulerID + "||false",
				},
				liveBastionPilot:  {},
				liveQuartermaster: {},
				liveAnalyst:       {},
			},
		},
		{
			name:   "a client is insured: Clients is global, so the client rosters are told once in every sector, wholesale, and a board that shows its clients by name hears it there",
			target: "/console/api/clients",
			body:   fmt.Sprintf(`[{"op":"patch","path":"/%s","value":{"insured":true}}]`, clientMeridianID),
			want: map[accesstypes.User][]string{
				liveDispatcher: {
					"list|MissionBoards||" + anvil + "|false",
					"resource|ClientRosters|||false",
					"row|MissionBoards|" + missionHaulerID + "||false",
				},
				liveBastionPilot:  {"resource|ClientRosters|||false"},
				liveQuartermaster: {},
				liveAnalyst:       {},
			},
		},
		{
			name:   "a ship's bays change: the hazard board, which declares Ships, is told in Anvil alone",
			target: "/console/api/resources",
			body:   fmt.Sprintf(`[{"op":"patch","path":%q,"value":{"cargoBays":[12,8]}}]`, opPath(anvil, "ships/"+shipKingfisherID)),
			want: map[accesstypes.User][]string{
				liveDispatcher: {
					"list|MissionBoards||" + anvil + "|false",
					"resource|ClientRosters|||false",
					"row|MissionBoards|" + missionHaulerID + "||false",
				},
				liveBastionPilot:  {"resource|ClientRosters|||false"},
				liveQuartermaster: {},
				liveAnalyst:       {"resource|SectorHazardBoards|||false"},
			},
		},
	}
	for _, step := range steps {
		status, body := doRequestAs(t, h, liveBooking, http.MethodPatch, step.target, step.body)
		assertStatus(t, status, http.StatusOK, body)
		for user, want := range step.want {
			if got := changeNames(fake.Changes(principalID(user))); !slices.Equal(got, want) {
				t.Errorf("%s: %s's change set = %v, want %v", step.name, user, got, want)
			}
		}
	}
	if got := changeNames(fake.Changes(principalID(liveBooking))); len(got) != 0 {
		t.Errorf("the writer subscribed to nothing and receives nothing; change set = %v", got)
	}
}

// TestLivePages_rowNotThere pins what a live read keeps when it is answered that the row
// is not there: nothing. The harbormaster's tab holds Anvil's fleet board live and asks,
// live, for an id no ship has and for the Patient Heron through Bastion's route, where she
// is not: each is answered 404, the record holds the board's subscription alone, and when
// the Heron's refit then writes her row the tab is told of the board and of no row. Asked
// through Anvil's route, where she is, the Heron is answered and her row's subscription
// stays.
func TestLivePages_rowNotThere(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	db, err := prepareDatabase(ctx, t, migrationsSource, demoSeedSource)
	if err != nil {
		t.Fatal(err)
	}
	fake := live.NewFake()
	h := newTestAppWithLive(db, grants{
		accesstypes.List:    {"Ships"},
		accesstypes.Read:    {"Ships"},
		accesstypes.Execute: {"StartFlightTest", "PassFlightTest"},
	}, fake)
	nowhere, err := impulse.NewUUID()
	if err != nil {
		t.Fatalf("impulse.NewUUID: %v", err)
	}

	ask := func(target string, wantStatus int) *httptest.ResponseRecorder {
		t.Helper()

		rr := doRequestRecordedWithHeaders(t, h, liveHarbormaster, http.MethodGet, versioned(target, liveSeed), "", liveHeaders(liveTabAnvil))
		assertStatus(t, rr.Code, wantStatus, rr.Body.Bytes())

		return rr
	}
	board := fmt.Sprintf("%s|%s|Ships||%s", principalID(liveHarbormaster), liveTabAnvil, anvil)
	heron := fmt.Sprintf("%s|%s|Ships|%s|%s", principalID(liveHarbormaster), liveTabAnvil, shipPatientHeronID, anvil)
	holds := func(when string, want ...string) {
		t.Helper()

		slices.Sort(want)
		if got := subscriptionNames(fake.Subscriptions()); !slices.Equal(got, want) {
			t.Errorf("%s: the record holds %v, want %v", when, got, want)
		}
	}

	ask(sectorPath(anvil, "ships"), http.StatusOK)
	holds("after the fleet board", board)

	for _, tt := range []struct {
		name   string
		target string
	}{
		{name: "an id no ship has", target: sectorPath(anvil, "ships/"+nowhere.String())},
		{name: "the Heron through Bastion's route", target: sectorPath(bastion, "ships/"+shipPatientHeronID)},
	} {
		rr := ask(tt.target, http.StatusNotFound)
		if got := rr.Header().Get("Cache-Control"); got == live.CacheControl {
			t.Errorf("%s: Cache-Control = %q, want the 404 not marked cacheable", tt.name, got)
		}
		if got := rr.Header().Get(live.NamesHeader); got != "" {
			t.Errorf("%s: %s = %q, want none", tt.name, live.NamesHeader, got)
		}
		holds("after "+tt.name, board)
	}

	// The tab renews naming the board and both rows: the record holds neither row, so the
	// renewal drops both and writes neither.
	renewal := fmt.Sprintf(`{"tab":%q,"subscriptions":[{"resource":"Ships","domain":%q},{"resource":"Ships","key":%q,"domain":%q},{"resource":"Ships","key":%q,"domain":%q}]}`,
		liveTabAnvil, anvil, nowhere, anvil, shipPatientHeronID, bastion)
	renew := doRequestRecordedWithHeaders(t, h, liveHarbormaster, http.MethodPost, consoleAPI+"/"+live.RenewRoute, renewal, liveHeaders(liveTabAnvil))
	assertStatus(t, renew.Code, http.StatusOK, renew.Body.Bytes())
	var renewed live.RenewResponse
	if err := decodeJSON(renew.Body.Bytes(), &renewed); err != nil {
		t.Fatal(err)
	}
	wantKept := []live.SubscriptionRequest{{Resource: "Ships", Domain: anvil}}
	wantDropped := []live.SubscriptionRequest{{Resource: "Ships", Key: nowhere.String(), Domain: anvil}, {Resource: "Ships", Key: shipPatientHeronID, Domain: bastion}}
	if !slices.Equal(renewed.Kept, wantKept) || !slices.Equal(renewed.Dropped, wantDropped) {
		t.Errorf("the renewal kept %v and dropped %v, want %v and %v", renewed.Kept, renewed.Dropped, wantKept, wantDropped)
	}
	holds("after the renewal", board)

	for _, transition := range []string{"start-flight-test", "pass-flight-test"} {
		status, body := doRequestAs(t, h, liveEngineer, http.MethodPost, sectorPath(anvil, transition), fmt.Sprintf(`{"refitId":%q}`, refitHeronID))
		assertStatus(t, status, http.StatusOK, body)
	}
	if got, want := changeNames(fake.Changes(principalID(liveHarbormaster))), []string{"list|Ships||" + anvil + "|false"}; !slices.Equal(got, want) {
		t.Errorf("the harbormaster's change set after the refit = %v, want %v: the board, and no row", got, want)
	}

	rr := ask(sectorPath(anvil, "ships/"+shipPatientHeronID), http.StatusOK)
	if got := rr.Header().Get("Cache-Control"); got != live.CacheControl {
		t.Errorf("the Heron through Anvil's route: Cache-Control = %q, want %q", got, live.CacheControl)
	}
	holds("after the Heron through Anvil's route", board, heron)
}

// TestLivePages_rowUnderAnotherTenant pins that a row's subscription is kept under the
// sector the row was read in. The harbormaster's tab reads the Patient Heron live through
// Anvil's route. A renewal that names the Heron in Bastion, or in no sector, is dropped and
// extends nothing. Asked for through Bastion's route, where she is not, the Heron is
// answered 404 and the subscription Anvil's read made stays. A renewal that names her in
// Anvil is kept and extends it, and the refit that then writes her row still tells the tab.
func TestLivePages_rowUnderAnotherTenant(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	db, err := prepareDatabase(ctx, t, migrationsSource, demoSeedSource)
	if err != nil {
		t.Fatal(err)
	}
	fake := live.NewFake()
	// The grant table is blind to the sector: the harbormaster may read Ships in Anvil and
	// in Bastion, so a renewal that names the Heron in Bastion passes the grants, and it is
	// the record that holds no subscription there.
	h := newTestAppWithLive(db, grants{
		accesstypes.List:    {"Ships"},
		accesstypes.Read:    {"Ships"},
		accesstypes.Execute: {"StartFlightTest", "PassFlightTest"},
	}, fake)

	heron := fmt.Sprintf("%s|%s|Ships|%s|%s", principalID(liveHarbormaster), liveTabAnvil, shipPatientHeronID, anvil)
	// heldUntil answers when the record's one subscription, the Heron under Anvil, expires;
	// the zero time when the record holds no one subscription.
	heldUntil := func(when string) time.Time {
		t.Helper()

		subs := fake.Subscriptions()
		if got := subscriptionNames(subs); !slices.Equal(got, []string{heron}) {
			t.Errorf("%s: the record holds %v, want the Heron under Anvil alone, %v", when, got, heron)
		}
		if len(subs) != 1 {
			return time.Time{}
		}

		return subs[0].Expiry
	}
	renew := func(sub string) live.RenewResponse {
		t.Helper()

		body := fmt.Sprintf(`{"tab":%q,"subscriptions":[%s]}`, liveTabAnvil, sub)
		rr := doRequestRecordedWithHeaders(t, h, liveHarbormaster, http.MethodPost, consoleAPI+"/"+live.RenewRoute, body, liveHeaders(liveTabAnvil))
		assertStatus(t, rr.Code, http.StatusOK, rr.Body.Bytes())
		var renewed live.RenewResponse
		if err := decodeJSON(rr.Body.Bytes(), &renewed); err != nil {
			t.Fatal(err)
		}

		return renewed
	}

	read := doRequestRecordedWithHeaders(t, h, liveHarbormaster, http.MethodGet, versioned(sectorPath(anvil, "ships/"+shipPatientHeronID), liveSeed), "", liveHeaders(liveTabAnvil))
	assertStatus(t, read.Code, http.StatusOK, read.Body.Bytes())
	readUntil := heldUntil("after the Heron through Anvil's route")

	for _, tt := range []struct {
		name string
		sub  string
		want live.SubscriptionRequest
	}{
		{
			name: "a renewal naming the Heron in Bastion",
			sub:  fmt.Sprintf(`{"resource":"Ships","key":%q,"domain":%q}`, shipPatientHeronID, bastion),
			want: live.SubscriptionRequest{Resource: "Ships", Key: shipPatientHeronID, Domain: bastion},
		},
		{
			name: "a renewal naming the Heron in no sector",
			sub:  fmt.Sprintf(`{"resource":"Ships","key":%q}`, shipPatientHeronID),
			want: live.SubscriptionRequest{Resource: "Ships", Key: shipPatientHeronID},
		},
	} {
		renewed := renew(tt.sub)
		if len(renewed.Kept) != 0 || !slices.Equal(renewed.Dropped, []live.SubscriptionRequest{tt.want}) {
			t.Errorf("%s: kept %v and dropped %v, want nothing kept and %v dropped", tt.name, renewed.Kept, renewed.Dropped, tt.want)
		}
		if got := heldUntil("after " + tt.name); !got.Equal(readUntil) {
			t.Errorf("%s: the Heron's subscription expires at %v, want %v, as the read left it", tt.name, got, readUntil)
		}
	}

	notThere := doRequestRecordedWithHeaders(t, h, liveHarbormaster, http.MethodGet, versioned(sectorPath(bastion, "ships/"+shipPatientHeronID), liveSeed), "", liveHeaders(liveTabAnvil))
	assertStatus(t, notThere.Code, http.StatusNotFound, notThere.Body.Bytes())
	if got := notThere.Header().Get(live.NamesHeader); got != "" {
		t.Errorf("the Heron through Bastion's route: %s = %q, want none", live.NamesHeader, got)
	}
	if got := heldUntil("after the Heron through Bastion's route"); !got.Equal(readUntil) {
		t.Errorf("after the Heron through Bastion's route: the Heron's subscription expires at %v, want %v, as Anvil's read left it", got, readUntil)
	}

	renewed := renew(fmt.Sprintf(`{"resource":"Ships","key":%q,"domain":%q}`, shipPatientHeronID, anvil))
	if want := []live.SubscriptionRequest{{Resource: "Ships", Key: shipPatientHeronID, Domain: anvil}}; !slices.Equal(renewed.Kept, want) || len(renewed.Dropped) != 0 {
		t.Errorf("a renewal naming the Heron in Anvil: kept %v and dropped %v, want %v kept and nothing dropped", renewed.Kept, renewed.Dropped, want)
	}
	if got := heldUntil("after a renewal naming the Heron in Anvil"); !got.After(readUntil) {
		t.Errorf("a renewal naming the Heron in Anvil: the Heron's subscription expires at %v, want later than %v", got, readUntil)
	}

	for _, transition := range []string{"start-flight-test", "pass-flight-test"} {
		status, body := doRequestAs(t, h, liveEngineer, http.MethodPost, sectorPath(anvil, transition), fmt.Sprintf(`{"refitId":%q}`, refitHeronID))
		assertStatus(t, status, http.StatusOK, body)
	}
	if got, want := changeNames(fake.Changes(principalID(liveHarbormaster))), []string{"row|Ships|" + shipPatientHeronID + "||false"}; !slices.Equal(got, want) {
		t.Errorf("the harbormaster's change set after the refit = %v, want %v", got, want)
	}
}

// TestLivePages_rowOfAnotherAccount pins the same for a row the person may not see: a crew
// member's logbook entry, which belongs to her account, asked for live by its id from
// another member's tab. The answer is the 404 of an id that is no entry, the record holds
// no subscription to the entry for that tab while the tab's own list stays, and the
// owner's own live read of it keeps hers.
func TestLivePages_rowOfAnotherAccount(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	fake := live.NewFake()
	w := newIdentityWorldWithLive(t, fake)
	// Neither holds a role anywhere.
	nell := crew.Name + live.AuthSeparator + string(makeCrewAccount(ctx, t, w.db, "nell"))
	keeper := crew.Name + live.AuthSeparator + string(makeCrewAccount(ctx, t, w.db, "keeper"))
	const nellTab, keeperTab = "tab-nell", "tab-keeper"
	nowhere, err := impulse.NewUUID()
	if err != nil {
		t.Fatalf("impulse.NewUUID: %v", err)
	}

	first := logbookEntry(t, w.h, "nell", entryValue("First watch", ""))
	read := func(user accesstypes.User, tab, target string) *httptest.ResponseRecorder {
		t.Helper()

		return doRequestRecordedWithHeaders(t, w.h, user, http.MethodGet, versioned(target, liveSeed), "", liveHeaders(tab))
	}

	list := read("keeper", keeperTab, logbookRoute)
	assertStatus(t, list.Code, http.StatusOK, list.Body.Bytes())
	asked := read("keeper", keeperTab, logbookRoute+"/"+first)
	noEntry := read("keeper", keeperTab, logbookRoute+"/"+nowhere.String())
	if asked.Code != http.StatusNotFound || asked.Code != noEntry.Code || asked.Body.String() != strings.ReplaceAll(noEntry.Body.String(), nowhere.String(), first) {
		t.Errorf("keeper's live read of nell's entry = %d %s, want 404 as of an id that is no entry: %d %s", asked.Code, asked.Body, noEntry.Code, noEntry.Body)
	}
	if got := asked.Header().Get(live.NamesHeader); got != "" {
		t.Errorf("keeper's live read of nell's entry: %s = %q, want none", live.NamesHeader, got)
	}
	own := read("nell", nellTab, logbookRoute+"/"+first)
	assertStatus(t, own.Code, http.StatusOK, own.Body.Bytes())

	var keeperRows, keeperLists, nellRows []string
	for _, sub := range fake.Subscriptions() {
		switch {
		case sub.Principal == keeper && sub.Key != "":
			keeperRows = append(keeperRows, sub.Key)
		case sub.Principal == keeper && sub.Tab == keeperTab && sub.Resource == logbookTable:
			keeperLists = append(keeperLists, string(sub.Domain))
		case sub.Principal == nell && sub.Tab == nellTab && sub.Resource == logbookTable && sub.Key != "":
			nellRows = append(nellRows, sub.Key)
		}
	}
	if len(keeperRows) != 0 {
		t.Errorf("the record holds keeper's subscriptions to the rows %v, want none", keeperRows)
	}
	if !slices.Equal(keeperLists, []string{""}) {
		t.Errorf("the record holds keeper's lists of %s in %q, want the one list of the whole application", logbookTable, keeperLists)
	}
	if !slices.Equal(nellRows, []string{first}) {
		t.Errorf("the record holds nell's subscriptions to the rows %v, want her entry %s", nellRows, first)
	}

	status, body := logbookOp(t, w.h, "nell", "patch", "/logbook-entries/"+first, `{"title":"First watch, amended"}`)
	assertStatus(t, status, http.StatusOK, body)
	changes := fake.Changes(keeper)
	for i := range changes {
		if changes[i].Kind == live.RowChange {
			t.Errorf("keeper's change set holds %s, want no row", changeName(&changes[i]))
		}
	}
}

// TestLivePages_rowRefusedPastTheGate pins that a live read refused past the gate keeps no
// listener. The harbormaster may list and read Ships and some of their fields, not every
// one: each field of a ship but its id needs a grant of its own, and she holds those on the
// name and the registry, none on lastRefitAt. Her tab holds Anvil's fleet board live and
// asks, live, for the Patient Heron's lastRefitAt: the gate admits the request, so the row's
// listener is registered before the read, and the read refuses it with 403. The record holds
// the board's subscription alone.
func TestLivePages_rowRefusedPastTheGate(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	db, err := prepareDatabase(ctx, t, migrationsSource, demoSeedSource)
	if err != nil {
		t.Fatal(err)
	}
	fake := live.NewFake()
	h := newTestAppWithLive(db, grants{
		accesstypes.List: withFields("Ships", "name", "registry"),
		accesstypes.Read: withFields("Ships", "name", "registry"),
	}, fake)

	board := doRequestRecordedWithHeaders(t, h, liveHarbormaster, http.MethodGet, versioned(sectorPath(anvil, "ships"), liveSeed), "", liveHeaders(liveTabAnvil))
	assertStatus(t, board.Code, http.StatusOK, board.Body.Bytes())
	refused := doRequestRecordedWithHeaders(t, h, liveHarbormaster, http.MethodGet, versioned(sectorPath(anvil, "ships/"+shipPatientHeronID), liveSeed)+"&columns=name,lastRefitAt", "", liveHeaders(liveTabAnvil))
	assertStatus(t, refused.Code, http.StatusForbidden, refused.Body.Bytes())

	want := []string{fmt.Sprintf("%s|%s|Ships||%s", principalID(liveHarbormaster), liveTabAnvil, anvil)}
	if got := subscriptionNames(fake.Subscriptions()); !slices.Equal(got, want) {
		t.Errorf("the record holds %v after the refused read, want the board's subscription alone, %v", got, want)
	}
}
