//go:build skipAuth

package sessiontest_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/impulseframework/impulse/session/sessiontest"
)

// TestBrowser_DirectoryRoundTrip holds the simulated round trip to the person and the
// roles it names, in the login route's address as the development sign-in page sends
// them: the login route is asked for the person and the roles named, and with no role
// named for none, then sends the browser to the callback, which sends it on to the page
// named.
func TestBrowser_DirectoryRoundTrip(t *testing.T) {
	t.Parallel()

	var user, sentTo string
	var roles []string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/user/lakeside-entra/login", func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		user, roles, sentTo = query.Get("as"), query["roles"], query.Get("returnUrl")
		http.Redirect(w, r, "/api/user/lakeside-entra/callback", http.StatusFound)
	})
	// The callback sends the browser on to the page the test names, as a real one sends it
	// to the page the login named.
	mux.HandleFunc("GET /api/user/lakeside-entra/callback", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/dashboard", http.StatusFound)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	b := (&sessiontest.Outlet{BaseURL: server.URL, API: "/api", XSRFCookie: "XSRF-TOKEN"}).NewBrowser(t)
	ctx := t.Context()

	if status, location := b.DirectoryRoundTrip(ctx, "lakeside-entra", "ada@lakeside.example", "/dashboard", "Pilot", "Cadet"); status != http.StatusFound || location != "/dashboard" {
		t.Fatalf("DirectoryRoundTrip() = %d, %q, want 302 to the page named", status, location)
	}
	if user != "ada@lakeside.example" || strings.Join(roles, ";") != "Pilot,Cadet" {
		t.Errorf("the login route was asked for %q holding %q, want the person and the roles named, the roles as one list", user, roles)
	}
	b.DirectoryRoundTrip(ctx, "lakeside-entra", "bea@lakeside.example", "/dashboard?tab=crew&page=2")
	if user != "bea@lakeside.example" || roles != nil {
		t.Errorf("the login route was asked for %q holding %q, want bea and no roles parameter", user, roles)
	}
	if sentTo != "/dashboard?tab=crew&page=2" {
		t.Errorf("the login route was sent returnUrl %q, want the page named, escaped whole", sentTo)
	}
}
