package google

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/httpio"
	"github.com/impulseframework/impulse/session/internal/simulated"
	"github.com/impulseframework/impulse/session/internal/vouch"
	"github.com/impulseframework/impulse/session/oidc"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/signin"
)

// Config configures the Google Workspace sign-in method.
type Config struct {
	// ClientID and ClientSecret are the OAuth client's. An empty ClientID leaves the
	// method unregistered (see SignIn), so an environment whose deployment gives the
	// registration no client never offers it.
	ClientID     string
	ClientSecret string
	// RedirectURL is where Google sends the browser back: the Callback route.
	RedirectURL string
	// Workspaces is required: which Google accounts may sign in, and the connection
	// each identity link carries (Method google, Connection, Subject sub). One
	// Workspace, Workspace(name, domains...), is the application that belongs to one
	// organization; Workspaces(...) names several; AnyWorkspace() admits any Workspace
	// account and AnyGoogleAccount() any Google account. The verified hd claim selects
	// the entry at the callback, before the account rules run, so an account the slot
	// does not admit never reaches a row (not_workspace_member). With one domain the
	// login hints it to Google's account chooser; with several or any Workspace it
	// hints any Workspace account; with any Google account it hints nothing, and a
	// login hint (see Method.Login) picks the account outright. ListedWorkspaces and
	// WorkspaceSet.Administered build the slot from a deployment's settings, which
	// SignIn reads only for a registration it makes.
	Workspaces WorkspaceSet
	// RoleSync is required: RoleSync(manager, groupPrefix, lookup) reconciles the
	// user's roles to the person's groups whenever a Google sign-in establishes a
	// session, and refuses the sign-in (no_roles) when no recognized role results;
	// DisableRoleSync() leaves roles to the application. Role synchronization reads
	// the groups of one Workspace: it is refused with several Workspaces, any
	// Workspace or any Google account.
	RoleSync RoleSyncConfig
	// LoginURL is where refused and pending sign-ins are sent. (default: /login)
	LoginURL string
	// Authenticator replaces the verifier built from the fields above. Tests inject a
	// fake identity provider through it; production leaves it nil. A verifier the
	// application sets here is trusted as Google's: what it says of an address is kept
	// as Google's own word, and with RoleSync the access token it returns is the one
	// the person's groups are read from Google with, in every build. Under the skipAuth
	// build tag the simulation stands in only for this package's own verifier (NewOIDC):
	// a verifier of another type is asked as it stands, with no development sign-in
	// page in front of it.
	Authenticator Authenticator
}

// Identity is a verified Google Workspace identity as the account rule receives it.
type Identity struct {
	// Subject keys the identity: the sub claim, unique among all Google identities.
	Subject string
	// Email is the email claim, which the standard account rule uses as the username.
	// The sign-in refused it unless the token says Google verified it (email_verified),
	// and that says only that somebody once read mail Google sent there: Google
	// answers for the address itself only where EmailVouched says so.
	Email string
	// EmailVouched reports whether Google vouches for Email, which it does only for an
	// address it is the authority for: a Workspace account's (the token carries hd,
	// HostedDomain) and a Gmail address (gmail.com, googlemail.com). A Google account
	// can be made with an address from anywhere else, and Google's word for that
	// address is worth no more than any provider's: the library confirms no such
	// address and finds no account by it. A rule that chooses a user by Email reads
	// this first, and never chooses one by an address Google does not vouch for (see
	// signin.Link).
	EmailVouched bool
	// HostedDomain is the hd claim: the domain of the Workspace the account is on, ""
	// for a Google account outside a Workspace, which only AnyGoogleAccount admits.
	HostedDomain string
	// Workspace is the connection the identity's link carries, as Config.Workspaces
	// selected it: the application's name for a named Workspace, the account's domain
	// under AnyWorkspace, AnyAccountConnection under AnyGoogleAccount.
	Workspace string
	// Name is the name claim.
	Name string
	// AMR are the authentication methods the token asserts (the amr claim).
	AMR []string
	// Claims are the ID token's claims as issued, for anything the fields above do not
	// carry.
	Claims json.RawMessage
}

// AccountRule is the application's own rule for a Google identity that is not linked
// to any user yet, given to SignIn; nil leaves every such identity to the library's
// standard rule, which reads what an administrator chose for the registration in the
// running application. See signin.AccountRule for when it runs and what it may do. A
// rule that chooses a user by the identity's address reads Identity.EmailVouched first:
// Google answers only for a Gmail address and a Workspace account's. Tx is the Auth's
// storage transaction type.
type AccountRule[Tx any] func(ctx context.Context, tx Tx, identity *Identity) (*signin.Resolution, error)

// Method holds the handlers of the Google Workspace sign-in method.
type Method struct {
	login    http.HandlerFunc
	callback http.HandlerFunc
}

// SignIn registers Google Workspace OpenID Connect sign-in on auth under name and
// returns its handlers. name identifies the registration on auth. The identity key is
// (connection, sub), the connection being what cfg.Workspaces selects for the account.
// An identity that is not linked yet is decided by rule when one is given and by the
// library's standard rule otherwise, or when rule answers signin.Standard; nil is the
// usual value. The standard rule admits a person with no account by invitation only,
// until an administrator opens the registration to sign-up in the running application:
// how wide the registration is (cfg.Workspaces) is whom that opens it to.
//
// A registration the deployment gives no client is not made: where cfg.ClientID is
// empty, SignIn registers nothing and returns nil, before it reads or checks anything
// else of cfg. A nil *Method answers nil for every handler, so a router mounts the
// method's routes and lists it for the login page only where Login is not nil, and the
// same build offers the method only in the environments that configure it. The rule is
// the same under the skipAuth build tag, where no client is used, so a development
// environment and a test give the registration a placeholder client ID. A cfg that
// carries its own Authenticator is registered whatever its ClientID.
//
// Otherwise it panics when name is empty or already used on auth, when auth has served a
// request, when cfg.RoleSync or cfg.Workspaces is missing or malformed, and when role
// synchronization is asked for with other than one Workspace. A setting cfg.Workspaces
// or cfg.RoleSync was built from and could not be read (ListedWorkspaces,
// Administered, GroupLookupSetting) is refused first, in a sentence that names the
// registration.
func SignIn[Tx any](auth signin.Core[Tx], name string, rule AccountRule[Tx], cfg *Config) *Method {
	if cfg == nil {
		cfg = &Config{}
	}
	if cfg.ClientID == "" && cfg.Authenticator == nil {
		return nil
	}
	misuse := cfg.Workspaces.settingsFailure(name)
	if misuse == nil {
		misuse = lookupSettingsFailure(cfg.RoleSync, name)
	}
	if misuse == nil {
		misuse = refuseShape(cfg.Workspaces, cfg.RoleSync)
	}
	reg := &signin.Registration[Tx]{
		Name:        name,
		Method:      sessioninfo.MethodGoogle,
		AccountRule: accountRule(rule),
		Issuers:     signin.IssuerList(IssuerURL),
		Err:         misuse,
		Build: func(cookies signin.StateCookies) (*signin.Method, error) {
			groups, err := groupSyncOf(cfg.RoleSync)
			if err != nil {
				return nil, err
			}
			authn := cfg.Authenticator
			if authn == nil {
				// Role sync reads the person's groups, which needs the groups scope.
				var scopes []string
				if groups != nil {
					scopes = []string{cloudIdentityScope}
				}
				o := NewOIDC(cookies, cfg.ClientID, cfg.ClientSecret, cfg.RedirectURL, cfg.Workspaces, scopes...)
				if cfg.LoginURL != "" {
					o.SetLoginURL(cfg.LoginURL)
				}
				authn = o
			}
			// The package's own verifier is the simulation in the skipAuth build, whether
			// the registration built it or the configuration handed it in. A verifier of
			// any other type is asked as it stands, and its token is the one the
			// person's groups are read from Google with, in that build too.
			_, own := authn.(*OIDC)
			if !own {
				groups = groups.withoutSimulation()
			}
			m := method(authn, groups, cfg.Workspaces)
			if own {
				// The mark says so in the skipAuth build; elsewhere it is the zero value.
				m.Simulated = simulated.Simulation()
			}

			return m, nil
		},
	}
	h := signin.Register(auth, reg)

	return &Method{login: h.Login, callback: h.Callback}
}

// refuseShape is the registration's startup check of the organization slot against the
// role sync slot, each refusal naming its field: the slot's own rules (validate), and
// role synchronization with other than one Workspace.
func refuseShape(workspaces WorkspaceSet, roleSync RoleSyncConfig) error {
	if err := workspaces.validate(); err != nil {
		return err
	}
	if _, one := workspaces.one(); !one && roleSync != nil && roleSync.groupSync() != nil {
		return errors.New("RoleSync: role synchronization reads the groups of one Workspace; a registration serving several Workspaces, any Workspace or any Google account takes google.DisableRoleSync()")
	}

	return nil
}

// Login redirects to Google. It accepts ?returnUrl=, which must be a path in this
// application; any other value is refused with 400. It also accepts ?login_hint=, the
// person's email address (or Google account id), passed to Google as its login_hint so
// Google picks that account when it is signed in and skips its account chooser, or
// pre-fills the sign-in form otherwise: an identifier-first login page, where the
// person types their email before choosing how to sign in, skips the chooser whatever
// the registration's domain count. It is a hint and is never read back; the identity
// comes from the verified ID token. A hint longer than an email address can be (254
// characters), or carrying spaces or control characters, is refused with 400. And it
// accepts ?prompt=select_account, passed to Google as its prompt so Google shows its
// account chooser even when it holds one signed-in account it would otherwise take
// without asking: a login page sends it after a refusal, so a person refused with the
// wrong account can pick another instead of being sent round the same loop, and under
// "Use a different account". Any other prompt value is refused with 400. It is nil on a
// nil Method, which is what SignIn returns for a registration it did not make.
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
	Sub           string   `json:"sub"`
	Email         string   `json:"email"`
	EmailVerified bool     `json:"email_verified"`
	Hd            string   `json:"hd"`
	Name          string   `json:"name"`
	Amr           []string `json:"amr"`
}

// identityOf decodes the ID token's claims into the identity, and reports what the token
// says of the address (email_verified). Whether Google vouches for the address is the
// identity's own (Identity.EmailVouched, by vouchesFor). A token without sub or email,
// or whose claims do not decode, is refused.
func identityOf(rawClaims json.RawMessage) (*Identity, bool, error) {
	c, err := oidc.DecodeClaims[claims](rawClaims)
	if err != nil {
		return nil, false, sessioninfo.NewLoginRefusal(sessioninfo.RefusedClaimsParse, httpio.NewUnauthorizedMessageWithError(err, "Failed to parse ID token claims"))
	}
	if c.Email == "" {
		return nil, false, sessioninfo.NewLoginRefusal(sessioninfo.RefusedNoEmailClaim, httpio.NewUnauthorizedMessage("Unauthorized: token carries no email claim"))
	}
	if c.Sub == "" {
		return nil, false, sessioninfo.NewLoginRefusal(sessioninfo.RefusedClaimsParse, httpio.NewUnauthorizedMessage("ID token carries no sub"))
	}

	return &Identity{
		Subject: c.Sub, Email: c.Email, EmailVouched: vouchesFor(c.EmailVerified, c.Email, c.Hd),
		HostedDomain: c.Hd, Name: c.Name, AMR: c.Amr, Claims: rawClaims,
	}, c.EmailVerified, nil
}

// accountRule adapts the application's rule to the contract: the identity the core
// decides is decoded from the claims the sign-in verified. A nil rule stays nil, so the
// standard rule applies.
func accountRule[Tx any](rule AccountRule[Tx]) signin.AccountRule[Tx] {
	if rule == nil {
		return nil
	}

	return func(ctx context.Context, tx Tx, req *sessioninfo.NewSessionRequest) (*signin.Resolution, error) {
		identity, _, err := identityOf(req.Identity.Claims)
		if err != nil {
			return nil, errors.Wrap(err, "google.identityOf()")
		}
		identity.Workspace = req.Identity.Connection

		return rule(ctx, tx, identity)
	}
}

// method is the Google method over authn. The identity is (connection, sub), the
// connection being what workspaces selects for the account's hd claim, and its sign-in
// name the verified email. Google's word for the address is the identity's
// (sessioninfo.Identity.EmailVerified) only where Google is the address's authority
// (vouchesFor): a Workspace account's address and a Gmail address. The application's
// own account rule reads the same answer on the identity it receives
// (Identity.EmailVouched). The method carries Google's mark
// (signin.Method.AddressAuthority), by which the core knows it and keeps that word; a
// method of any other package carries none. The authenticator checks the slot and the
// verified email; the slot is checked here again, so an authenticator that did not
// cannot admit an account outside it. When groups is set, the callback maps the
// person's directory groups to role names using the access token, which is used once
// and never stored. An address is admitted when the slot admits its domain, and a
// link's connection when the slot would write that connection on a link today
// (admitsConnection).
func method(authn Authenticator, groups *groupSync, workspaces WorkspaceSet) *signin.Method {
	m := &signin.Method{
		Name:     sessioninfo.MethodGoogle,
		LoginURL: authn.LoginURL,
		Audience: workspaces.audience(),
		AdmitsAddress: func(email string) bool {
			return workspaces.admitsAddress(signin.AddressDomain(email))
		},
		AdmitsConnection: workspaces.admitsConnection,
		ConnectionName:   workspaces.nameOf,
		AddressAuthority: vouch.Google(),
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
			returnURL, accessToken, err := authn.Verify(ctx, w, r, &rawClaims)
			if err != nil {
				return nil, errors.Wrap(err, "google.Authenticator.Verify()")
			}
			id, emailVerified, err := identityOf(rawClaims)
			if err != nil {
				return nil, err
			}
			iss, err := oidc.Issuer(rawClaims)
			if err != nil {
				return nil, errors.Wrap(err, "oidc.Issuer()")
			}
			connection, attests, ok := workspaces.entryFor(id.HostedDomain)
			if !ok {
				return nil, errNotWorkspaceMember()
			}

			v := &signin.Verified{
				Identity: &sessioninfo.Identity{
					Method: sessioninfo.MethodGoogle, Connection: connection, Subject: id.Subject, Email: id.Email,
					EmailVerified: id.EmailVouched, Name: id.Name, Claims: rawClaims, IDPAMR: id.AMR,
					Organization: connection, Attestation: sessioninfo.AttestationOf(id.AMR, attests),
				},
				ReturnURL: returnURL,
				Issuer:    iss,
			}
			if emailVerified {
				v.Identity.SignInName = id.Email
			}
			if groups != nil {
				roleNames, err := groups.roleNames(ctx, id.Email, accessToken)
				if err != nil {
					return nil, errors.Wrap(err, "groupSync.roleNames()")
				}
				v.RoleNames = signin.RoleNames(roleNames)
			}

			return v, nil
		},
	}
	if groups != nil {
		m.SyncRoles = func(ctx context.Context, user accesstypes.User, roleNames []string) error {
			return groups.roles.RequireRoles(ctx, user, roleNames)
		}
		m.RecognizesRoles = func(ctx context.Context, roleNames []string) (bool, error) {
			return groups.roles.RecognizesAny(ctx, roleNames)
		}
		m.ListRoles = func(ctx context.Context) ([]accesstypes.Role, error) {
			return groups.roles.Roles(ctx)
		}
	}

	return m
}

// errNotWorkspaceMember is the refusal of an account the registration's Workspaces do
// not admit: a Workspace outside the named ones without AnyWorkspace, or an account
// outside any Workspace without AnyGoogleAccount.
func errNotWorkspaceMember() error {
	return sessioninfo.NewLoginRefusal(sessioninfo.RefusedNotWorkspaceMember, httpio.NewForbiddenMessage("User is not in a Google Workspace this sign-in admits"))
}
