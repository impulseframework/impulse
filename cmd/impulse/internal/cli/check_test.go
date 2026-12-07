package cli

import (
	"bytes"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/impulseframework/impulse/cmd/impulse/internal/check"
)

// Test_writeCheckReport holds impulse check's report to what the person asked for: the
// checks named with --only are each written whatever their status, with no count; a run
// of every check writes the checks that failed or warned, then one line that counts them
// all.
func Test_writeCheckReport(t *testing.T) {
	t.Parallel()

	var (
		passed  = check.Result{Name: "options", Status: check.Pass, Summary: "flat layout"}
		passed2 = check.Result{Name: "framework-linkname", Status: check.Pass, Summary: "no directive"}
		skipped = check.Result{Name: "regen", Status: check.Skip, Summary: "--skip-generate"}
		failed  = check.Result{Name: "conditions-proven", Status: check.Fail, Summary: "1 unproven", Details: []string{"pkg/auth/members/roles.json: Update on Customers"}}
		warned  = check.Result{Name: "brand", Status: check.Warn, Summary: "the default palette"}
	)
	var named bytes.Buffer
	check.Report(&named, []check.Result{passed, skipped, failed})

	tests := []struct {
		name    string
		results []check.Result
		named   bool
		want    string
	}{
		{name: "named", results: []check.Result{passed, skipped, failed}, named: true, want: named.String()},
		{
			name:    "not named, a fail and a warn among passes",
			results: []check.Result{passed, failed, passed2, warned, skipped},
			want: "FAIL  conditions-proven  1 unproven\n" +
				"      pkg/auth/members/roles.json: Update on Customers\n" +
				"WARN  brand              the default palette\n" +
				"5 checks: 1 failed, 1 warned, 2 passed, 1 skipped.\n",
		},
		{name: "not named, all passed", results: []check.Result{passed, passed2}, want: "2 checks: 2 passed.\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var buf bytes.Buffer
			writeCheckReport(&buf, tt.results, tt.named)
			if diff := cmp.Diff(tt.want, buf.String()); diff != "" {
				t.Errorf("writeCheckReport() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
