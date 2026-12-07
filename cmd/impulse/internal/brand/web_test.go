package brand

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestEdits holds each edit of a browser file to its place: the brand written where the
// place is, the text around it kept, and a note that says what to add where the place is
// not there.
func TestEdits(t *testing.T) {
	t.Parallel()

	d := &Declaration{Name: `Joe's "Harbor"`, Logo: "logo.png", PrimaryColor: "#b3261e"}
	tests := []struct {
		name      string
		edit      func(text string) (string, []string)
		text      string
		want      string
		wantNotes []string
	}{
		{
			name: "a manifest on one line keeps its shape",
			edit: func(text string) (string, []string) { return setManifest(text, d) },
			text: `{"name":"Solo","short_name":"Solo","theme_color":"#005cbb","background_color":"#f6f7fb","icons":[{"src":"icons/icon-192.png"}]}`,
			want: `{"name":"Joe's \"Harbor\"","short_name":"Joe's \"Harbor\"","theme_color":"#b3261e","background_color":"#ffffff","icons":[{"src":"icons/icon-192.png"}]}`,
		},
		{
			name:      "a manifest without colors is told which to add",
			edit:      func(text string) (string, []string) { return setManifest(text, d) },
			text:      "{\n  \"name\": \"Solo\",\n  \"short_name\": \"Solo\"\n}\n",
			want:      "{\n  \"name\": \"Joe's \\\"Harbor\\\"\",\n  \"short_name\": \"Joe's \\\"Harbor\\\"\"\n}\n",
			wantNotes: []string{`it has no "theme_color" to write the primary color in; add "theme_color": "#b3261e"`, `it has no "background_color" to write the background color in; add "background_color": "#ffffff"`},
		},
		{
			name: "a manifest's own name is written, and a shortcut's before it is left",
			edit: func(text string) (string, []string) { return setManifest(text, d) },
			text: "{\n  \"shortcuts\": [{\"name\": \"Open the log\", \"url\": \"/log\"}],\n  \"name\": \"Solo\",\n  \"short_name\": \"Solo\",\n  \"theme_color\": \"#005cbb\",\n  \"background_color\": \"#f6f7fb\"\n}\n",
			want: "{\n  \"shortcuts\": [{\"name\": \"Open the log\", \"url\": \"/log\"}],\n  \"name\": \"Joe's \\\"Harbor\\\"\",\n  \"short_name\": \"Joe's \\\"Harbor\\\"\",\n  \"theme_color\": \"#b3261e\",\n  \"background_color\": \"#ffffff\"\n}\n",
		},
		{
			name:      "a manifest that is not valid JSON is left as it is, with one note",
			edit:      func(text string) (string, []string) { return setManifest(text, d) },
			text:      "{\n  // the installed application\n  \"name\": \"Solo\"\n}\n",
			want:      "{\n  // the installed application\n  \"name\": \"Solo\"\n}\n",
			wantNotes: []string{"it is not valid JSON (invalid character '/' looking for beginning of object key string), so the installed application's names and colors were not written; mend the file and run impulse brand again"},
		},
		{
			name: "an entry document: the title escaped, the icon links replaced where the first stood",
			edit: func(text string) (string, []string) { return setIndex(text, d, true) },
			text: "<head>\n  <title>Solo</title>\n  <meta name=\"theme-color\" content=\"#005cbb\" />\n  <link rel=\"icon\" type=\"image/svg+xml\" href=\"favicon.svg\" />\n  <link rel=\"manifest\" href=\"manifest.webmanifest\" />\n  <link rel=\"icon\" href=\"old.ico\" />\n</head>\n",
			want: "<head>\n  <title>Joe&#39;s &#34;Harbor&#34;</title>\n  <meta name=\"theme-color\" content=\"#b3261e\" />\n  <link rel=\"icon\" type=\"image/png\" sizes=\"96x96\" href=\"favicon.png\" />\n  <link rel=\"icon\" type=\"image/svg+xml\" href=\"favicon.svg\" />\n  <link rel=\"manifest\" href=\"manifest.webmanifest\" />\n</head>\n",
		},
		{
			name: "an entry document: a title in a comment is left, and the theme color and an icon link are found whichever attribute comes first",
			edit: func(text string) (string, []string) { return setIndex(text, d, false) },
			text: "<head>\n  <!-- <title>Old</title> -->\n  <title>Solo</title>\n  <meta content=\"#005cbb\" name=\"theme-color\" />\n  <link type=\"image/x-icon\" rel=\"icon\" href=\"favicon.ico\" />\n</head>\n",
			want: "<head>\n  <!-- <title>Old</title> -->\n  <title>Joe&#39;s &#34;Harbor&#34;</title>\n  <meta content=\"#b3261e\" name=\"theme-color\" />\n  <link rel=\"icon\" type=\"image/png\" sizes=\"96x96\" href=\"favicon.png\" />\n</head>\n",
		},
		{
			name: "an entry document with none of the places is told each",
			edit: func(text string) (string, []string) { return setIndex(text, d, false) },
			text: "<head>\n</head>\n",
			want: "<head>\n</head>\n",
			wantNotes: []string{
				"it has no <title> to write the name in; add <title>Joe&#39;s &#34;Harbor&#34;</title> to its head",
				`it has no theme-color to write the primary color in; add <meta name="theme-color" content="#b3261e" /> to its head`,
				`it links no icon (no <link rel="icon"> on a line of its own); add to its head: <link rel="icon" type="image/png" sizes="96x96" href="favicon.png" />`,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, notes := tt.edit(tt.text)
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("the edit mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantNotes, notes); diff != "" {
				t.Errorf("the notes mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestIdentifier holds a project's name to the identifier the server's package calls its
// brand by.
func TestIdentifier(t *testing.T) {
	t.Parallel()

	for project, want := range map[string]string{"console": "Console", "admin-console": "AdminConsole", "fieldOps": "FieldOps", "portal2": "Portal2", "2go": "Go", "--": ""} {
		if got := identifier(project); got != want {
			t.Errorf("identifier(%q) = %q, want %q", project, got, want)
		}
	}
}
