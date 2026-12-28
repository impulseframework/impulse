-- Lodestar's schema as one migration. It grew through sixty migrations until 2026-11-02;
-- on a real Cloud Spanner instance each was a schema operation of its own, so they were
-- folded into this file. Each table carries every column and constraint it had gained, and
-- what a later migration had dropped is gone. A schema change edits this file, and a database
-- made from an earlier state of it is made again.

-- The change history: one record for every create, update and delete of a tracked row.
-- The key puts a row's records together, newest first, so reading a page of one record's
-- history reads that page and nothing else. The statement is the resource package's
-- (resource.DataChangeEventsDDL); impulse check holds the two together.
CREATE TABLE DataChangeEvents (
  TableName STRING(MAX) NOT NULL,
  RowId STRING(MAX) NOT NULL,
  EventTime TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp=true),
  Sequence INT64 NOT NULL,
  Operation STRING(MAX) NOT NULL,
  ChangeSet JSON,
  TenantId STRING(MAX),
  Auth STRING(MAX),
  ActorUserId STRING(MAX),
  ActorUsername STRING(MAX),
  PrincipalUserId STRING(MAX),
  PrincipalUsername STRING(MAX),
  PrincipalRole STRING(MAX),
  SessionId STRING(MAX),
  Process STRING(MAX),
  Rpc STRING(MAX),
) PRIMARY KEY (TableName, RowId, EventTime DESC, Sequence DESC);

-- How long change records are kept: Spanner removes a record once it is older than this
-- many days. The table's two statements are the library's own
-- (resource.DataChangeEventsDDL(resource.SpannerDBType, resource.KeepChangeHistoryDays(365))),
-- which a test pins.
ALTER TABLE DataChangeEvents ADD ROW DELETION POLICY (OLDER_THAN(EventTime, INTERVAL 365 DAY));

-- The pipeline's migration guard reads this database's migration version through the
-- migrations_reader database role, which holds select on the migrations table alone,
-- and the environment layer grants the test environment's deploy identity the role.
-- Created once, by this migration, after the runner has made the table. The emulator
-- accepts the statements and keeps no role.
CREATE ROLE migrations_reader;

GRANT SELECT ON TABLE SchemaMigrations TO ROLE migrations_reader;

-- The crew's session users: the people of the Crew auth (pkg/auth/crew), one row per
-- person whichever way they sign in. PasswordHash is set for a person with a password
-- and null for one the directory alone admits.
CREATE TABLE CrewSessionUsers (
  Id                 STRING(36) NOT NULL,
  Username           STRING(MAX) NOT NULL,
  -- The form a username is unique in and looked up by. A username with an @ in it reads
  -- as an email address and is matched as the library compares two addresses: its ASCII
  -- capital letters lowercased and every other character as written (LOWER over BYTES
  -- treats its argument as ASCII), so two addresses the library tells apart are two
  -- usernames. Any other username is matched in Unicode's normalization and case folding,
  -- and normalized once more after the folding: the folding of a normalized name is not
  -- always normalized, and without that a capital written in two code points and its
  -- small letter in one would be two names.
  NormalizedUsername STRING(MAX) AS (IF(STRPOS(Username, '@') > 0, CAST(LOWER(CAST(Username AS BYTES)) AS STRING), NORMALIZE(NORMALIZE_AND_CASEFOLD(Username)))) STORED,
  -- The person's name, as people read it ("Gale Reyes"); null for none. It identifies
  -- nobody: the username does. A directory's sign-in or an invitation fills it only
  -- where the person holds none, so the person's own change stands.
  Name               STRING(MAX),
  -- The look the person chose for the pages: light, dark or as their device is set
  -- ('device'), and one of the palettes the application offers, by its id; null for none
  -- chosen. The person's own pages write it and nothing else does, so it follows them to
  -- every browser they sign in from.
  LookScheme         STRING(MAX),
  LookPalette        STRING(MAX),
  PasswordHash       STRING(MAX),
  Disabled           BOOL NOT NULL DEFAULT (FALSE),
  -- An administrator required a new password of the person: they choose it before
  -- anything else is served (the session library's forced change).
  PasswordChangeRequired BOOL NOT NULL DEFAULT (FALSE),
  -- The database's time at the insert and at the latest sign-in (null before the
  -- first); the session library writes both as commit timestamps.
  CreatedAt          TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  LastSignInAt       TIMESTAMP OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT CK_CrewSessionUsersId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
  CONSTRAINT CK_CrewSessionUsersLookScheme CHECK (LookScheme IN ('light', 'dark', 'device')),
  -- The crew's email addresses, in two states. Email is the address as the person gave
  -- it, NormalizedEmail the form uniqueness and lookups use (the address with its ASCII
  -- capital letters lowercased and every other character as written, which is how the
  -- library compares two addresses), and EmailVerifiedAt the database's time at which the
  -- person proved they read the mailbox by following a link sent to it; null while the
  -- address is unverified. An address is trusted for nothing
  -- until it is verified: code that sends a link may use an unverified address, code that
  -- relies on one requires the time. An operator may put an address on a user by hand,
  -- unverified, which reserves it: uniqueness holds among every address held, verified or
  -- not. No address is required, and the address is held apart from the username (the
  -- session library's auth set, under the auth's prefix).
  Email STRING(MAX),
  NormalizedEmail STRING(MAX) AS (CAST(LOWER(CAST(Email AS BYTES)) AS STRING)) STORED,
  EmailVerifiedAt TIMESTAMP OPTIONS (allow_commit_timestamp = true),
) PRIMARY KEY(Id);

CREATE UNIQUE INDEX CrewSessionUsersByNormalizedUsername ON CrewSessionUsers(NormalizedUsername);

-- The crew's sessions: the session library's Auth sessions (session.Auth), one table for
-- every sign-in method registered on the Crew auth. A session names its user and is not
-- held to it by a foreign key: a deleted user's sessions are ended in code, and their rows
-- stay until the timed removal takes them. UserId is null only for a role-principal
-- impersonation. ProviderSessionId is the identity provider's session id when the
-- method reports one, for front-channel logout, and ProviderSessionIssuer the issuer it
-- belongs to: a provider's session id is unique only within its issuer. Browser is the
-- name of the browser a session was signed in from ("Chrome on Android"), worked out from
-- the request's User-Agent header when the session is made, null where it was not
-- recognized. It tells a person's sessions apart on their account page and decides
-- nothing. Every column that records when
-- something happened is written with the database's commit time, never the
-- application's clock, which allow_commit_timestamp permits.
CREATE TABLE CrewSessions (
    Id                STRING(36) NOT NULL,
    Username          STRING(MAX) NOT NULL,
    Expired           BOOL NOT NULL,
    UserId            STRING(36),
    AuthenticatedAt   TIMESTAMP OPTIONS (allow_commit_timestamp = true),
    ProviderSessionId STRING(MAX),
    ProviderSessionIssuer STRING(MAX),
    Browser           STRING(MAX),
    CreatedAt         TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    UpdatedAt         TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    CONSTRAINT CK_CrewSessionsId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
) PRIMARY KEY (Id);

CREATE INDEX CrewSessions_Expired_idx
    ON CrewSessions
    (Expired DESC);

CREATE INDEX CrewSessionsByUserId ON CrewSessions(UserId);

CREATE INDEX CrewSessionsByProviderSessionId ON CrewSessions(ProviderSessionId);

-- The sessions in the order a list of them is read in, the most recently used first,
-- with the columns such a list shows, so a page of the sessions is read from the index
-- alone and stops at the page. The activity update writes it.
CREATE INDEX CrewSessionsByUpdatedAt ON CrewSessions(UpdatedAt DESC) STORING (Username, Expired, UserId, AuthenticatedAt, Browser, CreatedAt);

-- A session's row is removed 30 days after its last activity (UpdatedAt): Spanner deletes
-- it in the background, with its auth events. A session in use is never removed.
ALTER TABLE CrewSessions ADD ROW DELETION POLICY (OLDER_THAN(UpdatedAt, INTERVAL 30 DAY));

-- A sector's key is an id the create path generates, never a word a person types: it is
-- written into every row the sector owns and is the domain of every role held in it, so
-- it never changes and is never used twice. The name is what people call the sector,
-- changed like any field; the unique index below keeps two sectors from carrying one
-- name, and an application that allows that drops it.
CREATE TABLE Sectors (
  Id STRING(36) NOT NULL,
  Name STRING(MAX) NOT NULL,
  Region STRING(MAX) NOT NULL,
  Established DATE NOT NULL,
  -- When the sector was charted: the time of the commit that made the row, written by the
  -- record's create and never changed. The crew's list of sectors says it as Since.
  ChartedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  -- The sector's people enter through its directory only: no other sign-in reaches a
  -- sector whose flag is true, a password included. Half of what the sector declares
  -- about who may enter it; the other half is its row of SectorDirectories.
  DirectoryOnly BOOL NOT NULL DEFAULT (FALSE),
  -- The sector is disabled: its crew are shut out while its records stay, and nobody
  -- enters it but a super administrator. A sector is disabled before it is deleted.
  Disabled BOOL NOT NULL DEFAULT (FALSE),

  CONSTRAINT CK_Sectors_Id CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX SectorsByName ON Sectors(Name);

-- A sector's directory, the organization its people sign in through: the sign-in method
-- (google, azure, workos, oidc) and the connection the method's identities carry (a
-- Google Workspace by the name the registration gives it, a Microsoft Entra tenant by
-- its tenant id, an OpenID Connect provider by its registration's connection, as the
-- persona provider's is). Nobody types a row in: it is written from a sign-in through the directory,
-- when the sector is charted or when its marshal, signed in through it, makes it the
-- sector's. A sector has one directory and a directory belongs to one sector, which the
-- two unique indexes below hold.
-- DefaultSeat names the role a person is given in the sector when they sign in through
-- the directory and hold nothing in the sector, at every sign-in; NULL says the sector
-- admits them by invitation only.
-- AsksSecondFactor says the sector's marshal has said the directory asks its people for a
-- second factor of its own, so a sign-in through it is not asked for the mailed code.
CREATE TABLE SectorDirectories (
  Id STRING(36) NOT NULL,
  SectorId STRING(36) NOT NULL,
  Method STRING(16) NOT NULL,
  Connection STRING(MAX) NOT NULL,
  DefaultSeat STRING(64),
  AsksSecondFactor BOOL NOT NULL DEFAULT (FALSE),

  CONSTRAINT CK_SectorDirectories_Id CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
  CONSTRAINT CK_SectorDirectories_Method CHECK (Method IN ('google', 'azure', 'workos', 'oidc')),
  CONSTRAINT FK_SectorDirectories_SectorId FOREIGN KEY (SectorId) REFERENCES Sectors(Id),
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX SectorDirectoriesBySectorId ON SectorDirectories(SectorId);
CREATE UNIQUE INDEX SectorDirectoriesByMethodConnection ON SectorDirectories(Method, Connection);

-- The rows of a table that carries a sector's key are the sector's own, so they go with
-- it: the delete of a sector takes each one in code, through its resource's own delete,
-- in the transaction that deletes the sector, so its change event is written. No foreign
-- key and no interleave of these tables says ON DELETE CASCADE: rows are deleted in code
-- only, and impulse check refuses the rule (no-delete-cascade). A table that reaches its
-- sector through another row goes the same way. A record deleted by itself takes what its
-- resource declares (@deleteCascade): a wing its squadrons with their memberships and
-- passes, a hangar its passes and its ships with their refits and tasks, a refit its
-- tasks, a mission its sorties, their expenses and its documents, a sortie its expenses.
-- A record that declares nothing (a ship, a squadron) is refused while rows are under it,
-- until they are deleted or moved. A sector's directory goes the same way as the rest.
CREATE TABLE Wings (
  Id STRING(36) NOT NULL,
  SectorId STRING(36) NOT NULL,
  Name STRING(MAX) NOT NULL,

  CONSTRAINT CK_Wings_Id CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
  CONSTRAINT FK_Wings_SectorId FOREIGN KEY (SectorId) REFERENCES Sectors(Id),
) PRIMARY KEY (Id);

CREATE INDEX WingsByName ON Wings(Name);

-- The members's session users: the people of the Members auth (pkg/auth/members), one row per
-- person whichever way they sign in. PasswordHash is set for a person with a password
-- and null for one the directory alone admits.
CREATE TABLE MembersSessionUsers (
  Id                 STRING(36) NOT NULL,
  Username           STRING(MAX) NOT NULL,
  -- The form a username is unique in and looked up by. A username with an @ in it reads
  -- as an email address and is matched as the library compares two addresses: its ASCII
  -- capital letters lowercased and every other character as written (LOWER over BYTES
  -- treats its argument as ASCII), so two addresses the library tells apart are two
  -- usernames. Any other username is matched in Unicode's normalization and case folding,
  -- and normalized once more after the folding: the folding of a normalized name is not
  -- always normalized, and without that a capital written in two code points and its
  -- small letter in one would be two names.
  NormalizedUsername STRING(MAX) AS (IF(STRPOS(Username, '@') > 0, CAST(LOWER(CAST(Username AS BYTES)) AS STRING), NORMALIZE(NORMALIZE_AND_CASEFOLD(Username)))) STORED,
  -- The person's name, as people read it ("Gale Reyes"); null for none. It identifies
  -- nobody: the username does. A directory's sign-in or an invitation fills it only
  -- where the person holds none, so the person's own change stands.
  Name               STRING(MAX),
  -- The look the person chose for the pages: light, dark or as their device is set
  -- ('device'), and one of the palettes the application offers, by its id; null for none
  -- chosen. The person's own pages write it and nothing else does, so it follows them to
  -- every browser they sign in from.
  LookScheme         STRING(MAX),
  LookPalette        STRING(MAX),
  PasswordHash       STRING(MAX),
  Disabled           BOOL NOT NULL DEFAULT (FALSE),
  -- An administrator required a new password of the person: they choose it before
  -- anything else is served (the session library's forced change).
  PasswordChangeRequired BOOL NOT NULL DEFAULT (FALSE),
  -- The database's time at the insert and at the latest sign-in (null before the
  -- first); the session library writes both as commit timestamps.
  CreatedAt          TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  LastSignInAt       TIMESTAMP OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT CK_MembersSessionUsersId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
  CONSTRAINT CK_MembersSessionUsersLookScheme CHECK (LookScheme IN ('light', 'dark', 'device')),
  -- The members' email addresses, in two states. Email is the address as the person gave
  -- it, NormalizedEmail the form uniqueness and lookups use (the address with its ASCII
  -- capital letters lowercased and every other character as written, which is how the
  -- library compares two addresses), and EmailVerifiedAt the database's time at which the
  -- person proved they read the mailbox by following a link sent to it; null while the
  -- address is unverified. An address is trusted for nothing
  -- until it is verified: code that sends a link may use an unverified address, code that
  -- relies on one requires the time. An operator may put an address on a user by hand,
  -- unverified, which reserves it: uniqueness holds among every address held, verified or
  -- not. No address is required, and the address is held apart from the username (the
  -- session library's auth set, under the auth's prefix).
  Email STRING(MAX),
  NormalizedEmail STRING(MAX) AS (CAST(LOWER(CAST(Email AS BYTES)) AS STRING)) STORED,
  EmailVerifiedAt TIMESTAMP OPTIONS (allow_commit_timestamp = true),
) PRIMARY KEY(Id);

CREATE UNIQUE INDEX MembersSessionUsersByNormalizedUsername ON MembersSessionUsers(NormalizedUsername);

-- The members's sessions: the session library's Auth sessions (session.Auth), one table for
-- every sign-in method registered on the Members auth. A session names its user and is not
-- held to it by a foreign key: a deleted user's sessions are ended in code, and their rows
-- stay until the timed removal takes them. UserId is null only for a role-principal
-- impersonation. ProviderSessionId is the identity provider's session id when the
-- method reports one, for front-channel logout, and ProviderSessionIssuer the issuer it
-- belongs to: a provider's session id is unique only within its issuer. Browser is the
-- name of the browser a session was signed in from ("Chrome on Android"), worked out from
-- the request's User-Agent header when the session is made, null where it was not
-- recognized. It tells a person's sessions apart on their account page and decides
-- nothing. Every column that records when
-- something happened is written with the database's commit time, never the
-- application's clock, which allow_commit_timestamp permits.
CREATE TABLE MembersSessions (
    Id                STRING(36) NOT NULL,
    Username          STRING(MAX) NOT NULL,
    Expired           BOOL NOT NULL,
    UserId            STRING(36),
    AuthenticatedAt   TIMESTAMP OPTIONS (allow_commit_timestamp = true),
    ProviderSessionId STRING(MAX),
    ProviderSessionIssuer STRING(MAX),
    Browser           STRING(MAX),
    CreatedAt         TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    UpdatedAt         TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    CONSTRAINT CK_MembersSessionsId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
) PRIMARY KEY (Id);

CREATE INDEX MembersSessions_Expired_idx
    ON MembersSessions
    (Expired DESC);

CREATE INDEX MembersSessionsByUserId ON MembersSessions(UserId);

CREATE INDEX MembersSessionsByProviderSessionId ON MembersSessions(ProviderSessionId);

-- The sessions in the order a list of them is read in, the most recently used first,
-- with the columns such a list shows, so a page of the sessions is read from the index
-- alone and stops at the page. The activity update writes it.
CREATE INDEX MembersSessionsByUpdatedAt ON MembersSessions(UpdatedAt DESC) STORING (Username, Expired, UserId, AuthenticatedAt, Browser, CreatedAt);

-- A session's row is removed 30 days after its last activity (UpdatedAt): Spanner deletes
-- it in the background, with its auth events. A session in use is never removed.
ALTER TABLE MembersSessions ADD ROW DELETION POLICY (OLDER_THAN(UpdatedAt, INTERVAL 30 DAY));

CREATE TABLE MissionStatuses (
  Id STRING(64) NOT NULL,
  Description STRING(MAX) NOT NULL,
) PRIMARY KEY (Id);

CREATE TABLE RefitStatuses (
  Id STRING(64) NOT NULL,
  Description STRING(MAX) NOT NULL,
) PRIMARY KEY (Id);

CREATE TABLE MissionKinds (
  Id STRING(64) NOT NULL,
  Description STRING(MAX) NOT NULL,
) PRIMARY KEY (Id);

CREATE TABLE ShipRoles (
  Id STRING(64) NOT NULL,
  Description STRING(MAX) NOT NULL,
) PRIMARY KEY (Id);

CREATE TABLE Certifications (
  Id STRING(64) NOT NULL,
  Description STRING(MAX) NOT NULL,
) PRIMARY KEY (Id);

CREATE TABLE FailReasons (
  Id STRING(64) NOT NULL,
  Description STRING(MAX) NOT NULL,
) PRIMARY KEY (Id);

CREATE TABLE PassLevels (
  Id STRING(64) NOT NULL,
  Description STRING(MAX) NOT NULL,
) PRIMARY KEY (Id);

CREATE TABLE Clients (
  Id STRING(36) NOT NULL,
  Name STRING(MAX) NOT NULL,
  ContactName STRING(MAX) NOT NULL,
  ContactEmail STRING(MAX) NOT NULL,
  Trusted BOOL NOT NULL,

  CONSTRAINT CK_Clients_Id CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
  -- Insured records whether the outfit carries salvage cover: unknown until the booking
  -- desk hears from the underwriter, then yes or no. The column is nullable on purpose:
  -- the third state is the story, and it is what makes the generator type the field
  -- NullBoolean for the browser (the demo's one nullable BOOL).
  Insured BOOL,
  -- Search over resources (resource README, section 4): the schema states the facts and
  -- the generator derives the vocabulary. A hidden TOKENLIST column generated by
  -- TOKENIZE_SUBSTRING over a column, carried by the table's one search index, gives the
  -- column's field its text matches and a place in the resource's search box; a stored
  -- LOWER(col) column second in the tenant's index gives a field a case-folded startswith
  -- and nothing else.

  -- Clients: the box searches the name, the contact's name and the contact's email. The
  -- name's token column is anchored, so Name answers startswith and endswith beside
  -- contains; the other two answer contains alone. ContactEmail is PII, so a filter
  -- carrying the box posts. Clients is global, so the index is unpartitioned.
  Name_Search TOKENLIST AS (TOKENIZE_SUBSTRING(Name, relative_search_types => ['value_prefix', 'value_suffix'])) HIDDEN,
  ContactName_Search TOKENLIST AS (TOKENIZE_SUBSTRING(ContactName)) HIDDEN,
  ContactEmail_Search TOKENLIST AS (TOKENIZE_SUBSTRING(ContactEmail)) HIDDEN,
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX ClientsByName ON Clients(Name);

CREATE TABLE ShipClasses (
  Id STRING(36) NOT NULL,
  Designation STRING(MAX) NOT NULL,
  RoleId STRING(64) NOT NULL,
  Tonnage INT64 NOT NULL,
  Hardened BOOL NOT NULL,
  -- InService records whether the yards still build this hull. A class enters the catalog in
  -- service and leaves it only when somebody says so, so the column declares the yes itself: a
  -- row that names no value is in service, the generator carries the default into the browser
  -- metadata, and the console's form starts the box checked with nothing written in its config.
  InService BOOL NOT NULL DEFAULT (TRUE),

  CONSTRAINT CK_ShipClasses_Id CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
  CONSTRAINT FK_ShipClasses_RoleId FOREIGN KEY (RoleId) REFERENCES ShipRoles(Id),
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX ShipClassesByDesignation ON ShipClasses(Designation);

CREATE TABLE Pilots (
  Id STRING(36) NOT NULL,
  UserId STRING(36) NOT NULL,
  DisplayName STRING(MAX) NOT NULL,
  Clearance INT64 NOT NULL,
  FeeLimit NUMERIC NOT NULL,

  CONSTRAINT CK_Pilots_Id CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX PilotsByUserId ON Pilots(UserId);

-- A list that shows a pilot by name (a squadron's roster, the commendations desk) is
-- filtered by that name through this index.
CREATE INDEX PilotsByDisplayName ON Pilots(DisplayName);

CREATE TABLE LogbookEntries (
  Id STRING(36) NOT NULL,
  UserId STRING(36) NOT NULL,
  WrittenOn DATE NOT NULL,
  Title STRING(200) NOT NULL,
  -- ContinuesId is the earlier entry this one continues. It has no foreign key on
  -- purpose: an entry can be deleted while a later one still names it, and the later
  -- entry's change history keeps the earlier one's title.
  ContinuesId STRING(36),
  Entry STRING(MAX) NOT NULL,

  CONSTRAINT CK_LogbookEntries_Id CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
  CONSTRAINT FK_LogbookEntries_UserId FOREIGN KEY (UserId) REFERENCES CrewSessionUsers(Id)
) PRIMARY KEY (Id);

CREATE INDEX LogbookEntriesByUserIdWrittenOn ON LogbookEntries(UserId, WrittenOn DESC);

CREATE TABLE ClientContacts (
  Id STRING(36) NOT NULL,
  UserId STRING(36) NOT NULL,
  ClientId STRING(36) NOT NULL,
  DisplayName STRING(MAX) NOT NULL,

  CONSTRAINT CK_ClientContacts_Id CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
  CONSTRAINT FK_ClientContacts_ClientId FOREIGN KEY (ClientId) REFERENCES Clients(Id),
  -- ClientContacts: the display name a client's box also searches (@searchAlso on Client).
  -- The index stores ClientId, the foreign key the branch joins the contact to its client
  -- through, so a matching contact yields its client's key from the index alone.
  DisplayName_Search TOKENLIST AS (TOKENIZE_SUBSTRING(DisplayName)) HIDDEN,
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX ClientContactsByUserId ON ClientContacts(UserId);

CREATE TABLE PilotCertifications (
  UserId STRING(36) NOT NULL,
  CertificationId STRING(64) NOT NULL,

  CONSTRAINT FK_PilotCertifications_CertificationId FOREIGN KEY (CertificationId) REFERENCES Certifications(Id),
) PRIMARY KEY (UserId, CertificationId);

CREATE TABLE Squadrons (
  Id STRING(36) NOT NULL,
  WingId STRING(36) NOT NULL,
  Name STRING(MAX) NOT NULL,

  CONSTRAINT CK_Squadrons_Id CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
  CONSTRAINT FK_Squadrons_WingId FOREIGN KEY (WingId) REFERENCES Wings(Id),
  -- Callsigns are the handles a squadron answers to on the open channel, filed by the sector
  -- marshal: a nullable ARRAY<STRING(16)> column typed by the plain []string in the resource
  -- struct, where NULL (the squadron has not filed yet) and an empty array (it flies silent
  -- and says so) are different answers. Nullable so the two can be told apart; a Go slice
  -- has one form, so the struct's field takes its nullability from this column, the
  -- generated request struct carries nullable:"true", and a null in a PATCH writes the
  -- column back to NULL. Spanner cannot index an ARRAY column, so the field carries no
  -- allow_filter and no list filters or sorts by it.
  Callsigns ARRAY<STRING(16)>,
  Name_Search TOKENLIST AS (TOKENIZE_SUBSTRING(Name, relative_search_types => ['value_prefix', 'value_suffix'])) HIDDEN,
) PRIMARY KEY (Id);

CREATE INDEX SquadronsByName ON Squadrons(Name);

CREATE TABLE SquadronMemberships (
  SquadronId STRING(36) NOT NULL,
  UserId STRING(36) NOT NULL,

  CONSTRAINT FK_SquadronMemberships_SquadronId FOREIGN KEY (SquadronId) REFERENCES Squadrons(Id),
) PRIMARY KEY (SquadronId, UserId);

CREATE INDEX SquadronMembershipsByUserId ON SquadronMemberships(UserId);

CREATE TABLE Hangars (
  Id STRING(36) NOT NULL,
  SectorId STRING(36) NOT NULL,
  Name STRING(MAX) NOT NULL,
  Zone STRING(MAX) NOT NULL,

  CONSTRAINT CK_Hangars_Id CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
  CONSTRAINT FK_Hangars_SectorId FOREIGN KEY (SectorId) REFERENCES Sectors(Id),
  -- Hangars: the prefix fact alone. The lowercased name sits after the sector in an
  -- index, so a startswith on Name seeks that index with the sector bound; a hangar's name
  -- joins no box, since the table has no search index.
  Name_Lower STRING(MAX) AS (LOWER(Name)) STORED,
) PRIMARY KEY (Id);

-- HangarPasses: who a hangar is open to. A pass names one holder, a person, a squadron or
-- a group of the crew, at a level (visit, or run) and until it expires; no expiry is a
-- standing pass. The two subject sets the resource struct declares read this table: the
-- hangars open to the requester and the hangars the requester runs, each through a pass
-- in their own name, in the name of a squadron they fly with or in the name of a group
-- they are in. A pass goes with its hangar and with the wing of its squadron, in code
-- (Hangar and Wing declare it). The foreign key to CrewGroups is added below that table.
-- A squadron that holds a pass is not deleted until the pass is. Its foreign key to its
-- hangar holds the sector beside the hangar's id, so a pass never names another sector's
-- hangar. The holder check counts the three columns and takes exactly one; an empty
-- UserId names nobody and is not counted.
CREATE TABLE HangarPasses (
  Id STRING(36) NOT NULL,
  SectorId STRING(36) NOT NULL,
  HangarId STRING(36) NOT NULL,
  UserId STRING(36),
  SquadronId STRING(36),
  GroupId STRING(36),
  LevelId STRING(64) NOT NULL,
  ExpiresAt TIMESTAMP,

  CONSTRAINT CK_HangarPasses_Id CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
  CONSTRAINT CK_HangarPasses_Holder CHECK (IF(UserId IS NULL OR UserId = '', 0, 1) + IF(SquadronId IS NULL, 0, 1) + IF(GroupId IS NULL, 0, 1) = 1),
  CONSTRAINT FK_HangarPasses_SectorId FOREIGN KEY (SectorId) REFERENCES Sectors(Id),
  CONSTRAINT FK_HangarPasses_HangarIdSectorId FOREIGN KEY (HangarId, SectorId) REFERENCES Hangars(Id, SectorId),
  CONSTRAINT FK_HangarPasses_SquadronId FOREIGN KEY (SquadronId) REFERENCES Squadrons(Id),
  CONSTRAINT FK_HangarPasses_LevelId FOREIGN KEY (LevelId) REFERENCES PassLevels(Id),
) PRIMARY KEY (Id);

-- The lookups a check of the pass sets makes, one for each column a pass names its holder
-- by: the sector, then the holder, then the hangar the set yields. Without them the
-- generator warns, naming each (SubjectSetIndexWarning).
CREATE INDEX HangarPassesBySectorIdUserIdHangarId ON HangarPasses(SectorId, UserId, HangarId);

CREATE INDEX HangarPassesBySectorIdSquadronIdHangarId ON HangarPasses(SectorId, SquadronId, HangarId);

CREATE INDEX HangarPassesBySectorIdGroupIdHangarId ON HangarPasses(SectorId, GroupId, HangarId);

-- The list's own order: a sector's passes by hangar.
CREATE INDEX HangarPassesBySectorIdHangarId ON HangarPasses(SectorId, HangarId);

CREATE TABLE Ships (
  Id STRING(36) NOT NULL,
  HangarId STRING(36) NOT NULL,
  ClassId STRING(36) NOT NULL,
  Registry STRING(16) NOT NULL,
  Name STRING(MAX) NOT NULL,
  LastRefitAt TIMESTAMP OPTIONS (allow_commit_timestamp = true),
  UpdatedAt TIMESTAMP OPTIONS (allow_commit_timestamp = true),

  CONSTRAINT CK_Ships_Id CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
  CONSTRAINT FK_Ships_HangarId FOREIGN KEY (HangarId) REFERENCES Hangars(Id),
  CONSTRAINT FK_Ships_ClassId FOREIGN KEY (ClassId) REFERENCES ShipClasses(Id),
  -- CargoBays is the tonnage each of a ship's cargo bays takes, in order: an ARRAY<INT64>
  -- column, which the generator types number[] in the console's interface and metadata, one
  -- member of the display-type vocabulary the client's union lists. NOT NULL with an empty
  -- array as the default: a ship with no bays carries [], never NULL, a create that says
  -- nothing about bays gets none, and the struct's []int64 matches the column as the
  -- nullability check reads it (pointers and Null wrappers only). Spanner has no array
  -- equality and cannot index an ARRAY column, so the field carries no allow_filter and no
  -- list filters or sorts by it.
  CargoBays ARRAY<INT64> NOT NULL DEFAULT (ARRAY<INT64>[]),
  -- TransponderKey is the key a ship's transponder signs its answers with: a secret. The
  -- resource declares it conditions:"secret" and types it resource.Secret, so it is
  -- written and never served, its change record names a change of it without the value, and
  -- the column holds it encrypted: BYTES, with room for the 64 bytes a key may be and the
  -- 42 sealing adds (the version of the application secret that sealed it, the random
  -- number drawn for the write, and the check).
  TransponderKey BYTES(106),
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX ShipsByRegistry ON Ships(Registry);

CREATE TABLE Missions (
  Id STRING(36) NOT NULL,
  SectorId STRING(36) NOT NULL,
  ClientId STRING(36) NOT NULL,
  KindId STRING(64) NOT NULL,
  Title STRING(MAX) NOT NULL,
  Brief STRING(MAX),
  Hazard INT64 NOT NULL,
  Fee NUMERIC NOT NULL,
  Deadline TIMESTAMP NOT NULL,
  RequiredCertId STRING(64),
  -- BookedByUserId is who booked the mission: the id of their account, which is what the
  -- permission store names a person by and what the grants compare (bookedBy = subject).
  -- BookedByName is that person's username as it was when the row was written, for people
  -- to read: an account id is never shown, and a username may change afterwards.
  BookedByUserId STRING(36) NOT NULL,
  BookedByName STRING(320) NOT NULL,
  AssignedSquadronId STRING(36),
  StatusId STRING(64) NOT NULL,
  Notes STRING(MAX),
  Settlement NUMERIC,

  CONSTRAINT CK_Missions_Id CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
  CONSTRAINT FK_Missions_SectorId FOREIGN KEY (SectorId) REFERENCES Sectors(Id),
  CONSTRAINT FK_Missions_ClientId FOREIGN KEY (ClientId) REFERENCES Clients(Id),
  CONSTRAINT FK_Missions_KindId FOREIGN KEY (KindId) REFERENCES MissionKinds(Id),
  CONSTRAINT FK_Missions_RequiredCertId FOREIGN KEY (RequiredCertId) REFERENCES Certifications(Id),
  CONSTRAINT FK_Missions_AssignedSquadronId FOREIGN KEY (AssignedSquadronId) REFERENCES Squadrons(Id),
  CONSTRAINT FK_Missions_StatusId FOREIGN KEY (StatusId) REFERENCES MissionStatuses(Id),
  BriefingTemplateId STRING(64),
  -- The hazard scale is 1..5. The create validator (MissionCreateValidator) answers the rule
  -- as 400 naming the field before anything is buffered; the update path has no validator,
  -- so this constraint is what refuses an update to hazard 9, at commit, and the library
  -- answers the refusal as 400 in a sentence that says the mission in words. It is the demo's
  -- only CHECK a request can reach: the others guard server-minted ids.
  CONSTRAINT CK_Missions_Hazard CHECK (Hazard BETWEEN 1 AND 5),
  -- Missions: the title as text and the deadline as a date (YYYYMMDD in UTC, the zone the
  -- day is read in: a timestamp's token column names its zone, since the database's
  -- default is not UTC), partitioned by the sector, so a search reads one sector's tokens.
  Title_Search TOKENLIST AS (TOKENIZE_SUBSTRING(Title)) HIDDEN,
  Deadline_Search TOKENLIST AS (TOKENIZE_SUBSTRING(FORMAT_TIMESTAMP('%Y%m%d', Deadline, 'UTC'))) HIDDEN,
) PRIMARY KEY (Id);

CREATE TABLE Sorties (
  Id STRING(36) NOT NULL,
  MissionId STRING(36) NOT NULL,
  ShipId STRING(36) NOT NULL,
  PilotUserId STRING(36) NOT NULL,
  LaunchedAt TIMESTAMP NOT NULL,
  ReturnedAt TIMESTAMP,
  Debrief STRING(MAX),

  CONSTRAINT CK_Sorties_Id CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
  CONSTRAINT FK_Sorties_MissionId FOREIGN KEY (MissionId) REFERENCES Missions(Id),
  CONSTRAINT FK_Sorties_ShipId FOREIGN KEY (ShipId) REFERENCES Ships(Id),
) PRIMARY KEY (Id);

CREATE TABLE SortieExpenses (
  Id STRING(36) NOT NULL,
  SortieId STRING(36) NOT NULL,
  Category STRING(MAX) NOT NULL,
  Amount NUMERIC NOT NULL,
  Note STRING(MAX),

  CONSTRAINT CK_SortieExpenses_Id CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
  CONSTRAINT FK_SortieExpenses_SortieId FOREIGN KEY (SortieId) REFERENCES Sorties(Id),
) PRIMARY KEY (Id);

CREATE TABLE Refits (
  Id STRING(36) NOT NULL,
  ShipId STRING(36) NOT NULL,
  StatusId STRING(64) NOT NULL,
  Estimate NUMERIC,
  InspectedAt TIMESTAMP OPTIONS (allow_commit_timestamp = true),
  -- OpenedByUserId is the id of the account of whoever opened the refit, and OpenedByName their
  -- username as it was then, as Missions.BookedByUserId and BookedByName are.
  OpenedByUserId STRING(36) NOT NULL,
  OpenedByName STRING(320) NOT NULL,
  Notes STRING(MAX),

  CONSTRAINT CK_Refits_Id CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
  CONSTRAINT FK_Refits_ShipId FOREIGN KEY (ShipId) REFERENCES Ships(Id),
  CONSTRAINT FK_Refits_StatusId FOREIGN KEY (StatusId) REFERENCES RefitStatuses(Id),
) PRIMARY KEY (Id);

CREATE TABLE RefitTasks (
  Id STRING(36) NOT NULL,
  TaskNumber INT64 NOT NULL,
  Instructions STRING(MAX) NOT NULL,
  Done BOOL NOT NULL DEFAULT (FALSE),
  Notes STRING(MAX),

  CONSTRAINT FK_RefitTasks_Id FOREIGN KEY (Id) REFERENCES Refits(Id),
  PhotoKey STRING(36),
) PRIMARY KEY (Id, TaskNumber),
  INTERLEAVE IN PARENT Refits;

CREATE TABLE Consignments (
  Id STRING(36) NOT NULL,
  SectorId STRING(36) NOT NULL,
  ClientId STRING(36) NOT NULL,
  BondCode STRING(MAX) NOT NULL,
  Description STRING(MAX) NOT NULL,
  Mass FLOAT64 NOT NULL,
  ExpiresOn DATE NOT NULL,
  ReleasedAt TIMESTAMP,

  CONSTRAINT CK_Consignments_Id CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
  CONSTRAINT FK_Consignments_SectorId FOREIGN KEY (SectorId) REFERENCES Sectors(Id),
  CONSTRAINT FK_Consignments_ClientId FOREIGN KEY (ClientId) REFERENCES Clients(Id),
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX ConsignmentsByBondCode ON Consignments(BondCode);

CREATE TABLE DroidReports (
  Id STRING(36) NOT NULL,
  SectorId STRING(36) NOT NULL,
  ShipId STRING(36) NOT NULL,
  Subsystem STRING(MAX) NOT NULL,
  Reading FLOAT64 NOT NULL,
  RecordedAt TIMESTAMP NOT NULL,

  CONSTRAINT CK_DroidReports_Id CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
  CONSTRAINT FK_DroidReports_SectorId FOREIGN KEY (SectorId) REFERENCES Sectors(Id),
  CONSTRAINT FK_DroidReports_ShipId FOREIGN KEY (ShipId) REFERENCES Ships(Id),
  -- Frame is the telemetry frame as the droid's firmware sent it, a JSON document the
  -- service does not model, stored verbatim: typed in Go by telemetry.Frame, a type declared
  -- over json.RawMessage in the droid link's own package, whose JSON and Spanner methods the
  -- generator writes there (WithTypes). Nullable: the seeded readings and a droid on old
  -- firmware send none.
  Frame JSON,
) PRIMARY KEY (Id);

CREATE TABLE DistressCalls (
  Id STRING(36) NOT NULL,
  SectorId STRING(36) NOT NULL,
  Summary STRING(MAX) NOT NULL,
  Severity INT64 NOT NULL,
  CallerContact STRING(MAX),
  Transcript STRING(MAX),
  CaseNumber STRING(MAX) NOT NULL,
  -- FiledByUserId is the id of the account of whoever filed the call, a crew member's or a
  -- client's (filedBy = subject), and FiledByName their username as it was then.
  FiledByUserId STRING(36) NOT NULL,
  FiledByName STRING(320) NOT NULL,

  CONSTRAINT CK_DistressCalls_Id CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
  CONSTRAINT FK_DistressCalls_SectorId FOREIGN KEY (SectorId) REFERENCES Sectors(Id),
  Position JSON,
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX DistressCallsBySectorIdCaseNumber ON DistressCalls(SectorId, CaseNumber);

-- DistressRelays: a message passed along about a distress call, and the answers to it. A
-- relay names its call by the case number an operator reads out, a column of DistressCalls
-- that is not its key, and an answer names the relay it answers, a row of this same table.
-- A case number is unique within a sector (DistressCallsBySectorIdCaseNumber), and the
-- relay's foreign key to its call holds the sector beside the case number, so a relay never
-- names another sector's call. An answer's foreign key to the relay it answers holds the
-- sector beside that relay's id in the same way, so an answer never names another
-- sector's relay.
-- Neither foreign key carries a delete rule: a call's delete takes its relays, and a
-- relay's delete its answers, in code (the two resource structs declare it).
CREATE TABLE DistressRelays (
  Id STRING(36) NOT NULL,
  SectorId STRING(36) NOT NULL,
  CaseNumber STRING(MAX) NOT NULL,
  AnswersRelayId STRING(36),
  Message STRING(MAX) NOT NULL,
  -- RelayedByName is the username of whoever passed the message along, as it was then.
  RelayedByName STRING(320) NOT NULL,
  RelayedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),

  CONSTRAINT CK_DistressRelays_Id CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
  CONSTRAINT FK_DistressRelays_SectorId FOREIGN KEY (SectorId) REFERENCES Sectors(Id),
  CONSTRAINT FK_DistressRelays_SectorIdCaseNumber FOREIGN KEY (SectorId, CaseNumber) REFERENCES DistressCalls(SectorId, CaseNumber),
  CONSTRAINT FK_DistressRelays_AnswersRelayIdSectorId FOREIGN KEY (AnswersRelayId, SectorId) REFERENCES DistressRelays(Id, SectorId),
) PRIMARY KEY (Id);

-- A call's page lists its relays by the case number, and a sector's relays list in the
-- order they were passed along: each with the sector bound first.
CREATE INDEX DistressRelaysBySectorIdCaseNumber ON DistressRelays(SectorId, CaseNumber);

CREATE INDEX DistressRelaysBySectorIdRelayedAt ON DistressRelays(SectorId, RelayedAt);

CREATE TABLE MissionDocuments (
  Id STRING(36) NOT NULL,
  MissionId STRING(36) NOT NULL,
  Title STRING(MAX) NOT NULL,
  FileName STRING(MAX) NOT NULL,
  ContentType STRING(MAX) NOT NULL,
  Size INT64 NOT NULL,
  StoreKey STRING(36) NOT NULL,
  -- UploadedByUserId is the id of the account of whoever attached the document, and
  -- UploadedByName their username as it was then.
  UploadedByUserId STRING(36) NOT NULL,
  UploadedByName STRING(MAX) NOT NULL,
  UploadedAt TIMESTAMP NOT NULL,

  CONSTRAINT CK_MissionDocuments_Id CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
  CONSTRAINT FK_MissionDocuments_MissionId FOREIGN KEY (MissionId) REFERENCES Missions(Id),
  -- Two JSON columns typed by application types: Provenance, a plain struct whose
  -- TypeScript interface the generator derives, and Position, a GeoJSON Point whose
  -- TypeScript type the Go type declares with @typescript. Both nullable: a document filed
  -- before the origin was recorded has none, and a call relayed by voice names no point.
  Provenance JSON,
  -- Digest is the SHA-256 of a mission document's stored bytes, recorded by the upload
  -- method from the file the frame streamed: a BYTES column, which the generator types as
  -- one string in both clients' interfaces (encoding/json carries it as base64) with
  -- display type bytes. NOT NULL: every document is digested as it is filed, and nothing
  -- else writes the table. Added nullable, then constrained, the two-step form Spanner
  -- accepts for a NOT NULL column on an existing table.
  Digest BYTES(32) NOT NULL,
) PRIMARY KEY (Id);

CREATE INDEX MissionDocumentsByMissionId ON MissionDocuments(MissionId);

-- The crew's impersonation record: the view-as and act-as-role session the watch desk
-- lists, joined into every crew session read. StartedAt and EndedAt are written with the
-- database's commit time, which allow_commit_timestamp permits; ExpiresAt is the
-- mint route's deadline, written as given.
CREATE TABLE CrewSessionImpersonations (
    SessionId        STRING(36) NOT NULL,
    ActorUsername    STRING(MAX) NOT NULL,
    ActorUserId      STRING(36),
    ActorRealm       STRING(MAX),
    SourceSessionId  STRING(36),
    PrincipalKind    STRING(16) NOT NULL,
    PrincipalUserId  STRING(MAX),
    PrincipalUsername STRING(MAX),
    PrincipalRole    STRING(MAX),
    Mask             STRING(MAX),
    Reason           STRING(MAX),
    StartedAt        TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    ExpiresAt        TIMESTAMP NOT NULL,
    EndedAt          TIMESTAMP OPTIONS (allow_commit_timestamp = true),
    EndReason        STRING(16),
    CONSTRAINT CK_CrewSessionImpersonationsSessionId CHECK (REGEXP_CONTAINS(SessionId, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
    CONSTRAINT CK_CrewSessionImpersonationsPrincipalKind CHECK (PrincipalKind IN ('User', 'Role')),
) PRIMARY KEY (SessionId);

CREATE INDEX CrewSessionImpersonations_ActorUsername_idx
    ON CrewSessionImpersonations
    (ActorUsername, StartedAt DESC);

CREATE INDEX CrewSessionImpersonations_PrincipalUserId_idx
    ON CrewSessionImpersonations
    (PrincipalUserId, StartedAt DESC);

-- The Watch desk's As column is filtered by this index. Nothing in the session library
-- reads it.
CREATE INDEX CrewSessionImpersonations_PrincipalUsername_idx
    ON CrewSessionImpersonations
    (PrincipalUsername, StartedAt DESC);

-- Tenant-leading indexes for the bare-tenant resources that list in a declared order:
-- each list reads its page off the index instead of sorting the sector's partition.
-- DroidReports keeps none on purpose; it is the registered demonstration of the
-- generator's index warning.
CREATE INDEX MissionsBySectorIdDeadline ON Missions(SectorId, Deadline);

-- Missions is listed across sectors too (@listAcrossTenants): that list has no one
-- sector to seek to, so it reads its page off an index in its own order, which stores
-- the sector so the filter on the sector is answered from the index.
CREATE INDEX MissionsByDeadline ON Missions(Deadline) STORING (SectorId);

CREATE INDEX HangarsBySectorIdName ON Hangars(SectorId, Name);

CREATE INDEX WingsBySectorIdName ON Wings(SectorId, Name);

CREATE INDEX ConsignmentsBySectorIdReleasedAt ON Consignments(SectorId, ReleasedAt DESC);

CREATE INDEX DistressCallsBySectorIdSeverity ON DistressCalls(SectorId, Severity DESC);

-- Both auths' access tables take the shape the access library reads. Where a row is held is
-- the (Kind, Axis, DomainId) triple, Kind one of global, domain, or every, so a membership or a
-- custom role held in every sector is one row that reaches a sector created later too.
-- UserRoles stands alone rather than under Roles: a membership names a release default role,
-- which has no Roles row, and an index led by the user serves the listing of everything one
-- login holds. The statements are the library's own
-- (spannerstore.New(db, spannerstore.WithPrefix("Crew")).DDL(), likewise Members).
CREATE TABLE CrewRoles (
  Kind STRING(16) NOT NULL,
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  Role STRING(128) NOT NULL,
  Description STRING(MAX) NOT NULL,
  UpdatedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT CrewRolesKind CHECK (Kind IN ('global', 'domain', 'every')),
) PRIMARY KEY (Kind, Axis, DomainId, Role);

CREATE TABLE CrewUserRoles (
  Kind STRING(16) NOT NULL,
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  Role STRING(128) NOT NULL,
  UserId STRING(320) NOT NULL,
  StartsAt TIMESTAMP,
  EndsAt TIMESTAMP,
  Reason STRING(MAX),
  CreatedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT CrewUserRolesKind CHECK (Kind IN ('global', 'domain', 'every')),
) PRIMARY KEY (Kind, Axis, DomainId, Role, UserId);

CREATE INDEX CrewUserRolesByUserId ON CrewUserRoles (UserId, Kind, Axis, DomainId) STORING (StartsAt, EndsAt);

CREATE TABLE CrewRoleGrants (
  Kind STRING(16) NOT NULL,
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  Role STRING(128) NOT NULL,
  Permission STRING(64) NOT NULL,
  Resource STRING(128) NOT NULL,
  Field STRING(128) NOT NULL,
  Condition STRING(MAX) NOT NULL,
  UpdatedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT CrewRoleGrantsKind CHECK (Kind IN ('global', 'domain', 'every')),
) PRIMARY KEY (Kind, Axis, DomainId, Role, Permission, Resource, Field, Condition),
  INTERLEAVE IN PARENT CrewRoles ON DELETE CASCADE;

-- The groups of people: a group holds roles the way a person does, and a person in it holds
-- them wherever the group does. A group is kept for the whole application or in one sector
-- (Kind global or domain); its members and the roles it holds each name it by its id, so a
-- group goes only once both are empty.
CREATE TABLE CrewGroups (
  Id STRING(36) NOT NULL,
  Kind STRING(16) NOT NULL,
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  Name STRING(128) NOT NULL,
  Description STRING(MAX) NOT NULL,
  UpdatedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT CrewGroupsKind CHECK (Kind IN ('global', 'domain')),
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX CrewGroupsByName ON CrewGroups (Kind, Axis, DomainId, Name) STORING (Description);

-- A hangar pass may name a group as its holder. The foreign key keeps a pass from naming
-- a group that is gone.
ALTER TABLE HangarPasses ADD CONSTRAINT FK_HangarPasses_GroupId FOREIGN KEY (GroupId) REFERENCES CrewGroups (Id);

CREATE TABLE CrewGroupMembers (
  GroupId STRING(36) NOT NULL,
  UserId STRING(320) NOT NULL,
  StartsAt TIMESTAMP,
  EndsAt TIMESTAMP,
  CreatedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT CrewGroupMembersGroup FOREIGN KEY (GroupId) REFERENCES CrewGroups (Id),
) PRIMARY KEY (GroupId, UserId);

CREATE INDEX CrewGroupMembersByUserId ON CrewGroupMembers (UserId, GroupId) STORING (StartsAt, EndsAt);

CREATE TABLE CrewGroupRoles (
  GroupId STRING(36) NOT NULL,
  Kind STRING(16) NOT NULL,
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  Role STRING(128) NOT NULL,
  StartsAt TIMESTAMP,
  EndsAt TIMESTAMP,
  CreatedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT CrewGroupRolesKind CHECK (Kind IN ('global', 'domain', 'every')),
  CONSTRAINT CrewGroupRolesGroup FOREIGN KEY (GroupId) REFERENCES CrewGroups (Id),
) PRIMARY KEY (GroupId, Kind, Axis, DomainId, Role);

CREATE INDEX CrewGroupRolesByScope ON CrewGroupRoles (Kind, Axis, DomainId, Role) STORING (StartsAt, EndsAt);

CREATE TABLE CrewRecordUserRoles (
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  Resource STRING(128) NOT NULL,
  RecordId STRING(MAX) NOT NULL,
  Role STRING(128) NOT NULL,
  UserId STRING(320) NOT NULL,
  StartsAt TIMESTAMP,
  EndsAt TIMESTAMP,
  CreatedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
) PRIMARY KEY (Axis, DomainId, Resource, RecordId, Role, UserId);

CREATE INDEX CrewRecordUserRolesByUserId ON CrewRecordUserRoles (UserId, Axis, DomainId) STORING (StartsAt, EndsAt);

CREATE TABLE CrewRecordGroupRoles (
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  Resource STRING(128) NOT NULL,
  RecordId STRING(MAX) NOT NULL,
  Role STRING(128) NOT NULL,
  GroupId STRING(36) NOT NULL,
  StartsAt TIMESTAMP,
  EndsAt TIMESTAMP,
  CreatedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT CrewRecordGroupRolesGroup FOREIGN KEY (GroupId) REFERENCES CrewGroups (Id),
) PRIMARY KEY (Axis, DomainId, Resource, RecordId, Role, GroupId);

CREATE INDEX CrewRecordGroupRolesByGroupId ON CrewRecordGroupRoles (GroupId);

CREATE TABLE CrewDomainUsers (
  Kind STRING(16) NOT NULL,
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  UserId STRING(320) NOT NULL,
  GroupId STRING(36) NOT NULL,
  Role STRING(128) NOT NULL,
  Resource STRING(128) NOT NULL,
  RecordId STRING(MAX) NOT NULL,
  StartsAt TIMESTAMP,
  EndsAt TIMESTAMP,
  CONSTRAINT CrewDomainUsersKind CHECK (Kind IN ('domain', 'every')),
) PRIMARY KEY (Kind, Axis, DomainId, UserId, GroupId, Role, Resource, RecordId);

CREATE INDEX CrewDomainUsersByGroupId ON CrewDomainUsers (GroupId, UserId);

CREATE TABLE CrewPolicyChanges (
  Kind STRING(16) NOT NULL,
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  ChangedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT CrewPolicyChangesKind CHECK (Kind IN ('global', 'domain', 'every')),
) PRIMARY KEY (Kind, Axis, DomainId);

CREATE TABLE MembersRoles (
  Kind STRING(16) NOT NULL,
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  Role STRING(128) NOT NULL,
  Description STRING(MAX) NOT NULL,
  UpdatedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT MembersRolesKind CHECK (Kind IN ('global', 'domain', 'every')),
) PRIMARY KEY (Kind, Axis, DomainId, Role);

CREATE TABLE MembersUserRoles (
  Kind STRING(16) NOT NULL,
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  Role STRING(128) NOT NULL,
  UserId STRING(320) NOT NULL,
  StartsAt TIMESTAMP,
  EndsAt TIMESTAMP,
  Reason STRING(MAX),
  CreatedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT MembersUserRolesKind CHECK (Kind IN ('global', 'domain', 'every')),
) PRIMARY KEY (Kind, Axis, DomainId, Role, UserId);

CREATE INDEX MembersUserRolesByUserId ON MembersUserRoles (UserId, Kind, Axis, DomainId) STORING (StartsAt, EndsAt);

CREATE TABLE MembersRoleGrants (
  Kind STRING(16) NOT NULL,
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  Role STRING(128) NOT NULL,
  Permission STRING(64) NOT NULL,
  Resource STRING(128) NOT NULL,
  Field STRING(128) NOT NULL,
  Condition STRING(MAX) NOT NULL,
  UpdatedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT MembersRoleGrantsKind CHECK (Kind IN ('global', 'domain', 'every')),
) PRIMARY KEY (Kind, Axis, DomainId, Role, Permission, Resource, Field, Condition),
  INTERLEAVE IN PARENT MembersRoles ON DELETE CASCADE;

-- The members' store holds the group tables as every store does, and they stay empty: the
-- directory writes a member's roles at every sign-in, and its own groups do that job.
CREATE TABLE MembersGroups (
  Id STRING(36) NOT NULL,
  Kind STRING(16) NOT NULL,
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  Name STRING(128) NOT NULL,
  Description STRING(MAX) NOT NULL,
  UpdatedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT MembersGroupsKind CHECK (Kind IN ('global', 'domain')),
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX MembersGroupsByName ON MembersGroups (Kind, Axis, DomainId, Name) STORING (Description);

CREATE TABLE MembersGroupMembers (
  GroupId STRING(36) NOT NULL,
  UserId STRING(320) NOT NULL,
  StartsAt TIMESTAMP,
  EndsAt TIMESTAMP,
  CreatedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT MembersGroupMembersGroup FOREIGN KEY (GroupId) REFERENCES MembersGroups (Id),
) PRIMARY KEY (GroupId, UserId);

CREATE INDEX MembersGroupMembersByUserId ON MembersGroupMembers (UserId, GroupId) STORING (StartsAt, EndsAt);

CREATE TABLE MembersGroupRoles (
  GroupId STRING(36) NOT NULL,
  Kind STRING(16) NOT NULL,
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  Role STRING(128) NOT NULL,
  StartsAt TIMESTAMP,
  EndsAt TIMESTAMP,
  CreatedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT MembersGroupRolesKind CHECK (Kind IN ('global', 'domain', 'every')),
  CONSTRAINT MembersGroupRolesGroup FOREIGN KEY (GroupId) REFERENCES MembersGroups (Id),
) PRIMARY KEY (GroupId, Kind, Axis, DomainId, Role);

CREATE INDEX MembersGroupRolesByScope ON MembersGroupRoles (Kind, Axis, DomainId, Role) STORING (StartsAt, EndsAt);

CREATE TABLE MembersRecordUserRoles (
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  Resource STRING(128) NOT NULL,
  RecordId STRING(MAX) NOT NULL,
  Role STRING(128) NOT NULL,
  UserId STRING(320) NOT NULL,
  StartsAt TIMESTAMP,
  EndsAt TIMESTAMP,
  CreatedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
) PRIMARY KEY (Axis, DomainId, Resource, RecordId, Role, UserId);

CREATE INDEX MembersRecordUserRolesByUserId ON MembersRecordUserRoles (UserId, Axis, DomainId) STORING (StartsAt, EndsAt);

CREATE TABLE MembersRecordGroupRoles (
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  Resource STRING(128) NOT NULL,
  RecordId STRING(MAX) NOT NULL,
  Role STRING(128) NOT NULL,
  GroupId STRING(36) NOT NULL,
  StartsAt TIMESTAMP,
  EndsAt TIMESTAMP,
  CreatedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT MembersRecordGroupRolesGroup FOREIGN KEY (GroupId) REFERENCES MembersGroups (Id),
) PRIMARY KEY (Axis, DomainId, Resource, RecordId, Role, GroupId);

CREATE INDEX MembersRecordGroupRolesByGroupId ON MembersRecordGroupRoles (GroupId);

CREATE TABLE MembersDomainUsers (
  Kind STRING(16) NOT NULL,
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  UserId STRING(320) NOT NULL,
  GroupId STRING(36) NOT NULL,
  Role STRING(128) NOT NULL,
  Resource STRING(128) NOT NULL,
  RecordId STRING(MAX) NOT NULL,
  StartsAt TIMESTAMP,
  EndsAt TIMESTAMP,
  CONSTRAINT MembersDomainUsersKind CHECK (Kind IN ('domain', 'every')),
) PRIMARY KEY (Kind, Axis, DomainId, UserId, GroupId, Role, Resource, RecordId);

CREATE INDEX MembersDomainUsersByGroupId ON MembersDomainUsers (GroupId, UserId);

CREATE TABLE MembersPolicyChanges (
  Kind STRING(16) NOT NULL,
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  ChangedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT MembersPolicyChangesKind CHECK (Kind IN ('global', 'domain', 'every')),
) PRIMARY KEY (Kind, Axis, DomainId);

-- The delete tokens: one row for each delete a person was asked about and may go ahead
-- with, written when the question passes and deleted with the record. The statements are
-- the library's own (resource.DeleteTokensDDL(resource.SpannerDBType)), which a test pins.
CREATE TABLE DeleteTokens (
  Id STRING(MAX) NOT NULL,
  TableName STRING(MAX) NOT NULL,
  RowKey STRING(MAX) NOT NULL,
  SessionId STRING(MAX) NOT NULL,
  PrincipalUser STRING(MAX),
  PrincipalRole STRING(MAX),
  CreatedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp=true),
  ExpiresAt TIMESTAMP NOT NULL,
) PRIMARY KEY (Id);

ALTER TABLE DeleteTokens ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 1 DAY));

-- The feature flags: one row per flag the resources package declares (a resource.Feature
-- constant), written by the deploy's resource.MigrateFeatures and flipped by SetFeature;
-- FeatureFlagChanges records every flip in the same commit. The statements are the
-- library's own (resource.FeatureFlagsDDL(resource.SpannerDBType)), which a test pins.
CREATE TABLE FeatureFlags (
  Name STRING(64) NOT NULL,
  Description STRING(MAX) NOT NULL,
  Enabled BOOL NOT NULL,
  UpdatedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  UpdatedBy STRING(MAX) NOT NULL,
) PRIMARY KEY (Name);

CREATE TABLE FeatureFlagChanges (
  Name STRING(64) NOT NULL,
  ChangedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  Enabled BOOL NOT NULL,
  Auth STRING(MAX),
  ActorUserId STRING(MAX),
  ActorUsername STRING(MAX),
  PrincipalUserId STRING(MAX),
  PrincipalUsername STRING(MAX),
  PrincipalRole STRING(MAX),
  SessionId STRING(MAX),
  Process STRING(MAX),
  Rpc STRING(MAX),
) PRIMARY KEY (Name, ChangedAt);

-- Commendations is the commendations desk: a citation on a pilot's record for a sortie
-- flown well, filed by headquarters. It is the one resource behind a feature flag
-- (pkg/resources/features.go, Commendations): the table and the grants ship with the
-- release whether or not the flag is on, and the flag decides whether the desk exists
-- for the API and the browser. AwardedAt is the commit timestamp of the create. PilotId
-- leads an index with the award time, so one pilot's citations list in award order off
-- the index.
CREATE TABLE Commendations (
  Id STRING(36) NOT NULL,
  PilotId STRING(36) NOT NULL,
  Citation STRING(MAX) NOT NULL,
  -- AwardedByUserId is the id of the account of whoever filed the citation, and AwardedByName
  -- their username as it was then.
  AwardedByUserId STRING(36) NOT NULL,
  AwardedByName STRING(320) NOT NULL,
  AwardedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),

  CONSTRAINT CK_Commendations_Id CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
  CONSTRAINT FK_Commendations_PilotId FOREIGN KEY (PilotId) REFERENCES Pilots(Id),
) PRIMARY KEY (Id);

CREATE INDEX CommendationsByPilotIdAwardedAt ON Commendations(PilotId, AwardedAt DESC);

-- The crew's identity links: which provider subject is which person. A Crew session
-- user holds one row per registration they have signed in through (the Google
-- registration's subject under its method and connection), keyed uniquely so a
-- subject links to one person, and deleting the person deletes the links. CreatedAt
-- and LastUsedAt are written with the database's commit time.
CREATE TABLE CrewSessionIdentities (
    Id          STRING(36) NOT NULL,
    UserId      STRING(36) NOT NULL,
    Method      STRING(MAX) NOT NULL,
    Connection  STRING(MAX) NOT NULL,
    Subject     STRING(MAX) NOT NULL,
    Tenant      STRING(MAX),
    EmailAtLink STRING(MAX),
    CreatedAt   TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    LastUsedAt  TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    CONSTRAINT CK_CrewSessionIdentitiesId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
    CONSTRAINT FK_CrewSessionIdentities_CrewSessionUsers FOREIGN KEY (UserId) REFERENCES CrewSessionUsers (Id) ON DELETE CASCADE,
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX CrewSessionIdentitiesByKey ON CrewSessionIdentities(Method, Connection, Subject);

-- A person's links, with the columns a list of them shows, so a list that reaches the
-- links through their people reads the index and no row of the table.
CREATE INDEX CrewSessionIdentitiesByUserId ON CrewSessionIdentities(UserId) STORING (Method, Connection, Subject, Tenant, EmailAtLink, CreatedAt, LastUsedAt);

-- The crew's auth events: how each session was authenticated, one row per sign-in or
-- step (the method, its registration, and the provider's own amr claims), which the
-- session read reports beside the session. Not interleaved: an interleaved child's
-- key must begin with the parent's, so the events reference their session through a
-- cascading foreign key instead. OccurredAt is written with the database's commit time.
CREATE TABLE CrewSessionAuthEvents (
    SessionId  STRING(36) NOT NULL,
    Seq        INT64 NOT NULL,
    Method     STRING(MAX) NOT NULL,
    Connection STRING(MAX),
    IdpAmr     ARRAY<STRING(MAX)>,
    OccurredAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    CONSTRAINT FK_CrewSessionAuthEvents_CrewSessions FOREIGN KEY (SessionId) REFERENCES CrewSessions (Id) ON DELETE CASCADE,
) PRIMARY KEY (SessionId, Seq);

-- The crew's pending sign-ins: a sign-in that waits for a password confirmation or the
-- application's MFA step, held server-side. The browser's pending cookie carries only
-- an opaque token; TokenHash is its SHA-256. A row is live until ExpiresAt or until a
-- completion, cancellation or replacement consumes it (ConsumedAt), once. CreatedAt and
-- ConsumedAt are written with the database's commit time; ExpiresAt is the library's
-- deadline, written as given. PasswordProof is the SHA-256 of the password hash a
-- password sign-in was compared against, never the hash itself, null for a sign-in no
-- password proved: a row that carries one is inserted only while its user still holds
-- that password, and completes only while they do.
CREATE TABLE CrewSessionPendingSignIns (
    Id                STRING(36) NOT NULL,
    TokenHash         BYTES(32) NOT NULL,
    Step              STRING(16) NOT NULL,
    Registration      STRING(MAX) NOT NULL,
    Method            STRING(MAX) NOT NULL,
    Connection        STRING(MAX) NOT NULL,
    Subject           STRING(MAX) NOT NULL,
    Email             STRING(MAX) NOT NULL,
    EmailVerified     BOOL NOT NULL,
    Name              STRING(MAX) NOT NULL,
    IdpAmr            ARRAY<STRING(MAX)>,
    Claims            BYTES(MAX),
    SignInName        STRING(MAX) NOT NULL,
    Guest             BOOL NOT NULL,
    Organization      STRING(MAX) NOT NULL,
    UserId            STRING(36),
    Username          STRING(MAX) NOT NULL,
    PasswordProof     BYTES(32),
    Tenant            STRING(MAX) NOT NULL,
    Events            BYTES(MAX) NOT NULL,
    RoleNames         ARRAY<STRING(MAX)>,
    Factors           ARRAY<STRING(MAX)>,
    ReturnUrl         STRING(MAX) NOT NULL,
    ProviderSessionId STRING(MAX),
    ProviderSessionIssuer STRING(MAX),
    CreatedAt         TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    ExpiresAt         TIMESTAMP NOT NULL,
    ConsumedAt        TIMESTAMP OPTIONS (allow_commit_timestamp = true),
    CONSTRAINT CK_CrewSessionPendingSignInsId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
    CONSTRAINT CK_CrewSessionPendingSignInsStep CHECK (Step IN ('confirmation', 'mfa')),
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX CrewSessionPendingSignInsByTokenHash ON CrewSessionPendingSignIns(TokenHash);

CREATE INDEX CrewSessionPendingSignInsByExpiresAt ON CrewSessionPendingSignIns(ExpiresAt);

-- A pending sign-in's row is removed one day after it expired (ExpiresAt), consumed or
-- not: Spanner deletes it in the background, with its sign-in codes.
ALTER TABLE CrewSessionPendingSignIns ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 1 DAY));

-- The members's identity links: which provider subject is which person. A Members session
-- user holds one row per registration they have signed in through (the Google
-- registration's subject under its method and connection), keyed uniquely so a
-- subject links to one person, and deleting the person deletes the links. CreatedAt
-- and LastUsedAt are written with the database's commit time.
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

-- The members's auth events: how each session was authenticated, one row per sign-in or
-- step (the method, its registration, and the provider's own amr claims), which the
-- session read reports beside the session. Not interleaved: an interleaved child's
-- key must begin with the parent's, so the events reference their session through a
-- cascading foreign key instead. OccurredAt is written with the database's commit time.
CREATE TABLE MembersSessionAuthEvents (
    SessionId  STRING(36) NOT NULL,
    Seq        INT64 NOT NULL,
    Method     STRING(MAX) NOT NULL,
    Connection STRING(MAX),
    IdpAmr     ARRAY<STRING(MAX)>,
    OccurredAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    CONSTRAINT FK_MembersSessionAuthEvents_MembersSessions FOREIGN KEY (SessionId) REFERENCES MembersSessions (Id) ON DELETE CASCADE,
) PRIMARY KEY (SessionId, Seq);

-- The members's pending sign-ins: a sign-in that waits for a password confirmation or the
-- application's MFA step, held server-side. The browser's pending cookie carries only
-- an opaque token; TokenHash is its SHA-256. A row is live until ExpiresAt or until a
-- completion, cancellation or replacement consumes it (ConsumedAt), once. CreatedAt and
-- ConsumedAt are written with the database's commit time; ExpiresAt is the library's
-- deadline, written as given. PasswordProof is the SHA-256 of the password hash a
-- password sign-in was compared against, never the hash itself, null for a sign-in no
-- password proved: a row that carries one is inserted only while its user still holds
-- that password, and completes only while they do.
CREATE TABLE MembersSessionPendingSignIns (
    Id                STRING(36) NOT NULL,
    TokenHash         BYTES(32) NOT NULL,
    Step              STRING(16) NOT NULL,
    Registration      STRING(MAX) NOT NULL,
    Method            STRING(MAX) NOT NULL,
    Connection        STRING(MAX) NOT NULL,
    Subject           STRING(MAX) NOT NULL,
    Email             STRING(MAX) NOT NULL,
    EmailVerified     BOOL NOT NULL,
    Name              STRING(MAX) NOT NULL,
    IdpAmr            ARRAY<STRING(MAX)>,
    Claims            BYTES(MAX),
    SignInName        STRING(MAX) NOT NULL,
    Guest             BOOL NOT NULL,
    Organization      STRING(MAX) NOT NULL,
    UserId            STRING(36),
    Username          STRING(MAX) NOT NULL,
    PasswordProof     BYTES(32),
    Tenant            STRING(MAX) NOT NULL,
    Events            BYTES(MAX) NOT NULL,
    RoleNames         ARRAY<STRING(MAX)>,
    Factors           ARRAY<STRING(MAX)>,
    ReturnUrl         STRING(MAX) NOT NULL,
    ProviderSessionId STRING(MAX),
    ProviderSessionIssuer STRING(MAX),
    CreatedAt         TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    ExpiresAt         TIMESTAMP NOT NULL,
    ConsumedAt        TIMESTAMP OPTIONS (allow_commit_timestamp = true),
    CONSTRAINT CK_MembersSessionPendingSignInsId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
    CONSTRAINT CK_MembersSessionPendingSignInsStep CHECK (Step IN ('confirmation', 'mfa')),
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX MembersSessionPendingSignInsByTokenHash ON MembersSessionPendingSignIns(TokenHash);

CREATE INDEX MembersSessionPendingSignInsByExpiresAt ON MembersSessionPendingSignIns(ExpiresAt);

-- A pending sign-in's row is removed one day after it expired (ExpiresAt), consumed or
-- not: Spanner deletes it in the background, with its sign-in codes.
ALTER TABLE MembersSessionPendingSignIns ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 1 DAY));

-- The crew's sign-in attempts: the password method's attempt limiter counts the failed
-- attempts on one name, known or not, within a window, and the lock those failures
-- earned (the session library's auth set, under the auth's
-- prefix). The row is keyed by the submitted name as the users table normalizes
-- usernames, never by the user row, so an unknown name is counted exactly as a known
-- one. Failures counts in the window ending at WindowEndsAt; LockedUntil is set once
-- Failures reached the limit, and the name is refused until then. A success, an MFA
-- completion or a password change deletes the row. The mail the auth sends is counted
-- here too, under the address. UpdatedAt takes the commit time; WindowEndsAt and
-- LockedUntil are deadlines, written as given. EndsAt is the moment the row stops
-- counting: the end of its window or of its lock, whichever is later, worked out by the
-- database.
CREATE TABLE CrewSessionSignInAttempts (
    Name         STRING(MAX) NOT NULL,
    Failures     INT64 NOT NULL,
    WindowEndsAt TIMESTAMP NOT NULL,
    LockedUntil  TIMESTAMP,
    UpdatedAt    TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    EndsAt       TIMESTAMP AS (GREATEST(WindowEndsAt, IFNULL(LockedUntil, WindowEndsAt))) STORED,
) PRIMARY KEY (Name);

-- A sign-in attempts row is removed one day after it stopped counting (EndsAt). A lock that
-- still holds is never removed, however long it lasts.
ALTER TABLE CrewSessionSignInAttempts ADD ROW DELETION POLICY (OLDER_THAN(EndsAt, INTERVAL 1 DAY));

-- The crew's sign-in methods: what an administrator chose, in the running application,
-- for one sign-in method of the auth, keyed by the name the method is registered under
-- (the session library's auth set, under the auth's prefix).
-- OpenSignUp says the method admits a person who holds no account and no invitation,
-- and OpenedFor whom the method admitted when it was opened, as its registration spells
-- its audience: the row opens the method for that audience alone, so a registration
-- widened in code since is invite only until it is opened again. DefaultRole names the
-- role such a person is given with their account, and holds nothing here, where a person
-- who signs up charts a sector of their own. A method with
-- no row is invite only, so the table starts empty and every method starts invite only.
-- SelfServiceReset, read on the password method's row alone, says a person may ask at
-- the sign-in page for a link that resets their own password; it starts false, and with
-- no row nobody may. UpdatedAt takes the commit time.
CREATE TABLE CrewSessionSignInMethods (
    Name             STRING(MAX) NOT NULL,
    OpenSignUp       BOOL NOT NULL,
    OpenedFor        STRING(MAX),
    DefaultRole      STRING(MAX),
    SelfServiceReset BOOL NOT NULL DEFAULT (false),
    UpdatedAt        TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
) PRIMARY KEY (Name);

-- The crew's sign-in settings: what an administrator chose, in the running application,
-- for the whole auth (the session library's auth set, under the
-- auth's prefix). The table holds at most one row, under the one name it takes ('auth').
-- RequireSecondFactor says everyone is asked for a second factor when they sign in, and
-- RememberBrowserDays for how many days a browser a person asked to be remembered skips
-- the code, 0 for browsers that are not remembered. With no row the second factor is
-- required and a browser is remembered for 30 days, so the table starts empty. UpdatedAt
-- takes the commit time.
CREATE TABLE CrewSessionSignInSettings (
    Name                STRING(MAX) NOT NULL,
    RequireSecondFactor BOOL NOT NULL,
    RememberBrowserDays INT64 NOT NULL,
    UpdatedAt           TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    CONSTRAINT CK_CrewSessionSignInSettingsName CHECK (Name = 'auth'),
) PRIMARY KEY (Name);

-- The crew's audit log: one row for each act that changes an account, who holds what, or
-- how people sign in (the session library's auth set, under the
-- auth's prefix). A row holds parts and no sentence: when, the act by its fixed name, who
-- acted, whom or what it was done to, the tenant it was done in, the role, the group, the
-- old and new value and the period where the act has them, and the reason where there was
-- one. Each name is kept as it was when the act happened, beside its id. No row holds a
-- password, a token, a code or a link. Rows are written by the library alone and never
-- changed. An application that keeps them for a period adds the row deletion policy the
-- auditlog package gives (Spanner); on PostgreSQL the store removes them as it writes.
CREATE TABLE CrewSessionAuditRecords (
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
  CONSTRAINT CK_CrewSessionAuditRecordsId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
) PRIMARY KEY (Id);

CREATE INDEX CrewSessionAuditRecordsByCreatedAt ON CrewSessionAuditRecords(CreatedAt DESC);

CREATE NULL_FILTERED INDEX CrewSessionAuditRecordsByTenant ON CrewSessionAuditRecords(TenantId, CreatedAt DESC);

CREATE UNIQUE NULL_FILTERED INDEX CrewSessionUsersByNormalizedEmail ON CrewSessionUsers(NormalizedEmail);

-- The username as written is unique. The index is in the order a list of people is read
-- in, by username, and carries the columns such a list shows and the normalized
-- username, by which the list reads until when a person's sign-in is locked, so a page
-- of people can be read from it alone.
CREATE UNIQUE INDEX CrewSessionUsersByUsername ON CrewSessionUsers(Username) STORING (Name, Email, EmailVerifiedAt, Disabled, PasswordChangeRequired, CreatedAt, LastSignInAt, NormalizedUsername);

-- The crew's mail links: the single-use links the auth mails (the session library's
-- auth set, under the auth's prefix). A row is one link: an invitation
-- to an address, carrying the roles its acceptance gives, the place they are held in
-- (TenantId for one sector, EveryTenant for every sector, neither for the whole
-- application: the acceptance gives each role there and nowhere else) and who sent it,
-- or, for an invitation that brings an organization in, the sector its first sign-in
-- makes (NewTenant, a JSON document: the sector's name, whether it is entered through its
-- directory only, and its details; null on every other link);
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
CREATE TABLE CrewSessionMailLinks (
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
    CONSTRAINT CK_CrewSessionMailLinksId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
    CONSTRAINT CK_CrewSessionMailLinksKind CHECK (Kind IN ('invitation', 'verification', 'sign-up', 'first-password', 'password-reset', 'address-change')),
    CONSTRAINT FK_CrewSessionMailLinks_CrewSessionUsers FOREIGN KEY (UserId) REFERENCES CrewSessionUsers (Id) ON DELETE CASCADE,
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX CrewSessionMailLinksByTokenHash ON CrewSessionMailLinks(TokenHash);

CREATE INDEX CrewSessionMailLinksByKind ON CrewSessionMailLinks(Kind, ConsumedAt, ExpiresAt);

-- A person's links of one kind are read through this index, by the address they were mailed to.
CREATE INDEX CrewSessionMailLinksByNormalizedEmail ON CrewSessionMailLinks(NormalizedEmail, Kind);

-- A sector's links, newest first, with every column of the table a sector's list of its
-- invitations reads: a page of that list reads its own rows from the index and no row of
-- the table. The name of an invitation's sender comes from the users table, by the
-- sender's id. A link that names no sector is not in it.
CREATE NULL_FILTERED INDEX CrewSessionMailLinksByTenantId ON CrewSessionMailLinks(TenantId, Kind, CreatedAt DESC) STORING (Email, Name, RoleNames, InvitedByUserId, ExpiresAt, ConsumedAt, MailFailedAt, WithdrawnAt);

-- A mail link's row is removed 30 days after the link expired (ExpiresAt), used or not.
ALTER TABLE CrewSessionMailLinks ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 30 DAY));

-- The members' sign-in attempts: the password method's attempt limiter counts the failed
-- attempts on one name, known or not, within a window, and the lock those failures
-- earned (the session library's auth set, under the auth's
-- prefix). The row is keyed by the submitted name as the users table normalizes
-- usernames, never by the user row, so an unknown name is counted exactly as a known
-- one. Failures counts in the window ending at WindowEndsAt; LockedUntil is set once
-- Failures reached the limit, and the name is refused until then. A success, an MFA
-- completion or a password change deletes the row. The mail the auth sends is counted
-- here too, under the address. UpdatedAt takes the commit time; WindowEndsAt and
-- LockedUntil are deadlines, written as given. EndsAt is the moment the row stops
-- counting: the end of its window or of its lock, whichever is later, worked out by the
-- database.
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

-- The members' sign-in methods: what an administrator chose, in the running application,
-- for one sign-in method of the auth, keyed by the name the method is registered under
-- (the session library's auth set, under the auth's prefix).
-- OpenSignUp says the method admits a person who holds no account and no invitation,
-- and OpenedFor whom the method admitted when it was opened, as its registration spells
-- its audience: the row opens the method for that audience alone, so a registration
-- widened in code since is invite only until it is opened again. DefaultRole names the
-- role such a person is given with their account, and holds nothing here, where a person
-- who signs up charts a sector of their own. A method with
-- no row is invite only, so the table starts empty and every method starts invite only.
-- SelfServiceReset, read on the password method's row alone, says a person may ask at
-- the sign-in page for a link that resets their own password; it starts false, and with
-- no row nobody may. UpdatedAt takes the commit time.
CREATE TABLE MembersSessionSignInMethods (
    Name             STRING(MAX) NOT NULL,
    OpenSignUp       BOOL NOT NULL,
    OpenedFor        STRING(MAX),
    DefaultRole      STRING(MAX),
    SelfServiceReset BOOL NOT NULL DEFAULT (false),
    UpdatedAt        TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
) PRIMARY KEY (Name);

-- The members' sign-in settings: what an administrator chose, in the running application,
-- for the whole auth (the session library's auth set, under the
-- auth's prefix). The table holds at most one row, under the one name it takes ('auth').
-- RequireSecondFactor says everyone is asked for a second factor when they sign in, and
-- RememberBrowserDays for how many days a browser a person asked to be remembered skips
-- the code, 0 for browsers that are not remembered. With no row the second factor is
-- required and a browser is remembered for 30 days, so the table starts empty. UpdatedAt
-- takes the commit time.
CREATE TABLE MembersSessionSignInSettings (
    Name                STRING(MAX) NOT NULL,
    RequireSecondFactor BOOL NOT NULL,
    RememberBrowserDays INT64 NOT NULL,
    UpdatedAt           TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    CONSTRAINT CK_MembersSessionSignInSettingsName CHECK (Name = 'auth'),
) PRIMARY KEY (Name);

-- The members's audit log: one row for each act that changes an account, who holds what,
-- or how people sign in (the session library's auth set, under the
-- auth's prefix). A row holds parts and no sentence: when, the act by its fixed name, who
-- acted, whom or what it was done to, the tenant it was done in, the role, the group, the
-- old and new value and the period where the act has them, and the reason where there was
-- one. Each name is kept as it was when the act happened, beside its id. No row holds a
-- password, a token, a code or a link. Rows are written by the library alone and never
-- changed. An application that keeps them for a period adds the row deletion policy the
-- auditlog package gives (Spanner); on PostgreSQL the store removes them as it writes.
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

CREATE UNIQUE NULL_FILTERED INDEX MembersSessionUsersByNormalizedEmail ON MembersSessionUsers(NormalizedEmail);

-- The username as written is unique. The index is in the order a list of people is read
-- in, by username, and carries the columns such a list shows and the normalized
-- username, by which the list reads until when a person's sign-in is locked, so a page
-- of people can be read from it alone.
CREATE UNIQUE INDEX MembersSessionUsersByUsername ON MembersSessionUsers(Username) STORING (Name, Email, EmailVerifiedAt, Disabled, PasswordChangeRequired, CreatedAt, LastSignInAt, NormalizedUsername);

-- The members' mail links: the single-use links the auth mails (the session library's
-- auth set, under the auth's prefix). A row is one link: an invitation
-- to an address, carrying the roles its acceptance gives, the place they are held in
-- (TenantId for one sector, EveryTenant for every sector, neither for the whole
-- application: the acceptance gives each role there and nowhere else) and who sent it,
-- or, for an invitation that brings an organization in, the sector its first sign-in
-- makes (NewTenant, a JSON document: the sector's name, whether it is entered through its
-- directory only, and its details; null on every other link);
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

-- A sector's links, newest first, with every column of the table a sector's list of its
-- invitations reads: a page of that list reads its own rows from the index and no row of
-- the table. The name of an invitation's sender comes from the users table, by the
-- sender's id. A link that names no sector is not in it.
CREATE NULL_FILTERED INDEX MembersSessionMailLinksByTenantId ON MembersSessionMailLinks(TenantId, Kind, CreatedAt DESC) STORING (Email, Name, RoleNames, InvitedByUserId, ExpiresAt, ConsumedAt, MailFailedAt, WithdrawnAt);

-- A mail link's row is removed 30 days after the link expired (ExpiresAt), used or not.
ALTER TABLE MembersSessionMailLinks ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 30 DAY));

-- The crew's tokens: the bearer credentials of the droids outlet (the session library's
-- auth set, under the auth's prefix). A row is one credential: an
-- application token a crew member issued to a program of their own, the droid service
-- account's configured key seeded as one, or the access or refresh token of a device
-- grant a command-line client obtained with a crew member's approval; the client holds
-- an opaque secret and the row keeps its hash. A token acts as its user (UserId) on the
-- one machine outlet it was issued for (Outlet) and is live while it is not revoked and
-- not expired. A device grant's tokens share a family (FamilyId), and every successor a refresh
-- exchange issues joins it, so a rotated refresh token presented again revokes the
-- family at once (RevokedReason 'reuse'). CreatedAt, LastUsedAt and RevokedAt take the
-- commit time; ExpiresAt is the library's deadline, written as given. A token goes with
-- its user.
CREATE TABLE CrewSessionTokens (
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
    CONSTRAINT CK_CrewSessionTokensId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
    CONSTRAINT CK_CrewSessionTokensKind CHECK (Kind IN ('application', 'access', 'refresh')),
    CONSTRAINT CK_CrewSessionTokensRevokedReason CHECK (RevokedReason IS NULL OR RevokedReason IN ('revoked', 'rotated', 'reuse', 'user')),
    CONSTRAINT FK_CrewSessionTokens_CrewSessionUsers FOREIGN KEY (UserId) REFERENCES CrewSessionUsers (Id) ON DELETE CASCADE,
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX CrewSessionTokensByTokenHash ON CrewSessionTokens(TokenHash);

CREATE INDEX CrewSessionTokensByUser ON CrewSessionTokens(UserId, RevokedAt, ExpiresAt);

CREATE INDEX CrewSessionTokensByFamilyId ON CrewSessionTokens(FamilyId, RevokedAt);

-- A token's row is removed 30 days after the token expired (ExpiresAt), revoked or not. A
-- refresh token that was rotated stays until then, so one presented again before it
-- expires is still caught as a reuse.
ALTER TABLE CrewSessionTokens ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 30 DAY));

-- The crew's device codes: the device authorizations command-line clients start for
-- the droids outlet (RFC 8628; the session library's auth set,
-- under the auth's prefix). The client holds the opaque device code and the row keeps
-- its hash; the crew member is shown the user code, normalized here. A row is pending
-- until a signed-in crew member approves it (ApprovedAt, UserId) or denies it
-- (DeniedAt), or it expires; an approved row is consumed once (ConsumedAt), when the
-- client's poll redeems it for its tokens. LastPolledAt holds the client to the polling
-- interval. The time columns but ExpiresAt take the commit time. An approved code goes
-- with its user.
CREATE TABLE CrewSessionDeviceCodes (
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
    CONSTRAINT CK_CrewSessionDeviceCodesId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
    CONSTRAINT FK_CrewSessionDeviceCodes_CrewSessionUsers FOREIGN KEY (UserId) REFERENCES CrewSessionUsers (Id) ON DELETE CASCADE,
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX CrewSessionDeviceCodesByHash ON CrewSessionDeviceCodes(DeviceCodeHash);

CREATE INDEX CrewSessionDeviceCodesByUserCode ON CrewSessionDeviceCodes(UserCode, ExpiresAt);

-- A device code's row is removed one day after the code expired (ExpiresAt), whether it
-- was approved, denied or never decided.
ALTER TABLE CrewSessionDeviceCodes ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 1 DAY));

-- The crew's second factor (the session library's auth set, under the
-- auth's prefix): the sign-in codes and the trusted devices. A factor code is one code
-- mailed for a pending sign-in (PendingId): the mail carries the code and the row keeps
-- its hash; the row is live while it is not consumed and not expired, Attempts counts the
-- wrong codes entered against it, and a new code for the same pending sign-in consumes
-- the earlier one. A code mailed for an invitation names it (InvitationId) and accepts
-- that one alone; every other code names none. A trusted device is a browser a crew
-- member asked to be remembered
-- after a code (UserId): the browser holds an opaque token in the crew-trusted cookie and
-- the row keeps its hash; it stands in for the factor while it is not revoked and not
-- expired, and headquarters revokes every browser of a person's from the user-management
-- surface. A code goes with its pending sign-in and a device with its user. CreatedAt,
-- ConsumedAt, LastUsedAt and RevokedAt take the commit time; ExpiresAt is the library's
-- deadline, written as given.
CREATE TABLE CrewSessionFactorCodes (
    Id         STRING(36) NOT NULL,
    PendingId  STRING(36) NOT NULL,
    Email      STRING(MAX) NOT NULL,
    CodeHash   BYTES(32) NOT NULL,
    Attempts   INT64 NOT NULL,
    CreatedAt  TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    ExpiresAt  TIMESTAMP NOT NULL,
    ConsumedAt TIMESTAMP OPTIONS (allow_commit_timestamp = true),
    InvitationId STRING(36),
    CONSTRAINT CK_CrewSessionFactorCodesId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
    CONSTRAINT FK_CrewSessionFactorCodes_CrewSessionPendingSignIns FOREIGN KEY (PendingId) REFERENCES CrewSessionPendingSignIns (Id) ON DELETE CASCADE,
) PRIMARY KEY (Id);

CREATE INDEX CrewSessionFactorCodesByPending ON CrewSessionFactorCodes(PendingId, ConsumedAt, ExpiresAt);

CREATE TABLE CrewSessionTrustedDevices (
    Id         STRING(36) NOT NULL,
    UserId     STRING(36) NOT NULL,
    TokenHash  BYTES(32) NOT NULL,
    CreatedAt  TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    ExpiresAt  TIMESTAMP NOT NULL,
    LastUsedAt TIMESTAMP OPTIONS (allow_commit_timestamp = true),
    RevokedAt  TIMESTAMP OPTIONS (allow_commit_timestamp = true),
    CONSTRAINT CK_CrewSessionTrustedDevicesId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
    CONSTRAINT FK_CrewSessionTrustedDevices_CrewSessionUsers FOREIGN KEY (UserId) REFERENCES CrewSessionUsers (Id) ON DELETE CASCADE,
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX CrewSessionTrustedDevicesByTokenHash ON CrewSessionTrustedDevices(TokenHash);

CREATE INDEX CrewSessionTrustedDevicesByUser ON CrewSessionTrustedDevices(UserId, RevokedAt);

-- A trusted device's row is removed 30 days after it expired (ExpiresAt), revoked or not.
ALTER TABLE CrewSessionTrustedDevices ADD ROW DELETION POLICY (OLDER_THAN(ExpiresAt, INTERVAL 30 DAY));

-- The members' second factor (the session library's auth set, under the
-- auth's prefix): the sign-in codes mailed for a pending sign-in and the browsers a
-- member asked to be remembered after one, shaped as the crew's.
-- A member whose company directory attests for them is
-- never mailed a code, so these tables fill only where the fleet does not administer
-- the directory.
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

CREATE SEARCH INDEX ClientsSearch ON Clients(Name_Search, ContactName_Search, ContactEmail_Search);

CREATE SEARCH INDEX ClientContactsSearch ON ClientContacts(DisplayName_Search) STORING (ClientId);

CREATE SEARCH INDEX SquadronsSearch ON Squadrons(Name_Search);

CREATE SEARCH INDEX MissionsSearch ON Missions(Title_Search, Deadline_Search) PARTITION BY SectorId;

-- A filter by the client's name, on the missions and on the mission board, comes back to
-- the missions through ClientId: this index answers it.
CREATE INDEX MissionsBySectorIdClientId ON Missions(SectorId, ClientId);

CREATE INDEX HangarsBySectorIdNameLower ON Hangars(SectorId, Name_Lower);

-- The rows the schema owns, after every table: the runner sends each run of DDL as one batch
-- and each run of DML as one transaction, so with these last the file is one of each.

INSERT INTO MissionStatuses (Id, Description) VALUES ('open', 'Open');

INSERT INTO MissionStatuses (Id, Description) VALUES ('claimed', 'Claimed');

INSERT INTO MissionStatuses (Id, Description) VALUES ('underway', 'Underway');

INSERT INTO MissionStatuses (Id, Description) VALUES ('on_hold', 'On hold');

INSERT INTO MissionStatuses (Id, Description) VALUES ('completed', 'Completed');

INSERT INTO MissionStatuses (Id, Description) VALUES ('failed', 'Failed');

INSERT INTO MissionStatuses (Id, Description) VALUES ('stood_down', 'Stood down');

INSERT INTO RefitStatuses (Id, Description) VALUES ('docked', 'Docked');

INSERT INTO RefitStatuses (Id, Description) VALUES ('inspected', 'Inspected');

INSERT INTO RefitStatuses (Id, Description) VALUES ('in_refit', 'In refit');

INSERT INTO RefitStatuses (Id, Description) VALUES ('flight_test', 'Flight test');

INSERT INTO RefitStatuses (Id, Description) VALUES ('cleared', 'Cleared');

INSERT INTO RefitStatuses (Id, Description) VALUES ('scrapped', 'Scrapped');

INSERT INTO MissionKinds (Id, Description) VALUES ('rescue', 'Rescue');

INSERT INTO MissionKinds (Id, Description) VALUES ('salvage', 'Salvage');

INSERT INTO MissionKinds (Id, Description) VALUES ('escort', 'Escort');

INSERT INTO MissionKinds (Id, Description) VALUES ('courier', 'Courier');

INSERT INTO ShipRoles (Id, Description) VALUES ('cutter', 'Cutter');

INSERT INTO ShipRoles (Id, Description) VALUES ('tender', 'Tender');

INSERT INTO ShipRoles (Id, Description) VALUES ('tug', 'Tug');

INSERT INTO ShipRoles (Id, Description) VALUES ('medevac', 'Medevac');

INSERT INTO Certifications (Id, Description) VALUES ('deep_space', 'Deep space');

INSERT INTO Certifications (Id, Description) VALUES ('hazmat', 'Hazardous materials');

INSERT INTO Certifications (Id, Description) VALUES ('escort', 'Escort');

INSERT INTO Certifications (Id, Description) VALUES ('salvage', 'Salvage');

INSERT INTO FailReasons (Id, Description) VALUES ('unrecoverable', 'Unrecoverable');

INSERT INTO FailReasons (Id, Description) VALUES ('solar_weather', 'Solar weather');

INSERT INTO FailReasons (Id, Description) VALUES ('aborted', 'Aborted');

INSERT INTO FailReasons (Id, Description) VALUES ('recalled', 'Recalled');

INSERT INTO PassLevels (Id, Description) VALUES ('visit', 'Visit');

INSERT INTO PassLevels (Id, Description) VALUES ('run', 'Run');
