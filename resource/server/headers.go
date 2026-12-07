package server

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5/middleware"
)

// The security headers every answer carries beside the content security policy.
const (
	hstsPolicy          = "max-age=31536000; includeSubDomains"
	referrerPolicy      = "no-referrer"
	xContentTypeOptions = "nosniff"
	xFrameOptions       = "DENY"
)

// cspPolicy writes the content security policy: the application's own assets alone (the
// Roboto and Material Icons faces come with the bundle, from @impulseframework/resource-angular,
// so no font host is named: the service worker fetches the page's requests under the
// policy delivered with its own script, where a third-party font host would fail);
// connections to the application itself and to the origins the live change feed is
// reached at (the Firestore emulator in development, Firebase's hosts in production),
// since the browser's feed connects to them directly rather than through the API; and no page may frame the application
// (frame-ancestors 'none'; X-Frame-Options DENY says the same to browsers that predate
// it), so its pages cannot be overlaid or clickjacked.
func cspPolicy(connect []string) string {
	sources := strings.Join(append([]string{"'self'"}, connect...), " ")

	return "default-src 'self'; worker-src 'self'; connect-src " + sources + "; " +
		"style-src 'self' 'unsafe-inline'; " +
		"font-src 'self' data:; img-src 'self' data:; " +
		"frame-ancestors 'none'"
}

// SecurityHeaders sets the content security policy and the four other security headers
// on every answer. connect are the origins the policy lets the browser connect to beside
// the application's own: the live service's, and any the application adds.
func SecurityHeaders(connect ...string) func(http.Handler) http.Handler {
	csp := cspPolicy(connect)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Security-Policy", csp)
			w.Header().Set("Strict-Transport-Security", hstsPolicy)
			w.Header().Set("Referrer-Policy", referrerPolicy)
			w.Header().Set("X-Content-Type-Options", xContentTypeOptions)
			w.Header().Set("X-Frame-Options", xFrameOptions)

			next.ServeHTTP(w, r)
		})
	}
}

// NoCaching sets the headers that keep an answer out of every cache.
func NoCaching(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		w.Header().Set("Pragma", "no-cache") // For HTTP/1.0 backward compatibility
		w.Header().Set("Expires", "0")       // For proxies

		next.ServeHTTP(w, r)
	})
}

// Compression compresses answers (level 5).
func Compression() func(http.Handler) http.Handler {
	return middleware.Compress(5)
}
