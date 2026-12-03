package rpc

import (
	"context"
	"time"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/eventsource"
	"github.com/impulseframework/impulse/httpio"
	"github.com/impulseframework/impulse/lodestar/pkg/resources"
	"github.com/impulseframework/impulse/resource"
)

type (
	// LaunchMission moves a mission claimed -> underway and creates its first sortie
	// (ship and pilot) in the same transaction — a transition with a visible side
	// effect one hop down the workflow. ShipID and PilotUserID each carry the
	// field-scope @enumerate, so the launch dialog draws a picker of the sector's ships
	// and one of the sector's people, and the generated handler holds each to a row the
	// caller can list.
	//
	// Demonstrates: @transition, @enumerate.
	//
	// @rpc
	// @permissionScope(domain)
	// @transition(Mission, from: claimed, to: underway)
	LaunchMission struct {
		// @target
		MissionID impulse.UUID
		// @enumerate(Ships)
		ShipID impulse.UUID
		// PilotUserID names the pilot who flies the sortie by the id of their account,
		// picked from the sector's people.
		//
		// @enumerate(CrewSectorUsers)
		PilotUserID string
	}
)

// Execute runs inside the handler's transaction.
func (m *LaunchMission) Execute(ctx context.Context, txn resource.ReadWriteTransaction, _ *Client) error {
	if m.PilotUserID == "" {
		return httpio.NewBadRequestMessage("pilotUserId is required")
	}

	patch, err := resources.NewSortieCreatePatch()
	if err != nil {
		return errors.Wrap(err, "resources.NewSortieCreatePatch()")
	}
	patch.SetMissionID(m.MissionID).
		SetShipID(m.ShipID).
		SetPilotUserID(m.PilotUserID).
		SetLaunchedAt(time.Now().UTC())
	if err := patch.Buffer(ctx, txn, eventsource.UserEvent(ctx)); err != nil {
		return errors.Wrap(err, "resources.SortieCreatePatch.Buffer()")
	}

	return nil
}
