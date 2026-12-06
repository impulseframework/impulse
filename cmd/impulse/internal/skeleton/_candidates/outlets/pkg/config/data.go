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
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/auth/members"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/auth/staff"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/identity/membersidentity"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/identity/staffidentity"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/router"
	"github.com/impulseframework/impulse/identity"
	"github.com/impulseframework/impulse/resource"
	database "github.com/impulseframework/impulse/resource/database/spanner"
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
// its declaration. The database id is how a deployment hands the database to the
// application (APP_FIRESTORE_DATABASE), with its project (GOOGLE_CLOUD_FIRESTORE_PROJECT);
// the emulator host is how the development stack does. The live service is required: the
// driver refuses to open with neither the database nor the emulator set.
type LiveSettings struct {
	liveservice.Settings
}

// DataConfiguration is the second level: every process that opens the database. It
// owns the database driver (the Spanner client over the database and the resource
// client over it, the one the handlers read and write through), the live service over the
// Firestore database or the emulator, the two auths (the staff auth the console binds to
// and the members auth the portal binds to, each its own permission engine signaling
// policy changes through the live service, and its own session manager), and the tenant
// roster.
type DataConfiguration struct {
	*coreConfiguration
	env *dataConfig
	// database is the database driver: the Spanner client over the database and the
	// resource client over it.
	database  *database.Driver
	cursorKey *resource.CursorKey
	// secretKeys seals and opens the stored secret fields; nil where the environment
	// carries no version of the application secret.
	secretKeys *resource.SecretKeys
	staff      *staff.Auth
	members    *members.Auth
	tenants    *resource.TenantRoster
	live       *liveservice.Service
}

// NewDataConfiguration loads the core and data levels and opens their clients. The
// permission engine blocks until its first policy snapshot is loaded.
func NewDataConfiguration(ctx context.Context) (*DataConfiguration, error) {
	core, err := newCoreConfiguration(ctx)
	if err != nil {
		return nil, err
	}

	env := &dataConfig{}
	if err := envconfig.ProcessWith(ctx, &envconfig.Config{Target: env, Lookuper: envconfig.OsLookuper()}); err != nil {
		return nil, errors.Wrap(err, "envconfig.ProcessWith()")
	}

	// The application secret's versions, each in a variable of its own named by the name
	// dataConfig declares and the version's number (APP_SECRET_KEY_1, APP_SECRET_KEY_2):
	// the keys the resource client seals every stored secret field with
	// (conditions:"secret"), and a row's generated Open method opens one with. With no
	// version in the environment the holder holds no key: an application that stores a
	// secret is refused for that when its router is built, by the name of the variable
	// that is missing (APP_SECRET_KEY_1), and no other is. The name set with no number
	// (APP_SECRET_KEY) is refused here, with the variable to use.
	secretKeys, err := resource.SecretKeysFromEnv("APP_SECRET_KEY", os.Environ())
	if err != nil {
		return nil, errors.Wrap(err, "resource.SecretKeysFromEnv()")
	}

	// The database driver: the Spanner client over the database the settings name, and
	// the resource client over it, which holds the secret keys.
	db, err := database.Open(ctx, env.Database.Settings, resource.WithSecretKeys(secretKeys))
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

	// The live service first: the auths' permission engines signal policy changes
	// through it. The live driver opens the Firestore database the settings name, or the
	// emulator, under the driver's own project id where the settings name none, since the
	// emulator takes any project id. The live service is required: the generated handlers
	// serve the live pages through it, and the application's instances signal each other
	// through its signals document (a feature flag flip, a policy write), so a configuration
	// naming neither, or naming the database without its project, fails the start here.
	liveService, err := liveservice.Open(ctx, env.Live.Settings)
	if err != nil {
		return nil, errors.Wrap(err, "liveservice.Open()")
	}

	// The sender every auth mails through: the Workspace relay where the deployment names
	// a mailbox, the log in development.
	sender, err := openMailSender(env, core.Environment())
	if err != nil {
		return nil, err
	}
	// The auth's default roles validate against the generated collection when its engine
	// opens; the collection is passed in here, since the auth package imports no router.
	// The auth opens its stores on the driver's Spanner client: the one vendor-specific
	// seam left in the level, pending the PostgreSQL client.
	// The tenant roster is built before the staff auth, which takes what makes a tenant:
	// nobody creates one directly, and an invited person's first sign-in makes it,
	// through the generated maker over the Tenant record, the roster and the live
	// service, so the instance that took the sign-in serves the new tenant at the
	// person's next request and the others on the tenants signal. startTenants starts
	// the roster once the level holds the auth.
	tenants := app.NewTenantRoster(db.ResourceClient, resource.WithTenantSignals(liveService))
	staffAuth, err := staff.New(ctx, db.SpannerClient, env.staffSettings(router.Collection(), liveService, cookieKey, sender, app.NewTenantMaker(tenants, liveService)))
	if err != nil {
		return nil, errors.Wrap(err, "staff.New()")
	}

	membersAuth, err := members.New(ctx, db.SpannerClient, env.membersSettings(router.Collection(), liveService, cookieKey, sender))
	if err != nil {
		return nil, errors.Wrap(err, "members.New()")
	}

	conf := &DataConfiguration{
		coreConfiguration: core,
		env:               env,
		database:          db,
		cursorKey:         cursorKey,
		secretKeys:        secretKeys,
		staff:             staffAuth,
		tenants:           tenants,
		members:           membersAuth,
		live:              liveService,
	}
	if err := conf.startTenants(ctx); err != nil {
		return nil, errors.Wrap(err, "startTenants()")
	}

	return conf, nil
}

// Close releases the level's clients in the reverse of their opening (the auths before
// the live service their engines signal through), then the levels below it.
func (c *DataConfiguration) Close() {
	if err := c.staff.Close(); err != nil {
		log.Print(errors.Wrap(err, "staff.Auth.Close()"))
	}
	if err := c.members.Close(); err != nil {
		log.Print(errors.Wrap(err, "members.Auth.Close()"))
	}
	if err := c.live.Close(); err != nil {
		log.Print(errors.Wrap(err, "liveservice.Service.Close()"))
	}
	c.database.Close()
	c.coreConfiguration.Close()
}

// Database returns the database identity.
func (c *DataConfiguration) Database() DatabaseSettings {
	return c.env.Database
}

// ResourceClient returns the database client the resource layer uses: the driver's.
func (c *DataConfiguration) ResourceClient() resource.Client {
	return c.database.ResourceClient
}

// CursorKey returns the key that seals list cursors.
func (c *DataConfiguration) CursorKey() *resource.CursorKey {
	return c.cursorKey
}

// SecretKeys returns the application's secret keys: what a row's generated Open method
// opens a stored secret field with, outside a transaction. Nil where the environment
// carries no version of the application secret, which opens nothing.
func (c *DataConfiguration) SecretKeys() *resource.SecretKeys {
	return c.secretKeys
}

// Access returns the permission engine the handlers check against.
func (c *DataConfiguration) Access() access.Controller {
	return c.staff.Access()
}

// UserManager returns the permission engine's writer: roles, grants, and role
// assignments.
func (c *DataConfiguration) UserManager() access.UserManager {
	return c.staff.Access().UserManager()
}

// Staff returns the staff auth: the one the console binds to.
func (c *DataConfiguration) Staff() *staff.Auth {
	return c.staff
}

// StaffIdentity returns the staff auth's identity client, which the auth builds when it
// opens (staff.Auth.Identity): what the generated methods that manage the auth's people run
// over. A membership one of them commits is a policy write the auth's engine announces
// to every instance.
func (c *DataConfiguration) StaffIdentity() *staffidentity.Client {
	return c.staff.Identity()
}

// StaffAdministrator returns the email address of the staff auth's first administrator,
// which the placement names and the migrate command has the invitation mailed to; empty
// where the deployment names none.
func (c *DataConfiguration) StaffAdministrator() string {
	return c.env.StaffAdministrator
}

// Members returns the members auth: the one the portal binds to.
func (c *DataConfiguration) Members() *members.Auth {
	return c.members
}

// MembersIdentity returns the members auth's identity client, which the auth builds when it
// opens (members.Auth.Identity): what the generated methods that manage the auth's people run
// over. A membership one of them commits is a policy write the auth's engine announces
// to every instance.
func (c *DataConfiguration) MembersIdentity() *membersidentity.Client {
	return c.members.Identity()
}

// MembersAdministrator returns the email address of the members auth's first
// administrator, which the placement names and the migrate command has the invitation
// mailed to; empty where the deployment names none.
func (c *DataConfiguration) MembersAdministrator() string {
	return c.env.MembersAdministrator
}

// Live returns the live service the generated handlers subscribe through and publish
// to, and the application's instances signal each other through: the Firestore service
// over the database the deployment names or the emulator, never nil, since the live
// service is required.
func (c *DataConfiguration) Live() live.Service {
	return c.live
}

// LiveOrigins returns the origins the browser reaches the change feed at, for the
// content security policy: the Firestore emulator in development, Firebase's hosts in
// production.
func (c *DataConfiguration) LiveOrigins() []string {
	return c.env.Live.BrowserOrigins()
}

// startTenants starts the tenant roster, built over the Tenant record with the generated
// constructor where the level is opened: the roster reads the Tenants table once, fails the start
// when it cannot (the schema is behind the release), and keeps the set current until
// ctx ends, rereading on the tenants signal the record's generated write paths publish
// through the live service (a tenant made or deleted on any instance) and at its
// backstop. The generated DomainGuard and the consolidated dispatcher ask it before a
// tenant-scoped request runs, and it rereads the table first when its copy is past the
// backstop or behind a signal, so a new tenant is usable at
// once, on every instance and on every outlet, without a restart. The foothold half of
// the concealed-domain answer comes from the session's permissions, in the store of the
// auth the request came through.
func (c *DataConfiguration) startTenants(ctx context.Context) error {
	if err := c.tenants.Start(ctx); err != nil {
		return errors.Wrap(err, "resource.TenantRoster.Start()")
	}
	// The invitation screen is read by a person not yet signed in, who can read no
	// tenant record: the roster names the tenant an invitation seats them in, from its
	// copy, so the screen says where they are invited and not the tenant's id.
	c.staff.Session().SetTenantNames(c.tenants)
	c.members.Session().SetTenantNames(c.tenants)

	return nil
}

// TenantRoster returns the application's tenant roster: the tenants as the generated
// guard knows them, and the roster a session's tenant list is filtered from.
func (c *DataConfiguration) TenantRoster() *resource.TenantRoster {
	return c.tenants
}

// TenantDeclarations reads what a tenant declares about who may enter it from the
// roster's copy, reloaded on every write of the Tenant record or its directories: the
// request-time half of the declaration, which filters a session's tenant list. The
// sign-in half reads the same declaration in the sign-in's transaction, through the
// generated reader each auth's settings carry.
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

// dataConfig holds the environment every database-opening process reads.
type dataConfig struct {
	Database DatabaseSettings
	Live     LiveSettings

	// SessionTimeout is the idle timeout of a browser session.
	SessionTimeout time.Duration `env:"APP_DEFAULT_SESSION_TIMEOUT,default=10m"`

	// CookieKey signs session cookies: a Base64-encoded string of at least 32 bytes of
	// cryptographically secure random data. Unset, an ephemeral key is generated at
	// startup.
	CookieKey string `env:"APP_COOKIE_KEY" secret:"generated"`

	// SecretKey declares the application secret: 32 random bytes kept in versions, which
	// every stored secret field (conditions:"secret") is encrypted with. secret:"versioned"
	// has the deployment generate it and hand the service every enabled version, each in
	// a variable of its own named by this one and the version's number (APP_SECRET_KEY_1,
	// APP_SECRET_KEY_2). No variable has this name itself, so the field stays empty: the
	// versions are read into the key holder when the level opens
	// (resource.SecretKeysFromEnv, under this name).
	SecretKey string `env:"APP_SECRET_KEY" secret:"versioned"`

	// PublicURL is the application's address as a browser reaches it, scheme and host
	// with no path: every link the auths mail (an invitation, an address verification, a
	// sign-up) opens the login page under it. The dev proxy in development; a deployment
	// sets the served hostname, which the stack derives from the site's canonical one.
	PublicURL string `env:"APP_PUBLIC_URL,required"`

	// MailMailbox and MailAppPassword send the auths' mail through the Google Workspace
	// SMTP relay as the mailbox (a no-reply address of the organization's domain, with
	// two-step verification and an app password, the secret); MailFrom is the address the
	// mail is from when it is not the mailbox, an alias of its account. Unset in
	// development (APP_ENVIRONMENT=development), the session library's logging stand-in
	// writes each message to the log instead of sending it; unset anywhere else, the
	// application does not start.
	MailMailbox     string `env:"APP_MAIL_MAILBOX"`
	MailFrom        string `env:"APP_MAIL_FROM"`
	MailAppPassword string `env:"APP_MAIL_APP_PASSWORD" secret:"true"`

	// StaffAdministrator is the email address of the staff auth's first administrator
	// (staff.AdministratorVariable), which the placement names for each environment:
	// while nobody of the auth holds the Super Administrator role the migrate command
	// has an invitation mailed there (staff.Auth.InviteAdministrator), and the person
	// signs in from its link. It is an address, not a secret, and no password is
	// generated for the person. Unset in development, where the bootstrap creates the
	// development logins instead, one of them holding the role.
	StaffAdministrator string `env:"APP_STAFF_ADMINISTRATOR"`

	// The members auth's directory registration (pkg/auth/members, user/directory/login):
	// the tenant whose accounts it admits, the app registration's client credentials, and
	// the callback the directory returns the browser to, under the registration's
	// variables (APP_<AUTH>_<REGISTRATION>_*). An empty client ID leaves the method
	// unregistered. Under the session library's skipAuth build tag the directory is
	// simulated and no client is used: the client ID still says whether the method is
	// registered, and beyond it only what the simulated sign-in presents is read.
	MembersDirectoryTenantID            string `env:"APP_MEMBERS_DIRECTORY_TENANT_ID"`
	MembersDirectoryAdministeredTenants string `env:"APP_MEMBERS_DIRECTORY_ADMINISTERED_TENANTS"`
	MembersDirectoryClientID            string `env:"APP_MEMBERS_DIRECTORY_CLIENT_ID"`
	MembersDirectoryClientSecret        string `env:"APP_MEMBERS_DIRECTORY_CLIENT_SECRET"        secret:"true"`
	MembersDirectoryRedirectURL         string `env:"APP_MEMBERS_DIRECTORY_REDIRECT_URL"`

	// MembersAdministrator is the email address of the members auth's first administrator
	// (members.AdministratorVariable), which the placement names for each environment:
	// while nobody of the auth holds the Super Administrator role the migrate command
	// has an invitation mailed there (members.Auth.InviteAdministrator), and the
	// person's sign-in through the directory from its link accepts it and is given the
	// roles; the address the directory gives must be the invited one. Unset in
	// development, where the bootstrap seeds the development members.
	MembersAdministrator string `env:"APP_MEMBERS_ADMINISTRATOR"`
}

// staffSettings builds the staff auth's settings: the generated collection its default
// roles validate against, the live service its engine signals policy changes through, the
// cookie key its sessions are signed with, the session timeout, the sender its mail goes
// through with the login page its links open, the console's device page, where a
// command-line client asking for the devices outlet sends a staff login for approval,
// and the generated reader of a tenant's declaration, which the sign-in rule reads in the
// sign-in's transaction. A directory registration's settings join the literal here
// (impulse add method), read from the environment under the registration's variables, so
// the constructor stays one call per auth.
//
// tenants is what makes a tenant from an accepted invitation: the generated maker, which
// the level builds over the roster and hands to the auth a tenant is made through.
func (env *dataConfig) staffSettings(collection access.PermissionCollection, signals staff.Signals, cookieKey string, sender mail.Sender, tenants identity.TenantMaker) *staff.Settings {
	return &staff.Settings{
		Collection:         collection,
		Signals:            signals,
		CookieKey:          cookieKey,
		SessionTimeout:     env.SessionTimeout,
		Mail:               sender,
		MailLoginURL:       env.PublicURL + "/console/login",
		DevicePage:         "/console/device",
		TenantDeclarations: app.NewTenantDeclarationReader(),
		TenantDirectories:  app.NewTenantDirectoryReader(),
		TenantMaker:        tenants,
	}
}

// membersSettings builds the members auth's settings: the generated collection, the live
// service, the cookie key, the session timeout and the sender its mail goes through as
// the staff auth's, the portal's login page, where a refused directory sign-in returns to
// (the data level knows it because the auth's error redirects are configured here), and
// the directory registration's settings, read from the environment under the
// registration's variables.
func (env *dataConfig) membersSettings(collection access.PermissionCollection, signals members.Signals, cookieKey string, sender mail.Sender) *members.Settings {
	return &members.Settings{
		Collection:     collection,
		Signals:        signals,
		CookieKey:      cookieKey,
		SessionTimeout: env.SessionTimeout,
		Mail:           sender,
		MailLoginURL:   env.PublicURL + "/portal/login",
		LoginURL:       "/portal/login",
		Directory: members.DirectorySettings{
			TenantID:            env.MembersDirectoryTenantID,
			AdministeredTenants: env.MembersDirectoryAdministeredTenants,
			ClientID:            env.MembersDirectoryClientID,
			ClientSecret:        env.MembersDirectoryClientSecret,
			RedirectURL:         env.MembersDirectoryRedirectURL,
		},
		TenantDeclarations: app.NewTenantDeclarationReader(),
		TenantDirectories:  app.NewTenantDirectoryReader(),
	}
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
// start: the links and codes it mails are secrets, and a log is no place for them. The
// log is no mailbox (mail.Delivers): while nobody of an auth holds the Super
// Administrator role the migrate command refuses to invite its first administrator
// through it, since an invitation's link is never written to a log, so the mailbox and
// its app password come before the first release.
func openMailSender(env *dataConfig, environment string) (mail.Sender, error) {
	if env.MailMailbox == "" || env.MailAppPassword == "" {
		if environment != developmentEnvironment {
			return nil, errNoMailbox
		}

		return mail.Log{}, nil
	}
	sender, err := workspace.New(&workspace.Settings{Mailbox: env.MailMailbox, From: env.MailFrom, AppPassword: env.MailAppPassword, Name: staff.Application})
	if err != nil {
		return nil, errors.Wrap(err, "workspace.New()")
	}

	return sender, nil
}
