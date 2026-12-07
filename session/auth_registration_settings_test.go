package session

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/impulseframework/impulse/session/azure"
	"github.com/impulseframework/impulse/session/google"
	"github.com/impulseframework/impulse/session/mock/mock_signin"
	"github.com/impulseframework/impulse/session/signin"
	gomock "go.uber.org/mock/gomock"
)

// TestAuth_SignInSettings proves that a setting an Azure or Google registration was
// handed as the deployment wrote it, and could not be read, stops the registration in a
// sentence that names it, before anything else of the configuration is refused; and that
// a registration with no client reads none of it.
func TestAuth_SignInSettings(t *testing.T) {
	t.Parallel()

	const (
		azureOpening  = "session: the azure sign-in method: "
		googleOpening = "session: the google sign-in method: "
		tenantsA1     = `the directory registration's tenants: "lab-a" is not <name>=<tenant id>; list them as <name>=<tenant id>, comma-separated`
		tenantsA2     = "the directory registration's tenants: none is listed; list them as <name>=<tenant id>, comma-separated"
		workspacesG1  = `the directory registration's Workspaces: "lab" is not <name>=<domain>[+<domain>]; list them as <name>=<domain>[+<domain>], comma-separated`
		workspacesG2  = "the directory registration's Workspaces: none is listed; list them as <name>=<domain>[+<domain>], comma-separated"
		workspacesG3  = `the directory registration's administered Workspaces: "yard.example" is not a domain of one of the Workspaces the registration names; correct it, or leave the setting empty`
		lookupG4      = `the directory registration's group lookup: "deep" is not a group lookup; set it to direct or nested, or leave it empty for direct`
	)
	tenantsA3 := fmt.Sprintf("the directory registration's administered tenants: %q is not one of the tenants the registration names; correct it, or leave the setting empty", tenantRiver)

	type auth = Auth[NoCustomData, NoCustomData, mockTx]
	entra := func(clientID, authority string, tenants azure.TenantSet) func(a *auth, ctrl *gomock.Controller) bool {
		return func(a *auth, _ *gomock.Controller) bool {
			return azure.SignIn(a, "directory", resolveAll[azure.Identity](), &azure.Config{
				RoleSync: signin.DisableRoleSync(), Authority: authority, Tenants: tenants, ClientID: clientID, RedirectURL: "https://app/directory/callback",
			}) != nil
		}
	}
	workspace := func(clientID string, workspaces google.WorkspaceSet, lookup string) func(a *auth, ctrl *gomock.Controller) bool {
		return func(a *auth, ctrl *gomock.Controller) bool {
			roleSync := google.DisableRoleSync()
			if lookup != "" {
				roleSync = google.RoleSync(mock_signin.NewMockUserRoleManager(ctrl), "app-", google.GroupLookupSetting(lookup))
			}

			return google.SignIn(a, "directory", resolveAll[google.Identity](), &google.Config{
				RoleSync: roleSync, Workspaces: workspaces, ClientID: clientID, RedirectURL: "https://app/directory/callback",
			}) != nil
		}
	}
	fleet := google.Workspace("fleet", "fleet.example")
	tests := []struct {
		name     string
		register func(a *auth, ctrl *gomock.Controller) bool
		// opening and want are the panic's text: the core's opening, then the whole
		// sentence. Empty for a registration that is made, or not made for want of
		// its client (unregistered).
		opening, want string
		unregistered  bool
		// valid registers the same name with a client and settings the library can
		// read, after a registration with no client.
		valid func(a *auth, ctrl *gomock.Controller) bool
	}{
		{name: "Azure: a list that names no tenant", register: entra("client", testAuthority, azure.ListedTenants("")), opening: azureOpening, want: tenantsA2},
		{name: "Azure: an entry that is not <name>=<tenant id>", register: entra("client", testAuthority, azure.ListedTenants("lab-a")), opening: azureOpening, want: tenantsA1},
		{name: "Azure: an administered tenant the registration does not name", register: entra("client", testAuthority, azure.Tenant(tenantLake).Administered(tenantRiver)), opening: azureOpening, want: tenantsA3},
		{name: "Azure: the list is refused before the authority", register: entra("client", "not a url", azure.ListedTenants("lab-a")), opening: azureOpening, want: tenantsA1},
		{name: "Azure, no client: a list that names no tenant", register: entra("", testAuthority, azure.ListedTenants("")), unregistered: true, valid: entra("client", testAuthority, azure.ListedTenants("lab-a="+tenantLake))},
		{name: "Azure, no client: an entry out of shape", register: entra("", testAuthority, azure.ListedTenants("lab-a")), unregistered: true, valid: entra("client", testAuthority, azure.ListedTenants("lab-a="+tenantLake))},
		{name: "Azure, no client: an administered tenant not named", register: entra("", testAuthority, azure.Tenant(tenantLake).Administered(tenantRiver)), unregistered: true, valid: entra("client", testAuthority, azure.Tenant(tenantLake).Administered(tenantLake))},
		{name: "Azure, no client: a list out of shape and an authority that is not a URL", register: entra("", "not a url", azure.ListedTenants("lab-a")), unregistered: true, valid: entra("client", testAuthority, azure.ListedTenants("lab-a="+tenantLake))},
		{name: "Google: a list that names no Workspace", register: workspace("client", google.ListedWorkspaces(""), ""), opening: googleOpening, want: workspacesG2},
		{name: "Google: an entry that is not <name>=<domain>", register: workspace("client", google.ListedWorkspaces("lab"), ""), opening: googleOpening, want: workspacesG1},
		{name: "Google: an administered Workspace the registration does not name", register: workspace("client", fleet.Administered("yard.example"), ""), opening: googleOpening, want: workspacesG3},
		{name: "Google: a group lookup that is neither direct nor nested", register: workspace("client", fleet, "deep"), opening: googleOpening, want: lookupG4},
		{name: "Google: the list is refused before the group lookup", register: workspace("client", google.ListedWorkspaces("lab"), "deep"), opening: googleOpening, want: workspacesG1},
		{name: "Google, no client: a list that names no Workspace", register: workspace("", google.ListedWorkspaces(""), ""), unregistered: true, valid: workspace("client", google.ListedWorkspaces("lab=fleet.example"), "")},
		{name: "Google, no client: an entry out of shape", register: workspace("", google.ListedWorkspaces("lab"), ""), unregistered: true, valid: workspace("client", google.ListedWorkspaces("lab=fleet.example"), "")},
		{name: "Google, no client: an administered Workspace not named", register: workspace("", fleet.Administered("yard.example"), ""), unregistered: true, valid: workspace("client", fleet.Administered("fleet.example"), "")},
		{name: "Google, no client: a group lookup out of shape", register: workspace("", fleet, "deep"), unregistered: true, valid: workspace("client", fleet, "nested")},
		{name: "Google, no client: a list out of shape and that lookup", register: workspace("", google.ListedWorkspaces("lab"), "deep"), unregistered: true, valid: workspace("client", fleet, "direct")},
		{name: "Google: the nested group lookup is registered", register: workspace("client", fleet, "nested")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			a := newBareAuth(t, ctrl)

			var registered bool
			p := registrationPanic(func() { registered = tt.register(a, ctrl) })
			switch {
			case tt.want != "":
				msg := fmt.Sprint(p)
				if p == nil || !strings.HasPrefix(msg, tt.opening) || !strings.HasSuffix(msg, tt.want) {
					t.Fatalf("SignIn() panicked with %v, want %q then the sentence %q", p, tt.opening, tt.want)
				}

				return
			case p != nil:
				t.Fatalf("SignIn() panicked with %v, want no panic", p)
			case tt.unregistered && registered:
				t.Fatal("SignIn() with no client ID = a method, want nil")
			case !tt.unregistered && !registered:
				t.Fatal("SignIn() = nil, want the method registered")
			}
			if tt.valid != nil {
				if p := registrationPanic(func() { registered = tt.valid(a, ctrl) }); p != nil || !registered {
					t.Fatalf("the same name with a client and settings the library reads: SignIn() = registered %v, panic %v; want it registered", registered, p)
				}
			}
			want := []string{"directory"}
			if tt.unregistered && tt.valid == nil {
				want = nil
			}
			if external := slices.Sorted(maps.Keys(a.registered().external)); !slices.Equal(external, want) {
				t.Errorf("registered external methods = %v, want %v", external, want)
			}
		})
	}
}
