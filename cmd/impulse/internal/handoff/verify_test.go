package handoff

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/check"
)

// fakeGit answers git commands from a table keyed by the command line; a `git show`
// answers from files, so the index and a commit are directories of the test's making.
type fakeGit struct {
	t       *testing.T
	answers map[string]string
	// index holds the files `git show :<path>` returns.
	index map[string]string
	// commits holds, by commit, the files `git show <commit>:<path>` returns.
	commits map[string]map[string]string
}

func (f fakeGit) Run(_ context.Context, _ string, _ []string, name string, args ...string) ([]byte, error) {
	line := name + " " + strings.Join(args, " ")
	if rel, ok := strings.CutPrefix(line, "git show :"); ok {
		content, ok := f.index[rel]
		if !ok {
			return nil, errors.New("fatal: path does not exist in the index")
		}

		return []byte(content), nil
	}
	if spec, ok := strings.CutPrefix(line, "git show "); ok {
		commit, rel, _ := strings.Cut(spec, ":")
		content, ok := f.commits[commit][rel]
		if !ok {
			return nil, errors.New("fatal: path does not exist in the commit")
		}

		return []byte(content), nil
	}
	out, ok := f.answers[line]
	if !ok {
		f.t.Fatalf("unexpected command %q", line)
	}

	return []byte(out), nil
}

// copyFixture copies a fixture application into a temporary directory so a test can edit
// the tree; the index stays what the test says it is.
func copyFixture(t *testing.T, name string) *app.App {
	t.Helper()

	dst := t.TempDir()
	if err := os.CopyFS(dst, os.DirFS(filepath.Join("..", "..", "..", "..", "app", "testdata", name))); err != nil {
		t.Fatalf("copy fixture: %v", err)
	}
	a, err := app.Discover(dst)
	if err != nil {
		t.Fatalf("app.Discover() error = %v", err)
	}

	return a
}

func TestVerify(t *testing.T) {
	t.Parallel()

	program, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "app", "testdata", "flat", flatProgram))
	if err != nil {
		t.Fatal(err)
	}
	eslint, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "app", "testdata", "flat", "web", "console", "eslint.config.js"))
	if err != nil {
		t.Fatal(err)
	}
	index := map[string]string{flatProgram: string(program), "web/console/eslint.config.js": string(eslint)}
	same := map[string]string{"git rev-parse HEAD": "abc123def4567890\n", "git diff --cached --name-only": ""}
	// The commit the handoff started from holds the files; the index the agent's work
	// left holds none of them, so a comparison with it would find every one added.
	commits := map[string]map[string]string{"abc123def4567890": index}
	committed := &Baseline{Head: "abc123def4567890", Committed: true}

	tests := []struct {
		name    string
		edit    func(t *testing.T, a *app.App)
		answers map[string]string
		// fromCommit has the index empty and the files at the baseline's commit.
		fromCommit bool
		base       *Baseline
		want       check.Result
	}{
		{
			name: "nothing moved, no baseline",
			want: check.Result{Name: "guardrails", Status: check.Pass, Summary: "1 generator program(s) and 1 lint configuration(s) unchanged against the index"},
		},
		{
			name:    "nothing moved, with the baseline",
			answers: same,
			base:    &Baseline{Head: "abc123def4567890"},
			want:    check.Result{Name: "guardrails", Status: check.Pass, Summary: "1 generator program(s) and 1 lint configuration(s) unchanged against the index"},
		},
		{
			name: "the lint configuration edited and a Go lint configuration added",
			edit: func(t *testing.T, a *app.App) {
				t.Helper()
				if err := os.WriteFile(a.Abs("web/console/eslint.config.js"), []byte("export default [];\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(a.Abs(GolangciConfig), []byte("version: '2'\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			want: check.Result{Name: "guardrails", Status: check.Fail, Summary: "2 guardrail(s) moved during the handoff", Details: []string{
				GolangciConfig + ": a lint configuration was added",
				"web/console/eslint.config.js: the lint configuration was edited",
			}},
		},
		{
			name: "an option removed from the program",
			edit: func(t *testing.T, a *app.App) {
				t.Helper()
				edited := strings.Replace(string(program), "\t\tgeneration.WithRPC(\"pkg/rpc\"),\n", "", 1)
				if err := os.WriteFile(a.Abs(flatProgram), []byte(edited), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			want: check.Result{Name: "guardrails", Status: check.Fail, Summary: "1 guardrail(s) moved during the handoff", Details: []string{
				flatProgram + `: removed WithRPC("pkg/rpc")`,
			}},
		},
		{
			name:    "the agent committed and staged",
			answers: map[string]string{"git rev-parse HEAD": "fedcba9876543210\n", "git diff --cached --name-only": "pkg/resources/beacons.go\n"},
			base:    &Baseline{Head: "abc123def4567890"},
			want: check.Result{Name: "guardrails", Status: check.Fail, Summary: "2 guardrail(s) moved during the handoff", Details: []string{
				"HEAD moved from abc123def456 to fedcba987654: the agent committed",
				"the staged paths changed: the agent staged its work, so the index no longer holds the tree at the handoff",
			}},
		},
		{
			name:       "the handoff started from a commit, and the agent committed and staged: no finding",
			answers:    map[string]string{"git rev-parse HEAD": "fedcba9876543210\n", "git diff --cached --name-only": "pkg/resources/beacons.go\n"},
			fromCommit: true,
			base:       committed,
			want:       check.Result{Name: "guardrails", Status: check.Pass, Summary: "1 generator program(s) and 1 lint configuration(s) unchanged against the commit the handoff started from"},
		},
		{
			name: "the handoff started from a commit, and an option was removed from the program since",
			edit: func(t *testing.T, a *app.App) {
				t.Helper()
				edited := strings.Replace(string(program), "\t\tgeneration.WithRPC(\"pkg/rpc\"),\n", "", 1)
				if err := os.WriteFile(a.Abs(flatProgram), []byte(edited), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			fromCommit: true,
			base:       committed,
			want: check.Result{Name: "guardrails", Status: check.Fail, Summary: "1 guardrail(s) moved during the handoff", Details: []string{
				flatProgram + `: removed WithRPC("pkg/rpc")`,
			}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := copyFixture(t, "flat")
			if tt.edit != nil {
				tt.edit(t, a)
			}
			git := fakeGit{t: t, answers: tt.answers, index: index}
			if tt.fromCommit {
				git.index, git.commits = nil, commits
			}
			repo := Repo{Root: a.Root, Exec: git}
			got, err := Verify(t.Context(), a, repo, tt.base)
			if err != nil {
				t.Fatalf("Verify() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("Verify() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestRepoDirty(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		status string
		want   []string
	}{
		{name: "clean", status: ""},
		{name: "modified, staged, and untracked, the brief excepted", status: " M pkg/a.go\nA  pkg/b.go\n?? notes.txt\n?? " + File + "\n", want: []string{"pkg/a.go", "pkg/b.go", "notes.txt"}},
		{name: "only the brief", status: "?? " + File + "\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo := Repo{Root: "/w/beacon", Exec: fakeGit{t: t, answers: map[string]string{"git status --porcelain --untracked-files=all": tt.status}}}
			got, err := repo.Dirty(t.Context())
			if err != nil {
				t.Fatalf("Dirty() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("Dirty() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestRepoUnstaged reads the paths the index does not hold: changed in the working tree,
// staged or not, or untracked; a path changed in the index alone is not among them, and
// neither is the brief.
func TestRepoUnstaged(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		status string
		want   []string
	}{
		{name: "clean", status: ""},
		{name: "staged alone", status: "M  go.mod\nA  pkg/b.go\nD  pkg/c.go\nR  pkg/d.go -> pkg/e.go\n?? " + File + "\n"},
		{name: "changes beside the staged ones", status: "M  go.mod\nMM pkg/b.go\n M pkg/a.go\nAD pkg/c.go\n?? notes.txt\n", want: []string{"pkg/b.go", "pkg/a.go", "pkg/c.go", "notes.txt"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo := Repo{Root: "/w/beacon", Exec: fakeGit{t: t, answers: map[string]string{"git status --porcelain --untracked-files=all": tt.status}}}
			got, err := repo.Unstaged(t.Context())
			if err != nil {
				t.Fatalf("Unstaged() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("Unstaged() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestRepoStageAll stages a change with a brief left standing from an earlier handoff,
// in a real repository whose .gitignore does not name the brief: what the change wrote
// is staged and the brief is not, so the next commit never carries it. A brief the
// repository ignores is left out the same way.
func TestRepoStageAll(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		gitignore string
	}{
		{name: "an application whose .gitignore does not name the brief", gitignore: ".envrc\n"},
		{name: "an application that ignores the brief", gitignore: ".envrc\n" + File + "\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			exec := check.OSExec{}
			git := func(args ...string) {
				t.Helper()
				if out, err := exec.Run(t.Context(), root, nil, "git", args...); err != nil {
					t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
				}
			}
			write := func(rel, content string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0o750); err != nil {
					t.Fatalf("os.MkdirAll() error = %v", err)
				}
				if err := os.WriteFile(filepath.Join(root, rel), []byte(content), 0o600); err != nil {
					t.Fatalf("os.WriteFile() error = %v", err)
				}
			}
			git("init", "-q")
			write(".gitignore", tt.gitignore)
			write("go.mod", "module example.com/acme/beacon\n")
			git("add", "-A")
			git("-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-q", "-m", "the application")

			// An earlier handoff left its brief; the next change writes two files.
			write(File, "# Impulse handoff: beacon\n")
			write("go.mod", "module example.com/acme/beacon\n\ngo 1.27\n")
			write("pkg/auth/staff/sso.go", "package staff\n")

			repo := Repo{Root: root, Exec: exec}
			if err := repo.StageAll(t.Context()); err != nil {
				t.Fatalf("StageAll() error = %v", err)
			}
			staged, err := repo.Staged(t.Context())
			if err != nil {
				t.Fatalf("Staged() error = %v", err)
			}
			if diff := cmp.Diff([]string{"go.mod", "pkg/auth/staff/sso.go"}, staged); diff != "" {
				t.Errorf("staged paths mismatch (-want +got):\n%s", diff)
			}
			if _, err := os.Stat(filepath.Join(root, File)); err != nil {
				t.Errorf("the standing brief is gone: %v; StageAll leaves it where it is", err)
			}
		})
	}
}
