package integration

// managed_member_test: the members' accounts are changed by whoever manages them, as the
// crew's are (managed_account_test). The console manages the members
// (generation.Manages), so the members' lists and methods, the whole application's and a
// sector's, are served beside the crew's and checked against the crew's role file:
// Headquarters acts on a member's account, one of their sessions or a sign-in identity
// only where no sector manages the account (managedByTenant = false), and the Sector
// Marshal acts through the sector's method for each on the members its sector manages
// (managedHere = true), of whom alone it reads the account, the sign-in identities and
// the sessions.
//
// A client's roles are their company directory's, held for the whole fleet or in every
// sector, so a sector manages a member's account in one case: the member signs in
// through the sector's directory. Cinder's directory is Google's example connection (the
// seed's), so a link there signs a member in through Cinder's directory; a link under the
// clients connection signs them in through no sector's.

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"cloud.google.com/go/spanner"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/access/accesstest"
	"github.com/impulseframework/impulse/accesstypes"
	initiator "github.com/impulseframework/impulse/db"
	"github.com/impulseframework/impulse/lodestar/pkg/auth/crew"
	"google.golang.org/grpc/codes"
)

// The paths of a sector's lists of its members.
const (
	membersSectorPeoplePath     = "members-sector-users"
	membersSectorIdentitiesPath = "members-sector-identities"
	membersSectorSessionsPath   = "members-sector-sessions"
	membersSectorHeldRolesPath  = "members-sector-held-roles"
	membersSectorAuditPath      = "members-sector-audit-records"
)

// writtenMember is a member a test wrote: the account's id, the ids of the sign-in
// identities in the order of their connections, and the id of the live session, empty
// where the member holds none.
type writtenMember struct {
	id         string
	identities []string
	session    string
}

// memberFacts is what a refused call must leave of a member: the columns of the account,
// whether each sign-in identity is still linked, and whether the session has ended.
type memberFacts struct {
	Username, Name, Email string
	Disabled              bool
	Linked                []bool
	Ended                 bool
}

// memberAct is one act on a member's account: its route, its body and the status it
// answers when it goes through.
type memberAct struct {
	route, body string
	status      int
}

// member writes a member as a directory's sign-in leaves them: an account with a name
// and an address, an identity linked under Google's sign-in for each connection named,
// the client's portal role in every sector where portal says so, given through the
// world's members engine, and, where live says so, one live session. It keeps the
// account's id under the name.
func (w *tenantListsWorld) member(ctx context.Context, t *testing.T, name string, portal, live bool, connections ...string) *writtenMember {
	t.Helper()

	m := &writtenMember{id: impulse.Must(impulse.NewUUID()).String()}
	mutations := []*spanner.Mutation{
		spanner.InsertMap("MembersSessionUsers", map[string]any{
			"Id": m.id, "Username": name, "Name": "Member " + name, "Email": name + "@example.com", "CreatedAt": spanner.CommitTimestamp,
		}),
	}
	for i, connection := range connections {
		identity := impulse.Must(impulse.NewUUID()).String()
		m.identities = append(m.identities, identity)
		mutations = append(mutations, spanner.InsertMap("MembersSessionIdentities", map[string]any{
			"Id": identity, "UserId": m.id, "Method": "google", "Connection": connection, "Subject": fmt.Sprintf("subject-of-%s-%d", name, i),
			"EmailAtLink": name + "@example.com", "CreatedAt": spanner.CommitTimestamp, "LastUsedAt": spanner.CommitTimestamp,
		}))
	}
	if live {
		m.session = impulse.Must(impulse.NewUUID()).String()
		mutations = append(mutations, spanner.InsertMap("MembersSessions", map[string]any{
			"Id": m.session, "Username": name, "UserId": m.id, "Expired": false,
			"AuthenticatedAt": spanner.CommitTimestamp, "CreatedAt": spanner.CommitTimestamp, "UpdatedAt": spanner.CommitTimestamp,
		}))
	}
	if _, err := w.db.Apply(ctx, mutations); err != nil {
		t.Fatalf("writing the member %s: %v", name, err)
	}
	if portal {
		if err := w.members.UserManager().AddUserRoles(ctx, accesstypes.EveryDomainPolicyScope(), accesstypes.User(m.id), "ClientPortal"); err != nil {
			t.Fatalf("access.UserManager.AddUserRoles(%s, ClientPortal, every sector) error = %v", name, err)
		}
	}
	w.ids[name] = m.id

	return m
}

// memberFacts reads the memberFacts of the member.
func (w *tenantListsWorld) memberFacts(ctx context.Context, t *testing.T, m *writtenMember) memberFacts {
	t.Helper()

	row, err := w.db.Single().ReadRow(ctx, "MembersSessionUsers", spanner.Key{m.id}, []string{"Username", "Name", "Email", "Disabled"})
	if err != nil {
		t.Fatalf("reading the member's account %s: %v", m.id, err)
	}
	var f memberFacts
	var name, email spanner.NullString
	if err := row.Columns(&f.Username, &name, &email, &f.Disabled); err != nil {
		t.Fatalf("row.Columns(%s): %v", m.id, err)
	}
	f.Name, f.Email = name.StringVal, email.StringVal
	for _, identity := range m.identities {
		_, err := w.db.Single().ReadRow(ctx, "MembersSessionIdentities", spanner.Key{identity}, []string{"Id"})
		if err != nil && spanner.ErrCode(err) != codes.NotFound {
			t.Fatalf("reading the identity %s: %v", identity, err)
		}
		f.Linked = append(f.Linked, err == nil)
	}
	if m.session != "" {
		f.Ended = readColumn[bool](ctx, t, w.db, "MembersSessions", spanner.Key{m.session}, "Expired")
	}

	return f
}

// memberFactsEqual compares two memberFacts.
func memberFactsEqual(a, b *memberFacts) bool {
	return a.Username == b.Username && a.Name == b.Name && a.Email == b.Email && a.Disabled == b.Disabled &&
		slices.Equal(a.Linked, b.Linked) && a.Ended == b.Ended
}

// memberAccountExists reports whether the members' users table holds the id.
func memberAccountExists(t *testing.T, db *initiator.SpannerDB, id string) bool {
	t.Helper()

	_, err := db.Single().ReadRow(t.Context(), "MembersSessionUsers", spanner.Key{id}, []string{"Id"})
	if err != nil && spanner.ErrCode(err) != codes.NotFound {
		t.Fatalf("reading the member's account %s: %v", id, err)
	}

	return err == nil
}

// memberActs are the ten acts on a member's account, in an order that leaves the delete
// last, each with the body its crew twin takes and the status its crew twin answers when
// it goes through: through the whole application's methods where sector is empty, and
// through the sector's, under its address, where it names one. The unlink names the link
// given, and the delete is told the person confirmed what it takes.
func memberActs(sector string, m *writtenMember, link string) []memberAct {
	route := func(method string) string {
		if sector == "" {
			return crewMethod(method)
		}

		return sectorPath(sector, strings.Replace(method, "members-", "members-sector-", 1))
	}
	userBody := fmt.Sprintf(`{"userId":%q}`, m.id)

	return []memberAct{
		{route("rename-members-user"), fmt.Sprintf(`{"userId":%q,"username":"renamed-%s"}`, m.id, m.id[:8]), http.StatusNoContent},
		{route("set-members-user-name"), fmt.Sprintf(`{"userId":%q,"name":"Somebody Else"}`, m.id), http.StatusNoContent},
		{route("set-members-user-email"), fmt.Sprintf(`{"userId":%q,"email":"new-%s@example.com"}`, m.id, m.id[:8]), http.StatusOK},
		// One session ends before every session does.
		{route("end-members-session"), fmt.Sprintf(`{"sessionId":%q}`, m.session), http.StatusNoContent},
		{route("end-members-user-sessions"), userBody, http.StatusNoContent},
		{route("revoke-members-user-trusted-devices"), userBody, http.StatusNoContent},
		{route("unlink-members-session-identity"), fmt.Sprintf(`{"identityId":%q}`, link), http.StatusNoContent},
		{route("disable-members-user"), userBody, http.StatusNoContent},
		{route("enable-members-user"), userBody, http.StatusNoContent},
		{route("delete-members-user"), fmt.Sprintf(`{"userId":%q,"everythingUnder":true}`, m.id), http.StatusNoContent},
	}
}

// TestManagedMemberApplicationMethods holds the whole application's acts on a member's
// account to the accounts no sector manages. A holder of Headquarters who administers no
// sector reads every member, and the member's row of the whole application's list says
// whether a sector manages the account (managedByTenant) and which (managingTenant); each
// act on the account reads that row, the end of one session the session's row of the
// list of sessions and the unlink the identity's row of the list of identities, and goes
// through only under managedByTenant = false. A member who signs in through Cinder's
// directory is Cinder's whatever else they hold, and a super administrator acts on that
// account by giving themselves Cinder's administrator role and acting from Cinder's
// side. A member who signs in through no sector's directory and holds the portal role in
// every sector is nobody's but the application's.
func TestManagedMemberApplicationMethods(t *testing.T) {
	t.Parallel()
	w := newTenantListsWorld(t)
	ctx := t.Context()

	// The grants this suite proves, pinned to the roles file (conditions-proven).
	accesstest.ProvesGrant(t, crew.Roles(), "Headquarters", "Execute", "DisableMembersUser", "managedByTenant = false")
	accesstest.ProvesGrant(t, crew.Roles(), "Headquarters", "Execute", "EnableMembersUser", "managedByTenant = false")
	accesstest.ProvesGrant(t, crew.Roles(), "Headquarters", "Execute", "DeleteMembersUser", "managedByTenant = false")
	accesstest.ProvesGrant(t, crew.Roles(), "Headquarters", "Execute", "RenameMembersUser", "managedByTenant = false")
	accesstest.ProvesGrant(t, crew.Roles(), "Headquarters", "Execute", "SetMembersUserName", "managedByTenant = false")
	accesstest.ProvesGrant(t, crew.Roles(), "Headquarters", "Execute", "SetMembersUserEmail", "managedByTenant = false")
	accesstest.ProvesGrant(t, crew.Roles(), "Headquarters", "Execute", "EndMembersUserSessions", "managedByTenant = false")
	accesstest.ProvesGrant(t, crew.Roles(), "Headquarters", "Execute", "EndMembersSession", "managedByTenant = false")
	accesstest.ProvesGrant(t, crew.Roles(), "Headquarters", "Execute", "RevokeMembersUserTrustedDevices", "managedByTenant = false")
	accesstest.ProvesGrant(t, crew.Roles(), "Headquarters", "Execute", "UnlinkMembersSessionIdentity", "managedByTenant = false")

	// hq holds Headquarters and nothing else.
	w.ids["hq"] = string(makeCrewAccount(ctx, t, w.db, "hq"))
	w.giveCrewRole(ctx, t, "hq", "Headquarters", accesstypes.GlobalPolicyScope())

	// mia signs in through Cinder's directory and under the clients connection, and holds
	// the portal role in every sector: Cinder manages the account. nan signs in twice
	// under the clients connection and holds the portal role in every sector: no sector
	// manages the account. Each holds a live session.
	mia := w.member(ctx, t, "mia", true, true, "example", "clients")
	nan := w.member(ctx, t, "nan", true, true, "clients", "clients")

	// row is the member's row of the whole application's list as hq reads it, with the
	// methods it offers hq.
	row := func(t *testing.T, m *writtenMember) (facts map[string]any, offered []any) {
		t.Helper()

		status, body := doRequestAs(t, w.h, "hq", http.MethodGet, consoleAPI+"/members-listed-users/"+m.id+"?capabilities=Execute", "")
		assertStatus(t, status, http.StatusOK, body)
		facts = decodeRow(t, body)
		capabilities, _ := facts["zzCapabilities"].(map[string]any)
		offered, _ = capabilities["Execute"].([]any)

		return facts, offered
	}
	// The eight methods that name the account's row.
	onTheAccount := []string{
		"DisableMembersUser", "EnableMembersUser", "DeleteMembersUser", "RenameMembersUser",
		"SetMembersUserName", "SetMembersUserEmail", "EndMembersUserSessions", "RevokeMembersUserTrustedDevices",
	}

	t.Run("a member a sector's directory manages is refused every act from the whole application", func(t *testing.T) {
		facts, offered := row(t, mia)
		if facts["managedByTenant"] != true || text(facts, "managingTenant") != cinder {
			t.Errorf("mia's row says managedByTenant = %v and managingTenant = %v, want true and Cinder's key", facts["managedByTenant"], facts["managingTenant"])
		}
		for _, method := range onTheAccount {
			if slices.Contains(offered, any(method)) {
				t.Errorf("mia's row offers hq %s while Cinder manages the account: %v", method, offered)
			}
		}
		before := w.memberFacts(ctx, t, mia)
		for _, a := range memberActs("", mia, mia.identities[1]) {
			if status, body := doRequestAs(t, w.h, "hq", http.MethodPost, a.route, a.body); status != http.StatusForbidden {
				t.Errorf("the whole application's %s on mia: status %d, want 403: %s", a.route, status, body)
			}
		}
		if after := w.memberFacts(ctx, t, mia); !memberFactsEqual(&after, &before) {
			t.Errorf("mia's account after the refused calls = %+v, want %+v", after, before)
		}
	})

	t.Run("a member no sector manages is the application's", func(t *testing.T) {
		facts, offered := row(t, nan)
		if facts["managedByTenant"] != false || facts["managingTenant"] != nil {
			t.Errorf("nan's row says managedByTenant = %v and managingTenant = %v, want false and none", facts["managedByTenant"], facts["managingTenant"])
		}
		for _, method := range []string{"DisableMembersUser", "EndMembersUserSessions"} {
			if !slices.Contains(offered, any(method)) {
				t.Errorf("nan's row offers hq %v, want %s while no sector manages the account", offered, method)
			}
		}
		for _, a := range memberActs("", nan, nan.identities[0]) {
			status, body := doRequestAs(t, w.h, "hq", http.MethodPost, a.route, a.body)
			assertStatus(t, status, a.status, body)
		}
		if memberAccountExists(t, w.db, nan.id) {
			t.Error("nan's account is still there after the whole application deleted it")
		}
	})

	t.Run("a super administrator gives themselves the sector's administrator role and acts from its side", func(t *testing.T) {
		w.ids["sal"] = string(makeCrewAccount(ctx, t, w.db, "sal"))
		w.giveCrewRole(ctx, t, "sal", "SuperAdministrator", accesstypes.GlobalPolicyScope())
		status, body := doRequestAs(t, w.h, "sal", http.MethodPost, crewMethod("assign-crew-role"), fmt.Sprintf(`{"userId":%q,"role":"SectorMarshal","domain":%q}`, w.ids["sal"], cinder))
		assertStatus(t, status, http.StatusNoContent, body)
		status, body = doRequestAs(t, w.h, "sal", http.MethodPost, sectorPath(cinder, "disable-members-sector-user"), fmt.Sprintf(`{"userId":%q}`, mia.id))
		assertStatus(t, status, http.StatusNoContent, body)
		if !readColumn[bool](ctx, t, w.db, "MembersSessionUsers", spanner.Key{mia.id}, "Disabled") {
			t.Error("mia is not disabled after the super administrator's call from Cinder's side")
		}
	})
}

// TestManagedMemberSectorMethods holds a sector's acts on a member's account to the
// members the sector manages, and its lists of them to the same. A member who signs in
// through Cinder's directory is Cinder's: Cinder's Marshal lists and reads the account,
// its sign-in identities and its session, is offered the acts on each row, and each goes
// through; another sector, in whose list the member stands by the portal role held in
// every sector, lists none of it, reads no row and is refused every act. A member who
// signs in through Cinder's directory and holds nothing is in Cinder's list alone, and
// another sector does not find them. A member who signs in through no sector's directory
// is no sector's to list or change. The Marshal also lists the roles a member holds in the
// sector, by the account's id, and the sector's audit log, which holds what was done to a
// member there and which another sector's log does not hold.
func TestManagedMemberSectorMethods(t *testing.T) {
	t.Parallel()
	w := newTenantListsWorld(t)
	ctx := t.Context()

	// The grants this suite proves, pinned to the roles file (conditions-proven).
	accesstest.ProvesGrant(t, crew.Roles(), "SectorMarshal", "Execute", "DisableMembersSectorUser", "managedHere = true")
	accesstest.ProvesGrant(t, crew.Roles(), "SectorMarshal", "Execute", "EnableMembersSectorUser", "managedHere = true")
	accesstest.ProvesGrant(t, crew.Roles(), "SectorMarshal", "Execute", "DeleteMembersSectorUser", "managedHere = true")
	accesstest.ProvesGrant(t, crew.Roles(), "SectorMarshal", "Execute", "RenameMembersSectorUser", "managedHere = true")
	accesstest.ProvesGrant(t, crew.Roles(), "SectorMarshal", "Execute", "SetMembersSectorUserEmail", "managedHere = true")
	accesstest.ProvesGrant(t, crew.Roles(), "SectorMarshal", "Execute", "SetMembersSectorUserName", "managedHere = true")
	accesstest.ProvesGrant(t, crew.Roles(), "SectorMarshal", "Execute", "RevokeMembersSectorUserTrustedDevices", "managedHere = true")
	accesstest.ProvesGrant(t, crew.Roles(), "SectorMarshal", "Execute", "EndMembersSectorUserSessions", "managedHere = true")
	accesstest.ProvesGrant(t, crew.Roles(), "SectorMarshal", "Execute", "EndMembersSectorSession", "managedHere = true")
	accesstest.ProvesGrant(t, crew.Roles(), "SectorMarshal", "Execute", "UnlinkMembersSectorSessionIdentity", "managedHere = true")
	accesstest.ProvesGrant(t, crew.Roles(), "SectorMarshal", "List", "MembersSectorUsers", "managedHere = true")
	accesstest.ProvesGrant(t, crew.Roles(), "SectorMarshal", "Read", "MembersSectorUsers", "managedHere = true")
	accesstest.ProvesGrant(t, crew.Roles(), "SectorMarshal", "List", "MembersSectorIdentities", "managedHere = true")
	accesstest.ProvesGrant(t, crew.Roles(), "SectorMarshal", "Read", "MembersSectorIdentities", "managedHere = true")
	accesstest.ProvesGrant(t, crew.Roles(), "SectorMarshal", "List", "MembersSectorSessions", "managedHere = true")
	accesstest.ProvesGrant(t, crew.Roles(), "SectorMarshal", "Read", "MembersSectorSessions", "managedHere = true")

	// cora is Cinder's Marshal; Anvil's is the world's marshal.
	w.seat(ctx, t, "cora", "SectorMarshal", cinder)
	// mia signs in through Cinder's directory and under the clients connection, holds the
	// portal role in every sector and a live session; ora signs in through Cinder's
	// directory and holds nothing; nan signs in twice under the clients connection, holds
	// the portal role in every sector and a live session.
	mia := w.member(ctx, t, "mia", true, true, "example", "clients")
	ora := w.member(ctx, t, "ora", false, false, "example")
	nan := w.member(ctx, t, "nan", true, true, "clients", "clients")

	post := func(user accesstypes.User, sector, method, body string) (int, []byte) {
		return doRequestAs(t, w.h, user, http.MethodPost, sectorPath(sector, method), body)
	}
	userBody := func(m *writtenMember) string { return fmt.Sprintf(`{"userId":%q}`, m.id) }
	listOf := func(t *testing.T, user accesstypes.User, sector, list string, m *writtenMember) []map[string]any {
		t.Helper()

		status, body := doRequestAs(t, w.h, user, http.MethodGet, sectorPath(sector, list+"?filter=userId:eq:"+m.id), "")
		assertStatus(t, status, http.StatusOK, body)

		return decodeRows(t, body)
	}
	everyone := []*writtenMember{mia, ora, nan}

	t.Run("the sector whose directory a member signs in through lists and reads the account, its identities and its session", func(t *testing.T) {
		people := sectorList(t, w.h, "cora", cinder, membersSectorPeoplePath)
		for _, m := range []*writtenMember{mia, ora} {
			row := people[m.id]
			if row == nil {
				t.Fatalf("Cinder's list holds no row of %s, who signs in through its directory", m.id)
			}
			if row["managedHere"] != true {
				t.Errorf("Cinder's row of %s says managedHere = %v, want true", m.id, row["managedHere"])
			}
		}
		if row := people[nan.id]; row != nil {
			t.Errorf("Cinder's list holds nan, whom Cinder does not manage: %v", row)
		}
		for _, field := range []string{
			"username", "name", "displayName", "email", "emailVerifiedAt", "disabled", "passwordChangeRequired", "createdAt", "lastSignInAt", "roles",
			"lockedUntil", "heldElsewhere", "heldGlobally", "heldHere", "heldInEveryTenant", "managedHere", "managedByAnotherDirectory", "outsideDirectory", "cannotEnter",
		} {
			if _, ok := people[mia.id][field]; !ok {
				t.Errorf("Cinder's row of mia leaves out %s: %v", field, people[mia.id])
			}
		}
		if identities := listOf(t, "cora", cinder, membersSectorIdentitiesPath, mia); len(identities) != 2 {
			t.Errorf("Cinder lists %d identities of mia, want 2: %v", len(identities), identities)
		}
		if sessions := listOf(t, "cora", cinder, membersSectorSessionsPath, mia); len(sessions) != 1 || text(sessions[0], "id") != mia.session {
			t.Errorf("Cinder lists mia's sessions as %v, want her one session %s", sessions, mia.session)
		}
		if held := listOf(t, "cora", cinder, membersSectorHeldRolesPath, mia); len(held) != 1 || text(held[0], "role") != "ClientPortal" || held[0]["everyDomain"] != true {
			t.Errorf("Cinder lists mia's roles held as %v, want ClientPortal held in every sector", held)
		}
	})

	t.Run("another sector lists and reads nothing of a member it does not manage", func(t *testing.T) {
		people := sectorList(t, w.h, "marshal", anvil, membersSectorPeoplePath)
		for _, m := range everyone {
			if row := people[m.id]; row != nil {
				t.Errorf("Anvil's list holds %s, whom Anvil does not manage: %v", m.id, row)
			}
		}
		for _, list := range []string{membersSectorIdentitiesPath, membersSectorSessionsPath} {
			for _, m := range everyone {
				if rows := listOf(t, "marshal", anvil, list, m); len(rows) != 0 {
					t.Errorf("Anvil's %s lists %d rows of %s, want none: %v", list, len(rows), m.id, rows)
				}
			}
		}
		status, body := doRequestAs(t, w.h, "marshal", http.MethodGet, sectorPath(anvil, membersSectorPeoplePath+"/"+mia.id), "")
		assertStatus(t, status, http.StatusNotFound, body)
	})

	t.Run("another sector lists the roles a member holds there, and no name with them", func(t *testing.T) {
		// The list of the roles held in a sector says nothing of who manages an account, so
		// its grant carries no condition: a sector reads the role of a member it does not
		// manage by the account's id, and the grant leaves the person's name out.
		held := listOf(t, "marshal", anvil, membersSectorHeldRolesPath, nan)
		if len(held) != 1 || held[0]["everyDomain"] != true {
			t.Errorf("Anvil lists nan's roles held as %v, want the one role she holds in every sector", held)
		}
		for _, row := range held {
			if name := text(row, "username"); name != "" {
				t.Errorf("Anvil's row of nan's role held names her %q, want no name of a member Anvil does not manage", name)
			}
		}
	})

	t.Run("a sector that does not manage a member is refused every act on the account", func(t *testing.T) {
		before := make(map[string]memberFacts, len(everyone))
		for _, m := range everyone {
			before[m.id] = w.memberFacts(ctx, t, m)
		}
		for _, a := range memberActs(anvil, mia, mia.identities[1]) {
			if status, body := doRequestAs(t, w.h, "marshal", http.MethodPost, a.route, a.body); status != http.StatusForbidden {
				t.Errorf("%s on mia at Anvil: status %d, want 403: %s", a.route, status, body)
			}
		}
		status, body := post("marshal", anvil, "disable-members-sector-user", userBody(ora))
		assertStatus(t, status, http.StatusNotFound, body)
		status, body = post("cora", cinder, "disable-members-sector-user", userBody(nan))
		assertStatus(t, status, http.StatusForbidden, body)
		for _, m := range everyone {
			want := before[m.id]
			if after := w.memberFacts(ctx, t, m); !memberFactsEqual(&after, &want) {
				t.Errorf("%s's account after the refused calls = %+v, want %+v", m.id, after, want)
			}
		}
	})

	t.Run("the sector whose directory a member signs in through acts on the account", func(t *testing.T) {
		if got := executeAnswer(t, w.h, "cora", cinder, membersSectorPeoplePath, mia.id); !slices.Contains(got, "DisableMembersSectorUser") || !slices.Contains(got, "EndMembersSectorUserSessions") {
			t.Errorf("mia's row offers cora %v, want DisableMembersSectorUser and EndMembersSectorUserSessions among them", got)
		}
		if got := executeAnswer(t, w.h, "cora", cinder, membersSectorSessionsPath, mia.session); !slices.Contains(got, "EndMembersSectorSession") {
			t.Errorf("mia's session's row offers cora %v, want EndMembersSectorSession among them", got)
		}
		if got := executeAnswer(t, w.h, "cora", cinder, membersSectorIdentitiesPath, mia.identities[1]); !slices.Contains(got, "UnlinkMembersSectorSessionIdentity") {
			t.Errorf("mia's link's row offers cora %v, want UnlinkMembersSectorSessionIdentity among them", got)
		}
		for _, a := range memberActs(cinder, mia, mia.identities[1]) {
			status, body := doRequestAs(t, w.h, "cora", http.MethodPost, a.route, a.body)
			assertStatus(t, status, a.status, body)
		}
		if memberAccountExists(t, w.db, mia.id) {
			t.Error("mia's account is still there after Cinder deleted it")
		}
		status, body := post("cora", cinder, "disable-members-sector-user", userBody(ora))
		assertStatus(t, status, http.StatusNoContent, body)
		if !readColumn[bool](ctx, t, w.db, "MembersSessionUsers", spanner.Key{ora.id}, "Disabled") {
			t.Error("ora is not disabled after Cinder's call")
		}
	})

	t.Run("the sector's audit log holds what was done to a member there, and another sector's does not", func(t *testing.T) {
		// disables counts the rows of the sector's audit log that say ora's account was
		// disabled, as the user reads it.
		disables := func(user accesstypes.User, sector string) int {
			status, body := doRequestAs(t, w.h, user, http.MethodGet, sectorPath(sector, membersSectorAuditPath+"?limit=200"), "")
			assertStatus(t, status, http.StatusOK, body)
			var n int
			for _, row := range decodeRows(t, body) {
				if text(row, "act") == "accountDisabled" && text(row, "userId") == ora.id {
					n++
				}
			}

			return n
		}
		if got := disables("cora", cinder); got != 1 {
			t.Errorf("Cinder's audit log holds %d rows of ora's account disabled, want 1", got)
		}
		if got := disables("marshal", anvil); got != 0 {
			t.Errorf("Anvil's audit log holds %d rows of ora's account disabled, want none", got)
		}
	})
}
