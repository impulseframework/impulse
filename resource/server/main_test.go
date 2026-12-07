package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/impulseframework/impulse/resource/maintenance"
)

// TestRun holds the start order of a served application: where the deployment asks for
// the maintenance page, the page is served and open is never called; an error of open is
// the run's, and nothing is served; and an application opened is served until the context
// ends, then closed. The cases set the process's environment, so they run one at a time.
func TestRun(t *testing.T) {
	t.Run("the maintenance page opens nothing", func(t *testing.T) {
		addr := freeAddr(t)
		_, port, err := net.SplitHostPort(addr)
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv(maintenance.Variable, "1")
		t.Setenv("PORT", port)
		ctx, cancel := context.WithCancel(t.Context())
		opened := false
		done := make(chan error, 1)
		go func() {
			done <- Run(ctx, nil, func(context.Context) (*Application, error) {
				opened = true

				return nil, errors.New("opened")
			})
		}()
		if !listening("127.0.0.1:" + port) {
			t.Fatalf("the maintenance page is not served on port %s", port)
		}
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run() error = %v", err)
		}
		if opened {
			t.Error("Run() opened the application, and the deployment asked for the maintenance page")
		}
	})

	t.Run("an error of open is the run's", func(t *testing.T) {
		t.Setenv(maintenance.Variable, "")
		refused := errors.New("no configuration")
		if err := Run(t.Context(), nil, func(context.Context) (*Application, error) {
			return nil, refused
		}); !errors.Is(err, refused) {
			t.Errorf("Run() error = %v, want open's", err)
		}
	})

	t.Run("an opened application is served until the context ends, then closed", func(t *testing.T) {
		t.Setenv(maintenance.Variable, "")
		addr := freeAddr(t)
		ctx, cancel := context.WithCancel(t.Context())
		closed := make(chan struct{})
		done := make(chan error, 1)
		go func() {
			done <- Run(ctx, nil, func(context.Context) (*Application, error) {
				return &Application{
					Addr:    addr,
					Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }),
					Close:   func() { close(closed) },
				}, nil
			})
		}()
		if !listening(addr) {
			t.Fatalf("nothing listens on %s after five seconds", addr)
		}
		select {
		case <-closed:
			t.Fatal("the application was closed while it was served")
		default:
		}
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run() error = %v", err)
		}
		select {
		case <-closed:
		case <-time.After(5 * time.Second):
			t.Error("the application was not closed once the context ended")
		}
	})
}
