// Package skeletontest renders the skeletons for tests of what
// is done with a rendered application: each rendering is made once for the test process and
// copied into the directory a test names. A test of the rendering itself calls
// skeleton.Render.
package skeletontest

import (
	"testing"

	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton"
	"github.com/impulseframework/impulse/cmd/impulse/internal/treetest"
)

// renderings holds each rendering made, by its options with Dir emptied.
var renderings treetest.Cache[skeleton.Options] //nolint:gochecknoglobals // one rendering of each skeleton for the whole test process is what this package is for

// Render writes into opts.Dir what skeleton.Render(opts) writes there, and where the
// rendering fails, fails the test. It renders once for each Options value: the key is
// *opts with Dir emptied, so every field of Options is part of it. The first call for a
// key renders into opts.Dir; later calls copy that rendering. With opts.DevRoot set, whose
// replace line depends on Dir, it renders and keeps nothing.
func Render(tb testing.TB, opts *skeleton.Options) {
	tb.Helper()

	if opts.DevRoot != "" {
		if _, err := skeleton.Render(opts); err != nil {
			tb.Fatalf("skeleton.Render() error = %v", err)
		}

		return
	}

	key := *opts
	key.Dir = ""
	err := renderings.Fill(key, opts.Dir, func(dir string) error {
		rendering := *opts
		rendering.Dir = dir
		_, err := skeleton.Render(&rendering)

		return err
	})
	if err != nil {
		tb.Fatalf("skeleton.Render() error = %v", err)
	}
}
