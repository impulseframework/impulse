package transition

import (
	"bytes"
	_ "embed"
	"io/fs"
	"os"
	"strings"

	// The template renders README text, never HTML, so text/template is the right package.
	"text/template" // nosemgrep: go.lang.security.audit.xss.import-text-template.import-text-template

	"github.com/go-playground/errors/v5"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/names"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton"
)

// Beside the opening, the README's sections that describe where things are follow the
// commands that move them, by the same rule: a section is rewritten only while it is the
// one the tool wrote, and a section the author changed is left as it is with the tool's
// text handed over. In the flat layout the Layout section's web/ bullet and the Browser
// apps section follow the workspace's browser applications (impulse add outlet and remove
// outlet); the promotion to the sites layout writes the sites layout's Layout, Running it
// and Checks sections (promoteReadme).

// The README headings the commands rewrite under.
const (
	layoutHeading      = "## Layout"
	runningHeading     = "## Running it"
	browserAppsHeading = "### Browser apps"
	checksHeading      = "## Checks"
	featuresHeading    = "## Feature flags"
)

// sectionSpan is where the README's section under the heading is ("## Layout", "###
// Browser apps"): from the heading's line to the next heading of the same level or a
// higher one, or the end. It reports false where the README has no such heading.
func sectionSpan(text, heading string) (start, end int, ok bool) {
	line := heading + "\n"
	switch {
	case strings.HasPrefix(text, line):
		start = 0
	default:
		at := strings.Index(text, "\n"+line)
		if at < 0 {
			return 0, 0, false
		}
		start = at + 1
	}
	level := headingLevel(heading)
	end = start + len(line)
	for l := range strings.Lines(text[end:]) {
		if n := headingLevel(l); n > 0 && n <= level {
			return start, end, true
		}
		end += len(l)
	}

	return start, end, true
}

// headingLevel is the level of a Markdown heading line ("## Layout" is 2), and 0 for a
// line that is no heading.
func headingLevel(line string) int {
	n := len(line) - len(strings.TrimLeft(line, "#"))
	if n == 0 || !strings.HasPrefix(line[n:], " ") {
		return 0
	}

	return n
}

// bulletSpan is where the bullet that starts with lead is in the text: from its line to the
// next bullet, blank line or heading. It reports false where no line starts with lead.
func bulletSpan(text, lead string) (start, end int, ok bool) {
	offset := 0
	start = -1
	for line := range strings.Lines(text) {
		switch {
		case start < 0 && strings.HasPrefix(line, lead):
			start = offset
		case start >= 0 && (strings.HasPrefix(line, "- ") || strings.TrimSpace(line) == "" || headingLevel(line) > 0):
			return start, offset, true
		}
		offset += len(line)
	}
	if start < 0 {
		return 0, 0, false
	}

	return start, offset, true
}

// baseSection is the base skeleton's README section under the heading, as impulse new
// renders it for the auth named: its placeholder auth renamed.
func baseSection(heading, auth string) (string, error) {
	tree, err := skeleton.FS(skeleton.Base)
	if err != nil {
		return "", errors.Wrap(err, "skeleton.FS()")
	}
	data, err := fs.ReadFile(tree, readmeFile)
	if err != nil {
		return "", errors.Wrap(err, "fs.ReadFile()")
	}
	start, end, ok := sectionSpan(string(data), heading)
	if !ok {
		return "", errors.Newf("the base skeleton's %s has no %q section", readmeFile, heading)
	}

	return names.Rename(string(data[start:end]), skeleton.PlaceholderAuth, auth), nil
}

// flatBrowsers is what the flat layout's README and the comment at the head of its
// Procfile say of the workspace's browser applications: the application projects by name,
// the one that holds the default outlet's client, the default outlet's API prefix, which
// the Browser apps section of one project names, the path that application is served
// under, which the section's address for it ends with, and the path angular.json serves
// each project under, which the comment's address for every other one ends with.
type flatBrowsers struct {
	projects []string
	first    string
	api      string
	mount    string
	paths    map[string]string
}

// flatBrowsersOf reads the browser applications of a flat application's site as the
// workspace declares them now. The first one's path is its outlet's mount path
// (consoleMount), but for one the generated router is about to move: that router mounts
// no browser application at the root beside another, so where the workspace holds
// several and the first is still at the root, the command that laid the second in moves
// it under the path named for its project (moveConsole). A hand-written router leaves it
// at the root.
func flatBrowsersOf(a *app.App, site *app.Site) *flatBrowsers {
	b := &flatBrowsers{api: site.Default.Prefix, mount: consoleMount(site), paths: map[string]string{}}
	projects := siteBrowserProjects(a, site)
	for i := range projects {
		b.projects = append(b.projects, projects[i].Name)
		b.paths[projects[i].Name] = projects[i].ServePath
	}
	if target := defaultTarget(site.Generator); target != nil {
		if w, ok := a.WebAppFor(target.Dir); ok {
			if projects, err := a.ReadAngular(w.Dir); err == nil {
				if p, ok := app.ProjectFor(projects, strings.TrimPrefix(strings.TrimPrefix(target.Dir, w.Dir), "/")); ok {
					b.first = p.Name
				}
			}
		}
	}
	if b.first == "" && len(b.projects) > 0 {
		b.first = b.projects[0]
	}
	if site.GeneratedRouter && b.mount == "/" && len(b.projects) > 1 {
		b.mount = "/" + b.first
	}

	return b
}

// devAddress is the address the first browser application answers at in development: the
// starting application's, and under it the application's path where that is not the root.
func (b *flatBrowsers) devAddress() string {
	if mount := strings.Trim(b.mount, "/"); mount != "" {
		return flatDevAddress + "/" + mount + "/"
	}

	return flatDevAddress
}

// flatDevAddress is the address the starting application's README gives its browser
// application's development server.
const flatDevAddress = "http://127.0.0.1:4300"

// webBulletLead starts the Layout section's bullet on the browser workspace.
const webBulletLead = "- `web/` "

// webBullet is the Layout section's bullet on the browser workspace for its projects: the
// starting application's for one, and for several the projects by name, each with its own
// generated client.
func webBullet(projects []string) string {
	text := "`web/` is the Angular workspace, one project per browser application (" + strings.Join(backticked(projects), ", ") + ")"
	if len(projects) > 1 {
		text += "; each has its own generated client (`GenerateTypescript` per outlet)"
	}
	text += ". `web/go.mod` exists only to keep Go tooling out of `node_modules`."

	return "- " + strings.ReplaceAll(wrapProse(text, readmeWidth-2), "\n", "\n  ") + "\n"
}

// webBulletOf is the Layout section's web/ bullet, where the README has one.
func webBulletOf(text string) (string, bool) {
	start, end, ok := sectionSpan(text, layoutHeading)
	if !ok {
		return "", false
	}
	bStart, bEnd, ok := bulletSpan(text[start:end], webBulletLead)
	if !ok {
		return "", false
	}

	return text[start+bStart : start+bEnd], true
}

// startingLayout is the starting application's Layout section as impulse new renders it
// for the auth named, its web/ bullet the tool's for the workspace's projects.
func startingLayout(auth string, projects []string) (string, error) {
	section, err := baseSection(layoutHeading, auth)
	if err != nil {
		return "", err
	}
	if start, end, ok := bulletSpan(section, webBulletLead); ok && len(projects) > 0 {
		section = section[:start] + webBullet(projects) + section[end:]
	}

	return section, nil
}

// browserAppsText is the Browser apps section of a flat application whose workspace holds
// several browser applications: a template over them.
//
//go:embed readme_browser_apps.md
var browserAppsText string

// browserAppsTemplate parses browserAppsText once.
var browserAppsTemplate = template.Must(template.New("browser apps").Parse(browserAppsText))

// browserAppsSection is the Browser apps section the tool writes for a flat application's
// workspace: the starting application's for one project, naming the application's address
// and the default outlet's API where they are, and for several the section that speaks of
// each of them.
func browserAppsSection(auth string, b *flatBrowsers) (string, error) {
	if len(b.projects) < 2 {
		section, err := baseSection(browserAppsHeading, auth)
		if err != nil {
			return "", err
		}

		return strings.Replace(section, flatDevAddress+" proxying `/api` to the server", b.devAddress()+" proxying `/"+strings.Trim(b.api, "/")+"` to the server", 1), nil
	}
	brands := make([]string, len(b.projects))
	watches := make([]string, len(b.projects))
	for i, p := range b.projects {
		brands[i] = "`web/" + p + "/brand.json`"
		watches[i] = "`bun ng test " + p + "`"
	}
	data := struct{ Projects, First, Address, Brands, Restart, Watch string }{
		Projects: andList(backticked(b.projects)),
		First:    b.first,
		Address:  b.devAddress(),
		Brands:   andList(brands),
		Restart:  strings.Join(b.projects, " "),
		Watch:    orList(watches),
	}
	var out bytes.Buffer
	if err := browserAppsTemplate.Execute(&out, data); err != nil {
		return "", errors.Wrap(err, "template.Template.Execute()")
	}

	return names.Rename(wrapParagraphs(out.String()), skeleton.PlaceholderAuth, auth), nil
}

// wrapParagraphs wraps each paragraph of prose in the text at the README's width, so the
// names a template writes into a sentence do not leave its lines long; a heading and a
// paragraph of code (every line indented four spaces) are left as they are.
func wrapParagraphs(text string) string {
	body := strings.TrimRight(text, "\n")
	tail := text[len(body):]
	blocks := strings.Split(body, "\n\n")
	for i, block := range blocks {
		if strings.HasPrefix(block, "#") || isCode(block) {
			continue
		}
		blocks[i] = wrapProse(block, readmeWidth)
	}

	return strings.Join(blocks, "\n\n") + tail
}

// isCode reports whether every line of the block is indented as Markdown code.
func isCode(block string) bool {
	for line := range strings.Lines(block) {
		if !strings.HasPrefix(line, "    ") {
			return false
		}
	}

	return true
}

// orList joins the parts as a choice: "a", "a or b", "a, b or c".
func orList(parts []string) string {
	if len(parts) < 2 {
		return strings.Join(parts, "")
	}

	return strings.Join(parts[:len(parts)-1], ", ") + " or " + parts[len(parts)-1]
}

// startingRunning is the starting application's Running it section as impulse new renders
// it for the auth named, its Browser apps section the tool's for the workspace's browser
// applications.
func startingRunning(auth string, b *flatBrowsers) (string, error) {
	section, err := baseSection(runningHeading, auth)
	if err != nil {
		return "", err
	}
	start, end, ok := sectionSpan(section, browserAppsHeading)
	if !ok {
		return section, nil
	}
	apps, err := browserAppsSection(auth, b)
	if err != nil {
		return "", err
	}

	return section[:start] + apps + section[end:], nil
}

// readmeBrowsers is the README's word on a flat application's browser applications as a
// command found it, before it changed anything: the workspace's browser applications then,
// and whether the Layout section's web/ bullet and the Browser apps section were the
// tool's for them. A nil readmeBrowsers changes nothing: the application has no README, or
// is in the sites layout, whose sections speak of each site's workspace by rule.
type readmeBrowsers struct {
	site *app.Site
	was  *flatBrowsers
	// auth is the auth the Browser apps section was the tool's for; the first of
	// layoutAuths where it was not.
	auth               string
	bullet, toolBullet bool
	apps, toolApps     bool
}

// readReadmeBrowsers reads the README's word on the browser applications before a command
// changes the workspace.
func readReadmeBrowsers(a *app.App) (*readmeBrowsers, error) {
	p := a.Profile()
	if p.Layout != app.LayoutFlat || len(p.Sites) == 0 {
		return nil, nil
	}
	data, err := os.ReadFile(a.Abs(readmeFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.Wrap(err, "os.ReadFile()")
	}
	text := string(data)
	site := &p.Sites[0]
	r := &readmeBrowsers{site: site, was: flatBrowsersOf(a, site), auth: layoutAuths(a, site)[0]}
	if bullet, ok := webBulletOf(text); ok {
		r.bullet, r.toolBullet = true, sameWords(bullet, webBullet(r.was.projects))
	}
	if start, end, ok := sectionSpan(text, browserAppsHeading); ok {
		r.apps = true
		for _, auth := range layoutAuths(a, site) {
			tool, err := browserAppsSection(auth, r.was)
			if err != nil {
				return nil, err
			}
			if sameWords(text[start:end], tool) {
				r.auth, r.toolApps = auth, true

				break
			}
		}
	}

	return r, nil
}

// retell writes the web/ bullet and the Browser apps section for the browser applications
// the workspace holds now, each where the README held the tool's for the ones it held
// before; one the author changed is left as it is and the tool's is handed over.
func (r *readmeBrowsers) retell(a *app.App, ch *Change) error {
	if r == nil {
		return nil
	}
	now := flatBrowsersOf(a, r.site)
	if strings.Join(now.projects, ",") == strings.Join(r.was.projects, ",") || len(now.projects) == 0 {
		return nil
	}
	data, mode, err := readFile(a, readmeFile)
	if err != nil {
		return err
	}
	text := string(data)
	listed := joinAnd(now.projects)
	if r.bullet {
		bullet := webBullet(now.projects)
		switch {
		case r.toolBullet:
			if start, end, ok := sectionSpan(text, layoutHeading); ok {
				if bStart, bEnd, ok := bulletSpan(text[start:end], webBulletLead); ok {
					text = text[:start+bStart] + bullet + text[start+bEnd:]
					ch.didf("%s: the Layout section's web/ bullet lists the workspace's projects: %s", readmeFile, listed)
				}
			}
		default:
			ch.handf(readmeFile, strings.TrimSuffix(bullet, "\n"), "its Layout section's `web/` bullet is not the one impulse writes for the projects the workspace had, so it was left as it is: where it no longer names the workspace's projects, name them. The tool's bullet for them now:")
		}
	}
	if r.apps {
		apps, err := browserAppsSection(r.auth, now)
		if err != nil {
			return err
		}
		switch {
		case r.toolApps:
			if start, end, ok := sectionSpan(text, browserAppsHeading); ok {
				text = text[:start] + apps + text[end:]
				ch.didf("%s: the Browser apps section speaks of the workspace's browser applications: %s", readmeFile, listed)
			}
		default:
			ch.handf(readmeFile, strings.TrimSuffix(apps, "\n"), "its Browser apps section is not the one impulse writes for the browser applications the workspace had, so it was left as it is: where it no longer speaks of the workspace's browser applications as they are, say so. The tool's section for them now:")
		}
	}
	if text == string(data) {
		return nil
	}
	if err := os.WriteFile(a.Abs(readmeFile), []byte(text), mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}

	return nil
}
