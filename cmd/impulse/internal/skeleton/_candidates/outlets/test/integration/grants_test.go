package integration

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"testing"
	"time"

	"cloud.google.com/go/spanner"
	"google.golang.org/grpc/codes"

	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/access/accesstest"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/auth/members"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/auth/staff"
)

// TestGrants_everyUnconditionalGrantIsServed proves the release delivers its role files:
// for every auth the harness opens, every role at its scope (a global role in the global scope, a domain role in the north tenant),
// and every unconditional grant with each of its fields, the engine answers granted for a
// login holding the role. The expectation is the file itself; what the test proves is that
// the file embedded in the application's own auth package reaches the engine through
// access.WithDefaultRoles and that the engine serves it. Conditional grants are left out,
// since their answer depends on a row: each is proven by the case that names it through
// accesstest.ProvesGrant.
func TestGrants_everyUnconditionalGrantIsServed(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	s := newServed(ctx, t)

	tests := []struct {
		name   string
		roles  access.RoleFile
		engine *access.Client
	}{
		{name: "staff", roles: staff.Roles(), engine: s.access},
		{name: "members", roles: members.Roles(), engine: s.members},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			accesstest.ServesUnconditionalGrants(ctx, t, tt.engine, tt.roles, north)
		})
	}
}

// TestGrants_theAdministratorChangesTheAccountsNoTenantManages proves the condition the
// role file puts on the Administrator's grants of the methods that change a person's
// account, on the served stack: the application's own administrators manage the accounts
// no tenant manages (managedByTenant = false), which the person's row of the whole
// application's list of accounts says. Each of the fifteen methods pinned below is run.
// nell holds a role in north alone, so north manages her account and the administrator is
// refused every one of them, and her account is as it was: its username, name, address,
// password, disabled flag, sign-in identities, API key and session. Once she holds a role
// in south too, no tenant manages it, and each goes through, in an order that leaves the
// delete last: the account is then gone. nell holds what each method needs: a password,
// an address she confirmed, an API key, a live session, and two sign-in identities under
// a connection no tenant's directory takes, so the unlink of one leaves the other. The
// auth offers no sign-in but the password, so no identity is a way in and the password's
// removal is refused by the method's own rule (409): past the grant, which is what the
// test asks of it.
func TestGrants_theAdministratorChangesTheAccountsNoTenantManages(t *testing.T) {
	t.Parallel()

	// The conditional grants this test proves, pinned to the role file: impulse check
	// reads these calls to find a conditional grant no test names.
	accesstest.ProvesGrant(t, staff.Roles(), "Administrator", "Execute", "DisableStaffUser", "managedByTenant = false")
	accesstest.ProvesGrant(t, staff.Roles(), "Administrator", "Execute", "EnableStaffUser", "managedByTenant = false")
	accesstest.ProvesGrant(t, staff.Roles(), "Administrator", "Execute", "DeleteStaffUser", "managedByTenant = false")
	accesstest.ProvesGrant(t, staff.Roles(), "Administrator", "Execute", "RenameStaffUser", "managedByTenant = false")
	accesstest.ProvesGrant(t, staff.Roles(), "Administrator", "Execute", "SetStaffUserName", "managedByTenant = false")
	accesstest.ProvesGrant(t, staff.Roles(), "Administrator", "Execute", "SetStaffUserEmail", "managedByTenant = false")
	accesstest.ProvesGrant(t, staff.Roles(), "Administrator", "Execute", "RequireStaffPasswordChange", "managedByTenant = false")
	accesstest.ProvesGrant(t, staff.Roles(), "Administrator", "Execute", "EndStaffUserSessions", "managedByTenant = false")
	accesstest.ProvesGrant(t, staff.Roles(), "Administrator", "Execute", "EndStaffSession", "managedByTenant = false")
	accesstest.ProvesGrant(t, staff.Roles(), "Administrator", "Execute", "RevokeStaffUserTokens", "managedByTenant = false")
	accesstest.ProvesGrant(t, staff.Roles(), "Administrator", "Execute", "RevokeStaffSessionToken", "managedByTenant = false")
	accesstest.ProvesGrant(t, staff.Roles(), "Administrator", "Execute", "RevokeStaffUserTrustedDevices", "managedByTenant = false")
	accesstest.ProvesGrant(t, staff.Roles(), "Administrator", "Execute", "UnlinkStaffSessionIdentity", "managedByTenant = false")
	accesstest.ProvesGrant(t, staff.Roles(), "Administrator", "Execute", "RemoveStaffPassword", "managedByTenant = false")
	accesstest.ProvesGrant(t, staff.Roles(), "Administrator", "Execute", "SendStaffUserPasswordResetLink", "managedByTenant = false")

	ctx := t.Context()
	s := newServed(ctx, t)
	admin := s.console.NewBrowser(t)
	admin.SignInWithPassword(ctx, adminUser, adminPassword)
	nell := staffAccount(ctx, t, s, "nell", "Nell of north")
	give := func(tenant string) {
		t.Helper()
		if status, body := admin.Do(ctx, http.MethodPost, consoleAPI+"/assign-staff-role", []byte(`{"userId":"`+nell+`","role":"TenantAdministrator","domain":"`+tenant+`"}`)); status != http.StatusNoContent {
			t.Fatalf("giving nell a role in %s: status %d: %s", tenant, status, body)
		}
	}
	target := []byte(`{"userId":"` + nell + `"}`)

	// What a sign-in and a confirmation would have left on nell's account.
	identities := []string{"e0000000-0000-4000-8000-000000000021", "e0000000-0000-4000-8000-000000000022"}
	mutations := []*spanner.Mutation{spanner.UpdateMap("StaffSessionUsers", map[string]any{"Id": nell, "EmailVerifiedAt": spanner.CommitTimestamp})}
	for i, id := range identities {
		mutations = append(mutations, spanner.InsertMap("StaffSessionIdentities", map[string]any{
			"Id": id, "UserId": nell, "Method": "google", "Connection": "nobody.example", "Subject": fmt.Sprintf("nell-%d", i),
			"CreatedAt": spanner.CommitTimestamp, "LastUsedAt": spanner.CommitTimestamp,
		}))
	}
	// And what the application leaves when nell issues a key.
	key := "e0000000-0000-4000-8000-000000000023"
	hash := sha256.Sum256([]byte(key))
	mutations = append(mutations, spanner.InsertMap("StaffSessionTokens", map[string]any{
		"Id": key, "TokenHash": hash[:], "Kind": "application", "UserId": nell, "Outlet": "default", "Name": "nell's script",
		"CreatedAt": spanner.CommitTimestamp, "ExpiresAt": time.Now().Add(time.Hour),
	}))
	// And what a sign-in leaves: a live session.
	session := "e0000000-0000-4000-8000-000000000024"
	mutations = append(mutations, spanner.InsertMap("StaffSessions", map[string]any{
		"Id": session, "Username": "nell", "UserId": nell, "Expired": false,
		"AuthenticatedAt": spanner.CommitTimestamp, "CreatedAt": spanner.CommitTimestamp, "UpdatedAt": spanner.CommitTimestamp,
	}))
	if _, err := s.db.Apply(ctx, mutations); err != nil {
		t.Fatalf("writing nell's confirmed address, identities, key and session: %v", err)
	}
	// account is what the methods change of nell's account, as the database holds it.
	type account struct {
		username                  string
		name, email, passwordHash spanner.NullString
		disabled, keyRevoked      bool
		sessionEnded              bool
		identities                int
	}
	read := func() (account, bool) {
		t.Helper()
		row, err := s.db.Client.Single().ReadRow(ctx, "StaffSessionUsers", spanner.Key{nell}, []string{"Username", "Name", "Email", "PasswordHash", "Disabled"})
		if spanner.ErrCode(err) == codes.NotFound {
			return account{}, false
		}
		if err != nil {
			t.Fatalf("reading nell's account: %v", err)
		}
		var a account
		if err := row.Columns(&a.username, &a.name, &a.email, &a.passwordHash, &a.disabled); err != nil {
			t.Fatalf("reading nell's account: %v", err)
		}
		for _, id := range identities {
			if _, err := s.db.Client.Single().ReadRow(ctx, "StaffSessionIdentities", spanner.Key{id}, []string{"UserId"}); err == nil {
				a.identities++
			}
		}
		row, err = s.db.Client.Single().ReadRow(ctx, "StaffSessionTokens", spanner.Key{key}, []string{"RevokedAt"})
		if err != nil {
			t.Fatalf("reading nell's key: %v", err)
		}
		var revoked spanner.NullTime
		if err := row.Columns(&revoked); err != nil {
			t.Fatalf("reading nell's key: %v", err)
		}
		a.keyRevoked = revoked.Valid
		row, err = s.db.Client.Single().ReadRow(ctx, "StaffSessions", spanner.Key{session}, []string{"Expired"})
		if err != nil {
			t.Fatalf("reading nell's session: %v", err)
		}
		if err := row.Columns(&a.sessionEnded); err != nil {
			t.Fatalf("reading nell's session: %v", err)
		}

		return a, true
	}
	// The fifteen methods, each with its body and the status it answers when it goes
	// through: the two that mail answer whether the message went.
	acts := []struct {
		method, body string
		status       int
	}{
		{"rename-staff-user", `{"userId":"` + nell + `","username":"nell-renamed"}`, http.StatusNoContent},
		{"set-staff-user-name", `{"userId":"` + nell + `","name":"Somebody Else"}`, http.StatusNoContent},
		{"set-staff-user-email", `{"userId":"` + nell + `","email":"nell-new@example.com"}`, http.StatusOK},
		{"require-staff-password-change", string(target), http.StatusNoContent},
		// One session ends before every session does.
		{"end-staff-session", `{"sessionId":"` + session + `"}`, http.StatusNoContent},
		{"end-staff-user-sessions", string(target), http.StatusNoContent},
		{"revoke-staff-user-trusted-devices", string(target), http.StatusNoContent},
		// One key goes before every key does, which would leave it nothing to revoke.
		{"revoke-staff-session-token", `{"tokenId":"` + key + `"}`, http.StatusNoContent},
		{"revoke-staff-user-tokens", string(target), http.StatusNoContent},
		{"send-staff-user-password-reset-link", string(target), http.StatusOK},
		{"unlink-staff-session-identity", `{"identityId":"` + identities[0] + `"}`, http.StatusNoContent},
		// Past the grant, the method's own rule keeps the password: this auth offers no
		// other way in.
		{"remove-staff-password", string(target), http.StatusConflict},
		{"disable-staff-user", string(target), http.StatusNoContent},
		{"enable-staff-user", string(target), http.StatusNoContent},
		{"delete-staff-user", string(target), http.StatusNoContent},
	}

	give(north)
	before, _ := read()
	for _, a := range acts {
		if status, body := admin.Do(ctx, http.MethodPost, consoleAPI+"/"+a.method, []byte(a.body)); status != http.StatusForbidden {
			t.Errorf("the administrator's %s of nell, whom north manages: status %d, want 403: %s", a.method, status, body)
		}
	}
	if after, found := read(); !found || after != before {
		t.Errorf("nell's account after the refused calls = %+v (found %v), want %+v", after, found, before)
	}
	give(south)
	for _, a := range acts {
		if status, body := admin.Do(ctx, http.MethodPost, consoleAPI+"/"+a.method, []byte(a.body)); status != a.status {
			t.Errorf("the administrator's %s of nell, whom no tenant manages: status %d, want %d: %s", a.method, status, a.status, body)
		}
	}
	if _, found := read(); found {
		t.Error("nell's account is still there after the administrator deleted it")
	}
}
