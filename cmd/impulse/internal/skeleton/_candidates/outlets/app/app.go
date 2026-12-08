// Package app contains the application's http handlers. Most handlers are generated; this
// file provides the application plumbing the generated code depends on, plus the
// hand-written served surface (middleware, the devices outlet's token surface, and
// static assets) the generated router.New composes around the generated API routes.
package app

import (
	"context"
	"net/http"

	"github.com/go-playground/validator/v10"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/auth/members"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/auth/staff"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/identity/membersidentity"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/identity/staffidentity"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/router"
	"github.com/impulseframework/impulse/logger"
	"github.com/impulseframework/impulse/resource"
	"github.com/impulseframework/impulse/resource/live"
	"github.com/impulseframework/impulse/resource/server"
)

// Configurer carries the dependencies for an App: the database client, the permission
// engine the handlers check against, the tenant roster, the session manager, the request
// validator, the log exporter, and where the default outlet's built bundle lives. Tenant
// existence is concealed (generation.WithConcealedDomains): the generated DomainGuard
// asks the roster whether the tenant exists and the session's permissions whether the
// caller holds at least one grant in it, in the store of the auth the request came
// through, and answers both "no" alike, so a prober cannot confirm a tenant exists from
// the rejection shape.
type Configurer interface {
	ResourceClient() resource.Client
	// CursorKey seals the cursors every paged list issues: one key per application,
	// derived from the cookie key, so a cursor is never a cookie.
	CursorKey() *resource.CursorKey
	Access() access.Controller
	// TenantRoster is the application's tenant roster: the tenants as the running
	// application knows them, built by the data level with the generated constructor
	// (NewTenantRoster) and kept current on every instance without a restart. The
	// generated DomainGuard asks it whether a domain is a tenant, and a session's tenant
	// list is its Domains filtered by where the principal holds a grant in the store of
	// the auth it came through, since a permission engine holds no tenant list.
	TenantRoster() *resource.TenantRoster
	// TenantDeclarations reads what a tenant declares about who may enter it, as the
	// running application knows it: the roster's copy, which every write of the Tenant
	// record or its directories reloads. The session's tenant list is filtered by it:
	// a tenant that is not directory only is offered to every session of a person it
	// seats, and a directory-only tenant to a session that came through its own
	// directory and no other.
	TenantDeclarations() resource.TenantDeclarations
	// Staff returns the auth the console binds to: the staff auth, whose session manager
	// the App composes the console's login and session handlers from.
	Staff() *staff.Auth
	// StaffIdentity is the staff auth's identity client (pkg/identity/staffidentity, generated): what
	// the generated methods that manage the auth's people run over. The data level builds
	// it over the auth's permission engine and its session manager.
	StaffIdentity() *staffidentity.Client
	// Members returns the auth the portal outlet binds to: the members auth, whose
	// session manager the App hands the router for the portal's session group.
	Members() *members.Auth
	// MembersIdentity is the members auth's identity client (pkg/identity/membersidentity, generated): what
	// the generated methods that manage the auth's people run over. The data level builds
	// it over the auth's permission engine and its session manager.
	MembersIdentity() *membersidentity.Client
	// Live is the live service the generated handlers subscribe through and publish to
	// (LiveService) and the feature flags follow (Start): the Firestore service over the
	// database or the emulator the data level opened, required in every application. One
	// service serves both browser outlets; the devices outlet refuses a subscribing
	// request.
	Live() live.Service
	// LiveOrigins are the origins the browser reaches the change feed at, which the
	// content security policy names in connect-src: the Firestore emulator in
	// development, Firebase's hosts in production.
	LiveOrigins() []string
	Validator() *validator.Validate
	LogExporter() logger.Exporter
	// AppVersion is the release this build was made from (APP_VERSION, dev where no
	// release built it): what the generated router's session outlets check a browser
	// application's X-Api-Version against.
	AppVersion() string
	// Environment is the name of the environment the application runs in
	// (APP_ENVIRONMENT, unset in production): what every answer of the server names and
	// the About pop-up shows.
	Environment() string
	ConsoleDist() string
	PortalDist() string
}

// App implements the application's http handlers, most of which are generated. It owns no
// router: whoever serves it composes one at the edge (main composes router.New, test
// suites compose router.NewTestRouter).
type App struct {
	// Core answers what the generated router and handlers ask of every App and no
	// application decides (resource/server): the request log, the release and the
	// environment, the security and caching headers, compression, the validator, the
	// resource client, the cursor key, the live service and the feature flags.
	*server.Core
	// access is the default auth's engine, the staff auth's; engines holds every auth's
	// by name, for requests a session group bound to another auth.
	access  access.Controller
	engines map[string]access.Controller
	*staff.Handlers
	// staffIdentity is the staff auth's identity client, which the generated handlers of
	// pkg/identity read through StaffIdentity.
	staffIdentity *staffidentity.Client
	portal        *members.Handlers
	// membersIdentity is the members auth's identity client, which the generated handlers of
	// pkg/identity read through MembersIdentity.
	membersIdentity *membersidentity.Client
	tenants         *resource.TenantRoster
	declarations    resource.TenantDeclarations
	// collection is the generated permission collection, built once: the session
	// permissions read each action's classes off it, so the mask of an impersonated
	// session can refuse a class of actions (resource.Masked).
	collection *resource.GeneratedCollection
	// consoleApp and portalApp serve the two built bundles under /console and /portal: the
	// resource package's served browser app holds the deep-link rewrite, the prefix strip,
	// and the two cache classes a service worker needs (hashed files immutable, everything
	// else revalidated).
	consoleApp *resource.BrowserApp
	portalApp  *resource.BrowserApp
}

// New constructs an App from its dependencies.
func New(cfg Configurer) *App {
	a := &App{
		Core: server.NewCore(&server.CoreSettings{
			ResourceClient: cfg.ResourceClient(),
			CursorKey:      cfg.CursorKey(),
			Validator:      cfg.Validator(),
			Live:           cfg.Live(),
			LogExporter:    cfg.LogExporter(),
			Version:        cfg.AppVersion(),
			Environment:    cfg.Environment(),
			ConnectSources: cfg.LiveOrigins(),
		}),
		access:          cfg.Access(),
		engines:         map[string]access.Controller{},
		staffIdentity:   cfg.StaffIdentity(),
		membersIdentity: cfg.MembersIdentity(),
		tenants:         cfg.TenantRoster(),
		declarations:    cfg.TenantDeclarations(),
		collection:      router.Collection(),
		consoleApp:      resource.NewBrowserApp(cfg.ConsoleDist(), "/console"),
		portalApp:       resource.NewBrowserApp(cfg.PortalDist(), "/portal"),
	}
	// The authorization suites bind no auth: they compose the API surface through the
	// test router, and nothing on that path touches the session.
	if staffAuth := cfg.Staff(); staffAuth != nil {
		a.Handlers = staffAuth.Handlers()
	}
	if membersAuth := cfg.Members(); membersAuth != nil {
		a.portal = membersAuth.Handlers()
		a.engines[members.Name] = membersAuth.Access()
	}

	return a
}

// engine returns the permission engine of the auth the request came through, which the
// generated router binds each outlet's requests to (resource.BoundAuth). A request bound
// to no auth gets the default auth's engine.
func (a *App) engine(ctx context.Context) access.Controller {
	if engine, ok := a.engines[resource.BoundAuth(ctx)]; ok {
		return engine
	}

	return a.access
}

// Portal returns the portal outlet's session handlers: the members auth's, so a portal
// session opens nothing on the console and a console session nothing on the portal.
func (a *App) Portal() router.PortalSession {
	if a.portal == nil {
		return nil
	}

	return a.portal
}

// DeepLink rewrites the console's Angular routes under /console/ to its entry document so
// bookmarked frontend routes load the single-page application: a request whose last
// segment has no extension is served index.html, and a path with an extension is a file
// or a 404.
func (a *App) DeepLink(next http.Handler) http.Handler {
	return a.consoleApp.DeepLink(next)
}

// Assets serves the default outlet's built Angular application: a hashed file is immutable
// for a year, every other file (the entry document, the worker files, the manifest, the
// icons) is revalidated on each use, which is what the service worker needs under any
// cache.
func (a *App) Assets() http.HandlerFunc {
	return a.consoleApp.Assets()
}

// PortalDeepLink rewrites the portal's Angular routes under /portal/ to its entry document so
// bookmarked frontend routes load the single-page application: a request whose last
// segment has no extension is served index.html, and a path with an extension is a file
// or a 404.
func (a *App) PortalDeepLink(next http.Handler) http.Handler {
	return a.portalApp.DeepLink(next)
}

// PortalAssets serves the portal's built Angular application: a hashed file is immutable for
// a year, every other file (the entry document, the worker files, the manifest, the icons)
// is revalidated on each use, which is what the service worker needs under any cache.
func (a *App) PortalAssets() http.HandlerFunc {
	return a.portalApp.Assets()
}

// Devices returns the devices outlet's token surface (router.DevicesTokens): the
// machine outlet the staff auth registered under staff.DevicesOutlet, whose token check
// requires "Authorization: Bearer <token>", answers a request without one with the
// challenge naming the outlet, and binds the request to the person the token acts for,
// the way the session middleware binds a browser request to its user, so the handlers
// behind it run the same fail-closed permission checks. A staff login issues an
// application token for the outlet on the console (POST /console/api/user/tokens), or
// approves a command-line client's device authorization there; the token holds that
// person's roles. There is no configured key: the application issues every token.
func (a *App) Devices() router.DevicesTokens {
	if a.Handlers == nil {
		return nil
	}

	return a.DevicesTokens()
}

// UserPermissions returns the permission checker for a request, composed from the
// session's principal: the engine of the auth the request came through, bound to the
// user for an ordinary or impersonated-user session, bound to the role for a session
// established as a role, listing the tenants of the application's roster where the
// principal holds a grant in that engine, and attenuated by the session's permission
// mask. A tenant is offered only when the session may enter it: the tenant's
// declaration, read from the roster's copy, admits the session's first sign-in (any
// sign-in where the tenant is not directory only, a sign-in through the tenant's own
// directory where it is), and a super administrator of the engine reaches every
// tenant. A tenant that seats the person and is closed to the session stays in its
// tenant list as not available, with the reason.
// A tenant that is disabled is offered to nobody but a super administrator, and stays
// in its people's tenant lists the same way.
// The mask reads each action's classes off the generated collection, so a session whose
// mask refuses a class of actions is refused every action that carries it.
func (a *App) UserPermissions(r *http.Request) resource.UserPermissions {
	engine := a.engine(r.Context())

	return resource.SessionPermissions(r.Context(), engine.ForUser, engine.ForRole, a.tenants.Domains, a.declarations, a.collection)
}

// TenantRoster returns the application's tenant roster, the generated contract's
// accessor: the generated DomainGuard and the consolidated dispatcher ask it whether a
// domain is a tenant before a tenant-scoped request runs, and the Tenant record's
// generated write paths add and remove tenants in it after their commit.
func (a *App) TenantRoster() *resource.TenantRoster {
	return a.tenants
}

// TenantAdministratorRoles names the domain roles the person who creates a tenant
// through the generated create-your-tenant route holds in it from then on:
// the staff auth's administrator role in a tenant, the one the development administrator
// holds in every tenant (pkg/auth/staff, AdministratorRoles), so the first person in a
// tenant can do there what an administrator can, invite its people included.
func (a *App) TenantAdministratorRoles() []accesstypes.Role {
	_, everyDomain := staff.AdministratorRoles()

	return everyDomain
}
