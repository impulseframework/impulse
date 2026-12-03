package resource

import (
	"cmp"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"cloud.google.com/go/spanner"
	gocmp "github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse/accesstypes"
)

// sealedCrateRowsQuery is the sealed crates' view's own query: each crate's seals
// counted, as a number and as a FLOAT32 load, and its top mark, a row at a time, and the
// label's token column, which the search box reads and no field of the view names.
const sealedCrateRowsQuery = "SELECT c.Id, c.Yard, c.Label, c.Label_Search, c.Weight, " +
	"(SELECT COUNT(*) FROM Seals s WHERE s.CrateId = c.Id) AS Seals, " +
	"CAST((SELECT COUNT(*) FROM Seals s WHERE s.CrateId = c.Id) AS FLOAT32) AS Load, " +
	"(SELECT MAX(s.Mark) FROM Seals s WHERE s.CrateId = c.Id) AS TopMark " +
	"FROM Crates c"

// sealsQuery is the view's sort-filter query of the seals, joined on the key: every
// sealed crate's seals counted at once, as a number and as a FLOAT32 load.
const sealsQuery = "SELECT s.CrateId AS Id, COUNT(*) AS Seals, CAST(COUNT(*) AS FLOAT32) AS Load FROM Seals s GROUP BY s.CrateId"

// topMarkQuery is the view's sort-filter query of the top mark, joined on the tenant's
// column and the key: every sealed crate's top mark at once.
const topMarkQuery = "SELECT c.Yard AS Yard, s.CrateId AS Id, MAX(s.Mark) AS TopMark FROM Seals s JOIN Crates c ON c.Id = s.CrateId GROUP BY c.Yard, s.CrateId"

// sealedCrate is a view over the fixture's crates with three costly columns, given by two
// sort-filter queries the library joins: the seals' query works out the seals and their
// FLOAT32 load, the top mark's the top mark.
type sealedCrate struct {
	ID      string  `spanner:"Id"`
	Yard    string  `spanner:"Yard"`
	Label   string  `spanner:"Label"`
	Weight  int64   `spanner:"Weight"`
	Seals   int64   `spanner:"Seals"`
	Load    float32 `spanner:"Load"`
	TopMark *string `spanner:"TopMark"`
}

// Resource names the resource in grants and routes.
func (sealedCrate) Resource() accesstypes.Resource {
	return "SealedCrates"
}

// DefaultConfig is the resource's configuration.
func (sealedCrate) DefaultConfig() Config {
	return Config{}
}

// Subquery is the view's own query.
func (sealedCrate) Subquery() (query string, params map[string]any) {
	return sealedCrateRowsQuery, nil
}

// SortFilterQueries names the view's sort-filter queries.
func (sealedCrate) SortFilterQueries() []SortFilterQuery {
	return []SortFilterQuery{
		{
			Name: "SealsQuery",
			Query: func() (string, map[string]any) {
				return sealsQuery, nil
			},
			On:     []accesstypes.Field{"ID"},
			Fields: []accesstypes.Field{"Seals", "Load"},
		},
		{
			Name: "TopMarkQuery",
			Query: func() (string, map[string]any) {
				return topMarkQuery, nil
			},
			On:     []accesstypes.Field{"Yard", "ID"},
			Fields: []accesstypes.Field{"TopMark"},
		},
	}
}

// sealedCrateRequest is the sealed crates' list request type, the label searched by the
// box.
type sealedCrateRequest struct {
	ID      string  `json:"id"      index:"true" perm:"-"`
	Yard    string  `json:"-"`
	Label   string  `json:"label"   index:"true" search:"token=Label_Search;index=CratesSearch;role=text;contains"`
	Weight  int64   `json:"weight"  index:"true"`
	Seals   int64   `json:"seals"   index:"true"`
	Load    float32 `json:"load"    index:"true"`
	TopMark *string `json:"topMark" index:"true"`
}

// sealedCrateDecoder is the sealed crates' list decoder, bound to their yard by its
// column and listed across yards, in pages of ten.
func sealedCrateDecoder(t *testing.T) *QueryDecoder[sealedCrate, sealedCrateRequest] {
	t.Helper()

	collection, err := NewGeneratedCollection(CollectionData{Resources: []CollectionResource{{
		Name:               "SealedCrates",
		Scope:              accesstypes.DomainPermissionScope,
		Permissions:        []accesstypes.Permission{accesstypes.List},
		ListsAcrossTenants: true,
		Domain:             &DomainBindingData{Column: "Yard"},
	}}})
	if err != nil {
		t.Fatalf("NewGeneratedCollection() error = %v", err)
	}
	resSet, err := NewSet[sealedCrate, sealedCrateRequest](accesstypes.List)
	if err != nil {
		t.Fatalf("NewSet() error = %v", err)
	}
	decoder, err := NewQueryDecoder[sealedCrate, sealedCrateRequest](resSet)
	if err != nil {
		t.Fatalf("NewQueryDecoder() error = %v", err)
	}
	decoder.collection = collection

	return decoder.WithPaging(Paging{DefaultLimit: 10})
}

// sealedCrateExtraSeals are the seals this test adds to its own database beside the
// fixture's, so that the crates of a yard hold different numbers of seals.
var sealedCrateExtraSeals = []acrossSeal{
	{ID: "x1", CrateID: "n2", Mark: "zinc"},
	{ID: "x2", CrateID: "n2", Mark: "lead"},
	{ID: "x3", CrateID: "s1", Mark: "wax"},
	{ID: "x4", CrateID: "s1", Mark: "iron"},
	{ID: "x5", CrateID: "s1", Mark: "clay"},
	{ID: "x6", CrateID: "s2", Mark: "tape"},
	{ID: "x7", CrateID: "s2", Mark: "iron"},
	{ID: "x8", CrateID: "s2", Mark: "glue"},
}

// sealedCrateCells is what a page shows of a sealed crate's costly columns.
type sealedCrateCells struct {
	ID      string
	Seals   int64
	Load    float32 // the seals as a FLOAT32 column, 0 where the crate has none
	TopMark string  // "" where the crate has no mark
}

// sealedCrateFacts works the sealed crates out in Go from the rows: each crate of the
// yards given, with its seals counted and its top mark, in the fixture's order.
func sealedCrateFacts(yards ...string) []sealedCrateCells {
	var facts []sealedCrateCells
	for _, crate := range acrossCrateRows {
		if !slices.Contains(yards, crate.Yard) {
			continue
		}
		cells := sealedCrateCells{ID: crate.ID}
		for _, seal := range slices.Concat(acrossSealRows, sealedCrateExtraSeals) {
			if seal.CrateID != crate.ID {
				continue
			}
			cells.Seals++
			cells.TopMark = max(cells.TopMark, seal.Mark)
		}
		cells.Load = float32(cells.Seals)
		facts = append(facts, cells)
	}

	return facts
}

// bySealsDown orders sealed crates by their seals, most first, then by their ids.
func bySealsDown(a, b sealedCrateCells) int {
	return cmp.Or(cmp.Compare(b.Seals, a.Seals), cmp.Compare(a.ID, b.ID))
}

// TestSortFilterQueries_onSpanner runs lists of a view that gives two sort-filter
// queries the library joins on the Spanner emulator, in one tenant and across two: each
// page's ids in order, its count and the costly columns' cells, held to what the rows
// say, and from the statement's text the queries it joins, so that no case passes by
// reading the view's own query. A list searched through the box and ordered by a joined
// column reads the label's token column from the view's own query. A FLOAT32 column the
// seals' query works out reads its seals as a float32, and 0 for a crate with none.
func TestSortFilterQueries_onSpanner(t *testing.T) {
	t.Parallel()

	client := acrossSpannerClient(t, "sort-filter-queries")
	mutations := make([]*spanner.Mutation, 0, len(sealedCrateExtraSeals))
	for _, row := range sealedCrateExtraSeals {
		mutations = append(mutations, spanner.InsertMap("Seals", map[string]any{"Id": row.ID, "CrateId": row.CrateID, "Mark": row.Mark}))
	}
	if _, err := client.spanner.Apply(context.Background(), mutations); err != nil {
		t.Fatalf("spanner.Client.Apply() error = %v", err)
	}
	perms := func() *acrossPermissions {
		return &acrossPermissions{
			reach:  []accesstypes.Domain{"north", "south"},
			grants: map[accesstypes.Domain]accesstypes.Decisions{"north": everyGrant(), "south": everyGrant()},
		}
	}
	marked := func(facts []sealedCrateCells) []sealedCrateCells {
		return slices.DeleteFunc(facts, func(c sealedCrateCells) bool { return c.TopMark == "" })
	}
	markedWax := func(facts []sealedCrateCells) []sealedCrateCells {
		return slices.DeleteFunc(facts, func(c sealedCrateCells) bool { return c.TopMark != "wax" })
	}
	unmarked := func(facts []sealedCrateCells) []sealedCrateCells {
		return slices.DeleteFunc(facts, func(c sealedCrateCells) bool { return c.TopMark != "" })
	}
	sortedDown := func(facts []sealedCrateCells) []sealedCrateCells {
		slices.SortFunc(facts, bySealsDown)

		return facts
	}
	labels := make(map[string]string)
	for _, crate := range acrossCrateRows {
		labels[crate.ID] = crate.Label
	}
	// labeled keeps the crates whose label holds the text the box searches for.
	const searched = "a"
	labeled := func(facts []sealedCrateCells) []sealedCrateCells {
		return slices.DeleteFunc(facts, func(c sealedCrateCells) bool { return !strings.Contains(labels[c.ID], searched) })
	}
	byLabel := func(facts []sealedCrateCells) []sealedCrateCells {
		slices.SortFunc(facts, func(a, b sealedCrateCells) int { return cmp.Compare(labels[a.ID], labels[b.ID]) })

		return facts
	}
	box := "filter=" + url.QueryEscape(`*:search:"`+searched+`"`)

	// seen holds the cells each joined page gave, by crate, for the plain page.
	seen := make(map[string]sealedCrateCells)
	tests := []struct {
		name   string
		yard   accesstypes.Domain // "" for the list across north and south
		target string
		want   []sealedCrateCells
		// wantJoins names the queries the statement joins; tenantTest is the test the
		// top mark's query is held to its tenants by, where it is joined.
		wantJoins  []string
		tenantTest string
	}{
		{
			name:      "one tenant, ordered by the seals, most first",
			yard:      "north",
			target:    "/?columns=id,seals,topMark,load&sort=seals:desc",
			want:      sortedDown(sealedCrateFacts("north")),
			wantJoins: []string{"SealsQuery"},
		},
		{
			name:       "one tenant, filtered to one top mark",
			yard:       "south",
			target:     "/?columns=id,seals,topMark,load&filter=topMark:eq:wax&sort=id",
			want:       markedWax(sealedCrateFacts("south")),
			wantJoins:  []string{"TopMarkQuery"},
			tenantTest: "`sq`.`Yard` = @domain",
		},
		{
			name:       "one tenant, filtered to the crates with no mark",
			yard:       "south",
			target:     "/?columns=id,seals,topMark,load&filter=topMark:isnull&sort=id",
			want:       unmarked(sealedCrateFacts("south")),
			wantJoins:  []string{"TopMarkQuery"},
			tenantTest: "`sq`.`Yard` = @domain",
		},
		{
			name:       "one tenant, ordered by the seals and filtered by the top mark",
			yard:       "south",
			target:     "/?columns=id,seals,topMark,load&filter=topMark:isnotnull&sort=seals:desc",
			want:       sortedDown(marked(sealedCrateFacts("south"))),
			wantJoins:  []string{"SealsQuery", "TopMarkQuery"},
			tenantTest: "`sq`.`Yard` = @domain",
		},
		{
			name:       "across two tenants, ordered by the seals and filtered by the top mark",
			target:     "/?columns=id,seals,topMark,load&filter=topMark:isnotnull&sort=seals:desc",
			want:       sortedDown(marked(sealedCrateFacts("north", "south"))),
			wantJoins:  []string{"SealsQuery", "TopMarkQuery"},
			tenantTest: "`sq`.`Yard` IN UNNEST(@domains)",
		},
		{
			name:   "one tenant, searched and ordered by the label, which joins nothing",
			yard:   "north",
			target: "/?columns=id,seals,topMark,load&" + box + "&sort=label",
			want:   byLabel(labeled(sealedCrateFacts("north"))),
		},
		{
			name:      "one tenant, searched and ordered by the seals, most first",
			yard:      "north",
			target:    "/?columns=id,seals,topMark,load&" + box + "&sort=seals:desc",
			want:      sortedDown(labeled(sealedCrateFacts("north"))),
			wantJoins: []string{"SealsQuery"},
		},
		{
			name:      "across two tenants, searched and ordered by the seals, most first",
			target:    "/?columns=id,seals,topMark,load&" + box + "&sort=seals:desc",
			want:      sortedDown(labeled(sealedCrateFacts("north", "south"))),
			wantJoins: []string{"SealsQuery"},
		},
	}
	for _, tt := range tests {
		ids, cells, total := sealedCratesOnSpanner(t, client, tt.yard, tt.target, perms())
		wantIDs := make([]string, 0, len(tt.want))
		for _, c := range tt.want {
			wantIDs = append(wantIDs, c.ID)
		}
		if diff := gocmp.Diff(wantIDs, ids); diff != "" {
			t.Errorf("%s: the ids mismatch (-want +got):\n%s", tt.name, diff)
		}
		if diff := gocmp.Diff(tt.want, cells); diff != "" {
			t.Errorf("%s: the cells mismatch (-want +got):\n%s", tt.name, diff)
		}
		if total != int64(len(tt.want)) {
			t.Errorf("%s: the count = %d, want %d", tt.name, total, len(tt.want))
		}
		for _, c := range cells {
			seen[c.ID] = c
		}

		sql := sealedCrateStatement(t, tt.yard, tt.target, perms())
		var joins []string
		if strings.Contains(sql, sealsQuery) {
			joins = append(joins, "SealsQuery")
		}
		if strings.Contains(sql, topMarkQuery) {
			joins = append(joins, "TopMarkQuery")
		}
		if diff := gocmp.Diff(tt.wantJoins, joins); diff != "" {
			t.Errorf("%s: the queries joined mismatch (-want +got):\n%s\n%s", tt.name, diff, sql)
		}
		if tt.tenantTest != "" {
			if want := "SELECT * FROM ( " + topMarkQuery + " ) AS sq WHERE " + tt.tenantTest + " ) AS sfq"; !strings.Contains(sql, want) {
				t.Errorf("%s: statement =\n%s\nwant the top mark's query held to its tenants:\n%s", tt.name, sql, want)
			}
		}
	}

	// A plain page ordered by the label joins nothing, and shows what the joined pages
	// showed of the same crates.
	{
		const target = "/?columns=id,seals,topMark,load&sort=label"
		ids, cells, total := sealedCratesOnSpanner(t, client, "south", target, perms())
		want := byLabel(sealedCrateFacts("south"))
		wantIDs := make([]string, 0, len(want))
		for _, c := range want {
			wantIDs = append(wantIDs, c.ID)
		}
		if diff := gocmp.Diff(wantIDs, ids); diff != "" {
			t.Errorf("the plain page's ids mismatch (-want +got):\n%s", diff)
		}
		if diff := gocmp.Diff(want, cells); diff != "" {
			t.Errorf("the plain page's cells mismatch (-want +got):\n%s", diff)
		}
		if total != int64(len(want)) {
			t.Errorf("the plain page's count = %d, want %d", total, len(want))
		}
		for _, c := range cells {
			if joinedCells, ok := seen[c.ID]; ok && joinedCells != c {
				t.Errorf("the plain page shows %v for %s, and a joined page showed %v", c, c.ID, joinedCells)
			}
		}
		if sql := sealedCrateStatement(t, "south", target, perms()); strings.Contains(sql, " AS sfq0 ") {
			t.Errorf("the plain page's statement =\n%s\nwant no query joined", sql)
		}
	}
}

// sealedCrateQuerySet decodes a sealed crates' list request: in the yard given, or
// across the yards the person reaches where the yard is "".
func sealedCrateQuerySet(t *testing.T, yard accesstypes.Domain, target string, perms UserPermissions) *QuerySet[sealedCrate] {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, http.NoBody)
	decoder := sealedCrateDecoder(t)
	var qSet *QuerySet[sealedCrate]
	var err error
	if yard == "" {
		qSet, err = decoder.DecodeAcrossTenants(req, perms)
	} else {
		qSet, err = decoder.Decode(req, perms, accesstypes.DomainScope(yard))
	}
	if err != nil {
		t.Fatalf("QueryDecoder decode of %s error = %v", target, err)
	}

	return qSet
}

// sealedCratesOnSpanner lists a sealed crates' list request on the emulator: its ids
// in order, the costly columns' cells and its count.
func sealedCratesOnSpanner(t *testing.T, client *SpannerClient, yard accesstypes.Domain, target string, perms UserPermissions) (ids []string, cells []sealedCrateCells, total int64) {
	t.Helper()

	qSet := sealedCrateQuerySet(t, yard, target, perms)
	for row, err := range qSet.List(t.Context(), client) {
		if err != nil {
			t.Fatalf("QuerySet.List(%s) error = %v", target, err)
		}
		c := sealedCrateCells{ID: row.Data.ID, Seals: row.Data.Seals, Load: row.Data.Load}
		if row.Data.TopMark != nil {
			c.TopMark = *row.Data.TopMark
		}
		ids = append(ids, c.ID)
		cells = append(cells, c)
	}
	total, err := sealedCrateQuerySet(t, yard, target, perms).Count(t.Context(), client)
	if err != nil {
		t.Fatalf("QuerySet.Count(%s) error = %v", target, err)
	}

	return ids, cells, total
}

// sealedCrateStatement renders the statement of a sealed crates' list request, its
// white space folded.
func sealedCrateStatement(t *testing.T, yard accesstypes.Domain, target string, perms UserPermissions) string {
	t.Helper()

	qSet := sealedCrateQuerySet(t, yard, target, perms)
	if err := qSet.checkPermissions(t.Context(), SpannerDBType); err != nil {
		t.Fatalf("checkPermissions(%s) error = %v", target, err)
	}
	stmt, err := qSet.stmt(SpannerDBType)
	if err != nil {
		t.Fatalf("stmt(%s) error = %v", target, err)
	}

	return oneLine(stmt.SQL)
}
