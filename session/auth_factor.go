package session

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"maps"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/auditlog"
	"github.com/impulseframework/impulse/httpio"
	"github.com/impulseframework/impulse/logger"
	"github.com/impulseframework/impulse/session/cookie"
	"github.com/impulseframework/impulse/session/internal/sessioncore"
	"github.com/impulseframework/impulse/session/mail"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/sessionstorage"
	"github.com/impulseframework/impulse/tracer"
)

// The second factor the library runs. A sign-in the policy holds for MFA
// (signin.RequireMFA) waits as a pending identity, and so does one the policy allows,
// or any where the Auth has no policy, while the Auth's sign-in settings ask everyone
// for a second factor (AuthAPI.SetSecondFactorRequired), held for the library's email
// code. When the hold accepts that code (no factor named, or
// sessioninfo.MethodEmailCode among them), the pending handlers mail the user a
// one-time code and complete the sign-in when the person enters it, recording an
// email-code event. A sign-in whose connection attests to a second factor
// (sessioninfo.Attestation), or whose browser is a trusted device of the user, is never
// held: the attestation or the trusted-device event stands in for the step. A browser
// is remembered for the period the sign-in settings say (AuthAPI.SetRememberedBrowserDays),
// and stands in only while it is inside both the end date written when it was
// remembered and the period as it is now.
//
// The code goes to the address the account holds, which is its confirmed address from
// the first code on: nothing puts an address on an account that holds a confirmed one
// but its own reader, by a link mailed to it (Email()), so a code is never sent where an
// administrator, or anyone but the person, pointed it. An account that has confirmed no
// address yet confirms one at this step, and it is the one way such an account is mailed
// anything: the code goes to the address it was created with; where it has none, to the
// address Google vouched for in this same sign-in, which nobody types
// (codeDestination); and otherwise to the one the person gives here (EnrollEmail).
// Entering the code writes the address on the account, confirmed. A person who comes
// through a directory that does not vouch for their address is held for this step at
// their first sign-in whatever the policy asks (signinflow.addressHold). An
// invitation's link only opens the invitation, so its acceptance is held here wherever
// the sign-in does not itself prove the invited address, and the code goes to the
// invited address and to no other (codeDestination).
// Two such waits name no account, and nobody is made, linked or changed before the code
// is entered: an invitation accepted through an identity that asserts no address, or
// one its method did not verify, and a sign-up with a password through an invitation
// (invitationSignUp), whose account is made once the code is entered. The third names
// its account: a password account, or one the application signs in, that holds no
// address. The code of such a wait counts for that invitation's acceptance, and the
// codes sent for it are counted under the invitation and no address
// (invitationCodeLimitKey). An administrator's reset (AuthAPI.ResetFactors) forgets the person's trusted
// devices and tells the person; the email code has nothing for it to reset (the count
// of the wrong codes entered for an account is cleared by its row, as a name's lock
// is), and a lost mailbox is answered by an administrator asking for the address to be
// changed, which the new address confirms (AuthAPI.RequestAddressChange).
// See "The second factor" in the README.

// factorSettings are the settings of the library's second factor.
type factorSettings struct {
	// codeTimeout is how long a mailed code is accepted.
	codeTimeout time.Duration
	// trustedCookie names the cookie that carries the trusted device's token, and
	// trustedCookieNamed is whether the application named it
	// (WithTrustedDeviceCookieName); NewAuth names it after the session cookie
	// otherwise.
	trustedCookie      string
	trustedCookieNamed bool
}

// The defaults of the second factor.
const (
	defaultEmailCodeTimeout = 10 * time.Minute
	// emailCodeLength is the digits of a code: six, a million codes, guessed at most
	// emailCodeAttempts times before the code dies.
	emailCodeLength = 6
	// emailCodeAttempts is how many guesses the code sent is given: the wrong code that
	// takes the last one kills it, and a guess past them is not judged.
	emailCodeAttempts = 5
	// trustedTokenSize is the trusted device token's size in bytes.
	trustedTokenSize = 32
)

var defaultFactorSettings = factorSettings{codeTimeout: defaultEmailCodeTimeout}

// validate refuses settings the factor cannot run with.
func (f *factorSettings) validate() error {
	if f.codeTimeout <= 0 {
		return errors.New("WithEmailCodeTimeout: the timeout must be positive")
	}

	return nil
}

// WithEmailCodeTimeout sets how long a mailed sign-in code is accepted. (default: 10m)
func WithEmailCodeTimeout(d time.Duration) AuthOption {
	return authOption{apply: func(s *authSettings) { s.factors.codeTimeout = d }}
}

// WithTrustedDeviceCookieName sets the name of the cookie that carries a trusted
// device's token. (default: "auth-trusted", or "staff-trusted" for one whose
// WithCookieName is "staff")
func WithTrustedDeviceCookieName(name string) AuthOption {
	return authOption{apply: func(s *authSettings) {
		s.factors.trustedCookie = name
		s.factors.trustedCookieNamed = true
	}}
}

// offersEmailCode reports whether a RequireMFA answer naming factors takes the
// library's email code: no factor named, or the code among them.
func offersEmailCode(factors []sessioninfo.AuthMethod) bool {
	return len(factors) == 0 || slices.Contains(factors, sessioninfo.MethodEmailCode)
}

// emailCodeAnswer is the email code's state as the pending status reports it.
type emailCodeAnswer struct {
	// CodeEmail is the masked address the code goes to, "" when there is none: the
	// account holds no address, and the sign-in vouched for none that can take the
	// code (codeDestination).
	CodeEmail string `json:"codeEmail,omitempty"`
	// EnrollEmail says the code has nowhere to go: the page asks for an address and
	// posts it to EnrollEmail().
	EnrollEmail bool `json:"enrollEmail,omitempty"`
	// CodeSent says a code stands, and CodeExpiresAt when it stops being accepted.
	CodeSent      bool       `json:"codeSent"`
	CodeExpiresAt *time.Time `json:"codeExpiresAt,omitempty"`
	// RememberOffered says the page may offer to remember the browser: the sign-in
	// settings remember browsers (their days are not 0). The pending status says it
	// (emailCodeState); the answers of a code's sending leave it out.
	RememberOffered bool `json:"rememberOffered,omitempty"`
}

// emailCodeState is the email code's state for the pending MFA wait p.
func (a *Auth[S, U, Tx]) emailCodeState(ctx context.Context, p *pendingState) (*emailCodeAnswer, error) {
	code, err := a.storage.FactorCode(ctx, p.ID)
	if err != nil && !httpio.HasNotFound(err) {
		return nil, errors.Wrap(err, "sessionstorage.AuthStore.FactorCode()")
	}
	settings, err := a.storage.SignInSettings(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "sessionstorage.AuthStore.SignInSettings()")
	}
	answer := &emailCodeAnswer{RememberOffered: settings.RememberDays() != 0}
	// A code whose attempts are spent does not stand, though its row is live until the
	// guess that took the last one consumes it: no guess is judged against it any more
	// (verifyEmailCode), so the page asks for a new one, as it does where that guess's
	// request ended before it consumed the code. Neither does a code mailed to an
	// address the account no longer holds (codeStands): the page offers a new one at
	// the address the account holds now.
	if code != nil && code.Attempts < emailCodeAttempts {
		stands, err := a.standingCodeStands(ctx, p, code.Email)
		if err != nil {
			return nil, err
		}
		if stands {
			answer.CodeSent, answer.CodeExpiresAt, answer.CodeEmail = true, &code.ExpiresAt, maskAddress(code.Email)

			return answer, nil
		}
	}
	email, _, err := a.codeDestination(ctx, p)
	if err != nil {
		return nil, err
	}
	if email == "" {
		answer.EnrollEmail = true
	} else {
		answer.CodeEmail = maskAddress(email)
	}

	return answer, nil
}

// waitsUser is the user the pending MFA wait p names, as the store holds them now.
func (a *Auth[S, U, Tx]) waitsUser(ctx context.Context, p *pendingState) (*sessionstorage.SessionUser, error) {
	if !p.UserID.Valid {
		return nil, errors.New("a pending MFA wait names its user")
	}
	user, err := a.storage.User(ctx, p.UserID.UUID)
	if err != nil {
		return nil, errors.Wrap(err, "sessionstorage.AuthStore.User()")
	}

	return user, nil
}

// codeDestination is the address the pending MFA wait's code goes to, "" for none, and
// the invitation the code accepts, nil where the code is the account's own.
//
// An account that holds an address is sent its code there: its confirmed address, or,
// for an account that has confirmed none yet, the address it was created with, which
// this code confirms. The code is the account's own, counted with its sign-in codes.
//
// A code that goes to an invited address is the invitation's: the address of the
// invitation the browser carries, mailed there and nowhere else, with nobody typing an
// address for it. A wait that names no user is always such a wait: the acceptance of an
// invitation through a directory that asserts no address, or one it did not verify
// (signinflow's invitedCodeWait), or a sign-up with a password through one
// (invitationSignUp), both held before anybody is made or linked. A browser of such a
// wait that no longer carries a live invitation has nothing to wait for, and is
// answered as a wait that ran out is. An account that holds no address, in a browser
// that carries a live invitation, is sent the invitation's code too: the link alone
// does not accept, and the code is what shows the invited address to be the person's
// (signinflow's namedCodeWait).
//
// An account that holds no address, in a browser that carries no invitation, is sent
// its code at the address the wait's own sign-in vouched for (vouchedDestination): the
// address Google vouched for in that same sign-in, which the code confirms. Nobody
// types it, and the code is the account's own, counted with its sign-in codes. Where
// the sign-in vouched for none, or for one that cannot take the code, there is no
// destination: the person gives an address (enrollEmail).
func (a *Auth[S, U, Tx]) codeDestination(ctx context.Context, p *pendingState) (email string, inv *sessioninfo.Invitation, err error) {
	var user *sessionstorage.SessionUser
	if p.UserID.Valid {
		if user, err = a.waitsUser(ctx, p); err != nil {
			return "", nil, err
		}
		if user.Email != nil {
			return *user.Email, nil, nil
		}
	}
	inv, err = a.invitationOf(ctx)
	if err != nil {
		return "", nil, err
	}
	if inv != nil {
		return inv.Email, inv, nil
	}
	if user == nil {
		return "", nil, errPendingExpired()
	}
	if email, err = a.vouchedDestination(ctx, p, user); err != nil {
		return "", nil, err
	}

	return email, nil, nil
}

// vouchedDestination is where the code of the pending MFA wait p goes when its account,
// user, holds no address and the browser carries no invitation: the address the wait's
// own sign-in vouched for, "" for none. It is that address where all of this holds:
//
//   - The wait came through a registration, and its sign-in is already the account's
//     (signInIsTheUsers): its identity is linked to the account, as a directory's person
//     is from their first sign-in. A sign-in that waits to be linked on the account's
//     code is sent nothing here.
//   - The library keeps the method's word for an address a message can be sent to
//     (vouchedFor): Google's method alone, for a Gmail address and a Workspace
//     account's. A method that vouches for none leaves the address to the person, as
//     before.
//   - The address belongs to no other account (vouchedAddressTakesCode).
//
// The code mailed there is the account's own: it is counted with the account's sign-in
// codes (limitCode), the wrong codes entered for it are counted under the account
// (ownCode, vouchedCode), and none of the limits kept for an address somebody typed
// applies, since nobody typed it: what anybody types and enters for that address at a
// step of their own holds up nothing here. It is good while no other account holds the
// address (codeStands), and the address is written on the account, confirmed, in the
// transaction that starts the session the code completes. Where any of this fails, the
// person gives an address at the step, as a person whose method vouches for none does.
func (a *Auth[S, U, Tx]) vouchedDestination(ctx context.Context, p *pendingState, user *sessionstorage.SessionUser) (string, error) {
	if p.Registration == "" {
		return "", nil
	}
	vouched, ok := vouchedFor(&p.Identity)
	if !ok {
		return "", nil
	}
	theirs, err := a.signInIsTheUsers(ctx, p)
	if err != nil || !theirs {
		return "", err
	}
	takes, err := a.vouchedAddressTakesCode(ctx, user, vouched)
	if err != nil || !takes {
		return "", err
	}

	return vouched, nil
}

// vouchedAddressTakesCode reports whether vouched, the address a wait's sign-in vouched
// for, can take the code of the wait's account, user, which holds no address. It cannot
// where it belongs to another account, which holds it, confirmed or not, or whose
// username it is (belongsToAnother): the same address typed at the step is mailed no
// code (enrollEmail), and its mailbox is told that the address is another account's. So
// the step answers it as it does for a method that vouches for no address, and asks the
// person for one. An invitation that stands for the address takes nothing from it: the
// code is the account's own, and entering it puts the address on the account and
// accepts no invitation, which waits for its link, as every invitation to a person who
// has an account does.
func (a *Auth[S, U, Tx]) vouchedAddressTakesCode(ctx context.Context, user *sessionstorage.SessionUser, vouched string) (bool, error) {
	holder, err := a.storage.UserByEmail(ctx, vouched)
	if err != nil && !httpio.HasNotFound(err) {
		return false, errors.Wrap(err, "sessionstorage.AuthStore.UserByEmail()")
	}
	taken, err := a.belongsToAnother(ctx, user.ID, holder, vouched)
	if err != nil {
		return false, err
	}

	return !taken, nil
}

// vouchedFor is the address identity's method vouched for, bare, and whether there is
// one a message can be sent to: the identity carries the method's word for it
// (Identity.EmailVerified, as pending reads it through onlyGoogleVouches), and the value
// reads as an address. A vouched value that is no address counts as none, as it does
// for holdsAddress: the simulated build's Google directory vouches for a person under
// their login name.
func vouchedFor(identity *sessioninfo.Identity) (string, bool) {
	if !identity.EmailVerified {
		return "", false
	}
	bare, err := address(identity.Email)

	return bare, err == nil
}

// standingCodeStands reports whether a code mailed to email is still good for the
// pending MFA wait p. The code of a wait that names its user is held to the address
// the account holds now (codeStands). A wait that names none is an invitation's
// acceptance, held before anybody is made or linked (codeDestination): there is no
// account whose address its code could be held to. Its code was mailed to the invited
// address, and counts for that invitation's acceptance alone, which the sign-in that
// carries the code holds it to.
func (a *Auth[S, U, Tx]) standingCodeStands(ctx context.Context, p *pendingState, email string) (bool, error) {
	if !p.UserID.Valid {
		return true, nil
	}
	user, err := a.waitsUser(ctx, p)
	if err != nil {
		return false, err
	}

	return a.codeStands(ctx, p, user, email)
}

// codeStands reports whether a code mailed to email is still good for the pending MFA
// wait p, whose user the store holds as user now. A code is good only for the address
// the account holds when it is entered, confirmed or not: a code mailed to an address
// an administrator has since taken off the account, replaced or moved to another
// account is dead, as one that expired is, and the person asks for another, which goes
// to the address the account holds now.
//
// An account that holds no address takes one at this step from its own person
// (EnrollEmail): the person who proved the account's password, or whose identity is
// linked to the account (signInIsTheUsers). The code mailed to the address they gave
// is good while no other account holds that address. A sign-in that waits to be linked
// gives the account no address, so once its account holds none its code is dead. The
// step keeps no record of whose the address was when the code was mailed, and needs
// none: the store ends the live codes of the account's pending sign-ins as an address
// is taken off the account (SetUserEmail), in one transaction, so a code still live on
// an account that holds no address was mailed after the change, to an address the
// person gave. A change that commits while the code is being entered is not seen here,
// and need not be: the account is read before the code is consumed and again after it
// (completeWithEmailCode, codeHolder), a code whose account holds another address at
// the second read than at the first is dead, and the store writes the address, in the
// transaction that inserts the session, only while the account still holds what the
// second read held (sessionstorage.SignInRules.CodeAddress).
// The code that accepts an invitation for an account that holds no address
// (codeDestination) is held the same way: it was mailed to the invited address, and is
// good on the account's own person's sign-in while no other account holds that address.
// So is the code mailed to the address the sign-in vouched for (vouchedDestination),
// which nobody gave: it is good on that sign-in, which is already the account's, while
// no other account holds the address. An address no account holds that is another
// account's username belongs to that account (belongsToAnother), and its code is dead.
func (a *Auth[S, U, Tx]) codeStands(ctx context.Context, p *pendingState, user *sessionstorage.SessionUser, email string) (bool, error) {
	if user.Email != nil {
		return sameAddress(*user.Email, email), nil
	}
	theirs, err := a.signInIsTheUsers(ctx, p)
	if err != nil || !theirs {
		return false, err
	}
	holder, err := a.storage.UserByEmail(ctx, email)
	if err != nil && !httpio.HasNotFound(err) {
		return false, errors.Wrap(err, "sessionstorage.AuthStore.UserByEmail()")
	}
	taken, err := a.belongsToAnother(ctx, user.ID, holder, email)
	if err != nil {
		return false, err
	}

	return !taken, nil
}

// maskAddress renders an address for a screen that must not spell it out: the first
// character of the local part, then dots, then the domain (p•••@lakeside.edu).
func maskAddress(email string) string {
	local, domain, ok := strings.Cut(email, "@")
	if !ok || local == "" {
		return "•••"
	}

	return local[:1] + "•••@" + domain
}

// mfaWait returns the browser's pending identity when it waits for MFA and the policy
// accepts the email code; otherwise the refusal the handlers answer.
func (a *Auth[S, U, Tx]) mfaWait(ctx context.Context) (*pendingState, error) {
	p, err := a.pending(ctx)
	if err != nil {
		return nil, err
	}
	if p.Step != sessioninfo.PendingMFA {
		return nil, httpio.NewConflictMessage("the pending sign-in waits for a password confirmation, not a second factor")
	}
	if !offersEmailCode(p.Factors) {
		return nil, httpio.NewConflictMessagef("the sign-in policy accepts %v for the MFA step, not the email code", p.Factors)
	}

	return p, nil
}

// newEmailCode returns a fresh code of emailCodeLength digits.
func newEmailCode() (string, error) {
	limit := big.NewInt(1)
	for range emailCodeLength {
		limit.Mul(limit, big.NewInt(10))
	}
	n, err := rand.Int(rand.Reader, limit)
	if err != nil {
		return "", errors.Wrap(err, "rand.Int()")
	}
	code := n.String()
	for len(code) < emailCodeLength {
		code = "0" + code
	}

	return code, nil
}

// hashEmailCode is the hash the code row keeps: the code under the pending sign-in it
// belongs to, so a hash tells nothing about another pending sign-in's code.
func hashEmailCode(pendingID impulse.UUID, code string) []byte {
	sum := sha256.Sum256([]byte(pendingID.String() + ":" + code))

	return sum[:]
}

// sendEmailCode mails a fresh code for p to email and records it, replacing the code
// standing. message is the mail the code goes in, which says what the code does: the
// sign-in code's (codeMessage), or the invitation's own for a code that accepts one
// (invitationCodeMessage). limit takes the code's place under the count it is held to
// before anything is mailed: the sign-in codes' own for the address an account holds
// (limitCode), the invitation's for a code that accepts one (limitInvitationCode), and
// the address's other mail for an address somebody typed (limitMail). invitation is the
// invitation a code that accepts one is mailed for, null for every other code: the code
// records it (dbtype.FactorCode.InvitationID), and is held to it when it is entered
// (takeInvitationGuess).
func (a *Auth[S, U, Tx]) sendEmailCode(
	ctx context.Context, p *pendingState, email string, invitation impulse.NullUUID,
	message func(to, code string, lifetime time.Duration) mail.Message, limit func(ctx context.Context) error,
) (*emailCodeAnswer, error) {
	if err := limit(ctx); err != nil {
		return nil, err
	}
	code, err := newEmailCode()
	if err != nil {
		return nil, err
	}
	lifetime := a.settings.factors.codeTimeout
	row := &sessionstorage.FactorCode{
		PendingID: p.ID, Email: email, CodeHash: hashEmailCode(p.ID, code), ExpiresAt: time.Now().Add(lifetime), InvitationID: invitation,
	}
	if err := a.storage.InsertFactorCode(ctx, row); err != nil {
		return nil, errors.Wrap(err, "sessionstorage.AuthStore.InsertFactorCode()")
	}
	if err := a.send(ctx, message(email, code, lifetime)); err != nil {
		if cerr := a.storage.ConsumeFactorCode(ctx, row.ID); cerr != nil && !httpio.HasNotFound(cerr) {
			logger.FromCtx(ctx).Error(errors.Wrap(cerr, "sessionstorage.AuthStore.ConsumeFactorCode()"))
		}

		return nil, err
	}

	return &emailCodeAnswer{CodeEmail: maskAddress(email), CodeSent: true, CodeExpiresAt: &row.ExpiresAt}, nil
}

// errNoAddress is the answer of a code asked for a user who holds no address.
func errNoAddress() error {
	return httpio.NewConflictMessage("the user holds no email address: give one to send the code to")
}

// sendCodeToUser mails the pending wait's user the code at the address they hold, or,
// for a wait that accepts an invitation, at the invited address, or, where the account
// holds no address, at the one its sign-in vouched for (codeDestination). Nobody types
// that address. Only a person past the account's first step is sent the account's own
// code, which is held to the count of the address's sign-in codes (limitCode): so is
// the code mailed to the address the sign-in vouched for, which nobody typed. The
// holder of an invitation's link is sent the invitation's, which is held to that
// invitation's count (limitInvitationCode): a link can be forwarded, and what its
// holder asks for uses up nothing of the invited person's own sign-in codes. The
// invitation's code comes in a mail of its own (invitationCodeMessage), which says that
// it accepts an invitation and what to do if the person did not open it.
func (a *Auth[S, U, Tx]) sendCodeToUser(ctx context.Context, p *pendingState) (*emailCodeAnswer, error) {
	m := a.settings.mail
	email, inv, err := a.codeDestination(ctx, p)
	if err != nil {
		return nil, err
	}
	if email == "" {
		return nil, errNoAddress()
	}
	if inv != nil {
		return a.sendEmailCode(ctx, p, email, impulse.NullUUIDFromUUID(inv.ID), m.invitationCodeMessage, func(ctx context.Context) error {
			return a.limitInvitationCode(ctx, inv)
		})
	}

	return a.sendEmailCode(ctx, p, email, impulse.NullUUID{}, m.codeMessage, func(ctx context.Context) error {
		return a.limitCode(ctx, p.UserID.UUID, email)
	})
}

// enrollEmail mails the code to the address a user without one gives. An address that
// belongs to another account, which holds it or whose username it is
// (belongsToAnother), is told so by mail, and the screen is answered as sent. An
// address that an invitation which stands was mailed to is answered the same way: no
// code is made, the mailbox is sent a message that says to open the invitation's link
// (addressInvitedMessage), and the screen is answered as sent. While an invitation
// stands, no code is mailed for its address because somebody typed it: the account takes
// the address as that invitation is accepted, or by the code mailed to an address its
// own sign-in through Google vouched for (vouchedDestination). A code mailed to
// the address before the invitation was sent stays good until it expires. All three are
// mail somebody asked for by typing an address, and are held
// to that address's count of such mail (limitMail), never to the count of its own
// sign-in codes. A wait that accepts an invitation takes no address: its code goes to
// the invited one (codeDestination), whatever is typed. Nor does a wait whose code has
// a destination that nobody types: the address the account holds, or the one its
// sign-in vouched for (vouchedDestination), where the code goes whatever is typed. A
// sign-in that is not yet the account's gives none (identityIsTheUsers). An address
// for which twenty-five wrong codes were entered at this step takes no more
// (addressGuessLimit): it is refused with address_spent before anything is asked of it,
// and nothing is mailed or counted.
func (a *Auth[S, U, Tx]) enrollEmail(ctx context.Context, p *pendingState, email string) (*emailCodeAnswer, error) {
	m := a.settings.mail
	bare, err := address(email)
	if err != nil {
		return nil, err
	}
	destination, inv, err := a.codeDestination(ctx, p)
	if err != nil {
		return nil, err
	}
	if inv != nil {
		return nil, errInvitedCodeAddress()
	}
	if destination != "" {
		return nil, httpio.NewConflictMessage("the code goes to the address the account holds or the sign-in vouched for: no address is given for it")
	}
	if err := a.identityIsTheUsers(ctx, p); err != nil {
		return nil, err
	}
	if err := a.addressSpent(ctx, bare); err != nil {
		return nil, err
	}
	holder, err := a.storage.UserByEmail(ctx, bare)
	if err != nil && !httpio.HasNotFound(err) {
		return nil, errors.Wrap(err, "sessionstorage.AuthStore.UserByEmail()")
	}
	taken, err := a.belongsToAnother(ctx, p.UserID.UUID, holder, bare)
	if err != nil {
		return nil, err
	}
	if taken {
		if err := a.limitMail(ctx, bare); err != nil {
			return nil, err
		}
		if err := a.send(ctx, m.addressHeldMessage(bare)); err != nil {
			return nil, err
		}

		return &emailCodeAnswer{CodeEmail: maskAddress(bare), CodeSent: true}, nil
	}
	invited, err := a.invitationStandsFor(ctx, bare)
	if err != nil {
		return nil, err
	}
	if invited {
		if err := a.limitMail(ctx, bare); err != nil {
			return nil, err
		}
		if err := a.send(ctx, m.addressInvitedMessage(bare)); err != nil {
			return nil, err
		}

		return &emailCodeAnswer{CodeEmail: maskAddress(bare), CodeSent: true}, nil
	}

	return a.sendEmailCode(ctx, p, bare, impulse.NullUUID{}, m.codeMessage, func(ctx context.Context) error {
		return a.limitMail(ctx, bare)
	})
}

// errInvitedCodeAddress is the answer to an address given for a wait that accepts an
// invitation.
func errInvitedCodeAddress() error {
	return httpio.NewConflictMessage("the code that accepts an invitation goes to the invited address: no address is given for it")
}

// identityIsTheUsers refuses an address at the mailed code's step of a pending sign-in
// that is not yet its user's. The step takes an address from a person the sign-in
// already ties to the account: one who proved the account's password, and one whose
// identity is linked to the account, as a directory's person is from their first
// sign-in. A sign-in that waits to be linked on the code mailed to the account's
// address has nothing else that ties it to the account: where the account's address
// was taken away during the wait, an address the person gives would have them
// answer for a mailbox of their own choosing and be linked to the account on its code.
// So the step takes none, and the person signs in again once the account holds an
// address.
func (a *Auth[S, U, Tx]) identityIsTheUsers(ctx context.Context, p *pendingState) error {
	theirs, err := a.signInIsTheUsers(ctx, p)
	if err != nil {
		return err
	}
	if theirs {
		return nil
	}

	return httpio.NewConflictMessage("the account holds no email address, and this sign-in is not yet linked to the account: ask an administrator to give the account its address, then sign in again")
}

// signInIsTheUsers reports whether the pending sign-in p is already its user's: the
// person proved the account's password, the application started the sign-in for the
// user itself, or the sign-in's identity is linked to the user. A sign-in that waits to
// be linked is not.
func (a *Auth[S, U, Tx]) signInIsTheUsers(ctx context.Context, p *pendingState) (bool, error) {
	if namesItsUser(&p.Identity) {
		return true, nil
	}
	link, err := a.storage.Identity(ctx, p.Identity.Method, p.Identity.Connection, p.Identity.Subject)
	if err != nil && !httpio.HasNotFound(err) {
		return false, errors.Wrap(err, "sessionstorage.AuthStore.Identity()")
	}

	return link != nil && link.UserID == p.UserID.UUID, nil
}

// errInvalidCode and errCodeExpired are the refusals of a code that is not the one
// sent, and of a code entered once the one sent died.
func errInvalidCode() error {
	return sessioninfo.NewLoginRefusal(sessioninfo.RefusedInvalidCode, httpio.NewUnauthorizedMessage("the code is not the one sent"))
}

func errCodeExpired() error {
	return sessioninfo.NewLoginRefusal(sessioninfo.RefusedCodeExpired, httpio.NewUnauthorizedMessage("no sign-in code stands: ask for a new one"))
}

// verifyEmailCode checks code against the one standing for p and consumes it: a wrong
// code counts, and the code that took its last attempt is consumed. A code entered
// while none stands, because none was sent or the one sent expired or died, is
// refused as expired. It returns the code that was entered, which says where it went
// and what it was mailed for.
//
// A code mailed for an invitation takes its place in that invitation's count of codes
// entered before it is judged, and is judged only in a browser that carries that same
// invitation (takeInvitationGuess): twenty-five are judged for one invitation, and the
// wrong one that took the last place is answered, as every code after it is, with
// invitation_spent.
//
// A code mailed to an address the person typed at this step, the account holding none
// when it was read before the code (before, nil where the wait names no account), takes
// its place in that address's count of codes entered before it is judged
// (countAddressGuess), in whichever account's sign-in it is entered: twenty-five wrong
// codes are judged for one typed address, and the wrong one that took the last place is
// answered, as every code after it is, with address_spent. The right code is accepted
// whichever place it took.
//
// The code mailed to the address an account holds, the account's own, takes its place
// in the account's count of codes entered before it is judged (countCodeGuess), in
// every sign-in that waits on it: twenty-five wrong codes are judged between two proofs
// of the mailbox, and the wrong one that took the last place is answered, as every code
// after it is, with codes_spent. So does the code mailed, for an account that holds no
// address, to the address its sign-in vouched for (vouchedCode): nobody typed that
// address, and its code takes no place in the address's count.
//
// A guess takes its attempt before it is judged: the store counts it on the code's row
// in one statement and answers which attempt it was, and a guess past the limit is not
// compared with the code at all, nor does it touch the code. Guesses made at once are
// each counted, so no more than the limit are ever judged, however many arrive
// together; the right code spends an attempt like any other, on a code it then
// consumes, and of several right guesses within the limit one is accepted.
func (a *Auth[S, U, Tx]) verifyEmailCode(
	ctx context.Context, p *pendingState, before *sessionstorage.SessionUser, code string,
) (*sessionstorage.FactorCode, error) {
	standing, err := a.storage.FactorCode(ctx, p.ID)
	if err != nil {
		if !httpio.HasNotFound(err) {
			return nil, errors.Wrap(err, "sessionstorage.AuthStore.FactorCode()")
		}
		standing = nil
	}
	lastOfInvitation, err := a.takeInvitationGuess(ctx, p, standing)
	if err != nil {
		return nil, err
	}
	var lastOfAddress, lastOfAccount bool
	if typedAddressCode(p, before, standing) {
		if lastOfAddress, err = a.countAddressGuess(ctx, standing.Email); err != nil {
			return nil, err
		}
	}
	if ownCode(p, before, standing) {
		if lastOfAccount, err = a.countCodeGuess(ctx, before.ID); err != nil {
			return nil, err
		}
	}
	if err := a.judgeEmailCode(ctx, p, standing, code); err != nil {
		if refused := sessioninfo.LoginRefusalCodeOf(err); refused == sessioninfo.RefusedInvalidCode || refused == sessioninfo.RefusedCodeExpired {
			switch {
			case lastOfInvitation:
				return nil, errInvitationSpent()
			case lastOfAddress:
				return nil, errAddressSpent()
			case lastOfAccount:
				return nil, errCodesSpent()
			}
		}

		return nil, err
	}

	return standing, nil
}

// typedAddressCode reports whether code was mailed to an address a person typed at the
// step of the wait p: it names no invitation, the account of the wait, as it was read
// before the code was judged (before), holds no address, and the code is not the one
// mailed to the address the wait's own sign-in vouched for (vouchedCode), which nobody
// typed. A wait that names no account (before is nil) types none.
func typedAddressCode(p *pendingState, before *sessionstorage.SessionUser, code *sessionstorage.FactorCode) bool {
	return before != nil && before.Email == nil && code != nil && !code.InvitationID.Valid && !vouchedCode(p, before, code)
}

// ownCode reports whether code is the own code of the account of the wait p: it names
// no invitation, and the account, as it was read before the code was judged (before),
// holds an address, confirmed or not, or holds none and the code was mailed to the
// address the wait's own sign-in vouched for (vouchedCode). Its wrong guesses are
// counted under the account (countCodeGuess), whatever address the code was mailed to.
// A wait that names no account (before is nil) has none.
func ownCode(p *pendingState, before *sessionstorage.SessionUser, code *sessionstorage.FactorCode) bool {
	if before == nil || code == nil || code.InvitationID.Valid {
		return false
	}

	return before.Email != nil || vouchedCode(p, before, code)
}

// vouchedCode reports whether code is the one mailed, for an account that holds no
// address (before), to the address the sign-in of the wait p vouched for
// (vouchedDestination): it names no invitation, the wait came through a registration,
// and the code was mailed to the address the library keeps that sign-in's word for
// (vouchedFor). The code's row does not record that nobody typed its address, and need
// not. In a wait whose sign-in vouched for an address, the step takes a typed address
// only while the vouched one cannot take the code (vouchedAddressTakesCode), and the
// vouched address typed then is mailed no code (enrollEmail): its mailbox is told that
// the address is another account's. So a code that stands at the vouched address was
// mailed there as the vouched one. The one exception is a typed request during which
// the other account lets the address go between that request's two reads: its code is
// counted here as the vouched one, under the account of the person Google vouched the
// address for.
func vouchedCode(p *pendingState, before *sessionstorage.SessionUser, code *sessionstorage.FactorCode) bool {
	if before == nil || before.Email != nil || code == nil || code.InvitationID.Valid || p.Registration == "" {
		return false
	}
	vouched, ok := vouchedFor(&p.Identity)

	return ok && sameAddress(vouched, code.Email)
}

// judgeEmailCode compares code with standing, the code standing for p (nil for none),
// and consumes it, as verifyEmailCode describes.
func (a *Auth[S, U, Tx]) judgeEmailCode(ctx context.Context, p *pendingState, standing *sessionstorage.FactorCode, code string) error {
	if standing == nil {
		return errCodeExpired()
	}
	attempts, err := a.storage.RecordFactorCodeAttempt(ctx, standing.ID)
	if err != nil {
		if httpio.HasNotFound(err) {
			return errCodeExpired()
		}

		return errors.Wrap(err, "sessionstorage.AuthStore.RecordFactorCodeAttempt()")
	}
	if attempts > emailCodeAttempts {
		// Past the limit: the guess is not judged and touches nothing. The guess that
		// took the last attempt consumes the code, right or wrong, and a consume from
		// here would race the right code of a guess within the limit.
		return errCodeExpired()
	}
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	if subtle.ConstantTimeCompare(standing.CodeHash, hashEmailCode(p.ID, code)) != 1 {
		if attempts >= emailCodeAttempts {
			if err := a.storage.ConsumeFactorCode(ctx, standing.ID); err != nil && !httpio.HasNotFound(err) {
				return errors.Wrap(err, "sessionstorage.AuthStore.ConsumeFactorCode()")
			}

			return errCodeExpired()
		}

		return errInvalidCode()
	}
	if err := a.storage.ConsumeFactorCode(ctx, standing.ID); err != nil {
		if httpio.HasNotFound(err) {
			return errCodeExpired()
		}

		return errors.Wrap(err, "sessionstorage.AuthStore.ConsumeFactorCode()")
	}

	return nil
}

// completeWithEmailCode completes the pending MFA wait p once code proved the person
// reads email: the pending identity is consumed, and the session starts with an
// email-code event. The address of the account's own code is written on the user,
// confirmed, where the user had confirmed none, by the store in the transaction that
// inserts the session (signInAttempt.codeAddress): a sign-in refused or held again after
// the code writes no address. A code mailed to an address the account no longer holds
// completes nothing (codeHolder). A sign-up through an invitation is completed here: the
// sign-in carries the account, which the store makes with the invitation's acceptance
// (invitedSignUpAttempt). With remember, a session that starts makes the browser a
// trusted device of the user. The account of a wait that names its user is read before
// the code is consumed, so a change of its address that lands after the code is consumed
// is told from one made before the code was mailed (codeHolder).
//
// A code that accepts an invitation is held to the invitation it was mailed for
// (verifyEmailCode), and its address is written by that invitation's acceptance alone
// (attemptWithCode).
func (a *Auth[S, U, Tx]) completeWithEmailCode(ctx context.Context, w http.ResponseWriter, p *pendingState, code string, remember bool) (*signInOutcome, error) {
	var before *sessionstorage.SessionUser
	if p.UserID.Valid {
		user, err := a.waitsUser(ctx, p)
		if err != nil {
			return nil, err
		}
		before = user
	}
	entered, err := a.verifyEmailCode(ctx, p, before, code)
	if err != nil {
		return nil, err
	}
	email := entered.Email
	// The code reached the person: the counts it was sent under are reset, and so is the
	// count of the wrong codes entered for the address where they typed it.
	a.clearCodeLimit(ctx, email)
	a.clearMailLimit(ctx, email)
	a.clearInvitationCodeOf(ctx, email)
	if typedAddressCode(p, before, entered) {
		a.clearAddressGuesses(ctx, email)
	}

	at, err := a.attemptWithCode(ctx, p, before, entered)
	if err != nil {
		return nil, err
	}
	// The code was mailed to the address the account holds, and was right: the mailbox the
	// account's codes go to has shown its reader, and the account's count of wrong codes
	// starts again. So it does after the right code of the address the sign-in vouched
	// for, where the account holds none: it shows that mailbox's reader, as the account's
	// own code does. A right code that was mailed elsewhere, to an address the
	// account held before or one its person typed while it held none, is dead (codeHolder)
	// and starts nothing again.
	if ownCode(p, before, entered) {
		a.clearCodeGuesses(ctx, before.ID)
	}
	outcome, err := a.signIn(ctx, w, at)
	if err != nil {
		return nil, err
	}
	if outcome.pending == nil {
		if claim := at.codeAddress; claim != nil && claim.Written {
			logger.FromCtx(ctx).Infof("user %s verified the email address %s by the sign-in code", outcome.userID, claim.Email)
		}
		// The person proved who they are: the name's failed attempts are reset.
		if p.Username != "" {
			a.clearAttempts(ctx, p.Username)
		}
		if remember {
			a.rememberDevice(ctx, w, outcome.userID)
		}
	}

	return outcome, nil
}

// clearInvitationCodeOf resets the count of the codes sent to accept the invitation
// the browser carries, once a code mailed to its address, email, was entered. It is
// bookkeeping after the proof: a failure is logged, and the sign-in goes on.
func (a *Auth[S, U, Tx]) clearInvitationCodeOf(ctx context.Context, email string) {
	inv, err := a.invitationOf(ctx)
	if err != nil {
		logger.FromCtx(ctx).Error(err)

		return
	}
	if inv != nil && sameAddress(strings.TrimSpace(email), strings.TrimSpace(inv.Email)) {
		a.clearInvitationCodeLimit(ctx, inv)
	}
}

// attemptWithCode is the sign-in that completes the pending MFA wait p once its code,
// entered, was found right: the wait is consumed, so it completes once, and the sign-in
// carries the invitation the code was mailed for, if any. A wait that names its user
// holds the code to the address the account holds now (codeHolder), whether it is the
// account's own or was mailed for an invitation. The account's own code writes nothing
// here: the sign-in carries the address it confirms (codeAddressOf), which the store
// writes on the account in the transaction that inserts the session, or with the
// acceptance of an invitation that rests on that code, and only then. A code mailed for
// an invitation carries no address, whether the wait names an account or none: the
// sign-in that carries it is that invitation's acceptance, which makes or finds the
// account and writes the invited address in its own transaction, and the code counts
// for that acceptance alone. An invitation that turns out used or withdrawn so leaves
// nothing written. The account of a sign-up through an invitation is carried by its
// sign-in and made with the invitation's acceptance (invitedSignUpAttempt). before is
// the account of a wait that names its user as it was read before the code was
// consumed (codeHolder).
func (a *Auth[S, U, Tx]) attemptWithCode(
	ctx context.Context, p *pendingState, before *sessionstorage.SessionUser, entered *sessionstorage.FactorCode,
) (at *signInAttempt, err error) {
	if signsUpInvited(p) {
		return a.invitedSignUpAttempt(ctx, p, entered.Email)
	}
	var claim *sessionstorage.CodeAddress
	if p.UserID.Valid {
		holder, err := a.codeHolder(ctx, p, before, entered.Email)
		if err != nil {
			return nil, err
		}
		if !entered.InvitationID.Valid {
			claim = codeAddressOf(holder, entered.Email)
		}
	}
	if err := a.consumePending(ctx, p); err != nil {
		return nil, err
	}
	at, err = a.pendingAttempt(p, sessioninfo.ReasonStepUp, sessioninfo.AuthEvent{Method: sessioninfo.MethodEmailCode})
	if err != nil {
		return nil, err
	}
	at.codeInvitation = entered.InvitationID
	at.codeAddress = claim

	return at, nil
}

// codeAddressOf is the address the account's own code, mailed to email, confirms on
// user, the account as the code was checked against it (codeHolder): held is the
// address the account holds, byte for byte, nil for none, and the address written is
// the account's own spelling of it where it holds one, else email, the address the
// person gave. The code proves the mailbox under either spelling of its ASCII letters,
// and the spelling on the account is the last one an administrator or the person gave
// it. An account that holds a confirmed address carries the claim too, and is written
// nothing: a code proves the person, and a confirmed address is replaced only by the
// link that confirms a new one.
func codeAddressOf(user *sessionstorage.SessionUser, email string) *sessionstorage.CodeAddress {
	written := email
	if user.Email != nil {
		written = *user.Email
	}

	return &sessionstorage.CodeAddress{Held: user.Email, Email: written}
}

// codeHolder holds the code the person entered for the pending MFA wait p, mailed to
// email, to the address the account holds now (codeStands), and returns the account as
// the store holds it. before is the account as it was read before the code was
// consumed: a code whose account holds another address by now, or none where it held
// one, is dead. A code that no longer stands is dead, as one that expired is: it is
// refused with code_expired, the wait is not consumed and nothing is written. It holds
// every code of a wait that names its user: the account's own, and one mailed for an
// invitation.
func (a *Auth[S, U, Tx]) codeHolder(ctx context.Context, p *pendingState, before *sessionstorage.SessionUser, email string) (*sessionstorage.SessionUser, error) {
	user, err := a.waitsUser(ctx, p)
	if err != nil {
		return nil, err
	}
	if !sameHeldAddress(before.Email, user.Email) {
		logger.FromCtx(ctx).Infof("the address of user %s changed while the sign-in code mailed to %s was being entered: the code is dead, and nothing is written", user.ID, email)

		return nil, errCodeExpired()
	}
	stands, err := a.codeStands(ctx, p, user, email)
	if err != nil {
		return nil, err
	}
	if !stands {
		logger.FromCtx(ctx).Infof("the sign-in code user %s entered was mailed to %s, an address the account no longer holds: the code is dead, and nothing is written", user.ID, email)

		return nil, errCodeExpired()
	}

	return user, nil
}

// sameHeldAddress reports whether two reads of an account hold the same address, byte
// for byte, or both none: the comparison the write that follows is conditional on.
func sameHeldAddress(first, second *string) bool {
	if first == nil || second == nil {
		return first == nil && second == nil
	}

	return *first == *second
}

// The trusted device cookie's value: one entry per user the browser was remembered
// for, under trustedDevicesKey, keyed by the user's id (inside the encrypted value, so
// nothing about who used the browser is readable from it), each holding the token and
// when it was written. Two people who share a browser, or one person with two accounts,
// are each remembered: a sign-in reads the signing-in user's entry alone and a held
// sign-in drops that user's entry alone, so one person's remembering never forgets
// another's. The browser holds at most trustedDevicesPerBrowser entries; remembering
// one more drops the oldest.
const (
	trustedDevicesKey        cookie.Key = "devices"
	trustedDevicesPerBrowser int        = 5
)

// trustedEntry is one user's token in the trusted device cookie: the token, and when
// the entry was written, which decides the oldest at the cap.
type trustedEntry struct {
	Token string `json:"token"`
	At    int64  `json:"at"`
}

// trustedDevices is what the browser's trusted device cookie carries, as StartSession
// read it: the entries by user id.
type trustedDevices struct {
	entries map[string]trustedEntry
}

// trustedCtxKey is the context key for the browser's trusted devices, set by
// StartSession.
type trustedCtxKey struct{}

// withTrustedDeviceCookie returns ctx with the browser's trusted devices, if it carries
// a trusted device cookie naming any.
func (a *Auth[S, U, Tx]) withTrustedDeviceCookie(ctx context.Context, r *http.Request) context.Context {
	cval, found, err := a.trustedCookies.Cookie().Read(r, a.settings.factors.trustedCookie)
	if err != nil || !found {
		return ctx
	}
	devices := &trustedDevices{entries: map[string]trustedEntry{}}
	if err := cval.Get(trustedDevicesKey, &devices.entries); err != nil {
		devices.entries = map[string]trustedEntry{}
	}
	if len(devices.entries) == 0 {
		return ctx
	}

	return context.WithValue(ctx, trustedCtxKey{}, devices)
}

// trustedDevicesOf returns the browser's trusted devices from ctx.
func trustedDevicesOf(ctx context.Context) (*trustedDevices, bool) {
	d, ok := ctx.Value(trustedCtxKey{}).(*trustedDevices)

	return d, ok
}

// trustedTokenHash is the hash of a token as the cookie carries it, nil when it is not
// a device token.
func trustedTokenHash(token string) []byte {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != trustedTokenSize {
		return nil
	}

	return hashPendingToken(raw)
}

// trustedHashFor returns the hash of the token the browser carries for userID: the
// user's entry, whose row trustedDeviceOf checks is that user's.
func trustedHashFor(ctx context.Context, userID impulse.UUID) ([]byte, bool) {
	d, ok := trustedDevicesOf(ctx)
	if !ok {
		return nil, false
	}
	if e, ok := d.entries[userID.String()]; ok {
		if h := trustedTokenHash(e.Token); h != nil {
			return h, true
		}
	}

	return nil, false
}

// trustedDeviceOf is the sign-in flow's trusted device check: whether the browser
// carries, for userID, the token of a live trusted device of theirs. An entry naming a
// dead device, or another user's, is no device.
func (a *Auth[S, U, Tx]) trustedDeviceOf(ctx context.Context, userID impulse.UUID) (bool, error) {
	hash, ok := trustedHashFor(ctx, userID)
	if !ok {
		return false, nil
	}
	device, err := a.storage.TrustedDevice(ctx, hash)
	if err != nil {
		if httpio.HasNotFound(err) {
			return false, nil
		}

		return false, errors.Wrap(err, "sessionstorage.AuthStore.TrustedDevice()")
	}

	return device.UserID == userID, nil
}

// touchTrustedDevice moves the last use of the trusted device the browser carries for
// userID once it stood in for the factor (events carry a trusted-device event). It is
// bookkeeping: a failure is logged.
func (a *Auth[S, U, Tx]) touchTrustedDevice(ctx context.Context, userID impulse.UUID, events []sessioninfo.AuthEvent) {
	hash, ok := trustedHashFor(ctx, userID)
	if !ok || !slices.ContainsFunc(events, func(e sessioninfo.AuthEvent) bool { return e.Method == sessioninfo.MethodTrustedDevice }) {
		return
	}
	device, err := a.storage.TrustedDevice(ctx, hash)
	if err != nil {
		logger.FromCtx(ctx).Error(errors.Wrap(err, "sessionstorage.AuthStore.TrustedDevice()"))

		return
	}
	if err := a.storage.TouchTrustedDevice(ctx, device.ID); err != nil {
		logger.FromCtx(ctx).Error(errors.Wrap(err, "sessionstorage.AuthStore.TouchTrustedDevice()"))
	}
}

// rememberDevice makes the browser a trusted device of userID for the period the
// sign-in settings say now: a row with the token's hash, and the user's entry in the
// cookie, beside the other users' entries the browser carries (the oldest dropped at
// the cap). Where browsers are not remembered (0 days) it writes no row and no cookie.
// A failure is logged; the session stands and the next sign-in asks for the factor
// again.
func (a *Auth[S, U, Tx]) rememberDevice(ctx context.Context, w http.ResponseWriter, userID impulse.UUID) {
	settings, err := a.storage.SignInSettings(ctx)
	if err != nil {
		logger.FromCtx(ctx).Error(errors.Wrap(err, "sessionstorage.AuthStore.SignInSettings()"))

		return
	}
	if settings.RememberDays() == 0 {
		return
	}
	period := settings.RememberPeriod()
	raw := make([]byte, trustedTokenSize)
	if _, err := rand.Read(raw); err != nil {
		logger.FromCtx(ctx).Error(errors.Wrap(err, "rand.Read()"))

		return
	}
	device := &sessionstorage.TrustedDevice{UserID: userID, TokenHash: hashPendingToken(raw), ExpiresAt: time.Now().Add(period)}
	if err := a.storage.InsertTrustedDevice(ctx, device); err != nil {
		logger.FromCtx(ctx).Error(errors.Wrap(err, "sessionstorage.AuthStore.InsertTrustedDevice()"))

		return
	}
	var carried map[string]trustedEntry
	if d, ok := trustedDevicesOf(ctx); ok {
		carried = d.entries
	}
	a.writeTrustedCookie(ctx, w, trustedEntriesWith(carried, userID, trustedEntry{Token: base64.RawURLEncoding.EncodeToString(raw), At: time.Now().Unix()}), period)
}

// trustedEntriesWith returns the entries a browser carries with userID's entry set to
// entry, the oldest other entries dropped so that at most trustedDevicesPerBrowser
// remain. The browser's own map is left as it was.
func trustedEntriesWith(carried map[string]trustedEntry, userID impulse.UUID, entry trustedEntry) map[string]trustedEntry {
	entries := make(map[string]trustedEntry, len(carried)+1)
	maps.Copy(entries, carried)
	id := userID.String()
	entries[id] = entry
	for len(entries) > trustedDevicesPerBrowser {
		oldest := ""
		for other, e := range entries {
			if other != id && (oldest == "" || e.At < entries[oldest].At) {
				oldest = other
			}
		}
		delete(entries, oldest)
	}

	return entries
}

// writeTrustedCookie writes the trusted device cookie holding entries, for period: the
// period the sign-in settings say at the write. Lax, so the cookie reaches the callback
// an external sign-in's provider redirects the browser to, where the sign-in is decided.
func (a *Auth[S, U, Tx]) writeTrustedCookie(ctx context.Context, w http.ResponseWriter, entries map[string]trustedEntry, period time.Duration) {
	cval := cookie.NewValues()
	if err := cval.Set(trustedDevicesKey, entries); err != nil {
		logger.FromCtx(ctx).Error(errors.Wrap(err, "cookie.Values.Set()"))

		return
	}
	a.trustedCookies.Cookie().WritePersistentCookie(w, a.settings.factors.trustedCookie, a.trustedCookies.Domain, true, http.SameSiteLaxMode, period, cval)
}

// dropTrustedEntry takes userID's entry out of the trusted device cookie the browser
// carries, leaving the other users' entries as they are: the cookie is rewritten
// without it, for the period the sign-in settings say now, or deleted when nothing is
// left or browsers are not remembered (0 days). A browser carrying no entry for the
// user is left alone. A failure to read the settings is logged, and the cookie is left
// as it is: the rows decide whether an entry stands in.
func (a *Auth[S, U, Tx]) dropTrustedEntry(ctx context.Context, w http.ResponseWriter, userID impulse.NullUUID) {
	d, ok := trustedDevicesOf(ctx)
	if !ok {
		return
	}
	entries := maps.Clone(d.entries)
	if userID.Valid {
		delete(entries, userID.String())
	}
	if len(entries) == len(d.entries) {
		return
	}
	if len(entries) == 0 {
		a.trustedCookies.Cookie().Delete(w, a.settings.factors.trustedCookie, a.trustedCookies.Domain)

		return
	}
	settings, err := a.storage.SignInSettings(ctx)
	if err != nil {
		logger.FromCtx(ctx).Error(errors.Wrap(err, "sessionstorage.AuthStore.SignInSettings()"))

		return
	}
	if settings.RememberDays() == 0 {
		a.trustedCookies.Cookie().Delete(w, a.settings.factors.trustedCookie, a.trustedCookies.Domain)

		return
	}
	a.writeTrustedCookie(ctx, w, entries, settings.RememberPeriod())
}

// pendingSendCode is Pending().SendCode().
func (a *Auth[S, U, Tx]) pendingSendCode() http.HandlerFunc {
	return a.baseSession.Handle(func(w http.ResponseWriter, r *http.Request) error {
		ctx, span := tracer.Start(r.Context())
		defer span.End()

		p, err := a.mfaWait(ctx)
		if err != nil {
			return writeSignInError(ctx, w, err)
		}
		answer, err := a.sendCodeToUser(ctx, p)
		if err != nil {
			return writeSignInError(ctx, w, err)
		}

		return httpio.NewEncoder(w).Ok(answer)
	})
}

// pendingEnrollEmail is Pending().EnrollEmail().
func (a *Auth[S, U, Tx]) pendingEnrollEmail() http.HandlerFunc {
	return a.baseSession.Handle(func(w http.ResponseWriter, r *http.Request) error {
		ctx, span := tracer.Start(r.Context())
		defer span.End()

		p, err := a.mfaWait(ctx)
		if err != nil {
			return writeSignInError(ctx, w, err)
		}
		req, err := emailDecoder.Decode(r)
		if err != nil {
			return httpio.NewEncoder(w).ClientMessage(ctx, err)
		}
		answer, err := a.enrollEmail(ctx, p, req.Email)
		if err != nil {
			return writeSignInError(ctx, w, err)
		}

		return httpio.NewEncoder(w).Ok(answer)
	})
}

// pendingVerifyCode is Pending().VerifyCode().
func (a *Auth[S, U, Tx]) pendingVerifyCode() http.HandlerFunc {
	type request struct {
		Code           string `json:"code"`
		RememberDevice bool   `json:"rememberDevice"`
	}
	decoder := sessioncore.NewDecoder[request]()

	return a.baseSession.Handle(func(w http.ResponseWriter, r *http.Request) error {
		ctx, span := tracer.Start(r.Context())
		defer span.End()

		p, err := a.mfaWait(ctx)
		if err != nil {
			return writeSignInError(ctx, w, err)
		}
		req, err := decoder.Decode(r)
		if err != nil {
			return httpio.NewEncoder(w).ClientMessage(ctx, err)
		}
		outcome, err := a.completeWithEmailCode(ctx, w, p, req.Code, req.RememberDevice)
		if err != nil {
			return writeSignInError(ctx, w, err)
		}

		return a.answerSignIn(ctx, w, r, outcome)
	})
}

// SendEmailCode mails the pending identity's user a one-time code for the second
// factor, to the address the user holds, or, where the user holds none, to the address
// Google vouched for in that same sign-in, replacing a code standing, and returns the
// masked address and when the code stops being accepted. The pending identity must wait
// for MFA and the policy accept the email code (Conflict otherwise), and the code must
// have somewhere to go (Conflict: EnrollEmail takes an address). An account for which twenty-five
// wrong codes were entered is refused with a *sessioninfo.LoginRefusal carrying
// RefusedCodesSpent, and nothing is mailed. It reads the pending identity StartSession
// found.
func (p *AuthAPI[S, U, Tx]) SendEmailCode(ctx context.Context) (codeEmail string, expiresAt time.Time, err error) {
	ctx, span := tracer.Start(ctx)
	defer span.End()

	pending, err := p.auth.mfaWait(ctx)
	if err != nil {
		return "", time.Time{}, err
	}
	answer, err := p.auth.sendCodeToUser(ctx, pending)
	if err != nil {
		return "", time.Time{}, err
	}

	return answer.CodeEmail, *answer.CodeExpiresAt, nil
}

// EnrollEmail mails the code to email for a pending identity whose user holds no
// address; the address is written on the user, verified, as the session the code
// completes starts. A user who holds an address is refused (Conflict), and so is a
// sign-in through Google whose code goes to the address Google vouched for
// (SendEmailCode). An address
// that belongs to another account is told so by mail, and the call returns as if sent. An
// address that an invitation which stands was mailed to is mailed no code either: its
// mailbox is sent a message that says to open the invitation's link, and the call
// returns as if sent. An address for which twenty-five wrong codes were entered at
// this step is refused with a *sessioninfo.LoginRefusal carrying RefusedAddressSpent,
// and nothing is mailed. See SendEmailCode.
func (p *AuthAPI[S, U, Tx]) EnrollEmail(ctx context.Context, email string) error {
	ctx, span := tracer.Start(ctx)
	defer span.End()

	pending, err := p.auth.mfaWait(ctx)
	if err != nil {
		return err
	}
	if _, err := p.auth.enrollEmail(ctx, pending, email); err != nil {
		return err
	}

	return nil
}

// VerifyEmailCode completes the pending identity when code is the one sent, recording
// the email-code event itself (CompletePending takes no such event from an
// application), and returns the session's id; with rememberDevice the browser is
// remembered as a trusted device of the user, unless the sign-in settings say browsers
// are not remembered. A refusal is a *sessioninfo.LoginRefusal.
// A wrong code carries RefusedInvalidCode and leaves the code standing with one fewer
// attempt. A code that expired, was used, took its last attempt or was mailed to an
// address the account no longer holds, or one entered before any was sent, carries
// RefusedCodeExpired. A code mailed for an invitation carries RefusedInvitationSpent
// once twenty-five codes were entered for that invitation, RefusedInvitationNotOpen in
// a browser that carries no invitation or another one, and RefusedInvitationExpired
// where the invitation was used, withdrawn or ran out. A code mailed to an address
// typed at this step carries RefusedAddressSpent once twenty-five wrong codes were
// entered for that address, and is then compared with nothing. The account's own code
// carries RefusedCodesSpent once twenty-five wrong codes were entered for the account,
// and is then compared with nothing. If the sign-in must wait again, the error is a
// *signin.PendingSignInError.
func (p *AuthAPI[S, U, Tx]) VerifyEmailCode(ctx context.Context, w http.ResponseWriter, code string, rememberDevice bool) (impulse.UUID, error) {
	ctx, span := tracer.Start(ctx)
	defer span.End()

	pending, err := p.auth.mfaWait(ctx)
	if err != nil {
		return impulse.NilUUID, err
	}
	outcome, err := p.auth.completeWithEmailCode(ctx, w, pending, code, rememberDevice)
	if err != nil {
		return impulse.NilUUID, err
	}
	if outcome.pending != nil {
		return impulse.NilUUID, stillPending(outcome.pending)
	}

	return outcome.sessionID, nil
}

// ResetFactors is an administrator's reset of a user's second factor: every browser the
// person asked to be remembered is forgotten, so their next sign-in from any of them
// asks for the factor, and the person is told by mail (NoticeFactorReset). The email
// code itself has nothing to reset here: the wrong codes counted against an account
// (codeGuessLimit) are forgiven by the right code, by a password chosen at a reset
// link, or by an administrator who clears the count's row, and a person who lost their
// mailbox is given a new address by an administrator's request, which the new address
// confirms (RequestAddressChange). Live sessions are not touched; DestroyUserSessions
// ends them.
func (p *AuthAPI[S, U, Tx]) ResetFactors(ctx context.Context, userID impulse.UUID) error {
	ctx, span := tracer.Start(ctx)
	defer span.End()

	forgotten, err := p.auth.accountRecordOf(ctx, auditlog.ActBrowsersForgotten, p.auth.acting(ctx), userID)
	if err != nil {
		return err
	}
	if err := p.auth.storage.RevokeTrustedDevices(ctx, userID, forgotten); err != nil {
		return errors.Wrap(err, "sessionstorage.AuthStore.RevokeTrustedDevices()")
	}
	if err := p.NoticeFactorReset(ctx, userID); err != nil {
		logger.FromCtx(ctx).Error(errors.Wrap(err, "the notice that a person's second factor was reset was not sent"))
	}

	return nil
}

// NoticeFactorReset tells userID by mail that an administrator reset their second
// factor, at the address the account holds confirmed. A caller that resets the factor
// in a transaction of its own (the generated user management) calls it once that has
// committed; ResetFactors sends it itself. An account with no confirmed address is told
// nothing: a notice goes to a confirmed address alone. The notice is sent on an
// administrator's reset and on nothing else: a person who forgets a browser themselves
// is not written to.
func (p *AuthAPI[S, U, Tx]) NoticeFactorReset(ctx context.Context, userID impulse.UUID) error {
	ctx, span := tracer.Start(ctx)
	defer span.End()

	m := p.auth.settings.mail
	user, err := p.auth.storage.User(ctx, userID)
	if err != nil {
		return errors.Wrap(err, "sessionstorage.AuthStore.User()")
	}
	if !user.EmailVerified() {
		return nil
	}

	return p.auth.send(ctx, m.factorResetMessage(*user.Email))
}

// ForgetBrowser is the handler a signed-in person's account page calls to forget this
// browser as a trusted device of theirs (AuthAPI.ForgetTrustedDevice): their next sign-in
// from it asks for the second factor again, and the other people the browser was
// remembered for keep theirs. It validates the session itself, as the password change
// does, so it is routed beside it, outside ValidateSession; an impersonated session is
// refused. A browser that is not remembered for the person answers 200 too: there is
// nothing to forget. The session read says whether there is (browserRemembered).
func (a *Auth[S, U, Tx]) ForgetBrowser() http.HandlerFunc {
	return a.serving(a.baseSession.Handle(func(w http.ResponseWriter, r *http.Request) error {
		ctx, span := tracer.Start(r.Context())
		defer span.End()

		if _, validated := ctx.Value(sessioninfo.CtxUserInfo).(*sessioninfo.UserInfo); !validated {
			var err error
			if ctx, err = a.validate(ctx); err != nil {
				return httpio.NewEncoder(w).ClientMessage(ctx, err)
			}
		}
		if err := sessioncore.RefuseImpersonated(ctx, a.baseSession, "ForgetBrowser", true); err != nil {
			return httpio.NewEncoder(w).ClientMessage(ctx, err)
		}
		if err := a.API().ForgetTrustedDevice(ctx, w); err != nil {
			return httpio.NewEncoder(w).ClientMessage(ctx, err)
		}

		return httpio.NewEncoder(w).Ok(nil)
	}))
}

// browserRemembered reports whether the browser of the request carries a remembered
// entry for the user: what the session read tells the account page. It reads the
// cookie StartSession read, not the device's row, so an entry whose device has since
// lapsed still answers true; forgetting it is then harmless.
func browserRemembered(ctx context.Context, userID impulse.UUID) bool {
	_, ok := trustedHashFor(ctx, userID)

	return ok
}

// ForgetTrustedDevice forgets the browser of the current request as a trusted device of
// the session's user: their device is revoked and their entry taken out of the cookie,
// so their next sign-in from it asks for the factor; the other people the browser was
// remembered for keep theirs. It reads the session StartSession validated, and a
// browser that is no trusted device of the user is left as it is.
func (p *AuthAPI[S, U, Tx]) ForgetTrustedDevice(ctx context.Context, w http.ResponseWriter) error {
	ctx, span := tracer.Start(ctx)
	defer span.End()

	user, ok := ctx.Value(sessioninfo.CtxUserInfo).(*sessioninfo.UserInfo)
	if !ok || user == nil {
		return errors.New("ForgetTrustedDevice: the context carries no session user")
	}
	hash, ok := trustedHashFor(ctx, user.ID)
	if !ok {
		return nil
	}
	if err := p.auth.storage.RevokeTrustedDevice(ctx, hash); err != nil && !httpio.HasNotFound(err) {
		return errors.Wrap(err, "sessionstorage.AuthStore.RevokeTrustedDevice()")
	}
	p.auth.dropTrustedEntry(ctx, w, impulse.NullUUID{UUID: user.ID, Valid: true})

	return nil
}
