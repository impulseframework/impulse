package transition

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// Test_siteAddresses_setInMigrateTest holds the site's address the migrate command's test
// is given to the statements that set the sending process's, found on the file's syntax
// tree: each such statement is followed by the site's variable on the same receiver, in
// every function that has one, and a test that sets none is left, with the line that
// says what to set.
func Test_siteAddresses_setInMigrateTest(t *testing.T) {
	t.Parallel()

	const skipped = "cmd/deployment/migrate/main_test.go: sets no APP_PUBLIC_URL for its runs, so APP_PUBLIC_URL_PORTAL was not set beside it; the data level now requires the variable, so set it where the test sets the environment the migrate command runs with"
	tests := []struct {
		name        string
		src         string
		want        string
		wantDid     []string
		wantSkipped []string
	}{
		{
			name:    "two functions that each set the address",
			src:     "package main\n\nimport \"testing\"\n\nfunc setUp(t *testing.T) {\n\tt.Setenv(\"APP_PUBLIC_URL\", \"http://solo.test\")\n\tt.Setenv(\"APP_ENVIRONMENT\", \"development\")\n}\n\nfunc setUpAgain(tb testing.TB) {\n\ttb.Setenv(\"APP_PUBLIC_URL\",\n\t\t\"http://solo.test\")\n}\n",
			want:    "package main\n\nimport \"testing\"\n\nfunc setUp(t *testing.T) {\n\tt.Setenv(\"APP_PUBLIC_URL\", \"http://solo.test\")\n\tt.Setenv(\"APP_PUBLIC_URL_PORTAL\", \"http://portal.test\")\n\tt.Setenv(\"APP_ENVIRONMENT\", \"development\")\n}\n\nfunc setUpAgain(tb testing.TB) {\n\ttb.Setenv(\"APP_PUBLIC_URL\",\n\t\t\"http://solo.test\")\n\ttb.Setenv(\"APP_PUBLIC_URL_PORTAL\", \"http://portal.test\")\n}\n",
			wantDid: []string{"cmd/deployment/migrate/main_test.go: the runs set APP_PUBLIC_URL_PORTAL, which the data level now requires"},
		},
		{
			name:    "a site's variable some call sets already is not set again",
			src:     "package main\n\nimport \"testing\"\n\nfunc setUp(t *testing.T) {\n\tt.Setenv(\"APP_PUBLIC_URL\", \"http://solo.test\")\n}\n\nfunc portal(t *testing.T) {\n\tt.Setenv(\"APP_PUBLIC_URL_PORTAL\", \"http://portal.example\")\n}\n",
			want:    "package main\n\nimport \"testing\"\n\nfunc setUp(t *testing.T) {\n\tt.Setenv(\"APP_PUBLIC_URL\", \"http://solo.test\")\n}\n\nfunc portal(t *testing.T) {\n\tt.Setenv(\"APP_PUBLIC_URL_PORTAL\", \"http://portal.example\")\n}\n",
			wantDid: nil,
		},
		{
			name:        "a test that sets no address",
			src:         "package main\n\nimport \"testing\"\n\nfunc setUp(t *testing.T) {\n\tt.Setenv(\"APP_ENVIRONMENT\", \"development\")\n}\n",
			want:        "package main\n\nimport \"testing\"\n\nfunc setUp(t *testing.T) {\n\tt.Setenv(\"APP_ENVIRONMENT\", \"development\")\n}\n",
			wantSkipped: []string{skipped},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			a := beacon(t, map[string]string{migrateTest: tt.src})
			ch := &Change{}
			if err := (&siteAddresses{}).setInMigrateTest(a, []string{"portal"}, ch); err != nil {
				t.Fatalf("setInMigrateTest() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, read(t, a, migrateTest)); diff != "" {
				t.Errorf("%s mismatch (-want +got):\n%s", migrateTest, diff)
			}
			if !slices.Equal(ch.Did, tt.wantDid) {
				t.Errorf("Did = %q, want %q", ch.Did, tt.wantDid)
			}
			if !slices.Equal(ch.Skipped, tt.wantSkipped) {
				t.Errorf("Skipped = %s, want %q", strings.Join(ch.Skipped, "\n"), tt.wantSkipped)
			}
		})
	}
}
