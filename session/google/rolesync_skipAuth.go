//go:build skipAuth

package google

import (
	"context"
	"strings"

	"github.com/impulseframework/impulse/session/internal/util"
)

// skipAuthGroupDomain is the domain the simulated lookup spells its groups under: a
// reserved name that resolves nowhere, so a simulated group can never be mistaken for a
// real one.
const skipAuthGroupDomain = "skipauth.invalid"

// defaultGroupsReader is the simulation under the skipAuth build tag: the lookup of a
// registration whose verifier is the package's own, which is simulated there too. A
// registration given a verifier of another type puts Google's lookup back
// (withoutSimulation).
func defaultGroupsReader() groupsReader {
	return simulatedGroups{}
}

// simulatedGroups is the lookup beside the simulated verifier under the skipAuth build
// tag: no call to Google. The token it is handed is not a token but the roles the login
// route's address named, joined with commas, which the simulated sign-in passed in its
// place (OIDC.Verify), and it answers one group per entry, spelled
// <role>@skipauth.invalid in lowercase, empty entries ignored, the way the simulated
// sign-in answers who the person is. The roles are the sign-in's own, so nesting adds
// nothing. It never reads the token of a verifier of another type that the
// configuration set (Config.Authenticator): that one is a real token, and Google is
// asked with it.
type simulatedGroups struct{}

func (simulatedGroups) DirectGroups(_ context.Context, roles, _ string) ([]string, error) {
	return simulatedRoleGroups(roles), nil
}

func (simulatedGroups) NestedGroups(_ context.Context, roles, _ string) ([]string, error) {
	return simulatedRoleGroups(roles), nil
}

// simulatedRoleGroups spells each of the comma-separated roles as its group.
func simulatedRoleGroups(roles string) []string {
	var groups []string
	for role := range strings.SplitSeq(roles, ",") {
		role = strings.TrimSpace(role)
		if role == "" {
			continue
		}
		groups = append(groups, util.LowerASCII(role)+"@"+skipAuthGroupDomain)
	}

	return groups
}

// roleFromGroup derives a role name from a group. Under the skipAuth build tag, where
// the lookup is the simulation, a group at skipauth.invalid names its role outright, with
// no prefix to strip, because the simulation has no naming convention to follow and the
// developer naming the roles on the development sign-in page should not have to know
// the prefix. Any other group is read by the naming convention, so a real group still
// works. Where the lookup asks Google (withoutSimulation), the naming convention alone
// decides, as in a build without the tag.
func (g *groupSync) roleFromGroup(group string) (string, bool) {
	if _, simulation := g.groups.(simulatedGroups); simulation {
		if name, ok := strings.CutSuffix(group, "@"+skipAuthGroupDomain); ok {
			return name, name != ""
		}
	}

	return g.roleFromPrefixedGroup(group)
}

// withoutSimulation is the configuration of a registration whose verifier is not the
// package's own, so not simulated: the token that verifier returns is a real one, and
// the lookup asks Google with it where the configuration would have read it as the
// roles the development sign-in named. It answers a copy, since one RoleSync value may
// serve a second registration that is simulated, and it leaves a lookup that is not the
// simulation as it is.
func (g *groupSync) withoutSimulation() *groupSync {
	if g == nil {
		return nil
	}
	if _, simulation := g.groups.(simulatedGroups); !simulation {
		return g
	}
	asked := *g
	asked.groups = cloudIdentityGroups{}

	return &asked
}
