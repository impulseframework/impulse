package transition

import (
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/authpkg"
	"github.com/impulseframework/impulse/cmd/impulse/internal/check"
	"github.com/impulseframework/impulse/cmd/impulse/internal/treetest"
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
		"func (c *testConfigurer) PartnersIdentity() *partnersidentity.Client {\n\tclient, err := partnersidentity.NewClient(c.Access(), identitytest.NoSessions{})\n",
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

	want := "pkg/config/data.go: the partners auth's MailLoginURL does not open a page that signs the partners auth's people in: the machines outlet serves no browser application, so the auth has no login page of its own. Set MailLoginURL in the partners auth's settings (partners.Settings.MailLoginURL) before the next release: the invitation that release mails to the auth's first administrator will not open until the setting names the page that signs the partners auth's people in, the application's public address (APP_PUBLIC_URL) and that page's path"
	if len(ch.Skipped) != 2 || ch.Skipped[0] != want {
		t.Errorf("Skipped = %q, want it led by %q", ch.Skipped, want)
	}
	if len(ch.Did) != 0 {
		t.Errorf("Did = %q, want nothing", ch.Did)
	}
	ch = &Change{}
	Auth{Name: "partners", Outlet: "desk"}.reportLoginPage("pkg/config/data.go", settings, settings, &authSource{Name: "staff", Pascal: "Staff"}, "/desk/login", ch)
	if reason := "its settings method was not written, so nothing names the desk outlet's login page (/desk/login)"; len(ch.Skipped) != 1 || !strings.Contains(ch.Skipped[0], reason) {
		t.Errorf("Skipped = %q, want one line holding %q", ch.Skipped, reason)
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
			// The added auth's first administrator is named as the first auth's is, so a
			// release that reaches the auth finds its address.
			"\tt.Setenv(staff.AdministratorVariable, administratorAddress)\n\tt.Setenv(partners.AdministratorVariable, partnersAddress)\n",
			"const administratorAddress = \"ada@lakeside.example\"\n\n// The partners auth's first administrator: the address the foothold's setting names for\n// it, as a deployment supplies it, and the words the command names it by.\nconst (\n\tpartnersAddress    = \"partners-administrator@lakeside.example\"\n\tpartnersInvitation = \"the partners auth's first administrator (APP_PARTNERS_ADMINISTRATOR)\"\n)\n",
			// And a case proves the auth's own invitation: refused, with nothing mailed, while
			// the environment has no mailbox.
			"\t\t{\n\t\t\tname:     \"a fresh invitation for the partners auth while the environment has no mailbox is refused, and the run says what to give\",\n\t\t\tprepare:  migrated,\n\t\t\targs:     []string{\"-reinvite-administrator\", partners.Name},\n\t\t\twantCode: exitFailed,\n\t\t\twantErr:  noMailbox,\n\t\t\twantAlso: []string{partnersInvitation, mailboxHandStep},\n\t\t\tafter:    nobodyInvited,\n\t\t},\n",
			"\t\"example.com/acme/depot/pkg/auth/partners\"\n",
		)
		wellFormed(t, a, migrateTest)
		once(t, ch.Did, partnersTestHeld)
		if got := left(ch); len(got) != 0 {
			t.Errorf("the change leaves the migrate command's test to the author: %q", got)
		}
	})

	t.Run("a third auth is named after the second, and its case follows the second's", func(t *testing.T) {
		t.Parallel()

		a, _ := partnersOutlet(t)
		if _, err := (Outlet{Name: "members", Prefix: "members/api", Sessions: true, Auth: "staff"}).Apply(t.Context(), a, &fakeExec{}); err != nil {
			t.Fatalf("Outlet.Apply() error = %v", err)
		}
		added(t, mustDiscover(t, a.Root), &Auth{Name: "members", Outlet: "members"})

		text := read(t, a, migrateTest)
		holds(t, migrateTest, text,
			"\tt.Setenv(partners.AdministratorVariable, partnersAddress)\n\tt.Setenv(members.AdministratorVariable, membersAddress)\n",
			"\tpartnersInvitation = \"the partners auth's first administrator (APP_PARTNERS_ADMINISTRATOR)\"\n)\n\n// The members auth's first administrator:",
			"\t\t\tafter:    nobodyInvited,\n\t\t},\n\t\t{\n\t\t\tname:     \"a fresh invitation for the members auth while the environment has no mailbox is refused, and the run says what to give\",\n",
			"\twithPartnersHolder(t, db)\n\twithMembersHolder(t, db)\n}\n",
		)
		if partners, members := strings.Index(text, "\"a fresh invitation for the partners auth"), strings.Index(text, "\"a fresh invitation for the members auth"); partners < 0 || members < partners {
			t.Errorf("%s does not have the members auth's case after the partners auth's", migrateTest)
		}
		wellFormed(t, a, migrateTest)
	})

	t.Run("beside an auth whose directory gives every role, the case says what a release now does", func(t *testing.T) {
		t.Parallel()

		a := directoryRoles(t)
		ch := added(t, withDeskOutlet(t, a), &Auth{Name: "partners", Outlet: app.DefaultOutletName})

		text := read(t, a, migrateTest)
		holds(t, migrateTest, text,
			"and the release stops for the partners auth's first administrator, whom nobody names\",\n\t\t\targs:      []string{\"-seed\"},\n\t\t\twantCode:  exitFailed,\n\t\t\twantErr:   \"no first administrator is named\",\n\t\t\twantAlso:  []string{partners.AdministratorVariable},\n",
			`"example.com/acme/depot/pkg/auth/partners"`,
			// The comment over TestExecute holds as the start wrote it.
			"// The staff auth's directory gives every role, the Super Administrator's included, so a\n// release invites no first administrator of it and asks for no mailbox on its account.\n",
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

// portalBases holds the base promoted with a second site that baseWithPortal hands out.
var portalBases treetest.Cache[struct{}]

// baseWithPortal is the real base, its first auth staff, promoted to the sites layout
// with a second site, portal: what "impulse new --site console --site portal" leaves,
// without the regeneration. It is made once for the package's tests; each caller is
// handed a copy of its own.
func baseWithPortal(t *testing.T) *app.App {
	t.Helper()

	dir := t.TempDir()
	err := portalBases.Fill(struct{}{}, dir, func(dir string) error {
		a := newBaseIn(t, dir, "staff")
		if _, err := (Site{Name: "portal", Existing: "console"}).Apply(t.Context(), a, &fakeExec{}); err != nil {
			t.Fatalf("Site.Apply() error = %v", err)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("treetest.Cache.Fill() error = %v", err)
	}

	return mustDiscover(t, dir)
}

// TestBaseWithPortal_isTheBasePromoted holds baseWithPortal's copy equal to the base
// promoted the old way, in the test's own directory: the tree does not depend on the
// directory it was made in.
func TestBaseWithPortal_isTheBasePromoted(t *testing.T) {
	t.Parallel()

	a := newBase(t, "staff")
	if _, err := (Site{Name: "portal", Existing: "console"}).Apply(t.Context(), a, &fakeExec{}); err != nil {
		t.Fatalf("Site.Apply() error = %v", err)
	}
	want, err := treetest.Read(a.Root)
	if err != nil {
		t.Fatalf("treetest.Read() error = %v", err)
	}
	got, err := treetest.Read(baseWithPortal(t).Root)
	if err != nil {
		t.Fatalf("treetest.Read() error = %v", err)
	}
	if diff := want.Differences(got); len(diff) != 0 {
		t.Errorf("the base promoted here and baseWithPortal's differ: %q", diff)
	}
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
// import of the library's stand-in for the session manager it names, so the matrix drives
// the routes of the added auth's generated management.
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
	holds(t, rel, text,
		"func (c *testConfigurer) PartnersIdentity() *partnersidentity.Client {\n\tclient, err := partnersidentity.NewClient(c.Access(), identitytest.NoSessions{})\n",
		"\t\"github.com/impulseframework/impulse/identity/identitytest\"\n",
		"\t\"example.com/acme/depot/apps/portal/pkg/identity/partnersidentity\"\n",
	)
	if strings.Contains(text, "staffidentity") {
		t.Errorf("%s names the console's staffidentity:\n%s", rel, text)
	}
	wellFormed(t, a, rel)
	want := "apps/portal/test/authz/harness_test.go (testConfigurer): answers Partners() with none, and builds the partners auth's identity client as apps/console/test/authz/harness_test.go builds the staff auth's, over the scripted engine, so the authorization matrix drives the routes of the partners auth's generated management"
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

// The first auth's identity client as a harness builds it where a tenant is made through
// the first auth: its NewClient takes the maker of a tenant, whose arguments are calls.
const (
	staffBuiltPlain = "staffidentity.NewClient(c.Access(), identitytest.NoSessions{})"
	staffBuiltMaker = "staffidentity.NewClient(c.Access(), identitytest.NoSessions{}, app.NewCustomerMaker(c.TenantRoster(), c.Live()))"
	// partnersBuiltWithoutMaker is the doc comment and the opening of the partners auth's
	// copy of the builder where the maker was taken out.
	partnersBuiltWithoutMaker = "// PartnersIdentity is the partners auth's identity client, built as StaffIdentity builds the\n// staff auth's but without what makes a tenant: no tenant is made through the partners auth.\nfunc (c *testConfigurer) PartnersIdentity() *partnersidentity.Client {\n\tclient, err := partnersidentity.NewClient(c.Access(), identitytest.NoSessions{})\n"
)

// withMakerIn rewrites the harness's builder of the staff auth's identity client to hand
// NewClient the maker of a tenant, as a harness of an application whose tenants are made
// through the staff auth builds it.
func withMakerIn(t *testing.T, a *app.App, rel string) {
	t.Helper()

	before := read(t, a, rel)
	if !strings.Contains(before, staffBuiltPlain) {
		t.Fatalf("%s does not build the staff auth's identity client as the base writes it:\n%s", rel, before)
	}
	if err := os.WriteFile(a.Abs(rel), []byte(strings.Replace(before, staffBuiltPlain, staffBuiltMaker, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestAuth_Apply_harnessBuildsTheIdentityClientWithoutTheMaker holds a test configurer
// whose own file builds the first auth's identity client with the maker of a tenant,
// where no tenant is made through the added auth: the added auth's client takes no
// maker, so the copy calls NewClient with the other arguments in their order, its doc
// comment says why, and the first auth's builder is as it was.
func TestAuth_Apply_harnessBuildsTheIdentityClientWithoutTheMaker(t *testing.T) {
	t.Parallel()

	const rel = "test/authz/harness_test.go"
	a := newBase(t, "staff")
	withMakerIn(t, a, rel)
	a, _ = partnersOutletOver(t, mustDiscover(t, a.Root))

	text := read(t, a, rel)
	holds(t, rel, text, partnersBuiltWithoutMaker, "func (c *testConfigurer) StaffIdentity() *staffidentity.Client {\n\tclient, err := "+staffBuiltMaker+"\n")
	if got := strings.Count(text, "NewCustomerMaker"); got != 1 {
		t.Errorf("%s names NewCustomerMaker %d times, want once, in the staff auth's builder:\n%s", rel, got, text)
	}
	wellFormed(t, a, rel)
}

// TestAuth_Apply_siteHarnessBuildsTheIdentityClientWithoutTheMaker holds the same through
// a donor: the site's harness, which builds no identity client of its own, copies the
// first site's builder without the maker, and gains no import for the maker's sake.
func TestAuth_Apply_siteHarnessBuildsTheIdentityClientWithoutTheMaker(t *testing.T) {
	t.Parallel()

	a := baseWithPortal(t)
	const donor, rel = "apps/console/test/authz/harness_test.go", "apps/portal/test/authz/harness_test.go"
	withMakerIn(t, a, donor)
	imports := func(text string) []string {
		t.Helper()

		f, err := parser.ParseFile(token.NewFileSet(), rel, text, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("%s does not parse: %v", rel, err)
		}
		var paths []string
		for _, spec := range f.Imports {
			paths = append(paths, spec.Path.Value)
		}

		return paths
	}
	before := imports(read(t, a, rel))
	ch := added(t, mustDiscover(t, a.Root), &Auth{Name: "partners", Outlet: "portal"})

	text := read(t, a, rel)
	holds(t, rel, text, partnersBuiltWithoutMaker)
	if strings.Contains(text, "NewCustomerMaker") {
		t.Errorf("%s names NewCustomerMaker:\n%s", rel, text)
	}
	// The maker's package is the console's app, which the donor imports as app; the
	// portal's harness imports its own app under that name.
	const makers = `"example.com/acme/depot/apps/console/app"`
	if !strings.Contains(read(t, a, donor), "\t"+makers+"\n") {
		t.Fatalf("%s does not import %s, the maker's package", donor, makers)
	}
	if after := imports(text); !slices.Contains(before, makers) && slices.Contains(after, makers) {
		t.Errorf("%s gained the import %s, the maker's package", rel, makers)
	}
	wellFormed(t, a, rel)
	want := "apps/portal/test/authz/harness_test.go (testConfigurer): answers Partners() with none, and builds the partners auth's identity client as apps/console/test/authz/harness_test.go builds the staff auth's, over the scripted engine, so the authorization matrix drives the routes of the partners auth's generated management"
	if !slices.Contains(ch.Did, want) {
		t.Errorf("Did lacks %q; got:\n%s", want, strings.Join(ch.Did, "\n"))
	}
}

// tenantMakingWiring is the wiring of a partners auth through which a tenant is made,
// whose identity client takes the maker, beside the base's staff auth, with the authz
// harness's configurer and its edit.
func tenantMakingWiring(t *testing.T, a *app.App) (*authWiring, *harness, *sourceEdit) {
	t.Helper()

	const rel = "test/authz/harness_test.go"
	harnesses, err := starterWiring{}.harnessFiles(a)
	if err != nil {
		t.Fatalf("harnessFiles() error = %v", err)
	}
	at := slices.IndexFunc(harnesses, func(h harness) bool {
		return h.file == rel
	})
	if at < 0 {
		t.Fatalf("no test configurer in %s", rel)
	}
	w := &authWiring{
		au: Auth{Name: "partners", Outlet: "partners"}, src: &authSource{Name: "staff", Pascal: "Staff", Dir: "pkg/auth/staff", AuthDir: "pkg/auth"},
		authPath: "example.com/acme/depot/pkg/auth/partners", srcPath: "example.com/acme/depot/pkg/auth/staff", appPath: "example.com/acme/depot/app",
		identityDir: "pkg/identity", identityPath: "example.com/acme/depot/pkg/identity/partnersidentity",
		tenantSettings: []string{"TenantDeclarations", "TenantMaker"},
	}

	return w, &harnesses[at], &sourceEdit{rel: rel, src: []byte(read(t, a, rel))}
}

// TestAuthWiring_answerNone_keepsTheMaker holds a configurer whose builder hands the maker,
// where a tenant is made through the added auth too: the copy keeps it.
func TestAuthWiring_answerNone_keepsTheMaker(t *testing.T) {
	t.Parallel()

	a := newBase(t, "staff")
	withMakerIn(t, a, "test/authz/harness_test.go")
	w, h, e := tenantMakingWiring(t, a)

	built, err := w.answerNone(h, e, nil)
	if err != nil {
		t.Fatalf("answerNone() error = %v", err)
	}
	if built != nil {
		t.Errorf("answerNone() = %+v, want the configurer's own builder copied", built)
	}
	holds(t, h.file, string(e.src), "func (c *testConfigurer) PartnersIdentity() *partnersidentity.Client {\n\tclient, err := partnersidentity.NewClient(c.Access(), identitytest.NoSessions{}, app.NewCustomerMaker(c.TenantRoster(), c.Live()))\n")
	if strings.Contains(string(e.src), "without what makes a tenant") {
		t.Errorf("%s says the copy is built without what makes a tenant:\n%s", h.file, e.src)
	}
}

// TestAuthWiring_answerNone_noMakerToCopy holds a configurer whose builder hands no maker,
// where a tenant is made through the added auth, whose client is not built without one:
// no builder is copied, the configurer answers no identity client, and the change says
// why.
func TestAuthWiring_answerNone_noMakerToCopy(t *testing.T) {
	t.Parallel()

	a := newBase(t, "staff")
	w, h, e := tenantMakingWiring(t, a)

	built, err := w.answerNone(h, e, nil)
	if err != nil {
		t.Fatalf("answerNone() error = %v", err)
	}
	holds(t, h.file, string(e.src), "func (c *testConfigurer) PartnersIdentity() *partnersidentity.Client {\n\treturn nil\n}\n")
	if strings.Contains(string(e.src), "partnersidentity.NewClient(") {
		t.Errorf("%s builds the partners auth's identity client:\n%s", h.file, e.src)
	}
	var ch Change
	w.reportHarness(h, false, false, built, "Partners() and PartnersIdentity()", &ch)
	want := "test/authz/harness_test.go (testConfigurer): answers no identity client for the partners auth: a tenant is made through the partners auth, so its client is not built without what makes a tenant, and no test configurer of the application builds one with it for the command to copy. A route of the partners auth's generated management that reaches the client stops at a nil pointer in this suite until the configurer builds one (partnersidentity.NewClient over the suite's engine, a stand-in for the session manager and the maker of a tenant)"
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

	want := `cmd/deployment/migrate/main_test.go: the workspace registration is made only where its client ID is set, and then validates its organization slot and its role groups' prefix whether or not the directory is simulated, so set APP_PARTNERS_WORKSPACE_CLIENT_ID=partners-dev, APP_PARTNERS_WORKSPACE_HOSTED_DOMAIN=example.com and APP_PARTNERS_WORKSPACE_GROUP_PREFIX=partners- where the migrate run's environment is. test/integration/harness_test.go serves another site and opens no partners auth; a harness that comes to open the auth gives its construction Workspace: partners.WorkspaceSettings{ClientID: "partners-dev", HostedDomain: "example.com", RedirectURL: <the URL of the harness's test server> + "/api/user/workspace/callback", GroupPrefix: "partners-"}`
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

// wantSiteAddressField is the field impulse add auth declares on the data level's
// environment struct for a site's address, as the file holds it.
func wantSiteAddressField(site string) string {
	pascal := strings.ToUpper(site[:1]) + site[1:]

	return "\n\n\t// PublicURL" + pascal + " is the " + site + " site's address as a browser reaches it, scheme and host\n" +
		"\t// with no path, the same in every process: the links of an auth that the " + site + " site\n" +
		"\t// signs in, and not every site, open the login page under it whichever process mails\n" +
		"\t// them (PublicURL is the address of the site the process serves). The site's\n" +
		"\t// development server in development; a deployment sets the site's served hostname,\n" +
		"\t// which the stack derives.\n" +
		"\tPublicURL" + pascal + " string `env:\"APP_PUBLIC_URL_" + strings.ToUpper(site) + ",required\"`\n"
}

// wantSiteAddressBlock is the block impulse add auth appends to the environment template
// for a site's address, its last line the export.
func wantSiteAddressBlock(site, export string) string {
	variable := "APP_PUBLIC_URL_" + strings.ToUpper(site)

	return "# " + variable + " is the " + site + " site's address as a browser reaches it, scheme and host with no\n" +
		"# path, the same in every process: the links of an auth that the " + site + " site signs in,\n" +
		"# and not every site, open the login page under it whichever process mails them\n" +
		"# (APP_PUBLIC_URL is the address of the site the process serves). The site's dev server\n" +
		"# here; a deployment sets the site's served hostname.\n" +
		export + "\n"
}

// TestAuth_Apply_givesTheSecondSitesAuthItsSiteAddress holds an auth added to the second
// site's outlet to that site's own address, and the auth the outlet declared before,
// which only the first site signs in now, to the first site's: each MailLoginURL reads
// the site's field, the data level declares both fields, the environment template sets
// both variables to the sites' development servers, and the migrate command's test sets
// both, so a link opens the site that signs the auth in whichever process mails it.
func TestAuth_Apply_givesTheSecondSitesAuthItsSiteAddress(t *testing.T) {
	t.Parallel()

	a := baseWithPortal(t)
	ch := added(t, a, &Auth{Name: "partners", Outlet: "portal"})

	data := read(t, a, "pkg/config/data.go")
	for fragment, want := range map[string]int{
		`MailLoginURL:   env.PublicURLPortal + "/login",`:  1,
		`MailLoginURL:   env.PublicURLConsole + "/login",`: 1,
		`env.PublicURL + "`:             0,
		wantSiteAddressField("console"): 1,
		wantSiteAddressField("portal"):  1,
	} {
		if got := strings.Count(data, fragment); got != want {
			t.Errorf("pkg/config/data.go holds %q %d times, want %d", fragment, got, want)
		}
	}
	assertFormatted(t, a, "pkg/config/data.go")

	env := read(t, a, ".envrc.template")
	console := wantSiteAddressBlock("console", "export APP_PUBLIC_URL_CONSOLE=http://127.0.0.1:4300")
	portal := wantSiteAddressBlock("portal", "export APP_PUBLIC_URL_PORTAL=http://127.0.0.1:4301")
	if strings.Count(env, console) != 1 || strings.Count(env, portal) != 1 || strings.Index(env, console) > strings.Index(env, portal) {
		t.Errorf(".envrc.template does not hold the console's block and then the portal's, each once:\n%s", env)
	}

	migrate := read(t, a, migrateTest)
	if want := "\tt.Setenv(\"APP_PUBLIC_URL\", \"http://solo.test\")\n\tt.Setenv(\"APP_PUBLIC_URL_CONSOLE\", \"http://console.test\")\n\tt.Setenv(\"APP_PUBLIC_URL_PORTAL\", \"http://portal.test\")\n"; strings.Count(migrate, want) != 1 {
		t.Errorf("%s does not set the two sites' addresses after APP_PUBLIC_URL:\n%s", migrateTest, migrate)
	}

	for _, want := range []string{
		"pkg/config/data.go: the partners auth's MailLoginURL is the portal outlet's login page under the portal site's own address (APP_PUBLIC_URL_PORTAL, and /login), so every link the auth mails opens where its people sign in, whichever process mails it; its Mail is the application's one sender, as the staff auth's is",
		"pkg/config/data.go: the staff auth's MailLoginURL takes the console site's own address (APP_PUBLIC_URL_CONSOLE) in place of the sending process's (APP_PUBLIC_URL): the console site alone signs the auth in now, so its links open that site whichever process mails them",
		"pkg/config/data.go: dataConfig reads the console site's address from APP_PUBLIC_URL_CONSOLE (the field PublicURLConsole, required), the same in every process",
		"pkg/config/data.go: dataConfig reads the portal site's address from APP_PUBLIC_URL_PORTAL (the field PublicURLPortal, required), the same in every process",
		".envrc.template: APP_PUBLIC_URL_CONSOLE, the console site's address, set to the development server of its browser application (http://127.0.0.1:4300)",
		".envrc.template: APP_PUBLIC_URL_PORTAL, the portal site's address, set to the development server of its browser application (http://127.0.0.1:4301)",
		"cmd/deployment/migrate/main_test.go: the runs set APP_PUBLIC_URL_CONSOLE, which the data level now requires",
		"cmd/deployment/migrate/main_test.go: the runs set APP_PUBLIC_URL_PORTAL, which the data level now requires",
	} {
		once(t, ch.Did, want)
	}
	for _, line := range ch.Skipped {
		if strings.Contains(line, "MailLoginURL") {
			t.Errorf("the change leaves an address to the author: %s", line)
		}
	}
}

// loginPagesOf runs the login-pages check over the application.
func loginPagesOf(t *testing.T, a *app.App) check.Result {
	t.Helper()

	checks, err := check.Select([]string{"login-pages"})
	if err != nil {
		t.Fatalf("check.Select() error = %v", err)
	}

	return check.Run(t.Context(), &check.Env{App: a, Exec: &fakeExec{}, SkipGenerate: true}, checks)[0]
}

// TestAuth_Apply_passesLoginPagesOverSites holds the application of two sites impulse add
// auth leaves to the login-pages check, which refuses it once the added auth's links take
// the sending process's address again.
func TestAuth_Apply_passesLoginPagesOverSites(t *testing.T) {
	t.Parallel()

	a := baseWithPortal(t)
	added(t, a, &Auth{Name: "partners", Outlet: "portal"})
	a = mustDiscover(t, a.Root)
	if r := loginPagesOf(t, a); r.Status != check.Pass {
		t.Errorf("login-pages = %v (%s), want a pass:\n%s", r.Status, r.Summary, strings.Join(r.Details, "\n"))
	}

	rewriteOnce(t, a, "pkg/config/data.go", `MailLoginURL:   env.PublicURLPortal + "/login",`, `MailLoginURL:   env.PublicURL + "/login",`)
	r := loginPagesOf(t, mustDiscover(t, a.Root))
	if r.Status != check.Fail || !strings.Contains(strings.Join(r.Details, "\n"), "the partners auth's MailLoginURL takes the address of whichever process mails the link (env.PublicURL, APP_PUBLIC_URL), but only the portal site signs the auth in") {
		t.Errorf("login-pages = %v (%s), want the partners auth's finding:\n%s", r.Status, r.Summary, strings.Join(r.Details, "\n"))
	}
}

// TestAuth_Apply_givesTheFirstOfAnAuthsSites holds the auth the outlet declared before
// that two of three sites still sign in to the first of them.
func TestAuth_Apply_givesTheFirstOfAnAuthsSites(t *testing.T) {
	t.Parallel()

	a := baseWithPortal(t)
	if _, err := (Site{Name: "kiosk"}).Apply(t.Context(), a, &fakeExec{}); err != nil {
		t.Fatalf("Site.Apply() error = %v", err)
	}
	a = mustDiscover(t, a.Root)
	ch := added(t, a, &Auth{Name: "partners", Outlet: "portal"})

	once(t, ch.Did, "pkg/config/data.go: the staff auth's MailLoginURL takes the console site's own address (APP_PUBLIC_URL_CONSOLE) in place of the sending process's (APP_PUBLIC_URL): the console and kiosk sites sign the auth in now, and not every site, so its links open the console site, the first of them, whichever process mails them")
	if r := loginPagesOf(t, mustDiscover(t, a.Root)); r.Status != check.Pass {
		t.Errorf("login-pages = %v (%s), want a pass:\n%s", r.Status, r.Summary, strings.Join(r.Details, "\n"))
	}
}

// TestAuth_Apply_flatApplicationTakesNoSiteAddress holds a flat application to what the
// command wrote before the sites had addresses of their own.
func TestAuth_Apply_flatApplicationTakesNoSiteAddress(t *testing.T) {
	t.Parallel()

	a, ch := partnersOutlet(t)
	for _, rel := range []string{"pkg/config/data.go", ".envrc.template", migrateTest} {
		if text := read(t, a, rel); strings.Contains(text, "APP_PUBLIC_URL_") || strings.Contains(text, "PublicURLPartners") {
			t.Errorf("%s names a site's address in a flat application", rel)
		}
	}
	for _, line := range slices.Concat(ch.Did, ch.Skipped) {
		if strings.Contains(line, "APP_PUBLIC_URL_") {
			t.Errorf("the change names a site's address in a flat application: %s", line)
		}
	}
}

// TestAuth_Apply_leavesAnAddressItCannotRead holds the auth the outlet declared before to
// its MailLoginURL where it is a whole literal address: left as it is, with a line that
// says what to do, and no field declared on its account; the added auth, whose settings
// are copied from another auth's, is given its site's address all the same.
func TestAuth_Apply_leavesAnAddressItCannotRead(t *testing.T) {
	t.Parallel()

	// Three sites, an admins auth on the kiosk: staff, on the console and the portal, takes
	// the console's address, and admins, the first auth by name, is the one copied.
	a := baseWithPortal(t)
	if _, err := (Site{Name: "kiosk"}).Apply(t.Context(), a, &fakeExec{}); err != nil {
		t.Fatalf("Site.Apply() error = %v", err)
	}
	added(t, mustDiscover(t, a.Root), &Auth{Name: "admins", Outlet: "kiosk"})
	rewriteOnce(t, a, "pkg/config/data.go", `MailLoginURL:   env.PublicURLConsole + "/login",`, `MailLoginURL:   "https://staff.example/login",`)
	// The admins step declared the console's address on the staff auth's account. It is
	// taken out again, so that anything the next step declares for the console shows.
	rewriteOnce(t, a, "pkg/config/data.go", wantSiteAddressField("console"), "\n")
	rewriteOnce(t, a, ".envrc.template", wantSiteAddressBlock("console", "export APP_PUBLIC_URL_CONSOLE=http://127.0.0.1:4300"), "")
	rewriteOnce(t, a, migrateTest, "\tt.Setenv(\"APP_PUBLIC_URL_CONSOLE\", \"http://console.test\")\n", "")
	before := strings.Count(read(t, a, "pkg/config/data.go"), "PublicURLConsole string")

	ch := added(t, mustDiscover(t, a.Root), &Auth{Name: "partners", Outlet: "portal"})

	data := read(t, a, "pkg/config/data.go")
	if !strings.Contains(data, `MailLoginURL:   "https://staff.example/login",`) {
		t.Errorf("the staff auth's MailLoginURL was rewritten:\n%s", data)
	}
	if !strings.Contains(data, `MailLoginURL:   env.PublicURLPortal + "/login",`) {
		t.Errorf("the partners auth was not given the portal site's address")
	}
	if got := strings.Count(data, "PublicURLConsole string"); got != before {
		t.Errorf("pkg/config/data.go declares PublicURLConsole %d times, want %d", got, before)
	}
	once(t, ch.Skipped, `pkg/config/data.go: the staff auth's MailLoginURL was not given the console site's address: its settings do not write the address as a field of the environment struct joined with the page's path (env.PublicURL + "/login"). Only the console site signs the auth in, so the links it mails must open a site that signs it in, whichever process mails them: declare PublicURLConsole (APP_PUBLIC_URL_CONSOLE, required) on the data level, set the variable in the environment template, and begin MailLoginURL with the field; impulse check holds it (login-pages)`)
	for _, line := range ch.Did {
		if strings.Contains(line, "APP_PUBLIC_URL_CONSOLE") {
			t.Errorf("the change declares the console's address on the staff auth's account: %s", line)
		}
	}
}

// TestAuth_Apply_noEnvironmentStruct holds a data level whose DataConfiguration keeps no
// environment struct: no address is given, and the line that says so leads what is left.
func TestAuth_Apply_noEnvironmentStruct(t *testing.T) {
	t.Parallel()

	a := baseWithPortal(t)
	rewriteOnce(t, a, "pkg/config/data.go", "\tenv *dataConfig\n", "")
	ch := added(t, mustDiscover(t, a.Root), &Auth{Name: "partners", Outlet: "portal"})

	if got := strings.Count(read(t, a, "pkg/config/data.go"), `MailLoginURL:   env.PublicURL + "/login",`); got != 2 {
		t.Errorf("pkg/config/data.go holds the sending process's address %d times, want twice (staff's and the copy)", got)
	}
	want := "pkg/config/data.go: the partners auth's MailLoginURL was not given the portal site's address: DataConfiguration keeps no environment struct (a field env *T) to declare the address on. Only the portal site signs the auth in, so the links it mails must open a site that signs it in, whichever process mails them: declare PublicURLPortal (APP_PUBLIC_URL_PORTAL, required) on the data level, set the variable in the environment template, and begin MailLoginURL with the field; impulse check holds it (login-pages)"
	if len(ch.Skipped) == 0 || ch.Skipped[0] != want {
		t.Errorf("Skipped = %q, want it led by %q", ch.Skipped, want)
	}
	once(t, ch.Skipped, "pkg/config/data.go: the staff auth's MailLoginURL was not given the console site's address: DataConfiguration keeps no environment struct (a field env *T) to declare the address on. Only the console site signs the auth in, so the links it mails must open a site that signs it in, whichever process mails them: declare PublicURLConsole (APP_PUBLIC_URL_CONSOLE, required) on the data level, set the variable in the environment template, and begin MailLoginURL with the field; impulse check holds it (login-pages)")
	for _, line := range ch.Did {
		if strings.Contains(line, "APP_PUBLIC_URL_") {
			t.Errorf("the change declares a site's address with no struct to read it: %s", line)
		}
	}
}

// TestAuth_Apply_siteAddressWhereNothingHoldsIt holds the lines the command leaves where
// the application has nothing to set a site's address in: a workspace that names no
// development port, no environment template, a migrate test that sets no APP_PUBLIC_URL,
// and no migrate test.
func TestAuth_Apply_siteAddressWhereNothingHoldsIt(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		prepare func(t *testing.T, a *app.App)
		skipped []string
		check   func(t *testing.T, a *app.App, ch *Change)
	}{
		{
			name: "a workspace that names no development port",
			prepare: func(t *testing.T, a *app.App) {
				rewriteOnce(t, a, "apps/portal/web/angular.json", `"port": 4301,`, "")
			},
			skipped: []string{".envrc.template: APP_PUBLIC_URL_PORTAL is left unset: the portal site's browser workspace names no development port to read its address from; set it to the address the site's browser application is served on in development"},
			check: func(t *testing.T, a *app.App, _ *Change) {
				if env := read(t, a, ".envrc.template"); strings.Count(env, wantSiteAddressBlock("portal", "# export APP_PUBLIC_URL_PORTAL=")) != 1 {
					t.Errorf(".envrc.template does not hold the portal's block with its export commented, once:\n%s", env)
				}
			},
		},
		{
			name: "no environment template",
			prepare: func(t *testing.T, a *app.App) {
				if err := os.Remove(a.Abs(".envrc.template")); err != nil {
					t.Fatal(err)
				}
			},
			skipped: []string{
				"no environment template (.envrc.template, .env.template, .env.example) to set APP_PUBLIC_URL_CONSOLE in; development needs it set to the console site's address",
				"no environment template (.envrc.template, .env.template, .env.example) to set APP_PUBLIC_URL_PORTAL in; development needs it set to the portal site's address",
			},
		},
		{
			name: "a migrate test that sets no APP_PUBLIC_URL",
			prepare: func(t *testing.T, a *app.App) {
				rewriteOnce(t, a, migrateTest, "\tt.Setenv(\"APP_PUBLIC_URL\", \"http://solo.test\")\n", "")
			},
			skipped: []string{
				"cmd/deployment/migrate/main_test.go: sets no APP_PUBLIC_URL for its runs, so APP_PUBLIC_URL_CONSOLE was not set beside it; the data level now requires the variable, so set it where the test sets the environment the migrate command runs with",
				"cmd/deployment/migrate/main_test.go: sets no APP_PUBLIC_URL for its runs, so APP_PUBLIC_URL_PORTAL was not set beside it; the data level now requires the variable, so set it where the test sets the environment the migrate command runs with",
			},
		},
		{
			name: "no migrate test",
			prepare: func(t *testing.T, a *app.App) {
				if err := os.Remove(a.Abs(migrateTest)); err != nil {
					t.Fatal(err)
				}
			},
			check: func(t *testing.T, _ *app.App, ch *Change) {
				for _, line := range slices.Concat(ch.Did, ch.Skipped) {
					if strings.Contains(line, "APP_PUBLIC_URL_") && strings.Contains(line, migrateTest) {
						t.Errorf("the change speaks of a migrate test the application does not have: %s", line)
					}
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := baseWithPortal(t)
			tt.prepare(t, a)
			ch := added(t, mustDiscover(t, a.Root), &Auth{Name: "partners", Outlet: "portal"})
			for _, want := range tt.skipped {
				once(t, ch.Skipped, want)
			}
			if !strings.Contains(read(t, a, "pkg/config/data.go"), `MailLoginURL:   env.PublicURLPortal + "/login",`) {
				t.Errorf("the partners auth was not given the portal site's address")
			}
			if tt.check != nil {
				tt.check(t, a, ch)
			}
		})
	}
}

// TestAuth_Apply_declaresASiteAddressOnce holds the field, the block and the Setenv line
// to one each: where the application declares the site's address already, under a name of
// its own, the auth reads that field and nothing is added; and where the same site is
// given to the added auth and to the auth the outlet declared before in one run.
func TestAuth_Apply_declaresASiteAddressOnce(t *testing.T) {
	t.Parallel()

	t.Run("declared already", func(t *testing.T) {
		t.Parallel()

		a := baseWithPortal(t)
		rewriteOnce(t, a, "pkg/config/data.go", "\tPublicURL string `env:\"APP_PUBLIC_URL,required\"`\n", "\tPublicURL string `env:\"APP_PUBLIC_URL,required\"`\n\n\t// PortalAddress is the portal site's address.\n\tPortalAddress string `env:\"APP_PUBLIC_URL_PORTAL,required\"`\n")
		env := read(t, a, ".envrc.template")
		if err := os.WriteFile(a.Abs(".envrc.template"), []byte(env+"export APP_PUBLIC_URL_PORTAL=http://127.0.0.1:4301\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		rewriteOnce(t, a, migrateTest, "\tt.Setenv(\"APP_PUBLIC_URL\", \"http://solo.test\")\n", "\tt.Setenv(\"APP_PUBLIC_URL\", \"http://solo.test\")\n\tt.Setenv(\"APP_PUBLIC_URL_PORTAL\", \"http://portal.test\")\n")
		ch := added(t, mustDiscover(t, a.Root), &Auth{Name: "partners", Outlet: "portal"})

		data := read(t, a, "pkg/config/data.go")
		if !strings.Contains(data, `MailLoginURL:   env.PortalAddress + "/login",`) || strings.Contains(data, "PublicURLPortal") {
			t.Errorf("the partners auth does not read the declared field PortalAddress:\n%s", data)
		}
		for rel, fragment := range map[string]string{".envrc.template": "APP_PUBLIC_URL_PORTAL=", migrateTest: `"APP_PUBLIC_URL_PORTAL"`} {
			if got := strings.Count(read(t, a, rel), fragment); got != 1 {
				t.Errorf("%s holds %s %d times, want once", rel, fragment, got)
			}
		}
		for _, line := range ch.Did {
			if strings.Contains(line, "APP_PUBLIC_URL_PORTAL") && !strings.Contains(line, "the partners auth's MailLoginURL") {
				t.Errorf("the change declares the portal's address again: %s", line)
			}
		}
	})

	t.Run("one site given twice in one run", func(t *testing.T) {
		t.Parallel()

		// Three sites, an admins auth on the kiosk, and a desk outlet of the console that
		// serves a browser application under the staff auth: an auth added to the console's
		// default outlet takes the console's address, and so does staff, which the desk
		// outlet and the portal still sign in.
		a := baseWithPortal(t)
		if _, err := (Site{Name: "kiosk"}).Apply(t.Context(), a, &fakeExec{}); err != nil {
			t.Fatalf("Site.Apply() error = %v", err)
		}
		added(t, mustDiscover(t, a.Root), &Auth{Name: "admins", Outlet: "kiosk"})
		rewriteOnce(t, a, "pkg/config/data.go", `MailLoginURL:   env.PublicURLConsole + "/login",`, `MailLoginURL:   env.PublicURL + "/login",`)
		a = mustDiscover(t, a.Root)
		rewriteOnce(t, a, a.Profile().Sites[0].Generator.File, "\t\tgeneration.GenerateHandlerTests(", "\t\tgeneration.WithRouterOutlet(\"desk\", \"desk/api\",\n\t\t\tgeneration.Auth(\"example.com/acme/depot/pkg/auth/staff\", generation.PasswordMethod()),\n\t\t\tgeneration.WebApp(\"/desk\"),\n\t\t),\n\t\tgeneration.GenerateHandlerTests(")
		ch := added(t, mustDiscover(t, a.Root), &Auth{Name: "partners", Outlet: "console"})

		data := read(t, a, "pkg/config/data.go")
		if got := strings.Count(data, "env.PublicURLConsole + \"/"); got != 2 {
			t.Errorf("pkg/config/data.go reads the console's address in %d MailLoginURLs, want 2 (partners and staff)", got)
		}
		for rel, fragment := range map[string]string{"pkg/config/data.go": "PublicURLConsole string", ".envrc.template": "APP_PUBLIC_URL_CONSOLE=", migrateTest: `"APP_PUBLIC_URL_CONSOLE"`} {
			if got := strings.Count(read(t, a, rel), fragment); got != 1 {
				t.Errorf("%s holds %s %d times, want once", rel, fragment, got)
			}
		}
		once(t, ch.Did, "pkg/config/data.go: the staff auth's MailLoginURL takes the console site's own address (APP_PUBLIC_URL_CONSOLE) in place of the sending process's (APP_PUBLIC_URL): the console and portal sites sign the auth in now, and not every site, so its links open the console site, the first of them, whichever process mails them")
	})
}

// TestAuthCopyLoginPage: copied settings take the added auth's login page as the path their
// MailLoginURL joins to an address. A MailLoginURL that quotes a whole address is the
// application's own and is left as it is: the page alone would leave its links no host.
func TestAuthCopyLoginPage(t *testing.T) {
	t.Parallel()

	const method = "func (env *dataConfig) staffSettings(sender mail.Sender) *staff.Settings {\n\treturn &staff.Settings{\n\t\tMail:         sender,\n%s\t}\n}"
	tests := []struct {
		name string
		text string
		want string
	}{
		{
			name: "a path joined to an address",
			text: "\t\tMailLoginURL: env.PublicURL + \"/login\",\n",
			want: "\t\tMailLoginURL: env.PublicURL + \"/portal/login\",\n",
		},
		{
			name: "a whole address",
			text: "\t\tMailLoginURL: \"https://staff.example/login\",\n",
			want: "\t\tMailLoginURL: \"https://staff.example/login\",\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			copied := &authCopy{from: "staff", pkg: "staff", to: "portal", makes: true, page: "/portal/login"}
			want := strings.Replace(fmt.Sprintf(method, tt.want), "staff", "portal", 3)
			if got := copied.method(fmt.Sprintf(method, tt.text)); got != want {
				t.Errorf("method() = %q, want %q", got, want)
			}
		})
	}
}
