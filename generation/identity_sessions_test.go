package generation

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse/access"
)

// Test_prepareIdentity_listedSessions pins the list of an auth's sessions a page reads:
// a view beside the sessions table's declaration that repeats its columns, each a
// filter but the times a session was made and signed in, says of each session whether
// it is live and its state in one word, names the person by their present username and
// their name, says how the session signed in and the browser it was signed in from, and
// lists the most recently used first. Live is the session library's rule for a request:
// not ended, used within the session timeout the query reads as a parameter, and, where
// the schema holds the impersonation records, the session's record neither ended nor
// past its time; the state writes the same rule again over the session's columns, so the
// list's select reads Live once. The auth's identity client tells the list the timeout
// where it is built, from the session library.
func Test_prepareIdentity_listedSessions(t *testing.T) { //nolint:paralleltest // t.Chdir: the working directory belongs to the whole process
	if !ownProcess(t) {
		return
	}

	// As Test_prepareIdentity: the working directory is the process's, no t.Parallel.
	t.Chdir(t.TempDir())

	r := identityFixtureGenerator(t, slices.Concat(crewEveryTable, membersIdentityTables)...)
	r.extraOutlets[1].auth = &outletAuth{importPath: membersAuthPath, methods: []AuthMethod{AzureMethod("directory").SyncsRoles()}}
	if err := r.prepareIdentity(); err != nil {
		t.Fatalf("prepareIdentity() error = %v", err)
	}

	live := "(NOT s.Expired\n      AND s.UpdatedAt >= TIMESTAMP_SUB(CURRENT_TIMESTAMP(), INTERVAL @sessionTimeoutMilliseconds MILLISECOND)"
	crew := []string{
		"// @virtual\n\t// @outlet(default)\n\t// @order(UpdatedAt desc)\n\t// @page(default: 25, max: 200)\n\t// @rowWord(session)\n\tCrewListedSession struct {",
		"A session that is neither live nor ended\n\t// timed out. State says which in one word: live, timedOut or ended.",
		"// @primarykey\n\t\tID impulse.UUID `spanner:\"Id\" index:\"true\"`",
		"// @enumerate(CrewListedUsers)\n\t\tUserID *impulse.UUID `spanner:\"UserId\" index:\"true\"`",
		"Username string `spanner:\"Username\" index:\"true\" conditions:\"pii\"`",
		"Name *string `spanner:\"Name\"`",
		"Expired bool `spanner:\"Expired\" index:\"true\"`",
		"Live bool `spanner:\"Live\" index:\"true\"`",
		"State string `spanner:\"State\" index:\"true\"`",
		"SignedInWith *string `spanner:\"SignedInWith\" index:\"true\"`",
		"Browser *string `spanner:\"Browser\"`",
		"AuthenticatedAt *time.Time `spanner:\"AuthenticatedAt\"`",
		"CreatedAt time.Time `spanner:\"CreatedAt\"`",
		"UpdatedAt time.Time `spanner:\"UpdatedAt\" index:\"true\"`",
		"const crewListedSessionQuery = `\nSELECT\n" +
			"  ls.Id AS Id,\n  ls.UserId AS UserId,\n" +
			"  COALESCE(u.Username, ls.Username) AS Username,\n  NULLIF(u.Name, '') AS Name,\n" +
			"  ls.Expired AS Expired,\n  ls.Live AS Live,\n" +
			"  CASE WHEN (NOT ls.Expired\n      AND ls.UpdatedAt >= TIMESTAMP_SUB(CURRENT_TIMESTAMP(), INTERVAL @sessionTimeoutMilliseconds MILLISECOND)\n" +
			"      AND NOT EXISTS (\n        SELECT 1 FROM CrewSessionImpersonations i\n" +
			"        WHERE i.SessionId = ls.Id AND (i.EndedAt IS NOT NULL OR i.ExpiresAt <= CURRENT_TIMESTAMP()))) THEN 'live' WHEN ls.Expired THEN 'ended' ELSE 'timedOut' END AS State,\n" +
			"  (SELECT CASE e.Method\n" +
			"      WHEN 'password' THEN 'Password'\n" +
			"      WHEN 'google' THEN 'Fleet directory'\n" +
			"      WHEN 'impersonation' THEN 'Viewing as someone else'\n" +
			"      WHEN 'azure' THEN e.Method\n      WHEN 'workos' THEN e.Method\n      WHEN 'oidc' THEN e.Method\n" +
			"      ELSE 'Started by the application'\n" +
			"    END\n" +
			"    FROM CrewSessionAuthEvents e\n    WHERE e.SessionId = ls.Id\n    ORDER BY e.Seq\n    LIMIT 1) AS SignedInWith,\n" +
			"  ls.Browser AS Browser,\n  ls.AuthenticatedAt AS AuthenticatedAt,\n  ls.CreatedAt AS CreatedAt,\n  ls.UpdatedAt AS UpdatedAt\n" +
			"FROM (\n  SELECT\n    s.Id AS Id,\n    s.UserId AS UserId,\n    s.Username AS Username,\n    s.Expired AS Expired,\n    " + live,
		"\n      AND NOT EXISTS (\n        SELECT 1 FROM CrewSessionImpersonations i\n        WHERE i.SessionId = s.Id AND (i.EndedAt IS NOT NULL OR i.ExpiresAt <= CURRENT_TIMESTAMP()))) AS Live,\n" +
			"    s.Browser AS Browser,\n    s.AuthenticatedAt AS AuthenticatedAt,\n    s.CreatedAt AS CreatedAt,\n    s.UpdatedAt AS UpdatedAt\n" +
			"  FROM CrewSessions s\n) ls\nLEFT JOIN CrewSessionUsers u ON u.Id = ls.UserId\n`",
		"var crewListedSessionTimeout atomic.Int64",
		"func SetCrewListedSessionTimeout(timeout time.Duration) {\n\tcrewListedSessionTimeout.Store(timeout.Milliseconds())\n}",
		"func (CrewListedSession) Subquery() (query string, params map[string]any) {\n\treturn crewListedSessionQuery, map[string]any{\"sessionTimeoutMilliseconds\": crewListedSessionTimeout.Load()}\n}",
	}
	assertContains(t, "the crew auth's list of its sessions", squashSpace(readTreeFile(t, "internal/crewresources/crew_listed_sessions.go")), squashEach(crew), nil)

	// The members auth's schema holds no impersonation records and no auth events: a
	// session is live by its row and the timeout alone, and says nothing of how it signed
	// in.
	members := []string{
		"MembersListedSession struct {",
		"  CAST(NULL AS STRING) AS SignedInWith,\n  ls.Browser AS Browser,",
		"    " + live + ") AS Live,\n    s.Browser AS Browser,",
		"  FROM MembersSessions s\n) ls\nLEFT JOIN MembersSessionUsers u ON u.Id = ls.UserId\n`",
		"func (MembersListedSession) Subquery() (query string, params map[string]any) {\n\treturn membersListedSessionQuery, map[string]any{\"sessionTimeoutMilliseconds\": membersListedSessionTimeout.Load()}\n}",
	}
	assertContains(t, "the members auth's list of its sessions", squashSpace(readTreeFile(t, "internal/membersresources/members_listed_sessions.go")), squashEach(members), []string{"Impersonations", "NOT EXISTS", "AuthEvents"})

	// The crew auth's schema holds the failed sign-ins too, whose list is told where to
	// ask its limit after the sessions' is told the timeout.
	for file, call := range map[string]string{
		"crewidentity/client.go":    "crewresources.SetCrewListedSessionTimeout(sessions.SessionTimeout())\n\t// The list of the failed sign-ins",
		"membersidentity/client.go": "membersresources.SetMembersListedSessionTimeout(sessions.SessionTimeout())\n\n\treturn &Client{manager: manager}, nil",
	} {
		assertContains(t, file, squashSpace(readTreeFile(t, file)), squashEach([]string{
			"// The list of the auth's sessions says which are live by the timeout the Auth judges a\n\t// request by.\n\t" + call,
		}), nil)
	}
}

// TestIdentityListedSessions_signedInWith pins how the list of the sessions says a
// session signed in, from the auth's registrations: the method of the session's first
// auth event in the words of the login page's button for it, the labels of two
// registrations of one method joined by "or", in declaration order, a label's quote
// escaped as a GoogleSQL string literal escapes it, an impersonation in words, the
// session library's sign-in words no registration carries as the event stores them, and
// any other first event, a step of the application's own, as a session the application
// started; no row is written for a first event of the application's identity, which the
// library never records. Without the auth events table it says nothing, and without the
// users table the person is named by the session's own username, with no name and no
// list of the accounts to open.
func TestIdentityListedSessions_signedInWith(t *testing.T) {
	t.Parallel()

	// stored keeps the session library's sign-in words no registration carries, as stored.
	stored := func(words ...string) string {
		var lines string
		for _, word := range words {
			lines += "      WHEN '" + word + "' THEN e.Method\n"
		}

		return lines
	}
	impersonation := "      WHEN 'impersonation' THEN 'Viewing as someone else'\n"
	application := "      ELSE 'Started by the application'\n    END"
	tests := []struct {
		name            string
		tables          []identityTable
		signIns         []identitySignIn
		wantContains    []string
		wantNotContains []string
	}{
		{
			name:    "a Google registration and the password",
			tables:  []identityTable{identitySessions, identityUsers, identityAuthEvents},
			signIns: []identitySignIn{{Name: "google", Label: "Google", method: "google"}, {Name: "password", Label: "Password", method: "password"}},
			wantContains: []string{
				"  (SELECT CASE e.Method\n      WHEN 'google' THEN 'Google'\n      WHEN 'password' THEN 'Password'\n" +
					impersonation + stored("azure", "workos", "oidc") + application,
				"    FROM CrewSessionAuthEvents e\n    WHERE e.SessionId = ls.Id\n    ORDER BY e.Seq\n    LIMIT 1) AS SignedInWith,",
				"  COALESCE(u.Username, ls.Username) AS Username,\n  NULLIF(u.Name, '') AS Name,",
				") ls\nLEFT JOIN CrewSessionUsers u ON u.Id = ls.UserId\n`",
			},
			wantNotContains: []string{"'application'", "@enumerate"},
		},
		{
			name:         "the accounts' list is the one with what each holds",
			tables:       []identityTable{identitySessions, identityUsers, identityMemberships},
			signIns:      []identitySignIn{{Name: "password", Label: "Password", method: "password"}},
			wantContains: []string{"// @enumerate(CrewListedUsers)\n\t\tUserID *impulse.UUID"},
		},
		{
			name:   "two registrations of one method, one with a quote in its label",
			tables: []identityTable{identitySessions, identityUsers, identityAuthEvents},
			signIns: []identitySignIn{
				{Name: "persona", Label: "Persona", method: "oidc"},
				{Name: "password", Label: "Password", method: "password"},
				{Name: "acme", Label: `Acme's \ directory`, method: "oidc"},
			},
			wantContains: []string{
				"  (SELECT CASE e.Method\n      WHEN 'oidc' THEN 'Persona or Acme\\'s \\\\ directory'\n      WHEN 'password' THEN 'Password'\n" +
					impersonation + stored("google", "azure", "workos") + application,
			},
			wantNotContains: []string{"'application'"},
		},
		{
			name:            "no auth events table",
			tables:          []identityTable{identitySessions, identityUsers},
			signIns:         []identitySignIn{{Name: "password", Label: "Password", method: "password"}},
			wantContains:    []string{"  CAST(NULL AS STRING) AS SignedInWith,\n  ls.Browser AS Browser,"},
			wantNotContains: []string{"AuthEvents", "e.Method"},
		},
		{
			name:    "no users table",
			tables:  []identityTable{identitySessions, identityAuthEvents},
			signIns: []identitySignIn{{Name: "password", Label: "Password", method: "password"}},
			wantContains: []string{
				"  ls.Username AS Username,\n  CAST(NULL AS STRING) AS Name,",
				"  FROM CrewSessions s\n) ls\n`",
			},
			wantNotContains: []string{"JOIN", "u.Username", "@enumerate"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			data := announceData(false, tt.tables...)
			data.Tables.AuthEvents = "CrewSessionAuthEvents"
			data.signIns = tt.signIns
			c := &client{}
			out, err := c.generateTemplateOutput("identityListedSessionsTemplate", identityListedSessionsTemplate, data)
			if err != nil {
				t.Fatalf("generateTemplateOutput() error = %v", err)
			}
			assertContains(t, "the list", squashSpace(string(out)), squashEach(tt.wantContains), tt.wantNotContains)
		})
	}
}

// TestIdentitySessions_client pins that the auth's identity client tells the list of
// its sessions the session timeout only where the schema holds the sessions table, the
// list's one table.
func TestIdentitySessions_client(t *testing.T) {
	t.Parallel()

	call := "crewresources.SetCrewListedSessionTimeout(sessions.SessionTimeout())"
	tests := []struct {
		name            string
		data            *identitySourceData
		wantContains    []string
		wantNotContains []string
	}{
		{name: "a schema that holds the sessions table", data: announceData(false, identityUsers, identitySessions, identityMemberships), wantContains: []string{call}},
		{name: "a schema that holds no sessions table", data: announceData(false, identityUsers, identityMemberships), wantNotContains: []string{"SetCrewListedSessionTimeout"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := &client{}
			out, err := c.generateTemplateOutput("identityClientTemplate", identityClientTemplate, tt.data)
			if err != nil {
				t.Fatalf("generateTemplateOutput() error = %v", err)
			}
			assertContains(t, "the client", squashSpace(string(out)), squashEach(tt.wantContains), squashEach(tt.wantNotContains))
		})
	}
}

// listedSessionsWholeApplication is the list of the crew auth's sessions as an
// application with no tenant record has it written, over the sessions, the accounts and
// the memberships.
const listedSessionsWholeApplication = `// Code generated by resourcegeneration. DO NOT EDIT.
// Source: Auth

package crewidentity

import (
	"sync/atomic"
	"time"

	"github.com/impulseframework/impulse"
)

type (
	// CrewListedSession is one session of the Crew auth as a list shows it: a
	// row of CrewSessions with the columns CrewSession serves of it, and
	// whether it is live. Live says a request that carries the session is still
	// accepted: the session was not ended (Expired), it was used within the Auth's
	// session timeout. It is the session library's rule for a
	// request, read from the database's clock. A session that is neither live nor ended
	// timed out. State says which in one word: live, timedOut or ended. Username is the
	// account's present username, so a person renamed since they signed in is listed,
	// and found, under the name they have now; Name is their name. SignedInWith is how
	// the session signed in, in the words of the login page's button for the method (the
	// first of the session's auth events), and Browser the browser it was signed in
	// from, where it was recognized. A session the application started itself
	// (session.AuthAPI.StartAuthenticatedSession) says "Started by the application": its
	// first event is a step of the application's own, which the library accepts under no
	// sign-in method's name, so every first event that is neither a sign-in method's nor
	// an impersonation's is one. A session established as someone else says "Viewing as
	// someone else", and one signed in through a method the Auth no longer registers says
	// the method's stored word. The list filters by the session's id, the person's id, the
	// username, Expired, Live, State, how the session signed in and the last activity, and
	// lists the most recently used first.
	//
	// @virtual
	// @outlet(default)
	// @order(UpdatedAt desc)
	// @page(default: 25, max: 200)
	// @rowWord(session)
	CrewListedSession struct {
		// @primarykey
		ID impulse.UUID ` + "`" + `spanner:"Id" index:"true"` + "`" + `
		// UserID names a row of the list of the accounts: a page links the row to the
		// account's page by it.
		//
		// @enumerate(CrewListedUsers)
		UserID          *impulse.UUID ` + "`" + `spanner:"UserId" index:"true"` + "`" + `
		Username        string        ` + "`" + `spanner:"Username" index:"true" conditions:"pii"` + "`" + `
		Name            *string       ` + "`" + `spanner:"Name"` + "`" + `
		Expired         bool          ` + "`" + `spanner:"Expired" index:"true"` + "`" + `
		Live            bool          ` + "`" + `spanner:"Live" index:"true"` + "`" + `
		State           string        ` + "`" + `spanner:"State" index:"true"` + "`" + `
		SignedInWith    *string       ` + "`" + `spanner:"SignedInWith" index:"true"` + "`" + `
		Browser         *string       ` + "`" + `spanner:"Browser"` + "`" + `
		AuthenticatedAt *time.Time    ` + "`" + `spanner:"AuthenticatedAt"` + "`" + `
		CreatedAt       time.Time     ` + "`" + `spanner:"CreatedAt"` + "`" + `
		UpdatedAt       time.Time     ` + "`" + `spanner:"UpdatedAt" index:"true"` + "`" + `
	}
)

// crewListedSessionQuery selects the sessions, each with whether it is live,
// written in the inner query, and its state, which writes the same rule again over the
// session's columns. The timeout is read as @sessionTimeoutMilliseconds, in milliseconds.
const crewListedSessionQuery = ` + "`" + `
SELECT
  ls.Id AS Id,
  ls.UserId AS UserId,
  COALESCE(u.Username, ls.Username) AS Username,
  NULLIF(u.Name, '') AS Name,
  ls.Expired AS Expired,
  ls.Live AS Live,
  CASE WHEN (NOT ls.Expired
      AND ls.UpdatedAt >= TIMESTAMP_SUB(CURRENT_TIMESTAMP(), INTERVAL @sessionTimeoutMilliseconds MILLISECOND)) THEN 'live' WHEN ls.Expired THEN 'ended' ELSE 'timedOut' END AS State,
  CAST(NULL AS STRING) AS SignedInWith,
  ls.Browser AS Browser,
  ls.AuthenticatedAt AS AuthenticatedAt,
  ls.CreatedAt AS CreatedAt,
  ls.UpdatedAt AS UpdatedAt
FROM (
  SELECT
    s.Id AS Id,
    s.UserId AS UserId,
    s.Username AS Username,
    s.Expired AS Expired,
    (NOT s.Expired
      AND s.UpdatedAt >= TIMESTAMP_SUB(CURRENT_TIMESTAMP(), INTERVAL @sessionTimeoutMilliseconds MILLISECOND)) AS Live,
    s.Browser AS Browser,
    s.AuthenticatedAt AS AuthenticatedAt,
    s.CreatedAt AS CreatedAt,
    s.UpdatedAt AS UpdatedAt
  FROM CrewSessions s
) ls
LEFT JOIN CrewSessionUsers u ON u.Id = ls.UserId
` + "`" + `

// crewListedSessionTimeout is how long a session of the Crew auth may sit
// idle, in milliseconds: what the list's query reads as @sessionTimeoutMilliseconds. Zero
// until the auth's identity client is built, and then no session is live.
var crewListedSessionTimeout atomic.Int64

// SetCrewListedSessionTimeout tells the list how long a session may sit idle: the
// timeout the Crew auth judges a request by (session.AuthAPI.SessionTimeout). The
// auth's generated identity client calls it where it is built, so the list and the Auth
// say which sessions are live by one length. It is one value for the process, as the
// Auth is.
func SetCrewListedSessionTimeout(timeout time.Duration) {
	crewListedSessionTimeout.Store(timeout.Milliseconds())
}

// Subquery is the query the rows are read from, with the session timeout it reads.
func (CrewListedSession) Subquery() (query string, params map[string]any) {
	return crewListedSessionQuery, map[string]any{"sessionTimeoutMilliseconds": crewListedSessionTimeout.Load()}
}
`

// TestIdentityListedSessions_whoManages pins what the list of the sessions says of who
// manages each session's account. Where the application has a tenant record and the
// schema holds the accounts and the memberships, a row carries the two facts of the
// person's row in the list of the accounts, read over the account the session names as
// that list reads them, once, and the query stands inside the select that says
// ManagedByTenant, as the accounts' own does; a session that names no account has no
// account to read, and neither fact says a tenant manages it. Both facts are marked
// @usesSortFilterQuery, and the list gives a sort-filter query, with the session timeout
// its own reads: its own query with who manages every account joined to the session's
// account in place of the column worked out for each. Where the application has no
// tenant record the list is written as it was, byte for byte, and where the schema holds
// no memberships it names neither fact, marks nothing and gives no sort-filter query.
func TestIdentityListedSessions_whoManages(t *testing.T) {
	t.Parallel()

	sector := &identityTenant{name: "Sector", table: "Sectors", key: "Id", word: "sector"}
	data := func(tenant *identityTenant, tables ...identityTable) *identitySourceData {
		d := announceData(false, tables...)
		d.tenant = tenant

		return d
	}
	facts := []string{
		"UpdatedAt time.Time `spanner:\"UpdatedAt\" index:\"true\"`\n\t\t// @attribute(managedByTenant)\n\t\t// @usesSortFilterQuery\n\t\tManagedByTenant bool `spanner:\"ManagedByTenant\" index:\"true\"`",
		"// @attribute(managingTenant)\n\t\t// @usesSortFilterQuery\n\t\tManagingTenant *string `spanner:\"ManagingTenant\" index:\"true\"`\n\t}",
		"// written in the inner query, its state, which writes the same rule again over the\n// session's columns, and who manages the session's account as CrewListedUser reads it,\n// over the account the session names.",
		"const crewListedSessionQuery = `\nSELECT\n  *,\n  ManagingTenant IS NOT NULL AS ManagedByTenant\nFROM (\nSELECT\n  ls.Id AS Id,",
		"  ls.UpdatedAt AS UpdatedAt,\n  (SELECT IF(COUNT(DISTINCT mh.Held) = 1 AND COUNTIF(mh.Wider) = 0, MIN(mh.HeldNow), NULL)\n",
		"  FROM CrewSessions s\n) ls\nLEFT JOIN CrewSessionUsers u ON u.Id = ls.UserId\n) p\n`",
		"// ManagedByTenant and ManagingTenant are the two facts of the person's row in\n\t// CrewListedUser, under the same names (managedByTenant, managingTenant), and say no\n\t// sector manages a session that names no account: a session is the account's, so who\n\t// may end one is who may manage the account.",
		"\"github.com/impulseframework/impulse/resource\"",
		"// crewListedSessionSortFilterQuery is crewListedSessionQuery with who manages each\n// account worked out for every account together: the same reads without the user, each\n// table once, grouped by the user and joined to the account. A list reads it where it has\n// to know the fact for every account (resource.SortFilterSubqueryer). The two answer the\n// same, and a served test holds them to each other.",
		"// SortFilterSubquery is the query the list reads where it has to know who manages every\n// account: sorted or filtered by it, or held to a condition on it, with the session\n// timeout it reads.\nfunc (CrewListedSession) SortFilterSubquery() (query string, params map[string]any) {\n\treturn crewListedSessionSortFilterQuery, map[string]any{\"sessionTimeoutMilliseconds\": crewListedSessionTimeout.Load()}\n}",
		"var _ resource.SortFilterSubqueryer = CrewListedSession{}",
	}
	tests := []struct {
		name            string
		data            *identitySourceData
		want            string
		wantContains    []string
		wantNotContains []string
		wantOnce        []string
		// sortFilterQuery says the list gives a sort-filter query beside its own.
		sortFilterQuery bool
	}{
		{
			name:            "an application with a tenant record says who manages each session's account",
			data:            data(sector, identitySessions, identityUsers, identityMemberships),
			wantContains:    facts,
			wantOnce:        []string{"  (SELECT IF(COUNT(DISTINCT mh.Held) = 1 AND COUNTIF(mh.Wider) = 0, MIN(mh.HeldNow), NULL)\n", ") mh) AS ManagingTenant"},
			sortFilterQuery: true,
		},
		{
			name: "an application with no tenant record has the list as it was",
			data: data(nil, identitySessions, identityUsers, identityMemberships),
			want: listedSessionsWholeApplication,
		},
		{
			name:            "a schema with no memberships names neither fact",
			data:            data(sector, identitySessions, identityUsers),
			wantContains:    []string{"const crewListedSessionQuery = `\nSELECT\n  ls.Id AS Id,", "LEFT JOIN CrewSessionUsers u ON u.Id = ls.UserId\n`"},
			wantNotContains: []string{"ManagedByTenant", "ManagingTenant", "mt.DomainId", ") p", "SortFilter", "impulse/resource"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := &client{}
			out, err := c.generateTemplateOutput("identityListedSessionsTemplate", identityListedSessionsTemplate, tt.data)
			if err != nil {
				t.Fatalf("generateTemplateOutput() error = %v", err)
			}
			got := string(out)
			if tt.want != "" {
				if diff := cmp.Diff(tt.want, got); diff != "" {
					t.Errorf("the list (-want +got):\n%s", diff)
				}
			}
			for _, want := range tt.wantContains {
				if !strings.Contains(squashSpace(got), squashSpace(want)) {
					t.Errorf("the list does not hold %q", want)
				}
			}
			for _, unwanted := range tt.wantNotContains {
				if strings.Contains(got, unwanted) {
					t.Errorf("the list holds %q", unwanted)
				}
			}
			for _, once := range tt.wantOnce {
				if n := strings.Count(got, once); n != 1 {
					t.Errorf("the list holds %q %d times, want once", once, n)
				}
			}
			if tt.sortFilterQuery {
				assertSortFilterQuery(t, "crew_listed_sessions.go", got, "crewListedSession", membershipsManagingTenants())
			}
		})
	}
}

// TestIdentitySessions_tenant pins a tenant's list of its people's sessions: a view of one
// tenant a page lists, the most recently used first, each session joined to the people
// of every tenant as the tenant's list of people selects them, with the four facts of
// the person's row that a grant's condition reads, and with whether it is live said by
// the one select the whole application's list of the sessions says it by, over the same
// timeout.
func TestIdentitySessions_tenant(t *testing.T) {
	t.Parallel()

	data := announceData(false, identitySessions, identityUsers, identityMemberships, identityAuthEvents, identityImpersonations)
	data.tenant = &identityTenant{name: "Sector", table: "Sectors", key: "Id", word: "sector"}
	data.Package = "crewresources"
	data.Tables.AuthEvents = "CrewSessionAuthEvents"
	data.Tables.Impersonations = "CrewSessionImpersonations"
	data.Policy.DomainUsers = "CrewDomainUsers"
	c := &client{}
	render := func(name, text string) string {
		t.Helper()

		out, err := c.generateTemplateOutput(name, text, data)
		if err != nil {
			t.Fatalf("generateTemplateOutput(%s) error = %v", name, err)
		}

		return string(out)
	}
	live := render("identityLiveSessions", identityLiveSessions)
	got := render("identityTenantSessionsTemplate", identityTenantSessionsTemplate)
	for _, want := range []string{
		"// @virtual\n// @permissionScope(domain)\n// @outlet(default)\n// @order(UpdatedAt desc)\n// @page(default: 25, max: 200)\n// @rowWord(session)\nCrewSectorSession struct {",
		"// @primarykey\nID impulse.UUID `spanner:\"Id\" index:\"true\"`\n// @domain\nDomainID string `spanner:\"DomainId\" index:\"true\"`\n" +
			"UserID impulse.UUID `spanner:\"UserId\" index:\"true\"`\nLive bool `spanner:\"Live\" index:\"true\"`\nSignedInWith *string `spanner:\"SignedInWith\"`\n" +
			"Browser *string `spanner:\"Browser\"`\nAuthenticatedAt *time.Time `spanner:\"AuthenticatedAt\"`\nCreatedAt time.Time `spanner:\"CreatedAt\"`\n" +
			"UpdatedAt time.Time `spanner:\"UpdatedAt\" index:\"true\"`\n" +
			"// @attribute(heldElsewhere)\n// @usesSortFilterQuery\nHeldElsewhere bool `spanner:\"HeldElsewhere\" index:\"true\"`\n" +
			"// @attribute(heldGlobally)\n// @usesSortFilterQuery\nHeldGlobally bool `spanner:\"HeldGlobally\" index:\"true\"`\n" +
			"// @attribute(managedHere)\n// @usesSortFilterQuery\nManagedHere bool `spanner:\"ManagedHere\" index:\"true\"`\n" +
			"// @attribute(managedByAnotherDirectory)\n// @usesSortFilterQuery\nManagedByAnotherDirectory bool `spanner:\"ManagedByAnotherDirectory\" index:\"true\"`\n}",
		"// CrewSectorSession is one session of a person of one Sector: a row for\n// each session of a person of CrewSectorUser, with whether it is live as\n// CrewListedSession says it, how it signed in and the browser it is on.",
		"const crewSectorSessionQuery = `\nSELECT\n  * EXCEPT (HeldHere),\n",
		"SELECT\n  ls.Id AS Id,\n  t.DomainId AS DomainId,\n  u.Id AS UserId,\n  ls.Live AS Live,\n  (SELECT CASE e.Method\n",
		"    WHERE e.SessionId = ls.Id\n    ORDER BY e.Seq\n    LIMIT 1) AS SignedInWith,\n  ls.Browser AS Browser,\n  ls.AuthenticatedAt AS AuthenticatedAt,\n  ls.CreatedAt AS CreatedAt,\n  ls.UpdatedAt AS UpdatedAt,\n",
		"\nJOIN (\n" + live + "\n) ls ON ls.UserId = u.Id\n) p\n`",
		"func (CrewSectorSession) Subquery() (query string, params map[string]any) {\n\t_, params = CrewListedSession{}.Subquery()\n\n\treturn crewSectorSessionQuery, params\n}",
		"func (CrewSectorSession) SortFilterSubquery() (query string, params map[string]any) {\n\t_, params = CrewListedSession{}.Subquery()\n\n\treturn crewSectorSessionSortFilterQuery, params\n}",
		"var _ resource.SortFilterSubqueryer = CrewSectorSession{}",
		"\"github.com/impulseframework/impulse/resource\"",
	} {
		if !strings.Contains(got, want) && !strings.Contains(squashSpace(got), squashSpace(want)) {
			t.Errorf("the list does not hold %q", want)
		}
	}
	// A tenant has no page of the sessions that would filter by the username, the end or
	// the state, and ending a session is no method a caller must enter a tenant for.
	for _, unwanted := range []string{"`spanner:\"Username\"", "`spanner:\"Name\"", "`spanner:\"Expired\"", "`spanner:\"State\"", "TenantsToEnter"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("the list names %s", unwanted)
		}
	}
	// The four facts are worked out once for each person in the list's sort-filter query,
	// its own query with the facts' columns and the people's FROM changed and nothing
	// else, which reads the tables the own query reads.
	sessionTables := tableNames("CrewSessions", "CrewSessionUsers", "CrewSessionAuthEvents", "CrewSessionImpersonations", "CrewUserRoles", "CrewDomainUsers", "Sectors")
	assertTenantSortFilterQuery(t, "crew_sector_sessions.go", got, "crewSectorSession", "  ls.UpdatedAt AS UpdatedAt,", data, sessionTables)
	// Each list writes it once in each of its two queries, its own and its sort-filter
	// query.
	whole := render("identityListedSessionsTemplate", identityListedSessionsTemplate)
	for _, list := range []struct {
		name  string
		text  string
		times int
	}{{"the tenant's list", got, 2}, {"the whole application's list", whole, 2}} {
		if n := strings.Count(list.text, live); n != list.times {
			t.Errorf("%s holds the select of the live sessions %d times, want %d", list.name, n, list.times)
		}
	}
	for _, want := range []string{"WHERE i.SessionId = s.Id", "INTERVAL @sessionTimeoutMilliseconds MILLISECOND", "FROM CrewSessions s"} {
		if !strings.Contains(live, want) {
			t.Errorf("the select of the live sessions does not hold %q", want)
		}
	}

	// Where the tenant record declares a directory and the auth keeps identities, groups
	// and roles on records, the list's own query asks for each session whose directory
	// the person signs in through, and its sort-filter query reads it off the people.
	fullest := announceData(false, identitySessions, identityUsers, identityMemberships, identityGroups, identityRecordUserRoles, identityIdentities)
	fullest.tenant = &identityTenant{
		name: "Sector", table: "Sectors", key: "Id", word: "sector",
		directory: &identityTenantDirectory{OnlyColumn: "DirectoryOnly", Table: "SectorDirectories", TenantColumn: "SectorId", MethodColumn: "Method", ConnectionColumn: "Connection"},
	}
	fullest.heldRecords = []identityHeldRecord{{}}
	fullest.Package = "crewresources"
	fullest.Policy = access.Tables{UserRoles: "CrewUserRoles", Groups: "CrewGroups", GroupMembers: "CrewGroupMembers", RecordUserRoles: "CrewRecordUserRoles", DomainUsers: "CrewDomainUsers"}
	out, err := c.generateTemplateOutput("identityTenantSessionsTemplate", identityTenantSessionsTemplate, fullest)
	if err != nil {
		t.Fatalf("generateTemplateOutput(the fullest application) error = %v", err)
	}
	full := string(out)
	own, sortFilter := queryConstant(t, full, "crewSectorSessionQuery"), queryConstant(t, full, "crewSectorSessionSortFilterQuery")
	for _, want := range []string{"SELECT 1 FROM CrewSessionIdentities li\n    WHERE li.UserId = u.Id AND EXISTS (", "  ) AS ThroughHere,\n", "  ) AS ThroughAnother\nFROM (\n"} {
		if !strings.Contains(own, want) {
			t.Errorf("the fullest list's own query does not ask %q for each session", want)
		}
	}
	if want := "  t.ThroughHere AS ThroughHere,\n  t.ThroughAnother AS ThroughAnother\nFROM (\n"; !strings.Contains(sortFilter, want) {
		t.Errorf("the fullest list's sort-filter query does not read %q off the people", want)
	}
	assertTenantSortFilterQuery(t, "crew_sector_sessions.go", full, "crewSectorSession", "  ls.UpdatedAt AS UpdatedAt,", fullest,
		tableNames("CrewSessions", "CrewSessionUsers", "CrewUserRoles", "CrewDomainUsers", "Sectors", "CrewGroups", "CrewGroupMembers", "CrewRecordUserRoles", "CrewSessionIdentities", "SectorDirectories"))
}

// endSessionWholeApplication is the method that ends one session as the whole
// application's rendering writes it for the crew auth.
const endSessionWholeApplication = `// Code generated by resourcegeneration. DO NOT EDIT.
// Source: Auth

package crewidentity

import (
	"context"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/resource"
	"github.com/impulseframework/impulse/session/sessioninfo"
)

// EndCrewSession ends one session of the Crew auth: the next request that
// carries it is refused. A session established as someone or something else ends with
// its impersonation record; a session that has ended already is left as it is. It names
// the session by its row of CrewListedSession, the list a page shows, so a row of that
// list offers it.
//
// Before it runs, the method says what it does (Warning): for the session the caller
// is using, that ending it signs them out.
//
// @rpc
// @outlet(default)
// @answers(204)
// @warning
type EndCrewSession struct {
	// @target(CrewListedSession)
	SessionID impulse.UUID
}

// Warning says what ending the session does, in the words the person confirms: where
// it is the session the request arrived on, that ending it signs them out. It writes
// nothing.
func (m *EndCrewSession) Warning(ctx context.Context, _ resource.ReadWriteTransaction, _ *Client) (*resource.Warning, error) {
	if sessioninfo.IDFromCtx(ctx) == m.SessionID {
		return &resource.Warning{
			Consequence: "This is the session you are using. Ending it signs you out.",
			Confirm:     "End the session and sign out",
		}, nil
	}

	return &resource.Warning{
		Consequence: "The browser or device this session is on is signed out.",
		Confirm:     "End the session",
	}, nil
}

// Execute buffers the end of the session into the caller's transaction.
func (m *EndCrewSession) Execute(ctx context.Context, txn resource.ReadWriteTransaction, client *Client) error {
	if err := client.manager.EndSession(ctx, txn, m.SessionID); err != nil {
		return errors.Wrap(err, "identity.Manager.EndSession()")
	}

	return nil
}
`

// TestIdentitySessions_endBothSides pins the method that ends one session as each side
// writes it: the whole application's names a row of its list of the sessions, as it
// always has, and a tenant's is the tenant's method of the same act, served under the
// tenant's address, naming a row of the tenant's own list of its people's sessions,
// saying what ending it does as the whole application's does, and refusing a request
// made under no tenant.
func TestIdentitySessions_endBothSides(t *testing.T) {
	t.Parallel()

	sector := &identityTenant{name: "Sector", table: "Sectors", key: "Id", word: "sector"}
	data := func(forTenant bool) *identitySourceData {
		d := announceData(false, identitySessions, identityUsers, identityMemberships)
		d.tenant = sector
		d.ForTenant = forTenant

		return d
	}
	tests := []struct {
		name         string
		data         *identitySourceData
		want         string
		wantContains []string
	}{
		{
			name: "the whole application's",
			data: data(false),
			want: endSessionWholeApplication,
		},
		{
			name: "a tenant's",
			data: data(true),
			wantContains: []string{
				"// @rpc\n// @permissionScope(domain)\n// @outlet(default)\n// @answers(204)\n// @warning\ntype EndCrewSectorSession struct {\n\t// @target(CrewSectorSession)\n\tSessionID impulse.UUID\n}",
				"func (m *EndCrewSectorSession) Warning(ctx context.Context, _ resource.ReadWriteTransaction, _ *Client) (*resource.Warning, error) {",
				"func (m *EndCrewSectorSession) Execute(ctx context.Context, txn resource.ReadWriteTransaction, client *Client) error {\n\t// A tenant's method acts for a request made under the tenant's address.\n\tif _, err := client.manager.Tenant(ctx); err != nil {",
				"// EndCrewSectorSession ends one session of the Crew auth: the next request that\n// carries it is refused. A session established as someone or something else ends with\n// its impersonation record; a session that has ended already is left as it is.\n//\n",
				"// It is a tenant's method: served under the address of one Sector, it names a\n// row of CrewSectorSession, the tenant's own list of its people's sessions. A\n// session of a person who is no row of the tenant's list of people is not found\n// there, and whether the tenant may do this to a person is the role file's to say,\n// in a condition on the method's grant that reads the facts of the row: managedHere\n// says this tenant manages the person's account.\n",
				"client.manager.EndSession(ctx, txn, m.SessionID)",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := &client{}
			out, err := c.generateTemplateOutput("identityEndSessionTemplate", identityEndSessionTemplate, tt.data)
			if err != nil {
				t.Fatalf("generateTemplateOutput() error = %v", err)
			}
			got := string(out)
			if tt.want != "" {
				if diff := cmp.Diff(tt.want, got); diff != "" {
					t.Errorf("the method (-want +got):\n%s", diff)
				}
			}
			for _, want := range tt.wantContains {
				if !strings.Contains(got, want) {
					t.Errorf("the method does not hold %q", want)
				}
			}
			if tt.data.ForTenant && strings.Contains(got, "CrewListedSession") {
				t.Error("a tenant's method names the whole application's list of the sessions")
			}
		})
	}
}

// Test_resourceGenerator_sessionListSources pins where the list of an auth's sessions is
// written: one file in the declarations package, named as the views beside the tables
// are, which a schema without the sessions table is written none of (writeIdentitySources
// writes a file only where the instance holds every table it needs).
func Test_resourceGenerator_sessionListSources(t *testing.T) {
	t.Parallel()

	r := identityFixtureGenerator(t)
	inst := &identityInstance{auth: "Crew", resources: "pkg/identity/internal/crewresources"}
	want := []identitySourceFile{{
		dir: "pkg/identity/internal/crewresources", name: "crew_listed_sessions",
		template: identityListedSessionsTemplate, needs: []identityTable{identitySessions},
	}}
	if diff := cmp.Diff(want, r.sessionListSources(inst), cmp.AllowUnexported(identitySourceFile{})); diff != "" {
		t.Errorf("sessionListSources() (-want +got):\n%s", diff)
	}
}

// TestIdentityListedSessions_liveReadOnce pins that the select of the whole application's
// list of the sessions reads the Live column of the live sessions once: its State writes
// the rule that a session is live again, over the session's own columns, and does not
// read Live. Read twice, Live is worked out where the sessions are scanned, for every
// session, wherever a join stands above them; read once, for the rows of the page.
func TestIdentityListedSessions_liveReadOnce(t *testing.T) {
	t.Parallel()

	rule := "(NOT ls.Expired\n      AND ls.UpdatedAt >= TIMESTAMP_SUB(CURRENT_TIMESTAMP(), INTERVAL @sessionTimeoutMilliseconds MILLISECOND)"
	state := " THEN 'live' WHEN ls.Expired THEN 'ended' ELSE 'timedOut' END AS State,\n"
	tests := []struct {
		name      string
		tables    []identityTable
		wantState string
	}{
		{
			name:   "a schema that holds the impersonation records",
			tables: []identityTable{identitySessions, identityUsers, identityImpersonations},
			wantState: "\n  CASE WHEN " + rule + "\n      AND NOT EXISTS (\n        SELECT 1 FROM CrewSessionImpersonations i\n" +
				"        WHERE i.SessionId = ls.Id AND (i.EndedAt IS NOT NULL OR i.ExpiresAt <= CURRENT_TIMESTAMP())))" + state,
		},
		{
			name:      "a schema that holds no impersonation records",
			tables:    []identityTable{identitySessions, identityUsers},
			wantState: "\n  CASE WHEN " + rule + ")" + state,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			data := announceData(false, tt.tables...)
			data.Tables.Impersonations = "CrewSessionImpersonations"
			c := &client{}
			out, err := c.generateTemplateOutput("identityListedSessionSelect", identityListedSessionSelect, data)
			if err != nil {
				t.Fatalf("generateTemplateOutput() error = %v", err)
			}
			got := string(out)
			if !strings.Contains(got, tt.wantState) {
				t.Errorf("the select does not write State from the rule over ls, want %q in:\n%s", tt.wantState, got)
			}
			if n := strings.Count(got, "ls.Live"); n != 1 {
				t.Errorf("the select reads ls.Live %d times, want once:\n%s", n, got)
			}
		})
	}
}

// TestIdentityLiveSessions_readFromTheIndex holds the columns the list of an auth's
// sessions reads from the sessions table to the session library's index of the sessions by
// last use, whose key is the list's order: a column the index does not hold would have a
// page of the sessions read from the table, every session of it, and not from the index.
func TestIdentityLiveSessions_readFromTheIndex(t *testing.T) {
	t.Parallel()

	// The file is found from this source file, not the working directory: a generator a
	// test makes moves the test process to the module's root.
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller() failed")
	}
	file := filepath.Join(filepath.Dir(thisFile), "..", "session", "schema", "spanner", "auth", "migrations", "000001_Auth.up.sql")
	library, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("os.ReadFile(%s) error = %v", file, err)
	}
	const prefix = "CREATE INDEX SessionsByUpdatedAt ON Sessions("
	var statements []string
	for _, line := range strings.Split(string(library), "\n") {
		if strings.HasPrefix(line, prefix) {
			statements = append(statements, line)
		}
	}
	if len(statements) != 1 {
		t.Fatalf("%s has %d lines that begin %q, want 1", file, len(statements), prefix)
	}
	key, stored, ok := strings.Cut(strings.TrimPrefix(statements[0], prefix), ") STORING (")
	if !ok {
		t.Fatalf("%s: the index SessionsByUpdatedAt stores no columns: %s", file, statements[0])
	}
	if key != "UpdatedAt DESC" {
		t.Fatalf("%s: the index SessionsByUpdatedAt has the key %s, want UpdatedAt DESC alone, the list's order", file, key)
	}

	held := map[string]bool{"Id": true, "UpdatedAt": true}
	for _, column := range strings.Split(strings.TrimSuffix(stored, ");"), ", ") {
		held[column] = true
	}
	// The select writes the rule that a session is live through LiveRule: its columns are
	// read as the rule renders over s for a schema that holds the impersonation records.
	data := announceData(false, identitySessions, identityImpersonations)
	data.Tables.Impersonations = "CrewSessionImpersonations"
	read := map[string]bool{}
	for _, match := range regexp.MustCompile(`\bs\.(\w+)`).FindAllStringSubmatch(identityLiveSessions+data.LiveRule("s"), -1) {
		if column := match[1]; !held[column] && !read[column] {
			read[column] = true
			t.Errorf("the list of the sessions reads %s from the sessions table, which the index SessionsByUpdatedAt does not hold: add it to the index's STORING in session/schema/spanner/auth/migrations/000001_Auth.up.sql, in cmd/impulse/internal/authpkg/migrations.go and in lodestar/schema/migrations, and to the INCLUDE of Sessions_UpdatedAt_idx in session/schema/postgresql/auth/migrations/000001_Auth.up.sql, or a page of the sessions reads the table whole", column)
		}
	}
}

// Test_prepareIdentity_trustedDevices pins the count of the browsers remembered for each
// account on the whole application's list of the accounts: where the schema holds the
// trusted devices table, the view's last field and its query's last column, no filter
// key, counted by the session library's four conditions over the days the sign-in
// settings say, and session.DefaultRememberedBrowserDays where the schema holds no
// settings table; nothing where it holds no trusted devices table. Each case holds the
// query from the roles to its FROM, so the columns are one statement with and without
// the lock before them.
func Test_prepareIdentity_trustedDevices(t *testing.T) { //nolint:paralleltest,tparallel // t.Chdir: the working directory belongs to the whole process; ownProcess: the subtests run one after another in the test's own process
	if !ownProcess(t) {
		return
	}

	count := func(table, days string) string {
		return "  (SELECT COUNT(*) FROM " + table + " td\n" +
			"   WHERE td.UserId = u.Id AND td.RevokedAt IS NULL\n" +
			"     AND td.ExpiresAt > CURRENT_TIMESTAMP()\n" +
			"     AND td.CreatedAt > TIMESTAMP_SUB(CURRENT_TIMESTAMP(), INTERVAL " + days + " DAY)) AS TrustedDevices"
	}
	lock := "  (SELECT MAX(la.LockedUntil) FROM CrewSessionSignInAttempts la\n" +
		"   WHERE la.Name IN (u.NormalizedUsername, CONCAT('FIRST-PASSWORD:', u.Id), CONCAT('CODE-GUESS:', u.Id))\n" +
		"     AND la.LockedUntil > CURRENT_TIMESTAMP()) AS LockedUntil"
	said := "// TrustedDevices (trustedDevices) is how many browsers are remembered for the account\n" +
		"\t// and skip the second factor right now: the ones not forgotten, not past their time,\n" +
		"\t// and remembered within the days the auth's sign-in settings say, none where browsers\n" +
		"\t// are not remembered. It is what the session library counts for the person's own\n" +
		"\t// account page (sessionstorage.AuthStore.TrustedDeviceCount). It is no filter key."
	crewFile := "internal/crewresources/crew_listed_users.go"
	membersFile := "internal/membersresources/members_listed_users.go"
	type listed struct {
		file            string
		wantContains    []string
		wantNotContains []string
	}
	tests := []struct {
		name   string
		tables []string
		lists  []listed
	}{
		{
			name:   "a schema that holds the trusted devices table",
			tables: slices.Concat(crewEveryTable, membersIdentityTables, []string{"MembersSessionTrustedDevices"}),
			lists: []listed{
				// The crew auth's schema holds the sign-in settings and counts failed
				// sign-ins: the count reads the settings' days and follows the lock.
				{file: crewFile, wantContains: []string{
					"under its id (session.AccountAttemptKeys with no address). It is no filter key\n\t// either.\n\t//\n\t" + said + "\n\t//\n\t// The list filters by",
					"LockedUntil *time.Time `spanner:\"LockedUntil\"`\n\t\tTrustedDevices int64 `spanner:\"TrustedDevices\"`\n\t}",
					"  ) AS Roles,\n" + lock + ",\n" + count("CrewSessionTrustedDevices", "IFNULL((SELECT ss.RememberBrowserDays FROM CrewSessionSignInSettings ss), 30)") + "\nFROM CrewSessionUsers u\n`",
				}},
				// The members auth's schema holds neither: the days are the session
				// library's default, and the count follows the roles.
				{file: membersFile, wantContains: []string{
					"Roles []string `spanner:\"Roles\"`\n\t\tTrustedDevices int64 `spanner:\"TrustedDevices\"`\n\t}",
					"  ) AS Roles,\n" + count("MembersSessionTrustedDevices", "30") + "\nFROM MembersSessionUsers u\n`",
				}, wantNotContains: []string{"SignInSettings", "RememberBrowserDays", "LockedUntil"}},
			},
		},
		{
			name: "a schema that holds no trusted devices table",
			tables: slices.Concat(slices.DeleteFunc(slices.Clone(crewEveryTable), func(table string) bool {
				return table == "CrewSessionTrustedDevices"
			}), membersIdentityTables),
			lists: []listed{
				{file: crewFile, wantContains: []string{"  ) AS Roles,\n" + lock + "\nFROM CrewSessionUsers u\n`"}, wantNotContains: []string{"TrustedDevices", "trusted"}},
				{file: membersFile, wantContains: []string{"  ) AS Roles\nFROM MembersSessionUsers u\n`"}, wantNotContains: []string{"TrustedDevices", "trusted"}},
			},
		},
	}
	for _, tt := range tests { //nolint:paralleltest // t.Chdir: the working directory belongs to the whole process
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())

			r := identityFixtureGenerator(t, tt.tables...)
			r.extraOutlets[1].auth = &outletAuth{importPath: membersAuthPath, methods: []AuthMethod{AzureMethod("directory").SyncsRoles()}}
			if err := r.prepareIdentity(); err != nil {
				t.Fatalf("prepareIdentity() error = %v", err)
			}
			for _, list := range tt.lists {
				assertContains(t, list.file, squashSpace(readTreeFile(t, list.file)), squashEach(list.wantContains), list.wantNotContains)
			}
		})
	}
}
