package generation

import (
	"errors"
	"testing"
)

// Test_keptFixture_loadsOnce holds the kept load to one load a process: asked twice for a
// fixture, it answers the same loaded package.
func Test_keptFixture_loadsOnce(t *testing.T) {
	t.Parallel()

	first := keptFixture("readfixture")
	second := keptFixture("readfixture")
	if first.err != nil {
		t.Fatalf("keptFixture(readfixture) error = %v", first.err)
	}
	if second.err != nil {
		t.Fatalf("keptFixture(readfixture), asked again, error = %v", second.err)
	}
	if first.loaded != second.loaded {
		t.Errorf("keptFixture(readfixture) answered two packages, %p and %p; want one, loaded once", first.loaded, second.loaded)
	}
}

// Test_loadFixture_parsesOfTheirOwn holds loadFixture to a parse of the caller's own over
// the kept load: an error added to a field of one parse is not seen in another, since a
// test keeps a refusal on a parsed field.
func Test_loadFixture_parsesOfTheirOwn(t *testing.T) {
	t.Parallel()

	first := fixtureStructs(loadFixture(t, "readfixture"))
	second := fixtureStructs(loadFixture(t, "readfixture"))
	if first["Reading"] == second["Reading"] {
		t.Fatal("loadFixture(readfixture) answered the same *parser.Struct twice; want a parse of each caller's own")
	}

	first["Reading"].Fields()[0].AddError("added by the first caller")
	if !first["Reading"].HasErrors() {
		t.Fatal("Reading.HasErrors() = false in the first parse after AddError(); want true")
	}
	if second["Reading"].HasErrors() {
		t.Error("Reading.HasErrors() = true in the second parse; want false: an error added to the first parse reached it")
	}
}

// Test_keptFixture_keepsTheFailure holds the kept load to its failure: a fixture with no
// directory under testdata answers an error, and the same error when asked again, with no
// second load.
func Test_keptFixture_keepsTheFailure(t *testing.T) {
	t.Parallel()

	first := keptFixture("nosuchfixture")
	if first.err == nil {
		t.Fatal("keptFixture(nosuchfixture) error = nil; want the load's failure")
	}
	second := keptFixture("nosuchfixture")
	if !errors.Is(second.err, first.err) {
		t.Errorf("keptFixture(nosuchfixture), asked again, error = %v; want the kept error %v", second.err, first.err)
	}
}
