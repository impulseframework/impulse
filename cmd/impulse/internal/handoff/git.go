package handoff

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/go-playground/errors/v5"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/check"
)

// HandoffRef is the ref a handoff marks the commit it started from with, where the tree at
// the handoff is a commit: a verification in a later process compares the agent's work
// with that commit.
const HandoffRef = "refs/impulse/handoff"

// Repo is the application's git repository, which holds the state the agent's work is
// compared against: the commit the handoff started from (HandoffRef), or, where the change
// under review is staged, the index, with HEAD not to move.
type Repo struct {
	Root string
	Exec check.Execer
}

// Check reports whether the root is inside a git work tree.
func (r Repo) Check(ctx context.Context) error {
	if _, err := r.Exec.Run(ctx, r.Root, nil, "git", "rev-parse", "--is-inside-work-tree"); err != nil {
		return errors.Newf("%s is not in a git repository; the agent's work is verified against the commit the handoff started from, or against the index, so the handoff needs one", r.Root)
	}

	return nil
}

// Dirty lists the paths git reports as modified, staged, or untracked, the brief itself
// excepted.
func (r Repo) Dirty(ctx context.Context) ([]string, error) {
	entries, err := r.status(ctx)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, e := range entries {
		paths = append(paths, e.path)
	}

	return paths, nil
}

// Unstaged lists the paths with changes the index does not hold, modified in the working
// tree (staged or not) or untracked, the brief itself excepted. A handoff of the staged
// change refuses them, so the index holds exactly the change under review.
func (r Repo) Unstaged(ctx context.Context) ([]string, error) {
	entries, err := r.status(ctx)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, e := range entries {
		if e.tree != ' ' {
			paths = append(paths, e.path)
		}
	}

	return paths, nil
}

// statusEntry is one line of git status --porcelain: the index column (the path against
// HEAD in the index), the tree column (the working tree against the index; both '?' for
// an untracked path), and the path.
type statusEntry struct {
	index byte
	tree  byte
	path  string
}

// status reads git status --porcelain with untracked files listed one by one, the brief
// itself left out.
func (r Repo) status(ctx context.Context) ([]statusEntry, error) {
	out, err := r.Exec.Run(ctx, r.Root, nil, "git", "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return nil, errors.Wrap(err, "git status")
	}
	var entries []statusEntry
	for line := range strings.Lines(string(out)) {
		line = strings.TrimRight(line, "\n")
		if len(line) < 4 {
			continue
		}
		p := line[3:]
		if p == File {
			continue
		}
		entries = append(entries, statusEntry{index: line[0], tree: line[1], path: p})
	}

	return entries, nil
}

// Head returns the commit HEAD names.
func (r Repo) Head(ctx context.Context) (string, error) {
	out, err := r.Exec.Run(ctx, r.Root, nil, "git", "rev-parse", "HEAD")
	if err != nil {
		return "", errors.Wrap(err, "git rev-parse HEAD")
	}

	return strings.TrimSpace(string(out)), nil
}

// Staged lists the paths with staged changes.
func (r Repo) Staged(ctx context.Context) ([]string, error) {
	out, err := r.Exec.Run(ctx, r.Root, nil, "git", "diff", "--cached", "--name-only")
	if err != nil {
		return nil, errors.Wrap(err, "git diff --cached")
	}

	return strings.Fields(string(out)), nil
}

// StageAll stages every change in the tree, so the index holds the tree at the handoff.
// The brief is left out whether or not the application ignores it: it is transient, and
// one left standing from an earlier handoff is never staged with the next change, nor
// committed with an upgrade's step.
func (r Repo) StageAll(ctx context.Context) error {
	if _, err := r.Exec.Run(ctx, r.Root, nil, "git", StageAllArgs()...); err != nil {
		return errors.Wrap(err, "git add -A")
	}

	return nil
}

// StageAllArgs are git's arguments for StageAll: every change of the repository (:/),
// a brief excepted wherever one stands. The exception is a pattern and not the brief's
// path, since git add refuses a path that is named to it and ignored, which the brief
// is in an application rendered since the skeleton ignored it.
func StageAllArgs() []string {
	return []string{"add", "-A", "--", ":/", ":(exclude,glob)**/" + File}
}

// FromIndex reads files as the index holds them: the tree at the handoff, when the
// agent has staged nothing. A path not in the index reads as absent.
func (r Repo) FromIndex(ctx context.Context) Reader {
	return func(rel string) ([]byte, error) {
		out, err := r.Exec.Run(ctx, r.Root, nil, "git", "show", ":"+rel)
		if err != nil {
			return nil, os.ErrNotExist
		}

		return out, nil
	}
}

// FromCommit reads files as the commit holds them: the tree at the handoff, when the
// handoff started from that commit. A path not in the commit reads as absent.
func (r Repo) FromCommit(ctx context.Context, commit string) Reader {
	return func(rel string) ([]byte, error) {
		out, err := r.Exec.Run(ctx, r.Root, nil, "git", "show", commit+":"+rel)
		if err != nil {
			return nil, os.ErrNotExist
		}

		return out, nil
	}
}

// MarkHandoff points HandoffRef at HEAD: the handoff starts from that commit.
func (r Repo) MarkHandoff(ctx context.Context) error {
	if _, err := r.Exec.Run(ctx, r.Root, nil, "git", "update-ref", HandoffRef, "HEAD"); err != nil {
		return errors.Wrap(err, "git update-ref")
	}

	return nil
}

// ClearHandoff removes HandoffRef, so no verification compares with the commit an earlier
// handoff started from. A ref that is not there is no error.
func (r Repo) ClearHandoff(ctx context.Context) error {
	if _, err := r.Exec.Run(ctx, r.Root, nil, "git", "update-ref", "-d", HandoffRef); err != nil {
		return errors.Wrap(err, "git update-ref -d")
	}

	return nil
}

// HandoffCommit reads the commit HandoffRef names: the commit the handoff standing in the
// tree started from. It answers ok false where there is no such ref.
func (r Repo) HandoffCommit(ctx context.Context) (commit string, ok bool, err error) {
	// A ref that is not there fails the command, and is no error.
	out, missing := r.Exec.Run(ctx, r.Root, nil, "git", "rev-parse", "--verify", "--quiet", HandoffRef+"^{commit}")
	commit = strings.TrimSpace(string(out))
	if missing == nil && commit != "" {
		return commit, true, nil
	}

	return "", false, nil
}

// Commit commits what is staged under the message, which is written to a file outside the
// application (an argument holds 128 kB at most, and the account of several changes runs to
// tens of kilobytes) and removed after. It returns the sentence that says git refused (a
// hook, an identity git lacks), which leaves the change staged and is no error; "" where
// the commit was made. Each caller says after it what the refusal leaves.
func (r Repo) Commit(ctx context.Context, message string) (refused string, err error) {
	file, err := os.CreateTemp("", "impulse-commit-message-")
	if err != nil {
		return "", errors.Wrap(err, "os.CreateTemp()")
	}
	if _, err := file.WriteString(message); err != nil {
		_ = file.Close()

		return "", errors.Wrap(err, "os.File.WriteString()")
	}
	if err := file.Close(); err != nil {
		return "", errors.Wrap(err, "os.File.Close()")
	}
	if out, err := r.Exec.Run(ctx, r.Root, nil, "git", "commit", "-q", "-F", file.Name()); err != nil {
		refused = fmt.Sprintf("git commit failed (%v): %s.", errors.Cause(err), strings.TrimSpace(string(out)))
	}
	if err := os.Remove(file.Name()); err != nil {
		return "", errors.Wrap(err, "os.Remove()")
	}

	return refused, nil
}

// For builds the repository helper for an application.
func For(a *app.App, exec check.Execer) Repo {
	return Repo{Root: a.Root, Exec: exec}
}
