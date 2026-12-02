package access

import (
	"maps"
	"slices"
	"time"

	"github.com/impulseframework/impulse/access/internal/policy"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/accesstypes/condition"
)

// A snapshot compiled again for the places that changed. The whole compile (newSnapshotAt)
// is the one statement of what a snapshot is; this is a second way to the same snapshot,
// from the one before it: the places that have to be are compiled again, by the functions
// the whole compile calls and in its order, and every other place keeps its compiled part.
// A place is compiled from its own rows, and from the rows of other places its own rows
// read through: where a group it names is kept, the people of a group kept for the whole
// application, and the custom roles held in every tenant. Where that is not known to be
// safe, rebuilt says so and the engine compiles the whole snapshot from the rows in memory.

// compiledPlace is what compiling one place alone gives: its compiled part (nil for a tenant
// left with nothing that counts), what it reported, the window its own assignments count
// in, and, for a tenant, its administrators.
type compiledPlace struct {
	scope          *scopePolicy
	findings       []policyFinding
	since, until   time.Time
	administrators map[accesstypes.User][]accesstypes.Period
}

// rebuilt answers the snapshot of next at now, compiled again for the places moved and
// for every place whose rows name a group that changed in them, or false where the whole
// snapshot must be compiled: s does not answer at now; the every-tenant place is among
// the places, since every tenant reads it; or a grant a place keeps names a permission, a
// resource, a field or a condition the snapshot has not compiled (known). It never changes
// s. The snapshot answered shares s's tables, every, and the part of each place not
// compiled again. Where the whole application's place is compiled again, each person's
// grants there are joined again with those every account holds on its own rows
// (joinAccountGrants), as the whole compile joins them.
func (s *snapshot) rebuilt(
	next *policySource, moved []accesstypes.PolicyScope, defaults *defaultRoles, collection PermissionCollection, administrators []accesstypes.Role, now time.Time,
) (*snapshot, bool) {
	if s.source == nil || !s.holdsAt(now) {
		return nil, false
	}
	places := s.placesToCompile(next, moved)
	if slices.ContainsFunc(places, accesstypes.PolicyScope.IsEveryDomain) {
		return nil, false
	}

	compiled := make(map[accesstypes.PolicyScope]*compiledPlace, len(places))
	for _, place := range places {
		part, ok := s.compilePlace(next, place, defaults, collection, administrators, now)
		if !ok {
			return nil, false
		}
		compiled[place] = part
	}

	rebuilt := *s
	rebuilt.source = next
	rebuilt.loadedAt = now
	rebuilt.domains = maps.Clone(s.domains)
	if s.administrators != nil {
		rebuilt.administrators = maps.Clone(s.administrators)
	}
	rebuilt.findings = make([]policyFinding, 0, len(s.findings))
	for _, f := range s.findings {
		if _, again := compiled[f.place()]; !again {
			rebuilt.findings = append(rebuilt.findings, f)
		}
	}
	for _, place := range places {
		part := compiled[place]
		rebuilt.findings = append(rebuilt.findings, part.findings...)
		// The window narrows to the places' own: the snapshot holds the assignments that
		// count between the latest start or end at or before now and the earliest after
		// it of every place, and the places not compiled again keep the bounds s had.
		// A bound s had from a row that is gone stays, so the window may end at a period
		// that no longer exists: the clock reaching it costs one whole compile (windowAt),
		// never a wrong answer.
		if part.since.After(rebuilt.since) {
			rebuilt.since = part.since
		}
		if !part.until.IsZero() && (rebuilt.until.IsZero() || part.until.Before(rebuilt.until)) {
			rebuilt.until = part.until
		}
		domain, inTenant := place.Domain()
		if !inTenant {
			rebuilt.global = part.scope

			continue
		}
		if part.scope == nil {
			delete(rebuilt.domains, domain)
		} else {
			rebuilt.domains[domain] = part.scope
		}
		if rebuilt.administrators != nil {
			if len(part.administrators) == 0 {
				delete(rebuilt.administrators, domain)
			} else {
				rebuilt.administrators[domain] = part.administrators
			}
		}
	}
	sortFindings(rebuilt.findings)
	if slices.ContainsFunc(places, accesstypes.PolicyScope.IsGlobal) {
		rebuilt.joinAccountGrants()
	}

	return &rebuilt, true
}

// placesToCompile answers the places a change compiles again, sorted: the places moved,
// and every other place whose rows name a group that changed in them, by a group's role or
// a group's role on a record. With no group changed no other place is looked at.
func (s *snapshot) placesToCompile(next *policySource, moved []accesstypes.PolicyScope) []accesstypes.PolicyScope {
	places := make(map[accesstypes.PolicyScope]bool, len(moved))
	for _, place := range moved {
		places[place] = true
	}
	changed := changedGroups(s.source, next, moved)
	if len(changed) > 0 {
		for place, records := range next.places {
			if !places[place] && namesGroup(records, changed) {
				places[place] = true
			}
		}
	}

	return slices.SortedFunc(maps.Keys(places), policy.CompareScopes)
}

// changedGroups answers the groups that changed in the places moved, from the rows before
// to the rows after: a group whose row is in one and not the other or is kept in another
// place, and a group whose people, each with the period of their place, are not the same.
func changedGroups(before, after *policySource, moved []accesstypes.PolicyScope) map[accesstypes.Group]bool {
	changed := make(map[accesstypes.Group]bool)
	for _, place := range moved {
		was, is := groupsHeld(before.places[place]), groupsHeld(after.places[place])
		for group, then := range was {
			if held, ok := is[group]; !ok || held.scope != then.scope || !slices.Equal(held.members, then.members) {
				changed[group] = true
			}
		}
		for group := range is {
			if _, ok := was[group]; !ok {
				changed[group] = true
			}
		}
	}

	return changed
}

// groupHeld is a group as a place's rows hold it: where it is kept, and its people, each
// with the period of their place, sorted.
type groupHeld struct {
	scope   accesstypes.PolicyScope
	members []string
}

// groupsHeld answers the groups records hold, by id.
func groupsHeld(records *policy.Records) map[accesstypes.Group]*groupHeld {
	held := make(map[accesstypes.Group]*groupHeld)
	if records == nil {
		return held
	}
	for _, group := range records.Groups {
		held[group.ID] = &groupHeld{scope: group.Scope}
	}
	for _, member := range records.GroupMembers {
		group, ok := held[member.Group]
		if !ok {
			continue
		}
		group.members = append(group.members, string(member.User)+"|"+member.Period.Start.UTC().Format(time.RFC3339Nano)+"|"+member.Period.End.UTC().Format(time.RFC3339Nano))
	}
	for _, group := range held {
		slices.Sort(group.members)
	}

	return held
}

// namesGroup reports whether records hold a group's role or a group's role on a record of
// one of the groups.
func namesGroup(records *policy.Records, groups map[accesstypes.Group]bool) bool {
	for i := range records.Memberships {
		if m := &records.Memberships[i]; m.Member.Kind == policy.SubjectGroup && groups[accesstypes.Group(m.Member.Name)] {
			return true
		}
	}
	for i := range records.RecordMemberships {
		if m := &records.RecordMemberships[i]; m.Member.Kind == policy.SubjectGroup && groups[accesstypes.Group(m.Member.Name)] {
			return true
		}
	}

	return false
}

// placeRecords answers the rows a place compiles from: its own rows of next, with the row
// of every group they name that another place keeps, and the people of each of those
// kept for the whole application, so the group functions see what the whole compile sees.
// A group kept in another tenant gives the place nobody, so its people are not read.
func placeRecords(next *policySource, place accesstypes.PolicyScope) *policy.Records {
	own := next.places[place]
	if own == nil {
		own = &policy.Records{}
	}
	named := make(map[accesstypes.Group]bool)
	for i := range own.Memberships {
		if m := &own.Memberships[i]; m.Member.Kind == policy.SubjectGroup {
			named[accesstypes.Group(m.Member.Name)] = true
		}
	}
	for i := range own.RecordMemberships {
		if m := &own.RecordMemberships[i]; m.Member.Kind == policy.SubjectGroup {
			named[accesstypes.Group(m.Member.Name)] = true
		}
	}
	kept, members := next.kept(), next.membersOf()
	var groups []policy.Group
	var people []policy.GroupMember
	for _, group := range slices.Sorted(maps.Keys(named)) {
		where, ok := kept[group]
		if !ok || where == place {
			continue
		}
		groups = append(groups, policy.Group{ID: group, Scope: where})
		if _, inTenant := where.Domain(); !inTenant {
			people = append(people, members[group]...)
		}
	}

	return &policy.Records{
		Grants:            own.Grants,
		Memberships:       own.Memberships,
		Roles:             own.Roles,
		Groups:            slices.Concat(own.Groups, groups),
		GroupMembers:      slices.Concat(own.GroupMembers, people),
		RecordMemberships: own.RecordMemberships,
	}
}

// compilePlace compiles one place alone, by the whole compile's functions in its order:
// the place's roles and grants, with, for the whole application, the role file's grants
// there and the grants every account holds on its own rows (accountRecordGrants), its
// grants held to the tables (known), its groups' roles folded, its memberships resolved
// with its custom roles and, for a tenant, those held in every tenant, a tenant's roles on
// records, the memberships that count at now, and the whole application's part
// (compileScope) or a tenant's overlay on every (overlayScope). It answers false where
// known does, and where the account grants cannot be rendered, which the whole compile
// reports.
func (s *snapshot) compilePlace(
	next *policySource, place accesstypes.PolicyScope, defaults *defaultRoles, collection PermissionCollection, administrators []accesstypes.Role, now time.Time,
) (*compiledPlace, bool) {
	records := placeRecords(next, place)
	domain, inTenant := place.Domain()

	customs, storeGrants, findings := definedRoles(records, defaults)
	var released []policy.Grant
	if place.IsGlobal() {
		all := defaults.allGrants()
		for i := range all {
			if all[i].Scope.IsGlobal() {
				released = append(released, all[i])
			}
		}
		accountGrants, err := accountRecordGrants(defaults, collection)
		if err != nil {
			return nil, false
		}
		released = append(released, accountGrants...)
	}
	grants, skipped, ok := s.known(released, storeGrants, collection, defaults.authName())
	if !ok {
		return nil, false
	}
	for _, g := range skipped {
		findings = append(findings, g)
	}
	folded, skippedRoles := foldGroups(records)
	findings = append(findings, skippedRoles...)
	if every := next.places[accesstypes.EveryDomainPolicyScope()]; inTenant && every != nil {
		// A tenant's membership may name a custom role held in every tenant.
		everyCustoms, _, _ := definedRoles(&policy.Records{Roles: every.Roles, Grants: every.Grants}, defaults)
		maps.Copy(customs, everyCustoms)
	}
	memberships, orphaned := resolvedMemberships(folded, defaults, customs)
	findings = append(findings, orphaned...)
	if inTenant {
		held, heldFindings := recordRoleMemberships(records, defaults)
		memberships = append(memberships, held...)
		findings = append(findings, heldFindings...)
	}
	part := &compiledPlace{findings: findings}
	memberships, part.since, part.until = countingAt(memberships, now)

	global, _, byDomain := groupByScope(grants, memberships)
	if !inTenant {
		part.scope = s.compileScope(global.grants, global.memberships)

		return part, true
	}
	if rows := byDomain[domain]; rows != nil {
		part.scope = s.overlayScope(s.every, rows.grants, rows.memberships)
	}
	part.administrators = compileTenantAdministrators(records, administrators)[domain]

	return part, true
}

// known does to each grant what intern does, by the same rule with the same skip, and
// reads the tables where intern writes them: ok is false where a grant it keeps names a
// permission, a resource, a field or a condition text the tables do not hold, which only
// a whole compile adds. released and stored are as intern takes them.
func (s *snapshot) known(released, stored []policy.Grant, collection PermissionCollection, auth string) (kept []policy.Grant, skipped []*SkippedGrant, ok bool) {
	rule := newGrantRule(collection, auth)
	parsed := make(map[string]condition.Expr)
	parse := func(text string) (condition.Expr, error) {
		if id, held := s.condIDs[text]; held {
			return s.compiled[id], nil
		}
		if expr, held := parsed[text]; held {
			return expr, nil
		}
		expr, err := parseStoredCondition(text)
		if err != nil {
			return nil, err
		}
		parsed[text] = expr

		return expr, nil
	}

	kept = make([]policy.Grant, 0, len(released)+len(stored))
	all := slices.Concat(released, stored)
	for i := range all {
		g := &all[i]
		if reason := rule.unusable(g, i >= len(released), parse); reason != nil {
			skipped = append(skipped, newSkippedGrant(g, reason))

			continue
		}
		if !s.holdsNames(g) {
			return nil, nil, false
		}
		kept = append(kept, *g)
	}

	return kept, skipped, true
}

// holdsNames reports whether the tables hold the grant's permission, resource, field and
// condition text.
func (s *snapshot) holdsNames(g *policy.Grant) bool {
	if _, ok := s.perms[g.Perm]; !ok {
		return false
	}
	resID, ok := s.resources[g.Resource]
	if !ok {
		return false
	}
	if g.Field != "" && g.Field != "*" {
		if _, ok := s.fields[resID][g.Field]; !ok {
			return false
		}
	}
	if g.Condition != "" {
		if _, ok := s.condIDs[g.Condition]; !ok {
			return false
		}
	}

	return true
}
