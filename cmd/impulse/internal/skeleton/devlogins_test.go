package skeleton

import (
	"encoding/json"
	"io/fs"
	"strings"
	"testing"
)

// developmentIdentities is the file of a candidate's development logins, which its
// bootstrap reads (deployment.IdentitiesFile).
const developmentIdentities = "cmd/bootstrap/users.json"

// TestDevelopmentLoginsCarryANameAndAnAddress holds every development login of every
// candidate, in every list, to a person's name and an email address, so a new
// application's first sign-in goes straight to its code and its pages show a name in
// place of the login: the name is not empty, and the address is the login at
// example.com, or the login itself where the login is an address.
func TestDevelopmentLoginsCarryANameAndAnAddress(t *testing.T) {
	t.Parallel()

	candidates, err := Candidates()
	if err != nil {
		t.Fatalf("Candidates() error = %v", err)
	}
	for _, candidate := range candidates {
		t.Run(candidate.Name, func(t *testing.T) {
			t.Parallel()

			sub, err := FS(candidate.Name)
			if err != nil {
				t.Fatalf("FS() error = %v", err)
			}
			data, err := fs.ReadFile(sub, developmentIdentities)
			if err != nil {
				t.Fatalf("fs.ReadFile() error = %v", err)
			}
			var lists map[string][]struct {
				User  string  `json:"user"`
				Name  *string `json:"name"`
				Email *string `json:"email"`
			}
			if err := json.Unmarshal(data, &lists); err != nil {
				t.Fatalf("json.Unmarshal(%s) error = %v", developmentIdentities, err)
			}
			entries := 0
			for list, logins := range lists {
				for _, login := range logins {
					entries++
					if login.Name == nil || *login.Name == "" {
						t.Errorf("%s: the login %q of %q has no name", developmentIdentities, login.User, list)
					}
					address := login.User + "@example.com"
					if strings.Contains(login.User, "@") {
						address = login.User
					}
					if login.Email == nil || *login.Email != address {
						t.Errorf("%s: the login %q of %q has the email address %s, want %q", developmentIdentities, login.User, list, quoted(login.Email), address)
					}
				}
			}
			if entries == 0 {
				t.Errorf("%s holds no login", developmentIdentities)
			}
		})
	}
}

// quoted is a member's value as the failures print it, or "none" where the entry left
// it out.
func quoted(value *string) string {
	if value == nil {
		return "none"
	}

	return `"` + *value + `"`
}
