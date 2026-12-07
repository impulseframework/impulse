// Package deployment is an application's migrate command and the database steps a
// deployment runs and the development bootstrap reuses: applying the schema migrations,
// checking the release's role policy against what each permission engine's store holds,
// inviting each auth's first administrator while nobody of the auth holds the Super
// Administrator role, by an invitation mailed to the address the placement names, and
// bringing the feature flags to the release's declarations. The application's part is
// the Command literal in its deploy package (pkg/deploy): how it reads its database's
// settings, opens and closes its data level, and which auths, feature flags and secret
// holders it has; its migrate command (cmd/deployment/migrate) runs Main over it. The
// command reads the core and data configuration levels and nothing above them.
//
// A run that opens the data level, which every run but -version and a force does, gives
// the database one minute to answer. A database that has not answered by then stops the
// run with one sentence that names the database and its instance, and a non-zero exit:
// the command does not wait on a database that is not there.
//
// Three flags make it the instrument for the states the migration runner refuses to
// guess at. -version prints what each migrations table (schema, data) says about the
// database and exits; -force <n> and -force-data <n> set a table to a version, clean
// (-1 for no version), print the row before and after, and exit. None of them applies a
// migration, so a force refuses -seed and -version. The pipeline passes them from the
// operations workflow (bedrock deploy migrate); they work anywhere the job runs.
//
// -retire-secret <variable> retires one version of the application secret, named by the
// variable the version is handed over in (APP_SECRET_KEY_1): every stored secret field
// that names the version is opened and written again under the current version, and a
// final read confirms none is left. It exits 0 only then, so the deployment disables the
// version only when no stored value needs it; it prints how many values of each field it
// wrote and never a value, refuses the current version, and is safe to run again. Its
// environment is the migration's with one variable for each enabled version, the one
// being retired among them. It applies no migration and goes with no other flag.
//
// -reinvite-administrator <auth> sends the first administrator's invitation again, for
// mail that was lost: it withdraws the standing invitation of the named auth, so the
// earlier link no longer opens, and mails a fresh one to the address the placement
// names. It refuses once somebody holds the Super Administrator role in the auth, since
// somebody is then there to invite the others, and while the environment has no mailbox
// to send as. Its environment is the migration's. It applies no migration and goes with
// no other flag. An application none of whose auths invites a first administrator has
// no such flag.
//
// The command writes what it did about an invitation, the address and when it runs out,
// and never the invitation's link: whoever opens the link becomes the administrator, so
// it is in the mailed message alone.
package deployment

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/access"
	initiator "github.com/impulseframework/impulse/db"
	"github.com/impulseframework/impulse/resource"
	database "github.com/impulseframework/impulse/resource/database/spanner"
)

// MigrationsSource is where the schema migrations live, relative to the module root.
const MigrationsSource = "file://schema/migrations"

// DevSeedSource is the development data (the tenants a developer signs in to), relative
// to the module root: applied by cmd/bootstrap in development and by the migrate
// command with -seed in test environments (the pipeline passes it there and never in
// production), as data migrations tracked apart from the schema, so a seeded database
// takes nothing twice and a new seed file reaches it.
const DevSeedSource = "file://schema/devseed"

// MigrateSchema connects to the existing database and applies every pending schema
// migration. Creating the database is not its business: a deployment's database exists
// before its first migration runs, and cmd/bootstrap creates the emulator's.
func MigrateSchema(ctx context.Context, settings database.Settings) error {
	migrator, err := initiator.NewSpannerMigrator(ctx, settings.ProjectID, settings.InstanceID, settings.DatabaseName)
	if err != nil {
		return errors.Wrapf(err, "initiator.NewSpannerMigrator(): %s", settings.DatabasePath())
	}
	defer migrator.Close()

	// A database already at the latest migration is not a failure: the migrator has
	// nothing to apply and returns nil.
	if err := migrator.MigrateUpSchema(ctx, MigrationsSource); err != nil {
		return errors.Wrap(err, "initiator.SpannerMigrator.MigrateUpSchema()")
	}

	return nil
}

// SeedDevelopmentData applies the development seed to the database as data migrations.
// An application without a seed directory, or with an empty one, has nothing to apply.
func SeedDevelopmentData(ctx context.Context, settings database.Settings) error {
	files, err := filepath.Glob(filepath.Join(strings.TrimPrefix(DevSeedSource, "file://"), "*.up.sql"))
	if err != nil {
		return errors.Wrap(err, "filepath.Glob()")
	}
	if len(files) == 0 {
		return nil
	}
	migrator, err := initiator.NewSpannerMigrator(ctx, settings.ProjectID, settings.InstanceID, settings.DatabaseName)
	if err != nil {
		return errors.Wrapf(err, "initiator.NewSpannerMigrator(): %s", settings.DatabasePath())
	}
	defer migrator.Close()

	if err := migrator.MigrateUpData(ctx, DevSeedSource); err != nil {
		return errors.Wrap(err, "initiator.SpannerMigrator.MigrateUpData()")
	}

	return nil
}

// Table names one of the two migrations tables the migrate command reports and forces:
// the schema migrations' and the data migrations'.
type Table string

// The two tables, as the command's flags and output name them.
const (
	SchemaTable Table = "schema"
	DataTable   Table = "data"
)

// Versions reads what the schema and data migrations tables say about the database: no
// version, clean at a version, or dirty at one with the progress the runner recorded.
// Nothing is applied.
func Versions(ctx context.Context, settings database.Settings) (schema, data initiator.Version, err error) {
	migrator, err := initiator.NewSpannerMigrator(ctx, settings.ProjectID, settings.InstanceID, settings.DatabaseName)
	if err != nil {
		return initiator.Version{}, initiator.Version{}, errors.Wrapf(err, "initiator.NewSpannerMigrator(): %s", settings.DatabasePath())
	}
	defer migrator.Close()

	schema, err = migrator.SchemaVersion(ctx)
	if err != nil {
		return initiator.Version{}, initiator.Version{}, errors.Wrap(err, "initiator.SpannerMigrator.SchemaVersion()")
	}
	data, err = migrator.DataVersion(ctx)
	if err != nil {
		return initiator.Version{}, initiator.Version{}, errors.Wrap(err, "initiator.SpannerMigrator.DataVersion()")
	}

	return schema, data, nil
}

// Force sets one migrations table to a version, clean, with no progress recorded; -1
// leaves the table with no version. It is for the states the runner refuses to guess at
// (a database the old library left dirty with no progress recorded, an in-flight
// operation Spanner no longer has, a file changed in its applied part): a person reads
// the database's state, decides what it really holds, and forces that version, and the
// next run continues from it.
func Force(ctx context.Context, settings database.Settings, table Table, version int) error {
	migrator, err := initiator.NewSpannerMigrator(ctx, settings.ProjectID, settings.InstanceID, settings.DatabaseName)
	if err != nil {
		return errors.Wrapf(err, "initiator.NewSpannerMigrator(): %s", settings.DatabasePath())
	}
	defer migrator.Close()

	switch table {
	case SchemaTable:
		if err := migrator.ForceSchema(ctx, version); err != nil {
			return errors.Wrap(err, "initiator.SpannerMigrator.ForceSchema()")
		}
	case DataTable:
		if err := migrator.ForceData(ctx, version); err != nil {
			return errors.Wrap(err, "initiator.SpannerMigrator.ForceData()")
		}
	default:
		return errors.Newf("table %q is neither %s nor %s", table, SchemaTable, DataTable)
	}

	return nil
}

// CheckRoles reports what the deploy should hear about the named auth's role policy
// before the release takes traffic: the warnings its role file raises, and what its
// store holds that this release cannot use as written (a grant it skips, a custom role a
// default role of the same name shadows, memberships naming a role nothing defines). Each
// is printed on its own "Warning:" line. Nothing is written: the default roles travel with
// the release, which validated them when it opened the engine, so there is nothing to
// reconcile; a store that cannot be read is the error.
func CheckRoles(ctx context.Context, client *access.Client, name string) error {
	warnings, err := client.CheckPolicy(ctx)
	if err != nil {
		return errors.Wrapf(err, "access.Client.CheckPolicy(): the %s auth", name)
	}
	for _, w := range warnings {
		fmt.Printf("Warning: %s\n", w)
	}

	return nil
}

// MigrateFeatures brings the FeatureFlags table to the release's declarations
// (declared, the application's generated resources.Features()): a flag declared for the
// first time is inserted off, a known flag keeps its state and takes the release's
// description, and a flag the release no longer declares is deleted. It runs after the
// schema migration, so the table exists, and after the role check, before the release
// takes traffic, so every instance's copy lists the same flags; the development seed's
// rows, applied before it, decide a flag's state in development and the test
// environments.
func MigrateFeatures(ctx context.Context, client resource.Client, declared []resource.FeatureDeclaration) error {
	if err := resource.MigrateFeatures(ctx, client, declared); err != nil {
		return errors.Wrap(err, "resource.MigrateFeatures()")
	}
	fmt.Printf("Migrated the feature flags: %d declared\n", len(declared))

	return nil
}

// RetireSecret retires one version of the application secret, named by the variable the
// version is handed over in (APP_SECRET_KEY_1): every stored secret field that names the
// version (holders, the application's generated resources.SecretHolders()) is opened
// and written again under the current version, and a final read confirms none is left,
// which is what makes the version safe to disable. It prints how many values of each
// field it wrote, never a value. The client holds the secret keys, built from every
// enabled version; the current version is refused, and a second run writes nothing. The
// retirement reads the packages the holders name and no other: a resources package the
// application gains is added to its Command's SecretHolders, and impulse check
// (secret-holders) fails until it is.
func RetireSecret(ctx context.Context, client resource.Client, variable string, out io.Writer, holders ...resource.SecretHolder) error {
	retirement, err := resource.RetireSecretVersion(ctx, client, variable, holders...)
	if err != nil {
		return errors.Wrap(err, "resource.RetireSecretVersion()")
	}
	for _, field := range retirement.Fields {
		fmt.Fprintf(out, "%s.%s: %d value(s) written again under version %d\n", field.Resource, field.Field, field.Rewritten, retirement.Current)
	}
	fmt.Fprintf(out, "Retired %s: no stored value names version %d\n", retirement.Variable, retirement.Version)

	return nil
}
