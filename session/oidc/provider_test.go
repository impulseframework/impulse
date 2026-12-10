package oidc

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/session/internal/oidctest"
	"golang.org/x/oauth2"
)

// deadlineTransport notes, for each request by its URL path, how far ahead the request
// context's deadline lay when the request was sent, then sends it as the default
// transport does.
type deadlineTransport struct {
	mu    sync.Mutex
	ahead map[string]time.Duration
}

// RoundTrip notes the request's deadline and hands the request to http.DefaultTransport.
func (d *deadlineTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	d.mu.Lock()
	if deadline, ok := r.Context().Deadline(); ok {
		d.ahead[r.URL.Path] = time.Until(deadline)
	} else {
		d.ahead[r.URL.Path] = 0
	}
	d.mu.Unlock()

	resp, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		return nil, errors.Wrap(err, "http.DefaultTransport.RoundTrip()")
	}

	return resp, nil
}

// TestProvider_waitsAMinuteForATestsOwnProvider proves that a sign-in against a fake
// provider waits a minute for its discovery document and its code exchange: the fake
// raised the library's limit when it started.
func TestProvider_waitsAMinuteForATestsOwnProvider(t *testing.T) {
	t.Parallel()

	const clientID = "lanterns"
	idp := oidctest.NewFakeIDP(t, clientID)
	idp.TokenClaims = func() map[string]any {
		return map[string]any{"sub": "cadet"}
	}
	transport := &deadlineTransport{ahead: make(map[string]time.Duration)}
	ctx := context.WithValue(t.Context(), oauth2.HTTPClient, &http.Client{Transport: transport})

	p, err := New(idp.Server.URL, clientID, "secret", "https://app.example.com/callback", []string{"openid"}).Provider(ctx)
	if err != nil {
		t.Fatalf("loader.Provider() error = %v", err)
	}
	if _, err := p.Exchange(ctx, "code"); err != nil {
		t.Fatalf("Provider.Exchange() error = %v", err)
	}

	transport.mu.Lock()
	defer transport.mu.Unlock()
	for _, path := range []string{"/.well-known/openid-configuration", "/token"} {
		ahead, ok := transport.ahead[path]
		if !ok {
			t.Errorf("no request for %s", path)

			continue
		}
		if ahead <= 50*time.Second || ahead > time.Minute {
			t.Errorf("the request for %s had its deadline %v ahead, want more than 50s and at most 1m", path, ahead)
		}
	}
}
