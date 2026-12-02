package resource

// These tests pin which query a statement over a view reads where the view gives a
// sort-filter query (SortFilterSubqueryer): the sort-filter query where the statement
// has to know a marked column for every row, the view's own query (Subquery) everywhere
// else.

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/impulseframework/impulse/accesstypes"
)

// tallyRowsQuery is the view's own query: each pass's tally worked out a row at a
// time, its parameter leaving the gray notes out.
const tallyRowsQuery = "SELECT Id, SectorId, SquadronId, Visits, Note FROM TallyRows WHERE Note != @leftOutNote"

// tallyTotalsQuery is the view's sort-filter query: the visits of every pass counted
// at once in a WITH table, its parameter leaving the east gate out, and joined to the
// passes.
const tallyTotalsQuery = "WITH Totals AS (SELECT PassId, COUNT(*) AS Visits FROM TallyVisits WHERE Gate != @leftOutGate GROUP BY PassId) " +
	"SELECT TallyPasses.Id, TallyPasses.SectorId, TallyPasses.SquadronId, Totals.Visits, TallyPasses.Note FROM TallyPasses JOIN Totals ON Totals.PassId = TallyPasses.Id"

// tallyQueries gives a pass tally view its sort-filter query, the fields it marks and
// its name fields.
type tallyQueries interface {
	sortFilterQuery() (query string, params map[string]any)
	marked() []accesstypes.Field
	names() []NameField
}

// markedTallies marks the squadron's id and the visits, and reads the squadron's name
// from the view of squadron labels.
type markedTallies struct{}

func (markedTallies) sortFilterQuery() (query string, params map[string]any) {
	return tallyTotalsQuery, map[string]any{"leftOutGate": "east"}
}

func (markedTallies) marked() []accesstypes.Field {
	return []accesstypes.Field{"SquadronID", "Visits"}
}

func (markedTallies) names() []NameField {
	return labelNameFields()
}

// acrossTallies marks what markedTallies marks and reads no name, as a list across
// tenants must.
type acrossTallies struct{ markedTallies }

func (acrossTallies) names() []NameField {
	return nil
}

// unmarkedTallies gives the sort-filter query and marks no field.
type unmarkedTallies struct{ markedTallies }

func (unmarkedTallies) marked() []accesstypes.Field {
	return nil
}

// underscoreTallies binds a parameter of its sort-filter query whose name starts with
// an underscore.
type underscoreTallies struct{ markedTallies }

func (underscoreTallies) sortFilterQuery() (query string, params map[string]any) {
	return strings.Replace(tallyTotalsQuery, "@leftOutGate", "@_gate", 1), map[string]any{"_gate": "east"}
}

// labelsWithTallies opens its sort-filter query with a WITH table spelled as the table
// the squadron's name is read from.
type labelsWithTallies struct{ markedTallies }

func (labelsWithTallies) sortFilterQuery() (query string, params map[string]any) {
	return strings.ReplaceAll(tallyTotalsQuery, "Totals", "SquadronLabels"), map[string]any{"leftOutGate": "east"}
}

// squadronsWithTallies opens its sort-filter query with a WITH table spelled as a table
// the squadron labels' view reads.
type squadronsWithTallies struct{ markedTallies }

func (squadronsWithTallies) sortFilterQuery() (query string, params map[string]any) {
	return strings.ReplaceAll(tallyTotalsQuery, "Totals", "Squadrons"), map[string]any{"leftOutGate": "east"}
}

// passTally is a view of the passes' tallies, with the sort-filter query, the marked
// fields and the name fields Q gives.
type passTally[Q tallyQueries] struct {
	ID         string  `spanner:"Id"         postgres:"Id"`
	SectorID   string  `spanner:"SectorId"   postgres:"SectorId"`
	SquadronID *string `spanner:"SquadronId" postgres:"SquadronId"`
	Visits     int64   `spanner:"Visits"     postgres:"Visits"`
	Note       string  `spanner:"Note"       postgres:"Note"`
}

// Resource names the resource in grants and routes.
func (passTally[Q]) Resource() accesstypes.Resource {
	return "PassTallies"
}

// DefaultConfig is the resource's configuration.
func (passTally[Q]) DefaultConfig() Config {
	return Config{}
}

// NameFields describes the view's name fields.
func (passTally[Q]) NameFields() []NameField {
	var q Q

	return q.names()
}

// Subquery is the view's own query.
func (passTally[Q]) Subquery() (query string, params map[string]any) {
	return tallyRowsQuery, map[string]any{"leftOutNote": "gray"}
}

// SortFilterSubquery is the view's sort-filter query.
func (passTally[Q]) SortFilterSubquery() (query string, params map[string]any) {
	var q Q

	return q.sortFilterQuery()
}

// SortFilterQueryFields names the fields the view marks @usesSortFilterQuery.
func (passTally[Q]) SortFilterQueryFields() []accesstypes.Field {
	var q Q

	return q.marked()
}

// passTallyRequest is the tallies' list request type.
type passTallyRequest struct {
	ID           string  `json:"id"           index:"true" perm:"-"`
	SectorID     string  `json:"sectorId"     index:"true"`
	SquadronID   *string `json:"squadronId"   index:"true"`
	SquadronName *string `json:"squadronName" index:"true" nameof:"SquadronID"`
	Visits       int64   `json:"visits"       index:"true"`
	Note         string  `json:"note"         index:"true"`
}

// passTallyAcrossRequest is the tallies' list request type with no name, for a list
// across tenants.
type passTallyAcrossRequest struct {
	ID         string  `json:"id"         index:"true" perm:"-"`
	SectorID   string  `json:"sectorId"   index:"true"`
	SquadronID *string `json:"squadronId" index:"true"`
	Visits     int64   `json:"visits"     index:"true"`
	Note       string  `json:"note"       index:"true"`
}

// tallies is the view of the tallies that marks the squadron's id and the visits.
type tallies = passTally[markedTallies]

// tallyNote is the grant on the tally's note.
const tallyNote = accesstypes.Resource("PassTallies.note")

// tallyCollection binds the tallies to their sector by its column, lists them across
// sectors, and declares an attribute for the squadron's id, the visits and the note;
// and binds the squadron labels as labelCollection does.
func tallyCollection(t *testing.T) *GeneratedCollection {
	t.Helper()

	g, err := NewGeneratedCollection(CollectionData{Resources: []CollectionResource{
		{
			Name:               "PassTallies",
			Scope:              accesstypes.DomainPermissionScope,
			Permissions:        []accesstypes.Permission{accesstypes.List, accesstypes.Read},
			ListsAcrossTenants: true,
			Attributes: []AttributeData{
				{Name: "note", Column: "Note", Type: AttributeTypeString},
				{Name: "squadron", Column: "SquadronId", Type: AttributeTypeString},
				{Name: "visits", Column: "Visits", Type: AttributeTypeNumber},
			},
			Domain: &DomainBindingData{Column: "SectorId"},
		},
		{
			Name:        "SquadronLabels",
			Scope:       accesstypes.DomainPermissionScope,
			Permissions: []accesstypes.Permission{accesstypes.List},
			Attributes:  []AttributeData{{Name: "label", Column: "Label", Type: AttributeTypeString}},
			Domain:      &DomainBindingData{Column: "SectorId"},
		},
	}})
	if err != nil {
		t.Fatalf("NewGeneratedCollection() error = %v", err)
	}

	return g
}

// tallyDecoder is the list decoder of a tally view over the tallies' request type,
// with the paging given, handed the squadron labels' view.
func tallyDecoder[Q tallyQueries](t *testing.T, paging Paging) *QueryDecoder[passTally[Q], passTallyRequest] {
	t.Helper()

	return tallyDecoderOf[Q, passTallyRequest](t, paging)
}

// tallyDecoderOf is the list decoder of a tally view over the request type, with the
// paging given, handed the squadron labels' view.
func tallyDecoderOf[Q tallyQueries, Request any](t *testing.T, paging Paging) *QueryDecoder[passTally[Q], Request] {
	t.Helper()

	resSet, err := NewSet[passTally[Q], Request](accesstypes.List)
	if err != nil {
		t.Fatalf("NewSet() error = %v", err)
	}
	decoder, err := NewQueryDecoder[passTally[Q], Request](resSet)
	if err != nil {
		t.Fatalf("NewQueryDecoder() error = %v", err)
	}
	decoder.collection = tallyCollection(t)
	key, err := NewCursorKey("dGVzdC1jdXJzb3Ita2V5LW1hdGVyaWFsLTMyLWJ5dGVzIQ==")
	if err != nil {
		t.Fatalf("NewCursorKey() error = %v", err)
	}

	return decoder.WithCursorKey(key).WithPaging(paging).WithNameViews(labelViews)
}

// whatTallyStatementReads names the view's query a statement reads: "own" for the
// view's own query (Subquery), "sort-filter" for its sort-filter query, "both" or
// "neither".
func whatTallyStatementReads(sql string) string {
	own, sortFilter := strings.Contains(sql, "FROM TallyRows"), strings.Contains(sql, "FROM TallyVisits")
	switch {
	case own && sortFilter:
		return "both"
	case own:
		return "own"
	case sortFilter:
		return "sort-filter"
	default:
		return "neither"
	}
}

// noteHeldOn is a stub under which the person holds the tallies' note in sector-1
// under the condition given, for the permission given, and everything else outright.
func noteHeldOn(perm accesstypes.Permission, source string) *nameGrantPermissions {
	return &nameGrantPermissions{decisions: map[grantByScope]accesstypes.Decision{
		{scope: inSector1, perm: perm, res: tallyNote}: conditionalOn(tallyNote, source),
	}}
}

// TestSortFilterQuery_statement pins which of a view's two queries a list's statement,
// and its count, reads: the sort-filter query where the statement orders or filters by
// a marked field, a name beside it counting as the field, or where a condition the
// statement's WHERE or ORDER BY carries reads a marked field's attribute; the view's
// own query everywhere else, whatever the statement only returns and however much of
// the list the request reads.
func TestSortFilterQuery_statement(t *testing.T) {
	t.Parallel()

	const visitsHeld = "visits > 3"
	tests := []struct {
		name      string
		target    string
		paging    Paging
		perms     *nameGrantPermissions
		count     bool
		wantReads string
	}{
		{
			name:      "ordered by the key, the text returned",
			target:    "/?columns=id,note&sort=id&limit=2",
			wantReads: "own",
		},
		{
			name:      "ordered by the key, the marked number returned",
			target:    "/?columns=id,visits&sort=id&limit=2",
			wantReads: "own",
		},
		{
			name:      "read whole, ordered by the key, the marked number returned",
			target:    "/?columns=id,visits&sort=id&limit=all",
			wantReads: "own",
		},
		{
			name:      "ordered by the marked number",
			target:    "/?columns=id,note&sort=visits&limit=2",
			wantReads: "sort-filter",
		},
		{
			name:      "read whole, ordered by the marked number",
			target:    "/?columns=id,note&sort=visits&limit=all",
			wantReads: "sort-filter",
		},
		{
			name:      "filtered by the marked number",
			target:    "/?columns=id,note&filter=visits:gt:3&sort=id&limit=2",
			wantReads: "sort-filter",
		},
		{
			name:      "filtered by the marked number, counted",
			target:    "/?columns=id,note&filter=visits:gt:3&sort=id&limit=2",
			count:     true,
			wantReads: "sort-filter",
		},
		{
			name:      "filtered by the text",
			target:    "/?columns=id,visits&filter=note:eq:blue&sort=id&limit=2",
			wantReads: "own",
		},
		{
			name:      "filtered by the text, counted",
			target:    "/?columns=id,visits&filter=note:eq:blue&sort=id&limit=2",
			count:     true,
			wantReads: "own",
		},
		{
			name:      "ordered by the marked number, counted: a count has no order",
			target:    "/?columns=id,note&sort=visits&limit=2",
			count:     true,
			wantReads: "own",
		},
		{
			name:      "the name beside the marked id returned, ordered by the key",
			target:    "/?columns=id,squadronName&sort=id&limit=2",
			wantReads: "own",
		},
		{
			name:      "ordered by the name beside the marked id",
			target:    "/?columns=id,note&sort=squadronName&limit=2",
			wantReads: "sort-filter",
		},
		{
			name:      "filtered by the name beside the marked id",
			target:    "/?columns=id,note&filter=squadronName:eq:Red&sort=id&limit=2",
			wantReads: "sort-filter",
		},
		{
			name:      "no sort, the decoder's declared order names the marked number",
			target:    "/?columns=id,note&limit=2",
			paging:    Paging{Order: []SortField{{Field: "Visits", Direction: SortAscending}}},
			wantReads: "sort-filter",
		},
		{
			name:      "ordered by the key, the one field returned held under a condition on the marked number",
			target:    "/?columns=id,note&sort=id&limit=2",
			perms:     noteHeldOn(accesstypes.List, visitsHeld),
			wantReads: "sort-filter",
		},
		{
			name:      "ordered by the key, one field returned held under that condition, another outright",
			target:    "/?columns=id,note,sectorId&sort=id&limit=2",
			perms:     noteHeldOn(accesstypes.List, visitsHeld),
			wantReads: "own",
		},
		{
			name:      "ordered by the text, the key alone returned, the text held under that condition",
			target:    "/?columns=id&sort=note&limit=2",
			perms:     noteHeldOn(accesstypes.List, visitsHeld),
			wantReads: "sort-filter",
		},
		{
			name:      "ordered by the key, the one field returned held under a condition on the text",
			target:    "/?columns=id,note&sort=id&limit=2",
			perms:     noteHeldOn(accesstypes.List, "note != 'gray'"),
			wantReads: "own",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			perms := tt.perms
			if perms == nil {
				perms = &nameGrantPermissions{}
			}
			qSet := decodeLabels(t, tallyDecoder[markedTallies](t, tt.paging), tt.target, perms, SpannerDBType)
			build := qSet.stmt
			if tt.count {
				build = qSet.countStmt
			}
			stmt, err := build(SpannerDBType)
			if err != nil {
				t.Fatalf("statement error = %v", err)
			}
			sql := oneLine(stmt.SQL)
			if got := whatTallyStatementReads(sql); got != tt.wantReads {
				t.Errorf("statement reads %s, want %s:\n%s", got, tt.wantReads, sql)
			}
			wantParam, wantValue := "leftOutNote", "gray"
			if tt.wantReads == "sort-filter" {
				wantParam, wantValue = "leftOutGate", "east"
			}
			if stmt.Params[wantParam] != wantValue {
				t.Errorf("params = %v, want %s bound to %s", stmt.Params, wantParam, wantValue)
			}
		})
	}

	t.Run("the next page of a list ordered by the marked number", func(t *testing.T) {
		t.Parallel()

		qSet := decodeLabels(t, tallyDecoder[markedTallies](t, Paging{}), "/?columns=id,note&sort=visits&limit=2", &nameGrantPermissions{}, SpannerDBType)
		row := &Row[tallies]{Data: tallies{ID: "p2", Visits: 5}}
		keys, err := qSet.boundaryKeys(row)
		if err != nil {
			t.Fatalf("boundaryKeys() error = %v", err)
		}
		qSet.cursor = &cursor{Direction: pageNext, Keys: keys}
		stmt, err := qSet.stmt(SpannerDBType)
		if err != nil {
			t.Fatalf("stmt() of the next page error = %v", err)
		}
		sql := oneLine(stmt.SQL)
		if got := whatTallyStatementReads(sql); got != "sort-filter" {
			t.Errorf("the next page's statement reads %s, want sort-filter:\n%s", got, sql)
		}
		if !strings.Contains(sql, "`Visits` > @") {
			t.Errorf("the next page's statement =\n%s\nwant the boundary compared with the visits", sql)
		}
	})

	t.Run("read by its key, the field returned held under a condition on the marked number", func(t *testing.T) {
		t.Parallel()

		resSet, err := NewSet[tallies, passTallyRequest](accesstypes.Read)
		if err != nil {
			t.Fatalf("NewSet() error = %v", err)
		}
		qSet := NewQuerySet(NewMetadata[tallies]())
		qSet.jsonNames = map[accesstypes.Field]string{"ID": "id", "Note": "note"}
		qSet.collection = tallyCollection(t)
		qSet.EnableUserPermissionEnforcement(resSet, noteHeldOn(accesstypes.Read, "visits > 3"), inSector1, accesstypes.Read)
		qSet.SetKey("ID", "p1")
		qSet.AddField("ID")
		qSet.AddField("Note")
		if err := qSet.checkPermissions(t.Context(), SpannerDBType); err != nil {
			t.Fatalf("checkPermissions() error = %v", err)
		}
		stmt, err := qSet.stmt(SpannerDBType)
		if err != nil {
			t.Fatalf("stmt() error = %v", err)
		}
		sql := oneLine(stmt.SQL)
		if !strings.Contains(sql, "`Visits` > @") {
			t.Errorf("statement =\n%s\nwant the row held to its condition on the visits", sql)
		}
		if got := whatTallyStatementReads(sql); got != "own" {
			t.Errorf("statement reads %s, want own:\n%s", got, sql)
		}
	})

	t.Run("a view that gives the sort-filter query and marks no field, ordered by the number", func(t *testing.T) {
		t.Parallel()

		qSet := decodeLabels(t, tallyDecoder[unmarkedTallies](t, Paging{}), "/?columns=id,note&sort=visits&limit=2", &nameGrantPermissions{}, SpannerDBType)
		stmt, err := qSet.stmt(SpannerDBType)
		if err != nil {
			t.Fatalf("stmt() error = %v", err)
		}
		if sql := oneLine(stmt.SQL); whatTallyStatementReads(sql) != "own" {
			t.Errorf("statement reads %s, want own:\n%s", whatTallyStatementReads(sql), sql)
		}
	})
}

// TestSortFilterQuery_acrossTenants pins that a list over several tenants reads the
// sort-filter query where, in one of its tenants, the list's rows are held to a
// condition on a marked field, and the view's own query where no tenant's condition
// reads one.
func TestSortFilterQuery_acrossTenants(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		source    string
		wantReads string
	}{
		{name: "in one tenant the rows are held to a condition on the marked number", source: "visits > 3", wantReads: "sort-filter"},
		{name: "no tenant's condition reads a marked field", source: "note != 'gray'", wantReads: "own"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			perms := &acrossPermissions{
				reach: []accesstypes.Domain{"sector-1", "sector-2"},
				grants: map[accesstypes.Domain]accesstypes.Decisions{
					"sector-1": everyGrant(),
					"sector-2": {tallyNote: conditionalOn(tallyNote, tt.source)},
				},
			}
			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/?columns=id,note&sort=id&limit=2", http.NoBody)
			qSet, err := tallyDecoderOf[acrossTallies, passTallyAcrossRequest](t, Paging{}).DecodeAcrossTenants(request, perms)
			if err != nil {
				t.Fatalf("QueryDecoder.DecodeAcrossTenants() error = %v", err)
			}
			if err := qSet.checkPermissions(t.Context(), SpannerDBType); err != nil {
				t.Fatalf("checkPermissions() error = %v", err)
			}
			if qSet.severalTenants() == nil {
				t.Fatalf("the list reads one tenant, want two")
			}
			stmt, err := qSet.stmt(SpannerDBType)
			if err != nil {
				t.Fatalf("stmt() error = %v", err)
			}
			if sql := oneLine(stmt.SQL); whatTallyStatementReads(sql) != tt.wantReads {
				t.Errorf("statement reads %s, want %s:\n%s", whatTallyStatementReads(sql), tt.wantReads, sql)
			}
		})
	}
}

// TestSortFilterQuery_fromItem pins how a statement reads the sort-filter query: its
// parameter bound under its own name, its WITH clause leading the statement, and a
// parameter whose name starts with an underscore refused.
func TestSortFilterQuery_fromItem(t *testing.T) {
	t.Parallel()

	t.Run("the parameter is bound and the WITH clause leads the statement", func(t *testing.T) {
		t.Parallel()

		qSet := decodeLabels(t, tallyDecoder[markedTallies](t, Paging{}), "/?columns=id,note&sort=visits&limit=2", &nameGrantPermissions{}, SpannerDBType)
		stmt, err := qSet.stmt(SpannerDBType)
		if err != nil {
			t.Fatalf("stmt() error = %v", err)
		}
		sql := oneLine(stmt.SQL)
		if !strings.HasPrefix(sql, "WITH Totals AS (SELECT PassId, COUNT(*) AS Visits FROM TallyVisits WHERE Gate != @leftOutGate GROUP BY PassId) SELECT ") {
			t.Errorf("statement =\n%s\nwant it to open with the sort-filter query's WITH clause", sql)
		}
		if want := "FROM ( SELECT TallyPasses.Id, TallyPasses.SectorId, TallyPasses.SquadronId, Totals.Visits, TallyPasses.Note FROM TallyPasses JOIN Totals ON Totals.PassId = TallyPasses.Id ) AS PassTallies"; !strings.Contains(sql, want) {
			t.Errorf("statement =\n%s\nwant it to read:\n%s", sql, want)
		}
		if stmt.Params["leftOutGate"] != "east" {
			t.Errorf("params = %v, want leftOutGate bound to east", stmt.Params)
		}
	})

	t.Run("a parameter whose name starts with an underscore", func(t *testing.T) {
		t.Parallel()

		qSet := decodeLabels(t, tallyDecoder[underscoreTallies](t, Paging{}), "/?columns=id,note&sort=visits&limit=2", &nameGrantPermissions{}, SpannerDBType)
		const want = "SortFilterSubquery params for PassTallies can not start with an _"
		defer func() {
			if got := fmt.Sprint(recover()); !strings.Contains(got, want) {
				t.Errorf("stmt() panicked with %q, want it to contain %q", got, want)
			}
		}()
		_, _ = qSet.stmt(SpannerDBType)
	})
}

// TestSortFilterQuery_withTables pins that the WITH tables of the sort-filter query are
// checked where the view's own are: where its list's decoder is built, against the
// tables the request's names are read from, and where it is handed the views its names
// are read from, against the tables those views read.
func TestSortFilterQuery_withTables(t *testing.T) {
	t.Parallel()

	t.Run("a WITH table spelled as the table a name is read from", func(t *testing.T) {
		t.Parallel()

		resSet, err := NewSet[passTally[labelsWithTallies], passTallyRequest](accesstypes.List)
		if err != nil {
			t.Fatalf("NewSet() error = %v", err)
		}
		_, err = NewQueryDecoder[passTally[labelsWithTallies], passTallyRequest](resSet)
		const want = "the query of PassTallies opens with a WITH table named SquadronLabels, which is also the table the name SquadronName is read from: a statement over the view would read the name from the WITH table's rows. Rename the WITH table in the view's query."
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("NewQueryDecoder() error = %v, want it to contain %q", err, want)
		}
	})

	t.Run("a WITH table spelled as a table the name's view reads", func(t *testing.T) {
		t.Parallel()

		resSet, err := NewSet[passTally[squadronsWithTallies], passTallyRequest](accesstypes.List)
		if err != nil {
			t.Fatalf("NewSet() error = %v", err)
		}
		decoder, err := NewQueryDecoder[passTally[squadronsWithTallies], passTallyRequest](resSet)
		if err != nil {
			t.Fatalf("NewQueryDecoder() error = %v", err)
		}
		const want = "the query of PassTallies opens with a WITH table named Squadrons, and the query of the view SquadronLabels, which the name SquadronName is read from, uses that name too: a statement over PassTallies would read the WITH table's rows there. Rename the WITH table in the query of PassTallies."
		defer func() {
			if got := fmt.Sprint(recover()); got != want {
				t.Errorf("WithNameViews() panicked with %q, want %q", got, want)
			}
		}()
		decoder.WithNameViews(labelViews)
	})
}

// accountRowsQuery is the accounts' view's own query: who manages each account worked
// out a row at a time.
const accountRowsQuery = "SELECT Id, Username, ManagedByTenant, ManagingTenant FROM AccountRows"

// accountFactsQuery is the accounts' view's sort-filter query: who manages each account
// worked out for every account at once.
const accountFactsQuery = "SELECT Id, Username, ManagedByTenant, ManagingTenant FROM AccountFacts"

// listedAccount is a view shaped as the accounts' list: it marks who manages each
// account, ManagedByTenant and ManagingTenant, and gives the sort-filter query.
type listedAccount struct {
	ID              string  `spanner:"Id"              postgres:"Id"`
	Username        string  `spanner:"Username"        postgres:"Username"`
	ManagedByTenant bool    `spanner:"ManagedByTenant" postgres:"ManagedByTenant"`
	ManagingTenant  *string `spanner:"ManagingTenant"  postgres:"ManagingTenant"`
}

// Resource names the resource in grants and routes.
func (listedAccount) Resource() accesstypes.Resource {
	return "ListedAccounts"
}

// DefaultConfig is the resource's configuration.
func (listedAccount) DefaultConfig() Config {
	return Config{}
}

// Subquery is the view's own query.
func (listedAccount) Subquery() (query string, params map[string]any) {
	return accountRowsQuery, nil
}

// SortFilterSubquery is the view's sort-filter query.
func (listedAccount) SortFilterSubquery() (query string, params map[string]any) {
	return accountFactsQuery, nil
}

// SortFilterQueryFields names the fields the view marks @usesSortFilterQuery.
func (listedAccount) SortFilterQueryFields() []accesstypes.Field {
	return []accesstypes.Field{"ManagedByTenant", "ManagingTenant"}
}

// whatAccountStatementReads names the accounts' view's query a statement reads: "own"
// for its own query (Subquery), "sort-filter" for its sort-filter query, "both" or
// "neither".
func whatAccountStatementReads(sql string) string {
	own, sortFilter := strings.Contains(sql, "FROM AccountRows"), strings.Contains(sql, "FROM AccountFacts")
	switch {
	case own && sortFilter:
		return "both"
	case own:
		return "own"
	case sortFilter:
		return "sort-filter"
	default:
		return "neither"
	}
}

// TestSortFilterQuery_goFilter pins which of a view's two queries a statement reads
// where the application sets the filter or the sort in Go: the sort-filter query where
// a condition anywhere in a filter built in Go names a marked field's column, compared
// without regard to case, or where the sort names a marked field; the view's own query
// where no condition names one, where the search box alone searches a marked field,
// and where a grant holds the filtered field to a condition on a marked field, which
// the statement does not carry for a filter built in Go.
func TestSortFilterQuery_goFilter(t *testing.T) {
	t.Parallel()

	username := func() QueryClause {
		return NewIdent[string]("Username", NewPartialQueryClause(), true).Equal("ann")
	}
	notManaged := func(px PartialQueryClause) QueryClause {
		return NewIdent[bool]("ManagedByTenant", px, true).Equal(false)
	}
	box := func(t *testing.T) QueryClause {
		t.Helper()

		clause, err := NewPartialQueryClause().Search("ann", "Id", []SearchColumn{{Column: "ManagingTenant", Tag: searchNameSpec.Tag()}}, nil)
		if err != nil {
			t.Fatalf("Search() error = %v", err)
		}

		return clause
	}
	tests := []struct {
		name string
		set  func(t *testing.T, qSet *QuerySet[listedAccount])
		// list, count and decision are what the list's statement, its count and the
		// decision alone (readsSortFilterQuery) must read; "" where the case does not ask.
		list, count, decision string
	}{
		{
			name: "no filter, no sort",
			set:  func(*testing.T, *QuerySet[listedAccount]) {},
			list: "own",
		},
		{
			name: "the accounts no tenant manages",
			set: func(_ *testing.T, qSet *QuerySet[listedAccount]) {
				qSet.SetWhereClause(notManaged(NewPartialQueryClause()))
			},
			list: "sort-filter",
		},
		{
			name: "the accounts no tenant manages, counted",
			set: func(_ *testing.T, qSet *QuerySet[listedAccount]) {
				qSet.SetWhereClause(notManaged(NewPartialQueryClause()))
			},
			count: "sort-filter",
		},
		{
			name: "the username alone",
			set: func(_ *testing.T, qSet *QuerySet[listedAccount]) {
				qSet.SetWhereClause(username())
			},
			list: "own",
		},
		{
			name: "the username alone, counted",
			set: func(_ *testing.T, qSet *QuerySet[listedAccount]) {
				qSet.SetWhereClause(username())
			},
			count: "own",
		},
		{
			name: "the username and a group holding no managing tenant",
			set: func(_ *testing.T, qSet *QuerySet[listedAccount]) {
				qSet.SetWhereClause(username().And().Group(NewIdent[string]("ManagingTenant", NewPartialQueryClause(), true).IsNull()))
			},
			list: "sort-filter",
		},
		{
			name: "the username or an account a tenant manages",
			set: func(_ *testing.T, qSet *QuerySet[listedAccount]) {
				qSet.SetWhereClause(NewIdent[bool]("ManagedByTenant", username().Or(), true).Equal(true))
			},
			list: "sort-filter",
		},
		{
			name: "a tree written by hand, no managing tenant",
			set: func(_ *testing.T, qSet *QuerySet[listedAccount]) {
				qSet.SetFilterAst(&ConditionNode{Condition: Condition{Field: "ManagingTenant", Operator: isnullStr, IsNullOp: true}})
			},
			list: "sort-filter",
		},
		{
			name: "a tree written by hand on no column of the view",
			set: func(_ *testing.T, qSet *QuerySet[listedAccount]) {
				qSet.SetFilterAst(&ConditionNode{Condition: Condition{Field: "Elsewhere", Operator: eqStr, Value: "x"}})
			},
			decision: "own",
		},
		{
			name: "no filter, sorted in Go by the managing tenant",
			set: func(_ *testing.T, qSet *QuerySet[listedAccount]) {
				qSet.SetSortFields([]SortField{{Field: "ManagingTenant", Direction: SortAscending}})
			},
			list:  "sort-filter",
			count: "own",
		},
		{
			name: "the search box alone, searching the managing tenant",
			set: func(t *testing.T, qSet *QuerySet[listedAccount]) {
				qSet.SetWhereClause(box(t))
			},
			decision: "own",
		},
		{
			name: "the search box and the accounts no tenant manages",
			set: func(t *testing.T, qSet *QuerySet[listedAccount]) {
				qSet.SetWhereClause(notManaged(box(t).And()))
			},
			decision: "sort-filter",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			qSet := NewQuerySet(NewMetadata[listedAccount]())
			qSet.AddField("ID")
			qSet.AddField("Username")
			tt.set(t, qSet)
			if tt.decision != "" {
				reads, err := qSet.readsSortFilterQuery(SpannerDBType, false)
				if err != nil {
					t.Fatalf("readsSortFilterQuery() error = %v", err)
				}
				got := "own"
				if reads {
					got = "sort-filter"
				}
				if got != tt.decision {
					t.Errorf("readsSortFilterQuery() chooses %s, want %s", got, tt.decision)
				}
			}
			for _, statement := range []struct {
				kind, want string
				build      func(DBType) (*Statement, error)
			}{
				{kind: "list", want: tt.list, build: qSet.stmt},
				{kind: "count", want: tt.count, build: qSet.countStmt},
			} {
				if statement.want == "" {
					continue
				}
				stmt, err := statement.build(SpannerDBType)
				if err != nil {
					t.Fatalf("the %s's statement error = %v", statement.kind, err)
				}
				sql := oneLine(stmt.SQL)
				if got := whatAccountStatementReads(sql); got != statement.want {
					t.Errorf("the %s's statement reads %s, want %s:\n%s", statement.kind, got, statement.want, sql)
				}
				if len(qSet.filterFields) != 0 {
					t.Errorf("filterFields = %v after the %s's statement, want none: no grant is asked for a filter built in Go", qSet.filterFields, statement.kind)
				}
			}
		})
	}

	t.Run("the generated builder names the condition by the Go field, the column spelled otherwise", func(t *testing.T) {
		t.Parallel()

		qSet := NewQuerySet(NewMetadata[tallies]())
		qSet.AddField("ID")
		qSet.AddField("Note")
		qSet.SetWhereClause(NewIdent[string]("SquadronID", NewPartialQueryClause(), true).Equal("red"))
		stmt, err := qSet.stmt(SpannerDBType)
		if err != nil {
			t.Fatalf("stmt() error = %v", err)
		}
		if sql := oneLine(stmt.SQL); whatTallyStatementReads(sql) != "sort-filter" {
			t.Errorf("statement reads %s, want sort-filter:\n%s", whatTallyStatementReads(sql), sql)
		}
	})

	t.Run("filtered in Go by the note, held under a condition on the marked number, another field returned outright", func(t *testing.T) {
		t.Parallel()

		resSet, err := NewSet[tallies, passTallyRequest](accesstypes.List)
		if err != nil {
			t.Fatalf("NewSet() error = %v", err)
		}
		qSet := NewQuerySet(NewMetadata[tallies]())
		qSet.jsonNames = map[accesstypes.Field]string{"ID": "id", "Note": "note", "SectorID": "sectorId"}
		qSet.collection = tallyCollection(t)
		qSet.EnableUserPermissionEnforcement(resSet, noteHeldOn(accesstypes.List, "visits > 3"), inSector1, accesstypes.List)
		qSet.AddField("ID")
		qSet.AddField("Note")
		qSet.AddField("SectorID")
		qSet.SetWhereClause(NewIdent[string]("Note", NewPartialQueryClause(), true).Equal("blue"))
		if err := qSet.checkPermissions(t.Context(), SpannerDBType); err != nil {
			t.Fatalf("checkPermissions() error = %v", err)
		}
		stmt, err := qSet.stmt(SpannerDBType)
		if err != nil {
			t.Fatalf("stmt() error = %v", err)
		}
		sql := oneLine(stmt.SQL)
		if got := whatTallyStatementReads(sql); got != "own" {
			t.Errorf("statement reads %s, want own:\n%s", got, sql)
		}
		if !strings.Contains(sql, "`Note` = @") {
			t.Errorf("statement =\n%s\nwant the filter to compare the note's own column", sql)
		}
	})
}
