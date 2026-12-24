//go:build skipAuth

package oidc

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse/session/cookie"
	internalcookie "github.com/impulseframework/impulse/session/internal/cookie"
	"github.com/impulseframework/impulse/session/internal/oidctest"
	"github.com/impulseframework/impulse/session/internal/simulated"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/signin"
)

const testIssuer = "https://id.example.com"

// simulatedRoundTrip runs the simulated login, carrying pick as the login route hands
// it on, and the callback, and returns the claims and return address the callback
// produced.
func simulatedRoundTrip(t *testing.T, pick simulated.Pick, returnURL string) (got claims, ret string) {
	t.Helper()

	ctx := t.Context()
	v := NewVerifier(oidctest.NewCookieClient(t).ForRegistration("gateway"), testIssuer, "", "", "/auth/callback", nil)

	rec := httptest.NewRecorder()
	u, err := v.AuthCodeURL(simulated.WithPick(ctx, pick), rec, returnURL, signin.LoginOptions{LoginHint: "ignored", SelectAccount: true})
	if err != nil {
		t.Fatalf("Verifier.AuthCodeURL() error = %v", err)
	}
	if u != "/auth/callback" {
		t.Fatalf("Verifier.AuthCodeURL() = %q, want the callback itself: no provider is asked", u)
	}
	callback := httptest.NewRequestWithContext(ctx, http.MethodGet, "/auth/callback", http.NoBody)
	for _, c := range rec.Result().Cookies() {
		callback.AddCookie(c)
	}

	ret, err = v.Verify(ctx, httptest.NewRecorder(), callback, &got)
	if err != nil {
		t.Fatalf("Verifier.Verify() error = %v", err)
	}

	return got, ret
}

// The simulated login is what every developer runs against; the claims it fabricates
// must be the ones the method reads from a real token: the issuer, a durable sub, the
// person the pick names as the preferred username, the verified address and the name,
// and the pick's roles.
func TestVerifier_Verify_simulatedClaims(t *testing.T) {
	t.Parallel()

	got, ret := simulatedRoundTrip(t, simulated.Pick{Person: "dev@example.com", Roles: []string{"Cadet", "Crew"}}, "/app")
	want := claims{
		Iss: testIssuer, Sub: "skipauth-dev@example.com", Email: "dev@example.com", EmailVerified: true,
		PreferredUsername: "dev@example.com", Name: "dev@example.com", Roles: []string{"Cadet", "Crew"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("claims mismatch (-want +got):\n%s", diff)
	}
	if ret != "/app" {
		t.Errorf("returnURL = %q, want /app", ret)
	}
}

// The return URL is sanitized, so the simulator cannot send the browser off-site.
func TestVerifier_Verify_simulatedReturnURL(t *testing.T) {
	t.Parallel()

	_, ret := simulatedRoundTrip(t, simulated.Pick{Person: "dev@example.com"}, "https://evil.example.com/steal")
	if !strings.HasPrefix(ret, "/") || strings.HasPrefix(ret, "//") {
		t.Errorf("returnURL = %q, want a path in the application", ret)
	}
}

// A callback without the login's cookie is refused, as the production verifier refuses
// it, and so is one whose cookie names no person: a login that carried no pick.
func TestVerifier_Verify_simulatedNoCookie(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	cookies := oidctest.NewCookieClient(t).ForRegistration("gateway")
	v := NewVerifier(cookies, testIssuer, "", "", "/auth/callback", nil)
	var got claims
	_, err := v.Verify(ctx, httptest.NewRecorder(), httptest.NewRequestWithContext(ctx, http.MethodGet, "/auth/callback", http.NoBody), &got)
	if code := sessioninfo.LoginRefusalCodeOf(err); code != sessioninfo.RefusedNoOIDCCookie {
		t.Errorf("Verifier.Verify() with no cookie: refusal = %q (error %v), want %q", code, err, sessioninfo.RefusedNoOIDCCookie)
	}

	for name, login := range map[string]func() *httptest.ResponseRecorder{
		"a login with no pick": func() *httptest.ResponseRecorder {
			rec := httptest.NewRecorder()
			if _, err := v.AuthCodeURL(ctx, rec, "/app", signin.LoginOptions{}); err != nil {
				t.Fatalf("Verifier.AuthCodeURL() error = %v", err)
			}

			return rec
		},
		"a state cookie holding the return address alone": func() *httptest.ResponseRecorder {
			rec := httptest.NewRecorder()
			cookies.WriteStateCookie(rec, cookie.NewValues().SetString(internalcookie.ReturnURL, "/app"))

			return rec
		},
	} {
		callback := httptest.NewRequestWithContext(ctx, http.MethodGet, "/auth/callback", http.NoBody)
		for _, c := range login().Result().Cookies() {
			callback.AddCookie(c)
		}
		_, err := v.Verify(ctx, httptest.NewRecorder(), callback, &got)
		if code := sessioninfo.LoginRefusalCodeOf(err); code != sessioninfo.RefusedNoOIDCCookie {
			t.Errorf("Verifier.Verify() after %s: refusal = %q (error %v), want %q", name, code, err, sessioninfo.RefusedNoOIDCCookie)
		}
	}
}
