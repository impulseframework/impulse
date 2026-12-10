package skeletontest

import (
	"path/filepath"
	"testing"

	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton"
	"github.com/impulseframework/impulse/cmd/impulse/internal/treetest"
)

// readTree is treetest.Read, failing the test on an error.
func readTree(t *testing.T, dir string) *treetest.Tree {
	t.Helper()

	tree, err := treetest.Read(dir)
	if err != nil {
		t.Fatalf("treetest.Read() error = %v", err)
	}

	return tree
}

func TestRender_equalsTheRendering(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		opts skeleton.Options
	}{
		{
			name: "the base, an auth and a name",
			opts: skeleton.Options{Candidate: skeleton.Base, ModulePath: "example.com/acme/harbor", Version: "v0.1.0", WebVersion: "0.1.0", Auth: "members", Name: "harbor"},
		},
		{
			name: "sites",
			opts: skeleton.Options{Candidate: "sites", ModulePath: "example.com/acme/harbor", Version: "v0.1.0", WebVersion: "0.1.0"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			a := tt.opts
			a.Dir = filepath.Join(root, "a")
			if _, err := skeleton.Render(&a); err != nil {
				t.Fatalf("skeleton.Render() error = %v", err)
			}
			for _, name := range []string{"b", "c"} {
				opts := tt.opts
				opts.Dir = filepath.Join(root, name)
				Render(t, &opts)
			}

			want := readTree(t, a.Dir)
			for _, name := range []string{"b", "c"} {
				if diff := want.Differences(readTree(t, filepath.Join(root, name))); len(diff) != 0 {
					t.Errorf("skeleton.Render() and skeletontest.Render() into %s differ: %q", name, diff)
				}
			}
		})
	}
}

func TestRender_keyHoldsTheOptions(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	opts := skeleton.Options{Candidate: skeleton.Base, Dir: filepath.Join(root, "members"), ModulePath: "example.com/acme/harbor", Version: "v0.1.0", WebVersion: "0.1.0", Auth: "members", Name: "harbor"}
	Render(t, &opts)
	other := opts
	other.Dir = filepath.Join(root, "crew")
	other.Auth = "crew"
	Render(t, &other)

	if diff := readTree(t, opts.Dir).Differences(readTree(t, other.Dir)); len(diff) == 0 {
		t.Error("renderings that differ in Auth are equal: the key does not hold the options")
	}
}
