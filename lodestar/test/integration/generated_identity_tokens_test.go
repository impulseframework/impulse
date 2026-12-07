package integration

// generated_identity_tokens_test: the API keys of the crew as the generated management
// lists them for a person's page and revokes them: the whole application's list
// (CrewListedTokens), which says whether each token is live and who manages its account,
// and a sector's (CrewSectorTokens), which holds the tokens of the sector's people with
// the facts of the person's row; and the methods that revoke one token, named by its row
// of the list, and every token a person holds.
//
// The tokens a sign-in does not make (a revoked one, an expired one, the pair of a device
// authorization) are written straight to the table with the times each case needs.

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"

	"cloud.google.com/go/spanner"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/access/accesstest"
	initiator "github.com/impulseframework/impulse/db"
	"github.com/impulseframework/impulse/lodestar/pkg/auth/crew"
)

// The routes of the crew's two lists of its tokens, the API keys a person's page lists.
const (
	// crewListedKeysPath is the whole application's list.
	crewListedKeysPath = "crew-listed-tokens"
	// crewSectorKeysPath is a sector's list, under the sector.
	crewSectorKeysPath = "crew-sector-tokens"
)

// writtenToken is a token a test writes straight to the crew's tokens table: the
// account's, of its kind, live unless it is revoked or its time is past, and one of a
// device authorization's pair where it names the authorization's family.
type writtenToken struct {
	userID, kind, family string
	revoked              bool
	lasts                time.Duration
}

// writeCrewTokens writes the tokens to the crew's tokens table, for the droids outlet,
// each made a minute after the one before it, and answers their ids in the same order.
func writeCrewTokens(ctx context.Context, t *testing.T, db *initiator.SpannerDB, tokens ...writtenToken) []string {
	t.Helper()

	now := time.Now().UTC()
	ids := make([]string, 0, len(tokens))
	rows := make([]*spanner.Mutation, 0, len(tokens))
	for i, token := range tokens {
		id := impulse.Must(impulse.NewUUID()).String()
		hash := sha256.Sum256([]byte(id))
		row := map[string]any{
			"Id": id, "TokenHash": hash[:], "Kind": token.kind, "UserId": token.userID, "Outlet": crew.DroidsOutlet,
			"CreatedAt": now.Add(time.Duration(i-len(tokens)) * time.Minute), "ExpiresAt": now.Add(token.lasts),
		}
		if token.family == "" {
			row["Name"] = fmt.Sprintf("script %d", i+1)
		} else {
			row["FamilyId"], row["ClientId"] = token.family, "corral"
		}
		if token.revoked {
			row["RevokedAt"], row["RevokedReason"] = now.Add(-30*time.Second), "revoked"
		}
		ids = append(ids, id)
		rows = append(rows, spanner.InsertMap("CrewSessionTokens", row))
	}
	if _, err := db.Apply(ctx, rows); err != nil {
		t.Fatalf("writing the tokens: %v", err)
	}

	return ids
}

// listedTokens reads the crew's tokens as the browser's user, filtered by the filter, by
// the rows' ids.
func listedTokens(ctx context.Context, t *testing.T, b *browser, filter string) map[string]map[string]any {
	t.Helper()

	status, body := b.do(ctx, http.MethodGet, consoleAPI+"/"+crewListedKeysPath+"?limit=200&filter="+url.QueryEscape(filter), nil)
	assertStatus(t, status, http.StatusOK, body)

	return rowsByID(t, decodeRows(t, body), "id")
}

// offeredOn is the methods a row offers the browser's user to run against it: the row's
// Execute answer.
func offeredOn(ctx context.Context, t *testing.T, b *browser, path string) []any {
	t.Helper()

	status, body := b.do(ctx, http.MethodGet, consoleAPI+"/"+path+"?capabilities=Execute", nil)
	assertStatus(t, status, http.StatusOK, body)
	caps, _ := decodeRow(t, body)["zzCapabilities"].(map[string]any)
	offered, _ := caps["Execute"].([]any)

	return offered
}

// TestGeneratedIdentityListedTokens holds the whole application's list of the crew's
// tokens and the two methods that revoke them, on the served stack with the real session
// library behind the machine outlet. The pilot holds a live application token, a revoked
// one, an expired one and the live pair of a device authorization; the cadet holds one
// live token; bosun, whom Bastion holds alone and so manages, holds one live token. The
// list filtered as a person's page filters it reads the live tokens alone, and each row
// says whether the token is live and who manages its account, and carries no hash, no
// family and nothing of a revocation. Headquarters revokes a token of an account no
// sector manages, and not one of an account a sector manages, whose row offers no such
// method; revoking a token of a device authorization takes its pair with it. Revoking
// every token of the pilot's leaves none live, the cadet's standing, and refuses at once
// a key the pilot issued through the application. A role that holds neither grant is
// refused the list and both methods.
func TestGeneratedIdentityListedTokens(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := newServed(ctx, t)

	hq := newBrowser(t, s, consoleAPI)
	hq.signIn(ctx, "governor")
	pilotID, cadetID, bosunID := crewAccountID(ctx, t, hq, "pilot"), crewAccountID(ctx, t, hq, "cadet"), crewAccountID(ctx, t, hq, "bosun")
	family := impulse.Must(impulse.NewUUID()).String()
	hour := time.Hour
	written := writeCrewTokens(ctx, t, s.db,
		writtenToken{userID: pilotID, kind: "application", lasts: hour},
		writtenToken{userID: pilotID, kind: "application", lasts: hour, revoked: true},
		writtenToken{userID: pilotID, kind: "application", lasts: -time.Minute},
		writtenToken{userID: pilotID, kind: "access", family: family, lasts: hour},
		writtenToken{userID: pilotID, kind: "refresh", family: family, lasts: hour},
		writtenToken{userID: cadetID, kind: "application", lasts: hour},
		writtenToken{userID: bosunID, kind: "application", lasts: hour},
	)
	live, revoked, expired, access, refresh, cadets, bosuns := written[0], written[1], written[2], written[3], written[4], written[5], written[6]

	// The person's page reads the live tokens alone; unfiltered by live, the revoked and
	// the expired are rows that say they are not.
	pilots := "userId:eq:" + pilotID
	if got, want := slices.Sorted(maps.Keys(listedTokens(ctx, t, hq, pilots+",live:eq:true"))), slices.Sorted(slices.Values([]string{live, access, refresh})); !slices.Equal(got, want) {
		t.Errorf("the pilot's live tokens = %v, want %v", got, want)
	}
	every := listedTokens(ctx, t, hq, pilots)
	for id, wantLive := range map[string]bool{live: true, revoked: false, expired: false, access: true, refresh: true} {
		row := every[id]
		if row == nil {
			t.Errorf("the pilot's token %s is not listed", id)

			continue
		}
		if got := cell[bool](t, row, "live"); got != wantLive {
			t.Errorf("the pilot's token %s says live = %t, want %t", id, got, wantLive)
		}
		for _, never := range []string{"tokenHash", "familyId", "revokedAt", "revokedReason"} {
			if _, carried := row[never]; carried {
				t.Errorf("the pilot's token %s carries %s: %v", id, never, row)
			}
		}
		// No sector manages the pilot's account: the pilot holds a role for the whole
		// application.
		if row["managedByTenant"] != false || row["managingTenant"] != nil {
			t.Errorf("the pilot's token %s says managedByTenant = %v and managingTenant = %v, want false and none", id, row["managedByTenant"], row["managingTenant"])
		}
	}

	// The rows offer headquarters the methods: one token on its row, every token on the
	// person's row of the accounts.
	if offered := offeredOn(ctx, t, hq, crewListedKeysPath+"/"+live); !slices.Contains(offered, any("RevokeCrewSessionToken")) {
		t.Errorf("the pilot's live token offers headquarters %v, want RevokeCrewSessionToken among them", offered)
	}
	if offered := offeredOn(ctx, t, hq, crewListedAccountsPath+"/"+pilotID); !slices.Contains(offered, any("RevokeCrewUserTokens")) {
		t.Errorf("the pilot's account offers headquarters %v, want RevokeCrewUserTokens among them", offered)
	}

	// A token of an account a sector manages is the sector's to revoke: its row says who
	// manages the account, offers headquarters no revoke, and the call is refused.
	{
		row := listedTokens(ctx, t, hq, "userId:eq:"+bosunID)[bosuns]
		if row == nil || row["managedByTenant"] != true || text(row, "managingTenant") != bastion {
			t.Fatalf("bosun's token = %v, want managedByTenant = true and Bastion in managingTenant", row)
		}
		if offered := offeredOn(ctx, t, hq, crewListedKeysPath+"/"+bosuns); slices.Contains(offered, any("RevokeCrewSessionToken")) {
			t.Errorf("bosun's token offers headquarters %v, want no RevokeCrewSessionToken while Bastion manages the account", offered)
		}
		if status, body := hq.do(ctx, http.MethodPost, crewMethod("revoke-crew-session-token"), []byte(`{"tokenId":"`+bosuns+`"}`)); status != http.StatusForbidden {
			t.Errorf("the whole application's revoke of bosun's token: status %d, want 403: %s", status, body)
		}
		if row := listedTokens(ctx, t, hq, "userId:eq:"+bosunID)[bosuns]; row == nil || cell[bool](t, row, "live") != true {
			t.Errorf("bosun's token after the refused call = %v, want it live", row)
		}
	}

	// A token of a device authorization takes its pair with it, and the log says a token
	// was revoked, under the pilot.
	status, body := hq.do(ctx, http.MethodPost, crewMethod("revoke-crew-session-token"), []byte(`{"tokenId":"`+access+`"}`))
	assertStatus(t, status, http.StatusNoContent, body)
	every = listedTokens(ctx, t, hq, pilots)
	for _, id := range []string{access, refresh} {
		if row := every[id]; row == nil || cell[bool](t, row, "live") != false {
			t.Errorf("the device authorization's token %s after its pair was revoked = %v, want not live", id, row)
		}
	}
	saidOf := func(what string) int {
		t.Helper()

		said := 0
		for _, row := range auditRowsOf(auditRows(ctx, t, hq, "", "act:eq:tokenRevoked"), "tokenRevoked", "pilot") {
			if text(row, "what") == what {
				said++
			}
		}

		return said
	}
	if said := saidOf("Revoked a token"); said != 1 {
		t.Errorf("the log says %d time(s) of the pilot that a token was revoked, want once", said)
	}

	// A key the pilot issues through the application acts at the machine outlet until
	// every token of the pilot's is revoked, and is refused at once after.
	pilot := newBrowser(t, s, consoleAPI)
	pilot.signIn(ctx, "pilot")
	status, body = pilot.do(ctx, http.MethodPost, consoleAPI+"/user/tokens", []byte(`{"name":"patrol script","outlet":"droids"}`))
	var issued struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(body, &issued); err != nil || status != http.StatusOK || issued.Token == "" {
		t.Fatalf("the pilot issuing a key: status %d, want 200 with the key (the answer is not printed: it carries the secret)", status)
	}
	if status, _ := droid(ctx, t, s, issued.Token, http.MethodGet, "/droids/features", nil); status != http.StatusOK {
		t.Fatalf("the pilot's key at the machine outlet before its account's keys are revoked: status %d, want 200", status)
	}
	revokeAll := func() {
		t.Helper()

		status, body := hq.do(ctx, http.MethodPost, crewMethod("revoke-crew-user-tokens"), []byte(`{"userId":"`+pilotID+`"}`))
		assertStatus(t, status, http.StatusNoContent, body)
	}
	revokeAll()
	if left := listedTokens(ctx, t, hq, pilots+",live:eq:true"); len(left) != 0 {
		t.Errorf("the pilot's live tokens after revoke-crew-user-tokens = %v, want none", left)
	}
	if row := listedTokens(ctx, t, hq, "userId:eq:"+cadetID)[cadets]; row == nil || cell[bool](t, row, "live") != true {
		t.Errorf("the cadet's token after the pilot's were revoked = %v, want it live", row)
	}
	if reason := readColumn[spanner.NullString](ctx, t, s.db, "CrewSessionTokens", spanner.Key{live}, "RevokedReason"); reason.StringVal != "user" {
		t.Errorf("the reason stored on the pilot's token = %v, want user", reason)
	}
	if status, _ := droid(ctx, t, s, issued.Token, http.MethodGet, "/droids/features", nil); status != http.StatusUnauthorized {
		t.Errorf("the pilot's key at the machine outlet after its account's keys were revoked: status %d, want 401", status)
	}
	if said := saidOf("Revoked every token"); said != 1 {
		t.Errorf("the log says %d time(s) of the pilot that every token was revoked, want once", said)
	}
	// Run again, with nothing left to revoke, it answers as before and writes no record.
	revokeAll()
	if said := saidOf("Revoked every token"); said != 1 {
		t.Errorf("the log says %d time(s) of the pilot that every token was revoked after a second call, want once", said)
	}

	// The cadet's role holds neither grant: the list and both methods refuse her.
	cadet := newBrowser(t, s, consoleAPI)
	cadet.signIn(ctx, "cadet")
	for _, call := range []struct {
		name, method, path string
		body               []byte
	}{
		{"the list", http.MethodGet, consoleAPI + "/" + crewListedKeysPath + "?limit=200", nil},
		{"revoke-crew-session-token", http.MethodPost, crewMethod("revoke-crew-session-token"), []byte(`{"tokenId":"` + cadets + `"}`)},
		{"revoke-crew-user-tokens", http.MethodPost, crewMethod("revoke-crew-user-tokens"), []byte(`{"userId":"` + cadetID + `"}`)},
	} {
		if status, body := cadet.do(ctx, call.method, call.path, call.body); status != http.StatusForbidden {
			t.Errorf("the cadet's %s: status %d, want 403: %s", call.name, status, body)
		}
	}
	if row := listedTokens(ctx, t, hq, "userId:eq:"+cadetID)[cadets]; row == nil || cell[bool](t, row, "live") != true {
		t.Errorf("the cadet's token after her refused calls = %v, want it live", row)
	}
}

// TestGeneratedIdentitySectorTokens holds a sector's list of its people's tokens and the
// sector's two methods that revoke them, in the world of the sector's lists: under
// Anvil's address the Marshal is listed the token of ada, whom Anvil holds alone and so
// manages, and no token of bo, who holds a role at Bastion too, or of di, who is no
// person of Anvil's. The revoke of one token goes through for ada's, is refused for bo's
// and does not find di's; the revoke of every token leaves ada none live, and the log
// says so under ada.
func TestGeneratedIdentitySectorTokens(t *testing.T) {
	t.Parallel()
	w := newTenantListsWorld(t)
	ctx := t.Context()

	// The grants this suite proves, pinned to the roles file (conditions-proven).
	accesstest.ProvesGrant(t, crew.Roles(), "SectorMarshal", "List", "CrewSectorTokens", "managedHere = true")
	accesstest.ProvesGrant(t, crew.Roles(), "SectorMarshal", "Read", "CrewSectorTokens", "managedHere = true")
	accesstest.ProvesGrant(t, crew.Roles(), "SectorMarshal", "Execute", "RevokeCrewSectorSessionToken", "managedHere = true")

	hour := time.Hour
	written := writeCrewTokens(ctx, t, w.db,
		writtenToken{userID: w.ids["ada"], kind: "application", lasts: hour},
		writtenToken{userID: w.ids["ada"], kind: "application", lasts: hour},
		writtenToken{userID: w.ids["bo"], kind: "application", lasts: hour},
		writtenToken{userID: w.ids["di"], kind: "application", lasts: hour},
	)
	adas, adasOther, bos, dis := written[0], written[1], written[2], written[3]

	listed := sectorList(t, w.h, "marshal", anvil, crewSectorKeysPath)
	if row := listed[adas]; row == nil || row["managedHere"] != true || cell[string](t, row, "userId") != w.ids["ada"] {
		t.Errorf("ada's token on Anvil's list = %v, want ada's row, managedHere = true", row)
	}
	for name, id := range map[string]string{"bo": bos, "di": dis} {
		if row, found := listed[id]; found {
			t.Errorf("Anvil's list holds %s's token: %v", name, row)
		}
	}

	post := func(method, body string) (int, []byte) {
		return doRequestAs(t, w.h, "marshal", http.MethodPost, sectorPath(anvil, method), body)
	}
	for _, tt := range []struct {
		name, token string
		want        int
	}{
		{"di, of another sector", dis, http.StatusNotFound},
		{"bo, whom Anvil does not manage", bos, http.StatusForbidden},
		{"ada, whom Anvil manages", adas, http.StatusNoContent},
	} {
		status, body := post("revoke-crew-sector-session-token", `{"tokenId":"`+tt.token+`"}`)
		assertStatus(t, status, tt.want, body)
	}
	for id, wantRevoked := range map[string]bool{adas: true, adasOther: false, bos: false, dis: false} {
		if got := readColumn[spanner.NullTime](ctx, t, w.db, "CrewSessionTokens", spanner.Key{id}, "RevokedAt").Valid; got != wantRevoked {
			t.Errorf("token %s revoked = %v, want %v", id, got, wantRevoked)
		}
	}

	status, body := post("revoke-crew-sector-user-tokens", fmt.Sprintf(`{"userId":%q}`, w.ids["ada"]))
	assertStatus(t, status, http.StatusNoContent, body)
	if got := readColumn[spanner.NullTime](ctx, t, w.db, "CrewSessionTokens", spanner.Key{adasOther}, "RevokedAt"); !got.Valid {
		t.Errorf("ada's other token after revoke-crew-sector-user-tokens is not revoked")
	}
	status, body = doRequestAs(t, w.h, "governor", http.MethodGet, consoleAPI+"/"+crewAuditPath+"?limit=200&filter="+url.QueryEscape("act:eq:tokenRevoked"), "")
	assertStatus(t, status, http.StatusOK, body)
	said := 0
	for _, row := range auditRowsOf(decodeRows(t, body), "tokenRevoked", "ada") {
		if text(row, "what") == "Revoked every token" {
			said++
		}
	}
	if said != 1 {
		t.Errorf("the log says %d time(s) of ada that every token was revoked, want once", said)
	}
}
