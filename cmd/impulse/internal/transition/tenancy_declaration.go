package transition

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/ettle/strcase"
	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/app"
)

// The tenant declaration: who may enter a tenant, kept on the tenant record as the
// directory its people sign in through (a child record, one row at most for a tenant,
// and a directory in one tenant's row only) and whether it is the only way in (a
// column on the record). The
// sign-in rule reads it in the sign-in's transaction through the generated reader, and
// every instance's roster keeps a copy that filters a session's tenant list.
const (
	declarationsAccessor = "TenantDeclarations"
	// directoriesAccessor is the Settings field the directory reader travels under.
	directoriesAccessor = "TenantDirectories"
	// makerAccessor is the Settings field the maker of an invited tenant travels under,
	// on the auth whose people a tenant is made through.
	makerAccessor      = "TenantMaker"
	signinImportPath   = "github.com/impulseframework/impulse/session/signin"
	identityImportPath = "github.com/impulseframework/impulse/identity"
	spannerImportName  = "cloudspanner"
)

// DirectoryRecord is the directories record's struct name: the tenant record's with
// Directory, so Tenant's is TenantDirectory.
func (tn Tenancy) DirectoryRecord() string { return tn.Record() + "Directory" }

// DirectoryTable is the directories table: the directories record's plural.
func (tn Tenancy) DirectoryTable() string { return tn.Record() + "Directories" }

// DirectorySegment is the directories record's route under the tenant segment.
func (tn Tenancy) DirectorySegment() string { return strcase.ToKebab(tn.DirectoryTable()) }

// DeclarationReader is the generated reader's constructor in the handlers package:
// New<Record>DeclarationReader.
func (tn Tenancy) DeclarationReader() string { return "New" + tn.Record() + "DeclarationReader" }

// DirectoryReader is the generated directory reader's constructor in the handlers
// package: New<Record>DirectoryReader, the reader of every tenant's declaration of one
// directory with its default seat, which the auth's directory admission decides with.
func (tn Tenancy) DirectoryReader() string { return "New" + tn.Record() + "DirectoryReader" }

// Maker is the generated maker's constructor in the handlers package: New<Record>Maker,
// what makes a tenant from an accepted invitation over the record's own create patch.
// Nobody creates a tenant directly, so the auth whose people a tenant is made through
// is handed it in its Settings and refuses to start without it.
func (tn Tenancy) Maker() string {
	return "New" + tn.Record() + "Maker"
}

// writeDirectoryRecord adds the directories record beside the tenant record.
func (tn Tenancy) writeDirectoryRecord(a *app.App, resourceDir string, ch *Change) error {
	rel := path.Join(resourceDir, strcase.ToSnake(tn.DirectoryTable())+".go")
	if _, err := os.Stat(a.Abs(rel)); err == nil {
		ch.skipf("%s already exists, so the %s resource struct was not written; make sure it is a @resource annotated @permissionScope(domain) and @tenantDirectory, with a bare @domain column, a @directoryMethod column, a @directoryConnection column and a nullable @directoryDefaultSeat column", rel, tn.DirectoryRecord())

		return nil
	}
	pkg := packageNameOf(a, resourceDir)
	src := fmt.Sprintf(`package %[1]s

import (
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/resource"
)

type (
	// %[2]s is a tenant's directory (@tenantDirectory): the organization its people
	// sign in through, as the sign-in method the directory is reached through (google,
	// azure or workos, as the session library spells them) and the connection the
	// method's identities carry, which is what the session's first auth event records:
	// a Google Workspace by its domain or by the name the registration gives it, a
	// Microsoft Entra tenant by its tenant id. A tenant has one directory and a
	// directory belongs to one tenant: the table's two unique indexes hold both, and
	// the generated write paths refuse first, each with a sentence the person can act
	// on.
	//
	// Nobody types a directory in. The row is written from a sign-in through the
	// directory: the tenant's administrator, signed in through their organization's
	// directory, makes it the tenant's on the Sign-in page with the tenant's own
	// method Take%[3]sDirectory, under its Execute grant, after a statement that they
	// are authorized to act on behalf of the organization, under which they type a
	// phrase; the record's own create is refused. The method takes nothing from the
	// request; the server reads the method and the connection from the session, and
	// refuses a session that came by password or with a personal account (a Google
	// account outside every Workspace, a Microsoft personal account), which is no
	// organization's directory. The administrator removes the directory under the
	// Delete grant, which is refused while the tenant is directory only; the roles it
	// gave stand, and the directory is free for another tenant. The change events are
	// the audit.
	//
	// DefaultSeat is the role the tenant gives a person who signs in through the
	// directory and holds nothing in the tenant, at every sign-in: whether their
	// account is new, stood before, or was tied to the directory before the tenant
	// took it, and whatever they hold in other tenants; or NULL, and the tenant
	// admits the directory's people by invitation only (a stranger is refused with
	// no account, and an invitation is the way in). A person an administrator
	// removes from the tenant is given the role again the next time they sign in
	// through the directory: disabling their account keeps one person out while
	// the tenant is open, and making the tenant invite only keeps everyone out who
	// is not invited. The record shows it and its own update never writes it: the
	// tenant's own methods name it and clear it.
	//
	// AsksSecondFactor says the tenant's administrator has said the directory asks its
	// people for a second factor of its own. A person who signs in through the directory
	// is then not asked for the mailed code, in this tenant and in every tenant that gave
	// them a role; a super administrator, and anyone who signs in with a password, are
	// asked as before. It is the tenant's word and nothing checks it. The record shows it
	// and its own update never writes it: the tenant's own methods say it and take it
	// back.
	//
	// The tenancy column is on the row itself (the bare @domain binding), as the
	// directories record requires: a directory is the tenant's own declaration, stamped
	// from the request's tenant on create, never written by the wire.
	//
	// @resource
	// @permissionScope(domain)
	// @tenantDirectory
	// @order(Method asc, Connection asc)
	%[2]s struct {
		ID impulse.UUID `+"`spanner:\"Id\"`"+`
		// @domain
		%[3]sID impulse.UUID `+"`spanner:\"%[3]sId\"`"+`
		// @directoryMethod
		Method string `+"`spanner:\"Method\"`"+`
		// @directoryConnection
		Connection string `+"`spanner:\"Connection\"`"+`
		// @directoryDefaultSeat
		DefaultSeat *string `+"`spanner:\"DefaultSeat\"`"+`
		// @directorySecondFactor
		AsksSecondFactor bool `+"`spanner:\"AsksSecondFactor\"`"+`
	}
)

// Config enables change tracking: %[2]s mutations write DataChangeEvents rows in
// the same transaction, the audit of every directory set or removed.
func (%[2]s) Config() resource.Config {
	return %[4]s
}
`, pkg, tn.DirectoryRecord(), tn.Record(), trackingConfig(a, resourceDir))
	if err := writeNew(a, rel, src); err != nil {
		return err
	}
	ch.didf("%s: the %s resource struct, a tenant's directory, set from a sign-in and never typed, tenant-scoped under /%s/{%sID}/%s", rel, tn.DirectoryRecord(), tn.Segment(), strcase.ToCamel(tn.Record()), tn.DirectorySegment())

	return nil
}

// trackingConfig is the expression of a resource config with change tracking on: the
// package's own defaultConfig with tracking set when the package declares one (the
// skeletons do), a literal otherwise.
func trackingConfig(a *app.App, resourceDir string) string {
	entries, err := os.ReadDir(a.Abs(resourceDir))
	if err != nil {
		return "resource.Config{TrackChanges: true}"
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		src, err := os.ReadFile(a.Abs(path.Join(resourceDir, e.Name())))
		if err != nil {
			continue
		}
		if strings.Contains(string(src), "func defaultConfig() resource.Config") {
			return "defaultConfig().SetTrackChanges(true)"
		}
	}

	return "resource.Config{TrackChanges: true}"
}

// editAuths hands every auth the generated reader at the data level: the settings
// literal passes the reader in, and the auth a tenant is made through (makesTenants) is
// handed the generated maker too, over the roster the data level built ahead of it
// (early). Where no tenant has a directory (NoDirectories) the reader is the one that
// reads whether each tenant is disabled and nothing else, and no auth is handed a
// directory reader. The auth's package is left as it is: its Settings carry the readers
// and the maker already, and its generated opening sets the sign-in rule, the
// password-disabled check and the directory admission, and hands the maker to the
// identity client, from the generate program's declarations, once go generate has run.
// An auth that opens itself is told what to write by hand.
func (tn Tenancy) editAuths(a *app.App, site *app.Site, g *app.Generator, early *earlyRoster, ch *Change) error {
	if len(a.AuthPackages) == 0 {
		ch.skipf("no auth package constructs a session.Auth, so no sign-in rule was set; where one is, set signin.TenantPolicy(resource.SignInRoles(<engine>.UserManager()), <handlers>.%[1]s()) on the session with SetSignInPolicy before the first request, so a sign-in is admitted by what the person's tenants declare, and set signin.PasswordsDisabledByTenants(<engine>.UserManager(), resource.OutsideSignIn(<the Spanner client>, <handlers>.%[1]s())) on it with SetPasswordDisabledCheck, which the account page's Password line follows", tn.DeclarationReader())

		return nil
	}
	for i := range a.AuthPackages {
		pkg := &a.AuthPackages[i]
		var auth *app.Auth
		for j := range a.Auths {
			if path.Dir(a.Auths[j].File) == pkg.Dir {
				auth = &a.Auths[j]

				break
			}
		}
		if auth == nil {
			ch.skipf("%s: the %s auth constructs no session.NewAuth the scan reads, so no sign-in rule was set on it; set signin.TenantPolicy over the generated reader on its session with SetSignInPolicy, and signin.PasswordsDisabledByTenants over the same reader (through resource.OutsideSignIn) with SetPasswordDisabledCheck, which the account page's Password line follows", pkg.Dir, pkg.Name)

			continue
		}
		// The record is written with no @outlet, so the default outlet serves it: the auth
		// bound there is the one whose people create a tenant of their own, and the one a
		// tenant is made through when staff invite one person.
		serves := servesRecord(site, pkg)
		handlers := packageNameOf(a, g.HandlersDir())
		tn.reportAuth(auth, pkg, serves, handlers, ch)
		if err := tn.editSettings(a, g, auth, pkg, serves && setsAdmission(a, auth), early, ch); err != nil {
			return err
		}
	}

	return nil
}

// directoryAuthority reports an auth with a registration whose directory writes the
// roles: the directory is the authority for everyone the auth holds, so the auth sets
// no directory admission (its strangers are provisioned with the roles the directory
// names).
func directoryAuthority(auth *app.Auth) bool {
	for i := range auth.Methods {
		if auth.Methods[i].Authority == app.AuthorityDirectory {
			return true
		}
	}

	return false
}

// oneTenantOption is the identity package's option that says a person belongs to one
// tenant, as an auth's New passes it.
const oneTenantOption = "identity.WithOneTenantPerPerson()"

// declareOneTenant says a person belongs to one tenant on every auth whose roles the
// application assigns: the options the auth hands its identity client (clientOptions,
// which New hands the generated opening) gain the identity package's option, on the
// file's syntax tree, which every way a person comes to hold a role in a tenant is then
// held to (a role given by hand and an invitation sent or accepted are refused; a
// directory's default role moves the person from the other tenant). An auth whose
// directory writes the roles gives none of its own, so it is left as it is; an auth that
// opens itself, or whose options are not written as the tool writes them, is recorded as
// the agent's.
func (tn Tenancy) declareOneTenant(a *app.App, ch *Change) error {
	const rule = "a role in a second tenant is refused however it would be given, and the application's own people, who hold a role for the whole application or in every tenant, are outside the rule"
	held := 0
	for i := range a.AuthPackages {
		pkg := &a.AuthPackages[i]
		var auth *app.Auth
		for j := range a.Auths {
			if path.Dir(a.Auths[j].File) == pkg.Dir {
				auth = &a.Auths[j]

				break
			}
		}
		if auth == nil || directoryAuthority(auth) {
			continue
		}
		held++
		if auth.Opening == "" {
			ch.skipf("%s: New opens the %s auth itself (it calls no generated opening), so one tenant per person was not declared on it; pass %s among the options of its identity client: %s", auth.File, pkg.Name, oneTenantOption, rule)

			continue
		}
		rel, done, err := addClientOption(a, pkg, oneTenantOption)
		if err != nil {
			return err
		}
		if !done {
			ch.skipf("%s: the %s auth declares no %s answering its identity client's options as the tool writes it (a function whose one return is a []identity.Option literal or nil), so one tenant per person was not declared on it; add %s to the options New hands its generated opening as Client: %s", pkg.Dir, pkg.Name, clientOptionsFunc, oneTenantOption, rule)

			continue
		}
		ch.didf("%s: the %s auth's identity client is built with %s (%s, which New hands its generated opening), so a person belongs to one tenant: %s", rel, pkg.Name, oneTenantOption, clientOptionsFunc, rule)
	}
	if held == 0 {
		ch.skipf("no auth whose roles the application assigns constructs a session.Auth the scan reads, so one tenant per person was declared nowhere; where an auth builds its identity client, pass %s among its options: %s", oneTenantOption, rule)
	}

	return nil
}

// servesRecord reports the auth the default outlet binds: the tenant record is written
// with no @outlet, so that outlet serves it.
func servesRecord(site *app.Site, pkg *app.AuthPackage) bool {
	return site.Default.Auth != nil && site.Default.Auth.ImportPath == pkg.Path
}

// makerAuth is the auth a tenant is made through, nil when the application has none: the
// one whose session outlets serve the tenant record, where the application assigns its
// roles and generates its management. Staff of that auth invite one person with a
// tenant's details, and the person's first sign-in makes the tenant, so its generated
// identity client is constructed over the maker.
func (tn Tenancy) makerAuth(a *app.App, site *app.Site) *app.AuthPackage {
	for i := range a.AuthPackages {
		pkg := &a.AuthPackages[i]
		if !servesRecord(site, pkg) {
			continue
		}
		for j := range a.Auths {
			if path.Dir(a.Auths[j].File) == pkg.Dir && setsAdmission(a, &a.Auths[j]) {
				return pkg
			}
		}
	}

	return nil
}

// setsAdmission reports whether the directory admission is set on the auth: its roles
// are the application's (no registration's directory writes them) and its New opens it
// through its generated opening, which builds the identity client the admission's hook
// comes from and sets the admission where the application's tenants take directories.
// An auth that opens itself is judged as setting none.
func setsAdmission(_ *app.App, auth *app.Auth) bool {
	return !directoryAuthority(auth) && auth.Opening != ""
}

// reportAuth says what tenancy means for one auth's package: an auth opened through its
// generated opening is left as it is, its Settings carrying the readers and the maker
// already and the opening setting the rule from the generate program's declarations once
// go generate has run; an auth that opens itself is told what to write by hand. serves
// marks the auth whose session outlets serve the tenant record, and handlers is the
// package the generated readers and maker are qualified by.
func (tn Tenancy) reportAuth(auth *app.Auth, pkg *app.AuthPackage, serves bool, handlers string, ch *Change) {
	admission := !directoryAuthority(auth) && !tn.NoDirectories
	makes := serves && !directoryAuthority(auth)
	if auth.Opening != "" {
		sets := "the sign-in rule (signin.TenantPolicy over the declaration reader its Settings carry) with the password-disabled check beside it"
		if admission {
			sets += " and the directory admission over the directory reader"
		}
		if makes {
			sets += ", admits a person who holds no tenant yet (signin.AdmitWithoutTenant), and hands what makes a tenant from an accepted invitation to the identity client"
		}
		ch.didf("%s: the %s auth's package is left as it is: its generated opening (%s.Open) sets %s, from the generate program's declarations, once go generate has run", pkg.Dir, pkg.Name, path.Base(auth.Opening), sets)

		return
	}
	session := auth.Var
	if session == "" {
		session = "authSession"
	}
	readers := fmt.Sprintf("a %s signin.DeclarationReader field (%s.%s), refused when nil", declarationsAccessor, handlers, tn.DeclarationReader())
	if admission {
		readers += fmt.Sprintf(", a %s signin.DirectoryReader field (%s.%s), refused when nil, with %s.SetDirectoryAdmission(settings.%s, identityClient.DirectorySeated())", directoriesAccessor, handlers, tn.DirectoryReader(), session, directoriesAccessor)
	}
	without := ""
	if makes {
		without = ", signin.AdmitWithoutTenant()"
		readers += fmt.Sprintf(", and a %s identity.TenantMaker field (%s.%s), refused when nil and passed to the identity client as its third argument", makerAccessor, handlers, tn.Maker())
	}
	ch.skipf("%s: New opens the %s auth itself (it calls no generated opening, <name>identity.Open), so its package was left as it is; give its Settings %s, and set the sign-in rule on its session before the first request: %s.SetSignInPolicy(signin.TenantPolicy(resource.SignInRoles(accessClient.UserManager()), settings.%s%s)) and %s.SetPasswordDisabledCheck(signin.PasswordsDisabledByTenants(accessClient.UserManager(), resource.OutsideSignIn(db, settings.%s)))", auth.File, pkg.Name, readers, session, declarationsAccessor, without, session, declarationsAccessor)
}

// clientOptionsFunc is the function of an auth package that answers the options New
// hands its identity client through the generated opening (Client).
const clientOptionsFunc = "clientOptions"

// addClientOption adds an option to the ones an auth hands its identity client, on the
// syntax tree of the file that declares clientOptions: the one return's []identity.Option
// literal gains it, or a nil the function returns becomes a literal holding it. It answers
// the file, and false where the package declares no such function, or the option is there
// already.
func addClientOption(a *app.App, pkg *app.AuthPackage, option string) (rel string, done bool, err error) {
	entries, err := os.ReadDir(a.Abs(pkg.Dir))
	if err != nil {
		return "", false, errors.Wrap(err, "os.ReadDir()")
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		rel = path.Join(pkg.Dir, e.Name())
		src, mode, err := readFile(a, rel)
		if err != nil {
			return "", false, err
		}
		edited, found, err := withClientOption(rel, src, option)
		if err != nil {
			return "", false, err
		}
		if !found {
			continue
		}
		if bytes.Equal(edited, src) {
			return rel, false, nil
		}
		if edited, err = app.AddImport(rel, edited, identityImportPath); err != nil {
			return "", false, err
		}
		if err := os.WriteFile(a.Abs(rel), edited, mode); err != nil {
			return "", false, errors.Wrap(err, "os.WriteFile()")
		}

		return rel, true, nil
	}

	return "", false, nil
}

// withClientOption is one file with the option added to clientOptions' return, found
// on the file's syntax tree; found is false where the file declares no such function
// written as the tool writes it, and the source comes back as it was where the option is
// there already.
func withClientOption(rel string, src []byte, option string) (out []byte, found bool, err error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, rel, src, parser.ParseComments)
	if err != nil {
		return nil, false, errors.Wrap(err, "parser.ParseFile()")
	}
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Name.Name != clientOptionsFunc || fn.Body == nil || len(fn.Body.List) == 0 {
			continue
		}
		ret, ok := fn.Body.List[len(fn.Body.List)-1].(*ast.ReturnStmt)
		if !ok || len(ret.Results) != 1 {
			return src, false, nil
		}
		offset := func(p token.Pos) int { return fset.Position(p).Offset }
		switch result := ret.Results[0].(type) {
		case *ast.Ident:
			if result.Name != "nil" {
				return src, false, nil
			}
			out = slices.Concat(src[:offset(result.Pos())], []byte("[]identity.Option{"+option+"}"), src[offset(result.End()):])
		case *ast.CompositeLit:
			for _, elt := range result.Elts {
				if string(src[offset(elt.Pos()):offset(elt.End())]) == option {
					return src, true, nil
				}
			}
			at := offset(result.Rbrace)
			sep := ", "
			if len(result.Elts) == 0 {
				sep = ""
			}
			out = slices.Concat(src[:at], []byte(sep+option), src[at:])
		default:
			return src, false, nil
		}
		formatted, err := format.Source(out)
		if err != nil {
			return nil, false, errors.Wrap(err, "format.Source()")
		}

		return formatted, true, nil
	}

	return src, false, nil
}

// andList joins the parts of a sentence's list: "a", "a and b", "a, b and c".
func andList(parts []string) string {
	if len(parts) < 2 {
		return strings.Join(parts, "")
	}

	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

// editSettings passes the generated readers in the data level's settings literal of
// the auth: the declaration reader, and, where a tenant can have a directory, the
// directory reader on an auth whose roles the application assigns. The auth a tenant is made through (makes) is passed the
// generated maker too, over the roster the level built ahead of it (early); where the
// level builds the roster after its auths, or builds the auth's settings in a shape the
// tool does not read, handing the maker in is recorded as the agent's.
func (tn Tenancy) editSettings(a *app.App, g *app.Generator, auth *app.Auth, pkg *app.AuthPackage, makes bool, early *earlyRoster, ch *Change) error {
	handlersPath := a.GoMod.Module.Mod.Path + "/" + g.HandlersDir()
	handlersPkg := packageNameOf(a, g.HandlersDir())
	reader := handlersPkg + "." + tn.DeclarationReader() + "()"
	directoryReader := handlersPkg + "." + tn.DirectoryReader() + "()"
	maker := handlersPkg + "." + tn.Maker()
	// unmade records the maker as the agent's wherever this edit does not hand it in.
	unmade := func() {
		if makes {
			ch.skipf("the %[1]s auth is not handed what makes a %[2]s from an accepted invitation, and refuses to start without it (%[1]s.Settings.%[3]s is nil): a %[2]s is made through this auth, by the first sign-in of a person its staff invited, so build the roster before the auth where the data level is opened (%[4]s.New%[5]sRoster(<the client>, resource.WithTenantSignals(<the live service>)), which %[6]s then only starts) and pass %[7]s(<the roster>, <the live service>) in the auth's Settings", pkg.Name, tn.oneLower(), makerAccessor, handlersPkg, tn.Record(), rosterStart, maker)
		}
	}
	rel, src, mode, err := findDeclaringFile(a, "DataConfiguration")
	if err != nil {
		return err
	}
	if rel == "" {
		ch.skipf("no file declares a DataConfiguration struct, so the %s auth is not handed the declaration reader; pass %s in its Settings (%s) where it is built", pkg.Name, reader, declarationsAccessor)
		unmade()

		return nil
	}
	structName := ""
	if env := envVarRE.FindSubmatch(src); env != nil {
		structName = string(env[1])
	}
	place := settingsPlace(rel, src, structName, pkg.Name)
	edited, err := place.add(src, declarationsAccessor+": "+reader)
	switch {
	case errors.Is(err, app.ErrNoAnchor):
		ch.skipf("%s: no %sSettings method and no %s.Settings{...} literal in NewDataConfiguration, so the %s auth is not handed the declaration reader; pass %s in its Settings (%s) where it is built", rel, pkg.Name, pkg.Name, pkg.Name, reader, declarationsAccessor)
		unmade()

		return nil
	case err != nil:
		return err
	}
	passed := []string{"the declaration reader (" + reader + ")"}
	if setsAdmission(a, auth) && !tn.NoDirectories {
		if edited, err = place.add(edited, directoriesAccessor+": "+directoryReader); err != nil {
			return err
		}
		passed = append(passed, "the directory reader ("+directoryReader+")")
	}
	if makes {
		withMaker, made, err := passMaker(rel, edited, place, pkg.Path, maker, early)
		if err != nil {
			return err
		}
		if made == "" {
			unmade()
		} else {
			edited = withMaker
			passed = append(passed, "what makes a tenant from an accepted invitation ("+made+", over the roster built ahead of the auth)")
		}
	}
	if edited, err = app.AddImport(rel, edited, handlersPath); err != nil {
		return err
	}
	if err := os.WriteFile(a.Abs(rel), edited, mode); err != nil {
		return errors.Wrap(err, "os.WriteFile()")
	}
	ch.didf("%s: %s passes %s to the %s auth", rel, place.name, andList(passed), pkg.Name)

	return nil
}

// passMaker hands the auth a tenant is made through the generated maker in its settings
// on the data level, constructed over the roster the level built ahead of the auth and
// its live service (early). Where the settings literal stands inline in
// NewDataConfiguration the element is the maker's construction; where a settings
// function builds it, the function gains a parameter the auth's construction passes the
// maker through, as the skeletons' data level has it, both found on the file's syntax
// tree. made is the construction as written, empty where nothing was changed: the level
// builds the roster after its auths, or the settings function or the auth's construction
// is not in the skeleton's form.
func passMaker(rel string, src []byte, place literalPlace, authPath, maker string, early *earlyRoster) (edited []byte, made string, err error) {
	if early == nil {
		return src, "", nil
	}
	made = maker + "(" + early.roster + ", " + early.live + ")"
	if place.method == "" {
		if edited, err = place.add(src, makerAccessor+": "+made); err != nil {
			return nil, "", err
		}

		return edited, made, nil
	}
	edits, err := makerEdits(rel, src, place.method, authPath, made)
	if err != nil {
		return nil, "", err
	}
	if edits == nil {
		return src, "", nil
	}
	if edited, err = applyEdits(rel, src, edits); err != nil {
		return nil, "", err
	}
	if edited, err = place.add(edited, makerAccessor+": tenants"); err != nil {
		return nil, "", err
	}
	if edited, err = app.AddImport(rel, edited, identityImportPath); err != nil {
		return nil, "", err
	}

	return edited, made, nil
}

// makerEdits finds, on the file's syntax tree, where the maker is passed through the
// auth's settings function: the one method of the name whose one result is
// *<auth>.Settings gains the parameter tenants as its last, and the settings call inside
// every call of <auth>.New gains the maker's construction (made) as its last argument.
// It answers nil where the file does not import the auth's package, declares no such
// method or more than one, or makes no such call.
func makerEdits(rel string, src []byte, method, authPath, made string) ([]treeEdit, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, rel, src, parser.ParseComments)
	if err != nil {
		return nil, errors.Wrapf(err, "parser.ParseFile(): %s", rel)
	}
	auth := importedAs(file, authPath)
	if auth == "" {
		return nil, nil
	}
	var declared []*ast.FuncDecl
	for _, decl := range file.Decls {
		if fd, ok := decl.(*ast.FuncDecl); ok && fd.Recv != nil && fd.Name.Name == method && returnsSettings(fd, auth) {
			declared = append(declared, fd)
		}
	}
	if len(declared) != 1 {
		return nil, nil
	}
	params := declared[0].Type.Params
	var lastParam ast.Node
	if n := len(params.List); n > 0 {
		if _, variadic := params.List[n-1].Type.(*ast.Ellipsis); variadic {
			return nil, nil
		}
		lastParam = params.List[n-1]
	}
	edits := []treeEdit{appendedToList(fset, lastParam, params.Closing, "tenants identity.TenantMaker")}
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || !isSelector(call.Fun, auth, "New") {
			return true
		}
		for _, arg := range call.Args {
			inner, ok := arg.(*ast.CallExpr)
			if !ok || inner.Ellipsis.IsValid() {
				continue
			}
			if sel, ok := inner.Fun.(*ast.SelectorExpr); !ok || sel.Sel.Name != method {
				continue
			}
			var lastArg ast.Node
			if n := len(inner.Args); n > 0 {
				lastArg = inner.Args[n-1]
			}
			edits = append(edits, appendedToList(fset, lastArg, inner.Rparen, made))
		}

		return true
	})
	if len(edits) == 1 {
		return nil, nil
	}

	return edits, nil
}

// appendedToList is the edit that adds an item as the last of a parameter or
// argument list, given the list's last item (nil where it is empty) and its closing
// parenthesis: at the parenthesis where the list is empty, after the last item with a
// comma otherwise, on a line of its own where the list is wrapped over lines (its last
// item then carries a comma of its own, which stays).
func appendedToList(fset *token.FileSet, last ast.Node, closing token.Pos, item string) treeEdit {
	if last == nil {
		return inserted(fset.Position(closing).Offset, item)
	}
	end := fset.Position(last.End())
	if fset.Position(closing).Line > end.Line {
		return inserted(end.Offset, ",\n"+item)
	}

	return inserted(end.Offset, ", "+item)
}

// returnsSettings reports a function whose one result is *<auth>.Settings, auth being the
// name the file imports the auth's package by.
func returnsSettings(fd *ast.FuncDecl, auth string) bool {
	results := fd.Type.Results
	if results == nil || len(results.List) != 1 || len(results.List[0].Names) > 1 {
		return false
	}
	star, ok := results.List[0].Type.(*ast.StarExpr)

	return ok && isSelector(star.X, auth, "Settings")
}
