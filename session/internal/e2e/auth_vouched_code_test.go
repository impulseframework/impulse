//go:build !skipAuth

// The sign-in code of a first sign-in through Google, through the real sign-in flow on
// both backends: where the account holds no address and the browser carries no
// invitation, the code goes to the address Google vouched for in that sign-in, and
// nobody is asked for one. That code is the account's own in every count: nothing
// anybody types or enters for the address at a step of their own holds it up. Where
// that address cannot take the code, because another account holds it, the step asks
// for an address, as it does for a person whose method vouches for none. An invitation
// that stands for the address takes nothing from it: the person has an account, so the
// invitation waits for its link, and the code accepts nothing. The skipAuth build tag
// swaps the verifiers for simulators, so these run against the production ones only.

package e2e

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/auditlog"
	"github.com/impulseframework/impulse/session"
	"github.com/impulseframework/impulse/session/azure"
	"github.com/impulseframework/impulse/session/google"
)

// vouchedAddress is the address Google vouches for in these scenarios: a Workspace
// account's (the token carries hd), whose address Google is the authority for.
const vouchedAddress = "dana@example.com"

// TestAuthSeams_VouchedAddressCode runs the scenarios of the code that goes to the
// address Google vouched for, on each backend.
func TestAuthSeams_VouchedAddressCode(t *testing.T) {
	t.Parallel()

	t.Run(postgresBackend.name, func(t *testing.T) {
		t.Parallel()
		runVouchedAddressSeams(t, postgresBackend)
	})
	t.Run(spannerBackend.name, func(t *testing.T) {
		t.Parallel()
		runVouchedAddressSeams(t, spannerBackend)
	})
}

func runVouchedAddressSeams[Tx any](t *testing.T, be backend[Tx]) {
	tests := []struct {
		name string
		run  func(ctx context.Context, t *testing.T, be backend[Tx])
	}{
		{
			name: "a new person's first Google sign-in, held for the code, is sent the code at the address Google vouched for: no address is asked for, the code starts the session, and the account holds the address, confirmed, with its row in the audit log",
			run:  seamVouchedAddressTakesTheCode[Tx],
		},
		{
			name: "a first Google sign-in whose code goes to the address Google vouched for takes no address at the step: another one, or the vouched one typed, is refused and nothing is mailed",
			run:  seamVouchedAddressTakesNoOther[Tx],
		},
		{
			name: "an address Google vouched for that another account holds takes no code: the step asks for an address, and the vouched address typed there is told it is another account's, with no code",
			run:  seamVouchedAddressHeldElsewhere[Tx],
		},
		{
			name: "while a first Google sign-in waits for the code at the address Google vouched for, an administrator who would give that address to another account is refused, and the code completes the sign-in with the address confirmed",
			run:  seamVouchedAddressNotGivenAway[Tx],
		},
		{
			name: "an invitation mailed to the address Google vouched for while the first sign-in waits for the code takes nothing from it: the code goes to that address and completes the sign-in, the account holds the address confirmed, and the invitation stands until its link is opened",
			run:  seamVouchedAddressInvited[Tx],
		},
		{
			name: "the code mailed to the address Google vouched for is the account's own: a wrong code takes its place in the account's count of wrong codes and none in the count kept for an address somebody typed, and the right code starts the account's count again",
			run:  seamVouchedCodeCountsUnderTheAccount[Tx],
		},
		{
			name: "an address for which another person, at a step of their own, had every code mailed and entered every wrong code a typed address takes, still takes the code Google vouched for: the code is mailed, and the right one signs the Google person in with the address confirmed",
			run:  seamVouchedCodeAfterTheTypedAddressIsSpent[Tx],
		},
		{
			name: "a Google sign-in through a link the account already has, held for the code, whose vouched address has become another account's username, is mailed no code and is asked for an address",
			run:  seamVouchedAddressNamesAnother[Tx],
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tt.run(t.Context(), t, be)
		})
	}
}

// newVouchedApp is an application open to sign-up through any Google account, whose
// policy asks everyone for the mailed code, as a new application's does before its
// sign-in settings are written.
func newVouchedApp[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) *rulesApp[Tx] {
	t.Helper()

	a := newRulesApp(ctx, t, be, &rulesShape{
		tenants: azure.Tenant(azureTenant), entraAccounts: inviteOnly,
		workspaces: google.AnyGoogleAccount(), googleAccounts: openSignUp,
	})
	a.hooks.set(func(h *hooks[Tx]) { h.policy = requireEmailCodeTx })

	return a
}

// heldDana signs Dana in through Google for the first time, in a browser of her own:
// Google vouches for her address, her account is made and linked with no address, and
// the sign-in waits for the code. It returns the browser.
func (a *rulesApp[Tx]) heldDana(ctx context.Context, t *testing.T) *browser {
	t.Helper()

	b := a.browser(t)
	b.prime(ctx)
	assertRedirect(t, a.googleSignIn(ctx, b, googleClaimsAt("example.com", "g-sub-dana", vouchedAddress)), "/login", url.Values{"pending": {"mfa"}, "returnUrl": {"/home"}})
	b.expect(ctx, http.StatusUnauthorized, http.MethodGet, "/whoami", nil)

	return b
}

// assertStepAsksForAddress fails unless the wait in b asks for an address, with no code
// standing, and no code is sent where none is given: what the step answers for a
// person whose method vouches for no address.
func (a *rulesApp[Tx]) assertStepAsksForAddress(ctx context.Context, t *testing.T, b *browser) {
	t.Helper()

	if status := b.pendingStatus(ctx); status.EmailCode == nil || !status.EmailCode.EnrollEmail || status.EmailCode.CodeEmail != "" || status.EmailCode.CodeSent {
		t.Fatalf("pending status = %+v, want the step asking for an address and no code standing", status.EmailCode)
	}
	before := len(a.mail.Messages())
	if status, body := b.do(ctx, http.MethodPost, "/pending/code/send", nil); status != http.StatusConflict {
		t.Errorf("a code asked for with no address given = %d %s, want 409", status, body)
	}
	if sent := a.mail.Messages(); len(sent) != before {
		t.Errorf("mail after a code was asked for with no address given = %d new message(s), want none", len(sent)-before)
	}
}

// addressRows are the rows of the audit log that record an account's address set.
func addressRows(rows []auditRow) []auditRow {
	var kept []auditRow
	for _, r := range rows {
		if r.Act == string(auditlog.ActAddressChanged) {
			kept = append(kept, r)
		}
	}

	return kept
}

// seamVouchedAddressTakesTheCode is the scenario "a new person's first Google sign-in,
// held for the code, is sent the code at the address Google vouched for".
func seamVouchedAddressTakesTheCode[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newVouchedApp(ctx, t, be)
	b := a.heldDana(ctx, t)

	// The step names the vouched address, masked, and asks for none; nothing is
	// mailed before the code is asked for, as the login page asks for it at once.
	if status := b.pendingStatus(ctx); status.EmailCode == nil || status.EmailCode.EnrollEmail || status.EmailCode.CodeSent || status.EmailCode.CodeEmail != "d•••@example.com" {
		t.Fatalf("pending status = %+v, want the code going to d•••@example.com and no address asked for", status.EmailCode)
	}
	if sent := a.mail.Messages(); len(sent) != 0 {
		t.Fatalf("mail before the code was asked for = %d messages, want none", len(sent))
	}

	// The code goes to the vouched address, in the sign-in code's own message.
	b.expect(ctx, http.StatusOK, http.MethodPost, "/pending/code/send", nil)
	if sent := a.mail.Messages(); len(sent) != 1 {
		t.Fatalf("mail after the code was asked for = %d messages, want the one code message", len(sent))
	}
	code := a.lastCode(t, vouchedAddress)
	if status := b.pendingStatus(ctx); status.EmailCode == nil || !status.EmailCode.CodeSent || status.EmailCode.EnrollEmail || status.EmailCode.CodeEmail != "d•••@example.com" {
		t.Errorf("pending status once the code was sent = %+v, want the code standing at d•••@example.com", status.EmailCode)
	}

	// The code starts the session, and the account holds the address, confirmed by
	// the code, written with its row in the audit log by the person through the
	// sign-in.
	if body := b.expect(ctx, http.StatusOK, http.MethodPost, "/pending/code/verify", map[string]any{"code": code}); !strings.Contains(string(body), `"mfaIsRequired":false`) {
		t.Fatalf("code verification = %s, want the sign-in completed", body)
	}
	v := signedInAs(ctx, t, b, vouchedAddress)
	if email, verified := b.authenticatedEmail(ctx); email != vouchedAddress || !verified {
		t.Errorf("the account's address = %q (confirmed %v), want %s confirmed by the code", email, verified, vouchedAddress)
	}
	want := []auditRow{{
		Act: string(auditlog.ActAddressChanged), SubjectID: v.UserID, SubjectName: vouchedAddress,
		ActorUserID: v.UserID, Process: auditlog.ProcessSignIn, NewValue: vouchedAddress,
	}}
	if diff := cmp.Diff(want, addressRows(a.db.auditRows(ctx, t))); diff != "" {
		t.Errorf("the audit log's address rows (-want +got):\n%s", diff)
	}
}

// seamVouchedAddressTakesNoOther is the scenario "a first Google sign-in whose code
// goes to the address Google vouched for takes no address at the step".
func seamVouchedAddressTakesNoOther[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newVouchedApp(ctx, t, be)
	b := a.heldDana(ctx, t)

	for _, typed := range []string{"someone@elsewhere.example", vouchedAddress} {
		if status, body := b.do(ctx, http.MethodPost, "/pending/email", map[string]string{"email": typed}); status != http.StatusConflict || !strings.Contains(string(body), "the sign-in vouched for") {
			t.Errorf("an address given at the step (%s) = %d %s, want 409: the code goes to the address the sign-in vouched for", typed, status, body)
		}
	}
	if sent := a.mail.Messages(); len(sent) != 0 {
		t.Errorf("mail after the addresses were given = %d messages, want none", len(sent))
	}
	if _, err := a.api.UserByEmail(ctx, "someone@elsewhere.example"); err == nil {
		t.Errorf("UserByEmail(someone@elsewhere.example) found an account, want none: the address given is written nowhere")
	}
	if status := b.pendingStatus(ctx); status.EmailCode == nil || status.EmailCode.EnrollEmail || status.EmailCode.CodeSent || status.EmailCode.CodeEmail != "d•••@example.com" {
		t.Errorf("pending status after the addresses were refused = %+v, want the code still going to d•••@example.com", status.EmailCode)
	}
}

// seamVouchedAddressHeldElsewhere is the scenario "an address Google vouched for that
// another account holds takes no code". Another account holds the address while Dana's
// first sign-in waits: the account made in that sign-in holds no address, and the
// vouched one is another account's. The account made is named by the address, so the
// store refuses to give it to another account (seamVouchedAddressNotGivenAway): the
// pair is a row stored before that rule, the address written straight to the table.
func seamVouchedAddressHeldElsewhere[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newVouchedApp(ctx, t, be)
	b := a.heldDana(ctx, t)
	a.db.writeAddress(ctx, t, a.createUser(ctx, t, "dana"), vouchedAddress, false)

	a.assertStepAsksForAddress(ctx, t, b)
	before := len(a.mail.Messages())
	b.expect(ctx, http.StatusOK, http.MethodPost, "/pending/email", map[string]string{"email": vouchedAddress})
	sent := a.mail.Messages()[before:]
	if len(sent) != 1 || sent[0].To != vouchedAddress || !strings.HasPrefix(sent[0].Subject, "Your email address and ") || !strings.Contains(sent[0].Text, "already belongs to a") || codePattern.MatchString(sent[0].Subject) {
		t.Fatalf("mail after the vouched address was typed = %+v, want the one notice to %s that the address is another account's, and no code", sent, vouchedAddress)
	}
}

// seamVouchedAddressNotGivenAway is the scenario "while a first Google sign-in waits for
// the code at the address Google vouched for, giving that address to another account is
// refused". The account Dana's sign-in made is named by the address, so the address is
// hers, and an administrator who would give it to another account, at its creation or
// after it, is refused. The code then goes to the address and completes the sign-in.
func seamVouchedAddressNotGivenAway[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newVouchedApp(ctx, t, be)
	b := a.heldDana(ctx, t)

	address := vouchedAddress
	_, err := a.api.CreateSessionUser(ctx, &session.CreateUserRequest{Username: "dana", Email: &address})
	assertRefusedSaying(t, "CreateSessionUser(dana, "+vouchedAddress+")", err, emailHeldAsUsernameWords)
	lee := a.createUser(ctx, t, "lee")
	err = a.setEmail(ctx, lee, &address, nil)
	assertRefusedSaying(t, "SetUserEmail(lee, "+vouchedAddress+")", err, emailHeldAsUsernameWords)

	if status := b.pendingStatus(ctx); status.EmailCode == nil || status.EmailCode.EnrollEmail || status.EmailCode.CodeEmail != "d•••@example.com" {
		t.Fatalf("pending status after the refusals = %+v, want the code going to d•••@example.com and no address asked for", status.EmailCode)
	}
	b.expect(ctx, http.StatusOK, http.MethodPost, "/pending/code/send", nil)
	code := a.lastCode(t, vouchedAddress)
	if body := b.expect(ctx, http.StatusOK, http.MethodPost, "/pending/code/verify", map[string]any{"code": code}); !strings.Contains(string(body), `"mfaIsRequired":false`) {
		t.Fatalf("code verification = %s, want the sign-in completed", body)
	}
	signedInAs(ctx, t, b, vouchedAddress)
	if email, verified := b.authenticatedEmail(ctx); email != vouchedAddress || !verified {
		t.Errorf("the account's address = %q (confirmed %v), want %s confirmed by the code", email, verified, vouchedAddress)
	}
}

// seamVouchedAddressInvited is the scenario "an invitation mailed to the address Google
// vouched for while the first sign-in waits for the code takes nothing from it". Dana's
// first sign-in made her account, and waits for the code, when she is invited: she has
// an account, so the invitation waits for its link, and the code is hers all the same.
// Entering it puts the address on her account, confirmed, and accepts nothing. Once
// she opens the link, her account holds the invited address, and accepts it.
func seamVouchedAddressInvited[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newVouchedApp(ctx, t, be)
	b := a.heldDana(ctx, t)
	inv, err := a.api.Invite(ctx, &session.InvitationRequest{Email: vouchedAddress})
	if err != nil {
		t.Fatalf("Invite() error = %v", err)
	}
	token := lastInvitationToken(t, a.mail)

	if status := b.pendingStatus(ctx); status.EmailCode == nil || status.EmailCode.EnrollEmail || status.EmailCode.CodeSent || status.EmailCode.CodeEmail != "d•••@example.com" {
		t.Fatalf("pending status with the invitation standing = %+v, want the code going to d•••@example.com and no address asked for", status.EmailCode)
	}
	b.expect(ctx, http.StatusOK, http.MethodPost, "/pending/code/send", nil)
	code := a.lastCode(t, vouchedAddress)
	if body := b.expect(ctx, http.StatusOK, http.MethodPost, "/pending/code/verify", map[string]any{"code": code}); !strings.Contains(string(body), `"mfaIsRequired":false`) {
		t.Fatalf("code verification = %s, want the sign-in completed", body)
	}
	signedInAs(ctx, t, b, vouchedAddress)
	if email, verified := b.authenticatedEmail(ctx); email != vouchedAddress || !verified {
		t.Errorf("the account's address = %q (confirmed %v), want %s confirmed by the code", email, verified, vouchedAddress)
	}
	if standing := a.standingInvitations(ctx, t); len(standing) != 1 || standing[0].ID != inv.ID {
		t.Errorf("standing invitations after the code = %v, want the invitation still standing: the code accepts nothing", standing)
	}

	// The link opened: the account holds the invited address, so the invitation is
	// accepted by hand.
	b.expect(ctx, http.StatusOK, http.MethodPost, "/invitation", map[string]string{"token": token}, b.xsrfToken())
	b.expect(ctx, http.StatusOK, http.MethodPost, "/invitation/accept", nil, b.xsrfToken())
	if standing := a.standingInvitations(ctx, t); len(standing) != 0 {
		t.Errorf("standing invitations after the acceptance by hand = %v, want none", standing)
	}
}

// seamVouchedCodeCountsUnderTheAccount is the scenario "the code mailed to the address
// Google vouched for is the account's own".
func seamVouchedCodeCountsUnderTheAccount[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newVouchedApp(ctx, t, be)
	b := a.heldDana(ctx, t)
	dana, err := a.api.UserByUsername(ctx, vouchedAddress)
	if err != nil {
		t.Fatalf("UserByUsername(%s) error = %v, want the account Dana's first sign-in made", vouchedAddress, err)
	}

	b.expect(ctx, http.StatusOK, http.MethodPost, "/pending/code/send", nil)
	code := a.lastCode(t, vouchedAddress)
	enterWrongCode(ctx, t, b, wrongCode(code), "invalid_code", "a wrong code for the address Google vouched for")
	if own, typed := a.ownCodeGuesses(ctx, t, dana.ID), a.typedAddressGuesses(ctx, t, vouchedAddress); own != 1 || typed != 0 {
		t.Errorf("after one wrong code, the account's count = %d and the typed address's = %d, want 1 and 0: nobody typed the address", own, typed)
	}

	b.expect(ctx, http.StatusOK, http.MethodPost, "/pending/code/verify", map[string]any{"code": code})
	signedInAs(ctx, t, b, vouchedAddress)
	if own := a.ownCodeGuesses(ctx, t, dana.ID); own != 0 {
		t.Errorf("the account's count after its right code = %d, want none", own)
	}
}

// seamVouchedCodeAfterTheTypedAddressIsSpent is the scenario "an address for which
// another person, at a step of their own, had every code mailed and entered every wrong
// code a typed address takes, still takes the code Google vouched for". Eve signs in
// through a Google account whose address Google does not vouch for (it is neither
// Gmail's nor a Workspace account's), so her step asks for an address, and she types
// Dana's. Five codes are mailed there, which is all the mail a typed address is sent
// within fifteen minutes, and she enters five wrong codes at each: the twenty-five a
// typed address takes. Neither count is the vouched code's.
func seamVouchedCodeAfterTheTypedAddressIsSpent[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newVouchedApp(ctx, t, be)
	eve := a.browser(t)
	eve.prime(ctx)
	outside := map[string]any{"sub": "g-sub-eve", "email": "eve@outside.example", "email_verified": true}
	assertRedirect(t, a.googleSignIn(ctx, eve, outside), "/login", url.Values{"pending": {"mfa"}, "returnUrl": {"/home"}})
	for sent := 1; sent <= 5; sent++ {
		wrong := wrongCode(a.typeAddress(ctx, t, eve, vouchedAddress))
		for guess := 1; guess <= 5; guess++ {
			want := "invalid_code"
			switch {
			case sent == 5 && guess == 5:
				want = "address_spent"
			case guess == 5:
				want = "code_expired"
			}
			enterWrongCode(ctx, t, eve, wrong, want, fmt.Sprintf("Eve's wrong guess #%d at code #%d", guess, sent))
		}
	}
	if got := a.typedAddressGuesses(ctx, t, vouchedAddress); got != 25 {
		t.Fatalf("the typed address's count = %d, want 25: the address takes no more typed codes", got)
	}

	// Dana's first sign-in: the code is mailed to the address Google vouched for, and
	// the right code signs her in.
	b := a.heldDana(ctx, t)
	before := len(a.mail.Messages())
	b.expect(ctx, http.StatusOK, http.MethodPost, "/pending/code/send", nil)
	if sent := len(a.mail.Messages()) - before; sent != 1 {
		t.Fatalf("mail after Dana asked for the code = %d message(s), want the one code message", sent)
	}
	code := a.lastCode(t, vouchedAddress)
	if status, body := b.do(ctx, http.MethodPost, "/pending/code/verify", map[string]any{"code": code}); status != http.StatusOK {
		t.Fatalf("the right code of the address Google vouched for = %d %s, want 200: what another person typed and entered for the address is no part of its count", status, body)
	}
	signedInAs(ctx, t, b, vouchedAddress)
	if email, verified := b.authenticatedEmail(ctx); email != vouchedAddress || !verified {
		t.Errorf("the account's address = %q (confirmed %v), want %s confirmed by the code", email, verified, vouchedAddress)
	}
	if got := a.typedAddressGuesses(ctx, t, vouchedAddress); got != 25 {
		t.Errorf("the typed address's count after Dana's right code = %d, want 25: her right code leaves the count of the address others typed as it is", got)
	}
}

// seamVouchedAddressNamesAnother is the scenario "a Google sign-in through a link the
// account already has, held for the code, whose vouched address has become another
// account's username". Dana's first sign-in makes her account, linked, and confirms the
// address by its code. Her account is then renamed dana and the address is taken off it
// through the store, and an administrator creates another account under the address,
// which nobody holds now. Her next Google sign-in reaches her own account through its
// link, holding no address, while the address Google vouches for is the other
// account's username: the store gives it to no other account, so the step asks for an
// address and no code is mailed.
func seamVouchedAddressNamesAnother[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newVouchedApp(ctx, t, be)
	first := a.heldDana(ctx, t)
	first.expect(ctx, http.StatusOK, http.MethodPost, "/pending/code/send", nil)
	first.expect(ctx, http.StatusOK, http.MethodPost, "/pending/code/verify", map[string]any{"code": a.lastCode(t, vouchedAddress)})
	signedInAs(ctx, t, first, vouchedAddress)
	dana, err := a.api.UserByUsername(ctx, vouchedAddress)
	if err != nil {
		t.Fatalf("UserByUsername(%s) error = %v, want the account Dana's first sign-in made", vouchedAddress, err)
	}
	if err := a.api.ChangeSessionUserUsername(ctx, dana.ID, "dana"); err != nil {
		t.Fatalf("ChangeSessionUserUsername(dana) error = %v", err)
	}
	if err := a.setEmail(ctx, dana.ID, nil, nil); err != nil {
		t.Fatalf("SetUserEmail(dana, none) error = %v", err)
	}
	other := a.createUser(ctx, t, vouchedAddress)

	b := a.browser(t)
	b.prime(ctx)
	before := len(a.mail.Messages())
	assertRedirect(t, a.googleSignIn(ctx, b, googleClaimsAt("example.com", "g-sub-dana", vouchedAddress)), "/login", url.Values{"pending": {"mfa"}, "returnUrl": {"/home"}})
	a.assertStepAsksForAddress(ctx, t, b)
	if sent := len(a.mail.Messages()) - before; sent != 0 {
		t.Errorf("mail after Dana's next sign-in = %d message(s), want none", sent)
	}
	for name, id := range map[string]impulse.UUID{"Dana's": dana.ID, "the other account's": other} {
		user, err := a.api.User(ctx, id)
		if err != nil {
			t.Fatalf("User(%s) error = %v", name, err)
		}
		if user.Email != nil {
			t.Errorf("%s address after Dana's next sign-in = %q, want none: the address is the other account's username", name, *user.Email)
		}
	}
}
