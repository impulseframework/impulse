// Package members is the members auth: the people who sign in through the organization's
// directory (OpenID Connect against Google) and hold their roles in the members permission
// store.
//
// The directory proves who someone is and says what they may do. Role membership is the
// directory's (google.RoleSync): every sign-in reconciles the person's roles to the
// Google Groups the directory places them in and removes any it does not name, so nothing
// in the application assigns roles in this store and the bootstrap seeds none. The
// directory decides who is a super administrator too: a group that names the Super
// Administrator role gives it, and the role goes when the directory stops naming it. The roles
// are held by the id of the member's account, which is how the permission store names a
// person. A global role is held in the global partition and a domain role in every
// sector, so one membership reaches every sector, the ones seeded today and the ones
// created later. The application-run alternative, google.DisableRoleSync, leaves role
// membership to the application, so one registration is never both.
//
// A member's account is made by their first sign-in, under the name the directory
// presents. The development bootstrap makes the accounts of the members the demo world's
// rows name (cmd/bootstrap/users.json, "members") ahead of that, without a password and
// under fixed ids, so a seeded row can say whose it is; the member's first sign-in finds
// the account under the directory's sign-in name and links to it.
//
// An auth is a package. It owns its session manager, one Auth session with the sign-in
// methods registered on it, here the directory alone, with its own session, user,
// identity, auth event and pending sign-in tables and cookie; its permission store, with
// its own table prefix; and its role configuration. A site or an outlet binds to an auth
// by composing its handlers, and two auths on one database and one host never collide,
// because everything an auth names carries its name. The same name in this auth and in
// another is two unrelated principals.
//
// Nobody invites a client: the directory's groups name a member's roles, and the sync
// that writes them at every sign-in removes a role they do not name, so a role an
// invitation gave would be gone at the person's next sign-in. A member's address is the
// one the directory verified, held beside the username.
//
// Whether a session then carries a second factor is the auth's sign-in setting (the
// Sign-in page), which the session library reads at every sign-in. The company's
// directory attests for its people when the deployment says the fleet administers it,
// and otherwise the login page runs the sign-in code the auth mails.
//
// Demonstrates: auth.directory-roles, auth.two-populations, auth.skipauth-directory, auth.login-refusal-code, auth.second-factor, auth.attested-directory.
package members

import (
	"context"
	_ "embed" // the role file rides in the binary
	"time"

	cloudspanner "cloud.google.com/go/spanner"
	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/identity"
	"github.com/impulseframework/impulse/lodestar/pkg/auth"
	"github.com/impulseframework/impulse/lodestar/pkg/identity/membersidentity"
	"github.com/impulseframework/impulse/session"
	"github.com/impulseframework/impulse/session/google"
	"github.com/impulseframework/impulse/session/signin"
)

const (
	// Name is the auth's name. It is the name of this package's directory, the name
	// generation knows the auth by, the name a @subjectSet says in its auth: part,
	// the name the role file carries ("auth" in roles.json) and is handed over under
	// (access.WithDefaultRoles(Roles(), Name)), and the cookie its sessions ride in.
	// It is not a setting: an engine handed a name generation does not know, or a
	// role file that carries another name, refuses to open, so renaming the auth
	// renames the directory, this constant and the role file's "auth" together.
	Name = "members"
	// TablePrefix is the name's PascalCase form, which prefixes every table the auth owns
	// (session.TablesWithPrefix), which schema/migrations creates: the sessions and users
	// of the Auth session (a user keyed by the directory's immutable subject through the
	// identities table, so a renamed account stays the same person), the auth events each
	// session records, the pending sign-ins that wait for a confirmation or an MFA step,
	// the sign-in attempts the library counts per name (the mail it sends is counted there
	// too, under the address), the mail links, the audit records, and the second factor's
	// codes and remembered browsers.
	TablePrefix = "Members"

	// XSRFCookie is the cookie the auth issues its XSRF token in. It carries the auth's name
	// so two auths on one host never overwrite each other's token; the browser echoes it in
	// the X-XSRF-TOKEN header, so the web app that binds to this auth names the same cookie.
	XSRFCookie = Name + "-xsrf"

	// DirectoryRegistration is the name the directory is registered under on the Auth:
	// the segment of its login and callback routes (user/directory/login). In
	// development its button opens the development sign-in page, where the person is
	// picked or typed and the groups they are in ticked.
	DirectoryRegistration = "directory"

	// Application is the portal's name as the mail the auth sends says it: the name the
	// portal's brand declares (web/portal/brand.json), which impulse brand writes here.
	Application = "Lodestar Client Portal"
)

// rolesFile is the auth's default roles: what a client may do, in the lowercase names the
// directory's groups carry. The file travels with the binary and is handed to the
// permission engine at New; the store holds no row for these roles, and who holds them is
// the directory's business.
//
//go:embed roles.json
var rolesFile []byte

// Roles returns the auth's role file.
func Roles() access.RoleFile {
	return access.RoleFile(rolesFile)
}

// Settings are the auth's environment-derived settings.
type Settings struct {
	// CookieKey encrypts and authenticates session cookies: a Base64-encoded string of at
	// least 32 bytes of cryptographically secure random data.
	CookieKey string
	// SessionTimeout is the idle timeout of a browser session.
	SessionTimeout time.Duration
	// LoginURL is the browser page a refused login returns to, with the reason as a code
	// in the query (?code=, a sessioninfo.LoginRefusalCode, never text): the login page of
	// the surface that binds to this auth, which holds the sentence for each code.
	LoginURL string
	// Directory identifies the application to the directory that verifies its logins.
	Directory auth.Directory
	// Collection is the generated permission collection: the resources, permissions and
	// fields the release declares, which the permission engine holds every grant to. The
	// role file validates against it when the engine opens, a grant written to a custom
	// role is refused unless the collection lists what it names, and a stored grant that
	// names anything else is skipped and reported each time the policy loads. The router
	// package generates it (router.Collection()) and imports this one, so the
	// configuration passes it in. Required; New refuses nil, a nil
	// pointer of a collection's type included (access.IsNilCollection).
	Collection access.PermissionCollection
	// Signals is the application's live service, which carries the engine's
	// policy-change hints between the application's instances (identity.PolicySignal over
	// it): the engine announces after every policy write it makes (the directory sync's at
	// login) and rereads on every hint it receives, the heartbeat left as the backstop.
	// Required.
	Signals identity.PolicySignals
	// TenantDeclarations reads what a sector declares about who may enter it, in the
	// sign-in's transaction: the generated reader over the Sector record and its
	// directories (app.NewSectorDeclarationReader), which the sign-in rule decides with.
	// Required; New refuses nil.
	TenantDeclarations signin.DeclarationReader[*cloudspanner.ReadWriteTransaction]
	// Mail is how the auth sends its address verifications: the configuration's sender,
	// and the portal's login page as an absolute URL, where every link leads. Required;
	// New refuses a nil sender.
	Mail auth.Mail
}

// Session is the auth's session manager: one Auth session over the Spanner store, whose
// hooks are typed to the store's transaction, as the generated opening builds it.
type Session = membersidentity.Session

// Auth is the members auth: its permission store and its session manager with the
// directory registered on it.
type Auth struct {
	access   *access.Client
	handlers *Handlers
	// identity is the auth's identity client: the generated management of the members
	// (pkg/identity), built over the engine and the session manager above.
	identity *membersidentity.Client
}

// Handlers is the auth's served surface, the shape the generated router names for the
// portal outlet (router.PortalSession): the Auth's middleware and handlers, what the
// login page is told, the pending sign-in handlers, and the directory's handlers, which
// the generated router reads from the Auth by the registration's name
// (session.Auth.SignInHandlers), as the generated opening builds it.
type Handlers = membersidentity.Handlers

// New opens the auth through its generated opening (membersidentity.Open), handing it
// what the application alone knows: its settings, its role file, the words its mail says
// and the registration of its directory. The opening is written by the generator from the
// generate program's declarations and is rewritten on every run. An Auth has one
// sign-in rule, and the opening sets it here, the tenant rule: the members hand it none of
// their own to ask after it (SignInRule of the Opening), and a SetSignInPolicy call after
// the opening would panic when the auth opens.
//
// The members' engine defines the framework's Super Administrator role as every auth's
// does, and the generated management names no method that gives a role
// (membersidentity.SuperAdministratorMethods is empty): the directory's groups name a
// client's roles, that one among them. The directory decides who is a super
// administrator of the members, the sync gives the role to a client it names for it and
// takes it from one it no longer names, and the bootstrap seeds none. The library's own
// second factor for a holder holds nobody here: every member signs in through the
// directory, which writes the roles, and there the directory is the authority. While the
// members' sign-in setting requires a second factor, it is asked of every member.
//
// The sign-in rule is the library's tenant policy, the same rule the crew auth's opening
// sets, so the two populations are admitted alike: a client's sign-in names their roles
// (the directory's groups), which the rule admits on the library's checks, and a sign-in
// the directory names no roles for is decided by the client's sectors' declarations. No
// invitation gives a client a role, so the opening sets no hook that gives one; the one
// it sets is the sign-in's, which announces the sign-in to the open pages.
func New(ctx context.Context, db *cloudspanner.Client, settings *Settings) (*Auth, error) {
	opened, err := membersidentity.Open(ctx, db, &membersidentity.Opening{
		Collection:         settings.Collection,
		Signals:            settings.Signals,
		Mail:               session.MailSettings{Sender: settings.Mail.Sender, Application: Application, LoginURL: settings.Mail.LoginURL},
		CookieKey:          settings.CookieKey,
		SessionTimeout:     settings.SessionTimeout,
		XSRFCookie:         XSRFCookie,
		Roles:              Roles(),
		Methods:            settings,
		TenantDeclarations: settings.TenantDeclarations,
	})
	if err != nil {
		return nil, errors.Wrap(err, "membersidentity.Open()")
	}

	return &Auth{access: opened.Access, handlers: opened.Handlers, identity: opened.Identity}, nil
}

// RegisterDirectory registers the members' directory on the Auth, before the first
// request, under DirectoryRegistration.
//
// The directory's groups are the source of role membership, read through the Cloud
// Identity Groups API with the person's own sign-in token, as far as the configured
// lookup reaches: the groups they are a direct member of, or with the nested lookup the
// groups above those too, level by level. Under the session library's skipAuth build
// tag the lookup is simulated: every sign-in is in the groups of the roles ticked on the
// development sign-in page, or named in its address. The
// lookup's setting is handed to the library as it is written
// (google.GroupLookupSetting), which refuses a value that is neither when it makes the
// registration.
//
// The directory, registered before the first request. The directory is the authority
// for role membership: every sign-in reconciles the person's roles to the Google Groups
// the directory places them in (those named by the group prefix), removing any it does
// not name, and a sign-in naming no known role is refused. A global role is written in
// the global partition and a domain role in every sector, so the sync keeps no list of
// sectors. Hand-assigned roles do not survive it, so nothing in the application assigns
// roles in this store.
// The organization slot is the members' one Workspace, named by the connection setting
// (the name every link carries) and checked against the hosted domain, declared
// attesting where the deployment says the fleet administers it
// (auth.Directory.Administered), so a member's sign-in carries the Workspace's second
// factor and is never asked for the code. The account rule is the library's standard
// one, members of the directory: an identity the directory verifies for the first time
// becomes a member under the verified email, with no password (the directory is their
// only way in), linked by the directory's immutable subject so a renamed account stays
// the same person at the next sign-in. The session library makes the registration only
// where the deployment gives it a client: an empty client ID leaves it unregistered,
// whatever the directory's other settings hold, so an environment with no client does
// not offer it and nothing in the build differs. Nothing here checks for the client.
func (s *Settings) RegisterDirectory(membersSession *Session, engine *access.Client) {
	google.SignIn(membersSession, DirectoryRegistration, nil, &google.Config{
		ClientID:     s.Directory.ClientID,
		ClientSecret: s.Directory.ClientSecret,
		RedirectURL:  s.Directory.RedirectURL,
		Workspaces:   s.Directory.Workspace(),
		RoleSync:     google.RoleSync(engine.UserManager(), s.Directory.GroupPrefix, google.GroupLookupSetting(s.Directory.GroupLookup)),
		LoginURL:     s.LoginURL,
	})
}

// Access returns the auth's permission engine: the handlers check against it, and its
// UserManager writes roles, grants, and role assignments.
func (a *Auth) Access() *access.Client {
	return a.access
}

// Session returns the auth's session manager.
func (a *Auth) Session() *Session {
	return a.handlers.Session
}

// Handlers returns the auth's served surface.
func (a *Auth) Handlers() *Handlers {
	return a.handlers
}

// Identity returns the members' identity client: what the generated lists and methods
// that manage the members run over (pkg/identity/membersidentity).
func (a *Auth) Identity() *membersidentity.Client {
	return a.identity
}

// Close waits for the mail the auth is still sending, then releases the permission
// engine (session.AuthAPI.WaitForMail): the configuration closes the auth once the
// server has stopped and before it closes the database.
func (a *Auth) Close() error {
	a.handlers.Session.API().WaitForMail()
	if err := a.access.Close(); err != nil {
		return errors.Wrap(err, "access.Client.Close()")
	}

	return nil
}
