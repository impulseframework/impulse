package lines

import (
	"strings"
)

// Ignore is an ignore file (.gitignore, .prettierignore) read into its lines, one pattern or
// comment a line.
type Ignore struct {
	lines []ignoreLine
}

// ignoreLine is one line of an ignore file, without its line end, and the line end ("" for
// a last line that has none).
type ignoreLine struct {
	text, end string
}

// ReadIgnore reads the text of an ignore file.
func ReadIgnore(text string) *Ignore {
	i := &Ignore{}
	for text != "" {
		line, end := text, ""
		if at := strings.IndexByte(text, '\n'); at >= 0 {
			line, end = text[:at], "\n"
			text = text[at+1:]
		} else {
			text = ""
		}
		i.lines = append(i.lines, ignoreLine{text: line, end: end})
	}

	return i
}

// Lines returns the file's lines, without their line ends.
func (i *Ignore) Lines() []string {
	lines := make([]string, 0, len(i.lines))
	for _, l := range i.lines {
		lines = append(lines, l.text)
	}

	return lines
}

// Has reports whether some line, trimmed of blanks, is one of the patterns.
func (i *Ignore) Has(patterns ...string) bool {
	for _, l := range i.lines {
		for _, pattern := range patterns {
			if strings.TrimSpace(l.text) == pattern {
				return true
			}
		}
	}

	return false
}

// Replace writes the line in place of the line at the index, which keeps its line end.
func (i *Ignore) Replace(index int, line string) {
	i.lines[index].text = line
}

// Append writes the lines at the end, each with a line end, after giving the file's last
// line a line end where it has none.
func (i *Ignore) Append(lines ...string) {
	if n := len(i.lines); n > 0 && i.lines[n-1].end == "" {
		i.lines[n-1].end = "\n"
	}
	for _, l := range lines {
		i.lines = append(i.lines, ignoreLine{text: l, end: "\n"})
	}
}

// String writes the file back.
func (i *Ignore) String() string {
	var b strings.Builder
	for _, l := range i.lines {
		b.WriteString(l.text)
		b.WriteString(l.end)
	}

	return b.String()
}
