package session

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/session/mail"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/signin"
	gomock "go.uber.org/mock/gomock"
)

// defaultPendingCookieName and defaultInvitationCookieName are the names of the pending
// and invitation cookies of an Auth that names no session cookie: the names the tests
// read those cookies by.
const (
	defaultPendingCookieName    = "auth-pending"
	defaultInvitationCookieName = "auth-invitation"
)

func TestNewAuth_CookieNames(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name                                                 string
		options                                              []AuthOption
		wantPending, wantInvitation, wantSeated, wantTrusted string
		wantErrHas                                           string
	}{
		{
			name:        "an Auth that names no cookie keeps the names it always had",
			wantPending: "auth-pending", wantInvitation: "auth-invitation", wantSeated: "auth-invitation-seated", wantTrusted: "auth-trusted",
		},
		{
			name:        "an Auth that names its session cookie names its pending, invitation and trusted device cookies after it",
			options:     []AuthOption{WithCookieName("staff")},
			wantPending: "staff-pending", wantInvitation: "staff-invitation", wantSeated: "staff-invitation-seated", wantTrusted: "staff-trusted",
		},
		{
			name:        "a pending cookie the application names keeps its name, whichever option comes first",
			options:     []AuthOption{WithPendingCookieName("held"), WithCookieName("staff")},
			wantPending: "held", wantInvitation: "staff-invitation", wantSeated: "staff-invitation-seated", wantTrusted: "staff-trusted",
		},
		{
			name:        "an invitation cookie the application names keeps its name, and the cookie beside it follows",
			options:     []AuthOption{WithCookieName("staff"), WithInvitationCookieName("opened")},
			wantPending: "staff-pending", wantInvitation: "opened", wantSeated: "opened-seated", wantTrusted: "staff-trusted",
		},
		{
			name:        "both cookies named by the application on an Auth that names no session cookie",
			options:     []AuthOption{WithPendingCookieName("held"), WithInvitationCookieName("opened")},
			wantPending: "held", wantInvitation: "opened", wantSeated: "opened-seated", wantTrusted: "auth-trusted",
		},
		{
			name:        "a trusted device cookie the application names keeps its name, whichever option comes first",
			options:     []AuthOption{WithTrustedDeviceCookieName("remembered"), WithCookieName("staff")},
			wantPending: "staff-pending", wantInvitation: "staff-invitation", wantSeated: "staff-invitation-seated", wantTrusted: "remembered",
		},
		{
			name:       "an empty pending cookie name is used as written and refused",
			options:    []AuthOption{WithPendingCookieName("")},
			wantErrHas: `the pending cookie name "" must be set`,
		},
		{
			name:       "an empty invitation cookie name is used as written and refused",
			options:    []AuthOption{WithCookieName("staff"), WithInvitationCookieName("")},
			wantErrHas: `the invitation cookie name "" must be set`,
		},
		{
			name:       "a pending cookie named like the invitation cookie named after the session cookie",
			options:    []AuthOption{WithCookieName("staff"), WithPendingCookieName("staff-invitation")},
			wantErrHas: "differ from the session cookie name",
		},
		{
			name:       "a trusted device cookie named like the cookie beside the invitation cookie named after the session cookie",
			options:    []AuthOption{WithCookieName("staff"), WithTrustedDeviceCookieName("staff-invitation-seated")},
			wantErrHas: "give the other cookie another name",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)

			a, err := NewAuth[NoCustomData, NoCustomData](newAuthStoreMock(ctrl), cookieKey, NoSuperAdministrators(), quietMail(), tt.options...)
			if tt.wantErrHas != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErrHas) {
					t.Errorf("NewAuth() error = %v, want one saying %q", err, tt.wantErrHas)
				}

				return
			}
			if err != nil {
				t.Fatalf("NewAuth() error = %v", err)
			}
			if got := a.settings.pendingCookie; got != tt.wantPending {
				t.Errorf("the pending cookie is named %q, want %q", got, tt.wantPending)
			}
			if got := a.settings.invitationCookie; got != tt.wantInvitation {
				t.Errorf("the invitation cookie is named %q, want %q", got, tt.wantInvitation)
			}
			if got := a.seatedCookie(); got != tt.wantSeated {
				t.Errorf("the cookie beside the invitation cookie is named %q, want %q", got, tt.wantSeated)
			}
			if got := a.settings.factors.trustedCookie; got != tt.wantTrusted {
				t.Errorf("the trusted device cookie is named %q, want %q", got, tt.wantTrusted)
			}
		})
	}
}

func TestAuth_TwoAuthsOnOneHost(t *testing.T) {
	t.Parallel()

	t.Run("a pending sign-in with each", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		staff := newAuthFixture(t, ctrl, WithCookieName("staff"))
		members := newAuthFixture(t, ctrl, WithCookieName("members"))

		staffHeld := holdFor(t, staff, "pat")
		membersHeld := holdFor(t, members, "sam")
		if !carriesCookie(staffHeld, "staff-pending") {
			t.Errorf("the staff Auth's sign-in set the cookies %v, want one named staff-pending", cookieNames(staffHeld))
		}
		if !carriesCookie(membersHeld, "members-pending") {
			t.Errorf("the members Auth's sign-in set the cookies %v, want one named members-pending", cookieNames(membersHeld))
		}
		browser := browserCookies(staffHeld, membersHeld)

		for _, tc := range []struct {
			name      string
			f         *authFixture
			wantEmail string
		}{
			{name: "staff", f: staff, wantEmail: "pat@lakeside.edu"},
			{name: "members", f: members, wantEmail: "sam@lakeside.edu"},
		} {
			rr := tc.f.serve(tc.f.auth.Pending().Status(), http.MethodGet, "/pending", nil, browser)
			if rr.Code != http.StatusOK {
				t.Errorf("the %s Auth's Status() = %d %s (%s), want 200: its pending sign-in stands", tc.name, rr.Code, refusalCode(t, rr), rr.Body.String())

				continue
			}
			var status struct {
				Email string `json:"email"`
			}
			if err := json.Unmarshal(rr.Body.Bytes(), &status); err != nil || status.Email != tc.wantEmail {
				t.Errorf("the %s Auth's Status() = %s, want the pending sign-in of %s", tc.name, rr.Body.String(), tc.wantEmail)
			}
		}
	})

	t.Run("a browser remembered by each", func(t *testing.T) {
		t.Parallel()
		staff := newTrustedCookieHarness(t, WithCookieName("staff"))
		members := newTrustedCookieHarness(t, WithCookieName("members"))
		pat, sam := staff.newUser(), members.newUser()
		_, patToken := staff.newToken()
		_, samToken := members.newToken()

		staffRemembered := staff.entriesWritten(map[string]trustedEntry{pat.String(): {Token: patToken, At: 1}})
		membersRemembered := members.entriesWritten(map[string]trustedEntry{sam.String(): {Token: samToken, At: 2}})
		if !carriesCookie(staffRemembered, "staff-trusted") || !carriesCookie(membersRemembered, "members-trusted") {
			t.Errorf("the two Auths remembered the browser in the cookies %v and %v, want staff-trusted and members-trusted", cookieNames(staffRemembered), cookieNames(membersRemembered))
		}
		browser := browserCookies(staffRemembered, membersRemembered)
		for _, tc := range []struct {
			name           string
			h              *trustedCookieHarness
			remembered     impulse.UUID
			rememberedElse impulse.UUID
		}{
			{name: "staff", h: staff, remembered: pat, rememberedElse: sam},
			{name: "members", h: members, remembered: sam, rememberedElse: pat},
		} {
			ctx := tc.h.ctxWith(browser)
			if _, ok := trustedHashFor(ctx, tc.remembered); !ok {
				t.Errorf("the %s Auth does not read the browser it remembered for its own person", tc.name)
			}
			if _, ok := trustedHashFor(ctx, tc.rememberedElse); ok {
				t.Errorf("the %s Auth reads the browser the other Auth remembered", tc.name)
			}
		}
	})

	t.Run("an opened invitation with each", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		staff := newAuthFixtureOf(t, ctrl, &mail.Recorder{}, true, nil, WithCookieName("staff"))
		staffLinks := expectMailLinks(staff)
		members := newAuthFixtureOf(t, ctrl, &mail.Recorder{}, true, nil, WithCookieName("members"))
		membersLinks := expectMailLinks(members)

		browser := browserCookies(openedInvitation(t, staff, staffLinks), openedInvitation(t, members, membersLinks))
		for _, name := range []string{"staff-invitation", "members-invitation"} {
			if !carriesCookie(browser, name) {
				t.Errorf("the browser carries the cookies %v, want one named %s", cookieNames(browser), name)
			}
		}
		for _, tc := range []struct {
			name string
			f    *authFixture
		}{
			{name: "staff", f: staff},
			{name: "members", f: members},
		} {
			if got := invitationBlock(t, tc.f, invitationList, browser); got["standing"] == nil {
				t.Errorf("the %s Auth's invitation block = %v, want the invitation the browser opened with it standing", tc.name, got)
			}
		}
	})
}

// holdFor holds a sign-in of username on f as a sign-in through an organization's
// directory that waits for a password confirmation would, and returns the cookies that
// carry it.
func holdFor(t *testing.T, f *authFixture, username string) []*http.Cookie {
	t.Helper()

	identity := &sessioninfo.Identity{Method: sessioninfo.MethodWorkOS, Connection: "conn", Subject: "idp-" + username, Email: username + "@lakeside.edu"}
	cookies, _ := f.hold(t, &signInAttempt{identity: identity, reason: sessioninfo.ReasonLogin, returnURL: "/next"},
		&signin.PendingSignInError{Reason: sessioninfo.PendingConfirmation, UserID: impulse.NullUUIDFromUUID(impulse.Must(impulse.NewUUID())), Username: username})

	return cookies
}

// browserCookies are the cookies a browser on one host carries after the responses
// that set each list, in order: by name, a later cookie replaces an earlier one, and a
// deleted one is gone.
func browserCookies(responses ...[]*http.Cookie) []*http.Cookie {
	var names []string
	kept := map[string]*http.Cookie{}
	for _, set := range responses {
		for _, c := range set {
			if _, ok := kept[c.Name]; !ok {
				names = append(names, c.Name)
			}
			kept[c.Name] = c
		}
	}
	browser := make([]*http.Cookie, 0, len(names))
	for _, name := range names {
		if c := kept[name]; c.MaxAge >= 0 && (c.Expires.IsZero() || c.Expires.After(time.Now())) {
			browser = append(browser, c)
		}
	}

	return browser
}

// carriesCookie reports whether cookies hold one named name.
func carriesCookie(cookies []*http.Cookie, name string) bool {
	for _, c := range cookies {
		if c.Name == name {
			return true
		}
	}

	return false
}

// cookieNames are the names of cookies, in order.
func cookieNames(cookies []*http.Cookie) []string {
	names := make([]string, 0, len(cookies))
	for _, c := range cookies {
		names = append(names, c.Name)
	}

	return names
}
