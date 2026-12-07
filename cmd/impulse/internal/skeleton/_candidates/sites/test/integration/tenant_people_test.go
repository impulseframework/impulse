package integration

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/spanner"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/access/accesstest"
	"github.com/impulseframework/impulse/accesstypes/condition"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/sites/pkg/auth/staff"
	"github.com/impulseframework/impulse/session"
	"github.com/impulseframework/impulse/session/sessiontest"
)

// TestTenantPeople_aTenantAdministratorActsOnTheTenantsOwnPeopleAlone proves the
// conditions the role file puts on a tenant administrator's grants over the tenant's
// people, on the served stack: the console site serves the staff's management.
//
// An account is one row for the whole application: a person who holds a role in two
// tenants is one account, and so is a person who holds a role of the whole application
// beside a tenant's. One party manages it: the tenant whose directory the person signs
// in through, otherwise the one tenant the person holds roles in, otherwise the
// application's own administrators. The methods a tenant acts on an account through (a
// new name, a new address, a delete) change that one account, so the role file grants
// them to a tenant's administrator for the people whose account the tenant manages and
// nobody else (managedHere = true). Without the condition north's administrator could
// rename, disable or delete an account that also manages the application. The same
// reasoning keeps the rest of the account to those people (managedHere = true): beyond
// the name, the address and whether the account is disabled, its dates, their API keys,
// the identities they sign in with and how they sign in. A password reset link goes to everyone but a
// person another tenant's directory manages (managedHere = true OR
// managedByAnotherDirectory = false). A role held in every tenant is the application's
// administrator's to take (everyDomain = false), and an invitation is withdrawn while it
// stands and not after (pending = true).
//
// Before anybody is given a role, the application's administrator is listed the roles
// to give in a tenant, in every tenant and for the whole application, as the dialog
// that gives a role asks for them.
//
// The people: nora holds a role in north alone; sam in north and in south; gail in
// north and, for the whole application, FeatureAdministrator. Nobody here signs in
// through a tenant's directory, so north manages nora's account and nobody else's. The
// member is north's administrator and nothing else, so every answer here is the role
// file's.
func TestTenantPeople_aTenantAdministratorActsOnTheTenantsOwnPeopleAlone(t *testing.T) {
	t.Parallel()

	// The conditional grants this test proves, pinned to the role file: impulse check
	// reads these calls to find a conditional grant no test names.
	accesstest.ProvesGrant(t, staff.Roles(), "TenantAdministrator", "List", "StaffTenantUsers", "managedHere = true")
	accesstest.ProvesGrant(t, staff.Roles(), "TenantAdministrator", "Read", "StaffTenantUsers", "managedHere = true")
	accesstest.ProvesGrant(t, staff.Roles(), "TenantAdministrator", "List", "StaffTenantIdentities", "managedHere = true")
	accesstest.ProvesGrant(t, staff.Roles(), "TenantAdministrator", "Read", "StaffTenantIdentities", "managedHere = true")
	accesstest.ProvesGrant(t, staff.Roles(), "TenantAdministrator", "List", "StaffTenantTokens", "managedHere = true")
	accesstest.ProvesGrant(t, staff.Roles(), "TenantAdministrator", "Read", "StaffTenantTokens", "managedHere = true")
	accesstest.ProvesGrant(t, staff.Roles(), "TenantAdministrator", "Execute", "RevokeStaffTenantSessionToken", "managedHere = true")
	accesstest.ProvesGrant(t, staff.Roles(), "TenantAdministrator", "List", "StaffTenantSessions", "managedHere = true")
	accesstest.ProvesGrant(t, staff.Roles(), "TenantAdministrator", "Read", "StaffTenantSessions", "managedHere = true")
	accesstest.ProvesGrant(t, staff.Roles(), "TenantAdministrator", "Execute", "EndStaffTenantSession", "managedHere = true")
	accesstest.ProvesGrant(t, staff.Roles(), "TenantAdministrator", "Execute", "DisableStaffTenantUser", "managedHere = true")
	accesstest.ProvesGrant(t, staff.Roles(), "TenantAdministrator", "Execute", "EnableStaffTenantUser", "managedHere = true")
	accesstest.ProvesGrant(t, staff.Roles(), "TenantAdministrator", "Execute", "DeleteStaffTenantUser", "managedHere = true")
	accesstest.ProvesGrant(t, staff.Roles(), "TenantAdministrator", "Execute", "RenameStaffTenantUser", "managedHere = true")
	accesstest.ProvesGrant(t, staff.Roles(), "TenantAdministrator", "Execute", "SetStaffTenantUserName", "managedHere = true")
	accesstest.ProvesGrant(t, staff.Roles(), "TenantAdministrator", "Execute", "SetStaffTenantUserEmail", "managedHere = true")
	accesstest.ProvesGrant(t, staff.Roles(), "TenantAdministrator", "Execute", "RequireStaffTenantPasswordChange", "managedHere = true")
	accesstest.ProvesGrant(t, staff.Roles(), "TenantAdministrator", "Execute", "RevokeStaffTenantUserTrustedDevices", "managedHere = true")
	accesstest.ProvesGrant(t, staff.Roles(), "TenantAdministrator", "Execute", "EndStaffTenantUserSessions", "managedHere = true")
	accesstest.ProvesGrant(t, staff.Roles(), "TenantAdministrator", "Execute", "RevokeStaffTenantUserTokens", "managedHere = true")
	accesstest.ProvesGrant(t, staff.Roles(), "TenantAdministrator", "Execute", "UnlinkStaffTenantSessionIdentity", "managedHere = true")
	accesstest.ProvesGrant(t, staff.Roles(), "TenantAdministrator", "Execute", "RemoveStaffTenantPassword", "managedHere = true")
	accesstest.ProvesGrant(t, staff.Roles(), "TenantAdministrator", "List", "StaffTenantSignInWays", "managedHere = true")
	accesstest.ProvesGrant(t, staff.Roles(), "TenantAdministrator", "Execute", "SendStaffTenantUserPasswordResetLink", "managedHere = true OR managedByAnotherDirectory = false")
	accesstest.ProvesGrant(t, staff.Roles(), "TenantAdministrator", "Execute", "RemoveStaffTenantRole", "everyDomain = false")
	accesstest.ProvesGrant(t, staff.Roles(), "TenantAdministrator", "Execute", "WithdrawStaffTenantInvitation", "pending = true")

	ctx := t.Context()
	s := newServed(ctx, t)
	admin := signedIn(ctx, t, s.consoleOutlet, adminUser)
	member := signedIn(ctx, t, s.consoleOutlet, memberUser)

	// The whole application's dialog that gives a role asks where the role is to be held
	// first, then lists the roles that exist there that the administrator could give with
	// its method. The list is asked as the dialog asks it, by the method and the place.
	// The role file grants the administrator the two fields that say where (domain,
	// everyDomain); without them the list is refused and the dialog offers no role.
	for _, place := range []struct {
		where, saidAs, offered, notOffered string
	}{
		{where: "domain:eq:" + north, saidAs: "in " + north, offered: "TenantAdministrator", notOffered: "FeatureAdministrator"},
		{where: "everyDomain:eq:true", saidAs: "in every tenant", offered: "TenantAdministrator", notOffered: "FeatureAdministrator"},
		{where: "everyDomain:eq:false", saidAs: "for the whole application", offered: "FeatureAdministrator", notOffered: "TenantAdministrator"},
	} {
		if roles := rolesToGive(ctx, t, admin, place.where); !slices.Contains(roles, place.offered) || slices.Contains(roles, place.notOffered) {
			t.Fatalf("the roles the administrator is offered to give %s = %v, want %s among them and not %s", place.saidAs, roles, place.offered, place.notOffered)
		}
	}

	// The three have accounts already (staffAccount), and the application's
	// administrator gives each a role in north; then sam a role in south and gail one of
	// the whole application. A tenant's own method gives a role to a person the tenant
	// already holds, so every one of these goes through the whole application's method,
	// which names the tenant, and the person by the id of their account as every method
	// does.
	ids := map[string]string{}
	for _, name := range []string{"nora", "sam", "gail"} {
		ids[name] = staffAccount(ctx, t, s, name, "  "+name+" of north ")
		if status, body := admin.Do(ctx, http.MethodPost, "/api/assign-staff-role", []byte(`{"userId":"`+ids[name]+`","role":"TenantAdministrator","domain":"`+north+`"}`)); status != http.StatusNoContent {
			t.Fatalf("giving %s a role in %s: status %d: %s", name, north, status, body)
		}
	}
	if status, body := admin.Do(ctx, http.MethodPost, "/api/assign-staff-role", []byte(`{"userId":"`+ids["sam"]+`","role":"TenantAdministrator","domain":"`+south+`"}`)); status != http.StatusNoContent {
		t.Fatalf("giving sam a role in %s: status %d: %s", south, status, body)
	}
	if status, body := admin.Do(ctx, http.MethodPost, "/api/assign-staff-role", []byte(`{"userId":"`+ids["gail"]+`","role":"FeatureAdministrator"}`)); status != http.StatusNoContent {
		t.Fatalf("giving gail a role of the whole application: status %d: %s", status, body)
	}
	// A role is held by an account: an id no user holds is given nothing.
	nobody, err := impulse.NewUUID()
	if err != nil {
		t.Fatalf("impulse.NewUUID() error = %v", err)
	}
	if status, body := admin.Do(ctx, http.MethodPost, "/api/assign-staff-role", []byte(`{"userId":"`+nobody.String()+`","role":"FeatureAdministrator"}`)); status != http.StatusNotFound {
		t.Errorf("giving a role to an id no user holds: status %d, want 404: %s", status, body)
	}
	// sam is one of south's people now, as its administrator reads them; and south is
	// no tenant north's administrator reaches: holding nothing there, they are answered
	// as if it did not exist.
	if row := tenantRow(ctx, t, admin, south, "staff-tenant-users", ids["sam"]); row["username"] != "sam" {
		t.Fatalf("sam among south's people = %v, want the account north created", row)
	}
	if status, body := tenantPost(ctx, t, member, south, "disable-staff-tenant-user", map[string]any{"userId": ids["sam"]}); status != http.StatusNotFound {
		t.Fatalf("north's administrator calling a method of south's: status %d, want 404: %s", status, body)
	}
	// One identity link each, written as a directory sign-in writes one, one API key each,
	// written as the application issues one, and one live session each, written as a
	// sign-in writes one.
	links, keys, sessions := map[string]string{}, map[string]string{}, map[string]string{}
	linkRows := make([]*spanner.Mutation, 0, 3*len(ids))
	for name, userID := range ids {
		id, err := impulse.NewUUID()
		if err != nil {
			t.Fatalf("impulse.NewUUID() error = %v", err)
		}
		links[name] = id.String()
		linkRows = append(linkRows, spanner.InsertMap("StaffSessionIdentities", map[string]any{
			"Id": id.String(), "UserId": userID, "Method": "google", "Connection": "example.com", "Subject": "subject-of-" + name,
			"EmailAtLink": name + "@example.com", "CreatedAt": spanner.CommitTimestamp, "LastUsedAt": spanner.CommitTimestamp,
		}))
		key, err := impulse.NewUUID()
		if err != nil {
			t.Fatalf("impulse.NewUUID() error = %v", err)
		}
		keys[name] = key.String()
		hash := sha256.Sum256([]byte(key.String()))
		linkRows = append(linkRows, spanner.InsertMap("StaffSessionTokens", map[string]any{
			"Id": key.String(), "TokenHash": hash[:], "Kind": "application", "UserId": userID, "Outlet": "default", "Name": name + "'s script",
			"CreatedAt": spanner.CommitTimestamp, "ExpiresAt": time.Now().Add(time.Hour),
		}))
		sessionID, err := impulse.NewUUID()
		if err != nil {
			t.Fatalf("impulse.NewUUID() error = %v", err)
		}
		sessions[name] = sessionID.String()
		linkRows = append(linkRows, spanner.InsertMap("StaffSessions", map[string]any{
			"Id": sessionID.String(), "Username": name, "UserId": userID, "Expired": false,
			"AuthenticatedAt": spanner.CommitTimestamp, "CreatedAt": spanner.CommitTimestamp, "UpdatedAt": spanner.CommitTimestamp,
		}))
	}
	if _, err := s.db.Apply(ctx, linkRows); err != nil {
		t.Fatalf("writing the identity links, the keys and the sessions: %v", err)
	}

	// The rest of a person's account is answered where north manages it: for nora alone.
	// The address is answered for everyone in the list, as the name is. gail holds a role
	// of the whole application, so the application's administrators manage her account,
	// and its rest is not north's to read, as sam's is not. The identities a person signs
	// in with are read under the same condition: north lists nora's, and no identity of
	// the others, whose links it does not find. So are the person's API keys: north lists
	// nora's key, and no key of the others; and the person's sessions: north lists nora's
	// live session, and no session of the others.
	northsKeys := tenantRows(ctx, t, member, north, "staff-tenant-tokens")
	northsSessions := tenantRows(ctx, t, member, north, "staff-tenant-sessions")
	for name, managed := range map[string]bool{"nora": true, "gail": false, "sam": false} {
		if _, listed := northsKeys[keys[name]]; listed != managed {
			t.Errorf("%s: north lists the person's API key = %v, want %v", name, listed, managed)
		}
		if _, listed := northsSessions[sessions[name]]; listed != managed {
			t.Errorf("%s: north lists the person's live session = %v, want %v", name, listed, managed)
		}
		people := tenantRows(ctx, t, member, north, "staff-tenant-users")
		for where, row := range map[string]map[string]any{
			"list": people[ids[name]],
			"read": tenantRow(ctx, t, member, north, "staff-tenant-users", ids[name]),
		} {
			if row["username"] != name {
				t.Errorf("%s: the %s of north's people answers %v, want the person with the fields the grant carries with no condition", name, where, row)
			}
			// The name the account was created with, without the space around it: shown
			// for every person of the tenant, as the username is.
			if row["name"] != name+" of north" {
				t.Errorf("%s: the name in the %s = %v, want %q", name, where, row["name"], name+" of north")
			}
			if _, got := row["email"]; !got {
				t.Errorf("%s: the address in the %s is not answered, and it is for everyone in the list: %v", name, where, row)
			}
			if _, got := row["createdAt"]; got != managed {
				t.Errorf("%s: the date the account was created, in the %s, is answered = %v, want %v: %v", name, where, got, managed, row)
			}
		}
		identities := tenantRows(ctx, t, member, north, "staff-tenant-identities")
		if !managed {
			if row, listed := identities[links[name]]; listed {
				t.Errorf("%s: north lists the identity of a person whose account it does not manage: %v", name, row)
			}
			if status, body := member.Do(ctx, http.MethodGet, "/api/tenants/"+north+"/staff-tenant-identities/"+links[name], nil); status != http.StatusNotFound {
				t.Errorf("%s: north's read of the identity: status %d, want 404: %s", name, status, body)
			}

			continue
		}
		for where, row := range map[string]map[string]any{
			"list": identities[links[name]],
			"read": tenantRow(ctx, t, member, north, "staff-tenant-identities", links[name]),
		} {
			if row["method"] != "google" || row["subject"] != "subject-of-"+name {
				t.Errorf("%s: the %s of north's identities answers %v, want the link with its method and the directory's subject", name, where, row)
			}
		}
	}

	// How a person signs in is read under the same condition as the rest of the account:
	// north lists nora's password, and nothing of a person whose account it does not
	// manage. A page that offers the removal of a password by these rows offers none for
	// them. The staff here sign in with a password alone, so the link written above is of
	// a sign-in the login page does not offer: it is no way in, and no row for anyone.
	for name, managed := range map[string]bool{"nora": true, "gail": false, "sam": false} {
		ways := tenantWays(ctx, t, member, north, ids[name])
		if !managed {
			if len(ways) != 0 {
				t.Errorf("%s: north reads how a person whose account it does not manage signs in: %v", name, ways)
			}

			continue
		}
		if _, got := ways["password"]; !got {
			t.Errorf("%s: the ways north reads leave out the password: %v", name, ways)
		}
		if ways[links[name]] != nil {
			t.Errorf("%s: an identity that signs nobody in is among the ways north reads: %v", name, ways)
		}
	}

	// A password reset link goes to a person whose account the tenant does not manage
	// too, unless another tenant's directory manages it: north and south each send one
	// to sam, whom both hold, once the address is one sam confirmed.
	if _, err := s.db.Apply(ctx, []*spanner.Mutation{spanner.UpdateMap("StaffSessionUsers", map[string]any{"Id": ids["sam"], "EmailVerifiedAt": spanner.CommitTimestamp})}); err != nil {
		t.Fatalf("confirming sam's address: %v", err)
	}
	for _, by := range []struct {
		who    string
		b      *sessiontest.Browser
		tenant string
	}{{"north's administrator", member, north}, {"the administrator of every tenant, in south", admin, south}} {
		if status, body := tenantPost(ctx, t, by.b, by.tenant, "send-staff-tenant-user-password-reset-link", map[string]any{"userId": ids["sam"]}); status != http.StatusOK {
			t.Errorf("%s sending sam a reset link: status %d, want 200: %s", by.who, status, body)
		}
	}

	// The methods that act on an account, each with the body it takes.
	user := func(name string) map[string]any {
		return map[string]any{"userId": ids[name]}
	}
	accountMethods := []struct {
		method string
		body   func(name string) map[string]any
	}{
		{"set-staff-tenant-user-name", func(name string) map[string]any {
			return map[string]any{"userId": ids[name], "name": name + " renamed"}
		}},
		{"set-staff-tenant-user-email", func(name string) map[string]any {
			return map[string]any{"userId": ids[name], "email": name + ".new@example.com"}
		}},
		{"rename-staff-tenant-user", func(name string) map[string]any {
			return map[string]any{"userId": ids[name], "username": name + "-renamed"}
		}},
		// A person keeps one way in: a password is removed while an identity that can sign
		// them in is linked, and an identity unlinked while a password is held. The staff
		// here sign in with a password alone, so the link written above is of a sign-in the
		// login page does not offer and signs nobody in: the removal is refused, and the
		// password stays, which is what lets the link go further down.
		{"remove-staff-tenant-password", user},
		{"require-staff-tenant-password-change", user},
		// One session ends before every session does.
		{"end-staff-tenant-session", func(name string) map[string]any {
			return map[string]any{"sessionId": sessions[name]}
		}},
		{"end-staff-tenant-user-sessions", user},
		{"revoke-staff-tenant-user-trusted-devices", user},
		// One key goes before every key does, which would leave it nothing to revoke.
		{"revoke-staff-tenant-session-token", func(name string) map[string]any {
			return map[string]any{"tokenId": keys[name]}
		}},
		{"revoke-staff-tenant-user-tokens", user},
		{"disable-staff-tenant-user", user},
		{"enable-staff-tenant-user", user},
		{"unlink-staff-tenant-session-identity", func(name string) map[string]any {
			return map[string]any{"identityId": links[name]}
		}},
		{"delete-staff-tenant-user", user},
	}

	// An account north does not manage is not north's to change: every method is refused
	// for sam and for gail.
	for _, m := range accountMethods {
		for _, name := range []string{"sam", "gail"} {
			if status, body := tenantPost(ctx, t, member, north, m.method, m.body(name)); status != http.StatusForbidden {
				t.Errorf("%s on %s: status %d, want 403: %s", m.method, name, status, body)
			}
		}
	}
	// Nothing a refused call asked for was done: both are listed as they were, by the
	// name they were created with, and their links, their keys and their sessions stand.
	people := tenantRows(ctx, t, member, north, "staff-tenant-users")
	for _, name := range []string{"sam", "gail"} {
		if row := people[ids[name]]; row["username"] != name || row["name"] != name+" of north" || row["disabled"] != false {
			t.Errorf("%s after the refused calls = %v, want the account as it was", name, row)
		}
		if _, err := s.db.Single().ReadRow(ctx, "StaffSessionIdentities", spanner.Key{links[name]}, []string{"Id"}); err != nil {
			t.Errorf("%s's identity link after the refused calls: %v, want it kept", name, err)
		}
		var revoked spanner.NullTime
		if row, err := s.db.Single().ReadRow(ctx, "StaffSessionTokens", spanner.Key{keys[name]}, []string{"RevokedAt"}); err != nil || row.Columns(&revoked) != nil || revoked.Valid {
			t.Errorf("%s's key after the refused calls: revoked at %v (%v), want it live", name, revoked, err)
		}
		var ended bool
		if row, err := s.db.Single().ReadRow(ctx, "StaffSessions", spanner.Key{sessions[name]}, []string{"Expired"}); err != nil || row.Columns(&ended) != nil || ended {
			t.Errorf("%s's session after the refused calls: ended = %v (%v), want it live", name, ended, err)
		}
	}

	// An account north manages is north's to change: every method goes through for nora,
	// in the order above, but the removal of her password, which is her one way in.
	for _, m := range accountMethods {
		want := http.StatusNoContent
		switch m.method {
		case "remove-staff-tenant-password":
			want = http.StatusConflict
		case "set-staff-tenant-user-email":
			// The method that asks for a new address answers how its mailing went.
			want = http.StatusOK
		}
		status, body := tenantPost(ctx, t, member, north, m.method, m.body("nora"))
		if status != want {
			t.Fatalf("%s on nora: status %d, want %d: %s", m.method, status, want, body)
		}
		if want == http.StatusConflict && !strings.Contains(string(body), "None of the sign-in identities linked to the account can sign in any more, so the password is its only way to sign in. Link a directory sign-in the login page offers first.") {
			t.Errorf("%s on nora = %s, want it to say her identity signs nobody in", m.method, body)
		}
	}
	// The last of the methods deleted the account.
	if row, listed := tenantRows(ctx, t, member, north, "staff-tenant-users")[ids["nora"]]; listed {
		t.Errorf("nora is still one of north's people after the delete: %v", row)
	}

	// A role held in every tenant is not one tenant's to take. The application's
	// administrator holds TenantAdministrator in every tenant: one membership, which
	// north's list of the roles held shows, under the id of the administrator's account
	// beside the name, and north does not own.
	adminID := ""
	for _, row := range tenantRows(ctx, t, member, north, "staff-tenant-user-roles") {
		if row["username"] == adminUser {
			adminID, _ = row["userId"].(string)
		}
	}
	if adminID != s.adminID {
		t.Errorf("the administrator in north's list of the roles held is the account %q, want %q: the membership is held by the account's id", adminID, s.adminID)
	}
	if status, body := tenantPost(ctx, t, member, north, "remove-staff-tenant-role", map[string]any{"userId": adminID, "role": "TenantAdministrator"}); status != http.StatusForbidden {
		t.Errorf("north taking a role held in every tenant: status %d, want 403: %s", status, body)
	}
	if roles := rolesHeldIn(ctx, t, member, north, "staff-tenant-user-roles", adminUser); len(roles) != 1 {
		t.Errorf("the administrator's roles in north after the refusal = %v, want the one held in every tenant", roles)
	}
	// A role held in north itself is north's to take, whatever else the person holds:
	// sam keeps the account and the role in south.
	if status, body := tenantPost(ctx, t, member, north, "remove-staff-tenant-role", map[string]any{"userId": ids["sam"], "role": "TenantAdministrator"}); status != http.StatusNoContent {
		t.Fatalf("north taking the role sam holds in north: status %d, want 204: %s", status, body)
	}
	if roles := rolesHeldIn(ctx, t, member, north, "staff-tenant-user-roles", "sam"); len(roles) != 0 {
		t.Errorf("sam's roles in north after the role was taken = %v, want none", roles)
	}
	if roles := rolesHeldIn(ctx, t, admin, south, "staff-tenant-user-roles", "sam"); len(roles) != 1 {
		t.Errorf("sam's roles in south = %v, want the one given there", roles)
	}

	// An invitation is withdrawn while it stands.
	status, body := tenantPost(ctx, t, member, north, "invite-staff-tenant-user", map[string]any{"email": "regret@example.com", "roles": []string{"TenantAdministrator"}})
	if status != http.StatusOK {
		t.Fatalf("inviting into north: status %d: %s", status, body)
	}
	var invited struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &invited); err != nil || invited.ID == "" {
		t.Fatalf("the invitation answered %s (%v), want its id", body, err)
	}
	withdraw := map[string]any{"invitationId": invited.ID}
	if status, body := tenantPost(ctx, t, member, north, "withdraw-staff-tenant-invitation", withdraw); status != http.StatusNoContent {
		t.Fatalf("withdrawing the invitation: status %d, want 204: %s", status, body)
	}
	// Withdrawn, it stands no more, and the grant no longer reaches it.
	if status, body := tenantPost(ctx, t, member, north, "withdraw-staff-tenant-invitation", withdraw); status != http.StatusForbidden {
		t.Errorf("withdrawing it a second time: status %d, want 403: %s", status, body)
	}

	// The management is the console's: the portal site signs the same people in and
	// serves none of it.
	onPortal := signedIn(ctx, t, s.portalOutlet, adminUser)
	if status, body := onPortal.Do(ctx, http.MethodGet, "/api/staff-session-users", nil); status != http.StatusNotFound {
		t.Errorf("the portal answering the list of the staff's accounts: status %d, want 404: %s", status, body)
	}
}

// TestTenantPeople_aResetLinkGoesToEveryoneButAPersonAnotherTenantsDirectoryManages
// proves each half of the condition on a tenant administrator's grant to send a
// password reset link (managedHere = true OR managedByAnotherDirectory = false), on the
// condition itself.
//
// The served test above sends one to a person the tenant does not manage, whom two
// tenants hold. Nobody there signs in through a tenant's directory, so no request shows
// the half that refuses: a person another tenant's directory manages. So the grant is
// read from the role file and judged the way the method judges the person's row, over
// the rows of the three kinds of person.
func TestTenantPeople_aResetLinkGoesToEveryoneButAPersonAnotherTenantsDirectoryManages(t *testing.T) {
	t.Parallel()

	sent := resetLinkCondition(t)
	for row, tt := range map[string]struct{ managedHere, managedByAnotherDirectory, want bool }{
		"a person whose account the tenant manages":               {true, false, true},
		"a person nobody's directory manages, held elsewhere too": {false, false, true},
		"a person another tenant's directory manages":             {false, true, false},
	} {
		truth, err := condition.Evaluate(sent, &condition.Image{Pre: map[string]any{"managedHere": tt.managedHere, "managedByAnotherDirectory": tt.managedByAnotherDirectory}})
		if err != nil {
			t.Fatalf("judging %s: %v", row, err)
		}
		if truth.Permits() != tt.want {
			t.Errorf("the tenant's administrator sends a reset link to %s = %v, want %v", row, truth.Permits(), tt.want)
		}
	}
}

// resetLinkCondition reads, from the role file, the condition on the tenant
// administrator's grant to send a password reset link, parsed as the engine parses it.
func resetLinkCondition(t *testing.T) condition.Expr {
	t.Helper()

	parsed, err := staff.Roles().Parse()
	if err != nil {
		t.Fatalf("parsing the role file: %v", err)
	}
	for _, r := range slices.Concat(parsed.Roles.Global, parsed.Roles.Domain) {
		if r.Name != "TenantAdministrator" {
			continue
		}
		for _, g := range r.Permissions["Execute"] {
			if g.Resource != "SendStaffTenantUserPasswordResetLink" {
				continue
			}
			expr, err := condition.Parse(g.Condition)
			if err != nil {
				t.Fatalf("parsing the condition %q: %v", g.Condition, err)
			}

			return expr
		}
	}
	t.Fatal("the role file grants the tenant's administrator no reset link to send")

	return nil
}

// tenantPost calls a method of the tenant's as the browser b, on the site the browser is
// signed in to, with the body as JSON.
func tenantPost(ctx context.Context, t *testing.T, b *sessiontest.Browser, tenant, method string, body map[string]any) (status int, respBody []byte) {
	t.Helper()

	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}

	return b.Do(ctx, http.MethodPost, "/api/tenants/"+tenant+"/"+method, encoded)
}

// tenantWays reads how one of the tenant's people signs in, as the browser b, on the site the browser is signed in to, and
// answers the rows the browser's roles let it see by the way each names: "password",
// or an identity's id.
func tenantWays(ctx context.Context, t *testing.T, b *sessiontest.Browser, tenant, userID string) map[string]map[string]any {
	t.Helper()

	status, body := b.Do(ctx, http.MethodGet, "/api"+"/tenants/"+tenant+"/staff-tenant-sign-in-ways?filter=userId:eq:"+userID, nil)
	if status != http.StatusOK {
		t.Fatalf("GET how %s signs in, in %s: status %d: %s", userID, tenant, status, body)
	}
	var rows []map[string]any
	if err := json.Unmarshal(body, &rows); err != nil {
		t.Fatalf("how %s signs in is not a list: %v: %s", userID, err, body)
	}
	byWay := make(map[string]map[string]any, len(rows))
	for _, row := range rows {
		way, _ := row["way"].(string)
		byWay[way] = row
	}

	return byWay
}

// tenantRows reads one of the tenant's lists as the browser b, on the site the browser
// is signed in to, and answers its rows by id, each with the fields the browser's roles
// let it see. The rows of a list of the roles held have no id of their own and are
// answered under their position.
func tenantRows(ctx context.Context, t *testing.T, b *sessiontest.Browser, tenant, list string) map[string]map[string]any {
	t.Helper()

	status, body := b.Do(ctx, http.MethodGet, "/api/tenants/"+tenant+"/"+list+"?limit=200", nil)
	if status != http.StatusOK {
		t.Fatalf("GET %s's %s: status %d: %s", tenant, list, status, body)
	}
	var rows []map[string]any
	if err := json.Unmarshal(body, &rows); err != nil {
		t.Fatalf("%s's %s are not a list: %v: %s", tenant, list, err, body)
	}
	byID := make(map[string]map[string]any, len(rows))
	for i, row := range rows {
		id, ok := row["id"].(string)
		if !ok {
			id = strconv.Itoa(i)
		}
		byID[id] = row
	}

	return byID
}

// tenantRow reads one row of one of the tenant's lists by its id, as the browser b.
func tenantRow(ctx context.Context, t *testing.T, b *sessiontest.Browser, tenant, list, id string) map[string]any {
	t.Helper()

	status, body := b.Do(ctx, http.MethodGet, "/api/tenants/"+tenant+"/"+list+"/"+id, nil)
	if status != http.StatusOK {
		t.Fatalf("GET %s's %s/%s: status %d: %s", tenant, list, id, status, body)
	}
	var row map[string]any
	if err := json.Unmarshal(body, &row); err != nil {
		t.Fatalf("%s's %s/%s is not a row: %v: %s", tenant, list, id, err, body)
	}

	return row
}

// rolesHeldIn are the roles the person holds in the tenant, read from the tenant's list
// of the roles held (list) as the browser b, sorted; nil when the person holds none there.
func rolesHeldIn(ctx context.Context, t *testing.T, b *sessiontest.Browser, tenant, list, username string) []string {
	t.Helper()

	var roles []string
	for _, row := range tenantRows(ctx, t, b, tenant, list) {
		if row["username"] == username {
			role, _ := row["role"].(string)
			roles = append(roles, role)
		}
	}
	slices.Sort(roles)

	return roles
}

// staffAccount creates an account through the session library's API, as the bootstrap
// creates the development ones, and answers its id: with a password, the name, which is
// kept without the space around it, and an address nobody has confirmed. Nobody creates
// an account for someone else through the application, where a person comes in by an
// invitation, so a test that needs a person who is there already makes one here and
// gives them their roles through the methods.
func staffAccount(ctx context.Context, t *testing.T, s *served, username, name string) string {
	t.Helper()

	password, email := "first-day-pass", username+"@example.com"
	id, err := s.auth.Session().API().CreateSessionUser(ctx, &session.CreateUserRequest{Username: username, Password: &password, Name: &name, Email: &email})
	if err != nil {
		t.Fatalf("CreateSessionUser(%s) error = %v", username, err)
	}

	return id.String()
}

// rolesToGive lists the roles the browser b is offered to give a person with the whole
// application's method that gives one, where the filter says the role is to be held: the
// list the method's dialog picks the role from, asked as the dialog asks it.
func rolesToGive(ctx context.Context, t *testing.T, b *sessiontest.Browser, where string) []string {
	t.Helper()

	status, body := b.Do(ctx, http.MethodGet, "/api/staff-givable-roles?limit=all&filter=method:eq:AssignStaffRole,"+where, nil)
	if status != http.StatusOK {
		t.Fatalf("listing the roles to give (%s): status %d: %s", where, status, body)
	}
	var rows []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		t.Fatalf("the roles to give are not a list: %v: %s", err, body)
	}
	roles := make([]string, 0, len(rows))
	for _, row := range rows {
		roles = append(roles, row.Name)
	}

	return roles
}
