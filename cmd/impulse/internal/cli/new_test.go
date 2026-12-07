package cli

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/go-playground/errors/v5"
	"github.com/google/go-cmp/cmp"
	"github.com/spf13/cobra"
	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/ci"
	"github.com/impulseframework/impulse/cmd/impulse/internal/check"
	"github.com/impulseframework/impulse/cmd/impulse/internal/framework"
	"github.com/impulseframework/impulse/cmd/impulse/internal/handoff"
	"github.com/impulseframework/impulse/cmd/impulse/internal/ledger"
	transition_ "github.com/impulseframework/impulse/cmd/impulse/internal/transition"
)

// fakeGo records the commands impulse new runs, each as its directory's name, its extra
// environment and its words, and fails the command fail names by its first words ("go get
// -tool", "go mod tidy") as go does when the module proxy is off.
type fakeGo struct {
	mu    sync.Mutex
	calls []string
	fail  string
}

func (f *fakeGo) Run(_ context.Context, dir string, extraEnv []string, name string, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	words := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, strings.Join(append(append([]string{filepath.Base(dir)}, extraEnv...), words), " "))
	if f.fail != "" && strings.HasPrefix(words, f.fail) {
		return []byte("go: module lookup disabled by GOPROXY=off"), errors.New("exit status 1")
	}

	return nil, nil
}

// goModPins reads a rendered application's go.mod: the version it requires the framework
// at, whether it holds the tool directive on impulse's package, and the path it replaces
// the framework module with, "" when it does not.
func goModPins(t *testing.T, dir string) (version string, tool bool, replace string) {
	t.Helper()

	file := filepath.Join(dir, goModFile)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	mod, err := modfile.Parse(file, data, nil)
	if err != nil {
		t.Fatalf("modfile.Parse(%s) error = %v", file, err)
	}
	for _, tl := range mod.Tool {
		if tl.Path == check.ImpulseModule {
			tool = true
		}
	}
	for _, r := range mod.Replace {
		if r.Old.Path == framework.Module {
			replace = r.New.Path
		}
	}

	return ledger.Pin(mod), tool, replace
}

// webSpecs reads the specs the rendered application's web roots pin the browser packages
// at, in every section, distinct and sorted: one spec when the rendering wrote one version
// everywhere.
func webSpecs(t *testing.T, dir string) []string {
	t.Helper()

	roots, err := check.WebRoots(mustDiscover(t, dir), framework.WebPackages)
	if err != nil {
		t.Fatal(err)
	}
	if len(roots) == 0 {
		t.Fatal("the rendered application has no web root naming the browser packages")
	}
	specs := map[string]bool{}
	for i := range roots {
		for _, p := range roots[i].Pins {
			specs[p.Version] = true
		}
	}

	return slices.Sorted(maps.Keys(specs))
}

// frameworkCheckout is a directory that passes for a checkout of the framework: a go.mod
// declaring its module, which the rendering under --dev-root holds the checkout to.
func frameworkCheckout(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, goModFile), []byte("module "+framework.Module+"\n\ngo 1.27\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	return dir
}

// TestNew runs impulse new over the builds an impulse can be: a release pins the framework
// at its own version, the browser packages at it, and resolves the pin with go get -tool
// before go mod tidy settles the requirements; an impulse installed from a commit pins
// that commit's pseudo-version and the browser packages at the ledger's last step's
// release; a build from a checkout, or one reporting (devel), is refused before anything
// is written; with --dev-root the framework is pinned at the zero pseudo-version and
// replaced by the checkout, whatever the build, and tidy alone runs; an auth of another
// name than the skeleton's has the generators run once after that, and the skeleton's own
// name does not; bun is asked for its version before anything is written, and the browser
// packages are installed in each web root after the go commands, except with --dev-root,
// where bun is not called; a missing bun is refused before anything is written; and a go
// get, a tidy, a regeneration or an install that fails stops before the first commit, the
// tree rendered.
func TestNew(t *testing.T) {
	t.Parallel()

	const (
		release = "v0.4.0"
		commit  = "v0.0.0-20261004053859-89401d630235"
	)
	latestWeb := framework.WebVersion(ledger.Latest())
	refused := func(version string) string {
		return "an application pins the framework at the impulse that renders it, and this impulse is a build from a checkout (" + version + "), which names no version the module proxy serves: install impulse from a release or a pushed commit (go install github.com/impulseframework/impulse/cmd/impulse@<version|commit>) and run it again, or name the framework checkout to build against with --dev-root; nothing was written"
	}
	tests := []struct {
		name    string
		build   check.Build
		devRoot bool
		// auth is the first auth's name, the skeleton's placeholder where it is empty.
		auth string
		fail string
		// wantPin is go.mod's framework pin after the run, wantWeb the one spec every web
		// root pins the browser packages at; wantCalls the go and bun commands run;
		// wantLine a line of the report, wantStep a step of its list and wantNoLine
		// fragments it must not hold; rendered says a refused run leaves the rendered tree
		// in place; wantErr the error.
		wantPin    string
		wantWeb    string
		wantCalls  []string
		wantLine   string
		wantStep   string
		wantNoLine []string
		rendered   bool
		wantErr    string
	}{
		{
			name:      "a released impulse pins its own version, the browser packages at it, and resolves the pin before tidying",
			build:     check.Build{Version: release, FromModule: true},
			wantPin:   release,
			wantWeb:   "0.4.0",
			wantCalls: []string{". bun --version", "app GOWORK=off go get -tool github.com/impulseframework/impulse/cmd/impulse@" + release, "app GOWORK=off go mod tidy", "web bun install"},
			// What git and the files show is not printed: the pin, the name.
			wantNoLine: []string{"Pinned the framework", "Named "},
		},
		{
			name:      "an impulse installed from a commit pins that commit's pseudo-version, the browser packages at the ledger's last step's release",
			build:     check.Build{Version: commit, FromModule: true},
			wantPin:   commit,
			wantWeb:   latestWeb,
			wantCalls: []string{". bun --version", "app GOWORK=off go get -tool github.com/impulseframework/impulse/cmd/impulse@" + commit, "app GOWORK=off go mod tidy", "web bun install"},
		},
		{
			name:    "a build from a checkout is refused, whatever version control stamped on it",
			build:   check.Build{Version: commit + "+dirty"},
			wantErr: refused(commit + "+dirty"),
		},
		{
			name:    "a build that reports (devel) is refused",
			build:   check.Build{Version: "(devel)"},
			wantErr: refused("(devel)"),
		},
		{
			name:       "with --dev-root a build from a checkout pins the zero pseudo-version, replaces the module with the checkout, and tidies alone",
			build:      check.Build{Version: "(devel)"},
			devRoot:    true,
			wantPin:    module.ZeroPseudoVersion(""),
			wantWeb:    latestWeb,
			wantCalls:  []string{"app GOWORK=off go mod tidy"},
			wantNoLine: []string{"Pinned the framework"},
		},
		{
			name:       "with --dev-root a release builds against the checkout too",
			build:      check.Build{Version: release, FromModule: true},
			devRoot:    true,
			wantPin:    module.ZeroPseudoVersion(""),
			wantWeb:    latestWeb,
			wantCalls:  []string{"app GOWORK=off go mod tidy"},
			wantNoLine: []string{"Pinned the framework"},
		},
		{
			name:      "an auth of another name than the skeleton's is regenerated once the requirements are settled, so the generated files are the generator's under that name",
			build:     check.Build{Version: release, FromModule: true},
			auth:      "members",
			wantPin:   release,
			wantWeb:   "0.4.0",
			wantCalls: []string{". bun --version", "app GOWORK=off go get -tool github.com/impulseframework/impulse/cmd/impulse@" + release, "app GOWORK=off go mod tidy", "app go generate ./...", "web bun install"},
			// The stand-in install leaves no prettier, so the files are not formatted and
			// the list keeps the formatting step alone.
			wantStep:   "impulse check --only prettier --fix",
			wantNoLine: []string{"(cd web && bun install)"},
		},
		{
			name:      "a regeneration that fails stops before the first commit, the tree rendered",
			build:     check.Build{Version: release, FromModule: true},
			auth:      "members",
			fail:      "go generate",
			wantCalls: []string{". bun --version", "app GOWORK=off go get -tool github.com/impulseframework/impulse/cmd/impulse@" + release, "app GOWORK=off go mod tidy", "app go generate ./..."},
			rendered:  true,
			wantErr:   "go generate ./... could not write the generated files under the members auth's name (exit status 1), and a new application is committed as its generators write it. The generators read the schema through the Spanner emulator, so a container runtime has to be running. ",
		},
		{
			name:      "a pin the module proxy cannot resolve stops before the first commit, the tree rendered",
			build:     check.Build{Version: commit, FromModule: true},
			fail:      "go get -tool",
			wantCalls: []string{". bun --version", "app GOWORK=off go get -tool github.com/impulseframework/impulse/cmd/impulse@" + commit},
			rendered:  true,
			wantErr:   "go get -tool github.com/impulseframework/impulse/cmd/impulse@" + commit + " could not resolve the framework pin through the module proxy (exit status 1): go: module lookup disabled by GOPROXY=off. ",
		},
		{
			name:      "a tidy that cannot settle the requirements stops before the first commit, the tree rendered",
			build:     check.Build{Version: release, FromModule: true},
			fail:      "go mod tidy",
			wantCalls: []string{". bun --version", "app GOWORK=off go get -tool github.com/impulseframework/impulse/cmd/impulse@" + release, "app GOWORK=off go mod tidy"},
			rendered:  true,
			wantErr:   "go mod tidy could not settle the requirements of the rendered application (exit status 1): go: module lookup disabled by GOPROXY=off. ",
		},
		{
			name:      "without bun nothing is written",
			build:     check.Build{Version: release, FromModule: true},
			fail:      "bun --version",
			wantCalls: []string{". bun --version"},
			wantErr:   "bun could not run (bun --version: go: module lookup disabled by GOPROXY=off exit status 1): impulse new installs the browser packages in each web root, so the first commit holds bun.lock, which the workflows install from, and the browser files as prettier formats them; install bun (https://bun.sh) or put it on PATH, and run impulse new again; nothing was written",
		},
		{
			name:      "an install that fails stops before the first commit, the tree rendered",
			build:     check.Build{Version: release, FromModule: true},
			fail:      "bun install",
			wantCalls: []string{". bun --version", "app GOWORK=off go get -tool github.com/impulseframework/impulse/cmd/impulse@" + release, "app GOWORK=off go mod tidy", "web bun install"},
			rendered:  true,
			wantErr:   "bun install in web could not install the browser packages (exit status 1), and a new application is committed with the bun.lock the install writes. ",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := filepath.Join(t.TempDir(), "app")
			run := &fakeGo{fail: tt.fail}
			cmd := newNewWith(newDeps{build: func() check.Build { return tt.build }, run: run})
			auth := tt.auth
			if auth == "" {
				auth = "staff"
			}
			args := []string{dir, "--module", "example.com/acme/beacon", "--auth", auth, "--skip-git"}
			checkout := ""
			if tt.devRoot {
				checkout = frameworkCheckout(t)
				args = append(args, "--dev-root", checkout)
			}
			cmd.SetArgs(args)
			var out strings.Builder
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			err := cmd.Execute()
			if diff := cmp.Diff(tt.wantCalls, run.calls); diff != "" {
				t.Errorf("go commands mismatch (-want +got):\n%s", diff)
			}
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Execute() error = %v, want containing %q", err, tt.wantErr)
				}
				if tt.rendered {
					if !strings.Contains(err.Error(), dir+" is rendered but not committed") {
						t.Errorf("Execute() error = %v, want it to say %s is rendered but not committed", err, dir)
					}

					return
				}
				if _, statErr := os.Stat(dir); !errors.Is(statErr, os.ErrNotExist) {
					t.Errorf("the refused run wrote %s (stat error %v); want nothing written", dir, statErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			version, tool, replace := goModPins(t, dir)
			if version != tt.wantPin || !tool {
				t.Errorf("go.mod pins the framework at %q with the tool directive %v; want %q with it", version, tool, tt.wantPin)
			}
			if diff := cmp.Diff([]string{tt.wantWeb}, webSpecs(t, dir)); diff != "" {
				t.Errorf("web roots' specs mismatch (-want +got):\n%s", diff)
			}
			wantLine := tt.wantLine
			switch {
			case tt.devRoot && replace == "":
				t.Errorf("go.mod replaces the framework with nothing; want the checkout %s", checkout)
			case tt.devRoot:
				got := filepath.FromSlash(replace)
				if !filepath.IsAbs(got) {
					got = filepath.Join(dir, got)
				}
				if got != checkout {
					t.Errorf("go.mod replaces the framework with %s, which resolves to %s; want %s", replace, got, checkout)
				}
				wantLine = "go.mod replaces the framework module with the checkout at " + replace + ", so the application builds against it; that line is not for committing."
			case replace != "":
				t.Errorf("go.mod replaces the framework with %s; want no replace", replace)
			}
			if wantLine != "" && !strings.Contains(out.String(), wantLine+"\n") {
				t.Errorf("output lacks the line %q:\n%s", wantLine, out.String())
			}
			if tt.wantStep != "" && !strings.Contains(out.String(), ". "+tt.wantStep+"\n") {
				t.Errorf("output lacks the step %q:\n%s", tt.wantStep, out.String())
			}
			for _, fragment := range tt.wantNoLine {
				if strings.Contains(out.String(), fragment) {
					t.Errorf("output holds %q:\n%s", fragment, out.String())
				}
			}
		})
	}
}

// newInstallRun answers the commands impulse new runs as a machine with bun would: the go
// commands with nothing, bun with its version and an install that writes the root's
// bun.lock and leaves an empty prettier where the formatter is looked for, and that prettier
// with one file to format, .prettierrc, which --write formats by appending a newline. git
// runs for real, with an identity of the test's own and no configuration of the machine's,
// but where refuseCommitFile has it refuse a commit whose message is a file.
// Each command is recorded as its directory's name and its words, the program by its base
// name.
type newInstallRun struct {
	mu    sync.Mutex
	calls []string
	// unformatted is the .prettierrc the formatting found, before it appended the newline.
	unformatted []byte
	// refuseCommitFile has git commit -q -F refuse, as a hook would.
	refuseCommitFile bool
}

func (r *newInstallRun) Run(ctx context.Context, dir string, extraEnv []string, name string, args ...string) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, filepath.Base(dir)+" "+filepath.Base(name)+" "+strings.Join(args, " "))
	switch {
	case name == goCommand:
		return nil, nil
	case name == bunCommand && slices.Equal(args, []string{"--version"}):
		return []byte(ci.Bun + "\n"), nil
	case name == bunCommand && slices.Equal(args, []string{"install"}):
		if err := os.WriteFile(filepath.Join(dir, "bun.lock"), []byte("{}\n"), 0o600); err != nil {
			return nil, errors.Wrap(err, "os.WriteFile()")
		}
		bin := filepath.Join(dir, filepath.FromSlash("node_modules/.bin"))
		if err := os.MkdirAll(bin, 0o750); err != nil {
			return nil, errors.Wrap(err, "os.MkdirAll()")
		}
		if err := os.WriteFile(filepath.Join(bin, "prettier"), nil, 0o600); err != nil {
			return nil, errors.Wrap(err, "os.WriteFile()")
		}

		return nil, nil
	case strings.HasSuffix(filepath.ToSlash(name), "node_modules/.bin/prettier") && slices.Equal(args, []string{"--list-different", "."}):
		return []byte(".prettierrc\n"), exitStatus{code: 1, line: "exit status 1"}
	case strings.HasSuffix(filepath.ToSlash(name), "node_modules/.bin/prettier") && slices.Equal(args, []string{"--write", ".prettierrc"}):
		file := filepath.Join(dir, ".prettierrc")
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, errors.Wrap(err, "os.ReadFile()")
		}
		r.unformatted = data
		if err := os.WriteFile(file, append(data, '\n'), 0o600); err != nil {
			return nil, errors.Wrap(err, "os.WriteFile()")
		}

		return nil, nil
	case name == gitCommand && r.refuseCommitFile && len(args) > 2 && slices.Equal(args[:3], []string{"commit", "-q", "-F"}):
		return []byte("a hook refused the commit\n"), errors.New("exit status 1")
	case name == gitCommand:
		identity := []string{
			"GIT_AUTHOR_NAME=impulse test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=impulse test", "GIT_COMMITTER_EMAIL=test@example.com",
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		}

		return check.OSExec{}.Run(ctx, dir, append(slices.Clone(extraEnv), identity...), name, args...)
	}

	return nil, errors.Newf("the test does not answer %s %s", name, strings.Join(args, " "))
}

// TestNewInstallsAndFormatsBeforeTheFirstCommit makes an application with a machine that
// has bun: the browser packages are installed in the web root and its files formatted
// with the prettier the install brings before the first commit, so that commit holds
// bun.lock and the formatted files, the tree is clean, the application passes its
// package-manager check as it was made, and the list says to do neither.
func TestNewInstallsAndFormatsBeforeTheFirstCommit(t *testing.T) {
	t.Parallel()

	const release = "v0.4.0"
	dir := filepath.Join(t.TempDir(), "app")
	run := &newInstallRun{}
	cmd := newNewWith(newDeps{build: func() check.Build { return check.Build{Version: release, FromModule: true} }, run: run})
	cmd.SetArgs([]string{dir, "--module", "example.com/acme/beacon", "--auth", "staff"})
	var out strings.Builder
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v\n%s", err, out.String())
	}

	wantCalls := []string{
		". bun --version",
		"app go get -tool github.com/impulseframework/impulse/cmd/impulse@" + release,
		"app go mod tidy",
		"web bun install",
		"web prettier --list-different .",
		"web prettier --write .prettierrc",
		"app git init -q",
		"app git add -A",
		"app git commit -q -m impulse new: example.com/acme/beacon with the staff auth",
	}
	if diff := cmp.Diff(wantCalls, run.calls); diff != "" {
		t.Errorf("commands mismatch (-want +got):\n%s", diff)
	}
	git := func(args ...string) string {
		t.Helper()

		out, err := run.Run(t.Context(), dir, nil, gitCommand, args...)
		if err != nil {
			t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
		}

		return string(out)
	}
	if files := git("ls-tree", "-r", "--name-only", "HEAD"); !slices.Contains(strings.Split(files, "\n"), "web/bun.lock") {
		t.Errorf("the first commit does not hold web/bun.lock:\n%s", files)
	}
	if got, want := git("show", "HEAD:web/.prettierrc"), string(run.unformatted)+"\n"; run.unformatted == nil || got != want {
		t.Errorf("the first commit's web/.prettierrc = %q, want the rendered file as prettier formatted it, %q", got, want)
	}
	if status := git("status", "--porcelain"); status != "" {
		t.Errorf("the tree is not clean after the first commit:\n%s", status)
	}
	manager, err := check.Select([]string{"package-manager"})
	if err != nil {
		t.Fatal(err)
	}
	if r := check.Run(t.Context(), &check.Env{App: mustDiscover(t, dir)}, manager)[0]; r.Status != check.Pass {
		t.Errorf("package-manager on the application as made = %s %q %v, want PASS", r.Status, r.Summary, r.Details)
	}
	// What the command did that git shows is not printed.
	for _, line := range []string{
		"Installed the browser packages in web (bun install, which wrote bun.lock) and formatted the browser files with the prettier each web root pins.\n",
		"Committed the tree as the application's first commit.\n",
	} {
		if strings.Contains(out.String(), line) {
			t.Errorf("output holds the line %q:\n%s", line, out.String())
		}
	}
	for _, step := range []string{"bun install)", "impulse check --only prettier --fix"} {
		if strings.Contains(out.String(), step) {
			t.Errorf("output holds %q, a step the command did itself:\n%s", step, out.String())
		}
	}
}

// composedFile is an option of the test's own: it writes pkg/composed.txt, says so, and
// leaves one line to the agent.
type composedFile struct{}

func (composedFile) Validate(*app.App) error {
	return nil
}

func (composedFile) Apply(_ context.Context, a *app.App, _ check.Execer) (*transition_.Change, error) {
	if err := os.WriteFile(a.Abs("pkg/composed.txt"), []byte("composed\n"), 0o600); err != nil {
		return nil, errors.Wrap(err, "os.WriteFile()")
	}

	return &transition_.Change{
		Command: "impulse add composed",
		Did:     []string{"pkg/composed.txt holds what the option composed"},
		Skipped: []string{"README.md describes the application as it was rendered"},
	}, nil
}

func (composedFile) Meaning() string {
	return "The composed file stands for an option."
}

// TestNewComposes makes an application with an option composed on top of its first commit:
// the output names the option in one line, shows only the checks that failed or warned,
// what the option left to the agent and the brief written, and ends in one list of next
// steps, the handoff's first; the check runs with its fixes after the second install; and
// the option is the second commit, whose message is what it changed and left, the tree
// clean and the brief beside it. Where git refuses that commit, the option stays staged on
// top of the first, the output says so, the brief says the change is staged, and the list
// has no step that commits the agent's work.
func TestNewComposes(t *testing.T) {
	t.Parallel()

	const (
		did     = "pkg/composed.txt holds what the option composed"
		skipped = "README.md describes the application as it was rendered"
	)
	tests := []struct {
		name string
		// refuse has git refuse the second commit, as a hook would.
		refuse bool
	}{
		{name: "the option is the second commit, its message what it changed and left"},
		{name: "a git that refuses the second commit leaves the option staged", refuse: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := filepath.Join(t.TempDir(), "app")
			run := &newInstallRun{refuseCommitFile: tt.refuse}
			pins, err := frameworkPins(check.Build{Version: "v0.4.0", FromModule: true}, "")
			if err != nil {
				t.Fatal(err)
			}
			var (
				given *check.Env
				// installed counts the installs in the web root when the check ran.
				installed int
			)
			checks := func(_ context.Context, env *check.Env) []check.Result {
				given = env
				run.mu.Lock()
				defer run.mu.Unlock()
				for _, c := range run.calls {
					if c == "web bun install" {
						installed++
					}
				}

				return []check.Result{
					{Name: "options", Status: check.Pass, Summary: "flat layout"},
					{Name: "tenancy-wired", Status: check.Fail, Summary: "1 problem", Details: []string{"pkg/auth/staff: the tenant is not read"}},
					{Name: "brand", Status: check.Warn, Summary: "the skeleton's icon", Details: []string{"web/console: logo.png is the skeleton's"}},
					{Name: "prettier", Status: check.Skip, Summary: "not run"},
				}
			}
			made := &creation{
				deps: newDeps{run: run, checks: checks},
				base: &scaffold{
					dir: dir, modulePath: "example.com/acme/beacon", name: "beacon", authName: "staff",
					pins: pins, composing: true,
				},
				opts:        &composedOptions{authName: "staff", tenancy: true, tenantTable: "Customers"},
				flags:       &transitionFlags{},
				transitions: []transition{composedFile{}},
			}
			cmd := &cobra.Command{}
			cmd.SetContext(t.Context())
			var out, progress strings.Builder
			cmd.SetOut(&out)
			cmd.SetErr(&progress)
			err = made.run(cmd)
			if m := regexp.MustCompile(`The brief points the agent at (\S+) for the finished shape`).FindStringSubmatch(out.String()); m != nil {
				t.Cleanup(func() {
					if err := os.RemoveAll(m[1]); err != nil {
						t.Error(err)
					}
				})
			}
			if err != nil {
				t.Fatalf("run() error = %v\n%s", err, out.String())
			}

			said := out.String()
			wants := []string{
				"FAIL  tenancy-wired  1 problem\n      pkg/auth/staff: the tenant is not read\n",
				"WARN  brand          the skeleton's icon\n      web/console: logo.png is the skeleton's\n",
				"Wrote the brief to .impulse-handoff.md: 1 obligation(s) under 1 failing check(s), and 1 listed by the change.\n",
			}
			// The account of what the options are and did is the brief's and the second
			// commit's, not the terminal's.
			never := []string{"Composing on top of the first commit", "impulse check, the checks that failed or warned", "Left to the agent:", "Committed the composed options"}
			if tt.refuse {
				wants = append([]string{"git commit failed (exit status 1): a hook refused the commit. The composed options are staged on top of the first commit: commit them yourself.\n"}, wants...)
			}
			for _, want := range wants {
				if !strings.Contains(said, want) {
					t.Errorf("output lacks %q:\n%s", want, said)
				}
			}
			for _, fragment := range never {
				if strings.Contains(said, fragment) {
					t.Errorf("output holds %q:\n%s", fragment, said)
				}
			}
			if !tt.refuse && strings.Contains(said, "The composed options are staged on top of the first commit") {
				t.Errorf("output says the options are staged, and they were committed:\n%s", said)
			}
			for line := range strings.Lines(said) {
				if strings.HasPrefix(line, "PASS") || strings.HasPrefix(line, "SKIP") {
					t.Errorf("output holds the line %q: only the checks that failed or warned are printed\n%s", line, said)
				}
			}
			if n := strings.Count(said, "Next steps"); n != 1 {
				t.Fatalf("output holds %d lists of next steps, want 1:\n%s", n, said)
			}
			_, list, _ := strings.Cut(said, "Next steps\n")
			steps := []string{"cd " + dir, (&handoff.Agent{}).CommandLine(), "impulse handoff --verify", "git add -A && git commit", "cp .envrc.template .envrc && direnv allow", "overmind start"}
			if tt.refuse {
				steps = slices.DeleteFunc(steps, func(s string) bool { return s == "git add -A && git commit" })
				if strings.Contains(list, ". git add -A && git commit\n") {
					t.Errorf("the list has a step that commits, and the options were left staged:\n%s", list)
				}
			}
			at := 0
			for _, step := range steps {
				i := strings.Index(list[at:], ". "+step+"\n")
				if i < 0 {
					t.Fatalf("the list lacks the step %q after the steps before it:\n%s", step, list)
				}
				at += i
			}
			for line := range strings.Lines(list) {
				if !strings.HasPrefix(line, "  ") {
					t.Errorf("the line %q follows the list's last note:\n%s", line, said)
				}
			}

			if given == nil || !given.Fix {
				t.Errorf("the check ran with %+v, want its fixes (Fix: true)", given)
			}
			if installed != 2 {
				t.Errorf("when the check ran, bun install had run %d time(s) in web, want 2: once for the first commit, once over the options as composed", installed)
			}
			git := func(args ...string) string {
				t.Helper()

				out, err := run.Run(t.Context(), dir, nil, gitCommand, args...)
				if err != nil {
					t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
				}

				return string(out)
			}
			brief, err := os.ReadFile(filepath.Join(dir, handoff.File))
			if err != nil {
				t.Fatalf("the brief: %v", err)
			}
			if !strings.Contains(string(brief), did) {
				t.Errorf("the brief lacks the line done %q:\n%s", did, brief)
			}
			if tt.refuse {
				if status := git("status", "--porcelain"); status != "A  pkg/composed.txt\n" {
					t.Errorf("git status --porcelain = %q, want the option's file staged and nothing else", status)
				}
				if count := strings.TrimSpace(git("rev-list", "--count", "HEAD")); count != "1" {
					t.Errorf("the history holds %s commit(s), want the first alone", count)
				}
				if want := "made these changes and staged them:"; !strings.Contains(string(brief), want) {
					t.Errorf("the brief does not say %q:\n%s", want, brief)
				}
				// The options are staged, so the agent stages and commits nothing.
				if want := ". Do not stage or commit."; !strings.Contains(string(brief), want) {
					t.Errorf("the brief does not say %q:\n%s", want, brief)
				}

				return
			}
			if status := git("status", "--porcelain"); status != "" {
				t.Errorf("git status --porcelain = %q, want a clean tree", status)
			}
			if count := strings.TrimSpace(git("rev-list", "--count", "HEAD")); count != "2" {
				t.Errorf("the history holds %s commit(s), want the first and the option's", count)
			}
			want := "impulse new: tenancy (Customers)\n\nChanged:\n  - " + did + "\nLeft to the agent:\n  - " + skipped
			if got := strings.TrimRight(git("log", "-1", "--format=%B"), "\n"); got != want {
				t.Errorf("the second commit's message mismatch (-want +got):\n%s", cmp.Diff(want, got))
			}
			if want := "made these changes and committed them:"; !strings.Contains(string(brief), want) {
				t.Errorf("the brief does not say %q:\n%s", want, brief)
			}
			// The options are committed, so the agent commits its own work after them.
			if want := ". The command committed its own changes before it wrote this brief"; !strings.Contains(string(brief), want) {
				t.Errorf("the brief does not say %q:\n%s", want, brief)
			}
		})
	}
}

// TestFrameworkPins reads what a rendering pins the framework at from the running build:
// a release its own version for the module and the browser packages, resolved through
// the proxy; a commit its pseudo-version, the browser packages at the ledger's last
// step's release; a checkout build nothing, refused; and under a dev root the zero
// pseudo-version, not resolved, the browser packages at the ledger's last step's release,
// whatever the build.
func TestFrameworkPins(t *testing.T) {
	t.Parallel()

	const (
		release = "v0.4.0"
		commit  = "v0.0.0-20261004053859-89401d630235"
	)
	latestWeb := framework.WebVersion(ledger.Latest())
	tests := []struct {
		name    string
		build   check.Build
		devRoot string
		want    frameworkPin
		wantErr string
	}{
		{name: "a release", build: check.Build{Version: release, FromModule: true}, want: frameworkPin{version: release, web: "0.4.0", resolve: true}},
		{name: "a commit", build: check.Build{Version: commit, FromModule: true}, want: frameworkPin{version: commit, web: latestWeb, resolve: true}},
		{name: "a checkout build stamped by version control", build: check.Build{Version: commit + "+dirty"}, wantErr: "this impulse is a build from a checkout (" + commit + "+dirty), which names no version the module proxy serves"},
		{name: "a checkout build reporting (devel)", build: check.Build{Version: "(devel)"}, wantErr: "this impulse is a build from a checkout ((devel)), which names no version the module proxy serves"},
		{name: "a dev root under a checkout build", build: check.Build{Version: "(devel)"}, devRoot: "../impulse", want: frameworkPin{version: module.ZeroPseudoVersion(""), web: latestWeb}},
		{name: "a dev root under a release", build: check.Build{Version: release, FromModule: true}, devRoot: "../impulse", want: frameworkPin{version: module.ZeroPseudoVersion(""), web: latestWeb}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := frameworkPins(tt.build, tt.devRoot)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("frameworkPins() error = %v, want containing %q", err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("frameworkPins() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, got, cmp.AllowUnexported(frameworkPin{})); diff != "" {
				t.Errorf("frameworkPins() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestComposedOptions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		opts          composedOptions
		want          []transition
		wantErr       string
		wantDescribe  string
		wantReference string
	}{
		{name: "nothing composed", opts: composedOptions{tenantTable: "Tenants"}, wantReference: transition_.TenancyReferenceCandidate},
		{
			name: "tenancy alone", opts: composedOptions{tenancy: true, tenantTable: "Clients"},
			want:         []transition{transition_.Tenancy{Table: "Clients"}},
			wantDescribe: "tenancy (Clients)", wantReference: transition_.TenancyReferenceCandidate,
		},
		{
			name: "tenancy then outlets, in the order given", opts: composedOptions{tenancy: true, tenantTable: "Tenants", outlets: []string{"portal=portal/api", "kiosk=kiosk/api"}, apiOutlets: []string{"machines=machines"}},
			want: []transition{
				transition_.Tenancy{Table: "Tenants"},
				transition_.Outlet{Name: "portal", Prefix: "portal/api", Sessions: true},
				transition_.Outlet{Name: "kiosk", Prefix: "kiosk/api", Sessions: true},
				transition_.Outlet{Name: "machines", Prefix: "machines"},
			},
			wantDescribe:  "tenancy (Tenants), the session outlet portal=portal/api, the session outlet kiosk=kiosk/api, the machine outlet machines=machines",
			wantReference: transition_.ReferenceCandidate,
		},
		{
			name: "sites promote the base and add the rest", opts: composedOptions{tenancy: true, tenantTable: "Tenants", sites: []string{"console", "portal", "kiosk"}},
			want: []transition{
				transition_.Tenancy{Table: "Tenants"},
				transition_.Site{Name: "portal", Existing: "console"},
				transition_.Site{Name: "kiosk"},
			},
			wantDescribe:  "tenancy (Tenants), the sites console, portal, kiosk (the base site becomes console)",
			wantReference: transition_.SitesReference,
		},
		{
			name: "the file store composes after the outlets and before the sites", opts: composedOptions{files: true, apiOutlets: []string{"machines=machines"}, sites: []string{"console", "portal"}},
			want: []transition{
				transition_.Outlet{Name: "machines", Prefix: "machines"},
				transition_.Files{},
				transition_.Site{Name: "portal", Existing: "console"},
			},
			wantDescribe:  "the machine outlet machines=machines, the file store, the sites console, portal (the base site becomes console)",
			wantReference: transition_.SitesReference,
		},
		{name: "one site is no layout", opts: composedOptions{sites: []string{"console"}}, wantErr: "name at least two sites"},
		{name: "an outlet without a prefix", opts: composedOptions{outlets: []string{"portal"}}, wantErr: `--outlet "portal": name the outlet and its prefix`},
		{name: "an API outlet without a name", opts: composedOptions{apiOutlets: []string{"=machines"}}, wantErr: `--api-outlet "=machines"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := tt.opts.transitions()
			switch {
			case tt.wantErr != "":
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("transitions() error = %v, want %q", err, tt.wantErr)
				}

				return
			case err != nil:
				t.Fatalf("transitions() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("transitions() mismatch (-want +got):\n%s", diff)
			}
			if d := tt.opts.describe(); d != tt.wantDescribe {
				t.Errorf("describe() = %q, want %q", d, tt.wantDescribe)
			}
			if r := tt.opts.reference(); r != tt.wantReference {
				t.Errorf("reference() = %q, want %q", r, tt.wantReference)
			}
		})
	}
}
