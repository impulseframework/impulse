//go:build !skipAuth

// In a build without the skipAuth tag a login route's address names nobody: as= and
// roles= are not read, no development sign-in page is written and no remembered ticks
// are set, and the route sends the browser to its provider whatever the address holds.
// It is the worst failure the development sign-in could cause, a deployed build that
// signs in whoever an address names, and these cases keep it from happening.

package e2e

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/impulseframework/impulse/session/azure"
	"github.com/impulseframework/impulse/session/internal/oidctest"
)

func TestDevelopmentSignIn_normalBuild(t *testing.T) {
	t.Parallel()

	t.Run(postgresBackend.name, func(t *testing.T) {
		t.Parallel()
		runDevelopmentSignInNormalBuild(t, postgresBackend)
	})
	t.Run(spannerBackend.name, func(t *testing.T) {
		t.Parallel()
		runDevelopmentSignInNormalBuild(t, spannerBackend)
	})
}

func runDevelopmentSignInNormalBuild[Tx any](t *testing.T, be backend[Tx]) {
	tests := []struct {
		name  string
		shape *rulesShape
		route string
		idp   func(a *rulesApp[Tx]) *oidctest.FakeIDP
	}{
		{
			name:  "a registration whose directory gives the roles",
			shape: &rulesShape{tenants: azure.Tenant(azureTenant), entraAccounts: openSignUp, entraRoles: true},
			route: "/entra",
			idp:   entraProvider[Tx],
		},
		{
			name:  "a registration whose roles are the application's",
			shape: oneOrganization(inviteOnly),
			route: "/google",
			idp:   googleProvider[Tx],
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx := t.Context()
			a := newRulesApp(ctx, t, be, tt.shape)
			developmentNormalBuild(ctx, t, a, tt.route, tt.idp(a))
		})
	}
}

// entraProvider is the fake behind the rules application's Microsoft registration.
func entraProvider[Tx any](a *rulesApp[Tx]) *oidctest.FakeIDP {
	return a.entra
}

// googleProvider is the fake behind the rules application's Google registration.
func googleProvider[Tx any](a *rulesApp[Tx]) *oidctest.FakeIDP {
	return a.google
}

// developmentNormalBuild: the login route under prefix answers its redirect to the
// provider for an address that names nobody and for one that names a person and roles,
// and leaves the browser holding only the state cookie the provider's round trip needs.
func developmentNormalBuild[Tx any](ctx context.Context, t *testing.T, a *rulesApp[Tx], prefix string, provider *oidctest.FakeIDP) {
	b := a.browser(t)
	b.prime(ctx)
	before := b.cookieNames(prefix + "/login")
	for _, query := range []string{"returnUrl=%2Fhome", "as=dana%40lakeside.edu&roles=Dispatcher&returnUrl=%2Fhome"} {
		to := b.location(ctx, prefix+"/login?"+query)
		if !strings.HasPrefix(to.String(), provider.Server.URL) {
			t.Errorf("GET %s/login?%s sent the browser to %s, want the provider at %s", prefix, query, to, provider.Server.URL)
		}
	}
	for _, name := range b.cookieNames(prefix + "/login") {
		if !strings.HasPrefix(name, "OIDC-") && !slices.Contains(before, name) {
			t.Errorf("the login route set the cookie %s, want none beside the provider's state cookie", name)
		}
	}
}
