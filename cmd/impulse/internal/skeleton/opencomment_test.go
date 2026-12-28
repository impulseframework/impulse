package skeleton

import (
	"io/fs"
	"strings"
	"testing"
)

// openGuidance is the line above the migrate command's Open in every starting application
// and Lodestar: bedrock's guidance, which reads the level constructors written in Open.
const openGuidance = "// Build each level the migrate command needs by calling its constructor in Open itself; bedrock does not look inside the functions you call."

// TestOpenCarriesBedrocksGuidance holds the migrate command's declaration in pkg/deploy to
// saying, on the line above its Open, how bedrock reads it: bedrock finds the levels the
// command needs from the constructors called in Open itself, and looks no further, so a
// developer who moves them into a function of their own is told where they must stay.
func TestOpenCarriesBedrocksGuidance(t *testing.T) {
	t.Parallel()

	for name, application := range startingApplications(t) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			data, err := fs.ReadFile(application, "pkg/deploy/deploy.go")
			if err != nil {
				t.Fatalf("fs.ReadFile() error = %v", err)
			}
			lines := strings.Split(string(data), "\n")
			opens := 0
			for i, line := range lines {
				if !strings.HasPrefix(strings.TrimSpace(line), "Open:") {
					continue
				}
				opens++
				if i == 0 || strings.TrimSpace(lines[i-1]) != openGuidance {
					t.Errorf("pkg/deploy/deploy.go:%d: the line above Open is not bedrock's guidance\n%s", i+1, openGuidance)
				}
			}
			if opens != 1 {
				t.Errorf("pkg/deploy/deploy.go has %d Open lines, want the migrate command's one", opens)
			}
		})
	}
}
