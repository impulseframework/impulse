package generation

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

// testWarning and testFinding are a warning and an audit finding of a fake generation.
type (
	testWarning string
	testFinding string
)

func (w testWarning) String() string { return string(w) }
func (testWarning) warning()         {}
func (f testFinding) String() string { return string(f) }
func (testFinding) finding()         {}

// fakeGenerator is a generation that raises the warnings and findings it is given.
type fakeGenerator struct {
	warnings []Warning
	audit    []Finding
	closed   bool
}

func (g *fakeGenerator) Generate() error     { return nil }
func (g *fakeGenerator) Warnings() []Warning { return g.warnings }
func (g *fakeGenerator) Audit() []Finding    { return g.audit }
func (g *fakeGenerator) Close() error {
	g.closed = true

	return nil
}

// TestRunProgram holds a generate program's run to printing the warnings always and the
// audit findings only under -audit, one line each with its prefix, to closing the
// generator, and to returning the error of a generator it could not build.
func TestRunProgram(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		audit bool
		want  string
	}{
		{name: "the warnings", want: "Warning: an index is missing\n"},
		{name: "the warnings and the audit findings under -audit", audit: true, want: "Warning: an index is missing\nAudit: a limitation applies\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			g := &fakeGenerator{warnings: []Warning{testWarning("an index is missing")}, audit: []Finding{testFinding("a limitation applies")}}
			var out bytes.Buffer
			if err := runProgram(t.Context(), func(context.Context) (Generator, error) { return g, nil }, tt.audit, &out); err != nil {
				t.Fatalf("runProgram() error = %v", err)
			}
			if out.String() != tt.want {
				t.Errorf("runProgram() printed %q, want %q", out.String(), tt.want)
			}
			if !g.closed {
				t.Error("runProgram() did not close the generator")
			}
		})
	}

	t.Run("a generator it could not build", func(t *testing.T) {
		t.Parallel()

		refused := errors.New("no schema")
		var out bytes.Buffer
		if err := runProgram(t.Context(), func(context.Context) (Generator, error) { return nil, refused }, false, &out); !errors.Is(err, refused) {
			t.Errorf("runProgram() error = %v, want the generator's", err)
		}
		if out.Len() != 0 {
			t.Errorf("runProgram() printed %q", out.String())
		}
	})
}
