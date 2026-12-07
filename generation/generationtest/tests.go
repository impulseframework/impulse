package generationtest

import (
	"context"
	"os/exec"
	"reflect"
	"testing"

	"github.com/impulseframework/impulse/generation"
)

// Warnings pins the schema warnings the generator newGenerator declares raises over the
// application to want, the accepted set. A warning is a finding about the schema,
// printed by every generation and never a refusal; the application's warnings test makes
// the accepted set explicit, so a new one fails until it is either fixed as its line says
// or accepted by adding its typed value to want, which records the acceptance in code.
// It runs the generator in-process, so it regenerates the tree like go generate does,
// one generation at a time (Exclusive). Generation needs the Spanner emulator: a short
// run skips.
func Warnings(t *testing.T, newGenerator func(ctx context.Context) (generation.Generator, error), want []generation.Warning) {
	t.Helper()

	if testing.Short() {
		t.Skip("generation requires the Spanner emulator")
	}
	// The generator rewrites the tree, as cmd/generate's test does from another test
	// process: one generation at a time.
	Exclusive(t)

	generator, err := newGenerator(t.Context())
	if err != nil {
		t.Fatalf("newGenerator() error = %v", err)
	}
	defer func() { _ = generator.Close() }()

	if err := generator.Generate(); err != nil {
		t.Fatalf("Generate() error = %v", err)
	}

	got := generator.Warnings()
	if len(want) == 0 && len(got) == 0 {
		return
	}
	if !reflect.DeepEqual(want, got) {
		t.Errorf("Warnings() = %d, want %d:", len(got), len(want))
		for _, w := range got {
			// The line, and the value to pin it with: the typed value carries fields the
			// line leaves out.
			t.Logf("got:  %s\n      %#v", w, w)
		}
		t.Logf("want: %v", want)
	}
}

// Committed re-runs the full generation pipeline (go generate ./... at the module's root,
// the directory holding go.mod at or above the test's) and fails if any generated file
// differs from the state on disk: the comparison is Exclusive's, made between taking the
// module's generation lock and the end of the test, so it holds whether the tree is
// committed or still untracked. Generation needs the Spanner emulator: a short run skips.
func Committed(t *testing.T) {
	t.Helper()

	if testing.Short() {
		t.Skip("generation requires the Spanner emulator")
	}
	// go generate rewrites the tree, as each program's warnings test does from another
	// test process: one generation at a time, each compared with the tree it found.
	Exclusive(t)

	root, err := moduleRoot()
	if err != nil {
		t.Fatalf("generationtest.Committed: %v", err)
	}
	generate := exec.CommandContext(t.Context(), "go", "generate", "./...")
	generate.Dir = root
	if out, err := generate.CombinedOutput(); err != nil {
		t.Fatalf("go generate ./...: %v\n%s", err, out)
	}
}
