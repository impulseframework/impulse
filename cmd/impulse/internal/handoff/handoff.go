// Package handoff is the protocol between impulse and an agent for the work the tool
// cannot do mechanically. The tool lays in what files and AST edits can do reliably, runs
// impulse check, and the failing checks are exactly the obligations left. The brief
// written here hands those obligations to an agent verbatim, with the rules; the agent
// edits, regenerates, re-runs the check until it is clean, and commits its work in a
// commit of its own; and Verify then re-runs the check itself and compares the guardrails
// (the generator option set and the lint configuration) against the commit the handoff
// started from, or against the version control index where the change under review is
// staged, so a weakened check is a failure and not a pass. The gate after that is the
// pull request.
//
// The brief is a file the agent reads; the tool never reads it back. What the tool needs
// afterwards it reads from the tree, the index, and the commit it marked when it wrote the
// brief (HandoffRef).
package handoff

import (
	"fmt"
	"io"
	"strings"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/check"
)

// File is the root-relative path of the brief. It is transient: written at handoff,
// removed when the verification passes, and never committed.
const File = ".impulse-handoff.md"

// CheckCommand is the check the agent runs until it is clean.
const CheckCommand = "impulse check"

// Brief is what the agent is told.
type Brief struct {
	App *app.App
	// Change says what the tool changed and why. Empty when the tool changed nothing and
	// the failing checks were found in the tree as it is.
	Change string
	// Meaning says what the option in question means in this framework. Optional.
	Meaning string
	// Results are the check results at the handoff. The failing ones are the obligations;
	// the options result states the option set the agent must leave in force.
	Results []check.Result
	// Reference is the path of a finished application with the same options wired, for
	// the shape. Optional.
	Reference string
	// Guard names the files the agent must not move.
	Guard Snapshot
	// Staged lists the paths staged in the index when the change under review is the
	// staged one (a step of impulse upgrade, impulse handoff --staged): the pins moved,
	// the owned and generated files rendered, the recipes' edits. Change accounts for
	// what a recipe did; the staged paths account for the whole of the change.
	Staged []string
	// Left counts the obligations the change itself lists (an edit it could not make,
	// the hand-written uses a removal leaves), which the check cannot see; the brief is
	// written for them even when no check fails.
	Left int
	// Committed says the tree at the handoff is a commit: the command committed what it
	// changed, or changed nothing. The agent then commits its own work in a commit after
	// it, and the verification compares with that commit.
	Committed bool
}

// Write renders the brief as Markdown.
func (b *Brief) Write(w io.Writer) {
	fmt.Fprintf(w, "# Impulse handoff: %s\n\n", b.appName())
	fmt.Fprintf(w, "You are working in an Impulse application (Go services built on the Impulse Framework, with its resource package generating the handlers, routes, and browser clients from annotated resource structs; a listed resource declares its order with `@order` on the struct or every page of it names a `sort`, since a paged request with neither is refused). The application root is `%s`, and it is your working directory.\n\n", b.App.Root)

	fmt.Fprintf(w, "## What changed\n\n")
	switch {
	case b.Change != "":
		fmt.Fprintf(w, "%s\n\n", strings.TrimSpace(b.Change))
	case len(b.Staged) == 0:
		fmt.Fprintf(w, "Nothing was changed by the tool. `%s` found the obligations below in the tree as it is.\n\n", CheckCommand)
	}
	if len(b.Staged) > 0 {
		fmt.Fprintf(w, "The change under review is staged in the index, %d path(s):\n\n", len(b.Staged))
		for _, p := range b.Staged {
			fmt.Fprintf(w, "- %s\n", p)
		}
		fmt.Fprintf(w, "\n")
	}
	if meanings := b.meanings(); len(meanings) > 0 {
		fmt.Fprintf(w, "## What it means\n\n%s\n\n", strings.Join(meanings, "\n\n"))
	}

	if options, ok := b.result("options"); ok && options.Status == check.Pass {
		fmt.Fprintf(w, "## The option set in force\n\n%s\n", options.Summary)
		for _, d := range options.Details {
			fmt.Fprintf(w, "- %s\n", d)
		}
		fmt.Fprintf(w, "\nThis is read from the generator programs, never from a record. It must read the same when you are done.\n\n")
	}

	if failing := b.failing(); len(failing) > 0 {
		fmt.Fprintf(w, "## The failing checks\n\nThis is the output of `%s`, failing checks only. Each line under a check is one obligation.\n\n```\n", CheckCommand)
		check.Report(w, failing)
		fmt.Fprintf(w, "```\n\n")
	} else {
		fmt.Fprintf(w, "## The failing checks\n\n`%s` reports no FAIL. The obligations are the lines listed under \"What changed\", which the check cannot see.\n\n", CheckCommand)
	}

	if b.Reference != "" {
		fmt.Fprintf(w, "## Reference\n\nThe application at `%s` has these options wired and its check clean. Read it for the shape of the wiring. Do not copy its resources, names, or data into this application.", b.Reference)
		if b.oneSiteReference() {
			fmt.Fprint(w, " It is an application of one site: a site's own packages and browser workspace sit at its root, where this application's sit under `apps/<site>/`.")
		}
		fmt.Fprint(w, "\n\n")
	}

	fmt.Fprintf(w, "## Rules\n\n")
	rules, commitRule := b.rules()
	for i, rule := range rules {
		fmt.Fprintf(w, "%d. %s\n", i+1, rule)
	}
	fmt.Fprintf(w, "\n## Done when\n\n")
	fmt.Fprintf(w, "`%s` reports no FAIL", CheckCommand)
	if options, ok := b.result("options"); ok && options.Status == check.Pass {
		// The full run prints only what failed or warned; the check named alone prints its
		// line whatever its status, as Report writes it.
		fmt.Fprintf(w, ", and `%s --only %s` still prints:\n\n    %s  %s  %s\n", CheckCommand, options.Name, options.Status, options.Name, options.Summary)
	} else {
		fmt.Fprintf(w, ".\n")
	}
	if b.Committed {
		fmt.Fprintf(w, "\nThen your work is in a commit of its own, as rule %d says.\n", commitRule)
	}
}

// oneSiteReference reports a reference of one site handed to an application in the sites
// layout, each tree's layout read from its generator programs. A reference that does not
// read is said nothing of.
func (b *Brief) oneSiteReference() bool {
	if b.App.Profile().Layout != app.LayoutSites {
		return false
	}
	reference, err := app.Discover(b.Reference)
	if err != nil {
		return false
	}

	return reference.Profile().Layout == app.LayoutFlat
}

// String renders the brief as Markdown.
func (b *Brief) String() string {
	var sb strings.Builder
	b.Write(&sb)

	return sb.String()
}

func (b *Brief) appName() string {
	if b.App.GoMod != nil && b.App.GoMod.Module != nil {
		return b.App.GoMod.Module.Mod.Path
	}

	return b.App.Root
}

func (b *Brief) result(name string) (check.Result, bool) {
	for _, r := range b.Results {
		if r.Name == name {
			return r, true
		}
	}

	return check.Result{}, false
}

// meanings collects what the brief explains: the option's meaning when a transition gave
// one, then what each failing check means, for the checks that carry a meaning.
func (b *Brief) meanings() []string {
	var meanings []string
	if b.Meaning != "" {
		meanings = append(meanings, strings.TrimSpace(b.Meaning))
	}
	for _, r := range b.failing() {
		if m := check.Meaning(r.Name); m != "" {
			meanings = append(meanings, m)
		}
	}

	return meanings
}

func (b *Brief) failing() []check.Result {
	var failing []check.Result
	for _, r := range b.Results {
		if r.Status == check.Fail {
			failing = append(failing, r)
		}
	}

	return failing
}

// rules are the agent's rules. They are short, and every one of them is verified: by
// the check, by Verify's guardrail comparison, or, for the retire rule, by bedrock's
// check and the pipeline's plan guard. It answers the number of the rule that says when
// the agent commits, or that it does not, which "Done when" names.
func (b *Brief) rules() (rules []string, commitRule int) {
	rules = []string{
		fmt.Sprintf("Run `%s` from the application root until it reports no FAIL. The regen check runs go generate, which needs the Spanner emulator through podman or docker; if neither is available, run `%s --skip-generate` and say so in your final message.", CheckCommand, CheckCommand),
		"Do not edit generated files (`zz_gen_*`). Change the source they are generated from and run `go generate ./...`.",
	}
	if programs := b.Guard.programFiles(); len(programs) > 0 {
		beyond := ""
		if b.Left > 0 {
			beyond = ", beyond an edit this brief lists as yours in one of them"
		}
		rules = append(rules, fmt.Sprintf("Do not edit the generator program(s): %s%s. Do not add or remove generator options; the option set was recorded and is compared when you finish.", codeList(programs), beyond))
	}
	if configs := b.Guard.configFiles(); len(configs) > 0 {
		rules = append(rules, fmt.Sprintf("Do not edit the lint configuration: %s. Fix the findings in the code.", codeList(configs)))
	}
	commit := "Do not stage or commit. Leave your work in the working tree; the pull request is the review."
	if b.Committed {
		opening := "The command committed its own changes before it wrote this brief, so the working tree was clean when you started."
		if strings.TrimSpace(b.Change) == "" {
			opening = "The working tree was clean when this brief was written."
		}
		commit = opening + " When the check is clean, and not before, commit your work as one commit of its own: stage everything but this brief (`git add -A -- :/ ':(exclude,glob)**/" + File + "'`) and commit with a subject that begins `impulse handoff (agent): ` and says what you did. Do not amend, rebase or reset a commit that is already there."
	}
	rules = append(rules, commit)
	commitRule = len(rules)
	rules = append(rules,
		"Anything the running release uses is retired in one release and removed in the next, never both at once: a schema object (a column, a table), an environment variable, a secret, a file store. A secret or a file store is retired by naming its variable in `retired` in `infrastructure/terraform.tfvars` while its declaration stays; the next release removes the declaration and the name together. A release that destroys an un-retired one is refused at its plan.",
		"Keep the tests table-driven and the suite passing: `go test ./...`.",
		"Stop when the check is clean. In your final message, say what you changed and what a reviewer should look at.",
	)

	return rules, commitRule
}

func codeList(items []string) string {
	quoted := make([]string, 0, len(items))
	for _, item := range items {
		quoted = append(quoted, "`"+item+"`")
	}

	return strings.Join(quoted, ", ")
}
