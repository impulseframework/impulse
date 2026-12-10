package deployment

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"os/signal"
	"slices"
	"strings"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/resource/filestore"
	"github.com/impulseframework/impulse/session"
)

// IdentitiesFile is an application's development identities, which the bootstrap reads
// from the application's root: one list per Logins under its Key, each entry a login
// ("user"), its password where the list carries passwords ("password"), its person's
// name ("name") and email address ("email") where the entry gives them, and its roles
// ("roles") by where each is held, mirroring accesstypes.PolicyScope: the global
// partition ("global"), every tenant domain ("everyDomain", one membership that reaches
// every tenant, the seeded ones and those created later), and single domains
// ("domains", by the tenant's name where the list has Tenants, else by the domain
// itself). The name and the address are optional in every list, with passwords or
// without, and the account is created with them as the entry gives them
// (session.CreateUserRequest): the name is what a page shows in place of the login, and
// the address is written unconfirmed, so a sign-in that waits for a mailed code sends it
// there without asking the person for an address, and the code confirms it. Development
// only: a deployed application's membership comes from its identity provider or its
// administration surface.
const IdentitiesFile = "cmd/bootstrap/users.json"

// LoginAccounts is what creating a development login asks of an auth's session API
// (session.AuthAPI): an account under the login, with its password where it has one and
// its person's name and email address where its entry gives them.
type LoginAccounts interface {
	// CreateSessionUser creates an account under the request's username.
	CreateSessionUser(ctx context.Context, req *session.CreateUserRequest, customData ...*session.NoCustomData) (impulse.UUID, error)
}

// TenantNames is what finding a tenant by its name asks of the application's tenant
// roster (resource.TenantRoster): the tenant's domain, refused for a name no tenant or
// more than one tenant carries.
type TenantNames interface {
	// Named answers the domain of the tenant that carries the name.
	Named(name string) (accesstypes.Domain, error)
}

// Logins is one list of an application's development identities file: the logins the
// bootstrap creates on one auth.
type Logins[D any] struct {
	// Key is the list's name in the file ("users"); Created is what the printed line
	// calls one of its entries ("login" in "Created login %s") and Named what an error
	// calls one ("user" in "...: user %s").
	Key, Created, Named string
	// Passwords says the entries carry a password the login is created with.
	Passwords bool
	// Accounts answers the auth's session API, which creates each login, and Roles the
	// auth's user manager, which gives its roles.
	Accounts func(data D) LoginAccounts
	Roles    func(data D) access.UserManager
	// Tenants answers the application's tenant roster, by which "domains" names a tenant;
	// nil where the application has no tenants and "domains" names a domain itself.
	Tenants func(data D) TenantNames
}

// Bootstrap is an application's development bootstrap.
type Bootstrap[D any] struct {
	// Command is the application's migrate command, whose steps the bootstrap runs.
	Command *Command[D]
	// Seeded is the line printed once the development seed is applied, with the seed's
	// source for %s; empty prints none.
	Seeded string
	// Logins are the lists of the identities file, in the order they are created.
	Logins []Logins[D]
	// AfterLogins is the application's own step once the logins are created and given
	// their roles, with the data level open: where an application with a persona sign-in
	// seeds its cast for a development run. out is where Run prints. Nil runs nothing.
	AfterLogins func(ctx context.Context, data D, out io.Writer) error
	// FileStores answers the URLs of the application's file stores, from its settings. Run
	// empties each that is a directory before the development seed (EmptyFileStores). Nil
	// where the application stores no file.
	FileStores func(ctx context.Context) ([]string, error)

	// out is where the bootstrap says what it did, and identities the file it reads the
	// logins from; empty, os.Stdout and IdentitiesFile. The package's tests set them.
	out        io.Writer
	identities string
}

// BootstrapMain runs the bootstrap until the program is interrupted, and ends the
// program with the error of a run that failed: what an application's cmd/bootstrap calls.
func BootstrapMain[D any](b *Bootstrap[D]) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := b.Run(ctx)
	stop()
	if err != nil {
		log.Fatal(err)
	}
}

// Run bootstraps a development database in a Spanner emulator, and refuses to run
// against anything but one: it creates the instance and the database, applies the
// schema migrations, empties the file stores that are directories, applies the
// development seed, opens the data level, checks the role policy of each auth of the
// command, brings the feature flags to the release's declarations, creates the
// development logins of each list with their roles, and runs the application's own step
// after them. The seed comes before the data level opens, since a tenant roster reads its
// table at its start, so a login's single-tenant membership names a tenant the roster
// lists.
func (b *Bootstrap[D]) Run(ctx context.Context) error {
	c := b.Command
	if c == nil {
		return errors.New("the bootstrap was given no Command: set deployment.Bootstrap.Command")
	}
	if missing := c.missing(); missing != "" {
		return errors.Newf("the bootstrap was given no %[1]s: set deployment.Command.%[1]s", missing)
	}
	out := b.out
	if out == nil {
		out = os.Stdout
	}
	s := c.stepsOf()
	if err := b.prepareDatabase(ctx, s, out); err != nil {
		return err
	}

	data, err := c.Open(ctx)
	if err != nil {
		return errors.Wrap(err, "deployment.Command.Open()")
	}
	defer c.Close(data)

	// The default roles travel with the release: opening the data level validated each
	// auth's role file against the collection, so nothing provisions them. The check
	// prints what each store holds that this release cannot use as written.
	for _, auth := range c.Auths {
		if err := s.checkRoles(ctx, auth.Engine(data), auth.Name); err != nil {
			return errors.Wrapf(err, "deployment.CheckRoles(%s)", auth.Name)
		}
		fmt.Fprintf(out, "Checked the %s auth's role policy\n", auth.Name)
	}
	// The feature flags the release declares, written off where the table has no row for
	// them (the development seed's rows keep their state), as the deploy writes them.
	if err := s.migrateFeatures(ctx, c.Resource(data), c.Features); err != nil {
		return errors.Wrap(err, "deployment.MigrateFeatures()")
	}

	identities, err := b.readIdentities()
	if err != nil {
		return err
	}
	for i := range b.Logins {
		if err := b.Logins[i].create(ctx, data, identities[b.Logins[i].Key], out); err != nil {
			return err
		}
	}
	if b.AfterLogins != nil {
		return b.AfterLogins(ctx, data, out)
	}

	return nil
}

// EmptyFileStores removes every object from each of the stores that is a directory
// (file://) and says so on out, a line for each: the development bootstrap runs it
// before the seed, when no row holds a file, so the seeded database starts with no file
// that no row holds. A bucket store is left alone and is not opened: a bucket's objects
// are the orphaned-file cleanup's to judge. Each directory opens through filestore.Open,
// as the data level opens it.
func EmptyFileStores(ctx context.Context, out io.Writer, storeURLs ...string) error {
	for _, storeURL := range storeURLs {
		if !strings.HasPrefix(storeURL, filestore.SchemeDir+"://") {
			continue
		}
		if err := emptyFileStore(ctx, out, storeURL); err != nil {
			return err
		}
	}

	return nil
}

// emptyFileStore deletes every object the store at storeURL holds.
func emptyFileStore(ctx context.Context, out io.Writer, storeURL string) error {
	store, err := filestore.Open(ctx, storeURL)
	if err != nil {
		return errors.Wrap(err, "filestore.Open()")
	}
	defer store.Close()

	var keys []string
	for obj, err := range store.Objects(ctx) {
		if err != nil {
			return errors.Wrap(err, "filestore.Store.Objects()")
		}
		keys = append(keys, obj.Key)
	}
	if err := store.Delete(ctx, keys); err != nil {
		return errors.Wrap(err, "filestore.Store.Delete()")
	}
	fmt.Fprintf(out, "Emptied the file store %s (%d objects)\n", storeURL, len(keys))

	return nil
}

// prepareDatabase readies the emulator's database before the data level opens: the
// instance and the database, the schema migrations, the file stores emptied, and the
// development seed.
func (b *Bootstrap[D]) prepareDatabase(ctx context.Context, s *steps, out io.Writer) error {
	settings, err := b.Command.Database(ctx)
	if err != nil {
		return errors.Wrap(err, "deployment.Command.Database()")
	}
	// The emulator host is the database driver's setting (SPANNER_EMULATOR_HOST, the
	// variable the client library reads too), so the settings say where the client
	// would connect; the bootstrap targets nothing but an emulator.
	if settings.EmulatorHost == "" {
		return errors.New("SPANNER_EMULATOR_HOST must be set: the bootstrap only targets a Spanner emulator")
	}
	if err := s.createInstance(ctx, settings.ProjectID, settings.InstanceID); err != nil {
		return err
	}
	fmt.Fprintf(out, "Created instance %s\n", settings.InstanceID)
	if err := s.createDatabase(ctx, settings.ProjectID, settings.InstanceID, settings.DatabaseName); err != nil {
		return err
	}
	fmt.Fprintf(out, "Created database %s\n", settings.DatabaseName)

	// From here the bootstrap runs the deployment's own steps.
	if err := s.migrateSchema(ctx, settings); err != nil {
		return errors.Wrap(err, "deployment.MigrateSchema()")
	}
	fmt.Fprintln(out, "Applied the schema migrations")
	// The file stores are emptied before the seed: no row holds a file yet.
	if b.FileStores != nil {
		urls, err := b.FileStores(ctx)
		if err != nil {
			return err
		}
		if err := s.emptyFileStores(ctx, out, urls...); err != nil {
			return errors.Wrap(err, "deployment.EmptyFileStores()")
		}
	}
	// The development seed: the same data migrations the migrate command applies with
	// -seed in test environments, so development and a pull-request environment start
	// from the same data.
	if err := s.seedDevelopmentData(ctx, settings); err != nil {
		return errors.Wrap(err, "deployment.SeedDevelopmentData()")
	}
	if b.Seeded != "" {
		fmt.Fprintf(out, b.Seeded+"\n", DevSeedSource)
	}

	return nil
}

// devLogin is one entry of a list of the identities file: User is its login, and its
// roles are held by the id of the account the bootstrap creates under it, which is how
// the permission store names a person. Name and Email are its person's name and email
// address, nil where the entry gives none: the account is created with them as the
// entry gives them, and the session library's own rules judge them.
type devLogin struct {
	User     string   `json:"user"`
	Password string   `json:"password"`
	Name     *string  `json:"name"`
	Email    *string  `json:"email"`
	Roles    devRoles `json:"roles"`
}

// devRoles is an entry's role memberships by where each is held.
type devRoles struct {
	Global      []accesstypes.Role            `json:"global"`
	EveryDomain []accesstypes.Role            `json:"everyDomain"`
	Domains     map[string][]accesstypes.Role `json:"domains"`
}

// readIdentities reads the identities file's lists by their keys; a key the file does
// not carry is a list with no entry.
func (b *Bootstrap[D]) readIdentities() (map[string][]devLogin, error) {
	file := b.identities
	if file == "" {
		file = IdentitiesFile
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, errors.Wrapf(err, "os.ReadFile(%q)", file)
	}
	var lists map[string][]devLogin
	if err := json.Unmarshal(raw, &lists); err != nil {
		return nil, errors.Wrapf(err, "json.Unmarshal(%q)", file)
	}

	return lists, nil
}

// create creates each entry's login on the list's auth, with its password where the list
// carries passwords and with the name and the email address the entry gives, and gives
// it its roles.
func (l *Logins[D]) create(ctx context.Context, data D, entries []devLogin, out io.Writer) error {
	if len(entries) == 0 {
		return nil
	}
	if l.Accounts == nil || l.Roles == nil {
		return errors.Newf("the bootstrap's logins under %q were given no Accounts or no Roles: set both on deployment.Logins", l.Key)
	}
	accounts, manager := l.Accounts(data), l.Roles(data)
	var tenants TenantNames
	if l.Tenants != nil {
		tenants = l.Tenants(data)
	}
	for _, entry := range entries {
		var password *string
		if l.Passwords {
			password = &entry.Password
		}
		req := &session.CreateUserRequest{ID: impulse.NullUUID{UUID: impulse.NilUUID, Valid: false}, Username: entry.User, Password: password, Disabled: false, Email: entry.Email, Name: entry.Name}
		id, err := accounts.CreateSessionUser(ctx, req)
		if err != nil {
			return errors.Wrapf(err, "session.AuthAPI.CreateSessionUser(): %s %s", l.Named, entry.User)
		}
		fmt.Fprintf(out, "Created %s %s\n", l.Created, entry.User)
		if err := assignRoles(ctx, manager, tenants, entry.User, accesstypes.User(id.String()), entry.Roles, out); err != nil {
			return err
		}
	}

	return nil
}

// assignRoles writes the identity's memberships where each is held: the global partition
// first, then every tenant domain, then each single domain in the order of its key in the
// file, by the tenant's name where the application has tenants (found in the roster). user
// is the account the roles are held by, the id of the login's user, and login its username,
// which the lines printed read.
func assignRoles(ctx context.Context, manager access.UserManager, tenants TenantNames, login string, user accesstypes.User, roles devRoles, out io.Writer) error {
	if len(roles.Global) > 0 {
		if err := manager.AddUserRoles(ctx, accesstypes.GlobalPolicyScope(), user, roles.Global...); err != nil {
			return errors.Wrapf(err, "access.UserManager.AddUserRoles(): user %s in the global partition", login)
		}
		fmt.Fprintf(out, "Assigned %v to %s in the global partition\n", roles.Global, login)
	}
	if len(roles.EveryDomain) > 0 {
		if err := manager.AddUserRoles(ctx, accesstypes.EveryDomainPolicyScope(), user, roles.EveryDomain...); err != nil {
			return errors.Wrapf(err, "access.UserManager.AddUserRoles(): user %s in every domain", login)
		}
		fmt.Fprintf(out, "Assigned %v to %s in every domain\n", roles.EveryDomain, login)
	}
	for _, key := range slices.Sorted(maps.Keys(roles.Domains)) {
		domainRoles := roles.Domains[key]
		if tenants == nil {
			domain := accesstypes.Domain(key)
			if err := manager.AddUserRoles(ctx, accesstypes.DomainPolicyScope(domain), user, domainRoles...); err != nil {
				return errors.Wrapf(err, "access.UserManager.AddUserRoles(): user %s in domain %s", login, domain)
			}
			fmt.Fprintf(out, "Assigned %v to %s in domain %s\n", domainRoles, login, domain)

			continue
		}
		domain, err := tenants.Named(key)
		if err != nil {
			return errors.Wrapf(err, "resource.TenantRoster.Named(): user %s", login)
		}
		if err := manager.AddUserRoles(ctx, accesstypes.DomainPolicyScope(domain), user, domainRoles...); err != nil {
			return errors.Wrapf(err, "access.UserManager.AddUserRoles(): user %s in the tenant %s (%s)", login, key, domain)
		}
		fmt.Fprintf(out, "Assigned %v to %s in the tenant %s (%s)\n", domainRoles, login, key, domain)
	}

	return nil
}
