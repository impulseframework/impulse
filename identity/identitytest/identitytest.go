// Package identitytest holds what an application's tests put where the identity package
// asks for a session manager they do not serve.
package identitytest

import (
	"context"
	"time"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/identity"
	"github.com/impulseframework/impulse/session"
	"github.com/impulseframework/impulse/session/sessioninfo"
)

// NoSessions stands where a suite serves no session manager, as the authorization matrix
// does: a denied case is answered before any method runs, so nothing here is ever hashed
// or mailed, the one list it is asked through (how a person signs in) is asked about
// nobody, and an invitation whose check passed is told so where its link would be made.
type NoSessions struct{}

var _ identity.SessionAPI = NoSessions{}

// PrepareInvitation refuses: there is no session manager to make the invitation's link.
func (NoSessions) PrepareInvitation(context.Context, *session.InvitationRequest) (session.PreparedInvitation, error) {
	return nil, errors.New("the authorization matrix serves no session manager")
}

// SignInMethods names no method: the matrix registers none, and a denied case reads none.
func (NoSessions) SignInMethods() []session.RegisteredMethod {
	return nil
}

// SignsInThrough names no method: the matrix registers none.
func (NoSessions) SignsInThrough(sessioninfo.AuthMethod, string) []string {
	return nil
}

// DirectoryName names no directory: the matrix registers no sign-in method.
func (NoSessions) DirectoryName(sessioninfo.AuthMethod, string) (name, label string) {
	return "", ""
}

// TenantName names no tenant: the matrix gives the session library no tenant names.
func (NoSessions) TenantName(accesstypes.Domain) string {
	return ""
}

// SessionTimeout answers ten minutes, the session library's own default: the suite sets
// none.
func (NoSessions) SessionTimeout() time.Duration {
	return 10 * time.Minute
}

// SignInFailureLimit answers five failed sign-ins, the session library's own default:
// the suite sets none.
func (NoSessions) SignInFailureLimit() int {
	return 5
}

// RequestAddressChange mails nobody: there is no session manager here to mail through,
// and it says so.
func (NoSessions) RequestAddressChange(context.Context, impulse.UUID, string, session.AskedBy) error {
	return errors.New("the authorization matrix serves no session manager")
}

// SendPasswordReset mails nobody: there is no session manager here to mail through, and
// it says so.
func (NoSessions) SendPasswordReset(context.Context, impulse.UUID, session.AskedBy) error {
	return errors.New("the authorization matrix serves no session manager")
}

// EndPasswordResetLinks withdraws nothing: no link was mailed here.
func (NoSessions) EndPasswordResetLinks(context.Context, impulse.UUID) error {
	return nil
}

// NoticeFactorReset tells nobody: no mail is sent here.
func (NoSessions) NoticeFactorReset(context.Context, impulse.UUID) error {
	return nil
}
