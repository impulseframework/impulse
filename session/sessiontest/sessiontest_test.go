package sessiontest_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/sessiontest"
)

// xsrfCookie is the cookie the stand-in server issues the token under.
const xsrfCookie = "STAFF-XSRF-TOKEN"

// newServer is a stand-in for the served application: a GET of the session issues the XSRF
// cookie, a POST is admitted where its header carries the cookie's token and refused
// otherwise, /api/cookie admits a request that carries the cookie, /moved redirects to
// /landing, and /api/user-domains lists two tenants, one of them unavailable to the
// session.
func newServer(t *testing.T) *httptest.Server {
	t.Helper()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/user/session", func(w http.ResponseWriter, _ *http.Request) {
		// The XSRF cookie as the real one is issued: a page's script reads it, so it is not
		// HttpOnly, and the stand-in serves plain HTTP, where a Secure cookie is never sent back.
		// nosemgrep: go.lang.security.audit.net.cookie-missing-httponly.cookie-missing-httponly, go.lang.security.audit.net.cookie-missing-secure.cookie-missing-secure
		http.SetCookie(w, &http.Cookie{Name: xsrfCookie, Value: "token-1", Path: "/"}) //nolint:gosec // a page's script reads the XSRF cookie, here over the test server's plain HTTP
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("POST /api/xsrf", func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(xsrfCookie)
		if err != nil || r.Header.Get("X-XSRF-TOKEN") != cookie.Value {
			w.WriteHeader(http.StatusForbidden)

			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /api/cookie", func(w http.ResponseWriter, r *http.Request) {
		if cookie, err := r.Cookie(xsrfCookie); err != nil || cookie.Value != "token-1" {
			w.WriteHeader(http.StatusUnauthorized)

			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /moved", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/landing", http.StatusFound)
	})
	mux.HandleFunc("GET /api/user-domains", func(w http.ResponseWriter, _ *http.Request) {
		if _, err := io.WriteString(w, `[{"domain":"north","name":"North"},{"domain":"south","name":"South","unavailable":"South signs in through its directory alone."}]`); err != nil {
			t.Error(err)
		}
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	return server
}

// TestBrowser_carriesTheXSRFToken holds the browser to the session's token: none before
// the first response, then its value in the header of a POST, and in the jar Client
// answers, for a request the test sends itself.
func TestBrowser_carriesTheXSRFToken(t *testing.T) {
	t.Parallel()

	server := newServer(t)
	b := (&sessiontest.Outlet{BaseURL: server.URL, API: "/api", XSRFCookie: xsrfCookie}).NewBrowser(t)
	ctx := t.Context()

	if token := b.XSRFToken(); token != "" {
		t.Errorf("XSRFToken() = %q before the first response, want none", token)
	}
	if status, _ := b.Do(ctx, http.MethodGet, "/api/user/session", nil); status != http.StatusOK {
		t.Fatalf("GET /api/user/session: status %d", status)
	}
	if token := b.XSRFToken(); token != "token-1" {
		t.Errorf("XSRFToken() = %q, want the cookie's value", token)
	}
	if status, _ := b.Do(ctx, http.MethodPost, "/api/xsrf", []byte(`{}`)); status != http.StatusNoContent {
		t.Errorf("POST /api/xsrf: status %d, want 204: the cookie's value in X-XSRF-TOKEN", status)
	}
	if status, _ := b.DoWith(ctx, http.MethodPost, "/api/xsrf", nil, map[string]string{"X-XSRF-TOKEN": "own"}); status != http.StatusForbidden {
		t.Errorf("POST /api/xsrf with a header of its own: status %d, want 403: the request's own header in place of the cookie's", status)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/cookie", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := b.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Errorf("GET /api/cookie through Client(): status %d, want 204: the jar's cookie", resp.StatusCode)
	}
}

// TestBrowser_Redirect holds Redirect to one step: the status and where it points, not
// followed.
func TestBrowser_Redirect(t *testing.T) {
	t.Parallel()

	server := newServer(t)
	b := (&sessiontest.Outlet{BaseURL: server.URL, API: "/api", XSRFCookie: xsrfCookie}).NewBrowser(t)

	if status, location := b.Redirect(t.Context(), "/moved"); status != http.StatusFound || location != "/landing" {
		t.Errorf("Redirect(/moved) = %d, %q, want 302 to /landing", status, location)
	}
}

// TestDomains reads the user-domains answer both ways: the tenants the session reaches,
// and those it does not with the server's reason.
func TestDomains(t *testing.T) {
	t.Parallel()

	server := newServer(t)
	b := (&sessiontest.Outlet{BaseURL: server.URL, API: "/api", XSRFCookie: xsrfCookie}).NewBrowser(t)
	ctx := t.Context()

	_, body := b.Do(ctx, http.MethodGet, "/api/user-domains", nil)
	var domains []string
	if err := sessiontest.UnmarshalDomains(body, &domains); err != nil {
		t.Fatalf("UnmarshalDomains() error = %v", err)
	}
	if !slices.Equal(domains, []string{"north"}) {
		t.Errorf("UnmarshalDomains() = %q, want the tenant the session reaches alone", domains)
	}
	unavailable := sessiontest.UnavailableDomains(ctx, t, b, "/api/user-domains")
	if len(unavailable) != 1 || unavailable["south"] != "South signs in through its directory alone." {
		t.Errorf("UnavailableDomains() = %q, want the tenant the session cannot enter with the server's reason", unavailable)
	}
}

// TestSignedIn holds the stand-in session to the user and account it names.
func TestSignedIn(t *testing.T) {
	t.Parallel()

	account, err := impulse.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	var user string
	var seen impulse.UUID
	handler := sessiontest.SignedIn("ada", account, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		user = sessioninfo.FromRequest(r).Username
		seen = sessioninfo.DataFromRequest(r).UserID.UUID
	}))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody))
	if user != "ada" || seen != account {
		t.Errorf("the request reached the handler as %q, account %v, want ada, %v", user, seen, account)
	}
}
