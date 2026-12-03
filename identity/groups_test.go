package identity

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-playground/errors/v5"
	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/httpio"
	"github.com/impulseframework/impulse/resource"
	"github.com/impulseframework/impulse/session/sessioninfo"
)

// fakeGroupTables are the group tables of the fake store: the committed groups by id,
// the people in each and the roles each holds. The zero value holds none.
type fakeGroupTables struct {
	groups       map[impulse.UUID]*Group
	groupMembers map[access.GroupMemberKey]bool
	groupRoles   map[access.GroupRoleKey]bool
	// nextGroupID is the id InsertGroup answers.
	nextGroupID impulse.UUID
	// groupLeft is what DeleteGroup answers one remove deleted, nil for a delete that
	// took everything, and groupRoom the room each of its calls was handed (leaving), in
	// order.
	groupLeft *resource.DeleteLeft
	groupRoom []int
	// The periods of the committed rows that carry one (periods_test.go): a
	// membership's, a place's in a group and a group's role's.
	membershipPeriods map[access.MembershipKey]accesstypes.Period
	placePeriods      map[access.GroupMemberKey]accesstypes.Period
	rolePeriods       map[access.GroupRoleKey]accesstypes.Period
	// membershipReasons are the reasons of the committed memberships given with one
	// (reasons_test.go).
	membershipReasons map[access.MembershipKey]string
	// tenantPeople are the people of each tenant: the rows of the tenant's own list of
	// the auth's people.
	tenantPeople map[accesstypes.Domain][]impulse.UUID
	// databaseNow is the database's clock, which says what has ended; the wall clock
	// when nil.
	databaseNow func() time.Time
}

func groupRoleText(key *access.GroupRoleKey) string {
	return string(key.Group) + " " + key.Kind + "/" + key.Domain + " " + string(key.Role)
}

func (f *fakeStore) InsertGroup(_ context.Context, _ resource.ReadWriteTransaction, group *access.GroupRow) (impulse.UUID, error) {
	if err := f.fail("InsertGroup"); err != nil {
		return impulse.NilUUID, err
	}
	f.writes = append(f.writes, "insert group "+group.Kind+"/"+group.Domain+" "+group.Name+": "+group.Description)

	return f.nextGroupID, nil
}

func (f *fakeStore) Group(_ context.Context, _ resource.ReadWriteTransaction, id impulse.UUID) (*Group, bool, error) {
	if err := f.fail("Group"); err != nil {
		return nil, false, err
	}
	group, found := f.groups[id]

	return group, found, nil
}

func (f *fakeStore) GroupNamed(_ context.Context, _ resource.ReadWriteTransaction, place *access.GroupRow) (bool, error) {
	if err := f.fail("GroupNamed"); err != nil {
		return false, err
	}
	for _, group := range f.groups {
		if group.Kind == place.Kind && group.Axis == place.Axis && group.Domain == place.Domain && group.Name == place.Name {
			return true, nil
		}
	}

	return false, nil
}

func (f *fakeStore) DescribeGroup(_ context.Context, _ resource.ReadWriteTransaction, id impulse.UUID, description string) error {
	if err := f.fail("DescribeGroup"); err != nil {
		return err
	}
	f.writes = append(f.writes, "describe group "+id.String()+": "+description)

	return nil
}

// fakeGroupQuestion is the question the fake store's delete of a group answers where it
// is not told to take what is under the group, as the delete patch does (428).
const fakeGroupQuestion = "Delete this group and everything under it. This can't be undone."

// DeleteGroup buffers the group's delete as the generated store does: told
// everythingUnder, the delete takes the group's members and roles with it, and not told,
// a group with either is asked about (428) and nothing is written. What one remove deleted is
// f.groupLeft. It notes the room it is handed (groupRoom).
func (f *fakeStore) DeleteGroup(_ context.Context, _ resource.ReadWriteTransaction, id impulse.UUID, everythingUnder bool, leaving int) (*resource.DeleteLeft, error) {
	if err := f.fail("DeleteGroup"); err != nil {
		return nil, err
	}
	f.groupRoom = append(f.groupRoom, leaving)
	if everythingUnder {
		f.writes = append(f.writes, "delete group "+id.String()+" with everything under it")

		return f.groupLeft, nil
	}
	for key, in := range f.groupMembers {
		if in && key.Group == GroupID(id) {
			return nil, httpio.NewPreconditionRequiredMessage(fakeGroupQuestion)
		}
	}
	for key, held := range f.groupRoles {
		if held && key.Group == GroupID(id) {
			return nil, httpio.NewPreconditionRequiredMessage(fakeGroupQuestion)
		}
	}
	f.writes = append(f.writes, "delete group "+id.String())

	return nil, nil
}

// DeleteGroupWithTenant buffers the delete of a group that goes with its tenant as the
// generated store does: its members and roles with it, and nothing of the application's.
// The write it records says which of the two deletes was called. What one remove deleted is
// f.groupLeft.
func (f *fakeStore) DeleteGroupWithTenant(_ context.Context, _ resource.ReadWriteTransaction, id impulse.UUID) (*resource.DeleteLeft, error) {
	if err := f.fail("DeleteGroupWithTenant"); err != nil {
		return nil, err
	}
	f.writes = append(f.writes, "delete group "+id.String()+" with its tenant")

	return f.groupLeft, nil
}

func (f *fakeStore) TenantGroups(_ context.Context, _ resource.ReadWriteTransaction, domain accesstypes.Domain) ([]impulse.UUID, error) {
	if err := f.fail("TenantGroups"); err != nil {
		return nil, err
	}
	var ids []impulse.UUID
	for id, group := range f.groups {
		if group.Kind == "domain" && group.Domain == string(domain) {
			ids = append(ids, id)
		}
	}
	slices.SortFunc(ids, func(a, b impulse.UUID) int { return strings.Compare(a.String(), b.String()) })

	return ids, nil
}

func (f *fakeStore) GroupMembers(_ context.Context, _ resource.ReadWriteTransaction, id impulse.UUID) ([]accesstypes.User, error) {
	if err := f.fail("GroupMembers"); err != nil {
		return nil, err
	}
	var users []accesstypes.User
	for key, in := range f.groupMembers {
		if in && key.Group == GroupID(id) {
			users = append(users, key.User)
		}
	}
	slices.Sort(users)

	return users, nil
}

func (f *fakeStore) HasGroupMember(_ context.Context, _ resource.ReadWriteTransaction, key *access.GroupMemberKey) (bool, error) {
	if err := f.fail("HasGroupMember"); err != nil {
		return false, err
	}

	return f.groupMembers[*key], nil
}

func (f *fakeStore) InsertGroupMember(_ context.Context, _ resource.ReadWriteTransaction, key *access.GroupMemberKey) (bool, error) {
	if err := f.fail("InsertGroupMember"); err != nil {
		return false, err
	}
	if f.groupMembers[*key] {
		return false, nil
	}
	f.writes = append(f.writes, "insert group member "+string(key.Group)+" "+string(key.User))

	return true, nil
}

func (f *fakeStore) DeleteGroupMember(_ context.Context, _ resource.ReadWriteTransaction, key *access.GroupMemberKey) error {
	if err := f.fail("DeleteGroupMember"); err != nil {
		return err
	}
	f.writes = append(f.writes, "delete group member "+string(key.Group)+" "+string(key.User))

	return nil
}

func (f *fakeStore) UserGroups(_ context.Context, _ resource.ReadWriteTransaction, userID impulse.UUID) ([]GroupPlace, error) {
	if err := f.fail("UserGroups"); err != nil {
		return nil, err
	}
	var places []GroupPlace
	for id, group := range f.groups {
		if f.groupMembers[access.GroupMemberKey{Group: GroupID(id), User: User(userID)}] {
			places = append(places, GroupPlace{ID: id, Kind: group.Kind, Axis: group.Axis, Domain: group.Domain})
		}
	}
	slices.SortFunc(places, func(a, b GroupPlace) int { return strings.Compare(a.ID.String(), b.ID.String()) })

	return places, nil
}

// GroupMembersHoldings answers, for each person in the group, what the fake's
// Memberships, UserGroups and UserPeriods hold for them, with no reasons, read off the
// maps in one call.
func (f *fakeStore) GroupMembersHoldings(_ context.Context, _ resource.ReadWriteTransaction, id impulse.UUID) (map[accesstypes.User]*MemberHoldings, error) {
	if err := f.fail("GroupMembersHoldings"); err != nil {
		return nil, err
	}
	holdings := map[accesstypes.User]*MemberHoldings{}
	for member, in := range f.groupMembers {
		if !in || member.Group != GroupID(id) {
			continue
		}
		held := &MemberHoldings{
			Memberships: nil,
			Places:      nil,
			Periods: &UserPeriods{
				Memberships: map[access.MembershipKey]accesstypes.Period{},
				Places:      map[access.GroupMemberKey]accesstypes.Period{},
				Reasons:     nil,
			},
		}
		for key, own := range f.memberships {
			if own && key.User == member.User {
				held.Memberships = append(held.Memberships, key)
				held.Periods.Memberships[key] = f.membershipPeriods[key]
			}
		}
		for groupID, group := range f.groups {
			place := access.GroupMemberKey{Group: GroupID(groupID), User: member.User}
			if f.groupMembers[place] {
				held.Places = append(held.Places, GroupPlace{ID: groupID, Kind: group.Kind, Axis: group.Axis, Domain: group.Domain})
				held.Periods.Places[place] = f.placePeriods[place]
			}
		}
		slices.SortFunc(held.Memberships, func(a, b access.MembershipKey) int { return strings.Compare(membershipText(&a), membershipText(&b)) })
		slices.SortFunc(held.Places, func(a, b GroupPlace) int { return strings.Compare(a.ID.String(), b.ID.String()) })
		holdings[member.User] = held
	}

	return holdings, nil
}

func (f *fakeStore) GroupRoles(_ context.Context, _ resource.ReadWriteTransaction, id impulse.UUID) ([]access.GroupRoleKey, error) {
	if err := f.fail("GroupRoles"); err != nil {
		return nil, err
	}
	var keys []access.GroupRoleKey
	for key, held := range f.groupRoles {
		if held && key.Group == GroupID(id) {
			keys = append(keys, key)
		}
	}
	slices.SortFunc(keys, func(a, b access.GroupRoleKey) int { return strings.Compare(groupRoleText(&a), groupRoleText(&b)) })

	return keys, nil
}

func (f *fakeStore) HasGroupRole(_ context.Context, _ resource.ReadWriteTransaction, key *access.GroupRoleKey) (bool, error) {
	if err := f.fail("HasGroupRole"); err != nil {
		return false, err
	}

	return f.groupRoles[*key], nil
}

func (f *fakeStore) InsertGroupRole(_ context.Context, _ resource.ReadWriteTransaction, key *access.GroupRoleKey) (bool, error) {
	if err := f.fail("InsertGroupRole"); err != nil {
		return false, err
	}
	if f.groupRoles[*key] {
		return false, nil
	}
	f.writes = append(f.writes, "insert group role "+groupRoleText(key))

	return true, nil
}

func (f *fakeStore) DeleteGroupRole(_ context.Context, _ resource.ReadWriteTransaction, key *access.GroupRoleKey) error {
	if err := f.fail("DeleteGroupRole"); err != nil {
		return err
	}
	f.writes = append(f.writes, "delete group role "+groupRoleText(key))

	return nil
}

func (f *fakeStore) TenantGroupRoles(_ context.Context, _ resource.ReadWriteTransaction, domain accesstypes.Domain) ([]access.GroupRoleKey, error) {
	if err := f.fail("TenantGroupRoles"); err != nil {
		return nil, err
	}
	var keys []access.GroupRoleKey
	for key, held := range f.groupRoles {
		if held && key.Kind == "domain" && key.Domain == string(domain) {
			keys = append(keys, key)
		}
	}
	slices.SortFunc(keys, func(a, b access.GroupRoleKey) int { return strings.Compare(groupRoleText(&a), groupRoleText(&b)) })

	return keys, nil
}

func (f *fakeStore) GroupsHolding(_ context.Context, _ resource.ReadWriteTransaction, key *access.RoleKey) ([]impulse.UUID, error) {
	if err := f.fail("GroupsHolding"); err != nil {
		return nil, err
	}
	var ids []impulse.UUID
	for held, is := range f.groupRoles {
		if is && held.Kind == key.Kind && held.Axis == key.Axis && held.Domain == key.Domain && held.Role == key.Role {
			ids = append(ids, mustUUID(string(held.Group)))
		}
	}
	slices.SortFunc(ids, func(a, b impulse.UUID) int { return strings.Compare(a.String(), b.String()) })

	return ids, nil
}

func (f *fakeStore) TenantPerson(_ context.Context, _ resource.ReadWriteTransaction, domain accesstypes.Domain, userID impulse.UUID) (bool, error) {
	if err := f.fail("TenantPerson"); err != nil {
		return false, err
	}

	return slices.Contains(f.tenantPeople[domain], userID), nil
}

// GroupRole answers the rule on a group's role as the library does: the Super
// Administrator role refused, a tenant's group held to its tenant, and the role one the
// role file or the roles table holds there.
func (u *fakeUserManager) GroupRole(ctx context.Context, group accesstypes.Group, kept, scope accesstypes.PolicyScope, role accesstypes.Role, held access.RoleReader) (access.GroupRoleKey, error) {
	if role == accesstypes.SuperAdministrator {
		return access.GroupRoleKey{}, httpio.NewBadRequestMessage("The Super administrator role is given to a person, never to a group. Only a super administrator makes another, one person at a time.")
	}
	if _, inTenant := kept.Domain(); inTenant && scope != kept {
		return access.GroupRoleKey{}, httpio.NewBadRequestMessage("A group kept in one tenant holds roles in that tenant alone. Give the role there, or give it to a group kept for the whole application.")
	}
	key := access.NewGroupRoleKey(group, scope, role)
	if !slices.Contains(u.engine.roles[scope], role) {
		custom, err := held(ctx, access.RoleKey{Kind: key.Kind, Axis: key.Axis, Domain: key.Domain, Role: role})
		if err != nil {
			return access.GroupRoleKey{}, err
		}
		if !custom {
			return access.GroupRoleKey{}, httpio.NewNotFoundMessageWithError(errors.Newf("role %q does not exist", role), "The role "+roleInWords(role)+" does not exist.")
		}
	}

	return key, nil
}

var (
	// nightID is a group kept in alpha, staffID one kept for the whole application, and
	// dayID one kept in beta; newGroupID is the id a created group takes.
	nightID    = mustUUID("0190b000-0000-7000-8000-000000000001")
	staffID    = mustUUID("0190b000-0000-7000-8000-000000000002")
	dayID      = mustUUID("0190b000-0000-7000-8000-000000000003")
	newGroupID = mustUUID("0190b000-0000-7000-8000-000000000009")
)

// groupStore is a fake store holding the three groups, with dana an account of the auth.
func groupStore() *fakeStore {
	return &fakeStore{
		memberships: map[access.MembershipKey]bool{},
		roles:       map[access.RoleKey]bool{},
		usernames:   map[impulse.UUID]string{userID: "dana", otherUser: "gale"},
		fakeGroupTables: fakeGroupTables{
			groups: map[impulse.UUID]*Group{
				nightID: {Kind: "domain", Domain: "alpha", Name: "Night shift"},
				staffID: {Kind: "global", Name: "Staff"},
				dayID:   {Kind: "domain", Domain: "beta", Name: "Day shift"},
			},
			groupMembers: map[access.GroupMemberKey]bool{},
			groupRoles:   map[access.GroupRoleKey]bool{},
			nextGroupID:  newGroupID,
		},
	}
}

func memberKey(group, user impulse.UUID) access.GroupMemberKey {
	return access.GroupMemberKey{Group: GroupID(group), User: User(user)}
}

// TestManager_CreateGroup pins a group's creation: the permission store's rules on where
// it is kept and what it is called, a name taken where it is kept refused, the row
// buffered, and nobody's permissions changed by it.
func TestManager_CreateGroup(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		scope       accesstypes.PolicyScope
		group       string
		description string
		wantErr     func(error) bool
		wantWrites  []string
	}{
		{
			name:  "a group kept in a tenant",
			scope: alphaScope, group: " Dispatch ", description: "Who sends the crews out.",
			wantWrites: []string{"insert group domain/alpha Dispatch: Who sends the crews out."},
		},
		{
			name:  "a group kept for the whole application",
			scope: globalScope, group: "Support", description: "The support desk.",
			wantWrites: []string{"insert group global/ Support: The support desk."},
		},
		{
			name:  "the name of a group kept in another tenant is free",
			scope: alphaScope, group: "Day shift", description: "Alpha's own.",
			wantWrites: []string{"insert group domain/alpha Day shift: Alpha's own."},
		},
		{name: "a name taken where the group is kept", scope: alphaScope, group: "Night shift", description: "Again.", wantErr: httpio.HasConflict},
		{name: "kept in every tenant", scope: everyScope, group: "Everyone", description: "Everybody.", wantErr: httpio.HasBadRequest},
		{name: "no name", scope: globalScope, group: " ", description: "Nobody.", wantErr: httpio.HasBadRequest},
		{name: "no description", scope: globalScope, group: "Support", description: "", wantErr: httpio.HasBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			store := groupStore()
			m, engine := newManager(t, store, engineRoles)

			var id impulse.UUID
			err := inTransaction(t, func(ctx context.Context, txn resource.ReadWriteTransaction) error {
				var err error
				id, err = m.CreateGroup(ctx, txn, tt.scope, tt.group, tt.description)

				return err
			})
			if tt.wantErr != nil {
				if err == nil || !tt.wantErr(err) {
					t.Fatalf("CreateGroup() error = %v, want the refusal", err)
				}
			} else if err != nil || id != newGroupID {
				t.Fatalf("CreateGroup() = (%s, %v), want the new group's id", id, err)
			}
			if diff := cmp.Diff(tt.wantWrites, store.writes); diff != "" {
				t.Errorf("buffered writes (-want +got):\n%s", diff)
			}
			if engine.changed != 0 {
				t.Errorf("the engine was told %d time(s): an empty group changes nobody's permissions", engine.changed)
			}
		})
	}
}

// TestManager_DeleteGroup pins a group's delete: one call of the store's delete, which
// takes the group's members and roles where it is told to and otherwise asks first
// (428), with no member or role deleted by hand, whatever their periods, and the engine
// told once the transaction has committed. Each role and each member whose period has
// not ended is asked what its own removal asks before the store is called, so a delete
// that would take a tenant's last administrator is refused in the words of a role taken
// from a group, and one whose role there has an end goes. What one remove deleted is
// answered, and nobody is mailed.
func TestManager_DeleteGroup(t *testing.T) {
	t.Parallel()

	ended, upcoming, current := periodFixtures()
	reader := access.NewGroupRoleKey(GroupID(nightID), alphaScope, "Reader")
	warden := access.NewGroupRoleKey(GroupID(nightID), alphaScope, "Warden")
	danaSteward := access.NewMembershipKey(globalScope, dana, "Steward")
	tests := []struct {
		name            string
		group           impulse.UUID
		everythingUnder bool
		caller          accesstypes.User
		held            []access.MembershipKey
		places          map[access.GroupMemberKey]accesstypes.Period
		roles           map[access.GroupRoleKey]accesstypes.Period
		left            *resource.DeleteLeft
		wantErr         func(error) bool
		wantSays        string
		wantWrites      []string
		wantChanged     int
	}{
		{
			name:  "a group with two members and two roles, one place ended and one role not begun, goes in one delete that takes them",
			group: nightID, everythingUnder: true,
			places:     map[access.GroupMemberKey]accesstypes.Period{memberKey(nightID, userID): ended, memberKey(nightID, otherUser): {}},
			roles:      map[access.GroupRoleKey]accesstypes.Period{reader: upcoming, warden: {}},
			wantWrites: []string{"delete group " + nightID.String() + " with everything under it"}, wantChanged: 1,
		},
		{
			name:    "without everythingUnder the store's question passes through",
			group:   nightID,
			places:  map[access.GroupMemberKey]accesstypes.Period{memberKey(nightID, userID): {}},
			roles:   map[access.GroupRoleKey]accesstypes.Period{reader: {}},
			wantErr: httpio.HasPreconditionRequired, wantSays: fakeGroupQuestion,
		},
		{name: "an empty group is deleted at once", group: nightID, wantWrites: []string{"delete group " + nightID.String()}, wantChanged: 1},
		{
			name:  "what one remove deleted is answered",
			group: nightID, everythingUnder: true, left: &resource.DeleteLeft{Deleted: 6800},
			places:     map[access.GroupMemberKey]accesstypes.Period{memberKey(nightID, userID): {}},
			wantWrites: []string{"delete group " + nightID.String() + " with everything under it"}, wantChanged: 1,
		},
		{
			name:  "a delete that would take the tenant's last administrator is refused as taking the role from the group is",
			group: nightID, everythingUnder: true, caller: dana, held: []access.MembershipKey{danaSteward},
			places:  map[access.GroupMemberKey]accesstypes.Period{memberKey(nightID, userID): {}, memberKey(nightID, otherUser): {}},
			roles:   map[access.GroupRoleKey]accesstypes.Period{warden: {}},
			wantErr: httpio.HasForbidden, wantSays: "You are the last administrator of this tenant. Give another person the role before you take it from the group that gives you yours.",
		},
		{
			name:  "a delete by the tenant's last administrator goes where the group's role there has an end",
			group: nightID, everythingUnder: true, caller: dana, held: []access.MembershipKey{danaSteward},
			places:     map[access.GroupMemberKey]accesstypes.Period{memberKey(nightID, userID): {}, memberKey(nightID, otherUser): {}},
			roles:      map[access.GroupRoleKey]accesstypes.Period{warden: current},
			wantWrites: []string{"delete group " + nightID.String() + " with everything under it"}, wantChanged: 1,
		},
		{name: "a group that does not exist", group: newGroupID, everythingUnder: true, wantErr: httpio.HasNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			store := groupStore()
			store.groupLeft = tt.left
			for _, key := range tt.held {
				store.memberships[key] = true
			}
			store.placePeriods = map[access.GroupMemberKey]accesstypes.Period{}
			for key, period := range tt.places {
				store.groupMembers[key], store.placePeriods[key] = true, period
			}
			store.rolePeriods = map[access.GroupRoleKey]accesstypes.Period{}
			for key, period := range tt.roles {
				store.groupRoles[key], store.rolePeriods[key] = true, period
			}
			mail := &fakeMail{}
			engine := &fakeEngine{roles: engineRoles}
			m, err := New(managedAuth, store, engine, fakeSessions{mail: mail}, administrators, WithRoleGrants(&fakeGrants{}))
			if err != nil {
				t.Fatalf("New() error = %v", err)
			}

			var left *resource.DeleteLeft
			err = inTransaction(t, func(ctx context.Context, txn resource.ReadWriteTransaction) error {
				if tt.caller != "" {
					ctx = asCallerThrough(ctx, managedAuth, tt.caller)
				}
				var err error
				left, err = m.DeleteGroup(ctx, txn, tt.group, tt.everythingUnder)

				return err
			})
			if tt.wantErr != nil {
				if err == nil || !tt.wantErr(err) || !strings.Contains(err.Error(), tt.wantSays) {
					t.Fatalf("DeleteGroup() error = %v, want the refusal saying %q", err, tt.wantSays)
				}
			} else if err != nil {
				t.Fatalf("DeleteGroup() error = %v", err)
			}
			if diff := cmp.Diff(tt.left, left); diff != "" {
				t.Errorf("DeleteGroup() left (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantWrites, store.writes); diff != "" {
				t.Errorf("buffered writes (-want +got):\n%s", diff)
			}
			if engine.changed != tt.wantChanged {
				t.Errorf("the engine was told %d time(s), want %d", engine.changed, tt.wantChanged)
			}
			if len(mail.asked) != 0 {
				t.Errorf("mail asked %v, want nobody mailed", mail.asked)
			}
		})
	}
}

// TestManager_DeleteGroup_readsTheGroupOnce pins what a group's delete reads, made by a
// request of a caller who is not in the group: the group, its roles, its members and
// their periods once for the whole call, however many members and roles it has, and
// nothing a person holds where the rule of one tenant per person asks nothing of the
// group. The delete answers what it answers where the group is read again for each.
func TestManager_DeleteGroup_readsTheGroupOnce(t *testing.T) {
	t.Parallel()

	reader := access.NewGroupRoleKey(GroupID(nightID), alphaScope, "Reader")
	warden := access.NewGroupRoleKey(GroupID(nightID), alphaScope, "Warden")
	clerk := access.NewGroupRoleKey(GroupID(nightID), alphaScope, "Clerk")
	// people are the members of the cases: dana's account and accounts made for the test,
	// never erin's, who asks.
	people := []impulse.UUID{
		userID,
		mustUUID("0190d000-0000-7000-8000-000000000001"),
		mustUUID("0190d000-0000-7000-8000-000000000002"),
		mustUUID("0190d000-0000-7000-8000-000000000003"),
		mustUUID("0190d000-0000-7000-8000-000000000004"),
		mustUUID("0190d000-0000-7000-8000-000000000005"),
	}
	tests := []struct {
		name            string
		group           impulse.UUID
		members         []impulse.UUID
		roles           []access.GroupRoleKey
		opts            []Option
		everythingUnder bool
	}{
		{name: "three members and two roles, asked first", group: nightID, members: people[:3], roles: []access.GroupRoleKey{reader, warden}},
		{name: "six members and three roles, asked first", group: nightID, members: people, roles: []access.GroupRoleKey{reader, warden, clerk}},
		{
			name:  "three members and two roles, taken with everything under the group",
			group: nightID, members: people[:3], roles: []access.GroupRoleKey{reader, warden}, everythingUnder: true,
		},
		{
			name:  "a group kept in a tenant, where a person belongs to one tenant",
			group: nightID, members: people[:3], roles: []access.GroupRoleKey{reader, warden}, opts: []Option{WithOneTenantPerPerson()},
		},
		{name: "a group kept for the whole application, where a person may hold roles in several tenants", group: staffID, members: people[:3]},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			store := groupStore()
			store.asked = map[string]int{}
			for _, member := range tt.members {
				store.groupMembers[memberKey(tt.group, member)] = true
			}
			for _, role := range tt.roles {
				store.groupRoles[role] = true
			}
			opts := append([]Option{WithRoleGrants(&fakeGrants{})}, tt.opts...)
			m, _ := newManager(t, store, engineRoles, opts...)

			err := inTransaction(t, func(ctx context.Context, txn resource.ReadWriteTransaction) error {
				_, err := m.DeleteGroup(asCallerThrough(ctx, managedAuth, erin), txn, tt.group, tt.everythingUnder)

				return err
			})
			var wantWrites []string
			if tt.everythingUnder {
				if err != nil {
					t.Fatalf("DeleteGroup() error = %v", err)
				}
				wantWrites = []string{"delete group " + tt.group.String() + " with everything under it"}
			} else if err == nil || !httpio.HasPreconditionRequired(err) || !strings.Contains(err.Error(), fakeGroupQuestion) {
				t.Fatalf("DeleteGroup() error = %v, want the store's question", err)
			}
			if diff := cmp.Diff(wantWrites, store.writes); diff != "" {
				t.Errorf("buffered writes (-want +got):\n%s", diff)
			}
			for _, call := range []string{"Group", "GroupRoles", "GroupMembers", "GroupPeriods"} {
				if store.asked[call] != 1 {
					t.Errorf("the store's %s was asked %d time(s), want once", call, store.asked[call])
				}
			}
			for _, call := range []string{"Memberships", "UserGroups", "UserPeriods", "RecordMemberships", "GroupMembersHoldings"} {
				if store.asked[call] != 0 {
					t.Errorf("the store's %s was asked %d time(s), want never", call, store.asked[call])
				}
			}
		})
	}
}

// TestManager_DeleteGroup_leavesRoom pins the room a group's delete hands the store: what
// the row of the group's removal costs as the rule records it (auditRecordMutations), the
// same in a remove that leaves rows and in the one that takes the group, and the row
// recorded when the group goes is that row.
func TestManager_DeleteGroup_leavesRoom(t *testing.T) {
	t.Parallel()

	store := groupStore()
	store.groupMembers[memberKey(nightID, userID)] = true
	store.groupRoles[access.NewGroupRoleKey(GroupID(nightID), alphaScope, "Reader")] = true
	store.groupLeft = &resource.DeleteLeft{Deleted: 2}
	sessions := fakeSessions{tenantNames: map[accesstypes.Domain]string{"alpha": "Alpha Sector"}}
	m, err := New(managedAuth, store, &fakeEngine{roles: engineRoles}, sessions)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	round := func(t *testing.T) *resource.DeleteLeft {
		t.Helper()

		var left *resource.DeleteLeft
		if err := inTransaction(t, func(ctx context.Context, txn resource.ReadWriteTransaction) error {
			var err error
			left, err = m.DeleteGroup(ctx, txn, nightID, true)

			return err
		}); err != nil {
			t.Fatalf("DeleteGroup() error = %v", err)
		}

		return left
	}

	if left := round(t); left == nil {
		t.Fatal("the first remove's DeleteGroup() left nothing, want what the fake left")
	}
	store.groupLeft = nil
	if left := round(t); left != nil {
		t.Fatalf("the second remove's DeleteGroup() left %+v, want the group gone", left)
	}
	if len(store.audit) != 1 {
		t.Fatalf("the two removes wrote %d audit rows, want the one of the group's removal", len(store.audit))
	}
	want, err := auditRecordMutations(&store.audit[0])
	if err != nil {
		t.Fatalf("auditRecordMutations() error = %v", err)
	}
	if diff := cmp.Diff([]int{want, want}, store.groupRoom); diff != "" {
		t.Errorf("the room handed to each remove (-want +got), want what the row of the group's removal costs:\n%s", diff)
	}
}

// TestManager_AddGroupMember pins a person's place in a group: the row buffered under
// the group's id and the id of the person's account, a person who is in the group left
// as they are, a group that does not exist refused, and the engine told once the
// transaction has committed.
func TestManager_AddGroupMember(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		group       impulse.UUID
		user        impulse.UUID
		in          []access.GroupMemberKey
		wantErr     func(error) bool
		wantWrites  []string
		wantChanged int
	}{
		{name: "a person is put in a tenant's group", group: nightID, user: userID, wantWrites: []string{"insert group member " + nightID.String() + " " + userID.String()}, wantChanged: 1},
		{name: "a person is put in a group of the whole application", group: staffID, user: userID, wantWrites: []string{"insert group member " + staffID.String() + " " + userID.String()}, wantChanged: 1},
		{name: "a person who is in the group is left as they are", group: nightID, user: userID, in: []access.GroupMemberKey{memberKey(nightID, userID)}},
		{name: "a group that does not exist", group: newGroupID, user: userID, wantErr: httpio.HasNotFound},
		{name: "nobody", group: nightID, user: impulse.NilUUID, wantErr: httpio.HasBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			store := groupStore()
			for _, key := range tt.in {
				store.groupMembers[key] = true
			}
			m, engine := newManager(t, store, engineRoles)

			err := inTransaction(t, func(ctx context.Context, txn resource.ReadWriteTransaction) error {
				return m.AddGroupMember(ctx, txn, tt.group, tt.user)
			})
			if tt.wantErr != nil {
				if err == nil || !tt.wantErr(err) {
					t.Fatalf("AddGroupMember() error = %v, want the refusal", err)
				}
			} else if err != nil {
				t.Fatalf("AddGroupMember() error = %v", err)
			}
			if diff := cmp.Diff(tt.wantWrites, store.writes); diff != "" {
				t.Errorf("buffered writes (-want +got):\n%s", diff)
			}
			if engine.changed != tt.wantChanged {
				t.Errorf("the engine was told %d time(s), want %d", engine.changed, tt.wantChanged)
			}
		})
	}
}

// TestManager_RemoveGroupMember pins a person's removal from a group: the place goes and
// nothing else, the last thing the person holds among them.
func TestManager_RemoveGroupMember(t *testing.T) {
	t.Parallel()

	removal := "delete group member " + nightID.String() + " " + userID.String()
	tests := []struct {
		name        string
		in          []access.GroupMemberKey
		held        []access.MembershipKey
		wantWrites  []string
		wantChanged int
	}{
		{name: "a person who is not in the group is no error"},
		{
			name:        "the last thing a person held: the account stays",
			in:          []access.GroupMemberKey{memberKey(nightID, userID)},
			wantWrites:  []string{removal},
			wantChanged: 1,
		},
		{
			name:       "a person in another group stays",
			in:         []access.GroupMemberKey{memberKey(nightID, userID), memberKey(staffID, userID)},
			wantWrites: []string{removal}, wantChanged: 1,
		},
		{
			name:       "a person with a role of their own stays",
			in:         []access.GroupMemberKey{memberKey(nightID, userID)},
			held:       []access.MembershipKey{access.NewMembershipKey(betaScope, dana, "Reader")},
			wantWrites: []string{removal}, wantChanged: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			store := groupStore()
			for _, key := range tt.in {
				store.groupMembers[key] = true
			}
			for _, key := range tt.held {
				store.memberships[key] = true
			}
			m, engine := newManager(t, store, engineRoles)

			err := inTransaction(t, func(ctx context.Context, txn resource.ReadWriteTransaction) error {
				return m.RemoveGroupMember(ctx, txn, nightID, userID)
			})
			if err != nil {
				t.Fatalf("RemoveGroupMember() error = %v", err)
			}
			if diff := cmp.Diff(tt.wantWrites, store.writes); diff != "" {
				t.Errorf("buffered writes (-want +got):\n%s", diff)
			}
			if engine.changed != tt.wantChanged {
				t.Errorf("the engine was told %d time(s), want %d", engine.changed, tt.wantChanged)
			}
		})
	}
}

// TestManager_GiveGroupRole pins a group's role: the permission engine's rule first (no
// Super Administrator, a tenant's group in its tenant alone, a role that exists there),
// a role the group holds left as it is, the row buffered, and the engine told once the
// transaction has committed.
func TestManager_GiveGroupRole(t *testing.T) {
	t.Parallel()

	night, staff := GroupID(nightID), GroupID(staffID)
	tests := []struct {
		name        string
		group       impulse.UUID
		scope       accesstypes.PolicyScope
		role        accesstypes.Role
		held        []access.GroupRoleKey
		custom      []access.RoleKey
		wantErr     func(error) bool
		wantWrites  []string
		wantChanged int
	}{
		{name: "a tenant's group, a role in its tenant", group: nightID, scope: alphaScope, role: "Reader", wantWrites: []string{"insert group role " + string(night) + " domain/alpha Reader"}, wantChanged: 1},
		{name: "a group of the whole application, a global role", group: staffID, scope: globalScope, role: "Steward", wantWrites: []string{"insert group role " + string(staff) + " global/ Steward"}, wantChanged: 1},
		{name: "a group of the whole application, a role in every tenant", group: staffID, scope: everyScope, role: "Reader", wantWrites: []string{"insert group role " + string(staff) + " every/ Reader"}, wantChanged: 1},
		{name: "a group of the whole application, a role in one tenant", group: staffID, scope: alphaScope, role: "Reader", wantWrites: []string{"insert group role " + string(staff) + " domain/alpha Reader"}, wantChanged: 1},
		{
			name: "a custom role is read from the roles table in the transaction", group: nightID, scope: alphaScope, role: "Auditor",
			custom:     []access.RoleKey{{Kind: "domain", Domain: "alpha", Role: "Auditor"}},
			wantWrites: []string{"insert group role " + string(night) + " domain/alpha Auditor"}, wantChanged: 1,
		},
		{name: "a role the group holds is left as it is", group: nightID, scope: alphaScope, role: "Reader", held: []access.GroupRoleKey{access.NewGroupRoleKey(night, alphaScope, "Reader")}},
		{name: "a tenant's group, another tenant", group: nightID, scope: betaScope, role: "Reader", wantErr: httpio.HasBadRequest},
		{name: "a tenant's group, every tenant", group: nightID, scope: everyScope, role: "Reader", wantErr: httpio.HasBadRequest},
		{name: "a tenant's group, the whole application", group: nightID, scope: globalScope, role: "Steward", wantErr: httpio.HasBadRequest},
		{name: "the Super Administrator role", group: staffID, scope: globalScope, role: accesstypes.SuperAdministrator, wantErr: httpio.HasBadRequest},
		{name: "a role that does not exist there", group: staffID, scope: globalScope, role: "Reader", wantErr: httpio.HasNotFound},
		{name: "a group that does not exist", group: newGroupID, scope: globalScope, role: "Steward", wantErr: httpio.HasNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			store := groupStore()
			for _, key := range tt.held {
				store.groupRoles[key] = true
			}
			for _, key := range tt.custom {
				store.roles[key] = true
			}
			m, engine := newManager(t, store, engineRoles)

			err := inTransaction(t, func(ctx context.Context, txn resource.ReadWriteTransaction) error {
				return m.GiveGroupRole(ctx, txn, tt.group, tt.scope, tt.role)
			})
			if tt.wantErr != nil {
				if err == nil || !tt.wantErr(err) {
					t.Fatalf("GiveGroupRole() error = %v, want the refusal", err)
				}
			} else if err != nil {
				t.Fatalf("GiveGroupRole() error = %v", err)
			}
			if diff := cmp.Diff(tt.wantWrites, store.writes); diff != "" {
				t.Errorf("buffered writes (-want +got):\n%s", diff)
			}
			if engine.changed != tt.wantChanged {
				t.Errorf("the engine was told %d time(s), want %d", engine.changed, tt.wantChanged)
			}
		})
	}
}

// TestManager_TakeGroupRole pins the removal of a group's role: the row goes and the
// engine is told; a role the group does not hold is no error and tells nobody.
func TestManager_TakeGroupRole(t *testing.T) {
	t.Parallel()

	key := access.NewGroupRoleKey(GroupID(nightID), alphaScope, "Reader")
	for _, held := range []bool{true, false} {
		store := groupStore()
		store.groupRoles[key] = held
		m, engine := newManager(t, store, engineRoles)

		err := inTransaction(t, func(ctx context.Context, txn resource.ReadWriteTransaction) error {
			return m.TakeGroupRole(ctx, txn, nightID, alphaScope, "Reader")
		})
		if err != nil {
			t.Fatalf("TakeGroupRole() error = %v", err)
		}
		var want []string
		wantChanged := 0
		if held {
			want, wantChanged = []string{"delete group role " + groupRoleText(&key)}, 1
		}
		if diff := cmp.Diff(want, store.writes); diff != "" {
			t.Errorf("held = %v: buffered writes (-want +got):\n%s", held, diff)
		}
		if engine.changed != wantChanged {
			t.Errorf("held = %v: the engine was told %d time(s), want %d", held, engine.changed, wantChanged)
		}
	}
}

// TestManager_oneTenantPerPerson_groups pins that one tenant per person counts a place
// in a tenant's group as a role in that tenant: a person in one tenant's group is given
// no role and no place in another tenant, a person who holds a role in one tenant no
// place in another's group, and a place in a group kept for the whole application makes
// a person the application's own, who is given a role anywhere.
func TestManager_oneTenantPerPerson_groups(t *testing.T) {
	t.Parallel()

	refusedElsewhere := func(err error) bool {
		var refusal *sessioninfo.LoginRefusal

		return httpio.HasConflict(err) && errors.As(err, &refusal)
	}
	tests := []struct {
		name    string
		in      []access.GroupMemberKey
		held    []access.MembershipKey
		act     func(ctx context.Context, txn resource.ReadWriteTransaction, m *Manager) error
		refused bool
	}{
		{
			name: "a person in alpha's group is given no role in beta",
			in:   []access.GroupMemberKey{memberKey(nightID, userID)},
			act: func(ctx context.Context, txn resource.ReadWriteTransaction, m *Manager) error {
				return m.AssignRole(ctx, txn, betaScope, userID, "Reader")
			},
			refused: true,
		},
		{
			name: "a person in alpha's group is given a role in alpha",
			in:   []access.GroupMemberKey{memberKey(nightID, userID)},
			act: func(ctx context.Context, txn resource.ReadWriteTransaction, m *Manager) error {
				return m.AssignRole(ctx, txn, alphaScope, userID, "Reader")
			},
		},
		{
			name: "a person in alpha's group is given no place in beta's group",
			in:   []access.GroupMemberKey{memberKey(nightID, userID)},
			act: func(ctx context.Context, txn resource.ReadWriteTransaction, m *Manager) error {
				return m.AddGroupMember(ctx, txn, dayID, userID)
			},
			refused: true,
		},
		{
			name: "a person with a role in alpha is given no place in beta's group",
			held: []access.MembershipKey{access.NewMembershipKey(alphaScope, dana, "Reader")},
			act: func(ctx context.Context, txn resource.ReadWriteTransaction, m *Manager) error {
				return m.AddGroupMember(ctx, txn, dayID, userID)
			},
			refused: true,
		},
		{
			name: "a person in a group of the whole application is given a place in any tenant's group",
			in:   []access.GroupMemberKey{memberKey(staffID, userID), memberKey(nightID, userID)},
			act: func(ctx context.Context, txn resource.ReadWriteTransaction, m *Manager) error {
				return m.AddGroupMember(ctx, txn, dayID, userID)
			},
		},
		{
			name: "a person with a role in alpha is given a place in a group of the whole application",
			held: []access.MembershipKey{access.NewMembershipKey(alphaScope, dana, "Reader")},
			act: func(ctx context.Context, txn resource.ReadWriteTransaction, m *Manager) error {
				return m.AddGroupMember(ctx, txn, staffID, userID)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			store := groupStore()
			for _, key := range tt.in {
				store.groupMembers[key] = true
			}
			for _, key := range tt.held {
				store.memberships[key] = true
			}
			roles := map[accesstypes.PolicyScope][]accesstypes.Role{alphaScope: {"Reader"}, betaScope: {"Reader"}}
			m, _ := newManager(t, store, roles, WithOneTenantPerPerson())

			err := inTransaction(t, func(ctx context.Context, txn resource.ReadWriteTransaction) error {
				return tt.act(ctx, txn, m)
			})
			if tt.refused {
				if err == nil || !refusedElsewhere(err) {
					t.Fatalf("error = %v, want the refusal of a second tenant", err)
				}
				if len(store.writes) != 0 {
					t.Errorf("buffered writes = %v, want none", store.writes)
				}
			} else if err != nil {
				t.Fatalf("error = %v, want the act through", err)
			}
		})
	}
}

// TestManager_DeleteUser_removesGroupPlaces pins that an account that goes leaves no
// place in a group behind, and that the engine is told for a person who held nothing but
// such a place.
func TestManager_DeleteUser_removesGroupPlaces(t *testing.T) {
	t.Parallel()

	store := groupStore()
	store.groupMembers[memberKey(nightID, userID)] = true
	store.groupMembers[memberKey(staffID, userID)] = true
	store.groupMembers[memberKey(staffID, otherUser)] = true
	m, engine := newManager(t, store, engineRoles)

	err := inTransaction(t, func(ctx context.Context, txn resource.ReadWriteTransaction) error {
		_, err := m.DeleteUser(ctx, txn, userID, false)

		return err
	})
	if err != nil {
		t.Fatalf("DeleteUser() error = %v", err)
	}
	want := []string{
		"delete user " + userID.String(),
		"delete group member " + nightID.String() + " " + userID.String(),
		"delete group member " + staffID.String() + " " + userID.String(),
	}
	if diff := cmp.Diff(want, store.writes); diff != "" {
		t.Errorf("buffered writes (-want +got):\n%s", diff)
	}
	if engine.changed != 1 {
		t.Errorf("the engine was told %d time(s), want once", engine.changed)
	}
}

// TestTenant_groups pins what makes a group method a tenant's: it reaches the groups
// kept in the tenant and no other, a group kept elsewhere being not found whoever asks,
// and it gives a role in the tenant alone.
func TestTenant_groups(t *testing.T) {
	t.Parallel()

	acts := map[string]func(ctx context.Context, txn resource.ReadWriteTransaction, tenant *Tenant, group impulse.UUID) error{
		"describe": func(ctx context.Context, txn resource.ReadWriteTransaction, tenant *Tenant, group impulse.UUID) error {
			return tenant.DescribeGroup(ctx, txn, group, "Who works after dark.")
		},
		"delete": func(ctx context.Context, txn resource.ReadWriteTransaction, tenant *Tenant, group impulse.UUID) error {
			_, err := tenant.DeleteGroup(ctx, txn, group, true)

			return err
		},
		"add a member": func(ctx context.Context, txn resource.ReadWriteTransaction, tenant *Tenant, group impulse.UUID) error {
			return tenant.AddGroupMember(ctx, txn, group, userID)
		},
		"remove a member": func(ctx context.Context, txn resource.ReadWriteTransaction, tenant *Tenant, group impulse.UUID) error {
			return tenant.RemoveGroupMember(ctx, txn, group, userID)
		},
		"give a role": func(ctx context.Context, txn resource.ReadWriteTransaction, tenant *Tenant, group impulse.UUID) error {
			return tenant.GiveGroupRole(ctx, txn, group, "Reader")
		},
		"take a role": func(ctx context.Context, txn resource.ReadWriteTransaction, tenant *Tenant, group impulse.UUID) error {
			return tenant.TakeGroupRole(ctx, txn, group, "Reader")
		},
	}
	for name, act := range acts {
		for _, group := range []impulse.UUID{nightID, staffID, dayID, newGroupID} {
			store := groupStore()
			store.tenantPeople = map[accesstypes.Domain][]impulse.UUID{"alpha": {userID}}
			m, _ := newManager(t, store, engineRoles)
			tenant := &Tenant{manager: m, domain: "alpha"}

			err := inTransaction(t, func(ctx context.Context, txn resource.ReadWriteTransaction) error {
				return act(ctx, txn, tenant, group)
			})
			if group == nightID {
				if err != nil {
					t.Errorf("%s, the tenant's own group: error = %v", name, err)
				}

				continue
			}
			if err == nil || !httpio.HasNotFound(err) || len(store.writes) != 0 {
				t.Errorf("%s, group %s kept elsewhere: error = %v, writes = %v; want not found and nothing written", name, group, err, store.writes)
			}
		}
	}

	store := groupStore()
	m, _ := newManager(t, store, engineRoles)
	tenant := &Tenant{manager: m, domain: "alpha"}
	err := inTransaction(t, func(ctx context.Context, txn resource.ReadWriteTransaction) error {
		if _, err := tenant.CreateGroup(ctx, txn, "Dispatch", "Who sends the crews out."); err != nil {
			return err
		}

		return tenant.GiveGroupRole(ctx, txn, nightID, "Reader")
	})
	if err != nil {
		t.Fatalf("Tenant.CreateGroup(), GiveGroupRole() error = %v", err)
	}
	want := []string{
		"insert group domain/alpha Dispatch: Who sends the crews out.",
		"insert group role " + string(GroupID(nightID)) + " domain/alpha Reader",
	}
	if diff := cmp.Diff(want, store.writes); diff != "" {
		t.Errorf("buffered writes (-want +got):\n%s", diff)
	}
}

// TestManager_groups_noWayToTheSuperAdministratorRole pins that a group is no way around
// the rules of the Super Administrator role. The role is refused for a group whoever
// asks, a super administrator among them. And where a row saying a group holds it stands
// in the table all the same, written past the rules, a person in that group is no super
// administrator: they give the role to nobody, an administrator who is none acts on how
// they sign in as on anybody's, and putting a person in the group ends nothing of
// theirs, since no role comes with the place that only its holder gives.
func TestManager_groups_noWayToTheSuperAdministratorRole(t *testing.T) {
	t.Parallel()

	staffSuper := access.NewGroupRoleKey(GroupID(staffID), globalScope, accesstypes.SuperAdministrator)
	// dana is a super administrator. erin is a steward and in the staff group, which the
	// row written past the rules says holds the role. frank is an account that holds
	// nothing.
	newStore := func() *fakeStore {
		store := groupStore()
		store.usernames[frankID] = "frank"
		store.disabled = map[impulse.UUID]bool{}
		store.memberships[danaSuper] = true
		store.memberships[erinSteward] = true
		store.groupRoles[staffSuper] = true
		store.groupMembers[memberKey(staffID, otherUser)] = true

		return store
	}
	as := func(user accesstypes.User) func(context.Context) context.Context {
		return func(ctx context.Context) context.Context { return asCallerThrough(ctx, managedAuth, user) }
	}
	tests := []struct {
		name string
		ctx  func(context.Context) context.Context
		// clean leaves the row written past the rules out of the store.
		clean   bool
		act     func(ctx context.Context, txn resource.ReadWriteTransaction, m *Manager) error
		wantErr func(error) bool
		// wantSays is a part of the sentence a refusal reads.
		wantSays   string
		wantWrites []string
	}{
		{
			name: "a super administrator gives the role to no group", ctx: as(dana), clean: true,
			act: func(ctx context.Context, txn resource.ReadWriteTransaction, m *Manager) error {
				return m.GiveGroupRole(ctx, txn, staffID, globalScope, accesstypes.SuperAdministrator)
			},
			wantErr: httpio.HasBadRequest, wantSays: "The Super administrator role is given to a person, never to a group. Only a super administrator makes another, one person at a time.",
		},
		{
			name: "a person in a group that a row says holds the role makes nobody a super administrator", ctx: as(erin),
			act: func(ctx context.Context, txn resource.ReadWriteTransaction, m *Manager) error {
				return m.AssignRole(ctx, txn, globalScope, frankID, accesstypes.SuperAdministrator)
			},
			wantErr: httpio.HasForbidden, wantSays: "Only a super administrator gives the Super administrator role, and you are not one.",
		},
		{
			name: "nor changes how a super administrator signs in", ctx: as(erin),
			act: func(ctx context.Context, txn resource.ReadWriteTransaction, m *Manager) error {
				return m.RenameUser(ctx, txn, userID, "dana.r")
			},
			wantErr: httpio.HasForbidden, wantSays: "Only a super administrator renames a super administrator",
		},
		{
			name: "and is nobody a super administrator alone acts on", ctx: as(User(frankID)),
			act: func(ctx context.Context, txn resource.ReadWriteTransaction, m *Manager) error {
				return m.RenameUser(ctx, txn, otherUser, "gale.r")
			},
			wantWrites: []string{"update user " + otherUser.String() + " username=gale.r"},
		},
		{
			name: "a place in the group ends nothing the person holds", ctx: as(dana),
			act: func(ctx context.Context, txn resource.ReadWriteTransaction, m *Manager) error {
				return m.AddGroupMember(ctx, txn, staffID, frankID)
			},
			wantWrites: []string{"insert group member " + staffID.String() + " " + frankID.String()},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			store := newStore()
			if tt.clean {
				delete(store.groupRoles, staffSuper)
			}
			m, _ := newManager(t, store, superRoles, WithRoleGrants(&fakeGrants{}))

			err := inTransaction(t, func(ctx context.Context, txn resource.ReadWriteTransaction) error {
				return tt.act(tt.ctx(ctx), txn, m)
			})
			switch {
			case tt.wantErr == nil && err != nil:
				t.Fatalf("error = %v, want the act done", err)
			case tt.wantErr != nil && (err == nil || !tt.wantErr(err) || !strings.Contains(err.Error(), tt.wantSays)):
				t.Fatalf("error = %v, want the refusal that says %q", err, tt.wantSays)
			}
			if diff := cmp.Diff(tt.wantWrites, store.writes); diff != "" {
				t.Errorf("buffered writes (-want +got):\n%s", diff)
			}
		})
	}
}
