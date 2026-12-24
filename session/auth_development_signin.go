//go:build !skipAuth

package session

import (
	"context"
	"net/http"

	"github.com/impulseframework/impulse/session/signin"
)

// developmentSignIn is the login route's hook before the method's Begin. The development
// sign-in page, and the person and the roles a login route's address names, exist in
// the skipAuth build alone (auth_development_signin_skipAuth.go). In this build the hook
// reads nothing of the request and writes nothing: it hands ctx on as it came, so the
// login route goes to the provider whatever the address holds.
func (a *Auth[S, U, Tx]) developmentSignIn(ctx context.Context, _ http.ResponseWriter, _ *http.Request, _ string, _ *signin.Method) (next context.Context, answered bool, err error) {
	return ctx, false, nil
}
