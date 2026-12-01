package identity

import (
	"context"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/auditlog"
	"github.com/impulseframework/impulse/resource"
	"github.com/impulseframework/impulse/session/sessionstorage"
	"github.com/impulseframework/impulse/tracer"
)

// revokedByHand is the reason a token carries when a person revoked it.
const revokedByHand = string(sessionstorage.TokenRevokedByHand)

// revokedWithUser is the reason a token carries when it was revoked with every token of
// its person.
const revokedWithUser = string(sessionstorage.TokenRevokedWithUser)

// RevokeToken buffers the revocation of one bearer token, in the caller's transaction:
// once it commits, the next request that carries the token is refused, since the
// session library reads the row on every request. A token is revoked by a mark and its
// row stays. A token that belongs to a device authorization takes its family with it,
// every token of the authorization that is not revoked yet, the expired ones among
// them, so no successor of it stays in use. A token that is revoked or expired already
// is refused as one that does not exist: there is nothing live to revoke.
//
// Shared rule: the session library's RevokeToken, here for any person's token, where
// the library's own route revokes the caller's.
func (m *Manager) RevokeToken(ctx context.Context, txn resource.ReadWriteTransaction, tokenID impulse.UUID) error {
	ctx, span := tracer.Start(ctx)
	defer span.End()

	token, found, err := m.store.Token(ctx, txn, tokenID)
	if err != nil {
		return errors.Wrap(err, "identity.Store.Token()")
	}
	if !found || token.Revoked || !token.ExpiresAt.After(m.now()) {
		return tokenNotFound(tokenID)
	}
	if token.UserID.IsNil() {
		return errors.Newf("identity.Store.Token() answered the token %s with no owner: a Store's Token fills Token.UserID with the account the token signs in as", tokenID)
	}
	if err := m.refuseImpersonatorAsSubject(ctx, token.UserID, "revoke a token of your own"); err != nil {
		return err
	}
	targets := []impulse.UUID{tokenID}
	if token.FamilyID != nil {
		if targets, err = m.store.FamilyTokens(ctx, txn, *token.FamilyID); err != nil {
			return errors.Wrap(err, "identity.Store.FamilyTokens()")
		}
	}
	subject, err := m.accountSubject(ctx, txn, token.UserID)
	if err != nil {
		return err
	}
	for _, id := range targets {
		if err := m.store.RevokeToken(ctx, txn, id, revokedByHand); err != nil {
			return errors.Wrap(err, "identity.Store.RevokeToken()")
		}
	}

	// One row for the act, however many tokens of the family went with it.
	return m.recordAct(ctx, txn, auditlog.ActTokenRevoked, subject)
}

// RevokeUserTokens revokes every bearer token a person holds that is not revoked already,
// the expired among them, and writes one record of it. A person who holds none is left as
// they are and nothing is recorded. A caller acting as someone else does not run it on
// their own account.
//
// Shared rule: the session library's RevokeUserTokens, with its reason and the form of
// its record.
func (m *Manager) RevokeUserTokens(ctx context.Context, txn resource.ReadWriteTransaction, userID impulse.UUID) error {
	ctx, span := tracer.Start(ctx)
	defer span.End()

	if err := m.refuseImpersonatorAsSubject(ctx, userID, "revoke your own tokens"); err != nil {
		return err
	}
	tokens, err := m.store.UserTokens(ctx, txn, userID)
	if err != nil {
		return errors.Wrap(err, "identity.Store.UserTokens()")
	}
	// A person with no token left to revoke has nothing revoked, and no row says so.
	if len(tokens) == 0 {
		return nil
	}
	subject, err := m.accountSubject(ctx, txn, userID)
	if err != nil {
		return err
	}
	for _, id := range tokens {
		if err := m.store.RevokeToken(ctx, txn, id, revokedWithUser); err != nil {
			return errors.Wrap(err, "identity.Store.RevokeToken()")
		}
	}
	// One row for the act, however many tokens went with it.
	subject.Form = auditlog.FormEveryToken

	return m.recordAct(ctx, txn, auditlog.ActTokenRevoked, subject)
}
