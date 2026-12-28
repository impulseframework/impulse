//go:build !skipAuth

// The host application in these tests signs in through persona with the session
// library's real OpenID Connect verifier (oidc.NewVerifier). A skipAuth build replaces
// that verifier with its simulation, which never asks persona, so the tests run in the
// builds without the tag.

package persona_test

import (
	"bytes"
	"context"
	"crypto/hkdf"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"cloud.google.com/go/spanner"
	"github.com/go-chi/chi/v5"
	"github.com/go-playground/errors/v5"
	"github.com/gofrs/uuid/v5"
	"github.com/impulseframework/impulse/db"
	"github.com/impulseframework/impulse/persona"
	"github.com/impulseframework/impulse/persona/spannerstore"
	"github.com/impulseframework/impulse/resource"
	"github.com/impulseframework/impulse/session/cookie"
	"github.com/impulseframework/impulse/session/oidc"
	"github.com/impulseframework/impulse/session/signin"
	"github.com/zitadel/oidc/v3/pkg/op"
)

var container *db.SpannerContainer

// secrets are the working keys every store of the tests seals its signing keys with: one
// version of an application secret of fixed bytes, as a deployment hands the store.
var secrets *resource.SecretKeys

func TestMain(m *testing.M) {
	ctx := context.Background()
	sc, err := db.NewSpannerContainer(ctx, "1.5.56")
	if err != nil {
		fmt.Println(err)
		os.Exit(2)
	}
	container = sc
	if secrets, err = resource.NewSecretKeys(map[int][]byte{1: bytes.Repeat([]byte{1}, 32)}); err != nil {
		fmt.Println(err)
		os.Exit(2)
	}

	code := m.Run()

	if err := sc.Close(); err != nil {
		fmt.Println(err)
	}
	os.Exit(code)
}

const (
	// appCallback is the application's callback: a host the browser never reaches, so a
	// redirect to it ends the browser's walk.
	appCallbackHost = "lanterns-pr12.example.com"
	appCallback     = "https://" + appCallbackHost + "/api/user/persona/callback"
	deployer        = "lanterns-deploy@imp-tst.iam.gserviceaccount.com"
	clientID        = "lanterns-pr12"
)

// fakeHost is the host's records: applications by client ID root, and who may enter.
type fakeHost struct {
	mu   sync.Mutex
	apps map[string]*persona.Application
	deny map[string]bool
}

func (h *fakeHost) ApplicationByClient(_ context.Context, root string) (*persona.Application, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	app, ok := h.apps[root]
	if !ok {
		return nil, persona.ErrUnknownApplication
	}

	return app, nil
}

func (h *fakeHost) MayEnter(_ context.Context, actor *persona.Actor, app *persona.Application, _ *persona.Deployment) (bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	return !h.deny[actor.ID+"@"+app.ID], nil
}

// fakeDeployers accepts tokens of the form deployer:<email> for the issuer.
type fakeDeployers struct {
	issuer string
}

func (d fakeDeployers) VerifyDeployer(_ context.Context, token, audience string) (string, error) {
	email, ok := strings.CutPrefix(token, "deployer:")
	if !ok || audience != d.issuer {
		return "", errors.New("not a deploy identity's token for this issuer")
	}

	return email, nil
}

// clock is the service's adjustable clock.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.t
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type actorKey struct{}

// anotherBrowser is the picker's refusal of a browser that did not start the sign-in.
const anotherBrowser = "This sign-in was started in another browser. Start again from the application."

// people are the host's users, by the ID its session cookie carries.
var people = map[string]*persona.Actor{
	"u-pat": {ID: "u-pat", Name: "Pat Example", Email: "pat@example.com"},
	"u-sam": {ID: "u-sam", Name: "Sam Example", Email: "sam@example.com"},
}

// testHost is a host application with the persona sign-in mounted at /persona: a session
// cookie naming the person, a login page that sets it, and the service.
type testHost struct {
	server *httptest.Server
	issuer string
	svc    *persona.Service
	host   *fakeHost
	clock  *clock
	db     *spanner.Client
}

func newTestHost(ctx context.Context, t *testing.T) *testHost {
	t.Helper()

	client := newDatabase(ctx, t)
	th := newHostOn(ctx, t, client, spannerstore.New(client, secrets))
	if th == nil {
		t.FailNow()
	}

	return th
}

// newDatabase makes a database with the persona schema; it goes with the test.
func newDatabase(ctx context.Context, t *testing.T) *spanner.Client {
	t.Helper()

	sum := sha256.Sum256([]byte(t.Name()))
	database, err := container.CreateDatabase(ctx, "t"+hex.EncodeToString(sum[:])[:24])
	if err != nil {
		t.Fatalf("SpannerContainer.CreateDatabase() error = %v", err)
	}
	t.Cleanup(func() {
		if err := database.DropDatabase(context.Background()); err != nil {
			t.Errorf("SpannerDB.DropDatabase() error = %v", err)
		}
		if err := database.Close(); err != nil {
			t.Errorf("SpannerDB.Close() error = %v", err)
		}
	})
	if err := database.MigrateUp("file://schema/spanner/migrations"); err != nil {
		t.Fatalf("SpannerDB.MigrateUp() error = %v", err)
	}

	return database.Client
}

// newSecureHost is newTestHost over https: the host serves with a test certificate that its
// own client trusts, and the issuer is an https one, not admitted as insecure.
func newSecureHost(ctx context.Context, t *testing.T) *testHost {
	t.Helper()

	client := newDatabase(ctx, t)
	th := newHost(ctx, t, client, spannerstore.New(client, secrets), true)
	if th == nil {
		t.FailNow()
	}

	return th
}

// newHostOn is a host application with the persona sign-in mounted at /persona, over a given
// store and database: a session cookie naming the person, a login page that sets it, and the
// service. It may run beside another, so it reports a failure and returns nil rather than
// stop the test.
func newHostOn(ctx context.Context, t *testing.T, client *spanner.Client, store persona.Store) *testHost {
	t.Helper()

	return newHost(ctx, t, client, store, false)
}

// newHost is newHostOn over http, or over https when secure is true.
func newHost(ctx context.Context, t *testing.T, client *spanner.Client, store persona.Store, secure bool) *testHost {
	t.Helper()

	var handler http.Handler
	serve := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r)
	})
	var server *httptest.Server
	if secure {
		server = httptest.NewTLSServer(serve)
	} else {
		server = httptest.NewServer(serve)
	}
	t.Cleanup(server.Close)

	host := &fakeHost{
		apps: map[string]*persona.Application{"lanterns": {ID: "app-1", Tenant: "lakeside", Name: "Lanterns", ClientID: "lanterns", DeployIdentities: []string{deployer}}},
		deny: map[string]bool{},
	}
	clk := &clock{t: time.Now()}
	th := &testHost{server: server, issuer: server.URL + "/persona", host: host, clock: clk, db: client}
	svc, err := persona.New(ctx, host, store, &persona.Config{
		Issuer: th.issuer, Actor: actorFromContext, LoginURL: "/login", Deployers: fakeDeployers{issuer: th.issuer}, AllowInsecureIssuer: !secure, Now: clk.Now,
	})
	if err != nil {
		t.Errorf("persona.New() error = %v", err)

		return nil
	}
	th.svc = svc

	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if c, err := r.Cookie("actor"); err == nil {
				if a, ok := people[c.Value]; ok {
					r = r.WithContext(context.WithValue(r.Context(), actorKey{}, a))
				}
			}
			next.ServeHTTP(w, r)
		})
	})
	r.Get("/login", func(w http.ResponseWriter, r *http.Request) {
		as := r.URL.Query().Get("as")
		if _, ok := people[as]; !ok {
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, "<h1>Sign in to the host</h1>")

			return
		}
		http.SetCookie(w, &http.Cookie{Name: "actor", Value: as, Path: "/"})
		http.Redirect(w, r, r.URL.Query().Get("returnUrl"), http.StatusFound)
	})
	r.Mount("/persona", svc.Handler())
	handler = r

	return th
}

func actorFromContext(r *http.Request) (*persona.Actor, bool) {
	a, ok := r.Context().Value(actorKey{}).(*persona.Actor)

	return a, ok
}

// browser is a user agent with a cookie jar that stops at the application's callback. It
// trusts the host's test certificate when the host serves over https.
type browser struct {
	t      *testing.T
	client *http.Client
}

func (th *testHost) browser(t *testing.T) *browser {
	t.Helper()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar.New() error = %v", err)
	}

	return &browser{t: t, client: &http.Client{Transport: th.server.Client().Transport, Jar: jar, CheckRedirect: func(req *http.Request, _ []*http.Request) error {
		if req.URL.Host == appCallbackHost {
			return http.ErrUseLastResponse
		}

		return nil
	}}}
}

// get fetches a URL, following redirects within the host, and returns the final response
// with its body read.
func (b *browser) get(ctx context.Context, rawURL string) (resp *http.Response, body string) {
	b.t.Helper()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, http.NoBody)
	if err != nil {
		b.t.Fatalf("http.NewRequest() error = %v", err)
	}

	return b.do(req)
}

func (b *browser) post(ctx context.Context, rawURL string, form url.Values) (resp *http.Response, body string) {
	b.t.Helper()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, strings.NewReader(form.Encode()))
	if err != nil {
		b.t.Fatalf("http.NewRequest() error = %v", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	return b.do(req)
}

func (b *browser) do(req *http.Request) (resp *http.Response, body string) {
	b.t.Helper()

	resp, err := b.client.Do(req)
	if err != nil {
		b.t.Fatalf("http.Client.Do(%s) error = %v", req.URL, err)
	}
	raw, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		b.t.Fatalf("io.ReadAll() error = %v", err)
	}

	return resp, string(raw)
}

// setCookie puts a cookie in the browser's jar for the host, as a page of another host of the
// same site, or the browser itself, could have set it.
func (b *browser) setCookie(th *testHost, ck *http.Cookie) {
	b.t.Helper()

	u, err := url.Parse(th.server.URL)
	if err != nil {
		b.t.Fatalf("url.Parse() error = %v", err)
	}
	b.client.Jar.SetCookies(u, []*http.Cookie{ck})
}

// signInToHost gives the browser the host's session as the person.
func (b *browser) signInToHost(ctx context.Context, th *testHost, who string) {
	b.t.Helper()

	resp, _ := b.get(ctx, th.server.URL+"/login?"+url.Values{"as": {who}, "returnUrl": {"/"}}.Encode())
	if resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusOK {
		b.t.Fatalf("host sign-in ended with %d", resp.StatusCode)
	}
}

// stateCookies is the application's state cookie store for the round trip: what the
// session library's Auth gives a method, kept in memory here.
type stateCookies struct {
	mu     sync.Mutex
	values map[string]*cookie.Values
}

const stateCookieName = "OIDC-persona"

func (c *stateCookies) WriteStateCookie(w http.ResponseWriter, values *cookie.Values) {
	id := uuid.Must(uuid.NewV4()).String()
	c.mu.Lock()
	c.values[id] = values
	c.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: stateCookieName, Value: id, Path: "/"})
}

func (c *stateCookies) ReadStateCookie(r *http.Request) (*cookie.Values, string, error) {
	ck, err := r.Cookie(stateCookieName)
	if err != nil {
		return nil, "", nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	values, ok := c.values[ck.Value]
	if !ok {
		return nil, "", nil
	}

	return values, stateCookieName, nil
}

func (*stateCookies) DeleteStateCookie(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{Name: name, MaxAge: -1, Path: "/"})
}

// application is the relying party: the session library's generic verifier against the
// host's issuer as the public client clientID.
type application struct {
	verifier *oidc.Verifier
}

func (th *testHost) application(client string) *application {
	return &application{verifier: oidc.NewVerifier(&stateCookies{values: map[string]*cookie.Values{}}, th.issuer, client, "", appCallback, nil)}
}

// claims are what the application reads from the ID token.
type claims struct {
	Issuer            string `json:"iss"`
	Subject           string `json:"sub"`
	PreferredUsername string `json:"preferred_username"`
	Name              string `json:"name"`
	Email             string `json:"email"`
	EmailVerified     bool   `json:"email_verified"`
}

// begin starts the application's login: the authorization URL and the state cookie the
// callback must carry.
func (a *application) begin(ctx context.Context, t *testing.T, options signin.LoginOptions) (authURL string, stateCookie *http.Cookie) {
	t.Helper()

	rec := httptest.NewRecorder()
	authURL, err := a.verifier.AuthCodeURL(ctx, rec, "/home", options)
	if err != nil {
		t.Fatalf("Verifier.AuthCodeURL() error = %v", err)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == stateCookieName {
			stateCookie = c
		}
	}
	if stateCookie == nil {
		t.Fatal("AuthCodeURL() set no state cookie")
	}

	return authURL, stateCookie
}

// finish completes the application's login from the callback the browser was sent to.
func (a *application) finish(ctx context.Context, t *testing.T, callback *url.URL, stateCookie *http.Cookie) (got claims, returnURL string) {
	t.Helper()

	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/user/persona/callback?"+callback.RawQuery, http.NoBody)
	req.AddCookie(stateCookie)
	returnURL, err := a.verifier.Verify(ctx, httptest.NewRecorder(), req, &got)
	if err != nil {
		t.Fatalf("Verifier.Verify() error = %v", err)
	}

	return got, returnURL
}

// register sends a registration as a deploy would.
func (th *testHost) register(ctx context.Context, t *testing.T, client, token string, body *persona.RegistrationRequest) (status int, answer string) {
	t.Helper()

	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}

	return th.call(ctx, t, http.MethodPut, th.issuer+"/registrations/"+client, token, raw)
}

func (th *testHost) call(ctx context.Context, t *testing.T, method, rawURL, token string, body []byte) (status int, answer string) {
	t.Helper()

	req, err := http.NewRequestWithContext(ctx, method, rawURL, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("http.NewRequest() error = %v", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := (&http.Client{Transport: th.server.Client().Transport}).Do(req)
	if err != nil {
		t.Fatalf("http.Client.Do() error = %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)

	return resp.StatusCode, string(raw)
}

func lanternsRegistration() persona.RegistrationRequest {
	return persona.RegistrationRequest{
		ApplicationClientID: "lanterns", Environment: "tst", PullRequest: 12, RedirectURIs: []string{appCallback},
		Cast: []persona.Persona{
			{Login: "cadet", Name: "Cadet Example", Email: "cadet@example.com", Roles: []string{"Cadet"}},
			{Login: "navigator", Name: "Navigator Example", Email: "navigator@example.com", Roles: []string{"Navigator", "Crew"}},
		},
	}
}

func (th *testHost) mustRegister(ctx context.Context, t *testing.T) {
	t.Helper()

	body := lanternsRegistration()
	if status, answer := th.register(ctx, t, clientID, "deployer:"+deployer, &body); status != http.StatusOK {
		t.Fatalf("register = %d %s, want 200", status, answer)
	}
}

// TestSignIn_pickAndHint drives the whole round trip the way an application and its
// person do: the deploy registers, the application sends the browser to the issuer, the
// host's session names the person, the picker shows the cast, a pick returns the browser
// to the application with a code, and the application's verifier reads the persona from
// the ID token. Then the same with the persona named in the login hint, which skips the
// picker.
func TestSignIn_pickAndHint(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	th := newTestHost(ctx, t)
	th.mustRegister(ctx, t)
	app := th.application(clientID)
	b := th.browser(t)
	b.signInToHost(ctx, th, "u-pat")

	// The picker.
	authURL, stateCookie := app.begin(ctx, t, signin.LoginOptions{})
	resp, page := b.get(ctx, authURL)
	if resp.StatusCode != http.StatusOK || !strings.Contains(page, "Sign in to Lanterns") || !strings.Contains(page, "Cadet Example") || !strings.Contains(page, "pull request 12") {
		t.Fatalf("the authorize walk ended at %s with %d, want the picker for Lanterns; page:\n%s", resp.Request.URL, resp.StatusCode, page)
	}
	// The picker's address names the request; its forms post back to it.
	if !strings.HasPrefix(resp.Request.URL.Path, "/persona/pick/") {
		t.Fatalf("the picker is at %s, want /persona/pick/{request}", resp.Request.URL.Path)
	}
	resp, _ = b.post(ctx, th.issuer+strings.TrimPrefix(resp.Request.URL.Path, "/persona"), url.Values{"login": {"cadet"}})
	callback := redirectedTo(t, resp)
	got, returnURL := app.finish(ctx, t, callback, stateCookie)
	want := claims{Issuer: th.issuer, Subject: "cadet", PreferredUsername: "cadet", Name: "Cadet Example", Email: "cadet@example.com", EmailVerified: true}
	if got != want || returnURL != "/home" {
		t.Errorf("claims = %+v, returnURL = %q; want %+v and /home", got, returnURL, want)
	}
	th.assertSignIns(ctx, t, 1, "cadet", "u-pat")

	// The hint: no picker, straight back to the application. A moment later, so the
	// sign-in log's order is the sign-ins' order.
	th.clock.Advance(time.Second)
	authURL, stateCookie = app.begin(ctx, t, signin.LoginOptions{LoginHint: "navigator"})
	resp, page = b.get(ctx, authURL)
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("the hinted walk ended at %s with %d, want the application's callback; page:\n%s", resp.Request.URL, resp.StatusCode, page)
	}
	got, _ = app.finish(ctx, t, redirectedTo(t, resp), stateCookie)
	if got.Subject != "navigator" || got.PreferredUsername != "navigator" || got.Email != "navigator@example.com" {
		t.Errorf("hinted claims = %+v, want navigator", got)
	}
	th.assertSignIns(ctx, t, 2, "navigator", "u-pat")

	// A hint naming no persona of the cast falls back to the picker.
	authURL, _ = app.begin(ctx, t, signin.LoginOptions{LoginHint: "nobody"})
	if resp, page = b.get(ctx, authURL); resp.StatusCode != http.StatusOK || !strings.Contains(page, "Pick who to sign in as") {
		t.Errorf("a hint outside the cast ended at %s with %d, want the picker", resp.Request.URL, resp.StatusCode)
	}

	// The key set publishes the signing key, and a rotation adds one.
	if keys := th.keyCount(ctx, t); keys != 1 {
		t.Errorf("key set = %d keys, want 1", keys)
	}
	if err := th.svc.RotateSigningKey(ctx); err != nil {
		t.Fatalf("RotateSigningKey() error = %v", err)
	}
	if keys := th.keyCount(ctx, t); keys != 2 {
		t.Errorf("key set after a rotation = %d keys, want 2", keys)
	}
}

// startInStrangersBrowser starts a sign-in in a browser with no host session, which the walk
// takes to the host's login page, and returns the sign-in request's ID from the picker's
// address the login page would return to.
func (th *testHost) startInStrangersBrowser(ctx context.Context, t *testing.T, options signin.LoginOptions) string {
	t.Helper()

	authURL, _ := th.application(clientID).begin(ctx, t, options)
	resp, _ := th.browser(t).get(ctx, authURL)
	if resp.Request.URL.Path != "/login" {
		t.Fatalf("the stranger's walk ended at %s, want the host's login page", resp.Request.URL)
	}
	id, ok := strings.CutPrefix(resp.Request.URL.Query().Get("returnUrl"), "/persona/pick/")
	if !ok || id == "" {
		t.Fatalf("returnUrl = %q, want the picker", resp.Request.URL.Query().Get("returnUrl"))
	}

	return id
}

// startAtThePicker starts a sign-in in a browser the host has signed in, which the walk takes
// to the picker, and returns the sign-in request's ID from the picker's address.
func (th *testHost) startAtThePicker(ctx context.Context, t *testing.T, b *browser) string {
	t.Helper()

	authURL, _ := th.application(clientID).begin(ctx, t, signin.LoginOptions{})
	resp, page := b.get(ctx, authURL)
	id, ok := strings.CutPrefix(resp.Request.URL.Path, "/persona/pick/")
	if resp.StatusCode != http.StatusOK || !ok || id == "" {
		t.Fatalf("the walk ended at %s with %d, want the picker; page:\n%s", resp.Request.URL, resp.StatusCode, page)
	}

	return id
}

// assertUntouched holds a sign-in request to not done, and the sign-in log to empty.
func (th *testHost) assertUntouched(ctx context.Context, t *testing.T, id string) {
	t.Helper()

	iter := th.db.Single().Query(ctx, spanner.Statement{SQL: "SELECT Done FROM PersonaRequests WHERE Id = @id", Params: map[string]any{"id": id}})
	defer iter.Stop()
	row, err := iter.Next()
	if err != nil {
		t.Fatalf("reading the sign-in request: %v", err)
	}
	var done bool
	if err := row.Columns(&done); err != nil {
		t.Fatalf("Row.Columns() error = %v", err)
	}
	if done {
		t.Error("the sign-in request is done, want it untouched")
	}
	if n := count(ctx, t, th.db, "SELECT COUNT(*) FROM PersonaSignIns"); n != 0 {
		t.Errorf("the sign-in log holds %d entries, want none", n)
	}
}

// startByHand sends a hand-built authorize request with an S256 challenge, from a client that
// keeps no cookie and follows no redirect, and returns the sign-in request's ID, read from
// the picker's address the answer sends the browser to, and the sign-in's cookie it sets.
func (th *testHost) startByHand(ctx context.Context, t *testing.T) (id string, set *http.Cookie) {
	t.Helper()

	sum := sha256.Sum256([]byte("a verifier the test never sends"))
	q := url.Values{
		"client_id": {clientID}, "redirect_uri": {appCallback}, "response_type": {"code"}, "scope": {"openid profile"},
		"state": {"s1"}, "nonce": {"n1"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, th.issuer+"/authorize?"+q.Encode(), http.NoBody)
	if err != nil {
		t.Fatalf("http.NewRequest() error = %v", err)
	}
	bare := &http.Client{Transport: th.server.Client().Transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := bare.Do(req)
	if err != nil {
		t.Fatalf("http.Client.Do() error = %v", err)
	}
	_ = resp.Body.Close()
	loc, err := resp.Location()
	if err != nil {
		t.Fatalf("the authorize request answered %d with no address to go to: %v", resp.StatusCode, err)
	}
	id, ok := strings.CutPrefix(loc.Path, "/persona/pick/")
	if !ok || id == "" {
		t.Fatalf("the authorize request sent the browser to %s, want the picker", loc)
	}
	for _, ck := range resp.Cookies() {
		if strings.Contains(ck.Name, "persona-signin-") {
			set = ck
		}
	}
	if set == nil {
		t.Fatalf("the authorize request set no sign-in cookie; it set %v", resp.Cookies())
	}

	return id, set
}

// TestSignIn_hostSession proves the picker needs the host's session: a browser without
// one is sent to the host's login page with the picker as the return address, and comes
// back to the picker once signed in.
func TestSignIn_hostSession(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	th := newTestHost(ctx, t)
	th.mustRegister(ctx, t)
	app := th.application(clientID)
	b := th.browser(t)

	authURL, _ := app.begin(ctx, t, signin.LoginOptions{})
	resp, page := b.get(ctx, authURL)
	if resp.StatusCode != http.StatusOK || resp.Request.URL.Path != "/login" || !strings.Contains(page, "Sign in to the host") {
		t.Fatalf("a browser without a session ended at %s with %d, want the host's login page", resp.Request.URL, resp.StatusCode)
	}
	returnURL := resp.Request.URL.Query().Get("returnUrl")
	if !strings.HasPrefix(returnURL, "/persona/pick/") {
		t.Fatalf("returnUrl = %q, want the picker", returnURL)
	}
	resp, page = b.get(ctx, th.server.URL+"/login?"+url.Values{"as": {"u-sam"}, "returnUrl": {returnURL}}.Encode())
	if resp.StatusCode != http.StatusOK || !strings.Contains(page, "Navigator Example") {
		t.Errorf("after the host sign-in the browser ended at %s with %d, want the picker", resp.Request.URL, resp.StatusCode)
	}
}

// TestPicker_rolesInATenant holds what the picker says of each persona's roles: its roles,
// then its roles in each tenant after them, each tenant's after its name, in the order of
// the tenants' names, a semicolon between each part; and the roles in a tenant alone for a
// persona that names no other.
func TestPicker_rolesInATenant(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	th := newTestHost(ctx, t)
	body := lanternsRegistration()
	body.Cast = []persona.Persona{
		{Login: "member", Name: "Member Example", Roles: []string{"Administrator"}, TenantRoles: map[string][]string{"South": {"DeviceOperator"}, "North": {"TenantAdministrator", "DeviceOperator"}}},
		{Login: "operator", Name: "Operator Example", TenantRoles: map[string][]string{"North": {"DeviceOperator"}}},
	}
	if status, answer := th.register(ctx, t, clientID, "deployer:"+deployer, &body); status != http.StatusOK {
		t.Fatalf("register = %d %s, want 200", status, answer)
	}
	b := th.browser(t)
	b.signInToHost(ctx, th, "u-pat")

	authURL, _ := th.application(clientID).begin(ctx, t, signin.LoginOptions{})
	resp, page := b.get(ctx, authURL)
	if resp.StatusCode != http.StatusOK || !strings.Contains(page, "Pick who to sign in as") {
		t.Fatalf("the walk ended at %s with %d, want the picker; page:\n%s", resp.Request.URL, resp.StatusCode, page)
	}
	for _, want := range []string{
		"member · Administrator; TenantAdministrator, DeviceOperator in North; DeviceOperator in South",
		"operator · DeviceOperator in North",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the picker does not say %q; page:\n%s", want, page)
		}
	}
}

// TestSignIn_refusals proves the refusals: a person the host does not admit, a client no
// deploy registered, and a deployment deregistered since.
func TestSignIn_refusals(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	th := newTestHost(ctx, t)
	th.mustRegister(ctx, t)
	b := th.browser(t)
	b.signInToHost(ctx, th, "u-sam")

	th.host.mu.Lock()
	th.host.deny["u-sam@app-1"] = true
	th.host.mu.Unlock()
	authURL, _ := th.application(clientID).begin(ctx, t, signin.LoginOptions{})
	if resp, page := b.get(ctx, authURL); resp.StatusCode != http.StatusForbidden || !strings.Contains(page, "You do not have access to the test environments of Lanterns.") {
		t.Errorf("a person without access ended with %d; page:\n%s", resp.StatusCode, page)
	}

	authURL, _ = th.application("nobody-tst").begin(ctx, t, signin.LoginOptions{})
	if resp, _ := b.get(ctx, authURL); resp.StatusCode < http.StatusBadRequest {
		t.Errorf("an unregistered client's authorize answered %d, want a refusal", resp.StatusCode)
	}

	if status, answer := th.call(ctx, t, http.MethodDelete, th.issuer+"/registrations/"+clientID, "deployer:"+deployer, nil); status != http.StatusNoContent {
		t.Fatalf("deregister = %d %s, want 204", status, answer)
	}
	authURL, _ = th.application(clientID).begin(ctx, t, signin.LoginOptions{})
	if resp, _ := b.get(ctx, authURL); resp.StatusCode < http.StatusBadRequest {
		t.Errorf("a deregistered client's authorize answered %d, want a refusal", resp.StatusCode)
	}
}

// TestRegistration_rules proves who may register what: the deploy identity's token for
// the issuer, an identity the application's record allows, the deployment's own client
// ID, and a well-formed body.
func TestRegistration_rules(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	th := newTestHost(ctx, t)

	tests := []struct {
		name       string
		client     string
		token      string
		body       func(r *persona.RegistrationRequest)
		wantStatus int
		wantHas    string
	}{
		{name: "no token", client: clientID, wantStatus: http.StatusUnauthorized, wantHas: "present the deploy identity's token"},
		{name: "a token not for this issuer", client: clientID, token: "stranger", wantStatus: http.StatusUnauthorized, wantHas: "not accepted"},
		{name: "an identity the application does not allow", client: clientID, token: "deployer:other@example.iam.gserviceaccount.com", wantStatus: http.StatusForbidden, wantHas: "is not a deploy identity of Lanterns"},
		{name: "an application the host never minted", client: "ghost-tst", token: "deployer:" + deployer, body: func(r *persona.RegistrationRequest) { r.ApplicationClientID = "ghost" }, wantStatus: http.StatusNotFound, wantHas: "no application has the client ID ghost"},
		{name: "a client ID that is not the deployment's", client: "lanterns-pr13", token: "deployer:" + deployer, wantStatus: http.StatusBadRequest, wantHas: "name lanterns-pr12"},
		{name: "no environment", client: "lanterns-pr12", token: "deployer:" + deployer, body: func(r *persona.RegistrationRequest) { r.Environment = "" }, wantStatus: http.StatusBadRequest, wantHas: "environment is required"},
		{name: "a relative redirect address", client: clientID, token: "deployer:" + deployer, body: func(r *persona.RegistrationRequest) { r.RedirectURIs = []string{"/callback"} }, wantStatus: http.StatusBadRequest, wantHas: "not an absolute https callback address"},
		{name: "a login twice", client: clientID, token: "deployer:" + deployer, body: func(r *persona.RegistrationRequest) { r.Cast[1].Login = "cadet" }, wantStatus: http.StatusBadRequest, wantHas: `the login \"cadet\" appears twice`},
		{name: "a persona without a login", client: clientID, token: "deployer:" + deployer, body: func(r *persona.RegistrationRequest) { r.Cast[0].Login = "" }, wantStatus: http.StatusBadRequest, wantHas: "needs a login"},
		{name: "the deployment's own registration", client: clientID, token: "deployer:" + deployer, wantStatus: http.StatusOK, wantHas: `"clientId":"lanterns-pr12"`},
	}
	// The cases run in order: the last one is the registration the read below expects.
	for _, tt := range tests {
		body := lanternsRegistration()
		if tt.body != nil {
			tt.body(&body)
		}
		status, answer := th.register(ctx, t, tt.client, tt.token, &body)
		if status != tt.wantStatus || !strings.Contains(answer, tt.wantHas) {
			t.Errorf("%s: register = %d %s, want %d containing %q", tt.name, status, answer, tt.wantStatus, tt.wantHas)
		}
	}

	// The registration is readable by a signed-in person of the host, and by no one else.
	if status, _ := th.call(ctx, t, http.MethodGet, th.issuer+"/registrations/"+clientID, "", nil); status != http.StatusUnauthorized {
		t.Errorf("GET registration without a session = %d, want 401", status)
	}
	b := th.browser(t)
	b.signInToHost(ctx, th, "u-pat")
	if resp, answer := b.get(ctx, th.issuer+"/registrations/"+clientID); resp.StatusCode != http.StatusOK || !strings.Contains(answer, `"login":"navigator"`) {
		t.Errorf("GET registration with a session = %d %s, want 200 with the cast", resp.StatusCode, answer)
	}
}

// TestSweep proves a registration not refreshed within the expiry goes, and its client
// with it; a refresh keeps it.
func TestSweep(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	th := newTestHost(ctx, t)
	th.mustRegister(ctx, t)

	th.clock.Advance(6 * 24 * time.Hour)
	if n, err := th.svc.Sweep(ctx); err != nil || n != 0 {
		t.Errorf("Sweep() before the expiry = %d, %v; want nothing removed", n, err)
	}
	th.mustRegister(ctx, t) // the redeploy refreshes
	th.clock.Advance(2 * 24 * time.Hour)
	if n, err := th.svc.Sweep(ctx); err != nil || n != 0 {
		t.Errorf("Sweep() after a refresh = %d, %v; want nothing removed", n, err)
	}
	th.clock.Advance(6 * 24 * time.Hour)
	if n, err := th.svc.Sweep(ctx); err != nil || n != 1 {
		t.Errorf("Sweep() past the expiry = %d, %v; want the registration removed", n, err)
	}
	b := th.browser(t)
	b.signInToHost(ctx, th, "u-pat")
	authURL, _ := th.application(clientID).begin(ctx, t, signin.LoginOptions{})
	if resp, _ := b.get(ctx, authURL); resp.StatusCode < http.StatusBadRequest {
		t.Errorf("an expired client's authorize answered %d, want a refusal", resp.StatusCode)
	}
}

// redirectedTo is where a 302 sends the browser.
func redirectedTo(t *testing.T, resp *http.Response) *url.URL {
	t.Helper()

	if resp.StatusCode != http.StatusFound {
		t.Fatalf("response = %d at %s, want a redirect to the application", resp.StatusCode, resp.Request.URL)
	}
	loc, err := resp.Location()
	if err != nil {
		t.Fatalf("Response.Location() error = %v", err)
	}
	if loc.Host != appCallbackHost || loc.Query().Get("code") == "" || loc.Query().Get("state") == "" {
		t.Fatalf("redirect = %s, want the application's callback with a code and the state", loc)
	}

	return loc
}

// assertSignIns reads the log.
func (th *testHost) assertSignIns(ctx context.Context, t *testing.T, want int64, lastPersona, lastActor string) {
	t.Helper()

	iter := th.db.Single().Query(ctx, spanner.Statement{SQL: "SELECT Persona, ActorId FROM PersonaSignIns ORDER BY SignedInAt"})
	defer iter.Stop()
	var (
		count      int64
		who, actor string
	)
	for {
		row, err := iter.Next()
		if err != nil {
			break
		}
		count++
		if err := row.Columns(&who, &actor); err != nil {
			t.Fatalf("Row.Columns() error = %v", err)
		}
	}
	if count != want || who != lastPersona || actor != lastActor {
		t.Errorf("sign-in log = %d entries, last %s by %s; want %d, %s by %s", count, who, actor, want, lastPersona, lastActor)
	}
}

// keyCount reads the key set.
func (th *testHost) keyCount(ctx context.Context, t *testing.T) int {
	t.Helper()

	status, answer := th.call(ctx, t, http.MethodGet, th.issuer+"/keys", "", nil)
	if status != http.StatusOK {
		t.Fatalf("GET keys = %d %s", status, answer)
	}
	var set struct {
		Keys []json.RawMessage `json:"keys"`
	}
	if err := json.Unmarshal([]byte(answer), &set); err != nil {
		t.Fatalf("json.Unmarshal(keys) error = %v", err)
	}

	return len(set.Keys)
}

// keyIDs reads the key IDs the key set publishes.
func (th *testHost) keyIDs(ctx context.Context, t *testing.T) []string {
	t.Helper()

	status, answer := th.call(ctx, t, http.MethodGet, th.issuer+"/keys", "", nil)
	if status != http.StatusOK {
		t.Fatalf("GET keys = %d %s", status, answer)
	}
	var set struct {
		Keys []struct {
			Kid string `json:"kid"`
		} `json:"keys"`
	}
	if err := json.Unmarshal([]byte(answer), &set); err != nil {
		t.Fatalf("json.Unmarshal(keys) error = %v", err)
	}
	ids := make([]string, 0, len(set.Keys))
	for _, k := range set.Keys {
		ids = append(ids, k.Kid)
	}

	return ids
}

// userinfoEndpoint is the userinfo endpoint's address in the discovery document.
func (th *testHost) userinfoEndpoint(ctx context.Context, t *testing.T) string {
	t.Helper()

	status, answer := th.call(ctx, t, http.MethodGet, th.issuer+"/.well-known/openid-configuration", "", nil)
	var doc struct {
		UserinfoEndpoint string `json:"userinfo_endpoint"`
	}
	if status != http.StatusOK || json.Unmarshal([]byte(answer), &doc) != nil || doc.UserinfoEndpoint == "" {
		t.Fatalf("the discovery document = %d %s, want one with a userinfo endpoint", status, answer)
	}

	return doc.UserinfoEndpoint
}

// TestSignIn_onlyTheStartingBrowser proves a sign-in belongs to the browser that started
// it. Whoever holds a sign-in's link once could collect its code after an allowed person
// picked: now a pick is made only in the starting browser, a person told so is told only
// after the host admits them, and the code goes only to the starting browser while the host
// says it is signed in as the person who picked. A browser that may not collect the code gets
// the answer it got before anyone picked.
func TestSignIn_onlyTheStartingBrowser(t *testing.T) {
	t.Parallel()

	t.Run("a tester opens a link a stranger's browser started", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()
		th := newTestHost(ctx, t)
		th.mustRegister(ctx, t)
		id := th.startInStrangersBrowser(ctx, t, signin.LoginOptions{})

		tester := th.browser(t)
		tester.signInToHost(ctx, th, "u-pat")
		resp, page := tester.get(ctx, th.issuer+"/pick/"+id)
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(page, anotherBrowser) {
			t.Errorf("the tester's picker = %d at %s, want 403 saying %q; page:\n%s", resp.StatusCode, resp.Request.URL, anotherBrowser, page)
		}
		th.assertUntouched(ctx, t, id)
	})

	t.Run("the link names a persona", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()
		th := newTestHost(ctx, t)
		th.mustRegister(ctx, t)
		id := th.startInStrangersBrowser(ctx, t, signin.LoginOptions{LoginHint: "navigator"})

		tester := th.browser(t)
		tester.signInToHost(ctx, th, "u-pat")
		if resp, page := tester.get(ctx, th.issuer+"/pick/"+id); resp.StatusCode != http.StatusForbidden || !strings.Contains(page, anotherBrowser) {
			t.Errorf("the tester's hinted link = %d at %s, want 403 saying %q", resp.StatusCode, resp.Request.URL, anotherBrowser)
		}
		th.assertUntouched(ctx, t, id)
	})

	t.Run("a browser with no cookies asks for the code", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()
		th := newTestHost(ctx, t)
		th.mustRegister(ctx, t)
		tester := th.browser(t)
		tester.signInToHost(ctx, th, "u-pat")
		id := th.startAtThePicker(ctx, t, tester)

		bare := th.browser(t)
		before, _ := bare.get(ctx, th.issuer+"/authorize/callback?id="+url.QueryEscape(id))
		resp, _ := tester.post(ctx, th.issuer+"/pick/"+id, url.Values{"login": {"cadet"}})
		_ = redirectedTo(t, resp)
		after, _ := bare.get(ctx, th.issuer+"/authorize/callback?id="+url.QueryEscape(id))
		if before.StatusCode != after.StatusCode || before.Header.Get("Location") != after.Header.Get("Location") {
			t.Errorf("the callback answered a browser with no cookies %d %q before the pick and %d %q after it, want the same answer",
				before.StatusCode, before.Header.Get("Location"), after.StatusCode, after.Header.Get("Location"))
		}
		for _, answer := range []*http.Response{before, after} {
			if loc, err := answer.Location(); err == nil && loc.Query().Get("code") != "" {
				t.Errorf("the callback handed a browser with no cookies a code: %s", loc)
			}
		}
	})

	t.Run("the starting browser signed in as another person", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()
		th := newTestHost(ctx, t)
		th.mustRegister(ctx, t)
		tester := th.browser(t)
		tester.signInToHost(ctx, th, "u-pat")
		id := th.startAtThePicker(ctx, t, tester)
		resp, _ := tester.post(ctx, th.issuer+"/pick/"+id, url.Values{"login": {"cadet"}})
		_ = redirectedTo(t, resp)

		tester.signInToHost(ctx, th, "u-sam")
		resp, _ = tester.get(ctx, th.issuer+"/authorize/callback?id="+url.QueryEscape(id))
		if loc, err := resp.Location(); err == nil && loc.Query().Get("code") != "" {
			t.Errorf("the callback handed the code to the starting browser signed in as another person: %s", loc)
		}
	})

	t.Run("a second tester picks for another browser's sign-in", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()
		th := newTestHost(ctx, t)
		th.mustRegister(ctx, t)
		tester := th.browser(t)
		tester.signInToHost(ctx, th, "u-pat")
		id := th.startAtThePicker(ctx, t, tester)

		second := th.browser(t)
		second.signInToHost(ctx, th, "u-sam")
		resp, page := second.post(ctx, th.issuer+"/pick/"+id, url.Values{"login": {"navigator"}})
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(page, anotherBrowser) {
			t.Errorf("the second tester's pick = %d at %s, want 403 saying %q", resp.StatusCode, resp.Request.URL, anotherBrowser)
		}
		th.assertUntouched(ctx, t, id)
	})
}

// TestSignIn_cookieOnlyTheHostSets proves the sign-in's cookie, under an https issuer, is one
// that only the host itself can set in a browser: __Host-persona-signin-<request id>,
// Secure, for the path "/" and with no Domain. A cookie of the plain name, which a page of
// another host of the same site can set, starts nothing, and the cookie under the host's
// own name still lets the starting browser pick. Under an http issuer, where no browser
// takes the prefix, the cookie keeps its plain name and the issuer's path: Go's cookie jar
// ignores the prefix's rules, so no other test would see a prefix put there.
func TestSignIn_cookieOnlyTheHostSets(t *testing.T) {
	t.Parallel()

	t.Run("an https issuer", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()
		th := newSecureHost(ctx, t)
		th.mustRegister(ctx, t)
		id, set := th.startByHand(ctx, t)
		want := "__Host-persona-signin-" + id
		if set.Name != want || set.Path != "/" || !set.Secure || set.Domain != "" || !set.HttpOnly || set.SameSite != http.SameSiteLaxMode {
			t.Errorf("the sign-in's cookie is %s, want %s with Path=/, Secure, no Domain, HttpOnly and SameSite=Lax", set, want)
		}

		planted := th.browser(t)
		planted.signInToHost(ctx, th, "u-pat")
		planted.setCookie(th, &http.Cookie{Name: "persona-signin-" + id, Value: set.Value, Path: "/"})
		if resp, page := planted.get(ctx, th.issuer+"/pick/"+id); resp.StatusCode != http.StatusForbidden || !strings.Contains(page, anotherBrowser) {
			t.Errorf("the picker answered a browser holding the plain name with %d at %s, want 403 saying %q", resp.StatusCode, resp.Request.URL, anotherBrowser)
		}
		th.assertUntouched(ctx, t, id)

		starting := th.browser(t)
		starting.signInToHost(ctx, th, "u-pat")
		starting.setCookie(th, &http.Cookie{Name: set.Name, Value: set.Value, Path: "/", Secure: true})
		if resp, page := starting.get(ctx, th.issuer+"/pick/"+id); resp.StatusCode != http.StatusOK || !strings.Contains(page, "Cadet Example") {
			t.Errorf("the picker answered the browser holding the host's cookie with %d at %s, want the cast; page:\n%s", resp.StatusCode, resp.Request.URL, page)
		}
	})

	t.Run("an http issuer", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()
		th := newTestHost(ctx, t)
		th.mustRegister(ctx, t)
		id, set := th.startByHand(ctx, t)
		if want := "persona-signin-" + id; set.Name != want || set.Path != "/persona" || set.Secure {
			t.Errorf("the sign-in's cookie is %s, want %s with Path=/persona and not Secure", set, want)
		}
	})
}

// TestSignIn_onlyTheS256Proof proves a sign-in that sends no code challenge, or asks for the
// plain PKCE proof, by name or by naming no method beside its challenge, is sent back to the
// application with invalid_request at once: no sign-in request is stored and no cookie is
// set.
func TestSignIn_onlyTheS256Proof(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	th := newTestHost(ctx, t)
	th.mustRegister(ctx, t)

	const challenge = "a-verifier-sent-as-it-is-with-no-hash-of-it-at-all"
	for name, proof := range map[string]url.Values{
		"the plain method": {"code_challenge": {challenge}, "code_challenge_method": {"plain"}},
		"no method":        {"code_challenge": {challenge}},
		"no challenge":     {},
	} {
		q := url.Values{
			"client_id": {clientID}, "redirect_uri": {appCallback}, "response_type": {"code"}, "scope": {"openid profile"},
			"state": {"s1"}, "nonce": {"n1"},
		}
		maps.Copy(q, proof)
		b := th.browser(t)
		b.signInToHost(ctx, th, "u-pat")
		resp, _ := b.get(ctx, th.issuer+"/authorize?"+q.Encode())
		loc, err := resp.Location()
		if resp.StatusCode != http.StatusFound || err != nil || loc.Host != appCallbackHost || loc.Query().Get("error") != "invalid_request" || loc.Query().Has("code") {
			t.Errorf("%s: the authorize request ended with %d at %s, want a redirect to the application with invalid_request and no code", name, resp.StatusCode, resp.Request.URL)
		}
		for _, ck := range resp.Cookies() {
			if strings.Contains(ck.Name, "persona-signin-") {
				t.Errorf("%s: the refused sign-in set the cookie %s, want none", name, ck.Name)
			}
		}
	}
	if n := count(ctx, t, th.db, "SELECT COUNT(*) FROM PersonaRequests"); n != 0 {
		t.Errorf("the refused sign-ins stored %d requests, want none", n)
	}
}

// failingRequests is a store whose read of a sign-in request fails.
type failingRequests struct {
	persona.Store
}

func (failingRequests) Request(context.Context, string) (*persona.Request, error) {
	return nil, errors.New("the database said something of its own")
}

// TestCallback_saysNothingOfTheCause proves the provider's callback, which writes its error
// to the browser whole, tells the browser nothing of a failure's cause: a store that fails
// to read the request gets a plain sentence, and an unknown request the sentence that says
// to start again.
func TestCallback_saysNothingOfTheCause(t *testing.T) {
	t.Parallel()

	t.Run("the store fails", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()
		client := newDatabase(ctx, t)
		th := newHostOn(ctx, t, client, failingRequests{Store: spannerstore.New(client, secrets)})
		if th == nil {
			t.FailNow()
		}
		status, body := th.call(ctx, t, http.MethodGet, th.issuer+"/authorize/callback?id=anything", "", nil)
		if status != http.StatusBadRequest || !strings.Contains(body, "the sign-in request could not be read") {
			t.Errorf("the callback answered %d %q, want 400 saying the sign-in request could not be read", status, body)
		}
		for _, cause := range []string{"something of its own", "persona.Store", "Parent="} {
			if strings.Contains(body, cause) {
				t.Errorf("the callback's answer %q holds %q, want no word of the cause", body, cause)
			}
		}
	})

	t.Run("the request is unknown", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()
		th := newTestHost(ctx, t)
		status, body := th.call(ctx, t, http.MethodGet, th.issuer+"/authorize/callback?id="+uuid.Must(uuid.NewV4()).String(), "", nil)
		if status != http.StatusBadRequest || !strings.Contains(body, "unknown or has expired") || strings.Contains(body, "Parent=") {
			t.Errorf("the callback answered %d %q, want 400 saying the request is unknown or has expired, with no word of the cause", status, body)
		}
	})
}

// TestSignIn_accessTokenForm proves the access token's form and key: the userinfo endpoint
// answers a token in the authenticated form (AES-256-GCM) under the key derived from the
// first signing key's PKCS #8 bytes with HKDF-SHA256, salt impulse-persona-v1 and label
// persona/token-key, and refuses the same token in the unauthenticated form (AES-CFB) under
// the same key.
func TestSignIn_accessTokenForm(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	th := newTestHost(ctx, t)
	th.mustRegister(ctx, t)
	b := th.browser(t)
	b.signInToHost(ctx, th, "u-pat")
	issued := accessTokenOf(ctx, t, th, getCode(ctx, t, th, b))
	endpoint := th.userinfoEndpoint(ctx, t)
	if status, _ := th.call(ctx, t, http.MethodGet, endpoint, issued, nil); status != http.StatusOK {
		t.Fatalf("the userinfo endpoint answered the issued token with %d, want 200", status)
	}

	var tokenID, subject string
	if err := th.db.Single().Query(ctx, spanner.NewStatement("SELECT Id, Subject FROM PersonaTokens")).Do(func(r *spanner.Row) error {
		return r.Columns(&tokenID, &subject)
	}); err != nil || tokenID == "" {
		t.Fatalf("reading the issued token's row: %q, %v", tokenID, err)
	}
	keys, err := spannerstore.New(th.db, secrets).SigningKeys(ctx)
	if err != nil || len(keys) == 0 {
		t.Fatalf("SigningKeys() = %d keys, %v; want the first key", len(keys), err)
	}
	first := keys[len(keys)-1]
	der, err := x509.MarshalPKCS8PrivateKey(first.Key)
	if err != nil {
		t.Fatalf("x509.MarshalPKCS8PrivateKey() error = %v", err)
	}
	derived, err := hkdf.Key(sha256.New, der, []byte("impulse-persona-v1"), "persona/token-key", 32)
	if err != nil {
		t.Fatalf("hkdf.Key() error = %v", err)
	}
	key := [32]byte(derived)

	sealed, err := op.NewAES256GCMCrypto(key, first.ID).Encrypt(tokenID + ":" + subject)
	if err != nil {
		t.Fatalf("Encrypt() in the authenticated form error = %v", err)
	}
	status, answer := th.call(ctx, t, http.MethodGet, endpoint, sealed, nil)
	var info claims
	_ = json.Unmarshal([]byte(answer), &info)
	if status != http.StatusOK || info.Subject != "cadet" {
		t.Errorf("the userinfo endpoint answered the token sealed under the derived key with %d and subject %q, want 200 and cadet", status, info.Subject)
	}

	plain, err := op.NewAESCrypto(key).Encrypt(tokenID + ":" + subject)
	if err != nil {
		t.Fatalf("Encrypt() in the unauthenticated form error = %v", err)
	}
	if status, _ := th.call(ctx, t, http.MethodGet, endpoint, plain, nil); status == http.StatusOK {
		t.Errorf("the userinfo endpoint answered the token in the unauthenticated form with %d, want a refusal", status)
	}
}

// TestSigningKeys_size proves the service makes its signing keys at RSA 3072 bits: the first
// key, made when the service starts on a store that holds none, and the key a rotation adds.
func TestSigningKeys_size(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	th := newTestHost(ctx, t)
	store := spannerstore.New(th.db, secrets)

	for _, step := range []struct {
		when   string
		rotate bool
		keys   int
	}{
		{when: "once the service started", keys: 1},
		{when: "after a rotation", rotate: true, keys: 2},
	} {
		if step.rotate {
			if err := th.svc.RotateSigningKey(ctx); err != nil {
				t.Fatalf("Service.RotateSigningKey() error = %v", err)
			}
		}
		keys, err := store.SigningKeys(ctx)
		if err != nil || len(keys) != step.keys {
			t.Fatalf("%s: SigningKeys() = %d keys, %v; want %d", step.when, len(keys), err, step.keys)
		}
		for _, k := range keys {
			if bits := k.Key.N.BitLen(); bits != 3072 {
				t.Errorf("%s: the signing key %s is %d bits, want 3072", step.when, k.ID, bits)
			}
		}
	}
}
