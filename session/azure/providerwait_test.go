package azure

import (
	"testing"

	"github.com/impulseframework/impulse/session/internal/oidctest"
	"github.com/impulseframework/impulse/session/internal/providerwait"
)

// TestFakeEntra_raisesTheProvidersWait proves that a sign-in against the fake that serves a
// provider per tenant waits a minute for it: this package's tests start no other fake, so
// the limit in force once one has started is the one it raised.
func TestFakeEntra_raisesTheProvidersWait(t *testing.T) {
	t.Parallel()

	oidctest.NewFakeEntra(t, "lanterns")
	if got := providerwait.Limit(); got != oidctest.ProviderWait {
		t.Errorf("providerwait.Limit() after NewFakeEntra() = %v, want %v", got, oidctest.ProviderWait)
	}
}
