package handoff

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// recordingGit records the git command lines it is given and answers them from a table
// keyed by the command line; a line in fail answers its output with an error, as git does
// when it refuses. A commit's message file is read as the commit runs, into message.
type recordingGit struct {
	answers map[string]string
	fail    map[string]string
	calls   []string
	message string
}

func (f *recordingGit) Run(_ context.Context, _ string, _ []string, name string, args ...string) ([]byte, error) {
	line := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, line)
	if len(args) == 4 && slices.Equal(args[:3], []string{"commit", "-q", "-F"}) {
		data, err := os.ReadFile(args[3])
		if err != nil {
			return nil, fmt.Errorf("os.ReadFile(): %w", err)
		}
		f.message = string(data)
		line = "git commit -q -F <file>"
	}
	if out, ok := f.fail[line]; ok {
		return []byte(out), errors.New("exit status 1")
	}

	return []byte(f.answers[line]), nil
}

// TestRepoCommit commits through a message file: git reads the message from the file, which
// is gone after; a git that refuses answers the sentence that says so, with git's own words,
// and no error, since the change stays staged.
func TestRepoCommit(t *testing.T) {
	t.Parallel()

	const message = "impulse add tenancy\n\nChanged:\n  - annotated the Tenant record @tenant\n"
	tests := []struct {
		name        string
		fail        map[string]string
		wantRefused string
	}{
		{name: "the commit is made"},
		{
			name:        "a hook refuses the commit",
			fail:        map[string]string{"git commit -q -F <file>": "a hook refused the commit\n"},
			wantRefused: "git commit failed (exit status 1): a hook refused the commit.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			git := &recordingGit{fail: tt.fail}
			refused, err := Repo{Root: "/w/beacon", Exec: git}.Commit(t.Context(), message)
			if err != nil {
				t.Fatalf("Commit() error = %v", err)
			}
			if refused != tt.wantRefused {
				t.Errorf("Commit() refused = %q, want %q", refused, tt.wantRefused)
			}
			if git.message != message {
				t.Errorf("the message git read = %q, want %q", git.message, message)
			}
			if len(git.calls) != 1 || !strings.HasPrefix(git.calls[0], "git commit -q -F ") {
				t.Fatalf("git ran %q, want one commit from a message file", git.calls)
			}
			file := strings.TrimPrefix(git.calls[0], "git commit -q -F ")
			if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the message file %s stands after the commit (%v)", file, err)
			}
		})
	}
}

// TestRepoHandoffRef marks the commit a handoff starts from, reads it back, and clears it:
// the ref is set at HEAD, deleted, and read as a commit, a ref that is not there answering
// no commit and no error.
func TestRepoHandoffRef(t *testing.T) {
	t.Parallel()

	const verify = "git rev-parse --verify --quiet refs/impulse/handoff^{commit}"
	tests := []struct {
		name       string
		answers    map[string]string
		fail       map[string]string
		wantCommit string
		wantOK     bool
	}{
		{name: "the ref names a commit", answers: map[string]string{verify: "abc123def4567890\n"}, wantCommit: "abc123def4567890", wantOK: true},
		{name: "no ref", fail: map[string]string{verify: ""}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			git := &recordingGit{answers: tt.answers, fail: tt.fail}
			repo := Repo{Root: "/w/beacon", Exec: git}
			if err := repo.MarkHandoff(t.Context()); err != nil {
				t.Fatalf("MarkHandoff() error = %v", err)
			}
			commit, ok, err := repo.HandoffCommit(t.Context())
			if err != nil {
				t.Fatalf("HandoffCommit() error = %v", err)
			}
			if commit != tt.wantCommit || ok != tt.wantOK {
				t.Errorf("HandoffCommit() = %q, %v, want %q, %v", commit, ok, tt.wantCommit, tt.wantOK)
			}
			if err := repo.ClearHandoff(t.Context()); err != nil {
				t.Fatalf("ClearHandoff() error = %v", err)
			}
			want := []string{"git update-ref refs/impulse/handoff HEAD", verify, "git update-ref -d refs/impulse/handoff"}
			if diff := cmp.Diff(want, git.calls); diff != "" {
				t.Errorf("git commands mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestRepoFromCommit reads a file as a commit holds it, and a path the commit does not hold
// as absent.
func TestRepoFromCommit(t *testing.T) {
	t.Parallel()

	git := &recordingGit{
		answers: map[string]string{"git show abc123:cmd/generate/main.go": "package main\n"},
		fail:    map[string]string{"git show abc123:.golangci.yml": "fatal: path '.golangci.yml' does not exist in 'abc123'"},
	}
	read := Repo{Root: "/w/beacon", Exec: git}.FromCommit(t.Context(), "abc123")
	got, err := read("cmd/generate/main.go")
	if err != nil || string(got) != "package main\n" {
		t.Errorf("read(cmd/generate/main.go) = %q, %v, want the commit's file", got, err)
	}
	if _, err := read(".golangci.yml"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("read(.golangci.yml) error = %v, want os.ErrNotExist", err)
	}
}
