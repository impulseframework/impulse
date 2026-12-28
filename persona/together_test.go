//go:build !skipAuth

// These tests use the test host of persona_test.go, which builds only without the
// skipAuth tag (see there).

package persona_test

// Requests that arrive at the same moment: two exchanges of one code, two instances that
// start together on an empty store. A gate in front of the store holds the callers until all
// have arrived, so they reach the store's decision together. Nothing here prints a code, a
// token or a key: only statuses, the OAuth error names and counts.

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cloud.google.com/go/spanner"
	"github.com/gofrs/uuid/v5"
	"github.com/impulseframework/impulse/persona"
	"github.com/impulseframework/impulse/persona/spannerstore"
)

// gate holds its callers until n have arrived, or a timeout passes.
type gate struct {
	n       int
	mu      sync.Mutex
	arrived int
	open    chan struct{}
	timeout atomic.Int32
}

func newGate(n int) *gate {
	return &gate{n: n, open: make(chan struct{})}
}

// wait holds the caller until n callers have arrived, or counts a timeout.
func (g *gate) wait() {
	g.mu.Lock()
	g.arrived++
	if g.arrived == g.n {
		close(g.open)
	}
	g.mu.Unlock()

	select {
	case <-g.open:
	case <-time.After(15 * time.Second):
		g.timeout.Add(1)
	}
}

// gatedStore is the Spanner store with a gate in front of DeleteRequest and
// AddFirstSigningKey, so their callers reach the decision together.
type gatedStore struct {
	*spannerstore.Store
	deleteGate   atomic.Pointer[gate]
	firstKeyGate atomic.Pointer[gate]
	deletes      atomic.Int32
}

func (s *gatedStore) DeleteRequest(ctx context.Context, id string) error {
	s.deletes.Add(1)
	if g := s.deleteGate.Load(); g != nil {
		g.wait()
	}

	return s.Store.DeleteRequest(ctx, id) //nolint:wrapcheck // the store's own error is what the provider reads
}

func (s *gatedStore) AddFirstSigningKey(ctx context.Context, key *persona.SigningKey) error {
	if g := s.firstKeyGate.Load(); g != nil {
		g.wait()
	}

	return s.Store.AddFirstSigningKey(ctx, key) //nolint:wrapcheck // the store's own error is what the service reads
}

// noKeyStore is the Spanner store with a SigningKeys that always answers an empty list,
// also after a first key was added.
type noKeyStore struct {
	*spannerstore.Store
}

func (noKeyStore) SigningKeys(context.Context) ([]*persona.SigningKey, error) {
	return []*persona.SigningKey{}, nil
}

// grant is one code with its verifier.
type grant struct {
	code, verifier string
}

// getCode walks the hinted sign-in to the application's callback and returns the code.
func getCode(ctx context.Context, t *testing.T, th *testHost, b *browser) grant {
	t.Helper()

	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	verifier := base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"client_id": {clientID}, "redirect_uri": {appCallback}, "response_type": {"code"}, "scope": {"openid profile"},
		"state": {"s1"}, "nonce": {"n1"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
		"login_hint": {"cadet"},
	}
	resp, _ := b.get(ctx, th.issuer+"/authorize?"+q.Encode())
	loc := redirectedTo(t, resp)

	return grant{code: loc.Query().Get("code"), verifier: verifier}
}

// outcome is what one exchange got: the status, the OAuth error, whether tokens came, and
// the ID token's key ID.
type outcome struct {
	status      int
	oauthError  string
	accessToken bool
	idToken     bool
	kid         string
}

// postCode posts a code to the token endpoint, the form changed by mutate when it is not nil,
// and returns the status and the decoded answer; -1 and an error name when no answer came.
func postCode(ctx context.Context, th *testHost, g grant, mutate func(url.Values)) (status int, body map[string]any) {
	form := url.Values{"grant_type": {"authorization_code"}, "code": {g.code}, "redirect_uri": {appCallback}, "client_id": {clientID}, "code_verifier": {g.verifier}}
	if mutate != nil {
		mutate(form)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, th.issuer+"/oauth/token", strings.NewReader(form.Encode()))
	if err != nil {
		return -1, map[string]any{"error": "request"}
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return -1, map[string]any{"error": "transport"}
	}
	defer func() { _ = resp.Body.Close() }()

	_ = json.NewDecoder(resp.Body).Decode(&body)

	return resp.StatusCode, body
}

// exchange posts a code to the token endpoint, the form changed by mutate when it is not nil,
// and says what came back without the tokens themselves.
func exchange(ctx context.Context, th *testHost, g grant, mutate func(url.Values)) outcome {
	status, body := postCode(ctx, th, g, mutate)
	o := outcome{status: status}
	if e, ok := body["error"].(string); ok {
		o.oauthError = e
	}
	if a, ok := body["access_token"].(string); ok && a != "" {
		o.accessToken = true
	}
	if id, ok := body["id_token"].(string); ok && id != "" {
		o.idToken = true
		o.kid = keyID(id)
	}

	return o
}

// accessTokenOf exchanges a code and returns the access token, which the test holds in memory
// for its next request and never prints.
func accessTokenOf(ctx context.Context, t *testing.T, th *testHost, g grant) string {
	t.Helper()

	status, body := postCode(ctx, th, g, nil)
	token, _ := body["access_token"].(string)
	if status != http.StatusOK || token == "" {
		t.Fatalf("the exchange answered %d with error %v, want an access token", status, body["error"])
	}

	return token
}

// signedKeyID signs in at a host as the persona cadet and returns the key ID its ID token
// carries.
func signedKeyID(ctx context.Context, t *testing.T, th *testHost) string {
	t.Helper()

	b := th.browser(t)
	b.signInToHost(ctx, th, "u-pat")
	o := exchange(ctx, th, getCode(ctx, t, th, b), nil)
	if o.status != http.StatusOK || o.kid == "" {
		t.Fatalf("the exchange = %+v, want an ID token with a key ID", o)
	}

	return o.kid
}

// keyID is the key ID in a token's header.
func keyID(token string) string {
	header, err := base64.RawURLEncoding.DecodeString(strings.SplitN(token, ".", 2)[0])
	if err != nil {
		return ""
	}
	var h struct {
		Kid string `json:"kid"`
	}
	_ = json.Unmarshal(header, &h)

	return h.Kid
}

// count is the number a query that counts rows returns.
func count(ctx context.Context, t *testing.T, client *spanner.Client, sql string) int64 {
	t.Helper()

	iter := client.Single().Query(ctx, spanner.Statement{SQL: sql})
	defer iter.Stop()
	row, err := iter.Next()
	if err != nil {
		t.Fatalf("spanner.RowIterator.Next() error = %v", err)
	}
	var n int64
	if err := row.Columns(&n); err != nil {
		t.Fatalf("spanner.Row.Columns() error = %v", err)
	}

	return n
}

// winners sorts outcomes into exchanges that got both tokens, refusals with invalid_grant and
// no token, and anything else.
func winners(outs []outcome) (won, refused int, other []outcome) {
	for _, o := range outs {
		switch {
		case o.status == http.StatusOK && o.accessToken && o.idToken:
			won++
		case o.status == http.StatusBadRequest && o.oauthError == "invalid_grant" && !o.accessToken && !o.idToken:
			refused++
		default:
			other = append(other, o)
		}
	}

	return won, refused, other
}

// TestSignIn_oneCodeTwoExchanges holds two exchanges of one code at the store's
// DeleteRequest until both have arrived, past every check and with their tokens made: one
// leaves with tokens, the other is refused with neither, and so is a third afterwards.
func TestSignIn_oneCodeTwoExchanges(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	client := newDatabase(ctx, t)
	store := &gatedStore{Store: spannerstore.New(client, secrets)}
	th := newHostOn(ctx, t, client, store)
	if th == nil {
		t.FailNow()
	}
	th.mustRegister(ctx, t)
	b := th.browser(t)
	b.signInToHost(ctx, th, "u-pat")
	g := getCode(ctx, t, th, b)

	gt := newGate(2)
	store.deleteGate.Store(gt)
	outs := make([]outcome, 2)
	var wg sync.WaitGroup
	for i := range outs {
		wg.Go(func() { outs[i] = exchange(ctx, th, g, nil) })
	}
	wg.Wait()
	store.deleteGate.Store(nil)

	if n := gt.timeout.Load(); n != 0 {
		t.Errorf("%d of the two exchanges did not reach DeleteRequest together", n)
	}
	if won, refused, other := winners(outs); won != 1 || refused != 1 || len(other) != 0 {
		t.Errorf("exchanges: %d with tokens, %d refused with invalid_grant, others %+v; want one and one", won, refused, other)
	}
	if o := exchange(ctx, th, g, nil); o.status != http.StatusBadRequest || o.oauthError != "invalid_grant" || o.accessToken || o.idToken {
		t.Errorf("a later exchange = %+v, want invalid_grant and no token", o)
	}
}

// TestSignIn_ownFailuresKeepTheCode: an exchange refused for its own fault never uses the
// code up; the good exchange after them gets its tokens.
func TestSignIn_ownFailuresKeepTheCode(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	client := newDatabase(ctx, t)
	store := &gatedStore{Store: spannerstore.New(client, secrets)}
	th := newHostOn(ctx, t, client, store)
	if th == nil {
		t.FailNow()
	}
	th.mustRegister(ctx, t)
	b := th.browser(t)
	b.signInToHost(ctx, th, "u-pat")
	g := getCode(ctx, t, th, b)

	failures := []struct {
		name   string
		mutate func(url.Values)
	}{
		{name: "a wrong verifier", mutate: func(f url.Values) { f.Set("code_verifier", strings.Repeat("a", 43)) }},
		{name: "a wrong redirect address", mutate: func(f url.Values) { f.Set("redirect_uri", "https://"+appCallbackHost+"/other") }},
		{name: "an unknown client", mutate: func(f url.Values) { f.Set("client_id", "nobody-tst") }},
	}
	for _, failure := range failures {
		if o := exchange(ctx, th, g, failure.mutate); o.status == http.StatusOK || o.accessToken || o.idToken {
			t.Errorf("an exchange with %s = %+v, want a refusal", failure.name, o)
		}
	}
	if n := store.deletes.Load(); n != 0 {
		t.Errorf("the refused exchanges called DeleteRequest %d times, want 0", n)
	}
	if o := exchange(ctx, th, g, nil); o.status != http.StatusOK || !o.accessToken || !o.idToken {
		t.Errorf("the good exchange after the refusals = %+v, want both tokens", o)
	}
}

// TestSignIn_firstKeyOnce starts two instances on one empty store, each held at
// AddFirstSigningKey until both have arrived: the store keeps one key, and both instances
// publish it and sign with it. A round shows a broken rule only when both instances look
// before either inserts, which the gate makes likely and cannot make certain, so there are
// three.
func TestSignIn_firstKeyOnce(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	for range 3 {
		t.Run("round", func(t *testing.T) {
			t.Parallel()

			client := newDatabase(ctx, t)
			gt := newGate(2)
			stores := []*gatedStore{{Store: spannerstore.New(client, secrets)}, {Store: spannerstore.New(client, secrets)}}
			for _, s := range stores {
				s.firstKeyGate.Store(gt)
			}
			hosts := make([]*testHost, 2)
			var wg sync.WaitGroup
			for i := range hosts {
				wg.Go(func() { hosts[i] = newHostOn(ctx, t, client, stores[i]) })
			}
			wg.Wait()
			if t.Failed() {
				t.FailNow()
			}

			if n := gt.timeout.Load(); n != 0 {
				t.Errorf("%d of the two instances did not reach AddFirstSigningKey together", n)
			}
			if n := count(ctx, t, client, "SELECT COUNT(*) FROM PersonaKeys"); n != 1 {
				t.Errorf("the store holds %d keys, want 1", n)
			}
			hosts[0].mustRegister(ctx, t)
			kids := make([]string, len(hosts))
			for i, th := range hosts {
				if n := th.keyCount(ctx, t); n != 1 {
					t.Errorf("instance %d publishes %d keys, want 1", i, n)
				}
				b := th.browser(t)
				b.signInToHost(ctx, th, "u-pat")
				o := exchange(ctx, th, getCode(ctx, t, th, b), nil)
				if o.status != http.StatusOK || !o.idToken {
					t.Fatalf("the exchange at instance %d = %+v, want tokens", i, o)
				}
				kids[i] = o.kid
			}
			if kids[0] == "" || kids[0] != kids[1] {
				t.Errorf("the two instances' ID tokens carry different key IDs")
			}

			if err := hosts[1].svc.RotateSigningKey(ctx); err != nil {
				t.Fatalf("Service.RotateSigningKey() error = %v", err)
			}
			if n := count(ctx, t, client, "SELECT COUNT(*) FROM PersonaKeys"); n != 2 {
				t.Errorf("the store holds %d keys after a rotation, want 2", n)
			}
			if n := hosts[1].keyCount(ctx, t); n != 2 {
				t.Errorf("the rotating instance publishes %d keys, want 2", n)
			}
		})
	}
}

// TestSignIn_tokensReadAcrossARotation: an instance started after a key rotation answers an
// access token an instance started before it issued.
func TestSignIn_tokensReadAcrossARotation(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	client := newDatabase(ctx, t)

	hostA := newHostOn(ctx, t, client, spannerstore.New(client, secrets))
	if hostA == nil {
		t.FailNow()
	}
	hostA.mustRegister(ctx, t)
	b := hostA.browser(t)
	b.signInToHost(ctx, hostA, "u-pat")
	token := accessTokenOf(ctx, t, hostA, getCode(ctx, t, hostA, b))
	// A's clock goes back an hour before it rotates, so the rotated key is stamped before
	// the first: the first key is the store's, not the clock's.
	hostA.clock.Advance(-time.Hour)
	if err := hostA.svc.RotateSigningKey(ctx); err != nil {
		t.Fatalf("Service.RotateSigningKey() error = %v", err)
	}

	hostB := newHostOn(ctx, t, client, spannerstore.New(client, secrets))
	if hostB == nil {
		t.FailNow()
	}
	status, answer := hostB.call(ctx, t, http.MethodGet, hostB.userinfoEndpoint(ctx, t), token, nil)
	var info claims
	_ = json.Unmarshal([]byte(answer), &info)
	if status != http.StatusOK || info.Subject != "cadet" {
		t.Errorf("instance B's userinfo answered A's access token with %d and subject %q, want 200 and cadet", status, info.Subject)
	}
}

// TestSignIn_rotatedKeySignsOncePublished: two instances A and B on one store, B's clock
// forty seconds ahead of A's throughout. A rotated key signs at an instance once that
// instance has itself held it for longer than the key cache's lifetime; until then the older
// key signs. An instance that has just started signs with the first key.
func TestSignIn_rotatedKeySignsOncePublished(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	client := newDatabase(ctx, t)
	hosts := map[string]*testHost{}
	for _, name := range []string{"A", "B"} {
		if hosts[name] = newHostOn(ctx, t, client, spannerstore.New(client, secrets)); hosts[name] == nil {
			t.FailNow()
		}
	}
	hostA, hostB := hosts["A"], hosts["B"]
	hostB.clock.Advance(40 * time.Second)
	hostA.mustRegister(ctx, t)
	advance := func(d time.Duration) {
		for _, th := range hosts {
			th.clock.Advance(d)
		}
	}

	// (a) A minute on, each signs with the one key.
	advance(61 * time.Second)
	first := signedKeyID(ctx, t, hostA)
	if kid := signedKeyID(ctx, t, hostB); kid != first {
		t.Errorf("(a) A and B sign with different keys")
	}

	// (b) A rotates. At once, A signs with a key B publishes, not the rotated one.
	if err := hostA.svc.RotateSigningKey(ctx); err != nil {
		t.Fatalf("Service.RotateSigningKey() error = %v", err)
	}
	rotated := ""
	for _, id := range hostA.keyIDs(ctx, t) {
		if id != first {
			rotated = id
		}
	}
	if rotated == "" {
		t.Fatalf("(b) A does not publish the key it rotated in")
	}
	kidA := signedKeyID(ctx, t, hostA)
	if kidA == rotated {
		t.Errorf("(b) A signs with the rotated key at once after its rotation")
	}
	if !slices.Contains(hostB.keyIDs(ctx, t), kidA) {
		t.Errorf("(b) A signs at once after its rotation with a key B does not publish")
	}

	// (c) A minute on, A signs with the rotated key, which B publishes. B, which has only now
	// read it, signs with a key A publishes, not the rotated one.
	advance(61 * time.Second)
	if kidA = signedKeyID(ctx, t, hostA); kidA != rotated {
		t.Errorf("(c) A does not sign with the rotated key a minute after it read it")
	}
	if !slices.Contains(hostB.keyIDs(ctx, t), kidA) {
		t.Errorf("(c) A signs with a key B does not publish")
	}
	kidB := signedKeyID(ctx, t, hostB)
	if kidB == rotated {
		t.Errorf("(c) B signs with the rotated key as soon as it reads it")
	}
	if !slices.Contains(hostA.keyIDs(ctx, t), kidB) {
		t.Errorf("(c) B signs with a key A does not publish")
	}

	// (d) A minute more, B signs with the rotated key too.
	advance(61 * time.Second)
	if kidB = signedKeyID(ctx, t, hostB); kidB != rotated || !slices.Contains(hostA.keyIDs(ctx, t), kidB) {
		t.Errorf("(d) B does not sign with the rotated key a minute after it read it, or signs with a key A does not publish")
	}

	// (e) An instance E started now signs with the first key at once, which A and B publish,
	// and with the rotated key a minute later on its own clock.
	hostE := newHostOn(ctx, t, client, spannerstore.New(client, secrets))
	if hostE == nil {
		t.FailNow()
	}
	kidE := signedKeyID(ctx, t, hostE)
	if kidE != first || !slices.Contains(hostA.keyIDs(ctx, t), kidE) || !slices.Contains(hostB.keyIDs(ctx, t), kidE) {
		t.Errorf("(e) E, just started, does not sign with the first key, or signs with a key A or B does not publish")
	}
	hostE.clock.Advance(61 * time.Second)
	if kidE = signedKeyID(ctx, t, hostE); kidE != rotated {
		t.Errorf("(e) E does not sign with the rotated key a minute after it started")
	}
}

// TestSignIn_firstKeyFromAFastClock: the first key is made by an instance whose clock runs
// thirty seconds ahead, and an instance with a right clock rotates ten seconds later. The
// instance that rotated signs with a key the others publish, and instances started on either
// side of the rotation read each other's access tokens.
func TestSignIn_firstKeyFromAFastClock(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	client := newDatabase(ctx, t)
	key, err := rsa.GenerateKey(rand.Reader, 3072)
	if err != nil {
		t.Fatalf("rsa.GenerateKey() error = %v", err)
	}
	id, err := uuid.NewV4()
	if err != nil {
		t.Fatalf("uuid.NewV4() error = %v", err)
	}
	first := &persona.SigningKey{ID: id.String(), Key: key, CreatedAt: time.Now().Add(30 * time.Second)}
	if err := spannerstore.New(client, secrets).AddFirstSigningKey(ctx, first); err != nil {
		t.Fatalf("Store.AddFirstSigningKey() error = %v", err)
	}

	hostA := newHostOn(ctx, t, client, spannerstore.New(client, secrets))
	hostC := newHostOn(ctx, t, client, spannerstore.New(client, secrets))
	if hostA == nil || hostC == nil {
		t.FailNow()
	}
	hostA.mustRegister(ctx, t)
	bA := hostA.browser(t)
	bA.signInToHost(ctx, hostA, "u-pat")
	tokenA := accessTokenOf(ctx, t, hostA, getCode(ctx, t, hostA, bA))

	for _, th := range []*testHost{hostA, hostC} {
		th.clock.Advance(10 * time.Second)
	}
	if err := hostA.svc.RotateSigningKey(ctx); err != nil {
		t.Fatalf("Service.RotateSigningKey() error = %v", err)
	}
	if kid := signedKeyID(ctx, t, hostA); !slices.Contains(hostC.keyIDs(ctx, t), kid) {
		t.Errorf("after its rotation, A signs with a key C does not publish")
	}

	hostD := newHostOn(ctx, t, client, spannerstore.New(client, secrets))
	if hostD == nil {
		t.FailNow()
	}
	if status, _ := hostD.call(ctx, t, http.MethodGet, hostD.userinfoEndpoint(ctx, t), tokenA, nil); status != http.StatusOK {
		t.Errorf("D, started after the rotation, answered A's access token with %d, want 200", status)
	}
	bD := hostD.browser(t)
	bD.signInToHost(ctx, hostD, "u-pat")
	tokenD := accessTokenOf(ctx, t, hostD, getCode(ctx, t, hostD, bD))
	statusA, _ := hostA.call(ctx, t, http.MethodGet, hostA.userinfoEndpoint(ctx, t), tokenD, nil)
	statusC, _ := hostC.call(ctx, t, http.MethodGet, hostC.userinfoEndpoint(ctx, t), tokenD, nil)
	if statusA != http.StatusOK || statusC != http.StatusOK {
		t.Errorf("A and C answered D's access token with %d and %d, want 200 and 200", statusA, statusC)
	}
}

// TestSignIn_rotationFromASlowClock: an instance S whose clock runs three minutes behind
// rotates a minute after an instance A with a right clock did. Once each has held the key S
// added for longer than the key cache's lifetime, both sign with it.
func TestSignIn_rotationFromASlowClock(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	client := newDatabase(ctx, t)
	hostA := newHostOn(ctx, t, client, spannerstore.New(client, secrets))
	hostS := newHostOn(ctx, t, client, spannerstore.New(client, secrets))
	if hostA == nil || hostS == nil {
		t.FailNow()
	}
	hostS.clock.Advance(-3 * time.Minute)
	hostA.mustRegister(ctx, t)
	advance := func(d time.Duration) {
		hostA.clock.Advance(d)
		hostS.clock.Advance(d)
	}

	advance(10 * time.Minute)
	if err := hostA.svc.RotateSigningKey(ctx); err != nil {
		t.Fatalf("A: Service.RotateSigningKey() error = %v", err)
	}
	afterA := hostA.keyIDs(ctx, t)
	advance(time.Minute)
	if err := hostS.svc.RotateSigningKey(ctx); err != nil {
		t.Fatalf("S: Service.RotateSigningKey() error = %v", err)
	}
	sKey := ""
	for _, id := range hostS.keyIDs(ctx, t) {
		if !slices.Contains(afterA, id) {
			sKey = id
		}
	}
	if sKey == "" {
		t.Fatalf("S does not publish the key it rotated in")
	}

	advance(61 * time.Second)
	for name, th := range map[string]*testHost{"A": hostA, "S": hostS} {
		if !slices.Contains(th.keyIDs(ctx, t), sKey) {
			t.Errorf("%s does not publish the key S added a minute after S added it", name)
		}
	}
	advance(61 * time.Second)
	if kidA, kidS := signedKeyID(ctx, t, hostA), signedKeyID(ctx, t, hostS); kidA != sKey || kidS != sKey {
		t.Errorf("A signs with the key S added %v, S signs with it %v; want both", kidA == sKey, kidS == sKey)
	}
}

// TestNew_storeThatReturnsNoKey: a store that answers no signing key after the first was
// added is refused when the service starts.
func TestNew_storeThatReturnsNoKey(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	client := newDatabase(ctx, t)
	host := &fakeHost{apps: map[string]*persona.Application{}, deny: map[string]bool{}}
	issuer := "http://127.0.0.1/persona"
	_, err := persona.New(ctx, host, noKeyStore{spannerstore.New(client, secrets)}, &persona.Config{
		Issuer: issuer, Actor: actorFromContext, LoginURL: "/login", Deployers: fakeDeployers{issuer: issuer}, AllowInsecureIssuer: true,
	})
	if err == nil || !strings.Contains(err.Error(), "returned no key") {
		t.Errorf("persona.New() error = %v, want one that says the store returned no key", err)
	}
}
