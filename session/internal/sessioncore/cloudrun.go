package sessioncore

import "github.com/go-playground/errors/v5"

// simulatedOnCloudRun refuses a build with the skipAuth development switch on Cloud Run,
// where it would sign in whoever a login route's address names (as=) without asking a
// sign-in provider. Off Cloud Run, and in a build without the switch, it refuses nothing.
func simulatedOnCloudRun(simulated, onCloudRun bool) error {
	if !simulated || !onCloudRun {
		return nil
	}

	return errors.New("this build carries the skipAuth development switch, which is refused on Cloud Run: " +
		"it asks no sign-in provider and signs in whoever the login route's address names (?as=); build the service without the skipAuth tag")
}
