//go:build skipAuth

// The development sign-in page through the real sign-in flow on both backends: in the
// skipAuth build a simulated provider's login route answers a page of the people to sign
// in as when its address names nobody, and signs in whoever its address names (as=, and
// roles= where the directory gives the roles) by the rules a real sign-in passes. Nothing
// is read from the environment.
//
// The fixture is two shapes of Auth, since a registration whose directory gives the roles
// stands alone on its Auth: the first holds the password method, Google and Microsoft,
// whose roles are the application's, and an OpenID Connect provider whose names the
// application declares its own (as the persona sign-in is); the second holds one
// Microsoft registration whose directory gives the roles, and is built under two names
// over one store. One case builds an Auth of its own, whose Google registration is given
// a verifier.

package e2e

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/session"
	"github.com/impulseframework/impulse/session/azure"
	"github.com/impulseframework/impulse/session/google"
	"github.com/impulseframework/impulse/session/mail"
	"github.com/impulseframework/impulse/session/oidc"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/sessionstorage"
	"github.com/impulseframework/impulse/session/signin"
)

// The organizations the development fixture's registrations name, and its people.
const (
	developmentDomain = "lakeside.edu"
	developmentTenant = "44444444-4444-4444-4444-444444444444"
	// dana has signed in with Google, mia with Microsoft; pat holds a password and no
	// link; hq is made as the persona cast's seed makes an account, with no password and
	// no link.
	dana = "dana@lakeside.edu"
	mia  = "mia@lakeside.edu"
	pat  = "pat@lakeside.edu"
	hq   = "hq"
)

// The page's words, as the step gives them.
const (
	pageSignedIn    = "Have signed in with "
	pageNoPassword  = "Have no password"
	pageNotSignedIn = "Have not signed in through any provider"
	pageRoles       = "Roles the directory gives"
)

// developmentApp is an application of the development build: one Auth over a backend's
// store, its registrations at /<name>/login and /<name>/callback, and the store, where
// a scenario opens a method as an administrator does.
type developmentApp[Tx any] struct {
	*authApp[Tx]
	store *sessionstorage.Auth[Tx]
}

// newDevelopmentApp is the first Auth: the password method, Google (the Lakeside
// Workspace) and Microsoft (the Lakeside tenant), each with its roles the application's
// and invite only, and the persona-like provider, whose names are the application's
// own; with the four people of the fixture, dana and mia linked by a sign-in through
// the address each.
func newDevelopmentApp[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) *developmentApp[Tx] {
	t.Helper()

	h := &hooks[Tx]{rows: be.rows}
	db, store := be.newStore(ctx, t)
	recorder := &mail.Recorder{}
	auth, err := session.NewAuth[appSessionData, appUserData](withCustomData(t, store, h), cookieKey, session.NoSuperAdministrators(),
		session.MailSettings{Sender: recorder, Application: "Lakeside", LoginURL: "https://app.example/login"})
	if err != nil {
		t.Fatalf("session.NewAuth() error = %v", err)
	}
	auth.SetSignInPolicy(h.signInPolicy)
	password := session.PasswordSignIn(auth)
	workspace := google.SignIn[Tx](auth, "google", nil, &google.Config{
		RoleSync: google.DisableRoleSync(), Workspaces: google.Workspace("lakeside", developmentDomain),
		ClientID: "google-client", ClientSecret: "secret", RedirectURL: "https://app.example/google/callback",
	})
	entra := azure.SignIn[Tx](auth, "entra", nil, &azure.Config{
		RoleSync: signin.DisableRoleSync(), Authority: azure.DefaultAuthority, Tenants: azure.Tenant(developmentTenant),
		ClientID: "entra-client", ClientSecret: "secret", RedirectURL: "https://app.example/entra/callback",
	})
	persona := oidc.SignIn[Tx](auth, "persona", nil, &oidc.Config{
		Issuer: "https://persona.example", ClientID: "persona-client", RedirectURL: "https://app.example/persona/callback",
		RoleSync: signin.DisableRoleSync(), SeededUsers: true,
	})

	r := chi.NewRouter()
	mountAuth(r, auth, func(r chi.Router) {
		r.With(auth.ValidateXSRFToken).Post("/login", password.Login())
		r.With(auth.ValidateXSRFToken).Post("/password", password.ChangeUserPassword())
		r.With(auth.ValidateXSRFToken).Post("/password/remove", password.RemoveUserPassword())
		r.Get("/google/login", workspace.Login())
		r.Get("/google/callback", workspace.Callback())
		r.Get("/entra/login", entra.Login())
		r.Get("/entra/callback", entra.Callback())
		r.Get("/persona/login", persona.Login())
		r.Get("/persona/callback", persona.Callback())
		r.Get("/methods", auth.Methods(&session.MethodList{
			Methods: []session.AdvertisedMethod{
				{Name: "password", Label: "Password", Path: "/login"},
				{Name: "google", Label: "Google", Path: "/google/login"},
				{Name: "entra", Label: "Microsoft", Path: "/entra/login"},
				{Name: "persona", Label: "Persona", Path: "/persona/login"},
			},
			Pending: session.PendingRoutes{
				Status: "/pending", Confirm: "/pending/confirm", Cancel: "/pending/cancel",
				SendCode: "/pending/code/send", VerifyCode: "/pending/code/verify", EnrollEmail: "/pending/email",
			},
			ChangePassword:   "/password",
			PasswordStrength: "/password/strength",
			RemovePassword:   "/password/remove",
		}))
	})
	a := &developmentApp[Tx]{
		authApp: &authApp[Tx]{db: db, rows: be.rows, server: developmentServer(t, r), api: auth.API(), hooks: h, mail: recorder, verified: store.VerifyUserEmail, setEmail: store.SetUserEmail},
		store:   store,
	}
	a.seed(ctx, t, pat)
	a.account(ctx, t, hq, "Fleet Headquarters", "hq@lakeside.edu", nil)
	pw := seedPassword
	a.account(ctx, t, dana, "Dana Reyes", dana, &pw)
	a.account(ctx, t, mia, "Mia Chen", mia, &pw)
	a.link(ctx, t, "/google", dana)
	a.link(ctx, t, "/entra", mia)

	return a
}

// account creates an account with a name and an address, and password, nil for none,
// as the persona cast's seed makes one.
func (a *developmentApp[Tx]) account(ctx context.Context, t *testing.T, username, name, email string, password *string) {
	t.Helper()

	if _, err := a.api.CreateSessionUser(ctx, &session.CreateUserRequest{Username: username, Name: &name, Email: &email, Password: password}); err != nil {
		t.Fatalf("CreateSessionUser(%q) error = %v", username, err)
	}
}

// link signs person in through the registration under prefix once, confirming the
// password where the first sign-in is held for it, and then the code mailed to their
// address where the provider does not vouch for it, so a link signs them in there.
func (a *developmentApp[Tx]) link(ctx context.Context, t *testing.T, prefix, person string) {
	t.Helper()

	b := a.browser(t)
	b.prime(ctx)
	to := a.signInThrough(ctx, b, prefix, url.Values{"as": {person}})
	if to.Path == "/login" && to.Query().Get("pending") == string(sessioninfo.PendingConfirmation) {
		confirmed := b.expect(ctx, http.StatusOK, http.MethodPost, "/pending/confirm", map[string]string{"password": seedPassword})
		if strings.Contains(string(confirmed), `"mfaIsRequired":true`) {
			a.answerAddressCode(ctx, b, person)
		}
	} else if to.Path != "/home" {
		t.Fatalf("the fixture's sign-in of %s through %s ended at %s, want /home or the hold for the password", person, prefix, to)
	}
	if got := b.signedInAs(ctx); got != person {
		t.Fatalf("the fixture's sign-in of %s through %s signed in %q", person, prefix, got)
	}
}

// userID reads the id of the account under username.
func (a *developmentApp[Tx]) userID(ctx context.Context, t *testing.T, username string) impulse.UUID {
	t.Helper()

	user, err := a.api.UserByUsername(ctx, username)
	if err != nil {
		t.Fatalf("UserByUsername(%q) error = %v", username, err)
	}

	return user.ID
}

// developmentServer serves r over TLS for the test's length.
func developmentServer(t *testing.T, r http.Handler) *httptest.Server {
	t.Helper()

	server := httptest.NewTLSServer(r)
	t.Cleanup(server.Close)

	return server
}

// signInThrough sends b to the login route under prefix with the address's query and a
// return address of /home, follows the simulated provider's redirect to the callback,
// and returns where the callback sent the browser. A sign-in held for the code that
// confirms the person's address is answered with the address the account holds, as the
// person would answer it.
func (a *authApp[Tx]) signInThrough(ctx context.Context, b *browser, prefix string, query url.Values) *url.URL {
	b.t.Helper()

	query.Set("returnUrl", "/home")
	callback := b.location(ctx, prefix+"/login?"+query.Encode())
	if callback.Path != prefix+"/callback" {
		b.t.Fatalf("GET %s/login?%s sent the browser to %s, want the callback: the simulated provider is asked nothing", prefix, query.Encode(), callback)
	}
	to := b.location(ctx, callback.RequestURI())
	if to.Path != "/login" || to.Query().Get("pending") != string(sessioninfo.PendingMFA) {
		return to
	}

	return a.confirmAddress(ctx, b, to, query.Get("as"))
}

// page reads the development sign-in page of the registration under prefix, failing
// unless the login route answers it.
func (b *browser) page(ctx context.Context, prefix string) string {
	b.t.Helper()

	status, body := b.do(ctx, http.MethodGet, prefix+"/login?returnUrl=%2Fhome", nil)
	if status != http.StatusOK || !strings.Contains(string(body), "<form method=\"get\">") {
		b.t.Fatalf("GET %s/login = %d, want 200 and the development sign-in page: %s", prefix, status, body)
	}

	return string(body)
}

// signedInAs answers who b is signed in as, "" when nobody.
func (b *browser) signedInAs(ctx context.Context) string {
	b.t.Helper()

	if status, _ := b.do(ctx, http.MethodGet, "/whoami", nil); status != http.StatusOK {
		return ""
	}

	return b.view(ctx).Username
}

// carry copies the remembered ticks from holds for path into b, set for every path of
// b's host: a browser that sends them everywhere.
func (b *browser) carry(from *browser, path string) {
	var carried []*http.Cookie
	for _, c := range from.client.Jar.Cookies(from.base.ResolveReference(&url.URL{Path: path})) {
		if isTicksCookie(c.Name) {
			carried = append(carried, &http.Cookie{Name: c.Name, Value: c.Value, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
		}
	}
	if len(carried) == 0 {
		b.t.Fatalf("the browser holds no remembered ticks for %s", path)
	}
	b.client.Jar.SetCookies(b.base, carried)
}

// sections splits a page into what it shows under each list's heading, in the page's
// order: the first list, the list of accounts with no password, and the list of
// password accounts no link signs in, each "" where the page leaves it out. The field
// for someone else ends the last.
func sections(t *testing.T, page, label string) (first, noPassword, second string) {
	t.Helper()

	_, rest, found := strings.Cut(page, pageSignedIn+label)
	if !found {
		t.Fatalf("the page has no heading %q: %s", pageSignedIn+label, page)
	}
	rest, _, _ = strings.Cut(rest, "Someone else")
	rest, second, _ = strings.Cut(rest, pageNotSignedIn)
	first, noPassword, _ = strings.Cut(rest, pageNoPassword)

	return first, noPassword, second
}

// personButton is the button that signs a person in, as the page writes it.
func personButton(username string) string {
	return `name="as" value="` + username + `"`
}

func TestDevelopmentSignIn(t *testing.T) {
	t.Parallel()

	t.Run(postgresBackend.name, func(t *testing.T) {
		t.Parallel()
		runDevelopmentSignIn(t, postgresBackend)
	})
	t.Run(spannerBackend.name, func(t *testing.T) {
		t.Parallel()
		runDevelopmentSignIn(t, spannerBackend)
	})
}

// TestDevelopmentSignIn_noVariable sets the variables that once named the simulated
// person and roles, and shows that nothing reads them: the login route answers the page,
// and the address's person is the one signed in. It sets the process's environment, so
// it runs alone, and on each backend in turn.
func TestDevelopmentSignIn_noVariable(t *testing.T) {
	t.Run(postgresBackend.name, func(t *testing.T) {
		for name, value := range oldVariables {
			t.Setenv(name, value)
		}
		developmentNoVariable(t.Context(), t, newDevelopmentApp(t.Context(), t, postgresBackend))
	})
	t.Run(spannerBackend.name, func(t *testing.T) {
		for name, value := range oldVariables {
			t.Setenv(name, value)
		}
		developmentNoVariable(t.Context(), t, newDevelopmentApp(t.Context(), t, spannerBackend))
	})
}

// oldVariables are the variables that once named the simulated person and roles, each
// set to a person or a role the scenario's address does not name.
var oldVariables = map[string]string{
	"APP_USERNAME":        mia,
	"APP_GOOGLE_USERNAME": mia,
	"APP_ROLES":           "Dispatcher",
}

// developmentNoVariable: with the variables set, Google's route answers the page, and
// as=dana signs in Dana.
func developmentNoVariable[Tx any](ctx context.Context, t *testing.T, a *developmentApp[Tx]) {
	b := a.browser(t)
	b.prime(ctx)
	b.page(ctx, "/google")
	if to := a.signInThrough(ctx, b, "/google", url.Values{"as": {dana}}); to.Path != "/home" || b.signedInAs(ctx) != dana {
		t.Errorf("as=dana on Google with the variables naming mia ended at %s signed in as %q, want dana", to, b.signedInAs(ctx))
	}
}

func runDevelopmentSignIn[Tx any](t *testing.T, be backend[Tx]) {
	tests := []struct {
		name string
		run  func(ctx context.Context, t *testing.T, a *developmentApp[Tx])
	}{
		{name: "each page lists its own people, then the password accounts of no provider, and the Persona page the accounts with no password apart, in the page's words", run: developmentPageLists[Tx]},
		{name: "a disabled account is listed as disabled, and picking it is refused as its real sign-in is", run: developmentDisabledAccount[Tx]},
		{name: "any name is signed in by the rules a real sign-in passes", run: developmentAnyName[Tx]},
		{name: "a password account picked on a page is held for its password, and then listed first", run: developmentSecondList[Tx]},
		{name: "on the page of a provider whose names are the application's own, one click signs in an account with no password", run: developmentSeededProvider[Tx]},
		{name: "on a registration whose roles are the application's, roles are not read and nothing is remembered", run: developmentAppRolesIgnored[Tx]},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx := t.Context()
			tt.run(ctx, t, newDevelopmentApp(ctx, t, be))
		})
	}
	t.Run("a method whose configuration sets a verifier of another type goes to its provider", func(t *testing.T) {
		t.Parallel()
		developmentOwnVerifier(t.Context(), t, be)
	})
	t.Run("where the directory gives the roles, the person holds the roles ticked or named, and the page remembers them", func(t *testing.T) {
		t.Parallel()
		developmentDirectoryRoles(t.Context(), t, be)
	})
	t.Run("on an Auth with no password method, an account that holds a password all the same is listed as one with none", func(t *testing.T) {
		t.Parallel()
		developmentHashWithoutPasswordMethod(t.Context(), t, be)
	})
}

// developmentPageLists: Google's page shows its own person under the first heading, the
// password account no link signs in under the second with its line, the Microsoft person
// nowhere, and the field for someone else; Microsoft's page mirrors it; a page whose
// first list is empty says so; and no page of a registration whose roles are the
// application's shows boxes. The account with no password and no link is on neither of
// those pages. On the Persona page, whose provider's names are the application's own, it
// is under a heading of its own between the first and the second, with its line, and the
// password account is under the second; that heading is on no other page.
func developmentPageLists[Tx any](ctx context.Context, t *testing.T, a *developmentApp[Tx]) {
	b := a.browser(t)
	b.prime(ctx)

	googlePage := b.page(ctx, "/google")
	for _, words := range []string{
		"<title>Sign in with Google</title>", "<h1>Sign in with Google</h1>",
		"Development build: Google is not asked. Pick who to sign in as.",
		"Picking one links them to Google. As on a real first Google sign-in, they confirm with their password first.",
		"Someone else", `<input id="someone" type="text" name="as"`, `<input type="hidden" name="returnUrl" value="/home">`,
	} {
		if !strings.Contains(googlePage, words) {
			t.Errorf("Google's page does not say %q:\n%s", words, googlePage)
		}
	}
	if strings.Contains(googlePage, pageRoles) || strings.Contains(googlePage, `name="roles"`) {
		t.Errorf("Google's page shows role boxes, want none: its roles are the application's\n%s", googlePage)
	}
	first, _, second := sections(t, googlePage, "Google")
	if !strings.Contains(first, personButton(dana)) || !strings.Contains(first, "Dana Reyes") || !strings.Contains(first, dana) {
		t.Errorf("Google's first list does not hold dana, her name and her address: %s", first)
	}
	if !strings.Contains(second, personButton(pat)) {
		t.Errorf("Google's second list does not hold pat, who holds a password and no link: %s", second)
	}
	if strings.Contains(googlePage, personButton(mia)) {
		t.Errorf("Google's page lists mia, who signs in with Microsoft alone")
	}
	if strings.Contains(googlePage, personButton(hq)) {
		t.Errorf("Google's page lists hq, which holds no password and no link: on this page it is reached by typing its name")
	}
	if strings.Contains(googlePage, pageNoPassword) {
		t.Errorf("Google's page shows the heading %q, want it on the Persona page alone", pageNoPassword)
	}

	entraPage := b.page(ctx, "/entra")
	first, _, second = sections(t, entraPage, "Microsoft")
	if !strings.Contains(entraPage, "<h1>Sign in with Microsoft</h1>") || !strings.Contains(first, personButton(mia)) {
		t.Errorf("Microsoft's page does not hold mia under its first heading:\n%s", entraPage)
	}
	if !strings.Contains(second, personButton(pat)) {
		t.Errorf("Microsoft's second list does not hold pat, who holds a password and no link: %s", second)
	}
	if strings.Contains(entraPage, personButton(dana)) {
		t.Errorf("Microsoft's page lists dana, who signs in with Google alone")
	}
	if strings.Contains(entraPage, personButton(hq)) {
		t.Errorf("Microsoft's page lists hq, which holds no password and no link: on this page it is reached by typing its name")
	}
	if strings.Contains(entraPage, pageNoPassword) {
		t.Errorf("Microsoft's page shows the heading %q, want it on the Persona page alone", pageNoPassword)
	}

	personaPage := b.page(ctx, "/persona")
	for _, words := range []string{
		"Nobody has signed in with Persona yet.",
		"<h2>" + pageNoPassword + "</h2>",
		"They have not signed in through any provider either. Picking one signs them in at once and links them to Persona, as picking a persona does in a test environment.",
		"Picking one links them to Persona. As on a real first Persona sign-in, they confirm with their password first.",
	} {
		if !strings.Contains(personaPage, words) {
			t.Errorf("the Persona page does not say %q:\n%s", words, personaPage)
		}
	}
	_, noPassword, second := sections(t, personaPage, "Persona")
	if !strings.Contains(noPassword, personButton(hq)) || strings.Contains(second, personButton(hq)) {
		t.Errorf("the Persona page lists hq under %q and %q, want the list of accounts with no password alone", noPassword, second)
	}
	if !strings.Contains(second, personButton(pat)) || strings.Contains(noPassword, personButton(pat)) {
		t.Errorf("the Persona page lists pat under %q and %q, want the second list alone", noPassword, second)
	}
}

// developmentDisabledAccount: a disabled account keeps its place in its list, in the
// first as in the list of accounts with no password, with the word "disabled" on its
// button, and an account that is not disabled carries no such word; picking the
// disabled account goes on to the callback, which refuses it as its real sign-in is
// refused, and signs nobody in.
func developmentDisabledAccount[Tx any](ctx context.Context, t *testing.T, a *developmentApp[Tx]) {
	a.db.disableUser(ctx, t, a.userID(ctx, t, dana))
	a.db.disableUser(ctx, t, a.userID(ctx, t, hq))
	b := a.browser(t)
	b.prime(ctx)

	first, _, second := sections(t, b.page(ctx, "/google"), "Google")
	if words := buttonWords(first, dana); !strings.HasSuffix(words, " · disabled</span>") {
		t.Errorf("the button of dana, who is disabled, in Google's first list shows %q, want it to end with the word disabled", words)
	}
	if words := buttonWords(second, pat); words == "" || strings.Contains(words, "disabled") {
		t.Errorf("the button of pat, who is not disabled, in Google's second list shows %q, want a button without the word disabled", words)
	}
	if _, noPassword, _ := sections(t, b.page(ctx, "/persona"), "Persona"); !strings.HasSuffix(buttonWords(noPassword, hq), " · disabled</span>") {
		t.Errorf("the button of hq, which is disabled, in the Persona page's list of accounts with no password shows %q, want it to end with the word disabled", buttonWords(noPassword, hq))
	}

	to := a.signInThrough(ctx, b, "/google", url.Values{"as": {dana}})
	if to.Path != "/login" || to.Query().Get("code") != string(sessioninfo.RefusedUserDisabled) {
		t.Errorf("picking dana, who is disabled, ended at %s, want the login page with the code %s", to, sessioninfo.RefusedUserDisabled)
	}
	if got := b.signedInAs(ctx); got != "" {
		t.Errorf("picking dana, who is disabled, signed in %q, want nobody", got)
	}
}

// buttonWords is what a list shows on the button of the person, "" where the list
// holds no such button.
func buttonWords(list, username string) string {
	_, rest, found := strings.Cut(list, personButton(username))
	if !found {
		return ""
	}
	words, _, _ := strings.Cut(rest, "</button>")

	return words
}

// developmentAnyName: a listed person ends signed in as that person; a name nobody has
// goes on to the callback, where the invite-only rule refuses it; the Microsoft person
// on Google's route is not refused by the page but by the core's rule at the callback;
// of two names the first that is not empty counts; and an address whose names are all
// empty answers the page again.
func developmentAnyName[Tx any](ctx context.Context, t *testing.T, a *developmentApp[Tx]) {
	b := a.browser(t)
	b.prime(ctx)
	if to := a.signInThrough(ctx, b, "/google", url.Values{"as": {dana}}); to.Path != "/home" || b.signedInAs(ctx) != dana {
		t.Errorf("as=%s on Google ended at %s signed in as %q, want /home as dana", dana, to, b.signedInAs(ctx))
	}

	stranger := a.browser(t)
	stranger.prime(ctx)
	if to := a.signInThrough(ctx, stranger, "/google", url.Values{"as": {"nobody@lakeside.edu"}}); to.Path != "/login" || to.Query().Get("code") != string(sessioninfo.RefusedNotInvited) {
		t.Errorf("as= a name nobody has on invite-only Google ended at %s, want the login page with %s", to, sessioninfo.RefusedNotInvited)
	}
	if stranger.signedInAs(ctx) != "" || a.db.hasUser(ctx, t, "nobody@lakeside.edu") {
		t.Errorf("the refused stranger is signed in or has an account")
	}

	// The Microsoft person on Google's route: the page refuses nobody, and the callback
	// answers by the core's rule for an identity that resolves to an account holding a
	// password, which is held until the password is entered (PendingConfirmation), as a
	// real first Google sign-in of hers is.
	other := a.browser(t)
	other.prime(ctx)
	if to := a.signInThrough(ctx, other, "/google", url.Values{"as": {mia}}); to.Path != "/login" || to.Query().Get("pending") != string(sessioninfo.PendingConfirmation) {
		t.Errorf("as=%s, who signs in with Microsoft, on Google ended at %s, want the login page holding the sign-in for her password", mia, to)
	}
	if other.signedInAs(ctx) != "" {
		t.Errorf("the Microsoft person is signed in through Google before entering her password")
	}

	two := a.browser(t)
	two.prime(ctx)
	if to := a.signInThrough(ctx, two, "/entra", url.Values{"as": {" ", mia, dana}}); to.Path != "/home" || two.signedInAs(ctx) != mia {
		t.Errorf("as= empty, then mia, then dana on Microsoft ended at %s signed in as %q, want mia: the first name that is not empty", to, two.signedInAs(ctx))
	}

	empty := a.browser(t)
	empty.prime(ctx)
	if status, body := empty.do(ctx, http.MethodGet, "/google/login?as=&as=+&returnUrl=%2Fhome", nil); status != http.StatusOK || !strings.Contains(string(body), "Sign in with Google") {
		t.Errorf("an address whose names are empty = %d, want the page again: %s", status, body)
	}
}

// developmentSecondList: the password account picked on Google's page is held for its
// password; once confirmed it is signed in, Google's page lists it first, and
// Microsoft's page lists it nowhere. With no password account left that no link signs
// in, neither page shows the second heading or its line.
func developmentSecondList[Tx any](ctx context.Context, t *testing.T, a *developmentApp[Tx]) {
	b := a.browser(t)
	b.prime(ctx)
	held := a.signInThrough(ctx, b, "/google", url.Values{"as": {pat}})
	if held.Path != "/login" || held.Query().Get("pending") != string(sessioninfo.PendingConfirmation) {
		t.Fatalf("as=%s on Google ended at %s, want the login page holding the sign-in for the password", pat, held)
	}
	if b.signedInAs(ctx) != "" {
		t.Fatalf("pat is signed in before confirming the password")
	}
	b.expect(ctx, http.StatusOK, http.MethodPost, "/pending/confirm", map[string]string{"password": seedPassword})
	if b.signedInAs(ctx) != pat {
		t.Fatalf("after the password pat is signed in as %q, want pat", b.signedInAs(ctx))
	}

	look := a.browser(t)
	look.prime(ctx)
	googlePage, entraPage := look.page(ctx, "/google"), look.page(ctx, "/entra")
	if first, _, second := sections(t, googlePage, "Google"); !strings.Contains(first, personButton(pat)) || strings.Contains(second, personButton(pat)) {
		t.Errorf("after pat's Google sign-in Google's page lists pat under %q and %q, want the first list alone", first, second)
	}
	if strings.Contains(entraPage, personButton(pat)) {
		t.Errorf("after pat's Google sign-in Microsoft's page lists pat, want nowhere")
	}
	for label, page := range map[string]string{"Google": googlePage, "Microsoft": entraPage} {
		if strings.Contains(page, pageNotSignedIn) || strings.Contains(page, "they confirm with their password first") {
			t.Errorf("after pat's Google sign-in %s's page shows the heading %q or its line, want both left out: no password account is left that no link signs in\n%s", label, pageNotSignedIn, page)
		}
	}
}

// developmentSeededProvider: on the registration whose provider's names are the
// application's own, as= the account with no password ends at the callback signed in,
// with no hold, and the page then lists it first; with no account left that holds no
// password and no link, the page shows that list's heading and line no more.
func developmentSeededProvider[Tx any](ctx context.Context, t *testing.T, a *developmentApp[Tx]) {
	b := a.browser(t)
	b.prime(ctx)
	if to := a.signInThrough(ctx, b, "/persona", url.Values{"as": {hq}}); to.Path != "/home" || b.signedInAs(ctx) != hq {
		t.Fatalf("as=%s on the Persona route ended at %s signed in as %q, want /home as hq with no hold", hq, to, b.signedInAs(ctx))
	}
	personaPage := b.page(ctx, "/persona")
	if first, _, _ := sections(t, personaPage, "Persona"); !strings.Contains(first, personButton(hq)) {
		t.Errorf("after hq's sign-in the Persona page does not list hq first: %s", first)
	}
	if strings.Contains(personaPage, pageNoPassword) || strings.Contains(personaPage, "Picking one signs them in at once") {
		t.Errorf("after hq's sign-in the Persona page shows the heading %q or its line, want both left out: nobody is left in that list\n%s", pageNoPassword, personaPage)
	}
}

// developmentAppRolesIgnored: on Google's route, whose roles are the application's,
// roles= is not read and no remembered ticks are written.
func developmentAppRolesIgnored[Tx any](ctx context.Context, t *testing.T, a *developmentApp[Tx]) {
	b := a.browser(t)
	b.prime(ctx)
	if to := a.signInThrough(ctx, b, "/google", url.Values{"as": {dana}, "roles": {"Dispatcher"}}); to.Path != "/home" || b.signedInAs(ctx) != dana {
		t.Fatalf("as=dana with roles on Google ended at %s, want dana signed in: the roles are not read", to)
	}
	if names := b.cookieNames("/google/login"); slices.ContainsFunc(names, isTicksCookie) {
		t.Errorf("Google's route wrote %v, want no remembered ticks", names)
	}
}

// developmentOwnVerifier: under the tag, a Google registration whose configuration sets
// a verifier of another type goes to its Begin whatever the address holds, and shows no
// page.
func developmentOwnVerifier[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	h := &hooks[Tx]{rows: be.rows}
	_, store := be.newStore(ctx, t)
	auth, err := session.NewAuth[appSessionData, appUserData](withCustomData(t, store, h), cookieKey, session.NoSuperAdministrators(),
		session.MailSettings{Sender: &mail.Recorder{}, Application: "Lakeside", LoginURL: "https://app.example/login"})
	if err != nil {
		t.Fatalf("session.NewAuth() error = %v", err)
	}
	workspace := google.SignIn[Tx](auth, "google", nil, &google.Config{
		RoleSync: google.DisableRoleSync(), Workspaces: google.Workspace("lakeside", developmentDomain), Authenticator: ownGoogle{},
	})
	r := chi.NewRouter()
	mountAuth(r, auth, func(r chi.Router) {
		r.Get("/google/login", workspace.Login())
	})
	b := newBrowser(t, developmentServer(t, r))
	b.prime(ctx)

	for _, query := range []string{"returnUrl=%2Fhome", "as=dana&returnUrl=%2Fhome"} {
		if to := b.location(ctx, "/google/login?"+query); to.String() != ownGoogleAuthorize {
			t.Errorf("GET /google/login?%s sent the browser to %s, want the configured verifier's provider", query, to)
		}
	}
}

// ownGoogleAuthorize is where the configured verifier sends the browser.
const ownGoogleAuthorize = "https://accounts.example/authorize"

// ownGoogle is a verifier an application or a test sets in the Google method's
// configuration: it asks its own provider in every build.
type ownGoogle struct{}

func (ownGoogle) AuthCodeURL(context.Context, http.ResponseWriter, string, signin.LoginOptions) (string, error) {
	return ownGoogleAuthorize, nil
}

func (ownGoogle) Verify(context.Context, http.ResponseWriter, *http.Request, any) (returnURL, accessToken string, err error) {
	return "", "", sessioninfo.NewLoginRefusal(sessioninfo.RefusedNoOIDCCookie, nil)
}

func (ownGoogle) LoginURL() string {
	return "/login"
}

// developmentDirectoryRoles runs the cases of a registration whose directory gives the
// roles, on the second Auth: the page's boxes, the roles a pick leaves the person
// holding, and the remembered ticks; a third Auth over the same store, with a
// registration of another name, shows that one registration's ticks tick nothing of
// another's.
func developmentDirectoryRoles[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	db, store := be.newStore(ctx, t)
	roles := newMemoryRoles()
	lakeside := newDirectoryRolesApp(ctx, t, be, db, store, roles, "entra")
	riverside := newDirectoryRolesApp(ctx, t, be, db, store, roles, "riverside")

	b := lakeside.browser(t)
	b.prime(ctx)
	every := []string{"Dispatcher", "Pilot", string(accesstypes.SuperAdministrator)}
	if got := ticked(t, b.page(ctx, "/entra")); !slices.Equal(got.boxes, every) || !slices.Equal(got.ticked, every) {
		t.Errorf("the first page has boxes %v ticked %v, want one box for each role, all ticked", got.boxes, got.ticked)
	}

	if to := lakeside.signInThrough(ctx, b, "/entra", url.Values{"as": {"ada@lakeside.edu"}, "roles": {"Dispatcher"}}); to.Path != "/home" || b.signedInAs(ctx) != "ada@lakeside.edu" {
		t.Fatalf("as=ada&roles=Dispatcher ended at %s signed in as %q, want ada at /home", to, b.signedInAs(ctx))
	}
	if held := roles.held(lakeside.userID(ctx, t, "ada@lakeside.edu")); !slices.Equal(held, []string{"Dispatcher"}) {
		t.Errorf("ada holds %v, want Dispatcher and nothing else", held)
	}
	if got := ticked(t, b.page(ctx, "/entra")); !slices.Equal(got.boxes, every) || !slices.Equal(got.ticked, []string{"Dispatcher"}) {
		t.Errorf("the page after roles=Dispatcher has boxes %v ticked %v, want Dispatcher alone ticked", got.boxes, got.ticked)
	}
	if first, _, _ := sections(t, b.page(ctx, "/entra"), "Microsoft"); !strings.Contains(first, personButton("ada@lakeside.edu")) {
		t.Errorf("after her sign-in the page does not list ada first: %s", first)
	}

	for name, query := range map[string]url.Values{
		"bea@lakeside.edu": {"as": {"bea@lakeside.edu"}, "roles": {"Dispatcher,Pilot"}},
		"cy@lakeside.edu":  {"as": {"cy@lakeside.edu"}, "roles": {"Dispatcher", " Pilot ", ""}},
	} {
		c := lakeside.browser(t)
		c.prime(ctx)
		if to := lakeside.signInThrough(ctx, c, "/entra", query); to.Path != "/home" {
			t.Fatalf("%s ended at %s, want /home", query.Encode(), to)
		}
		if held := roles.held(lakeside.userID(ctx, t, name)); !slices.Equal(held, []string{"Dispatcher", "Pilot"}) {
			t.Errorf("%s holds %v after %s, want Dispatcher and Pilot: one list with commas and two values are the same", name, held, query.Encode())
		}
	}

	none := lakeside.browser(t)
	none.prime(ctx)
	if to := lakeside.signInThrough(ctx, none, "/entra", url.Values{"as": {"dee@lakeside.edu"}}); to.Path != "/login" || to.Query().Get("code") != string(sessioninfo.RefusedNoRoles) {
		t.Errorf("as=dee with no roles ended at %s, want the login page with %s", to, sessioninfo.RefusedNoRoles)
	}
	if lakeside.db.hasUser(ctx, t, "dee@lakeside.edu") {
		t.Errorf("the refusal of a person with no roles wrote an account")
	}
	if got := ticked(t, none.page(ctx, "/entra")); !slices.Equal(got.boxes, every) || len(got.ticked) != 0 {
		t.Errorf("the page after a pick with no role has boxes %v ticked %v, want no box ticked: remembered as none", got.boxes, got.ticked)
	}

	ghost := lakeside.browser(t)
	ghost.prime(ctx)
	lakeside.signInThrough(ctx, ghost, "/entra", url.Values{"as": {"eli@lakeside.edu"}, "roles": {"Ghost,pilot"}})
	if got := ticked(t, ghost.page(ctx, "/entra")); !slices.Equal(got.boxes, every) || !slices.Equal(got.ticked, []string{"Pilot"}) {
		t.Errorf("the page after roles=Ghost,pilot has boxes %v ticked %v, want no Ghost box and Pilot ticked", got.boxes, got.ticked)
	}

	elsewhere := riverside.browser(t)
	elsewhere.prime(ctx)
	elsewhere.carry(b, "/entra/login")
	if got := ticked(t, elsewhere.page(ctx, "/riverside")); !slices.Equal(got.ticked, every) {
		t.Errorf("another registration's page, its browser carrying the entra registration's ticks everywhere, has %v ticked, want all: one registration's ticks are its own", got.ticked)
	}
}

// developmentHashWithoutPasswordMethod: on an Auth that registers no password method, a
// password an account still holds counts for nothing at a sign-in, which decides the
// account as one with none, so the page of a registration whose provider's names are not
// the application's own lists it nowhere and shows no second heading. It runs on the
// second Auth, which registers no password method. The other half, that the page of a
// registration declaring SeededUsers lists it under the heading of accounts with no
// password, is not run: no Auth of the fixture holds such a registration without a
// password method.
func developmentHashWithoutPasswordMethod[Tx any](ctx context.Context, t *testing.T, be backend[Tx]) {
	db, store := be.newStore(ctx, t)
	a := newDirectoryRolesApp(ctx, t, be, db, store, newMemoryRoles(), "entra")
	const held = "hold@lakeside.edu"
	a.seed(ctx, t, held)
	b := a.browser(t)
	b.prime(ctx)

	page := b.page(ctx, "/entra")
	if strings.Contains(page, personButton(held)) {
		t.Errorf("the page lists %s, who holds a password on an Auth with no password method: no sign-in asks for it, so it is listed as one with none, and on this page nowhere\n%s", held, page)
	}
	if strings.Contains(page, pageNotSignedIn) {
		t.Errorf("the page shows the heading %q, want it left out: nobody on it holds a password a sign-in asks for\n%s", pageNotSignedIn, page)
	}
}

// directoryRolesApp is the second Auth: one Microsoft registration under name whose
// directory gives the roles, open to sign-up, over store.
type directoryRolesApp[Tx any] struct {
	*developmentApp[Tx]
}

func newDirectoryRolesApp[Tx any](
	ctx context.Context, t *testing.T, be backend[Tx], db appDB, store *sessionstorage.Auth[Tx], roles *memoryRoles, name string,
) *directoryRolesApp[Tx] {
	t.Helper()

	h := &hooks[Tx]{rows: be.rows}
	recorder := &mail.Recorder{}
	auth, err := session.NewAuth[appSessionData, appUserData](withCustomData(t, store, h), cookieKey, session.NoSuperAdministrators(),
		session.MailSettings{Sender: recorder, Application: "Lakeside", LoginURL: "https://app.example/login"})
	if err != nil {
		t.Fatalf("session.NewAuth() error = %v", err)
	}
	entra := azure.SignIn[Tx](auth, name, nil, &azure.Config{
		RoleSync: signin.RoleSync(roles), Authority: azure.DefaultAuthority, Tenants: azure.Tenant(developmentTenant),
		ClientID: name + "-client", ClientSecret: "secret", RedirectURL: "https://app.example/" + name + "/callback",
	})
	r := chi.NewRouter()
	mountAuth(r, auth, func(r chi.Router) {
		r.Get("/"+name+"/login", entra.Login())
		r.Get("/"+name+"/callback", entra.Callback())
		r.Get("/methods", auth.Methods(&session.MethodList{
			Methods: []session.AdvertisedMethod{{Name: name, Label: "Microsoft", Path: "/" + name + "/login"}},
			Pending: session.PendingRoutes{
				Status: "/pending", Confirm: "/pending/confirm", Cancel: "/pending/cancel",
				SendCode: "/pending/code/send", VerifyCode: "/pending/code/verify", EnrollEmail: "/pending/email",
			},
		}))
	})
	a := &directoryRolesApp[Tx]{developmentApp: &developmentApp[Tx]{
		authApp: &authApp[Tx]{db: db, rows: be.rows, server: developmentServer(t, r), api: auth.API(), hooks: h, mail: recorder, verified: store.VerifyUserEmail, setEmail: store.SetUserEmail},
		store:   store,
	}}
	openForSignUp(ctx, t, store, auth.API(), name)

	return a
}

// openForSignUp writes the row of a method an administrator opened to sign-up, for the
// audience its registration has, with no default role.
func openForSignUp[Tx any](ctx context.Context, t *testing.T, store *sessionstorage.Auth[Tx], api *session.AuthAPI[appSessionData, appUserData, Tx], name string) {
	t.Helper()

	for _, method := range api.SignInMethods() {
		if method.Name != name {
			continue
		}
		audience := method.Audience.Key()
		if err := store.SetSignInMethod(ctx, &sessionstorage.SignInMethod{Name: name, OpenSignUp: true, OpenedFor: &audience}, nil); err != nil {
			t.Fatalf("SetSignInMethod(%q) error = %v", name, err)
		}

		return
	}
	t.Fatalf("no sign-in method is registered under %q", name)
}

// pageBoxes are a page's role boxes, in its order, and the ones ticked.
type pageBoxes struct {
	boxes, ticked []string
}

// ticked reads a page's role boxes.
func ticked(t *testing.T, page string) pageBoxes {
	t.Helper()

	var got pageBoxes
	for _, box := range strings.Split(page, `<input type="checkbox" name="roles" value="`)[1:] {
		name, rest, _ := strings.Cut(box, `"`)
		got.boxes = append(got.boxes, name)
		if strings.HasPrefix(rest, " checked") {
			got.ticked = append(got.ticked, name)
		}
	}
	if !strings.Contains(page, pageRoles) || !strings.Contains(page, "Whoever signs in from this page holds the roles ticked here, and no others.") {
		t.Errorf("the page does not say what the boxes are:\n%s", page)
	}

	return got
}

// isTicksCookie reports whether name is a registration's remembered ticks.
func isTicksCookie(name string) bool {
	return strings.HasPrefix(name, "DEV-ROLES-")
}

// memoryRoles is the role store of a registration whose directory gives the roles: the
// application's roles, Dispatcher and the Super Administrator role in the global
// partition and Pilot in every tenant, and the memberships the sync writes.
type memoryRoles struct {
	mu      sync.Mutex
	catalog map[accesstypes.PolicyScope][]accesstypes.Role
	members map[accesstypes.User]accesstypes.RoleCollection
}

func newMemoryRoles() *memoryRoles {
	return &memoryRoles{
		catalog: map[accesstypes.PolicyScope][]accesstypes.Role{
			accesstypes.GlobalPolicyScope():      {accesstypes.SuperAdministrator, "Dispatcher"},
			accesstypes.EveryDomainPolicyScope(): {"Pilot"},
		},
		members: map[accesstypes.User]accesstypes.RoleCollection{},
	}
}

func (m *memoryRoles) UserRoles(_ context.Context, user accesstypes.User, _ ...accesstypes.PolicyScope) (accesstypes.RoleCollection, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	held := accesstypes.RoleCollection{}
	for scope, roles := range m.members[user] {
		held[scope] = slices.Clone(roles)
	}

	return held, nil
}

func (m *memoryRoles) TenantsAdministered(context.Context, accesstypes.User) ([]accesstypes.Domain, error) {
	return nil, nil
}

func (m *memoryRoles) ResolveRole(_ context.Context, scope accesstypes.PolicyScope, name string) (accesstypes.Role, bool, error) {
	for _, role := range m.catalog[scope] {
		if strings.EqualFold(string(role), name) {
			return role, true, nil
		}
	}

	return "", false, nil
}

func (m *memoryRoles) RoleNames(_ context.Context, scope accesstypes.PolicyScope) ([]accesstypes.Role, error) {
	return slices.Clone(m.catalog[scope]), nil
}

func (m *memoryRoles) AddUserRoles(_ context.Context, scope accesstypes.PolicyScope, user accesstypes.User, roles ...accesstypes.Role) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.members[user] == nil {
		m.members[user] = accesstypes.RoleCollection{}
	}
	m.members[user][scope] = append(m.members[user][scope], roles...)

	return nil
}

func (m *memoryRoles) DeleteUserRoles(_ context.Context, scope accesstypes.PolicyScope, user accesstypes.User, roles ...accesstypes.Role) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.members[user][scope] = slices.DeleteFunc(m.members[user][scope], func(role accesstypes.Role) bool {
		return slices.Contains(roles, role)
	})

	return nil
}

// held is every role the account holds, by name, sorted: the sync names a person by
// their account's id.
func (m *memoryRoles) held(user impulse.UUID) []string {
	m.mu.Lock()
	defer m.mu.Unlock()

	var names []string
	for _, roles := range m.members[accesstypes.User(user.String())] {
		for _, role := range roles {
			names = append(names, string(role))
		}
	}
	slices.Sort(names)

	return names
}
