package cookie

import "github.com/go-playground/errors/v5"

// insecureOnCloudRun refuses a build with the insecurecookie development switch on Cloud
// Run, where its cookies, not marked Secure, would travel over plain http. Off Cloud Run, and
// in a build without the switch, it refuses nothing.
func insecureOnCloudRun(insecure, onCloudRun bool) error {
	if !insecure || !onCloudRun {
		return nil
	}

	return errors.New("this build carries the insecurecookie development switch, which is refused on Cloud Run: " +
		"its cookies are not marked Secure and travel over plain http; build the service without the insecurecookie tag")
}
