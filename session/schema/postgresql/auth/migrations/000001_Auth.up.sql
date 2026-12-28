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
-- PostgreSQL has no row deletion policy, so the store removes the rows that are over as
-- it writes a row of the same table: a sign-in attempts row one day after it stopped
-- counting (EndsAt), a mail link, a token and a trusted device 30 days after it expired
-- (ExpiresAt), a device code and a pending sign-in one day after it expired. A pending
-- sign-in's sign-in codes go with it by their foreign key. The store reads the rows that
-- are due by the index on EndsAt and by each table's index on ExpiresAt. The sessions'
-- day and its index are the base set's.
BEGIN;

ALTER TABLE "Sessions" ADD COLUMN "UserId" UUID;
ALTER TABLE "Sessions" ADD COLUMN "AuthenticatedAt" timestamp with time zone;
ALTER TABLE "Sessions" ADD COLUMN "ProviderSessionId" character varying;
ALTER TABLE "Sessions" ADD COLUMN "ProviderSessionIssuer" character varying;
ALTER TABLE "Sessions" ADD COLUMN "Browser" character varying;

CREATE INDEX "Sessions_UserId_idx" ON "Sessions" USING btree ("UserId");
CREATE INDEX "Sessions_ProviderSessionId_idx" ON "Sessions" USING btree ("ProviderSessionId");

-- The sessions in the order a list of them is read in, the most recently used first,
-- with the columns such a list shows, so a page of the sessions is read from the index
-- alone and stops at the page. The key names Id after UpdatedAt, as the list's order
-- does: two sessions written at one time are read in the order of their ids. The
-- activity update changes UpdatedAt, so with this index it is not a heap-only update
-- and writes the sessions table's indexes.
CREATE INDEX "Sessions_UpdatedAt_idx" ON "Sessions" USING btree ("UpdatedAt" DESC, "Id") INCLUDE ("Username", "Expired", "UserId", "AuthenticatedAt", "Browser", "CreatedAt");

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
ALTER TABLE "SessionUsers" ADD COLUMN "Email" character varying;
-- Under the "C" collation only the ASCII letters are letters, so lower() folds nothing
-- else. The column is declared under "C" as well, so that its unique index is: a lookup
-- compares under "C", and PostgreSQL uses an index only under the index's own collation.
ALTER TABLE "SessionUsers" ADD COLUMN "NormalizedEmail" character varying COLLATE "C" GENERATED ALWAYS AS (lower("Email" COLLATE "C")) STORED;
ALTER TABLE "SessionUsers" ADD COLUMN "EmailVerifiedAt" timestamp with time zone;
CREATE UNIQUE INDEX "SessionUsers_NormalizedEmail_idx" ON "SessionUsers" USING btree ("NormalizedEmail");

-- A person's name, as people read it ("Gale Reyes"). It identifies nobody: the
-- username does. Null on a user for none.
--
-- On a user it is what a directory asserted at a sign-in, what the inviter typed, or
-- what the person wrote themselves: a sign-in fills it only where the user holds none,
-- so the person's own change stands. A pending sign-in carries the name its identity
-- asserted, with the identity's other attributes, and an invitation the name its
-- sender gave the person.
ALTER TABLE "SessionUsers" ADD COLUMN "Name" character varying;

-- The look a person chose for the application's pages: light, dark or as their device is
-- set ('device') ("LookScheme"), and one of the palettes the application offers, by the
-- id the application gives it ("LookPalette"). Null for none chosen. The person's own
-- pages write it and nothing else does, so it follows the person to every browser they
-- sign in from.
ALTER TABLE "SessionUsers" ADD COLUMN "LookScheme" character varying;
ALTER TABLE "SessionUsers" ADD COLUMN "LookPalette" character varying;
ALTER TABLE "SessionUsers" ADD CONSTRAINT "CK_SessionUsersLookScheme" CHECK ("LookScheme" IN ('light', 'dark', 'device'));

-- The username as written is unique. As in the Spanner set, the index is in the order a
-- list of people is read in, by username, and carries the columns such a list shows and
-- the normalized username, by which the list reads until when a person's sign-in is
-- locked, so a page of people can be read from it alone. It includes the table's key,
-- which an index on Spanner carries unasked.
CREATE UNIQUE INDEX "SessionUsers_Username_idx" ON "SessionUsers" USING btree ("Username") INCLUDE ("Id", "Email", "EmailVerifiedAt", "Disabled", "PasswordChangeRequired", "CreatedAt", "LastSignInAt", "Name", "NormalizedUsername");

CREATE TABLE "SessionIdentities"
(
    "Id" UUID NOT NULL,
    "UserId" UUID NOT NULL,
    "Method" character varying NOT NULL,
    "Connection" character varying NOT NULL,
    "Subject" character varying NOT NULL,
    "Tenant" character varying,
    "EmailAtLink" character varying,
    "CreatedAt" timestamp with time zone NOT NULL,
    "LastUsedAt" timestamp with time zone NOT NULL,
    CONSTRAINT "SessionIdentities_pkey" PRIMARY KEY ("Id"),
    CONSTRAINT "SessionIdentities_UserId_fkey" FOREIGN KEY ("UserId") REFERENCES "SessionUsers" ("Id") ON DELETE CASCADE
);

CREATE UNIQUE INDEX "SessionIdentities_Key_idx" ON "SessionIdentities" USING btree ("Method", "Connection", "Subject");
CREATE INDEX "SessionIdentities_UserId_idx" ON "SessionIdentities" USING btree ("UserId");

CREATE TABLE "SessionAuthEvents"
(
    "SessionId" UUID NOT NULL,
    "Seq" bigint NOT NULL,
    "Method" character varying NOT NULL,
    "Connection" character varying,
    "IdpAmr" character varying[],
    "OccurredAt" timestamp with time zone NOT NULL,
    CONSTRAINT "SessionAuthEvents_pkey" PRIMARY KEY ("SessionId", "Seq"),
    CONSTRAINT "SessionAuthEvents_SessionId_fkey" FOREIGN KEY ("SessionId") REFERENCES "Sessions" ("Id") ON DELETE CASCADE
);

-- Pending sign-ins: a sign-in that waits for a password confirmation or the
-- application's MFA step, held server-side. The browser's pending cookie carries only an
-- opaque token; TokenHash is its SHA-256. A row is live until ExpiresAt or until a
-- completion, cancellation or replacement consumes it (ConsumedAt), once.
--
-- The proof of the password a pending sign-in rests on ("PasswordProof"): the SHA-256
-- of the password hash the password was compared against, never the hash itself. Null
-- for a sign-in no password proved (a directory sign-in that waits for its confirmation
-- or its factor). A row that carries one is inserted only while its user still holds
-- that password, and completes only while they do: a password changed, reset or removed
-- in between leaves the pending sign-in nothing to complete.
CREATE TABLE "SessionPendingSignIns"
(
    "Id" UUID NOT NULL,
    "TokenHash" bytea NOT NULL,
    "Step" character varying(16) NOT NULL,
    "Registration" character varying NOT NULL,
    "Method" character varying NOT NULL,
    "Connection" character varying NOT NULL,
    "Subject" character varying NOT NULL,
    "Email" character varying NOT NULL,
    "EmailVerified" boolean NOT NULL,
    "IdpAmr" character varying[],
    "Claims" bytea,
    "SignInName" character varying NOT NULL,
    "Guest" boolean NOT NULL,
    "Organization" character varying NOT NULL,
    "UserId" UUID,
    "Username" character varying NOT NULL,
    "Tenant" character varying NOT NULL,
    "Events" bytea NOT NULL,
    "RoleNames" character varying[],
    "Factors" character varying[],
    "ReturnUrl" character varying NOT NULL,
    "ProviderSessionId" character varying,
    "ProviderSessionIssuer" character varying,
    "CreatedAt" timestamp with time zone NOT NULL,
    "ExpiresAt" timestamp with time zone NOT NULL,
    "ConsumedAt" timestamp with time zone,
    "Name" character varying NOT NULL,
    "PasswordProof" bytea,
    CONSTRAINT "SessionPendingSignIns_pkey" PRIMARY KEY ("Id"),
    CONSTRAINT "SessionPendingSignIns_Step_check" CHECK ("Step" IN ('confirmation', 'mfa'))
);

CREATE UNIQUE INDEX "SessionPendingSignIns_TokenHash_idx" ON "SessionPendingSignIns" USING btree ("TokenHash");
CREATE INDEX "SessionPendingSignIns_ExpiresAt_idx" ON "SessionPendingSignIns" USING btree ("ExpiresAt");

-- Sign-in attempts: the failed password attempts on one name, known or not, within a
-- window, and the lock those failures earned. The row is keyed by the submitted name as
-- the users table normalizes usernames, never by the user row, so an unknown name is
-- counted exactly as a known one. Failures counts in the window ending at WindowEndsAt;
-- LockedUntil is set once Failures reached the limit, and the name is refused until
-- then. A success, an MFA completion or a password change deletes the row.
--
-- EndsAt is the moment a sign-in attempts row stops counting: the end of its window or
-- of its lock, whichever is later, worked out by the database.
CREATE TABLE "SessionSignInAttempts"
(
    "Name" character varying NOT NULL,
    "Failures" bigint NOT NULL,
    "WindowEndsAt" timestamp with time zone NOT NULL,
    "LockedUntil" timestamp with time zone,
    "UpdatedAt" timestamp with time zone NOT NULL,
    "EndsAt" timestamp with time zone GENERATED ALWAYS AS (GREATEST("WindowEndsAt", COALESCE("LockedUntil", "WindowEndsAt"))) STORED,
    CONSTRAINT "SessionSignInAttempts_pkey" PRIMARY KEY ("Name")
);

CREATE INDEX "SessionSignInAttempts_EndsAt_idx" ON "SessionSignInAttempts" USING btree ("EndsAt");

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
-- with their user. CreatedAt and ConsumedAt take the transaction's time; ExpiresAt is
-- the library's deadline, written as given.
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
-- same time, so a list of the links tells it from one that was used. Null on every
-- other link.
--
-- When a link was taken back. A link that is withdrawn (an administrator's Withdraw, a
-- newer link of its kind for the same account, a code ended after too many wrong
-- guesses) is consumed, as a link that was followed is, and WithdrawnAt takes the same
-- time, so a list of the links tells a withdrawal from an acceptance. Null on every
-- other link.
CREATE TABLE "SessionMailLinks"
(
    "Id" UUID NOT NULL,
    "TokenHash" bytea NOT NULL,
    "Kind" character varying(16) NOT NULL,
    "Email" character varying NOT NULL,
    -- The address as a lookup by address compares it (its ASCII capital letters lowercased), which the database derives from Email, as on the users table.
    "NormalizedEmail" character varying COLLATE "C" GENERATED ALWAYS AS (lower("Email" COLLATE "C")) STORED,
    "UserId" UUID,
    "TenantId" character varying,
    "RoleNames" character varying[],
    "InvitedByUserId" UUID,
    "CreatedAt" timestamp with time zone NOT NULL,
    "ExpiresAt" timestamp with time zone NOT NULL,
    "ConsumedAt" timestamp with time zone,
    "Name" character varying,
    "NewTenant" character varying,
    "EveryTenant" boolean NOT NULL DEFAULT false,
    "MailFailedAt" timestamp with time zone,
    "WithdrawnAt" timestamp with time zone,
    CONSTRAINT "SessionMailLinks_pkey" PRIMARY KEY ("Id"),
    CONSTRAINT "SessionMailLinks_Kind_check" CHECK ("Kind" IN ('invitation', 'verification', 'sign-up', 'first-password', 'password-reset', 'address-change')),
    CONSTRAINT "SessionMailLinks_UserId_fkey" FOREIGN KEY ("UserId") REFERENCES "SessionUsers" ("Id") ON DELETE CASCADE
);

CREATE UNIQUE INDEX "SessionMailLinks_TokenHash_idx" ON "SessionMailLinks" USING btree ("TokenHash");
CREATE INDEX "SessionMailLinks_Kind_idx" ON "SessionMailLinks" USING btree ("Kind", "ConsumedAt", "ExpiresAt");
-- A person's links of one kind are read through this index, by the address they were mailed to.
CREATE INDEX "SessionMailLinks_NormalizedEmail_idx" ON "SessionMailLinks" USING btree ("NormalizedEmail", "Kind");
CREATE INDEX "SessionMailLinks_ExpiresAt_idx" ON "SessionMailLinks" USING btree ("ExpiresAt");

-- Tokens: the bearer credentials of the machine outlets. A row is one credential: an
-- application token a person issued to an application of their own, or the access or
-- refresh token of a device grant a command-line client obtained; the client holds an
-- opaque secret and the row keeps its hash. A token acts as its user (UserId) on the one
-- machine outlet it was issued for (Outlet) and is live while it is not revoked and not
-- expired. A device grant's tokens share a family (FamilyId), and every successor a
-- refresh exchange issues joins it, so a rotated refresh token presented again revokes
-- the family at once (RevokedReason 'reuse'). CreatedAt, LastUsedAt and RevokedAt take
-- the transaction's time; ExpiresAt is the library's deadline, written as given.
CREATE TABLE "SessionTokens"
(
    "Id" UUID NOT NULL,
    "TokenHash" bytea NOT NULL,
    "Kind" character varying(16) NOT NULL,
    "UserId" UUID NOT NULL,
    "Outlet" character varying NOT NULL,
    "Name" character varying,
    "FamilyId" UUID,
    "ClientId" character varying,
    "CreatedAt" timestamp with time zone NOT NULL,
    "ExpiresAt" timestamp with time zone NOT NULL,
    "LastUsedAt" timestamp with time zone,
    "RevokedAt" timestamp with time zone,
    "RevokedReason" character varying(16),
    CONSTRAINT "SessionTokens_pkey" PRIMARY KEY ("Id"),
    CONSTRAINT "SessionTokens_Kind_check" CHECK ("Kind" IN ('application', 'access', 'refresh')),
    CONSTRAINT "SessionTokens_RevokedReason_check" CHECK ("RevokedReason" IS NULL OR "RevokedReason" IN ('revoked', 'rotated', 'reuse', 'user')),
    CONSTRAINT "SessionTokens_UserId_fkey" FOREIGN KEY ("UserId") REFERENCES "SessionUsers" ("Id") ON DELETE CASCADE
);

CREATE UNIQUE INDEX "SessionTokens_TokenHash_idx" ON "SessionTokens" USING btree ("TokenHash");
CREATE INDEX "SessionTokens_UserId_idx" ON "SessionTokens" USING btree ("UserId", "RevokedAt", "ExpiresAt");
CREATE INDEX "SessionTokens_FamilyId_idx" ON "SessionTokens" USING btree ("FamilyId", "RevokedAt");
CREATE INDEX "SessionTokens_ExpiresAt_idx" ON "SessionTokens" USING btree ("ExpiresAt");

-- Device codes: the device authorizations command-line clients start (RFC 8628). The
-- client holds the opaque device code and the row keeps its hash; the person is shown
-- the user code, normalized here. A row is pending until a signed-in person approves
-- it (ApprovedAt, UserId) or denies it (DeniedAt), or it expires; an approved row is
-- consumed once (ConsumedAt), when the client's poll redeems it for its tokens.
-- LastPolledAt holds the client to the polling interval. The time columns but
-- ExpiresAt take the transaction's time.
CREATE TABLE "SessionDeviceCodes"
(
    "Id" UUID NOT NULL,
    "DeviceCodeHash" bytea NOT NULL,
    "UserCode" character varying(16) NOT NULL,
    "ClientId" character varying NOT NULL,
    "Outlet" character varying NOT NULL,
    "UserId" UUID,
    "CreatedAt" timestamp with time zone NOT NULL,
    "ExpiresAt" timestamp with time zone NOT NULL,
    "ApprovedAt" timestamp with time zone,
    "DeniedAt" timestamp with time zone,
    "LastPolledAt" timestamp with time zone,
    "ConsumedAt" timestamp with time zone,
    CONSTRAINT "SessionDeviceCodes_pkey" PRIMARY KEY ("Id"),
    CONSTRAINT "SessionDeviceCodes_UserId_fkey" FOREIGN KEY ("UserId") REFERENCES "SessionUsers" ("Id") ON DELETE CASCADE
);

CREATE UNIQUE INDEX "SessionDeviceCodes_DeviceCodeHash_idx" ON "SessionDeviceCodes" USING btree ("DeviceCodeHash");
CREATE INDEX "SessionDeviceCodes_UserCode_idx" ON "SessionDeviceCodes" USING btree ("UserCode", "ExpiresAt");
CREATE INDEX "SessionDeviceCodes_ExpiresAt_idx" ON "SessionDeviceCodes" USING btree ("ExpiresAt");

-- Factor codes and trusted devices: the second factor the library runs. A factor code
-- is one code mailed for a pending sign-in (PendingId): the mail carries the code and
-- the row keeps its hash; the row is live while it is not consumed and not expired,
-- Attempts counts the wrong codes entered against it, and a new code for the same
-- pending sign-in consumes the earlier one. A trusted device is a browser the person
-- asked to be remembered after a second factor (UserId): the browser holds an opaque
-- token in a cookie and the row keeps its hash; it stands in for the factor while it is
-- not revoked and not expired. A code goes with its pending sign-in and a device with
-- its user. CreatedAt, ConsumedAt, LastUsedAt and RevokedAt take the transaction's
-- time; ExpiresAt is the library's deadline, written as given.
--
-- The invitation a code was mailed for. A code mailed for an invitation accepts that
-- invitation and nothing else: it is judged only in a browser that carries that
-- invitation, and the codes entered for it are counted against that invitation,
-- whatever the browser carries. Null on every other code: an account's own sign-in
-- code, and a code mailed to an address a person gave. No key ties the column to the
-- mail links table: the id is compared and counted under, and nothing of the invitation
-- is read through it.
CREATE TABLE "SessionFactorCodes"
(
    "Id" UUID NOT NULL,
    "PendingId" UUID NOT NULL,
    "Email" character varying NOT NULL,
    "CodeHash" bytea NOT NULL,
    "Attempts" integer NOT NULL DEFAULT 0,
    "CreatedAt" timestamp with time zone NOT NULL,
    "ExpiresAt" timestamp with time zone NOT NULL,
    "ConsumedAt" timestamp with time zone,
    "InvitationId" UUID,
    CONSTRAINT "SessionFactorCodes_pkey" PRIMARY KEY ("Id"),
    CONSTRAINT "SessionFactorCodes_PendingId_fkey" FOREIGN KEY ("PendingId") REFERENCES "SessionPendingSignIns" ("Id") ON DELETE CASCADE
);

CREATE INDEX "SessionFactorCodes_PendingId_idx" ON "SessionFactorCodes" USING btree ("PendingId", "ConsumedAt", "ExpiresAt");

CREATE TABLE "SessionTrustedDevices"
(
    "Id" UUID NOT NULL,
    "UserId" UUID NOT NULL,
    "TokenHash" bytea NOT NULL,
    "CreatedAt" timestamp with time zone NOT NULL,
    "ExpiresAt" timestamp with time zone NOT NULL,
    "LastUsedAt" timestamp with time zone,
    "RevokedAt" timestamp with time zone,
    CONSTRAINT "SessionTrustedDevices_pkey" PRIMARY KEY ("Id"),
    CONSTRAINT "SessionTrustedDevices_UserId_fkey" FOREIGN KEY ("UserId") REFERENCES "SessionUsers" ("Id") ON DELETE CASCADE
);

CREATE UNIQUE INDEX "SessionTrustedDevices_TokenHash_idx" ON "SessionTrustedDevices" USING btree ("TokenHash");
CREATE INDEX "SessionTrustedDevices_UserId_idx" ON "SessionTrustedDevices" USING btree ("UserId", "RevokedAt");
CREATE INDEX "SessionTrustedDevices_ExpiresAt_idx" ON "SessionTrustedDevices" USING btree ("ExpiresAt");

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
CREATE TABLE "SessionSignInMethods"
(
    "Name" character varying NOT NULL,
    "OpenSignUp" boolean NOT NULL,
    "OpenedFor" character varying,
    "DefaultRole" character varying,
    "SelfServiceReset" boolean NOT NULL DEFAULT false,
    "UpdatedAt" timestamp with time zone NOT NULL,
    CONSTRAINT "SessionSignInMethods_pkey" PRIMARY KEY ("Name")
);

-- Sign-in settings: what an administrator chose, in the running application, for the
-- whole Auth. The table holds at most one row, the Auth's, under the one name it takes
-- ('auth'). RequireSecondFactor says everyone is asked for a second factor when they sign
-- in, and RememberBrowserDays for how many days a browser a person asked to be remembered
-- skips the code, 0 for browsers that are not remembered. An Auth with no row requires
-- the second factor and remembers a browser for 30 days, so the table starts empty.
CREATE TABLE "SessionSignInSettings"
(
    "Name" character varying NOT NULL,
    "RequireSecondFactor" boolean NOT NULL,
    "RememberBrowserDays" bigint NOT NULL,
    "UpdatedAt" timestamp with time zone NOT NULL,
    CONSTRAINT "SessionSignInSettings_pkey" PRIMARY KEY ("Name"),
    CONSTRAINT "SessionSignInSettings_Name_check" CHECK ("Name" = 'auth')
);

-- The auth's audit log: one row for each act that changes an account, who holds what, or
-- how people sign in. A row holds parts and no sentence: when, the act by its fixed name,
-- who acted, whom or what it was done to, the tenant it was done in, the role, the group,
-- the old and new value and the period where the act has them, and the reason where there
-- was one. Each name is kept as it was when the act happened, beside its id. No row holds
-- a password, a token, a code or a link. Rows are written by the library alone and never
-- changed. The store removes the rows older than the period the Auth is given, as it
-- writes.
CREATE TABLE "SessionAuditRecords"
(
    "Id" character varying NOT NULL,
    "CreatedAt" timestamp with time zone NOT NULL,
    "Act" character varying NOT NULL,
    "Form" character varying,
    "Auth" character varying,
    "ActorUserId" character varying,
    "ActorUsername" character varying,
    "PrincipalUserId" character varying,
    "PrincipalUsername" character varying,
    "PrincipalRole" character varying,
    "SessionId" character varying,
    "Process" character varying,
    "Rpc" character varying,
    "Directory" character varying,
    "SubjectKind" character varying NOT NULL,
    "SubjectId" character varying NOT NULL,
    "SubjectName" character varying,
    "TenantId" character varying,
    "TenantName" character varying,
    "RoleName" character varying,
    "OtherRoleNames" character varying[],
    "RoleScope" character varying,
    "RecordKind" character varying,
    "RecordId" character varying,
    "RecordWord" character varying,
    "RecordName" character varying,
    "GroupId" character varying,
    "GroupName" character varying,
    "OldValue" character varying,
    "NewValue" character varying,
    "PeriodStart" timestamp with time zone,
    "PeriodEnd" timestamp with time zone,
    "SeatingTenantId" character varying,
    "SeatingTenantName" character varying,
    "Reason" character varying,
    CONSTRAINT "SessionAuditRecords_pkey" PRIMARY KEY ("Id")
);

CREATE INDEX "SessionAuditRecords_CreatedAt_idx" ON "SessionAuditRecords" USING btree ("CreatedAt");
CREATE INDEX "SessionAuditRecords_TenantId_CreatedAt_idx" ON "SessionAuditRecords" USING btree ("TenantId", "CreatedAt");

COMMIT;
