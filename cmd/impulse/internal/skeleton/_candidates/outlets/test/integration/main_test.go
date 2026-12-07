// Package integration drives the served application end to end against a real Spanner
// emulator: the real router, the real session manager, and the real permission engine,
// provisioned through the deployment's own steps.
package integration

import (
	"testing"

	"github.com/impulseframework/impulse/db/dbtest"
)

func TestMain(m *testing.M) {
	dbtest.Main(m, "1.5.56")
}
