package transition

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// forward is one entry of a forwarding file as the development server reads it: where
// the path is forwarded, and whether its WebSocket (the live reload) goes with it.
type forward struct {
	Target string `json:"target"`
	WS     bool   `json:"ws,omitempty"`
}

// forwardingOf evaluates an application's forwarding file with node, as Angular's
// development server loads it, in an environment without API_PORT, so each target is the
// file's default.
func forwardingOf(t *testing.T, file string) map[string]forward {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), "node", "-e", "process.stdout.write(JSON.stringify(require(process.argv[1])))", file)
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool {
		return strings.HasPrefix(kv, "API_PORT=")
	})
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("node evaluating %s: %v", file, err)
	}
	var got map[string]forward
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("%s exports no forwarding: %v\n%s", file, err, out)
	}

	return got
}

// TestOutletApply_eachBrowserApplicationForwardsTheOther holds impulse add outlet to the
// development address of each browser application: the console's development server
// forwards the new project's path to the new project's development server, with its live
// reload, and the new project's forwards the console's, each as the workspace declares the
// other when the server starts. A link the new outlet's sign-in mails opens at the
// application's address, the console's development server.
func TestOutletApply_eachBrowserApplicationForwardsTheOther(t *testing.T) {
	t.Parallel()

	a, _ := addPortal(t, skeletonSiteApp(t, nil), portalOutlet)
	a = mustDiscover(t, a.Root)
	projects, err := a.ReadAngular("web")
	if err != nil {
		t.Fatalf("ReadAngular() error = %v", err)
	}
	ports := map[string]int{}
	for i := range projects {
		ports[projects[i].Name] = projects[i].DevPort
	}
	if ports["console"] == 0 || ports["portal"] == 0 || ports["console"] == ports["portal"] {
		t.Fatalf("the workspace's development ports are %v, want one of its own for the console and the portal", ports)
	}
	tests := []struct {
		file  string
		other string
	}{
		{file: "web/console/proxy.conf.js", other: "portal"},
		{file: "web/portal/proxy.conf.js", other: "console"},
	}
	for _, tt := range tests {
		got := forwardingOf(t, a.Abs(tt.file))
		want := forward{Target: fmt.Sprintf("http://127.0.0.1:%d", ports[tt.other]), WS: true}
		if diff := cmp.Diff(want, got["/"+tt.other+"/"]); diff != "" {
			t.Errorf("%s: what /%s/ is forwarded to (-want +got):\n%s\nall of it: %v", tt.file, tt.other, diff, got)
		}
		if len(got) != 2 {
			t.Errorf("%s forwards %v, want its API and /%s/ alone", tt.file, got, tt.other)
		}
	}
}
