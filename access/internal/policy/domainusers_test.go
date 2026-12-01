package policy

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse/accesstypes"
)

// The instants the periods below are made of, a month apart.
var (
	jan = time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	feb = time.Date(2026, time.February, 1, 0, 0, 0, 0, time.UTC)
	mar = time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC)
	apr = time.Date(2026, time.April, 1, 0, 0, 0, 0, time.UTC)
)

// between answers the period from start to end, the zero time for none on either side.
func between(start, end time.Time) accesstypes.Period {
	return accesstypes.Period{Start: start, End: end}
}

func Test_DomainUserOf(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name               string
		kind, axis, domain string
		period             accesstypes.Period
		want               DomainUser
		wantRow            bool
	}{
		{
			name: "a role in one domain makes the user one of its users, for the role's period",
			kind: KindDomain, domain: "acme", period: between(jan, mar),
			want:    DomainUser{Kind: KindDomain, Domain: "acme", User: "maria", Role: "Editor", Period: between(jan, mar)},
			wantRow: true,
		},
		{
			name: "a role in every domain is one row that names no domain",
			kind: KindEvery,
			want: DomainUser{Kind: KindEvery, User: "maria", Role: "Editor"}, wantRow: true,
		},
		{
			name: "a role given ahead of time writes its row at once and counts from its start",
			kind: KindDomain, domain: "acme", period: between(apr, time.Time{}),
			want:    DomainUser{Kind: KindDomain, Domain: "acme", User: "maria", Role: "Editor", Period: between(apr, time.Time{})},
			wantRow: true,
		},
		{
			name: "a role under another axis keeps its axis",
			kind: KindDomain, axis: "region", domain: "west",
			want: DomainUser{Kind: KindDomain, Axis: "region", Domain: "west", User: "maria", Role: "Editor"}, wantRow: true,
		},
		{name: "a global role writes no row", kind: KindGlobal},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, ok := DomainUserOf(tt.kind, tt.axis, tt.domain, "maria", "Editor", tt.period)
			if ok != tt.wantRow {
				t.Fatalf("DomainUserOf() row = %v, want %v", ok, tt.wantRow)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("DomainUserOf() (-want +got):\n%s", diff)
			}
		})
	}
}

func Test_DomainUsersOfPlace(t *testing.T) {
	t.Parallel()

	const group = accesstypes.Group("g1")
	tests := []struct {
		name               string
		kind, axis, domain string
		place              accesstypes.Period
		roles              []GroupRoleRow
		want               []DomainUser
	}{
		{
			name: "a place in a group kept in one domain is one row there, for the place's period, whatever the group holds",
			kind: KindDomain, domain: "acme", place: between(feb, time.Time{}),
			roles: []GroupRoleRow{{Group: group, Kind: KindDomain, Domain: "acme", Role: "Editor", Period: between(jan, mar)}},
			want:  []DomainUser{{Kind: KindDomain, Domain: "acme", User: "maria", Group: group, Period: between(feb, time.Time{})}},
		},
		{
			name: "a place in an application-wide group is one row for each role it holds in a domain or in every domain",
			kind: KindGlobal,
			roles: []GroupRoleRow{
				{Group: group, Kind: KindDomain, Domain: "acme", Role: "Editor"},
				{Group: group, Kind: KindEvery, Role: "Support"},
				{Group: group, Kind: KindGlobal, Role: "Auditor"},
			},
			want: []DomainUser{
				{Kind: KindDomain, Domain: "acme", User: "maria", Group: group, Role: "Editor"},
				{Kind: KindEvery, User: "maria", Group: group, Role: "Support"},
			},
		},
		{
			name: "a place in an application-wide group that holds no role writes no row",
			kind: KindGlobal,
		},
		{
			name:  "a place in an application-wide group that holds global roles alone writes no row",
			kind:  KindGlobal,
			roles: []GroupRoleRow{{Group: group, Kind: KindGlobal, Role: "Auditor"}},
		},
		{
			name: "periods that overlap give the part where both count",
			kind: KindGlobal, place: between(feb, apr),
			roles: []GroupRoleRow{{Group: group, Kind: KindDomain, Domain: "acme", Role: "Editor", Period: between(jan, mar)}},
			want:  []DomainUser{{Kind: KindDomain, Domain: "acme", User: "maria", Group: group, Role: "Editor", Period: between(feb, mar)}},
		},
		{
			name: "periods that touch give a row that never counts",
			kind: KindGlobal, place: between(feb, mar),
			roles: []GroupRoleRow{{Group: group, Kind: KindDomain, Domain: "acme", Role: "Editor", Period: between(jan, feb)}},
			want:  []DomainUser{{Kind: KindDomain, Domain: "acme", User: "maria", Group: group, Role: "Editor", Period: between(feb, feb)}},
		},
		{
			name: "periods that never meet still give a row, which never counts",
			kind: KindGlobal, place: between(mar, apr),
			roles: []GroupRoleRow{{Group: group, Kind: KindDomain, Domain: "acme", Role: "Editor", Period: between(jan, feb)}},
			want:  []DomainUser{{Kind: KindDomain, Domain: "acme", User: "maria", Group: group, Role: "Editor", Period: between(mar, feb)}},
		},
		{
			name: "a role with no end and a place with no start give the role's start and the place's end",
			kind: KindGlobal, place: between(time.Time{}, mar),
			roles: []GroupRoleRow{{Group: group, Kind: KindDomain, Domain: "acme", Role: "Editor", Period: between(feb, time.Time{})}},
			want:  []DomainUser{{Kind: KindDomain, Domain: "acme", User: "maria", Group: group, Role: "Editor", Period: between(feb, mar)}},
		},
		{
			name: "a role with no start and a place with no end give the place's start and the role's end",
			kind: KindGlobal, place: between(feb, time.Time{}),
			roles: []GroupRoleRow{{Group: group, Kind: KindDomain, Domain: "acme", Role: "Editor", Period: between(time.Time{}, mar)}},
			want:  []DomainUser{{Kind: KindDomain, Domain: "acme", User: "maria", Group: group, Role: "Editor", Period: between(feb, mar)}},
		},
		{
			name: "a place given ahead of time writes its rows at once and counts from its start",
			kind: KindGlobal, place: between(apr, time.Time{}),
			roles: []GroupRoleRow{{Group: group, Kind: KindDomain, Domain: "acme", Role: "Editor"}},
			want:  []DomainUser{{Kind: KindDomain, Domain: "acme", User: "maria", Group: group, Role: "Editor", Period: between(apr, time.Time{})}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := DomainUsersOfPlace(tt.kind, tt.axis, tt.domain, &GroupMember{Group: group, User: "maria", Period: tt.place}, tt.roles)
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("DomainUsersOfPlace() (-want +got):\n%s", diff)
			}
		})
	}
}

func Test_DomainUsersOfGroupRole(t *testing.T) {
	t.Parallel()

	const group = accesstypes.Group("g1")
	members := []GroupMember{
		{Group: group, User: "ann", Period: between(feb, time.Time{})},
		{Group: group, User: "bo"},
	}
	tests := []struct {
		name               string
		kind, axis, domain string
		role               GroupRoleRow
		want               []DomainUser
	}{
		{
			name: "a role an application-wide group holds in one domain is one row a member, where the role and the place both count",
			kind: KindGlobal,
			role: GroupRoleRow{Group: group, Kind: KindDomain, Domain: "acme", Role: "Editor", Period: between(jan, mar)},
			want: []DomainUser{
				{Kind: KindDomain, Domain: "acme", User: "ann", Group: group, Role: "Editor", Period: between(feb, mar)},
				{Kind: KindDomain, Domain: "acme", User: "bo", Group: group, Role: "Editor", Period: between(jan, mar)},
			},
		},
		{
			name: "a role an application-wide group holds in every domain is one row a member that names no domain",
			kind: KindGlobal,
			role: GroupRoleRow{Group: group, Kind: KindEvery, Role: "Support"},
			want: []DomainUser{
				{Kind: KindEvery, User: "ann", Group: group, Role: "Support", Period: between(feb, time.Time{})},
				{Kind: KindEvery, User: "bo", Group: group, Role: "Support"},
			},
		},
		{
			name: "a global role of an application-wide group writes no row",
			kind: KindGlobal,
			role: GroupRoleRow{Group: group, Kind: KindGlobal, Role: "Auditor"},
		},
		{
			name: "a role of a group kept in one domain writes no row: its members are the domain's users by their places",
			kind: KindDomain, domain: "acme",
			role: GroupRoleRow{Group: group, Kind: KindDomain, Domain: "acme", Role: "Editor"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := DomainUsersOfGroupRole(tt.kind, tt.axis, tt.domain, &tt.role, members)
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("DomainUsersOfGroupRole() (-want +got):\n%s", diff)
			}
		})
	}
}

// Test_DomainUsers_GroupBothWays holds the two writers of a group's rows to one answer:
// an application-wide group with two roles and three members gives six rows, whether they
// are worked out a place at a time or a role at a time.
func Test_DomainUsers_GroupBothWays(t *testing.T) {
	t.Parallel()

	const group = accesstypes.Group("g1")
	roles := []GroupRoleRow{
		{Group: group, Kind: KindDomain, Domain: "acme", Role: "Editor", Period: between(jan, apr)},
		{Group: group, Kind: KindEvery, Role: "Support", Period: between(feb, time.Time{})},
	}
	members := []GroupMember{
		{Group: group, User: "ann", Period: between(time.Time{}, mar)},
		{Group: group, User: "bo"},
		{Group: group, User: "cy", Period: between(mar, time.Time{})},
	}

	var byPlace []DomainUser
	for _, place := range members {
		byPlace = append(byPlace, DomainUsersOfPlace(KindGlobal, "", "", &place, roles)...)
	}
	var byRole []DomainUser
	for _, role := range roles {
		byRole = append(byRole, DomainUsersOfGroupRole(KindGlobal, "", "", &role, members)...)
	}
	sortDomainUsers(byPlace)
	sortDomainUsers(byRole)

	want := []DomainUser{
		{Kind: KindDomain, Domain: "acme", User: "ann", Group: group, Role: "Editor", Period: between(jan, mar)},
		{Kind: KindDomain, Domain: "acme", User: "bo", Group: group, Role: "Editor", Period: between(jan, apr)},
		{Kind: KindDomain, Domain: "acme", User: "cy", Group: group, Role: "Editor", Period: between(mar, apr)},
		{Kind: KindEvery, User: "ann", Group: group, Role: "Support", Period: between(feb, mar)},
		{Kind: KindEvery, User: "bo", Group: group, Role: "Support", Period: between(feb, time.Time{})},
		{Kind: KindEvery, User: "cy", Group: group, Role: "Support", Period: between(mar, time.Time{})},
	}
	if diff := cmp.Diff(want, byPlace); diff != "" {
		t.Errorf("rows a place at a time (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(want, byRole); diff != "" {
		t.Errorf("rows a role at a time (-want +got):\n%s", diff)
	}
}

func Test_DomainUserOnRecord(t *testing.T) {
	t.Parallel()

	got := DomainUserOnRecord("", "acme", "projects", "p1", "maria", "Reviewer", between(feb, mar))
	want := DomainUser{Kind: KindDomain, Domain: "acme", User: "maria", Role: "Reviewer", Resource: "projects", Record: "p1", Period: between(feb, mar)}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("DomainUserOnRecord() (-want +got):\n%s", diff)
	}
}
