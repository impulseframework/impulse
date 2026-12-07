package transition

import (
	"bytes"
	"fmt"
	"os"
	"path"
	"strings"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/authpkg"
)

// administratorPlan is what invites one auth's first administrator outside the auth's
// own package, ready to write: each file as it will stand, what the change did in it and
// what it leaves the author.
type administratorPlan struct {
	// level is the file that declares the data level, which the address is read on.
	level string
	files []rewritten
	did   []string
	left  []string
}

// file takes one file into the plan as it will stand.
func (p *administratorPlan) file(rel string, data []byte, mode os.FileMode) {
	p.files = append(p.files, rewritten{rel: rel, data: data, mode: mode})
}

// password reports an auth one of whose methods is the password method.
func (au Auth) password() bool {
	for _, m := range au.methods() {
		if m.Kind == app.MethodPassword {
			return true
		}
	}

	return false
}

// inviteAdministrator writes what invites the new auth's first administrator outside the
// auth's own package, as impulse new writes it for the auth an application starts with:
// the address on the data level with its accessor, the auth with its Administrator in the
// Auths of pkg/deploy's Command, which a release invites after its role check and the
// migrate command's -reinvite-administrator takes the name of, and the variable in the
// environment template. It is all written or none of it: where the data level or the
// deployment package is not as the tool knows it, the change says which and what to
// write by hand. The roles the invitation gives stay the author's,
// with the role file.
func (au Auth) inviteAdministrator(a *app.App, src *authSource, ch *Change) error {
	plan := &administratorPlan{}
	steps := []func(*app.App, *authSource, *administratorPlan) (string, error){au.administratorSetting, au.administratorDeployment}
	for _, step := range steps {
		why, err := step(a, src, plan)
		if err != nil {
			return err
		}
		if why != "" {
			ch.skipf("%s, so nothing that invites the %s auth's first administrator was written outside its package, and no release invites one. Read the address on the data level (%s, a setting with no secret tag, behind a %sAdministrator() accessor) and name the auth with its Administrator in the Auths of pkg/deploy's Command, as impulse new writes them for the auth an application starts with", why, au.Name, authpkg.AdministratorVariable(au.Name), au.Pascal())

			return nil
		}
	}
	for i := range plan.files {
		f := &plan.files[i]
		if err := os.WriteFile(a.Abs(f.rel), f.data, f.mode); err != nil {
			return errors.Wrap(err, "os.WriteFile()")
		}
	}
	ch.Did = append(ch.Did, plan.did...)
	if err := au.administratorEnv(a, src, ch); err != nil {
		return err
	}
	ch.Skipped = append(ch.Skipped, plan.left...)
	if exists(a, migrateTest) {
		held, err := au.holdMigrateTest(a, src)
		if err != nil {
			return err
		}
		if held != "" {
			ch.didf("%s", held)

			return nil
		}
		ch.skipf("%[1]s: a release now invites the %[2]s auth's first administrator, and refuses while nobody of the auth holds the Super Administrator role and %[3]s names no address. Give the cases that run a release the address or a holder of the role, take out a case that says nobody is invited, and prove the auth's invitation as the base's test of the command proves its own", migrateTest, au.Name, authpkg.AdministratorVariable(au.Name))
	}

	return nil
}

// administratorSetting plans the address of the auth's first administrator on the data
// level: a field of the struct the level reads its environment into, under the auth's
// variable, and an accessor on DataConfiguration in the file the auth's accessor went
// to. Where a start whose directory gives every role took what the level's comment on
// its mail sender says of an invitation, the sentence goes back.
func (au Auth) administratorSetting(a *app.App, _ *authSource, plan *administratorPlan) (why string, err error) {
	rel, data, mode, err := findDeclaringFile(a, "DataConfiguration")
	if err != nil {
		return "", err
	}
	if rel == "" {
		return "no file declares a DataConfiguration struct", nil
	}
	env := environmentStruct(rel, data)
	if env == "" {
		return rel + ": DataConfiguration keeps no environment struct (a field env *T) to read the address into", nil
	}
	edited, err := app.AddStructField(rel, data, env, au.administratorField())
	if errors.Is(err, app.ErrNoAnchor) {
		return fmt.Sprintf("%s declares no struct %s, which its DataConfiguration reads the environment into", rel, env), nil
	}
	if err != nil {
		return "", err
	}
	said := ""
	if rel == baseDataLevel {
		// A start whose directory gives every role took the sentence out with the rest;
		// a level that does not stand as that start left it keeps its comment as it is.
		rendering, err := baseRendering(baseDataLevel, modulePath(a), au.Name)
		if err != nil {
			return "", err
		}
		if restored, err := withPieces(edited, rendering, []piece{dataLevelDocPiece}); err == nil {
			edited = restored
			said = "; the comment on openMailSender says again that the log is no mailbox to invite a first administrator through, so the mailbox comes before the first release"
		}
	}
	// The file the auth's own accessor went to, which the command wrote beside the level
	// when it constructed the auth there.
	accessors := path.Join(path.Dir(rel), au.Name+".go")
	held, accessorsMode, err := readFile(a, accessors)
	if err != nil {
		return "", err
	}
	accessor := fmt.Sprintf(`
// %[1]sAdministrator returns the email address of the %[2]s auth's first administrator,
// which the placement names and the migrate command has the invitation mailed to; empty
// where the deployment names none.
func (c *DataConfiguration) %[1]sAdministrator() string {
	return c.env.%[1]sAdministrator
}
`, au.Pascal(), au.Name)
	plan.level = rel
	plan.file(rel, edited, mode)
	plan.file(accessors, append(held, accessor...), accessorsMode)
	plan.did = append(plan.did, fmt.Sprintf("%s: %s reads the address of the %s auth's first administrator from %s, a setting with no secret tag%s; %s: its accessor %sAdministrator()", rel, env, au.Name, authpkg.AdministratorVariable(au.Name), said, accessors, au.Pascal()))

	return "", nil
}

// administratorField is the field the data level's environment struct reads the address
// of the auth's first administrator into, set apart from the field before it, with its
// comment: what app.AddStructField takes.
func (au Auth) administratorField() string {
	signsIn := "and the person\n// signs in from its link. It is an address, not a secret, and no password is\n// generated for the person. Unset in development, where no release runs and nobody\n// is invited."
	if !au.password() {
		signsIn = "and the person's\n// sign-in through the directory from its link accepts it and is given the roles; the\n// address the directory gives must be the invited one. Unset in development, where no\n// release runs and nobody is invited."
	}

	return fmt.Sprintf("\n// %[1]sAdministrator is the email address of the %[2]s auth's first administrator\n// (%[2]s.AdministratorVariable), which the placement names for each environment:\n// while nobody of the auth holds the Super Administrator role the migrate command\n// has an invitation mailed there (%[2]s.Auth.InviteAdministrator), %[3]s\n%[1]sAdministrator string `env:%[4]q`", au.Pascal(), au.Name, signsIn, authpkg.AdministratorVariable(au.Name))
}

// administratorDeployment plans the auth among the auths a release invites the first
// administrator of: an element of the Auths of the Command pkg/deploy declares, with its
// Administrator, added on the file's syntax tree (deployAuth).
func (au Auth) administratorDeployment(a *app.App, src *authSource, plan *administratorPlan) (why string, err error) {
	edited, mode, why, err := au.deployAuth(a, src, true)
	if err != nil || why != "" {
		return why, err
	}
	plan.file(deployFile, edited, mode)
	plan.did = append(plan.did, fmt.Sprintf("%s: the %s auth joins the Auths of pkg/deploy's Command with its Administrator, so a release checks its roles and invites its first administrator after the others', and the migrate command's -reinvite-administrator takes its name", deployFile, au.Name))

	return "", nil
}

// deployAuth is pkg/deploy's file with the auth named in the Auths of the Command it
// declares, so a release checks the auth's roles, and with its Administrator where it
// invites a first administrator: an element added on the file's syntax tree, after the
// others, with the auth's package and the access library imported where the file does
// not import them. Where the file is not there or declares no such Command, it answers
// no file and says which and why.
func (au Auth) deployAuth(a *app.App, src *authSource, invites bool) (edited []byte, mode os.FileMode, why string, err error) {
	if !exists(a, deployFile) {
		return nil, 0, deployFile + " is not there", nil
	}
	data, mode, err := readFile(a, deployFile)
	if err != nil {
		return nil, 0, "", err
	}
	command, err := parseCommandSource(deployFile, data)
	if err != nil {
		return nil, 0, "", err
	}
	dataType := command.dataType()
	if command.authsList() == nil || dataType == "" {
		return nil, 0, deployFile + " declares no deployment.Command[...] literal with an Auths list", nil
	}
	accessName := importedAs(command.file, "github.com/impulseframework/impulse/access")
	if accessName == "" {
		accessName = "access"
	}
	element := fmt.Sprintf("{\nName: %[1]s.Name,\nEngine: func(data %[3]s) *%[4]s.Client {\nreturn data.%[2]s().Access()\n},", au.Name, au.Pascal(), dataType, accessName)
	if invites {
		element += fmt.Sprintf("\nAdministrator: func(data %[2]s) *%[3]s.Administrator {\nreturn &%[3]s.Administrator{Email: data.%[1]sAdministrator(), Invite: data.%[1]s().InviteAdministrator, Reinvite: data.%[1]s().ReinviteAdministrator}\n},", au.Pascal(), dataType, importedAs(command.file, deploymentImport))
	}
	element += "\n}"
	edited, err = command.addAuthElement(au.Name, element)
	if err != nil {
		return nil, 0, fmt.Sprintf("%s is not as the base writes it (%v)", deployFile, errors.Cause(err)), nil
	}
	if edited, err = app.AddImport(deployFile, edited, path.Join(modulePath(a), src.AuthDir, au.Name)); err != nil {
		return nil, 0, "", err
	}
	if edited, err = app.AddImport(deployFile, edited, "github.com/impulseframework/impulse/access"); err != nil {
		return nil, 0, "", err
	}

	return edited, mode, "", nil
}

// checkRolesOnRelease names an auth that invites no first administrator in the Auths of
// the Command pkg/deploy declares, so a release checks its roles as it checks every other
// auth's.
func (au Auth) checkRolesOnRelease(a *app.App, src *authSource, ch *Change) error {
	edited, mode, why, err := au.deployAuth(a, src, false)
	if err != nil {
		return err
	}
	if why != "" {
		ch.skipf("%s, so a release does not check the %s auth's roles; name it in the Auths of pkg/deploy's Command (Name: %s.Name and Engine answering data.%s().Access()), as impulse new writes it for the auth an application starts with", why, au.Name, au.Name, au.Pascal())

		return nil
	}
	if err := os.WriteFile(a.Abs(deployFile), edited, mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	ch.didf("%s: the %s auth joins the Auths of pkg/deploy's Command, so a release checks its roles", deployFile, au.Name)

	return nil
}

// administratorEnv names the variable of the auth's first administrator in the
// environment template, unset, with what it is for. A template that names the variable
// already is left as it is.
func (au Auth) administratorEnv(a *app.App, src *authSource, ch *Change) error {
	variable := authpkg.AdministratorVariable(au.Name)
	if a.EnvTemplate == "" {
		ch.skipf("no environment template (.envrc.template, .env.template, .env.example) to name the %s auth's first administrator in (%s)", au.Name, variable)

		return nil
	}
	data, mode, err := readFile(a, a.EnvTemplate)
	if err != nil {
		return err
	}
	if bytes.Contains(data, []byte(variable+"=")) {
		return nil
	}
	block := fmt.Sprintf("# %[1]s is the email address of the %[2]s auth's first administrator\n# (%[3]s, InviteAdministrator): while nobody of the auth holds the Super Administrator\n# role the migrate command has an invitation mailed there, and the person signs in from\n# its link. A deployment names it per environment, with the mailbox (APP_MAIL_MAILBOX),\n# since the link is never written to a log; no release runs in development, so it stays\n# unset here.\n# export %[1]s=\n", variable, au.Name, path.Join(src.AuthDir, au.Name))
	text := strings.TrimRight(string(data), "\n") + "\n" + block
	if err := os.WriteFile(a.Abs(a.EnvTemplate), []byte(text), mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	ch.didf("%s: the %s auth's first administrator's variable (%s), unset: a deployment names the address per environment", a.EnvTemplate, au.Name, variable)

	return nil
}
