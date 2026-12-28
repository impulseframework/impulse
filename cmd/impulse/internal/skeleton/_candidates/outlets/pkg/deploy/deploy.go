// Package deploy holds the database steps a deployment runs and the development
// bootstrap reuses: applying the schema migrations, checking the release's role policy
// against what the permission engine's store holds, inviting the first administrator of
// each auth its Command names with an Administrator while nobody of the auth holds the
// Super Administrator role, and bringing the feature flags to the release's declarations.
//
// The steps themselves are the framework's (the deployment package); this package says
// what they run over.
package deploy

import (
	"context"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/auth/members"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/auth/staff"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/config"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton/_candidates/outlets/pkg/resources"
	"github.com/impulseframework/impulse/deployment"
	database "github.com/impulseframework/impulse/resource/database/spanner"
)

// Command is the application's migrate command: how its data level opens, its auths,
// its feature flags and the resources that hold a secret.
func Command() *deployment.Command[*config.DataConfiguration] {
	return &deployment.Command[*config.DataConfiguration]{
		Database: func(ctx context.Context) (database.Settings, error) {
			settings, err := config.LoadDatabaseSettings(ctx)
			if err != nil {
				return database.Settings{}, errors.Wrap(err, "config.LoadDatabaseSettings()")
			}

			return settings.Settings, nil
		},
		// Build each level the migrate command needs by calling its constructor in Open itself; bedrock does not look inside the functions you call.
		Open:     config.NewDataConfiguration,
		Close:    (*config.DataConfiguration).Close,
		Resource: (*config.DataConfiguration).ResourceClient,
		Auths: []deployment.Auth[*config.DataConfiguration]{
			{
				Name: staff.Name,
				Engine: func(data *config.DataConfiguration) *access.Client {
					return data.Staff().Access()
				},
				Administrator: func(data *config.DataConfiguration) *deployment.Administrator {
					return &deployment.Administrator{Email: data.StaffAdministrator(), Invite: data.Staff().InviteAdministrator, Reinvite: data.Staff().ReinviteAdministrator}
				},
			},
			{
				Name: members.Name,
				Engine: func(data *config.DataConfiguration) *access.Client {
					return data.Members().Access()
				},
				Administrator: func(data *config.DataConfiguration) *deployment.Administrator {
					return &deployment.Administrator{Email: data.MembersAdministrator(), Invite: data.Members().InviteAdministrator, Reinvite: data.Members().ReinviteAdministrator}
				},
			},
		},
		Features:      resources.Features(),
		SecretHolders: resources.SecretHolders(),
	}
}
