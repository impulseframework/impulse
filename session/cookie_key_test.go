package session

import (
	"encoding/base64"
	"testing"

	"go.uber.org/mock/gomock"
)

// TestCookieKey holds the configured key to being answered unchanged, and an empty one to
// a key of its own on each call: 32 random bytes in Base64, which NewAuth accepts.
func TestCookieKey(t *testing.T) {
	t.Parallel()

	const configured = "a-configured-cookie-key"
	if got, err := CookieKey(configured); err != nil || got != configured {
		t.Errorf("CookieKey(%q) = %q, %v, want it unchanged", configured, got, err)
	}
	first, err := CookieKey("")
	if err != nil {
		t.Fatalf("CookieKey(\"\") error = %v", err)
	}
	second, err := CookieKey("")
	if err != nil {
		t.Fatalf("CookieKey(\"\") error = %v", err)
	}
	if first == second {
		t.Errorf("CookieKey(\"\") answered %q twice, want a key of its own on each call", first)
	}
	raw, err := base64.StdEncoding.DecodeString(first)
	if err != nil || len(raw) != 32 {
		t.Errorf("CookieKey(\"\") = %q: %d bytes, %v, want 32 bytes in Base64", first, len(raw), err)
	}
	if _, err := NewAuth[NoCustomData, NoCustomData](newAuthStoreMock(gomock.NewController(t)), first, NoSuperAdministrators(), quietMail()); err != nil {
		t.Errorf("NewAuth() over the key CookieKey made: error = %v", err)
	}
}
