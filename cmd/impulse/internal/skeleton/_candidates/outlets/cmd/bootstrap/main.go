// Package main bootstraps a development database in a Spanner emulator: it creates the
// instance and database, runs the deployment's steps (the schema migrations, then the
// role policy check of each auth), seeds the development tenants, and creates the
// development logins. It refuses to run against anything but an emulator.
//
// Tenancy is data, not a compiled-in list: the tenants are seeded before the logins so
// that a login's single-tenant membership names a tenant the roster lists. The roles
// need no step per tenant, since a domain role is held in every tenant domain.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"os"
	"os/signal"
	"slices"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/auth/members"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/auth/staff"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/config"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/deploy"
	initiator "github.com/impulseframework/impulse/db"
	"github.com/impulseframework/impulse/deployment"
	"github.com/impulseframework/impulse/resource"
	"github.com/impulseframework/impulse/session"
)

// usersPath is the committed development identities: the staff logins with plaintext
// passwords and their role assignments, the members (the portal's people, who sign in
// through the directory and so get no password here: an account under the name the
// directory presents, and its roles in the members store), and the service accounts the
// machine outlet's API key binds requests to.
// Development only — a deployed application's membership comes from its identity
// provider or its administration surface.
const usersPath = "cmd/bootstrap/users.json"

// devIdentities is the file's shape.
type devIdentities struct {
	Users []devUser `json:"users"`
	// Members are the portal's people: the directory proves who they are (under the
	// skipAuth build tag, APP_USERNAME does), and the application assigns their roles.
	// A role is held by an account, so a member here is a user without a password under
	// the name the directory presents, which the member's first sign-in links to, and
	// the roles that user holds in the members store.
	Members []devMember `json:"members"`
}

// devRoles is an identity's role memberships by where each is held, mirroring
// accesstypes.PolicyScope: the global partition, every tenant domain (one membership
// that reaches every tenant, the seeded ones and those created later), and single
// tenant domains. Every identities file carries the three keys in this order. A single
// tenant is named by its name, since its key is an id nobody types: the bootstrap finds
// the tenant that carries the name (resource.TenantRoster.Named) and refuses a name no
// tenant or more than one tenant carries.
type devRoles struct {
	Global      []accesstypes.Role            `json:"global"`
	EveryDomain []accesstypes.Role            `json:"everyDomain"`
	Domains     map[string][]accesstypes.Role `json:"domains"`
}

// devUser is one development login: User is its username. The roles are held by the id
// of the account the bootstrap creates under it, which is how the permission store names
// a person.
type devUser struct {
	User     string   `json:"user"`
	Password string   `json:"password"`
	Roles    devRoles `json:"roles"`
}

// devMember is one development member: User is the username the directory will
// present, and the roles are held by the id of the account created under it.
type devMember struct {
	User  string   `json:"user"`
	Roles devRoles `json:"roles"`
}

func main() {
	if err := run(context.Background()); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) error {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()

	settings, err := config.LoadDatabaseSettings(ctx)
	if err != nil {
		return errors.Wrap(err, "config.LoadDatabaseSettings()")
	}
	// The emulator host is the database driver's setting (SPANNER_EMULATOR_HOST, the
	// variable the client library reads too), so the configuration says where the client
	// would connect; the bootstrap targets nothing but an emulator.
	if settings.EmulatorHost == "" {
		return errors.New("SPANNER_EMULATOR_HOST must be set: the bootstrap only targets a Spanner emulator")
	}

	if err := initiator.NewSpannerInstance(ctx, settings.ProjectID, settings.InstanceID); err != nil {
		return errors.Wrapf(err, "initiator.NewSpannerInstance(): %s", settings.InstanceID)
	}
	fmt.Printf("Created instance %s\n", settings.InstanceID)

	db, err := initiator.NewSpannerDatabase(ctx, settings.ProjectID, settings.InstanceID, settings.DatabaseName)
	if err != nil {
		return errors.Wrapf(err, "initiator.NewSpannerDatabase(): %s", settings.DatabaseName)
	}
	if err := db.Close(); err != nil {
		return errors.Wrap(err, "initiator.SpannerDB.Close()")
	}
	fmt.Printf("Created database %s\n", settings.DatabaseName)

	// From here the bootstrap runs the deployment's own steps.
	if err := deployment.MigrateSchema(ctx, settings.Settings); err != nil {
		return errors.Wrap(err, "deployment.MigrateSchema()")
	}

	fmt.Println("Applied the schema migrations")

	// The development seed: the same data migrations the migrate command applies with
	// -seed in test environments, so development and a pull-request environment start
	// from the same data. Before the data level opens, since its tenant roster reads the
	// table at its start.
	if err := deployment.SeedDevelopmentData(ctx, settings.Settings); err != nil {
		return errors.Wrap(err, "deployment.SeedDevelopmentData()")
	}
	fmt.Printf("Seeded the development tenants from %s\n", deployment.DevSeedSource)

	data, err := config.NewDataConfiguration(ctx)
	if err != nil {
		return errors.Wrap(err, "config.NewDataConfiguration()")
	}
	defer data.Close()

	// The default roles travel with the release: opening the data level validated each
	// auth's role file against the collection, so nothing provisions them. The deploy's
	// check prints what each store holds that this release cannot use as written.
	if err := deployment.CheckRoles(ctx, data.Staff().Access(), staff.Name); err != nil {
		return errors.Wrap(err, "deployment.CheckRoles(staff)")
	}
	fmt.Printf("Checked the %s auth's role policy\n", staff.Name)

	if err := deployment.CheckRoles(ctx, data.Members().Access(), members.Name); err != nil {
		return errors.Wrap(err, "deployment.CheckRoles(members)")
	}
	fmt.Printf("Checked the %s auth's role policy\n", members.Name)

	// The feature flags the release declares, written off where the table has no row for
	// them (the development seed's rows, applied above, keep their state), as the deploy
	// writes them.
	if err := deployment.MigrateFeatures(ctx, data.ResourceClient(), deploy.Command().Features); err != nil {
		return errors.Wrap(err, "deployment.MigrateFeatures()")
	}

	if err := seedIdentities(ctx, data); err != nil {
		return errors.Wrap(err, "seedIdentities()")
	}

	return nil
}

// seedIdentities creates the development logins as staff session users and assigns
// every identity — logins, members, and service accounts — its roles in its auth's store.
func seedIdentities(ctx context.Context, data *config.DataConfiguration) error {
	raw, err := os.ReadFile(usersPath)
	if err != nil {
		return errors.Wrapf(err, "os.ReadFile(%q)", usersPath)
	}
	var identities devIdentities
	if err := json.Unmarshal(raw, &identities); err != nil {
		return errors.Wrapf(err, "json.Unmarshal(%q)", usersPath)
	}

	for _, user := range identities.Users {
		id, err := data.Staff().Session().API().CreateSessionUser(ctx, &session.CreateUserRequest{
			Username: user.User,
			Password: &user.Password,
		})
		if err != nil {
			return errors.Wrapf(err, "session.AuthAPI.CreateSessionUser(): user %s", user.User)
		}
		fmt.Printf("Created login %s\n", user.User)

		if err := assignRoles(ctx, data.UserManager(), data.TenantRoster(), user.User, accesstypes.User(id.String()), user.Roles); err != nil {
			return err
		}
	}

	for _, member := range identities.Members {
		id, err := data.Members().Session().API().CreateSessionUser(ctx, &session.CreateUserRequest{Username: member.User})
		if err != nil {
			return errors.Wrapf(err, "session.AuthAPI.CreateSessionUser(): member %s", member.User)
		}
		fmt.Printf("Created member %s\n", member.User)
		if err := assignRoles(ctx, data.Members().Access().UserManager(), data.TenantRoster(), member.User, accesstypes.User(id.String()), member.Roles); err != nil {
			return err
		}
	}

	return nil
}

// assignRoles writes the identity's memberships where each is held: the global partition
// first, then every tenant domain, then each single tenant in the order of the names,
// each found by its name in the roster. user is the account the roles are held by, the
// id of the login's user, and login its username, which the lines printed read.
func assignRoles(ctx context.Context, manager access.UserManager, tenants *resource.TenantRoster, login string, user accesstypes.User, roles devRoles) error {
	if len(roles.Global) > 0 {
		if err := manager.AddUserRoles(ctx, accesstypes.GlobalPolicyScope(), user, roles.Global...); err != nil {
			return errors.Wrapf(err, "access.UserManager.AddUserRoles(): user %s in the global partition", login)
		}
		fmt.Printf("Assigned %v to %s in the global partition\n", roles.Global, login)
	}
	if len(roles.EveryDomain) > 0 {
		if err := manager.AddUserRoles(ctx, accesstypes.EveryDomainPolicyScope(), user, roles.EveryDomain...); err != nil {
			return errors.Wrapf(err, "access.UserManager.AddUserRoles(): user %s in every domain", login)
		}
		fmt.Printf("Assigned %v to %s in every domain\n", roles.EveryDomain, login)
	}
	for _, name := range slices.Sorted(maps.Keys(roles.Domains)) {
		domain, err := tenants.Named(name)
		if err != nil {
			return errors.Wrapf(err, "resource.TenantRoster.Named(): user %s", login)
		}
		domainRoles := roles.Domains[name]
		if err := manager.AddUserRoles(ctx, accesstypes.DomainPolicyScope(domain), user, domainRoles...); err != nil {
			return errors.Wrapf(err, "access.UserManager.AddUserRoles(): user %s in the tenant %s (%s)", login, name, domain)
		}
		fmt.Printf("Assigned %v to %s in the tenant %s (%s)\n", domainRoles, login, name, domain)
	}

	return nil
}
