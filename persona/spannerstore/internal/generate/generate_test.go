package main

import (
	"testing"

	"github.com/impulseframework/impulse/generation/generationtest"
)

// TestGenerate runs the generator of the persona store's resources in-process and fails
// when it changes a committed file, so the generated code is the declaration's, over
// persona's migration as it stands. It also holds the schema warnings to none.
//
// Requires the Spanner emulator (podman/docker), like the store's own tests.
func TestGenerate(t *testing.T) {
	t.Parallel()
	generationtest.Warnings(t, NewGenerator, nil)
}
