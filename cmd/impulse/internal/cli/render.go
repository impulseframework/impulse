package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/go-playground/errors/v5"
	"github.com/spf13/cobra"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/ci"
	"github.com/impulseframework/impulse/cmd/impulse/internal/check"
	"github.com/impulseframework/impulse/cmd/impulse/internal/handoff"
	"github.com/impulseframework/impulse/cmd/impulse/internal/ledger"
	"github.com/impulseframework/impulse/cmd/impulse/internal/names"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton"
	transition_ "github.com/impulseframework/impulse/cmd/impulse/internal/transition"
)

func newRender() *cobra.Command {
	var (
		modulePath string
		name       string
		devRoot    string
	)

	cmd := &cobra.Command{
		Use:   "render [<candidate> <dir>]",
		Short: "Write the owned files from the code, or render one embedded skeleton into a directory (developer form)",
		Long: `render has two forms; the arguments decide which.

With no arguments, inside an application (a go.mod at the working directory), render writes
the files impulse owns from the application's code: today the CI workflows,
.github/workflows/ci.yml, with one browser job per workspace, the //impulse:ci line's
choices and the action and tool pins this impulse carries, .github/workflows/ci-cache.yml
beside it, and .github/workflows/security-scan.yml, the daily vulnerability check and image
scan of the default branch and the latest release. impulse check compares the committed
files with the same rendering and fails a hand edit, so this is the command that brings
them back into agreement after a change to the code, and the second step of moving the
framework pin: go get -tool github.com/impulseframework/impulse/cmd/impulse@<version>, then
go tool impulse render, then go tool impulse check.

With a candidate and a directory, render copies one of the embedded skeleton templates into
a new or empty directory under the module path --module names, rewriting every import and
go.mod to it, and pins the framework as impulse new does: go.mod requires the framework
module at the running impulse's version and the web roots pin the browser packages at it
(an impulse installed from a commit pins them at the release named by the last step of the
upgrade ledger, since a commit publishes none), resolved with go get -tool and settled with
go mod tidy. It is the primitive impulse new builds on, and the way the templates are
validated: render one, then build, test, and check the result. The placeholder auth (staff)
is kept; new renames it. The application is named after the module path's last segment
unless --name says otherwise.

With --dev-root, go.mod requires the framework at a placeholder version and replaces the
module with that checkout, so the application builds against local framework work instead
of a release; an impulse built from a checkout, which names no version the module proxy
serves, renders only this way. The replace line is not for committing.`,
		Args: cobra.RangeArgs(0, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			switch len(args) {
			case 0:
				return renderOwned(cmd.OutOrStdout(), ".")
			case 1:
				return errors.Newf("render takes no arguments inside an application (it writes the owned files from the code), or a candidate and a directory (impulse render <candidate> <dir> --module <path>); %q alone is neither", args[0])
			}
			if modulePath == "" {
				return errors.New("--module is required to render a candidate: the module path of the rendered application")
			}
			appName, err := appName(name, modulePath)
			if err != nil {
				return err
			}
			pins, err := frameworkPins(check.RunningBuild(), devRoot)
			if err != nil {
				return err
			}
			got, err := skeleton.Render(&skeleton.Options{Candidate: args[0], Dir: args[1], ModulePath: modulePath, Name: appName, DevRoot: devRoot, Version: pins.version, WebVersion: pins.web})
			if err != nil {
				return err
			}
			if err := settlePin(cmd.Context(), check.OSExec{}, args[1], pins); err != nil {
				return err
			}

			port, emulator, firestore := templatePorts(args[1])
			web, err := webWorkspaces(args[1])
			if err != nil {
				return err
			}
			report := renderReport{
				candidate: args[0], dir: args[1], modulePath: modulePath, name: appName, devRoot: devRoot, pin: pins.resolved(),
				rendered: got, port: port, emulator: emulator, firestore: firestore, web: web,
				styled: isTerminal(cmd.OutOrStdout()),
			}
			report.write(cmd.OutOrStdout())

			return nil
		},
	}

	cmd.Flags().StringVar(&modulePath, "module", "", "module path of the rendered application (required with a candidate)")
	cmd.Flags().StringVar(&name, "name", "", "the application's name: "+nameUse+" (default: the module path's last segment)")
	cmd.Flags().StringVar(&devRoot, "dev-root", "", "a checkout of the framework to build against instead of the pin (go.mod replaces the module with it; that line is not for committing)")

	return cmd
}

// renderOwned writes the files impulse owns from the code of the application at dir, and
// says for each whether it was written or already read as the code renders.
func renderOwned(w io.Writer, dir string) error {
	if _, err := os.Stat(filepath.Join(dir, goModFile)); err != nil {
		return errors.Newf("no go.mod at %s: run render with no arguments from an application root, or name a candidate and a directory to render a skeleton (impulse render <candidate> <dir> --module <path>)", dir)
	}
	a, err := app.Discover(dir)
	if err != nil {
		return err
	}
	outcome, err := ci.Write(a)
	if err != nil {
		return err
	}
	states := make([]string, 0, len(outcome.Files))
	for _, f := range outcome.Files {
		state := "unchanged"
		if f.Written {
			state = "written"
		}
		states = append(states, f.File+" "+state)
	}
	fmt.Fprintf(w, "Rendered the owned files from the code: %s.\n", strings.Join(states, ", "))

	return nil
}

var (
	portLine      = regexp.MustCompile(`(?m)^export PORT=(\d+)`)
	emulatorLine  = regexp.MustCompile(`(?m)^export SPANNER_EMULATOR_PORT=(\d+)`)
	firestoreLine = regexp.MustCompile(`(?m)^export FIRESTORE_EMULATOR_PORT=(\d+)`)
)

// templatePorts reads the server and emulator ports the rendered application's
// development environment template names, or empty strings when it has none. A taken
// port is the first thing a fresh application trips on, and the failure hides in a
// process pane, so the ports are worth stating up front.
func templatePorts(dir string) (port, emulator, firestore string) {
	data, err := os.ReadFile(filepath.Join(dir, ".envrc.template"))
	if err != nil {
		return "", "", ""
	}
	if m := portLine.FindSubmatch(data); m != nil {
		port = string(m[1])
	}
	if m := emulatorLine.FindSubmatch(data); m != nil {
		emulator = string(m[1])
	}
	if m := firestoreLine.FindSubmatch(data); m != nil {
		firestore = string(m[1])
	}

	return port, emulator, firestore
}

// renderReport is what the render command and impulse new tell the user: what was made
// in a few lines, what impulse new composed on top of it, and then the numbered steps to a
// running application. The steps are the part a reader acts on, so they carry the emphasis
// when the output is a terminal, and they are the last thing written. Every line either
// command prints after its flags are settled is written by the four methods below
// (writeMade, writeComposing, writeComposed, writeSteps), so the form of the output lives
// here and its test is TestRenderReport.
type renderReport struct {
	// headline replaces the "Rendered ..." line when set (impulse new); gitNote reports
	// the first commit; options adds the step that names the options to add next.
	headline, gitNote string
	options           bool
	// pin is the version the rendering pinned the framework at and resolved through the
	// module proxy; "" for a rendering against a checkout.
	pin string

	candidate, dir, modulePath, devRoot string
	// name is the application's name when the rendering set one.
	name     string
	rendered *skeleton.Rendered
	// port, emulator and firestore are the server's, the Spanner emulator's and the
	// Firestore emulator's ports from the environment template; firestore is empty for
	// a template that starts no Firestore emulator.
	port, emulator, firestore string
	// web lists the browser workspaces and the ng serve ports of their projects.
	web []webWorkspace
	// installed lists the web roots the tool installed the browser packages in (bun
	// install), and formatted says it formatted their browser files with the prettier
	// the install brought; impulse new does both, and the developer form neither.
	installed []string
	formatted bool
	// composed is what impulse new composed on top of the first commit; nil where it
	// composed nothing.
	composed *composition
	// signIn is how a development run signs a person in where the application starts
	// with no password sign-in; nil for an application whose development login is the
	// base's, admin with a password.
	signIn *developmentSignIn
	// styled turns on ANSI bold for the heading and step numbers.
	styled bool
}

// composition is what impulse new's composed options came to, as the report says it.
type composition struct {
	// options names each composed option, one line each.
	options []string
	// start is the starting point the command was given with --shape, nil without one.
	start *startingPoint
	// launch says the agent is launched on the brief once the report has said what was
	// composed (--agent).
	launch bool
	// installs are the sentences of a second install that failed in a web root.
	installs []string
	// results are the check's, run once over the options as composed.
	results []check.Result
	// changes are the options' changes, for what each left to the agent.
	changes []*transition_.Change
	// handoff is the report of the brief written for the agent; nil where the check was
	// clean and the changes listed nothing, so no brief was written.
	handoff *handoffReport
	// verified says the agent was launched and its work verified clean.
	verified bool
	// committed says impulse new committed the options as the second commit; refused is
	// the sentence of a git that refused it, which left them staged.
	committed bool
	refused   string
}

// developmentSignIn is how a development run signs a person in where the application
// starts with no password sign-in: the registration of the sign-in method the person
// goes through, and who the run answers that sign-in as.
type developmentSignIn struct {
	method, as string
}

// webWorkspace is one Angular workspace in the rendered tree.
type webWorkspace struct {
	// Dir is the workspace directory relative to the application root.
	Dir string
	// Projects maps each project to its development ng serve port, 0 when unset.
	Projects []webProject
}

type webProject struct {
	Name string
	Port int
	// Path is where the dev server serves the project, its servePath with a trailing
	// slash: / for a project at the root, /console/ for one under a mount path.
	Path string
}

// write writes the report of a rendering that composed nothing: what was made, then the
// ports and the steps.
func (r *renderReport) write(w io.Writer) {
	r.writeMade(w)
	r.writeSteps(w)
}

// writeMade writes what was made: the application, its name, its pin, the install and
// the formatting the tool did, the first commit, and the checkout it builds against.
func (r *renderReport) writeMade(w io.Writer) {
	if r.headline != "" {
		fmt.Fprintln(w, r.headline)
	} else {
		fmt.Fprintf(w, "Rendered %s into %s as %s (%d files).\n", r.candidate, r.dir, r.modulePath, r.rendered.Files)
	}
	if r.name != "" {
		fmt.Fprintf(w, "Named %s: the web package, APP_SERVICE_NAME, and the development database carry it.\n", r.name)
	}
	if r.pin != "" {
		fmt.Fprintf(w, "Pinned the framework in go.mod at %s, the impulse that rendered the application, so CI's go tool impulse check runs the same code; %s.\n", r.pin, r.webPins())
	}
	switch {
	case len(r.installed) > 0 && r.formatted:
		fmt.Fprintf(w, "Installed the browser packages in %s (bun install, which wrote bun.lock) and formatted the browser files with the prettier each web root pins.\n", strings.Join(r.installed, ", "))
	case len(r.installed) > 0:
		fmt.Fprintf(w, "Installed the browser packages in %s (bun install, which wrote bun.lock).\n", strings.Join(r.installed, ", "))
	}
	if r.gitNote != "" {
		fmt.Fprintln(w, r.gitNote)
	}
	if r.rendered.Replace != "" {
		fmt.Fprintf(w, "go.mod replaces the framework module with the checkout at %s, so the application builds against it; that line is not for committing.\n", r.rendered.Replace)
	}
}

// writeComposing writes the options impulse new composes on top of the first commit, one
// line each, before it composes them.
func (r *renderReport) writeComposing(w io.Writer) {
	fmt.Fprintf(w, "\nComposing on top of the first commit:\n")
	for _, option := range r.composed.options {
		fmt.Fprintf(w, "  - %s\n", option)
	}
}

// writeComposed writes what composing the options came to, only what needs the
// developer: where the options stand (committed, or staged where git refused), a second
// install that failed, the checks that failed or warned (impulse check lists them all),
// and either the clean sentence or what the options left to the agent and the brief
// written for it, then the starting point. What each option changed is the brief's and
// the second commit's message.
func (r *renderReport) writeComposed(w io.Writer) {
	c := r.composed
	switch {
	case c.committed:
		fmt.Fprintf(w, "Committed the composed options as the second commit; its message says what each one changed and why.\n")
	case c.refused != "":
		fmt.Fprintln(w, c.refused)
	default:
		fmt.Fprintf(w, "The composed options are staged on top of the first commit.\n")
	}
	for _, failed := range c.installs {
		fmt.Fprintln(w, failed)
	}
	var shown []check.Result
	for _, res := range c.results {
		if res.Status == check.Fail || res.Status == check.Warn {
			shown = append(shown, res)
		}
	}
	if len(shown) > 0 {
		fmt.Fprintf(w, "\nimpulse check, the checks that failed or warned:\n")
		check.Report(w, shown)
	}
	switch {
	case c.handoff == nil && c.committed && len(c.changes) == 1:
		fmt.Fprintf(w, "\nThe check is clean: the option is wired.\n")
	case c.handoff == nil && c.committed:
		fmt.Fprintf(w, "\nThe check is clean: the %d options are wired.\n", len(c.changes))
	case c.handoff == nil && len(c.changes) == 1:
		fmt.Fprintf(w, "\nThe check is clean: the option is wired. Review the diff and open the pull request.\n")
	case c.handoff == nil:
		fmt.Fprintf(w, "\nThe check is clean: the %d options are wired. Review the diff and open the pull request.\n", len(c.changes))
	default:
		var left strings.Builder
		for _, change := range c.changes {
			writeLeft(&left, change)
		}
		if !c.launch {
			fmt.Fprintf(&left, "Wrote the brief to %s: %s.\n", handoff.File, c.handoff.obligations())
		}
		if left.Len() > 0 {
			fmt.Fprintf(w, "\n%s", left.String())
		}
	}
	if c.start != nil {
		fmt.Fprintln(w)
		c.start.writeLines(w)
	}
}

// writeSteps writes the ports and the one list of next steps: the steps that finish the
// creation (the agent on a brief that stands, its verification, and the commit of the
// agent's work on top of the two impulse new made) before the steps that run the
// application, since some shapes do not start until the brief's work is done.
func (r *renderReport) writeSteps(w io.Writer) {
	list := &stepList{w: w, styled: r.styled}
	r.writePorts(w, list.bold)

	list.heading()
	next, note := list.nextf, list.notef
	next("cd %s", r.dir)
	if c := r.composed; c != nil && c.handoff != nil {
		switch {
		case !c.verified:
			c.handoff.steps(list)
			if c.committed {
				next("git add -A && git commit")
				note("Once the verification is clean: the agent's work is a commit of its own, on top of the two")
				note("impulse new made.")
			}
		case c.committed:
			next("git add -A && git commit")
			note("The agent's work verified clean and is in the working tree: review the diff, then commit")
			note("it on top of the two impulse new made.")
		}
	}
	next("cp .envrc.template .envrc && direnv allow")
	if len(r.web) > 0 && len(r.installed) == 0 {
		r.installSteps(next, note)
	}
	if len(r.web) > 0 && !r.formatted {
		r.formatStep(next, note)
	}
	next("overmind start")
	// The browser apps' dev servers, and the login page of the first, where a person signs
	// in once everything listens.
	var urls []string
	where := ""
	for _, ws := range r.web {
		for _, p := range ws.Projects {
			if p.Port == 0 {
				continue
			}
			if where == "" {
				where = fmt.Sprintf(" on the %s's login page", p.Name)
			}
			urls = append(urls, fmt.Sprintf("%s at http://127.0.0.1:%d%s", p.Name, p.Port, p.Path))
		}
	}
	if len(urls) > 0 {
		note("Everything, with ng serve for the %s.", strings.Join(urls, " and the "))
	}
	note("The first run compiles and bootstraps before it listens. Wait for \"Starting Server\",")
	r.signInNotes(note, where)
	r.optionsStep(next, note)
}

// signInNotes ends the note of the step that starts the application with how a person
// signs in once it listens: where says where the person signs in, the login page of the
// first browser app a dev server serves, or nothing for an application without one. The
// base's development login is admin with a password; an application that starts with no
// password sign-in names the method a person goes through and who a development run
// answers it as (signIn).
func (r *renderReport) signInNotes(note func(format string, args ...any), where string) {
	if r.signIn == nil {
		note("then sign in%s as admin with the password \"open-the-console-first\".", where)

		return
	}
	note("then sign in%s through the %s method.", where, r.signIn.method)
	note("A development run answers that sign-in as %s.", r.signIn.as)
}

// writePorts states the development ports the environment template names: the server's
// and the Spanner emulator's, and the Firestore emulator's when the template starts one.
// Nothing is written for a template that names no server port.
func (r *renderReport) writePorts(w io.Writer, bold func(string) string) {
	switch {
	case r.port != "" && r.firestore != "":
		fmt.Fprintf(w, "\n%s the server listens on :%s, the Spanner emulator on :%s and the Firestore emulator on :%s.\n", bold("Ports:"), r.port, r.emulator, r.firestore)
		fmt.Fprintf(w, "       All three are set in .envrc.template; change them there if one is taken.\n")
	case r.port != "":
		fmt.Fprintf(w, "\n%s the server listens on :%s and the Spanner emulator on :%s.\n", bold("Ports:"), r.port, r.emulator)
		fmt.Fprintf(w, "       Both are set in .envrc.template; change them there if either is taken.\n")
	}
}

// webPins says what the web roots pin beside a framework pin resolved through the proxy:
// a release's own browser packages, or, under a commit, which publishes none, those of the
// release the upgrade ledger's last step names (ledger.Latest, as frameworkPins takes it).
func (r *renderReport) webPins() string {
	if ledger.IsRelease(r.pin) {
		return "the web roots pin the browser packages to match"
	}

	return "a commit publishes no browser packages, so the web roots pin them at the release the upgrade ledger's last step names, and weblib.sh local attaches a framework checkout's own"
}

// installSteps says how the browser apps' packages are installed, once, in each web
// root, where the tool installed none: the developer form (impulse render) and an
// application rendered against a framework checkout; impulse new installs every other
// application itself. An application rendered against a framework checkout links the
// browser packages built from that checkout (weblib.sh, which needs it). Every other
// application installs the published packages its web roots pin, and that install writes
// the lockfile the workflows install from: no rendering carries one, since the pins it
// would lock are the release's own, written into package.json by the rendering. The
// lockfile is the application's to commit, and impulse check fails while a web root has
// none (package-manager).
func (r *renderReport) installSteps(next, note func(format string, args ...any)) {
	if r.devRoot != "" || r.rendered.Replace != "" {
		for _, ws := range r.web {
			next("(cd %s && ./weblib.sh local)", ws.Dir)
		}
		note("Once, for the browser apps: builds the framework's web packages, publishes them to the local")
		note("yalc store, links them, and runs bun install. weblib.sh expects the framework checkout beside")
		note("this application as impulse; set IMPULSE otherwise.")

		return
	}
	for _, ws := range r.web {
		next("(cd %s && bun install)", ws.Dir)
	}
	note("Once, for the browser apps: installs the packages each web root pins and writes its bun.lock,")
	note("which the workflows install from (bun ci, with bun %s). Commit bun.lock: impulse check fails", ci.Bun)
	note("while a web root has none.")
}

// formatStep says to hold the browser files to the formatter once the web roots'
// packages are installed, where the tool did not format them: the developer form, an
// application rendered against a framework checkout, and one whose install left no
// prettier. The rendering wrote them under the application's own names and could not
// wrap the lines again, since the formatter is the prettier each web root pins and exists
// only after the install. Whether a file needs it depends on the names: ones as long as
// the skeleton's own leave every line as it was, so the step says what it does and
// claims nothing about what it will find.
func (r *renderReport) formatStep(next, note func(format string, args ...any)) {
	next("impulse check --only prettier --fix")
	note("Once, after the install: holds the browser files to the prettier each web root pins, which")
	note("the install brings, and wraps again any line your names made longer or shorter. Where they")
	note("left every line as it was, it changes nothing; impulse check fails on a file that needs it.")
}

// optionsStep names the options an application takes on afterwards, when the report is
// for a new application.
func (r *renderReport) optionsStep(next, note func(format string, args ...any)) {
	if !r.options {
		return
	}
	next("impulse add tenancy | impulse add outlet <name> --prefix <p> --auth <auth> | impulse add auth <name> --outlet <outlet>")
	note("Options are added one at a time from a clean tree; each ends in a handoff brief for the")
	note("wiring the tool cannot do and a check that says when it is done.")
}

// stepList writes a numbered list of next steps: the heading, each step numbered from 1,
// and the notes under a step, indented to its text. The heading and the step numbers are
// bold where the output is a terminal (styled).
type stepList struct {
	w      io.Writer
	styled bool
	step   int
}

// bold wraps s in ANSI bold where the list is styled.
func (l *stepList) bold(s string) string {
	if !l.styled {
		return s
	}

	return "\x1b[1m" + s + "\x1b[0m"
}

// heading writes the empty line and the "Next steps" heading the list opens with.
func (l *stepList) heading() {
	fmt.Fprintf(l.w, "\n%s\n", l.bold("Next steps"))
}

// nextf writes the next step, numbered.
func (l *stepList) nextf(format string, args ...any) {
	l.step++
	fmt.Fprintf(l.w, "  %s %s\n", l.bold(fmt.Sprintf("%d.", l.step)), fmt.Sprintf(format, args...))
}

// notef writes a line under the step before it.
func (l *stepList) notef(format string, args ...any) {
	fmt.Fprintf(l.w, "     %s\n", fmt.Sprintf(format, args...))
}

// webWorkspaces lists the rendered tree's Angular workspaces with each project's
// development ng serve port, read from angular.json.
func webWorkspaces(dir string) ([]webWorkspace, error) {
	a, err := app.Discover(dir)
	if err != nil {
		return nil, errors.Wrap(err, "app.Discover()")
	}

	workspaces := make([]webWorkspace, 0, len(a.WebApps))
	for _, w := range a.WebApps {
		projects, err := a.ReadAngular(w.Dir)
		if err != nil {
			return nil, err
		}
		ws := webWorkspace{Dir: w.Dir}
		for i := range projects {
			p := &projects[i]
			ws.Projects = append(ws.Projects, webProject{Name: p.Name, Port: p.DevPort, Path: servedPath(p.ServePath)})
		}
		workspaces = append(workspaces, ws)
	}
	sort.Slice(workspaces, func(i, j int) bool { return workspaces[i].Dir < workspaces[j].Dir })

	return workspaces, nil
}

// servedPath is the browser path a dev server answers at: its servePath with a trailing
// slash, / when it names none.
func servedPath(servePath string) string {
	trimmed := strings.Trim(servePath, "/")
	if trimmed == "" {
		return "/"
	}

	return "/" + trimmed + "/"
}

// isTerminal reports whether w is a character device such as a terminal, where ANSI
// styling renders. NO_COLOR in the environment turns styling off regardless.
func isTerminal(w io.Writer) bool {
	if _, noColor := os.LookupEnv("NO_COLOR"); noColor {
		return false
	}
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}

	return info.Mode()&os.ModeCharDevice != 0
}

// nameUse says what the application's name reaches, for the flag help of new and render.
const nameUse = "the web package (<name>-web), APP_SERVICE_NAME, and the development database"

// appName settles the application's name: the --name flag when given, else the module
// path's last segment, which is what a module is named after. A derived name that is not
// one (example.com/acme/beacon.service) asks for the flag rather than guessing.
func appName(flag, modulePath string) (string, error) {
	if flag != "" {
		return flag, names.ValidateApp(flag)
	}
	name := names.App(modulePath)
	if err := names.ValidateApp(name); err != nil {
		return "", errors.Newf("the module path %s does not end in an application name (%q is not one: %s); pass --name", modulePath, name, names.AppGuidance)
	}

	return name, nil
}
