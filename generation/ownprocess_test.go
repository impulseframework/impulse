package generation

import (
	"errors"
	"flag"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"
)

// ownProcessVariable is the environment variable that holds the name of the test a
// process was started for.
const ownProcessVariable = "IMPULSE_TEST_OWN_PROCESS"

// ownProcessStartDir is the working directory the test process started in, read when the
// package is initialized, where each process started for one test starts: a test that
// runs one at a time may have moved this process elsewhere by the time another test asks
// for a process of its own.
var ownProcessStartDir, ownProcessStartDirErr = os.Getwd()

// ownProcess gives a test that changes the working directory a process of its own, so
// that it runs beside the package's other tests. The working directory belongs to the
// whole process, so a test that changes it cannot call t.Parallel, and the tests that
// write the identity tree, which the generator writes relative to where the program
// runs, ran one after another on one processor while every other test of the package
// waited for them.
//
// Called first in a top-level test, it reports true in the process started for that
// test, and the test goes on there as it is written. Anywhere else it marks the test
// parallel, runs the test binary again for that one test, fails the test with that
// run's output unless the test passed there, and reports false: the test returns.
//
//	func Test_prepareIdentity(t *testing.T) {
//		if !ownProcess(t) {
//			return
//		}
//		t.Chdir(t.TempDir())
//
// A test that has subtests also carries a nolint comment for tparallel on its func
// line, with the reason beside it. That linter reads the t.Parallel called here as the
// test's own and asks each subtest to call it too. No subtest runs in the process that
// calls it, and in the process started for the test the subtests run one after
// another, in its one working directory.
//
// The go command keeps a passed run and shows it again, marked (cached), while the files
// the test process read are unchanged, and it does not see what a process started here
// reads. After changing a fixture that only such a test loads, run with -count=1.
//
// To step through such a test in a debugger, set IMPULSE_TEST_OWN_PROCESS to the
// test's name: it then runs in the process the debugger started.
func ownProcess(t *testing.T) bool {
	t.Helper()

	name := t.Name()
	if os.Getenv(ownProcessVariable) == name {
		return true
	}
	if strings.Contains(name, "/") {
		t.Fatalf("ownProcess is for a top-level test, and %s is a subtest", name)
	}
	t.Parallel()

	program, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() error = %v", err)
	}
	if ownProcessStartDirErr != nil {
		t.Fatalf("os.Getwd() error = %v", ownProcessStartDirErr)
	}

	// The program is this test binary, run again for one of its own tests, with flags this
	// file writes: nothing from outside the test reaches it.
	// nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command
	cmd := exec.CommandContext(t.Context(), program, ownProcessArgs(t)...)
	cmd.Dir = ownProcessStartDir
	cmd.Env = append(os.Environ(), ownProcessVariable+"="+name)
	out, err := cmd.CombinedOutput()

	switch judgeOwnProcess(name, out, err) {
	case ownProcessPassed:
		if testing.Verbose() {
			t.Logf("%s ran in a process of its own:\n%s", name, out)
		}
	case ownProcessSkipped:
		t.Skipf("%s was skipped in a process of its own:\n%s", name, out)
	case ownProcessDidNotRun:
		t.Fatalf("%s did not run in the process started for it:\n%s", name, out)
	case ownProcessFailed:
		t.Fatalf("%s failed in a process of its own (%v):\n%s", name, err, out)
	}

	return false
}

// ownProcessArgs answers the flags that run the test binary again for t alone: verbose,
// so that the run prints the test's own line, once, in this process's short mode, ending
// ten seconds before this process's own limit would end it (so that a run that hangs
// ends with its goroutines printed), and counting its coverage where this process counts
// its own.
func ownProcessArgs(t *testing.T) []string {
	args := []string{"-test.run=^" + regexp.QuoteMeta(t.Name()) + "$", "-test.v", "-test.count=1"}
	if testing.Short() {
		args = append(args, "-test.short")
	}
	if deadline, ok := t.Deadline(); ok {
		args = append(args, "-test.timeout="+max(time.Until(deadline)-10*time.Second, time.Second).String())
	}
	if coverDir := flag.Lookup("test.gocoverdir"); coverDir != nil && coverDir.Value.String() != "" {
		args = append(args, "-test.gocoverdir="+coverDir.Value.String())
	}

	return args
}

// ownProcessOutcome is what the run of a test in a process of its own came to.
type ownProcessOutcome string

const (
	ownProcessPassed    ownProcessOutcome = "passed"
	ownProcessSkipped   ownProcessOutcome = "skipped"
	ownProcessDidNotRun ownProcessOutcome = "did not run"
	ownProcessFailed    ownProcessOutcome = "failed"
)

// judgeOwnProcess judges the run of the named test in a process of its own by the run's
// error and its output. A run that ended in an error failed, whatever its output holds.
// Otherwise the test passed, or was skipped, when the output holds the test's own line
// saying so; that line begins at the first column, where a subtest's line, indented and
// carrying a slash, never does. An output that holds neither line did not run the test.
func judgeOwnProcess(name string, output []byte, runErr error) ownProcessOutcome {
	if runErr != nil {
		return ownProcessFailed
	}

	passed, skipped := "--- PASS: "+name+" (", "--- SKIP: "+name+" ("
	for line := range strings.Lines(string(output)) {
		switch {
		case strings.HasPrefix(line, passed):
			return ownProcessPassed
		case strings.HasPrefix(line, skipped):
			return ownProcessSkipped
		}
	}

	return ownProcessDidNotRun
}

// Test_judgeOwnProcess pins how the run of a test in a process of its own is judged: a
// run that ended in an error failed, whatever its output holds; one that did not passed
// or was skipped by the test's own line alone, at the line's first column, and did not
// run when its output holds neither line, as when it holds only another test's line, a
// subtest's indented line, or the warning of a run that matched no test.
func Test_judgeOwnProcess(t *testing.T) {
	t.Parallel()

	const name = "Test_prepareIdentity_signUp"
	exited := errors.New("exit status 1")

	tests := []struct {
		name   string
		output string
		runErr error
		want   ownProcessOutcome
	}{
		{
			name:   "the test's own pass line",
			output: "=== RUN   Test_prepareIdentity_signUp\n--- PASS: Test_prepareIdentity_signUp (0.05s)\nPASS\n",
			want:   ownProcessPassed,
		},
		{
			name:   "the test's own skip line",
			output: "=== RUN   Test_prepareIdentity_signUp\n    identity_signup_test.go:74: skipped\n--- SKIP: Test_prepareIdentity_signUp (0.00s)\nPASS\n",
			want:   ownProcessSkipped,
		},
		{
			name:   "neither line",
			output: "=== RUN   Test_prepareIdentity_signUp\nPASS\n",
			want:   ownProcessDidNotRun,
		},
		{
			name:   "an error, with the test's fail line",
			output: "=== RUN   Test_prepareIdentity_signUp\n--- FAIL: Test_prepareIdentity_signUp (0.05s)\nFAIL\n",
			runErr: exited,
			want:   ownProcessFailed,
		},
		{
			name:   "an error, with the test's pass line",
			output: "=== RUN   Test_prepareIdentity_signUp\n--- PASS: Test_prepareIdentity_signUp (0.05s)\nFAIL\n",
			runErr: exited,
			want:   ownProcessFailed,
		},
		{
			name:   "only another test's pass line",
			output: "=== RUN   Test_prepareIdentity_signUpWithTenants\n--- PASS: Test_prepareIdentity_signUpWithTenants (0.05s)\nPASS\n",
			want:   ownProcessDidNotRun,
		},
		{
			name:   "only a subtest's indented line",
			output: "    --- PASS: Test_prepareIdentity_signUp/a_case (0.00s)\nPASS\n",
			want:   ownProcessDidNotRun,
		},
		{
			name:   "a run that matched no test",
			output: "testing: warning: no tests to run\nPASS\n",
			want:   ownProcessDidNotRun,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := judgeOwnProcess(name, []byte(tt.output), tt.runErr); got != tt.want {
				t.Errorf("judgeOwnProcess() = %q, want %q", got, tt.want)
			}
		})
	}
}
