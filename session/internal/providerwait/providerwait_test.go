package providerwait

import (
	"testing"
	"time"
)

// TestRaise proves the limit: Default until raised, raised to a longer one, and never
// lowered by a shorter one. It is the package's only test, so nothing else reads the
// limit while it runs.
func TestRaise(t *testing.T) {
	t.Parallel()

	if Default != 5*time.Second {
		t.Errorf("Default = %v, want 5s", Default)
	}
	if got := Limit(); got != Default {
		t.Errorf("Limit() before any Raise = %v, want %v", got, Default)
	}

	Raise(time.Minute)
	if got := Limit(); got != time.Minute {
		t.Errorf("Limit() after Raise(time.Minute) = %v, want 1m", got)
	}

	Raise(time.Second)
	if got := Limit(); got != time.Minute {
		t.Errorf("Limit() after Raise(time.Second) = %v, want 1m", got)
	}
}
