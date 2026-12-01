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

// TestGeneratedIdentityMarksUsernamesPersonal holds every list of the generated identity
// management to the rule that a person's username is personal data: a filter by it
// travels in a request's body, never in a URL, so no address, bookmark or request log
// holds one. It reads the committed declarations under pkg/identity (no emulator): every
// field named Username, or ending in Username, of type string or *string, whose tag names
// a column, carries conditions:"pii". A list the generator gains later is held to it the
// day it is regenerated. The walk must meet such a field in the users table's
// declaration of both auths, the Sessions list, a sector's people and the audit log,
// which proves it reads the tree.
func TestGeneratedIdentityMarksUsernamesPersonal(t *testing.T) {
	t.Parallel()

	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	root := filepath.Join(filepath.Dir(thisFile), "..", "..", "pkg", "identity")
	field := regexp.MustCompile(`^\s*(\w*Username)\s+\*?string\s+\x60([^\x60]*)\x60`)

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
			found[path] = true
			if !strings.Contains(match[2], `conditions:"pii"`) {
				t.Errorf(`%s: the field %s holds a username and is not marked personal data. Add conditions:"pii" to its tag in the generator's template.`, path, match[1])
			}
		}

		return nil
	})
	if err != nil {
		t.Fatalf("walking %s: %v", root, err)
	}
	for _, file := range []string{
		"internal/crewresources/crew_session_users.go",
		"internal/crewresources/crew_listed_sessions.go",
		"internal/crewresources/crew_sector_users.go",
		"crewidentity/crew_listed_audit_records.go",
		"internal/membersresources/members_session_users.go",
	} {
		if !found[file] {
			t.Errorf("%s: no username field found there, so the walk did not read the generated declarations", file)
		}
	}
}
