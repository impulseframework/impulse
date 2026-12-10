// Package treetest keeps trees of files in memory for tests. A tree that many
// tests make identically, a rendered application, is made once for the test process, and
// each test is handed a copy of its own.
package treetest

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"sync"
)

// kind is what an entry of a tree is.
type kind int

const (
	directory kind = iota
	file
	symbolicLink
)

// String names the kind as a difference reports it.
func (k kind) String() string {
	switch k {
	case directory:
		return "directory"
	case file:
		return "file"
	default:
		return "symbolic link"
	}
}

// entry is one path of a tree: a directory, a file with its bytes, or a symbolic link with
// its target, with its permission bits. A symbolic link's own bits are not kept: Linux
// gives every link the same bits and no call changes them.
type entry struct {
	kind   kind
	perm   fs.FileMode
	data   []byte
	target string
}

// Tree is everything under a directory, held in memory: each directory, each regular file
// with its bytes and each symbolic link with its target, by its slash-separated path from
// the root, each with its permission bits. The root directory itself is the caller's: its
// bits are neither read nor written.
type Tree struct {
	entries map[string]entry
}

// Read reads the tree under dir. An entry that is not a directory, a regular file or a
// symbolic link is an error that names it.
func Read(dir string) (*Tree, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("os.OpenRoot(): %w", err)
	}
	defer root.Close()

	fsys := root.FS()
	t := &Tree{entries: make(map[string]entry)}
	err = fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == "." {
			return nil
		}
		e, err := readEntry(fsys, p, d)
		if err != nil {
			return err
		}
		t.entries[p] = e

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("fs.WalkDir(%s): %w", dir, err)
	}

	return t, nil
}

// readEntry reads the entry at p, which d describes.
func readEntry(fsys fs.FS, p string, d fs.DirEntry) (entry, error) {
	info, err := d.Info()
	if err != nil {
		return entry{}, fmt.Errorf("fs.DirEntry.Info(): %w", err)
	}
	switch {
	case d.IsDir():
		return entry{kind: directory, perm: info.Mode().Perm()}, nil
	case d.Type().IsRegular():
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return entry{}, fmt.Errorf("fs.ReadFile(): %w", err)
		}

		return entry{kind: file, perm: info.Mode().Perm(), data: data}, nil
	case d.Type()&fs.ModeSymlink != 0:
		target, err := fs.ReadLink(fsys, p)
		if err != nil {
			return entry{}, fmt.Errorf("fs.ReadLink(): %w", err)
		}

		return entry{kind: symbolicLink, target: target}, nil
	default:
		return entry{}, fmt.Errorf("%s is neither a directory, a file nor a symbolic link", p)
	}
}

// Write writes the tree under dir, which does not exist (it is made with 0o755, as a
// rendering makes its own) or is an empty directory; anything else is an error and nothing
// is written. Every path gets the bits the tree holds whatever the process's umask, a
// directory's after its contents are written, so a directory without write permission
// still receives them.
func (t *Tree) Write(dir string) error {
	if err := ensureEmptyDir(dir); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("os.OpenRoot(): %w", err)
	}
	defer root.Close()

	paths := t.paths()
	for _, p := range paths {
		if t.entries[p].kind != directory {
			continue
		}
		if err := root.Mkdir(p, 0o700); err != nil {
			return fmt.Errorf("os.Root.Mkdir(): %w", err)
		}
	}
	for _, p := range paths {
		if err := t.writeEntry(root, p); err != nil {
			return err
		}
	}
	// Deepest first: a directory's bits are set after everything under it is written.
	for _, p := range slices.Backward(paths) {
		e := t.entries[p]
		if e.kind != directory {
			continue
		}
		if err := root.Chmod(p, e.perm); err != nil {
			return fmt.Errorf("os.Root.Chmod(): %w", err)
		}
	}

	return nil
}

// writeEntry writes the file or symbolic link at p; a directory is made before and its bits
// set after.
func (t *Tree) writeEntry(root *os.Root, p string) error {
	e := t.entries[p]
	switch e.kind {
	case file:
		if err := root.WriteFile(p, e.data, e.perm); err != nil {
			return fmt.Errorf("os.Root.WriteFile(): %w", err)
		}
		// WriteFile's bits pass through the umask; these are the tree's.
		if err := root.Chmod(p, e.perm); err != nil {
			return fmt.Errorf("os.Root.Chmod(): %w", err)
		}
	case symbolicLink:
		if err := root.Symlink(e.target, p); err != nil {
			return fmt.Errorf("os.Root.Symlink(): %w", err)
		}
	case directory:
		// Made before the files, its bits set after them.
	}

	return nil
}

// Differences answers one line for each path that only one tree has, or that differs in
// kind, bytes, link target or permission bits, sorted by path; it is empty when the trees
// are equal. A path that differs in more than one way is reported by the first: kind, then
// bytes or link target, then bits.
func (t *Tree) Differences(other *Tree) []string {
	all := make(map[string]bool)
	for p := range t.entries {
		all[p] = true
	}
	for p := range other.entries {
		all[p] = true
	}
	paths := make([]string, 0, len(all))
	for p := range all {
		paths = append(paths, p)
	}
	slices.Sort(paths)

	var lines []string
	for _, p := range paths {
		if line, ok := difference(p, t.entries, other.entries); ok {
			lines = append(lines, line)
		}
	}

	return lines
}

// difference is the line Differences reports for p, and whether there is one.
func difference(p string, first, second map[string]entry) (string, bool) {
	a, inFirst := first[p]
	b, inSecond := second[p]
	switch {
	case !inSecond:
		return fmt.Sprintf("%s: only in the first tree", p), true
	case !inFirst:
		return fmt.Sprintf("%s: only in the second tree", p), true
	case a.kind != b.kind:
		return fmt.Sprintf("%s: a %s in the first tree, a %s in the second", p, a.kind, b.kind), true
	case a.kind == file && !bytes.Equal(a.data, b.data):
		return fmt.Sprintf("%s: the contents differ", p), true
	case a.kind == symbolicLink && a.target != b.target:
		return fmt.Sprintf("%s: the link points to %s in the first tree, to %s in the second", p, a.target, b.target), true
	case a.perm != b.perm:
		return fmt.Sprintf("%s: permission bits %04o in the first tree, %04o in the second", p, a.perm, b.perm), true
	default:
		return "", false
	}
}

// paths answers the tree's paths in order, each directory before what it holds.
func (t *Tree) paths() []string {
	paths := make([]string, 0, len(t.entries))
	for p := range t.entries {
		paths = append(paths, p)
	}
	slices.Sort(paths)

	return paths
}

// ensureEmptyDir makes dir when it does not exist and refuses it when it holds anything.
func ensureEmptyDir(dir string) error {
	entries, err := os.ReadDir(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // G301: made as a rendering makes its own directory, so a copy is made as the rendering was
			return fmt.Errorf("os.MkdirAll(): %w", err)
		}

		return nil
	case err != nil:
		return fmt.Errorf("os.ReadDir(): %w", err)
	case len(entries) > 0:
		return fmt.Errorf("%s is not empty: a tree is written into a directory that does not exist or is empty", dir)
	default:
		return nil
	}
}

// Cache keeps one tree for each key: the first Fill of a key builds it, every later one
// copies it. It is ready at its zero value and safe to use from many goroutines.
type Cache[K comparable] struct {
	mu    sync.Mutex
	slots map[K]*slot
}

// slot is one key's tree: done is closed when the first Fill's build ends, and tree is
// then the tree it made, or nil when it made none.
type slot struct {
	done chan struct{}
	tree *Tree
}

// Fill puts the key's tree into dir. The first call for a key runs build(dir) and, when it
// returns nil, reads the tree under dir and keeps it. Every later call for that key writes
// the kept tree into its own dir and does not run build. Calls for a key that arrive while
// its first call builds wait for it and then copy; calls for other keys do not wait. A
// build that returns an error, or never returns (a t.Fatal inside it ends the goroutine),
// keeps nothing, lets the waiting calls go on, and the next call for the key builds. The
// kept tree is never handed out: each call gets files of its own.
func (c *Cache[K]) Fill(key K, dir string, build func(dir string) error) error {
	for {
		c.mu.Lock()
		if c.slots == nil {
			c.slots = make(map[K]*slot)
		}
		s, ok := c.slots[key]
		if !ok {
			s = &slot{done: make(chan struct{})}
			c.slots[key] = s
			c.mu.Unlock()

			return c.build(key, s, dir, build)
		}
		c.mu.Unlock()

		<-s.done
		if s.tree != nil {
			return s.tree.Write(dir)
		}
		// The build kept nothing and its slot is gone: the next pass builds or waits again.
	}
}

// build runs the first Fill of key into dir and keeps what it made in s. However the build
// ends, s is done when it does; when it kept nothing, s is taken out so that the next call
// for the key builds.
func (c *Cache[K]) build(key K, s *slot, dir string, build func(dir string) error) error {
	defer func() {
		if s.tree == nil {
			c.mu.Lock()
			delete(c.slots, key)
			c.mu.Unlock()
		}
		close(s.done)
	}()

	if err := build(dir); err != nil {
		return err
	}
	tree, err := Read(dir)
	if err != nil {
		return err
	}
	s.tree = tree

	return nil
}
