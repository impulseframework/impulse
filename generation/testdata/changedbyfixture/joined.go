package changedbyfixture

// The views the tests of the sort-filter queries the library joins resolve: views that
// declare them (@sortFilterQuery) and mark fields with their names, the faults the
// generator refuses in them, and a table-backed struct that declares one.

import (
	"fmt"
	"time"

	"cloud.google.com/go/civil"
	"github.com/impulseframework/impulse"
)

// docksOnly is a view's own query over Docks alone.
const docksOnly = "SELECT d.Id, d.Id AS DockId, d.Name FROM Docks d"

// visitsOnly is a view's own query over Visits alone.
const visitsOnly = "SELECT v.Id, v.BerthDockId AS DockId FROM Visits v"

// visitsByDock is a sort-filter query over Visits: every dock's visits counted at once.
const visitsByDock = "SELECT v.BerthDockId AS Id, COUNT(*) AS Visits FROM Visits v GROUP BY v.BerthDockId"

// berthsByDock is a sort-filter query over Berths: every dock's berths counted at once,
// and its highest slot.
const berthsByDock = "SELECT b.DockId, b.DockId AS Id, COUNT(*) AS Berths, MAX(b.Slot) AS Slot FROM Berths b GROUP BY b.DockId"

// DockCode is a named text type.
type DockCode string

type (
	// Tallied declares two sort-filter queries the library joins, the visits' and the
	// berths', and marks three fields for them, the berths' first.
	//
	// @virtual
	// @sortFilterQuery(VisitsQuery, on: ID)
	// @sortFilterQuery(BerthsQuery, on: DockID, ID)
	Tallied struct {
		// @primarykey
		ID     impulse.UUID `spanner:"Id" index:"true"`
		DockID impulse.UUID `spanner:"DockId"`
		// @usesSortFilterQuery(BerthsQuery)
		Berths int64 `spanner:"Berths"`
		// @usesSortFilterQuery(VisitsQuery)
		Visits int64 `spanner:"Visits"`
		// @usesSortFilterQuery(BerthsQuery)
		Slot *int64 `spanner:"Slot"`
	}

	// DeclaringTable is a table-backed resource that declares a sort-filter query and
	// marks a field with its name: refused for each.
	//
	// @sortFilterQuery(VisitsQuery, on: ID)
	DeclaringTable struct {
		ID impulse.UUID `spanner:"Id"`
		// @usesSortFilterQuery(VisitsQuery)
		Visits int64 `spanner:"Visits"`
	}

	// MixedForms marks its key with no query named and its visits with the name of a
	// query it does not declare, and declares one joined on no field of its own: refused
	// once, for mixing the two kinds.
	//
	// @virtual
	// @sortFilterQuery(VisitsQuery, on: Nowhere)
	MixedForms struct {
		// @primarykey
		// @usesSortFilterQuery
		ID impulse.UUID `spanner:"Id" index:"true"`
		// @usesSortFilterQuery(HoursQuery)
		Visits int64 `spanner:"Visits"`
	}

	// MixedMarks marks one field with no query named and another with a query's name,
	// and declares none: refused for mixing the two kinds.
	//
	// @virtual
	MixedMarks struct {
		// @primarykey
		ID impulse.UUID `spanner:"Id" index:"true"`
		// @usesSortFilterQuery
		Visits int64 `spanner:"Visits"`
		// @usesSortFilterQuery(BerthsQuery)
		Berths int64 `spanner:"Berths"`
	}

	// DeclaredTwice declares the visits' query twice: refused.
	//
	// @virtual
	// @sortFilterQuery(VisitsQuery, on: ID)
	// @sortFilterQuery(VisitsQuery, on: ID)
	DeclaredTwice struct {
		// @primarykey
		ID impulse.UUID `spanner:"Id" index:"true"`
		// @usesSortFilterQuery(VisitsQuery)
		Visits int64 `spanner:"Visits"`
	}

	// JoinedOnNoField joins the visits' query on a name that is no field of its own:
	// refused.
	//
	// @virtual
	// @sortFilterQuery(VisitsQuery, on: Dock)
	JoinedOnNoField struct {
		// @primarykey
		ID impulse.UUID `spanner:"Id" index:"true"`
		// @usesSortFilterQuery(VisitsQuery)
		Visits int64 `spanner:"Visits"`
	}

	// QueryNamedAsField declares a query under the name of one of its fields: refused.
	//
	// @virtual
	// @sortFilterQuery(Visits, on: ID)
	QueryNamedAsField struct {
		// @primarykey
		ID impulse.UUID `spanner:"Id" index:"true"`
		// @usesSortFilterQuery(Visits)
		Visits int64 `spanner:"Visits"`
	}

	// UndeclaredQuery marks its berths with the name of a query it does not declare:
	// refused.
	//
	// @virtual
	// @sortFilterQuery(VisitsQuery, on: ID)
	UndeclaredQuery struct {
		// @primarykey
		ID impulse.UUID `spanner:"Id" index:"true"`
		// @usesSortFilterQuery(VisitsQuery)
		Visits int64 `spanner:"Visits"`
		// @usesSortFilterQuery(HoursQuery)
		Berths int64 `spanner:"Berths"`
	}

	// KeyNamed marks its key with the visits' query's name: refused.
	//
	// @virtual
	// @sortFilterQuery(VisitsQuery, on: ID)
	KeyNamed struct {
		// @primarykey
		// @usesSortFilterQuery(VisitsQuery)
		ID impulse.UUID `spanner:"Id" index:"true"`
		// @usesSortFilterQuery(VisitsQuery)
		Visits int64 `spanner:"Visits"`
	}

	// TimeMarked marks a time and a date that are not pointers, which have no empty
	// value: refused for each.
	//
	// @virtual
	// @sortFilterQuery(VisitsQuery, on: ID)
	TimeMarked struct {
		// @primarykey
		ID impulse.UUID `spanner:"Id" index:"true"`
		// @usesSortFilterQuery(VisitsQuery)
		At time.Time `spanner:"At"`
		// @usesSortFilterQuery(VisitsQuery)
		Day civil.Date `spanner:"Day"`
	}

	// KindsMarked marks a field of each type a row the query gives nothing for can
	// read: a pointer, a slice, a Null wrapper, a bool, an integer, a float and a named
	// text type.
	//
	// @virtual
	// @sortFilterQuery(VisitsQuery, on: ID)
	KindsMarked struct {
		// @primarykey
		ID impulse.UUID `spanner:"Id" index:"true"`
		// @usesSortFilterQuery(VisitsQuery)
		Pointer *time.Time `spanner:"Pointer"`
		// @usesSortFilterQuery(VisitsQuery)
		List []string `spanner:"List"`
		// @usesSortFilterQuery(VisitsQuery)
		Null impulse.NullUUID `spanner:"Null"`
		// @usesSortFilterQuery(VisitsQuery)
		Flag bool `spanner:"Flag"`
		// @usesSortFilterQuery(VisitsQuery)
		Count int64 `spanner:"Count"`
		// @usesSortFilterQuery(VisitsQuery)
		Ratio float64 `spanner:"Ratio"`
		// @usesSortFilterQuery(VisitsQuery)
		Code DockCode `spanner:"Code"`
	}

	// UnmarkedDeclaration declares the berths' query and marks no field for it: refused.
	//
	// @virtual
	// @sortFilterQuery(VisitsQuery, on: ID)
	// @sortFilterQuery(BerthsQuery, on: ID)
	UnmarkedDeclaration struct {
		// @primarykey
		ID impulse.UUID `spanner:"Id" index:"true"`
		// @usesSortFilterQuery(VisitsQuery)
		Visits int64 `spanner:"Visits"`
	}

	// BareWithDeclaration declares the visits' query and marks its one field with no
	// query named: refused for mixing the two kinds.
	//
	// @virtual
	// @sortFilterQuery(VisitsQuery, on: ID)
	BareWithDeclaration struct {
		// @primarykey
		ID impulse.UUID `spanner:"Id" index:"true"`
		// @usesSortFilterQuery
		Visits int64 `spanner:"Visits"`
	}

	// NamedWithNoDeclaration marks its visits with the name of a query and declares none:
	// refused for the query it does not declare.
	//
	// @virtual
	NamedWithNoDeclaration struct {
		// @primarykey
		ID impulse.UUID `spanner:"Id" index:"true"`
		// @usesSortFilterQuery(VisitsQuery)
		Visits int64 `spanner:"Visits"`
	}

	// DeclarationWithoutOn declares the visits' query with no on: refused for an annotation
	// whose arguments cannot be read.
	//
	// @virtual
	// @sortFilterQuery(VisitsQuery)
	DeclarationWithoutOn struct {
		// @primarykey
		ID impulse.UUID `spanner:"Id" index:"true"`
		// @usesSortFilterQuery(VisitsQuery)
		Visits int64 `spanner:"Visits"`
	}

	// MarkNamesTwo marks its visits with the names of two queries: refused for an
	// annotation whose arguments cannot be read.
	//
	// @virtual
	// @sortFilterQuery(VisitsQuery, on: ID)
	MarkNamesTwo struct {
		// @primarykey
		ID impulse.UUID `spanner:"Id" index:"true"`
		// @usesSortFilterQuery(VisitsQuery, BerthsQuery)
		Visits int64 `spanner:"Visits"`
	}

	// JoinedWithWhole declares the visits' query and has a SortFilterSubquery method:
	// refused for mixing the two kinds once its package is loaded.
	//
	// @virtual
	// @sortFilterQuery(VisitsQuery, on: ID)
	JoinedWithWhole struct {
		// @primarykey
		ID impulse.UUID `spanner:"Id" index:"true"`
		// @usesSortFilterQuery(VisitsQuery)
		Visits int64 `spanner:"Visits"`
	}

	// QueryMethodless declares the visits' query and has no method of that name:
	// refused once its package is loaded.
	//
	// @virtual
	// @sortFilterQuery(VisitsQuery, on: ID)
	QueryMethodless struct {
		// @primarykey
		ID impulse.UUID `spanner:"Id" index:"true"`
		// @usesSortFilterQuery(VisitsQuery)
		Visits int64 `spanner:"Visits"`
	}

	// JoinedRunTime builds its visits' query when asked and declares nothing: refused
	// under the query's method.
	//
	// @virtual
	// @sortFilterQuery(VisitsQuery, on: ID)
	JoinedRunTime struct {
		// @primarykey
		ID impulse.UUID `spanner:"Id" index:"true"`
		// @usesSortFilterQuery(VisitsQuery)
		Visits int64 `spanner:"Visits"`
	}

	// JoinedRowsOf carries Docks' rows: its own query reads Docks, and its visits' query
	// does not, which is not refused.
	//
	// @virtual
	// @rowsOf(Docks)
	// @sortFilterQuery(VisitsQuery, on: ID)
	JoinedRowsOf struct {
		// @primarykey
		ID impulse.UUID `spanner:"Id" index:"true"`
		// @usesSortFilterQuery(VisitsQuery)
		Visits int64 `spanner:"Visits"`
	}

	// JoinedRowsOfMissed says it carries Docks' rows, and its own query does not read
	// Docks: refused.
	//
	// @virtual
	// @rowsOf(Docks)
	// @sortFilterQuery(VisitsQuery, on: ID)
	JoinedRowsOfMissed struct {
		// @primarykey
		ID impulse.UUID `spanner:"Id" index:"true"`
		// @usesSortFilterQuery(VisitsQuery)
		Visits int64 `spanner:"Visits"`
	}

	// JoinedDeclared declares Docks and Visits, and its three queries read Docks, Visits
	// and Berths: the declaration is published, with a warning naming the three methods
	// and Berths, which the declaration leaves out.
	//
	// @virtual
	// @changedBy(Docks, Visits)
	// @sortFilterQuery(VisitsQuery, on: ID)
	// @sortFilterQuery(BerthsQuery, on: ID)
	JoinedDeclared struct {
		// @primarykey
		ID impulse.UUID `spanner:"Id" index:"true"`
		// @usesSortFilterQuery(VisitsQuery)
		Visits int64 `spanner:"Visits"`
		// @usesSortFilterQuery(BerthsQuery)
		Berths int64 `spanner:"Berths"`
	}
)

// Subquery provides a projection over Docks.
func (Tallied) Subquery() (query string, params map[string]any) {
	return docksOnly, nil
}

// VisitsQuery counts every dock's visits at once.
func (Tallied) VisitsQuery() (query string, params map[string]any) {
	return visitsByDock, nil
}

// BerthsQuery counts every dock's berths at once.
func (Tallied) BerthsQuery() (query string, params map[string]any) {
	return berthsByDock, nil
}

// Subquery provides a projection over Docks.
func (JoinedWithWhole) Subquery() (query string, params map[string]any) {
	return docksOnly, nil
}

// VisitsQuery counts every dock's visits at once.
func (JoinedWithWhole) VisitsQuery() (query string, params map[string]any) {
	return visitsByDock, nil
}

// SortFilterSubquery is a whole second query beside the declared one.
func (JoinedWithWhole) SortFilterSubquery() (query string, params map[string]any) {
	return visitsByDock, nil
}

// Subquery provides a projection over Docks.
func (QueryMethodless) Subquery() (query string, params map[string]any) {
	return docksOnly, nil
}

// Subquery provides a projection over Docks.
func (JoinedRunTime) Subquery() (query string, params map[string]any) {
	return docksOnly, nil
}

// VisitsQuery builds its query when asked.
func (JoinedRunTime) VisitsQuery() (query string, params map[string]any) {
	return fmt.Sprintf("SELECT BerthDockId AS Id, COUNT(*) AS Visits FROM %s GROUP BY BerthDockId", "Visits"), nil
}

// Subquery provides a projection over Docks.
func (JoinedRowsOf) Subquery() (query string, params map[string]any) {
	return docksOnly, nil
}

// VisitsQuery counts every dock's visits at once.
func (JoinedRowsOf) VisitsQuery() (query string, params map[string]any) {
	return visitsByDock, nil
}

// Subquery provides a projection over Visits.
func (JoinedRowsOfMissed) Subquery() (query string, params map[string]any) {
	return visitsOnly, nil
}

// VisitsQuery counts every dock's visits at once.
func (JoinedRowsOfMissed) VisitsQuery() (query string, params map[string]any) {
	return visitsByDock, nil
}

// Subquery provides a projection over Docks.
func (JoinedDeclared) Subquery() (query string, params map[string]any) {
	return docksOnly, nil
}

// VisitsQuery counts every dock's visits at once.
func (JoinedDeclared) VisitsQuery() (query string, params map[string]any) {
	return visitsByDock, nil
}

// BerthsQuery counts every dock's berths at once.
func (JoinedDeclared) BerthsQuery() (query string, params map[string]any) {
	return berthsByDock, nil
}
