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
// library's skipAuth build tag the directory is simulated: the login route sends the
// browser straight to the callback, and the callback takes the username and the person's
// groups from the environment on every login (APP_<REGISTRATION>_USERNAME and _ROLES for
// the registration, else APP_USERNAME and APP_ROLES), which the library's round trip sets
// (sessiontest.Browser.DirectoryRoundTrip), so one test process signs in as many people as
// it likes, one at a time.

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
// browser. The console's Google registration reads its own setting, APP_GOOGLE_USERNAME,
// so the portal's client is untouched; it names no groups, since the crew's roles are the
// application's on every method.
//
// Demonstrates: auth.multi-method.
func (b *browser) loginConsoleGoogle(ctx context.Context, user string) (status int, location string) {
	b.t.Helper()

	return b.DirectoryRoundTrip(ctx, crew.GoogleRegistration, user, consolePage)
}
