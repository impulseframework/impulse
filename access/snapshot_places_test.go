package access

import (
	"fmt"
	"maps"

	// math/rand/v2 draws the random policies from a seed printed on failure, so a failure can
	// be run again: a reproducible test, not a secret, so the scan's crypto/rand advice does
	// not apply here.
	// nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/impulseframework/impulse/access/internal/policy"
	"github.com/impulseframework/impulse/accesstypes"
)

// The places the tests below hold rows in: the whole application, every tenant, and three
// tenants.
var (
	placeT1 = accesstypes.DomainPolicyScope("tenant1")
	placeT2 = accesstypes.DomainPolicyScope("tenant2")
	placeT3 = accesstypes.DomainPolicyScope("tenant3")
	// everyPlace is each place a row can be held in.
	everyPlace = []accesstypes.PolicyScope{globalPolicy, everyDomainPolicy, placeT1, placeT2, placeT3}
)

// The words the tests below ask a snapshot about: every scope a check can be in, a tenant
// with no rows among them, the people and the roles the policies name, a role held on a
// record as the snapshot holds it, and the permissions and resources of the release.
var (
	placesScopes = []accesstypes.Scope{
		accesstypes.GlobalScope(), accesstypes.DomainScope("tenant1"), accesstypes.DomainScope("tenant2"),
		accesstypes.DomainScope("tenant3"), accesstypes.DomainScope("tenant9"),
	}
	placesUsers     = []string{"ana", "ben", "cy", "dee", "eve"}
	placesRoles     = []accesstypes.Role{"Clerk", "Chief", "Reader", "ProjectEditor", "Ghost", heldRoleName("ProjectEditor", "Projects")}
	placesPerms     = []accesstypes.Permission{"List", "Read", "Update", "Create", "Execute"}
	placesResources = []accesstypes.Resource{"Tasks", "Tasks.title", "Invoices", "Projects", "Reports", "CloseTask", "Archive"}
	// placesAdministrators are the roles whose holders administer a tenant in the tests
	// below.
	placesAdministrators = []accesstypes.Role{"Chief", "Reader"}
)

// placesRelease is the release of the tests below: the record tests' release, with a
// resource held for the whole application (Reports), so a role held there keeps a grant.
func placesRelease() recordRolesRelease {
	release := newRecordRolesRelease()
	release.list["List"] = append(release.list["List"], "Reports")
	release.scopes = map[accesstypes.Resource]accesstypes.PermissionScope{"Reports": accesstypes.GlobalPermissionScope}

	return release
}

// placesDefaults are the default roles of the tests below: the record tests' role file,
// whose ProjectEditor is held on a project and whose Reader is not.
func placesDefaults(t *testing.T, release PermissionCollection) *defaultRoles {
	t.Helper()

	defaults, err := compileDefaultRoles(release, mustParse(t, recordRolesFile), nil, fixtureAuth)
	if err != nil {
		t.Fatalf("compileDefaultRoles() error = %v", err)
	}

	return defaults
}

// sourceOf is the source of a whole read of records.
func sourceOf(records *policy.Records) *policySource {
	return newPolicySource(&policy.Changes{Places: policy.ByPlace(records), Whole: true})
}

// compiledWhole is the snapshot the engine compiles whole from the source at now, with
// what the engine sets on it.
func compiledWhole(t *testing.T, source *policySource, defaults *defaultRoles, release PermissionCollection, now time.Time) *snapshot {
	t.Helper()

	snap, findings, err := newSnapshotAt(source.records(), defaults, release, now, now)
	if err != nil {
		t.Fatalf("newSnapshotAt() error = %v", err)
	}
	snap.source = source
	snap.findings = findings
	snap.administrators = compileTenantAdministrators(source.records(), placesAdministrators)

	return snap
}

// snapshotView is what a snapshot answers about the words of the tests: each person's and
// each role's digest in each scope, and the decision with its conditions of each
// permission on each resource.
func snapshotView(s *snapshot) string {
	var b strings.Builder
	decisions := func(subject string, scope accesstypes.Scope, decide func(accesstypes.Permission) []resourceDecision) {
		for _, perm := range placesPerms {
			for i, decision := range decide(perm) {
				if decision.granted || len(decision.conditions) > 0 {
					fmt.Fprintf(&b, "%s %v %s %s: %v %q\n", subject, scope, perm, placesResources[i], decision.granted, decision.conditions)
				}
			}
		}
	}
	for _, scope := range placesScopes {
		for _, name := range placesUsers {
			user := accesstypes.User(name)
			fmt.Fprintf(&b, "user %s %v: %v\n", user, scope, s.userDigest(scope, user))
			decisions("user "+name, scope, func(perm accesstypes.Permission) []resourceDecision {
				return s.decideUserResources(user, scope, perm, placesResources...)
			})
		}
		for _, role := range placesRoles {
			fmt.Fprintf(&b, "role %s %v: %v\n", role, scope, s.roleDigest(scope, role))
			decisions("role "+string(role), scope, func(perm accesstypes.Permission) []resourceDecision {
				return s.decideRoleResources(role, scope, perm, placesResources...)
			})
		}
	}

	return b.String()
}

// findingTexts are the findings as the deploy check prints them, in order.
func findingTexts(findings []policyFinding) []string {
	texts := make([]string, 0, len(findings))
	for _, f := range findings {
		texts = append(texts, f.String())
	}

	return texts
}

// equalToWhole reports how the snapshot rebuilt differs from the whole compile at now,
// "" where it does not: the same answers, the same tenants in domains, the same findings
// in the same order, deeply equal administrators, and a window that holds at now and lies
// inside the whole compile's.
func equalToWhole(got, want *snapshot, now time.Time) string {
	var diffs []string
	if g, w := snapshotView(got), snapshotView(want); g != w {
		diffs = append(diffs, fmt.Sprintf("the answers differ:\nrebuilt:\n%s\nwhole:\n%s", g, w))
	}
	if g, w := slices.Sorted(maps.Keys(got.domains)), slices.Sorted(maps.Keys(want.domains)); !slices.Equal(g, w) {
		diffs = append(diffs, fmt.Sprintf("the tenants compiled = %v, want %v", g, w))
	}
	if g, w := findingTexts(got.findings), findingTexts(want.findings); !slices.Equal(g, w) {
		diffs = append(diffs, fmt.Sprintf("the findings = %q, want %q", g, w))
	}
	if !reflect.DeepEqual(got.administrators, want.administrators) {
		diffs = append(diffs, fmt.Sprintf("the administrators = %v, want %v", got.administrators, want.administrators))
	}
	if !got.holdsAt(now) || got.since.Before(want.since) || (!want.until.IsZero() && (got.until.IsZero() || got.until.After(want.until))) {
		diffs = append(diffs, fmt.Sprintf("the window [%v, %v) does not hold at %v inside the whole compile's [%v, %v)", got.since, got.until, now, want.since, want.until))
	}

	return strings.Join(diffs, "\n")
}

// changedSource answers the source after the places' rows became the ones given, as a
// read of what changed hands them to the engine: a place given no rows is answered empty.
func changedSource(before *policySource, rows map[accesstypes.PolicyScope]*policy.Records) *policySource {
	answered := make(map[accesstypes.PolicyScope]*policy.Records, len(rows))
	for place, records := range rows {
		if records == nil {
			records = &policy.Records{}
		}
		answered[place] = records
	}

	return before.with(&policy.Changes{Places: answered})
}

// copyRecords is a copy of the rows that shares no slice with them.
func copyRecords(records *policy.Records) *policy.Records {
	if records == nil {
		return &policy.Records{}
	}

	return &policy.Records{
		Grants:            slices.Clone(records.Grants),
		Memberships:       slices.Clone(records.Memberships),
		Roles:             slices.Clone(records.Roles),
		Groups:            slices.Clone(records.Groups),
		GroupMembers:      slices.Clone(records.GroupMembers),
		RecordMemberships: slices.Clone(records.RecordMemberships),
	}
}

// placesPolicy is the random policy's generator: the instant periods are drawn around,
// and the rows' vocabulary.
type placesPolicy struct {
	rng *rand.Rand
	now time.Time
}

// period draws a period: none, ended, under way, to come, or ending soon.
func (p *placesPolicy) period() accesstypes.Period {
	hour := func(n int) time.Time { return p.now.Add(time.Duration(n) * time.Hour) }
	switch p.rng.IntN(6) {
	case 0:
		return accesstypes.Period{Start: hour(-3), End: hour(-1)}
	case 1:
		return accesstypes.Period{Start: hour(-2), End: hour(2 + p.rng.IntN(3))}
	case 2:
		return accesstypes.Period{Start: hour(1 + p.rng.IntN(3))}
	case 3:
		return accesstypes.Period{End: hour(1 + p.rng.IntN(5))}
	default:
		return accesstypes.Period{}
	}
}

// grant draws a grant of a role or, now and then, a person's own, from a vocabulary with
// conditions in it, and grants the release cannot use: a permission not listed on a
// resource, a condition that reads what the release does not declare, and one that does
// not parse.
func (p *placesPolicy) grant(place accesstypes.PolicyScope, role accesstypes.Role) policy.Grant {
	shapes := []policy.Grant{
		{Perm: "List", Resource: "Tasks"},
		{Perm: "Read", Resource: "Tasks", Condition: "status = 'open'"},
		{Perm: "Read", Resource: "Tasks", Condition: "status = 'held'"},
		{Perm: "Update", Resource: "Tasks", Field: "title"},
		{Perm: "Update", Resource: "Tasks", Field: "*"},
		{Perm: "List", Resource: "Projects"},
		{Perm: "List", Resource: "Reports"},
		{Perm: "Read", Resource: "Invoices"},
		{Perm: "List", Resource: "Invoices", Condition: "region = 'north'"},
		{Perm: "Create", Resource: "Tasks", Condition: "status = "},
	}
	g := shapes[p.rng.IntN(len(shapes))]
	g.Scope = place
	g.Subject = roleSubject(string(role))
	if p.rng.IntN(6) == 0 {
		g.Subject = userSubject(p.user())
	}

	return g
}

func (p *placesPolicy) user() string {
	return placesUsers[p.rng.IntN(len(placesUsers))]
}

func (p *placesPolicy) role() accesstypes.Role {
	return []accesstypes.Role{"Clerk", "Chief", "Reader", "ProjectEditor", "Ghost"}[p.rng.IntN(5)]
}

// tenant draws one of the three tenants.
func (p *placesPolicy) tenant() accesstypes.PolicyScope {
	return []accesstypes.PolicyScope{placeT1, placeT2, placeT3}[p.rng.IntN(3)]
}

// The groups of the random policy: one kept for the whole application, and one kept in
// each of the first two tenants.
const (
	groupApp accesstypes.Group = "g-app"
	groupT1  accesstypes.Group = "g-t1"
	groupT2  accesstypes.Group = "g-t2"
)

// records draws a policy over the five places: custom roles with grants, people's roles
// with and without periods, the three groups with members with periods, groups' roles in
// each kind of place, roles on projects for people and for a tenant's group, and the
// shapes only a hand makes: a role a custom role row shadows, a group's role naming no
// group, and a tenant's group with a role in another tenant.
func (p *placesPolicy) records() *policy.Records {
	r := &policy.Records{}
	for _, place := range everyPlace {
		for _, role := range []accesstypes.Role{"Clerk", "Chief"} {
			if p.rng.IntN(3) == 0 {
				continue
			}
			r.Roles = append(r.Roles, policy.Role{Scope: place, Name: role})
			for range p.rng.IntN(3) {
				r.Grants = append(r.Grants, p.grant(place, role))
			}
		}
		if _, inTenant := place.Domain(); inTenant && p.rng.IntN(8) == 0 {
			r.Roles = append(r.Roles, policy.Role{Scope: place, Name: "Reader"})
		}
		for range p.rng.IntN(4) {
			r.Memberships = append(r.Memberships, policy.Membership{Scope: place, Member: userSubject(p.user()), Role: p.role(), Period: p.period()})
		}
	}
	r.Groups = []policy.Group{{ID: groupApp, Scope: globalPolicy}, {ID: groupT1, Scope: placeT1}, {ID: groupT2, Scope: placeT2}}
	for _, group := range []accesstypes.Group{groupApp, groupT1, groupT2} {
		for range 1 + p.rng.IntN(3) {
			r.GroupMembers = append(r.GroupMembers, policy.GroupMember{Group: group, User: accesstypes.User(p.user()), Period: p.period()})
		}
	}
	groupRole := func(group accesstypes.Group, place accesstypes.PolicyScope) {
		r.Memberships = append(r.Memberships, policy.Membership{Scope: place, Member: groupSubject(group), Role: p.role(), Period: p.period()})
	}
	for _, place := range everyPlace {
		if p.rng.IntN(3) == 0 && (place != everyDomainPolicy || p.rng.IntN(3) == 0) {
			groupRole(groupApp, place)
		}
	}
	if p.rng.IntN(2) == 0 {
		groupRole(groupT1, placeT1)
	}
	if p.rng.IntN(2) == 0 {
		groupRole(groupT2, placeT2)
	}
	if p.rng.IntN(5) == 0 {
		groupRole(groupT1, placeT2)
	}
	if p.rng.IntN(5) == 0 {
		groupRole("g-none", p.tenant())
	}
	for range p.rng.IntN(4) {
		r.RecordMemberships = append(r.RecordMemberships, p.recordRole())
	}

	return r
}

// recordRole draws a role on a project: a person's, or the group of the project's tenant
// or of the other tenant, of a role held on a project or one that is not.
func (p *placesPolicy) recordRole() policy.RecordMembership {
	tenant := []accesstypes.Domain{"tenant1", "tenant2"}[p.rng.IntN(2)]
	held := policy.RecordMembership{
		Scope:  accesstypes.NewRecordScope(tenant, "Projects", fmt.Sprintf("p-%d", p.rng.IntN(2))),
		Member: userSubject(p.user()),
		Role:   "ProjectEditor",
		Period: p.period(),
	}
	if p.rng.IntN(3) == 0 {
		held.Member = groupSubject([]accesstypes.Group{groupT1, groupT2}[p.rng.IntN(2)])
	}
	if p.rng.IntN(6) == 0 {
		held.Role = "Reader"
	}

	return held
}

// change makes one random change to the rows of the place, on a copy: a person's role
// given or taken, a period changed, a grant given or taken, a custom role made, a place in
// a group given or taken or its period changed, a group's role given or taken, a role on a
// project given or taken, or every row of the place taken.
func (p *placesPolicy) change(place accesstypes.PolicyScope, rows *policy.Records) *policy.Records {
	r := copyRecords(rows)
	_, inTenant := place.Domain()
	switch p.rng.IntN(10) {
	case 0:
		r.Memberships = append(r.Memberships, policy.Membership{Scope: place, Member: userSubject(p.user()), Role: p.role(), Period: p.period()})
	case 1:
		if len(r.Memberships) > 0 {
			r.Memberships = slices.Delete(r.Memberships, 0, 1)
		}
	case 2:
		if len(r.Memberships) > 0 {
			i := p.rng.IntN(len(r.Memberships))
			r.Memberships[i].Period = p.period()
		}
	case 3:
		r.Grants = append(r.Grants, p.grant(place, []accesstypes.Role{"Clerk", "Chief"}[p.rng.IntN(2)]))
	case 4:
		if len(r.Grants) > 0 {
			r.Grants = slices.Delete(r.Grants, len(r.Grants)-1, len(r.Grants))
		}
	case 5:
		r.Roles = append(r.Roles, policy.Role{Scope: place, Name: "Ghost"})
	case 6:
		if len(r.Groups) > 0 {
			group := r.Groups[p.rng.IntN(len(r.Groups))].ID
			switch {
			case len(r.GroupMembers) > 0 && p.rng.IntN(3) == 0:
				r.GroupMembers = slices.Delete(r.GroupMembers, 0, 1)
			case len(r.GroupMembers) > 0 && p.rng.IntN(2) == 0:
				r.GroupMembers[0].Period = p.period()
			default:
				r.GroupMembers = append(r.GroupMembers, policy.GroupMember{Group: group, User: accesstypes.User(p.user()), Period: p.period()})
			}
		}
	case 7:
		group := []accesstypes.Group{groupApp, groupT1, groupT2}[p.rng.IntN(3)]
		r.Memberships = append(r.Memberships, policy.Membership{Scope: place, Member: groupSubject(group), Role: p.role(), Period: p.period()})
	case 8:
		if inTenant {
			held := p.recordRole()
			held.Scope = accesstypes.NewRecordScope(must(place.Domain()), "Projects", "p-9")
			r.RecordMemberships = append(r.RecordMemberships, held)
		} else if len(r.Grants) > 0 {
			r.Grants = r.Grants[:0]
		}
	default:
		return &policy.Records{}
	}

	return r
}

// must answers the value of a lookup that the caller knows holds.
func must[T any](value T, _ bool) T {
	return value
}

// Test_snapshot_rebuilt_random holds a snapshot compiled again for the places that changed
// to the whole compile of the changed rows, over seeded random policies and random changes
// to the rows of one or two places. Where rebuilt answers a snapshot it is equal to the
// whole compile; and it answers one in at least a third of the rounds, so the test cannot
// pass by compiling whole every time.
func Test_snapshot_rebuilt_random(t *testing.T) {
	t.Parallel()

	const rounds = 300
	release := placesRelease()
	defaults := placesDefaults(t, release)
	seed := rand.Uint64()
	p := &placesPolicy{
		rng: rand.New(rand.NewPCG(seed, 7)),
		now: time.Date(2026, time.December, 1, 12, 0, 0, 0, time.UTC),
	}
	rebuiltRounds := 0
	for round := range rounds {
		before := sourceOf(p.records())
		cur := compiledWhole(t, before, defaults, release, p.now)

		changed := make(map[accesstypes.PolicyScope]*policy.Records)
		for range 1 + p.rng.IntN(2) {
			place := []accesstypes.PolicyScope{globalPolicy, everyDomainPolicy, placeT1, placeT1, placeT2, placeT2, placeT3, placeT3, placeT3}[p.rng.IntN(9)]
			if rows, ok := changed[place]; ok {
				changed[place] = p.change(place, rows)

				continue
			}
			changed[place] = p.change(place, before.places[place])
		}
		next := changedSource(before, changed)
		moved := slices.SortedFunc(maps.Keys(changed), policy.CompareScopes)
		at := p.now.Add(time.Duration(p.rng.IntN(30)) * time.Minute)

		got, ok := cur.rebuilt(next, moved, defaults, release, placesAdministrators, at)
		if !ok {
			continue
		}
		rebuiltRounds++
		if diff := equalToWhole(got, compiledWhole(t, next, defaults, release, at), at); diff != "" {
			t.Fatalf("seed %d round %d, places changed %v: the snapshot rebuilt is not the whole compile:\n%s\nrows before: %+v\nrows after: %+v",
				seed, round, moved, diff, before.records(), next.records())
		}
	}
	t.Logf("seed %d: rebuilt answered a snapshot in %d of %d rounds", seed, rebuiltRounds, rounds)
	if rebuiltRounds < rounds/3 {
		t.Errorf("seed %d: rebuilt answered a snapshot in %d of %d rounds, want at least a third", seed, rebuiltRounds, rounds)
	}
}

// placesFixture is the policy of the named cases below. Clerk lists Tasks in the first two
// tenants and ana and ben hold it there; cy is a Reader in the third; Chief lists Reports
// for the whole application and dee holds it there; the group kept for the whole
// application has ben and cy in it and holds Reader in the first two tenants.
func placesFixture() *policy.Records {
	clerk := func(place accesstypes.PolicyScope) policy.Grant {
		return policy.Grant{Scope: place, Subject: roleSubject("Clerk"), Perm: "List", Resource: "Tasks"}
	}

	return &policy.Records{
		Roles:  []policy.Role{{Scope: placeT1, Name: "Clerk"}, {Scope: placeT2, Name: "Clerk"}, {Scope: globalPolicy, Name: "Chief"}},
		Grants: []policy.Grant{clerk(placeT1), clerk(placeT2), {Scope: globalPolicy, Subject: roleSubject("Chief"), Perm: "List", Resource: "Reports"}},
		Memberships: []policy.Membership{
			{Scope: placeT1, Member: userSubject("ana"), Role: "Clerk"},
			{Scope: placeT2, Member: userSubject("ben"), Role: "Clerk"},
			{Scope: placeT3, Member: userSubject("cy"), Role: "Reader"},
			{Scope: globalPolicy, Member: userSubject("dee"), Role: "Chief"},
			{Scope: placeT1, Member: groupSubject(groupApp), Role: "Reader"},
			{Scope: placeT2, Member: groupSubject(groupApp), Role: "Reader"},
		},
		Groups:       []policy.Group{{ID: groupApp, Scope: globalPolicy}},
		GroupMembers: []policy.GroupMember{{Group: groupApp, User: "ben"}, {Group: groupApp, User: "cy"}},
	}
}

// Test_snapshot_rebuilt pins, case by case, which places a change compiles again and when
// rebuilt compiles nothing and leaves it to the whole compile. A snapshot it answers is
// equal to the whole compile of the changed rows.
func Test_snapshot_rebuilt(t *testing.T) {
	t.Parallel()

	release := placesRelease()
	defaults := placesDefaults(t, release)
	now := time.Date(2026, time.December, 1, 12, 0, 0, 0, time.UTC)
	add := func(rows *policy.Records, more *policy.Records) *policy.Records {
		r := copyRecords(rows)
		r.Roles = append(r.Roles, more.Roles...)
		r.Grants = append(r.Grants, more.Grants...)
		r.Memberships = append(r.Memberships, more.Memberships...)
		r.GroupMembers = append(r.GroupMembers, more.GroupMembers...)

		return r
	}
	tenant := func(snap *snapshot, domain accesstypes.Domain) *scopePolicy {
		return snap.domains[domain]
	}
	for _, tt := range []struct {
		name string
		// fixture is the policy before, placesFixture where nil.
		fixture func() *policy.Records
		// at is the instant rebuilt is asked for, now where zero.
		at     time.Time
		change func(places map[accesstypes.PolicyScope]*policy.Records) map[accesstypes.PolicyScope]*policy.Records
		// rebuilds says rebuilt answers a snapshot.
		rebuilds bool
		check    func(t *testing.T, before, got *snapshot)
	}{
		{
			name: "a role given in one tenant compiles that tenant alone",
			change: func(places map[accesstypes.PolicyScope]*policy.Records) map[accesstypes.PolicyScope]*policy.Records {
				return map[accesstypes.PolicyScope]*policy.Records{placeT1: add(places[placeT1], &policy.Records{Memberships: []policy.Membership{{Scope: placeT1, Member: userSubject("eve"), Role: "Clerk"}}})}
			},
			rebuilds: true,
			check: func(t *testing.T, before, got *snapshot) {
				t.Helper()
				if tenant(got, "tenant1") == tenant(before, "tenant1") {
					t.Error("tenant1 was not compiled again")
				}
				if tenant(got, "tenant2") != tenant(before, "tenant2") || tenant(got, "tenant3") != tenant(before, "tenant3") || got.global != before.global || got.every != before.every {
					t.Error("a place that did not change was compiled again")
				}
			},
		},
		{
			name: "a member added to a group of the whole application compiles the tenants it holds a role in",
			change: func(places map[accesstypes.PolicyScope]*policy.Records) map[accesstypes.PolicyScope]*policy.Records {
				return map[accesstypes.PolicyScope]*policy.Records{globalPolicy: add(places[globalPolicy], &policy.Records{GroupMembers: []policy.GroupMember{{Group: groupApp, User: "dee"}}})}
			},
			rebuilds: true,
			check: func(t *testing.T, before, got *snapshot) {
				t.Helper()
				if tenant(got, "tenant1") == tenant(before, "tenant1") || tenant(got, "tenant2") == tenant(before, "tenant2") {
					t.Error("a tenant the group holds a role in was not compiled again")
				}
				if tenant(got, "tenant3") != tenant(before, "tenant3") {
					t.Error("tenant3, where the group holds nothing, was compiled again")
				}
			},
		},
		{
			name: "a member added to a group of the whole application that holds a role in every tenant compiles nothing",
			fixture: func() *policy.Records {
				r := placesFixture()
				r.Memberships = append(r.Memberships, policy.Membership{Scope: everyDomainPolicy, Member: groupSubject(groupApp), Role: "Reader"})

				return r
			},
			change: func(places map[accesstypes.PolicyScope]*policy.Records) map[accesstypes.PolicyScope]*policy.Records {
				return map[accesstypes.PolicyScope]*policy.Records{globalPolicy: add(places[globalPolicy], &policy.Records{GroupMembers: []policy.GroupMember{{Group: groupApp, User: "dee"}}})}
			},
		},
		{
			name: "a row held in every tenant compiles nothing",
			change: func(map[accesstypes.PolicyScope]*policy.Records) map[accesstypes.PolicyScope]*policy.Records {
				return map[accesstypes.PolicyScope]*policy.Records{everyDomainPolicy: {Memberships: []policy.Membership{{Scope: everyDomainPolicy, Member: userSubject("eve"), Role: "Reader"}}}}
			},
		},
		{
			name: "a grant whose condition text is new compiles nothing",
			change: func(places map[accesstypes.PolicyScope]*policy.Records) map[accesstypes.PolicyScope]*policy.Records {
				return map[accesstypes.PolicyScope]*policy.Records{placeT1: add(places[placeT1], &policy.Records{Grants: []policy.Grant{
					{Scope: placeT1, Subject: roleSubject("Clerk"), Perm: "Read", Resource: "Tasks", Condition: "status = 'archived'"},
				}})}
			},
		},
		{
			name: "a grant whose names are all known compiles its tenant",
			change: func(places map[accesstypes.PolicyScope]*policy.Records) map[accesstypes.PolicyScope]*policy.Records {
				return map[accesstypes.PolicyScope]*policy.Records{placeT2: add(places[placeT2], &policy.Records{Grants: []policy.Grant{
					{Scope: placeT2, Subject: userSubject("eve"), Perm: "List", Resource: "Tasks"},
				}})}
			},
			rebuilds: true,
			check: func(t *testing.T, _, got *snapshot) {
				t.Helper()
				if !got.decideUserResources("eve", accesstypes.DomainScope("tenant2"), "List", "Tasks")[0].granted {
					t.Error("eve does not list Tasks in tenant2 after the grant")
				}
			},
		},
		{
			name: "a snapshot that does not hold at the instant compiles nothing",
			fixture: func() *policy.Records {
				r := placesFixture()
				r.Memberships = append(r.Memberships, policy.Membership{Scope: placeT3, Member: userSubject("eve"), Role: "Reader", Period: accesstypes.Period{End: now.Add(time.Hour)}})

				return r
			},
			at: now.Add(2 * time.Hour),
			change: func(places map[accesstypes.PolicyScope]*policy.Records) map[accesstypes.PolicyScope]*policy.Records {
				return map[accesstypes.PolicyScope]*policy.Records{placeT1: add(places[placeT1], &policy.Records{Memberships: []policy.Membership{{Scope: placeT1, Member: userSubject("eve"), Role: "Clerk"}}})}
			},
		},
		{
			name: "a tenant's orphaned role mended takes its finding and leaves another tenant's",
			fixture: func() *policy.Records {
				r := placesFixture()
				r.Memberships = append(r.Memberships,
					policy.Membership{Scope: placeT1, Member: userSubject("eve"), Role: "Ghost"},
					policy.Membership{Scope: placeT2, Member: userSubject("eve"), Role: "Ghost"})

				return r
			},
			change: func(places map[accesstypes.PolicyScope]*policy.Records) map[accesstypes.PolicyScope]*policy.Records {
				return map[accesstypes.PolicyScope]*policy.Records{placeT1: add(places[placeT1], &policy.Records{Roles: []policy.Role{{Scope: placeT1, Name: "Ghost"}}})}
			},
			rebuilds: true,
			check: func(t *testing.T, _, got *snapshot) {
				t.Helper()
				texts := strings.Join(findingTexts(got.findings), "\n")
				if strings.Contains(texts, "scope tenant1") || !strings.Contains(texts, "role Ghost is held by 1 user(s) in scope tenant2") {
					t.Errorf("the findings = %q, want tenant2's orphaned Ghost alone", texts)
				}
			},
		},
		{
			name: "a role given with an end sooner than the window's ends the window there",
			change: func(places map[accesstypes.PolicyScope]*policy.Records) map[accesstypes.PolicyScope]*policy.Records {
				return map[accesstypes.PolicyScope]*policy.Records{placeT1: add(places[placeT1], &policy.Records{Memberships: []policy.Membership{
					{Scope: placeT1, Member: userSubject("eve"), Role: "Clerk", Period: accesstypes.Period{End: now.Add(30 * time.Minute)}},
				}})}
			},
			rebuilds: true,
			check: func(t *testing.T, _, got *snapshot) {
				t.Helper()
				if !got.until.Equal(now.Add(30 * time.Minute)) {
					t.Errorf("the window ends %v, want %v", got.until, now.Add(30*time.Minute))
				}
			},
		},
		{
			name: "a tenant's administrator role given makes the person its administrator",
			change: func(places map[accesstypes.PolicyScope]*policy.Records) map[accesstypes.PolicyScope]*policy.Records {
				return map[accesstypes.PolicyScope]*policy.Records{placeT3: add(places[placeT3], &policy.Records{Memberships: []policy.Membership{{Scope: placeT3, Member: userSubject("eve"), Role: "Reader"}}})}
			},
			rebuilds: true,
			check: func(t *testing.T, _, got *snapshot) {
				t.Helper()
				if !got.administrators.administers("eve", "tenant3", now) {
					t.Error("eve does not administer tenant3 after the Reader role was given her there")
				}
			},
		},
		{
			name: "the last row of a tenant taken leaves it no entry",
			change: func(map[accesstypes.PolicyScope]*policy.Records) map[accesstypes.PolicyScope]*policy.Records {
				return map[accesstypes.PolicyScope]*policy.Records{placeT3: nil}
			},
			rebuilds: true,
			check: func(t *testing.T, _, got *snapshot) {
				t.Helper()
				if _, ok := got.domains["tenant3"]; ok {
					t.Error("tenant3 has an entry after its last row went")
				}
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fixture := placesFixture
			if tt.fixture != nil {
				fixture = tt.fixture
			}
			at := now
			if !tt.at.IsZero() {
				at = tt.at
			}
			before := sourceOf(fixture())
			cur := compiledWhole(t, before, defaults, release, now)
			changed := tt.change(before.places)
			next := changedSource(before, changed)
			moved := slices.SortedFunc(maps.Keys(changed), policy.CompareScopes)

			got, ok := cur.rebuilt(next, moved, defaults, release, placesAdministrators, at)
			if ok != tt.rebuilds {
				t.Fatalf("rebuilt() answered a snapshot = %v, want %v", ok, tt.rebuilds)
			}
			if !ok {
				return
			}
			if diff := equalToWhole(got, compiledWhole(t, next, defaults, release, at), at); diff != "" {
				t.Errorf("the snapshot rebuilt is not the whole compile:\n%s", diff)
			}
			if tt.check != nil {
				tt.check(t, cur, got)
			}
		})
	}
}

// Test_snapshot_known holds known to intern: over grants whose names the tables hold, it
// keeps and skips what intern keeps and skips; and it answers false for a grant it keeps
// that names a permission, a resource, a field or a condition text the tables do not hold.
func Test_snapshot_known(t *testing.T) {
	t.Parallel()

	release := placesRelease()
	defaults := placesDefaults(t, release)
	grant := func(perm accesstypes.Permission, resource, field, condition string) policy.Grant {
		return policy.Grant{Scope: placeT1, Subject: roleSubject("Clerk"), Perm: perm, Resource: resource, Field: field, Condition: condition}
	}
	held := []policy.Grant{
		grant("List", "Tasks", "", ""),
		grant("Read", "Tasks", "", "status = 'open'"),
		grant("Update", "Tasks", "title", ""),
		grant("Update", "Tasks", "*", ""),
	}
	snap, _, err := newSnapshot(&policy.Records{Grants: held}, defaults, release, time.Now())
	if err != nil {
		t.Fatalf("newSnapshot() error = %v", err)
	}

	// The held grants again, in another order, with three the release cannot use.
	asked := []policy.Grant{held[3], held[1], grant("Read", "Invoices", "", ""), held[0], grant("List", "Invoices", "", "region = 'north'"), held[2], grant("Create", "Tasks", "", "status = ")}
	kept, skipped, ok := snap.known(nil, asked, release, defaults.authName())
	fresh := &snapshot{perms: map[accesstypes.Permission]uint16{}, resources: map[string]uint16{}, condIDs: map[string]uint16{}}
	wantKept, wantSkipped, err := fresh.intern(nil, asked, release, defaults.authName())
	if err != nil {
		t.Fatalf("intern() error = %v", err)
	}
	if !ok {
		t.Error("known() answered false for grants whose names the tables hold")
	}
	if !reflect.DeepEqual(kept, wantKept) {
		t.Errorf("known() kept %v, want intern's %v", kept, wantKept)
	}
	skippedTexts := func(skipped []*SkippedGrant) []string {
		var texts []string
		for _, s := range skipped {
			texts = append(texts, s.String())
		}

		return texts
	}
	if got, want := skippedTexts(skipped), skippedTexts(wantSkipped); !slices.Equal(got, want) {
		t.Errorf("known() skipped %q, want intern's %q", got, want)
	}

	// A release that lists one more permission and one more field on Tasks: a grant of
	// either is kept, and the tables do not hold it. The release's own roles hold every
	// permission it listed before.
	wider := placesRelease()
	wider.list["Update"] = append(wider.list["Update"], "Tasks.notes")
	wider.list["Delete"] = []accesstypes.Resource{"Tasks"}
	for _, tt := range []struct {
		name    string
		grant   policy.Grant
		release PermissionCollection
	}{
		{name: "a permission", grant: grant("Delete", "Tasks", "", ""), release: wider},
		{name: "a resource", grant: grant("List", "Projects", "", ""), release: release},
		{name: "a field", grant: grant("Update", "Tasks", "notes", ""), release: wider},
		{name: "a condition text", grant: grant("Read", "Tasks", "", "status = 'held'"), release: release},
	} {
		if _, _, ok := snap.known(nil, []policy.Grant{held[0], tt.grant}, tt.release, defaults.authName()); ok {
			t.Errorf("known() answered true for a grant naming %s the tables do not hold", tt.name)
		}
	}
}

// Test_snapshot_rebuilt_accountRecords holds a rebuild of the whole application's place to
// the whole compile where a table's rows each belong to one account: every person there
// keeps what every account holds on their own rows, beside the roles a change gives them,
// a person the place held before and a person it did not, and a person a change takes a
// role from, who keeps their own rows and nothing of the role.
func Test_snapshot_rebuilt_accountRecords(t *testing.T) {
	t.Parallel()

	release := newAccountRecordsRelease()
	defaults, err := compileDefaultRoles(release, mustParse(t, RoleFile(fmt.Sprintf(accountRecordsRoles, fixtureAuth))), nil, fixtureAuth)
	if err != nil {
		t.Fatalf("compileDefaultRoles() error = %v", err)
	}
	now := time.Date(2026, time.December, 1, 12, 0, 0, 0, time.UTC)
	global := accesstypes.GlobalScope()
	users := []accesstypes.User{"dee", "eve", "fay"}
	resources := []accesstypes.Resource{"SavedFilters", "SavedFilters.name", "Manifests"}
	// view is what the snapshot answers each person in the whole application: the digest,
	// and each permission's decision on each resource with its conditions.
	view := func(s *snapshot) string {
		var b strings.Builder
		for _, user := range users {
			fmt.Fprintf(&b, "%s: %v\n", user, s.userDigest(global, user))
			for _, perm := range []accesstypes.Permission{"List", "Read", "Create", "Update"} {
				for i, decision := range s.decideUserResources(user, global, perm, resources...) {
					fmt.Fprintf(&b, "%s %s %s: %v %q\n", user, perm, resources[i], decision.granted, decision.conditions)
				}
			}
		}

		return b.String()
	}
	before := sourceOf(&policy.Records{Memberships: []policy.Membership{
		{Scope: globalPolicy, Member: userSubject("dee"), Role: "FilterAuditor"},
		{Scope: globalPolicy, Member: userSubject("fay"), Role: "FilterAuditor"},
	}})
	cur := compiledWhole(t, before, defaults, release, now)
	changed := map[accesstypes.PolicyScope]*policy.Records{globalPolicy: {Memberships: []policy.Membership{
		{Scope: globalPolicy, Member: userSubject("dee"), Role: "FilterAuditor"},
		{Scope: globalPolicy, Member: userSubject("dee"), Role: "ManifestReader"},
		{Scope: globalPolicy, Member: userSubject("eve"), Role: "ManifestReader"},
	}}}
	next := changedSource(before, changed)

	got, ok := cur.rebuilt(next, []accesstypes.PolicyScope{globalPolicy}, defaults, release, placesAdministrators, now)
	if !ok {
		t.Fatal("rebuilt() answered no snapshot for a role given in the whole application")
	}
	if g, w := view(got), view(compiledWhole(t, next, defaults, release, now)); g != w {
		t.Errorf("the snapshot rebuilt is not the whole compile:\nrebuilt:\n%s\nwhole:\n%s", g, w)
	}
	for _, user := range []accesstypes.User{"dee", "eve"} {
		if !got.decideUserResources(user, global, "List", "Manifests")[0].granted {
			t.Errorf("%s does not list Manifests after ManifestReader was given them", user)
		}
	}
	if got.decideUserResources("fay", global, "List", "SavedFilters")[0].granted {
		t.Error("fay still lists every saved filter after FilterAuditor was taken from them")
	}
	for name, s := range map[string]*snapshot{"the whole compile": cur, "the rebuild": got} {
		if d := s.decideRoleResources(accountRoleName, global, "Read", "SavedFilters")[0]; d.granted || len(d.conditions) > 0 {
			t.Errorf("%s: a session as %s reads SavedFilters: %v %q, want nothing", name, accountRoleName, d.granted, d.conditions)
		}
		if s.roleHasGrants(global, accountRoleName) {
			t.Errorf("%s: %s holds grants in the whole application, want none: no session runs as it", name, accountRoleName)
		}
	}
	for _, user := range users {
		if d := got.decideUserResources(user, global, "Read", "SavedFilters")[0]; !slices.Equal(d.conditions, []string{accountCondition}) {
			t.Errorf("%s's Read on SavedFilters = %v %q, want their own rows under %q", user, d.granted, d.conditions, accountCondition)
		}
	}
}
