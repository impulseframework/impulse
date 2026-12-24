// Package simulated is the development build's simulated sign-in: under the skipAuth
// build tag the Google, Microsoft and OpenID Connect methods contact no provider. A
// simulated provider's login route answers the development sign-in page, and the
// person who signs in, with the roles they hold where the directory gives the roles,
// is the one the login route's address names (as= and roles=), whether the page's
// form or a script sent it. Nothing is read from the environment.
//
// The package holds what the session package and the three methods share for it: the
// pick (the person and the roles an address named), its place in a request's context
// and its two values in the registration's state cookie, which exist under the tag
// alone; the mark a method carries when the verifier in use is its own simulated one
// (Mark), by which the login route knows the page may stand in front of it; and
// Enabled, which says in every build whether the build carries the simulated sign-in,
// so the session library can refuse it on Cloud Run.
package simulated
