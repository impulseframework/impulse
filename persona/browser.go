package persona

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strings"

	"github.com/go-playground/errors/v5"
)

const (
	// browserCookiePrefix names the cookie persona sets in the browser that starts a
	// sign-in: persona-signin-<request id>. Only that browser may pick for the sign-in and
	// collect its code.
	browserCookiePrefix = "persona-signin-"
	// hostCookiePrefix goes before that name under an https issuer. A browser takes a cookie
	// so named only from the host itself, over https, for the path "/" and with no Domain,
	// so neither a page of a sibling host nor a plain-http answer can set one in a browser
	// and have it pass for the browser that started the sign-in.
	hostCookiePrefix = "__Host-"
	// browserSecretBytes is how many random bytes the cookie's value carries.
	browserSecretBytes = 32
)

// callerKey is the context key of the call the provider is answering.
type callerKey struct{}

// caller is the call the provider is answering, as its storage reads it: the provider
// library hands its storage the request's context and nothing else, so the handler puts the
// response writer and the request there for the storage to set the browser's cookie, read it
// back, and read the host's signed-in person.
type caller struct {
	svc *Service
	w   http.ResponseWriter
	r   *http.Request
}

// callerFrom is the call the provider is answering, when the context carries one.
func callerFrom(ctx context.Context) (*caller, bool) {
	c, ok := ctx.Value(callerKey{}).(*caller)

	return c, ok
}

// mint sets the cookie of a new sign-in in the browser, 32 random bytes in Base64 URL that
// last as long as the request, and returns the hash of its value, which the request keeps.
// The value itself is stored nowhere.
func (c *caller) mint(requestID string) (string, error) {
	secret := make([]byte, browserSecretBytes)
	if _, err := rand.Read(secret); err != nil {
		return "", errors.Wrap(err, "rand.Read()")
	}
	value := base64.RawURLEncoding.EncodeToString(secret)
	name, path := c.svc.browserCookie(requestID)
	// Secure follows the issuer: an https issuer's cookie is sent over https alone, and an
	// http issuer, which AllowInsecureIssuer admits for development, could set no other.
	// nosemgrep: go.lang.security.audit.net.cookie-missing-secure.cookie-missing-secure
	http.SetCookie(c.w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     path,
		MaxAge:   int(requestLifetime.Seconds()),
		Secure:   c.svc.issuer.Scheme == secureScheme,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})

	return browserHash(value), nil
}

// startedHere reports whether the browser is the one that started the sign-in.
func (c *caller) startedHere(req *Request) bool {
	return c.svc.startedHere(c.r, req)
}

// actor is the host's signed-in person.
func (c *caller) actor() (*Actor, bool) {
	return c.svc.cfg.Actor(c.r)
}

// mayCollect reports whether the call may collect the code of a picked sign-in: it comes
// from the browser that started the sign-in, and the host says that browser is signed in as
// the person who picked.
func (c *caller) mayCollect(req *Request) bool {
	if !c.startedHere(req) {
		return false
	}
	actor, ok := c.actor()

	return ok && actor != nil && actor.ID == req.ActorID
}

// startedHere reports whether the request comes from the browser that started the sign-in:
// it carries the sign-in's cookie, whose value hashes to the hash the request keeps. The
// hashes are compared in constant time. The cookie is read under the one name the issuer's
// sign-ins set it under (browserCookie), so under an https issuer a cookie of the plain
// name, which a browser takes from any host of the same site, starts nothing.
func (s *Service) startedHere(r *http.Request, req *Request) bool {
	if req.BrowserHash == "" {
		return false
	}
	name, _ := s.browserCookie(req.ID)
	ck, err := r.Cookie(name)
	if err != nil {
		return false
	}

	return subtle.ConstantTimeCompare([]byte(browserHash(ck.Value)), []byte(req.BrowserHash)) == 1
}

// browserCookie is the name and the path of a sign-in's cookie. Under an https issuer the
// name carries hostCookiePrefix, which a browser takes for the path "/" alone. Under an
// http issuer, which AllowInsecureIssuer admits for development, no browser takes that
// prefix, so the cookie keeps its plain name and the issuer's path.
func (s *Service) browserCookie(requestID string) (name, path string) {
	if s.issuer.Scheme == secureScheme {
		return hostCookiePrefix + browserCookiePrefix + requestID, "/"
	}
	path = strings.TrimSuffix(s.issuer.Path, "/")
	if path == "" {
		path = "/"
	}

	return browserCookiePrefix + requestID, path
}

// browserHash is the SHA-256, in hexadecimal, of a browser cookie's value.
func browserHash(value string) string {
	sum := sha256.Sum256([]byte(value))

	return hex.EncodeToString(sum[:])
}
