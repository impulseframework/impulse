package transition

import (
	"os"
	"path"
	"strings"

	"github.com/ettle/strcase"
	"github.com/go-playground/errors/v5"
	"golang.org/x/mod/semver"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/framework"
	"github.com/impulseframework/impulse/cmd/impulse/internal/jsonedit"
	"github.com/impulseframework/impulse/cmd/impulse/internal/names"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton"
)

// referenceSite is the name the reference's sites layout is promoted under: the
// promotion moves the first site and writes no file for the site it is named for.
const referenceSite = "reference"

// reference is the tool's own rendering of an application's shape: the base skeleton
// rendered as impulse new renders it, for the application's module path, name and an
// auth's name, with tenancy laid into it where the application has a tenant record and
// promoted to the sites layout where the application has sites. The commands that add a
// project to an application write the new project from it, so nothing the author
// changed in their own files reaches the new one. It reads three declarations of the
// application and no other file of theirs: go.mod, the package.json of the default
// outlet's browser workspace, and the profile.
type reference struct {
	// app is the rendering, read as impulse reads any application.
	app *app.App
	// dir is the temporary directory the rendering is in; close removes it.
	dir string
}

// newReference renders the reference for the application and the auth's name; an empty
// auth keeps the skeleton's placeholder auth. A failure is the tool's, not the
// application's, and leaves no directory behind. The caller closes the reference.
func newReference(a *app.App, auth string) (*reference, error) {
	dir, err := os.MkdirTemp("", "impulse-reference-")
	if err != nil {
		return nil, errors.Wrap(err, "os.MkdirTemp()")
	}
	ref := &reference{dir: dir}
	if err := ref.render(a, auth); err != nil {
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
func (r *reference) render(a *app.App, auth string) error {
	if auth == "" {
		auth = skeleton.PlaceholderAuth
	}
	modulePath := modulePath(a)
	webVersion, name := referenceWorkspace(a, modulePath)
	opts := &skeleton.Options{
		Candidate:  skeleton.Base,
		Dir:        r.dir,
		ModulePath: modulePath,
		Version:    referenceVersion(a),
		WebVersion: webVersion,
		Auth:       auth,
		Name:       name,
	}
	if _, err := skeleton.Render(opts); err != nil {
		return errors.Wrap(err, "skeleton.Render()")
	}
	rendered, err := app.Discover(r.dir)
	if err != nil {
		return errors.Wrap(err, "app.Discover()")
	}

	p := a.Profile()
	if len(p.Sites) > 0 && p.Sites[0].Tenanted() {
		tenancy := Tenancy{Table: recordTable(&p.Sites[0]), NoDirectories: len(a.TenantDirectories) == 0}
		if err := tenancy.lay(rendered, &Change{}); err != nil {
			return errors.Wrap(err, "Tenancy.lay()")
		}
		if rendered, err = rediscover(rendered); err != nil {
			return err
		}
	}
	if p.Layout == app.LayoutSites {
		first := rendered.Profile().Sites[0]
		if err := (Site{Name: referenceSite, Existing: p.Sites[0].Name}).promote(rendered, &first, &Change{}); err != nil {
			return errors.Wrap(err, "Site.promote()")
		}
		if rendered, err = rediscover(rendered); err != nil {
			return err
		}
	}
	r.app = rendered

	return nil
}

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
// the package.json of the workspace holding the default outlet's project: the version the
// first browser package is pinned at, as written, and the workspace's name without its
// -web, and in the sites layout without the first site's name before it, as impulse new
// and the promotion wrote it. Where the workspace has no pin the version is the
// skeleton's placeholder; where its name is not of that form the name is the module
// path's last segment, and where that is no application name either, the skeleton's own.
func referenceWorkspace(a *app.App, modulePath string) (webVersion, name string) {
	webVersion, name = skeleton.WebVersionPlaceholder, names.App(modulePath)
	if names.ValidateApp(name) != nil {
		name = ""
	}
	doc := workspaceManifest(a)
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
	if p := a.Profile(); ok && p.Layout == app.LayoutSites {
		stem, ok = strings.CutSuffix(stem, "-"+p.Sites[0].Name)
	}
	if ok && names.ValidateApp(stem) == nil {
		name = stem
	}

	return webVersion, name
}

// workspaceManifest reads the package.json of the workspace holding the first site's
// default outlet's browser project, nil where there is none or it is not JSON.
func workspaceManifest(a *app.App) *jsonedit.Doc {
	p := a.Profile()
	if len(p.Sites) == 0 {
		return nil
	}
	target := defaultTarget(p.Sites[0].Generator)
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

// recordTable is the table of the site's tenant record: the file impulse add tenancy
// wrote the record into is named for its table in snake case (tenants.go holds Tenants).
func recordTable(site *app.Site) string {
	return strcase.ToPascal(strings.TrimSuffix(path.Base(site.TenantRecord.File), ".go"))
}
