package session

import (
	"testing"

	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/session/sessioninfo"
)

// TestSeatedBy pins which invitation's tenant the application opens in once a sign-in
// has accepted invitations: the one the browser carried where it was accepted, and
// otherwise the oldest accepted of those that waited for the person's address, so a
// person whose opened invitation ended in the instant of the sign-in lands in the tenant
// of the first one accepted beside it.
func TestSeatedBy(t *testing.T) {
	t.Parallel()

	invitation := func(tenant string, accepted bool) *sessioninfo.Invitation {
		return &sessioninfo.Invitation{ID: impulse.Must(impulse.NewUUID()), TenantID: tenant, Accepted: accepted}
	}
	tests := []struct {
		name    string
		carried *sessioninfo.Invitation
		waiting []*sessioninfo.Invitation
		want    string
	}{
		{
			name:    "the browser's invitation accepted gives its tenant, before any that waited",
			carried: invitation("north", true),
			waiting: []*sessioninfo.Invitation{invitation("south", true)},
			want:    "north",
		},
		{
			name:    "the browser's invitation not accepted, and the second of two that waited accepted: that one",
			carried: invitation("north", false),
			waiting: []*sessioninfo.Invitation{invitation("south", false), invitation("east", true)},
			want:    "east",
		},
		{
			name:    "no invitation the browser carries, and two that waited accepted: the oldest",
			waiting: []*sessioninfo.Invitation{invitation("south", true), invitation("east", true)},
			want:    "south",
		},
		{
			name:    "none accepted: none",
			carried: invitation("north", false),
			waiting: []*sessioninfo.Invitation{invitation("south", false)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := seatedBy(tt.carried, tt.waiting)
			switch {
			case tt.want == "" && got != nil:
				t.Errorf("seatedBy() = the invitation into %q, want none", got.TenantID)
			case tt.want != "" && (got == nil || got.TenantID != tt.want):
				t.Errorf("seatedBy() = %+v, want the invitation into %q", got, tt.want)
			}
		})
	}
}
