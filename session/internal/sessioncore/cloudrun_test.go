package sessioncore

import (
	"strings"
	"testing"
)

// TestSimulatedOnCloudRun holds the skipAuth development switch to a refusal on Cloud Run
// alone, in the four combinations of the switch and the place, so the rule is proven in the
// default build.
func TestSimulatedOnCloudRun(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		simulated  bool
		onCloudRun bool
		wantErr    bool
	}{
		{name: "the switch on Cloud Run", simulated: true, onCloudRun: true, wantErr: true},
		{name: "the switch elsewhere", simulated: true, onCloudRun: false},
		{name: "no switch on Cloud Run", simulated: false, onCloudRun: true},
		{name: "no switch elsewhere", simulated: false, onCloudRun: false},
	}
	for _, tt := range tests {
		err := simulatedOnCloudRun(tt.simulated, tt.onCloudRun)
		if !tt.wantErr {
			if err != nil {
				t.Errorf("%s: simulatedOnCloudRun() error = %v, want none", tt.name, err)
			}

			continue
		}
		const want = "this build carries the skipAuth development switch, which is refused on Cloud Run: it asks no sign-in provider and signs in whoever the login route's address names (?as=); build the service without the skipAuth tag"
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: simulatedOnCloudRun() error = %v, want it to say %q", tt.name, err, want)
		}
	}
}
