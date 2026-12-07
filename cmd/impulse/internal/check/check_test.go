package check

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/impulseframework/impulse/app"
)

// fixture discovers one of the app package's fixture applications.
func fixture(t *testing.T, name string) *app.App {
	t.Helper()

	a, err := app.Discover(filepath.Join("..", "..", "..", "..", "app", "testdata", name))
	if err != nil {
		t.Fatalf("app.Discover(%s) error = %v", name, err)
	}

	return a
}

// fixtureCopy copies a fixture application into a temporary directory and discovers it,
// for checks that modify files under --fix.
func fixtureCopy(t *testing.T, name string) *app.App {
	t.Helper()

	dst := t.TempDir()
	if err := os.CopyFS(dst, os.DirFS(filepath.Join("..", "..", "..", "..", "app", "testdata", name))); err != nil {
		t.Fatalf("copy fixture: %v", err)
	}

	a, err := app.Discover(dst)
	if err != nil {
		t.Fatalf("app.Discover(copy of %s) error = %v", name, err)
	}

	return a
}

// fakeExec answers commands from a table keyed by the command line.
type fakeExec struct {
	t       *testing.T
	answers map[string]fakeAnswer
	calls   []string
	envs    [][]string
}

type fakeAnswer struct {
	out string
	err error
	// run, when set, stands in for the command's side effects on the tree.
	run func()
}

func (f *fakeExec) Run(_ context.Context, _ string, extraEnv []string, name string, args ...string) ([]byte, error) {
	line := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, line)
	f.envs = append(f.envs, extraEnv)
	a, ok := f.answers[line]
	if !ok {
		f.t.Fatalf("unexpected command %q", line)
	}
	if a.run != nil {
		a.run()
	}

	return []byte(a.out), a.err
}

func TestSelect(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		only    []string
		want    []string
		wantErr string
	}{
		{name: "all", want: []string{
			"generator-program", "options", "tenancy-wired", "no-delete-cascade", "outlet-wired", "outlet-shape", "sites-wired", "web-wired", "login-pages", "login-held", "maintenance-switch", "session-tables", "migrations-reader", "auths-wired", "roles-file", "super-administrators", "persona-cast", "directory-admission", "first-administrator", "tenant-accounts", "second-factor", "change-signal", "conditions-proven", "skipauth", "emulator-version", "prettier-ignore", "eslint-ignore",
			"resource-styles", "package-manager", "registry-pins", "web-pins", "test-runner", "installable", "brand", "ci-workflow",
			"paging", "rpc-execute", "constant-annotations", "feature-flags", "change-history", "delete-tokens", "sites-generators", "env-template", "env-reads", "file-store", "secret-holders", "pins",
			"framework-modules", "framework-linkname", "gofmt", "prettier", "gowork-off", "shipped-programs", "regen",
		}},
		{name: "subset keeps run order", only: []string{regen{}.Name(), pins{}.Name()}, want: []string{pins{}.Name(), regen{}.Name()}},
		{name: "unknown", only: []string{"nope"}, wantErr: `unknown check "nope"`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			checks, err := Select(tt.only)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Select() error = %v, want %q", err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("Select() error = %v", err)
			}
			var names []string
			for _, c := range checks {
				names = append(names, c.Name())
				if c.Describe() == "" {
					t.Errorf("%s has no description", c.Name())
				}
			}
			if diff := cmp.Diff(tt.want, names); diff != "" {
				t.Errorf("Select() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestReportAndFailed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		results    []Result
		wantFailed bool
		wantOut    string
	}{
		{
			name:       "pass and skip",
			results:    []Result{pass("a", "fine"), skip("longer", "nothing to do")},
			wantFailed: false,
			wantOut:    "PASS  a       fine\nSKIP  longer  nothing to do\n",
		},
		{
			name:       "fail with details",
			results:    []Result{warn("w", "hmm", "d1"), fail("f", "bad", "d2", "d3")},
			wantFailed: true,
			wantOut:    "WARN  w  hmm\n      d1\nFAIL  f  bad\n      d2\n      d3\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var buf bytes.Buffer
			Report(&buf, tt.results)
			if diff := cmp.Diff(tt.wantOut, buf.String()); diff != "" {
				t.Errorf("Report() mismatch (-want +got):\n%s", diff)
			}
			if got := Failed(tt.results); got != tt.wantFailed {
				t.Errorf("Failed() = %v, want %v", got, tt.wantFailed)
			}
		})
	}
}

// TestReportProblems writes only the results that failed or warned, each as Report
// writes it, with the name column as wide as the longest name among them.
func TestReportProblems(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		results []Result
		wantOut string
	}{
		{name: "no results"},
		{name: "a pass and a skip", results: []Result{pass("a", "fine"), skip("longer", "nothing to do")}},
		{
			name: "a warn and a fail among a pass and a skip with longer names",
			results: []Result{
				pass("a-long-passing-name", "fine"),
				warn("w", "hmm", "d1"),
				skip("a-long-skipped-name", "nothing to do"),
				fail("fail", "bad", "d2", "d3"),
			},
			wantOut: "WARN  w     hmm\n      d1\nFAIL  fail  bad\n      d2\n      d3\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var buf bytes.Buffer
			ReportProblems(&buf, tt.results)
			if diff := cmp.Diff(tt.wantOut, buf.String()); diff != "" {
				t.Errorf("ReportProblems() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestSummary counts every result in one line: the number of checks, then each status
// that is not zero, in the order failed, warned, passed, skipped.
func TestSummary(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		results []Result
		want    string
	}{
		{
			name:    "all four statuses",
			results: []Result{skip("s1", ""), pass("p1", ""), fail("f1", ""), warn("w1", ""), pass("p2", ""), fail("f2", ""), skip("s2", "")},
			want:    "7 checks: 2 failed, 1 warned, 2 passed, 2 skipped.",
		},
		{name: "passes alone", results: []Result{pass("p1", ""), pass("p2", ""), pass("p3", "")}, want: "3 checks: 3 passed."},
		{name: "one result", results: []Result{pass("p1", "")}, want: "1 check: 1 passed."},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if diff := cmp.Diff(tt.want, Summary(tt.results)); diff != "" {
				t.Errorf("Summary() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestOutputLines(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		out  string
		keep int
		want []string
	}{
		{name: "empty", out: "", keep: 3, want: nil},
		{name: "short", out: "a\nb\n", keep: 3, want: []string{"a", "b"}},
		{name: "trimmed to tail", out: "a\nb\nc\nd\n", keep: 2, want: []string{"... 2 earlier lines omitted", "c", "d"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if diff := cmp.Diff(tt.want, outputLines([]byte(tt.out), tt.keep)); diff != "" {
				t.Errorf("outputLines() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestParseReport reads a report back as Report wrote it: each result line with its
// details, the notes a command writes beside the report passed over, a detail before any
// result passed over, text that is no report reading as nothing, and a report Report wrote
// reading back as the results it was written from.
func TestParseReport(t *testing.T) {
	t.Parallel()

	roundTrip := []Result{
		{Name: pins{}.Name(), Status: Pass, Summary: "3 framework pin(s) are released versions"},
		{Name: conditionsProven{}.Name(), Status: Fail, Summary: "2 unproven", Details: []string{"pkg/auth/staff: Mission.Read over tenant", "pkg/auth/staff: Sortie.Write over tenant"}},
	}
	var written bytes.Buffer
	Report(&written, roundTrip)
	tests := []struct {
		name string
		out  string
		want []Result
	}{
		{
			name: "a run's report with details and a note between",
			out:  "running GOWORK=off go build ./...\nPASS  pins         3 framework pin(s) are released versions\nFAIL  paging       1 offset\n      pkg/x.go:3: Offset\n      pkg/y.go:9: SetOffset\nrunning go generate ./...\nWARN  ci-workflow  differs\nSKIP  regen        --skip-generate\n",
			want: []Result{
				{Name: pins{}.Name(), Status: Pass, Summary: "3 framework pin(s) are released versions"},
				{Name: paging{}.Name(), Status: Fail, Summary: "1 offset", Details: []string{"pkg/x.go:3: Offset", "pkg/y.go:9: SetOffset"}},
				{Name: ciWorkflow{}.Name(), Status: Warn, Summary: "differs"},
				{Name: regen{}.Name(), Status: Skip, Summary: "--skip-generate"},
			},
		},
		{name: "a detail before any result is passed over", out: "      stray\nPASS  pins  ok\n", want: []Result{{Name: pins{}.Name(), Status: Pass, Summary: "ok"}}},
		{name: "no report", out: "impulse: no go.mod at /x\n"},
		{name: "what Report wrote", out: written.String(), want: roundTrip},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if diff := cmp.Diff(tt.want, ParseReport([]byte(tt.out))); diff != "" {
				t.Errorf("ParseReport() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
