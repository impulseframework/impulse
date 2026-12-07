package transition

import (
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/app"
)

// The tests half of add tenancy. An application with tenants asks more of the two test
// harnesses than the base's give: the configurer answers the tenant roster and what each
// tenant declares, the auth is handed the generated maker, and the identity client is
// built over it. So the base's harnesses stop compiling the moment the application gains
// tenants, and with them every suite of the two packages. Where the application's
// harnesses are the base's still, the command writes them again with what the tenants
// need, so the application passes go vet and its own tests as it was made; where somebody
// has changed one, both are left as they are and the brief says what each builds.

// tenancyBaseTests are the base's tests the command writes again: the two harnesses.
func tenancyBaseTests() []string {
	return slices.Clone(tenancyHarnesses)
}

// baseTestsAuth names the auth the application's tests are the base's for: the auth
// impulse new rendered them with. It is empty where a harness is no longer what the base
// wrote.
func (tn Tenancy) baseTestsAuth(a *app.App) string {
	for i := range a.AuthPackages {
		auth := a.AuthPackages[i].Name
		if !slices.ContainsFunc(tenancyBaseTests(), func(rel string) bool {
			return !asTheBaseRenders(a, rel, auth)
		}) {
			return auth
		}
	}

	return ""
}

// writeSuites brings the tests the application carries from the base up to an application
// with tenants, where they are the base's still: the two harnesses and the test of the
// role files are written again. It takes no test of the application out.
func (tn Tenancy) writeSuites(a *app.App, ch *Change) error {
	return tn.writeHarnesses(a, ch)
}

// writeHarnesses writes the application's two test harnesses and its test of the role
// files for an application with tenants, in the place of the base's. It writes nothing
// where the harnesses build the roster already, as the ones a start with no password
// writes do, or where they are not the base's.
func (tn Tenancy) writeHarnesses(a *app.App, ch *Change) error {
	if tn.harnessesBuilt(a) {
		return nil
	}
	auth := tn.baseTestsAuth(a)
	if auth == "" {
		return nil
	}
	data := &suiteData{Record: tn.Record(), OneTenant: tn.OneTenantPerPerson, Directories: !tn.NoDirectories, North: devTenantNorth}
	files, err := renderSuites(passwordTenantsSuites, data, modulePath(a), auth)
	if err != nil {
		return err
	}
	written := make([]string, 0, len(files))
	for rel := range files {
		if !slices.Contains(tenancyHarnesses, rel) && !asTheBaseRenders(a, rel, auth) {
			ch.skipf("%s: not as the base writes it, so it was left as it is: where it hands accesstest.ServesUnconditionalGrants no tenant, hand it a %s of the development seed, in which a role held in a %s is asked about, as the tenanted skeleton's test of the same name does", rel, tn.oneLower(), tn.oneLower())

			continue
		}
		written = append(written, rel)
	}
	sort.Strings(written)
	for _, rel := range written {
		if err := os.WriteFile(a.Abs(rel), files[rel], 0o644); err != nil {
			return errors.Wrap(err, "os.WriteFile()")
		}
	}
	ch.didf("%s: the base's tests written again for an application with %s, each proving what it proved: the authorization suite's harness builds the %s roster over the test client, adds the generated matrix's %s to it and builds the %s auth's identity client over the generated maker and the roles a %s's administrator holds; the integration harness applies the development seed beside the schema, builds the roster over the test database and starts it, and hands the auth the maker and what each %s declares; and the test of the role files holds a role held in a %s to the engine in a %s of the seed", strings.Join(written, ", "), tn.manyLower(), tn.oneLower(), tn.oneLower(), auth, tn.oneLower(), tn.oneLower(), tn.oneLower(), tn.oneLower())

	return nil
}
