package config

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"log"
	"os"
	"time"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/identity"
	"github.com/impulseframework/impulse/lodestar/app"
	"github.com/impulseframework/impulse/lodestar/pkg/auth"
	"github.com/impulseframework/impulse/lodestar/pkg/auth/crew"
	"github.com/impulseframework/impulse/lodestar/pkg/auth/members"
	"github.com/impulseframework/impulse/lodestar/pkg/identity/crewidentity"
	"github.com/impulseframework/impulse/lodestar/pkg/identity/membersidentity"
	"github.com/impulseframework/impulse/lodestar/pkg/router"
	"github.com/impulseframework/impulse/resource"
	database "github.com/impulseframework/impulse/resource/database/spanner"
	"github.com/impulseframework/impulse/resource/filestore"
	"github.com/impulseframework/impulse/resource/live"
	liveservice "github.com/impulseframework/impulse/resource/live/firestore"
	"github.com/impulseframework/impulse/session/mail"
	"github.com/impulseframework/impulse/session/mail/workspace"
	"github.com/sethvargo/go-envconfig"
)

// DatabaseSettings is the database driver's variables (database.Settings, whichever
// driver the import names: the Spanner driver's project, instance, database and emulator
// host), embedded so the driver declares them and the tools read its declaration. It is
// the first half of the data level, loadable on its own so cmd/bootstrap can create the
// instance and database before any client opens against them. A struct of its own, since
// the live driver's settings sit beside it in the data level and one struct cannot embed
// two types named Settings.
type DatabaseSettings struct {
	database.Settings
}

// LoadDatabaseSettings reads the database identity from the environment without opening
// anything.
func LoadDatabaseSettings(ctx context.Context) (DatabaseSettings, error) {
	var settings DatabaseSettings
	if err := envconfig.ProcessWith(ctx, &envconfig.Config{Target: &settings, Lookuper: envconfig.OsLookuper()}); err != nil {
		return DatabaseSettings{}, errors.Wrap(err, "envconfig.ProcessWith()")
	}

	return settings, nil
}

// LiveSettings is the live driver's variables (liveservice.Settings, whichever driver the
// import names: the Firestore driver's project and database the live service runs on,
// beside the application's database, the web API key the browser initializes the SDK
// with, and the emulator host), embedded so the driver declares them and the tools read
// its declaration. The database id is how bedrock hands the database to an application
// (APP_FIRESTORE_DATABASE), with its project (GOOGLE_CLOUD_FIRESTORE_PROJECT); the
// emulator host is how the development stack does. One of the two is required: every
// application wires the live service, and the driver refuses to open without a database
// for it.
type LiveSettings struct {
	liveservice.Settings
}

// DataConfiguration is the second level: every process that opens the database. It
// owns the database driver (the Spanner client over the database, and the resource
// client over it with the file stores and the secret keys wired), the file stores, the
// secret keys that seal the stored secret fields, the live service over the
// Firestore database, the tenant roster (the Sectors table's keys, loaded here and kept
// current through the live service's tenants signal), and the two auths (each its
// permission engine and session manager), whose engines announce and watch policy changes
// through the live service.
type DataConfiguration struct {
	*coreConfiguration
	env *dataConfig
	// database is the database driver: the Spanner client over the database and the
	// resource client over it, the file stores and the secret keys wired on the client.
	database *database.Driver
	// files is the default store, the refit photos'; documents the Documents store, the
	// mission documents'. Either is nil when its variable is unset.
	files     filestore.Store
	documents filestore.Store
	cursorKey *resource.CursorKey
	// secretKeys seals and opens the stored secret fields (a ship's transponder key); nil
	// where the environment carries no version of the application secret.
	secretKeys *resource.SecretKeys
	crew       *crew.Auth
	tenants    *resource.TenantRoster
	members    *members.Auth
	live       *liveservice.Service
}

// NewDataConfiguration loads the core and data levels and opens their clients. Each
// auth's permission engine validates its role file against the generated permission
// collection and blocks until its first policy snapshot is loaded, and the tenant roster
// is loaded once before the level is handed out, so a process never serves on a roster
// it could not fill.
func NewDataConfiguration(ctx context.Context) (*DataConfiguration, error) {
	core, err := newCoreConfiguration(ctx)
	if err != nil {
		return nil, err
	}

	env := &dataConfig{}
	if err := envconfig.ProcessWith(ctx, &envconfig.Config{Target: env, Lookuper: envconfig.OsLookuper()}); err != nil {
		return nil, errors.Wrap(err, "envconfig.ProcessWith()")
	}

	// The file stores belong beside the database: the database driver builds the
	// resource client over them, the default store under resource.WithFileStore and the
	// Documents store under resource.WithNamedFileStore, so the generated handlers read
	// each store off the client and a transaction that deletes a document or a photo, or
	// points a row at another file, has the old object deleted from its store once the
	// commit lands. Each store opens from its own URL (APP_FILE_STORE,
	// APP_FILE_STORE_DOCUMENTS): a directory in development, a bucket on Cloud Run. A
	// store whose variable is unset is not opened: the migrate and bootstrap commands
	// build this level without the stores and never touch files, and the server refuses
	// to start without the stores its routes use (router.New).
	//
	// Demonstrates: @file.released, filestore.named.
	files, documents, err := openFileStores(ctx, env.FileStores)
	if err != nil {
		return nil, err
	}

	// The application secret's versions, each in a variable of its own named by the name
	// dataConfig declares and the version's number (APP_SECRET_KEY_1, APP_SECRET_KEY_2),
	// the highest the current one: the keys the resource client seals every stored secret
	// field with (a ship's transponder key, conditions:"secret"), where the write path
	// turns a patch's fields into columns, and a row's generated Open method opens one
	// with. Nothing else in the process holds key material. A value sealed under an older
	// version still opens while the service is handed that version, and is written again
	// under the current one when it is next set, or opened inside a transaction. With no
	// version in the environment the holder holds no key: the migrate and bootstrap
	// commands run so, and the server refuses to start, naming the variable that is
	// missing (APP_SECRET_KEY_1), since its resources store a secret (router.New). The
	// name set with no number (APP_SECRET_KEY) is refused here, with the variable to use.
	//
	// Demonstrates: secret.rotation.
	secretKeys, err := resource.SecretKeysFromEnv("APP_SECRET_KEY", os.Environ())
	if err != nil {
		return nil, errors.Wrap(err, "resource.SecretKeysFromEnv()")
	}

	// The database driver: the Spanner client over the database the settings name, and
	// the resource client over it with the stores and the secret keys wired.
	db, err := database.Open(ctx, env.Database.Settings, append(fileStoreOptions(files, documents), resource.WithSecretKeys(secretKeys))...)
	if err != nil {
		return nil, errors.Wrap(err, "database.Open()")
	}

	cookieKey, err := cookieKey(env.CookieKey)
	if err != nil {
		return nil, err
	}

	// The same key material seals list cursors under its own derivation, so a
	// rotation ends outstanding cursors as it ends sessions.
	cursorKey, err := resource.NewCursorKey(cookieKey)
	if err != nil {
		return nil, errors.Wrap(err, "resource.NewCursorKey()")
	}

	// The live service: the live driver opens the Firestore database the live pages'
	// subscriptions and change sets live in, beside the Spanner database, and the signals
	// document every instance holds one listener on; against the emulator with no
	// project named, the driver's own project id stands in, since the emulator takes any
	// project id. Every application wires one: the generated handlers subscribe and publish
	// through it, the feature flags follow it, and both permission engines announce and
	// watch the policy kind through it, so it opens before the auths, and a configuration
	// naming no database for it, or a database without its project, does not start.
	liveService, err := liveservice.Open(ctx, env.Live.Settings)
	if err != nil {
		return nil, errors.Wrap(err, "liveservice.Open()")
	}

	// The one change signal both engines take, the library's over the live service
	// (identity.PolicySignal): a policy write on any instance reaches every engine on
	// every instance through the policy kind of the signals document, and both auths'
	// engines ride the one listener on the one document the feature flags and the tenant
	// roster ride.
	//
	// Demonstrates: live.signals.
	policySignal := identity.PolicySignal(liveService)

	// The one mail driver both auths send through: the invitations the crew's generated
	// management mails, the verification of an address a person adds, and the crew's
	// sign-up links. Every link leads to the login page of the surface the auth binds
	// to, at the application's public address.
	//
	// Demonstrates: auth.invitation.
	sender, err := openMailSender(env, core.Environment())
	if err != nil {
		return nil, err
	}

	// The tenant roster: every instance's copy of the Sectors table's keys, built by the
	// generated constructor (Sector is the @tenant record) over the driver's resource
	// client and started here beside the engines, so the start fails when the first read
	// does. It subscribes to the tenants kind on the live service, the one channel the
	// engines and the feature flags ride: a sector charted on any instance is served by
	// this one at its next request, with the library's five-minute reread as the
	// backstop; no restart, no migrate job and no new login is needed, since a role held
	// in every sector reaches the new one with nothing written. Tenancy is data, not a
	// compiled-in list.
	//
	// Demonstrates: tenancy.run-time-tenant.
	tenants := app.NewSectorRoster(db.ResourceClient, resource.WithTenantSignals(liveService))
	if err := tenants.Start(ctx); err != nil {
		return nil, errors.Wrap(err, "resource.TenantRoster.Start()")
	}

	// The crew's auth takes what makes a sector: nobody charts one directly, and the
	// invited person's first sign-in makes it, through the generated maker over the
	// Sector record, the roster above and the live service, so the instance that took
	// the sign-in serves the new sector at the person's next request and the others on
	// the tenants signal.
	//
	// Demonstrates: tenancy.invited-tenant.
	crewAuth, err := openCrewAuth(ctx, db, env, cookieKey, policySignal, sender, app.NewSectorMaker(tenants, liveService))
	if err != nil {
		return nil, err
	}

	conf := &DataConfiguration{
		coreConfiguration: core,
		env:               env,
		database:          db,
		files:             files,
		documents:         documents,
		cursorKey:         cursorKey,
		secretKeys:        secretKeys,
		crew:              crewAuth,
		tenants:           tenants,
		live:              liveService,
	}

	membersAuth, err := openMembersAuth(ctx, db, env, cookieKey, policySignal, sender)
	if err != nil {
		return nil, err
	}
	conf.members = membersAuth
	// The invitation screen is read by a person not yet signed in, who can read no
	// tenant record: the roster names the tenant an invitation seats them in, from its
	// copy, so the screen says where they are invited and not the tenant's id.
	crewAuth.Session().SetTenantNames(tenants)
	membersAuth.Session().SetTenantNames(tenants)

	return conf, nil
}

// Close releases the level's clients, the engines before the live service they announce
// and watch through, the file stores before the database driver they are wired on, then
// the levels below it.
func (c *DataConfiguration) Close() {
	if err := c.crew.Close(); err != nil {
		log.Print(errors.Wrap(err, "crew.Auth.Close()"))
	}
	if err := c.members.Close(); err != nil {
		log.Print(errors.Wrap(err, "members.Auth.Close()"))
	}
	if err := c.live.Close(); err != nil {
		log.Print(errors.Wrap(err, "liveservice.Service.Close()"))
	}
	for _, store := range []filestore.Store{c.documents, c.files} {
		if store == nil {
			continue
		}
		if err := store.Close(); err != nil {
			log.Print(errors.Wrap(err, "filestore.Store.Close()"))
		}
	}
	c.database.Close()
	c.coreConfiguration.Close()
}

// Database returns the database identity.
func (c *DataConfiguration) Database() DatabaseSettings {
	return c.env.Database
}

// Live returns the live service the generated handlers subscribe through and publish
// to, the feature flags follow and the permission engines signal through: the Firestore
// service over the configured database or the emulator.
func (c *DataConfiguration) Live() live.Service {
	return c.live
}

// LiveOrigins returns the origins the browser reaches the change feed at, for the
// content security policy: the Firestore emulator in development, Firebase's hosts in
// production.
func (c *DataConfiguration) LiveOrigins() []string {
	return c.env.Live.BrowserOrigins()
}

// ResourceClient returns the database client the resource layer uses, the driver's, with
// the file stores and the secret keys wired on it: the generated handlers read each
// store off it, a committed transaction's released objects are deleted from their store,
// and every write of a secret field is sealed with the keys.
func (c *DataConfiguration) ResourceClient() resource.Client {
	return c.database.ResourceClient
}

// CursorKey returns the key that seals list cursors.
func (c *DataConfiguration) CursorKey() *resource.CursorKey {
	return c.cursorKey
}

// SecretKeys returns the application's secret keys: what a row's generated Open method
// opens a stored secret field with outside a transaction (ship.OpenTransponderKey).
// Nil where the environment carries no version of the application secret, which opens
// nothing.
func (c *DataConfiguration) SecretKeys() *resource.SecretKeys {
	return c.secretKeys
}

// Access returns the permission engine the handlers check against: the crew auth's,
// which is the auth the console binds to.
func (c *DataConfiguration) Access() access.Controller {
	return c.crew.Access()
}

// UserManager returns the crew auth's permission writer: roles, grants, and role
// assignments.
func (c *DataConfiguration) UserManager() access.UserManager {
	return c.crew.Access().UserManager()
}

// Crew returns the crew auth: the one the console binds to.
func (c *DataConfiguration) Crew() *crew.Auth {
	return c.crew
}

// CrewIdentity returns the crew auth's identity client, which the auth builds when it
// opens (crew.Auth.Identity): what the generated methods that manage the crew's people
// run over.
func (c *DataConfiguration) CrewIdentity() *crewidentity.Client {
	return c.crew.Identity()
}

// MembersIdentity returns the members auth's identity client, which the auth builds
// when it opens (members.Auth.Identity).
func (c *DataConfiguration) MembersIdentity() *membersidentity.Client {
	return c.members.Identity()
}

// openCrewAuth opens the crew auth: the console's people, whose default roles ride in
// the binary and validate against the generated collection, which the router package
// generates and the auth package cannot import. They sign in with a password or through
// the fleet's Google directory, whose refused logins return to the console's login
// page, the auth mails its links to that page at the application's public address, and
// a command-line client asking for the droids outlet is sent to the console's device
// page for a crew member's approval.
// The auth opens its stores on the driver's Spanner client: the one vendor-specific
// seam left in the level, pending the PostgreSQL client.
func openCrewAuth(ctx context.Context, db *database.Driver, env *dataConfig, cookieKey string, policySignal access.ChangeSignal, sender mail.Sender, sectors identity.TenantMaker) (*crew.Auth, error) {
	crewAuth, err := crew.New(ctx, db.SpannerClient, &crew.Settings{
		CookieKey:      cookieKey,
		SessionTimeout: env.SessionTimeout,
		LoginURL:       "/console/login",
		Collection:     router.Collection(),
		Directory: auth.Directory{
			ClientID:     env.CrewClientID,
			ClientSecret: env.CrewClientSecret,
			RedirectURL:  env.CrewRedirectURL,
			Connection:   env.CrewConnection,
			HostedDomain: env.CrewHostedDomain,
			Administered: env.CrewAdministered,
		},
		SignUpRedirectURL: env.CrewSignUpRedirectURL,
		Persona: auth.Persona{
			Issuer:      env.CrewPersonaIssuer,
			ClientID:    env.CrewPersonaClientID,
			RedirectURL: env.CrewPersonaRedirectURL,
		},
		DevicePage:   "/console/device",
		ChangeSignal: policySignal,
		// The sign-in rule reads what each sector declares about who may enter it in
		// the sign-in's transaction, through the generated reader; the directory
		// admission reads what the sectors declare about one directory, with its
		// default seat, through the other.
		TenantDeclarations: app.NewSectorDeclarationReader(),
		TenantDirectories:  app.NewSectorDirectoryReader(),
		TenantMaker:        sectors,
		Mail:               auth.Mail{Sender: sender, LoginURL: env.PublicURL + "/console/login"},
	})
	if err != nil {
		return nil, errors.Wrap(err, "crew.New()")
	}

	return crewAuth, nil
}

// openMembersAuth opens the members auth: the portal's people, whose roles are the
// directory's. Its role synchronization writes a global role in the global partition
// and a domain role in every sector, so a client's membership reaches each sector with
// one row; the portal's grants then narrow by company. The portal's login page is where
// a refused directory login returns to and where the auth's mailed links lead.
func openMembersAuth(ctx context.Context, db *database.Driver, env *dataConfig, cookieKey string, policySignal access.ChangeSignal, sender mail.Sender) (*members.Auth, error) {
	membersAuth, err := members.New(ctx, db.SpannerClient, &members.Settings{
		CookieKey:      cookieKey,
		SessionTimeout: env.SessionTimeout,
		LoginURL:       "/portal/login",
		Collection:     router.Collection(),
		Directory: auth.Directory{
			ClientID:     env.MembersClientID,
			ClientSecret: env.MembersClientSecret,
			RedirectURL:  env.MembersRedirectURL,
			Connection:   env.MembersConnection,
			HostedDomain: env.MembersHostedDomain,
			Administered: env.MembersAdministered,
			GroupPrefix:  env.MembersGroupPrefix,
			GroupLookup:  env.MembersGroupLookup,
		},
		ChangeSignal:       policySignal,
		TenantDeclarations: app.NewSectorDeclarationReader(),
		Mail:               auth.Mail{Sender: sender, LoginURL: env.PublicURL + "/portal/login"},
	})
	if err != nil {
		return nil, errors.Wrap(err, "members.New()")
	}

	return membersAuth, nil
}

// developmentEnvironment is the name the development template gives the environment
// (APP_ENVIRONMENT=development): the one environment whose mail the log may take.
const developmentEnvironment = "development"

// errNoMailbox refuses to open the data level outside development with no mailbox to
// send as.
var errNoMailbox = errors.New("the application has no mailbox to send as, so it does not start: APP_MAIL_MAILBOX and APP_MAIL_APP_PASSWORD are not both set, and mail is written to the log in development alone (APP_ENVIRONMENT=development), since the links and codes it carries are secrets. Give this environment its mailbox and the mailbox's app password, then start it again")

// openMailSender opens the mail driver the auths send through: the Google Workspace
// SMTP relay as the configured mailbox with its app password (APP_MAIL_MAILBOX,
// APP_MAIL_APP_PASSWORD). In development, and nowhere else, the session library's
// logging stand-in takes its place where the two are not both set: it writes each
// message to the log, link included, and sends nothing, so development follows the link
// from the log. Development is the environment the process is told it runs in
// (APP_ENVIRONMENT=development, as the development template sets it). Anywhere else an
// application with no mailbox, or with a mailbox and no app password yet, does not
// start: the links and codes it mails are secrets, and a log is no place for them.
func openMailSender(env *dataConfig, environment string) (mail.Sender, error) {
	if env.MailMailbox == "" || env.MailAppPassword == "" {
		if environment != developmentEnvironment {
			return nil, errNoMailbox
		}

		return mail.Log{}, nil
	}
	sender, err := workspace.New(&workspace.Settings{Mailbox: env.MailMailbox, From: env.MailFrom, AppPassword: env.MailAppPassword, Name: crew.Application})
	if err != nil {
		return nil, errors.Wrap(err, "workspace.New()")
	}

	return sender, nil
}

// TenantRoster returns the tenant roster: the sectors this instance serves, loaded when
// the level opened and kept current until the context the level opened under ends.
func (c *DataConfiguration) TenantRoster() *resource.TenantRoster {
	return c.tenants
}

// TenantDeclarations reads what a sector declares about who may enter it from the
// roster's copy, reloaded on every write of the Sector record or its directories: the
// request-time half of the declaration, which filters a session's chart. The sign-in
// half reads the same declaration in the sign-in's transaction, through the generated
// reader each auth's settings carry.
//
// Demonstrates: tenancy.declaration.
func (c *DataConfiguration) TenantDeclarations() resource.TenantDeclarations {
	return c.tenants.Declarations
}

// cookieKey returns the configured session cookie key, or an ephemeral one when none is
// configured. An ephemeral key means sessions do not survive a restart.
func cookieKey(configured string) (string, error) {
	if configured != "" {
		return configured, nil
	}

	return ephemeralKey()
}

// ephemeralKey returns 32 bytes of cryptographically secure random data, Base64
// encoded: a single-process secret nothing else knows.
func ephemeralKey() (string, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return "", errors.Wrap(err, "rand.Read()")
	}

	return base64.StdEncoding.EncodeToString(key), nil
}

// dataConfig holds the environment every database-opening process reads: the two
// drivers' settings under their own names, and the level's own variables.
type dataConfig struct {
	Database DatabaseSettings
	Live     LiveSettings

	// SessionTimeout is the idle timeout of a browser session.
	SessionTimeout time.Duration `env:"APP_DEFAULT_SESSION_TIMEOUT,default=10m"`

	// CookieKey signs session cookies: a Base64-encoded string of at least 32 bytes of
	// cryptographically secure random data. Unset, an ephemeral key is generated at
	// startup.
	CookieKey string `env:"APP_COOKIE_KEY"`

	// SecretKey declares the application secret: 32 random bytes kept in versions, which
	// every stored secret field (conditions:"secret") is encrypted with. secret:"versioned"
	// has a deployment generate it and hand the service every enabled version, each in a
	// variable of its own named by this one and the version's number (APP_SECRET_KEY_1,
	// APP_SECRET_KEY_2). No variable has this name itself, so the field stays empty: the
	// versions are read into the key holder when the level opens
	// (resource.SecretKeysFromEnv, under this name).
	SecretKey string `env:"APP_SECRET_KEY" secret:"versioned"`
	// Each auth's Google registration (pkg/auth/crew, pkg/auth/members): the application's
	// client credentials, the callback Google returns the browser to, the Workspace domain
	// logins are restricted to, whether the fleet administers the Workspace (its people
	// then carry its second factor and are never asked for the sign-in code), the prefix
	// of the Google Groups that carry roles, and how far the groups lookup reaches:
	// direct (the default), or nested for a directory that nests its role groups. Under
	// the session library's skipAuth build tag only the redirect URL, the connection,
	// the hosted domain, the administered flag and the group prefix are read. An empty
	// client ID leaves the auth's Google sign-ins unregistered, so the development
	// template sets a placeholder.
	CrewClientID     string `env:"APP_CREW_OIDC_CLIENT_ID"`
	CrewClientSecret string `env:"APP_CREW_OIDC_CLIENT_SECRET"`
	CrewRedirectURL  string `env:"APP_CREW_OIDC_REDIRECT_URL"`
	CrewConnection   string `env:"APP_CREW_OIDC_CONNECTION"`
	CrewHostedDomain string `env:"APP_CREW_OIDC_HOSTED_DOMAIN"`
	CrewAdministered bool   `env:"APP_CREW_OIDC_ADMINISTERED"`
	// The crew auth's sign-up registration (any Google account, open sign-up): its own
	// callback under the console's API, beside the directory's; the client is the
	// directory's. Under the skipAuth tag the registration's simulated person is
	// APP_SIGN_UP_USERNAME.
	CrewSignUpRedirectURL string `env:"APP_CREW_SIGN_UP_REDIRECT_URL"`
	// The crew auth's persona registration, the sign-in of the test environments: the
	// persona provider's issuer, which bedrock sets in a pull-request environment and the
	// first environment alone (the method is registered where it is set and nowhere
	// else), the deployment's client ID at the provider, which bedrock derives from the
	// placement's client ID root, and the callback the provider returns the browser to.
	// Under the skipAuth tag the provider is simulated: every sign-in through it is
	// APP_PERSONA_USERNAME, a login of the cast.
	CrewPersonaIssuer      string `env:"APP_CREW_PERSONA_ISSUER"`
	CrewPersonaClientID    string `env:"APP_CREW_PERSONA_CLIENT_ID"`
	CrewPersonaRedirectURL string `env:"APP_CREW_PERSONA_REDIRECT_URL"`
	MembersClientID        string `env:"APP_MEMBERS_OIDC_CLIENT_ID"`
	MembersClientSecret    string `env:"APP_MEMBERS_OIDC_CLIENT_SECRET"`
	MembersRedirectURL     string `env:"APP_MEMBERS_OIDC_REDIRECT_URL"`
	MembersConnection      string `env:"APP_MEMBERS_OIDC_CONNECTION"`
	MembersHostedDomain    string `env:"APP_MEMBERS_OIDC_HOSTED_DOMAIN"`
	MembersAdministered    bool   `env:"APP_MEMBERS_OIDC_ADMINISTERED"`
	MembersGroupPrefix     string `env:"APP_MEMBERS_OIDC_GROUP_PREFIX"`
	MembersGroupLookup     string `env:"APP_MEMBERS_OIDC_GROUP_LOOKUP"`

	// PublicURL is the application's address as a browser reaches it, scheme and host
	// with no path (https://lodestar.example.com; the dev proxy in development): every
	// link the auths mail leads to a login page under it. Required, since a mailed link
	// is absolute.
	PublicURL string `env:"APP_PUBLIC_URL,required"`
	// The mail driver: the Google Workspace mailbox the application sends as, through the
	// Workspace SMTP relay, the address the mail is from when it is not the mailbox (an
	// alias of its account), and the mailbox's app password, a secret the deployment reads
	// from its store. Unset in development (APP_ENVIRONMENT=development), the session
	// library's logging stand-in writes each message to the log instead of sending it;
	// unset anywhere else, the application does not start.
	MailMailbox     string `env:"APP_MAIL_MAILBOX"`
	MailFrom        string `env:"APP_MAIL_FROM"`
	MailAppPassword string `env:"APP_MAIL_APP_PASSWORD" secret:"true"`

	// FileStores are the file stores' URLs.
	FileStores FileStoreSettings
}
