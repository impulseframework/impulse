package accesstest

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/accesstypes"
)

// TestUnconditionalRows holds what the proof asks the engine about: each role at its
// scope, every unconditional grant with its base resource and each of its fields, and no
// conditional grant.
func TestUnconditionalRows(t *testing.T) {
	t.Parallel()

	roles := []*access.Role{{
		Name: "Auditor",
		Permissions: map[accesstypes.Permission][]access.Grant{
			"List": {{Resource: "Missions", Fields: []accesstypes.Tag{"title", "hazard"}}},
			"Read": {{Resource: "Missions", Condition: "hazard = 1"}},
		},
	}}
	want := []grantRow{{
		scope: accesstypes.DomainScope("north"),
		role:  "Auditor",
		grants: []grantResources{
			{permission: "List", resources: []accesstypes.Resource{"Missions", "Missions.title", "Missions.hazard"}},
		},
	}}
	if diff := cmp.Diff(want, unconditionalRows(accesstypes.DomainScope("north"), roles), cmp.AllowUnexported(grantRow{}, grantResources{}, accesstypes.Scope{})); diff != "" {
		t.Errorf("unconditionalRows() mismatch (-want +got):\n%s", diff)
	}
}
