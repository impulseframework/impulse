package check

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/go-playground/errors/v5"

	"github.com/impulseframework/impulse/accesstypes/condition"
	"github.com/impulseframework/impulse/app"
)

// tenantAccounts holds the grants a tenant's role carries on the generated methods that
// act on a person's account: the methods that change it, and the one that mails its
// person a password reset link. An account is one for the whole application, and one
// party manages it: the tenant whose directory the person signs in through, otherwise
// the one tenant the person holds roles in, otherwise the application's own
// administrators. The person a tenant's administrator disables, renames or deletes is
// disabled, renamed or deleted for every tenant that holds them and for the
// application's own staff. The generated management leaves what a tenant may do to such
// a person to the role file, as a condition on the method's grant over the facts the
// tenant's list of people carries (managedHere, managedByAnotherDirectory), so the rule
// can differ between applications. A grant with no condition that reads the person's
// row states no rule at all: every tenant's administrator may then act on any account in
// their tenant's list of people. The check names each such grant.
type tenantAccounts struct{}

// tenantAccountsName is the check's name.
const tenantAccountsName = "tenant-accounts"

func (tenantAccounts) Name() string { return tenantAccountsName }

func (tenantAccounts) Describe() string {
	return "every grant a tenant's role carries on a generated method that changes a person's account or mails them a password reset link (disable, enable, delete, rename, set the address, require a password change, end a session, end the sessions, forget the trusted devices, revoke a token, revoke every token, unlink a sign-in identity, remove the password, send a password reset link) carries a condition that reads the person's row"
}

// Meaning explains the obligation for the handoff brief.
func (tenantAccounts) Meaning() string {
	return "A person's account is one for the whole application, and one party manages it: the tenant whose directory the person signs in through, otherwise the one tenant the person holds roles in, otherwise the application's own administrators. The generated management leaves what a tenant may do to a person to the role file: each tenant method that changes an account, or mails its person a password reset link, names a row of the tenant's list of people (`<Auth><Tenant>Users`), whose facts a grant's condition reads. `managedHere` says this tenant manages the account, and `managedByAnotherDirectory` says the person signs in through another tenant's directory. `heldElsewhere`, `heldGlobally`, `heldHere` and `heldInEveryTenant` say where the person holds roles. Give a domain role each account method under `managedHere = true` and the reset link under `managedHere = true OR managedByAnotherDirectory = false` (the skeletons' rule), or under the condition your application's rule is. A grant with no condition, or with one that reads the request or the clock alone, states no rule about the person, and each line under the check names one. Every conditional grant is then proven by a test case (`conditions-proven`)."
}

const (
	// accountUser ends the name of a method that acts on the person's account as a whole.
	accountUser = "User"
	// accountSet opens the name of a method that writes one thing on the person's account.
	accountSet = "Set"
	// accountRevoke opens the name of a method that revokes what the person's account holds.
	accountRevoke = "Revoke"
)

// tenantAccountActs are the generated tenant methods that act on a person's account (the
// methods that change it, and the one that mails its person a password reset link), as
// the generator names them around the auth and the tenant record: the whole
// application's method name with the tenant record's name after the auth's. The methods
// that give or take a role in the tenant, invite to it or withdraw its invitation change
// what is the tenant's own and are not among them.
var tenantAccountActs = []struct{ before, after string }{
	{"Disable", accountUser},
	{"Enable", accountUser},
	{"Delete", accountUser},
	{"Rename", accountUser},
	{accountSet, "UserName"},
	{accountSet, "UserEmail"},
	{"Require", "PasswordChange"},
	{"End", "Session"},
	{"End", "UserSessions"},
	{accountRevoke, "UserTrustedDevices"},
	{accountRevoke, "UserTokens"},
	{accountRevoke, "SessionToken"},
	{"Unlink", "SessionIdentity"},
	{"Remove", "Password"},
	{"Send", "UserPasswordResetLink"},
}

// tenantAccountMethods names the methods that act on an account in one auth's management
// under one tenant record.
func tenantAccountMethods(auth, tenant string) []string {
	methods := make([]string, 0, len(tenantAccountActs))
	for _, act := range tenantAccountActs {
		methods = append(methods, act.before+pascal(auth)+tenant+act.after)
	}

	return methods
}

func (c tenantAccounts) Run(_ context.Context, env *Env) Result {
	a := env.App
	methods := managedTenantMethods(a)
	if len(methods) == 0 {
		return skip(c.Name(), "no program generates the management of an auth's people beside a tenant record")
	}

	var details, lines []string
	held := 0
	for _, f := range engineRolesFiles(a) {
		account := methods[f.Auth.Path]
		if len(account) == 0 {
			continue
		}
		doc, err := readRolesFile(a.Abs(f.Path))
		if err != nil {
			details = append(details, fmt.Sprintf("%s: cannot be read: %v", f.Path, errors.Cause(err)))

			continue
		}
		heldHere := 0
		for _, role := range doc.Roles.Domain {
			for _, g := range role.Permissions["Execute"] {
				if !slices.Contains(account, g.Resource) {
					continue
				}
				if problem := accountGrantProblem(g.Condition); problem != "" {
					details = append(details, fmt.Sprintf("%s: the tenant role %s is granted Execute on %s %s, so every tenant's holder of the role may act on the account of a person their tenant does not manage; state the application's rule in the grant's condition over the person's row (managedHere = true keeps an account to the tenant that manages it; for the reset link, managedHere = true OR managedByAnotherDirectory = false leaves out only a person another tenant's directory manages)", f.Path, role.Name, g.Resource, problem))

					continue
				}
				heldHere++
			}
		}
		held += heldHere
		lines = append(lines, fmt.Sprintf("%s: %d grant(s) on the %s auth's account methods, each under a condition that reads the person's row", f.Path, heldHere, f.Auth.Name))
	}
	if len(details) > 0 {
		return fail(c.Name(), fmt.Sprintf("%d grant(s) let a tenant act on a person's account with no rule about the person", len(details)), details...)
	}

	return passWithDetails(c.Name(), fmt.Sprintf("%d grant(s) of a tenant's roles on the methods that act on a person's account, each under a condition that reads the person's row", held), lines...)
}

// accountGrantProblem says what a grant's condition lacks, or nothing where it reads the
// person's row.
func accountGrantProblem(text string) string {
	if strings.TrimSpace(text) == "" {
		return "with no condition"
	}
	expr, err := condition.Parse(text)
	if err != nil {
		// The roles-file check names a condition the engine cannot read.
		return fmt.Sprintf("under %q, which does not parse", text)
	}
	if len(condition.PreImageBindings(expr)) == 0 {
		return fmt.Sprintf("under %q, which reads nothing of the person's row", text)
	}

	return ""
}

// managedTenantMethods lists, by auth package path, the tenant methods that act on an
// account that the application's programs generate: for each site whose program generates the
// management of its auths' people (GenerateIdentity) and whose resource package declares
// a tenant record, the methods of each auth its outlets declare.
func managedTenantMethods(a *app.App) map[string][]string {
	methods := map[string][]string{}
	p := a.Profile()
	for i := range p.Sites {
		site := &p.Sites[i]
		if site.Generator == nil || site.Generator.IdentityDir() == "" || !site.Tenanted() {
			continue
		}
		outlets := site.AllOutlets()
		for j := range outlets {
			auth := outlets[j].Auth
			if auth == nil {
				continue
			}
			for k := range a.AuthPackages {
				pkg := &a.AuthPackages[k]
				if pkg.Path != auth.ImportPath {
					continue
				}
				for _, method := range tenantAccountMethods(pkg.Name, site.TenantRecord.Name) {
					if !slices.Contains(methods[pkg.Path], method) {
						methods[pkg.Path] = append(methods[pkg.Path], method)
					}
				}
			}
		}
	}
	for path := range methods {
		sort.Strings(methods[path])
	}

	return methods
}
