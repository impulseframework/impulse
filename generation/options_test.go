package generation

import (
	"context"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestApplicationName(t *testing.T) {
	testCases := []struct {
		name                    string
		opt                     ResourceOption
		expectedApplicationName string
		expectedReceiverName    string
	}{
		{
			name:                    "sets the application and receiver names",
			opt:                     ApplicationName("Server"),
			expectedApplicationName: "Server",
			expectedReceiverName:    "s",
		},
		{
			name:                    "uses the default application and receiver names",
			opt:                     nil,
			expectedApplicationName: "App",
			expectedReceiverName:    "a",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			opts := []ResourceOption{
				WithSpannerEmulatorVersion("1.5.55"),
			}
			if tc.opt != nil {
				opts = append(opts, tc.opt)
			}

			r, err := NewResourceGenerator(
				context.Background(),
				"testdata/resources.go",
				[]string{"file://generation/testdata/migrations"},
				opts...,
			)
			if err != nil {
				t.Fatalf("NewResourceGenerator() error = %v, want no error", err)
			}
			// The generator holds the package's cache lock until it is closed, and the
			// next case opens a generator over the same package.
			t.Cleanup(func() {
				if err := r.Close(); err != nil {
					t.Errorf("Generator.Close() error = %v", err)
				}
			})

			rg, ok := r.(*resourceGenerator)
			if !ok {
				t.Fatalf("expected a *resourceGenerator, got %T", r)
			}
			if rg.applicationName != tc.expectedApplicationName {
				t.Errorf("expected application name %q, got %q", tc.expectedApplicationName, rg.applicationName)
			}
			if rg.receiverName != tc.expectedReceiverName {
				t.Errorf("expected receiver name %q, got %q", tc.expectedReceiverName, rg.receiverName)
			}
		})
	}
}

func TestWithRouterOutlet(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		outletName   string
		routePrefix  string
		wantErr      bool
		wantContains string
	}{
		{name: "valid lowerCamel name", outletName: "automation", routePrefix: "automation"},
		{name: "valid multi-word name", outletName: "partnerApi", routePrefix: "partner"},
		{name: "reserved default name", outletName: "default", routePrefix: "machine", wantErr: true, wantContains: "reserved"},
		{name: "PascalCase name", outletName: "Automation", routePrefix: "automation", wantErr: true, wantContains: "lowerCamelCase"},
		{name: "name with dash", outletName: "partner-api", routePrefix: "partner", wantErr: true, wantContains: "lowerCamelCase"},
		{name: "empty prefix", outletName: "automation", routePrefix: "", wantErr: true, wantContains: "non-empty route prefix"},
		{name: "prefix with braces", outletName: "automation", routePrefix: "a{b}", wantErr: true, wantContains: "must not contain"},
		{name: "prefix with leading slash", outletName: "automation", routePrefix: "/automation", wantErr: true, wantContains: "must not contain"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rg := &resourceGenerator{}
			opt, ok := WithRouterOutlet(tt.outletName, tt.routePrefix).(resourceOption)
			if !ok {
				t.Fatal("WithRouterOutlet must be a resourceOption")
			}
			err := opt(rg)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}
				if tt.wantContains != "" && !strings.Contains(err.Error(), tt.wantContains) {
					t.Fatalf("error %q does not contain %q", err, tt.wantContains)
				}

				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(rg.extraOutlets) != 1 || rg.extraOutlets[0].name != tt.outletName || rg.extraOutlets[0].prefix != tt.routePrefix {
				t.Fatalf("extraOutlets = %+v", rg.extraOutlets)
			}
		})
	}
}

// TestIssuesTokensFor holds the declaration of another program's machine outlets to its
// refusals and to what it records: the outlets by auth, in the order named, across
// calls.
func TestIssuesTokensFor(t *testing.T) {
	t.Parallel()

	const (
		staff   = "example.com/acme/beacon/pkg/auth/staff"
		members = "example.com/acme/beacon/pkg/auth/members"
	)
	tests := []struct {
		name    string
		options []ResourceOption
		want    []issuedOutlets
		wantErr string
	}{
		{
			name:    "an import path that is none",
			options: []ResourceOption{IssuesTokensFor("/pkg/auth/staff/", "devices")},
			wantErr: `IssuesTokensFor("/pkg/auth/staff/") requires an import path: the auth package whose Auth issues the outlets' tokens, such as "github.com/acme/beacon/pkg/auth/staff"`,
		},
		{
			name:    "no outlet named",
			options: []ResourceOption{IssuesTokensFor(staff)},
			wantErr: `IssuesTokensFor("example.com/acme/beacon/pkg/auth/staff") names no outlet: name each machine outlet another program of the application declares with Tokens("example.com/acme/beacon/pkg/auth/staff")`,
		},
		{
			name:    "a name that is no outlet's",
			options: []ResourceOption{IssuesTokensFor(staff, "the-devices")},
			wantErr: `IssuesTokensFor("example.com/acme/beacon/pkg/auth/staff") names the outlet "the-devices", which is no outlet's name: name it as its own program declares it, a lowerCamelCase name matching ^[a-z][a-zA-Z0-9]*$`,
		},
		{
			name:    "a name twice in one call",
			options: []ResourceOption{IssuesTokensFor(staff, "devices", "devices")},
			wantErr: `IssuesTokensFor("example.com/acme/beacon/pkg/auth/staff") names the outlet "devices" twice: an Auth registers one machine outlet under a name`,
		},
		{
			name:    "a name twice across calls",
			options: []ResourceOption{IssuesTokensFor(staff, "devices"), IssuesTokensFor(staff, "devices")},
			wantErr: `IssuesTokensFor("example.com/acme/beacon/pkg/auth/staff") names the outlet "devices" twice: an Auth registers one machine outlet under a name`,
		},
		{
			name:    "two calls for one auth with different names, in order",
			options: []ResourceOption{IssuesTokensFor(staff, "devices", "default"), IssuesTokensFor(staff, "import")},
			want:    []issuedOutlets{{importPath: staff, outlets: []string{"devices", "default", "import"}}},
		},
		{
			name:    "one name under two auths is two outlets",
			options: []ResourceOption{IssuesTokensFor(staff, "devices"), IssuesTokensFor(members, "devices")},
			want:    []issuedOutlets{{importPath: staff, outlets: []string{"devices"}}, {importPath: members, outlets: []string{"devices"}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rg := &resourceGenerator{}
			var err error
			for _, option := range tt.options {
				opt, ok := option.(resourceOption)
				if !ok {
					t.Fatal("IssuesTokensFor must be a resourceOption")
				}
				if err = opt(rg); err != nil {
					break
				}
			}
			if tt.wantErr != "" {
				if err == nil || !strings.HasSuffix(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want %q", err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if diff := cmp.Diff(tt.want, rg.issuedOutlets, cmp.AllowUnexported(issuedOutlets{})); diff != "" {
				t.Errorf("issuedOutlets mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// Test_applyResourceGeneratorDefaults_issuesTokensFor holds a declaration of another
// program's machine outlets to a program that generates an auth's management.
func Test_applyResourceGeneratorDefaults_issuesTokensFor(t *testing.T) {
	t.Parallel()

	rg := &resourceGenerator{client: &client{}, issuedOutlets: []issuedOutlets{{importPath: "example.com/acme/beacon/pkg/auth/staff", outlets: []string{"devices"}}}}
	want := `IssuesTokensFor("example.com/acme/beacon/pkg/auth/staff") requires GenerateIdentity: the declaration names what the auth's generated opening registers, and this program generates no auth's management; declare it in the program that does`
	if err := applyResourceGeneratorDefaults(rg); err == nil || !strings.HasSuffix(err.Error(), want) {
		t.Errorf("applyResourceGeneratorDefaults() error = %v, want %q", err, want)
	}
	rg.identityTree = "pkg/identity"
	if err := applyResourceGeneratorDefaults(rg); err != nil {
		t.Errorf("applyResourceGeneratorDefaults() with GenerateIdentity error = %v, want none", err)
	}
}

func Test_validateOutletConfig(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		genRoutes    bool
		routePrefix  string
		extraOutlets []routerOutlet
		wantErr      bool
		wantContains string
	}{
		{name: "no extra outlets needs nothing", genRoutes: false},
		{
			name:         "requires GenerateRoutes",
			extraOutlets: []routerOutlet{{name: "automation", prefix: "automation"}},
			wantErr:      true, wantContains: "requires GenerateRoutes",
		},
		{
			name: "distinct prefixes pass", genRoutes: true, routePrefix: "api",
			extraOutlets: []routerOutlet{{name: "automation", prefix: "automation"}, {name: "partnerApi", prefix: "partner"}},
		},
		{
			name: "duplicate name rejected", genRoutes: true, routePrefix: "api",
			extraOutlets: []routerOutlet{{name: "automation", prefix: "automation"}, {name: "automation", prefix: "machine"}},
			wantErr:      true, wantContains: "redeclares outlet",
		},
		{
			name: "case-insensitive duplicate name rejected", genRoutes: true, routePrefix: "api",
			extraOutlets: []routerOutlet{{name: "partnerApi", prefix: "partner"}, {name: "partnerapi", prefix: "machine"}},
			wantErr:      true, wantContains: "redeclares outlet",
		},
		{
			name: "prefix equal to default rejected", genRoutes: true, routePrefix: "api",
			extraOutlets: []routerOutlet{{name: "automation", prefix: "api"}},
			wantErr:      true, wantContains: "must not equal or nest",
		},
		{
			name: "prefix nested under default rejected", genRoutes: true, routePrefix: "api",
			extraOutlets: []routerOutlet{{name: "automation", prefix: "api/v2"}},
			wantErr:      true, wantContains: "must not equal or nest",
		},
		{
			name: "default nested under prefix rejected", genRoutes: true, routePrefix: "machine/api",
			extraOutlets: []routerOutlet{{name: "automation", prefix: "machine"}},
			wantErr:      true, wantContains: "must not equal or nest",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rg := &resourceGenerator{genRoutes: tt.genRoutes, routePrefix: tt.routePrefix, extraOutlets: tt.extraOutlets}
			err := rg.validateOutletConfig()
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}
				if !strings.Contains(err.Error(), tt.wantContains) {
					t.Fatalf("error %q does not contain %q", err, tt.wantContains)
				}

				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestServesSessions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		options []OutletOption
		want    bool
	}{
		{name: "without the option the outlet serves no sessions", options: nil, want: false},
		{name: "the option marks the outlet session-serving", options: []OutletOption{ServesSessions()}, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rg := &resourceGenerator{}
			opt, ok := WithRouterOutlet("portal", "portal", tt.options...).(resourceOption)
			if !ok {
				t.Fatal("WithRouterOutlet must be a resourceOption")
			}
			if err := opt(rg); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := rg.extraOutlets[0].servesSessions; got != tt.want {
				t.Errorf("servesSessions = %v, want %v", got, tt.want)
			}
		})
	}
}

func Test_validateTypescriptOutletTargets(t *testing.T) {
	t.Parallel()

	outlets := []routerOutlet{
		{name: "portal", prefix: "portal", servesSessions: true},
		{name: "automation", prefix: "automation"},
	}

	tests := []struct {
		name         string
		options      []TSOption
		wantErr      bool
		wantContains string
	}{
		{name: "a target without ForOutlet serves the default outlet"},
		{name: "naming the default outlet explicitly passes", options: []TSOption{ForOutlet("default")}},
		{name: "a session-serving outlet passes", options: []TSOption{ForOutlet("portal")}},
		{
			name: "a session-less outlet is rejected", options: []TSOption{ForOutlet("automation")},
			wantErr: true, wantContains: "does not serve browser sessions",
		},
		{
			name: "an undeclared outlet is rejected", options: []TSOption{ForOutlet("bogus")},
			wantErr: true, wantContains: "undeclared outlet",
		},
		{
			name: "an empty outlet name is rejected", options: []TSOption{ForOutlet("")},
			wantErr: true, wantContains: "requires an outlet name",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rg := &resourceGenerator{
				routePrefix:       "api",
				extraOutlets:      outlets,
				typescriptTargets: []typescriptTarget{{destination: "ui/src", options: tt.options}},
			}
			err := rg.validateTypescriptOutletTargets()
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}
				if !strings.Contains(err.Error(), tt.wantContains) {
					t.Fatalf("error %q does not contain %q", err, tt.wantContains)
				}

				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func Test_outletMembership_OnOutlet(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		outlets []string
		query   string
		want    bool
	}{
		{name: "unannotated is on default", outlets: nil, query: "default", want: true},
		{name: "unannotated is not on extras", outlets: nil, query: "automation", want: false},
		{name: "naming an outlet replaces the default", outlets: []string{"automation"}, query: "default", want: false},
		{name: "named outlet matches", outlets: []string{"automation"}, query: "automation", want: true},
		{name: "default kept when named", outlets: []string{"default", "automation"}, query: "default", want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := &outletMembership{OutletNames: tt.outlets}
			if got := m.OnOutlet(tt.query); got != tt.want {
				t.Errorf("OnOutlet(%q) = %v, want %v", tt.query, got, tt.want)
			}
		})
	}
}

// TestWithTypes pins the option's reading: every package named is loaded with the run and
// joins the writable set, in option order, and nothing else about the client changes.
func TestWithTypes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		opts      []option
		wantTypes []packageDir
		wantLoad  []string
	}{
		{name: "no option names no package", wantTypes: nil, wantLoad: nil},
		{name: "one package", opts: []option{WithTypes("pkg/telemetry")}, wantTypes: []packageDir{"pkg/telemetry"}, wantLoad: []string{"pkg/telemetry"}},
		{
			name:      "several packages, in option order",
			opts:      []option{WithTypes("pkg/telemetry"), WithRPC("pkg/rpc"), WithTypes("pkg/cms")},
			wantTypes: []packageDir{"pkg/telemetry", "pkg/cms"},
			wantLoad:  []string{"pkg/telemetry", "pkg/rpc", "pkg/cms"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := &client{}
			if err := resolveOptions(c, tt.opts); err != nil {
				t.Fatalf("resolveOptions() error = %v", err)
			}
			if diff := cmp.Diff(tt.wantTypes, c.types); diff != "" {
				t.Errorf("types mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantLoad, c.loadPackages); diff != "" {
				t.Errorf("loadPackages mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
