package drivertest

import (
	"context"
	"testing"
	"time"

	"github.com/go-playground/errors/v5"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/auditlog"
	"github.com/impulseframework/impulse/securehash"
	"github.com/impulseframework/impulse/session/internal/dbtype"
	"github.com/impulseframework/impulse/session/internal/signinflow"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/signin"
)

// AuthDriver is the driver surface the users suite exercises. Both drivers
// satisfy it.
type AuthDriver interface {
	Session(ctx context.Context, sessionID impulse.UUID) (*dbtype.SessionData, error)
	InsertSession(ctx context.Context, insertSession *dbtype.InsertSession, req *sessioninfo.NewSessionRequest) (impulse.UUID, error)
	InsertImpersonatedSession(ctx context.Context, insertSession *dbtype.InsertSession, req *sessioninfo.NewSessionRequest, imp *dbtype.InsertImpersonation) (impulse.UUID, error)
	CreateUser(ctx context.Context, user *dbtype.InsertSessionUser, customData any) (*dbtype.SessionUser, error)
	User(ctx context.Context, id impulse.UUID) (*dbtype.SessionUser, error)
	UserByUserName(ctx context.Context, username string) (*dbtype.SessionUser, error)
	Users(ctx context.Context) ([]*dbtype.SessionUser, error)
	UpgradeUserPasswordHash(ctx context.Context, id impulse.UUID, proven, hash *securehash.Hash) error
	ChangeUserPassword(ctx context.Context, id impulse.UUID, proven, hash *securehash.Hash, record *auditlog.Record) error
	SetFirstUserPassword(ctx context.Context, id impulse.UUID, hash *securehash.Hash, record *auditlog.Record) error
	DeactivateUser(ctx context.Context, id impulse.UUID, record *auditlog.Record) error
	ActivateUser(ctx context.Context, id impulse.UUID, record *auditlog.Record) error
	DeleteUser(ctx context.Context, id impulse.UUID, record *auditlog.Record) error
	Identity(ctx context.Context, method sessioninfo.AuthMethod, connection, subject string) (*dbtype.SessionIdentity, error)
	IdentitiesByUser(ctx context.Context, userID impulse.UUID) ([]*dbtype.SessionIdentity, error)
	IdentityByID(ctx context.Context, identityID impulse.UUID) (*dbtype.SessionIdentity, error)
	LinkIdentity(ctx context.Context, userID impulse.UUID, identity *sessioninfo.Identity, tenant string) (*dbtype.SessionIdentity, error)
	UnlinkIdentity(ctx context.Context, identityID impulse.UUID, signsIn func(method sessioninfo.AuthMethod, connection string) bool, record *auditlog.Record) error
	RemoveUserPassword(ctx context.Context, userID impulse.UUID, standing []impulse.UUID, record *auditlog.Record) error
	RemoveProvenUserPassword(ctx context.Context, userID impulse.UUID, proven *securehash.Hash, standing []impulse.UUID, record *auditlog.Record) error
	DestroyUserSessions(ctx context.Context, userID impulse.UUID) error
	TouchUserSignIn(ctx context.Context, userID impulse.UUID) error
	DestroySessionsByProviderSessionID(ctx context.Context, issuer, providerSessionID string) error
	ProviderSessionIssuers(ctx context.Context, providerSessionID string) ([]string, error)
	AppendAuthEvent(ctx context.Context, sessionID impulse.UUID, event *sessioninfo.AuthEvent) error
	InsertPendingSignIn(ctx context.Context, p *dbtype.PendingSignIn) error
	PendingSignInByToken(ctx context.Context, tokenHash []byte, now time.Time) (*dbtype.PendingSignIn, error)
	ConsumePendingSignIn(ctx context.Context, tokenHash []byte, now time.Time) error
	SignInAttempts(ctx context.Context, name string) (*dbtype.SignInAttempts, error)
	RecordSignInFailure(ctx context.Context, name string, now time.Time, limit dbtype.SignInAttemptLimit) (*dbtype.SignInAttempts, error)
	ClearSignInAttempts(ctx context.Context, name string) error
	// SetSignInMethodsTableName renames the sign-in methods table; the suite points it
	// at a table that is not there.
	SetSignInMethodsTableName(name string) error
	SignInMethods(ctx context.Context) ([]*dbtype.SignInMethod, error)
	SetSignInMethod(ctx context.Context, m *dbtype.SignInMethod, record *auditlog.Record) error
	SetSelfServiceReset(ctx context.Context, method string, on bool, record *auditlog.Record) error
	// SetSignInSettingsTableName renames the sign-in settings table; the suite points it
	// at a table that is not there.
	SetSignInSettingsTableName(name string) error
	SignInSettings(ctx context.Context) (*dbtype.SignInSettings, error)
	SetRequireSecondFactor(ctx context.Context, on bool, record *auditlog.Record) error
	SetRememberBrowserDays(ctx context.Context, days int64, record *auditlog.Record) error
	// SetSignInAttemptsTableName renames the sign-in attempts table; the suite points
	// it at a table that is not there.
	SetSignInAttemptsTableName(name string) error
	// SetSessionTableName renames the sessions table; the suite points it at a table
	// that is not there, to fail the half of a transaction that ends sessions.
	SetSessionTableName(name string) error
	SetUsernameIsEmail(same bool)
	UserByEmail(ctx context.Context, email string) (*dbtype.SessionUser, error)
	SetUserEmail(ctx context.Context, id impulse.UUID, email *string, record *auditlog.Record) error
	SetUserUsername(ctx context.Context, id impulse.UUID, newUsername string, record *auditlog.Record) error
	VerifyUserEmail(ctx context.Context, id impulse.UUID, email string) error
	ClaimVerifiedEmail(ctx context.Context, id impulse.UUID, email string, record *auditlog.Record) (bool, error)
	SetUserName(ctx context.Context, id impulse.UUID, name *string) error
	ClaimUserName(ctx context.Context, id impulse.UUID, name string) (bool, error)
	SetUserLook(ctx context.Context, id impulse.UUID, look sessioninfo.Look) error
	InsertMailLink(ctx context.Context, l *dbtype.MailLink, record *auditlog.Record) error
	MailLinkByToken(ctx context.Context, tokenHash []byte, now time.Time) (*dbtype.MailLink, error)
	LiveMailLinks(ctx context.Context, kind dbtype.MailLinkKind, now time.Time) ([]*dbtype.MailLink, error)
	LiveMailLinksByEmail(ctx context.Context, kind dbtype.MailLinkKind, email string, now time.Time) ([]*dbtype.MailLink, error)
	ConsumeMailLink(ctx context.Context, tokenHash []byte, now time.Time) error
	RevokeMailLink(ctx context.Context, id impulse.UUID, now time.Time, record *auditlog.Record) error
	FailMailLink(ctx context.Context, id impulse.UUID, now time.Time) error
	SetTokensTableName(name string) error
	SetDeviceCodesTableName(name string) error
	InsertToken(ctx context.Context, t *dbtype.Token, record *auditlog.Record) error
	TokenByHash(ctx context.Context, tokenHash []byte, now time.Time) (*dbtype.Token, error)
	TokensByUser(ctx context.Context, userID impulse.UUID, now time.Time) ([]*dbtype.Token, error)
	TouchToken(ctx context.Context, id impulse.UUID, now time.Time) error
	RevokeUserToken(ctx context.Context, userID, id impulse.UUID, now time.Time, reason dbtype.TokenRevocation, record *auditlog.Record) error
	RevokeUserTokens(ctx context.Context, userID impulse.UUID, reason dbtype.TokenRevocation, record *auditlog.Record) error
	ExchangeRefreshToken(ctx context.Context, tokenHash []byte, now time.Time, access, refresh *dbtype.Token) error
	InsertDeviceCode(ctx context.Context, d *dbtype.DeviceCode) error
	DeviceCodeByUserCode(ctx context.Context, userCode string, now time.Time) (*dbtype.DeviceCode, error)
	ApproveDeviceCode(ctx context.Context, id, userID impulse.UUID, now time.Time) error
	DenyDeviceCode(ctx context.Context, id impulse.UUID, now time.Time) error
	RedeemDeviceCode(ctx context.Context, deviceCodeHash []byte, now time.Time, interval time.Duration, access, refresh *dbtype.Token, record *auditlog.Record) (*dbtype.DeviceCode, dbtype.DeviceCodeStatus, error)
	// TokenState and DeviceCodeState read a row whatever its state: the suite's look
	// at what the live reads no longer return.
	TokenState(ctx context.Context, tokenHash []byte) (*dbtype.Token, error)
	DeviceCodeState(ctx context.Context, deviceCodeHash []byte) (*dbtype.DeviceCode, error)
	SetFactorCodesTableName(name string) error
	SetTrustedDevicesTableName(name string) error
	InsertFactorCode(ctx context.Context, c *dbtype.FactorCode, now time.Time) error
	FactorCodeByPending(ctx context.Context, pendingID impulse.UUID, now time.Time) (*dbtype.FactorCode, error)
	RecordFactorCodeAttempt(ctx context.Context, id impulse.UUID, now time.Time) (int, error)
	ConsumeFactorCode(ctx context.Context, id impulse.UUID, now time.Time) error
	InsertTrustedDevice(ctx context.Context, d *dbtype.TrustedDevice) error
	TrustedDeviceByToken(ctx context.Context, tokenHash []byte, now, rememberedAfter time.Time) (*dbtype.TrustedDevice, error)
	TouchTrustedDevice(ctx context.Context, id impulse.UUID, now time.Time) error
	RevokeTrustedDevice(ctx context.Context, tokenHash []byte, now time.Time) error
	RevokeTrustedDevices(ctx context.Context, userID impulse.UUID, record *auditlog.Record) error
	// FactorCodeState and TrustedDeviceState read a row whatever its state.
	FactorCodeState(ctx context.Context, id impulse.UUID) (*dbtype.FactorCode, error)
	TrustedDeviceState(ctx context.Context, tokenHash []byte) (*dbtype.TrustedDevice, error)
	TrustedDeviceCount(ctx context.Context, userID impulse.UUID, now, rememberedAfter time.Time) (int, error)
	OwnSessions(ctx context.Context, userID impulse.UUID, activeSince time.Time) ([]*dbtype.OwnSession, error)
	DestroyOtherOwnSessions(ctx context.Context, userID, keep impulse.UUID, activeSince time.Time) (int, error)
	DestroySession(ctx context.Context, sessionID impulse.UUID) error
	UpdateSessionActivity(ctx context.Context, sessionID impulse.UUID) error
}

// AuthSchema names the migration set an users database is prepared with.
type AuthSchema int

const (
	// WithoutAuth is the shipped sessions schema (Sessions, SessionUsers) and the
	// impersonation migration, without the auth migrations: what a Preauth store runs
	// on. It lacks Sessions.UserId and AuthenticatedAt and the identities and auth
	// events tables.
	WithoutAuth AuthSchema = iota
	// Auth is the shipped sessions schema, the impersonation migration and the
	// auth migrations.
	Auth
	// AuthWithAppTables is Auth plus the driver package's test-only application
	// tables: HookRecords, which hooks use through HookTx, and SessionCustomData for
	// CustomStringData.
	AuthWithAppTables
	// AuthUsernameIsEmail is AuthWithAppTables with the users table in the shape of an
	// application whose usernames are email addresses: the address columns are
	// generated from the username by the driver package's test data, as the README
	// gives the DDL. The driver is configured with SetUsernameIsEmail.
	AuthUsernameIsEmail
)

// HookTx is an application hook's view of its transaction, adapted by each harness to
// its backend. It stands in for the application rows a user resolver, sign-in
// policy or custom session data resolver writes and reads. It needs the
// AuthWithAppTables schema.
type HookTx interface {
	// Record writes key=value to the HookRecords table.
	Record(ctx context.Context, key, value string) error
	// Recorded reads key from HookRecords; found is false when it is absent.
	Recorded(ctx context.Context, key string) (value string, found bool, err error)
	// UserExists reports whether the SessionUsers row userID exists.
	UserExists(ctx context.Context, userID impulse.UUID) (bool, error)
}

// AuthConfig selects how a driver over a prepared users database is configured.
type AuthConfig struct {
	// Auth enables the Sessions.UserId and AuthenticatedAt columns.
	Auth bool
	// AuthEvents attaches the SessionAuthEvents table.
	AuthEvents bool
	// Impersonation attaches the SessionImpersonations table.
	Impersonation bool
	// ConfirmAddress has the instance's SignIn hold a person who comes through a
	// directory that does not vouch for their address until a code confirms one, as an
	// Auth does for every registration but the deployment's own provider of seeded
	// accounts (signinflow.Rules.ConfirmAddress).
	ConfirmAddress bool
	// Accounts is what the library's standard rule finds chosen for the instance's
	// sign-in method (MethodName), applied when Resolve is nil or answers
	// signin.Standard; NoStandardRule for none.
	Accounts Accounts
	// SeededUsers is the registration's declaration that its provider's names are the
	// application's own (signin.Registration.SeededUsers).
	SeededUsers bool
	// NoPassword has the instance's SignIn run as under an Auth that registers no
	// password method (signinflow.Rules.NoPassword).
	NoPassword bool
	// Admits is whom the instance's sign-in method admits now, as its registration
	// fixes it; the zero value is MethodAudience. A scenario of a registration that
	// code changed after an administrator opened it names another audience here and
	// writes the row itself, opened for the audience of before.
	Admits Admits
	// Resolve is the custom account rule the instance's SignIn runs with, which the
	// harness adapts to the driver's transaction. Nil with NoStandardRule rejects every
	// unlinked identity.
	Resolve func(ctx context.Context, tx HookTx, req *sessioninfo.NewSessionRequest) (*signin.Resolution, error)
	// DefaultRole is the default role an Open method's row names, "" for none.
	DefaultRole string
	// SignUp is the hook that gives a person who signed up through an Open method its
	// default role, inside the transaction that makes the account, which the harness
	// adapts to the driver's transaction; nil for none. See signinflow.SignUpSeater.
	SignUp func(ctx context.Context, tx HookTx, userID impulse.UUID, username, method, role string) (committed func(ctx context.Context), err error)
	// Policy is the sign-in policy the instance's SignIn runs with; nil allows.
	Policy func(ctx context.Context, tx HookTx, req *sessioninfo.NewSessionRequest) (*signin.Decision, error)
	// CustomData, when set, attaches the AuthWithAppTables schema's
	// SessionCustomData table (CustomStringData) with CustomData as its resolver.
	CustomData func(ctx context.Context, tx HookTx, req *sessioninfo.NewSessionRequest) (any, error)
	// Accept is the invitation acceptor the instance's SignIn and Accept run with,
	// inside the transaction that consumes the invitation, which the harness adapts to
	// the driver's transaction; nil for none. See signinflow.InvitationAcceptor.
	Accept func(ctx context.Context, tx HookTx, userID impulse.UUID, username string, inv *sessioninfo.Invitation) (committed func(ctx context.Context), err error)
	// Waiting, nil for none, answers the invitations each sign-in of the instance's SignIn
	// is handed as those that wait for the person's address (signinflow.Rules.Waiting),
	// afresh for each sign-in, as the Auth reads them for each: the flow notes on each
	// one how the person signed in.
	Waiting func() []*sessioninfo.Invitation
	// Admission is what a tenanted application gives a person who signs in through a
	// tenant's directory; nil for none.
	Admission *DirectoryAdmission
	// Settings is the sign-in settings row the instance starts with, which the harness
	// writes with SeedSignInSettings before the instance is used. The zero value asks
	// nobody for a second factor, so a sign-in the rules let through gets its session.
	Settings SettingsRow
	// RememberedBrowser has the instance's SignIn run with a trusted-device check that
	// says yes for everyone: the browser signing in is one the person asked to be
	// remembered (signinflow.Rules.TrustedDevice).
	RememberedBrowser bool
}

// SettingsRow is the row of the sign-in settings table an instance starts with.
type SettingsRow uint8

const (
	// NotRequiredRow is a row that asks nobody for a second factor: what every case
	// that is not about the setting starts with.
	NotRequiredRow SettingsRow = iota
	// NoSettingsRow is no row, which asks everyone for a second factor: what an Auth
	// starts with.
	NoSettingsRow
	// RequiredRow is a row that asks everyone for a second factor.
	RequiredRow
)

// MethodName is the name an instance's sign-in method is registered under: the key of
// its row in the sign-in methods table.
const MethodName = "directory"

// Accounts is what an administrator chose for an instance's sign-in method, which the
// library's standard rule reads.
type Accounts uint8

const (
	// NoStandardRule runs no standard rule: with no Resolve, every unlinked identity
	// is rejected.
	NoStandardRule Accounts = iota
	// InviteOnly is a method with no row: the standard rule admits a person with no
	// account by invitation only.
	InviteOnly
	// Open is a method whose row says it is open to sign-up, which the harness writes
	// with SeedSignInMethod before the instance is used.
	Open
)

// MethodAudience is whom the instance's sign-in method (MethodName) admits, as its
// registration would fix it: the people of one organization.
func MethodAudience() signin.Audience {
	return signin.Audience{Organizations: []string{"lakeside.edu"}}
}

// Admits is whom an instance's sign-in method admits now: one of the audiences the
// scenarios turn on, named by a small value so that a configuration stays cheap to
// hand around. The zero value is the audience of every scenario that does not turn on
// it (MethodAudience).
type Admits uint8

const (
	// AdmitsOneOrganization is MethodAudience: the people of lakeside.edu.
	AdmitsOneOrganization Admits = iota
	// AdmitsTwoOrganizations is the people of lakeside.edu and of acme.example.
	AdmitsTwoOrganizations
	// AdmitsAnyAccount is anyone with an account of the provider.
	AdmitsAnyAccount
	// AdmitsPersonalAccounts is the people of lakeside.edu, and personal accounts
	// beside them.
	AdmitsPersonalAccounts
)

// Audience is the audience the value names.
func (a Admits) Audience() signin.Audience {
	switch a {
	case AdmitsTwoOrganizations:
		return signin.Audience{Organizations: []string{"lakeside.edu", "acme.example"}}
	case AdmitsAnyAccount:
		return signin.Audience{Accounts: "a Google account"}
	case AdmitsPersonalAccounts:
		return signin.Audience{Organizations: []string{"lakeside.edu"}, Accounts: "a Microsoft personal account"}
	default:
		return MethodAudience()
	}
}

// audience is whom the instance's method admits now, as the rule compares it with the
// audience the method's row was opened for.
func (cfg *AuthConfig) audience() string {
	return cfg.Admits.Audience().Key()
}

// openedFor is the audience a row opened for audience keeps.
func openedFor(audience signin.Audience) *string {
	key := audience.Key()

	return &key
}

// SeedSignInMethod writes the row an Open method has, with cfg's default role, through
// the driver; a harness calls it once its driver is built. The row is opened for the
// audience the method has. It writes nothing for any other choice, so an invite-only
// instance runs with no row.
func SeedSignInMethod(ctx context.Context, t *testing.T, d AuthDriver, cfg *AuthConfig) {
	t.Helper()

	if cfg.Accounts != Open {
		return
	}
	audience := cfg.audience()
	m := &dbtype.SignInMethod{Name: MethodName, OpenSignUp: true, OpenedFor: &audience}
	if cfg.DefaultRole != "" {
		m.DefaultRole = &cfg.DefaultRole
	}
	if err := d.SetSignInMethod(ctx, m, nil); err != nil {
		t.Fatalf("SetSignInMethod() error = %v", err)
	}
}

// DirectoryAdmission is what an instance's SignIn and LinkConfirmed run a declared
// directory's first sign-in with: Directories reads the declaration of the directory,
// which the harness adapts to the driver's transaction; Seat seats the person with the
// default seat the declaration names, inside the transaction that links them, which
// the harness adapts to the driver's transaction, nil for none.
type DirectoryAdmission struct {
	Directories func(ctx context.Context, tx HookTx, directory signin.Directory) ([]signin.DeclaredDirectory, error)
	Seat        func(ctx context.Context, tx HookTx, userID impulse.UUID, username string, seats []signin.DirectorySeat) (committed func(ctx context.Context), err error)
	// OnlyIn reports whether tenant is the only place the user holds anything, nil for
	// an application that reads none: the rule on a first link made on a name alone
	// asks it.
	OnlyIn func(ctx context.Context, tx HookTx, userID impulse.UUID, tenant accesstypes.Domain) (bool, error)
}

// AuthInstance is a driver over a freshly prepared users database, with the
// harness's own handle on that database.
type AuthInstance struct {
	Driver AuthDriver
	Raw    any
	// SignIn establishes the session of a request that carries a verified identity:
	// the sign-in flow over the driver with the configured resolver and policy, as the
	// Auth session runs it. The harness builds it with NewSignIn. proven, at most one, is
	// the proof of the password the sign-in rests on; none is the sign-in no password
	// proved.
	SignIn func(ctx context.Context, insert *dbtype.InsertSession, req *sessioninfo.NewSessionRequest, proven ...dbtype.PasswordProof) (impulse.UUID, error)
	// SignInByCode establishes the session of a request that enters the account's own
	// mailed code, as SignIn does: claim is the address the code confirms, as the Auth
	// reads it off the account when the code is checked. The harness builds it with
	// NewSignInByCode.
	SignInByCode func(ctx context.Context, insert *dbtype.InsertSession, req *sessioninfo.NewSessionRequest, claim *dbtype.CodeAddress) (impulse.UUID, error)
	// SignUpInvited establishes the session of a sign-up with a password through an
	// invitation, as SignIn does, for the sign-in that enters the code mailed to the
	// invited address: account is the account the sign-up makes (the rules'
	// NewAccount), and proven the proof of the password the sign-up chose. The harness
	// builds it with NewSignUpInvited.
	SignUpInvited func(ctx context.Context, insert *dbtype.InsertSession, req *sessioninfo.NewSessionRequest, account *dbtype.InsertSessionUser, proven dbtype.PasswordProof) (impulse.UUID, error)
	// Accept accepts inv for userID by hand, as the Auth does for a person already
	// signed in, with the configured acceptor. The harness builds it with NewAccept.
	Accept func(ctx context.Context, userID impulse.UUID, username, email string, inv *sessioninfo.Invitation) error
	// LinkConfirmed links identity to userID as the Auth does once the user's password
	// has confirmed the link, with the configured admission. The harness builds it with
	// NewLinkConfirmed. proven, at most one, is the proof of the password that confirmed
	// the link.
	LinkConfirmed func(ctx context.Context, userID impulse.UUID, username string, identity *sessioninfo.Identity, tenant string, proven ...dbtype.PasswordProof) error
	// SignUp makes the account of a person who signs up with a password through the
	// instance's method, consuming the mail link linkID, with the configured sign-up
	// hook. The harness builds it with NewSignUp.
	SignUp func(ctx context.Context, user *dbtype.InsertSessionUser, linkID impulse.UUID) (impulse.UUID, error)
	// Addresses reads and claims an address as the sign-in flow does, each in a
	// transaction of the driver's. The harness builds it with NewAddresses.
	Addresses Addresses
	// ConfirmAddressByLink confirms an address by its mail link as the Auth does when a
	// person's own link or an administrator's link is followed: the flow's one
	// transaction over the driver. The harness builds it with NewConfirmAddressByLink.
	ConfirmAddressByLink func(ctx context.Context, c *signinflow.AddressConfirmation, record *auditlog.Record) (*signinflow.ConfirmedAddress, error)
	// SignInSettingsIn reads the sign-in settings row as a sign-in's transaction reads
	// it, in a transaction of the driver's. The harness builds it with
	// NewSignInSettingsIn.
	SignInSettingsIn func(ctx context.Context) (*dbtype.SignInSettings, error)
	// EverSignedInIn reads whether anybody has signed in to a user as a sign-in's
	// transaction reads it, in a transaction of the driver's. The harness builds it with
	// NewEverSignedInIn.
	EverSignedInIn func(ctx context.Context, userID impulse.UUID) (bool, error)
}

// NewConfirmAddressByLink returns an instance's ConfirmAddressByLink over d: the flow's
// confirmation of an address by its mail link.
func NewConfirmAddressByLink[Tx any](
	d signinflow.Driver[Tx],
) func(ctx context.Context, c *signinflow.AddressConfirmation, record *auditlog.Record) (*signinflow.ConfirmedAddress, error) {
	return func(ctx context.Context, c *signinflow.AddressConfirmation, record *auditlog.Record) (*signinflow.ConfirmedAddress, error) {
		confirmed, err := signinflow.ConfirmAddressByLink(ctx, d, c, record)
		if err != nil {
			return nil, errors.Wrap(err, "signinflow.ConfirmAddressByLink()")
		}

		return confirmed, nil
	}
}

// NewSignUp returns an instance's SignUp over d: the flow's password sign-up through
// MethodName with cfg's sign-up hook, given the driver's transaction through adapt.
func NewSignUp[Tx any](
	d signinflow.Driver[Tx], cfg *AuthConfig, adapt func(tx Tx) HookTx,
) func(ctx context.Context, user *dbtype.InsertSessionUser, linkID impulse.UUID) (impulse.UUID, error) {
	seat := adaptSignUp(cfg, adapt)

	return func(ctx context.Context, user *dbtype.InsertSessionUser, linkID impulse.UUID) (impulse.UUID, error) {
		id, err := signinflow.SignUp(ctx, d, MethodName, cfg.audience(), user, linkID, seat)
		if err != nil {
			return impulse.NilUUID, errors.Wrap(err, "signinflow.SignUp()")
		}

		return id, nil
	}
}

// adaptSignUp is cfg's sign-up hook over the driver's transaction, nil for none.
func adaptSignUp[Tx any](cfg *AuthConfig, adapt func(tx Tx) HookTx) signinflow.SignUpSeater[Tx] {
	if cfg.SignUp == nil {
		return nil
	}

	return func(ctx context.Context, tx Tx, userID impulse.UUID, username, method, role string) (func(ctx context.Context), error) {
		return cfg.SignUp(ctx, adapt(tx), userID, username, method, role)
	}
}

// oneProof is the proof a harness call was given: nil for none.
func oneProof(proven []dbtype.PasswordProof) dbtype.PasswordProof {
	if len(proven) == 0 {
		return nil
	}

	return proven[0]
}

// NewLinkConfirmed returns an instance's LinkConfirmed over d: the flow's confirmed
// link with cfg's admission, each hook given the driver's transaction through adapt.
func NewLinkConfirmed[Tx any](
	d signinflow.Driver[Tx], cfg *AuthConfig, adapt func(tx Tx) HookTx,
) func(ctx context.Context, userID impulse.UUID, username string, identity *sessioninfo.Identity, tenant string, proven ...dbtype.PasswordProof) error {
	directories, seat, _ := adaptAdmission(cfg, adapt)

	return func(ctx context.Context, userID impulse.UUID, username string, identity *sessioninfo.Identity, tenant string, proven ...dbtype.PasswordProof) error {
		if err := signinflow.LinkConfirmed(ctx, d, userID, username, identity, tenant, directories, seat, oneProof(proven)); err != nil {
			return errors.Wrap(err, "signinflow.LinkConfirmed()")
		}

		return nil
	}
}

// adaptAdmission is cfg's directory admission over the driver's transaction: the
// reader, the seater and the reader of whether a tenant is all a person holds, each nil
// for none.
func adaptAdmission[Tx any](
	cfg *AuthConfig, adapt func(tx Tx) HookTx,
) (signin.DirectoryReader[Tx], signinflow.DirectorySeater[Tx], signinflow.OnlyInTenant[Tx]) {
	if cfg.Admission == nil {
		return nil, nil, nil
	}
	lookup := cfg.Admission.Directories
	directories := func(ctx context.Context, tx Tx, directory signin.Directory) ([]signin.DeclaredDirectory, error) {
		return lookup(ctx, adapt(tx), directory)
	}
	var seat signinflow.DirectorySeater[Tx]
	if seater := cfg.Admission.Seat; seater != nil {
		seat = func(ctx context.Context, tx Tx, userID impulse.UUID, username string, seats []signin.DirectorySeat) (func(ctx context.Context), error) {
			return seater(ctx, adapt(tx), userID, username, seats)
		}
	}
	var onlyIn signinflow.OnlyInTenant[Tx]
	if read := cfg.Admission.OnlyIn; read != nil {
		onlyIn = func(ctx context.Context, tx Tx, userID impulse.UUID, tenant accesstypes.Domain) (bool, error) {
			return read(ctx, adapt(tx), userID, tenant)
		}
	}

	return directories, seat, onlyIn
}

// NewAccept returns an instance's Accept over d: the flow's acceptance with cfg's
// acceptor, given the driver's transaction through adapt.
func NewAccept[Tx any](
	d signinflow.Driver[Tx], cfg *AuthConfig, adapt func(tx Tx) HookTx,
) func(ctx context.Context, userID impulse.UUID, username, email string, inv *sessioninfo.Invitation) error {
	accept := adaptAccept(cfg, adapt)

	return func(ctx context.Context, userID impulse.UUID, username, email string, inv *sessioninfo.Invitation) error {
		if err := signinflow.AcceptInvitation(ctx, d, userID, username, email, inv, accept); err != nil {
			return errors.Wrap(err, "signinflow.AcceptInvitation()")
		}

		return nil
	}
}

// adaptAccept is cfg's acceptor over the driver's transaction, nil for none.
func adaptAccept[Tx any](cfg *AuthConfig, adapt func(tx Tx) HookTx) signinflow.InvitationAcceptor[Tx] {
	if cfg.Accept == nil {
		return nil
	}

	return func(ctx context.Context, tx Tx, userID impulse.UUID, username string, inv *sessioninfo.Invitation) (func(ctx context.Context), error) {
		return cfg.Accept(ctx, adapt(tx), userID, username, inv)
	}
}

// NewSignIn returns an instance's SignIn over d: the sign-in flow with cfg's account
// rules and policy, each given the driver's transaction through adapt.
func NewSignIn[Tx any](
	d signinflow.Driver[Tx], cfg *AuthConfig, adapt func(tx Tx) HookTx,
) func(ctx context.Context, insert *dbtype.InsertSession, req *sessioninfo.NewSessionRequest, proven ...dbtype.PasswordProof) (impulse.UUID, error) {
	signIn := newSignIn(d, cfg, adapt)

	return func(ctx context.Context, insert *dbtype.InsertSession, req *sessioninfo.NewSessionRequest, proven ...dbtype.PasswordProof) (impulse.UUID, error) {
		return signIn(ctx, insert, req, oneProof(proven), nil, nil)
	}
}

// NewSignInByCode returns an instance's SignInByCode over d: NewSignIn's flow, for a
// sign-in that enters the account's own mailed code and carries the address it confirms.
func NewSignInByCode[Tx any](
	d signinflow.Driver[Tx], cfg *AuthConfig, adapt func(tx Tx) HookTx,
) func(ctx context.Context, insert *dbtype.InsertSession, req *sessioninfo.NewSessionRequest, claim *dbtype.CodeAddress) (impulse.UUID, error) {
	signIn := newSignIn(d, cfg, adapt)

	return func(ctx context.Context, insert *dbtype.InsertSession, req *sessioninfo.NewSessionRequest, claim *dbtype.CodeAddress) (impulse.UUID, error) {
		return signIn(ctx, insert, req, nil, claim, nil)
	}
}

// NewSignUpInvited returns an instance's SignUpInvited over d: NewSignIn's flow, for the
// sign-in that completes a sign-up through an invitation and carries the account it
// makes.
func NewSignUpInvited[Tx any](
	d signinflow.Driver[Tx], cfg *AuthConfig, adapt func(tx Tx) HookTx,
) func(ctx context.Context, insert *dbtype.InsertSession, req *sessioninfo.NewSessionRequest, account *dbtype.InsertSessionUser, proven dbtype.PasswordProof) (impulse.UUID, error) {
	signIn := newSignIn(d, cfg, adapt)

	return func(ctx context.Context, insert *dbtype.InsertSession, req *sessioninfo.NewSessionRequest, account *dbtype.InsertSessionUser, proven dbtype.PasswordProof) (impulse.UUID, error) {
		return signIn(ctx, insert, req, proven, nil, account)
	}
}

// newSignIn is the flow NewSignIn, NewSignInByCode and NewSignUpInvited run over d:
// proof, claim and account are the rules' Proven, CodeAddress and NewAccount, nil for
// none.
func newSignIn[Tx any](
	d signinflow.Driver[Tx], cfg *AuthConfig, adapt func(tx Tx) HookTx,
) func(ctx context.Context, insert *dbtype.InsertSession, req *sessioninfo.NewSessionRequest, proof dbtype.PasswordProof, claim *dbtype.CodeAddress, account *dbtype.InsertSessionUser) (impulse.UUID, error) {
	var rule signin.AccountRule[Tx]
	switch {
	case cfg.Resolve != nil:
		rule = func(ctx context.Context, tx Tx, req *sessioninfo.NewSessionRequest) (*signin.Resolution, error) {
			return cfg.Resolve(ctx, adapt(tx), req)
		}
	case cfg.Accounts == NoStandardRule:
		// No rule at all rejects every unlinked identity, as a nil resolution does.
		rule = func(context.Context, Tx, *sessioninfo.NewSessionRequest) (*signin.Resolution, error) { return nil, nil }
	}
	var policy signin.Policy[Tx]
	if cfg.Policy != nil {
		policy = func(ctx context.Context, tx Tx, req *sessioninfo.NewSessionRequest) (*signin.Decision, error) {
			return cfg.Policy(ctx, adapt(tx), req)
		}
	}
	var trusted signinflow.TrustedDeviceCheck
	if cfg.RememberedBrowser {
		trusted = func(context.Context, impulse.UUID) (bool, error) {
			return true, nil
		}
	}
	directories, seat, onlyIn := adaptAdmission(cfg, adapt)
	accept := adaptAccept(cfg, adapt)
	signUp := adaptSignUp(cfg, adapt)
	return func(ctx context.Context, insert *dbtype.InsertSession, req *sessioninfo.NewSessionRequest, proof dbtype.PasswordProof, claim *dbtype.CodeAddress, account *dbtype.InsertSessionUser) (impulse.UUID, error) {
		id, err := impulse.NewUUID()
		if err != nil {
			return impulse.NilUUID, errors.Wrap(err, "impulse.NewUUID()")
		}
		rules := signinflow.Rules[Tx]{
			Account: rule, Method: MethodName, Audience: cfg.audience(), SeededUsers: cfg.SeededUsers, Policy: policy, Accept: accept, SignUp: signUp,
			Directories: directories, Seat: seat, OnlyIn: onlyIn, Proven: proof, NoPassword: cfg.NoPassword,
			ConfirmAddress: cfg.ConfirmAddress, CodeAddress: claim, NewAccount: account, TrustedDevice: trusted,
		}
		if cfg.Waiting != nil {
			rules.Waiting = cfg.Waiting()
		}
		if err := signinflow.SignIn(ctx, d, id, insert, req, rules); err != nil {
			return impulse.NilUUID, errors.Wrap(err, "signinflow.SignIn()")
		}

		return id, nil
	}
}

// AuthHarness adapts one driver package to the users suite.
type AuthHarness struct {
	// ReadCommitted says the driver's transactions run at read committed: each statement
	// reads what other transactions have committed by then, and racing sign-ins are held
	// inside their transactions together. A case that orders such a race waits for every
	// racer under it, and fails where the race did not happen (firstSignInRace). False
	// for a driver whose transactions are serializable.
	ReadCommitted bool
	// New prepares a fresh database with schema and returns a driver configured per cfg.
	New func(ctx context.Context, t *testing.T, schema AuthSchema, cfg AuthConfig) *AuthInstance
	// CountAuthEvents counts the session's rows in SessionAuthEvents directly.
	CountAuthEvents func(ctx context.Context, t *testing.T, raw any, sessionID impulse.UUID) int
	// DeleteSession deletes the session row directly, bypassing the driver.
	DeleteSession func(ctx context.Context, t *testing.T, raw any, sessionID impulse.UUID)
	// Recorded reads key from the HookRecords table directly, as committed.
	Recorded func(ctx context.Context, t *testing.T, raw any, key string) (value string, found bool)
	// Record writes key=value to the HookRecords table directly, bypassing the driver:
	// a row the application's hooks then read in a sign-in's transaction.
	Record func(ctx context.Context, t *testing.T, raw any, key, value string)
	// PendingConsumedAt reads the ConsumedAt of the pending sign-in holding tokenHash
	// directly: nil while it is live.
	PendingConsumedAt func(ctx context.Context, t *testing.T, raw any, tokenHash []byte) *time.Time
	// MailLinkConsumedAt reads the ConsumedAt of the mail link holding tokenHash
	// directly: nil while it is live.
	MailLinkConsumedAt func(ctx context.Context, t *testing.T, raw any, tokenHash []byte) *time.Time
	// MailLinkMailFailedAt reads the MailFailedAt of the mail link holding tokenHash
	// directly: nil unless the link's message could not be mailed.
	MailLinkMailFailedAt func(ctx context.Context, t *testing.T, raw any, tokenHash []byte) *time.Time
	// MailLinkWithdrawnAt reads the WithdrawnAt of the mail link holding tokenHash
	// directly: nil unless the link was taken back.
	MailLinkWithdrawnAt func(ctx context.Context, t *testing.T, raw any, tokenHash []byte) *time.Time
	// AttemptsEndsAt reads the EndsAt of the sign-in attempts row under name directly:
	// the moment the database worked out that the row stops counting.
	AttemptsEndsAt func(ctx context.Context, t *testing.T, raw any, name string) time.Time
	// RequirePasswordChange sets the user's password change mark directly, bypassing
	// the driver, as an application's account management does when an administrator
	// requires a new password: the library reads the mark and clears it, and no write of
	// the driver's sets it.
	RequirePasswordChange func(ctx context.Context, t *testing.T, raw any, userID impulse.UUID)
	// WriteAddress writes email on the user's row directly, confirmed or not, bypassing
	// the driver: a row stored before the store refused an address that is another
	// account's username.
	WriteAddress func(ctx context.Context, t *testing.T, raw any, userID impulse.UUID, email string, confirmed bool)
	// AuditRows reads every row of the audit records table directly, the oldest first:
	// each by its columns' names (auditlog.Columns), with the columns that hold
	// nothing left out, the text as strings, OtherRoleNames as []string and the times as
	// time.Time in UTC.
	AuditRows func(ctx context.Context, t *testing.T, raw any) []map[string]any
	// ClockLead is how far the backend's clock may run ahead of the host's; see
	// Harness.ClockLead.
	ClockLead time.Duration
}

// RunAuth runs the users conformance suite against h. Every case prepares its
// own database and runs in parallel.
func RunAuth(t *testing.T, h *AuthHarness) {
	t.Helper()

	tests := []struct {
		name string
		run  func(ctx context.Context, t *testing.T, h *AuthHarness)
	}{
		{name: "a database without the auth set keeps working: the user columns and events are never named", run: testWithoutAuthSet},
		{name: "user sessions record and read UserId and AuthenticatedAt", run: testSessionUserColumns},
		{name: "the first auth event is the sign-in method, read with the session", run: testInitialAuthEvent},
		{name: "a session insert records every auth event it carries, in order, in one write", run: testInitialAuthEvents},
		{name: "an impersonated session records its user and an impersonation event naming the actor", run: testImpersonatedSessionUser},
		{name: "a session's auth events go with it", run: testAuthEventsCascade},
		{name: "a linked identity signs in to its user without the resolver", run: testLinkedIdentitySignsIn},
		{name: "the resolver's outcome decides an unlinked identity", run: testResolverOutcomes},
		{name: "an Auth that registers no password method holds no sign-in for a password an account holds: the account is decided as one with no password, by the standard rule and at a link, and keeps its password", run: testNoPasswordMethod},
		{name: "the standard account rule decides an unlinked identity by its sign-in name and by what was chosen for its method: no row is invite only, which refuses a stranger and writes nothing", run: testStandardAccountRules},
		{name: "a sign-in method's row is written whole at the database's time, replaced by the next write, and listed by name", run: testSignInMethodRows},
		{name: "self-service reset is written on its method's row as one field: what else the row says stands, another method's row is untouched, and a method with no row gets one that is invite only", run: testSelfServiceResetOneField},
		{name: "a person who comes through a directory that does not vouch for their address is held for the code until the row holds a confirmed address, as the sign-in's transaction reads it", run: testAddressConfirmedFirst},
		{name: "an address a directory asserts and does not vouch for finds no account, not even one that holds it confirmed and that nobody signs in to yet", run: testUnverifiedClaimFindsNoAccount},
		{name: "an invitation accepted through a directory that asserts no address waits for the code mailed to the invited address, naming no user and writing nothing, and is accepted in the transaction of the sign-in that carries it", run: testInvitationByCode},
		{name: "the code mailed to an invited address finds the account that holds it, confirmed or not, and is no way in to one somebody signs in to: with a password it waits for the password, a second identity is refused, and an account nobody signs in to yet takes its first identity", run: testInvitationByCodeAddressHeld},
		{name: "the code mailed to an invited address makes no other account the one invited while another holds the address, linked or found under the directory's name, with a password or without, nor one under another name where the usernames are the addresses", run: testInvitationByCodeNotTheInvited},
		{name: "the code mailed to an invited address proves that invitation's acceptance and nothing else: with the invitation dead nothing is made, linked or confirmed, and a registration that mails no code has none to accept on", run: testInvitationByCodeAlone},
		{name: "the code mailed to an invited address that is an account's username finds that account as it finds one that holds the address, a rule that still provisions is refused, and no other account is the one invited, linked or found under the directory's name", run: testInvitationToAUsername},
		{name: "a Google sign-in through a rule that provisions, whose vouched address is another account's username, is refused as beside an account that holds the address, an invitation mailed to the address standing", run: testVouchedAddressIsAUsername},
		{name: "an invitation accepted through a directory that asserts an address it did not verify waits for the code as one that asserts none: the claim makes no account, spends no invitation and makes no linked account the one invited", run: testInvitationUnverifiedAddress},
		{name: "a driver whose sign-in methods table is not there says so: an error naming the table, never a method read as invite only", run: testSignInMethodsMissingTable},
		{name: "the sign-in settings are one row for the whole Auth, absent until a setting is written: each write sets its one field and leaves the other as it stands, a write with no row makes it with the other field at its default, and a sign-in's transaction reads what a plain read does", run: testSignInSettingsOneField},
		{name: "each write that takes the record of its act writes it in its own transaction: handed none it writes no row and does what it did, refused or finding nothing to change it writes none, and handed one it writes that one row, which holds no secret the writes wrote", run: testAuditRecords},
		{name: "a row of the audit log is read back as it was handed: a role given with its period's two times and a reason, and an invitation's two role names", run: testAuditRecordParts},
		{name: "a driver whose sign-in settings table is not there says so: both reads fail with an error naming the table, never a row read as absent", run: testSignInSettingsMissingTable},
		{name: "the sign-in settings decide after the sign-in rule: while they ask everyone for a second factor, a sign-in the rule allows, or any where there is no rule, is held for the mailed code, as it is with no row; a refusal and the rule's own hold stand either way", run: testSecondFactorSetting},
		{name: "the setting is read at each sign-in: turned off between two sign-ins the second gets its session, and turned on again the next is held", run: testSecondFactorSettingTurnedOffAndOn},
		{name: "while a second factor is required, the directory's attestation, a remembered browser, the completion that carries the mailed code and the completion that carries the application's own factor each pass it, and a remembered browser is recorded on the session", run: testSecondFactorRequiredPassed},
		{name: "while a second factor is required, a completion that carries no step is held for the mailed code", run: testSecondFactorRequiredNotCarried},
		{name: "while a second factor is required, a sign-in through a directory whose tenant vouches for it gets its session and records the tenant's word; a hold the rule answers, a password and a directory nobody vouches for are held as before, and the word is read at each sign-in", run: testSecondFactorVouchedByTenant},
		{name: "a session that continues one already decided is not held for a second factor however the setting stands", run: testSecondFactorSettingUndecidedReason},
		{name: "an open method gives a person with no account its default role in the transaction that makes the account, once; a person whose account was created ahead is linked and given nothing", run: testOpenMethodDefaultRole},
		{name: "an open method that names no role makes the account and gives nothing", run: testOpenMethodWithoutRole},
		{name: "a row opens its method for the audience it was opened for alone: a registration widened or narrowed in code since refuses a stranger and writes nothing, at a sign-in and at a password sign-up, and a row that names no audience opens nothing", run: testOpenRowOfAnotherAudience},
		{name: "a person with an account, and a person with an invitation, sign in the same under either choice: the invitation's role, never the default role beside it", run: testEitherChoiceSameForAccountsAndInvitations},
		{name: "a dead invitation carried through an open method gives nothing, and the person gets the method's default role", run: testOpenMethodDeadInvitation},
		{name: "a default role on an Auth with no sign-up hook fails the sign-in in its transaction: no user is created", run: testOpenMethodHookMissing},
		{name: "a failing sign-up hook fails the transaction that makes the account: no account, no link, none of the hook's writes; the next sign-in makes it with its role", run: testOpenMethodHookFails},
		{name: "a password sign-up through a method that is not open is refused: no account, the link left standing", run: testPasswordSignUpClosed},
		{name: "a password sign-up through an open method spends the link, makes the account and gives the default role in one transaction; a spent link and a held address make nothing", run: testPasswordSignUpOpen},
		{name: "a failing sign-up hook fails a password sign-up whole: no account, the link left for the next attempt", run: testPasswordSignUpHookFails},
		{name: "the standard account rule matches a user by the identity's verified address when none is under the sign-in name, and no rule provisions a second user for a held address", run: testResolveByVerifiedAddress},
		{name: "a custom account rule runs first and may leave the identity to the standard rule", run: testCustomRuleBeforeStandardRule},
		{name: "the standard rule runs once: a linked identity signs in by its link, and the username is not renamed", run: testStandardRuleRunsOnce},
		{name: "an untrusted link from another connection to a password-less user is refused; the same connection or a trusted link links", run: testLinkAcrossConnections},
		{name: "concurrent untrusted links from two connections to a password-less user link exactly one", run: testConcurrentCrossConnectionLinks},
		{name: "the sign-in policy decides after the user is known", run: testSignInPolicy},
		{name: "a disabled user is refused", run: testDisabledUserRefused},
		{name: "a rejected sign-in keeps the user resolver's own writes", run: testRejectionKeepsResolverWrites},
		{name: "a denied or held sign-in keeps the sign-in policy's own writes", run: testHeldOrRefusedKeepsHookWrites},
		{name: "the policy of a provisioning sign-in reads the new user and the rows OnProvisioned wrote, and knows it was provisioned", run: testPolicySeesProvisionedUser},
		{name: "the custom session data resolver of a provisioning sign-in reads the new user and knows it was provisioned", run: testCustomDataSeesProvisionedUser},
		{name: "a sign-in reports the user it resolved to and how", run: testSignInUserReported},
		{name: "the tenant policy decides a sign-in by the person's memberships and the declarations their tenants make, read in the sign-in's transaction", run: testTenantPolicy},
		{name: "a directory-only tenant's own administrator signs in with a password once the mailed code is given, and nobody else does", run: testTenantAdministratorsWayIn},
		{name: "a tenant's sign-in settings restrict its own door alone: a session reaches every tenant that seats the person but a directory-only tenant whose directory they did not sign in through", run: testTenantDoor},
		{name: "a first link made on a name alone, to an account that has never signed in, is made only through the directory of the one tenant the account belongs to or with the account's own invitation", run: testFirstLinkByName},
		{name: "a sign-in under the name of an account created ahead that stands on the account's own invitation, dead, is refused in one run: the second read of the link does not take the run's own link for a racing sign-in's", run: testDeadInvitationRunsOnce},
		{name: "an identity the application has not seen is linked on a name alone only as an account's first link, never as a second identity: a colleague is not linked into an account another person made under their name", run: testSecondIdentityByName},
		{name: "a provisioned username that is taken is refused as a conflict, and nothing is linked", run: testProvisionUsernameTaken},
		{name: "concurrent first sign-ins of one identity link it once", run: testConcurrentFirstSignIn},
		{name: "concurrent first sign-ins of one identity through a provisioning resolver all succeed and provision it once", run: testConcurrentFirstProvision},
		{name: "a first sign-in that loses a race for its person's account, and whose rules then read the account the winner made, is not refused beside it: it runs once more and finds the winner's link", run: testFirstSignInRaceReadsTheWinner},
		{name: "the first sign-ins of an invited person that race are both signed in: the one that finds the invitation used by the other runs once more and finds the other's link", run: testInvitedFirstSignInRace},
		{name: "the first sign-ins through Google of an invited person that race, neither carrying the invitation and both handed it as waiting for the address, are both signed in to one account with one link, the invitation accepted", run: testWaitingFirstSignInRace},
		{name: "links are managed outside sign-in, a link is read by its id, and the last means of sign-in stays", run: testLinkManagement},
		{name: "an identity is unlinked from a password-less user only while another that signs them in remains", run: testUnlinkKeepsAMeansOfSignIn},
		{name: "two unlinks of a password-less user's two identities, asked at once, leave the user one", run: testUnlinksRace},
		{name: "a password is removed from a user that has an identity, with its change mark, and stays as the last means of sign-in", run: testPasswordRemoval},
		{name: "a password's removal and the unlinking of the user's one identity, asked at once, leave the user one of the two", run: testPasswordRemovalRacesUnlink},
		{name: "deleting a user deletes its identity links with it", run: testDeleteUserDeletesLinks},
		{name: "DestroyUserSessions expires the user's sessions by UserId", run: testDestroyUserSessions},
		{name: "a session keeps the name of the browser it was signed in from, and a person's own sessions are listed live, newest use first, with none someone else established acting as them", run: testOwnSessions},
		{name: "a person's remembered browsers are counted live: no revoked or lapsed device, and no other person's", run: testTrustedDeviceCount},
		{name: "a rename leaves when a session was last used, and renames no other account's session", run: testRenameLeavesLastUse},
		{name: "signing out everywhere else ends every other session of the person's own in one write, and counts the live ones", run: testDestroyOtherOwnSessions},
		{name: "AppendAuthEvent records a step-up after the sign-in", run: testAppendAuthEvent},
		{name: "a pending sign-in is read back by its token hash with everything it carried", run: testPendingSignInRoundTrip},
		{name: "a pending sign-in is consumed once, by a conditional update", run: testPendingSignInConsumedOnce},
		{name: "an expired pending sign-in is neither read nor consumed", run: testPendingSignInExpired},
		{name: "concurrent completions of one pending sign-in consume it once", run: testPendingSignInConcurrentConsume},
		{name: "deleting a user ends its sessions and deletes its identity links, and the session rows stay with their auth events until the timed removal takes them", run: testDeleteUserKeepsSessionRows},
		{name: "a sign-in records the provider's session id under its issuer, and a provider-initiated logout ends the sessions under that issuer and id and no other", run: testProviderSessionLogout},
		{name: "a sign-in and everything written with it take the database's time, once", run: testDatabaseTimeOnSignIn},
		{name: "a user is stored with the database's time and under no password change mark, reads back the mark an application writes, and is listed by username", run: testUserAccounts},
		{name: "a hash upgrade, a user's own change and a user's own removal write on proof of the hash the user holds, and nothing without one", run: testProvenPasswordWrites},
		{name: "a hash upgrade, a user's own change and a user's own removal write nothing once another write of the password has committed since the user was read", run: testProvenPasswordWriteAfterAnotherWrite},
		{name: "a user's own change writes the password and ends the user's sessions in one transaction: both, or neither", run: testOwnChangeEndsSessions},
		{name: "a first password is written for a user who holds none, once, and ends no session; a user who holds one keeps it", run: testFirstPassword},
		{name: "a sign-in on proof of a password inserts its session only while the user holds that password: refused after a change or a removal, before the policy is asked", run: testProvenSignIn},
		{name: "a pending sign-in a password started keeps the proof, is inserted only while the user holds that password, and completes only while they do; one no password proved is untouched", run: testProvenPendingSignIn},
		{name: "a link confirmed with a password is made only while the user holds that password", run: testProvenLinkConfirmed},
		{name: "a sign-in on proof of a password and the write that replaces it, asked at once, leave no live session resting on the replaced password", run: testProvenSignInRacesPasswordWrite},
		{name: "a user's last sign-in is the database's time at the touch after a sign-in, nil before the first", run: testUserLastSignIn},
		{name: "the sign-in flow reads whether anybody has signed in to a user: not for a new user, once the touch after a sign-in has written its time, and NotFound for a user who is not there", run: testEverSignedIn},
		{name: "a revocation stamps every session it expires and every record it ends with one time, the database's", run: testDatabaseTimeOnRevocation},
		{name: "a failed sign-in attempt is recorded under the name, known or not, counted in its window and locked at the limit, at the database's time", run: testSignInAttemptsRecorded},
		{name: "a failed sign-in attempt after the window ended or the lock passed opens a new window", run: testSignInAttemptsWindowAndLockPass},
		{name: "a sign-in attempts row stops counting at the end of its window or of its lock, whichever is later, as the database works it out", run: testSignInAttemptsEndsAt},
		{name: "a clear deletes the name's sign-in attempts and the count starts over", run: testSignInAttemptsCleared},
		{name: "sign-in attempts are kept under a name exactly as it is spelled", run: testSignInAttemptsKeyedExactly},
		{name: "concurrent failed sign-in attempts on one name each count", run: testSignInAttemptsConcurrent},
		{name: "of failed attempts recorded at once on one name, as many as the limit are told they were counted and no more", run: testSignInAttemptsCountedAtOnce},
		{name: "a failed attempt recorded while the name is cleared is the first after the clear, never an error", run: testSignInAttemptsRecordedBesideClears},
		{name: "a driver whose sign-in attempts table is not there says so: an error naming the table, never a count of nothing", run: testSignInAttemptsMissingTable},
		{name: "a user's email address is stored in two states, unique among every address held, and read back with the user", run: testUserEmail},
		{name: "a verified address replaces what the user held, at the database's time; an address another user holds is refused", run: testUserEmailVerified},
		{name: "the address a sign-in code confirms is written in the sign-in's transaction only while the user still holds what it held and no other user holds it, and a write not made leaves the transaction to commit", run: testVerifyUserEmailIfHeldIn},
		{name: "an address a mail link confirms is written with the link's use in one transaction, replacing what the account held, and the confirmation answers what the account held before; a link used again writes nothing", run: testConfirmAddressByLink},
		{name: "a confirmation by link that is refused (by the caller's rule on what the account holds, an address another account holds in any case, an account that is gone) writes nothing and leaves the link standing", run: testConfirmAddressByLinkRefused},
		{name: "where the usernames are the addresses, a confirmation by link renames the account and its live session and says so whenever the username changed in any byte, and an address that is another account's username writes nothing", run: testConfirmAddressByLinkUsernameIsEmail},
		{name: "two links for one account followed at once confirm one address: the other is asked its rule on what the first wrote", run: testConfirmAddressByLinkRace},
		{name: "an address is matched by the case of its ASCII letters alone", run: testAddressFold},
		{name: "a username that is an address another account holds, confirmed or not, in any case of its ASCII letters, is refused by every write of a username: in its own sentence by an operator's writes, as the username's conflict inside a sign-in's transaction, and nothing is written", run: testUsernameHeldAsEmailRefused},
		{name: "an address that is another account's username is refused by every write of an address: in its own sentence by an operator's writes, as an address another account holds by a confirmation, as the address's conflict inside a transaction, and nothing written by a claim or a sign-in code's write", run: testEmailHeldAsUsernameRefused},
		{name: "an account whose username is its own address passes every write of its username and its address, and a new one under an address another account holds is refused as that address is", run: testOwnAddressAsUsername},
		{name: "a pair stored before the rule keeps working: the account that holds the other's username as its address puts it on again, confirms it and claims it, and the account named by it is renamed in another case", run: testPairStoredBeforeTheRule},
		{name: "a store whose usernames are the addresses, and one that keeps no addresses, answer every write as before", run: testCrossingUnaskedElsewhere},
		{name: "a username with an @ in it is matched as an address is, by the case of its ASCII letters alone, and any other without regard to case or to how its letters are composed", run: testUsernameFold},
		{name: "a sign-in refused or held before the acceptance leaves the invitation standing, nothing consumed and nothing granted", run: testInvitationKeptOnRefusal},
		{name: "a method's verified address is claimed for a user without one, once, and never over another user's", run: testClaimVerifiedEmail},
		{name: "a person's name is stored without the space around it, replaced or taken off by hand, and claimed only for a user who holds none", run: testUserName},
		{name: "the look a person chose is kept as a whole, a half it does not name taken off, and a scheme that is not light, dark or device refused", run: testUserLook},
		{name: "an account, a session, a sign-in identity, a token, a device code or a mailed link the store does not hold is not found in one plain sentence that carries none of what was asked for", run: testNotFoundInWords},
		{name: "a sign-in identity that is linked already is refused as a conflict in one plain sentence that carries neither the directory's connection nor the subject", run: testConflictsInWords},
		{name: "where the username is the address, the database derives the address, a rename is refused and a verified address renames the user", run: testUsernameIsEmail},
		{name: "a mail link is read back by its token hash with everything it carried", run: testMailLinkRoundTrip},
		{name: "a mail link is consumed once, by token or by id, and listed while it stands", run: testMailLinkConsumedOnce},
		{name: "a mail link whose message could not be mailed is ended and says so, once, and no other end says it", run: testMailLinkMailFailed},
		{name: "a mail link taken back is consumed and marked withdrawn at one time, once, and no other end marks it", run: testMailLinkWithdrawn},
		{name: "an expired mail link is neither read, consumed nor listed", run: testMailLinkExpired},
		{name: "an address's live links of a kind are read by the address, its capitals folded, oldest first", run: testMailLinksByEmail},
		{name: "a verification link goes with its user", run: testMailLinkCascade},
		{name: "a sign-in that carries an invitation accepts it in the resolution's transaction: consumed, the address set, the hook's writes committed with the user", run: testInvitationSignIn},
		{name: "an invitation that died is skipped through an open method and refuses through an invite-only one, provisioning nothing", run: testInvitationDead},
		{name: "a stranger from a directory a tenant declares with a default seat is provisioned and seated with it before the policy decides; a tenant declaring it without a seat gives nothing; a second sign-in hands the hook the seat again", run: testDirectoryDefaultSeat},
		{name: "a stranger from a directory a tenant declares with no default seat is refused with invitation_only and nothing is written, whatever the registration's rule; a user created ahead in the tenant links, and signing in again through the link calls no seat hook; an invitation is the way past, and a dead one refuses with invitation_expired", run: testDirectoryInvitationOnly},
		{name: "a directory no tenant declares falls to the registration's rule", run: testDirectoryUndeclared},
		{name: "a person whose account stands and who follows another tenant's invitation is linked at their first sign-in through their own organization's directory, the invitation accepted and the directory's default seat given in one transaction, and is not linked without the invitation; the second sign-in and the third each hand the hook the seat again; a personal account reads no declaration", run: testDirectorySeatAtFirstLink},
		{name: "a link a password confirms is a first sign-in through the directory and gives the default seat with the link; every later sign-in hands the hook the seat again, so a removed seat is given back; a link deleted and made again gives the seat again", run: testDirectorySeatAtConfirmedLink},
		{name: "a linked identity of a disabled account is refused and its directory's default seat is not handed to the hook", run: testDirectorySeatNotForDisabledLink},
		{name: "a disabled account whose identity the sign-in links for the first time through a directory whose tenant names a default seat is linked and refused, and the seat is not handed to the hook", run: testDirectorySeatNotForDisabledFirstLink},
		{name: "a link a password confirms for a disabled account is made and does not hand the hook the directory's default seat", run: testDirectorySeatNotForDisabledConfirmedLink},
		{name: "a linked sign-in that carries a live invitation naming the directory's default role in its tenant is given that role by the invitation and does not hand the hook the same seat", run: testDirectorySeatBeyondInvitationAtLink},
		{name: "a sign-in through one tenant's directory that reaches an account which signs in through another tenant's is refused with second_directory before any password is asked for: nothing is linked and nothing seated", run: testSecondDirectoryRefusedBeforeConfirmation},
		{name: "a confirmation asked for before the account signed in through another tenant's directory links nothing once it has: second_directory, nothing linked, nothing seated", run: testSecondDirectoryRefusedAtConfirmedLink},
		{name: "a registration's own trusted link of an identity from one tenant's directory to an account that signs in through another tenant's is refused with second_directory, and nothing is linked", run: testSecondDirectoryRefusedForRegistrationRule},
		{name: "a second directory no tenant declares, a second directory of the same tenant, a personal account and an application that reads no directories are each held for the password and linked by it", run: testSecondDirectoryNotRefused},
		{name: "a failing seat hook fails the transaction that links the user: no link, none of the hook's writes, at once and at a confirmed link alike", run: testDirectorySeatHookFailsAtLink},
		{name: "a default seat on an Auth with no seat hook fails the sign-in in its transaction: no user is created", run: testDirectorySeatHookMissing},
		{name: "a failing seat hook fails the transaction that provisions the user: no account, no link, none of the hook's writes; the next sign-in is provisioned and seated", run: testDirectorySeatHookFails},
		{name: "a failing invitation hook fails the transaction that consumes the invitation: the invitation stands, a stranger is not provisioned, the hook's writes are not committed, and the next attempt accepts it", run: testInvitationHookFails},
		{name: "an invitation hook's committed function runs exactly once, after the commit and before the policy decides", run: testInvitationHookCommitted},
		{name: "a sign-up with a password through an invitation makes its account in the transaction that consumes the invitation and runs the acceptor: made and accepted together, or neither, when the invitation is dead or another account holds the address or the username", run: testInvitedSignUp},
		{name: "a failing invitation hook fails the transaction that would make the account of a sign-up through the invitation: no account, and the invitation stands", run: testInvitedSignUpHookFails},
		{name: "an account to make goes only with a password sign-in that entered the code mailed for the invitation it carries, under the request's id and with the invited address confirmed: anything else is an error that writes nothing", run: testInvitedSignUpMisused},
		{name: "a password sign-in accepts the invitation it carries only by the code mailed to the invited address, in a transaction of its own, and an acceptance by hand only for the address the account holds confirmed", run: testInvitationAcceptedByHand},
		{name: "an invitation is read back with the place its roles are held in, one tenant, every tenant or the global surface, by its token hash and in the listing of the live ones", run: testInvitationPlaceRoundTrip},
		{name: "an invitation that makes a tenant is read back with the tenant it carries, by its token hash and in the listing of the live ones", run: testTenantInvitationRoundTrip},
		{name: "an invitation that makes a tenant hands its acceptor the tenant and how the person signed in, through a directory, by password and by hand, in the transaction that consumes it", run: testTenantInvitationAccepted},
		{name: "an invitation whose tenant is directory only is refused a password, a personal account and a session that came through neither, and nothing is written: no account, no link, and the invitation stands", run: testTenantInvitationDirectoryOnly},
		{name: "an acceptor that refuses to make the tenant ends the sign-in on its refusal: no account, no link, none of its writes, and the invitation stands for the next attempt", run: testTenantInvitationRefusedByAcceptor},
		{name: "a token is read back by its hash with everything it carried, and a user's live tokens are listed newest first", run: testTokenRoundTrip},
		{name: "a token is touched at the database's time, revoked once by its user alone, its family with it, and every token of a user at once", run: testTokenTouchAndRevoke},
		{name: "an expired token is neither read, listed, touched nor revoked", run: testTokenExpired},
		{name: "a refresh exchange rotates the token in its family, and a rotated token presented again revokes the family", run: testRefreshExchange},
		{name: "a device code is pending until approved or denied, holds the client to its interval, and is redeemed once for the approver's tokens", run: testDeviceCodeLifecycle},
		{name: "a user's tokens and device codes go with the user", run: testTokensCascade},
		{name: "a factor code is read back by its pending sign-in while it is live, the newest standing alone, and a new code consumes the earlier one", run: testFactorCodeRoundTrip},
		{name: "a factor code counts the guesses made at it and is consumed once; a dead code is neither read, counted nor consumed", run: testFactorCodeAttemptsAndConsume},
		{name: "attempts counted against a factor code at once are each counted and answered their own count", run: testFactorCodeAttemptsAtOnce},
		{name: "of factor codes inserted at once for one pending sign-in, one stands and every other is consumed", run: testFactorCodesInsertedAtOnce},
		{name: "taking a user's address off ends the live factor codes of the user's pending sign-ins and no other user's", run: testAddressTakenOffEndsCodes},
		{name: "a trusted device is read back by its token hash while it is live, touched at the database's time, revoked once by its token and all at once by its user", run: testTrustedDeviceLifecycle},
		{name: "a trusted device is found and counted only while it was remembered after the cut a read is given, and one past its end date however early the cut", run: testTrustedDeviceRememberedAfter},
		{name: "a factor code goes with its pending sign-in and a trusted device with its user", run: testFactorsCascade},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tt.run(t.Context(), t, h)
		})
	}
}

// newInsertSession is a fresh session row for username. Its times are the driver's.
func newInsertSession(username string) *dbtype.InsertSession {
	return &dbtype.InsertSession{Username: username}
}

// createUser creates a user, with a password hash when withPassword.
func createUser(ctx context.Context, t *testing.T, d AuthDriver, username string) *dbtype.SessionUser {
	t.Helper()

	user, err := d.CreateUser(ctx, &dbtype.InsertSessionUser{Username: username}, nil)
	if err != nil {
		t.Fatalf("CreateUser(%q) error = %v", username, err)
	}

	return user
}

func mustSession(ctx context.Context, t *testing.T, d AuthDriver, id impulse.UUID) *dbtype.SessionData {
	t.Helper()

	sess, err := d.Session(ctx, id)
	if err != nil {
		t.Fatalf("Session() error = %v", err)
	}

	return sess
}

// eventsOpts compares auth events, nil and empty slices alike. Times are compared
// exactly: an event's time is the database's, read with the session, or a caller's,
// stored as given.
var eventsOpts = cmp.Options{cmpopts.EquateEmpty()}

func testWithoutAuthSet(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, WithoutAuth, AuthConfig{Impersonation: true})
	user := createUser(ctx, t, in.Driver, "user@example.com")

	req := &sessioninfo.NewSessionRequest{
		Reason: sessioninfo.ReasonLogin, Username: user.Username, UserID: user.ID,
		Identity: &sessioninfo.Identity{Method: sessioninfo.MethodPassword, Subject: user.ID.String()},
	}
	id, err := in.Driver.InsertSession(ctx, newInsertSession(user.Username), req)
	if err != nil {
		t.Fatalf("InsertSession() without the auth set error = %v", err)
	}
	impID, err := in.Driver.InsertImpersonatedSession(ctx, newInsertSession(user.Username),
		&sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonImpersonation, Username: user.Username, UserID: user.ID},
		&dbtype.InsertImpersonation{ActorUsername: "actor", PrincipalKind: dbtype.PrincipalKindUser, PrincipalUserID: strPtr(user.Username), ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatalf("InsertImpersonatedSession() without the auth set error = %v", err)
	}

	for _, sid := range []impulse.UUID{id, impID} {
		sess := mustSession(ctx, t, in.Driver, sid)
		if sess.UserID.Valid || sess.AuthenticatedAt != nil || len(sess.AuthEvents) != 0 {
			t.Errorf("Session() = UserID %v, AuthenticatedAt %v, AuthEvents %v; want none on a driver without the auth schema", sess.UserID, sess.AuthenticatedAt, sess.AuthEvents)
		}
	}
}

func testSessionUserColumns(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true})
	user := createUser(ctx, t, in.Driver, "user@example.com")

	tests := []struct {
		name              string
		req               *sessioninfo.NewSessionRequest
		wantUserID        impulse.NullUUID
		wantAuthenticated bool
	}{
		{
			name:              "a login records the user and when it authenticated",
			req:               &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonLogin, Username: user.Username, UserID: user.ID},
			wantUserID:        impulse.NullUUIDFromUUID(user.ID),
			wantAuthenticated: true,
		},
		{
			name: "a preauth stepping stone has no user and authenticated nothing",
			req:  &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonPreauth, Username: "stepping-stone"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id, err := in.Driver.InsertSession(ctx, newInsertSession(tt.req.Username), tt.req)
			if err != nil {
				t.Fatalf("InsertSession() error = %v", err)
			}

			sess := mustSession(ctx, t, in.Driver, id)
			if sess.UserID != tt.wantUserID {
				t.Errorf("Session().UserID = %v, want %v", sess.UserID, tt.wantUserID)
			}
			if got := sess.AuthenticatedAt != nil; got != tt.wantAuthenticated {
				t.Fatalf("Session().AuthenticatedAt = %v, want set %v", sess.AuthenticatedAt, tt.wantAuthenticated)
			}
			if tt.wantAuthenticated {
				assertSameTime(t, "Session().AuthenticatedAt", *sess.AuthenticatedAt, sess.CreatedAt)
			}
			if len(sess.AuthEvents) != 0 {
				t.Errorf("Session().AuthEvents = %v, want none without an auth events table", sess.AuthEvents)
			}
		})
	}
}

func testInitialAuthEvent(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true, AuthEvents: true})
	user := createUser(ctx, t, in.Driver, "events@example.com")

	tests := []struct {
		name       string
		identity   *sessioninfo.Identity
		wantEvents []sessioninfo.AuthEvent
	}{
		{
			name:     "a password sign-in records the password method",
			identity: &sessioninfo.Identity{Method: sessioninfo.MethodPassword, Subject: user.ID.String(), IDPAMR: []string{"pwd"}},
			wantEvents: []sessioninfo.AuthEvent{
				{Method: sessioninfo.MethodPassword, IDPAMR: []string{"pwd"}},
			},
		},
		{
			name: "a session without an identity records no event",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id, err := in.Driver.InsertSession(ctx, newInsertSession(user.Username), &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonLogin, Username: user.Username, UserID: user.ID, Identity: tt.identity})
			if err != nil {
				t.Fatalf("InsertSession() error = %v", err)
			}

			sess := mustSession(ctx, t, in.Driver, id)
			for i := range tt.wantEvents {
				tt.wantEvents[i].At = sess.CreatedAt
			}
			if diff := cmp.Diff(tt.wantEvents, sess.AuthEvents, eventsOpts); diff != "" {
				t.Errorf("Session().AuthEvents mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func testInitialAuthEvents(ctx context.Context, t *testing.T, h *AuthHarness) {
	signedInAt := time.Now().Add(-time.Hour).Truncate(time.Second)

	tests := []struct {
		name       string
		cfg        AuthConfig
		identity   func(user *dbtype.SessionUser) *sessioninfo.Identity
		events     []sessioninfo.AuthEvent
		wantEvents []sessioninfo.AuthEvent
	}{
		{
			name: "a step-up completion records the sign-in and the step-up, keeping the sign-in's time",
			cfg:  AuthConfig{Auth: true, AuthEvents: true},
			identity: func(user *dbtype.SessionUser) *sessioninfo.Identity {
				return &sessioninfo.Identity{Method: sessioninfo.MethodPassword, Subject: user.ID.String()}
			},
			events: []sessioninfo.AuthEvent{
				{Method: sessioninfo.MethodPassword, At: signedInAt},
				{Method: "email-otp"},
			},
			wantEvents: []sessioninfo.AuthEvent{
				{Method: sessioninfo.MethodPassword, At: signedInAt},
				{Method: "email-otp"},
			},
		},
		{
			name: "an identity resolved in the session transaction records the events it carries",
			cfg:  AuthConfig{Auth: true, AuthEvents: true},
			identity: func(user *dbtype.SessionUser) *sessioninfo.Identity {
				return &sessioninfo.Identity{Method: sessioninfo.MethodPassword, Subject: user.ID.String()}
			},
			events: []sessioninfo.AuthEvent{
				{Method: sessioninfo.MethodPassword},
				{Method: sessioninfo.MethodLinkConfirmation},
				{Method: "email-otp", IDPAMR: []string{"otp"}},
			},
			wantEvents: []sessioninfo.AuthEvent{
				{Method: sessioninfo.MethodPassword},
				{Method: sessioninfo.MethodLinkConfirmation},
				{Method: "email-otp", IDPAMR: []string{"otp"}},
			},
		},
		{
			name:   "a session started by the application records the events it was given, with no identity",
			cfg:    AuthConfig{Auth: true, AuthEvents: true},
			events: []sessioninfo.AuthEvent{{Method: "magic-link", Connection: "app"}},
			wantEvents: []sessioninfo.AuthEvent{
				{Method: "magic-link", Connection: "app"},
			},
		},
	}
	for i := range tests {
		tt := &tests[i]
		t.Run(tt.name, func(t *testing.T) {
			in := h.New(ctx, t, Auth, tt.cfg)
			user := createUser(ctx, t, in.Driver, "steps@example.com")

			req := &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonStepUp, Username: user.Username, UserID: user.ID, AuthEvents: tt.events}
			if tt.identity != nil {
				req.Identity = tt.identity(user)
			}
			id, err := in.Driver.InsertSession(ctx, newInsertSession(user.Username), req)
			if err != nil {
				t.Fatalf("InsertSession() error = %v", err)
			}

			// An event without a time takes the session's creation time; one with a
			// time keeps it.
			sess := mustSession(ctx, t, in.Driver, id)
			for i := range tt.wantEvents {
				if tt.wantEvents[i].At.IsZero() {
					tt.wantEvents[i].At = sess.CreatedAt
				}
			}
			if diff := cmp.Diff(tt.wantEvents, sess.AuthEvents, eventsOpts); diff != "" {
				t.Errorf("Session().AuthEvents mismatch (-want +got):\n%s", diff)
			}
			if got := h.CountAuthEvents(ctx, t, in.Raw, id); got != len(tt.wantEvents) {
				t.Errorf("auth event rows = %d, want %d", got, len(tt.wantEvents))
			}
		})
	}
}

func testImpersonatedSessionUser(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true, AuthEvents: true, Impersonation: true})
	user := createUser(ctx, t, in.Driver, "bob@example.com")

	tests := []struct {
		name       string
		principal  accesstypes.Principal
		userID     impulse.UUID
		wantUserID impulse.NullUUID
	}{
		{
			name:       "a user principal's session belongs to the impersonated user",
			principal:  accesstypes.UserPrincipal(accesstypes.User(user.ID.String())),
			userID:     user.ID,
			wantUserID: impulse.NullUUIDFromUUID(user.ID),
		},
		{
			name:      "a role principal's session belongs to no user",
			principal: accesstypes.RolePrincipal(accesstypes.Role("Viewer")),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			imp := dbtype.NewInsertImpersonation(&sessioninfo.Impersonation{Actor: "alice@example.com", Principal: tt.principal, ExpiresAt: time.Now().Add(time.Hour)})
			id, err := in.Driver.InsertImpersonatedSession(ctx, newInsertSession(user.Username), &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonImpersonation, Username: user.Username, UserID: tt.userID}, imp)
			if err != nil {
				t.Fatalf("InsertImpersonatedSession() error = %v", err)
			}

			sess := mustSession(ctx, t, in.Driver, id)
			if sess.UserID != tt.wantUserID {
				t.Errorf("Session().UserID = %v, want %v", sess.UserID, tt.wantUserID)
			}
			want := []sessioninfo.AuthEvent{{Method: sessioninfo.MethodImpersonation, Connection: "alice@example.com", At: sess.CreatedAt}}
			if diff := cmp.Diff(want, sess.AuthEvents, eventsOpts); diff != "" {
				t.Errorf("Session().AuthEvents mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func testAuthEventsCascade(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true, AuthEvents: true})
	user := createUser(ctx, t, in.Driver, "cascade@example.com")

	id, err := in.Driver.InsertSession(ctx, newInsertSession(user.Username), &sessioninfo.NewSessionRequest{
		Reason: sessioninfo.ReasonLogin, Username: user.Username, UserID: user.ID,
		Identity: &sessioninfo.Identity{Method: sessioninfo.MethodPassword, Subject: user.ID.String()},
	})
	if err != nil {
		t.Fatalf("InsertSession() error = %v", err)
	}
	if got := h.CountAuthEvents(ctx, t, in.Raw, id); got != 1 {
		t.Fatalf("auth events after sign-in = %d, want 1", got)
	}

	h.DeleteSession(ctx, t, in.Raw, id)

	if got := h.CountAuthEvents(ctx, t, in.Raw, id); got != 0 {
		t.Errorf("auth events after the session row is deleted = %d, want 0", got)
	}
}
