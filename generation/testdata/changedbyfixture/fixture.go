// Package changedbyfixture holds the structs the query derivation and @changedBy tests
// resolve: virtual resources whose queries are an embedded file, a literal, a
// concatenation, and a run-time string, with and without a declaration, computed
// resources with and without one, and a table-backed struct that may not declare. It
// also holds the views the @usesSortFilterQuery tests resolve: views that give a
// sort-filter query (SortFilterSubquery) or mark a field, or both, and a table-backed
// struct that marks one.
package changedbyfixture

import (
	_ "embed"
	"fmt"

	"github.com/impulseframework/impulse"
)

//go:embed rosters.sql
var rostersSubquery string

// literalSubquery is a query the compiler knows whole.
const literalSubquery = "SELECT d.Id, d.Name FROM Docks d"

// quaysSubquery names a table the schema does not have.
const quaysSubquery = "SELECT q.Id FROM Quays q"

// brokenSubquery is a text the lexer refuses: its string literal never closes.
const brokenSubquery = "SELECT b.Id FROM Berths b WHERE b.Name = 'open"

// visitsSubquery is a concatenation of constants, which the compiler also knows whole.
const visitsSubquery = "SELECT v.Id, v.BerthDockId FROM Visits v" + " JOIN Berths b ON b.DockId = v.BerthDockId"

// crowdedSubquery counts each dock's visits a row at a time, for the views that give a
// sort-filter query.
const crowdedSubquery = "SELECT d.Id, (SELECT COUNT(*) FROM Visits v WHERE v.BerthDockId = d.Id) AS Visits, d.Name FROM Docks d"

// crowdedSortFilterQuery is the sort-filter query of those views: every dock's visits
// counted at once through its berths, grouped by the dock and joined. It reads Berths,
// which the query of a row at a time does not.
const crowdedSortFilterQuery = "SELECT d.Id, COALESCE(c.Visits, 0) AS Visits, d.Name FROM Docks d LEFT JOIN (SELECT b.DockId, COUNT(*) AS Visits FROM Visits v JOIN Berths b ON b.DockId = v.BerthDockId GROUP BY b.DockId) c ON c.DockId = d.Id"

// berthsSortFilterQuery is a sort-filter query over Docks and Berths, the docks' berths
// counted at once: beside a query over Docks alone, Berths is read by the sort-filter
// query alone.
const berthsSortFilterQuery = "SELECT d.Id, COUNT(b.Slot) AS Visits FROM Docks d LEFT JOIN Berths b ON b.DockId = d.Id GROUP BY d.Id"

type (
	// Berth is the table the roster carries, keyed by dock and slot.
	Berth struct {
		DockID impulse.UUID `spanner:"DockId"`
		Slot   int64        `spanner:"Slot"`
		Name   string       `spanner:"Name"`
	}

	// Dock is a table keyed by one id.
	Dock struct {
		ID   impulse.UUID `spanner:"Id"`
		Name string       `spanner:"Name"`
	}

	// Visit is a table the computed resources read.
	Visit struct {
		ID          impulse.UUID `spanner:"Id"`
		BerthDockID impulse.UUID `spanner:"BerthDockId"`
	}

	// Plain is a table-backed resource, which may not declare what changes it.
	//
	// @changedBy(Docks)
	Plain struct {
		ID impulse.UUID `spanner:"Id"`
	}

	// Roster reads an embedded file over Berths and Docks and carries Berths' rows.
	//
	// @virtual
	// @rowsOf(Berths)
	Roster struct {
		// @primarykey
		DockID impulse.UUID `spanner:"DockId" index:"true"`
		// @primarykey
		Slot     int64  `spanner:"Slot"`
		Name     string `spanner:"Name"`
		DockName string `spanner:"DockName"`
	}

	// Literal reads a string literal over Docks and declares nothing.
	//
	// @virtual
	Literal struct {
		// @primarykey
		ID   impulse.UUID `spanner:"Id" index:"true"`
		Name string       `spanner:"Name"`
	}

	// Joined reads a concatenation of constants over Visits and Berths.
	//
	// @virtual
	Joined struct {
		// @primarykey
		ID          impulse.UUID `spanner:"Id" index:"true"`
		BerthDockID impulse.UUID `spanner:"BerthDockId"`
	}

	// RunTime builds its query when asked and declares nothing: refused.
	//
	// @virtual
	RunTime struct {
		// @primarykey
		ID impulse.UUID `spanner:"Id" index:"true"`
	}

	// Declared builds its query when asked and declares what it reads.
	//
	// @virtual
	// @changedBy(Visits, Berths)
	Declared struct {
		// @primarykey
		ID impulse.UUID `spanner:"Id" index:"true"`
	}

	// Rootless carries Berths' rows by declaration but its query names Docks alone:
	// refused.
	//
	// @virtual
	// @rowsOf(Berths)
	Rootless struct {
		// @primarykey
		DockID impulse.UUID `spanner:"DockId" index:"true"`
		// @primarykey
		Slot int64 `spanner:"Slot"`
	}

	// Unknown declares a table the schema does not have: refused.
	//
	// @virtual
	// @changedBy(Nowhere)
	Unknown struct {
		// @primarykey
		ID impulse.UUID `spanner:"Id" index:"true"`
	}

	// Extra reads the embedded file over Berths and Docks and declares Berths and Visits
	// instead: the declaration is published, with a warning naming the difference.
	//
	// @virtual
	// @rowsOf(Berths)
	// @changedBy(Berths, Visits)
	Extra struct {
		// @primarykey
		DockID impulse.UUID `spanner:"DockId" index:"true"`
		// @primarykey
		Slot int64 `spanner:"Slot"`
	}

	// Unread reads a literal that names, in a table position, a table the schema does
	// not have: refused.
	//
	// @virtual
	Unread struct {
		// @primarykey
		ID impulse.UUID `spanner:"Id" index:"true"`
	}

	// Broken reads a literal the lexer refuses: refused.
	//
	// @virtual
	Broken struct {
		// @primarykey
		ID impulse.UUID `spanner:"Id" index:"true"`
	}

	// Rescued reads the literal the lexer refuses and declares what it reads: the
	// declaration, with no warning.
	//
	// @virtual
	// @changedBy(Berths)
	Rescued struct {
		// @primarykey
		ID impulse.UUID `spanner:"Id" index:"true"`
	}

	// Tally is a computed resource that declares the tables its body reads.
	//
	// @computed
	// @changedBy(Visits, Docks)
	Tally struct {
		// @primarykey
		DockID impulse.UUID
		Visits int64
	}

	// Silent is a computed resource that declares nothing: not published.
	//
	// @computed
	Silent struct {
		// @primarykey
		DockID impulse.UUID
		Visits int64
	}

	// Partial is a computed resource carrying Berths' rows whose declaration leaves
	// Berths out: refused.
	//
	// @computed
	// @rowsOf(Berths)
	// @changedBy(Visits)
	Partial struct {
		// @primarykey
		DockID impulse.UUID
		// @primarykey
		Slot   int64
		Visits int64
	}

	// Marked is a table-backed resource that marks a field @usesSortFilterQuery: refused.
	Marked struct {
		ID impulse.UUID `spanner:"Id"`
		// @usesSortFilterQuery
		Name string `spanner:"Name"`
	}

	// Crowded reads Docks with each dock's visits counted a row at a time, and gives a
	// sort-filter query that counts them at once; it marks the visits and the name, in
	// that order.
	//
	// @virtual
	Crowded struct {
		// @primarykey
		ID impulse.UUID `spanner:"Id" index:"true"`
		// @usesSortFilterQuery
		Visits int64 `spanner:"Visits"`
		// @usesSortFilterQuery
		Name string `spanner:"Name"`
	}

	// KeyMarked marks a field of its key @usesSortFilterQuery: refused.
	//
	// @virtual
	KeyMarked struct {
		// @primarykey
		// @usesSortFilterQuery
		ID     impulse.UUID `spanner:"Id" index:"true"`
		Visits int64        `spanner:"Visits"`
	}

	// Methodless marks a field @usesSortFilterQuery and gives no sort-filter query:
	// refused.
	//
	// @virtual
	Methodless struct {
		// @primarykey
		ID impulse.UUID `spanner:"Id" index:"true"`
		// @usesSortFilterQuery
		Visits int64 `spanner:"Visits"`
	}

	// Unmarked gives a sort-filter query and marks no field: refused.
	//
	// @virtual
	Unmarked struct {
		// @primarykey
		ID     impulse.UUID `spanner:"Id" index:"true"`
		Visits int64        `spanner:"Visits"`
	}

	// SortFilterRunTime builds its sort-filter query when asked and declares nothing:
	// refused.
	//
	// @virtual
	SortFilterRunTime struct {
		// @primarykey
		ID impulse.UUID `spanner:"Id" index:"true"`
		// @usesSortFilterQuery
		Visits int64 `spanner:"Visits"`
	}

	// SortFilterDeclared declares Docks and Visits, its query reads Docks and its
	// sort-filter query Docks and Berths: the declaration is published, with a warning
	// naming Berths, which the declaration leaves out, and Visits, which neither query
	// reads.
	//
	// @virtual
	// @changedBy(Docks, Visits)
	SortFilterDeclared struct {
		// @primarykey
		ID impulse.UUID `spanner:"Id" index:"true"`
		// @usesSortFilterQuery
		Visits int64 `spanner:"Visits"`
	}

	// SortFilterCovered declares Docks and Berths, the tables its two queries read between
	// them, Berths read by the sort-filter query alone: the declaration, with no warning.
	//
	// @virtual
	// @changedBy(Docks, Berths)
	SortFilterCovered struct {
		// @primarykey
		ID impulse.UUID `spanner:"Id" index:"true"`
		// @usesSortFilterQuery
		Visits int64 `spanner:"Visits"`
	}

	// SortFilterRunTimeDeclared builds its sort-filter query when asked and declares what
	// its two queries read: the declaration, with no warning and no refusal.
	//
	// @virtual
	// @changedBy(Docks, Visits)
	SortFilterRunTimeDeclared struct {
		// @primarykey
		ID impulse.UUID `spanner:"Id" index:"true"`
		// @usesSortFilterQuery
		Visits int64 `spanner:"Visits"`
	}
)

// Subquery provides the embedded SQL projection backing the roster.
func (Roster) Subquery() (query string, params map[string]any) {
	return rostersSubquery, map[string]any{"minSlot": 0}
}

// Subquery provides the literal projection.
func (Literal) Subquery() (query string, params map[string]any) {
	return literalSubquery, nil
}

// Subquery provides the concatenated projection.
func (Joined) Subquery() (query string, params map[string]any) {
	return (visitsSubquery), nil
}

// Subquery builds its projection when asked.
func (RunTime) Subquery() (query string, params map[string]any) {
	return fmt.Sprintf("SELECT Id FROM %s", "Docks"), nil
}

// Subquery builds its projection when asked.
func (Declared) Subquery() (query string, params map[string]any) {
	return fmt.Sprintf("SELECT Id FROM %s", "Visits"), nil
}

// Subquery provides a projection over Docks alone.
func (Rootless) Subquery() (query string, params map[string]any) {
	return literalSubquery, nil
}

// Subquery provides a projection over Docks.
func (Unknown) Subquery() (query string, params map[string]any) {
	return literalSubquery, nil
}

// Subquery provides the embedded roster projection.
func (Extra) Subquery() (query string, params map[string]any) {
	return rostersSubquery, nil
}

// Subquery provides a projection over a table the schema lacks.
func (Unread) Subquery() (query string, params map[string]any) {
	return quaysSubquery, nil
}

// Subquery provides the text the lexer refuses.
func (Broken) Subquery() (query string, params map[string]any) {
	return brokenSubquery, nil
}

// Subquery provides the text the lexer refuses.
func (Rescued) Subquery() (query string, params map[string]any) {
	return brokenSubquery, nil
}

// Subquery provides the docks with their visits counted a row at a time.
func (Crowded) Subquery() (query string, params map[string]any) {
	return crowdedSubquery, nil
}

// SortFilterSubquery provides the docks with every dock's visits counted at once.
func (Crowded) SortFilterSubquery() (query string, params map[string]any) {
	return crowdedSortFilterQuery, nil
}

// Subquery provides the docks with their visits counted a row at a time.
func (KeyMarked) Subquery() (query string, params map[string]any) {
	return crowdedSubquery, nil
}

// SortFilterSubquery provides the docks with every dock's visits counted at once.
func (KeyMarked) SortFilterSubquery() (query string, params map[string]any) {
	return crowdedSortFilterQuery, nil
}

// Subquery provides the docks with their visits counted a row at a time.
func (Methodless) Subquery() (query string, params map[string]any) {
	return crowdedSubquery, nil
}

// Subquery provides the docks with their visits counted a row at a time.
func (Unmarked) Subquery() (query string, params map[string]any) {
	return crowdedSubquery, nil
}

// SortFilterSubquery provides the docks with every dock's visits counted at once.
func (Unmarked) SortFilterSubquery() (query string, params map[string]any) {
	return crowdedSortFilterQuery, nil
}

// Subquery provides a projection over Docks.
func (SortFilterRunTime) Subquery() (query string, params map[string]any) {
	return literalSubquery, nil
}

// SortFilterSubquery builds its projection when asked.
func (SortFilterRunTime) SortFilterSubquery() (query string, params map[string]any) {
	return fmt.Sprintf("SELECT Id FROM %s", "Visits"), nil
}

// Subquery provides a projection over Docks.
func (SortFilterDeclared) Subquery() (query string, params map[string]any) {
	return literalSubquery, nil
}

// SortFilterSubquery provides the docks with their berths counted at once.
func (SortFilterDeclared) SortFilterSubquery() (query string, params map[string]any) {
	return berthsSortFilterQuery, nil
}

// Subquery provides a projection over Docks.
func (SortFilterCovered) Subquery() (query string, params map[string]any) {
	return literalSubquery, nil
}

// SortFilterSubquery provides the docks with their berths counted at once.
func (SortFilterCovered) SortFilterSubquery() (query string, params map[string]any) {
	return berthsSortFilterQuery, nil
}

// Subquery provides a projection over Docks.
func (SortFilterRunTimeDeclared) Subquery() (query string, params map[string]any) {
	return literalSubquery, nil
}

// SortFilterSubquery builds its projection when asked.
func (SortFilterRunTimeDeclared) SortFilterSubquery() (query string, params map[string]any) {
	return fmt.Sprintf("SELECT Id FROM %s", "Visits"), nil
}
