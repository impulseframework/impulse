// Package main bootstraps a development database in a Spanner emulator: it creates the
// instance and database, runs the deployment's steps (the schema migrations, then the
// role policy check of each auth), seeds the development tenants, and creates the
// development logins. It refuses to run against anything but an emulator.
//
// Tenancy is data, not a compiled-in list: the tenants are seeded before the logins so
// that a login's single-tenant membership names a tenant the roster lists. The roles
// need no step per tenant, since a domain role is held in every tenant domain.
package main

import (
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/config"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/deploy"
	"github.com/impulseframework/impulse/deployment"
)

func main() {
	deployment.BootstrapMain(&deployment.Bootstrap[*config.DataConfiguration]{
		Command: deploy.Command(),
		Seeded:  "Seeded the development tenants from %s",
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
				Tenants: func(data *config.DataConfiguration) deployment.TenantNames {
					return data.TenantRoster()
				},
			},
			{
				Key:     "members",
				Created: "member",
				Named:   "member",
				Accounts: func(data *config.DataConfiguration) deployment.LoginAccounts {
					return data.Members().Session().API()
				},
				Roles: func(data *config.DataConfiguration) access.UserManager {
					return data.Members().Access().UserManager()
				},
				Tenants: func(data *config.DataConfiguration) deployment.TenantNames {
					return data.TenantRoster()
				},
			},
		},
	})
}
