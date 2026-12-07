package shipped

import (
	"net/http"
	"testing"
)

// roundTripper answers each request with the function.
type roundTripper func(r *http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestBearer holds the transport to handing the next transport a clone of the request
// that carries the token as its bearer credential, the caller's request left as it was.
func TestBearer(t *testing.T) {
	t.Parallel()

	var sent *http.Request
	transport := Bearer("token-1", roundTripper(func(r *http.Request) (*http.Response, error) {
		sent = r

		return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody, Request: r}, nil
	}))
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://outlet.test/ping", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatalf("RoundTrip() error = %v", err)
	}
	_ = resp.Body.Close()
	if got := sent.Header.Get("Authorization"); got != "Bearer token-1" {
		t.Errorf("the request sent carries Authorization %q, want the token", got)
	}
	if sent == req {
		t.Error("the transport sent the caller's request, not a clone")
	}
	if got := req.Header.Get("Authorization"); got != "" {
		t.Errorf("the caller's request carries Authorization %q, want it as it was", got)
	}
}
