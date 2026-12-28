package dbtype

import (
	"context"
	"fmt"
	"strings"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/httpio"
	"github.com/impulseframework/impulse/session/internal/util"
)

// An address belongs to one account among one auth's: the account that holds it,
// confirmed or not, or the account whose username it is. A store refuses the write that
// would give an account a username that is an address another account holds, or an
// address that is another account's username, reading the other field inside the write's
// own transaction. Each refusal has a cause of its own, which a driver's SignInConflict
// reads as the conflict of that field (CrossedFieldConflict).
//
// A username with an @ in it folds as an address does, so the two reads are the store's
// own lookups of each field: by address for a username, and by username for an address.
// What the rule leaves alone: an account whose username is its own address; a write that
// leaves a value as the account holds it, which is how a pair stored before the rule
// keeps working until one of the two accounts is renamed or given another address; and a
// store whose usernames are the addresses, where the two fields are one, or that keeps no
// addresses. The driver asks only where neither of the last two holds.

var (
	// ErrUsernameHeldAsEmail is the cause of the refusal of a username that is an email
	// address another account holds (UsernameHeldAsEmail): SignInConflict reads it as
	// UsernameConflict.
	ErrUsernameHeldAsEmail = errors.New("the username is an email address another account holds")
	// ErrEmailHeldAsUsername is the cause of the refusal of an email address that is
	// another account's username (EmailHeldAsUsername): SignInConflict reads it as
	// EmailConflict.
	ErrEmailHeldAsUsername = errors.New("the email address is another account's username")
)

// CrossReader reads, inside a transaction of type Tx, the account that holds an address
// and the account a username names, each nil when there is none: the reads the rule asks
// each write through. Each driver is one.
type CrossReader[Tx any] interface {
	UserByEmailIn(ctx context.Context, tx Tx, email string) (*User, error)
	UserByUsernameIn(ctx context.Context, tx Tx, username string) (*User, error)
}

// UsernameHeldAsEmail is the refusal of a write that would give an account the username
// username, an address the account holder holds: 409 with UsernameHeldAsEmailMessage.
// The username and the holder stay in the cause, for the server's log.
func UsernameHeldAsEmail(username string, holder impulse.UUID) error {
	return httpio.NewConflictMessageWithError(fmt.Errorf("%w: %q is held by user %s", ErrUsernameHeldAsEmail, username, holder), UsernameHeldAsEmailMessage)
}

// EmailHeldAsUsername is the refusal of a write that would give an account the address
// email, the username of the account named: 409 with EmailHeldAsUsernameMessage. The
// address and the account named by it stay in the cause, for the server's log.
func EmailHeldAsUsername(email string, named impulse.UUID) error {
	return httpio.NewConflictMessageWithError(fmt.Errorf("%w: %q is the username of user %s", ErrEmailHeldAsUsername, email, named), EmailHeldAsUsernameMessage)
}

// CrossedFieldConflict reads err as the conflict of the field a refusal of this rule
// names: UsernameConflict for a username another account holds as its address,
// EmailConflict for an address that is another account's username, and
// NoSignInConflict for any other error. A driver's SignInConflict asks it first.
func CrossedFieldConflict(err error) SignInConflict {
	switch {
	case errors.Is(err, ErrUsernameHeldAsEmail):
		return UsernameConflict
	case errors.Is(err, ErrEmailHeldAsUsername):
		return EmailConflict
	default:
		return NoSignInConflict
	}
}

// RefuseUsernameHeld refuses username for the account userID when it is an address
// another account holds, confirmed or not (UsernameHeldAsEmail). A username without an @
// is no address and is not asked. userID is impulse.NilUUID, or the new row's id, for an
// account not yet written.
func RefuseUsernameHeld[Tx any](ctx context.Context, r CrossReader[Tx], tx Tx, userID impulse.UUID, username string) error {
	if !strings.Contains(username, "@") {
		return nil
	}
	holder, err := r.UserByEmailIn(ctx, tx, username)
	if err != nil {
		return errors.Wrap(err, "CrossReader.UserByEmailIn()")
	}
	if holder != nil && holder.ID != userID {
		return UsernameHeldAsEmail(username, holder.ID)
	}

	return nil
}

// RefuseEmailNamed refuses email for the account userID when it is another account's
// username (EmailHeldAsUsername). An address an account already holds is not asked: on
// the account itself the write leaves it as it is held, and on another account the
// address's own unique index refuses it, in its own words.
func RefuseEmailNamed[Tx any](ctx context.Context, r CrossReader[Tx], tx Tx, userID impulse.UUID, email string) error {
	holder, err := r.UserByEmailIn(ctx, tx, email)
	if err != nil {
		return errors.Wrap(err, "CrossReader.UserByEmailIn()")
	}
	if holder != nil {
		return nil
	}
	named, err := r.UserByUsernameIn(ctx, tx, email)
	if err != nil {
		return errors.Wrap(err, "CrossReader.UserByUsernameIn()")
	}
	if named != nil && named.ID != userID {
		return EmailHeldAsUsername(email, named.ID)
	}

	return nil
}

// RefuseNewUserCrossed refuses the new account user, whose row is id, when its username
// is an address another account holds or its address is another account's username. An
// account made under its own address, in any case of its ASCII letters, is asked
// neither: its two values are one, and the indexes refuse it as they refuse an address
// another account holds or a username another account has.
func RefuseNewUserCrossed[Tx any](ctx context.Context, r CrossReader[Tx], tx Tx, id impulse.UUID, user *InsertSessionUser) error {
	if user.Email != nil && util.EqualASCIIFold(user.Username, *user.Email) {
		return nil
	}
	if err := RefuseUsernameHeld(ctx, r, tx, id, user.Username); err != nil {
		return err
	}
	if user.Email == nil {
		return nil
	}

	return RefuseEmailNamed(ctx, r, tx, id, *user.Email)
}

// RefuseRenameCrossed refuses the rename of the account userID from oldUsername to
// newUsername when the new name is an address another account holds. A new name that
// is the old one in another case of its ASCII letters leaves the name as it is held and
// is not asked.
func RefuseRenameCrossed[Tx any](ctx context.Context, r CrossReader[Tx], tx Tx, userID impulse.UUID, oldUsername, newUsername string) error {
	if util.EqualASCIIFold(oldUsername, newUsername) {
		return nil
	}

	return RefuseUsernameHeld(ctx, r, tx, userID, newUsername)
}
