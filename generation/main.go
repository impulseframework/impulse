package generation

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"os"

	"github.com/go-playground/errors/v5"
)

// Main is an application's generate program: it runs the resource generator newGenerator
// declares and prints what a successful run raised, one line each, to standard error with
// a fixed prefix and no timestamp, so a tool that reads the lines has one contract per
// prefix. Every run prints the schema warnings as "Warning: <text>": a finding about the
// schema, never a refusal (most are about performance, one is about access: a table a fact
// about people is read through that no resource declares), and the run has written its
// output when the lines print; the program's warnings test pins the accepted set. Run with
// -audit, it also prints the audit pass's findings as "Audit: <text>": advisory findings
// about shapes the framework handles under a stated limitation, which a normal generation
// (go generate passes no flag) never prints; impulse audit runs every program that way. An
// error ends the program with the error logged.
func Main(newGenerator func(ctx context.Context) (Generator, error)) {
	audit := flag.Bool("audit", false, "print the audit pass's findings after the warnings")
	flag.Parse()

	if err := runProgram(context.Background(), newGenerator, *audit, os.Stderr); err != nil {
		log.Fatal(err)
	}
}

// runProgram is Main's run: the generation, then its lines on out.
func runProgram(ctx context.Context, newGenerator func(ctx context.Context) (Generator, error), audit bool, out io.Writer) error {
	generator, err := newGenerator(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = generator.Close() }()

	if err := generator.Generate(); err != nil {
		return errors.Wrap(err, "generation.Generator.Generate()")
	}

	for _, warning := range generator.Warnings() {
		fmt.Fprintf(out, "Warning: %s\n", warning)
	}
	if audit {
		for _, finding := range generator.Audit() {
			fmt.Fprintf(out, "Audit: %s\n", finding)
		}
	}

	return nil
}
