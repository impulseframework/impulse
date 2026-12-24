//go:build skipAuth

package session

import (
	"cmp"
	"context"
	"html/template"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/session/cookie"
	"github.com/impulseframework/impulse/session/internal/simulated"
	"github.com/impulseframework/impulse/session/internal/util"
	"github.com/impulseframework/impulse/session/signin"
	"github.com/impulseframework/impulse/tracer"
)

// The development sign-in page. In the skipAuth build a simulated provider's login route
// (a method carrying signin.Method.Simulated) takes the person who signs in, and on a
// registration whose directory gives the roles the roles they hold, from its own
// address: GET <login route>?as=<person>&roles=<role>,<role>&returnUrl=<path>. An
// address that names nobody answers this page, whose one form sends the same address.
// What follows the address is the sign-in a real provider's answer runs: the pick rides
// in the registration's state cookie to the callback (internal/simulated), and the
// callback signs in whoever it names by the rules a real sign-in passes.

// ticksCookiePrefix begins the name of a registration's remembered ticks: the prefix,
// the Auth's session cookie name and the registration's, as the state cookie is named
// (internalcookie.StateCookieName), so two Auths on one host keep theirs apart.
const ticksCookiePrefix = "DEV-ROLES-"

// ticksLifetime is how long the remembered ticks are kept.
const ticksLifetime = 365 * 24 * time.Hour

// developmentSignIn is the login route's hook before the method's Begin, on the
// registration named name. On a method the build simulates it reads the address: the
// person is the first as= that is not empty, trimmed, and with none it writes the
// development sign-in page and answers that it did. With a person it hands on ctx
// carrying the pick, for the simulated verifier to write into the state cookie. On a
// registration whose directory gives the roles (signin.Method.SyncRoles) the pick's
// roles are the roles= values, each a list with commas, trimmed, empty ones dropped,
// none where none is named, and the hook remembers them for the page's boxes (the
// ticks cookie); on any other registration roles= is not read. A method the build does
// not simulate (one the application builds, or one whose configuration sets a verifier
// of another type) is handed on untouched: it goes to its provider.
func (a *Auth[S, U, Tx]) developmentSignIn(ctx context.Context, w http.ResponseWriter, r *http.Request, name string, m *signin.Method) (next context.Context, answered bool, err error) {
	if !m.Simulated.IsSimulated() {
		return ctx, false, nil
	}
	query := r.URL.Query()
	person := firstNamed(query["as"])
	if person == "" {
		if err := a.writeDevelopmentPage(ctx, w, r, name, m); err != nil {
			return ctx, false, err
		}

		return ctx, true, nil
	}
	var roles []string
	if m.SyncRoles != nil {
		roles = namedRoles(query["roles"])
		if err := a.rememberTicks(w, r, name, roles); err != nil {
			return ctx, false, err
		}
	}

	return simulated.WithPick(ctx, simulated.Pick{Person: person, Roles: roles}), false, nil
}

// writeDevelopmentPage writes the development sign-in page of the registration named
// name: its people in their lists (developmentPeople), the boxes of the roles its
// directory gives where it gives them, ticked as last left (rememberedTicks), and the
// field for someone else.
func (a *Auth[S, U, Tx]) writeDevelopmentPage(ctx context.Context, w http.ResponseWriter, r *http.Request, name string, m *signin.Method) error {
	ctx, span := tracer.Start(ctx)
	defer span.End()

	page := &developmentPage{
		Label:          cmp.Or(strings.TrimSpace(a.registered().labels[name]), name),
		ReturnURL:      r.URL.Query().Get("returnUrl"),
		DirectoryRoles: m.SyncRoles != nil,
	}
	if page.DirectoryRoles && m.ListRoles != nil {
		roles, err := m.ListRoles(ctx)
		if err != nil {
			return errors.Wrap(err, "signin.Method.ListRoles()")
		}
		ticked, remembered := a.rememberedTicks(r, name)
		for _, role := range roles {
			page.Roles = append(page.Roles, developmentRole{Name: string(role), Ticked: !remembered || ticked[util.LowerASCII(string(role))]})
		}
	}
	signedIn, noPassword, notSignedIn, err := a.developmentPeople(ctx, name)
	if err != nil {
		return err
	}
	page.SignedIn, page.NoPassword, page.NotSignedIn = signedIn, noPassword, notSignedIn

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := developmentPageTemplate.Execute(w, page); err != nil {
		return errors.Wrap(err, "template.Template.Execute()")
	}

	return nil
}

// developmentPeople lists the Auth's accounts as the development sign-in page of the
// registration named name places them, each by username: signedIn holds an account
// with a link that signs it in through this registration, and notSignedIn an account
// that holds a password and that no link signs in through any registration of the login
// page (signsInThrough). A password counts as a sign-in counts it: on an Auth that
// registers no password method, a password the account still holds counts for nothing
// (signinflow's asRegistered), so the account is listed as one with none. An account
// that holds no password and no such link is in noPassword on the page of a
// registration that declares its provider's names the application's own
// (signin.Registration.SeededUsers), and in no list on any other page. An account that
// signs in only through other registrations is in no list either. Either is reached by
// typing its name. A disabled account keeps its place, marked as disabled.
func (a *Auth[S, U, Tx]) developmentPeople(ctx context.Context, name string) (signedIn, noPassword, notSignedIn []developmentPerson, err error) {
	users, err := a.storage.Users(ctx)
	if err != nil {
		return nil, nil, nil, errors.Wrap(err, "sessionstorage.AuthStore.Users()")
	}
	methods := a.registered()
	var seeded bool
	if m, ok := methods.external[name]; ok {
		seeded = m.seededUsers
	}
	passwordMethod := methods.passwordRegistered()
	for _, user := range users {
		links, err := a.storage.IdentitiesByUser(ctx, user.ID)
		if err != nil {
			return nil, nil, nil, errors.Wrap(err, "sessionstorage.AuthStore.IdentitiesByUser()")
		}
		var here, anywhere bool
		for _, link := range links {
			through := a.signsInThrough(link.Method, link.Connection)
			here = here || slices.Contains(through, name)
			anywhere = anywhere || len(through) > 0
		}
		password := user.PasswordHash != nil && passwordMethod
		person := developmentPerson{Username: user.Username, Name: user.Username, Disabled: user.Disabled}
		if user.Name != nil && strings.TrimSpace(*user.Name) != "" {
			person.Name = *user.Name
		}
		if user.Email != nil {
			person.Address = *user.Email
		}
		switch {
		case here:
			signedIn = append(signedIn, person)
		case !anywhere && password:
			notSignedIn = append(notSignedIn, person)
		case !anywhere && seeded:
			noPassword = append(noPassword, person)
		}
	}

	return signedIn, noPassword, notSignedIn, nil
}

// rememberTicks writes the remembered ticks of the registration named name: the roles
// an address named, which may be none, kept a year in an HttpOnly cookie limited to the
// login route's path and encrypted by the Auth's own cookie key. It is trusted for
// nothing: it decides only which boxes the page starts ticked. It is written with
// http.SetCookie, since the cookie client's writes fix the path at "/".
func (a *Auth[S, U, Tx]) rememberTicks(w http.ResponseWriter, r *http.Request, name string, roles []string) error {
	values := cookie.NewValues()
	if err := values.Set(simulated.RolesKey, append([]string{}, roles...)); err != nil {
		return errors.Wrap(err, "cookie.Values.Set()")
	}
	cookieName := a.ticksCookieName(name)
	expires := time.Now().Add(ticksLifetime)
	// Secure is SecureCookie(), true in every build except the insecurecookie development
	// build, as on every other cookie the Auth writes.
	// nosemgrep: go.lang.security.audit.net.cookie-missing-secure.cookie-missing-secure
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    a.cookies.Cookie().Encrypt(cookieName, expires, values),
		Path:     r.URL.Path,
		Domain:   a.cookies.Domain,
		Expires:  expires,
		Secure:   cookie.SecureCookie(),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})

	return nil
}

// rememberedTicks reads the remembered ticks of the registration named name: the roles
// last named, by their names compared without regard to case, and whether the browser
// holds the cookie at all. A cookie that cannot be read counts as none.
func (a *Auth[S, U, Tx]) rememberedTicks(r *http.Request, name string) (ticked map[string]bool, remembered bool) {
	values, found, err := a.cookies.Cookie().Read(r, a.ticksCookieName(name))
	if err != nil || !found {
		return nil, false
	}
	var roles []string
	if err := values.Get(simulated.RolesKey, &roles); err != nil {
		return nil, false
	}
	ticked = make(map[string]bool, len(roles))
	for _, role := range roles {
		ticked[util.LowerASCII(role)] = true
	}

	return ticked, true
}

// ticksCookieName is the name of the remembered ticks of the registration named name:
// DEV-ROLES-<session cookie name>-<registration>.
func (a *Auth[S, U, Tx]) ticksCookieName(name string) string {
	return ticksCookiePrefix + a.cookies.CookieName + "-" + name
}

// firstNamed is the first of values that is not empty once trimmed, "" when none is.
func firstNamed(values []string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}

	return ""
}

// namedRoles reads the roles= values of an address: each may be a list with commas, and
// each name is trimmed, empty ones dropped. None named is none.
func namedRoles(values []string) []string {
	var roles []string
	for _, value := range values {
		for role := range strings.SplitSeq(value, ",") {
			if role = strings.TrimSpace(role); role != "" {
				roles = append(roles, role)
			}
		}
	}

	return roles
}

// developmentPage is what the development sign-in page shows.
type developmentPage struct {
	// Label is the registration's label, the words of its button, or its name where the
	// login page gives it none.
	Label string
	// ReturnURL is the address's returnUrl, already checked, which the form sends on.
	ReturnURL string
	// DirectoryRoles says the registration's directory gives the roles, so the page
	// shows the boxes of Roles.
	DirectoryRoles bool
	Roles          []developmentRole
	// SignedIn, NoPassword and NotSignedIn are the lists (developmentPeople), in the
	// page's order. NoPassword is empty except on the page of a registration whose
	// provider's names are the application's own.
	SignedIn    []developmentPerson
	NoPassword  []developmentPerson
	NotSignedIn []developmentPerson
}

// developmentRole is one box of the page: a role the directory gives, and whether it
// starts ticked.
type developmentRole struct {
	Name   string
	Ticked bool
}

// developmentPerson is one button of the page: the account's name (its username where
// it holds none), its username, which the button sends, its address, and whether the
// account is disabled. The button of a disabled account says so, and picking it is
// refused at the callback as its real sign-in is.
type developmentPerson struct {
	Username string
	Name     string
	Address  string
	Disabled bool
}

// developmentPageTemplate is the page, laid out and styled as the persona provider's
// picker. Its one form is sent with GET to the login route itself, so its fields are
// the address's. The first submit button has no name and is hidden from sight and from
// the keyboard: pressing Enter in the field submits with it, so the typed name is the
// only as= sent. The people come before the field, so a person's button pressed while a
// name is in the field sends the person's as= first, and the first one counts.
var developmentPageTemplate = template.Must(template.New("development-sign-in").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Sign in with {{.Label}}</title>
<style>
body { margin: 0; padding: 2rem 1rem; font: 16px/1.5 system-ui, sans-serif; background: #f6f5f2; color: #1c1b19; }
main { max-width: 36rem; margin: 0 auto; }
h1 { font-size: 1.5rem; margin: 0 0 .25rem; }
h2 { font-size: 1rem; margin: 1.75rem 0 .25rem; }
p { margin: 0 0 .75rem; color: #5c5955; }
p.where { margin: 0 0 1.5rem; }
button { font: inherit; cursor: pointer; }
button.person { display: block; width: 100%; text-align: left; margin: 0 0 .75rem; padding: .9rem 1rem; border: 1px solid #d6d2ca; border-radius: .5rem; background: #fff; }
button.person:hover { border-color: #1c1b19; }
button.person b { display: block; }
button.person span { color: #5c5955; font-size: .9rem; }
button.enter { position: absolute; width: 1px; height: 1px; margin: -1px; padding: 0; border: 0; overflow: hidden; clip: rect(0 0 0 0); }
label.role { display: block; margin: 0 0 .35rem; }
div.someone { display: flex; gap: .5rem; }
div.someone input { flex: 1; font: inherit; padding: .6rem .75rem; border: 1px solid #d6d2ca; border-radius: .5rem; }
div.someone button { padding: .6rem 1rem; border: 1px solid #1c1b19; border-radius: .5rem; background: #1c1b19; color: #fff; }
</style>
</head>
<body>
<main>
<h1>Sign in with {{.Label}}</h1>
<p class="where">Development build: {{.Label}} is not asked. Pick who to sign in as.</p>
<form method="get">
<button type="submit" class="enter" tabindex="-1" aria-hidden="true">Sign in</button>
<input type="hidden" name="returnUrl" value="{{.ReturnURL}}">
{{if .DirectoryRoles}}<h2>Roles the directory gives</h2>
<p>Whoever signs in from this page holds the roles ticked here, and no others.</p>
{{range .Roles}}<label class="role"><input type="checkbox" name="roles" value="{{.Name}}"{{if .Ticked}} checked{{end}}> {{.Name}}</label>
{{end}}{{end}}<h2>Have signed in with {{.Label}}</h2>
{{range .SignedIn}}<button type="submit" class="person" name="as" value="{{.Username}}"><b>{{.Name}}</b><span>{{.Username}}{{if .Address}} · {{.Address}}{{end}}
{{- if .Disabled}} · disabled{{end}}</span></button>
{{else}}<p>Nobody has signed in with {{.Label}} yet.</p>
{{end}}{{if .NoPassword}}<h2>Have no password</h2>
<p>They have not signed in through any provider either. Picking one signs them in at once and links them to {{.Label}}, as picking a persona does in a test environment.</p>
{{range .NoPassword}}<button type="submit" class="person" name="as" value="{{.Username}}"><b>{{.Name}}</b><span>{{.Username}}{{if .Address}} · {{.Address}}{{end}}
{{- if .Disabled}} · disabled{{end}}</span></button>
{{end}}{{end}}{{if .NotSignedIn}}<h2>Have not signed in through any provider</h2>
<p>Picking one links them to {{.Label}}. As on a real first {{.Label}} sign-in, they confirm with their password first.</p>
{{range .NotSignedIn}}<button type="submit" class="person" name="as" value="{{.Username}}"><b>{{.Name}}</b><span>{{.Username}}{{if .Address}} · {{.Address}}{{end}}
{{- if .Disabled}} · disabled{{end}}</span></button>
{{end}}{{end}}<h2><label for="someone">Someone else</label></h2>
<div class="someone"><input id="someone" type="text" name="as" autocomplete="off"><button type="submit">Sign in</button></div>
</form>
</main>
</body>
</html>
`))
