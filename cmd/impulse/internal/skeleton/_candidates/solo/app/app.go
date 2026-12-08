// Package app contains the application's http handlers. Most handlers are generated; this
// file provides the application plumbing the generated code depends on, plus the
// hand-written served surface (middleware and static assets) router.New composes
// around the generated API routes.
package app

import (
	"net/http"

	"github.com/go-playground/validator/v10"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/solo/pkg/auth/staff"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/solo/pkg/identity/staffidentity"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/solo/pkg/router"
	"github.com/impulseframework/impulse/logger"
	"github.com/impulseframework/impulse/resource"
	"github.com/impulseframework/impulse/resource/live"
	"github.com/impulseframework/impulse/resource/server"
)

// Configurer carries the dependencies for an App: the database client, the permission
// engine the handlers check against, the session manager, the request validator, the
// log exporter, and where the default outlet's built bundle lives.
type Configurer interface {
	ResourceClient() resource.Client
	// CursorKey seals the cursors every paged list issues: one key per application,
	// derived from the cookie key, so a cursor is never a cookie.
	CursorKey() *resource.CursorKey
	Access() access.Controller
	// Staff returns the auth this surface binds to: the staff auth, whose session manager
	// the App composes its login and session handlers from.
	Staff() *staff.Auth
	// StaffIdentity is the staff auth's identity client (pkg/identity/staffidentity,
	// generated): what the generated methods that manage the staff's people run over.
	// The data level builds it over the auth's permission engine and its session manager.
	StaffIdentity() *staffidentity.Client
	// Live is the live service the generated handlers subscribe through and publish to
	// (LiveService) and the feature flags follow (Start): the Firestore service over the
	// database or the emulator the data level opened, required in every application.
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
	access access.Controller
	*staff.Handlers
	// staffIdentity is the staff auth's identity client, which the generated handlers of
	// pkg/identity read through StaffIdentity.
	staffIdentity *staffidentity.Client
	// collection is the generated permission collection, built once: the session
	// permissions read each action's classes off it, so the mask of an impersonated
	// session can refuse a class of actions (resource.Masked).
	collection *resource.GeneratedCollection
	// console serves the default outlet's built bundle at /: the resource package's served
	// browser app holds the deep-link rewrite, the prefix strip, and the two cache classes a
	// service worker needs (hashed files immutable, everything else revalidated).
	console *resource.BrowserApp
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
		access:        cfg.Access(),
		staffIdentity: cfg.StaffIdentity(),
		collection:    router.Collection(),
		console:       resource.NewBrowserApp(cfg.ConsoleDist(), "/"),
	}
	// The authorization suites bind no auth: they compose the API surface through the
	// test router, and nothing on that path touches the session.
	if auth := cfg.Staff(); auth != nil {
		a.Handlers = auth.Handlers()
	}

	return a
}

// DeepLink rewrites the default outlet's Angular routes to its entry document so
// bookmarked frontend routes load the single-page application: a request whose last
// segment has no extension is served index.html, and a path with an extension is a file
// or a 404.
func (a *App) DeepLink(next http.Handler) http.Handler {
	return a.console.DeepLink(next)
}

// Assets serves the default outlet's built Angular application: a hashed file is immutable
// for a year, every other file (the entry document, the worker files, the manifest, the
// icons) is revalidated on each use, which is what the service worker needs under any
// cache.
func (a *App) Assets() http.HandlerFunc {
	return a.console.Assets()
}

// UserPermissions returns the permission checker for a request, composed from the
// session's principal: the access engine bound to the user for an ordinary or
// impersonated-user session, bound to the role for a session established as a role,
// and attenuated by the session's permission mask. The application has no tenants, so
// it passes no roster and no tenant declarations, and a session lists no domain.
// The mask reads each action's classes off the generated collection, so a session whose
// mask refuses a class of actions is refused every action that carries it.
func (a *App) UserPermissions(r *http.Request) resource.UserPermissions {
	return resource.SessionPermissions(r.Context(), a.access.ForUser, a.access.ForRole, nil, nil, a.collection)
}
