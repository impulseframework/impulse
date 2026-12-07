package accesstest

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/accesstypes"
)

// grantWait is how long a decision of a role file's grant is asked for before the last
// answer stands, and decisionPoll how often it is asked.
const (
	grantWait    = 15 * time.Second
	decisionPoll = 50 * time.Millisecond
)

// ServesUnconditionalGrants proves that an engine serves a role file: for every role of the
// file at its scope, a global role in the global scope and a domain role in tenant, and
// every grant of it that holds under no condition, with each of its fields, the engine
// answers granted for a login holding the role. The expectation is the file itself; what
// the call proves is that the file reached the engine it was opened with
// (access.WithDefaultRoles) and that the engine serves it. A conditional grant is left
// out, since its answer depends on a row: the case that names it through ProvesGrant
// proves it. tenant is a tenant of the test database; the empty domain says the
// application has no tenants, and a role file that declares a domain role then fails the
// test. Each role is a subtest of its own, named for the role and run in parallel.
func ServesUnconditionalGrants(ctx context.Context, t *testing.T, engine *access.Client, roles access.RoleFile, tenant accesstypes.Domain) {
	t.Helper()

	config, err := roles.Parse()
	if err != nil {
		t.Fatalf("parsing the role file: %v", err)
	}
	rows := unconditionalRows(accesstypes.GlobalScope(), config.Roles.Global)
	if tenant == "" && len(config.Roles.Domain) > 0 {
		t.Fatalf("the role file declares %d domain role(s), but this application has no tenants: hand the call a tenant of the test database, in which a domain role is held and asked about", len(config.Roles.Domain))
	}
	if tenant != "" {
		rows = append(rows, unconditionalRows(accesstypes.DomainScope(tenant), config.Roles.Domain)...)
	}
	for i := range rows {
		row := &rows[i]
		t.Run(string(row.role), func(t *testing.T) {
			t.Parallel()

			checkGrantsServed(ctx, t, engine, row)
		})
	}
}

// grantRow is one role of a role file with its unconditional grants, each expanded to the
// resources the engine is asked about: the base resource and one per field.
type grantRow struct {
	scope  accesstypes.Scope
	role   accesstypes.Role
	grants []grantResources
}

// grantResources is one unconditional grant as the engine sees it.
type grantResources struct {
	permission accesstypes.Permission
	resources  []accesstypes.Resource
}

// unconditionalRows expands the roles into one row per role at its scope, carrying the
// unconditional grants alone: a conditional grant's answer depends on a row and belongs to
// the case that names it.
func unconditionalRows(scope accesstypes.Scope, roles []*access.Role) []grantRow {
	rows := make([]grantRow, 0, len(roles))
	for _, r := range roles {
		row := grantRow{scope: scope, role: r.Name}
		for _, p := range slices.Sorted(maps.Keys(r.Permissions)) {
			for _, g := range r.Permissions[p] {
				if g.Condition != "" {
					continue
				}
				resources := make([]accesstypes.Resource, 0, 1+len(g.Fields))
				resources = append(resources, g.Resource)
				for _, f := range g.Fields {
					resources = append(resources, accesstypes.Resource(string(g.Resource)+"."+string(f)))
				}
				row.grants = append(row.grants, grantResources{permission: p, resources: resources})
			}
		}
		rows = append(rows, row)
	}

	return rows
}

// checkGrantsServed assigns the row's role to a login of its own, the membership held
// where the row's scope is, and asks the engine about every resource of every
// unconditional grant. The store write signals a snapshot reload and the swap is
// asynchronous, so each decision is polled until it is granted or the deadline passes,
// when the last answer stands.
func checkGrantsServed(ctx context.Context, t *testing.T, engine *access.Client, row *grantRow) {
	t.Helper()

	user := accesstypes.User("grants-" + strings.ToLower(string(row.role)))
	if err := engine.UserManager().AddUserRoles(ctx, row.scope.PolicyScope(), user, row.role); err != nil {
		t.Fatalf("AddUserRoles(%s, %s) error = %v", user, row.role, err)
	}
	checker := engine.ForUser(user)
	deadline := time.Now().Add(grantWait)
	for _, g := range row.grants {
		for _, res := range g.resources {
			decision := Decision(ctx, t, checker, row.scope, g.permission, res, deadline)
			if !decision.IsGranted() {
				t.Errorf("%s %s for a login holding %s = %s, want granted: the role file grants it and the engine does not serve it", g.permission, res, row.role, decision)
			}
		}
	}
}

// Decision polls one decision of the engine until it is granted or the deadline passes,
// when the last answer stands: a store write signals a reload of the engine's snapshot,
// and the swap is asynchronous.
func Decision(ctx context.Context, t *testing.T, checker *access.UserChecker, scope accesstypes.Scope, permission accesstypes.Permission, res accesstypes.Resource, deadline time.Time) accesstypes.Decision {
	t.Helper()

	for {
		decisions, err := checker.Check(ctx, accesstypes.NewEnvironment().WithNow(time.Now()), scope, permission, res)
		if err != nil {
			t.Fatalf("Check(%s, %s) error = %v", permission, res, err)
		}
		if d := decisions[res]; d.IsGranted() || time.Now().After(deadline) {
			return d
		}
		time.Sleep(decisionPoll)
	}
}
