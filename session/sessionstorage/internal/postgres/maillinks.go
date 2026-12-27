package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/georgysavva/scany/v2/pgxscan"
	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/auditlog"
	"github.com/impulseframework/impulse/session/internal/dbtype"
	"github.com/impulseframework/impulse/tracer"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// mailLinkColumns are the mail links table's columns, in mailLinkRow's order.
const mailLinkColumns = `"Id", "TokenHash", "Kind", "Email", "UserId", "TenantId", "RoleNames", "InvitedByUserId", "CreatedAt", "ExpiresAt", "ConsumedAt", "Name", "NewTenant", "EveryTenant"`

// mailLinkRow is a mail link as the table holds it.
type mailLinkRow struct {
	ID              impulse.UUID  `db:"Id"`
	TokenHash       []byte        `db:"TokenHash"`
	Kind            string        `db:"Kind"`
	Email           string        `db:"Email"`
	UserID          *impulse.UUID `db:"UserId"`
	TenantID        *string       `db:"TenantId"`
	RoleNames       []string      `db:"RoleNames"`
	InvitedByUserID *impulse.UUID `db:"InvitedByUserId"`
	CreatedAt       time.Time     `db:"CreatedAt"`
	ExpiresAt       time.Time     `db:"ExpiresAt"`
	ConsumedAt      *time.Time    `db:"ConsumedAt"`
	Name            *string       `db:"Name"`
	NewTenant       *string       `db:"NewTenant"`
	EveryTenant     bool          `db:"EveryTenant"`
}

func (r *mailLinkRow) link() (*dbtype.MailLink, error) {
	l := &dbtype.MailLink{
		ID: r.ID, TokenHash: r.TokenHash, Kind: dbtype.MailLinkKind(r.Kind), Email: r.Email, RoleNames: r.RoleNames,
		CreatedAt: r.CreatedAt, ExpiresAt: r.ExpiresAt, ConsumedAt: r.ConsumedAt, EveryTenant: r.EveryTenant,
	}
	if r.UserID != nil {
		l.UserID = impulse.NullUUIDFromUUID(*r.UserID)
	}
	if r.TenantID != nil {
		l.TenantID = *r.TenantID
	}
	if r.InvitedByUserID != nil {
		l.InvitedByUserID = impulse.NullUUIDFromUUID(*r.InvitedByUserID)
	}
	if r.Name != nil {
		l.Name = *r.Name
	}
	newTenant, err := dbtype.NewTenantFromColumn(r.NewTenant)
	if err != nil {
		return nil, errors.Wrap(err, "dbtype.NewTenantFromColumn()")
	}
	l.NewTenant = newTenant

	return l, nil
}

func (s *SessionStorageDriver) mailLinksTable() string {
	return pgx.Identifier{s.mailLinksTableName}.Sanitize()
}

// InsertMailLink inserts l, created at the database's time and not consumed, whatever l
// carries.
func (s *SessionStorageDriver) InsertMailLink(ctx context.Context, l *dbtype.MailLink, record *auditlog.Record) error {
	ctx, span := tracer.Start(ctx)
	defer span.End()

	if err := l.Kind.Validate(); err != nil {
		return errors.Wrap(err, "dbtype.MailLinkKind.Validate()")
	}
	var userID, invitedBy *impulse.UUID
	if l.UserID.Valid {
		userID = &l.UserID.UUID
	}
	if l.InvitedByUserID.Valid {
		invitedBy = &l.InvitedByUserID.UUID
	}
	newTenant, err := dbtype.NewTenantColumn(l.NewTenant)
	if err != nil {
		return errors.Wrap(err, "dbtype.NewTenantColumn()")
	}
	query := fmt.Sprintf(`INSERT INTO %s (%s) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, now(), $9, NULL, $10, $11, $12)`, s.mailLinksTable(), mailLinkColumns)
	args := []any{l.ID, l.TokenHash, string(l.Kind), l.Email, userID, dbtype.OptionalString(l.TenantID), l.RoleNames, invitedBy, l.ExpiresAt, dbtype.OptionalString(l.Name), newTenant, l.EveryTenant}
	if err := s.recordedWrite(ctx, record, func(ctx context.Context, db statementRunner) error {
		if _, err := db.Exec(ctx, query, args...); err != nil {
			return errors.Wrap(err, "Exec()")
		}

		return nil
	}); err != nil {
		return err
	}
	// The links that expired more than 30 days ago go with a link's insert, the write that
	// makes the table grow, in a statement of their own once the link is in: a live link
	// is never among them.
	mailLinksRemoval.remove(ctx, s.conn, s.mailLinksTable())

	return nil
}

// queryMailLinks runs query and renders its rows.
func (s *SessionStorageDriver) queryMailLinks(ctx context.Context, query string, args ...any) ([]*dbtype.MailLink, error) {
	var rows []*mailLinkRow
	if err := pgxscan.Select(ctx, s.conn, &rows, query, args...); err != nil {
		return nil, errors.Wrap(err, "pgxscan.Select()")
	}
	links := make([]*dbtype.MailLink, len(rows))
	for i, r := range rows {
		link, err := r.link()
		if err != nil {
			return nil, err
		}
		links[i] = link
	}

	return links, nil
}

// MailLinkByToken returns the mail link holding tokenHash that is live at now: not
// consumed and not expired. Any other is NotFound.
func (s *SessionStorageDriver) MailLinkByToken(ctx context.Context, tokenHash []byte, now time.Time) (*dbtype.MailLink, error) {
	ctx, span := tracer.Start(ctx)
	defer span.End()

	query := fmt.Sprintf(`SELECT %s FROM %s WHERE "TokenHash" = $1 AND "ConsumedAt" IS NULL AND "ExpiresAt" > $2`, mailLinkColumns, s.mailLinksTable())
	links, err := s.queryMailLinks(ctx, query, tokenHash, now)
	if err != nil {
		return nil, err
	}
	if len(links) == 0 {
		return nil, dbtype.MailLinkNotLive()
	}

	return links[0], nil
}

// LiveMailLinks lists the links of kind that are live at now, oldest first.
func (s *SessionStorageDriver) LiveMailLinks(ctx context.Context, kind dbtype.MailLinkKind, now time.Time) ([]*dbtype.MailLink, error) {
	ctx, span := tracer.Start(ctx)
	defer span.End()

	query := fmt.Sprintf(`SELECT %s FROM %s WHERE "Kind" = $1 AND "ConsumedAt" IS NULL AND "ExpiresAt" > $2 ORDER BY "CreatedAt", "Id"`, mailLinkColumns, s.mailLinksTable())

	return s.queryMailLinks(ctx, query, string(kind), now)
}

// LiveMailLinksByEmail lists the links of kind mailed to email that are live at now,
// oldest first. The address is matched as the users table's lookups match one: the
// table's "NormalizedEmail", which its index by address and kind holds, against the fold
// of email (liveMailLinksByEmailQuery).
func (s *SessionStorageDriver) LiveMailLinksByEmail(ctx context.Context, kind dbtype.MailLinkKind, email string, now time.Time) ([]*dbtype.MailLink, error) {
	ctx, span := tracer.Start(ctx)
	defer span.End()

	return s.queryMailLinks(ctx, s.liveMailLinksByEmailQuery(), email, string(kind), now)
}

// liveMailLinksByEmailQuery is LiveMailLinksByEmail's statement, with the address, the
// kind and the time as its three parameters, in that order.
func (s *SessionStorageDriver) liveMailLinksByEmailQuery() string {
	return fmt.Sprintf(
		`SELECT %s FROM %s WHERE "NormalizedEmail" = %s AND "Kind" = $2 AND "ConsumedAt" IS NULL AND "ExpiresAt" > $3 ORDER BY "CreatedAt", "Id"`,
		mailLinkColumns, s.mailLinksTable(), addressFold("$1"),
	)
}

// ConsumeMailLink marks the mail link holding tokenHash consumed, at the database's
// time, when it is live at now. A link that is not live, because it was consumed, has
// expired or does not exist, is NotFound: the update is conditional, so a link is
// consumed once.
func (s *SessionStorageDriver) ConsumeMailLink(ctx context.Context, tokenHash []byte, now time.Time) error {
	ctx, span := tracer.Start(ctx)
	defer span.End()

	return s.consumeMailLink(ctx, s.conn, `"TokenHash"`, tokenHash, now)
}

// RevokeMailLink marks the live mail link id consumed and withdrawn, both at the
// database's time: a link taken back before anyone followed it. A link that is not live
// is NotFound.
func (s *SessionStorageDriver) RevokeMailLink(ctx context.Context, id impulse.UUID, now time.Time, record *auditlog.Record) error {
	ctx, span := tracer.Start(ctx)
	defer span.End()

	return s.recordedWrite(ctx, record, func(ctx context.Context, db statementRunner) error {
		return s.endMailLink(ctx, db, mailLinkWithdrawn, `"Id"`, id, now)
	})
}

// FailMailLink marks the live mail link id consumed and as one whose message could not
// be mailed, both at the database's time: the link ends where its mail failed, and its
// row says why. A link that is not live is NotFound.
func (s *SessionStorageDriver) FailMailLink(ctx context.Context, id impulse.UUID, now time.Time) error {
	ctx, span := tracer.Start(ctx)
	defer span.End()

	return s.endMailLink(ctx, s.conn, mailLinkMailFailed, `"Id"`, id, now)
}

// ConsumeMailLinkIn consumes the live mail link id inside tx, at the transaction's
// time. A link that is not live is NotFound, and the transaction may go on.
func (s *SessionStorageDriver) ConsumeMailLinkIn(ctx context.Context, tx pgx.Tx, id impulse.UUID, now time.Time) error {
	return s.consumeMailLink(ctx, tx, `"Id"`, id, now)
}

// execer runs one statement: the pool, or a transaction.
type execer interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
}

// The columns the end of a mail link sets, each to the database's time: a link that was
// followed is consumed, one that was withdrawn is consumed and says it was taken back,
// and one whose message could not be mailed is consumed and says the mail failed.
const (
	mailLinkConsumed   = `"ConsumedAt" = now()`
	mailLinkWithdrawn  = `"ConsumedAt" = now(), "WithdrawnAt" = now()`
	mailLinkMailFailed = `"ConsumedAt" = now(), "MailFailedAt" = now()`
)

func (s *SessionStorageDriver) consumeMailLink(ctx context.Context, q execer, column string, value any, now time.Time) error {
	return s.endMailLink(ctx, q, mailLinkConsumed, column, value, now)
}

// endMailLink ends the live mail link whose column holds value by a conditional update
// that sets the columns set names; NotFound when no link is live there.
func (s *SessionStorageDriver) endMailLink(ctx context.Context, q execer, set, column string, value any, now time.Time) error {
	query := fmt.Sprintf(`UPDATE %s SET %s WHERE %s = $1 AND "ConsumedAt" IS NULL AND "ExpiresAt" > $2`, s.mailLinksTable(), set, column)
	tag, err := q.Exec(ctx, query, value, now)
	if err != nil {
		return errors.Wrap(err, "Exec()")
	}
	if tag.RowsAffected() == 0 {
		return dbtype.MailLinkNotLive()
	}

	return nil
}
