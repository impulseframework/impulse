package session

import (
	"context"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/sessionstorage"
	gomock "go.uber.org/mock/gomock"
)

// TestAuth_invitationsWaitingReadsTheAddressOnly pins how the invitations that wait for a
// person's address are read for a sign-in through Google: those that stand for the
// address Google vouched for, through the store's read by address and never the list of
// every invitation, with the one the browser carries left out. A sign-in that completes a
// wait, and an identity that carries no word of Google's, read nothing.
func TestAuth_invitationsWaitingReadsTheAddressOnly(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		fromPending bool
		verified    bool
		// wantOther says the other invitation to Pat is returned; wantAddressReads is how
		// often the store is asked for one address's invitations.
		wantOther        bool
		wantAddressReads int
	}{
		{name: "an identity that carries Google's word for the address: the other invitation to it, through one read by address", verified: true, wantOther: true, wantAddressReads: 1},
		{name: "a sign-in that completes a wait: none, and nothing read", fromPending: true, verified: true},
		{name: "an identity that carries no word of Google's: none, and nothing read"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f, _, links := newMailFixture(t, gomock.NewController(t))
			invitation := func(email string) *sessionstorage.MailLink {
				link := &sessionstorage.MailLink{
					ID: impulse.Must(impulse.NewUUID()), Kind: sessionstorage.MailLinkInvitation, TokenHash: hashPendingToken([]byte(email + time.Now().String())),
					Email: email, TenantID: "lakeside", ExpiresAt: time.Now().Add(time.Hour),
				}
				links.insert(link)

				return link
			}
			carried := invitation("pat@lakeside.edu")
			other := invitation("pat@lakeside.edu")
			invitation("sam@lakeside.edu")
			at := &signInAttempt{
				registration: "google", fromPending: tt.fromPending,
				identity: &sessioninfo.Identity{Method: sessioninfo.MethodGoogle, Connection: "lakeside", Subject: "sub-pat", Email: "Pat@Lakeside.EDU", EmailVerified: tt.verified},
			}

			waiting, err := f.auth.invitationsWaiting(context.Background(), at, invitationOf(carried))
			if err != nil {
				t.Fatalf("invitationsWaiting() error = %v", err)
			}

			var want []impulse.UUID
			if tt.wantOther {
				want = []impulse.UUID{other.ID}
			}
			var got []impulse.UUID
			for _, inv := range waiting {
				got = append(got, inv.ID)
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("invitationsWaiting() (-want +got):\n%s", diff)
			}
			if list, byAddress := links.reads(); list != 0 || byAddress != tt.wantAddressReads {
				t.Errorf("the store was asked for the list %d time(s) and for one address's invitations %d time(s), want 0 and %d", list, byAddress, tt.wantAddressReads)
			}
		})
	}
}
