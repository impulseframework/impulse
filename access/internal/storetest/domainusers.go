package storetest

import (
	"fmt"
	// math/rand/v2 draws the domain users' sequence from a seed printed on failure, so a
	// failure can be run again: a reproducible test, not a secret, so the scan's crypto/rand
	// advice does not apply here.
	// nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/go-playground/errors/v5"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/access/internal/policy"
	"github.com/impulseframework/impulse/accesstypes"
)

// DomainUserRows reads every row of the store's table of each domain's users, with its
// period, as the store's own test reads the table.
type DomainUserRows func(t *testing.T) []access.DomainUser

// The fixtures of the domain users' sequence: three tenants, three records, five people,
// two groups kept in a tenant and two kept for the whole application, the custom roles the
// sequence deletes and makes again, and the roles given by name alone.
var (
	north = accesstypes.DomainPolicyScope("north")
	south = accesstypes.DomainPolicyScope("south")
	east  = accesstypes.DomainPolicyScope("east")

	duScopes  = []accesstypes.PolicyScope{north, south, east, everyDomain, globalScope}
	duRecords = []accesstypes.RecordScope{
		accesstypes.NewRecordScope("north", "Projects", "p-1"),
		accesstypes.NewRecordScope("north", "Projects", "p-2"),
		accesstypes.NewRecordScope("south", "Projects", "p-1"),
	}
	duUsers  = []accesstypes.User{"una", "vic", "wes", "xia", "yan"}
	duGroups = []policy.GroupRow{
		{Group: policy.Group{ID: "7f2f6a52-6c63-4a7a-9c1e-00000000000e", Scope: north}, Name: "North crew", Description: "The people who work in the north."},
		{Group: policy.Group{ID: "7f2f6a52-6c63-4a7a-9c1e-00000000000f", Scope: south}, Name: "South crew", Description: "The people who work in the south."},
		{Group: policy.Group{ID: "7f2f6a52-6c63-4a7a-9c1e-000000000010", Scope: globalScope}, Name: "Support", Description: "The application's support staff."},
		{Group: policy.Group{ID: "7f2f6a52-6c63-4a7a-9c1e-000000000011", Scope: globalScope}, Name: "Auditors", Description: "The application's auditors."},
	}
	// duCustomRoles are the custom roles of the sequence, each where it is held.
	duCustomRoles = []policy.Role{
		{Scope: north, Name: clerk},
		{Scope: south, Name: clerk},
		{Scope: everyDomain, Name: support},
		{Scope: globalScope, Name: auditor},
	}
	duRoles = []accesstypes.Role{clerk, support, auditor, chief}
)

const (
	clerk    = accesstypes.Role("Clerk")
	support  = accesstypes.Role("Support")
	auditor  = accesstypes.Role("Auditor")
	reviewer = accesstypes.Role("Reviewer")

	// duSteps is how many random changes the sequence makes after its scripted ones.
	duSteps = 300
)

// RunDomainUsers holds a store to the table of each domain's users, against an empty,
// ready store: after every change through access.Store, the table holds exactly the rows
// that the rules of the table (access.DomainUserOf, DomainUsersOfPlace,
// DomainUsersOfGroupRole and DomainUserOnRecord) answer from the source rows read back
// through the store, each with its period. The rows that have ended are held to it too,
// so the rows a role's deletion takes with the ended holdings are seen to go. The
// sequence opens with the scripted cases (a role's deletion with ended holdings, in one
// domain and in every domain, a group's and a record's deletion) and goes on with
// hundreds of random changes: every insert and every delete, periods open, past, present
// and future. Its seed is printed on failure.
func RunDomainUsers(t *testing.T, store access.Store, rows DomainUserRows) {
	t.Helper()

	seed := rand.Uint64() //nolint:gosec // the seed of a test's sequence of changes, printed so a failure can be run again
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("the domain users' sequence ran from seed %d", seed)
		}
	})
	s := &domainUsersRun{t: t, store: store, rows: rows, periods: newPeriods()}
	s.scripted()
	rng := rand.New(rand.NewPCG(seed, seed)) //nolint:gosec // a test's sequence of changes, seeded so a failure can be run again

	for step := range duSteps {
		what, err := s.change(rng)
		if err != nil && !isRefusal(err) {
			t.Fatalf("step %d, %s: error = %v", step, what, err)
		}
		s.check(fmt.Sprintf("step %d, %s", step, what))
	}
}

// CheckDomainUsers fails the test where the store's table of each domain's users holds
// other rows than the rules of the table answer from the source rows read back through
// the store: the check RunDomainUsers makes after each change, for a store's own test of
// changes it makes another way. after says what was done last.
func CheckDomainUsers(t *testing.T, store access.Store, rows DomainUserRows, after string) {
	t.Helper()

	s := &domainUsersRun{t: t, store: store, rows: rows}
	s.check(after)
}

// domainUsersRun is one run of the sequence: the store, the reader of its table, the
// periods the changes are made with, and the source rows as the last check read them.
type domainUsersRun struct {
	t       *testing.T
	store   access.Store
	rows    DomainUserRows
	periods periods
	last    *policy.Records
}

// scripted makes the changes every run makes, checking the table after each: the custom
// roles and the groups, a role's deletion that takes ended holdings with it in one domain
// and in every domain, a record's roles deleted together, and a group deleted with its
// members and its roles.
func (s *domainUsersRun) scripted() {
	ctx := s.t.Context()
	p := s.periods
	supportCrew, auditors := duGroups[2].ID, duGroups[3].ID
	steps := []struct {
		what string
		do   func() error
	}{
		{"the custom roles are made", func() error {
			for _, r := range duCustomRoles {
				if err := s.store.InsertRole(ctx, r.Scope, r.Name, "A role of the sequence."); err != nil {
					return errors.Wrap(err, "access.Store.InsertRole()")
				}
			}

			return nil
		}},
		{"the groups are made", func() error {
			for i := range duGroups {
				if _, err := s.store.InsertGroup(ctx, &duGroups[i]); err != nil {
					return errors.Wrap(err, "access.Store.InsertGroup()")
				}
			}

			return nil
		}},
		{"a role of one's own that has ended", func() error {
			return s.store.InsertCustomUserRole(ctx, north, "una", clerk, p.ended, "", nil)
		}},
		{"a place in an application-wide group", func() error {
			return s.store.InsertGroupMember(ctx, supportCrew, "vic", accesstypes.Period{})
		}},
		{"the group's role in one domain, ended", func() error {
			return s.store.InsertCustomGroupRole(ctx, supportCrew, north, clerk, p.ended)
		}},
		{"a role in one domain read from every domain's row, ended", func() error {
			return s.store.InsertCustomUserRole(ctx, east, "xia", support, p.ended, "", nil)
		}},
		{"a place in a second application-wide group", func() error {
			return s.store.InsertGroupMember(ctx, auditors, "yan", p.current)
		}},
		{"the group's role in one domain read from every domain's row, ended", func() error {
			return s.store.InsertCustomGroupRole(ctx, auditors, east, support, p.ended)
		}},
		{"a role given ahead of time", func() error {
			return s.store.InsertUserRole(ctx, south, "wes", chief, p.upcoming, "", nil)
		}},
		{"the role in one domain deleted with its ended holdings", func() error {
			return s.deleted(north, clerk)
		}},
		{"the role in every domain deleted with its ended holdings in one domain", func() error {
			return s.deleted(everyDomain, support)
		}},
		{"the roles are made again", func() error {
			if err := s.store.InsertRole(ctx, north, clerk, "A role of the sequence."); err != nil {
				return errors.Wrap(err, "access.Store.InsertRole()")
			}

			return s.store.InsertRole(ctx, everyDomain, support, "A role of the sequence.")
		}},
		{"a role on a record", func() error {
			return s.store.InsertRecordUserRole(ctx, duRecords[0], "una", reviewer, p.current)
		}},
		{"a second role on the record", func() error {
			return s.store.InsertRecordUserRole(ctx, duRecords[0], "vic", reviewer, accesstypes.Period{})
		}},
		{"a group's role on the record", func() error {
			return s.store.InsertRecordGroupRole(ctx, duGroups[0].ID, duRecords[0], reviewer, accesstypes.Period{})
		}},
		{"the record's roles deleted together", func() error {
			return s.store.DeleteRecordRoles(ctx, duRecords[0])
		}},
		{"a place in a group kept in one domain", func() error {
			return s.store.InsertGroupMember(ctx, duGroups[0].ID, "wes", p.upcoming)
		}},
		{"the group's role every member holds", func() error {
			return s.store.InsertGroupRole(ctx, supportCrew, everyDomain, support, p.current)
		}},
		{"a second member of the group", func() error {
			return s.store.InsertGroupMember(ctx, supportCrew, "xia", p.upcoming)
		}},
		{"the group deleted with its members and its roles", func() error {
			if _, err := s.store.DeleteGroup(ctx, supportCrew); err != nil {
				return errors.Wrap(err, "access.Store.DeleteGroup()")
			}
			if _, err := s.store.InsertGroup(ctx, &duGroups[2]); err != nil {
				return errors.Wrap(err, "access.Store.InsertGroup()")
			}

			return nil
		}},
	}
	for _, step := range steps {
		if err := step.do(); err != nil {
			s.t.Fatalf("%s: error = %v", step.what, err)
		}
		s.check(step.what)
	}
}

// deleted deletes the custom role and fails where the store did not.
func (s *domainUsersRun) deleted(scope accesstypes.PolicyScope, role accesstypes.Role) error {
	deleted, err := s.store.DeleteRole(s.t.Context(), scope, role)
	if err != nil {
		return errors.Wrap(err, "access.Store.DeleteRole()")
	}
	if !deleted {
		return errors.Newf("DeleteRole(%s, %q) deleted no row", scope, role)
	}

	return nil
}

// duPicks is what one random change of the sequence may name, picked before the change is.
type duPicks struct {
	user   accesstypes.User
	group  policy.GroupRow
	period accesstypes.Period
	scope  accesstypes.PolicyScope
	role   accesstypes.Role
	record accesstypes.RecordScope
	// held is where a role given to the group is held.
	held accesstypes.PolicyScope
}

// change makes one random change through the store and says what it was. The error is
// the store's: a refusal the store makes by its contract (a group or a role that is not
// there, a role still held) is one the sequence expects.
func (s *domainUsersRun) change(rng *rand.Rand) (string, error) {
	c := &duPicks{}
	c.user = pick(rng, duUsers)
	c.group = pick(rng, duGroups)
	c.period = pick(rng, []accesstypes.Period{{}, s.periods.ended, s.periods.upcoming, s.periods.current, {End: s.periods.current.End}, {Start: s.periods.upcoming.Start}})
	c.scope = pick(rng, duScopes)
	c.role = pick(rng, duRoles)
	c.record = pick(rng, duRecords)
	c.held = s.groupScope(rng, &c.group)

	n := rng.IntN(17)
	if n < 10 {
		return s.changeHeld(rng, c, n)
	}

	return s.changeRoleOrRecord(rng, c, n)
}

// changeHeld makes change n of the first ten: a person's role, a group, a place in a group
// or a group's role, given or taken.
func (s *domainUsersRun) changeHeld(rng *rand.Rand, c *duPicks, n int) (string, error) {
	ctx := s.t.Context()
	user, group, period, scope, role, held := c.user, &c.group, c.period, c.scope, c.role, c.held

	switch n {
	case 0:
		return fmt.Sprintf("InsertUserRole(%s, %s, %s)", scope, user, role), s.store.InsertUserRole(ctx, scope, user, role, period, "", nil)
	case 1:
		return fmt.Sprintf("InsertCustomUserRole(%s, %s, %s)", scope, user, role), s.store.InsertCustomUserRole(ctx, scope, user, role, period, "", nil)
	case 2:
		m, ok := pickHeld(rng, s.last.Memberships, policy.SubjectUser)
		if !ok {
			return "DeleteUserRole() of none", nil
		}

		return fmt.Sprintf("DeleteUserRole(%s, %s, %s)", m.Scope, m.Member.Name, m.Role), s.store.DeleteUserRole(ctx, m.Scope, accesstypes.User(m.Member.Name), m.Role, nil)
	case 3:
		_, err := s.store.InsertGroup(ctx, group)

		return fmt.Sprintf("InsertGroup(%s)", group.Name), err
	case 4:
		_, err := s.store.DeleteGroup(ctx, group.ID)

		return fmt.Sprintf("DeleteGroup(%s)", group.Name), err
	case 5:
		return fmt.Sprintf("InsertGroupMember(%s, %s)", group.Name, user), s.store.InsertGroupMember(ctx, group.ID, user, period)
	case 6:
		if len(s.last.GroupMembers) == 0 {
			return "DeleteGroupMember() of none", nil
		}
		place := pick(rng, s.last.GroupMembers)

		return fmt.Sprintf("DeleteGroupMember(%s, %s)", place.Group, place.User), s.store.DeleteGroupMember(ctx, place.Group, place.User)
	case 7:
		return fmt.Sprintf("InsertGroupRole(%s, %s, %s)", group.Name, held, role), s.store.InsertGroupRole(ctx, group.ID, held, role, period)
	case 8:
		return fmt.Sprintf("InsertCustomGroupRole(%s, %s, %s)", group.Name, held, role), s.store.InsertCustomGroupRole(ctx, group.ID, held, role, period)
	default:
		m, ok := pickHeld(rng, s.last.Memberships, policy.SubjectGroup)
		if !ok {
			return "DeleteGroupRole() of none", nil
		}

		return fmt.Sprintf("DeleteGroupRole(%s, %s, %s)", m.Member.Name, m.Scope, m.Role), s.store.DeleteGroupRole(ctx, accesstypes.Group(m.Member.Name), m.Scope, m.Role)
	}
}

// changeRoleOrRecord makes change n of the last seven: a custom role made or deleted, or a
// role on a record given or taken, one at a time or all the record's together.
func (s *domainUsersRun) changeRoleOrRecord(rng *rand.Rand, c *duPicks, n int) (string, error) {
	ctx := s.t.Context()
	user, period, record := c.user, c.period, c.record

	switch n {
	case 10:
		r := pick(rng, duCustomRoles)

		return fmt.Sprintf("InsertRole(%s, %s)", r.Scope, r.Name), s.store.InsertRole(ctx, r.Scope, r.Name, "A role of the sequence.")
	case 11:
		r := pick(rng, duCustomRoles)
		_, err := s.store.DeleteRole(ctx, r.Scope, r.Name)

		return fmt.Sprintf("DeleteRole(%s, %s)", r.Scope, r.Name), err
	case 12:
		return fmt.Sprintf("InsertRecordUserRole(%s, %s)", record, user), s.store.InsertRecordUserRole(ctx, record, user, reviewer, period)
	case 13:
		rm, ok := pickHeldOnRecord(rng, s.last.RecordMemberships, policy.SubjectUser)
		if !ok {
			return "DeleteRecordUserRole() of none", nil
		}

		return fmt.Sprintf("DeleteRecordUserRole(%s, %s)", rm.Scope, rm.Member.Name), s.store.DeleteRecordUserRole(ctx, rm.Scope, accesstypes.User(rm.Member.Name), rm.Role)
	case 14:
		keeper := duGroups[0].ID
		if record.Domain() == "south" {
			keeper = duGroups[1].ID
		}

		return fmt.Sprintf("InsertRecordGroupRole(%s, %s)", keeper, record), s.store.InsertRecordGroupRole(ctx, keeper, record, reviewer, period)
	case 15:
		rm, ok := pickHeldOnRecord(rng, s.last.RecordMemberships, policy.SubjectGroup)
		if !ok {
			return "DeleteRecordGroupRole() of none", nil
		}

		return fmt.Sprintf("DeleteRecordGroupRole(%s, %s)", rm.Member.Name, rm.Scope), s.store.DeleteRecordGroupRole(ctx, accesstypes.Group(rm.Member.Name), rm.Scope, rm.Role)
	default:
		return fmt.Sprintf("DeleteRecordRoles(%s)", record), s.store.DeleteRecordRoles(ctx, record)
	}
}

// groupScope answers where the group's role is held: a group kept in one tenant holds
// roles there alone, and an application-wide group anywhere.
func (s *domainUsersRun) groupScope(rng *rand.Rand, group *policy.GroupRow) accesstypes.PolicyScope {
	if _, oneDomain := group.Scope.Domain(); oneDomain {
		return group.Scope
	}

	return pick(rng, duScopes)
}

// check reads the source rows back through the store and the table through the reader,
// and fails where the table holds other rows than the rules answer.
func (s *domainUsersRun) check(after string) {
	s.t.Helper()

	records, err := s.store.ReadPolicy(s.t.Context())
	if err != nil {
		s.t.Fatalf("after %s: ReadPolicy() error = %v", after, err)
	}
	s.last = records
	want := domainUsersOf(s.t, records)
	got := s.rows(s.t)
	sortDomainUsers(got)
	if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
		s.t.Fatalf("after %s, the table of each domain's users (-want +got):\n%s", after, diff)
	}
}

// domainUsersOf answers the rows the rules of the table answer from the source rows, in
// the order of the table's key: a row for each person's own role, for each place in a
// group with the roles the group holds, and for each person's role on a record.
func domainUsersOf(t *testing.T, records *policy.Records) []access.DomainUser {
	t.Helper()

	type columns struct{ kind, axis, domain string }
	kept := make(map[accesstypes.Group]columns, len(records.Groups))
	for _, g := range records.Groups {
		kind, axis, domain, err := policy.GroupColumns(g.Scope)
		if err != nil {
			t.Fatalf("policy.GroupColumns(%s) error = %v", g.Scope, err)
		}
		kept[g.ID] = columns{kind: kind, axis: axis, domain: domain}
	}
	roles := make(map[accesstypes.Group]map[access.GroupRoleKey]accesstypes.Period)
	var want []access.DomainUser
	for i := range records.Memberships {
		m := &records.Memberships[i]
		switch m.Member.Kind {
		case policy.SubjectUser:
			if row, ok := access.DomainUserOf(new(access.NewMembershipKey(m.Scope, accesstypes.User(m.Member.Name), m.Role)), m.Period); ok {
				want = append(want, row)
			}
		case policy.SubjectGroup:
			group := accesstypes.Group(m.Member.Name)
			if roles[group] == nil {
				roles[group] = make(map[access.GroupRoleKey]accesstypes.Period)
			}
			roles[group][access.NewGroupRoleKey(group, m.Scope, m.Role)] = m.Period
		case policy.SubjectRole:
		}
	}
	for _, place := range records.GroupMembers {
		c := kept[place.Group]
		want = append(want, access.DomainUsersOfPlace(c.kind, c.axis, c.domain, &access.GroupMemberKey{Group: place.Group, User: place.User}, place.Period, roles[place.Group])...)
	}
	for i := range records.RecordMemberships {
		if rm := &records.RecordMemberships[i]; rm.Member.Kind == policy.SubjectUser {
			want = append(want, access.DomainUserOnRecord(new(access.NewRecordMembershipKey(rm.Scope, accesstypes.User(rm.Member.Name), rm.Role)), rm.Period))
		}
	}
	sortDomainUsers(want)

	return want
}

// sortDomainUsers puts rows in the order of the table's key.
func sortDomainUsers(rows []access.DomainUser) {
	slices.SortFunc(rows, func(a, b access.DomainUser) int {
		for _, c := range [][2]string{
			{a.Kind, b.Kind},
			{a.Axis, b.Axis},
			{a.Domain, b.Domain},
			{string(a.User), string(b.User)},
			{string(a.Group), string(b.Group)},
			{string(a.Role), string(b.Role)},
			{a.Resource, b.Resource},
			{a.Record, b.Record},
		} {
			if n := strings.Compare(c[0], c[1]); n != 0 {
				return n
			}
		}

		return 0
	})
}

// isRefusal reports whether err is a refusal the store makes by its contract.
func isRefusal(err error) bool {
	for _, refusal := range []error{policy.ErrNoGroup, policy.ErrNoRole, policy.ErrStillAssigned, policy.ErrHeldByGroup, policy.ErrHeldInDomain} {
		if errors.Is(err, refusal) {
			return true
		}
	}

	return false
}

// pick answers one of values at random.
func pick[T any](rng *rand.Rand, values []T) T {
	return values[rng.IntN(len(values))]
}

// pickHeld answers one of the memberships of the subject's kind at random, false where
// there is none.
func pickHeld(rng *rand.Rand, memberships []policy.Membership, kind policy.SubjectKind) (policy.Membership, bool) {
	var held []policy.Membership
	for i := range memberships {
		if memberships[i].Member.Kind == kind {
			held = append(held, memberships[i])
		}
	}
	if len(held) == 0 {
		return policy.Membership{}, false
	}

	return pick(rng, held), true
}

// pickHeldOnRecord answers one of the roles held on a record by the subject's kind at
// random, false where there is none.
func pickHeldOnRecord(rng *rand.Rand, memberships []policy.RecordMembership, kind policy.SubjectKind) (policy.RecordMembership, bool) {
	var held []policy.RecordMembership
	for i := range memberships {
		if memberships[i].Member.Kind == kind {
			held = append(held, memberships[i])
		}
	}
	if len(held) == 0 {
		return policy.RecordMembership{}, false
	}

	return pick(rng, held), true
}
