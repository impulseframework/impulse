package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// answer serves one request through the middleware and returns the answer's headers.
func answer(t *testing.T, middleware func(http.Handler) http.Handler) http.Header {
	t.Helper()

	rec := httptest.NewRecorder()
	middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})).ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("the handler behind the middleware answered %d, want it served", rec.Code)
	}

	return rec.Header()
}

// TestSecurityHeaders holds every answer to the five security headers, the policy's
// connect-src naming the application's own origin and then each origin given.
func TestSecurityHeaders(t *testing.T) {
	t.Parallel()

	const rest = "; style-src 'self' 'unsafe-inline'; font-src 'self' data:; img-src 'self' data:; frame-ancestors 'none'"
	tests := []struct {
		name    string
		connect []string
		wantCSP string
	}{
		{name: "no origin", wantCSP: "default-src 'self'; worker-src 'self'; connect-src 'self'" + rest},
		{name: "two origins", connect: []string{"http://127.0.0.1:8080", "ws://127.0.0.1:8080"}, wantCSP: "default-src 'self'; worker-src 'self'; connect-src 'self' http://127.0.0.1:8080 ws://127.0.0.1:8080" + rest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := answer(t, SecurityHeaders(tt.connect...))
			for name, want := range map[string]string{
				"Content-Security-Policy":   tt.wantCSP,
				"Strict-Transport-Security": "max-age=31536000; includeSubDomains",
				"Referrer-Policy":           "no-referrer",
				"X-Content-Type-Options":    "nosniff",
				"X-Frame-Options":           "DENY",
			} {
				if got.Get(name) != want {
					t.Errorf("%s = %q, want %q", name, got.Get(name), want)
				}
			}
		})
	}
}

// TestNoCaching holds an answer to the three headers that keep it out of every cache.
func TestNoCaching(t *testing.T) {
	t.Parallel()

	got := answer(t, NoCaching)
	for name, want := range map[string]string{
		"Cache-Control": "no-cache, no-store, must-revalidate",
		"Pragma":        "no-cache",
		"Expires":       "0",
	} {
		if got.Get(name) != want {
			t.Errorf("%s = %q, want %q", name, got.Get(name), want)
		}
	}
}
