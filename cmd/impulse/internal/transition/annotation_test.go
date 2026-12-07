package transition

import (
	"testing"
)

// TestDetachedOutletLists holds the removed outlet to the @outlet lists the scanner reads: a
// struct's comment loses the outlet, and a function's comment and a string that mention a
// list are left.
func TestDetachedOutletLists(t *testing.T) {
	t.Parallel()

	const src = "package resources\n\n// Ship sails.\n//\n// @resource\n// @outlet(portal, members)\ntype Ship struct {\n\tID string\n}\n\n// help says a struct may carry @outlet(portal, members).\nfunc help() string {\n\treturn \"@outlet(portal, members)\"\n}\n"
	got := string(RemoveOutlet{Name: "portal"}.detachedOutletLists("ships.go", []byte(src)))
	want := "package resources\n\n// Ship sails.\n//\n// @resource\n// @outlet(members)\ntype Ship struct {\n\tID string\n}\n\n// help says a struct may carry @outlet(portal, members).\nfunc help() string {\n\treturn \"@outlet(portal, members)\"\n}\n"
	if got != want {
		t.Errorf("detachedOutletLists() = %q, want %q", got, want)
	}
}
