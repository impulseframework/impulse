package transition

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/ettle/strcase"
	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/htmledit"
	"github.com/impulseframework/impulse/cmd/impulse/internal/names"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton"
	"github.com/impulseframework/impulse/internal/words"
)

// The browser half of add tenancy: the tenant menus in the menu file, the place outside
// every tenant in the frame's configuration, the routes in the tenant shape, and the
// sign-in page's landing at the root. The tenant pages are the library's, drawn from the
// generated description, and no file is copied for them. The
// reference's record is Tenants; an application whose record is another (Clients,
// ServiceAreas) gets every name the generator derives from the record, and every word
// the screen shows, in its own record's words. The reference's auth is the skeletons'
// placeholder (skeleton.PlaceholderAuth); everything taken from it is written for the
// auth whose people the console's pages are, as impulse new renders a skeleton for an
// auth of another name.

// referenceTable is the tenant record table of the candidates the pages are copied from.
const referenceTable = "Tenants"

// writeBrowser edits the default browser project's menu file and its test, configuration,
// routes and sign-in page.
func (tn Tenancy) writeBrowser(a *app.App, site *app.Site, ch *Change) error {
	source, ok, err := tn.browserSource(a, site.Generator, ch)
	if err != nil || !ok {
		return err
	}
	auth := consoleAuth(a, site, source)
	wroteMenus, err := tn.editMenus(a, source, auth, ch)
	if err != nil {
		return err
	}
	if wroteMenus {
		if err := tn.editMenusSpec(a, source, ch); err != nil {
			return err
		}
	}
	if err := tn.editDialogsSpec(a, source, auth, ch); err != nil {
		return err
	}
	if err := tn.editFrameConfig(a, source, ch); err != nil {
		return err
	}
	if err := tn.editRoutes(a, source, auth, ch); err != nil {
		return err
	}

	return tn.editSignIn(a, source, ch)
}

// browserSource is the source root of the default browser project, the one the
// generated client is written into; false where the application has none.
func (tn Tenancy) browserSource(a *app.App, g *app.Generator, ch *Change) (source string, ok bool, err error) {
	target := defaultTarget(g)
	if target == nil {
		return "", false, nil
	}
	w, found := a.WebAppFor(target.Dir)
	if !found {
		return "", false, nil
	}
	projects, err := a.ReadAngular(w.Dir)
	if err != nil {
		return "", false, err
	}
	rel := strings.TrimPrefix(strings.TrimPrefix(target.Dir, w.Dir), "/")
	project, found := app.ProjectFor(projects, rel)
	if !found || project.SourceRoot == "" {
		ch.skipf("%s/angular.json has no project rooted over %s, so the browser was left as it was: the tenant menus and the tenant segment in the routes", w.Dir, rel)

		return "", false, nil
	}

	return path.Join(w.Dir, project.SourceRoot), true, nil
}

// identityAuthRE reads the auth a menu file or routes file asks the library's pages of.
var identityAuthRE = regexp.MustCompile(`\{ auth: '([A-Za-z0-9]+)', scope: 'global' \}`)

// consoleAuth is the name of the auth whose people the console's pages are: the one its
// routes or its menu file ask the library's pages of, else the one the site signs its
// people in through, else the skeletons' placeholder.
func consoleAuth(a *app.App, site *app.Site, source string) string {
	for _, rel := range []string{appRoutesFile, appMenusFile} {
		data, _, err := readFile(a, path.Join(source, rel))
		if err != nil {
			continue
		}
		if m := identityAuthRE.FindStringSubmatch(string(data)); m != nil {
			return lowerFirst(m[1])
		}
	}
	if site.Default.Auth != nil {
		return authName(a, site.Default.Auth.ImportPath)
	}

	return skeleton.PlaceholderAuth
}

// forAuth is a reference's text written for the auth: its names of the placeholder auth
// (StaffTenantRoles, staffTenantRoles, staff-tenant-roles, auth: 'Staff', the staff's
// accounts) the auth's, as impulse new renders a skeleton for it.
func forAuth(text, auth string) string {
	return names.Rename(text, skeleton.PlaceholderAuth, auth)
}

// withoutDirectory is one stretch of a reference browser file that speaks of a tenant's
// directory, and what stands in its place in an application whose tenants have none.
type withoutDirectory struct {
	rel, has, becomes string
}

// withoutDirectories are the stretches of the reference's browser files that an
// application whose tenants have no directories is written without: the menu that places
// the tenant's Sign-in settings page, and that page's route, each with its name in the
// import of the library's identity pages. The library's tenants page reads the
// description, which names no directory-only field there.
var withoutDirectories = []withoutDirectory{
	{appMenusFile, "import {\n  identityMenuPages,\n  inviteTenantAction,\n  tenantSignInPage,\n  tenantsPage,\n} from '@impulseframework/resource-angular/identity-pages';\n", "import { identityMenuPages, inviteTenantAction, tenantsPage } from '@impulseframework/resource-angular/identity-pages';\n"},
	{appMenusFile, "    {\n      label: 'Tenant',\n      groups: [{ entries: [tenantSignInPage(apiDescriptor, { auth: 'Staff' })] }],\n    },\n", ""},
	{appRoutesFile, "import { identityRoutes, tenantSignInRoute, tenantsRoute } from '@impulseframework/resource-angular/identity-pages';\n", "import { identityRoutes, tenantsRoute } from '@impulseframework/resource-angular/identity-pages';\n"},
	{appRoutesFile, "          // Who may enter the tenant: its declared directories and its directory-only flag.\n          tenantSignInRoute(apiDescriptor, { auth: 'Staff' }),\n", ""},
}

// forTenants is a reference browser file's text as the transition writes it: as it is
// where a tenant can have a directory, and without what speaks of one where no tenant
// has (withoutDirectories). A stretch the reference no longer carries is an error, so a
// change to the reference is met here and not in an application's failing build.
func (tn Tenancy) forTenants(rel, text string) (string, error) {
	if !tn.NoDirectories {
		return text, nil
	}
	for _, cut := range withoutDirectories {
		if cut.rel != rel {
			continue
		}
		if strings.Count(text, cut.has) != 1 {
			return "", errors.Newf("the reference's %s no longer carries %q once, which an application whose tenants have no directories is written without", rel, cut.has)
		}
		text = strings.Replace(text, cut.has, cut.becomes, 1)
	}

	return text, nil
}

// The words for the record: one and many as the screen shows them ("Service area",
// "Service areas"), and in lower case inside a sentence.
func (tn Tenancy) one() string       { return screenWords(tn.Record()) }
func (tn Tenancy) many() string      { return screenWords(tn.Table) }
func (tn Tenancy) oneLower() string  { return words.InWords(tn.Record()) }
func (tn Tenancy) manyLower() string { return words.InWords(tn.Table) }

// screenWords spells a Go name as words with the first one capitalized, as the generator
// spells the tenant word: "ServiceArea" is "Service area". A plural acronym keeps its
// letters: "PilotIDs" is "Pilot IDs".
func screenWords(name string) string {
	spelled := words.InWords(name)
	if spelled == "" {
		return ""
	}

	return strings.ToUpper(spelled[:1]) + spelled[1:]
}

// recordRename is one name or word of the reference's record and the application's.
type recordRename struct {
	re   *regexp.Regexp
	with string
}

// recordRenames are the renames from the reference's record to the application's, in
// order: the quoted words the screen shows, then the names the generator derives from
// the record (its resources, the routes and the route parameter). An entry stands only
// for a name the reference's menus, routes or test of the dialogs carry: a name one of
// them comes to carry gets its entry then, held by a test that reads what the command
// writes.
func (tn Tenancy) recordRenames() []recordRename {
	table := tn.Table
	r, kt := lowerFirst(tn.Record()), strcase.ToKebab(table)
	quoted := func(old, with string) recordRename {
		return recordRename{regexp.MustCompile(regexp.QuoteMeta("'" + old + "'")), "'" + with + "'"}
	}

	return []recordRename{
		quoted("Tenants", tn.many()),
		quoted("Tenant", tn.one()),
		{regexp.MustCompile(`\bTenants\b`), table},
		{regexp.MustCompile(`\btenants/`), kt + "/"},
		{regexp.MustCompile(`\btenantID\b`), r + "ID"},
	}
}

// inRecordWords renames the record of a file written from the reference (the menus, the
// routes, the test of the dialogs) from the reference's to the application's: every name
// the generator derives from the record, and the record's word in the sentences the
// screen shows. Those are a template's and a spec's whole text, and in any other
// TypeScript file the text of its string literals, where a component holds what it says
// from its code (a dialog's words, a message). The library's own words stay: a
// Microsoft Entra tenant and its tenant id are the directory's.
func (tn Tenancy) inRecordWords(rel, text string) string {
	if tn.Table == referenceTable {
		return text
	}
	for _, r := range tn.recordRenames() {
		text = r.re.ReplaceAllString(text, r.with)
	}
	switch {
	case strings.HasSuffix(rel, ".html"), strings.HasSuffix(rel, ".spec.ts"):
		text = tn.proseInRecordWords(text)
	case strings.HasSuffix(rel, ".ts"):
		text = tn.literalsInRecordWords(text)
	}

	return text
}

// proseWord is the record's word in a sentence: tenant, Tenant, tenants, Tenants.
var proseWord = regexp.MustCompile(`\b[Tt]enants?\b`)

// proseInRecordWords renames the record's word in sentences, leaving the word where it is
// a name in code (tenant.value(), app-tenant-sign-in, @tenant) and where it is the
// directory's (a Microsoft Entra tenant, its tenant id).
func (tn Tenancy) proseInRecordWords(text string) string {
	var b strings.Builder
	last := 0
	for _, m := range proseWord.FindAllStringIndex(text, -1) {
		before, after := text[:m[0]], text[m[1]:]
		if strings.HasSuffix(before, "Entra ") || strings.HasPrefix(after, " id") || isCodeName(before, after) {
			continue
		}
		word := text[m[0]:m[1]]
		with := tn.oneLower()
		if strings.HasSuffix(word, "s") {
			with = tn.manyLower()
		}
		if word[0] == 'T' {
			with = strings.ToUpper(with[:1]) + with[1:]
		}
		b.WriteString(text[last:m[0]])
		b.WriteString(with)
		last = m[1]
	}
	b.WriteString(text[last:])

	return b.String()
}

// literalsInRecordWords renames the record's word in the sentences a TypeScript file
// holds in its string literals, quoted or template. Its code, its comments and the
// expressions inside a template literal are left as they are, and a name in code that a
// literal holds (a selector, a path) is left by the rule that leaves one in a template.
func (tn Tenancy) literalsInRecordWords(text string) string {
	var b strings.Builder
	last := 0
	for _, literal := range literalText(text) {
		b.WriteString(text[last:literal.start])
		b.WriteString(tn.proseInRecordWords(text[literal.start:literal.end]))
		last = literal.end
	}
	b.WriteString(text[last:])

	return b.String()
}

// stretch is a part of a source text, from start up to end.
type stretch struct {
	start, end int
}

// literalText lists the text of every string literal of a TypeScript source, in order:
// what is between a quoted literal's quotes, and each part of a template literal outside
// its ${...} expressions. An expression is code, read for the literals inside it, and a
// comment is passed over, so an apostrophe in one opens nothing. A regular expression
// literal is read as code: one that holds a quote would be misread, and the copied
// files hold none.
func literalText(src string) []stretch {
	s := literalScan{src: src}
	s.code(0, false)

	return s.found
}

// literalScan reads a TypeScript source for the text of its string literals.
type literalScan struct {
	src   string
	found []stretch
}

// code reads code from i and answers where it stops: the end of the source, or, in a
// template literal's expression, past the brace that closes it.
func (s *literalScan) code(i int, inExpression bool) int {
	depth := 0
	for i < len(s.src) {
		switch c := s.src[i]; {
		case strings.HasPrefix(s.src[i:], "//"):
			i = s.past(i, "\n")
		case strings.HasPrefix(s.src[i:], "/*"):
			i = s.past(i+2, "*/")
		case c == '\'' || c == '"':
			i = s.quoted(i)
		case c == '`':
			i = s.template(i + 1)
		case c == '}' && inExpression && depth == 0:
			return i + 1
		case c == '{':
			depth++
			i++
		case c == '}':
			depth--
			i++
		default:
			i++
		}
	}

	return i
}

// past answers the place after the next end at or after i, or the end of the source.
func (s *literalScan) past(i int, end string) int {
	at := strings.Index(s.src[i:], end)
	if at < 0 {
		return len(s.src)
	}

	return i + at + len(end)
}

// quoted reads the quoted literal that opens at i, notes its text and answers the place
// after it. A quote left open at the end of its line is no literal.
func (s *literalScan) quoted(i int) int {
	for j := i + 1; j < len(s.src); j++ {
		switch s.src[j] {
		case '\\':
			j++
		case '\n':
			return j
		case s.src[i]:
			s.note(i+1, j)

			return j + 1
		}
	}

	return len(s.src)
}

// template reads a template literal from the place after its opening backtick, notes
// each part of its text, reads each expression as code and answers the place after the
// closing backtick.
func (s *literalScan) template(i int) int {
	start := i
	for j := i; j < len(s.src); {
		switch {
		case s.src[j] == '\\':
			j += 2
		case s.src[j] == '`':
			s.note(start, j)

			return j + 1
		case strings.HasPrefix(s.src[j:], "${"):
			s.note(start, j)
			j = s.code(j+2, true)
			start = j
		default:
			j++
		}
	}

	return len(s.src)
}

// note keeps a literal's text that is not empty.
func (s *literalScan) note(start, end int) {
	if start < end {
		s.found = append(s.found, stretch{start: start, end: end})
	}
}

// isCodeName reports whether the word between before and after is part of a name in
// code rather than a sentence: joined to a dot, a hyphen, an at sign or a slash, or
// followed by a member, a call or a hyphen.
func isCodeName(before, after string) bool {
	for _, joined := range []string{".", "-", "@", "/"} {
		if strings.HasSuffix(before, joined) {
			return true
		}
	}
	if strings.HasPrefix(after, "(") || strings.HasPrefix(after, "-") {
		return true
	}

	return len(after) > 1 && after[0] == '.' && (isLetter(after[1]) || after[1] == '_')
}

// isLetter reports whether the byte is an ASCII letter.
func isLetter(c byte) bool {
	return ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}

// referenceText is a browser file of a candidate's console, by its path under the
// project's source root.
func referenceText(candidate, rel string) (string, error) {
	reference, err := skeleton.FS(candidate)
	if err != nil {
		return "", err
	}
	src, err := fs.ReadFile(reference, "web/console/src/"+rel)
	if err != nil {
		return "", errors.Wrap(err, "fs.ReadFile()")
	}

	return string(src), nil
}

// The anchors the menu edit works from: the menu function's opening and its array, and
// the System menu the record's menu and the record's own menu go ahead of and the
// tenant's side goes into. The Feature flags page the System menu places needs no edit:
// its address has no tenant in it, which makes it a page of the place outside every tenant
// once there are tenants.
var (
	menuFunctionRE  = regexp.MustCompile(`export function appMenus\(\): Menu\[\] \{`)
	menuReturnRE    = regexp.MustCompile(`\n(\s*)return \[\n`)
	importStatement = regexp.MustCompile(`(?m)^import [^;]*;\n`)
)

// The reference's System menu as its menu file opens it, the line that closes a menu of
// its array, and the statements that spread the two sides of its auth in its System
// menu: the whole application's, and the tenant's after it.
const (
	referenceSystemOpening = "    {\n      label: 'System',"
	referenceMenuClosing   = "    },"
	referenceGlobalSide    = "...identityMenuPages(apiDescriptor, resourceMeta, { auth: 'Staff', scope: 'global' })"
	referenceTenantSide    = "...identityMenuPages(apiDescriptor, resourceMeta, { auth: 'Staff', scope: 'domain' })"
)

// editMenus writes the tenant menus into the menu file, as the reference's menu file has
// them, with the imports they need: the record's menu (All) and, where a tenant can have a
// directory, the record's own menu (Sign-in settings) ahead of its other menus, and the
// tenant's side of the auth's people in the System menu, after the whole application's,
// each showing in its place only. Staff bring a tenant in from the record's list, which
// lists the invitations still waiting above the tenants. It reports whether it wrote them.
func (tn Tenancy) editMenus(a *app.App, source, auth string, ch *Change) (bool, error) {
	rel := path.Join(source, appMenusFile)
	data, mode, err := readFile(a, rel)
	if errors.Is(err, os.ErrNotExist) {
		ch.skipf("%s does not exist, so the tenant menus were not written: %s", rel, tn.tenantMenusNamed())

		return false, nil
	}
	if err != nil {
		return false, err
	}
	text := string(data)
	if strings.Contains(text, "tenantSignInPage") {
		ch.skipf("%s places the %s's sign-in page already, so the tenant menus were left as they are", rel, tn.oneLower())

		return false, nil
	}
	if tn.NoDirectories && strings.Contains(text, "tenantsPage(") {
		ch.skipf("%s places the All %s page already, so the tenant menus were left as they are", rel, tn.manyLower())

		return false, nil
	}
	opening := menuFunctionRE.FindStringIndex(text)
	if opening == nil {
		return false, tn.handMenus(rel, auth, ch)
	}
	body := text[opening[1]:]
	first, closing, ok := menuArray(body)
	if !ok {
		return false, tn.handMenus(rel, auth, ch)
	}
	globalEnd, indent, ok := spreadStatement(body, first, closing, forAuth(referenceGlobalSide, auth))
	if !ok {
		return false, tn.handMenus(rel, auth, ch)
	}
	ref, err := tn.referenceMenus(indent)
	if err != nil {
		return false, err
	}
	inWords := func(menus string) string {
		return tn.inRecordWords(appMenusFile, forAuth(menus, auth))
	}

	edited := text[:opening[1]] + body[:first] + inWords(ref.ahead) + body[first:globalEnd] + inWords(ref.side) + body[globalEnd:]
	edited = addImports(edited, importStatement.FindAllString(inWords(ref.text), -1))
	if err := os.WriteFile(a.Abs(rel), []byte(edited), mode); err != nil {
		return false, errors.Wrap(err, "os.WriteFile()")
	}
	if tn.NoDirectories {
		ch.didf("%s: the tenant menus, as the reference's: %s (All %s, in the place outside every %s) ahead of the others and the %s's side of the auth's people in the System menu, after the whole application's, each showing in its place only, and no menu for Sign-in settings, since no %s has a directory to set there; Feature flags, whose address has no %s in it, is a page of the place outside every one", rel, tn.many(), tn.manyLower(), tn.oneLower(), tn.oneLower(), tn.oneLower(), tn.oneLower())

		return true, nil
	}
	ch.didf("%s: the tenant menus, as the reference's: %s (All %s, in the place outside every %s) and %s (Sign-in settings) ahead of the others, and the %s's side of the auth's people in the System menu, after the whole application's, each showing in its place only; Feature flags, whose address has no %s in it, is a page of the place outside every one", rel, tn.many(), tn.manyLower(), tn.oneLower(), tn.one(), tn.oneLower(), tn.oneLower())

	return true, nil
}

// handMenus hands the tenant menus to the agent where the menu file is not laid out as the
// skeleton's: the three blocks the edit would have written, at the indentation the base
// skeleton's own menu file gives.
func (tn Tenancy) handMenus(rel, auth string, ch *Change) error {
	indent, err := baseMenuIndent()
	if err != nil {
		return err
	}
	ref, err := tn.referenceMenus(indent)
	if err != nil {
		return err
	}
	inWords := func(menus string) string {
		return tn.inRecordWords(appMenusFile, forAuth(menus, auth))
	}
	text := "First in the array:\n" + strings.Trim(inWords(ref.ahead), "\n") +
		"\n\nAfter the whole application's side:\n" + strings.Trim(inWords(ref.side), "\n") +
		"\n\nImports:\n" + strings.Join(trimmedLines(importStatement.FindAllString(inWords(ref.text), -1)), "\n")
	ch.handf(rel, text, "put the tenant menus into the array `appMenus()` returns, as the reference's menu file does: %s. The first block below goes first in the array; the second goes directly after the spread of `identityMenuPages(apiDescriptor, resourceMeta, { auth: '%s', scope: 'global' })` among the System menu's entries; the third is the import statements they need: add a name to the statement the file already has for the same module, and a statement it lacks after its last import.", tn.tenantMenusNamed(), names.Pascal(auth))

	return nil
}

// trimmedLines is each statement without the line endings it ends with.
func trimmedLines(statements []string) []string {
	trimmed := make([]string, 0, len(statements))
	for _, statement := range statements {
		trimmed = append(trimmed, strings.TrimRight(statement, "\n"))
	}

	return trimmed
}

// baseMenuIndent is the indentation of the line that spreads the whole application's side
// of the auth's pages in the base skeleton's own menu file.
func baseMenuIndent() (string, error) {
	text, err := referenceText(skeleton.Base, appMenusFile)
	if err != nil {
		return "", err
	}
	opening := menuFunctionRE.FindStringIndex(text)
	if opening == nil {
		return "", errors.Newf("the %s skeleton's %s declares no menus", skeleton.Base, appMenusFile)
	}
	body := text[opening[1]:]
	first, closing, ok := menuArray(body)
	if !ok {
		return "", errors.Newf("the %s skeleton's %s returns no array", skeleton.Base, appMenusFile)
	}
	_, indent, ok := spreadStatement(body, first, closing, referenceGlobalSide)
	if !ok {
		return "", errors.Newf("the %s skeleton's %s spreads no side of the %s auth's pages", skeleton.Base, appMenusFile, skeleton.PlaceholderAuth)
	}

	return indent, nil
}

// tenantMenusNamed names the tenant menus the menu file takes and where each goes, for a
// line that says they were not written.
func (tn Tenancy) tenantMenusNamed() string {
	if tn.NoDirectories {
		return fmt.Sprintf("the %s menu (All %s) ahead of the others and the %s's side of the auth's people in the System menu", tn.many(), tn.manyLower(), tn.oneLower())
	}

	return fmt.Sprintf("the %s menu (All %s) and %s (Sign-in settings) ahead of the others, and the %s's side of the auth's people in the System menu", tn.many(), tn.manyLower(), tn.one(), tn.oneLower())
}

// menuArray finds the array literal a menu function returns: where its first menu starts,
// the line after `return [`, and where the line that closes it starts, the first line
// after that which reads `];` at the indentation of the return line. False where there
// is no such line. Both are found by lines and indentation, not by reading brackets: the
// menu file's comments hold apostrophes, which tsClose reads as the start of a string.
func menuArray(text string) (first, closing int, ok bool) {
	ret := menuReturnRE.FindStringSubmatchIndex(text)
	if ret == nil {
		return 0, 0, false
	}
	indent := text[ret[2]:ret[3]]
	indent = indent[strings.LastIndexByte(indent, '\n')+1:]
	if at, found := lineAfter(text, ret[1], indent+"];"); found {
		return ret[1], at, true
	}

	return 0, 0, false
}

// lineAfter returns where the first line from offset from on that reads line starts.
func lineAfter(text string, from int, line string) (int, bool) {
	for at := from; at < len(text); {
		next := strings.IndexByte(text[at:], '\n')
		if next < 0 {
			return at, text[at:] == line
		}
		if text[at:at+next] == line {
			return at, true
		}
		at += next + 1
	}

	return 0, false
}

// spreadStatement finds the statement that spreads a side of an auth's pages among a
// menu's entries in the array from first to closing: where the line that holds it ends,
// and the indentation of that line. False where the array holds no such call, or holds it
// other than as a statement that starts a line.
func spreadStatement(text string, first, closing int, call string) (end int, indent string, ok bool) {
	at := strings.Index(text[first:closing], call)
	if at < 0 {
		return 0, "", false
	}
	at += first
	if _, end, ok = tsStatement(text, at, at+strings.IndexByte(call, '(')); !ok {
		return 0, "", false
	}
	lineStart := strings.LastIndexByte(text[:at], '\n') + 1

	return end, text[lineStart:at], true
}

// appMenusSpecFile is the menu file's test, beside it under a project's source root.
const appMenusSpecFile = "app/app.menus.spec.ts"

// unplacedTestName names the menu file's test of a page the routes carry and no menu
// places, and unplacedTestOpening is its first line, which the base skeleton's spec and
// the reference's both hold.
const (
	unplacedTestName    = "names a page the routes carry and no menu places"
	unplacedTestOpening = "  it('" + unplacedTestName + "', () => {\n"
)

// unplacedTestRE reads that test: from its first line through the first line after it
// that closes a test of the spec's describe.
var unplacedTestRE = regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(unplacedTestOpening) + `(?:.*\n)*?  \}\);\n`)

// unplacedTest is the reference spec's test of a page the routes carry and no menu
// places. A reference without it is an error, so a change to the reference is met here
// and not in an application's failing browser tests.
func unplacedTest(reference string) (string, error) {
	test := unplacedTestRE.FindString(reference)
	if test == "" {
		return "", errors.Newf("the reference's %s has no test named %q", appMenusSpecFile, unplacedTestName)
	}

	return test, nil
}

// withoutUnplacedTest returns a spec of the menu file without its test of a page the
// routes carry and no menu places, and the blank line directly before it, and whether it
// held one. That test names the pages a menu placed, so it goes from a project the pages of
// an auth's management were taken out of. A spec with no such test comes back as it was.
func withoutUnplacedTest(text string) (edited string, held bool) {
	at := unplacedTestRE.FindStringIndex(text)
	if at == nil {
		return text, false
	}
	start := at[0]
	if strings.HasSuffix(text[:start], "\n\n") {
		start--
	}

	return text[:start] + text[at[1]:], true
}

// handUnplacedTest hands the taking out of the menu file's test of a page the routes carry
// and no menu places where the spec holds its name and withoutUnplacedTest found no test
// laid out as the skeleton writes it. A spec that does not name it is left without a word.
func handUnplacedTest(rel, text string, ch *Change) {
	if !strings.Contains(text, unplacedTestName) {
		return
	}
	ch.handf(rel, "", "its test named '%s' is not laid out as the skeleton writes it, so it was left: take it out, since the routes carry no such page now.", unplacedTestName)
}

// editMenusSpec writes the menu file's test of a page the routes carry and no menu places
// again as the reference's, in the record's words, once the tenant menus are written. The
// base skeleton's test takes the System menu away and lists the pages left, and with the
// tenant's side in the System menu that list is wrong; the reference's takes the record's
// menu away and expects All, with or without tenant directories. A spec without that
// test, one whose test is the reference's already and an application with no spec are
// left without a word.
func (tn Tenancy) editMenusSpec(a *app.App, source string, ch *Change) error {
	rel := path.Join(source, appMenusSpecFile)
	data, mode, err := readFile(a, rel)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	text := string(data)
	reference, err := referenceText(tenancyAdminCandidate, appMenusSpecFile)
	if err != nil {
		return err
	}
	test, err := unplacedTest(reference)
	if err != nil {
		return err
	}
	test = tn.inRecordWords(appMenusSpecFile, test)
	held := unplacedTestRE.FindStringIndex(text)
	if held == nil {
		if strings.Contains(text, unplacedTestName) {
			ch.handf(rel, test, "its test named '%s' is not laid out as the skeleton writes it, so it was left as it is: make it this one, which takes the %s menu away and expects All %s.", unplacedTestName, tn.many(), tn.manyLower())
		}

		return nil
	}
	if text[held[0]:held[1]] == test {
		return nil
	}
	if err := os.WriteFile(a.Abs(rel), []byte(text[:held[0]]+test+text[held[1]:]), mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	ch.didf("%s: its test of a page the routes carry and no menu places written again as the reference's, which takes the %s menu away and expects All %s: the base skeleton's takes the System menu away, which now places the %s's pages too", rel, tn.many(), tn.manyLower(), tn.oneLower())

	return nil
}

// appDialogsSpecFile is the test of the dialogs the library draws for the generated
// methods, under a project's source root.
const appDialogsSpecFile = "app/app.dialogs.spec.ts"

// editDialogsSpec writes the test of the dialogs again as the tenanted skeleton's where
// it is as the base skeleton rendered it, for the auth, as editRoutes writes the routes.
// The base's test expects the dialog that invites a person to ask for no place, and once
// there are tenants that dialog asks for the tenant; the tenanted skeleton's test has no
// test of that dialog. A test edited since is left, and the brief says what it must
// expect; an application with no such test, or with the tenanted skeleton's already, is
// left without a word.
func (tn Tenancy) editDialogsSpec(a *app.App, source, auth string, ch *Change) error {
	rel := path.Join(source, appDialogsSpecFile)
	data, mode, err := readFile(a, rel)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	text := string(data)
	reference, err := referenceText(TenancyReferenceCandidate, appDialogsSpecFile)
	if err != nil {
		return err
	}
	if reference, err = tn.forTenants(appDialogsSpecFile, reference); err != nil {
		return err
	}
	reference = tn.inRecordWords(appDialogsSpecFile, forAuth(reference, auth))
	if text == reference {
		return nil
	}
	base, err := referenceText(skeleton.Base, appDialogsSpecFile)
	if err != nil {
		return err
	}
	if text != forAuth(base, auth) {
		ch.skipf("%s was edited since the skeleton rendered it, so it was left as it is: the dialog that invites a person now asks for the %s, so a test that expects it to ask for no place, as the base skeleton's does, fails until it expects the %[2]s or is taken out", rel, tn.oneLower())

		return nil
	}
	if err := os.WriteFile(a.Abs(rel), []byte(reference), mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	ch.didf("%s: written again as the tenanted skeleton's, which has no test of the dialog that invites a person: the base skeleton's test expects that dialog to ask for no place, and with %s it asks for the %s", rel, tn.manyLower(), tn.oneLower())

	return nil
}

// menuParts is the reference's menu file as the transition writes it (forTenants), with
// the two parts the menu edit takes from it: the menus ahead of its System menu and the
// tenant's side in it.
type menuParts struct {
	text, ahead, side string
}

// referenceMenus reads the reference's menu file and the two parts the menu edit takes
// from it, the tenant's side indented as indent.
func (tn Tenancy) referenceMenus(indent string) (menuParts, error) {
	text, err := referenceText(tenancyAdminCandidate, appMenusFile)
	if err != nil {
		return menuParts{}, err
	}
	if text, err = tn.forTenants(appMenusFile, text); err != nil {
		return menuParts{}, err
	}
	ahead, err := tenantMenus(text)
	if err != nil {
		return menuParts{}, err
	}
	side, err := tenantSide(text, indent)
	if err != nil {
		return menuParts{}, err
	}

	return menuParts{text: text, ahead: ahead, side: side}, nil
}

// tenantMenus is the reference's menus ahead of its System menu: the record's menu and,
// unless forTenants cut it, the record's own menu.
func tenantMenus(reference string) (string, error) {
	ret := menuReturnRE.FindStringIndex(reference)
	system := strings.Index(reference, referenceSystemOpening)
	if len(ret) < 2 || system < ret[1] {
		return "", errors.New("the reference's menu file has no tenant menus ahead of its System menu")
	}

	return reference[ret[1]:system], nil
}

// tenantSide is the reference's statement that spreads the tenant's side of its auth in
// its System menu, with the comment lines directly over it, each line indented as indent
// in place of the reference's own indentation.
func tenantSide(reference, indent string) (string, error) {
	system, systemEnd, ok := referenceSystem(reference)
	at := strings.Index(reference, referenceTenantSide)
	if !ok || at < system || at > systemEnd {
		return "", errors.Newf("the reference's menu file has no %s in its System menu", referenceTenantSide)
	}
	start, end, ok := tsStatement(reference, at, at+strings.IndexByte(referenceTenantSide, '('))
	if !ok {
		return "", errors.Newf("the reference's menu file has no %s on a line of its own", referenceTenantSide)
	}
	own := reference[strings.LastIndexByte(reference[:at], '\n')+1 : at]
	var b strings.Builder
	for _, line := range strings.SplitAfter(reference[start:end], "\n") {
		if line != "" {
			b.WriteString(indent + strings.TrimPrefix(line, own))
		}
	}

	return b.String(), nil
}

// referenceSystem returns where the reference's System menu starts and where the line
// after the one that closes it starts. False where it has none, or none closed ahead of
// the line that closes its array.
func referenceSystem(reference string) (start, end int, ok bool) {
	start = strings.Index(reference, referenceSystemOpening)
	_, closing, arrayOK := menuArray(reference)
	if start < 0 || !arrayOK || start > closing {
		return 0, 0, false
	}
	at, found := lineAfter(reference, start+len(referenceSystemOpening), referenceMenuClosing)
	if !found || at > closing {
		return 0, 0, false
	}

	return start, at + len(referenceMenuClosing) + 1, true
}

// addImports adds each import statement the file lacks. One that imports names from a
// module the file imports names from already adds the names it lacks to that statement,
// so the file keeps one import statement a module; any other goes after the file's last
// import statement.
func addImports(text string, imports []string) string {
	var missing strings.Builder
	for _, statement := range imports {
		if strings.Contains(text, statement) {
			continue
		}
		if merged, ok := mergeImport(text, statement); ok {
			text = merged

			continue
		}
		missing.WriteString(statement)
	}
	if missing.Len() == 0 {
		return text
	}
	all := importStatement.FindAllStringIndex(text, -1)
	if all == nil {
		return missing.String() + text
	}
	end := all[len(all)-1][1]

	return text[:end] + missing.String() + text[end:]
}

// namedImportRE reads an import statement of names, on one line or a name a line: the
// names between its braces and the module they come from.
var namedImportRE = regexp.MustCompile(`^import \{([^}]*)\} from '([^']+)';\n$`)

// skeletonPrintWidth is the line width the skeletons' prettier configuration sets.
const skeletonPrintWidth = 120

// mergeImport adds the names statement imports to the file's import statement of the
// same module, after the names it holds; false where the file imports no names from
// that module.
func mergeImport(text, statement string) (string, bool) {
	adding := namedImportRE.FindStringSubmatch(statement)
	if adding == nil {
		return text, false
	}
	for _, at := range importStatement.FindAllStringIndex(text, -1) {
		held := namedImportRE.FindStringSubmatch(text[at[0]:at[1]])
		if len(held) < 3 || held[2] != adding[2] {
			continue
		}
		joined := importNames(held[1])
		for _, name := range importNames(adding[1]) {
			if !slices.Contains(joined, name) {
				joined = append(joined, name)
			}
		}

		return text[:at[0]] + importOf(joined, adding[2]) + text[at[1]:], true
	}

	return text, false
}

// importNames are the names of an import statement's braces, in order.
func importNames(list string) []string {
	var found []string
	for _, name := range strings.Split(list, ",") {
		if name = strings.TrimSpace(name); name != "" {
			found = append(found, name)
		}
	}

	return found
}

// importOf is the import statement of the names from the module as prettier writes it
// at the skeletons' width: on one line where it fits, else a name a line.
func importOf(imported []string, module string) string {
	line := fmt.Sprintf("import { %s } from '%s';", strings.Join(imported, ", "), module)
	if len(line) <= skeletonPrintWidth {
		return line + "\n"
	}

	return fmt.Sprintf("import {\n  %s,\n} from '%s';\n", strings.Join(imported, ",\n  "), module)
}

// The frame's configuration as an untenanted skeleton renders it: one place, so no
// outside, and the sentence saying so. The name is the brand file's (brandName) or a
// quoted string, and is written back as it was read.
var (
	frameOneLineRE  = regexp.MustCompile(`provideFrame\(\{ name: ('[^']*'|\w+), home: '([^']*)', menus: (\w+) \}\)`)
	frameMenusKeyRE = regexp.MustCompile(`(?m)^(\s*)menus: \w+,?\n`)
)

// untenantedSentence is the base skeleton's sentence about the frame's one place, and
// tenantedSentence the reference's about the places a tenanted application has.
const (
	untenantedSentence = `the application's name,
    // the menus of the menu file (app.menus.ts), Help, and the person's own menu. The
    // application has no tenants, so there is one place and no switcher.`
	tenantedSentence = `the application's name,
    // the place the page is in with the way to another (the place outside every tenant,
    // Configuration, and each tenant by name), the menus of the menu file (app.menus.ts),
    // Help, and the person's own menu. The tenant the URL names is the tenant the library's
    // pages work in (the frame provides RESOURCE_DOMAIN from it): a tenant's people ask that
    // tenant's digest and bind their requests to it.`
)

// editFrameConfig names the place outside every tenant in the frame's configuration,
// Configuration with a gear as the skeletons call it, where it names none.
func (tn Tenancy) editFrameConfig(a *app.App, source string, ch *Change) error {
	rel := path.Join(source, appConfigFile)
	data, mode, err := readFile(a, rel)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	text := string(data)
	if !strings.Contains(text, "provideFrame(") || strings.Contains(text, "outside:") {
		return nil
	}
	edited := frameOneLineRE.ReplaceAllString(text, "provideFrame({\n      name: ${1},\n      home: '${2}',\n      outside: { label: 'Configuration', icon: 'settings' },\n      menus: ${3},\n    })")
	if edited == text {
		edited = frameMenusKeyRE.ReplaceAllString(text, "${1}outside: { label: 'Configuration', icon: 'settings' },\n$0")
	}
	if edited == text {
		ch.handf(rel, "", "provideFrame names no menus key to put the place outside every %s beside, so it was not named; add outside: { label: 'Configuration', icon: 'settings' } to it", tn.oneLower())

		return nil
	}
	if !strings.Contains(edited, untenantedSentence) {
		ch.handf(rel, tenantedSentence, "the comment over `provideFrame(...)` is not the skeleton's, so it was left as it is: where it still says the application has no tenants, so there is one place and no switcher, say what holds now. The skeleton's words for its ending:")
	}
	edited = strings.Replace(edited, untenantedSentence, tenantedSentence, 1)
	if err := os.WriteFile(a.Abs(rel), []byte(edited), mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	ch.didf("%s: the frame names the place outside every %s, Configuration with a gear, as the skeletons do; the place switcher shows itself once the session has %s", rel, tn.oneLower(), tn.manyLower())

	return nil
}

// selfServiceSentence is the reference's sentence for a person with no place, whose
// record its own people create; outsideOnlySentence the one for a record an
// administrator alone creates, as the record add tenancy writes.
const (
	selfServiceSentence = "dashboard offers them their own tenant."
	outsideOnlySentence = "dashboard says they hold nothing."
)

// editRoutes writes the routes in the tenant shape where they are as the base skeleton
// rendered them: the home guard at the root, the refusal page, the place outside every
// tenant ahead of the tenant segment (so the record's own page is reached), and the
// segment with its guard, as the reference's routes are, for the auth. Routes edited
// since are left, and the brief says what to change.
func (tn Tenancy) editRoutes(a *app.App, source, auth string, ch *Change) error {
	rel := path.Join(source, appRoutesFile)
	data, mode, err := readFile(a, rel)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	text := string(data)
	base, err := referenceText(skeleton.Base, appRoutesFile)
	if err != nil {
		return err
	}
	if text != forAuth(base, auth) {
		ch.skipf("%s was edited since the skeleton rendered it, so it was left as it is: put the routes in the tenant shape, as the brief says", rel)

		return nil
	}
	reference, err := referenceText(TenancyReferenceCandidate, appRoutesFile)
	if err != nil {
		return err
	}
	if !strings.Contains(reference, selfServiceSentence) {
		return errors.Newf("the reference's routes no longer say %q", selfServiceSentence)
	}
	if reference, err = tn.forTenants(appRoutesFile, reference); err != nil {
		return err
	}
	reference = forAuth(strings.Replace(reference, selfServiceSentence, outsideOnlySentence, 1), auth)
	if err := os.WriteFile(a.Abs(rel), []byte(tn.inRecordWords(appRoutesFile, reference)), mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	signInSettings := ", Sign-in settings"
	if tn.NoDirectories {
		signInSettings = ""
	}
	ch.didf("%s: the routes in the tenant shape, as the reference's: the home guard at the root, the refusal page, the place outside every %s (the dashboard, All %s, the %s auth's people across the application and the library's pages) ahead of the %s segment (%s, the generated DomainRoutePath) with its guard (the dashboard, the %s's people%s and the library's pages)", rel, tn.oneLower(), tn.manyLower(), auth, tn.oneLower(), tn.Segment()+"/:"+lowerFirst(tn.Record())+"ID", tn.oneLower(), signInSettings)

	return nil
}

// loginPageFile is the application's sign-in page, where the skeletons render it.
const loginPageFile = "app/components/login/login.component.html"

// loginMethodsTag is the library's sign-in component on a sign-in page.
const loginMethodsTag = "impulse-login-methods"

// rootLanding is what a sign-in page is told to do where add tenancy leaves it as it is.
const rootLanding = `have a sign-in arrive at the root (home="/" on impulse-login-methods), where the home guard sends the person to the place they last worked in`

// editSignIn has a sign-in arrive at the root where the application's sign-in page hands
// the sign-in component the landing the base skeleton rendered, the dashboard. With
// tenants the dashboard at the root is a page of the place outside every tenant, so
// everyone who holds something there would land on it, wherever they last worked; at the
// root the home guard the routes put there sends each person to the place they last
// worked in. The component's landing is set to the root, as the reference's page has it. A page that
// arrives at the root already is left without a word; one that names another landing, or
// draws no sign-in component, is left and told what to change.
func (tn Tenancy) editSignIn(a *app.App, source string, ch *Change) error {
	rel := path.Join(source, loginPageFile)
	data, mode, err := readFile(a, rel)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	rendered, err := signInComponent(skeleton.Base)
	if err != nil {
		return err
	}
	doc := htmledit.Parse(data)
	component := loginMethods(doc)
	if component == nil {
		ch.skipf("%s draws no impulse-login-methods, so it was left as it is: %s", rel, rootLanding)

		return nil
	}
	i := slices.IndexFunc(component.Attrs, func(attr htmledit.Attr) bool { return attr.Name == "home" || attr.Name == "[home]" })
	if i < 0 || component.Attrs[i].Value == "/" {
		return nil
	}
	home := &component.Attrs[i]
	if component.Raw() != rendered {
		ch.skipf("%s hands the sign-in component another landing than the skeleton rendered (%s), so it was left as it is: %s", rel, home.Name+`="`+home.Value+`"`, rootLanding)

		return nil
	}
	if err := os.WriteFile(a.Abs(rel), doc.Apply(htmledit.SetAttr(component, home, "/")), mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	ch.didf("%s: a sign-in arrives at the root (home=\"/\"), where the home guard sends the person to the place they last worked in; the dashboard it named is now a page of the place outside every %s", rel, tn.oneLower())

	return nil
}

// signInComponent is the sign-in component as a candidate's sign-in page draws it.
func signInComponent(candidate string) (string, error) {
	page, err := referenceText(candidate, loginPageFile)
	if err != nil {
		return "", err
	}
	component := loginMethods(htmledit.Parse([]byte(page)))
	if component == nil {
		return "", errors.Newf("the %s skeleton's sign-in page (%s) draws no impulse-login-methods", candidate, loginPageFile)
	}

	return component.Raw(), nil
}

// loginMethods is a page's first impulse-login-methods start tag, nil where it draws none.
func loginMethods(doc *htmledit.Doc) *htmledit.Token {
	for _, t := range doc.Tokens() {
		if (t.Kind == htmledit.Start || t.Kind == htmledit.SelfClosing) && t.Name == loginMethodsTag {
			return t
		}
	}

	return nil
}
