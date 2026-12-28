package signinflow

import (
	"context"
	"testing"

	"github.com/go-playground/errors/v5"
	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/session/internal/dbtype"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/signin"
)

// waitingInvitation is one invitation a test hands the sign-in among those that wait for
// the person's address: into tenant, whose one role is named after it, ended (used or
// withdrawn since the Auth read it) where ended says so, and mailed to another address
// where elsewhere says so.
type waitingInvitation struct {
	tenant    string
	ended     bool
	elsewhere bool
}

// accountShape is the account a person has before a sign-in in these cases.
type accountShape int

const (
	// noAccount: nobody made an account for the person.
	noAccount accountShape = iota
	// accountMadeAhead: the application made an account under the person's address,
	// with no password, and nobody has signed in to it.
	accountMadeAhead
	// accountSignedInTo: as accountMadeAhead, and somebody has signed in to it, as a
	// session the application starts itself does.
	accountSignedInTo
	// accountHoldingAnother: as accountMadeAhead, holding another address of the
	// person's, confirmed.
	accountHoldingAnother
	// accountWithPassword: an account under the person's address that has a password.
	accountWithPassword
	// linkedAccount: an account the sign-in's own identity is linked to.
	linkedAccount
)

// otherAddress is the address an account made ahead holds of the person's own, beside the
// one invited.
const otherAddress = "pat@home.example"

// errAcceptorFailed is what the acceptance hook of these cases answers where it fails.
var errAcceptorFailed = errors.New("the acceptance hook failed")

// googleRequest is a first sign-in through Google by a person no user was created for,
// carrying no invitation; verified says Google vouched for the address.
func googleRequest(verified bool) *sessioninfo.NewSessionRequest {
	return &sessioninfo.NewSessionRequest{
		Reason: sessioninfo.ReasonLogin,
		Identity: &sessioninfo.Identity{
			Method: sessioninfo.MethodGoogle, Connection: "lakeside", Subject: "sub-pat", Email: stranger, SignInName: stranger, EmailVerified: verified,
		},
	}
}

// accountOf stores the account shape names for the person, none for noAccount, and
// answers its id (impulse.NilUUID for none).
func accountOf(store *memStore, shape accountShape) impulse.UUID {
	if shape == noAccount {
		return impulse.NilUUID
	}
	id := impulse.Must(impulse.NewUUID())
	user := &memUser{username: stranger}
	switch shape {
	case accountSignedInTo:
		user.signedIn = true
	case accountHoldingAnother:
		user.email, user.confirmed = otherAddress, true
	case accountWithPassword:
		user.proof = dbtype.ProofOfStored("the hash of the person's password")
	case linkedAccount:
		store.links[linkKey(sessioninfo.MethodGoogle, "lakeside", "sub-pat")] = id
	case noAccount, accountMadeAhead:
	}
	store.users[id] = user

	return id
}

// TestSignIn_theInvitationsThatWait pins what the flow does with the invitations that
// wait for the address of a person with no account (Rules.Waiting), at their first
// sign-in through Google, with no link opened. The oldest is taken as the sign-in's own.
// A run that ends holding it, not accepted, is answered by how it ended: one decided
// against it (the rules refuse or hold the sign-in, or the invitation is no longer live)
// passes it over at once, and one that failed runs once more with it, passing it over
// only when that run fails too. Once the account is made, each one left is accepted in a
// transaction of its own, on Google's word for its address; an acceptance that fails
// runs once more, the one whose commit another account's write of the address ends
// among them, which goes on without the address, and the invitation stands only when
// that run fails too. Only an identity whose method verified its address takes any, and
// only those mailed to it. An account made ahead with
// no password and no link counts as no account while nobody has signed in to it; any
// other account, and a linked identity, accept nothing without the link, and a run whose
// rules answer with an account that stands is decided against its invitation, so the
// sign-in is answered as with none waiting, also by a registration's own rule. A
// disabled account accepts none: the seam cases hold that.
func TestSignIn_theInvitationsThatWait(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		unverified bool
		// open is the default role of a Google method an administrator opened to sign-up,
		// "" for a method that is invite only.
		open string
		// account is the account the person has before the sign-in.
		account accountShape
		// carried is the invitation the browser carries, nil for none.
		carried *waitingInvitation
		waiting []waitingInvitation
		next    []commitOutcome
		// linkedMeanwhile says another sign-in of the same identity makes the person's
		// account and links it, committed, while the next run that ends in a lock conflict
		// runs.
		linkedMeanwhile bool
		// failOnce is the tenant of an invitation whose acceptance the hook fails the first
		// time, and refuse the tenant of one it fails every time; "" for none.
		failOnce, refuse string
		// raced is the tenant of an invitation whose acceptance loses a race for the
		// person's address races times: its transaction ends in an address conflict at its
		// commit, another account holding the address from the first one on; "" for none.
		// The test driver lets that account take an address that names the person's own
		// account, which the stores refuse (dbtype.RefuseEmailNamed): on them the race is
		// open only to an account the invited address does not name. The one more run
		// these cases hold reads no name.
		raced string
		races int
		// ruleRefuses is the tenant of an invitation the registration's own account rule
		// rejects the sign-in holding, answering the standard rule otherwise; "" for a
		// registration with no rule of its own.
		ruleRefuses string
		// invitedRule is what a registration's own account rule answers for the person's
		// account where the request holds an invitation, rejecting the sign-in where it
		// holds none; nil for no such rule. wantAsked is, for each time that rule was
		// asked, in order, whether the request held an invitation.
		invitedRule func(userID impulse.UUID) *signin.Resolution
		wantAsked   []bool
		// wantCode is the refusal expected, "" for a sign-in that works; wantGranted the
		// roles the acceptances and the method gave, wantAccepted the invitations marked
		// accepted and wantLive those that still stand, each the carried one first and
		// then in the order of waiting; wantAddress the address the person's account holds
		// after a sign-in that works.
		wantCode     sessioninfo.LoginRefusalCode
		wantGranted  []string
		wantAccepted []bool
		wantLive     []bool
		wantAddress  string
	}{
		{
			name:         "two waiting: the oldest is taken and makes the account, and the other is accepted after it",
			waiting:      []waitingInvitation{{tenant: "north"}, {tenant: "south"}},
			wantGranted:  []string{"north-role", "south-role"},
			wantAccepted: []bool{true, true},
			wantLive:     []bool{false, false},
			wantAddress:  stranger,
		},
		{
			name:         "the oldest ended since it was read: its run commits nothing, and the next is taken",
			waiting:      []waitingInvitation{{tenant: "north", ended: true}, {tenant: "south"}},
			wantGranted:  []string{"south-role"},
			wantAccepted: []bool{false, true},
			wantLive:     []bool{false, false},
			wantAddress:  stranger,
		},
		{
			name:         "every one ended: the sign-in is the one without them, refused as not invited, with nothing written",
			waiting:      []waitingInvitation{{tenant: "north", ended: true}},
			wantCode:     sessioninfo.RefusedNotInvited,
			wantAccepted: []bool{false},
			wantLive:     []bool{false},
		},
		{
			name:         "an identity whose method did not verify its address takes none: refused as not invited, the invitation standing",
			unverified:   true,
			waiting:      []waitingInvitation{{tenant: "north"}},
			wantCode:     sessioninfo.RefusedNotInvited,
			wantAccepted: []bool{false},
			wantLive:     []bool{true},
		},
		{
			name:         "an invitation mailed to another address is not taken: refused as not invited, the invitation standing",
			waiting:      []waitingInvitation{{tenant: "north", elsewhere: true}},
			wantCode:     sessioninfo.RefusedNotInvited,
			wantAccepted: []bool{false},
			wantLive:     []bool{true},
		},
		{
			name:         "the run that took the oldest ends in a conflict: it runs once more with the same invitation, and both are accepted",
			waiting:      []waitingInvitation{{tenant: "north"}, {tenant: "south"}},
			next:         []commitOutcome{conflicts},
			wantGranted:  []string{"north-role", "south-role"},
			wantAccepted: []bool{true, true},
			wantLive:     []bool{false, false},
			wantAddress:  stranger,
		},
		{
			name:         "the run that took the oldest ends in a lock conflict: it runs once more with the same invitation, and both are accepted",
			waiting:      []waitingInvitation{{tenant: "north"}, {tenant: "south"}},
			next:         []commitOutcome{lockConflicts},
			wantGranted:  []string{"north-role", "south-role"},
			wantAccepted: []bool{true, true},
			wantLive:     []bool{false, false},
			wantAddress:  stranger,
		},
		{
			name:         "the commit of the run that took the only one fails once, under a method that is invite only: it runs once more, and the invitation is accepted",
			waiting:      []waitingInvitation{{tenant: "north"}},
			next:         []commitOutcome{fails},
			wantGranted:  []string{"north-role"},
			wantAccepted: []bool{true},
			wantLive:     []bool{false},
			wantAddress:  stranger,
		},
		{
			name:         "the commit of the run that took the only one fails once, under a method open with a default role: it runs once more, the invitation is accepted, and the default role is not given",
			open:         "Member",
			waiting:      []waitingInvitation{{tenant: "north"}},
			next:         []commitOutcome{fails},
			wantGranted:  []string{"north-role"},
			wantAccepted: []bool{true},
			wantLive:     []bool{false},
			wantAddress:  stranger,
		},
		{
			name:         "the commit of the run that took the only one fails twice, under an open method: the invitation is passed over and stands, unmarked, and the account is made with the default role, as without it",
			open:         "Member",
			waiting:      []waitingInvitation{{tenant: "north"}},
			next:         []commitOutcome{fails, fails},
			wantGranted:  []string{"google:Member"},
			wantAccepted: []bool{false},
			wantLive:     []bool{true},
		},
		{
			name:         "the commit of the run that took the oldest fails twice, and that of the run that took the next fails once: the oldest is passed over and stands, and the next has a second run of its own and is accepted",
			waiting:      []waitingInvitation{{tenant: "north"}, {tenant: "south"}},
			next:         []commitOutcome{fails, fails, fails},
			wantGranted:  []string{"south-role"},
			wantAccepted: []bool{false, true},
			wantLive:     []bool{true, false},
			wantAddress:  stranger,
		},
		{
			// A guard: it holds before a failed run runs once more too.
			name:            "a lock conflict while another sign-in of the identity links it: the next run finds the link, nothing is accepted, and the person is signed in to that account",
			waiting:         []waitingInvitation{{tenant: "north"}},
			next:            []commitOutcome{lockConflicts},
			linkedMeanwhile: true,
			wantAccepted:    []bool{false},
			wantLive:        []bool{true},
		},
		{
			name:         "the acceptance hook fails once and then accepts: the invitation is accepted on its second run",
			waiting:      []waitingInvitation{{tenant: "north"}},
			failOnce:     "north",
			wantGranted:  []string{"north-role"},
			wantAccepted: []bool{true},
			wantLive:     []bool{false},
			wantAddress:  stranger,
		},
		{
			// A guard for the second failure: it holds before a failed run runs once more
			// too.
			name:         "the acceptance hook fails for the oldest every time: the next is taken, and the oldest stands",
			waiting:      []waitingInvitation{{tenant: "north"}, {tenant: "south"}},
			refuse:       "north",
			wantGranted:  []string{"south-role"},
			wantAccepted: []bool{false, true},
			wantLive:     []bool{true, false},
			wantAddress:  stranger,
		},
		{
			name:         "the registration's own account rule rejects the sign-in that holds the oldest: the next is taken and makes the account, and the oldest stands",
			waiting:      []waitingInvitation{{tenant: "north"}, {tenant: "south"}},
			ruleRefuses:  "north",
			wantGranted:  []string{"south-role"},
			wantAccepted: []bool{false, true},
			wantLive:     []bool{true, false},
			wantAddress:  stranger,
		},
		{
			name:         "under an open method the taken one ended since it was read: the next is taken, and its role is given and the default role is not",
			open:         "Member",
			waiting:      []waitingInvitation{{tenant: "north", ended: true}, {tenant: "south"}},
			wantGranted:  []string{"south-role"},
			wantAccepted: []bool{false, true},
			wantLive:     []bool{false, false},
			wantAddress:  stranger,
		},
		{
			name:         "under an open method the browser's invitation ended since it was read, with another waiting: the account is made with the default role, and the other is accepted on Google's word",
			open:         "Member",
			carried:      &waitingInvitation{tenant: "north", ended: true},
			waiting:      []waitingInvitation{{tenant: "south"}},
			wantGranted:  []string{"google:Member", "south-role"},
			wantAccepted: []bool{false, true},
			wantLive:     []bool{false, false},
			wantAddress:  stranger,
		},
		{
			// A guard: an account made ahead that nobody has signed in to accepted before
			// the read of its last sign-in too.
			name:         "an account made ahead with no password and no link that nobody has signed in to counts as no account: its first link takes the invitation",
			account:      accountMadeAhead,
			waiting:      []waitingInvitation{{tenant: "north"}},
			wantGranted:  []string{"north-role"},
			wantAccepted: []bool{true},
			wantLive:     []bool{false},
			wantAddress:  stranger,
		},
		{
			name:         "an account with no password and no link that somebody has signed in to is an account: it is linked as with none waiting, nothing is given, and the invitation stands, unmarked",
			account:      accountSignedInTo,
			waiting:      []waitingInvitation{{tenant: "north"}},
			wantAccepted: []bool{false},
			wantLive:     []bool{true},
		},
		{
			name:         "an account made ahead that holds another address of the person's, confirmed, accepts every invitation waiting, and keeps its address",
			account:      accountHoldingAnother,
			waiting:      []waitingInvitation{{tenant: "north"}, {tenant: "south"}},
			wantGranted:  []string{"north-role", "south-role"},
			wantAccepted: []bool{true, true},
			wantLive:     []bool{false, false},
			wantAddress:  otherAddress,
		},
		{
			name:         "the acceptance of another invitation loses a race for its address once: it runs once more and is accepted, and the address stays with the other account",
			account:      accountMadeAhead,
			carried:      &waitingInvitation{tenant: "north", ended: true},
			waiting:      []waitingInvitation{{tenant: "south"}},
			raced:        "south",
			races:        1,
			wantGranted:  []string{"south-role"},
			wantAccepted: []bool{false, true},
			wantLive:     []bool{false, false},
		},
		{
			name:         "the acceptance hook fails once for another invitation and then accepts: that acceptance runs once more, and both are accepted",
			waiting:      []waitingInvitation{{tenant: "north"}, {tenant: "south"}},
			failOnce:     "south",
			wantGranted:  []string{"north-role", "south-role"},
			wantAccepted: []bool{true, true},
			wantLive:     []bool{false, false},
			wantAddress:  stranger,
		},
		{
			name:         "the commit of another invitation's acceptance fails once: that acceptance runs once more, and both are accepted",
			waiting:      []waitingInvitation{{tenant: "north"}, {tenant: "south"}},
			next:         []commitOutcome{commits, fails},
			wantGranted:  []string{"north-role", "south-role"},
			wantAccepted: []bool{true, true},
			wantLive:     []bool{false, false},
			wantAddress:  stranger,
		},
		{
			name:         "the commit of another invitation's acceptance fails twice: it stands, unmarked, and the invitation after it is still accepted",
			waiting:      []waitingInvitation{{tenant: "north"}, {tenant: "south"}, {tenant: "west"}},
			next:         []commitOutcome{commits, fails, fails},
			wantGranted:  []string{"north-role", "west-role"},
			wantAccepted: []bool{true, false, true},
			wantLive:     []bool{false, true, false},
			wantAddress:  stranger,
		},
		{
			// A guard: an acceptance that loses the race stood before it ran once more too.
			name:         "the acceptance of another invitation loses a race for its address twice: it stands, unmarked, and the invitation after it is still accepted",
			account:      accountMadeAhead,
			carried:      &waitingInvitation{tenant: "north", ended: true},
			waiting:      []waitingInvitation{{tenant: "south"}, {tenant: "west"}},
			raced:        "south",
			races:        2,
			wantGranted:  []string{"west-role"},
			wantAccepted: []bool{false, false, true},
			wantLive:     []bool{false, true, false},
		},
		{
			name:    "a registration's own rule links only an invited person, and her account is one somebody has signed in to: the rule is asked again without the invitation, and the sign-in is refused as with none waiting, the invitation standing, unmarked",
			account: accountSignedInTo,
			waiting: []waitingInvitation{{tenant: "north"}},
			invitedRule: func(userID impulse.UUID) *signin.Resolution {
				return signin.Link(userID, true)
			},
			wantAsked:    []bool{true, false},
			wantCode:     sessioninfo.RefusedIdentityRejected,
			wantAccepted: []bool{false},
			wantLive:     []bool{true},
		},
		{
			name:    "a registration's own rule asks for the password only of an invited person, and her account has one: the rule is asked again without the invitation, and the sign-in is refused as with none waiting, the invitation standing, unmarked",
			account: accountWithPassword,
			waiting: []waitingInvitation{{tenant: "north"}},
			invitedRule: func(userID impulse.UUID) *signin.Resolution {
				return signin.Confirm(userID)
			},
			wantAsked:    []bool{true, false},
			wantCode:     sessioninfo.RefusedIdentityRejected,
			wantAccepted: []bool{false},
			wantLive:     []bool{true},
		},
		{
			name:         "an identity already linked is given none: nothing is given, and the invitation stands",
			account:      linkedAccount,
			waiting:      []waitingInvitation{{tenant: "north"}},
			wantAccepted: []bool{false},
			wantLive:     []bool{true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			store := newMemStore()
			store.next = tt.next
			d := &memDriver{store: store}
			hooks := &roleHooks{store: store}
			failed := map[string]bool{}
			raced := 0
			accept := func(ctx context.Context, tx *memTx, userID impulse.UUID, username string, inv *sessioninfo.Invitation) (func(ctx context.Context), error) {
				if inv.TenantID == tt.raced && raced < tt.races {
					// Another account takes the address as this run commits.
					if raced == 0 {
						store.meanwhile = func() {
							store.users[impulse.Must(impulse.NewUUID())] = &memUser{username: "other", email: stranger}
						}
					}
					raced++
					store.next = append([]commitOutcome{emailConflicts}, store.next...)
				}
				switch {
				case inv.TenantID == tt.refuse:
					return nil, errAcceptorFailed
				case inv.TenantID == tt.failOnce && !failed[inv.TenantID]:
					failed[inv.TenantID] = true

					return nil, errAcceptorFailed
				}

				return hooks.accept(ctx, tx, userID, username, inv)
			}
			rules := Rules[*memTx]{Method: "google", Audience: methodAudience, Policy: hooks.policy, Accept: accept}
			if tt.open != "" {
				store.methods["google"] = openMethod("google", tt.open)
				rules.SignUp = hooks.signUp
			}
			if tt.ruleRefuses != "" {
				rules.Account = func(_ context.Context, _ *memTx, req *sessioninfo.NewSessionRequest) (*signin.Resolution, error) {
					if req.Invitation != nil && req.Invitation.TenantID == tt.ruleRefuses {
						return signin.Reject(sessioninfo.RefusedIdentityRejected), nil
					}

					return signin.Standard(), nil
				}
			}
			if tt.linkedMeanwhile {
				store.meanwhile = func() {
					accountOf(store, linkedAccount)
				}
			}
			id := accountOf(store, tt.account)
			var asked []bool
			if tt.invitedRule != nil {
				rules.Account = func(_ context.Context, _ *memTx, req *sessioninfo.NewSessionRequest) (*signin.Resolution, error) {
					asked = append(asked, req.Invitation != nil)
					if req.Invitation == nil {
						return signin.Reject(sessioninfo.RefusedIdentityRejected), nil
					}

					return tt.invitedRule(id), nil
				}
			}
			before := len(store.users)
			req := googleRequest(!tt.unverified)
			var all []*sessioninfo.Invitation
			if tt.carried != nil {
				req.Invitation = store.invite(stranger, tt.carried.tenant, tt.carried.tenant+"-role")
				store.invitations[req.Invitation.ID] = !tt.carried.ended
				all = append(all, req.Invitation)
			}
			for _, w := range tt.waiting {
				address := stranger
				if w.elsewhere {
					address = "sam@lakeside.edu"
				}
				inv := store.invite(address, w.tenant, w.tenant+"-role")
				if w.ended {
					store.invitations[inv.ID] = false
				}
				rules.Waiting = append(rules.Waiting, inv)
				all = append(all, inv)
			}

			err := signInWith(t, d, req, rules)

			if tt.wantCode != "" {
				if got := sessioninfo.LoginRefusalCodeOf(err); got != tt.wantCode {
					t.Errorf("SignIn() error = %v (code %q), want the refusal %q", err, got, tt.wantCode)
				}
				if len(store.users) != before || store.sessions != 0 {
					t.Errorf("the store holds %d user(s) and %d session(s), want nothing written", len(store.users), store.sessions)
				}
				if linked, ok := store.links[linkKey(sessioninfo.MethodGoogle, "lakeside", "sub-pat")]; ok {
					t.Errorf("the identity is linked to %v, want nothing written", linked)
				}
			} else {
				if err != nil {
					t.Fatalf("SignIn() error = %v", err)
				}
				users := 1
				if tt.raced != "" {
					users = 2
					if other := store.userNamed("other"); other == nil || other.email != stranger {
						t.Errorf("the other account = %v, want it holding the address %q", other, stranger)
					}
				}
				user := store.userNamed(stranger)
				if user == nil || len(store.users) != users || store.sessions != 1 {
					t.Fatalf("the store holds %d user(s), the person's %v, and %d session(s), want the person's one account signed in", len(store.users), user, store.sessions)
				}
				if linked, ok := store.links[linkKey(sessioninfo.MethodGoogle, "lakeside", "sub-pat")]; !ok || store.users[linked] != user {
					t.Errorf("the identity is linked to %v (linked %t), want the person's account", linked, ok)
				}
				if user.email != tt.wantAddress {
					t.Errorf("the account's address = %q, want %q", user.email, tt.wantAddress)
				}
			}
			if tt.wantAsked != nil {
				if diff := cmp.Diff(tt.wantAsked, asked); diff != "" {
					t.Errorf("whether the request held an invitation each time the rule was asked (-want +got):\n%s", diff)
				}
			}
			if diff := cmp.Diff(tt.wantGranted, store.granted[stranger]); diff != "" {
				t.Errorf("the roles the acceptances and the method gave (-want +got):\n%s", diff)
			}
			accepted := make([]bool, 0, len(all))
			live := make([]bool, 0, len(all))
			for _, inv := range all {
				accepted = append(accepted, inv.Accepted)
				live = append(live, store.invitations[inv.ID])
			}
			if diff := cmp.Diff(tt.wantAccepted, accepted); diff != "" {
				t.Errorf("the invitations marked accepted (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantLive, live); diff != "" {
				t.Errorf("the invitations that stand (-want +got):\n%s", diff)
			}
		})
	}
}
