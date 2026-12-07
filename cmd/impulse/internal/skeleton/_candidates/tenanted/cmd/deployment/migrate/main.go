// Package main is the deployment's migration step: it applies the schema migrations,
// checks the release's role policy against what the permission engine's store holds, and
// invites the first administrator of each auth pkg/deploy names with an Administrator
// while nobody of the auth holds the Super Administrator role, by an invitation mailed to
// the address the placement names. It reads the core and data configuration levels and
// nothing above them.
//
// A run that opens the data level, which every run but -version and a force does, gives
// the database one minute to answer. A database that has not answered by then stops the
// run with one sentence that names the database and its instance, and a non-zero exit:
// the command does not wait on a database that is not there.
//
// Three flags make it the instrument for the states the migration runner refuses to
// guess at. -version prints what each migrations table (schema, data) says about the
// database and exits; -force <n> and -force-data <n> set a table to a version, clean
// (-1 for no version), print the row before and after, and exit. None of them applies a
// migration, so a force refuses -seed and -version. The pipeline passes them from the
// operations workflow (bedrock deploy migrate); they work anywhere the job runs.
//
// -retire-secret <variable> retires one version of the application secret, named by the
// variable the version is handed over in (APP_SECRET_KEY_1): every stored secret field
// that names the version is opened and written again under the current version, and a
// final read confirms none is left. It exits 0 only then, so the deployment disables the
// version only when no stored value needs it; it prints how many values of each field it
// wrote and never a value, refuses the current version, and is safe to run again. Its
// environment is the migration's with one variable for each enabled version, the one
// being retired among them. It applies no migration and goes with no other flag.
//
// -reinvite-administrator <auth>, a flag of the command where an auth invites a first
// administrator, sends the invitation again, for mail that was lost: it withdraws the
// standing invitation of the named auth, so the earlier link no longer opens, and mails a
// fresh one to the address the placement names. It refuses once somebody holds the Super Administrator role in the
// auth, since somebody is then there to invite the others, and while the environment has
// no mailbox to send as. Its environment is the migration's. It applies no migration and
// goes with no other flag.
//
// The command writes what it did about an invitation, the address and when it runs out,
// and never the invitation's link: whoever opens the link becomes the administrator, so
// it is in the mailed message alone.
//
// The command itself is the framework's (deployment.Main); pkg/deploy declares what it
// runs over.
package main

import (
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/tenanted/pkg/deploy"
	"github.com/impulseframework/impulse/deployment"
)

func main() {
	deployment.Main(deploy.Command())
}
