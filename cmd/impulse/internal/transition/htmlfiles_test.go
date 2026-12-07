package transition

import (
	"strings"
	"testing"

	"github.com/impulseframework/impulse/app"
)

// TestMountProjectBaseElement holds the console's move to its base element as the page
// writes it, with or without the closing slash, and the did line to name the base element
// only where it moved.
func TestMountProjectBaseElement(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name, index, want string
		moved             bool
	}{
		{name: "a base element with no closing slash", index: "<html>\n  <head>\n    <base href=\"/\">\n  </head>\n</html>\n", want: "<base href=\"/console/\">", moved: true},
		{name: "no base element", index: "<html>\n  <head>\n  </head>\n</html>\n", want: "<head>\n  </head>"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := beacon(t, map[string]string{"web/console/src/index.html": tt.index})
			var ch Change
			if err := (Outlet{Name: "portal"}).mountProject(a, "web", &app.AngularProject{Name: "console", Root: "console"}, "api", "console/api", "/console", &ch); err != nil {
				t.Fatalf("mountProject() error = %v", err)
			}
			if got := read(t, a, "web/console/src/index.html"); !strings.Contains(got, tt.want) {
				t.Errorf("index.html does not hold %q:\n%s", tt.want, got)
			}
			said := strings.Join(ch.Did, "\n")
			if strings.Contains(said, "the base element") != tt.moved {
				t.Errorf("Did = %q: it names the base element where it moved, and only there (moved %v)", ch.Did, tt.moved)
			}
		})
	}
}
