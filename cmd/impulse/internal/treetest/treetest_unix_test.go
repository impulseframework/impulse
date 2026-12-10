//go:build unix

package treetest

import (
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestRead_refusesWhatIsNeitherDirectoryFileNorLink(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o644); err != nil {
		t.Fatalf("syscall.Mkfifo() error = %v", err)
	}
	_, err := Read(dir)
	if err == nil || !strings.Contains(err.Error(), "pipe is neither a directory, a file nor a symbolic link") {
		t.Errorf("Read() error = %v, want the refusal naming pipe", err)
	}
}
