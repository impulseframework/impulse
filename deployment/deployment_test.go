package deployment

import (
	"bytes"
	"context"
	"path"
	"strconv"
	"testing"

	"cloud.google.com/go/spanner"
	initiator "github.com/impulseframework/impulse/db"
	"github.com/impulseframework/impulse/resource"
	database "github.com/impulseframework/impulse/resource/database/spanner"
)

// The emulator's own project and instance, which db-initiator creates when the container
// starts, and the table the runner records the schema versions in, whose row a case edits
// to stand for a migration file that stopped part way with its progress recorded.
const (
	emulatorProject  = "unit-testing"
	emulatorInstance = "test-instance"
	versionsTable    = "SchemaMigrations"
)

// TestCommand_versionsAndForces runs the report and the forces against the Spanner
// emulator over the two migrations under testdata/schema/migrations, each case on a
// database of its own: what -version says before and after a migration and of a table
// dirty with progress, and each force with the row printed before and after it.
func TestCommand_versionsAndForces(t *testing.T) {
	ctx := context.Background()
	container, err := initiator.NewSpannerContainer(ctx, "1.5.56")
	if err != nil {
		t.Fatalf("initiator.NewSpannerContainer() error = %v", err)
	}
	t.Cleanup(func() {
		_ = container.Terminate(ctx)
		_ = container.Close()
	})
	host, err := container.Host(ctx)
	if err != nil {
		t.Fatal(err)
	}
	port, err := container.MappedPort(ctx, "9010/tcp")
	if err != nil {
		t.Fatal(err)
	}
	emulator := host + ":" + port.Port()
	t.Setenv("SPANNER_EMULATOR_HOST", emulator)
	t.Chdir("testdata")

	tests := []struct {
		name string
		// prepare readies the case's database; nil leaves it fresh.
		prepare func(t *testing.T, db *initiator.SpannerDB, settings database.Settings)
		args    []string
		wantOut string
	}{
		{
			name:    "the report on a fresh database",
			args:    []string{"-version"},
			wantOut: "schema: no version\ndata: no version\n",
		},
		{
			name: "the report after a migration",
			prepare: func(t *testing.T, _ *initiator.SpannerDB, settings database.Settings) {
				t.Helper()
				if err := MigrateSchema(t.Context(), settings); err != nil {
					t.Fatalf("MigrateSchema() error = %v", err)
				}
			},
			args:    []string{"-version"},
			wantOut: "schema: version 2\ndata: no version\n",
		},
		{
			name:    "the report on a database dirty with progress",
			prepare: dirty,
			args:    []string{"-version"},
			wantOut: "schema: version 2, dirty: 2 statements applied\ndata: no version\n",
		},
		{
			name:    "a force sets the schema version and prints the row before and after",
			prepare: dirty,
			args:    []string{"-force", "1"},
			wantOut: "schema: version 2, dirty: 2 statements applied\nforced schema to version 1\nschema: version 1\n",
		},
		{
			name:    "a data force sets the data version",
			args:    []string{"-force-data", "1"},
			wantOut: "data: no version\nforced data to version 1\ndata: version 1\n",
		},
	}
	for i, tt := range tests { //nolint:paralleltest // each case runs in testdata, where the test moved, as the migrations are read in an image
		t.Run(tt.name, func(t *testing.T) {
			db, err := container.CreateDatabase(ctx, "deployment-"+strconv.Itoa(i))
			if err != nil {
				t.Fatalf("CreateDatabase() error = %v", err)
			}
			t.Cleanup(func() {
				_ = db.DropDatabase(context.Background())
				_ = db.Close()
			})
			settings := database.Settings{ProjectID: emulatorProject, InstanceID: emulatorInstance, DatabaseName: path.Base(db.DatabaseName()), EmulatorHost: emulator}
			if tt.prepare != nil {
				tt.prepare(t, db, settings)
			}
			c := &Command[*fakeData]{
				Database: func(context.Context) (database.Settings, error) { return settings, nil },
				Open:     func(context.Context) (*fakeData, error) { return &fakeData{}, nil },
				Close:    func(*fakeData) {},
				Resource: func(*fakeData) resource.Client { return nil },
			}

			var stdout, stderr bytes.Buffer
			if code := c.Execute(t.Context(), tt.args, &stdout, &stderr); code != 0 {
				t.Fatalf("Execute(%v) = %d; stderr:\n%s", tt.args, code, stderr.String())
			}
			if stdout.String() != tt.wantOut {
				t.Errorf("stdout = %q, want %q", stdout.String(), tt.wantOut)
			}
		})
	}
}

// dirty migrates the database and then edits the version row into what the runner leaves
// when the last file stops at its third statement: dirty, two statements applied.
func dirty(t *testing.T, db *initiator.SpannerDB, settings database.Settings) {
	t.Helper()

	if err := MigrateSchema(t.Context(), settings); err != nil {
		t.Fatalf("MigrateSchema() error = %v", err)
	}
	mutation := spanner.Update(versionsTable, []string{"Version", "Dirty", "Applied", "Checkpoint"}, []any{int64(2), true, int64(2), "cafe"})
	if _, err := db.Apply(t.Context(), []*spanner.Mutation{mutation}); err != nil {
		t.Fatalf("spanner.Client.Apply() error = %v", err)
	}
}
