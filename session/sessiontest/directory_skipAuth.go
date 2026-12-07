//go:build skipAuth

package sessiontest

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"

	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/session/internal/simulated"
)

// simulatedDirectory lets one round trip at a time set who the simulated directory signs
// in: the variables it reads are the process's.
var simulatedDirectory sync.Mutex //nolint:gochecknoglobals // the simulated directory reads the process's environment, which every browser of the test binary shares

// DirectoryRoundTrip sends the browser through a registration of the outlet's auth as
// user: the login route, then the callback the simulated directory sends the browser
// straight to, whose status and destination it answers. It sets the registration's own
// username variable to user and its own roles variable to roles (empty where none is
// given, so the shared APP_ROLES never stands in), holding the package's one lock of the
// simulated directory while it does.
func (b *Browser) DirectoryRoundTrip(ctx context.Context, registration, user, returnURL string, roles ...accesstypes.Role) (status int, location string) {
	b.t.Helper()

	simulatedDirectory.Lock()
	defer simulatedDirectory.Unlock()
	names := make([]string, len(roles))
	for i, role := range roles {
		names[i] = string(role)
	}
	if err := os.Setenv(simulated.UsernameVariable(registration), user); err != nil {
		b.t.Fatal(err)
	}
	if err := os.Setenv(simulated.RolesVariable(registration), strings.Join(names, ",")); err != nil {
		b.t.Fatal(err)
	}

	status, location = b.Redirect(ctx, b.outlet.API+"/user/"+registration+"/login?returnUrl="+url.QueryEscape(returnURL))
	if status != http.StatusFound {
		b.t.Fatalf("GET %s/user/%s/login: status %d, want %d to the directory", b.outlet.API, registration, status, http.StatusFound)
	}

	return b.Redirect(ctx, location)
}
