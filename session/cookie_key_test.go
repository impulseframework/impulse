package session

import (
	"encoding/base64"
	"strings"
	"testing"

	"go.uber.org/mock/gomock"
)

// TestCookieKey holds CookieKey to the check every application's configuration runs on
// the key it is given: no key is refused naming the setting an application reads it from,
// a short key is refused, and a good key is answered unchanged, which NewAuth accepts.
func TestCookieKey(t *testing.T) {
	t.Parallel()

	if _, err := CookieKey(""); err == nil || !strings.Contains(err.Error(), "the session cookie key is not set") || !strings.Contains(err.Error(), "APP_COOKIE_KEY") {
		t.Errorf(`CookieKey("") error = %v, want it refused naming APP_COOKIE_KEY`, err)
	}
	short := base64.StdEncoding.EncodeToString(make([]byte, 31))
	if _, err := CookieKey(short); err == nil || !strings.Contains(err.Error(), "the cookie key is 31 bytes long") {
		t.Errorf("CookieKey(31 bytes) error = %v, want it refused as short", err)
	}
	good := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	got, err := CookieKey(good)
	if err != nil || got != good {
		t.Errorf("CookieKey(32 bytes) = %q, %v, want it unchanged", got, err)
	}
	if _, err := NewAuth[NoCustomData, NoCustomData](newAuthStoreMock(gomock.NewController(t)), got, NoSuperAdministrators(), quietMail()); err != nil {
		t.Errorf("NewAuth() over the key CookieKey answered: error = %v", err)
	}
}
