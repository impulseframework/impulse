package lines

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestIgnoreHas(t *testing.T) {
	t.Parallel()

	const gitignore = "# Development files\n.envrc\n  /uploads/  \n*.log\n!keep.log\nnode_modules"
	tests := []struct {
		name     string
		patterns []string
		want     bool
	}{
		{name: "a line as it is", patterns: []string{".envrc"}, want: true},
		{name: "a line trimmed of its blanks", patterns: []string{"uploads", "uploads/", "/uploads", "/uploads/"}, want: true},
		{name: "a last line with no line end", patterns: []string{"node_modules"}, want: true},
		{name: "a pattern that only matches a line", patterns: []string{"debug.log"}},
		{name: "a comment's words", patterns: []string{"Development files"}},
		{name: "no pattern", patterns: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := ReadIgnore(gitignore).Has(tt.patterns...); got != tt.want {
				t.Errorf("Has(%q) = %v, want %v", tt.patterns, got, tt.want)
			}
		})
	}
}

func TestIgnoreAppend(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		text string
		want string
	}{
		{name: "after a last line with its line end", text: ".envrc\n", want: ".envrc\n# Keys\n.app-secret-key.dev\n"},
		{name: "after a last line with none", text: ".envrc", want: ".envrc\n# Keys\n.app-secret-key.dev\n"},
		{name: "after empty lines, which stay", text: ".envrc\n\n", want: ".envrc\n\n# Keys\n.app-secret-key.dev\n"},
		{name: "to an empty file", text: "", want: "# Keys\n.app-secret-key.dev\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ignore := ReadIgnore(tt.text)
			ignore.Append("# Keys", ".app-secret-key.dev")
			if got := ignore.String(); got != tt.want {
				t.Errorf("String() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestIgnoreReplace(t *testing.T) {
	t.Parallel()

	ignore := ReadIgnore("# Generated\nconsole/src/app/core/service/zz_gen_*.ts\nnode_modules")
	if diff := cmp.Diff([]string{"# Generated", "console/src/app/core/service/zz_gen_*.ts", "node_modules"}, ignore.Lines()); diff != "" {
		t.Errorf("Lines() mismatch (-want +got):\n%s", diff)
	}
	ignore.Replace(1, "portal/src/app/core/service/zz_gen_*.ts")
	ignore.Replace(2, "dist")
	if want := "# Generated\nportal/src/app/core/service/zz_gen_*.ts\ndist"; ignore.String() != want {
		t.Errorf("String() = %q, want %q: each line keeps its line end", ignore.String(), want)
	}
}
