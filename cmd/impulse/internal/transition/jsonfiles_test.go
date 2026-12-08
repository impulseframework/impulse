package transition

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestPackageScriptsByKey holds the edits of a workspace's package.json scripts to their
// keys and their segments: a start script added after the last of its object leaves JSON,
// and a removal takes the removed project's segments and scripts whole, and no segment of
// a project whose name begins the same.
func TestPackageScriptsByKey(t *testing.T) {
	t.Parallel()

	const last = "{\n  \"name\": \"beacon-web\",\n  \"scripts\": {\n    \"build\": \"ng build console\",\n    \"start:console\": \"ng serve console --no-hmr\"\n  }\n}\n"
	a := beacon(t, map[string]string{"web/package.json": last})
	var ch Change
	source := &referenceProject{name: "console", start: "ng serve console --no-hmr", flags: map[string]string{"build": ""}}
	Outlet{Name: "portal"}.registerScripts(a, "web", "console", source, &ch)
	got := read(t, a, "web/package.json")
	if want := "{\n  \"name\": \"beacon-web\",\n  \"scripts\": {\n    \"build\": \"ng build console && ng build portal\",\n    \"start:console\": \"ng serve console --no-hmr\",\n    \"start:portal\": \"ng serve portal --no-hmr\"\n  }\n}\n"; got != want {
		t.Errorf("package.json after the addition:\n%s\nwant:\n%s", got, want)
	}

	const shared = "{\n  \"scripts\": {\n    \"start:portal\": \"ng serve portal\",\n    \"build:portal\": \"ng build portal --define \\\"APP_VERSION='${VERSION:-dev}'\\\"\",\n    \"build\": \"ng build portal && ng build portal-lib\",\n    \"lint\": \"ng lint console && ng lint portal-lib && ng lint portal\"\n  }\n}\n"
	a = beacon(t, map[string]string{"web/package.json": shared})
	ch = Change{}
	RemoveOutlet{Name: "portal"}.unregisterScripts(a, "web", "portal", &ch)
	got = read(t, a, "web/package.json")
	if want := "{\n  \"scripts\": {\n    \"build\": \"ng build portal-lib\",\n    \"lint\": \"ng lint console && ng lint portal-lib\"\n  }\n}\n"; got != want {
		t.Errorf("package.json after the removal:\n%s\nwant:\n%s", got, want)
	}
	if want := []string{"web/package.json: removed the portal project's scripts and its part of build and lint"}; !cmp.Equal(want, ch.Did) {
		t.Errorf("Did = %q, want %q", ch.Did, want)
	}
}

// TestRegisterScripts_noScripts holds what the change says of a package.json that holds no
// scripts: the file was read, so the line says what it lacks, and the file stays as it is.
func TestRegisterScripts_noScripts(t *testing.T) {
	t.Parallel()

	const bare = "{\n  \"name\": \"beacon-web\"\n}\n"
	a := beacon(t, map[string]string{"web/package.json": bare})
	var ch Change
	source := &referenceProject{name: "console", start: "ng serve console --no-hmr", flags: map[string]string{"build": ""}}
	Outlet{Name: "portal"}.registerScripts(a, "web", "console", source, &ch)
	if got := read(t, a, "web/package.json"); got != bare {
		t.Errorf("package.json changed:\n%s", got)
	}
	if want := []string{"web/package.json: it holds no scripts; add start:portal, build, and lint scripts for the portal project"}; !cmp.Equal(want, ch.Skipped) {
		t.Errorf("Skipped = %q, want %q", ch.Skipped, want)
	}
}

// TestRenamedPackage holds a site's copy of package.json to the places that name the
// project: its name's part, a script's key and the words of a script, and no dependency
// whose name holds the project's word.
func TestRenamedPackage(t *testing.T) {
	t.Parallel()

	const pkg = "{\n  \"name\": \"beacon-console-web\",\n  \"scripts\": {\n    \"start:console\": \"ng serve console --no-hmr\",\n    \"build\": \"ng build console\",\n    \"test\": \"bun run console-table-printer\"\n  },\n  \"dependencies\": {\n    \"console-table-printer\": \"2.12.1\"\n  }\n}\n"
	got, err := renamedPackage([]byte(pkg), "console", "portal")
	if err != nil {
		t.Fatalf("renamedPackage() error = %v", err)
	}
	want := "{\n  \"name\": \"beacon-portal-web\",\n  \"scripts\": {\n    \"start:portal\": \"ng serve portal --no-hmr\",\n    \"build\": \"ng build portal\",\n    \"test\": \"bun run console-table-printer\"\n  },\n  \"dependencies\": {\n    \"console-table-printer\": \"2.12.1\"\n  }\n}\n"
	if diff := cmp.Diff(want, string(got)); diff != "" {
		t.Errorf("renamedPackage() mismatch (-want +got):\n%s", diff)
	}
	if got := string(renamedIgnore([]byte("console/src/app/core/service/zz_gen_*.ts\nconsole\nother/console/x\n"), "console", "portal")); got != "portal/src/app/core/service/zz_gen_*.ts\nportal\nother/console/x\n" {
		t.Errorf("renamedIgnore() = %q", got)
	}
}

// TestPruneGrantsByElement holds the grants a role file loses to their resource, wherever
// the key stands in the grant and whatever the grant nests, and the rest of the file to its
// bytes, laid out four spaces a level as it is.
func TestPruneGrantsByElement(t *testing.T) {
	t.Parallel()

	const roles = `{
    "auth": "staff",
    "roles": {
        "global": [
            {
                "name": "Administrator",
                "description": "Manages people, keeps groups of people, and mails password reset links.",
                "permissions": {
                    "Execute": [
                        {
                            "fields": ["Email"],
                            "resource": "ResetStaffPassword"
                        },
                        {
                            "resource": "AssignStaffRole"
                        },
                        {
                            "resource": "SetStaffPassword",
                            "condition": {"tenant": "x"}
                        }
                    ]
                }
            }
        ],
        "domain": []
    }
}
`
	a := beacon(t, map[string]string{"pkg/auth/staff/roles.json": roles})
	gone := map[string]bool{"zz_gen_reset_staff_password.go": true, "zz_gen_set_staff_password.go": true}
	pruned, err := pruneGrants(a, "pkg/auth/staff/roles.json", gone, administratorMailsNoResets)
	if err != nil {
		t.Fatalf("pruneGrants() error = %v", err)
	}
	if want := []string{"ResetStaffPassword", "SetStaffPassword"}; !cmp.Equal(want, pruned) {
		t.Errorf("pruneGrants() = %q, want %q", pruned, want)
	}
	want := strings.Replace(roles, `                        {
                            "fields": ["Email"],
                            "resource": "ResetStaffPassword"
                        },
                        {
                            "resource": "AssignStaffRole"
                        },
                        {
                            "resource": "SetStaffPassword",
                            "condition": {"tenant": "x"}
                        }
`, `                        {
                            "resource": "AssignStaffRole"
                        }
`, 1)
	want = strings.Replace(want, "keeps groups of people, and mails password reset links.", "and keeps groups of people.", 1)
	got := read(t, a, "pkg/auth/staff/roles.json")
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("roles.json mismatch (-want +got):\n%s", diff)
	}
	if !json.Valid([]byte(got)) {
		t.Errorf("roles.json is not JSON:\n%s", got)
	}
}
