package resources

import (
	"time"

	"github.com/impulseframework/impulse"
)

type (
	// Sortie is one flight on a mission and the FIRST hop of the mission workflow's
	// membership chain: @stateRoot on the anchoring foreign key makes it a member, so the
	// uniform state binding is synthesized as a join path through MissionId and state =
	// 'underway' reads identically here and on the root. Its tenancy is its mission's
	// sector, declared as a join-path @domain through the same key.
	//
	// Sortie has its own UUID key and an ordinary foreign key rather than being
	// interleaved, so the second hop (SortieExpense) is a single-column foreign key.
	// PilotUserId names the pilot who flies it by the id of their account. Whoever adds a
	// sortie picks the pilot from the sector's people (@enumerate), a write names only a
	// person the writer can list, and a list of sorties shows the pilot's name beside the
	// id (pilotUserName), read from the sector's people for a reader who may list their
	// names. The column carries no foreign key to the accounts, on purpose: a flight's
	// record outlives its pilot's account. A key would leave the account's delete two
	// outcomes, refused while a sortie names it or, with @deletedWith on the column,
	// taking the sortie and its expenses with the account, and a mission's record wants
	// neither (the resource package's section 10, how a table should name a person). So
	// the account's delete leaves the sortie as it is, and its lists then show the pilot's
	// id and no name.
	//
	// LaunchedAt takes no NULL and nothing fills it, so a sortie's create must be given
	// it: the generated collection names it, with the mission, the ship and the pilot,
	// among the fields a create must carry (RequiredTags), and the role file's validation
	// warns for a role that may create a sortie and may not set one of them. The flight
	// lead's grant names all four (pkg/deploy pins that no role raises the warning, and
	// test/integration/required_on_create_test.go runs the lead's create). The lead also
	// lists the sector's people by name, which the pilot is picked from.
	//
	// A sortie goes with its mission and its expenses go with it, in code: the mission's
	// delete and the sortie's own (@deleteCascade, below) take each row through its own
	// delete. Whoever deletes must be allowed to delete each row, an expense's delete rule
	// is asked, so a penalty refuses the delete of its sortie and of its mission, and each
	// row's change event is written.
	//
	// Demonstrates: @stateRoot, @domain.join-path, create-under-parent, warning.required-field.
	//
	// @resource
	// @permissionScope(domain)
	// @deleteCascade(SortieExpense)
	// @order(LaunchedAt desc)
	// @page(default: 10, max: 100)
	Sortie struct {
		ID impulse.UUID `spanner:"Id"`
		// @stateRoot(Mission)
		// @domain(via: SectorID)
		MissionID impulse.UUID `spanner:"MissionId"`
		ShipID    impulse.UUID `spanner:"ShipId"`
		// @enumerate(CrewSectorUsers)
		PilotUserID string     `spanner:"PilotUserId"`
		LaunchedAt  time.Time  `spanner:"LaunchedAt"`
		ReturnedAt  *time.Time `spanner:"ReturnedAt"`
		Debrief     *string    `spanner:"Debrief"`
	}
)
