package sessionstorage

import "github.com/impulseframework/impulse/session/sessionstorage/internal/spanner"

// SpannerMigration is one migration of an Auth's tables on Spanner: the stem its file
// takes after the sequence number, and its up and down statements.
type SpannerMigration = spanner.Migration

// SpannerMigrations answers the migrations that create, on Spanner, the tables of an
// Auth kept under prefix (session.TablesWithPrefix; "Staff" gives StaffSessions), in the
// order they apply: the users, then the sessions with the identities, auth events,
// pending sign-ins, sign-in attempts, sign-in methods and settings, audit records, mail
// links, tokens, device codes, sign-in codes and trusted devices. Each table is whole
// in one statement. auth is the auth's name, for the comments. usernameIsEmail declares
// the users of an Auth whose sign-in name is the address: the database derives the
// address and its normalized form from the username. They declare what the library's
// base and auth schema sets declare, which the library's tests hold them to; the
// impersonation table is not among them.
func SpannerMigrations(prefix, auth string, usernameIsEmail bool) []SpannerMigration {
	return spanner.Migrations(prefix, auth, usernameIsEmail)
}
