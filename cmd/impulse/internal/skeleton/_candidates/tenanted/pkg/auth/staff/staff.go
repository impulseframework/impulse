// Package staff is the staff auth: the people who sign in to the console, who hold their roles in the
// staff permission store.
//
// An auth is a package. It owns its session manager, one Auth session with the sign-in
// methods registered on it, with its own session, user, identity, auth
// event, pending sign-in, sign-in attempt, mail link, sign-in code and trusted device
// tables and cookies; its permission
// store, with its own table prefix, whose engine signals policy changes to the
// application's other instances through the live service; and its role file, embedded
// beside it, so the release's default roles travel with the binary. Each method is its
// own file in this package, named for its registration.
// A site or an outlet binds to an auth by composing its handlers, and two auths on one
// database and one host never collide, because everything an auth names carries its
// name. The same name in this auth and in another is two unrelated principals. The
// package is named for the population, never for how it signs in: the staff can gain
// or lose a sign-in method without the package moving.
//
// The auth mails: an administrator invites a person by address, with the roles the
// invitation seats, and the invitee follows the link to accept it; a signed-in person
// adds an address and proves it by following the link sent to it; and, while an
// administrator has the password method open to sign-up, a stranger signs up from a link
// mailed to the address they give.
// An address an administrator sets for a person is theirs once its mailbox confirms it,
// by the link the auth mails there; and a person who forgot their password gets back
// in by a link mailed to the address they confirmed, which an administrator sends or,
// while an administrator allows it, the person asks for at the sign-in page.
// The links open the login page of the surface that binds to this auth
// (Settings.MailLoginURL), through the sender the data level hands in (Settings.Mail).
//
// Every session carries a second factor while the auth's sign-in setting requires one,
// as it does until an administrator turns it off (the Sign-in page). While it is
// required, a sign-in the password admitted, or a directory the deployment does not
// administer, waits for the sign-in code the auth mails to the person's verified
// address (a person who holds none gives one first), unless the browser is one the
// person asked to be remembered after a code (the staff-trusted cookie); a sign-in
// through a directory the deployment administers, or whose token says a second factor
// was passed, carries the directory's and is asked for nothing. Every
// account a person signs in to has a confirmed address, so a person who comes through a
// directory that does not vouch for theirs (Microsoft Entra ID vouches for none)
// confirms one at their first sign-in with a code mailed to it, whatever the directory
// attests. An
// administrator makes the server forget the browsers a person asked to be remembered,
// from the person's account page, so their next sign-in asks again.
package staff

import (
	"context"
	_ "embed" // the role file rides in the binary
	"time"

	cloudspanner "cloud.google.com/go/spanner"
	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/tenanted/pkg/identity/staffidentity"
	"github.com/impulseframework/impulse/identity"
	"github.com/impulseframework/impulse/session"
	"github.com/impulseframework/impulse/session/mail"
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
	Name = "staff"
	// TablePrefix is the name's PascalCase form, which prefixes every table the auth owns
	// (session.TablesWithPrefix): the sessions and users of the Auth session, the
	// identities its directories verified, the pending sign-ins, the sign-in attempts, the
	// sign-in methods and settings, the mail links, the tokens and device codes, the
	// second factor's codes and remembered browsers, the auth events and the audit
	// records, which schema/migrations creates.
	TablePrefix = "Staff"
	// Application is the application's name as the mail the auth sends says it: the
	// subject and the first line of an invitation name it.
	Application = "Tenanted"

	// XSRFCookie is the cookie the auth issues its XSRF token in. It carries the auth's name
	// so two auths on one host never overwrite each other's token; the browser echoes it in
	// the X-XSRF-TOKEN header, so the web app that binds to this auth names the same cookie.
	XSRFCookie = Name + "-xsrf"
)

// roleFile is the auth's default roles: the role file beside this package, embedded in the
// binary so the roles travel with the release. The file is the complete statement of the
// default roles; the store holds only the custom roles and the memberships written at run
// time, and a sign-in holds what its memberships name. A global role is held in the global
// partition and a domain role in every tenant domain, so nothing provisions the file per
// tenant.
//
//go:embed roles.json
var roleFile access.RoleFile

// Roles returns the auth's role file, which New hands to the permission engine and the
// tests validate and read.
func Roles() access.RoleFile {
	return roleFile
}

// Settings are the auth's settings: the collection the permission engine holds every
// grant to, the live service it signals through, and the environment-derived values, the
// settings of each sign-in method among them.
type Settings struct {
	// Collection is the generated permission collection: the resources, permissions and
	// fields the release declares, which the permission engine holds every grant to. The
	// role file validates against it when the engine opens, a grant written to a custom
	// role is refused unless the collection lists what it names, and a stored grant that
	// names anything else is skipped and reported each time the policy loads. The package
	// that constructs the auth passes it in, the generated router's Collection() or, where
	// the application has several sites, the union of theirs (access.UnionCollection);
	// this package imports no router. Required; New refuses nil, a nil
	// pointer of a collection's type included (access.IsNilCollection).
	Collection access.PermissionCollection
	// Signals is the application's live service: the permission engine signals the policy
	// kind on it after every policy write and follows the kind from every other instance
	// (access.WithChangeSignal), so a role, grant or membership written on one instance
	// reaches every instance's snapshot at once rather than at the engine's next
	// heartbeat. Required, since every application wires a live service; New refuses nil.
	Signals Signals
	// CookieKey encrypts and authenticates session cookies: a Base64-encoded string of at
	// least 32 bytes of cryptographically secure random data.
	CookieKey string
	// SessionTimeout is the idle timeout of a browser session.
	SessionTimeout time.Duration
	// Mail sends the auth's mail: the invitation an administrator sends to an address,
	// the link that verifies an address a person adds, the link a sign-up starts from, and
	// the code a person who has no password chooses their first one with.
	// The application's one sender, which the data level opens: the Workspace relay
	// (session/mail/workspace) where the deployment names a mailbox, and the log (mail.Log)
	// in development, where nothing is sent and a developer follows the link from the log.
	// Required; New refuses nil.
	Mail mail.Sender
	// MailLoginURL is the absolute address of the login page of the surface that binds
	// to this auth (https://host/login), which every mailed link opens with its token in
	// the query: the application's public address and the surface's login path.
	MailLoginURL string
	// DevicePage is the console page where a signed-in person approves a command-line
	// client's request to act as them, which the opening reads where a machine outlet
	// takes the auth's tokens: empty where the application has none, as here.
	DevicePage string
	// LoginURL is the browser page a refused or waiting sign-in returns to, with the
	// reason as a code in the query (?code=, a sessioninfo.LoginRefusalCode, never text, or
	// ?pending= for a sign-in that waits): the login page of the surface that binds to
	// this auth, which holds the sentence for each code.
	LoginURL string
	// Google is the google registration's settings: how the application is known to
	// Google, read from the environment (APP_STAFF_GOOGLE_ADMINISTERED_WORKSPACES, APP_STAFF_GOOGLE_CLIENT_ID, APP_STAFF_GOOGLE_CLIENT_SECRET, APP_STAFF_GOOGLE_REDIRECT_URL).
	Google GoogleSettings
	// TenantDeclarations reads what a tenant declares about who may enter it, in the
	// sign-in's transaction, which the sign-in rule decides with: the generated reader
	// over the Tenant record and its directories (app.NewTenantDeclarationReader).
	// Required; New refuses nil.
	TenantDeclarations signin.DeclarationReader[*cloudspanner.ReadWriteTransaction]
	// TenantDirectories reads every tenant's declaration of one directory with the
	// default seat its row carries, in the sign-in's transaction, which the directory
	// admission decides every sign-in through a tenant's directory with: the generated
	// reader (app.NewTenantDirectoryReader). Required; New refuses nil.
	TenantDirectories signin.DirectoryReader[*cloudspanner.ReadWriteTransaction]
	// TenantMaker makes a Tenant from an accepted invitation: the generated maker over
	// the record's own create patch (app.NewTenantMaker). Nobody creates a tenant
	// directly: staff invite one person with the tenant's details, which the auth's
	// identity client checks with the maker when the invitation is sent, and that
	// person's first sign-in makes the tenant with it. Required; New refuses nil.
	TenantMaker identity.TenantMaker
}

// Signals is the channel the auth's permission engine signals a policy change on and
// follows policy changes from: the application's live service, which carries one signals
// document per application with a field per kind of change (resource.SignalKind; the
// engine's kind is resource.KindPolicy), as identity.PolicySignal asks of it.
type Signals = identity.PolicySignals

// Session is the auth's session manager: one Auth session over the Spanner store, whose
// hooks are typed to the store's transaction, as its generated opening builds it.
type Session = staffidentity.Session

// Auth is the staff auth: its permission store and its session manager with the
// sign-in methods registered on it.
type Auth struct {
	access   *access.Client
	handlers *Handlers
	// identity is the auth's identity client: the generated management of its people
	// (pkg/identity), built over the engine and the session manager above.
	identity *staffidentity.Client
}

// Handlers is the auth's served surface, the shape the generated router names for the
// outlet bound to it: the Auth's middleware and handlers, what the login page is told,
// the pending sign-in handlers and each method's handlers, which the Auth answers under
// the names the router asks for, as its generated opening builds it.
type Handlers = staffidentity.Handlers

// New opens the auth through its generated opening (staffidentity.Open), handing it
// what the application alone knows: its settings, its role file, the words its mail says
// and the registrations of its sign-in methods. The opening is written by the generator
// from the generate program's declarations and is rewritten on every run. An Auth has one
// sign-in rule, and a rule of the application's own is handed to the opening, with
// tenants and without (SignInRule of the Opening). Without tenants it is the Auth's
// rule; with tenants the opening sets the tenant rule and asks the application's after
// it, so a person passes both, and this call stays as it is when the application gains
// tenants. The application sets no rule on the handlers itself: a SetSignInPolicy call
// after an opening that set one panics when the auth opens.
func New(ctx context.Context, db *cloudspanner.Client, settings *Settings) (*Auth, error) {
	opened, err := staffidentity.Open(ctx, db, &staffidentity.Opening{
		Collection:         settings.Collection,
		Signals:            settings.Signals,
		Mail:               session.MailSettings{Sender: settings.Mail, Application: Application, LoginURL: settings.MailLoginURL},
		CookieKey:          settings.CookieKey,
		SessionTimeout:     settings.SessionTimeout,
		XSRFCookie:         XSRFCookie,
		Roles:              Roles(),
		Methods:            settings,
		DevicePage:         settings.DevicePage,
		TenantDeclarations: settings.TenantDeclarations,
		TenantDirectories:  settings.TenantDirectories,
		TenantMaker:        settings.TenantMaker,
		Engine:             engineOptions(),
		Client:             clientOptions(),
	})
	if err != nil {
		return nil, errors.Wrap(err, "staffidentity.Open()")
	}

	return &Auth{access: opened.Access, handlers: opened.Handlers, identity: opened.Identity}, nil
}

// Access returns the auth's permission engine: the handlers check against it, and its
// UserManager writes custom roles, their grants, and role memberships.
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

// Identity returns the auth's identity client: what the generated methods that manage
// the auth's people run over (pkg/identity/staffidentity), on their routes and
// in a transaction the application opens itself. The roles a sign-in gives are written
// through the same client, by the hooks its opening sets.
func (a *Auth) Identity() *staffidentity.Client {
	return a.identity
}

// Close waits for the mail the auth is still sending, then releases the permission
// engine, which ends its subscription to the policy kind. A reset link a person asked
// for is mailed after their request is answered (session.AuthAPI.WaitForMail), so an
// application that has stopped serving closes the auth before it closes the database,
// and no link a person was promised is lost.
func (a *Auth) Close() error {
	a.handlers.API().WaitForMail()
	if err := a.access.Close(); err != nil {
		return errors.Wrap(err, "access.Client.Close()")
	}

	return nil
}
