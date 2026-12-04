package cli

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/go-playground/errors/v5"
	"github.com/spf13/cobra"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
	"golang.org/x/term"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/ci"
	"github.com/impulseframework/impulse/cmd/impulse/internal/authpkg"
	"github.com/impulseframework/impulse/cmd/impulse/internal/check"
	"github.com/impulseframework/impulse/cmd/impulse/internal/framework"
	"github.com/impulseframework/impulse/cmd/impulse/internal/handoff"
	"github.com/impulseframework/impulse/cmd/impulse/internal/ledger"
	"github.com/impulseframework/impulse/cmd/impulse/internal/names"
	"github.com/impulseframework/impulse/cmd/impulse/internal/shape"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton"
	transition_ "github.com/impulseframework/impulse/cmd/impulse/internal/transition"
)

// newFlags are impulse new's own flags; the composed options ride composedOptions and the
// handoff flags transitionFlags.
type newFlags struct {
	modulePath string
	name       string
	authName   string
	devRoot    string
	skipGit    bool
	opts       composedOptions
	transition transitionFlags
}

func (nf *newFlags) bind(cmd *cobra.Command) {
	cmd.Flags().StringVar(&nf.modulePath, "module", "", "module path of the application (required)")
	cmd.Flags().StringVar(&nf.name, "name", "", "the application's name: "+nameUse+" (default: the module path's last segment)")
	cmd.Flags().StringVar(&nf.authName, "auth", "", "the first auth's name: "+names.Guidance+" (asked when not given; no default)")
	cmd.Flags().StringVar(&nf.devRoot, "dev-root", "", "a checkout of the framework to build against instead of the pin (go.mod replaces the module with it; that line is not for committing)")
	cmd.Flags().BoolVar(&nf.skipGit, "skip-git", false, "do not initialize a git repository and make the first commit")
	cmd.Flags().BoolVar(&nf.opts.tenancy, tenancyFlag, false, "compose the tenancy option: tenant-scoped resources under a tenant segment, roles per tenant")
	cmd.Flags().StringVar(&nf.opts.tenantTable, tenantTableFlag, "Tenants", "the tenant-record table when --tenancy is given, PascalCase and plural")
	cmd.Flags().BoolVar(&nf.opts.tenants.oneTenant, shape.OneTenantFlag, false, "with --tenancy, "+oneTenantUsage)
	cmd.Flags().Bool(shape.DirectoriesFlag, true, "with --tenancy, "+directoriesUsage)
	bindShape(cmd, &nf.opts.shapeKey, shape.OfNew(), "the first auth's sign-in methods where the shape has no password sign-in, and the tenants' choices, composing --tenancy, where it has tenants")
	cmd.Flags().StringVar(&nf.opts.method, methodFlag, "", "with --shape "+directoryRolesKey()+", the one directory that gives the roles: google, azure, or oidc:<registration> for another identity provider; google and azure take :<registration> too, to name the registration (asked when not given)")
	cmd.Flags().StringVar(&nf.opts.organization, organizationFlag, "", "with --shape "+directoryRolesKey()+", the directory's one organization: a Google Workspace by its domain (fleet.example), a Microsoft Entra tenant by its tenant id, another identity provider by its issuer, an https URL (https://id.fleet.example) (asked when not given)")
	cmd.Flags().StringArrayVar(&nf.opts.outlets, "outlet", nil, "compose a session outlet, <name>=<prefix> (repeatable), such as portal=portal/api")
	cmd.Flags().StringArrayVar(&nf.opts.apiOutlets, "api-outlet", nil, "compose a machine outlet, <name>=<prefix> (repeatable), such as machines=machines: a surface with no browser whose requests carry the tokens the console's auth issues")
	cmd.Flags().StringArrayVar(&nf.opts.sites, "site", nil, "compose the sites layout: two or more site names (repeatable), the first being what the base site becomes under apps/")
	cmd.Flags().BoolVar(&nf.opts.files, "files", false, "compose the file store: APP_FILE_STORE, the development directory, the cleanup job and its scheduled method")
	nf.transition.bindAgent(cmd)
	_ = cmd.MarkFlagRequired("module")
}

// newDeps are what impulse new reads besides its flags: the running impulse's build, whose
// version the new application's go.mod pins as its impulse tool; the runner of the commands
// it runs (the go command that resolves that pin through the module proxy, bun, git, and
// what the composed options and the check run); and the checks the composed options end
// in. newNew passes the real ones; tests pass fakes.
type newDeps struct {
	build  func() check.Build
	run    check.Execer
	checks func(ctx context.Context, env *check.Env) []check.Result
}

// newLong is the help text of impulse new, which names the shapes its --shape takes.
func newLong() string {
	return `new renders the base skeleton (flat layout, one auth, nothing else on) into a new or empty
directory under the module path you name, and names the application's first auth: the
population that signs in, as a lowercase plural (staff, members, partners, devices). The
auth is a package, pkg/auth/<name>, and its name is also the prefix of its tables, its
cookie, and the stem of its role file, so it is asked for when --auth is not given, and
there is no default: a default word would land in every application whose author skipped
the question.

The application is named after the module path's last segment (github.com/acme/beacon names
beacon) unless --name says otherwise; the name is the web package (<name>-web), APP_SERVICE_NAME,
and the development Spanner project, instance, and database in .envrc.template.

The skeleton's generated files are the generator's under the skeleton's own auth name,
staff. Under any other name new runs the application's generators once (go generate ./...)
before the first commit, so the application is committed as its generators write it and
does not change when it is regenerated; the generators read the schema through the
Spanner emulator, so a container runtime has to be running.

The rendered tree is committed as the application's first commit (--skip-git leaves it
uncommitted), so impulse add can start from a clean tree.

Before that commit new installs the browser packages (bun install in each web root, which
writes the bun.lock the workflows install from) and formats the browser files with the
prettier each web root pins, so the first commit holds both and the application passes its
own check as it was made. new needs bun for this and refuses without it, before it writes
anything. An application made with --dev-root is not installed: its next steps say how to
attach the checkout's browser packages.

Options are added afterwards, each as one reviewable change: impulse add tenancy, impulse
add outlet <name>, impulse add auth <name>, impulse add site <name>. Or they are composed
into the creation: --tenancy, --outlet <name>=<prefix> (repeatable; --api-outlet for a
machine surface), and --site <name> (two or more, the first being what the base site
becomes under apps/) apply the same transitions to the fresh tree in order, tenancy first
and the sites last, and end in one check and one handoff brief carrying every obligation,
so the agent wires the whole shape in one sitting. The first commit is the base alone and the second
is the composed options, so they are one reviewable diff on top of it, and the second commit's
message says what each option changed and why. What the brief leaves is the agent's work, which goes in a
commit of its own after it.

--shape names a sign-in shape to start from: ` + shape.Keys(shape.OfNew()) + `.

The last four are the shapes of an application with tenants: each composes --tenancy and
fills in the tenants' choices. The two tenant-owned shapes hold a person to one tenant (--one-tenant-per-person, which
has every auth build its identity client with identity.WithOneTenantPerPerson()); in the
two global ones a person can be in several. The two invite-only shapes write an
application whose tenants have no directories (--tenant-directories=false): a tenant's
people come by invitation alone, and a Google, Microsoft or other provider's method added
later with the application giving the roles is a way for an invited person to sign in
and nothing more, so impulse audit still reads the application as the invite-only shape.
The other two write the tenant
directories. A flag given beside --shape that contradicts it is refused, naming both
(--tenancy=false, --one-tenant-per-person with a global shape, --tenant-directories with
an invite-only one).

Two shapes have no password sign-in, and an application started from one has no password
method: no password form on its login page, no password on a person's account page, and
no password account among its development logins.

  - tenant-owned-users-by-directory: every person of a tenant signs in through the
    tenant's own directory, so the first auth registers a Google method open to any Google
    Workspace and a Microsoft method open to any Microsoft Entra tenant, neither with
    personal accounts, with the application giving the roles. That is the one way the
    shape starts: nothing is asked about a provider, and no flag takes one provider or
    another width; another width is your change to what was written. The application is
    registered at both providers before it deploys. Its own people, the first
    administrator among them, accept their invitation through either method. The persona
    method is registered beside them for the test environments, and a development run
    signs its administrator in as the persona admin.
  - directory-roles: one organization's directory gives every role, so the first auth
    registers that directory's method alone, no first administrator is invited, and
    nothing in the application gives a role. --method names the directory (google,
    azure, or oidc:<registration> for another identity provider) and --organization its
    one organization (a Google Workspace's domain, a Microsoft Entra tenant's id, another
    provider's issuer, which is an https URL); each is asked for when not given. It is an
    application without tenants. A development run signs in through the simulated
    directory, as the person and with the roles the environment template names
    (APP_USERNAME, APP_ROLES).

Either start writes the application's tests for the sign-in it has: the served suite
signs in through the simulated directory (go test -tags skipAuth ./...), the spec of the
browser application's login page expects a button for each method and no password form,
and the base's tests of what the auth does not have are taken out, each named with the
reason.

In global-users-by-directory the first auth keeps its password method, and the command
says which impulse add method adds the directory method a tenant's people come through;
until it is added impulse audit reads the application as the invite-only shape beside it.

The other shapes of an application without tenants are a sign-in method's (impulse add
auth and impulse add method take them). Without --shape, and in every shape but those
two, the first auth signs in with a password; a directory method joins it afterwards
with impulse add method, registered beside the password method on the same Auth.

` + newPinsLong
}

// newPinsLong is the last paragraph of impulse new's help: what the application's go.mod
// and web roots pin the framework at.
const newPinsLong = `The application's go.mod requires the framework module, github.com/impulseframework/impulse,
at the impulse running new: a release's version, or the pseudo-version of the commit an
impulse installed with go install github.com/impulseframework/impulse/cmd/impulse@<commit>
was built from. The tool directive CI's go tool impulse check runs names impulse's package
in that module, so the templates the application starts from and the check are the same
code; new resolves the pin with go get -tool, through the module proxy. The web roots pin
the browser packages at the release's version. Only a release publishes them, so an impulse
installed from a commit pins them at the release named by the last step of the upgrade
ledger (impulse upgrade), which can stand behind the latest release and behind the commit;
weblib.sh local attaches the packages of a framework checkout in their place. An impulse
built from a checkout (go build, go run) names no version the proxy serves, so new refuses
it before writing anything, unless --dev-root names the checkout to build against: then
go.mod requires the framework at a placeholder version and replaces the module with the
checkout, a line that is not for committing.`

func newNew() *cobra.Command {
	return newNewWith(newDeps{build: check.RunningBuild, run: check.OSExec{}, checks: runAllChecks})
}

func newNewWith(d newDeps) *cobra.Command {
	var nf newFlags

	cmd := &cobra.Command{
		Use:   "new <dir>",
		Short: "Create an Impulse application: the base skeleton under your module path, its first auth named",
		Long:  newLong(),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			start, err := nf.opts.settleShape(cmd)
			if err != nil {
				return err
			}
			pins, err := frameworkPins(d.build(), nf.devRoot)
			if err != nil {
				return err
			}
			reserved, err := skeleton.Reserved(skeleton.Base)
			if err != nil {
				return err
			}
			if nf.authName == "" {
				nf.authName, err = askAuthName(cmd)
				if err != nil {
					return err
				}
			}
			if err := names.ValidateAuth(nf.authName, reserved); err != nil {
				return err
			}
			nf.opts.authName = nf.authName
			if err := nf.opts.settleStart(cmd, start); err != nil {
				return err
			}
			appName, err := appName(nf.name, nf.modulePath)
			if err != nil {
				return err
			}
			transitions, err := nf.opts.transitions()
			if err != nil {
				return err
			}
			if len(transitions) > 0 && nf.skipGit {
				return errors.New("composed options need the first commit to build on; drop --skip-git, or add them afterwards with impulse add")
			}
			if start != nil {
				nf.transition.start = nf.opts.startingPoint(start)
			}

			made := &creation{
				deps: d,
				base: &scaffold{
					dir: args[0], modulePath: nf.modulePath, name: appName, authName: nf.authName, devRoot: nf.devRoot,
					pins: pins, skipGit: nf.skipGit, composing: len(transitions) > 0,
					signIn: nf.opts.developmentSignIn(start),
				},
				opts: &nf.opts, flags: &nf.transition, transitions: transitions,
			}

			return made.run(cmd)
		},
	}
	nf.bind(cmd)

	return cmd
}

// creation is impulse new once its flags are settled: the base to render, the options to
// compose on top of its first commit with the handoff's flags, and what it runs them with.
type creation struct {
	deps        newDeps
	base        *scaffold
	opts        *composedOptions
	flags       *transitionFlags
	transitions []transition
}

// run renders the base, composes the options on top of it, and says what it made and what
// is next, the one list of next steps last. The ports and the browser apps the list names
// are read from the tree as the options left it. With --agent the agent is launched on
// the brief after the report has said what was composed; an unclean verification is
// returned after the list, so the command still exits 1.
func (c *creation) run(cmd *cobra.Command) error {
	out := cmd.OutOrStdout()
	report, err := renderBase(cmd, c.deps.run, c.base)
	if err != nil {
		return err
	}
	report.writeMade(out)
	var launched error
	if len(c.transitions) > 0 {
		report.composed = &composition{options: c.opts.parts(), start: c.flags.start, launch: c.flags.agent}
		report.writeComposing(out)
		ready, err := composeOptions(cmd, c.deps, c.flags, c.base.dir, c.opts, c.transitions, report)
		if err != nil {
			return err
		}
		report.writeComposed(out)
		if ready != nil && c.flags.agent {
			launched = launchHandoff(cmd.Context(), out, c.base.dir, ready.env, ready.repo, ready.brief, report.composed.handoff)
			report.composed.verified = launched == nil
		}
	}
	report.port, report.emulator, report.firestore = templatePorts(c.base.dir)
	if report.web, err = webWorkspaces(c.base.dir); err != nil {
		return err
	}
	report.writeSteps(out)

	return launched
}

// scaffold is the base rendering impulse new makes: where, under which module path and
// names, and the framework pin its go.mod takes.
type scaffold struct {
	dir, modulePath, name, authName, devRoot string
	// pins is what go.mod and the web roots pin the framework at (frameworkPins).
	pins frameworkPin
	// skipGit leaves the tree uncommitted; composing says options are composed after the
	// base, which needs the first commit.
	skipGit, composing bool
	// signIn is how a development run signs a person in where the application starts
	// with no password sign-in; nil for the base's development login.
	signIn *developmentSignIn
}

// renderBase renders the base skeleton with its first auth, resolves its framework pin,
// regenerates it where the auth has another name than the skeleton's (regenerateRenamed),
// installs the browser packages and formats the browser files (installWeb), makes the
// first commit unless told not to, and returns the report of what it made, which it does
// not write: the ports and the browser apps are read once the options are composed. With
// options to compose, the commit is required, since the transitions build on it. The
// install needs bun, so a rendering that installs asks for it before it writes anything.
func renderBase(cmd *cobra.Command, run check.Execer, s *scaffold) (*renderReport, error) {
	if s.devRoot == "" {
		if out, err := run.Run(cmd.Context(), "", nil, bunCommand, "--version"); err != nil {
			return nil, errors.Newf("bun could not run (bun --version: %s): impulse new installs the browser packages in each web root, so the first commit holds bun.lock, which the workflows install from, and the browser files as prettier formats them; install bun (https://bun.sh) or put it on PATH, and run impulse new again; nothing was written", strings.TrimSpace(lastLine(out)+" "+errors.Cause(err).Error()))
		}
	}
	got, err := skeleton.Render(&skeleton.Options{Candidate: skeleton.Base, Dir: s.dir, ModulePath: s.modulePath, Name: s.name, DevRoot: s.devRoot, Auth: s.authName, Version: s.pins.version, WebVersion: s.pins.web})
	if err != nil {
		return nil, err
	}
	if err := settlePin(cmd.Context(), run, s.dir, s.pins); err != nil {
		return nil, err
	}
	if err := regenerateRenamed(cmd.Context(), run, s); err != nil {
		return nil, err
	}
	// The owned files are written from the code before the first commit, so the
	// application owns them from its first commit; the base's committed workflow equals
	// the rendering, and a composed option that changes the workspaces rewrites it.
	if err := writeOwned(s.dir); err != nil {
		return nil, err
	}
	installed, formatted, err := installWeb(cmd.Context(), run, s)
	if err != nil {
		return nil, err
	}
	gitNote, committed := "", false
	if !s.skipGit {
		gitNote, committed = initRepo(cmd.Context(), run, s.dir, s.modulePath, s.authName)
	}
	if s.composing && !committed {
		return nil, errors.Newf("the base was rendered but not committed (%s), so the options were not added; commit it and add them with impulse add", gitNote)
	}

	return &renderReport{
		headline: fmt.Sprintf("Created %s at %s with the %s auth (%d files).", s.modulePath, s.dir, s.authName, got.Files),
		gitNote:  gitNote, options: !s.composing, pin: s.pins.resolved(),
		candidate: skeleton.Base, dir: s.dir, modulePath: s.modulePath, name: s.name, devRoot: s.devRoot,
		rendered: got, installed: installed, formatted: formatted, signIn: s.signIn, styled: isTerminal(cmd.OutOrStdout()),
	}, nil
}

// installWeb installs the browser packages in each web root of the rendered application
// (bun install, which writes the root's bun.lock) and then formats the browser files with
// the prettier the install brings, the fix impulse check --only prettier --fix makes, so
// the first commit holds the lockfiles the workflows install from and the files as each
// root's prettier formats them. It returns the web roots it installed and whether the
// files were formatted: where no root holds its prettier after the install, the check
// reads the roots as not installed and formats nothing, and the report keeps the step
// that formats them. An install or a formatting that fails stops before the first
// commit, the tree rendered. An application built against a framework checkout is not
// installed: its browser packages are the checkout's, which weblib.sh links.
func installWeb(ctx context.Context, run check.Execer, s *scaffold) (installed []string, formatted bool, err error) {
	if s.devRoot != "" {
		return nil, false, nil
	}
	a, err := app.Discover(s.dir)
	if err != nil {
		return nil, false, err
	}
	installed = webRootDirs(a)
	if len(installed) == 0 {
		return nil, false, nil
	}
	for _, dir := range installed {
		if out, err := run.Run(ctx, a.Abs(dir), nil, bunCommand, "install"); err != nil {
			return nil, false, errors.Newf("bun install in %s could not install the browser packages (%v), and a new application is committed with the bun.lock the install writes. %s is rendered but not committed: fix the cause, remove it and run again:\n%s", dir, errors.Cause(err), s.dir, strings.TrimSpace(string(out)))
		}
	}
	checks, err := check.Select([]string{"prettier"})
	if err != nil {
		return nil, false, err
	}
	result := check.Run(ctx, &check.Env{App: a, Exec: run, Fix: true, Ledger: ledger.Current{}}, checks)[0]
	switch result.Status {
	case check.Fail:
		return nil, false, errors.Newf("prettier could not format the browser files (%s), and a new application is committed as its web roots' prettier formats it. %s is rendered but not committed: fix the cause, remove it and run again:\n%s", result.Summary, s.dir, strings.Join(result.Details, "\n"))
	case check.Pass:
		return installed, true, nil
	default:
		return installed, false, nil
	}
}

// webRootDirs lists the application's web roots, relative to its root, in order.
func webRootDirs(a *app.App) []string {
	dirs := make([]string, 0, len(a.WebApps))
	for _, w := range a.WebApps {
		dirs = append(dirs, w.Dir)
	}
	sort.Strings(dirs)

	return dirs
}

// goModFile is the module file at an application's root.
const goModFile = "go.mod"

// frameworkPin is what a rendering writes for the framework: the version go.mod requires
// the module at, the version the web roots pin the browser packages at, and whether the
// pin is then resolved through the module proxy (go get -tool), which a rendering under
// --dev-root is not: its go.mod replaces the module with the checkout, and the version is
// a placeholder the proxy never serves.
type frameworkPin struct {
	version, web string
	resolve      bool
}

// resolved is the version the report names as pinned: the version when the pin was
// resolved through the proxy, "" for a rendering that builds against a checkout.
func (p frameworkPin) resolved() string {
	if !p.resolve {
		return ""
	}

	return p.version
}

// frameworkPins is what a new application pins the framework at: the version of the impulse
// that scaffolds it, so the templates the application starts from and the go tool impulse
// check its CI runs are the same code. A release pins its own version, for the module and
// the browser packages alike, since they release together; an impulse installed from a
// commit (go install <package>@<commit>) pins the module at that commit's pseudo-version
// and the browser packages at the release the ledger's last step names (ledger.Latest),
// since a commit publishes none: the web-pins check holds an application whose go.mod
// names a commit to that step's versions, and the last step may stand behind the latest
// release. A build that cannot name its commit, one built from a checkout (go build, go
// run, whatever version control stamped on it) or reporting (devel), is refused before
// anything is written: no module proxy serves it, so no pin could fetch it. With a dev
// root the module is pinned at the zero pseudo-version and replaced by the checkout, so
// nothing is resolved; the browser packages take the last step's release there too.
func frameworkPins(b check.Build, devRoot string) (frameworkPin, error) {
	latest := ledger.Latest()
	if devRoot != "" {
		return frameworkPin{version: module.ZeroPseudoVersion(""), web: framework.WebVersion(latest)}, nil
	}
	if !b.FromModule || !semver.IsValid(b.Version) {
		return frameworkPin{}, errors.Newf("an application pins the framework at the impulse that renders it, and this impulse is a build from a checkout (%s), which names no version the module proxy serves: install impulse from a release or a pushed commit (go install %s@<version|commit>) and run it again, or name the framework checkout to build against with --dev-root; nothing was written", b.Version, check.ImpulseModule)
	}
	web := framework.WebVersion(b.Version)
	if !ledger.IsRelease(b.Version) {
		web = framework.WebVersion(latest)
	}

	return frameworkPin{version: b.Version, web: web, resolve: true}, nil
}

// settlePin finishes go.mod after a rendering: a resolved pin goes through go get -tool,
// which fetches the framework at the version, verifies it against Go's checksum database,
// raises any requirement of the application the framework needs higher, and records the
// checksums in go.sum; then go mod tidy settles the requirements the template carried for
// another version. A rendering against a checkout tidies alone: the replace directive
// resolves the module, and tidy reads its requirements from the checkout. GOWORK=off
// keeps a workspace above the directory out of either.
func settlePin(ctx context.Context, run check.Execer, dir string, p frameworkPin) error {
	if p.resolve {
		at := check.ImpulseModule + "@" + p.version
		if out, err := run.Run(ctx, dir, []string{"GOWORK=off"}, "go", "get", "-tool", at); err != nil {
			return errors.Newf("go get -tool %s could not resolve the framework pin through the module proxy (%v): %s. %s is rendered but not committed: once the proxy answers, remove it and run again", at, errors.Cause(err), strings.TrimSpace(string(out)), dir)
		}
	}
	if out, err := run.Run(ctx, dir, []string{"GOWORK=off"}, "go", "mod", "tidy"); err != nil {
		return errors.Newf("go mod tidy could not settle the requirements of the rendered application (%v): %s. %s is rendered but not committed", errors.Cause(err), strings.TrimSpace(string(out)), dir)
	}

	return nil
}

// regenerateRenamed runs the application's generators once over a base rendered with an
// auth of another name than the skeleton's placeholder. The base's generated files are
// the generator's own output for the placeholder, and the rendering renames the auth in
// them as text; the generator orders what it writes by name and wraps a long list at a
// width, so under another name it writes some of those files in another order and with
// other line breaks. Run once here, before the first commit, it leaves what it writes
// every time after, so the new application does not change when it is regenerated. The
// placeholder's rendering is the generator's output already, and nothing runs.
func regenerateRenamed(ctx context.Context, run check.Execer, s *scaffold) error {
	if s.authName == skeleton.PlaceholderAuth {
		return nil
	}
	if out, _, err := check.Generate(ctx, run, s.dir); err != nil {
		return errors.Newf("go generate ./... could not write the generated files under the %s auth's name (%v), and a new application is committed as its generators write it. The generators read the schema through the Spanner emulator, so a container runtime has to be running. %s is rendered but not committed: fix the cause, remove it and run again:\n%s", s.authName, errors.Cause(err), s.dir, strings.TrimSpace(string(out)))
	}

	return nil
}

// writeOwned writes the files impulse owns from the code of the application at dir.
func writeOwned(dir string) error {
	a, err := app.Discover(dir)
	if err != nil {
		return err
	}
	if _, err := ci.Write(a); err != nil {
		return err
	}

	return nil
}

// composeOptions runs the composed options' transitions on the fresh tree: the same ones
// add would run one at a time, in order, ending in one check and one brief. Where the
// tool installed the base, the browser packages are installed again in every web root of
// the tree as composed before the check, whose fixes then format what the options wrote
// (a root an option added has no packages until then). The options are then committed as
// the second commit, whatever the check found, with what each changed and left as the
// message (commitComposed); a git that refuses leaves them staged, which is no error. It
// prints nothing: what happened goes into the report's composition (report.composed), for
// writeComposed. It returns what launching the agent on the brief needs, nil where no
// brief was written because the check is clean and the changes listed nothing.
func composeOptions(cmd *cobra.Command, d newDeps, f *transitionFlags, dir string, opts *composedOptions, transitions []transition, report *renderReport) (*handoffReady, error) {
	ctx := cmd.Context()
	f.appDir = dir
	a, err := app.Discover(dir)
	if err != nil {
		return nil, err
	}
	repo := handoff.For(a, d.run)
	if err := repo.Check(ctx); err != nil {
		return nil, err
	}
	runner := &transitionRunner{exec: d.run, checks: d.checks}
	// told keeps what the options changed and left, the account of the second commit.
	var told bytes.Buffer
	run, err := runner.apply(ctx, f, transitions, &told)
	if err != nil {
		return nil, err
	}
	composed := report.composed
	if len(report.installed) > 0 {
		if composed.installs, err = reinstallWeb(ctx, d.run, dir); err != nil {
			return nil, err
		}
	}
	if err := runner.settle(ctx, f, repo, run, &told, cmd.ErrOrStderr()); err != nil {
		return nil, err
	}
	composed.results, composed.changes = run.results, run.changes
	message := "impulse new: " + opts.describe() + "\n\n" + strings.TrimRight(told.String(), "\n") + "\n"
	if composed.refused, err = commitComposed(ctx, d.run, dir, message); err != nil {
		return nil, err
	}
	if composed.refused == "" {
		composed.committed = true
		for _, change := range run.changes {
			change.Committed = true
		}
	}
	if !check.Failed(run.results) && run.left == 0 {
		return nil, nil
	}
	brief, ag, err := run.brief(f, opts.reference(), cmd.ErrOrStderr())
	if err != nil {
		return nil, err
	}
	if err := writeBrief(run.a, brief); err != nil {
		return nil, err
	}
	composed.handoff = &handoffReport{results: brief.Results, left: brief.Left, agent: ag, reference: brief.Reference, styled: report.styled}

	return &handoffReady{env: run.env, repo: repo, brief: brief}, nil
}

// commitComposed commits what the composed options staged as the application's second
// commit, under the message given, which is written to a file outside the application
// (an argument holds 128 kB at most, and the account of several options runs to tens of
// kilobytes) and removed after. It returns the sentence that says git refused, a hook or
// an identity lost since the first commit, which leaves the options staged and is no
// error; "" where the commit was made.
func commitComposed(ctx context.Context, run check.Execer, dir, message string) (refused string, err error) {
	file, err := os.CreateTemp("", "impulse-new-message-")
	if err != nil {
		return "", errors.Wrap(err, "os.CreateTemp()")
	}
	if _, err := file.WriteString(message); err != nil {
		_ = file.Close()

		return "", errors.Wrap(err, "os.File.WriteString()")
	}
	if err := file.Close(); err != nil {
		return "", errors.Wrap(err, "os.File.Close()")
	}
	if out, err := run.Run(ctx, dir, nil, gitCommand, "commit", "-q", "-F", file.Name()); err != nil {
		refused = fmt.Sprintf("git commit failed (%v): %s. The composed options are staged on top of the first commit: commit them yourself.", errors.Cause(err), strings.TrimSpace(string(out)))
	}
	if err := os.Remove(file.Name()); err != nil {
		return "", errors.Wrap(err, "os.Remove()")
	}

	return refused, nil
}

// handoffReady is a brief written for the agent, with what launching the agent on it
// needs: the environment its work is checked in and the repository it is compared with.
type handoffReady struct {
	env   *check.Env
	repo  handoff.Repo
	brief *handoff.Brief
}

// reinstallWeb installs the browser packages again in every web root of the application
// the options left at dir, so the check's fixes format what the options wrote, in a root
// the base had and in one an option added. An install that fails stops nothing: its
// sentence is returned for the report, and the check says that root was not formatted.
func reinstallWeb(ctx context.Context, run check.Execer, dir string) ([]string, error) {
	a, err := app.Discover(dir)
	if err != nil {
		return nil, err
	}
	var failed []string
	for _, root := range webRootDirs(a) {
		if out, err := run.Run(ctx, a.Abs(root), nil, bunCommand, "install"); err != nil {
			failed = append(failed, fmt.Sprintf("bun install in %s failed (%v): %s. Its browser files were not formatted: run bun install there, then impulse check --only prettier --fix.", root, errors.Cause(err), lastLine(out)))
		}
	}

	return failed, nil
}

// composedOptions are the options impulse new composes into the creation.
type composedOptions struct {
	// authName names the first auth, the base's password auth.
	authName    string
	tenancy     bool
	tenantTable string
	// tenants are the tenants' choices: whether a person belongs to one tenant
	// (--one-tenant-per-person, or a tenant-owned shape) and whether a tenant can have a
	// directory of its own (--tenant-directories, or a shape); shapeKey is the sign-in
	// shape the creation starts from (--shape), which composes tenancy and settles both.
	tenants  tenantChoices
	shapeKey string
	// method and organization are the one directory of Directory roles and its one
	// organization (--method, --organization), each asked for when not given. directory
	// is the step that writes the first auth with no password method, for a shape that
	// has no password sign-in (settleStart); nil for any other start.
	method       string
	organization string
	directory    *transition_.DirectoryStart
	outlets      []string
	apiOutlets   []string
	sites        []string
	files        bool
}

// The flags that name the one directory of Directory roles and its one organization.
const (
	methodFlag       = "method"
	organizationFlag = "organization"
)

// tenancyFlag is impulse new's flag for the tenancy option.
const tenancyFlag = "tenancy"

// directoryRolesKey is the name --shape takes for Directory roles, the one shape of an
// application without tenants impulse new starts from.
func directoryRolesKey() string {
	return shape.OfNew()[0].Key
}

// settleShape reads --shape and the flags it fills in, before anything is asked or
// written: a shape composes tenancy and settles whether a person belongs to one tenant
// and whether a tenant can have a directory, and a flag that says the opposite of it
// (--tenancy=false, --one-tenant-per-person, --tenant-directories) is refused, naming
// both. Without a shape, either of the tenants' choices needs --tenancy.
func (o *composedOptions) settleShape(cmd *cobra.Command) (*shape.Shape, error) {
	if o.shapeKey != "" {
		// The key is read against everything impulse new offers first, so a refusal names
		// all of it, and Directory roles, which has no tenants, is settled on its own.
		named, err := shape.Find(o.shapeKey, shape.OfNew(), cmd.CommandPath())
		if err != nil {
			return nil, err
		}
		if !named.HasTenants() {
			return o.settleDirectoryRoles(cmd, &named)
		}
	}
	if err := o.directoryFlagsAlone(cmd); err != nil {
		return nil, err
	}
	start, chosen, err := tenantShape(cmd, o.shapeKey, o.tenants.oneTenant)
	if err != nil {
		return nil, err
	}
	o.tenants = chosen
	switch {
	case start == nil && o.tenants.oneTenant && !o.tenancy:
		return nil, errors.Newf("--%s goes with --tenancy: it says a person belongs to one tenant, and the application is given none", shape.OneTenantFlag)
	case start == nil && cmd.Flags().Changed(shape.DirectoriesFlag) && !o.tenancy:
		return nil, errors.Newf("--%s goes with --tenancy: it says whether a tenant can have a directory of its own, and the application is given no tenants", shape.DirectoriesFlag)
	case start == nil:
		return nil, nil
	case cmd.Flags().Changed(tenancyFlag) && !o.tenancy:
		return nil, errTenancyOff(start)
	}
	o.tenancy = true

	return start, nil
}

// settleDirectoryRoles settles a start from Directory roles, before anything is asked or
// written: it is an application without tenants, so --tenancy and the tenants' choices
// beside it are refused, naming both.
func (o *composedOptions) settleDirectoryRoles(cmd *cobra.Command, start *shape.Shape) (*shape.Shape, error) {
	for _, flag := range []string{tenancyFlag, shape.OneTenantFlag, shape.DirectoriesFlag, tenantTableFlag} {
		if !cmd.Flags().Changed(flag) {
			continue
		}
		if flag == tenancyFlag && !o.tenancy {
			continue
		}

		return nil, errors.Newf("%s and --%s contradict each other: %s is an application without tenants, in which one organization's directory gives every role, and --%s is a choice of an application with tenants, which gives its roles itself, tenant by tenant. Leave --%s out, or start from a shape with tenants (%s)",
			start.Flag(), flag, start.Name, flag, flag, shape.Keys(shape.OfTenants()))
	}

	return start, nil
}

// directoryFlagsAlone refuses --method and --organization beside any start but Directory
// roles: they name that shape's one directory, and no other start takes a provider.
func (o *composedOptions) directoryFlagsAlone(cmd *cobra.Command) error {
	for _, flag := range []string{methodFlag, organizationFlag} {
		if !cmd.Flags().Changed(flag) {
			continue
		}
		start, err := shape.Find(directoryRolesKey(), shape.OfNew(), cmd.CommandPath())
		if err != nil {
			return err
		}
		if o.shapeKey == "" {
			return errors.Newf("--%s goes with %s: it names the one directory that gives every role in that shape. Without it the first auth signs in with a password, and a directory method joins it afterwards with impulse add method", flag, start.Flag())
		}
		given, err := shape.Find(o.shapeKey, shape.OfNew(), cmd.CommandPath())
		if err != nil {
			return err
		}
		if given.NoPassword() {
			return errors.Newf("%s takes no --%s: the shape starts with a Google method open to any Google Workspace and a Microsoft method open to any Microsoft Entra tenant, and no flag takes one provider or another width. Leave --%s out; another width is your change to what the command writes", given.Flag(), flag, flag)
		}

		return errors.Newf("%s takes no --%s: the flag names the one directory of %s, and in %s the first auth signs in with a password. Leave --%s out, and add a directory method afterwards with impulse add method", given.Flag(), flag, start.Flag(), given.Name, flag)
	}

	return nil
}

// settleStart settles the first auth of a start that has no password sign-in, once the
// auth is named and before anything is rendered: the methods written in the password's
// place, which Directory roles is told (--method, --organization) or asks for, and
// Tenant-owned users, by directory, has fixed. Any other start keeps the base's password
// auth, and nothing is settled.
func (o *composedOptions) settleStart(cmd *cobra.Command, start *shape.Shape) error {
	if start == nil || !start.NoPassword() {
		return nil
	}
	step := &transition_.DirectoryStart{Auth: o.authName, ShapeKey: start.Key, ShapeName: start.String()}
	if start.HasTenants() {
		step.Methods = append(shape.ByDirectoryMethods(), authpkg.Method{Kind: app.MethodPersona, Authority: app.AuthorityApplication})
	} else {
		method, err := o.directoryMethod(cmd, start)
		if err != nil {
			return err
		}
		if o.organization == "" {
			o.organization, err = askOrganization(cmd, method)
			if err != nil {
				return err
			}
		}
		step.Methods, step.Organization = []authpkg.Method{*method}, o.organization
	}
	if err := step.ValidateChoices(); err != nil {
		return err
	}
	o.directory = step

	return nil
}

// directoryMethod is the one method of a start from Directory roles: the directory
// --method names, or the one a person at the terminal answers with, with the choices the
// shape fixes filled in (the directory gives the roles, and the method admits one
// organization). impulse new starts the shape from a Google Workspace, a Microsoft Entra
// tenant or another identity provider (oidc:<registration>); a method that has no
// directory is refused.
func (o *composedOptions) directoryMethod(cmd *cobra.Command, start *shape.Shape) (*authpkg.Method, error) {
	if o.method == "" {
		answer, err := askDirectory(cmd)
		if err != nil {
			return nil, err
		}
		o.method = answer
	}
	kind, _, _ := strings.Cut(o.method, ":")
	if kind != app.MethodGoogle && kind != app.MethodAzure && kind != app.MethodOIDC {
		return nil, errors.Newf("--%s %s: impulse new starts %s from a Google Workspace (google), a Microsoft Entra tenant (azure) or another identity provider (oidc:<registration>), and the google and azure methods take :<registration> too, to name the registration", methodFlag, o.method, start.Name)
	}
	specs, err := parseMethods([]string{o.method})
	if err != nil {
		return nil, err
	}
	method := &specs[0]
	if err := start.Method(method); err != nil {
		return nil, err
	}

	return method, nil
}

// startingPoint is what impulse new says of the shape it started from.
func (o *composedOptions) startingPoint(start *shape.Shape) *startingPoint {
	switch {
	case o.directory == nil:
		// The first auth signs in with a password alone.
		return &startingPoint{shape: *start, says: start.TenantsSay([]string{o.authName}, nil)}
	case start.HasTenants():
		var through []string
		for _, m := range shape.ByDirectoryMethods() {
			through = append(through, fmt.Sprintf("the %s auth's %s method", o.authName, m.Name))
		}

		return &startingPoint{shape: *start, says: append(start.TenantsSay([]string{o.authName}, through), start.StartsWithoutPassword(o.authName, transition_.DevelopmentPersona))}
	default:
		return &startingPoint{shape: *start, says: []string{start.Says(&o.directory.Methods[0], shape.OpensWithRole), start.StartsWithoutPassword(o.authName, "")}}
	}
}

// developmentSignIn is how a development run of the new application signs a person in
// where its first auth is written with no password method: through the persona method,
// as the persona the cast holds, where the application gives the roles, and through the
// one directory method, as the person the environment template names, where the
// directory gives them. It is nil for a start that keeps the base's password auth, whose
// development login the bootstrap seeds.
func (o *composedOptions) developmentSignIn(start *shape.Shape) *developmentSignIn {
	switch {
	case o.directory == nil:
		return nil
	case start.HasTenants():
		return &developmentSignIn{method: authpkg.PersonaRegistration, as: "the persona " + transition_.DevelopmentPersona}
	default:
		return &developmentSignIn{method: o.directory.Methods[0].Name, as: "the person APP_USERNAME names in the environment template, with the roles APP_ROLES names there"}
	}
}

// transitions returns the transitions the options ask for, in the order add would run
// them: the first auth's methods first, where the start has no password sign-in, since
// every other option builds on the auth; then tenancy, since an outlet's members may be
// tenant-scoped, then the outlets, then the file store, which is wired into the flat
// tree, then the sites, since promotion moves what the others laid in.
func (o *composedOptions) transitions() ([]transition, error) {
	var ts []transition
	if o.directory != nil {
		ts = append(ts, o.directory)
	}
	if o.tenancy {
		tenants := transition_.Tenancy{Table: o.tenantTable, OneTenantPerPerson: o.tenants.oneTenant, NoDirectories: o.tenants.noDirectories}
		if o.directory != nil {
			// The start writes the application's tests, and writes them for the tenants
			// the application is given after it.
			o.directory.Tenants = &tenants
		}
		ts = append(ts, tenants)
	}
	for _, kind := range []struct {
		specs    []string
		sessions bool
		flag     string
	}{{o.outlets, true, "--outlet"}, {o.apiOutlets, false, "--api-outlet"}} {
		for _, spec := range kind.specs {
			name, prefix, ok := strings.Cut(spec, "=")
			if !ok || name == "" || prefix == "" {
				return nil, errors.Newf("%s %q: name the outlet and its prefix as <name>=<prefix>, such as portal=portal/api", kind.flag, spec)
			}
			ts = append(ts, transition_.Outlet{Name: name, Prefix: prefix, Sessions: kind.sessions})
		}
	}
	if o.files {
		ts = append(ts, transition_.Files{})
	}
	if len(o.sites) == 1 {
		return nil, errors.Newf("--site %s: name at least two sites, the first being what the base site becomes under apps/ (an application with one site stays flat)", o.sites[0])
	}
	for i, site := range o.sites {
		if i == 0 {
			continue
		}
		s := transition_.Site{Name: site}
		if i == 1 {
			s.Existing = o.sites[0]
		}
		ts = append(ts, s)
	}

	return ts, nil
}

// describe names the composed options in one line.
func (o *composedOptions) describe() string {
	return strings.Join(o.parts(), ", ")
}

// parts names each composed option, in the order they are composed.
func (o *composedOptions) parts() []string {
	var parts []string
	if o.directory != nil {
		kinds := make([]string, 0, len(o.directory.Methods))
		for i := range o.directory.Methods {
			kinds = append(kinds, o.directory.Methods[i].Kind)
		}
		parts = append(parts, fmt.Sprintf("the %s auth's sign-in in the password's place (%s)", o.authName, strings.Join(kinds, ", ")))
	}
	if o.tenancy {
		tenancy := "tenancy (" + o.tenantTable
		if o.tenants.oneTenant {
			tenancy += ", one tenant per person"
		}
		if o.tenants.noDirectories {
			tenancy += ", no tenant directories"
		}
		parts = append(parts, tenancy+")")
	}
	for _, spec := range o.outlets {
		parts = append(parts, "the session outlet "+spec)
	}
	for _, spec := range o.apiOutlets {
		parts = append(parts, "the machine outlet "+spec)
	}
	if o.files {
		parts = append(parts, "the file store")
	}
	if len(o.sites) > 1 {
		parts = append(parts, "the sites "+strings.Join(o.sites, ", ")+" (the base site becomes "+o.sites[0]+")")
	}

	return parts
}

// reference picks the finished application the brief points the agent at: the one with
// the most of the composed options wired.
func (o *composedOptions) reference() string {
	switch {
	case len(o.sites) > 1:
		return transition_.SitesReference
	case len(o.outlets)+len(o.apiOutlets) > 0, o.directory != nil && !o.tenancy:
		// The outlets candidate also holds the reference directory auth, which a start
		// from Directory roles is read against.
		return transition_.ReferenceCandidate
	default:
		return transition_.TenancyReferenceCandidate
	}
}

// authQuestion is what a person at the terminal is asked when --auth is not given.
const authQuestion = `Name the application's first auth: the population that signs in, plural, lowercase, one
word (staff, members, partners, devices). It names the package pkg/auth/<name>, the
tables, the cookie, and the role file. There is no default.
Auth name: `

// askAuthName asks for the first auth's name when the flag did not give it and a person is
// at the terminal. Without a terminal the flag is required.
func askAuthName(cmd *cobra.Command) (string, error) {
	if !answers(cmd) {
		return "", errors.New("--auth is required: name the application's first auth, " + names.Guidance + ". There is no default")
	}

	return ask(cmd, authQuestion)
}

// directoryQuestion and the three organization questions are what a person at the
// terminal is asked when a start from Directory roles was not told its directory.
const (
	directoryQuestion = `Directory roles: one organization's directory gives every role. Which directory is it:
google (a Google Workspace), azure (a Microsoft Entra tenant), or oidc:<registration>
(another identity provider, under the application's word for it, such as oidc:okta)?
Directory: `
	workspaceQuestion = `Name the Google Workspace whose directory gives the roles, by its domain (fleet.example).
It is written as the development value; a deployment names its own per environment.
Workspace domain: `
	tenantQuestion = `Name the Microsoft Entra tenant whose directory gives the roles, by its tenant id (a GUID,
as the Entra admin center shows it). It is written as the development value; a deployment
names its own per environment.
Tenant id: `
	issuerQuestion = `Name the identity provider whose directory gives the roles, by its issuer: an https URL
(https://id.fleet.example), where the provider's configuration is read. It is written as
the development value; a deployment names its own per environment.
Issuer: `
)

// askDirectory asks which directory gives the roles when --method did not say and a
// person is at the terminal. Without a terminal the flag is required, and an empty answer
// is refused as the missing flag is.
func askDirectory(cmd *cobra.Command) (string, error) {
	required := errors.Newf("--%s is required with --shape %s: name the one directory that gives the roles, google (a Google Workspace), azure (a Microsoft Entra tenant) or oidc:<registration> (another identity provider), and its one organization with --%s", methodFlag, directoryRolesKey(), organizationFlag)
	if !answers(cmd) {
		return "", required
	}
	answer, err := ask(cmd, directoryQuestion)
	if err != nil {
		return "", err
	}
	if answer == "" {
		return "", required
	}

	return answer, nil
}

// askOrganization asks for the directory's one organization when --organization did not
// give it and a person is at the terminal. Without a terminal the flag is required, and an
// empty answer is refused as the missing flag is.
func askOrganization(cmd *cobra.Command, m *authpkg.Method) (string, error) {
	question, what := workspaceQuestion, "the Google Workspace whose directory gives the roles, by its domain (fleet.example)"
	switch m.Kind {
	case app.MethodAzure:
		question, what = tenantQuestion, "the Microsoft Entra tenant whose directory gives the roles, by its tenant id"
	case app.MethodOIDC:
		question, what = issuerQuestion, "the identity provider whose directory gives the roles, by its issuer, an https URL (https://id.fleet.example)"
	}
	required := errors.Newf("--%s is required with --shape %s: name %s", organizationFlag, directoryRolesKey(), what)
	if !answers(cmd) {
		return "", required
	}
	answer, err := ask(cmd, question)
	if err != nil {
		return "", err
	}
	if answer == "" {
		return "", required
	}

	return answer, nil
}

// ask puts a question to the person at the terminal and returns the line they answer.
func ask(cmd *cobra.Command, question string) (string, error) {
	fmt.Fprint(cmd.ErrOrStderr(), question)
	line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	if err != nil && line == "" {
		return "", errors.Wrap(err, "reading the answer")
	}

	return strings.TrimSpace(line), nil
}

// answers reports whether somebody is there to answer the command's questions: the
// command was given an input of its own (a program that drives it, or a test), or its
// standard input is a terminal, where a person is.
func answers(cmd *cobra.Command) bool {
	if cmd.InOrStdin() != os.Stdin {
		return true
	}

	return term.IsTerminal(int(os.Stdin.Fd()))
}

// initRepo makes the rendered tree a git repository with its first commit, so impulse add
// starts from a clean tree, running git through run. It returns a note for the report and
// whether the commit was made: a missing git or an unset identity is the person's to sort
// out, not a reason to undo the render.
func initRepo(ctx context.Context, run check.Execer, dir, modulePath, authName string) (note string, committed bool) {
	steps := [][]string{
		{"init", "-q"},
		{"add", "-A"},
		{"commit", "-q", "-m", fmt.Sprintf("impulse new: %s with the %s auth", modulePath, authName)},
	}
	for _, step := range steps {
		if out, err := run.Run(ctx, dir, nil, gitCommand, step...); err != nil {
			return fmt.Sprintf("git %s failed (%v): %s. Commit the tree yourself before impulse add.", step[0], errors.Cause(err), strings.TrimSpace(string(out))), false
		}
	}

	return "Committed the tree as the application's first commit.", true
}
