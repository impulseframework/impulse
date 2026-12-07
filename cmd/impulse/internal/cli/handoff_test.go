package cli

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/go-playground/errors/v5"
	"github.com/google/go-cmp/cmp"

	"github.com/impulseframework/impulse/cmd/impulse/internal/check"
	"github.com/impulseframework/impulse/cmd/impulse/internal/handoff"
)

// handoffExec answers git from a table keyed by the command line, and anything else with
// nothing, since the checks are injected; a git show or a git rev-parse --verify the table
// does not answer fails, as git does for a path or a ref that is not there. It records
// every command line in calls.
type handoffExec struct {
	answers map[string]string
	calls   *[]string
}

func (f handoffExec) Run(_ context.Context, _ string, _ []string, name string, args ...string) ([]byte, error) {
	line := name + " " + strings.Join(args, " ")
	if f.calls != nil {
		*f.calls = append(*f.calls, line)
	}
	out, ok := f.answers[line]
	if !ok && (strings.HasPrefix(line, "git show ") || strings.HasPrefix(line, "git rev-parse --verify ")) {
		return nil, errors.New("exit status 128")
	}

	return []byte(out), nil
}

// TestHandoff runs the command on a tree of the test's making: a dirty tree is refused,
// a clean one starts the handoff from its commit (the brief has the agent commit its own
// work, and the commit is marked), with --staged the staged change is accepted, the mark
// cleared, and the brief lists its paths with the change and meaning given, a change
// beside the staged ones is refused, --change needs --staged, a clean check hands off
// nothing, and of the check's results only those that failed or warned are printed.
// --verify compares with the marked commit where there is one, saying whether the work is
// committed, and with the index where there is none.
func TestHandoff(t *testing.T) {
	t.Parallel()

	failing := []check.Result{{Name: "paging", Status: check.Fail, Summary: "1 offset", Details: []string{"pkg/x.go:3: Offset"}}}
	passing := []check.Result{{Name: "pins", Status: check.Pass, Summary: "ok"}}
	mixed := []check.Result{
		{Name: "pins", Status: check.Pass, Summary: "ok"},
		{Name: "brand", Status: check.Warn, Summary: "the default palette"},
		{Name: "paging", Status: check.Fail, Summary: "1 offset", Details: []string{"pkg/x.go:3: Offset"}},
	}
	markerChange := "`impulse upgrade (recipe marker, step 2)` made these changes and staged them:\n\n- moved the marker to its new form\n"
	const (
		mark          = "git update-ref refs/impulse/handoff HEAD"
		cleared       = "git update-ref -d refs/impulse/handoff"
		marked        = "git rev-parse --verify --quiet refs/impulse/handoff^{commit}"
		lint          = "version: '2'\n"
		cleanTreeRule = ". The working tree was clean when this brief was written. When the check is clean, and not before, commit your work as one commit of its own"
	)
	tests := []struct {
		name  string
		flags handoffFlags
		// status answers git status --porcelain; staged answers git diff --cached; answers
		// answers anything else, and lint is the tree's .golangci.yml where there is one.
		status  string
		staged  string
		answers map[string]string
		lint    string
		// standing writes a brief before the command runs; verified are the check's results
		// after an agent returns, where they differ from results.
		standing bool
		results  []check.Result
		verified []check.Result
		// wantOut are fragments of the output in order, wantNoOut fragments it must not
		// hold; wantBrief whether the brief exists after, wantInBrief a fragment of it;
		// wantCalls the git command lines run, in order among themselves; wantErr the error.
		wantOut     []string
		wantNoOut   []string
		wantBrief   bool
		wantInBrief string
		wantCalls   []string
		wantNoCall  string
		wantErr     string
	}{
		{
			name:    "a dirty tree is refused without --staged",
			status:  "M  go.mod\n M pkg/a.go\n?? " + handoff.File + "\n",
			results: failing,
			wantErr: "the working tree is not clean (go.mod, pkg/a.go): commit or stash first, so the agent's work is exactly its own",
		},
		{
			name:        "a clean tree: the brief says the tool changed nothing",
			results:     failing,
			wantOut:     []string{"FAIL  paging  1 offset", "Wrote the brief to .impulse-handoff.md: 1 obligation(s) under 1 failing check(s)."},
			wantBrief:   true,
			wantInBrief: "## What changed\n\nNothing was changed by the tool. `impulse check` found the obligations below in the tree as it is.\n\n## The failing checks",
		},
		{
			name:        "a clean tree: the handoff starts from its commit, which is marked, and the agent commits its work",
			results:     failing,
			wantOut:     []string{"Runs the agent on the brief, which commits its work when the check is clean; or read the brief, do the work yourself and commit it."},
			wantBrief:   true,
			wantInBrief: cleanTreeRule,
			wantCalls:   []string{mark},
		},
		{
			name:        "the staged change: the mark an earlier handoff left is cleared, and the agent stages and commits nothing",
			flags:       handoffFlags{staged: true},
			status:      "M  go.mod\n",
			staged:      "go.mod\n",
			answers:     map[string]string{marked: "abc123def4567890\n"},
			results:     failing,
			wantOut:     []string{"Runs the agent on the brief, or read the brief and do the work yourself."},
			wantBrief:   true,
			wantInBrief: ". Do not stage or commit.",
			wantCalls:   []string{cleared},
		},
		{
			name:  "--verify with the mark compares with its commit: the head one commit on, the work committed",
			flags: handoffFlags{verify: true},
			// The index holds another configuration: a comparison with it would fail.
			answers:   map[string]string{marked: "abc123def4567890\n", "git rev-parse HEAD": "fedcba9876543210\n", "git show abc123def4567890:.golangci.yml": lint, "git show :.golangci.yml": "version: '1'\n"},
			lint:      lint,
			results:   passing,
			wantOut:   []string{"Clean, and nothing is left uncommitted. Review the commits and open the pull request."},
			wantCalls: []string{marked, "git show abc123def4567890:.golangci.yml", "git status --porcelain --untracked-files=all", cleared},
		},
		{
			name:       "--verify with the mark at the head and nothing changed: the brief stays and its work is said to be still to do",
			flags:      handoffFlags{verify: true},
			answers:    map[string]string{marked: "abc123def4567890\n", "git rev-parse HEAD": "abc123def4567890\n", "git show abc123def4567890:.golangci.yml": lint},
			lint:       lint,
			standing:   true,
			results:    passing,
			wantOut:    []string{"Nothing has changed since the handoff began: the check is clean, and what the brief lists for you under \"What changed\" is still to do. .impulse-handoff.md stays in place. Do that work, or remove the brief yourself if none of it is wanted, and verify again."},
			wantNoOut:  []string{"Clean"},
			wantBrief:  true,
			wantNoCall: cleared,
			wantErr:    "exit",
		},
		{
			name:    "--verify with the mark at the head: paths left uncommitted",
			flags:   handoffFlags{verify: true},
			status:  " M pkg/a.go\n?? pkg/b.go\n",
			answers: map[string]string{marked: "abc123def4567890\n", "git rev-parse HEAD": "abc123def4567890\n", "git show abc123def4567890:.golangci.yml": lint},
			lint:    lint,
			results: passing,
			wantOut: []string{"Clean. 2 path(s) are not committed: commit them in a commit of their own (an agent's with a subject that begins `impulse handoff (agent): `), then open the pull request."},
		},
		{
			name:  "--verify without the mark compares with the index",
			flags: handoffFlags{verify: true},
			// The commit holds another configuration: a comparison with it would fail.
			answers:   map[string]string{"git show :.golangci.yml": lint},
			lint:      lint,
			results:   passing,
			wantOut:   []string{"Clean. Review the diff and open the pull request."},
			wantNoOut: []string{"committed"},
			wantCalls: []string{marked, "git show :.golangci.yml"},
		},
		{
			name:    "--verify with the mark, and the lint configuration edited since its commit",
			flags:   handoffFlags{verify: true},
			answers: map[string]string{marked: "abc123def4567890\n", "git show abc123def4567890:.golangci.yml": "version: '1'\n", "git show :.golangci.yml": lint},
			lint:    lint,
			results: passing,
			wantOut: []string{"FAIL  guardrails  1 guardrail(s) moved during the handoff", ".golangci.yml: the lint configuration was edited", "The handoff is not clean."},
			wantErr: "exit",
		},
		{
			name:        "the staged change is accepted, and the brief lists its paths with the change and its meaning",
			flags:       handoffFlags{staged: true, changes: []string{markerChange}, meanings: []string{"The marker names the form the step expects."}},
			status:      "M  go.mod\nA  pkg/marker.txt\n?? " + handoff.File + "\n",
			staged:      "go.mod\npkg/marker.txt\n",
			results:     failing,
			wantOut:     []string{"FAIL  paging  1 offset", "Wrote the brief to .impulse-handoff.md: 1 obligation(s) under 1 failing check(s).", "impulse handoff --verify"},
			wantBrief:   true,
			wantInBrief: "## What changed\n\n" + markerChange + "\nThe change under review is staged in the index, 2 path(s):\n\n- go.mod\n- pkg/marker.txt\n\n## What it means\n\nThe marker names the form the step expects.\n\n## The failing checks",
		},
		{
			name:        "the staged change alone, with nothing said about it: the brief lists its paths",
			flags:       handoffFlags{staged: true},
			status:      "M  go.mod\n",
			staged:      "go.mod\n",
			results:     failing,
			wantBrief:   true,
			wantInBrief: "## What changed\n\nThe change under review is staged in the index, 1 path(s):\n\n- go.mod\n\n## The failing checks",
		},
		{
			name:    "a change beside the staged ones is refused",
			flags:   handoffFlags{staged: true},
			status:  "M  go.mod\nMM pkg/b.go\n M pkg/a.go\n?? notes.txt\n",
			results: failing,
			wantErr: "the working tree has changes beside the staged ones (pkg/b.go, pkg/a.go, notes.txt): stage or stash them, so the index holds exactly the change under review and the agent's work is exactly its own",
		},
		{
			name:    "--change without --staged is refused",
			flags:   handoffFlags{changes: []string{"x"}},
			wantErr: "--change and --meaning describe the change staged in the index: pass --staged with them",
		},
		{
			name:      "a clean check with --staged hands off nothing",
			flags:     handoffFlags{staged: true},
			status:    "M  go.mod\n",
			staged:    "go.mod\n",
			results:   passing,
			wantOut:   []string{"Nothing to hand off: the check is clean."},
			wantNoOut: []string{"PASS  pins  ok"},
		},
		{
			name:      "an agent that returns having changed nothing is not reported as verified",
			flags:     handoffFlags{transitionFlags: transitionFlags{agent: true}},
			answers:   map[string]string{"git rev-parse HEAD": "abc123def4567890\n"},
			results:   failing,
			verified:  passing,
			wantOut:   []string{"The agent returned. Verifying.", "Nothing has changed since the handoff began"},
			wantNoOut: []string{"Clean"},
			wantBrief: true,
			wantErr:   "exit",
		},
		{
			name:      "a warned check beside a failing one and a passing one: the warned and the failed are printed",
			results:   mixed,
			wantOut:   []string{"WARN  brand   the default palette", "FAIL  paging  1 offset", "      pkg/x.go:3: Offset", "Wrote the brief"},
			wantNoOut: []string{"PASS"},
			wantBrief: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/acme/beacon\n\ngo 1.26\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if tt.lint != "" {
				if err := os.WriteFile(filepath.Join(root, handoff.GolangciConfig), []byte(tt.lint), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			answers := map[string]string{
				"git status --porcelain --untracked-files=all": tt.status,
				"git diff --cached --name-only":                tt.staged,
			}
			for line, out := range tt.answers {
				answers[line] = out
			}
			if tt.standing {
				if err := os.WriteFile(filepath.Join(root, handoff.File), []byte("# brief\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			var calls []string
			exec := handoffExec{answers: answers, calls: &calls}
			var out, errOut strings.Builder
			ran := 0
			h := &handoffer{
				exec: exec,
				checks: func(context.Context, *check.Env) []check.Result {
					ran++
					if ran > 1 && tt.verified != nil {
						return tt.verified
					}

					return tt.results
				},
				out: &out, err: &errOut,
			}
			f := tt.flags
			f.appDir, f.agentCommand = root, handoff.DefaultCommand
			if f.agent {
				// An agent that changes nothing: true takes the arguments and exits clean.
				f.agentCommand = "true"
			}
			err := h.run(t.Context(), &f)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("run() error = %v, want %q; output:\n%s", err, tt.wantErr, out.String())
				}
			} else if err != nil {
				t.Fatalf("run() error = %v; output:\n%s", err, out.String())
			}
			containsInOrder(t, out.String(), tt.wantOut)
			for _, fragment := range tt.wantNoOut {
				if strings.Contains(out.String(), fragment) {
					t.Errorf("output holds %q; output:\n%s", fragment, out.String())
				}
			}
			brief, err := os.ReadFile(filepath.Join(root, handoff.File))
			if (err == nil) != tt.wantBrief {
				t.Errorf("brief present = %v, want %v", err == nil, tt.wantBrief)
			}
			if tt.wantInBrief != "" && !strings.Contains(string(brief), tt.wantInBrief) {
				t.Errorf("brief lacks %q:\n%s", tt.wantInBrief, brief)
			}
			if tt.wantNoCall != "" && slices.Contains(calls, tt.wantNoCall) {
				t.Errorf("git ran %q:\n%s", tt.wantNoCall, strings.Join(calls, "\n"))
			}
			at := 0
			for _, want := range tt.wantCalls {
				i := slices.Index(calls[at:], want)
				if i < 0 {
					t.Fatalf("git did not run %q after the commands before it; it ran:\n%s", want, strings.Join(calls, "\n"))
				}
				at += i + 1
			}
		})
	}
}

func TestHandoffReport(t *testing.T) {
	t.Parallel()

	results := []check.Result{
		{Name: "options", Status: check.Pass, Summary: "flat layout"},
		{Name: "tenancy-wired", Status: check.Fail, Summary: "2 problems", Details: []string{"a", "b"}},
		{Name: "outlet-wired", Status: check.Fail, Summary: "go generate failed"},
		{Name: "pins", Status: check.Warn, Summary: "1 pin", Details: []string{"x"}},
	}
	tests := []struct {
		name   string
		report handoffReport
		want   string
	}{
		{
			name:   "plain",
			report: handoffReport{results: results, agent: &handoff.Agent{Command: "claude"}},
			want: `
Wrote the brief to .impulse-handoff.md: 3 obligation(s) under 2 failing check(s).

Next steps
  1. claude -p --permission-mode default --allowedTools Read,Edit,Write,MultiEdit,Glob,Grep,Bash(go:*),Bash(gofmt:*),Bash(impulse:*),Bash(golangci-lint-v2:*),Bash(bun:*),Bash(bunx:*),Bash(npm:*),Bash(npx:*),Bash(git status:*),Bash(git diff:*),Bash(git add:*),Bash(git commit:*) < .impulse-handoff.md
     Runs the agent on the brief, or read the brief and do the work yourself.
  2. impulse handoff --verify
     Re-runs the check and compares the generator programs and lint configuration against the index.
`,
		},
		{
			name:   "styled",
			report: handoffReport{results: results[:2], agent: &handoff.Agent{}, styled: true},
			want: "\nWrote the brief to .impulse-handoff.md: 2 obligation(s) under 1 failing check(s).\n" +
				"\n\x1b[1mNext steps\x1b[0m\n" +
				"  \x1b[1m1.\x1b[0m claude -p --permission-mode default --allowedTools Read,Edit,Write,MultiEdit,Glob,Grep,Bash(go:*),Bash(gofmt:*),Bash(impulse:*),Bash(golangci-lint-v2:*),Bash(bun:*),Bash(bunx:*),Bash(npm:*),Bash(npx:*),Bash(git status:*),Bash(git diff:*),Bash(git add:*),Bash(git commit:*) < .impulse-handoff.md\n" +
				"     Runs the agent on the brief, or read the brief and do the work yourself.\n" +
				"  \x1b[1m2.\x1b[0m impulse handoff --verify\n" +
				"     Re-runs the check and compares the generator programs and lint configuration against the index.\n",
		},
		{
			name:   "the command committed its change: the commit is said, and the agent commits its work",
			report: handoffReport{results: results[:2], agent: &handoff.Agent{}, agentCommits: true, committed: "impulse add tenancy"},
			want: "\nCommitted what the command changed: impulse add tenancy.\n" +
				"Wrote the brief to .impulse-handoff.md: 2 obligation(s) under 1 failing check(s).\n" +
				"\nNext steps\n" +
				"  1. " + (&handoff.Agent{}).CommandLine() + "\n" +
				"     Runs the agent on the brief, which commits its work when the check is clean; or read the brief, do the work yourself and commit it.\n" +
				"  2. impulse handoff --verify\n" +
				"     Re-runs the check and compares the generator programs and lint configuration against the commit the handoff started from.\n",
		},
		{
			name:   "git refused the command's commit: the refusal stands on a line of its own",
			report: handoffReport{results: results[:2], agent: &handoff.Agent{}, refused: "git commit failed (exit status 1): a hook refused the commit. The change is staged: commit it yourself."},
			want: "\ngit commit failed (exit status 1): a hook refused the commit. The change is staged: commit it yourself.\n" +
				"Wrote the brief to .impulse-handoff.md: 2 obligation(s) under 1 failing check(s).\n" +
				"\nNext steps\n" +
				"  1. " + (&handoff.Agent{}).CommandLine() + "\n" +
				"     Runs the agent on the brief, or read the brief and do the work yourself.\n" +
				"  2. impulse handoff --verify\n" +
				"     Re-runs the check and compares the generator programs and lint configuration against the index.\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var sb strings.Builder
			tt.report.write(&sb)
			if diff := cmp.Diff(tt.want, sb.String()); diff != "" {
				t.Errorf("write() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
