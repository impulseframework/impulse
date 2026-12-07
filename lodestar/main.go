// main serves the application: the generated resource API behind browser sessions, the
// console's and the portal's built Angular bundles under /console/ and /portal/, and the
// root alone redirecting to the console.
//
// Demonstrates: impulse.bootstrapped, ci-stub.
package main

import (
	"context"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/lodestar/app"
	"github.com/impulseframework/impulse/lodestar/pkg/brand"
	"github.com/impulseframework/impulse/lodestar/pkg/config"
	"github.com/impulseframework/impulse/lodestar/pkg/router"
	"github.com/impulseframework/impulse/resource/maintenance"
	"github.com/impulseframework/impulse/resource/server"
)

func main() {
	// A maintenance revision serves the maintenance page in place of the application, which
	// server.Main asks for before it calls open: no database, no sessions, no secrets are
	// opened. The deploy pipeline starts one before a release that replaces or interrupts
	// the database.
	server.Main(maintenanceBrands(), open)
}

// open opens the application: the site configuration, the App with its background work,
// and the router over them. A failure after the configuration opened closes it.
func open(ctx context.Context) (*server.Application, error) {
	conf, err := config.NewSiteConfiguration(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "config.NewSiteConfiguration()")
	}

	a := app.New(conf)
	if err := a.Start(ctx); err != nil {
		conf.Close()

		return nil, errors.Wrap(err, "app.Start()")
	}

	return &server.Application{Addr: conf.Addr(), Handler: router.New(a, router.AppHooks(a)), Close: conf.Close}, nil
}

// maintenanceBrands are the brands the maintenance page says whose it is with, by mount
// path: under /portal it carries the name and the logo the portal declares
// (web/portal/brand.json), and everywhere else the console's (web/console/brand.json),
// the root included, since the root leads to the console. impulse brand writes both into
// pkg/brand from the declarations.
//
// Demonstrates: webapp.brand.
func maintenanceBrands() maintenance.Brands {
	return maintenance.Brands{
		"/":        brand.Console(),
		"/console": brand.Console(),
		"/portal":  brand.Portal(),
	}
}
