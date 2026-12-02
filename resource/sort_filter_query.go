package resource

// A view's sort-filter query (SortFilterSubqueryer) gives the view's rows with the
// columns it marks @usesSortFilterQuery worked out for every row at once. A list or a
// count reads it where its statement has to know a marked column for every row
// (readsSortFilterQuery); every other statement reads the view's own query (Subquery).

import (
	"fmt"
	"slices"
	"strings"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/accesstypes/condition"
)

// readsSortFilterQuery reports whether the statement reads the view's sort-filter query
// in place of its own: the resource gives the query and marks at least one field, the
// query set holds no key (it is a list or a count), and the statement has to know a
// marked column for every row. It has to where it orders or filters by a marked field,
// a name beside the field counting as the field (namedFields), or where a condition the
// statement's WHERE or ORDER BY carries reads the attribute bound to a marked field's
// column: the row predicate of a read plan, or the condition of a field the statement
// orders or filters by that the row predicate has not proven. A condition that only
// masks a cell of the select list does not count, and neither does a column or a name
// that is only returned. A filter built in Go (SetWhereClause, SetFilterAst) filters by
// the fields whose columns its conditions name (goFilterFields), and one of them marked
// is enough. No grant's condition is counted for such a field: the statement carries
// one only for a filter the library parsed (queryColumns). The search box names no
// column, and the fields it searches do not count. How much of the list the request
// reads plays no part: a page and a list read whole (limit=all) are judged alike. A
// count has no order, so counting leaves the order out.
func (q *QuerySet[Resource]) readsSortFilterQuery(dbType DBType, counting bool) (bool, error) {
	var r Resource
	if _, ok := any(r).(SortFilterSubqueryer); !ok {
		return false, nil
	}
	fielder, ok := any(r).(sortFilterQueryFielder)
	if !ok {
		return false, nil
	}
	marked := fielder.SortFilterQueryFields()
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
