package transition

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/authpkg"
	"github.com/impulseframework/impulse/cmd/impulse/internal/check"
)

// partnersOutlet is the base with a second session outlet laid in for the staff auth and
// a partners auth added and bound to it: what "impulse add outlet partners --prefix
// partners/api --auth staff" and "impulse add auth partners --outlet partners" leave,
// without the regeneration.
func partnersOutlet(t *testing.T) (*app.App, *Change) {
	t.Helper()

	return partnersOutletOver(t, newBase(t, "staff"))
}

// partnersOutletOver gives an application whose first auth is staff the partners outlet
// and then the partners auth bound to it, without the regeneration.
func partnersOutletOver(t *testing.T, a *app.App) (*app.App, *Change) {
	t.Helper()

	if _, err := (Outlet{Name: "partners", Prefix: "partners/api", Sessions: true, Auth: "staff"}).Apply(t.Context(), a, &fakeExec{}); err != nil {
		t.Fatalf("Outlet.Apply() error = %v", err)
	}
	ch := added(t, mustDiscover(t, a.Root), &Auth{Name: "partners", Outlet: "partners"})

	return mustDiscover(t, a.Root), ch
}

// holds reports each fragment the text lacks.
func holds(t *testing.T, rel, text string, fragments ...string) {
	t.Helper()

	for _, fragment := range fragments {
		if !strings.Contains(text, fragment) {
			t.Errorf("%s lacks %q", rel, fragment)
		}
	}
}

// TestAuth_Apply_wiresTheApp holds impulse add auth to an application that builds: the
// regenerated router binds each outlet's requests to its auth itself, so the App answers
// a request from the engine of the auth it came through (resource.BoundAuth) and writes
// no BindAuth, and the generated contract asks the handlers for the added auth's
// identity client, so the command writes both, with what the App is built from and what
// every test configurer answers.
func TestAuth_Apply_wiresTheApp(t *testing.T) {
	t.Parallel()

	a, ch := partnersOutlet(t)

	holds(t, "app/app.go", read(t, a, "app/app.go"),
		"\tPartners() *partners.Auth\n",
		"\tPartnersIdentity() *partnersidentity.Client\n",
		"\tpartnersHandlers *partners.Handlers\n",
		"\tengines map[string]access.Controller\n",
		"map[string]access.Controller{},\n",
		"cfg.PartnersIdentity(),\n",
		"\tif partnersAuth := cfg.Partners(); partnersAuth != nil {\n\t\ta.partnersHandlers = partnersAuth.Handlers()\n\t\ta.engines[partners.Name] = partnersAuth.Access()\n\t}\n",
		"\tengine := a.engine(r.Context())\n\n\treturn resource.SessionPermissions(r.Context(), engine.ForUser, engine.ForRole, ",
		`"example.com/acme/depot/pkg/auth/partners"`,
		`"example.com/acme/depot/pkg/identity/partnersidentity"`,
	)
	wired := read(t, a, "app/partners_auth.go")
	holds(t, "app/partners_auth.go", wired,
		"// engine returns the permission engine of the auth the request came through, which\n// the generated router binds each outlet's requests to (resource.BoundAuth). A request\n// bound to no auth gets the default auth's engine.\n",
		"func (a *App) engine(ctx context.Context) access.Controller {\n\tif engine, ok := a.engines[resource.BoundAuth(ctx)]; ok {\n\t\treturn engine\n\t}\n\n\treturn a.access\n}\n",
		"func (a *App) PartnersIdentity() *partnersidentity.Client {\n\treturn a.partnersIdentity\n}\n",
		`"github.com/impulseframework/impulse/resource"`,
	)
	for _, unwanted := range []string{"BindAuth", `"example.com/acme/depot/pkg/auth"`, `"net/http"`} {
		if strings.Contains(wired, unwanted) {
			t.Errorf("app/partners_auth.go holds %q:\n%s", unwanted, wired)
		}
	}
	if exists(a, "pkg/auth/auth.go") {
		t.Errorf("pkg/auth/auth.go was written: the router binds each outlet's requests itself, so no record of the auth a request came through is kept beneath the auths")
	}
	holds(t, "pkg/config/partners.go", read(t, a, "pkg/config/partners.go"),
		"func (c *DataConfiguration) PartnersIdentity() *partnersidentity.Client {\n\treturn c.partners.Identity()\n}\n",
	)
	holds(t, "test/authz/harness_test.go", read(t, a, "test/authz/harness_test.go"),
		"func (c *testConfigurer) Partners() *partners.Auth {\n\treturn nil\n}\n",
		"func (c *testConfigurer) PartnersIdentity() *partnersidentity.Client {\n\tclient, err := partnersidentity.NewClient(c.Access(), noSessionAPI{})\n",
	)
	holds(t, "test/integration/harness_test.go", read(t, a, "test/integration/harness_test.go"),
		"func (c *servedConfigurer) Partners() *partners.Auth {\n\treturn c.partners\n}\n",
		"func (c *servedConfigurer) PartnersIdentity() *partnersidentity.Client {\n\treturn c.partners.Identity()\n}\n",
	)
	for _, rel := range []string{"app/app.go", "app/partners_auth.go", "pkg/config/partners.go", "test/authz/harness_test.go", "test/integration/harness_test.go"} {
		wellFormed(t, a, rel)
	}
	for _, line := range ch.Skipped {
		if strings.Contains(line, "the application does not compile") || strings.Contains(line, "which the tool does not write") {
			t.Errorf("the change leaves the build to the author: %s", line)
		}
	}
}

// TestAuth_Apply_outletServesTheAddedAuth holds the outlet an auth is added to: its
// accessor on the App returns the added auth's session handlers, not the handlers of the
// auth the outlet was laid in with, so the added auth's people sign in there and the
// first auth's do not.
func TestAuth_Apply_outletServesTheAddedAuth(t *testing.T) {
	t.Parallel()

	a, ch := partnersOutlet(t)

	text := read(t, a, "app/partners_outlet.go")
	holds(t, "app/partners_outlet.go", text,
		"session handlers (router.PartnersSession): the partners auth's,\n",
		"func (a *App) Partners() router.PartnersSession {\n\tif a.partnersHandlers == nil {\n\t\treturn nil\n\t}\n\n\treturn a.partnersHandlers\n}\n",
	)
	if strings.Contains(text, "return a.Handlers\n") {
		t.Error("app/partners_outlet.go: Partners() still returns the staff auth's session handlers")
	}
	wellFormed(t, a, "app/partners_outlet.go")
	want := "app/partners_outlet.go: Partners() returns the partners auth's session handlers, so the people of the partners auth sign in at the partners outlet and nobody else's session opens there"
	if !didLine(ch, want) {
		t.Errorf("Did lacks %q:\n%s", want, strings.Join(ch.Did, "\n"))
	}
}

// The served harness, and what impulse add auth says of it for the partners auth.
const (
	servedHarness      = "test/integration/harness_test.go"
	partnersOpenedDid  = servedHarness + ": the harness opens the partners auth beside the staff auth, over the same database and with its own settings (its mail goes to a recorder of its own, partnersSent, and its links open the partners outlet's login page, /partners/login), and servedConfigurer answers Partners() and PartnersIdentity() from it, so the suites serve the partners outlet's session group as the application does"
	partnersUnopenedTo = servedHarness + " (servedConfigurer): the configurer holds the staff auth, and the command does not read how the harness opens it: it reads a function that opens the auth with staff.New(..., &staff.Settings{...}) and then builds the App from a servedConfigurer literal, where every function that builds the App from one does so. It opened no partners auth there and the configurer answers none. The router asks the App for the partners outlet's session handlers as it mounts the outlet, so the suites there that build the router stop with a nil pointer until the harness opens the partners auth as the staff auth is opened, with its own Mail and MailLoginURL, and answers Partners() and PartnersIdentity() from it"
	// servedAgain is a second function of a served harness that opens the staff auth and
	// builds the App over it, and servedOver one that builds the App over an auth its
	// caller opened.
	servedAgain = "\n// servedAgain opens the staff auth a second time.\nfunc servedAgain(ctx context.Context, tb testing.TB, db *testdb.DB) *app.App {\n\ttb.Helper()\n\n\tauth, err := staff.New(ctx, db.Client, &staff.Settings{CookieKey: testCookieKey})\n\tif err != nil {\n\t\ttb.Fatal(err)\n\t}\n\n\treturn app.New(&servedConfigurer{db: db, auth: auth})\n}\n"
	servedOver  = "\n// servedOver builds the App over an auth its caller opened.\nfunc servedOver(db *testdb.DB, auth *staff.Auth) *app.App {\n\treturn app.New(&servedConfigurer{db: db, auth: auth})\n}\n"
)

// TestAuth_Apply_servedHarnessOpensTheAddedAuth holds the served harness of the
// application impulse add auth leaves, in both starts. The generated router asks the App
// for the outlet's session handlers as it mounts the outlet, so a harness that builds
// the router over a configurer answering no partners auth stops every suite with a nil
// pointer. The harness opens the added auth beside the first one, with the added auth's
// own settings and none of the first auth's directory registration, and its configurer
// answers the auth and its identity client from it.
func TestAuth_Apply_servedHarnessOpensTheAddedAuth(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		base func(t *testing.T) *app.App
		// literal is the configurer's literal as the harness of the start writes it,
		// with the partners auth in it.
		literal string
	}{
		{
			name: "a plain start",
			base: func(t *testing.T) *app.App {
				t.Helper()

				return newBase(t, "staff")
			},
			literal: "a := app.New(&servedConfigurer{db: db, auth: auth, live: svc, partners: partnersAuth})\n",
		},
		{
			name:    "a Directory roles start",
			base:    directoryRoles,
			literal: "a := app.New(&servedConfigurer{db: db, auth: auth, live: svc, partners: partnersAuth})\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a, ch := partnersOutletOver(t, tt.base(t))

			text := read(t, a, servedHarness)
			opening := "\t// The partners auth, opened beside the staff auth as the served application opens it,\n" +
				"\t// over the same database: the partners outlet's session group is served from its\n" +
				"\t// handlers. Its mail goes to a recorder of its own.\n" +
				"\tpartnersSent := &mail.Recorder{}\n" +
				"\tpartnersAuth, err := partners.New(ctx, db.Client, &partners.Settings{Collection: router.Collection(), Signals: svc, CookieKey: testCookieKey, SessionTimeout: time.Minute, Mail: partnersSent, MailLoginURL: \"http://solo.test/partners/login\"})\n" +
				"\tif err != nil {\n\t\tt.Fatalf(\"partners.New() error = %v\", err)\n\t}\n" +
				"\tt.Cleanup(func() {\n\t\tif err := partnersAuth.Close(); err != nil {\n\t\t\tt.Errorf(\"partners.Auth.Close() error = %v\", err)\n\t\t}\n\t})\n\n" +
				"\t" + tt.literal
			holds(t, servedHarness, text,
				"\tpartners *partners.Auth\n",
				opening,
				"func (c *servedConfigurer) Partners() *partners.Auth {\n\treturn c.partners\n}\n",
				"func (c *servedConfigurer) PartnersIdentity() *partnersidentity.Client {\n\treturn c.partners.Identity()\n}\n",
				`"example.com/acme/depot/pkg/auth/partners"`,
				`"example.com/acme/depot/pkg/identity/partnersidentity"`,
			)
			if first, second := strings.Index(text, "staff.New("), strings.Index(text, "partners.New("); first < 0 || second < first {
				t.Errorf("%s opens the partners auth at %d and the staff auth at %d, want the partners auth after the staff auth", servedHarness, second, first)
			}
			for _, kept := range []string{"partners.GoogleSettings", "func (c *servedConfigurer) Partners() *partners.Auth {\n\treturn nil\n}\n", "PartnersIdentity() *partnersidentity.Client {\n\treturn nil\n}\n"} {
				if strings.Contains(text, kept) {
					t.Errorf("%s holds %q", servedHarness, kept)
				}
			}
			wellFormed(t, a, servedHarness)
			once(t, ch.Did, partnersOpenedDid)
			if got := linesWith(ch.Skipped, servedHarness, nil); len(got) != 0 {
				t.Errorf("the change leaves the served harness to the author: %q", got)
			}
		})
	}

	t.Run("a harness that opens the first auth in two functions opens the added auth in both", func(t *testing.T) {
		t.Parallel()

		a, ch := partnersOutletOverHarness(t, func(before string) string {
			return before + servedAgain
		})

		text := read(t, a, servedHarness)
		holds(t, servedHarness, text,
			"\tpartnersAuth, err := partners.New(ctx, db.Client, &partners.Settings{CookieKey: testCookieKey, Mail: partnersSent})\n\tif err != nil {\n\t\ttb.Fatalf(\"partners.New() error = %v\", err)\n\t}\n",
			"\treturn app.New(&servedConfigurer{db: db, auth: auth, partners: partnersAuth})\n",
			"a := app.New(&servedConfigurer{db: db, auth: auth, live: svc, partners: partnersAuth})\n",
		)
		if got := strings.Count(text, "partnersAuth, err := partners.New("); got != 2 {
			t.Errorf("%s opens the partners auth %d times, want once in each function that opens the staff auth", servedHarness, got)
		}
		wellFormed(t, a, servedHarness)
		once(t, ch.Did, partnersOpenedDid)
	})

	left := []struct {
		name    string
		rewrite func(before string) string
	}{
		{
			name: "a harness that builds its configurer elsewhere",
			rewrite: func(before string) string {
				return strings.Replace(before, "app.New(&servedConfigurer{db: db, auth: auth, live: svc})", "app.New(configurerOver(db, auth, svc))", 1)
			},
		},
		{
			name: "a harness with a function that builds the App over an auth handed to it",
			rewrite: func(before string) string {
				return before + servedOver
			},
		},
	}
	for _, tt := range left {
		t.Run(tt.name+" is left answering no auth, and listed", func(t *testing.T) {
			t.Parallel()

			a, ch := partnersOutletOverHarness(t, tt.rewrite)

			text := read(t, a, servedHarness)
			holds(t, servedHarness, text,
				"func (c *servedConfigurer) Partners() *partners.Auth {\n\treturn nil\n}\n",
				"func (c *servedConfigurer) PartnersIdentity() *partnersidentity.Client {\n\treturn nil\n}\n",
			)
			if strings.Contains(text, "partners.New(") || strings.Contains(text, "partnersAuth") {
				t.Errorf("%s opens the partners auth in a harness the command could not read", servedHarness)
			}
			wellFormed(t, a, servedHarness)
			once(t, ch.Skipped, partnersUnopenedTo)
			if didLine(ch, partnersOpenedDid) {
				t.Errorf("Did says the harness opens the partners auth: %q", partnersOpenedDid)
			}
		})
	}
}

// partnersOutletOverHarness is partnersOutletOver for a plain start whose served harness
// its author rewrote before the partners auth was added.
func partnersOutletOverHarness(t *testing.T, rewrite func(before string) string) (*app.App, *Change) {
	t.Helper()

	a := newBase(t, "staff")
	if _, err := (Outlet{Name: "partners", Prefix: "partners/api", Sessions: true, Auth: "staff"}).Apply(t.Context(), a, &fakeExec{}); err != nil {
		t.Fatalf("Outlet.Apply() error = %v", err)
	}
	before := read(t, a, servedHarness)
	changed := rewrite(before)
	if changed == before {
		t.Fatalf("%s is not the harness the test rewrites", servedHarness)
	}
	if err := os.WriteFile(a.Abs(servedHarness), []byte(changed), 0o600); err != nil {
		t.Fatal(err)
	}
	ch := added(t, mustDiscover(t, a.Root), &Auth{Name: "partners", Outlet: "partners"})

	return mustDiscover(t, a.Root), ch
}

// TestAuthWiring_openInHarness_tenantSettings holds the harness of an application with a
// tenant record: the added auth's New refuses a nil reader or maker, so its opening takes
// each from the first auth's opening, and one the first auth's opening does not set is
// named among what is left to the author.
func TestAuthWiring_openInHarness_tenantSettings(t *testing.T) {
	t.Parallel()

	a := newBase(t, "staff")
	before := read(t, a, servedHarness)
	changed := strings.Replace(before, "SessionTimeout: time.Minute, ", "SessionTimeout: time.Minute, TenantDeclarations: declarations, ", 1)
	if changed == before {
		t.Fatalf("%s opens the staff auth with no SessionTimeout the test can write a setting after", servedHarness)
	}
	harnesses, err := starterWiring{}.harnessFiles(a)
	if err != nil {
		t.Fatalf("harnessFiles() error = %v", err)
	}
	at := slices.IndexFunc(harnesses, func(h harness) bool {
		return h.file == servedHarness
	})
	if at < 0 {
		t.Fatalf("no test configurer in %s", servedHarness)
	}
	w := &authWiring{
		au: Auth{Name: "partners", Outlet: "partners"}, src: &authSource{Name: "staff", Pascal: "Staff", Dir: "pkg/auth/staff", AuthDir: "pkg/auth"},
		authPath: "example.com/acme/depot/pkg/auth/partners", srcPath: "example.com/acme/depot/pkg/auth/staff", appPath: "example.com/acme/depot/app",
		page: "/partners/login", tenantSettings: []string{"TenantDeclarations", "TenantMaker"},
	}
	e := &sourceEdit{rel: servedHarness, src: []byte(changed)}

	opened, err := w.openInHarness(&harnesses[at], e)
	if err != nil || !opened {
		t.Fatalf("openInHarness() = %v, %v, want the harness opened", opened, err)
	}
	holds(t, servedHarness, string(e.src), "Mail: partnersSent, MailLoginURL: \"http://solo.test/partners/login\", TenantDeclarations: declarations})\n")
	want := []string{servedHarness + ": the harness opens the partners auth without TenantMaker in its Settings, since the staff auth's opening there sets none to copy, and partners.New refuses a nil one, so the suites there stop at partners.New() until the harness sets it"}
	if !slices.Equal(e.skipped, want) {
		t.Errorf("skipped = %q, want %q", e.skipped, want)
	}
}

// didLine reports whether the change says the line among what it did.
func didLine(ch *Change, want string) bool {
	for _, line := range ch.Did {
		if line == want {
			return true
		}
	}

	return false
}

// TestAuth_Apply_passesItsChecks holds the application impulse add auth leaves to the two
// checks that read what the command wrote for the outlet: the outlet's browser
// application asks for the added auth's pages and names its XSRF cookie (web-wired), and
// the added auth mails its links to the outlet's own login page (login-pages).
func TestAuth_Apply_passesItsChecks(t *testing.T) {
	t.Parallel()

	a, _ := partnersOutlet(t)

	for _, name := range []string{"web-wired", "login-pages"} {
		checks, err := check.Select([]string{name})
		if err != nil {
			t.Fatalf("check.Select(%s) error = %v", name, err)
		}
		for _, r := range check.Run(t.Context(), &check.Env{App: a, Exec: &fakeExec{}, SkipGenerate: true}, checks) {
			if r.Status != check.Pass {
				t.Errorf("%s = %v (%s), want a pass:\n%s", r.Name, r.Status, r.Summary, strings.Join(r.Details, "\n"))
			}
		}
	}
}

// TestAuth_Apply_mailsToTheOutletsLoginPage holds where the added auth's mailed links
// open: the login page of the outlet the auth is bound to, where its people sign in, and
// not the first auth's, which refuses the added auth's invitation.
func TestAuth_Apply_mailsToTheOutletsLoginPage(t *testing.T) {
	t.Parallel()

	a, ch := partnersOutlet(t)

	data := read(t, a, "pkg/config/data.go")
	if got := strings.Count(data, `MailLoginURL:   env.PublicURL + "/partners/login",`); got != 1 {
		t.Errorf("pkg/config/data.go names the partners outlet's login page as a MailLoginURL %d times, want once", got)
	}
	want := "pkg/config/data.go: the partners auth's MailLoginURL is the partners outlet's login page (the application's public address, APP_PUBLIC_URL, and /partners/login), so every link the auth mails opens where its people sign in; its Mail is the application's one sender, as the staff auth's is"
	if !didLine(ch, want) {
		t.Errorf("Did lacks %q:\n%s", want, strings.Join(ch.Did, "\n"))
	}
	for _, line := range ch.Skipped {
		if strings.Contains(line, "MailLoginURL") {
			t.Errorf("the change leaves the login page to the author: %s", line)
		}
	}
}

// TestAuth_reportLoginPage_noPageOfItsOwn holds what the command says where the added
// auth has no login page of its own: the line leads what is left, names the setting, and
// says before the release that the invitation it mails will not open until it is set.
func TestAuth_reportLoginPage_noPageOfItsOwn(t *testing.T) {
	t.Parallel()

	ch := &Change{Skipped: []string{"an earlier line"}}
	settings := []byte(`MailLoginURL: env.PublicURL + "/console/login",`)
	Auth{Name: "partners", Outlet: "machines"}.reportLoginPage("pkg/config/data.go", settings, settings, &authSource{Name: "staff", Pascal: "Staff"}, "", ch)

	want := "pkg/config/data.go: the partners auth's Mail and MailLoginURL are the staff auth's (the application's one sender, and the staff auth's login page): the machines outlet serves no browser application, so the auth has no login page of its own. Set MailLoginURL in the partners auth's settings (partners.Settings.MailLoginURL) before the next release: the invitation that release mails to the auth's first administrator will not open until the setting names the page that signs the partners auth's people in, the application's public address (APP_PUBLIC_URL) and that page's path"
	if len(ch.Skipped) != 2 || ch.Skipped[0] != want {
		t.Errorf("Skipped = %q, want it led by %q", ch.Skipped, want)
	}
	if len(ch.Did) != 0 {
		t.Errorf("Did = %q, want nothing", ch.Did)
	}
}

// TestAuth_Apply_holdsTheMigrateTest holds the migrate command's test of the application
// impulse add auth leaves, so the application passes its own tests. A release now invites
// the added auth's first administrator and stops while nobody holds the role and no
// address is named, which the test of either start said nothing of.
func TestAuth_Apply_holdsTheMigrateTest(t *testing.T) {
	t.Parallel()

	left := func(ch *Change) []string {
		return linesWith(ch.Skipped, "", []string{migrateTest + ":"})
	}

	t.Run("beside an auth that invites one, the cases with a holder give the added auth one too", func(t *testing.T) {
		t.Parallel()

		a, ch := partnersOutlet(t)

		holds(t, migrateTest, read(t, a, migrateTest),
			`= "Somebody holds the Super Administrator role in the staff auth: no first administrator invited\nSomebody holds the Super Administrator role in the partners auth: no first administrator invited\n"`,
			"\n\twithPartnersHolder(t, db)\n}\n",
			"func withPartnersHolder(t *testing.T, db *initiator.SpannerDB) {\n",
			`spanner.Insert("PartnersSessionUsers", `,
			"manager := openData(t).Partners().Access().UserManager()\n",
		)
		if unused := `"example.com/acme/depot/pkg/auth/partners"`; strings.Contains(read(t, a, migrateTest), unused) {
			t.Errorf("%s imports %s, which none of its cases names: the test does not compile", migrateTest, unused)
		}
		wellFormed(t, a, migrateTest)
		once(t, ch.Did, partnersTestHeld)
		if got := left(ch); len(got) != 0 {
			t.Errorf("the change leaves the migrate command's test to the author: %q", got)
		}
	})

	t.Run("beside an auth whose directory gives every role, the two cases say what a release and the flag now do", func(t *testing.T) {
		t.Parallel()

		a := directoryRoles(t)
		ch := added(t, withDeskOutlet(t, a), &Auth{Name: "partners", Outlet: app.DefaultOutletName})

		text := read(t, a, migrateTest)
		holds(t, migrateTest, text,
			"and the release stops for the partners auth's first administrator, whom nobody names\",\n\t\t\targs:      []string{\"-seed\"},\n\t\t\twantCode:  exitFailed,\n\t\t\twantErr:   \"no first administrator is named\",\n\t\t\twantAlso:  []string{partners.AdministratorVariable},\n",
			"\t\t\targs:     []string{\"-reinvite-administrator\", staff.Name},\n\t\t\twantCode: exitRefused,\n\t\t\twantErr:  \"no auth of that name invites a first administrator; name one of partners\",\n",
			`"example.com/acme/depot/pkg/auth/partners"`,
			"// and -reinvite-administrator takes that auth's name alone.",
		)
		for _, gone := range []string{"flag provided but not defined: -reinvite-administrator", "the command has no -reinvite-administrator flag"} {
			if strings.Contains(text, gone) {
				t.Errorf("%s still says %q, and the command has the flag now", migrateTest, gone)
			}
		}
		wellFormed(t, a, migrateTest)
		once(t, ch.Did, partnersTestSaid)
		if got := left(ch); len(got) != 0 {
			t.Errorf("the change leaves the migrate command's test to the author: %q", got)
		}
	})

	t.Run("a test somebody changed is left as it is, and listed", func(t *testing.T) {
		t.Parallel()

		a := newBase(t, "staff")
		changed := strings.ReplaceAll(read(t, a, migrateTest), "withHolder", "withSomebody")
		if err := os.WriteFile(a.Abs(migrateTest), []byte(changed), 0o600); err != nil {
			t.Fatal(err)
		}
		ch := added(t, withDeskOutlet(t, a), &Auth{Name: "partners", Outlet: app.DefaultOutletName})

		if got := read(t, a, migrateTest); got != changed {
			t.Errorf("%s was written, and it is not as the command writes it (-want +got):\n%s", migrateTest, cmp.Diff(changed, got))
		}
		once(t, ch.Skipped, partnersTestLeft)
	})
}

// baseWithPortal is the real base, its first auth staff, promoted to the sites layout
// with a second site, portal: what "impulse new --site console --site portal" leaves,
// without the regeneration.
func baseWithPortal(t *testing.T) *app.App {
	t.Helper()

	a := newBase(t, "staff")
	if _, err := (Site{Name: "portal", Existing: "console"}).Apply(t.Context(), a, &fakeExec{}); err != nil {
		t.Fatalf("Site.Apply() error = %v", err)
	}

	return mustDiscover(t, a.Root)
}

// TestAuth_Apply_wiresTheOutletsSite holds an auth added to the second site's outlet to
// that site: its handlers and its test configurers are wired, and the first site's
// handlers, its authorization harness and the integration harness that serves it are
// left as they were, with no line of the change about them.
func TestAuth_Apply_wiresTheOutletsSite(t *testing.T) {
	t.Parallel()

	a := baseWithPortal(t)
	untouched := []string{"apps/console/app/app.go", "apps/console/test/authz/harness_test.go", "test/integration/harness_test.go"}
	before := map[string]string{}
	for _, rel := range untouched {
		before[rel] = read(t, a, rel)
	}
	ch := added(t, a, &Auth{Name: "partners", Outlet: "portal"})

	for _, rel := range untouched {
		if diff := cmp.Diff(before[rel], read(t, a, rel)); diff != "" {
			t.Errorf("%s changed (-before +after):\n%s", rel, diff)
		}
	}
	if exists(a, "apps/console/app/partners_auth.go") {
		t.Errorf("apps/console/app/partners_auth.go was written: the partners auth serves the portal site")
	}
	holds(t, "apps/portal/app/app.go", read(t, a, "apps/portal/app/app.go"), "\tPartners() *partners.Auth\n")
	holds(t, "apps/portal/test/authz/harness_test.go", read(t, a, "apps/portal/test/authz/harness_test.go"), "func (c *testConfigurer) Partners() *partners.Auth {")
	for _, line := range slices.Concat(ch.Did, ch.Skipped) {
		if strings.HasPrefix(line, "apps/console/") || strings.Contains(line, "test/integration/harness_test.go") {
			t.Errorf("the change names the console site: %s", line)
		}
	}
}

// TestAuth_Apply_answersAConfigurerKeptInAnotherSite holds a test configurer that builds
// the second site's App from a file under the first site's directory: it answers what that
// App's Configurer asks, so it is given the added auth's accessor as the site's own is.
func TestAuth_Apply_answersAConfigurerKeptInAnotherSite(t *testing.T) {
	t.Parallel()

	a := baseWithPortal(t)
	const rel = "apps/console/test/crossing/portal_test.go"
	if err := os.MkdirAll(a.Abs("apps/console/test/crossing"), 0o755); err != nil {
		t.Fatal(err)
	}
	const file = "package crossing\n\nimport (\n\t\"example.com/acme/depot/apps/portal/app\"\n\t\"github.com/impulseframework/impulse/logger\"\n)\n\ntype portalConfigurer struct{}\n\nfunc (c *portalConfigurer) LogExporter() logger.Exporter {\n\treturn nil\n}\n\nvar _ = app.New\n"
	if err := os.WriteFile(a.Abs(rel), []byte(file), 0o644); err != nil {
		t.Fatal(err)
	}
	added(t, mustDiscover(t, a.Root), &Auth{Name: "partners", Outlet: "portal"})

	holds(t, rel, read(t, a, rel), "func (c *portalConfigurer) Partners() *partners.Auth {")
}

// Test_soleAuth holds when a site's App itself serves the auth its default outlet is
// given: the default outlet declares an auth, and no other outlet of its program declares
// one or issues tokens for one, so the generated router binds no auth to a request.
func Test_soleAuth(t *testing.T) {
	t.Parallel()

	staff := &app.OutletAuth{ImportPath: "example.com/acme/depot/pkg/auth/staff"}
	bound := app.Outlet{Name: app.DefaultOutletName, Auth: staff}
	tests := []struct {
		name   string
		choice OutletChoice
		want   bool
	}{
		{name: "the default outlet with an auth and no other outlet", choice: OutletChoice{Site: app.Site{Default: bound}, Outlet: bound}, want: true},
		{name: "another outlet with an auth", choice: OutletChoice{Site: app.Site{Default: bound, Outlets: []app.Outlet{{Name: "partners", Auth: staff}}}, Outlet: bound}, want: false},
		{name: "another outlet with tokens", choice: OutletChoice{Site: app.Site{Default: bound, Outlets: []app.Outlet{{Name: "machines", Tokens: staff.ImportPath}}}, Outlet: bound}, want: false},
		{name: "an outlet that is not the default", choice: OutletChoice{Site: app.Site{Default: app.Outlet{Name: app.DefaultOutletName}, Outlets: []app.Outlet{{Name: "partners", Auth: staff}}}, Outlet: app.Outlet{Name: "partners", Auth: staff}}, want: false},
		{name: "the default outlet with no auth", choice: OutletChoice{Site: app.Site{Default: app.Outlet{Name: app.DefaultOutletName}}, Outlet: app.Outlet{Name: app.DefaultOutletName}}, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := soleAuth(&tt.choice); got != tt.want {
				t.Errorf("soleAuth() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestAuth_Apply_pointsASiteAtItsAuth holds an auth added to the default outlet of a
// site whose program declares no other auth: the router binds no auth to a request, so
// the App itself serves the added auth, its embedded handlers, its permission engine and
// its identity client, and asks nothing of the auth it served before.
func TestAuth_Apply_pointsASiteAtItsAuth(t *testing.T) {
	t.Parallel()

	a := baseWithPortal(t)
	ch := added(t, a, &Auth{Name: "partners", Outlet: "portal"})

	const rel = "apps/portal/app/app.go"
	text := read(t, a, rel)
	holds(t, rel, text,
		"\tPartners() *partners.Auth\n",
		"\tPartnersIdentity() *partnersidentity.Client\n",
		"\t*partners.Handlers\n",
		"\tif auth := cfg.Partners(); auth != nil {\n\t\ta.Handlers = auth.Handlers()\n\t\t// The site's requests are answered from the partners auth's own engine, whichever engine\n\t\t// the configuration's Access() is.\n\t\ta.access = auth.Access()\n\t}\n",
		"cfg.PartnersIdentity(),\n",
		`"example.com/acme/depot/pkg/auth/partners"`,
		`"example.com/acme/depot/apps/portal/pkg/identity/partnersidentity"`,
	)
	for _, unwanted := range []string{"staff", "engines", "partnersHandlers", ".engine("} {
		if strings.Contains(text, unwanted) {
			t.Errorf("%s holds %q:\n%s", rel, unwanted, text)
		}
	}
	declared := read(t, a, "apps/portal/app/partners_auth.go")
	holds(t, "apps/portal/app/partners_auth.go", declared, "func (a *App) PartnersIdentity() *partnersidentity.Client {")
	if strings.Contains(declared, "engine") {
		t.Errorf("apps/portal/app/partners_auth.go declares an engine:\n%s", declared)
	}
	wellFormed(t, a, rel)
	wellFormed(t, a, "apps/portal/app/partners_auth.go")
	want := "apps/portal/app/app.go: the App serves the partners auth alone: it embeds the auth's session handlers in place of the staff auth's, answers every request from the auth's permission engine and holds its identity client, and the Configurer asks for Partners() and PartnersIdentity() in place of Staff(), so the people of the partners auth sign in at the portal outlet and nobody else's session opens there"
	if !slices.Contains(ch.Did, want) {
		t.Errorf("Did lacks %q; got:\n%s", want, strings.Join(ch.Did, "\n"))
	}
	for _, line := range ch.Skipped {
		if strings.Contains(line, "still serves the session handlers") {
			t.Errorf("Skipped: %s", line)
		}
	}
}

// TestAuth_Apply_leavesASiteAppNotAsTheBaseWritesIt holds a site's App whose New sets
// the embedded handlers otherwise than the base writes it: the file is left as it is,
// nothing is declared beside it, and the skipped line says what to change, while the
// test configurers still answer the added auth.
func TestAuth_Apply_leavesASiteAppNotAsTheBaseWritesIt(t *testing.T) {
	t.Parallel()

	a := baseWithPortal(t)
	const rel = "apps/portal/app/app.go"
	text := read(t, a, rel)
	const statement = "\tif auth := cfg.Staff(); auth != nil {\n\t\ta.Handlers = auth.Handlers()\n\t}\n"
	if !strings.Contains(text, statement) {
		t.Fatalf("%s no longer sets the embedded handlers as the base writes it:\n%s", rel, text)
	}
	text = strings.Replace(text, statement, "\tif staffAuth := cfg.Staff(); staffAuth != nil {\n\t\ta.Handlers = staffAuth.Handlers()\n\t}\n", 1)
	if err := os.WriteFile(a.Abs(rel), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	ch := added(t, mustDiscover(t, a.Root), &Auth{Name: "partners", Outlet: "portal"})

	if diff := cmp.Diff(text, read(t, a, rel)); diff != "" {
		t.Errorf("%s changed (-before +after):\n%s", rel, diff)
	}
	if exists(a, "apps/portal/app/partners_auth.go") {
		t.Errorf("apps/portal/app/partners_auth.go was written")
	}
	want := "apps/portal/app/app.go: the portal outlet is the only outlet of its program that declares an auth, so the App itself serves the partners auth, and the App is not as the base writes it (New sets the embedded handlers from the Configurer's Staff() in no statement the command reads), so nothing in it was changed: embed *partners.Handlers in place of *staff.Handlers, set them and the App's permission engine from the Configurer's Partners() where New sets the staff auth's handlers (the auth's Handlers() and its Access()), and have the Configurer ask for Partners() *partners.Auth in place of Staff(), hold the auth's identity client from PartnersIdentity() and return it from PartnersIdentity() *partnersidentity.Client, which the generated contract asks for; the application does not compile until the App holds them"
	if !slices.Contains(ch.Skipped, want) {
		t.Errorf("Skipped lacks %q; got:\n%s", want, strings.Join(ch.Skipped, "\n"))
	}
	holds(t, "apps/portal/test/authz/harness_test.go", read(t, a, "apps/portal/test/authz/harness_test.go"), "func (c *testConfigurer) Partners() *partners.Auth {")
}

// TestAuth_Apply_siteHarnessBuildsTheIdentityClient holds the authorization harness of a
// site laid in by impulse add site, which builds no identity client of its own: the
// added auth's is built as the first site's harness builds the first auth's, with the
// stand-in for the session manager copied beside it, so the matrix drives the routes of
// the added auth's generated management.
func TestAuth_Apply_siteHarnessBuildsTheIdentityClient(t *testing.T) {
	t.Parallel()

	a := baseWithPortal(t)
	const donor, rel = "apps/console/test/authz/harness_test.go", "apps/portal/test/authz/harness_test.go"
	console := read(t, a, donor)
	ch := added(t, a, &Auth{Name: "partners", Outlet: "portal"})

	if diff := cmp.Diff(console, read(t, a, donor)); diff != "" {
		t.Errorf("%s changed (-before +after):\n%s", donor, diff)
	}
	text := read(t, a, rel)
	if got := strings.Count(text, "type noSessionAPI struct{}"); got != 1 {
		t.Errorf("%s declares noSessionAPI %d times, want once:\n%s", rel, got, text)
	}
	methods := regexp.MustCompile(`(?s)func \(noSessionAPI\) .*?\n}\n`).FindAllString(console, -1)
	if len(methods) == 0 {
		t.Fatalf("%s declares no method of noSessionAPI", donor)
	}
	holds(t, rel, text, methods...)
	holds(t, rel, text,
		"func (c *testConfigurer) PartnersIdentity() *partnersidentity.Client {\n\tclient, err := partnersidentity.NewClient(c.Access(), noSessionAPI{})\n",
		"\t\"time\"\n",
		"\t\"github.com/go-playground/errors/v5\"\n",
		"\t\"github.com/impulseframework/impulse/session\"\n",
		"\t\"example.com/acme/depot/apps/portal/pkg/identity/partnersidentity\"\n",
	)
	if strings.Contains(text, "staffidentity") {
		t.Errorf("%s names the console's staffidentity:\n%s", rel, text)
	}
	wellFormed(t, a, rel)
	want := "apps/portal/test/authz/harness_test.go (testConfigurer): answers Partners() with none, and builds the partners auth's identity client as apps/console/test/authz/harness_test.go builds the staff auth's, over the scripted engine (noSessionAPI copied with it), so the authorization matrix drives the routes of the partners auth's generated management"
	if !slices.Contains(ch.Did, want) {
		t.Errorf("Did lacks %q; got:\n%s", want, strings.Join(ch.Did, "\n"))
	}
}

// TestAuth_Apply_siteHarnessWithNoDonor holds the authorization harness of a site when no
// harness of the application builds the first auth's identity client without an auth:
// the configurer answers none, and the skipped line says what a route of the management
// needs.
func TestAuth_Apply_siteHarnessWithNoDonor(t *testing.T) {
	t.Parallel()

	a := baseWithPortal(t)
	const donor, rel = "apps/console/test/authz/harness_test.go", "apps/portal/test/authz/harness_test.go"
	builder := regexp.MustCompile(`(?s)// StaffIdentity is .*?\n}\n\n`)
	console := read(t, a, donor)
	if !builder.MatchString(console) {
		t.Fatalf("%s no longer builds the staff auth's identity client as the base writes it:\n%s", donor, console)
	}
	if err := os.WriteFile(a.Abs(donor), []byte(builder.ReplaceAllString(console, "")), 0o644); err != nil {
		t.Fatal(err)
	}
	ch := added(t, mustDiscover(t, a.Root), &Auth{Name: "partners", Outlet: "portal"})

	holds(t, rel, read(t, a, rel), "func (c *testConfigurer) PartnersIdentity() *partnersidentity.Client {\n\treturn nil\n}\n")
	want := "apps/portal/test/authz/harness_test.go (testConfigurer): answers no identity client for the partners auth: no test configurer of the application builds one without an auth for the command to copy. A route of the partners auth's generated management that reaches the client stops at a nil pointer in this suite until the configurer builds one (partnersidentity.NewClient over the suite's engine and a stand-in for the session manager)"
	if !slices.Contains(ch.Skipped, want) {
		t.Errorf("Skipped lacks %q; got:\n%s", want, strings.Join(ch.Skipped, "\n"))
	}
}

// sitesNamed are the profile's sites of the names, in the profile's order.
func sitesNamed(a *app.App, names ...string) []app.Site {
	all := a.Profile().Sites
	var sites []app.Site
	for i := range all {
		if slices.Contains(names, all[i].Name) {
			sites = append(sites, all[i])
		}
	}

	return sites
}

// Test_servedElsewhere holds when the served harness builds another site's App than the
// sites that serve an auth: it imports the handlers of none of them, and of some site.
func Test_servedElsewhere(t *testing.T) {
	t.Parallel()

	flat := func(t *testing.T) *app.App {
		t.Helper()

		return newBase(t, "staff")
	}
	withoutHarness := func(t *testing.T) *app.App {
		t.Helper()

		a := baseWithPortal(t)
		if err := os.Remove(a.Abs(integrationHarness)); err != nil {
			t.Fatal(err)
		}

		return mustDiscover(t, a.Root)
	}
	tests := []struct {
		name  string
		app   func(t *testing.T) *app.App
		sites []string
		want  bool
	}{
		{name: "the second site alone", app: baseWithPortal, sites: []string{"portal"}, want: true},
		{name: "the first site alone", app: baseWithPortal, sites: []string{"console"}, want: false},
		{name: "both sites", app: baseWithPortal, sites: []string{"console", "portal"}, want: false},
		{name: "no site", app: baseWithPortal, want: false},
		{name: "the flat application's one site", app: flat, sites: []string{"depot"}, want: false},
		{name: "no served harness", app: withoutHarness, sites: []string{"portal"}, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := tt.app(t)
			serving := sitesNamed(a, tt.sites...)
			if len(serving) != len(tt.sites) {
				t.Fatalf("the profile's sites are %v, want %v among them", a.Profile().Sites, tt.sites)
			}
			if got := servedElsewhere(a, serving); got != tt.want {
				t.Errorf("servedElsewhere(%v) = %v, want %v", tt.sites, got, tt.want)
			}
		})
	}
}

// TestAuth_Apply_slotHandoffOfASecondSite holds the line a directory method's
// registration leaves for an auth the second site serves: the served harness builds the
// first site's App and opens no such auth, so the line names the migrate command's test
// alone.
func TestAuth_Apply_slotHandoffOfASecondSite(t *testing.T) {
	t.Parallel()

	a := baseWithPortal(t)
	ch := added(t, a, &Auth{Name: "partners", Methods: []authpkg.Method{{Kind: app.MethodGoogle, Name: "workspace", Authority: AuthorityDirectory}}, Outlet: "portal"})

	want := `cmd/deployment/migrate/main_test.go: the workspace registration is made only where its client ID is set, and then validates its organization slot and its role groups' prefix whether or not the directory is simulated, so set APP_PARTNERS_WORKSPACE_CLIENT_ID=partners-dev, APP_PARTNERS_WORKSPACE_HOSTED_DOMAIN=example.com and APP_PARTNERS_WORKSPACE_GROUP_PREFIX=partners- where the migrate run's environment is. test/integration/harness_test.go serves another site and opens no partners auth; a harness that comes to open the auth gives its construction Workspace: partners.WorkspaceSettings{ClientID: "partners-dev", HostedDomain: "example.com", RedirectURL: <the served callback>, GroupPrefix: "partners-"}`
	if got := slices.Index(ch.Skipped, want); got < 0 || slices.Contains(ch.Skipped[got+1:], want) {
		t.Errorf("Skipped holds %q other than once; got:\n%s", want, strings.Join(ch.Skipped, "\n"))
	}
	for _, line := range ch.Skipped {
		if strings.HasPrefix(line, "test/integration/harness_test.go and cmd/deployment/migrate/main_test.go:") {
			t.Errorf("Skipped sends the reader to the served harness: %s", line)
		}
	}
}

// TestMethod_Apply_slotHandoffOfASecondSite holds the same of a method added to an auth
// the second site serves.
func TestMethod_Apply_slotHandoffOfASecondSite(t *testing.T) {
	t.Parallel()

	a := baseWithPortal(t)
	added(t, a, &Auth{Name: "partners", Outlet: "portal"})
	ch, err := (&Method{Auth: "partners", Spec: authpkg.Method{Kind: app.MethodGoogle, Name: "workspace", Authority: AuthorityApplication}}).Apply(t.Context(), mustDiscover(t, a.Root), &fakeExec{})
	if err != nil {
		t.Fatalf("Method.Apply() error = %v", err)
	}
	found := false
	for _, line := range ch.Skipped {
		found = found || strings.HasPrefix(line, "cmd/deployment/migrate/main_test.go: the workspace registration is made only where its client ID is set, and then validates its organization slot whether or not the directory is simulated")
		if strings.HasPrefix(line, "test/integration/harness_test.go and") {
			t.Errorf("Skipped sends the reader to the served harness: %s", line)
		}
	}
	if !found {
		t.Errorf("Skipped names no setting for the migrate command's test; got:\n%s", strings.Join(ch.Skipped, "\n"))
	}
}
