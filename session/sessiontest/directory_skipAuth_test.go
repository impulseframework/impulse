//go:build skipAuth

package sessiontest_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/impulseframework/impulse/session/internal/simulated"
	"github.com/impulseframework/impulse/session/sessiontest"
)

// TestBrowser_DirectoryRoundTrip holds the simulated round trip to the person and the
// roles it names, read where the simulated sign-in reads them: the login route sends the
// browser to the callback, and the callback finds the person and the roles named, and
// with no role named none, even where the shared APP_ROLES names one. It sets the
// process's variables, so it does not run in parallel.
func TestBrowser_DirectoryRoundTrip(t *testing.T) {
	t.Setenv("APP_ROLES", "Navigator")
	t.Setenv(simulated.UsernameVariable("lakeside-entra"), "")
	t.Setenv(simulated.RolesVariable("lakeside-entra"), "")

	var user, sentTo string
	var roles []string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/user/lakeside-entra/login", func(w http.ResponseWriter, r *http.Request) {
		sentTo = r.URL.Query().Get("returnUrl")
		http.Redirect(w, r, "/api/user/lakeside-entra/callback", http.StatusFound)
	})
	// The callback sends the browser on to the page the test names, as a real one sends it
	// to the page the login named.
	mux.HandleFunc("GET /api/user/lakeside-entra/callback", func(w http.ResponseWriter, r *http.Request) {
		user, roles = simulated.Username("lakeside-entra"), simulated.Roles("lakeside-entra")
		http.Redirect(w, r, "/dashboard", http.StatusFound)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	b := (&sessiontest.Outlet{BaseURL: server.URL, API: "/api", XSRFCookie: "XSRF-TOKEN"}).NewBrowser(t)
	ctx := t.Context()

	if status, location := b.DirectoryRoundTrip(ctx, "lakeside-entra", "ada@lakeside.example", "/dashboard", "Pilot", "Cadet"); status != http.StatusFound || location != "/dashboard" {
		t.Fatalf("DirectoryRoundTrip() = %d, %q, want 302 to the page named", status, location)
	}
	if user != "ada@lakeside.example" || strings.Join(roles, ",") != "Pilot,Cadet" {
		t.Errorf("the callback read %q holding %q, want the person and the roles named", user, roles)
	}
	b.DirectoryRoundTrip(ctx, "lakeside-entra", "bea@lakeside.example", "/dashboard?tab=crew&page=2")
	if user != "bea@lakeside.example" || len(roles) != 0 {
		t.Errorf("the callback read %q holding %q, want bea holding nothing: the shared APP_ROLES does not stand in", user, roles)
	}
	if sentTo != "/dashboard?tab=crew&page=2" {
		t.Errorf("the login route was sent returnUrl %q, want the page named, escaped whole", sentTo)
	}
}
