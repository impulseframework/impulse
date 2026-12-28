package check

import (
	"context"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/accesstypes"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cast"
)

// personaCast verifies that every Auth registering the persona method (oidc.SignIn) has
// the cast beside it that the method's sign-in links to and the deploy registers with
// the persona provider: pkg/auth/<name>/cast.json exists, parses the way the migrate
// command seeds it and the registration sends it (cast.ReadCast: at least one
// persona, every login lowercase letters, digits, dots, underscores and hyphens starting
// with a letter, no login twice), and every role a persona names is a role the auth's
// role file defines, since SeedCast seats each persona in its roles and a role the file
// does not define grants nothing, or the Super Administrator role, which the framework
// defines in every auth and no role file does (accesstypes.SuperAdministrator): SeedCast
// seats that persona in the global partition, the one place the role is held. Every
// role a persona names in one tenant (tenantRoles) is one the role file defines as a
// tenant's role, and an application that has no tenants names none. An Auth without the
// persona method holds no cast.
type personaCast struct{}

// personaCastName is the check's name.
const personaCastName = "persona-cast"

func (personaCast) Name() string {
	return personaCastName
}

func (personaCast) Describe() string {
	return "every Auth registering the persona method (oidc.SignIn) has its cast beside it (pkg/auth/<name>/cast.json): the file parses the way the migrate command seeds it and the deploy registers it (at least one persona, logins in the one grammar, no login twice), every role a persona names is defined in the auth's role file or is the framework's SuperAdministrator, and every role a persona names in one tenant (tenantRoles) is a tenant's role, in an application that has tenants"
}

func (c personaCast) Run(_ context.Context, env *Env) Result {
	a := env.App
	var details, casts []string
	for i := range a.Auths {
		auth := &a.Auths[i]
		if !registersPersona(auth) {
			continue
		}
		dir := path.Dir(auth.File)
		rel := path.Join(dir, cast.CastFile)
		data, err := os.ReadFile(a.Abs(rel))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			details = append(details, fmt.Sprintf("%s does not exist; the %s registers the persona method, whose sign-in links to the personas the cast names and whose deploy registers them with the provider (impulse add method persona writes an empty cast to fill in)", rel, authLabel(auth)))

			continue
		case err != nil:
			details = append(details, fmt.Sprintf("%s: cannot be read: %v", rel, errors.Cause(err)))

			continue
		}
		declared, err := cast.ReadCast(data)
		if err != nil {
			details = append(details, fmt.Sprintf("%s: %s", rel, errors.Cause(err)))

			continue
		}
		details = append(details, undefinedRoles(a, dir, rel, declared)...)
		casts = append(casts, fmt.Sprintf("%s (%d persona(s))", rel, len(declared.Personas)))
	}
	if len(casts) == 0 && len(details) == 0 {
		return skip(c.Name(), "no Auth registers the persona method (oidc.SignIn)")
	}
	if len(details) > 0 {
		return fail(c.Name(), fmt.Sprintf("%d finding(s) in the persona cast(s)", len(details)), details...)
	}

	return pass(c.Name(), fmt.Sprintf("%d cast(s) name their personas and the roles seated: %s", len(casts), strings.Join(casts, ", ")))
}

// registersPersona reports an Auth with the persona method registered on it.
func registersPersona(auth *app.Auth) bool {
	for i := range auth.Methods {
		if auth.Methods[i].Kind == app.MethodPersona {
			return true
		}
	}

	return false
}

// roleNames is the role names a role file defines, by where each is held: a role of the
// whole application (global) and a tenant's role (domain).
type roleNames struct {
	global, domain map[string]bool
}

// definedRoles is the role names a role file defines, in each scope.
func definedRoles(abs string) (*roleNames, error) {
	data, err := os.ReadFile(abs)
	if err != nil {
		return nil, errors.Cause(err)
	}
	cfg, err := access.RoleFile(data).Parse()
	if err != nil {
		return nil, errors.New(refusalWords(err))
	}
	defined := &roleNames{global: map[string]bool{}, domain: map[string]bool{}}
	for _, r := range cfg.Roles.Global {
		defined.global[string(r.Name)] = true
	}
	for _, r := range cfg.Roles.Domain {
		defined.domain[string(r.Name)] = true
	}

	return defined, nil
}

// defines reports a role the file defines in either scope.
func (r *roleNames) defines(role string) bool {
	defined := r.global[role] || r.domain[role]

	return defined
}

// tenantRoleFindings is one finding per role a persona names in one tenant that the role
// file does not define as a tenant's role: a role of the whole application, the Super
// Administrator role, which the framework holds for the whole application, and a role
// the file does not define at all.
func (r *roleNames) tenantRoleFindings(castRel, rolesRel, login, tenant string, roles []string) []string {
	var details []string
	for _, role := range roles {
		if r.domain[role] {
			continue
		}
		switch {
		case accesstypes.Role(role) == accesstypes.SuperAdministrator:
			details = append(details, fmt.Sprintf("%s: persona %s names role %s in %s, the framework's role of the whole application, which is held in no tenant: name it under roles", castRel, login, role, tenant))
		case r.global[role]:
			details = append(details, fmt.Sprintf("%s: persona %s names role %s in %s, which %s defines as a role of the whole application, not of a tenant: name it under roles", castRel, login, role, tenant, rolesRel))
		default:
			details = append(details, fmt.Sprintf("%s: persona %s names role %s in %s, which %s does not define", castRel, login, role, tenant, rolesRel))
		}
	}

	return details
}

// undefinedRoles is one finding per role a persona names that the auth's role file does
// not define, and one when the roles cannot be read at all while a persona names one. A
// cast naming no role reads no role file. The Super Administrator role is defined by
// the framework in every auth, so a persona names it with no role file defining it. A
// role a persona names in one tenant (tenantRoles) is one the file defines as a tenant's
// role, which the persona holds in that tenant alone: a role of the whole application,
// the Super Administrator role included, and a role the file does not define are each a
// finding, and so is every tenant a persona names in an application that has no tenants
// (tenanted). The tenant's name is not checked: tenants are data, and the seed finds
// each by its name where it runs.
func undefinedRoles(a *app.App, dir, castRel string, declared *cast.Cast) []string {
	named := false
	for i := range declared.Personas {
		named = named || len(declared.Personas[i].Roles) > 0 || len(declared.Personas[i].TenantRoles) > 0
	}
	if !named {
		return nil
	}
	rolesRel := path.Join(dir, app.RolesFileName)
	defined, err := definedRoles(a.Abs(rolesRel))
	if err != nil {
		return []string{fmt.Sprintf("%s: the personas' roles cannot be checked against %s: %s", castRel, rolesRel, err.Error())}
	}
	tenanted := hasTenants(a)
	var details []string
	for i := range declared.Personas {
		p := &declared.Personas[i]
		for _, role := range p.Roles {
			if !defined.defines(role) && accesstypes.Role(role) != accesstypes.SuperAdministrator {
				details = append(details, fmt.Sprintf("%s: persona %s names role %s, which %s does not define", castRel, p.Login, role, rolesRel))
			}
		}
		for _, tenant := range slices.Sorted(maps.Keys(p.TenantRoles)) {
			if !tenanted {
				details = append(details, fmt.Sprintf("%s: persona %s names roles in %s, but the application has no tenants: no site's resource package declares a tenant record (@tenant), so a role is held in the whole application (roles) or nowhere", castRel, p.Login, tenant))

				continue
			}
			details = append(details, defined.tenantRoleFindings(castRel, rolesRel, p.Login, tenant, p.TenantRoles[tenant])...)
		}
	}

	return details
}

// hasTenants reports an application with tenants: a site whose resource package declares
// a tenant record.
func hasTenants(a *app.App) bool {
	p := a.Profile()
	for i := range p.Sites {
		if p.Sites[i].Tenanted() {
			return true
		}
	}

	return false
}
