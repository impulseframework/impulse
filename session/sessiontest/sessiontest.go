// Package sessiontest holds what an application's tests sign in and browse with: a
// browser over the served application, with its cookie jar and the XSRF token its
// session issued, the session a test assumes where it serves no session manager, and the
// reading of the tenants a session reaches.
package sessiontest

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/session/sessioninfo"
)

// SignedIn seeds the session identity the way the session middleware would, for a suite
// that tests authorization and never authentication: every request reaches next signed in
// as user, whose account is account.
func SignedIn(user string, account impulse.UUID, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), sessioninfo.CtxSessionInfo, &sessioninfo.SessionData{
			SessionInfo: &sessioninfo.SessionInfo{Username: user},
			UserID:      impulse.NullUUIDFromUUID(account),
		})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// Browser is one browser's view of the served application: a cookie jar and the XSRF
// token the session middleware issued into it, under the cookie the auth it signs in to
// names.
type Browser struct {
	t          *testing.T
	base       string
	xsrfCookie string
	client     *http.Client
}

// NewBrowser returns a browser of the application served at baseURL, with an empty
// cookie jar, that echoes the token of the XSRF cookie named xsrfCookie: the cookie of the
// auth the browser signs in to.
func NewBrowser(t *testing.T, baseURL, xsrfCookie string) *Browser {
	t.Helper()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}

	return &Browser{t: t, base: baseURL, xsrfCookie: xsrfCookie, client: &http.Client{Jar: jar}}
}

// Client answers the HTTP client the browser sends with, whose jar holds its cookies:
// for a test that sends a request of its own (one without the XSRF header, one whose
// response it reads whole) or reads a cookie the library does not name.
func (b *Browser) Client() *http.Client {
	return b.client
}

// Do issues one request as this browser, carrying its cookies and XSRF token.
func (b *Browser) Do(ctx context.Context, method, path string, body []byte) (status int, respBody []byte) {
	b.t.Helper()

	return b.DoWith(ctx, method, path, body, nil)
}

// DoWith is Do with headers of the request's own: a method asked for its warning
// (X-Warning), which answers what the call would do and saves nothing.
func (b *Browser) DoWith(ctx context.Context, method, path string, body []byte, headers map[string]string) (status int, respBody []byte) {
	b.t.Helper()

	req, err := http.NewRequestWithContext(ctx, method, b.base+path, bytes.NewReader(body))
	if err != nil {
		b.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token := b.XSRFToken(); token != "" {
		req.Header.Set("X-XSRF-TOKEN", token)
	}
	for name, value := range headers {
		req.Header.Set(name, value)
	}

	resp, err := b.client.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()

	respBody, err = io.ReadAll(resp.Body)
	if err != nil {
		b.t.Fatal(err)
	}

	return resp.StatusCode, respBody
}

// Redirect issues one GET as this browser without following the redirect it answers
// with, and returns the status and where it points: the way a directory sign-in is
// followed one step at a time. A target that is no absolute address is a path of the
// application.
func (b *Browser) Redirect(ctx context.Context, target string) (status int, location string) {
	b.t.Helper()

	if !strings.HasPrefix(target, "http") {
		target = b.base + target
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, http.NoBody)
	if err != nil {
		b.t.Fatal(err)
	}
	client := &http.Client{Jar: b.client.Jar, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := client.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		b.t.Fatal(err)
	}

	return resp.StatusCode, resp.Header.Get("Location")
}

// XSRFToken returns the XSRF cookie the session middleware issued, or empty before the
// first response.
func (b *Browser) XSRFToken() string {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, b.base+"/", http.NoBody)
	if err != nil {
		b.t.Fatal(err)
	}
	for _, cookie := range b.client.Jar.Cookies(req.URL) {
		if cookie.Name == b.xsrfCookie {
			return cookie.Value
		}
	}

	return ""
}

// listedDomain is one tenant of the user-domains answer: its domain, and the reason the
// session cannot enter it, empty where it can.
type listedDomain struct {
	Domain      string `json:"domain"`
	Unavailable string `json:"unavailable"`
}

// UnmarshalDomains reads the user-domains answer, each tenant listed with its domain and
// its name, into the domains of the tenants the session reaches, in the order listed. A
// tenant the answer marks unavailable to the session is left out: the person holds a seat
// in it, and the session cannot enter it (UnavailableDomains reads those).
func UnmarshalDomains[T ~string](body []byte, domains *[]T) error {
	var listed []listedDomain
	if err := json.Unmarshal(body, &listed); err != nil {
		return errors.Wrap(err, "json.Unmarshal()")
	}
	out := make([]T, 0, len(listed))
	for _, entry := range listed {
		if entry.Unavailable != "" {
			continue
		}
		out = append(out, T(entry.Domain))
	}
	*domains = out

	return nil
}

// UnavailableDomains reads the tenants the user-domains answer at path marks unavailable
// to the browser's session: each tenant's domain with the reason the server gives, a
// sentence. Empty, never nil, when the answer marks none.
func UnavailableDomains(ctx context.Context, t *testing.T, b *Browser, path string) map[string]string {
	t.Helper()

	status, body := b.Do(ctx, http.MethodGet, path, nil)
	if status != http.StatusOK {
		t.Fatalf("GET %s: status %d: %s", path, status, body)
	}
	var listed []listedDomain
	if err := json.Unmarshal(body, &listed); err != nil {
		t.Fatalf("user-domains is not a list: %v: %s", err, body)
	}
	unavailable := map[string]string{}
	for _, entry := range listed {
		if entry.Unavailable != "" {
			unavailable[entry.Domain] = entry.Unavailable
		}
	}

	return unavailable
}
