//go:build skipAuth

package session

import (
	"strings"
	"testing"

	"go.uber.org/mock/gomock"
)

// TestNewAuth_skipAuthBuildOnCloudRun runs in the skipAuth build alone: on Cloud Run
// (K_SERVICE set) an Auth is refused before anything else is built, since the build signs in
// whoever a login route's address names.
func TestNewAuth_skipAuthBuildOnCloudRun(t *testing.T) {
	t.Setenv("K_SERVICE", "app")
	_, err := NewAuth[NoCustomData, NoCustomData](newAuthStoreMock(gomock.NewController(t)), cookieKey, NoSuperAdministrators(), quietMail())
	if err == nil || !strings.Contains(err.Error(), "this build carries the skipAuth development switch, which is refused on Cloud Run") {
		t.Errorf("NewAuth() on Cloud Run in the skipAuth build: error = %v, want the switch refused", err)
	}
}
