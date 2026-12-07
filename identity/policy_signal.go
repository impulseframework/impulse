package identity

import (
	"context"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/resource"
)

// PolicySignals is what the policy signal asks of the application's live service: the
// signaler and the subscriber over the kinds the resource package declares. The live
// service carries both, as its in-memory fake does.
type PolicySignals interface {
	resource.Signaler
	resource.SignalSubscriber
}

// PolicySignal is a permission engine's change signal over the application's live
// service (access.WithChangeSignal): access.ChangeSignalFunc over the service's Signal and
// Subscribe on the policy kind (resource.KindPolicy). The engine that wrote a role, a
// grant or a membership announces the kind after the write (a failed announce is the
// engine's to log; the write stands, and the heartbeat carries the change within a
// minute), and every engine on every instance watching the kind rereads its policy on
// the signal, so a membership written on one instance is served by the others at their
// next request. Watching subscribes to the kind, runs onChange on every signal of it
// until the watch's context ends, and ends the subscription on return. Every auth of an
// application takes it over the one live service, so every permission engine rides the
// one listener on the one document the feature flags ride.
func PolicySignal(signals PolicySignals) access.ChangeSignal {
	return access.ChangeSignalFunc(
		func(ctx context.Context) error {
			if err := signals.Signal(ctx, resource.KindPolicy); err != nil {
				return errors.Wrap(err, "resource.Signaler.Signal()")
			}

			return nil
		},
		func(ctx context.Context, onChange func()) error {
			stop, err := signals.Subscribe(resource.KindPolicy, onChange)
			if err != nil {
				return errors.Wrap(err, "resource.SignalSubscriber.Subscribe()")
			}
			defer stop()
			<-ctx.Done()

			return nil
		},
	)
}
