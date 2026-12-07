package cli

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/go-playground/errors/v5"
	"github.com/google/go-cmp/cmp"
	"github.com/spf13/cobra"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/authpkg"
	"github.com/impulseframework/impulse/cmd/impulse/internal/check"
	transition_ "github.com/impulseframework/impulse/cmd/impulse/internal/transition"
)

// generalStep is a transition whose account of itself is the same for every
// application.
type generalStep struct{}

// Validate refuses nothing.
func (generalStep) Validate(*app.App) error {
	return nil
}

// Apply changes nothing.
func (generalStep) Apply(context.Context, *app.App, check.Execer) (*transition_.Change, error) {
	return &transition_.Change{}, nil
}

// Meaning is the general account.
func (generalStep) Meaning() string {
	return "the general account"
}

// readingStep is a transition that also writes its account for the application it was
// applied to.
type readingStep struct {
	generalStep
}

// MeaningIn is the account written for the application, which names its root.
func (readingStep) MeaningIn(a *app.App) string {
	return "the account of " + a.Root
}

// Test_meaningOf holds the brief to the account a transition writes for the application
// it was applied to, where the transition writes one: what is left of a change can
// depend on how the application's people sign in.
func Test_meaningOf(t *testing.T) {
	t.Parallel()

	a := &app.App{Root: "/srv/depot"}
	if got, want := meaningOf(generalStep{}, a), "the general account"; got != want {
		t.Errorf("meaningOf() = %q, want %q", got, want)
	}
	if got, want := meaningOf(readingStep{}, a), "the account of /srv/depot"; got != want {
		t.Errorf("meaningOf() = %q, want %q: the transition writes an account for the application", got, want)
	}
	// Tenancy is such a transition.
	if _, ok := transition(transition_.Tenancy{}).(interface{ MeaningIn(a *app.App) string }); !ok {
		t.Error("the tenancy step writes no account for the application it was applied to")
	}
}

// Test_writeTransitionReport holds what add and remove say of a run: the checks that
// failed or warned, the starting point where --shape named one, what a change wrote
// without reading the code under "To read:", and then the sentence that says the command
// is done where nothing failed and nothing is left, and never the account of the change
// or a check that passed or was skipped.
func Test_writeTransitionReport(t *testing.T) {
	t.Parallel()

	var (
		passed  = check.Result{Name: "options", Status: check.Pass, Summary: "flat layout"}
		skipped = check.Result{Name: "regen", Status: check.Skip, Summary: "--skip-generate"}
		warned  = check.Result{Name: "brand", Status: check.Warn, Summary: "the default palette", Details: []string{"web/console: logo.png"}}
		failed  = check.Result{Name: "feature-flags", Status: check.Fail, Summary: "1 feature flag problem(s)", Details: []string{"pkg/resources/features.go:13: Reports"}}
		start   = &startingPoint{shape: *methodsShape(t, "open-sign-up"), says: []string{"The google method admits any Google account."}}
		blind   = []*transition_.Change{{Did: []string{"copied the console browser project to web/portal"}, ToRead: []string{"web/portal is a copy of the console browser project: its titles still say console", "2 line(s) that named /api were rewritten as text to name /console/api; read them (git diff --staged): Procfile; README.md"}}}
	)
	const (
		warnLines  = "WARN  brand  the default palette\n      web/console: logo.png\n"
		startLines = "Starting point: 4 Open sign-up.\n  - The google method admits any Google account.\n"
		wired      = "The check is clean: the option is wired.\nCommitted what the command changed: impulse add files. Review the commit and open the pull request.\n"
		toRead     = "To read:\n  - web/portal is a copy of the console browser project: its titles still say console\n  - 2 line(s) that named /api were rewritten as text to name /console/api; read them (git diff --staged): Procfile; README.md\n"
	)
	tests := []struct {
		name     string
		flags    transitionFlags
		run      transitionRun
		steps    int
		wantOut  string
		wantDone bool
	}{
		{
			name:     "a pass, a skip and a warn, nothing left",
			run:      transitionRun{committed: "impulse add files", results: []check.Result{passed, skipped, warned}},
			steps:    1,
			wantOut:  warnLines + "\n" + wired,
			wantDone: true,
		},
		{
			name:     "a starting point stands between the warn and the sentence",
			flags:    transitionFlags{start: start},
			run:      transitionRun{committed: "impulse add files", results: []check.Result{passed, skipped, warned}},
			steps:    1,
			wantOut:  warnLines + "\n" + startLines + "\n" + wired,
			wantDone: true,
		},
		{
			name:     "removing",
			flags:    transitionFlags{removing: true},
			run:      transitionRun{committed: "impulse add files", results: []check.Result{passed, warned}},
			steps:    1,
			wantOut:  warnLines + "\nThe check is clean: the option is removed.\nCommitted what the command changed: impulse add files. Review the commit and open the pull request.\n",
			wantDone: true,
		},
		{
			name:     "two steps",
			run:      transitionRun{committed: "impulse add files", results: []check.Result{passed, warned}},
			steps:    2,
			wantOut:  warnLines + "\nThe check is clean: the 2 options are wired.\nCommitted what the command changed: impulse add files. Review the commit and open the pull request.\n",
			wantDone: true,
		},
		{
			name:    "a failed check: its lines and the starting point, no sentence",
			flags:   transitionFlags{start: start},
			run:     transitionRun{results: []check.Result{passed, failed, skipped}},
			steps:   1,
			wantOut: "FAIL  feature-flags  1 feature flag problem(s)\n      pkg/resources/features.go:13: Reports\n\n" + startLines,
		},
		{
			name:  "a clean check with an obligation left: no sentence",
			run:   transitionRun{results: []check.Result{passed}, left: 1},
			steps: 1,
		},
		{
			name:     "a change with two lines to read and a clean check: they stand between the checks' lines and the sentence",
			run:      transitionRun{committed: "impulse add files", results: []check.Result{passed, warned}, changes: blind},
			steps:    1,
			wantOut:  warnLines + "\n" + toRead + "\n" + wired,
			wantDone: true,
		},
		{
			name:     "lines to read with a starting point: the starting point first",
			flags:    transitionFlags{start: start},
			run:      transitionRun{committed: "impulse add files", results: []check.Result{passed, warned}, changes: blind},
			steps:    1,
			wantOut:  warnLines + "\n" + startLines + "\n" + toRead + "\n" + wired,
			wantDone: true,
		},
		{
			name:    "lines to read where a brief follows: they are written, and no sentence",
			run:     transitionRun{results: []check.Result{failed}, changes: blind},
			steps:   1,
			wantOut: "FAIL  feature-flags  1 feature flag problem(s)\n      pkg/resources/features.go:13: Reports\n\n" + toRead,
		},
		{
			name:     "a change with no line to read: no heading",
			run:      transitionRun{committed: "impulse add files", results: []check.Result{passed}, changes: []*transition_.Change{{Did: []string{"the file store is wired"}}}},
			steps:    1,
			wantOut:  "\n" + wired,
			wantDone: true,
		},
		{
			name:     "git refused the commit: the clean sentence, then the refusal",
			run:      transitionRun{refused: "git commit failed (exit status 1): a hook refused the commit. The change is staged: commit it yourself.", results: []check.Result{passed}},
			steps:    1,
			wantOut:  "\nThe check is clean: the option is wired.\ngit commit failed (exit status 1): a hook refused the commit. The change is staged: commit it yourself.\n",
			wantDone: true,
		},
		{
			name:     "nothing to report and nothing left: the sentence alone",
			run:      transitionRun{committed: "impulse add files", results: []check.Result{passed, skipped}},
			steps:    1,
			wantOut:  "\n" + wired,
			wantDone: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var out strings.Builder
			done := writeTransitionReport(&out, &tt.flags, &tt.run, tt.steps)
			if done != tt.wantDone {
				t.Errorf("writeTransitionReport() = %v, want %v", done, tt.wantDone)
			}
			if diff := cmp.Diff(tt.wantOut, out.String()); diff != "" {
				t.Errorf("writeTransitionReport() mismatch (-want +got):\n%s", diff)
			}
			for _, never := range []string{"Changed:", "PASS", "SKIP"} {
				if strings.Contains(out.String(), never) {
					t.Errorf("writeTransitionReport() writes %q:\n%s", never, out.String())
				}
			}
		})
	}
}

// Test_writeLeft holds what the terminal says a change left: the edits it could not make,
// then the edits it hands to the agent by design with their file and place (their text
// is the brief's alone), then the uses that are the author's.
func Test_writeLeft(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		change transition_.Change
		want   string
	}{
		{
			name:   "nothing left",
			change: transition_.Change{Did: []string{"a"}},
		},
		{
			name:   "an edit handed alone",
			change: transition_.Change{Handed: []transition_.Handed{{File: "Procfile", What: "After the console's line, add the portal's.", Text: "portal: run"}}},
			want:   "Handed to the agent:\n  - Procfile: After the console's line, add the portal's.\n",
		},
		{
			name: "skipped, handed and yours, in that order",
			change: transition_.Change{
				Skipped: []string{"README.md describes the application as it was rendered"},
				Handed: []transition_.Handed{
					{File: "web/console/src/app/app.menus.ts", What: "In the menu list, add the Tenants entry.", Text: "{ label: 'Tenants', route: 'tenants' },"},
					{File: "README.md", What: "In the opening paragraph, say the application is tenanted."},
				},
				Left:     []string{"web/console/src/app/app.ts:12: names the removed flag"},
				LeftNote: "the uses of the removed flag",
			},
			want: "Left to the agent:\n  - README.md describes the application as it was rendered\n" +
				"Handed to the agent:\n  - web/console/src/app/app.menus.ts: In the menu list, add the Tenants entry.\n  - README.md: In the opening paragraph, say the application is tenanted.\n" +
				"Yours (the uses of the removed flag):\n  - web/console/src/app/app.ts:12: names the removed flag\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var out strings.Builder
			writeLeft(&out, &tt.change)
			if diff := cmp.Diff(tt.want, out.String()); diff != "" {
				t.Errorf("writeLeft() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// commitExec is git as commitRun meets it: it reads a commit's message from its file, and
// refuses the commit, as a hook would, where refuse says so.
type commitExec struct {
	refuse  bool
	message string
	commits int
}

func (f *commitExec) Run(_ context.Context, _ string, _ []string, name string, args ...string) ([]byte, error) {
	if name != gitCommand || len(args) != 4 || !slices.Equal(args[:3], []string{"commit", "-q", "-F"}) {
		return nil, errors.Newf("the test does not answer %s %s", name, strings.Join(args, " "))
	}
	f.commits++
	data, err := os.ReadFile(args[3])
	if err != nil {
		return nil, errors.Wrap(err, "os.ReadFile()")
	}
	f.message = string(data)
	if f.refuse {
		return []byte("a hook refused the commit\n"), errors.New("exit status 1")
	}

	return nil, nil
}

// Test_commitRun holds the commit a run makes of its own change before its brief: the
// first change's command line as the subject, with the count of the steps after it, and
// what the steps told as the body, every change then saying it is committed; and a git that
// refuses the commit, which fails nothing, leaves the change staged and says so.
func Test_commitRun(t *testing.T) {
	t.Parallel()

	const told = "Changed:\n  - cmd/generate/main.go: added the portal site\nHanded to the agent:\n  - Procfile: After the console's processes, add the portal's.\n\n"
	tests := []struct {
		name          string
		commands      []string
		refuse        bool
		wantCommitted string
		wantRefused   string
	}{
		{
			name:          "one step",
			commands:      []string{"impulse add tenancy --tenant-table Customers"},
			wantCommitted: "impulse add tenancy --tenant-table Customers",
		},
		{
			name:          "three steps",
			commands:      []string{"impulse add site portal", "impulse add site kiosk", "impulse add site depot"},
			wantCommitted: "impulse add site portal (and 2 more step(s))",
		},
		{
			name:        "git refuses the commit",
			commands:    []string{"impulse add tenancy --tenant-table Customers"},
			refuse:      true,
			wantRefused: "git commit failed (exit status 1): a hook refused the commit. The change is staged: commit it yourself.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := &transitionRun{a: &app.App{Root: t.TempDir()}}
			for _, command := range tt.commands {
				run.changes = append(run.changes, &transition_.Change{Command: command})
			}
			git := &commitExec{refuse: tt.refuse}
			committed, refused, err := commitRun(t.Context(), git, run, told)
			if err != nil {
				t.Fatalf("commitRun() error = %v", err)
			}
			if committed != tt.wantCommitted || refused != tt.wantRefused {
				t.Errorf("commitRun() = %q, %q, want %q, %q", committed, refused, tt.wantCommitted, tt.wantRefused)
			}
			if git.commits != 1 {
				t.Fatalf("git committed %d time(s), want once", git.commits)
			}
			subject := tt.wantCommitted
			if tt.refuse {
				subject = tt.commands[0]
			}
			if want := subject + "\n\n" + strings.TrimRight(told, "\n") + "\n"; git.message != want {
				t.Errorf("the commit's message mismatch (-want +got):\n%s", cmp.Diff(want, git.message))
			}
			for _, change := range run.changes {
				if change.Committed == tt.refuse {
					t.Errorf("the change %q says it is committed: %v, want %v", change.Command, change.Committed, !tt.refuse)
				}
			}
		})
	}
}

// Test_parseMethods reads add auth's --method flags: the password method when none is
// given, a registration named after its kind when a Microsoft, Google or persona method
// gives none, and an identity provider under the name the application gives it, which has
// no default.
func Test_parseMethods(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		flags   []string
		want    []authpkg.Method
		wantErr string
	}{
		{name: "no flag is the password method", want: []authpkg.Method{{Kind: app.MethodPassword}}},
		{name: "a directory named after its kind", flags: []string{"google"}, want: []authpkg.Method{{Kind: app.MethodGoogle, Name: "google"}}},
		{
			name:  "the password method beside an identity provider under its name",
			flags: []string{"password", "oidc:okta"},
			want:  []authpkg.Method{{Kind: app.MethodPassword}, {Kind: app.MethodOIDC, Name: "okta"}},
		},
		{name: "an identity provider without a name", flags: []string{"oidc"}, wantErr: "an identity provider's registration needs a name, oidc:<registration>"},
		{name: "the password method under a name", flags: []string{"password:staff"}, wantErr: "the password method takes no registration name"},
		{name: "a method impulse does not compose", flags: []string{"ldap:directory"}, wantErr: "password, azure:<registration>, google:<registration>, oidc:<registration>, or persona"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := parseMethods(tt.flags)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("parseMethods() error = %v, want one containing %q", err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("parseMethods() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("parseMethods() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// Test_addMethod_identityProviderName refuses an identity provider added without a
// registration name before anything is asked or read: the name is the application's word
// for the provider, so the kind's own name does not stand in for it.
func Test_addMethod_identityProviderName(t *testing.T) {
	t.Parallel()

	cmd := newAddMethod()
	cmd.SetArgs([]string{"staff", "oidc", "--authority", "application"})
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	err := cmd.Execute()
	if want := "the oidc method needs a registration name"; err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("Execute() error = %v, want one containing %q", err, want)
	}
}

// Test_addMethod_label holds --label to the one kind that takes it, before anything is
// asked or read: the words are an organization's identity provider's, a flag given with
// no words is refused, and every other kind is told where its words are changed.
func Test_addMethod_label(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "words for a Google method", args: []string{"staff", "google", "--authority", "application", "--label", "Lakeside"}, want: `the google method is shown by what it is. To show it under other words, chain .Labeled("Lakeside") on its declaration in the generator program`},
		{name: "words for the password method", args: []string{"staff", "password", "--label", "Lakeside"}, want: "the password method is shown by what it is"},
		{name: "words for a method impulse does not compose", args: []string{"staff", "ldap", "--label", "Lakeside"}, want: `"ldap" is not a sign-in method impulse composes`},
		{name: "the flag with no words", args: []string{"staff", "oidc", "company-sso", "--authority", "application", "--label", ""}, want: "--label takes the words people read for the provider"},
		{name: "the flag with spaces alone", args: []string{"staff", "oidc", "company-sso", "--authority", "application", "--label", "  "}, want: "--label takes the words people read for the provider"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cmd := newAddMethod()
			cmd.SetArgs(tt.args)
			cmd.SilenceUsage, cmd.SilenceErrors = true, true
			err := cmd.Execute()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Execute() error = %v, want one containing %q", err, tt.want)
			}
		})
	}
}

// Test_methodSpec_label holds what the method carries from --label: the words given for
// an organization's identity provider, and none where the flag was not given, so the
// declaration is written as it was before the flag existed.
func Test_methodSpec_label(t *testing.T) {
	t.Parallel()

	said := newAddMethod()
	if err := said.Flags().Set("label", "Lakeside ID"); err != nil {
		t.Fatalf("Flags().Set() error = %v", err)
	}
	got, err := methodSpec(said, "oidc", "company-sso", "", "application", "Lakeside ID", false, nil)
	if err != nil {
		t.Fatalf("methodSpec() with words error = %v", err)
	}
	if want := (authpkg.Method{Kind: app.MethodOIDC, Name: "company-sso", Authority: app.AuthorityApplication, Label: "Lakeside ID"}); got != want {
		t.Errorf("methodSpec() with words = %+v, want %+v", got, want)
	}
	if want := `generation.OIDCMethod("company-sso").Labeled("Lakeside ID")`; got.Declaration() != want {
		t.Errorf("the declaration with words = %s, want %s", got.Declaration(), want)
	}

	got, err = methodSpec(newAddMethod(), "oidc", "company-sso", "", "application", "", false, nil)
	if err != nil {
		t.Fatalf("methodSpec() with no words error = %v", err)
	}
	if want := (authpkg.Method{Kind: app.MethodOIDC, Name: "company-sso", Authority: app.AuthorityApplication}); got != want {
		t.Errorf("methodSpec() with no words = %+v, want %+v", got, want)
	}
	if want := `generation.OIDCMethod("company-sso")`; got.Declaration() != want {
		t.Errorf("the declaration with no words = %s, want %s: it is written as before", got.Declaration(), want)
	}
}

// Test_add_accountsRetired refuses --accounts on add auth and add method before anything
// is asked, read or written, whatever value it carries, and says where the choice is made
// now: in the running application, for each method, on its Sign-in page. The flag stays
// out of the help.
func Test_add_accountsRetired(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		cmd  func() *cobra.Command
		args []string
	}{
		{name: "add auth with the rule that was the default", cmd: newAddAuth, args: []string{"partners", "--method", "google:workspace", "--authority", "application", "--outlet", "portal", "--accounts", "members"}},
		{name: "add auth opening the password method", cmd: newAddAuth, args: []string{"partners", "--outlet", "portal", "--accounts", "open"}},
		{name: "add method inviting", cmd: newAddMethod, args: []string{"staff", "google", "--authority", "application", "--accounts", "invited"}},
		{name: "add method with a value nobody defined", cmd: newAddMethod, args: []string{"staff", "password", "--accounts=anyone"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cmd := tt.cmd()
			cmd.SetArgs(tt.args)
			cmd.SilenceUsage, cmd.SilenceErrors = true, true
			err := cmd.Execute()
			if err == nil {
				t.Fatal("Execute() error = nil, want --accounts refused")
			}
			for _, want := range []string{
				"--accounts is no longer an option",
				"chosen in the running application, for each method",
				"Every method starts invite only",
				"on the application's Sign-in page",
				"Remove --accounts and run the command again",
			} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Execute() error = %q, want it to contain %q", err, want)
				}
			}
			if usage := cmd.UsageString(); strings.Contains(usage, "--accounts") {
				t.Errorf("the usage offers --accounts:\n%s", usage)
			}
		})
	}
}
