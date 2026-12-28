package transition

import (
	"strings"
	"testing"
)

// dataLevel wraps a constructor's body in a data level.
func dataLevel(body string) []byte {
	return []byte("package config\n\nfunc NewDataConfiguration(ctx context.Context) (*DataConfiguration, error) {\n" + body + "\n\treturn &DataConfiguration{}, nil\n}\n")
}

// TestAuthCopyConstruction holds the copy of the first auth's construction to its syntax: the
// variable renamed as an identifier, the package's name in its selectors and the error's
// words, and nothing copied where the error is not checked directly after it.
func TestAuthCopyConstruction(t *testing.T) {
	t.Parallel()

	copied := &authCopy{from: "staff", pkg: "staff", to: "members", makes: true}
	tests := []struct {
		name   string
		body   string
		want   string
		wantOK bool
	}{
		{
			name:   "a variable whose letters begin another name",
			body:   "\tauth, err := staff.New(ctx, client, authOptions, staff.Signals(signals))\n\tif err != nil {\n\t\treturn nil, errors.Wrap(err, \"staff.New()\")\n\t}\n\trole := \"staff\"\n\t_ = role\n",
			want:   "membersAuth, err := members.New(ctx, client, authOptions, members.Signals(signals))\nif err != nil {\n\treturn nil, errors.Wrap(err, \"members.New()\")\n}",
			wantOK: true,
		},
		{
			name: "the error checked after another statement",
			body: "\tstaffAuth, err := staff.New(ctx, client)\n\tlog(staffAuth)\n\tif err != nil {\n\t\treturn nil, err\n\t}\n",
		},
		{
			name: "no construction",
			body: "\tclient := newClient()\n\t_ = client\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, _, ok := copied.construction("data.go", dataLevel(tt.body))
			if ok != tt.wantOK || got != tt.want {
				t.Errorf("construction() = %q, %v, want %q, %v", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

// TestAuthCopyMethodKeepsValues holds a settings method's copy to its names: a value that
// happens to be the first auth's name, and a field of the environment named for it, are
// copied as they are, and so is the doc comment, word for word: no text is renamed.
func TestAuthCopyMethodKeepsValues(t *testing.T) {
	t.Parallel()

	const method = "// staffSettings builds the staff auth's settings.\nfunc (env *dataConfig) staffSettings(cookieKey string) *staff.Settings {\n\treturn &staff.Settings{\n\t\tCookieKey:   cookieKey,\n\t\tDefaultRole: \"staff\",\n\t\tRegion:      env.StaffRegion,\n\t}\n}"
	got := (&authCopy{from: "staff", pkg: "staff", to: "members", makes: true}).method(method)
	want := "// staffSettings builds the staff auth's settings.\nfunc (env *dataConfig) membersSettings(cookieKey string) *members.Settings {\n\treturn &members.Settings{\n\t\tCookieKey:   cookieKey,\n\t\tDefaultRole: \"staff\",\n\t\tRegion:      env.StaffRegion,\n\t}\n}"
	if got != want {
		t.Errorf("method() = %q, want %q", got, want)
	}
}

// TestAuthApplyWritesTheSkeletonsComment holds the settings method written over an
// application as the skeleton writes it to its comment: the skeleton's for the new auth,
// and nothing is handed for it or given to read. What is left is the two lines the
// command lists on such an application (the first administrator's roles, Close).
func TestAuthApplyWritesTheSkeletonsComment(t *testing.T) {
	t.Parallel()

	a := newBase(t, "staff")
	if _, och := applied(t, a, Outlet{Name: "portal", Prefix: "portal/api", Sessions: true, Auth: "staff", Fresh: true}); och.Obligations() != 0 {
		t.Fatalf("the outlet the auth is added to left %d obligation(s): %+v", och.Obligations(), och)
	}
	ch := added(t, mustDiscover(t, a.Root), &Auth{Name: "partners", Outlet: "portal"})
	if len(ch.Handed) != 0 || len(ch.Left) != 0 || len(ch.ToRead) != 0 {
		t.Errorf("Handed = %+v, Left = %q, ToRead = %q, want none", ch.Handed, ch.Left, ch.ToRead)
	}
	if len(ch.Skipped) != 2 || !strings.HasPrefix(ch.Skipped[0], "pkg/auth/partners/foothold.go: the first administrator the migrate command invites") || ch.Skipped[1] != "pkg/config/data.go: Close releases the staff auth and not the partners auth; release it beside the staff auth (c.partners.Close())" {
		t.Errorf("Skipped = %q, want the two lines the command lists on such an application", ch.Skipped)
	}
	data := read(t, a, baseDataLevel)
	if want := "// partnersSettings builds the partners auth's settings: the generated collection its default\n"; !strings.Contains(data, want) {
		t.Errorf("%s lacks %q:\n%s", baseDataLevel, want, data)
	}
	if strings.Count(data, "// staffSettings builds the staff auth's settings") != 1 {
		t.Errorf("%s does not hold the staff auth's comment once, over its own method:\n%s", baseDataLevel, data)
	}
}
