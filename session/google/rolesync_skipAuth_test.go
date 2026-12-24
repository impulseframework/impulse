//go:build skipAuth

package google

import (
	"net/http/httptest"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// The token the simulated sign-in hands the lookup is the roles the login route's
// address named, joined with commas (OIDC.Verify), and the lookup answers the groups of
// those roles and of nothing else.
func Test_groupSync_roleNames_simulatedGroups(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		prefix string
		roles  string
		want   []string
	}{
		{name: "the roles named are the roles outright, whatever the prefix", prefix: "app-lodestar-", roles: "admin,viewer", want: []string{"admin", "viewer"}},
		{name: "a role is read case-insensitively", prefix: "app-", roles: "Admin", want: []string{"admin"}},
		{name: "space around an entry is ignored", prefix: "app-", roles: " admin , viewer ", want: []string{"admin", "viewer"}},
		{name: "empty entries are ignored", prefix: "app-", roles: "admin,,", want: []string{"admin"}},
		{name: "no roles named, no roles", prefix: "app-", roles: "", want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := RoleSync(nil, tt.prefix, DirectGroups()).groupSync().roleNames(t.Context(), "user@example.com", tt.roles)
			if err != nil {
				t.Fatalf("groupSync.roleNames() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("groupSync.roleNames() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func Test_groupSync_roleFromGroup_simulated(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		group string
		want  string
		ok    bool
	}{
		{name: "a simulated group names its role outright", group: "viewer@skipauth.invalid", want: "viewer", ok: true},
		{name: "a real group still follows the naming convention", group: "app-admin@example.com", want: "admin", ok: true},
		{name: "a real group outside the convention is ignored", group: "team-eng@example.com"},
		{name: "an empty simulated role is ignored", group: "@skipauth.invalid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, ok := RoleSync(nil, "app-", DirectGroups()).groupSync().roleFromGroup(tt.group)
			if got != tt.want || ok != tt.ok {
				t.Errorf("groupSync.roleFromGroup(%q) = %q, %v; want %q, %v", tt.group, got, ok, tt.want, tt.ok)
			}
		})
	}
}

// A registration given a verifier of another type reads the person's groups from Google
// (withoutSimulation), and Google's answer is read by the naming convention alone, as in a
// build without the tag: a group at the simulation's domain names no role there.
func Test_groupSync_withoutSimulation_readsGoogleByTheConvention(t *testing.T) {
	t.Parallel()

	const member, token = "dana@example.com", "t"
	srv := httptest.NewServer(&fakeAPI{
		parents: map[string][]string{member: {"admin@skipauth.invalid", "app-pilot@example.com"}},
		token:   token,
	})
	t.Cleanup(srv.Close)
	asked := RoleSync(nil, "app-", DirectGroups()).groupSync().withoutSimulation()
	asked.groups = cloudIdentityGroups{endpoint: srv.URL + "/"}

	got, err := asked.roleNames(t.Context(), member, token)
	if err != nil {
		t.Fatalf("groupSync.roleNames() error = %v", err)
	}
	if diff := cmp.Diff([]string{"pilot"}, got); diff != "" {
		t.Errorf("groupSync.roleNames() mismatch (-want +got):\n%s", diff)
	}
}

func TestRoleSync_readsTheSimulation(t *testing.T) {
	t.Parallel()

	cfg := RoleSync(nil, "app-", DirectGroups()).groupSync()
	if _, ok := cfg.groups.(simulatedGroups); !ok {
		t.Errorf("RoleSync() reads groups through %T, want the simulation", cfg.groups)
	}
}
