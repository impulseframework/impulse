package transition

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/authpkg"
	"github.com/impulseframework/impulse/cmd/impulse/internal/check"
)

func TestMethodCommand(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		method Method
		want   string
	}{
		{name: "password", method: Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodPassword}}, want: "impulse add method staff password"},
		{name: "a directory method with its shape", method: Method{Auth: "members", Spec: authpkg.Method{Kind: app.MethodGoogle, Name: "workspace", Authority: AuthorityApplication, Slot: authpkg.SlotListed}}, want: "impulse add method members google workspace --authority application --slot listed"},
		{name: "an organization's identity provider under its name", method: Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodOIDC, Name: "okta", Authority: AuthorityApplication}}, want: "impulse add method staff oidc okta --authority application"},
		{name: "an organization's identity provider with the words its people read", method: Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodOIDC, Name: "company-sso", Authority: AuthorityApplication, Label: "Lakeside ID"}}, want: `impulse add method staff oidc company-sso --authority application --label "Lakeside ID"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.method.Command(); got != tt.want {
				t.Errorf("Command() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestMethodValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		method  Method
		wantErr string
	}{
		{name: "a Google method on the staff auth", method: Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodGoogle, Name: "workspace", Authority: AuthorityApplication}}},
		{name: "no such auth", method: Method{Auth: "partners", Spec: authpkg.Method{Kind: app.MethodPassword}}, wantErr: "no auth package pkg/auth/partners"},
		{name: "the registration exists", method: Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodPassword}}, wantErr: "the staff auth registers password already"},
		{name: "a directory method without an authority", method: Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodAzure, Name: "directory"}}, wantErr: "the directory method needs --authority"},
		{name: "a slot the kind lacks", method: Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodAzure, Name: "directory", Authority: AuthorityApplication, Slot: "galaxy"}}, wantErr: "galaxy"},
		{name: "the directory authority with any organization", method: Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodAzure, Name: "directory", Authority: AuthorityDirectory, Slot: authpkg.SlotAny}}, wantErr: "role synchronization follows one tenant's roles"},
		{name: "the directory authority beside the password method", method: Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodGoogle, Name: "workspace", Authority: AuthorityDirectory}}, wantErr: "a registration whose directory writes the roles stands alone on its auth"},
		{name: "an identity provider on the staff auth", method: Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodOIDC, Name: "okta", Authority: AuthorityApplication}}},
		{name: "an identity provider without an authority", method: Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodOIDC, Name: "okta"}}, wantErr: "the okta method needs --authority"},
		{name: "an identity provider whose token names the roles, beside the password method", method: Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodOIDC, Name: "okta", Authority: AuthorityDirectory}}, wantErr: "a registration whose directory writes the roles stands alone on its auth"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			files := authFiles(t)
			files["cmd/generate/resourcegenerator/main.go"] = beaconRouterProgram
			err := tt.method.Validate(beacon(t, files))
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate() error = %v", err)
				}

				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Validate() error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

// consoleUnderPathProgram is beaconRouterProgram with the console served under /console,
// its API under /console/api.
var consoleUnderPathProgram = strings.Replace(strings.Replace(beaconRouterProgram,
	"generation.GenerateRoutes(\"pkg/router\", \"api\",", "generation.GenerateRoutes(\"pkg/router\", \"console/api\",", 1),
	"generation.WebApp(\"/\")", "generation.WebApp(\"/console\")", 1)

// consoleWithoutWebProgram is beaconRouterProgram with the console serving no browser
// application, so nothing names a login page for the staff auth.
var consoleWithoutWebProgram = strings.Replace(beaconRouterProgram, "\t\t\tgeneration.WebApp(\"/\"),\n", "", 1)

func TestMethodApply(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		method Method
		extra  map[string]string
		// without are fixture files the case's application does not have.
		without     []string
		wantDid     []string
		wantSkipped []string
		// wantNotSkipped are words no skipped line carries: an obligation the shape does
		// not have.
		wantNotSkipped []string
		check          func(t *testing.T, a *app.App)
		// tidiedGoMod is the go.mod the tidy script leaves; empty leaves go.mod as it is.
		tidiedGoMod string
		tidyErr     error
		generateErr error
		wantErr     string
	}{
		{
			name:   "a Google method under the application authority",
			method: Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodGoogle, Name: "workspace", Authority: AuthorityApplication}},
			wantDid: []string{
				"pkg/auth/staff/workspace.go: the workspace method (google, one Workspace, role membership the application's): its registration constant, its settings, and Settings.RegisterWorkspace, which registers it on the Auth",
				"pkg/auth/staff/staff.go: the generated opening (staffidentity.Open) registers the workspace method through Settings.RegisterWorkspace, which the method's file declares, and Settings carries its WorkspaceSettings and the LoginURL",
				`cmd/generate/resourcegenerator/main.go: generation.GoogleMethod("workspace") declared on 1 outlet Auth option(s) bound to the staff auth, so the generated router mounts user/workspace/login and the callback and the methods route offers it, where the registration has a client ID`,
				"Procfile: 2 go run command(s) build with -tags skipAuth, so the staff auth's directory is simulated in development",
				"ran go generate ./..., so the router mounts the method's routes and the login page offers it",
			},
			wantSkipped: []string{
				"pkg/config/data.go: no environment struct (env := &T{}) to add the workspace method's variables to; read APP_STAFF_WORKSPACE_HOSTED_DOMAIN, APP_STAFF_WORKSPACE_ADMINISTERED_WORKSPACES, APP_STAFF_WORKSPACE_CLIENT_ID, APP_STAFF_WORKSPACE_CLIENT_SECRET, APP_STAFF_WORKSPACE_REDIRECT_URL and pass them in staff.Settings.Workspace",
				"no environment template (.envrc.template, .env.template, .env.example) to add the workspace method's variables to (APP_STAFF_WORKSPACE_HOSTED_DOMAIN, APP_STAFF_WORKSPACE_ADMINISTERED_WORKSPACES, APP_STAFF_WORKSPACE_CLIENT_ID, APP_STAFF_WORKSPACE_CLIENT_SECRET, APP_STAFF_WORKSPACE_REDIRECT_URL)",
				`test/integration/harness_test.go and cmd/deployment/migrate/main_test.go: the workspace registration is made only where its client ID is set, and then validates its organization slot whether or not the directory is simulated, so give the staff auth's construction in the harness Workspace: staff.WorkspaceSettings{ClientID: "staff-dev", HostedDomain: "example.com", RedirectURL: <the URL of the harness's test server> + "/api/user/workspace/callback"} and set APP_STAFF_WORKSPACE_CLIENT_ID=staff-dev and APP_STAFF_WORKSPACE_HOSTED_DOMAIN=example.com where the migrate run's environment is`,
			},
			wantNotSkipped: []string{"GroupPrefix", "GROUP_PREFIX", "role groups' prefix"},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				file := read(t, a, "pkg/auth/staff/workspace.go")
				for _, want := range []string{"package staff", `const WorkspaceRegistration = "workspace"`, "type WorkspaceSettings struct", "func (s *Settings) RegisterWorkspace(authSession *Session, accessClient *access.Client) {\n", "\tgoogle.SignIn(authSession, WorkspaceRegistration, nil, &google.Config{\n", "google.Workspace(WorkspaceRegistration, settings.Workspace.HostedDomain)", "the method is invite only until an administrator opens it to sign-up", "google.DisableRoleSync()"} {
					if !strings.Contains(file, want) {
						t.Errorf("workspace.go lacks %q:\n%s", want, file)
					}
				}
				main := read(t, a, "pkg/auth/staff/staff.go")
				leavesNew(t, main)
				for _, want := range []string{"type Handlers = staffidentity.Handlers\n", "\tWorkspace WorkspaceSettings\n", "\tLoginURL string\n"} {
					if !strings.Contains(main, want) {
						t.Errorf("staff.go lacks %q:\n%s", want, main)
					}
				}
				if program := read(t, a, "cmd/generate/resourcegenerator/main.go"); !strings.Contains(program, `generation.Auth("example.com/acme/beacon/pkg/auth/staff", generation.PasswordMethod(), generation.GoogleMethod("workspace"))`) {
					t.Errorf("program = %s", program)
				}
			},
		},
		{
			name:   "a Google method whose roles the application assigns starts invite only, and the brief names the grants",
			method: Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodGoogle, Name: "workspace", Authority: AuthorityApplication}},
			wantDid: []string{
				"pkg/auth/staff/workspace.go: the workspace method (google, one Workspace, role membership the application's): its registration constant, its settings, and Settings.RegisterWorkspace, which registers it on the Auth",
				`cmd/generate/resourcegenerator/main.go: generation.GoogleMethod("workspace") declared on 1 outlet Auth option(s) bound to the staff auth, so the generated router mounts user/workspace/login and the callback and the methods route offers it, where the registration has a client ID`,
			},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				file := read(t, a, "pkg/auth/staff/workspace.go")
				for _, retired := range []string{"Accounts:", "signin.InvitedUsersOnly", "signin.MembersOfDirectory", "signin.OpenSignUp"} {
					if strings.Contains(file, retired) {
						t.Errorf("workspace.go names an account rule (%s), which no registration takes:\n%s", retired, file)
					}
				}
				if program := read(t, a, "cmd/generate/resourcegenerator/main.go"); !strings.Contains(program, `generation.Auth("example.com/acme/beacon/pkg/auth/staff", generation.PasswordMethod(), generation.GoogleMethod("workspace"))`) {
					t.Errorf("program = %s", program)
				}
				meaning := (&Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodGoogle, Name: "workspace", Authority: AuthorityApplication}}).Meaning()
				if !strings.Contains(meaning, "the generated management of the staff auth sends it (the `InviteStaffUser` method), so grant Execute on it to the role that invites in the role file") {
					t.Errorf("Meaning() lacks the grant on the method that invites:\n%s", meaning)
				}
			},
		},
		{
			name:   "a Google method admitting any Google account is as wide as the slot says and no wider in code: it starts invite only too",
			method: Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodGoogle, Name: "sign-up", Slot: authpkg.SlotAny, Authority: AuthorityApplication}},
			wantDid: []string{
				"pkg/auth/staff/sign-up.go: the sign-up method (google, any Google account, role membership the application's): its registration constant, its settings, and Settings.RegisterSignUp, which registers it on the Auth",
				`cmd/generate/resourcegenerator/main.go: generation.GoogleMethod("sign-up") declared on 1 outlet Auth option(s) bound to the staff auth, so the generated router mounts user/sign-up/login and the callback and the methods route offers it, where the registration has a client ID`,
			},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				file := read(t, a, "pkg/auth/staff/sign-up.go")
				for _, retired := range []string{"Accounts:", "signin.OpenSignUp", "signin.MembersOfDirectory"} {
					if strings.Contains(file, retired) {
						t.Errorf("sign-up.go names an account rule (%s), which no registration takes:\n%s", retired, file)
					}
				}
				if program := read(t, a, "cmd/generate/resourcegenerator/main.go"); !strings.Contains(program, `generation.Auth("example.com/acme/beacon/pkg/auth/staff", generation.PasswordMethod(), generation.GoogleMethod("sign-up"))`) {
					t.Errorf("program = %s", program)
				}
				meaning := (&Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodGoogle, Name: "sign-up", Slot: authpkg.SlotAny, Authority: AuthorityApplication}}).Meaning()
				for _, want := range []string{
					"Its organization slot is any Google account, which is how wide the method is.",
					"`OpenStaffSignUp` opens one, after a warning that says who that admits for a method this wide",
					"with tenants they hold no role and create a tenant of their own through the generated create-your-tenant route, which refuses while no method is open",
				} {
					if !strings.Contains(meaning, want) {
						t.Errorf("Meaning() lacks %q:\n%s", want, meaning)
					}
				}
				for _, retired := range []string{"@tenant(creation", ".OpenSignUp()", "signin.OpenSignUp"} {
					if strings.Contains(meaning, retired) {
						t.Errorf("Meaning() names %s, which is no longer declared:\n%s", retired, meaning)
					}
				}
			},
		},
		{
			name:   "an Entra method under the application authority, read from the environment struct",
			method: Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodAzure, Name: "directory", Authority: AuthorityApplication}},
			extra:  map[string]string{"pkg/config/data.go": authConfigEnv},
			wantDid: []string{
				"pkg/auth/staff/directory.go: the directory method (azure, one tenant, role membership the application's): its registration constant, its settings, and Settings.RegisterDirectory, which registers it on the Auth",
				"pkg/config/data.go: dataConfig reads the staff auth's directory registration from APP_STAFF_DIRECTORY_TENANT_ID, APP_STAFF_DIRECTORY_ADMINISTERED_TENANTS, APP_STAFF_DIRECTORY_CLIENT_ID, APP_STAFF_DIRECTORY_CLIENT_SECRET, APP_STAFF_DIRECTORY_REDIRECT_URL, and the staff.Settings literal in NewDataConfiguration (an application composed before the staffSettings method) passes them",
				`cmd/generate/resourcegenerator/main.go: generation.AzureMethod("directory") declared on 1 outlet Auth option(s) bound to the staff auth, so the generated router mounts user/directory/login, the callback and the front-channel logout and the methods route offers it, where the registration has a client ID`,
				"pkg/config/data.go: LoginURL is /login, the login page of the browser application the staff auth is served on",
			},
			wantSkipped: []string{
				`test/integration/harness_test.go and cmd/deployment/migrate/main_test.go: the directory registration is made only where its client ID is set, and then validates its organization slot whether or not the directory is simulated, so give the staff auth's construction in the harness Directory: staff.DirectorySettings{ClientID: "staff-dev", TenantID: "00000000-0000-0000-0000-000000000000", RedirectURL: <the URL of the harness's test server> + "/api/user/directory/callback"} and set APP_STAFF_DIRECTORY_CLIENT_ID=staff-dev and APP_STAFF_DIRECTORY_TENANT_ID=00000000-0000-0000-0000-000000000000 where the migrate run's environment is`,
			},
			wantNotSkipped: []string{"GroupPrefix", "GROUP_PREFIX", "role groups' prefix"},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				file := read(t, a, "pkg/auth/staff/directory.go")
				for _, want := range []string{"azure.Tenant(settings.Directory.TenantID)", "signin.DisableRoleSync()", "func (s *Settings) RegisterDirectory(authSession *Session, accessClient *access.Client) {\n"} {
					if !strings.Contains(file, want) {
						t.Errorf("directory.go lacks %q:\n%s", want, file)
					}
				}
				data := read(t, a, "pkg/config/data.go")
				for _, want := range []string{
					"\tStaffDirectoryTenantID            string `env:\"APP_STAFF_DIRECTORY_TENANT_ID\"`\n",
					"\tStaffDirectoryClientSecret        string `env:\"APP_STAFF_DIRECTORY_CLIENT_SECRET\"        secret:\"true\"`\n",
					"\t\tDirectory: staff.DirectorySettings{\n\t\t\tTenantID:            env.StaffDirectoryTenantID,\n\t\t\tAdministeredTenants: env.StaffDirectoryAdministeredTenants,\n\t\t\tClientID:            env.StaffDirectoryClientID,\n\t\t\tClientSecret:        env.StaffDirectoryClientSecret,\n\t\t\tRedirectURL:         env.StaffDirectoryRedirectURL,\n\t\t},\n",
					"\t\tLoginURL:       \"/login\",\n",
				} {
					if !strings.Contains(data, want) {
						t.Errorf("data.go lacks %q:\n%s", want, data)
					}
				}
			},
		},
		{
			name:   "an Entra method's settings join the staff auth's settings function",
			method: Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodAzure, Name: "directory", Authority: AuthorityApplication}},
			extra:  map[string]string{"pkg/config/data.go": authConfigSettings},
			wantDid: []string{
				"pkg/config/data.go: dataConfig reads the staff auth's directory registration from APP_STAFF_DIRECTORY_TENANT_ID, APP_STAFF_DIRECTORY_ADMINISTERED_TENANTS, APP_STAFF_DIRECTORY_CLIENT_ID, APP_STAFF_DIRECTORY_CLIENT_SECRET, APP_STAFF_DIRECTORY_REDIRECT_URL, and dataConfig.staffSettings passes them",
				"pkg/config/data.go: LoginURL is /login, the login page of the browser application the staff auth is served on",
			},
			wantNotSkipped: []string{"LoginURL is set to /login"},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				data := read(t, a, "pkg/config/data.go")
				for _, want := range []string{
					// The constructor is as it was: the settings come from the function.
					"\tstaffAuth, err := staff.New(ctx, spannerClient, env.staffSettings(cookieKey))\n",
					"\tStaffDirectoryTenantID            string `env:\"APP_STAFF_DIRECTORY_TENANT_ID\"`\n",
					"func (env *dataConfig) staffSettings(cookieKey string) *staff.Settings {\n\treturn &staff.Settings{\n\t\tCookieKey:      cookieKey,\n\t\tSessionTimeout: env.SessionTimeout,\n\t\tLoginURL:       \"/login\",\n\t\tDirectory: staff.DirectorySettings{\n\t\t\tTenantID:            env.StaffDirectoryTenantID,\n\t\t\tAdministeredTenants: env.StaffDirectoryAdministeredTenants,\n\t\t\tClientID:            env.StaffDirectoryClientID,\n\t\t\tClientSecret:        env.StaffDirectoryClientSecret,\n\t\t\tRedirectURL:         env.StaffDirectoryRedirectURL,\n\t\t},\n\t}\n}\n",
				} {
					if !strings.Contains(data, want) {
						t.Errorf("data.go lacks %q:\n%s", want, data)
					}
				}
			},
		},
		{
			name:   "an organization's identity provider where the tenants declare their directories: the declaration has to admit it",
			method: Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodOIDC, Name: "okta", Authority: AuthorityApplication}},
			extra: map[string]string{
				"pkg/config/data.go":                  authConfigSettings,
				"pkg/resources/tenant_directories.go": "package resources\n\ntype (\n\t// @resource\n\t// @permissionScope(domain)\n\t// @tenantDirectory\n\tTenantDirectory struct {\n\t\t// @domain\n\t\tTenantID string `spanner:\"TenantId\"`\n\t\t// @directoryMethod\n\t\tMethod string `spanner:\"Method\"`\n\t\t// @directoryConnection\n\t\tConnection string `spanner:\"Connection\"`\n\t}\n)\n",
			},
			wantSkipped: []string{
				`pkg/resources/tenant_directories.go: the tenants declare the directory their people enter through (TenantDirectory), and a sign-in through okta is a directory's to the sign-in policy, method oidc under the connection "okta": a tenant's administrator who is signed in through it makes it the tenant's directory on the console's Sign-in page, and a tenant that is directory only then admits the people who sign in through it and nobody else, while a tenant that is not admits everyone it seats, however they signed in. The record's method column must admit oidc for a tenant to take the provider: add tenancy composes the column's check with google, azure, workos and oidc, so a table whose check names fewer needs a migration that adds oidc, and the Sign-in page names the directory by what its directoryKinds calls the method`,
			},
		},
		{
			name:   "an organization's identity provider, registered where its client ID is set, with a secret and an issuer to give the harness",
			method: Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodOIDC, Name: "okta", Authority: AuthorityApplication}},
			extra:  map[string]string{"pkg/config/data.go": authConfigSettings},
			wantDid: []string{
				"pkg/auth/staff/okta.go: the okta method (oidc, one organization's identity provider, role membership the application's): its registration constant, its settings, and Settings.RegisterOkta, which registers it on the Auth",
				"pkg/auth/staff/staff.go: the generated opening (staffidentity.Open) registers the okta method through Settings.RegisterOkta, which the method's file declares, and Settings carries its OktaSettings and the LoginURL",
				"pkg/config/data.go: dataConfig reads the staff auth's okta registration from APP_STAFF_OKTA_ISSUER, APP_STAFF_OKTA_CLIENT_ID, APP_STAFF_OKTA_CLIENT_SECRET, APP_STAFF_OKTA_REDIRECT_URL, and dataConfig.staffSettings passes them",
				`cmd/generate/resourcegenerator/main.go: generation.OIDCMethod("okta") declared on 1 outlet Auth option(s) bound to the staff auth, so the generated router mounts user/okta/login and the callback and the methods route offers it, where the registration has a client ID`,
				// No words were given: the brief says what people read and names the file
				// where the provider's own name goes.
				`cmd/generate/resourcegenerator/main.go: people read the okta method as "Okta", words made from its registration name, on the login page's button (Sign in with Okta) and in the lists of a person's ways to sign in; to show the provider's own name, chain .Labeled("<words>") on the declaration (generation.OIDCMethod("okta").Labeled("Lakeside ID")) and run go generate ./...`,
				"Procfile: 2 go run command(s) build with -tags skipAuth, so the staff auth's directory is simulated in development",
				"ran go generate ./..., so the router mounts the method's routes and the login page offers it",
				"pkg/config/data.go: LoginURL is /login, the login page of the browser application the staff auth is served on",
			},
			wantSkipped: []string{
				`test/integration/harness_test.go and cmd/deployment/migrate/main_test.go: the okta registration is made only where its client ID is set, and then validates its issuer whether or not the directory is simulated, so give the staff auth's construction in the harness Okta: staff.OktaSettings{ClientID: "staff-dev", Issuer: "https://provider.example.com", RedirectURL: <the URL of the harness's test server> + "/api/user/okta/callback"} and set APP_STAFF_OKTA_CLIENT_ID=staff-dev and APP_STAFF_OKTA_ISSUER=https://provider.example.com where the migrate run's environment is`,
			},
			// Registered wherever it has a client: no cast, no placement block, nothing said of
			// where the provider is configured, and no organization slot; and no tenant declares
			// directories here, so nothing is said of a declaration.
			wantNotSkipped: []string{"cast.json", "placement.json", "ADMINISTERED", "organization slot", "connection_not_in_tenant"},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				file := read(t, a, "pkg/auth/staff/okta.go")
				for _, want := range []string{"package staff", `const OktaRegistration = "okta"`, "type OktaSettings struct", "func (s *Settings) RegisterOkta(authSession *Session, accessClient *access.Client) {\n", "\toidc.SignIn(authSession, OktaRegistration", "\t\tIssuer:       s.Okta.Issuer,\n", "\t\tClientSecret: s.Okta.ClientSecret,\n", "\t\tConnection:   OktaRegistration,\n", "\t\tRoleSync:     signin.DisableRoleSync(),\n\t\tLoginURL:     s.LoginURL,\n", "the method is invite only until an administrator opens it to sign-up"} {
					if !strings.Contains(file, want) {
						t.Errorf("okta.go lacks %q:\n%s", want, file)
					}
				}
				for _, unwanted := range []string{"Attesting", "Issuer == \"\""} {
					if strings.Contains(file, unwanted) {
						t.Errorf("okta.go carries %q, the persona method's:\n%s", unwanted, file)
					}
				}
				for _, unwanted := range []string{"ClientID == \"\"", "h.okta == nil"} {
					if strings.Contains(file, unwanted) {
						t.Errorf("okta.go carries a check of its own, %q, where the rule is the session library's:\n%s", unwanted, file)
					}
				}
				main := read(t, a, "pkg/auth/staff/staff.go")
				leavesNew(t, main)
				for _, want := range []string{"type Handlers = staffidentity.Handlers\n", "\tOkta OktaSettings\n", "\tLoginURL string\n"} {
					if !strings.Contains(main, want) {
						t.Errorf("staff.go lacks %q:\n%s", want, main)
					}
				}
				data := read(t, a, "pkg/config/data.go")
				for _, want := range []string{
					"\tStaffOktaIssuer       string `env:\"APP_STAFF_OKTA_ISSUER\"`\n",
					"\tStaffOktaClientSecret string `env:\"APP_STAFF_OKTA_CLIENT_SECRET\" secret:\"true\"`\n",
					"\t\tOkta: staff.OktaSettings{\n\t\t\tIssuer:       env.StaffOktaIssuer,\n\t\t\tClientID:     env.StaffOktaClientID,\n\t\t\tClientSecret: env.StaffOktaClientSecret,\n\t\t\tRedirectURL:  env.StaffOktaRedirectURL,\n\t\t},\n",
				} {
					if !strings.Contains(data, want) {
						t.Errorf("data.go lacks %q:\n%s", want, data)
					}
				}
				if program := read(t, a, "cmd/generate/resourcegenerator/main.go"); !strings.Contains(program, `generation.Auth("example.com/acme/beacon/pkg/auth/staff", generation.PasswordMethod(), generation.OIDCMethod("okta"))`) {
					t.Errorf("program = %s", program)
				}
			},
		},
		{
			name:   "an organization's identity provider added with the words its people read: the declaration carries them and the brief names the file",
			method: Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodOIDC, Name: "company-sso", Authority: AuthorityApplication, Label: "Lakeside ID"}},
			extra:  map[string]string{"pkg/config/data.go": authConfigSettings},
			wantDid: []string{
				`cmd/generate/resourcegenerator/main.go: generation.OIDCMethod("company-sso").Labeled("Lakeside ID") declared on 1 outlet Auth option(s) bound to the staff auth, so the generated router mounts user/company-sso/login and the callback and the methods route offers it, where the registration has a client ID`,
				`cmd/generate/resourcegenerator/main.go: people read the company-sso method as "Lakeside ID", on the login page's button (Sign in with Lakeside ID) and in the lists of a person's ways to sign in; the words are the declaration's .Labeled("Lakeside ID"), so change them there and run go generate ./...`,
			},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				if program := read(t, a, "cmd/generate/resourcegenerator/main.go"); !strings.Contains(program, `generation.Auth("example.com/acme/beacon/pkg/auth/staff", generation.PasswordMethod(), generation.OIDCMethod("company-sso").Labeled("Lakeside ID"))`) {
					t.Errorf("program = %s", program)
				}
				// The words are the page's alone: the registration name stays the key in the
				// method file, its routes and its variables.
				file := read(t, a, "pkg/auth/staff/company-sso.go")
				for _, want := range []string{`const CompanySsoRegistration = "company-sso"`, "Connection:   CompanySsoRegistration,"} {
					if !strings.Contains(file, want) {
						t.Errorf("company-sso.go lacks %q:\n%s", want, file)
					}
				}
				if strings.Contains(file, "Lakeside") {
					t.Errorf("company-sso.go carries the words, which the declaration alone holds:\n%s", file)
				}
			},
		},
		{
			name:   "a persona method, registered where the provider is configured, with its cast",
			method: Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodPersona, Name: "persona"}},
			extra:  map[string]string{".envrc.template": "export PORT=8090\n", migrateTest: "package main\n"},
			wantDid: []string{
				"pkg/auth/staff/persona.go: the persona method (persona, the persona provider, role membership the application's): its registration constant, its settings, and Settings.RegisterPersona, which registers it on the Auth",
				"pkg/auth/staff/cast.json and pkg/auth/staff/cast.go: the cast of the persona sign-in, empty, and the file that embeds it, reads it (Cast) and seeds its accounts (SeedCast)",
				"pkg/auth/staff/staff.go: the generated opening (staffidentity.Open) registers the persona method through Settings.RegisterPersona, which the method's file declares, and Settings carries its PersonaSettings and the LoginURL",
				`cmd/generate/resourcegenerator/main.go: generation.PersonaMethod("persona") declared on 1 outlet Auth option(s) bound to the staff auth, so the generated router mounts user/persona/login and the callback and the methods route offers it, where the provider is configured`,
				"ran go generate ./..., so the router mounts the method's routes and the login page offers it",
			},
			wantSkipped: []string{
				"pkg/auth/staff/cast.json: name the personas (login, name, email, roles from roles.json); impulse check and bedrock check refuse an empty cast (persona-cast), since a persona sign-in with nobody to sign in as deploys nothing useful",
				"pkg/deploy/deploy.go: seed the cast under -seed by setting Seeded on the command, a function that calls data.Staff().SeedCast(ctx, out), so the environments that take the seed hold the personas' accounts for the sign-in to link, and one whose cast gives a persona the Super Administrator role invites no first administrator and needs no mailbox. A persona seeded earlier is given the roles its entry names that it does not hold, each said on out, and nothing is taken: a role that left the cast stays on the account",
				"cmd/bootstrap/main.go: seed the cast in development too by setting AfterLogins on the bootstrap, a function that calls data.Staff().SeedCast(ctx, out), so a development run holds the cast's accounts and the Persona button's page lists them",
				"cmd/deployment/migrate/main_test.go: once Seeded seeds the cast, the -seed case expects what the run then does. Where the cast gives a persona the Super Administrator role, the staff auth invites nobody, so the run ends 0 (unless another auth still invites its first administrator) and prints the seed's lines, one for each role given, then the line the case for a database where somebody already holds the role expects: the case expects that output in place of the refusal for want of a mailbox. Where the cast gives the role to nobody, the case stands",
				`placement.json: name the persona provider under persona ({"issuer": the provider's URL, "clientId": the application's client ID root, both from the provider's registration of the application}), so bedrock sets APP_STAFF_PERSONA_ISSUER in the first environment and its pull requests, derives APP_STAFF_PERSONA_CLIENT_ID and APP_STAFF_PERSONA_REDIRECT_URL, and registers each deployment with the provider after traffic; without it the method is registered nowhere`,
				"pkg/config/data.go: no environment struct (env := &T{}) to add the persona method's variables to; read APP_STAFF_PERSONA_ISSUER, APP_STAFF_PERSONA_CLIENT_ID, APP_STAFF_PERSONA_REDIRECT_URL and pass them in staff.Settings.Persona",
			},
			// No secret, no organization slot to validate in the harness, no directory shape.
			wantNotSkipped: []string{"CLIENT_SECRET", "harness_test.go", "GroupPrefix", "ADMINISTERED"},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				file := read(t, a, "pkg/auth/staff/persona.go")
				for _, want := range []string{"package staff", `const PersonaRegistration = "persona"`, "type PersonaSettings struct", "func (s *Settings) RegisterPersona(authSession *Session, accessClient *access.Client) {\n", "\toidc.SignIn(authSession, PersonaRegistration", "signin.DisableRoleSync()", "The method is left invite only", "LoginURL:    s.LoginURL"} {
					if !strings.Contains(file, want) {
						t.Errorf("persona.go lacks %q:\n%s", want, file)
					}
				}
				if strings.Contains(file, "Issuer == \"\"") {
					t.Errorf("persona.go checks its own issuer, where the rule is the session library's:\n%s", file)
				}
				cast := read(t, a, "pkg/auth/staff/cast.go")
				for _, want := range []string{"//go:embed cast.json", "func Cast() (*cast.Cast, error)", "func (a *Auth) SeedCast(ctx context.Context, out io.Writer) (int, error)", "identity.CastSeed{Auth: Name, Roles: Roles(), Accounts: a.handlers.API(), Users: a.access.UserManager(), Tenants: a.handlers.API().TenantNames()}"} {
					if !strings.Contains(cast, want) {
						t.Errorf("cast.go lacks %q:\n%s", want, cast)
					}
				}
				env := read(t, a, ".envrc.template")
				if !strings.Contains(env, personaEnvHeader) || strings.Contains(env, "The client ID set below is a placeholder") {
					t.Errorf(".envrc.template's persona block does not keep its header:\n%s", env)
				}
				namesNoPerson(t, env)
				if got := read(t, a, "pkg/auth/staff/cast.json"); got != "{\n  \"personas\": []\n}\n" {
					t.Errorf("cast.json = %q", got)
				}
				main := read(t, a, "pkg/auth/staff/staff.go")
				leavesNew(t, main)
				for _, want := range []string{"type Handlers = staffidentity.Handlers\n", "\tPersona PersonaSettings\n", "\tLoginURL string\n"} {
					if !strings.Contains(main, want) {
						t.Errorf("staff.go lacks %q:\n%s", want, main)
					}
				}
				if program := read(t, a, "cmd/generate/resourcegenerator/main.go"); !strings.Contains(program, `generation.Auth("example.com/acme/beacon/pkg/auth/staff", generation.PasswordMethod(), generation.PersonaMethod("persona"))`) {
					t.Errorf("program = %s", program)
				}
			},
		},
		{
			// The line on the migrate command's test is for a test the application has.
			name:           "a persona method on an application with no migrate command's test names none",
			method:         Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodPersona, Name: "persona"}},
			extra:          map[string]string{".envrc.template": "export PORT=8090\n"},
			wantNotSkipped: []string{migrateTest},
		},
		{
			// A role is held by the id of the account, so a rename moves nothing: the
			// registration sets no hook for a verified change of address.
			name:    "a password method whose sign-in name is the address sets no rename hook",
			method:  Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodPassword, UsernameIsEmail: true}},
			without: []string{"pkg/auth/staff/password.go"},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				main := read(t, a, "pkg/auth/staff/staff.go")
				leavesNew(t, main)
				for _, gone := range []string{"SetUserRenamed", "RolesFollowRename"} {
					if strings.Contains(main, gone) {
						t.Errorf("staff.go carries %q, which the identity package no longer has a use for:\n%s", gone, main)
					}
				}
				if file := read(t, a, "pkg/auth/staff/password.go"); !strings.Contains(file, "func (*Settings) RegisterPassword(authSession *Session, _ *access.Client) {\n") || !strings.Contains(file, "session.UsernameIsEmail()") {
					t.Errorf("password.go does not register the method with the address as the sign-in name:\n%s", file)
				}
			},
		},
		{
			name:   "a second registration joins the function under the first",
			method: Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodGoogle, Name: "workspace", Authority: AuthorityApplication}},
			extra: map[string]string{"pkg/config/data.go": strings.Replace(authConfigSettings,
				"\treturn &staff.Settings{CookieKey: cookieKey, SessionTimeout: env.SessionTimeout}\n",
				"\treturn &staff.Settings{\n\t\tCookieKey:      cookieKey,\n\t\tSessionTimeout: env.SessionTimeout,\n\t\tLoginURL:       \"/console/login\",\n\t\tDirectory: staff.DirectorySettings{\n\t\t\tTenantID: env.StaffDirectoryTenantID,\n\t\t},\n\t}\n", 1)},
			wantDid: []string{
				"pkg/config/data.go: dataConfig reads the staff auth's workspace registration from APP_STAFF_WORKSPACE_HOSTED_DOMAIN, APP_STAFF_WORKSPACE_ADMINISTERED_WORKSPACES, APP_STAFF_WORKSPACE_CLIENT_ID, APP_STAFF_WORKSPACE_CLIENT_SECRET, APP_STAFF_WORKSPACE_REDIRECT_URL, and dataConfig.staffSettings passes them",
			},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				data := read(t, a, "pkg/config/data.go")
				// The login page the literal had is kept, and the new registration follows the first.
				if want := "\t\tLoginURL:       \"/console/login\",\n\t\tDirectory: staff.DirectorySettings{\n\t\t\tTenantID: env.StaffDirectoryTenantID,\n\t\t},\n\t\tWorkspace: staff.WorkspaceSettings{\n\t\t\tHostedDomain:           env.StaffWorkspaceHostedDomain,\n\t\t\tAdministeredWorkspaces: env.StaffWorkspaceAdministeredWorkspaces,\n\t\t\tClientID:               env.StaffWorkspaceClientID,\n\t\t\tClientSecret:           env.StaffWorkspaceClientSecret,\n\t\t\tRedirectURL:            env.StaffWorkspaceRedirectURL,\n\t\t},\n\t}\n}\n"; !strings.Contains(data, want) {
					t.Errorf("data.go lacks %q:\n%s", want, data)
				}
			},
		},
		{
			name:   "a level with neither the function nor the literal reads the variables and says what to pass",
			method: Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodAzure, Name: "directory", Authority: AuthorityApplication}},
			extra:  map[string]string{"pkg/config/data.go": strings.Replace(authConfigEnv, "&staff.Settings{CookieKey: cookieKey, SessionTimeout: env.SessionTimeout}", "settings(env, cookieKey)", 1)},
			wantDid: []string{
				"pkg/config/data.go: dataConfig reads the staff auth's directory registration from APP_STAFF_DIRECTORY_TENANT_ID, APP_STAFF_DIRECTORY_ADMINISTERED_TENANTS, APP_STAFF_DIRECTORY_CLIENT_ID, APP_STAFF_DIRECTORY_CLIENT_SECRET, APP_STAFF_DIRECTORY_REDIRECT_URL",
			},
			wantSkipped: []string{
				"pkg/config/data.go: dataConfig has no staffSettings method and NewDataConfiguration builds no staff.Settings{...} literal, so the directory method's settings are read into dataConfig but not passed; set staff.Settings.Directory from them",
			},
			wantNotSkipped: []string{"LoginURL is set to /login"},
		},
		{
			name:        "a directory method on a module that never required the OIDC library",
			method:      Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodGoogle, Name: "workspace", Authority: AuthorityApplication}},
			tidiedGoMod: beaconGoMod + "\nrequire github.com/coreos/go-oidc/v3 v3.21.0 // indirect\n",
			wantDid: []string{
				"go.mod: requires github.com/coreos/go-oidc/v3 v3.21.0, the OIDC library the session library's directory methods sign in through (go mod tidy)",
				"ran go generate ./..., so the router mounts the method's routes and the login page offers it",
			},
		},
		{
			name:   "a directory method's callback is the bound console's development address",
			method: Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodGoogle, Name: "google", Authority: AuthorityApplication, Slot: authpkg.SlotAny}},
			extra:  map[string]string{".envrc.template": "export PORT=8090\n"},
			wantDid: []string{
				".envrc.template: the google method's variables (APP_STAFF_GOOGLE_ADMINISTERED_WORKSPACES, APP_STAFF_GOOGLE_CLIENT_ID, APP_STAFF_GOOGLE_CLIENT_SECRET, APP_STAFF_GOOGLE_REDIRECT_URL), to fill in; APP_STAFF_GOOGLE_REDIRECT_URL is set to the console project's development callback, http://127.0.0.1:4300/api/user/google/callback",
			},
			wantSkipped: []string{googleAnyHandoff},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				env := read(t, a, ".envrc.template")
				for _, want := range []string{
					"# The Procfile builds with the session library's skipAuth tag, which simulates Google:\n# this registration's button opens the development sign-in page, where you pick a person\n# or type a name (a script or a test names the person in the address), and only\n",
					"# development the console project's dev server (its development port in angular.json), which\n",
					"export APP_STAFF_GOOGLE_REDIRECT_URL=http://127.0.0.1:4300/api/user/google/callback\n",
				} {
					if !strings.Contains(env, want) {
						t.Errorf(".envrc.template lacks %q:\n%s", want, env)
					}
				}
				googleClientIDSet(t, env)
				namesNoPerson(t, env)
			},
		},
		{
			name:   "a directory method's callback is left to fill in where the console has no development port",
			method: Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodGoogle, Name: "google", Authority: AuthorityApplication, Slot: authpkg.SlotAny}},
			extra:  map[string]string{".envrc.template": "export PORT=8090\n", "web/angular.json": strings.Replace(beaconAngular, "              \"port\": 4300,\n", "", 1)},
			wantDid: []string{
				".envrc.template: the google method's variables (APP_STAFF_GOOGLE_ADMINISTERED_WORKSPACES, APP_STAFF_GOOGLE_CLIENT_ID, APP_STAFF_GOOGLE_CLIENT_SECRET, APP_STAFF_GOOGLE_REDIRECT_URL), to fill in",
			},
			wantSkipped: []string{googleAnyHandoff},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				env := read(t, a, ".envrc.template")
				if !strings.Contains(env, "such as\n# http://127.0.0.1:4300/api/user/google/callback through the dev proxy; read under the\n# simulated directory too, since it is where the simulated sign-in returns.\nexport APP_STAFF_GOOGLE_REDIRECT_URL=\n") {
					t.Errorf(".envrc.template does not leave the callback to fill in:\n%s", env)
				}
				googleClientIDSet(t, env)
				namesNoPerson(t, env)
			},
		},
		{
			name:   "a directory method names the login page of the console the auth is served on, under its own path",
			method: Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodAzure, Name: "directory", Authority: AuthorityApplication}},
			extra: map[string]string{
				"pkg/config/data.go":                     authConfigSettings,
				"cmd/generate/resourcegenerator/main.go": consoleUnderPathProgram,
			},
			wantDid: []string{
				"pkg/config/data.go: LoginURL is /console/login, the login page of the browser application the staff auth is served on",
			},
			wantNotSkipped: []string{"LoginURL is set to /login"},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				if data := read(t, a, "pkg/config/data.go"); !strings.Contains(data, "\t\tLoginURL:       \"/console/login\",\n") {
					t.Errorf("data.go does not name the console's login page:\n%s", data)
				}
				if r := loginPagesOf(t, mustDiscover(t, a.Root)); r.Status != check.Pass {
					t.Errorf("login-pages = %v (%s), want a pass:\n%s", r.Status, r.Summary, strings.Join(r.Details, "\n"))
				}
			},
		},
		{
			name:   "a directory method on an auth served on no browser application sets /login and says to change it",
			method: Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodAzure, Name: "directory", Authority: AuthorityApplication}},
			extra: map[string]string{
				"pkg/config/data.go":                     authConfigSettings,
				"cmd/generate/resourcegenerator/main.go": consoleWithoutWebProgram,
			},
			wantSkipped: []string{
				"pkg/config/data.go: LoginURL is set to /login when the construction had none; make it the login page of the surface bound to the staff auth",
			},
			check: func(t *testing.T, a *app.App) {
				t.Helper()
				if data := read(t, a, "pkg/config/data.go"); !strings.Contains(data, "\t\tLoginURL:       \"/login\",\n") {
					t.Errorf("data.go does not hold the /login it was given:\n%s", data)
				}
			},
		},
		{
			name:    "tidy fails",
			method:  Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodGoogle, Name: "workspace", Authority: AuthorityApplication}},
			tidyErr: errors.New("exit status 1"),
			wantErr: "go mod tidy failed, so go.mod does not require what the change imports; fix the cause and run it, then go generate ./...:\ngo: tidy: boom",
		},
		{
			name:        "generation fails",
			method:      Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodGoogle, Name: "workspace", Authority: AuthorityApplication}},
			generateErr: errors.New("exit status 1"),
			wantErr:     "go generate ./... failed; fix the cause and run it:\ngeneration: boom",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			files := authFiles(t)
			files["cmd/generate/resourcegenerator/main.go"] = beaconRouterProgram
			for rel, content := range tt.extra {
				files[rel] = content
			}
			for _, rel := range tt.without {
				delete(files, rel)
			}
			a := beacon(t, files)
			exec := &fakeExec{err: tt.generateErr}
			switch {
			case tt.tidyErr != nil:
				exec.tidy = func() error {
					return tt.tidyErr
				}
			case tt.tidiedGoMod != "":
				exec.tidy = tidied(a, tt.tidiedGoMod)
			}
			ch, err := tt.method.Apply(t.Context(), a, exec)
			wantCalls := regenerated
			if tt.tidyErr != nil {
				// A failed tidy refuses before the regeneration.
				wantCalls = regenerated[:1]
			}
			if diff := cmp.Diff(wantCalls, exec.calls); diff != "" {
				t.Errorf("exec calls mismatch (-want +got):\n%s", diff)
			}
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Apply() error = %v, want %q", err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("Apply() error = %v", err)
			}
			for _, want := range tt.wantDid {
				if !containsLine(ch.Did, want) {
					t.Errorf("Did lacks %q; got:\n%s", want, strings.Join(ch.Did, "\n"))
				}
			}
			for _, want := range tt.wantSkipped {
				if !containsLine(ch.Skipped, want) {
					t.Errorf("Skipped lacks %q; got:\n%s", want, strings.Join(ch.Skipped, "\n"))
				}
			}
			for _, unwanted := range tt.wantNotSkipped {
				if skipped := strings.Join(ch.Skipped, "\n"); strings.Contains(skipped, unwanted) {
					t.Errorf("Skipped carries %q; got:\n%s", unwanted, skipped)
				}
			}
			if tt.tidiedGoMod == "" {
				noGoModLine(t, ch.Did)
			}
			if tt.check != nil {
				tt.check(t, a)
			}
		})
	}
}

// TestMethodApply_leavesThePackageComment holds impulse add method to leaving the auth
// file's package comment as it is, byte for byte, for a password method and for a
// directory method: the comment says who the auth's people are, and that each method is
// its own file, which holds whatever methods the auth has.
func TestMethodApply_leavesThePackageComment(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		method  Method
		without []string
	}{
		{name: "a password method", method: Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodPassword}}, without: []string{"pkg/auth/staff/password.go"}},
		{name: "a directory method", method: Method{Auth: "staff", Spec: authpkg.Method{Kind: app.MethodGoogle, Name: "workspace", Authority: AuthorityApplication}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			files := authFiles(t)
			files["cmd/generate/resourcegenerator/main.go"] = beaconRouterProgram
			for _, rel := range tt.without {
				delete(files, rel)
			}
			comment, _, ok := strings.Cut(files["pkg/auth/staff/staff.go"], "\npackage staff\n")
			if !ok || !strings.HasPrefix(comment, "// Package staff ") {
				t.Fatalf("the fixture's auth file does not open with its package comment:\n%s", comment)
			}
			a := beacon(t, files)
			if _, err := tt.method.Apply(t.Context(), a, &fakeExec{}); err != nil {
				t.Fatalf("Apply() error = %v", err)
			}
			got, _, _ := strings.Cut(read(t, a, "pkg/auth/staff/staff.go"), "\npackage staff\n")
			if diff := cmp.Diff(comment, got); diff != "" {
				t.Errorf("the package comment changed (-before +after):\n%s", diff)
			}
		})
	}
}

// googleAnyHandoff is the test wiring a Google method of any Google account needs: no
// setting it validates, and a client ID, since a registration with none is not made.
const googleAnyHandoff = `test/integration/harness_test.go and cmd/deployment/migrate/main_test.go: the google registration is made only where its client ID is set, so give the staff auth's construction in the harness Google: staff.GoogleSettings{ClientID: "staff-dev", RedirectURL: <the URL of the harness's test server> + "/api/user/google/callback"} and set APP_STAFF_GOOGLE_CLIENT_ID=staff-dev where the migrate run's environment is`

// personaEnvHeader is the persona method's block header in the development template, which
// says what the method's button does in a development build and which the client ID's
// placeholder does not change: the persona method is registered where its issuer is set.
const personaEnvHeader = "# The Procfile builds with the session library's skipAuth tag, which simulates the persona provider:\n# this registration's button opens the development sign-in page, where you pick a person\n# or type a name (a script or a test names the person in the address), and only\n# the settings marked below are read. Register the application with the persona provider, fill the rest\n# in, and drop the tag to use it.\n"

// googleClientIDSet holds a Google method's block in the development template to its
// client ID set to the placeholder, under the comment line a set field takes, and to the
// header that says why.
func googleClientIDSet(t *testing.T, env string) {
	t.Helper()
	for _, want := range []string{
		"# APP_STAFF_GOOGLE_CLIENT_ID: the OAuth client's id; an empty one leaves the method unregistered, so the simulated directory needs a placeholder. Read under the simulated directory too.\nexport APP_STAFF_GOOGLE_CLIENT_ID=staff-dev\n",
		"# the settings marked below are read. The client ID set below is a placeholder: with none,\n# the method is not registered and the login page has no button for it. Register the\n# application with Google, put its client ID and the rest in, and drop the tag to use it.\n",
	} {
		if !strings.Contains(env, want) {
			t.Errorf(".envrc.template lacks %q:\n%s", want, env)
		}
	}
	if strings.Contains(env, "# export APP_STAFF_GOOGLE_CLIENT_ID=") {
		t.Errorf(".envrc.template leaves the client ID a commented placeholder:\n%s", env)
	}
}

func containsLine(lines []string, want string) bool {
	for _, l := range lines {
		if l == want {
			return true
		}
	}

	return false
}

// Test_configuredNote holds the ending of the line that says where the generated router
// offers a method: the persona method where its provider is configured, a Google,
// Microsoft or identity-provider method where the registration has a client ID, and the
// password method everywhere, with no ending.
func Test_configuredNote(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		kind string
		want string
	}{
		{kind: app.MethodPassword},
		{kind: app.MethodPersona, want: ", where the provider is configured"},
		{kind: app.MethodGoogle, want: ", where the registration has a client ID"},
		{kind: app.MethodAzure, want: ", where the registration has a client ID"},
		{kind: app.MethodOIDC, want: ", where the registration has a client ID"},
	} {
		if got := configuredNote(&authpkg.Method{Kind: tt.kind}); got != tt.want {
			t.Errorf("configuredNote(%s) = %q, want %q", tt.kind, got, tt.want)
		}
	}
}

// TestMethodMeaningIdentityProvider holds the brief of an organization's identity provider
// to what the method is: one provider named in the registration's settings, registered
// where its client ID is set, and, where its token names the roles, the claim the provider
// has to send.
func TestMethodMeaningIdentityProvider(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		spec     authpkg.Method
		want     []string
		unwanted []string
	}{
		{
			name: "the application gives the roles",
			spec: authpkg.Method{Kind: app.MethodOIDC, Name: "okta", Authority: AuthorityApplication},
			want: []string{
				"the staff auth now offers `okta`, an organization's identity provider over OpenID Connect (`oidc.SignIn`",
				"It signs in through one organization's identity provider, a provider known by its issuer alone, such as Okta or Keycloak",
				"Role membership stays the application's",
				"APP_STAFF_OKTA_ISSUER, APP_STAFF_OKTA_CLIENT_ID, APP_STAFF_OKTA_CLIENT_SECRET, APP_STAFF_OKTA_REDIRECT_URL",
				"Register it with the identity provider",
				"Role membership stays the application's: the directory proves who someone is and the application decides what they may do. The method is registered only where its client ID is set (the session library registers nothing for an empty client ID, whatever the registration's other settings hold, and the method file holds no check of its own), so an environment whose deployment gives the registration no client has no button for it on the login page and no route, and nothing in the build differs between environments. The data level reads its settings",
				"which simulates the directory in development: the method's button opens the development sign-in page, where a developer picks a person or types a name, and a script or a test names the person in the address (`<prefix>/user/okta/login?as=<person>`). The environment template sets a placeholder client ID, since the rule holds under the tag too. Every outlet bound to the auth",
				"1. Look at the login page.",
				"2. Register it with the identity provider and fill in APP_STAFF_OKTA_ISSUER, APP_STAFF_OKTA_CLIENT_ID, APP_STAFF_OKTA_CLIENT_SECRET, APP_STAFF_OKTA_REDIRECT_URL in the environment template, with the client ID in the placeholder's place and the redirect URL the browser-facing callback under the prefix of the outlet bound to the auth (`<base>/<the outlet's prefix>/user/okta/callback`); drop the `skipAuth` tag to sign in through the directory for real. An environment with no client ID for the registration has no button for the method.\n",
				"Decide who may open a sign-in method to sign-up. Every method of the staff auth starts invite only",
				"A newcomer needs an invitation until an administrator opens the method to sign-up",
				// No words were given, so the brief says what people read and where the
				// provider's own name goes.
				"Give the method the name its people know. Nothing said what to call the provider, so the login page's button says \"Sign in with Okta\", words made from the registration name",
				"Chain `.Labeled(\"<words>\")` on the method's declaration in the generator program (`generation.OIDCMethod(\"okta\").Labeled(\"Lakeside ID\")`; the change's lines above name the file, where an outlet declares the auth) and run `go generate ./...`",
			},
			unwanted: []string{"organization slot", "cast", "placement.json", "Have the provider send the roles", "Read the method's name where people do"},
		},
		{
			name: "the provider was added with the words its people read",
			spec: authpkg.Method{Kind: app.MethodOIDC, Name: "company-sso", Authority: AuthorityApplication, Label: "Lakeside ID"},
			want: []string{
				"Read the method's name where people do. The login page's button says \"Sign in with Lakeside ID\"",
				"The words are the declaration's `.Labeled(\"Lakeside ID\")` in the generator program (the change's lines above name the file, where an outlet declares the auth): change them there and run `go generate ./...`",
				"The registration name (`company-sso`) stays the key in the routes, the variables and the stored links",
			},
			unwanted: []string{"Give the method the name its people know", "Company Sso"},
		},
		{
			name: "a persona method",
			spec: authpkg.Method{Kind: app.MethodPersona, Name: "persona"},
			want: []string{
				"3. Seed the cast in `pkg/deploy/deploy.go`",
				"which simulates the provider in development: the method's button opens the development sign-in page, where a developer picks a person or types a name, and a script or a test names the person in the address (`<prefix>/user/persona/login?as=<person>`). ",
				"a role that left the cast stays on the account. Seed it in development too: set `AfterLogins` on the bootstrap in `cmd/bootstrap/main.go` to a function that calls `data.Staff().SeedCast(ctx, out)`, so a development run holds the cast's accounts and the Persona button's page lists them.\n4. Bring the migrate command's test (`cmd/deployment/migrate/main_test.go`, where the application has one) up to the seed: once `Seeded` seeds the cast, the `-seed` case expects what the run then does. Where the cast gives a persona the Super Administrator role, the staff auth invites nobody, so the run ends 0 (unless another auth still invites its first administrator) and prints the seed's lines, one for each role given, then the line its case for a database where somebody already holds the role expects: the case expects that output in place of the refusal for want of a mailbox. Where the cast gives the role to nobody, the case stands.",
				"5. Name the provider in `placement.json`",
			},
		},
		{
			name: "the provider's token names the roles",
			spec: authpkg.Method{Kind: app.MethodOIDC, Name: "company-sso", Authority: AuthorityDirectory},
			want: []string{
				"Role membership is the directory's",
				"which simulates the directory in development: the method's button opens the development sign-in page, where a developer picks a person or types a name and ticks the roles the person holds, and a script or a test names both in the address (`<prefix>/user/company-sso/login?as=<person>&roles=<role>,<role>`). ",
				"Have the provider send the roles. The method reads a person's roles from the ID token's `roles` claim",
			},
			// The provider decides who its people are: nobody opens the method.
			unwanted: []string{"organization slot", "Decide who may open a sign-in method to sign-up"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			meaning := (&Method{Auth: "staff", Spec: tt.spec}).Meaning()
			for _, want := range tt.want {
				if !strings.Contains(meaning, want) {
					t.Errorf("Meaning() lacks %q:\n%s", want, meaning)
				}
			}
			for _, unwanted := range tt.unwanted {
				if strings.Contains(meaning, unwanted) {
					t.Errorf("Meaning() carries %q:\n%s", unwanted, meaning)
				}
			}
		})
	}
}

// TestTagProcfile pins how a directory sign-in builds the development processes with the
// skipAuth tag, as the Procfile's processes read: a Procfile with no Go run hands the tag
// to the agent; one whose every Go run is tagged is left and said so; one with no -tags
// anywhere takes the tag on every go run, a comment that names the tag beside untagged
// processes changing nothing of that; and one where a Go run carries a -tags without the
// tag is left, and the processes that run Go without it are handed, since a second -tags
// would leave the go command with only the last.
func TestTagProcfile(t *testing.T) {
	t.Parallel()

	const (
		untagged = "spanner: podman run --rm gcr.io/cloud-spanner-emulator/emulator\nserver: bash -c 'go run ./cmd/bootstrap && go run .'\n"
		tagged   = "spanner: podman run --rm gcr.io/cloud-spanner-emulator/emulator\nserver: bash -c 'go run -tags skipAuth ./cmd/bootstrap && go run -tags skipAuth .'\n"
		mixed    = "server: go run -tags skipAuth .\nworker: go run -tags dev ./cmd/worker\n"
		devOnly  = "server: go run -tags dev .\n"
		comment  = "# skipAuth simulates the directory in development.\nserver: bash -c 'go run .'\n"
	)
	tests := []struct {
		name, procfile, want string
		wantDid              []string
		wantHanded           []Handed
	}{
		{
			name: "no process runs Go", procfile: "spanner: podman run --rm gcr.io/cloud-spanner-emulator/emulator\n", want: "spanner: podman run --rm gcr.io/cloud-spanner-emulator/emulator\n",
			wantHanded: []Handed{{File: "Procfile", What: "no `go run` to tag; build the development server with -tags skipAuth so the staff auth's directory is simulated"}},
		},
		{
			name: "every Go run is tagged", procfile: "server: go run -tags skipAuth .\nworker: go run -tags=dev,skipAuth ./cmd/worker\n", want: "server: go run -tags skipAuth .\nworker: go run -tags=dev,skipAuth ./cmd/worker\n",
			wantDid: []string{"Procfile: already builds with -tags skipAuth, so the staff auth's directory is simulated in development"},
		},
		{
			name: "no Go run has tags", procfile: untagged, want: tagged,
			wantDid: []string{"Procfile: 2 go run command(s) build with -tags skipAuth, so the staff auth's directory is simulated in development"},
		},
		{
			name: "a comment names the tag beside untagged processes", procfile: comment, want: "# skipAuth simulates the directory in development.\nserver: bash -c 'go run -tags skipAuth .'\n",
			wantDid: []string{"Procfile: 1 go run command(s) build with -tags skipAuth, so the staff auth's directory is simulated in development"},
		},
		{
			name: "one of two tagged, the other carrying -tags dev", procfile: mixed, want: mixed,
			wantHanded: []Handed{{File: "Procfile", What: "the staff auth's directory is simulated in development by the session library's `skipAuth` build tag, and 1 process(es) run Go without it (worker): give each of their `go run` commands `-tags skipAuth`, or add `skipAuth` to the `-tags` it already has (`-tags dev,skipAuth`)."}},
		},
		{
			name: "a go run the pattern does not find, two blanks apart", procfile: "server: bash -c 'go  run .'\n", want: "server: bash -c 'go  run .'\n",
			wantHanded: []Handed{{File: "Procfile", What: "the staff auth's directory is simulated in development by the session library's `skipAuth` build tag, and 1 process(es) run Go without it (server): give each of their `go run` commands `-tags skipAuth`, or add `skipAuth` to the `-tags` it already has (`-tags dev,skipAuth`)."}},
		},
		{
			name: "a go run with -tags dev alone", procfile: devOnly, want: devOnly,
			wantHanded: []Handed{{File: "Procfile", What: "the staff auth's directory is simulated in development by the session library's `skipAuth` build tag, and 1 process(es) run Go without it (server): give each of their `go run` commands `-tags skipAuth`, or add `skipAuth` to the `-tags` it already has (`-tags dev,skipAuth`)."}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := beacon(t, map[string]string{"Procfile": tt.procfile})
			ch := &Change{}
			if err := tagProcfile(a, "staff", ch); err != nil {
				t.Fatalf("tagProcfile() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, read(t, a, "Procfile")); diff != "" {
				t.Errorf("Procfile mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantDid, ch.Did); diff != "" {
				t.Errorf("Did mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantHanded, ch.Handed); diff != "" {
				t.Errorf("Handed mismatch (-want +got):\n%s", diff)
			}
			if len(ch.Skipped) != 0 {
				t.Errorf("Skipped = %q, want none", ch.Skipped)
			}
		})
	}
}
