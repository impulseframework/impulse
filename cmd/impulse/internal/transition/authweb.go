package transition

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"

	"github.com/go-playground/errors/v5"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/names"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton"
)

// appConfigFile is the application configuration of a browser project, relative to its
// source root. Three files of a browser application are bound to an auth: this one, whose
// HttpClient names the auth's XSRF cookie, the routes (appRoutesFile), which ask the
// library for the pages of the auth's generated management by the auth's name
// (identityRoutes with auth: '<Auth>'), and the menu file (appMenusFile), which places
// the same pages (identityMenuPages with the same auth).
const appConfigFile = "app/app.config.ts"

// baseSourceRoot is the console project's source root inside the base candidate, where
// the templates of the bound files are read from.
const baseSourceRoot = "web/console/src"

// xsrfCookieRE finds the auth whose XSRF cookie an application configuration names.
var xsrfCookieRE = regexp.MustCompile(`cookieName:\s*'([a-z][a-z0-9]*)-xsrf'`)

// webOutcome is what rebinding one browser file did.
type webOutcome int

const (
	// webAbsent is a file the project does not have.
	webAbsent webOutcome = iota
	// webUntouched is a file naming nothing of the auth it was bound to.
	webUntouched
	// webRendered is a file written again from the skeleton's template for the new auth,
	// since it was the template as rendered for the auth it was bound to.
	webRendered
	// webRewritten is a file edited since the skeleton rendered it, rewritten in place.
	webRewritten
)

// rebindWeb binds the browser application the outlet serves to the new auth, in either
// layout: an outlet's browser application is bound to the auth it was written for (the
// console's in a site's first project), so its HttpClient echoes that auth's XSRF
// cookie, and its routes
// may ask the library for the pages of that auth's management, which the API description
// no longer carries once the outlet names another auth (the library refuses the request
// when the application loads, which no build sees). managed says whether the outlet's
// program generates the new auth's management: where it does the routes name the new
// auth, and where it does not the pages are taken out. A file the skeleton rendered and
// nobody edited is rendered again from the template for the new auth; a file edited since
// is rewritten in place, but for the test of the dialogs, which is left with a skipped
// line (rebindDialogsSpec).
func (au Auth) rebindWeb(a *app.App, choice *OutletChoice, src *authSource, managed bool, ch *Change) error {
	for _, t := range outletTargets(choice.Site.Generator, &choice.Outlet) {
		source, ok, err := projectSource(a, t)
		if err != nil {
			return err
		}
		if !ok {
			continue // outlet-wired reports a target outside a browser project
		}
		base := au.webBaseAuth(a, choice, source, src)
		if base == au.Name {
			continue
		}
		if err := au.rebindProject(a, source, base, managed, ch); err != nil {
			return err
		}
	}

	return nil
}

// outletTargets lists the GenerateTypescript targets addressed to the outlet: those
// naming it with ForOutlet, or those naming no outlet for the default.
func outletTargets(g *app.Generator, o *app.Outlet) []app.TSTarget {
	var targets []app.TSTarget
	for _, t := range g.TypescriptTargets() {
		if (o.Name == app.DefaultOutletName && t.Outlet == "") || t.Outlet == o.Name {
			targets = append(targets, t)
		}
	}

	return targets
}

// projectSource finds the source root of the browser project receiving a generated
// client, root-relative, or false when no browser project holds the target.
func projectSource(a *app.App, t app.TSTarget) (source string, found bool, err error) {
	w, ok := a.WebAppFor(t.Dir)
	if !ok {
		return "", false, nil
	}
	projects, err := a.ReadAngular(w.Dir)
	if err != nil {
		return "", false, err
	}
	rel := strings.TrimPrefix(strings.TrimPrefix(t.Dir, w.Dir), "/")
	project, ok := app.ProjectFor(projects, rel)
	if !ok {
		return "", false, nil
	}
	source = project.SourceRoot
	if source == "" {
		source = path.Join(project.Root, "src")
	}

	return path.Join(w.Dir, source), true, nil
}

// webBaseAuth is the auth the project's files are bound to before the change: the auth
// the outlet declared, else the one whose XSRF cookie the application configuration
// names (under a hand-written router the declaration carries none), else the source auth.
func (au Auth) webBaseAuth(a *app.App, choice *OutletChoice, source string, src *authSource) string {
	if choice.Outlet.Auth != nil {
		return authName(a, choice.Outlet.Auth.ImportPath)
	}
	if data, _, err := readFile(a, path.Join(source, appConfigFile)); err == nil {
		if m := xsrfCookieRE.FindSubmatch(data); m != nil {
			return string(m[1])
		}
	}

	return src.Name
}

// rebindProject rebinds one project's files from the base auth to the new one: the
// routes and the menu file, whose requests for the pages of an auth's management name the
// auth, or are taken out with the test of the menu file that expected them
// (dropUnplacedTest), the test of the dialogs, whose test of the dialog that invites a
// person asks for those pages too (rebindDialogsSpec), and the application configuration's
// XSRF lines alone, since the rest of that file is the application's own providers.
func (au Auth) rebindProject(a *app.App, source, base string, managed bool, ch *Change) error {
	if err := au.rebindPagesAndTests(a, source, base, managed, ch); err != nil {
		return err
	}

	// The configuration carries the application's name (the frame's), so it is never the
	// skeleton's template byte for byte: its XSRF lines are rewritten in place.
	configRel := path.Join(source, appConfigFile)
	outcome, err := rewriteFile(a, configRel, base, au.Name, xsrfRewrite)
	if err != nil {
		return err
	}
	au.reportAppConfig(configRel, base, outcome, ch)

	return nil
}

// rebindPagesAndTests rebinds a project's routes, its menu file and their tests from the
// base auth to the new one, as rebindProject does, and leaves its application
// configuration as it is. impulse add outlet calls it, with the auth as its own base, for
// a project it wrote from the skeleton for a program that generates no management of the
// auth.
func (au Auth) rebindPagesAndTests(a *app.App, source, base string, managed bool, ch *Change) error {
	templates, err := skeleton.FS(skeleton.Base)
	if err != nil {
		return err
	}
	rewritten := false
	for _, bound := range pagesFiles {
		rel := path.Join(source, bound.file)
		outcome, drop, err := au.rebindPages(a, templates, rel, bound.file, base, managed)
		if err != nil {
			return err
		}
		au.reportPages(rel, bound.call, base, outcome, drop, managed, ch)
		if outcome == webRewritten {
			rewritten = true
		}
	}
	// Where the pages are renamed, the test of the menu file expects the same pages.
	if !managed && rewritten {
		if err := au.dropUnplacedTest(a, source, base, ch); err != nil {
			return err
		}
	}
	// Where the auth's roles are a directory's, the generator builds it no page for what
	// the directory decides, and the test of the menu file expects the pages the routes
	// carry, as a Directory roles start's does.
	if managed && au.rolesSynced() {
		if err := (&DirectoryStart{Auth: au.Name}).editMenuSpec(a, ch, path.Join(source, appMenusSpecFile)); err != nil {
			return err
		}
	}

	return au.rebindDialogsSpec(a, templates, source, base, managed, ch)
}

// dropUnplacedTest takes out of a project's test of its menu file the test of a page the
// routes carry and no menu places, once the pages of the base auth's management were taken
// out of the routes or the menu file: it expected them. A project with no such spec or no
// such test in it is left without a word.
func (au Auth) dropUnplacedTest(a *app.App, source, base string, ch *Change) error {
	rel := path.Join(source, appMenusSpecFile)
	data, mode, err := readFile(a, rel)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	edited, held := withoutUnplacedTest(string(data))
	if !held {
		handUnplacedTest(rel, string(data), ch)

		return nil
	}
	if err := os.WriteFile(a.Abs(rel), []byte(edited), mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	ch.didf("%s: without its test of a page the routes carry and no menu places: it expected pages of the %s auth's management, which were taken out of the routes and the menu file; its test that every page the routes carry is placed stays", rel, base)

	return nil
}

// rebindDialogsSpec rebinds a project's test of the dialogs, whose test of the dialog that
// invites a person asks the library for the pages of the base auth's management and
// expects that auth's invite method. Where nobody edited it since the skeleton rendered it
// for the base auth, it is rendered again from the template for the new auth when the
// outlet's program generates the new auth's management and the auth invites people, and
// written as the outlets reference's, which has no test of that dialog, when the program
// generates no management of the auth or the auth's roles are a directory's, for which the
// generator writes no invite method. A file edited since is never rewritten in place, since
// renaming the request alone would leave a test that expects the old auth's method: one
// that still asks for the base auth's pages is left and a skipped line says what to
// change, and any other is left without a word.
func (au Auth) rebindDialogsSpec(a *app.App, templates fs.FS, source, base string, managed bool, ch *Change) error {
	rel := path.Join(source, appDialogsSpecFile)
	data, mode, err := readFile(a, rel)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	template, err := fs.ReadFile(templates, path.Join(baseSourceRoot, appDialogsSpecFile))
	if err != nil {
		return errors.Wrapf(err, "fs.ReadFile(): %s", appDialogsSpecFile)
	}
	text := string(data)
	if text != names.Rename(string(template), skeleton.PlaceholderAuth, base) {
		if !strings.Contains(text, "auth: '"+names.Pascal(base)+"'") {
			return nil
		}
		switch {
		case managed && au.rolesSynced():
			ch.skipf("%s was edited since the skeleton rendered it, so it was left as it is: it asks the library for the pages of the %s auth's management (auth: '%s'), which the outlet's API description no longer carries; name the %s auth there (auth: '%s') and take its test of the dialog that invites a person out, since the %[4]s auth's roles are its directory's and the generator writes no invite method for it, or take the test out: the web-wired check refuses the application until then", rel, base, names.Pascal(base), au.Name, au.Pascal())
		case managed:
			ch.skipf("%s was edited since the skeleton rendered it, so it was left as it is: it asks the library for the pages of the %s auth's management (auth: '%s'), which the outlet's API description no longer carries; name the %s auth there (auth: '%s') and expect its methods, or take the test out: the web-wired check refuses the application until then", rel, base, names.Pascal(base), au.Name, au.Pascal())
		default:
			ch.skipf("%s was edited since the skeleton rendered it, so it was left as it is: it asks the library for the pages of the %s auth's management (auth: '%s'), which the outlet's API description no longer carries, and the outlet's program generates no management of the %s auth to ask for in its place; take the test of those pages out: the web-wired check refuses the application until then", rel, base, names.Pascal(base), au.Name)
		}

		return nil
	}
	invites := managed && !au.rolesSynced()
	written := names.Rename(string(template), skeleton.PlaceholderAuth, au.Name)
	if !invites {
		reference, err := referenceText(ReferenceCandidate, appDialogsSpecFile)
		if err != nil {
			return err
		}
		written = forAuth(reference, au.Name)
	}
	if err := os.WriteFile(a.Abs(rel), []byte(written), mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	switch {
	case invites:
		ch.didf("%s: rendered again from the skeleton's for the %s auth: its test of the dialog that invites a person asks the library for the pages of the %[2]s auth's management (identityPages(apiDescriptor, resourceMeta, { auth: '%s', scope: 'global' })) and expects that auth's invite method, in place of the %s auth's", rel, au.Name, au.Pascal(), base)
	case managed:
		ch.didf("%s: written again without its test of the dialog that invites a person: the %s auth's roles are its directory's, so the generator writes no invite method for it (Invite%sUser)", rel, au.Name, au.Pascal())
	default:
		ch.didf("%s: written again without its test of the dialog that invites a person: the outlet's program generates no management of the %s auth, so its API description names no such page, and the library refuses a request for one", rel, au.Name)
	}

	return nil
}

// rebindPages rebinds a project's routes or its menu file (templateRel names which).
// Where the outlet's program generates the new auth's management, the requests for the
// base auth's pages name the new auth. Where it generates none, the API description
// carries no management on this outlet any longer, and the requests are taken out
// (webRewritten, with what was taken), since the library refuses one it cannot answer
// when the application loads.
func (au Auth) rebindPages(a *app.App, templates fs.FS, rel, templateRel, base string, managed bool) (webOutcome, identityDrop, error) {
	if managed {
		outcome, err := au.rebindFile(a, templates, rel, templateRel, base, routesRewrite)

		return outcome, identityDrop{}, err
	}
	if _, err := os.Stat(a.Abs(rel)); errors.Is(err, os.ErrNotExist) {
		return webAbsent, identityDrop{}, nil
	}
	data, mode, err := readFile(a, rel)
	if err != nil {
		return webAbsent, identityDrop{}, err
	}
	edited, drop := dropIdentityRoutes(string(data))
	if len(drop.taken) == 0 {
		return webUntouched, drop, nil
	}
	if err := os.WriteFile(a.Abs(rel), []byte(edited), mode); err != nil {
		return webAbsent, identityDrop{}, errors.Wrap(err, "os.WriteFile()")
	}

	return webRewritten, drop, nil
}

// routesRewrite renames the auth in a routes or menu file's requests for the pages of an
// auth's management alone: the auth option of identityRoutes, identityPages and
// identityMenuPages, and the comment naming the auth.
func routesRewrite(text, from, to string) string {
	for _, r := range []rewrite{
		{"auth: '" + names.Pascal(from) + "'", "auth: '" + names.Pascal(to) + "'"},
		{"the " + from + " auth", "the " + to + " auth"},
		{"The " + from + "'s accounts", "The " + to + "'s accounts"},
	} {
		text = strings.ReplaceAll(text, r.old, r.new)
	}

	return text
}

// rebindFile rewrites one file from the base auth to the new one. The file is rendered
// again from the skeleton's template when it is that template as rendered for the base
// auth; otherwise rewrite edits it in place, and a file it leaves as it was names nothing
// of the base auth.
func (au Auth) rebindFile(a *app.App, templates fs.FS, rel, templateRel, base string, rewrite func(text, from, to string) string) (webOutcome, error) {
	if _, err := os.Stat(a.Abs(rel)); errors.Is(err, os.ErrNotExist) {
		return webAbsent, nil
	}
	data, mode, err := readFile(a, rel)
	if err != nil {
		return webAbsent, err
	}
	template, err := fs.ReadFile(templates, path.Join(baseSourceRoot, templateRel))
	if err != nil {
		return webAbsent, errors.Wrapf(err, "fs.ReadFile(): %s", templateRel)
	}
	text := string(data)
	if text == names.Rename(string(template), skeleton.PlaceholderAuth, base) {
		rendered := names.Rename(string(template), skeleton.PlaceholderAuth, au.Name)
		if err := os.WriteFile(a.Abs(rel), []byte(rendered), mode); err != nil {
			return webAbsent, errors.Wrap(err, "os.WriteFile()")
		}

		return webRendered, nil
	}

	return writeRewrite(a, rel, text, mode, base, au.Name, rewrite)
}

// rewriteFile edits one file from the base auth to the new one in place: webUntouched
// when it names nothing of the base auth, webAbsent when there is no file.
func rewriteFile(a *app.App, rel, base, to string, rewrite func(text, from, to string) string) (webOutcome, error) {
	if _, err := os.Stat(a.Abs(rel)); errors.Is(err, os.ErrNotExist) {
		return webAbsent, nil
	}
	data, mode, err := readFile(a, rel)
	if err != nil {
		return webAbsent, err
	}

	return writeRewrite(a, rel, string(data), mode, base, to, rewrite)
}

// writeRewrite writes the file rewrite makes of text, when it changes anything.
func writeRewrite(a *app.App, rel, text string, mode os.FileMode, base, to string, rewrite func(text, from, to string) string) (webOutcome, error) {
	edited := rewrite(text, base, to)
	if edited == text {
		return webUntouched, nil
	}
	if err := os.WriteFile(a.Abs(rel), []byte(edited), mode); err != nil {
		return webAbsent, errors.Wrap(err, "os.WriteFile()")
	}

	return webRewritten, nil
}

// xsrfRewrite renames the auth in an application configuration's XSRF lines alone: the
// cookie name HttpClient echoes and the comment naming the auth and its package.
func xsrfRewrite(text, from, to string) string {
	for _, r := range []rewrite{
		{"'" + from + "-xsrf'", "'" + to + "-xsrf'"},
		{"pkg/auth/" + from, "pkg/auth/" + to},
		{"the " + from + " auth", "the " + to + " auth"},
	} {
		text = strings.ReplaceAll(text, r.old, r.new)
	}

	return text
}

// reportPages records what rebinding the routes or the menu file (call names the
// library's call each spreads, drop what was taken out of it) did, or what is left where
// it asks for no page of the base auth's.
func (au Auth) reportPages(rel, call, base string, outcome webOutcome, drop identityDrop, managed bool, ch *Change) {
	request := fmt.Sprintf("%s(apiDescriptor, resourceMeta, { auth: '%s', scope: 'global' })", call, au.Pascal())
	where, file, likeBase := "among the routes behind the login guard", "routes file", "as the base skeleton's routes do"
	if call == identityMenuPagesCall {
		where, file, likeBase = "among a menu's entries", "menu file", "as the base skeleton's menu file does"
	}
	if !managed {
		if len(drop.left) > 0 {
			ch.handf(rel, "", "still calls %s where the tool does not rewrite it (a call that shares its line with other code); take it out, since the outlet's program generates no management of the %s auth and its API description names no such page", strings.Join(drop.left, ", "), au.Name)
		}
		if outcome == webRewritten {
			ch.didf("%s: without the pages of the %s auth's management (%s and what they alone used%s): the outlet's program generates no management of the %s auth, so its API description names no such page, and the library refuses a request for one when the application loads", rel, base, callsNamed(drop.taken), drop.emptiedClause(), au.Name)
		}

		return
	}
	switch outcome {
	case webRendered:
		ch.didf("%s: rendered again from the skeleton's for the %s auth: it asks the library for the pages of the %s auth's management (%s) in place of the %s auth's", rel, au.Name, au.Name, request, base)
	case webRewritten:
		ch.didf("%s: its requests for the pages of an auth's management name the %s auth (auth: '%s') in place of the %s auth's; the rest of the file, edited since the skeleton rendered it, is as it was", rel, au.Name, au.Pascal(), base)
	case webUntouched:
		ch.handf(rel, "", "asks the library for no pages of the %s auth's management, so nothing was rewritten and the %s auth's people have no page; spread %s %s, %s: the library builds the accounts, the invitations, the sessions and the failed sign-ins from the API description", base, au.Name, request, where, likeBase)
	case webAbsent:
		ch.skipf("%s: no %s to ask for the pages of the %s auth's management in; spread %s %s", rel, file, au.Name, request, where)
	}
}

// reportAppConfig records what rebinding the application configuration did, or what is
// left when it names no XSRF cookie of the base auth.
func (au Auth) reportAppConfig(rel, base string, outcome webOutcome, ch *Change) {
	switch outcome {
	case webRendered, webRewritten:
		ch.didf("%s: its HttpClient names the %s auth's XSRF cookie (%s-xsrf) in place of the %s auth's; the rest of the file is as it was", rel, au.Name, au.Name, base)
	case webUntouched:
		ch.handf(rel, "", "names no XSRF cookie of the %s auth, so nothing was rewritten; name the %s auth's (%s-xsrf) in withXsrfConfiguration, since the browser echoes that cookie in X-XSRF-TOKEN and the server verifies the echo", base, au.Name, au.Name)
	case webAbsent:
		ch.skipf("%s: no application configuration to name the %s auth's XSRF cookie (%s-xsrf) in; name it in the project's withXsrfConfiguration", rel, au.Name, au.Name)
	}
}

// webPlan is the sentence the brief carries about the browser application, for the
// Meaning: what the transition did to the outlet's project.
func webPlan() string {
	return "The outlet's browser application is rebound with the auth, in the flat layout and in the sites layout alike: its HttpClient names the auth's XSRF cookie, and its routes and its menu file ask the library for the pages of the auth's generated management by the auth's name (identityRoutes, identityMenuPages), or for none where the outlet's program generates no management of the auth; each of those files is rendered again from the skeleton's when nobody edited it and rewritten in place otherwise (the did lines say which). The skeleton's test of the dialog that invites a person (app/app.dialogs.spec.ts) follows the auth where nobody edited it: it is rendered again for the auth, or written without that test where the outlet's program generates no management of the auth; one edited since that still asks for the old auth's pages is left as it is, and a skipped line says what to change. Where the pages are taken out, the menu file's test (app/app.menus.spec.ts) loses its test of a page the routes carry and no menu places, which expected them. The web-wired check holds the result."
}
