package identity

import (
	"context"
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/cast"
	"github.com/impulseframework/impulse/httpio"
	"github.com/impulseframework/impulse/session"
	"github.com/impulseframework/impulse/session/sessionstorage"
)

// CastAccounts is what seeding a persona cast asks of the auth's session manager: the
// three methods of session.AuthAPI that read an account by its id and by its login and
// create one.
type CastAccounts interface {
	// User reads the account under an id.
	User(ctx context.Context, userID impulse.UUID) (*sessionstorage.SessionUser, error)
	// UserByUsername reads the account under a login.
	UserByUsername(ctx context.Context, username string) (*sessionstorage.SessionUser, error)
	// CreateSessionUser creates an account.
	CreateSessionUser(ctx context.Context, req *session.CreateUserRequest, customData ...*session.NoCustomData) (impulse.UUID, error)
}

// CastRoles is what seeding a persona cast asks of the auth's user manager
// (access.UserManager): the roles an account holds, and the roles given to it.
type CastRoles interface {
	// UserRoles answers the roles an account holds in each place asked.
	UserRoles(ctx context.Context, user accesstypes.User, scopes ...accesstypes.PolicyScope) (accesstypes.RoleCollection, error)
	// AddUserRoles gives an account roles in one place.
	AddUserRoles(ctx context.Context, scope accesstypes.PolicyScope, user accesstypes.User, roles ...accesstypes.Role) error
}

// CastTenants is what giving a persona its roles in one tenant asks of the tenant names
// the seed is handed (CastSeed.Tenants): the tenants, and the name of each, among which
// the seed finds the tenant a persona's entry names. The application's tenant roster
// (resource.TenantRoster) is one.
type CastTenants interface {
	session.TenantNamer
	// Domains lists the tenants.
	Domains(ctx context.Context) ([]accesstypes.Domain, error)
}

// tenantSeat is the roles a persona's entry names in one tenant: the tenant's name as the
// entry gives it and its domain, found by that name.
type tenantSeat struct {
	name   string
	domain accesstypes.Domain
	roles  []accesstypes.Role
}

// CastSeed is what an auth's persona cast is seeded through.
type CastSeed struct {
	// Auth is the auth's name: the seed chooses each persona's id from it and the login
	// (session.SeedUserID), and the sentences name it.
	Auth string
	// Roles is the auth's role file: a role a persona names is given where the file
	// defines it.
	Roles access.RoleFile
	// Accounts is the API of the auth's session manager and Users the auth's user manager.
	Accounts CastAccounts
	Users    CastRoles
	// Tenants is what names the application's tenants, among which the seed finds by its
	// name each tenant a persona's entry names its roles in (tenantRoles): the auth's own
	// (session.AuthAPI.TenantNames), which the data level sets to the application's tenant
	// roster (SetTenantNames). The roster lists its tenants (CastTenants). Nil where the
	// application names no tenants, and there a cast that names one is refused, as it is
	// when what is handed lists no tenants.
	Tenants session.TenantNamer
}

// Seed reads the cast in file and seeds it, saying each role it gives on out. The cast
// is read and checked as cast.json is (cast.ReadCast): a password-less user under each
// persona's login, with the persona's name and address, holding the roles its entry
// names, a global role in the global partition and a domain role in every tenant domain,
// as the first administrator's roles are; a persona its entry names a super
// administrator holds the framework's role (accesstypes.SuperAdministrator) in the global
// partition. The roles its entry names in one tenant (tenantRoles) it holds in that
// tenant alone, each a role the role file defines as a tenant's, in the tenant found by
// its name among the tenant names handed (Tenants): where no tenant is named so, or more
// than one is, the entry is refused, naming the persona and the tenant, and so is a
// tenant named where the seed was handed no tenants to find it among. A role is held by
// the id of an account, so the seed chooses the id of a persona's account
// (session.SeedUserID, the same on every run), writes the roles under it, and creates the
// user under it last: a run that stops between the two is repeated at the next deploy.
//
// A persona seeded earlier is brought up to its entry: the account under the id the seed
// chose, whatever login it carries now, is given every role the entry names that it does
// not hold, so a role added to the cast reaches the environments seeded before it at the
// next deploy, and a persona added to the cast arrives then too. Nothing is taken: a
// role that left the cast stays on the account until somebody removes it. A role the
// account holds now, of its own or through a group, is left as it is, the period it is
// held for included, so a run over an unchanged cast writes nothing; a role it held for
// a period that has ended or has not begun is not held, and is given with no period. A
// user of another id who holds a persona's login is not the seed's: it is given nothing,
// since the seed never gives a role to an account because of the name it carries.
//
// It says each role it gives on out, one line each, and nothing where there is nothing to
// give, and answers how many users it created; with no writer it refuses before it reads
// or writes anything (io.Discard says nothing). The persona sign-in links the provider's
// identity to the user of the same login at the first sign-in (the method is invite
// only, as every sign-in method starts, and declares seeded users), so a persona the
// seed never made is refused there.
func (s *CastSeed) Seed(ctx context.Context, out io.Writer, file []byte) (created int, err error) {
	if out == nil {
		return 0, errors.New("the cast's seed was handed no writer to say the roles it gives on: hand it the command's output, or io.Discard to say nothing")
	}
	declared, err := cast.ReadCast(file)
	if err != nil {
		return 0, errors.Wrap(err, "cast.ReadCast()")
	}
	roles, err := s.Roles.Parse()
	if err != nil {
		return 0, errors.Wrap(err, "access.RoleFile.Parse()")
	}
	for i := range declared.Personas {
		p := &declared.Personas[i]
		id := session.SeedUserID(s.Auth, p.Login)
		seeded, taken, err := s.personaAccount(ctx, p.Login, id)
		if err != nil {
			return created, err
		}
		if taken {
			continue
		}
		if err := s.seatPersona(ctx, out, roles, p, id); err != nil {
			return created, err
		}
		if seeded {
			continue
		}
		req := &session.CreateUserRequest{
			ID: impulse.NullUUIDFromUUID(id), Username: p.Login, Password: nil, Disabled: false,
			Email: optional(p.Email), Name: optional(p.Name),
		}
		if _, err := s.Accounts.CreateSessionUser(ctx, req); err != nil {
			return created, errors.Wrapf(err, "session.AuthAPI.CreateSessionUser(): %s", p.Login)
		}
		created++
	}

	return created, nil
}

// personaAccount reports what stands where a persona's account goes: seeded, when the
// account the seed made for it exists, the one under the id the seed chose, under the
// persona's login or, for a persona renamed since, under another; and taken, when there
// is no such account and a user of another id holds the persona's login, an account the
// seed did not make and leaves as it is.
func (s *CastSeed) personaAccount(ctx context.Context, login string, id impulse.UUID) (seeded, taken bool, err error) {
	if _, err := s.Accounts.User(ctx, id); err == nil {
		return true, false, nil
	} else if !httpio.HasNotFound(err) {
		return false, false, errors.Wrapf(err, "session.AuthAPI.User(): the account the seed chose for %s", login)
	}
	if _, err := s.Accounts.UserByUsername(ctx, login); err == nil {
		return false, true, nil
	} else if !httpio.HasNotFound(err) {
		return false, false, errors.Wrapf(err, "session.AuthAPI.UserByUsername(): %s", login)
	}

	return false, false, nil
}

// seatPersona brings a persona's account up to the roles its entry names, each role
// where the role file holds it: a global role in the global partition, a domain role in
// every tenant domain, and a role named in one tenant there alone. The Super
// Administrator role is the framework's, in no role file, and is held in the global
// partition. Any other role the file does not define is refused, and so is a role named
// in one tenant that the file does not define as a tenant's, since the seed names
// nothing the release does not. Every tenant is found before a role is given, so a
// refused entry gives nothing.
func (s *CastSeed) seatPersona(ctx context.Context, out io.Writer, roles *access.RoleConfig, p *cast.Persona, userID impulse.UUID) error {
	var global, everyDomain []accesstypes.Role
	for _, name := range p.Roles {
		role := accesstypes.Role(name)
		switch {
		case role == accesstypes.SuperAdministrator, definesRole(roles.Roles.Global, role):
			global = append(global, role)
		case definesRole(roles.Roles.Domain, role):
			everyDomain = append(everyDomain, role)
		default:
			return errors.Newf("cast.json: the persona %s holds the role %q, which the %s auth's role file does not define", p.Login, name, s.Auth)
		}
	}
	inTenants, err := s.tenantRoles(ctx, roles, p)
	if err != nil {
		return err
	}
	user := accesstypes.User(userID.String())
	if err := s.givePersona(ctx, out, p.Login, user, accesstypes.GlobalPolicyScope(), global, ""); err != nil {
		return err
	}
	if err := s.givePersona(ctx, out, p.Login, user, accesstypes.EveryDomainPolicyScope(), everyDomain, " in every tenant domain"); err != nil {
		return err
	}
	for _, held := range inTenants {
		if err := s.givePersona(ctx, out, p.Login, user, accesstypes.DomainPolicyScope(held.domain), held.roles, " in the tenant "+held.name); err != nil {
			return err
		}
	}

	return nil
}

// tenantRoles is the roles a persona's entry names in one tenant each, in the order of
// the tenants' names, each tenant found by its name (tenantNamed). A role the role file
// does not define as a tenant's is refused, a role of the whole application and the
// Super Administrator role included.
func (s *CastSeed) tenantRoles(ctx context.Context, roles *access.RoleConfig, p *cast.Persona) ([]tenantSeat, error) {
	seats := make([]tenantSeat, 0, len(p.TenantRoles))
	for _, name := range slices.Sorted(maps.Keys(p.TenantRoles)) {
		held := make([]accesstypes.Role, 0, len(p.TenantRoles[name]))
		for _, named := range p.TenantRoles[name] {
			role := accesstypes.Role(named)
			if !definesRole(roles.Roles.Domain, role) {
				return nil, errors.Newf("cast.json: the persona %s holds the role %q in %q, which the %s auth's role file does not define as a tenant's role", p.Login, named, name, s.Auth)
			}
			held = append(held, role)
		}
		domain, err := s.tenantNamed(ctx, p.Login, name)
		if err != nil {
			return nil, err
		}
		seats = append(seats, tenantSeat{name: name, domain: domain, roles: held})
	}

	return seats, nil
}

// tenantNamed finds the tenant a persona's entry names among the tenants the seed was
// handed (Tenants), by its name as each is named there. A name no tenant has and a name
// more than one tenant has are refused, naming the persona and the tenant, as
// is a name where the seed was handed nothing that lists the tenants.
func (s *CastSeed) tenantNamed(ctx context.Context, login, name string) (accesstypes.Domain, error) {
	if s.Tenants == nil {
		return "", errors.Newf("cast.json: the persona %s holds roles in %q, but the seed was handed no tenants to find it among: "+
			"set Tenants on identity.CastSeed to the auth's tenant names (session.AuthAPI.TenantNames, which the data level sets to the application's tenant roster)", login, name)
	}
	tenants, ok := s.Tenants.(CastTenants)
	if !ok {
		return "", errors.Newf("cast.json: the persona %s holds roles in %q, but the tenant names the seed was handed do not list the tenants: "+
			"hand it the application's tenant roster (resource.TenantRoster)", login, name)
	}
	domains, err := tenants.Domains(ctx)
	if err != nil {
		return "", errors.Wrapf(err, "identity.CastTenants.Domains(): the tenant %q of the persona %s", name, login)
	}
	var found []accesstypes.Domain
	for _, domain := range domains {
		if tenants.Name(domain) == name {
			found = append(found, domain)
		}
	}
	switch len(found) {
	case 0:
		return "", errors.Newf("cast.json: the persona %s holds roles in %q, but no tenant is named %q", login, name, name)
	case 1:
		return found[0], nil
	default:
		return "", errors.Newf("cast.json: the persona %s holds roles in %q, but %d tenants are named %q", login, name, len(found), name)
	}
}

// givePersona gives a persona's account the roles its entry names in one place that the
// account does not hold there now, and says each on out, a tenant's role with the words
// that say where it is held (where): in every tenant domain, or in the one tenant by its
// name. A role the account holds, of its own or through a group, is not written again, so
// it keeps the period it is held for; nothing the entry does not name is touched.
func (s *CastSeed) givePersona(ctx context.Context, out io.Writer, login string, user accesstypes.User, scope accesstypes.PolicyScope, named []accesstypes.Role, where string) error {
	if len(named) == 0 {
		return nil
	}
	held, err := s.Users.UserRoles(ctx, user, scope)
	if err != nil {
		return errors.Wrapf(err, "access.UserManager.UserRoles(): %s", login)
	}
	holds := held[scope]
	for _, role := range named {
		if slices.Contains(holds, role) {
			continue
		}
		if err := s.Users.AddUserRoles(ctx, scope, user, role); err != nil {
			return errors.Wrapf(err, "access.UserManager.AddUserRoles(): %s, the role %s%s", login, role, where)
		}
		holds = append(holds, role)
		fmt.Fprintf(out, "Gave the %s auth's persona %s the role %s%s\n", s.Auth, login, role, where)
	}

	return nil
}

// optional is a value of a persona's entry as an account takes it: nil where the entry
// leaves it empty.
func optional(value string) *string {
	if value == "" {
		return nil
	}

	return &value
}

// definesRole reports whether the role file defines the role at the scope.
func definesRole(defined []*access.Role, role accesstypes.Role) bool {
	for _, r := range defined {
		if r.Name == role {
			return true
		}
	}

	return false
}
