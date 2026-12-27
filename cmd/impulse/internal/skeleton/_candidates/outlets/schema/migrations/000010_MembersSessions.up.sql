-- The members auth's session tables: the session library's Auth sessions (session.Auth), one
-- set of tables for every sign-in method registered on the auth. A session names its user
-- and is not held to it by a foreign key: a deleted user's sessions are ended in code, and
-- their rows stay until the timed removal takes them. UserId is null only for a
-- role-principal impersonation. ProviderSessionId is the identity provider's session id
-- when the method reports one, for front-channel logout, and ProviderSessionIssuer the
-- issuer it belongs to. Browser is the name of the browser a session was signed in from
-- ("Chrome on Android"), worked out from the request's User-Agent header when the
-- session is made, null where it was not recognized. It tells a person's sessions apart
-- on their account page and decides nothing. Every column that records when something
-- happened is written with the database's commit time, never the application's clock,
-- which allow_commit_timestamp permits.
CREATE TABLE MembersSessions (
    Id                    STRING(36) NOT NULL,
    Username              STRING(MAX) NOT NULL,
    Expired               BOOL NOT NULL,
    UserId                STRING(36),
    AuthenticatedAt       TIMESTAMP OPTIONS (allow_commit_timestamp = true),
    ProviderSessionId     STRING(MAX),
    ProviderSessionIssuer STRING(MAX),
    Browser               STRING(MAX),
    CreatedAt             TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    UpdatedAt             TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    CONSTRAINT CK_MembersSessionsId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
) PRIMARY KEY (Id);

CREATE INDEX MembersSessions_Expired_idx ON MembersSessions (Expired DESC);

CREATE INDEX MembersSessionsByUserId ON MembersSessions(UserId);

CREATE INDEX MembersSessionsByProviderSessionId ON MembersSessions(ProviderSessionId);

-- The sessions in the order a list of them is read in, the most recently used first,
-- with the columns such a list shows, so a page of the sessions is read from the index
-- alone and stops at the page. The activity update writes it.
CREATE INDEX MembersSessionsByUpdatedAt ON MembersSessions(UpdatedAt DESC) STORING (Username, Expired, UserId, AuthenticatedAt, Browser, CreatedAt);

-- A session's row is removed 30 days after its last activity (UpdatedAt): Spanner deletes
-- it in the background, with its auth events. A session in use is never removed.
ALTER TABLE MembersSessions ADD ROW DELETION POLICY (OLDER_THAN(UpdatedAt, INTERVAL 30 DAY));

-- The identity links: which provider subject is which person. A user holds one row per
-- registration they have signed in through, keyed uniquely so a subject links to one
-- person, and deleting the person deletes the links.
CREATE TABLE MembersSessionIdentities (
    Id          STRING(36) NOT NULL,
    UserId      STRING(36) NOT NULL,
    Method      STRING(MAX) NOT NULL,
    Connection  STRING(MAX) NOT NULL,
    Subject     STRING(MAX) NOT NULL,
    Tenant      STRING(MAX),
    EmailAtLink STRING(MAX),
    CreatedAt   TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    LastUsedAt  TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    CONSTRAINT CK_MembersSessionIdentitiesId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
    CONSTRAINT FK_MembersSessionIdentities_MembersSessionUsers FOREIGN KEY (UserId) REFERENCES MembersSessionUsers (Id) ON DELETE CASCADE,
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX MembersSessionIdentitiesByKey ON MembersSessionIdentities(Method, Connection, Subject);

-- A person's links, with the columns a list of them shows, so a list that reaches the
-- links through their people reads the index and no row of the table.
CREATE INDEX MembersSessionIdentitiesByUserId ON MembersSessionIdentities(UserId) STORING (Method, Connection, Subject, Tenant, EmailAtLink, CreatedAt, LastUsedAt);

-- The auth events: how each session was authenticated, one row per sign-in or step (the
-- method, its registration, and the provider's own amr claims). Not interleaved: an
-- interleaved child's key must begin with the parent's, so the events reference their
-- session through a cascading foreign key instead.
CREATE TABLE MembersSessionAuthEvents (
    SessionId  STRING(36) NOT NULL,
    Seq        INT64 NOT NULL,
    Method     STRING(MAX) NOT NULL,
    Connection STRING(MAX),
    IdpAmr     ARRAY<STRING(MAX)>,
    OccurredAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    CONSTRAINT FK_MembersSessionAuthEvents_MembersSessions FOREIGN KEY (SessionId) REFERENCES MembersSessions (Id) ON DELETE CASCADE,
) PRIMARY KEY (SessionId, Seq);

-- The pending sign-ins: a sign-in that waits for a password confirmation or the
-- application's MFA step, held server-side. The browser's pending cookie carries only an
-- opaque token; TokenHash is its SHA-256. A row is live until ExpiresAt or until a
-- completion, cancellation or replacement consumes it (ConsumedAt), once. ExpiresAt is
-- the library's deadline, written as given. PasswordProof is the SHA-256 of the
-- password hash a password sign-in was compared against, never the hash itself, null
-- for a sign-in no password proved: a row that carries one is inserted only while its
-- user still holds that password, and completes only while they do.
CREATE TABLE MembersSessionPendingSignIns (
    Id                    STRING(36) NOT NULL,
    TokenHash             BYTES(32) NOT NULL,
    Step                  STRING(16) NOT NULL,
    Registration          STRING(MAX) NOT NULL,
    Method                STRING(MAX) NOT NULL,
    Connection            STRING(MAX) NOT NULL,
    Subject               STRING(MAX) NOT NULL,
    Email                 STRING(MAX) NOT NULL,
    EmailVerified         BOOL NOT NULL,
    Name                  STRING(MAX) NOT NULL,
    IdpAmr                ARRAY<STRING(MAX)>,
    Claims                BYTES(MAX),
    SignInName            STRING(MAX) NOT NULL,
    Guest                 BOOL NOT NULL,
    Organization          STRING(MAX) NOT NULL,
    UserId                STRING(36),
    Username              STRING(MAX) NOT NULL,
    PasswordProof         BYTES(32),
    Tenant                STRING(MAX) NOT NULL,
    Events                BYTES(MAX) NOT NULL,
    RoleNames             ARRAY<STRING(MAX)>,
    Factors               ARRAY<STRING(MAX)>,
    ReturnUrl             STRING(MAX) NOT NULL,
    ProviderSessionId     STRING(MAX),
    ProviderSessionIssuer STRING(MAX),
    CreatedAt             TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    ExpiresAt             TIMESTAMP NOT NULL,
    ConsumedAt            TIMESTAMP OPTIONS (allow_commit_timestamp = true),
    CONSTRAINT CK_MembersSessionPendingSignInsId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
    CONSTRAINT CK_MembersSessionPendingSignInsStep CHECK (Step IN ('confirmation', 'mfa')),
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX MembersSessionPendingSignInsByTokenHash ON MembersSessionPendingSignIns(TokenHash);

CREATE INDEX MembersSessionPendingSignInsByExpiresAt ON MembersSessionPendingSignIns(ExpiresAt);

-- A pending sign-in's row is removed one day after it expired (ExpiresAt), consumed or
-- not: Spanner deletes it in the background, with its sign-in codes.
ALTER TABLE MembersSessionPendingSignIns ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 1 DAY));

-- The sign-in attempts: the attempt limiter's count of failed password attempts per
-- sign-in name, known or not, within a window, and the lock those failures earned. The
-- row is keyed by the submitted name, never by the user row, so an unknown name is
-- counted exactly as a known one; a success, an MFA completion or a password change
-- deletes it. WindowEndsAt and LockedUntil are deadlines, written as given. EndsAt is the
-- moment the row stops counting: the end of its window or of its lock, whichever is
-- later, worked out by the database.
CREATE TABLE MembersSessionSignInAttempts (
    Name         STRING(MAX) NOT NULL,
    Failures     INT64 NOT NULL,
    WindowEndsAt TIMESTAMP NOT NULL,
    LockedUntil  TIMESTAMP,
    UpdatedAt    TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    EndsAt       TIMESTAMP AS (GREATEST(WindowEndsAt, IFNULL(LockedUntil, WindowEndsAt))) STORED,
) PRIMARY KEY (Name);

-- A sign-in attempts row is removed one day after it stopped counting (EndsAt). A lock that
-- still holds is never removed, however long it lasts.
ALTER TABLE MembersSessionSignInAttempts ADD ROW DELETION POLICY (OLDER_THAN(EndsAt, INTERVAL 1 DAY));

-- The sign-in methods: what an administrator chose, in the running application, for one
-- sign-in method of the auth, keyed by the name the method is registered under. OpenSignUp
-- says the method admits a person who holds no account and no invitation, and OpenedFor
-- whom the method admitted when it was opened, as its registration spells its audience:
-- the row opens the method for that audience alone, so a registration widened in code
-- since is invite only until it is opened again. DefaultRole names the role such a
-- person is given with their account, and holds nothing in an application whose people
-- get their roles in a tenant. A method with no row is invite
-- only, so the table starts empty and every method starts invite only. SelfServiceReset,
-- read on the password method's row alone, says a person may ask at the sign-in page for
-- a link that resets their own password; it starts false, and with no row nobody may.
CREATE TABLE MembersSessionSignInMethods (
    Name             STRING(MAX) NOT NULL,
    OpenSignUp       BOOL NOT NULL,
    OpenedFor        STRING(MAX),
    DefaultRole      STRING(MAX),
    SelfServiceReset BOOL NOT NULL DEFAULT (false),
    UpdatedAt        TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
) PRIMARY KEY (Name);

-- The sign-in settings: what an administrator chose, in the running application, for the
-- whole auth. The table holds at most one row, the Auth's, under the one name it takes
-- ('auth'). RequireSecondFactor says everyone is asked for a second factor when they sign
-- in, and RememberBrowserDays for how many days a browser a person asked to be remembered
-- skips the code, 0 for browsers that are not remembered. An Auth with no row requires
-- the second factor and remembers a browser for 30 days, so the table starts empty.
-- UpdatedAt takes the commit time.
CREATE TABLE MembersSessionSignInSettings (
    Name                STRING(MAX) NOT NULL,
    RequireSecondFactor BOOL NOT NULL,
    RememberBrowserDays INT64 NOT NULL,
    UpdatedAt           TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    CONSTRAINT CK_MembersSessionSignInSettingsName CHECK (Name = 'auth'),
) PRIMARY KEY (Name);

-- The members auth's audit log: one row for each act that changes an account, who holds
-- what, or how people sign in. A row holds parts and no sentence: when, the act by its
-- fixed name, who acted, whom or what it was done to, the tenant it was done in, the role,
-- the group, the old and new value and the period where the act has them, and the reason
-- where there was one. Each name is kept as it was when the act happened, beside its id.
-- No row holds a password, a token, a code or a link. Rows are written by the library
-- alone and never changed. An application that keeps them for a period adds the row
-- deletion policy the auditlog package gives (Spanner); on PostgreSQL the store removes
-- them as it writes.
CREATE TABLE MembersSessionAuditRecords (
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
  CONSTRAINT CK_MembersSessionAuditRecordsId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
) PRIMARY KEY (Id);

CREATE INDEX MembersSessionAuditRecordsByCreatedAt ON MembersSessionAuditRecords(CreatedAt DESC);

CREATE NULL_FILTERED INDEX MembersSessionAuditRecordsByTenant ON MembersSessionAuditRecords(TenantId, CreatedAt DESC);

-- The mail links: the single-use links the auth mails. A row is one link: an invitation
-- to an address, carrying the roles its acceptance gives and the place they are held in
-- (TenantId for one tenant, EveryTenant for every tenant, neither for the whole
-- application: the acceptance gives each role there and nowhere else), the name its
-- sender gave the person (Name, null for none) and who sent it, or, for an invitation
-- that brings an organization in, the tenant its first sign-in makes (NewTenant, a JSON
-- document: the tenant's name, whether it is entered through its directory only, and
-- its details; null on every other link);
-- the verification of an address a signed-in person adds (UserId names the account,
-- Email the address); a sign-up a person starts by giving their address; or the code a
-- signed-in person who has no password is mailed to choose their first one (UserId
-- names the account, and the row keeps the code's hash where a link keeps its token's);
-- the link that resets a password (UserId names the account, Email the confirmed
-- address it was mailed to); or the confirmation of an address an administrator set
-- for a person (UserId names the account, Email the new address).
-- The mail carries an opaque token and the row keeps its hash; the row is accepted only
-- while it is live, not expired and not consumed, and is consumed by a conditional
-- update so one link completes once. A revoked invitation is consumed by hand, and a
-- link whose message could not be mailed is consumed where the mail failed, with
-- MailFailedAt set: it tells such a link from one that was followed or withdrawn. A
-- link that was taken back is consumed too, with WithdrawnAt set: it tells a
-- withdrawal from an acceptance. A verification link, a first-password code, a reset
-- link and an address confirmation go with their user. CreatedAt, ConsumedAt,
-- MailFailedAt and WithdrawnAt take the commit time; ExpiresAt is the library's
-- deadline, written as given.
CREATE TABLE MembersSessionMailLinks (
    Id         STRING(36) NOT NULL,
    TokenHash  BYTES(32) NOT NULL,
    Kind       STRING(16) NOT NULL,
    Email      STRING(MAX) NOT NULL,
    -- The address as a lookup by address compares it (its ASCII capital letters lowercased), which the database derives from Email, as on the users table.
    NormalizedEmail STRING(MAX) AS (CAST(LOWER(CAST(Email AS BYTES)) AS STRING)) STORED,
    Name       STRING(MAX),
    UserId     STRING(36),
    TenantId   STRING(MAX),
    EveryTenant BOOL NOT NULL DEFAULT (false),
    RoleNames  ARRAY<STRING(MAX)>,
    NewTenant  STRING(MAX),
    InvitedByUserId STRING(36),
    CreatedAt  TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    ExpiresAt  TIMESTAMP NOT NULL,
    ConsumedAt TIMESTAMP OPTIONS (allow_commit_timestamp = true),
    MailFailedAt TIMESTAMP OPTIONS (allow_commit_timestamp = true),
    WithdrawnAt TIMESTAMP OPTIONS (allow_commit_timestamp = true),
    CONSTRAINT CK_MembersSessionMailLinksId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
    CONSTRAINT CK_MembersSessionMailLinksKind CHECK (Kind IN ('invitation', 'verification', 'sign-up', 'first-password', 'password-reset', 'address-change')),
    CONSTRAINT FK_MembersSessionMailLinks_MembersSessionUsers FOREIGN KEY (UserId) REFERENCES MembersSessionUsers (Id) ON DELETE CASCADE,
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX MembersSessionMailLinksByTokenHash ON MembersSessionMailLinks(TokenHash);

CREATE INDEX MembersSessionMailLinksByKind ON MembersSessionMailLinks(Kind, ConsumedAt, ExpiresAt);

-- A person's links of one kind are read through this index, by the address they were mailed to.
CREATE INDEX MembersSessionMailLinksByNormalizedEmail ON MembersSessionMailLinks(NormalizedEmail, Kind);

-- A tenant's links, newest first, with every column of the table a tenant's list of its
-- invitations reads: a page of that list reads its own rows from the index and no row of
-- the table. The name of an invitation's sender comes from the users table, by the
-- sender's id. A link that names no tenant is not in it.
CREATE NULL_FILTERED INDEX MembersSessionMailLinksByTenantId ON MembersSessionMailLinks(TenantId, Kind, CreatedAt DESC) STORING (Email, Name, RoleNames, InvitedByUserId, ExpiresAt, ConsumedAt, MailFailedAt, WithdrawnAt);

-- A mail link's row is removed 30 days after the link expired (ExpiresAt), used or not.
ALTER TABLE MembersSessionMailLinks ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 30 DAY));

-- The tokens: the bearer credentials of the machine outlets whose tokens the members auth
-- issues. A row is one credential: an application token a person issued to a program of
-- their own, or the access or refresh token of a device grant a command-line client
-- obtained with a person's approval; the client holds an opaque secret and the row keeps
-- its hash. A token acts as its user (UserId) on the one machine outlet it was issued
-- for (Outlet) and is live while it is not revoked and not expired. A device grant's
-- tokens share a family (FamilyId), and every successor a refresh exchange issues joins it, so a
-- rotated refresh token presented again revokes the family at once (RevokedReason
-- 'reuse'). CreatedAt, LastUsedAt and RevokedAt take the commit time; ExpiresAt is the
-- library's deadline, written as given. A token goes with its user.
CREATE TABLE MembersSessionTokens (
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
    CONSTRAINT CK_MembersSessionTokensId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
    CONSTRAINT CK_MembersSessionTokensKind CHECK (Kind IN ('application', 'access', 'refresh')),
    CONSTRAINT CK_MembersSessionTokensRevokedReason CHECK (RevokedReason IS NULL OR RevokedReason IN ('revoked', 'rotated', 'reuse', 'user')),
    CONSTRAINT FK_MembersSessionTokens_MembersSessionUsers FOREIGN KEY (UserId) REFERENCES MembersSessionUsers (Id) ON DELETE CASCADE,
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX MembersSessionTokensByTokenHash ON MembersSessionTokens(TokenHash);

CREATE INDEX MembersSessionTokensByUser ON MembersSessionTokens(UserId, RevokedAt, ExpiresAt);

CREATE INDEX MembersSessionTokensByFamilyId ON MembersSessionTokens(FamilyId, RevokedAt);

-- A token's row is removed 30 days after the token expired (ExpiresAt), revoked or not. A
-- refresh token that was rotated stays until then, so one presented again before it
-- expires is still caught as a reuse.
ALTER TABLE MembersSessionTokens ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 30 DAY));

-- The device codes: the device authorizations command-line clients start for a machine
-- outlet whose tokens the members auth issues (RFC 8628). The client holds the opaque
-- device code and the row keeps its hash; the person is shown the user code, normalized
-- here. A row is pending until a signed-in person approves it (ApprovedAt, UserId) or
-- denies it (DeniedAt), or it expires; an approved row is consumed once (ConsumedAt),
-- when the client's poll redeems it for its tokens. LastPolledAt holds the client to the
-- polling interval. The time columns but ExpiresAt take the commit time. An approved
-- code goes with its user.
CREATE TABLE MembersSessionDeviceCodes (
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
    CONSTRAINT CK_MembersSessionDeviceCodesId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
    CONSTRAINT FK_MembersSessionDeviceCodes_MembersSessionUsers FOREIGN KEY (UserId) REFERENCES MembersSessionUsers (Id) ON DELETE CASCADE,
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX MembersSessionDeviceCodesByHash ON MembersSessionDeviceCodes(DeviceCodeHash);

CREATE INDEX MembersSessionDeviceCodesByUserCode ON MembersSessionDeviceCodes(UserCode, ExpiresAt);

-- A device code's row is removed one day after the code expired (ExpiresAt), whether it
-- was approved, denied or never decided.
ALTER TABLE MembersSessionDeviceCodes ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 1 DAY));

-- The second factor of the members auth's sessions: the sign-in codes and the trusted
-- devices. A sign-in code is one code mailed for a pending sign-in (PendingId): the mail
-- carries the code and the row keeps its hash; the row is live while it is not consumed
-- and not expired, Attempts counts the wrong codes entered against it, and a new code for
-- the same pending sign-in consumes the earlier one. A code mailed for an invitation
-- names it (InvitationId) and accepts that one alone; every other code names none. A
-- trusted device is a browser a
-- person asked to be remembered after a code (UserId): the browser holds an opaque token
-- in the auth's trusted-device cookie and the row keeps its hash; it stands in for the
-- factor while it is not revoked and not expired, and an administrator revokes every
-- browser of a person's through the auth's management. A code goes with its pending sign-in and
-- a device with its user. CreatedAt, ConsumedAt, LastUsedAt and RevokedAt take the commit
-- time; ExpiresAt is the library's deadline, written as given.
CREATE TABLE MembersSessionFactorCodes (
    Id         STRING(36) NOT NULL,
    PendingId  STRING(36) NOT NULL,
    Email      STRING(MAX) NOT NULL,
    CodeHash   BYTES(32) NOT NULL,
    Attempts   INT64 NOT NULL,
    CreatedAt  TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    ExpiresAt  TIMESTAMP NOT NULL,
    ConsumedAt TIMESTAMP OPTIONS (allow_commit_timestamp = true),
    InvitationId STRING(36),
    CONSTRAINT CK_MembersSessionFactorCodesId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
    CONSTRAINT FK_MembersSessionFactorCodes_MembersSessionPendingSignIns FOREIGN KEY (PendingId) REFERENCES MembersSessionPendingSignIns (Id) ON DELETE CASCADE,
) PRIMARY KEY (Id);

CREATE INDEX MembersSessionFactorCodesByPending ON MembersSessionFactorCodes(PendingId, ConsumedAt, ExpiresAt);

CREATE TABLE MembersSessionTrustedDevices (
    Id         STRING(36) NOT NULL,
    UserId     STRING(36) NOT NULL,
    TokenHash  BYTES(32) NOT NULL,
    CreatedAt  TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    ExpiresAt  TIMESTAMP NOT NULL,
    LastUsedAt TIMESTAMP OPTIONS (allow_commit_timestamp = true),
    RevokedAt  TIMESTAMP OPTIONS (allow_commit_timestamp = true),
    CONSTRAINT CK_MembersSessionTrustedDevicesId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
    CONSTRAINT FK_MembersSessionTrustedDevices_MembersSessionUsers FOREIGN KEY (UserId) REFERENCES MembersSessionUsers (Id) ON DELETE CASCADE,
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX MembersSessionTrustedDevicesByTokenHash ON MembersSessionTrustedDevices(TokenHash);

CREATE INDEX MembersSessionTrustedDevicesByUser ON MembersSessionTrustedDevices(UserId, RevokedAt);

-- A trusted device's row is removed 30 days after it expired (ExpiresAt), revoked or not.
ALTER TABLE MembersSessionTrustedDevices ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 30 DAY));
