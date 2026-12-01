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
	common := []string{
		"// @virtual\n// @outlet(default)\n// @order(CreatedAt desc)\n// @page(default: 25, max: 200)\n// @rowWord(token)\nCrewListedToken struct {",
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
		"// @attribute(managedByTenant)\nManagedByTenant bool `spanner:\"ManagedByTenant\" index:\"true\"`",
		"// @attribute(managingTenant)\nManagingTenant *string `spanner:\"ManagingTenant\" index:\"true\"`\n}",
		"const crewListedTokenQuery = `\nSELECT\n  *,\n  ManagingTenant IS NOT NULL AS ManagedByTenant\nFROM (\nSELECT\n",
		"  k.LastUsedAt AS LastUsedAt,\n  (SELECT MIN(mt.DomainId) FROM (",
		"FROM CrewSessionTokens k\nJOIN CrewSessionUsers u ON u.Id = k.UserId\n) p\n`",
		"// ManagedByTenant and ManagingTenant are the two facts of the person's row in\n// CrewListedUser, under the same names (managedByTenant, managingTenant): a token is\n// the account's, so who may revoke one is who may manage the account.",
	}
	tests := []struct {
		name            string
		data            *identitySourceData
		wantContains    []string
		wantNotContains []string
		wantOnce        []string
	}{
		{
			name:         "an application with a tenant record says who manages each token's account",
			data:         tokensData(sector, identityUsers, identityMemberships, identityTokens),
			wantContains: slices.Concat(common, facts),
			wantOnce:     []string{"(SELECT MIN(mt.DomainId) FROM (", "WHERE mt.ManagedHere) AS ManagingTenant"},
		},
		{
			name:            "an application with no tenant record names neither fact and reads no account",
			data:            tokensData(nil, identityUsers, identityMemberships, identityTokens),
			wantContains:    slices.Concat(common, []string{"const crewListedTokenQuery = `\nSELECT\n  k.Id AS Id,", "  k.LastUsedAt AS LastUsedAt\nFROM CrewSessionTokens k\n`"}),
			wantNotContains: []string{"ManagedByTenant", "ManagingTenant", "CrewSessionUsers", "JOIN", "CrewListedUser"},
		},
		{
			name:            "a schema with no memberships names neither fact and reads no account",
			data:            tokensData(sector, identityUsers, identityTokens),
			wantContains:    common,
			wantNotContains: []string{"ManagedByTenant", "ManagingTenant", "CrewSessionUsers", "JOIN"},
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
			// revoked, and when it was revoked only where Live reads it.
			for _, unread := range []string{"TokenHash", "FamilyId", "RevokedReason"} {
				if strings.Contains(got, unread) {
					t.Errorf("the list names %s", unread)
				}
			}
			if n := strings.Count(got, "RevokedAt"); n != 1 {
				t.Errorf("the list names RevokedAt %d times, want once (the Live line)", n)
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
