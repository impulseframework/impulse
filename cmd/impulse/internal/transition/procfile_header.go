package transition

import (
	_ "embed"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	// The template renders the Procfile's comment, never HTML, so text/template is the right package.
	"text/template" // nosemgrep: go.lang.security.audit.xss.import-text-template.import-text-template

	"github.com/go-playground/errors/v5"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton"
)

// The comment at the head of the Procfile describes its processes, and the commands that
// change them change it by the README's rule: it is written again only while it is still
// the one the tool wrote, and a comment the author changed is left as it is with the
// tool's handed over. In the one-site layout it describes each browser process, so it
// follows the workspace's browser applications (impulse add outlet and remove outlet,
// procfileComment); the promotion to the sites layout writes the sites layout's
// (promoteProcfileHeader).

// sitesProcfileHeader is the comment at the head of the Procfile of an application in the
// sites layout, as the promotion writes it: a template over the two sites the promotion
// leaves, which its overmind line names. Everything else in it is said of every site by
// rule, so a later site makes none of it false.
//
//go:embed procfile_sites_header.txt
var sitesProcfileHeader string

// sitesProcfileHeaderTemplate parses sitesProcfileHeader once.
var sitesProcfileHeaderTemplate = template.Must(template.New("procfile header").Parse(sitesProcfileHeader))

// flatProxied is how the starting application's Procfile comment says what its browser
// process proxies.
const flatProxied = "with /api proxied to it"

// procfileHeaderEnd is where the comment at the head of a Procfile ends: after the last of
// its first lines that are comments.
func procfileHeaderEnd(procfile string) int {
	end := 0
	for line := range strings.Lines(procfile) {
		if !strings.HasPrefix(line, "#") {
			break
		}
		end += len(line)
	}

	return end
}

// startingProcfileHeader is the comment at the head of the starting application's
// Procfile, as impulse new writes it.
func startingProcfileHeader() (string, error) {
	tree, err := skeleton.FS(skeleton.Base)
	if err != nil {
		return "", errors.Wrap(err, "skeleton.FS()")
	}
	data, err := fs.ReadFile(tree, "Procfile")
	if err != nil {
		return "", errors.Wrap(err, "fs.ReadFile()")
	}

	return string(data[:procfileHeaderEnd(string(data))]), nil
}

// startingProcfileHeaders are the comments at the head of the Procfile that are the tool's
// for the flat layout as releases before this one wrote it: the one impulse new writes,
// and the same with the default outlet's API named where it is now, as it read once the
// console had moved under its own path.
func startingProcfileHeaders(api string) ([]string, error) {
	header, err := startingProcfileHeader()
	if err != nil {
		return nil, err
	}

	return []string{header, strings.Replace(header, flatProxied, proxiedAt(api), 1)}, nil
}

// proxiedAt is how the comment's entry for one browser application says what its process
// proxies: the default outlet's API, where it is.
func proxiedAt(api string) string {
	return "with /" + strings.Trim(api, "/") + " proxied to it"
}

// flatProcfileHeaders are the comments at the head of the Procfile that are the tool's for
// the flat layout's browser applications: the one the tool writes for them now
// (flatProcfileHeader), then the two releases before this one left (startingProcfileHeaders),
// so an application that took an outlet from one of them is still brought up to date.
func flatProcfileHeaders(b *flatBrowsers) ([]string, error) {
	header, err := flatProcfileHeader(b)
	if err != nil {
		return nil, err
	}
	starting, err := startingProcfileHeaders(b.api)
	if err != nil {
		return nil, err
	}

	return append([]string{header}, starting...), nil
}

// The starting application's comment describes its browser process in the entry that
// starts with consoleEntryLead; an entry goes on over the lines after it that start with
// entryGoesOn.
const (
	consoleEntryLead = "# console:"
	entryGoesOn      = "#  "
)

// procfileEntryWidth is how wide the lead of an entry of the comment is: "# <name>:" and
// the spaces after it, so the entry's text starts in the column after it, column 14, as
// the starting application's entries do.
const procfileEntryWidth = 13

// browserEntry is what the comment says of a browser process. Each browser process of the
// flat layout is the starting application's with its own start script, so each waits for
// the server and proxies its own API.
const browserEntry = "waits for the server, then ng serve with its API proxied to it."

// flatProcfileHeader is the comment at the head of the Procfile the tool writes for the
// flat layout's browser applications: the starting application's, with its entry on the
// browser process written for them. For one, that entry is the starting one with the
// default outlet's API and the address of the application where they are; for several,
// there is one entry for each, the first the default outlet's and the others in the order
// the workspace's projects are listed (procfileBrowserEntries).
func flatProcfileHeader(b *flatBrowsers) (string, error) {
	header, err := startingProcfileHeader()
	if err != nil {
		return "", err
	}
	start, end, ok := consoleEntrySpan(header)
	if !ok {
		return "", errors.Newf("the base skeleton's Procfile comment has no %q entry", consoleEntryLead)
	}
	entry := header[start:end]
	if len(b.projects) < 2 {
		entry = strings.Replace(entry, flatProxied, proxiedAt(b.api), 1)
		entry = strings.Replace(entry, flatDevAddress+".", b.devAddress()+".", 1)

		return header[:start] + entry + header[end:], nil
	}

	return header[:start] + b.procfileBrowserEntries() + header[end:], nil
}

// consoleEntrySpan is where the comment's entry on the starting application's browser
// process is: its line and the lines after it that go on with it.
func consoleEntrySpan(header string) (start, end int, ok bool) {
	offset := 0
	start = -1
	for line := range strings.Lines(header) {
		switch {
		case start < 0 && strings.HasPrefix(line, consoleEntryLead):
			start = offset
		case start >= 0 && !strings.HasPrefix(line, entryGoesOn):
			return start, offset, true
		}
		offset += len(line)
	}
	if start < 0 {
		return 0, 0, false
	}

	return start, offset, true
}

// procfileBrowserEntries are the comment's entries on several browser processes: the
// first browser application's at its address, then every other's at the starting
// application's address under the path angular.json serves it under, which the first
// one's dev server forwards to it. One that angular.json serves at the root is forwarded
// nothing, so its entry gives no address.
func (b *flatBrowsers) procfileBrowserEntries() string {
	browse := browserEntry + " Browse"
	var out strings.Builder
	out.WriteString(procfileEntry(b.first, browse, b.devAddress()+"."))
	for _, p := range b.projects {
		if p == b.first {
			continue
		}
		served := strings.Trim(b.paths[p], "/")
		if served == "" {
			out.WriteString(procfileEntry(p, browserEntry, ""))

			continue
		}
		out.WriteString(procfileEntry(p, browse, fmt.Sprintf("%s/%s/, which the %s's dev server forwards to it.", flatDevAddress, served, b.first)))
	}

	return out.String()
}

// procfileEntry is an entry of the comment on the process named: its name and a colon,
// spaces to the entry's column (one at least), the text, and the line that goes on with it
// where there is one. Lines are not wrapped again.
func procfileEntry(name, text, next string) string {
	lead := "# " + name + ":"
	entry := lead + strings.Repeat(" ", max(procfileEntryWidth-len(lead), 1)) + text + "\n"
	if next != "" {
		entry += "#" + strings.Repeat(" ", procfileEntryWidth-1) + next + "\n"
	}

	return entry
}

// promoteProcfileHeader writes the sites layout's comment at the head of the Procfile's
// text where the comment there is still the tool's for the flat layout, and reports
// whether it did. It answers the sites layout's comment either way, for the hand-over of a
// comment the author changed, and none for a Procfile that opens with no comment.
func (s Site) promoteProcfileHeader(procfile string, flat *flatBrowsers) (edited, sites string, written bool, err error) {
	end := procfileHeaderEnd(procfile)
	if end == 0 {
		return procfile, "", false, nil
	}
	var b strings.Builder
	if err := sitesProcfileHeaderTemplate.Execute(&b, struct{ Existing, New string }{s.Existing, s.Name}); err != nil {
		return "", "", false, errors.Wrap(err, "template.Template.Execute()")
	}
	starting, err := flatProcfileHeaders(flat)
	if err != nil {
		return "", "", false, err
	}
	for _, header := range starting {
		if sameWords(procfile[:end], header) {
			return b.String() + procfile[end:], b.String(), true, nil
		}
	}

	return procfile, b.String(), false, nil
}

// procfileComment is the comment at the head of a flat application's Procfile as a command
// found it, before it changed anything: the workspace's browser applications then, and
// whether the comment was the tool's for them. A nil procfileComment changes nothing: the
// application is in the sites layout, whose comment speaks of every site's browser
// processes by rule, or it has no Procfile, or its Procfile opens with no comment.
type procfileComment struct {
	site *app.Site
	was  *flatBrowsers
	tool bool
}

// readProcfileComment reads the comment at the head of the Procfile before a command
// changes the workspace. A Procfile that is not there or is not read has none: the
// command's own step on the Procfile says what it could not do there.
func readProcfileComment(a *app.App) (*procfileComment, error) {
	p := a.Profile()
	if p.Layout != app.LayoutFlat || len(p.Sites) == 0 {
		return nil, nil
	}
	text := ""
	if data, err := os.ReadFile(a.Abs("Procfile")); err == nil {
		text = string(data)
	}
	end := procfileHeaderEnd(text)
	if end == 0 {
		return nil, nil
	}
	site := &p.Sites[0]
	c := &procfileComment{site: site, was: flatBrowsersOf(a, site)}
	headers, err := flatProcfileHeaders(c.was)
	if err != nil {
		return nil, err
	}
	c.tool = slices.ContainsFunc(headers, func(header string) bool {
		return sameWords(text[:end], header)
	})

	return c, nil
}

// retell writes the comment at the head of the Procfile for the browser applications the
// workspace holds now, where it was the tool's for the ones it held before; a comment the
// author changed is left as it is and the tool's is handed over. Where the workspace's
// projects did not change, or none is left, it changes nothing.
func (c *procfileComment) retell(a *app.App, ch *Change) error {
	if c == nil {
		return nil
	}
	now := flatBrowsersOf(a, c.site)
	if slices.Equal(now.projects, c.was.projects) || len(now.projects) == 0 {
		return nil
	}
	header, err := flatProcfileHeader(now)
	if err != nil {
		return err
	}
	if !c.tool {
		ch.handf("Procfile", strings.TrimSuffix(header, "\n"), "the comment at its head is not the one impulse writes for the browser applications the workspace had, so it was left as it is: where it no longer describes the browser processes as they are, say so. The tool's comment for them now:")

		return nil
	}
	data, mode, err := readFile(a, "Procfile")
	if err != nil {
		return err
	}
	text := string(data)
	edited := header + text[procfileHeaderEnd(text):]
	if edited == text {
		return nil
	}
	if err := os.WriteFile(a.Abs("Procfile"), []byte(edited), mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	ch.didf("Procfile: the comment at its head describes the browser processes: %s", joinAnd(now.projects))

	return nil
}

// browserAccounts are the README's and the Procfile's account of the workspace's browser
// applications, read before a command that lays a browser project in or takes one out
// changes anything (readReadmeBrowsers, readProcfileComment) and told again once the
// workspace's projects are as the command leaves them.
type browserAccounts struct {
	readme   *readmeBrowsers
	procfile *procfileComment
}

// readBrowserAccounts reads the README's and the Procfile's account of the workspace's
// browser applications before a command changes the workspace.
func readBrowserAccounts(a *app.App) (browserAccounts, error) {
	readme, err := readReadmeBrowsers(a)
	if err != nil {
		return browserAccounts{}, err
	}
	procfile, err := readProcfileComment(a)
	if err != nil {
		return browserAccounts{}, err
	}

	return browserAccounts{readme: readme, procfile: procfile}, nil
}

// retell tells the README's sections and then the Procfile's comment again for the
// browser applications the workspace holds now, each by its own rule.
func (b browserAccounts) retell(a *app.App, ch *Change) error {
	if err := b.readme.retell(a, ch); err != nil {
		return err
	}

	return b.procfile.retell(a, ch)
}
