package transition

import (
	"cmp"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/impulseframework/impulse/app"
)

// staffBuilder is a builder of the staff auth's identity client that holds the auth's name
// where no package is meant: a string, a local variable, a method reached through the
// receiver, and a comment of its own. %[1]s is the name the file imports the staff auth's
// package under.
const staffBuilder = `// StaffIdentity builds the staff client, as the staff team asked.
func (c *testConfigurer) StaffIdentity() *staffidentity.Client {
	staffRoles, _ := %[1]s.AdministratorRoles()
	_, _ = staffRoles, c.StaffClock()
	label := "staff"
	_ = label
	client, err := staffidentity.NewClient(c.Access(), identitytest.NoSessions{})
	if err != nil {
		panic(err)
	}

	return client
}
`

// partnersBuilder is the partners auth's copy of staffBuilder: its name, the two packages
// it selects from and its doc comment are the partners auth's, and nothing else changes.
const partnersBuilder = `// PartnersIdentity is the partners auth's identity client, built as StaffIdentity builds the
// staff auth's.
func (c *testConfigurer) PartnersIdentity() *partnersidentity.Client {
	staffRoles, _ := partners.AdministratorRoles()
	_, _ = staffRoles, c.StaffClock()
	label := "staff"
	_ = label
	client, err := partnersidentity.NewClient(c.Access(), identitytest.NoSessions{})
	if err != nil {
		panic(err)
	}

	return client
}
`

// withStaffBuilder writes staffBuilder in place of the harness's builder of the staff
// auth's identity client, and, where alias is given, has the file import the staff auth's
// package under it.
func withStaffBuilder(t *testing.T, a *app.App, rel, alias string) {
	t.Helper()

	text := read(t, a, rel)
	builder := regexp.MustCompile(`(?s)// StaffIdentity is .*?\n}\n`)
	if !builder.MatchString(text) {
		t.Fatalf("%s no longer builds the staff auth's identity client as the base writes it:\n%s", rel, text)
	}
	pkg := "staff"
	if alias != "" {
		pkg = alias
		imported := regexp.MustCompile(`\n\t("[^"]+/pkg/auth/staff")\n`)
		if !imported.MatchString(text) {
			t.Fatalf("%s does not import the staff auth's package:\n%s", rel, text)
		}
		text = imported.ReplaceAllString(text, "\n\t"+alias+" $1\n")
		text = regexp.MustCompile(`\bstaff\.`).ReplaceAllString(text, alias+".")
	}
	text = builder.ReplaceAllLiteralString(text, fmt.Sprintf(staffBuilder, pkg))
	if err := os.WriteFile(a.Abs(rel), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestAuth_Apply_copiesTheBuilderOnItsSyntaxTree holds the copy of the builder of the first
// auth's identity client to its syntax tree: the method's name and the two packages it
// selects from are the added auth's, under the command's own doc comment, and a string, a
// local variable or a method of the configurer that holds the first auth's name is as it
// was; the first auth's builder and its comment stay as they were.
func TestAuth_Apply_copiesTheBuilderOnItsSyntaxTree(t *testing.T) {
	t.Parallel()

	for _, alias := range []string{"", "first"} {
		t.Run("within the configurer's file, the package imported as "+cmp.Or(alias, "staff"), func(t *testing.T) {
			t.Parallel()

			const rel = "test/authz/harness_test.go"
			a := newBase(t, "staff")
			withStaffBuilder(t, a, rel, alias)
			a, _ = partnersOutletOver(t, mustDiscover(t, a.Root))

			text := read(t, a, rel)
			holds(t, rel, text, partnersBuilder, fmt.Sprintf(staffBuilder, cmp.Or(alias, "staff")))
			wellFormed(t, a, rel)
		})
		t.Run("through a donor, the package imported as "+cmp.Or(alias, "staff"), func(t *testing.T) {
			t.Parallel()

			const donor, rel = "apps/console/test/authz/harness_test.go", "apps/portal/test/authz/harness_test.go"
			a := baseWithPortal(t)
			withStaffBuilder(t, a, donor, alias)
			added(t, mustDiscover(t, a.Root), &Auth{Name: "partners", Outlet: "portal"})

			text := read(t, a, rel)
			holds(t, rel, text, partnersBuilder)
			if strings.Contains(text, "first ") {
				t.Errorf("%s imports the staff auth's package for the copy:\n%s", rel, text)
			}
			holds(t, donor, read(t, a, donor), fmt.Sprintf(staffBuilder, cmp.Or(alias, "staff")))
			wellFormed(t, a, rel)
		})
	}
}
