// Package app discovers the shape of an Impulse application from its code.
//
// There is no manifest: everything the tool needs is read from files that are already
// load-bearing for the application itself — the generator program, go.mod, the browser
// apps' angular.json, the Procfile, the test harnesses, and the config struct tags.
//
// This is the reader other tools import: bedrock derives an application's infrastructure
// from what Discover reports. The dependency points one way: impulse imports nothing from
// those tools, so an application stays deployable by hand with impulse alone.
package app

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/go-playground/errors/v5"
	"golang.org/x/mod/modfile"
)

// App is the discovered shape of one Impulse application rooted at a Go module.
type App struct {
	// Root is the absolute path of the application root (the directory holding go.mod).
	Root string
	// GoMod is the parsed root go.mod.
	GoMod *modfile.File
	// Generators are the resource generator programs found in the tree, one per site
	// plus the shared generator in the sites layout.
	Generators []*Generator
	// WebApps are the browser applications: every directory holding an angular.json.
	WebApps []WebApp
	// EmulatorImages are the Spanner emulator image tags named by process files
	// (Procfile, process-compose.yaml).
	EmulatorImages []EmulatorRef
	// EmulatorHarnesses are the Spanner emulator versions requested by test harnesses
	// through initiator.NewSpannerContainer or dbtest.Main.
	EmulatorHarnesses []EmulatorRef
	// FirestoreEmulatorImages are the Firestore emulator versions named by process files
	// and test harnesses through the Cloud SDK emulators image tag
	// (google-cloud-cli:<version>-emulators), and by test harnesses through
	// initiator.NewFirestoreContainer, which takes the same version: the emulator the live
	// pages run on in development.
	FirestoreEmulatorImages []EmulatorRef
	// EnvTags are the env struct tags declared by the application's Go code.
	EnvTags []EnvTag
	// EnvTemplate is the root-relative path of the development environment template
	// (.envrc.template or similar), or empty when the application has none.
	EnvTemplate string
	// DomainResources are the structs the application's own code annotates
	// @permissionScope(domain): the tenant-scoped resources.
	DomainResources []DomainResource
	// TenantRecords are the structs the application's own code annotates @tenant: each
	// resource package's tenant record, the global resource whose rows are the tenants.
	TenantRecords []TenantRecord
	// ConstantAnnotations are the package-level constants of the application's own code
	// whose comment starts a line with @manualAddResource or @manualAddPermission, one for
	// each constant and keyword: generation reads the two on the resources package's
	// constants alone, so one anywhere else is read by nothing.
	ConstantAnnotations []ConstantAnnotation
	// LooseAnnotations are the lines that start with @manualAddResource or
	// @manualAddPermission in a comment of the application's own code that belongs to no
	// declaration (gocomments.Loose), one for each line: an annotation is read from the
	// comment of what it stands above, so one there is read by nothing.
	LooseAnnotations []LooseAnnotation
	// TenantDirectories are the structs the application's own code annotates
	// @tenantDirectory: each resource package's directories record, the tenant-scoped
	// resource whose rows are the directories a tenant admits its people through.
	TenantDirectories []DirectoryRecord
	// RosterConstructions are the constructions of a tenant roster outside tests: the
	// calls to a generated New<Record>Roster constructor, with what each is handed.
	RosterConstructions []RosterConstruction
	// Features are the feature flags the application declares: the resource.Feature
	// constants of its resources packages, in file order.
	Features []FeatureFlag
	// FeatureGates are the @feature annotations in the application's own code: the
	// resources, methods and fields behind a flag.
	FeatureGates []FeatureGate
	// DefaultRoles are the calls to access.WithDefaultRoles outside tests: where a
	// release hands its default roles, an auth package's embedded role file, to the
	// permission engine.
	DefaultRoles []DefaultRoles
	// PolicyChecks are the calls to CheckPolicy outside tests: the deploy step that
	// prints what the store holds that the release cannot use as written.
	PolicyChecks []PolicyCheck
	// RoleValidations are the calls to access.ValidateRoles in the application's tests:
	// where a role file's warnings are pinned in code.
	RoleValidations []RoleValidation
	// GrantProofs are the calls to the test helper accesstest.ProvesGrant (or a harness's
	// own provesGrant) in the application's tests: where a test case names the conditional
	// grant it proves.
	GrantProofs []GrantProof
	// OutletMembers are the structs the application's own code annotates @outlet: the
	// resources attached to router outlets other than, or in addition to, the default.
	OutletMembers []OutletMember
	// Auths are the session Auth constructions outside tests: the tables each reads and
	// the sign-in methods registered on it.
	Auths []Auth
	// UnattachedMethods are the sign-in methods registered on an Auth the scan cannot
	// find: the first argument names no construction in the file, and the package
	// constructs none or several.
	UnattachedMethods []Method
	// GoGenerate are the //go:generate directives in the tree.
	GoGenerate []Directive
	// CI is the application's //impulse:ci line, or nil without one: what its CI
	// workflow does where the code alone does not decide (which jobs run on the larger
	// runner, whether Go's test cache is used). At most one in the tree.
	CI *CIDirective
	// MainPackages are the root-relative directories holding a package main.
	MainPackages []string
	// AuthPackages are the auths: the packages under an auth directory constructing a
	// session Auth, with every reference to them, sorted by name.
	AuthPackages []AuthPackage
	// Engines are the permission engine constructions outside tests: every access.New
	// call, with whether it hands the engine a change signal (access.WithChangeSignal).
	Engines []Engine
	// SecretHolders are the packages carrying a generated list of the resources that
	// store a secret (zz_gen_secret_holders.go), and SecretRetirements the calls outside
	// tests that retire a version of the application secret
	// (resource.RetireSecretVersion), each with the packages whose list it is handed.
	SecretHolders     []SecretHolders
	SecretRetirements []SecretRetirement

	// goFiles are the non-test Go files scanned, for the passes that follow the walk.
	goFiles []string
	// goRead are the Go files scanned, tests among them: what a pass that follows every
	// Go file the application's builds compile reads (the imports, a flag's uses).
	goRead []string
	// walked are the directories whose Go files were read, root-relative, and leftAlone
	// says the walk left at least one directory alone, so an import may lead into one.
	walked    map[string]bool
	leftAlone bool
	// nestedModules are the directories under the root that hold a go.mod of their own.
	nestedModules []string
	// unattached are the methods the per-file scan could not attach, resolved per package
	// after the walk.
	unattached []Method
	// openings are the generated openings of the auths (<name>identity/open.go), by the
	// import path of their package, and openingCalls the sources of the files whose New
	// calls one: an Auth opened that way is read from both after the walk
	// (resolveOpenings).
	openings     map[string]generatedOpening
	openingCalls map[string][]byte
}

// GoFiles lists the non-test Go files of the application, root-relative.
func (a *App) GoFiles() []string {
	return a.goFiles
}

// Auth is one construction of a session Auth (session.NewAuth): the users store it opens,
// the tables it reads, its cookies, and the sign-in methods registered on it.
type Auth struct {
	File string
	Line int
	// Var is the identifier the construction is assigned to (x, err := session.NewAuth(...)),
	// which the method registrations name as their first argument; empty when the
	// construction is not assigned to one.
	Var string
	// SessionTable is the sessions table the Auth reads: WithSessionTableName or the
	// library default.
	SessionTable string
	// UserTable is the users table: WithUserTableName or the library default.
	UserTable string
	// IdentitiesTable is the identity links table: WithIdentitiesTableName or the library
	// default.
	IdentitiesTable string
	// PendingTable is the pending sign-ins table: WithPendingSignInsTableName or the
	// library default.
	PendingTable string
	// AttemptsTable is the sign-in attempts table the password method's attempt limiter
	// counts in: WithSignInAttemptsTableName or the library default.
	AttemptsTable string
	// SignInMethodsTable is the table that keeps what an administrator chose for each
	// sign-in method, open to sign-up or invite only, which every sign-in reads:
	// WithSignInMethodsTableName or the library default.
	SignInMethodsTable string
	// SignInSettingsTable is the table that keeps what an administrator chose for the
	// whole Auth, whether everyone is asked for a second factor and how long a browser is
	// remembered, which every sign-in reads: WithSignInSettingsTableName or the library
	// default.
	SignInSettingsTable string
	// AuditRecordsTable is the table the Auth keeps its audit log in, one row for each act
	// that changes an account, who holds what, or how people sign in:
	// WithAuditRecordsTableName or the library default.
	AuditRecordsTable string
	// MailLinksTable is the mail links table the Auth's invitations, address
	// verifications and sign-ups are kept in: WithMailLinksTableName or the library
	// default.
	MailLinksTable string
	// FactorCodesTable is the sign-in codes table the second factor's mailed codes are
	// kept in, and TrustedDevicesTable the browsers people asked to be remembered after
	// a code: WithFactorCodesTableName and WithTrustedDevicesTableName or the library
	// defaults.
	FactorCodesTable    string
	TrustedDevicesTable string
	// TokensTable is the tokens table the bearer tokens the Auth issues are kept in,
	// and DeviceCodesTable the device authorizations command-line clients wait on:
	// WithTokensTableName and WithDeviceCodesTableName or the library defaults. Read
	// when a machine outlet names the Auth as the issuer of its tokens.
	TokensTable      string
	DeviceCodesTable string
	// AuthEventsTable is the auth events table the storage attaches
	// (sessionstorage.WithAuthEvents over NewAuthEventsTable), when its name is a literal
	// or a constant of the file; empty when the storage attaches none or the name does
	// not read.
	AuthEventsTable string
	// AuthEvents reports a storage constructed with sessionstorage.WithAuthEvents.
	AuthEvents bool
	// ExtraTables are the custom session and user data tables the storage attaches
	// (sessionstorage.NewCustomSessionData and NewCustomUserData), when their names are
	// literals.
	ExtraTables []string
	// CookieName is the WithCookieName argument, or empty for the library default.
	CookieName string
	// XSRFCookieName is the WithXSRFCookieName argument, or empty for the library default.
	XSRFCookieName string
	// TrustedDeviceCookieName is the WithTrustedDeviceCookieName argument, the cookie a
	// remembered browser carries its token in, or empty for the library default.
	TrustedDeviceCookieName string
	// Impersonation reports a storage constructed with sessionstorage.WithImpersonation.
	Impersonation bool
	// ImpersonationTable is the impersonation table's name when the code states it: a
	// literal or a constant of the file, given to NewImpersonationTable inside the storage
	// constructor or assigned to the identifier WithImpersonation takes. Empty otherwise
	// (the library default is then assumed).
	ImpersonationTable string
	// OptionsForwarded reports a variadic pass-through (opts...) in the call: options
	// the callers add are not visible here, so the tables are the defaults as far as
	// this construction shows.
	OptionsForwarded bool
	// SuperAdministrators is what the construction tells the Auth about its super
	// administrators: the argument session.NewAuth takes after the cookie key.
	SuperAdministrators SuperAdministrators
	// Opening is the import path of the generated identity package whose Open constructs
	// the Auth (<name>identity.Open, called from the auth package's New with an Opening
	// literal), empty for an Auth constructed by hand. Such an Auth is read from the
	// generated opening as a hand-written construction is, at the call in the auth
	// package, with the literal's XSRFCookie and its Sessions and Storage options read as
	// the same options are read on the constructors.
	Opening string
	// Methods are the sign-in methods registered on the Auth, in source order: the
	// password method (session.PasswordSignIn) and the redirect methods (azure.SignIn,
	// google.SignIn, workos.SignIn, and oidc.SignIn, the persona method) whose first
	// argument names this construction.
	Methods []Method
}

// The forms of the argument that tells an Auth who its super administrators are:
// session.NoSuperAdministrators(), which says the application has none, and
// session.SuperAdministratorsBy(...), which hands the Auth a check that answers who
// holds the role.
const (
	SuperAdministratorsNone    = "none"
	SuperAdministratorsChecked = "checked"
)

// SuperAdministrators is what one Auth construction is told about its super
// administrators, read from the argument session.NewAuth takes after the cookie key,
// written in the call or assigned to the identifier the call takes.
type SuperAdministrators struct {
	// Form is SuperAdministratorsNone or SuperAdministratorsChecked, or empty when the
	// argument reads some other way (a parameter of the enclosing function, say).
	Form string
	// EngineLine is the line of the permission engine's construction (access.New) the
	// check is built over, when the enclosing function opens the engine itself and the
	// check takes its user manager (x.UserManager(), with x, err := access.New(...)
	// before it); zero when the engine is opened somewhere the function does not show.
	EngineLine int
	// RolesPackage is the import path of the package whose Roles() that engine is
	// handed (access.WithDefaultRoles among the construction's arguments), which says
	// whose engine it is: the file's own package for Roles() unqualified, the imported
	// package for <auth>.Roles(). Empty when no engine reads or its roles read some
	// other way.
	RolesPackage string
	// Packages are the import paths of the packages the check's expression names up
	// to the engine, sorted and without repeats: the session library's own, and
	// another auth package's when the check is taken from one.
	Packages []string
}

// Method is one sign-in method registered on an Auth.
type Method struct {
	File string
	Line int
	// Kind is the method: password, azure, google, workos, oidc, or persona.
	Kind string
	// Name is the registration name: the segment of the method's login and callback
	// routes (user/<name>/login). The password method is always registered as password.
	Name string
	// Authority is who owns role membership for a directory method: AuthorityDirectory
	// when the registration's RoleSync is signin.RoleSync or google.RoleSync,
	// AuthorityApplication for DisableRoleSync, and empty for the password method or a
	// slot the scan does not read.
	Authority string
	// Tenants is the tenant shape of a Microsoft registration, read from the slot
	// function its configuration's Tenants slot calls (readTenants): TenantsOne for
	// azure.Tenant or azure.NamedTenant alone, TenantsListed for azure.ListedTenants,
	// azure.Tenants of several tenants or a tenant built in a loop, TenantsAny for
	// azure.AnyTenant (alone or beside listed tenants) and TenantsPersonal for
	// azure.PersonalAccounts alone. Empty for another method, and for a slot written any
	// other way, which bedrock refuses.
	Tenants string
	// PersonalAccounts reports a Microsoft registration admitting Microsoft personal
	// accounts (azure.PersonalAccounts), alone (TenantsPersonal) or beside the tenants
	// Tenants describes.
	PersonalAccounts bool
	// Workspaces is the Workspace shape of a Google registration, read from the building
	// blocks its configuration's Workspaces slot is made of (readWorkspaces):
	// WorkspacesOne for google.Workspace alone, WorkspacesListed for
	// google.ListedWorkspaces, google.Workspaces of several Workspaces or a Workspace
	// built in a loop, WorkspacesAny for google.AnyWorkspace (alone or beside listed
	// Workspaces) and WorkspacesAccounts for google.AnyGoogleAccount alone. Empty for
	// another method, and for a slot written any other way.
	Workspaces string
	// GoogleAccounts reports a Google registration admitting any Google account
	// (google.AnyGoogleAccount), alone (WorkspacesAccounts) or beside the Workspaces
	// Workspaces describes.
	GoogleAccounts bool
	// AuthVar is the identifier the registration's first argument names: the Auth it is
	// registered on. The scan attaches the method to that construction, or to the only
	// Auth of its package when the identifier does not resolve.
	AuthVar string
	// UsernameIsEmail reports a password method registered with
	// session.UsernameIsEmail(): the sign-in name is the person's email address, and the
	// outlet's declaration chains .UsernameIsEmail() so the generated management says so.
	UsernameIsEmail bool
}

// Directory reports a method whose people sign in through a directory or an identity
// provider the browser is sent to: every kind but the password method.
func (m *Method) Directory() bool {
	return m.Kind != MethodPassword
}

// Directive is one //go:generate directive.
type Directive struct {
	File string
	Line int
	// Command is the directive's command line.
	Command string
}

// CIDirective is the //impulse:ci line: a comment line in any non-test Go file of the
// application, of the form
//
//	//impulse:ci large-runner=go-test,go-test-skipauth,image test-cache=on
//
// with each setting at most once and in any order (a directive in Go's sense, which
// gofmt keeps as written and, at the end of a doc comment, sets off with a blank //
// line). large-runner lists the CI jobs that
// run on the larger runner the variable CI_LARGE_RUNNER names (or none, for no job);
// test-cache is on or off; default-branch names the repository's default branch when
// it is neither main nor master, so the cache-filling workflow runs on it. A setting the
// line leaves out keeps impulse's default (the ci package states them); a line with a
// setting it does not know, or a second line in the tree, is an error at discovery.
type CIDirective struct {
	File string
	Line int
	// LargeRunner lists the jobs the line puts on the larger runner, by job id; empty
	// (and non-nil) for large-runner=none, nil when the line does not set it.
	LargeRunner []string
	// TestCache is the test-cache value, on or off; nil when the line does not set it.
	TestCache *bool
	// DefaultBranch is the default-branch value, a branch name; empty when the line
	// does not set it (main and master need no setting).
	DefaultBranch string
}

// OutletMember is one struct annotated @outlet(...).
type OutletMember struct {
	File string
	Line int
	Name string
	// Outlets are the outlet names the annotation lists.
	Outlets []string
}

// DomainResource is one struct annotated @permissionScope(domain).
type DomainResource struct {
	File string
	Line int
	Name string
	// Table reports a struct annotated @resource: its rows are a table's. A virtual or
	// computed resource and a method are tenant-scoped with no table of their own.
	Table bool
	// DomainColumn is the column that holds the tenant's key on the row itself: the
	// spanner tag of the field annotated with the bare @domain. Empty where the struct
	// reaches its tenant through another row (DomainVia), and where it declares no
	// binding of its own, as a computed resource or a method does.
	DomainColumn string
	// DomainVia is the join path of a field annotated @domain(via: ...), by which a
	// table that carries no tenant key reaches its tenant through the row the field
	// names; empty for any other struct. The path names a Go field on each row it
	// passes, the last one the field that holds the tenant's key.
	DomainVia string
	// ViaColumn is the column of the field annotated @domain(via: ...): the column the
	// row leaves by, toward the row it reaches its tenant through. Empty where DomainVia
	// is.
	ViaColumn string
}

// TenantRecord is one struct annotated @tenant: the tenant record, the global resource
// whose rows are the tenants, whose route name is the segment tenant-scoped routes are
// served under, and whose generated constructor builds the application's tenant roster.
type TenantRecord struct {
	File string
	Line int
	Name string
}

// ConstantAnnotation is one package-level constant whose comment (the one above it, the
// one at the end of its line, or the one above its const declaration) starts a line with
// one of the annotations generation reads off a resources package's constants: the
// file, the line of the constant's name, the constant, and the keyword,
// manualAddResource or manualAddPermission.
type ConstantAnnotation struct {
	File     string
	Line     int
	Constant string
	Keyword  string
}

// LooseAnnotation is one line that starts with @manualAddResource or @manualAddPermission
// in a comment that belongs to no declaration (one a blank line parts from the constant
// below it, or one no declaration follows): the file, the line the comment starts on, the
// keyword, manualAddResource or manualAddPermission, and the line, trimmed.
type LooseAnnotation struct {
	File    string
	Line    int
	Keyword string
	Text    string
}

// DirectoryRecord is one struct annotated @tenantDirectory: the directories record, the
// tenant-scoped resource whose rows are the directories a tenant admits its people
// through, one row per declaration, with the column naming a stranger's default seat
// when the record carries one: the role a stranger the directory vouches for is seated
// with at their first sign-in, NULL where the tenant admits them by invitation only.
type DirectoryRecord struct {
	File string
	Line int
	Name string
	// DefaultSeatField is the field annotated @directoryDefaultSeat; empty when the
	// record carries none.
	DefaultSeatField string
	// DefaultSeatName is the default seat field's name on the wire, which the role files
	// grant it by: its json tag, or the field's name in camel case, as the generator
	// writes it.
	DefaultSeatName string
}

// RosterConstruction is one call outside tests to a generated tenant roster constructor
// (New<Record>Roster).
type RosterConstruction struct {
	File string
	Line int
	// Package is the root-relative directory of the package constructing the roster.
	Package string
	// Constructor is the constructor's name (NewTenantRoster for a record named Tenant).
	Constructor string
	// Holder is the name the construction's result is bound to: the variable of a
	// definition or assignment (the field's name when the left side is a selector), or
	// the key of a composite literal element; empty when the result is used some other
	// way, such as returned.
	Holder string
	// Signals reports a resource.WithTenantSignals option among the call's arguments:
	// the roster reloads on the tenants signal, not at its backstop alone.
	Signals bool
}

// DefaultRoles is one call to access.WithDefaultRoles outside tests: a release handing a
// role file to the permission engine.
type DefaultRoles struct {
	File string
	Line int
	// RolesPackage is the import path of the package whose Roles() the call hands over:
	// the file's own package when the argument is Roles() unqualified, the imported
	// package when it is <auth>.Roles(), or empty when the argument reads some other way
	// (a Roles the function declares for itself among them).
	RolesPackage string
	// NamePackage is the import path of the package whose Name the call hands the file
	// over under, the auth's name: the file's own package when the second argument is
	// Name unqualified, the imported package when it is <auth>.Name, or empty when the
	// argument reads some other way (a literal, a variable, a Name the function declares
	// for itself) or is not there.
	NamePackage string
	// NameText is the call's second argument as the source writes it, for a finding that
	// has to quote it.
	NameText string
	// InEngine reports the call written among the arguments of an access.New call: the
	// option goes to the engine that call opens, where an option held in a variable,
	// appended to a slice or returned from a function goes wherever it is passed on.
	InEngine bool
}

// PolicyCheck is one call to CheckPolicy outside tests: the deploy step printing what
// the store holds that the release cannot use as written.
type PolicyCheck struct {
	File string
	Line int
}

// SecretHolders is one resources package's generated list of the resources that store a
// secret: the SecretHolders() the generator writes into zz_gen_secret_holders.go.
type SecretHolders struct {
	// File is the generated file, root-relative, and Package the import path of the
	// package it is in.
	File    string
	Package string
	// Stored reports that the list names a resource: the package stores a secret.
	Stored bool
}

// SecretRetirement is one place outside tests that names what a retirement of a version
// of the application secret reads: the SecretHolders of the migrate command an
// application declares (deployment.Command in pkg/deploy), or a call to
// resource.RetireSecretVersion of an application's own.
type SecretRetirement struct {
	File string
	Line int
	// Command reports that the holders are the SecretHolders of a deployment.Command
	// literal, not the arguments of a call.
	Command bool
	// Packages are the import paths of the packages whose SecretHolders() the call is
	// handed, in the call or through a variable of its function, sorted.
	Packages []string
	// Unread reports holders the call takes from where the scan does not read: a
	// parameter, a function of the application's own, a list written by hand.
	Unread bool
}

// Engine is one construction of a permission engine outside tests: a call to access.New.
type Engine struct {
	File string
	Line int
	// Package is the root-relative directory of the package constructing the engine.
	Package string
	// ChangeSignal reports an access.WithChangeSignal option among the call's arguments:
	// the engine is handed the signal that carries policy changes between the
	// application's instances.
	ChangeSignal bool
	// OptionsForwarded reports a variadic pass-through (opts...) in the call: options the
	// callers add are not visible here.
	OptionsForwarded bool
}

// RoleValidation is one call to access.ValidateRoles in a test file: the role files it
// validates are the auth packages whose Roles() the file calls.
type RoleValidation struct {
	File string
	Line int
	// RolesPackages are the import paths of the packages whose Roles() the file calls,
	// sorted and without repeats; the role files the call validates.
	RolesPackages []string
}

// WebApp is one browser application.
type WebApp struct {
	// Dir is the root-relative directory holding angular.json.
	Dir string
}

// EmulatorRef is one place an emulator version is named.
type EmulatorRef struct {
	File    string
	Line    int
	Version string
}

// EnvTag is one env struct tag declared in the application's Go code.
type EnvTag struct {
	File       string
	Line       int
	Name       string
	Required   bool
	HasDefault bool
	// Secret reports the field's secret tag, secret:"true", secret:"generated" or
	// secret:"versioned": the variable holds a credential that the infrastructure mounts
	// from a secret store. Generated reports the last two: a value the tooling makes and
	// nobody types. Versioned reports the last: a generated secret kept in versions,
	// every enabled one of which is handed to the service, each in a variable of its own
	// named by Name, an underscore and the version's number (VersionedName); no variable
	// is named Name itself.
	Secret    bool
	Generated bool
	Versioned bool
	// Origin names the framework settings struct that declares the variable when the
	// application embeds one instead of declaring the field itself, as import path and
	// type name (github.com/impulseframework/impulse/cloud/gcp.Settings); the tag stands at the
	// embedding's line. Empty for a field the application declares.
	Origin string
}

// VersionedName is the variable one version of a versioned secret is handed over in:
// the declared name, an underscore and the version's number (APP_SECRET_KEY_2).
func (t EnvTag) VersionedName(version int) string {
	return t.Name + "_" + strconv.Itoa(version)
}

// Discover reads the application rooted at dir. dir must hold a go.mod.
func Discover(dir string) (*App, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return nil, errors.Wrap(err, "filepath.Abs()")
	}

	modPath := filepath.Join(root, "go.mod")
	modData, err := os.ReadFile(modPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, errors.Newf("no go.mod at %s: run from the application root or pass --app", root)
		}

		return nil, errors.Wrap(err, "os.ReadFile()")
	}

	goMod, err := modfile.Parse(modPath, modData, nil)
	if err != nil {
		return nil, errors.Wrap(err, "modfile.Parse()")
	}

	a := &App{Root: root, GoMod: goMod}
	if err := a.scan(); err != nil {
		return nil, err
	}

	for _, name := range envTemplateNames {
		if _, err := os.Stat(filepath.Join(root, name)); err == nil {
			a.EnvTemplate = name

			break
		}
	}

	return a, nil
}

// envTemplateNames are the development environment templates recognized at the
// application root, in order of preference.
var envTemplateNames = []string{".envrc.template", ".env.template", ".env.example"}

// SiteGenerators returns the generators that emit handlers: one per site.
func (a *App) SiteGenerators() []*Generator {
	var sites []*Generator
	for _, g := range a.Generators {
		if g.HandlersDir() != "" {
			sites = append(sites, g)
		}
	}

	return sites
}

// SharedGenerators returns the generators that emit no handlers: the shared resource
// generators of an application in the sites layout.
func (a *App) SharedGenerators() []*Generator {
	var shared []*Generator
	for _, g := range a.Generators {
		if g.HandlersDir() == "" {
			shared = append(shared, g)
		}
	}

	return shared
}

// WebAppFor returns the browser application whose directory contains the root-relative
// path, or false when no browser application contains it.
func (a *App) WebAppFor(rel string) (WebApp, bool) {
	rel = filepath.ToSlash(filepath.Clean(rel))
	best, found := WebApp{}, false
	for _, w := range a.WebApps {
		if !within(w.Dir, rel) {
			continue
		}
		if !found || len(w.Dir) > len(best.Dir) {
			best, found = w, true
		}
	}

	return best, found
}

// within reports whether rel (a slash-separated root-relative path) is dir or lies under it.
func within(dir, rel string) bool {
	if dir == "." {
		return true
	}

	return rel == dir || len(rel) > len(dir) && rel[:len(dir)] == dir && rel[len(dir)] == '/'
}

// Rel returns the root-relative, slash-separated form of an absolute path under Root.
func (a *App) Rel(abs string) string {
	rel, err := filepath.Rel(a.Root, abs)
	if err != nil {
		return filepath.ToSlash(abs)
	}

	return filepath.ToSlash(rel)
}

// ModuleDir returns the root-relative directory an import path names inside the
// application's module, or false for a path outside it (or when the module path is not
// known).
func (a *App) ModuleDir(importPath string) (string, bool) {
	if a.GoMod == nil || a.GoMod.Module == nil {
		return "", false
	}
	modulePath := a.GoMod.Module.Mod.Path
	switch {
	case importPath == modulePath:
		return ".", true
	case strings.HasPrefix(importPath, modulePath+"/"):
		return strings.TrimPrefix(importPath, modulePath+"/"), true
	default:
		return "", false
	}
}

// Abs returns the absolute path of a root-relative path.
func (a *App) Abs(rel string) string {
	return filepath.Join(a.Root, filepath.FromSlash(rel))
}
