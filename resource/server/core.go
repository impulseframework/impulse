package server

import (
	"context"
	"net/http"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/logger"
	"github.com/impulseframework/impulse/resource"
	"github.com/impulseframework/impulse/resource/live"
)

// CoreSettings is what a Core is built from.
type CoreSettings struct {
	ResourceClient resource.Client
	CursorKey      *resource.CursorKey
	Validator      resource.ValidatorFunc
	Live           live.Service
	LogExporter    logger.Exporter
	Version        string
	Environment    string
	// ConnectSources are SecurityHeaders' origins.
	ConnectSources []string
}

// Core answers what the generated router and handlers ask of every application's App
// that no application decides: an App embeds it.
type Core struct {
	resourceClient resource.Client
	cursorKey      *resource.CursorKey
	validate       resource.ValidatorFunc
	logExporter    logger.Exporter
	version        string
	environment    string
	live           live.Service
	// features is the application's copy of its feature flags, read through the
	// configuration's database client when the Core is built; featuresErr is why it
	// could not be, which Start reports.
	features    *resource.FeatureSet
	featuresErr error
	security    func(http.Handler) http.Handler
}

// NewCore builds a Core from its settings. The feature flags: the application's copy of
// the FeatureFlags table, read as the Core is built so the generated handlers answer from
// it at once; Start keeps it current. A copy that could not be read leaves every gated
// target off (the set is nil, which fails closed) until Start reports the failure.
func NewCore(settings *CoreSettings) *Core {
	c := &Core{
		resourceClient: settings.ResourceClient,
		cursorKey:      settings.CursorKey,
		validate:       settings.Validator,
		logExporter:    settings.LogExporter,
		version:        settings.Version,
		environment:    settings.Environment,
		live:           settings.Live,
		features:       nil,
		featuresErr:    nil,
		security:       SecurityHeaders(settings.ConnectSources...),
	}
	c.features, c.featuresErr = resource.LoadFeatures(context.Background(), c.resourceClient)
	if c.featuresErr != nil {
		c.features = nil
	}

	return c
}

// LogExporter is where the request log goes; the generated router builds the request
// logger from it.
func (c *Core) LogExporter() logger.Exporter {
	return c.logExporter
}

// ServerVersion is the release this server was built from, the configuration's
// APP_VERSION: what the generated router's session outlets check the browser
// application's X-Api-Version against. A development build reports dev, which checks
// nothing.
func (c *Core) ServerVersion() string {
	return c.version
}

// ServerEnvironment is the name of the environment this server runs in, the
// configuration's APP_ENVIRONMENT: what the generated router names on every answer
// (X-Environment) and the About pop-up shows. Production is told none and reports none.
func (c *Core) ServerEnvironment() string {
	return c.environment
}

// SecurityHeaders is a middleware that sets security-related headers on the response
// (SecurityHeaders over the settings' ConnectSources).
func (c *Core) SecurityHeaders(next http.Handler) http.Handler {
	return c.security(next)
}

// NoCaching is a middleware that sets headers to prevent caching of the response.
func (c *Core) NoCaching(next http.Handler) http.Handler {
	return NoCaching(next)
}

// CompressionMiddleware returns a middleware that compresses http responses.
func (c *Core) CompressionMiddleware() func(http.Handler) http.Handler {
	return Compression()
}

// Validator returns the request validator the generated decoder constructors draw on.
func (c *Core) Validator() resource.ValidatorFunc {
	return c.validate
}

// ResourceClient returns the database client used by the resource layer.
func (c *Core) ResourceClient() resource.Client {
	return c.resourceClient
}

// CursorKey returns the key that seals the cursors the generated list handlers issue.
func (c *Core) CursorKey() *resource.CursorKey {
	return c.cursorKey
}

// LiveService is the live service the generated handlers draw on (resource/live): the
// list and read handlers register a subscribing request's interest in it before the
// query, the mutations publish their committed rows through it, and the generated live
// routes renew, unsubscribe and mint the browser's identity against it. Every
// application wires one; the generated handlers assume it.
func (c *Core) LiveService() live.Service {
	return c.live
}

// Start begins the App's background work and ends it when ctx does: the feature flags
// are followed, so a flip on any instance (signaled through the live service's signals
// document, the features kind) or the library's five-minute backstop reread brings
// this instance's copy current. A copy that could not be read when the Core was
// built is reported here, as the start-up failure it is: the schema is behind the
// release.
func (c *Core) Start(ctx context.Context) error {
	if c.featuresErr != nil {
		return errors.Wrap(c.featuresErr, "resource.LoadFeatures()")
	}
	if err := c.features.Follow(ctx, c.live); err != nil {
		return errors.Wrap(err, "resource.FeatureSet.Follow()")
	}

	return nil
}

// FeatureSet is the application's copy of its feature flags: the generated route
// registration answers a gated route 404 while its flag is off, the generated decoders
// answer a gated field as unknown, the permission digest leaves gated targets out, and
// the generated features route lists what is on. The copy is read when the Core is
// built and kept current by Start.
func (c *Core) FeatureSet() *resource.FeatureSet {
	return c.features
}
