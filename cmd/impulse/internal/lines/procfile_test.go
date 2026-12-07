package lines

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

// procfile is a Procfile as the skeleton writes one: comments, the emulators, the server and
// the console's browser process, the last a quoted bash -c command.
const procfile = "# Development process file for overmind.\n" +
	"#\n" +
	"# console:  waits for the server, then ng serve with /api proxied to it.\n" +
	"spanner: podman run --rm -p 127.0.0.1:${SPANNER_EMULATOR_PORT}:9010 gcr.io/cloud-spanner-emulator/emulator:1.5.56\n" +
	"server: bash -c 'go run -tags skipAuth ./cmd/bootstrap && go run -tags skipAuth .'\n" +
	"  # an indented comment: no process\n" +
	"console: bash -c 'for i in {1..600}; do (echo > /dev/tcp/127.0.0.1/${PORT}) >/dev/null 2>&1 && break || sleep 0.5; done; cd web && API_PORT=${PORT} env -u PORT bun run start:console'"

func TestReadProcfile(t *testing.T) {
	t.Parallel()

	want := []ProcEntry{
		{Index: 3, Name: "spanner", Command: " podman run --rm -p 127.0.0.1:${SPANNER_EMULATOR_PORT}:9010 gcr.io/cloud-spanner-emulator/emulator:1.5.56"},
		{Index: 4, Name: "server", Command: " bash -c 'go run -tags skipAuth ./cmd/bootstrap && go run -tags skipAuth .'"},
		{Index: 6, Name: "console", Command: " bash -c 'for i in {1..600}; do (echo > /dev/tcp/127.0.0.1/${PORT}) >/dev/null 2>&1 && break || sleep 0.5; done; cd web && API_PORT=${PORT} env -u PORT bun run start:console'"},
	}
	p := ReadProcfile(procfile)
	if diff := cmp.Diff(want, p.Entries()); diff != "" {
		t.Errorf("Entries() mismatch (-want +got):\n%s", diff)
	}
	if got := p.String(); got != procfile {
		t.Errorf("String() = %q, want the text as it was read", got)
	}
	for _, line := range []string{":console", "con sole: x", "# console: x", "web :x"} {
		if entries := ReadProcfile(line).Entries(); len(entries) != 0 {
			t.Errorf("ReadProcfile(%q).Entries() = %v, want none", line, entries)
		}
	}
}

func TestProcfileEdits(t *testing.T) {
	t.Parallel()

	const two = "server: go run .\nconsole: bun run start:console"
	tests := []struct {
		name string
		edit func(p *Procfile)
		want string
	}{
		{name: "InsertAfter a last line with no line end", edit: func(p *Procfile) { p.InsertAfter(1, "portal", " bun run start:portal") }, want: "server: go run .\nconsole: bun run start:console\nportal: bun run start:portal\n"},
		{name: "InsertAfter a line in the middle", edit: func(p *Procfile) { p.InsertAfter(0, "jobs", " go run ./cmd/jobs") }, want: "server: go run .\njobs: go run ./cmd/jobs\nconsole: bun run start:console"},
		{name: "Remove a line", edit: func(p *Procfile) { p.Remove(0) }, want: "console: bun run start:console"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			p := ReadProcfile(two)
			tt.edit(p)
			if got := p.String(); got != tt.want {
				t.Errorf("String() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCommandWords(t *testing.T) {
	t.Parallel()

	got := CommandWords(` bash -c 'for i in {1..600}; do (echo > /dev/tcp/127.0.0.1/${PORT}) >/dev/null 2>&1 && break; done; cd apps/portal/web && "bun" run start:portal|tee x'`)
	want := []string{"bash", "-c", "for", "i", "in", "{1..600}", "do", "echo", ">", "/dev/tcp/127.0.0.1/${PORT}", ">/dev/null", "2>", "1", "break", "done", "cd", "apps/portal/web", "bun", "run", "start:portal", "tee", "x"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("CommandWords() mismatch (-want +got):\n%s", diff)
	}
}
