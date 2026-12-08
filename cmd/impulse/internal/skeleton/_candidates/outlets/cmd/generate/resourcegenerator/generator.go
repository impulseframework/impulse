package main

import (
	"context"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/generation"
)

// newGenerator declares the application's resource generator: the package it reads, the
// schema it reads them against, and what it emits (resource types, handlers, routes,
// authorization matrix, and TypeScript clients). The generate program (main.go) runs it
// and warnings_test.go runs it in-process, so the two never drift.
func newGenerator(ctx context.Context) (generation.Generator, error) {
	generator, err := generation.NewResourceGenerator(
		ctx,
		"pkg/resources",
		[]string{"file://schema/migrations"},
		generation.GenerateHandlers("app"),
		// The management of each auth's people is generated into pkg/identity, a tree the
		// generator owns: for each auth, resources over its own tables (its accounts, their
		// sessions and sign-in identities, the mailed links, the role memberships) and the
		// methods that change them (invite an address, give and take a role, mail a password
		// reset link), served on the outlet the auth signs in to (the staff's on the
		// console, the members' on the portal) behind the auth's role file's grants, and
		// callable in a transaction of the application's own. The application has a
		// tenant record, so each auth also gets the lists a tenant keeps of its people,
		// served under the tenant's address (the tenant's people, the roles held there, its
		// invitations and its people's sign-in identities), the methods a tenant changes
		// them through, each naming a row of one of the lists, and the roles a tenant gives.
		generation.GenerateIdentity("pkg/identity"),
		// The router is generated from the outlet declarations: the default outlet carries
		// the staff auth's password sessions under /console/api, with its browser
		// application at /console. With two browser applications none is mounted at /: an
		// installed application's scope is every URL under its start, so one at / would own
		// the origin. The generated router sends the root alone to /console/.
		generation.GenerateRouter(),
		generation.GenerateRoutes("pkg/router", "console/api",
			generation.Auth("github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/auth/staff", generation.PasswordMethod()),
			generation.WebApp("/console"),
			// The oldest release of the browser application this outlet still answers. The
			// browser application sends the release it was built from in X-Api-Version, and the
			// server answers releases from this one up to its own (APP_VERSION) and refuses the
			// rest with 412, which the browser application turns into a reload onto the current
			// build. The first release is the default, written out so the option is seen: raise
			// it to the release that removed what older builds of the browser application still
			// read (a field, a method, a former name kept by @formerly), and ThisRelease answers
			// the server's own release alone, for a release deployed inside a maintenance
			// window.
			generation.OldestAnswered("0.0.1"),
		),
		// The portal outlet is a second browser surface: structs annotated with @outlet
		// naming portal are served under /portal/api behind the members auth, whose people
		// sign in through the organization's Azure directory, with their own
		// permission-digest and user-domains routes and the portal's browser application
		// at /portal.
		generation.WithRouterOutlet("portal", "portal/api",
			generation.Auth("github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/auth/members", generation.AzureMethod("directory")),
			generation.WebApp("/portal"),
			// The oldest release of the portal this outlet still answers. The portal sends the
			// release it was built from in X-Api-Version, and the server answers releases from
			// this one up to its own (APP_VERSION) and refuses the rest with 412, which the
			// portal turns into a reload onto the current build. The first release is the
			// default, written out so the option is seen: raise it to the release that removed
			// what older builds of the portal still read (a field, a method, a former name kept
			// by @formerly), and ThisRelease answers the server's own release alone, for a
			// release deployed inside a maintenance window.
			generation.OldestAnswered("0.0.1"),
		),
		// The devices outlet is the machine REST API: structs annotated with @outlet
		// naming devices are served under /devices, which the generated router composes
		// behind the staff auth's token check instead of a browser session. Tokens names
		// the auth whose Auth issues the outlet's tokens: a staff login issues an
		// application token on the console, or approves a command-line client's device
		// authorization there, and the token acts as them with their roles.
		generation.WithRouterOutlet("devices", "devices",
			generation.Tokens("github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/auth/staff"),
			// The sensor ships with the release. ShipsProgram names the main package of a
			// program the release carries to the devices that run it, cmd/sensor, which
			// posts and lists readings here, and the platforms it is compiled for. The image
			// build compiles it for each platform into the image, and this outlet serves the
			// file with its checksum at GET /devices/programs/sensor/<release>/linux/amd64,
			// behind the token check above, to the copies installed on the devices. A
			// person installs the first copy from the release's assets or with go install;
			// from then on the copy follows the release the outlet's answers name
			// (resource/shipped): it fetches a newer release with the token it already
			// carries, verifies the checksum, swaps the file in beside itself and exits for
			// its service manager to start the new release.
			generation.ShipsProgram("cmd/sensor", generation.Platforms("linux/amd64")),
		),
		generation.GenerateHandlerTests("test/authz"),
		// Tenant-scoped resources and RPC methods are served under the tenant segment
		// pair, /console/api/tenants/{tenantID}/... on each outlet's prefix, which the
		// generator derives from the tenant record: Tenant, the resource struct annotated
		// @tenant. The tenant is the permission domain. Tenant existence is concealed: a
		// tenant the caller holds no grant in answers exactly like a tenant that does not
		// exist.
		generation.WithConcealedDomains(),
		generation.WithConsolidatedHandlers("resources", true),
		generation.WithSpannerEmulatorVersion("1.5.56"),
		generation.GenerateTypescript("web/console/src/app/core/service",
			generation.GenerateMetadata(),
			generation.GeneratePermissions(),
			generation.GenerateEnums(),
		),
		// The portal's client: the portal outlet's members only, addressed under its
		// prefix.
		generation.GenerateTypescript("web/portal/src/app/core/service",
			generation.ForOutlet("portal"),
			generation.GenerateMetadata(),
			generation.GeneratePermissions(),
			generation.GenerateEnums(),
		),
	)
	if err != nil {
		return nil, errors.Wrap(err, "generation.NewResourceGenerator()")
	}

	return generator, nil
}
