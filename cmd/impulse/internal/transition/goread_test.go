package transition

import (
	"testing"

	"github.com/impulseframework/impulse/app"
)

// level is a data level whose constructor builds its environment struct, with a function
// above it that holds the same line for another struct, and an App constructor that reads an
// auth after it builds the App.
const level = `package config

func helper() {
	env := &otherEnv{}
	_ = env
}

func NewDataConfiguration() *DataConfiguration {
	settings := &dataEnv{}
	env := &dataEnv{}
	_, _ = env, settings

	return &DataConfiguration{}
}

func New(cfg Configurer) *App {
	if early := cfg.Staff(); early != nil {
		_ = early
	}
	app := &App{}
	if staffAuth := cfg.Staff(); staffAuth != nil {
		_ = staffAuth
	}

	return app
}
`

func TestGoReads(t *testing.T) {
	t.Parallel()

	src := []byte(level)
	for _, tt := range []struct{ function, variable, want string }{
		{"NewDataConfiguration", "env", "dataEnv"},
		{"NewDataConfiguration", "settings", "dataEnv"},
		{"helper", "env", "otherEnv"},
		{"NewSiteConfiguration", "env", ""},
		{"NewDataConfiguration", "missing", ""},
	} {
		if got := localStructOf("config.go", src, tt.function, tt.variable); got != tt.want {
			t.Errorf("localStructOf(%s, %s) = %q, want %q", tt.function, tt.variable, got, tt.want)
		}
	}
	if !readsAfterBuilding("app.go", src, "New", "App", "staffAuth") {
		t.Error("readsAfterBuilding(staffAuth) = false, want true: it is read after the App is built")
	}
	if readsAfterBuilding("app.go", src, "New", "App", "early") {
		t.Error("readsAfterBuilding(early) = true, want false: it is read before the App is built")
	}
	for text, want := range map[string]bool{"db": true, "db.ResourceClient": true, "c.database.Client": true, "newLive()": false, "": false, "&x": false} {
		if got := identOrSelector(text); got != want {
			t.Errorf("identOrSelector(%q) = %v, want %v", text, got, want)
		}
	}
}

// TestAddSharedTargetPastAComment holds the shared program's TypeScript target to its
// options: a comment that quotes the target's directory does not stand for the target.
func TestAddSharedTargetPastAComment(t *testing.T) {
	t.Parallel()

	const program = "cmd/generate/resourcegenerator/main.go"
	clientDir := "apps/portal/web/src/app/core/service"
	target := sharedTargetOf(clientDir)
	a := beacon(t, map[string]string{program: "// The shared TypeScript goes to \"" + target + "\" once the portal site is added.\n" + beaconProgram})
	var ch Change
	if err := (Site{Name: "portal"}).addSharedTarget(a, &app.Generator{File: program}, clientDir, &ch); err != nil {
		t.Fatalf("addSharedTarget() error = %v", err)
	}
	if text, err := app.OptionText(program, []byte(read(t, a, program)), "GenerateTypescript", target); err != nil || text == "" {
		t.Errorf("the program has no GenerateTypescript(%q) option (%v); Did %q, Skipped %q", target, err, ch.Did, ch.Skipped)
	}
}
