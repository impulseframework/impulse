// Package lines reads the files of an application impulse edits a line at a time: the
// environment template, whose lines each assign, offer or document one variable, or head a
// group of them, and an ignore file, whose lines are each one pattern. A file is read once
// into its lines, each classified by what it is, and an edit names the line it is made at
// or goes at the end, so a command decides and writes by what a line is and never by a
// search of the whole text.
package lines

import (
	"strings"
)

// EnvKind is what one line of an environment template is.
type EnvKind int

// The kinds of a line of an environment template, each read from the line without its line
// end and without its leading blanks.
const (
	// Blank is an empty line.
	Blank EnvKind = iota
	// Heading begins "# --- ": the heading of a group of variables, such as
	// "# --- site: the served site ---".
	Heading
	// Offered is a variable written commented out: "#", blanks, an optional export and
	// blanks, then the name directly followed by "=".
	Offered
	// Comment is any other line that begins "#".
	Comment
	// Assigned sets a variable: an optional export and blanks, then the name directly
	// followed by "=".
	Assigned
	// Other is anything else: a line of shell.
	Other
)

// EnvLine is one line of an environment template, as ReadEnv classified it.
type EnvLine struct {
	// Index is the line's place in the file, from 0.
	Index int
	// Text is the line without its line end.
	Text string
	// Kind is what the line is.
	Kind EnvKind
	// Level is a Heading's level: the text between "# --- " and the first ":" ("site" for
	// "# --- site: the served site ---"), "" where the heading has no colon.
	Level string
	// Name and Value are an Offered or Assigned line's variable and the rest of the line
	// after its "="; Exported says the line exports it.
	Name     string
	Value    string
	Exported bool

	// end is the line's line end, "" for a last line that has none.
	end string
}

// Env is an environment template read into its lines.
type Env struct {
	lines []EnvLine
}

// ReadEnv reads the text of an environment template into its lines, each kept with its line
// end and classified once. A text whose last line has no line end is read, and written back,
// as it is.
func ReadEnv(text string) *Env {
	e := &Env{}
	for i := 0; text != ""; i++ {
		line, end := text, ""
		if at := strings.IndexByte(text, '\n'); at >= 0 {
			line, end = text[:at], "\n"
			text = text[at+1:]
		} else {
			text = ""
		}
		if trimmed, ok := strings.CutSuffix(line, "\r"); ok && end != "" {
			line, end = trimmed, "\r\n"
		}
		e.lines = append(e.lines, classify(i, line, end))
	}

	return e
}

// classify reads what the line is, by the rules EnvKind's kinds say, in their order.
func classify(index int, text, end string) EnvLine {
	l := EnvLine{Index: index, Text: text, end: end}
	rest := strings.TrimLeft(text, " \t")
	switch {
	case rest == "":
		l.Kind = Blank
	case strings.HasPrefix(rest, "# --- "):
		l.Kind = Heading
		if level, _, found := strings.Cut(strings.TrimPrefix(rest, "# --- "), ":"); found {
			l.Level = level
		}
	case strings.HasPrefix(rest, "#"):
		l.Kind = Comment
		if name, value, exported, ok := assignment(strings.TrimLeft(rest[1:], " \t")); ok {
			l.Kind, l.Name, l.Value, l.Exported = Offered, name, value, exported
		}
	default:
		l.Kind = Other
		if name, value, exported, ok := assignment(rest); ok {
			l.Kind, l.Name, l.Value, l.Exported = Assigned, name, value, exported
		}
	}

	return l
}

// assignment reads an optional export and blanks, then a name directly followed by "=", and
// the rest of the text as the value.
func assignment(text string) (name, value string, exported, ok bool) {
	if rest, found := strings.CutPrefix(text, "export"); found && rest != "" && (rest[0] == ' ' || rest[0] == '\t') {
		text, exported = strings.TrimLeft(rest, " \t"), true
	}
	n := nameLength(text)
	if n == 0 || n == len(text) || text[n] != '=' {
		return "", "", false, false
	}

	return text[:n], text[n+1:], exported, true
}

// nameLength is the length of the variable name the text begins with
// ([A-Za-z_][A-Za-z0-9_]*), 0 where it begins with none.
func nameLength(text string) int {
	for i := range len(text) {
		c := text[i]
		if c == '_' || ('A' <= c && c <= 'Z') || ('a' <= c && c <= 'z') || (i > 0 && '0' <= c && c <= '9') {
			continue
		}

		return i
	}

	return len(text)
}

// Lines returns the template's lines, in order.
func (e *Env) Lines() []EnvLine {
	return e.lines
}

// Names reports whether some line assigns or offers the variable.
func (e *Env) Names(name string) bool {
	for _, l := range e.lines {
		if (l.Kind == Assigned || l.Kind == Offered) && l.Name == name {
			return true
		}
	}

	return false
}

// Mentions reports whether some line holds the word with no letter, digit or "_" on either
// side of it.
func (e *Env) Mentions(word string) bool {
	if word == "" {
		return false
	}
	for _, l := range e.lines {
		for from := 0; ; {
			at := strings.Index(l.Text[from:], word)
			if at < 0 {
				break
			}
			at += from
			end := at + len(word)
			if (at == 0 || !wordByte(l.Text[at-1])) && (end == len(l.Text) || !wordByte(l.Text[end])) {
				return true
			}
			from = at + 1
		}
	}

	return false
}

// wordByte reports whether the byte is a letter, a digit or "_".
func wordByte(c byte) bool {
	return c == '_' || ('A' <= c && c <= 'Z') || ('a' <= c && c <= 'z') || ('0' <= c && c <= '9')
}

// Value returns the value of the first line that assigns the variable.
func (e *Env) Value(name string) (string, bool) {
	for _, l := range e.lines {
		if l.Kind == Assigned && l.Name == name {
			return l.Value, true
		}
	}

	return "", false
}

// Heading returns the index of the first heading of the level.
func (e *Env) Heading(level string) (index int, ok bool) {
	for _, l := range e.lines {
		if l.Kind == Heading && l.Level == level {
			return l.Index, true
		}
	}

	return 0, false
}

// Append writes the block at the end, after the text's trailing line ends are cut to one.
func (e *Env) Append(block string) {
	e.reread(strings.TrimRight(e.String(), "\r\n") + "\n" + block)
}

// InsertBefore writes the block before the line at the index; at the index past the last
// line it writes the block after it, giving that line a line end where it has none.
func (e *Env) InsertBefore(index int, block string) {
	var b strings.Builder
	for _, l := range e.lines[:index] {
		b.WriteString(l.Text)
		if l.end == "" {
			b.WriteString("\n")
		} else {
			b.WriteString(l.end)
		}
	}
	b.WriteString(block)
	e.reread(b.String() + joined(e.lines[index:]))
}

// Replace writes the block in place of the line at the index, its line end included.
func (e *Env) Replace(index int, block string) {
	e.reread(joined(e.lines[:index]) + block + joined(e.lines[index+1:]))
}

// Remove takes out the lines from the index from up to, and not including, the index to.
func (e *Env) Remove(from, to int) {
	e.reread(joined(e.lines[:from]) + joined(e.lines[to:]))
}

// String writes the template back, every line with its own line end.
func (e *Env) String() string {
	return joined(e.lines)
}

// reread reads the text again, so the indices and kinds of the lines are those of the
// edited template.
func (e *Env) reread(text string) {
	e.lines = ReadEnv(text).lines
}

// joined writes lines back with their line ends.
func joined(lines []EnvLine) string {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(l.Text)
		b.WriteString(l.end)
	}

	return b.String()
}
