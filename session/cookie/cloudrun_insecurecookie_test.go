//go:build insecurecookie

package cookie

import (
	"strings"
	"testing"
)

// TestNew_insecureBuildOnCloudRun runs in the insecurecookie build alone: on Cloud Run
// (K_SERVICE set) New refuses, whatever the key.
func TestNew_insecureBuildOnCloudRun(t *testing.T) {
	t.Setenv("K_SERVICE", "app")
	_, err := New(strings.Repeat("A", 44))
	if err == nil || !strings.Contains(err.Error(), "this build carries the insecurecookie development switch, which is refused on Cloud Run") {
		t.Errorf("New() on Cloud Run in the insecurecookie build: error = %v, want the switch refused", err)
	}
}
