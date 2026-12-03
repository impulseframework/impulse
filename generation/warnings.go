package generation

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/resource"
)

// Warning is a schema finding generation raises about a resource it generated or an
// enumeration it baked: informational, never a refusal, since an index's presence and
// a baked table's size are performance matters the application decides, and a table a
// fact about people is read through is the application's to declare or to guard by
// hand (SubjectPathWarning). Every Warning is one of the kinds in this file; a runner
// prints each one on its own line after a successful run (Generator.Warnings).
type Warning interface {
	fmt.Stringer
	warning()
}

// IndexWarning says a listed table-backed resource with a bare @domain column and a
// declared @order has no index whose key leads with the tenant column and then the
// order columns, in declared order and direction. Spanner then drives the list from
// the foreign-key backing index on the tenant column and sorts the tenant's whole
// partition for every page. Index is the CREATE INDEX statement the resource wants; the
// primary key is not named because Spanner appends it to every secondary index, which
// is what serves the keyset predicate.
type IndexWarning struct {
	Resource     string
	Table        string
	TenantColumn string
	// Order is the declared order as column names and directions.
	Order []resource.SortField
	Index string
}

func (IndexWarning) warning() {}

// String renders the one-line warning, names verbatim from the schema.
func (w IndexWarning) String() string {
	return fmt.Sprintf("%s lists in %s order with no index leading with those columns, so every page sorts the tenant's partition; wanted: %s",
		w.Resource, strings.Join(indexKeyColumns(w.TenantColumn, w.Order), ", "), w.Index)
}

// JoinPathWarning says a listed table-backed resource resolves its tenant through
// @domain(via: ...): its lists scan the whole table, every tenant, with a lookup per row
// up the path, and no index on the table changes that because no column on the row
// names the tenant. Column is the foreign key the path leaves through and Path its hops.
type JoinPathWarning struct {
	Resource string
	Table    string
	Column   string
	Path     []resource.BindingHop
}

func (JoinPathWarning) warning() {}

// String renders the one-line warning, names verbatim from the schema.
func (w JoinPathWarning) String() string {
	path := make([]string, 0, len(w.Path)+1)
	path = append(path, w.Column)
	for _, hop := range w.Path {
		path = append(path, hop.Table+"."+hop.Column)
	}

	return fmt.Sprintf("%s resolves its tenant through %s, so its lists scan all of %s, every tenant, and no index on %s changes that; a table listed at volume carries the tenant key on the row",
		w.Resource, strings.Join(path, ", "), w.Table, w.Table)
}

// SubjectSetIndexWarning says no index of a subject set's table serves the set's
// lookup by one of the columns that tie a row to the requester. A condition that
// tests membership in the set finds the requester's rows by that column, within the
// tenant where the row carries one, and matches the set's value; with no index whose
// key leads with those columns the database reads the table for every check. One
// warning is raised for each column the set's who: names (the annotated column, for a
// set that writes none), since each is a lookup of its own. Index is the CREATE INDEX
// statement the lookup wants: the tenant column first where the table has one, then
// the column, then the value. A small table needs none; the application accepts the
// warning as it accepts the others.
type SubjectSetIndexWarning struct {
	Resource string
	Table    string
	Set      string
	// TenantColumn is the table's tenant column, empty where no column of the row
	// names the tenant (a table outside every tenant, or one that resolves its tenant
	// through a join path).
	TenantColumn string
	// Column is the column the lookup finds the requester's rows by, and Value the
	// column the set yields, the foreign key a dotted value leaves through.
	Column string
	Value  string
	Index  string
}

func (SubjectSetIndexWarning) warning() {}

// String renders the one-line warning, names verbatim from the schema.
func (w SubjectSetIndexWarning) String() string {
	return fmt.Sprintf("%s declares subject.%s, which finds the requester's rows by %s with no index leading with %s, so every check of the set reads all of %s; wanted: %s",
		w.Resource, w.Set, w.Column, strings.Join(lookupKey(w.TenantColumn, w.Column, w.Value), ", "), w.Table, w.Index)
}

// lookupKey is the key a subject set's lookup wants, in order: the tenant column
// where the table has one, the column that ties the row to the requester, and the
// value the set yields, each once.
func lookupKey(tenantColumn, column, value string) []string {
	var key []string
	for _, name := range []string{tenantColumn, column, value} {
		if name != "" && !slices.Contains(key, name) {
			key = append(key, name)
		}
	}

	return key
}

// subjectSetIndexWarnings reads one resource's subject sets against its table's
// indexes: a warning for each column a set finds the requester's rows by that no
// index serves. Warnings come in the order the sets are declared and, within a set,
// the order its who: names its columns.
func (c *client) subjectSetIndexWarnings(res *resourceInfo) []Warning {
	if len(res.SubjectSets) == 0 {
		return nil
	}
	table := c.pluralize(res.Name())
	meta, ok := c.tableMap[table]
	if !ok {
		return nil
	}
	tenantColumn := ""
	if res.DomainBinding != nil && len(res.DomainBinding.Path) == 0 {
		tenantColumn = fieldColumn(res.DomainBinding.Anchor)
	}

	var warnings []Warning
	for _, set := range res.SubjectSets {
		value := fieldColumn(set.ValueField)
		var seen []string
		for _, test := range set.whoTests() {
			column := fieldColumn(test.Field)
			if slices.Contains(seen, column) {
				continue
			}
			seen = append(seen, column)

			key := lookupKey(tenantColumn, column, value)
			if meta.servesLookup(key) {
				continue
			}
			warnings = append(warnings, SubjectSetIndexWarning{
				Resource:     res.Name(),
				Table:        table,
				Set:          set.Name,
				TenantColumn: tenantColumn,
				Column:       column,
				Value:        value,
				Index:        fmt.Sprintf("CREATE INDEX %sBy%s ON %s(%s)", table, strings.Join(key, ""), table, strings.Join(key, ", ")),
			})
		}
	}

	return warnings
}

// servesLookup reports whether some index of the table that is not null-filtered has
// a key that leads with the given columns, in any order: the lookup binds each of
// them by equality, so their order in the key does not matter to a seek, and neither
// does a column's direction. Trailing key columns are allowed. A secondary index
// counts with the primary key's columns after its own, since Spanner appends them to
// every secondary index, and the PRIMARY_KEY index counts like any other.
func (t *tableMetadata) servesLookup(columns []string) bool {
	var primaryKey []indexColumn
	for _, index := range t.Indexes {
		if index.PrimaryKey {
			primaryKey = index.Key
		}
	}

	for _, index := range t.Indexes {
		if index.NullFiltered || index.Search {
			continue
		}
		key := make([]string, 0, len(index.Key)+len(primaryKey))
		for _, column := range index.Key {
			key = append(key, column.Column)
		}
		if !index.PrimaryKey {
			for _, column := range primaryKey {
				if !slices.Contains(key, column.Column) {
					key = append(key, column.Column)
				}
			}
		}
		if len(key) < len(columns) {
			continue
		}
		lead := key[:len(columns)]
		if !slices.ContainsFunc(columns, func(column string) bool { return !slices.Contains(lead, column) }) {
			return true
		}
	}

	return false
}

// maxBakedEnumerationRows is the row count above which an @enumerate table raises an
// EnumerationSizeWarning. Every field keyed into the table carries the whole table in
// the TypeScript metadata, a copy per field, and at about fifty bytes a row 500 rows
// is some 25 KB each; past that a runtime resource serves a picker better.
const maxBakedEnumerationRows = 500

// EnumerationSizeWarning says an @enumerate table holds more than
// maxBakedEnumerationRows rows: every field keyed into the table carries all of them in
// the TypeScript metadata, Bytes of them, one copy per field. Fields are the
// Struct.Field names that bake the table, in extraction order (resources, computed
// resources, RPC methods); empty when none keys into it yet, since the first one bakes
// every row. The alternative is a runtime resource: drop @enumerate from the type (the
// generated constants go with it) and expose the table with a @resource struct, whose
// picker reads it whole with no @page maximum or paged under one.
type EnumerationSizeWarning struct {
	Type   string
	Table  string
	Rows   int
	Bytes  int
	Fields []string
}

func (EnumerationSizeWarning) warning() {}

// String renders the one-line warning, names verbatim from the schema.
func (w EnumerationSizeWarning) String() string {
	fields := "none yet, and the first one bakes every row"
	if len(w.Fields) > 0 {
		fields = strings.Join(w.Fields, ", ")
	}

	return fmt.Sprintf("%s enumerates %d rows of %s, above the %d a baked table may hold without a warning, so %d bytes of enumeration ride in the metadata of each field keyed into it: %s; drop @%s from %s (the generated constants go with it) and expose %s with a @%s struct, whose picker reads it whole with no @%s maximum or paged under one",
		w.Type, w.Rows, w.Table, maxBakedEnumerationRows, w.Bytes, fields, enumerateKeyword, w.Type, w.Table, resourceKeyword, pageKeyword)
}

// SubjectPathWarning says a subject set's or a subject value's dotted value (value:
// Field.Field) is read through a table no @resource struct of the run declares: the
// table of a struct the path is resolved through that carries no @resource (a table
// with no struct at all is refused where the path is resolved). The
// generator gives the class access to the change of every record such a value is read
// through (writesThatDecideAccess) and has the record's generated write ask that the
// person acting is not the one it moves; a table with no record has no generated write
// and nothing to carry the class. A route written by hand that changes a row of the
// table moves what everyone the set reaches may do, and a mask that refuses the class
// does not refuse that route. The warning names the table, so its author declares the
// table or gives the route's action the class.
type SubjectPathWarning struct {
	// Resource is the resource that declares the set or the value.
	Resource string
	// Name is the set's or the value's name, as a condition writes it after subject.
	Name string
	// Scalar says the declaration is a @subjectValue; a @subjectSet otherwise.
	Scalar bool
	// Table is the table the value is read through that no resource declares.
	Table string
}

func (SubjectPathWarning) warning() {}

// String renders the one-line warning, names verbatim from the schema.
func (w SubjectPathWarning) String() string {
	keyword, kind := subjectSetKeyword, "set"
	if w.Scalar {
		keyword, kind = subjectValueKeyword, "value"
	}

	return fmt.Sprintf("%s declares subject.%s, a @%s read through %s, a table no @%s struct declares, so no generated route changes %s and its change carries no class; "+
		"a route written by hand that changes a row of %s moves the standing of everyone the %s reaches, and a mask that refuses the class %s does not refuse it: "+
		"declare %s as a @%s struct, or register that route as an action of the class (@%s(%s) with @%s(%s))",
		w.Resource, w.Name, keyword, w.Table, resourceKeyword, w.Table,
		w.Table, kind, accesstypes.ClassAccess,
		w.Table, resourceKeyword, manualAddResourceKeyword, accesstypes.Execute, classKeyword, accesstypes.ClassAccess)
}

// subjectPathWarnings reads one resource's subject values and subject sets for the
// hops of their dotted values that land on a table outside declared, the tables the
// run's resources declare: one warning for each table of each value or set, in the
// order they are declared and the path walks.
func subjectPathWarnings(res *resourceInfo, declared map[string]bool) []Warning {
	var warnings []Warning
	for _, subject := range slices.Concat(res.SubjectValues, res.SubjectSets) {
		var seen []string
		for _, hop := range subject.Path {
			if declared[hop.Table] || slices.Contains(seen, hop.Table) {
				continue
			}
			seen = append(seen, hop.Table)
			warnings = append(warnings, SubjectPathWarning{
				Resource: res.Name(),
				Name:     subject.Name,
				Scalar:   subject.Scalar,
				Table:    hop.Table,
			})
		}
	}

	return warnings
}

// schemaWarnings reads the extracted table-backed resources against the table map for
// the two shapes the perf study measured (README section 9): a listed bare-tenant
// resource whose declared order no index serves, and a listed join-path resource; and
// for a subject set whose lookup no index serves (subjectSetIndexWarnings); and reads
// every resource's subject values and sets for a table one is read through that no
// resource of the run declares (subjectPathWarnings). A
// virtual resource is out (its index facts are tags, not schema), so is a resource whose
// list handler is suppressed, so is a bare-tenant resource with no @order, whose
// sort-less list is not sorted and is served by the tenant column's foreign-key backing
// index, and so is a bare-tenant resource whose table a unique index on the tenant
// column holds to one row for a tenant, which has nothing to sort.
// Warnings come in resource-name order.
func (c *client) schemaWarnings(resources []*resourceInfo) []Warning {
	sorted := slices.Clone(resources)
	sortResources(sorted)
	declared := make(map[string]bool, len(resources))
	for _, res := range resources {
		declared[c.pluralize(res.Name())] = true
	}

	var warnings []Warning
	for _, res := range sorted {
		warnings = append(warnings, res.searchWarnings...)
		warnings = append(warnings, res.publishWarnings...)
		// A subject set is read by every check that names it, whether or not the
		// resource declaring it is listed.
		warnings = append(warnings, c.subjectSetIndexWarnings(res)...)
		// A table a fact about people is read through is warned of whether or not the
		// resource that declares the fact is listed.
		warnings = append(warnings, subjectPathWarnings(res, declared)...)
		if res.IsVirtual || res.ListHandlerDisabled() || res.DomainBinding == nil {
			continue
		}
		// A list across tenants wants an index of its own, whatever serves the
		// tenant's own list.
		if w, ok := c.acrossTenantsIndexWarning(res); ok {
			warnings = append(warnings, w)
		}
		table := c.pluralize(res.Name())

		if len(res.DomainBinding.Path) > 0 {
			warnings = append(warnings, JoinPathWarning{
				Resource: res.Name(),
				Table:    table,
				Column:   fieldColumn(res.DomainBinding.Anchor),
				Path:     collectionHops(res.DomainBinding.Path),
			})

			continue
		}

		if len(res.DeclaredOrder) == 0 {
			continue
		}

		tenantColumn := fieldColumn(res.DomainBinding.Anchor)
		order := declaredOrderColumns(res)
		if meta, ok := c.tableMap[table]; ok && meta.servesOrder(tenantColumn, order) {
			continue
		}

		warnings = append(warnings, IndexWarning{
			Resource:     res.Name(),
			Table:        table,
			TenantColumn: tenantColumn,
			Order:        order,
			Index:        wantedIndex(table, tenantColumn, order),
		})
	}

	return warnings
}

// declaredOrderColumns is the resource's @order as schema column names and directions.
func declaredOrderColumns(res *resourceInfo) []resource.SortField {
	byName := make(map[string]*resourceField, len(res.Fields))
	for _, field := range res.Fields {
		byName[field.Name()] = field
	}

	order := make([]resource.SortField, 0, len(res.DeclaredOrder))
	for _, sf := range res.DeclaredOrder {
		field, ok := byName[sf.Field]
		if !ok {
			continue
		}
		order = append(order, resource.SortField{Field: fieldColumn(field), Direction: sf.Direction})
	}

	return order
}

// servesOrder reports whether some index of the table that is not null-filtered has a
// key whose leading columns are the tenant column, then each order column in declared
// order with matching direction; trailing key columns are allowed. The primary key is
// never required in the key, since Spanner appends it to every secondary index, and the
// PRIMARY_KEY index counts like any other. A table that holds one row for a tenant
// (holdsOneRowForTenant) is served whatever its order.
func (t *tableMetadata) servesOrder(tenantColumn string, order []resource.SortField) bool {
	if t.holdsOneRowForTenant(tenantColumn) {
		return true
	}

	wanted := make([]indexColumn, 0, len(order)+1)
	wanted = append(wanted, indexColumn{Column: tenantColumn})
	for _, sf := range order {
		wanted = append(wanted, indexColumn{Column: sf.Field, Descending: sf.Direction == resource.SortDescending})
	}

	for _, index := range t.Indexes {
		if index.NullFiltered || index.Search || len(index.Key) < len(wanted) {
			continue
		}
		if slices.Equal(index.Key[:len(wanted)], wanted) {
			return true
		}
	}

	return false
}

// holdsOneRowForTenant reports whether some unique index of the table has the tenant
// column as its whole key: the schema then holds a tenant to one row, so the tenant's
// partition has nothing to sort and every order is served by the seek that finds the
// row. Null filtering does not disqualify, as for a column that alone identifies a row
// (deriveIndexFlags): a list binds the tenant to a value, and the index still holds one
// row for each value.
func (t *tableMetadata) holdsOneRowForTenant(tenantColumn string) bool {
	for _, index := range t.Indexes {
		if !index.Unique || index.Search || len(index.Key) != 1 {
			continue
		}
		if index.Key[0].Column == tenantColumn {
			return true
		}
	}

	return false
}

// wantedIndex is the CREATE INDEX statement that serves the order: the tenant column
// then the order columns with their directions, named <Table>By<Columns>.
func wantedIndex(table, tenantColumn string, order []resource.SortField) string {
	name := table + "By" + tenantColumn
	for _, sf := range order {
		name += sf.Field
	}

	return fmt.Sprintf("CREATE INDEX %s ON %s(%s)", name, table, strings.Join(indexKeyColumns(tenantColumn, order), ", "))
}

// indexKeyColumns renders the tenant column and the order columns as index key terms:
// the column name, followed by DESC where the order says so.
func indexKeyColumns(tenantColumn string, order []resource.SortField) []string {
	terms := make([]string, 0, len(order)+1)
	terms = append(terms, tenantColumn)
	for _, sf := range order {
		term := sf.Field
		if sf.Direction == resource.SortDescending {
			term += " " + descendingOrdering
		}
		terms = append(terms, term)
	}

	return terms
}

// enumerationWarnings reads every @enumerate table the run registered
// (registerEnumerations) against the rows it fetched for it: a table above
// maxBakedEnumerationRows warns once, whether or not a field keys into it yet, naming
// the fields that bake it (enumerationReferences). Warnings come in table-name order.
func (c *client) enumerationWarnings() []Warning {
	references := c.enumerationReferences()

	var warnings []Warning
	for _, table := range slices.Sorted(maps.Keys(c.enumerateTables)) {
		if w, ok := enumerationSizeWarning(c.enumerateTables[table], table, c.enumValues[table], references[table]); ok {
			warnings = append(warnings, w)
		}
	}

	return warnings
}

// enumerationReferences lists, per @enumerate table, the Struct.Field names whose
// metadata bakes its rows, in extraction order: a table-backed field whose foreign key
// targets the table, which the TypeScript metadata renders inline
// (resolveKeyEnumeration), and every resource, computed, or RPC field whose
// field-scope @enumerate named the table (resolveFieldEnumerations,
// declareRPCEnumeration).
func (c *client) enumerationReferences() map[string][]string {
	references := make(map[string][]string)
	add := func(table, structName, fieldName string) {
		references[table] = append(references[table], structName+"."+fieldName)
	}
	for _, res := range c.resources {
		for _, field := range res.Fields {
			switch {
			case field.Enumeration != "":
				add(field.declaredResource, res.Name(), field.Name())
			case field.IsForeignKey:
				if _, ok := c.enumerationOf(field.ReferencedResource); ok {
					add(field.ReferencedResource, res.Name(), field.Name())
				}
			}
		}
	}
	for _, res := range c.computedResources {
		for _, field := range res.Fields {
			if field.Enumeration != "" {
				add(field.enumeratedResource, res.Name(), field.Name())
			}
		}
	}
	for _, method := range c.rpcMethods {
		for _, field := range method.Fields {
			if field.Enumeration != "" {
				add(field.enumeratedResource, method.Name(), field.Name())
			}
		}
	}

	return references
}

// enumerationSizeWarning reads one @enumerate table's rows against the line: above
// maxBakedEnumerationRows it answers the warning, with the bytes the metadata literal
// carries (enumerationLiteral) and the referencing fields as given.
func enumerationSizeWarning(typeName, table string, values []*enumData, fields []string) (EnumerationSizeWarning, bool) {
	if len(values) <= maxBakedEnumerationRows {
		return EnumerationSizeWarning{}, false
	}

	return EnumerationSizeWarning{
		Type:   typeName,
		Table:  table,
		Rows:   len(values),
		Bytes:  len(enumerationLiteral(values)),
		Fields: fields,
	}, true
}

// ChangedByWarning says a virtual resource's @changedBy declaration, the set its changes
// are published from, differs from the tables the generator read off its query:
// Undeclared are the tables the query names that the declaration leaves out, Unread the
// declared tables the query does not name, either empty but not both. Declared is the
// declaration as written. Methods are the methods the resource's sort-filter queries are
// read from beside Subquery, its whole second query's (SortFilterSubquery) or each of the
// queries it declares for the library to join, none where it gives no sort-filter query:
// with any, the reading is of all its queries together, so Undeclared are the tables any
// query names, Unread the declared tables none names, and the line names every method.
type ChangedByWarning struct {
	Resource   string
	Declared   []string
	Undeclared []string
	Unread     []string
	Methods    []string
}

func (ChangedByWarning) warning() {}

// String renders the one-line warning, names verbatim from the schema. A resource that
// gives sort-filter queries is read off all its queries together, and its line names
// every method: Subquery and the one beside it, or Subquery and each of several, the last
// after "and".
func (w ChangedByWarning) String() string {
	var findings []string
	if len(w.Methods) > 0 {
		if len(w.Undeclared) > 0 {
			findings = append(findings, fmt.Sprintf("the queries name %s, which the declaration leaves out", strings.Join(w.Undeclared, ", ")))
		}
		if len(w.Unread) > 0 {
			none := "neither query does"
			if len(w.Methods) > 1 {
				none = "none of the queries does"
			}
			findings = append(findings, fmt.Sprintf("the declaration names %s, which %s", strings.Join(w.Unread, ", "), none))
		}
		methods := append([]string{subqueryMethodName}, w.Methods...)
		named := strings.Join(methods[:len(methods)-1], ", ") + " and " + methods[len(methods)-1]

		return fmt.Sprintf("%s publishes its changes from @%s(%s), which differs from what the queries behind %s name between them: %s",
			w.Resource, changedByKeyword, strings.Join(w.Declared, ", "), named, strings.Join(findings, "; "))
	}
	if len(w.Undeclared) > 0 {
		findings = append(findings, fmt.Sprintf("the query names %s, which the declaration leaves out", strings.Join(w.Undeclared, ", ")))
	}
	if len(w.Unread) > 0 {
		findings = append(findings, fmt.Sprintf("the declaration names %s, which the query does not", strings.Join(w.Unread, ", ")))
	}

	return fmt.Sprintf("%s publishes its changes from @%s(%s), which differs from what the query behind %s names: %s",
		w.Resource, changedByKeyword, strings.Join(w.Declared, ", "), subqueryMethodName, strings.Join(findings, "; "))
}
