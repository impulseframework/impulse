package generation

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

// usersByUsernameColumns are the columns of the users table its index by username holds:
// the key (Username), the table's key (Id) and the stored columns, as the session
// library's Spanner migrations, the auth package's migration and the example
// application's baseline write the index.
var usersByUsernameColumns = []string{"Id", "Username", "Name", "Email", "EmailVerifiedAt", "Disabled", "PasswordChangeRequired", "CreatedAt", "LastSignInAt", "NormalizedUsername"}

// Test_prepareIdentity_listedUsersReadTheIndex holds the whole application's list of
// accounts to the users' index by username: every column of the users table the list's
// query reads is one the index holds, so a first page of the list reads its rows from
// the index, in the list's order, and no row of the table.
func Test_prepareIdentity_listedUsersReadTheIndex(t *testing.T) { //nolint:paralleltest // t.Chdir: the working directory belongs to the whole process
	if !ownProcess(t) {
		return
	}

	// As Test_prepareIdentity: the working directory is the process's, no t.Parallel.
	t.Chdir(t.TempDir())

	r := identityFixtureGenerator(t, slices.Concat(crewEveryTable, crewGroupTables, membersIdentityTables)...)
	r.resource = "pkg/resources"
	r.tableMap["Ships"] = shipsTable()
	writeResourcesPackage(t, "pkg/resources", map[string]string{"ships.go": shipTenantSource})
	if err := r.prepareIdentity(); err != nil {
		t.Fatalf("prepareIdentity() error = %v", err)
	}

	source := readTreeFile(t, "internal/crewresources/crew_listed_users.go")
	start := strings.Index(source, "const crewListedUserQuery = `")
	if start < 0 {
		t.Fatal("the accounts' list holds no query")
	}
	query, _, found := strings.Cut(source[start+len("const crewListedUserQuery = `"):], "`")
	if !found {
		t.Fatal("the accounts' list's query does not end")
	}
	read := regexp.MustCompile(`\bu\.([A-Za-z]+)`).FindAllStringSubmatch(query, -1)
	if len(read) == 0 {
		t.Fatalf("the accounts' list reads no column of the users table: %s", query)
	}
	for _, column := range read {
		if !slices.Contains(usersByUsernameColumns, column[1]) {
			t.Errorf("the whole application's list of accounts reads u.%s, which the users' index by username does not hold: add the column to the index's STORING list in the session library's Spanner migrations, in the auth package's migration and in the example application's baseline, and then to this test", column[1])
		}
	}
}
