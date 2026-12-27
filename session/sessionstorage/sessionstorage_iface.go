// Package sessionstorage implements database storage for session data.
// There are implementations for both Spanner and Postgres.
package sessionstorage

import (
	"context"
	"reflect"
	"time"

	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/auditlog"
	"github.com/impulseframework/impulse/securehash"
	"github.com/impulseframework/impulse/session/internal/dbtype"
	"github.com/impulseframework/impulse/session/internal/sealed"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/sessionstorage/internal/postgres"
	"github.com/impulseframework/impulse/session/sessionstorage/internal/spanner"
)

// BaseStore defines an interface for managing session storage.
type BaseStore interface {
	// Session returns the session information from the database for given sessionID
	Session(ctx context.Context, sessionID impulse.UUID) (*sessioninfo.SessionData, error)
	// UpdateCustomSessionData updates the custom session data for an active session via
	// a transactional read-modify-write: mutate receives the current row as *T for the
	// configured struct type (zero-value when no row exists) and the full row is written
	// back; a mutate error aborts with nothing written. For genuine mid-session updates
	// only — initial population belongs in the session-creation transaction.
	UpdateCustomSessionData(ctx context.Context, sessionID impulse.UUID, mutate func(data any) error) error
	// CustomDataType returns the struct type the attached custom session data
	// configuration was built for, or nil when no configuration is attached.
	CustomDataType() reflect.Type
	// CustomUserDataType returns the struct type the attached custom user data
	// configuration was built for, or nil when no configuration is attached.
	CustomUserDataType() reflect.Type
	// UpdateSessionActivity updates the database with the current time for the session activity
	UpdateSessionActivity(ctx context.Context, sessionID impulse.UUID) error
	// DestroySession marks the session as expired. When an impersonation table is
	// configured, an impersonated session's record is ended with reason Logout.
	DestroySession(ctx context.Context, sessionID impulse.UUID) error
	// ImpersonationEnabled reports whether an impersonation record table is configured
	// (WithImpersonation). Impersonated sessions can only be created, read, and
	// evidenced when it is.
	ImpersonationEnabled() bool
	// EndImpersonation records how an impersonated session ended, once: it sets EndedAt
	// and EndReason on the session's impersonation record when the record exists and
	// has not already ended, and is a no-op otherwise. It errors when no impersonation
	// table is configured.
	EndImpersonation(ctx context.Context, sessionID impulse.UUID, reason sessioninfo.ImpersonationEndReason) error
	// ImpersonatedSessionWriter is the write of an impersonated session with its record,
	// atomically: a new session for the request the session type made, with custom
	// session data by the session type's creation semantics inside the same
	// transaction, and no user record consulted or written. It errors when no
	// impersonation table is configured.
	//
	// Its one method has an unexported name declared inside the session library
	// (session/internal/sealed), because the write takes whatever principal, mask and
	// actor it is handed. No package outside the session library's directory can call
	// it or declare it, so:
	//   - the stores this package makes have it, and the library alone calls it, from a
	//     request the application's declaration made (session.Impersonations and the
	//     session type's StartImpersonatedSession);
	//   - a store that embeds one of them has it by promotion, and cannot replace it: a
	//     method of the same name declared in another package is a different method,
	//     which the library never calls;
	//   - a store written from nothing does not have it, and is not a BaseStore. A test
	//     double embeds NoImpersonatedSessions, whose write refuses with
	//     ErrImpersonationSealed.
	sealed.ImpersonatedSessionWriter
	// SessionReader is the read of a session as the library's own store holds it, by
	// which the session library reads what decides an impersonated session: the actor's
	// own session when one starts, and the session of every later request. Its methods
	// have unexported names declared inside the session library too, so a store that
	// embeds one of the library's has them by promotion and cannot replace them:
	//   - the Session of a store that wraps the library's is never asked whether a
	//     session is impersonated, what its mask keeps, who its actor is or whether it
	//     has ended. It is asked for every session the library's own read does not find
	//     impersonated, and an answer of its own that carries an impersonation record
	//     is refused as an invalid session;
	//   - a test double, which embeds NoImpersonatedSessions, holds no read of the
	//     library's: its Session answers for an ordinary session, and never an
	//     impersonated one.
	sealed.SessionReader
	// DestroyImpersonatedSessions expires every live impersonated session established
	// by actor and ends their records with reason Revoked. It errors when no
	// impersonation table is configured.
	DestroyImpersonatedSessions(ctx context.Context, actor string) error
	// ActiveImpersonations lists the impersonated sessions that are live, newest first:
	// record not ended, hard cap not passed, session row not expired, and session
	// activity after activeSince. q narrows the listing by actor and/or principal. It
	// errors when no impersonation table is configured.
	ActiveImpersonations(ctx context.Context, activeSince time.Time, q *sessioninfo.ImpersonationQuery) ([]*sessioninfo.Impersonation, error)
	// DestroyImpersonatedSession expires one live impersonated session and ends its record
	// with reason, atomically — the single-session form of DestroyImpersonatedSessions
	// (Revoked) and the storage step of EndImpersonation (Released). A session that is
	// not impersonated, or whose record has already ended, is left untouched. It errors
	// when no impersonation table is configured.
	DestroyImpersonatedSession(ctx context.Context, sessionID impulse.UUID, reason sessioninfo.ImpersonationEndReason) error
	// SetSessionTableName sets the name of the session table.
	SetSessionTableName(name string) error
	// SetUserTableName sets the name of the user table.
	SetUserTableName(name string) error
}

// PreauthStore defines an interface for managing pre-authenticated session storage.
type PreauthStore interface {
	// NewSession creates a new session in the database, returning its id. customData
	// is nil or *T for the configured custom session data struct type; when non-nil it
	// is written atomically with the session insert and requires a custom session data
	// configuration on the storage.
	NewSession(ctx context.Context, username string, customData any) (impulse.UUID, error)
	// DestroyAllUserSessions destroys all sessions for a given user
	DestroyAllUserSessions(ctx context.Context, username string) error

	// shared storage methods
	BaseStore
}

// SessionUser is a person authorized to access the application.
type SessionUser = dbtype.SessionUser

// InsertSessionUser defines the structure for inserting a new SessionUser.
type InsertSessionUser = dbtype.InsertSessionUser

// UserStore is the user management of a store that has users: the Auth storage.
type UserStore interface {
	// UserReader is the read of an account as the library's own store holds it, by
	// which the session library reads the account an impersonated session acts as, and
	// whether an actor's name is an account's. Its methods have unexported names
	// declared inside the session library (session/internal/sealed), so the User and
	// UserByUserName of a store that wraps the library's are never asked which account
	// a session acts as. A test double embeds NoImpersonatedSessions.
	sealed.UserReader
	// User returns a session user for give user id
	User(ctx context.Context, id impulse.UUID) (*SessionUser, error)
	// UserByUsername returns a session user for give username
	UserByUserName(ctx context.Context, username string) (*SessionUser, error)
	// SetUserUsername updates the user username and, atomically, the Username
	// on every active session row for that user.
	SetUserUsername(ctx context.Context, id impulse.UUID, newUsername string, record *auditlog.Record) error
	// UpgradeUserPasswordHash replaces the password hash a sign-in proved with hash, the
	// same password hashed under the hasher's current parameters, leaving the password
	// change mark as it is. proven is the hash the sign-in compared the password
	// against, and the write lands only while the row still holds it: a password
	// changed, reset or removed since the sign-in read it stands as it is
	// (ErrPasswordChanged), so an upgrade never puts an old password back. A write with
	// no proven hash writes nothing, and one with no new hash is refused.
	UpgradeUserPasswordHash(ctx context.Context, id impulse.UUID, proven, hash *securehash.Hash) error
	// ActivateUser activates a user. It is the bare write, and asks nothing of the session it is
	// called in: the rule that a person who acts as someone else does not switch their
	// own account is the session API's (ActivateSessionUser).
	ActivateUser(ctx context.Context, id impulse.UUID, record *auditlog.Record) error
	// CreateUser creates a new user. customData is nil or *U for the configured custom
	// user data struct type; when non-nil it is written atomically with the user insert
	// and requires a custom user data configuration on the storage.
	CreateUser(ctx context.Context, user *InsertSessionUser, customData any) (*SessionUser, error)
	// DeactivateUser deactivates a user. It is the bare write, and asks nothing of the session it is
	// called in: the rule that a person who acts as someone else does not switch their
	// own account is the session API's (DeactivateSessionUser).
	DeactivateUser(ctx context.Context, id impulse.UUID, record *auditlog.Record) error
	// DeleteUser deletes a user. It is the bare write, and asks nothing of the session it is
	// called in: the rule that a person who acts as someone else does not switch their
	// own account is the session API's (DeleteSessionUser).
	DeleteUser(ctx context.Context, id impulse.UUID, record *auditlog.Record) error
	// CustomUserData returns the custom user data row for the given user ID as *U for
	// the configured struct type. A user with no custom data row yields a zero-value *U.
	CustomUserData(ctx context.Context, userID impulse.UUID) (any, error)
	// UpdateCustomUserData updates the custom user data for an existing user via a
	// transactional read-modify-write: mutate receives the current row as *U (zero-value
	// when no row exists) and the full row is written back; a mutate error aborts with
	// nothing written.
	UpdateCustomUserData(ctx context.Context, userID impulse.UUID, mutate func(data any) error) error
}

var (
	_ db = (*spanner.SessionStorageDriver)(nil)
	_ db = (*postgres.SessionStorageDriver)(nil)
)

// db defines an interface for database operations related to session management.
type db interface {
	// Session returns the session information from the database for given sessionID.
	Session(ctx context.Context, sessionID impulse.UUID) (*dbtype.SessionData, error)
	// InsertSession inserts a Session into the database and returns its id. When a custom
	// session data configuration with a resolver is attached, the resolver runs within the
	// same transaction as the session insert; a resolver error aborts the insert.
	InsertSession(ctx context.Context, insertSession *dbtype.InsertSession, req *sessioninfo.NewSessionRequest) (impulse.UUID, error)
	// UpdateCustomSessionData updates the custom session data for an active session via a
	// transactional read-modify-write of the full row.
	UpdateCustomSessionData(ctx context.Context, sessionID impulse.UUID, mutate func(data any) error) error
	// CustomDataType returns the struct type of the attached custom session data configuration, or nil.
	CustomDataType() reflect.Type
	// CustomUserDataType returns the struct type of the attached custom user data configuration, or nil.
	CustomUserDataType() reflect.Type
	// CustomUserData returns the custom user data row for the given user ID as *U
	// (zero-value *U when no row exists).
	CustomUserData(ctx context.Context, userID impulse.UUID) (any, error)
	// UpdateCustomUserData updates the custom user data for an existing user via a
	// transactional read-modify-write of the full row.
	UpdateCustomUserData(ctx context.Context, userID impulse.UUID, mutate func(data any) error) error
	// UpdateSessionActivity updates the session activity column with the current time.
	UpdateSessionActivity(ctx context.Context, sessionID impulse.UUID) error
	// DestroySession marks the session as expired, ending an impersonated session's record with reason Logout.
	DestroySession(ctx context.Context, sessionID impulse.UUID) error
	// DestroySessionsByProviderSessionID expires every live session whose sign-in carried
	// the provider's session id under issuer: both columns match, a session without an
	// issuer never does.
	DestroySessionsByProviderSessionID(ctx context.Context, issuer, providerSessionID string) error
	// ProviderSessionIssuers lists the distinct issuers under which live sessions carry
	// the provider's session id, for a provider-initiated logout that names no issuer. A
	// session recorded without an issuer is left out: it is out of a logout's reach.
	ProviderSessionIssuers(ctx context.Context, providerSessionID string) ([]string, error)
	// SetIdentitiesTableName sets the name of the identities table.
	SetIdentitiesTableName(name string) error
	// SetPendingSignInsTableName sets the name of the pending sign-ins table.
	SetPendingSignInsTableName(name string) error
	// InsertPendingSignIn inserts a pending sign-in.
	InsertPendingSignIn(ctx context.Context, p *dbtype.PendingSignIn) error
	// PendingSignInByToken returns the pending sign-in holding tokenHash that is live at now, or NotFound.
	PendingSignInByToken(ctx context.Context, tokenHash []byte, now time.Time) (*dbtype.PendingSignIn, error)
	// ConsumePendingSignIn marks the live pending sign-in holding tokenHash consumed at now by a conditional update; NotFound when it is not live.
	ConsumePendingSignIn(ctx context.Context, tokenHash []byte, now time.Time) error
	// SetSignInAttemptsTableName sets the name of the sign-in attempts table.
	SetSignInAttemptsTableName(name string) error
	// SignInAttempts returns the sign-in attempts record of name, or NotFound when there is none.
	SignInAttempts(ctx context.Context, name string) (*dbtype.SignInAttempts, error)
	// RecordSignInFailure records a failed attempt on name at now under limit, in one transaction, and returns the record as written.
	RecordSignInFailure(ctx context.Context, name string, now time.Time, limit dbtype.SignInAttemptLimit) (*dbtype.SignInAttempts, error)
	// ClearSignInAttempts deletes the sign-in attempts record of name, if there is one.
	ClearSignInAttempts(ctx context.Context, name string) error
	// SetMailLinksTableName sets the name of the mail links table.
	SetMailLinksTableName(name string) error
	// SetSignInMethodsTableName sets the name of the sign-in methods table.
	SetSignInMethodsTableName(name string) error
	// SignInMethods lists every row of the sign-in methods table, by name.
	SignInMethods(ctx context.Context) ([]*dbtype.SignInMethod, error)
	// SetSignInMethod writes the row of the sign-in method m names, replacing the one it had.
	SetSignInMethod(ctx context.Context, m *dbtype.SignInMethod, record *auditlog.Record) error
	// SetSelfServiceReset writes whether a person may ask for their own password reset
	// link on the row of the sign-in method registered under method, and leaves what else
	// the row says as it stands.
	SetSelfServiceReset(ctx context.Context, method string, on bool, record *auditlog.Record) error
	// SetSignInSettingsTableName sets the name of the sign-in settings table.
	SetSignInSettingsTableName(name string) error
	// SetAuditRecordsTableName sets the name of the audit records table.
	SetAuditRecordsTableName(name string) error
	// SetAuditRecordsPeriod sets how long the audit records are kept, where the driver
	// removes them as it writes one, and refuses the period where the table's own policy
	// removes them.
	SetAuditRecordsPeriod(period auditlog.Period) error
	// SignInSettings reads the Auth's row of the sign-in settings table, or nil when there is none.
	SignInSettings(ctx context.Context) (*dbtype.SignInSettings, error)
	// SetRequireSecondFactor writes whether everyone is asked for a second factor, and leaves
	// how long a browser is remembered as it stands.
	SetRequireSecondFactor(ctx context.Context, on bool, record *auditlog.Record) error
	// SetRememberBrowserDays writes for how many days a remembered browser skips the code, and
	// leaves whether a second factor is required as it stands.
	SetRememberBrowserDays(ctx context.Context, days int64, record *auditlog.Record) error
	// InsertMailLink inserts a mail link.
	InsertMailLink(ctx context.Context, l *dbtype.MailLink, record *auditlog.Record) error
	// MailLinkByToken returns the mail link holding tokenHash that is live at now, or NotFound.
	MailLinkByToken(ctx context.Context, tokenHash []byte, now time.Time) (*dbtype.MailLink, error)
	// LiveMailLinks lists the links of kind that are live at now, oldest first.
	LiveMailLinks(ctx context.Context, kind dbtype.MailLinkKind, now time.Time) ([]*dbtype.MailLink, error)
	// LiveMailLinksByEmail lists the links of kind mailed to email that are live at now,
	// oldest first, the address matched without regard to the case of its ASCII letters.
	LiveMailLinksByEmail(ctx context.Context, kind dbtype.MailLinkKind, email string, now time.Time) ([]*dbtype.MailLink, error)
	// ConsumeMailLink marks the live mail link holding tokenHash consumed at now by a conditional update; NotFound when it is not live.
	ConsumeMailLink(ctx context.Context, tokenHash []byte, now time.Time) error
	// RevokeMailLink marks the live mail link id consumed and withdrawn, both at the
	// database's time: a link taken back before anyone followed it. A link that is not
	// live is NotFound.
	RevokeMailLink(ctx context.Context, id impulse.UUID, now time.Time, record *auditlog.Record) error
	// FailMailLink marks the live mail link id consumed at now, and as one whose message could not be mailed; NotFound when it is not live.
	FailMailLink(ctx context.Context, id impulse.UUID, now time.Time) error
	// SetTokensTableName sets the name of the tokens table.
	SetTokensTableName(name string) error
	// SetDeviceCodesTableName sets the name of the device codes table.
	SetDeviceCodesTableName(name string) error
	// InsertToken inserts t.
	InsertToken(ctx context.Context, t *dbtype.Token, record *auditlog.Record) error
	// TokenByHash returns the token holding tokenHash that is live at now, or NotFound.
	TokenByHash(ctx context.Context, tokenHash []byte, now time.Time) (*dbtype.Token, error)
	// TokensByUser lists the tokens of userID that are live at now, newest first.
	TokensByUser(ctx context.Context, userID impulse.UUID, now time.Time) ([]*dbtype.Token, error)
	// TouchToken moves the LastUsedAt of the live token id to the database's time.
	TouchToken(ctx context.Context, id impulse.UUID, now time.Time) error
	// RevokeUserToken revokes the live token id of userID, its family with it; NotFound when it is not live or not the user's.
	RevokeUserToken(ctx context.Context, userID, id impulse.UUID, now time.Time, reason dbtype.TokenRevocation, record *auditlog.Record) error
	// RevokeUserTokens revokes every live token of userID; record is written in the same transaction where a token was revoked, and nil records nothing.
	RevokeUserTokens(ctx context.Context, userID impulse.UUID, reason dbtype.TokenRevocation, record *auditlog.Record) error
	// ExchangeRefreshToken rotates the live refresh token holding tokenHash into access and refresh, in one transaction;
	// NotFound when it is not live, dbtype.ErrTokenReuse (the family revoked) when it was rotated before.
	ExchangeRefreshToken(ctx context.Context, tokenHash []byte, now time.Time, access, refresh *dbtype.Token) error
	// InsertDeviceCode inserts d.
	InsertDeviceCode(ctx context.Context, d *dbtype.DeviceCode) error
	// DeviceCodeByUserCode returns the device code userCode names that is pending at now, or NotFound.
	DeviceCodeByUserCode(ctx context.Context, userCode string, now time.Time) (*dbtype.DeviceCode, error)
	// ApproveDeviceCode records userID's approval of the pending device code id; NotFound when it is not pending.
	ApproveDeviceCode(ctx context.Context, id, userID impulse.UUID, now time.Time) error
	// DenyDeviceCode records the denial of the pending device code id; NotFound when it is not pending.
	DenyDeviceCode(ctx context.Context, id impulse.UUID, now time.Time) error
	// RedeemDeviceCode is the client's poll of the device code holding deviceCodeHash: an approved code is consumed once
	// and access and refresh inserted; otherwise the status says what the client learned. NotFound when there is none.
	// The record of the redemption that issues the tokens is written done to the approving account, read in the
	// transaction (AuthStore.RedeemDeviceCode).
	RedeemDeviceCode(
		ctx context.Context, deviceCodeHash []byte, now time.Time, interval time.Duration, access, refresh *dbtype.Token, record *auditlog.Record,
	) (*dbtype.DeviceCode, dbtype.DeviceCodeStatus, error)
	// SetFactorCodesTableName sets the name of the factor codes table.
	SetFactorCodesTableName(name string) error
	// SetTrustedDevicesTableName sets the name of the trusted devices table.
	SetTrustedDevicesTableName(name string) error
	// InsertFactorCode consumes the earlier codes of c's pending sign-in that are live at now and inserts c, in one transaction.
	InsertFactorCode(ctx context.Context, c *dbtype.FactorCode, now time.Time) error
	// FactorCodeByPending returns the newest code of pendingID that is live at now, or NotFound.
	FactorCodeByPending(ctx context.Context, pendingID impulse.UUID, now time.Time) (*dbtype.FactorCode, error)
	// RecordFactorCodeAttempt counts an attempt against the code id that is live at now and returns the count, in one step; NotFound when it is not live.
	RecordFactorCodeAttempt(ctx context.Context, id impulse.UUID, now time.Time) (int, error)
	// ConsumeFactorCode marks the live code id consumed at now by a conditional update; NotFound when it is not live.
	ConsumeFactorCode(ctx context.Context, id impulse.UUID, now time.Time) error
	// InsertTrustedDevice inserts d.
	InsertTrustedDevice(ctx context.Context, d *dbtype.TrustedDevice) error
	// TrustedDeviceByToken returns the device holding tokenHash that is live at now and
	// was remembered after rememberedAfter, or NotFound.
	TrustedDeviceByToken(ctx context.Context, tokenHash []byte, now, rememberedAfter time.Time) (*dbtype.TrustedDevice, error)
	// TouchTrustedDevice moves the LastUsedAt of the live device id to the database's time.
	TouchTrustedDevice(ctx context.Context, id impulse.UUID, now time.Time) error
	// RevokeTrustedDevice revokes the live device holding tokenHash; NotFound when it is not live.
	RevokeTrustedDevice(ctx context.Context, tokenHash []byte, now time.Time) error
	// RevokeTrustedDevices revokes every device of userID that is not revoked yet.
	RevokeTrustedDevices(ctx context.Context, userID impulse.UUID, record *auditlog.Record) error
	// TrustedDeviceCount returns how many of userID's devices are live at now and were
	// remembered after rememberedAfter.
	TrustedDeviceCount(ctx context.Context, userID impulse.UUID, now, rememberedAfter time.Time) (int, error)
	// OwnSessions returns userID's own live sessions used at activeSince or later, newest use first: no session that
	// carries an impersonation record. Without the auth schema it is an error.
	OwnSessions(ctx context.Context, userID impulse.UUID, activeSince time.Time) ([]*dbtype.OwnSession, error)
	// DestroyOtherOwnSessions ends, in one transaction, every session OwnSessions returns for userID with no cut but
	// keep, and returns how many of them were used at activeSince or later. Without the auth schema it is an error.
	DestroyOtherOwnSessions(ctx context.Context, userID, keep impulse.UUID, activeSince time.Time) (int, error)
	// SetUsernameIsEmail declares the users table in the shape where the address is the username.
	SetUsernameIsEmail(same bool)
	// UsernameIsEmail reports whether the address is the username.
	UsernameIsEmail() bool
	// UserByEmail returns the user holding the address, verified or not, or NotFound.
	UserByEmail(ctx context.Context, email string) (*dbtype.SessionUser, error)
	// SetUserEmail puts an address on the user by hand, unverified, or takes it off (nil).
	// Taking it off consumes, in the same transaction, every live factor code of the
	// user's pending sign-ins.
	SetUserEmail(ctx context.Context, id impulse.UUID, email *string, record *auditlog.Record) error
	// VerifyUserEmail writes the address the person proved they read, verified at the database's time.
	VerifyUserEmail(ctx context.Context, id impulse.UUID, email string) error
	// ClaimVerifiedEmail writes email on the user as verified when the user holds no verified address and no other user holds it, and reports whether it did;
	// record is written in the same transaction where it did, with the address the user held before as its old value, and nil records nothing.
	ClaimVerifiedEmail(ctx context.Context, id impulse.UUID, email string, record *auditlog.Record) (bool, error)
	// SetUserName writes the person's name on the user, or takes it off (nil).
	SetUserName(ctx context.Context, id impulse.UUID, name *string) error
	// ClaimUserName writes name on the user when the user holds none, and reports whether it did.
	ClaimUserName(ctx context.Context, id impulse.UUID, name string) (bool, error)
	// SetUserLook writes the look the person chose on the user, replacing the one held as a whole.
	SetUserLook(ctx context.Context, id impulse.UUID, look sessioninfo.Look) error
	// ImpersonationEnabled reports whether an impersonation record table is configured.
	ImpersonationEnabled() bool
	// InsertImpersonatedSession inserts a session row and its impersonation record atomically,
	// honoring the request's custom session data semantics exactly as InsertSession does.
	InsertImpersonatedSession(ctx context.Context, insertSession *dbtype.InsertSession, req *sessioninfo.NewSessionRequest, imp *dbtype.InsertImpersonation) (impulse.UUID, error)
	// EndImpersonation sets EndedAt and EndReason on a live impersonation record; a no-op for
	// sessions that are not impersonated or whose record has already ended.
	EndImpersonation(ctx context.Context, sessionID impulse.UUID, reason string) error
	// DestroyImpersonatedSessions expires every live impersonated session established by actor
	// and ends their records with reason Revoked.
	DestroyImpersonatedSessions(ctx context.Context, actor string) error
	// ActiveImpersonations lists live impersonation records joined to their session rows, newest first:
	// record not ended, hard cap not passed, session not expired, session UpdatedAt after activeSince,
	// narrowed by q's actor and/or principal.
	ActiveImpersonations(ctx context.Context, activeSince time.Time, q *sessioninfo.ImpersonationQuery) ([]*dbtype.Impersonation, error)
	// DestroyImpersonatedSession expires one live impersonated session and ends its record with
	// reason, in one transaction; a no-op for sessions without a live record.
	DestroyImpersonatedSession(ctx context.Context, sessionID impulse.UUID, reason string) error
	// SetSessionTableName sets the name of the session table.
	SetSessionTableName(name string) error
	// SetUserTableName sets the name of the user table.
	SetUserTableName(name string) error

	//
	// Password specific methods
	//

	// User returns a session user for give user id
	User(ctx context.Context, id impulse.UUID) (*dbtype.SessionUser, error)
	// UserByUsername returns a session user for give username
	UserByUserName(ctx context.Context, username string) (*dbtype.SessionUser, error)
	// SetUserUsername updates the user username and, atomically, the Username
	// on every active session row for that user.
	SetUserUsername(ctx context.Context, id impulse.UUID, newUsername string, record *auditlog.Record) error
	// UpgradeUserPasswordHash replaces the proven password hash with hash while the row still holds it, leaving the password change mark as it is.
	UpgradeUserPasswordHash(ctx context.Context, id impulse.UUID, proven, hash *securehash.Hash) error
	// ChangeUserPassword replaces the proven password hash with hash, clears the password change mark and expires the user's
	// sessions, in one transaction, while the row still holds the proven hash.
	ChangeUserPassword(ctx context.Context, id impulse.UUID, proven, hash *securehash.Hash, record *auditlog.Record) error
	// SetFirstUserPassword writes hash and clears the password change mark while the row holds no password hash, and leaves
	// the user's sessions as they are.
	SetFirstUserPassword(ctx context.Context, id impulse.UUID, hash *securehash.Hash, record *auditlog.Record) error
	// ActivateUser activates a user. It is the bare write, and asks nothing of the session it is
	// called in: the rule that a person who acts as someone else does not switch their
	// own account is the session API's (ActivateSessionUser).
	ActivateUser(ctx context.Context, id impulse.UUID, record *auditlog.Record) error
	// CreateUser creates a new user; non-nil customData (*U) is written atomically with the user insert.
	CreateUser(ctx context.Context, insertSessionUser *dbtype.InsertSessionUser, customData any) (*dbtype.SessionUser, error)
	// Users lists every user, by username.
	Users(ctx context.Context) ([]*dbtype.SessionUser, error)
	// DeactivateUser deactivates a user. It is the bare write, and asks nothing of the session it is
	// called in: the rule that a person who acts as someone else does not switch their
	// own account is the session API's (DeactivateSessionUser).
	DeactivateUser(ctx context.Context, id impulse.UUID, record *auditlog.Record) error
	// DeleteUser deletes a user. It is the bare write, and asks nothing of the session it is
	// called in: the rule that a person who acts as someone else does not switch their
	// own account is the session API's (DeleteSessionUser).
	DeleteUser(ctx context.Context, id impulse.UUID, record *auditlog.Record) error
	// DestroyAllUserSessions destroys all sessions for a given user
	DestroyAllUserSessions(ctx context.Context, username string) error

	//
	// User specific methods
	//

	// Identity returns the link for (method, connection, subject), or a NotFound error.
	Identity(ctx context.Context, method sessioninfo.AuthMethod, connection, subject string) (*dbtype.SessionIdentity, error)
	// IdentitiesByUser lists a user's links, oldest first.
	IdentitiesByUser(ctx context.Context, userID impulse.UUID) ([]*dbtype.SessionIdentity, error)
	// IdentityByID returns the link of the id, or a NotFound error.
	IdentityByID(ctx context.Context, identityID impulse.UUID) (*dbtype.SessionIdentity, error)
	// LinkIdentity links an identity to a user outside the sign-in flow.
	LinkIdentity(ctx context.Context, userID impulse.UUID, identity *sessioninfo.Identity, tenant string) (*dbtype.SessionIdentity, error)
	// UnlinkIdentity removes a link, refusing to remove the last means of sign-in of a
	// user that has no password: another identity linked to the user must be one signsIn
	// judges a means of sign-in, read in the transaction that unlinks.
	UnlinkIdentity(ctx context.Context, identityID impulse.UUID, signsIn func(method sessioninfo.AuthMethod, connection string) bool, record *auditlog.Record) error
	// RemoveUserPassword removes a user's password and its change mark while one of the
	// identities standing names is still linked to the user, refusing to remove a
	// user's last means of sign-in otherwise.
	RemoveUserPassword(ctx context.Context, userID impulse.UUID, standing []impulse.UUID, record *auditlog.Record) error
	// RemoveProvenUserPassword removes a user's password and its change mark as
	// RemoveUserPassword does, while the row still holds the proven hash.
	RemoveProvenUserPassword(ctx context.Context, userID impulse.UUID, proven *securehash.Hash, standing []impulse.UUID, record *auditlog.Record) error
	// DestroyUserSessions expires every session of a user, by UserId.
	DestroyUserSessions(ctx context.Context, userID impulse.UUID) error
	// TouchUserSignIn moves a user's LastSignInAt to the database's time, as its own write.
	TouchUserSignIn(ctx context.Context, userID impulse.UUID) error
	// AppendAuthEvent records an auth event on a live session.
	AppendAuthEvent(ctx context.Context, sessionID impulse.UUID, event *sessioninfo.AuthEvent) error
}
