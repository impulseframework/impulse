package signin

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/go-playground/errors/v5"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/impulseframework/impulse/accesstypes"
)

// roleWrite is one membership write the fake role store received: which call, where
// the membership is held, and which roles.
type roleWrite struct {
	call  string
	scope accesstypes.PolicyScope
	roles []accesstypes.Role
}

// fakeRoleManager stands in for the role store: roles names the roles that exist in
// each place, held the memberships the user holds, and writes records every
// AddUserRoles and DeleteUserRoles in the order they arrive, so a test can see what
// the sync wrote, where, and in what order. heldErr fails UserRoles, resolveErr fails
// ResolveRole, namesErr fails RoleNames, addErr fails AddUserRoles and removeErr fails
// DeleteUserRoles. asked
// records the user each UserRoles call named, so a test can see whom the store was
// asked for.
type fakeRoleManager struct {
	roles      map[accesstypes.PolicyScope][]accesstypes.Role
	held       accesstypes.RoleCollection
	heldErr    error
	resolveErr error
	namesErr   error
	addErr     error
	removeErr  error
	writes     []roleWrite
	asked      []accesstypes.User
	// administered are the tenants the store says the person administers,
	// administeredErr fails the read, and administeredAsked records who it was asked
	// for.
	administered      []accesstypes.Domain
	administeredErr   error
	administeredAsked []accesstypes.User
}

// TenantsAdministered answers the tenants the fake was told the person administers.
func (f *fakeRoleManager) TenantsAdministered(_ context.Context, user accesstypes.User) ([]accesstypes.Domain, error) {
	f.administeredAsked = append(f.administeredAsked, user)

	return f.administered, f.administeredErr
}

func (f *fakeRoleManager) UserRoles(_ context.Context, user accesstypes.User, scopes ...accesstypes.PolicyScope) (accesstypes.RoleCollection, error) {
	f.asked = append(f.asked, user)
	if len(scopes) > 0 {
		return nil, errors.Newf("the sync asks for every membership the user holds, not for %v", scopes)
	}

	return f.held, f.heldErr
}

// ResolveRole answers as the access library does: the exact spelling, else the one
// role matching without regard to case, in the spelling the store holds.
func (f *fakeRoleManager) ResolveRole(_ context.Context, scope accesstypes.PolicyScope, name string) (accesstypes.Role, bool, error) {
	if f.resolveErr != nil {
		return "", false, f.resolveErr
	}
	if slices.Contains(f.roles[scope], accesstypes.Role(name)) {
		return accesstypes.Role(name), true, nil
	}
	for _, role := range f.roles[scope] {
		if strings.EqualFold(string(role), name) {
			return role, true, nil
		}
	}

	return "", false, nil
}

// RoleNames answers the roles the fake was told exist in the place.
func (f *fakeRoleManager) RoleNames(_ context.Context, scope accesstypes.PolicyScope) ([]accesstypes.Role, error) {
	if f.namesErr != nil {
		return nil, f.namesErr
	}

	return f.roles[scope], nil
}

func (f *fakeRoleManager) AddUserRoles(_ context.Context, scope accesstypes.PolicyScope, _ accesstypes.User, roles ...accesstypes.Role) error {
	f.writes = append(f.writes, roleWrite{call: "AddUserRoles", scope: scope, roles: roles})

	return f.addErr
}

func (f *fakeRoleManager) DeleteUserRoles(_ context.Context, scope accesstypes.PolicyScope, _ accesstypes.User, roles ...accesstypes.Role) error {
	f.writes = append(f.writes, roleWrite{call: "DeleteUserRoles", scope: scope, roles: roles})

	return f.removeErr
}

func TestRoleReconciler_reconcile(t *testing.T) {
	t.Parallel()

	global := accesstypes.GlobalPolicyScope()
	every := accesstypes.EveryDomainPolicyScope()
	tenantA := accesstypes.DomainPolicyScope("tenant-a")
	tenantB := accesstypes.DomainPolicyScope("tenant-b")

	tests := []struct {
		name        string
		manager     *fakeRoleManager
		roleNames   []string
		wantWrites  []roleWrite
		wantHasRole bool
		wantErr     bool
	}{
		{
			name:        "a global role is added in the global partition",
			manager:     &fakeRoleManager{roles: map[accesstypes.PolicyScope][]accesstypes.Role{global: {"admin"}}},
			roleNames:   []string{"admin"},
			wantWrites:  []roleWrite{{call: "AddUserRoles", scope: global, roles: []accesstypes.Role{"admin"}}},
			wantHasRole: true,
		},
		{
			name:        "a domain role is added in every tenant domain, not tenant by tenant",
			manager:     &fakeRoleManager{roles: map[accesstypes.PolicyScope][]accesstypes.Role{every: {"viewer"}}},
			roleNames:   []string{"viewer"},
			wantWrites:  []roleWrite{{call: "AddUserRoles", scope: every, roles: []accesstypes.Role{"viewer"}}},
			wantHasRole: true,
		},
		{
			name:      "a role that exists in both places lands in both",
			manager:   &fakeRoleManager{roles: map[accesstypes.PolicyScope][]accesstypes.Role{global: {"auditor"}, every: {"auditor"}}},
			roleNames: []string{"auditor"},
			wantWrites: []roleWrite{
				{call: "AddUserRoles", scope: global, roles: []accesstypes.Role{"auditor"}},
				{call: "AddUserRoles", scope: every, roles: []accesstypes.Role{"auditor"}},
			},
			wantHasRole: true,
		},
		{
			name:        "an unknown name is ignored",
			manager:     &fakeRoleManager{roles: map[accesstypes.PolicyScope][]accesstypes.Role{global: {"admin"}}},
			roleNames:   []string{"nobody", "admin"},
			wantWrites:  []roleWrite{{call: "AddUserRoles", scope: global, roles: []accesstypes.Role{"admin"}}},
			wantHasRole: true,
		},
		{
			// The role store names the Super Administrator role in the global partition
			// and nowhere else, so it resolves there alone and is written there alone:
			// the every-tenant place, where the store would refuse it, is never asked to
			// hold it.
			name: "the directory makes a super administrator: the name, in the directory's case, is given in the global partition alone",
			manager: &fakeRoleManager{
				roles: map[accesstypes.PolicyScope][]accesstypes.Role{global: {"admin", accesstypes.SuperAdministrator}, every: {"viewer"}},
			},
			roleNames:   []string{"superadministrator", "admin"},
			wantWrites:  []roleWrite{{call: "AddUserRoles", scope: global, roles: []accesstypes.Role{accesstypes.SuperAdministrator, "admin"}}},
			wantHasRole: true,
		},
		{
			name: "the directory names the Super Administrator role alone: it is given, and the person holds a role",
			manager: &fakeRoleManager{
				roles: map[accesstypes.PolicyScope][]accesstypes.Role{global: {accesstypes.SuperAdministrator}, every: {"viewer"}},
			},
			roleNames:   []string{"SuperAdministrator"},
			wantWrites:  []roleWrite{{call: "AddUserRoles", scope: global, roles: []accesstypes.Role{accesstypes.SuperAdministrator}}},
			wantHasRole: true,
		},
		{
			name: "a super administrator the directory still names keeps the role, and nothing is written",
			manager: &fakeRoleManager{
				roles: map[accesstypes.PolicyScope][]accesstypes.Role{global: {"admin", accesstypes.SuperAdministrator}},
				held:  accesstypes.RoleCollection{global: {accesstypes.SuperAdministrator}},
			},
			roleNames:   []string{"SuperAdministrator"},
			wantHasRole: true,
		},
		{
			name: "the directory stops naming the Super Administrator role: it is taken at the login like any other, whoever else holds it",
			manager: &fakeRoleManager{
				roles: map[accesstypes.PolicyScope][]accesstypes.Role{global: {"admin", accesstypes.SuperAdministrator}},
				held:  accesstypes.RoleCollection{global: {accesstypes.SuperAdministrator, "stale"}},
			},
			roleNames: []string{"admin"},
			wantWrites: []roleWrite{
				{call: "AddUserRoles", scope: global, roles: []accesstypes.Role{"admin"}},
				{call: "DeleteUserRoles", scope: global, roles: []accesstypes.Role{accesstypes.SuperAdministrator, "stale"}},
			},
			wantHasRole: true,
		},
		{
			name: "the directory names nothing the store knows for a super administrator: the role goes with the rest, and no role results",
			manager: &fakeRoleManager{
				roles: map[accesstypes.PolicyScope][]accesstypes.Role{global: {"admin", accesstypes.SuperAdministrator}},
				held:  accesstypes.RoleCollection{global: {accesstypes.SuperAdministrator}},
			},
			roleNames:  []string{"nobody"},
			wantWrites: []roleWrite{{call: "DeleteUserRoles", scope: global, roles: []accesstypes.Role{accesstypes.SuperAdministrator}}},
		},
		{
			name: "a membership already held is left alone",
			manager: &fakeRoleManager{
				roles: map[accesstypes.PolicyScope][]accesstypes.Role{every: {"viewer"}},
				held:  accesstypes.RoleCollection{every: {"viewer"}},
			},
			roleNames:   []string{"viewer"},
			wantHasRole: true,
		},
		{
			name: "a stale membership is removed wherever it is held, a one-domain membership included",
			manager: &fakeRoleManager{
				roles: map[accesstypes.PolicyScope][]accesstypes.Role{global: {"admin"}, every: {"viewer"}},
				held: accesstypes.RoleCollection{
					tenantB: {"viewer"},
					every:   {"stale"},
					tenantA: {"admin"},
					global:  {"admin", "stale"},
				},
			},
			roleNames: []string{"admin", "viewer"},
			// Adds first, then the removals in a fixed order: the global partition, every
			// tenant domain, then the one-domain places by domain.
			wantWrites: []roleWrite{
				{call: "AddUserRoles", scope: every, roles: []accesstypes.Role{"viewer"}},
				{call: "DeleteUserRoles", scope: global, roles: []accesstypes.Role{"stale"}},
				{call: "DeleteUserRoles", scope: every, roles: []accesstypes.Role{"stale"}},
				{call: "DeleteUserRoles", scope: tenantA, roles: []accesstypes.Role{"admin"}},
				{call: "DeleteUserRoles", scope: tenantB, roles: []accesstypes.Role{"viewer"}},
			},
			wantHasRole: true,
		},
		{
			name: "nothing recognized: no role results, and what was held goes",
			manager: &fakeRoleManager{
				roles: map[accesstypes.PolicyScope][]accesstypes.Role{global: {"admin"}},
				held:  accesstypes.RoleCollection{every: {"viewer"}},
			},
			roleNames:   []string{"nobody"},
			wantWrites:  []roleWrite{{call: "DeleteUserRoles", scope: every, roles: []accesstypes.Role{"viewer"}}},
			wantHasRole: false,
		},
		{
			name:        "no names at all is no role",
			manager:     &fakeRoleManager{roles: map[accesstypes.PolicyScope][]accesstypes.Role{global: {"admin"}}},
			roleNames:   nil,
			wantHasRole: false,
		},
		{
			name:      "a name in the directory's case resolves to the store's spelling, which is what is written",
			manager:   &fakeRoleManager{roles: map[accesstypes.PolicyScope][]accesstypes.Role{global: {"CrewCommon"}, every: {"Pilot"}}},
			roleNames: []string{"pilot", "crewcommon"},
			wantWrites: []roleWrite{
				{call: "AddUserRoles", scope: global, roles: []accesstypes.Role{"CrewCommon"}},
				{call: "AddUserRoles", scope: every, roles: []accesstypes.Role{"Pilot"}},
			},
			wantHasRole: true,
		},
		{
			name: "a membership held under the store's spelling is left alone whatever case the directory names, and a stale one goes",
			manager: &fakeRoleManager{
				roles: map[accesstypes.PolicyScope][]accesstypes.Role{every: {"Pilot", "Cadet"}},
				held:  accesstypes.RoleCollection{every: {"Pilot", "Cadet"}},
			},
			roleNames:   []string{"PiLot"},
			wantWrites:  []roleWrite{{call: "DeleteUserRoles", scope: every, roles: []accesstypes.Role{"Cadet"}}},
			wantHasRole: true,
		},
		{
			name: "a UserRoles error aborts the sync",
			manager: &fakeRoleManager{
				roles:   map[accesstypes.PolicyScope][]accesstypes.Role{global: {"admin"}},
				heldErr: errors.New("store down"),
			},
			roleNames: []string{"admin"},
			wantErr:   true,
		},
		{
			name: "a ResolveRole error aborts the sync before any write",
			manager: &fakeRoleManager{
				roles:      map[accesstypes.PolicyScope][]accesstypes.Role{global: {"admin"}},
				held:       accesstypes.RoleCollection{global: {"stale"}},
				resolveErr: errors.New("store blip"),
			},
			roleNames: []string{"admin"},
			wantErr:   true,
		},
		{
			name: "an AddUserRoles error aborts the sync",
			manager: &fakeRoleManager{
				roles:  map[accesstypes.PolicyScope][]accesstypes.Role{global: {"admin"}},
				addErr: errors.New("write refused"),
			},
			roleNames:  []string{"admin"},
			wantWrites: []roleWrite{{call: "AddUserRoles", scope: global, roles: []accesstypes.Role{"admin"}}},
			wantErr:    true,
		},
		{
			name: "a DeleteUserRoles error aborts the sync",
			manager: &fakeRoleManager{
				held:      accesstypes.RoleCollection{every: {"stale"}},
				removeErr: errors.New("write refused"),
			},
			roleNames:  nil,
			wantWrites: []roleWrite{{call: "DeleteUserRoles", scope: every, roles: []accesstypes.Role{"stale"}}},
			wantErr:    true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := &RoleReconciler{manager: tt.manager}
			gotHasRole, err := r.reconcile(t.Context(), "user", tt.roleNames)
			if (err != nil) != tt.wantErr {
				t.Fatalf("RoleReconciler.reconcile() error = %v, wantErr %v", err, tt.wantErr)
			}
			if gotHasRole != tt.wantHasRole {
				t.Errorf("RoleReconciler.reconcile() = %v, want %v", gotHasRole, tt.wantHasRole)
			}
			if diff := cmp.Diff(tt.wantWrites, tt.manager.writes, cmp.AllowUnexported(roleWrite{}), cmpopts.EquateComparable(accesstypes.PolicyScope{})); diff != "" {
				t.Errorf("RoleReconciler.reconcile() writes mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestRoleReconciler_RecognizesAny pins what a method asks before anything is written:
// whether the directory's names admit the person anywhere. A name the role store knows
// in a place the sync writes does, the Super Administrator role among them, which a
// directory that writes the roles gives like any other, so a person it names for that
// role alone is admitted; a name the store knows nowhere does not.
func TestRoleReconciler_RecognizesAny(t *testing.T) {
	t.Parallel()

	global, every := accesstypes.GlobalPolicyScope(), accesstypes.EveryDomainPolicyScope()
	roles := map[accesstypes.PolicyScope][]accesstypes.Role{global: {"admin", accesstypes.SuperAdministrator}, every: {"viewer"}}
	for _, tt := range []struct {
		name      string
		roleNames []string
		want      bool
	}{
		{name: "a global role", roleNames: []string{"admin"}, want: true},
		{name: "a role of every tenant", roleNames: []string{"Viewer"}, want: true},
		{name: "the Super Administrator role alone", roleNames: []string{"SuperAdministrator"}, want: true},
		{name: "names the store knows nowhere", roleNames: []string{"nobody", "nothing"}},
		{name: "no names"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			manager := &fakeRoleManager{roles: roles}
			got, err := (&RoleReconciler{manager: manager}).RecognizesAny(t.Context(), tt.roleNames)
			if err != nil {
				t.Fatalf("RecognizesAny() error = %v", err)
			}
			if got != tt.want {
				t.Errorf("RecognizesAny(%v) = %v, want %v", tt.roleNames, got, tt.want)
			}
			if len(manager.writes) != 0 {
				t.Errorf("RecognizesAny() wrote %v, want nothing written", manager.writes)
			}
		})
	}
}

// TestRoleReconciler_Roles holds the list the development sign-in page draws its boxes
// from to one name for each role across the two places the sync writes, compared
// without regard to case, in the store's spelling, sorted by name, with nothing
// written; and a store that cannot list fails the list.
func TestRoleReconciler_Roles(t *testing.T) {
	t.Parallel()

	global, every := accesstypes.GlobalPolicyScope(), accesstypes.EveryDomainPolicyScope()
	for _, tt := range []struct {
		name    string
		manager *fakeRoleManager
		want    []accesstypes.Role
		wantErr bool
	}{
		{
			name: "each role of the two places once, the global partition's spelling first, by name",
			manager: &fakeRoleManager{roles: map[accesstypes.PolicyScope][]accesstypes.Role{
				global: {accesstypes.SuperAdministrator, "Pilot", "dispatcher"},
				every:  {"pilot", "Viewer", "Cadet"},
			}},
			want: []accesstypes.Role{"Cadet", "dispatcher", "Pilot", accesstypes.SuperAdministrator, "Viewer"},
		},
		{
			name:    "a store with no roles lists none",
			manager: &fakeRoleManager{},
		},
		{
			name:    "a store that cannot list fails the list",
			manager: &fakeRoleManager{namesErr: errors.New("store down")},
			wantErr: true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := (&RoleReconciler{manager: tt.manager}).Roles(t.Context())
			if (err != nil) != tt.wantErr {
				t.Fatalf("Roles() error = %v, want an error %v", err, tt.wantErr)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("Roles() mismatch (-want +got):\n%s", diff)
			}
			if len(tt.manager.writes) != 0 {
				t.Errorf("Roles() wrote %v, want nothing written", tt.manager.writes)
			}
		})
	}
}
