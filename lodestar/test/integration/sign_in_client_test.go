package integration

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/impulseframework/impulse/lodestar/pkg/auth/crew"
	"github.com/impulseframework/impulse/lodestar/pkg/auth/members"
)

// TestGoogleMethodsNeedAClient holds the crew's two Google sign-ins to their two states.
// With no client ID for the crew's directory, as in an environment whose deployment gives
// it none, neither registration is made: the console's methods route lists the password
// method and the persona sign-in every served stack registers, and the router mounts
// none of the Google routes, since the handlers are nil and the generated router mounts
// and offers a method only where they are not. With a client ID both are offered after
// the password, in the order the generator program declares them, and their logins are
// mounted: under the skipAuth build the directory is simulated, and each login given a
// person in its address, as the development sign-in page's form sends one, returns the
// browser straight to its own registration's callback. The members' directory is their
// one sign-in: with no client ID for it the stack still starts, and the portal's methods
// route offers nothing.
func TestGoogleMethodsNeedAClient(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	t.Run("no client ID: neither Google sign-in is offered or mounted", func(t *testing.T) {
		t.Parallel()

		s := newServedWith(ctx, t, servedOptions{crewNoClient: true})
		b := newBrowser(t, s, consoleAPI)
		status, body := b.Do(ctx, http.MethodGet, consoleAPI+"/user/methods", nil)
		if status != http.StatusOK {
			t.Fatalf("GET /user/methods: status %d: %s", status, body)
		}
		var methods loginMethods
		if err := json.Unmarshal(body, &methods); err != nil {
			t.Fatal(err)
		}
		if got, want := methodNames(&methods), "password,"+crew.PersonaRegistration; got != want {
			t.Errorf("the methods route offers %s with no client ID, want %s: %s", got, want, body)
		}
		for _, registration := range []string{crew.GoogleRegistration, crew.SignUpRegistration} {
			for _, route := range []string{"login", "callback"} {
				path := consoleAPI + "/user/" + registration + "/" + route
				// The first answer, not followed: a mounted login redirects, and its round
				// trip can end on a page that is not found.
				if status, _ := b.Redirect(ctx, path); status != http.StatusNotFound {
					t.Errorf("GET %s with no client ID: status %d, want 404 (the route is not mounted)", path, status)
				}
			}
		}
	})

	t.Run("the members' one sign-in with no client ID: the portal starts and offers nothing", func(t *testing.T) {
		t.Parallel()

		s := newServedWith(ctx, t, servedOptions{membersNoClient: true})
		b := newBrowser(t, s, portalAPI)
		status, body := b.Do(ctx, http.MethodGet, portalAPI+"/user/methods", nil)
		if status != http.StatusOK {
			t.Fatalf("GET %s/user/methods: status %d: %s", portalAPI, status, body)
		}
		var methods loginMethods
		if err := json.Unmarshal(body, &methods); err != nil {
			t.Fatal(err)
		}
		if methods.Methods == nil || len(methods.Methods) != 0 {
			t.Errorf("the portal's methods route answers %s with no client ID, want an empty list", body)
		}
		for _, route := range []string{"login", "callback"} {
			path := portalAPI + "/user/" + members.DirectoryRegistration + "/" + route
			if status, _ := b.Redirect(ctx, path); status != http.StatusNotFound {
				t.Errorf("GET %s with no client ID: status %d, want 404 (the route is not mounted)", path, status)
			}
		}
	})

	t.Run("a client ID: both are offered after the password, in the order declared, and mounted", func(t *testing.T) {
		t.Parallel()

		s := newServed(ctx, t)
		b := newBrowser(t, s, consoleAPI)
		status, body := b.Do(ctx, http.MethodGet, consoleAPI+"/user/methods", nil)
		if status != http.StatusOK {
			t.Fatalf("GET /user/methods: status %d: %s", status, body)
		}
		var methods loginMethods
		if err := json.Unmarshal(body, &methods); err != nil {
			t.Fatal(err)
		}
		if got, want := methodNames(&methods), "password,"+crew.GoogleRegistration+","+crew.SignUpRegistration+","+crew.PersonaRegistration; got != want {
			t.Errorf("the methods route offers %s, want %s: %s", got, want, body)
		}
		for _, registration := range []string{crew.GoogleRegistration, crew.SignUpRegistration} {
			// A login whose address names nobody answers the development sign-in page;
			// one that names a person goes on to the callback.
			status, location := b.Redirect(ctx, consoleAPI+"/user/"+registration+"/login?as=pioneer")
			if status != http.StatusFound && status != http.StatusSeeOther && status != http.StatusTemporaryRedirect {
				t.Errorf("GET /user/%s/login: status %d, want a redirect (the route is mounted where the directory has a client)", registration, status)

				continue
			}
			if !strings.HasSuffix(location, consoleAPI+"/user/"+registration+"/callback") {
				t.Errorf("the simulated directory returns the browser from %s's login to %s, want its own callback", registration, location)
			}
		}
	})
}

// methodNames is the names of the methods a methods route offers, in its order, joined by
// commas.
func methodNames(methods *loginMethods) string {
	names := make([]string, 0, len(methods.Methods))
	for _, m := range methods.Methods {
		names = append(names, m.Name)
	}

	return strings.Join(names, ",")
}
