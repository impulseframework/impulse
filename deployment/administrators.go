package deployment

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/session"
)

// Administrator is one auth's first administrator as a release invites them.
type Administrator struct {
	// Email is the address the placement names.
	Email string
	// Invite and Reinvite are the auth's own (its InviteAdministrator and
	// ReinviteAdministrator).
	Invite, Reinvite func(ctx context.Context, email string) (*session.FirstAdministrator, error)
}

// invitationRefused says where a refusal of the first administrator's invitation came
// from, and, for one made for want of a mailbox, which settings give the environment its
// mailbox: the auth has already said which setting names the address.
func invitationRefused(err error, auth, method string) error {
	if errors.Is(err, session.ErrFirstAdministratorNoMailbox) {
		return errors.Wrapf(err, "%s.Auth.%s(): give the environment its mailbox before this release, the deployment's hand step for the mailbox: "+
			"name the mailbox (APP_MAIL_MAILBOX) and add its app password (the secret APP_MAIL_APP_PASSWORD), then run the release again", auth, method)
	}

	return errors.Wrapf(err, "%s.Auth.%s()", auth, method)
}

// reportAdministrator writes what was done about one auth's first administrator: the
// address and when the invitation runs out, never its link, which is in the message alone.
func reportAdministrator(out io.Writer, auth string, invited *session.FirstAdministrator) {
	for _, address := range invited.Withdrawn {
		fmt.Fprintf(out, "Withdrew the invitation of the %s auth's first administrator mailed to %s: its link no longer opens\n", auth, address)
	}
	switch invited.Outcome {
	case session.FirstAdministratorInvited:
		fmt.Fprintf(out, "Invited the %s auth's first administrator: the invitation was mailed to %s and runs out %s\n", auth, invited.Email, invited.ExpiresAt.UTC().Format(time.RFC3339))
	case session.FirstAdministratorStanding:
		fmt.Fprintf(out, "The %s auth's first administrator is invited: the invitation mailed to %s stands until %s, and nothing was mailed\n",
			auth, invited.Email, invited.ExpiresAt.UTC().Format(time.RFC3339))
	case session.FirstAdministratorRoleHeld:
		fmt.Fprintf(out, "Somebody holds the Super Administrator role in the %s auth: no first administrator invited\n", auth)
	}
}
