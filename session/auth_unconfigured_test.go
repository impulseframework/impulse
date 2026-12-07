package session

import (
	"maps"
	"net/http"
	"slices"
	"testing"

	"github.com/impulseframework/impulse/session/azure"
	"github.com/impulseframework/impulse/session/google"
	"github.com/impulseframework/impulse/session/mock/mock_azure"
	"github.com/impulseframework/impulse/session/mock/mock_google"
	"github.com/impulseframework/impulse/session/oidc"
	"github.com/impulseframework/impulse/session/signin"
	gomock "go.uber.org/mock/gomock"
)

// TestAuth_UnconfiguredSignInMethods proves that a Google, Microsoft or OpenID Connect
// registration the deployment gives no client is not made: SignIn registers nothing on
// the Auth and returns nil, before it checks anything else of the configuration, and a
// nil method's handlers are nil, so a router neither mounts nor lists it.
func TestAuth_UnconfiguredSignInMethods(t *testing.T) {
	t.Parallel()

	entraConfig := func(clientID string) *azure.Config {
		return &azure.Config{RoleSync: signin.DisableRoleSync(), Authority: testAuthority, Tenants: azure.Tenant(tenantLake), ClientID: clientID, RedirectURL: "https://app/azure/callback"}
	}
	workspaceConfig := func(clientID string) *google.Config {
		return &google.Config{RoleSync: google.DisableRoleSync(), Workspaces: google.Workspace("lakeside", "example.com"), ClientID: clientID, RedirectURL: "https://app/google/callback"}
	}

	t.Run("a registration with no client ID registers nothing, for each method on one Auth", func(t *testing.T) {
		t.Parallel()
		a := newBareAuth(t, gomock.NewController(t))

		if m := azure.SignIn(a, "azure", resolveAll[azure.Identity](), entraConfig("")); m != nil {
			t.Error("azure.SignIn() with no client ID = a method, want nil")
		}
		if m := google.SignIn(a, "google", resolveAll[google.Identity](), workspaceConfig("")); m != nil {
			t.Error("google.SignIn() with no client ID = a method, want nil")
		}
		gateway := &oidc.Config{RoleSync: signin.DisableRoleSync(), Issuer: "https://id.lakeside.example", RedirectURL: "https://app/gateway/callback"}
		if m := oidc.SignIn(a, "gateway", resolveAll[oidc.Identity](), gateway); m != nil {
			t.Error("oidc.SignIn() with no client ID = a method, want nil")
		}

		if external := a.registered().external; len(external) != 0 {
			t.Errorf("registered external methods = %v, want none", slices.Sorted(maps.Keys(external)))
		}
	})

	t.Run("the name a registration with no client ID left untaken is accepted with a client ID", func(t *testing.T) {
		t.Parallel()
		for name, register := range map[string]func(a *Auth[NoCustomData, NoCustomData, mockTx], clientID string) bool{
			"azure": func(a *Auth[NoCustomData, NoCustomData, mockTx], clientID string) bool {
				return azure.SignIn(a, "azure", resolveAll[azure.Identity](), entraConfig(clientID)) != nil
			},
			"google": func(a *Auth[NoCustomData, NoCustomData, mockTx], clientID string) bool {
				return google.SignIn(a, "google", resolveAll[google.Identity](), workspaceConfig(clientID)) != nil
			},
		} {
			a := newBareAuth(t, gomock.NewController(t))
			if register(a, "") {
				t.Errorf("%s: SignIn() with no client ID = a method, want nil", name)
			}
			if p := registrationPanic(func() {
				if !register(a, "client") {
					t.Errorf("%s: SignIn() with a client ID = nil, want a method", name)
				}
			}); p != nil {
				t.Errorf("%s: the registration with a client ID panicked with %v, want it accepted", name, p)
			}
			if external := a.registered().external; len(external) != 1 || external[name] == nil {
				t.Errorf("%s: registered external methods = %v, want %s alone", name, slices.Sorted(maps.Keys(external)), name)
			}
		}
	})

	t.Run("a registration with no client ID is not checked: no slot and an empty name, or no configuration, do not panic", func(t *testing.T) {
		t.Parallel()
		a := newBareAuth(t, gomock.NewController(t))

		for name, register := range map[string]func() bool{
			"azure, an empty configuration": func() bool {
				return azure.SignIn(a, "", resolveAll[azure.Identity](), &azure.Config{}) == nil
			},
			"azure, a nil configuration": func() bool {
				return azure.SignIn(a, "azure", resolveAll[azure.Identity](), nil) == nil
			},
			"google, an empty configuration": func() bool {
				return google.SignIn(a, "", resolveAll[google.Identity](), &google.Config{}) == nil
			},
			"google, a nil configuration": func() bool {
				return google.SignIn(a, "google", resolveAll[google.Identity](), nil) == nil
			},
		} {
			var unregistered bool
			if p := registrationPanic(func() { unregistered = register() }); p != nil {
				t.Errorf("%s: SignIn() panicked with %v, want nil returned", name, p)
			} else if !unregistered {
				t.Errorf("%s: SignIn() = a method, want nil", name)
			}
		}
		if external := a.registered().external; len(external) != 0 {
			t.Errorf("registered external methods = %v, want none", slices.Sorted(maps.Keys(external)))
		}
	})

	t.Run("a registration that carries its own Authenticator is made with no client ID", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		a := newBareAuth(t, ctrl)
		entraAuthn := mock_azure.NewMockAuthenticator(ctrl)
		entraAuthn.EXPECT().LoginURL().Return("/login").AnyTimes()
		workspaceAuthn := mock_google.NewMockAuthenticator(ctrl)
		workspaceAuthn.EXPECT().LoginURL().Return("/login").AnyTimes()

		entraCfg := entraConfig("")
		entraCfg.Authenticator = entraAuthn
		workspaceCfg := workspaceConfig("")
		workspaceCfg.Authenticator = workspaceAuthn

		if m := azure.SignIn(a, "azure", resolveAll[azure.Identity](), entraCfg); m == nil || m.Login() == nil {
			t.Error("azure.SignIn() with an Authenticator and no client ID: Login() = nil, want the method registered")
		}
		if m := google.SignIn(a, "google", resolveAll[google.Identity](), workspaceCfg); m == nil || m.Login() == nil {
			t.Error("google.SignIn() with an Authenticator and no client ID: Login() = nil, want the method registered")
		}
	})

	t.Run("a nil method's handlers are nil", func(t *testing.T) {
		t.Parallel()
		var (
			entra     *azure.Method
			workspace *google.Method
			gateway   *oidc.Method
		)

		for name, handler := range map[string]func() http.HandlerFunc{
			"azure.Method.Login":              entra.Login,
			"azure.Method.Callback":           entra.Callback,
			"azure.Method.FrontChannelLogout": entra.FrontChannelLogout,
			"google.Method.Login":             workspace.Login,
			"google.Method.Callback":          workspace.Callback,
			"oidc.Method.Login":               gateway.Login,
			"oidc.Method.Callback":            gateway.Callback,
		} {
			var h http.HandlerFunc
			if p := registrationPanic(func() { h = handler() }); p != nil {
				t.Errorf("%s() on a nil method panicked with %v, want nil", name, p)
			} else if h != nil {
				t.Errorf("%s() on a nil method = a handler, want nil", name)
			}
		}
	})
}
