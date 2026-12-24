// Command generate writes the persona store's resource package (../personaresources):
// the generated code of the signing key resource, over persona's migration. Run it with
// go generate in this directory; its test runs the same generator in-process
// (NewGenerator), so the committed files and the declaration never drift.
package main

import (
	"context"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/generation"
)

//go:generate go run .

func main() {
	generation.Main(NewGenerator)
}

// NewGenerator declares the generator of the persona store's resources: the package it
// reads and the schema it reads it against, both named from the module's root.
func NewGenerator(ctx context.Context) (generation.Generator, error) {
	generator, err := generation.NewResourceGenerator(
		ctx,
		"persona/spannerstore/internal/personaresources",
		[]string{"file://persona/schema/spanner/migrations"},
		generation.WithSpannerEmulatorVersion("1.5.56"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "generation.NewResourceGenerator()")
	}

	return generator, nil
}
