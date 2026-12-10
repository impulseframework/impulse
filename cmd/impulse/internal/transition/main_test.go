package transition

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton"
	"github.com/impulseframework/impulse/cmd/impulse/internal/treetest"
)

// referenceTrees holds each reference tree written for the package's tests.
var referenceTrees treetest.Cache[referenceTree]

// rememberedReferenceTree fills dir with the tree: written by the tree's own write the first
// time an equal tree is asked for, copied every other time.
func rememberedReferenceTree(tree *referenceTree, dir string) error {
	return referenceTrees.Fill(*tree, dir, tree.write)
}

// TestMain has each reference tree written once for the package's tests and copied for
// every other test that asks for an equal one: the commands under test render the
// reference each time they run, and that was most of the package's time.
// TestRememberedReferenceTree holds a copy equal to the tree written.
func TestMain(m *testing.M) {
	writeReferenceTree = rememberedReferenceTree
	os.Exit(m.Run())
}

func TestRememberedReferenceTree(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		tree func(t *testing.T) referenceTree
	}{
		{
			name: "a flat application without tenancy, with an added name",
			tree: func(t *testing.T) referenceTree {
				t.Helper()

				a := renderedApp(t, &skeleton.Options{Candidate: skeleton.Base, ModulePath: "example.com/acme/lighthouse", Name: "beacon", Auth: "members"}, nil)
				tree := newReferenceTree(a, &a.Profile().Sites[0], tenantSite(a), "members", "portal")
				if tree.tenanted || tree.site != "" || tree.options.Title == "" {
					t.Fatalf("newReferenceTree() = %+v, want a flat tree without tenancy, with a title", tree)
				}

				return tree
			},
		},
		{
			name: "a tenanted application",
			tree: func(t *testing.T) referenceTree {
				t.Helper()

				a := beacon(t, tenancyWithBrowser(t, nil))
				if _, err := (Tenancy{Table: "Tenants"}).Apply(t.Context(), a, &fakeExec{}); err != nil {
					t.Fatalf("Tenancy.Apply() error = %v", err)
				}
				tenanted, err := rediscover(a)
				if err != nil {
					t.Fatal(err)
				}
				tree := newReferenceTree(tenanted, &tenanted.Profile().Sites[0], tenantSite(tenanted), "", "")
				if !tree.tenanted || tree.site != "" {
					t.Fatalf("newReferenceTree() = %+v, want a flat tree with tenancy", tree)
				}

				return tree
			},
		},
		{
			name: "an application of several sites with a tenant site",
			tree: func(t *testing.T) referenceTree {
				t.Helper()

				a := adminBeforeConsole(t, newBase(t, "staff"), nil)
				console := &a.Profile().Sites[1]
				tree := newReferenceTree(a, console, tenantSite(a), "partners", "")
				if !tree.tenanted || tree.site != "console" {
					t.Fatalf("newReferenceTree() = %+v, want a tree promoted under console with tenancy", tree)
				}

				return tree
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tree := tt.tree(t)
			root := t.TempDir()
			written := filepath.Join(root, "a")
			if err := tree.write(written); err != nil {
				t.Fatalf("referenceTree.write() error = %v", err)
			}
			want, err := treetest.Read(written)
			if err != nil {
				t.Fatalf("treetest.Read() error = %v", err)
			}
			for _, name := range []string{"b", "c"} {
				dir := filepath.Join(root, name)
				if err := rememberedReferenceTree(&tree, dir); err != nil {
					t.Fatalf("rememberedReferenceTree() error = %v", err)
				}
				got, err := treetest.Read(dir)
				if err != nil {
					t.Fatalf("treetest.Read() error = %v", err)
				}
				if diff := want.Differences(got); len(diff) != 0 {
					t.Errorf("the tree written and the remembered tree in %s differ: %q", name, diff)
				}
			}
		})
	}
}
