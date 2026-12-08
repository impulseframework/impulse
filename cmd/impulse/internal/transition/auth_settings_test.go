package transition

import (
	"errors"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/impulseframework/impulse/app"
)

// partnersMethod is the partners auth's settings method as the base skeleton writes it
// for an auth of that name, its comment, its receiver and its literal.
const partnersMethod = "// partnersSettings builds the partners auth's settings: the generated collection its default\n" +
	"// roles validate against, the live service its engine signals policy changes through, the\n" +
	"// cookie key its sessions are signed with, the session timeout, and the sender its mail\n" +
	"// goes through with the login page its links open. A directory registration's settings\n" +
	"// join the literal here (impulse add method), read from the environment under the\n" +
	"// registration's variables, so the constructor stays one call per auth.\n" +
	"func (env *dataConfig) partnersSettings(collection access.PermissionCollection, signals partners.Signals, cookieKey string, sender mail.Sender) *partners.Settings {\n" +
	"\treturn &partners.Settings{\n" +
	"\t\tCollection:     collection,\n" +
	"\t\tSignals:        signals,\n" +
	"\t\tCookieKey:      cookieKey,\n" +
	"\t\tSessionTimeout: env.SessionTimeout,\n" +
	"\t\tMail:           sender,\n" +
	"\t\tMailLoginURL:   env.PublicURL + \"/login\",\n" +
	"\t}\n}\n"

// partnersConstruction is the partners auth's construction as the base skeleton writes it.
const partnersConstruction = "\tpartnersAuth, err := partners.New(ctx, db.SpannerClient, env.partnersSettings(router.Collection(), liveService, cookieKey, sender))\n\tif err != nil {\n\t\treturn nil, errors.Wrap(err, \"partners.New()\")\n\t}\n"

// TestAuthApply_settingsFromTheSkeleton pins the new auth's settings method and
// construction on the data level: the base skeleton's for the new auth, whatever the
// first auth's hold, beside the first auth's own.
func TestAuthApply_settingsFromTheSkeleton(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// edit changes the application's data level before the command.
		edit func(t *testing.T, a *app.App)
		// want are texts the data level holds after the command, refuse texts it does not.
		want, refuse []string
		// wantHanded is the text of the statement handed, empty where none is.
		wantHanded string
		// wantDid is the data level's did line, by its opening words.
		wantDid string
	}{
		{
			name:    "an application as impulse new writes it",
			want:    []string{partnersMethod, partnersConstruction, "\t\tpartners:          partnersAuth,\n"},
			wantDid: "pkg/config/data.go: the partners auth constructed on DataConfiguration beside the staff auth (field, construction, import), ",
		},
		{
			name: "the first auth's settings the author changed: none of it reaches the new auth",
			edit: func(t *testing.T, a *app.App) {
				t.Helper()
				rewriteOnce(t, a, baseDataLevel, "\t\tSessionTimeout: env.SessionTimeout,\n\t\tMail:           sender,\n", "\t\tSessionTimeout: env.SessionTimeout / 2,\n\t\tMail:           sender,\n\t\tLabel:          \"harbor\",\n")
				rewriteOnce(t, a, baseDataLevel, "cookieKey string, sender mail.Sender) *staff.Settings {", "cookieKey string, sender mail.Sender, region string) *staff.Settings {")
				rewriteOnce(t, a, baseDataLevel, "env.staffSettings(router.Collection(), liveService, cookieKey, sender))", "env.staffSettings(router.Collection(), liveService, cookieKey, sender, \"us\"))")
			},
			want:   []string{partnersMethod, partnersConstruction},
			refuse: []string{"partners.Settings{\n\t\tCollection:     collection,\n\t\tSignals:        signals,\n\t\tCookieKey:      cookieKey,\n\t\tSessionTimeout: env.SessionTimeout / 2", "sender, \"us\"))\n\tif err != nil {\n\t\treturn nil, errors.Wrap(err, \"partners.New()\")", "sender mail.Sender, region string) *partners.Settings"},
		},
		{
			name: "an environment struct of another name: the method's receiver follows",
			edit: func(t *testing.T, a *app.App) {
				t.Helper()
				text := strings.ReplaceAll(read(t, a, baseDataLevel), "dataConfig", "levelEnv")
				writeFile(t, a, baseDataLevel, text)
			},
			want: []string{strings.Replace(partnersMethod, "func (env *dataConfig) ", "func (env *levelEnv) ", 1), partnersConstruction},
		},
		{
			name: "a sender of another name: the construction is handed, and the method is written",
			edit: func(t *testing.T, a *app.App) {
				t.Helper()
				text := read(t, a, baseDataLevel)
				text = strings.Replace(text, "\tsender, err := workspace.Open(", "\tmailer, err := workspace.Open(", 1)
				text = strings.Replace(text, "env.staffSettings(router.Collection(), liveService, cookieKey, sender))", "env.staffSettings(router.Collection(), liveService, cookieKey, mailer))", 1)
				writeFile(t, a, baseDataLevel, text)
			},
			want:       []string{partnersMethod, " *partners.Auth\n"},
			refuse:     []string{"partnersAuth, err := partners.New(", "partners:          partnersAuth"},
			wantHanded: strings.ReplaceAll(strings.TrimSuffix(partnersConstruction, "\n"), "\n\t", "\n")[1:],
			wantDid:    "pkg/config/data.go: the partners auth declared on DataConfiguration beside the staff auth (field, import), ",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := withDeskOutlet(t, newBase(t, "staff"))
			if tt.edit != nil {
				tt.edit(t, a)
				a = mustDiscover(t, a.Root)
			}
			ch := added(t, a, &Auth{Name: "partners", Outlet: "desk"})
			level := read(t, a, baseDataLevel)
			for _, want := range tt.want {
				if !strings.Contains(level, want) {
					t.Errorf("%s lacks\n%s\nin\n%s", baseDataLevel, want, level)
				}
			}
			for _, refuse := range tt.refuse {
				if strings.Contains(level, refuse) {
					t.Errorf("%s holds\n%s", baseDataLevel, refuse)
				}
			}
			var handed []Handed
			for _, h := range ch.Handed {
				if h.File == baseDataLevel {
					handed = append(handed, h)
				}
			}
			switch {
			case tt.wantHanded == "" && len(handed) > 0:
				t.Errorf("Handed = %+v, want nothing of %s", handed, baseDataLevel)
			case tt.wantHanded != "" && (len(handed) != 1 || handed[0].Text != tt.wantHanded || handed[0].What != "NewDataConfiguration does not declare sender, which the construction of the partners auth reads as the skeleton writes it, so the auth is declared on DataConfiguration and not constructed: write the construction with the application's own names, before the DataConfiguration is built, and set the field. The skeleton's:"):
				t.Errorf("Handed = %+v, want the construction %q", handed, tt.wantHanded)
			}
			if len(ch.ToRead) > 0 {
				t.Errorf("ToRead = %q, want nothing", ch.ToRead)
			}
			if tt.wantDid != "" && !slices.ContainsFunc(ch.Did, func(did string) bool { return strings.HasPrefix(did, tt.wantDid) }) {
				t.Errorf("Did lacks a line opening %q; got:\n%s", tt.wantDid, strings.Join(ch.Did, "\n"))
			}
			wellFormed(t, a, baseDataLevel)
		})
	}
}

// TestAuthApply_tenantedSettingsFromTheSkeleton pins the new auth's settings in a tenanted
// application: the tenant's declarations and directories read, as the skeleton writes an
// auth's once tenancy is laid in, and the maker of a tenant only where a tenant is made
// through the new auth.
func TestAuthApply_tenantedSettingsFromTheSkeleton(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		outlet string
		maker  bool
	}{
		{name: "an auth on an outlet that does not serve the tenant record", outlet: "desk"},
		{name: "an auth on the outlet that serves the tenant record", outlet: app.DefaultOutletName, maker: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := newBase(t, "staff")
			if _, err := (Tenancy{Table: "Tenants"}).Apply(t.Context(), a, &fakeExec{}); err != nil {
				t.Fatalf("Tenancy.Apply() error = %v", err)
			}
			a = withDeskOutlet(t, mustDiscover(t, a.Root))
			added(t, a, &Auth{Name: "partners", Outlet: tt.outlet})
			method := methodText(t, read(t, a, baseDataLevel), "partnersSettings")
			for _, want := range []string{"\t\tTenantDeclarations: app.NewTenantDeclarationReader(),\n", "\t\tTenantDirectories:  app.NewTenantDirectoryReader(),\n"} {
				if !strings.Contains(method, want) {
					t.Errorf("partnersSettings lacks %q:\n%s", want, method)
				}
			}
			if got := strings.Contains(method, "TenantMaker"); got != tt.maker {
				t.Errorf("partnersSettings names the maker: %v, want %v:\n%s", got, tt.maker, method)
			}
			wellFormed(t, a, baseDataLevel)
		})
	}
}

// TestAuthApply_mailsUnderTheOutletsApplication pins the name the new auth's mail says (the
// Application constant of its package): the name the brand declaration of the browser
// application of the outlet it serves declares, else the first auth's.
func TestAuthApply_mailsUnderTheOutletsApplication(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		outlet string
		// edit changes the application after the portal is added.
		edit func(t *testing.T, a *app.App)
		want string
	}{
		{name: "an auth for the portal mails under the portal's name", outlet: "portal", want: "Beacon Portal"},
		{
			name:   "the portal's brand declaration names it otherwise",
			outlet: "portal",
			edit: func(t *testing.T, a *app.App) {
				t.Helper()
				rewriteOnce(t, a, "web/portal/brand.json", `"name": "Beacon Portal"`, `"name": " Dockside "`)
			},
			want: "Dockside",
		},
		{
			name:   "an auth for the default outlet mails under the console's name",
			outlet: app.DefaultOutletName,
			edit: func(t *testing.T, a *app.App) {
				t.Helper()
				rewriteOnce(t, a, "web/console/brand.json", `"name": "Beacon"`, `"name": "Harbor Lights"`)
			},
			want: "Harbor Lights",
		},
		{
			name:   "a portal with no brand declaration: the first auth's name",
			outlet: "portal",
			edit: func(t *testing.T, a *app.App) {
				t.Helper()
				if err := os.Remove(a.Abs("web/portal/brand.json")); err != nil {
					t.Fatal(err)
				}
			},
			want: "Beacon",
		},
		{
			name:   "a brand declaration that names nothing: the first auth's name",
			outlet: "portal",
			edit: func(t *testing.T, a *app.App) {
				t.Helper()
				rewriteOnce(t, a, "web/portal/brand.json", `"name": "Beacon Portal"`, `"name": "  "`)
			},
			want: "Beacon",
		},
	}
	constant := regexp.MustCompile(`\bApplication\s*=\s*"([^"]*)"`)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a, _ := addPortal(t, renderedApp(t, &beaconOptions, nil), portalOutlet)
			a = mustDiscover(t, a.Root)
			if tt.edit != nil {
				tt.edit(t, a)
			}
			added(t, a, &Auth{Name: "members", Outlet: tt.outlet})
			m := constant.FindStringSubmatch(read(t, a, "pkg/auth/members/members.go"))
			if len(m) < 2 || m[1] != tt.want {
				t.Errorf("pkg/auth/members/members.go: Application = %q, want %q", m, tt.want)
			}
		})
	}
}

// writeFile writes an application's file.
func writeFile(t *testing.T, a *app.App, rel, text string) {
	t.Helper()

	if err := os.WriteFile(a.Abs(rel), []byte(text), 0o644); err != nil {
		t.Fatalf("os.WriteFile() error = %v", err)
	}
}

// TestAuthApply_constructionOnSites holds the construction impulse add auth writes on an
// application of several sites to that application's data level: it passes the union the
// data level reads (collection), and where the application names that otherwise the
// construction is handed with its text.
func TestAuthApply_constructionOnSites(t *testing.T) {
	t.Parallel()

	const rel = "pkg/config/data.go"
	t.Run("the data level as the commands wrote it: constructed", func(t *testing.T) {
		t.Parallel()

		a := skeletonSiteApp(t, nil)
		addPortalSite(t, a)
		ch := added(t, mustDiscover(t, a.Root), &Auth{Name: "partners", Outlet: "portal"})
		data := read(t, a, rel)
		if !strings.Contains(data, "env.partnersSettings(collection,") || strings.Contains(data, "partnersSettings(router.Collection()") {
			t.Errorf("%s does not construct the partners auth with the union the data level reads:\n%s", rel, data)
		}
		wellFormed(t, a, rel)
		if !slices.ContainsFunc(ch.Did, func(did string) bool {
			return strings.HasPrefix(did, rel+": the partners auth constructed on DataConfiguration")
		}) {
			t.Errorf("no did line says the partners auth is constructed: %q", ch.Did)
		}
		for _, h := range ch.Handed {
			if h.File == rel {
				t.Errorf("the construction was handed: %+v", h)
			}
		}
	})

	t.Run("the union named otherwise: handed", func(t *testing.T) {
		t.Parallel()

		a := skeletonSiteApp(t, nil)
		addPortalSite(t, a)
		rewriteRooted(t, a.Root, rel, "collection, err := Collection()", "permissions, err := Collection()")
		rewriteRooted(t, a.Root, rel, "env.staffSettings(collection,", "env.staffSettings(permissions,")
		ch := added(t, mustDiscover(t, a.Root), &Auth{Name: "partners", Outlet: "portal"})
		if !slices.ContainsFunc(ch.Handed, func(h Handed) bool {
			return h.File == rel && strings.HasPrefix(h.What, "NewDataConfiguration does not declare collection, which the construction of the partners auth reads") && strings.Contains(h.Text, "env.partnersSettings(collection,")
		}) {
			t.Errorf("the construction is not handed with its text and the name collection: %+v", ch.Handed)
		}
		if !slices.ContainsFunc(ch.Did, func(did string) bool {
			return strings.HasPrefix(did, rel+": the partners auth declared on DataConfiguration")
		}) {
			t.Errorf("no did line says the partners auth is declared: %q", ch.Did)
		}
		if data := read(t, a, rel); strings.Contains(data, "partners.New(") {
			t.Errorf("%s constructs the partners auth:\n%s", rel, data)
		}
	})
}

// TestAuthApply_tenantedSettingsOnSites holds the new auth's settings on an application of
// several sites to its outlet's site: the tenant readers are written where that site declares
// the tenant record, whichever site sorts first. An outlet of a site that declares none is
// refused (TestAuthApply_refusesASiteWithoutTheTenantRecord).
func TestAuthApply_tenantedSettingsOnSites(t *testing.T) {
	t.Parallel()

	const readers = "TenantDeclarations: app.NewTenantDeclarationReader(),"
	t.Run("an auth on the site that declares the tenant record, another site sorting first", func(t *testing.T) {
		t.Parallel()

		a := adminBeforeConsole(t, newBase(t, "staff"), withDeskOutlet)
		added(t, a, &Auth{Name: "partners", Outlet: "console/desk"})
		method := methodText(t, read(t, a, baseDataLevel), "partnersSettings")
		for _, want := range []string{"\t\t" + readers + "\n", "\t\tTenantDirectories:  app.NewTenantDirectoryReader(),\n"} {
			if !strings.Contains(method, want) {
				t.Errorf("partnersSettings lacks %q:\n%s", want, method)
			}
		}
		if strings.Contains(method, "TenantMaker") {
			t.Errorf("partnersSettings names the maker:\n%s", method)
		}
		wellFormed(t, a, baseDataLevel)
	})
}

// TestAuthApply_refusesASiteWithoutTheTenantRecord holds impulse add auth to refusing an
// outlet of a site that declares no tenant record in an application where another site
// declares one, whichever of the two sorts first, with nothing written; and to taking the
// outlet once its site declares the record.
func TestAuthApply_refusesASiteWithoutTheTenantRecord(t *testing.T) {
	t.Parallel()

	portalBesideTenantedConsole := func(t *testing.T) *app.App {
		t.Helper()

		a := skeletonSiteApp(t, nil)
		if _, err := (Tenancy{Table: "Tenants"}).Apply(t.Context(), a, &fakeExec{}); err != nil {
			t.Fatalf("Tenancy.Apply() error = %v", err)
		}
		a = mustDiscover(t, a.Root)
		addPortalSite(t, a)
		a = mustDiscover(t, a.Root)
		if p := a.Profile(); siteNames(p) != "console, portal" || !p.Sites[0].Tenanted() || p.Sites[0].TenantRecord.Name != "Tenant" || p.Sites[1].Tenanted() {
			t.Fatalf("the profile's sites are %s, want console with the tenant record Tenant, then portal with none", siteNames(p))
		}

		return a
	}
	for _, tt := range []struct {
		name, outlet string
		app          func(t *testing.T) *app.App
	}{
		{
			name:   "the site sorts after the one that declares the record",
			outlet: "portal",
			app:    portalBesideTenantedConsole,
		},
		{
			name:   "the site sorts before the one that declares the record",
			outlet: "admin",
			app: func(t *testing.T) *app.App {
				t.Helper()

				return adminBeforeConsole(t, newBase(t, "staff"), withDeskOutlet)
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := tt.app(t)
			data := read(t, a, baseDataLevel)
			exec := &fakeExec{}
			_, err := (Auth{Name: "partners", Outlet: tt.outlet}).Apply(t.Context(), a, exec)
			resources := "apps/" + tt.outlet + "/pkg/resources"
			want := "the " + tt.outlet + " outlet is on the " + tt.outlet + " site, whose resources package (" + resources + ") declares no tenant record, and the application has one: Tenant, which the console site declares (apps/console/pkg/resources/tenants.go:"
			end := "so the partners auth is not added for a site that has yet to declare it: declare Tenant in " + resources + " as the console site declares it, regenerate (go generate ./...), and run the command again. impulse check holds every site to the same tenant record (options)"
			if err == nil || !strings.Contains(err.Error(), want) || !strings.HasSuffix(err.Error(), end) {
				t.Fatalf("Apply() error = %v, want one that holds %q and ends %q", err, want, end)
			}
			if len(exec.calls) != 0 {
				t.Errorf("exec calls = %q, want none", exec.calls)
			}
			if _, err := os.Stat(a.Abs("pkg/auth/partners")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("pkg/auth/partners: Stat() error = %v, want that it does not exist", err)
			}
			if got := read(t, a, baseDataLevel); got != data {
				t.Errorf("%s changed:\n%s", baseDataLevel, got)
			}
		})
	}

	t.Run("the site declares the record: accepted", func(t *testing.T) {
		t.Parallel()

		a := portalBesideTenantedConsole(t)
		p := a.Profile()
		record := p.Sites[0].TenantRecord.File
		writeRooted(t, a.Root, path.Join(p.Sites[1].Generator.ResourcePackageDir, path.Base(record)), read(t, a, record))
		a = mustDiscover(t, a.Root)
		if p := a.Profile(); siteNames(p) != "console, portal" || !p.Sites[0].Tenanted() || !p.Sites[1].Tenanted() || p.Sites[1].TenantRecord.Name != "Tenant" {
			t.Fatalf("the profile's sites are %s, want console and portal each with the tenant record Tenant", siteNames(p))
		}
		if err := (Auth{Name: "partners", Outlet: "portal"}).Validate(a); err != nil {
			t.Errorf("Validate() error = %v, want none", err)
		}
	})
}
