-- The base set: the sessions and the users. The auth set applies on top of it.
--
-- The driver writes every column that records when something happened with the
-- database's commit time (spanner.CommitTimestamp in a mutation,
-- PENDING_COMMIT_TIMESTAMP() in DML), never with the application's clock, so a host
-- clock that runs ahead of Spanner's cannot be refused as a timestamp in the future.
-- Such a write needs allow_commit_timestamp on the column: without it the driver's
-- writes fail.

CREATE TABLE Sessions (
    Id         STRING(36) NOT NULL,
    Username   STRING(MAX) NOT NULL,
    Expired    BOOL NOT NULL,
    CreatedAt  TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    UpdatedAt  TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    CONSTRAINT CK_SessionsId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
) PRIMARY KEY (Id);

CREATE INDEX Sessions_Expired_idx
    ON Sessions
    (Expired DESC);

-- A session's row is removed 30 days after its last activity (UpdatedAt). Spanner
-- deletes it in the background, with the rows that reference it by a cascading foreign
-- key (its auth events, its custom session data). A session in use is never removed:
-- every request it serves moves UpdatedAt. One idle that long is dead whatever the
-- timeout, which the library holds to 30 days at most.
ALTER TABLE Sessions ADD ROW DELETION POLICY (OLDER_THAN(UpdatedAt, INTERVAL 30 DAY));

CREATE TABLE SessionUsers (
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
  PasswordHash       STRING(MAX),
  Disabled           BOOL NOT NULL DEFAULT (FALSE),
  -- An administrator required a new password of the user: they choose it before
  -- anything else is served.
  PasswordChangeRequired BOOL NOT NULL DEFAULT (FALSE),
  -- The database's time at the insert and at the latest sign-in (null before the
  -- first); the driver writes both as commit timestamps.
  CreatedAt          TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  LastSignInAt       TIMESTAMP OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT CK_SessionUsersId CHECK (REGEXP_CONTAINS(Id, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
) PRIMARY KEY(Id);

CREATE UNIQUE INDEX SessionUsersByNormalizedUsername ON SessionUsers(NormalizedUsername);
