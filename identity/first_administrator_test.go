package identity

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/session"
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

// inviterCall is one call the stand-in inviter was asked: which, with what.
type inviterCall struct {
	method string
	roles  session.RoleHolders
	req    session.FirstAdministratorRequest
}

// recordingInviter is a FirstAdministratorInviter that records its calls and answers
// err where it is set, and otherwise an invitation to the address asked.
type recordingInviter struct {
	calls []inviterCall
	err   error
}

func (r *recordingInviter) InviteFirstAdministrator(_ context.Context, roles session.RoleHolders, req *session.FirstAdministratorRequest) (*session.FirstAdministrator, error) {
	return r.answer("InviteFirstAdministrator", roles, req)
}

func (r *recordingInviter) ReinviteFirstAdministrator(_ context.Context, roles session.RoleHolders, req *session.FirstAdministratorRequest) (*session.FirstAdministrator, error) {
	return r.answer("ReinviteFirstAdministrator", roles, req)
}

// answer records the call and answers it.
func (r *recordingInviter) answer(method string, roles session.RoleHolders, req *session.FirstAdministratorRequest) (*session.FirstAdministrator, error) {
	r.calls = append(r.calls, inviterCall{method: method, roles: roles, req: *req})
	if r.err != nil {
		return nil, r.err
	}

	return &session.FirstAdministrator{Outcome: session.FirstAdministratorInvited, Email: req.Email}, nil
}

// heldRoles stands in for the auth's user manager: the call is to hand it on, and nothing
// asks it anything.
type heldRoles struct {
	access.UserManager
}

// TestFirstAdministrator_InviteAndReinvite holds each to the one call of the inviter that
// is its own, once, with the user manager it was handed, the address and the names
// RoleNames answers, in order; an error of the inviter comes back wrapped with the auth
// and its setting; a role the file does not define is refused before anything is asked.
func TestFirstAdministrator_InviteAndReinvite(t *testing.T) {
	t.Parallel()

	users := &heldRoles{}
	first := &FirstAdministrator{
		Auth: "staff", Variable: "APP_STAFF_ADMINISTRATOR", Roles: access.RoleFile(firstAdministratorRoleFile),
		Global: []accesstypes.Role{"Administrator"}, EveryDomain: []accesstypes.Role{"TenantAdministrator"},
	}
	wantNames := []string{string(accesstypes.SuperAdministrator), "Administrator", "TenantAdministrator"}
	for _, tt := range []struct {
		name   string
		method string
		call   func(api FirstAdministratorInviter) (*session.FirstAdministrator, error)
	}{
		{name: "Invite", method: "InviteFirstAdministrator", call: func(api FirstAdministratorInviter) (*session.FirstAdministrator, error) {
			return first.Invite(t.Context(), api, users, "ada@lakeside.example")
		}},
		{name: "Reinvite", method: "ReinviteFirstAdministrator", call: func(api FirstAdministratorInviter) (*session.FirstAdministrator, error) {
			return first.Reinvite(t.Context(), api, users, "ada@lakeside.example")
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			api := &recordingInviter{}
			got, err := tt.call(api)
			if err != nil {
				t.Fatalf("%s() error = %v", tt.name, err)
			}
			if got.Email != "ada@lakeside.example" {
				t.Errorf("%s() = %+v, want the inviter's answer", tt.name, got)
			}
			if len(api.calls) != 1 {
				t.Fatalf("%s() asked the inviter %d time(s), want once: %+v", tt.name, len(api.calls), api.calls)
			}
			call := api.calls[0]
			if call.method != tt.method || call.roles != session.RoleHolders(users) || call.req.Email != "ada@lakeside.example" || !slices.Equal(call.req.RoleNames, wantNames) {
				t.Errorf("%s() asked %s with %v, %+v; want %s with the user manager it was handed, the address and %q", tt.name, call.method, call.roles, call.req, tt.method, wantNames)
			}

			failing := &recordingInviter{err: errors.New("the mailbox refused")}
			if _, err := tt.call(failing); err == nil || !strings.Contains(err.Error(), "the staff auth's first administrator (APP_STAFF_ADMINISTRATOR)") || !strings.Contains(err.Error(), "the mailbox refused") {
				t.Errorf("%s() error = %v, want the inviter's error wrapped with the auth and its setting", tt.name, err)
			}
		})
	}

	undefined := &FirstAdministrator{Auth: "staff", Variable: "APP_STAFF_ADMINISTRATOR", Roles: access.RoleFile(firstAdministratorRoleFile), Global: []accesstypes.Role{"Operator"}}
	api := &recordingInviter{}
	if _, err := undefined.Invite(t.Context(), api, users, "ada@lakeside.example"); err == nil {
		t.Error("Invite() with a role the file does not define = nil, want the refusal")
	}
	if _, err := undefined.Reinvite(t.Context(), api, users, "ada@lakeside.example"); err == nil {
		t.Error("Reinvite() with a role the file does not define = nil, want the refusal")
	}
	if len(api.calls) != 0 {
		t.Errorf("a role the file does not define asked the inviter %d time(s), want none", len(api.calls))
	}
}
