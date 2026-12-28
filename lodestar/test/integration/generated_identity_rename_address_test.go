//go:build skipAuth

package integration

import (
	"context"
	"strings"
	"testing"

	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/httpio"
	"github.com/impulseframework/impulse/lodestar/app"
	"github.com/impulseframework/impulse/lodestar/pkg/identity/crewidentity"
	"github.com/impulseframework/impulse/resource"
)

// TestGeneratedIdentityRenameToAnotherAccountsAddress holds the generated rename to the
// rule that an address belongs to one account, over the crew's real tables. The rename
// writes the user's row in a transaction of the application's, past the session
// library's own writes, so it asks the rule itself: a new name that is an address another
// account holds, here one an administrator entered and nobody has confirmed, is a
// Conflict in the sentence the session library's own rename says, in any case of its
// ASCII letters, and the account keeps its name. The address an account holds itself is
// its own to take as its name.
func TestGeneratedIdentityRenameToAnotherAccountsAddress(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := newServed(ctx, t)

	identities, err := crewidentity.NewClient(s.access, s.crew.Session().API(), app.NewSectorMaker(s.tenants, s.live))
	if err != nil {
		t.Fatalf("crewidentity.NewClient() error = %v", err)
	}
	client := resource.NewSpannerClient(s.db.Client)
	rename := func(userID impulse.UUID, username string) error {
		return client.ExecuteFunc(ctx, func(ctx context.Context, txn resource.ReadWriteTransaction) error {
			return (&crewidentity.RenameCrewUser{UserID: userID, Username: username}).Execute(ctx, txn, identities)
		})
	}
	// named fails unless the crew's lookup by username finds want under name.
	named := func(t *testing.T, name string, want impulse.UUID) {
		t.Helper()

		user, err := s.crew.Session().API().UserByUsername(ctx, name)
		if err != nil {
			t.Fatalf("UserByUsername(%q) error = %v", name, err)
		}
		if user.ID != want {
			t.Errorf("UserByUsername(%q) found %s, want %s", name, user.ID, want)
		}
	}

	suffix := identitySuffix()
	held := "pat-" + suffix + "@example.com"
	s.seedCrewAccount(ctx, t, "pat-"+suffix, &held)
	mover := s.seedCrewAccount(ctx, t, "mover-"+suffix, nil)

	const words = "Another account already uses this as its email address. Choose another username."
	for _, name := range []string{held, strings.ToUpper(held)} {
		if err := rename(mover, name); !httpio.HasConflict(err) || httpio.Message(err) != words {
			t.Errorf("a rename to %q, the address another account holds: error = %v, want a Conflict saying %q", name, err, words)
		}
	}
	named(t, "mover-"+suffix, mover)

	own := "own-" + suffix + "@example.com"
	owner := s.seedCrewAccount(ctx, t, "own-"+suffix, &own)
	if err := rename(owner, strings.ToUpper(own)); err != nil {
		t.Fatalf("a rename to %q, the address the account holds itself: error = %v, want it renamed", strings.ToUpper(own), err)
	}
	named(t, own, owner)
}
