package integration

import (
	"testing"

	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/access/accesstest"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/solo/pkg/auth/staff"
)

// TestGrants_everyUnconditionalGrantIsServed proves the release delivers its role files:
// for every auth the harness opens, every role at its scope (the global scope, since this application has no tenants),
// and every unconditional grant with each of its fields, the engine answers granted for a
// login holding the role. The expectation is the file itself; what the test proves is that
// the file embedded in the application's own auth package reaches the engine through
// access.WithDefaultRoles and that the engine serves it. Conditional grants are left out,
// since their answer depends on a row: each is proven by the case that names it through
// accesstest.ProvesGrant.
func TestGrants_everyUnconditionalGrantIsServed(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	s := newServed(ctx, t)

	tests := []struct {
		name   string
		roles  access.RoleFile
		engine *access.Client
	}{
		{name: "staff", roles: staff.Roles(), engine: s.access},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			accesstest.ServesUnconditionalGrants(ctx, t, tt.engine, tt.roles, "")
		})
	}
}
