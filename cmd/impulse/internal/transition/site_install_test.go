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

	"github.com/impulseframework/impulse/cmd/impulse/internal/brand"
)

// treeOf reads every file under a root by its root-relative path.
func treeOf(t *testing.T, dir string) map[string]string {
	t.Helper()

	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	files := map[string]string{}
	err = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			t.Fatal(err)
		}
		if d.IsDir() {
			return nil
		}
		data, err := root.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		files[p] = string(data)

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	return files
}

// bunCalls are the calls of an exec that ran bun, with the directory each ran in.
func bunCalls(exec *fakeExec) (calls, dirs []string) {
	for i, call := range exec.calls {
		if strings.HasPrefix(call, "bun ") {
			calls = append(calls, call)
			dirs = append(dirs, exec.dirs[i])
		}
	}

	return calls, dirs
}

// TestSiteApplyInstallsTheSitesPackages pins the install impulse add site makes in the new
// site's browser workspace: bun is asked for before anything is written, bun install runs
// once in the new workspace after its files are written and before its program, and no lock
// file of the first site's is carried.
func TestSiteApplyInstallsTheSitesPackages(t *testing.T) {
	t.Parallel()

	const (
		installed = "apps/portal/web: bun install installed the portal site's browser packages and wrote bun.lock"
		// marker is a line of the first site's lock file that no install writes.
		marker = "\"marker\": \"the console's own lock\""
	)

	t.Run("no bun: refused, and nothing is written", func(t *testing.T) {
		t.Parallel()

		a := skeletonSiteApp(t, nil)
		before := treeOf(t, a.Root)
		exec := &fakeExec{bun: func(_ string, args []string) ([]byte, error) {
			if args[0] == "--version" {
				return []byte("bash: line 1: bun: command not found\n"), errors.New("exit status 127")
			}

			return []byte{}, nil
		}}
		_, err := Site{Name: "portal", Existing: "console"}.Apply(t.Context(), a, exec)
		want := "bun could not run (bun --version: bash: line 1: bun: command not found exit status 127): impulse add site installs the new site's browser packages, so its workspace is committed with the bun.lock the workflows install from; install bun (https://bun.sh) or put it on PATH, and run the command again; nothing was written"
		if err == nil || !strings.HasSuffix(err.Error(), want) {
			t.Fatalf("Apply() error = %v, want %q", err, want)
		}
		if diff := cmp.Diff(before, treeOf(t, a.Root)); diff != "" {
			t.Errorf("the application changed (-before +after):\n%s", diff)
		}
		if exists(a, "apps") {
			t.Error("apps/ was written")
		}
	})

	t.Run("bun --version first, and bun install once in the new workspace, after its files and before its program", func(t *testing.T) {
		t.Parallel()

		a := skeletonSiteApp(t, nil)
		var filesThen bool
		exec := &fakeExec{bun: func(dir string, args []string) ([]byte, error) {
			if args[0] == "install" {
				filesThen = exists(a, "apps/portal/web/package.json") && exists(a, "apps/portal/web/portal/src/main.ts")
			}

			return []byte{}, nil
		}}
		ch, err := Site{Name: "portal", Existing: "console"}.Apply(t.Context(), a, exec)
		if err != nil {
			t.Fatalf("Apply() error = %v", err)
		}
		if len(exec.calls) == 0 || exec.calls[0] != "bun --version" || exec.dirs[0] != a.Root {
			t.Errorf("the first call is %q in %q, want bun --version in %s", exec.calls[:min(1, len(exec.calls))], exec.dirs[:min(1, len(exec.dirs))], a.Root)
		}
		calls, dirs := bunCalls(exec)
		if want := []string{"bun --version", "bun install"}; !slices.Equal(calls, want) {
			t.Errorf("bun calls = %q, want %q", calls, want)
		}
		if len(dirs) == 2 && dirs[1] != a.Abs("apps/portal/web") {
			t.Errorf("bun install ran in %s, want %s", dirs[1], a.Abs("apps/portal/web"))
		}
		if install, program := slices.Index(exec.calls, "bun install"), slices.Index(exec.calls, "go run ./portalgenerator"); install < 0 || program < 0 || install > program {
			t.Errorf("bun install is call %d and the site's program call %d, want the install first: %q", install, program, exec.calls)
		}
		if !filesThen {
			t.Error("bun install ran before the new workspace's files were written")
		}
		if !slices.Contains(ch.Did, installed) {
			t.Errorf("Did lacks %q: %q", installed, ch.Did)
		}
	})

	t.Run("the first site's lock file reaches no file of the new site", func(t *testing.T) {
		t.Parallel()

		for _, writes := range []bool{true, false} {
			a := skeletonSiteApp(t, func(t *testing.T, root string) {
				t.Helper()
				writeRooted(t, root, "web/bun.lock", strings.Replace(beaconLock, "\"lockfileVersion\": 1,\n", "\"lockfileVersion\": 1,\n  "+marker+",\n", 1))
			})
			const written = "{\n  \"lockfileVersion\": 1,\n  \"written\": \"by the install\"\n}\n"
			exec := &fakeExec{bun: func(dir string, args []string) ([]byte, error) {
				if args[0] == "install" && writes {
					return []byte{}, os.WriteFile(filepath.Join(dir, "bun.lock"), []byte(written), 0o644)
				}

				return []byte{}, nil
			}}
			if _, err := (Site{Name: "portal", Existing: "console"}).Apply(t.Context(), a, exec); err != nil {
				t.Fatalf("Apply() error = %v", err)
			}
			for rel, text := range treeOf(t, a.Abs("apps/portal")) {
				if strings.Contains(text, marker) {
					t.Errorf("apps/portal/%s holds the console's lock file", rel)
				}
			}
			switch got, err := os.ReadFile(a.Abs("apps/portal/web/bun.lock")); {
			case writes && string(got) != written:
				t.Errorf("apps/portal/web/bun.lock = %q (%v), want the one the install wrote", got, err)
			case !writes && !errors.Is(err, os.ErrNotExist):
				t.Errorf("apps/portal/web/bun.lock was written (%v) by no install: %q", err, got)
			}
		}
	})

	t.Run("bun install fails: the command stops with its output", func(t *testing.T) {
		t.Parallel()

		a := skeletonSiteApp(t, nil)
		exec := &fakeExec{bun: func(_ string, args []string) ([]byte, error) {
			if args[0] == "install" {
				return []byte("bun install v1.3.0\n\nerror: GET https://registry.npmjs.org/@angular/core - 503\n"), errors.New("exit status 1")
			}

			return []byte{}, nil
		}}
		_, err := Site{Name: "portal", Existing: "console"}.Apply(t.Context(), a, exec)
		want := "bun install in apps/portal/web could not install the portal site's browser packages (exit status 1), and the site is committed with the bun.lock the install writes. Nothing is committed: the tree was clean when the command started, so discard what it wrote, fix the cause and run the command again:\nbun install v1.3.0\n\nerror: GET https://registry.npmjs.org/@angular/core - 503"
		if err == nil || !strings.HasSuffix(err.Error(), want) {
			t.Fatalf("Apply() error = %v, want %q", err, want)
		}
		if slices.Contains(exec.calls, "go run ./portalgenerator") {
			t.Errorf("the site's program ran after the failed install: %q", exec.calls)
		}
	})

	t.Run("an application built against a framework checkout: nothing installed", func(t *testing.T) {
		t.Parallel()

		a := skeletonSiteApp(t, func(t *testing.T, root string) {
			t.Helper()
			data, err := os.ReadFile(filepath.Join(root, "go.mod"))
			if err != nil {
				t.Fatal(err)
			}
			writeRooted(t, root, "go.mod", string(data)+"\nreplace github.com/impulseframework/impulse => ../impulse\n")
		})
		exec := &fakeExec{}
		ch, err := Site{Name: "portal", Existing: "console"}.Apply(t.Context(), a, exec)
		if err != nil {
			t.Fatalf("Apply() error = %v", err)
		}
		if calls, _ := bunCalls(exec); len(calls) > 0 {
			t.Errorf("bun ran: %q", calls)
		}
		if exists(a, "apps/portal/web/bun.lock") {
			t.Error("apps/portal/web/bun.lock was written")
		}
		want := "apps/portal/web: no browser packages installed and no bun.lock written, since go.mod replaces the framework module with the checkout at ../impulse, whose browser packages a web root links: run ./weblib.sh local there"
		if !slices.Contains(ch.Did, want) {
			t.Errorf("Did lacks %q: %q", want, ch.Did)
		}
	})

	t.Run("a first site with no browser workspace: bun is not asked for", func(t *testing.T) {
		t.Parallel()

		a := skeletonSiteApp(t, func(t *testing.T, root string) {
			t.Helper()
			if err := os.Remove(filepath.Join(root, "web", "angular.json")); err != nil {
				t.Fatal(err)
			}
		})
		exec := &fakeExec{}
		if _, err := (Site{Name: "portal", Existing: "console"}).Apply(t.Context(), a, exec); err != nil {
			t.Fatalf("Apply() error = %v", err)
		}
		if calls, _ := bunCalls(exec); len(calls) > 0 {
			t.Errorf("bun ran: %q", calls)
		}
	})

	t.Run("the site's browser application is named for the application and the site", func(t *testing.T) {
		t.Parallel()

		a := skeletonSiteApp(t, nil)
		ch := addPortalSite(t, a)
		slots := map[string]string{
			"brand.json":                                    `"name": "%s",`,
			"public/manifest.webmanifest":                   `"short_name": "%s"`,
			"src/index.html":                                "<title>%s</title>",
			"src/app/app.component.ts":                      "title = '%s';",
			"src/app/brand.ts":                              "export const brandName = '%s';",
			"src/app/components/login/login.component.html": "<mat-card-title>%s</mat-card-title>",
		}
		for rel, slot := range slots {
			if got, want := read(t, a, "apps/portal/web/portal/"+rel), strings.Replace(slot, "%s", "Beacon Portal", 1); !strings.Contains(got, want) {
				t.Errorf("apps/portal/web/portal/%s lacks %s:\n%s", rel, want, got)
			}
			if got, want := read(t, a, "apps/console/web/console/"+rel), strings.Replace(slot, "%s", "Beacon", 1); !strings.Contains(got, want) {
				t.Errorf("apps/console/web/console/%s lacks %s:\n%s", rel, want, got)
			}
		}
		if !slices.ContainsFunc(ch.Did, func(did string) bool {
			return strings.HasPrefix(did, "apps/portal/web: the portal site's browser workspace, rendered from the skeleton under the name Beacon Portal,")
		}) {
			t.Errorf("no did line names the portal's workspace Beacon Portal: %q", ch.Did)
		}
	})

	t.Run("the site's brand is written for the server and handed to the site's own main", func(t *testing.T) {
		t.Parallel()

		a := skeletonSiteApp(t, nil)
		ch := addPortalSite(t, a)
		// The portal's main is the console's copied, so it handed the console's brand: it
		// hands the portal's now, and the console's main its own still.
		wantHolds(t, a, "apps/portal/main.go", `maintenance.Brands{"/": brand.Portal()}`)
		wantHolds(t, a, "apps/console/main.go", `maintenance.Brands{"/": brand.Console()}`)
		wantHolds(t, a, "pkg/brand/brand.go", "const PortalName = \"Beacon Portal\"\n", "func Portal() maintenance.Brand {\n", "func Console() maintenance.Brand {\n")
		if !exists(a, "pkg/brand/portal.png") {
			t.Error("pkg/brand/portal.png is not there: the server shows no logo of the portal's")
		}
		wantDid(t, ch,
			"pkg/brand: the server's brands, from every browser application's brand.json: pkg/brand/portal.png and pkg/brand/brand.go",
			"apps/portal/main.go: hands the maintenance page the brand of apps/portal/web/portal under / (brand.Portal())",
		)
		// impulse brand over the result finds every brand served and nothing to say.
		result, err := brand.Apply(t.Context(), mustDiscover(t, a.Root), &fakeExec{})
		if err != nil {
			t.Fatalf("brand.Apply() error = %v", err)
		}
		if len(result.Unserved) != 0 || len(result.Served) != 0 {
			t.Errorf("brand.Apply() handed %+v and left %q, want nothing: the site's brand is handed already", result.Served, result.Unserved)
		}
		for _, w := range result.Server {
			if w.State == brand.Left {
				t.Errorf("brand.Apply() left %s: %s", w.File, w.Note)
			}
		}
	})
}
