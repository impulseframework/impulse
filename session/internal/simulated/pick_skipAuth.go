//go:build skipAuth

package simulated

import (
	"context"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/session/cookie"
)

// The two values a pick adds to a registration's state cookie, beside the return
// address: the person, and the roles as a list.
const (
	PersonKey cookie.Key = "simulatedPerson"
	RolesKey  cookie.Key = "simulatedRoles"
)

// pickKey is the key a pick rides under in a request's context, from the login route to
// the method's Begin.
type pickKey struct{}

// WithPick returns ctx carrying pick: the login route hands it to the method's Begin,
// whose simulated verifier writes it into the state cookie.
func WithPick(ctx context.Context, pick Pick) context.Context {
	return context.WithValue(ctx, pickKey{}, pick)
}

// Pick is who the development build signs in through a simulated provider, as the login
// route's address named them: the person (as=), whom the simulated verifier presents as
// the provider's answer, and, on a registration whose directory gives the roles, the
// roles (roles=), which stand in for the directory's. Roles is nil where the address
// named none, and on a registration whose roles the application gives.
type Pick struct {
	Person string
	Roles  []string
}

// PickFrom returns the pick ctx carries, and false where it carries none: a login that
// did not come through the development login route's hook.
func PickFrom(ctx context.Context) (Pick, bool) {
	pick, ok := ctx.Value(pickKey{}).(Pick)

	return pick, ok
}

// PickIn reads the pick a state cookie's values hold (WriteTo), and false where they
// hold no person: a cookie written by no pick, which the simulated verifiers refuse as
// a missing state cookie is refused.
func PickIn(values *cookie.Values) (Pick, bool) {
	person, err := values.GetString(PersonKey)
	if err != nil || person == "" {
		return Pick{}, false
	}
	var roles []string
	if err := values.Get(RolesKey, &roles); err != nil {
		return Pick{}, false
	}

	return Pick{Person: person, Roles: roles}, true
}

// WriteTo adds the pick's two values to a state cookie's values.
func (p Pick) WriteTo(values *cookie.Values) error {
	values.SetString(PersonKey, p.Person)
	if err := values.Set(RolesKey, p.Roles); err != nil {
		return errors.Wrap(err, "cookie.Values.Set()")
	}

	return nil
}
