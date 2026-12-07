package main

import (
	"context"
	"os"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/deployment"
	"github.com/impulseframework/impulse/lodestar/pkg/config"
)

// emptyFileStores removes every object from the file stores that are directories
// (file://), so the seeded database starts with no file that no row holds: the bootstrap
// runs before any row exists, or after the data was emptied, and an object left behind
// would otherwise sit in the development directories until the orphaned-file cleanup's
// window passed. A bucket store is left alone: the bootstrap targets development, and a
// bucket's objects are the cleanup's to judge (deployment.EmptyFileStores).
func emptyFileStores(ctx context.Context) error {
	settings, err := config.LoadFileStoreSettings(ctx)
	if err != nil {
		return errors.Wrap(err, "config.LoadFileStoreSettings()")
	}
	if err := deployment.EmptyFileStores(ctx, os.Stdout, settings.Default, settings.Documents); err != nil {
		return errors.Wrap(err, "deployment.EmptyFileStores()")
	}

	return nil
}
