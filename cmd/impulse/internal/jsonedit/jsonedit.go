// Package jsonedit reads a JSON file into nodes that know where their bytes stand, so impulse
// edits a value, a key or a member of an application's JSON file in place and leaves every
// other byte, the file's layout included, as it was. A file that is not strict JSON (a
// comment, a trailing comma) is not read.
package jsonedit

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"

	"github.com/go-playground/errors/v5"
)

// Kind is what a JSON value is.
type Kind int

// The kinds of a JSON value.
const (
	Object Kind = iota
	Array
	String
	Number
	Bool
	Null
)

// Node is one value of the file.
type Node struct {
	Kind Kind
	// Start and End are the value's byte range in the file.
	Start, End int
	// Members are an object's members, in the file's order.
	Members []Member
	// Elems are an array's elements.
	Elems []*Node
	// Str is a string's decoded value.
	Str string

	// src is the file the node was read from.
	src []byte
}

// Member is one member of an object: its key, where the key's quoted string stands, and its
// value.
type Member struct {
	Key              string
	KeyStart, KeyEnd int
	Value            *Node
}

// Doc is a JSON file read into its nodes.
type Doc struct {
	Root *Node

	src []byte
}

// Edit replaces the bytes from Start up to End with Text; Start and End are equal for an
// insertion.
type Edit struct {
	Start, End int
	Text       string
}

// Parse reads strict JSON into its nodes.
func Parse(src []byte) (*Doc, error) {
	var check any
	if err := json.Unmarshal(src, &check); err != nil {
		return nil, errors.Wrap(err, "not strict JSON")
	}
	p := &parser{src: src, dec: json.NewDecoder(bytes.NewReader(src))}
	p.dec.UseNumber()
	root, err := p.value()
	if err != nil {
		return nil, err
	}

	return &Doc{Root: root, src: src}, nil
}

// parser walks the decoder's tokens and places each value in the file.
type parser struct {
	src []byte
	dec *json.Decoder
}

// next is where the next token starts: past the blanks, and the comma or colon, after the
// last token the decoder returned.
func (p *parser) next() int {
	i := int(p.dec.InputOffset())
	for i < len(p.src) {
		switch p.src[i] {
		case ' ', '\t', '\r', '\n', ',', ':':
			i++
		default:
			return i
		}
	}

	return i
}

// value reads the next value, an object's or an array's whole.
func (p *parser) value() (*Node, error) {
	start := p.next()
	tok, err := p.dec.Token()
	if err != nil {
		return nil, errors.Wrap(err, "json.Decoder.Token()")
	}
	n := &Node{Start: start, src: p.src}
	switch t := tok.(type) {
	case json.Delim:
		if t == '{' {
			n.Kind = Object
			for p.dec.More() {
				keyStart := p.next()
				key, err := p.dec.Token()
				if err != nil {
					return nil, errors.Wrap(err, "json.Decoder.Token()")
				}
				keyEnd := int(p.dec.InputOffset())
				v, err := p.value()
				if err != nil {
					return nil, err
				}
				name, ok := key.(string)
				if !ok {
					return nil, errors.Newf("an object's key at byte %d is not a string", keyStart)
				}
				n.Members = append(n.Members, Member{Key: name, KeyStart: keyStart, KeyEnd: keyEnd, Value: v})
			}
		} else {
			n.Kind = Array
			for p.dec.More() {
				v, err := p.value()
				if err != nil {
					return nil, err
				}
				n.Elems = append(n.Elems, v)
			}
		}
		// The closing delimiter.
		if _, err := p.dec.Token(); err != nil {
			return nil, errors.Wrap(err, "json.Decoder.Token()")
		}
	case string:
		n.Kind, n.Str = String, t
	case json.Number:
		n.Kind = Number
	case bool:
		n.Kind = Bool
	default:
		n.Kind = Null
	}
	n.End = int(p.dec.InputOffset())

	return n, nil
}

// Member returns the object's member of the key, nil where it has none.
func (n *Node) Member(key string) *Member {
	for i := range n.Members {
		if n.Members[i].Key == key {
			return &n.Members[i]
		}
	}

	return nil
}

// At returns the value at the keys from the root, nil where a key is missing or a node on
// the way is no object.
func (d *Doc) At(keys ...string) *Node {
	n := d.Root
	for _, key := range keys {
		if n == nil || n.Kind != Object {
			return nil
		}
		m := n.Member(key)
		if m == nil {
			return nil
		}
		n = m.Value
	}

	return n
}

// Apply makes the edits together and returns the file they leave. It refuses edits that
// overlap and a result that is not JSON; no byte outside the edits changes.
func (d *Doc) Apply(edits ...Edit) ([]byte, error) {
	sorted := slices.Clone(edits)
	slices.SortStableFunc(sorted, func(a, b Edit) int {
		return a.Start - b.Start
	})
	var b bytes.Buffer
	at := 0
	for i, e := range sorted {
		if e.Start < at || e.End < e.Start || e.End > len(d.src) {
			return nil, errors.Newf("edit %d (bytes %d to %d) overlaps another or lies outside the file", i, e.Start, e.End)
		}
		b.Write(d.src[at:e.Start])
		b.WriteString(e.Text)
		at = e.End
	}
	b.Write(d.src[at:])
	if !json.Valid(b.Bytes()) {
		return nil, errors.New("the edits leave a file that is not JSON")
	}

	return b.Bytes(), nil
}

// SetString replaces the node with the value, quoted as JSON with "<", ">" and "&" written
// as typed.
func SetString(n *Node, value string) Edit {
	return Edit{Start: n.Start, End: n.End, Text: quote(value)}
}

// SetRaw replaces the node with the raw JSON.
func SetRaw(n *Node, raw string) Edit {
	return Edit{Start: n.Start, End: n.End, Text: raw}
}

// RenameKey writes the member's key as the new one.
func RenameKey(m *Member, key string) Edit {
	return Edit{Start: m.KeyStart, End: m.KeyEnd, Text: quote(key)}
}

// InsertMemberBefore inserts a member before the neighbor: on a line of its own at the
// neighbor's indentation where the neighbor stands on its own line, else on the neighbor's
// line before it, followed by the comma that joins it to the neighbor.
func InsertMemberBefore(obj *Node, before *Member, key, raw string) Edit {
	member := quote(key) + ": " + raw
	if lineStart, indent, alone := keyLine(obj.src, before.KeyStart); alone {
		return Edit{Start: lineStart, End: lineStart, Text: indent + member + ",\n"}
	}

	return Edit{Start: before.KeyStart, End: before.KeyStart, Text: member + ", "}
}

// InsertMemberAfter inserts a member after the neighbor's value, joined to it by a comma: on
// a line of its own at the neighbor's indentation where the neighbor stands on its own line,
// else on the neighbor's line. A comma that joined the neighbor to the member after it then
// joins the new member to that member.
func InsertMemberAfter(obj *Node, after *Member, key, raw string) Edit {
	member := quote(key) + ": " + raw
	at := after.Value.End
	if _, indent, alone := keyLine(obj.src, after.KeyStart); alone {
		return Edit{Start: at, End: at, Text: ",\n" + indent + member}
	}

	return Edit{Start: at, End: at, Text: ", " + member}
}

// RemoveMember takes the member out of the object: its key through its value, the comma that
// joined it to a neighbor, and the line it stood on where nothing else stands on that line.
func RemoveMember(obj *Node, m *Member) Edit {
	src := obj.src
	i := slices.IndexFunc(obj.Members, func(o Member) bool { return o.KeyStart == m.KeyStart })
	lineStart, _, alone := keyLine(src, m.KeyStart)
	if i+1 < len(obj.Members) {
		// The comma after the value goes with it, up to the next member.
		next := obj.Members[i+1]
		if nextStart, _, nextAlone := keyLine(src, next.KeyStart); nextAlone && nextStart > m.Value.End {
			// The next member stands on a line of its own: the lines up to it go.
			from := m.KeyStart
			if alone {
				from = lineStart
			}

			return Edit{Start: from, End: nextStart}
		}

		return Edit{Start: m.KeyStart, End: next.KeyStart}
	}
	if i > 0 {
		// The last member: the comma that joined it to the one before goes, from that
		// member's value.
		prev := obj.Members[i-1]
		comma := prev.Value.End + bytes.IndexByte(src[prev.Value.End:m.KeyStart], ',')

		return Edit{Start: comma, End: m.Value.End}
	}
	// The only member.
	if alone {
		end := m.Value.End
		if rest := bytes.TrimLeft(src[end:obj.End], " \t\r"); len(rest) > 0 && rest[0] == '\n' {
			return Edit{Start: lineStart, End: obj.End - len(rest) + 1}
		}
	}

	return Edit{Start: m.KeyStart, End: m.Value.End}
}

// keyLine reads the line a key stands on: where the line starts, the blanks before the key,
// and whether nothing but blanks stands before it on its line.
func keyLine(src []byte, keyStart int) (lineStart int, indent string, alone bool) {
	lineStart = bytes.LastIndexByte(src[:keyStart], '\n') + 1
	before := string(src[lineStart:keyStart])

	return lineStart, before, strings.TrimLeft(before, " \t") == ""
}

// quote writes the value as a JSON string, with "<", ">" and "&" as they are.
func quote(value string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	// A string always encodes.
	_ = enc.Encode(value)

	return strings.TrimSuffix(b.String(), "\n")
}
