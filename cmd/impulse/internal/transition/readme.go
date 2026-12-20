package transition

import (
	"bytes"
	_ "embed"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strings"
	"text/template"

	"github.com/go-playground/errors/v5"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/names"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton"
)

// The README's opening says what the application is in the facts the commands change and
// can keep true: its sites, its browser applications and its tenancy. Every command that
// changes one of them, and every command that changes how the application's people sign
// in, reads the opening before it changes anything and writes it again for the
// application as it leaves it, where the paragraph it found is one the tool wrote.

const (
	// openingLead is the opening's first sentence, the same for every application: it says
	// nothing a command cannot keep true.
	openingLead = "An application on the Impulse Framework."
	// legacyLead is the first sentence impulse new and add tenancy wrote before the opening
	// said only what the commands keep true.
	legacyLead = "An application on the Impulse Framework: the smallest one a person can sign in to."
	// readmeWidth is the column the README's prose is wrapped at.
	readmeWidth = 90
)

// legacyStartingOpening is the opening impulse new wrote before the opening said only what
// the commands keep true. A command brings it up to the paragraph for the application.
const legacyStartingOpening = legacyLead + "\n" +
	"One site, one browser application, no tenancy, no resources yet — the generated API\n" +
	"carries only the session's permission digest, and the console shows who is signed in and\n" +
	"what they hold."

// openingFacts is what the opening states of an application.
type openingFacts struct {
	// sites are the sites' names in the profile's order in the sites layout, and nil in
	// the flat layout, whose one site has no name of its own.
	sites []string
	// browsers are the browser applications' project names, site by site in the profile's
	// order.
	browsers []string
	// tenancy is the application's tenant record and its table, nil without tenancy.
	tenancy *Tenancy
	// prefix is the API prefix of the default outlet of the site that declares the tenant
	// record: where its tenant-scoped routes live.
	prefix string
}

// openingFactsOf reads the facts of the application as it is.
func openingFactsOf(a *app.App) openingFacts {
	p := a.Profile()
	var f openingFacts
	for i := range p.Sites {
		site := &p.Sites[i]
		if p.Layout == app.LayoutSites {
			f.sites = append(f.sites, site.Name)
		}
		f.browsers = append(f.browsers, siteBrowsers(a, site)...)
		if f.tenancy == nil && site.Tenanted() {
			f.tenancy = &Tenancy{Table: recordTable(site), recordName: site.TenantRecord.Name}
			f.prefix = site.Default.Prefix
		}
	}

	return f
}

// siteBrowsers are the application projects of the browser workspaces in the site's
// directory, by workspace and then by name.
func siteBrowsers(a *app.App, site *app.Site) []string {
	var browsers []string
	for _, w := range a.WebApps {
		if site.Dir != "." && w.Dir != site.Dir && !strings.HasPrefix(w.Dir, site.Dir+"/") {
			continue
		}
		projects, err := a.ReadAngular(w.Dir)
		if err != nil {
			continue
		}
		for i := range projects {
			if projects[i].ProjectType != "library" {
				browsers = append(browsers, projects[i].Name)
			}
		}
	}

	return browsers
}

// paragraph is the opening the tool writes for the facts: the first sentence on a line of
// its own, then the facts in one sentence wrapped at the README's width.
func (f openingFacts) paragraph() string {
	sentence := strings.Join([]string{f.sitesPart(), f.browsersPart(), f.tenancyPart(tenancyRoutes(f.prefix))}, ", ") + "."

	return openingLead + "\n" + wrapProse(strings.ToUpper(sentence[:1])+sentence[1:], readmeWidth)
}

// summary names the facts in a few words, for the line that says the opening was
// rewritten.
func (f openingFacts) summary() string {
	tenancy := "no tenancy"
	if f.tenancy != nil {
		tenancy = fmt.Sprintf("tenancy (the %s record over the %s table)", f.tenancy.Record(), f.tenancy.Table)
	}

	return strings.Join([]string{f.sitesPart(), counted(len(f.browsers), "browser application", "browser applications"), tenancy}, ", ")
}

// sitesPart says the sites: one site in the flat layout, and the sites by name in the
// sites layout.
func (f openingFacts) sitesPart() string {
	if f.sites == nil {
		return "one site"
	}

	return counted(len(f.sites), "site", "sites") + " (" + andList(backticked(f.sites)) + ")"
}

// browsersPart says the browser applications, by name where there are several.
func (f openingFacts) browsersPart() string {
	part := counted(len(f.browsers), "browser application", "browser applications")
	if len(f.browsers) > 1 {
		part += " (" + andList(backticked(f.browsers)) + ")"
	}

	return part
}

// tenancyPart says the tenancy: none, or the record, its table, its key and where its
// routes live under the routes prefix given.
func (f openingFacts) tenancyPart(routes string) string {
	if f.tenancy == nil {
		return "no tenancy"
	}
	tn := f.tenancy

	return fmt.Sprintf("tenancy as data: the `%[1]s` record (`@tenant`) over the `%[2]s` table is the domain universe, a tenant's key is an id the server generates, and tenant-scoped routes live under `%[3]s%[4]s/{%[5]sID}/`", tn.Record(), tn.Table, routes, tn.Segment(), lowerFirst(tn.Record()))
}

// tenancyRoutes is where the routes under the API prefix begin: "/api/" for "api".
func tenancyRoutes(prefix string) string {
	return "/" + strings.Trim(prefix, "/") + "/"
}

// legacyTenancyOpening is the opening add tenancy wrote before the opening said only what
// the commands keep true, for the facts' tenancy: the first sentence of that release
// (legacyLead), then one site, one browser application and the tenancy under /api.
func (f openingFacts) legacyTenancyOpening() string {
	if f.tenancy == nil {
		return ""
	}

	return legacyLead + " One site, one browser application, " + f.tenancyPart("/api/") + "."
}

// counted says a count in words with the noun's form for it: "no site", "one site", "two
// sites".
func counted(n int, one, many string) string {
	numbers := []string{"no", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten"}
	switch {
	case n < 2:
		return numbers[n] + " " + one
	case n < len(numbers):
		return numbers[n] + " " + many
	default:
		return fmt.Sprintf("%d %s", n, many)
	}
}

// backticked writes each name as code.
func backticked(list []string) []string {
	out := make([]string, len(list))
	for i, name := range list {
		out[i] = "`" + name + "`"
	}

	return out
}

// wrapProse fills the text's words into lines of at most the width, a word longer than
// the width on a line of its own.
func wrapProse(text string, width int) string {
	var b strings.Builder
	line := 0
	for i, word := range strings.Fields(text) {
		switch {
		case i == 0:
		case line+1+len(word) > width:
			b.WriteByte('\n')
			line = 0
		default:
			b.WriteByte(' ')
			line++
		}
		b.WriteString(word)
		line += len(word)
	}

	return b.String()
}

// sameWords reports whether two texts say the same words in the same order, however their
// lines are broken.
func sameWords(x, y string) bool {
	return strings.Join(strings.Fields(x), " ") == strings.Join(strings.Fields(y), " ")
}

// openingSpan is where the README's opening paragraph is: from the first line after its
// first top-level heading that is not blank, to the blank line or heading after it. It
// reports false where the README has no such heading or no paragraph under it.
func openingSpan(text string) (start, end int, ok bool) {
	offset, heading := 0, false
	start = -1
	for line := range strings.Lines(text) {
		trimmed := strings.TrimSpace(line)
		switch {
		case !heading:
			heading = strings.HasPrefix(line, "# ")
		case start < 0 && trimmed == "":
		case start < 0 && strings.HasPrefix(trimmed, "#"):
			return 0, 0, false
		case start < 0:
			start = offset
		case trimmed == "" || strings.HasPrefix(trimmed, "#"):
			return start, offset, true
		}
		offset += len(line)
	}
	if start < 0 {
		return 0, 0, false
	}

	return start, offset, true
}

// openingOf is the README's opening paragraph without its line ending, "" where it has none.
func openingOf(text string) string {
	start, end, ok := openingSpan(text)
	if !ok {
		return ""
	}

	return strings.TrimRight(text[start:end], "\n")
}

// readmeOpening is the README's opening as a command found it, before it changed anything:
// the paragraph and the facts of the application then.
type readmeOpening struct {
	// exists reports a README; a command writes none where the application has none.
	exists bool
	// found is the opening paragraph as read, "" where the README has none.
	found string
	// was is what the opening states of the application before the change.
	was openingFacts
}

// readOpening reads the README's opening and the application's facts before a command
// changes anything.
func readOpening(a *app.App) (*readmeOpening, error) {
	data, err := os.ReadFile(a.Abs(readmeFile))
	if errors.Is(err, fs.ErrNotExist) {
		return &readmeOpening{}, nil
	}
	if err != nil {
		return nil, errors.Wrap(err, "os.ReadFile()")
	}

	return &readmeOpening{exists: true, found: openingOf(string(data)), was: openingFactsOf(a)}, nil
}

// retellingOpening runs a command's change between reading the README's opening and
// telling it again for the application the change leaves (readmeOpening.retell).
func retellingOpening(a *app.App, apply func() (*Change, error)) (*Change, error) {
	opening, err := readOpening(a)
	if err != nil {
		return nil, err
	}
	ch, err := apply()
	if err != nil {
		return nil, err
	}
	if _, err := opening.retell(a, ch); err != nil {
		return nil, err
	}

	return ch, nil
}

// toolWrote reports whether the paragraph found is one the tool wrote: its paragraph for
// the application before the change, the starting application's, or one an earlier
// release wrote (impulse new's, and add tenancy's).
func (o *readmeOpening) toolWrote() bool {
	starting := openingFacts{browsers: []string{consoleName}}
	for _, form := range []string{o.was.paragraph(), starting.paragraph(), legacyStartingOpening, o.was.legacyTenancyOpening()} {
		if form != "" && sameWords(o.found, form) {
			return true
		}
	}

	return false
}

// retell writes the opening for the application as the command leaves it, where the
// paragraph the command found is one the tool wrote and does not say it already. An
// opening in the author's words is left as it is, and the tool's paragraph is handed
// over where the command changed what the opening states. It reports whether it wrote the
// opening.
func (o *readmeOpening) retell(a *app.App, ch *Change) (bool, error) {
	if !o.exists {
		return false, nil
	}
	now, err := rediscover(a)
	if err != nil {
		return false, err
	}
	facts := openingFactsOf(now)
	want := facts.paragraph()
	data, mode, err := readFile(a, readmeFile)
	if err != nil {
		return false, err
	}
	text := string(data)
	if sameWords(openingOf(text), want) {
		return false, nil
	}
	if !o.toolWrote() {
		if o.was.paragraph() != want {
			ch.handf(readmeFile, want, "its opening is not the paragraph impulse writes, so it was left as it is: where it no longer says what the application is, say it. The tool's paragraph for the application as it is now:")
		}

		return false, nil
	}
	start, end, ok := openingSpan(text)
	if !ok {
		return false, nil
	}
	edited := text[:start] + want + "\n" + text[end:]
	if err := os.WriteFile(a.Abs(readmeFile), []byte(edited), mode); err != nil {
		return false, errors.Wrap(err, "os.WriteFile()")
	}
	ch.didf("%s: the opening says what the application is now: %s", readmeFile, facts.summary())

	return true, nil
}

// sitesLayout is the Layout section of an application in the sites layout, as the
// promotion writes it: a template over the site that carries the identity tree, with the
// placeholder auth's name standing for the application's.
//
//go:embed readme_sites_layout.md
var sitesLayout string

// sitesLayoutTemplate parses sitesLayout once.
var sitesLayoutTemplate = template.Must(template.New("layout").Parse(sitesLayout))

// layoutHeading starts the README's Layout section.
const layoutHeading = "## Layout\n"

// layoutSpan is where the README's Layout section is: from its heading to the next
// second-level heading or the end. It reports false where the README has none.
func layoutSpan(text string) (start, end int, ok bool) {
	switch {
	case strings.HasPrefix(text, layoutHeading):
		start = 0
	default:
		at := strings.Index(text, "\n"+layoutHeading)
		if at < 0 {
			return 0, 0, false
		}
		start = at + 1
	}
	end = len(text)
	if next := strings.Index(text[start+len(layoutHeading):], "\n## "); next >= 0 {
		end = start + len(layoutHeading) + next + 1
	}

	return start, end, true
}

// startingLayout is the starting application's Layout section as impulse new renders it
// for the auth named: the base skeleton's, its placeholder auth renamed.
func startingLayout(auth string) (string, error) {
	tree, err := skeleton.FS(skeleton.Base)
	if err != nil {
		return "", errors.Wrap(err, "skeleton.FS()")
	}
	data, err := fs.ReadFile(tree, readmeFile)
	if err != nil {
		return "", errors.Wrap(err, "fs.ReadFile()")
	}
	start, end, ok := layoutSpan(string(data))
	if !ok {
		return "", errors.Newf("the base skeleton's %s has no Layout section", readmeFile)
	}

	return names.Rename(string(data[start:end]), skeleton.PlaceholderAuth, auth), nil
}

// promoteReadmeLayout writes the sites layout's Layout section in the README where the
// section is still the one impulse new wrote, which describes the flat layout: each site
// under apps/<site>/, the shared packages at the root, and the identity tree where the
// promotion moved it, under base. A section the author changed is left as it is and the
// sites layout's is handed over.
func (s Site) promoteReadmeLayout(a *app.App, site *app.Site, base string, ch *Change) error {
	data, mode, err := readFile(a, readmeFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	text := string(data)
	start, end, ok := layoutSpan(text)
	if !ok {
		return nil
	}
	auth, found := "", false
	for _, name := range layoutAuths(a, site) {
		starting, err := startingLayout(name)
		if err != nil {
			return err
		}
		if sameWords(text[start:end], starting) {
			auth, found = name, true

			break
		}
	}
	if auth == "" {
		auth = layoutAuths(a, site)[0]
	}
	identity := ""
	if tree := site.Generator.IdentityDir(); tree != "" {
		identity = path.Join(base, tree)
	}
	var b bytes.Buffer
	if err := sitesLayoutTemplate.Execute(&b, struct{ Site, Identity string }{s.Existing, identity}); err != nil {
		return errors.Wrap(err, "template.Template.Execute()")
	}
	section := names.Rename(b.String(), skeleton.PlaceholderAuth, auth)
	if !found {
		ch.handf(readmeFile, section, "its Layout section is not the one impulse new writes, so it was left as it is: where it still describes the one-site layout, the site's packages, main package and browser workspace are under %s now. The sites layout's section, in the tool's words:", path.Join(sitesDir, s.Existing))

		return nil
	}
	if err := os.WriteFile(a.Abs(readmeFile), []byte(text[:start]+section+text[end:]), mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	management := ""
	if identity != "" {
		management = fmt.Sprintf(", and the %s auth's management under %s", auth, identity)
	}
	ch.didf("%s: the Layout section describes the sites layout: each site under %s/<site>/, the shared packages at the root%s", readmeFile, sitesDir, management)

	return nil
}

// layoutAuths are the names the starting application's Layout section may be rendered
// for: the auth of the site's default outlet first, then the application's other auths,
// then the placeholder's.
func layoutAuths(a *app.App, site *app.Site) []string {
	var auths []string
	if site.Default.Auth != nil {
		auths = append(auths, path.Base(site.Default.Auth.ImportPath))
	}
	for i := range a.AuthPackages {
		auths = append(auths, a.AuthPackages[i].Name)
	}

	return append(auths, skeleton.PlaceholderAuth)
}
