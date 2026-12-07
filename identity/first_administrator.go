package identity

import (
	"context"
	"slices"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/session"
)

// FirstAdministratorInviter is what inviting an auth's first administrator asks of the
// auth's session library: the two methods of session.AuthAPI that mail the invitation
// (InviteFirstAdministrator) and mail a fresh one for a message that was lost
// (ReinviteFirstAdministrator).
type FirstAdministratorInviter interface {
	// InviteFirstAdministrator mails the first administrator's invitation while nobody
	// holds the Super Administrator role.
	InviteFirstAdministrator(ctx context.Context, roles session.RoleHolders, req *session.FirstAdministratorRequest) (*session.FirstAdministrator, error)
	// ReinviteFirstAdministrator withdraws the standing invitation and mails a fresh one.
	ReinviteFirstAdministrator(ctx context.Context, roles session.RoleHolders, req *session.FirstAdministratorRequest) (*session.FirstAdministrator, error)
}

// FirstAdministrator names what an auth's first administrator's invitation is made from.
type FirstAdministrator struct {
	// Auth is the auth's name and Variable the setting that names the person's address,
	// both for the refusals.
	Auth, Variable string
	// Roles is the auth's role file, and Global and EveryDomain the application's roles
	// the invitation gives, by where they are held.
	Roles               access.RoleFile
	Global, EveryDomain []accesstypes.Role
}

// RoleNames answers the role names the invitation carries: Super Administrator first,
// then Global, then EveryDomain, each refused unless the role file defines it there. The
// role the framework defines in every auth (accesstypes.SuperAdministrator) is held for
// the whole application, and its holder alone makes another. The acceptance gives each
// of the application's roles where the lists say it is held, Global for the whole
// application and EveryDomain in every tenant (WithFirstAdministratorRoles, which the
// auth hands the two lists), so the invitation names nothing the role file does not
// define there: a role the release does not ship there is refused here, before an
// invitation is mailed that nobody could accept.
func (f *FirstAdministrator) RoleNames() ([]string, error) {
	defined, err := f.Roles.Parse()
	if err != nil {
		return nil, errors.Wrap(err, "access.RoleFile.Parse()")
	}
	defines := func(roles []*access.Role, role accesstypes.Role) bool {
		return slices.ContainsFunc(roles, func(r *access.Role) bool {
			return r.Name == role
		})
	}
	names := []string{string(accesstypes.SuperAdministrator)}
	for _, role := range f.Global {
		if !defines(defined.Roles.Global, role) {
			return nil, errors.Newf("the %s auth's first administrator is given the role %q for the whole application (FirstAdministratorRoles), "+
				"which the auth's role file does not define as a global role: name a role roles.json defines there", f.Auth, role)
		}
		names = append(names, string(role))
	}
	for _, role := range f.EveryDomain {
		if !defines(defined.Roles.Domain, role) || defines(defined.Roles.Global, role) {
			return nil, errors.Newf("the %s auth's first administrator is given the role %q in every tenant (FirstAdministratorRoles), "+
				"which the auth's role file does not define as a domain role alone: name a role roles.json defines there", f.Auth, role)
		}
		names = append(names, string(role))
	}

	return names, nil
}

// Invite invites the auth's first administrator, the way into a deployed environment:
// while nobody of the auth holds the Super Administrator role, the migrate command has an
// invitation mailed to email, the address the placement names (Variable), which gives
// the Super Administrator role and the application's own roles for the first
// administrator (Global and EveryDomain). The person opens the link and signs in by a
// method of the auth, as everyone invited after them does. With the password method they
// choose a password there and enter the code mailed to the address, which proves it
// theirs. Through a directory the invitation is what ties the sign-in to the roles,
// whoever else the directory admits and however many organizations the method is open
// to, and the address the directory gives must be the invited one. No account is
// created ahead of them and no password is generated, so nothing stands that anybody
// else could sign in with. From there they invite the others. The development bootstrap
// creates its own logins instead (cmd/bootstrap/users.json).
//
// Every release runs it, and it answers what it did (session.FirstAdministrator, never
// the link): an invitation that stands for the address is left as it is and nothing is
// mailed; one that ran out (seven days) is replaced by a new one; one that stands for an
// address the placement no longer names, or for roles the release no longer names, is
// withdrawn, so its link no longer opens, and the address named now is mailed. Once
// somebody holds the Super Administrator role nobody is invited, nothing is mailed and
// no mailbox is asked for: every person after the first comes from the administration
// surface. An invitation of the first administrator's that still stands then, for an
// address the placement no longer names, is withdrawn all the same.
//
// The role is what is asked, read from the auth's own permission engine (users): an
// account that holds nothing (a person who signed up, one a directory seated, a persona
// who holds no such role) administers nothing and stops no invitation, and a holder
// whose account is disabled is a holder still. A persona the environment's cast seeds
// holding the role is a holder, so the cast is seeded before this runs.
//
// It refuses, with nothing mailed, while nobody holds the role and the placement names
// no address, and while nobody holds it and the application has no mailbox to send as:
// an invitation's link is never written to a log, since whoever opens it becomes the
// administrator, so the mailbox comes before the first release.
func (f *FirstAdministrator) Invite(ctx context.Context, api FirstAdministratorInviter, users access.UserManager, email string) (*session.FirstAdministrator, error) {
	roles, err := f.RoleNames()
	if err != nil {
		return nil, err
	}
	invited, err := api.InviteFirstAdministrator(ctx, users, &session.FirstAdministratorRequest{Email: email, RoleNames: roles})
	if err != nil {
		return nil, errors.Wrapf(err, "the %s auth's first administrator (%s)", f.Auth, f.Variable)
	}

	return invited, nil
}

// Reinvite withdraws the first administrator's standing invitation and mails a fresh
// one to email, for a message that was lost: the earlier link no longer opens. It is
// what the migrate command's -reinvite-administrator runs, on demand from the
// deployment's operations. It refuses once somebody holds the Super Administrator role,
// since somebody is then there to invite the others, and is Invite in every other
// respect.
func (f *FirstAdministrator) Reinvite(ctx context.Context, api FirstAdministratorInviter, users access.UserManager, email string) (*session.FirstAdministrator, error) {
	roles, err := f.RoleNames()
	if err != nil {
		return nil, err
	}
	invited, err := api.ReinviteFirstAdministrator(ctx, users, &session.FirstAdministratorRequest{Email: email, RoleNames: roles})
	if err != nil {
		return nil, errors.Wrapf(err, "the %s auth's first administrator (%s)", f.Auth, f.Variable)
	}

	return invited, nil
}
