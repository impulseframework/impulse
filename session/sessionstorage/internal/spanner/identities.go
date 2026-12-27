package spanner

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"cloud.google.com/go/spanner"
	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/auditlog"
	"github.com/impulseframework/impulse/httpio"
	"github.com/impulseframework/impulse/internal/spannertxn"
	"github.com/impulseframework/impulse/securehash"
	"github.com/impulseframework/impulse/session/internal/dbtype"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/tracer"
	"google.golang.org/grpc/codes"
)

// Column names the driver writes in more than one place.
const (
	idColumn        = "Id"
	usernameColumn  = "Username"
	createdAtColumn = "CreatedAt"
)

// The sign-in flow (internal/signinflow) drives the primitives below inside the
// read-write transactions Transact opens; the mutations of a sign-in live here, their
// sequence there. Spanner hides buffered writes from reads in the same transaction.

// identityColumns are the identities table's columns, in identityRow's order.
const identityColumns = "Id, UserId, Method, Connection, Subject, Tenant, EmailAtLink, CreatedAt, LastUsedAt"

// identityRow is an identities table row as Spanner returns it.
type identityRow struct {
	ID          string             `spanner:"Id"`
	UserID      string             `spanner:"UserId"`
	Method      string             `spanner:"Method"`
	Connection  string             `spanner:"Connection"`
	Subject     string             `spanner:"Subject"`
	Tenant      spanner.NullString `spanner:"Tenant"`
	EmailAtLink spanner.NullString `spanner:"EmailAtLink"`
	CreatedAt   time.Time          `spanner:"CreatedAt"`
	LastUsedAt  time.Time          `spanner:"LastUsedAt"`
}

func (r *identityRow) identity() (*dbtype.SessionIdentity, error) {
	id, err := impulse.UUIDFromString(r.ID)
	if err != nil {
		return nil, errors.Wrap(err, "impulse.UUIDFromString()")
	}
	userID, err := impulse.UUIDFromString(r.UserID)
	if err != nil {
		return nil, errors.Wrap(err, "impulse.UUIDFromString()")
	}

	return &dbtype.SessionIdentity{
		ID: id, UserID: userID, Method: sessioninfo.AuthMethod(r.Method), Connection: r.Connection, Subject: r.Subject,
		Tenant: nullStringPtr(r.Tenant), EmailAtLink: nullStringPtr(r.EmailAtLink), CreatedAt: r.CreatedAt, LastUsedAt: r.LastUsedAt,
	}, nil
}

// querier is a single-use read, a read-only transaction or a read-write transaction.
type querier interface {
	Query(ctx context.Context, statement spanner.Statement) *spanner.RowIterator
}

// queryIdentities runs stmt over the identities table and returns its rows.
func queryIdentities(ctx context.Context, q querier, stmt spanner.Statement) ([]*dbtype.SessionIdentity, error) {
	var identities []*dbtype.SessionIdentity
	err := q.Query(ctx, stmt).Do(func(row *spanner.Row) error {
		var r identityRow
		if err := row.ToStruct(&r); err != nil {
			return errors.Wrap(err, "spanner.Row.ToStruct()")
		}
		identity, err := r.identity()
		if err != nil {
			return err
		}
		identities = append(identities, identity)

		return nil
	})
	if err != nil {
		return nil, errors.Wrap(err, "spanner.RowIterator.Do()")
	}

	return identities, nil
}

// Transact runs fn in a read-write transaction at the serializable isolation level
// (spannertxn.Serializable), which Spanner may retry, and commits when fn returns nil.
func (s *SessionStorageDriver) Transact(ctx context.Context, fn func(ctx context.Context, tx *spanner.ReadWriteTransaction) error) error {
	if _, err := spannertxn.Serializable(ctx, s.spanner, fn); err != nil {
		return errors.Wrap(err, "spannertxn.Serializable()")
	}

	return nil
}

// SignInConflict classifies an AlreadyExists a sign-in's transaction ended with: the
// user table's username indexes, its address index, or else the identities table's key.
// A refusal of a username or an address that is the other field of another user is
// that field's conflict (dbtype.CrossedFieldConflict).
func (s *SessionStorageDriver) SignInConflict(err error) dbtype.SignInConflict {
	if crossed := dbtype.CrossedFieldConflict(err); crossed != dbtype.NoSignInConflict {
		return crossed
	}
	if spanner.ErrCode(err) != codes.AlreadyExists {
		return dbtype.NoSignInConflict
	}
	if s.usernameConflict(err) {
		return dbtype.UsernameConflict
	}
	if strings.Contains(err.Error(), s.emailIndex()) {
		return dbtype.EmailConflict
	}

	return dbtype.IdentityConflict
}

// IdentityIn returns the link for (method, connection, subject) inside tx, or nil.
func (s *SessionStorageDriver) IdentityIn(
	ctx context.Context, tx *spanner.ReadWriteTransaction, method sessioninfo.AuthMethod, connection, subject string,
) (*dbtype.SessionIdentity, error) {
	return s.lookupIdentity(ctx, tx, method, connection, subject)
}

// lookupIdentity returns the link for (method, connection, subject), or nil.
func (s *SessionStorageDriver) lookupIdentity(ctx context.Context, q querier, method sessioninfo.AuthMethod, connection, subject string) (*dbtype.SessionIdentity, error) {
	stmt := spanner.NewStatement(fmt.Sprintf(`SELECT %s FROM %s WHERE Method = @method AND Connection = @connection AND Subject = @subject`,
		identityColumns, s.identitiesTableName))
	stmt.Params["method"] = string(method)
	stmt.Params["connection"] = connection
	stmt.Params["subject"] = subject

	identities, err := queryIdentities(ctx, q, stmt)
	if err != nil || len(identities) == 0 {
		return nil, err
	}

	return identities[0], nil
}

// TouchIdentityIn buffers the move of the link's LastUsedAt to the commit time.
func (s *SessionStorageDriver) TouchIdentityIn(_ context.Context, tx *spanner.ReadWriteTransaction, linkID impulse.UUID) error {
	touch := spanner.UpdateMap(s.identitiesTableName, map[string]any{idColumn: linkID, "LastUsedAt": spanner.CommitTimestamp})
	if err := tx.BufferWrite([]*spanner.Mutation{touch}); err != nil {
		return errors.Wrap(err, "txn.BufferWrite()")
	}

	return nil
}

// LinkIdentityIn buffers a new link of identity to userID.
func (s *SessionStorageDriver) LinkIdentityIn(
	_ context.Context, tx *spanner.ReadWriteTransaction, userID impulse.UUID, identity *sessioninfo.Identity, tenant string,
) error {
	_, mutation, err := s.newIdentityLink(userID, identity, tenant)
	if err != nil {
		return err
	}
	if err := tx.BufferWrite([]*spanner.Mutation{mutation}); err != nil {
		return errors.Wrap(err, "txn.BufferWrite()")
	}

	return nil
}

// newIdentityLink renders a new link of identity to userID and its insert mutation. The
// mutation writes CreatedAt and LastUsedAt with the commit timestamp; the link carries
// them zero until the commit reports it.
func (s *SessionStorageDriver) newIdentityLink(userID impulse.UUID, identity *sessioninfo.Identity, tenant string) (*dbtype.SessionIdentity, *spanner.Mutation, error) {
	if !dbtype.IsExternal(identity) || identity.Subject == "" {
		return nil, nil, httpio.NewBadRequestMessage(dbtype.OnlyDirectoryIdentityLinksMessage)
	}

	id, err := impulse.NewUUID()
	if err != nil {
		return nil, nil, errors.Wrap(err, "impulse.NewUUID()")
	}
	link := &dbtype.SessionIdentity{
		ID: id, UserID: userID, Method: identity.Method, Connection: identity.Connection, Subject: identity.Subject,
		Tenant: dbtype.OptionalString(tenant), EmailAtLink: dbtype.OptionalString(identity.Email),
	}

	return link, spanner.InsertMap(s.identitiesTableName, map[string]any{
		idColumn: link.ID, "UserId": link.UserID, "Method": string(link.Method), "Connection": link.Connection, "Subject": link.Subject,
		"Tenant": nullString(link.Tenant), "EmailAtLink": nullString(link.EmailAtLink), createdAtColumn: spanner.CommitTimestamp, "LastUsedAt": spanner.CommitTimestamp,
	}), nil
}

// UserIn reads the part of userID's user the sign-in decides on, inside tx. A missing
// user is NotFound.
func (s *SessionStorageDriver) UserIn(ctx context.Context, tx *spanner.ReadWriteTransaction, userID impulse.UUID) (*dbtype.User, error) {
	// Whether the row holds an address, and whether its person has confirmed it, is read
	// with the row, in the same transaction: a hold for the code that confirms one, and
	// a first link that waits for the code mailed to it, are decided on them.
	row, err := tx.ReadRow(ctx, s.userTableName, spanner.Key{userID.String()}, []string{idColumn, usernameColumn, "PasswordHash", "Disabled", emailColumn, emailVerifiedAtColumn})
	if err != nil {
		if spanner.ErrCode(err) == codes.NotFound {
			return nil, dbtype.AccountNotFound(userID)
		}

		return nil, errors.Wrap(err, "spanner.ReadWriteTransaction.ReadRow()")
	}
	user, err := userOf(row)
	if err != nil {
		return nil, err
	}
	var (
		email      spanner.NullString
		verifiedAt spanner.NullTime
	)
	if err := row.Column(4, &email); err != nil {
		return nil, errors.Wrap(err, "spanner.Row.Column()")
	}
	if err := row.Column(5, &verifiedAt); err != nil {
		return nil, errors.Wrap(err, "spanner.Row.Column()")
	}
	user.EmailConfirmed, user.EmailHeld = email.Valid && verifiedAt.Valid, email.Valid
	if email.Valid {
		held := email.StringVal
		user.Email = &held
		if verifiedAt.Valid {
			confirmedAt := verifiedAt.Time
			user.EmailConfirmedAt = &confirmedAt
		}
	}

	return user, nil
}

// EverSignedInIn reports whether userID's row holds the time of a last sign-in, inside
// tx: whether anybody has ever signed in to the account (TouchUserSignIn writes it). It
// reads that one column, which UserIn does not read: TouchUserSignIn writes it after
// each sign-in's transaction, and the transactions of sign-ins, which read their user
// through UserIn, are kept off it. A missing user is NotFound.
func (s *SessionStorageDriver) EverSignedInIn(ctx context.Context, tx *spanner.ReadWriteTransaction, userID impulse.UUID) (bool, error) {
	row, err := tx.ReadRow(ctx, s.userTableName, spanner.Key{userID.String()}, []string{"LastSignInAt"})
	if err != nil {
		if spanner.ErrCode(err) == codes.NotFound {
			return false, dbtype.AccountNotFound(userID)
		}

		return false, errors.Wrap(err, "spanner.ReadWriteTransaction.ReadRow()")
	}
	var lastSignInAt spanner.NullTime
	if err := row.Column(0, &lastSignInAt); err != nil {
		return false, errors.Wrap(err, "spanner.Row.Column()")
	}

	return lastSignInAt.Valid, nil
}

// UserByUsernameIn reads the user named username inside tx, matched on the normalized
// username as UserByUserName matches it, or nil when there is none.
func (s *SessionStorageDriver) UserByUsernameIn(ctx context.Context, tx *spanner.ReadWriteTransaction, username string) (*dbtype.User, error) {
	stmt := spanner.NewStatement(fmt.Sprintf(`SELECT Id, Username, PasswordHash, Disabled FROM %s WHERE NormalizedUsername = %s`, s.userTableName, usernameFold("@username")))
	stmt.Params["username"] = username

	var user *dbtype.User
	err := tx.Query(ctx, stmt).Do(func(row *spanner.Row) error {
		u, err := userOf(row)
		if err != nil {
			return err
		}
		user = u

		return nil
	})
	if err != nil {
		return nil, errors.Wrap(err, "spanner.RowIterator.Do()")
	}

	return user, nil
}

// userOf reads the part of a user row the flow decides on from row's first four columns,
// Id, Username, PasswordHash, Disabled, with the proof the row's password hash answers to:
// read in the transaction that inserts on the strength of a password proof, it is the
// hash the row holds when that transaction commits, or Spanner runs it again.
func userOf(row *spanner.Row) (*dbtype.User, error) {
	var (
		id   string
		u    dbtype.User
		hash spanner.NullString
	)
	for i, ptr := range []any{&id, &u.Username, &hash, &u.Disabled} {
		if err := row.Column(i, ptr); err != nil {
			return nil, errors.Wrap(err, "spanner.Row.Column()")
		}
	}
	userID, err := impulse.UUIDFromString(id)
	if err != nil {
		return nil, errors.Wrap(err, "impulse.UUIDFromString()")
	}
	u.ID, u.HasPassword = userID, hash.Valid
	if hash.Valid {
		u.PasswordProof = dbtype.ProofOfStored(hash.StringVal)
	}

	return &u, nil
}

// LockUserIn reads the user as UserIn does. The read-write transaction is serializable:
// when two link decisions for one user race, Spanner aborts one, the client reruns it,
// and the rerun sees the other's link.
func (s *SessionStorageDriver) LockUserIn(ctx context.Context, tx *spanner.ReadWriteTransaction, userID impulse.UUID) (*dbtype.User, error) {
	return s.UserIn(ctx, tx, userID)
}

// InsertUserIn buffers a new user row and returns its ID. A username that is an address
// another user holds, or an address that is another user's username, is refused before
// the write, read in tx (dbtype.RefuseNewUserCrossed), which SignInConflict names as
// that field's conflict.
func (s *SessionStorageDriver) InsertUserIn(ctx context.Context, tx *spanner.ReadWriteTransaction, insertUser *dbtype.InsertSessionUser) (impulse.UUID, error) {
	user, mutation, err := s.newUserMutation(insertUser)
	if err != nil {
		return impulse.NilUUID, err
	}
	if s.asksCrossing() {
		if err := dbtype.RefuseNewUserCrossed(ctx, s, tx, user.ID, insertUser); err != nil {
			return impulse.NilUUID, errors.Wrap(err, "dbtype.RefuseNewUserCrossed()")
		}
	}
	if err := tx.BufferWrite([]*spanner.Mutation{mutation}); err != nil {
		return impulse.NilUUID, errors.Wrap(err, "txn.BufferWrite()")
	}

	return user.ID, nil
}

// InsertSessionIn buffers the session row, its auth events and its custom session data
// for a resolved request.
func (s *SessionStorageDriver) InsertSessionIn(
	ctx context.Context, tx *spanner.ReadWriteTransaction, id impulse.UUID, insertSession *dbtype.InsertSession, req *sessioninfo.NewSessionRequest,
) error {
	if req.CustomData != nil && s.customData == nil {
		return errors.New("custom session data provided but no custom session data config is attached")
	}

	row := *insertSession
	row.Username = req.Username
	sessionMutation, err := s.sessionInsertMutation(id, &row, req)
	if err != nil {
		return err
	}
	mutations := append([]*spanner.Mutation{sessionMutation}, s.initialAuthEventMutations(id, req, nil)...)
	if err := tx.BufferWrite(mutations); err != nil {
		return errors.Wrap(err, "txn.BufferWrite()")
	}

	data := req.CustomData
	if data == nil && s.customData != nil && s.customData.Resolver != nil {
		data, err = s.customData.Resolver(ctx, tx, req)
		if err != nil {
			return errors.Wrap(err, "CustomSessionDataConfig.Resolver()")
		}
	}
	if data != nil {
		m, err := s.customDataMutation(id, data, spanner.InsertMap)
		if err != nil {
			return err
		}
		if err := tx.BufferWrite([]*spanner.Mutation{m}); err != nil {
			return errors.Wrap(err, "txn.BufferWrite()")
		}
	}

	return nil
}

// newUserMutation renders a new user row and its insert mutation. The mutation writes
// CreatedAt with the commit timestamp; the user carries it zero until a read reports it.
// The address columns and the name are written on the auth schema only, which has them,
// and Email never on a store whose usernames are the addresses, where the database
// derives it. The name is written as sessioninfo.CleanName leaves it.
func (s *SessionStorageDriver) newUserMutation(insertUser *dbtype.InsertSessionUser) (*dbtype.SessionUser, *spanner.Mutation, error) {
	id := insertUser.ID.UUID
	if !insertUser.ID.Valid {
		generated, err := impulse.NewUUID()
		if err != nil {
			return nil, nil, errors.Wrap(err, "impulse.NewUUID()")
		}
		id = generated
	}
	if err := dbtype.ValidateInsertUser(insertUser, s.usernameIsEmail); err != nil {
		return nil, nil, errors.Wrap(err, "dbtype.ValidateInsertUser()")
	}
	name, err := sessioninfo.CleanName(insertUser.Name)
	if err != nil {
		return nil, nil, errors.Wrap(err, "sessioninfo.CleanName()")
	}
	user := &dbtype.SessionUser{
		ID: id, Username: insertUser.Username, PasswordHash: insertUser.PasswordHash, Disabled: insertUser.Disabled,
	}

	passwordHash, err := passwordHashValue(user.PasswordHash)
	if err != nil {
		return nil, nil, err
	}
	row := map[string]any{
		idColumn: user.ID, usernameColumn: user.Username, "PasswordHash": passwordHash, "Disabled": user.Disabled,
		// A user is created under no password change mark: the mark is the application's
		// write, made when an administrator requires a new password.
		"PasswordChangeRequired": false, createdAtColumn: spanner.CommitTimestamp,
	}
	if s.users {
		if !s.usernameIsEmail {
			row[emailColumn] = spanner.NullString{}
			if insertUser.Email != nil {
				row[emailColumn] = spanner.NullString{StringVal: *insertUser.Email, Valid: true}
			}
		}
		if insertUser.EmailVerified {
			row["EmailVerifiedAt"] = spanner.CommitTimestamp
		}
		if name != nil {
			row[nameColumn] = *name
			user.Name = name
		}
	}

	return user, spanner.InsertMap(s.userTableName, row), nil
}

// Identity returns the link for (method, connection, subject), or a NotFound error.
func (s *SessionStorageDriver) Identity(ctx context.Context, method sessioninfo.AuthMethod, connection, subject string) (*dbtype.SessionIdentity, error) {
	ctx, span := tracer.Start(ctx)
	defer span.End()

	link, err := s.lookupIdentity(ctx, s.spanner.Single(), method, connection, subject)
	if err != nil {
		return nil, err
	}
	if link == nil {
		return nil, dbtype.SignInIdentityNotLinked(method, connection, subject)
	}

	return link, nil
}

// IdentitiesByUser lists a user's links, oldest first.
func (s *SessionStorageDriver) IdentitiesByUser(ctx context.Context, userID impulse.UUID) ([]*dbtype.SessionIdentity, error) {
	ctx, span := tracer.Start(ctx)
	defer span.End()

	return queryIdentities(ctx, s.spanner.Single(), s.identitiesByUserStatement(userID))
}

// IdentityByID returns the link of the id, or a NotFound error.
func (s *SessionStorageDriver) IdentityByID(ctx context.Context, identityID impulse.UUID) (*dbtype.SessionIdentity, error) {
	ctx, span := tracer.Start(ctx)
	defer span.End()

	stmt := spanner.NewStatement(fmt.Sprintf(`SELECT %s FROM %s WHERE Id = @id`, identityColumns, s.identitiesTableName))
	stmt.Params["id"] = identityID.String()
	links, err := queryIdentities(ctx, s.spanner.Single(), stmt)
	if err != nil {
		return nil, err
	}
	if len(links) == 0 {
		return nil, dbtype.SignInIdentityNotFound(identityID)
	}

	return links[0], nil
}

// IdentitiesByUserIn lists a user's links inside tx, oldest first.
func (s *SessionStorageDriver) IdentitiesByUserIn(ctx context.Context, tx *spanner.ReadWriteTransaction, userID impulse.UUID) ([]*dbtype.SessionIdentity, error) {
	return queryIdentities(ctx, tx, s.identitiesByUserStatement(userID))
}

// identitiesByUserStatement selects a user's links, oldest first.
func (s *SessionStorageDriver) identitiesByUserStatement(userID impulse.UUID) spanner.Statement {
	stmt := spanner.NewStatement(fmt.Sprintf(`SELECT %s FROM %s WHERE UserId = @userId ORDER BY CreatedAt, Id`, identityColumns, s.identitiesTableName))
	stmt.Params["userId"] = userID.String()

	return stmt
}

// LinkIdentity links identity to userID outside the sign-in flow. An identity that is
// already linked is a Conflict.
func (s *SessionStorageDriver) LinkIdentity(ctx context.Context, userID impulse.UUID, identity *sessioninfo.Identity, tenant string) (*dbtype.SessionIdentity, error) {
	ctx, span := tracer.Start(ctx)
	defer span.End()

	link, mutation, err := s.newIdentityLink(userID, identity, tenant)
	if err != nil {
		return nil, err
	}
	committedAt, err := s.spanner.Apply(ctx, []*spanner.Mutation{mutation})
	if err != nil {
		if spanner.ErrCode(err) == codes.AlreadyExists {
			return nil, httpio.NewConflictMessageWithError(
				errors.Newf("identity (%s, %q, %q) is already linked", identity.Method, identity.Connection, identity.Subject),
				dbtype.SignInIdentityAlreadyLinkedMessage,
			)
		}

		return nil, errors.Wrap(err, "spanner.Client.Apply()")
	}
	// The link's times are the commit's, which Apply reports.
	link.CreatedAt, link.LastUsedAt = committedAt, committedAt

	return link, nil
}

// UnlinkIdentity removes a link, refusing to remove the last means of sign-in of a user
// that has no password: the link goes only while another identity linked to the user
// is a means of sign-in by signsIn, the caller's judgment of a link, asked about the
// identities the unlinking transaction reads (dbtype.UnlinkKeepsSignIn).
func (s *SessionStorageDriver) UnlinkIdentity(ctx context.Context, identityID impulse.UUID, signsIn func(method sessioninfo.AuthMethod, connection string) bool, record *auditlog.Record) error {
	ctx, span := tracer.Start(ctx)
	defer span.End()

	_, err := spannertxn.Serializable(ctx, s.spanner, func(ctx context.Context, txn *spanner.ReadWriteTransaction) error {
		row, err := txn.ReadRow(ctx, s.identitiesTableName, spanner.Key{identityID.String()}, []string{"UserId"})
		if err != nil {
			if spanner.ErrCode(err) == codes.NotFound {
				return dbtype.SignInIdentityNotFound(identityID)
			}

			return errors.Wrap(err, "spanner.ReadWriteTransaction.ReadRow()")
		}
		var userID string
		if err := row.Column(0, &userID); err != nil {
			return errors.Wrap(err, "spanner.Row.Column()")
		}
		uid, err := impulse.UUIDFromString(userID)
		if err != nil {
			return errors.Wrap(err, "impulse.UUIDFromString()")
		}

		user, err := s.UserIn(ctx, txn, uid)
		if err != nil {
			return err
		}
		if !user.HasPassword {
			// Only an identity the caller judges a means of sign-in counts: one that
			// signs nobody in any more keeps nobody's way in, however many of them the
			// user holds. They are read in the transaction that unlinks, so of two
			// unlinks of the user's identities that race, Spanner aborts one, and its
			// rerun sees what the other removed.
			links, err := s.IdentitiesByUserIn(ctx, txn, uid)
			if err != nil {
				return err
			}
			if err := dbtype.UnlinkKeepsSignIn(links, identityID, signsIn); err != nil {
				return errors.Wrap(err, "dbtype.UnlinkKeepsSignIn()")
			}
		}

		if err := txn.BufferWrite([]*spanner.Mutation{spanner.Delete(s.identitiesTableName, spanner.Key{identityID.String()})}); err != nil {
			return errors.Wrap(err, "txn.BufferWrite()")
		}

		return s.bufferAuditRecord(txn, record)
	})
	if err != nil {
		return errors.Wrap(err, "spannertxn.Serializable()")
	}

	return nil
}

// passwordHashColumn and passwordChangeRequiredColumn are the users table's columns
// that hold a password's hash and the mark that the user must change it: a removal of
// the password writes the first empty and the second false.
const (
	passwordHashColumn           = "PasswordHash"
	passwordChangeRequiredColumn = "PasswordChangeRequired"
)

// RemoveUserPassword removes a user's password, and with it the mark that the user must
// change it, while one of the identities standing names is still linked to the user,
// and refuses to remove the user's last means of sign-in otherwise. The user's sessions
// stand. A user that holds no password is a BadRequest. It follows no proof of the
// password and removes whatever hash the row holds.
func (s *SessionStorageDriver) RemoveUserPassword(ctx context.Context, userID impulse.UUID, standing []impulse.UUID, record *auditlog.Record) error {
	ctx, span := tracer.Start(ctx)
	defer span.End()

	if !s.users {
		return errors.New("RemoveUserPassword needs the auth schema: use Auth storage")
	}

	return s.removeUserPassword(ctx, userID, false, spanner.NullString{}, standing, record)
}

// RemoveProvenUserPassword removes the password a user proved (proven), as
// RemoveUserPassword removes one. The row's hash is read in the transaction that removes
// it, so the removal goes through only while the row still holds the proven one: a
// password changed, reset or removed since the caller read it stands as it is
// (ErrPasswordChanged, a Conflict).
func (s *SessionStorageDriver) RemoveProvenUserPassword(ctx context.Context, userID impulse.UUID, proven *securehash.Hash, standing []impulse.UUID, record *auditlog.Record) error {
	ctx, span := tracer.Start(ctx)
	defer span.End()

	if !s.users {
		return errors.New("RemoveProvenUserPassword needs the auth schema: use Auth storage")
	}
	provenHash, err := passwordHashValue(proven)
	if err != nil {
		return err
	}

	return s.removeUserPassword(ctx, userID, true, provenHash, standing, record)
}

// removeUserPassword removes a user's password and its change mark in one transaction.
// With followsProof set, the row must still hold proven, the hash the caller proved.
// standing names the identities the caller judged a means of sign-in: one of them must
// still be linked to the user when the password goes, read in the transaction that
// writes, as an unlink reads them. record, nil for none, is buffered with the removal.
func (s *SessionStorageDriver) removeUserPassword(
	ctx context.Context, userID impulse.UUID, followsProof bool, proven spanner.NullString, standing []impulse.UUID, record *auditlog.Record,
) error {
	_, err := spannertxn.Serializable(ctx, s.spanner, func(ctx context.Context, txn *spanner.ReadWriteTransaction) error {
		if followsProof {
			if err := s.holdsProvenPasswordIn(ctx, txn, userID, proven); err != nil {
				return err
			}
		}
		// The user and its identities are read in the transaction that writes the user,
		// as an unlink reads them: of a removal and an unlink of the user's last identity
		// that race, Spanner aborts one, and its rerun sees what the other wrote.
		user, err := s.UserIn(ctx, txn, userID)
		if err != nil {
			return err
		}
		if !user.HasPassword {
			return httpio.NewBadRequestMessage(dbtype.NoPasswordToRemoveMessage)
		}
		links, err := s.IdentitiesByUserIn(ctx, txn, userID)
		if err != nil {
			return err
		}
		// Only an identity the caller named counts: one that signs nobody in any more
		// is no means of sign-in, however many of them the user holds.
		if !slices.ContainsFunc(links, func(link *dbtype.SessionIdentity) bool { return slices.Contains(standing, link.ID) }) {
			return httpio.NewConflictMessageWithError(dbtype.ErrLastSignInMethod, dbtype.PasswordIsLastSignInMessage)
		}

		removal := spanner.UpdateMap(s.userTableName, map[string]any{idColumn: userID, passwordHashColumn: spanner.NullString{}, passwordChangeRequiredColumn: false})
		if err := txn.BufferWrite([]*spanner.Mutation{removal}); err != nil {
			return errors.Wrap(err, "txn.BufferWrite()")
		}

		return s.bufferAuditRecord(txn, record)
	})
	if err != nil {
		return errors.Wrap(err, "spannertxn.Serializable()")
	}

	return nil
}

// DestroyUserSessions expires every live session of a user by UserId. That covers
// its own sessions, user-principal impersonations of it, and the sessions it holds as a
// local actor. Their live impersonation records end Revoked.
func (s *SessionStorageDriver) DestroyUserSessions(ctx context.Context, userID impulse.UUID) error {
	ctx, span := tracer.Start(ctx)
	defer span.End()

	if !s.users {
		return errors.New("DestroyUserSessions needs the auth schema: use Auth storage")
	}

	_, err := spannertxn.Serializable(ctx, s.spanner, func(ctx context.Context, txn *spanner.ReadWriteTransaction) error {
		return s.destroyUserSessionsIn(ctx, txn, userID)
	})
	if err != nil {
		return errors.Wrap(err, "spannertxn.Serializable()")
	}

	return nil
}

// destroyUserSessionsIn expires every live session of a user inside txn, as
// DestroyUserSessions does in a transaction of its own: a user's own change of
// password ends the user's sessions in the transaction that writes the password
// (ChangeUserPassword).
func (s *SessionStorageDriver) destroyUserSessionsIn(ctx context.Context, txn *spanner.ReadWriteTransaction, userID impulse.UUID) error {
	// The local-actor records name the actor by username.
	var username string
	row, err := txn.ReadRow(ctx, s.userTableName, spanner.Key{userID.String()}, []string{usernameColumn})
	switch {
	case err == nil:
		if err := row.Column(0, &username); err != nil {
			return errors.Wrap(err, "spanner.Row.Column()")
		}
	case spanner.ErrCode(err) != codes.NotFound:
		return errors.Wrap(err, "spanner.ReadWriteTransaction.ReadRow()")
	}

	// The sessions are selected first and expired by id: the selection reads the
	// records while they are still live, and once a statement has written the commit
	// timestamp to a table, nothing later in the transaction may read that table.
	selectSessions := spanner.NewStatement(fmt.Sprintf(`
		SELECT s.Id, s.Expired
		FROM %s s
		WHERE s.UserId = @userId OR %s`, s.sessionTableName, s.heldByLocalActor()))
	selectSessions.Params["userId"] = userID.String()
	if s.impersonation != nil {
		selectSessions.Params["username"] = username
	}
	ids, live, err := selectSessionIDs(ctx, txn, selectSessions)
	if err != nil {
		return err
	}
	if err := s.expireSessions(ctx, txn, live); err != nil {
		return err
	}

	if s.impersonation != nil {
		endRecords := spanner.NewStatement(fmt.Sprintf(`
			UPDATE %s
			SET EndedAt = PENDING_COMMIT_TIMESTAMP(), EndReason = @reason
			WHERE EndedAt IS NULL AND (SessionId IN UNNEST(@ids) OR (ActorUsername = @username AND ActorRealm IS NULL))`, s.impersonation.TableName))
		endRecords.Params["ids"] = ids
		endRecords.Params["username"] = username
		endRecords.Params["reason"] = string(sessioninfo.ImpersonationEndedByRevocation)
		if _, err := txn.Update(ctx, endRecords); err != nil {
			return errors.Wrap(err, "spanner.ReadWriteTransaction.Update()")
		}
	}

	return nil
}

// AppendAuthEvent records a step-up or confirmation on a live session, after its
// earlier events, and moves the session's AuthenticatedAt to the event's time. A zero
// event time is the commit time.
func (s *SessionStorageDriver) AppendAuthEvent(ctx context.Context, sessionID impulse.UUID, event *sessioninfo.AuthEvent) error {
	ctx, span := tracer.Start(ctx)
	defer span.End()

	if s.authEvents == nil {
		return dbtype.ErrNoAuthEvents
	}
	if event.Method == "" {
		return httpio.NewBadRequestMessage(dbtype.AuthEventNeedsMethodMessage)
	}

	_, err := spannertxn.Serializable(ctx, s.spanner, func(ctx context.Context, txn *spanner.ReadWriteTransaction) error {
		row, err := txn.ReadRow(ctx, s.sessionTableName, spanner.Key{sessionID.String()}, []string{expiredColumnName})
		if err != nil {
			if spanner.ErrCode(err) == codes.NotFound {
				return dbtype.SessionNotFound(sessionID)
			}

			return errors.Wrap(err, "spanner.ReadWriteTransaction.ReadRow()")
		}
		var expired bool
		if err := row.Column(0, &expired); err != nil {
			return errors.Wrap(err, "spanner.Row.Column()")
		}
		if expired {
			return httpio.NewBadRequestMessage(dbtype.AuthEventOnExpiredSessionMessage)
		}

		last := spanner.NewStatement(fmt.Sprintf(`SELECT IFNULL(MAX(Seq), 0) FROM %s WHERE SessionId = @id`, s.authEvents.TableName))
		last.Params["id"] = sessionID.String()
		var seq int64
		if err := txn.Query(ctx, last).Do(func(r *spanner.Row) error { return r.Column(0, &seq) }); err != nil {
			return errors.Wrap(err, "spanner.RowIterator.Do()")
		}

		mutations := []*spanner.Mutation{s.authEventMutation(sessionID, seq+1, event)}
		if s.users {
			mutations = append(mutations, spanner.UpdateMap(s.sessionTableName, map[string]any{idColumn: sessionID.String(), "AuthenticatedAt": commitTime(event.At)}))
		}
		if err := txn.BufferWrite(mutations); err != nil {
			return errors.Wrap(err, "txn.BufferWrite()")
		}

		return nil
	})
	if err != nil {
		return errors.Wrap(err, "spannertxn.Serializable()")
	}

	return nil
}
