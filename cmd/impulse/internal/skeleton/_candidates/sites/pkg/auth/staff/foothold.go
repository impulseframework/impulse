package staff

import (
	"context"

	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/identity"
	"github.com/impulseframework/impulse/session"
)

// AdministratorRoles are the roles that count as an administrator's, by where they are
// held: the ones whose holder can give a role back. A person removes one held in a tenant
// from themselves only while another person holds one there
// (identity.WithAdministratorRoles), so nobody is the last to leave: a tenant loses its
// last administrator only where someone whose role lets them take the role away does
// it. The application as a whole is kept by the Super
// Administrator role instead (accesstypes.SuperAdministrator), whose last holder keeps it
// whoever asks. A role that manages nothing of people is not among them, whoever holds it.
func AdministratorRoles() (global, everyDomain []accesstypes.Role) {
	return []accesstypes.Role{"Administrator"}, []accesstypes.Role{"TenantAdministrator"}
}

// FirstAdministratorRoles are the application's roles the first administrator's
// invitation gives, by where they are held, beside the Super Administrator role every
// first administrator holds (identity.FirstAdministrator.RoleNames): the administrator's roles and
// what else the development identities hold (cmd/bootstrap/users.json), so the first
// administrator can do what the development logins can.
func FirstAdministratorRoles() (global, everyDomain []accesstypes.Role) {
	return []accesstypes.Role{"Administrator", "FeatureAdministrator"}, []accesstypes.Role{"TenantAdministrator"}
}

// AdministratorVariable is the setting the placement names the auth's first
// administrator in, for each environment: the person's email address. The data level
// reads it, and the migrate command hands it to InviteAdministrator.
const AdministratorVariable = "APP_STAFF_ADMINISTRATOR"

// InviteAdministrator invites the auth's first administrator, the way into a deployed
// environment: while nobody of the auth holds the Super Administrator role, the migrate
// command has an invitation mailed to email, the address the placement names
// (AdministratorVariable), which gives the Super Administrator role and the
// application's own roles for the first administrator (FirstAdministratorRoles). See
// identity.FirstAdministrator.Invite.
func (a *Auth) InviteAdministrator(ctx context.Context, email string) (*session.FirstAdministrator, error) {
	return firstAdministrator().Invite(ctx, a.handlers.API(), a.access.UserManager(), email)
}

// ReinviteAdministrator withdraws the first administrator's standing invitation and
// mails a fresh one to email, for a message that was lost: the earlier link no longer
// opens. It is what the migrate command's -reinvite-administrator runs, on demand from
// the deployment's operations. It refuses once somebody holds the Super Administrator
// role, since somebody is then there to invite the others, and is InviteAdministrator
// in every other respect. See identity.FirstAdministrator.Reinvite.
func (a *Auth) ReinviteAdministrator(ctx context.Context, email string) (*session.FirstAdministrator, error) {
	return firstAdministrator().Reinvite(ctx, a.handlers.API(), a.access.UserManager(), email)
}

// firstAdministrator is what the auth's first administrator's invitation is made from:
// the auth's name, the setting that names the person's address, the role file, and the
// roles the invitation gives (FirstAdministratorRoles).
func firstAdministrator() *identity.FirstAdministrator {
	global, everyDomain := FirstAdministratorRoles()

	return &identity.FirstAdministrator{Auth: Name, Variable: AdministratorVariable, Roles: Roles(), Global: global, EveryDomain: everyDomain}
}
