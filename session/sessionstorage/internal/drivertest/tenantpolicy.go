package drivertest

import (
	"context"
	"strings"
	"testing"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/signin"
)

// The tenant policy on both backends, through the real sign-in flow: the person's
// memberships come from a role store, and each tenant's declaration is read by the
// application's reader in the sign-in's transaction, from the HookRecords table.

// roleStore stands in for the access library's user manager: the memberships each
// user holds, under the name the permission store gives a person, the id of their
// account. The tenant policy reads memberships and never writes them, so every write
// is an error.
type roleStore struct {
	held map[accesstypes.User]accesstypes.RoleCollection
	// administers are the tenants each user administers, as the access library
	// answers it from the roles the application names: nobody's unless a case says so.
	administers map[accesstypes.User][]accesstypes.Domain
}

// TenantsAdministered answers the tenants the store was told the user administers.
func (s *roleStore) TenantsAdministered(_ context.Context, user accesstypes.User) ([]accesstypes.Domain, error) {
	return s.administers[user], nil
}

func (s *roleStore) UserRoles(_ context.Context, user accesstypes.User, scopes ...accesstypes.PolicyScope) (accesstypes.RoleCollection, error) {
	if len(scopes) > 0 {
		return nil, errors.Newf("the tenant policy reads every membership the user holds, not %v", scopes)
	}

	return s.held[user], nil
}

func (s *roleStore) ResolveRole(context.Context, accesstypes.PolicyScope, string) (accesstypes.Role, bool, error) {
	return "", false, errors.New("the tenant policy never resolves a role")
}

func (s *roleStore) RoleNames(context.Context, accesstypes.PolicyScope) ([]accesstypes.Role, error) {
	return nil, errors.New("the tenant policy never lists the roles")
}

func (s *roleStore) AddUserRoles(context.Context, accesstypes.PolicyScope, accesstypes.User, ...accesstypes.Role) error {
	return errors.New("the tenant policy never writes a membership")
}

func (s *roleStore) DeleteUserRoles(context.Context, accesstypes.PolicyScope, accesstypes.User, ...accesstypes.Role) error {
	return errors.New("the tenant policy never removes a membership")
}

// The HookRecords row a tenant's declaration is kept in: the key names the tenant, and
// the value lists its directories as method:connection, the directory-only mark and
// the disabled mark, comma-separated.
const (
	declarationKeyPrefix = "tenant:"
	directoryOnlyMark    = "directory-only"
	disabledMark         = "disabled"
)

// declarationValue renders d as the value readDeclaration parses back.
func declarationValue(d *signin.TenantDeclaration) string {
	parts := make([]string, 0, len(d.Directories)+2)
	for _, directory := range d.Directories {
		parts = append(parts, string(directory.Method)+":"+directory.Connection)
	}
	if d.DirectoryOnly {
		parts = append(parts, directoryOnlyMark)
	}
	if d.Disabled {
		parts = append(parts, disabledMark)
	}

	return strings.Join(parts, ",")
}

// readDeclaration is the application's reader of a tenant's declaration, over the
// hook's transaction: the row recorded under the tenant, parsed back, or nil when the
// tenant declares nothing. A row that records nothing is an empty declaration.
func readDeclaration(ctx context.Context, tx HookTx, tenant accesstypes.Domain) (*signin.TenantDeclaration, error) {
	value, found, err := tx.Recorded(ctx, declarationKeyPrefix+string(tenant))
	if err != nil {
		return nil, errors.Wrap(err, "HookTx.Recorded()")
	}
	if !found {
		return nil, nil
	}

	d := &signin.TenantDeclaration{}
	for part := range strings.SplitSeq(value, ",") {
		switch part {
		case "":
			continue
		case directoryOnlyMark:
			d.DirectoryOnly = true

			continue
		case disabledMark:
			d.Disabled = true

			continue
		}
		method, connection, ok := strings.Cut(part, ":")
		if !ok {
			return nil, errors.Newf("declaration %q of tenant %q: %q is neither a directory nor a mark", value, tenant, part)
		}
		d.Directories = append(d.Directories, signin.Directory{Method: sessioninfo.AuthMethod(method), Connection: connection})
	}

	return d, nil
}

// testTenantAdministratorsWayIn runs the administrators' way into a directory-only
// tenant through the real sign-in flow: the tenant's administrator who signs in with a
// password is held for the library's mailed code instead of being refused, and the
// session is inserted once the completion carries it and never on another factor; a
// member is refused as before; and the application's own rule, chained after the
// tenant policy, is still asked of a person the policy holds, and its refusal stands.
func testTenantAdministratorsWayIn(_ context.Context, t *testing.T, h *AuthHarness) {
	const jane = "jane@lakeside.edu"
	lakesideScope := accesstypes.DomainPolicyScope("lakeside")
	directoryOnly := map[accesstypes.Domain]*signin.TenantDeclaration{
		"lakeside": {Directories: []signin.Directory{{Method: sessioninfo.MethodWorkOS, Connection: "conn_lakeside"}}, DirectoryOnly: true},
	}
	refuses := func(ctx context.Context, tx HookTx, req *sessioninfo.NewSessionRequest) (*signin.Decision, error) {
		if err := tx.Record(ctx, "chained:"+req.Username, "asked"); err != nil {
			return nil, errors.Wrap(err, "HookTx.Record()")
		}

		return signin.Deny("app_denied"), nil
	}

	tests := []struct {
		name string
		// administers says jane administers Lakeside; otherwise she is a member of it.
		administers bool
		// then is the application's own rule chained after the tenant policy.
		then func(ctx context.Context, tx HookTx, req *sessioninfo.NewSessionRequest) (*signin.Decision, error)
		// completion are the events of the step-up the test completes the held sign-in
		// with, after the password's; none leaves the sign-in as the first answer.
		completion []sessioninfo.AuthEvent
		// wantHeld says the last answer is a wait for the mailed code; wantCode a
		// refusal; neither a session.
		wantHeld    bool
		wantCode    sessioninfo.LoginRefusalCode
		wantCause   error
		wantChained bool
	}{
		{
			name:        "the administrator of a directory-only tenant who signs in with a password is held for the mailed code",
			administers: true,
			wantHeld:    true,
		},
		{
			name:        "the completion that carries the mailed code establishes the session",
			administers: true,
			completion:  []sessioninfo.AuthEvent{{Method: sessioninfo.MethodEmailCode}},
		},
		{
			name:        "a completion by another factor is held for the mailed code again",
			administers: true,
			completion:  []sessioninfo.AuthEvent{{Method: "sms-code"}},
			wantHeld:    true,
		},
		{
			name:      "a member with a password is refused with directory_only",
			wantCode:  sessioninfo.RefusedDirectoryOnly,
			wantCause: signin.ErrDirectoryOnly,
		},
		{
			name:        "the application's own rule is asked of an administrator the tenant policy holds, and its refusal stands",
			administers: true,
			then:        refuses,
			wantCode:    "app_denied",
			wantCause:   signin.ErrSignInDenied,
			wantChained: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()

			roles := &roleStore{held: map[accesstypes.User]accesstypes.RoleCollection{}, administers: map[accesstypes.User][]accesstypes.Domain{}}
			policy := signin.TenantPolicy(roles, readDeclaration)
			if tt.then != nil {
				policy = policy.Then(tt.then)
			}
			in := h.New(ctx, t, AuthWithAppTables, AuthConfig{Auth: true, AuthEvents: true, Policy: policy})
			for tenant, declaration := range directoryOnly {
				h.Record(ctx, t, in.Raw, declarationKeyPrefix+string(tenant), declarationValue(declaration))
			}
			user := passwordUser(ctx, t, in.Driver, jane)
			person := accesstypes.User(user.ID.String())
			roles.held[person] = accesstypes.RoleCollection{lakesideScope: {"Member"}}
			if tt.administers {
				roles.held[person] = accesstypes.RoleCollection{lakesideScope: {"TenantAdministrator"}}
				roles.administers[person] = []accesstypes.Domain{"lakeside"}
			}

			// Jane's account signs in through Lakeside's directory too, and the instance
			// sets no directory admission: the policy is told no directory.
			mustLink(ctx, t, in.Driver, user.ID, lakeside("idp_jane"))

			req, err := passwordSignIn(ctx, in, user, sessioninfo.ReasonLogin)
			if req.User == nil || len(req.User.Directories) != 0 {
				t.Errorf("the sign-in's user = %+v, want one with no directories on an Auth that sets no directory admission", req.User)
			}
			if tt.completion != nil {
				assertHeldForCode(t, err)
				err = signInRequest(ctx, in, &sessioninfo.NewSessionRequest{
					Reason: sessioninfo.ReasonStepUp, Username: user.Username, UserID: user.ID,
					Identity:   &sessioninfo.Identity{Method: sessioninfo.MethodPassword, Subject: user.ID.String()},
					AuthEvents: append([]sessioninfo.AuthEvent{{Method: sessioninfo.MethodPassword}}, tt.completion...),
				})
			}

			switch {
			case tt.wantHeld:
				assertHeldForCode(t, err)
			case tt.wantCode != "":
				assertRefused(t, err, tt.wantCode, tt.wantCause)
			case err != nil:
				t.Errorf("sign-in error = %v (code %q), want a session", err, sessioninfo.LoginRefusalCodeOf(err))
			}
			if _, asked := h.Recorded(ctx, t, in.Raw, "chained:"+jane); asked != tt.wantChained {
				t.Errorf("the application's own rule asked = %v, want %v", asked, tt.wantChained)
			}
		})
	}
}

// assertHeldForCode fails unless err is a sign-in held for the library's mailed code
// and nothing else.
func assertHeldForCode(t *testing.T, err error) {
	t.Helper()

	var wait *signin.PendingSignInError
	if !errors.As(err, &wait) {
		t.Fatalf("sign-in error = %v, want the sign-in held for a second factor", err)
	}
	if wait.Reason != sessioninfo.PendingMFA {
		t.Errorf("pending reason = %q, want %q", wait.Reason, sessioninfo.PendingMFA)
	}
	if len(wait.Factors) != 1 || wait.Factors[0] != sessioninfo.MethodEmailCode {
		t.Errorf("pending factors = %v, want the mailed code alone", wait.Factors)
	}
}

func testTenantPolicy(_ context.Context, t *testing.T, h *AuthHarness) {
	const jane = "jane@lakeside.edu"
	global := accesstypes.GlobalPolicyScope()
	lakesideScope := accesstypes.DomainPolicyScope("lakeside")
	riversideScope := accesstypes.DomainPolicyScope("riverside")
	member := []accesstypes.Role{"Member"}
	lakesideDirectory := signin.Directory{Method: sessioninfo.MethodWorkOS, Connection: "conn_lakeside"}
	riversideDirectory := signin.Directory{Method: sessioninfo.MethodWorkOS, Connection: "conn_riverside"}
	// chained is the application's own rule, chained after the tenant policy: it
	// records that it was asked and denies with its own code.
	chained := func(ctx context.Context, tx HookTx, req *sessioninfo.NewSessionRequest) (*signin.Decision, error) {
		if err := tx.Record(ctx, "chained:"+req.Username, "asked"); err != nil {
			return nil, errors.Wrap(err, "HookTx.Record()")
		}

		return signin.Deny("app_denied"), nil
	}

	tests := []struct {
		name string
		// held are jane's memberships, held under the id of her account, declared the
		// tenants' declarations.
		held     accesstypes.RoleCollection
		declared map[accesstypes.Domain]*signin.TenantDeclaration
		// password signs jane in by password; otherwise through her Lakeside WorkOS
		// identity, linked beforehand.
		password bool
		opts     []signin.TenantPolicyOption
		// then is the application's own rule chained after the tenant policy, nil for
		// none.
		then func(ctx context.Context, tx HookTx, req *sessioninfo.NewSessionRequest) (*signin.Decision, error)
		// wantCode and wantCause are the refusal; none means the sign-in is allowed.
		wantCode  sessioninfo.LoginRefusalCode
		wantCause error
		// wantChained says whether the application's own rule was asked.
		wantChained bool
	}{
		{
			name: "a global role admits a sign-in through a directory no tenant declares",
			held: accesstypes.RoleCollection{global: {"Administrator"}},
		},
		{
			name:      "a member of no tenant is refused with no_tenant",
			wantCode:  sessioninfo.RefusedNoTenant,
			wantCause: signin.ErrNoTenant,
		},
		{
			name: "a member of no tenant is admitted with AdmitWithoutTenant",
			opts: []signin.TenantPolicyOption{signin.AdmitWithoutTenant()},
		},
		{
			name: "a sign-in through the directory of a directory-only tenant of the person is admitted: the reader reads the declaration in the sign-in's transaction",
			held: accesstypes.RoleCollection{lakesideScope: member, riversideScope: member},
			declared: map[accesstypes.Domain]*signin.TenantDeclaration{
				"lakeside":  {DirectoryOnly: true},
				"riverside": {Directories: []signin.Directory{lakesideDirectory}, DirectoryOnly: true},
			},
		},
		{
			name:     "a sign-in through a directory no tenant of the person has is admitted by a tenant that is not directory only",
			held:     accesstypes.RoleCollection{lakesideScope: member, riversideScope: member},
			declared: map[accesstypes.Domain]*signin.TenantDeclaration{"lakeside": {Directories: []signin.Directory{riversideDirectory}, DirectoryOnly: true}},
		},
		{
			name: "a sign-in through a directory is refused with connection_not_in_tenant when every tenant of the person is directory only and none has it",
			held: accesstypes.RoleCollection{lakesideScope: member, riversideScope: member},
			declared: map[accesstypes.Domain]*signin.TenantDeclaration{
				"lakeside":  {Directories: []signin.Directory{riversideDirectory}, DirectoryOnly: true},
				"riverside": {DirectoryOnly: true},
			},
			wantCode:  sessioninfo.RefusedConnectionNotInTenant,
			wantCause: signin.ErrConnectionNotInTenant,
		},
		{
			name:     "a password is admitted when one of the person's tenants admits its people other than through its directory",
			held:     accesstypes.RoleCollection{lakesideScope: member, riversideScope: member},
			declared: map[accesstypes.Domain]*signin.TenantDeclaration{"lakeside": {Directories: []signin.Directory{lakesideDirectory}, DirectoryOnly: true}},
			password: true,
		},
		{
			name: "a password is refused with directory_only when every tenant of the person is directory only",
			held: accesstypes.RoleCollection{lakesideScope: member, riversideScope: member},
			declared: map[accesstypes.Domain]*signin.TenantDeclaration{
				"lakeside":  {Directories: []signin.Directory{lakesideDirectory}, DirectoryOnly: true},
				"riverside": {DirectoryOnly: true},
			},
			password:  true,
			wantCode:  sessioninfo.RefusedDirectoryOnly,
			wantCause: signin.ErrDirectoryOnly,
		},
		{
			name:      "a member whose only tenant is disabled is refused a password with no_tenant, as a member of no tenant is",
			held:      accesstypes.RoleCollection{lakesideScope: member},
			declared:  map[accesstypes.Domain]*signin.TenantDeclaration{"lakeside": {Disabled: true}},
			password:  true,
			wantCode:  sessioninfo.RefusedNoTenant,
			wantCause: signin.ErrNoTenant,
		},
		{
			name:     "a member whose only tenant is disabled is admitted by password with AdmitWithoutTenant, as a member of no tenant is",
			held:     accesstypes.RoleCollection{lakesideScope: member},
			declared: map[accesstypes.Domain]*signin.TenantDeclaration{"lakeside": {Disabled: true}},
			password: true,
			opts:     []signin.TenantPolicyOption{signin.AdmitWithoutTenant()},
		},
		{
			name:     "a disabled tenant is passed over: a password is admitted by the person's other tenant, which declares nothing",
			held:     accesstypes.RoleCollection{lakesideScope: member, riversideScope: member},
			declared: map[accesstypes.Domain]*signin.TenantDeclaration{"lakeside": {Disabled: true}},
			password: true,
		},
		{
			name:        "the application's own rule is asked after the tenant policy allows, and its answer is the decision",
			held:        accesstypes.RoleCollection{lakesideScope: member},
			declared:    map[accesstypes.Domain]*signin.TenantDeclaration{"lakeside": {Directories: []signin.Directory{lakesideDirectory}}},
			then:        chained,
			wantCode:    "app_denied",
			wantCause:   signin.ErrSignInDenied,
			wantChained: true,
		},
		{
			name:      "the application's own rule is not asked after the tenant policy denies",
			then:      chained,
			wantCode:  sessioninfo.RefusedNoTenant,
			wantCause: signin.ErrNoTenant,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()

			// A membership held under jane's username is nobody's: the policy reads the
			// person by the id of their account, so this one, which would admit every
			// sign-in here, decides none of them.
			roles := &roleStore{held: map[accesstypes.User]accesstypes.RoleCollection{jane: {global: {"Administrator"}}}}
			policy := signin.TenantPolicy(roles, readDeclaration, tt.opts...)
			if tt.then != nil {
				policy = policy.Then(tt.then)
			}
			in := h.New(ctx, t, AuthWithAppTables, AuthConfig{Auth: true, Policy: policy})
			for tenant, declaration := range tt.declared {
				h.Record(ctx, t, in.Raw, declarationKeyPrefix+string(tenant), declarationValue(declaration))
			}
			user := passwordUser(ctx, t, in.Driver, jane)
			roles.held[accesstypes.User(user.ID.String())] = tt.held

			var err error
			if tt.password {
				_, err = passwordSignIn(ctx, in, user, sessioninfo.ReasonLogin)
			} else {
				mustLink(ctx, t, in.Driver, user.ID, lakeside("idp_jane"))
				_, _, err = signIn(ctx, in, lakeside("idp_jane"), sessioninfo.ReasonLogin)
			}

			if tt.wantCode == "" {
				if err != nil {
					t.Errorf("sign-in error = %v (code %q), want allowed", err, sessioninfo.LoginRefusalCodeOf(err))
				}
			} else {
				assertRefused(t, err, tt.wantCode, tt.wantCause)
				if !errors.Is(err, signin.ErrSignInDenied) {
					t.Errorf("sign-in error = %v, want ErrSignInDenied in the chain too", err)
				}
			}
			if _, asked := h.Recorded(ctx, t, in.Raw, "chained:"+jane); asked != tt.wantChained {
				t.Errorf("the application's own rule asked = %v, want %v", asked, tt.wantChained)
			}
		})
	}
}
