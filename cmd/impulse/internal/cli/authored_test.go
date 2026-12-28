package cli

import (
	"bytes"
	"go/format"
	"io/fs"
	"os"
	osexec "os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/go-playground/errors/v5"
	"github.com/google/go-cmp/cmp"
	"github.com/spf13/cobra"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/handoff"
	"github.com/impulseframework/impulse/cmd/impulse/internal/lines"
	"github.com/impulseframework/impulse/cmd/impulse/internal/shape"
)

// runAuthored, set in the environment, runs TestAuthoredApplication. The test makes an
// application with the commands themselves, which start the Spanner emulator for each
// regeneration, and runs the application's own lint, so it is asked for: CI sets it in
// the job that has the emulator and golangci-lint at hand.
const runAuthored = "IMPULSE_AUTHORED"

// authoredModule is the module path the applications the test makes are under, each by
// its name.
const authoredModule = "example.com/ci"

// vetFileRE reads a file the compiler stopped at from the go command's output.
var vetFileRE = regexp.MustCompile(`(?m)^(?:vet: )?(\S+\.go):\d+:\d+: `)

// roleTest is the application's test of every auth's role file against the resources.
const roleTest = "pkg/deploy/deploy_test.go"

// authoredApplication is an application made the way its author makes one, with the
// commands and nothing else: where it is, and the briefs the commands left.
type authoredApplication struct {
	dir string
	// newBrief is the brief impulse new left, and standing the brief as the last
	// command left it. Both are empty where impulse new left none: a start that lists no
	// work of its own leaves an application whose check is clean, and says so.
	newBrief, standing string
	// madeAs is the staff auth as impulse audit read it once impulse new was done,
	// before any method was added.
	madeAs *shape.Auth
}

// read reads a file of the application by its path from the root.
func (a *authoredApplication) read(t *testing.T, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(a.dir, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("reading %s: %v", rel, err)
	}

	return string(data)
}

// run runs a command in the application's root and gives back everything it wrote.
func (a *authoredApplication) run(t *testing.T, name string, args ...string) (string, error) {
	t.Helper()
	// The command is one the test names itself (go, git or golangci-lint), with the arguments
	// its callers write: nothing from outside the test reaches it.
	// nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command
	cmd := osexec.CommandContext(t.Context(), name, args...) //nolint:gosec // the test's own commands: go, git and golangci-lint, with the arguments its callers write
	cmd.Dir = a.dir
	out, err := cmd.CombinedOutput()

	return string(out), err
}

// addsRoleRow adds the auth's row to the application's role test beside the staff auth's,
// importing the auth's package beside the staff auth's, and commits it, as the author does
// after impulse add auth: the brief and impulse check say to.
func (a *authoredApplication) addsRoleRow(t *testing.T, auth string) {
	t.Helper()
	test := a.read(t, roleTest)
	staffRow := "\t\t{name: staff.Name, roles: staff.Roles()},\n"
	staffImport := regexp.MustCompile(`(?m)^\t"(\S+)/staff"\n`).FindStringSubmatch(test)
	if strings.Count(test, staffRow) != 1 || staffImport == nil {
		t.Fatalf("%s does not hold the staff auth's row and import as the base writes them:\n%s", roleTest, test)
	}
	test = strings.Replace(test, staffRow, staffRow+"\t\t{name: "+auth+".Name, roles: "+auth+".Roles()},\n", 1)
	if authImport := "\t\"" + staffImport[1] + "/" + auth + "\"\n"; !strings.Contains(test, authImport) {
		test = strings.Replace(test, staffImport[0], authImport+staffImport[0], 1)
	}
	if err := os.WriteFile(filepath.Join(a.dir, filepath.FromSlash(roleTest)), []byte(test), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := a.run(t, "git", "commit", "-q", "-am", "Validate the "+auth+" auth's role file"); err != nil {
		t.Fatalf("git commit: %v\n%s", err, out)
	}
}

// unchanged holds the application's tree to what its last commit holds, after a step
// that is to leave it so.
func (a *authoredApplication) unchanged(t *testing.T, step string) {
	t.Helper()
	out, err := a.run(t, "git", "status", "--porcelain")
	if err != nil {
		t.Fatalf("git status --porcelain: %v\n%s", err, out)
	}
	if out != "" {
		t.Errorf("%s changed the application as it was committed:\n%s", step, out)
	}
}

// committedRule is how rule 5 of a brief opens where the command committed its own change
// before it wrote the brief: the agent commits its work after it.
const committedRule = "\n5. The command committed its own changes before it wrote this brief, so the working tree was clean when you started."

// committed holds an application to the commit an impulse add made of its own change, as
// every one does: the last commit's subject begins with the command's name, the tree is
// clean but for the brief, and the brief is in no commit. Where the command wrote a brief
// (said says so), its rule 5 has the agent commit its work after it.
func (a *authoredApplication) committed(t *testing.T, command, said string) {
	t.Helper()
	git := func(args ...string) string {
		t.Helper()
		out, err := a.run(t, "git", args...)
		if err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}

		return out
	}
	if subject := git("log", "-1", "--format=%s"); !strings.HasPrefix(subject, command) {
		t.Errorf("the last commit after %s is %q: the command commits its own change", command, strings.TrimSpace(subject))
	}
	for line := range strings.Lines(git("status", "--porcelain")) {
		if line = strings.TrimRight(line, "\n"); !strings.HasSuffix(line, handoff.File) {
			t.Errorf("%s left %s uncommitted: the command commits its own change", command, line)
		}
	}
	if strings.Contains(said, "Wrote the brief to "+handoff.File) {
		if brief := a.read(t, handoff.File); !strings.Contains(brief, committedRule) {
			t.Errorf("the brief %s wrote does not say %q", command, committedRule)
		}
	}
	if out, err := a.run(t, "git", "ls-files", "--error-unmatch", handoff.File); err == nil {
		t.Errorf("the brief is in a commit after %s: %s", command, out)
	}
}

// handsTheConsolesRename holds the brief impulse add outlet wrote, where it moved the
// console off the root, to the rename it leaves to the agent: one handed edit of the
// console's project directory, and one of the application that names at least one line of
// a Go test file among the lines that name the old path.
func (a *authoredApplication) handsTheConsolesRename(t *testing.T) {
	t.Helper()

	brief := a.read(t, handoff.File)
	if !regexp.MustCompile("(?m)^- `[^`]+`: the console project serves under `/console/` now, with its API at `/console/api`\\.").MatchString(brief) {
		t.Errorf("the brief hands no edit of the console's project directory:\n%s", brief)
	}
	at := strings.Index(brief, "- `.`: the console's API moved from `/api` to `/console/api`.")
	if at < 0 {
		t.Fatalf("the brief hands no rename of the console's old API path:\n%s", brief)
	}
	block := brief[at:]
	if open := strings.Index(block, "  ```\n"); open >= 0 {
		block = block[open+len("  ```\n"):]
		if end := strings.Index(block, "  ```\n"); end >= 0 {
			block = block[:end]
		}
	}
	if !regexp.MustCompile(`(?m)^ {2}\S+_test\.go: lines \d`).MatchString(block) {
		t.Errorf("the rename of the console's old API path names no line of a Go test file:\n%s", block)
	}
}

// author makes an application under the name with impulse new, given the sign-in
// shape (none for an application that starts as the base does, with a password and no
// tenants) and what else the start takes (the provider and the organization of Directory
// roles; the outlets composed into the creation), and one impulse add method for each of
// the methods; impulse new commits what it composed, and each impulse add commits its own
// change, which the test holds it to; and holds what the commands left to the application's
// own formatting and lint and to the brief:
//
//   - every Go file is formatted, by gofmt and by the formatters the application's lint
//     configuration names;
//   - the application builds;
//   - impulse check finds nothing failing in the application as impulse new made it:
//     the brief impulse new left is there all the same, for what the start listed itself,
//     and where the start listed nothing the command says the check is clean and leaves
//     no brief; a start that composes nothing (no shape and nothing else) is the base
//     alone, which impulse new commits itself and runs no check over, so it is held to
//     leaving no brief and nothing to commit;
//   - the application passes go vet under both of its tag sets and its own tests as
//     impulse new made it, before any method is added (vetsAsMade, testsAsMade);
//   - the tests that do not compile yet are files the standing brief names;
//   - the application's own lint, under both of its tag sets, finds nothing in any
//     package that compiles;
//   - an auth's opening sets its one sign-in rule in one call: the tenant policy where the
//     shape has tenants, and where it has none only a rule the application hands in; the
//     brief is in no commit; and, where the shape has
//     tenants, neither the README nor the App still says the application has none and
//     the role file grants nothing the application stopped serving.
func author(t *testing.T, checkout, name, shapeKey string, start []string, methods [][]string) *authoredApplication {
	t.Helper()

	made := &authoredApplication{dir: filepath.Join(t.TempDir(), name)}
	dir := made.dir
	run := func(name string, args ...string) (string, error) {
		t.Helper()

		return made.run(t, name, args...)
	}
	must := func(name string, args ...string) string {
		t.Helper()
		out, err := run(name, args...)
		if err != nil {
			t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
		}

		return out
	}
	brief := func() string {
		t.Helper()

		return made.read(t, handoff.File)
	}

	// An application that names no shape starts as the base does: with a password, and
	// with no tenants.
	var startsFrom shape.Shape
	args := []string{dir, "--module", authoredModule + "/" + name, "--auth", "staff", "--dev-root", checkout}
	if shapeKey != "" {
		named, err := shape.Find(shapeKey, shape.OfNew(), "impulse new")
		if err != nil {
			t.Fatalf("shape.Find() error = %v", err)
		}
		startsFrom = named
		args = append(args, "--shape", shapeKey)
	}

	// The author's commands.
	var said bytes.Buffer
	create := newNew()
	create.SetOut(&said)
	create.SetErr(&said)
	create.SetArgs(append(args, start...))
	if err := create.Execute(); err != nil {
		t.Fatalf("impulse new error = %v\n%s", err, said.String())
	}
	// A start that names no shape and nothing else composes nothing: impulse new renders
	// the base, commits it itself and runs no check over it, so it leaves no brief, says
	// nothing of a check and leaves nothing to commit.
	composed := shapeKey != "" || len(start) > 0
	// A new application passes its own check the moment it is made. Where the start
	// listed work of its own the brief is there for that, and reports no failing check;
	// where it listed none, the command says the check is clean and leaves no brief.
	switch _, err := os.Stat(filepath.Join(dir, handoff.File)); {
	case !composed:
		startsAsTheBaseAlone(t, made, err)
	case errors.Is(err, os.ErrNotExist):
		if want := "\nThe check is clean: "; !strings.Contains(said.String(), want) {
			t.Errorf("impulse new left no brief and did not say %q: impulse check fails in the application as it was made, and nothing hands it on\n%s", want, said.String())
		}
	case err != nil:
		t.Fatal(err)
	default:
		made.newBrief = brief()
		made.standing = made.newBrief
		if want := "reports no FAIL. The obligations are the lines listed under \"What changed\""; !strings.Contains(made.newBrief, want) {
			t.Errorf("the brief impulse new left does not say %q: impulse check fails in the application as it was made\n%s", want, said.String())
		}
		// impulse new committed what it composed before it wrote the brief.
		if !strings.Contains(made.newBrief, committedRule) {
			t.Errorf("the brief impulse new left does not say %q", committedRule)
		}
	}
	if composed {
		// impulse new committed what it composed as the second commit, and left the brief
		// in no commit.
		made.unchanged(t, "impulse new")
		if count := strings.TrimSpace(must("git", "rev-list", "--count", "HEAD")); count != "2" {
			t.Errorf("impulse new left %s commit(s), want two: the base and the composed options", count)
		}
		if message := must("git", "log", "-1", "--format=%B"); !strings.HasPrefix(message, "impulse new: ") || !strings.Contains(message, "Changed:") {
			t.Errorf("the second commit's message does not open %q and say what changed:\n%s", "impulse new: ", message)
		}
		if out, err := run("git", "ls-files", "--error-unmatch", handoff.File); err == nil {
			t.Errorf("the brief is in a commit: %s", out)
		}
	}
	made.madeAs = readShape(t, dir)
	// The application as impulse new made it, before a method is added and while every
	// test in it is the start's own: it passes go vet and its tests.
	vetsAsMade(t, made)
	testsAsMade(t, made)
	menuSpecsNameRoutedPages(t, made)
	for _, method := range methods {
		said.Reset()
		add := newAddMethod()
		add.SetOut(&said)
		add.SetErr(&said)
		add.SetArgs(append(slices.Clone(method), "--app", dir))
		if err := add.Execute(); err != nil {
			t.Fatalf("impulse add method %s error = %v\n%s", strings.Join(method, " "), err, said.String())
		}
		made.standing = brief()
		made.committed(t, "impulse add method", said.String())
	}

	// Formatting: gofmt over every Go file, then the application's own formatters.
	tree, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Close()
	err = fs.WalkDir(tree.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return errors.Wrap(err, "fs.WalkDir()")
		}
		if d.IsDir() || path.Ext(p) != ".go" {
			return nil
		}
		src, err := fs.ReadFile(tree.FS(), p)
		if err != nil {
			return errors.Wrap(err, "fs.ReadFile()")
		}
		formatted, err := format.Source(src)
		if err != nil {
			t.Errorf("%s does not parse: %v", p, err)

			return nil
		}
		if !bytes.Equal(formatted, src) {
			t.Errorf("%s is not gofmt-clean", p)
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if out, err := run("golangci-lint", "fmt", "--diff", "./..."); err != nil {
		t.Errorf("the application's formatters would change what the commands wrote: %v\n%s", err, out)
	}

	// The application builds, and what does not compile yet is a test the brief names.
	must("go", "build", "./...")
	// Every error of every test package is listed (-gcflags=-e), not the first of each
	// alone, so a second file that stopped compiling is held to the brief as the first is.
	vet, _ := run("go", "test", "-run", "^$", "-tags", "skipAuth", "-gcflags=-e", "./...")
	var failing []string
	for _, m := range vetFileRE.FindAllStringSubmatch(vet, -1) {
		if file := strings.TrimPrefix(m[1], "./"); !slices.Contains(failing, file) {
			failing = append(failing, file)
		}
	}
	for _, file := range failing {
		if !strings.HasSuffix(file, "_test.go") {
			t.Errorf("%s does not compile, and it is no test: the commands leave an application that builds\n%s", file, vet)
		}
		if !strings.Contains(made.standing, file) {
			t.Errorf("%s does not compile, and the standing brief does not name it:\n%s", file, vet)
		}
	}
	// The application's own lint over every package that compiles, under both tag sets.
	// The head of this checkout is built against, so go.mod carries the replace line
	// --dev-root writes, which the lint rightly refuses and CI sets aside the same way.
	var healthy []string
	for pkg := range strings.Lines(must("go", "list", "./...")) {
		rel := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(pkg), authoredModule+"/"+name), "/")
		if rel == "" {
			rel = "."
		}
		if !slices.ContainsFunc(failing, func(file string) bool { return filepath.ToSlash(filepath.Dir(file)) == rel }) {
			healthy = append(healthy, "./"+rel)
		}
	}
	if len(healthy) == 0 {
		t.Fatal("no package of the application compiles with its tests")
	}
	for _, tags := range [][]string{nil, {"--build-tags", "skipAuth"}} {
		args := append([]string{"run", "--timeout", "10m", "--disable", "gomoddirectives"}, tags...)
		if out, err := run("golangci-lint", append(args, healthy...)...); err != nil {
			t.Errorf("the application's lint (%s) refuses what the commands wrote: %v\n%s", strings.Join(tags, " "), err, out)
		}
	}

	// The opening is the identity tree's of the site whose program generates the staff
	// auth's management: under pkg/identity, or under the site's directory where there are
	// several.
	openings, err := filepath.Glob(filepath.Join(made.dir, "pkg", "identity", "staffidentity", "open.go"))
	if err != nil {
		t.Fatal(err)
	}
	sites, err := filepath.Glob(filepath.Join(made.dir, "apps", "*", "pkg", "identity", "staffidentity", "open.go"))
	if err != nil {
		t.Fatal(err)
	}
	openings = append(openings, sites...)
	if len(openings) != 1 {
		t.Fatalf("the application holds %d generated opening(s) of the staff auth (%q), want one", len(openings), openings)
	}
	opening, err := filepath.Rel(made.dir, openings[0])
	if err != nil {
		t.Fatal(err)
	}
	// What the commands say of the application is true of it. The opening holds the one
	// call that sets the sign-in rule, with tenants and without, since a second call
	// would panic when the auth opens: with tenants it sets the tenant policy, a rule of
	// the application's own asked after it, and without them the application's own rule
	// alone, where it hands one in.
	opened := made.read(t, filepath.ToSlash(opening))
	if n := strings.Count(opened, ".SetSignInPolicy("); n != 1 {
		t.Errorf("%s holds %d call(s) that set the sign-in rule, want one: the opening sets the auth's one rule in one place, with tenants and without, and a second call panics when the auth opens", opening, n)
	}
	if sets := strings.Contains(opened, "signin.TenantPolicy("); sets != startsFrom.HasTenants() {
		t.Errorf("%s sets the tenant policy: %t, want %t: an application with tenants sets it and asks a rule of the application's own after it, and one without tenants sets the application's own rule alone", opening, sets, startsFrom.HasTenants())
	}
	if !startsFrom.HasTenants() {
		return made
	}
	if readme := made.read(t, "README.md"); strings.Contains(readme, "no tenancy") || !strings.Contains(readme, "tenancy as data: the `Tenant` record") {
		t.Errorf("README.md still describes an application without tenants:\n%s", readme[:min(len(readme), 500)])
	}
	if appFile := made.read(t, "app/app.go"); strings.Contains(appFile, "The application has no tenants") {
		t.Error("app/app.go still says the application has no tenants")
	}
	// An application with tenants lists no roles for a person who signs up, and the
	// permission engine refuses a role file that grants a resource nothing serves.
	if roles := made.read(t, "pkg/auth/staff/roles.json"); strings.Contains(roles, `"StaffSignUpRoles"`) {
		t.Error("pkg/auth/staff/roles.json still grants StaffSignUpRoles, a list the generator does not emit for an application with tenants: the application would not start")
	}
	hasTheLibrarysTenantPages(t, made)

	return made
}

// hasTheLibrarysTenantPages holds an application with tenants to its tenant pages being
// the browser package's: it has no configuration of All tenants and no dialog of its own
// through which a person who signed up creates their own tenant, its menu file places the
// list of tenants and the invitation in the menu, and its routes carry the tenants page.
func hasTheLibrarysTenantPages(t *testing.T, made *authoredApplication) {
	t.Helper()

	const src = "web/console/src/app/"
	for _, rel := range []string{src + "configs/tenants.config.ts", src + "components/ui/new-tenant"} {
		if _, err := os.Stat(filepath.Join(made.dir, filepath.FromSlash(rel))); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is there (stat error %v): the tenant pages are the browser package's, and no file of the application's own", rel, err)
		}
	}
	for rel, wants := range map[string][]string{
		src + "app.menus.ts":  {"tenantsPage(", "inviteTenantAction("},
		src + "app.routes.ts": {"tenantsRoute("},
	} {
		got := made.read(t, rel)
		for _, want := range wants {
			if !strings.Contains(got, want) {
				t.Errorf("%s does not call %s: the tenant pages are the browser package's", rel, want)
			}
		}
	}
}

// startsAsTheBaseAlone holds an application impulse new made with nothing composed (no
// shape, no outlet) to what the command does then: it commits the base itself and runs
// no check over it, so it leaves no brief (stat is what os.Stat answered for the brief)
// and the tree is clean.
func startsAsTheBaseAlone(t *testing.T, made *authoredApplication, stat error) {
	t.Helper()

	switch {
	case stat == nil:
		t.Errorf("impulse new composed nothing and left a brief (%s): there is nothing for it to hand on", handoff.File)
	case !errors.Is(stat, os.ErrNotExist):
		t.Fatal(stat)
	}
	out, err := made.run(t, "git", "status", "--porcelain")
	if err != nil {
		t.Fatalf("git status --porcelain: %v\n%s", err, out)
	}
	if strings.TrimSpace(out) != "" {
		t.Errorf("impulse new composed nothing and left the base uncommitted:\n%s", out)
	}
}

// vetsAsMade holds an application impulse new just made to passing go vet as it stands,
// under the default build and under the simulated directory's tag, which compiles every
// test of every package: the start writes the application's tests for the sign-in and
// the tenants it has, so none of them waits for the author to compile.
func vetsAsMade(t *testing.T, made *authoredApplication) {
	t.Helper()

	for _, args := range [][]string{{"vet", "./..."}, {"vet", "-tags", "skipAuth", "./..."}} {
		if out, err := made.run(t, "go", args...); err != nil {
			t.Errorf("go %s: %v: an application passes go vet as impulse new made it\n%s", strings.Join(args, " "), err, out)
		}
	}
}

// testsAsMade holds an application impulse new just made to passing its own tests as it
// stands, under the simulated directory's tag, which is how its Procfile and its CI run
// them: the start wrote them for the sign-in and the tenants the application has, so
// they prove it the moment it is made, the two served suites included. Those start the
// Spanner emulator, which the job that asks for this test has; one application's run is
// about twenty-five seconds.
func testsAsMade(t *testing.T, made *authoredApplication) {
	t.Helper()

	if out, err := made.run(t, "go", "test", "-tags", "skipAuth", "-count=1", "./..."); err != nil {
		t.Errorf("go test -tags skipAuth ./...: %v: an application passes its own tests as impulse new made it\n%s", err, out)
	}
}

// listedPages are the pages the library builds for an auth in the whole application,
// each with the list of the generated API description it is built over (the library's
// identity pages): the routes carry the page where the description names the list, and
// nowhere else.
var listedPages = map[string]string{
	"Accounts":        "users",
	"Mailed links":    "invitations",
	"Sessions":        "sessions",
	"Failed sign-ins": "signInAttempts",
	"Sign-in":         "signInMethods",
	"Break glass":     "takenRoles",
}

// The lists a generated API description names for an auth's side of the whole
// application, and each list's key among them.
var (
	globalListsRE = regexp.MustCompile(`scope: 'global',\s*lists: \{([^}]*)\}`)
	listKeyRE     = regexp.MustCompile(`(\w+): Resources\.`)
)

// menuSpecsNameRoutedPages holds an application impulse new just made to tests of its
// menu files that expect no page the routes do not carry. A menu file's test pins the
// pages the routes carry and no menu places, and it runs in the application's browser
// tests, which this test does not run; the routes carry the pages the library builds
// from the generated API description beside the test. So a page the test names whose
// list the description does not name is a page the start left in the test of an
// application that has none, and the application fails its own browser tests as made.
func menuSpecsNameRoutedPages(t *testing.T, made *authoredApplication) {
	t.Helper()

	specs := 0
	err := filepath.WalkDir(made.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return errors.Wrap(err, "filepath.WalkDir()")
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "node_modules" {
				return fs.SkipDir
			}

			return nil
		}
		if d.Name() != "app.menus.spec.ts" {
			return nil
		}
		specs++
		rel, err := filepath.Rel(made.dir, p)
		if err != nil {
			return errors.Wrap(err, "filepath.Rel()")
		}
		spec := made.read(t, rel)
		description := made.read(t, filepath.Join(filepath.Dir(rel), "core", "service", "zz_gen_api.ts"))
		described := map[string]bool{}
		for _, side := range globalListsRE.FindAllStringSubmatch(description, -1) {
			for _, key := range listKeyRE.FindAllStringSubmatch(side[1], -1) {
				described[key[1]] = true
			}
		}
		for page, list := range listedPages {
			if strings.Contains(spec, "'"+page+"'") && !described[list] {
				t.Errorf("%s expects the %s page of the routes, and the generated API description beside it names no %s list for the library to build the page over: the application fails its own browser tests as impulse new made it", rel, page, list)
			}
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if specs == 0 {
		t.Error("the application has no test of a menu file (app.menus.spec.ts), and the base it was made from has one")
	}
}

// everyStepAsMade holds an application impulse new just made to the rest of what its
// author and its CI run on it, each step leaving the tree as it is committed: go
// generate writes nothing new, so the application is committed as its generators write
// it; it builds under the simulated directory's tag as it does under none; impulse
// check, run as the author runs it, reports no failing check and fixes nothing; the
// checks of the options the start composed (checksSaidOfAStart), run by name with
// --only, since a run of every check prints no line of a check that passed or was
// skipped, say each of the lines wanted of them; and its tests pass under no tag as
// well, the other way its CI runs them. With what author holds every application to,
// that is every step.
func everyStepAsMade(t *testing.T, made *authoredApplication, wantChecks []string) {
	t.Helper()

	if out, err := made.run(t, "go", "generate", "./..."); err != nil {
		t.Errorf("go generate ./...: %v\n%s", err, out)
	}
	made.unchanged(t, "go generate ./...")
	if out, err := made.run(t, "go", "build", "-tags", "skipAuth", "./..."); err != nil {
		t.Errorf("go build -tags skipAuth ./...: %v\n%s", err, out)
	}
	var said bytes.Buffer
	check := newCheck()
	check.SetOut(&said)
	check.SetErr(&said)
	check.SetArgs([]string{"--app", made.dir})
	if err := check.Execute(); err != nil {
		t.Errorf("impulse check error = %v: the application passes its own check as impulse new made it\n%s", err, said.String())
	}
	made.unchanged(t, "impulse check")
	var named bytes.Buffer
	check = newCheck()
	check.SetOut(&named)
	check.SetErr(&named)
	check.SetArgs([]string{"--app", made.dir, "--only", strings.Join(checksSaidOfAStart, ",")})
	if err := check.Execute(); err != nil {
		t.Errorf("impulse check --only %s error = %v\n%s", strings.Join(checksSaidOfAStart, ","), err, named.String())
	}
	for _, want := range wantChecks {
		if !strings.Contains(named.String(), want) {
			t.Errorf("impulse check --only %s does not say %q of the application:\n%s", strings.Join(checksSaidOfAStart, ","), want, named.String())
		}
	}
	if out, err := made.run(t, "go", "test", "-count=1", "./..."); err != nil {
		t.Errorf("go test ./...: %v: an application passes its own tests as impulse new made it\n%s", err, out)
	}
}

// checksSaidOfAStart are the checks whose lines everyStepAsMade's callers want of the
// options a start composed: the layout and the sites, the outlets mounted, the browser
// applications bound, the tenant records' directories, the first administrator, and the
// directory methods.
var checksSaidOfAStart = []string{"options", "outlet-wired", "web-wired", "directory-admission", "first-administrator", "skipauth"}

// holdsNoPassword holds an application that started from a shape with no password
// sign-in to that: impulse audit reads the staff auth's methods as wanted, each as
// "name: whom it admits; who gives the roles", and none of them a password; the auth
// package carries no file of the password method; the generated router mounts no route
// of it and names none in what the methods route answers; the generator emitted no
// handler that sets, resets or removes a password; the bootstrap seeds no account; and
// the brief says the application started with no password sign-in.
func holdsNoPassword(t *testing.T, made *authoredApplication, wantMethods []string) {
	t.Helper()

	var methods []string
	for i := range made.madeAs.Methods {
		m := &made.madeAs.Methods[i]
		if m.Kind == app.MethodPassword {
			t.Errorf("impulse audit reads the %s method on the staff auth, a password method in a shape with none", m.Name)
		}
		methods = append(methods, m.Name+": "+m.Width.Words+"; "+m.Roles)
	}
	if diff := cmp.Diff(wantMethods, methods); diff != "" {
		t.Errorf("the staff auth's methods as impulse audit reads them mismatch (-want +got):\n%s", diff)
	}
	if _, err := os.Stat(filepath.Join(made.dir, "pkg", "auth", "staff", "password.go")); err == nil {
		t.Error("pkg/auth/staff/password.go is still there: the auth package carries the password method's file")
	}
	router := made.read(t, "pkg/router/zz_gen_router.go")
	for _, word := range []string{"/api/user/password", "/api/user/sign-up", "ChangePassword:", "RemovePassword:", "PasswordReset:", "SignUp:"} {
		if strings.Contains(router, word) {
			t.Errorf("pkg/router/zz_gen_router.go names %s, a route of the password method", word)
		}
	}
	err := filepath.WalkDir(made.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return errors.Wrap(err, "filepath.WalkDir()")
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "node_modules" {
				return fs.SkipDir
			}

			return nil
		}
		if name := d.Name(); strings.HasPrefix(name, "zz_gen_") && strings.Contains(name, "password") {
			t.Errorf("%s is a generated file of a password, in an application with no password sign-in", p)
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if users := made.read(t, "cmd/bootstrap/users.json"); !strings.Contains(users, `"users": []`) {
		t.Errorf("cmd/bootstrap/users.json seeds an account, and the base's is one made ahead with a password:\n%s", users)
	}
	if want := "a shape with no password sign-in"; !strings.Contains(made.newBrief, want) {
		t.Errorf("the brief impulse new left does not say %q", want)
	}
}

// directoryRoles are the roles a development run of Directory roles signs its person in
// with: the Super Administrator role and the first administrator's, every box the
// development sign-in page ticks the first time.
var directoryRoles = []string{"SuperAdministrator", "Administrator", "FeatureAdministrator"}

// namesNoPerson holds a development template to naming nobody to sign in as: no line
// assigns or offers a variable whose name ends in _USERNAME or _ROLES, since nothing reads
// one.
func namesNoPerson(t *testing.T, env string) {
	t.Helper()

	for _, l := range lines.ReadEnv(env).Lines() {
		if l.Kind != lines.Assigned && l.Kind != lines.Offered {
			continue
		}
		if strings.HasSuffix(l.Name, "_USERNAME") || strings.HasSuffix(l.Name, "_ROLES") {
			t.Errorf(".envrc.template names %s, which nothing reads: %q", l.Name, l.Text)
		}
	}
}

// directoryRolesChecks are the lines impulse check says of an application that started
// from Directory roles, whichever directory gives the roles: the one method through it,
// and nobody of the auth invited as its first administrator.
var directoryRolesChecks = []string{
	"1 directory method(s)",
	"no auth brings in a first administrator",
}

// holdsDirectoryRoles holds an application that started from Directory roles to that,
// whichever directory gives the roles: impulse audit reads the staff auth as the shape,
// with the one method wanted and nothing of a password (holdsNoPassword); nobody is
// invited and nothing in the application gives a role, so the auth has no foothold and
// its generated management neither gives a role nor makes or invites a person; the
// environment template names nobody to sign in as and no roles, since a development run
// signs in whoever the development sign-in page or its address names, with the roles
// ticked there, and it names the one organization the author named as wanted; and the
// brief says nobody is invited.
func holdsDirectoryRoles(t *testing.T, made *authoredApplication, wantMethod, wantOrganization string) {
	t.Helper()

	if want := "3 Directory roles"; made.madeAs.Shape == nil || made.madeAs.Shape.String() != want {
		t.Errorf("impulse audit reads the staff auth as %v, want %s", made.madeAs.Shape, want)
	}
	holdsNoPassword(t, made, []string{wantMethod})
	if _, err := os.Stat(filepath.Join(made.dir, "pkg", "auth", "staff", "foothold.go")); err == nil {
		t.Error("pkg/auth/staff/foothold.go is still there: an auth whose directory gives the roles invites no first administrator")
	}
	for _, handler := range []string{"assign_staff_role", "remove_staff_role", "give_staff_group_role", "create_staff_user", "invite_staff_user"} {
		if _, err := os.Stat(filepath.Join(made.dir, "pkg", "identity", "staffhandlers", "zz_gen_"+handler+".go")); err == nil {
			t.Errorf("pkg/identity/staffhandlers/zz_gen_%s.go is generated: the application gives a role or makes a person, in an auth whose directory does both", handler)
		}
	}
	env := made.read(t, ".envrc.template")
	if want := "\nexport " + wantOrganization + "\n"; !strings.Contains(env, want) {
		t.Errorf(".envrc.template does not hold %q", want)
	}
	namesNoPerson(t, env)
	if want := "nobody is invited"; !strings.Contains(made.newBrief, want) {
		t.Errorf("the brief impulse new left does not say %q", want)
	}
}

// TestAuthoredApplication makes twelve applications the way their author does, with the
// commands and nothing else, and holds what the commands left to each application's own
// formatting and lint and to the brief (author). The commands leave obligations, and
// the brief is where each is named, so the test holds that nothing else is left. Each
// application passes go vet under both tag sets and its own tests under the simulated
// directory's tag as impulse new made it, before any method is added: the tests in it
// then are the start's own, written for the sign-in and the tenants it has.
//
// The first is an application whose tenants can have directories: impulse new with the
// shape Global users, each tenant chooses, then a Google method and an organization's
// identity provider added. Its auth package's doc says what the auth is now, and the
// words given for the provider are on its declaration, in the file the brief names.
//
// The second is an application whose tenants have no directories: impulse new with the
// shape Tenant-owned users, invite only, then a Google method added. It is read as that
// shape before the method is added and after it, the reading names the method as a way
// for an invited person to sign in, and nothing the commands wrote or generated names a
// tenant's directory: no record, no reader, no admission, no route. With the method on it
// the application is held to every step (everyStepAsMade), its check among them, and its
// own tests pass with the framework's proof of the method beside them: a person invited
// into a tenant accepts through Google and is seated there, another person of the same
// Workspace whom nobody invited is refused, and no route of a tenant's directory is
// served (holdsNoDirectories).
//
// The third is an application whose tenants are their directories and that has no
// password sign-in: impulse new with the shape Tenant-owned users, by directory, and
// nothing said of a provider. Its auth registers a Google and a Microsoft method, each
// open to any organization, and the persona method of the test environments; nothing
// the commands wrote or generated serves a password; and a development run signs its
// administrator in as the cast's persona.
//
// The fourth is an application one directory gives every role of, with no password
// sign-in either: impulse new with the shape Directory roles, Google and one Workspace
// named. Its auth registers that one method, nobody is invited, no generated handler
// gives a role or invites a person, and a development run signs in the person and the
// roles the environment template names. Its twin starts from a Microsoft Entra tenant,
// named by its tenant id, and is held to the same with the Microsoft method in the
// Google method's place.
//
// The third, the fourth and its twin, and the seventh below, the applications that start
// with no password sign-in, are each held to every step as they are made too
// (everyStepAsMade): each regenerates to itself, builds under both tag sets, passes
// impulse check, which counts its directory methods and says who brings in its first
// administrator, and passes its tests under no tag. Then a development run of each,
// started from its Procfile under its environment template, signs its person in through
// the simulated directory, code step and all (signsInAsDeveloped).
//
// The fifth is an application with a second browser application and a machine outlet,
// both composed into the creation (--outlet, --api-outlet) and no shape named. The
// command wires both, so it leaves no brief, and the application is held to every step
// as it is made (everyStepAsMade): it regenerates to itself, builds and passes its tests
// under both tag sets, and passes impulse check, which reads the three outlets and the
// two browser applications.
//
// The sixth is an application two more of whose browser applications are each given an
// auth of their own: impulse new with two outlets composed (--outlet), then impulse add
// auth for each, with the base's password sign-in, the first named members. The second
// auth's access tables are the permission store's under its own prefix: the table of a
// group's members keeps its name. Each command writes what the regenerated router
// and the generated contract ask of the App for the auth, so the application passes go
// vet and its tests as the commands left it and is held to every step (everyStepAsMade).
//
// The seventh is an application another identity provider gives every role of, the
// fourth's start from a directory that is neither Google's nor Microsoft's: impulse new
// with the shape Directory roles, the provider's registration named (--method oidc:okta)
// and the provider by its issuer (--organization, an https URL). It is held to what the
// fourth is, with the provider's method in the Google method's place and the issuer in
// the Workspace's, and the tests the start wrote sign in through the simulated provider.
//
// The eighth is the second with a person in several tenants: impulse new with the shape
// Global users, invite only, then the same Google method, held to all the second is.
//
// The ninth is the second made the other way round: impulse new with no shape named, the
// same Google method added, and then impulse add tenancy with the shape Tenant-owned
// users, invite only. The base's tests pass with the two methods on the auth before the
// tenancy is laid in; the command names the Google method as a way for an invited person
// to sign in and nothing more; and the application is held to all the second is.
//
// The tenth is an application of two sites whose second site is given an auth of its
// own: impulse new with two sites (--site), then impulse add auth for the second site,
// with the base's password sign-in. The first site's outlet is refused first, since its
// program generates the management of the staff auth's people, and the refusal changes
// nothing. The application passes its check as impulse new made it; the command changes
// nothing hand-written of the first site or of the served suite; and the application
// passes go vet and its tests as the command left it and is held to every step
// (everyStepAsMade), its check reading the two sites, the outlet mounted in each, the
// two browser applications and the administrator invited into each auth.
//
// The eleventh is an application whose first auth a tenant is made through, and whose
// second browser application is given an auth of its own: impulse new with the shape
// Global users, each tenant chooses, then impulse add outlet for the staff auth and
// impulse add auth for the outlet. No tenant is made through the added auth, so the
// test configurers build its identity client without the maker of a tenant the staff
// auth's takes, and the application passes go vet as the commands left it.
//
// It costs about forty-five minutes and up to eleven gigabytes on a machine whose Go caches
// and emulator image are warm: each command regenerates against the emulator (about
// twenty-five seconds), each application runs its tests as it is made (about as long; the
// fifth and the four with no password sign-in twice, the second, the sixth, the eighth and
// the tenth three times, the ninth four), and the rest is each application's build, vet
// and lint runs and the four development runs. In a run of its own the second takes about
// five minutes, the eighth about four, the ninth about seven and the tenth about five.
func TestAuthoredApplication(t *testing.T) {
	if os.Getenv(runAuthored) == "" {
		t.Skipf("set %s=1 to run: it runs impulse new and impulse add method against this checkout (the Spanner emulator, go mod tidy), each application's lint (golangci-lint) and each application's tests as it is made, about forty-five minutes", runAuthored)
	}
	if _, err := osexec.LookPath("golangci-lint"); err != nil {
		t.Fatalf("%s is set and golangci-lint is not on the PATH: the application's own lint is what the result is held to", runAuthored)
	}
	checkout, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	// The commits are made under an identity of the test's own, whatever the machine has.
	t.Setenv("GIT_AUTHOR_NAME", "ci")
	t.Setenv("GIT_AUTHOR_EMAIL", "ci@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "ci")
	t.Setenv("GIT_COMMITTER_EMAIL", "ci@example.com")

	// The applications are made one after the other: each regenerates against the emulator
	// and runs its own lint, and side by side they would need several times the memory.
	t.Run("tenants that can have directories", func(t *testing.T) { //nolint:paralleltest // made one after the other, as the comment above says
		made := author(t, checkout, "wharf", "global-users-each-tenant-chooses", nil, [][]string{
			{"staff", "google", "--slot", "any", "--authority", "application"},
			{"staff", "oidc", "sso", "--authority", "application", "--label", "Lakeside ID"},
		})
		auth := made.read(t, "pkg/auth/staff/staff.go")
		// The package comment says who the auth's people are, not how they sign in: the
		// two methods added leave it as impulse new wrote it.
		if want := "// Package staff is the staff auth: the people who sign in to the console, who hold their roles in the\n// staff permission store.\n//\n"; !strings.HasPrefix(auth, want) {
			t.Errorf("pkg/auth/staff/staff.go starts %q, want %q", auth[:min(len(auth), 320)], want)
		}
		program := "cmd/generate/resourcegenerator/generator.go"
		if !strings.Contains(made.read(t, program), `generation.OIDCMethod("sso").Labeled("Lakeside ID")`) {
			t.Errorf("%s does not carry the words given for the provider:\n%s", program, made.read(t, program))
		}
		if want := program + `: people read the sso method as "Lakeside ID"`; !strings.Contains(made.standing, want) {
			t.Errorf("the brief does not name the file that holds the provider's words (%q):\n%s", want, made.standing)
		}
		// Until a method through an organization's directory is added, no tenant's
		// people can come through one, and the application reads as the invite-only shape.
		if want := "7 Global users, invite only"; made.madeAs.Shape == nil || made.madeAs.Shape.String() != want {
			t.Errorf("before a method is added, impulse audit reads the staff auth as %v, want %s", made.madeAs.Shape, want)
		}
		if got, want := readShape(t, made.dir), "8 Global users, each tenant chooses"; got.Shape == nil || got.Shape.String() != want {
			t.Errorf("impulse audit reads the staff auth as %v, want %s", got.Shape, want)
		}
	})

	t.Run("tenants with no directories", func(t *testing.T) { //nolint:paralleltest // made one after the other, as the comment above the first says
		made := author(t, checkout, "yard", "tenant-owned-users-invite-only", nil, [][]string{googleForInvited})
		startsWithNoDirectories(t, made, "5 Tenant-owned users, invite only")
		holdsNoDirectories(t, made, "5 Tenant-owned users, invite only")
	})

	t.Run("tenants with no directories, a person in several", func(t *testing.T) { //nolint:paralleltest // made one after the other, as the comment above the first says
		made := author(t, checkout, "basin", "global-users-invite-only", nil, [][]string{googleForInvited})
		startsWithNoDirectories(t, made, "7 Global users, invite only")
		holdsNoDirectories(t, made, "7 Global users, invite only")
	})

	t.Run("tenants laid in over a Google method, with no directories", func(t *testing.T) { //nolint:paralleltest // made one after the other, as the comment above the first says
		made := author(t, checkout, "landing", "", nil, [][]string{googleForInvited})
		// The base's tests, the tests of sign-up among them, pass with the two methods on
		// the auth.
		if out, err := made.run(t, "go", "test", "-tags", "skipAuth", "-count=1", "./..."); err != nil {
			t.Errorf("go test -tags skipAuth ./...: %v: the base passes its own tests with the Google method beside the password\n%s", err, out)
		}
		// The author then lays the tenants in, with no directories.
		var said bytes.Buffer
		add := newAddTenancy()
		add.SetOut(&said)
		add.SetErr(&said)
		add.SetArgs([]string{"--shape", "tenant-owned-users-invite-only", "--app", made.dir})
		if err := add.Execute(); err != nil {
			t.Fatalf("impulse add tenancy --shape tenant-owned-users-invite-only error = %v\n%s", err, said.String())
		}
		for _, want := range []string{
			"Starting point: 5 Tenant-owned users, invite only.",
			"The staff auth's google method (pkg/auth/staff/google.go:",
			" is a way for an invited person to sign in and nothing more, and impulse audit reads the application as 5 Tenant-owned users, invite only with it as without it.",
		} {
			if !strings.Contains(said.String(), want) {
				t.Errorf("impulse add tenancy does not say %q:\n%s", want, said.String())
			}
		}
		made.committed(t, "impulse add tenancy", said.String())
		brief := made.read(t, handoff.File)
		for _, want := range noDirectoriesBriefSays {
			if !strings.Contains(brief, want) {
				t.Errorf("the tenancy brief does not say %q", want)
			}
		}
		vetsAsMade(t, made)
		hasTheLibrarysTenantPages(t, made)
		holdsNoDirectories(t, made, "5 Tenant-owned users, invite only")
	})

	t.Run("tenants by their directories, with no password sign-in", func(t *testing.T) { //nolint:paralleltest // made one after the other, as the comment above the first says
		made := author(t, checkout, "quay", "tenant-owned-users-by-directory", nil, nil)
		if want := "6 Tenant-owned users, by directory"; made.madeAs.Shape == nil || made.madeAs.Shape.String() != want {
			t.Errorf("impulse audit reads the staff auth as %v, want %s", made.madeAs.Shape, want)
		}
		// Both providers, each open to any organization and to no personal account, the
		// application giving the roles, and the persona method of the test environments.
		holdsNoPassword(t, made, []string{
			"azure: the accounts of any Microsoft Entra tenant; the application gives the roles",
			"google: the accounts of any Google Workspace; the application gives the roles",
			"persona: the personas of the test environments' persona provider; the application gives the roles",
		})
		// The Persona button's development sign-in page lists the cast's persona, whose
		// account the bootstrap seeds: the template names nobody to sign in as.
		namesNoPerson(t, made.read(t, ".envrc.template"))
		if bootstrap, want := made.read(t, "cmd/bootstrap/main.go"), "data.Staff().SeedCast(ctx, out)"; !strings.Contains(bootstrap, want) {
			t.Errorf("cmd/bootstrap/main.go does not seed the cast (%s)", want)
		}
		// The brief says the application is registered with a provider before it deploys to
		// an environment whose people sign in through it, and names the cast's seeding in a
		// deployment as the author's.
		for _, want := range []string{"Before the application deploys to an environment whose people sign in through Google or Microsoft it is registered with that provider", "Seed the cast where a deployment takes the seed"} {
			if !strings.Contains(made.newBrief, want) {
				t.Errorf("the brief impulse new left does not say %q", want)
			}
		}
		everyStepAsMade(t, made, []string{
			"3 directory method(s)",
			"the first administrator is invited: staff",
		})
		signsInAsDeveloped(t, made, "persona", "admin")
	})

	t.Run("roles from one directory, with no password sign-in", func(t *testing.T) { //nolint:paralleltest // made one after the other, as the comment above the first says
		made := author(t, checkout, "pier", "directory-roles", []string{"--method", "google", "--organization", "fleet.example"}, nil)
		holdsDirectoryRoles(t, made, "google: the accounts of one Google Workspace; the directory gives the roles", "APP_STAFF_GOOGLE_HOSTED_DOMAIN=fleet.example")
		everyStepAsMade(t, made, directoryRolesChecks)
		signsInAsDeveloped(t, made, "google", "staff-dev", directoryRoles...)
	})

	t.Run("roles from a Microsoft Entra tenant, with no password sign-in", func(t *testing.T) { //nolint:paralleltest // made one after the other, as the comment above the first says
		made := author(t, checkout, "dock", "directory-roles", []string{"--method", "azure", "--organization", "3f2504e0-4f89-11d3-9a0c-0305e82c3301"}, nil)
		holdsDirectoryRoles(t, made, "azure: the accounts of one Microsoft Entra tenant; the directory gives the roles", "APP_STAFF_AZURE_TENANT_ID=3f2504e0-4f89-11d3-9a0c-0305e82c3301")
		everyStepAsMade(t, made, directoryRolesChecks)
		signsInAsDeveloped(t, made, "azure", "staff-dev", directoryRoles...)
	})

	t.Run("a second browser application and a machine outlet", func(t *testing.T) { //nolint:paralleltest // made one after the other, as the comment above the first says
		made := author(t, checkout, "jetty", "", []string{"--outlet", "portal=portal/api", "--api-outlet", "devices=devices/api"}, nil)
		// The command wires both options itself, so it hands nothing on.
		if made.newBrief != "" {
			t.Errorf("impulse new left a brief: an application made with a second browser application and a machine outlet is wired as the command leaves it\n%s", made.newBrief)
		}
		// The start names no shape, so the staff auth is the base's: a password, and
		// nobody signs up until an administrator opens it.
		if want := "1 Invite only"; made.madeAs.Shape == nil || made.madeAs.Shape.String() != want {
			t.Errorf("impulse audit reads the staff auth as %v, want %s", made.madeAs.Shape, want)
		}
		// The console moved under its own path beside the second browser application, and
		// the machine outlet is mounted beside both.
		everyStepAsMade(t, made, []string{
			"flat layout, 1 site(s); not tenanted; outlets devices, portal (sessions); generated router",
			"3 outlet(s) mounted: default (/console/api, live), devices (/devices/api), portal (/portal/api, sessions, live)",
			"2 browser application(s) bound to their outlets' auths",
		})
	})

	t.Run("an auth added after one named members", func(t *testing.T) { //nolint:paralleltest // made one after the other, as the comment above the first says
		made := author(t, checkout, "wharf", "", []string{"--outlet", "members=members/api", "--outlet", "partners=partners/api"}, nil)
		// Each outlet is laid in for the staff auth; the author then gives each an auth of
		// its own, with the base's password sign-in, the members auth first. The second
		// auth's access tables are the permission store's under its own prefix: the table
		// of a group's members keeps its name.
		for _, name := range []string{"members", "partners"} {
			var said bytes.Buffer
			add := newAddAuth()
			add.SetOut(&said)
			add.SetErr(&said)
			add.SetArgs([]string{name, "--outlet", name, "--app", made.dir})
			if err := add.Execute(); err != nil {
				t.Fatalf("impulse add auth %[1]s --outlet %[1]s error = %[2]v\n%[3]s", name, err, said.String())
			}
			made.committed(t, "impulse add auth", said.String())
		}
		copied, err := filepath.Glob(filepath.Join(made.dir, "schema", "migrations", "*_PartnersAccess.up.sql"))
		if err != nil || len(copied) != 1 {
			t.Fatalf("the partners auth's access migrations = %q (%v), want one", copied, err)
		}
		access, err := os.ReadFile(copied[0])
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(access), "CREATE TABLE PartnersGroupMembers") || strings.Contains(string(access), "GroupPartners") {
			t.Errorf("%s does not keep the name of the table of a group's members:\n%s", copied[0], access)
		}
		// The commands wrote what the regenerated router and the generated contract ask
		// of the App for each auth, so the application builds, passes its own tests and
		// passes its check as the commands left it: each outlet's browser application
		// asks for its auth's pages, each auth mails to its outlet's login page, and the
		// module builds outside any workspace.
		vetsAsMade(t, made)
		testsAsMade(t, made)
		everyStepAsMade(t, made, []string{
			"3 browser application(s) bound to their outlets' auths",
		})
	})

	t.Run("an auth added beside one a tenant is made through", func(t *testing.T) { //nolint:paralleltest // made one after the other, as the comment above the first says
		made := author(t, checkout, "slip", "global-users-each-tenant-chooses", nil, nil)
		// A tenant is made through the staff auth, so its identity client takes the maker
		// of a tenant and the test configurers build it with one. The author lays in an
		// outlet for the staff auth and gives it an auth of its own, through which no
		// tenant is made: the configurers build that auth's client without the maker, so
		// the application vets as the commands left it.
		for _, step := range []struct {
			add  *cobra.Command
			args []string
		}{
			{add: newAddOutlet(), args: []string{"portal", "--prefix", "portal/api", "--auth", "staff", "--app", made.dir}},
			{add: newAddAuth(), args: []string{"members", "--outlet", "portal", "--app", made.dir}},
		} {
			var said bytes.Buffer
			step.add.SetOut(&said)
			step.add.SetErr(&said)
			step.add.SetArgs(step.args)
			if err := step.add.Execute(); err != nil {
				t.Fatalf("impulse add %s %s error = %v\n%s", step.add.Name(), strings.Join(step.args, " "), err, said.String())
			}
			made.committed(t, "impulse add "+step.add.Name(), said.String())
			if step.add.Name() == "outlet" {
				made.handsTheConsolesRename(t)
			}
		}
		vetsAsMade(t, made)
	})

	t.Run("an auth added to the second site", func(t *testing.T) { //nolint:paralleltest // made one after the other, as the comment above the first says
		made := author(t, checkout, "harbor", "", []string{"--site", "console", "--site", "portal"}, nil)
		// The console's outlet is the one declaration of the staff auth, whose management
		// the console's program generates: pointed at another auth, it would leave the
		// staff auth nothing to build on, so the command refuses it and changes nothing.
		var refused bytes.Buffer
		operators := newAddAuth()
		operators.SetOut(&refused)
		operators.SetErr(&refused)
		operators.SetArgs([]string{"operators", "--outlet", "console", "--app", made.dir})
		err := operators.Execute()
		for _, want := range []string{"the console outlet is the only outlet of its program that declares the staff auth", "the outlets that can take the operators auth are portal (impulse add site adds a site, with an outlet of its own)"} {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("impulse add auth operators --outlet console error = %v, want one that holds %q\n%s", err, want, refused.String())
			}
		}
		made.unchanged(t, "impulse add auth operators --outlet console")
		// The portal site is laid in for the staff auth; the author then gives it an auth
		// of its own, with the base's password sign-in.
		var said bytes.Buffer
		add := newAddAuth()
		add.SetOut(&said)
		add.SetErr(&said)
		add.SetArgs([]string{"partners", "--outlet", "portal", "--app", made.dir})
		if err := add.Execute(); err != nil {
			t.Fatalf("impulse add auth partners --outlet portal error = %v\n%s", err, said.String())
		}
		made.committed(t, "impulse add auth", said.String())
		// Nothing hand-written of the console site changed, nor the served suite, which
		// serves the console: only the generator's own output there.
		changed, err := made.run(t, "git", "diff", "--name-only", "HEAD~1", "HEAD", "--", "apps/console", "test/integration")
		if err != nil {
			t.Fatalf("git diff --name-only: %v\n%s", err, changed)
		}
		for _, rel := range strings.Fields(changed) {
			if !strings.HasPrefix(path.Base(rel), "zz_gen_") {
				t.Errorf("impulse add auth partners --outlet portal changed %s: the command changes nothing hand-written of another site, nor the served suite of the first", rel)
			}
		}
		if brief, err := os.ReadFile(filepath.Join(made.dir, handoff.File)); err == nil {
			account, _, found := strings.Cut(string(brief), "\n## The option set in force\n")
			if !found {
				account, _, found = strings.Cut(string(brief), "\n## The failing checks\n")
			}
			switch {
			case !found || !strings.Contains(account, "\n## What changed\n"):
				t.Errorf("the brief impulse add auth left is not in the sections the test reads it by (What changed, then The option set in force or The failing checks):\n%s", brief)
			case strings.Contains(account, "apps/console/app"):
				t.Errorf("what the brief says impulse add auth partners --outlet portal changed, and what it means, names the first site's handlers (apps/console/app):\n%s", account)
			}
		}
		// The author adds the partners auth's row to the role test, as the brief and
		// impulse check say, and commits it: the test validates the auth's role file
		// against the sites' resources together, which the application validates it
		// against at start, so it passes with the row.
		made.addsRoleRow(t, "partners")
		// The command pointed the portal's App at the partners auth, gave the data level
		// and the portal's harness what its Configurer asks, and generated the auth's
		// management into the portal's own tree, so the application builds, passes its own
		// tests and passes its check as the command left it.
		vetsAsMade(t, made)
		testsAsMade(t, made)
		everyStepAsMade(t, made, []string{
			"sites layout, 2 site(s) (console, portal) + 1 shared; not tenanted; no outlets; generated router",
			"2 outlet(s) mounted: console: default (/api, live); portal: default (/api, live)",
			"2 browser application(s) bound to their outlets' auths",
			"the first administrator is invited: partners, staff",
		})
	})

	t.Run("roles from another identity provider, with no password sign-in", func(t *testing.T) { //nolint:paralleltest // made one after the other, as the comment above the first says
		made := author(t, checkout, "berth", "directory-roles", []string{"--method", "oidc:okta", "--organization", "https://id.fleet.example"}, nil)
		holdsDirectoryRoles(t, made, "okta: the accounts of one organization's identity provider; the directory gives the roles", "APP_STAFF_OKTA_ISSUER=https://id.fleet.example")
		everyStepAsMade(t, made, directoryRolesChecks)
		signsInAsDeveloped(t, made, "okta", "staff-dev", directoryRoles...)
	})
}

// readShape reads the staff auth of the application as impulse audit does.
func readShape(t *testing.T, dir string) *shape.Auth {
	t.Helper()

	a, err := app.Discover(dir)
	if err != nil {
		t.Fatalf("app.Discover() error = %v", err)
	}
	reading, err := shape.Read(a)
	if err != nil {
		t.Fatalf("shape.Read() error = %v", err)
	}
	for i := range reading.Auths {
		if reading.Auths[i].Name == "staff" {
			return &reading.Auths[i]
		}
	}
	t.Fatalf("impulse audit reads no staff auth in %s", dir)

	return nil
}
