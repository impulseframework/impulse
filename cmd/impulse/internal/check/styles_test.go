package check

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/impulseframework/impulse/app"
)

// cssNote is the detail line of a project whose global stylesheet is a plain sheet, which
// cannot read the line that loads the library's styles.
const cssNote = "web/console: project %s imports no @impulseframework/resource-angular/styles, and its global stylesheet %s is not a Sass sheet, so it cannot read the line that loads them (@use '@impulseframework/resource-angular/styles';): make the project's global stylesheet a Sass sheet (.scss) that starts with that line"

// plainSheet is a plain stylesheet's content, which the check must leave as it is.
const plainSheet = "html,\nbody {\n  margin: 0;\n}\n"

// withSheets gives the flat fixture's console the projects and global stylesheets named,
// each written with the plain sheet's content, and discovers the application again.
func withSheets(t *testing.T, sheets map[string]string) *app.App {
	t.Helper()

	a := fixtureCopy(t, "flat")
	projects := make([]string, 0, len(sheets))
	for project, sheet := range sheets {
		projects = append(projects, `"`+project+`": {"projectType": "application", "root": "", "sourceRoot": "src", "architect": {"build": {"options": {"styles": ["`+sheet+`"]}}}}`)
		if err := os.WriteFile(a.Abs("web/console/"+sheet), []byte(plainSheet), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	workspace := `{"version": 1, "projects": {` + strings.Join(projects, ", ") + `}}` + "\n"
	if err := os.WriteFile(a.Abs("web/console/angular.json"), []byte(workspace), 0o644); err != nil {
		t.Fatal(err)
	}
	found, err := app.Discover(a.Root)
	if err != nil {
		t.Fatalf("app.Discover() error = %v", err)
	}

	return found
}

// TestResourceStylesPlainSheet holds the check to a project whose global stylesheet is a
// plain .css sheet: it fails with the note, without "(--fix adds the @use)", and --fix
// writes nothing to the sheet and fails the same.
func TestResourceStylesPlainSheet(t *testing.T) {
	t.Parallel()

	for _, fix := range []bool{false, true} {
		a := withSheets(t, map[string]string{"console": "src/styles.css"})
		got := resourceStyles{}.Run(context.Background(), &Env{App: a, Fix: fix})
		want := Result{
			Name: "resource-styles", Status: Fail, Summary: "1 browser project(s) do not import the @impulseframework/resource-angular stylesheet",
			Details: []string{fmt.Sprintf(cssNote, "console", "web/console/src/styles.css")},
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("Run() with Fix = %t mismatch (-want +got):\n%s", fix, diff)
		}
		data, err := os.ReadFile(a.Abs("web/console/src/styles.css"))
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != plainSheet {
			t.Errorf("Run() with Fix = %t changed the plain sheet:\n%s", fix, data)
		}
	}
}

// TestResourceStylesFixesTheSassSheetBesideAPlainOne holds --fix to writing the import into
// a Sass sheet and listing it as fixed while another project's plain sheet is left with the
// note, the check failing for that one project.
func TestResourceStylesFixesTheSassSheetBesideAPlainOne(t *testing.T) {
	t.Parallel()

	a := withSheets(t, map[string]string{"console": "src/styles.scss", "kiosk": "src/kiosk.css"})
	got := resourceStyles{}.Run(context.Background(), &Env{App: a, Fix: true})
	want := Result{
		Name: "resource-styles", Status: Fail, Summary: "1 browser project(s) do not import the @impulseframework/resource-angular stylesheet",
		Details: []string{
			"web/console: project console imports no @impulseframework/resource-angular/styles (add to web/console/src/styles.scss: @use '@impulseframework/resource-angular/styles';)",
			fmt.Sprintf(cssNote, "kiosk", "web/console/src/kiosk.css"),
			"fixed: web/console/src/styles.scss",
		},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Run() mismatch (-want +got):\n%s", diff)
	}
	for file, wantText := range map[string]string{
		"web/console/src/styles.scss": "// The @impulseframework/resource-angular components' cross-cutting classes and variables.\n@use '@impulseframework/resource-angular/styles';\n\n" + plainSheet,
		"web/console/src/kiosk.css":   plainSheet,
	} {
		data, err := os.ReadFile(a.Abs(file))
		if err != nil {
			t.Fatal(err)
		}
		if diff := cmp.Diff(wantText, string(data)); diff != "" {
			t.Errorf("%s mismatch (-want +got):\n%s", file, diff)
		}
	}
}

// TestIsSass pins which sheets are Sass: a .scss or .sass name, letters' case aside.
func TestIsSass(t *testing.T) {
	t.Parallel()

	for sheet, want := range map[string]bool{
		"web/console/src/styles.scss": true,
		"web/console/src/styles.sass": true,
		"web/console/src/STYLES.SCSS": true,
		"web/console/src/styles.css":  false,
		"web/console/src/styles.less": false,
	} {
		if got := isSass(sheet); got != want {
			t.Errorf("isSass(%q) = %t, want %t", sheet, got, want)
		}
	}
}
