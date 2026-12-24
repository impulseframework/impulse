//go:build skipAuth

package integration

import (
	"context"

	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/lodestar/pkg/auth/crew"
	"github.com/impulseframework/impulse/lodestar/pkg/auth/members"
)

// simulatedDirectory reports whether this build simulates the directory: it does.
func simulatedDirectory() bool { return true }

// The portal's people sign in through a directory, and so may the crew. Under the session
// library's skipAuth build tag the directory is simulated: a login route whose address
// names the person, and the groups where the directory gives them, sends the browser
// straight to the callback, which signs that person in holding those groups, and the
// library's round trip names them there (sessiontest.Browser.DirectoryRoundTrip), so one
// test process signs in as many people as it likes, one at a time.

// loginPortal signs the browser in as user through the simulated directory, in the named
// role groups, and returns the callback's status and where it sent the browser: the page
// the login named.
//
// Demonstrates: auth.directory-roles, auth.skipauth-directory.
func (b *browser) loginPortal(ctx context.Context, user string, roles ...string) (status int, location string) {
	b.t.Helper()

	groups := make([]accesstypes.Role, len(roles))
	for i, role := range roles {
		groups[i] = accesstypes.Role(role)
	}

	return b.DirectoryRoundTrip(ctx, members.DirectoryRegistration, user, portalPage, groups...)
}

// loginConsoleGoogle signs the browser in on the console as user through the fleet's
// simulated Google directory and returns the callback's status and where it sent the
// browser. The console's Google registration is a registration of its own, so the
// portal's client is untouched; it names no groups, since the crew's roles are the
// application's on every method.
//
// Demonstrates: auth.multi-method.
func (b *browser) loginConsoleGoogle(ctx context.Context, user string) (status int, location string) {
	b.t.Helper()

	return b.DirectoryRoundTrip(ctx, crew.GoogleRegistration, user, consolePage)
}
