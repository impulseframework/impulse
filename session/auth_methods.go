package session

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/httpio"
	"github.com/impulseframework/impulse/securehash"
	"github.com/impulseframework/impulse/session/internal/attempts"
	internalcookie "github.com/impulseframework/impulse/session/internal/cookie"
	"github.com/impulseframework/impulse/session/internal/sessioncore"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/sessionstorage"
	"github.com/impulseframework/impulse/session/signin"
	"github.com/impulseframework/impulse/tracer"
)

// signInRegistry is the Auth the password method is registered on. It lets
// PasswordSignIn accept an Auth of any SessionData, UserData and transaction type and
// return a method type that is not generic. An external method registers through
// signin.Core, which the Auth implements with RegisterExternal.
type signInRegistry interface {
	register(reg *signInRegistration) *PasswordMethod
}

var (
	_ signInRegistry        = (*Auth[NoCustomData, NoCustomData, struct{}])(nil)
	_ signin.Core[struct{}] = (*Auth[NoCustomData, NoCustomData, struct{}])(nil)
)

// signInRegistration is what the password method's registration asks the Auth to
// register.
type signInRegistration struct {
	name   string
	method sessioninfo.AuthMethod
	// password is the password method's settings.
	password *sessioncore.PasswordSettings
	// err is a misuse the registration function found in its own arguments.
	err error
}

// externalMethod is a registered redirect-based method with the account rule its
// registration gave it, the application's own, nil for none.
type externalMethod[Tx any] struct {
	*signin.Method
	name string
	rule signin.AccountRule[Tx]
	// seededUsers is the registration's declaration that its provider's names are the
	// application's own (signin.Registration.SeededUsers).
	seededUsers bool
	// handlers are the login, callback and front-channel logout RegisterExternal built
	// for the registration: what SignInHandlers answers under its name.
	handlers signin.Handlers
}

// signInMethods are an Auth's registered sign-in methods. Registration writes them
// under mu until the Auth is first used. After that they are read-only, and requests
// read them without the lock.
type signInMethods[Tx any] struct {
	mu    sync.Mutex
	inUse atomic.Bool

	// registered holds the names of every registration, the password method's being
	// its method name.
	registered map[string]bool
	// syncing is the name of the registration whose directory writes the roles of
	// everyone on the Auth (its Method's SyncRoles is set), "" when none does. Such a
	// registration stands alone: role authority is the Auth's, not a registration's,
	// so a second method beside it would be a second authority over the same users
	// (a person it provisions holds nothing, and the surface refuses to seat them
	// because the directory will not). refuseBeside holds the rule both ways.
	syncing string
	// listed holds the names Methods was given, the methods the login page offers, in
	// the page's order; nil when the application wired its page without Methods. labels
	// holds the label each was first listed under, the words its button carries: what a
	// read that is served beside no list answers with (AuthAPI.SignInMeans). lists
	// holds every list as Methods was given it, since an Auth served on two outlets
	// lists its methods twice, each under that outlet's own words.
	listed []string
	labels map[string]string
	lists  []methodsListing
	// hasher and autoUpgrade are the password method's settings. They keep their
	// defaults when it is not registered, since user management still hashes
	// passwords.
	hasher      *securehash.SecureHasher
	autoUpgrade bool
	// minimumStrength is the bits a password must reach to be set (strongEnough): the
	// password method's minimum, the default while it is not registered, since user
	// management still sets passwords.
	minimumStrength int
	// attempts limits failed password attempts. It is built over the store under the
	// default limit, and the password method's registration replaces it with one
	// under its own, so a password check through the API is limited either way.
	attempts *attempts.Limiter
	// asks counts the questions each client asks the password strength route, under
	// strengthAskLimit, apart from attempts, so asking never locks a sign-in. It asks
	// the store nothing.
	asks *attempts.Limiter
	// compare checks a password against a hash with the method's hasher; a test counts
	// the checks through it.
	compare func(hash *securehash.Hash, password string) (upgrade bool, err error)
	// dummy is a hash the method's hasher made of a random secret, compared against for
	// a name that has no user or no password, so a refusal takes as long as one for a
	// wrong password. It is made once, at the first check, when the hasher is fixed.
	dummy     *securehash.Hash
	dummyOnce sync.Once
	// external holds the registered redirect-based methods by registration name.
	external map[string]*externalMethod[Tx]
	// password is the password method's registration, nil until it is registered: its
	// username shape.
	password *sessioncore.PasswordSettings
	// passwordHandlers are the password method's handlers, nil until it is registered:
	// what PasswordSignIn returns, and what the Auth answers the generated router's
	// PasswordLogin, PasswordChange, PasswordRemove and PasswordStrength with.
	passwordHandlers *PasswordMethod
	// outlets holds the names of the registered machine outlets (RegisterMachineOutlet),
	// the only outlets tokens are issued for and accepted on.
	outlets map[string]bool
}

// methodsListing is one list Methods was given, as far as a read served beside it
// needs it: the label it gave each method, and the path it named for the read of what
// a person signs in with, by which that read finds the list it is served beside.
type methodsListing struct {
	labels      map[string]string
	signInMeans string
}

// labelsServedAt are the labels of the methods as the list beside the request path
// gives them: the labels of the one list that names path as its sign-in means route,
// and for a method that list does not name, or where no list or more than one names
// the path, the label the method was first listed under. So an Auth served on two
// outlets answers each outlet's read in that outlet's words.
func (m *signInMethods[Tx]) labelsServedAt(path string) map[string]string {
	var beside *methodsListing
	for i := range m.lists {
		if m.lists[i].signInMeans != path {
			continue
		}
		if beside != nil {
			return m.labels
		}
		beside = &m.lists[i]
	}
	if beside == nil {
		return m.labels
	}
	labels := maps.Clone(m.labels)
	maps.Copy(labels, beside.labels)

	return labels
}

// passwordRegistered reports whether the password method is registered.
func (m *signInMethods[Tx]) passwordRegistered() bool {
	return m.password != nil
}

// usernameIsEmail reports whether the password method declares the username as the
// email address.
func (m *signInMethods[Tx]) usernameIsEmail() bool {
	return m.password != nil && m.password.UsernameIsEmail
}

// offeredNames are the names of the methods the login page offers, in the order it
// shows them: the listing's when the application wrote one with Methods, every
// registration's, sorted, when it wired the page without one.
func (m *signInMethods[Tx]) offeredNames() []string {
	if m.listed != nil {
		return m.listed
	}

	return slices.Sorted(maps.Keys(m.registered))
}

// offered reports whether the method registered under name is offered on the login
// page (offeredNames).
func (m *signInMethods[Tx]) offered(name string) bool {
	return slices.Contains(m.offeredNames(), name)
}

// admittingMethodNames are the names of the external registrations the login page
// offers that could admit an identity with this email address, in the page's order:
// those whose method admits the address or cannot tell (a nil AdmitsAddress). The
// invitation answers carry them, so the page hides the buttons that would refuse the
// invitee. The password method is never among them; the answers tell its presence
// apart. The list is empty, never nil, when no such registration could admit the
// address.
func (a *Auth[S, U, Tx]) admittingMethodNames(email string) []string {
	m := a.registered()
	names := []string{}
	for _, name := range m.offeredNames() {
		if ext, ok := m.external[name]; ok && (ext.AdmitsAddress == nil || ext.AdmitsAddress(email)) {
			names = append(names, name)
		}
	}

	return names
}

// couldAdmitAddress reports whether a sign-in method the login page offers could admit
// an identity with this email address, which an invitation about to be sent to it
// asks: the password method, since the invited person then creates an account with a
// password, or an external registration that admits the address or cannot tell
// (admittingMethodNames). An Auth with no method at all admits, having nothing to
// judge by.
func (a *Auth[S, U, Tx]) couldAdmitAddress(email string) bool {
	m := a.registered()

	return len(m.registered) == 0 || m.offered(string(sessioninfo.MethodPassword)) || len(a.admittingMethodNames(email)) > 0
}

// init sets the methods of a new Auth over storage, before any registration: the
// default hasher, minimum strength and attempt limit, the ask limit of the password
// strength route, no external methods.
func (m *signInMethods[Tx]) init(storage sessionstorage.AuthStore[Tx]) {
	m.registered = make(map[string]bool)
	m.hasher = securehash.New(securehash.Argon2())
	m.autoUpgrade = true
	m.minimumStrength = sessioncore.DefaultMinimumStrength
	m.attempts = attempts.New(sessioncore.DefaultAttemptLimit, storage)
	m.asks = attempts.New(strengthAskLimit, storage)
	m.external = make(map[string]*externalMethod[Tx])
	m.outlets = make(map[string]bool)
	m.compare = func(hash *securehash.Hash, password string) (bool, error) {
		return m.hasher.Compare(hash, password)
	}
}

// comparePassword checks password against hash, reporting whether the hash should be
// upgraded. A nil hash (a user without a password) fails like a wrong password, so the
// hasher never sees nil.
func (m *signInMethods[Tx]) comparePassword(hash *securehash.Hash, password string) (upgrade bool, err error) {
	if hash == nil {
		return false, sessioncore.ErrNoPassword
	}
	upgrade, err = m.compare(hash, password)
	if err != nil {
		return false, errors.Wrap(err, "securehash.SecureHasher.Compare()")
	}

	return upgrade, nil
}

// dummyHash is the hash compared against for a name with no user or no password. It
// is nil only when the hasher failed to make it, which is logged by the check that
// found out.
func (m *signInMethods[Tx]) dummyHash() (*securehash.Hash, error) {
	var err error
	m.dummyOnce.Do(func() {
		secret := make([]byte, 32)
		if _, err = rand.Read(secret); err != nil {
			err = errors.Wrap(err, "rand.Read()")

			return
		}
		m.dummy, err = m.hasher.Hash(base64.RawStdEncoding.EncodeToString(secret))
		if err != nil {
			err = errors.Wrap(err, "securehash.SecureHasher.Hash()")
		}
	})

	return m.dummy, err
}

// registered returns the Auth's sign-in methods and closes registration. Every read
// goes through here, so a read never races a registration, but for signInFailureLimit,
// which is asked while the application is still wiring the Auth and takes the lock
// instead.
func (a *Auth[S, U, Tx]) registered() *signInMethods[Tx] {
	if !a.methods.inUse.Load() {
		a.methods.mu.Lock()
		a.methods.inUse.Store(true)
		a.methods.mu.Unlock()
	}

	return &a.methods
}

// signInFailureLimit is SignInFailureLimit: the failures of the limit the attempts are
// counted by as the registrations stand, read under the methods' lock so the read never
// races a registration. It leaves registration open.
func (a *Auth[S, U, Tx]) signInFailureLimit() int {
	a.methods.mu.Lock()
	defer a.methods.mu.Unlock()

	return a.methods.attempts.Limit().Failures
}

// serving wraps every handler and middleware the Auth hands out, so the first request
// closes registration.
func (a *Auth[S, U, Tx]) serving(h http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a.registered()
		h.ServeHTTP(w, r)
	}
}

// refuseRegistration enforces, under the methods lock, the registration rules every
// method shares. A refused registration panics, because it is a wiring mistake found
// at startup, the way http.ServeMux refuses a duplicate pattern. See the README's
// "Registering sign-in methods".
func (a *Auth[S, U, Tx]) refuseRegistration(name string, method sessioninfo.AuthMethod, misuse error) {
	if a.methods.inUse.Load() {
		panic(fmt.Sprintf("session: the %s sign-in method is registered after the Auth is in use (it has served a request or checked a password): register every sign-in method before serving", method))
	}
	if name == "" {
		panic(fmt.Sprintf("session: the %s sign-in method is registered without a name: name each registration (two Entra tenants are two registrations)", method))
	}
	// A sign-in's first auth event carries its method's name. A method named after a
	// step the library runs would record that step with every sign-in, and the
	// library's rules read those events as its own proof (recordsTheLibrarysStep).
	if recordsTheLibrarysStep(method) {
		panic(fmt.Sprintf("session: a sign-in method is registered as the method %q, the name of a step the library runs and records itself "+
			"(the mailed code, a remembered browser, a connection's attestation, a tenant's word for its directory): give the method a name of its own, such as \"partner\"", method))
	}
	// The registration's state cookie is named for it; a name no cookie can carry is
	// refused here rather than at the first login.
	probe := &http.Cookie{Name: internalcookie.StateCookieName(a.cookies.CookieName, name), Value: "x", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode}
	if err := probe.Valid(); err != nil {
		panic(fmt.Sprintf("session: the %s sign-in method is registered under the name %q, which cannot name its state cookie (%v): "+
			"use letters, digits and hyphens, such as \"lakeside-entra\"", method, name, err))
	}
	if a.methods.registered[name] {
		panic(fmt.Sprintf("session: the %s sign-in method is registered twice on one Auth under the name %q: give each registration its own name", method, name))
	}
	if misuse != nil {
		panic(fmt.Errorf("session: the %s sign-in method: %w", method, misuse))
	}
}

// refuseBeside holds the rule that a registration whose directory writes the roles
// stands alone on its Auth, in both orders of registration: the method being registered
// synchronizes roles (syncs) and another method is registered already, or a syncing
// registration is registered already and any method follows. Role authority is the
// Auth's, not a registration's: the Auth is one users table, one role file and one
// administration surface, so when a directory writes the roles it writes them for
// everyone in the table, and a second way in would be a second authority over the same
// people (a person it provisions holds nothing at their first sign-in, and the
// administration surface refuses to seat them because the directory will not). Two
// populations with two authorities are two Auths. Both messages name the two ways out.
func (a *Auth[S, U, Tx]) refuseBeside(name string, method sessioninfo.AuthMethod, syncs bool) {
	if a.methods.syncing != "" {
		panic(fmt.Sprintf("session: the %s sign-in method %q is registered beside %q, whose directory writes the roles of everyone on this Auth: "+
			"a registration that synchronizes roles stands alone. Register %q on an Auth of its own, or construct %q with DisableRoleSync so the application assigns the roles",
			method, name, a.methods.syncing, name, a.methods.syncing))
	}
	if syncs && len(a.methods.registered) > 0 {
		others := slices.Sorted(maps.Keys(a.methods.registered))
		panic(fmt.Sprintf("session: the %s sign-in method %q synchronizes roles and is registered beside %s: "+
			"a registration that synchronizes roles stands alone, since its directory writes the roles of everyone on the Auth. "+
			"Register it on an Auth of its own, or construct it with DisableRoleSync so the application assigns the roles",
			method, name, strings.Join(others, ", ")))
	}
}

// register registers the password method and returns its handlers, which the Auth keeps.
func (a *Auth[S, U, Tx]) register(reg *signInRegistration) *PasswordMethod {
	if a == nil {
		panic(fmt.Sprintf("session: the %s sign-in method is registered on a nil *Auth: pass the Auth NewAuth returned", reg.method))
	}

	a.methods.mu.Lock()
	defer a.methods.mu.Unlock()

	a.refuseRegistration(reg.name, reg.method, reg.err)
	a.refuseBeside(reg.name, reg.method, false)
	a.methods.registered[reg.name] = true
	a.methods.hasher, a.methods.autoUpgrade = reg.password.Hasher, reg.password.AutoUpgrade
	a.methods.minimumStrength = reg.password.MinimumStrength
	a.methods.attempts = attempts.New(reg.password.Attempts, a.storage)
	settings := *reg.password
	a.methods.password = &settings
	a.storage.SetUsernameIsEmail(settings.UsernameIsEmail)

	a.methods.passwordHandlers = &PasswordMethod{
		login: a.serving(a.passwordLogin()), changeUserPassword: a.serving(a.changeUserPasswordHandler()),
		removeUserPassword: a.serving(a.removeUserPasswordHandler()), strength: a.serving(a.passwordStrengthHandler()),
	}

	return a.methods.passwordHandlers
}

// RegisterExternal registers a redirect-based sign-in method under its registration's
// name and returns its handlers, which the Auth keeps and answers by that name
// (SignInHandlers). It implements signin.Core: the method packages (azure,
// google; workos under internal) reach it through signin.Register, so an application never calls it
// directly. It panics on a registration rule, as refuseRegistration documents, and when
// a registration that synchronizes roles would stand beside another method, as
// refuseBeside documents. A person the registration has no account for is decided by
// its own account rule where it has one, and otherwise by what an administrator chose
// for the method in the running application: open to sign-up, or invite only, which
// every method is until it is opened (signin.AccountRule).
func (a *Auth[S, U, Tx]) RegisterExternal(reg *signin.Registration[Tx]) signin.Handlers {
	if a == nil {
		panic(fmt.Sprintf("session: the %s sign-in method is registered on a nil *Auth: pass the Auth NewAuth returned", reg.Method))
	}

	a.methods.mu.Lock()
	defer a.methods.mu.Unlock()

	a.refuseRegistration(reg.Name, reg.Method, reg.Err)
	if reg.FrontChannelLogout && reg.Issuers == nil {
		panic(fmt.Sprintf("session: the %s sign-in method asks for a front-channel logout handler without declaring its issuers: set Registration.Issuers", reg.Method))
	}
	m, err := reg.Build(a.cookies.ForRegistration(reg.Name))
	if err != nil {
		panic(fmt.Errorf("session: the %s sign-in method: %w", reg.Method, err))
	}
	// A registration has one method name: the one it is registered as is the one the
	// method it builds carries, which every identity of its sign-ins is held to
	// (ownMethod).
	if m.Name != reg.Method {
		panic(fmt.Sprintf("session: the sign-in method registered under the name %q is registered as the method %q and builds a method named %q: "+
			"a registration has one method name, so set Registration.Method and Method.Name to the same one", reg.Name, reg.Method, m.Name))
	}
	a.refuseBeside(reg.Name, reg.Method, m.SyncRoles != nil)
	if m.SyncRoles != nil {
		a.methods.syncing = reg.Name
	}
	h := signin.Handlers{Login: a.serving(a.externalLogin(reg.Name, m)), Callback: a.serving(a.externalCallback(reg.Name, reg.Issuers, m))}
	if reg.FrontChannelLogout {
		h.FrontChannelLogout = a.serving(a.frontChannelLogout(reg.Issuers))
	}
	a.methods.registered[reg.Name] = true
	a.methods.external[reg.Name] = &externalMethod[Tx]{Method: m, name: reg.Name, rule: reg.AccountRule, seededUsers: reg.SeededUsers, handlers: h}

	return h
}

// registerMethod registers reg on auth. The registration functions all go through it.
func registerMethod(auth signInRegistry, reg *signInRegistration) *PasswordMethod {
	if auth == nil {
		panic(fmt.Sprintf("session: the %s sign-in method is registered on a nil Auth: pass the Auth NewAuth returned", reg.method))
	}

	return auth.register(reg)
}

// PasswordMethod holds the handlers of the username and password sign-in method.
type PasswordMethod struct {
	login              http.HandlerFunc
	changeUserPassword http.HandlerFunc
	removeUserPassword http.HandlerFunc
	strength           http.HandlerFunc
}

// PasswordSignIn registers username and password sign-in on auth and returns its
// handlers, which auth keeps and answers under the names the generated router asks for
// (PasswordLogin, PasswordChange, PasswordRemove, PasswordStrength). It takes the
// password options (HashAlgorithm, AutoUpgradeHashes, AttemptLimit,
// MinimumPasswordStrength, UsernameIsEmail); cookie and session options belong to
// NewAuth. Whether a person with no account may sign up with a password is no option:
// an administrator opens the method in the running application (see "Sign-up" in the
// README), and until then it is invite only.
//
// It panics when the method is already registered on auth, when auth has served a
// request, when it is given an option that is not a password option, when the attempt
// limit is not at least one failure within a positive window and lock, or when the
// minimum strength is under one bit. The registration is named "password".
func PasswordSignIn(auth signInRegistry, options ...PasswordOption) *PasswordMethod {
	settings := sessioncore.DefaultPasswordSettings()
	reg := &signInRegistration{name: string(sessioninfo.MethodPassword), method: sessioninfo.MethodPassword, password: &settings}
	for _, opt := range options {
		if !settings.Apply(opt) {
			reg.err = errors.New("PasswordSignIn takes password options (HashAlgorithm, AutoUpgradeHashes, AttemptLimit, MinimumPasswordStrength, UsernameIsEmail); pass cookie and session options to NewAuth")
		}
	}
	if limit := settings.Attempts; reg.err == nil && (limit.Failures < 1 || limit.Window <= 0 || limit.Lock <= 0) {
		reg.err = errors.Newf("AttemptLimit(%d, %s, %s): the limit is at least one failure within a positive window, locking for a positive period", limit.Failures, limit.Window, limit.Lock)
	}
	if reg.err == nil && settings.MinimumStrength < 1 {
		reg.err = errors.Newf("MinimumPasswordStrength(%d): the minimum is at least 1 bit", settings.MinimumStrength)
	}

	return registerMethod(auth, reg)
}

// Login accepts {"username", "password"}. On success it applies the sign-in policy and
// either starts the session or creates a pending identity for MFA. It answers
// {"mfaIsRequired": bool}, plus "redirectUrl" when a PendingHook chose one. A refusal
// is 401 with {"message", "code"}, where code is a sessioninfo.LoginRefusalCode.
func (m *PasswordMethod) Login() http.HandlerFunc { return m.login }

// ChangeUserPassword accepts {"oldPassword", "newPassword"} and changes the signed-in
// user's password to one they chose: the old one must match and the new one differ
// (400 otherwise). The old password is checked under the attempt limit, counted under
// the user's name as a login is: a name at the limit is answered 429 with
// too_many_attempts and the wait. The password change mark is cleared, every session of the user is
// destroyed and the caller continues in a new one. It is the one route a user who must
// change their password reaches, so it validates the session itself: route it beside
// the session read and the logout, outside ValidateSession and behind
// ValidateXSRFToken, and name its path to Methods (MethodList.ChangePassword).
func (m *PasswordMethod) ChangeUserPassword() http.HandlerFunc { return m.changeUserPassword }

// RemoveUserPassword accepts {"password"}, the signed-in user's current password, and
// removes it: from then on they sign in through their identity links alone. The
// password must match (400 otherwise), as a change asks, checked under the attempt
// limit as the change checks the old one (429 with too_many_attempts and the wait for a
// name at the limit), and a user with no identity link that can sign them in keeps it,
// their last means of sign-in (409). The user's sessions stand, this one among them. It
// validates the session itself, so it is routed beside the change, outside
// ValidateSession and behind ValidateXSRFToken, and refuses a user who must change
// their password as ValidateSession does (403, password_change_required): a password
// under the mark is changed, not removed. Name its path to Methods (MethodList.RemovePassword)
// for the account page to offer it.
func (m *PasswordMethod) RemoveUserPassword() http.HandlerFunc {
	return m.removeUserPassword
}

// Strength accepts {"password"} and, where the page has them, the person's "username",
// "name" and "email", and answers how strong the password is while the person types it,
// before it is set: {"strongEnough", "strength", "minimum"}, with "reason", one sentence
// that says why, while strongEnough is false. strength is where the password stands from 0
// to 100 and minimum is where the application's minimum (MinimumPasswordStrength) sits on
// the same scale, so a page draws a bar and a mark and calculates nothing; strongEnough is
// true exactly when strength has reached minimum. It is the judgment every path that sets a
// password holds it to, against the details the request carries: it reads no session,
// account or link, and the path that sets the password judges against the account's own.
// The password is in no log line. A client that asks 3,000 times within five minutes, from
// one address or under one cookie, is answered 429 with too_many_attempts and the wait,
// counted apart from sign-in attempts. A person at an invitation, a sign-up or a reset
// link has no session, so route it behind ValidateXSRFToken, outside ValidateSession, and
// name its path to Methods (MethodList.PasswordStrength).
func (m *PasswordMethod) Strength() http.HandlerFunc {
	return m.strength
}

// frontChannelLogout handles a provider-initiated logout: it ends every live session
// whose sign-in carried the provider's session id the request names (?sid=) under an
// issuer the registration declares, and answers 200. A request naming an issuer (?iss=)
// is scoped to it, and refused (400) when the registration does not declare it. A
// request naming none is scoped to the registration's only issuer when it has one, and
// when it serves several, to whichever of its issuers live sessions carry the id under:
// a provider's session id is unique within the provider, and every issuer a registration
// declares is that provider's. Entra sends the sid alone, and the OpenID front-channel
// logout specification leaves iss optional. A request without a sid is 400. The
// provider calls it in a frame, with no session of its own, so it reads nothing from
// the browser: a known sid under a declared issuer is the request's only credential.
func (a *Auth[S, U, Tx]) frontChannelLogout(issuers signin.Issuers) http.HandlerFunc {
	return a.baseSession.Handle(func(w http.ResponseWriter, r *http.Request) error {
		ctx, span := tracer.Start(r.Context())
		defer span.End()

		query := r.URL.Query()
		sid := query.Get("sid")
		if sid == "" {
			return httpio.NewEncoder(w).BadRequestMessage(ctx, "missing sid query parameter")
		}
		iss := query.Get("iss")
		if iss != "" && !issuers.Contains(iss) {
			return httpio.NewEncoder(w).BadRequestMessage(ctx, "iss does not name an issuer of this registration")
		}
		scoped, err := a.logoutIssuers(ctx, issuers, iss, sid)
		if err != nil {
			return httpio.NewEncoder(w).ClientMessage(ctx, err)
		}
		for _, scopedIss := range scoped {
			if err := a.storage.DestroySessionsByProviderSessionID(ctx, scopedIss, sid); err != nil {
				return httpio.NewEncoder(w).ClientMessage(ctx, errors.Wrap(err, "sessionstorage.AuthStore.DestroySessionsByProviderSessionID()"))
			}
		}

		return httpio.NewEncoder(w).Ok(nil)
	})
}

// logoutIssuers is the issuers a provider-initiated logout for sid is scoped to: the
// declared issuer the request names, the registration's only issuer when the request
// names none, or, for a registration serving several, the declared issuers live
// sessions carry sid under.
func (a *Auth[S, U, Tx]) logoutIssuers(ctx context.Context, issuers signin.Issuers, iss, sid string) ([]string, error) {
	if iss != "" {
		return []string{iss}, nil
	}
	if only, ok := issuers.Only(); ok {
		return []string{only}, nil
	}
	recorded, err := a.storage.ProviderSessionIssuers(ctx, sid)
	if err != nil {
		return nil, errors.Wrap(err, "sessionstorage.AuthStore.ProviderSessionIssuers()")
	}
	scoped := make([]string, 0, len(recorded))
	for _, recordedIss := range recorded {
		if issuers.Contains(recordedIss) {
			scoped = append(scoped, recordedIss)
		}
	}

	return scoped, nil
}
