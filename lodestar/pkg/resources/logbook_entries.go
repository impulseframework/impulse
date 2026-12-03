package resources

import (
	"cloud.google.com/go/civil"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/resource"
)

type (
	// LogbookEntry is one entry of a crew member's logbook: the one table of the
	// demonstration that is neither a sector's nor Headquarters'. Each entry belongs to the
	// crew account that wrote it (@belongsToAccount on UserID): the server fills the column
	// from whoever creates the row and never lets it change, the person reaches their own
	// entries in every sector and outside every sector with no role, no role of the crew
	// names the table, and the entries go with the account, whoever deletes it, and with a
	// sector's delete that takes the account.
	//
	// An entry has a title, which is what the logbook's rows are known by (@name), and may
	// continue an earlier entry (ContinuesID). The field's picker lists the logbook, so it
	// offers a crew member their own entries, and a write that names somebody else's entry
	// is answered as one that names a row that is not there. The column has no foreign key:
	// an earlier entry can be deleted while a later one still names it. The logbook keeps a
	// change history (Config). When an entry is pointed at another, its change record keeps
	// the title of each entry as it was and, because each row of the logbook belongs to one
	// account, the account each belonged to. The crew member reads those titles in the
	// entry's history with no role, still after the earlier entry is deleted. So does anyone
	// a role of Headquarters lets list the logbook's titles. Anyone else who can read the
	// entry reads the ids.
	//
	// Demonstrates: @belongsToAccount, change-history.own-row-names.
	//
	// @resource
	// @order(WrittenOn desc)
	// @page(default: 25)
	LogbookEntry struct {
		ID impulse.UUID `spanner:"Id"`
		// @belongsToAccount
		UserID    impulse.UUID `spanner:"UserId"`
		WrittenOn civil.Date   `spanner:"WrittenOn"`
		// @name
		Title       string           `spanner:"Title"`
		ContinuesID impulse.NullUUID `spanner:"ContinuesId"` // @enumerate(LogbookEntries)
		Entry       string           `spanner:"Entry"`
	}
)

// Config enables change tracking: LogbookEntry mutations write DataChangeEvents rows in
// the same transaction, which the entry's history reads back.
func (LogbookEntry) Config() resource.Config {
	return defaultConfig().SetTrackChanges(true)
}
