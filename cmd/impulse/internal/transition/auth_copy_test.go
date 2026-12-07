package transition

import (
	"strings"
	"testing"

	"github.com/impulseframework/impulse/app"
	"github.com/impulseframework/impulse/cmd/impulse/internal/authpkg"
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
// copied as they are.
func TestAuthCopyMethodKeepsValues(t *testing.T) {
	t.Parallel()

	const method = "// staffSettings builds the staff auth's settings.\nfunc (env *dataConfig) staffSettings(cookieKey string) *staff.Settings {\n\treturn &staff.Settings{\n\t\tCookieKey:   cookieKey,\n\t\tDefaultRole: \"staff\",\n\t\tRegion:      env.StaffRegion,\n\t}\n}"
	got := (&authCopy{from: "staff", pkg: "staff", to: "members", makes: true}).method(method)
	want := "// staffSettings builds the staff auth's settings.\nfunc (env *dataConfig) membersSettings(cookieKey string) *members.Settings {\n\treturn &members.Settings{\n\t\tCookieKey:   cookieKey,\n\t\tDefaultRole: \"staff\",\n\t\tRegion:      env.StaffRegion,\n\t}\n}"
	if got != want {
		t.Errorf("method() = %q, want %q", got, want)
	}
}

// TestMethodSettingsKeepsAValueWithAComma holds the inline Settings literal a directory auth's
// construction is given to its elements whole: one whose value holds a comma stays one.
func TestMethodSettingsKeepsAValueWithAComma(t *testing.T) {
	t.Parallel()

	au := Auth{Name: "partners", Methods: []authpkg.Method{{Kind: app.MethodGoogle, Name: "google", Authority: AuthorityApplication}}}
	statements := "partnersAuth, err := partners.New(ctx, client, &partners.Settings{CookieKey: cookieKey, Label: \"a, b\"})\nif err != nil {\n\treturn nil, err\n}"
	var ch Change
	got, _, err := au.methodSettings("data.go", dataLevel(""), statements, &authpkg.Spec{Methods: au.Methods}, "/login", &ch)
	if err != nil {
		t.Fatalf("methodSettings() error = %v", err)
	}
	want := "partnersAuth, err := partners.New(ctx, client, &partners.Settings{\n\tCookieKey: cookieKey,\n\tLabel: \"a, b\",\n\tLoginURL: \"/login\",\n})\nif err != nil {\n\treturn nil, err\n}"
	if got != want {
		t.Errorf("methodSettings() = %q, want %q", got, want)
	}
}

// TestAuthApplyHandsTheCopiedComment holds a copied settings method to the edit handed to
// the agent: its comment, the first auth's word for word, to reword.
func TestAuthApplyHandsTheCopiedComment(t *testing.T) {
	t.Parallel()

	ch := added(t, withDeskOutlet(t, directoryRoles(t)), &Auth{Name: "partners", Outlet: app.DefaultOutletName})
	for _, h := range ch.Handed {
		if h.File == baseDataLevel && strings.HasPrefix(h.What, "the comment over `partnersSettings` is the one over `staffSettings`, copied word for word") {
			return
		}
	}
	t.Errorf("Handed = %+v, want the copied comment's rewording on %s", ch.Handed, baseDataLevel)
}
