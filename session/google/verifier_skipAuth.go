//go:build skipAuth

// Package google is the Google Workspace sign-in method, where
// authentication is skipped for development by using the skipAuth build tag
package google

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/httpio"
	"github.com/impulseframework/impulse/session/cookie"
	internalcookie "github.com/impulseframework/impulse/session/internal/cookie"
	"github.com/impulseframework/impulse/session/internal/simulated"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/signin"
)

var _ Authenticator = &OIDC{}

const defaultLoginURL = "/login"

// OIDC implements the Authenticator interface for OpenID Connect authentication.
type OIDC struct {
	redirectURL string
	workspaces  WorkspaceSet
	cookies     signin.StateCookies
	loginURL    string
}

// NewOIDC returns a new OIDC Authenticator. The scopes are accepted and unused: the
// simulated Verify hands back no access token, and the simulated group lookup reads the
// roles the login route's address named instead.
func NewOIDC(cookies signin.StateCookies, _, _, redirectURL string, workspaces WorkspaceSet, _ ...string) *OIDC {
	return &OIDC{
		redirectURL: redirectURL,
		workspaces:  workspaces,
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
// browser straight to the callback: Google is not asked. A login that carries no pick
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
// It populates 'claims' with simulated ID Token claims for the person the state cookie's
// pick names and returns the URL to redirect to following successful authentication. A
// state cookie that holds no person is refused as a missing one is. Nothing was
// exchanged, so there is no access token: in its place the simulated lookup is handed
// the roles the pick named, joined with commas, which it answers the person's groups by.
func (o *OIDC) Verify(_ context.Context, w http.ResponseWriter, r *http.Request, claims any) (returnURL, accessToken string, err error) {
	type claimsSimulated struct {
		Iss           string `json:"iss"`
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		Hd            string `json:"hd"`
		Sub           string `json:"sub"`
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

	username := pick.Person
	c := claimsSimulated{
		Iss:           IssuerURL,
		Email:         username,
		EmailVerified: true,
		Hd:            o.workspaces.simulatedHostedDomain(),
		Sub:           "skipauth-" + username,
	}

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

	return returnURL, strings.Join(pick.Roles, ","), nil
}
