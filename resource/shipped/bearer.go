package shipped

import (
	"net/http"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/internal/httpsonly"
)

// Bearer is a transport that adds the token to every request as its bearer credential,
// on a clone of the request, so the caller's request is left as it was, and hands the
// clone to next. A request to an address over plain http that is not this machine's
// (localhost, a loopback IP) is refused before the token is added, and next is not called.
func Bearer(token string, next http.RoundTripper) http.RoundTripper {
	return bearer{token: token, next: next}
}

// bearer adds the token to every request.
type bearer struct {
	token string
	next  http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	if err := httpsonly.Check(r.URL); err != nil {
		// A RoundTripper closes the request's body, even when it sends nothing.
		if r.Body != nil {
			_ = r.Body.Close()
		}

		return nil, errors.Wrap(err, "httpsonly.Check()")
	}
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	resp, err := b.next.RoundTrip(r)
	if err != nil {
		return nil, errors.Wrap(err, "RoundTrip()")
	}

	return resp, nil
}
