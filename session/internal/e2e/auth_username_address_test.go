//go:build !skipAuth

// No account's username is another account's email address, through the real handlers
// on both backends: an administrator who would make such a pair is refused in the
// sentence of the field, everyone else is answered as each place answers for an
// address another account holds, and a sign-in that would make an account named by
// another account's address is refused. The skipAuth build tag swaps the verifiers for
// simulators, so these run against the production ones only.

package e2e

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/httpio"
	"github.com/impulseframework/impulse/session"
)

// The sentences an administrator is told for a pair the store refuses, and the one a
// person is told for an address that belongs to another account.
const (
	usernameHeldAsEmailWords = "Another account already uses this as its email address. Choose another username."
	emailHeldAsUsernameWords = "Another account already has this as its username. Use another address."
	emailInUseWords          = "Another account already uses this email address. Use another address."
)

// TestAuthSeams_UsernameAddress runs the scenarios on each backend.
func TestAuthSeams_UsernameAddress(t *testing.T) {
	t.Parallel()

	t.Run(postgresBackend.name, func(t *testing.T) {
		t.Parallel()
		runUsernameAddressSeams(t, postgresBackend)
	})
	t.Run(spannerBackend.name, func(t *testing.T) {
		t.Parallel()
		runUsernameAddressSeams(t, spannerBackend)
	})
}

func runUsernameAddressSeams[Tx any](t *testing.T, be backend[Tx]) {
	tests := []struct {
		name string
		run  func(ctx context.Context, t *testing.T, be backend[Tx])
	}{
		{
			name: "an administrator who would give an account a username that is another account's address, or an address that is another account's username, is refused 409 in the sentence of the field, and nothing is written",
			run:  seamUsernameAddressAdministrator[Tx],
		},
		{
			name: "a sign-up asked for with an address that is another account's username is answered as sent, and the address is mailed the notice that an account exists for it and no sign-up link",
			run:  seamUsernameAddressSignUp[Tx],
		},
		{
			name: "an address typed at the code step that is another account's username is answered as sent, and the address is mailed the notice that it belongs to another account and no code",
			run:  seamUsernameAddressCodeStep[Tx],
		},
		{
			name: "a sign-in through a provider that does not vouch for its address, which would make an account named by an address another account holds, is refused with identity_rejected and no account is made",
			run:  seamUsernameAddressProvisioning[Tx],
		},
		{
			name: "an address added on the account page that is another account's username is answered as sent, and the address is mailed the notice that it belongs to another account and no link",
			run:  seamUsernameAddressAccountPage[Tx],
		},
		{
			name: "an administrator's request to change a person's address to another account's username answers as any request does, and the address is mailed the notice that it belongs to another account and no link",
			run:  seamUsernameAddressChangeRequested[Tx],
		},
		{
			name: "a sign-up through an invitation mailed to an address that is an account's username is answered 409 that the address is in use, before any code is mailed, and nothing is made",
			run:  seamUsernameAddressInvitedSignUp[Tx],
		},
		{
			name: "the page of an invitation mailed to an address that is an account's username is told that an account exists for it, and whether that account has a password",
			run:  seamUsernameAddressInvitationPage[Tx],
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tt.run(t.Context(), t, be)
		})
	}
}

// assertRefusedSaying fails unless err is a Conflict that says want.
func assertRefusedSaying(t *testing.T, what string, err error, want string) {
	t.Helper()

	if !httpio.HasConflict(err) || httpio.Message(err) != want {
		t.Errorf("%s: error = %v, want 409 saying %q", what, err, want)
	}
}

// seamUsernameAddressAdministrator: member holds member@lakeside.edu, unconfirmed, as
// an administrator entered it; dana's account is named dana@lakeside.edu and holds no
// address; sam is a third account.
func seamUsernameAddressAdministrator[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newRulesApp(ctx, t, be, oneOrganization(inviteOnly))
	a.createUserAt(ctx, t, "member", "member@lakeside.edu")
	dana := a.createUser(ctx, t, "dana@lakeside.edu")
	sam := a.createUser(ctx, t, "sam")

	// A username that is member's address, in any case of its ASCII letters.
	_, err := a.api.CreateSessionUser(ctx, &session.CreateUserRequest{Username: "Member@Lakeside.edu"})
	assertRefusedSaying(t, "CreateSessionUser(Member@Lakeside.edu)", err, usernameHeldAsEmailWords)
	if a.db.hasUser(ctx, t, "Member@Lakeside.edu") {
		t.Error("an account exists under Member@Lakeside.edu, want none made")
	}
	err = a.api.ChangeSessionUserUsername(ctx, sam, "member@lakeside.edu")
	assertRefusedSaying(t, "ChangeSessionUserUsername(member@lakeside.edu)", err, usernameHeldAsEmailWords)
	if got := a.db.username(ctx, t, sam); got != "sam" {
		t.Errorf("sam's username after the refused rename = %q, want sam", got)
	}

	// An address that is dana's username, in any case of its ASCII letters.
	address := "DANA@lakeside.edu"
	_, err = a.api.CreateSessionUser(ctx, &session.CreateUserRequest{Username: "lee", Email: &address})
	assertRefusedSaying(t, "CreateSessionUser(lee, DANA@lakeside.edu)", err, emailHeldAsUsernameWords)
	if a.db.hasUser(ctx, t, "lee") {
		t.Error("an account exists under lee, want none made")
	}
	err = a.setEmail(ctx, sam, &address, nil)
	assertRefusedSaying(t, "SetUserEmail(sam, DANA@lakeside.edu)", err, emailHeldAsUsernameWords)
	for name, id := range map[string]impulse.UUID{"sam": sam, "dana": dana} {
		user, err := a.api.User(ctx, id)
		if err != nil {
			t.Fatalf("User(%s) error = %v", name, err)
		}
		if user.Email != nil {
			t.Errorf("%s's address after the refusals = %q, want none", name, *user.Email)
		}
	}
}

// seamUsernameAddressSignUp: the password method is open to sign-up, and dana's
// account is named dana@lakeside.edu and holds no address.
func seamUsernameAddressSignUp[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newSignUpApp(ctx, t, be)
	openMethod(ctx, t, a.store, a.api, "password", "")
	a.createUser(ctx, t, "dana@lakeside.edu")

	b := a.browser(t)
	b.prime(ctx)
	b.expect(ctx, http.StatusOK, http.MethodPost, "/sign-up", map[string]string{"email": "Dana@lakeside.edu"})
	sent := a.mail.Messages()
	if len(sent) != 1 || sent[0].To != "Dana@lakeside.edu" || sent[0].Subject != "You already have a Lakeside account" || strings.Contains(sent[0].Text, "#signUp=") {
		t.Fatalf("mail after the sign-up was asked for = %+v, want the one notice to Dana@lakeside.edu that an account exists for it, and no sign-up link", sent)
	}
}

// seamUsernameAddressCodeStep: pat signs in with a password and is held for the mailed
// code with no address on the account; dana's account is named dana@lakeside.edu and
// holds no address.
func seamUsernameAddressCodeStep[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newPasswordWorkOSApp(ctx, t, be, newFakeWorkOS(t))
	a.createUser(ctx, t, "dana@lakeside.edu")
	a.seed(ctx, t, "pat")
	a.hooks.set(func(h *hooks[Tx]) { h.policy = requireEmailCode })

	b := a.browser(t)
	b.prime(ctx)
	b.expect(ctx, http.StatusOK, http.MethodPost, "/login", map[string]string{"username": "pat", "password": seedPassword})
	b.expect(ctx, http.StatusOK, http.MethodPost, "/pending/email", map[string]string{"email": "DANA@lakeside.edu"})
	sent := a.mail.Messages()
	if len(sent) != 1 || sent[0].To != "DANA@lakeside.edu" || !strings.HasPrefix(sent[0].Subject, "Your email address and ") || codePattern.MatchString(sent[0].Subject) {
		t.Fatalf("mail after the address was typed = %+v, want the one notice to DANA@lakeside.edu that the address is another account's, and no code", sent)
	}
	if status, body := b.do(ctx, http.MethodPost, "/pending/code/verify", map[string]any{"code": "123456"}); status != http.StatusUnauthorized || !strings.Contains(string(body), `"code":"code_expired"`) {
		t.Errorf("a code entered after the address was typed = %d %s, want 401 code_expired: no code was sent", status, body)
	}
}

// seamUsernameAddressProvisioning: member holds member@lakeside.edu, unconfirmed, as an
// administrator entered it. The tenant's Entra directory, open to sign-up, names a
// person by that address: Entra does not vouch for an address, and no account is
// under the name.
func seamUsernameAddressProvisioning[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newRulesApp(ctx, t, be, oneOrganization(openSignUp))
	member := a.createUserAt(ctx, t, "member", "member@lakeside.edu")

	b := a.browser(t)
	b.prime(ctx)
	assertRedirect(t, a.entraRoundTrip(ctx, b, azureClaims(azureTenant, "oid-member", "member@lakeside.edu")), "/login", url.Values{"code": {"identity_rejected"}})
	a.assertNoRow(ctx, t, b, "member@lakeside.edu")
	if links := a.links(ctx, t, member.String()); len(links) != 0 {
		t.Errorf("identity links of member's account after the refusal = %d, want none", len(links))
	}
	if sent := a.mail.Messages(); len(sent) != 0 {
		t.Errorf("mail after the refusal = %d messages, want none", len(sent))
	}
}

// seamUsernameAddressAccountPage: pat signs in with a password and holds
// pat@lakeside.edu, confirmed; dana's account is named dana@lakeside.edu and holds no
// address. Pat adds Dana's name as an address on the account page.
func seamUsernameAddressAccountPage[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newResetApp(ctx, t, be)
	pat := a.seedConfirmed(ctx, t, "pat", "pat@lakeside.edu")
	a.createUser(ctx, t, "dana@lakeside.edu")

	b := a.browser(t)
	b.prime(ctx)
	if status, _, body := b.postLogin(ctx, "pat", seedPassword); status != http.StatusOK {
		t.Fatalf("password login = %d %s, want 200", status, body)
	}
	b.expect(ctx, http.StatusOK, http.MethodPost, "/email", map[string]string{"email": "DANA@lakeside.edu"})
	sent := a.mailed()
	if len(sent) != 1 || sent[0].To != "DANA@lakeside.edu" || sent[0].Subject != "Your email address and Lakeside" || strings.Contains(sent[0].Text, "#verify=") {
		t.Fatalf("mail after the address was added = %+v, want the one notice to DANA@lakeside.edu that the address belongs to another account, and no link", sent)
	}
	assertAddressKept(ctx, t, a.authApp, pat, "pat@lakeside.edu")
}

// seamUsernameAddressChangeRequested: pat holds pat@lakeside.edu, confirmed; dana's
// account is named dana@lakeside.edu and holds no address. The application asks for
// pat's address to be changed to Dana's name, as an administrator does.
func seamUsernameAddressChangeRequested[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newResetApp(ctx, t, be)
	pat := a.seedConfirmed(ctx, t, "pat", "pat@lakeside.edu")
	a.createUser(ctx, t, "dana@lakeside.edu")

	if err := a.api.RequestAddressChange(ctx, pat, "Dana@lakeside.edu", session.AskedByApplication()); err != nil {
		t.Fatalf("RequestAddressChange(Dana@lakeside.edu) error = %v, want it answered as any request is", err)
	}
	sent := a.mailed()
	if len(sent) != 1 || sent[0].To != "Dana@lakeside.edu" || sent[0].Subject != "Your email address and Lakeside" || strings.Contains(sent[0].Text, "#address=") {
		t.Fatalf("mail after the change was asked for = %+v, want the one notice to Dana@lakeside.edu that the address belongs to another account, and no link", sent)
	}
	assertAddressKept(ctx, t, a.authApp, pat, "pat@lakeside.edu")
}

// assertAddressKept fails unless the account id holds address, confirmed, as it did.
func assertAddressKept[Tx any](ctx context.Context, t *testing.T, a *authApp[Tx], id impulse.UUID, address string) {
	t.Helper()

	user, err := a.api.User(ctx, id)
	if err != nil {
		t.Fatalf("User() error = %v", err)
	}
	if user.Email == nil || *user.Email != address || !user.EmailVerified() {
		t.Errorf("the account's address = %v (confirmed %v), want %s confirmed, as it was", user.Email, user.EmailVerified(), address)
	}
}

// seamUsernameAddressInvitedSignUp: dana's account is named dana@lakeside.edu and holds
// no address, and dana@lakeside.edu is invited. Whoever opens the link chooses a
// username and a password.
func seamUsernameAddressInvitedSignUp[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newTenantInvitationApp(ctx, t, be)
	a.createUser(ctx, t, "dana@lakeside.edu")
	inv, err := a.api.Invite(ctx, &session.InvitationRequest{Email: "dana@lakeside.edu"})
	if err != nil {
		t.Fatalf("Invite() error = %v", err)
	}

	b := a.browser(t)
	b.prime(ctx)
	a.openInvitation(ctx, t, b)
	mailed := len(a.mail.Messages())
	status, body := b.do(ctx, http.MethodPost, "/invitation/sign-up", map[string]string{"username": "dana.l", "password": seedPassword}, b.xsrfToken())
	if status != http.StatusConflict || !strings.Contains(string(body), emailInUseWords) {
		t.Fatalf("the sign-up through the invitation = %d %s, want 409 saying %q", status, body, emailInUseWords)
	}
	if n := len(a.mail.Messages()) - mailed; n != 0 {
		t.Errorf("%d message(s) mailed by the refused sign-up, want none", n)
	}
	a.assertNoRow(ctx, t, b, "dana.l")
	a.assertStanding(ctx, t, "after the refused sign-up", inv)
	if made := a.handed(); len(made) != 0 {
		t.Errorf("the acceptance hook was handed %d invitation(s), want none", len(made))
	}
}

// seamUsernameAddressInvitationPage: dana's account is named dana@lakeside.edu and
// holds no address and no password; lee's is named lee@lakeside.edu, holds no address
// and has a password. Each address is invited, and its link opened.
func seamUsernameAddressInvitationPage[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	a := newTenantInvitationApp(ctx, t, be)
	a.createUser(ctx, t, "dana@lakeside.edu")
	a.seed(ctx, t, "lee@lakeside.edu")

	for _, tt := range []struct {
		invited     string
		hasPassword bool
	}{
		{invited: "dana@lakeside.edu", hasPassword: false},
		{invited: "lee@lakeside.edu", hasPassword: true},
	} {
		if _, err := a.api.Invite(ctx, &session.InvitationRequest{Email: tt.invited}); err != nil {
			t.Fatalf("Invite(%s) error = %v", tt.invited, err)
		}
		b := a.browser(t)
		b.prime(ctx)
		opened := a.openInvitation(ctx, t, b)
		if opened["accountExists"] != true || opened["hasPassword"] != tt.hasPassword {
			t.Errorf("the page of the invitation to %s = accountExists %v, hasPassword %v; want true, %v: the address is that account's username", tt.invited, opened["accountExists"], opened["hasPassword"], tt.hasPassword)
		}
	}
}
