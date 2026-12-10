package skeleton_test

import (
	"bytes"
	"flag"
	"fmt"
	"go/build"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"golang.org/x/mod/modfile"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/ci"
	"github.com/impulseframework/impulse/cmd/impulse/internal/framework"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/skeletontest"
)

// candidates are the embedded skeletons, each rendered once for the tests that need the tree.
var candidates = []string{"solo", "tenanted", "outlets", "sites"}

// update rewrites the candidates' committed workflows from the render instead of
// comparing: go test ./cmd/impulse/internal/skeleton -update. The candidates are embedded, so the rewritten files
// are read by the next run.
var update = flag.Bool("update", false, "rewrite the candidates' owned workflows under _candidates/*/.github/workflows from the render")

// candidatesDir is where the embedded candidates live in the source tree, beside this
// package, for -update.
const candidatesDir = "_candidates"

// renderCandidate renders one embedded skeleton under its own placeholder module path and
// discovers it.
func renderCandidate(t *testing.T, name string) *app.App {
	t.Helper()

	all, err := skeleton.Candidates()
	if err != nil {
		t.Fatalf("skeleton.Candidates() error = %v", err)
	}
	modulePath := ""
	for _, c := range all {
		if c.Name == name {
			modulePath = c.ModulePath
		}
	}
	if modulePath == "" {
		t.Fatalf("no candidate %q", name)
	}
	dir := t.TempDir()
	skeletontest.Render(t, &skeleton.Options{Version: "v0.1.0", WebVersion: "0.1.0", Candidate: name, Dir: dir, ModulePath: modulePath})
	a, err := app.Discover(dir)
	if err != nil {
		t.Fatalf("app.Discover() error = %v", err)
	}

	return a
}

// jobLine is a job id at the workflow's job indentation: two spaces, the id, a colon.
var jobLine = regexp.MustCompile(`^ {2}([A-Za-z_][A-Za-z0-9_-]*):\s*$`)

// jobIDs reads the top-level job ids of a rendered workflow: every two-space-indented key
// after the jobs: line.
func jobIDs(t *testing.T, workflow []byte) []string {
	t.Helper()

	var ids []string
	inJobs := false
	for _, line := range strings.Split(string(workflow), "\n") {
		if line == "jobs:" {
			inJobs = true

			continue
		}
		if !inJobs {
			continue
		}
		if m := jobLine.FindStringSubmatch(line); m != nil {
			ids = append(ids, m[1])
		}
	}
	if len(ids) == 0 {
		t.Fatal("no job ids read from the rendered workflow")
	}

	return ids
}

// TestChecksAreTheRenderedJobs pins the one place for names: Checks lists exactly the job
// ids Render writes, in order, and every fixed check is among them.
func TestChecksAreTheRenderedJobs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		candidate string
		want      []string
	}{
		{name: "solo", candidate: "solo", want: []string{"title", "go-build", "go-test", "go-test-skipauth", "go-lint", "go-lint-skipauth", "go-vuln", "go-semgrep", "go-check", "go", "angular-web", "web", "image", "secrets", "migrations"}},
		{name: "tenanted", candidate: "tenanted", want: []string{"title", "go-build", "go-test", "go-test-skipauth", "go-lint", "go-lint-skipauth", "go-vuln", "go-semgrep", "go-check", "go", "angular-web", "web", "image", "secrets", "migrations"}},
		{name: "outlets", candidate: "outlets", want: []string{"title", "go-build", "go-test", "go-test-skipauth", "go-lint", "go-lint-skipauth", "go-vuln", "go-semgrep", "go-check", "go", "angular-web", "web", "image", "secrets", "migrations"}},
		{name: "sites", candidate: "sites", want: []string{"title", "go-build", "go-test", "go-test-skipauth", "go-lint", "go-lint-skipauth", "go-vuln", "go-semgrep", "go-check", "go", "angular-console", "angular-portal", "web", "image", "secrets", "migrations"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := renderCandidate(t, tt.candidate)
			rendered, err := ci.Render(a)
			if err != nil {
				t.Fatalf("Render() error = %v", err)
			}
			got := ci.Checks(a)
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("Checks() mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(got, jobIDs(t, rendered)); diff != "" {
				t.Errorf("Checks() and the rendered jobs disagree (-checks +jobs):\n%s", diff)
			}
			for _, fixed := range ci.FixedChecks {
				found := false
				for _, c := range got {
					if c == fixed {
						found = true
					}
				}
				if !found {
					t.Errorf("Checks() lacks the fixed check %q", fixed)
				}
			}
		})
	}
}

// TestRenderEqualsTheCandidates is the golden per candidate: the committed owned
// workflows of every embedded skeleton (ci.yml, ci-cache.yml and security-scan.yml) are
// what the code renders over the rendered tree, byte for byte. A change to a template or
// the pins is a change to the twelve files in the same commit (go test
// ./cmd/impulse/internal/skeleton -update rewrites them).
func TestRenderEqualsTheCandidates(t *testing.T) {
	t.Parallel()

	for _, candidate := range candidates {
		t.Run(candidate, func(t *testing.T) {
			t.Parallel()

			sub, err := skeleton.FS(candidate)
			if err != nil {
				t.Fatalf("skeleton.FS() error = %v", err)
			}
			if _, err := fs.Stat(sub, ".github/codeql-config.yml"); err == nil {
				t.Errorf("the %s candidate still carries .github/codeql-config.yml, which nothing reads", candidate)
			}
			a := renderCandidate(t, candidate)
			for _, file := range ci.Files {
				rendered, err := ci.RenderFile(a, file)
				if err != nil {
					t.Fatalf("RenderFile(%s) error = %v", file, err)
				}
				if *update {
					if err := os.WriteFile(filepath.Join(candidatesDir, candidate, filepath.FromSlash(file)), rendered, 0o600); err != nil {
						t.Fatalf("rewriting the %s candidate's %s: %v", candidate, file, err)
					}

					continue
				}
				committed, err := fs.ReadFile(sub, file)
				if err != nil {
					t.Fatalf("the %s candidate carries no %s: %v", candidate, file, err)
				}
				if diff := cmp.Diff(string(committed), string(rendered)); diff != "" {
					t.Errorf("%s: the committed %s differs from the rendering (-committed +rendered); go test ./cmd/impulse/internal/skeleton -update rewrites it:\n%s", candidate, file, diff)
				}
			}
			if *update {
				return
			}
			d, err := ci.Compare(a)
			if err != nil {
				t.Fatalf("Compare() error = %v", err)
			}
			if d != nil {
				t.Errorf("Compare() over the rendered candidate = %s, want nil", d)
			}
		})
	}
}

// job returns one top-level job of a rendered workflow, from its id line to the line
// before the next job's comment, or an empty string when the workflow has no such job.
func job(workflow []byte, id string) string {
	lines := strings.Split(string(workflow), "\n")
	start := -1
	for i, line := range lines {
		if m := jobLine.FindStringSubmatch(line); len(m) > 1 && m[1] == id {
			start = i

			continue
		}
		if start >= 0 && (strings.HasPrefix(line, "  # ") || i == len(lines)-1) {
			return strings.Join(lines[start:i], "\n")
		}
	}

	return ""
}

// TestWebGate: the workflow carries one web job whatever the workspaces, fixed in name so
// a repository rule can require it: it needs every browser workspace job, in the
// workspaces' order, runs whether they passed or not, and fails on any result but
// success; without a workspace it needs nothing and passes with nothing to check.
func TestWebGate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		dirs      []string
		wantNeeds string
	}{
		{name: "no browser workspace needs nothing", dirs: nil, wantNeeds: ""},
		{name: "the flat workspace", dirs: []string{"web"}, wantNeeds: "    needs:\n      - angular-web\n"},
		{name: "two sites, in the workspaces' order", dirs: []string{"apps/portal/web", "apps/console/web"}, wantNeeds: "    needs:\n      - angular-console\n      - angular-portal\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := &app.App{}
			for _, d := range tt.dirs {
				a.WebApps = append(a.WebApps, app.WebApp{Dir: d})
			}
			rendered, err := ci.Render(a)
			if err != nil {
				t.Fatalf("Render() error = %v", err)
			}
			got := job(rendered, "web")
			if got == "" {
				t.Fatal("the rendered workflow has no web job")
			}
			head := "  web:\n    runs-on: ubuntu-latest\n    timeout-minutes: 5\n    if: ${{ always() }}\n" + tt.wantNeeds + "    steps:\n"
			if !strings.HasPrefix(got, head) {
				t.Errorf("the web job opens with\n%s\nwant\n%s", got, head)
			}
			for _, want := range []string{
				"FAILED: ${{ contains(needs.*.result, 'failure') || contains(needs.*.result, 'cancelled') || contains(needs.*.result, 'skipped') }}",
				`if [ "$FAILED" = "true" ]; then`,
				"exit 1",
			} {
				if !strings.Contains(got, want) {
					t.Errorf("the web job lacks %q:\n%s", want, got)
				}
			}
			if strings.Count(got, "needs:") != min(len(tt.dirs), 1) {
				t.Errorf("needs: appears %d times in the web job, want %d:\n%s", strings.Count(got, "needs:"), min(len(tt.dirs), 1), got)
			}
			if !strings.Contains(string(rendered), "\n  # The browser gate, one fixed name over the per-workspace jobs") {
				t.Error("the web job carries no comment saying what it gates")
			}
		})
	}
}

// TestGoGate: the workflow carries one go job, fixed in name so a repository rule can
// require it, over the Go legs: it needs every leg in GoJobs' order, runs whether they
// passed or not, and fails on any result but success; the legs carry no needs of their
// own, so they run at once.
func TestGoGate(t *testing.T) {
	t.Parallel()

	rendered, err := ci.Render(&app.App{})
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}
	got := job(rendered, "go")
	if got == "" {
		t.Fatal("the rendered workflow has no go job")
	}
	needs := "    needs:\n"
	for _, leg := range ci.GoJobs {
		needs += "      - " + leg + "\n"
	}
	head := "  go:\n    runs-on: ubuntu-latest\n    timeout-minutes: 5\n    if: ${{ always() }}\n" + needs + "    steps:\n"
	if !strings.HasPrefix(got, head) {
		t.Errorf("the go job opens with\n%s\nwant\n%s", got, head)
	}
	for _, want := range []string{
		"FAILED: ${{ contains(needs.*.result, 'failure') || contains(needs.*.result, 'cancelled') || contains(needs.*.result, 'skipped') }}",
		`if [ "$FAILED" = "true" ]; then`,
		"exit 1",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the go job lacks %q:\n%s", want, got)
		}
	}
	if !strings.Contains(string(rendered), "\n  # The Go gate, one fixed name over the go-<leg> jobs") {
		t.Error("the go job carries no comment saying what it gates")
	}
	for _, leg := range ci.GoJobs {
		legJob := job(rendered, leg)
		if legJob == "" {
			t.Errorf("the rendered workflow has no %s job", leg)

			continue
		}
		if strings.Contains(legJob, "needs:") {
			t.Errorf("the %s leg waits on another job; the legs run at once:\n%s", leg, legJob)
		}
	}
}

// TestLargeRunner: the jobs the //impulse:ci line lists under large-runner (the two test
// legs and the image build without a line) run on the runner the CI_LARGE_RUNNER variable
// names and GitHub's standard runner while it is unset, every other job runs on the
// standard runner, the header names them, and a job the workflow does not render, or a
// gate, is refused.
func TestLargeRunner(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		ci      *app.CIDirective
		want    []string
		wantErr string
	}{
		{name: "no line: the test legs and the image build", want: []string{"go-test", "go-test-skipauth", "image"}},
		{name: "a line without large-runner keeps the default", ci: &app.CIDirective{TestCache: boolPtr(true)}, want: []string{"go-test", "go-test-skipauth", "image"}},
		{name: "the line's jobs, any rendered job", ci: &app.CIDirective{LargeRunner: []string{"go-build", "angular-web", "secrets"}}, want: []string{"go-build", "angular-web", "secrets"}},
		{name: "none", ci: &app.CIDirective{LargeRunner: []string{}}, want: nil},
		{name: "a job the workflow does not render", ci: &app.CIDirective{File: "main.go", Line: 3, LargeRunner: []string{"go-test", "angular-portal"}}, wantErr: `main.go:3: //impulse:ci large-runner names "angular-portal", which the workflow does not render; the jobs are title, go-build, go-test, go-test-skipauth, go-lint, go-lint-skipauth, go-vuln, go-semgrep, go-check, angular-web, image, secrets, migrations`},
		{name: "a gate", ci: &app.CIDirective{File: "main.go", Line: 3, LargeRunner: []string{"go"}}, wantErr: "main.go:3: //impulse:ci large-runner names go, a gate, which runs nothing"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := &app.App{WebApps: []app.WebApp{{Dir: "web"}}, CI: tt.ci}
			settings, err := ci.SettingsOf(a)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("SettingsOf() error = %v, want containing %q", err, tt.wantErr)
				}
				if _, err := ci.Render(a); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("Render() error = %v, want containing %q", err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("SettingsOf() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, settings.LargeRunner, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("SettingsOf().LargeRunner mismatch (-want +got):\n%s", diff)
			}
			for _, file := range ci.Files {
				rendered, err := ci.RenderFile(a, file)
				if err != nil {
					t.Fatalf("RenderFile(%s) error = %v", file, err)
				}
				const large = "    runs-on: ${{ vars." + ci.LargeRunnerVariable + " || '" + ci.StandardRunner + "' }}\n"
				onLarge := 0
				for _, id := range jobIDs(t, rendered) {
					j := job(rendered, id)
					if j == "" {
						t.Fatalf("%s: no %s job", file, id)
					}
					if got, want := strings.Contains(j, large), slices.Contains(tt.want, id); got != want {
						t.Errorf("%s: %s runs on the larger runner = %v, want %v:\n%s", file, id, got, want, j)
					}
					if !slices.Contains(tt.want, id) && !strings.Contains(j, "    runs-on: "+ci.StandardRunner+"\n") {
						t.Errorf("%s: %s does not run on the standard runner:\n%s", file, id, j)
					}
					if slices.Contains(tt.want, id) {
						onLarge++
					}
				}
				if strings.Count(string(rendered), large) != onLarge {
					t.Errorf("%s: the larger runner's runs-on appears %d times, want %d", file, strings.Count(string(rendered), large), onLarge)
				}
			}
			rendered, err := ci.Render(a)
			if err != nil {
				t.Fatalf("Render() error = %v", err)
			}
			header := header(t, rendered)
			switch {
			case len(tt.want) == 0 && !strings.Contains(header, "Every job runs on GitHub's standard\n# runner (the application's //impulse:ci line says large-runner=none)"):
				t.Errorf("the header does not say every job is on the standard runner:\n%s", header)
			case len(tt.want) > 0 && !strings.Contains(header, ci.List(tt.want)+" run"):
				t.Errorf("the header does not name %s:\n%s", ci.List(tt.want), header)
			case !strings.Contains(header, "variable "+ci.LargeRunnerVariable) && len(tt.want) > 0:
				t.Errorf("the header says nothing of the variable %s", ci.LargeRunnerVariable)
			}
		})
	}
}

func boolPtr(b bool) *bool { return &b }

// header is the comment block before the workflow's name line.
func header(t *testing.T, rendered []byte) string {
	t.Helper()

	before, _, found := bytes.Cut(rendered, []byte("\nname: CI\n"))
	if !found {
		t.Fatal("the rendered workflow has no name line")
	}

	return string(before)
}

// TestTestCache: the test legs run every test (go test -count=1) unless the line says
// test-cache=on, and then they restore the files' modification times from git before
// the run, so Go's cached results can match; the cache-filling workflow's test jobs run
// the same command, with the modification times restored when the results are reused.
// The header says which.
func TestTestCache(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		ci   *app.CIDirective
		on   bool
	}{
		{name: "no line: off"},
		{name: "off", ci: &app.CIDirective{TestCache: boolPtr(false)}},
		{name: "on", ci: &app.CIDirective{TestCache: boolPtr(true)}, on: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := &app.App{WebApps: []app.WebApp{{Dir: "web"}}, CI: tt.ci}
			settings, err := ci.SettingsOf(a)
			if err != nil {
				t.Fatalf("SettingsOf() error = %v", err)
			}
			if settings.TestCache != tt.on {
				t.Errorf("SettingsOf().TestCache = %v, want %v", settings.TestCache, tt.on)
			}
			pr, err := ci.Render(a)
			if err != nil {
				t.Fatalf("Render() error = %v", err)
			}
			cache, err := ci.RenderFile(a, ci.CacheFile)
			if err != nil {
				t.Fatalf("RenderFile(CacheFile) error = %v", err)
			}
			const mtimes = "      - name: Restore the files' modification times from git\n"
			for leg, want := range map[string]string{"go-test": "        run: go test -race -count=1 -timeout 20m ./...\n", "go-test-skipauth": "        run: go test -race -count=1 -timeout 20m -tags skipAuth ./...\n"} {
				if tt.on {
					want = strings.Replace(want, "-count=1 ", "", 1)
				}
				j := job(pr, leg)
				if !strings.Contains(j, want) {
					t.Errorf("%s lacks %q:\n%s", leg, want, j)
				}
				if strings.Contains(j, mtimes) != tt.on {
					t.Errorf("%s restores the modification times = %v, want %v:\n%s", leg, !tt.on, tt.on, j)
				}
				warm := job(cache, leg)
				if warm == "" {
					t.Fatalf("the cache-filling workflow has no %s job", leg)
				}
				if !strings.Contains(warm, want) || !strings.Contains(warm, "TESTCONTAINERS_RYUK_DISABLED") || !strings.Contains(warm, "fetch-depth: 0") {
					t.Errorf("the cache-filling %s does not run the tests as the pull request's does (%q):\n%s", leg, want, warm)
				}
				if strings.Contains(warm, mtimes) != tt.on {
					t.Errorf("the cache-filling %s restores the modification times = %v, want %v:\n%s", leg, !tt.on, tt.on, warm)
				}
			}
			header := header(t, pr)
			if want := "test results are not\n# reused (go test -count=1)"; strings.Contains(header, want) == tt.on {
				t.Errorf("the header says %q = %v, want %v", want, !tt.on, tt.on)
			}
			if want := "(here they are: the line says test-cache=on)"; strings.Contains(header, want) != tt.on {
				t.Errorf("the header says %q = %v, want %v", want, !tt.on, tt.on)
			}
		})
	}
}

// TestDefaultBranch: the cache-filling workflow runs on main, master and the patch lines
// unless the //impulse:ci line declares the default branch, and then on that branch and
// the patch lines.
func TestDefaultBranch(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		ci   *app.CIDirective
		want string
	}{
		{name: "no line", want: "    branches: [main, master, 'patch/**']\n"},
		{name: "a line without the setting", ci: &app.CIDirective{TestCache: boolPtr(true)}, want: "    branches: [main, master, 'patch/**']\n"},
		{name: "a declared default branch", ci: &app.CIDirective{DefaultBranch: "trunk"}, want: "    branches: [trunk, 'patch/**']\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := &app.App{WebApps: []app.WebApp{{Dir: "web"}}, CI: tt.ci}
			settings, err := ci.SettingsOf(a)
			if err != nil {
				t.Fatalf("SettingsOf() error = %v", err)
			}
			cache, err := ci.RenderFile(a, ci.CacheFile)
			if err != nil {
				t.Fatalf("RenderFile(CacheFile) error = %v", err)
			}
			if !strings.Contains(string(cache), "  push:\n"+tt.want) {
				t.Errorf("the cache-filling workflow's trigger lacks %q:\n%s", tt.want, cache)
			}
			if want := "[" + strings.Join(settings.DefaultBranches, ", ") + ", 'patch/**']"; !strings.Contains(tt.want, want) {
				t.Errorf("SettingsOf().DefaultBranches = %v, not what the trigger names", settings.DefaultBranches)
			}
			if pr, err := ci.Render(a); err != nil || strings.Contains(string(pr), "branches:") {
				t.Errorf("the pull request workflow names branches, or did not render: %v", err)
			}
		})
	}
}

// TestCacheSteps: the Go legs restore the Go caches from the lineage CachedJobs names
// (their own for go-build and the test legs, go-build's for the lint legs, go-vuln and
// go-check), the ones that save do so only when their go.sum had no entry, the rest
// restore nothing, setup-go's own cache is off wherever the caches are restored, and the
// cache-filling workflow saves under the commit's key in every Go job.
func TestCacheSteps(t *testing.T) {
	t.Parallel()

	a := &app.App{WebApps: []app.WebApp{{Dir: "web"}}}
	pr, err := ci.Render(a)
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}
	cache, err := ci.RenderFile(a, ci.CacheFile)
	if err != nil {
		t.Fatalf("RenderFile(CacheFile) error = %v", err)
	}
	const restore = "      - name: Restore the Go caches\n"
	const save = "      - name: Save the Go caches\n"
	plan := map[string]ci.CachedJob{}
	for _, c := range ci.CachedJobs {
		plan[c.Job] = c
	}
	for _, id := range jobIDs(t, pr) {
		j := job(pr, id)
		c, cached := plan[id]
		if strings.Contains(j, restore) != cached {
			t.Errorf("%s restores the Go caches = %v, want %v:\n%s", id, !cached, cached, j)
		}
		if strings.Contains(j, "          cache: false\n") != cached {
			t.Errorf("%s turns setup-go's cache off = %v, want %v:\n%s", id, !cached, cached, j)
		}
		if !cached {
			if strings.Contains(j, save) {
				t.Errorf("%s saves the Go caches:\n%s", id, j)
			}

			continue
		}
		key := "          key: " + c.From + "-${{ runner.os }}-${{ hashFiles('go.sum') }}-${{ github.sha }}\n"
		keys := "          restore-keys: |\n            " + c.From + "-${{ runner.os }}-${{ hashFiles('go.sum') }}-\n            " + c.From + "-${{ runner.os }}-\n"
		if !strings.Contains(j, key) || !strings.Contains(j, keys) {
			t.Errorf("%s restores from a lineage other than %s's:\n%s", id, c.From, j)
		}
		if strings.Contains(j, save) != c.Saves {
			t.Errorf("%s saves the Go caches = %v, want %v:\n%s", id, !c.Saves, c.Saves, j)
		}
		if c.Saves {
			cond := "        if: ${{ !cancelled() && !startsWith(steps.go-cache.outputs.cache-matched-key, format('" + id + "-{0}-{1}-', runner.os, hashFiles('go.sum'))) }}\n"
			if !strings.Contains(j, cond) {
				t.Errorf("%s saves without the condition %q:\n%s", id, cond, j)
			}
			if !strings.HasSuffix(strings.TrimRight(j, "\n"), "          key: ${{ steps.go-cache.outputs.cache-primary-key }}") {
				t.Errorf("%s does not end with the save:\n%s", id, j)
			}
		}
	}
	wantWarm := []string{"go-build", "go-test", "go-test-skipauth"}
	if diff := cmp.Diff(wantWarm, jobIDs(t, cache)); diff != "" {
		t.Errorf("the cache-filling workflow's jobs mismatch (-want +got):\n%s", diff)
	}
	for _, id := range wantWarm {
		j := job(cache, id)
		if !strings.Contains(j, restore) || !strings.Contains(j, save) || !strings.Contains(j, "        if: ${{ !cancelled() }}\n") {
			t.Errorf("the cache-filling %s does not restore and save unconditionally:\n%s", id, j)
		}
		if !strings.Contains(j, "          key: "+id+"-${{ runner.os }}-${{ hashFiles('go.sum') }}-${{ github.sha }}\n") {
			t.Errorf("the cache-filling %s saves under another job's key:\n%s", id, j)
		}
	}
	for _, text := range []string{"    branches: [main, master, 'patch/**']\n", "  group: ci-cache-${{ github.ref }}\n", "permissions: {}\n"} {
		if !strings.Contains(string(cache), text) {
			t.Errorf("the cache-filling workflow lacks %q", text)
		}
	}
	// The image build is not cached: a plain docker build, no builder of its own.
	prImage := job(pr, "image")
	if !strings.Contains(prImage, `        run: docker build --build-arg VERSION=ci --build-arg COMMIT="$GITHUB_SHA" --build-arg PROGRAMS= $BUILD_INPUTS -t application:ci .`+"\n") || strings.Contains(prImage, "buildx") || strings.Contains(prImage, "cache") {
		t.Errorf("the image job is not the plain build:\n%s", prImage)
	}
}

// TestLintJobs: the two lint jobs restore go-build's Go caches alone (golangci-lint loads
// every package through the compile the build leg saved, so a dependency change no longer
// runs it cold past its timeout), with setup-go's own cache off and no save of their own,
// and run golangci-lint at the pinned version with the five-minute timeout, the skipAuth
// leg with its tag.
func TestLintJobs(t *testing.T) {
	t.Parallel()

	pr, err := ci.Render(&app.App{WebApps: []app.WebApp{{Dir: "web"}}})
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}
	tests := []struct {
		name string
		job  string
		args string
	}{
		{name: "without tags", job: "go-lint", args: "--timeout 5m"},
		{name: "with skipAuth", job: "go-lint-skipauth", args: "--timeout 5m --build-tags skipAuth"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			j := job(pr, tt.job)
			if j == "" {
				t.Fatalf("the workflow has no %s job", tt.job)
			}
			for _, want := range []string{
				"          go-version-file: go.mod\n          cache: false\n",
				"      - name: Restore the Go caches\n",
				"          key: go-build-${{ runner.os }}-${{ hashFiles('go.sum') }}-${{ github.sha }}\n",
				"          restore-keys: |\n            go-build-${{ runner.os }}-${{ hashFiles('go.sum') }}-\n            go-build-${{ runner.os }}-\n",
				"        uses: golangci/golangci-lint-action@",
				"          version: " + ci.GolangciLint + "\n          args: " + tt.args + "\n",
			} {
				if !strings.Contains(j, want) {
					t.Errorf("%s lacks %q:\n%s", tt.job, want, j)
				}
			}
			for _, unwanted := range []string{"Save the Go caches", "cache-dependency-path"} {
				if strings.Contains(j, unwanted) {
					t.Errorf("%s carries %q:\n%s", tt.job, unwanted, j)
				}
			}
			if strings.Index(j, "      - name: Restore the Go caches\n") > strings.Index(j, "golangci/golangci-lint-action@") {
				t.Errorf("%s restores the Go caches after golangci-lint ran:\n%s", tt.job, j)
			}
		})
	}
}

// The comment over the check job, and how it ends for an application with one browser
// workspace and with several.
const (
	checkJobComment            = "  # impulse check with its regeneration (the generators start the Spanner emulator in a container, which the runner has), failing on a tree the checks changed, since what they regenerated or rewrote is not committed. It restores go-build's Go caches, as go-vuln does, and saves nothing."
	oneWorkspaceInstalled      = " The browser workspace is installed first (bun ci, as its own job installs it), since the check holds the browser files to the prettier a workspace pins and the formatter comes with the install: without it the check would say it was not run, and an unformatted file would pass."
	severalWorkspacesInstalled = " The browser workspaces are installed first (bun ci, as their own jobs install them), since the check holds the browser files to the prettier a workspace pins and the formatter comes with the install: without it the check would say it was not run, and an unformatted file would pass."
)

// TestCheckJobInstallsTheWorkspaces: go-check, the job that runs impulse check, installs
// every browser workspace before the check, with Bun at the pinned version and the
// lockfile's exact install the workspace's own job uses, so the check's prettier check
// runs there: the formatter comes with the install, and a workspace left uninstalled is
// one the check says it did not read, which fails nothing. An application without a
// browser workspace installs nothing.
func TestCheckJobInstallsTheWorkspaces(t *testing.T) {
	t.Parallel()

	const (
		bun   = "      - uses: oven-sh/setup-bun@"
		check = "      - name: impulse check\n        run: go tool impulse check\n"
	)
	tests := []struct {
		name       string
		a          func(t *testing.T) *app.App
		workspaces []string
	}{
		{name: "the flat workspace", a: func(t *testing.T) *app.App { return renderCandidate(t, "solo") }, workspaces: []string{"web"}},
		{name: "a workspace per site", a: func(t *testing.T) *app.App { return renderCandidate(t, "sites") }, workspaces: []string{"apps/console/web", "apps/portal/web"}},
		{name: "no browser workspace", a: func(*testing.T) *app.App { return &app.App{} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pr, err := ci.Render(tt.a(t))
			if err != nil {
				t.Fatalf("Render() error = %v", err)
			}
			j := job(pr, "go-check")
			at := strings.Index(j, check)
			if at < 0 {
				t.Fatalf("go-check does not run impulse check:\n%s", j)
			}
			if strings.Contains(j, "--only") || strings.Contains(j, "--fix") {
				t.Errorf("go-check runs a part of impulse check, or lets it rewrite files:\n%s", j)
			}
			if len(tt.workspaces) == 0 {
				if strings.Contains(j, "setup-bun") || strings.Contains(j, "bun ci") {
					t.Errorf("go-check installs a browser workspace the application does not have:\n%s", j)
				}

				return
			}
			setup := strings.Index(j, bun)
			if setup < 0 || !strings.Contains(j, bun[:len(bun)-1]+"@0c5077e51419868618aeaa5fe8019c62421857d6 # v2.2.0\n        with:\n          bun-version: "+ci.Bun+"\n") {
				t.Fatalf("go-check does not set Bun up at the pinned version:\n%s", j)
			}
			last := setup
			for _, dir := range tt.workspaces {
				install := "      - name: Install the browser workspace at " + dir + "\n"
				run := "        working-directory: " + dir + "\n        run: bun ci\n"
				i := strings.Index(j, install)
				switch {
				case i < 0 || !strings.Contains(j[i:], run) || strings.Index(j[i:], run) > strings.Index(j[i+1:]+"      - ", "      - ")+1:
					t.Errorf("go-check does not install the workspace at %s from its lockfile:\n%s", dir, j)
				case i < last:
					t.Errorf("go-check installs the workspace at %s out of the workspaces' order, or before Bun is set up:\n%s", dir, j)
				case i > at:
					t.Errorf("go-check installs the workspace at %s after impulse check ran, so its prettier check read nothing there:\n%s", dir, j)
				}
				last = i
			}
			if got := strings.Count(j, "        run: bun ci\n"); got != len(tt.workspaces) {
				t.Errorf("go-check runs bun ci %d time(s), want once per workspace (%d):\n%s", got, len(tt.workspaces), j)
			}
		})
	}
}

// TestSecurityScan: the scan workflow runs on the daily schedule and on demand, carries
// the four jobs (refs, then go-vuln and image over the refs, then the report over both),
// restores go-build's caches in go-vuln and saves nothing, runs govulncheck and Grype as
// the pull request does, names the fixed issue title, and reads the //impulse:ci line's
// runner choice for the two legs while refs and report stay on the standard runner.
func TestSecurityScan(t *testing.T) {
	t.Parallel()

	const large = "    runs-on: ${{ vars." + ci.LargeRunnerVariable + " || '" + ci.StandardRunner + "' }}\n"
	tests := []struct {
		name string
		ci   *app.CIDirective
		// onLarge are the scan's jobs on the larger runner.
		onLarge []string
	}{
		{name: "no line: image on the larger runner", onLarge: []string{"image"}},
		{name: "the line moves go-vuln too", ci: &app.CIDirective{LargeRunner: []string{"go-vuln", "image"}}, onLarge: []string{"go-vuln", "image"}},
		{name: "none: every job on the standard runner", ci: &app.CIDirective{LargeRunner: []string{}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := &app.App{WebApps: []app.WebApp{{Dir: "web"}}, CI: tt.ci}
			scan, err := ci.RenderFile(a, ci.ScanFile)
			if err != nil {
				t.Fatalf("RenderFile(ScanFile) error = %v", err)
			}
			if diff := cmp.Diff([]string{"refs", "go-vuln", "image", "report"}, jobIDs(t, scan)); diff != "" {
				t.Errorf("the scan's jobs mismatch (-want +got):\n%s", diff)
			}
			for _, want := range []string{
				"name: Security scan\n",
				"on:\n  schedule:\n    - cron: '" + ci.ScanSchedule + "'\n  workflow_dispatch:\n",
				"concurrency:\n  group: security-scan-${{ github.ref }}\n",
				"\npermissions: {}\n",
				"'" + ci.ScanIssueTitle + "'",
				"gh release view --json tagName --jq .tagName",
				"gh issue create --title \"$TITLE\"",
				"gh issue close \"$open\"",
			} {
				if !strings.Contains(string(scan), want) {
					t.Errorf("the scan lacks %q", want)
				}
			}
			if strings.Contains(string(scan), "pull_request") || strings.Contains(string(scan), "uses: ./") || strings.Contains(string(scan), "workflow_call") {
				t.Error("the scan runs on a pull request or calls another workflow")
			}
			for _, leg := range []string{"go-vuln", "image"} {
				j := job(scan, leg)
				for _, want := range []string{
					"    name: " + leg + " (${{ matrix.ref || 'the default branch' }})\n",
					"    needs: refs\n",
					"    strategy:\n      fail-fast: false\n      matrix:\n        ref: ${{ fromJSON(needs.refs.outputs.refs) }}\n",
					"          ref: ${{ matrix.ref }}\n",
				} {
					if !strings.Contains(j, want) {
						t.Errorf("the scan's %s lacks %q:\n%s", leg, want, j)
					}
				}
				if got, want := strings.Contains(j, large), slices.Contains(tt.onLarge, leg); got != want {
					t.Errorf("the scan's %s runs on the larger runner = %v, want %v:\n%s", leg, got, want, j)
				}
			}
			vuln := job(scan, "go-vuln")
			if !strings.Contains(vuln, "          key: go-build-${{ runner.os }}-${{ hashFiles('go.sum') }}-${{ github.sha }}\n") || strings.Contains(vuln, "Save the Go caches") {
				t.Errorf("the scan's go-vuln does not restore go-build's caches alone:\n%s", vuln)
			}
			if !strings.Contains(vuln, "go run golang.org/x/vuln/cmd/govulncheck@"+ci.Govulncheck+" ./...\n") || !strings.Contains(vuln, "go run golang.org/x/vuln/cmd/govulncheck@"+ci.Govulncheck+" -tags skipAuth ./...\n") {
				t.Errorf("the scan's go-vuln does not run govulncheck as the pull request does:\n%s", vuln)
			}
			image := job(scan, "image")
			if !strings.Contains(image, "      - name: Grype\n") || !strings.Contains(image, "          fail-build: true\n          severity-cutoff: high\n") || strings.Contains(image, "hadolint") {
				t.Errorf("the scan's image does not run Grype as the pull request does, or runs hadolint:\n%s", image)
			}
			report := job(scan, "report")
			for _, want := range []string{
				"    if: ${{ always() }}\n",
				"    needs:\n      - go-vuln\n      - image\n",
				"      issues: write\n",
				"      contents: read\n",
				"      FAILED: ${{ contains(needs.*.result, 'failure') }}\n",
				"      PASSED: ${{ !contains(needs.*.result, 'failure') && !contains(needs.*.result, 'cancelled') && !contains(needs.*.result, 'skipped') }}\n",
				"actions/runs/$GITHUB_RUN_ID/jobs",
			} {
				if !strings.Contains(report, want) {
					t.Errorf("the scan's report lacks %q:\n%s", want, report)
				}
			}
			for _, id := range []string{"refs", "report"} {
				if !strings.Contains(job(scan, id), "    runs-on: "+ci.StandardRunner+"\n") {
					t.Errorf("the scan's %s is not on the standard runner:\n%s", id, job(scan, id))
				}
			}
		})
	}
}

// TestBuildInputs: the image job of the pull request workflow and of the scan read the
// build's inputs from the Dockerfile in the same step (every ARG without a default as ci,
// VERSION, COMMIT and PROGRAMS aside, every mounted build secret from a placeholder) and
// pass them to docker build.
func TestBuildInputs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		file string
		// commit is how the docker build names the commit it builds.
		commit string
	}{
		{name: "the pull request workflow", file: ci.File, commit: `"$GITHUB_SHA"`},
		{name: "the security scan", file: ci.ScanFile, commit: `"$(git rev-parse HEAD)"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rendered, err := ci.RenderFile(&app.App{WebApps: []app.WebApp{{Dir: "web"}}}, tt.file)
			if err != nil {
				t.Fatalf("RenderFile(%s) error = %v", tt.file, err)
			}
			image := job(rendered, "image")
			if image == "" {
				t.Fatalf("%s has no image job", tt.file)
			}
			for _, want := range []string{
				"      - name: The build inputs the Dockerfile declares\n",
				"        id: build-inputs\n        if: steps.dockerfile.outputs.present == 'true'\n",
				`grep -E '^ARG [A-Z_][A-Z0-9_]*$' Dockerfile`,
				`case "$name" in VERSION|COMMIT|PROGRAMS) continue ;; esac`,
				`flags="$flags --build-arg $name=ci"`,
				`grep -oE -- '--mount=type=secret,[^ ]*' Dockerfile`,
				`printf 'ci' > "$RUNNER_TEMP/secrets/$name"`,
				`flags="$flags --secret id=$name,src=$RUNNER_TEMP/secrets/$name"`,
				`echo "flags=${flags# }" >> "$GITHUB_OUTPUT"`,
				"          BUILD_INPUTS: ${{ steps.build-inputs.outputs.flags }}\n",
				"        run: docker build --build-arg VERSION=ci --build-arg COMMIT=" + tt.commit + " --build-arg PROGRAMS= $BUILD_INPUTS -t application:ci .\n",
			} {
				if !strings.Contains(image, want) {
					t.Errorf("%s's image job lacks %q:\n%s", tt.file, want, image)
				}
			}
			if strings.Index(image, "id: build-inputs") > strings.Index(image, "      - name: docker build\n") {
				t.Errorf("%s's image job derives the build inputs after the build:\n%s", tt.file, image)
			}
		})
	}
}

// TestPrograms: the docker build line of the pull request workflow and of the scan
// passes the shipped programs as PROGRAMS, composed from the ShipsProgram declarations of
// every site's outlets, one word per program (<dir>=<os>/<arch>[,<os>/<arch>...]) in
// declaration order across the outlets in profile order, quoted; empty, and unquoted,
// when no outlet ships one. The step reading the Dockerfile's build arguments skips
// PROGRAMS, so the build never takes the placeholder for it, and the line says where the
// value comes from.
func TestPrograms(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		generators []*app.Generator
		want       string
	}{
		{
			name:       "no outlet ships a program",
			generators: []*app.Generator{siteGenerator(".", machineOutlet("machines"))},
			want:       "--build-arg PROGRAMS=",
		},
		{
			name:       "one program on one platform",
			generators: []*app.Generator{siteGenerator(".", machineOutlet("machines", shipsProgram("cmd/sensor", "linux/amd64")))},
			want:       `--build-arg PROGRAMS="cmd/sensor=linux/amd64"`,
		},
		{
			name: "two programs on two platforms each, in declaration order",
			generators: []*app.Generator{siteGenerator(".",
				machineOutlet("machines", shipsProgram("cmd/sensor", "linux/amd64", "linux/arm64")),
				machineOutlet("beacons", shipsProgram("cmd/beacon", "darwin/arm64", "linux/amd64")),
			)},
			want: `--build-arg PROGRAMS="cmd/sensor=linux/amd64,linux/arm64 cmd/beacon=darwin/arm64,linux/amd64"`,
		},
		{
			name: "the programs of two sites, in the sites' order",
			generators: []*app.Generator{
				siteGenerator("apps/portal", machineOutlet("machines", shipsProgram("cmd/sensor", "linux/amd64"))),
				siteGenerator("apps/console", machineOutlet("machines", shipsProgram("cmd/beacon", "linux/arm64"))),
			},
			want: `--build-arg PROGRAMS="cmd/sensor=linux/amd64 cmd/beacon=linux/arm64"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			for _, file := range []string{ci.File, ci.ScanFile} {
				rendered, err := ci.RenderFile(&app.App{Generators: tt.generators}, file)
				if err != nil {
					t.Fatalf("RenderFile(%s) error = %v", file, err)
				}
				image := job(rendered, "image")
				if image == "" {
					t.Fatalf("%s has no image job", file)
				}
				if !strings.Contains(image, " "+tt.want+" $BUILD_INPUTS ") {
					t.Errorf("%s's docker build does not pass %s:\n%s", file, tt.want, image)
				}
				for _, want := range []string{
					`case "$name" in VERSION|COMMIT|PROGRAMS) continue ;; esac`,
					"        # PROGRAMS is the shipped programs the Dockerfile compiles into the image",
					"ShipsProgram declarations",
				} {
					if !strings.Contains(image, want) {
						t.Errorf("%s's image job lacks %q:\n%s", file, want, image)
					}
				}
			}
		})
	}
}

// siteGenerator is a site generator under dir (its resource package, handlers and routes
// all under it: "." is the flat layout, apps/<site> a site), with the given outlet
// declarations after the default outlet.
func siteGenerator(dir string, outlets ...app.Call) *app.Generator {
	str := func(s string) app.Arg {
		return app.Arg{Kind: app.ArgString, Str: s}
	}
	g := &app.Generator{
		File:               path.Join(dir, "cmd/generate/main.go"),
		ResourcePackageDir: path.Join(dir, "pkg/resources"),
		Options: []app.Call{
			{Name: "GenerateHandlers", Args: []app.Arg{str(path.Join(dir, "pkg/app"))}},
			{Name: "GenerateRouter"},
			{Name: "GenerateRoutes", Args: []app.Arg{str(path.Join(dir, "pkg/router")), str("api")}},
		},
	}
	g.Options = append(g.Options, outlets...)

	return g
}

// machineOutlet is a WithRouterOutlet declaration of a machine outlet (one with Tokens)
// named name, with the ShipsProgram options.
func machineOutlet(name string, programs ...app.Arg) app.Call {
	args := []app.Arg{
		{Kind: app.ArgString, Str: name},
		{Kind: app.ArgString, Str: name},
		{Kind: app.ArgCall, Call: &app.Call{Name: "Tokens", Args: []app.Arg{{Kind: app.ArgString, Str: "example.com/ci/pkg/auth/machines"}}}},
	}
	args = append(args, programs...)

	return app.Call{Name: "WithRouterOutlet", Args: args}
}

// shipsProgram is a ShipsProgram option naming the program's directory and, in a
// Platforms option, its platforms.
func shipsProgram(dir string, platforms ...string) app.Arg {
	call := &app.Call{Name: "Platforms"}
	for _, p := range platforms {
		call.Args = append(call.Args, app.Arg{Kind: app.ArgString, Str: p})
	}

	return app.Arg{Kind: app.ArgCall, Call: &app.Call{Name: "ShipsProgram", Args: []app.Arg{{Kind: app.ArgString, Str: dir}, {Kind: app.ArgCall, Call: call}}}}
}

// TestMigrationsRunBedrockFromItsOwnModule: the migrations job reads the bedrock pin from
// the placement and runs bedrock at it from BedrockModule, which is the path bedrock's own
// go.mod declares (written out here, so the constant is held to it) and never a path under
// this module's. bedrock is another repository's, and the Go toolchain looks for a path
// under this module's inside this repository, where there is no bedrock, so a step
// written that way fails every pull request of a registered application.
func TestMigrationsRunBedrockFromItsOwnModule(t *testing.T) {
	t.Parallel()

	rendered, err := ci.Render(&app.App{})
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}
	migrations := job(rendered, "migrations")
	if migrations == "" {
		t.Fatal("the rendered workflow has no migrations job")
	}
	for _, want := range []string{
		`          pin="$(jq -r '.bedrockVersion // empty' infrastructure/placement.json)"` + "\n",
		`          go run github.com/impulseframework/bedrock@"$pin" migration check`,
		`          go run ` + ci.BedrockModule + `@"$pin" migration check`,
	} {
		if !strings.Contains(migrations, want) {
			t.Errorf("the migrations job lacks %q:\n%s", want, migrations)
		}
	}
	if ci.BedrockModule == framework.Module || strings.HasPrefix(ci.BedrockModule, framework.Module+"/") {
		t.Errorf("BedrockModule is %s, a path under this module's (%s); bedrock is the module of its own repository and is fetched by the path its go.mod declares", ci.BedrockModule, framework.Module)
	}
}

// fetchedCommand reads every go run, go install or go get of a package at a version
// (<package>@<version>) out of a rendered workflow, a step's or one the header tells a
// person to run: the verb, its flags and the package, each fetched by the path written
// there. It reads a command written on one line with flags that carry no separate value.
var fetchedCommand = regexp.MustCompile(`\bgo (run|install|get)((?: -\S+)*) ["']?([A-Za-z0-9._~/-]+)@`)

// TestFetchedCommandsOfThisModuleExist: a package the rendered workflows fetch by a path
// under this module's is a package of this repository, and one they run (go run, go
// install, go get -tool) is a command here, a directory holding a main package. A path
// under this module's that names nothing here is a command that lives in another
// repository and is written with a path it does not have. No render sees that, and
// neither does the comparison with the candidates, since they are rendered from the same
// template; the job fails when it runs, and a line behind a condition runs late (the
// migrations job's last step ends before its bedrock line until the application is
// registered).
func TestFetchedCommandsOfThisModuleExist(t *testing.T) {
	t.Parallel()

	// The package's directory is four below the module's root.
	root := filepath.Join("..", "..", "..", "..")
	goMod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatalf("reading the framework's go.mod: %v", err)
	}
	if got := modfile.ModulePath(goMod); got != framework.Module {
		t.Fatalf("the go.mod four directories up declares module %q, want %s: the test reads the framework's own tree", got, framework.Module)
	}
	var fetched []string
	for _, file := range ci.Files {
		rendered, err := ci.RenderFile(&app.App{WebApps: []app.WebApp{{Dir: "web"}}}, file)
		if err != nil {
			t.Fatalf("RenderFile(%s) error = %v", file, err)
		}
		for _, m := range fetchedCommand.FindAllStringSubmatch(string(rendered), -1) {
			verb, flags, fetchedPackage := m[1], m[2], m[3]
			fetched = append(fetched, fetchedPackage)
			dir, inside := strings.CutPrefix(fetchedPackage, framework.Module+"/")
			switch {
			case fetchedPackage == framework.Module:
				dir = "."
			case !inside:
				continue
			}
			pkg, err := build.ImportDir(filepath.Join(root, filepath.FromSlash(dir)), 0)
			if err != nil {
				t.Errorf("%s fetches %s, a path under this module's (%s) that names no package of this repository (%v); a command of another repository is fetched by its own module path", file, fetchedPackage, framework.Module, err)

				continue
			}
			// go get adds a requirement and runs nothing, unless it adds a tool.
			runs := verb != "get" || strings.Contains(flags, " -tool")
			if runs && !pkg.IsCommand() {
				t.Errorf("%s fetches %s to run it, which is package %s here and not a command", file, fetchedPackage, pkg.Name)
			}
		}
	}
	// The commands the jobs are known to fetch are among those read, so a change to how a
	// step is written cannot leave this test reading nothing.
	for _, want := range []string{ci.BedrockModule, "golang.org/x/vuln/cmd/govulncheck"} {
		if !slices.Contains(fetched, want) {
			t.Errorf("the commands read from the rendered workflows lack %s, which a job fetches; read: %s", want, strings.Join(fetched, ", "))
		}
	}
}

// TestTitleTypes: the title job accepts exactly TitleTypes, in their order, so the list
// bedrock reads for release-please's sections is the list the check enforces.
func TestTitleTypes(t *testing.T) {
	t.Parallel()

	rendered, err := ci.Render(&app.App{})
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}
	title := job(rendered, "title")
	_, after, found := strings.Cut(title, "          types: |\n")
	if !found {
		t.Fatalf("the title job lists no types:\n%s", title)
	}
	var got []string
	for _, line := range strings.Split(after, "\n") {
		if !strings.HasPrefix(line, "            ") {
			break
		}
		got = append(got, strings.TrimSpace(line))
	}
	if diff := cmp.Diff(ci.TitleTypes, got); diff != "" {
		t.Errorf("the title job's types and TitleTypes disagree (-TitleTypes +job):\n%s", diff)
	}
	for _, want := range []string{"feat", "feature", "fix", "upgrade", "infra", "config", "cleanup", "chore"} {
		if !slices.Contains(ci.TitleTypes, want) {
			t.Errorf("TitleTypes lacks %q", want)
		}
	}
}

func TestWorkspaces(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		dirs []string
		want []ci.Workspace
	}{
		{name: "none", dirs: nil, want: []ci.Workspace{}},
		{name: "the flat workspace", dirs: []string{"web"}, want: []ci.Workspace{{Dir: "web", Job: "angular-web"}}},
		{
			name: "sites, sorted by directory",
			dirs: []string{"apps/portal/web", "apps/console/web"},
			want: []ci.Workspace{{Dir: "apps/console/web", Job: "angular-console"}, {Dir: "apps/portal/web", Job: "angular-portal"}},
		},
		{
			name: "other layouts join the segments and drop a trailing web",
			dirs: []string{"web/console", "apps/pilots/gui", "gui", "services/kiosk/web"},
			want: []ci.Workspace{
				{Dir: "apps/pilots/gui", Job: "angular-apps-pilots-gui"},
				{Dir: "gui", Job: "angular-gui"},
				{Dir: "services/kiosk/web", Job: "angular-services-kiosk"},
				{Dir: "web/console", Job: "angular-web-console"},
			},
		},
		{name: "the application root", dirs: []string{"."}, want: []ci.Workspace{{Dir: ".", Job: "angular-root"}}},
		{name: "a character a job id cannot carry", dirs: []string{"apps/my.site/web"}, want: []ci.Workspace{{Dir: "apps/my.site/web", Job: "angular-my-site"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := &app.App{}
			for _, d := range tt.dirs {
				a.WebApps = append(a.WebApps, app.WebApp{Dir: d})
			}
			if diff := cmp.Diff(tt.want, ci.Workspaces(a)); diff != "" {
				t.Errorf("Workspaces() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// workspaceApp is an application at a temporary root with the given browser workspaces,
// its workflow written from the code when written is set.
func workspaceApp(t *testing.T, dirs []string, written bool) *app.App {
	t.Helper()

	a := &app.App{Root: t.TempDir()}
	for _, d := range dirs {
		a.WebApps = append(a.WebApps, app.WebApp{Dir: d})
	}
	if written {
		if _, err := ci.Write(a); err != nil {
			t.Fatalf("Write() error = %v", err)
		}
	}

	return a
}

// lineOf is the line, counting from 1, where the owned file of an application with the
// flat workspace first reads as want, so a case names a line by its content.
func lineOf(t *testing.T, file, want string) int {
	t.Helper()

	rendered, err := ci.RenderFile(&app.App{WebApps: []app.WebApp{{Dir: "web"}}}, file)
	if err != nil {
		t.Fatal(err)
	}
	for i, line := range strings.Split(string(rendered), "\n") {
		if line == want {
			return i + 1
		}
	}
	t.Fatalf("no line %q in %s", want, file)

	return 0
}

// renderedLine is line n, counting from 1, of the owned file of an application with the
// flat workspace.
func renderedLine(t *testing.T, file string, n int) string {
	t.Helper()

	rendered, err := ci.RenderFile(&app.App{WebApps: []app.WebApp{{Dir: "web"}}}, file)
	if err != nil {
		t.Fatal(err)
	}

	return strings.Split(string(rendered), "\n")[n-1]
}

func TestCompare(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// app builds the application and its committed file.
		app  func(t *testing.T) *app.App
		want *ci.Difference
		// wantText is the difference's String when a difference is expected.
		wantText string
	}{
		{
			name: "equal",
			app:  func(t *testing.T) *app.App { t.Helper(); return workspaceApp(t, []string{"web"}, true) },
		},
		{
			name: "missing",
			app:  func(t *testing.T) *app.App { t.Helper(); return workspaceApp(t, []string{"web"}, false) },
			want: &ci.Difference{File: ci.File, Missing: true}, wantText: ".github/workflows/ci.yml is missing",
		},
		{
			name: "the cache-filling workflow missing",
			app: func(t *testing.T) *app.App {
				t.Helper()
				a := workspaceApp(t, []string{"web"}, true)
				if err := os.Remove(a.Abs(ci.CacheFile)); err != nil {
					t.Fatal(err)
				}

				return a
			},
			want: &ci.Difference{File: ci.CacheFile, Missing: true}, wantText: ".github/workflows/ci-cache.yml is missing",
		},
		{
			name: "the security scan missing",
			app: func(t *testing.T) *app.App {
				t.Helper()
				a := workspaceApp(t, []string{"web"}, true)
				if err := os.Remove(a.Abs(ci.ScanFile)); err != nil {
					t.Fatal(err)
				}

				return a
			},
			want: &ci.Difference{File: ci.ScanFile, Missing: true}, wantText: ".github/workflows/security-scan.yml is missing",
		},
		{
			name: "a hand edit in the security scan",
			app: func(t *testing.T) *app.App {
				t.Helper()
				a := workspaceApp(t, []string{"web"}, true)
				data, err := os.ReadFile(a.Abs(ci.ScanFile))
				if err != nil {
					t.Fatal(err)
				}
				edited := strings.Replace(string(data), "    - cron: '"+ci.ScanSchedule+"'", "    - cron: '0 2 * * *'", 1)
				if err := os.WriteFile(a.Abs(ci.ScanFile), []byte(edited), 0o600); err != nil {
					t.Fatal(err)
				}

				return a
			},
			want:     &ci.Difference{File: ci.ScanFile, Line: lineOf(t, ci.ScanFile, "    - cron: '"+ci.ScanSchedule+"'"), Want: "    - cron: '" + ci.ScanSchedule + "'", Got: "    - cron: '0 2 * * *'"},
			wantText: fmt.Sprintf(`.github/workflows/security-scan.yml:%d: the code renders "    - cron: '%s'"; the file has "    - cron: '0 2 * * *'"`, lineOf(t, ci.ScanFile, "    - cron: '"+ci.ScanSchedule+"'"), ci.ScanSchedule),
		},
		{
			name: "a hand edit in the cache-filling workflow",
			app: func(t *testing.T) *app.App {
				t.Helper()
				a := workspaceApp(t, []string{"web"}, true)
				data, err := os.ReadFile(a.Abs(ci.CacheFile))
				if err != nil {
					t.Fatal(err)
				}
				edited := strings.Replace(string(data), "  cancel-in-progress: true", "  cancel-in-progress: false", 1)
				if err := os.WriteFile(a.Abs(ci.CacheFile), []byte(edited), 0o600); err != nil {
					t.Fatal(err)
				}

				return a
			},
			want:     &ci.Difference{File: ci.CacheFile, Line: lineOf(t, ci.CacheFile, "  cancel-in-progress: true"), Want: "  cancel-in-progress: true", Got: "  cancel-in-progress: false"},
			wantText: fmt.Sprintf(`.github/workflows/ci-cache.yml:%d: the code renders "  cancel-in-progress: true"; the file has "  cancel-in-progress: false"`, lineOf(t, ci.CacheFile, "  cancel-in-progress: true")),
		},
		{
			name: "a hand edit",
			app: func(t *testing.T) *app.App {
				t.Helper()
				a := workspaceApp(t, []string{"web"}, true)
				data, err := os.ReadFile(a.Abs(ci.File))
				if err != nil {
					t.Fatal(err)
				}
				edited := strings.Replace(string(data), "  cancel-in-progress: true", "  cancel-in-progress: false", 1)
				if err := os.WriteFile(a.Abs(ci.File), []byte(edited), 0o600); err != nil {
					t.Fatal(err)
				}

				return a
			},
			want:     &ci.Difference{File: ci.File, Line: lineOf(t, ci.File, "  cancel-in-progress: true"), Want: "  cancel-in-progress: true", Got: "  cancel-in-progress: false"},
			wantText: fmt.Sprintf(`.github/workflows/ci.yml:%d: the code renders "  cancel-in-progress: true"; the file has "  cancel-in-progress: false"`, lineOf(t, ci.File, "  cancel-in-progress: true")),
		},
		{
			// The first line that differs is the check job's, which installs every
			// workspace and says so of one workspace or of several; the missing job
			// itself follows it.
			name: "a workspace without its job",
			app: func(t *testing.T) *app.App {
				t.Helper()
				a := workspaceApp(t, []string{"apps/console/web"}, true)
				// A second workspace appears after the file was written.
				a.WebApps = append(a.WebApps, app.WebApp{Dir: "apps/portal/web"})

				return a
			},
			want: &ci.Difference{
				File: ci.File,
				Line: lineOf(t, ci.File, checkJobComment+oneWorkspaceInstalled),
				Want: checkJobComment + severalWorkspacesInstalled,
				Got:  checkJobComment + oneWorkspaceInstalled,
			},
			wantText: fmt.Sprintf(`.github/workflows/ci.yml:%d: the code renders %q; the file has %q`, lineOf(t, ci.File, checkJobComment+oneWorkspaceInstalled), checkJobComment+severalWorkspacesInstalled, checkJobComment+oneWorkspaceInstalled),
		},
		{
			name: "a file that ends early",
			app: func(t *testing.T) *app.App {
				t.Helper()
				a := workspaceApp(t, []string{"web"}, true)
				data, err := os.ReadFile(a.Abs(ci.File))
				if err != nil {
					t.Fatal(err)
				}
				lines := strings.Split(string(data), "\n")
				if err := os.WriteFile(a.Abs(ci.File), []byte(strings.Join(lines[:20], "\n")+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}

				return a
			},
			want:     &ci.Difference{File: ci.File, Line: 21, Want: renderedLine(t, ci.File, 21), Got: ""},
			wantText: fmt.Sprintf(`.github/workflows/ci.yml:21: the code renders %q; the file has ""`, renderedLine(t, ci.File, 21)),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := ci.Compare(tt.app(t))
			if err != nil {
				t.Fatalf("Compare() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("Compare() mismatch (-want +got):\n%s", diff)
			}
			if got != nil && got.String() != tt.wantText {
				t.Errorf("String() = %q, want %q", got.String(), tt.wantText)
			}
		})
	}
}

func TestWrite(t *testing.T) {
	t.Parallel()

	a := workspaceApp(t, []string{"web"}, false)
	first, err := ci.Write(a)
	if err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	if !first.Written {
		t.Error("first Write() reported nothing written")
	}
	if diff := cmp.Diff([]ci.FileOutcome{{File: ci.File, Written: true}, {File: ci.CacheFile, Written: true}, {File: ci.ScanFile, Written: true}}, first.Files); diff != "" {
		t.Errorf("first Write().Files mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(ci.Files, first.WrittenFiles()); diff != "" {
		t.Errorf("first Write().WrittenFiles() mismatch (-want +got):\n%s", diff)
	}
	for _, file := range ci.Files {
		info, err := os.Stat(a.Abs(file))
		if err != nil {
			t.Fatalf("%s was not written: %v", file, err)
		}
		if info.Mode().Perm() != 0o644 {
			t.Errorf("%s: mode = %o, want 644", file, info.Mode().Perm())
		}
	}
	again, err := ci.Write(a)
	if err != nil {
		t.Fatalf("second Write() error = %v", err)
	}
	if again.Written || len(again.WrittenFiles()) != 0 {
		t.Error("second Write() rewrote an unchanged file")
	}
	if diff := cmp.Diff([]ci.FileOutcome{{File: ci.File}, {File: ci.CacheFile}, {File: ci.ScanFile}}, again.Files); diff != "" {
		t.Errorf("second Write().Files mismatch (-want +got):\n%s", diff)
	}
	if err := os.Remove(a.Abs(ci.CacheFile)); err != nil {
		t.Fatal(err)
	}
	third, err := ci.Write(a)
	if err != nil {
		t.Fatalf("third Write() error = %v", err)
	}
	if diff := cmp.Diff([]string{ci.CacheFile}, third.WrittenFiles()); diff != "" {
		t.Errorf("third Write().WrittenFiles() mismatch (-want +got):\n%s", diff)
	}
	if d, err := ci.Compare(a); err != nil || d != nil {
		t.Errorf("Compare() after Write() = %v, %v; want nil, nil", d, err)
	}
	if _, err := os.Stat(filepath.Join(a.Root, ".github", "workflows")); err != nil {
		t.Errorf("the workflows directory was not created: %v", err)
	}
}
