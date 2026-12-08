package words

import "testing"

// TestInWords pins how a code name is spelled as words: in lower case, cut where the
// name's case or its separators change, and a plural acronym, capital letters and the s
// that ends them, kept whole as written.
func TestInWords(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		want string
	}{
		{name: "HangarPasses", want: "hangar passes"},
		{name: "dueDate", want: "due date"},
		{name: "WingID", want: "wing id"},
		{name: "crewGroups", want: "crew groups"},
		{name: "HQAuditor", want: "hq auditor"},
		{name: "night_shift_lead", want: "night shift lead"},
		{name: "Night shift lead", want: "night shift lead"},
		{name: "crewIds", want: "crew ids"},
		{name: "HTTPStatus", want: "http status"},
		{name: "", want: ""},
		{name: "crewIDs", want: "crew IDs"},
		{name: "IDs", want: "IDs"},
		{name: "CrewIDs", want: "crew IDs"},
		{name: "crewIDsList", want: "crew IDs list"},
		{name: "userURLs", want: "user URLs"},
		{name: "night_shift_IDs", want: "night shift IDs"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := InWords(tt.name); got != tt.want {
				t.Errorf("InWords(%q) = %q, want %q", tt.name, got, tt.want)
			}
		})
	}
}

// TestRoleInWords pins how a sentence a person reads names a role: as a role picker shows
// it, its words in lower case with the first in upper case, never its code name.
func TestRoleInWords(t *testing.T) {
	t.Parallel()

	tests := []struct {
		role string
		want string
	}{
		{role: "NightShiftLead", want: "Night shift lead"},
		{role: "SuperAdministrator", want: "Super administrator"},
		{role: "Reader", want: "Reader"},
		{role: "night_shift_lead", want: "Night shift lead"},
		{role: "Night shift lead", want: "Night shift lead"},
		{role: "HQAuditor", want: "Hq auditor"},
		{role: "KeyIDs", want: "Key IDs"},
		{role: "", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.role, func(t *testing.T) {
			t.Parallel()

			if got := RoleInWords(tt.role); got != tt.want {
				t.Errorf("RoleInWords(%q) = %q, want %q", tt.role, got, tt.want)
			}
		})
	}
}

// TestWithArticle pins the article before a word: picked by how the word is said aloud,
// as the browser package picks it (articleFor), never by its first letter alone.
func TestWithArticle(t *testing.T) {
	t.Parallel()

	tests := []struct {
		word string
		want string
	}{
		{word: "HQ unit", want: "an HQ unit"},
		{word: "SSO office", want: "an SSO office"},
		{word: "URL", want: "a URL"},
		{word: "hour", want: "an hour"},
		{word: "honest broker", want: "an honest broker"},
		{word: "unit", want: "a unit"},
		{word: "university", want: "a university"},
		{word: "union", want: "a union"},
		{word: "user group", want: "a user group"},
		{word: "utility", want: "a utility"},
		{word: "European office", want: "a European office"},
		{word: "one-person shop", want: "a one-person shop"},
		{word: "office", want: "an office"},
		{word: "outlet", want: "an outlet"},
		{word: "unimportant thing", want: "an unimportant thing"},
		{word: "uninsured driver", want: "an uninsured driver"},
		{word: "sector", want: "a sector"},
		{word: "tenant", want: "a tenant"},
		{word: "", want: "a "},
	}
	for _, tt := range tests {
		t.Run(tt.word, func(t *testing.T) {
			t.Parallel()

			if got := WithArticle(tt.word); got != tt.want {
				t.Errorf("WithArticle(%q) = %q, want %q", tt.word, got, tt.want)
			}
		})
	}
}

// TestPlural holds the plural rule to the generator's cases (Test_client_pluralize), which
// call it through the generator's client.
func TestPlural(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		value     string
		overrides map[string]string
		want      string
	}{
		{name: "default rule", value: "Book", want: "Books"},
		{name: "consonant y suffix", value: "City", want: "Cities"},
		{name: "vowel y suffix", value: "Day", want: "Days"},
		{name: "s suffix", value: "Class", want: "Classes"},
		{name: "x suffix", value: "Box", want: "Boxes"},
		{name: "vowel z suffix doubles", value: "Quiz", want: "Quizzes"},
		{name: "consonant z suffix", value: "Waltz", want: "Waltzes"},
		{name: "zz suffix", value: "Buzz", want: "Buzzes"},
		{name: "ch suffix", value: "LenderBranch", want: "LenderBranches"},
		{name: "sh suffix", value: "Flash", want: "Flashes"},
		{name: "the table of each domain's users", value: "CrewDomainUser", want: "CrewDomainUsers"},
		{name: "override", value: "Person", overrides: map[string]string{"Person": "People"}, want: "People"},
		{name: "an override for another name", value: "Tenant", overrides: map[string]string{"Person": "People"}, want: "Tenants"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := Plural(tt.value, tt.overrides); got != tt.want {
				t.Errorf("Plural(%q) = %q, want %q", tt.value, got, tt.want)
			}
		})
	}
}
