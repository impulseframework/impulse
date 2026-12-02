// Package belongstoaccountfixture provides parsed-struct fixtures for tables whose rows
// each belong to one account (@belongsToAccount): the Crew auth's group and account are
// declared as its generated management declares them, and beside them are the
// application's tables, each of which a test reads when it is about it.
// belongsToAccountTables in the tests carries the foreign keys.
package belongstoaccountfixture

import "github.com/impulseframework/impulse"

// Struct-level annotations only parse from a TypeSpec doc comment, so the structs sit
// in grouped type blocks like real project sources do.
type (
	// CrewGroup is a group of the Crew auth. Its delete takes its members and roles.
	//
	// @resource
	// @deleteCascade(CrewGroupMember, CrewGroupRole)
	CrewGroup struct {
		ID   impulse.UUID `spanner:"Id"`
		Name string       `spanner:"Name"`
	}

	// CrewGroupMember is a person's place in a group.
	//
	// @resource
	CrewGroupMember struct {
		GroupID impulse.UUID `spanner:"GroupId"`
		UserID  string       `spanner:"UserId"`
	}

	// CrewGroupRole is a role a group holds.
	//
	// @resource
	CrewGroupRole struct {
		GroupID impulse.UUID `spanner:"GroupId"`
		Role    string       `spanner:"Role"`
	}

	// CrewSessionUser is an account of the Crew auth.
	//
	// @resource
	// @suppress(patchHandler)
	// @rowWord(account)
	CrewSessionUser struct {
		ID       impulse.UUID `spanner:"Id"`
		Username string       `spanner:"Username"`
	}

	// SavedFilter is a filter a person saved: it belongs to the account that saved it.
	//
	// @resource
	SavedFilter struct {
		ID impulse.UUID `spanner:"Id"`
		// @belongsToAccount
		UserID impulse.UUID `spanner:"UserId"`
		Name   string       `spanner:"Name"`
	}

	// Manifest is a table of the whole application that belongs to nobody.
	//
	// @resource
	Manifest struct {
		ID   impulse.UUID `spanner:"Id"`
		Name string       `spanner:"Name"`
	}

	// LooseFilter is a filter whose account column may be empty.
	//
	// @resource
	LooseFilter struct {
		ID impulse.UUID `spanner:"Id"`
		// @belongsToAccount
		UserID *impulse.UUID `spanner:"UserId"`
	}

	// SharedFilter says two of its columns name the account a row belongs to.
	//
	// @resource
	SharedFilter struct {
		ID impulse.UUID `spanner:"Id"`
		// @belongsToAccount
		UserID impulse.UUID `spanner:"UserId"`
		// @belongsToAccount
		OwnerID impulse.UUID `spanner:"OwnerId"`
	}

	// TenantFilter is a tenant's table.
	//
	// @resource
	// @permissionScope(domain)
	TenantFilter struct {
		ID impulse.UUID `spanner:"Id"`
		// @domain
		TenantID string `spanner:"TenantId"`
		// @belongsToAccount
		UserID impulse.UUID `spanner:"UserId"`
	}

	// WithFilter says its account column also goes with the account.
	//
	// @resource
	WithFilter struct {
		ID impulse.UUID `spanner:"Id"`
		// @belongsToAccount
		// @deletedWith
		UserID impulse.UUID `spanner:"UserId"`
	}

	// KeyedFilter is keyed by the account.
	//
	// @resource
	KeyedFilter struct {
		// @belongsToAccount
		UserID impulse.UUID `spanner:"UserId"`
		Name   string       `spanner:"Name"`
	}

	// FixedFilter states its account column's behavior in a tag.
	//
	// @resource
	FixedFilter struct {
		ID impulse.UUID `spanner:"Id"`
		// @belongsToAccount
		UserID impulse.UUID `spanner:"UserId" conditions:"immutable"`
	}

	// FilledFilter fills its account column with a function of its own.
	//
	// @resource
	FilledFilter struct {
		ID impulse.UUID `spanner:"Id"`
		// @belongsToAccount
		UserID impulse.UUID `spanner:"UserId" default_create_fn:"NewOwner"`
	}

	// GroupFilter names a group in its marked column.
	//
	// @resource
	GroupFilter struct {
		ID impulse.UUID `spanner:"Id"`
		// @belongsToAccount
		GroupID impulse.UUID `spanner:"GroupId"`
	}

	// LevelFilter names an account by a column no foreign key holds.
	//
	// @resource
	LevelFilter struct {
		ID impulse.UUID `spanner:"Id"`
		// @belongsToAccount
		UserID string `spanner:"UserId"`
	}

	// ColumnedFilter is a person's filter whose delete takes its columns.
	//
	// @resource
	// @deleteCascade(FilterColumn)
	ColumnedFilter struct {
		ID impulse.UUID `spanner:"Id"`
		// @belongsToAccount
		UserID impulse.UUID `spanner:"UserId"`
	}

	// FilterColumn is a column of a person's filter.
	//
	// @resource
	FilterColumn struct {
		ID       impulse.UUID `spanner:"Id"`
		FilterID impulse.UUID `spanner:"FilterId"`
	}

	// GroupNote is a person's note on a group, which goes with the group.
	//
	// @resource
	GroupNote struct {
		ID impulse.UUID `spanner:"Id"`
		// @deletedWith
		GroupID impulse.UUID `spanner:"GroupId"`
		// @belongsToAccount
		UserID impulse.UUID `spanner:"UserId"`
	}

	// Board is the application's record, which goes with the account that owns it, and
	// whose delete takes the pins people put on it.
	//
	// @resource
	// @deleteCascade(BoardPin)
	Board struct {
		ID impulse.UUID `spanner:"Id"`
		// @deletedWith
		OwnerID impulse.UUID `spanner:"OwnerId"`
	}

	// BoardPin is a person's pin on a board.
	//
	// @resource
	BoardPin struct {
		ID      impulse.UUID `spanner:"Id"`
		BoardID impulse.UUID `spanner:"BoardId"`
		// @belongsToAccount
		UserID impulse.UUID `spanner:"UserId"`
	}

	// Company is the record a test makes the tenant record.
	//
	// @resource
	Company struct {
		ID   impulse.UUID `spanner:"Id"`
		Name string       `spanner:"Name"`
	}

	// Invoice is a company's invoice.
	//
	// @resource
	Invoice struct {
		ID        impulse.UUID `spanner:"Id"`
		CompanyID impulse.UUID `spanner:"CompanyId"`
	}

	// Bookmark is a person's bookmark of an invoice.
	//
	// @resource
	Bookmark struct {
		ID        impulse.UUID `spanner:"Id"`
		InvoiceID impulse.UUID `spanner:"InvoiceId"`
		// @belongsToAccount
		UserID impulse.UUID `spanner:"UserId"`
	}

	// CoFilter is a person's filter that also goes with the account a second column names.
	//
	// @resource
	CoFilter struct {
		ID impulse.UUID `spanner:"Id"`
		// @belongsToAccount
		UserID impulse.UUID `spanner:"UserId"`
		// @deletedWith
		OwnerID impulse.UUID `spanner:"OwnerId"`
	}

	// PlainNote is no person's own table: it goes with the account and with the group it
	// names.
	//
	// @resource
	PlainNote struct {
		ID impulse.UUID `spanner:"Id"`
		// @deletedWith
		UserID impulse.UUID `spanner:"UserId"`
		// @deletedWith
		GroupID impulse.UUID `spanner:"GroupId"`
	}
)
