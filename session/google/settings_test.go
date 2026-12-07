package google

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// entryFailure and administeredFailure are the settings failures, after the
// registration's name, of an entry out of shape and of a domain no named Workspace has.
func entryFailure(entry string) string {
	return fmt.Sprintf("Workspaces: %q is not <name>=<domain>[+<domain>]; list them as <name>=<domain>[+<domain>], comma-separated", entry)
}

func administeredFailure(domain string) string {
	return fmt.Sprintf("administered Workspaces: %q is not a domain of one of the Workspaces the registration names; correct it, or leave the setting empty", domain)
}

// workspaceWant is what a set says of an account whose verified hd claim is hd: whether
// it admits it, the connection its link carries, and whether the entry attests.
type workspaceWant struct {
	hd         string
	admitted   bool
	connection string
	attests    bool
}

// assertWorkspaces holds a set to what a settings test wants of it: the settings failure
// SignIn reads (wantFailure, the text after the registration's name), then validate's
// refusal (wantErrHas), then the entry it selects for each account.
func assertWorkspaces(t *testing.T, workspaces WorkspaceSet, wantFailure, wantErrHas string, want []workspaceWant) {
	t.Helper()

	failure := workspaces.settingsFailure("directory")
	if (failure != nil) != (wantFailure != "") || (failure != nil && !strings.HasSuffix(failure.Error(), "the directory registration's "+wantFailure)) {
		t.Fatalf("settingsFailure() = %v, want one ending %q", failure, wantFailure)
	}
	if failure != nil {
		return
	}
	err := workspaces.validate()
	if (err != nil) != (wantErrHas != "") || (err != nil && !strings.Contains(err.Error(), wantErrHas)) {
		t.Fatalf("validate() error = %v, want one containing %q", err, wantErrHas)
	}
	if err != nil {
		return
	}
	for _, w := range want {
		connection, attests, ok := workspaces.entryFor(w.hd)
		if ok != w.admitted || connection != w.connection || attests != w.attests {
			t.Errorf("entryFor(%q) = %q, attests %v, admitted %v; want %q, attests %v, admitted %v", w.hd, connection, attests, ok, w.connection, w.attests, w.admitted)
		}
	}
}

func TestListedWorkspaces(t *testing.T) {
	t.Parallel()

	listed := []workspaceWant{
		{hd: "a.example", admitted: true, connection: "lab"},
		{hd: "b.example", admitted: true, connection: "second"},
		{hd: "C.Example", admitted: true, connection: "second"},
		{hd: "d.example"},
	}
	tests := []struct {
		name        string
		list        string
		wantFailure string
		wantErrHas  string
		want        []workspaceWant
	}{
		{name: "each entry is a named Workspace with its domains", list: "lab=a.example,second=b.example+c.example", want: listed},
		{name: "space and empty entries are passed over", list: " lab = a.example , second = b.example + c.example ,", want: listed},
		{name: "an empty list names none", list: "", wantFailure: "Workspaces: none is listed; list them as <name>=<domain>[+<domain>], comma-separated"},
		{name: "an entry with no =", list: "lab", wantFailure: entryFailure("lab")},
		{name: "an entry with no name", list: "=a.example", wantFailure: entryFailure("=a.example")},
		{name: "an entry with no domain", list: "lab=", wantFailure: entryFailure("lab=")},
		{name: "an empty domain is validate's", list: "lab=a.example+", wantErrHas: `Workspaces: "" is not a domain name`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assertWorkspaces(t, ListedWorkspaces(tt.list), tt.wantFailure, tt.wantErrHas, tt.want)
		})
	}
}

func TestWorkspaceSet_Administered(t *testing.T) {
	t.Parallel()

	noWorkspace := workspaceWant{hd: "", admitted: true, connection: AnyAccountConnection}
	openWorkspaces := []workspaceWant{
		{hd: "fleet.example", admitted: true, connection: "fleet.example", attests: true},
		{hd: "FLEET.example", admitted: true, connection: "fleet.example", attests: true},
		{hd: "yard.example", admitted: true, connection: "yard.example", attests: true},
		{hd: "Other.Example", admitted: true, connection: "other.example"},
	}
	tests := []struct {
		name        string
		workspaces  WorkspaceSet
		wantFailure string
		wantErrHas  string
		want        []workspaceWant
	}{
		{
			name: "the one Workspace, by its domain in another case", workspaces: Workspace("fleet", "fleet.example").Administered("FLEET.example"),
			want: []workspaceWant{{hd: "fleet.example", admitted: true, connection: "fleet", attests: true}},
		},
		{
			name: "a domain the one Workspace does not have", workspaces: Workspace("fleet", "fleet.example").Administered("yard.example"),
			wantFailure: administeredFailure("yard.example"),
		},
		{
			name: "the named Workspace beside any Google account", workspaces: Workspaces(Workspace("fleet", "fleet.example"), AnyGoogleAccount()).Administered("fleet.example"),
			want: []workspaceWant{{hd: "fleet.example", admitted: true, connection: "fleet", attests: true}, noWorkspace},
		},
		{
			name: "any Google account does not admit a Workspace to declare", workspaces: Workspaces(Workspace("fleet", "fleet.example"), AnyGoogleAccount()).Administered("yard.example"),
			wantFailure: administeredFailure("yard.example"),
		},
		{
			name: "a domain of one of the listed Workspaces declares the Workspace", workspaces: ListedWorkspaces("lab=a.example+b.example,second=c.example").Administered("b.example"),
			want: []workspaceWant{
				{hd: "a.example", admitted: true, connection: "lab", attests: true},
				{hd: "b.example", admitted: true, connection: "lab", attests: true},
				{hd: "c.example", admitted: true, connection: "second"},
			},
		},
		{
			name: "a domain no listed Workspace has", workspaces: ListedWorkspaces("lab=a.example+b.example,second=c.example").Administered("d.example"),
			wantFailure: administeredFailure("d.example"),
		},
		{name: "beside any Workspace, each is named by its domain and declared", workspaces: AnyWorkspace().Administered("fleet.example, Yard.Example"), want: openWorkspaces},
		{
			name: "beside any Workspace and any Google account", workspaces: Workspaces(AnyWorkspace(), AnyGoogleAccount()).Administered("fleet.example"),
			want: []workspaceWant{openWorkspaces[0], {hd: "yard.example", admitted: true, connection: "yard.example"}, noWorkspace},
		},
		{
			name: "a domain named twice is named once", workspaces: AnyWorkspace().Administered("fleet.example,fleet.example"),
			want: []workspaceWant{openWorkspaces[0]},
		},
		{name: "any Google account alone names no Workspace", workspaces: AnyGoogleAccount().Administered("fleet.example"), wantFailure: administeredFailure("fleet.example")},
		{name: "the list's failure stands", workspaces: ListedWorkspaces("lab").Administered("a.example"), wantFailure: entryFailure("lab")},
		{name: "a union keeps the failure", workspaces: Workspaces(ListedWorkspaces("lab"), AnyWorkspace()), wantFailure: entryFailure("lab")},
		{name: "Attesting keeps the failure", workspaces: ListedWorkspaces("lab").Attesting(), wantFailure: entryFailure("lab")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assertWorkspaces(t, tt.workspaces, tt.wantFailure, tt.wantErrHas, tt.want)
		})
	}

	t.Run("the set it is called on is not changed", func(t *testing.T) {
		t.Parallel()

		base := Workspace("fleet", "fleet.example")
		if _, attests, _ := base.Administered("fleet.example").entryFor("fleet.example"); !attests {
			t.Fatal("Administered() did not declare the Workspace")
		}
		if _, attests, _ := base.entryFor("fleet.example"); attests {
			t.Error("the set Administered() was called on attests the Workspace afterwards, want it unchanged")
		}
	})
}

func TestGroupLookupSetting(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		value       string
		want        GroupLookup
		wantFailure string
	}{
		{name: "empty is the default, direct", value: "", want: DirectGroups()},
		{name: "direct", value: "direct", want: DirectGroups()},
		{name: "case and surrounding space do not matter", value: " Direct ", want: DirectGroups()},
		{name: "nested", value: "NESTED", want: NestedGroups()},
		{name: "anything else carries a failure quoting it", value: "deep", wantFailure: `group lookup: "deep" is not a group lookup; set it to direct or nested, or leave it empty for direct`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			lookup := GroupLookupSetting(tt.value)
			failure := lookupSettingsFailure(RoleSync(nil, "app-", lookup), "directory")
			if (failure != nil) != (tt.wantFailure != "") || (failure != nil && !strings.HasSuffix(failure.Error(), "the directory registration's "+tt.wantFailure)) {
				t.Fatalf("lookupSettingsFailure() = %v, want one ending %q", failure, tt.wantFailure)
			}
			if tt.want != nil && lookup != tt.want {
				t.Errorf("GroupLookupSetting(%q) = %v, want %v", tt.value, lookup, tt.want)
			}
		})
	}

	t.Run("a role sync slot built with the nested setting reads the nested groups", func(t *testing.T) {
		t.Parallel()

		cfg := RoleSync(nil, "app-", GroupLookupSetting("nested")).groupSync()
		groups := newFakeGroups()
		groups.direct["user@example.com"] = []string{"app-admin@example.com"}
		groups.nested["user@example.com"] = []string{"app-admin@example.com", "app-viewer@example.com"}
		cfg.groups = groups

		got, err := cfg.userGroups(t.Context(), "user@example.com", "the-token")
		if err != nil {
			t.Fatalf("groupSync.userGroups() error = %v", err)
		}
		if diff := cmp.Diff([]string{"app-admin@example.com", "app-viewer@example.com"}, got); diff != "" {
			t.Errorf("groupSync.userGroups() mismatch (-want +got):\n%s", diff)
		}
		if groups.mode != lookupNameNested {
			t.Errorf("groupSync.userGroups() ran the %s lookup, want %s", groups.mode, lookupNameNested)
		}
	})

	t.Run("a nil or disabled slot carries no failure", func(t *testing.T) {
		t.Parallel()

		if err := lookupSettingsFailure(nil, "directory"); err != nil {
			t.Errorf("lookupSettingsFailure(nil) = %v, want nil", err)
		}
		if err := lookupSettingsFailure(DisableRoleSync(), "directory"); err != nil {
			t.Errorf("lookupSettingsFailure(DisableRoleSync()) = %v, want nil", err)
		}
	})
}
