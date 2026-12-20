// Package deploy holds the database steps a deployment runs and the development
// bootstrap reuses: applying the schema migrations and checking each auth's policy store
// against the release's role file; and the bootstrap's own data steps, seeding the demo
// world and emptying a database for the next seed.
//
// The steps themselves are the framework's (the deployment package); this package says
// what they run over, beside the bootstrap's own data steps.
//
// The roles themselves are not a deploy step. Each auth's default roles travel with the
// release as a file embedded in its package (crew.Roles, members.Roles), which the
// permission engine validates when the auth opens; the store holds custom roles and
// memberships only, so there is nothing to copy into it per deploy or per tenant, and a
// rollback carries its own file.
//
// Demonstrates: impulse.bootstrapped, auth.two-populations.
package deploy

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"cloud.google.com/go/spanner"
	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/deployment"
	"github.com/impulseframework/impulse/lodestar/pkg/auth/crew"
	"github.com/impulseframework/impulse/lodestar/pkg/auth/members"
	"github.com/impulseframework/impulse/lodestar/pkg/config"
	"github.com/impulseframework/impulse/lodestar/pkg/resources"
	database "github.com/impulseframework/impulse/resource/database/spanner"
)

// Command is the application's migrate command: how its data level opens, its auths,
// its feature flags and the resources that hold a secret.
func Command() *deployment.Command[*config.DataConfiguration] {
	return &deployment.Command[*config.DataConfiguration]{
		Database: func(ctx context.Context) (database.Settings, error) {
			settings, err := config.LoadDatabaseSettings(ctx)
			if err != nil {
				return database.Settings{}, errors.Wrap(err, "config.LoadDatabaseSettings()")
			}

			return settings.Settings, nil
		},
		// Build each level the migrate command needs by calling its constructor in Open itself; bedrock does not look inside the functions you call.
		Open:     config.NewDataConfiguration,
		Close:    (*config.DataConfiguration).Close,
		Resource: (*config.DataConfiguration).ResourceClient,
		Auths: []deployment.Auth[*config.DataConfiguration]{
			{
				Name: crew.Name,
				Engine: func(data *config.DataConfiguration) *access.Client {
					return data.Crew().Access()
				},
			},
			{
				Name: members.Name,
				Engine: func(data *config.DataConfiguration) *access.Client {
					return data.Members().Access()
				},
			},
		},
		Features:      resources.Features(),
		SecretHolders: resources.SecretHolders(),
		// The persona cast, in the environments that take the seed: the cast's logins exist
		// for the persona sign-in to link to, seated in their roles; a login seeded already is
		// given the roles its entry names that it does not hold, each said on the command's
		// output, and keeps what it holds.
		//
		// Demonstrates: auth.persona.
		Seeded: func(ctx context.Context, data *config.DataConfiguration, out io.Writer) error {
			if _, err := data.Crew().SeedCast(ctx, out); err != nil {
				return errors.Wrap(err, "crew.Auth.SeedCast()")
			}

			return nil
		},
	}
}

// schemaMigrationsTable is where db-initiator's migrator records the schema versions it
// applied (its default name). A data reset leaves it alone: the schema stays current.
const schemaMigrationsTable = "SchemaMigrations"

// insertInto finds the tables a migration script writes rows into.
var insertInto = regexp.MustCompile("(?i)\\bINSERT\\s+INTO\\s+`?([A-Za-z_][A-Za-z0-9_]*)`?")

// ResetDevelopmentData empties every table the schema migrations do not populate, so
// the bootstrap can seed the world again on a database whose schema is current: the demo
// world, the logins and their sessions, both auths' roles and grants, the change events,
// and the data-migration bookkeeping, so the seed applies afresh. The rows the schema
// migrations themselves insert (the enumeration tables) stay, and so does the
// schema-migration bookkeeping. Tables empty one commit at a time, children first: Spanner
// refuses to empty a parent while an interleaved child under ON DELETE NO ACTION still
// holds rows, whether or not the child's delete is in the same commit. No DDL runs, which
// on a real instance is the point: schema changes there are slow and rate-limited, a data
// reset is neither.
//
// Demonstrates: bootstrap.reset.
func ResetDevelopmentData(ctx context.Context, client *spanner.Client, migrationsSource string) error {
	owned, err := schemaOwnedTables(migrationsSource)
	if err != nil {
		return err
	}

	tables, err := deleteOrder(ctx, client)
	if err != nil {
		return err
	}

	for _, table := range tables {
		if table == schemaMigrationsTable || owned[table] {
			continue
		}
		// SQL rather than a delete-all mutation: on a real instance the mutation never
		// returned for CrewSessions holding rows, while this statement took 200ms
		// (Enterprise edition, measured 2026-11-02; the emulator answers both).
		if _, err := client.ReadWriteTransaction(ctx, func(ctx context.Context, tx *spanner.ReadWriteTransaction) error {
			if _, err := tx.Update(ctx, spanner.Statement{SQL: "DELETE FROM `" + table + "` WHERE TRUE"}); err != nil {
				return errors.Wrap(err, "spanner.ReadWriteTransaction.Update()")
			}

			return nil
		}); err != nil {
			return errors.Wrapf(err, "spanner.Client.ReadWriteTransaction(): emptying %s", table)
		}
	}

	return nil
}

// schemaOwnedTables reads the schema migrations at a file:// source and returns the
// tables their up scripts insert rows into: schema-owned data, which a reset keeps. A
// source that cannot be read is an error, never an empty set, because an empty set would
// let the reset empty those tables too.
func schemaOwnedTables(migrationsSource string) (map[string]bool, error) {
	dir, ok := strings.CutPrefix(migrationsSource, "file://")
	if !ok {
		return nil, errors.Newf("schema migrations source %q is not a file:// URL", migrationsSource)
	}

	files, err := filepath.Glob(filepath.Join(dir, "*.up.sql"))
	if err != nil {
		return nil, errors.Wrapf(err, "filepath.Glob(%q)", dir)
	}
	if len(files) == 0 {
		return nil, errors.Newf("no *.up.sql schema migrations under %q", dir)
	}

	owned := map[string]bool{}
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			return nil, errors.Wrapf(err, "os.ReadFile(%q)", file)
		}
		for _, match := range insertInto.FindAllStringSubmatch(string(raw), -1) {
			owned[match[1]] = true
		}
	}

	return owned, nil
}

// deleteOrder lists the database's tables in an order where every table can be emptied
// in a commit of its own: interleaved children before their parents, and referencing
// tables before the tables their foreign keys point at. Both relations come from the
// information schema, so a new table needs no registration here.
func deleteOrder(ctx context.Context, client *spanner.Client) ([]string, error) {
	parents, err := tableParents(ctx, client)
	if err != nil {
		return nil, err
	}
	references, err := foreignKeyReferences(ctx, client)
	if err != nil {
		return nil, err
	}

	// An edge runs from the table that must empty first to the one that follows.
	indegree := make(map[string]int, len(parents))
	for table := range parents {
		indegree[table] = 0
	}
	followers := map[string][]string{}
	edge := func(first, then string) {
		if first == then {
			return
		}
		if _, ok := indegree[first]; !ok {
			return
		}
		if _, ok := indegree[then]; !ok {
			return
		}
		followers[first] = append(followers[first], then)
		indegree[then]++
	}
	for child, parent := range parents {
		if parent != "" {
			edge(child, parent)
		}
	}
	for _, r := range references {
		edge(r.referencing, r.referenced)
	}

	var ready []string
	for table, n := range indegree {
		if n == 0 {
			ready = append(ready, table)
		}
	}
	sort.Strings(ready)

	order := make([]string, 0, len(indegree))
	for len(ready) > 0 {
		table := ready[0]
		ready = ready[1:]
		order = append(order, table)
		for _, next := range followers[table] {
			indegree[next]--
			if indegree[next] == 0 {
				at, _ := slices.BinarySearch(ready, next)
				ready = slices.Insert(ready, at, next)
			}
		}
	}
	if len(order) != len(indegree) {
		return nil, errors.New("the tables' interleaving and foreign keys form a cycle; no delete order empties them one by one")
	}

	return order, nil
}

// tableParents maps every table to the table it is interleaved in, "" for a root.
func tableParents(ctx context.Context, client *spanner.Client) (map[string]string, error) {
	stmt := spanner.Statement{SQL: `SELECT TABLE_NAME, PARENT_TABLE_NAME FROM INFORMATION_SCHEMA.TABLES
		WHERE TABLE_CATALOG = '' AND TABLE_SCHEMA = '' AND TABLE_TYPE = 'BASE TABLE'`}

	parents := map[string]string{}
	if err := client.Single().Query(ctx, stmt).Do(func(row *spanner.Row) error {
		var name string
		var parent spanner.NullString
		if err := row.Columns(&name, &parent); err != nil {
			return errors.Wrap(err, "spanner.Row.Columns()")
		}
		parents[name] = parent.StringVal

		return nil
	}); err != nil {
		return nil, errors.Wrap(err, "spanner.RowIterator.Do(): INFORMATION_SCHEMA.TABLES")
	}

	return parents, nil
}

// foreignKeyReference is one foreign key: the table holding it and the table it points at.
type foreignKeyReference struct {
	referencing string
	referenced  string
}

// foreignKeyReferences lists every foreign key as a pair of tables.
func foreignKeyReferences(ctx context.Context, client *spanner.Client) ([]foreignKeyReference, error) {
	stmt := spanner.Statement{SQL: `SELECT tc.TABLE_NAME, uc.TABLE_NAME
		FROM INFORMATION_SCHEMA.REFERENTIAL_CONSTRAINTS rc
		JOIN INFORMATION_SCHEMA.TABLE_CONSTRAINTS tc
		  ON tc.CONSTRAINT_NAME = rc.CONSTRAINT_NAME AND tc.CONSTRAINT_SCHEMA = rc.CONSTRAINT_SCHEMA
		JOIN INFORMATION_SCHEMA.TABLE_CONSTRAINTS uc
		  ON uc.CONSTRAINT_NAME = rc.UNIQUE_CONSTRAINT_NAME AND uc.CONSTRAINT_SCHEMA = rc.UNIQUE_CONSTRAINT_SCHEMA
		WHERE rc.CONSTRAINT_CATALOG = '' AND rc.CONSTRAINT_SCHEMA = ''`}

	var references []foreignKeyReference
	if err := client.Single().Query(ctx, stmt).Do(func(row *spanner.Row) error {
		var r foreignKeyReference
		if err := row.Columns(&r.referencing, &r.referenced); err != nil {
			return errors.Wrap(err, "spanner.Row.Columns()")
		}
		references = append(references, r)

		return nil
	}); err != nil {
		return nil, errors.Wrap(err, "spanner.RowIterator.Do(): INFORMATION_SCHEMA.REFERENTIAL_CONSTRAINTS")
	}

	return references, nil
}
