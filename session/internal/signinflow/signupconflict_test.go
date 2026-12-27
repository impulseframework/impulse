package signinflow

import (
	"context"
	"testing"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/httpio"
	"github.com/impulseframework/impulse/session/internal/dbtype"
)

// crossedInsertDriver is the store kept in memory whose insert of a user is refused as
// a store refuses an address that is another account's username, taken since the
// transaction read it free: with the store's own 409, whose sentence tells an
// administrator which field it is, and which SignInConflict names as the address's
// conflict.
type crossedInsertDriver struct {
	*memDriver
}

func (d crossedInsertDriver) InsertUserIn(_ context.Context, _ *memTx, user *dbtype.InsertSessionUser) (impulse.UUID, error) {
	return impulse.NilUUID, errors.Wrap(dbtype.EmailHeldAsUsername(*user.Email, impulse.Must(impulse.NewUUID())), "dbtype.EmailHeldAsUsername()")
}

func (d crossedInsertDriver) SignInConflict(err error) dbtype.SignInConflict {
	if crossed := dbtype.CrossedFieldConflict(err); crossed != dbtype.NoSignInConflict {
		return crossed
	}

	return d.memDriver.SignInConflict(err)
}

// TestSignUp_anAddressTakenSinceItWasReadFreeIsAnAddressInUse holds a sign-up to the one
// sentence its person has for an address that belongs to another account. SignUp reads
// the address free and then writes the account; an address another account took in
// between, as its address or as its username, ends the transaction with the address's
// conflict (dbtype.EmailConflict). That is answered 409 in the words of an address in
// use, as the read answers it, and never in the store's own words, which say which
// field the other account has it in. Nothing is written and the link stands.
func TestSignUp_anAddressTakenSinceItWasReadFreeIsAnAddressInUse(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// driver is the store the sign-up runs over, and next what its commit does.
		driver func(store *memStore) Driver[*memTx]
		next   []commitOutcome
	}{
		{
			name: "taken as another account's username, which the store's own read refuses",
			driver: func(store *memStore) Driver[*memTx] {
				return crossedInsertDriver{memDriver: &memDriver{store: store}}
			},
		},
		{
			name: "taken as another account's address, which the users table's index refuses",
			driver: func(store *memStore) Driver[*memTx] {
				return &memDriver{store: store}
			},
			next: []commitOutcome{emailConflicts},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			store := newMemStore()
			store.methods["password"] = openMethod("password", "")
			link := impulse.Must(impulse.NewUUID())
			store.invitations[link] = true
			store.next = tt.next
			address := "dana@north.example"
			account := &dbtype.InsertSessionUser{Username: "dana", Email: &address, EmailVerified: true}

			_, err := SignUp(t.Context(), tt.driver(store), "password", methodAudience, account, link, nil)

			if !httpio.HasConflict(err) || httpio.Message(err) != dbtype.EmailInUseMessage {
				t.Errorf("SignUp() error = %v, message %q, want 409 with %q", err, httpio.Message(err), dbtype.EmailInUseMessage)
			}
			if store.userNamed("dana") != nil {
				t.Error("the sign-up that was refused left its account, want nothing written")
			}
			if !store.invitations[link] {
				t.Error("the sign-up that was refused spent its link, want the link standing")
			}
		})
	}
}
