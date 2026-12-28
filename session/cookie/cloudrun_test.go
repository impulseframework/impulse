package cookie

import (
	"strings"
	"testing"
)

// TestInsecureOnCloudRun holds the insecurecookie development switch to a refusal on Cloud
// Run alone, in the four combinations of the switch and the place, so the rule is proven in
// the default build: a build with the switch is refused on Cloud Run, and runs elsewhere; a
// build without it runs everywhere.
func TestInsecureOnCloudRun(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		insecure   bool
		onCloudRun bool
		wantErr    bool
	}{
		{name: "the switch on Cloud Run", insecure: true, onCloudRun: true, wantErr: true},
		{name: "the switch elsewhere", insecure: true, onCloudRun: false},
		{name: "no switch on Cloud Run", insecure: false, onCloudRun: true},
		{name: "no switch elsewhere", insecure: false, onCloudRun: false},
	}
	for _, tt := range tests {
		err := insecureOnCloudRun(tt.insecure, tt.onCloudRun)
		if !tt.wantErr {
			if err != nil {
				t.Errorf("%s: insecureOnCloudRun() error = %v, want none", tt.name, err)
			}

			continue
		}
		const want = "this build carries the insecurecookie development switch, which is refused on Cloud Run: its cookies are not marked Secure and travel over plain http; build the service without the insecurecookie tag"
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: insecureOnCloudRun() error = %v, want it to say %q", tt.name, err, want)
		}
	}
}

// TestNew_refusesNothingOffCloudRun holds New to accepting a good key wherever the process
// runs off Cloud Run, in any build.
func TestNew_refusesNothingOffCloudRun(t *testing.T) {
	t.Setenv("K_SERVICE", "")
	t.Setenv("CLOUD_RUN_JOB", "")
	if _, err := New(strings.Repeat("A", 44)); err != nil {
		t.Errorf("New() off Cloud Run error = %v, want none", err)
	}
}
