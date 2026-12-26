package crew

import (
	"context"
	_ "embed" // the cast rides in the binary
	"io"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/cast"
	"github.com/impulseframework/impulse/identity"
)

// castFile is the cast of the persona sign-in: the personas the test environments offer,
// declared beside this package in cast.json (login, name, address and roles, each role
// one the role file defines, and the roles a persona holds in one sector, under the
// sector's name in tenantRoles). The pipeline registers the cast with the persona
// provider after traffic (bedrock deploy persona register), and the migrate command
// seeds its accounts in the environments that take the seed, as the bootstrap does in
// development (SeedCast). hq holds Headquarters, the fleet's global administration;
// warden holds SectorMarshal in every sector, and the three roles of the whole
// application that list what a marshal's writes pick from (CrewCommon, ClientBrowser
// and BriefingClerk); rookie holds Cadet in every sector. The ten crew after them are
// the crew whose roles the cast can say whole and whom no row of the demo world names
// (README, "The personas"): the surveyor, who holds SectorCrew in every sector, and nine
// who each hold their roles in one or two named sectors, the purser hers in Anvil and the
// liaison hers in Anvil and in Cinder. The rest of the crew are the bootstrap's
// (cmd/bootstrap/users.json), under the fixed ids the demo world's rows name.
//
// Demonstrates: auth.persona.
//
//go:embed cast.json
var castFile []byte

// Cast reads the cast file.
func Cast() (*cast.Cast, error) {
	read, err := cast.ReadCast(castFile)
	if err != nil {
		return nil, errors.Wrap(err, "cast.ReadCast(): cast.json")
	}

	return read, nil
}

// SeedCast seeds the cast file this package embeds (SeedCastFile over cast.json): the
// migrate command calls it in the environments that take the seed and the bootstrap
// after the demo logins, and out is where it says each role it gives.
func (a *Auth) SeedCast(ctx context.Context, out io.Writer) (int, error) {
	return a.SeedCastFile(ctx, out, castFile)
}

// SeedCastFile seeds the cast a cast file declares, read and checked as cast.json is
// (cast.ReadCast): a password-less crew login under each persona's login, with the
// persona's name and address, holding the roles its entry names, a global role in the
// global partition and a domain role in every sector, as the administrator roles are,
// and a role its entry names in one sector in that sector alone, found by its name among
// the auth's sector names (the sector roster, which the data level sets with
// SetTenantNames); a persona its entry names a super administrator holds the framework's
// role (accesstypes.SuperAdministrator) in the global partition. See
// identity.CastSeed.Seed.
func (a *Auth) SeedCastFile(ctx context.Context, out io.Writer, file []byte) (int, error) {
	created, err := (&identity.CastSeed{Auth: Name, Roles: Roles(), Accounts: a.handlers.API(), Users: a.access.UserManager(), Tenants: a.handlers.API().TenantNames()}).Seed(ctx, out, file)
	if err != nil {
		return created, errors.Wrap(err, "identity.CastSeed.Seed()")
	}

	return created, nil
}
