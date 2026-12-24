//go:build skipAuth

package sessiontest

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/impulseframework/impulse/accesstypes"
)

// DirectoryRoundTrip sends the browser through a registration of the outlet's auth as
// user: the login route, with the person and the roles in its address as the development
// sign-in page's form sends them (as=user, roles= the roles joined with commas, none
// where no role is given), then the callback the simulated directory sends the browser
// straight to, whose status and destination it answers. On a registration whose
// directory gives the roles the person holds the roles named, and with none named the
// callback refuses them as a person with no roles; on one whose roles the application
// gives the roles are ignored. Nothing is set in the process's environment, so round
// trips may run side by side.
func (b *Browser) DirectoryRoundTrip(ctx context.Context, registration, user, returnURL string, roles ...accesstypes.Role) (status int, location string) {
	b.t.Helper()

	query := url.Values{"as": {user}, "returnUrl": {returnURL}}
	if len(roles) > 0 {
		names := make([]string, len(roles))
		for i, role := range roles {
			names[i] = string(role)
		}
		query.Set("roles", strings.Join(names, ","))
	}
	status, location = b.Redirect(ctx, b.outlet.API+"/user/"+registration+"/login?"+query.Encode())
	if status != http.StatusFound {
		b.t.Fatalf("GET %s/user/%s/login: status %d, want %d to the directory", b.outlet.API, registration, status, http.StatusFound)
	}

	return b.Redirect(ctx, location)
}
