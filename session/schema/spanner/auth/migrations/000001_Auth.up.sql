-- Auth schema for Auth sessions (multi-method sessions).
-- Applies on top of the base set (Sessions, SessionUsers). An application whose tables
-- are named per auth group applies it under its own names.
--
-- A session names its user (UserId, null only for a role-principal impersonation) and is
-- not held to it by a foreign key: a deleted user's sessions are ended in code, and their
-- rows stay until the timed removal takes them. Deleting the user deletes its identity
-- links, and a session's auth events go with the session's row.
-- ProviderSessionId is the identity provider's session id when the method reports one,
-- for front-channel logout, and ProviderSessionIssuer the issuer it belongs to: a
-- provider's session id is unique only within its issuer, so a logout matches both.
-- They are nullable on every Auth sessions table so that a method added later needs
-- no DDL.
-- Browser is the name of the browser a session was signed in from ("Chrome on Android"),
-- worked out from the request's User-Agent header when the session is made, null where
-- it was not recognized. It tells a person's sessions apart on their account page and
-- decides nothing.
--
-- The driver writes every column that records when something happened with the
-- database's commit time (spanner.CommitTimestamp in a mutation,
-- PENDING_COMMIT_TIMESTAMP() in DML), never with the application's clock, so a host
-- clock that runs ahead of Spanner's cannot be refused as a timestamp in the future.
-- Such a write needs allow_commit_timestamp on the column: without it the driver's
-- writes fail. ExpiresAt is the caller's deadline, written as given, and stays a plain
-- TIMESTAMP.

ALTER TABLE Sessions ADD COLUMN UserId STRING(36);
ALTER TABLE Sessions ADD COLUMN AuthenticatedAt TIMESTAMP OPTIONS (allow_commit_timestamp = true);
ALTER TABLE Sessions ADD COLUMN ProviderSessionId STRING(MAX);
ALTER TABLE Sessions ADD COLUMN ProviderSessionIssuer STRING(MAX);
ALTER TABLE Sessions ADD COLUMN Browser STRING(MAX);

CREATE INDEX SessionsByUserId ON Sessions(UserId);
CREATE INDEX SessionsByProviderSessionId ON Sessions(ProviderSessionId);

-- The sessions in the order a list of them is read in, the most recently used first,
-- with the columns such a list shows, so a page of the sessions is read from the index
-- alone and stops at the page. The activity update writes it.
CREATE INDEX SessionsByUpdatedAt ON Sessions(UpdatedAt DESC) STORING (Username, Expired, UserId, AuthenticatedAt, Browser, CreatedAt);

-- The email address on a user, in two states. Email is the address as the person gave
-- it, NormalizedEmail the form uniqueness and lookups use (the address with its ASCII
-- capital letters lowercased and every other character as written, which is how the
-- library compares two addresses), and EmailVerifiedAt the database's time at which the
-- person proved they read the mailbox by following a link sent to it; null while the
-- address is unverified. An address is trusted for nothing
-- until it is verified: code that sends a link may use an unverified address, code that
-- relies on one (linking a social identity, a recovery) requires the time. An
-- administrator may put an address on a user by hand, unverified, which reserves it:
-- uniqueness holds among every address held, verified or not. No address is required.
--
-- An application whose usernames are email addresses declares the two as one value
-- instead, generated from the username by the database so they cannot diverge; the
-- README's "Users and their email address" gives that DDL in place of the first two
-- statements here.
ALTER TABLE SessionUsers ADD COLUMN Email STRING(MAX);
-- LOWER over BYTES treats its argument as ASCII and leaves every byte above 127 as it
-- is, so it folds nothing but the ASCII letters.
ALTER TABLE SessionUsers ADD COLUMN NormalizedEmail STRING(MAX) AS (CAST(LOWER(CAST(Email AS BYTES)) AS STRING)) STORED;
ALTER TABLE SessionUsers ADD COLUMN EmailVerifiedAt TIMESTAMP OPTIONS (allow_commit_timestamp = true);
CREATE UNIQUE NULL_FILTERED INDEX SessionUsersByNormalizedEmail ON SessionUsers(NormalizedEmail);

-- A person's name, as people read it ("Gale Reyes"). It identifies nobody: the
-- username does. Null on a user for none.
--
-- On a user it is what a directory asserted at a sign-in, what the inviter typed, or
-- what the person wrote themselves: a sign-in fills it only where the user holds none,
-- so the person's own change stands. A pending sign-in carries the name its identity
-- asserted, with the identity's other attributes, and an invitation the name its
-- sender gave the person.
ALTER TABLE SessionUsers ADD COLUMN Name STRING(MAX);

-- The look a person chose for the application's pages: light, dark or as their device is
-- set ('device') (LookScheme), and one of the palettes the application offers, by the id
-- the application gives it (LookPalette). Null for none chosen. The person's own pages
-- write it and nothing else does, so it follows the person to every browser they sign in
-- from.
ALTER TABLE SessionUsers ADD COLUMN LookScheme STRING(MAX);
ALTER TABLE SessionUsers ADD COLUMN LookPalette STRING(MAX);
ALTER TABLE SessionUsers ADD CONSTRAINT CK_SessionUsersLookScheme CHECK (LookScheme IN ('light', 'dark', 'device'));

-- The username as written is unique. The index is in the order a list of people is read
-- in, by username, and carries the columns such a list shows and the normalized
-- username, by which the list reads until when a person's sign-in is locked, so a page
-- of people can be read from it alone.
CREATE UNIQUE INDEX SessionUsersByUsername ON SessionUsers(Username) STORING (Email, EmailVerifiedAt, Disabled, PasswordChangeRequired, CreatedAt, LastSignInAt, Name, NormalizedUsername);

CREATE TABLE SessionIdentities (
    Id          STRING(36) NOT NULL,
    UserId      STRING(36) NOT NULL,
    Method      STRING(MAX) NOT NULL,
    Connection  STRING(MAX) NOT NULL,
    Subject     STRING(MAX) NOT NULL,
    Tenant      STRING(MAX),
    EmailAtLink STRING(MAX),
    CreatedAt   TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    LastUsedAt  TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    CONSTRAINT CK_SessionIdentitiesId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
    CONSTRAINT FK_SessionIdentities_SessionUsers FOREIGN KEY (UserId) REFERENCES SessionUsers (Id) ON DELETE CASCADE,
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX SessionIdentitiesByKey ON SessionIdentities(Method, Connection, Subject);

-- A person's links by their person, with the columns a list of them shows, so a list
-- that reaches the links through their people reads the index and no row of the table.
CREATE INDEX SessionIdentitiesByUserId ON SessionIdentities(UserId) STORING (Method, Connection, Subject, Tenant, EmailAtLink, CreatedAt, LastUsedAt);

-- Not interleaved: an interleaved child's key must begin with the parent's key column
-- (Id), so the events reference their session through a cascading foreign key instead.
CREATE TABLE SessionAuthEvents (
    SessionId  STRING(36) NOT NULL,
    Seq        INT64 NOT NULL,
    Method     STRING(MAX) NOT NULL,
    Connection STRING(MAX),
    IdpAmr     ARRAY<STRING(MAX)>,
    OccurredAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    CONSTRAINT FK_SessionAuthEvents_Sessions FOREIGN KEY (SessionId) REFERENCES Sessions (Id) ON DELETE CASCADE,
) PRIMARY KEY (SessionId, Seq);

-- Pending sign-ins: a sign-in that waits for a password confirmation or the
-- application's MFA step, held server-side. The browser's pending cookie carries only an
-- opaque token; TokenHash is its SHA-256. A row is live until ExpiresAt or until a
-- completion, cancellation or replacement consumes it (ConsumedAt), once.
--
-- The proof of the password a pending sign-in rests on (PasswordProof): the SHA-256 of
-- the password hash the password was compared against, never the hash itself. Null for
-- a sign-in no password proved (a directory sign-in that waits for its confirmation or
-- its factor). A row that carries one is inserted only while its user still holds that
-- password, and completes only while they do: a password changed, reset or removed in
-- between leaves the pending sign-in nothing to complete.
CREATE TABLE SessionPendingSignIns (
    Id            STRING(36) NOT NULL,
    TokenHash     BYTES(32) NOT NULL,
    Step          STRING(16) NOT NULL,
    Registration  STRING(MAX) NOT NULL,
    Method        STRING(MAX) NOT NULL,
    Connection    STRING(MAX) NOT NULL,
    Subject       STRING(MAX) NOT NULL,
    Email         STRING(MAX) NOT NULL,
    EmailVerified BOOL NOT NULL,
    IdpAmr        ARRAY<STRING(MAX)>,
    Claims        BYTES(MAX),
    SignInName    STRING(MAX) NOT NULL,
    Guest         BOOL NOT NULL,
    Organization  STRING(MAX) NOT NULL,
    UserId        STRING(36),
    Username      STRING(MAX) NOT NULL,
    Tenant        STRING(MAX) NOT NULL,
    Events        BYTES(MAX) NOT NULL,
    RoleNames     ARRAY<STRING(MAX)>,
    Factors       ARRAY<STRING(MAX)>,
    ReturnUrl     STRING(MAX) NOT NULL,
    ProviderSessionId STRING(MAX),
    ProviderSessionIssuer STRING(MAX),
    CreatedAt     TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    ExpiresAt     TIMESTAMP NOT NULL,
    ConsumedAt    TIMESTAMP OPTIONS (allow_commit_timestamp = true),
    Name          STRING(MAX) NOT NULL,
    PasswordProof BYTES(32),
    CONSTRAINT CK_SessionPendingSignInsId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
    CONSTRAINT CK_SessionPendingSignInsStep CHECK (Step IN ('confirmation', 'mfa')),
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX SessionPendingSignInsByTokenHash ON SessionPendingSignIns(TokenHash);
CREATE INDEX SessionPendingSignInsByExpiresAt ON SessionPendingSignIns(ExpiresAt);

-- A pending sign-in's row is removed one day after it expired (ExpiresAt), consumed or
-- not, with the sign-in codes that reference it by their cascading foreign key.
ALTER TABLE SessionPendingSignIns ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 1 DAY));

-- Sign-in attempts: the failed password attempts on one name, known or not, within a
-- window, and the lock those failures earned. The row is keyed by the submitted name as
-- the users table normalizes usernames, never by the user row, so an unknown name is
-- counted exactly as a known one. Failures counts in the window ending at WindowEndsAt;
-- LockedUntil is set once Failures reached the limit, and the name is refused until
-- then. A success, an MFA completion or a password change deletes the row. UpdatedAt
-- takes the commit time; WindowEndsAt and LockedUntil are deadlines, written as given.
--
-- EndsAt is the moment a sign-in attempts row stops counting: the end of its window or
-- of its lock, whichever is later, worked out by the database. The row is removed one
-- day after it. A lock that still holds is never removed, however long it lasts, and
-- neither is a count the library keeps under a window of a hundred years.
CREATE TABLE SessionSignInAttempts (
    Name         STRING(MAX) NOT NULL,
    Failures     INT64 NOT NULL,
    WindowEndsAt TIMESTAMP NOT NULL,
    LockedUntil  TIMESTAMP,
    UpdatedAt    TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    EndsAt       TIMESTAMP AS (GREATEST(WindowEndsAt, IFNULL(LockedUntil, WindowEndsAt))) STORED,
) PRIMARY KEY (Name);

ALTER TABLE SessionSignInAttempts ADD ROW DELETION POLICY (OLDER_THAN(EndsAt, INTERVAL 1 DAY));

-- Mail links: the single-use links the library mails. A row is one link: an invitation
-- to an address, carrying the tenant and the roles its acceptance grants and who sent
-- it; the verification of an address a signed-in person adds (UserId names the account,
-- Email the address); a sign-up a person starts by giving their address; or the code a
-- signed-in person who has no password is mailed to choose their first one (UserId
-- names the account, and the row keeps the code's hash where a link keeps its token's);
-- the link that resets a password (UserId names the account, Email the confirmed
-- address it was mailed to); or the confirmation of an address an administrator set for
-- a person (UserId names the account, Email the new address).
-- The mail carries an opaque token and the row keeps its hash; the row is accepted only
-- while it is live, not expired and not consumed, and is consumed by a conditional
-- update so one link completes once. A revoked invitation is consumed by hand. A
-- verification link, a first-password code, a reset link and an address confirmation go
-- with their user. CreatedAt and ConsumedAt take the commit time; ExpiresAt is the
-- library's deadline, written as given.
--
-- The tenant an invitation makes. An invitation that brings an organization into the
-- application names no tenant and carries no roles: it carries the tenant its first
-- sign-in makes, as a JSON document. The document holds what people will call the
-- tenant (name), which the invitation page shows before the sign-in; whether the tenant
-- is entered through its directory only (directoryOnly), which holds the acceptance to
-- a sign-in through an organization's directory; and the application's own details of
-- the tenant (details), which the library stores, hands to the application's
-- acceptance hook and serves nowhere. Null on every other link.
--
-- The place an invitation's roles are held in. An invitation names one tenant
-- (TenantId), every tenant (EveryTenant), or neither, which is the application's global
-- surface. The acceptance gives each role in the place the row keeps and nowhere else,
-- whatever roles exist by then: an invitation for every tenant gives nothing in the
-- global surface, and one for the global surface gives nothing in every tenant. False on
-- every other link.
--
-- When a link's message could not be mailed. Such a link ends where the mail failed: it
-- is consumed, as a link that was followed or withdrawn is, and MailFailedAt takes the
-- same commit time, so a list of the links tells it from one that was used. Null on
-- every other link.
--
-- When a link was taken back. A link that is withdrawn (an administrator's Withdraw, a
-- newer link of its kind for the same account, a code ended after too many wrong
-- guesses) is consumed, as a link that was followed is, and WithdrawnAt takes the same
-- commit time, so a list of the links tells a withdrawal from an acceptance. Null on
-- every other link.
CREATE TABLE SessionMailLinks (
    Id         STRING(36) NOT NULL,
    TokenHash  BYTES(32) NOT NULL,
    Kind       STRING(16) NOT NULL,
    Email      STRING(MAX) NOT NULL,
    -- The address as a lookup by address compares it (its ASCII capital letters lowercased), which the database derives from Email, as on the users table.
    NormalizedEmail STRING(MAX) AS (CAST(LOWER(CAST(Email AS BYTES)) AS STRING)) STORED,
    UserId     STRING(36),
    TenantId   STRING(MAX),
    RoleNames  ARRAY<STRING(MAX)>,
    InvitedByUserId STRING(36),
    CreatedAt  TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    ExpiresAt  TIMESTAMP NOT NULL,
    ConsumedAt TIMESTAMP OPTIONS (allow_commit_timestamp = true),
    Name       STRING(MAX),
    NewTenant  STRING(MAX),
    EveryTenant BOOL NOT NULL DEFAULT (false),
    MailFailedAt TIMESTAMP OPTIONS (allow_commit_timestamp = true),
    WithdrawnAt TIMESTAMP OPTIONS (allow_commit_timestamp = true),
    CONSTRAINT CK_SessionMailLinksId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
    CONSTRAINT CK_SessionMailLinksKind CHECK (Kind IN ('invitation', 'verification', 'sign-up', 'first-password', 'password-reset', 'address-change')),
    CONSTRAINT FK_SessionMailLinks_SessionUsers FOREIGN KEY (UserId) REFERENCES SessionUsers (Id) ON DELETE CASCADE,
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX SessionMailLinksByTokenHash ON SessionMailLinks(TokenHash);
CREATE INDEX SessionMailLinksByKind ON SessionMailLinks(Kind, ConsumedAt, ExpiresAt);
-- A person's links of one kind are read through this index, by the address they were mailed to.
CREATE INDEX SessionMailLinksByNormalizedEmail ON SessionMailLinks(NormalizedEmail, Kind);

-- A tenant's links, newest first, with the columns a tenant's list of its invitations
-- shows: a page of that list reads its own rows from the index and nothing else. A link
-- that names no tenant is not in it.
-- It carries WithdrawnAt and MailFailedAt too: the list says what became of each
-- invitation, and reads the two for it.
CREATE NULL_FILTERED INDEX SessionMailLinksByTenantId ON SessionMailLinks(TenantId, Kind, CreatedAt DESC) STORING (Email, RoleNames, InvitedByUserId, ExpiresAt, ConsumedAt, Name, MailFailedAt, WithdrawnAt);

-- A mail link's row is removed 30 days after the link expired (ExpiresAt), used or not.
ALTER TABLE SessionMailLinks ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 30 DAY));

-- Tokens: the bearer credentials of the machine outlets. A row is one credential: an
-- application token a person issued to an application of their own, or the access or
-- refresh token of a device grant a command-line client obtained; the client holds an
-- opaque secret and the row keeps its hash. A token acts as its user (UserId) on the one
-- machine outlet it was issued for (Outlet) and is live while it is not revoked and not
-- expired. A device grant's tokens share a family (FamilyId), and every successor a
-- refresh exchange issues joins it, so a rotated refresh token presented again revokes
-- the family at once (RevokedReason 'reuse'). CreatedAt, LastUsedAt and RevokedAt take
-- the commit time; ExpiresAt is the library's deadline, written as given.
CREATE TABLE SessionTokens (
    Id            STRING(36) NOT NULL,
    TokenHash     BYTES(32) NOT NULL,
    Kind          STRING(16) NOT NULL,
    UserId        STRING(36) NOT NULL,
    Outlet        STRING(MAX) NOT NULL,
    Name          STRING(MAX),
    FamilyId      STRING(36),
    ClientId      STRING(MAX),
    CreatedAt     TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    ExpiresAt     TIMESTAMP NOT NULL,
    LastUsedAt    TIMESTAMP OPTIONS (allow_commit_timestamp = true),
    RevokedAt     TIMESTAMP OPTIONS (allow_commit_timestamp = true),
    RevokedReason STRING(16),
    CONSTRAINT CK_SessionTokensId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
    CONSTRAINT CK_SessionTokensKind CHECK (Kind IN ('application', 'access', 'refresh')),
    CONSTRAINT CK_SessionTokensRevokedReason CHECK (RevokedReason IS NULL OR RevokedReason IN ('revoked', 'rotated', 'reuse', 'user')),
    CONSTRAINT FK_SessionTokens_SessionUsers FOREIGN KEY (UserId) REFERENCES SessionUsers (Id) ON DELETE CASCADE,
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX SessionTokensByTokenHash ON SessionTokens(TokenHash);
CREATE INDEX SessionTokensByUser ON SessionTokens(UserId, RevokedAt, ExpiresAt);
CREATE INDEX SessionTokensByFamilyId ON SessionTokens(FamilyId, RevokedAt);

-- A token's row is removed 30 days after the token expired (ExpiresAt), revoked or not:
-- a refresh token that was rotated stays until then, so one presented again before it
-- expires is still caught as a reuse.
ALTER TABLE SessionTokens ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 30 DAY));

-- Device codes: the device authorizations command-line clients start (RFC 8628). The
-- client holds the opaque device code and the row keeps its hash; the person is shown
-- the user code, normalized here. A row is pending until a signed-in person approves
-- it (ApprovedAt, UserId) or denies it (DeniedAt), or it expires; an approved row is
-- consumed once (ConsumedAt), when the client's poll redeems it for its tokens.
-- LastPolledAt holds the client to the polling interval. The time columns but
-- ExpiresAt take the commit time.
CREATE TABLE SessionDeviceCodes (
    Id             STRING(36) NOT NULL,
    DeviceCodeHash BYTES(32) NOT NULL,
    UserCode       STRING(16) NOT NULL,
    ClientId       STRING(MAX) NOT NULL,
    Outlet         STRING(MAX) NOT NULL,
    UserId         STRING(36),
    CreatedAt      TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    ExpiresAt      TIMESTAMP NOT NULL,
    ApprovedAt     TIMESTAMP OPTIONS (allow_commit_timestamp = true),
    DeniedAt       TIMESTAMP OPTIONS (allow_commit_timestamp = true),
    LastPolledAt   TIMESTAMP OPTIONS (allow_commit_timestamp = true),
    ConsumedAt     TIMESTAMP OPTIONS (allow_commit_timestamp = true),
    CONSTRAINT CK_SessionDeviceCodesId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
    CONSTRAINT FK_SessionDeviceCodes_SessionUsers FOREIGN KEY (UserId) REFERENCES SessionUsers (Id) ON DELETE CASCADE,
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX SessionDeviceCodesByHash ON SessionDeviceCodes(DeviceCodeHash);
CREATE INDEX SessionDeviceCodesByUserCode ON SessionDeviceCodes(UserCode, ExpiresAt);

-- A device code's row is removed one day after the code expired (ExpiresAt), whether it
-- was approved, denied or never decided.
ALTER TABLE SessionDeviceCodes ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 1 DAY));

-- Factor codes and trusted devices: the second factor the library runs. A factor code
-- is one code mailed for a pending sign-in (PendingId): the mail carries the code and
-- the row keeps its hash; the row is live while it is not consumed and not expired,
-- Attempts counts the wrong codes entered against it, and a new code for the same
-- pending sign-in consumes the earlier one. A trusted device is a browser the person
-- asked to be remembered after a second factor (UserId): the browser holds an opaque
-- token in a cookie and the row keeps its hash; it stands in for the factor while it is
-- not revoked and not expired. A code goes with its pending sign-in and a device with
-- its user. CreatedAt, ConsumedAt, LastUsedAt and RevokedAt take the commit time;
-- ExpiresAt is the library's deadline, written as given.
--
-- The invitation a code was mailed for. A code mailed for an invitation accepts that
-- invitation and nothing else: it is judged only in a browser that carries that
-- invitation, and the codes entered for it are counted against that invitation,
-- whatever the browser carries. Null on every other code: an account's own sign-in
-- code, and a code mailed to an address a person gave. No key ties the column to the
-- mail links table: the id is compared and counted under, and nothing of the invitation
-- is read through it.
CREATE TABLE SessionFactorCodes (
    Id         STRING(36) NOT NULL,
    PendingId  STRING(36) NOT NULL,
    Email      STRING(MAX) NOT NULL,
    CodeHash   BYTES(32) NOT NULL,
    Attempts   INT64 NOT NULL,
    CreatedAt  TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    ExpiresAt  TIMESTAMP NOT NULL,
    ConsumedAt TIMESTAMP OPTIONS (allow_commit_timestamp = true),
    InvitationId STRING(36),
    CONSTRAINT CK_SessionFactorCodesId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
    CONSTRAINT FK_SessionFactorCodes_SessionPendingSignIns FOREIGN KEY (PendingId) REFERENCES SessionPendingSignIns (Id) ON DELETE CASCADE,
) PRIMARY KEY (Id);

CREATE INDEX SessionFactorCodesByPending ON SessionFactorCodes(PendingId, ConsumedAt, ExpiresAt);

CREATE TABLE SessionTrustedDevices (
    Id         STRING(36) NOT NULL,
    UserId     STRING(36) NOT NULL,
    TokenHash  BYTES(32) NOT NULL,
    CreatedAt  TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    ExpiresAt  TIMESTAMP NOT NULL,
    LastUsedAt TIMESTAMP OPTIONS (allow_commit_timestamp = true),
    RevokedAt  TIMESTAMP OPTIONS (allow_commit_timestamp = true),
    CONSTRAINT CK_SessionTrustedDevicesId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
    CONSTRAINT FK_SessionTrustedDevices_SessionUsers FOREIGN KEY (UserId) REFERENCES SessionUsers (Id) ON DELETE CASCADE,
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX SessionTrustedDevicesByTokenHash ON SessionTrustedDevices(TokenHash);
CREATE INDEX SessionTrustedDevicesByUser ON SessionTrustedDevices(UserId, RevokedAt);

-- A trusted device's row is removed 30 days after it expired (ExpiresAt), revoked or not.
ALTER TABLE SessionTrustedDevices ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 30 DAY));

-- Sign-in methods: what an administrator chose, in the running application, for one
-- sign-in method of the Auth, keyed by the name the method is registered under
-- ("password", or the application's name for an external registration). OpenSignUp says
-- the method admits a person who holds no account and no invitation, and OpenedFor whom
-- the method admitted when it was opened, as its registration spells its audience: the
-- row opens the method for that audience alone, so a registration widened in code since
-- is invite only until it is opened again. DefaultRole names the role such a person is
-- given with their account, and holds nothing in an application whose people get their
-- roles in a tenant. A method with no row is invite
-- only, so the table starts empty and every method starts invite only. SelfServiceReset,
-- read on the password method's row alone, says a person may ask at the sign-in page for
-- a link that resets their own password; it starts false, and with no row nobody may.
-- UpdatedAt takes the commit time.
CREATE TABLE SessionSignInMethods (
    Name             STRING(MAX) NOT NULL,
    OpenSignUp       BOOL NOT NULL,
    OpenedFor        STRING(MAX),
    DefaultRole      STRING(MAX),
    SelfServiceReset BOOL NOT NULL DEFAULT (false),
    UpdatedAt        TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
) PRIMARY KEY (Name);

-- Sign-in settings: what an administrator chose, in the running application, for the
-- whole Auth. The table holds at most one row, the Auth's, under the one name it takes
-- ('auth'). RequireSecondFactor says everyone is asked for a second factor when they sign
-- in, and RememberBrowserDays for how many days a browser a person asked to be remembered
-- skips the code, 0 for browsers that are not remembered. An Auth with no row requires
-- the second factor and remembers a browser for 30 days, so the table starts empty.
-- UpdatedAt takes the commit time.
CREATE TABLE SessionSignInSettings (
    Name                STRING(MAX) NOT NULL,
    RequireSecondFactor BOOL NOT NULL,
    RememberBrowserDays INT64 NOT NULL,
    UpdatedAt           TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    CONSTRAINT CK_SessionSignInSettingsName CHECK (Name = 'auth'),
) PRIMARY KEY (Name);

-- The auth's audit log: one row for each act that changes an account, who holds what, or
-- how people sign in. A row holds parts and no sentence: when, the act by its fixed name,
-- who acted, whom or what it was done to, the tenant it was done in, the role, the group,
-- the old and new value and the period where the act has them, and the reason where there
-- was one. Each name is kept as it was when the act happened, beside its id. No row holds
-- a password, a token, a code or a link. Rows are written by the library alone and never
-- changed. An application that keeps them for a period adds the row deletion policy the
-- auditlog package gives (Spanner); on PostgreSQL the store removes them as it writes.
CREATE TABLE SessionAuditRecords (
  Id STRING(36) NOT NULL,
  CreatedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  Act STRING(MAX) NOT NULL,
  Form STRING(MAX),
  Auth STRING(MAX),
  ActorUserId STRING(MAX),
  ActorUsername STRING(MAX),
  PrincipalUserId STRING(MAX),
  PrincipalUsername STRING(MAX),
  PrincipalRole STRING(MAX),
  SessionId STRING(MAX),
  Process STRING(MAX),
  Rpc STRING(MAX),
  Directory STRING(MAX),
  SubjectKind STRING(MAX) NOT NULL,
  SubjectId STRING(MAX) NOT NULL,
  SubjectName STRING(MAX),
  TenantId STRING(MAX),
  TenantName STRING(MAX),
  RoleName STRING(MAX),
  OtherRoleNames ARRAY<STRING(MAX)>,
  RoleScope STRING(MAX),
  RecordKind STRING(MAX),
  RecordId STRING(MAX),
  RecordWord STRING(MAX),
  RecordName STRING(MAX),
  GroupId STRING(MAX),
  GroupName STRING(MAX),
  OldValue STRING(MAX),
  NewValue STRING(MAX),
  PeriodStart TIMESTAMP,
  PeriodEnd TIMESTAMP,
  SeatingTenantId STRING(MAX),
  SeatingTenantName STRING(MAX),
  Reason STRING(MAX),
  CONSTRAINT CK_SessionAuditRecordsId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
) PRIMARY KEY (Id);

CREATE INDEX SessionAuditRecordsByCreatedAt ON SessionAuditRecords(CreatedAt DESC);
CREATE NULL_FILTERED INDEX SessionAuditRecordsByTenant ON SessionAuditRecords(TenantId, CreatedAt DESC);
