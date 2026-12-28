// Package cloudrun recognizes a process running on Cloud Run, for the checks that refuse
// what has no place there: a development switch built into the program, a file store that
// is not a bucket. It is the one place the library reads the variables Cloud Run sets.
package cloudrun

import "os"

// The variables Cloud Run sets: K_SERVICE in a service, CLOUD_RUN_JOB in a job.
const (
	serviceVariable = "K_SERVICE"
	jobVariable     = "CLOUD_RUN_JOB"
)

// On reports whether the process runs on Cloud Run: in a service or a job.
func On() bool {
	return os.Getenv(serviceVariable) != "" || os.Getenv(jobVariable) != ""
}
