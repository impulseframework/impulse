package generation

import (
	"slices"
	"strings"
	"unicode"

	"github.com/impulseframework/impulse/accesstypes"
)

// The generated API description names an auth's generated management, so that the pages
// over it are drawn from the description and no application writes one.
//
// GenerateIdentity writes an auth's management as ordinary resources and methods, named
// for the auth and, on a tenant's side, for the application's tenant record
// (CrewSessionUsers, CrewSectorUsers, DisableCrewSectorUser). A page that draws them has to know which
// resource holds the people and which method disables one, and the names differ in every
// application. The description therefore carries, for each auth, the lists and the
// methods of each side under the key a page knows each by (users, roles, disable). The
// names are taken from where the generator names them (the declarations, the lists, the
// method sources), and a side names only what the outlet serves: a method the auth's
// sign-in methods do not give, or a list the schema has no table for, is absent, and a
// page draws nothing for it. The groups of people are named the same way, where the
// auth keeps them.

// The keys of the lists of a side.
const (
	identityListUsers = "users"
	identityListRoles = "roles"
	// The list the side's methods that give a role pick it from (identity_givable.go,
	// and a tenant's in identity_tenant.go).
	identityListRolesToGive    = "rolesToGive"
	identityListIdentities     = "identities"
	identityListSignInWays     = "signInWays"
	identityListInvitations    = "invitations"
	identityListSessions       = "sessions"
	identityListSignInAttempts = "signInAttempts"
	identityListSignInMethods  = "signInMethods"
	// What every sign-in asks for, and the lengths a browser is remembered for
	// (identity_signinsettings.go).
	identityListSignInSettings  = "signInSettings"
	identityListRememberLengths = "rememberLengths"
	identityListSignUpRoles     = "signUpRoles"
	// The invitations that make a tenant and still stand (identity_invitedtenant.go), and
	// the tenants, each with what no table holds of it (identity_listedtenant.go).
	identityListInvitedTenants = "invitedTenants"
	identityListTenants        = "tenants"
	// The lists over the groups of people (identity_groups.go): the groups, the people
	// of a group, the roles a group holds, and the roles people hold through a group.
	identityListGroups        = "groups"
	identityListGroupUsers    = "groupUsers"
	identityListGroupRoles    = "groupRoles"
	identityListThroughGroups = "rolesThroughGroups"
	// The tenant's directory, on a tenant's side: the record a tenant's one directory is
	// a row of, which the Sign-in settings page sets and removes.
	identityListDirectories = "directories"
	// The audit log, the whole log on the whole application's side and a tenant's rows on
	// a tenant's (identity_auditlog.go).
	identityListAuditLog = "auditLog"
	// A person's tokens, where the application issues the auth's people tokens
	// (identity_tokens.go).
	identityListTokens = "tokens"
)

// identityPart is one list or method of a side: the key a page knows it by and the name
// the generator gave it.
type identityPart struct {
	Key  string
	Name string
}

// tsAPIIdentity is one auth's generated management as the descriptor carries it: the
// auth's name and label, the tenant record's name where the application has one, and
// the sides the outlet serves, the whole application's first.
type tsAPIIdentity struct {
	Auth   string
	Label  string
	Tenant string
	// TenantResource is the tenant record's resource where the outlet serves it: the pages
	// read from its metadata the field the record's rows are known by. A row of the whole
	// application's lists carries the tenant's key, an id nobody reads, and the tenant's
	// name beside it where every outlet of the instance serves the record (TenantPicker).
	// Empty where the outlet does not serve the record: the pages then name a tenant from
	// the reader's own list of tenants, or in words.
	TenantResource string
	// TenantDirectoryOnlyField is the tenant record's directory-only field as the wire
	// names it, where the outlet serves the record (TenantResource) and the record
	// declares the switch: a tenant's Sign-in settings page reads it from the tenant's
	// own row for a reader who holds none of the tenant's sign-in methods. Empty
	// otherwise.
	TenantDirectoryOnlyField string
	// TenantSinceField is the tenant record's field that says when a tenant was made
	// (@tenantSince), as the wire names it, where the outlet serves the record
	// (TenantResource) and the record marks one: the tenants page leaves it out of a
	// tenant's form where the list of tenants says it as Since. Empty otherwise.
	TenantSinceField string
	// RolesFrom is the directories that decide the auth's roles, in the words of its
	// login page's buttons ("Google", "Google or Microsoft"), where a directory writes
	// them: the auth keeps no groups of its own, and the Groups page says whose groups
	// do that job. Empty where the application gives the roles by hand.
	RolesFrom string
	Sides     []*tsAPIIdentitySide
}

// tsAPIIdentitySide is one side of an auth's management: the whole application's (the
// global scope) or a tenant's (the domain scope), with its lists and its methods, and on a
// tenant's side the sharing of each record a role of the auth can be held on.
type tsAPIIdentitySide struct {
	Scope   accesstypes.PermissionScope
	Lists   []identityPart
	Methods []identityPart
	Sharing []tsAPIRecordSharing
}

// tsAPIRecordSharing is one record's sharing as the descriptor carries it (sharingOn): the
// record's resource, what a sentence calls one of the records and several, the list of who
// holds what on one, the list a role is picked from, and the methods that give and take a
// person's role on one and, where the auth keeps groups, a group's.
type tsAPIRecordSharing struct {
	Record    string
	One       string
	Many      string
	Holders   string
	Roles     string
	Give      string
	Take      string
	GiveGroup string
	TakeGroup string
}

// pageLists names the structs of the lists of a side by what each holds. The whole
// application's are the declarations over the auth's tables; a tenant's are the lists
// the tenant keeps of them (listName). A person's roles are the one list that says where
// each comes from, on both sides (identity_holdings.go). The whole application's
// identities are the list that says who manages each account where the application has
// a tenant record, and the declaration over the table where it has none. A tenant's side
// also names the directories record, where the application declares one, for the page of
// a tenant's sign-in settings. The sessions are the list that says which of them are live
// (identity_sessions.go), on a tenant's side the tenant's list of its people's sessions,
// which says it by the same select, and the tokens, where the application issues the
// auth's people tokens, the list that says the same of them (identity_tokens.go).
func (i *identityInstance) pageLists(tenant bool) []identityPart {
	data := &identitySourceData{identityInstance: i}
	if tenant {
		parts := []identityPart{
			{identityListUsers, i.listName(listPeopleSuffix)},
			{identityListRoles, i.listName(listHeldRolesSuffix)},
			{identityListRolesToGive, data.TenantRoleChoice()},
			{identityListIdentities, i.listName(listIdentitiesSuffix)},
			{identityListSignInWays, i.signInWayName(true)},
			{identityListInvitations, i.listName(listInvitationsSuffix)},
			{identityListSessions, i.listName(listSessionsSuffix)},
			{identityListGroups, i.groupListName(listGroupsSuffix, true)},
			{identityListGroupUsers, i.groupListName(listGroupPeopleSuffix, true)},
			{identityListGroupRoles, i.groupListName(listGroupRolesSuffix, true)},
			{identityListThroughGroups, i.groupListName(listThroughGroupsSuffix, true)},
			{identityListAuditLog, i.listName(listAuditRecordsSuffix)},
		}
		if i.issuesTokens {
			parts = append(parts, identityPart{identityListTokens, i.listName(listTokensSuffix)})
		}
		if i.tenant != nil && i.tenant.directories != "" {
			parts = append(parts, identityPart{identityListDirectories, i.tenant.directories})
		}

		return parts
	}

	// A person's roles are one list, and the accounts are listed with what each holds,
	// where the schema holds what they read, and the groups and their roles are listed
	// with what each holds (identity_holdings.go).
	users, roles, groups, groupRoles := data.User(), data.Membership(), data.Group(), data.GroupRole()
	if i.listsHeldRoles() {
		users, roles = data.ListedUser(), data.HeldRole()
	}
	identities := data.Identity()
	if i.listsIdentities() {
		identities = data.ListedIdentity()
	}
	if i.keepsGroups() {
		groups, groupRoles = data.ListedGroup(), data.ListedGroupRole()
	}

	parts := []identityPart{
		{identityListUsers, users},
		{identityListRoles, roles},
		{identityListRolesToGive, data.GivableRole()},
		{identityListIdentities, identities},
		{identityListSignInWays, i.signInWayName(false)},
		{identityListInvitations, data.ListedMailLink()},
		{identityListSessions, data.ListedSession()},
		{identityListSignInAttempts, data.ListedSignInAttempt()},
		{identityListSignInMethods, data.SignInMethod()},
		{identityListSignInSettings, data.SignInSetting()},
		{identityListRememberLengths, data.RememberLength()},
		{identityListSignUpRoles, data.SignUpRole()},
		{identityListGroups, groups},
		{identityListGroupUsers, i.groupListName(listGroupPeopleSuffix, false)},
		{identityListGroupRoles, groupRoles},
		{identityListThroughGroups, i.groupListName(listThroughGroupsSuffix, false)},
		{identityListTakenRoles, data.TakenRole()},
		{identityListAuditLog, data.ListedAuditRecord()},
	}
	if i.issuesTokens {
		parts = append(parts, identityPart{identityListTokens, data.ListedToken()})
	}
	if i.invitesTenants() {
		parts = append(parts, identityPart{identityListInvitedTenants, i.invitedTenantName()})
	}
	if i.listsTenants() {
		parts = append(parts, identityPart{identityListTenants, i.listedTenantName()})
	}

	return parts
}

// pageMethods names the methods of a side by what each does, as the method sources
// name them (writeIdentitySources, tenantMethodSources): the act, then whose it is, the
// auth's for the whole application and the auth's with the tenant record's name for a
// tenant. The method that ends one session is named on both sides, as its list is; the
// one that unlocks a sign-in is the whole application's alone, and the one that removes
// a person from a tenant is a tenant's alone. The methods that revoke a token and every
// token of a person are named where the application issues the auth's people tokens. A
// tenant's side of an application that declares a directories record also names the
// tenant record's methods that take its directory and set how the tenant's people enter
// (tenantdirectorytake.go, tenantdirectoryrole.go, tenantdirectoryonly.go,
// tenantdirectoryfactor.go).
func (i *identityInstance) pageMethods(tenant bool) []identityPart {
	subject := i.subject(tenant)
	parts := []identityPart{
		{"invite", "Invite" + subject + "User"},
		{"withdrawInvitation", "Withdraw" + subject + "Invitation"},
		{"resendInvitation", "Resend" + subject + "Invitation"},
		{"assignRole", "Assign" + subject + "Role"},
		{"removeRole", "Remove" + subject + "Role"},
		{"disable", "Disable" + subject + "User"},
		{"enable", "Enable" + subject + "User"},
		{"delete", "Delete" + subject + "User"},
		{"rename", "Rename" + subject + "User"},
		{"setName", "Set" + subject + "UserName"},
		{"setEmail", "Set" + subject + "UserEmail"},
		{"sendPasswordResetLink", "Send" + subject + "UserPasswordResetLink"},
		{"requirePasswordChange", "Require" + subject + "PasswordChange"},
		{"endUserSessions", "End" + subject + "UserSessions"},
		{"revokeTrustedDevices", "Revoke" + subject + "UserTrustedDevices"},
		{"unlinkIdentity", i.unlinkIdentityMethod(tenant)},
		{"removePassword", i.removePasswordMethod(tenant)},
		{"createGroup", "Create" + subject + "Group"},
		{"describeGroup", "Describe" + subject + "Group"},
		{"deleteGroup", "Delete" + subject + "Group"},
		{"addGroupMember", "Add" + subject + "GroupMember"},
		{"removeGroupMember", "Remove" + subject + "GroupMember"},
		{"giveGroupRole", "Give" + subject + "GroupRole"},
		{"takeGroupRole", "Take" + subject + "GroupRole"},
		{"endSession", i.endSessionMethod(tenant)},
	}
	if !tenant {
		parts = append(parts,
			identityPart{"unlockSignIn", "Unlock" + i.auth + "SignIn"},
			identityPart{"openSignUp", "Open" + i.auth + "SignUp"},
			identityPart{"makeInviteOnly", "Make" + i.auth + "InviteOnly"},
			identityPart{"setSelfServiceReset", "Set" + i.auth + "SelfServiceReset"},
			identityPart{"requireSecondFactor", "Require" + i.auth + "SecondFactor"},
			identityPart{"stopRequiringSecondFactor", "StopRequiring" + i.auth + "SecondFactor"},
			identityPart{"setRememberedBrowsers", "Set" + i.auth + "RememberedBrowsers"},
			identityPart{identityMethodTakeRole, i.takeRoleMethod()},
		)
		if i.invitesTenants() {
			parts = append(parts,
				identityPart{"inviteTenant", i.inviteTenantMethod()},
				identityPart{"withdrawInvitedTenant", i.withdrawInvitedTenantMethod()},
			)
		}
	}
	if i.issuesTokens {
		parts = append(parts,
			identityPart{"revokeToken", i.revokeTokenMethod(tenant)},
			identityPart{"revokeUserTokens", "Revoke" + subject + "UserTokens"},
		)
	}
	if tenant {
		parts = append(parts, identityPart{"removeFromTenant", "Remove" + subject + "User"})
	}
	if tenant && i.tenant != nil && i.tenant.directories != "" {
		parts = append(parts,
			identityPart{"takeDirectory", takeDirectoryMethodName(i.tenant.name)},
			identityPart{"openToDirectory", openToDirectoryMethodName(i.tenant.name)},
			identityPart{"makeDirectoryInviteOnly", makeInviteOnlyMethodName(i.tenant.name)},
			identityPart{"makeDirectoryOnly", makeDirectoryOnlyMethodName(i.tenant.name)},
			identityPart{"endDirectoryOnly", endDirectoryOnlyMethodName(i.tenant.name)},
			identityPart{"vouchForDirectorySecondFactor", vouchForDirectoryMethodName(i.tenant.name)},
			identityPart{"stopVouchingForDirectorySecondFactor", stopVouchingForDirectoryMethodName(i.tenant.name)},
		)
	}

	return parts
}

// tenantDirectoryOnlyWire is the tenant record's directory-only field as the wire names
// it, where the package's tenant record declares the switch; empty otherwise.
func (t *typescriptGenerator) tenantDirectoryOnlyWire() string {
	for _, res := range t.resources {
		if res.declaresDirectoryOnly() {
			return res.DirectoryOnlyField.WireName()
		}
	}

	return ""
}

// tenantSinceWire is the tenant record's field that says when a tenant was made, as the
// wire names it, where the package's tenant record marks one (@tenantSince); empty
// otherwise.
func (t *typescriptGenerator) tenantSinceWire() string {
	for _, res := range t.resources {
		if res.IsTenant && res.TenantSinceField != nil {
			return res.TenantSinceField.WireName()
		}
	}

	return ""
}

// identityOn is the descriptor's identity block for the target's outlet: every auth
// whose generated management the outlet serves, each side holding the lists and the
// methods the outlet's description carries. A side whose list of people the outlet does
// not serve is left out, and an auth with no side left is left out with it.
func (t *typescriptGenerator) identityOn(data *tsAPIData) []*tsAPIIdentity {
	resources := make(map[string]bool, len(data.Resources))
	for _, res := range data.Resources {
		resources[res.Name] = true
	}
	methods := make(map[string]bool, len(data.Methods))
	for _, method := range data.Methods {
		methods[method.Name] = true
	}

	var out []*tsAPIIdentity
	for _, inst := range t.identity {
		if !slices.Contains(inst.outlets, t.targetOutlet()) {
			continue
		}
		identity := &tsAPIIdentity{Auth: inst.auth, Label: authLabel(inst.auth), RolesFrom: strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(inst.rolesFrom())}
		sides := []bool{false}
		if inst.tenant != nil {
			identity.Tenant = inst.tenant.name
			if name := t.pluralize(inst.tenant.name); resources[name] {
				identity.TenantResource = name
				identity.TenantDirectoryOnlyField = t.tenantDirectoryOnlyWire()
				identity.TenantSinceField = t.tenantSinceWire()
			}
			sides = append(sides, true)
		}
		for _, tenant := range sides {
			side := &tsAPIIdentitySide{Scope: accesstypes.GlobalPermissionScope}
			if tenant {
				side.Scope = accesstypes.DomainPermissionScope
			}
			for _, list := range inst.pageLists(tenant) {
				if name := t.pluralize(list.Name); resources[name] {
					side.Lists = append(side.Lists, identityPart{Key: list.Key, Name: name})
				}
			}
			if len(side.Lists) == 0 || side.Lists[0].Key != identityListUsers {
				continue
			}
			for _, method := range inst.pageMethods(tenant) {
				if methods[method.Name] {
					side.Methods = append(side.Methods, method)
				}
			}
			if tenant {
				side.Sharing = t.sharingOn(inst, resources, methods)
			}
			identity.Sides = append(identity.Sides, side)
		}
		if len(identity.Sides) > 0 {
			out = append(out, identity)
		}
	}

	return out
}

// sharingOn is the sharing of each record of the instance the outlet serves, for a
// tenant's side: a record whose two lists and two methods of a person's the outlet serves,
// with the group's pair where it serves both, in the order of the instance's records.
func (t *typescriptGenerator) sharingOn(inst *identityInstance, resources, methods map[string]bool) []tsAPIRecordSharing {
	quote := strings.NewReplacer(`\`, `\\`, `'`, `\'`)
	var out []tsAPIRecordSharing
	for _, record := range inst.sharedRecords() {
		names := inst.sharing(&record)
		holders, roles := t.pluralize(names.Holders), t.pluralize(names.Roles)
		if !resources[string(record.resource)] || !resources[holders] || !resources[roles] || !methods[names.Give] || !methods[names.Take] {
			continue
		}
		one, many := t.recordWords(&record)
		entry := tsAPIRecordSharing{
			Record: string(record.resource), One: quote.Replace(one), Many: quote.Replace(many),
			Holders: holders, Roles: roles, Give: names.Give, Take: names.Take,
		}
		if names.GiveGroup != "" && methods[names.GiveGroup] && methods[names.TakeGroup] {
			entry.GiveGroup, entry.TakeGroup = names.GiveGroup, names.TakeGroup
		}
		out = append(out, entry)
	}

	return out
}

// recordWords are what a sentence calls one of the record's rows and several, as the
// collection says them of a record that holds roles (resource.RecordData).
func (t *typescriptGenerator) recordWords(record *identityHeldRecord) (one, many string) {
	for _, res := range t.resources {
		if res.Name() == record.name && res.heldRecord != nil {
			return res.heldRecord.One, res.heldRecord.Many
		}
	}

	return "", ""
}

// authLabel is the words a page shows for an Auth: its PascalCase name split into
// words, the first kept as written, the rest lowercased unless they are initialisms
// (FleetStaff gives "Fleet staff", HQStaff gives "HQ staff").
func authLabel(auth string) string {
	runes := []rune(auth)
	var words []string
	start := 0
	for i := 1; i < len(runes); i++ {
		afterLower := unicode.IsUpper(runes[i]) && !unicode.IsUpper(runes[i-1])
		beforeLower := unicode.IsUpper(runes[i]) && unicode.IsUpper(runes[i-1]) && i+1 < len(runes) && unicode.IsLower(runes[i+1])
		if afterLower || beforeLower {
			words = append(words, string(runes[start:i]))
			start = i
		}
	}
	words = append(words, string(runes[start:]))
	for i := 1; i < len(words); i++ {
		if !isInitialism(words[i]) {
			words[i] = strings.ToLower(words[i])
		}
	}

	return strings.Join(words, " ")
}

// isInitialism reports whether the word is two or more capitals and nothing else.
func isInitialism(word string) bool {
	if len(word) < 2 {
		return false
	}
	for _, r := range word {
		if !unicode.IsUpper(r) {
			return false
		}
	}

	return true
}
