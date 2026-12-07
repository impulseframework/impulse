// Package dbtest holds the Spanner emulator an application's served tests run against:
// one container for the test binary, started by the package's TestMain, and a database of
// its own for each test, migrated with the application's schema.
package dbtest

import (
	"context"
	"fmt"
	"log"
	"os"
	"testing"

	"github.com/go-playground/errors/v5"
	initiator "github.com/impulseframework/impulse/db"
)

// container is the emulator Main started for the test binary.
var container *initiator.SpannerContainer //nolint:gochecknoglobals // TestMain hands a test nothing, so the emulator Main starts is where Prepare finds it

// Main runs the package's tests against a Spanner emulator of the version named, started
// before the first test and taken down after the last, and exits with the tests' code: a
// package's TestMain is Main(m, "<version>"), the version the emulator-version check
// reads.
func Main(m *testing.M, emulatorVersion string) {
	ctx := context.Background()

	c, err := initiator.NewSpannerContainer(ctx, emulatorVersion)
	if err != nil {
		log.Fatal(err)
	}
	container = c

	exitCode := m.Run()

	if err := c.Terminate(ctx); err != nil {
		fmt.Println(err)
	}

	if err := c.Close(); err != nil {
		fmt.Println(err)
	}

	os.Exit(exitCode)
}

// Prepare creates a database migrated with the application schema followed by any extra
// fixture sources, dropping it when the test completes, on the emulator Main started.
func Prepare(ctx context.Context, t *testing.T, sourceURL ...string) (*initiator.SpannerDB, error) {
	t.Helper()

	db, err := container.CreateDatabase(ctx, t.Name())
	if err != nil {
		return nil, errors.Wrap(err, "initiator.SpannerContainer.CreateDatabase()")
	}
	t.Cleanup(func() {
		if err := db.DropDatabase(context.Background()); err != nil {
			panic(err)
		}
		if err := db.Close(); err != nil {
			panic(err)
		}
	})

	if err := db.MigrateUp(sourceURL...); err != nil {
		return nil, errors.Wrap(err, "initiator.SpannerDB.MigrateUp()")
	}

	return db, nil
}
