// Demonstrates: regen-idempotent, workflow.dot.
package generate

import (
	"testing"

	"github.com/impulseframework/impulse/generation/generationtest"
)

// TestGeneratedCodeIsCommitted re-runs the full generation pipeline and fails if any
// generated file differs from the state on disk. The zz_gen files (Go, TypeScript, DOT,
// JSON) are the golden output of the resource generators: any drift here is a generator
// behavior change that must be either intentional (commit the new output) or a
// regression. The comparison is generationtest.Exclusive's, made between taking the
// module's generation lock and the end of the test, so it holds whether the tree is
// committed or still untracked. Every test of the module that regenerates is held to it,
// so the first of them to run reports a difference, whichever it is.
//
// Requires the Spanner emulator (podman/docker), like the rest of this module's tests.
func TestGeneratedCodeIsCommitted(t *testing.T) {
	generationtest.Committed(t)
}
