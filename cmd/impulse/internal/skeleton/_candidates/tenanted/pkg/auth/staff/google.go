package staff

import (
	"net/http"

	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/session/google"
)

// GoogleRegistration is the name the google registration goes under on the Auth: the
// segment of its login and callback routes (user/google/login), and the connection every
// link made through its Workspace carries. In development the simulated directory signs
// it in as APP_GOOGLE_USERNAME, or the shared APP_USERNAME when that is unset, with the
// groups APP_GOOGLE_ROLES or APP_ROLES name.
const GoogleRegistration = "google"

// GoogleSettings is how the application is known to Google for the google
// registration, read from the environment. An empty ClientID leaves the method
// unregistered, so an environment whose deployment gives the registration no client never
// offers it, and nothing in the build differs between environments. Under the session
// library's skipAuth build tag Google is simulated and no client is used: ClientID still
// says whether the method is registered, and beyond it only the fields the simulated
// sign-in presents are read.
type GoogleSettings struct {
	// AdministeredWorkspaces is the Workspaces the deployment administers, by domain, comma-separated, each one the registration admits: a sign-in from one carries the Workspace's own second factor, which the deployment vouches for (2-Step Verification enforced for everyone), and is not asked for the sign-in code; empty when the deployment administers none.
	AdministeredWorkspaces string
	// ClientID is the OAuth client's id; an empty one leaves the method unregistered, so the simulated directory needs a placeholder.
	ClientID string
	// ClientSecret is the OAuth client's secret.
	ClientSecret string
	// RedirectURL is the browser-facing callback Google returns the browser to: <base>/<outlet>/api/user/google/callback.
	RedirectURL string
}

// GoogleLogin sends the browser to Google, to sign in with an account the
// registration admits. Nil where the method is not registered: the generated router
// mounts the route and tells the login page of the method only where it is.
func (h *Handlers) GoogleLogin() http.HandlerFunc {
	return h.google.Login()
}

// GoogleCallback receives the browser back from Google, resolves the identity,
// applies the account rule and starts the session. Google has no directory-initiated
// logout, so there is no front-channel route: the session's own logout route ends it. Nil
// where the method is not registered.
func (h *Handlers) GoogleCallback() http.HandlerFunc {
	return h.google.Callback()
}

// registerGoogle hands the google registration's settings to the session
// library, before the first request. The library registers the method on the Auth where
// the registration has a client and answers nil where it has none (google.SignIn, on an
// empty ClientID), and a nil method's handlers are nil, so an environment whose
// deployment gives the registration no client never offers it. The library reads the
// registration's other settings only for a registration it makes, so that environment
// starts whatever they hold. The rule is the library's: nothing here checks for a
// client.
// The application is the authority for role membership (google.DisableRoleSync): Google
// proves who someone is and the application decides what they may do, so a sign-in
// neither reads nor changes the person's roles.
// A person Google verifies for the first time, who has no account, needs an invitation:
// the method is invite only until an administrator opens it to sign-up on the
// application's Sign-in page, and anyone else is refused (not_invited). A person
// admitted becomes a user under their verified email, with no password, linked by
// Google's immutable subject so a renamed account stays the same person; a user created
// beforehand under that email is linked and signed in.
// The slot admits any Google account, with any Workspace named beside it: a Workspace
// account's identity then carries its Workspace's domain as its connection, which is
// what a tenant's declaration names a Google directory by, and an account outside a
// Workspace carries the provider itself (google.AnyAccountConnection).
func registerGoogle(authSession *Session, accessClient *access.Client, settings *Settings) *google.Method {
	workspaces := googleSlot(settings)
	_ = accessClient

	return google.SignIn(authSession, GoogleRegistration, nil, &google.Config{
		ClientID:     settings.Google.ClientID,
		ClientSecret: settings.Google.ClientSecret,
		RedirectURL:  settings.Google.RedirectURL,
		Workspaces:   workspaces,
		RoleSync:     google.DisableRoleSync(),
		LoginURL:     settings.LoginURL,
	})
}

// googleSlot is the registration's organization slot, any Google account, with the
// Workspaces the deployment administers declared as attesting (AdministeredWorkspaces):
// a sign-in from one carries the Workspace's own second factor, which the deployment
// vouches for, and is not asked for the sign-in code. The session library reads the
// settings as the environment spells them and refuses one it cannot read when it makes
// the registration, so an environment that gives the registration no client is stopped
// by neither.
func googleSlot(settings *Settings) google.WorkspaceSet {
	return google.Workspaces(google.AnyWorkspace(), google.AnyGoogleAccount()).Administered(settings.Google.AdministeredWorkspaces)
}
