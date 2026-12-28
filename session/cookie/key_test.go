package cookie

import (
	"encoding/base64"
	"io"
	"os"
	"strings"
	"testing"
)

// TestNew_theKey holds New to a key of at least 32 bytes in Base64: an empty key, a short
// one and one that is not Base64 are refused in words that say what a key is, a key of 32
// bytes is accepted, and nothing is written to standard output, where a key made at start
// was once printed.
func TestNew_theKey(t *testing.T) {
	stdout := os.Stdout
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe() error = %v", err)
	}
	os.Stdout = write
	t.Cleanup(func() {
		os.Stdout = stdout
	})

	tests := []struct {
		name    string
		key     string
		wantErr string
	}{
		{name: "empty", key: "", wantErr: "the cookie key is empty: a cookie key is Base64 of at least 32 random bytes"},
		{name: "31 bytes", key: base64.StdEncoding.EncodeToString(make([]byte, 31)), wantErr: "the cookie key is 31 bytes long: a cookie key is Base64 of at least 32 random bytes"},
		{name: "not Base64", key: "not a key!", wantErr: "the cookie key is not Base64: a cookie key is Base64 of at least 32 random bytes"},
		{name: "32 bytes", key: base64.StdEncoding.EncodeToString(make([]byte, 32))},
		{name: "64 bytes", key: base64.StdEncoding.EncodeToString(make([]byte, 64))},
	}
	for _, tt := range tests {
		client, err := New(tt.key)
		switch {
		case tt.wantErr == "" && err != nil:
			t.Errorf("%s: New() error = %v, want the key accepted", tt.name, err)
		case tt.wantErr == "" && client == nil:
			t.Errorf("%s: New() = nil, want a client", tt.name)
		case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
			t.Errorf("%s: New() error = %v, want it to say %q", tt.name, err, tt.wantErr)
		}
	}

	os.Stdout = stdout
	if err := write.Close(); err != nil {
		t.Fatalf("closing the pipe: %v", err)
	}
	printed, err := io.ReadAll(read)
	if err != nil {
		t.Fatalf("io.ReadAll() error = %v", err)
	}
	if len(printed) != 0 {
		t.Errorf("New() wrote %q to standard output, want nothing", printed)
	}
}
