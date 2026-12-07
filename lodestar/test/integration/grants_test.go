package integration

import (
	"testing"

	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/access/accesstest"
	"github.com/impulseframework/impulse/lodestar/pkg/auth/crew"
	"github.com/impulseframework/impulse/lodestar/pkg/auth/members"
)

// TestGrants_everyUnconditionalGrantIsServed proves the engine serves the embedded role
// files: for each auth, every role at its scope (a global role in the global scope, a
// domain role in Anvil), and every unconditional grant with each of its fields, the engine
// answers granted for a login holding the role. The expectation is the file itself; what
// the test proves is that an engine opened over each auth's own store prefix with the
// auth's file compiles every grant from it and serves it, with no row written for a role:
// a domain default role is held in every sector, so a membership in Anvil alone finds it.
// Conditional grants are left out, since their answer depends on a row: each is proven by
// the case that names it through accesstest.ProvesGrant. The world is this test's own, provisioned
// here, so the logins it assigns touch no other suite.
func TestGrants_everyUnconditionalGrantIsServed(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	db, err := prepareDatabase(ctx, t, migrationsSource)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name   string
		roles  access.RoleFile
		prefix string
	}{
		{name: "crew", roles: crew.Roles(), prefix: crew.TablePrefix},
		{name: "members", roles: members.Roles(), prefix: members.TablePrefix},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			engine, err := openEngine(db, tt.prefix, tt.roles)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := engine.Close(); err != nil {
					t.Errorf("access.Client.Close() error = %v", err)
				}
			})
			accesstest.ServesUnconditionalGrants(ctx, t, engine, tt.roles, anvil)
		})
	}
}
