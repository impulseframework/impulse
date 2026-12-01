package access

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse/access/internal/policy"
	"github.com/impulseframework/impulse/accesstypes"
)

// TestDomainUsers holds the exported forms of the table's rules to the keys an application
// holds: each takes the key of the row it follows, and a group's two take the group's
// other rows as the identity store reads them, keyed and in no order.
func TestDomainUsers(t *testing.T) {
	t.Parallel()

	feb := time.Date(2026, time.February, 1, 0, 0, 0, 0, time.UTC)
	mar := time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC)
	acme := accesstypes.DomainPolicyScope("acme")
	const group = accesstypes.Group("g1")

	t.Run("a person's own role", func(t *testing.T) {
		t.Parallel()

		got, ok := DomainUserOf(new(NewMembershipKey(acme, "maria", "Editor")), accesstypes.Period{Start: feb})
		want := DomainUser{Kind: policy.KindDomain, Domain: "acme", User: "maria", Role: "Editor", Period: accesstypes.Period{Start: feb}}
		if !ok {
			t.Fatal("DomainUserOf() wrote no row for a role in one domain")
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("DomainUserOf() (-want +got):\n%s", diff)
		}
		if _, ok := DomainUserOf(new(NewMembershipKey(accesstypes.GlobalPolicyScope(), "maria", "Auditor")), accesstypes.Period{}); ok {
			t.Error("DomainUserOf() wrote a row for a global role")
		}
	})

	t.Run("a place in an application-wide group", func(t *testing.T) {
		t.Parallel()

		roles := map[GroupRoleKey]accesstypes.Period{
			NewGroupRoleKey(group, accesstypes.EveryDomainPolicyScope(), "Support"): {},
			NewGroupRoleKey(group, acme, "Editor"):                                  {End: mar},
			NewGroupRoleKey(group, accesstypes.GlobalPolicyScope(), "Auditor"):      {},
		}
		got := DomainUsersOfPlace(policy.KindGlobal, "", "", &GroupMemberKey{Group: group, User: "maria"}, accesstypes.Period{Start: feb}, roles)
		want := []DomainUser{
			{Kind: policy.KindDomain, Domain: "acme", User: "maria", Group: group, Role: "Editor", Period: accesstypes.Period{Start: feb, End: mar}},
			{Kind: policy.KindEvery, User: "maria", Group: group, Role: "Support", Period: accesstypes.Period{Start: feb}},
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("DomainUsersOfPlace() (-want +got):\n%s", diff)
		}
	})

	t.Run("a place in a group kept in one domain", func(t *testing.T) {
		t.Parallel()

		got := DomainUsersOfPlace(policy.KindDomain, "", "acme", &GroupMemberKey{Group: group, User: "maria"}, accesstypes.Period{End: mar}, nil)
		want := []DomainUser{{Kind: policy.KindDomain, Domain: "acme", User: "maria", Group: group, Period: accesstypes.Period{End: mar}}}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("DomainUsersOfPlace() (-want +got):\n%s", diff)
		}
	})

	t.Run("a role of an application-wide group", func(t *testing.T) {
		t.Parallel()

		members := map[accesstypes.User]accesstypes.Period{"bo": {}, "ann": {Start: feb}, "cy": {}}
		got := DomainUsersOfGroupRole(policy.KindGlobal, "", "", new(NewGroupRoleKey(group, acme, "Editor")), accesstypes.Period{End: mar}, members)
		want := []DomainUser{
			{Kind: policy.KindDomain, Domain: "acme", User: "ann", Group: group, Role: "Editor", Period: accesstypes.Period{Start: feb, End: mar}},
			{Kind: policy.KindDomain, Domain: "acme", User: "bo", Group: group, Role: "Editor", Period: accesstypes.Period{End: mar}},
			{Kind: policy.KindDomain, Domain: "acme", User: "cy", Group: group, Role: "Editor", Period: accesstypes.Period{End: mar}},
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("DomainUsersOfGroupRole() (-want +got):\n%s", diff)
		}
	})

	t.Run("a person's role on a record", func(t *testing.T) {
		t.Parallel()

		key := NewRecordMembershipKey(accesstypes.NewRecordScope("acme", "projects", "p1"), "maria", "Reviewer")
		got := DomainUserOnRecord(&key, accesstypes.Period{Start: feb})
		want := DomainUser{Kind: policy.KindDomain, Domain: "acme", User: "maria", Role: "Reviewer", Resource: "projects", Record: "p1", Period: accesstypes.Period{Start: feb}}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("DomainUserOnRecord() (-want +got):\n%s", diff)
		}
	})
}
