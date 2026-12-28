package signinflow

import (
	"context"
	"testing"

	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/session/internal/dbtype"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/signin"
)

// racedDriver is the store kept in memory as the sign-in that lost a race for its
// identity reads it. The winner's account and link are committed, and before says,
// read by read, whether a read of the link came before that commit and finds none; a
// read past its end reads the store.
type racedDriver struct {
	*memDriver
	before []bool
	reads  int
}

func (d *racedDriver) IdentityIn(ctx context.Context, tx *memTx, method sessioninfo.AuthMethod, connection, subject string) (*dbtype.SessionIdentity, error) {
	read := d.reads
	d.reads++
	if read < len(d.before) && d.before[read] {
		return nil, nil
	}

	return d.memDriver.IdentityIn(ctx, tx, method, connection, subject)
}

// TestSignIn_aFirstSignInThatLostARaceRunsOnceMore pins what the resolution does with a
// first sign-in that read its identity as linked to no user while another first
// sign-in of the same identity was committing its account and its link. A run that
// refuses such a sign-in, or finds the invitation both carried used, reads the link
// once more and runs again where the identity is linked by then, and the next run
// signs the person in to the winner's account. Every run asks, a run that follows a
// transaction the database ended among them, until one has found the link: the run
// after that does not ask, so a link that is gone again leaves the refusal standing
// and the resolution does not go round on it.
func TestSignIn_aFirstSignInThatLostARaceRunsOnceMore(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// before says which reads of the link came before the winner's commit.
		before []bool
		// answers are what the registration's own rule answers, call by call: rejects,
		// provisions an account of its own, or hands over to the standard rule; the last
		// one stands for every later call.
		answers []func() *signin.Resolution
		// invited says the sign-in carries the invitation the winner has consumed, and
		// byCode that its acceptance rests on the code mailed to the invited address,
		// which the sign-in has entered.
		invited bool
		byCode  bool
		// outcomes are what the store does with the commits, in order.
		outcomes []commitOutcome
		// wantCode is the refusal expected, "" for a session with the winner's account;
		// wantRule is how often the rule is called, once a run that reads no link.
		wantCode sessioninfo.LoginRefusalCode
		wantRule int
		// wantReads, where it is set, is how often the link is read, the read after a
		// refusal or a dead invitation included.
		wantReads int
	}{
		{
			name:     "refused beside the winner's account: the link is there at the second read, and the next run signs in by it",
			before:   []bool{true},
			answers:  []func() *signin.Resolution{rejects},
			wantRule: 1,
		},
		{
			name:     "the invitation both carried is used: the link is there at the second read, and the next run signs in by it",
			before:   []bool{true},
			answers:  []func() *signin.Resolution{standard},
			invited:  true,
			wantRule: 1,
		},
		{
			name:      "the invitation both carried is used, and the sign-in rests on its code: the next run finds the link, and is told the invitation has ended, as any sign-in by that link that enters the code is",
			before:    []bool{true},
			answers:   []func() *signin.Resolution{standard},
			invited:   true,
			byCode:    true,
			wantCode:  sessioninfo.RefusedInvitationExpired,
			wantRule:  1,
			wantReads: 3,
		},
		{
			name:     "refused in the run after a transaction the database ended: that run reads the link once more too",
			before:   []bool{true, true},
			answers:  []func() *signin.Resolution{provisions, rejects},
			outcomes: []commitOutcome{lockConflicts},
			wantRule: 2,
		},
		{
			name:     "refused, and no link at the second read: the refusal stands",
			before:   []bool{true, true},
			answers:  []func() *signin.Resolution{rejects},
			wantCode: sessioninfo.RefusedIdentityRejected,
			wantRule: 1,
		},
		{
			name:     "the invitation is used, and no link at the second read: the invitation's end stands",
			before:   []bool{true, true},
			answers:  []func() *signin.Resolution{standard},
			invited:  true,
			wantCode: sessioninfo.RefusedInvitationExpired,
			wantRule: 1,
		},
		{
			name:     "the link found at the second read is gone at the next run: that run's refusal stands, and no run after it",
			before:   []bool{true, false, true, false, true, true},
			answers:  []func() *signin.Resolution{rejects},
			wantCode: sessioninfo.RefusedIdentityRejected,
			wantRule: 2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			store := newMemStore()
			store.next = tt.outcomes
			winner := impulse.Must(impulse.NewUUID())
			store.users[winner] = &memUser{username: "pat.lee"}
			identity := &sessioninfo.Identity{Method: sessioninfo.MethodAzure, Connection: "tenant-1", Subject: "oid-pat", Email: stranger, SignInName: "pat.lee@tenant-1.example"}
			store.links[linkKey(identity.Method, identity.Connection, identity.Subject)] = winner
			req := &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonLogin, Identity: identity}
			if tt.invited {
				req.Invitation = store.invite(stranger, "lakeside", "Teacher")
				store.invitations[req.Invitation.ID] = false
				req.Invitation.AddressProven = tt.byCode
			}
			calls := 0
			rules := Rules[*memTx]{Method: "azure", Audience: methodAudience, ConfirmAddress: tt.byCode, Account: func(context.Context, *memTx, *sessioninfo.NewSessionRequest) (*signin.Resolution, error) {
				answer := tt.answers[min(calls, len(tt.answers)-1)]
				calls++

				return answer(), nil
			}}
			d := &racedDriver{memDriver: &memDriver{store: store}, before: tt.before}

			err := SignIn(t.Context(), d, impulse.Must(impulse.NewUUID()), &dbtype.InsertSession{}, req, rules)

			wantSessions := 0
			if tt.wantCode == "" {
				if err != nil {
					t.Fatalf("SignIn() error = %v, want the person signed in by the winner's link", err)
				}
				if req.UserID != winner {
					t.Errorf("SignIn() signed in user %s, want the winner's account %s", req.UserID, winner)
				}
				wantSessions = 1
			} else {
				wantRefusal(tt.wantCode)(t, err)
			}
			if store.sessions != wantSessions {
				t.Errorf("the store holds %d session(s), want %d", store.sessions, wantSessions)
			}
			if calls != tt.wantRule {
				t.Errorf("the rule was called %d time(s), want %d: once a run that reads no link", calls, tt.wantRule)
			}
			if tt.wantReads != 0 && d.reads != tt.wantReads {
				t.Errorf("the link was read %d time(s), want %d, the read after a refusal or a dead invitation included", d.reads, tt.wantReads)
			}
			if len(store.users) != 1 {
				t.Errorf("the store holds %d users, want the winner's account alone", len(store.users))
			}
		})
	}
}

// rejects is a rule's answer that refuses the sign-in, as the library's rules refuse one
// beside an account they read.
func rejects() *signin.Resolution {
	return signin.Reject("")
}

// standard is a rule's answer that hands over to the standard rule.
func standard() *signin.Resolution {
	return signin.Standard()
}

// provisions is a rule's answer that makes an account of its own.
func provisions() *signin.Resolution {
	return signin.Provision(&signin.NewUser{Username: "pat.other"}, nil)
}
