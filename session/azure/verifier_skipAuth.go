//go:build skipAuth

// Package azure is the Microsoft Entra ID (Azure) sign-in method, where
// authentication is skipped for development by using the skipAuth build tag
package azure

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/go-playground/errors/v5"
	"github.com/gofrs/uuid"
	"github.com/impulseframework/impulse/httpio"
	"github.com/impulseframework/impulse/session/cookie"
	internalcookie "github.com/impulseframework/impulse/session/internal/cookie"
	"github.com/impulseframework/impulse/session/internal/simulated"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/signin"
)

var _ Authenticator = &OIDC{}

const defaultLoginURL = "/login"

// skipAuthTenantID is the tid claim stamped on a simulated login when the registration
// lists no tenant (AnyTenant): a fixed tenant, so every simulated user of such a
// registration shares one directory. A registration listing tenants simulates its
// first, as the method admits no other.
var skipAuthTenantID = uuid.Must(uuid.FromString("034cdd64-5dd9-4a3b-90fb-c76d3a499433"))

// skipAuthOidNamespace is the UUIDv5 namespace the simulated oid claim is derived
// under. Deriving oid from the simulated username gives each simulated user one
// durable identity, so repeated logins resolve to the same identity link, which is
// keyed by tid and oid. The namespace is part of the skipAuth contract: changing it
// changes every simulated oid, so the links in existing dev databases match no login.
var skipAuthOidNamespace = uuid.Must(uuid.FromString("2aa10a18-1d51-4dcd-949a-b85cf4e628e3"))

// OIDC implements the Authenticator interface for OpenID Connect authentication.
type OIDC struct {
	authority   string
	tenants     TenantSet
	redirectURL string
	cookies     signin.StateCookies
	loginURL    string
}

// NewOIDC returns a new OIDC Authenticator. The authority and the tenants are kept so
// the simulated claims name a tenant the registration admits and its issuer, as a
// verified token's tid and iss would.
func NewOIDC(cookies signin.StateCookies, authority string, tenants TenantSet, _, _, redirectURL string) *OIDC {
	return &OIDC{
		authority:   authority,
		tenants:     tenants,
		redirectURL: redirectURL,
		cookies:     cookies,
	}
}

// SetLoginURL sets the URL to redirect to when an error occurs during the OIDC authentication process
func (o *OIDC) SetLoginURL(url string) {
	o.loginURL = url
}

// LoginURL returns the URL to redirect to when an error occurs during the OIDC authentication process
func (o *OIDC) LoginURL() string {
	if o.loginURL == "" {
		return defaultLoginURL
	}

	return o.loginURL
}

// AuthCodeURL writes the state cookie, holding the return address and the pick the
// login route put into ctx (the person and the roles its address named), and sends the
// browser straight to the callback: no tenant is asked. A login that carries no pick
// writes a state cookie with no person, which the callback refuses. The login options
// are accepted and unused: nothing is chosen.
func (o *OIDC) AuthCodeURL(ctx context.Context, w http.ResponseWriter, returnURL string, _ signin.LoginOptions) (string, error) {
	cval := cookie.NewValues().SetString(internalcookie.ReturnURL, returnURL)
	if pick, ok := simulated.PickFrom(ctx); ok {
		if err := pick.WriteTo(cval); err != nil {
			return "", errors.Wrap(err, "simulated.Pick.WriteTo()")
		}
	}

	o.cookies.WriteStateCookie(w, cval)

	return o.redirectURL, nil
}

// Verify performs the necessary verification and processing of the OIDC callback request.
// It populates 'claims' with simulated ID Token claims and returns:
//   - the URL to redirect to following successful authentication
//   - the 'sid' value from the session_state query parameter
//
// The simulated claims carry preferred_username and roles from the pick the state cookie
// holds (the person and the roles the login route's address named), plus a
// deterministic (tid, oid) pair — the registration's first listed tenant, or the fixed
// skipAuth tenant when it lists none, and a UUIDv5 of the username — so logins carry
// the tid and oid the method requires of a token and each simulated user keeps one
// identity link. A state cookie that holds no person is refused as a missing one is.
func (o *OIDC) Verify(_ context.Context, w http.ResponseWriter, r *http.Request, claims any) (returnURL, sid string, err error) {
	type claimsSimulated struct {
		Iss               string   `json:"iss"`
		PreferredUsername string   `json:"preferred_username"`
		Roles             []string `json:"roles"`
		Tid               string   `json:"tid"`
		Oid               string   `json:"oid"`
	}
	cval, cookieName, err := o.cookies.ReadStateCookie(r)
	if err != nil {
		return "", "", errors.Wrap(err, "cookie.Client.ReadStateCookie()")
	}
	if cookieName == "" {
		return "", "", sessioninfo.NewLoginRefusal(sessioninfo.RefusedNoOIDCCookie, httpio.NewForbiddenMessage("No OIDC cookie"))
	}
	o.cookies.DeleteStateCookie(w, cookieName)
	pick, ok := simulated.PickIn(cval)
	if !ok {
		return "", "", sessioninfo.NewLoginRefusal(sessioninfo.RefusedNoOIDCCookie, httpio.NewForbiddenMessage("No OIDC cookie"))
	}

	var c claimsSimulated
	c.Tid = o.tenants.simulatedTenantID(skipAuthTenantID.String())
	c.Iss = issuerOf(o.authority, c.Tid)
	c.PreferredUsername = pick.Person
	c.Roles = pick.Roles
	c.Oid = uuid.NewV5(skipAuthOidNamespace, c.PreferredUsername).String()

	// Transfer the claims values to the input 'claims' variable
	cByte, err := json.Marshal(c)
	if err != nil {
		return "", "", errors.Wrap(err, "json.Marshal()")
	}
	if err := json.Unmarshal(cByte, claims); err != nil {
		return "", "", errors.Wrap(err, "json.Unmarshal()")
	}

	returnURL, _ = cval.GetString(internalcookie.ReturnURL)
	returnURL = internalcookie.SanitizeReturnURL(returnURL)

	oidcID, err := uuid.NewV4()
	if err != nil {
		return "", "", errors.Wrap(err, "uuid.NewV4()")
	}

	return returnURL, oidcID.String(), nil
}
