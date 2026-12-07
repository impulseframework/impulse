package transition

import (
	"os"
	"strings"
	"testing"
)

// TestHoldDeployTestBySyntax holds the deployment test's read of the first administrator's
// roles to its syntax: a read and a row written with other spacing are edited as the
// skeleton's are.
func TestHoldDeployTestBySyntax(t *testing.T) {
	t.Parallel()

	a := newBase(t, "staff")
	text := read(t, a, deployTest)
	spaced := strings.Replace(text, "staffGlobal, _ := staff.FirstAdministratorRoles()", "staffGlobal,   _ := staff.FirstAdministratorRoles( )", 1)
	spaced = strings.Replace(spaced, "global: staffGlobal}", "global:staffGlobal }", 1)
	if spaced == text {
		t.Fatalf("the base's %s does not read the roles as the skeleton writes them", deployTest)
	}
	if err := os.WriteFile(a.Abs(deployTest), []byte(spaced), 0o600); err != nil {
		t.Fatal(err)
	}
	var ch Change
	if err := (Tenancy{}).holdDeployTest(mustDiscover(t, a.Root), &ch); err != nil {
		t.Fatalf("holdDeployTest() error = %v", err)
	}
	got := read(t, a, deployTest)
	for _, want := range []string{"staffGlobal,   staffEveryDomain := staff.FirstAdministratorRoles( )", "global:staffGlobal, domain: staffEveryDomain }"} {
		if !strings.Contains(got, want) {
			t.Errorf("%s does not hold %q:\n%s", deployTest, want, got)
		}
	}
}
