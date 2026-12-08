package transition

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/impulseframework/impulse/app"
)

const smallAngular = `{
  "version": 1,
  "projects": {
    "console": {
      "root": "console",
      "architect": {
        "build": {
          "options": {
            "outputPath": "dist/console",
            "index": "console/src/index.html"
          }
        },
        "serve": {
          "options": {
            "servePath": "/",
            "proxyConfig": "console/proxy.conf.js"
          },
          "configurations": {
            "development": {
              "port": 4300,
              "buildTarget": "console:build:development"
            }
          }
        }
      }
    },
    "other": {
      "root": "other"
    }
  }
}
`

// portalEntry is smallAngular's console entry added as the portal project, served under
// /portal on port 4302.
const portalEntry = `{
      "root": "portal",
      "architect": {
        "build": {
          "options": {
            "baseHref": "/portal/",
            "outputPath": "dist/portal",
            "index": "portal/src/index.html"
          }
        },
        "serve": {
          "options": {
            "servePath": "/portal",
            "proxyConfig": "portal/proxy.conf.js"
          },
          "configurations": {
            "development": {
              "port": 4302,
              "buildTarget": "portal:build:development"
            }
          }
        }
      }
    }`

func TestCloneAngularProject(t *testing.T) {
	t.Parallel()

	const consoleEnd, otherEnd = "    },\n    \"other\": {", "      \"root\": \"other\"\n    }"
	// changed is the workspace with its console project changed since the skeleton
	// declared it: another output path and port. The project added follows the entry it
	// is given, never the console's.
	changed := strings.Replace(strings.Replace(smallAngular, `"outputPath": "dist/console"`, `"outputPath": "dist/own"`, 1), `"port": 4300`, `"port": 4310`, 1)
	tests := []struct {
		name            string
		data            string
		from, after, to string
		port            int
		want            string
		wantErr         string
	}{
		{
			name: "after the named project",
			data: smallAngular, from: "console", after: "console", to: "portal", port: 4302,
			want: strings.Replace(smallAngular, consoleEnd, "    },\n    \"portal\": "+portalEntry+",\n    \"other\": {", 1),
		},
		{
			name: "from the entry given, whatever the workspace's own project holds",
			data: changed, from: "console", after: "console", to: "portal", port: 4311,
			want: strings.Replace(changed, consoleEnd, "    },\n    \"portal\": "+strings.Replace(portalEntry, "4302", "4311", 1)+",\n    \"other\": {", 1),
		},
		{
			name: "after the last project where the named one is missing",
			data: smallAngular, from: "console", after: "admin", to: "portal", port: 4302,
			want: strings.Replace(smallAngular, otherEnd, otherEnd+",\n    \"portal\": "+portalEntry, 1),
		},
		{
			name: "the target project exists",
			data: smallAngular, from: "console", after: "console", to: "other",
			wantErr: `project "other" already exists`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := cloneAngularProject([]byte(tt.data), angularEntry(t, smallAngular, tt.from), tt.from, tt.after, tt.to, tt.port)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("cloneAngularProject() error = %v, want %q", err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("cloneAngularProject() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, string(got)); diff != "" {
				t.Errorf("cloneAngularProject() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// angularEntry is the entry of the named project in an angular.json, as written.
func angularEntry(t *testing.T, data, name string) []byte {
	t.Helper()

	_, _, member, err := angularProject([]byte(data), name)
	if err != nil {
		t.Fatal(err)
	}

	return []byte(data)[member.Value.Start:member.Value.End]
}

func TestRemoveAngularProject(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		project string
		want    string
		wantErr string
	}{
		{
			name:    "the last project takes the comma before it",
			project: "other",
			want: strings.Replace(smallAngular, `    },
    "other": {
      "root": "other"
    }
`, "    }\n", 1),
		},
		{
			name:    "the first project takes its own comma",
			project: "console",
			want: `{
  "version": 1,
  "projects": {
    "other": {
      "root": "other"
    }
  }
}
`,
		},
		{name: "a project the workspace lacks", project: "portal", wantErr: `project "portal" not found`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := removeAngularProject([]byte(smallAngular), tt.project)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("removeAngularProject() error = %v, want %q", err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("removeAngularProject() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, string(got)); diff != "" {
				t.Errorf("removeAngularProject() diff (-want +got):\n%s", diff)
			}
		})
	}
}

func TestMountAngularProject(t *testing.T) {
	t.Parallel()

	const workspace = `{
  "projects": {
    "console": {
      "root": "console",
      "architect": {
        "build": {
          "options": {
            "outputPath": "dist/console",
            "index": "console/src/index.html"
          }
        },
        "serve": {
          "options": {
            "servePath": "/",
            "proxyConfig": "console/proxy.conf.js"
          }
        }
      }
    },
    "portal": {
      "root": "portal",
      "architect": {
        "build": {
          "options": {
            "outputPath": "dist/portal",
            "baseHref": "/portal/"
          }
        },
        "serve": {
          "options": {
            "servePath": "/portal",
            "proxyConfig": "portal/proxy.conf.js"
          }
        }
      }
    }
  }
}
`
	tests := []struct {
		name        string
		project     string
		mount       string
		wantErr     string
		wantContain []string
		wantAbsent  []string
	}{
		{
			name: "the console gains a base href and a serve path under its mount", project: "console", mount: "/console",
			wantContain: []string{
				"            \"baseHref\": \"/console/\",\n            \"outputPath\": \"dist/console\",",
				`"servePath": "/console",`,
				`"baseHref": "/portal/"`,
				`"servePath": "/portal",`,
			},
			wantAbsent: []string{`"servePath": "/",`},
		},
		{
			name: "a project already under a path has both values replaced", project: "portal", mount: "/members",
			wantContain: []string{`"baseHref": "/members/"`, `"servePath": "/members",`, `"servePath": "/",`},
			wantAbsent:  []string{"/portal/", `"servePath": "/portal"`},
		},
		{
			name: "an unknown project", project: "kiosk", mount: "/kiosk",
			wantErr: `project "kiosk" not found in angular.json`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			out, err := mountAngularProject([]byte(workspace), tt.project, tt.mount)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("mountAngularProject() error = %v, want %q", err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("mountAngularProject() error = %v", err)
			}
			if !json.Valid(out) {
				t.Fatalf("the result is not JSON:\n%s", out)
			}
			for _, want := range tt.wantContain {
				if !strings.Contains(string(out), want) {
					t.Errorf("output lacks %q:\n%s", want, out)
				}
			}
			for _, absent := range tt.wantAbsent {
				if strings.Contains(string(out), absent) {
					t.Errorf("output has %q:\n%s", absent, out)
				}
			}
		})
	}
}

// TestAngularProjectRightWhereWrong holds the edits of angular.json to the values they mean:
// a copy keeps its components' selector prefix and moves only its development server's
// port, a removal cuts the project's member alone where it shares a line with another, and
// a site's renamed project moves its development port however the file spaces it.
func TestAngularProjectRightWhereWrong(t *testing.T) {
	t.Parallel()

	const prefixed = `{
  "projects": {
    "console": {
      "root": "console",
      "prefix": "console",
      "architect": {
        "serve": {
          "options": {
            "servePath": "/",
            "proxyConfig": "console/proxy.conf.js"
          },
          "configurations": {
            "development": {
              "port": 4300
            }
          }
        },
        "test": {
          "options": {
            "port": 9876
          }
        }
      }
    }
  }
}
`
	got, err := cloneAngularProject([]byte(prefixed), angularEntry(t, prefixed, "console"), "console", "console", "portal", 4302)
	if err != nil {
		t.Fatalf("cloneAngularProject() error = %v", err)
	}
	_, clone, _ := strings.Cut(string(got), `"portal": {`)
	for _, want := range []string{`"prefix": "console"`, `"port": 4302`, `"port": 9876`, `"root": "portal"`} {
		if !strings.Contains(clone, want) {
			t.Errorf("the copy does not hold %s:\n%s", want, clone)
		}
	}

	const shared = "{\n  \"projects\": {\n    \"console\": {\"root\": \"console\"}, \"portal\": {\"root\": \"portal\"}\n  }\n}\n"
	got, err = removeAngularProject([]byte(shared), "portal")
	if err != nil {
		t.Fatalf("removeAngularProject() error = %v", err)
	}
	if want := "{\n  \"projects\": {\n    \"console\": {\"root\": \"console\"}\n  }\n}\n"; string(got) != want {
		t.Errorf("removeAngularProject() = %q, want %q", got, want)
	}

	root := t.TempDir()
	web := filepath.Join(root, "apps", "portal", "web")
	if err := os.MkdirAll(filepath.Join(web, "console"), 0o755); err != nil {
		t.Fatal(err)
	}
	spaced := strings.ReplaceAll(strings.Replace(prefixed, `"port": 4300`, `"port":4300`, 1), `"prefix": "console",`+"\n", "")
	if err := os.WriteFile(filepath.Join(web, "angular.json"), []byte(spaced), 0o600); err != nil {
		t.Fatal(err)
	}
	a := &app.App{Root: root}
	var ch Change
	if !(Site{Name: "portal"}).renameProject(a, "apps/portal/web", &app.AngularProject{Name: "console", Root: "console", DevPort: 4300}, 4305, &ch) {
		t.Fatal("renameProject() did not move the project")
	}
	renamed := read(t, a, "apps/portal/web/angular.json")
	for _, want := range []string{`"portal": {`, `"root": "portal"`, `"port":4305`} {
		if !strings.Contains(renamed, want) {
			t.Errorf("the site's angular.json does not hold %s:\n%s", want, renamed)
		}
	}
}

// TestRenameProjectListsAFileItCannotEdit holds a site's angular.json that is not strict
// JSON to a line for the developer, and the file to what it was.
func TestRenameProjectListsAFileItCannotEdit(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	web := filepath.Join(root, "apps", "portal", "web")
	if err := os.MkdirAll(filepath.Join(web, "console"), 0o755); err != nil {
		t.Fatal(err)
	}
	const commented = "{\n  // the projects\n  \"projects\": {\"console\": {\"root\": \"console\"}}\n}\n"
	if err := os.WriteFile(filepath.Join(web, "angular.json"), []byte(commented), 0o600); err != nil {
		t.Fatal(err)
	}
	a := &app.App{Root: root}
	var ch Change
	(Site{Name: "portal"}).renameProject(a, "apps/portal/web", &app.AngularProject{Name: "console", Root: "console"}, 0, &ch)
	if len(ch.Skipped) != 1 || !strings.HasPrefix(ch.Skipped[0], "apps/portal/web/angular.json: the console project was not renamed portal there (") || !strings.HasSuffix(ch.Skipped[0], "); rename it by hand") {
		t.Errorf("Skipped = %q, want the line for the developer", ch.Skipped)
	}
	// The line holds the reader's words, not where in Go the error was made.
	if len(ch.Skipped) == 1 && strings.Contains(ch.Skipped[0], "source=") {
		t.Errorf("Skipped = %q, want the reader's message without its source", ch.Skipped[0])
	}
	if got := read(t, a, "apps/portal/web/angular.json"); got != commented {
		t.Errorf("angular.json changed:\n%s", got)
	}
}

// TestRenameProjectListsAnIgnoreFileItCannotWrite holds the rename to saying so where the
// copy's .prettierignore names the old project and cannot be written.
func TestRenameProjectListsAnIgnoreFileItCannotWrite(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	web := filepath.Join(root, "apps", "portal", "web")
	if err := os.MkdirAll(filepath.Join(web, "console"), 0o755); err != nil {
		t.Fatal(err)
	}
	const ignore = "console/src/app/core/service/zz_gen_*\n"
	if err := os.WriteFile(filepath.Join(web, ".prettierignore"), []byte(ignore), 0o400); err != nil {
		t.Fatal(err)
	}
	a := &app.App{Root: root}
	var ch Change
	(Site{Name: "portal"}).renameProject(a, "apps/portal/web", &app.AngularProject{Name: "console", Root: "console"}, 0, &ch)
	want := "apps/portal/web/.prettierignore: the console project was not renamed portal there ("
	if len(ch.Skipped) != 1 || !strings.HasPrefix(ch.Skipped[0], want) || !strings.HasSuffix(ch.Skipped[0], "); rename it by hand") {
		t.Errorf("Skipped = %q, want %q...", ch.Skipped, want)
	}
	if got := read(t, a, "apps/portal/web/.prettierignore"); got != ignore {
		t.Errorf(".prettierignore = %q, want it as it was", got)
	}
}
