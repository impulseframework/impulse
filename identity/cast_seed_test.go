package identity

import (
	"bytes"
	"context"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/httpio"
	"github.com/impulseframework/impulse/session"
	"github.com/impulseframework/impulse/session/sessionstorage"
)

// castRoleFile defines Administrator for the whole application and TenantAdministrator
// in a tenant.
const castRoleFile = `{
  "auth": "staff",
  "roles": {
    "global": [{"name": "Administrator", "description": "Administers the application."}],
    "domain": [{"name": "TenantAdministrator", "description": "Administers a tenant."}]
  }
}`

// fakeCastAccounts holds accounts by id and by login, and records each call in order.
type fakeCastAccounts struct {
	byID    map[impulse.UUID]string
	byLogin map[string]impulse.UUID
	// createErr is what CreateSessionUser answers, and createdAnyway makes the login
	// exist after it failed, as another instance's create would.
	createErr     error
	createdAnyway bool
	calls         *[]string
}

func (f *fakeCastAccounts) User(_ context.Context, userID impulse.UUID) (*sessionstorage.SessionUser, error) {
	if login, ok := f.byID[userID]; ok {
		return &sessionstorage.SessionUser{ID: userID, Username: login}, nil
	}

	return nil, httpio.NewNotFound()
}

func (f *fakeCastAccounts) UserByUsername(_ context.Context, username string) (*sessionstorage.SessionUser, error) {
	if id, ok := f.byLogin[username]; ok {
		return &sessionstorage.SessionUser{ID: id, Username: username}, nil
	}

	return nil, httpio.NewNotFound()
}

func (f *fakeCastAccounts) CreateSessionUser(_ context.Context, req *session.CreateUserRequest, _ ...*session.NoCustomData) (impulse.UUID, error) {
	*f.calls = append(*f.calls, "create "+req.Username)
	if f.createErr != nil {
		if f.createdAnyway {
			f.byLogin[req.Username] = req.ID.UUID
		}

		return impulse.UUID{}, f.createErr
	}
	f.byID[req.ID.UUID] = req.Username
	f.byLogin[req.Username] = req.ID.UUID

	return req.ID.UUID, nil
}

// fakeCastRoles holds the roles each account holds by where, and records each role
// given in order.
type fakeCastRoles struct {
	held  map[accesstypes.User]accesstypes.RoleCollection
	calls *[]string
}

func (f *fakeCastRoles) UserRoles(_ context.Context, user accesstypes.User, scopes ...accesstypes.PolicyScope) (accesstypes.RoleCollection, error) {
	held := accesstypes.RoleCollection{}
	for _, scope := range scopes {
		held[scope] = slices.Clone(f.held[user][scope])
	}

	return held, nil
}

func (f *fakeCastRoles) AddUserRoles(_ context.Context, scope accesstypes.PolicyScope, user accesstypes.User, roles ...accesstypes.Role) error {
	if f.held[user] == nil {
		f.held[user] = accesstypes.RoleCollection{}
	}
	for _, role := range roles {
		*f.calls = append(*f.calls, "give "+string(role))
		f.held[user][scope] = append(f.held[user][scope], role)
	}

	return nil
}

// TestCastSeed_Seed holds the seed of a persona cast: a persona with no account is given
// its roles and then created, and counted, a super administrator's role in the global
// partition though no role file defines it; one whose seeded account exists is given only
// the roles it lacks, each said, and is not counted; a login another account holds is
// left alone; a role the role file does not define is refused in its sentence; a seed
// handed no writer refuses; and a create that fails is the seed's error, whoever holds
// the login after it.
func TestCastSeed_Seed(t *testing.T) {
	t.Parallel()
	const pat = `{"personas": [{"login": "pat", "name": "Pat Doe", "email": "pat@example.com", "roles": ["Administrator", "TenantAdministrator"]}]}`
	patID := session.SeedUserID("staff", "pat")
	patUser := accesstypes.User(patID.String())
	tests := []struct {
		name string
		// cast is the cast file, out the writer handed (a buffer when nil and noWriter
		// unset).
		cast     string
		noWriter bool
		// accounts and held are what stands before the seed.
		accounts map[impulse.UUID]string
		held     accesstypes.RoleCollection
		// createErr fails the create; createdAnyway makes the login exist after it.
		createErr     error
		createdAnyway bool
		wantCreated   int
		wantCalls     []string
		wantSaid      string
		wantErr       string
	}{
		{
			name: "a persona with no account is given its roles, then created, and counted", cast: pat,
			wantCreated: 1, wantCalls: []string{"give Administrator", "give TenantAdministrator", "create pat"},
			wantSaid: "Gave the staff auth's persona pat the role Administrator\nGave the staff auth's persona pat the role TenantAdministrator in every tenant domain\n",
		},
		{
			name: "a persona seeded earlier is given only the roles it lacks, and is not counted", cast: pat,
			accounts: map[impulse.UUID]string{patID: "pat"}, held: accesstypes.RoleCollection{accesstypes.GlobalPolicyScope(): {"Administrator"}},
			wantCalls: []string{"give TenantAdministrator"},
			wantSaid:  "Gave the staff auth's persona pat the role TenantAdministrator in every tenant domain\n",
		},
		{
			name: "a persona the cast names a super administrator holds the framework's role in the global partition", cast: `{"personas": [{"login": "pat", "roles": ["SuperAdministrator"]}]}`,
			wantCreated: 1, wantCalls: []string{"give SuperAdministrator", "create pat"},
			wantSaid: "Gave the staff auth's persona pat the role SuperAdministrator\n",
		},
		{
			name: "a login another account holds is left alone", cast: pat,
			accounts: map[impulse.UUID]string{impulse.Must(impulse.NewUUID()): "pat"},
		},
		{
			name: "a role the role file does not define is refused", cast: `{"personas": [{"login": "pat", "roles": ["Harbormaster"]}]}`,
			wantErr: `cast.json: the persona pat holds the role "Harbormaster", which the staff auth's role file does not define`,
		},
		{
			name: "a seed handed no writer refuses", cast: pat, noWriter: true,
			wantErr: "the cast's seed was handed no writer to say the roles it gives on: hand it the command's output, or io.Discard to say nothing",
		},
		{
			name: "a create that fails is the seed's error, though the login exists after it", cast: pat,
			createErr: errors.New("the store refused the account"), createdAnyway: true,
			wantCalls: []string{"give Administrator", "give TenantAdministrator", "create pat"},
			wantSaid:  "Gave the staff auth's persona pat the role Administrator\nGave the staff auth's persona pat the role TenantAdministrator in every tenant domain\n",
			wantErr:   "the store refused the account",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var calls []string
			accounts := &fakeCastAccounts{byID: map[impulse.UUID]string{}, byLogin: map[string]impulse.UUID{}, createErr: tt.createErr, createdAnyway: tt.createdAnyway, calls: &calls}
			for id, login := range tt.accounts {
				accounts.byID[id], accounts.byLogin[login] = login, id
			}
			roles := &fakeCastRoles{held: map[accesstypes.User]accesstypes.RoleCollection{}, calls: &calls}
			if tt.held != nil {
				roles.held[patUser] = tt.held
			}
			seed := &CastSeed{Auth: "staff", Roles: access.RoleFile(castRoleFile), Accounts: accounts, Users: roles}
			var said bytes.Buffer
			var out io.Writer = &said
			if tt.noWriter {
				out = nil
			}
			created, err := seed.Seed(t.Context(), out, []byte(tt.cast))
			switch {
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Errorf("Seed() error = %v, want %q", err, tt.wantErr)
			case tt.wantErr == "" && err != nil:
				t.Errorf("Seed() error = %v", err)
			}
			if created != tt.wantCreated {
				t.Errorf("Seed() created %d, want %d", created, tt.wantCreated)
			}
			if !slices.Equal(calls, tt.wantCalls) {
				t.Errorf("Seed() called %q, want %q", calls, tt.wantCalls)
			}
			if got := said.String(); got != tt.wantSaid {
				t.Errorf("Seed() said %q, want %q", got, tt.wantSaid)
			}
		})
	}
}
