package generation

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// tokensData is the source data of the crew auth's list of its tokens over the tables
// given, in an application with the tenant record given (nil for none).
func tokensData(tenant *identityTenant, tables ...identityTable) *identitySourceData {
	data := announceData(false, tables...)
	data.tenant = tenant
	data.Tables.Tokens = "CrewSessionTokens"

	return data
}

// membershipsManagingTenants is who manages every account of the crew auth where the
// schema holds the memberships alone: the memberships read once for every account,
// grouped by the person.
func membershipsManagingTenants() string {
	return "SELECT mh.UserId AS UserId, IF(COUNT(DISTINCT mh.Held) = 1 AND COUNTIF(mh.Wider) = 0, MIN(mh.HeldNow), NULL) AS ManagingTenant\n" +
		"FROM (\n" +
		"    SELECT\n" +
		"      mm.UserId AS UserId,\n" +
		"      IF(mm.Kind = 'domain' AND mm.Axis = '', mm.DomainId, NULL) AS Held,\n" +
		"      IF(mm.Kind = 'domain' AND mm.Axis = '' AND " + countingSQL("mm") + ", mm.DomainId, NULL) AS HeldNow,\n" +
		"      (mm.Kind = 'global' OR (mm.Kind = 'every' AND mm.Axis = '')) AS Wider\n" +
		"    FROM CrewUserRoles mm\n" +
		"    WHERE " + standingSQL("mm") + "\n" +
		") mh\n" +
		"GROUP BY mh.UserId"
}

// Test_resourceGenerator_tokenListSources pins where the list of an auth's tokens is
// written: one file in the declarations package, named as the views beside the tables
// are, which a schema without the tokens table is written none of (writeIdentitySources
// writes a file only where the instance holds every table it needs).
func Test_resourceGenerator_tokenListSources(t *testing.T) {
	t.Parallel()

	r := identityFixtureGenerator(t)
	inst := &identityInstance{auth: "Crew", resources: "pkg/identity/internal/crewresources"}
	want := []identitySourceFile{{
		dir: "pkg/identity/internal/crewresources", name: "crew_listed_tokens",
		template: identityListedTokensTemplate, needs: []identityTable{identityTokens},
	}}
	if diff := cmp.Diff(want, r.tokenListSources(inst), cmp.AllowUnexported(identitySourceFile{})); diff != "" {
		t.Errorf("tokenListSources() (-want +got):\n%s", diff)
	}
}

// TestIdentityTokens_listed pins the list of an auth's tokens: a view a page lists, the
// newest first, whose fields are what a token is, the outlet it opens, its name or its
// client, when it was issued, expires and was last used, and whether it is live, read
// from the tokens table alone by the rule a request is judged by; the token's hash, its
// family and how it was revoked are not in it. Where the application has a tenant record
// and the schema holds the accounts and the memberships, each row also says who manages
// its account, read over the account as the list of the accounts reads it; elsewhere
// it names neither fact and reads no account.
func TestIdentityTokens_listed(t *testing.T) {
	t.Parallel()

	sector := &identityTenant{name: "Sector", table: "Sectors", key: "Id"}
	// The head of the struct after its outlet: where the list says who manages the
	// account, its declaration of the sort-filter query stands between @virtual and the
	// outlet (assertManagingTenantsQueryMethod).
	common := []string{
		"// @outlet(default)\n// @order(CreatedAt desc)\n// @page(default: 25, max: 200)\n// @rowWord(token)\nCrewListedToken struct {",
		"// @primarykey\nID impulse.UUID `spanner:\"Id\" index:\"true\"`",
		"UserID impulse.UUID `spanner:\"UserId\" index:\"true\"`",
		"Kind string `spanner:\"Kind\"`",
		"Outlet string `spanner:\"Outlet\"`",
		"Name *string `spanner:\"Name\"`",
		"ClientID *string `spanner:\"ClientId\"`",
		"Live bool `spanner:\"Live\" index:\"true\"`",
		"CreatedAt time.Time `spanner:\"CreatedAt\" index:\"true\"`",
		"ExpiresAt time.Time `spanner:\"ExpiresAt\"`",
		"LastUsedAt *time.Time `spanner:\"LastUsedAt\"`",
		"  k.Id AS Id,\n  k.UserId AS UserId,\n  k.Kind AS Kind,\n  k.Outlet AS Outlet,\n  k.Name AS Name,\n  k.ClientId AS ClientId,\n",
		"\n  (k.RevokedAt IS NULL AND k.ExpiresAt > CURRENT_TIMESTAMP()) AS Live,\n",
		"  k.CreatedAt AS CreatedAt,\n  k.ExpiresAt AS ExpiresAt,\n  k.LastUsedAt AS LastUsedAt",
		"FROM CrewSessionTokens k\n",
		"func (CrewListedToken) Subquery() (query string, params map[string]any) {\n\treturn crewListedTokenQuery, nil\n}",
	}
	facts := []string{
		"// @attribute(managedByTenant)\n// @usesSortFilterQuery(ManagingTenantsQuery)\nManagedByTenant bool `spanner:\"ManagedByTenant\" index:\"true\"`",
		"// @attribute(managingTenant)\n// @usesSortFilterQuery(ManagingTenantsQuery)\nManagingTenant *string `spanner:\"ManagingTenant\" index:\"true\"`\n}",
		"const crewListedTokenQuery = `\nSELECT\n  *,\n  ManagingTenant IS NOT NULL AS ManagedByTenant\nFROM (\nSELECT\n",
		"  k.LastUsedAt AS LastUsedAt,\n  (SELECT IF(COUNT(DISTINCT mh.Held) = 1 AND COUNTIF(mh.Wider) = 0, MIN(mh.HeldNow), NULL)\n",
		"FROM CrewSessionTokens k\nJOIN CrewSessionUsers u ON u.Id = k.UserId\n) p\n`",
		"// ManagedByTenant and ManagingTenant are the two facts of the person's row in\n// CrewListedUser, under the same names (managedByTenant, managingTenant): a token is\n// the account's, so who may revoke one is who may manage the account.",
		"// crewListedTokenManagingTenantsQuery is the list's sort-filter query\n// (ManagingTenantsQuery): who manages every account, under the account's key as the list\n// names it (UserId), worked out from the reads of crewListedTokenQuery's column without\n// the user, each table once, grouped by the user. The two answer the same, and a served\n// test holds them to each other.",
	}
	// Who manages every account, the list's sort-filter query.
	ofAll := membershipsManagingTenants()
	tests := []struct {
		name            string
		data            *identitySourceData
		wantContains    []string
		wantNotContains []string
		wantOnce        []string
		// sortFilterQuery says the list gives a sort-filter query beside its own.
		sortFilterQuery bool
	}{
		{
			// The sort-filter query is a method of the list's own: the list imports no
			// resource package.
			name:            "an application with a tenant record says who manages each token's account",
			data:            tokensData(sector, identityUsers, identityMemberships, identityTokens),
			wantContains:    slices.Concat(common, facts),
			wantNotContains: []string{"impulse/resource"},
			wantOnce:        []string{"  (SELECT IF(COUNT(DISTINCT mh.Held) = 1 AND COUNTIF(mh.Wider) = 0, MIN(mh.HeldNow), NULL)\n", ") mh) AS ManagingTenant"},
			sortFilterQuery: true,
		},
		{
			name:            "an application with no tenant record names neither fact and reads no account",
			data:            tokensData(nil, identityUsers, identityMemberships, identityTokens),
			wantContains:    slices.Concat(common, []string{"// @virtual\n// @outlet(default)\n", "const crewListedTokenQuery = `\nSELECT\n  k.Id AS Id,", "  k.LastUsedAt AS LastUsedAt\nFROM CrewSessionTokens k\n`"}),
			wantNotContains: []string{"ManagedByTenant", "ManagingTenant", "CrewSessionUsers", "JOIN", "CrewListedUser", "SortFilter", "impulse/resource"},
		},
		{
			name:            "a schema with no memberships names neither fact and reads no account",
			data:            tokensData(sector, identityUsers, identityTokens),
			wantContains:    append(slices.Clone(common), "// @virtual\n// @outlet(default)\n"),
			wantNotContains: []string{"ManagedByTenant", "ManagingTenant", "CrewSessionUsers", "JOIN", "SortFilter", "impulse/resource"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := &client{}
			out, err := c.generateTemplateOutput("identityListedTokensTemplate", identityListedTokensTemplate, tt.data)
			if err != nil {
				t.Fatalf("generateTemplateOutput() error = %v", err)
			}
			got := string(out)
			for _, want := range tt.wantContains {
				if !strings.Contains(got, want) && !strings.Contains(squashSpace(got), squashSpace(want)) {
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
			// The token itself is not read: neither its hash, its family nor how it was
			// revoked, and when it was revoked only where Live reads it, once: the
			// sort-filter query reads no token.
			for _, unread := range []string{"TokenHash", "FamilyId", "RevokedReason"} {
				if strings.Contains(got, unread) {
					t.Errorf("the list names %s", unread)
				}
			}
			if tt.sortFilterQuery {
				assertManagingTenantsQuery(t, "crew_listed_tokens.go", got, "crewListedToken", "UserId", ofAll)
				assertManagingTenantsQueryMethod(t, "crew_listed_tokens.go", got, "CrewListedToken", "crewListedToken", "UserID")
			}
			if n := strings.Count(got, "RevokedAt"); n != 1 {
				t.Errorf("the list names RevokedAt %d times, want once (the Live line of its query)", n)
			}
		})
	}
}

// TestIdentityTokens_revokeNamesTheListedRow pins that the method that revokes one token
// names it by a row of the list of the tokens, the list a page shows, so a row of that
// list offers it.
func TestIdentityTokens_revokeNamesTheListedRow(t *testing.T) {
	t.Parallel()

	c := &client{}
	out, err := c.generateTemplateOutput("identityRevokeTokenTemplate", identityRevokeTokenTemplate, tokensData(nil, identityTokens))
	if err != nil {
		t.Fatalf("generateTemplateOutput() error = %v", err)
	}
	assertContains(t, "the method", squashSpace(string(out)), squashEach([]string{
		"type RevokeCrewSessionToken struct {\n\t// @target(CrewListedToken)\n\tTokenID impulse.UUID\n}",
		"It names the token by its row of\n// CrewListedToken, the list a page shows, so a row of that list offers it.",
	}), nil)
}

// Test_identityInstances_issuesTokens pins which auth issues tokens: the one whose
// import path a machine outlet's Tokens names, and no other. A machine outlet that
// names no declared auth marks none here; the router's configuration refuses it.
func Test_identityInstances_issuesTokens(t *testing.T) {
	t.Parallel()

	both := slices.Concat(crewIdentityTables, membersIdentityTables)
	tests := []struct {
		name      string
		tokenAuth string
		want      map[string]bool
	}{
		{name: "a machine outlet that takes the crew's tokens", tokenAuth: crewAuthPath, want: map[string]bool{"Crew": true, "Members": false}},
		{name: "a machine outlet that takes the members' tokens", tokenAuth: membersAuthPath, want: map[string]bool{"Crew": false, "Members": true}},
		{name: "a machine outlet that takes no auth's tokens", want: map[string]bool{"Crew": false, "Members": false}},
		{name: "a machine outlet that names no declared auth", tokenAuth: "example.com/acme/beacon/pkg/auth/other", want: map[string]bool{"Crew": false, "Members": false}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := identityFixtureGenerator(t, both...)
			r.extraOutlets[0].tokenAuth = tt.tokenAuth
			instances, err := r.identityInstances()
			if err != nil {
				t.Fatalf("identityInstances() error = %v", err)
			}
			got := make(map[string]bool, len(instances))
			for _, inst := range instances {
				got[inst.auth] = inst.issuesTokens
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("issuesTokens by auth (-want +got):\n%s", diff)
			}
		})
	}
}

// TestIdentityTokens_tenant pins a tenant's list of its people's tokens: a view of one
// tenant a page lists, the newest first, with the columns of the whole application's
// list, each token joined to the people of every tenant as the tenant's list of people
// selects them, and the four facts of the person's row that a grant's condition reads.
func TestIdentityTokens_tenant(t *testing.T) {
	t.Parallel()

	data := tokensData(&identityTenant{name: "Sector", table: "Sectors", key: "Id"}, identityUsers, identityMemberships, identityTokens)
	data.Package = "crewresources"
	data.Policy.DomainUsers = "CrewDomainUsers"
	c := &client{}
	out, err := c.generateTemplateOutput("identityTenantTokensTemplate", identityTenantTokensTemplate, data)
	if err != nil {
		t.Fatalf("generateTemplateOutput() error = %v", err)
	}
	got := string(out)
	for _, want := range []string{
		"// @virtual\n// @permissionScope(domain)\n// @outlet(default)\n// @order(CreatedAt desc)\n// @page(default: 25, max: 200)\n// @rowWord(token)\nCrewSectorToken struct {",
		"// @primarykey\nID impulse.UUID `spanner:\"Id\" index:\"true\"`",
		"// @domain\nDomainID string `spanner:\"DomainId\" index:\"true\"`",
		"UserID impulse.UUID `spanner:\"UserId\" index:\"true\"`",
		"Kind string `spanner:\"Kind\"`",
		"Outlet string `spanner:\"Outlet\"`",
		"Name *string `spanner:\"Name\"`",
		"ClientID *string `spanner:\"ClientId\"`",
		"Live bool `spanner:\"Live\" index:\"true\"`",
		"CreatedAt time.Time `spanner:\"CreatedAt\" index:\"true\"`",
		"ExpiresAt time.Time `spanner:\"ExpiresAt\"`",
		"LastUsedAt *time.Time `spanner:\"LastUsedAt\"`",
		"// @attribute(heldElsewhere)\n// @usesSortFilterQuery\nHeldElsewhere bool `spanner:\"HeldElsewhere\" index:\"true\"`",
		"// @attribute(heldGlobally)\n// @usesSortFilterQuery\nHeldGlobally bool `spanner:\"HeldGlobally\" index:\"true\"`",
		"// @attribute(managedHere)\n// @usesSortFilterQuery\nManagedHere bool `spanner:\"ManagedHere\" index:\"true\"`",
		"// @attribute(managedByAnotherDirectory)\n// @usesSortFilterQuery\nManagedByAnotherDirectory bool `spanner:\"ManagedByAnotherDirectory\" index:\"true\"`\n}",
		"SELECT\n  k.Id AS Id,\n  t.DomainId AS DomainId,\n  u.Id AS UserId,\n  k.Kind AS Kind,\n  k.Outlet AS Outlet,\n  k.Name AS Name,\n  k.ClientId AS ClientId,\n",
		"\n  (k.RevokedAt IS NULL AND k.ExpiresAt > CURRENT_TIMESTAMP()) AS Live,\n",
		"  k.CreatedAt AS CreatedAt,\n  k.ExpiresAt AS ExpiresAt,\n  k.LastUsedAt AS LastUsedAt,\n",
		"\nJOIN CrewSessionTokens k ON k.UserId = u.Id\n) p\n`",
		"func (CrewSectorToken) Subquery() (query string, params map[string]any) {\n\treturn crewSectorTokenQuery, nil\n}",
		"func (CrewSectorToken) SortFilterSubquery() (query string, params map[string]any) {\n\treturn crewSectorTokenSortFilterQuery, nil\n}",
		"var _ resource.SortFilterSubqueryer = CrewSectorToken{}",
		"\"github.com/impulseframework/impulse/resource\"",
		"// CrewSectorToken is one bearer token of a person of one\n// Sector: a row for each token of a person of CrewSectorUser, with the columns of\n// CrewListedToken.",
	} {
		if !strings.Contains(got, want) && !strings.Contains(squashSpace(got), squashSpace(want)) {
			t.Errorf("the list does not hold %q", want)
		}
	}
	// Neither revocation is a method a caller must enter a tenant for, and the token
	// itself is not read.
	for _, unwanted := range []string{"TenantsToEnter", "TokenHash", "FamilyId", "RevokedReason"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("the list names %s", unwanted)
		}
	}
	// The four facts are worked out once for each person in the list's sort-filter query,
	// its own query with the facts' columns and the people's FROM changed and nothing
	// else, which reads the tables the own query reads.
	assertTenantSortFilterQuery(t, "crew_sector_tokens.go", got, "crewSectorToken", "  k.LastUsedAt AS LastUsedAt,", data,
		tableNames("CrewSessionTokens", "CrewSessionUsers", "CrewUserRoles", "CrewDomainUsers", "Sectors"))
}

// revokeTokenWholeApplication is the method that revokes one token as the whole
// application's rendering writes it for the crew auth.
const revokeTokenWholeApplication = `// Code generated by resourcegeneration. DO NOT EDIT.
// Source: Auth

package crewidentity

import (
	"context"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/resource"
)

// RevokeCrewSessionToken revokes one bearer token the Crew auth issued: the next
// request that carries it is refused. A token of a device authorization takes every
// token of the authorization with it. A token that is revoked or expired already is
// answered as one that does not exist. It names the token by its row of
// CrewListedToken, the list a page shows, so a row of that list offers it.
//
// @rpc
// @outlet(default)
// @answers(204)
type RevokeCrewSessionToken struct {
	// @target(CrewListedToken)
	TokenID impulse.UUID
}

// Execute buffers the revocation into the caller's transaction.
func (m *RevokeCrewSessionToken) Execute(ctx context.Context, txn resource.ReadWriteTransaction, client *Client) error {
	if err := client.manager.RevokeToken(ctx, txn, m.TokenID); err != nil {
		return errors.Wrap(err, "identity.Manager.RevokeToken()")
	}

	return nil
}
`

// TestIdentityTokens_revokeBothSides pins the method that revokes one token as each side
// writes it: the whole application's names a row of its list of the tokens, and a
// tenant's is the tenant's method of the same act, served under the tenant's address,
// naming a row of the tenant's own list and refusing a request made under no tenant.
func TestIdentityTokens_revokeBothSides(t *testing.T) {
	t.Parallel()

	sector := &identityTenant{name: "Sector", table: "Sectors", key: "Id"}
	tenant := tokensData(sector, identityUsers, identityMemberships, identityTokens)
	tenant.ForTenant = true
	tests := []struct {
		name         string
		data         *identitySourceData
		want         string
		wantContains []string
	}{
		{
			name: "the whole application's",
			data: tokensData(sector, identityUsers, identityMemberships, identityTokens),
			want: revokeTokenWholeApplication,
		},
		{
			name: "a tenant's",
			data: tenant,
			wantContains: []string{
				"// @rpc\n// @permissionScope(domain)\n// @outlet(default)\n// @answers(204)\ntype RevokeCrewSectorSessionToken struct {\n\t// @target(CrewSectorToken)\n\tTokenID impulse.UUID\n}",
				"func (m *RevokeCrewSectorSessionToken) Execute(ctx context.Context, txn resource.ReadWriteTransaction, client *Client) error {\n\t// A tenant's method acts for a request made under the tenant's address.\n\tif _, err := client.manager.Tenant(ctx); err != nil {",
				"// It is a tenant's method: served under the address of one Sector, it names a\n// row of CrewSectorToken, the tenant's own list of its people's tokens.",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := &client{}
			out, err := c.generateTemplateOutput("identityRevokeTokenTemplate", identityRevokeTokenTemplate, tt.data)
			if err != nil {
				t.Fatalf("generateTemplateOutput() error = %v", err)
			}
			if tt.want != "" {
				if diff := cmp.Diff(tt.want, string(out)); diff != "" {
					t.Errorf("the method (-want +got):\n%s", diff)
				}
			}
			for _, want := range tt.wantContains {
				if !strings.Contains(squashSpace(string(out)), squashSpace(want)) {
					t.Errorf("the method does not hold %q:\n%s", want, out)
				}
			}
		})
	}
}

// TestIdentityTokens_revokeUserTokens pins the method that revokes every token a person
// holds, as each side writes it: the whole application's names a row of its list of the
// accounts, and a tenant's is the tenant's method of the same act, served under the
// tenant's address, naming a row of the tenant's people and refusing a request made
// Test_identityInstances_issuesTokensFor pins the machine outlets an auth's opening
// registers where the program names another program's (IssuesTokensFor): the program's
// own first, in the order declared, and the named ones after, in the order named, each
// for the auth named alone; what the declaration does not change (issuesTokens, which
// the pages and the description read); and its two refusals over the program's auths
// and outlets.
func Test_identityInstances_issuesTokensFor(t *testing.T) {
	t.Parallel()

	both := slices.Concat(crewIdentityTables, membersIdentityTables)
	tests := []struct {
		name        string
		tokenAuth   string
		issued      []issuedOutlets
		wantOutlets map[string][]string
		wantIssues  map[string]bool
		wantErr     string
	}{
		{
			name:        "the program's own outlet first, then the named ones, each reaching only the auth it names",
			tokenAuth:   crewAuthPath,
			issued:      []issuedOutlets{{importPath: crewAuthPath, outlets: []string{"devices", "kiosk"}}, {importPath: membersAuthPath, outlets: []string{"devices"}}},
			wantOutlets: map[string][]string{"Crew": {"droids", "devices", "kiosk"}, "Members": {"devices"}},
			wantIssues:  map[string]bool{"Crew": true, "Members": false},
		},
		{
			name:        "a named outlet issues no tokens on the program's own pages",
			issued:      []issuedOutlets{{importPath: crewAuthPath, outlets: []string{"devices"}}},
			wantOutlets: map[string][]string{"Crew": {"devices"}, "Members": nil},
			wantIssues:  map[string]bool{"Crew": false, "Members": false},
		},
		{
			name:        "the name of an outlet that takes another auth's tokens, or of a session outlet, is another auth's outlet or no machine outlet",
			tokenAuth:   membersAuthPath,
			issued:      []issuedOutlets{{importPath: crewAuthPath, outlets: []string{"droids", "portal"}}},
			wantOutlets: map[string][]string{"Crew": {"droids", "portal"}, "Members": {"droids"}},
			wantIssues:  map[string]bool{"Crew": false, "Members": true},
		},
		{
			name:    "an auth the program does not declare",
			issued:  []issuedOutlets{{importPath: "example.com/acme/beacon/pkg/auth/other", outlets: []string{"devices"}}},
			wantErr: `IssuesTokensFor("example.com/acme/beacon/pkg/auth/other") names no auth the program declares: the declaration belongs in the program that generates the auth's management, beside the Auth("example.com/acme/beacon/pkg/auth/other") of one of its session outlets`,
		},
		{
			name:      "the name of the program's own machine outlet of the auth",
			tokenAuth: crewAuthPath,
			issued:    []issuedOutlets{{importPath: crewAuthPath, outlets: []string{"droids"}}},
			wantErr:   `IssuesTokensFor("` + crewAuthPath + `") names the outlet "droids", which this program declares itself with Tokens of the auth: the opening registers it already, and an Auth registers one machine outlet under a name; remove it here, or give the other program's outlet another name`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := identityFixtureGenerator(t, both...)
			r.extraOutlets[0].tokenAuth = tt.tokenAuth
			r.issuedOutlets = tt.issued
			instances, err := r.identityInstances()
			if tt.wantErr != "" {
				if err == nil || !strings.HasSuffix(err.Error(), tt.wantErr) {
					t.Fatalf("identityInstances() error = %v, want %q", err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("identityInstances() error = %v", err)
			}
			outlets := make(map[string][]string, len(instances))
			issues := make(map[string]bool, len(instances))
			for _, inst := range instances {
				outlets[inst.auth] = inst.machineOutlets
				issues[inst.auth] = inst.issuesTokens
			}
			if diff := cmp.Diff(tt.wantOutlets, outlets); diff != "" {
				t.Errorf("machineOutlets by auth (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantIssues, issues); diff != "" {
				t.Errorf("issuesTokens by auth (-want +got):\n%s", diff)
			}
		})
	}
}

// under no tenant.
func TestIdentityTokens_revokeUserTokens(t *testing.T) {
	t.Parallel()

	sector := &identityTenant{name: "Sector", table: "Sectors", key: "Id"}
	tenant := tokensData(sector, identityUsers, identityMemberships, identityTokens)
	tenant.ForTenant = true
	tests := []struct {
		name            string
		data            *identitySourceData
		wantContains    []string
		wantNotContains []string
	}{
		{
			name: "the whole application's",
			data: tokensData(sector, identityUsers, identityMemberships, identityTokens),
			wantContains: []string{
				"// RevokeCrewUserTokens revokes every bearer token a person of the Crew auth holds:\n// the next request that carries one is refused. The person may be issued new ones.\n//\n// @rpc\n// @outlet(default)\n// @answers(204)\ntype RevokeCrewUserTokens struct {\n\t// @target(CrewListedUser)\n\tUserID impulse.UUID\n}",
				"func (m *RevokeCrewUserTokens) Execute(ctx context.Context, txn resource.ReadWriteTransaction, client *Client) error {\n\tif err := client.manager.RevokeUserTokens(ctx, txn, m.UserID); err != nil {\n\t\treturn errors.Wrap(err, \"identity.Manager.RevokeUserTokens()\")\n\t}",
			},
			wantNotContains: []string{"@permissionScope", "client.manager.Tenant(ctx)", "It is a tenant's method"},
		},
		{
			name: "a tenant's",
			data: tenant,
			wantContains: []string{
				"// @rpc\n// @permissionScope(domain)\n// @outlet(default)\n// @answers(204)\ntype RevokeCrewSectorUserTokens struct {\n\t// @target(CrewSectorUser)\n\tUserID impulse.UUID\n}",
				"func (m *RevokeCrewSectorUserTokens) Execute(ctx context.Context, txn resource.ReadWriteTransaction, client *Client) error {\n\t// A tenant's method acts for a request made under the tenant's address.\n\tif _, err := client.manager.Tenant(ctx); err != nil {",
				"// It is a tenant's method: served under the address of one Sector, it names a\n// row of CrewSectorUser, the tenant's own list of the auth's people.",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := &client{}
			out, err := c.generateTemplateOutput("identityRevokeUserTokensTemplate", identityRevokeUserTokensTemplate, tt.data)
			if err != nil {
				t.Fatalf("generateTemplateOutput() error = %v", err)
			}
			assertContains(t, "the method", squashSpace(string(out)), squashEach(tt.wantContains), squashEach(tt.wantNotContains))
		})
	}
}

// TestIdentityTokens_storeUserTokens pins the store's read of a person's tokens that are
// not revoked: one query over the tokens table by the person, keeping the rows with no
// revocation, where the schema holds the table, and an answer of none where it does not.
func TestIdentityTokens_storeUserTokens(t *testing.T) {
	t.Parallel()

	read := "func (store) UserTokens(ctx context.Context, txn resource.ReadWriteTransaction, userID impulse.UUID) ([]impulse.UUID, error) {"
	statement := "Where(crewresources.NewCrewSessionTokenQueryClause().UserID().Equal(userID))\n\tvar ids []impulse.UUID\n\tfor row, err := range query.List(ctx, txn) {\n\t\tif err != nil {\n\t\t\treturn nil, errors.Wrap(err, \"crewresources.CrewSessionTokenQuery.List()\")\n\t\t}\n\t\tif row.Data.RevokedAt == nil {\n\t\t\tids = append(ids, row.Data.ID)"
	none := "func (store) UserTokens(context.Context, resource.ReadWriteTransaction, impulse.UUID) ([]impulse.UUID, error) {\n\treturn nil, nil\n}"
	tests := []struct {
		name            string
		data            *identitySourceData
		wantContains    []string
		wantNotContains []string
	}{
		{name: "a schema that holds the tokens table", data: tokensData(nil, identityUsers, identitySessions, identityTokens), wantContains: []string{read, statement}, wantNotContains: []string{none}},
		{name: "a schema that holds no tokens table", data: tokensData(nil, identityUsers, identitySessions), wantContains: []string{none}, wantNotContains: []string{read, statement}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := &client{}
			out, err := c.generateTemplateOutput("identityStoreTemplate", identityStoreTemplate, tt.data)
			if err != nil {
				t.Fatalf("generateTemplateOutput() error = %v", err)
			}
			assertContains(t, "the store", squashSpace(string(out)), squashEach(tt.wantContains), squashEach(tt.wantNotContains))
		})
	}
}
