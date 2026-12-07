package check

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/impulseframework/impulse/app"
)

// libraryHarness starts the emulator through the db package's test-support package, as
// the harnesses do; ownHarness starts it through the db package itself.
const (
	libraryHarness = `package integration

import (
	"testing"

	"github.com/impulseframework/impulse/db/dbtest"
)

func TestMain(m *testing.M) {
	dbtest.Main(m, "%s")
}
`
	ownHarness = `package integration

import (
	"context"
	"testing"

	initiator "github.com/impulseframework/impulse/db"
)

func TestMain(m *testing.M) {
	ctx := context.Background()
	c, err := initiator.NewSpannerContainer(ctx, "%s")
	_, _ = c, err
	m.Run()
}
`
	// firestoreProcess names the emulators both checks want in the process file.
	firestoreProcess = "processes:\n  spanner:\n    command: podman run gcr.io/cloud-spanner-emulator/emulator:1.5.56\n  firestore:\n    command: podman run gcr.io/google.com/cloudsdktool/google-cloud-cli:562.0.0-emulators\n"
)

// TestEmulatorVersion_readsEachHarnessShape holds the check to the version a harness of
// either shape starts the Spanner emulator at: one that agrees with the process file
// passes, and one that does not is named.
func TestEmulatorVersion_readsEachHarnessShape(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, harness, version string
		wantStatus             Status
		wantSummary            string
		wantDetails            []string
	}{
		{
			name: "the library's TestMain agrees", harness: libraryHarness, version: "1.5.56",
			wantStatus: Pass, wantSummary: "Spanner: 2 reference(s) agree on 1.5.56; Firestore: 1 reference(s) agree on 562.0.0",
		},
		{
			name: "the library's TestMain names another version", harness: libraryHarness, version: "1.5.55",
			wantStatus: Fail, wantSummary: "Spanner: 2 different versions in use; Firestore: 1 reference(s) agree on 562.0.0",
			wantDetails: []string{"Spanner   1.5.55     test/integration/main_test.go:10", "Spanner   1.5.56     process-compose.yaml:3"},
		},
		{
			name: "the harness's own container agrees", harness: ownHarness, version: "1.5.56",
			wantStatus: Pass, wantSummary: "Spanner: 2 reference(s) agree on 1.5.56; Firestore: 1 reference(s) agree on 562.0.0",
		},
		{
			name: "the harness's own container names another version", harness: ownHarness, version: "1.5.55",
			wantStatus: Fail, wantSummary: "Spanner: 2 different versions in use; Firestore: 1 reference(s) agree on 562.0.0",
			wantDetails: []string{"Spanner   1.5.55     test/integration/main_test.go:12", "Spanner   1.5.56     process-compose.yaml:3"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			for rel, content := range map[string]string{
				"go.mod":                        "module example.com/harbor\n\ngo 1.26.6\n",
				"process-compose.yaml":          firestoreProcess,
				"test/integration/main_test.go": fmt.Sprintf(tt.harness, tt.version),
			} {
				if err := os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0o750); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, rel), []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			a, err := app.Discover(root)
			if err != nil {
				t.Fatalf("app.Discover() error = %v", err)
			}
			got := emulatorVersion{}.Run(context.Background(), &Env{App: a})
			want := Result{Name: "emulator-version", Status: tt.wantStatus, Summary: tt.wantSummary, Details: tt.wantDetails}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("Run() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
