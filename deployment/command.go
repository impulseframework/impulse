package deployment

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/access"
	initiator "github.com/impulseframework/impulse/db"
	"github.com/impulseframework/impulse/resource"
	database "github.com/impulseframework/impulse/resource/database/spanner"
)

// Auth is one auth of the application as a release works on it.
type Auth[D any] struct {
	// Name is the auth's name.
	Name string
	// Engine answers the auth's permission engine, whose role policy every release checks.
	Engine func(data D) *access.Client
	// Administrator answers the auth's first administrator; nil for an auth that
	// invites none.
	Administrator func(data D) *Administrator
}

// Command is an application's migrate command: what the application alone knows,
// which Main and Execute run the release's steps over.
type Command[D any] struct {
	// Database loads the database's settings from the environment.
	Database func(ctx context.Context) (database.Settings, error)
	// Open opens the application's data level and Close closes it.
	Open  func(ctx context.Context) (D, error)
	Close func(data D)
	// Resource answers the application's resource client.
	Resource func(data D) resource.Client
	// Auths are the application's auths, in the order their roles are checked and
	// their first administrators invited.
	Auths []Auth[D]
	// Features are the feature flags the release declares, and SecretHolders the
	// resources that hold a stored secret.
	Features      []resource.FeatureDeclaration
	SecretHolders []resource.SecretHolder
	// Seeded is the application's own step under -seed, run once the data level is
	// open and the roles are checked, before the first administrators are invited:
	// where an application with a persona sign-in seeds its cast. Nil runs nothing.
	Seeded func(ctx context.Context, data D, out io.Writer) error

	// steps are the release's steps on the database and the timer of its deadline; nil
	// runs the package's own (releaseSteps). The package's tests set them to run the
	// command's order without a database.
	steps *steps
}

// steps are the release's steps on the database, the timer that arms the deadline of a
// run that opens the data level, and the bootstrap's creation of an emulator's instance
// and database.
type steps struct {
	createInstance      func(ctx context.Context, project, instance string) error
	createDatabase      func(ctx context.Context, project, instance, name string) error
	emptyFileStores     func(ctx context.Context, out io.Writer, storeURLs ...string) error
	migrateSchema       func(ctx context.Context, settings database.Settings) error
	seedDevelopmentData func(ctx context.Context, settings database.Settings) error
	checkRoles          func(ctx context.Context, client *access.Client, name string) error
	migrateFeatures     func(ctx context.Context, client resource.Client, declared []resource.FeatureDeclaration) error
	afterFunc           func(d time.Duration, f func()) *time.Timer
}

// releaseSteps are the steps a release runs: the package's own, and time.AfterFunc.
func releaseSteps() *steps {
	return &steps{
		createInstance: createInstance, createDatabase: createDatabase, emptyFileStores: EmptyFileStores,
		migrateSchema: MigrateSchema, seedDevelopmentData: SeedDevelopmentData, checkRoles: CheckRoles,
		migrateFeatures: MigrateFeatures, afterFunc: time.AfterFunc,
	}
}

// createInstance creates an emulator's instance.
func createInstance(ctx context.Context, project, instance string) error {
	if err := initiator.NewSpannerInstance(ctx, project, instance); err != nil {
		return errors.Wrapf(err, "initiator.NewSpannerInstance(): %s", instance)
	}

	return nil
}

// createDatabase creates an emulator's database, and closes the client that made it.
func createDatabase(ctx context.Context, project, instance, name string) error {
	db, err := initiator.NewSpannerDatabase(ctx, project, instance, name)
	if err != nil {
		return errors.Wrapf(err, "initiator.NewSpannerDatabase(): %s", name)
	}
	if err := db.Close(); err != nil {
		return errors.Wrap(err, "initiator.SpannerDB.Close()")
	}

	return nil
}

// stepsOf answers the steps the command runs: its own where a test set them, the
// package's otherwise.
func (c *Command[D]) stepsOf() *steps {
	if c.steps != nil {
		return c.steps
	}

	return releaseSteps()
}

// The exit codes: the arguments refused before anything is opened (as the flag package
// exits), and a run that failed.
const (
	exitRefused = 2
	exitFailed  = 1
)

// errRefused marks arguments the flag package refused and reported itself.
var errRefused = errors.New("the arguments were refused")

// reachDeadline is how long a run gives the database to answer as it opens the data
// level, and reachWords is how the command's help and its error give that time.
const (
	reachDeadline = time.Minute
	reachWords    = "one minute"
)

// Main runs the command with the program's arguments and exits with its code: what an
// application's cmd/deployment/migrate calls with its deploy package's Command.
func Main[D any](c *Command[D]) {
	os.Exit(c.Execute(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}

// Execute runs the command with its arguments and answers the exit code; a refusal of
// the arguments and a failed run say why on stderr. A command missing what it opens the
// database and the data level with is refused before its arguments are read.
func (c *Command[D]) Execute(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if missing := c.missing(); missing != "" {
		fmt.Fprintf(stderr, "the migrate command was given no %[1]s: set deployment.Command.%[1]s\n", missing)

		return exitRefused
	}
	o, err := c.parse(args, stderr)
	switch {
	case errors.Is(err, flag.ErrHelp):
		return 0
	case errors.Is(err, errRefused):
		return exitRefused
	case err != nil:
		fmt.Fprintln(stderr, err)

		return exitRefused
	}
	if err := c.run(ctx, o, stdout); err != nil {
		fmt.Fprintln(stderr, err)

		return exitFailed
	}

	return 0
}

// missing names the first of the fields every run needs that the command was not given,
// empty when it has them all.
func (c *Command[D]) missing() string {
	switch {
	case c.Database == nil:
		return "Database"
	case c.Open == nil:
		return "Open"
	case c.Close == nil:
		return "Close"
	case c.Resource == nil:
		return "Resource"
	default:
		return ""
	}
}

// AdministratorAuths names the auths whose first administrator the deployment invites, in
// the order a release invites them: the auths whose Administrator is set. They are what
// the command's -reinvite-administrator takes.
func (c *Command[D]) AdministratorAuths() []string {
	var names []string
	for i := range c.Auths {
		if c.Auths[i].Administrator != nil {
			names = append(names, c.Auths[i].Name)
		}
	}

	return names
}

// options are the flags, parsed.
type options struct {
	seed      bool
	version   bool
	force     versionFlag
	forceData versionFlag
	// retireSecret is the variable of the version of the application secret to retire
	// (APP_SECRET_KEY_1); empty when the command is not asked to retire one.
	retireSecret string
	// reinviteAdministrator is the auth whose first administrator's invitation is to be
	// sent again; empty when the command is not asked to send one.
	reinviteAdministrator string
}

// versionFlag is a version to force: set once given, -1 meaning no version.
type versionFlag struct {
	set bool
	n   int
}

func (f *versionFlag) String() string {
	if !f.set {
		return ""
	}

	return strconv.Itoa(f.n)
}

// Set reads the version: an integer 0 or above, or -1 for no version.
func (f *versionFlag) Set(s string) error {
	n, err := strconv.Atoi(s)
	if err != nil || n < -1 {
		return errors.Newf("%q is not a version: an integer 0 or above, or -1 for no version", s)
	}
	f.set, f.n = true, n

	return nil
}

// parse reads the arguments and refuses, before anything is opened, what cannot run
// together: a force applies no migration, so neither -seed nor -version goes with it,
// and -version applies none either, so -seed does not go with it; a retirement and a
// fresh invitation each go alone, and the invitation names an auth that invites. An
// application none of whose auths invites a first administrator has no
// -reinvite-administrator.
func (c *Command[D]) parse(args []string, stderr io.Writer) (*options, error) {
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintf(stderr, "Usage of migrate:\n  Every run but -version and a force opens the application's data and gives the database %s to answer: "+
			"a database that has not answered by then stops the run, which names the database and its instance.\n", reachWords)
		fs.PrintDefaults()
	}
	var o options
	fs.BoolVar(&o.seed, "seed", false, "apply the development seed (schema/devseed) after the schema migrations, as data migrations; "+
		"the pipeline passes it in test environments and never in production")
	fs.BoolVar(&o.version, "version", false, "print what the schema and data migrations tables say about the database "+
		"(no version, a version, or dirty at one with the progress recorded) and exit; nothing is applied")
	fs.Var(&o.force, "force", "set the schema migrations table to this `version`, clean, print the row before and after, and exit; -1 means no version; the next run continues from it")
	fs.Var(&o.forceData, "force-data", "the same for the data migrations table")
	fs.StringVar(&o.retireSecret, "retire-secret", "", "retire one version of the application secret, named by the `variable` it is handed over in (APP_SECRET_KEY_1): "+
		"write every stored secret that names it again under the current version, confirm none is left, and exit; nothing is migrated")
	administrators := c.AdministratorAuths()
	if len(administrators) > 0 {
		fs.StringVar(&o.reinviteAdministrator, "reinvite-administrator", "", "withdraw the standing invitation of the named `auth`'s first administrator ("+
			strings.Join(administrators, ", ")+") and mail a fresh one to the address the placement names, for mail that was lost, and exit; "+
			"refused once somebody holds the Super Administrator role in the auth; nothing is migrated")
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil, errors.Wrap(err, "flag.FlagSet.Parse()")
		}

		return nil, errRefused
	}
	if fs.NArg() > 0 {
		return nil, errors.Newf("the command takes no argument: %q", fs.Arg(0))
	}
	forcing := o.force.set || o.forceData.set
	switch {
	case o.reinviteAdministrator != "" && (forcing || o.seed || o.version || o.retireSecret != ""):
		return nil, errors.New("-reinvite-administrator applies no migration and reports no version: it goes with no other flag")
	case o.reinviteAdministrator != "" && !slices.Contains(administrators, o.reinviteAdministrator):
		return nil, errors.Newf("-reinvite-administrator %s: no auth of that name invites a first administrator; name one of %s", o.reinviteAdministrator, strings.Join(administrators, ", "))
	case o.retireSecret != "" && (forcing || o.seed || o.version):
		return nil, errors.New("-retire-secret applies no migration and reports no version: it goes with no other flag")
	case forcing && o.seed:
		return nil, errors.New("-force and -force-data apply no migration: -seed cannot go with them")
	case forcing && o.version:
		return nil, errors.New("-version reports and -force changes: give one or the other")
	case o.version && o.seed:
		return nil, errors.New("-version applies no migration: -seed cannot go with it")
	}

	return &o, nil
}

// run does what the flags ask: the report, the force, the retirement, the fresh
// invitation, or the migrations.
func (c *Command[D]) run(ctx context.Context, o *options, out io.Writer) error {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()

	settings, err := c.Database(ctx)
	if err != nil {
		return errors.Wrap(err, "deployment.Command.Database()")
	}
	switch {
	case o.version:
		return report(ctx, settings, out)
	case o.force.set || o.forceData.set:
		return force(ctx, settings, o, out)
	case o.retireSecret != "":
		return c.retireSecret(ctx, settings, o.retireSecret, out)
	case o.reinviteAdministrator != "":
		return c.reinviteAdministrator(ctx, settings, o.reinviteAdministrator, out)
	}

	return c.migrate(ctx, settings, o.seed, out)
}

// report prints one line per migrations table: what it says about the database.
func report(ctx context.Context, settings database.Settings, out io.Writer) error {
	schema, data, err := Versions(ctx, settings)
	if err != nil {
		return errors.Wrap(err, "deployment.Versions()")
	}
	fmt.Fprintf(out, "%s: %s\n%s: %s\n", SchemaTable, schema, DataTable, data)

	return nil
}

// force sets each table asked for to its version, the schema's first, printing the row
// before and after each.
func force(ctx context.Context, settings database.Settings, o *options, out io.Writer) error {
	forces := []struct {
		table Table
		flag  versionFlag
	}{{SchemaTable, o.force}, {DataTable, o.forceData}}
	for _, f := range forces {
		if !f.flag.set {
			continue
		}
		before, err := row(ctx, settings, f.table)
		if err != nil {
			return err
		}
		if err := Force(ctx, settings, f.table, f.flag.n); err != nil {
			return errors.Wrap(err, "deployment.Force()")
		}
		after, err := row(ctx, settings, f.table)
		if err != nil {
			return err
		}
		to := "no version"
		if f.flag.n >= 0 {
			to = "version " + strconv.Itoa(f.flag.n)
		}
		fmt.Fprintf(out, "%s: %s\nforced %s to %s\n%s: %s\n", f.table, before, f.table, to, f.table, after)
	}

	return nil
}

// row is what one migrations table says about the database.
func row(ctx context.Context, settings database.Settings, table Table) (string, error) {
	schema, data, err := Versions(ctx, settings)
	if err != nil {
		return "", errors.Wrap(err, "deployment.Versions()")
	}
	if table == DataTable {
		return data.String(), nil
	}

	return schema.String(), nil
}

// retireSecret retires one version of the application secret: it opens the data level,
// whose resource client holds the secret keys built from every version in the
// environment, and writes every stored secret that names the version again under the
// current one.
func (c *Command[D]) retireSecret(ctx context.Context, settings database.Settings, variable string, out io.Writer) error {
	data, closeData, err := c.reachData(ctx, settings)
	if err != nil {
		return err
	}
	defer closeData()

	if err := RetireSecret(ctx, c.Resource(data), variable, out, c.SecretHolders...); err != nil {
		return errors.Wrap(err, "deployment.RetireSecret()")
	}

	return nil
}

// reinviteAdministrator sends the named auth's first administrator's invitation again:
// it opens the data level, whose auths mail through the environment's mailbox, withdraws
// the standing invitation and mails a fresh one to the address the placement names.
func (c *Command[D]) reinviteAdministrator(ctx context.Context, settings database.Settings, auth string, out io.Writer) error {
	data, closeData, err := c.reachData(ctx, settings)
	if err != nil {
		return err
	}
	defer closeData()

	if err := c.reinvite(ctx, data, auth, out); err != nil {
		return errors.Wrap(err, "deployment.Command.reinvite()")
	}

	return nil
}

// migrate is the deployment's migration step itself; out takes what it did about each
// first administrator's invitation and what the application's seed says.
func (c *Command[D]) migrate(ctx context.Context, settings database.Settings, seed bool, out io.Writer) error {
	// The schema goes first, before any client opens: the tables the data level's
	// clients read may not exist yet.
	steps := c.stepsOf()
	if err := steps.migrateSchema(ctx, settings); err != nil {
		return errors.Wrap(err, "deployment.MigrateSchema()")
	}

	// The seed, when this deployment asks for it: the development data as data
	// migrations, tracked apart from the schema, so a seeded database takes nothing
	// twice and a new seed file reaches it. Before the roles, as cmd/bootstrap does.
	if seed {
		if err := steps.seedDevelopmentData(ctx, settings); err != nil {
			return errors.Wrap(err, "deployment.SeedDevelopmentData()")
		}
	}

	data, closeData, err := c.reachData(ctx, settings)
	if err != nil {
		return err
	}
	defer closeData()

	// The default roles travel with the release: opening the data level validated each
	// auth's role file against the collection, so a release whose roles are wrong stopped
	// above. A domain role is held in every tenant domain, so a tenant created after this
	// deployment needs no step of its own. What is left is to print what each store holds
	// that this release cannot use as written.
	for i := range c.Auths {
		if err := steps.checkRoles(ctx, c.Auths[i].Engine(data), c.Auths[i].Name); err != nil {
			return errors.Wrap(err, "deployment.CheckRoles()")
		}
	}

	// The application's own step under the seed: an application with a cast of personas
	// seeds it here, before the invitations, so an environment whose cast holds the Super
	// Administrator role invites nobody and needs no mailbox.
	if seed && c.Seeded != nil {
		if err := c.Seeded(ctx, data, out); err != nil {
			return errors.Wrap(err, "deployment.Command.Seeded()")
		}
	}

	// The foothold: an auth where nobody holds the Super Administrator role has nobody to
	// administer it, so each auth's first administrator is invited now, after the roles
	// the release ships are in place, by an invitation mailed to the address the
	// placement names, and nobody is invited once somebody holds the role. A release that
	// must invite and cannot mail stops here: the link is never written to a log.
	if err := c.inviteAdministrators(ctx, data, out); err != nil {
		return errors.Wrap(err, "deployment.Command.inviteAdministrators()")
	}

	// The feature flags the release declares: a new flag is written off, a known one keeps
	// its state and takes the release's description, and one the release no longer
	// declares is deleted, so every instance of this release lists the same flags.
	if err := steps.migrateFeatures(ctx, c.Resource(data), c.Features); err != nil {
		return errors.Wrap(err, "deployment.MigrateFeatures()")
	}

	return nil
}

// administratorOf answers the named auth's first administrator, and refuses a name that
// is none of AdministratorAuths.
func (c *Command[D]) administratorOf(data D, auth string) (*Administrator, error) {
	for i := range c.Auths {
		if c.Auths[i].Name == auth && c.Auths[i].Administrator != nil {
			return c.Auths[i].Administrator(data), nil
		}
	}

	return nil, errors.Newf("no auth named %q invites a first administrator: name one of %s", auth, strings.Join(c.AdministratorAuths(), ", "))
}

// inviteAdministrators invites each auth's first administrator while nobody of the auth
// holds the Super Administrator role, the way into a deployed environment, and writes
// what it did to out, never the invitation's link. The invitation is mailed to the
// address the placement names for the environment and gives the Super Administrator role
// and the auth's first administrator's roles; the person signs in from its link by a
// method of the auth, where the invitation is what ties the sign-in to the roles, whoever
// else the method admits. No account is created ahead of them and no password is
// generated.
//
// Every release runs it, after the role check, so the invitation names roles the release
// ships. An invitation that stands for the address is left as it is and nothing is
// mailed; one that ran out (seven days) is replaced; one that stands for an address the
// placement no longer names is withdrawn, so its link no longer opens, and the address
// named now is mailed. Once somebody holds the Super Administrator role nobody is invited,
// nothing is mailed and no mailbox is asked for: every person after the first comes from
// the administration surface, and the development bootstrap creates its own logins
// instead, one of them holding the role; an invitation of the first administrator's that
// still stands then for an address the placement no longer names is withdrawn all the
// same. The role is what is asked: an account that holds nothing (a person who signed
// up, a persona who holds no such role) stops no invitation, and a holder whose account
// is disabled is a holder still. An application with a cast of personas seeds it before
// this step (Seeded), so an environment whose cast holds the role invites nobody. It
// refuses, with nothing mailed, while nobody holds the role and the placement names no
// address, and while nobody holds it and the environment has no mailbox to send as: an
// invitation's link is never written to a log, so the mailbox comes before the first
// release.
func (c *Command[D]) inviteAdministrators(ctx context.Context, data D, out io.Writer) error {
	for _, auth := range c.AdministratorAuths() {
		administrator, err := c.administratorOf(data, auth)
		if err != nil {
			return err
		}
		invited, err := administrator.Invite(ctx, administrator.Email)
		if err != nil {
			return invitationRefused(err, auth, "InviteAdministrator")
		}
		reportAdministrator(out, auth, invited)
	}

	return nil
}

// reinvite withdraws the standing invitation of the named auth's first administrator
// and mails a fresh one to the address the placement names, for mail that was lost: the
// earlier link no longer opens. It writes what it did to out, never the link. It is what
// the command's -reinvite-administrator runs, on demand from the deployment's
// operations, and it refuses once somebody holds the Super Administrator role, since
// somebody is then there to invite the others; it refuses as inviteAdministrators does
// besides.
func (c *Command[D]) reinvite(ctx context.Context, data D, auth string, out io.Writer) error {
	administrator, err := c.administratorOf(data, auth)
	if err != nil {
		return err
	}
	invited, err := administrator.Reinvite(ctx, administrator.Email)
	if err != nil {
		return invitationRefused(err, auth, "ReinviteAdministrator")
	}
	reportAdministrator(out, auth, invited)

	return nil
}

// reachData opens the data level and gives the database reachDeadline to answer. The
// level's clients wait for the database for as long as their context lives, which on a
// database that is not there is forever, so past the deadline the opening is called off
// and the run fails with one sentence that names the database and its instance. The
// level keeps the context it opened under, so closeData closes the level and ends the
// context after it.
func (c *Command[D]) reachData(ctx context.Context, settings database.Settings) (data D, closeData func(), err error) {
	ctx, cancel := context.WithCancel(ctx)
	deadline := c.stepsOf().afterFunc(reachDeadline, cancel)
	data, err = c.Open(ctx)
	if !deadline.Stop() {
		cancel()
		if err == nil {
			c.Close(data)
			err = context.DeadlineExceeded
		}
		var none D

		return none, nil, errors.Wrapf(err, "the database %s on the instance %s could not be opened within %s, so the run stopped: "+
			"check that both exist and that the environment names them", settings.DatabaseName, settings.InstanceID, reachWords)
	}
	if err != nil {
		cancel()
		var none D

		return none, nil, errors.Wrap(err, "deployment.Command.Open()")
	}

	return data, func() {
		c.Close(data)
		cancel()
	}, nil
}
