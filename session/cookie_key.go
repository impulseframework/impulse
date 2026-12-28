package session

import (
	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/session/cookie"
)

// CookieKey returns the configured session cookie key once it is a cookie key: standard
// Base64 of at least 32 random bytes (cookie.CheckKey). No key, or any other key, is
// refused, so an application never runs on a key nothing else knows.
func CookieKey(configured string) (string, error) {
	if configured == "" {
		return "", errors.New("the session cookie key is not set: set the setting the application's configuration reads it from " +
			"(APP_COOKIE_KEY in an application impulse new made) to Base64 of at least 32 random bytes; " +
			"the development environment template makes one for the checkout, and a deployment generates it")
	}
	if err := cookie.CheckKey(configured); err != nil {
		return "", errors.Wrap(err, "cookie.CheckKey()")
	}

	return configured, nil
}
