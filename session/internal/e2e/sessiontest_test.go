package e2e

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/impulseframework/impulse/session"
	"github.com/impulseframework/impulse/session/mail"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/sessiontest"
)

// outletStack is a served stack as an application's tests reach it through the library's
// test-support package: one Auth, named staff, whose password sign-in requires the
// sign-in code, its routes mounted under each prefix the way the generated router mounts
// them, and the recorder it mails to.
type outletStack[Tx any] struct {
	server *httptest.Server
	auth   *session.Auth[appSessionData, appUserData, Tx]
	mail   *mail.Recorder
}

// newOutletStack builds the stack over be, its routes under each of prefixes, with more
// mounted by also where it is not nil.
func newOutletStack[Tx any](ctx context.Context, t *testing.T, be backend[Tx], also func(r chi.Router, auth *session.Auth[appSessionData, appUserData, Tx], prefix string), prefixes ...string) *outletStack[Tx] {
	t.Helper()

	h := &hooks[Tx]{rows: be.rows}
	h.set(func(h *hooks[Tx]) { h.policy = requireEmailCode })
	_, store := be.newStore(ctx, t)
	recorder := &mail.Recorder{}
	auth, err := session.NewAuth[appSessionData, appUserData](withCustomData(t, store, h), cookieKey, session.NoSuperAdministrators(),
		session.MailSettings{Sender: recorder, Application: "Lakeside", LoginURL: "https://app.example/login"},
		session.WithCookieName("staff"))
	if err != nil {
		t.Fatalf("session.NewAuth() error = %v", err)
	}
	auth.SetSignInPolicy(h.signInPolicy)
	session.PasswordSignIn(auth)

	r := chi.NewRouter()
	r.Use(auth.StartSession, auth.SetXSRFToken)
	for _, prefix := range prefixes {
		r.Get(prefix+"/user/session", auth.Authenticated())
		r.Delete(prefix+"/user/session", auth.Logout())
		r.Get(prefix+"/user/pending", auth.PendingStatus())
		r.Group(func(r chi.Router) {
			r.Use(auth.ValidateXSRFToken)
			r.Post(prefix+"/user/password/login", auth.PasswordLogin())
			r.Post(prefix+"/user/pending/code", auth.PendingSendCode())
			r.Post(prefix+"/user/pending/code/verify", auth.PendingVerifyCode())
			r.Post(prefix+"/user/pending/email", auth.PendingEnrollEmail())
		})
		if also != nil {
			also(r, auth, prefix)
		}
	}
	server := httptest.NewServer(r)
	t.Cleanup(server.Close)

	return &outletStack[Tx]{server: server, auth: auth, mail: recorder}
}

// seed creates an account under username with seedPassword and no address.
func (s *outletStack[Tx]) seed(ctx context.Context, t *testing.T, username string) {
	t.Helper()

	password := seedPassword
	if _, err := s.auth.API().CreateSessionUser(ctx, &session.CreateUserRequest{Username: username, Password: &password}); err != nil {
		t.Fatalf("CreateSessionUser(%q) error = %v", username, err)
	}
}

// outlet is an outlet of the stack under prefix, over codes.
func (s *outletStack[Tx]) outlet(prefix string, codes *sessiontest.Codes) *sessiontest.Outlet {
	return &sessiontest.Outlet{BaseURL: s.server.URL, API: prefix, SessionCookie: "staff", XSRFCookie: "XSRF-TOKEN", Codes: codes}
}

// TestSessiontest_signsInAsTheLoginPageDoes holds the library's test-support sign-in to
// what the session's routes answer, on a stack an application's tests would reach.
func TestSessiontest_signsInAsTheLoginPageDoes(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	s := newOutletStack(ctx, t, spannerBackend, nil, "/api", "/other/api")
	s.seed(ctx, t, "pat")
	s.seed(ctx, t, "sam")
	console := s.outlet("/api", sessiontest.NewCodes(s.mail))

	t.Run("the first sign-in gives the address, enters the mailed code and is remembered", func(t *testing.T) {
		t.Parallel()

		b := console.NewBrowser(t)
		b.Prime(ctx)
		status, body := b.PasswordLogin(ctx, "pat", seedPassword)
		if status != http.StatusOK || !sessiontest.HeldForFactor(t, body) {
			t.Fatalf("PasswordLogin() = %d, %s, want 200 held for the sign-in code", status, body)
		}
		pending := b.Pending(ctx)
		if pending.Reason != string(sessioninfo.PendingMFA) || pending.EmailCode == nil || !pending.EmailCode.EnrollEmail {
			t.Fatalf("Pending() = %+v, want the second factor with an address to give", pending)
		}
		if sess := b.Session(ctx); sess.Authenticated {
			t.Fatalf("Session() = %+v while the sign-in waits for the code, want none", sess)
		}
		b.SecondFactor(ctx, "pat", true)
		if sess := b.Session(ctx); !sess.Authenticated || sess.Username != "pat" || sess.Email != "pat@mail.example" || !sess.EmailVerified {
			t.Fatalf("Session() = %+v, want pat signed in holding the outlet's address for pat, confirmed", sess)
		}
		trusted := b.TrustedDevice()
		if trusted == nil || trusted.Name != "staff-trusted" {
			t.Fatalf("TrustedDevice() = %v, want the remembered browser's cookie under the library's name for an auth named staff", trusted)
		}
		b.Logout(ctx)
		if sess := b.Session(ctx); sess.Authenticated {
			t.Errorf("Session() after Logout() = %+v, want none", sess)
		}
	})

	t.Run("the same login's next browser is the remembered one and is not asked", func(t *testing.T) {
		t.Parallel()

		// Only what is mailed to sam counts: the subtest beside this one signs pat in on the
		// same stack at the same time, and pat's code may be mailed while this one runs.
		first := console.NewBrowser(t)
		first.SignInWithPassword(ctx, "sam", seedPassword)
		mailed := mailedTo(s.mail, "sam@mail.example")
		next := console.NewBrowser(t)
		next.SignInWithPassword(ctx, "sam", seedPassword)
		if sess := next.Session(ctx); !sess.Authenticated || sess.Username != "sam" {
			t.Fatalf("Session() of the next browser = %+v, want sam", sess)
		}
		if got := mailedTo(s.mail, "sam@mail.example"); got != mailed {
			t.Errorf("the next browser's sign-in mailed sam %d message(s), want none: it carries the remembered browser", got-mailed)
		}
	})
}

// mailedTo counts the messages the recorder holds that were sent to address.
func mailedTo(sent *mail.Recorder, address string) int {
	n := 0
	for _, m := range sent.Messages() {
		if m.To == address {
			n++
		}
	}

	return n
}

// TestSessiontest_theOutletsAddress holds EnterCode to the address the outlet gives for a
// person whose account holds none: the default, and the one an Address function answers.
func TestSessiontest_theOutletsAddress(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	s := newOutletStack(ctx, t, spannerBackend, nil, "/api")
	s.seed(ctx, t, "pat")
	s.seed(ctx, t, "sam")
	codes := sessiontest.NewCodes(s.mail)
	byDefault := s.outlet("/api", codes)
	answered := s.outlet("/api", codes)
	answered.Address = func(user string) string { return user + ".code@lakeside.example" }

	for _, tt := range []struct {
		user   string
		outlet *sessiontest.Outlet
		want   string
	}{
		{user: "pat", outlet: byDefault, want: "pat@mail.example"},
		{user: "sam", outlet: answered, want: "sam.code@lakeside.example"},
	} {
		b := tt.outlet.NewBrowser(t)
		b.Prime(ctx)
		if status, body := b.PasswordLogin(ctx, tt.user, seedPassword); status != http.StatusOK {
			t.Fatalf("PasswordLogin(%s) = %d: %s", tt.user, status, body)
		}
		if status, body := b.EnterCode(ctx, tt.user, false); status != http.StatusOK {
			t.Fatalf("EnterCode(%s) = %d: %s", tt.user, status, body)
		}
		if sess := b.Session(ctx); sess.Email != tt.want {
			t.Errorf("%s's address after EnterCode() = %q, want %q", tt.user, sess.Email, tt.want)
		}
	}
}

// TestSessiontest_twoOutletsShareTheirCodes holds two outlets one auth serves, over one
// Codes, to each reading its own code when two sign-ins run at once.
func TestSessiontest_twoOutletsShareTheirCodes(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	s := newOutletStack(ctx, t, spannerBackend, nil, "/console/api", "/portal/api")
	codes := sessiontest.NewCodes(s.mail)
	outlets := map[string]*sessiontest.Outlet{"pat": s.outlet("/console/api", codes), "sam": s.outlet("/portal/api", codes)}
	browsers := map[string]*sessiontest.Browser{}
	for user, outlet := range outlets {
		s.seed(ctx, t, user)
		browsers[user] = outlet.NewBrowser(t)
	}
	var wg sync.WaitGroup
	for user, b := range browsers {
		wg.Go(func() {
			b.SignInWithPassword(ctx, user, seedPassword)
		})
	}
	wg.Wait()
	for user, b := range browsers {
		if sess := b.Session(ctx); !sess.Authenticated || sess.Username != user {
			t.Errorf("Session() on %s = %+v, want %s signed in", outlets[user].API, sess, user)
		}
	}
}
