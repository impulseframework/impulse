// Package httpsonly holds the rule a program's token is sent by: to an https address, or
// over plain http to this machine alone. The self-updating programs' transport and the
// device flow client both refuse any other address before the token is attached.
package httpsonly

import (
	"net"
	"net/url"
	"strings"

	"github.com/go-playground/errors/v5"
)

// why ends every refusal: what the rule protects and what it accepts.
const why = "the program's token travels with every request, so the address must be https (http is accepted only for this machine: localhost, 127.0.0.1, [::1])"

// Check accepts an https address, and an http address whose host is localhost (in any
// case) or a loopback IP literal (127.0.0.0/8, ::1). Any other address is refused, naming
// its scheme and host alone, so nothing of the request's path or query is repeated.
func Check(u *url.URL) error {
	address := u.Scheme + "://" + u.Host
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		if thisMachine(u.Hostname()) {
			return nil
		}

		return errors.Newf("the server address %q is plain http: %s", address, why)
	default:
		return errors.Newf("the server address %q is not https: %s", address, why)
	}
}

// thisMachine reports whether host names this machine: localhost, or a loopback IP.
func thisMachine(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)

	return ip != nil && ip.IsLoopback()
}
