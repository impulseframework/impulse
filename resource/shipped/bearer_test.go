package shipped

import (
	"net/http"
	"strings"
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
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://outlet.test/ping", http.NoBody)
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

// TestBearer_plainHTTP holds the transport to sending the token over https, or over http
// to this machine alone: a request to another address over plain http is refused naming
// it, before the token is added, and the next transport is never called.
func TestBearer_plainHTTP(t *testing.T) {
	t.Parallel()

	tests := []struct {
		address string
		wantErr string
	}{
		{address: "http://app.example.com/machines/ping", wantErr: `the server address "http://app.example.com" is plain http`},
		{address: "http://localhost:8080/machines/ping"},
		{address: "http://127.0.0.1:1/machines/ping"},
		{address: "http://[::1]:1/machines/ping"},
		{address: "https://app.example.com/machines/ping"},
	}
	for _, tt := range tests {
		called := false
		transport := Bearer("token-1", roundTripper(func(r *http.Request) (*http.Response, error) {
			called = true

			return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody, Request: r}, nil
		}))
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, tt.address, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := transport.RoundTrip(req)
		if tt.wantErr == "" {
			if err != nil || !called {
				t.Errorf("%s: RoundTrip() error = %v, next called %v; want the request sent", tt.address, err, called)
			}
			if resp != nil {
				_ = resp.Body.Close()
			}

			continue
		}
		if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
			t.Errorf("%s: RoundTrip() error = %v, want it to say %q", tt.address, err, tt.wantErr)
		}
		if called {
			t.Errorf("%s: the next transport was called with the token", tt.address)
		}
	}
}
