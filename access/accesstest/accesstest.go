// Package accesstest holds what an application's tests put in the permission engine's
// place, and the waits and the proofs they make against the real one: a controller that
// answers scripted grants, a wait for a person's tenants to show in the engine's
// snapshot, and the proof that a role file still carries the conditional grant a case
// stands on.
package accesstest

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/accesstypes"
)

// Scripted answers access.Controller's permission checks from scripted grants: a
// permission the map grants is granted on every resource, in every scope, to every user
// and role, and any other is denied. Its user manager names one role, whatever the
// scope, and tenantAdministrators are the roles it says administer a tenant. Every other
// method of the Controller panics, through the embedded nil interface, keeping the
// stand-in honest about what the code under test draws on.
func Scripted(grants map[accesstypes.Permission]bool, tenantAdministrators []accesstypes.Role) access.Controller {
	return &scripted{grants: grants, tenantAdministrators: tenantAdministrators}
}

// scripted is the Controller Scripted answers.
type scripted struct {
	access.Controller
	grants               map[accesstypes.Permission]bool
	tenantAdministrators []accesstypes.Role
}

// ForUser checks a user's permissions against the scripted grants.
func (s *scripted) ForUser(user accesstypes.User) *access.UserChecker {
	return access.NewUserChecker(s, user)
}

// ForRole checks a role's permissions against the scripted grants.
func (s *scripted) ForRole(role accesstypes.Role) *access.RoleChecker {
	return access.NewRoleChecker(s, role)
}

// TenantAdministratorRoles answers the roles whose holders administer a tenant, as the
// engine of the auth under test is told them.
func (s *scripted) TenantAdministratorRoles() []accesstypes.Role {
	return s.tenantAdministrators
}

// UserManager answers the one question a generated handler asks the engine's user
// manager: the roles that exist in a scope, which the generated management lists for a
// role picker. Every other method panics, through the embedded nil interface.
func (s *scripted) UserManager() access.UserManager {
	return scriptedUsers{}
}

// UserHasGrants answers the concealed-domain foothold question: the scripted grants are
// domain-blind, so any grant at all is a foothold in every domain, and a script with no
// grant has none.
func (s *scripted) UserHasGrants(_ context.Context, _ accesstypes.User, _ accesstypes.Scope) (bool, error) {
	return len(s.grants) > 0, nil
}

// CheckUserResources decides each resource by the scripted grants.
func (s *scripted) CheckUserResources(_ context.Context, _ accesstypes.Environment, _ accesstypes.User, _ accesstypes.Scope, perm accesstypes.Permission, resources ...accesstypes.Resource) (accesstypes.Decisions, error) {
	return s.decide(perm, resources), nil
}

// CheckRoleResources decides each resource by the scripted grants.
func (s *scripted) CheckRoleResources(_ context.Context, _ accesstypes.Environment, _ accesstypes.Role, _ accesstypes.Scope, perm accesstypes.Permission, resources ...accesstypes.Resource) (accesstypes.Decisions, error) {
	return s.decide(perm, resources), nil
}

// decide grants every resource where the script grants the permission, and denies it
// everywhere else.
func (s *scripted) decide(perm accesstypes.Permission, resources []accesstypes.Resource) accesstypes.Decisions {
	decisions := make(accesstypes.Decisions, len(resources))
	for _, res := range resources {
		if s.grants[perm] {
			decisions[res] = accesstypes.Granted()
		} else {
			decisions[res] = accesstypes.Denied()
		}
	}

	return decisions
}

// scriptedUsers scripts the roles of a scope: one, whatever the scope.
type scriptedUsers struct {
	access.UserManager
}

// Roles answers one role, whatever the scope.
func (scriptedUsers) Roles(context.Context, accesstypes.PolicyScope) ([]access.RoleInfo, error) {
	return []access.RoleInfo{{Name: "Scripted", Description: "A scripted role."}}, nil
}

// domainWait is how long WaitForDomains waits for the engine's snapshot, and how often
// it asks.
const (
	domainWait = 15 * time.Second
	domainPoll = 50 * time.Millisecond
)

// WaitForDomains blocks until the engine's snapshot reports the user's footholds in
// every tenant of want, asked the way the served stack asks (UserHasGrants in the
// tenant's scope, the user named by the id of their account): the store's writes signal
// a reload, but the swap is asynchronous. It fails the test when the snapshot does not
// show them within fifteen seconds.
func WaitForDomains(ctx context.Context, t *testing.T, client access.Controller, user accesstypes.User, want []accesstypes.Domain) {
	t.Helper()

	deadline := time.Now().Add(domainWait)
	for {
		domains, err := footholds(ctx, client, user, want)
		if err == nil && slices.Equal(domains, want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("policy snapshot never became visible; last domains for %s: %v (err %v)", user, domains, err)
		}
		time.Sleep(domainPoll)
	}
}

// footholds lists the tenants of among where the user holds at least one grant, in
// among's order.
func footholds(ctx context.Context, client access.Controller, user accesstypes.User, among []accesstypes.Domain) ([]accesstypes.Domain, error) {
	var domains []accesstypes.Domain
	for _, domain := range among {
		has, err := client.UserHasGrants(ctx, user, accesstypes.DomainScope(domain))
		if err != nil {
			return nil, errors.Wrap(err, "access.Controller.UserHasGrants()")
		}
		if has {
			domains = append(domains, domain)
		}
	}

	return domains, nil
}

// ProvesGrant names the conditional grant a test case proves. It parses the auth's role
// file (<auth>.Roles(), the file embedded in the auth package) and fails unless a grant for
// the role, permission, and resource carries exactly that condition text, so a case whose
// grant is gone or reworded fails here even when nobody ran impulse check, whose
// conditions-proven check reads these calls to find the conditional grants no case names.
// Write the file as the auth package's Roles() call and the coordinates as literals: the
// check reads them from the source.
func ProvesGrant(t *testing.T, roles access.RoleFile, role accesstypes.Role, permission accesstypes.Permission, res accesstypes.Resource, condition string) {
	t.Helper()

	parsed, err := roles.Parse()
	if err != nil {
		t.Fatalf("parsing the role file: %v", err)
	}
	var conditions []string
	for _, r := range slices.Concat(parsed.Roles.Global, parsed.Roles.Domain) {
		if r.Name != role {
			continue
		}
		for _, g := range r.Permissions[permission] {
			if g.Resource != res {
				continue
			}
			if g.Condition == condition {
				return
			}
			conditions = append(conditions, g.Condition)
		}
	}
	t.Fatalf("no %s grant of the %s role on %s carries the condition %q (the file's conditions there: %q); the case proves a grant the file no longer carries", permission, role, res, condition, conditions)
}
