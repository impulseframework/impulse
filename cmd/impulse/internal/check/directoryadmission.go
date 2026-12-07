package check

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/go-playground/errors/v5"

	"github.com/impulseframework/impulse/app"
)

// directoryAdmission verifies that an application whose tenant record declares
// directories seats a stranger the way the framework admits them: the directories
// record (@tenantDirectory) carries a column annotated @directoryDefaultSeat, the role a
// person the directory vouches for is seated with when they sign in through it and hold
// nothing in the tenant, at every sign-in, NULL where the tenant admits them by
// invitation only; every auth whose roles the application
// assigns (one registering no method with RoleSync, whose directory would write them)
// sets the directory admission on its session Auth (SetDirectoryAdmission, over the
// generated directory reader; the generated opening sets it for an auth opened through
// it), so a stranger from a declared directory is created seated
// with the row's role or refused with no account; and a role in a role file handed to the
// permission engine grants Execute on the two generated methods that say how a tenant
// admits its directory's people (Open<Record>ToDirectory, which names the role behind
// its warning, and Make<Record>InviteOnly, which clears it), so the tenant's
// administrator makes the choice on the Sign-in page. The record's own update never
// writes the role. The generator holds the record's shape and the session library
// refuses an admission over nothing, but the column, the call and the grants are each
// taken by hand, which nothing compiles against, and this check holds them.
type directoryAdmission struct{}

func (directoryAdmission) Name() string {
	return "directory-admission"
}

func (directoryAdmission) Describe() string {
	return "an application whose tenant record declares directories (@tenantDirectory) has a column annotated @directoryDefaultSeat on the directories record, every auth whose roles the application assigns (one registering no method with RoleSync) calls SetDirectoryAdmission (the generated opening calls it for an auth its New opens through <auth>identity.Open), and a role in a role file handed to the permission engine grants Execute on the methods that open a tenant to its directory and make it invite only (Open<Record>ToDirectory, Make<Record>InviteOnly)"
}

// The directory admission's shape as the application wires it: the method set on the
// session Auth, the Settings field carrying the generated directory reader, the
// reader's constructor around the tenant record, and the permission the two methods
// that say how a tenant admits its directory's people are run under.
const (
	admissionMethod         = "SetDirectoryAdmission"
	directoriesSetting      = "TenantDirectories"
	directoryReaderPrefix   = "New"
	directoryReaderSuffix   = "DirectoryReader"
	admissionPermission     = "Execute"
	directoryDefaultSeatTag = "@directoryDefaultSeat"
	tenantDirectoryTag      = "@tenantDirectory"
)

// admissionMethods are the two generated methods that say how the record admits its
// directory's people, as the generator names them: the one that opens the tenant to
// them with a role, and the one that makes it invite only.
func admissionMethods(record string) []string {
	return []string{"Open" + record + "ToDirectory", "Make" + record + "InviteOnly"}
}

// directoriesOf is one site's directories record with the site declaring it.
type directoriesOf struct {
	site   *app.Site
	record *app.DirectoryRecord
}

func (c directoryAdmission) Run(_ context.Context, env *Env) Result {
	a := env.App
	p := a.Profile()
	if len(p.Sites) == 0 {
		return skip(c.Name(), "no site generator")
	}
	var declared []directoriesOf
	for i := range p.Sites {
		site := &p.Sites[i]
		if site.Directories != nil && !slices.ContainsFunc(declared, func(d directoriesOf) bool { return d.record == site.Directories }) {
			declared = append(declared, directoriesOf{site: site, record: site.Directories})
		}
	}
	if len(declared) == 0 {
		return skip(c.Name(), "no tenant record declares directories")
	}

	var details, records, grants []string
	for _, d := range declared {
		if d.record.DefaultSeatField == "" {
			details = append(details, fmt.Sprintf("%s:%d: %s declares no column annotated %s; the tenant directory record carries a nullable DefaultSeat column (STRING(64), annotated %s; a migration adds it to the directories table), what a person the directory vouches for is seated with when they sign in through it and hold nothing in the tenant, named by the tenant's administrator on the Sign-in page", d.record.File, d.record.Line, d.record.Name, directoryDefaultSeatTag, directoryDefaultSeatTag))

			continue
		}
		records = append(records, fmt.Sprintf("%s (default seat %s)", d.record.Name, d.record.DefaultSeatField))
	}
	set, found, err := admissionFindings(a, declared[0].site)
	if err != nil {
		return fail(c.Name(), err.Error())
	}
	details = append(details, found...)
	for _, d := range declared {
		if d.record.DefaultSeatField == "" {
			continue
		}
		granted, found := grantFindings(a, &d)
		details = append(details, found...)
		grants = append(grants, granted...)
	}

	if len(details) > 0 {
		return fail(c.Name(), fmt.Sprintf("%d directory admission wiring problem(s)", len(details)), details...)
	}
	admission := "admission set by no auth (every auth's roles are its directory's)"
	if len(set) > 0 {
		admission = "admission set by " + strings.Join(set, ", ")
	}

	return pass(c.Name(), fmt.Sprintf("directories record %s; %s; %s", strings.Join(records, ", "), admission, strings.Join(grants, ", ")))
}

// admissionFindings holds every auth whose roles the application assigns to the
// directory admission: set lists the auths calling SetDirectoryAdmission, details the
// ones calling it nowhere. The reader the finding names is the generated one around the
// site's tenant record.
func admissionFindings(a *app.App, site *app.Site) (set, details []string, err error) {
	reader := directoryReaderPrefix + "<Record>" + directoryReaderSuffix
	if site.TenantRecord != nil {
		reader = directoryReaderPrefix + site.TenantRecord.Name + directoryReaderSuffix
	}
	for i := range a.AuthPackages {
		p := &a.AuthPackages[i]
		if !assignsRoles(a, p) {
			continue
		}
		// An auth opened by its generated opening has the admission set there, from the
		// generate program's declarations.
		if openedByGeneration(a, p) {
			set = append(set, p.Name)

			continue
		}
		calls, err := callsInPackage(a, p.Dir, admissionMethod)
		if err != nil {
			return nil, nil, err
		}
		if calls {
			set = append(set, p.Name)

			continue
		}
		details = append(details, fmt.Sprintf("%s: nothing in the %s auth calls %s, and the application assigns its roles (no method is registered with RoleSync); the auth carries the generated directory reader in its Settings (%s, %s) and sets %s(settings.%s, identityClient.DirectorySeated()) beside its sign-in policy, with the hook of the identity client it builds from its generated management, so a stranger from a declared directory is created holding the row's role in one transaction or refused by invitation only (invitation_only) with no account, before the registration's account rule", p.Dir, p.Name, admissionMethod, directoriesSetting, reader, admissionMethod, directoriesSetting))
	}

	return set, details, nil
}

// assignsRoles reports an auth whose roles the application assigns: one registering no
// method of directory authority (RoleSync, as session-tables classifies it), since a
// registration whose directory writes the roles stands alone on its auth. The password
// method and a directory method registered with DisableRoleSync are the application's.
// An auth the scan reads no construction of is not held.
func assignsRoles(a *app.App, p *app.AuthPackage) bool {
	auth := authOf(a, p)
	if auth == nil {
		return false
	}
	for i := range auth.Methods {
		if auth.Methods[i].Authority == app.AuthorityDirectory {
			return false
		}
	}

	return true
}

// openedByGeneration reports an auth whose New opens it through its generated opening
// (<name>identity.Open), which makes the calls the generate program's declarations ask
// for: the sign-in rule, the directory admission and the hooks.
func openedByGeneration(a *app.App, p *app.AuthPackage) bool {
	auth := authOf(a, p)

	return auth != nil && auth.Opening != ""
}

// callsInPackage reports whether a hand-written file of the package calls the named
// method on anything.
func callsInPackage(a *app.App, dir, method string) (bool, error) {
	entries, err := os.ReadDir(a.Abs(dir))
	if err != nil {
		return false, errors.Wrap(err, "os.ReadDir()")
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !app.GoToolReads(name) || isTestFile(name) || strings.HasPrefix(name, "zz_gen_") {
			continue
		}
		rel := path.Join(dir, name)
		src, err := os.ReadFile(a.Abs(rel))
		if err != nil {
			return false, errors.Wrap(err, "os.ReadFile()")
		}
		f, err := parser.ParseFile(token.NewFileSet(), rel, src, parser.SkipObjectResolution)
		if err != nil {
			return false, errors.Wrap(err, "parser.ParseFile()")
		}
		if callsMethod(f, method) {
			return true, nil
		}
	}

	return false, nil
}

// callsMethod reports whether the file calls the named method on any receiver.
func callsMethod(f *ast.File, method string) bool {
	found := false
	ast.Inspect(f, func(n ast.Node) bool {
		if found {
			return false
		}
		if call, ok := n.(*ast.CallExpr); ok {
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == method {
				found = true
			}
		}

		return !found
	})

	return found
}

// grantFindings holds the directories record to its grants: a role in a role file handed
// to the permission engine grants Execute on each of the two methods that say how the
// tenant admits its directory's people. granted names the grants for the summary;
// details carries a finding for each method no role file grants, or for a file that
// cannot be read. A site with no tenant record resolved names the methods by their
// shape.
func grantFindings(a *app.App, d *directoriesOf) (granted, details []string) {
	record := "<Record>"
	if d.site.TenantRecord != nil {
		record = d.site.TenantRecord.Name
	}
	files := engineRolesFiles(a)
	read := make([]string, 0, len(files))
	for _, f := range files {
		read = append(read, f.Path)
	}
	where := "no role in " + strings.Join(read, ", ")
	if len(read) == 0 {
		where = "no role file reaches access.WithDefaultRoles (see auths-wired), so no role"
	}
	unreadable := map[string]bool{}
	for _, method := range admissionMethods(record) {
		in := ""
		for _, f := range files {
			ok, err := grantsMethod(a.Abs(f.Path), method)
			if err != nil {
				if !unreadable[f.Path] {
					unreadable[f.Path] = true
					details = append(details, fmt.Sprintf("%s: cannot be read: %v", f.Path, errors.Cause(err)))
				}

				continue
			}
			if ok {
				in = f.Path

				break
			}
		}
		if in == "" {
			details = append(details, fmt.Sprintf("%s:%d: %s grants %s on %s; the tenant's administrator role (a domain role) holds it, beside the other method that says how a %s admits its directory's people, so the tenant's administrator opens the tenant to its directory and makes it invite only again on the Sign-in page; the record's own update never writes the default seat", d.record.File, d.record.Line, where, admissionPermission, method, strings.ToLower(record)))

			continue
		}
		granted = append(granted, fmt.Sprintf("%s on %s granted in %s", admissionPermission, method, in))
	}

	return granted, details
}

// grantsMethod reports whether a role of the file grants Execute on the method.
func grantsMethod(abs, method string) (bool, error) {
	doc, err := readRolesFile(abs)
	if err != nil {
		return false, err
	}
	for _, role := range slices.Concat(doc.Roles.Global, doc.Roles.Domain) {
		for _, g := range role.Permissions[admissionPermission] {
			if g.Resource == method {
				return true, nil
			}
		}
	}

	return false, nil
}

// pluralOverridesOption is the generator option naming the plurals the English rules
// get wrong.
const pluralOverridesOption = "WithPluralOverrides"

// resourceOf is a record's resource name as the role files grant it: the plural the
// generator derives, from the site's WithPluralOverrides when the option names the
// record, else by the generator's English suffix rules (a consonant and y become ies, a
// vowel and z double the z, a sibilant ending takes es, and everything else takes s).
func resourceOf(site *app.Site, name string) string {
	if c, ok := site.Generator.Option(pluralOverridesOption); ok && len(c.Args) == 1 && c.Args[0].Kind == app.ArgStringMap {
		if plural, ok := c.Args[0].Map[name]; ok {
			return plural
		}
	}
	lower := strings.ToLower(name)
	switch {
	case strings.HasSuffix(lower, "y") && len(lower) > 1 && !isVowel(lower[len(lower)-2]):
		return name[:len(name)-1] + "ies"
	case strings.HasSuffix(lower, "z") && len(lower) > 1 && isVowel(lower[len(lower)-2]):
		return name + "zes"
	case strings.HasSuffix(lower, "s"), strings.HasSuffix(lower, "x"), strings.HasSuffix(lower, "z"), strings.HasSuffix(lower, "ch"), strings.HasSuffix(lower, "sh"):
		return name + "es"
	default:
		return name + "s"
	}
}

// isVowel reports a vowel, for the plural rules.
func isVowel(b byte) bool {
	switch b {
	case 'a', 'e', 'i', 'o', 'u':
		return true
	default:
		return false
	}
}

// Meaning explains the invariant for the brief.
func (directoryAdmission) Meaning() string {
	return "A tenant that has a directory decides what a person gets when they sign in through it and hold nothing in the tenant: the directories record (the struct annotated `@tenantDirectory`, the skeletons' `TenantDirectory` in `pkg/resources/tenant_directories.go`) carries a nullable default seat column (`DefaultSeat *string`, annotated `@directoryDefaultSeat`, STRING(64) in the directories table, which a migration adds), the tenant's role the person is given, or NULL, and the tenant admits the directory's people by invitation only. Every auth whose roles the application assigns (the password method, and a directory method registered with `DisableRoleSync`; an auth whose one registration carries `RoleSync` is the directory's) carries the generated directory reader in its Settings (`TenantDirectories`, built with `New<Record>DirectoryReader` on the data level) and sets the admission on its session Auth beside its sign-in policy, `authSession.SetDirectoryAdmission(settings.TenantDirectories, identityClient.DirectorySeated())`, the last argument the hook of the identity client the auth builds from its generated management (`<auth>identity.NewClient`), which gives the role in the sign-in's transaction, so a stranger from a tenant's directory is created holding the row's role, or refused with no account (`invitation_only`), before the registration's account rule, and a person whose account stood before is given the role at their next sign-in through the directory, where they hold nothing in the tenant, and again after an administrator removes it; an auth whose directory writes the roles sets none. An auth whose New opens it through its generated opening (`<auth>identity.Open`, which the generator writes from the generate program's declarations) has the admission set there, and the check passes it; an auth that opens itself is held to the call. The tenant's administrator makes the choice on the Sign-in page with two methods the generator writes in the tenant's scope, so the administrator role (`pkg/auth/<auth>/roles.json`) holds Execute on both: `Open<Record>ToDirectory`, which names the role behind a warning the person reads and confirms by typing a word, and holds the role to one the caller could give directly, and `Make<Record>InviteOnly`, which clears it. The record shows the default seat on List and Read and its own update never writes it. Each piece is taken by hand, which nothing compiles against, and this check holds them."
}
