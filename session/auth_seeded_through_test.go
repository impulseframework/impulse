package session

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse/session/google"
	"github.com/impulseframework/impulse/session/internal/mockstore"
	"github.com/impulseframework/impulse/session/oidc"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/signin"
	gomock "go.uber.org/mock/gomock"
)

// TestAuth_seededThrough pins how the Auth knows a session that came through a
// registration that declares seeded users (signin.Registration.SeededUsers), as the
// persona provider of the test environments does, whether or not the login page offers
// it: SignInMethods says it of each registration, and seededThrough answers it for an
// identity's method and connection, the note an acceptance by hand carries
// (sessioninfo.Invitation.SignInSeededUsers). An organization's own provider under the
// same method, a Google Workspace and the password declare none.
func TestAuth_seededThrough(t *testing.T) {
	t.Parallel()

	store := mockstore.NewAuthStore[mockTx](gomock.NewController(t))
	store.EXPECT().CustomUserDataType().Return(nil).AnyTimes()
	store.EXPECT().SetUsernameIsEmail(gomock.Any()).AnyTimes()
	a, err := NewAuth[NoCustomData, NoCustomData](store, cookieKey, NoSuperAdministrators(), quietMail())
	if err != nil {
		t.Fatalf("NewAuth() error = %v", err)
	}
	PasswordSignIn(a)
	google.SignIn(a, "google", resolveAll[google.Identity](), &google.Config{
		RoleSync: google.DisableRoleSync(), ClientID: "client", ClientSecret: "secret", RedirectURL: "https://app/google/callback",
		Workspaces: google.Workspace("fleet", "fleet.example"),
	})
	oidc.SignIn[mockTx](a, "persona", nil, &oidc.Config{
		RoleSync: signin.DisableRoleSync(), Issuer: "https://persona.example", Connection: "persona", ClientID: "client", RedirectURL: "https://app/persona/callback", SeededUsers: true,
	})
	oidc.SignIn(a, "sso", resolveAll[oidc.Identity](), &oidc.Config{
		RoleSync: signin.DisableRoleSync(), Issuer: "https://id.acme.example", Connection: "sso", ClientID: "client", ClientSecret: "secret", RedirectURL: "https://app/sso/callback",
	})
	a.Methods(&MethodList{
		Methods:          []AdvertisedMethod{{Name: "password", Label: "Password", Path: "/api/user/password/login"}, {Name: "sso", Label: "Acme sign-in", Path: "/api/user/sso/login"}},
		ChangePassword:   "/api/user/password/change",
		PasswordStrength: "/api/user/password/strength",
	})

	seeded := map[string]bool{}
	for _, method := range a.API().SignInMethods() {
		seeded[method.Name] = method.SeededUsers
	}
	want := map[string]bool{"password": false, "sso": false, "google": false, "persona": true}
	if diff := cmp.Diff(want, seeded); diff != "" {
		t.Errorf("SignInMethods() declares seeded users (-want +got), want the persona registration alone, though the login page does not offer it:\n%s", diff)
	}
	for _, tt := range []struct {
		name       string
		method     sessioninfo.AuthMethod
		connection string
		want       bool
	}{
		{name: "the registration that declares seeded users, which the login page does not offer", method: sessioninfo.MethodOIDC, connection: "persona", want: true},
		{name: "an organization's own provider under the same method", method: sessioninfo.MethodOIDC, connection: "sso"},
		{name: "a provider no registration takes", method: sessioninfo.MethodOIDC, connection: "https://id.example"},
		{name: "a Google Workspace", method: sessioninfo.MethodGoogle, connection: "fleet"},
		{name: "the password", method: sessioninfo.MethodPassword},
	} {
		if got := a.seededThrough(tt.method, tt.connection); got != tt.want {
			t.Errorf("%s: seededThrough(%s, %q) = %v, want %v", tt.name, tt.method, tt.connection, got, tt.want)
		}
	}
}
