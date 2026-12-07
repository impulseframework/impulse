package accesstest_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/access/accesstest"
	"github.com/impulseframework/impulse/access/internal/storetest"
	"github.com/impulseframework/impulse/access/postgresstore"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/db"
)

// servedRoles carries a global role with a grant that names two fields and a conditional
// grant beside it, and a role held in a domain.
const servedRoles = `{
  "roles": {
    "global": [
      {"name": "Auditor", "description": "Reads the missions.", "permissions": {
        "List": [{"resource": "Missions", "fields": ["title", "hazard"]}],
        "Read": [{"resource": "Missions", "condition": "hazard = 1"}]
      }}
    ],
    "domain": [
      {"name": "Cadet", "description": "Flies the wings it is given.", "permissions": {
        "List": [{"resource": "Wings"}]
      }}
    ]
  }
}
`

// otherRoles is a role file the engine of these tests is not opened with: its Auditor reads
// every mission, where the engine's reads only the missions its condition admits.
const otherRoles = `{
  "roles": {
    "global": [
      {"name": "Auditor", "description": "Reads the missions.", "permissions": {
        "List": [{"resource": "Missions", "fields": ["title", "hazard"]}],
        "Read": [{"resource": "Missions"}]
      }}
    ]
  }
}
`

// postgres is the database container the tests that open an engine start once, the first
// time one asks for it; TestMain takes it down.
var postgres struct {
	once      sync.Once
	container *db.PostgresContainer
	err       error
}

func TestMain(m *testing.M) {
	code := m.Run()
	if postgres.container != nil {
		postgres.container.Close()
		if err := postgres.container.Terminate(context.Background()); err != nil {
			fmt.Println(err)
		}
	}
	os.Exit(code)
}

// openEngine opens an engine over a database of the test's own, with the store's schema
// applied, as the access library's own tests open one, its default roles the file.
func openEngine(ctx context.Context, t *testing.T, roles access.RoleFile) *access.Client {
	t.Helper()

	postgres.once.Do(func() {
		postgres.container, postgres.err = db.NewPostgresContainer(context.Background(), "latest")
	})
	if postgres.err != nil {
		t.Fatalf("db.NewPostgresContainer() error = %v", postgres.err)
	}
	database, err := postgres.container.CreateDatabase(ctx, t.Name())
	if err != nil {
		t.Fatalf("CreateDatabase() error = %v", err)
	}
	t.Cleanup(database.Close)
	store, err := postgresstore.New(database.Pool)
	if err != nil {
		t.Fatalf("postgresstore.New() error = %v", err)
	}
	for _, stmt := range store.DDL() {
		if _, err := database.Exec(ctx, stmt); err != nil {
			t.Fatalf("executing DDL: %v", err)
		}
	}
	engine, err := access.New(store, missions{storetest.Declaring(map[accesstypes.Permission][]accesstypes.Resource{
		"List": {"Missions", "Missions.title", "Missions.hazard", "Wings"},
		"Read": {"Missions"},
	})}, access.WithDefaultRoles(roles, ""))
	if err != nil {
		t.Fatalf("access.New() error = %v", err)
	}
	t.Cleanup(func() {
		if err := engine.Close(); err != nil {
			t.Errorf("access.Client.Close() error = %v", err)
		}
	})

	return engine
}

// missions is the collection of these tests: the declared list, with the missions held for
// the whole application, the wings in a domain, and a mission's hazard a number a
// condition reads.
type missions struct {
	access.PermissionCollection
}

// Scope holds the missions for the whole application and the wings in a domain.
func (missions) Scope(res accesstypes.Resource) accesstypes.PermissionScope {
	if strings.HasPrefix(string(res), "Missions") {
		return accesstypes.GlobalPermissionScope
	}

	return accesstypes.DomainPermissionScope
}

// AttributeComparisonType declares a mission's hazard, a number.
func (missions) AttributeComparisonType(_ accesstypes.PermissionScope, res accesstypes.Resource, name string) (accesstypes.AttributeType, bool) {
	if res == "Missions" && name == "hazard" {
		return accesstypes.AttributeTypeNumber, true
	}

	return "", false
}

// AttributeIsColumn reads a mission's hazard from its row.
func (missions) AttributeIsColumn(_ accesstypes.PermissionScope, res accesstypes.Resource, name string) bool {
	return res == "Missions" && name == "hazard"
}

// TestServesUnconditionalGrants_servesTheFile holds the proof to passing over an engine
// opened with the file: every unconditional grant of each role, at its scope, with each
// of its fields. The conditional grant is not asked about, since no row answers it and
// the call would fail where it was.
func TestServesUnconditionalGrants_servesTheFile(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	accesstest.ServesUnconditionalGrants(ctx, t, openEngine(ctx, t, access.RoleFile(servedRoles)), access.RoleFile(servedRoles), "north")
}

// rolesChild names the case the failing proofs run in a test binary of their own, since a
// failed proof fails the test that makes it.
const rolesChild = "ACCESSTEST_SERVES_CASE"

// TestServesUnconditionalGrants_failsWhatTheEngineDoesNotServe runs each proof that must
// fail in a test binary of its own and holds it to failing with its sentence: a domain role
// where the application has no tenants, and a file the engine was not opened with.
func TestServesUnconditionalGrants_failsWhatTheEngineDoesNotServe(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		run  func(t *testing.T)
		want string
	}{
		"a domain role and no tenant": {
			run: func(t *testing.T) {
				ctx := t.Context()
				accesstest.ServesUnconditionalGrants(ctx, t, openEngine(ctx, t, access.RoleFile(servedRoles)), access.RoleFile(servedRoles), "")
			},
			want: "the role file declares 1 domain role(s), but this application has no tenants: hand the call a tenant of the test database, in which a domain role is held and asked about",
		},
		"a file the engine was not opened with": {
			run: func(t *testing.T) {
				ctx := t.Context()
				accesstest.ServesUnconditionalGrants(ctx, t, openEngine(ctx, t, access.RoleFile(servedRoles)), access.RoleFile(otherRoles), "")
			},
			want: "Read Missions for a login holding Auditor = conditional, want granted: the role file grants it and the engine does not serve it",
		},
	}
	if name := os.Getenv(rolesChild); name != "" {
		cases[name].run(t)

		return
	}
	for name, tt := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// The command is the test's own binary, run again for one case: nothing from outside
			// the test reaches it.
			// nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestServesUnconditionalGrants_failsWhatTheEngineDoesNotServe$", "-test.count=1") //nolint:gosec // the test's own binary, run again for one case
			cmd.Env = append(os.Environ(), rolesChild+"="+name)
			out, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("the proof passed:\n%s", out)
			}
			if !strings.Contains(string(out), tt.want) {
				t.Errorf("the proof failed without saying %q:\n%s", tt.want, out)
			}
		})
	}
}

// TestDecision holds the poll to the engine's answer: a grant written after the poll began
// is answered granted, and where none comes the last answer stands at the deadline.
func TestDecision(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	engine := openEngine(ctx, t, access.RoleFile(servedRoles))
	checker := engine.ForUser("ada")
	scope := accesstypes.GlobalScope()

	answered := make(chan accesstypes.Decision, 1)
	go func() {
		answered <- accesstest.Decision(ctx, t, checker, scope, "List", "Missions", time.Now().Add(15*time.Second))
	}()
	time.Sleep(200 * time.Millisecond)
	if err := engine.UserManager().AddUserRoles(ctx, scope.PolicyScope(), "ada", "Auditor"); err != nil {
		t.Fatalf("AddUserRoles() error = %v", err)
	}
	if d := <-answered; !d.IsGranted() {
		t.Errorf("Decision() of a grant written after the poll began = %s, want granted", d)
	}

	start := time.Now()
	d := accesstest.Decision(ctx, t, engine.ForUser("bea"), scope, "List", "Missions", start.Add(300*time.Millisecond))
	if d.IsGranted() || time.Since(start) < 300*time.Millisecond {
		t.Errorf("Decision() for a login holding nothing = %s after %s, want the last answer, not granted, at the deadline", d, time.Since(start))
	}
}
