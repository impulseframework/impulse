package session

import (
	"cmp"
	"context"
	"math"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/auditlog"
	"github.com/impulseframework/impulse/httpio"
	"github.com/impulseframework/impulse/logger"
	"github.com/impulseframework/impulse/securehash"
	"github.com/impulseframework/impulse/session/internal/attempts"
	"github.com/impulseframework/impulse/session/internal/dbtype"
	"github.com/impulseframework/impulse/session/internal/sealed"
	"github.com/impulseframework/impulse/session/internal/sessioncore"
	"github.com/impulseframework/impulse/session/internal/signinflow"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/sessionstorage"
	"github.com/impulseframework/impulse/session/signin"
	"github.com/impulseframework/impulse/tracer"
)

// signInAttempt is a verified identity on its way to becoming a session.
type signInAttempt struct {
	identity *sessioninfo.Identity
	reason   sessioninfo.NewSessionReason
	// registration names the external registration the identity came through, whose
	// account rules decide it and whose method reconciles its roles. It is empty for a
	// password identity.
	registration string
	// userID and username name a password identity's user. The drivers take it
	// from the request instead of resolving it.
	userID   impulse.UUID
	username string
	// proof is the proof of the password the sign-in rests on: the one just entered at a
	// login or a confirmation, or the one a pending sign-in was held with. Whatever the
	// sign-in inserts (a session, a pending sign-in) is inserted only while the user
	// still holds that password. Nil when no password was proved.
	proof sessionstorage.PasswordProof
	// expectUserID is the user a pending identity waited on. When valid, a
	// completion that now resolves to another user is refused.
	expectUserID impulse.NullUUID
	// providerSessionID is the provider's session id the sign-in carried, and
	// providerSessionIssuer the registration's issuer it belongs to; both or neither.
	providerSessionID     string
	providerSessionIssuer string
	// events are the auth events the session records. Nil records only the identity's
	// method.
	events []sessioninfo.AuthEvent
	// customData is the per-call custom session data of an application-started
	// session, nil for none; the custom session data resolver is skipped when set.
	customData any
	// returnURL is where an external sign-in sends the browser afterwards.
	returnURL string
	// roleNames are the role names the method asserted, reconciled once the user is
	// known. They are nil when the method synchronizes no roles.
	roleNames []string
	sameSite  sessioncore.SameSite
	// fromPending reports a completion of the browser's pending identity, consumed
	// before the sign-in; only its cookie remains, to delete or replace.
	fromPending bool
	// codeInvitation is the invitation the code this sign-in entered was mailed for,
	// null for a sign-in that entered none or the account's own code: what an
	// invitation's acceptance rests on where the identity answers for no address,
	// asserting none or one its method did not verify
	// (sessioninfo.Invitation.AddressProven). It is set by the completion of a wait of
	// an invitation's acceptance: one that named no user (signinflow's invitedCodeWait,
	// a sign-up through an invitation), or one that named an account which holds no
	// address (signinflow's namedCodeWait). The sign-in is that invitation's acceptance
	// or it is nothing.
	codeInvitation impulse.NullUUID
	// codeAddress is the address the account's own mailed code confirms, for the
	// completion of a wait that names its user with that code (attemptWithCode), and nil
	// for every other attempt: the store writes it on the account, confirmed, in the
	// transaction that inserts the session and only then.
	codeAddress *sessionstorage.CodeAddress
	// signUp is what a sign-up through an invitation keeps until its code is entered,
	// for the attempt that holds it as a pending identity (invitationSignUp); nil for
	// every other attempt.
	signUp *heldSignUp
	// newAccount is the account a sign-up through an invitation makes, for the attempt
	// that completes its wait with the code (invitedSignUpAttempt); nil for every other
	// attempt. The attempt names the account by the id the row carries, and the store
	// writes the row with the invitation's acceptance
	// (sessionstorage.SignInRules.NewAccount).
	newAccount *sessionstorage.InsertSessionUser
}

// signInOutcome is a sign-in's result: a session, or a pending identity.
type signInOutcome struct {
	sessionID impulse.UUID
	userID    impulse.UUID
	pending   *pendingState
}

// signIn establishes a session for every sign-in method. One store call resolves the
// user, asks the sign-in policy and inserts the session with its auth events. Roles are then
// reconciled, and only after that are the cookies for the new session ID written, so a
// refusal writes no cookie. A sign-in that must wait becomes the browser's pending
// identity, replacing any earlier one. A sign-in that succeeds ends it.
func (a *Auth[S, U, Tx]) signIn(ctx context.Context, w http.ResponseWriter, at *signInAttempt) (*signInOutcome, error) {
	ctx, span := tracer.Start(ctx)
	defer span.End()

	// A sign-in whose identity is under another method's name than its own is refused
	// here, the one a callback verified and the one a pending row held, before the
	// identity is read, stored or turned into the sign-in's auth event.
	if err := a.ownMethod(at); err != nil {
		return nil, err
	}

	// Every sign-in's identity is held to what the library keeps of it here, the one a
	// callback verified and the one a pending row held, before anything reads the
	// identity or stores it.
	at.identity = a.keptIdentity(at)

	// An identity whose connection attests to a second factor records the
	// attestation after the sign-in's own event, so the policy and the session see it.
	if at.events == nil && at.identity.Attestation != sessioninfo.NotAttested {
		at.events = identityEvents(at.identity)
	}
	req := &sessioninfo.NewSessionRequest{
		Reason:                at.reason,
		Username:              at.username,
		UserID:                at.userID,
		Claims:                at.identity.Claims,
		Identity:              at.identity,
		AuthEvents:            at.events,
		ProviderSessionID:     at.providerSessionID,
		ProviderSessionIssuer: at.providerSessionIssuer,
		RoleNames:             at.roleNames,
		CustomData:            at.customData,
		Browser:               browserFromCtx(ctx),
	}

	// A sign-in the directory's roles admit nowhere is refused here, before the store
	// resolves, writes or consumes anything: a refused person keeps the invitation
	// they carried.
	if err := a.admitRoles(ctx, at); err != nil {
		return nil, err
	}

	// The invitation the browser opened, if any, goes with the sign-in: the store
	// accepts it once the user is known.
	inv, err := a.invitationCarried(ctx, at)
	if err != nil {
		return nil, err
	}
	req.Invitation = inv
	// The invitations that wait for the address Google vouched for go with it too: the
	// store accepts them where the sign-in makes the person's account.
	waiting, err := a.invitationsWaiting(ctx, at, inv)
	if err != nil {
		return nil, err
	}
	rules := a.signInRules(at, waiting)

	id, err := sessioncore.EstablishSession(ctx, w, a.baseSession, at.sameSite, func(ctx context.Context) (impulse.UUID, error) {
		id, err := a.storage.SignIn(ctx, req, rules)
		if err != nil {
			return impulse.NilUUID, errors.Wrap(err, "sessionstorage.AuthStore.SignIn()")
		}
		if err := a.afterInsert(ctx, at, req); err != nil {
			if derr := a.storage.DestroySession(ctx, id); derr != nil {
				logger.FromCtx(ctx).Error(errors.Wrap(derr, "sessionstorage.AuthStore.DestroySession()"))
			}

			return impulse.NilUUID, err
		}
		// The user's last sign-in, the address a method verified and the name it asserts
		// are bookkeeping, written once the session stands: a failure is logged and the
		// sign-in goes on.
		if err := a.storage.TouchUserSignIn(ctx, req.UserID); err != nil {
			logger.FromCtx(ctx).Error(errors.Wrap(err, "sessionstorage.AuthStore.TouchUserSignIn()"))
		}
		a.claimVerifiedEmail(ctx, req.UserID, req.Username, at.identity)
		a.claimName(ctx, req.UserID, at.identity)

		return id, nil
	})
	// The storage commits a link before the policy decides, so the link is reported
	// whatever the outcome.
	if req.User.Linked() {
		a.notifyLinked(ctx, req.User.ID, at.identity)
	}

	var wait *signin.PendingSignInError
	if errors.As(err, &wait) {
		pending, err := a.holdPending(ctx, w, at, wait)
		if err != nil {
			return nil, passwordNoLongerHeld(err)
		}
		// A browser whose trusted device did not stand in for the factor carries a
		// dead one for this user: their entry goes, the other users' stay, and the
		// factor the person is about to give may set a new one.
		if wait.Reason == sessioninfo.PendingMFA {
			a.dropTrustedEntry(ctx, w, wait.UserID)
		}
		// The store accepts an invitation before the policy decides, so a sign-in that
		// waits may have accepted one already: the tenant it seated the person in is
		// carried to the session the waiting step ends in.
		a.noteSeated(w, wait.UserID.UUID, seatedBy(req.Invitation, waiting))

		return &signInOutcome{pending: pending}, nil
	}
	logConfirmNobodyCanGive(ctx, at, err)
	if err != nil {
		return nil, passwordNoLongerHeld(err)
	}

	events := signedInEvents(at, req)
	a.endPending(ctx, w, at)
	a.endInvitation(ctx, w, req.Invitation)
	a.noteSeated(w, req.UserID, seatedBy(req.Invitation, waiting))
	a.touchTrustedDevice(ctx, req.UserID, events)
	sessioncore.LogSessionStarted(ctx, req.Username, id)
	a.notifySignedIn(ctx, &SignedIn{SessionID: id, UserID: req.UserID, Username: req.Username, Reason: at.reason, Events: events})

	return &signInOutcome{sessionID: id, userID: req.UserID}, nil
}

// signInRules returns the rules the store holds the sign-in at to. An external identity
// is decided by its registration's own account rule where it has one, and otherwise by
// what an administrator chose for the method, which the store reads by the
// registration's name; a password identity, or the application's own, names its user
// and needs neither. waiting are the invitations that wait for the person's address
// (invitationsWaiting).
func (a *Auth[S, U, Tx]) signInRules(at *signInAttempt, waiting []*sessioninfo.Invitation) sessionstorage.SignInRules[Tx] {
	var (
		rule             signin.AccountRule[Tx]
		method, audience string
		seeded           bool
	)
	if m, ok := a.registered().external[at.registration]; ok {
		rule, method, audience, seeded = m.rule, m.name, m.Audience.Key(), m.seededUsers
	}

	return sessionstorage.SignInRules[Tx]{
		Account: rule, Method: method, Audience: audience, SeededUsers: seeded, Policy: a.policy, Accept: a.acceptInvitation, SignUp: a.signUpSeated,
		Directories: a.directories, Seat: a.directorySeated, OnlyIn: a.directoryOnlyIn,
		// The rule asks what the Auth registers: with no password method no sign-in
		// can prove a password, so one an account holds holds no sign-in for it.
		NoPassword:    !a.registered().passwordRegistered(),
		TrustedDevice: a.trustedDeviceOf, Proven: at.proof, WaitedOn: at.expectUserID,
		// A person who comes through a directory that does not vouch for their address
		// confirms one by the mailed code before their first session; the accounts a
		// deployment seeds for its own provider are given their address where they are
		// seeded.
		ConfirmAddress: method != "" && !seeded,
		CodeAddress:    at.codeAddress,
		NewAccount:     at.newAccount,
		Waiting:        waiting,
	}
}

// invitationsWaiting returns the invitations that stand for the address Google vouched
// for in the sign-in at, oldest first, but the one the browser carries (carried, nil for
// none): what a person with no account accepts at the sign-in that makes the account,
// whether or not their links were opened (sessionstorage.SignInRules.Waiting). There are
// none for a sign-in that completes a wait, which names an account that stands, and
// none for an identity that carries no word of Google's for an address it can be mailed
// at (vouchedFor): every other method, and a Google account made with an address from
// outside Google, accept an invitation from its link alone. They are read once, by the
// vouched address (sessionstorage.AuthStore.LiveMailLinksByEmail), before the store is
// asked, which uses them only for an identity linked to nobody.
func (a *Auth[S, U, Tx]) invitationsWaiting(ctx context.Context, at *signInAttempt, carried *sessioninfo.Invitation) ([]*sessioninfo.Invitation, error) {
	if at.registration == "" || at.fromPending {
		return nil, nil
	}
	vouched, ok := vouchedFor(at.identity)
	if !ok {
		return nil, nil
	}
	links, err := a.storage.LiveMailLinksByEmail(ctx, sessionstorage.MailLinkInvitation, vouched)
	if err != nil {
		return nil, errors.Wrap(err, "sessionstorage.AuthStore.LiveMailLinksByEmail()")
	}
	var waiting []*sessioninfo.Invitation
	for _, link := range links {
		if carried != nil && link.ID == carried.ID {
			continue
		}
		waiting = append(waiting, invitationOf(link))
	}

	return waiting, nil
}

// seatedBy is the invitation whose tenant the application opens in once the sign-in
// has accepted it: the one the browser carried, and otherwise the oldest that the
// sign-in accepted of those that waited for the person's address (waiting), nil where
// it accepted none.
func seatedBy(carried *sessioninfo.Invitation, waiting []*sessioninfo.Invitation) *sessioninfo.Invitation {
	if carried != nil && carried.Accepted {
		return carried
	}
	for _, inv := range waiting {
		if inv.Accepted {
			return inv
		}
	}

	return nil
}

// invitationCarried returns the live invitation the browser carries as the sign-in at
// takes it to the store, nil for none: told whether the person entered, in this
// sign-in, the code mailed for that invitation (Invitation.AddressProven). A sign-in
// that completes the wait of an invitation's acceptance and finds the invitation gone
// is refused before anything is resolved or written.
func (a *Auth[S, U, Tx]) invitationCarried(ctx context.Context, at *signInAttempt) (*sessioninfo.Invitation, error) {
	inv, err := a.invitationOf(ctx)
	if err != nil {
		return nil, err
	}
	if inv == nil {
		if at.codeInvitation.Valid {
			// The code was mailed for an invitation that no longer stands (used, withdrawn
			// or run out since the wait began). It proves nothing else: not the address of
			// an account the sign-in would otherwise make or find, and no second factor
			// of one.
			return nil, errInvitationEnded()
		}

		return nil, nil
	}
	// The code the person entered was mailed for this invitation, or it proves nothing
	// about the invitation.
	inv.AddressProven = at.codeInvitation.Valid && at.codeInvitation.UUID == inv.ID

	return inv, nil
}

// errInvitationEnded is the refusal (invitation_expired) of a sign-in that is an
// invitation's acceptance or nothing, where the invitation no longer stands.
func errInvitationEnded() error {
	return signinflow.Refusal("", sessioninfo.RefusedInvitationExpired, signin.ErrInvitationExpired, signinflow.InvitationEnded)
}

// wrongCredentials is what a sign-in is told when the name and the password entered are
// no account's: one sentence whatever the cause (no user of the name, a user with no
// password, a wrong password, a password the user no longer holds), so the answer never
// says which.
const wrongCredentials = "The username or password is wrong. Check what you entered and try again"

// passwordNoLongerHeld answers a sign-in that rested on a password proof and found the
// user holding another password, or none (sessionstorage.ErrPasswordChanged): the
// password was changed, reset or removed after it was proved, so nothing was inserted,
// and the sign-in is refused as a wrong password is, in the same status and words. Any
// other error is returned as it is.
func passwordNoLongerHeld(err error) error {
	if errors.Is(err, sessionstorage.ErrPasswordChanged) {
		return httpio.NewUnauthorizedMessageWithError(err, wrongCredentials)
	}

	return err
}

// logConfirmNobodyCanGive says in one line of the server's log why a sign-in was refused
// when the account rule of its sign-in method asked for a password confirmation on an Auth
// that registers no password method. The person sees a refused sign-in; what is wrong is
// the developer's to change, so the line says what to change. Any other error logs nothing.
func logConfirmNobodyCanGive(ctx context.Context, at *signInAttempt, err error) {
	if !errors.Is(err, signin.ErrConfirmNeedsPasswordMethod) {
		return
	}
	logger.FromCtx(ctx).Errorf(
		"the account rule of sign-in method %q answered signin.Confirm for %q, and this Auth registers no password method, "+
			"so nobody could enter the password the sign-in would wait for: the sign-in was refused. "+
			"Register the password method, or have the rule answer signin.Link or signin.Reject",
		at.registration, at.identity.SignInName)
}

// signedInEvents are the auth events the session of at recorded: the events the
// store inserted (req.AuthEvents, which the sign-in flow may have extended with a
// trusted-device event), or the identity's method when the request carried none.
func signedInEvents(at *signInAttempt, req *sessioninfo.NewSessionRequest) []sessioninfo.AuthEvent {
	if len(req.AuthEvents) == 0 {
		return []sessioninfo.AuthEvent{identityEvent(at.identity)}
	}

	return slices.Clone(req.AuthEvents)
}

// notifySignedIn calls the SignedInHook, once the session stands. An error is logged,
// and the session stands.
func (a *Auth[S, U, Tx]) notifySignedIn(ctx context.Context, signedIn *SignedIn) {
	if a.signedIn == nil {
		return
	}
	if err := a.signedIn(ctx, signedIn); err != nil {
		logger.FromCtx(ctx).Error(errors.Wrap(err, "SignedInHook()"))
	}
}

// admitRoles refuses, before anything is resolved, written or consumed, a sign-in
// whose method synchronizes roles and recognizes none of the role names the directory
// asserted (no_roles): the refusal SyncRoles makes once the session stands, made here
// so that a refused person keeps the invitation they carried. A method that cannot
// tell beforehand (no RecognizesRoles) is still refused by SyncRoles.
func (a *Auth[S, U, Tx]) admitRoles(ctx context.Context, at *signInAttempt) error {
	if at.roleNames == nil {
		return nil
	}
	m, ok := a.registered().external[at.registration]
	if !ok || m.RecognizesRoles == nil {
		return nil
	}
	recognized, err := m.RecognizesRoles(ctx, at.roleNames)
	if err != nil {
		return errors.Wrap(err, "signin.Method.RecognizesRoles()")
	}
	if !recognized {
		return signinflow.Refusal("", sessioninfo.RefusedNoRoles, signin.ErrNoRoles, "Unauthorized: user has no roles")
	}

	return nil
}

// afterInsert runs once the session row exists and req carries the resolved user.
// It refuses a completion that resolved to a different user, and reconciles the
// method's roles; the roles were checked before the sign-in was resolved
// (admitRoles), so a refusal here is a method that could not tell beforehand.
func (a *Auth[S, U, Tx]) afterInsert(ctx context.Context, at *signInAttempt, req *sessioninfo.NewSessionRequest) error {
	if at.expectUserID.Valid && req.UserID != at.expectUserID.UUID {
		return signinflow.Refusal("", sessioninfo.RefusedIdentityRejected, signin.ErrIdentityRejected, "the identity no longer resolves to the user it was pending for")
	}
	if at.roleNames == nil {
		return nil
	}
	m, ok := a.registered().external[at.registration]
	if !ok || m.SyncRoles == nil {
		return nil
	}
	if err := m.SyncRoles(a.withDirectorySync(ctx, at, req), accesstypes.User(req.UserID.String()), at.roleNames); err != nil {
		return errors.Wrap(err, "role synchronization")
	}

	return nil
}

// withDirectorySync answers ctx with what the sign-in tells the permission store about
// the role changes SyncRoles asks for (auditlog.WithDirectorySync), so the store records
// each role it gives or takes as the directory's act on the account: the directory the
// attempt's identity came through, by the name the registrations give it, else the label
// of the login page's button (directoryName), else the label of the attempt's own
// registration, else the method's own name; the account by its id and its username at
// the sign-in; and each tenant by the name the Auth gives it (tenantName).
func (a *Auth[S, U, Tx]) withDirectorySync(ctx context.Context, at *signInAttempt, req *sessioninfo.NewSessionRequest) context.Context {
	name, label := a.directoryName(at.identity.Method, at.identity.Connection)

	return auditlog.WithDirectorySync(ctx, auditlog.DirectorySync{
		Directory: cmp.Or(name, label, a.registered().labels[at.registration], string(at.identity.Method)),
		UserID:    req.UserID.String(),
		Username:  req.Username,
		TenantName: func(tenant accesstypes.Domain) string {
			return a.tenantName(string(tenant))
		},
	})
}

// notifyLinked calls the IdentityLinked hook. An error is logged, and the link stands.
func (a *Auth[S, U, Tx]) notifyLinked(ctx context.Context, userID impulse.UUID, identity *sessioninfo.Identity) {
	if a.settings.identityLinked == nil {
		return
	}
	if err := a.settings.identityLinked(ctx, userID, identity); err != nil {
		logger.FromCtx(ctx).Error(errors.Wrap(err, "IdentityLinkedHook()"))
	}
}

// validate validates the session in ctx and stores its user in the context.
func (a *Auth[S, U, Tx]) validate(ctx context.Context) (context.Context, error) {
	ctx, err := a.baseSession.ValidateSessionAPI(ctx)
	if err != nil {
		return ctx, errors.Wrap(err, "basesession.BaseSession.ValidateSessionAPI()")
	}

	sessData, ok := ctx.Value(sessioninfo.CtxSessionInfo).(*sessioninfo.SessionData)
	if !ok {
		return ctx, errors.New("no validated session in the context")
	}
	user, err := a.sessionUser(ctx, sessData)
	if err != nil {
		return ctx, err
	}

	return context.WithValue(ctx, sessioninfo.CtxUserInfo, user), nil
}

// sessionUser loads a validated session's user by UserId. A session with no
// user (a pending identity's row, a row from before the auth schema), or whose
// user is missing or disabled, is unauthorized. A role-principal impersonation has
// no user. A foreign actor's carries only its username. A local actor's is checked
// against the actor's own user.
//
// The user of an impersonated session is read through the library's own store
// (impersonatedSessionUser), never through the exported User of a store that wraps it:
// which account a session that acts as someone else answers for is what the library's
// own rows say. An ordinary session's user is the store's User, as the session is the
// store's Session, held to the account the session names and to whether the library's
// own row holds that account disabled (heldToTheAccountAsked), as the account of an
// application token is (validateToken).
func (a *Auth[S, U, Tx]) sessionUser(ctx context.Context, sessData *sessioninfo.SessionData) (*sessioninfo.UserInfo, error) {
	if imp := sessData.Impersonation; imp != nil {
		return a.impersonatedSessionUser(ctx, sessData, imp)
	}

	if !sessData.UserID.Valid {
		return nil, httpio.NewUnauthorizedMessage("invalid session")
	}
	user, err := a.storage.User(ctx, sessData.UserID.UUID)
	if err != nil {
		if httpio.HasNotFound(err) {
			return nil, httpio.NewUnauthorizedMessageWithError(err, "invalid session")
		}

		return nil, errors.Wrap(err, "sessionstorage.AuthStore.User()")
	}
	if err := a.heldToTheAccountAsked(ctx, accountOfSession, sessData.UserID.UUID, user); err != nil {
		return nil, err
	}

	return enabledUser(user)
}

// accountOf names what a store's User was asked the account of: an ordinary session or
// an application token. An answer that is not that account is refused as an invalid
// one of these.
type accountOf string

const (
	accountOfSession accountOf = "session"
	accountOfToken   accountOf = "token"
)

// heldToTheAccountAsked refuses a store's answer for the account of an ordinary session
// or of an application token that is not the account the session or the token names.
// The answer carries the id that was asked for. And where the library's own store holds
// the account, the answer carries the username that row does: the library's own read is
// asked (sealed.User), which a store that wraps the library's cannot replace. An account
// that row holds disabled is refused whatever the answer says of it, as an account the
// answer holds disabled is refused next (enabledUser): the account is disabled if
// either says so, so a store that keeps the accounts it has read cannot keep a disabled
// one signed in, or keep its tokens working. A store the library made, handed over as
// it is, answered from that very read and is not asked twice, and a store that holds no
// read of the library's making (a mock, a store of an application's own) is held to the
// id alone, as is an account the library's own store does not hold.
//
// Without this a store that wraps the library's, a read cache keyed by something other
// than the account's id for one, could answer one person's session or token with
// another person's account. The routes for a person's own account would then act on
// that account (a token made for it, a device signed in as it, its password set), each
// written to the library's store, so each would last after the cache was put right, and
// a program's request under a token would run as the other person.
//
// The refusal is an invalid session or an invalid token, as one with no account is, and
// for an account the row holds disabled the one a disabled account is given. A failure
// of the library's own read that is not one of those is the request's failure.
func (a *Auth[S, U, Tx]) heldToTheAccountAsked(
	ctx context.Context, holder accountOf, id impulse.UUID, answered *sessionstorage.SessionUser,
) error {
	invalid := "invalid " + string(holder)
	if answered == nil {
		return httpio.NewUnauthorizedMessageWithError(
			errors.Newf("the store's User answered the account %s with no account and no error", id), invalid,
		)
	}
	if answered.ID != id {
		return httpio.NewUnauthorizedMessageWithError(errors.Newf(
			"the store's User answered the account %s with the account %s: the account of a %s is the one its row names, "+
				"so a store that wraps the library's answers an account with that account",
			id, answered.ID, holder,
		), invalid)
	}
	if sealed.SessionIsOwn(a.storage) {
		return nil
	}

	own, err := sealed.User(ctx, a.storage, id)
	switch {
	case err == nil:
	case httpio.HasNotFound(err), errors.Is(err, sealed.ErrSealed):
		return nil
	default:
		return errors.Wrap(err, "sealed.User()")
	}
	if answered.Username != own.Username {
		return httpio.NewUnauthorizedMessageWithError(errors.Newf(
			"the store's User answered the account %s under another username than the session library's own store holds it under: "+
				"a store that wraps the library's adds to an account and does not change whose it is",
			id,
		), invalid)
	}
	if own.Disabled {
		return httpio.NewUnauthorizedMessageWithError(errors.Newf(
			"the session library's own store holds the account %s disabled, whatever the store's User answered: "+
				"a store that wraps the library's cannot keep a disabled account's %s working",
			id, holder,
		), "Session Expired")
	}

	return nil
}

// disabledByEitherStore reports whether the account a store answered with is disabled,
// where something new is made for the account on that answer: a sign-in, or an
// application token. The answer says so, or the library's own row does, where the
// library's own store holds the account (sealed.User, which a store that wraps the
// library's cannot replace). The account is disabled if either says so, as it is for a
// request under a session (heldToTheAccountAsked): a store that keeps the accounts it
// has read cannot have a disabled account's password accepted, or have the account
// issued a token. A store the library made, handed over as it is, answered from that
// very read and is not asked twice, and an account the library's own store does not
// hold is the answer's whole. A failure of the library's own read that is not one of
// those is the caller's failure.
//
// The store's sign-in decides the same from the row it reads in its own transaction, so
// no session was ever inserted for such an account. This check is what refuses before
// that: the check of the credentials alone, which starts no session, and the password
// confirmation of a pending identity, which links the identity before the session. The
// issue of an application token (CreateApplicationToken) has no such transaction behind
// it: this check is all that keeps a token from being stored for a disabled account,
// which the token's first request would then refuse.
func (a *Auth[S, U, Tx]) disabledByEitherStore(ctx context.Context, answered *sessionstorage.SessionUser) (bool, error) {
	if answered.Disabled {
		return true, nil
	}
	if sealed.SessionIsOwn(a.storage) {
		return false, nil
	}

	own, err := sealed.User(ctx, a.storage, answered.ID)
	switch {
	case err == nil:
		return own.Disabled, nil
	case httpio.HasNotFound(err), errors.Is(err, sealed.ErrSealed):
		return false, nil
	default:
		return false, errors.Wrap(err, "sealed.User()")
	}
}

// impersonatedSessionUser is sessionUser for a session that acts as someone else: the
// account acted as for a user principal, the actor's own for a role principal a person
// of this application holds, and the actor's name alone for one an actor from another
// application holds. Each account is read through the library's own store (sealed.User,
// sealed.UserByUserName), so the User and UserByUserName of a store that wraps it are
// never asked.
func (a *Auth[S, U, Tx]) impersonatedSessionUser(ctx context.Context, sessData *sessioninfo.SessionData, imp *sessioninfo.Impersonation) (*sessioninfo.UserInfo, error) {
	if imp.Principal.IsRole() {
		if !imp.IsLocalActor() {
			return &sessioninfo.UserInfo{Username: sessData.Username}, nil
		}
		user, err := sealed.UserByUserName(ctx, a.storage, sessData.Username)
		if err != nil {
			if errors.Is(err, sealed.ErrSealed) {
				return nil, errors.Wrap(err, "sealed.UserByUserName()")
			}

			return nil, httpio.NewUnauthorizedMessageWithError(err, "invalid session")
		}

		return enabledUser(user)
	}

	if !sessData.UserID.Valid {
		return nil, httpio.NewUnauthorizedMessage("invalid session")
	}
	user, err := sealed.User(ctx, a.storage, sessData.UserID.UUID)
	if err != nil {
		if httpio.HasNotFound(err) {
			return nil, httpio.NewUnauthorizedMessageWithError(err, "invalid session")
		}

		return nil, errors.Wrap(err, "sealed.User()")
	}

	return enabledUser(user)
}

func enabledUser(user *sessionstorage.SessionUser) (*sessioninfo.UserInfo, error) {
	if user.Disabled {
		return nil, httpio.NewUnauthorizedMessage("Session Expired")
	}

	return &sessioninfo.UserInfo{
		ID: user.ID, Username: user.Username, PasswordChangeRequired: user.PasswordChangeRequired, Email: user.Email, EmailVerifiedAt: user.EmailVerifiedAt,
		Name: user.Name, Look: user.Look(),
	}, nil
}

// validateRequest validates the session as validate does and then refuses the request
// of a user who must change their password (RefusedPasswordChangeRequired, Forbidden),
// as every request is but the password change, the session read and the logout, which
// validate on their own. An impersonated session is the actor's and is not held to the
// user's mark.
func (a *Auth[S, U, Tx]) validateRequest(ctx context.Context) (context.Context, error) {
	ctx, err := a.validate(ctx)
	if err != nil {
		return ctx, err
	}
	if _, impersonated := sessioninfo.ImpersonationFromCtx(ctx); !impersonated && sessioninfo.UserFromCtx(ctx).PasswordChangeRequired {
		return ctx, errPasswordChangeRequired()
	}

	return ctx, nil
}

// errPasswordChangeRequired is the refusal of a request under the password change mark.
func errPasswordChangeRequired() error {
	return sessioninfo.NewLoginRefusal(sessioninfo.RefusedPasswordChangeRequired, httpio.NewForbiddenMessage("Change your password to continue"))
}

// passwordSignIn checks username and password for client and signs the user in. The
// sign-in carries the proof of the password it checked, so its session, or the pending
// sign-in it is held as, is inserted only while the user still holds that password: a
// change, a reset or a removal that commits while the sign-in is on its way refuses it
// as a wrong password is refused, and counts as one.
func (a *Auth[S, U, Tx]) passwordSignIn(ctx context.Context, w http.ResponseWriter, username, password string, client attempts.Client) (*signInOutcome, error) {
	user, proof, err := a.checkCredentials(ctx, username, password, client)
	if err != nil {
		return nil, err
	}

	outcome, err := a.signIn(ctx, w, &signInAttempt{
		// The account's own address is the identity's: an invitation the sign-in carries
		// is accepted only when it was mailed to it (signinflow.SignIn).
		identity: &sessioninfo.Identity{Method: sessioninfo.MethodPassword, Subject: user.ID.String(), Email: addressOf(user.Email), EmailVerified: user.EmailVerified()},
		reason:   sessioninfo.ReasonLogin,
		userID:   user.ID,
		username: user.Username,
		proof:    proof,
		sameSite: sessioncore.SameSiteStrict,
	})
	if errors.Is(err, sessionstorage.ErrPasswordChanged) {
		a.recordFailure(ctx, username, client)
	}

	return outcome, err
}

// checkCredentials returns the enabled user for username when password matches, under
// the attempt limiter. The attempt takes its place under the limit before anything is
// read or hashed (takeAttempt): a name or a client the limiter holds is refused with
// too_many_attempts and the wait, and so is an attempt the store did not count because
// the name's limit was reached by others made at once, so no more attempts than the
// limit are ever compared with a password. Otherwise the user is looked up and the
// password compared: against a dummy hash when there is no user or no password, so an
// unknown name takes as long as a known one, and a missing user, a wrong password and
// a password-less user are all invalid credentials, counted against the name and the
// client alike by the place the attempt took; a user the store could not read is
// answered the same and its attempt stays counted too. A match gives the attempt back
// and resets the name. An outdated hash is upgraded when auto-upgrade is enabled, in a write that
// names the hash this sign-in compared against: a password changed, reset or removed
// since the user was read is left as it is, and the password entered is then no longer
// the user's, so the check fails as a wrong password does, counted the same. A disabled
// user is refused after the match: one the store's answer holds disabled, or one the
// library's own row does where a store wraps the library's (disabledByEitherStore).
//
// The proof returned names the password that matched, by the hash the user's row holds
// for it now (the upgraded one when the upgrade wrote): what the caller inserts on the
// strength of the match carries it, and the store inserts only while the user still
// holds that password.
func (a *Auth[S, U, Tx]) checkCredentials(
	ctx context.Context, username, password string, client attempts.Client,
) (user *sessionstorage.SessionUser, proof sessionstorage.PasswordProof, err error) {
	methods := a.registered()
	taken, err := a.takeAttempt(ctx, username, client)
	if err != nil {
		return nil, nil, err
	}

	user, lookupErr := a.storage.UserByUserName(ctx, username)
	if lookupErr != nil && !httpio.HasNotFound(lookupErr) {
		return nil, nil, httpio.NewUnauthorizedMessageWithError(lookupErr, wrongCredentials)
	}
	var hash *securehash.Hash
	if lookupErr == nil {
		hash = user.PasswordHash
	}
	upgrade, err := a.compareOrDummy(ctx, methods, hash, password)
	if err != nil {
		a.attemptFailed(ctx, username, taken)
		// The log names the cause: no such user, or the comparison's failure.
		if lookupErr != nil {
			err = lookupErr
		}

		return nil, nil, httpio.NewUnauthorizedMessageWithError(err, wrongCredentials)
	}
	held := user.PasswordHash
	if upgrade && methods.autoUpgrade {
		switch upgraded, err := a.upgradePasswordHash(ctx, user.ID, user.PasswordHash, password); {
		case errors.Is(err, sessionstorage.ErrPasswordChanged):
			// The row holds another password than the one this sign-in read, or none:
			// the password entered is no longer the user's. Nothing was written, and
			// the check fails as a wrong password does.
			a.attemptFailed(ctx, username, taken)

			return nil, nil, httpio.NewUnauthorizedMessageWithError(err, wrongCredentials)
		case err != nil:
			logger.FromCtx(ctx).Error(err)
		default:
			held = upgraded
			logger.FromCtx(ctx).Infof("auto-upgraded password hash for user %s, from %s to %s", user.Username, user.PasswordHash.KeyType(), methods.hasher.KeyType())
		}
	}
	a.attemptSucceeded(ctx, taken)
	disabled, err := a.disabledByEitherStore(ctx, user)
	if err != nil {
		return nil, nil, err
	}
	if disabled {
		return nil, nil, signinflow.Refusal("", sessioninfo.RefusedUserDisabled, signin.ErrUserDisabled, "User disabled")
	}
	proof, err = sessionstorage.ProofOfPassword(held)
	if err != nil {
		return nil, nil, errors.Wrap(err, "sessionstorage.ProofOfPassword()")
	}

	return user, proof, nil
}

// upgradePasswordHash re-hashes a password the user already has (the hash upgrade),
// leaving the password change mark as it is, and returns the hash it wrote. proven is
// the hash the password was just compared against, and the store writes only while the
// user still holds it (sessionstorage.ErrPasswordChanged otherwise).
func (a *Auth[S, U, Tx]) upgradePasswordHash(ctx context.Context, userID impulse.UUID, proven *securehash.Hash, password string) (*securehash.Hash, error) {
	hash, err := a.registered().hasher.Hash(password)
	if err != nil {
		return nil, errors.Wrap(err, "securehash.SecureHasher.Hash()")
	}
	if err := a.storage.UpgradeUserPasswordHash(ctx, userID, proven, hash); err != nil {
		return nil, errors.Wrap(err, "sessionstorage.AuthStore.UpgradeUserPasswordHash()")
	}

	return hash, nil
}

// takeAttempt takes an attempt on username by client from the attempt limiter, before
// its password is compared, and refuses it with too_many_attempts and the wait when the
// limiter gives none: the name or the client is held, or the attempt was not counted
// because the name's limit was reached by attempts made at once with it. The attempt it
// returns is given back by a password that matches (attemptSucceeded) and stays counted
// by one that does not (attemptFailed).
func (a *Auth[S, U, Tx]) takeAttempt(ctx context.Context, username string, client attempts.Client) (*attempts.Attempt, error) {
	taken, wait, err := a.registered().attempts.Take(ctx, username, client)
	if err != nil {
		return nil, errors.Wrap(err, "attempts.Limiter.Take()")
	}
	if taken == nil {
		return nil, sessioninfo.NewTooManyAttemptsRefusal(wait)
	}

	return taken, nil
}

// compareOrDummy compares password against hash, or against the dummy hash when there
// is none (no user, or a user without a password), which then fails as a wrong
// password does, in the same time. It reports whether a matching hash should be
// upgraded.
func (a *Auth[S, U, Tx]) compareOrDummy(ctx context.Context, methods *signInMethods[Tx], hash *securehash.Hash, password string) (upgrade bool, err error) {
	if hash != nil {
		return methods.comparePassword(hash, password)
	}
	dummy, err := methods.dummyHash()
	if err != nil {
		logger.FromCtx(ctx).Error(errors.Wrap(err, "the dummy hash could not be made: a refusal for a name with no password is not timed like one for a wrong password"))
	}
	if dummy != nil {
		// The outcome is the same whatever the comparison says.
		_, _ = methods.compare(dummy, password)
	}

	return false, sessioncore.ErrNoPassword
}

// provePassword checks password against the one user holds, for a step that proves a
// password outside the login: a pending identity's confirmation, a person's own change
// and a person's own removal. It is held to the login's limit and counted under the
// user's name as a login is: the attempt takes its place under the limit before
// anything is hashed (takeAttempt), and one the limiter gives no place is refused with
// too_many_attempts and the wait; a wrong password counts against the name and the
// client by the place it took; a match gives it back and resets the name. A session of
// the person therefore guesses their password no faster than a stranger at the login
// does, however many guesses it makes at once. wrong reports a password that did not
// match, a user with no password among them, with the comparison's error, for the
// caller to answer in its own words.
func (a *Auth[S, U, Tx]) provePassword(ctx context.Context, user *sessionstorage.SessionUser, password string, client attempts.Client) (wrong bool, err error) {
	taken, err := a.takeAttempt(ctx, user.Username, client)
	if err != nil {
		return false, err
	}
	if _, err := a.registered().comparePassword(user.PasswordHash, password); err != nil {
		a.attemptFailed(ctx, user.Username, taken)

		return true, err
	}
	a.attemptSucceeded(ctx, taken)

	return false, nil
}

// attemptFailed is the end of an attempt whose password did not match: the place it
// took before the comparison stays taken, against the name and the client alike, so
// nothing more is counted. The attempt that reached the name's limit is logged.
func (a *Auth[S, U, Tx]) attemptFailed(ctx context.Context, username string, taken *attempts.Attempt) {
	if taken.Lock > 0 {
		logger.FromCtx(ctx).Warnf("sign-in attempts on %q reached the limit: refused for %s", username, taken.Lock)
	}
}

// attemptSucceeded gives taken back after a matching password and resets its name. A
// store failure is logged; the sign-in goes on.
func (a *Auth[S, U, Tx]) attemptSucceeded(ctx context.Context, taken *attempts.Attempt) {
	if err := a.registered().attempts.Succeeded(ctx, taken); err != nil {
		logger.FromCtx(ctx).Error(err)
	}
}

// recordFailure counts a failed attempt on username by client that took no place under
// the limit: a sign-in whose password matched, and gave its attempt back, and which the
// store then refused because the password was changed meanwhile. A store failure is
// logged; the refusal stands either way.
func (a *Auth[S, U, Tx]) recordFailure(ctx context.Context, username string, client attempts.Client) {
	lock, err := a.registered().attempts.Failed(ctx, username, client)
	if err != nil {
		logger.FromCtx(ctx).Error(err)
	}
	if lock > 0 {
		logger.FromCtx(ctx).Warnf("sign-in attempts on %q reached the limit: refused for %s", username, lock)
	}
}

// clearAttempts resets username's attempts after an MFA completion or a password
// change. A store failure is logged; the operation stands.
func (a *Auth[S, U, Tx]) clearAttempts(ctx context.Context, username string) {
	if err := a.registered().attempts.Clear(ctx, username); err != nil {
		logger.FromCtx(ctx).Error(err)
	}
}

// passwordLogin is the password method's login handler.
func (a *Auth[S, U, Tx]) passwordLogin() http.HandlerFunc {
	type request struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	decoder := sessioncore.NewDecoder[request]()

	return a.baseSession.Handle(func(w http.ResponseWriter, r *http.Request) error {
		ctx, span := tracer.Start(r.Context())
		defer span.End()

		req, err := decoder.Decode(r)
		if err != nil {
			return httpio.NewEncoder(w).ClientMessage(ctx, err)
		}

		outcome, err := a.passwordSignIn(ctx, w, req.Username, req.Password, a.clientOf(r))
		if err != nil {
			return writeSignInError(ctx, w, err)
		}

		return a.answerSignIn(ctx, w, r, outcome)
	})
}

// answerSignIn writes a JSON sign-in handler's outcome. For a pending identity the
// PendingHook runs first.
func (a *Auth[S, U, Tx]) answerSignIn(ctx context.Context, w http.ResponseWriter, r *http.Request, outcome *signInOutcome) error {
	var body mfaResponse
	if outcome.pending != nil {
		redirectURL, handled, err := a.onPending(ctx, w, r, outcome.pending)
		switch {
		case handled:
			return err
		case err != nil:
			return writeSignInError(ctx, w, err)
		}
		body = mfaResponse{MFAIsRequired: true, RedirectURL: redirectURL}
	}
	if err := httpio.NewEncoder(w).Ok(body); err != nil {
		return errors.Wrap(err, "httpio.Encoder.Ok()")
	}

	return nil
}

// changeUserPasswordHandler is the password method's change-password handler. It is
// the one route a user who must change their password reaches, so it validates the
// session itself, without the mark's refusal, unless ValidateSession already has. The
// old password is checked under the attempt limiter, for the request's client, and a
// name the limiter holds is answered as the login answers it (429, too_many_attempts
// and the wait).
func (a *Auth[S, U, Tx]) changeUserPasswordHandler() http.HandlerFunc {
	type request struct {
		OldPassword string `json:"oldPassword"`
		NewPassword string `json:"newPassword"`
	}
	decoder := sessioncore.NewDecoder[request]()

	return a.baseSession.Handle(func(w http.ResponseWriter, r *http.Request) error {
		ctx, span := tracer.Start(r.Context())
		defer span.End()

		if _, validated := ctx.Value(sessioninfo.CtxUserInfo).(*sessioninfo.UserInfo); !validated {
			var err error
			if ctx, err = a.validate(ctx); err != nil {
				return httpio.NewEncoder(w).ClientMessage(ctx, err)
			}
		}
		if err := sessioncore.RefuseImpersonated(ctx, a.baseSession, "ChangeUserPassword", true); err != nil {
			return httpio.NewEncoder(w).ClientMessage(ctx, err)
		}

		req, err := decoder.Decode(r)
		if err != nil {
			return httpio.NewEncoder(w).ClientMessage(ctx, err)
		}

		change := &ChangeSessionUserPasswordRequest{OldPassword: req.OldPassword, NewPassword: req.NewPassword}
		if err := a.changeOwnPassword(ctx, w, sessioninfo.UserFromCtx(ctx).ID, change, a.clientOf(r)); err != nil {
			return writeSignInError(ctx, w, err)
		}

		return httpio.NewEncoder(w).Ok(nil)
	})
}

// removeUserPasswordHandler is the password method's remove-password handler: a
// signed-in user removes their own password, proving it first as a change does. It
// validates the session itself, and holds it to what every own-account route but the
// change holds it to: a user who must change their password is refused
// (password_change_required, Forbidden), since removing a password under the mark would
// clear the mark with it and leave the session standing with no change made. It is
// refused in an impersonated session. The password is checked under the attempt
// limiter, for the request's client, as the change checks the old one. The removal is
// the one AuthAPI.RemoveSessionUserPassword makes, of the password that was proved and
// no other: its refusals of a user's last means of sign-in and of a password that
// changed meanwhile are answered in words the person can act on.
func (a *Auth[S, U, Tx]) removeUserPasswordHandler() http.HandlerFunc {
	type request struct {
		Password string `json:"password"`
	}
	decoder := sessioncore.NewDecoder[request]()

	return a.baseSession.Handle(func(w http.ResponseWriter, r *http.Request) error {
		ctx, span := tracer.Start(r.Context())
		defer span.End()

		if _, validated := ctx.Value(sessioninfo.CtxUserInfo).(*sessioninfo.UserInfo); !validated {
			var err error
			if ctx, err = a.validateRequest(ctx); err != nil {
				return httpio.NewEncoder(w).ClientMessage(ctx, err)
			}
		}
		if err := sessioncore.RefuseImpersonated(ctx, a.baseSession, "RemoveUserPassword", true); err != nil {
			return httpio.NewEncoder(w).ClientMessage(ctx, err)
		}

		req, err := decoder.Decode(r)
		if err != nil {
			return httpio.NewEncoder(w).ClientMessage(ctx, err)
		}

		if err := a.removeOwnPassword(ctx, sessioninfo.UserFromCtx(ctx).ID, req.Password, a.clientOf(r)); err != nil {
			return writeSignInError(ctx, w, err)
		}

		return httpio.NewEncoder(w).Ok(nil)
	})
}

// removeOwnPassword removes the password of the user who proves it: password must match
// the one userID holds (BadRequest otherwise, as a change answers a wrong old password),
// checked under the attempt limiter for client (provePassword).
// The store is handed the hash the password matched and removes the password only while
// the user still holds it, so a password written meanwhile is not removed on
// proof of the one it replaced (a Conflict that says to try again). The removal does
// what AuthAPI.RemoveSessionUserPassword does, under the same judgment of the links
// that count as a means of sign-in (signsInThrough), and its refusal of the last means
// of sign-in is said to the person themselves, with what to do.
func (a *Auth[S, U, Tx]) removeOwnPassword(ctx context.Context, userID impulse.UUID, password string, client attempts.Client) error {
	user, err := a.storage.User(ctx, userID)
	if err != nil {
		return errors.Wrap(err, "sessionstorage.AuthStore.User()")
	}
	if wrong, err := a.provePassword(ctx, user, password, client); wrong {
		return httpio.NewBadRequestMessageWithError(err, "Password incorrect")
	} else if err != nil {
		return err
	}
	links, err := a.storage.IdentitiesByUser(ctx, user.ID)
	if err != nil {
		return errors.Wrap(err, "sessionstorage.AuthStore.IdentitiesByUser()")
	}
	removed := accountRecord(auditlog.ActPasswordRemoved, a.acting(ctx), user.ID, user.Username)
	if err := a.storage.RemoveProvenUserPassword(ctx, user.ID, user.PasswordHash, a.linksThatSignIn(links), removed); err != nil {
		switch {
		case errors.Is(err, sessionstorage.ErrLastSignInMethod):
			return httpio.NewConflictMessageWithError(err, "Your password is your only way to sign in: sign in through your directory first, which links it to your account, then remove the password")
		case errors.Is(err, sessionstorage.ErrPasswordChanged):
			return httpio.NewConflictMessageWithError(err, "Your password has changed since you entered it, so it was not removed: try again with your current password")
		}

		return errors.Wrap(err, "sessionstorage.AuthStore.RemoveProvenUserPassword()")
	}
	a.endResetLinks(ctx, user.ID)
	a.clearAttempts(ctx, user.Username)

	return nil
}

// mfaResponse answers a sign-in step that may still wait for the application's MFA.
// RedirectURL is where a PendingHook sends the browser.
type mfaResponse struct {
	MFAIsRequired bool   `json:"mfaIsRequired"`
	RedirectURL   string `json:"redirectUrl,omitempty"`
}

// refusalResponse is a JSON sign-in handler's answer to a refused sign-in. RetryAfter
// is the wait in seconds of a too_many_attempts or too_many_emails refusal, and absent
// otherwise.
type refusalResponse struct {
	Message    string                       `json:"message"`
	Code       sessioninfo.LoginRefusalCode `json:"code"`
	RetryAfter int                          `json:"retryAfter,omitempty"`
}

// writeSignInError writes a JSON sign-in handler's error. A sessioninfo.LoginRefusal
// is answered with 401 (403 for a forbidden cause) and {"message", "code"}, so the
// page can map the code to its own text; a refusal that carries a wait
// (too_many_attempts, too_many_emails) is 429 with the wait in seconds as "retryAfter"
// and the Retry-After header. Any other error is the usual client message.
func writeSignInError(ctx context.Context, w http.ResponseWriter, err error) error {
	var refusal *sessioninfo.LoginRefusal
	if !errors.As(err, &refusal) {
		if werr := httpio.NewEncoder(w).ClientMessage(ctx, err); werr != nil {
			return errors.Wrap(werr, "httpio.Encoder.ClientMessage()")
		}

		return nil
	}

	status := http.StatusUnauthorized
	body := refusalResponse{Message: httpio.Message(err), Code: refusal.Code()}
	switch {
	case httpio.HasForbidden(err):
		status = http.StatusForbidden
	case httpio.HasTooManyRequests(err):
		status = http.StatusTooManyRequests
	}
	if wait, ok := sessioninfo.RetryAfterOf(err); ok {
		body.RetryAfter = retryAfterSeconds(wait)
		w.Header().Set("Retry-After", strconv.Itoa(body.RetryAfter))
	}
	if werr := httpio.NewEncoder(w).StatusCodeWithBody(status, body); werr != nil {
		return errors.Wrap(werr, "httpio.Encoder.StatusCodeWithBody()")
	}

	return err
}

// retryAfterSeconds renders a wait as the whole seconds Retry-After carries, rounded
// up, and at least one so a client never retries at once.
func retryAfterSeconds(wait time.Duration) int {
	return max(int(math.Ceil(wait.Seconds())), 1)
}

// keptIdentity returns the attempt's identity as the sign-in keeps it: without a word
// for the address the library does not keep (onlyGoogleVouches), and with the name a
// directory gave kept as a user's is, or not at all. A name a row would not keep is
// dropped here, before anything of the sign-in is written, the pending identity among
// it, so it never fails the sign-in it came with. The identity is the caller's, who may
// hand one to several sign-ins at once, so it is never written: an identity that
// changes is a copy.
func (a *Auth[S, U, Tx]) keptIdentity(at *signInAttempt) *sessioninfo.Identity {
	identity := a.onlyGoogleVouches(at.registration, at.identity)
	if kept := sessioninfo.KeptName(identity.Name); kept != identity.Name {
		named := *identity
		named.Name = kept
		identity = &named
	}

	return identity
}

// onlyGoogleVouches returns identity without the word of every method but Google's that
// the address is verified (Identity.EmailVerified). The people who run an identity
// provider can mark any address verified, so a provider's word confirms nothing: the
// address is written on no account by it and finds no account by it, and the person's
// first sign-in to an account with no confirmed address waits for the mailed code. It
// holds for every method whatever it fills in, the library's own and one an application
// registers. Google's method keeps its word, which it gives only for an address Google
// is the authority for: a Gmail address and a Workspace account's (keepsWord).
//
// Every sign-in passes it where the sign-in starts (signIn, by keptIdentity), and a
// pending sign-in where its row is read (pending). So the identity a callback verified
// and the one a row held are held to the same answer, and a pending sign-in stored with
// another provider's word, as a release that kept every provider's word stored one, is
// reported and finished without it. The identity is the caller's, so it is never
// written: one that loses the word is a copy.
func (a *Auth[S, U, Tx]) onlyGoogleVouches(registration string, identity *sessioninfo.Identity) *sessioninfo.Identity {
	if !identity.EmailVerified || a.keepsWord(registration, identity) {
		return identity
	}
	kept := *identity
	kept.EmailVerified = false

	return &kept
}

// keepsWord reports whether the library keeps the word identity carries that its
// address is verified, for a sign-in that came through the registration named
// registration. It keeps the word of Google's method: the registration's method
// carries the library's mark (signin.Method.AddressAuthority), which only
// session/google sets and no application's method can carry, and the identity says it
// came through Google. A method that takes Google's name is not Google's, and its word
// is not kept. A sign-in through no registration is the library's own, a password's or
// a session the application starts: its identity names its user, and its word is what
// the user's own row says of the address.
func (a *Auth[S, U, Tx]) keepsWord(registration string, identity *sessioninfo.Identity) bool {
	if registration == "" {
		return namesItsUser(identity)
	}
	m, ok := a.registered().external[registration]

	return ok && m.AddressAuthority.IsGoogle() && identity.Method == sessioninfo.MethodGoogle
}

// namesItsUser reports whether identity names its user instead of being resolved to
// one: a password identity, or the application's own (StartAuthenticatedSession).
func namesItsUser(identity *sessioninfo.Identity) bool {
	return identity.Method == sessioninfo.MethodPassword || identity.Method == sessioninfo.MethodApplication
}

// ownMethod refuses a sign-in whose identity is not under the method the sign-in came
// through. The identity's method becomes the sign-in's first auth event (identityEvent),
// which says how the person signed in, and the library's rules read some events as its
// own proof. So an identity never carries the name of a step the library runs itself
// (recordsTheLibrarysStep), whatever brought it, and an identity that came through a
// registration carries that registration's method and no other: a method that
// registers under one name verifies no identity under another. The refusal is the
// server's error, since it is the method's code that is wrong, and nothing is resolved,
// linked or held.
func (a *Auth[S, U, Tx]) ownMethod(at *signInAttempt) error {
	if recordsTheLibrarysStep(at.identity.Method) {
		return sessioninfo.NewLoginRefusal(sessioninfo.RefusedInternalError, httpio.NewInternalServerErrorMessagef(
			"the sign-in's identity is under the method %q, the name of a step the library runs and records itself: a sign-in method gives its identities the method's own name", at.identity.Method))
	}
	if m, ok := a.registered().external[at.registration]; ok && at.identity.Method != m.Name {
		return sessioninfo.NewLoginRefusal(sessioninfo.RefusedInternalError, httpio.NewInternalServerErrorMessagef(
			"the sign-in through the registration %q, a registration of the method %q, verified an identity under the method %q: a sign-in method gives its identities the name it is registered as",
			at.registration, m.Name, at.identity.Method))
	}

	return nil
}

// identityEvent returns the auth event of a sign-in with identity. Its time is the
// database's when the event is stored.
func identityEvent(identity *sessioninfo.Identity) sessioninfo.AuthEvent {
	return sessioninfo.AuthEvent{Method: identity.Method, Connection: identity.Connection, IDPAMR: slices.Clone(identity.IDPAMR)}
}

// identityEvents returns the auth events of a sign-in with identity: the sign-in's
// own, then the attestation the identity's connection makes, when it makes one, under
// the same connection and with the provider's evidence.
func identityEvents(identity *sessioninfo.Identity) []sessioninfo.AuthEvent {
	events := []sessioninfo.AuthEvent{identityEvent(identity)}
	if method := identity.Attestation.Method(); method != "" {
		events = append(events, sessioninfo.AuthEvent{Method: method, Connection: identity.Connection, IDPAMR: slices.Clone(identity.IDPAMR)})
	}

	return events
}

// validateEvents refuses an auth event an application may not report: one without a
// method, and one under a method that records a step the library runs itself
// (recordsTheLibrarysStep). An application reports its own step under a name of its
// own.
func validateEvents(events []sessioninfo.AuthEvent) error {
	for _, e := range events {
		if e.Method == "" {
			return httpio.NewBadRequestMessage(dbtype.AuthEventNeedsMethodMessage)
		}
		if recordsTheLibrarysStep(e.Method) {
			return httpio.NewBadRequestMessagef("an auth event under %q reports a step the library runs and records itself: "+
				"report the application's own step under a name of its own, and have the mailed code entered through Pending().VerifyCode() or AuthAPI.VerifyEmailCode()", e.Method)
		}
	}

	return nil
}

// recordsTheLibrarysStep reports whether an event under method records a step the
// library runs itself: the mailed code, a remembered browser standing in for it, the
// attestation of the sign-in's connection, or a tenant's word for its directory's
// second factor. The library's rules read those events as its own proof: the mailed
// code's event stands behind the link of a first sign-in made on a name alone, with the
// address or the invitation the code was mailed for; the code, the browser and the
// attestation each answer a sign-in policy's second factor; and a tenant's word stands
// in for the hold of the Auth's sign-in settings. Only the library records them.
func recordsTheLibrarysStep(method sessioninfo.AuthMethod) bool {
	return method == sessioninfo.MethodEmailCode || method == sessioninfo.MethodTrustedDevice || method.Attests() ||
		method == sessioninfo.MethodVouchedByTenant
}

// reportsNoSignIn refuses an auth event an application reports under the name of a
// sign-in method the library runs (namesASignIn). A session's first auth event says how the
// person signed in (sessioninfo.SessionData.EstablishedBy): a tenant's declaration, an
// invitation's acceptance and the status answer read it as a sign-in through that
// directory, which only a sign-in the library ran proves. An application reports its
// own step under a name of its own.
func (a *Auth[S, U, Tx]) reportsNoSignIn(events []sessioninfo.AuthEvent) error {
	for _, e := range events {
		if a.namesASignIn(e.Method) {
			return httpio.NewBadRequestMessagef("an auth event under %q reports a sign-in the library runs and records itself: "+
				"report the application's own step under a name of its own, and have the person sign in through the method to record its sign-in", e.Method)
		}
	}

	return nil
}

// namesASignIn reports whether method names a sign-in the library runs: a password, a
// directory's method the library ships (Microsoft Entra ID, Google, WorkOS, a generic
// OpenID Connect provider), registered on this Auth or not, and the method of every
// registration on this Auth, an application's own among them.
func (a *Auth[S, U, Tx]) namesASignIn(method sessioninfo.AuthMethod) bool {
	if method == sessioninfo.MethodPassword || method.ThroughDirectory() {
		return true
	}
	for _, m := range a.registered().external {
		if m.Name == method {
			return true
		}
	}

	return false
}

// shared returns the API methods every session type shares, over this session's fields.
func (a *Auth[S, U, Tx]) shared() sessioncore.API[S, U] {
	return sessioncore.API[S, U]{Base: a.baseSession, Store: a.storage, Users: a.storage, StoreName: "AuthStore"}
}
