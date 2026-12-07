package staff

import (
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/session"
)

// PasswordRegistration is the name the password method is registered under on the Auth,
// always password: the segment of its login route (user/password/login). A password
// sign-in is checked against the user's hash in the users table; the bootstrap creates
// the development logins with their passwords, and a deployed environment starts from the
// first administrator the migrate command invites (foothold.go), who chooses a password
// from the mailed link, the rest coming from its
// administration surface, from the invitations it mails and, while an administrator has
// the method open to sign-up, from the strangers who sign up from a mailed link.
const PasswordRegistration = "password"

// RegisterPassword registers the password method on the Auth, before the first request.
// Whether a stranger may sign up through it is no option here: the method is invite
// only until an administrator opens it to sign-up in the running application.
func (*Settings) RegisterPassword(authSession *Session, _ *access.Client) {
	session.PasswordSignIn(authSession)
}
