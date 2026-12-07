package server

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"

	"github.com/go-playground/errors/v5"

	"github.com/impulseframework/impulse/resource/maintenance"
)

// Application is a served application, opened.
type Application struct {
	// Addr is the address to listen on and Handler the application's router.
	Addr    string
	Handler http.Handler
	// Close releases what opening took; nil closes nothing.
	Close func()
}

// Run serves an application. Where the deployment asks for the maintenance page
// (maintenance.Requested) it serves the page with brands and opens nothing; otherwise it
// calls open, serves the Application until ctx ends or an interrupt arrives, and closes it.
//
// A maintenance revision serves the maintenance page in place of the application: no
// database, no sessions, no secrets are opened. The deploy pipeline starts one before a
// release that replaces or interrupts the database. An error of open is returned as it
// is, and nothing is served.
func Run(ctx context.Context, brands maintenance.Brands, open func(ctx context.Context) (*Application, error)) error {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()

	if maintenance.Requested() {
		if err := maintenance.Serve(ctx, brands); err != nil {
			return errors.Wrap(err, "maintenance.Serve()")
		}

		return nil
	}
	application, err := open(ctx)
	if err != nil {
		return err
	}
	if application.Close != nil {
		defer application.Close()
	}
	if err := New(application.Addr).Start(ctx, application.Handler); err != nil {
		return errors.Wrap(err, "server exited unexpectedly")
	}

	return nil
}

// Main is Run for a program's main: it logs a failure and exits.
func Main(brands maintenance.Brands, open func(ctx context.Context) (*Application, error)) {
	if err := Run(context.Background(), brands, open); err != nil {
		log.Fatal(err)
	}
}
