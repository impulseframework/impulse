package lines

import (
	"slices"
	"strings"
)

// Procfile is a Procfile read into its lines, of which the entries are the processes.
type Procfile struct {
	lines []procLine
}

// procLine is one line of a Procfile, without its line end, and the line end ("" for a last
// line that has none).
type procLine struct {
	text, end string
}

// ProcEntry is one process of a Procfile: a line that is no comment and begins with the
// process's name directly followed by ":".
type ProcEntry struct {
	// Index is the entry's line, from 0.
	Index int
	// Name is the process's name.
	Name string
	// Command is the rest of the line after the ":".
	Command string
}

// ReadProcfile reads the text of a Procfile into its lines. A text whose last line has no
// line end is read, and written back, as it is.
func ReadProcfile(text string) *Procfile {
	p := &Procfile{}
	for text != "" {
		line, end := text, ""
		if at := strings.IndexByte(text, '\n'); at >= 0 {
			line, end = text[:at], "\n"
			text = text[at+1:]
		} else {
			text = ""
		}
		p.lines = append(p.lines, procLine{text: line, end: end})
	}

	return p
}

// Entries returns the Procfile's processes, in order.
func (p *Procfile) Entries() []ProcEntry {
	var entries []ProcEntry
	for i, l := range p.lines {
		if entry, ok := readEntry(l.text); ok {
			entry.Index = i
			entries = append(entries, entry)
		}
	}

	return entries
}

// readEntry reads a line as a process: blanks, a name of letters, digits, "_" and "-", and
// ":" directly after it. A line whose first character after its blanks is "#" is a comment.
func readEntry(text string) (ProcEntry, bool) {
	rest := strings.TrimLeft(text, " \t")
	n := 0
	for n < len(rest) && processNameByte(rest[n]) {
		n++
	}
	if n == 0 || n == len(rest) || rest[n] != ':' {
		return ProcEntry{}, false
	}

	return ProcEntry{Name: rest[:n], Command: rest[n+1:]}, true
}

// processNameByte reports whether the byte can be part of a process's name.
func processNameByte(c byte) bool {
	return c == '_' || c == '-' || ('A' <= c && c <= 'Z') || ('a' <= c && c <= 'z') || ('0' <= c && c <= '9')
}

// InsertAfter writes a process after the line at the index: a line "<name>:<command>" with a
// line end, the line before it given one where it has none.
func (p *Procfile) InsertAfter(index int, name, command string) {
	if p.lines[index].end == "" {
		p.lines[index].end = "\n"
	}
	p.lines = slices.Insert(p.lines, index+1, procLine{text: name + ":" + command, end: "\n"})
}

// Remove takes out the line at the index.
func (p *Procfile) Remove(index int) {
	p.lines = slices.Delete(p.lines, index, index+1)
}

// String writes the Procfile back, every line with its own line end.
func (p *Procfile) String() string {
	var b strings.Builder
	for _, l := range p.lines {
		b.WriteString(l.text)
		b.WriteString(l.end)
	}

	return b.String()
}

// CommandWords splits a process's command into its words at blanks, quotes, ";", "&", "|",
// "(" and ")", for deciding what the command runs. Nothing in this package changes a
// command.
func CommandWords(command string) []string {
	return strings.FieldsFunc(command, func(r rune) bool {
		return strings.ContainsRune(" \t'\";&|()", r)
	})
}
