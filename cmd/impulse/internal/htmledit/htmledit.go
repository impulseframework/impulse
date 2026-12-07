// Package htmledit reads an HTML page or an Angular template into its tokens, each with its
// bytes and where they stand, so impulse edits a tag's attribute or an element's text in
// place and leaves every other byte of the page as it was: the page written back is its
// tokens' bytes in order.
package htmledit

import (
	"bytes"
	"html"
	"slices"

	xhtml "golang.org/x/net/html"
)

// Kind is what a token is.
type Kind int

// The kinds of a token.
const (
	Start Kind = iota
	End
	SelfClosing
	Text
	Comment
	Doctype
)

// Attr is one attribute of a tag, its name as the page writes it ([home] and (signedIn)
// included). ValueStart and ValueEnd are the byte range of its value in the page, inside
// its quotes; an attribute written without a value has both at the end of its name, and
// HasValue false.
type Attr struct {
	Name       string
	Value      string
	ValueStart int
	ValueEnd   int
	HasValue   bool
}

// Token is one token of the page: a tag, a run of text, a comment or a doctype.
type Token struct {
	Kind Kind
	// Name is a tag's name, lowercased.
	Name string
	// Start and End are the token's byte range in the page.
	Start, End int
	// Attrs are a start or self-closing tag's attributes, in the tag's order.
	Attrs []Attr

	raw string
}

// Raw returns the token's bytes as the page writes them.
func (t *Token) Raw() string {
	return t.raw
}

// Doc is a page read into its tokens.
type Doc struct {
	src    []byte
	tokens []*Token
}

// Edit replaces the bytes from Start up to End with Text.
type Edit struct {
	Start, End int
	Text       string
}

// Parse reads the page into its tokens. Every byte of the page is in a token: what the
// tokenizer stops at is kept as text.
func Parse(src []byte) *Doc {
	d := &Doc{src: src}
	z := xhtml.NewTokenizer(bytes.NewReader(src))
	at := 0
	for {
		kind := z.Next()
		if kind == xhtml.ErrorToken {
			break
		}
		raw := string(z.Raw())
		t := &Token{Start: at, End: at + len(raw), raw: raw}
		at = t.End
		switch kind {
		case xhtml.StartTagToken, xhtml.SelfClosingTagToken:
			t.Kind = Start
			if kind == xhtml.SelfClosingTagToken {
				t.Kind = SelfClosing
			}
			name, _ := z.TagName()
			t.Name = string(name)
			t.Attrs = attrs(raw, t.Start)
		case xhtml.EndTagToken:
			t.Kind = End
			name, _ := z.TagName()
			t.Name = string(name)
		case xhtml.CommentToken:
			t.Kind = Comment
		case xhtml.DoctypeToken:
			t.Kind = Doctype
		default:
			t.Kind = Text
		}
		d.tokens = append(d.tokens, t)
	}
	if at < len(src) {
		d.tokens = append(d.tokens, &Token{Kind: Text, Start: at, End: len(src), raw: string(src[at:])})
	}

	return d
}

// attrs reads a tag's attributes from its bytes: past the tag's name, each a name, and,
// after an "=", a value quoted with either quote or written unquoted.
func attrs(raw string, offset int) []Attr {
	var out []Attr
	i := 1
	for i < len(raw) && !blank(raw[i]) && raw[i] != '>' && raw[i] != '/' {
		i++
	}
	for i < len(raw) {
		for i < len(raw) && (blank(raw[i]) || raw[i] == '/') {
			i++
		}
		if i >= len(raw) || raw[i] == '>' {
			break
		}
		var a Attr
		a, i = attr(raw, i, offset)
		out = append(out, a)
	}

	return out
}

// attr reads the attribute that begins at i in the tag's bytes, and answers it and where
// the next one may begin.
func attr(raw string, i, offset int) (a Attr, next int) {
	start := i
	for i < len(raw) && !endsName(raw, i) {
		i++
	}
	a = Attr{Name: raw[start:i], ValueStart: offset + i, ValueEnd: offset + i}
	j := i
	for j < len(raw) && blank(raw[j]) {
		j++
	}
	if j >= len(raw) || raw[j] != '=' {
		return a, i
	}
	j++
	for j < len(raw) && blank(raw[j]) {
		j++
	}
	a.HasValue = true
	end := j
	switch {
	case j < len(raw) && (raw[j] == '"' || raw[j] == '\''):
		end = j + 1
		for end < len(raw) && raw[end] != raw[j] {
			end++
		}
		j, next = j+1, min(end+1, len(raw))
	default:
		for end < len(raw) && !blank(raw[end]) && raw[end] != '>' {
			end++
		}
		next = end
	}
	a.Value, a.ValueStart, a.ValueEnd = html.UnescapeString(raw[j:end]), offset+j, offset+end

	return a, next
}

// endsName reports whether the byte at i ends an attribute's name: a blank, "=", the tag's
// end, or the "/" of a self-closing tag's "/>".
func endsName(raw string, i int) bool {
	switch raw[i] {
	case '=', '>':
		return true
	case '/':
		return i+1 < len(raw) && raw[i+1] == '>'
	}

	return blank(raw[i])
}

// blank reports whether the byte is white space between attributes.
func blank(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

// Tokens returns the page's tokens, in order.
func (d *Doc) Tokens() []*Token {
	return d.tokens
}

// Apply makes the edits together and returns the page they leave; no byte outside the edits
// changes. An edit that overlaps one before it in the page is not made.
func (d *Doc) Apply(edits ...Edit) []byte {
	sorted := slices.Clone(edits)
	slices.SortStableFunc(sorted, func(a, b Edit) int {
		return a.Start - b.Start
	})
	var b bytes.Buffer
	at := 0
	for _, e := range sorted {
		if e.Start < at || e.End < e.Start || e.End > len(d.src) {
			continue
		}
		b.Write(d.src[at:e.Start])
		b.WriteString(e.Text)
		at = e.End
	}
	b.Write(d.src[at:])

	return b.Bytes()
}

// SetAttr sets the attribute's value, escaped for an attribute, inside the quotes it is
// written in; an attribute written without a value is given one.
func SetAttr(_ *Token, a *Attr, value string) Edit {
	if !a.HasValue {
		return Edit{Start: a.ValueStart, End: a.ValueEnd, Text: `="` + html.EscapeString(value) + `"`}
	}

	return Edit{Start: a.ValueStart, End: a.ValueEnd, Text: html.EscapeString(value)}
}

// ReplaceToken writes the text in place of the token's bytes.
func ReplaceToken(t *Token, text string) Edit {
	return Edit{Start: t.Start, End: t.End, Text: text}
}

// SetText writes the text in place of the bytes between a start tag and its end tag.
func SetText(start, end *Token, text string) Edit {
	return Edit{Start: start.End, End: end.Start, Text: text}
}
