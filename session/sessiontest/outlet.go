package sessiontest

import (
	"net/http"
	"net/http/cookiejar"
	"strings"
	"sync"
	"testing"

	"github.com/impulseframework/impulse/session/mail"
)

// Codes are the sign-in codes one auth of a served stack mails, as the sign-ins of its
// tests read them, and the browsers its people asked to be remembered. One sign-in at a
// time runs its second factor over a Codes, so the code a browser reads from the recorder
// is its own.
type Codes struct {
	sent *mail.Recorder
	// mu is held by each step that reads a code, through to its verification, and guards
	// remembered.
	mu sync.Mutex
	// remembered is the trusted-device cookie of the browser each login asked to be
	// remembered in, by the outlet's API prefix and the login.
	remembered map[string]*http.Cookie
}

// NewCodes reads the codes from the recorder the auth sends its mail to.
func NewCodes(sent *mail.Recorder) *Codes {
	return &Codes{sent: sent, remembered: map[string]*http.Cookie{}}
}

// Outlet is one session-serving outlet of a served stack, as the browsers of its tests
// reach it.
type Outlet struct {
	// BaseURL is the served stack's address, and API the outlet's API prefix: "/api"
	// where the application has one browser outlet.
	BaseURL, API string
	// SessionCookie and XSRFCookie are the names of the session cookie and of the XSRF
	// cookie of the outlet's auth.
	SessionCookie, XSRFCookie string
	// TrustedDeviceCookie is the name of the cookie the auth remembers a browser in, where
	// the auth names one (session.WithTrustedDeviceCookieName). Empty takes the library's
	// own name for it: SessionCookie followed by "-trusted".
	TrustedDeviceCookie string
	// Codes are the codes of the outlet's auth. Two outlets one auth serves share one.
	Codes *Codes
	// Address answers the address a person gives for the sign-in code where their account
	// holds none. Nil gives their sign-in name where it is an address (it holds an @) and
	// <name>@mail.example otherwise.
	Address func(user string) string
}

// NewBrowser makes a browser on the outlet: a cookie jar of its own.
func (o *Outlet) NewBrowser(t *testing.T) *Browser {
	t.Helper()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}

	return &Browser{t: t, outlet: o, client: &http.Client{Jar: jar}}
}

// trustedDeviceCookie is the name of the cookie the outlet's auth remembers a browser in.
func (o *Outlet) trustedDeviceCookie() string {
	if o.TrustedDeviceCookie != "" {
		return o.TrustedDeviceCookie
	}

	return o.SessionCookie + "-trusted"
}

// address is the address the person gives for the sign-in code where their account
// holds none.
func (o *Outlet) address(user string) string {
	if o.Address != nil {
		return o.Address(user)
	}
	if strings.Contains(user, "@") {
		return user
	}

	return user + "@mail.example"
}
