package session

import (
	"net/http"

	"github.com/impulseframework/impulse/session/signin"
)

// The generated router asks an outlet's session surface for each of the Auth's handlers
// under one flat name (PendingStatus, InvitationOpen, EmailAdd, PasswordLogin and so on).
// The Auth answers each of those names itself with the handler its grouped accessor
// returns, so an application's handlers type embeds the Auth and writes none of them.

// PendingStatus reports the sign-in that waits for a password confirmation or for the
// second factor, if any. It is Pending().Status(), under the name the generated router
// asks for.
func (a *Auth[S, U, Tx]) PendingStatus() http.HandlerFunc {
	return a.Pending().Status()
}

// PendingConfirmWithPassword completes a waiting sign-in with the user's password. It is
// Pending().ConfirmWithPassword(), under the name the generated router asks for where
// the Auth has the password method.
func (a *Auth[S, U, Tx]) PendingConfirmWithPassword() http.HandlerFunc {
	return a.Pending().ConfirmWithPassword()
}

// PendingCancel discards a waiting sign-in. It is Pending().Cancel(), under the name the
// generated router asks for.
func (a *Auth[S, U, Tx]) PendingCancel() http.HandlerFunc {
	return a.Pending().Cancel()
}

// PendingSendCode mails the sign-in code to the address of the person whose sign-in
// waits for the second factor, and again when they ask for another. It is
// Pending().SendCode(), under the name the generated router asks for.
func (a *Auth[S, U, Tx]) PendingSendCode() http.HandlerFunc {
	return a.Pending().SendCode()
}

// PendingVerifyCode completes a waiting sign-in with the code the person was mailed,
// remembering the browser when they ask. It is Pending().VerifyCode(), under the name
// the generated router asks for.
func (a *Auth[S, U, Tx]) PendingVerifyCode() http.HandlerFunc {
	return a.Pending().VerifyCode()
}

// PendingEnrollEmail takes the address the sign-in code goes to, from a person whose
// sign-in waits for the second factor and who holds no address yet. It is
// Pending().EnrollEmail(), under the name the generated router asks for.
func (a *Auth[S, U, Tx]) PendingEnrollEmail() http.HandlerFunc {
	return a.Pending().EnrollEmail()
}

// InvitationOpen reads the invitation a mailed link carries: where it seats the invitee
// and how they may accept it, for the login page to offer. It is Invitation().Open(),
// under the name the generated router asks for.
func (a *Auth[S, U, Tx]) InvitationOpen() http.HandlerFunc {
	return a.Invitation().Open()
}

// InvitationAccept accepts an invitation as the signed-in person, or as a person who
// signs in through a registration the invitation admits: the roles it names are seated
// once the link is consumed. It is Invitation().Accept(), under the name the generated
// router asks for.
func (a *Auth[S, U, Tx]) InvitationAccept() http.HandlerFunc {
	return a.Invitation().Accept()
}

// InvitationSignUp starts the acceptance of an invitation as a stranger with a new
// password. The link only opened the invitation, so nothing is made yet: the sign-up
// waits for the code mailed to the invited address. The code entered, the invitee
// becomes a user under the sign-in name they give, with the address verified by the
// code, seated in the roles the invitation names. It is Invitation().SignUp(), under the
// name the generated router asks for where the Auth has the password method.
func (a *Auth[S, U, Tx]) InvitationSignUp() http.HandlerFunc {
	return a.Invitation().SignUp()
}

// EmailAdd starts an address change for the signed-in person: a verification link is
// mailed to the address, and nothing is stored until it is followed. It is
// Email().Add(), under the name the generated router asks for.
func (a *Auth[S, U, Tx]) EmailAdd() http.HandlerFunc {
	return a.Email().Add()
}

// EmailVerify completes an address change from its link: the address is stored
// verified. It is Email().Verify(), under the name the generated router asks for.
func (a *Auth[S, U, Tx]) EmailVerify() http.HandlerFunc {
	return a.Email().Verify()
}

// EmailConfirm confirms an address an administrator set for a person, from the link
// mailed to the new address: the account holds the address it had until then. The
// reader of the link confirms it signed in or not, since they may have lost the mailbox
// their sign-in code goes to. It is Email().Confirm(), under the name the generated
// router asks for.
func (a *Auth[S, U, Tx]) EmailConfirm() http.HandlerFunc {
	return a.Email().Confirm()
}

// SignUpStart mails a sign-up link to the address a stranger gives; an address already
// held gets a notice instead, and the caller learns neither. The three sign-up routes
// answer 404 while the password method is invite only, which it is until an
// administrator opens it to sign-up on the application's Sign-in page. It is
// SignUp().Start(), under the name the generated router asks for where the Auth has the
// password method.
func (a *Auth[S, U, Tx]) SignUpStart() http.HandlerFunc {
	return a.SignUp().Start()
}

// SignUpOpen reads the sign-up a mailed link carries, for the login page to offer the
// form. It is SignUp().Open(), under the name the generated router asks for where the
// Auth has the password method.
func (a *Auth[S, U, Tx]) SignUpOpen() http.HandlerFunc {
	return a.SignUp().Open()
}

// SignUpComplete creates the user from the link, with the password they choose and the
// address verified, and starts their session. It is SignUp().Complete(), under the name
// the generated router asks for where the Auth has the password method.
func (a *Auth[S, U, Tx]) SignUpComplete() http.HandlerFunc {
	return a.SignUp().Complete()
}

// FirstPasswordSendCode mails the signed-in person who has no password, because they
// have only ever signed in through a directory, the code they choose their first one
// with, at the address their account holds confirmed. Whoever asks must read that
// mailbox to finish, so the password is tied to it. It is FirstPassword().SendCode(),
// under the name the generated router asks for where the Auth has the password method.
func (a *Auth[S, U, Tx]) FirstPasswordSendCode() http.HandlerFunc {
	return a.FirstPassword().SendCode()
}

// FirstPasswordSet gives the signed-in person who has no password the one they choose,
// with the code they were mailed. An account that has a password changes it with the
// old one (PasswordChange). It is FirstPassword().Set(), under the name the generated
// router asks for where the Auth has the password method.
func (a *Auth[S, U, Tx]) FirstPasswordSet() http.HandlerFunc {
	return a.FirstPassword().Set()
}

// PasswordResetRequest takes a person's own request for a link that resets their
// password, served while an administrator has turned that on: the answer is the same
// whether or not the address has an account, and an address with none is mailed
// nothing. It is PasswordReset().Request(), under the name the generated router asks
// for where the Auth has the password method.
func (a *Auth[S, U, Tx]) PasswordResetRequest() http.HandlerFunc {
	return a.PasswordReset().Request()
}

// PasswordResetOpen opens a password reset link, the person's own or one an
// administrator sent, and answers the username it resets the password of. It is
// PasswordReset().Open(), under the name the generated router asks for where the Auth
// has the password method.
func (a *Auth[S, U, Tx]) PasswordResetOpen() http.HandlerFunc {
	return a.PasswordReset().Open()
}

// PasswordResetComplete sets the new password a reset link's reader chose: the link is
// spent, the old password is refused from then on, every session of the person ends,
// and they sign in with the new password. It is PasswordReset().Complete(), under the
// name the generated router asks for where the Auth has the password method.
func (a *Auth[S, U, Tx]) PasswordResetComplete() http.HandlerFunc {
	return a.PasswordReset().Complete()
}

// DeviceAuthorize starts a command-line client's device authorization ({"client_id",
// "outlet"}, form-encoded or JSON): the client is told the code the person types and
// the device code it polls with. It is Device().Authorize(), which the generated router
// mounts under the machine outlet whose tokens this Auth issues, in front of the token
// check.
func (a *Auth[S, U, Tx]) DeviceAuthorize() http.HandlerFunc {
	return a.Device().Authorize()
}

// DeviceToken answers the client's polls (grant_type device_code) with its access and
// refresh tokens once a person approved, and exchanges a refresh token for the next
// pair (grant_type refresh_token); a rotated refresh token presented again revokes the
// grant's family. It is Device().Token(), which the generated router mounts beside
// DeviceAuthorize.
func (a *Auth[S, U, Tx]) DeviceToken() http.HandlerFunc {
	return a.Device().Token()
}

// DeviceLookup answers the approval page which client asks, for which outlet, for the
// code the person typed (?userCode=). It is Device().Lookup(), under the name the
// generated router asks for.
func (a *Auth[S, U, Tx]) DeviceLookup() http.HandlerFunc {
	return a.Device().Lookup()
}

// DeviceApprove approves the device authorization the signed-in person's code names
// ({"userCode"}), as them: the client's next poll receives tokens acting as them. It is
// Device().Approve(), under the name the generated router asks for.
func (a *Auth[S, U, Tx]) DeviceApprove() http.HandlerFunc {
	return a.Device().Approve()
}

// DeviceDeny denies the device authorization the code names ({"userCode"}). It is
// Device().Deny(), under the name the generated router asks for.
func (a *Auth[S, U, Tx]) DeviceDeny() http.HandlerFunc {
	return a.Device().Deny()
}

// TokensList lists the signed-in person's live tokens: the application tokens they
// issued and the tokens of the device grants they approved, never a secret. It is
// ApplicationTokens().List(), under the name the generated router asks for.
func (a *Auth[S, U, Tx]) TokensList() http.HandlerFunc {
	return a.ApplicationTokens().List()
}

// TokensCreate issues an application token for a program of the signed-in person's own
// ({"name", "outlet", "expiresIn"}), the secret shown this once. It is
// ApplicationTokens().Create(), under the name the generated router asks for.
func (a *Auth[S, U, Tx]) TokensCreate() http.HandlerFunc {
	return a.ApplicationTokens().Create()
}

// TokensRevoke revokes one of the signed-in person's tokens ({"id"}), a device grant's
// with its family. It is ApplicationTokens().Revoke(), under the name the generated
// router asks for.
func (a *Auth[S, U, Tx]) TokensRevoke() http.HandlerFunc {
	return a.ApplicationTokens().Revoke()
}

// PasswordLogin checks a username and password and starts the session. It is the
// password method's Login (PasswordSignIn), under the name the generated router asks
// for, and nil where no password method is registered on the Auth.
func (a *Auth[S, U, Tx]) PasswordLogin() http.HandlerFunc {
	password := a.passwordMethod()
	if password == nil {
		return nil
	}

	return password.Login()
}

// PasswordChange changes the signed-in user's password, given the old one. It is the
// password method's ChangeUserPassword, under the name the generated router asks for,
// and nil where no password method is registered on the Auth.
func (a *Auth[S, U, Tx]) PasswordChange() http.HandlerFunc {
	password := a.passwordMethod()
	if password == nil {
		return nil
	}

	return password.ChangeUserPassword()
}

// PasswordRemove removes the signed-in user's password, given the password, once they
// sign in through a directory; a user with no other way in keeps it. It is the password
// method's RemoveUserPassword, under the name the generated router asks for, and nil
// where no password method is registered on the Auth.
func (a *Auth[S, U, Tx]) PasswordRemove() http.HandlerFunc {
	password := a.passwordMethod()
	if password == nil {
		return nil
	}

	return password.RemoveUserPassword()
}

// PasswordStrength answers how strong a password is while a person types it, before it
// is set. It is the password method's Strength, under the name the generated router
// asks for, and nil where no password method is registered on the Auth.
func (a *Auth[S, U, Tx]) PasswordStrength() http.HandlerFunc {
	password := a.passwordMethod()
	if password == nil {
		return nil
	}

	return password.Strength()
}

// SignInHandlers answers the login, callback and front-channel logout of the redirect
// sign-in registered under name (RegisterExternal, which the method packages' SignIn
// reaches): the generated router reads a redirect sign-in's handlers here by its
// registration's name, so the code that registers a method keeps no handle to serve it.
// Where nothing is registered under name, as for a registration its method package did
// not make for want of a client, every handler is nil, and the router mounts none of its
// routes.
func (a *Auth[S, U, Tx]) SignInHandlers(name string) signin.Handlers {
	a.methods.mu.Lock()
	defer a.methods.mu.Unlock()

	external, ok := a.methods.external[name]
	if !ok {
		return signin.Handlers{}
	}

	return external.handlers
}

// passwordMethod is the password method's handlers as PasswordSignIn registered them,
// nil while it is not registered, read under the methods' lock so the read never races
// a registration.
func (a *Auth[S, U, Tx]) passwordMethod() *PasswordMethod {
	a.methods.mu.Lock()
	defer a.methods.mu.Unlock()

	return a.methods.passwordHandlers
}
