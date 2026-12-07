package transition

import (
	"strings"
	"testing"
)

// unionLevel is a data level whose Collection is the union of the console site's router
// collection, with a comment above the call that writes the call too.
const unionLevel = "package config\n\nimport (\n\t\"github.com/go-playground/errors/v5\"\n\t\"github.com/impulseframework/impulse/access\"\n\n\tconsolerouter \"example.com/acme/beacon/apps/console/pkg/router\"\n)\n\n// Collection is the union, access.UnionCollection(consolerouter.Collection()).\nfunc Collection() (access.PermissionCollection, error) {\n\tcollection, err := access.UnionCollection(%s)\n\tif err != nil {\n\t\treturn nil, errors.Wrap(err, \"access.UnionCollection()\")\n\t}\n\n\treturn collection, nil\n}\n"

func TestUnionBySyntax(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		arguments string
		want      string
	}{
		{name: "one line, a comment above writing the call", arguments: "consolerouter.Collection()", want: "access.UnionCollection(consolerouter.Collection(), portalrouter.Collection())"},
		{name: "an argument a line", arguments: "\n\t\tconsolerouter.Collection(),\n\t", want: "access.UnionCollection(\n\t\tconsolerouter.Collection(),\n\t\tportalrouter.Collection(),\n\t)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			level := strings.Replace(unionLevel, "%s", tt.arguments, 1)
			a := beacon(t, map[string]string{"pkg/config/data.go": level})
			var ch Change
			if err := (Site{Name: "portal"}).extendUnion(a, "example.com/acme/beacon", &ch); err != nil {
				t.Fatalf("extendUnion() error = %v", err)
			}
			got := read(t, a, "pkg/config/data.go")
			for _, want := range []string{tt.want, "// Collection is the union, access.UnionCollection(consolerouter.Collection()).\n", "portalrouter \"example.com/acme/beacon/apps/portal/pkg/router\""} {
				if !strings.Contains(got, want) {
					t.Errorf("pkg/config/data.go lacks %q:\n%s", want, got)
				}
			}
		})
	}
}

// TestLeaveUnionWithoutTheArgument holds impulse remove site to the union it cannot take the
// site's collection out of: the file stays as it is, and the line says what to do.
func TestLeaveUnionWithoutTheArgument(t *testing.T) {
	t.Parallel()

	level := strings.Replace(strings.Replace(unionLevel, "%s", "consolerouter.Collection()", 1), "\n\tconsolerouter \"example.com/acme/beacon/apps/console/pkg/router\"\n", "\n\tconsolerouter \"example.com/acme/beacon/apps/console/pkg/router\"\n\tportalrouter \"example.com/acme/beacon/apps/portal/pkg/router\"\n", 1)
	a := beacon(t, map[string]string{"pkg/config/data.go": level})
	var ch Change
	if err := (RemoveSite{Name: "portal"}).leaveUnion(a, "example.com/acme/beacon", "apps/portal", &ch); err != nil {
		t.Fatalf("leaveUnion() error = %v", err)
	}
	if got := read(t, a, "pkg/config/data.go"); got != level {
		t.Errorf("pkg/config/data.go changed:\n%s", got)
	}
	if len(ch.Did) != 0 || len(ch.Skipped) != 1 || !strings.Contains(ch.Skipped[0], "has no portalrouter.Collection() element") {
		t.Errorf("Did = %q, Skipped = %q, want the one line and no did", ch.Did, ch.Skipped)
	}
}

// TestAddDirectivePastALongerName holds impulse add site to the generator's directive by its
// words: a directive that runs a directory whose name begins with the new one's is another.
func TestAddDirectivePastALongerName(t *testing.T) {
	t.Parallel()

	const generate = "package generate\n\n//go:generate go run ./portalgeneratorold\n//go:generate go run ./sharedgenerator\n"
	a := beacon(t, map[string]string{"cmd/generate/generate.go": generate})
	var ch Change
	if err := (Site{Name: "portal"}).addDirective(a, "portalgenerator", &ch); err != nil {
		t.Fatalf("addDirective() error = %v", err)
	}
	if got, want := read(t, a, "cmd/generate/generate.go"), "package generate\n\n//go:generate go run ./portalgeneratorold\n//go:generate go run ./portalgenerator\n//go:generate go run ./sharedgenerator\n"; got != want {
		t.Errorf("generate.go = %q, want %q", got, want)
	}
}
