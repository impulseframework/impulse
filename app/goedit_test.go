package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

const configSource = `package config

import (
	"context"

	cloudspanner "cloud.google.com/go/spanner"
	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/access"
)

// DataConfiguration is the data level.
type DataConfiguration struct {
	env           *dataConfig
	spannerClient *cloudspanner.Client
	access        *access.Client
}

func NewDataConfiguration(ctx context.Context) (*DataConfiguration, error) {
	env, err := load(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "load()")
	}

	return &DataConfiguration{
		env:           env,
		spannerClient: nil,
		access:        nil,
	}, nil
}
`

const appSource = `package app

// Configurer carries the dependencies.
type Configurer interface {
	Access() string
	ConsoleDist() string
}

type App struct {
	access      string
	consoleDist string
}

func New(cfg Configurer) *App {
	return &App{access: cfg.Access(), consoleDist: cfg.ConsoleDist()}
}
`

func TestGoEdits(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		edit    func() ([]byte, error)
		want    string
		wantErr error
	}{
		{
			name: "a struct field",
			edit: func() ([]byte, error) {
				return AddStructField("data.go", []byte(configSource), "DataConfiguration", "tenants tenantRoster")
			},
			want: strings.Replace(configSource, "\taccess        *access.Client\n}", "\taccess        *access.Client\n\ttenants       tenantRoster\n}", 1),
		},
		{
			name: "a struct field the struct declares already",
			edit: func() ([]byte, error) {
				return AddStructField("data.go", []byte(configSource), "DataConfiguration", "// access is the engine.\naccess *access.Client")
			},
			want: configSource,
		},
		{
			name: "a struct the file lacks",
			edit: func() ([]byte, error) {
				return AddStructField("data.go", []byte(configSource), "SiteConfiguration", "x int")
			},
			wantErr: ErrNoAnchor,
		},
		{
			name: "an embedded interface",
			edit: func() ([]byte, error) {
				return AddInterfaceLine("app.go", []byte(appSource), "Configurer", "TenancyConfigurer")
			},
			want: strings.Replace(appSource, "\tConsoleDist() string\n}", "\tConsoleDist() string\n\tTenancyConfigurer\n}", 1),
		},
		{
			name: "an interface method the interface declares already",
			edit: func() ([]byte, error) {
				return AddInterfaceLine("app.go", []byte(appSource), "Configurer", "// Access is the engine.\nAccess() string")
			},
			want: appSource,
		},
		{
			name: "a literal element the literal sets already",
			edit: func() ([]byte, error) {
				return AddLiteralElement("app.go", []byte(appSource), "New", "App", "access: cfg.Access()")
			},
			want: appSource,
		},
		{
			name: "a literal element on a single-line literal",
			edit: func() ([]byte, error) {
				return AddLiteralElement("app.go", []byte(appSource), "New", "App", "tenants: cfg.TenantRoster()")
			},
			want: strings.Replace(appSource, "\treturn &App{access: cfg.Access(), consoleDist: cfg.ConsoleDist()}\n",
				"\treturn &App{access: cfg.Access(), consoleDist: cfg.ConsoleDist(), tenants: cfg.TenantRoster()}\n", 1),
		},
		{
			name: "a literal element on a multi-line literal",
			edit: func() ([]byte, error) {
				return AddLiteralElement("data.go", []byte(configSource), "NewDataConfiguration", "DataConfiguration", "tenants: roster")
			},
			want: strings.Replace(configSource, "\t\taccess:        nil,\n\t}, nil", "\t\taccess:        nil,\n\t\ttenants:       roster,\n\t}, nil", 1),
		},
		{
			name: "a function the file lacks",
			edit: func() ([]byte, error) {
				return AddLiteralElement("app.go", []byte(appSource), "NewServer", "App", "x: 1")
			},
			wantErr: ErrNoAnchor,
		},
		{
			name: "a wrapped return",
			edit: func() ([]byte, error) {
				return WrapReturn("data.go", []byte(configSource), "NewDataConfiguration", "DataConfiguration", "conf", "conf.loadTenants(ctx)", `errors.Wrap(err, "loadTenants()")`)
			},
			want: strings.Replace(configSource, "\treturn &DataConfiguration{\n\t\tenv:           env,\n\t\tspannerClient: nil,\n\t\taccess:        nil,\n\t}, nil\n",
				"\tconf := &DataConfiguration{\n\t\tenv:           env,\n\t\tspannerClient: nil,\n\t\taccess:        nil,\n\t}\n\tif err := conf.loadTenants(ctx); err != nil {\n\t\treturn nil, errors.Wrap(err, \"loadTenants()\")\n\t}\n\n\treturn conf, nil\n", 1),
		},
		{
			name: "a return the function lacks",
			edit: func() ([]byte, error) {
				return WrapReturn("app.go", []byte(appSource), "New", "Server", "s", "s.init()", "err")
			},
			wantErr: ErrNoAnchor,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := tt.edit()
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("error = %v, want %v", err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("error = %v", err)
			}
			if diff := cmp.Diff(tt.want, string(got)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestStructFieldOfType(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		importPath string
		typeName   string
		want       string
	}{
		{name: "the spanner client under its alias", importPath: "cloud.google.com/go/spanner", typeName: "Client", want: "spannerClient"},
		{name: "the access client", importPath: "github.com/impulseframework/impulse/access", typeName: "Client", want: "access"},
		{name: "a package the file does not import", importPath: "github.com/impulseframework/impulse/session", typeName: "PasswordAuth"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := StructFieldOfType("data.go", []byte(configSource), "DataConfiguration", tt.importPath, tt.typeName)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("StructFieldOfType() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestAddImport(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, src, path, want string
	}{
		{
			name: "into a block", src: appSource, path: "example.com/beacon/pkg/auth/partners",
			want: strings.Replace(appSource, "package app\n", "package app\n\nimport \"example.com/beacon/pkg/auth/partners\"\n", 1),
		},
		{
			name: "already imported", src: configSource, path: "github.com/impulseframework/impulse/access",
			want: configSource,
		},
		{
			name: "into an existing block", src: configSource, path: "example.com/beacon/pkg/auth/partners",
			// gofmt sorts the new path into the block.
			want: strings.Replace(configSource, "\tcloudspanner \"cloud.google.com/go/spanner\"\n", "\tcloudspanner \"cloud.google.com/go/spanner\"\n\t\"example.com/beacon/pkg/auth/partners\"\n", 1),
		},
		{
			name: "a single unparenthesized import", src: "package x\n\nimport \"fmt\"\n\nvar _ = fmt.Sprint\n", path: "os",
			want: "package x\n\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n\nvar _ = fmt.Sprint\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := AddImport("x.go", []byte(tt.src), tt.path)
			if err != nil {
				t.Fatalf("AddImport() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, string(got)); diff != "" {
				t.Errorf("AddImport() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestAddStatementsBeforeConstruction(t *testing.T) {
	t.Parallel()

	const statements = "partnersAuth, err := partners.New(ctx)\nif err != nil {\nreturn nil, err\n}"
	const inserted = "\tpartnersAuth, err := partners.New(ctx)\n\tif err != nil {\n\t\treturn nil, err\n\t}\n\n"
	// The constructor as WrapReturn leaves it: the literal is assigned, not returned.
	wrapped := strings.Replace(configSource, "\treturn &DataConfiguration{\n\t\tenv:           env,\n\t\tspannerClient: nil,\n\t\taccess:        nil,\n\t}, nil\n",
		"\tconf := &DataConfiguration{\n\t\tenv:           env,\n\t\tspannerClient: nil,\n\t\taccess:        nil,\n\t}\n\tif err := conf.loadTenants(ctx); err != nil {\n\t\treturn nil, err\n\t}\n\n\treturn conf, nil\n", 1)

	tests := []struct {
		name     string
		rel, src string
		funcName string
		typeName string
		want     string
		wantErr  error
	}{
		{
			name: "before a returned literal",
			rel:  "data.go", src: configSource, funcName: "NewDataConfiguration", typeName: "DataConfiguration",
			want: strings.Replace(configSource, "\treturn &DataConfiguration{", inserted+"\treturn &DataConfiguration{", 1),
		},
		{
			name: "before an assigned literal",
			rel:  "data.go", src: wrapped, funcName: "NewDataConfiguration", typeName: "DataConfiguration",
			want: strings.Replace(wrapped, "\tconf := &DataConfiguration{", inserted+"\tconf := &DataConfiguration{", 1),
		},
		{
			name: "a function the file lacks",
			rel:  "app.go", src: appSource, funcName: "NewServer", typeName: "App",
			wantErr: ErrNoAnchor,
		},
		{
			name: "a literal the function does not build",
			rel:  "app.go", src: appSource, funcName: "New", typeName: "Server",
			wantErr: ErrNoAnchor,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := AddStatementsBeforeConstruction(tt.rel, []byte(tt.src), tt.funcName, tt.typeName, statements)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("error = %v, want %v", err, tt.wantErr)
				}
				if got != nil {
					t.Errorf("an anchor miss returned %d bytes, want nil", len(got))
				}

				return
			}
			if err != nil {
				t.Fatalf("error = %v", err)
			}
			if diff := cmp.Diff(tt.want, string(got)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

const bootstrapSource = `package main

import (
	"context"

	"example.com/acme/beacon/pkg/deploy"
)

func run(ctx context.Context, settings deploy.Settings) error {
	if err := deploy.MigrateSchema(ctx, settings); err != nil {
		return err
	}

	// The development seed: the same data migrations the migrate command applies
	// with -seed in test environments.
	if err := deploy.SeedDevelopmentData(ctx, settings); err != nil {
		return err
	}

	return nil
}

// Close releases the level's clients.
func (c *DataConfiguration) Close() {
	c.staff.Close()
	c.spannerClient.Close()
}
`

// bootstrapRun is the bootstrap's function the cases edit.
const bootstrapRun = "run"

func TestAddStatementsBeforeCall(t *testing.T) {
	t.Parallel()

	const statements = "if err := emptyFileStore(ctx); err != nil {\nreturn err\n}"
	const inserted = "\tif err := emptyFileStore(ctx); err != nil {\n\t\treturn err\n\t}\n\n"

	tests := []struct {
		name     string
		typeName string
		funcName string
		callee   string
		want     string
		wantErr  error
	}{
		{
			name: "before the statement holding the call and the comment introducing it", funcName: bootstrapRun, callee: "deploy.SeedDevelopmentData",
			want: strings.Replace(bootstrapSource, "\t// The development seed:", inserted+"\t// The development seed:", 1),
		},
		{
			name: "before a method's call through the receiver", typeName: "DataConfiguration", funcName: "Close", callee: "c.spannerClient.Close",
			want: strings.Replace(bootstrapSource, "\tc.spannerClient.Close()", inserted+"\tc.spannerClient.Close()", 1),
		},
		{name: "a call the function does not make", funcName: bootstrapRun, callee: "deploy.Reset", wantErr: ErrNoAnchor},
		{name: "a function the file lacks", funcName: "main", callee: bootstrapRun, wantErr: ErrNoAnchor},
		{name: "a method on another type", typeName: "SiteConfiguration", funcName: "Close", callee: "c.spannerClient.Close", wantErr: ErrNoAnchor},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := AddStatementsBeforeCall("main.go", []byte(bootstrapSource), tt.typeName, tt.funcName, tt.callee, statements)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("error = %v, want %v", err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("error = %v", err)
			}
			if diff := cmp.Diff(tt.want, string(got)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestExtendCall(t *testing.T) {
	t.Parallel()

	const src = `package config

func NewDataConfiguration() *DataConfiguration {
	client := resource.NewSpannerClient(spannerClient)
	empty := resource.NewSpannerClient()

	return &DataConfiguration{client: client, empty: empty}
}
`
	tests := []struct {
		name      string
		funcName  string
		callee    string
		arguments string
		want      string
		wantErr   error
	}{
		{
			name: "a call with arguments gains one after a comma", funcName: "NewDataConfiguration", callee: "resource.NewSpannerClient", arguments: "fileStoreOptions(files)...",
			want: strings.Replace(src, "resource.NewSpannerClient(spannerClient)", "resource.NewSpannerClient(spannerClient, fileStoreOptions(files)...)", 1),
		},
		{name: "a call the function does not make", funcName: "NewDataConfiguration", callee: "resource.NewClient", arguments: "x", wantErr: ErrNoAnchor},
		{name: "a function the file lacks", funcName: "New", callee: "resource.NewSpannerClient", arguments: "x", wantErr: ErrNoAnchor},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := ExtendCall("data.go", []byte(src), tt.funcName, tt.callee, tt.arguments)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("error = %v, want %v", err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("error = %v", err)
			}
			if diff := cmp.Diff(tt.want, string(got)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// A slice joins a call's variadic arguments: spread alone where the call passes none
// yet, and in one append before the ones it already passes, a spread among them, since a
// call cannot spread a slice beside other variadic arguments.
func TestSpreadIntoCall(t *testing.T) {
	t.Parallel()

	const src = `package config

func NewDataConfiguration() *DataConfiguration {
	bare, err := database.Open(ctx, settings)
	keyed, err := driver.Open(ctx, settings, resource.WithSecretKeys(keys))
	two, err := other.Open(ctx, settings, first(), second())
	spread, err := spreading.Open(ctx, settings, options...)
	empty := build()
	short, err := lacking.Open(ctx)

	return nil
}
`
	tests := []struct {
		name     string
		funcName string
		callee   string
		fixed    int
		before   string
		after    string
		wantErr  string
	}{
		{name: "a call with no variadic argument yet", funcName: "NewDataConfiguration", callee: "database.Open", fixed: 2, before: "database.Open(ctx, settings)", after: "database.Open(ctx, settings, fileStoreOptions(files)...)"},
		{name: "a call that already passes one", funcName: "NewDataConfiguration", callee: "driver.Open", fixed: 2, before: "driver.Open(ctx, settings, resource.WithSecretKeys(keys))", after: "driver.Open(ctx, settings, append(fileStoreOptions(files), resource.WithSecretKeys(keys))...)"},
		{name: "a call that already passes two", funcName: "NewDataConfiguration", callee: "other.Open", fixed: 2, before: "other.Open(ctx, settings, first(), second())", after: "other.Open(ctx, settings, append(fileStoreOptions(files), first(), second())...)"},
		{name: "a call that already spreads a slice", funcName: "NewDataConfiguration", callee: "spreading.Open", fixed: 2, before: "spreading.Open(ctx, settings, options...)", after: "spreading.Open(ctx, settings, append(fileStoreOptions(files), options...)...)"},
		{name: "a call with no argument at all", funcName: "NewDataConfiguration", callee: "build", fixed: 0, before: "build()", after: "build(fileStoreOptions(files)...)"},
		{name: "a call with fewer arguments than come before the variadic ones", funcName: "NewDataConfiguration", callee: "lacking.Open", fixed: 2, wantErr: "the lacking.Open call in function NewDataConfiguration passes 1 argument(s), fewer than the 2 that come before its variadic ones"},
		{name: "a call the function does not make", funcName: "NewDataConfiguration", callee: "missing.Open", fixed: 2, wantErr: "makes no missing.Open call"},
		{name: "a function the file lacks", funcName: "New", callee: "database.Open", fixed: 2, wantErr: "declares no"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := SpreadIntoCall("data.go", []byte(src), tt.funcName, tt.callee, tt.fixed, "fileStoreOptions(files)")
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want containing %q", err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("error = %v", err)
			}
			if diff := cmp.Diff(strings.Replace(src, tt.before, tt.after, 1), string(got)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestExtendCallEmpty(t *testing.T) {
	t.Parallel()

	const src = "package config\n\nfunc New() *T {\n\treturn build()\n}\n"
	got, err := ExtendCall("t.go", []byte(src), "New", "build", "opts...")
	if err != nil {
		t.Fatalf("error = %v", err)
	}
	if want := strings.Replace(src, "build()", "build(opts...)", 1); string(got) != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestHasCall(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		typeName string
		funcName string
		callee   string
		want     bool
		wantErr  error
	}{
		{name: "a call the function makes", funcName: "NewDataConfiguration", callee: "load", want: true},
		{name: "a call the function does not make", funcName: "NewDataConfiguration", callee: "scheduled.FromEnvironment", want: false},
		{name: "a function the file lacks", funcName: "NewSiteConfiguration", callee: "load", wantErr: ErrNoAnchor},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := HasCall("data.go", []byte(configSource), tt.typeName, tt.funcName, tt.callee)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("error = %v, want %v", err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("error = %v", err)
			}
			if got != tt.want {
				t.Errorf("HasCall() = %v, want %v", got, tt.want)
			}
		})
	}
}

const methodsSource = `package config

type SiteConfiguration struct {
	scheduler *scheduled.Guard
	jobs      jobs.Starter
}

func (c *SiteConfiguration) Scheduler() *scheduled.Guard { return c.scheduler }

func (c SiteConfiguration) Addr() string { return "" }

func (c *DataConfiguration) Close() {}

func helper() {}
`

func TestMethodNames(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		typeName string
		want     []string
	}{
		{name: "pointer and value receivers", typeName: "SiteConfiguration", want: []string{"Scheduler", "Addr"}},
		{name: "another type", typeName: "DataConfiguration", want: []string{"Close"}},
		{name: "no methods", typeName: "App"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := MethodNames("site.go", []byte(methodsSource), tt.typeName)
			if err != nil {
				t.Fatalf("error = %v", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestStructFieldOfValueType(t *testing.T) {
	t.Parallel()

	src := `package config

import (
	"github.com/impulseframework/impulse/resource/jobs"
	"github.com/impulseframework/impulse/resource/scheduled"
)

type SiteConfiguration struct {
	guard   *scheduled.Guard
	starter jobs.Starter
}
`
	tests := []struct {
		name       string
		importPath string
		typeName   string
		pointer    bool
		want       string
	}{
		{name: "an interface field", importPath: "github.com/impulseframework/impulse/resource/jobs", typeName: "Starter", want: "starter"},
		{name: "a pointer field is not a value", importPath: "github.com/impulseframework/impulse/resource/scheduled", typeName: "Guard", want: ""},
		{name: "a pointer field through StructFieldOfType", importPath: "github.com/impulseframework/impulse/resource/scheduled", typeName: "Guard", pointer: true, want: "guard"},
		{name: "a value field through StructFieldOfType", importPath: "github.com/impulseframework/impulse/resource/jobs", typeName: "Starter", pointer: true, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			find := StructFieldOfValueType
			if tt.pointer {
				find = StructFieldOfType
			}
			got, err := find("site.go", []byte(src), "SiteConfiguration", tt.importPath, tt.typeName)
			if err != nil {
				t.Fatalf("error = %v", err)
			}
			if got != tt.want {
				t.Errorf("field = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestAppendCallArgument(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		src     string
		want    string
		wantErr string
	}{
		{
			name: "an empty call gains its first argument on a line of its own",
			src:  "package main\n\nfunc run() {\n\troot.AddCommand()\n}\n",
			want: "package main\n\nfunc run() {\n\troot.AddCommand(\n\t\tfirst.Command(data),\n\t)\n}\n",
		},
		{
			name: "a call written one per line gains a line",
			src:  "package main\n\nfunc run() {\n\troot.AddCommand(\n\t\tfirst.Command(data),\n\t)\n}\n",
			want: "package main\n\nfunc run() {\n\troot.AddCommand(\n\t\tfirst.Command(data),\n\t\tsecond.Command(data),\n\t)\n}\n",
		},
		{
			name: "a one-line call takes the shape",
			src:  "package main\n\nfunc run() {\n\troot.AddCommand(first.Command(data))\n}\n",
			want: "package main\n\nfunc run() {\n\troot.AddCommand(first.Command(data),\n\t\tsecond.Command(data),\n\t)\n}\n",
		},
		{
			name:    "no function",
			src:     "package main\n\nfunc other() {\n\troot.AddCommand()\n}\n",
			wantErr: "declares no function run",
		},
		{
			name:    "no call",
			src:     "package main\n\nfunc run() {\n\tgroup.AddCommand()\n}\n",
			wantErr: "makes no root.AddCommand call",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			argument := "first.Command(data)"
			if strings.Contains(tt.src, "first.Command") {
				argument = "second.Command(data)"
			}
			got, err := AppendCallArgument("main.go", []byte(tt.src), "run", "root.AddCommand", argument)
			switch {
			case tt.wantErr != "":
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) || !errors.Is(err, ErrNoAnchor) {
					t.Fatalf("AppendCallArgument() error = %v, want ErrNoAnchor with %q", err, tt.wantErr)
				}
			case err != nil:
				t.Fatalf("AppendCallArgument() error = %v", err)
			case string(got) != tt.want:
				t.Errorf("AppendCallArgument() =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

// settingsSource is a data level building an auth's settings in a method of its
// environment struct, as the skeleton's does.
const settingsSource = `package config

import (
	"example.com/acme/beacon/pkg/auth/staff"
)

// dataConfig holds the environment every database-opening process reads.
type dataConfig struct {
	SessionTimeout time.Duration
}

// staffSettings builds the staff auth's settings: the collection, the signals, the
// cookie key and the session timeout.
func (env *dataConfig) staffSettings(collection access.PermissionCollection, signals staff.Signals, cookieKey string) *staff.Settings {
	return &staff.Settings{Collection: collection, Signals: signals, CookieKey: cookieKey, SessionTimeout: env.SessionTimeout}
}

func (env dataConfig) timeout() time.Duration { return env.SessionTimeout }
`

func TestAddMethodLiteralElement(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		recvType string
		funcName string
		typeName string
		element  string
		want     string
		wantErr  string
	}{
		{
			name: "a one-line literal in a pointer-receiver method gains the element", recvType: "dataConfig", funcName: "staffSettings", typeName: "staff.Settings", element: `LoginURL: "/login"`,
			want: strings.Replace(settingsSource, "SessionTimeout: env.SessionTimeout}", "SessionTimeout: env.SessionTimeout, LoginURL: \"/login\"}", 1),
		},
		{
			name: "a nested literal spreads the literal over lines", recvType: "dataConfig", funcName: "staffSettings", typeName: "staff.Settings", element: "Directory: staff.DirectorySettings{\n\tTenantID: env.StaffDirectoryTenantID,\n}",
			want: strings.Replace(settingsSource, "\treturn &staff.Settings{Collection: collection, Signals: signals, CookieKey: cookieKey, SessionTimeout: env.SessionTimeout}\n",
				"\treturn &staff.Settings{\n\t\tCollection:     collection,\n\t\tSignals:        signals,\n\t\tCookieKey:      cookieKey,\n\t\tSessionTimeout: env.SessionTimeout,\n\t\tDirectory: staff.DirectorySettings{\n\t\t\tTenantID: env.StaffDirectoryTenantID,\n\t\t},\n\t}\n", 1),
		},
		{
			name: "an element the literal sets already", recvType: "dataConfig", funcName: "staffSettings", typeName: "staff.Settings", element: "CookieKey: key",
			want: settingsSource,
		},
		{
			name: "a method of another type", recvType: "DataConfiguration", funcName: "staffSettings", typeName: "staff.Settings", element: "x: 1",
			wantErr: "declares no method staffSettings of DataConfiguration",
		},
		{
			name: "a literal the method does not build", recvType: "dataConfig", funcName: "timeout", typeName: "staff.Settings", element: "x: 1",
			wantErr: "method timeout of dataConfig builds no staff.Settings literal",
		},
		{
			name: "a function the file lacks", recvType: "", funcName: "staffSettings", typeName: "staff.Settings", element: "x: 1",
			wantErr: "declares no function staffSettings",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := AddMethodLiteralElement("data.go", []byte(settingsSource), tt.recvType, tt.funcName, tt.typeName, tt.element)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) || !errors.Is(err, ErrNoAnchor) {
					t.Fatalf("AddMethodLiteralElement() error = %v, want ErrNoAnchor with %q", err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("AddMethodLiteralElement() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, string(got)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestCopyMethod(t *testing.T) {
	t.Parallel()

	rename := func(text string) string {
		return strings.ReplaceAll(strings.ReplaceAll(text, "staff", "partners"), "Staff", "Partners")
	}
	tests := []struct {
		name     string
		recvType string
		method   string
		want     string
		wantErr  string
	}{
		{
			name: "a documented method is copied after itself under the new name", recvType: "dataConfig", method: "staffSettings",
			want: strings.Replace(settingsSource, "SessionTimeout: env.SessionTimeout}\n}\n",
				"SessionTimeout: env.SessionTimeout}\n}\n\n// partnersSettings builds the partners auth's settings: the collection, the signals, the\n// cookie key and the session timeout.\nfunc (env *dataConfig) partnersSettings(collection access.PermissionCollection, signals partners.Signals, cookieKey string) *partners.Settings {\n\treturn &partners.Settings{Collection: collection, Signals: signals, CookieKey: cookieKey, SessionTimeout: env.SessionTimeout}\n}\n", 1),
		},
		{
			name: "a value-receiver method without a doc comment", recvType: "dataConfig", method: "timeout",
			want: settingsSource + "\nfunc (env dataConfig) timeout() time.Duration { return env.SessionTimeout }\n",
		},
		{
			name: "a method the type lacks", recvType: "dataConfig", method: "membersSettings",
			wantErr: "declares no method membersSettings of dataConfig",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := CopyMethod("data.go", []byte(settingsSource), tt.recvType, tt.method, rename)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) || !errors.Is(err, ErrNoAnchor) {
					t.Fatalf("CopyMethod() error = %v, want ErrNoAnchor with %q", err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("CopyMethod() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, string(got)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestInsertMethod(t *testing.T) {
	t.Parallel()

	const method = "// partnersSettings builds the partners auth's settings.\nfunc (env *dataConfig) partnersSettings() *partners.Settings {\n\treturn &partners.Settings{}\n}"
	const added = "\n// partnersSettings builds the partners auth's settings.\nfunc (env *dataConfig) partnersSettings() *partners.Settings {\n\treturn &partners.Settings{}\n}\n"
	// noMethods is the source with the type's methods taken out and a function after the type.
	typeOnly, _, _ := strings.Cut(settingsSource, "// staffSettings")
	noMethods := typeOnly + "func open() {}\n"
	tests := []struct {
		name   string
		source string
		after  string
		want   string
	}{
		{
			name: "after the named method", source: settingsSource, after: "staffSettings",
			want: strings.Replace(settingsSource, "SessionTimeout: env.SessionTimeout}\n}\n", "SessionTimeout: env.SessionTimeout}\n}\n"+added, 1),
		},
		{
			name: "after the type's last method where the named one is not declared", source: settingsSource, after: "membersSettings",
			want: settingsSource + added,
		},
		{
			name: "at the end of the file where the type has no method", source: noMethods, after: "staffSettings",
			want: noMethods + added,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := InsertMethod("data.go", []byte(tt.source), "dataConfig", tt.after, method)
			if err != nil {
				t.Fatalf("InsertMethod() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, string(got)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// harnessSource is a test file that builds the auth's settings twice, once on one line
// and once over lines, and once more with the element set already.
const harnessSource = `package integration

import "example.com/acme/beacon/pkg/auth/staff"

func first() *staff.Settings {
	return &staff.Settings{CookieKey: "a"}
}

func second() *staff.Settings {
	return &staff.Settings{
		CookieKey: "b",
	}
}

func third() *staff.Settings {
	return &staff.Settings{CookieKey: "c", DevicePage: "/console/device"}
}

func other() *staff.Signals {
	return &staff.Signals{}
}
`

func TestAddLiteralElementToEachOfType(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		typeName string
		element  string
		want     string
		wantErr  string
		noAnchor bool
	}{
		{
			name: "every literal that lacks the element gains it, as each is written", typeName: "staff.Settings", element: `DevicePage: "/device"`,
			want: strings.Replace(strings.Replace(harnessSource, `{CookieKey: "a"}`, `{CookieKey: "a", DevicePage: "/device"}`, 1),
				"\t\tCookieKey: \"b\",\n", "\t\tCookieKey:  \"b\",\n\t\tDevicePage: \"/device\",\n", 1),
		},
		{
			name: "an element every literal sets already", typeName: "staff.Settings", element: `CookieKey: "z"`,
			want: harnessSource,
		},
		{
			name: "a type the file builds no literal of", typeName: "members.Settings", element: `DevicePage: "/device"`,
			wantErr: "builds no members.Settings literal", noAnchor: true,
		},
		{
			name: "an element without a key", typeName: "staff.Settings", element: `"/device"`,
			wantErr: "has no key",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := AddLiteralElementToEachOfType("harness_test.go", []byte(harnessSource), tt.typeName, tt.element)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) || errors.Is(err, ErrNoAnchor) != tt.noAnchor {
					t.Fatalf("AddLiteralElementToEachOfType() error = %v, want %q (ErrNoAnchor %v)", err, tt.wantErr, tt.noAnchor)
				}

				return
			}
			if err != nil {
				t.Fatalf("AddLiteralElementToEachOfType() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, string(got)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// constructor is a file whose constructor builds the App and the configuration literal, with
// a function above it that holds the same lines for another literal.
const constructor = `package app

func other() *Other {
	app := &App{}
	tenants := 1
	_ = tenants

	return &Other{
		client: other.Client,
	}
}

func New() *App {
	cfg := &App{
		name: "x",
	}

	return &DataConfiguration{
		client: db.ResourceClient,
		live:   newLive(),
	}
}
`

// TestConstructionReads holds the reads of a constructor to the function they name: the
// variable its App is built into, a value its literal gives a key, and whether it declares a
// variable, none of them taken from the function above it.
func TestConstructionReads(t *testing.T) {
	t.Parallel()

	src := []byte(constructor)
	variable, err := ConstructionVariable("app.go", src, "New", "App")
	if err != nil || variable != "cfg" {
		t.Errorf("ConstructionVariable(New, App) = %q, %v, want cfg", variable, err)
	}
	if variable, err := ConstructionVariable("app.go", src, "Missing", "App"); err != nil || variable != "" {
		t.Errorf("ConstructionVariable(Missing, App) = %q, %v, want none", variable, err)
	}
	for _, tt := range []struct{ key, want string }{{"client", "db.ResourceClient"}, {"live", "newLive()"}, {"name", ""}} {
		if got, err := LiteralElementValue("app.go", src, "New", "DataConfiguration", tt.key); err != nil || got != tt.want {
			t.Errorf("LiteralElementValue(%s) = %q, %v, want %q", tt.key, got, err, tt.want)
		}
	}
	if declares, err := DeclaresLocal("app.go", src, "New", "tenants"); err != nil || declares {
		t.Errorf("DeclaresLocal(New, tenants) = %v, %v, want false: the function above declares it", declares, err)
	}
	if declares, err := DeclaresLocal("app.go", src, "New", "cfg"); err != nil || !declares {
		t.Errorf("DeclaresLocal(New, cfg) = %v, %v, want true", declares, err)
	}
}

// brandsMain is a main that hands the maintenance page its brands by mount path, as the
// starting applications write it.
const brandsMain = "package main\n\nfunc main() {\n\tserver.Main(maintenance.Brands{\"/\": brand.Console(), \"/portal\": brand.Portal()}, open)\n}\n"

func TestStringKeyValue(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, src, key string
		want           string
		wantFound      bool
	}{
		{name: "a key the literal gives", src: brandsMain, key: "/portal", want: "brand.Portal()", wantFound: true},
		{name: "the root", src: brandsMain, key: "/", want: "brand.Console()", wantFound: true},
		{name: "a key the literal does not give", src: brandsMain, key: "/kiosk", wantFound: true},
		{name: "a key that is no string", src: "package main\n\nvar _ = maintenance.Brands{root: brand.Console()}\n", key: "root", wantFound: true},
		{name: "no literal of the type", src: "package main\n\nfunc main() {}\n", key: "/"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, found, err := StringKeyValue("main.go", []byte(tt.src), "maintenance.Brands", tt.key)
			if err != nil {
				t.Fatalf("StringKeyValue() error = %v", err)
			}
			if got != tt.want || found != tt.wantFound {
				t.Errorf("StringKeyValue() = %q, %v; want %q, %v", got, found, tt.want, tt.wantFound)
			}
		})
	}
}

func TestSetStringKey(t *testing.T) {
	t.Parallel()

	const multiLine = "package main\n\nvar brands = maintenance.Brands{\n\t\"/\": brand.Console(),\n}\n"
	tests := []struct {
		name, src, key, value string
		want                  string
		wantErr               error
	}{
		{
			name: "a value replaced", src: strings.Replace(brandsMain, "\"/portal\": brand.Portal()", "\"/portal\": brand.Console()", 1), key: "/portal", value: "brand.Portal()",
			want: brandsMain,
		},
		{
			name: "an element added on the literal's line", src: brandsMain, key: "/kiosk", value: "brand.Kiosk()",
			want: strings.Replace(brandsMain, "\"/portal\": brand.Portal()}", "\"/portal\": brand.Portal(), \"/kiosk\": brand.Kiosk()}", 1),
		},
		{
			name: "an element added on a line of its own", src: multiLine, key: "/portal", value: "brand.Portal()",
			want: "package main\n\nvar brands = maintenance.Brands{\n\t\"/\":       brand.Console(),\n\t\"/portal\": brand.Portal(),\n}\n",
		},
		{
			name: "an empty literal", src: "package main\n\nvar brands = maintenance.Brands{}\n", key: "/", value: "brand.Console()",
			want: "package main\n\nvar brands = maintenance.Brands{\"/\": brand.Console()}\n",
		},
		{name: "no literal of the type", src: "package main\n\nfunc main() {}\n", key: "/", value: "brand.Console()", wantErr: ErrNoAnchor},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := SetStringKey("main.go", []byte(tt.src), "maintenance.Brands", tt.key, tt.value)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("SetStringKey() error = %v, want %v", err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("SetStringKey() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, string(got)); diff != "" {
				t.Errorf("SetStringKey() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestRemoveStringKey(t *testing.T) {
	t.Parallel()

	const multiLine = "package main\n\nvar brands = maintenance.Brands{\n\t\"/\":       brand.Console(),\n\t\"/portal\": brand.Portal(),\n\t\"/kiosk\":  brand.Kiosk(),\n}\n"
	tests := []struct {
		name, src, key string
		want           string
		wantErr        error
	}{
		{
			name: "the last element", src: brandsMain, key: "/portal",
			want: strings.Replace(brandsMain, ", \"/portal\": brand.Portal()", "", 1),
		},
		{
			name: "the first element", src: brandsMain, key: "/",
			want: strings.Replace(brandsMain, "\"/\": brand.Console(), ", "", 1),
		},
		{
			name: "the only element", src: "package main\n\nvar brands = maintenance.Brands{\"/portal\": brand.Portal()}\n", key: "/portal",
			want: "package main\n\nvar brands = maintenance.Brands{}\n",
		},
		{
			name: "the only element of a literal over several lines", src: "package main\n\nvar brands = maintenance.Brands{\n\t\"/portal\": brand.Portal(),\n}\n", key: "/portal",
			want: "package main\n\nvar brands = maintenance.Brands{}\n",
		},
		{
			name: "an element of a literal over several lines", src: multiLine, key: "/portal",
			want: "package main\n\nvar brands = maintenance.Brands{\n\t\"/\":      brand.Console(),\n\t\"/kiosk\": brand.Kiosk(),\n}\n",
		},
		{
			name: "an element with a comment on its line", src: strings.Replace(multiLine, "\"/portal\": brand.Portal(),", "\"/portal\": brand.Portal(), // the members' portal", 1), key: "/portal",
			want: "package main\n\nvar brands = maintenance.Brands{\n\t\"/\":      brand.Console(),\n\t\"/kiosk\": brand.Kiosk(),\n}\n",
		},
		{name: "a key the literal does not give", src: brandsMain, key: "/kiosk", want: brandsMain},
		{name: "no literal of the type", src: "package main\n\nfunc main() {}\n", key: "/", wantErr: ErrNoAnchor},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := RemoveStringKey("main.go", []byte(tt.src), "maintenance.Brands", tt.key)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("RemoveStringKey() error = %v, want %v", err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("RemoveStringKey() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, string(got)); diff != "" {
				t.Errorf("RemoveStringKey() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestStringKeys(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, src string
		want      []StringKeyed
		wantFound bool
	}{
		{
			name: "every string key with its value", src: brandsMain,
			want: []StringKeyed{{Key: "/", Value: "brand.Console()"}, {Key: "/portal", Value: "brand.Portal()"}}, wantFound: true,
		},
		{
			name: "an element whose key is no string is not listed", src: "package main\n\nvar _ = maintenance.Brands{root: brand.Console(), \"/portal\": brand.Portal()}\n",
			want: []StringKeyed{{Key: "/portal", Value: "brand.Portal()"}}, wantFound: true,
		},
		{name: "an empty literal", src: "package main\n\nvar _ = maintenance.Brands{}\n", wantFound: true},
		{name: "no literal of the type", src: "package main\n\nfunc main() {}\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, found, err := StringKeys("main.go", []byte(tt.src), "maintenance.Brands")
			if err != nil {
				t.Fatalf("StringKeys() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" || found != tt.wantFound {
				t.Errorf("StringKeys() found = %v, want %v; mismatch (-want +got):\n%s", found, tt.wantFound, diff)
			}
		})
	}
}
