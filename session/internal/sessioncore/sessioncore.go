// Package sessioncore is what the session types are built from: the base session over
// the storage and the cookie client, the options every session type takes, session
// establishment, the API methods every session type shares, impersonation
// establishment and its guards, the custom data type checks, the password comparison
// and the login refusal redirect. The root package builds on it and exports what an
// application needs of it under its own names.
package sessioncore

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/httpio"
	"github.com/impulseframework/impulse/internal/cloudrun"
	"github.com/impulseframework/impulse/logger"
	"github.com/impulseframework/impulse/securehash"
	"github.com/impulseframework/impulse/session/internal/basesession"
	internalcookie "github.com/impulseframework/impulse/session/internal/cookie"
	"github.com/impulseframework/impulse/session/internal/simulated"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/sessionstorage"
)

// DefaultSessionTimeout is the idle session timeout unless WithSessionTimeout sets one.
const DefaultSessionTimeout = 10 * time.Minute

// MaxSessionTimeout is the longest idle session timeout: a session's row is removed 30
// days after its last activity, by the session table's row deletion policy on Spanner
// and by the store on PostgreSQL, so a session idle longer than that is gone whatever
// the timeout says.
const MaxSessionTimeout = 30 * 24 * time.Hour

// NewBaseSession builds the BaseSession a session type runs on, applying the
// BaseSessionOptions and CookieOptions among options. Other options are left to the
// caller. The cookie client is also returned, for the OIDC authenticators that write
// their state cookie through it.
//
// An option nobody made is refused: the zero BaseSessionOption, which a program can
// declare and which sets nothing, is a mistake in the program, said here before the
// session type exists. Before anything, a build with the skipAuth development switch is
// refused on Cloud Run: every session type is built here, so none signs in by the switch
// there.
func NewBaseSession[O any](storage sessionstorage.BaseStore, cookieKey string, options []O) (*basesession.BaseSession, *internalcookie.Client, error) {
	if err := simulatedOnCloudRun(simulated.Enabled, cloudrun.On()); err != nil {
		return nil, nil, err
	}
	baseSession := basesession.New(storage)
	baseSession.Handle = httpio.Log
	baseSession.SessionTimeout = DefaultSessionTimeout

	var cookieOpts []internalcookie.Option
	for _, opt := range options {
		switch o := any(opt).(type) {
		case CookieOption:
			cookieOpts = append(cookieOpts, internalcookie.Option(o))
		case BaseSessionOption:
			if !o.apply(baseSession) {
				return nil, nil, errors.New(
					"a session option was made by no With function (it is the zero session.BaseSessionOption, which sets nothing): " +
						"pass the options the session package's With functions return, such as session.WithSessionTimeout, and remove the one declared without them",
				)
			}
		}
	}
	if baseSession.SessionTimeout > MaxSessionTimeout {
		return nil, nil, errors.Newf(
			"a session timeout of %s is longer than 30 days, and a session's row is removed 30 days after its last activity: "+
				"pass session.WithSessionTimeout a timeout of 30 days or less", baseSession.SessionTimeout,
		)
	}
	// The table-name options are applied here, through the store's setters, so a name
	// that is not an identifier is refused under its option's name before any SQL.
	for _, table := range baseSession.TableNames {
		if err := table.Set(table.Name); err != nil {
			return nil, nil, errors.Wrapf(err, "%s()", table.Option)
		}
	}

	cookieClient, err := internalcookie.NewCookieClient(cookieKey, cookieOpts...)
	if err != nil {
		return nil, nil, errors.Wrap(err, "cookie.NewCookieClient()")
	}
	baseSession.CookieHandler = cookieClient

	return baseSession, cookieClient, nil
}

// SameSite is how a new session's auth cookie is written.
type SameSite bool

const (
	// SameSiteStrict is for a session established by a same-site request, such as a
	// login form or an API call.
	SameSiteStrict SameSite = true
	// SameSiteNone is for a session established on a provider's callback. That is a
	// cross-site redirect, which a Strict cookie would not survive. StartSession
	// upgrades it to Strict on the next request.
	SameSiteNone SameSite = false
)

// EstablishSession creates a session for every session type outside impersonation.
// create inserts the session row. The auth and XSRF cookies for the new session ID are
// written only after it succeeds. An error from create is returned unchanged, and no
// cookie is written.
func EstablishSession(
	ctx context.Context, w http.ResponseWriter, base *basesession.BaseSession, sameSite SameSite, create func(ctx context.Context) (impulse.UUID, error),
) (impulse.UUID, error) {
	id, err := create(ctx)
	if err != nil {
		return impulse.NilUUID, err
	}

	base.CookieHandler.NewAuthCookie(w, bool(sameSite), id)

	// write new XSRF Token Cookie to match the new SessionID
	base.CookieHandler.CreateXSRFTokenCookie(w, id)

	return id, nil
}

// LogSessionStarted adds a new session's ID and username to the request's log entry.
func LogSessionStarted(ctx context.Context, username string, sessionID impulse.UUID) {
	logger.FromCtx(ctx).AddRequestAttribute("Username", username).AddRequestAttribute(string(internalcookie.SessionID), sessionID)
}

// RedirectRefusedLogin returns the browser to the login page with the reason as a code:
// loginURL?code=<code>, the code read from err by sessioninfo.LoginRefusalCodeOf. The
// code is all the URL carries; the error itself goes to the log through the handler's
// return. See the "Login refusal codes" section of the README.
func RedirectRefusedLogin(w http.ResponseWriter, _ *http.Request, loginURL string, err error) {
	code := sessioninfo.LoginRefusalCodeOf(err)
	// The login URL is configuration and the code is query-escaped, so the result is
	// written as is, never cleaned.
	internalcookie.WriteRedirect(w, fmt.Sprintf("%s?code=%s", loginURL, url.QueryEscape(string(code))), http.StatusFound)
}

// ErrNoPassword is the comparison failure for a user with no password hash, such as one
// provisioned for external sign-in only.
var ErrNoPassword = errors.New("the user has no password")

// ComparePassword checks password against hash with hasher, reporting whether the hash
// should be upgraded. A nil hash (a user without a password) fails like a wrong
// password, so the hasher, which dereferences the hash, never sees nil.
func ComparePassword(hasher *securehash.SecureHasher, hash *securehash.Hash, password string) (upgrade bool, err error) {
	if hash == nil {
		return false, ErrNoPassword
	}

	upgrade, err = hasher.Compare(hash, password)
	if err != nil {
		return false, errors.Wrap(err, "securehash.SecureHasher.Compare()")
	}

	return upgrade, nil
}

// NewDecoder builds the decoder for a handler's request body. Construction fails only
// for a malformed request struct, a programming error, so it panics at startup.
func NewDecoder[T any]() *httpio.StructDecoder[T] {
	decoder, err := httpio.NewStructDecoder[T]()
	if err != nil {
		panic(err)
	}

	return decoder
}
