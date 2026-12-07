package authpkg

import (
	"regexp"
	"slices"
	"strings"

	"github.com/go-playground/errors/v5"

	"github.com/impulseframework/impulse/access/spannerstore"
	"github.com/impulseframework/impulse/session/sessionstorage"
)

// Migration is one migration of an auth's tables: its stem after the sequence number, and
// its up and down DDL.
type Migration struct {
	Stem string
	Up   string
	Down string
}

// createdRE reads the object a statement of the permission store's DDL creates: a table
// or an index, by its name.
var createdRE = regexp.MustCompile(`^CREATE (?:UNIQUE |NULL_FILTERED )*(TABLE|INDEX) (\w+)`)

// Migrations renders an auth's tables under its prefix, for Spanner, in the order they
// apply: the permission store's tables as the store declares them (spannerstore's
// DDL), then the Auth session tables as the session library declares them
// (sessionstorage.SpannerMigrations).
func Migrations(prefix, who string, usernameIsEmail bool) ([]Migration, error) {
	store, err := spannerstore.New(nil, spannerstore.WithPrefix(prefix))
	if err != nil {
		return nil, errors.Wrap(err, "spannerstore.New()")
	}
	statements := store.DDL()
	ups := make([]string, 0, len(statements))
	downs := make([]string, 0, len(statements))
	for _, statement := range statements {
		ups = append(ups, statement+";")
		if m := createdRE.FindStringSubmatch(statement); m != nil {
			downs = append(downs, "DROP "+m[1]+" "+m[2]+";")
		}
	}
	slices.Reverse(downs)
	migrations := []Migration{{
		Stem: prefix + "Access",
		Up:   strings.Join(ups, "\n\n") + "\n",
		Down: strings.Join(downs, "\n\n") + "\n",
	}}
	for _, m := range sessionstorage.SpannerMigrations(prefix, who, usernameIsEmail) {
		migrations = append(migrations, Migration{Stem: m.Stem, Up: m.Up, Down: m.Down})
	}

	return migrations, nil
}
