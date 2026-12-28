package session

import (
	"slices"
	"strings"

	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/signin"
)

// RegisteredMethod is one sign-in method registered on an Auth, as the code that
// registered it fixed it: what the page where an administrator opens a method to
// sign-up, or makes it invite only, lists beside the administrator's choice. The choice
// itself is no part of it: it is a row of the Auth's sign-in methods table
// (Tables.SignInMethods), keyed by Name.
type RegisteredMethod struct {
	// Name is the name the method is registered under on the Auth: "password", or the
	// application's name for an external registration ("google", "lakeside-entra"). It
	// is the key of the method's row of the sign-in methods table.
	Name string
	// Method is the method behind the registration (password, azure, google, oidc).
	Method sessioninfo.AuthMethod
	// Label is what the login page shows for the method, "" for a method the login
	// page does not offer.
	Label string
	// Audience is how wide the method is: the organizations it is limited to, or the
	// kind of account it admits. It is whom opening the method to sign-up admits.
	Audience signin.Audience
	// SyncsRoles reports a method whose directory writes the roles of the people it
	// signs in. Such a method has no choice to make: the directory says who holds a
	// role, a person it gives one is admitted, and one it gives none is refused.
	SyncsRoles bool
	// OwnRule reports a registration that carries an account rule of its own
	// (signin.AccountRule): the application's code decides who may sign in through it,
	// so an administrator neither opens it to sign-up nor makes it invite only.
	OwnRule bool
	// SeededUsers reports a registration that declares its provider's names the
	// application's own (signin.Registration.SeededUsers), as the persona provider of
	// the test environments is: a sign-in through it brings no organization's directory,
	// so a tenant its person founds takes none, as one founded with a password takes
	// none.
	SeededUsers bool
}

// SignInMethods lists the sign-in methods registered on the Auth, in the login page's
// order, then every other registration by name. It reads nothing: the answer is what
// the registrations fixed in code. It closes registration, as every read of the Auth's
// methods does.
func (p *AuthAPI[S, U, Tx]) SignInMethods() []RegisteredMethod {
	m := p.auth.registered()
	names := slices.Clone(m.offeredNames())
	for _, name := range slices.Sorted(mapKeys(m.registered)) {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	methods := make([]RegisteredMethod, 0, len(names))
	for _, name := range names {
		method := RegisteredMethod{Name: name, Method: sessioninfo.MethodPassword, Label: m.labels[name], Audience: passwordAudience()}
		if external, ok := m.external[name]; ok {
			method.Method, method.Audience, method.SyncsRoles, method.OwnRule = external.Name, m.audienceSaid(name), external.SyncRoles != nil, external.rule != nil
			method.SeededUsers = external.seededUsers
		}
		methods = append(methods, method)
	}

	return methods
}

// labelName is the name people read for the one organization of the external
// registration under name, where its method leaves the naming to the label
// (signin.Method.NamedByLabel) and the login page gives the registration one: the
// label, the words of its button. It is "" for every other registration, whose method's
// own names stand.
func (m *signInMethods[Tx]) labelName(name string) string {
	external, ok := m.external[name]
	if !ok || !external.NamedByLabel {
		return ""
	}

	return strings.TrimSpace(m.labels[name])
}

// audienceSaid is the audience of the external registration under name as people read
// it: the method's own, with its one organization said by the registration's label
// where the method leaves the naming to it (labelName). "Anyone with an account at
// Acme sign-in" then says the provider by the words of its button, and not by the key
// it is registered under. What the audience is compared by (signin.Audience.Key) is its
// identities, which the label does not touch.
func (m *signInMethods[Tx]) audienceSaid(name string) signin.Audience {
	audience := m.external[name].Audience
	if said := m.labelName(name); said != "" && len(audience.Organizations) == 1 {
		audience.Organizations = []string{said}
	}

	return audience
}

// identityEmailAddress is what identifies whom the password method admits, as an
// audience's key spells it: anyone who proves an email address.
const identityEmailAddress = "password:any-email-address"

// passwordAudience is how wide the password method is: a person signs up with a
// password by proving an email address, so it admits anyone who has one.
func passwordAudience() signin.Audience {
	return signin.Audience{Organizations: nil, Accounts: "an email address", Identities: []string{identityEmailAddress}}
}

// mapKeys yields the keys of a set of names.
func mapKeys(set map[string]bool) func(yield func(string) bool) {
	return func(yield func(string) bool) {
		for name := range set {
			if !yield(name) {
				return
			}
		}
	}
}
