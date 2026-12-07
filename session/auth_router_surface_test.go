package session

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/impulseframework/impulse/session/azure"
	"github.com/impulseframework/impulse/session/google"
	"github.com/impulseframework/impulse/session/mock/mock_azure"
	"github.com/impulseframework/impulse/session/signin"
	gomock "go.uber.org/mock/gomock"
)

// panickingReporter turns a mocked store's refusal of a call it does not expect into a
// panic, so a handler that asks the store something is answered by what it asked, the
// same for every handler that asks it, rather than by the end of the test.
type panickingReporter struct{}

func (panickingReporter) Errorf(format string, args ...any) {
	panic(fmt.Sprintf(format, args...))
}

func (panickingReporter) Fatalf(format string, args ...any) {
	panic(fmt.Sprintf(format, args...))
}

// servedOutcome serves h one request that carries no session, no pending sign-in and an
// empty body, and says what came of it: the status, where it redirects and the body
// written, or the panic.
func servedOutcome(h http.HandlerFunc) (outcome string) {
	defer func() {
		if r := recover(); r != nil {
			outcome = fmt.Sprintf("panic: %v", r)
		}
	}()
	w := httptest.NewRecorder()
	r := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/user/handler", strings.NewReader("{}"))
	r.Header.Set("Content-Type", "application/json")
	h(w, r)

	return fmt.Sprintf("%d %s %s", w.Code, w.Header().Get("Location"), strings.TrimSpace(w.Body.String()))
}

// TestAuth_routerSurface holds each flat name the generated router asks an outlet's
// session surface for to the handler of the grouped accessor it stands for: served the
// same request, the two answer alike. The password method's four answer from the method
// PasswordSignIn registered, and are nil on an Auth with no password method.
func TestAuth_routerSurface(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t, gomock.NewController(panickingReporter{}))
	a := f.auth
	tests := []struct {
		name    string
		flat    http.HandlerFunc
		grouped http.HandlerFunc
	}{
		{name: "PendingStatus", flat: a.PendingStatus(), grouped: a.Pending().Status()},
		{name: "PendingConfirmWithPassword", flat: a.PendingConfirmWithPassword(), grouped: a.Pending().ConfirmWithPassword()},
		{name: "PendingCancel", flat: a.PendingCancel(), grouped: a.Pending().Cancel()},
		{name: "PendingSendCode", flat: a.PendingSendCode(), grouped: a.Pending().SendCode()},
		{name: "PendingVerifyCode", flat: a.PendingVerifyCode(), grouped: a.Pending().VerifyCode()},
		{name: "PendingEnrollEmail", flat: a.PendingEnrollEmail(), grouped: a.Pending().EnrollEmail()},
		{name: "InvitationOpen", flat: a.InvitationOpen(), grouped: a.Invitation().Open()},
		{name: "InvitationAccept", flat: a.InvitationAccept(), grouped: a.Invitation().Accept()},
		{name: "InvitationSignUp", flat: a.InvitationSignUp(), grouped: a.Invitation().SignUp()},
		{name: "EmailAdd", flat: a.EmailAdd(), grouped: a.Email().Add()},
		{name: "EmailVerify", flat: a.EmailVerify(), grouped: a.Email().Verify()},
		{name: "EmailConfirm", flat: a.EmailConfirm(), grouped: a.Email().Confirm()},
		{name: "SignUpStart", flat: a.SignUpStart(), grouped: a.SignUp().Start()},
		{name: "SignUpOpen", flat: a.SignUpOpen(), grouped: a.SignUp().Open()},
		{name: "SignUpComplete", flat: a.SignUpComplete(), grouped: a.SignUp().Complete()},
		{name: "FirstPasswordSendCode", flat: a.FirstPasswordSendCode(), grouped: a.FirstPassword().SendCode()},
		{name: "FirstPasswordSet", flat: a.FirstPasswordSet(), grouped: a.FirstPassword().Set()},
		{name: "PasswordResetRequest", flat: a.PasswordResetRequest(), grouped: a.PasswordReset().Request()},
		{name: "PasswordResetOpen", flat: a.PasswordResetOpen(), grouped: a.PasswordReset().Open()},
		{name: "PasswordResetComplete", flat: a.PasswordResetComplete(), grouped: a.PasswordReset().Complete()},
		{name: "DeviceAuthorize", flat: a.DeviceAuthorize(), grouped: a.Device().Authorize()},
		{name: "DeviceToken", flat: a.DeviceToken(), grouped: a.Device().Token()},
		{name: "DeviceLookup", flat: a.DeviceLookup(), grouped: a.Device().Lookup()},
		{name: "DeviceApprove", flat: a.DeviceApprove(), grouped: a.Device().Approve()},
		{name: "DeviceDeny", flat: a.DeviceDeny(), grouped: a.Device().Deny()},
		{name: "TokensList", flat: a.TokensList(), grouped: a.ApplicationTokens().List()},
		{name: "TokensCreate", flat: a.TokensCreate(), grouped: a.ApplicationTokens().Create()},
		{name: "TokensRevoke", flat: a.TokensRevoke(), grouped: a.ApplicationTokens().Revoke()},
		{name: "PasswordLogin", flat: a.PasswordLogin(), grouped: f.password.Login()},
		{name: "PasswordChange", flat: a.PasswordChange(), grouped: f.password.ChangeUserPassword()},
		{name: "PasswordRemove", flat: a.PasswordRemove(), grouped: f.password.RemoveUserPassword()},
		{name: "PasswordStrength", flat: a.PasswordStrength(), grouped: f.password.Strength()},
	}
	for _, tt := range tests {
		if tt.flat == nil {
			t.Errorf("%s() = nil, want the handler of the accessor it stands for", tt.name)

			continue
		}
		if got, want := servedOutcome(tt.flat), servedOutcome(tt.grouped); got != want {
			t.Errorf("%s() answered %q, want %q, as the accessor it stands for answers", tt.name, got, want)
		}
	}

	bare := newAuthFixtureWithoutPassword(t, gomock.NewController(t)).auth
	for name, h := range map[string]http.HandlerFunc{
		"PasswordLogin": bare.PasswordLogin(), "PasswordChange": bare.PasswordChange(),
		"PasswordRemove": bare.PasswordRemove(), "PasswordStrength": bare.PasswordStrength(),
	} {
		if h != nil {
			t.Errorf("%s() on an Auth with no password method is a handler, want nil", name)
		}
	}
}

// TestAuth_SignInHandlers holds the handlers the Auth answers by a registration's name
// to the ones its registration built: the login, callback and front-channel logout of a
// Microsoft registration answer as the method's own do, a name nothing is registered
// under answers every handler nil, and so does a Google registration given no client
// ID, which its method package does not make.
func TestAuth_SignInHandlers(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	f := newAuthFixture(t, ctrl)
	authn := mock_azure.NewMockAuthenticator(ctrl)
	authn.EXPECT().AuthCodeURL(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return("https://login.example/authorize", nil).AnyTimes()
	authn.EXPECT().Verify(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return("", "", errors.New("the provider refused the round trip")).AnyTimes()
	authn.EXPECT().LoginURL().Return("/login").AnyTimes()
	entra := azure.SignIn(f.auth, "entra", resolveAll[azure.Identity](), &azure.Config{
		RoleSync: signin.DisableRoleSync(), Authority: testAuthority, Tenants: azure.Tenant(tenantLake), Authenticator: authn,
	})
	google.SignIn(f.auth, "workspace", resolveAll[google.Identity](), &google.Config{RoleSync: google.DisableRoleSync(), Workspaces: google.Workspace("lab", "lab.example")})

	got := f.auth.SignInHandlers("entra")
	for _, tt := range []struct {
		name       string
		got, built http.HandlerFunc
	}{
		{name: "Login", got: got.Login, built: entra.Login()},
		{name: "Callback", got: got.Callback, built: entra.Callback()},
		{name: "FrontChannelLogout", got: got.FrontChannelLogout, built: entra.FrontChannelLogout()},
	} {
		if tt.got == nil {
			t.Errorf("SignInHandlers(%q).%s = nil, want the handler its registration built", "entra", tt.name)

			continue
		}
		if answered, want := servedOutcome(tt.got), servedOutcome(tt.built); answered != want {
			t.Errorf("SignInHandlers(%q).%s answered %q, want %q, as the method's own handler answers", "entra", tt.name, answered, want)
		}
	}
	for _, name := range []string{"nobody", "workspace", "password"} {
		if h := f.auth.SignInHandlers(name); h.Login != nil || h.Callback != nil || h.FrontChannelLogout != nil {
			t.Errorf("SignInHandlers(%q) holds a handler, want every handler nil: nothing is registered as a redirect sign-in under it", name)
		}
	}
}
