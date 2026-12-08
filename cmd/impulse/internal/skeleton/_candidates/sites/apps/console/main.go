// main serves the console site: its generated resource API behind browser sessions,
// and its built Angular bundle for everything else.
package main

import (
	"context"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/sites/apps/console/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/sites/apps/console/pkg/router"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/sites/pkg/brand"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/sites/pkg/config"
	"github.com/impulseframework/impulse/resource/maintenance"
	"github.com/impulseframework/impulse/resource/server"
)

func main() {
	// A maintenance revision serves the maintenance page in place of the application, which
	// server.Main asks for before it calls open: no database, no sessions, no secrets are
	// opened. The deploy pipeline starts one before a release that replaces or interrupts
	// the database. The page says the name and shows the logo of the brand it is handed,
	// which impulse brand writes into pkg/brand from a browser application's brand.json.
	server.Main(maintenance.Brands{"/": brand.Console()}, open)
}

// open opens the application: the site configuration, the App with its background work,
// and the router over them. A failure after the configuration opened closes it.
func open(ctx context.Context) (*server.Application, error) {
	conf, err := config.NewSiteConfiguration(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "config.NewSiteConfiguration()")
	}

	a := app.New(conf)
	// The App's background work: the feature flags are followed until the server stops,
	// and a copy that could not be read when the App was built stops the start here.
	if err := a.Start(ctx); err != nil {
		conf.Close()

		return nil, errors.Wrap(err, "app.Start()")
	}

	return &server.Application{Addr: conf.Addr(), Handler: router.New(a, router.Hooks{}), Close: conf.Close}, nil
}
