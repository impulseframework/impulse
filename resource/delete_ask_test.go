package resource

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Test_RemovesIn holds how a patch request is run from its body: a request with a remove
// that does not bring its token asks, whatever else it holds (a remove whose value does
// not say "everythingUnder": true with a token that is not empty, the operation's name
// read without regard to case); a request in which every operation is a remove that
// brings its token is run at repeatable read; any other request, an empty list and a body
// that is not a list of operations are run serializable, with no error. The body reads
// again from its start once read.
func Test_RemovesIn(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		body      string
		wantAsks  bool
		wantLevel IsolationLevel
	}{
		{name: "a remove with no value", body: `[{"op": "remove", "path": "/p1"}]`, wantAsks: true, wantLevel: Serializable},
		{name: "a remove that says it takes everything under, with its token", body: `[{"op": "remove", "path": "/p1", "value": {"everythingUnder": true, "token": "t-1"}}]`, wantAsks: false, wantLevel: RepeatableRead},
		{name: "a remove that says it takes everything under, with an empty token", body: `[{"op": "remove", "path": "/p1", "value": {"everythingUnder": true, "token": ""}}]`, wantAsks: true, wantLevel: Serializable},
		{name: "a remove that says it takes everything under, with no token", body: `[{"op": "remove", "path": "/p1", "value": {"everythingUnder": true}}]`, wantAsks: true, wantLevel: Serializable},
		{name: "a remove that brings a token and does not say it takes everything under", body: `[{"op": "remove", "path": "/p1", "value": {"token": "t-1"}}]`, wantAsks: true, wantLevel: Serializable},
		{name: "a remove that says it does not", body: `[{"op": "remove", "path": "/p1", "value": {"everythingUnder": false}}]`, wantAsks: true, wantLevel: Serializable},
		{name: "a remove named in capitals", body: `[{"op": "REMOVE", "path": "/p1"}]`, wantAsks: true, wantLevel: Serializable},
		{name: "a remove named in capitals, with its token", body: `[{"op": "REMOVE", "path": "/p1", "value": {"everythingUnder": true, "token": "t-1"}}]`, wantAsks: false, wantLevel: RepeatableRead},
		{name: "two removes, each with its token", body: `[{"op": "remove", "path": "/p1", "value": {"everythingUnder": true, "token": "t-1"}}, {"op": "remove", "path": "/p2", "value": {"everythingUnder": true, "token": "t-2"}}]`, wantAsks: false, wantLevel: RepeatableRead},
		{name: "an add and a patch alone", body: `[{"op": "add", "path": "/p1", "value": {"name": "One"}}, {"op": "patch", "path": "/p2", "value": {"name": "Two"}}]`, wantAsks: false, wantLevel: Serializable},
		{name: "a remove that says it beside one that does not", body: `[{"op": "remove", "path": "/p1", "value": {"everythingUnder": true, "token": "t-1"}}, {"op": "remove", "path": "/p2"}]`, wantAsks: true, wantLevel: Serializable},
		{name: "an add beside a remove that does not bring a token", body: `[{"op": "add", "path": "/p1", "value": {"name": "One"}}, {"op": "remove", "path": "/p2"}]`, wantAsks: true, wantLevel: Serializable},
		{name: "a remove with its token beside an add", body: `[{"op": "remove", "path": "/p1", "value": {"everythingUnder": true, "token": "t-1"}}, {"op": "add", "path": "/p2", "value": {"name": "Two"}}]`, wantAsks: false, wantLevel: Serializable},
		{name: "a patch beside a remove with its token", body: `[{"op": "patch", "path": "/p2", "value": {"name": "Two"}}, {"op": "remove", "path": "/p1", "value": {"everythingUnder": true, "token": "t-1"}}]`, wantAsks: false, wantLevel: Serializable},
		{name: "an empty list", body: `[]`, wantAsks: false, wantLevel: Serializable},
		{name: "a body that is not a list", body: `{"op": "remove", "path": "/p1"}`, wantAsks: false, wantLevel: Serializable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := httptest.NewRequestWithContext(t.Context(), http.MethodPatch, "/projects", strings.NewReader(tt.body))
			asks, level, err := RemovesIn(r)
			if err != nil {
				t.Fatalf("RemovesIn() error = %v", err)
			}
			if asks != tt.wantAsks || level != tt.wantLevel {
				t.Errorf("RemovesIn() = (%v, %v), want (%v, %v)", asks, level, tt.wantAsks, tt.wantLevel)
			}
			again, err := CloneRequest(r)
			if err != nil {
				t.Fatalf("CloneRequest() error = %v", err)
			}
			body, err := io.ReadAll(again.Body)
			if err != nil {
				t.Fatalf("io.ReadAll() error = %v", err)
			}
			if string(body) != tt.body {
				t.Errorf("the body read again = %q, want %q", body, tt.body)
			}
		})
	}
}
