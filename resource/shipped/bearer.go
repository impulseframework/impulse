package shipped

import (
	"net/http"

	"github.com/go-playground/errors/v5"
)

// Bearer is a transport that adds the token to every request as its bearer credential,
// on a clone of the request, so the caller's request is left as it was, and hands the
// clone to next.
func Bearer(token string, next http.RoundTripper) http.RoundTripper {
	return bearer{token: token, next: next}
}

// bearer adds the token to every request.
type bearer struct {
	token string
	next  http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	resp, err := b.next.RoundTrip(r)
	if err != nil {
		return nil, errors.Wrap(err, "RoundTrip()")
	}

	return resp, nil
}
