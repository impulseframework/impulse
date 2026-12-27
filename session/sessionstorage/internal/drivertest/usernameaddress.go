package drivertest

import (
	"context"
	"testing"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/httpio"
	"github.com/impulseframework/impulse/securehash"
	"github.com/impulseframework/impulse/session/internal/dbtype"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/signin"
)

// An address belongs to one account among one auth's: the account that holds it,
// confirmed or not, or the account whose username it is. The store refuses each write
// that would give an account a username that is an address another account holds, or an
// address that is another account's username, reading the other field in the write's own
// transaction. An account whose username is its own address passes every write, a write
// that leaves a value as the account holds it is not asked, and a store whose usernames
// are the addresses, or that keeps no addresses, is as it was. These cases pin it on both
// drivers.

func testUsernameHeldAsEmailRefused(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true})
	createUserHolding(ctx, t, in.Driver, "pat", "pat@lakeside.edu")
	kim := createUserHolding(ctx, t, in.Driver, "kim", "kim@lakeside.edu")
	if err := in.Driver.VerifyUserEmail(ctx, kim.ID, "kim@lakeside.edu"); err != nil {
		t.Fatalf("VerifyUserEmail() error = %v", err)
	}
	sam := createUser(ctx, t, in.Driver, "sam")

	for _, name := range []string{"pat@lakeside.edu", "PAT@Lakeside.EDU", "kim@lakeside.edu"} {
		_, err := in.Driver.CreateUser(ctx, &dbtype.InsertSessionUser{Username: name}, nil)
		assertConflictSays(t, "CreateUser("+name+")", err, dbtype.UsernameHeldAsEmailMessage)
		_, err = in.Driver.CreateUser(ctx, &dbtype.InsertSessionUser{Username: name, Email: strPtr("lee@lakeside.edu")}, nil)
		assertConflictSays(t, "CreateUser("+name+") with an address of its own", err, dbtype.UsernameHeldAsEmailMessage)
		assertNoAccountNamed(ctx, t, in.Driver, name)
		assertNoAccountHolds(ctx, t, in.Driver, "lee@lakeside.edu")

		err = in.Driver.SetUserUsername(ctx, sam.ID, name, nil)
		assertConflictSays(t, "SetUserUsername("+name+")", err, dbtype.UsernameHeldAsEmailMessage)
		if got := mustUser(ctx, t, in.Driver, sam.ID).Username; got != "sam" {
			t.Errorf("sam's username after the refused rename to %s = %q, want sam", name, got)
		}

		_, err = in.Addresses.InsertUserIn(ctx, &dbtype.InsertSessionUser{Username: name})
		if conflict := in.Addresses.SignInConflict(err); err == nil || conflict != dbtype.UsernameConflict {
			t.Errorf("InsertUserIn(%s) error = %v (conflict %d), want the username's conflict", name, err, conflict)
		}
		assertNoAccountNamed(ctx, t, in.Driver, name)
	}
}

func testEmailHeldAsUsernameRefused(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true})
	dana := createUser(ctx, t, in.Driver, "dana@lakeside.edu")
	sam := createUser(ctx, t, in.Driver, "sam")

	for _, email := range []string{"dana@lakeside.edu", "DANA@Lakeside.EDU"} {
		_, err := in.Driver.CreateUser(ctx, &dbtype.InsertSessionUser{Username: "lee", Email: strPtr(email)}, nil)
		assertConflictSays(t, "CreateUser(lee, "+email+")", err, dbtype.EmailHeldAsUsernameMessage)
		assertNoAccountNamed(ctx, t, in.Driver, "lee")

		err = in.Driver.SetUserEmail(ctx, sam.ID, strPtr(email), nil)
		assertConflictSays(t, "SetUserEmail("+email+")", err, dbtype.EmailHeldAsUsernameMessage)
		err = in.Driver.VerifyUserEmail(ctx, sam.ID, email)
		assertConflictSays(t, "VerifyUserEmail("+email+")", err, dbtype.EmailInUseMessage)
		if claimed, err := in.Driver.ClaimVerifiedEmail(ctx, sam.ID, email, nil); err != nil || claimed {
			t.Errorf("ClaimVerifiedEmail(%s) = %v, %v, want nothing written and no error", email, claimed, err)
		}
		if claimed, err := in.Addresses.ClaimVerifiedEmailIn(ctx, sam.ID, email); err != nil || claimed {
			t.Errorf("ClaimVerifiedEmailIn(%s) = %v, %v, want nothing written and no error", email, claimed, err)
		}
		if wrote, err := in.Addresses.VerifyUserEmailIfHeldIn(ctx, sam.ID, nil, email); err != nil || len(wrote) != 1 || wrote[0] {
			t.Errorf("VerifyUserEmailIfHeldIn(%s) = %v, %v, want nothing written and no error", email, wrote, err)
		}
		err = in.Addresses.VerifyUserEmailIn(ctx, sam.ID, email)
		if conflict := in.Addresses.SignInConflict(err); err == nil || conflict != dbtype.EmailConflict {
			t.Errorf("VerifyUserEmailIn(%s) error = %v (conflict %d), want the address's conflict", email, err, conflict)
		}
		assertEmail(t, "sam after the refused writes of "+email, mustUser(ctx, t, in.Driver, sam.ID), nil, false)

		_, err = in.Addresses.InsertUserIn(ctx, &dbtype.InsertSessionUser{Username: "lee", Email: strPtr(email), EmailVerified: true})
		if conflict := in.Addresses.SignInConflict(err); err == nil || conflict != dbtype.EmailConflict {
			t.Errorf("InsertUserIn(lee, %s) error = %v (conflict %d), want the address's conflict", email, err, conflict)
		}
		assertNoAccountNamed(ctx, t, in.Driver, "lee")
	}
	assertEmail(t, "the account named by the address", mustUser(ctx, t, in.Driver, dana.ID), nil, false)
}

func testOwnAddressAsUsername(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true})

	// An account made under its own address, in another case of its letters, is made,
	// and puts the address on again, confirms it and is renamed in another case.
	dana, err := in.Driver.CreateUser(ctx, &dbtype.InsertSessionUser{Username: "dana@lakeside.edu", Email: strPtr("Dana@Lakeside.edu")}, nil)
	if err != nil {
		t.Fatalf("CreateUser(dana@lakeside.edu, Dana@Lakeside.edu) error = %v", err)
	}
	if err := in.Driver.SetUserEmail(ctx, dana.ID, strPtr("DANA@lakeside.edu"), nil); err != nil {
		t.Errorf("SetUserEmail() of the account's own address error = %v", err)
	}
	if err := in.Driver.VerifyUserEmail(ctx, dana.ID, "dana@lakeside.edu"); err != nil {
		t.Errorf("VerifyUserEmail() of the account's own address error = %v", err)
	}
	assertEmail(t, "dana", mustUser(ctx, t, in.Driver, dana.ID), strPtr("dana@lakeside.edu"), true)
	if err := in.Driver.SetUserUsername(ctx, dana.ID, "Dana@Lakeside.edu", nil); err != nil {
		t.Errorf("SetUserUsername() to the account's own address error = %v", err)
	}
	// An account renamed to the address it holds, in another case of its letters, is
	// renamed.
	kim := createUserHolding(ctx, t, in.Driver, "kim", "kim@lakeside.edu")
	if err := in.Driver.SetUserUsername(ctx, kim.ID, "KIM@lakeside.edu", nil); err != nil {
		t.Errorf("SetUserUsername() to the address the account holds error = %v", err)
	}

	// Accounts made under their addresses and holding none take them by every write
	// of an address.
	lee := createUser(ctx, t, in.Driver, "lee@lakeside.edu")
	if claimed, err := in.Driver.ClaimVerifiedEmail(ctx, lee.ID, "lee@lakeside.edu", nil); err != nil || !claimed {
		t.Errorf("ClaimVerifiedEmail() of the account's own username = %v, %v, want written", claimed, err)
	}
	eve := createUser(ctx, t, in.Driver, "eve@lakeside.edu")
	if wrote, err := in.Addresses.VerifyUserEmailIfHeldIn(ctx, eve.ID, nil, "eve@lakeside.edu"); err != nil || len(wrote) != 1 || !wrote[0] {
		t.Errorf("VerifyUserEmailIfHeldIn() of the account's own username = %v, %v, want written", wrote, err)
	}
	fay := createUser(ctx, t, in.Driver, "fay@lakeside.edu")
	if err := in.Driver.SetUserEmail(ctx, fay.ID, strPtr("fay@lakeside.edu"), nil); err != nil {
		t.Errorf("SetUserEmail() of the account's own username error = %v", err)
	}
	gus := createUser(ctx, t, in.Driver, "gus@lakeside.edu")
	if err := in.Addresses.VerifyUserEmailIn(ctx, gus.ID, "gus@lakeside.edu"); err != nil {
		t.Errorf("VerifyUserEmailIn() of the account's own username error = %v", err)
	}
	if claimed, err := in.Addresses.ClaimVerifiedEmailIn(ctx, createUser(ctx, t, in.Driver, "hal@lakeside.edu").ID, "hal@lakeside.edu"); err != nil || !claimed {
		t.Errorf("ClaimVerifiedEmailIn() of the account's own username = %v, %v, want written", claimed, err)
	}
	if _, err := in.Addresses.InsertUserIn(ctx, &dbtype.InsertSessionUser{Username: "ivy@lakeside.edu", Email: strPtr("ivy@lakeside.edu"), EmailVerified: true}); err != nil {
		t.Errorf("InsertUserIn() of an account under its own address error = %v", err)
	}

	// A new account under its own address that another account holds is refused as an
	// address another account holds is.
	createUserHolding(ctx, t, in.Driver, "pat", "pat@lakeside.edu")
	_, err = in.Driver.CreateUser(ctx, &dbtype.InsertSessionUser{Username: "pat@lakeside.edu", Email: strPtr("pat@lakeside.edu")}, nil)
	assertConflictSays(t, "CreateUser(pat@lakeside.edu, pat@lakeside.edu)", err, dbtype.EmailInUseMessage)
	_, err = in.Addresses.InsertUserIn(ctx, &dbtype.InsertSessionUser{Username: "pat@lakeside.edu", Email: strPtr("pat@lakeside.edu"), EmailVerified: true})
	if conflict := in.Addresses.SignInConflict(err); err == nil || conflict != dbtype.EmailConflict {
		t.Errorf("InsertUserIn(pat@lakeside.edu, pat@lakeside.edu) error = %v (conflict %d), want the address's conflict", err, conflict)
	}
	assertNoAccountNamed(ctx, t, in.Driver, "pat@lakeside.edu")
}

func testPairStoredBeforeTheRule(ctx context.Context, t *testing.T, h *AuthHarness) {
	in := h.New(ctx, t, Auth, AuthConfig{Auth: true})
	// pair writes email on a new account, unconfirmed, beside an account named by it,
	// straight to the table: a pair stored before the rule.
	pair := func(holder, name string) (held, named impulse.UUID) {
		t.Helper()

		named = createUser(ctx, t, in.Driver, name).ID
		held = createUser(ctx, t, in.Driver, holder).ID
		h.WriteAddress(ctx, t, in.Raw, held, name, false)

		return held, named
	}

	sam, dana := pair("sam", "dana@lakeside.edu")
	if err := in.Driver.SetUserEmail(ctx, sam, strPtr("Dana@lakeside.edu"), nil); err != nil {
		t.Errorf("SetUserEmail() of the address the account holds error = %v", err)
	}
	if err := in.Driver.VerifyUserEmail(ctx, sam, "dana@lakeside.edu"); err != nil {
		t.Errorf("VerifyUserEmail() of the address the account holds error = %v", err)
	}
	assertEmail(t, "sam", mustUser(ctx, t, in.Driver, sam), strPtr("dana@lakeside.edu"), true)
	if err := in.Driver.SetUserUsername(ctx, dana, "DANA@lakeside.edu", nil); err != nil {
		t.Errorf("SetUserUsername() of the account's own name in another case error = %v", err)
	}
	if got := mustUser(ctx, t, in.Driver, dana).Username; got != "DANA@lakeside.edu" {
		t.Errorf("the account's username after the rename = %q, want DANA@lakeside.edu", got)
	}

	bo, _ := pair("bo", "eve@lakeside.edu")
	if claimed, err := in.Driver.ClaimVerifiedEmail(ctx, bo, "eve@lakeside.edu", nil); err != nil || !claimed {
		t.Errorf("ClaimVerifiedEmail() of the address the account holds = %v, %v, want written", claimed, err)
	}
	cy, _ := pair("cy", "fay@lakeside.edu")
	if wrote, err := in.Addresses.VerifyUserEmailIfHeldIn(ctx, cy, strPtr("fay@lakeside.edu"), "fay@lakeside.edu"); err != nil || len(wrote) != 1 || !wrote[0] {
		t.Errorf("VerifyUserEmailIfHeldIn() of the address the account holds = %v, %v, want written", wrote, err)
	}
	dee, _ := pair("dee", "gus@lakeside.edu")
	if err := in.Addresses.VerifyUserEmailIn(ctx, dee, "Gus@lakeside.edu"); err != nil {
		t.Errorf("VerifyUserEmailIn() of the address the account holds error = %v", err)
	}
	fin, _ := pair("fin", "hal@lakeside.edu")
	if claimed, err := in.Addresses.ClaimVerifiedEmailIn(ctx, fin, "hal@lakeside.edu"); err != nil || !claimed {
		t.Errorf("ClaimVerifiedEmailIn() of the address the account holds = %v, %v, want written", claimed, err)
	}
	for name, id := range map[string]impulse.UUID{"bo": bo, "cy": cy, "dee": dee, "fin": fin} {
		if user := mustUser(ctx, t, in.Driver, id); user.EmailVerifiedAt == nil {
			t.Errorf("%s's address after the write = %v, unconfirmed, want it confirmed", name, user.Email)
		}
	}
}

func testCrossingUnaskedElsewhere(ctx context.Context, t *testing.T, h *AuthHarness) {
	t.Run("a store whose usernames are the addresses", func(t *testing.T) {
		in := h.New(ctx, t, AuthUsernameIsEmail, AuthConfig{Auth: true})
		dana := createUser(ctx, t, in.Driver, "dana@lakeside.edu")
		lee := createUser(ctx, t, in.Driver, "lee@lakeside.edu")
		// The two values are one, so the database refuses a repeated one on either index,
		// in today's words for that index.
		_, err := in.Driver.CreateUser(ctx, &dbtype.InsertSessionUser{Username: "DANA@lakeside.edu"}, nil)
		if said := httpio.Message(err); !httpio.HasConflict(err) || (said != dbtype.UsernameTakenMessage && said != dbtype.EmailInUseMessage) {
			t.Errorf("CreateUser() of an address another account has: error = %v, want a Conflict in today's words for a taken username or address", err)
		}
		err = in.Driver.VerifyUserEmail(ctx, lee.ID, "dana@lakeside.edu")
		assertConflictSays(t, "VerifyUserEmail() of another account's address", err, dbtype.EmailInUseMessage)
		if err := in.Driver.VerifyUserEmail(ctx, lee.ID, "lee.new@lakeside.edu"); err != nil {
			t.Errorf("VerifyUserEmail() of a new address error = %v", err)
		}
		if got := mustUser(ctx, t, in.Driver, lee.ID).Username; got != "lee.new@lakeside.edu" {
			t.Errorf("the username after a verified new address = %q, want lee.new@lakeside.edu", got)
		}
		if claimed, err := in.Driver.ClaimVerifiedEmail(ctx, dana.ID, "dana@lakeside.edu", nil); err != nil || !claimed {
			t.Errorf("ClaimVerifiedEmail() of the account's own address = %v, %v, want written", claimed, err)
		}
		if _, err := in.Addresses.InsertUserIn(ctx, &dbtype.InsertSessionUser{Username: "ivy@lakeside.edu", EmailVerified: true}); err != nil {
			t.Errorf("InsertUserIn() error = %v", err)
		}
	})
	t.Run("a store without the address columns", func(t *testing.T) {
		in := h.New(ctx, t, WithoutAuth, AuthConfig{})
		pat := createUser(ctx, t, in.Driver, "pat@lakeside.edu")
		createUser(ctx, t, in.Driver, "dana@lakeside.edu")
		if err := in.Driver.SetUserUsername(ctx, pat.ID, "lee@lakeside.edu", nil); err != nil {
			t.Errorf("SetUserUsername() error = %v", err)
		}
	})
}

// testInvitationToAUsername runs the acceptance that rests on the mailed code
// (testInvitationByCode) where the invited address is an account's username and no
// account holds it. The address belongs to that account, so the invitation mailed to it
// is that account's own, as one mailed to an address the account holds is
// (testInvitationByCodeAddressHeld): the code finds the account under the rules of any
// link and makes no second one, a rule that still provisions is refused, and no other
// account is the one invited (testInvitationByCodeNotTheInvited).
func testInvitationToAUsername(ctx context.Context, t *testing.T, h *AuthHarness) {
	rec := newAcceptances()
	config := AuthConfig{Auth: true, Accounts: InviteOnly, ConfirmAddress: true, Accept: rec.hook}
	in := h.New(ctx, t, AuthWithAppTables, config)
	hash, err := securehash.New(securehash.Argon2()).Hash("password")
	if err != nil {
		t.Fatal(err)
	}

	// An account nobody signs in to yet (no password, no identity) takes its first
	// identity from the person who holds its own invitation, though the directory
	// presents them under another name, and holds the invited address confirmed from
	// then on. No second account is made, and the invitation's grant is the account's.
	t.Run("an account nobody signs in to yet takes its first identity and the invited address", func(t *testing.T) {
		const username, invited = "dana@north.example", "Dana@North.example"
		dana := createUser(ctx, t, in.Driver, username)
		identity := noAddress("oid-dana", "dana@corp.example")
		link := insertInvitation(ctx, t, in.Driver, invited, "lakeside", []string{"Teacher"}, tokenHash(1))
		req := withInvitedCode(identity, link)
		if err := signInRequest(ctx, in, req); err != nil || !req.Invitation.Accepted || req.UserID != dana.ID {
			t.Fatalf("the sign-in that carried the code: error = %v, accepted = %v, user = %s, want %s accepted", err, req.Invitation.Accepted, req.UserID, dana.ID)
		}
		assertLinkedTo(ctx, t, in.Driver, identity, dana.ID, "tenant-1")
		assertNoUser(ctx, t, in.Driver, identity.SignInName)
		assertEmail(t, "the account named by the invited address", mustUser(ctx, t, in.Driver, dana.ID), strPtr(invited), true)
		assertAccepted(t, rec, "accepted:"+invited, dana.ID.String()+" "+username+" lakeside Teacher")
	})

	// With a password, the new connection's identity waits for the password.
	t.Run("an account with a password waits for the password", func(t *testing.T) {
		guarded := h.New(ctx, t, AuthWithAppTables, config)
		const address = "pat@north.example"
		pat, err := guarded.Driver.CreateUser(ctx, &dbtype.InsertSessionUser{Username: address, PasswordHash: hash}, nil)
		if err != nil {
			t.Fatalf("CreateUser(%q) error = %v", address, err)
		}
		stranger := noAddress("oid-pat", "pat@corp.example")
		link := insertInvitation(ctx, t, guarded.Driver, address, "", []string{"Admin"}, tokenHash(2))
		req := withInvitedCode(stranger, link)
		assertConfirmationPending(ctx, t, guarded.Driver, signInRequest(ctx, guarded, req), stranger, pat, "tenant-1")
		assertInvitationKept(ctx, t, guarded, rec, link, req.Invitation)
		assertNoUser(ctx, t, guarded.Driver, stranger.SignInName)
	})

	// Without a password, an account that signs in through another connection has
	// nothing to confirm the link with, and the identity is refused.
	t.Run("an account that signs in through another connection is refused the identity", func(t *testing.T) {
		const address = "ruth@north.example"
		ruth := createUser(ctx, t, in.Driver, address)
		mustLink(ctx, t, in.Driver, ruth.ID, google("google-ruth", address))
		identity := noAddress("oid-ruth", "ruth@corp.example")
		link := insertInvitation(ctx, t, in.Driver, address, "", []string{"Admin"}, tokenHash(3))
		req := withInvitedCode(identity, link)
		assertRefused(t, signInRequest(ctx, in, req), sessioninfo.RefusedIdentityRejected, signin.ErrLinkCrossConnection)
		assertInvitationKept(ctx, t, in, rec, link, req.Invitation)
		assertNoLink(ctx, t, in.Driver, identity)
		assertNoUser(ctx, t, in.Driver, identity.SignInName)
	})

	// A registration's own rule that still provisions would make a second account
	// beside the one the address belongs to: it is refused, and nothing is written.
	t.Run("a rule that still provisions a new account is refused", func(t *testing.T) {
		provisions := config
		provisions.Accounts = NoStandardRule
		provisions.Resolve = func(context.Context, HookTx, *sessioninfo.NewSessionRequest) (*signin.Resolution, error) {
			return signin.Provision(&signin.NewUser{Username: "chosen"}, nil, signin.Tenant("lakeside")), nil
		}
		chosen := h.New(ctx, t, AuthWithAppTables, provisions)
		const address = "eve@north.example"
		createUser(ctx, t, chosen.Driver, address)
		identity := noAddress("oid-eve", "eve@corp.example")
		link := insertInvitation(ctx, t, chosen.Driver, address, "", []string{"Admin"}, tokenHash(4))
		req := withInvitedCode(identity, link)
		assertRefused(t, signInRequest(ctx, chosen, req), sessioninfo.RefusedIdentityRejected, signin.ErrEmailHeld)
		assertInvitationKept(ctx, t, chosen, rec, link, req.Invitation)
		assertNoUser(ctx, t, chosen.Driver, "chosen")
		assertNoLink(ctx, t, chosen.Driver, identity)
	})

	// While another account is named by the invited address, no other account is the
	// one invited: not one the identity is linked to that has confirmed no address, and
	// not one the directory's name finds, which with a password is refused before its
	// password is asked for. Each would spend an invitation that is the named account's
	// own, on a code that proves an address it cannot take.
	t.Run("no other account is the one invited", func(t *testing.T) {
		const address = "xan@north.example"
		xan := createUser(ctx, t, in.Driver, address)
		link := insertInvitation(ctx, t, in.Driver, address, "", []string{"Admin"}, tokenHash(5))

		yan := createUser(ctx, t, in.Driver, "yan@corp.example")
		yanIdentity := noAddress("oid-yan", "yan@corp.example")
		mustLink(ctx, t, in.Driver, yan.ID, yanIdentity)
		req := withInvitedCode(yanIdentity, link)
		assertRefused(t, signInRequest(ctx, in, req), sessioninfo.RefusedInvitationAddress, signin.ErrInvitationAddress)
		assertInvitationStands(ctx, t, "carried by a linked account", in, link, req.Invitation)
		assertEmail(t, "the linked account that is not the one invited", mustUser(ctx, t, in.Driver, yan.ID), nil, false)

		bea := createUser(ctx, t, in.Driver, "bea@corp.example")
		beaIdentity := noAddress("oid-bea", "bea@corp.example")
		req = withInvitedCode(beaIdentity, link)
		assertRefused(t, signInRequest(ctx, in, req), sessioninfo.RefusedInvitationAddress, signin.ErrInvitationAddress)
		assertInvitationStands(ctx, t, "carried under the name of an account nobody signs in to", in, link, req.Invitation)
		assertNoLink(ctx, t, in.Driver, beaIdentity)
		assertEmail(t, "the account found under the directory's name", mustUser(ctx, t, in.Driver, bea.ID), nil, false)

		cal, err := in.Driver.CreateUser(ctx, &dbtype.InsertSessionUser{Username: "cal@corp.example", PasswordHash: hash}, nil)
		if err != nil {
			t.Fatalf("CreateUser(%q) error = %v", "cal@corp.example", err)
		}
		calIdentity := noAddress("oid-cal", "cal@corp.example")
		req = withInvitedCode(calIdentity, link)
		assertRefused(t, signInRequest(ctx, in, req), sessioninfo.RefusedInvitationAddress, signin.ErrInvitationAddress)
		assertInvitationStands(ctx, t, "carried under the name of an account with a password", in, link, req.Invitation)
		assertNoLink(ctx, t, in.Driver, calIdentity)
		assertEmail(t, "the account with a password found under the directory's name", mustUser(ctx, t, in.Driver, cal.ID), nil, false)
		assertEmail(t, "the account named by the invited address, which nobody accepted for", mustUser(ctx, t, in.Driver, xan.ID), nil, false)
	})
}

// testVouchedAddressIsAUsername runs a Google sign-in, whose method vouches for its
// address, through a registration's own rule that provisions a new account, where the
// address is an account's username and no account holds it. The address belongs to
// that account, so the rule would make a second account for one person, which could
// never hold the address: the sign-in is refused as it is beside an account that holds
// the address verified, nothing is written, and an invitation mailed to the address
// stands. An account that is named by an address it holds itself, unconfirmed, is
// answered as before, in the words of an address held unconfirmed. A sign-in whose
// method does not vouch for the address is not asked at all: its account is made, and
// the refusal would tell a stranger who asserts an address that an account is named by
// it.
func testVouchedAddressIsAUsername(ctx context.Context, t *testing.T, h *AuthHarness) {
	rec := newAcceptances()
	provisions := AuthConfig{
		Auth: true, Accounts: NoStandardRule, ConfirmAddress: true, Accept: rec.hook,
		Resolve: func(context.Context, HookTx, *sessioninfo.NewSessionRequest) (*signin.Resolution, error) {
			return signin.Provision(&signin.NewUser{Username: "chosen"}, nil, signin.Tenant("lakeside")), nil
		},
	}

	t.Run("a rule that provisions a new account beside the account the address names is refused", func(t *testing.T) {
		in := h.New(ctx, t, AuthWithAppTables, provisions)
		const address, vouched = "dana@north.example", "Dana@North.example"
		dana := createUser(ctx, t, in.Driver, address)
		identity := google("google-dana", vouched)
		req := &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonLogin, Username: vouched, Identity: identity}
		assertRefused(t, signInRequest(ctx, in, req), sessioninfo.RefusedIdentityRejected, signin.ErrEmailHeld)
		assertNoUser(ctx, t, in.Driver, "chosen")
		assertNoLink(ctx, t, in.Driver, identity)
		assertEmail(t, "the account the address names", mustUser(ctx, t, in.Driver, dana.ID), nil, false)
	})

	t.Run("the same sign-in that carries an invitation mailed to the address is refused, and the invitation stands", func(t *testing.T) {
		in := h.New(ctx, t, AuthWithAppTables, provisions)
		const address = "eve@north.example"
		createUser(ctx, t, in.Driver, address)
		identity := google("google-eve", address)
		link := insertInvitation(ctx, t, in.Driver, address, "lakeside", []string{"Teacher"}, tokenHash(1))
		req := &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonLogin, Username: address, Identity: identity, Invitation: invitationOf(link)}
		assertRefused(t, signInRequest(ctx, in, req), sessioninfo.RefusedIdentityRejected, signin.ErrEmailHeld)
		assertInvitationKept(ctx, t, in, rec, link, req.Invitation)
		assertNoUser(ctx, t, in.Driver, "chosen")
		assertNoLink(ctx, t, in.Driver, identity)
	})

	t.Run("an account named by an address it holds itself, unconfirmed, is answered as an address held unconfirmed", func(t *testing.T) {
		in := h.New(ctx, t, AuthWithAppTables, provisions)
		const address = "finn@north.example"
		finn := userHolding(ctx, t, in.Driver, address, address, false)
		identity := google("google-finn", address)
		req := &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonLogin, Username: address, Identity: identity}
		assertRefused(t, signInRequest(ctx, in, req), sessioninfo.RefusedAddressHeldNoPassword, signin.ErrEmailHeldUnconfirmed)
		assertNoUser(ctx, t, in.Driver, "chosen")
		assertNoLink(ctx, t, in.Driver, identity)
		assertEmail(t, "the account named by the address it holds", mustUser(ctx, t, in.Driver, finn.ID), strPtr(address), false)
	})

	t.Run("a sign-in whose method does not vouch for that address is not asked: the rule's account is made, and the address proves nothing", func(t *testing.T) {
		in := h.New(ctx, t, AuthWithAppTables, provisions)
		const address = "gail@north.example"
		gail := createUser(ctx, t, in.Driver, address)
		identity := unverifiedAddress(address)
		req := &sessioninfo.NewSessionRequest{Reason: sessioninfo.ReasonLogin, Username: identity.SignInName, Identity: identity}
		err := signInRequest(ctx, in, req)
		// The rule's account is made, and the sign-in waits for the code that confirms an
		// address of its own, as any first sign-in whose method does not vouch does.
		var wait *signin.PendingSignInError
		if !errors.As(err, &wait) || wait.Reason != sessioninfo.PendingMFA || !wait.UserID.Valid {
			t.Fatalf("sign-in error = %v, want the rule's account made and the sign-in held for the code: an address the method does not vouch for holds nothing against the provisioning", err)
		}
		chosen, err := in.Driver.UserByUserName(ctx, "chosen")
		if err != nil {
			t.Fatalf("UserByUserName(chosen) error = %v, want the account the rule provisions", err)
		}
		if wait.UserID.UUID != chosen.ID {
			t.Errorf("the held sign-in names user %s, want the account the rule made, %s", wait.UserID.UUID, chosen.ID)
		}
		assertLinkedTo(ctx, t, in.Driver, identity, chosen.ID, "lakeside")
		assertEmail(t, "the account the rule made", mustUser(ctx, t, in.Driver, chosen.ID), nil, false)
		assertEmail(t, "the account the address names", mustUser(ctx, t, in.Driver, gail.ID), nil, false)
	})
}

// assertNoAccountNamed fails unless no account holds the username name.
func assertNoAccountNamed(ctx context.Context, t *testing.T, d AuthDriver, name string) {
	t.Helper()

	if user, err := d.UserByUserName(ctx, name); !httpio.HasNotFound(err) {
		t.Errorf("UserByUserName(%s) = %v, %v, want no account", name, user, err)
	}
}

// assertNoAccountHolds fails unless no account holds the address email.
func assertNoAccountHolds(ctx context.Context, t *testing.T, d AuthDriver, email string) {
	t.Helper()

	if user, err := d.UserByEmail(ctx, email); !httpio.HasNotFound(err) {
		t.Errorf("UserByEmail(%s) = %v, %v, want no account", email, user, err)
	}
}
