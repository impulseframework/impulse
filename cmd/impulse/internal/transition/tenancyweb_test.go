package transition

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/names"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton"
)

// tenancyWithBrowser is the files of an untenanted application whose console's menu
// file, configuration, routes and sign-in page are the base skeleton's, as rendered.
func tenancyWithBrowser(t *testing.T, edit func(files map[string]string)) map[string]string {
	t.Helper()

	files := tenancyFiles()
	for _, rel := range boundWebFiles {
		files["web/console/src/"+rel] = skeletonWeb(t, rel)
	}
	files["web/console/src/"+loginPageFile] = skeletonWeb(t, loginPageFile)
	if edit != nil {
		edit(files)
	}

	return files
}

// applyTenancy applies add tenancy for the table over the files.
func applyTenancy(t *testing.T, table string, files map[string]string) (*app.App, *Change) {
	t.Helper()

	a := beacon(t, files)
	ch, err := Tenancy{Table: table}.Apply(t.Context(), a, &fakeExec{})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}

	return a, ch
}

// wantContains reports each substring the file lacks, and each it must not hold.
func wantContains(t *testing.T, a *app.App, rel string, want, notWant []string) {
	t.Helper()

	got := read(t, a, rel)
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("%s lacks %q", rel, w)
		}
	}
	for _, w := range notWant {
		if strings.Contains(got, w) {
			t.Errorf("%s holds %q", rel, w)
		}
	}
}

// tenantSideStaff is the tenant's side of the staff auth in the System menu, with its
// comment, as the reference's menu file has it and the menu edit writes it.
const tenantSideStaff = "            // A tenant's accounts, groups, invitations and audit log, shown inside a tenant in\n" +
	"            // place of the ones above: the pages the library builds for the tenant's\n" +
	"            // side of the Staff auth's generated management.\n" +
	"            ...identityMenuPages(apiDescriptor, resourceMeta, { auth: 'Staff', scope: 'domain' }),\n"

// wantMenusInOrder reports a menu file whose labels are not each there once, in the
// order given.
func wantMenusInOrder(t *testing.T, rel, text string, labels ...string) {
	t.Helper()

	at := -1
	for _, label := range labels {
		if strings.Count(text, label) != 1 {
			t.Errorf("%s holds %q %d times, want once:\n%s", rel, label, strings.Count(text, label), text)

			return
		}
		next := strings.Index(text, label)
		if next < at {
			t.Errorf("%s holds %q ahead of the menus before it in %q:\n%s", rel, label, labels, text)
		}
		at = next
	}
}

// wantNoTenantPageFiles reports a file of the tenant pages in the console: the list of
// tenants, a tenant's page and the dialog a person who signed up creates their own tenant
// through are the library's, so the browser half writes no configuration of All tenants
// and no dialog of the application's own.
func wantNoTenantPageFiles(t *testing.T, a *app.App) {
	t.Helper()

	for _, rel := range []string{"web/console/src/app/configs/tenants.config.ts", "web/console/src/app/components/ui/new-tenant"} {
		if _, err := os.Stat(a.Abs(rel)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s was written (stat error %v): the tenant pages are the library's", rel, err)
		}
	}
}

// wantNoSignInPageOfItsOwn reports a file the browser half wrote of a tenant's Sign-in
// settings page of the application's own: the library draws the page, and the routes and
// the menu file place it, so nothing lies under the reference's old place for it and no
// file names its component.
func wantNoSignInPageOfItsOwn(t *testing.T, a *app.App) {
	t.Helper()

	if _, err := os.Stat(a.Abs("web/console/src/app/components/ui/sign-in")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("web/console/src/app/components/ui/sign-in/ was written (stat error %v): the library draws the tenant's Sign-in settings page", err)
	}
	var written []string
	err := filepath.WalkDir(a.Abs("web"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			written = append(written, p)
		}

		return err
	})
	if err != nil {
		t.Fatalf("filepath.WalkDir() error = %v", err)
	}
	for _, p := range written {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("os.ReadFile() error = %v", err)
		}
		if strings.Contains(filepath.Base(p), "tenant-sign-in") || strings.Contains(string(data), "tenant-sign-in") {
			t.Errorf("%s is or names a tenant sign-in page of the application's own", p)
		}
	}
}

// TestTenancyBrowser pins the browser half of add tenancy over the base skeleton's
// console: the record's menu and the record's own menu ahead of the others in the menu
// file, the tenant's side in the one System menu after the whole application's, the
// Feature flags page placed as it was, Configuration named in the frame's configuration,
// the routes in the tenant shape, the reference's, and a sign-in arriving at the root.
func TestTenancyBrowser(t *testing.T) {
	t.Parallel()

	a, ch := applyTenancy(t, "Tenants", tenancyWithBrowser(t, nil))

	menus := "web/console/src/app/app.menus.ts"
	// The Tenants menu holds the library's list of tenants and the invitation that opens on
	// it: nobody creates a tenant directly, so the menu file gains no entry that would, and
	// no dialog service for one. The invitations still waiting are listed on that page,
	// above the tenants.
	wantContains(t, a, menus, []string{
		"import {\n  identityMenuPages,\n  inviteTenantAction,\n  tenantSignInPage,\n  tenantsPage,\n} from '@impulseframework/resource-angular/identity-pages';\n",
		"export function appMenus(): Menu[] {\n  return [\n    {\n      label: 'Tenants',",
		"          entries: [\n            tenantsPage(apiDescriptor, resourceMeta, { auth: 'Staff' }),\n            inviteTenantAction(apiDescriptor, resourceMeta, { auth: 'Staff' }),\n          ],\n",
		// The tenant's side directly after the whole application's, in the one System menu.
		"            ...identityMenuPages(apiDescriptor, resourceMeta, { auth: 'Staff', scope: 'global' }),\n" + tenantSideStaff,
		"            featureFlagsPage(resourceMeta),\n",
		// The record's own menu stands directly ahead of the System menu, which closes the
		// array.
		"      label: 'Tenant',\n      groups: [{ entries: [tenantSignInPage(apiDescriptor, { auth: 'Staff' })] }],\n    },\n    {\n      label: 'System',",
		"            featureFlagsPage(resourceMeta),\n          ],\n        },\n      ],\n    },\n  ];\n}\n",
	}, []string{"label: 'People'", "New tenant", "openNewTenantDialog", "MatDialog", "Permissions.Create", "FrameActions", "place: 'outside'", "tenantsConfig", "resource-route-generator"})
	// The library's identity pages give the menu file both the auth's pages and the
	// tenant's Sign-in settings page, through one import statement, and the System menu is
	// one.
	got := read(t, a, menus)
	if strings.Count(got, "from '@impulseframework/resource-angular/identity-pages';") != 1 || strings.Count(got, "label: 'System'") != 1 {
		t.Errorf("%s repeats an import or a menu:\n%s", menus, got)
	}
	wantMenusInOrder(t, menus, got, "label: 'Tenants',", "label: 'Tenant',", "label: 'System',")
	wantNoSignInPageOfItsOwn(t, a)
	wantNoTenantPageFiles(t, a)

	wantContains(t, a, "web/console/src/app/app.config.ts", []string{
		// The name is the brand file's, as the base reads it, and stays so.
		"    provideFrame({\n      name: brandName,\n      home: 'dashboard',\n      outside: { label: 'Configuration', icon: 'settings' },\n      menus: appMenus,\n    }),\n",
		tenantedSentence,
	}, []string{untenantedSentence})

	reference, err := referenceText(TenancyReferenceCandidate, appRoutesFile)
	if err != nil {
		t.Fatal(err)
	}
	wantRoutes := strings.Replace(reference, selfServiceSentence, outsideOnlySentence, 1)
	if diff := cmp.Diff(wantRoutes, read(t, a, "web/console/src/app/app.routes.ts")); diff != "" {
		t.Errorf("routes mismatch (-want +got):\n%s", diff)
	}
	wantContains(t, a, "web/console/src/app/app.routes.ts", []string{
		"import { identityRoutes, tenantSignInRoute, tenantsRoute } from '@impulseframework/resource-angular/identity-pages';\n",
		"          tenantSignInRoute(apiDescriptor, { auth: 'Staff' }),\n",
		"          tenantsRoute(apiDescriptor, resourceMeta, { auth: 'Staff' }),\n",
	}, []string{"tenantsConfig", "resource-route-generator"})

	// The sign-in page is the base's but for the landing: the rest of it, the application's
	// name among it, is as it was.
	login := "web/console/src/" + loginPageFile
	wantLogin := strings.Replace(skeletonWeb(t, loginPageFile), `home="/dashboard"`, `home="/"`, 1)
	if diff := cmp.Diff(wantLogin, read(t, a, login)); diff != "" {
		t.Errorf("sign-in page mismatch (-want +got):\n%s", diff)
	}
	if !strings.Contains(wantLogin, `<impulse-login-methods #methods home="/" (signedIn)="go($event)" />`) {
		t.Errorf("the base skeleton's sign-in page no longer hands the sign-in component the dashboard:\n%s", wantLogin)
	}

	did := strings.Join(ch.Did, "\n")
	for _, want := range []string{
		"web/console/src/app/app.menus.ts: the tenant menus, as the reference's: Tenants (All tenants, in the place outside every tenant) and Tenant (Sign-in settings) ahead of the others, and the tenant's side of the auth's people in the System menu, after the whole application's, each showing in its place only; Feature flags, whose address has no tenant in it, is a page of the place outside every one",
		"web/console/src/app/app.config.ts: the frame names the place outside every tenant, Configuration with a gear",
		"web/console/src/app/app.routes.ts: the routes in the tenant shape, as the reference's",
		`web/console/src/app/components/login/login.component.html: a sign-in arrives at the root (home="/"), where the home guard sends the person to the place they last worked in`,
	} {
		if !strings.Contains(did, want) {
			t.Errorf("Did lacks %q:\n%s", want, did)
		}
	}
}

// Test_addImports pins how the menu file gains the reference's imports: a statement it
// holds is left, names from a module it imports names from already join that statement,
// on one line where it fits the skeletons' width and a name a line where it does not, and
// a statement of another module goes after its last import.
func Test_addImports(t *testing.T) {
	t.Parallel()

	const (
		pages = "import { identityMenuPages } from '@impulseframework/resource-angular/identity-pages';\n"
		frame = "import { Menu } from '@impulseframework/resource-angular/auth-frame';\n"
		body  = "\nexport function appMenus(): Menu[] {\n  return [];\n}\n"
	)
	tests := []struct {
		name       string
		text, want string
		imports    []string
	}{
		{
			name:    "a statement the file holds is left",
			text:    frame + pages + body,
			imports: []string{pages},
			want:    frame + pages + body,
		},
		{
			name:    "names from a module the file imports from join its statement",
			text:    frame + pages + body,
			imports: []string{"import { identityMenuPages, tenantSignInPage } from '@impulseframework/resource-angular/identity-pages';\n"},
			want:    frame + "import { identityMenuPages, tenantSignInPage } from '@impulseframework/resource-angular/identity-pages';\n" + body,
		},
		{
			name:    "a statement that would pass the width takes a name a line",
			text:    pages + frame + body,
			imports: []string{"import { tenantSignInPage, tenantSignInRoute, directoryGroupsPage } from '@impulseframework/resource-angular/identity-pages';\n"},
			want:    "import {\n  identityMenuPages,\n  tenantSignInPage,\n  tenantSignInRoute,\n  directoryGroupsPage,\n} from '@impulseframework/resource-angular/identity-pages';\n" + frame + body,
		},
		{
			name:    "a statement of another module goes after the last import",
			text:    pages + frame + body,
			imports: []string{"import { tenantsConfig } from './configs/tenants.config';\n"},
			want:    pages + frame + "import { tenantsConfig } from './configs/tenants.config';\n" + body,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if diff := cmp.Diff(tt.want, addImports(tt.text, tt.imports)); diff != "" {
				t.Errorf("addImports() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestTenancyBrowserEdited pins what is left: routes edited since the skeleton rendered
// them stay as they are and the brief says so, and a menu file that places the sign-in
// page already is not given the menus twice.
func TestTenancyBrowserEdited(t *testing.T) {
	t.Parallel()

	edited := "// the application's own routes\n"
	placed := "export const appMenus = [tenantSignInPage];\n"
	a, ch := applyTenancy(t, "Tenants", tenancyWithBrowser(t, func(files map[string]string) {
		files["web/console/src/app/app.routes.ts"] = edited
		files["web/console/src/app/app.menus.ts"] = placed
	}))
	if got := read(t, a, "web/console/src/app/app.routes.ts"); got != edited {
		t.Errorf("routes = %q, want them left", got)
	}
	if got := read(t, a, "web/console/src/app/app.menus.ts"); got != placed {
		t.Errorf("menus = %q, want them left", got)
	}
	skipped := strings.Join(ch.Skipped, "\n")
	for _, want := range []string{
		"web/console/src/app/app.routes.ts was edited since the skeleton rendered it, so it was left as it is: put the routes in the tenant shape, as the brief says",
		"web/console/src/app/app.menus.ts places the tenant's sign-in page already, so the tenant menus were left as they are",
	} {
		if !strings.Contains(skipped, want) {
			t.Errorf("Skipped lacks %q:\n%s", want, skipped)
		}
	}
}

// TestTenancyBrowserFrame pins what add tenancy does with a frame configuration the
// author changed: one that names no menus key is left and the place outside every tenant
// is handed to the agent, and one whose comment is not the skeleton's gains the place
// while its comment is left, the skeleton's words for its ending handed beside.
func TestTenancyBrowserFrame(t *testing.T) {
	t.Parallel()

	const (
		config  = "web/console/src/app/app.config.ts"
		oneLine = "provideFrame({ name: brandName, home: 'dashboard', menus: appMenus })"
		ending  = "Help, and the person's own menu. The\n    // application has no tenants, so there is one place and no switcher."
		named   = "web/console/src/app/app.config.ts: the frame names the place outside every tenant"
	)
	base := skeletonWeb(t, appConfigFile)
	for _, held := range []string{oneLine, ending, untenantedSentence} {
		if strings.Count(base, held) != 1 {
			t.Fatalf("the base skeleton's %s no longer holds %q once, which this test edits:\n%s", appConfigFile, held, base)
		}
	}
	noMenusKey := strings.Replace(base, oneLine, "provideFrame(frame)", 1)
	quotedName := strings.Replace(base, oneLine, "provideFrame({ name: 'Solo', home: 'dashboard', menus: appMenus })", 1)
	reworded := strings.Replace(base, ending, "Help and the person's own menu. There\n    // are no tenants yet, so one place and no switcher.", 1)
	tests := []struct {
		name      string
		config    string
		wantNamed bool
		// wantHolds is what the file holds once the place is named.
		wantHolds []string
		want      []Handed
	}{
		{
			name: "a frame configuration that names no menus key is left", config: noMenusKey,
			want: []Handed{{File: config, What: "provideFrame names no menus key to put the place outside every tenant beside, so it was not named; add outside: { label: 'Configuration', icon: 'settings' } to it"}},
		},
		{
			name: "a frame configuration whose comment is not the skeleton's names the place and keeps the comment", config: reworded, wantNamed: true,
			wantHolds: []string{"      name: brandName,\n      home: 'dashboard',\n      outside: { label: 'Configuration', icon: 'settings' },\n", "Help and the person's own menu. There\n    // are no tenants yet"},
			want:      []Handed{{File: config, What: "the comment over `provideFrame(...)` is not the skeleton's, so it was left as it is: where it still says the application has no tenants, so there is one place and no switcher, say what holds now. The skeleton's words for its ending:", Text: tenantedSentence}},
		},
		{
			name: "a one-line frame that names the application in quotes keeps the quoted name", config: quotedName, wantNamed: true,
			wantHolds: []string{"    provideFrame({\n      name: 'Solo',\n      home: 'dashboard',\n      outside: { label: 'Configuration', icon: 'settings' },\n      menus: appMenus,\n    }),\n", tenantedSentence},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a, ch := applyTenancy(t, "Tenants", tenancyWithBrowser(t, func(files map[string]string) {
				files[config] = tt.config
			}))
			got := read(t, a, config)
			if tt.wantNamed {
				wantContains(t, a, config, tt.wantHolds, nil)
			} else if got != tt.config {
				t.Errorf("%s = %q, want it left", config, got)
			}
			if did := strings.Join(ch.Did, "\n"); strings.Contains(did, named) != tt.wantNamed {
				t.Errorf("Did names the place outside every tenant = %t, want %t:\n%s", strings.Contains(did, named), tt.wantNamed, did)
			}
			if skipped := strings.Join(ch.Skipped, "\n"); strings.Contains(skipped, config) {
				t.Errorf("Skipped speaks of %s beside the handed edit:\n%s", config, skipped)
			}
			configHanded := slices.DeleteFunc(slices.Clone(ch.Handed), func(h Handed) bool { return h.File != config })
			if diff := cmp.Diff(tt.want, configHanded, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("the frame configuration's handed edits mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestTenancyBrowserMenus pins where the menu edit puts each of the tenant menus in a
// menu file shaped otherwise than the base skeleton's: the record's two menus go ahead of
// the application's own menus and nothing is written after them, the tenant's side takes
// the indentation of the whole application's it follows, and a file that declares no
// appMenus function, returns no array or spreads no whole-application side for the auth
// is left as it is, with its menu spec, and the edit is handed to the agent: what to put
// where, with the three blocks at the base skeleton's indentation.
func TestTenancyBrowserMenus(t *testing.T) {
	t.Parallel()

	const (
		menus  = "web/console/src/app/app.menus.ts"
		spec   = "web/console/src/" + appMenusSpecFile
		global = "            // The staff's accounts, their mailed links, sessions, failed sign-ins and audit log.\n            ...identityMenuPages(apiDescriptor, resourceMeta, { auth: 'Staff', scope: 'global' }),\n"
		ending = "  ];\n}\n"
		signIn = "    {\n      label: 'Tenant',\n      groups: [{ entries: [tenantSignInPage(apiDescriptor, { auth: 'Staff' })] }],\n    },\n"
	)
	base := skeletonWeb(t, appMenusFile)
	for _, held := range []string{global, ending} {
		if strings.Count(base, held) != 1 {
			t.Fatalf("the base skeleton's %s no longer holds %q once, which this test edits:\n%s", appMenusFile, held, base)
		}
	}
	editMenusFile := func(old, with string) func(files map[string]string) {
		return func(files map[string]string) {
			files[menus] = strings.Replace(base, old, with, 1)
		}
	}

	t.Run("the record's two menus go ahead of the application's own, and nothing is written after them", func(t *testing.T) {
		t.Parallel()

		const (
			opening = "  return [\n"
			reports = "    { label: 'Reports', groups: [] },\n"
			archive = "    { label: 'Archive', groups: [] },\n"
		)
		a, _ := applyTenancy(t, "Tenants", tenancyWithBrowser(t, func(files map[string]string) {
			files[menus] = strings.Replace(strings.Replace(base, opening, opening+reports, 1), ending, archive+ending, 1)
		}))
		got := read(t, a, menus)
		wantContains(t, a, menus, []string{
			"export function appMenus(): Menu[] {\n  return [\n    {\n      label: 'Tenants',",
			signIn + reports,
			global + tenantSideStaff,
			archive + ending,
		}, nil)
		wantMenusInOrder(t, menus, got, "label: 'Tenants',", "label: 'Tenant',", "label: 'Reports',", "label: 'System',", "label: 'Archive',")
	})

	t.Run("the tenant's side takes the indentation of the whole application's", func(t *testing.T) {
		t.Parallel()

		shallow := strings.ReplaceAll(global, "            ", "        ")
		a, _ := applyTenancy(t, "Tenants", tenancyWithBrowser(t, editMenusFile(global, shallow)))
		wantContains(t, a, menus, []string{shallow + strings.ReplaceAll(tenantSideStaff, "            ", "        ")}, nil)
	})

	const tenantsMenu = "    {\n" +
		"      label: 'Tenants',\n" +
		"      groups: [\n" +
		"        {\n" +
		"          // The tenants the application serves, on the library's page, and Invite a tenant…,\n" +
		"          // which opens the invitation on that page. Nobody creates one here: an\n" +
		"          // administrator brings an organization in by inviting one person, from that page,\n" +
		"          // which lists the invitations still waiting above the tenants, and that person's\n" +
		"          // first sign-in makes the tenant.\n" +
		"          entries: [\n" +
		"            tenantsPage(apiDescriptor, resourceMeta, { auth: 'Staff' }),\n" +
		"            inviteTenantAction(apiDescriptor, resourceMeta, { auth: 'Staff' }),\n" +
		"          ],\n" +
		"        },\n" +
		"      ],\n" +
		"    },\n"
	handed := Handed{
		File: menus,
		What: "put the tenant menus into the array `appMenus()` returns, as the reference's menu file does: the Tenants menu (All tenants) and Tenant (Sign-in settings) ahead of the others, and the tenant's side of the auth's people in the System menu. The first block below goes first in the array; the second goes directly after the spread of `identityMenuPages(apiDescriptor, resourceMeta, { auth: 'Staff', scope: 'global' })` among the System menu's entries; the third is the import statements they need: add a name to the statement the file already has for the same module, and a statement it lacks after its last import.",
		Text: "First in the array:\n" + tenantsMenu + strings.TrimSuffix(signIn, "\n") +
			"\n\nAfter the whole application's side:\n" + strings.TrimSuffix(tenantSideStaff, "\n") +
			"\n\nImports:\n" +
			"import { apiDescriptor } from '@app/service/zz_gen_api';\n" +
			"import { resourceMeta } from '@app/service/zz_gen_resources';\n" +
			"import { Menu } from '@impulseframework/resource-angular/auth-frame';\n" +
			"import { featureFlagsPage } from '@impulseframework/resource-angular/feature-flags';\n" +
			"import {\n  identityMenuPages,\n  inviteTenantAction,\n  tenantSignInPage,\n  tenantsPage,\n} from '@impulseframework/resource-angular/identity-pages';",
	}
	const (
		function = "export function appMenus(): Menu[] {\n"
		ret      = "  return [\n"
	)
	for _, held := range []string{function, ret} {
		if strings.Count(base, held) != 1 {
			t.Fatalf("the base skeleton's %s no longer holds %q once, which this test edits:\n%s", appMenusFile, held, base)
		}
	}
	for _, tt := range []struct {
		name, menus string
	}{
		{name: "a file that declares no appMenus function", menus: strings.Replace(base, function, "export const appMenus = (): Menu[] => {\n", 1)},
		{name: "a file whose appMenus returns no array", menus: strings.Replace(base, ret, "  const all: Menu[] = [\n", 1)},
		{name: "a file that spreads no whole-application side for the auth", menus: strings.Replace(base, global, "", 1)},
	} {
		t.Run(tt.name+" is left, with its spec, and the menus are handed", func(t *testing.T) {
			t.Parallel()

			baseSpec := skeletonWeb(t, appMenusSpecFile)
			a, ch := applyTenancy(t, "Tenants", tenancyWithBrowser(t, func(files map[string]string) {
				files[menus] = tt.menus
				files[spec] = baseSpec
			}))
			if got := read(t, a, menus); got != tt.menus {
				t.Errorf("menus = %q, want them left", got)
			}
			if got := read(t, a, spec); got != baseSpec {
				t.Errorf("menu spec = %q, want it left", got)
			}
			menusHanded := slices.DeleteFunc(slices.Clone(ch.Handed), func(h Handed) bool { return h.File != menus })
			if diff := cmp.Diff([]Handed{handed}, menusHanded); diff != "" {
				t.Errorf("the menu file's handed edits mismatch (-want +got):\n%s", diff)
			}
			if said := strings.Join(append(append([]string{}, ch.Did...), ch.Skipped...), "\n"); strings.Contains(said, appMenusFile) || strings.Contains(said, appMenusSpecFile) {
				t.Errorf("the brief speaks of a menu file or spec that was left as it is beside the handed edit:\n%s", said)
			}
		})
	}
}

// TestTenancyBrowserMenusSpec pins what add tenancy does to the menu file's test of a
// page the routes carry and no menu places. The base skeleton's takes the System menu
// away and lists the pages left, and once System also places the tenant's pages that
// list is wrong, so after the menus are written the test is written again as the
// reference's, which takes the record's menu away and expects All, in the record's
// words. A spec without that test, a spec whose test is the reference's already and an
// application with no spec are left without a word.
func TestTenancyBrowserMenusSpec(t *testing.T) {
	t.Parallel()

	spec := "web/console/src/" + appMenusSpecFile
	base := skeletonWeb(t, appMenusSpecFile)
	start := strings.Index(base, unplacedTestOpening)
	if start < 0 {
		t.Fatalf("the base skeleton's %s has no test %q:\n%s", appMenusSpecFile, unplacedTestOpening, base)
	}
	end := start + strings.Index(base[start:], "\n  });\n") + len("\n  });\n")
	// The reference's test in the record's words for ServiceAreas.
	wantTest := "  it('names a page the routes carry and no menu places', () => {\n" +
		"    const withoutTenants = menus().filter((menu) => menu.label !== 'Service areas');\n" +
		"    expect(unplacedPages(routes, withoutTenants).map((page) => page.label)).toEqual(['All service areas']);\n" +
		"  });\n"
	with := func(specText string) func(files map[string]string) {
		return func(files map[string]string) {
			files[spec] = specText
		}
	}
	said := func(ch *Change) string {
		return strings.Join(append(append([]string{}, ch.Did...), ch.Skipped...), "\n")
	}
	wantDid := spec + ": its test of a page the routes carry and no menu places written again as the reference's, which takes the Service areas menu away and expects All service areas: the base skeleton's takes the System menu away, which now places the service area's pages too"

	breakGlass := "      'Break glass',\n"
	if strings.Count(base[start:end], breakGlass) != 1 {
		t.Fatalf("the base skeleton's test no longer names Break glass on a line of its own, as the Directory roles start finds it:\n%s", base[start:end])
	}
	for _, tt := range []struct {
		name, spec string
	}{
		{name: "the base skeleton's test is written again as the reference's, in the record's words", spec: base},
		{name: "the base skeleton's test the Directory roles start took Break glass out of is written again the same", spec: strings.Replace(base, breakGlass, "", 1)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a, ch := applyTenancy(t, "ServiceAreas", tenancyWithBrowser(t, with(tt.spec)))
			if diff := cmp.Diff(base[:start]+wantTest+base[end:], read(t, a, spec)); diff != "" {
				t.Errorf("menu spec mismatch (-want +got):\n%s", diff)
			}
			if did := strings.Join(ch.Did, "\n"); !strings.Contains(did, wantDid) {
				t.Errorf("Did lacks %q:\n%s", wantDid, did)
			}
		})
	}

	t.Run("a spec with no such test, or with the reference's already, is left without a word", func(t *testing.T) {
		t.Parallel()

		for _, left := range []string{
			strings.Replace(base, unplacedTestOpening, "  it('names a page of its own', () => {\n", 1),
			base[:start] + wantTest + base[end:],
		} {
			a, ch := applyTenancy(t, "ServiceAreas", tenancyWithBrowser(t, with(left)))
			if got := read(t, a, spec); got != left {
				t.Errorf("menu spec = %q, want it left", got)
			}
			if got := said(ch); strings.Contains(got, appMenusSpecFile) {
				t.Errorf("the brief speaks of a menu spec that was left as it is:\n%s", got)
			}
		}
	})

	t.Run("a test of that name laid out otherwise is left, and the reference's is handed", func(t *testing.T) {
		t.Parallel()

		otherwise := strings.Replace(base, unplacedTestOpening, "  it(\"names a page the routes carry and no menu places\", () => {\n", 1)
		a, ch := applyTenancy(t, "ServiceAreas", tenancyWithBrowser(t, with(otherwise)))
		if got := read(t, a, spec); got != otherwise {
			t.Errorf("menu spec = %q, want it left", got)
		}
		want := []Handed{{
			File: spec,
			What: "its test named 'names a page the routes carry and no menu places' is not laid out as the skeleton writes it, so it was left as it is: make it this one, which takes the Service areas menu away and expects All service areas.",
			Text: wantTest,
		}}
		specHanded := slices.DeleteFunc(slices.Clone(ch.Handed), func(h Handed) bool { return h.File != spec })
		if diff := cmp.Diff(want, specHanded); diff != "" {
			t.Errorf("the spec's handed edits mismatch (-want +got):\n%s", diff)
		}
		if got := said(ch); strings.Contains(got, appMenusSpecFile) {
			t.Errorf("the brief speaks of the spec beside the handed edit:\n%s", got)
		}
	})

	t.Run("an application with no spec gets none", func(t *testing.T) {
		t.Parallel()

		a, ch := applyTenancy(t, "ServiceAreas", tenancyWithBrowser(t, nil))
		if _, err := os.Stat(a.Abs(spec)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s was written where the application had none (stat error %v)", spec, err)
		}
		if got := said(ch); strings.Contains(got, appMenusSpecFile) {
			t.Errorf("the brief speaks of a menu spec the application does not have:\n%s", got)
		}
	})

	t.Run("the reference's spec holds the test once, and one without it is an error", func(t *testing.T) {
		t.Parallel()

		reference, err := referenceText(tenancyAdminCandidate, appMenusSpecFile)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Count(reference, unplacedTestOpening); got != 1 {
			t.Fatalf("the %s skeleton's %s holds the test %d times, want once:\n%s", tenancyAdminCandidate, appMenusSpecFile, got, reference)
		}
		cut := strings.Replace(reference, unplacedTestOpening, "", 1)
		if _, err := unplacedTest(cut); err == nil || !strings.Contains(err.Error(), "names a page the routes carry and no menu places") {
			t.Errorf("unplacedTest() over a reference without the test, error = %v, want it to name the test", err)
		}
	})
}

// TestTenancyBrowserDialogsSpec pins what add tenancy does to the test of the dialogs.
// The base skeleton's test expects the dialog that invites a person to ask for no place,
// and once there are tenants that dialog asks for the tenant, so a test still as the
// skeleton rendered it, for the console's auth, is written again as the tenanted
// skeleton's, which has no test of that dialog. A test of the application's own is left
// and the brief says what it must expect; an application with no such test, or with the
// tenanted skeleton's already, is left without a word.
func TestTenancyBrowserDialogsSpec(t *testing.T) {
	t.Parallel()

	spec := "web/console/src/" + appDialogsSpecFile
	base := skeletonWeb(t, appDialogsSpecFile)
	reference, err := referenceText(TenancyReferenceCandidate, appDialogsSpecFile)
	if err != nil {
		t.Fatal(err)
	}
	// The reference's test names no tenant and no auth, so in the record's words and for
	// any auth it is the reference's as it is.
	for _, word := range []string{"tenant", "Tenant", "Staff", "staff"} {
		if strings.Contains(reference, word) {
			t.Fatalf("the %s skeleton's %s holds %q, which this test expects it not to:\n%s", TenancyReferenceCandidate, appDialogsSpecFile, word, reference)
		}
	}
	with := func(specText string) func(files map[string]string) {
		return func(files map[string]string) {
			files[spec] = specText
		}
	}
	said := func(ch *Change) string {
		return strings.Join(append(append([]string{}, ch.Did...), ch.Skipped...), "\n")
	}
	wantDid := spec + ": written again as the tenanted skeleton's, which has no test of the dialog that invites a person: the base skeleton's test expects that dialog to ask for no place, and with service areas it asks for the service area"

	t.Run("the skeleton's test is written again as the tenanted skeleton's, in the record's words", func(t *testing.T) {
		t.Parallel()

		a, ch := applyTenancy(t, "ServiceAreas", tenancyWithBrowser(t, with(base)))
		if diff := cmp.Diff(reference, read(t, a, spec)); diff != "" {
			t.Errorf("dialogs test mismatch (-want +got):\n%s", diff)
		}
		if did := strings.Join(ch.Did, "\n"); !strings.Contains(did, wantDid) {
			t.Errorf("Did does not say the dialogs test was written again:\n%s", did)
		}
	})

	t.Run("the skeleton's test as impulse new renders it for another auth is written again for that auth", func(t *testing.T) {
		t.Parallel()

		a, ch := applyTenancy(t, "ServiceAreas", tenancyWithBrowser(t, func(files map[string]string) {
			for _, rel := range boundWebFiles {
				files["web/console/src/"+rel] = names.Rename(files["web/console/src/"+rel], skeleton.PlaceholderAuth, "people")
			}
			files[spec] = names.Rename(base, skeleton.PlaceholderAuth, "people")
		}))
		got := read(t, a, spec)
		if diff := cmp.Diff(reference, got); diff != "" {
			t.Errorf("dialogs test mismatch (-want +got):\n%s", diff)
		}
		for _, placeholder := range []string{"Staff", "staff", "STAFF"} {
			if strings.Contains(got, placeholder) {
				t.Errorf("%s names the placeholder %q", spec, placeholder)
			}
		}
		if did := strings.Join(ch.Did, "\n"); !strings.Contains(did, wantDid) {
			t.Errorf("Did does not say the dialogs test was written again:\n%s", did)
		}
	})

	t.Run("a test of the application's own is left, and the brief says what it must expect", func(t *testing.T) {
		t.Parallel()

		own := "// the application's own dialogs test\n"
		a, ch := applyTenancy(t, "ServiceAreas", tenancyWithBrowser(t, with(own)))
		if got := read(t, a, spec); got != own {
			t.Errorf("dialogs test = %q, want it left", got)
		}
		if skipped := strings.Join(ch.Skipped, "\n"); !strings.Contains(skipped, spec+" was edited since the skeleton rendered it, so it was left as it is: the dialog that invites a person now asks for the service area, so a test that expects it to ask for no place, as the base skeleton's does, fails until it expects the service area or is taken out") {
			t.Errorf("Skipped does not say what the dialogs test must expect:\n%s", skipped)
		}
	})

	t.Run("no such test, or the tenanted skeleton's already, is left without a word", func(t *testing.T) {
		t.Parallel()

		a, ch := applyTenancy(t, "ServiceAreas", tenancyWithBrowser(t, nil))
		if _, err := os.Stat(a.Abs(spec)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s was written where the application had none (stat error %v)", spec, err)
		}
		if got := said(ch); strings.Contains(got, appDialogsSpecFile) {
			t.Errorf("the brief speaks of a dialogs test the application does not have:\n%s", got)
		}

		a, ch = applyTenancy(t, "ServiceAreas", tenancyWithBrowser(t, with(reference)))
		if diff := cmp.Diff(reference, read(t, a, spec)); diff != "" {
			t.Errorf("dialogs test mismatch (-want +got):\n%s", diff)
		}
		if got := said(ch); strings.Contains(got, appDialogsSpecFile) {
			t.Errorf("the brief speaks of a dialogs test that was left as it is:\n%s", got)
		}
	})
}

// TestTenancyBrowserAuth pins the browser half for an application whose auth is not the
// skeletons' placeholder, as impulse new --auth people renders the base: the routes are
// found as rendered and written in the tenant shape, and the menus ask the library for
// the auth's pages, the tenant's Sign-in settings page among them, and speak of it.
// Nothing the step writes names the placeholder.
func TestTenancyBrowserAuth(t *testing.T) {
	t.Parallel()

	a, ch := applyTenancy(t, "ServiceAreas", tenancyWithBrowser(t, func(files map[string]string) {
		for _, rel := range boundWebFiles {
			files["web/console/src/"+rel] = names.Rename(files["web/console/src/"+rel], skeleton.PlaceholderAuth, "people")
		}
	}))
	src := "web/console/src/app/"
	placeholder := []string{"Staff", "staff", "STAFF"}

	wantNoTenantPageFiles(t, a)

	reference, err := referenceText(TenancyReferenceCandidate, appRoutesFile)
	if err != nil {
		t.Fatal(err)
	}
	tn := Tenancy{Table: "ServiceAreas"}
	wantRoutes := tn.inRecordWords(appRoutesFile, names.Rename(strings.Replace(reference, selfServiceSentence, outsideOnlySentence, 1), skeleton.PlaceholderAuth, "people"))
	if diff := cmp.Diff(wantRoutes, read(t, a, src+"app.routes.ts")); diff != "" {
		t.Errorf("routes mismatch (-want +got):\n%s", diff)
	}
	wantContains(t, a, src+"app.routes.ts", []string{
		"// The people's accounts across the whole application",
		"...identityRoutes(apiDescriptor, resourceMeta, { auth: 'People', scope: 'global' }),",
		"...identityRoutes(apiDescriptor, resourceMeta, { auth: 'People', scope: 'domain' }).map(underTenant),",
		"tenantSignInRoute(apiDescriptor, { auth: 'People' }),",
		"tenantsRoute(apiDescriptor, resourceMeta, { auth: 'People' }),",
	}, placeholder)
	wantContains(t, a, src+"app.menus.ts", []string{
		"side of the People auth's generated management.",
		"...identityMenuPages(apiDescriptor, resourceMeta, { auth: 'People', scope: 'domain' }),",
		// The tenant's side follows the whole application's, in the System menu.
		"            ...identityMenuPages(apiDescriptor, resourceMeta, { auth: 'People', scope: 'global' }),\n" + names.Rename(tenantSideStaff, skeleton.PlaceholderAuth, "people"),
		"groups: [{ entries: [tenantSignInPage(apiDescriptor, { auth: 'People' })] }],",
		"tenantsPage(apiDescriptor, resourceMeta, { auth: 'People' }),",
		"inviteTenantAction(apiDescriptor, resourceMeta, { auth: 'People' }),",
	}, placeholder)

	if skipped := strings.Join(ch.Skipped, "\n"); strings.Contains(skipped, "web/console/") {
		t.Errorf("Skipped speaks of the browser, which was as impulse new rendered it:\n%s", skipped)
	}
	if did := strings.Join(ch.Did, "\n"); !strings.Contains(did, "the people auth's people across the application") {
		t.Errorf("Did does not name the people auth in the routes it wrote:\n%s", did)
	}
}

// TestConsoleAuth pins whose people the console's pages are taken to be: the auth its
// routes ask the library's pages of, else the one its menu file asks them of, else the
// one the site signs its people in through, else the skeletons' placeholder.
func TestConsoleAuth(t *testing.T) {
	t.Parallel()

	const (
		source  = "web/console/src"
		asks    = "...identityRoutes(apiDescriptor, resourceMeta, { auth: 'Partners', scope: 'global' }),\n"
		menuAsk = "...identityMenuPages(apiDescriptor, resourceMeta, { auth: 'Members', scope: 'global' }),\n"
	)
	signsIn := &app.Site{Default: app.Outlet{Auth: &app.OutletAuth{ImportPath: "example.com/acme/beacon/pkg/auth/people"}}}
	tests := []struct {
		name  string
		files map[string]string
		site  *app.Site
		want  string
	}{
		{
			name:  "the auth the routes ask the library's pages of",
			files: map[string]string{source + "/" + appRoutesFile: asks, source + "/" + appMenusFile: menuAsk},
			site:  signsIn,
			want:  "partners",
		},
		{
			name:  "the auth the menu file asks them of, where the routes ask for none",
			files: map[string]string{source + "/" + appRoutesFile: "// the application's own routes\n", source + "/" + appMenusFile: menuAsk},
			site:  signsIn,
			want:  "members",
		},
		{
			name: "the auth the site signs its people in through, where neither file asks",
			site: signsIn,
			want: "people",
		},
		{
			name: "the placeholder, where the site binds no auth",
			site: &app.Site{},
			want: skeleton.PlaceholderAuth,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			files := tenancyFiles()
			for rel, text := range tt.files {
				files[rel] = text
			}
			if got := consoleAuth(beacon(t, files), tt.site, source); got != tt.want {
				t.Errorf("consoleAuth() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestTenancyBrowserSignIn pins what add tenancy does with a sign-in page that is not as
// the base skeleton rendered it: one that arrives at the root already is left without a
// word, and one that names another landing, binds it, or draws no sign-in component is
// left as it is and told what to change.
func TestTenancyBrowserSignIn(t *testing.T) {
	t.Parallel()

	const (
		rel    = "web/console/src/" + loginPageFile
		advice = `so it was left as it is: have a sign-in arrive at the root (home="/" on impulse-login-methods), where the home guard sends the person to the place they last worked in`
	)
	tests := []struct {
		name string
		page string
		// skipped is what Skipped says of the page; empty where nothing is said.
		skipped string
	}{
		{
			name: "a page that arrives at the root already",
			page: `<impulse-login-methods #methods home="/" [labels]="labels" (signedIn)="go($event)" />` + "\n",
		},
		{
			name: "a page that names no landing arrives at the root, the component's own",
			page: `<impulse-login-methods (signedIn)="go($event)" />` + "\n",
		},
		{
			name:    "a page that names another landing",
			page:    `<impulse-login-methods #methods home="/orders" (signedIn)="go($event)" />` + "\n",
			skipped: rel + ` hands the sign-in component another landing than the skeleton rendered (home="/orders"), ` + advice,
		},
		{
			name:    "the skeleton's landing on a component edited since",
			page:    `<impulse-login-methods #methods home="/dashboard" [labels]="labels" (signedIn)="go($event)" />` + "\n",
			skipped: rel + ` hands the sign-in component another landing than the skeleton rendered (home="/dashboard"), ` + advice,
		},
		{
			name:    "a landing the page binds",
			page:    `<impulse-login-methods #methods [home]="home" (signedIn)="go($event)" />` + "\n",
			skipped: rel + ` hands the sign-in component another landing than the skeleton rendered ([home]="home"), ` + advice,
		},
		{
			name:    "a page of the application's own",
			page:    "<form>the application's own sign-in</form>\n",
			skipped: rel + " draws no impulse-login-methods, " + advice,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a, ch := applyTenancy(t, "Tenants", tenancyWithBrowser(t, func(files map[string]string) {
				files[rel] = tt.page
			}))
			if got := read(t, a, rel); got != tt.page {
				t.Errorf("sign-in page = %q, want it left as %q", got, tt.page)
			}
			if did := strings.Join(ch.Did, "\n"); strings.Contains(did, loginPageFile) {
				t.Errorf("Did speaks of the sign-in page:\n%s", did)
			}
			skipped := strings.Join(ch.Skipped, "\n")
			switch {
			case tt.skipped == "" && strings.Contains(skipped, loginPageFile):
				t.Errorf("Skipped speaks of the sign-in page:\n%s", skipped)
			case !strings.Contains(skipped, tt.skipped):
				t.Errorf("Skipped lacks %q:\n%s", tt.skipped, skipped)
			}
		})
	}
}

// TestTenancyWords pins the record's words as the screen shows them and inside a
// sentence: a record whose name ends in a plural acronym keeps its letters where there
// are several, and a record of two words is spelled as before.
func TestTenancyWords(t *testing.T) {
	t.Parallel()

	tests := []struct {
		table                                          string
		wantOne, wantMany, wantOneLower, wantManyLower string
	}{
		{table: "PartnerAPIs", wantOne: "Partner api", wantMany: "Partner APIs", wantOneLower: "partner api", wantManyLower: "partner APIs"},
		{table: "ServiceAreas", wantOne: "Service area", wantMany: "Service areas", wantOneLower: "service area", wantManyLower: "service areas"},
	}
	for _, tt := range tests {
		t.Run(tt.table, func(t *testing.T) {
			t.Parallel()

			tn := Tenancy{Table: tt.table}
			got := []string{tn.one(), tn.many(), tn.oneLower(), tn.manyLower()}
			want := []string{tt.wantOne, tt.wantMany, tt.wantOneLower, tt.wantManyLower}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("one(), many(), oneLower(), manyLower() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestTenancyBrowserRecordWords pins the record's words in everything the browser half
// writes, for a record of two words: every name the generator derives from the record
// (its resources, the routes, the route parameter) and every word the screen shows. The
// tenant pages are the library's, which reads the record's words from the generated
// description: no file is written for them.
func TestTenancyBrowserRecordWords(t *testing.T) {
	t.Parallel()

	a, ch := applyTenancy(t, "ServiceAreas", tenancyWithBrowser(t, nil))
	src := "web/console/src/app/"

	// The library draws the service area's Sign-in settings page and the list of service
	// areas from the generated description, which carries the record's names; the menu
	// file and the routes place them, and nothing of them is the application's own.
	wantNoSignInPageOfItsOwn(t, a)
	wantNoTenantPageFiles(t, a)
	wantContains(t, a, src+"app.menus.ts", []string{
		"      label: 'Service areas',",
		"          entries: [\n            tenantsPage(apiDescriptor, resourceMeta, { auth: 'Staff' }),\n            inviteTenantAction(apiDescriptor, resourceMeta, { auth: 'Staff' }),\n          ],",
		"      label: 'Service area',\n      groups: [{ entries: [tenantSignInPage(apiDescriptor, { auth: 'Staff' })] }],",
	}, []string{"Resources.Tenants", "New service area", "Permissions.Create", "tenantsConfig"})
	wantContains(t, a, src+"app.routes.ts", []string{
		"// The tenant segment, service-areas/:serviceAreaID, mirroring the API's",
		"          tenantsRoute(apiDescriptor, resourceMeta, { auth: 'Staff' }),\n",
		"          tenantSignInRoute(apiDescriptor, { auth: 'Staff' }),\n",
	}, []string{"tenants/:tenantID", "tenantsConfig"})

	did := strings.Join(ch.Did, "\n")
	// The generator expects the record in the file named for it in snake case.
	if !strings.Contains(did, "pkg/resources/service_areas.go: the ServiceArea resource struct") {
		t.Errorf("Did does not write the record into service_areas.go:\n%s", did)
	}
	if !strings.Contains(did, "Service areas (All service areas, in the place outside every service area)") || !strings.Contains(did, "Service area (Sign-in settings)") {
		t.Errorf("Did does not speak of service areas:\n%s", did)
	}
}

// TestRecordWordsInCode pins what the rename does to a TypeScript file that is not a
// spec: the record's word is renamed in the text of its string literals, quoted or
// template, since that is where a component holds a sentence it says from its code, and
// nowhere else: not in its code, not in a template literal's expressions, not in its
// comments, and not where a literal holds a name in code or the directory's own word.
func TestRecordWordsInCode(t *testing.T) {
	t.Parallel()

	tn := Tenancy{Table: "ServiceAreas"}
	for _, tt := range []struct {
		name string
		in   string
		want string
	}{
		{
			name: "a template literal's sentence, around its expression",
			in:   "words: `${this.nameOf(directory)} will no longer be this tenant's directory, and it is free for another tenant.`,",
			want: "words: `${this.nameOf(directory)} will no longer be this service area's directory, and it is free for another service area.`,",
		},
		{
			name: "a quoted sentence, single and double, one and many",
			in:   "title = 'Remove this tenant?';\nhint = \"The tenant's people keep their roles in other tenants.\";\nheading = 'Tenant and directory';",
			want: "title = 'Remove this service area?';\nhint = \"The service area's people keep their roles in other service areas.\";\nheading = 'Service area and directory';",
		},
		{
			name: "an expression is code, and a literal inside it is a literal",
			in:   "return `${this.tenant.value()?.name ?? 'this tenant'} has no directory. Ask the tenant's administrator.`;",
			want: "return `${this.tenant.value()?.name ?? 'this service area'} has no directory. Ask the service area's administrator.`;",
		},
		{
			name: "an expression that holds braces and a template literal of its own",
			in:   "return `Open to ${names.map((n) => { return `the tenant ${n}`; }).join(', ')} and to no other tenant.`;",
			want: "return `Open to ${names.map((n) => { return `the service area ${n}`; }).join(', ')} and to no other service area.`;",
		},
		{
			name: "the code and its comments are left, and an apostrophe in a comment opens no literal",
			in:   "/** The tenant's row: a tenant has one. */\ntenant = resource({ params: () => ({ tenant: this.tenantID() }) });\n// the tenant's name, or 'this tenant'\nlabel = 'Every tenant';",
			want: "/** The tenant's row: a tenant has one. */\ntenant = resource({ params: () => ({ tenant: this.serviceAreaID() }) });\n// the tenant's name, or 'this tenant'\nlabel = 'Every service area';",
		},
		{
			name: "a name in code that a literal holds is left, and so is the directory's own word",
			in:   "selector: 'app-tenant-sign-in',\ntemplateUrl: './tenant-sign-in.component.html',\nazure: 'Microsoft Entra tenant',\nhint: 'Its tenant id, as Microsoft shows it.',",
			want: "selector: 'app-tenant-sign-in',\ntemplateUrl: './tenant-sign-in.component.html',\nazure: 'Microsoft Entra tenant',\nhint: 'Its tenant id, as Microsoft shows it.',",
		},
		{
			name: "an escaped quote does not end a literal",
			in:   "a = 'the tenant\\'s own';\nb = `a \\` in a tenant ${x} \\${tenant}`;",
			want: "a = 'the service area\\'s own';\nb = `a \\` in a service area ${x} \\${service area}`;",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tn.inRecordWords("app/components/ui/sign-in/tenant-sign-in.component.ts", tt.in); got != tt.want {
				t.Errorf("inRecordWords() =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

// TestWithoutUnplacedTest pins the helper that takes the menu file's test of a page the
// routes carry and no menu places out of a spec: the test goes with the blank line before
// it, the tests around it keep one blank line between them, and a spec without it comes
// back as it was.
func TestWithoutUnplacedTest(t *testing.T) {
	t.Parallel()

	base := skeletonWeb(t, appMenusSpecFile)
	if !strings.Contains(base, unplacedTestOpening) {
		t.Fatalf("the base skeleton's %s has no test %q:\n%s", appMenusSpecFile, unplacedTestOpening, base)
	}
	got, held := withoutUnplacedTest(base)
	if !held || strings.Contains(got, "names a page the routes carry and no menu places") || !strings.Contains(got, "places every page the routes carry") || !strings.HasSuffix(got, "  });\n});\n") {
		t.Errorf("withoutUnplacedTest(the base skeleton's spec) = %t,\n%s\nwant it without that test alone, ending with the describe's close", held, got)
	}

	followed := "describe('appMenus', () => {\n" +
		"  it('places every page the routes carry', () => {\n" +
		"    expect(1).toBe(1);\n" +
		"  });\n" +
		"\n" +
		unplacedTestOpening +
		"    expect(2).toBe(2);\n" +
		"  });\n" +
		"\n" +
		"  it('draws the bar', () => {\n" +
		"    expect(3).toBe(3);\n" +
		"  });\n" +
		"});\n"
	want := "describe('appMenus', () => {\n" +
		"  it('places every page the routes carry', () => {\n" +
		"    expect(1).toBe(1);\n" +
		"  });\n" +
		"\n" +
		"  it('draws the bar', () => {\n" +
		"    expect(3).toBe(3);\n" +
		"  });\n" +
		"});\n"
	if got, held := withoutUnplacedTest(followed); !held || got != want {
		t.Errorf("withoutUnplacedTest(a spec another test follows) = %t,\n%s\nwant\n%s", held, got, want)
	}

	if got, held := withoutUnplacedTest(want); held || got != want {
		t.Errorf("withoutUnplacedTest(a spec without the test) = %t,\n%s\nwant it as it was", held, got)
	}
}
