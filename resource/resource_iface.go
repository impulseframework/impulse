package resource

import (
	"context"
	"iter"

	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/eventsource"
	"github.com/impulseframework/impulse/session/signin"
	"github.com/impulseframework/impulse/spxscan/spxapi"
)

// UserPermissions is the permission surface a request's decoders consume: the
// checks, the frontend's advisory enumerations, the identity a row
// condition's subject binds to, and the session's reach into the
// application's tenants. SessionPermissions composes it per request from the
// session's principal, the application's checker for that principal, the
// application's tenant roster and its tenant declarations; applications hand
// the composed value to the PatchSet and QuerySet types, which enforce
// permissions through it.
type UserPermissions interface {
	UserPermissionChecker

	// Domains lists the domains where the user holds at least one grant and
	// that the session reaches, sorted — the payload the generated
	// user-domains endpoint serves and the tenant picker's question: the
	// application's tenant roster filtered by HasGrants and by Reaches, so a
	// domain listed here is exactly a domain whose routes answer the user
	// with ordinary 403s rather than concealed tenancy's 404; the picker and
	// the guard can never disagree. Never nil: an application without
	// tenants lists none.
	Domains(ctx context.Context) ([]accesstypes.Domain, error)

	// Reaches reports whether the session may enter domain. A tenant that is
	// disabled (signin.TenantDeclaration.Disabled) is entered by a session whose
	// actor is a super administrator and by no other. Any other tenant is entered
	// when the tenant's declaration (TenantDeclarations) admits the way the session
	// was established, its sign-in's method and connection; or the session's
	// actor is a super administrator, who holds the Super Administrator role
	// and enters every tenant; or the tenant is directory only and the
	// session is its own administrator's, established with a password and
	// carrying a second factor. Nobody else is exempt from a tenant's sign-in
	// settings. What the settings alone say of the session, whether or not the
	// tenant is disabled, is AdmitsSession's answer. It is the generated domain guard's
	// question before the foothold, and the attenuation behind every other
	// answer: in a tenant the session does not reach it holds nothing —
	// every check Denied, an empty digest, no foothold. Whether domain is a
	// tenant at all is the roster's question (TenantRoster.Has), which the
	// guard asks first. A session composed without declarations reaches
	// every domain.
	Reaches(ctx context.Context, domain accesstypes.Domain) (bool, error)

	// HeldDomains lists every tenant the session's person holds: the domains of
	// the application's roster where the person holds at least one grant,
	// sorted; never nil. It answers a question about the person, where Domains
	// answers one about the session: Domains leaves out a tenant the session's
	// permission mask leaves nothing of, a tenant that is closed to the way the
	// session signed in and a tenant that is disabled (UnavailableDomains), and the
	// person holds all three. A rule
	// that counts a person's tenants asks here, so that no mask a session runs
	// under makes a tenant not theirs: the generated create-your-tenant route
	// does, for its rule that a person creates one tenant. In a session that
	// acts as a person, the person is the one acted as, whose grants the
	// session runs with. In a session that runs with a role's grants, the
	// person is the real person behind it and the list is theirs, never the
	// role's; a session that acts as a role the application runs no sessions
	// as is refused the answer.
	//
	// It is a method of the interface so that every permissions value answers
	// it: one an application wraps or writes itself cannot leave the question to
	// the masked list. A type that embeds the composed value passes the call
	// through by promotion; one that implements the interface itself answers
	// from the person's grants before any mask, never from Domains.
	HeldDomains(ctx context.Context) ([]accesstypes.Domain, error)
}

// UserPermissionChecker is what an application's per-request accessor for a
// user principal hands SessionPermissions: UserPermissions without Domains,
// since a checker holds no tenant list — the roster is the application's,
// and SessionPermissions filters it by HasGrants.
//
// The canonical implementation is the access package's request-bound checker
// (Client.ForUser), which satisfies this interface structurally — neither
// package imports the other.
type UserPermissionChecker interface {
	// Check returns the Decision for perm on each of resources within scope.
	//
	// env is the request's decision context, sampled once at decode; the check
	// folds environment-referencing conditions against it and fails loudly
	// (error, never a silent allow or deny) when a referenced attribute is
	// absent.
	//
	// The returned Decisions must carry an entry for every resource passed. A
	// resource absent from the map reads as the zero Decision — Denied — so a
	// short implementation fails closed, never open. Implementations must not
	// short-circuit on the first denial.
	//
	// Snapshot pinning: a single Check call must evaluate every resource against one
	// consistent authorization snapshot — a concurrent grant or revocation must affect
	// all of the call's results or none of them. Distinct calls may observe different
	// snapshots; callers must not assume pinning across calls.
	Check(ctx context.Context, env accesstypes.Environment, scope accesstypes.Scope, perm accesstypes.Permission, resources ...accesstypes.Resource) (accesstypes.Decisions, error)

	// PermissionDigest returns the user's structural grant enumeration within
	// scope — the payload the generated permission-digest endpoint serves.
	// Advisory UI material only, never consulted for enforcement: denied
	// targets are absent (fail closed) and nothing folds, so a payload is
	// stable for the life of a policy snapshot.
	PermissionDigest(ctx context.Context, scope accesstypes.Scope) (accesstypes.PermissionDigest, error)

	// HasGrants reports whether the user holds at least one grant in scope —
	// the foothold concealed tenancy's visibility check asks, and the
	// predicate the tenant picker filters the application's roster by. A
	// membership that resolves to no grants is not a foothold; a membership
	// held in every tenant domain is a foothold in each.
	HasGrants(ctx context.Context, scope accesstypes.Scope) (bool, error)

	User() accesstypes.User
}

// SessionUserChecker is the checker SessionPermissions takes for a person: a
// UserPermissionChecker that also says whether the person is a super
// administrator. The session's reach into a tenant asks it of the session's
// actor, so the answer is the real person's behind an impersonated session.
//
// The canonical implementation is the access package's request-bound checker
// (Client.ForUser), which satisfies this interface structurally.
type SessionUserChecker interface {
	UserPermissionChecker

	// SuperAdministrator reports whether the user holds the Super
	// Administrator role (accesstypes.SuperAdministrator), the role the
	// framework defines in every auth: its holder enters every tenant,
	// whatever the tenant's sign-in settings say. Holding another role in the
	// global partition, or a role in every tenant, is not it.
	SuperAdministrator(ctx context.Context) (bool, error)

	// AdministersTenant reports whether the user administers the tenant: they
	// hold one of the roles the application names as a tenant's
	// administrator's in the tenant itself, inside its period, by a membership
	// of their own in the tenant's domain or through a group kept in that
	// tenant. A role held in every tenant, or through a group kept for the
	// whole application, is not it. A tenant that admits its people through
	// its directory only still admits its own administrators with a password
	// and a second factor (signin.TenantDeclaration.AdmitsAdministrator).
	AdministersTenant(ctx context.Context, domain accesstypes.Domain) (bool, error)

	// Auth names the auth whose permission engine the checker answers from, as
	// the engine was opened (the access package's Client.Auth), empty for an
	// engine opened under no auth's name. SessionPermissions holds it to the auth
	// a bound request came through.
	Auth() string
}

// RolePermissions is the permission surface of a session that operates as a
// role principal: UserPermissionChecker without User(), because a role is not
// anyone. SessionPermissions completes it into the UserPermissions every
// decoder consumes by supplying the session's effective identity as User().
//
// The canonical implementation is the access package's request-bound role
// checker (Client.ForRole), which satisfies this interface structurally —
// neither package imports the other.
type RolePermissions interface {
	// Check returns the Decision for perm on each of resources within scope,
	// evaluated against the role's effective grants. See
	// UserPermissionChecker.Check for the contract every implementation owes:
	// an entry per resource, no short-circuit, one snapshot per call.
	Check(ctx context.Context, env accesstypes.Environment, scope accesstypes.Scope, perm accesstypes.Permission, resources ...accesstypes.Resource) (accesstypes.Decisions, error)

	// PermissionDigest returns the role's structural grant enumeration within
	// scope. See UserPermissionChecker.PermissionDigest.
	PermissionDigest(ctx context.Context, scope accesstypes.Scope) (accesstypes.PermissionDigest, error)

	// HasGrants reports whether the role holds at least one grant in scope.
	// See UserPermissionChecker.HasGrants.
	HasGrants(ctx context.Context, scope accesstypes.Scope) (bool, error)

	// Auth names the auth whose permission engine the checker answers from, as
	// the engine was opened (the access package's Client.Auth), empty for an
	// engine opened under no auth's name. SessionPermissions holds it to the auth
	// a bound request came through.
	Auth() string
}

// DomainRoster lists the application's tenant domains: the roster the tenant
// picker is filtered from. A tenanted application passes its TenantRoster's
// Domains, which has this signature and answers from the roster's set; an
// application without tenants passes nil to SessionPermissions, and its
// sessions list no domain.
type DomainRoster func(ctx context.Context) ([]accesstypes.Domain, error)

// TenantDeclarations reads what a tenant declares about who may enter it: the
// tenant's declaration (signin.TenantDeclaration) by domain, as the
// application keeps it, which SessionPermissions applies to each tenant the
// session holds a grant in. It answers nil for a tenant that declares
// nothing, which admits a password and refuses a sign-in through a directory,
// as the sign-in policy does (signin.TenantPolicy). An application that keeps
// no declarations passes nil to SessionPermissions, and every tenant admits
// every session.
type TenantDeclarations func(ctx context.Context, domain accesstypes.Domain) (*signin.TenantDeclaration, error)

// Client is an interface for the supported database Client's to implement. It is not intended
// for mocking since each database requires an implementation in this package.
type Client interface {
	// DBType is the application database's type: the placement its lists sort NULL
	// in, which a computed resource's handler follows (NewComputedQueryDecoder).
	DBType() DBType
	// FileStore returns the file store wired under name (WithFileStore for
	// DefaultStore, WithNamedFileStore for a named store's StoreNameFor), or nil when
	// none is: the generated upload frames and file routes read their store here, the
	// one wiring point, and the generated router refuses to start when a store the
	// package uses is not wired (RequireFileStores). The Postgres client holds none.
	FileStore(name StoreName) FileStore
	ReadOnlyTransaction() ReadOnlyTransactionCloser
	ReadOnlyTransaction
	Executor
}

// ReadWriteTransaction is an interface that represents a database transaction that can be used for both reads and writes.
type ReadWriteTransaction interface {
	DBType() DBType
	ReadOnlyTransaction
	BufferMap(res PatchSetMetadata, patch map[string]any) error
	BufferStruct(res PatchSetMetadata) error

	// DataChangeEventIndex provides a sequence number for data change events on the same Resource inside the same transaction
	DataChangeEventIndex(res accesstypes.Resource, rowID string) int
}

// ReadOnlyTransaction is an interface that represents a database transaction that can be used for reads only.
type ReadOnlyTransaction interface {
	SpannerReadOnlyTransaction() spxapi.Querier
	PostgresReadOnlyTransaction() any
}

// ReadOnlyTransactionCloser is an interface that represents a database transaction that can be used for reads only
// and must be closed when it is no longer needed.
type ReadOnlyTransactionCloser interface {
	ReadOnlyTransaction
	Close()
}

// IsolationLevel is the isolation level a read-write transaction of the client is opened
// at (Executor.ExecuteFuncWith).
type IsolationLevel int

const (
	// Serializable is the level of ExecuteFunc, and of every transaction the library runs
	// unless its caller names another: Spanner serializes what the transaction reads with
	// what other transactions write at the same moment, so a rule the transaction decides
	// by reading before it writes holds, and every row it reads stays locked against other
	// writers until it commits. It is the zero value, and a level that is neither of the
	// two runs as it.
	Serializable IsolationLevel = iota
	// RepeatableRead is the level for a transaction that only deletes: a remove of a
	// delete that takes the rows under a record. Its reads see the database as it stood at
	// one moment and lock nothing, so no other writer waits for it; Spanner aborts it only
	// where another transaction wrote a row it writes, and a foreign key still refuses a
	// commit that would leave a row naming a deleted one. A rule decided by reading before
	// writing does not hold at this level against a transaction that writes at the same
	// moment: a transaction that reads and then writes on what it read stays serializable.
	RepeatableRead
)

// Executor interface exposes ability to run a function inside a transaction.
type Executor interface {
	ExecuteFunc(ctx context.Context, f func(ctx context.Context, txn ReadWriteTransaction) error) error
	// ExecuteFuncWith is ExecuteFunc with the transaction opened at the isolation level
	// given. Everything f does runs at that level. A delete in f that brings a token
	// (PatchSet.DeleteWithToken) which does not hold ends the transaction without a
	// commit, and f is then run by AskDeleteFunc: the person is asked again. f must start
	// each run from nothing, as it must for ExecuteFunc.
	ExecuteFuncWith(ctx context.Context, level IsolationLevel, f func(ctx context.Context, txn ReadWriteTransaction) error) error
	// AskDeleteFunc runs a request that holds a delete which asks first: the delete of a
	// record that may have rows under it, sent without the token its question gave. f is
	// first run on a question transaction: every read made through it goes to one
	// read-only transaction, which reads the database as it stood at one moment and locks
	// nothing; nothing buffered through it is written; and of the patches f buffers only a
	// delete that asks first is run (PatchSet.Buffer does nothing there for any other). An
	// error f returns there, a refusal or the question a person is asked first, is the
	// answer, and no read-write transaction was opened. Where f returns none, nothing was
	// asked, and f is run again as ExecuteFunc runs it: the delete then reads and checks
	// inside its own transaction. f must start each run from nothing, as it must for
	// ExecuteFunc, which runs it again when Spanner aborts the transaction.
	AskDeleteFunc(ctx context.Context, f func(ctx context.Context, txn ReadWriteTransaction) error) error
}

// Reader is an interface that wraps methods for reading resources from a database.
// Read and List return each row wrapped in the Row envelope, which carries the row
// data alongside per-row metadata.
type Reader[Resource Resourcer] interface {
	DBType() DBType
	Read(ctx context.Context, stmt *Statement) (*Row[Resource], error)
	List(ctx context.Context, stmt *Statement) iter.Seq2[*Row[Resource], error]
	// Count runs a statement whose single row and column is a count and returns it.
	Count(ctx context.Context, stmt *Statement) (int64, error)
}

// PatchSetMetadata is an interface that all PatchSet types must implement to allow their mutations to be buffered
type PatchSetMetadata interface {
	PatchType() PatchType
	PrimaryKey() KeySet
	Resource() accesstypes.Resource
}

// Buffer is an interface for types that can buffer their mutations
// into a transaction. This is used for batching operations.
type Buffer interface {
	Buffer(ctx context.Context, txn ReadWriteTransaction, eventSource ...eventsource.EventSource) error
}
