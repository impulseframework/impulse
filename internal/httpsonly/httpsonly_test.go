package httpsonly

import (
	"net/url"
	"strings"
	"testing"
)

// TestCheck holds the rule a program's token is sent by: https passes, http passes for
// this machine alone (localhost in any case, a loopback IP literal), and anything else is
// refused naming the address.
func TestCheck(t *testing.T) {
	t.Parallel()

	tests := []struct {
		address string
		wantErr string
	}{
		{address: "https://app.example.com"},
		{address: "https://app.example.com:8443/machines"},
		{address: "http://localhost:8080"},
		{address: "http://LocalHost:8080/machines"},
		{address: "http://127.0.0.1:1"},
		{address: "http://127.8.9.10"},
		{address: "http://[::1]:1"},
		{address: "http://app.example.com", wantErr: `the server address "http://app.example.com" is plain http: the program's token travels with every request, so the address must be https (http is accepted only for this machine: localhost, 127.0.0.1, [::1])`},
		{address: "http://app.example.com/machines?x=1", wantErr: `the server address "http://app.example.com" is plain http`},
		{address: "http://10.0.0.1:8080", wantErr: `the server address "http://10.0.0.1:8080" is plain http`},
		{address: "http://localhost.example.com", wantErr: `the server address "http://localhost.example.com" is plain http`},
		{address: "ftp://app.example.com", wantErr: `the server address "ftp://app.example.com" is not https: the program's token travels with every request`},
	}
	for _, tt := range tests {
		u, err := url.Parse(tt.address)
		if err != nil {
			t.Fatalf("url.Parse(%q) error = %v", tt.address, err)
		}
		err = Check(u)
		switch {
		case tt.wantErr == "" && err != nil:
			t.Errorf("Check(%s) error = %v, want it accepted", tt.address, err)
		case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
			t.Errorf("Check(%s) error = %v, want it to say %q", tt.address, err, tt.wantErr)
		}
	}
}
