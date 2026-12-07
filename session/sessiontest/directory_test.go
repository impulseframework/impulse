//go:build !skipAuth

package sessiontest_test

import (
	"net/http/httptest"
	"testing"

	"github.com/impulseframework/impulse/session/sessiontest"
)

// TestBrowser_DirectoryRoundTrip holds the round trip, under the default build, to
// skipping the test that asks for it: only the skipAuth build simulates the directory.
func TestBrowser_DirectoryRoundTrip(t *testing.T) { //nolint:tparallel // the test reads whether its subtest was skipped once the subtest has run
	t.Parallel()

	server := httptest.NewServer(nil)
	t.Cleanup(server.Close)
	outlet := &sessiontest.Outlet{BaseURL: server.URL, API: "/api", XSRFCookie: "XSRF-TOKEN"}
	var round *testing.T
	t.Run("a round trip", func(t *testing.T) {
		round = t
		outlet.NewBrowser(t).DirectoryRoundTrip(t.Context(), "google", "ada@lakeside.example", "/dashboard")
		t.Error("DirectoryRoundTrip() returned, want the test skipped")
	})
	if !round.Skipped() {
		t.Error("the test that asked for a round trip was not skipped")
	}
}
