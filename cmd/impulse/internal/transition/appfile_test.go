package transition

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// TestAuthApplyAnswersPermissionsOverSeveralLines holds the App's permission answer to its
// return statement however it is laid out: a call written over several lines is given the
// engine of the auth a request came through.
func TestAuthApplyAnswersPermissionsOverSeveralLines(t *testing.T) {
	t.Parallel()

	a := newBase(t, "staff")
	text := read(t, a, "app/app.go")
	const oneLine = "\treturn resource.SessionPermissions(r.Context(), a.access.ForUser, a.access.ForRole, "
	if !strings.Contains(text, oneLine) {
		t.Fatalf("the base's app/app.go does not answer as %q", oneLine)
	}
	spread := strings.Replace(text, oneLine, "\treturn resource.SessionPermissions(\n\t\tr.Context(),\n\t\ta.access.ForUser,\n\t\ta.access.ForRole,\n\t\t", 1)
	if err := os.WriteFile(a.Abs("app/app.go"), []byte(spread), 0o600); err != nil {
		t.Fatal(err)
	}
	a, ch := partnersOutletOver(t, mustDiscover(t, a.Root))
	got := read(t, a, "app/app.go")
	if want := "\tengine := a.engine(r.Context())\n\n\treturn resource.SessionPermissions(\n\t\tr.Context(),\n\t\tengine.ForUser,\n\t\tengine.ForRole,\n"; !strings.Contains(got, want) {
		t.Errorf("app/app.go does not answer from the engine as %q; Skipped %q:\n%s", want, ch.Skipped, got)
	}
}

// TestAuthApplyListsAChangedAccessor holds an outlet's accessor whose comment the author
// changed to the line that says what to return: it is not as impulse add outlet writes it.
func TestAuthApplyListsAChangedAccessor(t *testing.T) {
	t.Parallel()

	a := newBase(t, "staff")
	if _, err := (Outlet{Name: "partners", Prefix: "partners/api", Sessions: true, Auth: "staff"}).Apply(t.Context(), a, &fakeExec{}); err != nil {
		t.Fatalf("Outlet.Apply() error = %v", err)
	}
	text := read(t, a, "app/partners_outlet.go")
	changed := strings.Replace(text, "// Partners returns the partners outlet's session handlers", "// Partners answers the partners outlet's session handlers", 1)
	if changed == text {
		t.Fatalf("app/partners_outlet.go has no accessor comment to change:\n%s", text)
	}
	if err := os.WriteFile(a.Abs("app/partners_outlet.go"), []byte(changed), 0o600); err != nil {
		t.Fatal(err)
	}
	ch := added(t, mustDiscover(t, a.Root), &Auth{Name: "partners", Outlet: "partners"})
	if !slices.ContainsFunc(ch.Skipped, func(line string) bool {
		return strings.HasPrefix(line, "app/partners_outlet.go: Partners() is not as impulse add outlet writes it, so ")
	}) {
		t.Errorf("Skipped lacks the changed accessor's line:\n%s", strings.Join(ch.Skipped, "\n"))
	}
	if got := read(t, a, "app/partners_outlet.go"); got != changed {
		t.Errorf("app/partners_outlet.go changed:\n%s", got)
	}
}
