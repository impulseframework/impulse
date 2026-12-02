package generation

import (
	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/generation/parser"
	"github.com/impulseframework/impulse/generation/parser/genlang"
)

// accountBinding marks a table whose rows each belong to one account (@belongsToAccount):
// Anchor is the column that names the account, and Auth the auth whose account it is, as
// the auth's package names it, known once the column is held to the schema
// (resolveLibraryDeleteTrees).
type accountBinding struct {
	Anchor *resourceField
	Auth   string
}

// markBelongsToAccount marks the field of a table-backed struct that names the account
// each row of the table belongs to (@belongsToAccount), and the resource with it. The
// column decodes output-only (IsAccountKey), and the row goes with the account
// (deletedWith). The mark is refused on a second field, on a tenant's table, beside
// @deletedWith, on a column of the primary key, and beside a conditions tag or a
// default_create_fn tag, each in its sentence; the column is held to the schema once the
// run's resources are all known (resolveLibraryDeleteTrees).
func markBelongsToAccount(res *resourceInfo, pStruct *parser.Struct, annotations genlang.StructAnnotations) error {
	for i, structField := range pStruct.Fields() {
		fieldAnnotations := annotations.Fields[i]
		if !fieldAnnotations.Has(belongsToAccountKeyword) {
			continue
		}
		field := res.fieldNamed(structField.Name())
		if field == nil {
			continue
		}
		switch {
		case res.AccountBinding != nil:
			return errors.Newf("@%s on %s.%s: %s.%s says it already, and a row belongs to one account. Keep @%s on the column that says whose row it is and remove the other.",
				belongsToAccountKeyword, pStruct.Name(), field.Name(), pStruct.Name(), res.AccountBinding.Anchor.Name(), belongsToAccountKeyword)
		case res.IsDomainScoped():
			return errors.Newf("@%s on %s.%s: %s is a tenant's table (@%s(domain)), and a row that belongs to an account is reached in every tenant. Take the tenant column and @%s(domain) off %s, or remove @%s: a role of the tenant can open each person's rows of a tenant's table with a condition on this column.",
				belongsToAccountKeyword, pStruct.Name(), field.Name(), pStruct.Name(), permissionScopeKeyword, permissionScopeKeyword, pStruct.Name(), belongsToAccountKeyword)
		case fieldAnnotations.Has(deletedWithKeyword):
			return errors.Newf("@%s on %s.%s: the column also says @%s. A row that belongs to an account goes with it already. Remove @%s.",
				belongsToAccountKeyword, pStruct.Name(), field.Name(), deletedWithKeyword, deletedWithKeyword)
		case field.IsPrimaryKey:
			return errors.Newf("@%s on %s.%s: %s is part of the table's primary key, and a row of a table that belongs to accounts is addressed by an id of its own. Give %s a key that does not hold the account, and a unique index where each person may have one row of a kind.",
				belongsToAccountKeyword, pStruct.Name(), field.Name(), field.Name(), pStruct.Name())
		case field.HasTag(conditionsTagKey):
			return errors.Wrapf(errors.Newf("@%s fills the account column from the person who creates the row and never lets it change; remove the conditions tag — behavior is never stated twice", belongsToAccountKeyword),
				"struct %s field %s", pStruct.Name(), field.Name())
		case field.HasDefaultCreateFunc():
			return errors.Wrapf(errors.Newf("@%s fills the account column from the person who creates the row; remove the %s tag — behavior is never stated twice", belongsToAccountKeyword, defaultCreateFnTagKey),
				"struct %s field %s", pStruct.Name(), field.Name())
		}
		if _, err := attributeTypeFor(&field.TypeInfo); err != nil {
			return errors.Wrapf(err, "@%s on %s.%s", belongsToAccountKeyword, pStruct.Name(), field.Name())
		}
		field.IsAccountKey = true
		field.deletedWith = true
		res.AccountBinding = &accountBinding{Anchor: field}
	}

	return nil
}

// rejectBelongsToAccount refuses @belongsToAccount on a field of a kind that has no rows
// of a table: a view, a computed resource and a method. what is the kind as the sentence
// says it, with its article and its annotation ("a view (@virtual)").
func rejectBelongsToAccount(pStruct *parser.Struct, annotations genlang.StructAnnotations, what string) error {
	for i, field := range pStruct.Fields() {
		if annotations.Fields[i].Has(belongsToAccountKeyword) {
			return errors.Newf("@%s on %s.%s: %s is %s, and only a row of a table belongs to an account. Put @%s on the column of the table's own @%s struct, or remove it.",
				belongsToAccountKeyword, pStruct.Name(), field.Name(), pStruct.Name(), what, belongsToAccountKeyword, resourceKeyword)
		}
	}

	return nil
}

// accountStep holds the column that names the account each row of the table belongs to
// (@belongsToAccount) to the schema, as deletedWithStep holds a column that says its row
// goes with what it names, and answers the column's step up to the auth's users table: the
// column is one the schema holds, alone, by a foreign key to the key of an auth's account
// record (library). The table's account binding takes that auth's name, as its package
// names it. A column of the tenant record and a read-only table are refused first, then a
// column that names a group, and any other column, each in a sentence that says what to
// write.
func (c *client) accountStep(res *resourceInfo, field *resourceField, library map[string]*resourceInfo) (deleteLink, error) {
	if res.IsTenant {
		return deleteLink{}, errors.Newf("@%s on %s.%s: %s is the tenant record, and a tenant belongs to no one account. Remove @%s.",
			belongsToAccountKeyword, res.Name(), field.Name(), res.Name(), belongsToAccountKeyword)
	}
	if res.IsEnumeration() {
		return deleteLink{}, errors.Newf("@%s on %s.%s: %s is a read-only table (@%s): nobody adds a row to it. Remove @%s.",
			belongsToAccountKeyword, res.Name(), field.Name(), res.Name(), enumerateKeyword, belongsToAccountKeyword)
	}
	table := c.tableMap[c.pluralize(res.Name())]
	column := fieldColumn(field)
	if foreignKey, target, ok := c.libraryForeignKey(table, column, library); ok {
		switch {
		case target.isAccountRecord():
			res.AccountBinding.Auth = target.identity.authName()

			return foreignKey.link(table), nil
		case target.isGroupRecord():
			return deleteLink{}, errors.Newf("@%s on %s.%s: %s names a group, and a row belongs to an account. Put @%s on the column that names the account, or say @%s here if the row should go with the group.",
				belongsToAccountKeyword, res.Name(), field.Name(), field.Name(), belongsToAccountKeyword, deletedWithKeyword)
		}
	}

	return deleteLink{}, errors.Newf("@%s on %s.%s: the schema holds %s to no account of an auth by a foreign key. @%s goes on the column that names the account the row belongs to; add the foreign key to the key of the auth's users table, or remove @%s.",
		belongsToAccountKeyword, res.Name(), field.Name(), column, belongsToAccountKeyword, belongsToAccountKeyword)
}
