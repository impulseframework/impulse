package transition

import (
	"cmp"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/go-playground/errors/v5"
	"golang.org/x/mod/semver"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/check"
	"github.com/impulseframework/impulse/cmd/impulse/internal/framework"
	"github.com/impulseframework/impulse/cmd/impulse/internal/jsonedit"
	"github.com/impulseframework/impulse/cmd/impulse/internal/lines"
	"github.com/impulseframework/impulse/cmd/impulse/internal/names"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton"
	"github.com/impulseframework/impulse/internal/words"
)

// referenceSite is the name the reference's sites layout is promoted under: the
// promotion moves the first site and writes no file for the site it is named for.
const referenceSite = "reference"

// reference is the tool's own rendering of an application's shape: the base skeleton
// rendered as impulse new renders it, for the application's module path, name and an
// auth's name, standing for one site of the application: with tenancy laid into it where
// the caller names the site whose tenant record it takes, and promoted to the sites layout
// under that one site's name, its auths taking the union of the sites' collections, where
// the application has sites. The commands that add a project to an application write the
// new project from it, so nothing the author changed in their own files reaches the new
// one. It reads three declarations of the application and no other file of theirs: go.mod,
// the package.json of the browser workspace of that site's default outlet, and the profile.
type reference struct {
	// app is the rendering, read as impulse reads any application.
	app *app.App
	// dir is the temporary directory the rendering is in; close removes it.
	dir string
	// title is the name the rendering's browser application says, where the reference is
	// rendered for a name added to the application: the application's name, then the added
	// name (Harbor Portal). Empty, it says the application's name.
	title string
}

// newReference renders the reference for the application, the auth's name and the name
// given to the command that adds a project (an outlet's, a site's); an empty auth keeps
// the skeleton's placeholder auth, and an empty added name renders the browser application
// under the application's name. site is the site of the application the rendering stands
// for: the site of the outlet an auth is added for, or the site a new site or browser
// project is modeled on. tenant is the site whose tenant record the rendering is laid with,
// nil for none: the outlet's own site for an auth, whose package takes its sign-in rule
// from that site, and the application's (tenantSite) for a new site or browser project. A
// failure is the tool's, not the application's, and leaves no directory behind. The
// caller closes the reference.
func newReference(a *app.App, site, tenant *app.Site, auth, added string) (*reference, error) {
	dir, err := os.MkdirTemp("", "impulse-reference-")
	if err != nil {
		return nil, errors.Wrap(err, "os.MkdirTemp()")
	}
	ref := &reference{dir: dir}
	if err := ref.render(a, site, tenant, auth, added); err != nil {
		ref.close()

		return nil, err
	}

	return ref, nil
}

// close removes the rendering's directory.
func (r *reference) close() {
	_ = os.RemoveAll(r.dir)
}

// render writes the rendering into the reference's directory and reads it.
func (r *reference) render(a *app.App, site, tenant *app.Site, auth, added string) error {
	tree := newReferenceTree(a, site, tenant, auth, added)
	r.title = tree.options.Title
	if err := writeReferenceTree(tree, r.dir); err != nil {
		return err
	}
	var err error
	if r.app, err = app.Discover(r.dir); err != nil {
		return errors.Wrap(err, "app.Discover()")
	}

	return nil
}

// referenceTree is what decides the files of a reference: the base skeleton's options, the
// tenancy laid into it, and the site it is promoted under. Two applications that give equal
// values are given equal trees, since write is handed nothing else.
type referenceTree struct {
	options  skeleton.Options // the base skeleton's, Dir empty
	tenanted bool             // tenancy is laid into the rendering
	tenancy  Tenancy          // what is laid; the zero value when not tenanted
	site     string           // the site the rendering is promoted under; empty for a flat application
}

// newReferenceTree is the tree of the reference newReference renders for the application,
// the auth's name and the added name: the base skeleton's options for the application's
// module path, versions and name, the tenancy of the tenant site when there is one, and the
// site's name when the application has sites.
func newReferenceTree(a *app.App, site, tenant *app.Site, auth, added string) referenceTree {
	if auth == "" {
		auth = skeleton.PlaceholderAuth
	}
	modulePath := modulePath(a)
	webVersion, name := referenceWorkspace(a, site, modulePath)
	var title string
	if added != "" {
		title = addedTitle(cmp.Or(name, skeleton.Base), added)
	}
	tree := referenceTree{
		options: skeleton.Options{
			Candidate:  skeleton.Base,
			ModulePath: modulePath,
			Version:    referenceVersion(a),
			WebVersion: webVersion,
			Auth:       auth,
			Name:       name,
			Title:      title,
		},
	}
	if tenant != nil {
		tree.tenanted = true
		tree.tenancy = Tenancy{Table: recordTable(tenant), NoDirectories: len(a.TenantDirectories) == 0, recordName: tenant.TenantRecord.Name}
	}
	if a.Profile().Layout == app.LayoutSites {
		tree.site = site.Name
	}

	return tree
}

// write writes the tree into dir: the base skeleton rendered with the options, the tenancy
// laid into it, and the promotion to the sites layout under the site, its auths taking the
// union of the sites' collections. It reads what it wrote and nothing else.
func (rt referenceTree) write(dir string) error {
	opts := rt.options
	opts.Dir = dir
	if _, err := skeleton.Render(&opts); err != nil {
		return errors.Wrap(err, "skeleton.Render()")
	}
	if !rt.tenanted && rt.site == "" {
		return nil
	}
	rendered, err := app.Discover(dir)
	if err != nil {
		return errors.Wrap(err, "app.Discover()")
	}

	if rt.tenanted {
		if err := rt.tenancy.lay(rendered, &Change{}); err != nil {
			return errors.Wrap(err, "Tenancy.lay()")
		}
		if rt.site != "" {
			if rendered, err = rediscover(rendered); err != nil {
				return err
			}
		}
	}
	if rt.site != "" {
		first := rendered.Profile().Sites[0]
		promotion := Site{Name: referenceSite, Existing: rt.site}
		if err := promotion.promote(rendered, &first, &Change{}); err != nil {
			return errors.Wrap(err, "Site.promote()")
		}
		if rendered, err = rediscover(rendered); err != nil {
			return err
		}
		// The auths of an application of several sites take the union of the sites'
		// collections, as Site.Apply makes it after the promotion.
		if err := promotion.union(rendered, rt.options.ModulePath, rt.site, &Change{}); err != nil {
			return errors.Wrap(err, "Site.union()")
		}
	}

	return nil
}

// writeReferenceTree writes a reference's tree into a directory. It is
// referenceTree.write; a variable so that the package's tests, which render the same
// reference hundreds of times, write each tree once.
var writeReferenceTree = referenceTree.write //nolint:gochecknoglobals // the package's tests point it at a writer that remembers each tree: the commands render the reference inside themselves, where a test can hand nothing in

// referenceVersion is the framework version the application's go.mod requires, or the
// skeleton's placeholder where it requires none or the version is not one.
func referenceVersion(a *app.App) string {
	if a.GoMod != nil {
		for _, req := range a.GoMod.Require {
			if req.Mod.Path == framework.Module && semver.IsValid(req.Mod.Version) {
				return req.Mod.Version
			}
		}
	}

	return skeleton.VersionPlaceholder
}

// referenceWorkspace reads the browser packages' version and the application's name from
// the package.json of the workspace holding the site's default outlet's project: the
// version the first browser package is pinned at, as written, and the workspace's name
// without its -web, and in the sites layout without the site's name before it, as impulse
// new and the promotion wrote it. Where the workspace has no pin the version is the
// skeleton's placeholder; where its name is not of that form the name is the module path's
// last segment, and where that is no application name either, the skeleton's own.
func referenceWorkspace(a *app.App, site *app.Site, modulePath string) (webVersion, name string) {
	webVersion, name = skeleton.WebVersionPlaceholder, names.App(modulePath)
	if names.ValidateApp(name) != nil {
		name = ""
	}
	doc := workspaceManifest(a, site)
	if doc == nil {
		return webVersion, name
	}
	if pin := doc.At("dependencies", framework.WebPackages[0]); pin != nil && pin.Kind == jsonedit.String && pin.Str != "" {
		webVersion = pin.Str
	}
	workspace := doc.At("name")
	if workspace == nil || workspace.Kind != jsonedit.String {
		return webVersion, name
	}
	stem, ok := strings.CutSuffix(workspace.Str, "-web")
	if ok && a.Profile().Layout == app.LayoutSites {
		stem, ok = strings.CutSuffix(stem, "-"+site.Name)
	}
	if ok && names.ValidateApp(stem) == nil {
		name = stem
	}

	return webVersion, name
}

// workspaceManifest reads the package.json of the workspace holding the site's default
// outlet's browser project, nil where there is none or it is not JSON.
func workspaceManifest(a *app.App, site *app.Site) *jsonedit.Doc {
	target := defaultTarget(site.Generator)
	if target == nil {
		return nil
	}
	w, ok := a.WebAppFor(target.Dir)
	if !ok {
		return nil
	}
	data, err := os.ReadFile(a.Abs(path.Join(w.Dir, "package.json")))
	if err != nil {
		return nil
	}
	doc, err := jsonedit.Parse(data)
	if err != nil {
		return nil
	}

	return doc
}

// addedTitle is the name of a browser application added to the application named name
// under the name added: the application's name in display form, then the added name's
// words, each with its first letter in upper case (Harbor Portal, Harbor Field Ops for
// fieldOps).
func addedTitle(name, added string) string {
	return names.Display(name) + " " + titleWords(added)
}

// titleWords spells a name given to a command as the words of a title: its words, each
// with its first letter in upper case (Portal, Field Ops for fieldOps).
func titleWords(name string) string {
	spelled := strings.Fields(words.InWords(name))
	for i, w := range spelled {
		spelled[i] = strings.ToUpper(w[:1]) + w[1:]
	}

	return strings.Join(spelled, " ")
}

// tenantSite is the first of the application's sites, in the profile's order, that
// declares a tenant record: the site whose tenancy a new site or browser project takes. Nil
// where no site declares one.
func tenantSite(a *app.App) *app.Site {
	p := a.Profile()
	for i := range p.Sites {
		if p.Sites[i].Tenanted() {
			return &p.Sites[i]
		}
	}

	return nil
}

// recordTable is the table of the site's tenant record: the generator's name for the
// record, from the site program's plural overrides or the generator's plural rule.
func recordTable(site *app.Site) string {
	return check.ResourceOf(site, site.TenantRecord.Name)
}

// referenceProject is the reference's browser project of its default outlet, with what a
// command that writes a new browser project from it reads of it.
type referenceProject struct {
	// dir is the project's directory, absolute, under the reference's workspace, which is
	// root-relative.
	dir, workspace string
	// name is the project's name in the workspace's angular.json, root its directory in
	// the workspace, and sources its source root within that directory (src).
	name, root, sources string
	// prefix and mount are the API prefix and the mount path of the outlet it is served
	// on: the default outlet.
	prefix, mount string
	// entry is the project's entry in the workspace's angular.json, as written.
	entry []byte
	// start is the package script that serves the project, and flags what the project's
	// segment of each workspace script carries after its first three words, by script.
	start string
	flags map[string]string
	// process is the command of the Procfile process that serves the project.
	process string
	// title is the name the project says in its titles and its brand declaration: the
	// reference's title (Harbor Portal).
	title string
}

// browserProject reads the reference's browser project of its default outlet: where its
// files are and how the reference's workspace and Procfile declare it.
func (r *reference) browserProject() (*referenceProject, error) {
	site := r.app.Profile().Sites[0]
	g := site.Generator
	target := defaultTarget(g)
	if target == nil {
		return nil, errors.Newf("the reference rendering's %s declares no browser client", g.File)
	}
	w, ok := r.app.WebAppFor(target.Dir)
	if !ok {
		return nil, errors.Newf("no browser workspace of the reference rendering holds %s", target.Dir)
	}
	projects, err := r.app.ReadAngular(w.Dir)
	if err != nil {
		return nil, err
	}
	project, ok := app.ProjectFor(projects, strings.TrimPrefix(strings.TrimPrefix(target.Dir, w.Dir), "/"))
	if !ok || project.Root == "" {
		return nil, errors.Newf("the reference rendering's %s/angular.json has no project holding %s", w.Dir, target.Dir)
	}
	source := &referenceProject{
		dir:       r.app.Abs(path.Join(w.Dir, project.Root)),
		workspace: w.Dir,
		name:      project.Name,
		root:      project.Root,
		sources:   "src",
		mount:     consoleMount(&site),
		flags:     map[string]string{},
		title:     r.title,
	}
	if rest, ok := strings.CutPrefix(project.SourceRoot, project.Root+"/"); ok {
		source.sources = rest
	}
	if routes, ok := g.Option("GenerateRoutes"); ok && len(routes.Args) >= 2 {
		source.prefix = routes.Args[1].Str
	}
	if err := source.readWorkspace(r.app); err != nil {
		return nil, err
	}
	if err := source.readProcess(r.app); err != nil {
		return nil, err
	}

	return source, nil
}

// readWorkspace reads the project's entry in the workspace's angular.json and its scripts
// in the workspace's package.json.
func (p *referenceProject) readWorkspace(a *app.App) error {
	data, _, err := readFile(a, path.Join(p.workspace, "angular.json"))
	if err != nil {
		return err
	}
	_, _, member, err := angularProject(data, p.name)
	if err != nil {
		return err
	}
	p.entry = data[member.Value.Start:member.Value.End]

	data, _, err = readFile(a, path.Join(p.workspace, "package.json"))
	if err != nil {
		return err
	}
	doc, err := jsonedit.Parse(data)
	if err != nil {
		return err
	}
	start := doc.At("scripts", "start:"+p.name)
	if start == nil || start.Kind != jsonedit.String {
		return errors.Newf("the reference rendering's %s/package.json has no start:%s script", p.workspace, p.name)
	}
	p.start = start.Str
	for _, script := range workspaceScripts {
		value := doc.At("scripts", script)
		if value == nil || value.Kind != jsonedit.String {
			continue
		}
		for segment := range strings.SplitSeq(value.Str, " && ") {
			if runsProject(segment, script, p.name) {
				p.flags[script] = segmentFlags(segment)
			}
		}
	}

	return nil
}

// readProcess reads the command of the Procfile process that serves the project: the
// process named for it that runs its start script.
func (p *referenceProject) readProcess(a *app.App) error {
	data, _, err := readFile(a, "Procfile")
	if err != nil {
		return err
	}
	for _, entry := range lines.ReadProcfile(string(data)).Entries() {
		if entry.Name == p.name && slices.Contains(lines.CommandWords(entry.Command), "start:"+p.name) {
			p.process = entry.Command

			return nil
		}
	}

	return errors.Newf("the reference rendering's Procfile has no %s process running start:%s", p.name, p.name)
}
