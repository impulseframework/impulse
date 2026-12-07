package oidc

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-playground/errors/v5"
	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse/session/internal/oidctest"
	"github.com/impulseframework/impulse/session/mock/mock_signin"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/signin"
	"go.uber.org/mock/gomock"
)

const (
	issuer      = "https://id.example.com"
	redirectURL = "https://app.example.com/api/user/gateway/callback"
)

// fakeCore stands in for the Auth: it keeps the registration SignIn asks for, so a test
// reads what was registered and builds the method itself.
type fakeCore struct {
	reg *signin.Registration[struct{}]
}

func (c *fakeCore) RegisterExternal(reg *signin.Registration[struct{}]) signin.Handlers {
	c.reg = reg

	return signin.Handlers{}
}

// fakeAuthenticator answers the round trip from memory: it records the login options
// it was asked for, and its callback produces the claims the test gives it.
type fakeAuthenticator struct {
	options signin.LoginOptions
	claims  map[string]any
}

func (f *fakeAuthenticator) AuthCodeURL(_ context.Context, _ http.ResponseWriter, returnURL string, options signin.LoginOptions) (string, error) {
	f.options = options

	return issuer + "/authorize?return=" + returnURL, nil
}

func (f *fakeAuthenticator) Verify(_ context.Context, _ http.ResponseWriter, _ *http.Request, claims any) (string, error) {
	raw, err := json.Marshal(f.claims)
	if err != nil {
		return "", errors.Wrap(err, "json.Marshal()")
	}
	if err := json.Unmarshal(raw, claims); err != nil {
		return "", errors.Wrap(err, "json.Unmarshal()")
	}

	return "/home", nil
}

func (*fakeAuthenticator) LoginURL() string { return "/login" }

func baseConfig(authn Authenticator) *Config {
	return &Config{Issuer: issuer, ClientID: "lanterns", RedirectURL: redirectURL, RoleSync: signin.DisableRoleSync(), Authenticator: authn}
}

// register registers cfg on a fake core under "gateway" and returns the registration.
func register(t *testing.T, rule AccountRule[struct{}], cfg *Config) *signin.Registration[struct{}] {
	t.Helper()

	core := &fakeCore{}
	SignIn[struct{}](core, "gateway", rule, cfg)
	if core.reg == nil {
		t.Fatal("SignIn() registered nothing")
	}

	return core.reg
}

// build registers cfg and builds its method, as the core does at registration.
func build(t *testing.T, cfg *Config) *signin.Method {
	t.Helper()

	reg := register(t, nil, cfg)
	if reg.Err != nil {
		t.Fatalf("registration refused: %v", reg.Err)
	}
	m, err := reg.Build(oidctest.NewCookieClient(t).ForRegistration("gateway"))
	if err != nil {
		t.Fatalf("Registration.Build() error = %v", err)
	}

	return m
}

func claimsOf(t *testing.T, c map[string]any) json.RawMessage {
	t.Helper()

	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}

	return raw
}

// TestSignIn_registration proves what SignIn asks the core to register: the method, the
// issuer, no front-channel logout, and no account rule unless the application gave one,
// which leaves a person with no account to the library's standard rule.
func TestSignIn_registration(t *testing.T) {
	t.Parallel()

	reg := register(t, nil, baseConfig(nil))
	if reg.Err != nil {
		t.Fatalf("registration refused: %v", reg.Err)
	}
	if reg.Name != "gateway" || reg.Method != sessioninfo.MethodOIDC || reg.AccountRule != nil || reg.FrontChannelLogout {
		t.Errorf("registration = {Name %q, Method %q, AccountRule nil %v, FrontChannelLogout %v}", reg.Name, reg.Method, reg.AccountRule == nil, reg.FrontChannelLogout)
	}
	if only, ok := reg.Issuers.Only(); !ok || only != issuer || !reg.Issuers.Contains(issuer) || reg.Issuers.Contains("https://other.example.com") {
		t.Errorf("Issuers = %v, want exactly %q", reg.Issuers, issuer)
	}
}

// TestAudienceOf proves how wide a registration says it is, for the page where it is
// opened to sign-up: the provider is the one organization, by the application's name
// for it or the host of its issuer.
func TestAudienceOf(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		connection string
		want       string
	}{
		{name: "the host of the issuer when the application names no connection", want: "anyone with an account at id.example.com"},
		{name: "the application's name for the provider", connection: "Lakeside", want: "anyone with an account at Lakeside"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := baseConfig(nil)
			cfg.Connection = tt.connection

			got := audienceOf(cfg)

			if got.Words() != tt.want || !got.Limited() {
				t.Errorf("audienceOf() = %q (limited %v), want %q, limited to the provider", got.Words(), got.Limited(), tt.want)
			}
		})
	}
}

// TestMethod_AdmitsConnection proves the method says which links are its own: the ones
// that carry the registration's connection, the issuer unless the configuration names
// one, so a link left by another provider's registration is not taken for one this
// registration signs in.
func TestMethod_AdmitsConnection(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		connection string
		linked     string
		want       bool
	}{
		{name: "the registration's own connection, the issuer by default", linked: issuer, want: true},
		{name: "another registration's connection", linked: "okta"},
		{name: "no connection", linked: ""},
		{name: "the connection the configuration names", connection: "lanterns-idp", linked: "lanterns-idp", want: true},
		{name: "the issuer, once the configuration names a connection", connection: "lanterns-idp", linked: issuer},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := baseConfig(&fakeAuthenticator{})
			cfg.Connection = tt.connection
			m := build(t, cfg)
			if m.AdmitsConnection == nil {
				t.Fatal("AdmitsConnection = nil, want the method to tell its links from another's")
			}
			if got := m.AdmitsConnection(tt.linked); got != tt.want {
				t.Errorf("AdmitsConnection(%q) = %v, want %v", tt.linked, got, tt.want)
			}
		})
	}
}

// TestAudienceOf_key pins what a registration's row of the sign-in methods table is
// compared by: the provider's issuer, which is the provider's alone, never the name the
// application gives it or the host its issuer is served from. An administrator opens a
// method to sign-up for the people its provider signs in then: a later release that
// points the registration at another provider under the same name, or at another issuer
// of the same host, admits other people, and the row must not count for them.
func TestAudienceOf_key(t *testing.T) {
	t.Parallel()

	registration := func(issuer, connection string) *Config {
		cfg := baseConfig(nil)
		cfg.Issuer, cfg.Connection = issuer, connection

		return cfg
	}
	tests := []struct {
		name        string
		opened, now *Config
		same        bool
	}{
		{name: "another provider under the first one's name", opened: registration("https://id.lakeside.example", "Lakeside"), now: registration("https://id.riverside.example", "Lakeside")},
		{name: "another issuer of the same host, with no name given", opened: registration("https://id.example.com/realms/lakeside", ""), now: registration("https://id.example.com/realms/riverside", "")},
		{name: "the same provider given a name", opened: registration("https://id.lakeside.example", ""), now: registration("https://id.lakeside.example", "Lakeside"), same: true},
		{name: "the same provider given another name", opened: registration("https://id.lakeside.example", "Lakeside"), now: registration("https://id.lakeside.example", "Lakeside University"), same: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			opened, now := audienceOf(tt.opened).Key(), audienceOf(tt.now).Key()
			if got := opened == now; got != tt.same {
				t.Errorf("the keys of the two registrations are equal = %v, want %v (%s, %s)", got, tt.same, opened, now)
			}
		})
	}
}

// TestMethod_ConnectionName proves the method says its provider in words a person
// knows: the application's name for it, or the host of its issuer where it gave none,
// and nothing for a link that is another registration's.
func TestMethod_ConnectionName(t *testing.T) {
	t.Parallel()

	host := audienceOf(baseConfig(&fakeAuthenticator{})).Organizations[0]
	tests := []struct {
		name       string
		connection string
		linked     string
		want       string
	}{
		{name: "the registration's own connection, the issuer by default, is the issuer's host", linked: issuer, want: host},
		{name: "the connection the configuration names is the name", connection: "lanterns-idp", linked: "lanterns-idp", want: "lanterns-idp"},
		{name: "another registration's connection has no name here", linked: "okta"},
		{name: "the issuer, once the configuration names a connection", connection: "lanterns-idp", linked: issuer},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := baseConfig(&fakeAuthenticator{})
			cfg.Connection = tt.connection
			m := build(t, cfg)
			if m.ConnectionName == nil {
				t.Fatal("ConnectionName = nil, want the method to name its provider")
			}
			if got := m.ConnectionName(tt.linked); got != tt.want {
				t.Errorf("ConnectionName(%q) = %q, want %q", tt.linked, got, tt.want)
			}
		})
	}
	if strings.Contains(host, "/") || host == issuer {
		t.Errorf("the issuer's host = %q, want the host alone, never the URL", host)
	}
}

// TestSignIn_refusals proves the misuses the registration reports at startup, each naming
// its field.
func TestSignIn_refusals(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		cfg     *Config
		wantHas string
	}{
		{name: "no issuer", cfg: &Config{ClientID: "lanterns", RoleSync: signin.DisableRoleSync()}, wantHas: "Issuer: the provider's issuer URL is required"},
		{name: "an issuer without a scheme", cfg: &Config{Issuer: "id.example.com", ClientID: "lanterns", RoleSync: signin.DisableRoleSync()}, wantHas: "Issuer: \"id.example.com\" is not an absolute http or https URL"},
		{name: "an issuer with a query", cfg: &Config{Issuer: "https://id.example.com/?tenant=1", ClientID: "lanterns", RoleSync: signin.DisableRoleSync()}, wantHas: "Issuer: \"https://id.example.com/?tenant=1\" is not an absolute http or https URL"},
		{name: "an issuer with a fragment", cfg: &Config{Issuer: "https://id.example.com/#x", ClientID: "lanterns", RoleSync: signin.DisableRoleSync()}, wantHas: "is not an absolute http or https URL"},
		{name: "no role sync slot", cfg: &Config{Issuer: issuer, ClientID: "lanterns"}, wantHas: "RoleSync"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			reg := register(t, nil, tt.cfg)
			if reg.Err == nil || !strings.Contains(reg.Err.Error(), tt.wantHas) {
				t.Errorf("registration Err = %v, want one containing %q", reg.Err, tt.wantHas)
			}
		})
	}
}

// TestSignIn_unconfigured proves that a registration the deployment does not configure is
// not made: no client ID, or, for a provider that declares seeded users, no issuer,
// whatever else the configuration holds. SignIn then returns nil and never asks the core.
func TestSignIn_unconfigured(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		cfg        *Config
		registered bool
		wantErrHas string
	}{
		{name: "a client ID and an issuer", cfg: &Config{Issuer: issuer, ClientID: "lanterns", RoleSync: signin.DisableRoleSync()}, registered: true},
		{name: "no client ID, an issuer", cfg: &Config{Issuer: issuer, RoleSync: signin.DisableRoleSync()}},
		{name: "no client ID, no issuer, no role sync slot", cfg: &Config{}},
		{name: "a nil configuration", cfg: nil},
		{name: "a client ID, no issuer", cfg: &Config{ClientID: "lanterns", RoleSync: signin.DisableRoleSync()}, registered: true, wantErrHas: "Issuer: the provider's issuer URL is required"},
		{name: "seeded users, an issuer, no client ID", cfg: &Config{Issuer: issuer, SeededUsers: true, RoleSync: signin.DisableRoleSync()}, registered: true},
		{name: "seeded users, no issuer, a client ID", cfg: &Config{ClientID: "lanterns", SeededUsers: true, RoleSync: signin.DisableRoleSync()}},
		{name: "seeded users, no issuer, no client ID", cfg: &Config{SeededUsers: true, RoleSync: signin.DisableRoleSync()}},
		{name: "no client ID, an Authenticator, an issuer", cfg: &Config{Issuer: issuer, RoleSync: signin.DisableRoleSync(), Authenticator: &fakeAuthenticator{}}, registered: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			core := &fakeCore{}
			m := SignIn[struct{}](core, "gateway", nil, tt.cfg)
			switch {
			case !tt.registered && (m != nil || core.reg != nil):
				t.Fatalf("SignIn() = %v with registration %v, want nil and nothing registered", m, core.reg)
			case tt.registered && (m == nil || core.reg == nil):
				t.Fatalf("SignIn() = %v with registration %v, want a method and its registration", m, core.reg)
			case !tt.registered:
				return
			}
			switch {
			case tt.wantErrHas == "" && core.reg.Err != nil:
				t.Errorf("registration Err = %v, want none", core.reg.Err)
			case tt.wantErrHas != "" && (core.reg.Err == nil || !strings.Contains(core.reg.Err.Error(), tt.wantErrHas)):
				t.Errorf("registration Err = %v, want one containing %q", core.reg.Err, tt.wantErrHas)
			}
		})
	}
}

// TestSignIn_accountRule proves the application's rule receives the identity decoded
// from the claims the sign-in verified, and that a nil rule leaves the standard rule in
// charge.
func TestSignIn_accountRule(t *testing.T) {
	t.Parallel()

	var got *Identity
	stop := errors.New("the rule decided")
	rule := func(_ context.Context, _ struct{}, identity *Identity) (*signin.Resolution, error) {
		got = identity

		return nil, stop
	}
	reg := register(t, rule, baseConfig(nil))
	if reg.AccountRule == nil {
		t.Fatal("AccountRule is nil, want the application's rule adapted")
	}
	raw := claimsOf(t, map[string]any{"iss": issuer, "sub": "cadet", "email": "cadet@example.com", "email_verified": true, "preferred_username": "cadet", "name": "Cadet Example", "roles": []string{"Cadet"}})
	_, err := reg.AccountRule(t.Context(), struct{}{}, &sessioninfo.NewSessionRequest{Identity: &sessioninfo.Identity{Claims: raw}})
	if !errors.Is(err, stop) {
		t.Fatalf("AccountRule() error = %v, want the rule's own", err)
	}
	want := &Identity{Issuer: issuer, Subject: "cadet", Email: "cadet@example.com", EmailVerified: true, PreferredUsername: "cadet", Name: "Cadet Example", Roles: []string{"Cadet"}, Claims: raw}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("identity mismatch (-want +got):\n%s", diff)
	}
	if got.SignInName() != "cadet" {
		t.Errorf("SignInName() = %q, want the preferred username", got.SignInName())
	}
}

// TestMethod_Begin proves the login route's parameters reach the provider as its hints,
// and that a malformed hint or prompt is a login page's mistake, refused.
func TestMethod_Begin(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		query       string
		wantOptions signin.LoginOptions
		wantErr     bool
	}{
		{name: "no hints", query: ""},
		{name: "the hint and the chooser", query: "?login_hint=cadet&prompt=select_account", wantOptions: signin.LoginOptions{LoginHint: "cadet", SelectAccount: true}},
		{name: "a hint with a space is refused", query: "?login_hint=a+b", wantErr: true},
		{name: "another prompt is refused", query: "?prompt=consent", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			authn := &fakeAuthenticator{}
			m := build(t, baseConfig(authn))
			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/user/gateway/login"+tt.query, http.NoBody)
			u, err := m.Begin(t.Context(), httptest.NewRecorder(), r, "/app")
			if (err != nil) != tt.wantErr {
				t.Fatalf("Method.Begin() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil {
				return
			}
			if u != issuer+"/authorize?return=/app" {
				t.Errorf("Method.Begin() = %q, want the provider's URL for /app", u)
			}
			if diff := cmp.Diff(tt.wantOptions, authn.options); diff != "" {
				t.Errorf("login options mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestMethod_Complete proves what a completed round trip verifies: the identity keyed by
// the connection and the subject, its sign-in name, its attestation, the issuer, and the
// role names when the registration synchronizes roles; and the refusals of a token
// without a subject or from another issuer. The provider's word that it verified the
// address (email_verified, which every token of base carries) is not the identity's: no
// provider but Google confirms an address, so the person's first sign-in waits for the
// mailed code.
func TestMethod_Complete(t *testing.T) {
	t.Parallel()

	base := func() map[string]any {
		return map[string]any{"iss": issuer, "sub": "cadet", "email": "cadet@example.com", "email_verified": true, "preferred_username": "cadet", "name": "Cadet Example", "roles": []string{"Cadet"}, "amr": []string{"pwd"}}
	}
	tests := []struct {
		name     string
		claims   map[string]any
		config   func(cfg *Config)
		roleSync bool
		want     *signin.Verified
		wantCode sessioninfo.LoginRefusalCode
	}{
		{
			name: "the identity under the issuer as the connection, without the provider's word for the address", claims: base(),
			want: &signin.Verified{Identity: &sessioninfo.Identity{
				Method: sessioninfo.MethodOIDC, Connection: issuer, Subject: "cadet", Email: "cadet@example.com", Name: "Cadet Example",
				IDPAMR: []string{"pwd"}, SignInName: "cadet", Organization: issuer, Attestation: sessioninfo.NotAttested,
			}, ReturnURL: "/home", Issuer: issuer},
		},
		{
			name: "the configured connection", claims: base(), config: func(cfg *Config) { cfg.Connection = "gateway" },
			want: &signin.Verified{Identity: &sessioninfo.Identity{
				Method: sessioninfo.MethodOIDC, Connection: "gateway", Subject: "cadet", Email: "cadet@example.com", Name: "Cadet Example",
				IDPAMR: []string{"pwd"}, SignInName: "cadet", Organization: "gateway",
			}, ReturnURL: "/home", Issuer: issuer},
		},
		{
			name:   "the email is the sign-in name when the provider sends no preferred username",
			claims: map[string]any{"iss": issuer, "sub": "s-1", "email": "pat@example.com"},
			want: &signin.Verified{Identity: &sessioninfo.Identity{
				Method: sessioninfo.MethodOIDC, Connection: issuer, Subject: "s-1", Email: "pat@example.com", SignInName: "pat@example.com", Organization: issuer,
			}, ReturnURL: "/home", Issuer: issuer},
		},
		{
			name: "a declared provider attests by declaration", claims: base(), config: func(cfg *Config) { cfg.Attesting = true },
			want: &signin.Verified{Identity: &sessioninfo.Identity{
				Method: sessioninfo.MethodOIDC, Connection: issuer, Subject: "cadet", Email: "cadet@example.com", Name: "Cadet Example",
				IDPAMR: []string{"pwd"}, SignInName: "cadet", Organization: issuer, Attestation: sessioninfo.AttestedByDeclaration,
			}, ReturnURL: "/home", Issuer: issuer},
		},
		{
			name:   "a token naming mfa attests by evidence without a declaration",
			claims: func() map[string]any { c := base(); c["amr"] = []string{"pwd", "mfa"}; return c }(),
			want: &signin.Verified{Identity: &sessioninfo.Identity{
				Method: sessioninfo.MethodOIDC, Connection: issuer, Subject: "cadet", Email: "cadet@example.com", Name: "Cadet Example",
				IDPAMR: []string{"pwd", "mfa"}, SignInName: "cadet", Organization: issuer, Attestation: sessioninfo.AttestedByEvidence,
			}, ReturnURL: "/home", Issuer: issuer},
		},
		{
			name: "the roles claim is the role names when the registration synchronizes roles", claims: base(), roleSync: true,
			want: &signin.Verified{Identity: &sessioninfo.Identity{
				Method: sessioninfo.MethodOIDC, Connection: issuer, Subject: "cadet", Email: "cadet@example.com", Name: "Cadet Example",
				IDPAMR: []string{"pwd"}, SignInName: "cadet", Organization: issuer,
			}, ReturnURL: "/home", Issuer: issuer, RoleNames: []string{"Cadet"}},
		},
		{
			name:   "no roles asserted is an empty list under role synchronization",
			claims: map[string]any{"iss": issuer, "sub": "cadet", "preferred_username": "cadet"}, roleSync: true,
			want: &signin.Verified{Identity: &sessioninfo.Identity{
				Method: sessioninfo.MethodOIDC, Connection: issuer, Subject: "cadet", SignInName: "cadet", Organization: issuer,
			}, ReturnURL: "/home", Issuer: issuer, RoleNames: []string{}},
		},
		{name: "a token without a subject is refused", claims: map[string]any{"iss": issuer, "email": "pat@example.com"}, wantCode: sessioninfo.RefusedClaimsParse},
		{name: "a token from another issuer is refused", claims: func() map[string]any { c := base(); c["iss"] = "https://other.example.com"; return c }(), wantCode: sessioninfo.RefusedIDTokenVerification},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			authn := &fakeAuthenticator{claims: tt.claims}
			cfg := baseConfig(authn)
			if tt.roleSync {
				cfg.RoleSync = signin.RoleSync(mock_signin.NewMockUserRoleManager(gomock.NewController(t)))
			}
			if tt.config != nil {
				tt.config(cfg)
			}
			m := build(t, cfg)
			if (m.SyncRoles != nil) != tt.roleSync || (m.RecognizesRoles != nil) != tt.roleSync {
				t.Errorf("SyncRoles set %v, RecognizesRoles set %v, want %v", m.SyncRoles != nil, m.RecognizesRoles != nil, tt.roleSync)
			}

			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/user/gateway/callback?code=c&state=s", http.NoBody)
			got, err := m.Complete(t.Context(), httptest.NewRecorder(), r)
			if tt.wantCode != "" {
				if code := sessioninfo.LoginRefusalCodeOf(err); code != tt.wantCode {
					t.Fatalf("Method.Complete() refusal = %q (error %v), want %q", code, err, tt.wantCode)
				}

				return
			}
			if err != nil {
				t.Fatalf("Method.Complete() error = %v", err)
			}
			tt.want.Identity.Claims = claimsOf(t, tt.claims)
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("verified mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestScopesOf proves the scope set: openid first, the defaults when none are given, and
// no repeats.
func TestScopesOf(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		scopes []string
		want   []string
	}{
		{name: "the defaults", want: []string{"openid", "email", "profile"}},
		{name: "the scopes given", scopes: []string{"groups"}, want: []string{"openid", "groups"}},
		{name: "openid and repeats dropped", scopes: []string{"openid", "email", "email", ""}, want: []string{"openid", "email"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if diff := cmp.Diff(tt.want, scopesOf(tt.scopes)); diff != "" {
				t.Errorf("scopesOf() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
