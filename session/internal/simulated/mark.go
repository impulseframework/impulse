package simulated

// Mark is the mark of a sign-in method whose verifier is the development build's
// simulation of its provider (signin.Method.Simulated): the login route answers the
// development sign-in page in front of such a method, and in front of no other.
//
// The value has nothing exported in it, and the go command keeps this package to the
// session library's directory, so only the library can make a mark: a method an
// application builds carries the zero value, which is no mark. Google's, Microsoft's
// and the OpenID Connect method set it where the verifier in use is of their package's
// own type (Simulation), whether the registration built it or the method's
// configuration handed it in, since that type is the simulation in the skipAuth build.
// A verifier of any other type that an application or a test sets in the configuration
// leaves it unset, and the login route goes straight to that verifier.
//
// A value can still be copied by code that cannot name its type. An application that
// stood in for the Auth at the registration of one of these methods (a signin.Core of
// its own) would be handed the method the library built, mark and all, and could carry
// the mark over to a method of its own. The login route would then answer the
// development sign-in page in front of that method, but the person picked there rides in
// the request's context under a key only this package names, so that method's own Begin
// cannot read the pick, and its provider still decides who signs in.
type Mark struct {
	simulated bool
}

// Simulation returns the mark of a method whose verifier is its package's own: the mark
// in the skipAuth build, where that verifier is the simulation, and the zero value in
// every other build, where it asks the provider.
func Simulation() Mark {
	return Mark{simulated: Enabled}
}

// IsSimulated reports whether m marks a simulated method. The zero value does not.
func (m Mark) IsSimulated() bool {
	return m.simulated
}
