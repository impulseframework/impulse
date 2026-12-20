// Package simulated is the development build's simulated sign-in: under the skipAuth
// build tag the Azure and Google methods contact no provider and take who signed in,
// and which roles they hold, from the environment. The package holds the one rule both
// methods read the environment by, under that build tag, and Enabled, which says in
// every build whether the build carries the simulated sign-in, so the session library
// can refuse it on Cloud Run.
package simulated
