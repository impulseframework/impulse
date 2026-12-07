package session

import (
	"time"

	"github.com/impulseframework/impulse/securehash"
	"github.com/impulseframework/impulse/session/internal/basesession"
	"github.com/impulseframework/impulse/session/internal/cookie"
	"github.com/impulseframework/impulse/session/internal/sessioncore"
)

// The option interfaces of the session types. Each is sealed: only the option types
// below, and a session type's own options, satisfy it.
type (
	// AuthOption configures an Auth session: the cookie options, the session options and
	// the Auth settings (WithIdentityLinked, WithPendingHook, WithPendingTimeout,
	// WithPendingCookieName).
	AuthOption = sessioncore.AuthOption
	// PreauthOption configures a Preauth session: the cookie options and the session
	// options.
	PreauthOption = sessioncore.PreauthOption
	// PasswordOption configures the password method (PasswordSignIn): AutoUpgradeHashes,
	// HashAlgorithm and AttemptLimit.
	PasswordOption = sessioncore.PasswordOption
)

// CookieOption configures the session cookie client. It is an option of every session
// type.
type CookieOption = sessioncore.CookieOption

// WithCookieName sets the cookie name for the session cookie. (default: "auth")
//
// An Auth names four kinds of cookie after its session cookie: each sign-in
// registration's state cookie (OIDC-<name>-<registration>), the pending cookie
// (<name>-pending), the invitation cookie (<name>-invitation) and the trusted device
// cookie (<name>-trusted), the last three unless WithPendingCookieName,
// WithInvitationCookieName or WithTrustedDeviceCookieName names them. Its XSRF cookie
// does not follow the session cookie's name, so two Auths on one host each set
// WithCookieName and WithXSRFCookieName.
func WithCookieName(name string) CookieOption {
	return CookieOption(cookie.WithCookieName(name))
}

// WithCookieDomain sets the domain for the session cookie.
func WithCookieDomain(domain string) CookieOption {
	return CookieOption(cookie.WithCookieDomain(domain))
}

// WithXSRFCookieName sets the cookie name for the XSRF cookie.
func WithXSRFCookieName(name string) CookieOption {
	return CookieOption(cookie.WithXSRFCookieName(name))
}

// WithXSRFHeaderName sets the header name for the XSRF header.
func WithXSRFHeaderName(name string) CookieOption {
	return CookieOption(cookie.WithXSRFHeaderName(name))
}

// BaseSessionOption configures the session itself. It is an option of every session
// type. The With functions of this package that return one are the only way to make an
// option that sets something: the type is an opaque value with no exported field and
// no method, which a program passes to a constructor and can do nothing else with. It
// is not a function, so no generic function instantiated with it learns the type of
// the session it configures, and nothing about it hands a program that session. The
// zero value, which a program can declare, sets nothing and is refused by every
// constructor.
type BaseSessionOption = sessioncore.BaseSessionOption

// WithLogHandler sets the LogHandler. (default: httpio.Log)
func WithLogHandler(l LogHandler) BaseSessionOption {
	return sessioncore.NewBaseSessionOption(func(b *basesession.BaseSession) {
		b.Handle = l
	})
}

// WithSessionTableName sets the name of the session table. (default: Sessions) A
// name that is not a plain identifier (a letter or underscore, then up to 127 letters,
// digits or underscores) is refused by the session type's constructor, as every
// table-name option's is.
func WithSessionTableName(name string) BaseSessionOption {
	return sessioncore.NewBaseSessionOption(func(b *basesession.BaseSession) {
		b.TableNames = append(b.TableNames, basesession.TableName{Option: "WithSessionTableName", Name: name, Set: b.Storage.SetSessionTableName})
	})
}

// WithUserTableName sets the name of the user table. (default: SessionUsers)
func WithUserTableName(name string) BaseSessionOption {
	return sessioncore.NewBaseSessionOption(func(b *basesession.BaseSession) {
		b.TableNames = append(b.TableNames, basesession.TableName{Option: "WithUserTableName", Name: name, Set: b.Storage.SetUserTableName})
	})
}

var defaultSessionTimeout = sessioncore.DefaultSessionTimeout

// WithSessionTimeout sets the session timeout: how long a session may sit idle. A
// timeout longer than 30 days is refused when the session is built, since a session's
// row is removed 30 days after its last activity. (default: 10m)
func WithSessionTimeout(d time.Duration) BaseSessionOption {
	return sessioncore.NewBaseSessionOption(func(b *basesession.BaseSession) {
		b.SessionTimeout = d
	})
}

// AutoUpgradeHashes controls if password hashes will be auto upgraded (default: true)
func AutoUpgradeHashes(a bool) PasswordOption {
	return sessioncore.AutoUpgradeHashes(a)
}

// HashAlgorithm controls hashing algrorithm (default: securehash.Argon2())
func HashAlgorithm(hasher securehash.HashAlgorithm) PasswordOption {
	return sessioncore.HashAlgorithm(hasher)
}

// AttemptLimit sets how failed password attempts are limited: failures failed attempts
// on a name within window lock the name for lock, whether a user exists under the name
// or not, and an attempt during the lock is refused with too_many_attempts and the
// wait. The client's address and the login's XSRF cookie are each allowed ten times
// failures, across names, within window before they are locked for lock, and every
// attempt a client makes during a wait extends its own lock. A success, an MFA
// completion and a password change reset the name. (default: 5 failures within 15
// minutes lock the name for 15 minutes) See "Attempt limiting and the after-sign-in
// hook" in the README.
func AttemptLimit(failures int, window, lock time.Duration) PasswordOption {
	return sessioncore.AttemptLimit(failures, window, lock)
}

// MinimumPasswordStrength sets how strong a password must be to be set, in bits of the
// library's estimate of how hard it is to guess: a password under it is refused on every
// path that sets one, and the strength route answers against it. A password on the list
// of passwords found in breaches is refused whatever the minimum. (default: 30) See
// "Password strength" in the README.
func MinimumPasswordStrength(bits int) PasswordOption {
	return sessioncore.MinimumPasswordStrength(bits)
}

// UsernameIsEmail declares, on the password method, that the username is the user's
// email address: one value, which the users table derives from the username (see the
// README's "Users and their email address" for the DDL). The login page asks for the
// address, a sign-up's username is the address, renaming a user is refused, and a
// person who verifies a new address is renamed to it, with their live sessions.
// Without it the two are apart: the username is chosen, the address is added and
// verified separately, and sign-in is by username. (default: apart)
func UsernameIsEmail() PasswordOption {
	return sessioncore.UsernameIsEmail()
}
