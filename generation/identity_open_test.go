package generation

import (
	"go/format"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"
)

// openingShape is what the opening of one auth is written from: the auth's sign-in
// methods, whether a directory writes its roles, the application's tenant record and
// whether its tenants take directories, whether the auth's outlets serve the record (its
// people create a tenant of their own, and staff invite one), and the machine outlets
// whose tokens it issues.
type openingShape struct {
	signIns      []identitySignIn
	password     bool
	rolesSynced  bool
	tenant       bool
	directories  bool
	creates      bool
	invites      bool
	tokenOutlets []string
}

// openingData is the template data of the staff auth's opening in a shape.
func openingData(shape openingShape) *identitySourceData {
	inst := &identityInstance{
		importPath: "example.com/beacon/pkg/auth/staff", auth: "Staff", password: shape.password, rolesSynced: shape.rolesSynced,
		signIns: shape.signIns, machineOutlets: shape.tokenOutlets, handlerPackage: "app", createsTenant: shape.creates,
		tables: map[identityTable]bool{identityUsers: true, identitySessions: true, identityMailLinks: true, identityMemberships: true},
	}
	if shape.tenant {
		inst.tenant = &identityTenant{name: "Tenant", table: "Tenants", key: "Id", word: "tenant"}
		if shape.directories {
			inst.tenant.directoryOutlets = []string{defaultOutletName}
		}
		if shape.invites {
			inst.tenant.invitation = &identityTenantInvitation{}
		}
	}

	return &identitySourceData{identityInstance: inst, Source: `Auth("example.com/beacon/pkg/auth/staff")`, Package: "staffidentity", MethodsPackage: "staffidentity"}
}

// renderOpening renders the opening of the shape, held to gofmt.
func renderOpening(t *testing.T, shape openingShape) string {
	t.Helper()

	c := &client{}
	out, err := c.generateTemplateOutput("identityOpenTemplate", identityOpenTemplate, openingData(shape))
	if err != nil {
		t.Fatalf("generateTemplateOutput() error = %v", err)
	}
	formatted, err := format.Source(out)
	if err != nil {
		t.Fatalf("the rendered opening is not Go: %v\n%s", err, out)
	}

	return string(formatted)
}

// TestIdentityOpen holds the generated opening to what the auth package's New held before
// it, statement for statement, in each shape the auth template rendered: the refusals,
// each naming the Opening's field; the Auth built told who its super administrators are,
// over the table prefix and the cookie written out, and the opening's own options before
// the application's; the methods registered through the application's registrations, in
// the order declared, and each machine outlet; the tenant rule and the check beside it
// where the application has a tenant record, admitting a person who holds no tenant for
// the auth whose outlets serve the record; the directory admission where the tenants take
// directories and the application gives the roles; the maker where staff invite a tenant;
// and the hooks an auth whose directory writes the roles leaves out.
func TestIdentityOpen(t *testing.T) {
	t.Parallel()

	const (
		password = "password"
		told     = "authSession, err := session.NewAuth[session.NoCustomData, session.NoCustomData](\n\t\tsessionstorage.NewSpannerAuth(db, append([]sessionstorage.SpannerOption{sessionstorage.WithAuthEvents(events)}, opening.Storage...)...),\n\t\topening.CookieKey,\n\t\tsession.SuperAdministratorsBy(signin.SuperAdministrators(resource.SignInRoles(accessClient.UserManager()))),\n\t\topening.Mail,\n"
		engine   = "accessClient, err := access.New(store, opening.Collection, append([]access.Option{\n\t\taccess.WithDefaultRoles(opening.Roles, AuthName),\n\t\taccess.WithChangeSignal(identity.PolicySignal(opening.Signals)),\n"
		methods  = "\t\taccess.WithSuperAdministratorMethods(SuperAdministratorMethods()...),\n\t}, opening.Engine...)...)\n"
		options  = "\t\tappend([]session.AuthOption{\n\t\t\tsession.WithTablePrefix(\"Staff\"),\n\t\t\tsession.WithCookieName(\"staff\"),\n\t\t\tsession.WithXSRFCookieName(opening.XSRFCookie),\n\t\t\tsession.WithSessionTimeout(opening.SessionTimeout),\n"
		factor   = "signs in with a second factor whatever"
		decides  = "the directory decides who is a super administrator"
		signedIn = "\tauthSession.SetSignedInHook(identityClient.SignedIn(resource.NewSpannerClient(db)))\n"
		own      = "\tauthSession.SetOwnTenants(identityClient.OwnTenants(resource.NewSpannerClient(db)))\n"
		accepted = "\tauthSession.SetInvitationAccepted(identityClient.InvitationAccepted())\n"
		signedUp = "\tauthSession.SetSignUpSeated(identityClient.SignedUp())\n"
		noRule   = "\t// The application has no tenants, so the opening has no sign-in rule of its own to set.\n\t// A rule of the application's own (Opening.SignInRule) is the Auth's rule where one is\n\t// handed in; without one the session library's checks decide. Whether a sign-in that\n\t// is admitted is then asked for a second factor is the auth's sign-in setting (the\n\t// Sign-in page changes it), which the session library reads at every sign-in.\n\tif opening.SignInRule != nil {\n\t\tauthSession.SetSignInPolicy(opening.SignInRule)\n\t}\n"
		check    = "\tauthSession.SetPasswordDisabledCheck(signin.PasswordsDisabledByTenants(accessClient.UserManager(), resource.OutsideSignIn(db, opening.TenantDeclarations)))\n"
		admitted = "\tsignInRule := signin.TenantPolicy(resource.SignInRoles(accessClient.UserManager()), opening.TenantDeclarations, signin.AdmitWithoutTenant())\n"
		rule     = "\tsignInRule := signin.TenantPolicy(resource.SignInRoles(accessClient.UserManager()), opening.TenantDeclarations)\n"
		// The application's own rule: the Opening's field, in every opening; where the opening
		// sets the tenant rule, the application's asked after it and the one rule set.
		ownRule  = "\tSignInRule signin.Policy[*spanner.ReadWriteTransaction]\n"
		then     = "\tif opening.SignInRule != nil {\n\t\t// A rule of the application's own (Opening.SignInRule) is asked after the tenant\n\t\t// rule: a person the tenant rule refuses is refused without it, and a person it\n\t\t// admits is admitted only where the application's rule admits them too.\n\t\tsignInRule = signInRule.Then(opening.SignInRule)\n\t}\n"
		setRule  = "\tauthSession.SetSignInPolicy(signInRule)\n"
		admits   = "\tauthSession.SetDirectoryAdmission(opening.TenantDirectories, identityClient.DirectorySeated())\n"
		declared = "\tif opening.TenantDeclarations == nil {\n\t\treturn nil, errors.New(\"staffidentity.Opening.TenantDeclarations is nil: the sign-in rule reads what each tenant declares about who may enter it through the generated reader (app.NewTenantDeclarationReader), which the data level hands in\")\n\t}\n"
		reads    = "\tif opening.TenantDirectories == nil {\n\t\treturn nil, errors.New(\"staffidentity.Opening.TenantDirectories is nil: the directory admission reads what the tenants declare about one directory, its default seat included, through the generated reader (app.NewTenantDirectoryReader), which the data level hands in\")\n\t}\n"
		makes    = "\tif opening.TenantMaker == nil {\n\t\treturn nil, errors.New(\"staffidentity.Opening.TenantMaker is nil: a tenant is made by an invitation's first sign-in, through the generated maker over the Tenant record (app.NewTenantMaker), which the data level hands in\")\n\t}\n"
		maker    = "\tidentityClient, err := NewClient(accessClient, authSession.API(), opening.TenantMaker, opening.Client...)\n"
		noMaker  = "\tidentityClient, err := NewClient(accessClient, authSession.API(), opening.Client...)\n"
		refused  = "// A person who holds no tenant is refused (no_tenant): nobody signs up to this auth"
		device   = "\t\t\tsession.WithDeviceVerificationURL(opening.DevicePage),\n"
		mailed   = "\tif opening.Mail.Sender == nil {\n\t\treturn nil, errors.New(\"staffidentity.Opening.Mail.Sender is nil: the auth mails its invitations and address verifications and its sign-up links through the application's sender (the Workspace relay deployed, the log in development), which the data level opens\")\n\t}\n"
		nilMeths = "\tif opening.Methods == nil {\n\t\treturn nil, errors.New(\"staffidentity.Opening.Methods is nil: the opening registers the sign-in methods the generate program declares through it; pass the auth's settings, which carry a Register method for each\")\n\t}\n"
		returned = "\treturn &Opened{Access: accessClient, Handlers: handlers, Identity: identityClient}, nil\n}\n"
		// handlersDoc is the comment of the generated Handlers: where the machine outlets
		// whose token checks it answers come from.
		handlersDoc = "// Handlers is the auth's session surface as the generated router asks for it: the\n// session manager, and the token check of each machine outlet whose tokens the auth\n// issues (<Pascal>Tokens): the machine outlets the generate program declares with Tokens\n// of the auth, and those of the application's other programs it names with\n// IssuesTokensFor.\ntype Handlers struct {\n"
	)
	passwordMethod := []identitySignIn{{Name: password}}
	tests := []struct {
		name            string
		shape           openingShape
		wantContains    []string
		wantNotContains []string
	}{
		{
			name:  "a password auth of an application without tenants",
			shape: openingShape{signIns: passwordMethod, password: true},
			wantContains: []string{
				mailed, nilMeths, "tables, err := session.TablesWithPrefix(\"Staff\")\n", "store, err := spannerstore.New(db, spannerstore.WithPrefix(\"Staff\"), spannerstore.WithAuditRecords(tables.AuditRecords))\n",
				engine, methods, told, options, factor, "\thandlers := &Handlers{Session: authSession}\n\topening.Methods.RegisterPassword(authSession, accessClient)\n",
				noRule, noMaker, signedIn, own, accepted, signedUp, returned,
				"type Methods interface {\n\tRegisterPassword(authSession *Session, engine *access.Client)\n}\n",
				"type Handlers struct {\n\t*Session\n}\n",
			},
			wantNotContains: []string{decides, "SetPasswordDisabledCheck(", "SetDirectoryAdmission(", "opening.TenantDeclarations == nil", "opening.TenantMaker == nil", device, "RegisterMachineOutlet", ".Then(", "signin.TenantPolicy("},
		},
		{
			name:  "the auth whose outlets serve the tenant record, the tenants taking directories",
			shape: openingShape{signIns: passwordMethod, password: true, tenant: true, directories: true, creates: true, invites: true},
			wantContains: []string{
				declared, reads, makes, admitted, setRule + "\n\t// The same rule, asked outside a sign-in, says whose password is disabled: a person\n", check, maker, signedIn, own, admits, accepted, signedUp,
				"// tenant alone: a tenant that is not directory only admits everyone it seats,\n",
				"// directory, makes that directory the tenant's own, all in the transaction that\n",
				"// tenant's directory are written with the invitation's consumption or not at all.\n",
				"// Here a person who signs up holds no role of the whole application: they create a\n\t// Tenant of their own, and an open method names no default role.\n",
			},
			wantNotContains: []string{noRule, refused, noMaker},
		},
		{
			name:  "another auth of an application whose tenants take no directory",
			shape: openingShape{signIns: passwordMethod, password: true, tenant: true},
			wantContains: []string{
				declared, rule, check, noMaker, signedIn, own, accepted, signedUp, refused,
				"// directories, so a tenant declares one thing, whether it is disabled, which the\n\t// generated reader reads: a tenant that is not disabled admits everyone it seats,\n",
				"// directory is a way for an invited person to sign in and nothing more.\n",
				"// No method of this auth is opened to sign-up here: nobody who signed up to it could\n",
			},
			wantNotContains: []string{noRule, reads, makes, admits, admitted, "AdmitWithoutTenant"},
		},
		{
			name:  "an auth whose directory writes the roles, of an application whose tenants take directories",
			shape: openingShape{signIns: []identitySignIn{{Name: "company-sso", syncsRoles: true}}, rolesSynced: true, tenant: true, directories: true},
			wantContains: []string{
				decides, told, methods, declared, rule, check, noMaker, signedIn,
				"\topening.Methods.RegisterCompanySso(authSession, accessClient)\n",
				"// directory writes this auth's roles, so none is given for a period and the hook\n",
				"\tif opening.Mail.Sender == nil {\n\t\treturn nil, errors.New(\"staffidentity.Opening.Mail.Sender is nil: the auth mails its address verifications through the application's sender",
			},
			wantNotContains: []string{factor, own, accepted, signedUp, admits, reads, "and its sign-up links", "mails its invitations"},
		},
		{
			name:            "an auth whose directory writes the roles and whose outlets serve the tenant record",
			shape:           openingShape{signIns: []identitySignIn{{Name: "company-sso", syncsRoles: true}}, rolesSynced: true, tenant: true, directories: true, creates: true},
			wantContains:    []string{declared, rule, check, refused, noMaker, signedIn},
			wantNotContains: []string{admitted, "AdmitWithoutTenant", admits, reads, own, accepted, signedUp},
		},
		{
			name:            "another auth of an application whose tenants take directories, the application giving its roles",
			shape:           openingShape{signIns: []identitySignIn{{Name: "azure"}}, tenant: true, directories: true},
			wantContains:    []string{declared, reads, rule, check, admits, refused, noMaker, signedIn, own, accepted, signedUp},
			wantNotContains: []string{noRule, admitted, "AdmitWithoutTenant", makes, maker},
		},
		{
			name:  "an auth whose tokens a machine outlet takes, with methods registered in the order declared",
			shape: openingShape{signIns: []identitySignIn{{Name: password}, {Name: "google-one"}, {Name: "sign-up"}}, password: true, tokenOutlets: []string{"devices"}},
			wantContains: []string{
				device,
				"type Handlers struct {\n\t*Session\n\tdevicesOutlet *session.MachineOutlet\n}\n",
				"func (h *Handlers) DevicesTokens() *session.MachineOutlet {\n\treturn h.devicesOutlet\n}\n",
				"\topening.Methods.RegisterPassword(authSession, accessClient)\n\topening.Methods.RegisterGoogleOne(authSession, accessClient)\n\topening.Methods.RegisterSignUp(authSession, accessClient)\n",
				"\thandlers.devicesOutlet = session.RegisterMachineOutlet(authSession, \"devices\")\n",
				"type Methods interface {\n\tRegisterPassword(authSession *Session, engine *access.Client)\n\tRegisterGoogleOne(authSession *Session, engine *access.Client)\n\tRegisterSignUp(authSession *Session, engine *access.Client)\n}\n",
			},
			wantNotContains: []string{".Then(", "signin.TenantPolicy("},
		},
		{
			// An outlet's name is Go's word for something (default, import): the field that
			// holds its token check is named for it with Outlet after it, so the opening is
			// Go whatever the outlets are called.
			name:  "an auth whose tokens outlets named as Go keywords take",
			shape: openingShape{signIns: passwordMethod, password: true, tokenOutlets: []string{"default", "import"}},
			wantContains: []string{
				"type Handlers struct {\n\t*Session\n\tdefaultOutlet *session.MachineOutlet\n\timportOutlet  *session.MachineOutlet\n}\n",
				"func (h *Handlers) DefaultTokens() *session.MachineOutlet {\n\treturn h.defaultOutlet\n}\n",
				"func (h *Handlers) ImportTokens() *session.MachineOutlet {\n\treturn h.importOutlet\n}\n",
				"\thandlers.defaultOutlet = session.RegisterMachineOutlet(authSession, \"default\")\n",
				"\thandlers.importOutlet = session.RegisterMachineOutlet(authSession, \"import\")\n",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			out := renderOpening(t, tt.shape)
			if !strings.Contains(out, handlersDoc) {
				t.Errorf("the opening lacks %q:\n%s", handlersDoc, out)
			}
			// Every opening takes the application's own rule in the one place and sets the
			// Auth's one rule in one call, since a second SetSignInPolicy panics when the auth
			// opens: with tenants the tenant rule, the application's asked after it; without
			// them the application's own alone, where it hands one in.
			wants := []string{ownRule, noRule}
			if tt.shape.tenant {
				wants = []string{ownRule, then, setRule}
			}
			for _, want := range wants {
				if !strings.Contains(out, want) {
					t.Errorf("the opening lacks %q:\n%s", want, out)
				}
			}
			if got := strings.Count(out, ".SetSignInPolicy("); got != 1 {
				t.Errorf("the opening calls SetSignInPolicy %d times, want once:\n%s", got, out)
			}
			for _, want := range tt.wantContains {
				if !strings.Contains(out, want) {
					t.Errorf("the opening lacks %q:\n%s", want, out)
				}
			}
			for _, unwanted := range tt.wantNotContains {
				if strings.Contains(out, unwanted) {
					t.Errorf("the opening holds %q:\n%s", unwanted, out)
				}
			}
		})
	}
}

// TestIdentityOpen_anUnregisteredMethodDoesNotCompile pins that a sign-in method the
// generate program declares and the auth's settings do not register is refused by the
// compiler: the opening asks for one Register method per declared method (Methods), and
// the settings the auth package hands it must answer them all. The fixture holds the
// Methods the opening declares for a password method and a Google registration, which
// the test holds to the template, beside settings that register the password method
// alone.
func TestIdentityOpen_anUnregisteredMethodDoesNotCompile(t *testing.T) {
	t.Parallel()

	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller() failed")
	}
	fixture := filepath.Join(filepath.Dir(thisFile), "testdata", "unregistered")
	src, err := os.ReadFile(filepath.Join(fixture, "opening.go"))
	if err != nil {
		t.Fatalf("os.ReadFile() error = %v", err)
	}
	opening := renderOpening(t, openingShape{signIns: []identitySignIn{{Name: "password"}, {Name: "google"}}, password: true})
	declaration := func(text string) string {
		start := strings.Index(text, "type Methods interface {")
		if start < 0 {
			return ""
		}
		end := strings.Index(text[start:], "\n}\n")

		return text[start : start+end+3]
	}
	if got, want := declaration(string(src)), declaration(opening); got == "" || got != want {
		t.Fatalf("the fixture's Methods = %q, want the template's %q", got, want)
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("os.Getwd() error = %v", err)
	}
	dir, err := filepath.Rel(cwd, fixture)
	if err != nil {
		t.Fatalf("filepath.Rel() error = %v", err)
	}
	pkgs, err := packages.Load(&packages.Config{Mode: packages.NeedName | packages.NeedTypes | packages.NeedSyntax | packages.NeedTypesInfo | packages.NeedImports | packages.NeedDeps}, "./"+dir)
	if err != nil {
		t.Fatalf("packages.Load() error = %v", err)
	}
	if len(pkgs) != 1 {
		t.Fatalf("packages.Load() loaded %d packages, want 1", len(pkgs))
	}
	var messages []string
	for _, e := range pkgs[0].Errors {
		messages = append(messages, e.Msg)
	}
	if len(messages) != 1 || !strings.Contains(messages[0], "missing method RegisterGoogle") {
		t.Fatalf("type errors = %q, want the settings refused for the Google registration they do not register", messages)
	}
}
