// Package unregistered is a fixture that does not compile, on purpose: the Methods an
// auth's generated opening declares for a password method and a Google registration
// (google), as the template writes them, and an auth's settings that register the
// password method alone. TestIdentityOpen_anUnregisteredMethodDoesNotCompile holds the
// declaration to the template and the compiler's refusal of the settings.
package unregistered

import (
	"cloud.google.com/go/spanner"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/session"
)

// Session is the auth's session manager, as the opening declares it.
type Session = session.Auth[session.NoCustomData, session.NoCustomData, *spanner.ReadWriteTransaction]

// Methods registers the sign-in methods the generate program declares for the auth,
// one method of the application's for each, named for the registration
// (Register<Pascal of its name>): the opening calls them in the order declared.
type Methods interface {
	RegisterPassword(authSession *Session, engine *access.Client)
	RegisterGoogle(authSession *Session, engine *access.Client)
}

// Opening is the part of the opening's literal the settings are handed in.
type Opening struct {
	Methods Methods
}

// Settings are an auth's settings that register the password method alone.
type Settings struct{}

// RegisterPassword registers the password method.
func (*Settings) RegisterPassword(_ *Session, _ *access.Client) {}

// opening is the auth package's New handing its settings to the opening: refused, since
// the settings register no Google method.
var opening = Opening{Methods: &Settings{}}
