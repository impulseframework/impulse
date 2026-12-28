// Package personaresources declares the persona store's signing keys as a resource of the
// resource library, so the private key a row holds is sealed under the application secret
// by the generated create patch, opened by the generated OpenPrivateKey, and written again
// under the current version when a version of the secret is retired
// (resource.RetireSecretVersion over SecretHolders). The persona Spanner store is its one
// user. The zz_gen files are written by the generate program beside it
// (../generate), from this declaration and persona's migration.
package personaresources

import (
	"time"

	"github.com/impulseframework/impulse/resource"
)

type (
	// PersonaKey is a signing key of the persona provider, a PersonaKeys row. PrivateKey
	// is the key's PKCS #8 PEM, sealed under the application secret and bound to the row's
	// ID, so the bytes moved to another row do not open. Position orders the keys: the
	// first key holds 1 and each key added after it the next number.
	//
	// @resource
	PersonaKey struct {
		ID         string          `spanner:"Id"`
		PrivateKey resource.Secret `spanner:"PrivateKey" conditions:"secret"`
		CreatedAt  time.Time       `spanner:"CreatedAt"`
		Position   int64           `spanner:"Position"`
	}
)

// defaultConfig is the configuration of every resource the package declares (the
// generated DefaultConfig): no change records, since a signing key's writes are the
// store's own and nobody's change to review.
func defaultConfig() resource.Config {
	return resource.Config{
		TrackChanges: false,
	}
}
