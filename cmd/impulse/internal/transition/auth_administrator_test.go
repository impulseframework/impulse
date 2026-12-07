package transition

import (
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/authpkg"
)

// directoryRoles is a new application whose first auth, staff, signs in through a Google
// directory that gives every role: one that holds nothing that invites a first
// administrator.
func directoryRoles(t *testing.T) *app.App {
	t.Helper()

	start := directoryRolesStart(app.MethodGoogle, "fleet.example")
	a, _ := started(t, &start, "send_staff_user_password_reset_link", "assign_staff_role", "remove_staff_role", "invite_staff_user", "withdraw_staff_invitation")

	return a
}

// withDeskOutlet declares the staff auth on a second outlet of the base's program, desk,
// and reads the application again. It lays nothing in for the outlet: the default outlet
// is then not the one declaration of the staff auth, so impulse add auth may point it at
// another auth, and what the command writes for a first administrator and for settings
// is what a test reads, which no outlet changes.
func withDeskOutlet(t *testing.T, a *app.App) *app.App {
	t.Helper()

	rewriteOnce(t, a, a.Profile().Sites[0].Generator.File, "\t\tgeneration.GenerateHandlerTests(", "\t\tgeneration.WithRouterOutlet(\"desk\", \"desk/api\",\n\t\t\tgeneration.Auth(\"example.com/acme/depot/pkg/auth/staff\", generation.PasswordMethod()),\n\t\t),\n\t\tgeneration.GenerateHandlerTests(")

	return mustDiscover(t, a.Root)
}

// added applies impulse add auth to an application and returns the change.
func added(t *testing.T, a *app.App, au *Auth) *Change {
	t.Helper()

	ch, err := au.Apply(t.Context(), a, &fakeExec{})
	if err != nil {
		t.Fatalf("Auth.Apply() error = %v", err)
	}

	return ch
}

// wellFormed holds a Go file of the application to what the compiler and gofmt take.
func wellFormed(t *testing.T, a *app.App, rel string) {
	t.Helper()

	text := read(t, a, rel)
	if _, err := parser.ParseFile(token.NewFileSet(), rel, text, parser.SkipObjectResolution); err != nil {
		t.Errorf("%s does not parse: %v", rel, err)
	}
	if formatted, err := format.Source([]byte(text)); err != nil || string(formatted) != text {
		t.Errorf("%s is not as gofmt writes it (error %v)", rel, err)
	}
}

// migrateCommandFile is the application's migrate command, the library's over pkg/deploy's
// declaration, which impulse add auth and a start leave as they are.
const migrateCommandFile = "cmd/deployment/migrate/main.go"

// The lines impulse add auth says of the partners auth's first administrator.
const (
	partnersSettingDid = "pkg/config/data.go: dataConfig reads the address of the partners auth's first administrator from APP_PARTNERS_ADMINISTRATOR, a setting with no secret tag; pkg/config/partners.go: its accessor PartnersAdministrator()"
	// partnersSettingSaid is the setting's line where the level's comment on its mail
	// sender had lost what it says of an invitation, and says it again.
	partnersSettingSaid = "pkg/config/data.go: dataConfig reads the address of the partners auth's first administrator from APP_PARTNERS_ADMINISTRATOR, a setting with no secret tag; the comment on openMailSender says again that the log is no mailbox to invite a first administrator through, so the mailbox comes before the first release; pkg/config/partners.go: its accessor PartnersAdministrator()"
	mailSenderSaid      = "// start: the links and codes it mails are secrets, and a log is no place for them. The\n// log is no mailbox (mail.Delivers): while nobody of an auth holds the Super\n// Administrator role the migrate command refuses to invite its first administrator\n// through it, since an invitation's link is never written to a log, so the mailbox and\n// its app password come before the first release.\nfunc openMailSender("
	partnersEnvDid      = ".envrc.template: the partners auth's first administrator's variable (APP_PARTNERS_ADMINISTRATOR), unset: a deployment names the address per environment"
	partnersDeployDid   = "pkg/deploy/deploy.go: the partners auth joins the Auths of pkg/deploy's Command with its Administrator, so a release checks its roles and invites its first administrator after the others', and the migrate command's -reinvite-administrator takes its name"
	partnersTestHeld    = "cmd/deployment/migrate/main_test.go: the cases that give the staff auth a holder of the Super Administrator role give the partners auth one too (withPartnersHolder), and expect the line a release prints for each auth, since a release now invites the partners auth's first administrator and stops while nobody of the auth holds the role and APP_PARTNERS_ADMINISTRATOR names no address"
	partnersTestSaid    = "cmd/deployment/migrate/main_test.go: the case that proved a release invites nobody now proves it stops for the partners auth's first administrator while APP_PARTNERS_ADMINISTRATOR names no address, since the partners auth invites a first administrator and the staff auth's directory gives every role"
	// partnersIdentityAccessor is the accessor of the auth's identity client the data level
	// gains beside the accessor of the auth.
	partnersIdentityAccessor = "\n// PartnersIdentity returns the partners auth's identity client, which the auth built when it\n// opened: what the generated methods that manage the auth's people run over.\nfunc (c *DataConfiguration) PartnersIdentity() *partnersidentity.Client {\n\treturn c.partners.Identity()\n}\n"
	partnersTestLeft         = "cmd/deployment/migrate/main_test.go: a release now invites the partners auth's first administrator, and refuses while nobody of the auth holds the Super Administrator role and APP_PARTNERS_ADMINISTRATOR names no address. Give the cases that run a release the address or a holder of the role, take out a case that says nobody is invited, and prove the auth's invitation as the base's test of the command proves its own"
	partnersRolesLeft        = "pkg/auth/partners/foothold.go: the first administrator the migrate command invites while nobody of the auth holds the Super Administrator role, by an invitation mailed to the address the placement names (APP_PARTNERS_ADMINISTRATOR) that gives the Super Administrator role and the first administrator's roles; no account and no password are made ahead of the person, who signs in from the link by a method of the auth. Author AdministratorRoles (the roles whose holder can give a role back) and FirstAdministratorRoles (what the invitation gives) with the role file"
	partnersAccessor         = "\n// PartnersAdministrator returns the email address of the partners auth's first administrator,\n// which the placement names and the migrate command has the invitation mailed to; empty\n// where the deployment names none.\nfunc (c *DataConfiguration) PartnersAdministrator() string {\n\treturn c.env.PartnersAdministrator\n}\n"
	partnersEnvBlock         = "# APP_PARTNERS_ADMINISTRATOR is the email address of the partners auth's first administrator\n# (pkg/auth/partners, InviteAdministrator): while nobody of the auth holds the Super Administrator\n# role the migrate command has an invitation mailed there, and the person signs in from\n# its link. A deployment names it per environment, with the mailbox (APP_MAIL_MAILBOX),\n# since the link is never written to a log; no release runs in development, so it stays\n# unset here.\n# export APP_PARTNERS_ADMINISTRATOR=\n"
)

// The elements of the Auths of pkg/deploy's Command, as the base writes the staff auth's
// and impulse add auth the partners auth's: the first two invite the auth's first
// administrator, and the last two name an auth that invites nobody, whose roles a release
// checks all the same.
const (
	staffInvitesElement    = "\t\t\t{\n\t\t\t\tName: staff.Name,\n\t\t\t\tEngine: func(data *config.DataConfiguration) *access.Client {\n\t\t\t\t\treturn data.Staff().Access()\n\t\t\t\t},\n\t\t\t\tAdministrator: func(data *config.DataConfiguration) *deployment.Administrator {\n\t\t\t\t\treturn &deployment.Administrator{Email: data.StaffAdministrator(), Invite: data.Staff().InviteAdministrator, Reinvite: data.Staff().ReinviteAdministrator}\n\t\t\t\t},\n\t\t\t},\n"
	partnersInvitesElement = "\t\t\t{\n\t\t\t\tName: partners.Name,\n\t\t\t\tEngine: func(data *config.DataConfiguration) *access.Client {\n\t\t\t\t\treturn data.Partners().Access()\n\t\t\t\t},\n\t\t\t\tAdministrator: func(data *config.DataConfiguration) *deployment.Administrator {\n\t\t\t\t\treturn &deployment.Administrator{Email: data.PartnersAdministrator(), Invite: data.Partners().InviteAdministrator, Reinvite: data.Partners().ReinviteAdministrator}\n\t\t\t\t},\n\t\t\t},\n"
	staffChecksElement     = "\t\t\t{\n\t\t\t\tName: staff.Name,\n\t\t\t\tEngine: func(data *config.DataConfiguration) *access.Client {\n\t\t\t\t\treturn data.Staff().Access()\n\t\t\t\t},\n\t\t\t},\n"
	partnersChecksElement  = "\t\t\t{\n\t\t\t\tName: partners.Name,\n\t\t\t\tEngine: func(data *config.DataConfiguration) *access.Client {\n\t\t\t\t\treturn data.Partners().Access()\n\t\t\t\t},\n\t\t\t},\n"
	// authsOpen and authsClose stand around the elements.
	authsOpen  = "\t\tAuths: []deployment.Auth[*config.DataConfiguration]{\n"
	authsClose = "\t\t},\n\t\tFeatures:"
)

// TestAuth_Apply_invitesAdministrator holds what impulse add auth writes outside the
// auth's package for an auth that invites a first administrator: the address on the data
// level, the auth with its Administrator in the Auths of pkg/deploy's Command, and the
// environment template's variable, and what it leaves the author. The migrate command is
// the library's, over that declaration, and is not written.
func TestAuth_Apply_invitesAdministrator(t *testing.T) {
	t.Parallel()

	t.Run("beside an auth that invites one, the auth joins the command's Auths with its Administrator", func(t *testing.T) {
		t.Parallel()

		a := newBase(t, "staff")
		command := read(t, a, migrateCommandFile)
		ch := added(t, withDeskOutlet(t, a), &Auth{Name: "partners", Outlet: app.DefaultOutletName})

		deploy := read(t, a, deployFile)
		for _, want := range []string{
			authsOpen + staffInvitesElement + partnersInvitesElement + authsClose,
			"\t\"example.com/acme/depot/pkg/auth/partners\"\n",
		} {
			if !strings.Contains(deploy, want) {
				t.Errorf("%s does not contain %q:\n%s", deployFile, want, deploy)
			}
		}
		level := read(t, a, baseDataLevel)
		if want := "\tStaffAdministrator string `env:\"APP_STAFF_ADMINISTRATOR\"`\n\n\t// PartnersAdministrator is the email address of the partners auth's first administrator\n\t// (partners.AdministratorVariable), which the placement names for each environment:\n\t// while nobody of the auth holds the Super Administrator role the migrate command\n\t// has an invitation mailed there (partners.Auth.InviteAdministrator), and the person\n\t// signs in from its link. It is an address, not a secret, and no password is\n\t// generated for the person. Unset in development, where no release runs and nobody\n\t// is invited.\n\tPartnersAdministrator string `env:\"APP_PARTNERS_ADMINISTRATOR\"`\n}\n"; !strings.Contains(level, want) {
			t.Errorf("%s does not read the address into its environment struct as %q:\n%s", baseDataLevel, want, level)
		}
		if strings.Count(level, mailSenderSaid) != 1 {
			t.Errorf("%s does not say once on its mail sender what the base says of an invitation:\n%s", baseDataLevel, level)
		}
		if accessors := read(t, a, "pkg/config/partners.go"); !strings.HasSuffix(accessors, "func (c *DataConfiguration) Partners() *partners.Auth {\n\treturn c.partners\n}\n"+partnersIdentityAccessor+partnersAccessor) {
			t.Errorf("pkg/config/partners.go does not end in the accessor of the address:\n%s", accessors)
		}
		for _, rel := range []string{deployFile, baseDataLevel, "pkg/config/partners.go"} {
			wellFormed(t, a, rel)
		}
		if got := read(t, a, migrateCommandFile); got != command {
			t.Errorf("%s changed, and it is the library's command over pkg/deploy's declaration:\n%s", migrateCommandFile, cmp.Diff(command, got))
		}
		if template := read(t, a, baseEnvTemplate); !strings.HasSuffix(template, "\n"+partnersEnvBlock) || len(administratorEnvRE("APP_PARTNERS_ADMINISTRATOR").FindAllString(template, -1)) != 1 {
			t.Errorf("%s does not end in the variable's block, as the base writes one:\n%s", baseEnvTemplate, template)
		}
		for _, did := range []string{partnersSettingDid, partnersDeployDid, partnersEnvDid, partnersTestHeld} {
			once(t, ch.Did, did)
		}
		once(t, ch.Skipped, partnersRolesLeft)
		if got := linesWith(ch.Skipped, "", []string{"nothing that invites"}); len(got) != 0 {
			t.Errorf("the change hands the invitation on to the author, and it wrote it: %q", got)
		}
		if got := linesWith(ch.Did, migrateCommandFile, nil); len(got) != 0 {
			t.Errorf("the change says it wrote the migrate command, which it left as it was: %q", got)
		}
	})

	t.Run("beside an auth whose directory gives every role, the auth joins the command's Auths with its Administrator", func(t *testing.T) {
		t.Parallel()

		a := directoryRoles(t)
		command := read(t, a, migrateCommandFile)
		ch := added(t, withDeskOutlet(t, a), &Auth{Name: "partners", Outlet: app.DefaultOutletName})

		if deploy := read(t, a, deployFile); !strings.Contains(deploy, authsOpen+staffChecksElement+partnersInvitesElement+authsClose) {
			t.Errorf("%s does not name the partners auth with its Administrator after the staff auth, which invites nobody:\n%s", deployFile, deploy)
		}
		if got := read(t, a, migrateCommandFile); got != command {
			t.Errorf("%s changed, and it is the library's command over pkg/deploy's declaration:\n%s", migrateCommandFile, cmp.Diff(command, got))
		}
		if level := read(t, a, baseDataLevel); !strings.Contains(level, "\t// generated for the person. Unset in development, where no release runs and nobody\n\t// is invited.\n\tPartnersAdministrator string `env:\"APP_PARTNERS_ADMINISTRATOR\"`\n}\n") {
			t.Errorf("%s does not read the address into its environment struct:\n%s", baseDataLevel, level)
		}
		if accessors := read(t, a, "pkg/config/partners.go"); !strings.HasSuffix(accessors, partnersAccessor) {
			t.Errorf("pkg/config/partners.go does not end in the accessor of the address:\n%s", accessors)
		}
		for _, rel := range []string{deployFile, baseDataLevel, "pkg/config/partners.go"} {
			wellFormed(t, a, rel)
		}
		if template := read(t, a, baseEnvTemplate); !strings.HasSuffix(template, "\n"+partnersEnvBlock) {
			t.Errorf("%s does not end in the variable's block:\n%s", baseEnvTemplate, template)
		}
		if level := read(t, a, baseDataLevel); strings.Count(level, mailSenderSaid) != 1 {
			t.Errorf("%s does not say once on its mail sender that the log is no mailbox to invite through, as the base says it:\n%s", baseDataLevel, level)
		}
		for _, did := range []string{partnersSettingSaid, partnersDeployDid, partnersEnvDid, partnersTestSaid} {
			once(t, ch.Did, did)
		}
		once(t, ch.Skipped, partnersRolesLeft)
	})

	t.Run("an auth whose people sign in through a directory alone is not said to choose a password", func(t *testing.T) {
		t.Parallel()

		a := directoryRoles(t)
		added(t, withDeskOutlet(t, a), &Auth{Name: "partners", Methods: []authpkg.Method{{Kind: app.MethodGoogle, Name: "workspace", Authority: AuthorityApplication}}, Outlet: app.DefaultOutletName})

		if level := read(t, a, baseDataLevel); !strings.Contains(level, "\t// has an invitation mailed there (partners.Auth.InviteAdministrator), and the person's\n\t// sign-in through the directory from its link accepts it and is given the roles; the\n\t// address the directory gives must be the invited one. Unset in development, where no\n\t// release runs and nobody is invited.\n\tPartnersAdministrator string `env:\"APP_PARTNERS_ADMINISTRATOR\"`\n") {
			t.Errorf("%s does not say that the first administrator signs in through the directory:\n%s", baseDataLevel, level)
		}
		if deploy := read(t, a, deployFile); !strings.Contains(deploy, partnersInvitesElement) {
			t.Errorf("%s does not name the partners auth with its Administrator:\n%s", deployFile, deploy)
		}
	})

	t.Run("an environment template that names the variable already is left as it is", func(t *testing.T) {
		t.Parallel()

		a := newBase(t, "staff")
		rewriteOnce(t, a, baseEnvTemplate, "# export APP_STAFF_ADMINISTRATOR=\n", "# export APP_STAFF_ADMINISTRATOR=\nexport APP_PARTNERS_ADMINISTRATOR=first@partners.example\n")
		template := read(t, a, baseEnvTemplate)
		ch := added(t, withDeskOutlet(t, a), &Auth{Name: "partners", Outlet: app.DefaultOutletName})

		if got := read(t, a, baseEnvTemplate); got != template {
			t.Errorf("%s changed, and it named the variable already:\n%s", baseEnvTemplate, cmp.Diff(template, got))
		}
		if got := linesWith(ch.Did, baseEnvTemplate, []string{"first administrator"}); len(got) != 0 {
			t.Errorf("the change says it named the variable in the template, which named it already: %q", got)
		}
		once(t, ch.Did, partnersSettingDid)
	})

	t.Run("an application with no environment template is told the variable to name", func(t *testing.T) {
		t.Parallel()

		a := newBase(t, "staff")
		if err := os.Remove(a.Abs(baseEnvTemplate)); err != nil {
			t.Fatalf("os.Remove() error = %v", err)
		}
		a, err := app.Discover(a.Root)
		if err != nil {
			t.Fatalf("app.Discover() error = %v", err)
		}
		ch := added(t, withDeskOutlet(t, a), &Auth{Name: "partners", Outlet: app.DefaultOutletName})

		once(t, ch.Skipped, "no environment template (.envrc.template, .env.template, .env.example) to name the partners auth's first administrator in (APP_PARTNERS_ADMINISTRATOR)")
		once(t, ch.Did, partnersSettingDid)
		if exists(a, baseEnvTemplate) {
			t.Errorf("%s was written, and the application had none", baseEnvTemplate)
		}
	})

	t.Run("an auth whose directory gives every role invites nobody, and the command's Auths name it without an Administrator", func(t *testing.T) {
		t.Parallel()

		a := newBase(t, "staff")
		before := map[string]string{}
		for _, rel := range []string{migrateCommandFile} {
			before[rel] = read(t, a, rel)
		}
		ch := added(t, withDeskOutlet(t, a), &Auth{Name: "partners", Methods: []authpkg.Method{{Kind: app.MethodGoogle, Name: "workspace", Authority: AuthorityDirectory}}, Outlet: app.DefaultOutletName})

		for rel, held := range before {
			if got := read(t, a, rel); got != held {
				t.Errorf("%s changed for an auth that invites nobody:\n%s", rel, cmp.Diff(held, got))
			}
		}
		if deploy := read(t, a, deployFile); !strings.Contains(deploy, authsOpen+staffInvitesElement+partnersChecksElement+authsClose) {
			t.Errorf("%s does not name the partners auth, without an Administrator, after the staff auth:\n%s", deployFile, deploy)
		}
		wellFormed(t, a, deployFile)
		once(t, ch.Did, "pkg/deploy/deploy.go: the partners auth joins the Auths of pkg/deploy's Command, so a release checks its roles")
		for rel, never := range map[string]string{baseDataLevel: "PartnersAdministrator", "pkg/config/partners.go": "PartnersAdministrator", baseEnvTemplate: "APP_PARTNERS_ADMINISTRATOR"} {
			if strings.Contains(read(t, a, rel), never) {
				t.Errorf("%s names %s, and the partners auth invites nobody", rel, never)
			}
		}
		if got := append(linesWith(ch.Did, "", []string{"first administrator"}), linesWith(ch.Skipped, "", []string{"first administrator"})...); len(got) != 0 {
			t.Errorf("the change speaks of a first administrator, and the partners auth invites nobody: %q", got)
		}
	})
}

// TestAuth_Apply_administratorNotWritten holds the all or nothing of what impulse add
// auth writes for a first administrator: where the data level or pkg/deploy's Command is
// not as the tool knows it, none of it is written, and the change says which file stopped
// it and what to write by hand.
func TestAuth_Apply_administratorNotWritten(t *testing.T) {
	t.Parallel()

	const handStep = ", so nothing that invites the partners auth's first administrator was written outside its package, and no release invites one. Read the address on the data level (APP_PARTNERS_ADMINISTRATOR, a setting with no secret tag, behind a PartnersAdministrator() accessor) and name the auth with its Administrator in the Auths of pkg/deploy's Command, as impulse new writes them for the auth an application starts with"
	tests := []struct {
		name string
		// directoryRoles starts the application from an auth whose directory gives every
		// role, which holds nothing that invites a first administrator.
		directoryRoles bool
		// level is where the application keeps its data level, where that is not where
		// the base keeps it.
		level   string
		edit    func(t *testing.T, a *app.App)
		wantWhy string
	}{
		{
			name: "the data level reads its environment into no struct of its own",
			edit: func(t *testing.T, a *app.App) {
				t.Helper()
				rewriteOnce(t, a, baseDataLevel, "\tenv *dataConfig\n", "\tenv any\n")
			},
			wantWhy: "pkg/config/data.go: DataConfiguration keeps no environment struct (a field env *T) to read the address into",
		},
		{
			name: "the command's auths are not one list",
			edit: func(t *testing.T, a *app.App) {
				t.Helper()
				rewriteOnce(t, a, deployFile, authsOpen, "\t\tAuths: append([]deployment.Auth[*config.DataConfiguration]{\n")
				rewriteOnce(t, a, deployFile, "\t\t\t},\n"+authsClose, "\t\t\t},\n\t\t}),\n\t\tFeatures:")
			},
			wantWhy: "pkg/deploy/deploy.go declares no deployment.Command[...] literal with an Auths list",
		},
		{
			name: "the deployment package declares the command some other way",
			edit: func(t *testing.T, a *app.App) {
				t.Helper()
				rewriteOnce(t, a, deployFile, "\treturn &deployment.Command[*config.DataConfiguration]{\n", "\treturn &command{\n")
			},
			wantWhy: "pkg/deploy/deploy.go declares no deployment.Command[...] literal with an Auths list",
		},
		{
			name: "no file declares the data level",
			edit: func(t *testing.T, a *app.App) {
				t.Helper()
				rewriteOnce(t, a, baseDataLevel, "type DataConfiguration struct {", "type DataLevel struct {")
			},
			wantWhy: "no file declares a DataConfiguration struct",
		},
		{
			name: "the data level reads its environment into a struct of another file",
			edit: func(t *testing.T, a *app.App) {
				t.Helper()
				rewriteOnce(t, a, baseDataLevel, "\tenv *dataConfig\n", "\tenv *environment\n")
			},
			wantWhy: "pkg/config/data.go declares no struct environment, which its DataConfiguration reads the environment into",
		},
		{
			name:           "no deployment package",
			directoryRoles: true,
			edit: func(t *testing.T, a *app.App) {
				t.Helper()
				if err := os.RemoveAll(a.Abs(deployDir)); err != nil {
					t.Fatalf("os.RemoveAll() error = %v", err)
				}
			},
			wantWhy: "pkg/deploy/deploy.go is not there",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var a *app.App
			if tt.directoryRoles {
				a = directoryRoles(t)
			} else {
				a = newBase(t, "staff")
			}
			tt.edit(t, a)
			before := map[string]string{}
			for _, rel := range []string{deployFile, migrateCommandFile, baseEnvTemplate} {
				if exists(a, rel) {
					before[rel] = read(t, a, rel)
				}
			}
			ch := added(t, withDeskOutlet(t, a), &Auth{Name: "partners", Outlet: app.DefaultOutletName})

			once(t, ch.Skipped, tt.wantWhy+handStep)
			once(t, ch.Skipped, partnersRolesLeft)
			for rel, held := range before {
				if got := read(t, a, rel); got != held {
					t.Errorf("%s changed, and nothing that invites the auth's first administrator was to be written:\n%s", rel, cmp.Diff(held, got))
				}
			}
			level := baseDataLevel
			if tt.level != "" {
				level = tt.level
			}
			for _, rel := range []string{level, path.Join(path.Dir(level), "partners.go")} {
				if exists(a, rel) && strings.Contains(read(t, a, rel), "PartnersAdministrator") {
					t.Errorf("%s reads the address, and nothing that invites the auth's first administrator was to be written", rel)
				}
			}
			if got := linesWith(ch.Did, "", []string{"first administrator"}); len(got) != 0 {
				t.Errorf("the change says it wrote for a first administrator, and it was to write nothing: %q", got)
			}
			if got := linesWith(ch.Skipped, migrateTest, nil); len(got) != 0 {
				t.Errorf("the change says the migrate command's test no longer holds, and no release invites the auth's first administrator: %q", got)
			}
		})
	}
}
