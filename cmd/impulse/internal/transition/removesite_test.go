package transition

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/impulseframework/impulse/app"
)

// threeSites is the beacon application promoted to console, portal, and kiosk.
func threeSites(t *testing.T) *app.App {
	t.Helper()

	a := flatSite(t)
	if _, err := (Site{Name: "portal", Existing: "console"}).Apply(t.Context(), a, &fakeExec{}); err != nil {
		t.Fatalf("promotion: %v", err)
	}
	if _, err := (Site{Name: "kiosk"}).Apply(t.Context(), mustDiscover(t, a.Root), &fakeExec{}); err != nil {
		t.Fatalf("kiosk: %v", err)
	}

	return mustDiscover(t, a.Root)
}

func TestRemoveSiteValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		app     func(t *testing.T) *app.App
		site    string
		wantErr string
	}{
		{name: "a site of three", app: threeSites, site: "portal"},
		{name: "a site the application lacks", app: threeSites, site: "shop", wantErr: "no site named shop (the sites are console, kiosk, portal)"},
		{name: "a bad name", app: threeSites, site: "Portal", wantErr: `site name "Portal"`},
		{name: "a flat application", app: flatSite, site: "console", wantErr: "the application is flat"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := RemoveSite{Name: tt.site}.Validate(tt.app(t))
			switch {
			case tt.wantErr == "" && err != nil:
				t.Errorf("Validate() error = %v", err)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Errorf("Validate() error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

// TestRemoveSiteApply_saysTheDataLevelReadsTheSitesAddress holds the line the command
// leaves where the data level declares the removed site's address: it names the field's
// file and line, and the data level is changed no further than the command changes it
// for any site. A site whose address the data level does not declare leaves no such line.
func TestRemoveSiteApply_saysTheDataLevelReadsTheSitesAddress(t *testing.T) {
	t.Parallel()

	const declaration = "\n// siteAddresses holds the sites' addresses.\ntype siteAddresses struct {\n\tPublicURLPortal string `env:\"APP_PUBLIC_URL_PORTAL,required\"`\n}\n"
	declared := func(t *testing.T) (*app.App, int) {
		t.Helper()

		a := threeSites(t)
		data := read(t, a, "pkg/config/data.go") + declaration
		if err := os.WriteFile(a.Abs("pkg/config/data.go"), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}

		before, _, _ := strings.Cut(data, "\tPublicURLPortal")

		return mustDiscover(t, a.Root), strings.Count(before, "\n") + 1
	}

	t.Run("the site whose address it reads", func(t *testing.T) {
		t.Parallel()

		a, line := declared(t)
		ch, err := RemoveSite{Name: "portal"}.Apply(t.Context(), a, &fakeExec{})
		if err != nil {
			t.Fatalf("Apply() error = %v", err)
		}
		once(t, ch.Skipped, fmt.Sprintf("pkg/config/data.go:%d: the data level still reads the portal site's address (APP_PUBLIC_URL_PORTAL), and the site is gone: no deployment sets the variable any more, and bedrock refuses a site's address that names no site. Give each auth whose MailLoginURL takes it the address of a site that signs it in (impulse check names them, login-pages), or take the auth out; then take the field out, with its lines in the environment template and the migrate command's test", line))
		if data := read(t, a, "pkg/config/data.go"); !strings.HasSuffix(data, declaration) || !strings.Contains(data, "access.UnionCollection(consolerouter.Collection(), kioskrouter.Collection())") {
			t.Errorf("pkg/config/data.go changed beyond the union:\n%s", data)
		}
	})

	t.Run("another site", func(t *testing.T) {
		t.Parallel()

		a, _ := declared(t)
		ch, err := RemoveSite{Name: "kiosk"}.Apply(t.Context(), a, &fakeExec{})
		if err != nil {
			t.Fatalf("Apply() error = %v", err)
		}
		for _, line := range ch.Skipped {
			if strings.Contains(line, "APP_PUBLIC_URL_") {
				t.Errorf("removing the kiosk names a site's address: %s", line)
			}
		}
	})
}

func TestRemoveSiteApply(t *testing.T) {
	t.Parallel()

	a := threeSites(t)
	harness := "package integration\n\nimport _ \"example.com/acme/beacon/apps/portal/app\"\n"
	if err := os.MkdirAll(a.Abs("test/integration"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.Abs("test/integration/harness_test.go"), []byte(harness), 0o644); err != nil {
		t.Fatal(err)
	}
	exec := &fakeExec{}
	ch, err := RemoveSite{Name: "portal"}.Apply(t.Context(), a, exec)
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	wantDid := []string{
		"deleted apps/portal: the portal site's main package, handlers, router, resources, authorization suite, and browser workspace",
		"deleted cmd/generate/portalgenerator: the portal site's generator",
		"cmd/generate/generate.go: no longer runs ./portalgenerator",
		"cmd/generate/sharedgenerator/generator.go: no longer emits the shared TypeScript into the portal site",
		"pkg/config/data.go: the portal site's router collection is out of the union",
		"Procfile: removed the portal and portal-web process(es); the comments that describe them are still there",
		".github/workflows/ci.yml: rewritten from the code (without the angular-portal job)",
		"ran go generate ./...: every remaining site's generated code at its place, without the portal site's",
	}
	if strings.Join(ch.Did, "\n") != strings.Join(wantDid, "\n") {
		t.Errorf("Did = %q, want %q", ch.Did, wantDid)
	}
	// The harness that imports the site, the integration suite, the deployment, and the
	// resource declarations.
	if len(ch.Skipped) != 4 || !strings.Contains(ch.Skipped[0], "unwired: test/integration/harness_test.go") || !strings.Contains(ch.Skipped[3], "apps/portal/pkg/resources/resources.go") {
		t.Errorf("Skipped = %q", ch.Skipped)
	}
	for _, rel := range []string{"apps/portal", "cmd/generate/portalgenerator"} {
		if _, err := os.Stat(a.Abs(rel)); !os.IsNotExist(err) {
			t.Errorf("%s still exists (%v)", rel, err)
		}
	}
	if got := read(t, a, "cmd/generate/generate.go"); !strings.Contains(got, "//go:generate go run ./consolegenerator\n//go:generate go run ./kioskgenerator\n//go:generate go run ./sharedgenerator\n") {
		t.Errorf("generate.go = %q", got)
	}
	shared := read(t, a, "cmd/generate/sharedgenerator/generator.go")
	if strings.Contains(shared, "apps/portal") || !strings.Contains(shared, `GenerateTypescript("apps/console/web/console/src/app/core/service/shared"`) || !strings.Contains(shared, `GenerateTypescript("apps/kiosk/web/kiosk/src/app/core/service/shared"`) {
		t.Errorf("sharedgenerator = %q", shared)
	}
	data := read(t, a, "pkg/config/data.go")
	if strings.Contains(data, "portalrouter") || !strings.Contains(data, "access.UnionCollection(consolerouter.Collection(), kioskrouter.Collection())") {
		t.Errorf("data.go = %q", data)
	}
	procfile := read(t, a, "Procfile")
	if strings.Contains(procfile, "apps/portal") || !strings.Contains(procfile, "go run ./apps/console'") || !strings.Contains(procfile, "kiosk-web: ") {
		t.Errorf("Procfile = %q", procfile)
	}
	if workflow := read(t, a, ".github/workflows/ci.yml"); strings.Contains(workflow, "angular-portal:") || !strings.Contains(workflow, "\n  angular-console:\n") || !strings.Contains(workflow, "\n  angular-kiosk:\n") {
		t.Errorf("ci.yml = %q", workflow)
	}
	p := mustDiscover(t, a.Root).Profile()
	if p.Layout != app.LayoutSites || siteNames(p) != "console, kiosk" {
		t.Errorf("profile = %s in the %s layout", siteNames(p), p.Layout)
	}

	// Down to one site: the application keeps the sites layout, and the last site is kept.
	ch, err = RemoveSite{Name: "kiosk"}.Apply(t.Context(), mustDiscover(t, a.Root), &fakeExec{})
	if err != nil {
		t.Fatalf("Apply() down to one site error = %v", err)
	}
	if last := ch.Did[len(ch.Did)-1]; last != "the console site is the one left; the application keeps the sites layout, with the site under apps/console and the shared packages at the root" {
		t.Errorf("last Did = %q", last)
	}
	if got := read(t, a, "pkg/config/data.go"); !strings.Contains(got, "access.UnionCollection(consolerouter.Collection())") {
		t.Errorf("data.go = %q", got)
	}
	p = mustDiscover(t, a.Root).Profile()
	if p.Layout != app.LayoutSites || siteNames(p) != "console" || len(p.Shared) != 1 {
		t.Errorf("profile = %s in the %s layout, %d shared", siteNames(p), p.Layout, len(p.Shared))
	}
	for _, rel := range []string{"apps/console/main.go", "cmd/generate/consolegenerator/main.go", "cmd/generate/sharedgenerator/main.go", "pkg/sharedresources/sharedresources.go"} {
		if _, err := os.Stat(a.Abs(rel)); err != nil {
			t.Errorf("%s: missing", rel)
		}
	}
	if err := (RemoveSite{Name: "console"}).Validate(mustDiscover(t, a.Root)); err == nil || !strings.Contains(err.Error(), "the application's only site") {
		t.Errorf("Validate() of the last site error = %v", err)
	}
}

// TestRemoveSiteTakesSecretHoldersOut: the removed site's resources package leaves the
// SecretHolders of the migrate command's declaration with its import, and the deploy
// package is not named among the files that still import the site. Where the declaration
// still reads from the package elsewhere (its Features), the import stays.
func TestRemoveSiteTakesSecretHoldersOut(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// features is the declaration's Features, set after the kiosk site joins; empty
		// leaves it unset.
		features   string
		wantImport bool
	}{
		{name: "nothing else reads from the site's package"},
		{name: "the declaration's Features still reads from the site's package", features: "portalresources.Features()", wantImport: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := secretSite(t)
			if _, err := (Site{Name: "portal", Existing: "console"}).Apply(t.Context(), a, &fakeExec{}); err != nil {
				t.Fatalf("promotion: %v", err)
			}
			if _, err := (Site{Name: "kiosk"}).Apply(t.Context(), mustDiscover(t, a.Root), &fakeExec{}); err != nil {
				t.Fatalf("kiosk: %v", err)
			}
			if tt.features != "" {
				rewriteOnce(t, a, "pkg/deploy/deploy.go", "\t\tSecretHolders: ", "\t\tFeatures:      "+tt.features+",\n\t\tSecretHolders: ")
			}
			ch, err := RemoveSite{Name: "portal"}.Apply(t.Context(), mustDiscover(t, a.Root), &fakeExec{})
			if err != nil {
				t.Fatalf("Apply() error = %v", err)
			}
			if want := "pkg/deploy/deploy.go: the portal site's resources are out of the retirement of a secret version"; !slices.Contains(ch.Did, want) {
				t.Errorf("Did lacks %q; got:\n%s", want, strings.Join(ch.Did, "\n"))
			}
			deploy := read(t, a, "pkg/deploy/deploy.go")
			if want := "\t\tSecretHolders: slices.Concat(resources.SecretHolders(), sharedresources.SecretHolders(), kioskresources.SecretHolders()),\n"; !strings.Contains(deploy, want) {
				t.Errorf("pkg/deploy/deploy.go lacks %q:\n%s", want, deploy)
			}
			if got := strings.Contains(deploy, "\tportalresources \"example.com/acme/beacon/apps/portal/pkg/resources\"\n"); got != tt.wantImport {
				t.Errorf("pkg/deploy/deploy.go imports the portal site's resources: %t, want %t:\n%s", got, tt.wantImport, deploy)
			}
			assertFormatted(t, a, "pkg/deploy/deploy.go")
			if !tt.wantImport {
				for _, skipped := range ch.Skipped {
					if strings.Contains(skipped, "pkg/deploy/deploy.go") {
						t.Errorf("Skipped names the deploy package: %s", skipped)
					}
				}
			}
			if got := retirementPackages(t, a); len(got) != 3 || slices.Contains(got, "example.com/acme/beacon/apps/portal/pkg/resources") {
				t.Errorf("the retirement's packages = %q, want the two sites' left and the shared one", got)
			}
		})
	}
}
