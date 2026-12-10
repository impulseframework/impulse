package transition

import (
	"cmp"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/skeletontest"
)

// renderedApp renders a candidate as impulse new renders it, under the module path, name
// and auth given, lets edit change its files, and reads it as an application.
func renderedApp(t *testing.T, options *skeleton.Options, edit func(root string)) *app.App {
	t.Helper()

	opts := *options
	opts.Dir = filepath.Join(t.TempDir(), "app")
	opts.Version, opts.WebVersion = "v0.1.0", "0.1.0"
	skeletontest.Render(t, &opts)
	if edit != nil {
		edit(opts.Dir)
	}
	a, err := app.Discover(opts.Dir)
	if err != nil {
		t.Fatalf("app.Discover() error = %v", err)
	}

	return a
}

// openReference renders the reference of the application for the auth and the name added,
// and closes it when the test ends.
func openReference(t *testing.T, a *app.App, auth, added string) *reference {
	t.Helper()

	ref, err := newReference(a, &a.Profile().Sites[0], tenantSite(a), auth, added)
	if err != nil {
		t.Fatalf("newReference() error = %v", err)
	}
	t.Cleanup(ref.close)

	return ref
}

// referenceFile reads a file of the reference by its root-relative path, "" where the
// reference has none.
func referenceFile(t *testing.T, ref *reference, rel string) string {
	t.Helper()

	data, err := os.ReadFile(ref.app.Abs(rel))
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

func TestReference_renderedForTheApplication(t *testing.T) {
	t.Parallel()

	a := renderedApp(t, &skeleton.Options{Candidate: skeleton.Base, ModulePath: "example.com/acme/lighthouse", Name: "beacon", Auth: "members"}, func(root string) {
		write := func(rel, text string) {
			if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(rel)), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		write("web/console/src/app/added.ts", "export const added = 1;\n")
		index, err := os.ReadFile(filepath.Join(root, "web", "console", "src", "index.html"))
		if err != nil {
			t.Fatal(err)
		}
		write("web/console/src/index.html", strings.Replace(string(index), "<title>Beacon</title>", "<title>Harbor Lights</title>", 1))
	})
	ref := openReference(t, a, "members", "")

	if got := modulePath(ref.app); got != "example.com/acme/lighthouse" {
		t.Errorf("the reference's module path = %q, want example.com/acme/lighthouse", got)
	}
	if got := referenceFile(t, ref, "web/console/src/app/app.config.ts"); !strings.Contains(got, "members-xsrf") {
		t.Errorf("the reference's web/console/src/app/app.config.ts names no members-xsrf:\n%s", got)
	}
	pkg := referenceFile(t, ref, "web/package.json")
	if !strings.Contains(pkg, `"name": "beacon-web"`) || !strings.Contains(pkg, `"@impulseframework/resource": "0.1.0"`) {
		t.Errorf("the reference's web/package.json is not beacon-web pinning the browser packages at 0.1.0:\n%s", pkg)
	}
	if got := referenceFile(t, ref, "web/console/src/app/added.ts"); got != "" {
		t.Errorf("the reference holds the file the application added: %q", got)
	}
	index := referenceFile(t, ref, "web/console/src/index.html")
	if strings.Contains(index, "Harbor Lights") || !strings.Contains(index, "<title>Beacon</title>") {
		t.Errorf("the reference's index.html is not the skeleton's for beacon:\n%s", index)
	}
}

func TestReference_titledForTheAddedName(t *testing.T) {
	t.Parallel()

	a := renderedApp(t, &skeleton.Options{Candidate: skeleton.Base, ModulePath: "example.com/acme/beacon", Name: "beacon"}, nil)
	tests := []struct {
		added, want string
	}{
		{added: "portal", want: "<title>Beacon Portal</title>"},
		{added: "fieldOps", want: "<title>Beacon Field Ops</title>"},
		{added: "", want: "<title>Beacon</title>"},
	}
	for _, tt := range tests {
		t.Run(cmp.Or(tt.added, "none"), func(t *testing.T) {
			t.Parallel()

			ref := openReference(t, a, "", tt.added)
			if index := referenceFile(t, ref, "web/console/src/index.html"); !strings.Contains(index, tt.want) {
				t.Errorf("the reference's index.html lacks %s:\n%s", tt.want, index)
			}
		})
	}
}

func TestReference_tenancy(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		noDirectories bool
		want, notWant []string
	}{
		{name: "tenants that can have directories", want: []string{"tenantGuard", "tenantSignInRoute"}},
		{name: "tenants that cannot", noDirectories: true, want: []string{"tenantGuard"}, notWant: []string{"tenantSignInRoute"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := beacon(t, tenancyWithBrowser(t, nil))
			if _, err := (Tenancy{Table: "Tenants", NoDirectories: tt.noDirectories}).Apply(t.Context(), a, &fakeExec{}); err != nil {
				t.Fatalf("Tenancy.Apply() error = %v", err)
			}
			tenanted, err := rediscover(a)
			if err != nil {
				t.Fatal(err)
			}
			ref := openReference(t, tenanted, "", "")

			routes := referenceFile(t, ref, "web/console/src/"+appRoutesFile)
			for _, w := range tt.want {
				if !strings.Contains(routes, w) {
					t.Errorf("the reference's routes lack %s:\n%s", w, routes)
				}
			}
			for _, w := range tt.notWant {
				if strings.Contains(routes, w) {
					t.Errorf("the reference's routes hold %s:\n%s", w, routes)
				}
			}
			if site := ref.app.Profile().Sites[0]; !site.Tenanted() || site.TenantRecord.Name != "Tenant" {
				t.Errorf("the reference's site is not tenanted by Tenant: %+v", site.TenantRecord)
			}
		})
	}
}

// TestReference_tenancyFromTheRecord holds the reference's tenancy to what the application
// declares: the record's own name, and its table as the generator names the record, wherever
// the record's file lies and whatever it is called.
func TestReference_tenancyFromTheRecord(t *testing.T) {
	t.Parallel()

	a := beacon(t, tenancyWithBrowser(t, nil))
	if _, err := (Tenancy{Table: "Tenants"}).Apply(t.Context(), a, &fakeExec{}); err != nil {
		t.Fatalf("Tenancy.Apply() error = %v", err)
	}
	tenanted, err := rediscover(a)
	if err != nil {
		t.Fatal(err)
	}
	record := tenanted.Profile().Sites[0].TenantRecord.File
	renamed := path.Join(path.Dir(record), "orgs.go")
	if err := os.Rename(filepath.Join(a.Root, record), filepath.Join(a.Root, renamed)); err != nil {
		t.Fatal(err)
	}
	if tenanted, err = rediscover(a); err != nil {
		t.Fatal(err)
	}
	if got := tenanted.Profile().Sites[0].TenantRecord.File; got != renamed {
		t.Fatalf("the record's file is %s, want %s", got, renamed)
	}
	ref := openReference(t, tenanted, "", "")

	if site := ref.app.Profile().Sites[0]; !site.Tenanted() || site.TenantRecord.Name != "Tenant" {
		t.Errorf("the reference's site is not tenanted by Tenant: %+v", site.TenantRecord)
	}
	routes := referenceFile(t, ref, "web/console/src/"+appRoutesFile)
	if !strings.Contains(routes, "tenants/:tenantID") || strings.Contains(routes, "orgs") {
		t.Errorf("the reference's routes do not hold the tenants segment alone:\n%s", routes)
	}
}

func TestReference_sites(t *testing.T) {
	t.Parallel()

	a := renderedApp(t, &skeleton.Options{Candidate: "sites", ModulePath: "example.com/acme/harbor"}, nil)
	first := a.Profile().Sites[0].Name
	ref := openReference(t, a, "", "")

	p := ref.app.Profile()
	if p.Layout != app.LayoutSites || len(p.Sites) != 1 || p.Sites[0].Name != first {
		t.Fatalf("the reference's profile = %s layout, sites %v; want the sites layout with %s alone", p.Layout, siteNames(p), first)
	}
	pkg := referenceFile(t, ref, "apps/"+first+"/web/package.json")
	if !strings.Contains(pkg, `"name": "sites-`+first+`-web"`) {
		t.Errorf("the reference's apps/%s/web/package.json is not the sites workspace of %s:\n%s", first, first, pkg)
	}
	if got := referenceFile(t, ref, "web/package.json"); got != "" {
		t.Errorf("the reference keeps a browser workspace at the root: %q", got)
	}
}

func TestReference_close(t *testing.T) {
	t.Parallel()

	a := beacon(t, nil)
	ref, err := newReference(a, &a.Profile().Sites[0], tenantSite(a), "", "")
	if err != nil {
		t.Fatalf("newReference() error = %v", err)
	}
	dir := ref.dir
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("the reference's directory is not there before close: %v", err)
	}
	ref.close()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("the reference's directory is there after close: %v", err)
	}
}

// TestReference_sitesTakeTheUnion holds the reference of an application of several sites to
// the data level such an application has: its auths take the union of the sites'
// collections (Collection()), not the one router's, while a flat application's reference
// still hands them the router's.
func TestReference_sitesTakeTheUnion(t *testing.T) {
	t.Parallel()

	const rel = "pkg/config/data.go"
	t.Run("an application of two sites", func(t *testing.T) {
		t.Parallel()

		a := skeletonSiteApp(t, nil)
		addPortalSite(t, a)
		data := referenceFile(t, openReference(t, mustDiscover(t, a.Root), "partners", ""), rel)
		for _, want := range []string{"collection, err := Collection()", "env.partnersSettings(collection,", "\nfunc Collection() ("} {
			if !strings.Contains(data, want) {
				t.Errorf("the reference's %s lacks %q:\n%s", rel, want, data)
			}
		}
		if regexp.MustCompile(`\brouter\.Collection\(\)`).MatchString(data) {
			t.Errorf("the reference's %s still hands an auth router.Collection():\n%s", rel, data)
		}
	})

	t.Run("a flat application", func(t *testing.T) {
		t.Parallel()

		data := referenceFile(t, openReference(t, skeletonSiteApp(t, nil), "partners", ""), rel)
		if !strings.Contains(data, "env.partnersSettings(router.Collection(),") || strings.Contains(data, "\nfunc Collection() (") {
			t.Errorf("the reference's %s does not hand the partners auth router.Collection(), or declares Collection():\n%s", rel, data)
		}
	})
}

// TestReference_standsForTheSiteNamed holds the reference of an application of several sites
// to the site it is rendered for: its one site takes that site's name, and its tenancy is the
// tenant site given, not the site whose name sorts first.
func TestReference_standsForTheSiteNamed(t *testing.T) {
	t.Parallel()

	a := adminBeforeConsole(t, newBase(t, "staff"), nil)
	p := a.Profile()
	admin, console := &p.Sites[0], &p.Sites[1]
	rendered := func(t *testing.T, site, tenant *app.Site) *reference {
		t.Helper()

		ref, err := newReference(a, site, tenant, "partners", "")
		if err != nil {
			t.Fatalf("newReference() error = %v", err)
		}
		t.Cleanup(ref.close)

		return ref
	}

	t.Run("for console, tenanted by its own record", func(t *testing.T) {
		t.Parallel()

		ref := rendered(t, console, console)
		one := ref.app.Profile().Sites[0]
		if one.Name != "console" || !one.Tenanted() || one.TenantRecord.Name != "Tenant" {
			t.Errorf("the reference's site is %s, tenanted by %+v; want console tenanted by Tenant", one.Name, one.TenantRecord)
		}
		if method := methodText(t, referenceFile(t, ref, baseDataLevel), "partnersSettings"); !strings.Contains(method, "TenantDeclarations:") {
			t.Errorf("the reference's partnersSettings sets no TenantDeclarations:\n%s", method)
		}
	})

	t.Run("for admin, with no tenant site", func(t *testing.T) {
		t.Parallel()

		ref := rendered(t, admin, nil)
		one := ref.app.Profile().Sites[0]
		if one.Name != "admin" || one.Tenanted() {
			t.Errorf("the reference's site is %s, tenanted: %v; want admin, not tenanted", one.Name, one.Tenanted())
		}
		if method := methodText(t, referenceFile(t, ref, baseDataLevel), "partnersSettings"); strings.Contains(method, "TenantDeclarations") {
			t.Errorf("the reference's partnersSettings sets TenantDeclarations:\n%s", method)
		}
	})

	t.Run("the application's tenant site", func(t *testing.T) {
		t.Parallel()

		if got := tenantSite(a); got == nil || got.Name != "console" {
			t.Errorf("tenantSite() = %+v, want console", got)
		}
		if got := tenantSite(newBase(t, "staff")); got != nil {
			t.Errorf("tenantSite() of an application with no tenancy = %+v, want nil", got)
		}
	})
}
