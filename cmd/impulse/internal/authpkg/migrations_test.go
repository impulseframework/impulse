package authpkg

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/impulseframework/impulse/access/spannerstore"
)

// TestMigrations_access holds the first of an auth's three migrations to the permission
// store: its up is every statement of the store's DDL under the auth's prefix, each
// followed by ";", a blank line between two; its down drops every index and table the up
// creates, in reverse order; and the two after it are the session library's.
func TestMigrations_access(t *testing.T) {
	t.Parallel()

	migrations, err := Migrations("Partners", "partners", false)
	if err != nil {
		t.Fatalf("Migrations() error = %v", err)
	}
	if len(migrations) != 3 {
		t.Fatalf("Migrations() = %d migrations, want 3", len(migrations))
	}
	stems := []string{migrations[0].Stem, migrations[1].Stem, migrations[2].Stem}
	if want := []string{"PartnersAccess", "PartnersSessionUsers", "PartnersSessions"}; !slices.Equal(stems, want) {
		t.Errorf("the stems = %v, want %v", stems, want)
	}
	store, err := spannerstore.New(nil, spannerstore.WithPrefix("Partners"))
	if err != nil {
		t.Fatal(err)
	}
	statements := store.DDL()
	up := migrations[0].Up
	if want := strings.Join(statements, ";\n\n") + ";\n"; up != want {
		t.Errorf("the access migration's up is not the store's statements:\n%s", up)
	}
	created := regexp.MustCompile(`(?m)^CREATE (?:UNIQUE |NULL_FILTERED )*(TABLE|INDEX) (\w+)`).FindAllStringSubmatch(up, -1)
	var drops []string
	for i := len(created) - 1; i >= 0; i-- {
		drops = append(drops, "DROP "+created[i][1]+" "+created[i][2]+";")
	}
	if want := strings.Join(drops, "\n\n") + "\n"; migrations[0].Down != want {
		t.Errorf("the access migration's down = %q, want %q", migrations[0].Down, want)
	}
	if !strings.Contains(migrations[0].Down, "DROP TABLE PartnersRoles;") {
		t.Errorf("the access migration's down does not drop the roles table:\n%s", migrations[0].Down)
	}
}

// TestMigrations_prefixRefused holds a prefix the permission store refuses to the store's
// own refusal.
func TestMigrations_prefixRefused(t *testing.T) {
	t.Parallel()

	_, want := spannerstore.New(nil, spannerstore.WithPrefix("Not A Prefix"))
	if want == nil {
		t.Fatal("spannerstore.New() took the prefix")
	}
	if _, err := Migrations("Not A Prefix", "partners", false); err == nil || !strings.Contains(err.Error(), "spannerstore.New()") {
		t.Errorf("Migrations() error = %v, want the store's refusal (%v)", err, want)
	}
}
