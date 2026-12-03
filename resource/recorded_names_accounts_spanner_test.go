package resource

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"cloud.google.com/go/spanner"
	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse/accesstypes"
)

// The accounts of the kept names tests: two sailors whose charts are their own.
const (
	sailorA = "sailor-a"
	sailorB = "sailor-b"
)

// namedChart is a row of a table whose rows each belong to one account: a chart of no
// harbor, which names the sailor it belongs to, known by its title.
type namedChart struct {
	ID       string  `spanner:"Id"`
	SailorID *string `spanner:"SailorId"`
	Title    *string `spanner:"Title"`
}

func (namedChart) Resource() accesstypes.Resource {
	return "Charts"
}

func (namedChart) Config() Config {
	return Config{}
}

// namedPassage is a harbor's tracked row that points at a chart, whose name it keeps with
// the account the chart belongs to (AccountColumn), and at a ship, whose name it keeps
// alone.
type namedPassage struct {
	ID       string  `spanner:"Id"`
	HarborID string  `spanner:"HarborId"`
	ChartID  *string `spanner:"ChartId"`
	ShipID   *string `spanner:"ShipId"`
}

func (namedPassage) Resource() accesstypes.Resource {
	return "Passages"
}

func (namedPassage) Config() Config {
	return Config{}.SetTrackChanges(true)
}

func (namedPassage) TenantBinding() TenantBinding {
	return TenantBinding{Field: "HarborID"}
}

func (namedPassage) RecordedNames() []NameField {
	return []NameField{
		{Key: "ChartID", Resource: "Charts", Tag: "title", Table: "Charts", KeyColumn: "Id", NameColumn: "Title", AccountColumn: "SailorId"},
		{Key: "ShipID", Resource: "Ships", Tag: "name", Table: "Ships", KeyColumn: "Id", NameColumn: "Name"},
	}
}

// unownedPassage is the same row described with no account column: its records keep the
// names and no account, as a record written before a chart said whose it was.
type unownedPassage struct {
	ID       string  `spanner:"Id"`
	HarborID string  `spanner:"HarborId"`
	ChartID  *string `spanner:"ChartId"`
	ShipID   *string `spanner:"ShipId"`
}

func (unownedPassage) Resource() accesstypes.Resource {
	return "Passages"
}

func (unownedPassage) Config() Config {
	return Config{}.SetTrackChanges(true)
}

func (unownedPassage) TenantBinding() TenantBinding {
	return TenantBinding{Field: "HarborID"}
}

func (unownedPassage) RecordedNames() []NameField {
	return []NameField{
		{Key: "ChartID", Resource: "Charts", Tag: "title", Table: "Charts", KeyColumn: "Id", NameColumn: "Title"},
		{Key: "ShipID", Resource: "Ships", Tag: "name", Table: "Ships", KeyColumn: "Id", NameColumn: "Name"},
	}
}

// plainPassage is the same row, which keeps no names: the write as it is with no name to
// keep.
type plainPassage struct {
	ID       string  `spanner:"Id"`
	HarborID string  `spanner:"HarborId"`
	ChartID  *string `spanner:"ChartId"`
	ShipID   *string `spanner:"ShipId"`
}

func (plainPassage) Resource() accesstypes.Resource {
	return "Passages"
}

func (plainPassage) Config() Config {
	return Config{}.SetTrackChanges(true)
}

func (plainPassage) TenantBinding() TenantBinding {
	return TenantBinding{Field: "HarborID"}
}

// chartsDatabase is the recorded names fixture with the charts: sailor A's, sailor B's,
// and one that names no sailor.
func chartsDatabase(t *testing.T, name string) *spanner.Client {
	t.Helper()

	db := namesDatabase(t, name)
	chart := func(id string, sailor, title any) *spanner.Mutation {
		return spanner.InsertMap("Charts", map[string]any{"Id": id, "SailorId": sailor, "Title": title})
	}
	seedChangeRows(t, db,
		chart("chart-a", sailorA, "North chart"),
		chart("chart-b", sailorB, "South chart"),
		chart("chart-none", nil, "Open chart"),
		chart("chart-renamed", sailorA, "Old chart"),
	)

	return db
}

// passage builds a patch of one passage of R, each field but the harbor a pointer.
func passage[R Resourcer](patchType PatchType, id string, fields map[accesstypes.Field]any) *PatchSet[R] {
	return changePatch[R](patchType, id, pointed(fields))
}

// owned is a field's entry in a change record that keeps the names and the accounts beside
// its values.
func owned(oldV, newV any, oldName, newName, oldAccount, newAccount string) DiffElem {
	return DiffElem{Old: oldV, New: newV, OldName: oldName, NewName: newName, OldNameAccount: oldAccount, NewNameAccount: newAccount}
}

// passageChangeSets reads past the library the change sets of one passage, oldest first.
func passageChangeSets(t *testing.T, db *spanner.Client, id string) []map[accesstypes.Field]DiffElem {
	t.Helper()

	changeSets := []map[accesstypes.Field]DiffElem{}
	for _, record := range changeRecords(t, db, "Passages", id) {
		changeSets = append(changeSets, record.ChangeSet)
	}

	return changeSets
}

// storedEntryKeys reads past the library the keys of one field's entry in each change set
// of one passage, oldest first, as the JSON column holds them: nil for a change set that
// holds no entry of the field.
func storedEntryKeys(t *testing.T, db *spanner.Client, id string, field accesstypes.Field) [][]string {
	t.Helper()

	var keys [][]string
	stmt := spanner.Statement{
		SQL:    "SELECT TO_JSON_STRING(ChangeSet) FROM DataChangeEvents WHERE TableName = 'Passages' AND RowId = @id ORDER BY EventTime, Sequence",
		Params: map[string]any{"id": id},
	}
	if err := db.Single().Query(t.Context(), stmt).Do(func(row *spanner.Row) error {
		var text string
		if err := row.Column(0, &text); err != nil {
			return fmt.Errorf("spanner.Row.Column(): %w", err)
		}
		var entries map[accesstypes.Field]map[string]json.RawMessage
		if err := json.Unmarshal([]byte(text), &entries); err != nil {
			return fmt.Errorf("json.Unmarshal(): %w", err)
		}
		var held []string
		for key := range entries[field] {
			held = append(held, key)
		}
		slices.Sort(held)
		keys = append(keys, held)

		return nil
	}); err != nil {
		t.Fatalf("reading the stored change sets: %v", err)
	}

	return keys
}

// TestRecordedNames_spannerAccounts pins, through the library's own writes on the
// emulator, the account a change record keeps beside the name of a row of a table whose
// rows each belong to one account (NameField.AccountColumn): a create, an update from one
// sailor's chart to another's and a delete keep each side's account beside its name; a
// chart that names no sailor keeps its name and no account; the ship of the same record
// keeps its name and no account, its stored entry holding no key more; a chart created
// earlier in the transaction gives its name and its account with no statement, and none
// where its patch wrote no sailor; a chart renamed earlier in the transaction gives the new
// name and the stored account, by one statement; a chart that is not there gives neither.
func TestRecordedNames_spannerAccounts(t *testing.T) {
	t.Parallel()

	db := chartsDatabase(t, "recorded-names-accounts")
	client := NewSpannerClient(db)

	applyEach(t, client,
		passage[namedPassage](CreatePatchType, "p-life", map[accesstypes.Field]any{"HarborID": namedHarborNorth, "ChartID": "chart-a", "ShipID": "ship-1"}),
		passage[namedPassage](UpdatePatchType, "p-life", map[accesstypes.Field]any{"ChartID": "chart-b"}),
		passage[namedPassage](UpdatePatchType, "p-life", map[accesstypes.Field]any{"ChartID": "chart-none"}),
		passage[namedPassage](DeletePatchType, "p-life", nil),
	)
	want := []map[accesstypes.Field]DiffElem{
		{"HarborID": {New: namedHarborNorth}, "ChartID": owned(nil, "chart-a", "", "North chart", "", sailorA), "ShipID": named(nil, "ship-1", "", "Endeavor")},
		{"ChartID": owned("chart-a", "chart-b", "North chart", "South chart", sailorA, sailorB)},
		{"ChartID": owned("chart-b", "chart-none", "South chart", "Open chart", sailorB, "")},
		{"ID": {Old: "p-life"}, "HarborID": {Old: namedHarborNorth}, "ChartID": owned("chart-none", nil, "Open chart", "", "", ""), "ShipID": named("ship-1", nil, "Endeavor", "")},
	}
	if diff := cmp.Diff(want, passageChangeSets(t, db, "p-life")); diff != "" {
		t.Errorf("change sets mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([][]string{{"New", "NewName", "Old"}, nil, nil, {"New", "Old", "OldName"}}, storedEntryKeys(t, db, "p-life", "ShipID")); diff != "" {
		t.Errorf("the ship's stored entries hold keys (-want +got):\n%s", diff)
	}

	t.Run("a chart created earlier in the transaction: its name and account, with no statement", func(t *testing.T) {
		t.Parallel()

		counted, statements := statementCountingClient(t, db)
		chart := func(id string, fields map[accesstypes.Field]any) changeWrite {
			return changePatch[namedChart](CreatePatchType, id, pointed(fields))
		}
		plain := countStatements(t, counted, statements,
			chart("chart-c-plain", map[accesstypes.Field]any{"SailorID": "sailor-c", "Title": "Fresh chart"}),
			chart("chart-d-plain", map[accesstypes.Field]any{"Title": "Blank chart"}),
			passage[plainPassage](CreatePatchType, "p-fresh-plain", map[accesstypes.Field]any{"HarborID": namedHarborNorth, "ChartID": "chart-c-plain"}),
			passage[plainPassage](CreatePatchType, "p-blank-plain", map[accesstypes.Field]any{"HarborID": namedHarborNorth, "ChartID": "chart-d-plain"}),
		)
		kept := countStatements(t, counted, statements,
			chart("chart-c", map[accesstypes.Field]any{"SailorID": "sailor-c", "Title": "Fresh chart"}),
			chart("chart-d", map[accesstypes.Field]any{"Title": "Blank chart"}),
			passage[namedPassage](CreatePatchType, "p-fresh", map[accesstypes.Field]any{"HarborID": namedHarborNorth, "ChartID": "chart-c"}),
			passage[namedPassage](CreatePatchType, "p-blank", map[accesstypes.Field]any{"HarborID": namedHarborNorth, "ChartID": "chart-d"}),
		)
		if kept != plain {
			t.Errorf("statements = %d, want %d, the count of the same writes that keep no names", kept, plain)
		}
		if diff := cmp.Diff(owned(nil, "chart-c", "", "Fresh chart", "", "sailor-c"), passageChangeSets(t, db, "p-fresh")[0]["ChartID"]); diff != "" {
			t.Errorf("the entry of the fresh chart mismatch (-want +got):\n%s", diff)
		}
		if diff := cmp.Diff(owned(nil, "chart-d", "", "Blank chart", "", ""), passageChangeSets(t, db, "p-blank")[0]["ChartID"]); diff != "" {
			t.Errorf("the entry of the chart created with no sailor mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("a chart renamed earlier in the transaction: the new name and the stored account, by one statement", func(t *testing.T) {
		t.Parallel()

		// The writes that keep no names leave the chart stored as "Plain chart", so the
		// statement, which reads the stored row, would read another title than the one the
		// kept writes give it.
		counted, statements := statementCountingClient(t, db)
		plain := countStatements(t, counted, statements,
			changePatch[namedChart](UpdatePatchType, "chart-renamed", pointed(map[accesstypes.Field]any{"Title": "Plain chart"})),
			passage[plainPassage](CreatePatchType, "p-renamed-plain", map[accesstypes.Field]any{"HarborID": namedHarborNorth, "ChartID": "chart-renamed"}),
		)
		kept := countStatements(t, counted, statements,
			changePatch[namedChart](UpdatePatchType, "chart-renamed", pointed(map[accesstypes.Field]any{"Title": "New chart"})),
			passage[namedPassage](CreatePatchType, "p-renamed", map[accesstypes.Field]any{"HarborID": namedHarborNorth, "ChartID": "chart-renamed"}),
		)
		if kept != plain+1 {
			t.Errorf("statements = %d, want %d, one more than the same writes that keep no names", kept, plain+1)
		}
		if diff := cmp.Diff(owned(nil, "chart-renamed", "", "New chart", "", sailorA), passageChangeSets(t, db, "p-renamed")[0]["ChartID"]); diff != "" {
			t.Errorf("the entry of the renamed chart mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("a chart that is not there: neither", func(t *testing.T) {
		t.Parallel()

		applyEach(t, client, passage[namedPassage](CreatePatchType, "p-gone", map[accesstypes.Field]any{"HarborID": namedHarborNorth, "ChartID": "chart-gone"}))
		if diff := cmp.Diff(owned(nil, "chart-gone", "", "", "", ""), passageChangeSets(t, db, "p-gone")[0]["ChartID"]); diff != "" {
			t.Errorf("the entry of a chart that is not there mismatch (-want +got):\n%s", diff)
		}
	})
}

// passageRead is a passage's read type, as a generated one is written: the key asks no
// grant.
type passageRead struct {
	ID       string  `json:"id"       perm:"-"`
	HarborID string  `json:"harborId"`
	ChartID  *string `json:"chartId"`
	ShipID   *string `json:"shipId"`
}

// passageFields are the grants on every field of a passage.
var passageFields = []accesstypes.Resource{"Passages", "Passages.harborId", "Passages.chartId", "Passages.shipId"}

// passageHistory reads the north harbor's history of one passage through perms.
func passageHistory(t *testing.T, client Client, perms UserPermissions, id string) *ChangeHistoryPage {
	t.Helper()

	decoder := MustNewQueryDecoder[namedPassage, passageRead](nil, accesstypes.Read)
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/"+id, http.NoBody)
	history, err := decoder.DecodeChangeHistory(request, perms, accesstypes.DomainScope(namedHarborNorth))
	if err != nil {
		t.Fatalf("DecodeChangeHistory() error = %v", err)
	}
	history.QuerySet().SetKey("ID", id)
	page, err := history.Read(t.Context(), client)
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}

	return page
}

// chartReader is a reader of a passage's history: the person (who, nil for the fake's
// fixed user) and their List decision on the charts' title, under the condition given, or
// granted with none, or denied where neither is given.
func chartReader(who *accesstypes.User, condition string, granted bool) *fakeUserPermissions {
	perms := &fakeUserPermissions{granted: map[accesstypes.Permission][]accesstypes.Resource{accesstypes.Read: passageFields}, user: who}
	switch {
	case granted:
		perms.granted[accesstypes.List] = []accesstypes.Resource{"Charts.title"}
	case condition != "":
		perms.conditions = map[accesstypes.Resource]string{"Charts.title": condition}
	}

	return perms
}

// TestRecordedNames_spannerAccountHistory pins, through DecodeChangeHistory and Read on the
// emulator, who reads the names a passage's change records kept of the charts it pointed
// at, one sailor's, then another's, then one that names no sailor: a reader granted List
// on the charts' title outright reads every name; a sailor whose grant holds the condition
// every account holds its own rows under, alone or as one alternative, reads the names of
// their own charts and the ids of the rest, on each side alone, still after the chart is
// deleted; a reader whose grant holds that condition only inside a conjunction, or does not
// hold it, or who is denied, reads none; so does a sailor reading records that kept no
// account. The grant is asked in the global scope, in the one Check that scope has, and the
// page answered holds no key that carries an account.
func TestRecordedNames_spannerAccountHistory(t *testing.T) {
	t.Parallel()

	db := chartsDatabase(t, "recorded-names-account-history")
	client := NewSpannerClient(db)
	applyEach(t, client,
		passage[namedPassage](CreatePatchType, "p-history", map[accesstypes.Field]any{"HarborID": namedHarborNorth, "ChartID": "chart-a"}),
		passage[namedPassage](UpdatePatchType, "p-history", map[accesstypes.Field]any{"ChartID": "chart-b"}),
		passage[namedPassage](UpdatePatchType, "p-history", map[accesstypes.Field]any{"ChartID": "chart-none"}),
		passage[unownedPassage](CreatePatchType, "p-unowned", map[accesstypes.Field]any{"HarborID": namedHarborNorth, "ChartID": "chart-a"}),
	)
	a, b := accesstypes.User(sailorA), accesstypes.User(sailorB)
	const own = "held_account = subject"

	tests := []struct {
		name   string
		perms  *fakeUserPermissions
		record string
		want   []map[string]string
	}{
		{
			name: "granted List on the charts' title outright: every name", perms: chartReader(&a, "", true), record: "p-history",
			want: []map[string]string{{"harborId": "/", "chartId": "/North chart"}, {"chartId": "North chart/South chart"}, {"chartId": "South chart/Open chart"}},
		},
		{
			name: "sailor A under the every-account condition: A's chart's name", perms: chartReader(&a, own, false), record: "p-history",
			want: []map[string]string{{"harborId": "/", "chartId": "/North chart"}, {"chartId": "North chart/"}, {"chartId": "/"}},
		},
		{
			name: "sailor B under the every-account condition: B's chart's name", perms: chartReader(&b, own, false), record: "p-history",
			want: []map[string]string{{"harborId": "/", "chartId": "/"}, {"chartId": "/South chart"}, {"chartId": "South chart/"}},
		},
		{
			name: "sailor A under the condition as one alternative: as A", perms: chartReader(&a, own+" OR region = 'west'", false), record: "p-history",
			want: []map[string]string{{"harborId": "/", "chartId": "/North chart"}, {"chartId": "North chart/"}, {"chartId": "/"}},
		},
		{
			name: "sailor A under another condition: none", perms: chartReader(&a, "region = 'west'", false), record: "p-history",
			want: []map[string]string{{"harborId": "/", "chartId": "/"}, {"chartId": "/"}, {"chartId": "/"}},
		},
		{
			name: "sailor A under the condition inside a conjunction: none", perms: chartReader(&a, own+" AND region = 'west'", false), record: "p-history",
			want: []map[string]string{{"harborId": "/", "chartId": "/"}, {"chartId": "/"}, {"chartId": "/"}},
		},
		{
			name: "sailor A denied: none", perms: chartReader(&a, "", false), record: "p-history",
			want: []map[string]string{{"harborId": "/", "chartId": "/"}, {"chartId": "/"}, {"chartId": "/"}},
		},
		{
			name: "sailor A over records that kept no account: none", perms: chartReader(&a, own, false), record: "p-unowned",
			want: []map[string]string{{"harborId": "/", "chartId": "/"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			page := passageHistory(t, client, tt.perms, tt.record)
			if diff := cmp.Diff(tt.want, historyNames(page)); diff != "" {
				t.Errorf("names mismatch (-want +got):\n%s", diff)
			}
		})
	}

	t.Run("the grant is asked in the global scope, in its one Check, and the page holds no account", func(t *testing.T) {
		t.Parallel()

		perms := chartReader(&a, own, false)
		page := passageHistory(t, client, perms, "p-history")
		var asked []string
		for i, resources := range perms.gotResources {
			if slices.Contains(resources, "Charts.title") {
				asked = append(asked, perms.gotScopes[i].String())
			}
		}
		if diff := cmp.Diff([]string{accesstypes.GlobalScope().String()}, asked); diff != "" {
			t.Errorf("the Checks that asked the charts' title, by scope (-want +got):\n%s", diff)
		}
		answered, err := json.Marshal(page)
		if err != nil {
			t.Fatalf("json.Marshal() error = %v", err)
		}
		if strings.Contains(strings.ToLower(string(answered)), "account") {
			t.Errorf("the page answered holds a key that carries an account: %s", answered)
		}
	})
}

// TestRecordedNames_spannerAccountHistoryAfterDelete pins that a sailor still reads the
// name of their own chart in a passage's history once the chart is deleted past the
// library: the record kept the account beside the name.
func TestRecordedNames_spannerAccountHistoryAfterDelete(t *testing.T) {
	t.Parallel()

	db := chartsDatabase(t, "recorded-names-account-deleted")
	client := NewSpannerClient(db)
	applyEach(t, client, passage[namedPassage](CreatePatchType, "p-deleted", map[accesstypes.Field]any{"HarborID": namedHarborNorth, "ChartID": "chart-a"}))
	if _, err := db.Apply(t.Context(), []*spanner.Mutation{spanner.Delete("Charts", spanner.Key{"chart-a"})}); err != nil {
		t.Fatalf("deleting the chart: %v", err)
	}
	a := accesstypes.User(sailorA)
	page := passageHistory(t, client, chartReader(&a, "held_account = subject", false), "p-deleted")
	if diff := cmp.Diff([]map[string]string{{"harborId": "/", "chartId": "/North chart"}}, historyNames(page)); diff != "" {
		t.Errorf("names after the chart is deleted mismatch (-want +got):\n%s", diff)
	}
}
