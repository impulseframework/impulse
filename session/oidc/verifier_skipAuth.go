//go:build skipAuth

package oidc

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/httpio"
	"github.com/impulseframework/impulse/session/cookie"
	internalcookie "github.com/impulseframework/impulse/session/internal/cookie"
	"github.com/impulseframework/impulse/session/internal/simulated"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/signin"
)

var _ Authenticator = &Verifier{}

// simulatedSubjectPrefix is what the simulated sub claim starts with: the username
// follows, so each simulated user has one durable identity under the provider.
const simulatedSubjectPrefix = "skipauth-"

// Verifier is the generic method's Authenticator in the simulated build, where
// authentication is skipped for development: no provider is reached, and the callback
// signs in the person the login route's address named.
type Verifier struct {
	issuer      string
	redirectURL string
	cookies     signin.StateCookies
	loginURL    string
}

// NewVerifier returns the simulated verifier. The issuer is kept so the simulated
// claims name it, as a verified token's iss would; the client and the scopes are
// accepted and unused.
func NewVerifier(cookies signin.StateCookies, issuer, _, _, redirectURL string, _ []string) *Verifier {
	return &Verifier{issuer: issuer, redirectURL: redirectURL, cookies: cookies}
}

// SetLoginURL sets where refused and pending sign-ins are sent.
func (v *Verifier) SetLoginURL(url string) {
	v.loginURL = url
}

// LoginURL is where refused and pending sign-ins are sent.
func (v *Verifier) LoginURL() string {
	if v.loginURL == "" {
		return defaultLoginURL
	}

	return v.loginURL
}

// AuthCodeURL writes the state cookie, holding the return address and the pick the
// login route put into ctx (the person and the roles its address named), and sends the
// browser straight to the callback: no provider is asked. A login that carries no pick
// writes a state cookie with no person, which the callback refuses. The login options
// are accepted and unused: nothing is chosen.
func (v *Verifier) AuthCodeURL(ctx context.Context, w http.ResponseWriter, returnURL string, _ signin.LoginOptions) (string, error) {
	cval := cookie.NewValues().SetString(internalcookie.ReturnURL, returnURL)
	if pick, ok := simulated.PickFrom(ctx); ok {
		if err := pick.WriteTo(cval); err != nil {
			return "", errors.Wrap(err, "simulated.Pick.WriteTo()")
		}
	}
	v.cookies.WriteStateCookie(w, cval)

	return v.redirectURL, nil
}

// Verify populates claims with simulated ID token claims and returns the path the
// browser goes to next. The claims carry the person the state cookie's pick names as
// the preferred username, the email (verified) and the name, the roles the pick names,
// the registration's issuer, and a sub derived from the username, so repeated logins
// resolve to one identity. A state cookie that holds no person is refused as a missing
// one is.
func (v *Verifier) Verify(_ context.Context, w http.ResponseWriter, r *http.Request, claims any) (string, error) {
	cval, cookieName, err := v.cookies.ReadStateCookie(r)
	if err != nil {
		return "", errors.Wrap(err, "signin.StateCookies.ReadStateCookie()")
	}
	if cookieName == "" {
		return "", sessioninfo.NewLoginRefusal(sessioninfo.RefusedNoOIDCCookie, httpio.NewForbiddenMessage("No OIDC cookie"))
	}
	v.cookies.DeleteStateCookie(w, cookieName)
	pick, ok := simulated.PickIn(cval)
	if !ok {
		return "", sessioninfo.NewLoginRefusal(sessioninfo.RefusedNoOIDCCookie, httpio.NewForbiddenMessage("No OIDC cookie"))
	}

	username := pick.Person
	simulatedClaims := map[string]any{
		"iss": v.issuer, "sub": simulatedSubjectPrefix + username, "email": username, "email_verified": true,
		"preferred_username": username, "name": username, "roles": pick.Roles,
	}
	raw, err := json.Marshal(simulatedClaims)
	if err != nil {
		return "", errors.Wrap(err, "json.Marshal()")
	}
	if err := json.Unmarshal(raw, claims); err != nil {
		return "", errors.Wrap(err, "json.Unmarshal()")
	}

	returnURL, _ := cval.GetString(internalcookie.ReturnURL)

	return internalcookie.SanitizeReturnURL(returnURL), nil
}
