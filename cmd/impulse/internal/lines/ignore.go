package lines

import (
	"strings"
)

// Ignore is an ignore file (.gitignore, .prettierignore) read into its lines, one pattern or
// comment a line.
type Ignore struct {
	text string
}

// ReadIgnore reads the text of an ignore file.
func ReadIgnore(text string) *Ignore {
	return &Ignore{text: text}
}

// Has reports whether some line, trimmed of blanks, is one of the patterns.
func (i *Ignore) Has(patterns ...string) bool {
	for line := range strings.Lines(i.text) {
		for _, pattern := range patterns {
			if strings.TrimSpace(line) == pattern {
				return true
			}
		}
	}

	return false
}

// Append writes the lines at the end, each with a line end, after giving the file's last
// line a line end where it has none.
func (i *Ignore) Append(lines ...string) {
	var b strings.Builder
	b.WriteString(i.text)
	if i.text != "" && !strings.HasSuffix(i.text, "\n") {
		b.WriteString("\n")
	}
	for _, l := range lines {
		b.WriteString(l)
		b.WriteString("\n")
	}
	i.text = b.String()
}

// String writes the file back.
func (i *Ignore) String() string {
	return i.text
}
