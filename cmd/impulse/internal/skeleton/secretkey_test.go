package skeleton

import (
	"encoding/base64"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// developmentKey is a key every development environment template makes for the checkout:
// the variable it sets, the file the value is kept in, the two lines that make and read
// it, what a changed key costs, and a pattern that finds the key written out instead.
type developmentKey struct {
	variable string
	file     string
	make     string
	read     string
	changed  string
	constant *regexp.Regexp
}

// The application secret's first version, and the session cookie key.
var (
	developmentSecretKey = developmentKey{
		variable: "APP_SECRET_KEY_1",
		file:     ".app-secret-key.dev",
		make:     "[ -s .app-secret-key.dev ] || (umask 077 && head -c 32 /dev/urandom | base64 > .app-secret-key.dev)",
		read:     `export APP_SECRET_KEY_1="$(cat .app-secret-key.dev)"`,
		changed:  "the secrets the development database holds would no longer open",
		constant: regexp.MustCompile(`APP_SECRET_KEY(_\d+)?=["']?[A-Za-z0-9+/]{16,}`),
	}
	developmentCookieKey = developmentKey{
		variable: "APP_COOKIE_KEY",
		file:     ".app-cookie-key.dev",
		make:     "[ -s .app-cookie-key.dev ] || (umask 077 && head -c 32 /dev/urandom | base64 > .app-cookie-key.dev)",
		read:     `export APP_COOKIE_KEY="$(cat .app-cookie-key.dev)"`,
		changed:  "every restart of the development run would sign everyone out",
		constant: regexp.MustCompile(`APP_COOKIE_KEY=["']?[A-Za-z0-9+/]{16,}`),
	}
)

// TestDevelopmentSecretKeyIsMade holds the development value of the application secret
// to a key made for the checkout, in every candidate and in Lodestar. A key written in a
// template is the key of every application made from it, and no secret; the template
// makes one instead, kept in a file .gitignore ignores. Sourced as a checkout and the
// check scripts source it, from the application's root, the template sets the variable to
// 32 random bytes in Base64, the same every time, since a changed key leaves the
// development database's secrets unreadable; two checkouts get two keys; and neither the
// template nor the README holds a key.
func TestDevelopmentSecretKeyIsMade(t *testing.T) {
	t.Parallel()

	holdsDevelopmentKey(t, &developmentSecretKey)
}

// TestDevelopmentCookieKeyIsMade holds the development value of the session cookie key to
// a key made for the checkout, as the application secret's is: the application refuses to
// start without a key, a key written in a template is every application's, and a key made
// at each start signs everyone out at each restart. Sourced twice in one checkout the
// template gives one key, two checkouts get two, the key is 32 random bytes in Base64 in a
// file only its owner reads, and .gitignore ignores the file.
func TestDevelopmentCookieKeyIsMade(t *testing.T) {
	t.Parallel()

	holdsDevelopmentKey(t, &developmentCookieKey)
}

// holdsDevelopmentKey holds every candidate and Lodestar to making the key for the checkout.
func holdsDevelopmentKey(t *testing.T, key *developmentKey) {
	t.Helper()

	for name, application := range startingApplications(t) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			read := func(file string) string {
				t.Helper()

				data, err := fs.ReadFile(application, file)
				if err != nil {
					t.Fatalf("fs.ReadFile() error = %v", err)
				}

				return string(data)
			}
			template := read(".envrc.template")
			if !strings.Contains(template, "\n"+key.make+"\n"+key.read+"\n") {
				t.Fatalf(".envrc.template does not make %s for the checkout; it carries the lines\n%s\n%s", key.variable, key.make, key.read)
			}
			for _, file := range []string{".envrc.template", "README.md"} {
				if found := key.constant.FindString(read(file)); found != "" {
					t.Errorf("%s holds a key (%s...): every application made from it would use that one key", file, found[:strings.Index(found, "=")+1])
				}
			}
			ignored := false
			for line := range strings.Lines(read(".gitignore")) {
				ignored = ignored || strings.TrimSpace(line) == key.file
			}
			if !ignored {
				t.Errorf(".gitignore does not ignore %s: the checkout's key would be committed", key.file)
			}

			source := func(dir string) string {
				t.Helper()

				if err := os.WriteFile(filepath.Join(dir, ".envrc.template"), []byte(template), 0o600); err != nil {
					t.Fatalf("os.WriteFile() error = %v", err)
				}
				// The shell sources the template the test has just written, and the variable it
				// prints is named by the test's own table: nothing from outside the test reaches it.
				// nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command
				cmd := exec.CommandContext(t.Context(), "sh", "-c", `set -a; . ./.envrc.template; set +a; printf %s "$`+key.variable+`"`)
				cmd.Dir = dir
				out, err := cmd.Output()
				if err != nil {
					t.Fatalf("sourcing .envrc.template: %v", err)
				}

				return string(out)
			}
			checkout, another := t.TempDir(), t.TempDir()
			first, again, elsewhere := source(checkout), source(checkout), source(another)
			if value, err := base64.StdEncoding.DecodeString(first); err != nil || len(value) != 32 {
				t.Fatalf(".envrc.template sets %s to %d byte(s), error %v; want 32 random bytes in Base64", key.variable, len(value), err)
			}
			if first != again {
				t.Errorf("sourced a second time in one checkout, the template made another key: %s", key.changed)
			}
			if first == elsewhere {
				t.Error("two checkouts got the same key")
			}
			info, err := os.Stat(filepath.Join(checkout, key.file))
			if err != nil {
				t.Fatalf("the key file: %v", err)
			}
			if info.Mode().Perm() != 0o600 {
				t.Errorf("the key file's mode is %v, want only its owner to read it", info.Mode().Perm())
			}
		})
	}
}

// startingApplications is every candidate's files and Lodestar's, by name.
func startingApplications(t *testing.T) map[string]fs.FS {
	t.Helper()

	candidates, err := Candidates()
	if err != nil {
		t.Fatalf("Candidates() error = %v", err)
	}
	applications := map[string]fs.FS{"lodestar": os.DirFS(filepath.Join(repositoryRoot(), "lodestar"))}
	for _, candidate := range candidates {
		sub, err := FS(candidate.Name)
		if err != nil {
			t.Fatalf("FS() error = %v", err)
		}
		applications[candidate.Name] = sub
	}

	return applications
}
