package members

import (
	"net/http"

	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/session/azure"
	"github.com/impulseframework/impulse/session/signin"
)

// DirectoryRegistration is the name the directory registration goes under on the Auth: the
// segment of its login, callback and front-channel logout routes (user/directory/login).
// In development the simulated directory signs it in as APP_DIRECTORY_USERNAME, or the
// shared APP_USERNAME when that is unset, with the roles APP_DIRECTORY_ROLES or APP_ROLES
// name.
const DirectoryRegistration = "directory"

// DirectorySettings is how the application is known to Microsoft for the directory
// registration, read from the environment. An empty ClientID leaves the method
// unregistered, so an environment whose deployment gives the registration no client never
// offers it, and nothing in the build differs between environments. Under the session
// library's skipAuth build tag the directory is simulated and no client is used: ClientID
// still says whether the method is registered, and RedirectURL is where the simulated
// sign-in returns.
type DirectorySettings struct {
	// TenantID is the tenant whose accounts the registration admits, by its tenant id (the tid claim, a GUID); the slot is validated at registration, so the simulated directory needs a well-formed placeholder.
	TenantID string
	// AdministeredTenants is the tenants the deployment administers, by tenant id, comma-separated, each one the registration admits: a sign-in from one carries the tenant's own second factor, which the deployment vouches for (a Conditional Access policy requiring multifactor authentication of everyone), and is not asked for the sign-in code; empty when the deployment administers none.
	AdministeredTenants string
	// ClientID is the app registration's application (client) id; an empty one leaves the method unregistered, so the simulated directory needs a placeholder.
	ClientID string
	// ClientSecret is the app registration's client secret.
	ClientSecret string
	// RedirectURL is the browser-facing callback the directory returns the browser to: <base>/<outlet>/api/user/directory/callback.
	RedirectURL string
}

// DirectoryLogin sends the browser to Microsoft, to sign in with an account the
// registration admits. Nil where the method is not registered: the generated router
// mounts the route and tells the login page of the method only where it is.
func (h *Handlers) DirectoryLogin() http.HandlerFunc {
	return h.directory.Login()
}

// DirectoryCallback receives the browser back from Microsoft, resolves the identity,
// applies the account rule and starts the session. Nil where the method is not
// registered.
func (h *Handlers) DirectoryCallback() http.HandlerFunc {
	return h.directory.Callback()
}

// DirectoryFrontChannelLogout ends the session Microsoft reports signed out: the
// front-channel logout the app registration names. Nil where the method is not
// registered.
func (h *Handlers) DirectoryFrontChannelLogout() http.HandlerFunc {
	return h.directory.FrontChannelLogout()
}

// registerDirectory hands the directory registration's settings to the session
// library, before the first request. The library registers the method on the Auth where
// the registration has a client and answers nil where it has none (azure.SignIn, on an
// empty ClientID), and a nil method's handlers are nil, so an environment whose
// deployment gives the registration no client never offers it. The library reads the
// registration's other settings only for a registration it makes, so that environment
// starts whatever they hold. The rule is the library's: nothing here checks for a
// client.
// The application is the authority for role membership (signin.DisableRoleSync): the
// directory proves who someone is and the application decides what they may do, so a
// sign-in neither reads nor changes the person's roles.
// A person Microsoft verifies for the first time, who has no account, needs an
// invitation, or the directory of a tenant that names a default role: the method is
// invite only and is never opened to sign-up, since nobody who signed up to this auth
// could be given a tenant, and anyone else is refused (not_invited). A person
// admitted becomes a user under their user principal name, with no password, linked by
// the directory's immutable tenant and object ids so a renamed account stays the same
// person; a user created beforehand under that name is linked and signed in.
func registerDirectory(authSession *Session, accessClient *access.Client, settings *Settings) *azure.Method {
	tenants := directorySlot(settings)
	_ = accessClient

	return azure.SignIn(authSession, DirectoryRegistration, nil, &azure.Config{
		Tenants:      tenants,
		ClientID:     settings.Directory.ClientID,
		ClientSecret: settings.Directory.ClientSecret,
		RedirectURL:  settings.Directory.RedirectURL,
		RoleSync:     signin.DisableRoleSync(),
		LoginURL:     settings.LoginURL,
	})
}

// directorySlot is the registration's organization slot, one tenant (TenantID), with the
// tenants the deployment administers declared as attesting (AdministeredTenants): a
// sign-in from one carries the tenant's own second factor, which the deployment vouches
// for, and is not asked for the sign-in code. The session library reads the settings as
// the environment spells them and refuses one it cannot read when it makes the
// registration, so an environment that gives the registration no client is stopped by
// neither. bedrock reads the registration's tenant shape from this function, for the app
// registration's supported account types.
func directorySlot(settings *Settings) azure.TenantSet {
	return azure.Tenant(settings.Directory.TenantID).Administered(settings.Directory.AdministeredTenants)
}
