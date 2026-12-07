package sessiontest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"testing"

	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/session/sessioninfo"
)

// The steps of signing in to the served application, as its login page takes them: the
// first request, the password or the directory, and the second factor the auth's sign-in
// setting requires, which the sign-in code the auth mails to the person's address
// completes and a browser the person asked to be remembered stands in for.

// Session is the session route's answer as the tests read it: who is signed in, whether
// they must change their password before anything else is served, and the address they
// hold, with whether they have proven it.
type Session struct {
	Authenticated          bool   `json:"authenticated"`
	Username               string `json:"username"`
	PasswordChangeRequired bool   `json:"passwordChangeRequired"`
	Email                  string `json:"email"`
	EmailVerified          bool   `json:"emailVerified"`
}

// Pending is the pending route's answer as the login page reads it: why the sign-in
// waits, and for the second factor, the state of the sign-in code.
type Pending struct {
	Reason    string   `json:"reason"`
	Email     string   `json:"email"`
	Factors   []string `json:"factors"`
	EmailCode *struct {
		CodeEmail   string `json:"codeEmail"`
		EnrollEmail bool   `json:"enrollEmail"`
		CodeSent    bool   `json:"codeSent"`
	} `json:"emailCode"`
}

// codeSubject finds the sign-in code in a code message's subject ("Your <application>
// sign-in code is 483 920").
var codeSubject = regexp.MustCompile(`\b(\d{3}) (\d{3})\b`)

// HeldForFactor reads a password login's answer: whether the sign-in waits for the second
// factor (mfaIsRequired).
func HeldForFactor(t *testing.T, body []byte) bool {
	t.Helper()

	var answer struct {
		MFAIsRequired bool `json:"mfaIsRequired"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		t.Fatalf("decoding the login's answer: %v: %s", err, body)
	}

	return answer.MFAIsRequired
}

// Prime starts the browser's XSRF handshake, as the login page does when it loads: the
// first request of every sign-in.
func (b *Browser) Prime(ctx context.Context) {
	b.t.Helper()

	if status, body := b.Do(ctx, http.MethodGet, b.outlet.API+"/user/session", nil); status != http.StatusOK {
		b.t.Fatalf("GET %s/user/session: status %d: %s", b.outlet.API, status, body)
	}
}

// Session reads the session route as this browser.
func (b *Browser) Session(ctx context.Context) *Session {
	b.t.Helper()

	status, body := b.Do(ctx, http.MethodGet, b.outlet.API+"/user/session", nil)
	if status != http.StatusOK {
		b.t.Fatalf("GET %s/user/session: status %d: %s", b.outlet.API, status, body)
	}
	sess := &Session{}
	if err := json.Unmarshal(body, sess); err != nil {
		b.t.Fatalf("decoding the session: %v: %s", err, body)
	}

	return sess
}

// Logout ends this browser's session.
func (b *Browser) Logout(ctx context.Context) {
	b.t.Helper()

	if status, body := b.Do(ctx, http.MethodDelete, b.outlet.API+"/user/session", nil); status != http.StatusOK {
		b.t.Fatalf("DELETE %s/user/session: status %d: %s", b.outlet.API, status, body)
	}
}

// PasswordLogin posts the credentials to the outlet's login route and answers its answer.
func (b *Browser) PasswordLogin(ctx context.Context, user, password string) (status int, body []byte) {
	b.t.Helper()

	credentials, err := json.Marshal(map[string]string{"username": user, "password": password})
	if err != nil {
		b.t.Fatal(err)
	}

	return b.Do(ctx, http.MethodPost, b.outlet.API+"/user/password/login", credentials)
}

// Pending reads the sign-in this browser waits on.
func (b *Browser) Pending(ctx context.Context) *Pending {
	b.t.Helper()

	status, body := b.Do(ctx, http.MethodGet, b.outlet.API+"/user/pending", nil)
	if status != http.StatusOK {
		b.t.Fatalf("GET %s/user/pending: status %d: %s", b.outlet.API, status, body)
	}
	pending := &Pending{}
	if err := json.Unmarshal(body, pending); err != nil {
		b.t.Fatalf("decoding the pending sign-in: %v: %s", err, body)
	}

	return pending
}

// SentCode asks for the sign-in code, giving address first where enroll says the person
// holds none, and answers the code of the message the auth sent: the first new message
// whose subject carries one. It holds the outlet's codes while it reads, so the message
// is this sign-in's.
func (b *Browser) SentCode(ctx context.Context, enroll bool, address string) string {
	b.t.Helper()

	b.outlet.Codes.mu.Lock()
	defer b.outlet.Codes.mu.Unlock()

	return b.sentCodeLocked(ctx, enroll, address)
}

// sentCodeLocked is SentCode for a caller holding the outlet's codes.
func (b *Browser) sentCodeLocked(ctx context.Context, enroll bool, address string) string {
	b.t.Helper()

	sent := b.outlet.Codes.sent
	before := len(sent.Messages())
	if enroll {
		give, err := json.Marshal(map[string]string{"email": address})
		if err != nil {
			b.t.Fatal(err)
		}
		if status, body := b.Do(ctx, http.MethodPost, b.outlet.API+"/user/pending/email", give); status != http.StatusOK {
			b.t.Fatalf("giving %s for the sign-in code: status %d: %s", address, status, body)
		}
	} else if status, body := b.Do(ctx, http.MethodPost, b.outlet.API+"/user/pending/code", nil); status != http.StatusOK {
		b.t.Fatalf("asking for the sign-in code: status %d: %s", status, body)
	}
	for _, m := range sent.Messages()[before:] {
		if match := codeSubject.FindStringSubmatch(m.Subject); match != nil {
			return match[1] + match[2]
		}
	}
	b.t.Fatalf("no sign-in code was mailed after the request (%d messages before)", before)

	return ""
}

// VerifyCode enters a sign-in code for the waiting sign-in, asking for the browser to be
// remembered when remember is set, and answers the route's answer.
func (b *Browser) VerifyCode(ctx context.Context, code string, remember bool) (status int, body []byte) {
	b.t.Helper()

	verify, err := json.Marshal(map[string]any{"code": code, "rememberDevice": remember})
	if err != nil {
		b.t.Fatal(err)
	}

	return b.Do(ctx, http.MethodPost, b.outlet.API+"/user/pending/code/verify", verify)
}

// EnterCode completes the second factor this browser's sign-in waits for the way the login
// page does, and answers the verification's answer: it fails unless the sign-in waits for
// the second factor with the code offered, asks for the code (giving the outlet's address
// for user where the person holds none), reads it from the mail the auth sent and enters
// it, asking for the browser to be remembered when remember is set.
func (b *Browser) EnterCode(ctx context.Context, user string, remember bool) (status int, body []byte) {
	b.t.Helper()

	b.outlet.Codes.mu.Lock()
	defer b.outlet.Codes.mu.Unlock()

	return b.enterCodeLocked(ctx, user, remember)
}

// enterCodeLocked is EnterCode for a caller holding the outlet's codes.
func (b *Browser) enterCodeLocked(ctx context.Context, user string, remember bool) (status int, body []byte) {
	b.t.Helper()

	pending := b.Pending(ctx)
	if pending.Reason != string(sessioninfo.PendingMFA) || pending.EmailCode == nil {
		b.t.Fatalf("the sign-in of %s waits for %+v, want the second factor with the sign-in code offered", user, pending)
	}
	code := b.sentCodeLocked(ctx, pending.EmailCode.EnrollEmail, b.outlet.address(user))

	return b.VerifyCode(ctx, code, remember)
}

// SecondFactor completes the second factor this browser's sign-in waits for (EnterCode),
// failing the test unless the code is taken.
func (b *Browser) SecondFactor(ctx context.Context, user string, remember bool) {
	b.t.Helper()

	if status, body := b.EnterCode(ctx, user, remember); status != http.StatusOK {
		b.t.Fatalf("verifying the sign-in code of %s: status %d: %s", user, status, body)
	}
}

// secondFactorLocked is SecondFactor for a caller holding the outlet's codes.
func (b *Browser) secondFactorLocked(ctx context.Context, user string, remember bool) {
	b.t.Helper()

	if status, body := b.enterCodeLocked(ctx, user, remember); status != http.StatusOK {
		b.t.Fatalf("verifying the sign-in code of %s: status %d: %s", user, status, body)
	}
}

// TrustedDevice is the outlet's trusted-device cookie this browser's jar holds, or nil
// when the person never asked for the browser to be remembered.
func (b *Browser) TrustedDevice() *http.Cookie {
	b.t.Helper()

	site, err := url.Parse(b.outlet.BaseURL + b.outlet.API + "/user/session")
	if err != nil {
		b.t.Fatal(err)
	}
	name := b.outlet.trustedDeviceCookie()
	for _, cookie := range b.client.Jar.Cookies(site) {
		if cookie.Name == name {
			return cookie
		}
	}

	return nil
}

// Remember puts a remembered browser's trusted-device cookie, as its jar holds it, into
// this browser's jar: the person signs in again from the browser they asked to be
// remembered.
func (b *Browser) Remember(cookie *http.Cookie) {
	b.t.Helper()

	site, err := url.Parse(b.outlet.BaseURL)
	if err != nil {
		b.t.Fatal(err)
	}
	b.client.Jar.SetCookies(site, []*http.Cookie{cookie})
}

// SignInWithPassword signs a login in the way a person does, failing the test on refusal:
// the first request, the password, then the second factor where the sign-in waits for it.
// The login's first sign-in on the outlet gives an address for the code where the person
// holds none, enters the code read from the mail the auth sent and asks for the browser
// to be remembered; every later sign-in of theirs carries that browser's token, so it is
// the remembered browser and is not asked. It holds the outlet's codes throughout, and a
// login is mailed a code once (an address is sent five codes it does not use within
// fifteen minutes, no more).
func (b *Browser) SignInWithPassword(ctx context.Context, user, password string) {
	b.t.Helper()

	codes := b.outlet.Codes
	codes.mu.Lock()
	defer codes.mu.Unlock()
	key := b.outlet.API + " " + user
	if cookie := codes.remembered[key]; cookie != nil {
		b.Remember(cookie)
	}
	b.Prime(ctx)
	status, body := b.PasswordLogin(ctx, user, password)
	if status != http.StatusOK {
		b.t.Fatalf("login as %s: status %d: %s", user, status, body)
	}
	if HeldForFactor(b.t, body) {
		b.secondFactorLocked(ctx, user, true)
		codes.remembered[key] = b.TrustedDevice()
	}
}

// SignInThroughDirectory signs a person in through a registration of the outlet's auth the
// way the login page does, failing the test on refusal: the first request, the round trip
// through the simulated directory (DirectoryRoundTrip), and the second factor where the
// callback sends the browser to the login page waiting for the sign-in code. The
// person's first sign-in on the outlet asks for the browser to be remembered, and every
// later one carries that browser's token. It holds the outlet's codes throughout. Under
// the default build it skips the test, as DirectoryRoundTrip does.
func (b *Browser) SignInThroughDirectory(ctx context.Context, registration, user, returnURL string, roles ...accesstypes.Role) {
	b.t.Helper()

	codes := b.outlet.Codes
	codes.mu.Lock()
	defer codes.mu.Unlock()
	key := b.outlet.API + " " + user
	if cookie := codes.remembered[key]; cookie != nil {
		b.Remember(cookie)
	}
	b.Prime(ctx)
	status, location := b.DirectoryRoundTrip(ctx, registration, user, returnURL, roles...)
	if status == http.StatusFound && location == returnURL {
		return
	}
	held, err := url.Parse(location)
	if status != http.StatusFound || err != nil || held.Query().Get("pending") != string(sessioninfo.PendingMFA) {
		b.t.Fatalf("the sign-in of %s through the %s registration: status %d to %q, want %d to %q or to the login page waiting for the sign-in code",
			user, registration, status, location, http.StatusFound, returnURL)
	}
	b.secondFactorLocked(ctx, user, true)
	codes.remembered[key] = b.TrustedDevice()
}
