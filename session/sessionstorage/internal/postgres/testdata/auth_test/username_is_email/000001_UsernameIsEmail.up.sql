-- Test-only: the users table in the shape of an application whose usernames are email
-- addresses, as the README's "Users and their email address" gives it. The auth set's
-- plain address columns are replaced by columns the database generates from the
-- username, so the two cannot diverge. EmailVerifiedAt stays the driver's to write. The
-- index by username carries the address, so it goes before the column and comes back
-- after it.
BEGIN;
DROP INDEX "SessionUsers_Username_idx";
DROP INDEX "SessionUsers_NormalizedEmail_idx";
ALTER TABLE "SessionUsers" DROP COLUMN "NormalizedEmail";
ALTER TABLE "SessionUsers" DROP COLUMN "Email";
ALTER TABLE "SessionUsers" ADD COLUMN "Email" character varying GENERATED ALWAYS AS ("Username") STORED;
ALTER TABLE "SessionUsers" ADD COLUMN "NormalizedEmail" character varying COLLATE "C" GENERATED ALWAYS AS (lower("Username" COLLATE "C")) STORED;
CREATE UNIQUE INDEX "SessionUsers_NormalizedEmail_idx" ON "SessionUsers" USING btree ("NormalizedEmail");
CREATE UNIQUE INDEX "SessionUsers_Username_idx" ON "SessionUsers" USING btree ("Username") INCLUDE ("Id", "Email", "EmailVerifiedAt", "Disabled", "PasswordChangeRequired", "CreatedAt", "LastSignInAt", "Name", "NormalizedUsername");
COMMIT;
