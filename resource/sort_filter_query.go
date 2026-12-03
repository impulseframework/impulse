package resource

// A view gives the columns it marks @usesSortFilterQuery, each costly to know for every
// row when it is worked out a row at a time, in one of two forms, never both. Its
// sort-filter queries the library joins (SortFilterQuery), the usual form, are a short
// query for each costly column, or for each group of columns that come from the same
// work, joined to the view's own query (Subquery). Its whole second query
// (SortFilterSubqueryer) gives the view's rows with every marked column worked out for
// every row at once, read in place of its own. One rule says when a list or a count
// reads either (needsEveryRow): where its statement has to know a marked column for
// every row. The whole second query is read where the statement has to know any of the
// view's marked columns (readsSortFilterQuery); a joined query is joined where it has to
// know one of that query's own (joinedSortFilterQueries). Every other statement reads
// the view's own query alone.

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/cloudspannerecosystem/memefish"
	"github.com/cloudspannerecosystem/memefish/token"
	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/accesstypes/condition"
)

// readsSortFilterQuery reports whether the statement reads the view's whole second query
// (SortFilterSubqueryer) in place of its own: the resource gives the query, and the
// statement has to know the column of one of the fields the view marks for it
// (SortFilterQueryFields) for every row (needsEveryRow).
func (q *QuerySet[Resource]) readsSortFilterQuery(dbType DBType, counting bool) (bool, error) {
	var r Resource
	if _, ok := any(r).(SortFilterSubqueryer); !ok {
		return false, nil
	}
	fielder, ok := any(r).(sortFilterQueryFielder)
	if !ok {
		return false, nil
	}

	return q.needsEveryRow(dbType, counting, fielder.SortFilterQueryFields())
}

// joinedSortFilterQueries returns the sort-filter queries the library joins that the
// statement joins to the view's own query, in the order the view gives them: each query
// the resource gives (SortFilterQueries) one of whose fields the statement has to know
// for every row (needsEveryRow). None where the resource gives none.
func (q *QuerySet[Resource]) joinedSortFilterQueries(dbType DBType, counting bool) ([]SortFilterQuery, error) {
	var r Resource
	querier, ok := any(r).(sortFilterQuerier)
	if !ok {
		return nil, nil
	}

	var joined []SortFilterQuery
	for _, query := range querier.SortFilterQueries() {
		needs, err := q.needsEveryRow(dbType, counting, query.Fields)
		if err != nil {
			return nil, err
		}
		if needs {
			joined = append(joined, query)
		}
	}

	return joined, nil
}

// needsEveryRow reports whether the statement has to know the column of one of the
// marked fields given for every row, which a sort-filter query of either form works out
// for every row at once: the query set holds no key (it is a list or a count), and the
// statement orders or filters by one of the fields, a name beside the field counting as
// the field (namedFields), or a condition the statement's WHERE or ORDER BY carries
// reads the attribute bound to one of the fields' columns: the row predicate of a read
// plan, or the condition of a field the statement orders or filters by that the row
// predicate has not proven. A condition that only masks a cell of the select list does
// not count, and neither does a column or a name that is only returned. A filter built
// in Go (SetWhereClause, SetFilterAst) filters by the fields whose columns its
// conditions name (goFilterFields), and one of them marked is enough. No grant's
// condition is counted for such a field: the statement carries one only for a filter
// the library parsed (queryColumns). The search box names no column, and the fields it
// searches do not count. How much of the list the request reads plays no part: a page
// and a list read whole (limit=all) are judged alike. A count has no order, so counting
// leaves the order out.
func (q *QuerySet[Resource]) needsEveryRow(dbType DBType, counting bool, marked []accesstypes.Field) (bool, error) {
	if len(marked) == 0 || q.KeySet().Len() != 0 {
		return false, nil
	}

	named := q.namedFields(counting)
	for _, field := range named {
		if slices.Contains(marked, field) {
			return true, nil
		}
	}
	for _, field := range q.goFilterFields(dbType) {
		if slices.Contains(marked, field) {
			return true, nil
		}
	}

	attributes := q.markedAttributes(dbType, marked)
	if len(attributes) == 0 {
		return false, nil
	}
	plans, err := q.statementReadPlans()
	if err != nil {
		return false, err
	}
	for _, plan := range plans {
		for _, disjunct := range plan.carriedConditions(named) {
			for _, name := range condition.Bindings(disjunct) {
				if _, ok := attributes[name]; ok {
					return true, nil
				}
			}
		}
	}

	return false, nil
}

// namedFields returns the fields the statement orders or filters by, each once: each
// term of the read order, left out when counting, the filter's fields, and the field
// beside each name the filter names. A name counts as the id field it stands beside
// (grantField).
func (q *QuerySet[Resource]) namedFields(counting bool) []accesstypes.Field {
	var named []accesstypes.Field
	add := func(field accesstypes.Field) {
		if !slices.Contains(named, field) {
			named = append(named, field)
		}
	}
	if !counting {
		for _, sf := range q.Order() {
			add(q.grantField(accesstypes.Field(sf.Field)))
		}
	}
	for _, field := range q.filterFields {
		add(field)
	}
	for _, field := range q.filterNames {
		add(q.grantField(field))
	}

	return named
}

// goFilterFields returns the fields a filter built in Go names (SetWhereClause,
// SetFilterAst), each once, in the order its conditions name them: for each condition
// of the tree, the field whose column on the database is the condition's Field. The two
// are compared without regard to case, as Spanner reads a column's name: the generated
// query builder names a condition by the Go field (UserID for the column UserId). A
// condition that names no column of the resource is passed by, and the search box's is
// one. Nil where no filter was set in Go: a request's filter is parsed by the library,
// which knows its fields already (filterFields).
func (q *QuerySet[Resource]) goFilterFields(dbType DBType) []accesstypes.Field {
	if q.filterAst == nil {
		return nil
	}

	dbFields := q.rMeta.dbFieldMap(dbType)
	fields := q.rMeta.DBFields(dbType)
	var named []accesstypes.Field
	for _, leaf := range leaves(q.filterAst) {
		for _, field := range fields {
			if !strings.EqualFold(dbFields[field].ColumnName, leaf.Condition.Field) {
				continue
			}
			if !slices.Contains(named, field) {
				named = append(named, field)
			}

			break
		}
	}

	return named
}

// markedAttributes returns the names of the resource's attributes bound to a marked
// field's column on the resource's own table, with no join path: the attributes a
// condition reads a marked column through. A query set with no collection has none.
func (q *QuerySet[Resource]) markedAttributes(dbType DBType, marked []accesstypes.Field) map[string]struct{} {
	if q.collection == nil {
		return nil
	}
	bindings, ok := q.collection.Bindings(q.collection.Scope(q.Resource()), q.Resource())
	if !ok {
		return nil
	}
	dbFields := q.rMeta.dbFieldMap(dbType)
	attributes := make(map[string]struct{})
	for _, attribute := range bindings.Attributes {
		if len(attribute.Path) != 0 {
			continue
		}
		for _, field := range marked {
			if dbField, ok := dbFields[field]; ok && dbField.ColumnName == attribute.Column {
				attributes[attribute.Name] = struct{}{}
			}
		}
	}

	return attributes
}

// statementReadPlans returns the read plans the statement renders: the query set's own,
// or, for a list over several tenants, the plan of each group's own query set. A nil
// plan carries no condition and is left out.
func (q *QuerySet[Resource]) statementReadPlans() ([]*readConditionPlan, error) {
	if a := q.severalTenants(); a != nil {
		plans := make([]*readConditionPlan, 0, len(a.groups))
		for _, group := range a.groups {
			plan, err := group.q.readConditionPlan()
			if err != nil {
				return nil, errors.Wrap(err, "QuerySet.readConditionPlan()")
			}
			if plan != nil {
				plans = append(plans, plan)
			}
		}

		return plans, nil
	}

	plan, err := q.readConditionPlan()
	if err != nil {
		return nil, errors.Wrap(err, "QuerySet.readConditionPlan()")
	}
	if plan == nil {
		return nil, nil
	}

	return []*readConditionPlan{plan}, nil
}

// carriedConditions returns the conditions the plan puts in the statement's WHERE or
// ORDER BY: every disjunct of the row predicate, and every disjunct of the condition
// of each named field the plan holds and the row predicate has not proven (pruned).
func (p *readConditionPlan) carriedConditions(named []accesstypes.Field) []condition.Expr {
	carried := slices.Clone(p.rowPredicate)
	for _, field := range named {
		if fc, ok := p.fields[field]; ok && !fc.pruned {
			carried = append(carried, fc.disjuncts...)
		}
	}

	return carried
}

// sortFilterQueryFromItem renders a view's sort-filter query as the FROM item a
// statement that reads it selects from, as viewFromItem renders the view's own: the
// query in parentheses under the resource's name, its WITH clause lifted out to lead
// the statement, and the parameters the query binds. A parameter whose name starts with
// an underscore is refused: that namespace is the statement's own.
func sortFilterQueryFromItem(res accesstypes.Resource, view SortFilterSubqueryer) (withClause, item string, params map[string]any, err error) {
	query, params := view.SortFilterSubquery()
	for name := range params {
		if strings.HasPrefix(name, "_") {
			return "", "", nil, errors.Newf("SortFilterSubquery params for %s can not start with an _", res)
		}
	}
	withClause, query = extractWithClause(query)

	// newlines before final parenthesis is necessary to combat any trailing comments
	return withClause, fmt.Sprintf("(%s\n) AS %s", query, res), params, nil
}

// viewWithTables returns the names of the WITH tables the view's queries open with: its
// own query's, then its sort-filter query's where it gives one. Every statement over
// the view lifts the WITH clause of the query it reads to lead it.
func viewWithTables(view View) []string {
	query, _ := view.Subquery()
	withTables := withTableNames(query)
	if sortFilter, ok := view.(SortFilterSubqueryer); ok {
		query, _ := sortFilter.SortFilterSubquery()
		withTables = append(withTables, withTableNames(query)...)
	}

	return withTables
}

// The refusals of a view's sort-filter queries the library joins, each a format string
// that says what is refused, then what to do (sortFilterQueriesFault).
const (
	// mixedSortFilterQueries names the resource.
	mixedSortFilterQueries = "%s mixes the two kinds of sort-filter query, which cannot be mixed. Use one kind or the other."
	// sortFilterQueryNamesNoField names the query, the resource, the field, the resource.
	sortFilterQueryNamesNoField = "%s, a sort-filter query of %s, names %s, which is not a field of %s. Regenerate the view's file."
	// sortFilterQueryJoinsOnNothing names the query and the resource.
	sortFilterQueryJoinsOnNothing = "%s, a sort-filter query of %s, names no field to join on. Regenerate the view's file."
	// sortFilterQueryWorksOutNothing names the query and the resource.
	sortFilterQueryWorksOutNothing = "%s, a sort-filter query of %s, names no field it works out. Regenerate the view's file."
	// sortFilterQueryStartsWithWith names the query and the resource.
	sortFilterQueryStartsWithWith = "%s, a sort-filter query of %s, cannot start with WITH. Write each WITH table as a subquery."
	// sortFilterQueryUnderscoreParam names the query, the resource, the parameter.
	sortFilterQueryUnderscoreParam = "%s, a sort-filter query of %s, cannot bind the parameter %s, because its name starts with an underscore. Rename the parameter."
	// sortFilterQueryUnreadable names the query, the resource, the lexer's error.
	sortFilterQueryUnreadable = "%s, a sort-filter query of %s, cannot be read to its end (%v). Correct the query."
	// sortFilterQueryUsesWithTable names the query, the resource, the WITH table.
	sortFilterQueryUsesWithTable = "%s, a sort-filter query of %s, uses the name %s, which is also a WITH table of the view's own query. Rename the WITH table."
	// sortFilterQueryUnreturnedParam names the query, the resource, the parameter, the parameter.
	sortFilterQueryUnreturnedParam = "%s, a sort-filter query of %s, uses @%s but does not pass it. Return %s with the query."
)

// The aliases of a statement that joins sort-filter queries: the view's own query, a
// joined query's number follows its prefix, and the query a tenant's test is written
// over. joinedParamsKey heads the keys a joined query's parameters are bound under.
const (
	ownQueryAlias          = "v"
	joinedQueryAliasPrefix = "sfq"
	tenantTestAlias        = "sq"
	joinedParamsKey        = "joined"
)

// sortFilterQueriesFault returns the first fault of a view's sort-filter queries the
// library joins, nil where they have none. The view that also gives a whole second query
// (SortFilterSubqueryer) is refused first. Then each query, in the order the view gives
// them (sortFilterQueryFault), its fields held to each map of the view's columns given.
func sortFilterQueriesFault(res accesstypes.Resource, view View, queries []SortFilterQuery, columns ...map[accesstypes.Field]dbFieldMetadata) error {
	if _, ok := view.(SortFilterSubqueryer); ok {
		return errors.Newf(mixedSortFilterQueries, res)
	}
	own, _ := view.Subquery()
	withTables := withTableNames(own)
	for i := range queries {
		if err := sortFilterQueryFault(res, &queries[i], withTables, columns); err != nil {
			return err
		}
	}

	return nil
}

// sortFilterQueryFault returns the first fault of one of a view's sort-filter queries,
// nil where it has none, in this order. The fields it is joined on (On), then the fields
// it works out (Fields): of each, a list that is empty, then each field in order, which
// must be a field of the view in every map of its columns. A text that opens with WITH.
// A parameter whose name starts with an underscore, the statement's own namespace: of
// several, the one whose name sorts first. A text that binds a parameter and cannot be
// read to its end, since the statement writes each parameter it binds under a name of
// its own (bindJoinedParams). A name of a WITH table the view's own query opens with
// (withTables), which leads the statement and would be read there. A parameter the text
// names that its method does not return (firstUnreturnedParam): joined, it would read the
// value the view's own query binds under that name.
func sortFilterQueryFault(res accesstypes.Resource, query *SortFilterQuery, withTables []string, columns []map[accesstypes.Field]dbFieldMetadata) error {
	if len(query.On) == 0 {
		return errors.Newf(sortFilterQueryJoinsOnNothing, query.Name, res)
	}
	if field, ok := fieldOfNoColumn(query.On, columns); ok {
		return errors.Newf(sortFilterQueryNamesNoField, query.Name, res, field, res)
	}
	if len(query.Fields) == 0 {
		return errors.Newf(sortFilterQueryWorksOutNothing, query.Name, res)
	}
	if field, ok := fieldOfNoColumn(query.Fields, columns); ok {
		return errors.Newf(sortFilterQueryNamesNoField, query.Name, res, field, res)
	}

	text, params := query.Query()
	if withClause, _ := extractWithClause(text); withClause != "" {
		return errors.Newf(sortFilterQueryStartsWithWith, query.Name, res)
	}
	for _, name := range slices.Sorted(maps.Keys(params)) {
		if strings.HasPrefix(name, "_") {
			return errors.Newf(sortFilterQueryUnderscoreParam, query.Name, res, name)
		}
	}
	if len(params) != 0 {
		if _, err := viewParamTokens(text, params); err != nil {
			return errors.Newf(sortFilterQueryUnreadable, query.Name, res, err)
		}
	}
	if withTable, used := firstWithTableUsed(text, withTables); used {
		return errors.Newf(sortFilterQueryUsesWithTable, query.Name, res, withTable)
	}
	if param, unreturned := firstUnreturnedParam(text, params); unreturned {
		return errors.Newf(sortFilterQueryUnreturnedParam, query.Name, res, param, param)
	}

	return nil
}

// fieldOfNoColumn returns the first of fields that some map of the view's columns does
// not hold.
func fieldOfNoColumn(fields []accesstypes.Field, columns []map[accesstypes.Field]dbFieldMetadata) (accesstypes.Field, bool) {
	for _, field := range fields {
		for _, dbFields := range columns {
			if _, ok := dbFields[field]; !ok {
				return field, true
			}
		}
	}

	return "", false
}

// firstUnreturnedParam returns the first parameter a joined query's text names that its
// method does not return, compared exactly as the statement binds them (viewParamTokens):
// the text is read in order, to its end or to the lexer's first error. The names the
// statement gives a value itself are passed by: subject, now, domain and domains, and
// every name that starts with an underscore.
func firstUnreturnedParam(text string, params map[string]any) (string, bool) {
	lex := &memefish.Lexer{
		File: &token.File{Buffer: text},
	}
	for {
		if err := lex.NextToken(); err != nil || lex.Token.Kind == token.TokenEOF {
			return "", false
		}
		if lex.Token.Kind != token.TokenParam {
			continue
		}
		name := lex.Token.AsString
		if _, returned := params[name]; returned {
			continue
		}
		switch {
		case name == subjectParamName, name == nowParamName, name == domainParamName, name == domainsParamName:
		case strings.HasPrefix(name, "_"):
		default:
			return name, true
		}
	}
}

// refuseSortFilterQueries refuses, where a list's decoder is built, a view whose
// sort-filter queries the library joins have a fault (sortFilterQueriesFault), their
// fields held to the view's columns on each database its struct names columns for. A
// resource that gives none passes.
func refuseSortFilterQueries[Resource Resourcer](rMeta *Metadata[Resource]) error {
	var res Resource
	querier, ok := any(res).(sortFilterQuerier)
	if !ok {
		return nil
	}
	queries := querier.SortFilterQueries()
	view, ok := any(res).(View)
	if !ok || len(queries) == 0 {
		return nil
	}
	var columns []map[accesstypes.Field]dbFieldMetadata
	for _, dbType := range dbTypes() {
		if dbFields := rMeta.dbFieldMap(dbType); len(dbFields) != 0 {
			columns = append(columns, dbFields)
		}
	}

	return sortFilterQueriesFault(res.Resource(), view, queries, columns...)
}

// joinedFromItem renders the FROM item of a statement over a view that gives sort-filter
// queries the library joins, after refusing a fault of theirs as the list's decoder does
// (sortFilterQueriesFault). Where the statement joins none of them
// (joinedSortFilterQueries) it is the view's own query, as viewFromItem renders it.
// Otherwise it is a select, in parentheses under the resource's name, of each field of
// the view in the struct's order: from the joined query that works it out, under its
// empty value where the query gives no row for the view's row (emptyValue), and every
// other field from the view's own query, with each search column the statement's filter
// reads that no field of the view names (a token column, a lowercased column) from the
// view's own query after them (searchColumnsRead); FROM the view's own query under the
// alias v, its WITH clause lifted out to lead the statement as viewFromItem lifts it;
// LEFT JOIN each joined query, in the view's order, under sfq0, sfq1 and so on, on the
// equality of each column it is joined on (joinedQueryText). The parameters returned are
// the view's own query's; a joined query's are bound in the registry. A line break stands
// before every closing parenthesis written after a query's text, which may end in a
// comment.
func (q *QuerySet[Resource]) joinedFromItem(dbType DBType, registry *paramRegistry, counting bool, view View, queries []SortFilterQuery, filterAst ExpressionNode) (withClause, item string, params map[string]any, err error) {
	res := q.Resource()
	dbFields := q.rMeta.dbFieldMap(dbType)
	if err := sortFilterQueriesFault(res, view, queries, dbFields); err != nil {
		return "", "", nil, err
	}
	joined, err := q.joinedSortFilterQueries(dbType, counting)
	if err != nil {
		return "", "", nil, err
	}
	withClause, item, params, err = viewFromItem(res, view)
	if err != nil || len(joined) == 0 {
		return withClause, item, params, err
	}

	gen, err := loweredSQLGenerator(dbType)
	if err != nil {
		return "", "", nil, err
	}
	ifNull := "IFNULL"
	if dbType == PostgresDBType {
		ifNull = "COALESCE"
	}
	aliasOf := make(map[accesstypes.Field]string)
	for k := range joined {
		for _, field := range joined[k].Fields {
			aliasOf[field] = fmt.Sprintf("%s%d", joinedQueryAliasPrefix, k)
		}
	}
	fields := q.rMeta.DBFields(dbType)
	items := make([]string, 0, len(fields))
	for _, field := range fields {
		column := gen.quoteIdentifier(dbFields[field].ColumnName)
		alias, ok := aliasOf[field]
		if !ok {
			items = append(items, fmt.Sprintf("%s.%s AS %s", ownQueryAlias, column, column))

			continue
		}
		cell := alias + "." + column
		if empty, ok := emptyValue(dbFields[field].fieldType); ok {
			cell = fmt.Sprintf("%s(%s, %s)", ifNull, cell, empty)
		}
		items = append(items, cell+" AS "+column)
	}
	items = append(items, searchColumnItems(gen, dbType, filterAst, dbFields)...)

	own, _ := view.Subquery()
	_, own = extractWithClause(own)
	var b strings.Builder
	fmt.Fprintf(&b, "(\nSELECT\n  %s\nFROM (\n%s\n) AS %s", strings.Join(items, ",\n  "), own, ownQueryAlias)
	for k := range joined {
		text, err := q.joinedQueryText(dbType, registry, &joined[k])
		if err != nil {
			return "", "", nil, err
		}
		alias := fmt.Sprintf("%s%d", joinedQueryAliasPrefix, k)
		on := make([]string, 0, len(joined[k].On))
		for _, field := range joined[k].On {
			column := gen.quoteIdentifier(dbFields[field].ColumnName)
			on = append(on, fmt.Sprintf("%s.%s = %s.%s", alias, column, ownQueryAlias, column))
		}
		fmt.Fprintf(&b, "\nLEFT JOIN (\n%s\n) AS %s ON %s", text, alias, strings.Join(on, " AND "))
	}
	fmt.Fprintf(&b, "\n) AS %s", res)

	return withClause, b.String(), params, nil
}

// searchColumnItems returns the items of a joined select that give the search columns
// the statement's filter reads (searchColumnsRead) from the view's own query under v,
// each under its own name, but for a column a field of the view names, compared without
// regard to case, which the field's own item gives.
func searchColumnItems(gen *sqlGenerator, dbType DBType, filterAst ExpressionNode, dbFields map[accesstypes.Field]dbFieldMetadata) []string {
	fieldColumns := make(map[string]bool, len(dbFields))
	for _, field := range dbFields {
		fieldColumns[strings.ToLower(field.ColumnName)] = true
	}
	var items []string
	for _, searched := range searchColumnsRead(dbType, filterAst) {
		if fieldColumns[strings.ToLower(searched)] {
			continue
		}
		column := gen.quoteIdentifier(searched)
		items = append(items, fmt.Sprintf("%s.%s AS %s", ownQueryAlias, column, column))
	}

	return items
}

// searchColumnsRead returns the search columns of a view's own query that a statement's
// filter reads, in the order its conditions meet them, each once, as the renderer reads
// them (matchSQL, boxMatchSQL). Of a text match (a startswith, endswith or contains
// condition on a searched field): the lowercased column where the match is a startswith
// and the field has one, otherwise on Spanner the token column. Of the search box: on
// Spanner the token column of each field it searches. On PostgreSQL every other match and
// the box read the field's own column and never a token column. A match on a name field
// reads none of them: its search columns are the pointed-to table's, read in the
// condition's own subquery over that table (generateNameConditionSQL). A view's own query
// gives its search columns under their own names, and no field of its struct names them,
// so a statement that joins a sort-filter query selects them from the view's own query
// for its WHERE to read (joinedFromItem). A nil tree reads none.
func searchColumnsRead(dbType DBType, filterAst ExpressionNode) []string {
	var columns []string
	seen := make(map[string]bool)
	add := func(column string) {
		if column == "" || seen[column] {
			return
		}
		seen[column] = true
		columns = append(columns, column)
	}
	for _, leaf := range leaves(filterAst) {
		cond := &leaf.Condition
		if cond.name != "" {
			continue
		}
		switch {
		case cond.match != nil && cond.match.spec != nil:
			spec := cond.match.spec
			switch {
			case cond.Operator == startswithStr && spec.Lower != "":
				add(spec.Lower)
			case dbType == SpannerDBType:
				add(spec.Token)
			}
		case cond.search != nil && dbType == SpannerDBType:
			for _, field := range cond.search.fields {
				if field.spec != nil {
					add(field.spec.Token)
				}
			}
		}
	}

	return columns
}

// joinedQueryText returns the text a joined query stands in the statement as. Each
// parameter it binds is written as a placeholder of the statement's own, bound under the
// view, the query's name and the parameter's name (bindShared): the view's own query and
// a joined query may each bind a parameter of one name with its own value. A parameter
// the query binds and its text never names is not bound. Where the statement holds the
// query's rows to its tenants (joinedTenantTest), the text is read as a subquery under
// the alias sq with that test as its WHERE.
func (q *QuerySet[Resource]) joinedQueryText(dbType DBType, registry *paramRegistry, query *SortFilterQuery) (string, error) {
	text, params := query.Query()
	if len(params) != 0 {
		toks, err := viewParamTokens(text, params)
		if err != nil {
			return "", errors.Newf(sortFilterQueryUnreadable, query.Name, q.Resource(), err)
		}
		var b strings.Builder
		last := 0
		for _, tok := range toks {
			b.WriteString(text[last:tok.Pos])
			b.WriteString(registry.bindShared(fmt.Sprintf("%s/%s/%s/%s", joinedParamsKey, q.Resource(), query.Name, tok.AsString), params[tok.AsString]))
			last = int(tok.End)
		}
		b.WriteString(text[last:])
		text = b.String()
	}

	test, err := q.joinedTenantTest(dbType, registry, query)
	if err != nil {
		return "", err
	}
	if test == "" {
		return text, nil
	}

	return fmt.Sprintf("SELECT * FROM (\n%s\n) AS %s WHERE %s", text, tenantTestAlias, test), nil
}

// joinedTenantTest returns the test that holds a joined query's rows to the statement's
// tenants, written over the column of the alias sq, "" where none is written. It is
// written where the query set has its generated collection, the resource's tenant
// binding there is a bare column, one of the columns the query is joined on is that
// column, and the statement is held to one tenant or reads several: the test the
// statement's own WHERE makes of the row's tenant, the column = @domain as
// tenancyPredicate writes it, or the column IN UNNEST(@domains) as acrossPredicates
// writes it, rendered under the statement's registry so the tenant's parameter is
// recorded once. A request of the whole application writes none.
func (q *QuerySet[Resource]) joinedTenantTest(dbType DBType, registry *paramRegistry, query *SortFilterQuery) (string, error) {
	if q.collection == nil {
		return "", nil
	}
	bindings, _ := q.collection.Bindings(q.collection.Scope(q.Resource()), q.Resource())
	if bindings.Domain == nil || len(bindings.Domain.Path) != 0 {
		return "", nil
	}
	column := bindings.Domain.Column
	dbFields := q.rMeta.dbFieldMap(dbType)
	joinedOnTenant := slices.ContainsFunc(query.On, func(field accesstypes.Field) bool {
		return dbFields[field].ColumnName == column
	})
	if !joinedOnTenant {
		return "", nil
	}

	var node ExpressionNode
	_, oneTenant := q.scope.Domain()
	switch {
	case q.severalTenants() != nil:
		node = &loweredMemberNode{left: columnComparand(tenantTestAlias, column), array: namedComparand(domainsParamName)}
	case oneTenant:
		node = &loweredComparisonNode{left: columnComparand(tenantTestAlias, column), op: "=", right: namedComparand(domainParamName)}
	default:
		return "", nil
	}
	gen, err := loweredSQLGenerator(dbType)
	if err != nil {
		return "", err
	}

	return gen.generateLowered(node, registry)
}

// emptyValue returns the literal a joined field reads where its query gives no row for
// the view's row, by the kind of the field's Go type: FALSE for a bool, 0 for an
// integer or a float, an empty string for a string. A field of any other kind, a
// pointer, a slice or a struct, has none and reads NULL.
func emptyValue(fieldType reflect.Type) (string, bool) {
	// sqlEmptyText is the SQL literal of an empty string.
	const sqlEmptyText = "''"

	if fieldType == nil {
		return "", false
	}
	switch fieldType.Kind() {
	case reflect.Bool:
		return sqlFalse, true
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return "0", true
	case reflect.String:
		return sqlEmptyText, true
	default:
		return "", false
	}
}
