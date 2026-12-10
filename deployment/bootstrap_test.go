package deployment

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/go-playground/errors/v5"
	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/accesstypes"
	database "github.com/impulseframework/impulse/resource/database/spanner"
	"github.com/impulseframework/impulse/resource/filestore"
	"github.com/impulseframework/impulse/session"
)

// recordedAccounts records each login a list creates, with whether it was handed a
// password, and the name and the email address where it was handed them (quoted, so an
// empty one shows), on the command's calls.
type recordedAccounts struct {
	r    *recordedCommand
	auth string
}

func (a *recordedAccounts) CreateSessionUser(_ context.Context, req *session.CreateUserRequest, _ ...*session.NoCustomData) (impulse.UUID, error) {
	given := []string{"no password"}
	if req.Password != nil {
		given[0] = "password " + *req.Password
	}
	if req.Name != nil {
		given = append(given, fmt.Sprintf("name %q", *req.Name))
	}
	if req.Email != nil {
		given = append(given, fmt.Sprintf("email %q", *req.Email))
	}
	a.r.calls = append(a.r.calls, fmt.Sprintf("create %s %s (%s)", a.auth, req.Username, strings.Join(given, ", ")))

	id, err := impulse.NewUUID()
	if err != nil {
		return impulse.NilUUID, errors.Wrap(err, "impulse.NewUUID()")
	}

	return id, nil
}

// recordedRoles records each membership a list gives, by where it is held, on the
// command's calls. The rest of the user manager is not called.
type recordedRoles struct {
	access.UserManager
	r    *recordedCommand
	auth string
}

func (m *recordedRoles) AddUserRoles(_ context.Context, scope accesstypes.PolicyScope, _ accesstypes.User, roles ...accesstypes.Role) error {
	where := "global"
	switch domain, ok := scope.Domain(); {
	case ok:
		where = "domain " + string(domain)
	case scope.IsEveryDomain():
		where = "every domain"
	}
	m.r.calls = append(m.r.calls, fmt.Sprintf("roles %s %v in %s", m.auth, roles, where))

	return nil
}

// tenantNames finds the two tenants the test's identities name, and no other.
type tenantNames map[string]accesstypes.Domain

func (t tenantNames) Named(name string) (accesstypes.Domain, error) {
	domain, ok := t[name]
	if !ok {
		return "", errors.Newf("no tenant is named %q", name)
	}

	return domain, nil
}

// identities is a development identities file with two lists: staff logins with
// passwords, roles held globally, in every domain and in a tenant by its name, and
// members without passwords, one holding a role in a domain the file names itself.
const identities = `{
  "users": [
    {"user": "admin", "password": "first-run", "roles": {"global": ["SuperAdministrator"], "everyDomain": ["TenantAdministrator"], "domains": {}}},
    {"user": "member", "password": "first-run", "roles": {"global": [], "everyDomain": [], "domains": {"South": ["Viewer"], "North": ["TenantAdministrator"]}}}
  ],
  "members": [
    {"user": "client", "roles": {"global": [], "everyDomain": [], "domains": {"d-7": ["Reader"]}}}
  ]
}
`

// newRecordedBootstrap is a bootstrap over a recorded command whose database is an
// emulator's, with the two lists of identities and the file written for them; tenants
// answers the staff list's tenant names, nil for none.
func newRecordedBootstrap(t *testing.T, tenants TenantNames) (*recordedCommand, *Bootstrap[*fakeData], *bytes.Buffer) {
	t.Helper()

	r := newRecordedCommand()
	recordSteps(r, nil)
	r.steps.createInstance = func(_ context.Context, project, instance string) error {
		r.calls = append(r.calls, "create instance "+project+"/"+instance)

		return nil
	}
	r.steps.createDatabase = func(_ context.Context, _, _, name string) error {
		r.calls = append(r.calls, "create database "+name)

		return nil
	}
	r.steps.emptyFileStores = func(_ context.Context, _ io.Writer, storeURLs ...string) error {
		r.calls = append(r.calls, "empty file stores "+strings.Join(storeURLs, " "))

		return nil
	}
	r.Database = func(context.Context) (database.Settings, error) {
		r.calls = append(r.calls, "database")

		return database.Settings{ProjectID: "fleet", InstanceID: "harbor-instance", DatabaseName: "harbor", EmulatorHost: "localhost:9010"}, nil
	}
	file := filepath.Join(t.TempDir(), "users.json")
	if err := os.WriteFile(file, []byte(identities), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	staff := Logins[*fakeData]{
		Key: "users", Created: "login", Named: "user", Passwords: true,
		Accounts: func(*fakeData) LoginAccounts { return &recordedAccounts{r: r, auth: "staff"} },
		Roles:    func(*fakeData) access.UserManager { return &recordedRoles{r: r, auth: "staff"} },
	}
	if tenants != nil {
		staff.Tenants = func(*fakeData) TenantNames { return tenants }
	}
	b := &Bootstrap[*fakeData]{
		Command: r.Command,
		Seeded:  "Seeded the development tenants from %s",
		Logins: []Logins[*fakeData]{
			staff,
			{
				Key: "members", Created: "member", Named: "member",
				Accounts: func(*fakeData) LoginAccounts { return &recordedAccounts{r: r, auth: "members"} },
				Roles:    func(*fakeData) access.UserManager { return &recordedRoles{r: r, auth: "members"} },
			},
		},
		out:        &out,
		identities: file,
	}

	return r, b, &out
}

// TestBootstrap_Run holds the bootstrap to its sequence over the command's steps: the
// instance and the database, the schema, the seed, the data level, each auth's roles in
// the command's order, the feature flags, then each list of the identities file in the
// bootstrap's order, a login with its password where the list carries them and its roles
// globally, in every domain, and in each domain by its key's order, a tenant found by its
// name; and to the lines it prints. It neither invites nor runs the command's own seed.
func TestBootstrap_Run(t *testing.T) {
	t.Parallel()

	r, b, out := newRecordedBootstrap(t, tenantNames{"North": "d-1", "South": "d-2"})
	if err := b.Run(t.Context()); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	want := []string{
		"database",
		"create instance fleet/harbor-instance",
		"create database harbor",
		"migrate schema",
		"seed development data",
		"open",
		"check roles staff",
		"check roles members",
		"migrate features",
		"create staff admin (password first-run)",
		"roles staff [SuperAdministrator] in global",
		"roles staff [TenantAdministrator] in every domain",
		"create staff member (password first-run)",
		"roles staff [TenantAdministrator] in domain d-1",
		"roles staff [Viewer] in domain d-2",
		"create members client (no password)",
		"roles members [Reader] in domain d-7",
		"close",
	}
	if diff := cmp.Diff(want, r.calls); diff != "" {
		t.Errorf("the bootstrap's calls (-want +got):\n%s", diff)
	}
	var lines []string
	for line := range strings.Lines(out.String()) {
		lines = append(lines, strings.TrimSuffix(line, "\n"))
	}
	if diff := cmp.Diff([]string{
		"Created instance harbor-instance",
		"Created database harbor",
		"Applied the schema migrations",
		"Seeded the development tenants from " + DevSeedSource,
		"Checked the staff auth's role policy",
		"Checked the members auth's role policy",
		"Created login admin",
		"Assigned [SuperAdministrator] to admin in the global partition",
		"Assigned [TenantAdministrator] to admin in every domain",
		"Created login member",
		"Assigned [TenantAdministrator] to member in the tenant North (d-1)",
		"Assigned [Viewer] to member in the tenant South (d-2)",
		"Created member client",
		"Assigned [Reader] to client in domain d-7",
	}, lines); diff != "" {
		t.Errorf("the bootstrap's lines (-want +got):\n%s", diff)
	}
}

// TestBootstrap_Run_namesAndAddresses holds the bootstrap to creating each login with the
// name and the email address its entry gives, in a list with passwords and in one
// without: each as the file writes it, an empty one and one with space around it too,
// and none where the entry leaves the member out or gives it as null.
func TestBootstrap_Run_namesAndAddresses(t *testing.T) {
	t.Parallel()

	r, b, _ := newRecordedBootstrap(t, nil)
	b.identities = filepath.Join(t.TempDir(), "users.json")
	if err := os.WriteFile(b.identities, []byte(`{
  "users": [
    {"user": "ada", "password": "first-run", "name": "Ada Lovelace", "email": "ada@example.com"},
    {"user": "grace", "password": "first-run", "name": "Grace Hopper"},
    {"user": "alan", "password": "first-run", "email": "alan@example.com"},
    {"user": "edsger", "password": "first-run"},
    {"user": "dennis", "password": "first-run", "name": null, "email": null},
    {"user": "blank", "password": "first-run", "name": "", "email": ""},
    {"user": "barbara", "password": "first-run", "name": "  Barbara Liskov  ", "email": " barbara@example.com "}
  ],
  "members": [
    {"user": "hedy", "name": "Hedy Lamarr", "email": "hedy@example.com"}
  ]
}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := b.Run(t.Context()); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	var created []string
	for _, call := range r.calls {
		if strings.HasPrefix(call, "create staff ") || strings.HasPrefix(call, "create members ") {
			created = append(created, call)
		}
	}
	want := []string{
		`create staff ada (password first-run, name "Ada Lovelace", email "ada@example.com")`,
		`create staff grace (password first-run, name "Grace Hopper")`,
		`create staff alan (password first-run, email "alan@example.com")`,
		`create staff edsger (password first-run)`,
		`create staff dennis (password first-run)`,
		`create staff blank (password first-run, name "", email "")`,
		`create staff barbara (password first-run, name "  Barbara Liskov  ", email " barbara@example.com ")`,
		`create members hedy (no password, name "Hedy Lamarr", email "hedy@example.com")`,
	}
	if diff := cmp.Diff(want, created); diff != "" {
		t.Errorf("the accounts the bootstrap created (-want +got):\n%s", diff)
	}
}

// TestBootstrap_Run_refusals holds what the bootstrap refuses and where it stops: a
// database that is not an emulator's before it creates anything, a tenant no tenant is
// named, a list with no session API, and no seed line where Seeded is empty.
func TestBootstrap_Run_refusals(t *testing.T) {
	t.Parallel()

	t.Run("a database that is not an emulator's is refused before anything is called", func(t *testing.T) {
		t.Parallel()

		r, b, out := newRecordedBootstrap(t, nil)
		r.Database = func(context.Context) (database.Settings, error) {
			r.calls = append(r.calls, "database")

			return database.Settings{ProjectID: "fleet", InstanceID: "harbor-instance", DatabaseName: "harbor"}, nil
		}
		err := b.Run(t.Context())
		if want := "SPANNER_EMULATOR_HOST must be set: the bootstrap only targets a Spanner emulator"; err == nil || errors.Cause(err).Error() != want {
			t.Errorf("Run() error = %v, want %q", err, want)
		}
		if diff := cmp.Diff([]string{"database"}, r.calls); diff != "" {
			t.Errorf("the bootstrap called more than the settings (-want +got):\n%s", diff)
		}
		if out.Len() != 0 {
			t.Errorf("the bootstrap printed %q", out.String())
		}
	})

	t.Run("a tenant name no tenant carries stops the run", func(t *testing.T) {
		t.Parallel()

		r, b, _ := newRecordedBootstrap(t, tenantNames{"North": "d-1"})
		err := b.Run(t.Context())
		if err == nil || !strings.Contains(err.Error(), "resource.TenantRoster.Named(): user member") || !strings.Contains(errors.Cause(err).Error(), `no tenant is named "South"`) {
			t.Errorf("Run() error = %v, want the tenant's name and the user's", err)
		}
		if last := r.calls[len(r.calls)-2]; last != "roles staff [TenantAdministrator] in domain d-1" {
			t.Errorf("the last membership given = %q, want North's, the one before the refused name", last)
		}
	})

	t.Run("a list with no session API is refused", func(t *testing.T) {
		t.Parallel()

		_, b, _ := newRecordedBootstrap(t, nil)
		b.Logins[1].Accounts = nil
		if err := b.Run(t.Context()); err == nil || !strings.Contains(err.Error(), `the bootstrap's logins under "members" were given no Accounts or no Roles`) {
			t.Errorf("Run() error = %v", err)
		}
	})

	t.Run("no Command", func(t *testing.T) {
		t.Parallel()

		if err := (&Bootstrap[*fakeData]{}).Run(t.Context()); err == nil || errors.Cause(err).Error() != "the bootstrap was given no Command: set deployment.Bootstrap.Command" {
			t.Errorf("Run() error = %v", err)
		}
	})

	t.Run("no seed line where Seeded is empty, and the domains a file names itself", func(t *testing.T) {
		t.Parallel()

		_, b, out := newRecordedBootstrap(t, nil)
		b.Seeded = ""
		if err := b.Run(t.Context()); err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if strings.Contains(out.String(), "Seeded") {
			t.Errorf("the bootstrap printed a seed line:\n%s", out.String())
		}
		if !strings.Contains(out.String(), "Assigned [TenantAdministrator] to member in domain North\n") {
			t.Errorf("the bootstrap did not give the domain the file names itself:\n%s", out.String())
		}
	})
}

// TestBootstrap_Run_ownSteps holds the application's two steps of the bootstrap to their
// places: the file stores it names are emptied after the schema migrations and before the
// development seed, and its step after the logins runs last, with the open data level and
// the writer the bootstrap prints on; an error of either stops the run and is the error
// returned, and a bootstrap that sets neither runs neither.
func TestBootstrap_Run_ownSteps(t *testing.T) {
	t.Parallel()

	withSteps := func(t *testing.T, storesErr, afterErr error) (*recordedCommand, *Bootstrap[*fakeData], *bytes.Buffer) {
		t.Helper()

		r, b, out := newRecordedBootstrap(t, tenantNames{"North": "d-1", "South": "d-2"})
		b.FileStores = func(context.Context) ([]string, error) {
			r.calls = append(r.calls, "file stores")

			return []string{"file:///tmp/files", "gs://bucket"}, storesErr
		}
		b.AfterLogins = func(_ context.Context, data *fakeData, w io.Writer) error {
			r.calls = append(r.calls, "after logins")
			if data == nil {
				t.Error("AfterLogins was handed no data level")
			}
			_, _ = io.WriteString(w, "Seeded the cast\n")

			return afterErr
		}

		return r, b, out
	}

	t.Run("in their places", func(t *testing.T) {
		t.Parallel()

		r, b, out := withSteps(t, nil, nil)
		if err := b.Run(t.Context()); err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		want := []string{"database", "create instance fleet/harbor-instance", "create database harbor", "migrate schema", "file stores", "empty file stores file:///tmp/files gs://bucket", "seed development data", "open"}
		if diff := cmp.Diff(want, r.calls[:len(want)]); diff != "" {
			t.Errorf("the bootstrap's first calls (-want +got):\n%s", diff)
		}
		if got := r.calls[len(r.calls)-2:]; !slices.Equal(got, []string{"after logins", "close"}) {
			t.Errorf("the bootstrap's last calls = %q, want the step after the logins, then the close", got)
		}
		if !strings.HasSuffix(out.String(), "Assigned [Reader] to client in domain d-7\nSeeded the cast\n") {
			t.Errorf("the step after the logins did not print last on the bootstrap's writer:\n%s", out.String())
		}
	})

	t.Run("an error of the file stores stops the run before the seed", func(t *testing.T) {
		t.Parallel()

		refused := errors.New("no settings")
		r, b, _ := withSteps(t, refused, nil)
		if err := b.Run(t.Context()); !errors.Is(err, refused) {
			t.Errorf("Run() error = %v, want the file stores' own", err)
		}
		if slices.Contains(r.calls, "seed development data") || slices.Contains(r.calls, "empty file stores file:///tmp/files gs://bucket") {
			t.Errorf("the bootstrap went on after the file stores' error: %q", r.calls)
		}
	})

	t.Run("an error of the step after the logins is the run's", func(t *testing.T) {
		t.Parallel()

		refused := fmt.Errorf("no cast for %s", "staff")
		_, b, _ := withSteps(t, nil, refused)
		if err := b.Run(t.Context()); err == nil || err.Error() != refused.Error() {
			t.Errorf("Run() error = %v, want the step's own, as it is", err)
		}
	})

	t.Run("neither set runs neither", func(t *testing.T) {
		t.Parallel()

		r, b, _ := newRecordedBootstrap(t, nil)
		if err := b.Run(t.Context()); err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		for _, call := range r.calls {
			if strings.HasPrefix(call, "empty file stores") {
				t.Errorf("the bootstrap emptied file stores it was given none of: %q", call)
			}
		}
	})
}

// TestEmptyFileStores empties two directory stores, each holding objects, and leaves a
// store of another scheme between them unopened: a bucket the test has no credential for
// would refuse an opening.
func TestEmptyFileStores(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	var dirs []string
	for i, count := range []int{2, 3} {
		storeURL := filestore.SchemeDir + "://" + t.TempDir()
		store, err := filestore.Open(ctx, storeURL)
		if err != nil {
			t.Fatalf("filestore.Open() error = %v", err)
		}
		for n := range count {
			if err := store.Put(ctx, fmt.Sprintf("files/%d/%d.txt", i, n), "text/plain", strings.NewReader("kept")); err != nil {
				t.Fatalf("Put() error = %v", err)
			}
		}
		_ = store.Close()
		dirs = append(dirs, storeURL)
	}

	var out bytes.Buffer
	if err := EmptyFileStores(ctx, &out, dirs[0], "gs://a-bucket-nobody-may-open", dirs[1]); err != nil {
		t.Fatalf("EmptyFileStores() error = %v", err)
	}
	if want := "Emptied the file store " + dirs[0] + " (2 objects)\nEmptied the file store " + dirs[1] + " (3 objects)\n"; out.String() != want {
		t.Errorf("EmptyFileStores() printed %q, want %q", out.String(), want)
	}
	for _, storeURL := range dirs {
		store, err := filestore.Open(ctx, storeURL)
		if err != nil {
			t.Fatalf("filestore.Open() error = %v", err)
		}
		for obj, err := range store.Objects(ctx) {
			if err != nil {
				t.Fatalf("Objects() error = %v", err)
			}
			t.Errorf("%s still holds %s", storeURL, obj.Key)
		}
		_ = store.Close()
	}
}
