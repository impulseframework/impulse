package integration

import (
	"context"
	"fmt"
	"math/big"

	// math/rand/v2 draws the sequence of changes from a seed logged on failure, so a failure
	// can be run again: a reproducible test, not a secret, so the scan's crypto/rand advice
	// does not apply here.
	// nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/civil"
	"cloud.google.com/go/spanner"
	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/eventsource"
	"github.com/impulseframework/impulse/httpio"
	"github.com/impulseframework/impulse/lodestar/pkg/auth/crew"
	"github.com/impulseframework/impulse/lodestar/pkg/auth/members"
	"github.com/impulseframework/impulse/lodestar/pkg/identity/crewidentity"
	"github.com/impulseframework/impulse/lodestar/pkg/identity/membersidentity"
	"github.com/impulseframework/impulse/lodestar/pkg/resources"
	"github.com/impulseframework/impulse/resource"
)

// The size of each auth's sequence of changes: how many random changes it makes after
// its opening, how many of all its changes may begin or end two seconds ahead (the
// opening's two among them), how far ahead that is, how long a check waits past such a
// bound before it reads again, and how many removes a delete may take before the test
// calls it stuck.
const (
	duCrewSteps    = 320
	duMembersSteps = 160
	duTimedMost    = 4
	duTimedAhead   = 2 * time.Second
	duPastBound    = 250 * time.Millisecond
	duRemovesMost  = 50
)

// The roles the sequences give: roles of a tenant, given in one tenant or in every one;
// a role of the whole application, which makes nobody one of a tenant's people; and the
// roles held on a mission.
var (
	duCrewRoles         = []accesstypes.Role{"Cadet", "Pilot", "Veteran"}
	duCrewGlobalRole    = accesstypes.Role("CrewCommon")
	duMissionRoles      = []accesstypes.Role{"MissionObserver", "MissionLead"}
	duMembersRoles      = []accesstypes.Role{"ClientPortal"}
	duMembersGlobalRole = accesstypes.Role("ClientAccount")
)

// TestDomainUsers_answerWhatTheUnionAnswers holds each auth's table of a tenant's people
// to the union the lists read a tenant's people from before the table: after every
// change, the distinct tenant and person pairs the table counts now are the pairs the
// union counts now. The union is the test's own copy of it, without the branch of the
// people a tenant's directory signs in, who are no rows of the table. Both are read in
// one snapshot at one instant, without the join to the accounts, so a row that outlives
// its account shows too. After every change it holds the world's running engine, which
// reads again only the sectors whose changed row moved, to an engine opened fresh on the
// same database, which reads the whole store: the two answer every person of the run the
// same roles and the same permissions, in every sector of the run and across the
// application. So every write of the generated store and of the permission store, in the
// order an application makes them, writes the changed rows it should.
//
// Each auth runs a seeded sequence of some hundreds of changes, made through the
// identity manager's methods and through the permission engine (access.UserManager)
// alike: roles in a tenant, in every tenant and in the whole application, and for the
// crew places in a tenant's group and in a group of the whole application, groups' roles
// in a tenant and in every tenant, and roles on missions; each given with a period open,
// past, under way or to come, or beginning or ending two seconds ahead, and each taken
// away again; a group's delete, an account's delete, and once a tenant's delete. The
// sequence opens by giving a role with each kind of period, and a change the library
// refuses is counted and the sequence goes on; every kind of change is made at least
// once. Where a period begins or ends two seconds ahead, the check runs again once the
// bound has passed, with no write between. The seed is printed on failure.
func TestDomainUsers_answerWhatTheUnionAnswers(t *testing.T) {
	t.Parallel()

	seed := rand.Uint64() //nolint:gosec // the seed of a test's sequence of changes, printed so a failure can be run again
	for _, tt := range []struct {
		auth  string
		steps int
	}{
		{auth: "crew", steps: duCrewSteps},
		{auth: "members", steps: duMembersSteps},
	} {
		t.Run(tt.auth, func(t *testing.T) {
			t.Parallel()

			t.Cleanup(func() {
				if t.Failed() {
					t.Logf("the %s sequence ran from seed %d", tt.auth, seed)
				}
			})
			r := newDomainUsersRun(t, tt.auth, seed)
			r.run(tt.steps)
		})
	}
}

// duPeriod is a period a change gives, by the name the test counts it under: the zero
// time is no bound. timed says it begins or ends two seconds ahead.
type duPeriod struct {
	name       string
	start, end time.Time
	timed      bool
}

// startsAt is the period's start as a method's request names it.
func (p duPeriod) startsAt() *time.Time {
	if p.start.IsZero() {
		return nil
	}

	return &p.start
}

// endsAt is the period's end as a method's request names it.
func (p duPeriod) endsAt() *time.Time {
	if p.end.IsZero() {
		return nil
	}

	return &p.end
}

// period is the period as the permission engine takes it.
func (p duPeriod) period() accesstypes.Period {
	return accesstypes.Period{Start: p.start, End: p.end}
}

// bound is the instant the check reads again after, for a period that begins or ends two
// seconds ahead; the zero time for any other.
func (p duPeriod) bound() time.Time {
	switch {
	case !p.timed:
		return time.Time{}
	case !p.start.IsZero():
		return p.start
	default:
		return p.end
	}
}

// duGroup is a group of the sequence, with the scope it is kept in.
type duGroup struct {
	id   impulse.UUID
	kept accesstypes.PolicyScope
}

// duRole is a role the sequence gave a person.
type duRole struct {
	scope accesstypes.PolicyScope
	user  impulse.UUID
	role  accesstypes.Role
}

// duPlace is a place in a group the sequence gave a person.
type duPlace struct {
	group, user impulse.UUID
}

// duGroupRole is a role the sequence gave a group.
type duGroupRole struct {
	group impulse.UUID
	scope accesstypes.PolicyScope
	role  accesstypes.Role
}

// duMission is a mission, by its id and its sector.
type duMission struct {
	id, sector string
}

// at is the mission as a role held on it names it.
func (m duMission) at() accesstypes.RecordScope {
	return accesstypes.NewRecordScope(accesstypes.Domain(m.sector), "Missions", m.id)
}

// duOnRecord is a role on a mission the sequence gave a person.
type duOnRecord struct {
	mission duMission
	user    impulse.UUID
	role    accesstypes.Role
}

// duChange is one kind of change of the sequence, picked by its weight. make makes one
// and answers what it was and, for a period that begins or ends two seconds ahead, the
// bound.
type duChange struct {
	weight int
	make   func() (what string, bound time.Time)
}

// domainUsersRun is one auth's run of the sequence: the world it changes, the two
// statements it compares, what it has made and given, and the changes it counted.
type domainUsersRun struct {
	t      *testing.T
	w      *identityWorld
	auth   string
	prefix string
	engine access.UserManager
	rng    *rand.Rand
	union  string
	table  string
	step   int

	sectors    []string
	drift      string
	people     []impulse.UUID
	groups     []duGroup
	missions   []duMission
	given      []duRole
	places     []duPlace
	groupRoles []duGroupRole
	onRecords  []duOnRecord

	made     int
	timed    int
	turns    map[string]int
	accepted map[string]int
	refused  map[string]int
	periods  map[string]int
}

// newDomainUsersRun builds the world of one auth's run: the seeded sectors and a sector
// of the run's own with a mission in it (the drift, which the run deletes), accounts of
// the auth's for the people it changes, and for the crew a group kept in each sector and
// two kept for the whole application.
func newDomainUsersRun(t *testing.T, auth string, seed uint64) *domainUsersRun {
	t.Helper()

	w := newIdentityWorld(t)
	r := &domainUsersRun{
		t: t, w: w, auth: auth, prefix: crew.TablePrefix, engine: w.engine.UserManager(),
		rng:      rand.New(rand.NewPCG(seed, uint64(len(auth)))), //nolint:gosec // a test's sequence of changes, seeded so a failure can be run again
		accepted: make(map[string]int), refused: make(map[string]int), periods: make(map[string]int), turns: make(map[string]int),
	}
	if auth == "members" {
		r.prefix, r.engine = members.TablePrefix, w.members.UserManager()
	}
	r.union, r.table = duUnion(r.prefix, r.crew()), duTable(r.prefix)
	r.drift = r.writeDrift()
	r.sectors = []string{anvil, bastion, cinder, r.drift}
	for range 8 {
		r.people = append(r.people, r.account())
	}
	if r.crew() {
		for _, sector := range []string{anvil, bastion, r.drift} {
			r.groups = append(r.groups, r.group(accesstypes.DomainPolicyScope(accesstypes.Domain(sector))))
		}
		r.groups = append(r.groups, r.group(accesstypes.GlobalPolicyScope()), r.group(accesstypes.GlobalPolicyScope()))
		r.missions = r.readMissions()
	}

	return r
}

// crew says the run is the crew's, whose instance keeps groups and roles on records.
func (r *domainUsersRun) crew() bool {
	return r.auth == "crew"
}

// run checks the table against the union at the start, after each change of the opening,
// and after each of steps random changes, deleting the drift halfway; then it holds the
// run to have made every kind of change at least once.
func (r *domainUsersRun) run(steps int) {
	r.t.Helper()

	r.check("at the start")
	for i := range r.everyPeriod() {
		r.step++
		// Each period is worked out from the moment of its change, since a check before it
		// may have waited past a bound.
		r.after(r.giveRoleByEngine(r.everyPeriod()[i]))
	}
	changes := r.changes()
	total := 0
	for _, c := range changes {
		total += c.weight
	}
	for i := range steps {
		r.step++
		if i == steps/2 {
			r.after(r.deleteTenant(), time.Time{})

			continue
		}
		n := r.rng.IntN(total)
		for _, c := range changes {
			if n < c.weight {
				r.after(c.make())

				break
			}
			n -= c.weight
		}
	}
	r.t.Logf("%s: changes made %v; refused %v; periods given %v", r.auth, r.accepted, r.refused, r.periods)
	for _, kind := range r.kinds() {
		if r.accepted[kind] == 0 {
			r.t.Errorf("the %s sequence made no change of the kind %q (refused %d times)", r.auth, kind, r.refused[kind])
		}
	}
	for _, p := range r.everyPeriod() {
		if r.periods[p.name] == 0 {
			r.t.Errorf("the %s sequence gave nothing a period %s", r.auth, p.name)
		}
	}
}

// after checks the table against the union after a change, and once more past the bound
// of a period that begins or ends two seconds ahead, with no write between.
func (r *domainUsersRun) after(what string, bound time.Time) {
	r.t.Helper()

	after := fmt.Sprintf("step %d, %s", r.step, what)
	r.check(after)
	if !bound.IsZero() {
		r.timed++
		time.Sleep(time.Until(bound) + duPastBound)
		r.check(after + ", once its period's bound has passed")
	}
}

// turn answers whose turn it is, of n, to make a change of the kind: the writers of a
// kind take turns, so each is used however few changes of the kind the seed picks.
func (r *domainUsersRun) turn(kind string, n int) int {
	turn := r.turns[kind] % n
	r.turns[kind]++

	return turn
}

// seatedInAnvil are the people the sequence gave a role in Anvil or in every sector, who
// may hold it still.
func (r *domainUsersRun) seatedInAnvil() []impulse.UUID {
	var seated []impulse.UUID
	for _, given := range r.given {
		if domain, ok := given.scope.Domain(); (ok && domain == anvil) || given.scope.IsEveryDomain() {
			seated = append(seated, given.user)
		}
	}

	return seated
}

// anvilMissions are the missions of Anvil, whose marshal gives roles on them.
func (r *domainUsersRun) anvilMissions() []duMission {
	return slices.DeleteFunc(slices.Clone(r.missions), func(m duMission) bool { return m.sector != anvil })
}

// changes are the kinds of random change of the run's auth, each with its weight.
func (r *domainUsersRun) changes() []duChange {
	if !r.crew() {
		return []duChange{
			{weight: 10, make: r.giveRole},
			{weight: 6, make: r.takeRole},
			{weight: 1, make: r.deleteAccount},
		}
	}

	return []duChange{
		{weight: 10, make: r.giveRole},
		{weight: 5, make: r.takeRole},
		{weight: 8, make: r.givePlace},
		{weight: 4, make: r.takePlace},
		{weight: 8, make: r.giveGroupRole},
		{weight: 4, make: r.takeGroupRole},
		{weight: 8, make: r.giveRoleOnRecord},
		{weight: 4, make: r.takeRoleOnRecord},
		{weight: 2, make: r.deleteGroup},
		{weight: 2, make: r.deleteAccount},
	}
}

// kinds are the kinds of change the run of the auth makes at least once.
func (r *domainUsersRun) kinds() []string {
	kinds := []string{"a role (identity)", "a role (engine)", "a role taken away (engine)", "an account's delete (identity)", "a tenant's delete"}
	if !r.crew() {
		return kinds
	}

	return append(kinds,
		"a role taken away (identity)",
		"a place in a group (identity)", "a place in a group (engine)",
		"a place taken away (identity)", "a place taken away (engine)",
		"a group's role (identity)", "a group's role (engine)",
		"a group's role taken away (identity)", "a group's role taken away (engine)",
		"a role on a mission (identity)", "a role on a mission (engine)",
		"a role on a mission taken away (identity)", "a role on a mission taken away (engine)",
		"a mission's roles taken away (engine)",
		"a group's delete (identity)", "a group's delete (engine)",
	)
}

// everyPeriod is each kind of period a change gives, from now: open, past, under way, to
// come with an end and without one, and ending or beginning two seconds ahead.
func (r *domainUsersRun) everyPeriod() []duPeriod {
	now := time.Now().UTC()

	return []duPeriod{
		{name: "open"},
		{name: "past", start: now.Add(-2 * time.Hour), end: now.Add(-time.Hour)},
		{name: "under way", start: now.Add(-time.Hour), end: now.Add(time.Hour)},
		{name: "to come", start: now.Add(time.Hour), end: now.Add(2 * time.Hour)},
		{name: "to come with no end", start: now.Add(time.Hour)},
		{name: "ending two seconds ahead", end: now.Add(duTimedAhead), timed: true},
		{name: "beginning two seconds ahead", start: now.Add(duTimedAhead), timed: true},
	}
}

// period picks a period for a random change: open more often than any other, and one
// that begins or ends two seconds ahead only while the run has not made its share of them.
func (r *domainUsersRun) period() duPeriod {
	every := r.everyPeriod()
	weights := []int{6, 2, 3, 2, 2, 1, 1}
	if r.timed >= duTimedMost {
		weights[5], weights[6] = 0, 0
	}
	total := 0
	for _, weight := range weights {
		total += weight
	}
	n := r.rng.IntN(total)
	for i, weight := range weights {
		if n < weight {
			return every[i]
		}
		n -= weight
	}

	return every[0]
}

// done counts a change by what it was, and the period it gave where it gave one, and
// answers whether it was made. A change the library refuses is counted as refused; any
// other error fails the test.
func (r *domainUsersRun) done(what string, p *duPeriod, err error) bool {
	r.t.Helper()

	if err != nil {
		if !duRefused(err) {
			r.t.Fatalf("step %d, %s: %v", r.step, what, err)
		}
		r.refused[what]++

		return false
	}
	r.accepted[what]++
	if p != nil {
		r.periods[p.name]++
	}

	return true
}

// doneOverHTTP is done for a method's request, by the status it was answered with.
func (r *domainUsersRun) doneOverHTTP(what string, p *duPeriod, status int, body []byte) bool {
	r.t.Helper()

	switch status {
	case http.StatusNoContent:
		return r.done(what, p, nil)
	case http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound, http.StatusConflict:
		r.refused[what]++

		return false
	default:
		r.t.Fatalf("step %d, %s: answered %d %s", r.step, what, status, body)

		return false
	}
}

// duRefused says the error is the library refusing a change: the request was wrong for
// what the rows hold, not the store failing.
func duRefused(err error) bool {
	return httpio.HasBadRequest(err) || httpio.HasForbidden(err) || httpio.HasNotFound(err) ||
		httpio.HasConflict(err) || httpio.HasUnprocessableEntity(err) || httpio.HasPreconditionRequired(err)
}

// inTransaction runs f in one transaction of the application's resource client, as the
// served methods run.
func (r *domainUsersRun) inTransaction(f func(ctx context.Context, txn resource.ReadWriteTransaction) error) error {
	return r.w.inTransaction(r.t.Context(), f)
}

// pickScope picks where a role is given: one of the sectors, every sector, or now and
// then the whole application.
func (r *domainUsersRun) pickScope() accesstypes.PolicyScope {
	switch n := r.rng.IntN(10); {
	case n < 6:
		return accesstypes.DomainPolicyScope(accesstypes.Domain(duPick(r.rng, r.sectors)))
	case n < 9:
		return accesstypes.EveryDomainPolicyScope()
	default:
		return accesstypes.GlobalPolicyScope()
	}
}

// pickRole picks a role of the auth that exists in the scope.
func (r *domainUsersRun) pickRole(scope accesstypes.PolicyScope) accesstypes.Role {
	switch {
	case scope.IsGlobal() && r.crew():
		return duCrewGlobalRole
	case scope.IsGlobal():
		return duMembersGlobalRole
	case r.crew():
		return duPick(r.rng, duCrewRoles)
	default:
		return duPick(r.rng, duMembersRoles)
	}
}

// giveRole gives a person a role, through the identity manager or through the engine.
func (r *domainUsersRun) giveRole() (string, time.Time) {
	if r.turn("a role", 2) == 0 {
		return r.giveRoleByEngine(r.period())
	}
	user, scope := duPick(r.rng, r.people), r.pickScope()
	role := r.pickRole(scope)
	const what = "a role (identity)"
	if !r.crew() {
		// The members' instance has no method that gives a role: its client gives one with
		// no period, as the Go call the methods are made of does.
		err := r.inTransaction(func(ctx context.Context, txn resource.ReadWriteTransaction) error {
			return duWrapped(r.w.app.MembersIdentity().AssignRole(ctx, txn, scope, userOf(user), role), "membersidentity.Client.AssignRole()")
		})
		open := duPeriod{name: "open"}
		if r.done(what, &open, err) {
			r.given = append(r.given, duRole{scope: scope, user: user, role: role})
		}

		return what, time.Time{}
	}
	p := r.period()
	domain, every := duScopeFields(scope)
	err := r.inTransaction(func(ctx context.Context, txn resource.ReadWriteTransaction) error {
		m := &crewidentity.AssignCrewRole{UserID: user, Domain: domain, EveryDomain: every, Role: string(role), StartsAt: p.startsAt(), EndsAt: p.endsAt()}

		return duWrapped(m.Execute(ctx, txn, r.w.app.CrewIdentity()), "crewidentity.AssignCrewRole.Execute()")
	})
	if !r.done(what, &p, err) {
		return what, time.Time{}
	}
	r.given = append(r.given, duRole{scope: scope, user: user, role: role})

	return what, p.bound()
}

// giveRoleByEngine gives a person a role with the period through the engine.
func (r *domainUsersRun) giveRoleByEngine(p duPeriod) (string, time.Time) {
	user, scope := duPick(r.rng, r.people), r.pickScope()
	role := r.pickRole(scope)
	const what = "a role (engine)"
	if !r.done(what, &p, r.engine.AssignUserRole(r.t.Context(), scope, userOf(user), role, p.period(), "")) {
		return what, time.Time{}
	}
	r.given = append(r.given, duRole{scope: scope, user: user, role: role})

	return what, p.bound()
}

// takeRole takes a role the sequence gave away again, through the identity manager or,
// for the members, whose instance has no method for it, through the engine.
func (r *domainUsersRun) takeRole() (string, time.Time) {
	if len(r.given) == 0 {
		return r.giveRole()
	}
	given := duPick(r.rng, r.given)
	if !r.crew() || r.turn("a role taken away", 2) == 0 {
		const what = "a role taken away (engine)"
		r.done(what, nil, r.engine.DeleteUserRoles(r.t.Context(), given.scope, userOf(given.user), given.role))

		return what, time.Time{}
	}
	const what = "a role taken away (identity)"
	domain, every := duScopeFields(given.scope)
	r.done(what, nil, r.inTransaction(func(ctx context.Context, txn resource.ReadWriteTransaction) error {
		m := &crewidentity.RemoveCrewRole{UserID: given.user, Role: string(given.role), Domain: domain, EveryDomain: every}

		return duWrapped(m.Execute(ctx, txn, r.w.app.CrewIdentity()), "crewidentity.RemoveCrewRole.Execute()")
	}))

	return what, time.Time{}
}

// givePlace gives a person a place in a group, kept in a sector or for the whole
// application, through the identity manager or through the engine.
func (r *domainUsersRun) givePlace() (string, time.Time) {
	group, user, p := duPick(r.rng, r.groups), duPick(r.rng, r.people), r.period()
	var what string
	var err error
	if r.turn("a place in a group", 2) == 0 {
		what = "a place in a group (engine)"
		err = r.engine.AssignGroupUser(r.t.Context(), accesstypes.Group(group.id.String()), userOf(user), p.period())
	} else {
		what = "a place in a group (identity)"
		err = r.inTransaction(func(ctx context.Context, txn resource.ReadWriteTransaction) error {
			m := &crewidentity.AddCrewGroupMember{GroupID: group.id, UserID: user, StartsAt: p.startsAt(), EndsAt: p.endsAt()}

			return duWrapped(m.Execute(ctx, txn, r.w.app.CrewIdentity()), "crewidentity.AddCrewGroupMember.Execute()")
		})
	}
	if !r.done(what, &p, err) {
		return what, time.Time{}
	}
	r.places = append(r.places, duPlace{group: group.id, user: user})

	return what, p.bound()
}

// takePlace takes a place the sequence gave away again.
func (r *domainUsersRun) takePlace() (string, time.Time) {
	if len(r.places) == 0 {
		return r.givePlace()
	}
	place := duPick(r.rng, r.places)
	if r.turn("a place taken away", 2) == 0 {
		const what = "a place taken away (engine)"
		r.done(what, nil, r.engine.DeleteGroupUsers(r.t.Context(), accesstypes.Group(place.group.String()), userOf(place.user)))

		return what, time.Time{}
	}
	const what = "a place taken away (identity)"
	r.done(what, nil, r.inTransaction(func(ctx context.Context, txn resource.ReadWriteTransaction) error {
		m := &crewidentity.RemoveCrewGroupMember{GroupID: place.group, UserID: place.user}

		return duWrapped(m.Execute(ctx, txn, r.w.app.CrewIdentity()), "crewidentity.RemoveCrewGroupMember.Execute()")
	}))

	return what, time.Time{}
}

// giveGroupRole gives a group a role: a group of the whole application in one sector or
// in every sector, a group kept in a sector in its own sector, and now and then in every
// sector, which is refused.
func (r *domainUsersRun) giveGroupRole() (string, time.Time) {
	group, p := duPick(r.rng, r.groups), r.period()
	scope := group.kept
	if scope.IsGlobal() || r.rng.IntN(8) == 0 {
		scope = r.pickScope()
	}
	role := r.pickRole(scope)
	var what string
	var err error
	if r.turn("a group's role", 2) == 0 {
		what = "a group's role (engine)"
		err = r.engine.AssignGroupRole(r.t.Context(), accesstypes.Group(group.id.String()), scope, role, p.period())
	} else {
		what = "a group's role (identity)"
		domain, every := duScopeFields(scope)
		err = r.inTransaction(func(ctx context.Context, txn resource.ReadWriteTransaction) error {
			m := &crewidentity.GiveCrewGroupRole{GroupID: group.id, Domain: domain, EveryDomain: every, Role: string(role), StartsAt: p.startsAt(), EndsAt: p.endsAt()}

			return duWrapped(m.Execute(ctx, txn, r.w.app.CrewIdentity()), "crewidentity.GiveCrewGroupRole.Execute()")
		})
	}
	if !r.done(what, &p, err) {
		return what, time.Time{}
	}
	r.groupRoles = append(r.groupRoles, duGroupRole{group: group.id, scope: scope, role: role})

	return what, p.bound()
}

// takeGroupRole takes a role the sequence gave a group away again.
func (r *domainUsersRun) takeGroupRole() (string, time.Time) {
	if len(r.groupRoles) == 0 {
		return r.giveGroupRole()
	}
	held := duPick(r.rng, r.groupRoles)
	if r.turn("a group's role taken away", 2) == 0 {
		const what = "a group's role taken away (engine)"
		r.done(what, nil, r.engine.DeleteGroupRoles(r.t.Context(), accesstypes.Group(held.group.String()), held.scope, held.role))

		return what, time.Time{}
	}
	const what = "a group's role taken away (identity)"
	domain, every := duScopeFields(held.scope)
	r.done(what, nil, r.inTransaction(func(ctx context.Context, txn resource.ReadWriteTransaction) error {
		m := &crewidentity.TakeCrewGroupRole{GroupID: held.group, Role: string(held.role), Domain: domain, EveryDomain: every}

		return duWrapped(m.Execute(ctx, txn, r.w.app.CrewIdentity()), "crewidentity.TakeCrewGroupRole.Execute()")
	}))

	return what, time.Time{}
}

// giveRoleOnRecord gives a person a role on a mission: on one of Anvil's through Anvil's
// method, sent by its marshal, or on any through the engine, by turns. Anvil's method
// names one of Anvil's people, so it is sent for a person the sequence gave a role in
// Anvil or in every sector where there is one.
func (r *domainUsersRun) giveRoleOnRecord() (string, time.Time) {
	user, role, p := duPick(r.rng, r.people), duPick(r.rng, duMissionRoles), r.period()
	var mission duMission
	var given bool
	var what string
	if r.turn("a role on a mission", 2) == 0 {
		if seated := r.seatedInAnvil(); len(seated) > 0 {
			user = duPick(r.rng, seated)
		}
		mission = duPick(r.rng, r.anvilMissions())
		what = "a role on a mission (identity)"
		body := periodBody(r.t, map[string]any{"recordId": mission.id, "userId": user.String(), "role": string(role)}, p.start, p.end)
		status, answer := doRequestAs(r.t, r.w.h, "marshal", http.MethodPost, sectorPath(anvil, "give-crew-role-on-mission"), body)
		given = r.doneOverHTTP(what, &p, status, answer)
	} else {
		mission = duPick(r.rng, r.missions)
		what = "a role on a mission (engine)"
		given = r.done(what, &p, r.engine.AssignRecordUserRole(r.t.Context(), mission.at(), userOf(user), role, p.period()))
	}
	if !given {
		return what, time.Time{}
	}
	r.onRecords = append(r.onRecords, duOnRecord{mission: mission, user: user, role: role})

	return what, p.bound()
}

// takeRoleOnRecord takes a role on a mission the sequence gave away again, by turns
// through Anvil's method (a role on one of Anvil's), through the engine, and through the
// engine with every role held on the mission at once.
func (r *domainUsersRun) takeRoleOnRecord() (string, time.Time) {
	if len(r.onRecords) == 0 {
		return r.giveRoleOnRecord()
	}
	n, held := r.turn("a role on a mission taken away", 3), duPick(r.rng, r.onRecords)
	if onAnvil := slices.DeleteFunc(slices.Clone(r.onRecords), func(o duOnRecord) bool { return o.mission.sector != anvil }); n == 1 && len(onAnvil) > 0 {
		// Anvil's method takes a role on one of Anvil's missions.
		held = duPick(r.rng, onAnvil)
	}
	switch {
	case n == 0:
		const what = "a mission's roles taken away (engine)"
		r.done(what, nil, r.engine.DeleteRecordRoles(r.t.Context(), held.mission.at()))

		return what, time.Time{}
	case n == 1 && held.mission.sector == anvil:
		const what = "a role on a mission taken away (identity)"
		body := periodBody(r.t, map[string]any{"recordId": held.mission.id, "userId": held.user.String(), "role": string(held.role)}, time.Time{}, time.Time{})
		status, answer := doRequestAs(r.t, r.w.h, "marshal", http.MethodPost, sectorPath(anvil, "take-crew-role-on-mission"), body)
		r.doneOverHTTP(what, nil, status, answer)

		return what, time.Time{}
	default:
		const what = "a role on a mission taken away (engine)"
		r.done(what, nil, r.engine.DeleteRecordUserRoles(r.t.Context(), held.mission.at(), userOf(held.user), held.role))

		return what, time.Time{}
	}
}

// deleteGroup deletes a group with its members and its roles, through the identity
// manager's method on code's word, remove after remove, or through the engine, and makes
// another group where it was kept.
func (r *domainUsersRun) deleteGroup() (string, time.Time) {
	i := r.rng.IntN(len(r.groups))
	group := r.groups[i]
	var what string
	var err error
	if r.turn("a group's delete", 2) == 0 {
		what = "a group's delete (engine)"
		err = r.engine.DeleteGroup(r.t.Context(), accesstypes.Group(group.id.String()))
	} else {
		what = "a group's delete (identity)"
		err = r.removes(what, func(ctx context.Context, txn resource.ReadWriteTransaction) (bool, error) {
			left, err := (&crewidentity.DeleteCrewGroup{GroupID: group.id, EverythingUnder: true}).Execute(ctx, txn, r.w.app.CrewIdentity())

			return left != nil, duWrapped(err, "crewidentity.DeleteCrewGroup.Execute()")
		})
	}
	if r.done(what, nil, err) {
		r.groups[i] = r.group(group.kept)
	}

	return what, time.Time{}
}

// deleteAccount deletes a person's account through the identity manager's method on
// code's word, remove after remove, and makes another account in its place.
func (r *domainUsersRun) deleteAccount() (string, time.Time) {
	i := r.rng.IntN(len(r.people))
	user := r.people[i]
	const what = "an account's delete (identity)"
	err := r.removes(what, func(ctx context.Context, txn resource.ReadWriteTransaction) (bool, error) {
		if !r.crew() {
			left, err := (&membersidentity.DeleteMembersUser{UserID: user, EverythingUnder: true}).Execute(ctx, txn, r.w.app.MembersIdentity())

			return left != nil, duWrapped(err, "membersidentity.DeleteMembersUser.Execute()")
		}
		left, err := (&crewidentity.DeleteCrewUser{UserID: user, EverythingUnder: true}).Execute(ctx, txn, r.w.app.CrewIdentity())

		return left != nil, duWrapped(err, "crewidentity.DeleteCrewUser.Execute()")
	})
	if r.done(what, nil, err) {
		r.people[i] = r.account()
	}

	return what, time.Time{}
}

// removes runs a delete's removes, each in a transaction of its own, until one says
// nothing is left: remove answers whether something is. The delete is the governor's
// (duDeleter).
func (r *domainUsersRun) removes(what string, remove func(ctx context.Context, txn resource.ReadWriteTransaction) (bool, error)) error {
	r.t.Helper()

	for range duRemovesMost {
		var left bool
		if err := r.w.inTransaction(duDeleter(r.t), func(ctx context.Context, txn resource.ReadWriteTransaction) error {
			var err error
			left, err = remove(ctx, txn)

			return err
		}); err != nil {
			return err
		}
		if !left {
			return nil
		}
	}
	r.t.Fatalf("step %d, %s: still not done after %d removes", r.step, what, duRemovesMost)

	return nil
}

// deleteTenant deletes the drift, its records and what each auth holds for it, as the
// sector's generated delete does, in code: remove after remove on code's word, as the
// governor's delete (duDeleter). The groups kept in it and its missions leave the run, and
// the accounts that were the drift's alone, which go with it, are made again.
func (r *domainUsersRun) deleteTenant() string {
	r.t.Helper()

	const what = "a tenant's delete"
	id, domain := impulse.Must(impulse.UUIDFromString(r.drift)), accesstypes.Domain(r.drift)
	ctx := duDeleter(r.t)
	for round := 0; ; round++ {
		if round == duRemovesMost {
			r.t.Fatalf("step %d, %s: still not done after %d removes", r.step, what, duRemovesMost)
		}
		patch := resources.NewSectorDeletePatch(id).WithEverythingUnder().
			DeleteAlso(r.w.app.CrewIdentity().TenantKinds(domain)...).
			DeleteAlso(r.w.app.MembersIdentity().TenantKinds(domain)...)
		if err := patch.Apply(ctx, r.w.app.ResourceClient(), eventsource.UserEvent(ctx)); err != nil {
			r.t.Fatalf("step %d, %s: %v", r.step, what, err)
		}
		if patch.Left() == nil {
			break
		}
	}
	r.done(what, nil, nil)
	r.sectors = slices.DeleteFunc(r.sectors, func(sector string) bool { return sector == r.drift })
	r.groups = slices.DeleteFunc(r.groups, func(group duGroup) bool {
		kept, ok := group.kept.Domain()

		return ok && kept == domain
	})
	r.missions = slices.DeleteFunc(r.missions, func(mission duMission) bool { return mission.sector == r.drift })
	standing := r.standingAccounts()
	for i, user := range r.people {
		if !standing[user.String()] {
			r.people[i] = r.account()
		}
	}

	return what
}

// writeDrift writes the run's own sector, the drift, with a mission in it, and answers
// its id.
func (r *domainUsersRun) writeDrift() string {
	r.t.Helper()

	sector, mission := impulse.Must(impulse.NewUUID()).String(), impulse.Must(impulse.NewUUID()).String()
	if _, err := r.w.db.Apply(r.t.Context(), []*spanner.Mutation{
		spanner.InsertMap("Sectors", map[string]any{
			"Id": sector, "Name": "Drift " + identitySuffix(), "Region": "Outer frontier",
			"Established": civil.Date{Year: 2226, Month: time.October, Day: 2}, "ChartedAt": spanner.CommitTimestamp,
		}),
		spanner.InsertMap("Missions", map[string]any{
			"Id": mission, "SectorId": sector, "ClientId": clientHalvardID, "KindId": "courier", "Title": "Sound the drift", "Hazard": int64(2),
			"Fee": *big.NewRat(1500, 1), "Deadline": time.Now().Add(72 * time.Hour), "BookedByUserId": "f0000000-0000-4000-8000-000000000002",
			"BookedByName": "marshal", "StatusId": "open",
		}),
	}); err != nil {
		r.t.Fatalf("writing the drift: %v", err)
	}

	return sector
}

// account writes an account of the run's auth for a person the run makes up, and answers
// its id.
func (r *domainUsersRun) account() impulse.UUID {
	r.t.Helper()

	r.made++
	username := fmt.Sprintf("du-%s-%d-%s", r.auth, r.made, identitySuffix())
	if r.crew() {
		return impulse.Must(impulse.UUIDFromString(string(makeCrewAccount(r.t.Context(), r.t, r.w.db, accesstypes.User(username)))))
	}
	id := impulse.Must(impulse.NewUUID())
	if _, err := r.w.db.Apply(r.t.Context(), []*spanner.Mutation{
		spanner.InsertMap("MembersSessionUsers", map[string]any{"Id": id.String(), "Username": username, "CreatedAt": spanner.CommitTimestamp}),
	}); err != nil {
		r.t.Fatalf("writing %s's members account: %v", username, err)
	}

	return id
}

// group makes a group of the crew's kept in the scope, through the identity manager or
// through the engine, and answers it.
func (r *domainUsersRun) group(kept accesstypes.PolicyScope) duGroup {
	r.t.Helper()

	r.made++
	name, description := fmt.Sprintf("Wing %d", r.made), fmt.Sprintf("The sequence's group %d.", r.made)
	if r.made%2 == 0 {
		made, err := r.engine.AddGroup(r.t.Context(), kept, name, description)
		if err != nil {
			r.t.Fatalf("access.UserManager.AddGroup(%s, %s): %v", kept, name, err)
		}

		return duGroup{id: impulse.Must(impulse.UUIDFromString(string(made))), kept: kept}
	}
	domain, _ := duScopeFields(kept)
	var id impulse.UUID
	if err := r.inTransaction(func(ctx context.Context, txn resource.ReadWriteTransaction) error {
		made, err := (&crewidentity.CreateCrewGroup{Name: name, Description: description, Domain: domain}).Execute(ctx, txn, r.w.app.CrewIdentity())
		if err != nil {
			return errors.Wrap(err, "crewidentity.CreateCrewGroup.Execute()")
		}
		id = made.ID

		return nil
	}); err != nil {
		r.t.Fatalf("making the group %s in %s: %v", name, kept, err)
	}

	return duGroup{id: id, kept: kept}
}

// readMissions reads every mission, by its id and its sector.
func (r *domainUsersRun) readMissions() []duMission {
	r.t.Helper()

	var missions []duMission
	if err := r.w.db.Single().Query(r.t.Context(), spanner.Statement{SQL: "SELECT Id, SectorId FROM Missions"}).Do(func(row *spanner.Row) error {
		var m duMission
		if err := row.Columns(&m.id, &m.sector); err != nil {
			return errors.Wrap(err, "spanner.Row.Columns()")
		}
		missions = append(missions, m)

		return nil
	}); err != nil {
		r.t.Fatalf("reading the missions: %v", err)
	}
	if !slices.ContainsFunc(missions, func(m duMission) bool { return m.sector == anvil }) {
		r.t.Fatalf("no mission of Anvil's among %d; the sequence gives roles on Anvil's through its marshal", len(missions))
	}

	return missions
}

// standingAccounts answers which of the run's people still have an account, by id.
func (r *domainUsersRun) standingAccounts() map[string]bool {
	r.t.Helper()

	ids := make([]string, 0, len(r.people))
	for _, user := range r.people {
		ids = append(ids, user.String())
	}
	standing := make(map[string]bool, len(ids))
	stmt := spanner.Statement{SQL: "SELECT Id FROM " + r.prefix + "SessionUsers WHERE Id IN UNNEST(@ids)", Params: map[string]any{"ids": ids}}
	if err := r.w.db.Single().Query(r.t.Context(), stmt).Do(func(row *spanner.Row) error {
		var id string
		if err := row.Columns(&id); err != nil {
			return errors.Wrap(err, "spanner.Row.Columns()")
		}
		standing[id] = true

		return nil
	}); err != nil {
		r.t.Fatalf("reading which accounts stand: %v", err)
	}

	return standing
}

// check fails the test where the pairs the table counts now are not those the union
// counts now: both read in one snapshot, at one instant. Then it holds the running engine
// to a fresh one (checkEngines).
func (r *domainUsersRun) check(after string) {
	r.t.Helper()

	txn := r.w.db.ReadOnlyTransaction()
	defer txn.Close()
	now := time.Now().UTC()
	union, table := r.pairs(txn, r.union, now), r.pairs(txn, r.table, now)
	if !slices.Equal(table, union) {
		r.t.Fatalf("after %s, the %s table's people of a tenant are not the union's:\nonly in the table: %v\nonly in the union: %v",
			after, r.prefix+"DomainUsers", duMissing(union, table), duMissing(table, union))
	}
	r.checkEngines(after)
}

// checkEngines fails the test where the world's running engine of the auth answers a
// person of the run otherwise than an engine opened fresh on the same database: the roles
// the person holds, and the permissions they have in each sector of the run and across
// the application. The running engine holds the store's rows by place and reads again
// only the places whose changed row moved; the fresh one reads the whole store.
func (r *domainUsersRun) checkEngines(after string) {
	r.t.Helper()

	roles := crew.Roles()
	if !r.crew() {
		roles = members.Roles()
	}
	fresh, err := openEngine(r.w.db, r.prefix, roles)
	if err != nil {
		r.t.Fatalf("after %s, opening a fresh engine: %v", after, err)
	}
	defer func() { _ = fresh.Close() }()
	ctx := r.t.Context()
	scopes := []accesstypes.Scope{accesstypes.GlobalScope()}
	for _, sector := range r.sectors {
		scopes = append(scopes, accesstypes.DomainScope(accesstypes.Domain(sector)))
	}
	for _, person := range r.people {
		user := accesstypes.User(person.String())
		runningRoles, err := r.engine.UserRoles(ctx, user)
		if err != nil {
			r.t.Fatalf("after %s, the running engine's roles of %s: %v", after, person, err)
		}
		freshRoles, err := fresh.UserManager().UserRoles(ctx, user)
		if err != nil {
			r.t.Fatalf("after %s, the fresh engine's roles of %s: %v", after, person, err)
		}
		if running, opened := fmt.Sprint(runningRoles), fmt.Sprint(freshRoles); running != opened {
			r.t.Fatalf("after %s: the running engine and a fresh one differ for %s in their roles:\nrunning: %s\nfresh:   %s", after, person, running, opened)
		}
		runningPermissions, err := r.engine.UserPermissions(ctx, user, scopes...)
		if err != nil {
			r.t.Fatalf("after %s, the running engine's permissions of %s: %v", after, person, err)
		}
		freshPermissions, err := fresh.UserManager().UserPermissions(ctx, user, scopes...)
		if err != nil {
			r.t.Fatalf("after %s, the fresh engine's permissions of %s: %v", after, person, err)
		}
		for _, scope := range scopes {
			if running, opened := fmt.Sprint(runningPermissions[scope]), fmt.Sprint(freshPermissions[scope]); running != opened {
				where := "the whole application"
				if domain, ok := scope.Domain(); ok {
					where = string(domain)
				}
				r.t.Fatalf("after %s: the running engine and a fresh one differ for %s in %s:\nrunning: %s\nfresh:   %s", after, person, where, running, opened)
			}
		}
	}
}

// pairs reads the distinct tenant and person pairs of a statement at the instant, each as
// "tenant person", sorted.
func (r *domainUsersRun) pairs(txn *spanner.ReadOnlyTransaction, sql string, now time.Time) []string {
	r.t.Helper()

	var pairs []string
	if err := txn.Query(r.t.Context(), spanner.Statement{SQL: sql, Params: map[string]any{"now": now}}).Do(func(row *spanner.Row) error {
		var domain, user string
		if err := row.Columns(&domain, &user); err != nil {
			return errors.Wrap(err, "spanner.Row.Columns()")
		}
		pairs = append(pairs, domain+" "+user)

		return nil
	}); err != nil {
		r.t.Fatalf("reading the tenants' people: %v\n%s", err, sql)
	}
	slices.Sort(pairs)

	return pairs
}

// duMissing answers the pairs of got that want does not hold.
func duMissing(want, got []string) []string {
	var missing []string
	for _, pair := range got {
		if _, found := slices.BinarySearch(want, pair); !found {
			missing = append(missing, pair)
		}
	}

	return missing
}

// duCounting is the condition under which a row with a period counts at the instant
// @now: the condition the union reads at CURRENT_TIMESTAMP().
func duCounting(alias string) string {
	return fmt.Sprintf("(%[1]s.StartsAt IS NULL OR %[1]s.StartsAt <= @now) AND (%[1]s.EndsAt IS NULL OR %[1]s.EndsAt > @now)", alias)
}

// duUnion is the union a tenant's people were read from before the table, as the
// generated lists rendered it for an auth with the prefix, without the branch of the
// people a tenant's directory signs in: roles in a tenant and in every tenant, and where
// the instance keeps groups and roles on records, places in a tenant's group, the roles
// of a group of the whole application in a tenant and in every tenant, and roles on a
// tenant's records.
func duUnion(prefix string, groupsAndRecords bool) string {
	branches := []string{
		`SELECT m.DomainId AS DomainId, m.UserId AS UserId
  FROM {p}UserRoles m
  WHERE m.Kind = 'domain' AND m.Axis = '' AND ` + duCounting("m"),
		`SELECT s.Id AS DomainId, m.UserId AS UserId
  FROM {p}UserRoles m
  CROSS JOIN Sectors s
  WHERE m.Kind = 'every' AND m.Axis = '' AND ` + duCounting("m"),
	}
	if groupsAndRecords {
		branches = append(branches,
			`SELECT g.DomainId AS DomainId, gm.UserId AS UserId
  FROM {p}Groups g
  JOIN {p}GroupMembers gm ON gm.GroupId = g.Id
  WHERE g.Kind = 'domain' AND g.Axis = '' AND `+duCounting("gm"),
			`SELECT r.DomainId AS DomainId, gm.UserId AS UserId
  FROM {p}GroupRoles r
  JOIN {p}Groups g ON g.Id = r.GroupId
  JOIN {p}GroupMembers gm ON gm.GroupId = r.GroupId
  WHERE r.Kind = 'domain' AND r.Axis = '' AND g.Kind = 'global' AND r.Role != 'SuperAdministrator'
    AND `+duCounting("r")+` AND `+duCounting("gm"),
			`SELECT s.Id AS DomainId, gm.UserId AS UserId
  FROM {p}GroupRoles r
  JOIN {p}Groups g ON g.Id = r.GroupId
  JOIN {p}GroupMembers gm ON gm.GroupId = r.GroupId
  CROSS JOIN Sectors s
  WHERE r.Kind = 'every' AND r.Axis = '' AND g.Kind = 'global'
    AND `+duCounting("r")+` AND `+duCounting("gm"),
			`SELECT rr.DomainId AS DomainId, rr.UserId AS UserId
  FROM {p}RecordUserRoles rr
  WHERE rr.Axis = '' AND `+duCounting("rr"),
		)
	}

	return strings.ReplaceAll("SELECT DISTINCT t.DomainId, t.UserId FROM (\n  "+strings.Join(branches, "\n  UNION DISTINCT\n  ")+"\n) t", "{p}", prefix)
}

// duTable is the same pairs read from the auth's table of a tenant's people: a row of one
// tenant counts in it, and a row of every tenant in each sector.
func duTable(prefix string) string {
	return strings.ReplaceAll(`SELECT DISTINCT t.DomainId, t.UserId FROM (
  SELECT d.DomainId AS DomainId, d.UserId AS UserId
  FROM {p}DomainUsers d
  WHERE d.Kind = 'domain' AND d.Axis = '' AND `+duCounting("d")+`
  UNION DISTINCT
  SELECT s.Id AS DomainId, d.UserId AS UserId
  FROM {p}DomainUsers d
  CROSS JOIN Sectors s
  WHERE d.Kind = 'every' AND d.Axis = '' AND `+duCounting("d")+`
) t`, "{p}", prefix)
}

// duScopeFields is a scope as a method's request names it: the tenant, or every tenant,
// or neither for the whole application.
func duScopeFields(scope accesstypes.PolicyScope) (domain *string, every bool) {
	if d, ok := scope.Domain(); ok {
		named := string(d)

		return &named, false
	}

	return nil, scope.IsEveryDomain()
}

// duDeleter is the context the sequence's deletes run in: the governor's synthetic
// session (sessionContext). A delete outside any request names nobody, and the rows it
// takes that keep a change history, a role held on a mission among them, refuse a delete
// that names nobody; so each delete is made as a person's.
func duDeleter(t *testing.T) context.Context {
	t.Helper()

	return sessionContext(t, "governor")
}

// duWrapped is the error a call answered, wrapped with the call's name: nil where it
// answered none.
func duWrapped(err error, called string) error {
	if err == nil {
		return nil
	}

	return errors.Wrap(err, called)
}

// duPick answers one of values at random.
func duPick[T any](rng *rand.Rand, values []T) T {
	return values[rng.IntN(len(values))]
}
