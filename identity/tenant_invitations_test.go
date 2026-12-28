package identity

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/spanner"
	"github.com/go-playground/errors/v5"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/auditlog"
	"github.com/impulseframework/impulse/eventsource"
	"github.com/impulseframework/impulse/httpio"
	"github.com/impulseframework/impulse/internal/actor"
	"github.com/impulseframework/impulse/resource"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/signin"
)

// madeTenant is the tenant the fake maker makes.
const madeTenant = accesstypes.Domain("made")

// fakeMaker is the application's maker of a tenant as a test scripts it: it records what
// it was asked to make, and answers the tenant or the failure the test names.
type fakeMaker struct {
	// seats, directoryOnly and takes say what the application's records keep: a default
	// role on a tenant's directory, the directory-only switch, and a tenant's directory.
	seats         bool
	directoryOnly bool
	takes         bool
	// name is what the tenant it makes is called, as the record's @tenantName column
	// holds it: Make sets it on the NewTenant it is handed. "" for none.
	name string
	err  error
	made []string
	// sources are who each tenant made was handed as having made its rows.
	sources []eventsource.EventSource
	// committed counts the transactions that made a tenant and committed.
	committed int
}

func (f *fakeMaker) Make(_ context.Context, txn resource.ReadWriteTransaction, tenant *NewTenant) (accesstypes.Domain, error) {
	armed := "trusted"
	if tenant.Caller != nil {
		armed = "armed as " + string(tenant.Caller.Permissions.User())
	}
	f.made = append(f.made, strings.Join([]string{
		"fields=" + string(tenant.Fields), "directory-only=" + boolText(tenant.DirectoryOnly),
		"directory=" + string(tenant.Directory.Method) + "/" + tenant.Directory.Connection, "role=" + string(tenant.DefaultRole), armed,
		"source=" + tenant.Source.String(),
	}, " "))
	f.sources = append(f.sources, tenant.Source)
	if f.err != nil {
		return "", f.err
	}
	if err := resource.AfterCommit(txn, func(context.Context) { f.committed++ }); err != nil {
		return "", errors.Wrap(err, "resource.AfterCommit()")
	}
	tenant.Name = f.name

	return madeTenant, nil
}

func (f *fakeMaker) SeatsDefaultRole() bool {
	return f.seats
}

func (f *fakeMaker) DeclaresDirectoryOnly() bool {
	return f.directoryOnly
}

func (f *fakeMaker) TakesDirectory() bool {
	return f.takes
}

// invitedTenantRoles are the roles the fake engine holds for the tests of a tenant invitation:
// Reader and Keeper are roles of every tenant, and of the tenant the fake maker makes.
var invitedTenantRoles = map[accesstypes.PolicyScope][]accesstypes.Role{
	globalScope: {"Steward", accesstypes.SuperAdministrator},
	everyScope:  {"Reader", "Keeper"},
	accesstypes.DomainPolicyScope(madeTenant): {"Reader", "Keeper"},
}

// newTenantInviter builds a manager that makes tenants with the maker, seats their
// first administrator as Keeper, mails to the mailbox and judges roles by the grants.
func newTenantInviter(t *testing.T, store Store, maker TenantMaker, mail *fakeMail, grants RoleGrants, opts ...Option) *Manager {
	t.Helper()
	opts = append([]Option{WithAdministratorRoles([]accesstypes.Role{"Keeper"}), WithRoleGrants(grants)}, opts...)
	if maker != nil {
		opts = append(opts, WithTenantMaker(maker))
	}
	m, err := New(managedAuth, store, &fakeEngine{roles: invitedTenantRoles}, fakeSessions{mail: mail}, opts...)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	return m
}

// TestManager_InviteTenant pins the invitation that makes a tenant as it is sent: the
// row names no tenant and no role and carries the tenant's name, whether it is directory
// only, and the details; the starting role of the tenant's directory is held to a role
// of a tenant the sender could give directly; and where a person belongs to one tenant,
// an address whose account belongs to one already is not invited.
func TestManager_InviteTenant(t *testing.T) {
	t.Parallel()

	fields := json.RawMessage(`{"Name":"Dawn"}`)
	tests := []struct {
		name    string
		inv     TenantInvitation
		caller  accesstypes.User
		maker   *fakeMaker
		noMaker bool
		grants  *fakeGrants
		opts    []Option
		emails  map[string]impulse.UUID
		holds   []access.MembershipKey
		wantErr func(error) bool
		// wantWrite is the buffered row, "" for none, and wantAsked what the role file
		// was asked.
		wantWrite string
		wantAsked int
	}{
		{
			name:      "the row names no tenant and no role, and carries the tenant's name and details",
			inv:       TenantInvitation{Email: " pat@example.com ", Name: ptr("Pat"), TenantName: " Dawn ", Fields: fields},
			caller:    dana,
			maker:     &fakeMaker{},
			wantWrite: "insert invitation " + invitationID.String() + ` pat@example.com tenant= roles= by=` + userID.String() + ` name=Pat new-tenant=Dawn directory-only=false details={"fields":{"Name":"Dawn"}}`,
		},
		{
			name:      "directory only and the starting role ride the invitation where the records keep them",
			inv:       TenantInvitation{Email: "pat@example.com", TenantName: "Dawn", Fields: fields, DirectoryOnly: true, DefaultRole: ptr("Reader")},
			caller:    dana,
			maker:     &fakeMaker{seats: true, directoryOnly: true},
			wantWrite: "insert invitation " + invitationID.String() + ` pat@example.com tenant= roles= by=` + userID.String() + ` new-tenant=Dawn directory-only=true details={"defaultRole":"Reader","fields":{"Name":"Dawn"}}`,
			wantAsked: 1,
		},
		{
			name:   "a starting role the sender may not give is refused in one sentence that names it, and the log keeps the advice",
			inv:    TenantInvitation{Email: "pat@example.com", TenantName: "Dawn", Fields: fields, DefaultRole: ptr("Keeper")},
			caller: dana,
			maker:  &fakeMaker{seats: true},
			grants: &fakeGrants{noGive: []accesstypes.Role{"Keeper"}},
			wantErr: func(err error) bool {
				return httpio.HasForbidden(err) && strings.Contains(err.Error(), "name a role you may give, or none") &&
					httpio.Message(err) == "The people of the new tenant's directory would start with the role Keeper, which you may not give."
			},
			wantAsked: 1,
		},
		{
			// The sender's grants answer first, so the sender who may give it is the one
			// told it is no role.
			name:      "a starting role that is no role of a tenant is refused",
			inv:       TenantInvitation{Email: "pat@example.com", TenantName: "Dawn", Fields: fields, DefaultRole: ptr("Steward")},
			caller:    dana,
			maker:     &fakeMaker{seats: true},
			wantErr:   httpio.HasBadRequest,
			wantAsked: 1,
		},
		{
			name:   "a starting role that is no role of a tenant is named in words",
			inv:    TenantInvitation{Email: "pat@example.com", TenantName: "Dawn", Fields: fields, DefaultRole: ptr("NightShiftLead")},
			caller: dana,
			maker:  &fakeMaker{seats: true},
			wantErr: func(err error) bool {
				return httpio.HasBadRequest(err) &&
					httpio.Message(err) == "Night shift lead is not a role of a tenant. The people of the new tenant's directory start with one of its roles, so choose one of those."
			},
			wantAsked: 1,
		},
		{
			name:   "a sender who may give no such role is told so before whether it is a role at all",
			inv:    TenantInvitation{Email: "pat@example.com", TenantName: "Dawn", Fields: fields, DefaultRole: ptr("Steward")},
			caller: dana,
			maker:  &fakeMaker{seats: true},
			grants: &fakeGrants{noGive: []accesstypes.Role{"Steward"}},
			wantErr: func(err error) bool {
				return httpio.HasForbidden(err) && !httpio.HasBadRequest(err)
			},
			wantAsked: 1,
		},
		{
			name:   "the Super Administrator role is never a starting role",
			inv:    TenantInvitation{Email: "pat@example.com", TenantName: "Dawn", Fields: fields, DefaultRole: ptr(string(accesstypes.SuperAdministrator))},
			caller: dana,
			maker:  &fakeMaker{seats: true},
			wantErr: func(err error) bool {
				return httpio.HasBadRequest(err) && httpio.Message(err) == "The Super administrator role is held for the whole application alone, and is never the role a tenant's people start with. Choose another role, or none."
			},
			wantAsked: 1,
		},
		{
			name:    "a starting role where a directory keeps none is refused",
			inv:     TenantInvitation{Email: "pat@example.com", TenantName: "Dawn", Fields: fields, DefaultRole: ptr("Reader")},
			caller:  dana,
			maker:   &fakeMaker{},
			wantErr: httpio.HasBadRequest,
		},
		{
			name:    "directory only where the record declares no switch is refused",
			inv:     TenantInvitation{Email: "pat@example.com", TenantName: "Dawn", Fields: fields, DirectoryOnly: true},
			caller:  dana,
			maker:   &fakeMaker{},
			wantErr: httpio.HasBadRequest,
		},
		{
			name:    "an invitation with no name for the tenant is refused",
			inv:     TenantInvitation{Email: "pat@example.com", TenantName: "  ", Fields: fields},
			caller:  dana,
			maker:   &fakeMaker{},
			wantErr: httpio.HasBadRequest,
		},
		{
			name:    "a manager built without a maker sends none",
			inv:     TenantInvitation{Email: "pat@example.com", TenantName: "Dawn", Fields: fields},
			caller:  dana,
			noMaker: true,
			wantErr: func(err error) bool { return strings.Contains(err.Error(), "identity.WithTenantMaker") },
		},
		{
			name:   "where a person belongs to one tenant, an address whose account belongs to one is not invited",
			inv:    TenantInvitation{Email: "pat@example.com", TenantName: "Dawn", Fields: fields},
			caller: dana,
			maker:  &fakeMaker{},
			opts:   []Option{WithOneTenantPerPerson()},
			emails: map[string]impulse.UUID{"pat@example.com": otherUser},
			holds:  []access.MembershipKey{access.NewMembershipKey(alphaScope, erin, "Reader")},
			wantErr: func(err error) bool {
				return httpio.HasConflict(err) && !strings.Contains(httpio.Message(err), "alpha")
			},
		},
		{
			name:      "where a person belongs to one tenant, one of the application's own people is invited",
			inv:       TenantInvitation{Email: "pat@example.com", TenantName: "Dawn", Fields: fields},
			caller:    dana,
			maker:     &fakeMaker{},
			opts:      []Option{WithOneTenantPerPerson()},
			emails:    map[string]impulse.UUID{"pat@example.com": otherUser},
			holds:     []access.MembershipKey{access.NewMembershipKey(alphaScope, erin, "Reader"), access.NewMembershipKey(globalScope, erin, "Steward")},
			wantWrite: "insert invitation " + invitationID.String() + ` pat@example.com tenant= roles= by=` + userID.String() + ` new-tenant=Dawn directory-only=false details={"fields":{"Name":"Dawn"}}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			store := &fakeStore{usernames: map[impulse.UUID]string{userID: "dana"}, emails: tt.emails, memberships: map[access.MembershipKey]bool{}}
			for _, key := range tt.holds {
				store.memberships[key] = true
			}
			grants := tt.grants
			if grants == nil {
				grants = &fakeGrants{}
			}
			var maker TenantMaker
			if !tt.noMaker {
				maker = tt.maker
			}
			m := newTenantInviter(t, store, maker, &fakeMail{id: invitationID}, grants, tt.opts...)

			err := inTransaction(t, func(ctx context.Context, txn resource.ReadWriteTransaction) error {
				_, err := m.InviteTenant(asCaller(ctx, tt.caller), txn, &tt.inv, nil)

				return err
			})
			if tt.wantErr != nil {
				if err == nil || !tt.wantErr(err) {
					t.Fatalf("InviteTenant() error = %v, want the refusal", err)
				}
				if len(store.writes) != 0 {
					t.Errorf("writes = %v, want none: a refused invitation writes nothing", store.writes)
				}
			} else if err != nil {
				t.Fatalf("InviteTenant() error = %v", err)
			}
			var want []string
			if tt.wantWrite != "" {
				want = []string{tt.wantWrite}
			}
			if diff := cmp.Diff(want, store.writes); diff != "" {
				t.Errorf("writes mismatch (-want +got):\n%s", diff)
			}
			wantInvitationRow(t, store, auditlog.ActInvited, invitationID)
			if len(grants.asked) != tt.wantAsked {
				t.Errorf("the role file was asked %v, want %d question(s)", grants.asked, tt.wantAsked)
			}
			if tt.maker != nil && len(tt.maker.made) != 0 {
				t.Errorf("the maker made %v at the send, want nothing: the tenant is made at the acceptance", tt.maker.made)
			}
		})
	}
}

// TestManager_InviteTenant_startingRoleIsAskedForATenantToBe pins what the role file is
// asked about a starting role: giving the role in one tenant, which no row names yet,
// to nobody in particular, so a grant that holds for named tenants alone does not admit it.
func TestManager_InviteTenant_startingRoleIsAskedForATenantToBe(t *testing.T) {
	t.Parallel()

	store := &fakeStore{usernames: map[impulse.UUID]string{userID: "dana"}}
	grants := &fakeGrants{}
	m := newTenantInviter(t, store, &fakeMaker{seats: true}, &fakeMail{id: invitationID}, grants)
	err := inTransaction(t, func(ctx context.Context, txn resource.ReadWriteTransaction) error {
		_, err := m.InviteTenant(asCaller(ctx, dana), txn, &TenantInvitation{Email: "pat@example.com", TenantName: "Dawn", DefaultRole: ptr("Reader")}, nil)

		return err
	})
	if err != nil {
		t.Fatalf("InviteTenant() error = %v", err)
	}
	if len(grants.asked) != 1 || !strings.HasPrefix(grants.asked[0], "give domain/") || strings.Contains(grants.asked[0], "/alpha ") || !strings.HasSuffix(grants.asked[0], " Reader") {
		t.Errorf("the role file was asked %q, want one question: giving Reader in one tenant that is no tenant yet", grants.asked)
	}
}

// invitesTenant is the method the tests' lists of the starting roles are asked for: the
// invitation that makes a tenant, as a role file names it.
const invitesTenant accesstypes.Resource = "InviteMembersTenant"

// TestManager_StartingRoles pins the list the starting role of an invitation that makes a
// tenant is picked from: the roles held in every tenant, never the Super Administrator
// role, that the request's caller could give a person in a tenant no row names and that
// the invitation's own grant does not refuse; every one outside a request, none where a
// tenant's directory keeps no starting role, and an error where a request reaches a
// manager that cannot judge it.
func TestManager_StartingRoles(t *testing.T) {
	t.Parallel()

	// The engine holds a role of the whole application, a role of one tenant alone and the
	// Super Administrator role in the every-tenant scope, none of which is offered.
	roles := map[accesstypes.PolicyScope][]accesstypes.Role{
		globalScope: {accesstypes.SuperAdministrator, "Steward"},
		everyScope:  {"Reader", accesstypes.SuperAdministrator, "Keeper"},
		alphaScope:  {"Warden"},
	}
	reader := access.RoleInfo{Name: "Reader", Description: "the Reader role"}
	keeper := access.RoleInfo{Name: "Keeper", Description: "the Keeper role"}

	tests := []struct {
		name string
		// caller makes the request, "" for a call outside any request; grants are the
		// role file's answers on giving a role, nil for a manager built without them.
		caller  accesstypes.User
		grants  *fakeGrants
		maker   *fakeMaker
		noMaker bool
		want    []access.RoleInfo
		wantErr string
		// asks says the role file is asked; otherwise it is asked nothing.
		asks bool
	}{
		{
			name:   "outside a request: every role held in every tenant with its description, and no other",
			grants: &fakeGrants{}, maker: &fakeMaker{seats: true},
			want: []access.RoleInfo{reader, keeper},
		},
		{
			name:   "a caller who may give every role is offered every one",
			caller: erin, grants: &fakeGrants{}, maker: &fakeMaker{seats: true},
			want: []access.RoleInfo{reader, keeper}, asks: true,
		},
		{
			name:   "a role the caller may not give a person in a tenant is left out: the invitation refuses it",
			caller: erin, grants: &fakeGrants{noGive: []accesstypes.Role{"Keeper"}}, maker: &fakeMaker{seats: true},
			want: []access.RoleInfo{reader}, asks: true,
		},
		{
			name:   "a role the invitation's own grant refuses is left out",
			caller: erin, grants: &fakeGrants{noneGives: []accesstypes.Role{"Keeper"}}, maker: &fakeMaker{seats: true},
			want: []access.RoleInfo{reader}, asks: true,
		},
		{
			name:   "a role another method alone gives is left out",
			caller: erin, grants: &fakeGrants{onlyBy: map[accesstypes.Role]accesstypes.Resource{"Keeper": assigns}}, maker: &fakeMaker{seats: true},
			want: []access.RoleInfo{reader}, asks: true,
		},
		{
			name:   "a role the invitation alone gives is listed",
			caller: erin, grants: &fakeGrants{onlyBy: map[accesstypes.Role]accesstypes.Resource{"Keeper": invitesTenant}}, maker: &fakeMaker{seats: true},
			want: []access.RoleInfo{reader, keeper}, asks: true,
		},
		{
			name:   "a caller who may give no role is offered none",
			caller: erin, grants: &fakeGrants{noGive: []accesstypes.Role{"Reader", "Keeper", accesstypes.SuperAdministrator}}, maker: &fakeMaker{seats: true},
			asks: true,
		},
		{
			name:   "where a tenant's directory keeps no starting role the list is empty, and nothing is asked",
			caller: erin, grants: &fakeGrants{}, maker: &fakeMaker{seats: false},
		},
		{
			name:   "a request reaches a manager built without the role file's grants: an error, never the whole list",
			caller: erin, maker: &fakeMaker{seats: true},
			wantErr: "identity.WithRoleGrants",
		},
		{
			name:   "a manager built without a maker lists none: an error",
			caller: erin, grants: &fakeGrants{}, noMaker: true,
			wantErr: "identity.WithTenantMaker",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			opts := []Option{WithAdministratorRoles([]accesstypes.Role{"Keeper"})}
			if tt.grants != nil {
				opts = append(opts, WithRoleGrants(tt.grants))
			}
			if !tt.noMaker {
				opts = append(opts, WithTenantMaker(tt.maker))
			}
			m, _ := newManager(t, &fakeStore{}, roles, opts...)

			got, err := m.StartingRoles(asCaller(t.Context(), tt.caller), invitesTenant)

			if tt.wantErr != "" {
				if err == nil || !containsText(err, tt.wantErr) {
					t.Fatalf("StartingRoles() = %v, %v; want an error saying %q", got, err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("StartingRoles() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("StartingRoles() (-want +got):\n%s", diff)
			}
			if !tt.asks {
				if len(tt.grants.asked) != 0 {
					t.Errorf("the role file was asked %q, want nothing", tt.grants.asked)
				}

				return
			}
			assertAskedForATenantToBe(t, tt.grants.asked)
		})
	}
}

// assertAskedForATenantToBe holds what the role file was asked for a list of the starting
// roles to the questions the invitation is held to: giving a role in one tenant no row of
// the tests names, to nobody in particular, and the invitation's own grant on the role in
// that same tenant.
func assertAskedForATenantToBe(t *testing.T, asked []string) {
	t.Helper()

	if len(asked) == 0 {
		t.Fatal("the role file was asked nothing, want the questions of the invitation")
	}
	nobody := string(User(impulse.NilUUID))
	scopes := map[string]bool{}
	for _, question := range asked {
		words := strings.Fields(question)
		switch {
		case len(words) == 4 && words[0] == "give" && strings.HasPrefix(words[1], "domain/"):
			if words[2] != nobody {
				t.Errorf("question %q names %s, want nobody in particular", question, words[2])
			}
			scopes[strings.TrimPrefix(words[1], "domain/")] = true
		case len(words) == 5 && words[1] == "could" && words[2] == "give":
			if words[0] != string(invitesTenant) {
				t.Errorf("question %q names the method %s, want %s", question, words[0], invitesTenant)
			}
			scopes[words[3]] = true
		default:
			t.Errorf("question %q is neither giving a role in a tenant nor the invitation's own grant", question)
		}
	}
	if len(scopes) != 1 {
		t.Errorf("the questions %q name the tenants %v, want one for the whole list", asked, scopes)
	}
	for scope := range scopes {
		if scope == "" || scope == "alpha" || scope == string(madeTenant) {
			t.Errorf("the questions name the tenant %q, want one no row names", scope)
		}
	}
}

// TestManager_StartingRoles_theListAndTheInvitationAgree pins the list to the invitation's
// own rule: each role the engine holds is offered exactly when an invitation that names it
// as the starting role is taken from the same caller.
func TestManager_StartingRoles_theListAndTheInvitationAgree(t *testing.T) {
	t.Parallel()

	newInviter := func(t *testing.T) *Manager {
		t.Helper()

		return newTenantInviter(t, &fakeStore{usernames: map[impulse.UUID]string{userID: "dana"}}, &fakeMaker{seats: true},
			&fakeMail{id: invitationID}, &fakeGrants{noGive: []accesstypes.Role{"Keeper"}})
	}
	listed, err := newInviter(t).StartingRoles(asCaller(t.Context(), dana), invitesTenant)
	if err != nil {
		t.Fatalf("StartingRoles() error = %v", err)
	}
	var held []accesstypes.Role
	for _, scope := range []accesstypes.PolicyScope{everyScope, globalScope} {
		held = append(held, invitedTenantRoles[scope]...)
	}
	for _, role := range held {
		t.Run(string(role), func(t *testing.T) {
			t.Parallel()
			m := newInviter(t)

			err := inTransaction(t, func(ctx context.Context, txn resource.ReadWriteTransaction) error {
				_, err := m.InviteTenant(asCaller(ctx, dana), txn, &TenantInvitation{Email: "pat@example.com", TenantName: "Dawn", DefaultRole: ptr(string(role))}, nil)

				return err
			})

			offered := slices.ContainsFunc(listed, func(info access.RoleInfo) bool { return info.Name == role })
			if taken := err == nil; taken != offered {
				t.Errorf("the list offers %s = %v, and the invitation takes it = %v (error %v): want the two to agree", role, offered, taken, err)
			}
		})
	}
}

// TestManager_CheckInvitedTenant pins the check a send makes: the tenant is made as the
// acceptance will make it, armed with the request's caller and with no directory, in a
// transaction that is rolled back; the maker's refusal is the answer; and a call outside
// any request checks nothing.
func TestManager_CheckInvitedTenant(t *testing.T) {
	t.Parallel()

	inv := &TenantInvitation{Email: "pat@example.com", TenantName: "Dawn", Fields: json.RawMessage(`{"Name":"Dawn"}`), DirectoryOnly: true, DefaultRole: ptr("Reader")}
	client := resource.NewMockClient(stubTxn{}, nil, nil)

	t.Run("the caller's grants are asked through the record's own create, and nothing is committed", func(t *testing.T) {
		t.Parallel()

		maker := &fakeMaker{}
		m := newTenantInviter(t, &fakeStore{}, maker, &fakeMail{}, &fakeGrants{})
		if err := m.CheckInvitedTenant(asCaller(t.Context(), dana), client, inv); err != nil {
			t.Fatalf("CheckInvitedTenant() error = %v", err)
		}
		want := []string{`fields={"Name":"Dawn"} directory-only=false directory=/ role= armed as ` + string(dana) + ` source=the process CheckInvitedTenant`}
		if diff := cmp.Diff(want, maker.made); diff != "" {
			t.Errorf("the maker was asked (-want +got):\n%s", diff)
		}
		if maker.committed != 0 {
			t.Errorf("the check committed %d transaction(s), want none: it is rolled back", maker.committed)
		}
	})
	t.Run("what the record's create refuses the caller is refused", func(t *testing.T) {
		t.Parallel()

		m := newTenantInviter(t, &fakeStore{}, &fakeMaker{err: httpio.NewForbiddenMessage("no Create on the record")}, &fakeMail{}, &fakeGrants{})
		if err := m.CheckInvitedTenant(asCaller(t.Context(), dana), client, inv); !httpio.HasForbidden(err) {
			t.Fatalf("CheckInvitedTenant() error = %v, want the record's Forbidden", err)
		}
	})
	t.Run("a call outside any request is the application's own act", func(t *testing.T) {
		t.Parallel()

		maker := &fakeMaker{err: errStore}
		m := newTenantInviter(t, &fakeStore{}, maker, &fakeMail{}, &fakeGrants{})
		if err := m.CheckInvitedTenant(t.Context(), client, inv); err != nil || len(maker.made) != 0 {
			t.Fatalf("CheckInvitedTenant() error = %v, made = %v; want nothing asked", err, maker.made)
		}
	})
}

// tenantInvitation is an invitation that makes a tenant as a sign-in carries it.
func tenantInvitation(directoryOnly bool, method sessioninfo.AuthMethod, connection string) *sessioninfo.Invitation {
	return &sessioninfo.Invitation{
		ID: invitationID, Email: "pat@example.com", SignInMethod: method, SignInConnection: connection,
		NewTenant: &sessioninfo.NewTenant{Name: "Dawn", DirectoryOnly: directoryOnly, Details: json.RawMessage(`{"defaultRole":"Reader","fields":{"Name":"Dawn"}}`)},
	}
}

// personaInvitation is tenantInvitation accepted through a registration that declares
// seeded users, as the persona provider of the test environments does, under the generic
// OpenID Connect method.
func personaInvitation(directoryOnly bool) *sessioninfo.Invitation {
	inv := tenantInvitation(directoryOnly, sessioninfo.MethodOIDC, "persona")
	inv.SignInSeededUsers = true

	return inv
}

// TestManager_acceptTenantInvitation pins the acceptance of an invitation that makes a
// tenant: the tenant is made from the invitation's details, with the directory the
// person signed in through where it is an organization's and with none otherwise (a
// password, a personal account, a registration that declares seeded users), and
// the person is seated with the roles that administer a tenant; a directory-only
// invitation makes nothing without a directory; and whatever refuses, the maker or the
// membership, nothing is left written by the rules.
func TestManager_acceptTenantInvitation(t *testing.T) {
	t.Parallel()

	seat := "insert membership " + membershipText(ptr(access.NewMembershipKey(accesstypes.DomainPolicyScope(madeTenant), dana, "Keeper")))
	refusal := sessioninfo.NewLoginRefusal(sessioninfo.RefusedOrganizationHasTenant, httpio.NewConflictMessage("the organization already has a tenant here"))
	tests := []struct {
		name     string
		inv      *sessioninfo.Invitation
		maker    *fakeMaker
		opts     []Option
		holds    []access.MembershipKey
		wantMade []string
		wantErr  func(error) bool
		// wantWrites are the memberships buffered.
		wantWrites []string
	}{
		{
			name:       "through a Google Workspace: the tenant takes it as its directory, with the starting role",
			inv:        tenantInvitation(false, sessioninfo.MethodGoogle, "acme.example"),
			maker:      &fakeMaker{seats: true},
			wantMade:   []string{`fields={"Name":"Dawn"} directory-only=false directory=google/acme.example role=Reader trusted source=dana, through the process AcceptInvitation`},
			wantWrites: []string{seat},
		},
		{
			name:       "by password: the tenant has no directory",
			inv:        tenantInvitation(false, sessioninfo.MethodPassword, ""),
			maker:      &fakeMaker{seats: true},
			wantMade:   []string{`fields={"Name":"Dawn"} directory-only=false directory=/ role=Reader trusted source=dana, through the process AcceptInvitation`},
			wantWrites: []string{seat},
		},
		{
			name:       "with a personal Google account: the tenant has no directory",
			inv:        tenantInvitation(false, sessioninfo.MethodGoogle, signin.GoogleAnyAccountConnection),
			maker:      &fakeMaker{seats: true},
			wantMade:   []string{`fields={"Name":"Dawn"} directory-only=false directory=/ role=Reader trusted source=dana, through the process AcceptInvitation`},
			wantWrites: []string{seat},
		},
		{
			name:       "directory only, through an organization's directory: made directory only with its directory",
			inv:        tenantInvitation(true, sessioninfo.MethodAzure, "9a2c1d0e-0000-4000-8000-000000000001"),
			maker:      &fakeMaker{seats: true, directoryOnly: true},
			wantMade:   []string{`fields={"Name":"Dawn"} directory-only=true directory=azure/9a2c1d0e-0000-4000-8000-000000000001 role=Reader trusted source=dana, through the process AcceptInvitation`},
			wantWrites: []string{seat},
		},
		{
			name:  "directory only, by password: refused, and nothing is made",
			inv:   tenantInvitation(true, sessioninfo.MethodPassword, ""),
			maker: &fakeMaker{seats: true, directoryOnly: true},
			wantErr: func(err error) bool {
				return sessioninfo.LoginRefusalCodeOf(err) == sessioninfo.RefusedOrganizationAccountRequired
			},
		},
		{
			name:       "through a registration that declares seeded users: the tenant has no directory, as by password",
			inv:        personaInvitation(false),
			maker:      &fakeMaker{seats: true},
			wantMade:   []string{`fields={"Name":"Dawn"} directory-only=false directory=/ role=Reader trusted source=dana, through the process AcceptInvitation`},
			wantWrites: []string{seat},
		},
		{
			name:  "directory only, through a registration that declares seeded users: refused as by password, and nothing is made",
			inv:   personaInvitation(true),
			maker: &fakeMaker{seats: true, directoryOnly: true},
			wantErr: func(err error) bool {
				return sessioninfo.LoginRefusalCodeOf(err) == sessioninfo.RefusedOrganizationAccountRequired
			},
		},
		{
			name:       "through an organization's own provider, whose registration declares no seeded users: the tenant takes it as its directory",
			inv:        tenantInvitation(false, sessioninfo.MethodOIDC, "harbor"),
			maker:      &fakeMaker{seats: true},
			wantMade:   []string{`fields={"Name":"Dawn"} directory-only=false directory=oidc/harbor role=Reader trusted source=dana, through the process AcceptInvitation`},
			wantWrites: []string{seat},
		},
		{
			name:     "a directory another tenant has: the maker's refusal is the sign-in's, and nobody is seated",
			inv:      tenantInvitation(false, sessioninfo.MethodGoogle, "acme.example"),
			maker:    &fakeMaker{seats: true, err: refusal},
			wantMade: []string{`fields={"Name":"Dawn"} directory-only=false directory=google/acme.example role=Reader trusted source=dana, through the process AcceptInvitation`},
			wantErr: func(err error) bool {
				return sessioninfo.LoginRefusalCodeOf(err) == sessioninfo.RefusedOrganizationHasTenant
			},
		},
		{
			name:     "where a person belongs to one tenant, a person of another tenant is refused and told no more",
			inv:      tenantInvitation(false, sessioninfo.MethodPassword, ""),
			maker:    &fakeMaker{seats: true},
			opts:     []Option{WithOneTenantPerPerson()},
			holds:    []access.MembershipKey{access.NewMembershipKey(alphaScope, dana, "Reader")},
			wantMade: []string{`fields={"Name":"Dawn"} directory-only=false directory=/ role=Reader trusted source=dana, through the process AcceptInvitation`},
			wantErr: func(err error) bool {
				return sessioninfo.LoginRefusalCodeOf(err) == sessioninfo.RefusedOtherTenant && !strings.Contains(httpio.Message(err), "alpha")
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			store := &fakeStore{usernames: map[impulse.UUID]string{userID: "dana"}, memberships: map[access.MembershipKey]bool{}}
			for _, key := range tt.holds {
				store.memberships[key] = true
			}
			m := newTenantInviter(t, store, tt.maker, &fakeMail{}, &fakeGrants{}, tt.opts...)

			var domain accesstypes.Domain
			err := inTransaction(t, func(ctx context.Context, txn resource.ReadWriteTransaction) error {
				var err error
				domain, _, err = m.acceptTenantInvitation(ctx, txn, userID, "dana", tt.inv)

				return err
			})
			switch {
			case tt.wantErr != nil:
				if err == nil || !tt.wantErr(err) {
					t.Fatalf("acceptTenantInvitation() error = %v, want the refusal", err)
				}
			case err != nil:
				t.Fatalf("acceptTenantInvitation() error = %v", err)
			case domain != madeTenant:
				t.Errorf("acceptTenantInvitation() = %q, want the tenant the maker made", domain)
			}
			wantSaid := ""
			if tt.wantErr == nil {
				wantSaid = string(madeTenant)
			}
			if tt.inv.MadeTenantID != wantSaid {
				t.Errorf("the invitation's MadeTenantID = %q, want %q: the acceptance tells the session library the tenant it made, and names none when it made none", tt.inv.MadeTenantID, wantSaid)
			}
			if diff := cmp.Diff(tt.wantMade, tt.maker.made); diff != "" {
				t.Errorf("the maker was asked (-want +got):\n%s", diff)
			}
			// The tenant's rows are recorded as made by the person who accepted, through the
			// process AcceptInvitation, and name no session.
			want := eventsource.AccountProcessEvent(t.Context(), actor.NewAccount(userID, "dana"), "AcceptInvitation")
			for _, source := range tt.maker.sources {
				if source != want {
					t.Errorf("the tenant's source = %q, want %q", source, want)
				}
			}
			if diff := cmp.Diff(tt.wantWrites, store.writes); diff != "" {
				t.Errorf("writes mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestManager_InvitationAccepted_makesATenant pins that the session library's hook hands
// an invitation that makes a tenant to its own acceptance, and gives no role by name.
func TestManager_InvitationAccepted_makesATenant(t *testing.T) {
	t.Parallel()

	maker := &fakeMaker{err: errStore}
	m := newTenantInviter(t, &fakeStore{}, maker, &fakeMail{}, &fakeGrants{})
	_, err := m.InvitationAccepted("Staff")(t.Context(), new(spanner.ReadWriteTransaction), userID, "dana", tenantInvitation(false, sessioninfo.MethodPassword, ""))
	if !errors.Is(err, errStore) || len(maker.made) != 1 {
		t.Fatalf("InvitationAccepted() error = %v, made = %v; want the maker asked once and its failure answered", err, maker.made)
	}
}

// TestManager_InvitedTenants pins the list staff read and the withdrawal: the
// invitations that make a tenant and still stand, each with its details read out of the
// row, an expired one left out, and a withdrawal that holds to these invitations alone.
func TestManager_InvitedTenants(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
	standing := mustUUID("55555555-5555-4555-8555-555555555555")
	expired := mustUUID("66666666-6666-4666-8666-666666666666")
	document := `{"name":"Dawn","directoryOnly":true,"details":{"defaultRole":"Reader","fields":{"Name":"Dawn"}}}`
	newStore := func() *fakeStore {
		return &fakeStore{invited: []InvitedTenantRow{
			{ID: standing, Email: "pat@example.com", Name: "Pat", NewTenant: document, CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)},
			{ID: expired, Email: "lee@example.com", NewTenant: document, CreatedAt: now.Add(-48 * time.Hour), ExpiresAt: now.Add(-time.Hour)},
		}}
	}
	build := func(store *fakeStore) *Manager {
		m := newTenantInviter(t, store, &fakeMaker{}, &fakeMail{}, &fakeGrants{})
		m.now = func() time.Time {
			return now
		}

		return m
	}

	t.Run("the standing invitations, each with its details", func(t *testing.T) {
		t.Parallel()

		got, err := build(newStore()).InvitedTenants(t.Context(), stubTxn{})
		if err != nil {
			t.Fatalf("InvitedTenants() error = %v", err)
		}
		want := []*InvitedTenant{{
			ID: standing, Email: "pat@example.com", Name: "Pat", TenantName: "Dawn", DirectoryOnly: true, DefaultRole: "Reader",
			Fields: json.RawMessage(`{"Name":"Dawn"}`), CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour),
		}}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("InvitedTenants() mismatch (-want +got):\n%s", diff)
		}
	})
	t.Run("a standing one is withdrawn", func(t *testing.T) {
		t.Parallel()

		store := newStore()
		m := build(store)
		if err := inTransaction(t, func(ctx context.Context, txn resource.ReadWriteTransaction) error {
			return m.WithdrawTenantInvitation(ctx, txn, standing)
		}); err != nil {
			t.Fatalf("WithdrawTenantInvitation() error = %v", err)
		}
		if diff := cmp.Diff([]string{"consume mail link " + standing.String()}, store.writes); diff != "" {
			t.Errorf("writes mismatch (-want +got):\n%s", diff)
		}
		wantInvitationRow(t, store, auditlog.ActInvitationWithdrawn, standing)
	})
	for name, id := range map[string]impulse.UUID{"one that has expired": expired, "an invitation of another kind": invitationID} {
		t.Run(name+" is not found, and nothing is written", func(t *testing.T) {
			t.Parallel()

			store := newStore()
			m := build(store)
			err := inTransaction(t, func(ctx context.Context, txn resource.ReadWriteTransaction) error {
				return m.WithdrawTenantInvitation(ctx, txn, id)
			})
			if !httpio.HasNotFound(err) || len(store.writes) != 0 {
				t.Fatalf("WithdrawTenantInvitation() error = %v, writes = %v; want NotFound and nothing written", err, store.writes)
			}
			wantInvitationRow(t, store, auditlog.ActInvitationWithdrawn, id)
		})
	}
}
