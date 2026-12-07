package check

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"sort"

	"github.com/go-playground/errors/v5"

	"github.com/impulseframework/impulse/app"
)

// conditionsProven verifies that every conditional grant in a role file the release hands
// to the permission engine is proven by a test case: one that calls the test helper
// accesstest.ProvesGrant with the grant's coordinates, over seeded rows. The generated authorization
// matrix runs a fake engine with unconditional grants and the deploy-time validation reads
// the grammar, so whether a condition does what its author meant on real rows is proven
// nowhere else. The check reads the call; the helper proves at test time that the call
// still matches the file.
type conditionsProven struct{}

// conditionsProvenName is the check's name.
const conditionsProvenName = "conditions-proven"

func (conditionsProven) Name() string { return conditionsProvenName }

func (conditionsProven) Describe() string {
	return "every conditional grant in a role file handed to the permission engine is named by a test case calling accesstest.ProvesGrant(t, <auth>.Roles(), role, permission, resource, condition), the test helper that fails when the case no longer matches the file"
}

// Meaning explains the obligation for the handoff brief: how a conditional grant is proven.
func (conditionsProven) Meaning() string {
	return "A conditional grant is proven by one test case over seeded rows, Lodestar's pattern: seed rows on both sides of the condition in `schema/devseed` (the first conditional grant in an application brings that directory with it; `impulse add tenancy` already creates one), a login holding the role in `cmd/bootstrap/users.json`, the request through the served harness in `test/integration`, and the expectation derived from the grant and the seed, never from an observed response: a row the condition admits answers, a row it refuses is refused (a read answers not found, a write forbidden). Write the case table-driven, and name the grant it proves with the access package's test helper, `accesstest.ProvesGrant(t, <auth>.Roles(), role, permission, resource, condition)`, whose coordinates are literals: the helper parses the auth's embedded role file when the test runs and fails when the grant is gone or its condition reads differently, and the conditions-proven check reads the call to find the grants no case names. Unconditional grants need no case; the generic test in `test/integration/grants_test.go` proves every one of them live. A case may still pin an unconditional grant its suite depends on, with an empty condition: the helper then fails when the file puts a condition on that grant or drops it, and the check takes the call where the file carries the grant with no condition. Run `impulse check` until it is clean."
}

// grant is one conditional grant's coordinates inside a role file.
type grant struct {
	Role       string
	Permission string
	Resource   string
	Condition  string
}

// rolesFile is a role file the release hands to the permission engine, with the auth
// package embedding it.
type rolesFile struct {
	Auth *app.AuthPackage
	// Path is the root-relative role file.
	Path string
}

func (c conditionsProven) Run(_ context.Context, env *Env) Result {
	a := env.App
	if len(a.AuthPackages) == 0 {
		return skip(c.Name(), "no auth package")
	}
	files := engineRolesFiles(a)
	if len(files) == 0 {
		return skip(c.Name(), "no role file reaches access.WithDefaultRoles (see auths-wired)")
	}

	proofs, details := readProofs(a, files)
	var proven, unproven int
	var counts []string
	for _, f := range files {
		grants, plain, err := roleFileGrants(a.Abs(f.Path))
		if err != nil {
			details = append(details, fmt.Sprintf("%s: cannot be read: %v", f.Path, errors.Cause(err)))

			continue
		}
		claimed := proofs[f.Path]
		provenHere := 0
		for _, g := range grants {
			if _, ok := claimed[g]; ok {
				delete(claimed, g)
				provenHere++

				continue
			}
			unproven++
			details = append(details, fmt.Sprintf("%s: %s %s %s under %q is proven by no test case; write one over seeded rows and name the grant in it: accesstest.ProvesGrant(t, %s.%s(), %q, %q, %q, %q)",
				f.Path, g.Role, g.Permission, g.Resource, g.Condition, f.Auth.Name, authRoles, g.Role, g.Permission, g.Resource, g.Condition))
		}
		// A case may also pin a grant that carries no condition, one its suite depends on
		// as it is: the helper fails when the file puts a condition there or drops the
		// grant. Such a call is taken where the file carries the grant so, and proves no
		// conditional grant.
		for g := range claimed {
			if g.Condition == "" && plain[g] {
				delete(claimed, g)
			}
		}
		details = append(details, staleProofs(f.Path, claimed)...)
		proven += provenHere
		if len(grants) == 0 {
			counts = append(counts, fmt.Sprintf("%s: 0 conditional grants", f.Path))
		} else {
			counts = append(counts, fmt.Sprintf("%s: %d conditional grant(s) proven", f.Path, provenHere))
		}
	}
	if len(details) > 0 {
		summary := fmt.Sprintf("%d conditional grant(s) proven by no test case", unproven)
		if problems := len(details) - unproven; problems > 0 {
			summary += fmt.Sprintf("; %d accesstest.ProvesGrant call(s) or role file(s) the check cannot read", problems)
		}

		return fail(c.Name(), summary, details...)
	}
	result := pass(c.Name(), fmt.Sprintf("%d conditional grant(s) across %d role file(s), each proven by a test case", proven, len(files)))
	result.Details = counts

	return result
}

// engineRolesFiles lists the role files the release hands to the permission engine: each
// auth package's embedded file whose Roles() some access.WithDefaultRoles call takes.
func engineRolesFiles(a *app.App) []rolesFile {
	var files []rolesFile
	for i := range a.AuthPackages {
		p := &a.AuthPackages[i]
		if len(defaultRolesOf(a, p)) == 0 {
			continue
		}
		files = append(files, rolesFile{Auth: p, Path: rolesFileOf(p)})
	}

	return files
}

// readProofs groups the accesstest.ProvesGrant calls by the role file they name, each grant to the
// positions claiming it, and returns the calls the check cannot read as findings.
func readProofs(a *app.App, files []rolesFile) (proofs map[string]map[grant][]string, details []string) {
	byPackage := map[string]string{}
	for _, f := range files {
		byPackage[f.Auth.Path] = f.Path
	}
	proofs = map[string]map[grant][]string{}
	for i := range a.GrantProofs {
		p := &a.GrantProofs[i]
		pos := fmt.Sprintf("%s:%d", p.File, p.Line)
		if p.Problem != "" {
			details = append(details, fmt.Sprintf("%s: accesstest.ProvesGrant %s, so the check cannot read which grant the case proves", pos, p.Problem))

			continue
		}
		file, ok := byPackage[p.RolesPackage]
		if !ok {
			details = append(details, fmt.Sprintf("%s: accesstest.ProvesGrant names the %s() of %s, which is not an auth package whose role file reaches the permission engine", pos, authRoles, p.RolesPackage))

			continue
		}
		if proofs[file] == nil {
			proofs[file] = map[grant][]string{}
		}
		g := grant{Role: p.Role, Permission: p.Permission, Resource: p.Resource, Condition: p.Condition}
		proofs[file][g] = append(proofs[file][g], pos)
	}

	return proofs, details
}

// staleProofs lists the calls left over after matching: each names a grant the file does
// not carry, so its case fails at test time until the call matches the file again.
func staleProofs(file string, leftover map[grant][]string) []string {
	var details []string
	for g, positions := range leftover {
		sort.Strings(positions)
		for _, pos := range positions {
			details = append(details, fmt.Sprintf("%s: accesstest.ProvesGrant names a grant %s does not carry (%s %s %s %s); the case fails at test time until the call matches the file", pos, file, g.Role, g.Permission, g.Resource, conditionWords(g.Condition)))
		}
	}
	sort.Strings(details)

	return details
}

// conditionWords spells the condition a call names a grant under: the condition itself,
// or that the call names the grant with none.
func conditionWords(condition string) string {
	if condition == "" {
		return "with no condition"
	}

	return fmt.Sprintf("under %q", condition)
}

// rolesDocument is the generic shape of a role file: the roles by scope, each role's
// grants by permission, and on each grant the resource and the condition it may carry.
// It is read generically so a role file of any application is read the same way.
type rolesDocument struct {
	Roles struct {
		Global []rolesRole `json:"global"`
		Domain []rolesRole `json:"domain"`
	} `json:"roles"`
}

type rolesRole struct {
	Name        string `json:"name"`
	Permissions map[string][]struct {
		Resource  string   `json:"resource"`
		Fields    []string `json:"fields"`
		Condition string   `json:"condition"`
	} `json:"permissions"`
}

// readRolesFile reads a role file generically.
func readRolesFile(abs string) (rolesDocument, error) {
	var doc rolesDocument
	raw, err := os.ReadFile(abs)
	if err != nil {
		return doc, errors.Wrap(err, "os.ReadFile()")
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return doc, errors.Wrap(err, "json.Unmarshal()")
	}

	return doc, nil
}

// roleFileGrants reads the grants of a role file: the conditional ones in file order (the
// global roles, then the domain roles, each role's permissions by name, each permission's
// grants as written), and the ones that carry no condition as a set, each with an empty
// Condition.
func roleFileGrants(abs string) (conditional []grant, plain map[grant]bool, err error) {
	doc, err := readRolesFile(abs)
	if err != nil {
		return nil, nil, err
	}
	plain = map[grant]bool{}
	for _, role := range slices.Concat(doc.Roles.Global, doc.Roles.Domain) {
		permissions := make([]string, 0, len(role.Permissions))
		for p := range role.Permissions {
			permissions = append(permissions, p)
		}
		sort.Strings(permissions)
		for _, p := range permissions {
			for _, g := range role.Permissions[p] {
				found := grant{Role: role.Name, Permission: p, Resource: g.Resource, Condition: g.Condition}
				if g.Condition == "" {
					plain[found] = true

					continue
				}
				conditional = append(conditional, found)
			}
		}
	}

	return conditional, plain, nil
}
