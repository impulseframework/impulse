package accesstest_test

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/access/accesstest"
	"github.com/impulseframework/impulse/accesstypes"
)

// TestScripted_grantsExactlyTheScriptedPermissions holds the stand-in to its script: a
// permission the script grants is granted on every resource, to a user and to a role, and
// every other permission is denied, including one the script names as false.
func TestScripted_grantsExactlyTheScriptedPermissions(t *testing.T) {
	t.Parallel()

	tenantAdministrators := []accesstypes.Role{"TenantAdministrator"}
	client := accesstest.Scripted(map[accesstypes.Permission]bool{"List": true, "Delete": false}, tenantAdministrators)
	resources := []accesstypes.Resource{"Missions", "Wings"}
	ctx := t.Context()

	for _, tt := range []struct {
		permission accesstypes.Permission
		granted    bool
	}{
		{permission: "List", granted: true},
		{permission: "Delete", granted: false},
		{permission: "Update", granted: false},
	} {
		byUser, err := client.ForUser("ada").Check(ctx, accesstypes.Environment{}, accesstypes.DomainScope("north"), tt.permission, resources...)
		if err != nil {
			t.Fatalf("ForUser().Check(%s) error = %v", tt.permission, err)
		}
		byRole, err := client.ForRole("Cadet").Check(ctx, accesstypes.Environment{}, accesstypes.GlobalScope(), tt.permission, resources...)
		if err != nil {
			t.Fatalf("ForRole().Check(%s) error = %v", tt.permission, err)
		}
		for _, decisions := range []accesstypes.Decisions{byUser, byRole} {
			if len(decisions) != len(resources) {
				t.Errorf("Check(%s) decided %d resource(s), want %d", tt.permission, len(decisions), len(resources))
			}
			for _, res := range resources {
				if got := decisions[res].IsGranted(); got != tt.granted {
					t.Errorf("Check(%s) on %s granted = %t, want %t", tt.permission, res, got, tt.granted)
				}
			}
		}
	}
	if got := client.TenantAdministratorRoles(); len(got) != 1 || got[0] != "TenantAdministrator" {
		t.Errorf("TenantAdministratorRoles() = %q, want the roles the script names", got)
	}
	if has, err := client.UserHasGrants(ctx, "ada", accesstypes.DomainScope("north")); err != nil || !has {
		t.Errorf("UserHasGrants() = %t, %v, want a foothold where the script grants a permission", has, err)
	}
	if has, err := accesstest.Scripted(nil, nil).UserHasGrants(ctx, "ada", accesstypes.DomainScope("north")); err != nil || has {
		t.Errorf("UserHasGrants() = %t, %v, want none where the script grants nothing", has, err)
	}
	roles, err := client.UserManager().Roles(ctx, accesstypes.DomainPolicyScope("north"))
	if err != nil || len(roles) != 1 {
		t.Errorf("UserManager().Roles() = %v, %v, want one scripted role", roles, err)
	}
}

// TestWaitForDomains_returnsOnceTheFootholdsShow holds the wait to the footholds the
// engine answers: the scripted engine answers one in every tenant at once.
func TestWaitForDomains_returnsOnceTheFootholdsShow(t *testing.T) {
	t.Parallel()

	client := accesstest.Scripted(map[accesstypes.Permission]bool{"List": true}, nil)
	accesstest.WaitForDomains(t.Context(), t, client, "ada", []accesstypes.Domain{"north", "south"})
}

// proofRoles carries one conditional grant and one with no condition.
const proofRoles = `{
  "roles": {
    "global": [],
    "domain": [
      {"name": "Cadet", "description": "Flies the missions it is given.", "permissions": {
        "List": [{"resource": "Missions", "fields": ["title"], "condition": "hazard IN (1, 2)"}],
        "Read": [{"resource": "Wings", "fields": ["name"]}]
      }}
    ]
  }
}
`

// TestProvesGrant_passesTheGrantTheFileCarries holds the helper to the grants the file
// carries, with their conditions as written: a condition, and none.
func TestProvesGrant_passesTheGrantTheFileCarries(t *testing.T) {
	t.Parallel()

	accesstest.ProvesGrant(t, access.RoleFile(proofRoles), "Cadet", "List", "Missions", "hazard IN (1, 2)")
	accesstest.ProvesGrant(t, access.RoleFile(proofRoles), "Cadet", "Read", "Wings", "")
}

// provesGrantChild names the case the failing proofs run in a test binary of their own,
// since a failed proof fails the test that makes it.
const provesGrantChild = "ACCESSTEST_PROVES_GRANT_CASE"

// TestProvesGrant_failsAGrantTheFileLacks runs each proof the file does not carry in a
// test binary of its own and holds it to failing, with the file's conditions in its
// message: a condition the grant does not carry, no condition where it carries one, and
// a grant the file does not hold at all.
func TestProvesGrant_failsAGrantTheFileLacks(t *testing.T) {
	t.Parallel()

	cases := map[string]func(t *testing.T){
		"another condition": func(t *testing.T) {
			accesstest.ProvesGrant(t, access.RoleFile(proofRoles), "Cadet", "List", "Missions", "hazard IN (1, 2, 3)")
		},
		"no condition": func(t *testing.T) {
			accesstest.ProvesGrant(t, access.RoleFile(proofRoles), "Cadet", "List", "Missions", "")
		},
		"no such grant": func(t *testing.T) {
			accesstest.ProvesGrant(t, access.RoleFile(proofRoles), "Pilot", "List", "Missions", "hazard IN (1, 2)")
		},
	}
	if name := os.Getenv(provesGrantChild); name != "" {
		cases[name](t)

		return
	}
	for name := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// The command is the test's own binary, run again for one case: nothing from outside
			// the test reaches it.
			// nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestProvesGrant_failsAGrantTheFileLacks$", "-test.count=1") //nolint:gosec // the test's own binary, run again for one case
			cmd.Env = append(os.Environ(), provesGrantChild+"="+name)
			out, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("the proof passed:\n%s", out)
			}
			if !strings.Contains(string(out), "the case proves a grant the file no longer carries") {
				t.Errorf("the proof failed without saying why:\n%s", out)
			}
		})
	}
}
