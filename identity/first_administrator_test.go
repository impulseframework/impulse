package identity

import (
	"slices"
	"strings"
	"testing"

	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/accesstypes"
)

// firstAdministratorRoleFile defines Administrator for the whole application and
// TenantAdministrator in a tenant. A role file declares a role at one scope alone
// (RoleFile.Parse refuses one declared at both).
const firstAdministratorRoleFile = `{
  "auth": "staff",
  "roles": {
    "global": [
      {"name": "Administrator", "description": "Administers the application."}
    ],
    "domain": [
      {"name": "TenantAdministrator", "description": "Administers a tenant."}
    ]
  }
}`

// TestFirstAdministrator_RoleNames holds the roles the first administrator's invitation
// carries to the role file: Super Administrator first, then the global roles, then the
// roles held in every tenant, each refused in its sentence unless the file defines it
// there, a role named for every tenant refused where the file defines it as global.
func TestFirstAdministrator_RoleNames(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name                string
		global, everyDomain []accesstypes.Role
		want                []string
		wantErr             string
	}{
		{
			name: "a global role and a domain role the file defines", global: []accesstypes.Role{"Administrator"}, everyDomain: []accesstypes.Role{"TenantAdministrator"},
			want: []string{string(accesstypes.SuperAdministrator), "Administrator", "TenantAdministrator"},
		},
		{
			name: "no role of the application's own",
			want: []string{string(accesstypes.SuperAdministrator)},
		},
		{
			name: "a global role the file does not define", global: []accesstypes.Role{"Administrator", "Operator"},
			wantErr: `the staff auth's first administrator is given the role "Operator" for the whole application (FirstAdministratorRoles), which the auth's role file does not define as a global role: name a role roles.json defines there`,
		},
		{
			name: "a domain role named for the whole application", global: []accesstypes.Role{"TenantAdministrator"},
			wantErr: `the staff auth's first administrator is given the role "TenantAdministrator" for the whole application (FirstAdministratorRoles), which the auth's role file does not define as a global role: name a role roles.json defines there`,
		},
		{
			name: "a domain role the file does not define", everyDomain: []accesstypes.Role{"TenantOperator"},
			wantErr: `the staff auth's first administrator is given the role "TenantOperator" in every tenant (FirstAdministratorRoles), which the auth's role file does not define as a domain role alone: name a role roles.json defines there`,
		},
		{
			name: "a role for every tenant the file defines as global", everyDomain: []accesstypes.Role{"TenantAdministrator", "Administrator"},
			wantErr: `the staff auth's first administrator is given the role "Administrator" in every tenant (FirstAdministratorRoles), which the auth's role file does not define as a domain role alone: name a role roles.json defines there`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			first := &FirstAdministrator{
				Auth: "staff", Variable: "APP_STAFF_ADMINISTRATOR", Roles: access.RoleFile(firstAdministratorRoleFile),
				Global: tt.global, EveryDomain: tt.everyDomain,
			}
			got, err := first.RoleNames()
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("RoleNames() error = %v, want %q", err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("RoleNames() error = %v", err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("RoleNames() = %v, want %v", got, tt.want)
			}
		})
	}
}
