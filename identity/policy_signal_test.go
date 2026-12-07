package identity

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/impulseframework/impulse/resource"
	"github.com/impulseframework/impulse/resource/live"
)

// TestPolicySignal holds the permission engine's change signal over the live service to
// the policy kind: Announce signals the kind, and Watch runs onChange on a signal of the
// kind and of no other, and returns, ending its subscription, when its context ends.
func TestPolicySignal(t *testing.T) {
	t.Parallel()
	signals := live.NewFake()
	signal := PolicySignal(signals)

	if err := signal.Announce(t.Context()); err != nil {
		t.Fatalf("Announce() error = %v", err)
	}
	if got := signals.Signals(); !slices.Equal(got, []resource.SignalKind{resource.KindPolicy}) {
		t.Errorf("Announce() signaled %v, want the policy kind alone", got)
	}

	ctx, cancel := context.WithCancel(t.Context())
	changed := make(chan struct{}, 2)
	watched := make(chan error, 1)
	go func() {
		watched <- signal.Watch(ctx, func() { changed <- struct{}{} })
	}()
	deadline := time.Now().Add(5 * time.Second)
	for signals.Subscribers(resource.KindPolicy) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("Watch() never subscribed to the policy kind")
		}
		time.Sleep(time.Millisecond)
	}
	if err := signals.Signal(t.Context(), resource.KindFeatures); err != nil {
		t.Fatal(err)
	}
	if err := signals.Signal(t.Context(), resource.KindPolicy); err != nil {
		t.Fatal(err)
	}
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Fatal("Watch() did not run onChange on a signal of the policy kind")
	}
	select {
	case <-changed:
		t.Error("Watch() ran onChange twice, once for a signal of another kind")
	default:
	}

	cancel()
	select {
	case err := <-watched:
		if err != nil {
			t.Errorf("Watch() error = %v, want nil once its context ended", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Watch() did not return once its context ended")
	}
	if n := signals.Subscribers(resource.KindPolicy); n != 0 {
		t.Errorf("the policy kind has %d subscription(s) after Watch() returned, want none", n)
	}
}
