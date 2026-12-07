//go:build skipAuth

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/spanner"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/lodestar/pkg/identity/crewidentity"
	"github.com/impulseframework/impulse/resource"
	"google.golang.org/grpc/codes"
)

// invited is the generated invite method's answer.
type invited struct {
	ID   string `json:"id"`
	Sent bool   `json:"sent"`
}

// inviteCrew posts the generated invite method as the browser and decodes its answer.
func inviteCrew(ctx context.Context, t *testing.T, b *browser, body string) invited {
	t.Helper()

	status, respBody := b.Do(ctx, http.MethodPost, consoleAPI+"/invite-crew-user", []byte(body))
	assertStatus(t, status, http.StatusOK, respBody)
	var answer invited
	if err := json.Unmarshal(respBody, &answer); err != nil || answer.ID == "" {
		t.Fatalf("invite-crew-user answered %s (%v), want the invitation's id", respBody, err)
	}

	return answer
}

// TestGeneratedIdentityInvitations holds the invitations of the generated management on
// the served stack, with the real session manager and its mail: the invitation is
// written in the method's transaction and its message goes once that has committed,
// the answer says whether it went, an invitation whose message could not be sent is
// ended, an invitation gives a role, the person who follows the link holds it, an
// invitation that names neither a sector nor every sector is held to the whole
// application's roles and says what to choose for a sector's, an invitation into every
// sector is held to the sectors' roles, and a withdrawal holds to invitations.
//
// Demonstrates: auth.generated-identity.
func TestGeneratedIdentityInvitations(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := newServed(ctx, t)

	hq := newBrowser(t, s, consoleAPI)
	hq.signIn(ctx, "governor")
	governorID := crewAccountID(ctx, t, hq, "governor")
	consumed := func(id string) bool {
		return readColumn[spanner.NullTime](ctx, t, s.db, "CrewSessionMailLinks", spanner.Key{id}, "ConsumedAt").Valid
	}
	// ended reads when the link id was consumed and when it was withdrawn.
	ended := func(id string) (consumedAt, withdrawnAt spanner.NullTime) {
		consumedAt = readColumn[spanner.NullTime](ctx, t, s.db, "CrewSessionMailLinks", spanner.Key{id}, "ConsumedAt")
		withdrawnAt = readColumn[spanner.NullTime](ctx, t, s.db, "CrewSessionMailLinks", spanner.Key{id}, "WithdrawnAt")

		return consumedAt, withdrawnAt
	}

	// A cadet holds no grant on the method; an invitation gives a role, which exists
	// where the invitation gives it.
	cadet := newBrowser(t, s, consoleAPI)
	cadet.signIn(ctx, "cadet")
	if status, body := cadet.Do(ctx, http.MethodPost, consoleAPI+"/invite-crew-user", []byte(`{"email":"ensign@example.com","roles":["ClientBrowser"]}`)); status != http.StatusForbidden {
		t.Errorf("the cadet's invitation: status %d, want 403: %s", status, body)
	}
	for name, body := range map[string]string{
		"without a role":                       `{"email":"ensign@example.com"}`,
		"with a role that does not exist":      `{"email":"ensign@example.com","roles":["NoSuchRole"]}`,
		"with a global role into a sector":     `{"email":"ensign@example.com","roles":["ClientBrowser"],"domain":"` + anvil + `"}`,
		"with a global role into every sector": `{"email":"ensign@example.com","roles":["ClientBrowser"],"everyDomain":true}`,
		"into one sector and every sector":     `{"email":"ensign@example.com","roles":["Pilot"],"domain":"` + anvil + `","everyDomain":true}`,
		"to something that is no address":      `{"email":"ensign at example","roles":["ClientBrowser"]}`,
		"into a sector named by an empty name": `{"email":"ensign@example.com","roles":["Pilot"],"domain":""}`,
	} {
		if status, respBody := hq.Do(ctx, http.MethodPost, consoleAPI+"/invite-crew-user", []byte(body)); status != http.StatusBadRequest {
			t.Errorf("an invitation %s: status %d, want 400: %s", name, status, respBody)
		}
	}
	// A sector's role in an invitation that names neither a sector nor every sector:
	// the invitation is into the whole application, where no such role exists, and
	// the refusal says what to choose. Were it sent, nobody could accept it: the
	// acceptance gives a role in the place the invitation keeps and nowhere else.
	// The refusal names the first role that is a sector's in words.
	const noSector = " is held in a sector, and this invitation names none. Choose the sector it is for, or every sector."
	for roles, words := range map[string]string{`["SectorMarshal"]`: `Sector marshal`, `["ClientBrowser","Pilot"]`: `Pilot`} {
		status, respBody := hq.Do(ctx, http.MethodPost, consoleAPI+"/invite-crew-user", []byte(`{"email":"ensign@example.com","roles":`+roles+`}`))
		if status != http.StatusBadRequest {
			t.Errorf("an invitation of %s with no sector named: status %d, want 400: %s", roles, status, respBody)

			continue
		}
		if got, want := refusalMessage(t, respBody), "The role "+words+noSector; got != want {
			t.Errorf("an invitation of %s with no sector named says %q, want %q", roles, got, want)
		}
	}
	for _, message := range s.mail.Messages() {
		if message.To == "ensign@example.com" {
			t.Errorf("a refused invitation mailed the ensign: %q", message.Subject)
		}
	}

	// The invitation into the application: written and mailed, the answer says it
	// went, the row is the session library's, and the list shows it standing.
	const email, username = "ensign@example.com", "ensign"
	answer := inviteCrew(ctx, t, hq, `{"email":"Ensign <`+email+`>","roles":["ClientBrowser"]}`)
	if !answer.Sent {
		t.Fatalf("the invitation's answer says the message did not go: %+v", answer)
	}
	if got := readColumn[string](ctx, t, s.db, "CrewSessionMailLinks", spanner.Key{answer.ID}, "Kind"); got != "invitation" {
		t.Errorf("the stored link's kind = %q, want invitation", got)
	}
	if got := readColumn[spanner.NullString](ctx, t, s.db, "CrewSessionMailLinks", spanner.Key{answer.ID}, "InvitedByUserId"); got.StringVal != governorID {
		t.Errorf("the invitation's sender = %v, want the governor (%s)", got, governorID)
	}
	if got := readColumn[spanner.NullString](ctx, t, s.db, "CrewSessionMailLinks", spanner.Key{answer.ID}, "TenantId"); got.Valid {
		t.Errorf("the invitation's tenant = %v, want none: it is into the application", got)
	}
	status, body := hq.Do(ctx, http.MethodGet, consoleAPI+"/crew-session-mail-links/"+answer.ID, nil)
	assertStatus(t, status, http.StatusOK, body)
	listed := decodeRow(t, body)
	if cell[string](t, listed, "email") != email || cell[string](t, listed, "kind") != "invitation" || listed["consumedAt"] != nil {
		t.Errorf("the invitation as the generated resource reads it = %v, want it standing for %s", listed, email)
	}
	if marked, _ := listed["everyTenant"].(bool); marked {
		t.Errorf("the invitation into the application as the generated resource reads it = %v, want no mark for every sector", listed)
	}
	if _, hashed := listed["tokenHash"]; hashed {
		t.Errorf("the generated resource serves the token's hash: %v", listed)
	}
	message, token := lastMailTo(t, s, email, "invitation")
	if message.Subject != "You are invited to Lodestar" {
		t.Errorf("the invitation's subject = %q", message.Subject)
	}

	// The person follows the link on a browser of their own, creates a login with a
	// password, and holds the role: the acceptance is the session library's, unchanged.
	stranger := newBrowser(t, s, consoleAPI)
	if status, body := stranger.Do(ctx, http.MethodGet, consoleAPI+"/user/session", nil); status != http.StatusOK {
		t.Fatalf("GET session before the invitation: status %d: %s", status, body)
	}
	if status, body := stranger.Do(ctx, http.MethodPost, consoleAPI+"/user/invitation", jsonBody(t, map[string]string{"token": token})); status != http.StatusOK {
		t.Fatalf("opening the invitation: status %d: %s", status, body)
	}
	if status, body := stranger.Do(ctx, http.MethodPost, consoleAPI+"/user/invitation/sign-up", jsonBody(t, map[string]string{"username": username, "password": signUpPassword})); status != http.StatusOK {
		t.Fatalf("signing up at the invitation: status %d: %s", status, body)
	}
	stranger.SecondFactor(ctx, username, false)
	if sess := stranger.session(ctx); sess["authenticated"] != true || sess["username"] != username {
		t.Fatalf("the session after the sign-up = %v, want %s signed in", sess, username)
	}
	if status, body := stranger.Do(ctx, http.MethodGet, consoleAPI+"/clients?limit=1", nil); status != http.StatusOK {
		t.Errorf("the invited person's client list: status %d, want 200 by the role the invitation gave: %s", status, body)
	}
	if !consumed(answer.ID) {
		t.Error("the accepted invitation still stands")
	}
	if _, withdrawnAt := ended(answer.ID); withdrawnAt.Valid {
		t.Errorf("the accepted invitation's WithdrawnAt = %v, want none: it was accepted, not taken back", withdrawnAt)
	}

	// An invitation into a sector carries the sector.
	sector := inviteCrew(ctx, t, hq, `{"email":"wingman@example.com","roles":["Pilot"],"domain":"`+anvil+`"}`)
	if got := readColumn[spanner.NullString](ctx, t, s.db, "CrewSessionMailLinks", spanner.Key{sector.ID}, "TenantId"); got.StringVal != anvil {
		t.Errorf("the sector invitation's tenant = %v, want anvil", got)
	}

	// The sector's own list of its invitations holds it, standing, and no other
	// sector's does; once withdrawn it is still the sector's row, and stands no more.
	sectorInvitation := func(sectorID string) (int, map[string]any) {
		status, body := hq.Do(ctx, http.MethodGet, sectorPath(sectorID, "crew-sector-invitations/"+sector.ID), nil)
		if status != http.StatusOK {
			return status, nil
		}

		return status, decodeRow(t, body)
	}
	status, listedAtAnvil := sectorInvitation(anvil)
	if status != http.StatusOK {
		t.Fatalf("the invitation in Anvil's list: status %d, want 200", status)
	}
	if cell[string](t, listedAtAnvil, "email") != "wingman@example.com" || !cell[bool](t, listedAtAnvil, "pending") || cell[string](t, listedAtAnvil, "invitedByUserId") != governorID {
		t.Errorf("the invitation as Anvil's list reads it = %v, want it standing for wingman@example.com, sent by the governor", listedAtAnvil)
	}
	if status, _ := sectorInvitation(bastion); status != http.StatusNotFound {
		t.Errorf("Anvil's invitation in Bastion's list: status %d, want 404", status)
	}
	if status, body := hq.Do(ctx, http.MethodPost, consoleAPI+"/withdraw-crew-invitation", []byte(`{"invitationId":"`+sector.ID+`"}`)); status != http.StatusNoContent {
		t.Fatalf("withdrawing the sector invitation: status %d: %s", status, body)
	}
	if status, withdrawnAtAnvil := sectorInvitation(anvil); status != http.StatusOK || cell[bool](t, withdrawnAtAnvil, "pending") {
		t.Errorf("the withdrawn invitation in Anvil's list: status %d, row %v, want it listed and no longer pending", status, withdrawnAtAnvil)
	}

	// An invitation into every sector, as the dialog sends it when the person ticks
	// "In every sector": it names no sector and keeps the sector role beside the mark
	// for every sector, which is where the acceptance gives it
	// (TestGeneratedIdentityInvitationPlace).
	everywhere := inviteCrew(ctx, t, hq, `{"email":"rover@example.com","roles":["Pilot"],"everyDomain":true}`)
	if !everywhere.Sent {
		t.Errorf("the answer of the invitation into every sector says the message did not go: %+v", everywhere)
	}
	if got := readColumn[spanner.NullString](ctx, t, s.db, "CrewSessionMailLinks", spanner.Key{everywhere.ID}, "TenantId"); got.Valid {
		t.Errorf("the every-sector invitation's tenant = %v, want none: it is into no one sector", got)
	}
	if got := readColumn[[]string](ctx, t, s.db, "CrewSessionMailLinks", spanner.Key{everywhere.ID}, "RoleNames"); !slices.Equal(got, []string{"Pilot"}) {
		t.Errorf("the every-sector invitation's roles = %v, want Pilot", got)
	}
	// The list of mailed links says the place: the governor reads the mark on the row, which
	// is how a page tells this invitation from one into the whole application.
	status, body = hq.Do(ctx, http.MethodGet, consoleAPI+"/crew-session-mail-links/"+everywhere.ID, nil)
	assertStatus(t, status, http.StatusOK, body)
	if roving := decodeRow(t, body); !cell[bool](t, roving, "everyTenant") {
		t.Errorf("the every-sector invitation as the generated resource reads it = %v, want the mark for every sector", roving)
	}

	// A message that cannot be sent: the method still answers, the answer says the
	// message did not go, and the invitation is ended.
	s.mail.Fail(errors.New("relay down"))
	unsent := inviteCrew(ctx, t, hq, `{"email":"lost@example.com","roles":["ClientBrowser"]}`)
	s.mail.Fail(nil)
	if unsent.Sent {
		t.Errorf("the answer of an invitation whose message failed says it went: %+v", unsent)
	}
	if !consumed(unsent.ID) {
		t.Error("the invitation whose message failed still stands, want it ended")
	}

	// A withdrawal: the link is dead, a second one finds nothing, and a link that
	// verifies an address is not an invitation and is left as it is.
	withdrawn := inviteCrew(ctx, t, hq, `{"email":"regret@example.com","roles":["ClientBrowser"]}`)
	_, deadToken := lastMailTo(t, s, "regret@example.com", "invitation")
	withdraw := func(id string) (int, []byte) {
		return hq.Do(ctx, http.MethodPost, consoleAPI+"/withdraw-crew-invitation", []byte(`{"invitationId":"`+id+`"}`))
	}
	if status, body := cadet.Do(ctx, http.MethodPost, consoleAPI+"/withdraw-crew-invitation", []byte(`{"invitationId":"`+withdrawn.ID+`"}`)); status != http.StatusForbidden {
		t.Errorf("the cadet's withdrawal: status %d, want 403: %s", status, body)
	}
	status, body = withdraw(withdrawn.ID)
	assertStatus(t, status, http.StatusNoContent, body)
	if !consumed(withdrawn.ID) {
		t.Error("the withdrawn invitation still stands")
	}
	if consumedAt, withdrawnAt := ended(withdrawn.ID); !withdrawnAt.Valid || !withdrawnAt.Time.Equal(consumedAt.Time) {
		t.Errorf("the withdrawn invitation's WithdrawnAt = %v and ConsumedAt = %v, want one time in both: it was taken back", withdrawnAt, consumedAt)
	}
	other := newBrowser(t, s, consoleAPI)
	if status, body := other.Do(ctx, http.MethodGet, consoleAPI+"/user/session", nil); status != http.StatusOK {
		t.Fatalf("GET session before the dead link: status %d: %s", status, body)
	}
	if status, body := other.Do(ctx, http.MethodPost, consoleAPI+"/user/invitation", jsonBody(t, map[string]string{"token": deadToken})); status != http.StatusNotFound {
		t.Errorf("opening a withdrawn invitation: status %d, want 404: %s", status, body)
	}
	if status, body := withdraw(withdrawn.ID); status != http.StatusNotFound {
		t.Errorf("a second withdrawal: status %d, want 404: %s", status, body)
	}
	verification := impulse.Must(impulse.NewUUID())
	if _, err := s.db.Apply(ctx, []*spanner.Mutation{spanner.InsertMap("CrewSessionMailLinks", map[string]any{
		"Id": verification.String(), "TokenHash": []byte(strings.Repeat("v", 32)), "Kind": "verification", "Email": "governor@example.com",
		"UserId": governorID, "CreatedAt": spanner.CommitTimestamp, "ExpiresAt": time.Now().Add(time.Hour),
	})}); err != nil {
		t.Fatalf("writing a verification link: %v", err)
	}
	if status, body := withdraw(verification.String()); status != http.StatusNotFound {
		t.Errorf("withdrawing a verification link as an invitation: status %d, want 404: %s", status, body)
	}
	if consumed(verification.String()) {
		t.Error("the verification link was consumed by the withdrawal of an invitation")
	}

	// In a transaction of the application's own: an invitation beside a write that
	// fails is never written and never mailed.
	identityClient := s.crew.Identity()
	var result *crewidentity.InviteCrewUserResult
	err := resource.NewSpannerClient(s.db.Client).ExecuteFunc(ctx, func(ctx context.Context, txn resource.ReadWriteTransaction) error {
		var err error
		if result, err = (&crewidentity.InviteCrewUser{Email: "never@example.com", Roles: []string{"ClientBrowser"}}).Execute(ctx, txn, identityClient); err != nil {
			return fmt.Errorf("InviteCrewUser(never@example.com): %w", err)
		}

		return errors.New("the application's own write failed")
	})
	if err == nil {
		t.Fatal("a failing transaction committed")
	}
	if _, err := s.db.Single().ReadRow(ctx, "CrewSessionMailLinks", spanner.Key{result.ID.String()}, []string{"Id"}); spanner.ErrCode(err) != codes.NotFound {
		t.Errorf("the invitation of a transaction that rolled back: err = %v, want not found", err)
	}
	if result.Sent {
		t.Error("the answer of a transaction that rolled back says the message went")
	}
	for _, message := range s.mail.Messages() {
		if message.To == "never@example.com" {
			t.Errorf("a transaction that rolled back mailed its invitation: %q", message.Subject)
		}
	}
	// And one that commits: the answer is read once ExecuteFunc has returned.
	err = resource.NewSpannerClient(s.db.Client).ExecuteFunc(ctx, func(ctx context.Context, txn resource.ReadWriteTransaction) error {
		var err error
		if result, err = (&crewidentity.InviteCrewUser{Email: "aboard@example.com", Roles: []string{"ClientBrowser"}}).Execute(ctx, txn, identityClient); err != nil {
			return fmt.Errorf("InviteCrewUser(aboard@example.com): %w", err)
		}
		if result.Sent {
			t.Error("the answer says the message went before the transaction committed")
		}

		return nil
	})
	if err != nil {
		t.Fatalf("an invitation in a transaction of the application's own: %v", err)
	}
	if !result.Sent {
		t.Error("the answer of a committed invitation does not say the message went")
	}
	if _, token := lastMailTo(t, s, "aboard@example.com", "invitation"); token == "" {
		t.Error("the committed invitation's message carries no token")
	}
}
