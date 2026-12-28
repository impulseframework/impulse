package oidc

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"

	gooidc "github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/httpio"
	"github.com/impulseframework/impulse/session/internal/simulated"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/signin"
)

// Config configures the generic OpenID Connect sign-in method: a provider with nothing
// vendor-specific about it, known by its issuer alone. The Entra, Google and WorkOS
// methods have packages of their own because their tokens carry a tenant, a Workspace
// or a connection the method must check; a provider that carries none, such as an
// identity gateway, Okta or Keycloak, is this one.
type Config struct {
	// Issuer is required: the provider's issuer URL. Its configuration is read at
	// <Issuer>/.well-known/openid-configuration, and every ID token must carry it.
	// Where the registration declares SeededUsers, an empty Issuer leaves the method
	// unregistered (see SignIn).
	Issuer string
	// ClientID is the application's client identifier at the provider. An empty one
	// leaves the method unregistered (see SignIn), unless the registration declares
	// SeededUsers: its Issuer says it then.
	ClientID string
	// ClientSecret is the client's secret, or empty for a public client: the code
	// exchange then carries the client ID alone, in the request body, and PKCE, which
	// every round trip of this library runs, binds the code to the login that asked
	// for it.
	ClientSecret string
	// RedirectURL is where the provider sends the browser back: the Callback route.
	RedirectURL string
	// Scopes are asked for beside openid; email and profile when empty.
	Scopes []string
	// Connection is what every identity link made through this registration carries
	// as its connection, the application's own name for the provider; the issuer URL
	// when empty. It is a key: renaming it makes every sign-in from the provider
	// arrive as an unknown identity until the links are re-keyed.
	Connection string
	// RoleSync is required: signin.RoleSync(manager) reconciles the user's roles to
	// the token's roles claim whenever a sign-in establishes a session, and refuses
	// the sign-in (no_roles) when no recognized role results;
	// signin.DisableRoleSync() leaves roles to the application.
	RoleSync signin.RoleSyncConfig
	// Attesting declares that the provider enforces a second factor at every sign-in,
	// so a sign-in through it carries the attestation by declaration and is never
	// held for the library's code; a token whose amr claim names mfa attests by
	// evidence whatever the declaration. See "The second factor" in the README.
	Attesting bool
	// SeededUsers declares that the provider's names are the application's own: the
	// provider is one the deployment runs for the accounts it seeds, as the persona
	// provider of the test environments is for the cast. A provider asserts the names
	// it likes, so in an application whose tenants have directories a user created
	// ahead who has never signed in is linked on the name only through the directory of
	// the one tenant they belong to, or with their own invitation; under this
	// declaration such a user is linked on the name alone. Never set it for an
	// organization's directory, whose names are the organization's to assert. Nor is
	// the provider one: a tenant founded by a person who signed in through it, from a
	// staff invitation or by sign-up, is made with no directory, as one founded with a
	// password is, and an invitation for a tenant entered through its directory only is
	// refused to such a sign-in. A tenant has the provider as its directory where a seed
	// writes the row or its administrator takes it on the tenant's Sign-in page.
	// Such a provider is in an environment only where the deployment names its issuer,
	// so its registration is made where Issuer is set and left unregistered where it is
	// empty, whatever its ClientID (see SignIn).
	SeededUsers bool
	// LoginURL is where refused and pending sign-ins are sent. (default: /login)
	LoginURL string
	// Authenticator replaces the verifier built from the fields above. Tests inject a
	// fake identity provider through it; production leaves it nil. Under the skipAuth
	// build tag the simulation stands in only for this package's own verifier
	// (NewVerifier): a verifier of another type is asked as it stands, with no
	// development sign-in page in front of it.
	Authenticator Authenticator
}

// Identity is a verified OpenID Connect identity as the account rule receives it.
type Identity struct {
	// Issuer is the iss claim: the provider the identity came from, the registration's.
	Issuer string
	// Subject keys the identity: the sub claim, unique among the provider's identities.
	Subject string
	// Email is the email claim, and EmailVerified whether the provider says it
	// verified the address (email_verified). It is the provider's word and no more:
	// the people who run a provider can mark any address verified, so the library
	// confirms no address by it and finds no account by it. The address is confirmed
	// by the code mailed to it, at the person's first sign-in.
	Email         string
	EmailVerified bool
	// PreferredUsername is the preferred_username claim, the name the person signs in
	// with at the provider. The standard account rule uses it as the username, and the
	// email when the provider sends none.
	PreferredUsername string
	// Name is the name claim.
	Name string
	// Roles are the role names the token asserts (the roles claim), nil when it
	// carries none.
	Roles []string
	// AMR are the authentication methods the token asserts (the amr claim).
	AMR []string
	// Claims are the ID token's claims as issued, for anything the fields above do not
	// carry.
	Claims json.RawMessage
}

// SignInName is the name the standard account rule uses as the username: the
// preferred username, or the email when the provider sends none.
func (id *Identity) SignInName() string {
	if id.PreferredUsername != "" {
		return id.PreferredUsername
	}

	return id.Email
}

// AccountRule is the application's own rule for an identity of the provider that is not
// linked to any user yet, given to SignIn; nil leaves every such identity to the
// library's standard rule, which reads what an administrator chose for the registration
// in the running application. See signin.AccountRule for when it runs and what it may
// do. Tx is the Auth's storage transaction type.
type AccountRule[Tx any] func(ctx context.Context, tx Tx, identity *Identity) (*signin.Resolution, error)

// Method holds the handlers of a generic OpenID Connect sign-in method.
type Method struct {
	login    http.HandlerFunc
	callback http.HandlerFunc
}

// SignIn registers OpenID Connect sign-in with the provider cfg.Issuer names on auth
// under name and returns its handlers. name identifies the registration on auth, so one
// Auth can offer several providers, each a registration of this method. The identity key
// is (cfg.Connection, sub). An identity that is not linked yet is decided by rule when
// one is given and by the library's standard rule otherwise, or when rule answers
// signin.Standard; nil is the usual value. The standard rule admits a person with no
// account by invitation only, until an administrator opens the registration to sign-up
// in the running application, which admits whoever the provider authenticates.
//
// A registration the deployment does not configure is not made: SignIn registers
// nothing and returns nil, before it reads or checks anything else of cfg, where
// cfg.ClientID is empty, or, for a registration that declares cfg.SeededUsers, where
// cfg.Issuer is empty and whatever its ClientID. A provider the deployment runs for the
// accounts it seeds is in an environment only where the deployment names its issuer, as
// the persona provider is in the test environments alone; any other provider's issuer
// names an organization and is the same in every environment, so its client says
// whether the method is there. A nil *Method answers nil for every handler, so a router
// mounts the method's routes and lists it for the login page only where Login is not
// nil, and the same build offers the method only in the environments that configure it.
// The rule is the same under the skipAuth build tag, where no client is used, so a
// development environment and a test give the registration a placeholder client ID. A
// cfg that carries its own Authenticator is registered whatever it names.
//
// Otherwise it panics when name is empty or already used on auth, when auth has served a
// request, when cfg.Issuer is missing or not an absolute URL, and when cfg.RoleSync is
// missing or malformed.
func SignIn[Tx any](auth signin.Core[Tx], name string, rule AccountRule[Tx], cfg *Config) *Method {
	if cfg == nil {
		cfg = &Config{}
	}
	if cfg.Authenticator == nil && !configured(cfg) {
		return nil
	}
	connection := cfg.Connection
	if connection == "" {
		connection = cfg.Issuer
	}
	reg := &signin.Registration[Tx]{
		Name:        name,
		Method:      sessioninfo.MethodOIDC,
		AccountRule: accountRule(rule),
		SeededUsers: cfg.SeededUsers,
		Issuers:     signin.IssuerList(cfg.Issuer),
		Err:         refuseShape(cfg),
		Build: func(cookies signin.StateCookies) (*signin.Method, error) {
			roles, err := signin.ReconcilerOf(cfg.RoleSync)
			if err != nil {
				return nil, errors.Wrap(err, "signin.ReconcilerOf()")
			}
			authn := cfg.Authenticator
			if authn == nil {
				v := NewVerifier(cookies, cfg.Issuer, cfg.ClientID, cfg.ClientSecret, cfg.RedirectURL, cfg.Scopes)
				if cfg.LoginURL != "" {
					v.SetLoginURL(cfg.LoginURL)
				}
				authn = v
			}
			m := method(authn, roles, cfg.Issuer, connection, audienceOf(cfg), cfg.Attesting)
			if _, own := authn.(*Verifier); own {
				// The package's own verifier is the simulation in the skipAuth build, whether
				// the registration built it or the configuration handed it in, and the mark
				// says so there; elsewhere the mark is the zero value.
				m.Simulated = simulated.Simulation()
			}

			return m, nil
		},
	}
	h := signin.Register(auth, reg)

	return &Method{login: h.Login, callback: h.Callback}
}

// audienceOf is how wide the registration is, for the page where a method is opened to
// sign-up: the provider is the one organization, by the application's name for it
// (cfg.Connection) or, without one, the host of its issuer. The library cannot see
// behind an issuer, so a provider reads as one organization whatever it serves.
//
// The name is for the page. What the audience is compared by is the provider's issuer,
// which is the provider's alone: the application's name for the provider can be kept
// while the registration is pointed at another, and one host serves several issuers.
func audienceOf(cfg *Config) signin.Audience {
	name := cfg.Connection
	if name == "" {
		name = cfg.Issuer
		if u, err := url.Parse(cfg.Issuer); err == nil && u.Host != "" {
			name = u.Host
		}
	}

	return signin.Audience{Organizations: []string{name}, Accounts: "", Identities: []string{identityIssuer + cfg.Issuer}}
}

// identityIssuer qualifies what identifies the provider, as an audience's key spells
// it: its issuer.
const identityIssuer = "openid-connect-issuer:"

// configured reports whether the deployment configures the registration: a provider
// that declares seeded users by its issuer, any other by its client ID.
func configured(cfg *Config) bool {
	if cfg.SeededUsers {
		return cfg.Issuer != ""
	}

	return cfg.ClientID != ""
}

// refuseShape is the registration's startup check of its configuration, each refusal
// naming its field: an issuer that is not an absolute URL, and the role sync slot's
// own rules.
func refuseShape(cfg *Config) error {
	if err := validIssuer(cfg.Issuer); err != nil {
		return err
	}
	if _, err := signin.ReconcilerOf(cfg.RoleSync); err != nil {
		return errors.Wrap(err, "signin.ReconcilerOf()")
	}

	return nil
}

// validIssuer refuses an issuer that is not an absolute http or https URL without a
// query or fragment, the shape OpenID Connect discovery requires.
func validIssuer(issuer string) error {
	u, err := url.Parse(issuer)
	switch {
	case issuer == "":
		return errors.New("Issuer: the provider's issuer URL is required; discovery reads <Issuer>/.well-known/openid-configuration")
	case err != nil:
		return errors.Wrapf(err, "Issuer: %q is not a URL", issuer)
	case u.Scheme != "https" && u.Scheme != "http", u.Host == "", u.RawQuery != "", u.Fragment != "":
		return errors.Newf("Issuer: %q is not an absolute http or https URL without a query or fragment", issuer)
	default:
		return nil
	}
}

// scopesOf is the scope set the authorization request asks for: openid, then scopes,
// or email and profile when none are given.
func scopesOf(scopes []string) []string {
	if len(scopes) == 0 {
		scopes = []string{"email", "profile"}
	}
	set := make([]string, 0, len(scopes)+1)
	set = append(set, gooidc.ScopeOpenID)
	for _, s := range scopes {
		if s != "" && !slices.Contains(set, s) {
			set = append(set, s)
		}
	}

	return set
}

// Login redirects to the provider. It accepts ?returnUrl=, which must be a path in this
// application; any other value is refused with 400. It also accepts ?login_hint=,
// passed to the provider as its login_hint: the account it is asked to pick, or
// whatever else the provider reads from the hint (an identity gateway reads the persona
// it signs in). It is a hint and is never read back; the identity comes from the
// verified ID token. A hint longer than an email address can be (254 characters), or
// carrying spaces or control characters, is refused with 400. And it accepts
// ?prompt=select_account, passed to the provider as its prompt so it shows its account
// chooser even when it holds one signed-in account it would otherwise take without
// asking. Any other prompt value is refused with 400. It is nil on a nil Method, which
// is what SignIn returns for a registration it did not make.
func (m *Method) Login() http.HandlerFunc {
	if m == nil {
		return nil
	}

	return m.login
}

// Callback completes the provider round trip and redirects as the Azure method's
// Callback does. It is nil on a nil Method.
func (m *Method) Callback() http.HandlerFunc {
	if m == nil {
		return nil
	}

	return m.callback
}

// claims are the ID token's claims the method reads.
type claims struct {
	Iss               string   `json:"iss"`
	Sub               string   `json:"sub"`
	Email             string   `json:"email"`
	EmailVerified     bool     `json:"email_verified"`
	PreferredUsername string   `json:"preferred_username"`
	Name              string   `json:"name"`
	Roles             []string `json:"roles"`
	Amr               []string `json:"amr"`
}

// identityOf decodes the ID token's claims into the identity. A token without sub, or
// whose claims do not decode, is refused (parse_claims_failed).
func identityOf(rawClaims json.RawMessage) (*Identity, error) {
	c, err := DecodeClaims[claims](rawClaims)
	if err != nil {
		return nil, sessioninfo.NewLoginRefusal(sessioninfo.RefusedClaimsParse, httpio.NewUnauthorizedMessageWithError(err, "Failed to parse ID token claims"))
	}
	if c.Sub == "" {
		return nil, sessioninfo.NewLoginRefusal(sessioninfo.RefusedClaimsParse, httpio.NewUnauthorizedMessage("ID token carries no sub"))
	}

	return &Identity{
		Issuer: c.Iss, Subject: c.Sub, Email: c.Email, EmailVerified: c.EmailVerified, PreferredUsername: c.PreferredUsername,
		Name: c.Name, Roles: c.Roles, AMR: c.Amr, Claims: rawClaims,
	}, nil
}

// accountRule adapts the application's rule to the contract: the identity the core
// decides is decoded from the claims the sign-in verified. A nil rule stays nil, so the
// standard rule applies.
func accountRule[Tx any](rule AccountRule[Tx]) signin.AccountRule[Tx] {
	if rule == nil {
		return nil
	}

	return func(ctx context.Context, tx Tx, req *sessioninfo.NewSessionRequest) (*signin.Resolution, error) {
		identity, err := identityOf(req.Identity.Claims)
		if err != nil {
			return nil, errors.Wrap(err, "oidc.identityOf()")
		}

		return rule(ctx, tx, identity)
	}
}

// method is the generic method over authn. The identity is (connection, sub) and its
// sign-in name the preferred username, else the email. The identity never says the
// address is verified (sessioninfo.Identity.EmailVerified), whatever the token says of
// it: no provider but Google vouches for an address. The authenticator verifies the
// token against the provider's discovered configuration; the issuer is checked here
// again, so an authenticator that did not cannot admit another provider's token. When
// roles is set, the token's roles claim is reconciled. The method cannot tell which
// addresses the provider admits, so it admits every one for an invitation; a link is
// one of its own when it carries the registration's connection.
func method(authn Authenticator, roles *signin.RoleReconciler, issuer, connection string, audience signin.Audience, attesting bool) *signin.Method {
	m := &signin.Method{
		Name:     sessioninfo.MethodOIDC,
		LoginURL: authn.LoginURL,
		Audience: audience,
		// Every link the registration makes carries its one connection.
		AdmitsConnection: func(linked string) bool {
			return linked == connection
		},
		// The provider is said by the label of its button where the login page gives
		// it one: the connection is the registration's key, which no person knows it by.
		NamedByLabel: true,
		// Without a label the provider is said by the application's name for it, or by
		// the host of its issuer where it gave none: what the registration's audience
		// names.
		ConnectionName: func(linked string) string {
			if linked != connection || len(audience.Organizations) == 0 {
				return ""
			}

			return audience.Organizations[0]
		},
		Begin: func(ctx context.Context, w http.ResponseWriter, r *http.Request, returnURL string) (string, error) {
			hint, err := signin.LoginHint(r)
			if err != nil {
				return "", errors.Wrap(err, "signin.LoginHint()")
			}
			chooser, err := signin.SelectAccount(r)
			if err != nil {
				return "", errors.Wrap(err, "signin.SelectAccount()")
			}

			return authn.AuthCodeURL(ctx, w, returnURL, signin.LoginOptions{LoginHint: hint, SelectAccount: chooser})
		},
		Complete: func(ctx context.Context, w http.ResponseWriter, r *http.Request) (*signin.Verified, error) {
			var rawClaims json.RawMessage
			returnURL, err := authn.Verify(ctx, w, r, &rawClaims)
			if err != nil {
				return nil, errors.Wrap(err, "oidc.Authenticator.Verify()")
			}
			id, err := identityOf(rawClaims)
			if err != nil {
				return nil, err
			}
			if id.Issuer != issuer {
				return nil, sessioninfo.NewLoginRefusal(sessioninfo.RefusedIDTokenVerification, httpio.NewUnauthorizedMessage("the ID token's issuer is not the registration's"))
			}

			v := &signin.Verified{
				Identity: &sessioninfo.Identity{
					Method: sessioninfo.MethodOIDC, Connection: connection, Subject: id.Subject, Email: id.Email, Name: id.Name, Claims: rawClaims,
					IDPAMR: id.AMR, SignInName: id.SignInName(), Organization: connection, Attestation: sessioninfo.AttestationOf(id.AMR, attesting),
				},
				ReturnURL: returnURL,
				Issuer:    id.Issuer,
			}
			if roles != nil {
				v.RoleNames = signin.RoleNames(id.Roles)
			}

			return v, nil
		},
	}
	if roles != nil {
		m.SyncRoles = func(ctx context.Context, user accesstypes.User, roleNames []string) error {
			return roles.RequireRoles(ctx, user, roleNames)
		}
		m.RecognizesRoles = func(ctx context.Context, roleNames []string) (bool, error) {
			return roles.RecognizesAny(ctx, roleNames)
		}
		m.ListRoles = func(ctx context.Context) ([]accesstypes.Role, error) {
			return roles.Roles(ctx)
		}
	}

	return m
}
