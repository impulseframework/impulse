// Package main bootstraps a development database in a Spanner emulator: it creates the
// instance and database, runs the deployment's steps (the schema migrations, then the
// role policy check), and creates the development logins. It refuses to run against
// anything but an emulator.
package main

import (
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/solo/pkg/config"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/solo/pkg/deploy"
	"github.com/impulseframework/impulse/deployment"
)

func main() {
	deployment.BootstrapMain(&deployment.Bootstrap[*config.DataConfiguration]{
		Command: deploy.Command(),
		Logins: []deployment.Logins[*config.DataConfiguration]{
			{
				Key:       "users",
				Created:   "login",
				Named:     "user",
				Passwords: true,
				Accounts: func(data *config.DataConfiguration) deployment.LoginAccounts {
					return data.Staff().Session().API()
				},
				Roles: func(data *config.DataConfiguration) access.UserManager {
					return data.UserManager()
				},
			},
		},
	})
}
