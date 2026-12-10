package treetest

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
)

// sample is a file of the sample tree: its path, bytes and bits.
type sample struct {
	path string
	data string
	perm os.FileMode
}

// sampleFiles are the sample tree's files: a file, a script, a private file, a file
// everyone may write (bits a umask takes away) and one in nested directories.
var sampleFiles = []sample{
	{path: "README.md", data: "# harbor\n", perm: 0o644},
	{path: "scripts/run.sh", data: "#!/bin/sh\necho run\n", perm: 0o755},
	{path: "secret.txt", data: "keep out\n", perm: 0o600},
	{path: "shared.txt", data: "anyone\n", perm: 0o666},
	{path: "pkg/app/deep/main.go", data: "package deep\n", perm: 0o644},
}

// sampleDirs are the sample tree's directories, each with its bits: an empty one and the
// nested ones the files are in, one with bits of its own.
var sampleDirs = []sample{
	{path: "empty", perm: 0o755},
	{path: "scripts", perm: 0o755},
	{path: "pkg", perm: 0o755},
	{path: "pkg/app", perm: 0o700},
	{path: "pkg/app/deep", perm: 0o755},
}

// makeSample writes the sample tree under dir: the files, nested directories, an empty
// directory, a directory with bits of its own and a symbolic link, each with the bits
// set whatever the umask.
func makeSample(t *testing.T, dir string) {
	t.Helper()

	for _, d := range sampleDirs {
		if err := os.MkdirAll(filepath.Join(dir, filepath.FromSlash(d.path)), 0o750); err != nil {
			t.Fatalf("os.MkdirAll() error = %v", err)
		}
	}
	for _, f := range sampleFiles {
		p := filepath.Join(dir, filepath.FromSlash(f.path))
		if err := os.WriteFile(p, []byte(f.data), f.perm); err != nil {
			t.Fatalf("os.WriteFile() error = %v", err)
		}
		if err := os.Chmod(p, f.perm); err != nil {
			t.Fatalf("os.Chmod() error = %v", err)
		}
	}
	for _, d := range slices.Backward(sampleDirs) {
		if err := os.Chmod(filepath.Join(dir, filepath.FromSlash(d.path)), d.perm); err != nil {
			t.Fatalf("os.Chmod() error = %v", err)
		}
	}
	if err := os.Symlink("README.md", filepath.Join(dir, "LINK.md")); err != nil {
		t.Fatalf("os.Symlink() error = %v", err)
	}
}

// read is Read, failing the test on an error.
func read(t *testing.T, dir string) *Tree {
	t.Helper()

	tree, err := Read(dir)
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}

	return tree
}

func TestTree_writeGivesTheTreeBack(t *testing.T) {
	t.Parallel()

	src := t.TempDir()
	makeSample(t, src)
	first := read(t, src)

	dst := filepath.Join(t.TempDir(), "copy")
	if err := first.Write(dst); err != nil {
		t.Fatalf("Tree.Write() error = %v", err)
	}
	second := read(t, dst)

	if diff := first.Differences(second); len(diff) != 0 {
		t.Errorf("Differences(the copy) = %q, want none", diff)
	}
	if diff := second.Differences(first); len(diff) != 0 {
		t.Errorf("the copy's Differences(the original) = %q, want none", diff)
	}
	for _, f := range sampleFiles {
		p := filepath.Join(dst, filepath.FromSlash(f.path))
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("os.ReadFile() error = %v", err)
		}
		if string(data) != f.data {
			t.Errorf("%s holds %q, want %q", f.path, data, f.data)
		}
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("os.Stat() error = %v", err)
		}
		if info.Mode().Perm() != f.perm {
			t.Errorf("%s has bits %04o, want %04o", f.path, info.Mode().Perm(), f.perm)
		}
	}
	for _, d := range sampleDirs {
		info, err := os.Stat(filepath.Join(dst, filepath.FromSlash(d.path)))
		if err != nil {
			t.Fatalf("os.Stat() error = %v", err)
		}
		if !info.IsDir() || info.Mode().Perm() != d.perm {
			t.Errorf("%s is %v, want a directory with bits %04o", d.path, info.Mode(), d.perm)
		}
	}
	if target, err := os.Readlink(filepath.Join(dst, "LINK.md")); err != nil || target != "README.md" {
		t.Errorf("os.Readlink(LINK.md) = %q, %v, want README.md", target, err)
	}
}

func TestTree_writeWantsANewOrEmptyDirectory(t *testing.T) {
	t.Parallel()

	src := t.TempDir()
	makeSample(t, src)
	tree := read(t, src)

	t.Run("a directory that does not exist", func(t *testing.T) {
		t.Parallel()

		if err := tree.Write(filepath.Join(t.TempDir(), "new", "app")); err != nil {
			t.Errorf("Tree.Write() error = %v, want none", err)
		}
	})
	t.Run("an empty directory", func(t *testing.T) {
		t.Parallel()

		if err := tree.Write(t.TempDir()); err != nil {
			t.Errorf("Tree.Write() error = %v, want none", err)
		}
	})
	t.Run("a directory holding a file", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module x\n"), 0o644); err != nil {
			t.Fatalf("os.WriteFile() error = %v", err)
		}
		err := tree.Write(dir)
		want := fmt.Sprintf("%s is not empty: a tree is written into a directory that does not exist or is empty", dir)
		if err == nil || err.Error() != want {
			t.Errorf("Tree.Write() error = %v, want %q", err, want)
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("os.ReadDir() error = %v", err)
		}
		if len(entries) != 1 || entries[0].Name() != "go.mod" {
			t.Errorf("the directory holds %v after the refusal, want go.mod alone", entries)
		}
	})
}

func TestTree_Differences(t *testing.T) {
	t.Parallel()

	src := t.TempDir()
	makeSample(t, src)
	original := read(t, src)

	tests := []struct {
		name   string
		change func(t *testing.T, dir string)
		want   []string
	}{
		{
			name: "a changed byte",
			change: func(t *testing.T, dir string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# harbog\n"), 0o644); err != nil {
					t.Fatalf("os.WriteFile() error = %v", err)
				}
			},
			want: []string{"README.md: the contents differ"},
		},
		{
			name: "changed bits",
			change: func(t *testing.T, dir string) {
				t.Helper()
				if err := os.Chmod(filepath.Join(dir, "scripts", "run.sh"), 0o644); err != nil {
					t.Fatalf("os.Chmod() error = %v", err)
				}
			},
			want: []string{"scripts/run.sh: permission bits 0755 in the first tree, 0644 in the second"},
		},
		{
			name: "a path only in the first tree",
			change: func(t *testing.T, dir string) {
				t.Helper()
				if err := os.Remove(filepath.Join(dir, "secret.txt")); err != nil {
					t.Fatalf("os.Remove() error = %v", err)
				}
			},
			want: []string{"secret.txt: only in the first tree"},
		},
		{
			name: "a path only in the second tree",
			change: func(t *testing.T, dir string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, "empty", "added.txt"), nil, 0o644); err != nil {
					t.Fatalf("os.WriteFile() error = %v", err)
				}
			},
			want: []string{"empty/added.txt: only in the second tree"},
		},
		{
			name: "a file where the other has a directory",
			change: func(t *testing.T, dir string) {
				t.Helper()
				if err := os.Remove(filepath.Join(dir, "empty")); err != nil {
					t.Fatalf("os.Remove() error = %v", err)
				}
				if err := os.WriteFile(filepath.Join(dir, "empty"), nil, 0o644); err != nil {
					t.Fatalf("os.WriteFile() error = %v", err)
				}
			},
			want: []string{"empty: a directory in the first tree, a file in the second"},
		},
		{
			name: "a link that points elsewhere",
			change: func(t *testing.T, dir string) {
				t.Helper()
				if err := os.Remove(filepath.Join(dir, "LINK.md")); err != nil {
					t.Fatalf("os.Remove() error = %v", err)
				}
				if err := os.Symlink("secret.txt", filepath.Join(dir, "LINK.md")); err != nil {
					t.Fatalf("os.Symlink() error = %v", err)
				}
			},
			want: []string{"LINK.md: the link points to README.md in the first tree, to secret.txt in the second"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := filepath.Join(t.TempDir(), "changed")
			if err := original.Write(dir); err != nil {
				t.Fatalf("Tree.Write() error = %v", err)
			}
			tt.change(t, dir)
			if got := original.Differences(read(t, dir)); !slices.Equal(got, tt.want) {
				t.Errorf("Differences() = %q, want %q", got, tt.want)
			}
		})
	}
}

// buildTwoFiles is a build that counts its calls and writes two files into dir, which it
// makes, as a rendering does.
func buildTwoFiles(calls *atomic.Int64) func(dir string) error {
	return func(dir string) error {
		calls.Add(1)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return fmt.Errorf("os.MkdirAll(): %w", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/acme/harbor\n"), 0o644); err != nil {
			return fmt.Errorf("os.WriteFile(): %w", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o644); err != nil {
			return fmt.Errorf("os.WriteFile(): %w", err)
		}

		return nil
	}
}

func TestCache_Fill(t *testing.T) {
	t.Parallel()

	t.Run("twenty at once build once and get equal trees", func(t *testing.T) {
		t.Parallel()

		var c Cache[string]
		var calls atomic.Int64
		root := t.TempDir()
		var wg sync.WaitGroup
		errs := make([]error, 20)
		for i := range 20 {
			wg.Go(func() {
				errs[i] = c.Fill("harbor", filepath.Join(root, fmt.Sprint(i)), buildTwoFiles(&calls))
			})
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("Fill() %d error = %v", i, err)
			}
		}
		if got := calls.Load(); got != 1 {
			t.Errorf("the build ran %d times, want 1", got)
		}
		first := read(t, filepath.Join(root, "0"))
		if len(first.entries) != 2 {
			t.Errorf("the tree holds %d paths, want 2", len(first.entries))
		}
		for i := 1; i < 20; i++ {
			if diff := first.Differences(read(t, filepath.Join(root, fmt.Sprint(i)))); len(diff) != 0 {
				t.Errorf("directory %d: Differences() = %q, want none", i, diff)
			}
		}
	})

	t.Run("a second key builds on its own", func(t *testing.T) {
		t.Parallel()

		var c Cache[string]
		var calls atomic.Int64
		if err := c.Fill("harbor", t.TempDir(), buildTwoFiles(&calls)); err != nil {
			t.Fatalf("Fill(harbor) error = %v", err)
		}
		if err := c.Fill("lantern", t.TempDir(), buildTwoFiles(&calls)); err != nil {
			t.Fatalf("Fill(lantern) error = %v", err)
		}
		if got := calls.Load(); got != 2 {
			t.Errorf("the build ran %d times, want 2", got)
		}
	})

	t.Run("a build that fails keeps nothing", func(t *testing.T) {
		t.Parallel()

		var c Cache[string]
		var calls atomic.Int64
		errBuild := errors.New("the build failed")
		err := c.Fill("harbor", t.TempDir(), func(string) error { return errBuild })
		if !errors.Is(err, errBuild) {
			t.Fatalf("Fill() error = %v, want the build's", err)
		}
		dir := t.TempDir()
		if err := c.Fill("harbor", dir, buildTwoFiles(&calls)); err != nil {
			t.Fatalf("Fill() after the failure error = %v", err)
		}
		if got := calls.Load(); got != 1 {
			t.Errorf("the build after the failure ran %d times, want 1", got)
		}
		if got := len(read(t, dir).entries); got != 2 {
			t.Errorf("the tree after the failure holds %d paths, want 2", got)
		}
	})

	t.Run("a build that ends its goroutine keeps nothing", func(t *testing.T) {
		t.Parallel()

		var c Cache[string]
		var calls atomic.Int64
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = c.Fill("harbor", t.TempDir(), func(string) error {
				runtime.Goexit()

				return nil
			})
		}()
		<-done
		if err := c.Fill("harbor", t.TempDir(), buildTwoFiles(&calls)); err != nil {
			t.Fatalf("Fill() after the ended build error = %v", err)
		}
		if got := calls.Load(); got != 1 {
			t.Errorf("the build after the ended one ran %d times, want 1", got)
		}
	})

	t.Run("a caller's change reaches no other caller", func(t *testing.T) {
		t.Parallel()

		var c Cache[string]
		var calls atomic.Int64
		root := t.TempDir()
		for i := range 3 {
			dir := filepath.Join(root, fmt.Sprint(i))
			if err := c.Fill("harbor", dir, buildTwoFiles(&calls)); err != nil {
				t.Fatalf("Fill() %d error = %v", i, err)
			}
			data, err := os.ReadFile(filepath.Join(dir, "main.go"))
			if err != nil {
				t.Fatalf("os.ReadFile() error = %v", err)
			}
			if string(data) != "package main\n" {
				t.Errorf("caller %d's main.go holds %q, want the build's", i, data)
			}
			if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package changed\n"), 0o644); err != nil {
				t.Fatalf("os.WriteFile() error = %v", err)
			}
		}
	})
}
