package signin

import (
	"context"
	"fmt"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/securehash"
	"github.com/impulseframework/impulse/session/sessioninfo"
)

// AccountRule is an application's own rule for an external identity's first sign-in:
// an identity that is not linked to any user yet is given to it, and it answers who
// the person is with Reject, Link, Provision or Confirm, or leaves the decision to the
// library's standard rule with Standard, after checks of its own. It is optional:
// every external method takes one at its registration, typed to the method's identity
// (azure.AccountRule, google.AccountRule), and hands the core this form over the
// sign-in request. It runs in the first of a sign-in's two transactions, which commits
// unless an error is returned, so a rejection keeps the rule's own writes; see
// "Storage and schema" in the README. Tx is the storage's transaction type: pgx.Tx on
// PostgreSQL, *spanner.ReadWriteTransaction on Spanner. Spanner may retry the
// transaction, so the rule must not have side effects outside it. A linked identity
// never reaches it.
//
// The standard rule is the library's, applied inside the same transaction when the
// registration has no AccountRule or its AccountRule answers Standard. It refuses a
// guest of the directory (guest_account) and, when the method synchronizes roles, a
// token asserting no application role (no_roles), both before any row is written; the
// identity's sign-in name (Identity.SignInName: the user principal name on Entra, the
// verified email on Google) is the username, and an identity without one is refused
// (no_email). A pre-created user under that name, matched as a username is (one with an
// @ in it by the case of its ASCII letters alone), or one who holds the identity's
// address verified when the method verified it (Identity.EmailVerified), is linked:
// after a password confirmation when the user has a password, outright when the user
// has none and signs in through no other connection yet. A person no user was created
// for is decided by what an administrator chose for the method in the running
// application, its row of the sign-in methods table, read in this transaction: a method
// opened to sign-up admits them and makes their account, with the role the row names; a
// method with no row is invite only, where the invitation the sign-in carries is the
// account, and without one the person is refused (not_invited) and nothing is written.
// A method whose directory writes the roles has no such choice: the directory says who
// holds a role, and a person it gives one is admitted. In an application with tenants,
// the tenant whose directory the identity came through decides before the method does
// (signin.DirectoryReader).
//
// A user created ahead is found by the sign-in name, and nothing else ties the two. In
// an application whose tenants have directories (the Auth's directory admission), a
// user who has no password and has never signed in is linked on the name only when
// something vouches for the link: the sign-in came through the directory of the one
// tenant the user belongs to, holding a role there and nothing anywhere else, or it
// carries the user's own invitation. Any other sign-in under the name is refused as a
// person no user was created for is, since a directory asserts the names it likes. In
// any other application no tenant vouches for a link, so such a user is linked at once
// only where the method vouches for the sign-in name (Google, for a Gmail address or a
// Workspace account's) and that name is the user's own (its username as the library
// compares two addresses, which is how the stores find a username with an @ in it, or
// the address it holds confirmed), and otherwise once the person enters the code mailed
// to the address the user holds, with nothing linked while the sign-in waits; a user
// who holds no address is refused the link (ErrLinkNeedsAddress). A registration that
// declares its provider's names the application's own (Registration.SeededUsers) links
// such a user on the name alone. A user with no password who already signs in through
// an identity is never linked a second one on the name (ErrLinkSecondIdentity): a
// person may hold an account under another person's sign-in name, and such a user has
// no password to confirm with. A user who holds, verified, the address the method
// verified for the identity is the person, and is linked on a connection they already
// sign in through.
type AccountRule[Tx any] func(ctx context.Context, tx Tx, req *sessioninfo.NewSessionRequest) (*Resolution, error)

// Policy is the application's sign-in rule, asked once a sign-in's user is known and
// before any session exists, for every sign-in method and for a session the application
// starts for a user it authenticated itself. It is optional: an Auth without one
// decides a sign-in on the library's own checks (the user exists and is enabled, the
// identity is linked or resolved, roles reconcile); session.Auth.SetSignInPolicy sets
// one. Its answer is not the last word on a second factor: while the Auth's sign-in
// settings ask everyone for one (session.AuthAPI.SetSecondFactorRequired), an Allow,
// and a sign-in where the Auth has no policy, is held for the library's mailed code
// unless the sign-in already carries a second factor; a Deny and a RequireMFA stand as
// they are. It runs in the transaction that inserts the session; the user resolution
// has committed by then, so the policy can read the user and the rows the account rule
// wrote, and req.User says how the user was found. The transaction commits unless an
// error is returned, so a DenySignIn or RequireMFA answer keeps the policy's own
// writes.
type Policy[Tx any] func(ctx context.Context, tx Tx, req *sessioninfo.NewSessionRequest) (*Decision, error)

// Then returns the policy that asks p and, unless p refuses the sign-in, asks next:
// the library's tenant policy (TenantPolicy) first, then the application's own rule
// for what the tenant policy cannot know. A Deny from p is answered as it is, and next
// is not asked. When p allows, next's decision is the answer. When p holds the sign-in
// for a second factor (RequireMFA), next is asked all the same, so a person p holds is
// still refused by the rule that refuses them: next's refusal stands, and so does a
// hold of its own, for the factor the application names; when next allows, p's hold is
// the answer. A nil next is a wiring mistake and panics.
func (p Policy[Tx]) Then(next Policy[Tx]) Policy[Tx] {
	if next == nil {
		panic("signin: Policy.Then was given nil: pass the application's rule")
	}

	return func(ctx context.Context, tx Tx, req *sessioninfo.NewSessionRequest) (*Decision, error) {
		decision, err := p(ctx, tx, req)
		if err != nil {
			return nil, err
		}
		if decision == nil || decision.Outcome() == DenySignIn {
			return decision, nil
		}
		after, err := next(ctx, tx, req)
		if err != nil {
			return nil, err
		}
		if decision.Outcome() == HoldForMFA && after != nil && after.Outcome() == AllowSignIn {
			return decision, nil
		}

		return after, nil
	}
}

// NewUser is the user a rule provisions. It has no password unless PasswordHash is
// set. PasswordHash carries over a password the person already had: the account is
// written with the hash as given. The library judges a password's strength from the
// password itself, when a person chooses one; a hash says nothing of the password
// behind it, so no judgment is made of this one. A rule never makes up a password
// here: an account with none gets one when the person chooses it, on a path that
// judges it.
type NewUser struct {
	Username     string
	PasswordHash *securehash.Hash
	Disabled     bool
}

// IdentityOutcome is what a Resolution does with an external identity that is not yet
// linked to any user. An account rule builds its Resolution with Reject, Link,
// Provision, Confirm or Standard; Resolution.Outcome reads it back.
type IdentityOutcome int

const (
	// RejectIdentity refuses the sign-in (Reject). It is the zero value, so a nil
	// Resolution never grants access. The rule's own writes are committed.
	RejectIdentity IdentityOutcome = iota
	// LinkIdentity links the identity to an existing user and signs in (Link).
	LinkIdentity
	// ProvisionUser creates the user, links the identity to it and signs in (Provision).
	ProvisionUser
	// RequireConfirmation holds the identity as pending until the person enters the
	// password of the existing user it names; the identity is then linked (Confirm).
	RequireConfirmation
	// ApplyStandardRule leaves the identity to the library's standard rule (Standard).
	ApplyStandardRule
)

// Resolution is an account rule's answer for an unlinked external identity, built with
// Reject, Link, Provision, Confirm or Standard and refined with ResolutionOptions. A
// nil Resolution rejects.
type Resolution struct {
	outcome       IdentityOutcome
	userID        impulse.UUID
	newUser       *NewUser
	onProvisioned func(ctx context.Context, userID impulse.UUID) error
	tenant        string
	trusted       bool
	refusal       sessioninfo.LoginRefusalCode
	seats         []DirectorySeat
}

// ResolutionOption refines a Link, Provision, Confirm or Standard resolution.
type ResolutionOption func(r *Resolution)

// Tenant stores tenant, the application's tenant key, on the identity link. The
// standard rule stores the identity's connection (the Entra tenant id, the
// application's name for the Google Workspace) unless Standard is given another.
func Tenant(tenant string) ResolutionOption {
	return func(r *Resolution) { r.tenant = tenant }
}

// Seats offers seats to the user a resolution provisions or links, inside the
// resolution's transaction, through the Auth's directory seat hook
// (session.Auth.SetDirectoryAdmission), which gives a seat where the person holds
// nothing in the tenant: the default seats of the directories the tenants declared,
// which the standard rule adds itself, or a custom rule's own; a seat that names no
// directory is handed to the hook naming the one the person signed in through. A
// resolution that carries seats on an Auth with no hook fails the sign-in.
func Seats(seats ...DirectorySeat) ResolutionOption {
	return func(r *Resolution) {
		r.seats = append(r.seats, seats...)
	}
}

// Reject refuses the sign-in with code, or sessioninfo.RefusedIdentityRejected when
// code is empty. The rule's own writes, such as a record of the refused attempt, are
// committed.
func Reject(code sessioninfo.LoginRefusalCode) *Resolution {
	return &Resolution{outcome: RejectIdentity, refusal: code}
}

// Standard leaves the identity to the library's standard rule (see AccountRule), once
// the custom rule's own checks have passed: the usual case stays the library's, and the
// rule only refuses or decides what the standard rule cannot know. Tenant replaces the
// tenant key the standard rule would store.
func Standard(opts ...ResolutionOption) *Resolution {
	r := &Resolution{outcome: ApplyStandardRule}
	for _, opt := range opts {
		opt(r)
	}

	return r
}

// Link links the identity to the existing user userID and signs in. A user that has a
// password is refused (ErrLinkRequiresConfirmation) unless trusted is set, which is
// right only for an enterprise connection on a domain the tenant has verified; use
// Confirm for such a user otherwise. A user without a password (one an external
// sign-in provisioned) cannot confirm, so the rule's own evidence is the only
// check: an untrusted link of an identity from another connection than the ones such
// a user already signs in through is refused (ErrLinkCrossConnection); the same
// connection, or a user with no identity yet, links. The standard rule's own link of
// such a user, made on the name, is held to more: it is made only as the user's first
// identity unless the user holds the identity's verified address (ErrLinkSecondIdentity),
// and as a first identity only when something vouches for it (see AccountRule).
// Where the application reads its tenants' directories, an identity from one tenant's
// directory is never linked to a user who already signs in through another tenant's,
// trusted or not (ErrLinkSecondDirectory). Never
// choose userID by an email address or another claim the identity's provider does not
// verify, unless the connection itself is one the application trusts, and then say so
// with trusted.
func Link(userID impulse.UUID, trusted bool, opts ...ResolutionOption) *Resolution {
	r := &Resolution{outcome: LinkIdentity, userID: userID, trusted: trusted}
	for _, opt := range opts {
		opt(r)
	}

	return r
}

// Provision creates user, links the identity to it, runs onProvisioned and signs in.
// onProvisioned, nil for none, runs in the rule's transaction once the user is
// created, so the application can write its own rows for it: capture the transaction
// in the rule's closure. The rows commit with the user, so the sign-in policy and
// the custom session data resolver can read them. The user and its link stay even when
// the sign-in policy then denies the sign-in or holds it for MFA.
func Provision(user *NewUser, onProvisioned func(ctx context.Context, userID impulse.UUID) error, opts ...ResolutionOption) *Resolution {
	r := &Resolution{outcome: ProvisionUser, newUser: user, onProvisioned: onProvisioned}
	for _, opt := range opts {
		opt(r)
	}

	return r
}

// Confirm holds the identity as pending until the person enters the password of the
// existing user userID. The identity is then linked. A user without a password cannot
// confirm (the confirmation answers 401), so Confirm is for users that sign in with a
// password; a password-less user is linked with Link or refused with Reject. On an Auth
// that registers no password method nobody can enter a password, so the sign-in is
// refused (ErrConfirmNeedsPasswordMethod): a rule there answers Link or Reject. A
// confirmation whose link would put the account under a second tenant's directory is
// refused before any password is asked for (ErrLinkSecondDirectory).
func Confirm(userID impulse.UUID, opts ...ResolutionOption) *Resolution {
	r := &Resolution{outcome: RequireConfirmation, userID: userID}
	for _, opt := range opts {
		opt(r)
	}

	return r
}

// Outcome is what the resolution does.
func (r *Resolution) Outcome() IdentityOutcome {
	return r.outcome
}

// UserID is the existing user of a Link or Confirm resolution.
func (r *Resolution) UserID() impulse.UUID {
	return r.userID
}

// NewUser is the user a Provision resolution creates.
func (r *Resolution) NewUser() *NewUser {
	return r.newUser
}

// OnProvisioned is a Provision resolution's hook, nil for none.
func (r *Resolution) OnProvisioned() func(ctx context.Context, userID impulse.UUID) error {
	return r.onProvisioned
}

// Tenant is the tenant key the resolution stores on the link.
func (r *Resolution) Tenant() string {
	return r.tenant
}

// Seats are the seats a Provision resolution grants once it has committed, none for
// none.
func (r *Resolution) Seats() []DirectorySeat {
	return r.seats
}

// Trusted reports whether a Link resolution may link a user that has a password.
func (r *Resolution) Trusted() bool {
	return r.trusted
}

// Refusal is a Reject resolution's code.
func (r *Resolution) Refusal() sessioninfo.LoginRefusalCode {
	return r.refusal
}

// PolicyOutcome is what a Decision does with a sign-in. A policy builds its Decision
// with Allow, Deny or RequireMFA; Decision.Outcome reads it back.
type PolicyOutcome int

const (
	// DenySignIn refuses the sign-in (Deny). It is the zero value, so a nil Decision
	// never grants access. The policy's own writes are committed.
	DenySignIn PolicyOutcome = iota
	// AllowSignIn establishes the session (Allow).
	AllowSignIn
	// HoldForMFA holds the sign-in as pending until the application completes its MFA
	// step and calls CompletePending (RequireMFA).
	HoldForMFA
)

// Decision is a sign-in policy's answer, built with Allow, Deny or RequireMFA. A nil
// Decision denies.
type Decision struct {
	outcome PolicyOutcome
	refusal sessioninfo.LoginRefusalCode
	cause   error
	factors []sessioninfo.AuthMethod
}

// Allow establishes the session.
func Allow() *Decision {
	return &Decision{outcome: AllowSignIn}
}

// Deny refuses the sign-in with code, or sessioninfo.RefusedByPolicy when code is
// empty. The policy's own writes are committed.
func Deny(code sessioninfo.LoginRefusalCode) *Decision {
	return &Decision{outcome: DenySignIn, refusal: code}
}

// denyBecause is Deny with the cause the refusal carries beside ErrSignInDenied, for
// errors.Is: the library's own rules name theirs (ErrNoTenant, ErrConnectionNotInTenant,
// ErrDirectoryOnly).
func denyBecause(code sessioninfo.LoginRefusalCode, cause error) *Decision {
	return &Decision{outcome: DenySignIn, refusal: code, cause: cause}
}

// RequireMFA holds the sign-in as pending until the application completes its MFA step
// and calls CompletePending with the step-up events. factors are the methods those
// events may record, the application's own names such as "email-otp"; a completion by
// any other method is refused. With no factors, any method completes the step.
func RequireMFA(factors ...sessioninfo.AuthMethod) *Decision {
	return &Decision{outcome: HoldForMFA, factors: factors}
}

// Outcome is what the decision does.
func (d *Decision) Outcome() PolicyOutcome {
	return d.outcome
}

// Refusal is a Deny decision's code.
func (d *Decision) Refusal() sessioninfo.LoginRefusalCode {
	return d.refusal
}

// Cause is the cause a Deny decision of one of the library's own rules carries beside
// ErrSignInDenied (ErrNoTenant, ErrConnectionNotInTenant, ErrDirectoryOnly), nil for
// a Deny the application built.
func (d *Decision) Cause() error {
	return d.cause
}

// Factors are the methods a RequireMFA decision accepts for the step-up; none means
// any.
func (d *Decision) Factors() []sessioninfo.AuthMethod {
	return d.factors
}

// The causes of a refused sign-in, for errors.Is. A refused sign-in is also a
// sessioninfo.LoginRefusal, which carries the code the login page receives, and an
// Unauthorized client message.
var (
	// ErrIdentityRejected is the cause when the account rule returned RejectIdentity
	// (Reject). The code is the resolution's, or sessioninfo.RefusedIdentityRejected
	// when that is empty.
	ErrIdentityRejected = errors.New("signin: the account rule rejected the identity")
	// ErrLinkRequiresConfirmation is the cause when the account rule returned
	// LinkIdentity (Link) for a user that has a password, without trusted. The code is
	// sessioninfo.RefusedIdentityRejected. The rule should return Confirm instead.
	ErrLinkRequiresConfirmation = errors.New(
		"signin: an identity can't be linked to a user that has a password without confirmation (or a trusted link)")
	// ErrConfirmNeedsPasswordMethod is the cause when the account rule returned
	// RequireConfirmation (Confirm) on an Auth that registers no password method. A
	// confirmation is the user's password, and nothing in such an application takes
	// one, so the sign-in is refused where it would wait for ever, and nothing is
	// linked. The code is sessioninfo.RefusedIdentityRejected. The Auth should register
	// the password method, or the rule return Link or Reject.
	ErrConfirmNeedsPasswordMethod = errors.New(
		"signin: the account rule asked for a password confirmation on an Auth that registers no password method")
	// ErrLinkCrossConnection is the cause when the account rule returned LinkIdentity
	// (Link) without trusted, or the standard rule matched a pre-created user, for a user
	// that has no password and already signs in through another connection. No
	// confirmation can be asked of such a user, so the rule's evidence is the only
	// check, and a custom rule must say so with trusted, or reject. The code is
	// sessioninfo.RefusedIdentityRejected.
	ErrLinkCrossConnection = errors.New(
		"signin: an identity from another connection can't be linked to a user without a password unless the link is trusted")
	// ErrLinkSecondIdentity is the cause when the standard rule matched a pre-created
	// user by the sign-in name the identity asserts, for a user that has no password,
	// already signs in through an identity on the same connection, and does not hold,
	// verified, the address the method verified for the identity. A name proves
	// nothing, and no confirmation can be asked of such a user, so the standard rule's
	// match on a name is linked as a user's first identity and never as a second one:
	// a user given a password confirms the link with it, a registration's own rule
	// links it on its own evidence, or the application links it itself. The code is
	// sessioninfo.RefusedIdentityRejected.
	ErrLinkSecondIdentity = errors.New(
		"signin: an identity the application has not seen can't be linked on its sign-in name to a user who already signs in through another identity")
	// ErrLinkNeedsAddress is the cause when the standard rule matched a pre-created
	// user by a sign-in name the identity's method does not vouch for, as that user's
	// first identity, and the user holds no email address. Such a link waits for the
	// code mailed to the address the account holds, which shows that the person signing
	// in reads the account's mail; an account that holds no address has nowhere to send
	// it, and an address typed at the sign-in would show only that the person reads
	// their own. An administrator gives the account its address, a registration's own
	// rule links it on its own evidence, or the application links it itself. The code
	// is sessioninfo.RefusedIdentityRejected.
	ErrLinkNeedsAddress = errors.New(
		"signin: an identity can't be linked on a sign-in name its method does not vouch for to a user who holds no email address")
	// ErrLinkSecondDirectory is the cause when an identity that came through a directory
	// a tenant declares would be linked to a user who already signs in through a
	// directory another tenant declares. The tenant whose directory a person signs in
	// through manages their account, so an account signs in through one tenant's
	// directory at most: the link is refused however it was asked for (a password's
	// confirmation, a registration's own rule, trusted or not), before any confirmation
	// is asked for, and nothing is linked. The code is sessioninfo.RefusedSecondDirectory.
	ErrLinkSecondDirectory = errors.New(
		"signin: an identity from one tenant's directory can't be linked to a user who already signs in through another tenant's directory")
	// ErrAddressHeldByAnother is the cause when a sign-in whose method vouches for its
	// address (Google, for a Gmail address or a Workspace account's) reaches a user who
	// holds no confirmed address while another user holds that address, confirmed. The
	// address would be written on nobody, and the person would be signed in to an
	// account with no confirmed address: a user created ahead under the address as its
	// sign-in name, beside the user who holds the address, is reached so. Which of the
	// two is the person's account is an administrator's to settle, by removing the
	// duplicate account or its sign-in name, so the sign-in is refused and nothing is
	// linked. An address another user holds unconfirmed refuses nobody here; it refuses
	// the making of a new user (ErrEmailHeldUnconfirmed). The code is
	// sessioninfo.RefusedIdentityRejected.
	ErrAddressHeldByAnother = errors.New(
		"signin: the address the method vouches for is held, confirmed, by another user than the one the sign-in reached, who holds no confirmed address")
	// ErrEmailHeld is the cause when an account rule provisioned a new user for a
	// sign-in whose known address belongs to another user: the identity's verified
	// address, which that user holds verified or, where no user holds it, has as their
	// username, or the invited address whose mailed code the sign-in entered, which
	// that user holds, confirmed or not, or has as their username. That user is the
	// person, and the standard rule matches the person by the name or the address
	// before it provisions, so the sign-in is refused rather than a second user made
	// for one person. The code is sessioninfo.RefusedIdentityRejected.
	ErrEmailHeld = errors.New("signin: the identity's verified email address belongs to another user")
	// ErrEmailHeldUnconfirmed is the cause when an account rule provisioned a new user
	// for an identity whose verified address a user holds unconfirmed. That user may be
	// the person, and a second user made beside it would hold no address and none of its
	// roles, so the sign-in is refused and nothing is written. The identity is not
	// linked to the holder either: whoever typed the address there may know that
	// account's password. The holder confirms the address by signing in with the
	// password and entering the code mailed to it, and the sign-in then finds the
	// account. The code is sessioninfo.RefusedAddressHeldUnconfirmed, or
	// sessioninfo.RefusedAddressHeldNoPassword where the holder has no password to sign
	// in with.
	ErrEmailHeldUnconfirmed = errors.New("signin: the identity's verified email address is held, unconfirmed, by a user")
	// ErrUsernameHeldAsEmail is the cause when an account rule provisioned a new user
	// whose username is an email address another user holds, confirmed or not, for a
	// sign-in whose method does not vouch for that address. An address belongs to one
	// account, the one that holds it or the one whose username it is, so the store would
	// refuse the user, and the sign-in is refused before anything is written. The code
	// is sessioninfo.RefusedIdentityRejected.
	ErrUsernameHeldAsEmail = errors.New("signin: the new user's username is an email address another user holds")
	// ErrGuestAccount is the cause when the standard rule refused a guest of the
	// directory (Identity.Guest). The code is sessioninfo.RefusedGuestAccount.
	ErrGuestAccount = errors.New("signin: the identity is a guest of its directory, not a member")
	// ErrNoRoles is the cause when the standard rule refused a token that asserts
	// no application role for a method that synchronizes roles, before any row was
	// written. The code is sessioninfo.RefusedNoRoles.
	ErrNoRoles = errors.New("signin: the token asserts no application role")
	// ErrNoSignInName is the cause when the standard rule found no sign-in name
	// on the identity to use as the username. The code is sessioninfo.RefusedNoEmail.
	ErrNoSignInName = errors.New("signin: the identity carries no sign-in name to use as the username")
	// ErrNotInvited is the cause when a sign-in method that is invite only met a
	// person who holds no account and carried no invitation: nothing is written. A
	// method is invite only until an administrator opens it to sign-up. The code is
	// sessioninfo.RefusedNotInvited.
	ErrNotInvited = errors.New("signin: the sign-in method is invite only, and the person holds no account and no invitation")
	// ErrInvitationOnly is the cause when the standard rule refused a stranger
	// from a directory a tenant declares with no default seat: the tenant admits its
	// people by invitation, the sign-in carried none, and nothing is provisioned. The
	// code is sessioninfo.RefusedInvitationOnly.
	ErrInvitationOnly = errors.New("signin: the tenant that declares the directory admits its people by invitation only")
	// ErrInvitationExpired is the cause when the invitation a sign-in carried, which
	// alone admitted the person through a method that is invite only, had expired or been
	// used by the time the sign-in accepted it; nothing is provisioned. The code is
	// sessioninfo.RefusedInvitationExpired.
	ErrInvitationExpired = errors.New("signin: the invitation has expired or was already used")
	// ErrInvitationAddress is the cause when a sign-in or an acceptance carried an
	// invitation mailed to another address: an invitation is accepted only by the
	// account it was sent to, so the sign-in or acceptance is refused and the invitation
	// left standing. The code is sessioninfo.RefusedInvitationAddress.
	ErrInvitationAddress = errors.New("signin: the directory's address is not the one the invitation was mailed to")
	// ErrInvitationCode is a second cause, beside ErrInvitationAddress, when a person
	// signed in accepted an invitation by hand and their account has not confirmed the
	// invited address: the link proves nothing of the address, and a session cannot be
	// held for the code mailed to it, so the acceptance is refused, the invitation left
	// standing, and the person accepts by signing in again from the invitation, which
	// waits for that code.
	ErrInvitationCode = errors.New("signin: the invitation is accepted by the code mailed to the invited address, at a sign-in from the invitation")
	// ErrOrganizationAccountRequired is the cause when a sign-in or an acceptance
	// carried an invitation that makes a tenant entered through its directory only, and
	// the person did not come through an organization's directory (a password, a
	// personal account): nothing is written and the invitation stands. The code is
	// sessioninfo.RefusedOrganizationAccountRequired.
	ErrOrganizationAccountRequired = errors.New("signin: the invitation makes a tenant entered through its directory only, and the sign-in came through no organization's directory")
	// ErrSignInDenied is the cause when the sign-in policy returned DenySignIn or no
	// decision. The code is the decision's, or sessioninfo.RefusedByPolicy. A refusal
	// of the tenant policy carries its own cause beside it.
	ErrSignInDenied = errors.New("signin: the sign-in policy denied the sign-in")
	// ErrNoTenant is the cause when the tenant policy refused a person who is a member
	// of no tenant, or whose every tenant is disabled. The code is
	// sessioninfo.RefusedNoTenant.
	ErrNoTenant = errors.New("signin: the person is a member of no tenant")
	// ErrConnectionNotInTenant is the cause when the tenant policy refused a sign-in
	// through a directory because every tenant of the person admits its people through
	// its own directory only, and none of them has the directory the sign-in came
	// through. The code is sessioninfo.RefusedConnectionNotInTenant.
	ErrConnectionNotInTenant = errors.New("signin: every tenant of the person admits its people through its own directory only, and the sign-in came through another directory")
	// ErrDirectoryOnly is the cause when the tenant policy refused a sign-in that is not
	// through a directory because every tenant of the person admits its people through
	// its own directory only. The code is sessioninfo.RefusedDirectoryOnly for a
	// password, sessioninfo.RefusedDirectoryOnlySession for a session the application
	// starts itself, and sessioninfo.RefusedDirectoryOnlyPersonalAccount for a personal
	// account.
	ErrDirectoryOnly = errors.New("signin: every tenant of the person admits its people through its own directory only")
	// ErrUserDisabled is the cause when the sign-in resolved to a disabled user.
	// The code is sessioninfo.RefusedUserDisabled.
	ErrUserDisabled = errors.New("signin: the user is disabled")
)

// PendingSignInError is returned by a sign-in that resolved to a user but must wait.
// Its Reason is sessioninfo.PendingConfirmation when the account rule returned
// RequireConfirmation, and sessioninfo.PendingMFA when the sign-in policy returned
// RequireMFA. UserID is the user it waits on. No session is written, but the user
// resolution and the hooks' own writes are committed. Use errors.As to read it.
//
// One wait resolves to no user: the acceptance of an invitation through an identity
// that asserts no address, or one its method did not verify, held for the code mailed
// to the invited address before anybody is made or linked. Its Reason is
// sessioninfo.PendingMFA, its one factor the email code, UserID is null and Username
// empty, and nothing was written.
type PendingSignInError struct {
	// Reason is why the sign-in waits.
	Reason sessioninfo.PendingReason
	// UserID is the user the sign-in resolved to.
	UserID impulse.NullUUID
	// Username is that user's username.
	Username string
	// Tenant is the rule's tenant key for the link to be made.
	Tenant string
	// Factors are the methods the sign-in policy accepts for the MFA step, for
	// PendingMFA; none means any.
	Factors []sessioninfo.AuthMethod
}

// Error describes the pending sign-in.
func (e *PendingSignInError) Error() string {
	return fmt.Sprintf("signin: sign-in pending %s for user %v", e.Reason, e.UserID)
}
