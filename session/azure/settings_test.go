package azure

import (
	"fmt"
	"strings"
	"testing"

	"github.com/impulseframework/impulse/session/mock/mock_signin"
	"github.com/impulseframework/impulse/session/signin"
	"go.uber.org/mock/gomock"
)

// tenantHill is a tenant id with letters in it, so a test can write it in another case.
const tenantHill = "abcdef01-2345-4678-9abc-def012345678"

// entryFailure and administeredFailure are the settings failures, after the
// registration's name, of an entry out of shape and of a tenant the set does not name.
func entryFailure(entry string) string {
	return fmt.Sprintf("tenants: %q is not <name>=<tenant id>; list them as <name>=<tenant id>, comma-separated", entry)
}

func administeredFailure(id string) string {
	return fmt.Sprintf("administered tenants: %q is not one of the tenants the registration names; correct it, or leave the setting empty", id)
}

// tenantWant is what a set says of one tenant: whether it admits a token of the tenant,
// the organization it stores for it, and whether it declares the tenant attesting.
type tenantWant struct {
	tid          string
	admitted     bool
	organization string
	attests      bool
}

// assertTenants holds a set to what a settings test wants of it: the settings failure
// SignIn reads (wantFailure, the text after the registration's name), then validate's
// refusal (wantErrHas), then what it admits and declares of each tenant.
func assertTenants(t *testing.T, tenants TenantSet, wantFailure, wantErrHas string, want []tenantWant) {
	t.Helper()

	failure := tenants.settingsFailure("directory")
	if (failure != nil) != (wantFailure != "") || (failure != nil && !strings.HasSuffix(failure.Error(), "the directory registration's "+wantFailure)) {
		t.Fatalf("settingsFailure() = %v, want one ending %q", failure, wantFailure)
	}
	if failure != nil {
		return
	}
	err := tenants.validate()
	if (err != nil) != (wantErrHas != "") || (err != nil && !strings.Contains(err.Error(), wantErrHas)) {
		t.Fatalf("validate() error = %v, want one containing %q", err, wantErrHas)
	}
	if err != nil {
		return
	}
	for _, w := range want {
		organization, ok := tenants.admits(w.tid)
		if ok != w.admitted || organization != w.organization {
			t.Errorf("admits(%q) = %q, %v; want %q, %v", w.tid, organization, ok, w.organization, w.admitted)
		}
		if got := tenants.attests(w.tid); got != w.attests {
			t.Errorf("attests(%q) = %v, want %v", w.tid, got, w.attests)
		}
	}
}

func TestListedTenants(t *testing.T) {
	t.Parallel()

	listed := []tenantWant{
		{tid: tenantLake, admitted: true, organization: "lab-a"},
		{tid: tenantRiver, admitted: true, organization: "lab-b"},
		{tid: tenantOther},
	}
	tests := []struct {
		name        string
		list        string
		wantFailure string
		wantErrHas  string
		want        []tenantWant
	}{
		{name: "each entry is a named tenant", list: "lab-a=" + tenantLake + ",lab-b=" + tenantRiver, want: listed},
		{name: "space and empty entries are passed over", list: " lab-a = " + tenantLake + " , ,lab-b=" + tenantRiver + ", ", want: listed},
		{name: "an empty list names none", list: "", wantFailure: "tenants: none is listed; list them as <name>=<tenant id>, comma-separated"},
		{name: "a blank list names none", list: "  ", wantFailure: "tenants: none is listed; list them as <name>=<tenant id>, comma-separated"},
		{name: "a list of empty entries names none", list: ",", wantFailure: "tenants: none is listed; list them as <name>=<tenant id>, comma-separated"},
		{name: "an entry with no =", list: "lab-a", wantFailure: entryFailure("lab-a")},
		{name: "an entry with no name", list: "=" + tenantLake, wantFailure: entryFailure("=" + tenantLake)},
		{name: "an entry with no tenant id", list: "lab-a=", wantFailure: entryFailure("lab-a=")},
		{name: "an entry out of shape after a good one", list: "lab-a=" + tenantLake + ",broken", wantFailure: entryFailure("broken")},
		{name: "an id that is not a GUID is validate's", list: "lab-a=not-a-guid", wantErrHas: `Tenants: "not-a-guid" is not a tenant id`},
		{name: "a name used twice is validate's", list: "lab-a=" + tenantLake + ",lab-a=" + tenantRiver, wantErrHas: `the name "lab-a" is used twice`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assertTenants(t, ListedTenants(tt.list), tt.wantFailure, tt.wantErrHas, tt.want)
		})
	}
}

func TestTenantSet_Administered(t *testing.T) {
	t.Parallel()

	consumer := tenantWant{tid: ConsumerTenantID, admitted: true, organization: ConsumerTenantID}
	tests := []struct {
		name        string
		tenants     TenantSet
		wantFailure string
		wantErrHas  string
		want        []tenantWant
	}{
		{
			name: "an empty setting declares none", tenants: Tenant(tenantLake).Administered(""),
			want: []tenantWant{{tid: tenantLake, admitted: true, organization: tenantLake}},
		},
		{
			name: "the one tenant, in another case and with space around it", tenants: Tenant(tenantHill).Administered(" " + strings.ToUpper(tenantHill) + " "),
			want: []tenantWant{{tid: tenantHill, admitted: true, organization: tenantHill, attests: true}},
		},
		{
			name: "a tenant the one tenant is not", tenants: Tenant(tenantLake).Administered(strings.ToUpper(tenantHill)),
			wantFailure: administeredFailure(tenantHill),
		},
		{
			name: "the listed tenant beside personal accounts", tenants: Tenants(Tenant(tenantLake), PersonalAccounts()).Administered(tenantLake),
			want: []tenantWant{{tid: tenantLake, admitted: true, organization: tenantLake, attests: true}, consumer},
		},
		{
			name: "personal accounts do not admit another tenant to declare", tenants: Tenants(Tenant(tenantLake), PersonalAccounts()).Administered(tenantRiver),
			wantFailure: administeredFailure(tenantRiver),
		},
		{
			name: "one of the listed tenants", tenants: ListedTenants("a=" + tenantLake + ",b=" + tenantRiver).Administered(tenantRiver),
			want: []tenantWant{{tid: tenantLake, admitted: true, organization: "a"}, {tid: tenantRiver, admitted: true, organization: "b", attests: true}},
		},
		{
			name: "a tenant the list does not name", tenants: ListedTenants("a=" + tenantLake + ",b=" + tenantRiver).Administered(tenantOther),
			wantFailure: administeredFailure(tenantOther),
		},
		{
			name: "beside any tenant, each is listed by its id and declared", tenants: AnyTenant().Administered(tenantLake + "," + tenantRiver),
			want: []tenantWant{
				{tid: tenantLake, admitted: true, organization: tenantLake, attests: true},
				{tid: tenantRiver, admitted: true, organization: tenantRiver, attests: true},
				{tid: tenantOther, admitted: true, organization: tenantOther},
			},
		},
		{
			name: "beside any tenant and personal accounts", tenants: Tenants(AnyTenant(), PersonalAccounts()).Administered(tenantLake),
			want: []tenantWant{{tid: tenantLake, admitted: true, organization: tenantLake, attests: true}, {tid: tenantOther, admitted: true, organization: tenantOther}, consumer},
		},
		{
			name: "a tenant named twice is listed once", tenants: AnyTenant().Administered(tenantLake + "," + tenantLake),
			want: []tenantWant{{tid: tenantLake, admitted: true, organization: tenantLake, attests: true}},
		},
		{name: "beside any tenant, an id that is not a GUID is validate's", tenants: AnyTenant().Administered("nope"), wantErrHas: `Tenants: "nope" is not a tenant id`},
		{name: "personal accounts alone name no tenant", tenants: PersonalAccounts().Administered(tenantLake), wantFailure: administeredFailure(tenantLake)},
		{name: "the list's failure stands", tenants: ListedTenants("broken").Administered(tenantLake), wantFailure: entryFailure("broken")},
		{name: "a union keeps the failure", tenants: Tenants(ListedTenants("broken"), AnyTenant()), wantFailure: entryFailure("broken")},
		{name: "Attesting keeps the failure", tenants: ListedTenants("broken").Attesting(), wantFailure: entryFailure("broken")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assertTenants(t, tt.tenants, tt.wantFailure, tt.wantErrHas, tt.want)
		})
	}

	t.Run("the one tenant declared is still one tenant, so role synchronization is accepted", func(t *testing.T) {
		t.Parallel()

		tenants := Tenant(tenantHill).Administered(strings.ToUpper(tenantHill))
		if _, one := tenants.one(); !one {
			t.Error("one() = false, want the declared tenant to stay one tenant")
		}
		if err := refuseShape(tenants, signin.RoleSync(mock_signin.NewMockUserRoleManager(gomock.NewController(t)))); err != nil {
			t.Errorf("refuseShape() with role synchronization = %v, want nil", err)
		}
	})

	t.Run("the set it is called on is not changed", func(t *testing.T) {
		t.Parallel()

		base := Tenant(tenantLake)
		if !base.Administered(tenantLake).attests(tenantLake) {
			t.Fatal("Administered() did not declare the tenant")
		}
		if base.attests(tenantLake) {
			t.Error("the set Administered() was called on attests the tenant afterwards, want it unchanged")
		}
	})
}
