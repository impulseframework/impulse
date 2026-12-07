package transition

import (
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestSeedStatements(t *testing.T) {
	t.Parallel()

	const src = "-- a comment; with a semicolon\nINSERT INTO A (x) VALUES ('a;b', 'it''s;');\n/* a block; comment */ DELETE FROM A WHERE x = 'y';\nUPDATE A SET x = 'z' WHERE TRUE;"
	var got []string
	for _, st := range seedStatements(src) {
		got = append(got, src[st.start:st.end])
	}
	want := []string{
		"-- a comment; with a semicolon\nINSERT INTO A (x) VALUES ('a;b', 'it''s;');\n",
		"/* a block; comment */ DELETE FROM A WHERE x = 'y';\n",
		"UPDATE A SET x = 'z' WHERE TRUE;",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("seedStatements() mismatch (-want +got):\n%s", diff)
	}
}

// TestRemoveFeatureSeedStatements holds the seed's edit to the statements that are the
// flag's, parsed: the one row cut with the empty lines before it however its text runs, a
// statement of several rows left and listed, another flag's row left though its text quotes
// the name, and a file with none of the flag's statements listed.
func TestRemoveFeatureSeedStatements(t *testing.T) {
	t.Parallel()

	const (
		upRel   = "schema/devseed/000002_dev_feature_flags.up.sql"
		downRel = "schema/devseed/000002_dev_feature_flags.down.sql"
		lead    = "-- Development feature flags.\n"
		other   = "\nINSERT INTO FeatureFlags (Name, Description, Enabled, UpdatedAt, UpdatedBy)\n  VALUES ('hyperdrive', 'replaces ''debriefs''; jumps', FALSE, PENDING_COMMIT_TIMESTAMP(), 'Process devseed');\n"
		mine    = "\nINSERT INTO FeatureFlags (Name, Description, Enabled, UpdatedAt, UpdatedBy)\n  VALUES ('debriefs', 'crews; debrief', FALSE, PENDING_COMMIT_TIMESTAMP(), 'Process devseed');\n"
		several = "\nINSERT INTO FeatureFlags (Name, Description, Enabled, UpdatedAt, UpdatedBy)\n  VALUES ('debriefs', '', FALSE, PENDING_COMMIT_TIMESTAMP(), 'Process devseed'),\n  ('logs', '', FALSE, PENDING_COMMIT_TIMESTAMP(), 'Process devseed');\n"
	)
	tests := []struct {
		name        string
		rel, text   string
		want        string
		wantCut     bool
		wantSkipped []string
	}{
		{name: "the flag's row, a semicolon in its text, beside another that quotes its name", rel: upRel, text: lead + mine + other, want: lead + other, wantCut: true},
		{name: "the flag's row in a statement of several", rel: upRel, text: lead + several, want: lead + several, wantSkipped: []string{upRel + ": the debriefs flag's row is one of several in one INSERT, so the statement was left as it is; take the row out of it"}},
		{name: "no row of the flag's", rel: upRel, text: lead + other, want: lead + other, wantSkipped: []string{upRel + ": no statement inserts the debriefs flag; if its row is written another way, take it out"}},
		{name: "no delete of the flag's row", rel: downRel, text: lead + "\nDELETE FROM FeatureFlags WHERE Name = 'hyperdrive';\n", want: lead + "\nDELETE FROM FeatureFlags WHERE Name = 'hyperdrive';\n", wantSkipped: []string{downRel + ": no statement deletes the debriefs flag's row; if its removal is written another way, take it out"}},
		{name: "the flag's delete", rel: downRel, text: lead + "\nDELETE FROM FeatureFlags WHERE Name = 'hyperdrive';\n\nDELETE FROM FeatureFlags WHERE Name = 'debriefs';\n", want: lead + "\nDELETE FROM FeatureFlags WHERE Name = 'hyperdrive';\n", wantCut: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := beacon(t, map[string]string{tt.rel: tt.text})
			var ch Change
			cut, err := RemoveFeature{Name: "debriefs"}.removeStatements(a, tt.rel, &ch)
			if err != nil {
				t.Fatalf("removeStatements() error = %v", err)
			}
			if cut != tt.wantCut {
				t.Errorf("removeStatements() = %v, want %v", cut, tt.wantCut)
			}
			if diff := cmp.Diff(tt.want, read(t, a, tt.rel)); diff != "" {
				t.Errorf("%s mismatch (-want +got):\n%s", tt.rel, diff)
			}
			if !cmp.Equal(tt.wantSkipped, ch.Skipped) {
				t.Errorf("Skipped = %q, want %q", ch.Skipped, tt.wantSkipped)
			}
		})
	}
}

// TestRemoveFeatureNamesTheFileItChanged holds the did line to the seed file a statement was
// cut from where only one was.
func TestRemoveFeatureNamesTheFileItChanged(t *testing.T) {
	t.Parallel()

	files := map[string]string{}
	for rel, text := range featureFiles {
		files[rel] = text
	}
	files["schema/devseed/000002_dev_feature_flags.down.sql"] = featureSeedDownLead
	a := beacon(t, files)
	change, err := RemoveFeature{Name: "debriefs"}.Apply(t.Context(), a, &fakeExec{})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if want := `schema/devseed/000002_dev_feature_flags.up.sql: removed the "debriefs" row; the table's row goes at the next deploy, when MigrateFeatures deletes what the release no longer declares, and its FeatureFlagChanges rows stay as the audit`; !slices.Contains(change.Did, want) {
		t.Errorf("Did = %q, want it to hold %q", change.Did, want)
	}
}

func TestRewriteWebBoundary(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name, text, want string
		wantSkipped      []string
	}{
		{name: "as the tool writes it", text: "module example.com/acme/beacon/web\n\ngo 1.26\n", want: "module example.com/acme/beacon/apps/console/web\n\ngo 1.26\n"},
		{name: "another module path", text: "module example.com/other/web\n\ngo 1.26\n", want: "module example.com/other/web\n\ngo 1.26\n", wantSkipped: []string{"apps/console/web/go.mod: its module line is not example.com/acme/beacon/web, so it was left as it is; name the module example.com/acme/beacon/apps/console/web"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := beacon(t, map[string]string{"apps/console/web/go.mod": tt.text})
			var ch Change
			if err := (Site{}).rewriteWebBoundary(a, "example.com/acme/beacon", "web", "apps/console", &ch); err != nil {
				t.Fatalf("rewriteWebBoundary() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, read(t, a, "apps/console/web/go.mod")); diff != "" {
				t.Errorf("go.mod mismatch (-want +got):\n%s", diff)
			}
			if !cmp.Equal(tt.wantSkipped, ch.Skipped) {
				t.Errorf("Skipped = %q, want %q", ch.Skipped, tt.wantSkipped)
			}
		})
	}
}
