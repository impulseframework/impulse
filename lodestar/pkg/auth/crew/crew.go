// Package crew is the crew auth: the people who sign in to the console, with a password
// or through the fleet's Google directory, and hold their roles in the crew permission
// store.
//
// An auth is a package. It owns its session manager, one Auth session with the sign-in
// methods registered on it, with its own session, user, identity, auth event and pending
// sign-in tables and cookie; its permission store, with its own table prefix; and its
// role configuration. A site or an outlet binds to an auth by composing its handlers, and
// two auths on one database and one host never collide, because everything an auth names
// carries its name. The package is named for the population, never for the method: the
// crew gained a directory sign-in beside the password without the package moving.
//
// Three ways in, one population. The password method checks the password of a person
// who has one: in development the few whose proof needs it (cmd/bootstrap/users.json),
// while everyone else signs in through the persona sign-in of development and the test
// environments (RegisterPersona); it is registered with
// open sign-up, so a stranger with an address may create a crew login with a password
// from a mailed link, holding no role, as the Google sign-up registration admits one with
// a Google account. The Google method
// provisions whoever the directory verifies under the verified email, holding no role
// until an operator seats them: the crew's roles are the application's on every method
// (google.DisableRoleSync), since a registration whose directory writes the roles stands
// alone on its auth, and the crew auth has three ways in. The two methods meet in one
// users table, one session table and one cookie, so a session opened either way is a
// crew session. In development the directory is simulated: its button opens the
// development sign-in page, where the person is picked or typed. The sign-up registration
// is the third way, for a person in no file and in no directory: any Google account,
// open sign-up, so the first sign-in makes a crew login holding no role and no sector.
// Such a person's one way to a sector is to chart their own, the Sector record's
// self-service creation shape; in development the sign-up's own button opens the same
// kind of page. The directory as the authority for roles is the members auth's shape
// (pkg/auth/members), where the directory's registration stands alone.
//
// Invitations are the way an administrator brings a person in: the auth's generated
// management mails a link carrying the roles, into the whole service or into a sector,
// and whoever follows it and signs in, by any method or by creating a password login,
// is given those roles by the acceptance hook, in the transaction that consumes the
// invitation (New sets it from the auth's identity client). A person's
// email address is held apart from their username, added and verified by the person
// through a mailed link, or entered unverified by an operator.
//
// Whether a session then carries a second factor is the auth's sign-in setting (the
// Sign-in page), which the session library reads at every sign-in. The fleet's directory
// attests for its people when the deployment says the fleet administers it, a browser a
// person asked to be remembered stands in for the factor, and otherwise the login page
// runs the sign-in code the auth mails. Headquarters makes the server forget
// a person's remembered browsers from the person's account
// (RevokeCrewUserTrustedDevices).
//
// A person who forgot their password gets back in by a link mailed to the address they
// confirmed (session.Auth.PasswordReset, whose three handlers the generated router
// mounts): Headquarters or a sector's marshal sends one from the person's row, and the
// person asks for one at the sign-in page while Headquarters allows it
// (SetCrewSelfServiceReset). An address Headquarters sets for a person is theirs once
// its mailbox confirms it (session.EmailHandlers.Confirm).
//
// Demonstrates: auth.password, auth.two-populations, auth.multi-method, auth.directory-roles, auth.open-sign-up, auth.invitation, auth.email-address, auth.password-sign-up, auth.password-reset, auth.second-factor, auth.trusted-device.
package crew

import (
	"context"
	"crypto/sha256"
	_ "embed" // the role file rides in the binary
	"time"

	cloudspanner "cloud.google.com/go/spanner"
	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/httpio"
	"github.com/impulseframework/impulse/identity"
	"github.com/impulseframework/impulse/lodestar/pkg/auth"
	"github.com/impulseframework/impulse/lodestar/pkg/identity/crewidentity"
	"github.com/impulseframework/impulse/session"
	"github.com/impulseframework/impulse/session/google"
	"github.com/impulseframework/impulse/session/oidc"
	"github.com/impulseframework/impulse/session/sessionstorage"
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
	Name = "crew"
	// TablePrefix is the name's PascalCase form, which prefixes every table the auth owns
	// (session.TablesWithPrefix), which schema/migrations creates: the sessions and users
	// of the Auth session, the identity links of its Google sign-ins, the auth events each
	// session records, the pending sign-ins that wait for a confirmation or an MFA step,
	// the impersonation record the library joins into every session read, so a view-as
	// or act-as-role session carries who established it, the sign-in attempts the
	// password method's attempt limiter counts per sign-in name, the mail links, the audit
	// records, the second factor's codes and remembered browsers, and the bearer tokens
	// and device authorizations of the droids' outlet.
	TablePrefix = "Crew"

	// XSRFCookie is the cookie the auth issues its XSRF token in. It carries the auth's name
	// so two auths on one host never overwrite each other's token; the browser echoes it in
	// the X-XSRF-TOKEN header, so the web app that binds to this auth names the same cookie.
	XSRFCookie = Name + "-xsrf"

	// GoogleRegistration is the name the Google method is registered under on the Auth:
	// the segment of its login and callback routes (user/google/login), whose button opens
	// the development sign-in page in development, where the person is picked or typed.
	GoogleRegistration = "google"
	// SignUpRegistration is the name the open sign-up method is registered under: any
	// Google account, through user/sign-up/login, whose button opens the development
	// sign-in page in development, where the person is typed.
	SignUpRegistration = "sign-up"
	// PersonaRegistration is the name the persona method is registered under: the sign-in
	// of the test environments through the persona provider (user/persona/login), where a
	// reviewer, a tester or an agent picks a persona of the cast (cast.json) and is signed
	// in as it with its roles; the connection every persona identity's link carries; and
	// in development the registration whose button opens the development sign-in page,
	// where a persona of the cast is picked or typed.
	PersonaRegistration = "persona"

	// DroidsOutlet is the machine outlet the auth issues tokens for: the droids'
	// telemetry channel (/droids), which the generator program declares Tokens of this
	// package, so the generated router composes the auth's token check in front of the
	// outlet's routes, mounts the device flow's endpoints under it, and serves the token
	// routes on the console. A request there carries a bearer token the auth issued: the
	// droid service account's configured key, seeded as its application token
	// (SeedToken), or a token a crew member issued on the console, or one a command-line
	// client obtained with a crew member's approval. The generated opening registers the
	// outlet on the Auth before the first request, as it registers the sign-in methods.
	DroidsOutlet = "droids"
	// seededTokenName names the application token SeedToken keeps for a service
	// account's configured key.
	seededTokenName = "configured key"
	// seededTokenLifetime is how long a seeded token lives: the configured key has no
	// expiry of its own, so the token takes a century and is replaced when the key is.
	seededTokenLifetime = 100

	// Application is the fleet's name as the mail the auth sends says it.
	Application = "Lodestar"

	// impersonationTimeout is the configured hard cap on an impersonated session; the
	// mint route shortens every view-as below it with MaxDuration.
	impersonationTimeout = 4 * time.Hour
)

// AdministratorRoles are the roles whose holders administer, by where they are held:
// Headquarters in the whole service, SectorMarshal in a sector (the governor holds it
// in every sector). The auth's generated management judges a person who takes a
// sector's role from themselves by the sector's (identity.WithAdministratorRoles, the
// last-owner rule): a marshal leaves a sector once another marshal holds it, and the
// last one is refused; and the first person into a sector is given the sector's, the
// person invited to found it at their first sign-in and the pioneer on the
// create-sector route (app.SectorAdministratorRoles). The whole service is kept by the
// role the framework defines in every auth instead, Super Administrator
// (accesstypes.SuperAdministrator), which the governor holds: its last holder keeps the
// role and the account, whoever asks.
//
// Demonstrates: tenancy.creator-seat.
func AdministratorRoles() (global, everyDomain []accesstypes.Role) {
	return []accesstypes.Role{"Headquarters"}, []accesstypes.Role{"SectorMarshal"}
}

// sectorAdministratorRoles are the roles that administer a sector, the ones
// AdministratorRoles names as held in every sector: what the identity client judges a
// person who takes a sector's role from themselves by, and what it gives the person
// whose first sign-in makes a sector from an invitation.
func sectorAdministratorRoles() []accesstypes.Role {
	_, everyDomain := AdministratorRoles()

	return everyDomain
}

// rolesFile is the auth's default roles: the release's own policy for the crew, which
// travels with the binary and is handed to the permission engine at New. The store holds
// no row for these roles; a login holds one by name alone, and the file is the complete
// statement of what each role may do. A global role is held in the global partition and a
// domain role in every sector.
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
	// LoginURL is the browser page a refused or waiting Google sign-in returns to, with
	// the reason as a code in the query (?code=, a sessioninfo.LoginRefusalCode, never
	// text) or the pending step (?pending=): the console's login page, which holds the
	// sentence for each code.
	LoginURL string
	// Directory identifies the application to the fleet's Google directory, the crew's
	// second way in.
	Directory auth.Directory
	// SignUpRedirectURL is the browser-facing callback of the sign-up registration, the
	// crew's third way in: any Google account, under the same client as the directory,
	// returned to its own callback (user/sign-up/callback).
	SignUpRedirectURL string
	// Persona identifies the application to the persona provider, the crew's way in for
	// the test environments: set in a pull-request environment and the first environment,
	// where the method is registered, and empty everywhere else, where it is not.
	Persona auth.Persona
	// Mail is how the auth sends its invitations, address verifications and sign-up
	// links: the configuration's sender, and the console's login page as an absolute
	// URL, where every link leads. Required; New refuses a nil sender.
	Mail auth.Mail
	// DevicePage is the console page where a signed-in crew member approves a
	// command-line client's request to act as them, which a device authorization tells
	// the client (verification_uri): a path in the application, the console's mount
	// path joined with /device, where the console mounts the library's device approval
	// page.
	DevicePage string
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
	// it): the engine announces after every policy write it makes and rereads on every
	// hint it receives, the heartbeat left as the backstop. Required.
	Signals identity.PolicySignals
	// TenantDeclarations reads what a sector declares about who may enter it, in the
	// sign-in's transaction: the generated reader over the Sector record and its
	// directories (app.NewSectorDeclarationReader), which the sign-in rule decides with.
	// Required; New refuses nil.
	TenantDeclarations signin.DeclarationReader[*cloudspanner.ReadWriteTransaction]
	// TenantDirectories reads every sector's declaration of one directory with the
	// default seat its row carries, in the sign-in's transaction: the generated reader
	// (app.NewSectorDirectoryReader), which the directory admission decides every
	// sign-in through a sector's directory with. Required; New refuses nil.
	TenantDirectories signin.DirectoryReader[*cloudspanner.ReadWriteTransaction]
	// TenantMaker makes a sector from an accepted invitation: the generated maker over
	// the Sector record's create patch (app.NewSectorMaker), which the crew's identity
	// client checks an invitation's details with when Headquarters sends one and makes
	// the sector with at the invited person's first sign-in. Required; New refuses nil.
	TenantMaker identity.TenantMaker
}

// Session is the auth's session manager: one Auth session over the Spanner store, whose
// hooks are typed to the store's transaction, as the generated opening builds it.
type Session = crewidentity.Session

// Auth is the crew auth: its permission store and its session manager with the sign-in
// methods registered on it.
type Auth struct {
	access   *access.Client
	handlers *Handlers
	// identity is the auth's identity client: the generated management of the crew
	// (pkg/identity), built over the engine and the session manager above.
	identity *crewidentity.Client
}

// Handlers is the auth's served surface, the shape the generated router names for the
// console outlet (router.DefaultSession): the generated opening's (the Auth's middleware
// and handlers, what the login page is told, the pending sign-in handlers, the handlers
// of each sign-in method under its registration name, and the droids outlet's token
// check, DroidsTokens), and the store SeedToken writes a configured key through. The App
// embeds it.
type Handlers struct {
	*crewidentity.Handlers
	store *sessionstorage.Auth[*cloudspanner.ReadWriteTransaction]
}

// SeedToken makes secret the application token of the service account username on
// outlet: a machine's configured credential (the droids' APP_DROIDS_API_KEY), kept the
// way a person's own token is, hashed in the store, bound to the outlet, acting as the
// account, so the token check and the permission checks treat the droid like any
// other caller. The account is found by its username: its roles are held by the id of
// the account, as everyone's are, so the account that holds them is the one whoever
// gave them created (the bootstrap creates the droid's, without a password, and gives
// it its roles). An account the auth has never seen is created without a password and
// holds no role until it is given one. A secret the store already holds live is left
// alone, and a changed one replaces the account's seeded token on the outlet, so a
// rotated key takes effect at the next start.
//
// Demonstrates: outlet.tokens, machine-identity.
func (h *Handlers) SeedToken(ctx context.Context, username, outlet, secret string) error {
	hash := sha256.Sum256([]byte(secret))
	_, err := h.store.Token(ctx, hash[:])
	if err == nil {
		return nil
	}
	if !httpio.HasNotFound(err) {
		return errors.Wrap(err, "sessionstorage.Auth.Token()")
	}

	api := h.API()
	var userID impulse.UUID
	user, err := api.UserByUsername(ctx, username)
	switch {
	case err == nil:
		userID = user.ID
	case httpio.HasNotFound(err):
		id, err := api.CreateSessionUser(ctx, &session.CreateUserRequest{Username: username})
		if err != nil {
			return errors.Wrapf(err, "session.AuthAPI.CreateSessionUser(): service account %s", username)
		}
		userID = id
	default:
		return errors.Wrap(err, "session.AuthAPI.UserByUsername()")
	}

	tokens, err := h.store.Tokens(ctx, userID)
	if err != nil {
		return errors.Wrap(err, "sessionstorage.Auth.Tokens()")
	}
	for _, tok := range tokens {
		if tok.Outlet != outlet || tok.Name != seededTokenName {
			continue
		}
		if err := h.store.RevokeUserToken(ctx, userID, tok.ID, sessionstorage.TokenRevokedByHand, nil); err != nil {
			return errors.Wrap(err, "sessionstorage.Auth.RevokeUserToken()")
		}
	}
	id, err := impulse.NewUUID()
	if err != nil {
		return errors.Wrap(err, "impulse.NewUUID()")
	}
	seeded := &sessionstorage.Token{
		ID: id, TokenHash: hash[:], Kind: sessionstorage.TokenApplication, UserID: userID, Outlet: outlet, Name: seededTokenName,
		ExpiresAt: time.Now().AddDate(seededTokenLifetime, 0, 0),
	}
	if err := h.store.InsertToken(ctx, seeded, nil); err != nil {
		return errors.Wrap(err, "sessionstorage.Auth.InsertToken()")
	}

	return nil
}

// New opens the auth through its generated opening (crewidentity.Open), handing it what
// the application alone knows: its settings, its role file, the words its mail says and
// the registrations of its sign-in methods. The opening is written by the generator from
// the generate program's declarations and is rewritten on every run. An Auth has one
// sign-in rule, and the opening sets it here, the tenant rule: the crew hands it none of
// their own to ask after it (SignInRule of the Opening), and a SetSignInPolicy call after
// the opening would panic when the auth opens.
//
// The opening validates the role file against the collection and refuses to start on a
// file that does not parse or grants what the release does not declare, then blocks
// until the first policy snapshot is loaded. Beside the role file's roles the engine
// defines the framework's own in every auth, Super Administrator
// (accesstypes.SuperAdministrator), held for the whole service alone, and is handed the
// methods that give and take the crew's roles, as the generated management names them,
// so a super administrator gives any role of the crew to anyone, in headquarters and in
// every sector. The Auth is built knowing who holds the role: a holder signs in with a
// second factor whatever the crew's sign-in setting says, held for the mailed code by a
// rule of the library's own.
//
// The engine is told who administers a sector as well (Engine below): a person who
// holds SectorMarshal in the sector itself, by a membership of their own or through the
// sector's own group (access.WithTenantAdministratorRoles over the roles
// AdministratorRoles names for a sector). A directory-only sector still admits its own
// marshal with a password and the mailed code, so Bastion's marshal has a way in when its
// directory has a problem; the governor, who holds the role in every sector, administers
// none of them in this sense and is kept out by the switch like anyone, but for the
// Super Administrator role she also holds.
//
// The sign-in rule is the library's tenant policy. A sector's declaration restricts its
// own door alone: a sector that is not directory only admits everyone it seats, however
// they signed in, and a directory-only sector admits a sign-in through its own directory
// and nothing else, so a person is refused only when every sector that seats them is
// directory only and none has the way they signed in as its directory (the bosun, whose
// only sector is Bastion, is refused directory_only by password). A person who holds no
// sector is admitted too (signin.AdmitWithoutTenant), since the pioneer signs up first and
// charts her sector after. Which sectors the session then reaches is decided again,
// sector by sector, where its chart is computed (app.UserPermissions): every sector that
// seats the person, but a directory-only sector whose directory they did not sign in
// through, which stays on the chart, listed as not available, with the reason.
//
// The crew's identity client (pkg/identity, generated) knows the roles that administer a
// sector (identity.WithAdministratorRoles, Client below), so a person who removes a role
// from themselves in a sector is judged by the rule on its last administrator: nobody
// leaves a sector without a marshal by giving up their own role. The store under it
// writes a membership as a create that leaves a row that is there alone (the generated
// create patch's OrSkip), so a role given twice is written once and keeps the time it
// was first given. The client makes the sectors too: Headquarters invites one person with
// the sector's details, and that person's first sign-in makes the sector through the
// generated maker (settings.TenantMaker), seats them as its marshal and, where they came
// through an organization's directory, makes that directory the sector's own.
//
// The hooks the opening sets give a person roles in the transaction of the step that
// causes it: the directory admission (a row with a default seat creates a stranger and
// seats them with it, Cinder seating them SectorCrew; a row with none refuses a stranger,
// invitation_only), the invitation's acceptance, and the sign-up, which names no default
// role since the fleet has sectors. What a sign-in clears is a hook too: a role, a place
// in a group and a group's role given for a period count inside it alone, and go when
// their person next signs in.
//
// Demonstrates: auth.super-administrator, tenancy.directory-only.
// Demonstrates: tenancy.declaration, tenancy.directory-only.
// Demonstrates: auth.generated-identity, OrSkip, tenancy.invited-tenant.
// Demonstrates: tenancy.default-seat, auth.invitation, auth.open-sign-up.
// Demonstrates: auth.periods.
func New(ctx context.Context, db *cloudspanner.Client, settings *Settings) (*Auth, error) {
	// The impersonation record rides beside the sessions, so StartImpersonatedSession can
	// mint view-as and act-as-role sessions (Storage below), each capped at
	// impersonationTimeout (Sessions below).
	tables, err := session.TablesWithPrefix(TablePrefix)
	if err != nil {
		return nil, errors.Wrap(err, "session.TablesWithPrefix()")
	}
	impersonation, err := sessionstorage.NewImpersonationTable(tables.Impersonations)
	if err != nil {
		return nil, errors.Wrap(err, "sessionstorage.NewImpersonationTable()")
	}
	opened, err := crewidentity.Open(ctx, db, &crewidentity.Opening{
		Collection:         settings.Collection,
		Signals:            settings.Signals,
		Mail:               session.MailSettings{Sender: settings.Mail.Sender, Application: Application, LoginURL: settings.Mail.LoginURL},
		CookieKey:          settings.CookieKey,
		SessionTimeout:     settings.SessionTimeout,
		XSRFCookie:         XSRFCookie,
		Roles:              Roles(),
		Methods:            settings,
		DevicePage:         settings.DevicePage,
		TenantDeclarations: settings.TenantDeclarations,
		TenantDirectories:  settings.TenantDirectories,
		TenantMaker:        settings.TenantMaker,
		Engine:             []access.Option{access.WithTenantAdministratorRoles(sectorAdministratorRoles()...)},
		Storage:            []sessionstorage.SpannerOption{sessionstorage.WithImpersonation(impersonation)},
		Sessions:           []session.AuthOption{session.WithImpersonationTimeout(impersonationTimeout)},
		Client:             []identity.Option{identity.WithAdministratorRoles(sectorAdministratorRoles())},
	})
	if err != nil {
		return nil, errors.Wrap(err, "crewidentity.Open()")
	}

	// The store SeedToken writes a configured key through: the crew's tokens table, as the
	// Auth names it from the prefix. The opening's Auth keeps its own store; this one is
	// opened beside it for the one write the session library makes no call for.
	store := sessionstorage.NewSpannerAuth(db)
	if err := store.SetTokensTableName(tables.Tokens); err != nil {
		return nil, errors.Wrap(err, "sessionstorage.Auth.SetTokensTableName()")
	}

	return &Auth{
		access:   opened.Access,
		handlers: &Handlers{Handlers: opened.Handlers, store: store},
		identity: opened.Identity,
	}, nil
}

// RegisterPassword registers the password method on the Auth, before the first request,
// under the library's name. Whether a method admits a person with no account and no
// invitation is no part of its registration: every method here starts invite only, and a
// fleet administrator opens one to sign-up, or makes it invite only again, on the
// console's Sign-in page (the row of the method in CrewSessionSignInMethods, which every
// sign-in reads in its own transaction). While the password method is open a stranger
// gives an address, follows the mailed link and chooses a username and a password, and
// the login holds no role and no sector until they chart their own or an operator seats
// them, exactly as a person who signs up through the sign-up registration does. The
// router mounts the sign-up routes whatever was chosen, and they answer 404 while the
// method is invite only.
func (*Settings) RegisterPassword(crewSession *Session, _ *access.Client) {
	session.PasswordSignIn(crewSession)
}

// RegisterGoogle registers the directory's own Google registration under
// GoogleRegistration. The organization slot is the crew's one Workspace, named by the
// connection setting (the name every directory identity's link carries) and checked
// against the hosted domain, declared attesting where the deployment says the fleet
// administers it (auth.Directory.Administered), so a sign-in through it carries the
// Workspace's second factor and is never asked for the code. Its account rule is the
// library's standard one, members of the directory: a person the directory verifies for
// the first time becomes a crew member under the verified email, with no password (the
// directory is their way in) and no role until an operator seats them. The application is
// the authority for the crew's roles (google.DisableRoleSync): the sign-in neither reads
// nor writes them. A registration whose directory writes the roles stands alone on its
// auth, and the crew auth has three ways in; the members auth is the one whose directory
// ranks its people. A verified email that is a username a password persona already holds
// links the identity to that persona once their password confirms it (the directory's
// word alone is not enough), so the person a development run signs in through it, the
// navigator, is one no file names. The session library makes the registration only where
// the deployment gives the directory a client: an empty client ID leaves it unregistered,
// and the Auth answers nil handlers under its name (session.Auth.SignInHandlers), so an
// environment with no client offers it nowhere and nothing in the build differs.
func (s *Settings) RegisterGoogle(crewSession *Session, _ *access.Client) {
	google.SignIn(crewSession, GoogleRegistration, nil, &google.Config{
		ClientID:     s.Directory.ClientID,
		ClientSecret: s.Directory.ClientSecret,
		RedirectURL:  s.Directory.RedirectURL,
		Workspaces:   s.Directory.Workspace(),
		RoleSync:     google.DisableRoleSync(),
		LoginURL:     s.LoginURL,
	})
}

// RegisterSignUp registers the sign-up registration under SignUpRegistration: any Google
// account (google.AnyGoogleAccount), which is how wide the method is, and the application
// as the authority for roles (google.DisableRoleSync: the sign-in neither reads nor writes
// roles). Once an administrator opens it to sign-up, a person the auth has never seen
// becomes a crew login under the verified email and holds nothing until they chart a
// sector of their own or an operator seats them; until then they are refused
// (not_invited). It shares the directory's client; only the callback is its own, so the
// session library makes it only where the deployment gives the directory a client.
func (s *Settings) RegisterSignUp(crewSession *Session, _ *access.Client) {
	google.SignIn(crewSession, SignUpRegistration, nil, &google.Config{
		ClientID:     s.Directory.ClientID,
		ClientSecret: s.Directory.ClientSecret,
		RedirectURL:  s.SignUpRedirectURL,
		Workspaces:   google.AnyGoogleAccount(),
		RoleSync:     google.DisableRoleSync(),
		LoginURL:     s.LoginURL,
	})
}

// RegisterPersona registers the persona method on the Auth where the provider is
// configured, and nothing where it is not: the session library's generic OpenID
// Connect method (oidc.SignIn) against the persona provider the placement names, the
// application a public client (no secret; PKCE binds the code to the login that asked for
// it). The provider attests (Attesting): the person signed in to the provider's host to
// pick a persona, which is the whole proof in a test environment, so a persona sign-in is
// never asked for the code. The application is the authority for roles
// (signin.DisableRoleSync), and the method is left invite only and declares seeded
// users (SeededUsers): the persona's identity
// (its login as the subject) is linked to the crew login seeded under that login
// (cast.json, SeedCast), and a persona the seed never made is refused. The declaration
// says the provider's names are the application's own. A seeded login has no password
// and has never signed in, so nothing but its name ties it to a sign-in, and a sector's
// directory asserts the names it likes: without the declaration such a login is linked
// only through the directory of the one sector it belongs to, or with its own
// invitation, and a persona of the cast holds its roles in every sector, in several or
// in none. The library
// registers nothing for a registration that declares seeded users where its issuer is
// empty, and the Auth answers nil handlers under its name (session.Auth.SignInHandlers),
// so a later environment never offers the method and nothing in the build differs.
// Nothing here checks for the issuer.
//
// Demonstrates: auth.persona.
func (s *Settings) RegisterPersona(crewSession *Session, _ *access.Client) {
	oidc.SignIn(crewSession, PersonaRegistration, nil, &oidc.Config{
		Issuer:      s.Persona.Issuer,
		ClientID:    s.Persona.ClientID,
		RedirectURL: s.Persona.RedirectURL,
		Connection:  PersonaRegistration,
		Attesting:   true,
		RoleSync:    signin.DisableRoleSync(),
		SeededUsers: true,
		LoginURL:    s.LoginURL,
	})
}

// Access returns the auth's permission engine: the handlers check against it, and its
// UserManager writes roles, grants, and role assignments.
func (a *Auth) Access() *access.Client {
	return a.access
}

// Session returns the auth's session manager, for the bootstrap's user creation and the
// impersonation routes' API.
func (a *Auth) Session() *Session {
	return a.handlers.Session
}

// Handlers returns the auth's served surface.
func (a *Auth) Handlers() *Handlers {
	return a.handlers
}

// Identity returns the crew's identity client: what the generated methods that manage
// the crew run over (pkg/identity/crewidentity), on their routes and in a transaction
// the application opens itself. The roles a sign-in gives are written through the same
// client, by the hooks New sets.
func (a *Auth) Identity() *crewidentity.Client {
	return a.identity
}

// Close waits for the mail the auth is still sending, then releases the permission
// engine. A reset link a crew member asked for is mailed after their request is answered
// (session.AuthAPI.WaitForMail), so the configuration closes the auth once the server
// has stopped and before it closes the database, and no link a person was promised is
// lost.
func (a *Auth) Close() error {
	a.handlers.API().WaitForMail()
	if err := a.access.Close(); err != nil {
		return errors.Wrap(err, "access.Client.Close()")
	}

	return nil
}
