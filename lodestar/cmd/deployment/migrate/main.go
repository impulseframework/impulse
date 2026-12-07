// Package main is the deployment's migration step: it applies the schema migrations
// and checks each auth's policy store against the release's role file, printing what a
// deploy should hear about before the release takes traffic. It reads the core and
// data configuration levels and nothing above them. With -seed it also applies the demo
// world and seeds the crew auth's persona cast, so a test environment holds the accounts
// the persona sign-in links to.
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
// A run that opens the data level, which every run but -version and a force does, gives
// the database one minute to answer.
//
// The command itself is the framework's (deployment.Main); pkg/deploy declares what it
// runs over.
package main

import (
	"github.com/impulseframework/impulse/deployment"
	"github.com/impulseframework/impulse/lodestar/pkg/deploy"
)

func main() {
	deployment.Main(deploy.Command())
}
