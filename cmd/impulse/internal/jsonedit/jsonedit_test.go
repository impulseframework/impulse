package jsonedit

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// lined is a file of two-space lines, and flat the same object on one line.
const (
	lined = "{\n  \"first\": 1,\n  \"middle\": {\n    \"list\": [true, null, \"a<b\"]\n  },\n  \"last\": \"x\"\n}\n"
	flat  = `{"first": 1, "middle": {"list": [true, null, "a<b"]}, "last": "x"}`
)

func TestParse(t *testing.T) {
	t.Parallel()

	doc, err := Parse([]byte(lined))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	at := func(n *Node) string {
		t.Helper()
		if n == nil {
			t.Fatal("no node")
		}

		return lined[n.Start:n.End]
	}
	if got := at(doc.Root); got != strings.TrimSuffix(lined, "\n") {
		t.Errorf("the root's bytes = %q", got)
	}
	if got := at(doc.At("middle")); got != "{\n    \"list\": [true, null, \"a<b\"]\n  }" {
		t.Errorf("At(middle) = %q", got)
	}
	list := doc.At("middle", "list")
	if got := at(list); got != `[true, null, "a<b"]` {
		t.Errorf("At(middle, list) = %q", got)
	}
	kinds := []Kind{Bool, Null, String}
	for i, e := range list.Elems {
		if e.Kind != kinds[i] {
			t.Errorf("element %d is of kind %d, want %d", i, e.Kind, kinds[i])
		}
	}
	if s := list.Elems[2]; s.Str != "a<b" || at(s) != `"a<b"` {
		t.Errorf("the string element = %q at %q", s.Str, at(s))
	}
	m := doc.Root.Member("last")
	if m == nil || lined[m.KeyStart:m.KeyEnd] != `"last"` || m.Value.Str != "x" {
		t.Errorf("Member(last) = %+v", m)
	}
	if doc.At("first", "x") != nil || doc.At("none") != nil {
		t.Error("At() found a node under a number or a key that is not there")
	}
	for _, bad := range []string{"{\n  // a comment\n  \"a\": 1\n}", `{"a": 1,}`, `{"a": 1} {}`} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("Parse(%q) read a file that is not strict JSON", bad)
		}
	}
}

func TestBuilders(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		src  string
		edit func(d *Doc) Edit
		want string
	}{
		{name: "SetString, escaping as typed", src: lined, edit: func(d *Doc) Edit { return SetString(d.At("last"), "<a&b>") }, want: strings.Replace(lined, `"x"`, `"<a&b>"`, 1)},
		{name: "SetRaw", src: flat, edit: func(d *Doc) Edit { return SetRaw(d.At("first"), "2") }, want: strings.Replace(flat, `"first": 1`, `"first": 2`, 1)},
		{name: "RenameKey", src: flat, edit: func(d *Doc) Edit { return RenameKey(d.Root.Member("middle"), "center") }, want: strings.Replace(flat, `"middle"`, `"center"`, 1)},

		{name: "InsertMemberBefore the first, lined", src: lined, edit: func(d *Doc) Edit { return InsertMemberBefore(d.Root, d.Root.Member("first"), "zero", "0") }, want: "{\n  \"zero\": 0,\n  \"first\": 1,\n  \"middle\": {\n    \"list\": [true, null, \"a<b\"]\n  },\n  \"last\": \"x\"\n}\n"},
		{name: "InsertMemberBefore the middle, lined", src: lined, edit: func(d *Doc) Edit { return InsertMemberBefore(d.Root, d.Root.Member("middle"), "half", "0.5") }, want: "{\n  \"first\": 1,\n  \"half\": 0.5,\n  \"middle\": {\n    \"list\": [true, null, \"a<b\"]\n  },\n  \"last\": \"x\"\n}\n"},
		{name: "InsertMemberBefore the last, lined", src: lined, edit: func(d *Doc) Edit { return InsertMemberBefore(d.Root, d.Root.Member("last"), "next", "true") }, want: "{\n  \"first\": 1,\n  \"middle\": {\n    \"list\": [true, null, \"a<b\"]\n  },\n  \"next\": true,\n  \"last\": \"x\"\n}\n"},
		{name: "InsertMemberBefore the first, flat", src: flat, edit: func(d *Doc) Edit { return InsertMemberBefore(d.Root, d.Root.Member("first"), "zero", "0") }, want: `{"zero": 0, "first": 1, "middle": {"list": [true, null, "a<b"]}, "last": "x"}`},
		{name: "InsertMemberBefore the last, flat", src: flat, edit: func(d *Doc) Edit { return InsertMemberBefore(d.Root, d.Root.Member("last"), "next", "true") }, want: `{"first": 1, "middle": {"list": [true, null, "a<b"]}, "next": true, "last": "x"}`},

		{name: "InsertMemberAfter the first, lined", src: lined, edit: func(d *Doc) Edit { return InsertMemberAfter(d.Root, d.Root.Member("first"), "half", "1.5") }, want: "{\n  \"first\": 1,\n  \"half\": 1.5,\n  \"middle\": {\n    \"list\": [true, null, \"a<b\"]\n  },\n  \"last\": \"x\"\n}\n"},
		{name: "InsertMemberAfter the middle, lined", src: lined, edit: func(d *Doc) Edit { return InsertMemberAfter(d.Root, d.Root.Member("middle"), "copy", "{}") }, want: "{\n  \"first\": 1,\n  \"middle\": {\n    \"list\": [true, null, \"a<b\"]\n  },\n  \"copy\": {},\n  \"last\": \"x\"\n}\n"},
		{name: "InsertMemberAfter the last, lined", src: lined, edit: func(d *Doc) Edit { return InsertMemberAfter(d.Root, d.Root.Member("last"), "end", "null") }, want: "{\n  \"first\": 1,\n  \"middle\": {\n    \"list\": [true, null, \"a<b\"]\n  },\n  \"last\": \"x\",\n  \"end\": null\n}\n"},
		{name: "InsertMemberAfter the middle, flat", src: flat, edit: func(d *Doc) Edit { return InsertMemberAfter(d.Root, d.Root.Member("middle"), "copy", "{}") }, want: `{"first": 1, "middle": {"list": [true, null, "a<b"]}, "copy": {}, "last": "x"}`},
		{name: "InsertMemberAfter the last, flat", src: flat, edit: func(d *Doc) Edit { return InsertMemberAfter(d.Root, d.Root.Member("last"), "end", "null") }, want: `{"first": 1, "middle": {"list": [true, null, "a<b"]}, "last": "x", "end": null}`},

		{name: "RemoveMember the first, lined", src: lined, edit: func(d *Doc) Edit { return RemoveMember(d.Root, d.Root.Member("first")) }, want: "{\n  \"middle\": {\n    \"list\": [true, null, \"a<b\"]\n  },\n  \"last\": \"x\"\n}\n"},
		{name: "RemoveMember the middle, lined", src: lined, edit: func(d *Doc) Edit { return RemoveMember(d.Root, d.Root.Member("middle")) }, want: "{\n  \"first\": 1,\n  \"last\": \"x\"\n}\n"},
		{name: "RemoveMember the last, lined", src: lined, edit: func(d *Doc) Edit { return RemoveMember(d.Root, d.Root.Member("last")) }, want: "{\n  \"first\": 1,\n  \"middle\": {\n    \"list\": [true, null, \"a<b\"]\n  }\n}\n"},
		{name: "RemoveMember the first, flat", src: flat, edit: func(d *Doc) Edit { return RemoveMember(d.Root, d.Root.Member("first")) }, want: `{"middle": {"list": [true, null, "a<b"]}, "last": "x"}`},
		{name: "RemoveMember the middle, flat", src: flat, edit: func(d *Doc) Edit { return RemoveMember(d.Root, d.Root.Member("middle")) }, want: `{"first": 1, "last": "x"}`},
		{name: "RemoveMember the last, flat", src: flat, edit: func(d *Doc) Edit { return RemoveMember(d.Root, d.Root.Member("last")) }, want: `{"first": 1, "middle": {"list": [true, null, "a<b"]}}`},
		{name: "RemoveMember the only one, lined", src: "{\n  \"only\": 1\n}\n", edit: func(d *Doc) Edit { return RemoveMember(d.Root, d.Root.Member("only")) }, want: "{\n}\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			doc, err := Parse([]byte(tt.src))
			if err != nil {
				t.Fatalf("Parse() error = %v", err)
			}
			got, err := doc.Apply(tt.edit(doc))
			if err != nil {
				t.Fatalf("Apply() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, string(got)); diff != "" {
				t.Errorf("Apply() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestApply(t *testing.T) {
	t.Parallel()

	doc, err := Parse([]byte(lined))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	got, err := doc.Apply(SetString(doc.At("last"), "y"), SetRaw(doc.At("first"), "2"))
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if want := strings.Replace(strings.Replace(lined, `"x"`, `"y"`, 1), `"first": 1`, `"first": 2`, 1); string(got) != want {
		t.Errorf("Apply() = %q, want %q: the edits in any order, every other byte kept", got, want)
	}
	if _, err := doc.Apply(SetRaw(doc.At("middle"), "{}"), SetRaw(doc.At("middle", "list"), "[]")); err == nil {
		t.Error("Apply() made two edits that overlap")
	}
	if _, err := doc.Apply(SetRaw(doc.At("first"), "1,")); err == nil {
		t.Error("Apply() left a file that is not JSON")
	}
}
