package htmledit

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// template is an Angular template with bindings, a reference, a control-flow block and a
// comment among its tags.
const template = `<!-- the sign-in page -->
<mat-card class="login">
  @if (methods.ready()) {
    <mat-card-content>
      <impulse-login-methods #methods [home]="'/dashboard'" (signedIn)="go($event)" />
    </mat-card-content>
  }
  <a href=/help data-x='y "z"'>Help</a>
</mat-card>
`

func TestParseKeepsEveryByte(t *testing.T) {
	t.Parallel()

	for _, page := range []string{template, "<!doctype html>\n<html><head><title>Solo &amp; co</title></head><body></body></html>\n", "no tag at all", "<p>an unclosed <b"} {
		doc := Parse([]byte(page))
		var b strings.Builder
		at := 0
		for _, tok := range doc.Tokens() {
			if tok.Start != at {
				t.Errorf("a token starts at %d, after %d", tok.Start, at)
			}
			b.WriteString(tok.Raw())
			at = tok.End
		}
		if b.String() != page {
			t.Errorf("the tokens' bytes = %q, want %q", b.String(), page)
		}
		if got := string(doc.Apply()); got != page {
			t.Errorf("Apply() = %q, want the page", got)
		}
	}
}

func TestAttrs(t *testing.T) {
	t.Parallel()

	doc := Parse([]byte(template))
	i := slices.IndexFunc(doc.Tokens(), func(tok *Token) bool { return tok.Name == "impulse-login-methods" })
	if i < 0 {
		t.Fatal("no impulse-login-methods tag")
	}
	tag := doc.Tokens()[i]
	if tag.Kind != SelfClosing {
		t.Errorf("the tag is of kind %d, want SelfClosing", tag.Kind)
	}
	var names []string
	for _, a := range tag.Attrs {
		names = append(names, a.Name+"="+a.Value)
		if a.HasValue && template[a.ValueStart:a.ValueEnd] != a.Value {
			t.Errorf("%s's value stands at %q, want %q", a.Name, template[a.ValueStart:a.ValueEnd], a.Value)
		}
	}
	if want := []string{"#methods=", "[home]='/dashboard'", "(signedIn)=go($event)"}; !cmp.Equal(want, names) {
		t.Errorf("Attrs = %q, want %q", names, want)
	}
	link := doc.Tokens()[slices.IndexFunc(doc.Tokens(), func(tok *Token) bool { return tok.Name == "a" && tok.Kind == Start })]
	if want := []Attr{{Name: "href", Value: "/help", HasValue: true}, {Name: "data-x", Value: `y "z"`, HasValue: true}}; !cmp.Equal(want, link.Attrs, cmp.FilterPath(func(p cmp.Path) bool { return p.Last().String() == ".ValueStart" || p.Last().String() == ".ValueEnd" }, cmp.Ignore())) {
		t.Errorf("Attrs = %+v, want %+v", link.Attrs, want)
	}
}

func TestBuilders(t *testing.T) {
	t.Parallel()

	const page = "<head>\n  <title>Solo</title>\n  <meta content=\"#005cbb\" name=\"theme-color\">\n  <base href=/>\n  <input disabled>\n</head>\n"
	doc := Parse([]byte(page))
	find := func(kind Kind, name string) *Token {
		t.Helper()
		i := slices.IndexFunc(doc.Tokens(), func(tok *Token) bool { return tok.Kind == kind && tok.Name == name })
		if i < 0 {
			t.Fatalf("no %s token", name)
		}

		return doc.Tokens()[i]
	}
	meta, base, input := find(Start, "meta"), find(Start, "base"), find(Start, "input")
	got := doc.Apply(
		SetText(find(Start, "title"), find(End, "title"), "Joe&#39;s"),
		SetAttr(meta, &meta.Attrs[0], "#b3261e"),
		SetAttr(base, &base.Attrs[0], `/a"b/`),
		SetAttr(input, &input.Attrs[0], "disabled"),
		ReplaceToken(find(End, "head"), "</head><!-- end -->"),
	)
	want := "<head>\n  <title>Joe&#39;s</title>\n  <meta content=\"#b3261e\" name=\"theme-color\">\n  <base href=/a&#34;b/>\n  <input disabled=\"disabled\">\n</head><!-- end -->\n"
	if diff := cmp.Diff(want, string(got)); diff != "" {
		t.Errorf("Apply() mismatch (-want +got):\n%s", diff)
	}
}
