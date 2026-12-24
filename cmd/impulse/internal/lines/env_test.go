package lines

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// template is an environment template as the skeleton writes one, with a line of every kind.
const template = "# Development environment for beacon. Copy to .envrc and run `direnv allow`.\n" +
	"\n" +
	"# --- core: every process ---\n" +
	"export APP_SERVICE_NAME=beacon\n" +
	"# APP_ENVIRONMENT names the environment wherever it is not production.\n" +
	"export APP_ENVIRONMENT=development\n" +
	"# export GOOGLE_CLOUD_LOGGING_PROJECT=\n" +
	"[ -s .app-secret-key.dev ] || (umask 077 && head -c 32 /dev/urandom | base64 > .app-secret-key.dev)\n" +
	"  APP_LOG_LEVEL=debug\n" +
	"#APP_MAIL_MAILBOX=staff@example.com\n" +
	"# --- a heading with no colon ---\n" +
	"\n" +
	"# --- site: the served site ---\n" +
	"export PORT=8090\n" +
	"# export APP_CONSOLE_DIST=web/dist/console\n"

func TestReadEnv(t *testing.T) {
	t.Parallel()

	want := []EnvLine{
		{Index: 0, Text: "# Development environment for beacon. Copy to .envrc and run `direnv allow`.", Kind: Comment},
		{Index: 1, Text: "", Kind: Blank},
		{Index: 2, Text: "# --- core: every process ---", Kind: Heading, Level: "core"},
		{Index: 3, Text: "export APP_SERVICE_NAME=beacon", Kind: Assigned, Name: "APP_SERVICE_NAME", Value: "beacon", Exported: true},
		{Index: 4, Text: "# APP_ENVIRONMENT names the environment wherever it is not production.", Kind: Comment},
		{Index: 5, Text: "export APP_ENVIRONMENT=development", Kind: Assigned, Name: "APP_ENVIRONMENT", Value: "development", Exported: true},
		{Index: 6, Text: "# export GOOGLE_CLOUD_LOGGING_PROJECT=", Kind: Offered, Name: "GOOGLE_CLOUD_LOGGING_PROJECT", Exported: true},
		{Index: 7, Text: "[ -s .app-secret-key.dev ] || (umask 077 && head -c 32 /dev/urandom | base64 > .app-secret-key.dev)", Kind: Other},
		{Index: 8, Text: "  APP_LOG_LEVEL=debug", Kind: Assigned, Name: "APP_LOG_LEVEL", Value: "debug"},
		{Index: 9, Text: "#APP_MAIL_MAILBOX=staff@example.com", Kind: Offered, Name: "APP_MAIL_MAILBOX", Value: "staff@example.com"},
		{Index: 10, Text: "# --- a heading with no colon ---", Kind: Heading},
		{Index: 11, Text: "", Kind: Blank},
		{Index: 12, Text: "# --- site: the served site ---", Kind: Heading, Level: "site"},
		{Index: 13, Text: "export PORT=8090", Kind: Assigned, Name: "PORT", Value: "8090", Exported: true},
		{Index: 14, Text: "# export APP_CONSOLE_DIST=web/dist/console", Kind: Offered, Name: "APP_CONSOLE_DIST", Value: "web/dist/console", Exported: true},
	}
	env := ReadEnv(template)
	if diff := cmp.Diff(want, env.Lines(), cmpopts.IgnoreUnexported(EnvLine{})); diff != "" {
		t.Errorf("Lines() mismatch (-want +got):\n%s", diff)
	}
	if got := env.String(); got != template {
		t.Errorf("String() = %q, want the text as it was read", got)
	}
}

// TestReadEnvLines holds the lines a classification turns on: what follows "#" or "export"
// before the name, the "=" directly after the name, and the two forms of a last line.
func TestReadEnvLines(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		text string
		want []EnvLine
	}{
		{name: "a name followed by a blank is no assignment", text: "export PORT = 8090\n", want: []EnvLine{{Text: "export PORT = 8090", Kind: Other}}},
		{name: "a sentence after # is a comment", text: "# PORT is the port the site serves on\n", want: []EnvLine{{Text: "# PORT is the port the site serves on", Kind: Comment}}},
		{name: "export with no blank after it is the name", text: "exportPORT=1\n", want: []EnvLine{{Text: "exportPORT=1", Kind: Assigned, Name: "exportPORT", Value: "1"}}},
		{name: "a name may not begin with a digit", text: "1PORT=8090\n", want: []EnvLine{{Text: "1PORT=8090", Kind: Other}}},
		{name: "a value keeps the rest of the line", text: "export APP_SECRET_KEY_1=\"$(cat .app-secret-key.dev)\" # a key\n", want: []EnvLine{{Text: "export APP_SECRET_KEY_1=\"$(cat .app-secret-key.dev)\" # a key", Kind: Assigned, Name: "APP_SECRET_KEY_1", Value: "\"$(cat .app-secret-key.dev)\" # a key", Exported: true}}},
		{name: "a line of blanks is blank", text: " \t\n", want: []EnvLine{{Text: " \t", Kind: Blank}}},
		{name: "a last line with no line end", text: "export PORT=8090", want: []EnvLine{{Text: "export PORT=8090", Kind: Assigned, Name: "PORT", Value: "8090", Exported: true}}},
		{name: "a line ending in a carriage return and a newline", text: "export PORT=8090\r\n", want: []EnvLine{{Text: "export PORT=8090", Kind: Assigned, Name: "PORT", Value: "8090", Exported: true}}},
		{name: "no text, no line", text: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			env := ReadEnv(tt.text)
			if diff := cmp.Diff(tt.want, env.Lines(), cmpopts.IgnoreUnexported(EnvLine{}), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("Lines() mismatch (-want +got):\n%s", diff)
			}
			if got := env.String(); got != tt.text {
				t.Errorf("String() = %q, want %q", got, tt.text)
			}
		})
	}
}

// TestEnvReads holds what the template answers about its variables: a name counts whole, as
// a line assigns or offers it, and a word counts with nothing of a name beside it.
func TestEnvReads(t *testing.T) {
	t.Parallel()

	env := ReadEnv(template + "export MYAPP_ENVIRONMENT=other\n")
	for _, tt := range []struct {
		name string
		got  bool
		want bool
	}{
		{name: "Names an assigned variable", got: env.Names("APP_SERVICE_NAME"), want: true},
		{name: "Names an offered variable", got: env.Names("GOOGLE_CLOUD_LOGGING_PROJECT"), want: true},
		{name: "Names no variable a longer name ends in", got: env.Names("ENVIRONMENT")},
		{name: "Names no variable a comment only mentions", got: env.Names("PRODUCTION")},
		{name: "Mentions a word in a comment", got: env.Mentions("production"), want: true},
		{name: "Mentions no word inside a longer one", got: env.Mentions("ENVIRONMENT")},
		{name: "Mentions a word at the end of a line", got: env.Mentions("other"), want: true},
		{name: "Mentions nothing it does not hold", got: env.Mentions("APP_JOBS_TEMPLATE")},
	} {
		if tt.got != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, tt.got, tt.want)
		}
	}
	if value, ok := env.Value("APP_ENVIRONMENT"); !ok || value != "development" {
		t.Errorf("Value(APP_ENVIRONMENT) = %q, %v, want the first assignment's", value, ok)
	}
	if value, ok := env.Value("APP_MAIL_MAILBOX"); ok {
		t.Errorf("Value(APP_MAIL_MAILBOX) = %q, want none: the variable is only offered", value)
	}
	if index, ok := env.Heading("site"); !ok || index != 12 {
		t.Errorf("Heading(site) = %d, %v, want 12", index, ok)
	}
	if index, ok := env.Heading("data"); ok {
		t.Errorf("Heading(data) = %d, want none", index)
	}
}

// TestEnvEdits holds each edit: what it writes where, the lines read again after it.
func TestEnvEdits(t *testing.T) {
	t.Parallel()

	const text = "# --- core ---\nexport A=1\n\n\n# --- site: the site ---\nexport PORT=8090\n"
	tests := []struct {
		name string
		text string
		edit func(e *Env)
		want string
	}{
		{name: "Append after the trailing line ends cut to one", text: text + "\n\n", edit: func(e *Env) { e.Append("export B=2\n") }, want: text + "export B=2\n"},
		{name: "Append after a last line with no line end", text: "export A=1", edit: func(e *Env) { e.Append("export B=2\n") }, want: "export A=1\nexport B=2\n"},
		{name: "Append after one empty line", text: text, edit: func(e *Env) { e.Append("\nexport B=2\n") }, want: text + "\nexport B=2\n"},
		{name: "InsertBefore a line", text: text, edit: func(e *Env) { e.InsertBefore(4, "export B=2\n") }, want: "# --- core ---\nexport A=1\n\n\nexport B=2\n# --- site: the site ---\nexport PORT=8090\n"},
		{name: "InsertBefore past a last line with no line end", text: "export A=1", edit: func(e *Env) { e.InsertBefore(1, "export B=2\n") }, want: "export A=1\nexport B=2\n"},
		{name: "Replace a line", text: text, edit: func(e *Env) { e.Replace(5, "# export PORT=\n") }, want: "# --- core ---\nexport A=1\n\n\n# --- site: the site ---\n# export PORT=\n"},
		{name: "Remove lines", text: text, edit: func(e *Env) { e.Remove(2, 4) }, want: "# --- core ---\nexport A=1\n# --- site: the site ---\nexport PORT=8090\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			env := ReadEnv(tt.text)
			tt.edit(env)
			if got := env.String(); got != tt.want {
				t.Errorf("String() = %q, want %q", got, tt.want)
			}
			if diff := cmp.Diff(ReadEnv(tt.want).Lines(), env.Lines(), cmp.AllowUnexported(EnvLine{})); diff != "" {
				t.Errorf("the lines are not read again after the edit (-want +got):\n%s", diff)
			}
		})
	}
}
