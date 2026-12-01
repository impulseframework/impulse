package generate

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// TestGeneratedIdentityMarksPersonalData holds every list of the generated identity
// management to the rule that a person's username and email address are personal data: a
// filter by one travels in a request's body, never in a URL, so no address, bookmark or
// request log holds one. It reads the committed declarations under pkg/identity (no
// emulator): every field of type string or *string whose tag names a column carries
// conditions:"pii" where it is named Username or ends in Username, is named Email or
// EmailAtLink, is the Subject of a list of failed sign-ins, or is the SubjectName of an
// audit log list, the last two holding a username or an address, or is the DisplayName of
// a tenant's people or the Name of a record's list of holders, each the username of a
// person with no name. A list the generator gains later is held to it the day it is
// regenerated. The walk must meet such a field in the users table's declaration of both
// auths, the Sessions list, a sector's people, the mailed links, the failed sign-ins, the
// audit log, a sector's people's names and a mission's holders, which proves it reads the
// tree.
func TestGeneratedIdentityMarksPersonalData(t *testing.T) {
	t.Parallel()

	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	root := filepath.Join(filepath.Dir(thisFile), "..", "..", "pkg", "identity")
	field := regexp.MustCompile(`^\s*(\w+)\s+\*?string\s+\x60([^\x60]*)\x60`)

	found := make(map[string]bool)
	tree := os.DirFS(root)
	err := fs.WalkDir(tree, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasPrefix(d.Name(), "zz_gen_") {
			return nil
		}
		text, err := fs.ReadFile(tree, path)
		if err != nil {
			return fmt.Errorf("reading %s: %w", path, err)
		}
		for _, line := range strings.Split(string(text), "\n") {
			match := field.FindStringSubmatch(line)
			if len(match) < 3 || !strings.Contains(match[2], `spanner:"`) {
				continue
			}
			holds := personalData(path, match[1])
			if holds == "" {
				continue
			}
			found[path+" "+match[1]] = true
			if !strings.Contains(match[2], `conditions:"pii"`) {
				t.Errorf(`%s: the field %s holds %s and is not marked personal data. Add conditions:"pii" to its tag in the generator's template.`, path, match[1], holds)
			}
		}

		return nil
	})
	if err != nil {
		t.Fatalf("walking %s: %v", root, err)
	}
	for _, want := range []string{
		"internal/crewresources/crew_session_users.go Username",
		"internal/crewresources/crew_listed_sessions.go Username",
		"internal/crewresources/crew_sector_users.go Username",
		"crewidentity/crew_listed_audit_records.go ActorUsername",
		"internal/membersresources/members_session_users.go Username",
		"internal/crewresources/crew_listed_mail_links.go Email",
		"internal/crewresources/crew_listed_sign_in_attempts.go Subject",
		"crewidentity/crew_listed_audit_records.go SubjectName",
		"internal/crewresources/crew_sector_users.go DisplayName",
		"internal/crewresources/crew_mission_holders.go Name",
	} {
		if !found[want] {
			t.Errorf("%s: no such field found there, so the walk did not read the generated declarations", want)
		}
	}
}

// personalData says what a field of the generated identity declarations holds that is
// personal data, by its name and its file, or "" for a field that holds none.
func personalData(path, name string) string {
	switch {
	case name == "Username" || strings.HasSuffix(name, "Username"):
		return "a username"
	case name == "Email" || name == "EmailAtLink":
		return "an email address"
	case name == "Subject" && strings.HasSuffix(path, "_listed_sign_in_attempts.go"),
		name == "SubjectName" && strings.HasSuffix(path, "_audit_records.go"):
		return "a username or an address"
	case name == "DisplayName" && strings.HasSuffix(path, "_sector_users.go"),
		name == "Name" && strings.HasSuffix(path, "_holders.go"):
		return "the username of a person with no name"
	default:
		return ""
	}
}
