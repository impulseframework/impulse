package cloudrun

import "testing"

// TestOn holds the detector to the two variables Cloud Run sets: K_SERVICE in a service
// and CLOUD_RUN_JOB in a job, either alone enough.
func TestOn(t *testing.T) {
	tests := []struct {
		name    string
		service string
		job     string
		want    bool
	}{
		{name: "neither", want: false},
		{name: "a service", service: "app", want: true},
		{name: "a job", job: "app-migrate", want: true},
		{name: "both", service: "app", job: "app-migrate", want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("K_SERVICE", tt.service)
			t.Setenv("CLOUD_RUN_JOB", tt.job)
			if got := On(); got != tt.want {
				t.Errorf("On() = %v, want %v", got, tt.want)
			}
		})
	}
}
