package session

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/session/azure"
	"github.com/impulseframework/impulse/session/google"
	"github.com/impulseframework/impulse/session/internal/simulated"
	"github.com/impulseframework/impulse/session/mock/mock_azure"
	"github.com/impulseframework/impulse/session/mock/mock_google"
	"github.com/impulseframework/impulse/session/mock/mock_oidc"
	"github.com/impulseframework/impulse/session/mock/mock_signin"
	"github.com/impulseframework/impulse/session/oidc"
	"github.com/impulseframework/impulse/session/signin"
	gomock "go.uber.org/mock/gomock"
)

// TestAuth_simulatedMarkFollowsTheVerifier proves that a method carries the simulation
// mark exactly where its verifier is its package's own type, whether the registration
// built it or the configuration handed it in: that type is the simulation in the
// skipAuth build, and the development sign-in page stands in front of it there. A
// verifier of any other type carries no mark in any build, and a build without the tag
// carries none at all.
func TestAuth_simulatedMarkFollowsTheVerifier(t *testing.T) {
	t.Parallel()

	type auth = *Auth[NoCustomData, NoCustomData, mockTx]
	const (
		name     = "directory"
		callback = "https://app/directory/callback"
	)
	entra := func(a auth, authn azure.Authenticator) {
		azure.SignIn(a, name, resolveAll[azure.Identity](), &azure.Config{
			RoleSync: signin.DisableRoleSync(), Authority: testAuthority, Tenants: azure.Tenant(tenantLake), ClientID: "client", ClientSecret: "secret", RedirectURL: callback, Authenticator: authn,
		})
	}
	workspace := func(a auth, authn google.Authenticator) {
		google.SignIn(a, name, resolveAll[google.Identity](), &google.Config{
			RoleSync: google.DisableRoleSync(), Workspaces: google.Workspace("lakeside", "example.com"), ClientID: "client", ClientSecret: "secret", RedirectURL: callback, Authenticator: authn,
		})
	}
	provider := func(a auth, authn oidc.Authenticator) {
		oidc.SignIn(a, name, resolveAll[oidc.Identity](), &oidc.Config{
			RoleSync: signin.DisableRoleSync(), Issuer: "https://id.example.com", ClientID: "client", ClientSecret: "secret", RedirectURL: callback, Authenticator: authn,
		})
	}

	tests := []struct {
		name     string
		register func(a auth, ctrl *gomock.Controller)
		want     bool
	}{
		{
			name: "Microsoft, the verifier the registration builds",
			register: func(a auth, _ *gomock.Controller) {
				entra(a, nil)
			},
			want: simulated.Enabled,
		},
		{
			name: "Microsoft, the package's verifier handed in",
			register: func(a auth, _ *gomock.Controller) {
				entra(a, azure.NewOIDC(a.cookies.ForRegistration(name), testAuthority, azure.Tenant(tenantLake), "client", "secret", callback))
			},
			want: simulated.Enabled,
		},
		{
			name: "Microsoft, a verifier of another type",
			register: func(a auth, ctrl *gomock.Controller) {
				entra(a, mock_azure.NewMockAuthenticator(ctrl))
			},
		},
		{
			name: "Google, the verifier the registration builds",
			register: func(a auth, _ *gomock.Controller) {
				workspace(a, nil)
			},
			want: simulated.Enabled,
		},
		{
			name: "Google, the package's verifier handed in",
			register: func(a auth, _ *gomock.Controller) {
				workspace(a, google.NewOIDC(a.cookies.ForRegistration(name), "client", "secret", callback, google.Workspace("lakeside", "example.com")))
			},
			want: simulated.Enabled,
		},
		{
			name: "Google, a verifier of another type",
			register: func(a auth, ctrl *gomock.Controller) {
				workspace(a, mock_google.NewMockAuthenticator(ctrl))
			},
		},
		{
			name: "OpenID Connect, the verifier the registration builds",
			register: func(a auth, _ *gomock.Controller) {
				provider(a, nil)
			},
			want: simulated.Enabled,
		},
		{
			name: "OpenID Connect, the package's verifier handed in",
			register: func(a auth, _ *gomock.Controller) {
				provider(a, oidc.NewVerifier(a.cookies.ForRegistration(name), "https://id.example.com", "client", "secret", callback, nil))
			},
			want: simulated.Enabled,
		},
		{
			name: "OpenID Connect, a verifier of another type",
			register: func(a auth, ctrl *gomock.Controller) {
				provider(a, mock_oidc.NewMockAuthenticator(ctrl))
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			a := newBareAuth(t, ctrl)

			tt.register(a, ctrl)

			m := a.registered().external[name]
			if m == nil {
				t.Fatalf("the %s registration was not made", name)
			}
			if got := m.Simulated.IsSimulated(); got != tt.want {
				t.Errorf("Method.Simulated.IsSimulated() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestAuth_configuredGoogleVerifier_asksGoogleForGroups proves that a Google
// registration that syncs roles and is given a verifier of its own reads the person's
// groups from Google with the access token that verifier returned, in every build. The
// skipAuth build's simulated lookup reads its token as the roles a development sign-in
// named, and a real token must never be read that way: here it would make the person a
// Dispatcher and a Pilot. The request's context is canceled before the callback, so
// the lookup stops before it reaches Google.
func TestAuth_configuredGoogleVerifier_asksGoogleForGroups(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	a := newBareAuth(t, ctrl)
	authn := mock_google.NewMockAuthenticator(ctrl)
	authn.EXPECT().LoginURL().Return("/login").AnyTimes()
	authn.EXPECT().Verify(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ http.ResponseWriter, _ *http.Request, claims any) (string, string, error) {
			if err := json.Unmarshal([]byte(`{"iss":"https://accounts.google.com","sub":"108","email":"dana@example.com","email_verified":true,"hd":"example.com"}`), claims); err != nil {
				t.Fatal(err)
			}

			return "/home", "Dispatcher,Pilot", nil
		})
	google.SignIn(a, "directory", resolveAll[google.Identity](), &google.Config{
		RoleSync:   google.RoleSync(mock_signin.NewMockUserRoleManager(ctrl), "app-", google.DirectGroups()),
		Workspaces: google.Workspace("lakeside", "example.com"), Authenticator: authn,
	})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/directory/callback", http.NoBody)

	verified, err := a.registered().external["directory"].Complete(ctx, httptest.NewRecorder(), r)

	if err == nil {
		t.Fatalf("Method.Complete() = role names %v and no error, want the lookup at Google stopped by the canceled context", verified.RoleNames)
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Method.Complete() error = %v, want the lookup at Google stopped by the canceled context", err)
	}
}
