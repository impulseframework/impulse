//go:build !skipAuth

package sessiontest

import (
	"context"

	"github.com/impulseframework/impulse/accesstypes"
)

// DirectoryRoundTrip needs the simulated directory, which only the session library's
// skipAuth build has: under the default build it skips the test, saying so.
func (b *Browser) DirectoryRoundTrip(_ context.Context, registration, _, _ string, _ ...accesstypes.Role) (status int, location string) {
	b.t.Helper()
	b.t.Skipf("the %s registration signs in through a directory, which only the session library's skipAuth build simulates: run this test with -tags skipAuth", registration)

	return 0, ""
}
