-- The base set: the sessions and the users. The auth set applies on top of it.
BEGIN;

-- Table: Sessions
--
-- UpdatedOn is the UTC day of a session's last activity (UpdatedAt), worked out by the
-- database. PostgreSQL has no row deletion policy, so the store removes a session's row
-- once UpdatedOn is more than 30 days back, with the rows that reference it by a
-- cascading foreign key, as it writes a new session: a sign-in, a Preauth store's
-- Login, a session the application starts, an impersonated session. It reads the
-- sessions that are due by this index. The removal reads the day, not UpdatedAt:
-- UpdatedOn changes once a day for a session in use, so on this set alone the activity
-- update, the most frequent write there is, changes no column an index holds and writes
-- no index while its row's page has room. The auth set indexes the sessions by UpdatedAt
-- as well, for a list of them by last use, and with it the activity update writes the
-- table's indexes. A session in use is never removed: every request it serves moves
-- UpdatedAt.
CREATE TABLE "Sessions"
(
    "Id" UUID NOT NULL,
    "Username" character varying NOT NULL,
    "CreatedAt" timestamp with time zone NOT NULL,
    "UpdatedAt" timestamp with time zone NOT NULL,
    "Expired" boolean NOT NULL,
    "UpdatedOn" date GENERATED ALWAYS AS (("UpdatedAt" AT TIME ZONE 'UTC')::date) STORED,
    CONSTRAINT "Sessions_pkey" PRIMARY KEY ("Id")
);

CREATE INDEX "Sessions_Expired_idx"
    ON "Sessions" USING btree
    ("Expired" ASC NULLS LAST);
CREATE INDEX "Sessions_UpdatedOn_idx" ON "Sessions" USING btree ("UpdatedOn");

-- Table: SessionUsers
CREATE TABLE "SessionUsers" (
  "Id"            UUID NOT NULL,
  "Username"      character varying NOT NULL,
  -- The form a username is unique in and looked up by. A username with an @ in it reads
  -- as an email address and is matched as the library compares two addresses: its ASCII
  -- capital letters lowercased and every other character as written, so two addresses
  -- the library tells apart are two usernames. translate() changes those 26 letters and
  -- nothing else. Any other username is matched in Unicode's normalization and full case
  -- folding, and normalized once more after the folding: the folding of a normalized name
  -- is not always normalized, and without that a capital written in two code points and
  -- its small letter in one would be two names. The column names its collation, so the
  -- folding is the same whatever collation the database was created with, and a lookup
  -- that compares under the same collation uses the unique index.
  "NormalizedUsername" character varying COLLATE "pg_unicode_fast" GENERATED ALWAYS AS (CASE WHEN strpos("Username", '@') > 0 THEN translate("Username", 'ABCDEFGHIJKLMNOPQRSTUVWXYZ', 'abcdefghijklmnopqrstuvwxyz') ELSE normalize(casefold(normalize("Username") COLLATE "pg_unicode_fast")) END) STORED,
  "PasswordHash"  character varying,
  "Disabled"      BOOL NOT NULL DEFAULT (FALSE),
  -- An administrator required a new password of the user: they choose it before
  -- anything else is served.
  "PasswordChangeRequired" BOOL NOT NULL DEFAULT (FALSE),
  -- The database's time at the insert and at the latest sign-in (null before the
  -- first); the driver writes both with now().
  "CreatedAt"     timestamp with time zone NOT NULL DEFAULT now(),
  "LastSignInAt"  timestamp with time zone,
  CONSTRAINT "SessionUsers_pkey" PRIMARY KEY ("Id")
);

CREATE UNIQUE INDEX "SessionUsers_NormalizedUsername_idx"
    ON "SessionUsers" USING btree
    ("NormalizedUsername");

COMMIT;
