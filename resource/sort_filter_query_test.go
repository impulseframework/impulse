package resource

// These tests pin which query a statement over a view reads where the view gives a
// sort-filter query (SortFilterSubqueryer): the sort-filter query where the statement
// has to know a marked column for every row, the view's own query (Subquery) everywhere
// else.

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/go-playground/errors/v5"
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

// The tests below pin the sort-filter queries the library joins (SortFilterQuery):
// which queries a statement joins, how it joins them, and what the decoder refuses.

// joinedTallyRowsQuery is the joined tally view's own query: each pass's visits and
// squadron worked out a row at a time, its parameter leaving the gray notes out.
const joinedTallyRowsQuery = "SELECT Id, SectorId, SquadronId, Visits, Note FROM TallyRows WHERE Note != @leftOut"

// tallyVisitsQuery is the view's first sort-filter query, joined on the key: the
// visits of every pass counted at once, its parameter, of the name the view's own query
// binds, leaving the east gate out.
const tallyVisitsQuery = "SELECT PassId AS Id, COUNT(*) AS Visits FROM TallyVisits WHERE Gate != @leftOut GROUP BY PassId"

// tallySquadronsQuery is the view's second sort-filter query, joined on the sector and
// the key: each pass's squadron, from the passes' postings in each sector.
const tallySquadronsQuery = "SELECT SectorId, PassId AS Id, MAX(SquadronId) AS SquadronId FROM TallyPostings GROUP BY SectorId, PassId"

// joinedTallyQueries gives a joined tally view its own query, its sort-filter queries
// and its name fields.
type joinedTallyQueries interface {
	own() (query string, params map[string]any)
	queries() []SortFilterQuery
	names() []NameField
}

// twoJoined gives the view's own query, the visits' query and the squadron's, and
// reads the squadron's name from the view of squadron labels.
type twoJoined struct{}

func (twoJoined) own() (query string, params map[string]any) {
	return joinedTallyRowsQuery, map[string]any{"leftOut": "gray"}
}

func (twoJoined) queries() []SortFilterQuery {
	return []SortFilterQuery{
		{
			Name: "VisitsQuery",
			Query: func() (string, map[string]any) {
				return tallyVisitsQuery, map[string]any{"leftOut": "east"}
			},
			On:     []accesstypes.Field{"ID"},
			Fields: []accesstypes.Field{"Visits"},
		},
		{
			Name: "SquadronQuery",
			Query: func() (string, map[string]any) {
				return tallySquadronsQuery, nil
			},
			On:     []accesstypes.Field{"SectorID", "ID"},
			Fields: []accesstypes.Field{"SquadronID"},
		},
	}
}

func (twoJoined) names() []NameField {
	return labelNameFields()
}

// twoJoinedAcross gives what twoJoined gives and reads no name, as a list across
// tenants must.
type twoJoinedAcross struct{ twoJoined }

func (twoJoinedAcross) names() []NameField {
	return nil
}

// joinedTally is a view of the passes' tallies that gives its costly columns as
// sort-filter queries the library joins, with the own query, the queries and the name
// fields Q gives.
type joinedTally[Q joinedTallyQueries] struct {
	ID         string  `spanner:"Id"         postgres:"Id"`
	SectorID   string  `spanner:"SectorId"   postgres:"SectorId"`
	SquadronID *string `spanner:"SquadronId" postgres:"SquadronId"`
	Visits     int64   `spanner:"Visits"     postgres:"Visits"`
	Note       string  `spanner:"Note"       postgres:"Note"`
}

// Resource names the resource in grants and routes.
func (joinedTally[Q]) Resource() accesstypes.Resource {
	return "PassTallies"
}

// DefaultConfig is the resource's configuration.
func (joinedTally[Q]) DefaultConfig() Config {
	return Config{}
}

// NameFields describes the view's name fields.
func (joinedTally[Q]) NameFields() []NameField {
	var q Q

	return q.names()
}

// Subquery is the view's own query.
func (joinedTally[Q]) Subquery() (query string, params map[string]any) {
	var q Q

	return q.own()
}

// SortFilterQueries names the view's sort-filter queries.
func (joinedTally[Q]) SortFilterQueries() []SortFilterQuery {
	var q Q

	return q.queries()
}

// joinedTallies is the view of the tallies that gives the visits' query and the
// squadron's.
type joinedTallies = joinedTally[twoJoined]

// joinedTallyDecoder is the list decoder of a joined tally view over the tallies'
// request type, with the paging given, handed the squadron labels' view.
func joinedTallyDecoder[Q joinedTallyQueries](t *testing.T, paging Paging) *QueryDecoder[joinedTally[Q], passTallyRequest] {
	t.Helper()

	return joinedTallyDecoderOf[Q, passTallyRequest](t, paging)
}

// joinedTallyDecoderOf is the list decoder of a joined tally view over the request
// type, with the paging given, handed the squadron labels' view.
func joinedTallyDecoderOf[Q joinedTallyQueries, Request any](t *testing.T, paging Paging) *QueryDecoder[joinedTally[Q], Request] {
	t.Helper()

	resSet, err := NewSet[joinedTally[Q], Request](accesstypes.List)
	if err != nil {
		t.Fatalf("NewSet() error = %v", err)
	}
	decoder, err := NewQueryDecoder[joinedTally[Q], Request](resSet)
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

// whatTallyStatementJoins names the sort-filter queries a statement over the joined
// tallies joins, in the order it joins them, "none" where it joins none. It fails the
// test where the statement joins a query and does not read the view's own query under
// v, or joins none and does not read the view's own query as the FROM item today's
// statement writes.
func whatTallyStatementJoins(t *testing.T, sql string) string {
	t.Helper()

	visits, squadron := strings.Index(sql, "FROM TallyVisits"), strings.Index(sql, "FROM TallyPostings")
	if visits < 0 && squadron < 0 {
		if want := "FROM (" + joinedTallyRowsQuery + " ) AS PassTallies"; !strings.Contains(sql, want) {
			t.Errorf("statement =\n%s\nwant it to read the view's own query alone:\n%s", sql, want)
		}

		return "none"
	}
	if want := "FROM ( " + joinedTallyRowsQuery + " ) AS v LEFT JOIN ( "; !strings.Contains(sql, want) {
		t.Errorf("statement =\n%s\nwant it to read the view's own query under v:\n%s", sql, want)
	}
	switch {
	case squadron < 0:
		return "VisitsQuery"
	case visits < 0:
		return "SquadronQuery"
	case visits < squadron:
		return "VisitsQuery, SquadronQuery"
	default:
		return "SquadronQuery, VisitsQuery"
	}
}

// TestSortFilterQueries_statement pins which of a view's sort-filter queries a list's
// statement, and its count, joins: each query one of whose fields the statement orders
// or filters by, a name beside it counting as the field, or one of whose fields'
// attributes a condition the statement's WHERE or ORDER BY carries reads; none where it
// only returns a field or masks its cell; and how it joins them.
func TestSortFilterQueries_statement(t *testing.T) {
	t.Parallel()

	const visitsHeld = "visits > 3"
	tests := []struct {
		name      string
		target    string
		perms     *nameGrantPermissions
		count     bool
		wantJoins string
		// wantContains are fragments of the statement, its white space folded.
		wantContains []string
	}{
		{
			name:      "ordered by the key, both marked fields returned",
			target:    "/?columns=id,squadronId,visits&sort=id&limit=2",
			wantJoins: "none",
		},
		{
			name:      "ordered by the number",
			target:    "/?columns=id,squadronId,visits&sort=visits&limit=2",
			wantJoins: "VisitsQuery",
			wantContains: []string{
				"( SELECT v.`Id` AS `Id`, v.`SectorId` AS `SectorId`, v.`SquadronId` AS `SquadronId`, IFNULL(sfq0.`Visits`, 0) AS `Visits`, v.`Note` AS `Note` FROM ( ",
				" ) AS sfq0 ON sfq0.`Id` = v.`Id` ) AS PassTallies",
			},
		},
		{
			name:      "filtered by the text",
			target:    "/?columns=id,visits&filter=squadronId:eq:red&sort=id&limit=2",
			wantJoins: "SquadronQuery",
			wantContains: []string{
				"sfq0.`SquadronId` AS `SquadronId`, v.`Visits` AS `Visits`",
				" AS sfq0 ON sfq0.`SectorId` = v.`SectorId` AND sfq0.`Id` = v.`Id` ) AS PassTallies",
			},
		},
		{
			name:      "filtered by the name beside the text",
			target:    "/?columns=id,visits&filter=squadronName:eq:Red&sort=id&limit=2",
			wantJoins: "SquadronQuery",
			wantContains: []string{
				" AS sfq0 ON sfq0.`SectorId` = v.`SectorId` AND sfq0.`Id` = v.`Id` ) AS PassTallies",
			},
		},
		{
			name:      "ordered by the number and filtered by the text",
			target:    "/?columns=id,note&filter=squadronId:eq:red&sort=visits&limit=2",
			wantJoins: "VisitsQuery, SquadronQuery",
			wantContains: []string{
				"v.`SectorId` AS `SectorId`, sfq1.`SquadronId` AS `SquadronId`, IFNULL(sfq0.`Visits`, 0) AS `Visits`, v.`Note` AS `Note`",
				" AS sfq0 ON sfq0.`Id` = v.`Id` LEFT JOIN ( ",
				" AS sfq1 ON sfq1.`SectorId` = v.`SectorId` AND sfq1.`Id` = v.`Id` ) AS PassTallies",
			},
		},
		{
			name:      "filtered by the number, counted",
			target:    "/?columns=id,note&filter=visits:gt:3&sort=id&limit=2",
			count:     true,
			wantJoins: "VisitsQuery",
		},
		{
			name:      "ordered by the number, counted: a count has no order",
			target:    "/?columns=id,note&sort=visits&limit=2",
			count:     true,
			wantJoins: "none",
		},
		{
			name:      "ordered by the key, the one field returned held under a condition on the number",
			target:    "/?columns=id,note&sort=id&limit=2",
			perms:     noteHeldOn(accesstypes.List, visitsHeld),
			wantJoins: "VisitsQuery",
		},
		{
			name:      "ordered by the key, one field returned held under that condition, another outright",
			target:    "/?columns=id,note,sectorId&sort=id&limit=2",
			perms:     noteHeldOn(accesstypes.List, visitsHeld),
			wantJoins: "none",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			perms := tt.perms
			if perms == nil {
				perms = &nameGrantPermissions{}
			}
			qSet := decodeLabels(t, joinedTallyDecoder[twoJoined](t, Paging{}), tt.target, perms, SpannerDBType)
			build := qSet.stmt
			if tt.count {
				build = qSet.countStmt
			}
			stmt, err := build(SpannerDBType)
			if err != nil {
				t.Fatalf("statement error = %v", err)
			}
			sql := oneLine(stmt.SQL)
			if got := whatTallyStatementJoins(t, sql); got != tt.wantJoins {
				t.Errorf("statement joins %s, want %s:\n%s", got, tt.wantJoins, sql)
			}
			for _, want := range tt.wantContains {
				if !strings.Contains(sql, want) {
					t.Errorf("statement =\n%s\nwant it to contain:\n%s", sql, want)
				}
			}
		})
	}

	t.Run("read by its key, the field returned held under a condition on the number", func(t *testing.T) {
		t.Parallel()

		resSet, err := NewSet[joinedTallies, passTallyRequest](accesstypes.Read)
		if err != nil {
			t.Fatalf("NewSet() error = %v", err)
		}
		qSet := NewQuerySet(NewMetadata[joinedTallies]())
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
		if got := whatTallyStatementJoins(t, sql); got != "none" {
			t.Errorf("statement joins %s, want none:\n%s", got, sql)
		}
	})

	t.Run("filtered in Go by the number's column", func(t *testing.T) {
		t.Parallel()

		qSet := NewQuerySet(NewMetadata[joinedTallies]())
		qSet.AddField("ID")
		qSet.AddField("Note")
		qSet.SetWhereClause(NewIdent[int64]("Visits", NewPartialQueryClause(), true).GreaterThan(3))
		stmt, err := qSet.stmt(SpannerDBType)
		if err != nil {
			t.Fatalf("stmt() error = %v", err)
		}
		if sql := oneLine(stmt.SQL); whatTallyStatementJoins(t, sql) != "VisitsQuery" {
			t.Errorf("statement joins %s, want VisitsQuery:\n%s", whatTallyStatementJoins(t, sql), sql)
		}
	})

	t.Run("the search box alone, searching the text", func(t *testing.T) {
		t.Parallel()

		clause, err := NewPartialQueryClause().Search("red", "Id", []SearchColumn{{Column: "SquadronId", Tag: searchNameSpec.Tag()}}, nil)
		if err != nil {
			t.Fatalf("Search() error = %v", err)
		}
		qSet := NewQuerySet(NewMetadata[joinedTallies]())
		qSet.AddField("ID")
		qSet.SetWhereClause(clause)
		joined, err := qSet.joinedSortFilterQueries(SpannerDBType, false)
		if err != nil {
			t.Fatalf("joinedSortFilterQueries() error = %v", err)
		}
		if len(joined) != 0 {
			t.Errorf("joinedSortFilterQueries() = %v, want none", joined)
		}
	})
}

// TestSortFilterQueries_searched pins the search columns a statement that joins a
// sort-filter query selects from the view's own query: each token column (on Spanner) and
// lowercased column the statement's filter reads, through the search box or a text match,
// after the fields' items, in the order met and once each; none that a field's own item
// gives, no token column on PostgreSQL, where a match reads the field's own column, and
// none where the statement joins nothing.
func TestSortFilterQueries_searched(t *testing.T) {
	t.Parallel()

	visits := func() QueryClause {
		return NewIdent[int64]("Visits", NewPartialQueryClause(), true).GreaterThan(3)
	}
	box := func(t *testing.T, px PartialQueryClause) QueryClause {
		t.Helper()

		clause, err := px.Search("red", "Id", []SearchColumn{{Column: "Note", Tag: searchNameSpec.Tag()}}, nil)
		if err != nil {
			t.Fatalf("Search() error = %v", err)
		}

		return clause
	}
	// noteLower answers a prefix through the field's own column, as a lowercased column.
	noteLower := &SearchSpec{Lower: "Note", Role: SearchRoleText}
	visitsAndBox := func(t *testing.T) QueryClause {
		t.Helper()

		return box(t, visits().And())
	}
	visitsAndPrefix := func(*testing.T) QueryClause {
		return NewTextIdent("Note", visits().And(), true, searchCodeSpec.Tag()).StartsWith("gr")
	}
	tests := []struct {
		name     string
		clause   func(t *testing.T) QueryClause
		dbType   DBType
		counting bool
		joins    string
		want     []string
		// once are texts the statement holds once each.
		once []string
		// notWant are texts the statement does not hold.
		notWant []string
	}{
		{
			name: "the visits and the search box, on Spanner", clause: visitsAndBox, dbType: SpannerDBType, joins: "VisitsQuery",
			want: []string{"v.`Note` AS `Note`, v.`Name_Search` AS `Name_Search` FROM ( ", "SEARCH_SUBSTRING(`Name_Search`, "},
		},
		{
			name: "the visits and the search box, counted on Spanner", clause: visitsAndBox, dbType: SpannerDBType, counting: true, joins: "VisitsQuery",
			want: []string{"v.`Note` AS `Note`, v.`Name_Search` AS `Name_Search` FROM ( ", "SEARCH_SUBSTRING(`Name_Search`, "},
		},
		{
			name: "the visits and a prefix through the lowercased column, on Spanner", clause: visitsAndPrefix, dbType: SpannerDBType, joins: "VisitsQuery",
			want: []string{"v.`Note` AS `Note`, v.`Code_Lower` AS `Code_Lower` FROM ( "},
		},
		{
			name: "the visits, the search box and a match through the same token column, on Spanner", dbType: SpannerDBType, joins: "VisitsQuery",
			clause: func(t *testing.T) QueryClause {
				t.Helper()

				return NewTextIdent("Note", visitsAndBox(t).And(), true, searchNameSpec.Tag()).Contains("ed")
			},
			once: []string{"v.`Name_Search` AS `Name_Search`"},
		},
		{
			name: "the visits and a prefix through the field's own column, on Spanner", dbType: SpannerDBType, joins: "VisitsQuery",
			clause: func(*testing.T) QueryClause {
				return NewTextIdent("Note", visits().And(), true, noteLower.Tag()).StartsWith("gr")
			},
			want: []string{"v.`Note` AS `Note` FROM ( "},
			once: []string{"v.`Note` AS `Note`"},
		},
		{
			name: "the visits and the search box, on PostgreSQL", clause: visitsAndBox, dbType: PostgresDBType, joins: "VisitsQuery",
			want:    []string{`v."Note" AS "Note" FROM (`},
			notWant: []string{"Name_Search"},
		},
		{
			name: "the visits and a prefix through the lowercased column, on PostgreSQL", clause: visitsAndPrefix, dbType: PostgresDBType, joins: "VisitsQuery",
			want: []string{`v."Note" AS "Note", v."Code_Lower" AS "Code_Lower" FROM (`},
		},
		{
			name: "the search box alone, which joins nothing, on Spanner", dbType: SpannerDBType, joins: "none",
			clause: func(t *testing.T) QueryClause {
				t.Helper()

				return box(t, NewPartialQueryClause())
			},
			want:    []string{"SEARCH_SUBSTRING(`Name_Search`, "},
			notWant: []string{"AS `Name_Search`"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			qSet := NewQuerySet(NewMetadata[joinedTallies]())
			qSet.AddField("ID")
			qSet.AddField("Note")
			qSet.SetWhereClause(tt.clause(t))
			statement := qSet.stmt
			if tt.counting {
				statement = qSet.countStmt
			}
			stmt, err := statement(tt.dbType)
			if err != nil {
				t.Fatalf("statement error = %v", err)
			}
			sql := oneLine(stmt.SQL)
			if got := whatTallyStatementJoins(t, sql); got != tt.joins {
				t.Errorf("statement joins %s, want %s:\n%s", got, tt.joins, sql)
			}
			for _, want := range tt.want {
				if !strings.Contains(sql, want) {
					t.Errorf("statement =\n%s\nwant it to contain:\n%s", sql, want)
				}
			}
			for _, once := range tt.once {
				if n := strings.Count(sql, once); n != 1 {
					t.Errorf("statement holds %q %d times, want once:\n%s", once, n, sql)
				}
			}
			for _, unwanted := range tt.notWant {
				if strings.Contains(sql, unwanted) {
					t.Errorf("statement =\n%s\nwant it not to contain %q", sql, unwanted)
				}
			}
		})
	}
}

// TestSearchColumnsRead pins the search columns a filter reads of a view's own query, as
// the renderer reads them: of a field with a token column and a lowercased column, a
// prefix reads the lowercased column alone, and a contains and the search box the token
// column alone, which PostgreSQL never reads; and a match on a name field reads none,
// since its search columns are the pointed-to table's.
func TestSearchColumnsRead(t *testing.T) {
	t.Parallel()

	both := &SearchSpec{Token: "Name_Search", Index: "RowsSearch", Role: SearchRoleText, Contains: true, Lower: "Name_Lower"}
	match := func(name accesstypes.Field, operator string, spec *SearchSpec) *ConditionNode {
		return &ConditionNode{Condition: Condition{Field: "Name", Operator: operator, Value: "van", name: name, match: &searchField{name: "Name", column: "Name", spec: spec}}}
	}
	box := &ConditionNode{Condition: Condition{Field: searchBoxField, Operator: searchStr, search: &searchCondition{terms: []string{"van"}, fields: []searchField{{name: "Name", column: "Name", spec: both}}}}}
	tests := []struct {
		name       string
		tree       ExpressionNode
		onSpanner  string
		onPostgres string
	}{
		{name: "a prefix on a field with both columns", tree: match("", startswithStr, both), onSpanner: "Name_Lower", onPostgres: "Name_Lower"},
		{name: "a contains on a field with both columns", tree: match("", containsStr, both), onSpanner: "Name_Search"},
		{name: "the search box over a field with both columns", tree: box, onSpanner: "Name_Search"},
		{
			name: "a contains and a prefix, each on a name field",
			tree: &LogicalOpNode{Left: match("OwnerName", containsStr, searchTitleSpec), Operator: OperatorAnd, Right: match("OwnerName", startswithStr, searchCodeSpec)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := strings.Join(searchColumnsRead(SpannerDBType, tt.tree), ","); got != tt.onSpanner {
				t.Errorf("searchColumnsRead() on Spanner = %q, want %q", got, tt.onSpanner)
			}
			if got := strings.Join(searchColumnsRead(PostgresDBType, tt.tree), ","); got != tt.onPostgres {
				t.Errorf("searchColumnsRead() on PostgreSQL = %q, want %q", got, tt.onPostgres)
			}
		})
	}
}

// TestSortFilterQueries_acrossTenants pins what a list over several tenants joins: the
// visits' query where, in one of its tenants, the list's rows are held to a condition
// on the visits; and the squadron's, held to the tenants the list reads, where it is
// filtered by the squadron.
func TestSortFilterQueries_acrossTenants(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		target       string
		source       string
		wantJoins    string
		wantContains string
	}{
		{
			name:      "in one tenant the rows are held to a condition on the number",
			target:    "/?columns=id,note&sort=id&limit=2",
			source:    "visits > 3",
			wantJoins: "VisitsQuery",
		},
		{
			name:         "filtered by the text",
			target:       "/?columns=id,note&filter=squadronId:eq:red&sort=id&limit=2",
			source:       "note != 'gray'",
			wantJoins:    "SquadronQuery",
			wantContains: "LEFT JOIN ( SELECT * FROM ( " + tallySquadronsQuery + " ) AS sq WHERE `sq`.`SectorId` IN UNNEST(@domains) ) AS sfq0 ON ",
		},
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
			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, tt.target, http.NoBody)
			qSet, err := joinedTallyDecoderOf[twoJoinedAcross, passTallyAcrossRequest](t, Paging{}).DecodeAcrossTenants(request, perms)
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
			sql := oneLine(stmt.SQL)
			if got := whatTallyStatementJoins(t, sql); got != tt.wantJoins {
				t.Errorf("statement joins %s, want %s:\n%s", got, tt.wantJoins, sql)
			}
			if !strings.Contains(sql, tt.wantContains) {
				t.Errorf("statement =\n%s\nwant it to contain:\n%s", sql, tt.wantContains)
			}
		})
	}
}

// TestSortFilterQueries_params pins how a joined query's parameters are bound: the view's
// own query's under their own names, with their values, and each joined query's under a
// placeholder of the statement's own, with its value, the joined text carrying the
// placeholder in the parameter's place.
func TestSortFilterQueries_params(t *testing.T) {
	t.Parallel()

	qSet := decodeLabels(t, joinedTallyDecoder[twoJoined](t, Paging{}), "/?columns=id,note&sort=visits&limit=2", &nameGrantPermissions{}, SpannerDBType)
	stmt, err := qSet.stmt(SpannerDBType)
	if err != nil {
		t.Fatalf("stmt() error = %v", err)
	}
	sql := oneLine(stmt.SQL)
	if stmt.Params["leftOut"] != "gray" {
		t.Errorf("params = %v, want leftOut bound to gray", stmt.Params)
	}
	match := regexp.MustCompile(`LEFT JOIN \( SELECT PassId AS Id, COUNT\(\*\) AS Visits FROM TallyVisits WHERE Gate != @(_c\d+) GROUP BY PassId \) AS sfq0`).FindStringSubmatch(sql)
	if match == nil {
		t.Fatalf("statement =\n%s\nwant the visits' query joined with a placeholder of the statement's in its parameter's place", sql)
	}
	if stmt.Params[match[1]] != "east" {
		t.Errorf("params = %v, want %s bound to east", stmt.Params, match[1])
	}
	if strings.Count(sql, "@leftOut") != 1 {
		t.Errorf("statement =\n%s\nwant @leftOut named once, by the view's own query", sql)
	}
}

// TestSortFilterQueries_tenant pins the test of the tenant the library writes into a
// joined query that is joined on the view's tenant column: against the request's tenant
// in a tenant's list, against none in a request of the whole application, and never into
// a query not joined on the tenant column.
func TestSortFilterQueries_tenant(t *testing.T) {
	t.Parallel()

	wrappedSquadrons := "LEFT JOIN ( SELECT * FROM ( " + tallySquadronsQuery + " ) AS sq WHERE `sq`.`SectorId` = @domain ) AS sfq1 ON "
	bareSquadrons := "LEFT JOIN ( " + tallySquadronsQuery + " ) AS sfq1 ON "
	bareVisits := "LEFT JOIN ( SELECT PassId AS Id, COUNT(*) AS Visits FROM TallyVisits"

	t.Run("a tenant's list", func(t *testing.T) {
		t.Parallel()

		qSet := decodeLabels(t, joinedTallyDecoder[twoJoined](t, Paging{}), "/?columns=id,note&filter=squadronId:eq:red&sort=visits&limit=2", &nameGrantPermissions{}, SpannerDBType)
		stmt, err := qSet.stmt(SpannerDBType)
		if err != nil {
			t.Fatalf("stmt() error = %v", err)
		}
		sql := oneLine(stmt.SQL)
		for _, want := range []string{wrappedSquadrons, bareVisits} {
			if !strings.Contains(sql, want) {
				t.Errorf("statement =\n%s\nwant it to contain:\n%s", sql, want)
			}
		}
		if stmt.Params["domain"] != "sector-1" {
			t.Errorf("params = %v, want domain bound to sector-1", stmt.Params)
		}
	})

	t.Run("a request of the whole application", func(t *testing.T) {
		t.Parallel()

		qSet := NewQuerySet(NewMetadata[joinedTallies]())
		qSet.collection = tallyCollection(t)
		qSet.scope = accesstypes.GlobalScope()
		qSet.AddField("ID")
		qSet.SetSortFields([]SortField{{Field: "Visits", Direction: SortAscending}})
		qSet.SetWhereClause(NewIdent[string]("SquadronID", NewPartialQueryClause(), true).Equal("red"))
		stmt, err := qSet.stmt(SpannerDBType)
		if err != nil {
			t.Fatalf("stmt() error = %v", err)
		}
		sql := oneLine(stmt.SQL)
		for _, want := range []string{bareSquadrons, bareVisits} {
			if !strings.Contains(sql, want) {
				t.Errorf("statement =\n%s\nwant it to contain:\n%s", sql, want)
			}
		}
		if strings.Contains(sql, "AS sq") {
			t.Errorf("statement =\n%s\nwant no joined query held to a tenant", sql)
		}
	})
}

// tallyKind is a named text type.
type tallyKind string

// kindsView is a view whose one sort-filter query works out a field of each kind.
type kindsView struct {
	ID    string    `spanner:"Id"    postgres:"Id"`
	Flag  bool      `spanner:"Flag"  postgres:"Flag"`
	Count int64     `spanner:"Count" postgres:"Count"`
	Ratio float64   `spanner:"Ratio" postgres:"Ratio"`
	Kind  tallyKind `spanner:"Kind"  postgres:"Kind"`
	Maybe *string   `spanner:"Maybe" postgres:"Maybe"`
	Tags  []string  `spanner:"Tags"  postgres:"Tags"`
}

// Resource names the resource in grants and routes.
func (kindsView) Resource() accesstypes.Resource {
	return "Kinds"
}

// DefaultConfig is the resource's configuration.
func (kindsView) DefaultConfig() Config {
	return Config{}
}

// Subquery is the view's own query.
func (kindsView) Subquery() (query string, params map[string]any) {
	return "SELECT Id, Flag, Count, Ratio, Kind, Maybe, Tags FROM KindRows", nil
}

// SortFilterQueries names the view's one sort-filter query.
func (kindsView) SortFilterQueries() []SortFilterQuery {
	return []SortFilterQuery{{
		Name: "KindsQuery",
		Query: func() (string, map[string]any) {
			return "SELECT Id, Flag, Count, Ratio, Kind, Maybe, Tags FROM KindFacts", nil
		},
		On:     []accesstypes.Field{"ID"},
		Fields: []accesstypes.Field{"Flag", "Count", "Ratio", "Kind", "Maybe", "Tags"},
	}}
}

// TestSortFilterQueries_emptyValues pins what a joined field reads where its query
// gives no row: the empty value of its Go type, FALSE, 0 or an empty string, and NULL
// for a pointer and a list; and the same statement on PostgreSQL.
func TestSortFilterQueries_emptyValues(t *testing.T) {
	t.Parallel()

	tests := []struct {
		dbType DBType
		want   string
	}{
		{
			dbType: SpannerDBType,
			want: "( SELECT v.`Id` AS `Id`, IFNULL(sfq0.`Flag`, FALSE) AS `Flag`, IFNULL(sfq0.`Count`, 0) AS `Count`, IFNULL(sfq0.`Ratio`, 0) AS `Ratio`, " +
				"IFNULL(sfq0.`Kind`, '') AS `Kind`, sfq0.`Maybe` AS `Maybe`, sfq0.`Tags` AS `Tags` FROM ( SELECT Id, Flag, Count, Ratio, Kind, Maybe, Tags FROM KindRows ) AS v " +
				"LEFT JOIN ( SELECT Id, Flag, Count, Ratio, Kind, Maybe, Tags FROM KindFacts ) AS sfq0 ON sfq0.`Id` = v.`Id` ) AS Kinds",
		},
		{
			dbType: PostgresDBType,
			want: `( SELECT v."Id" AS "Id", COALESCE(sfq0."Flag", FALSE) AS "Flag", COALESCE(sfq0."Count", 0) AS "Count", COALESCE(sfq0."Ratio", 0) AS "Ratio", ` +
				`COALESCE(sfq0."Kind", '') AS "Kind", sfq0."Maybe" AS "Maybe", sfq0."Tags" AS "Tags" FROM ( SELECT Id, Flag, Count, Ratio, Kind, Maybe, Tags FROM KindRows ) AS v ` +
				`LEFT JOIN ( SELECT Id, Flag, Count, Ratio, Kind, Maybe, Tags FROM KindFacts ) AS sfq0 ON sfq0."Id" = v."Id" ) AS Kinds`,
		},
	}
	for _, tt := range tests {
		t.Run(string(tt.dbType), func(t *testing.T) {
			t.Parallel()

			qSet := NewQuerySet(NewMetadata[kindsView]())
			qSet.AddField("ID")
			qSet.SetSortFields([]SortField{{Field: "Count", Direction: SortAscending}})
			stmt, err := qSet.stmt(tt.dbType)
			if err != nil {
				t.Fatalf("stmt() error = %v", err)
			}
			if sql := oneLine(stmt.SQL); !strings.Contains(sql, tt.want) {
				t.Errorf("statement =\n%s\nwant it to read:\n%s", sql, tt.want)
			}
		})
	}
}

// TestSortFilterQueries_postgres pins the statement of a list ordered by the number on
// PostgreSQL: the joined select in that dialect's quoting, COALESCE where Spanner's has
// IFNULL.
func TestSortFilterQueries_postgres(t *testing.T) {
	t.Parallel()

	qSet := decodeLabels(t, joinedTallyDecoder[twoJoined](t, Paging{}), "/?columns=id,note&sort=visits&limit=2", &nameGrantPermissions{}, PostgresDBType)
	stmt, err := qSet.stmt(PostgresDBType)
	if err != nil {
		t.Fatalf("stmt() error = %v", err)
	}
	sql := oneLine(stmt.SQL)
	for _, want := range []string{
		`( SELECT v."Id" AS "Id", v."SectorId" AS "SectorId", v."SquadronId" AS "SquadronId", COALESCE(sfq0."Visits", 0) AS "Visits", v."Note" AS "Note" FROM ( ` + joinedTallyRowsQuery + ` ) AS v LEFT JOIN ( `,
		` ) AS sfq0 ON sfq0."Id" = v."Id" ) AS PassTallies`,
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("statement =\n%s\nwant it to contain:\n%s", sql, want)
		}
	}
}

// The views whose sort-filter queries the decoder refuses, each by one fault.
type (
	// onNoField joins the visits' query on a name that is no field of the view.
	onNoField struct{ twoJoined }
	// onNothing joins the visits' query on no field.
	onNothing struct{ twoJoined }
	// worksOutNothing marks no field for the visits' query.
	worksOutNothing struct{ twoJoined }
	// worksOutNoField marks a name that is no field of the view for the visits' query.
	worksOutNoField struct{ twoJoined }
	// withVisits opens the visits' query with WITH.
	withVisits struct{ twoJoined }
	// underscoreVisits binds two parameters of the visits' query whose names start
	// with an underscore.
	underscoreVisits struct{ twoJoined }
	// unreadableVisits binds a parameter of the visits' query, whose text cannot be
	// read to its end.
	unreadableVisits struct{ twoJoined }
	// visitsWithTable opens the view's own query with a WITH table whose name the
	// visits' query reads.
	visitsWithTable struct{ twoJoined }
	// unreturnedVisits writes a parameter in the visits' query, of the name the view's own
	// query binds, and returns none.
	unreturnedVisits struct{ twoJoined }
)

// visitsQueryWith returns twoJoined's queries with the visits' query changed by edit.
func visitsQueryWith(edit func(*SortFilterQuery)) []SortFilterQuery {
	queries := twoJoined{}.queries()
	edit(&queries[0])

	return queries
}

func (onNoField) queries() []SortFilterQuery {
	return visitsQueryWith(func(q *SortFilterQuery) { q.On = []accesstypes.Field{"PassID"} })
}

func (onNothing) queries() []SortFilterQuery {
	return visitsQueryWith(func(q *SortFilterQuery) { q.On = nil })
}

func (worksOutNothing) queries() []SortFilterQuery {
	return visitsQueryWith(func(q *SortFilterQuery) { q.Fields = nil })
}

func (worksOutNoField) queries() []SortFilterQuery {
	return visitsQueryWith(func(q *SortFilterQuery) { q.Fields = []accesstypes.Field{"Visits", "Hours"} })
}

func (withVisits) queries() []SortFilterQuery {
	return visitsQueryWith(func(q *SortFilterQuery) {
		q.Query = func() (string, map[string]any) {
			return "WITH Counted AS (SELECT PassId, COUNT(*) AS Visits FROM TallyVisits GROUP BY PassId) SELECT PassId AS Id, Visits FROM Counted", nil
		}
	})
}

func (underscoreVisits) queries() []SortFilterQuery {
	return visitsQueryWith(func(q *SortFilterQuery) {
		q.Query = func() (string, map[string]any) {
			return "SELECT PassId AS Id, COUNT(*) AS Visits FROM TallyVisits WHERE Gate != @_since AND Gate != @_gate GROUP BY PassId", map[string]any{"_since": "x", "_gate": "east"}
		}
	})
}

// unreadableVisitsQuery is the visits' query of unreadableVisits, its last quote never
// closed.
const unreadableVisitsQuery = "SELECT PassId AS Id, COUNT(*) AS Visits FROM TallyVisits WHERE Gate != @leftOut AND Gate != 'west GROUP BY PassId"

func (unreadableVisits) queries() []SortFilterQuery {
	return visitsQueryWith(func(q *SortFilterQuery) {
		q.Query = func() (string, map[string]any) {
			return unreadableVisitsQuery, map[string]any{"leftOut": "east"}
		}
	})
}

func (unreturnedVisits) queries() []SortFilterQuery {
	return visitsQueryWith(func(q *SortFilterQuery) {
		q.Query = func() (string, map[string]any) {
			return tallyVisitsQuery, nil
		}
	})
}

func (visitsWithTable) own() (query string, params map[string]any) {
	return "WITH TallyVisits AS (SELECT Id FROM TallyRows) SELECT Id, SectorId, SquadronId, Visits, Note FROM TallyRows WHERE Note != @leftOut", map[string]any{"leftOut": "gray"}
}

// mixedTally is a view that gives both a whole second query and sort-filter queries the
// library joins.
type mixedTally struct {
	ID       string `spanner:"Id"       postgres:"Id"`
	SectorID string `spanner:"SectorId" postgres:"SectorId"`
	Visits   int64  `spanner:"Visits"   postgres:"Visits"`
}

// Resource names the resource in grants and routes.
func (mixedTally) Resource() accesstypes.Resource {
	return "PassTallies"
}

// DefaultConfig is the resource's configuration.
func (mixedTally) DefaultConfig() Config {
	return Config{}
}

// Subquery is the view's own query.
func (mixedTally) Subquery() (query string, params map[string]any) {
	return "SELECT Id, SectorId, Visits FROM TallyRows", nil
}

// SortFilterSubquery is the view's whole second query.
func (mixedTally) SortFilterSubquery() (query string, params map[string]any) {
	return "SELECT Id, SectorId, Visits FROM TallyTotals", nil
}

// SortFilterQueryFields names the fields the view marks for its whole second query.
func (mixedTally) SortFilterQueryFields() []accesstypes.Field {
	return []accesstypes.Field{"Visits"}
}

// SortFilterQueries names the view's sort-filter queries the library joins.
func (mixedTally) SortFilterQueries() []SortFilterQuery {
	return []SortFilterQuery{{
		Name: "VisitsQuery",
		Query: func() (string, map[string]any) {
			return "SELECT PassId AS Id, COUNT(*) AS Visits FROM TallyVisits GROUP BY PassId", nil
		},
		On:     []accesstypes.Field{"ID"},
		Fields: []accesstypes.Field{"Visits"},
	}}
}

// mixedTallyRequest is the mixed view's list request type.
type mixedTallyRequest struct {
	ID       string `json:"id"       index:"true" perm:"-"`
	SectorID string `json:"sectorId" index:"true"`
	Visits   int64  `json:"visits"   index:"true"`
}

// joinedTallyRefusal builds the list decoder of a joined tally view and returns its
// error.
func joinedTallyRefusal[Q joinedTallyQueries](t *testing.T) error {
	t.Helper()

	resSet, err := NewSet[joinedTally[Q], passTallyRequest](accesstypes.List)
	if err != nil {
		t.Fatalf("NewSet() error = %v", err)
	}
	_, err = NewQueryDecoder[joinedTally[Q], passTallyRequest](resSet)

	return err
}

// TestSortFilterQueries_refused pins each refusal of a view's sort-filter queries where
// the list's decoder is built, word for word, and the same refusal from the statement of
// a query set made by hand.
func TestSortFilterQueries_refused(t *testing.T) {
	t.Parallel()

	_, lexErr := viewParamTokens(unreadableVisitsQuery, map[string]any{"leftOut": "east"})
	if lexErr == nil {
		t.Fatalf("viewParamTokens() of the unreadable query error = nil, want the lexer's")
	}
	tests := []struct {
		name    string
		refusal func(t *testing.T) error
		want    string
	}{
		{
			name: "a view that gives both kinds",
			refusal: func(t *testing.T) error {
				t.Helper()

				resSet, err := NewSet[mixedTally, mixedTallyRequest](accesstypes.List)
				if err != nil {
					t.Fatalf("NewSet() error = %v", err)
				}
				_, err = NewQueryDecoder[mixedTally, mixedTallyRequest](resSet)

				return err
			},
			want: "PassTallies mixes the two kinds of sort-filter query, which cannot be mixed. Use one kind or the other.",
		},
		{
			name:    "joined on a name that is no field",
			refusal: joinedTallyRefusal[onNoField],
			want:    "VisitsQuery, a sort-filter query of PassTallies, names PassID, which is not a field of PassTallies. Regenerate the view's file.",
		},
		{
			name:    "joined on no field",
			refusal: joinedTallyRefusal[onNothing],
			want:    "VisitsQuery, a sort-filter query of PassTallies, names no field to join on. Regenerate the view's file.",
		},
		{
			name:    "working out no field",
			refusal: joinedTallyRefusal[worksOutNothing],
			want:    "VisitsQuery, a sort-filter query of PassTallies, names no field it works out. Regenerate the view's file.",
		},
		{
			name:    "working out a name that is no field",
			refusal: joinedTallyRefusal[worksOutNoField],
			want:    "VisitsQuery, a sort-filter query of PassTallies, names Hours, which is not a field of PassTallies. Regenerate the view's file.",
		},
		{
			name:    "opening with WITH",
			refusal: joinedTallyRefusal[withVisits],
			want:    "VisitsQuery, a sort-filter query of PassTallies, cannot start with WITH. Write each WITH table as a subquery.",
		},
		{
			name:    "binding parameters whose names start with an underscore",
			refusal: joinedTallyRefusal[underscoreVisits],
			want:    "VisitsQuery, a sort-filter query of PassTallies, cannot bind the parameter _gate, because its name starts with an underscore. Rename the parameter.",
		},
		{
			name:    "binding a parameter, and its text cannot be read to its end",
			refusal: joinedTallyRefusal[unreadableVisits],
			want:    fmt.Sprintf("VisitsQuery, a sort-filter query of PassTallies, cannot be read to its end (%v). Correct the query.", lexErr),
		},
		{
			name:    "using the name of a WITH table of the view's own query",
			refusal: joinedTallyRefusal[visitsWithTable],
			want:    "VisitsQuery, a sort-filter query of PassTallies, uses the name TallyVisits, which is also a WITH table of the view's own query. Rename the WITH table.",
		},
		{
			name:    "using a parameter its method does not return",
			refusal: joinedTallyRefusal[unreturnedVisits],
			want:    "VisitsQuery, a sort-filter query of PassTallies, uses @leftOut but does not pass it. Return leftOut with the query.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if err := tt.refusal(t); err == nil || errors.Cause(err).Error() != tt.want {
				t.Errorf("NewQueryDecoder() error = %v, want %q", err, tt.want)
			}
		})
	}

	t.Run("binding parameters whose names start with an underscore, from a query set made by hand", func(t *testing.T) {
		t.Parallel()

		const want = "VisitsQuery, a sort-filter query of PassTallies, cannot bind the parameter _gate, because its name starts with an underscore. Rename the parameter."
		qSet := NewQuerySet(NewMetadata[joinedTally[underscoreVisits]]())
		qSet.AddField("ID")
		for _, statement := range []struct {
			kind  string
			build func(DBType) (*Statement, error)
		}{
			{kind: "list", build: qSet.stmt},
			{kind: "count", build: qSet.countStmt},
		} {
			if _, err := statement.build(SpannerDBType); err == nil || errors.Cause(err).Error() != want {
				t.Errorf("the %s's statement error = %v, want %q", statement.kind, err, want)
			}
		}
	})
}

// TestFirstUnreturnedParam pins the parameter a joined query's text names that its method
// does not return: compared exactly, the first in the text, read to the lexer's first
// error; the names the statement gives a value itself, a hint, a text in quotes and a
// comment are none.
func TestFirstUnreturnedParam(t *testing.T) {
	t.Parallel()

	since := map[string]any{"since": "2026-01-01"}
	tests := []struct {
		name     string
		text     string
		params   map[string]any
		want     string
		wantSome bool
	}{
		{
			name:     "a parameter the method does not return",
			text:     "SELECT PassId AS Id FROM TallyVisits WHERE Gate != @since",
			want:     "since",
			wantSome: true,
		},
		{
			name:   "a parameter the method returns",
			text:   "SELECT PassId AS Id FROM TallyVisits WHERE Gate != @since",
			params: since,
		},
		{
			name:     "a parameter of another case than the one the method returns",
			text:     "SELECT PassId AS Id FROM TallyVisits WHERE Gate != @Since",
			params:   since,
			want:     "Since",
			wantSome: true,
		},
		{
			name:     "one parameter returned and one not",
			text:     "SELECT PassId AS Id FROM TallyVisits WHERE Gate != @since AND Day < @until",
			params:   since,
			want:     "until",
			wantSome: true,
		},
		{
			name:     "two parameters not returned, the first in the text named",
			text:     "SELECT PassId AS Id FROM TallyVisits WHERE Day < @until AND Gate != @since",
			want:     "until",
			wantSome: true,
		},
		{
			name: "the names the statement gives a value itself",
			text: "SELECT PassId AS Id FROM TallyVisits WHERE SectorId = @domain AND SectorId IN UNNEST(@domains) AND UserId = @subject AND Day < @now AND Gate != @_c1",
		},
		{
			name: "a hint, a text in quotes and a comment",
			text: "SELECT PassId AS Id FROM TallyVisits@{FORCE_INDEX=VisitsByPass} WHERE Gate != '@since' -- @since\n/* @since */ GROUP BY PassId",
		},
		{
			name:     "a parameter met before the lexer's error",
			text:     "SELECT PassId AS Id FROM TallyVisits WHERE Gate != @since AND Gate != 'west",
			want:     "since",
			wantSome: true,
		},
		{
			name: "a parameter after the lexer's error",
			text: "SELECT PassId AS Id FROM TallyVisits WHERE Gate != 'west AND Day < @until",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, some := firstUnreturnedParam(tt.text, tt.params)
			if got != tt.want || some != tt.wantSome {
				t.Errorf("firstUnreturnedParam() = %q, %v, want %q, %v", got, some, tt.want, tt.wantSome)
			}
		})
	}
}
