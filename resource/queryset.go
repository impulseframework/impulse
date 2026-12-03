package resource

import (
	"context"
	"fmt"
	"iter"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/cloudspannerecosystem/memefish"
	"github.com/cloudspannerecosystem/memefish/token"
	"github.com/go-playground/errors/v5"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/accesstypes/condition"
	"github.com/impulseframework/impulse/httpio"
)

// QuerySet represents a query for a resource, including fields, keys, filters, and permissions.
type QuerySet[Resource Resourcer] struct {
	// names are the decoder's name fields whose id the request type carries: beside
	// an id field, the name of the row it points to, which the statement looks up
	// (name_lookup.go). A name beside an id a flag hides is held too, so the
	// declared order can order by it; no request may name it (nameFieldName) and no
	// row carries it, since its id is never returned. shownNames are the names the
	// query returns: the ones the request's columns named, or the name beside every
	// id a request that named no columns returns. nameGrants are the decisions on
	// the grant each name in play takes beside its id's (checkNameGrants), by name
	// field; nil until they are asked. closedNames are the names of the declared
	// order whose id the person may not read (closeDeclaredOrder). filterNames are
	// the names the request's filter names, each once, in first appearance: the
	// statement tests each through the pointed-to table (name_filter.go), and
	// each takes its grants as a name the request sorts by does. nameViews are
	// the decoder's views (WithNameViews), which a name read from a view is read
	// through.
	names       []requestName
	shownNames  []accesstypes.Field
	filterNames []accesstypes.Field
	nameGrants  map[accesstypes.Field]accesstypes.Decision
	closedNames map[accesstypes.Field]struct{}
	nameViews   NameViews
	// closedOrder are the fields of the declared order in force that the person
	// may not read (closeDeclaredOrder): the statement reads each as NULL on
	// every row (withClosedOrder), so the list comes in the order of the
	// order's other terms.
	closedOrder map[accesstypes.Field]struct{}

	keys                   *fieldSet
	fields                 []accesstypes.Field
	sortFields             []SortField
	limit                  *uint64
	returnAccessibleFields bool
	requestableFields      []accesstypes.Field
	rMeta                  *Metadata[Resource]
	resourceSet            *Set[Resource]
	userPermissions        UserPermissions
	scope                  accesstypes.Scope
	requiredPermission     accesstypes.Permission
	filterAst              ExpressionNode
	filterParser           func(DBType) (ExpressionNode, error)
	// filterFields names the fields the decoded filter expression touches. With
	// sortFields it is the set a caller must hold an unconditional grant on:
	// ordering or filtering by a field the caller cannot read on every row is
	// an inference channel. Empty on a hand-built QuerySet. The fields of a filter
	// built in Go are read in one place, to choose a view's sort-filter query
	// (goFilterFields); no grant is asked for them.
	filterFields []accesstypes.Field
	// searchBox says the decoded filter carries the search box, and searchFields
	// names the resource's own fields it searches, in declaration order. Unlike a
	// filter field, a box field the caller cannot read drops out of the box instead
	// of refusing the request (README section 4): the box names what it searches,
	// so a dropped field discloses nothing by its absence. droppedSearchFields
	// records those; branchDecisions and droppedBranches record what the checks
	// decided for the resource's @searchAlso branches, by the branch's dotted name.
	// hiddenBranches are the branches behind a flag that is off, which the box does
	// not carry (the decode sets it from the parsed tree): no grant is asked for one,
	// no fingerprint names it and nothing renders it. The per-tenant copies of a
	// list across tenants share it, since the checks do not write it. All empty on
	// a hand-built QuerySet.
	searchBox           bool
	searchFields        []accesstypes.Field
	droppedSearchFields map[accesstypes.Field]struct{}
	branchDecisions     map[string]accesstypes.Decision
	droppedBranches     map[string]struct{}
	hiddenBranches      map[string]struct{}
	// keyFields are the resource's primary-key fields, in declaration order,
	// appended to every decoded list's order so the order is total: two rows
	// equal on every sort column are separated by the key. Stamped by the
	// decoder from the request type's primary-key markers; empty on a
	// hand-built QuerySet, whose order is exactly what the caller set.
	keyFields []accesstypes.Field
	// defaultOrder is the resource's declared order (Paging.Order), taken when
	// the request carries no sort.
	defaultOrder []SortField
	// cursor is the opened cursor the request carries, positioning the page
	// after (or, walking back, before) its boundary row; nil on a first page.
	// cursorKey seals the cursors the page emits; nil when the application
	// wired none, which refuses paging past the first page.
	cursor    *cursor
	cursorKey *CursorKey
	// page is the page the request asked for; nil on a hand-built QuerySet,
	// which reads exactly its limit.
	page *pageRequest

	// The computed-resource pushdown state: the filter over Go field names the
	// body and handler share, and whether the body took the sort and the page
	// (TakeSort, TakePage), leaving the handler nothing to do for them.
	filterShape *FilterShape
	sortTaken   bool
	pageTaken   bool
	// dbType is the application database's type, stamped by the computed
	// decoder: the NULL placement the handler's in-memory sort and page
	// boundary follow, the one the tables beside the resource list in and a
	// body's plain ORDER BY produces. Empty on a hand-built QuerySet.
	dbType DBType
	// rowConditions are the conditions a computed resource's rows are judged by,
	// in Go, as the application's function yields them: stamped by the computed
	// decoders when a grant the caller holds reads the row (computed_conditions.go),
	// nil otherwise and on every table's QuerySet, whose conditions the statement
	// renders.
	rowConditions *rowConditions
	// filterString is the request's filter exactly as sent, fingerprinted into
	// every cursor the page emits so a cursor cannot be carried to another
	// query.
	filterString string

	// armError is why Enforce could not bind the query set to a caller; it
	// surfaces at execution so an unarmed operation never runs unchecked.
	armError error
	// env is the request's decision context, stamped by the decoder that built
	// the QuerySet (a QuerySet built by hand carries the empty Environment).
	// The permission checks fold conditions against it, and condition rendering
	// binds the same value as SQL parameters.
	env accesstypes.Environment

	// conditionalDecisions carries the Conditional decisions the permission
	// checks returned, keyed by checked resource — a conditional grant is a
	// grant, so its resources pass the gate and the conditions travel here for
	// the E-phase lowering (read WHERE/CASE mask rendering, the delete
	// check-SELECT). While the engine holds no conditions the map stays empty
	// and behavior is byte-identical RBAC.
	conditionalDecisions accesstypes.Decisions

	// collection resolves condition rendering: the checked resource's bindings
	// and the app's subject anchors. Stamped by the decoder; nil on a
	// hand-built QuerySet, which errors if conditions ever need rendering.
	collection *GeneratedCollection

	// namedRowSources are the views and the computed lists a row a write names is
	// asked of (NamedRowSources). Stamped by the decoder, or by Enforce from the
	// caller; nil on a hand-built QuerySet, whose write refuses a column picked from a
	// view or a computed list it must ask.
	namedRowSources NamedRowSources

	// jsonNames maps resource fields to their request-type JSON names for the
	// masked-names column. Stamped by the decoder; a missing entry falls back
	// to the Go field name.
	jsonNames map[accesstypes.Field]string

	// fileGate is the @file route's own field (Resource.content), stamped by the
	// FileDecoder: the one grant-bearing projection of a file read. A Conditional
	// decision on it is the row predicate, rendered with no CASE since no column
	// stands behind it; a Granted one admits every row the tenancy admits. Empty on
	// every other QuerySet.
	fileGate accesstypes.Resource

	// capabilities are the write permissions the request asked to evaluate
	// per row (the §13 capability envelope), in request order;
	// capabilityDecisions carries each one's full engine answer for the
	// statement's capability plan. Both stay empty unless the request opted
	// in, keeping capability-free statements byte-identical.
	capabilities        []accesstypes.Permission
	capabilityDecisions map[accesstypes.Permission]accesstypes.Decisions

	// unentered are the tenants the session does not enter (unenteredDomains),
	// asked once by the capability check where the request asked for Execute
	// and a method that names the resource's rows is offered only to a caller
	// whose session enters the row's tenants (@callerEnters, TenantsToEnter);
	// nil otherwise. While it is empty nothing is rendered for it.
	unentered []accesstypes.Domain

	// ownAccounts are the accounts that are the caller's own (sessionOwnAccounts): the
	// account the session runs as and, in a session that views as someone else, the
	// real person's behind it, read by the capability check where the request asked
	// for Execute and a method that names the resource's rows is kept off the row of
	// the caller's own account (@notOnOwnAccount); nil otherwise. While it is empty
	// nothing is rendered for it.
	ownAccounts []string

	// across is the partition of a list across tenants: the set of tenants the
	// list reads and what the person's grants decide in each (across_tenants.go).
	// Nil on every other QuerySet, whose partition is the one scope above.
	across *acrossTenants[Resource]
}

// NewQuerySet creates a new, empty QuerySet for a given resource metadata.
func NewQuerySet[Resource Resourcer](rMeta *Metadata[Resource]) *QuerySet[Resource] {
	return &QuerySet[Resource]{
		keys:  newFieldSet(),
		rMeta: rMeta,
	}
}

// Resource returns the name of the resource this QuerySet applies to.
func (q *QuerySet[Resource]) Resource() accesstypes.Resource {
	var r Resource

	return r.Resource()
}

// query returns the FROM item the statement reads, the WITH clause that leads the
// statement, and the parameters the FROM item binds under their own names: the
// resource's table; for a view that gives sort-filter queries the library joins, its own
// query with the queries the statement joins (joinedFromItem), whose parameters are bound
// in the registry; or a view's query (viewFromItem), its whole second query where the
// statement reads it (readsSortFilterQuery, sortFilterQueryFromItem). counting says the
// statement is a count, which has no order; filterAst is the statement's filter, whose
// search columns a statement that joins selects from the view's own query.
func (q *QuerySet[Resource]) query(dbType DBType, registry *paramRegistry, counting bool, filterAst ExpressionNode) (withClause, query string, params map[string]any, err error) {
	var r Resource

	switch t := any(r).(type) {
	case View:
		if querier, ok := t.(sortFilterQuerier); ok {
			if queries := querier.SortFilterQueries(); len(queries) != 0 {
				return q.joinedFromItem(dbType, registry, counting, t, queries, filterAst)
			}
		}
		sortFilterQuery, err := q.readsSortFilterQuery(dbType, counting)
		if err != nil {
			return "", "", nil, err
		}
		if sortFilter, ok := t.(SortFilterSubqueryer); ok && sortFilterQuery {
			withClause, query, params, err = sortFilterQueryFromItem(r.Resource(), sortFilter)
		} else {
			withClause, query, params, err = viewFromItem(r.Resource(), t)
		}
		if err != nil {
			panic(err.Error())
		}

		return withClause, query, params, nil
	default:
		return "", string(r.Resource()), nil, nil
	}
}

// viewFromItem renders a view's query as the FROM item every statement over the view
// selects from: the query in parentheses under the resource's name, its WITH clause
// lifted out to lead the statement, and the parameters the query binds. A parameter
// whose name starts with an underscore is refused: that namespace is the statement's
// own.
func viewFromItem(res accesstypes.Resource, view View) (withClause, item string, params map[string]any, err error) {
	query, params := view.Subquery()
	for name := range params {
		if strings.HasPrefix(name, "_") {
			return "", "", nil, errors.Newf("Subquery params for %s can not start with an _", res)
		}
	}
	withClause, query = extractWithClause(query)

	// newlines before final parenthesis is necessary to combat any trailing comments
	return withClause, fmt.Sprintf("(%s\n) AS %s", query, res), params, nil
}

// RequiredPermission returns the permission required to execute the query.
func (q *QuerySet[Resource]) RequiredPermission() accesstypes.Permission {
	return q.requiredPermission
}

// Scope returns the permission scope the query is checked in: the request's tenant
// domain for a domain-scoped resource, the global scope otherwise. It is set by
// EnableUserPermissionEnforcement, which every generated handler runs at decode, so
// application query logic — a computed resource's List and Read — partitions its
// rows on the same value the permission check ran against.
func (q *QuerySet[Resource]) Scope() accesstypes.Scope {
	return q.scope
}

// User returns the identity the permission check ran as: the session's user, the
// viewed person under a view-as session, or the real actor under an act-as-role
// session. A computed resource's List or Read function reads it to yield the caller's
// own row without reaching into the session; empty when no check was bound.
func (q *QuerySet[Resource]) User() accesstypes.User {
	if q.userPermissions == nil {
		return ""
	}

	return q.userPermissions.User()
}

// Permitted reports whether the request's own gate admits the query: the required
// permission is granted, or granted under a condition, on the resource in the scope
// the decode bound, against the environment it sampled. It asks the same question the
// read asks of the resource before it touches a field, so a live subscription written
// on its answer is written exactly for a request the read would not refuse at the
// gate; the field and row rules still run when the query does. A QuerySet bound to no
// permissions is not permitted.
func (q *QuerySet[Resource]) Permitted(ctx context.Context) (bool, error) {
	if q.userPermissions == nil {
		return false, nil
	}
	if q.across != nil {
		return false, errors.Newf("resource.QuerySet.Permitted(): the %s query is a list across tenants, which no one scope gates; QuerySet.TenantsListed answers the tenants it reads", q.Resource())
	}
	decisions, err := q.userPermissions.Check(ctx, q.env, q.scope, q.requiredPermission, q.Resource())
	if err != nil {
		return false, errors.Wrap(err, "resource.UserPermissions.Check()")
	}

	return len(decisions.DeniedResources()) == 0, nil
}

// ReturnAccessibleFields configures the QuerySet to automatically include all fields
// the user has access to if no specific fields are requested.
func (q *QuerySet[Resource]) ReturnAccessibleFields(b bool) *QuerySet[Resource] {
	q.returnAccessibleFields = b

	return q
}

// EnableUserPermissionEnforcement enables the checking of user permissions for the QuerySet,
// evaluating requiredPermission for the user in the given scope partition.
//
// An enforced QuerySet is single-shot: it binds the user (via userPermissions) and the
// scope for a single operation's evaluation. Build a new QuerySet per operation; never
// reuse one across requests or scopes.
func (q *QuerySet[Resource]) EnableUserPermissionEnforcement(rSet *Set[Resource], userPermissions UserPermissions, scope accesstypes.Scope, requiredPermission accesstypes.Permission) *QuerySet[Resource] {
	q.resourceSet = rSet
	q.userPermissions = userPermissions
	q.scope = scope
	q.requiredPermission = requiredPermission

	return q
}

// checkPermissions runs the read's own permission gates and, when the request
// opted into the capability envelope, the advisory capability checks — all
// against the same environment.
func (q *QuerySet[Resource]) checkPermissions(ctx context.Context, dbType DBType) error {
	if q.armError != nil {
		return q.armError
	}
	if q.across != nil {
		// A list across tenants runs each tenant's checks; a set that came to one
		// tenant is that tenant's own list and runs its checks below.
		one, err := q.decideAcrossTenants(ctx, dbType)
		if err != nil || !one {
			return err
		}
	}
	if err := q.checkReadPermissions(ctx, dbType); err != nil {
		return err
	}

	return q.checkCapabilityPermissions(ctx)
}

// checkResourcePermission asks one thing of an armed set: whether the caller holds the
// permission it is armed for on the resource at all, with a condition or without. It
// says nothing of fields or rows. It is the gate an update-or-create passes before its
// row is looked for (patch_fork.go), so the answer a caller with no such grant gets is
// the same whether or not the row is there. A set that is not armed passes.
func (q *QuerySet[Resource]) checkResourcePermission(ctx context.Context) error {
	if q.armError != nil {
		return q.armError
	}
	if q.resourceSet == nil {
		return nil
	}
	decisions, err := q.userPermissions.Check(q.checkContext(ctx), q.env, q.scope, q.requiredPermission, q.resourceSet.BaseResource())
	if err != nil {
		return errors.Wrap(err, "resource.UserPermissions.Check()")
	}
	if denied := decisions.DeniedResources(); len(denied) > 0 {
		return NotPermitted(errors.Newf("scope (%s), user (%s) does not have (%s) on %s", q.scope, q.userPermissions.User(), q.requiredPermission, denied), q.requiredPermission, denied...)
	}

	return nil
}

// checkContext is the context an armed set asks for its permission on the resource
// with. A create or an update says which fields it sets (withWrittenFields), all of
// them, so a session whose mask keeps one field of a record out of a refused class is
// kept the write that sets that field alone and refused every other. Any other check
// says nothing.
func (q *QuerySet[Resource]) checkContext(ctx context.Context) context.Context {
	if q.resourceSet == nil || (q.requiredPermission != accesstypes.Create && q.requiredPermission != accesstypes.Update) {
		return ctx
	}
	fields := q.Fields()
	if len(fields) == 0 {
		return ctx
	}
	written := make([]accesstypes.Resource, len(fields))
	for i, field := range fields {
		written[i] = q.resourceSet.Resource(field)
	}

	return withWrittenFields(ctx, q.resourceSet.BaseResource(), written)
}

func (q *QuerySet[Resource]) checkReadPermissions(ctx context.Context, dbType DBType) error {
	if q.resourceSet != nil {
		decisions, err := q.userPermissions.Check(q.checkContext(ctx), q.env, q.scope, q.requiredPermission, q.resourceSet.BaseResource())
		if err != nil {
			return errors.Wrap(err, "resource.UserPermissions.Check()")
		}
		if denied := decisions.DeniedResources(); len(denied) > 0 {
			return NotPermitted(errors.Newf("scope (%s), user (%s) does not have (%s) on %s", q.scope, q.userPermissions.User(), q.requiredPermission, denied), q.requiredPermission, denied...)
		}
		q.carryConditionalDecisions(decisions)

		if err := q.checkNameGrants(ctx); err != nil {
			return err
		}
		if err := q.closeDeclaredOrder(ctx); err != nil {
			return err
		}
		if err := q.checkQueryFieldsReadable(ctx, q.resourceSet, q.userPermissions); err != nil {
			return err
		}
		if err := q.refuseQueriedName(refusedHere); err != nil {
			return err
		}
		if err := q.checkSearchFieldsReadable(ctx); err != nil {
			return err
		}
	}

	fields := q.Fields()

	if len(fields) == 0 && q.returnAccessibleFields {
		return q.addAccessibleFields(ctx, dbType)
	}

	if q.resourceSet != nil {
		resources := make([]accesstypes.Resource, 0, len(fields)+1)

		// A name asked for as a column is read under the grant on its id field,
		// and under its own (refuseNamedColumns).
		for _, fieldName := range append(slices.Clone(fields), q.shownNameKeys()...) {
			if q.resourceSet.PermissionRequired(fieldName, q.requiredPermission) {
				resources = append(resources, q.resourceSet.Resource(fieldName))
			}
		}

		// A conditional grant is a grant: explicitly requested fields it covers
		// pass this gate, and their conditions ride the set. Only a field no
		// grant covers at all is Forbidden.
		decisions, err := q.userPermissions.Check(ctx, q.env, q.scope, q.requiredPermission, resources...)
		if err != nil {
			return errors.Wrap(err, "resource.UserPermissions.Check()")
		}
		if denied := decisions.DeniedResources(); len(denied) > 0 {
			return NotPermitted(errors.Newf("scope (%s), user (%s) does not have (%s) on %s", q.scope, q.userPermissions.User(), q.requiredPermission, denied), q.requiredPermission, denied...)
		}
		q.carryConditionalDecisions(decisions)

		return q.refuseNamedColumns(refusedHere)
	}

	return nil
}

// queryFields returns the fields the request orders or filters by, each once. A
// name the request orders by counts as the id field it stands beside, whose
// grant covers it.
func (q *QuerySet[Resource]) queryFields() []accesstypes.Field {
	fields := make([]accesstypes.Field, 0, len(q.sortFields)+len(q.filterFields))
	for _, sf := range q.sortFields {
		if field := q.grantField(accesstypes.Field(sf.Field)); !slices.Contains(fields, field) {
			fields = append(fields, field)
		}
	}
	for _, field := range q.filterFields {
		if !slices.Contains(fields, field) {
			fields = append(fields, field)
		}
	}

	return fields
}

// queryColumns returns the fields whose columns the statement names outside
// the select list: the read order (the request's sort or the declared default,
// then the key), the filter's fields, the search box's fields that survived
// the read checks, and the id field of each name the statement looks up (a
// name it orders by or returns), each once.
func (q *QuerySet[Resource]) queryColumns() []accesstypes.Field {
	order := q.Order()
	fields := make([]accesstypes.Field, 0, len(order)+len(q.filterFields)+len(q.searchFields))
	for _, sf := range order {
		if field := q.grantField(accesstypes.Field(sf.Field)); !slices.Contains(fields, field) {
			fields = append(fields, field)
		}
	}
	for _, field := range q.filterFields {
		if !slices.Contains(fields, field) {
			fields = append(fields, field)
		}
	}
	for _, field := range q.activeSearchFields() {
		if !slices.Contains(fields, field) {
			fields = append(fields, field)
		}
	}
	for _, field := range q.shownNameKeys() {
		if !slices.Contains(fields, field) {
			fields = append(fields, field)
		}
	}

	return fields
}

// checkQueryFieldsReadable refuses a sort or filter over a field the caller
// cannot read at all. A denied field would let the caller infer its values
// from the order or the membership of the result. A conditionally granted
// field passes: the query runs over the visible projection, where a masked
// cell is NULL (see read_rendering.go), so its decision is carried for the
// rendering. The exempt primary key follows the resource-level grant already
// checked.
func (q *QuerySet[Resource]) checkQueryFieldsReadable(ctx context.Context, rSet *Set[Resource], userPermissions UserPermissions) error {
	decisions, fields, err := q.queryFieldDecisions(ctx, rSet, userPermissions, q.queryFields())
	if err != nil {
		return err
	}
	for _, qf := range fields {
		if decisions[qf.res].IsDenied() {
			return httpio.NewForbiddenMessageWithError(
				errors.Newf("scope (%s), user (%s) cannot sort or filter on %s: (%s) on %s is denied", q.scope, userPermissions.User(), q.jsonName(qf.field), q.requiredPermission, qf.res),
				mayNotAskBy(bySortOrFilter, qf.res, refusedHere),
			)
		}
	}
	q.carryConditionalDecisions(decisions)

	return nil
}

// checkQueryFieldsGranted is the computed resource's readability rule: a sort or filter
// field, and a field the search box searches, needs the caller's grant with no condition,
// or under the very condition the list's own rows are held under (rows). The handler
// orders, filters and searches the body's rows by the field's real values and no statement
// renders a visible projection over them; a row that fails the list's condition is dropped
// before any of them reads it (Collect), so under that same condition a field is read only
// on rows the caller is shown. Two conditions are the same where the engine's folded
// decisions spell the same text. A field held under any other condition is refused.
func (q *QuerySet[Resource]) checkQueryFieldsGranted(ctx context.Context, rSet *Set[Resource], userPermissions UserPermissions, rows condition.Expr) error {
	queried := q.queryFields()
	fields := slices.Clone(queried)
	for _, field := range q.searchFields {
		if !slices.Contains(fields, field) {
			fields = append(fields, field)
		}
	}
	decisions, checked, err := q.queryFieldDecisions(ctx, rSet, userPermissions, fields)
	if err != nil {
		return err
	}
	for _, qf := range checked {
		held, err := heldLikeRows(qf.res, decisions[qf.res], rows)
		if err != nil {
			return err
		}
		if !held {
			verb, how := "sort or filter on", bySortOrFilter
			if !slices.Contains(queried, qf.field) {
				verb, how = "search", bySearch
			}

			return httpio.NewForbiddenMessageWithError(
				errors.Newf(
					"scope (%s), user (%s) cannot %s %s: (%s) on %s must be granted unconditionally, or under the condition the list's own rows are held under",
					q.scope, userPermissions.User(), verb, q.jsonName(qf.field), q.requiredPermission, qf.res,
				),
				mayNotAskBy(how, qf.res, refusedHere),
			)
		}
	}

	return nil
}

// heldLikeRows reports whether the handler may read a field by its decision: granted with
// no condition, or held under the very condition the list's own rows are held under (rows,
// nil where the list is granted with none), the two spelled as the same text.
func heldLikeRows(res accesstypes.Resource, decision accesstypes.Decision, rows condition.Expr) (bool, error) {
	switch {
	case decision.IsGranted():
		return true, nil
	case rows == nil || !decision.IsConditional():
		return false, nil
	}
	held, err := conditionalExpr(res, decision)
	if err != nil {
		return false, err
	}

	return held.String() == rows.String(), nil
}

// settleDeclaredOrder is the computed resource's rule for its declared order,
// where the request states no sort. A field of the order the caller may not read
// is left out of the caller's order, and the list comes in the order of the
// order's other terms, then the key. A field the caller holds under a condition
// stays, and its condition is kept on the plan (rowConditions.order): the handler
// sorts a row by the field's value where the condition holds for the row, and as a
// row with no value where it does not (Collect). Nothing is refused: the caller
// asked for no sort. The order kept is a new slice, since the one the query set
// was given is the decoder's own, shared by every request.
func (q *QuerySet[Resource]) settleDeclaredOrder(ctx context.Context, rSet *Set[Resource], userPermissions UserPermissions, plan *rowConditions) error {
	fields := q.declaredOrderFields()
	if len(fields) == 0 {
		return nil
	}
	decisions, decided, err := q.queryFieldDecisions(ctx, rSet, userPermissions, fields)
	if err != nil {
		return err
	}
	kept := make([]SortField, 0, len(q.defaultOrder))
	for _, sf := range q.defaultOrder {
		field := q.grantField(accesstypes.Field(sf.Field))
		if at := slices.IndexFunc(decided, func(qf queryField) bool { return qf.field == field }); at >= 0 {
			res := decided[at].res
			switch decision := decisions[res]; {
			case decision.IsGranted():
			case decision.IsConditional():
				expr, err := conditionalExpr(res, decision)
				if err != nil {
					return err
				}
				plan.order = append(plan.order, fieldCondition{field: accesstypes.Field(sf.Field), expr: expr})
			default:
				continue
			}
		}
		kept = append(kept, sf)
	}
	if len(kept) == 0 {
		// An order with no term left is still the key's: Order() appends the
		// key to an order it is given, and to no empty one.
		for _, key := range q.keyFields {
			kept = append(kept, SortField{Field: string(key), Direction: SortAscending})
		}
	}
	q.defaultOrder = kept

	return nil
}

// queryField pairs a grant-bearing sort or filter field with its resource.
type queryField struct {
	field accesstypes.Field
	res   accesstypes.Resource
}

// queryFieldDecisions checks the grant-bearing fields among the given ones in one
// call and returns the decisions with the fields in request order, so a
// refusal names the first offending field.
func (q *QuerySet[Resource]) queryFieldDecisions(ctx context.Context, rSet *Set[Resource], userPermissions UserPermissions, candidates []accesstypes.Field) (accesstypes.Decisions, []queryField, error) {
	var fields []queryField
	var resources []accesstypes.Resource
	for _, field := range candidates {
		if rSet.PermissionRequired(field, q.requiredPermission) {
			res := rSet.Resource(field)
			fields = append(fields, queryField{field: field, res: res})
			resources = append(resources, res)
		}
	}
	if len(resources) == 0 {
		return nil, nil, nil
	}

	decisions, err := userPermissions.Check(ctx, q.env, q.scope, q.requiredPermission, resources...)
	if err != nil {
		return nil, nil, errors.Wrap(err, "resource.UserPermissions.Check()")
	}

	return decisions, fields, nil
}

// RequestCapabilities asks the read to evaluate per-row write affordances for
// perms and attach them under the reserved capability property (§13). The
// supported permissions are Update (a positive list of editable JSON field
// names), Delete (a boolean), and Execute (a positive list of the RPC methods
// whose declared transitions apply to the row). The answers are advisory
// hints for the UI; enforcement stays with the write stages.
func (q *QuerySet[Resource]) RequestCapabilities(perms ...accesstypes.Permission) {
	q.capabilities = perms
}

// carryConditionalDecisions records the Conditional decisions from one Check
// call on the QuerySet for the E-phase condition lowering.
func (q *QuerySet[Resource]) carryConditionalDecisions(decisions accesstypes.Decisions) {
	for res, decision := range decisions {
		if !decision.IsConditional() {
			continue
		}
		if q.conditionalDecisions == nil {
			q.conditionalDecisions = accesstypes.Decisions{}
		}
		q.conditionalDecisions[res] = decision
	}
}

// requestable reports whether a field can be requested by a client. A field outside the
// requestable set (e.g. excluded from the request type with json:"-") can never be
// requested explicitly, so it must not be returned by default either. A nil set (the
// QuerySet was not built by a QueryDecoder) places no restriction.
func (q *QuerySet[Resource]) requestable(field accesstypes.Field) bool {
	return q.requestableFields == nil || slices.Contains(q.requestableFields, field)
}

func (q *QuerySet[Resource]) addAccessibleFields(ctx context.Context, dbType DBType) error {
	fields := make([]accesstypes.Field, 0, q.rMeta.DBFieldCount(dbType))

	if q.resourceSet != nil {
		// A candidate with a zero resource is exempt (the perm:"-" primary-key marker,
		// whose readability follows the resource-level grant already checked above) or
		// json-hidden; every other requestable field is registered, and those candidates
		// are evaluated in a single set-oriented Check call.
		type candidate struct {
			field accesstypes.Field
			res   accesstypes.Resource
		}

		candidates := make([]candidate, 0, q.rMeta.DBFieldCount(dbType))
		resources := make([]accesstypes.Resource, 0, q.rMeta.DBFieldCount(dbType))

		for _, field := range q.rMeta.DBFields(dbType) {
			if !q.requestable(field) {
				continue
			}

			if !q.resourceSet.PermissionRequired(field, q.RequiredPermission()) {
				candidates = append(candidates, candidate{field: field})
			} else {
				res := q.resourceSet.Resource(field)
				candidates = append(candidates, candidate{field: field, res: res})
				resources = append(resources, res)
			}
		}

		// The default projection is every field some grant mentions: Granted and
		// Conditional candidates are included (a blocked cell is the rendering's
		// job, not the projection's), Denied candidates are filtered out.
		var decisions accesstypes.Decisions
		if len(resources) > 0 {
			var err error
			decisions, err = q.userPermissions.Check(ctx, q.env, q.scope, q.requiredPermission, resources...)
			if err != nil {
				return errors.Wrap(err, "resource.UserPermissions.Check()")
			}
			q.carryConditionalDecisions(decisions)
		}

		for _, c := range candidates {
			if c.res == "" || !decisions[c.res].IsDenied() {
				fields = append(fields, c.field)
			}
		}
	} else {
		// If we don't have a resourceSet, return all requestable fields
		for _, field := range q.rMeta.DBFields(dbType) {
			if q.requestable(field) {
				fields = append(fields, field)
			}
		}
	}

	for _, field := range fields {
		q.AddField(field)
	}
	q.showNamesOf(fields)

	return nil
}

// AddField adds a field to be returned by the query. A secret field brings its row's
// primary key with it (the generated SecretContext): the stored bytes open on the key,
// and the row's generated Open method takes the key from the row, so a row read for its
// secret alone would open on no key at all.
func (q *QuerySet[Resource]) AddField(field accesstypes.Field) *QuerySet[Resource] {
	q.addField(field)
	if q.rMeta.secret(field) {
		for _, key := range q.rMeta.secretContext {
			q.addField(key)
		}
	}

	return q
}

// addField adds the field alone, once: what a patch lists the fields it sets with.
func (q *QuerySet[Resource]) addField(field accesstypes.Field) {
	if !slices.Contains(q.fields, field) {
		q.fields = append(q.fields, field)
	}
}

// Fields returns the list of fields to be returned by the query.
func (q *QuerySet[Resource]) Fields() []accesstypes.Field {
	return q.fields
}

// SetKey sets a primary key field and value for the query's WHERE clause.
func (q *QuerySet[Resource]) SetKey(field accesstypes.Field, value any) {
	q.keys.Set(field, value)
}

// Key retrieves the value of a primary key field.
func (q *QuerySet[Resource]) Key(field accesstypes.Field) any {
	return q.keys.Get(field)
}

// Len returns the number of fields to be returned by the query.
func (q *QuerySet[Resource]) Len() int {
	return len(q.fields)
}

// KeySet returns the KeySet containing the primary key(s) for the resource.
func (q *QuerySet[Resource]) KeySet() KeySet {
	return q.keys.KeySet()
}

// Order returns the total order the list is read in: the request's sort fields,
// or the resource's declared order when the request states none, followed by the
// primary-key fields not already named, ascending, so a keyset cursor walks a
// total order. With neither a sort nor a declared order the list is not sorted:
// Order answers nothing, the statement carries no ORDER BY and its rows arrive in
// the database's own order, and a computed list keeps the order its body yielded.
// A decoded request reaches that state only as a whole list, limit=all or a
// key-less list, in one response; a paged request with no order is refused at
// decode (QueryDecoder.requireOrder). A key-less list has no key fields to append,
// so its order is exactly the sort or the declared default. On a hand-built
// QuerySet it is exactly the sort the caller set.
func (q *QuerySet[Resource]) Order() []SortField {
	order := q.sortFields
	if len(order) == 0 {
		order = q.defaultOrder
	}
	if len(order) == 0 {
		return nil
	}
	order = slices.Clone(order)
	for _, key := range q.keyFields {
		if !slices.ContainsFunc(order, func(sf SortField) bool { return sf.Field == string(key) }) {
			order = append(order, SortField{Field: string(key), Direction: SortAscending})
		}
	}

	return order
}

// readOrder is the order the statement reads rows in: the total order, or its
// reverse when the request walks back to the previous page, whose rows the
// handler reverses again before encoding.
func (q *QuerySet[Resource]) readOrder() []SortField {
	if q.cursor != nil && q.cursor.Direction == pagePrev {
		return flipped(q.Order())
	}

	return q.Order()
}

// orderColumn is one read-order term as the statement names it: the quoted
// column or its visible-projection override, and whether the term can be NULL.
type orderColumn struct {
	sql      string
	nullable bool
	meta     dbFieldMetadata
}

// orderColumn resolves one sort field to the expression the statement orders
// and pages by. A conditional field with a query override sorts on the override
// and is nullable regardless of its Go type: its masked cells are NULL. A name
// field sorts on its lookup, text that is NULL where the id points to no row.
func (q *QuerySet[Resource]) orderColumn(dbType DBType, rendered *renderedReadConditions, sf SortField) (orderColumn, error) {
	if _, isName := q.requestName(accesstypes.Field(sf.Field)); isName {
		lookup := rendered.nameLookup(accesstypes.Field(sf.Field))
		if lookup == "" {
			return orderColumn{}, errors.Newf("sort field '%s' is a name the statement did not look up", sf.Field)
		}

		return orderColumn{sql: lookup, nullable: true, meta: dbFieldMetadata{fieldType: reflect.TypeFor[string]()}}, nil
	}
	dbField, ok := q.rMeta.dbFieldMap(dbType)[accesstypes.Field(sf.Field)]
	if !ok {
		return orderColumn{}, errors.Newf("sort field '%s' not found in resource metadata for query", sf.Field)
	}
	if override := rendered.queryOverride(accesstypes.Field(sf.Field)); override != "" {
		return orderColumn{sql: override, nullable: true, meta: dbField}, nil
	}

	var quoted string
	switch dbType {
	case SpannerDBType:
		quoted = fmt.Sprintf("%#q", dbField.ColumnName)
	case PostgresDBType:
		quoted = fmt.Sprintf(`"%s"`, dbField.ColumnName)
	default:
		return orderColumn{}, errors.Newf("unsupported dbType for sorting: %s", dbType)
	}

	return orderColumn{sql: quoted, nullable: isNullableType(dbField.fieldType), meta: dbField}, nil
}

// withClosedOrder writes, in the place of each field of the declared order the
// person may not read (closeDeclaredOrder), a term that is NULL on every row:
// CASE WHEN FALSE THEN <column> END, the text a list across tenants writes for a
// field no tenant of its set shows. The order, the cursor's predicate and the
// cursor's copy of the term read it as they read any visible projection
// (orderColumn, cursorColumnItems), so the term stays in the order and the
// cursor, and the rows come in the order of the order's other terms. It makes
// the statement's rendering where the read rendered none, and leaves it as it is
// where no field is closed.
func (q *QuerySet[Resource]) withClosedOrder(dbType DBType, rendered *renderedReadConditions) (*renderedReadConditions, error) {
	if len(q.closedOrder) == 0 {
		return rendered, nil
	}

	gen, err := loweredSQLGenerator(dbType)
	if err != nil {
		return nil, err
	}
	if rendered == nil {
		rendered = &renderedReadConditions{}
	}
	if rendered.queryOverrides == nil {
		rendered.queryOverrides = make(map[accesstypes.Field]string)
	}
	if rendered.queryConditions == nil {
		rendered.queryConditions = make(map[accesstypes.Field]string)
	}
	dbFields := q.rMeta.dbFieldMap(dbType)
	for _, sf := range q.defaultOrder {
		field := accesstypes.Field(sf.Field)
		if _, closed := q.closedOrder[field]; !closed {
			continue
		}
		dbField, ok := dbFields[field]
		if !ok {
			return nil, errors.Newf("declared order field %s not found in db struct", field)
		}
		rendered.queryOverrides[field] = "CASE WHEN " + sqlFalse + " THEN " + gen.quoteIdentifier(dbField.ColumnName) + " END"
		rendered.queryConditions[field] = sqlFalse
	}

	return rendered, nil
}

// buildOrderByClause renders the ORDER BY for the QuerySet's read order: each
// term is the column with its direction and nothing else. A nullable column
// takes the database's own NULL placement — Spanner sorts NULL first ascending
// and last descending, PostgreSQL the reverse — so an index on the column serves
// the sort; the cursor predicate follows the same placement (nullsFirst).
func (q *QuerySet[Resource]) buildOrderByClause(dbType DBType, rendered *renderedReadConditions) (string, error) {
	order := q.readOrder()
	orderByParts := make([]string, 0, len(order))
	for _, sf := range order {
		column, err := q.orderColumn(dbType, rendered, sf)
		if err != nil {
			return "", err
		}

		orderByParts = append(orderByParts, orderTermSQL(column.sql, sf.Direction))
	}
	if len(orderByParts) == 0 {
		return "", nil
	}

	return "ORDER BY " + strings.Join(orderByParts, ", "), nil
}

// cursorPredicate renders the request cursor's position as a predicate over the
// read order: the rows strictly after the boundary row. Empty on a first page.
func (q *QuerySet[Resource]) cursorPredicate(dbType DBType, registry *paramRegistry, rendered *renderedReadConditions) (string, error) {
	if q.cursor == nil {
		return "", nil
	}

	order := q.readOrder()
	if len(q.cursor.Keys) != len(order) {
		return "", errInvalidCursor
	}

	terms := make([]cursorTerm, 0, len(order))
	for i, sf := range order {
		column, err := q.orderColumn(dbType, rendered, sf)
		if err != nil {
			return "", err
		}
		terms = append(terms, cursorTerm{
			column:     column.sql,
			direction:  sf.Direction,
			nullable:   column.nullable,
			nullsFirst: nullsFirst(dbType, sf.Direction),
			fieldType:  column.meta.fieldType,
			boundary:   q.cursor.Keys[i],
		})
	}

	predicate, err := renderCursorPredicate(terms, registry)
	if err != nil {
		return "", errors.Wrap(err, "renderCursorPredicate()")
	}

	return predicate, nil
}

// orderTermSQL renders one ORDER BY term: the column with its direction. No
// NULL placement is stated, so a nullable column sorts where its database puts
// NULL by default and an index on the column can serve the order.
func orderTermSQL(column string, direction SortDirection) string {
	if direction == SortDescending {
		return column + " DESC"
	}

	return column + " ASC"
}

// isNullableType reports whether a resource field's Go type can hold a database
// NULL: a pointer, or one of the Null* wrapper structs (spanner.NullString,
// impulse.NullUUID, …), recognized by their Valid flag.
func isNullableType(t reflect.Type) bool {
	if t == nil {
		return false
	}
	switch t.Kind() {
	case reflect.Pointer, reflect.Interface:
		return true
	case reflect.Struct:
		valid, ok := t.FieldByName("Valid")

		return ok && valid.Type.Kind() == reflect.Bool
	default:
		return false
	}
}

// fieldColumnMetadata pairs a projected field with its database metadata.
type fieldColumnMetadata struct {
	field accesstypes.Field
	meta  dbFieldMetadata
}

// orderedDBFields returns the projected fields with their database metadata,
// in struct declaration order — the projection order of every select list.
func (q *QuerySet[Resource]) orderedDBFields(dbType DBType) ([]fieldColumnMetadata, error) {
	fieldColumns := make([]fieldColumnMetadata, 0, q.Len())
	for _, field := range q.Fields() {
		dbField, ok := q.rMeta.dbFieldMap(dbType)[field]
		if !ok {
			return nil, errors.Newf("field %s not found in db struct", field)
		}

		fieldColumns = append(fieldColumns, fieldColumnMetadata{field: field, meta: dbField})
	}
	sort.Slice(fieldColumns, func(i, j int) bool {
		return fieldColumns[i].meta.index < fieldColumns[j].meta.index
	})

	return fieldColumns, nil
}

// selectList renders the statement's select list and reports the sort keys it
// selects a second time for the cursor.
func (q *QuerySet[Resource]) selectList(dbType DBType, rendered *renderedReadConditions, capChecksItem string) (Columns, []cursorColumn, error) {
	cursorItems, cursorColumns, err := q.cursorColumnItems(dbType, rendered)
	if err != nil {
		return "", nil, errors.Wrap(err, "QuerySet.cursorColumnItems()")
	}

	columns, err := q.columns(dbType, rendered, capChecksItem, cursorItems)
	if err != nil {
		return "", nil, errors.Wrap(err, "QuerySet.Columns()")
	}

	return columns, cursorColumns, nil
}

// columns returns the select list for the fields the user has access to view.
// With no rendered conditions it is the plain column list; conditionally
// granted columns render as their CASE, and the reserved masked-names column
// is appended when any CASE survives pruning, then the capability checks and
// the cursor's copies of the sort keys the row data will not carry.
func (q *QuerySet[Resource]) columns(dbType DBType, rendered *renderedReadConditions, capChecksItem string, cursorItems []string) (Columns, error) {
	fieldColumns, err := q.orderedDBFields(dbType)
	if err != nil {
		return "", err
	}

	columns := make([]string, 0, len(fieldColumns)+2+len(cursorItems))
	for _, fieldColumn := range fieldColumns {
		if rendered != nil {
			if override, ok := rendered.overrides[fieldColumn.field]; ok {
				columns = append(columns, override)

				continue
			}
		}
		switch dbType {
		case SpannerDBType:
			columns = append(columns, fieldColumn.meta.ColumnName)
		case PostgresDBType:
			columns = append(columns, fmt.Sprintf(`"%s"`, fieldColumn.meta.ColumnName))
		default:
			return "", errors.Newf("unsupported dbType: %s", dbType)
		}
	}
	if rendered != nil && rendered.maskColumn != "" {
		columns = append(columns, rendered.maskColumn)
	}
	if capChecksItem != "" {
		columns = append(columns, capChecksItem)
	}
	columns = append(columns, cursorItems...)

	return Columns(strings.Join(columns, ", ")), nil
}

// cursorColumnPrefix begins the reserved alias a sort key's cursor copy is
// selected under, followed by the column name. The cursor reads its boundary
// keys from the row the statement yields, and Row.Data carries exactly what
// the request selected: a sort key outside the columns projection (the primary
// key included) is not in it at all, and a positional key's masked cell
// arrives as its filler. Each such key is selected a second time under the
// alias, so the cursor carries the value the statement ordered by. Generation
// rejects resource columns that would collide with the prefix. The readers
// scan the alias into the Row envelope, never into the data, and the wire
// encoder never sees it.
const cursorColumnPrefix = "zzCursor"

// cursorColumn is one sort key the statement selects a second time for the
// cursor: the field, the alias its value arrives under, the Go type the reader
// scans it into, and whether the item can yield NULL where the type cannot
// (the visible-projection CASE of a concealing key).
type cursorColumn struct {
	field     accesstypes.Field
	alias     string
	fieldType reflect.Type
	nullable  bool
}

// cursorColumnItems renders the hidden select items a paged statement needs
// for its cursor, one per sort key whose value the row data will not carry:
// every key outside the projection, and a positional key whose select item is
// a CASE (its cell arrives as the filler). The item is the key's visible
// projection where the query renders one — the concealing CASE, NULL where the
// cell is masked — and the raw column otherwise; a positional key renders no
// override by declaration, so it selects raw. A statement that does not page
// issues no cursor and selects nothing extra; a key the projection shows
// unmasked, or whose CASE pruned, is read from the row data.
func (q *QuerySet[Resource]) cursorColumnItems(dbType DBType, rendered *renderedReadConditions) ([]string, []cursorColumn, error) {
	if q.page == nil {
		return nil, nil, nil
	}

	dbFields := q.rMeta.dbFieldMap(dbType)
	var items []string
	var columns []cursorColumn
	seen := make(map[accesstypes.Field]struct{})
	for _, sf := range q.Order() {
		field := accesstypes.Field(sf.Field)
		if _, dup := seen[field]; dup {
			continue
		}
		seen[field] = struct{}{}
		if _, isName := q.requestName(field); isName {
			// A name the list is ordered by is selected once, for the row and for
			// the cursor (nameItems).
			continue
		}
		if slices.Contains(q.Fields(), field) && !q.positionalCase(field, rendered) {
			continue
		}
		dbField, ok := dbFields[field]
		if !ok {
			return nil, nil, errors.Newf("sort field %s not found in db struct", field)
		}
		expr := rendered.queryOverride(field)
		nullable := expr != ""
		alias := cursorColumnPrefix + dbField.ColumnName
		switch dbType {
		case SpannerDBType:
			if expr == "" {
				expr = dbField.ColumnName
			}
			items = append(items, fmt.Sprintf("%s AS %s", expr, alias))
		case PostgresDBType:
			if expr == "" {
				expr = fmt.Sprintf(`"%s"`, dbField.ColumnName)
			}
			items = append(items, fmt.Sprintf(`%s AS "%s"`, expr, alias))
		default:
			return nil, nil, errors.Newf("unsupported dbType: %s", dbType)
		}
		columns = append(columns, cursorColumn{field: field, alias: alias, fieldType: dbField.fieldType, nullable: nullable})
	}

	return items, columns, nil
}

// positionalCase reports whether a projected sort key is a positional field
// whose select item is a CASE: its cell arrives as the filler where masked
// while the statement ordered by the raw column, so the cursor needs the raw
// value selected beside it.
func (q *QuerySet[Resource]) positionalCase(field accesstypes.Field, rendered *renderedReadConditions) bool {
	if rendered == nil || q.resourceSet == nil {
		return false
	}
	_, cased := rendered.overrides[field]

	return cased && q.resourceSet.Positional(field)
}

// filterColumnExpressions maps the filter's column names to their
// visible-projection overrides, for the SQL generator to consult where it
// renders a condition's column.
func (q *QuerySet[Resource]) filterColumnExpressions(dbType DBType, rendered *renderedReadConditions) (map[string]string, error) {
	if rendered == nil || len(rendered.queryOverrides) == 0 {
		return nil, nil
	}

	dbFields := q.rMeta.dbFieldMap(dbType)
	expressions := make(map[string]string, len(q.filterFields))
	for _, field := range q.filterFields {
		override := rendered.queryOverride(field)
		if override == "" {
			continue
		}
		dbField, ok := dbFields[field]
		if !ok {
			return nil, errors.Newf("filter field %s not found in db struct", field)
		}
		expressions[dbField.ColumnName] = override
	}

	return expressions, nil
}

// astWhereClause renders the filter tree as the statement's WHERE. query is the
// resource's FROM item and tenancy its tenancy predicate: a Spanner search box
// whose fields span several search indexes, or whose resource declares
// @searchAlso branches, cannot sit in one WHERE and reads the resource through
// one key set per term instead (search_render.go). The returned from is then
// the FROM item that replaces query, and the WHERE carries the rest of the
// filter; "" leaves the plain FROM. Such a box joins the rest of the filter
// with AND alone, since no key set stands for one side of an OR.
func (q *QuerySet[Resource]) astWhereClause(dbType DBType, filterAst ExpressionNode, rendered *renderedReadConditions, registry *paramRegistry, query, tenancy string) (*Statement, string, error) {
	expressions, err := q.filterColumnExpressions(dbType, rendered)
	if err != nil {
		return nil, "", err
	}
	gen, err := loweredSQLGenerator(dbType)
	if err != nil {
		return nil, "", err
	}
	gen.setColumnExpressions(expressions)

	fieldGrants, err := q.searchFieldGrants(dbType, rendered)
	if err != nil {
		return nil, "", err
	}
	branchGrants, err := q.searchBranchGrants(dbType, registry)
	if err != nil {
		return nil, "", err
	}
	gen.setSearchGrants(string(q.Resource()), fieldGrants, branchGrants)
	gen.acrossTenants = q.severalTenants() != nil
	nameFilters, err := q.nameFilters(dbType, filterAst, rendered, registry)
	if err != nil {
		return nil, "", err
	}
	gen.setNameFilters(nameFilters)

	params := make(map[string]any)
	residual := filterAst
	from := ""
	if dbType == SpannerDBType {
		if box := findSearchBox(filterAst); box != nil && box.Condition.search.needsKeySet() {
			split, rest, ok := splitSearchConjunct(filterAst)
			if !ok {
				return nil, "", httpio.NewBadRequestMessage("the search box over this resource searches several indexes, which are read through one key set per term, so it joins the rest of the filter with AND alone; move the box out of the OR")
			}
			set, err := gen.renderSearchKeySet(split.Condition.search, query, string(q.Resource()), tenancy)
			if err != nil {
				return nil, "", errors.Wrap(err, "sqlGenerator.renderSearchKeySet()")
			}
			if set.empty {
				return &Statement{SQL: "WHERE " + sqlFalse, Params: params}, "", nil
			}
			for _, param := range set.params {
				params[param.Name] = param.Value
			}
			from = set.from
			residual = rest
		}
	}

	// The key set and the residual filter share the generator's placeholder
	// counter, so the statement's parameters stay unique.
	sql, residualParams, err := gen.generateSQLRecursive(residual)
	if err != nil {
		return nil, "", errors.Wrap(err, "sqlGenerator.GenerateSQL()")
	}
	for _, param := range residualParams {
		params[param.Name] = param.Value
	}
	if sql != "" {
		// A filter whose top level is an OR is parenthesized: the tenancy, the
		// row-condition and the cursor predicates are appended with AND, which
		// would otherwise bind to its last alternative alone.
		if op, ok := residual.(*LogicalOpNode); ok && op.Operator == OperatorOr {
			sql = "(" + sql + ")"
		}
		sql = "WHERE " + sql
	}

	return &Statement{SQL: sql, Params: params}, from, nil
}

// where translates the the fields to database struct tags in databaseType when
// building the where clause. query and tenancy serve a filter's search box
// (astWhereClause); a key-set WHERE needs neither.
func (q *QuerySet[Resource]) where(dbType DBType, filterAst ExpressionNode, rendered *renderedReadConditions, registry *paramRegistry, query, tenancy string) (*Statement, string, error) {
	if filterAst != nil {
		return q.astWhereClause(dbType, filterAst, rendered, registry, query, tenancy)
	}

	parts := q.KeySet().Parts()
	if len(parts) == 0 {
		return &Statement{Params: map[string]any{}}, "", nil
	}

	builder := strings.Builder{}
	params := make(map[string]any, len(parts))
	for _, part := range parts {
		f, ok := q.rMeta.dbFieldMap(dbType)[part.Key]
		if !ok {
			return nil, "", errors.Newf("field %s not found in struct", part.Key)
		}
		switch dbType {
		case SpannerDBType:
			fmt.Fprintf(&builder, " AND `%s` = @_%s", f.ColumnName, strings.ToLower(f.ColumnName))
		case PostgresDBType:
			fmt.Fprintf(&builder, ` AND "%s" = @_%s`, f.ColumnName, strings.ToLower(f.ColumnName))
		default:
			return nil, "", errors.Newf("unsupported dbType: %s", dbType)
		}
		params["_"+strings.ToLower(f.ColumnName)] = part.Value
	}

	return &Statement{
		SQL:    "WHERE " + builder.String()[5:],
		Params: params,
	}, "", nil
}

// whereWithPredicates builds the WHERE clause and appends the lowered
// predicate fragments: the tenancy AND sits in the WHERE before the read
// rules' row predicate (design plan §06) — checked domain == filtered domain
// by construction. The second result is the FROM item a search box's key set
// replaces the resource's with, "" to keep it (astWhereClause).
func (q *QuerySet[Resource]) whereWithPredicates(dbType DBType, filterAst ExpressionNode, tenancy string, rendered *renderedReadConditions, cursorPredicate string, registry *paramRegistry, query string) (*Statement, string, error) {
	where, from, err := q.where(dbType, filterAst, rendered, registry, query, tenancy)
	if err != nil {
		return nil, "", errors.Wrap(err, "patcher.Where()")
	}

	predicates := []string{tenancy}
	if rendered != nil && rendered.rowPredicate != "" {
		predicates = append(predicates, rendered.rowPredicate)
	}
	// The cursor's position sits last: it narrows the rows the permission and
	// filter predicates admit to the page after the boundary.
	predicates = append(predicates, cursorPredicate)
	for _, predicate := range predicates {
		if predicate == "" {
			continue
		}
		if where.SQL == "" {
			where.SQL = "WHERE " + predicate
		} else {
			where.SQL += " AND " + predicate
		}
	}

	return where, from, nil
}

// stmt builds a SQL statement for the given database type from the QuerySet.
func (q *QuerySet[Resource]) stmt(dbType DBType) (*Statement, error) {
	filterAst, err := q.FilterAst(dbType)
	if err != nil {
		return nil, errors.Wrap(err, "QuerySet.FilterAst()")
	}

	if moreThan(1, q.KeySet().Len() != 0, filterAst != nil) {
		return nil, httpio.NewBadRequestMessage("cannot use multiple sources for WHERE clause together (e.g. QueryClause and KeySet)")
	}

	// The registry is statement-scoped: the read-condition fragments and the
	// tenancy predicate share it, so aliases and placeholders stay unique.
	registry := newParamRegistry()

	rendered, tenancy, err := q.renderedRead(dbType, registry)
	if err != nil {
		return nil, err
	}

	capPlan, capChecksItem, err := q.renderCapabilities(dbType, registry)
	if err != nil {
		return nil, errors.Wrap(err, "QuerySet.renderCapabilities()")
	}

	columns, cursorColumns, err := q.selectListWithNames(dbType, rendered, capChecksItem)
	if err != nil {
		return nil, err
	}
	// A list over several tenants selects each row's tenant last.
	tenantItem, err := q.tenantItem(dbType, registry)
	if err != nil {
		return nil, errors.Wrap(err, "QuerySet.tenantItem()")
	}
	if tenantItem != "" {
		columns += Columns(", " + tenantItem)
	}

	cursorPredicate, err := q.cursorPredicate(dbType, registry, rendered)
	if err != nil {
		return nil, errors.Wrap(err, "QuerySet.cursorPredicate()")
	}

	withClause, query, subqueryParams, err := q.query(dbType, registry, false, filterAst)
	if err != nil {
		return nil, err
	}

	where, from, err := q.whereWithPredicates(dbType, filterAst, tenancy, rendered, cursorPredicate, registry, query)
	if err != nil {
		return nil, err
	}
	if from != "" {
		query = from
	}
	// The names read from a view that the list is ordered by are read once, as the
	// row of names beside each row (withNameLookups).
	query, err = rendered.namesRowFrom(dbType, query)
	if err != nil {
		return nil, err
	}

	orderByClause, limitClause, err := q.pageClauses(dbType, rendered)
	if err != nil {
		return nil, err
	}

	if err := q.mergeStatementParams(where, subqueryParams, registry, capPlan); err != nil {
		return nil, err
	}

	sql := fmt.Sprintf(`
			%s
			SELECT
				%s
			FROM %s
			%s
			%s
			%s`, withClause, columns, query, where.SQL, orderByClause, limitClause,
	)

	resolvedSQL, err := substituteSQLParams(where.SQL, where.Params)
	if err != nil {
		return nil, errors.Wrap(err, "failed to substitute SQL params for resolvedWhereClause")
	}

	stmt := &Statement{
		resolvedWhereClause: resolvedSQL,
		SQL:                 sql,
		Params:              where.Params,
		capabilityPlan:      capPlan,
		cursorColumns:       cursorColumns,
		optimizerVersion:    q.optimizerVersion(dbType, filterAst),
	}
	if rendered != nil && rendered.maskColumn != "" {
		stmt.maskedNamesColumn = maskedNamesColumnName
	}
	q.stampTenant(stmt)

	return stmt, nil
}

// renderedRead renders what a statement reads under the person's grants: the read
// predicates (readPredicates), then the name lookups (withNameLookups), then the
// declared order's closed terms (withClosedOrder), each over the one before.
func (q *QuerySet[Resource]) renderedRead(dbType DBType, registry *paramRegistry) (*renderedReadConditions, string, error) {
	rendered, tenancy, err := q.readPredicates(dbType, registry)
	if err != nil {
		return nil, "", err
	}
	rendered, err = q.withNameLookups(dbType, rendered, registry)
	if err != nil {
		return nil, "", errors.Wrap(err, "QuerySet.withNameLookups()")
	}
	rendered, err = q.withClosedOrder(dbType, rendered)
	if err != nil {
		return nil, "", errors.Wrap(err, "QuerySet.withClosedOrder()")
	}

	return rendered, tenancy, nil
}

// mergeStatementParams folds the subquery's parameters, the registry's and those of the
// capability plan's TenantsToEnter query into the WHERE clause's, refusing a name two of
// them bind.
func (q *QuerySet[Resource]) mergeStatementParams(where *Statement, subqueryParams map[string]any, registry *paramRegistry, capPlan *capabilityPlan) error {
	for k := range subqueryParams {
		if _, ok := where.Params[k]; ok {
			return errors.Newf("named parameter collision: %s subquery and where clause both contain named parameter %q", q.Resource(), k)
		}

		where.Params[k] = subqueryParams[k]
	}
	if err := q.mergeRegistryParams(registry, where.Params); err != nil {
		return err
	}

	return q.mergeEnteringParams(where.Params, capPlan)
}

// optimizerVersion names the query optimizer version a statement runs under:
// searchOptimizerVersion on Spanner where the filter carries a search
// predicate, "" everywhere else so the database's own stands.
func (q *QuerySet[Resource]) optimizerVersion(dbType DBType, filterAst ExpressionNode) string {
	if dbType == SpannerDBType && hasSearchPredicate(filterAst) {
		return searchOptimizerVersion
	}

	return ""
}

// pageClauses renders the statement's ORDER BY and LIMIT.
func (q *QuerySet[Resource]) pageClauses(dbType DBType, rendered *renderedReadConditions) (orderByClause, limitClause string, err error) {
	orderByClause, err = q.buildOrderByClause(dbType, rendered)
	if err != nil {
		return "", "", errors.Wrap(err, "QuerySet.buildOrderByClause()")
	}
	limitClause, err = q.limitClause()
	if err != nil {
		return "", "", err
	}

	return orderByClause, limitClause, nil
}

// limitClause renders the statement's LIMIT. A decoded page fetches one row
// more than its size, so the handler learns whether a next page exists without
// a second query (Page.Add drops the extra row); limit=all fetches everything;
// a hand-built QuerySet reads exactly the limit it set. A cursor the decoder
// never bound to a scope fails closed here rather than silently serving the
// first page.
func (q *QuerySet[Resource]) limitClause() (string, error) {
	if q.page == nil {
		if q.limit != nil {
			return fmt.Sprintf("LIMIT %d", *q.limit), nil
		}

		return "", nil
	}
	if q.page.token != "" && q.cursor == nil {
		return "", errors.New("resource.QuerySet: the request carries a cursor that was never bound to a scope; decode with Decode, not DecodeWithoutPermissions")
	}
	if q.page.all {
		return "", nil
	}

	return fmt.Sprintf("LIMIT %d", q.page.size+1), nil
}

// bindCursor opens the request's cursor under the decoder's key and checks its
// fingerprint against the query being decoded: the resource, the checked scope,
// the filter, the total order, and the page size. A first page has nothing to
// bind. Every paged request carries an order (QueryDecoder.requireOrder), so a
// cursor always names a position in one.
func (q *QuerySet[Resource]) bindCursor(scope accesstypes.Scope) error {
	if q.page == nil || q.page.token == "" {
		return nil
	}
	if q.cursorKey == nil {
		return errors.New("resource.QuerySet: the request carries a cursor but the decoder has no cursor key; pass resource.NewCursorKey(cookieKey) to WithCursorKey")
	}
	c, err := q.cursorKey.open(q.page.token)
	if err != nil {
		return err
	}
	if c.Query != q.queryHash(scope) {
		return errInvalidCursor
	}
	q.cursor = &c

	return nil
}

// queryHash fingerprints this query for its cursors.
func (q *QuerySet[Resource]) queryHash(scope accesstypes.Scope) string {
	if q.across != nil {
		// A list across tenants is one walk whatever its set came to.
		return q.acrossQueryHash()
	}

	return queryHash(q.Resource(), scope, q.filterString, q.Order(), q.page.limitString())
}

// Count executes the query's WHERE under SELECT COUNT(*) and returns the number
// of rows it admits: the same filter, tenancy, and read-rule predicates as List,
// with no order, page, or cursor. The generated list handler runs it before the
// page query when the request asks count=true.
func (q *QuerySet[Resource]) Count(ctx context.Context, txn ReadOnlyTransaction) (int64, error) {
	r := newReader[Resource](txn)
	if err := q.checkPermissions(ctx, r.DBType()); err != nil {
		return 0, err
	}
	if q.readsNoTenant() {
		return 0, nil
	}

	stmt, err := q.countStmt(r.DBType())
	if err != nil {
		return 0, errors.Wrap(err, "QuerySet.countStmt()")
	}

	total, err := r.Count(ctx, stmt)
	if err != nil {
		return 0, errors.Wrapf(err, "Reader[%s].Count()", q.Resource())
	}

	return total, nil
}

// countStmt builds the COUNT(*) statement over the same WHERE as stmt.
func (q *QuerySet[Resource]) countStmt(dbType DBType) (*Statement, error) {
	filterAst, err := q.FilterAst(dbType)
	if err != nil {
		return nil, errors.Wrap(err, "QuerySet.FilterAst()")
	}

	registry := newParamRegistry()

	rendered, tenancy, err := q.readPredicates(dbType, registry)
	if err != nil {
		return nil, err
	}

	withClause, query, subqueryParams, err := q.query(dbType, registry, true, filterAst)
	if err != nil {
		return nil, err
	}

	where, from, err := q.whereWithPredicates(dbType, filterAst, tenancy, rendered, "", registry, query)
	if err != nil {
		return nil, err
	}
	if from != "" {
		query = from
	}

	for k := range subqueryParams {
		if _, ok := where.Params[k]; ok {
			return nil, errors.Newf("named parameter collision: %s subquery and where clause both contain named parameter %q", q.Resource(), k)
		}
		where.Params[k] = subqueryParams[k]
	}

	if err := q.mergeRegistryParams(registry, where.Params); err != nil {
		return nil, err
	}

	sql := fmt.Sprintf(`
			%s
			SELECT COUNT(*)
			FROM %s
			%s`, withClause, query, where.SQL,
	)

	return &Statement{SQL: sql, Params: where.Params, optimizerVersion: q.optimizerVersion(dbType, filterAst)}, nil
}

// Read executes the query and returns a single result wrapped in the Row envelope.
func (q *QuerySet[Resource]) Read(ctx context.Context, txn ReadOnlyTransaction) (*Row[Resource], error) {
	r := newReader[Resource](txn)
	if err := q.checkPermissions(ctx, r.DBType()); err != nil {
		return nil, err
	}

	stmt, err := q.stmt(r.DBType())
	if err != nil {
		return nil, errors.Wrap(err, "patcher.Stmt()")
	}

	dst, err := r.Read(ctx, stmt)
	if err != nil {
		return nil, errors.Wrapf(err, "Reader[%s].Read()", q.Resource())
	}

	return dst, nil
}

// List executes the query and returns an iterator for the results, each wrapped in the Row envelope.
func (q *QuerySet[Resource]) List(ctx context.Context, txn ReadOnlyTransaction) iter.Seq2[*Row[Resource], error] {
	return func(yield func(*Row[Resource], error) bool) {
		r := newReader[Resource](txn)
		if err := q.checkPermissions(ctx, r.DBType()); err != nil {
			yield(nil, err)

			return
		}
		if q.readsNoTenant() {
			return
		}

		stmt, err := q.stmt(r.DBType())
		if err != nil {
			yield(nil, errors.Wrap(err, "patcher.Stmt()"))

			return
		}

		for r, err := range r.List(ctx, stmt) {
			if !yield(r, err) {
				return
			}
		}
	}
}

// BatchList executes the query and returns an iterator for the results in batches, each result wrapped in the Row envelope.
func (q *QuerySet[Resource]) BatchList(ctx context.Context, client Client, size int) iter.Seq[iter.Seq2[*Row[Resource], error]] {
	return impulse.BatchIter2(q.List(ctx, client), size)
}

// SetWhereClause sets the filter condition for the query using a QueryClause.
func (q *QuerySet[Resource]) SetWhereClause(qc QueryClause) {
	q.filterAst = qc.tree
}

// SetFilterAst sets the filter condition for the query using a raw expression tree.
func (q *QuerySet[Resource]) SetFilterAst(ast ExpressionNode) {
	q.filterAst = ast
}

// FilterAst returns the filter AST for the query.
func (q *QuerySet[Resource]) FilterAst(dbType DBType) (ExpressionNode, error) {
	if q.filterAst == nil && q.filterParser != nil {
		filterAst, err := q.filterParser(dbType)
		if err != nil {
			return nil, errors.Wrap(err, "filterParser()")
		}

		return filterAst, nil
	}

	return q.filterAst, nil
}

// SetFilterParser sets the filter parser.
func (q *QuerySet[Resource]) SetFilterParser(parser func(DBType) (ExpressionNode, error)) {
	q.filterParser = parser
}

// SetSortFields sets the sorting order for the query results.
func (q *QuerySet[Resource]) SetSortFields(sortFields []SortField) {
	q.sortFields = sortFields
}

// SetLimit sets the maximum number of results to return.
func (q *QuerySet[Resource]) SetLimit(limit *uint64) {
	q.limit = limit
}

func extractWithClause(query string) (withClause, remainingQuery string) {
	lex := &memefish.Lexer{
		File: &token.File{Buffer: query},
	}

	depth := 0
	lastClosingParenEnd := -1
	startedWith := false

	for {
		if err := lex.NextToken(); err != nil {
			break
		}

		if lex.Token.Kind == token.TokenEOF {
			break
		}

		// First meaningful token must be WITH
		if !startedWith && depth == 0 && lastClosingParenEnd == -1 {
			if strings.EqualFold(lex.Token.Raw, "WITH") {
				startedWith = true
			} else {
				return "", query
			}
		}

		switch lex.Token.Kind {
		case "(":
			depth++
		case ")":
			depth--
			if depth == 0 {
				lastClosingParenEnd = int(lex.Token.End)
			}
		default:
			if depth == 0 {
				raw := lex.Token.Raw
				if strings.EqualFold(raw, "SELECT") || strings.EqualFold(raw, "UPDATE") || strings.EqualFold(raw, "DELETE") || strings.EqualFold(raw, "INSERT") {
					if startedWith && lastClosingParenEnd != -1 {
						return query[:lastClosingParenEnd], query[lastClosingParenEnd:]
					}
				}
			}
		}
	}

	return "", query
}

// withTableNames returns the names of the WITH tables a query opens with, as the query
// spells them, in order: the identifier, or the string written in double quotes,
// heading each item of the clause extractWithClause lifts (the first after WITH, each
// one after a comma at depth 0), before its optional column list and AS (. A WITH
// inside an item's body is the body's own and is not returned; a query that does not
// open with WITH has none.
func withTableNames(query string) []string {
	lex := &memefish.Lexer{
		File: &token.File{Buffer: query},
	}
	var toks []token.Token
	for {
		if err := lex.NextToken(); err != nil || lex.Token.Kind == token.TokenEOF {
			break
		}
		toks = append(toks, lex.Token)
	}
	if len(toks) == 0 || !strings.EqualFold(toks[0].Raw, "WITH") {
		return nil
	}

	i := 1
	if i < len(toks) && strings.EqualFold(toks[i].Raw, "RECURSIVE") {
		i++
	}
	var names []string
	for i < len(toks) && namesSomething(&toks[i]) {
		name := toks[i].AsString
		i++
		if i < len(toks) && toks[i].Kind == "(" {
			i = closingParen(toks, i) + 1
		}
		if i+1 >= len(toks) || !strings.EqualFold(toks[i].Raw, "AS") || toks[i+1].Kind != "(" {
			break
		}
		names = append(names, name)
		i = closingParen(toks, i+1) + 1
		if i >= len(toks) || toks[i].Kind != "," {
			break
		}
		i++
	}

	return names
}

// namesSomething reports whether a token is a name: an identifier, or a string written
// in double quotes, PostgreSQL's spelling of a name that keeps its case, which the
// lexer reads as a string.
func namesSomething(tok *token.Token) bool {
	if tok.Kind == token.TokenIdent {
		return true
	}

	return tok.Kind == token.TokenString && strings.HasPrefix(tok.Raw, `"`)
}

// firstWithTableUsed returns the first of withTables that query names, as withTables
// spells it: the query is read in order, to its end or to the lexer's first error, and
// each of its names is compared with the WITH tables without regard to case.
func firstWithTableUsed(query string, withTables []string) (string, bool) {
	if len(withTables) == 0 {
		return "", false
	}
	lex := &memefish.Lexer{
		File: &token.File{Buffer: query},
	}
	for {
		if err := lex.NextToken(); err != nil || lex.Token.Kind == token.TokenEOF {
			return "", false
		}
		if !namesSomething(&lex.Token) {
			continue
		}
		for _, withTable := range withTables {
			if strings.EqualFold(withTable, lex.Token.AsString) {
				return withTable, true
			}
		}
	}
}

// closingParen returns the index of the parenthesis that closes the one at open, or
// the last index where the tokens end first.
func closingParen(toks []token.Token, open int) int {
	depth := 0
	for i := open; i < len(toks); i++ {
		switch toks[i].Kind {
		case "(":
			depth++
		case ")":
			depth--
			if depth == 0 {
				return i
			}
		default:
			// Any other token leaves the depth as it is.
		}
	}

	return len(toks) - 1
}

// moreThan checks if more than a given count of boolean expressions are true.
func moreThan(cnt int, exp ...bool) bool {
	count := 0
	for _, v := range exp {
		if v {
			count++
		}
	}

	return count > cnt
}

var _ QuerySetComparer = (*QuerySet[nilResource])(nil)

// QuerySetComparer is an interface for comparing two QuerySet-like objects.
type QuerySetComparer interface {
	Resource() accesstypes.Resource
	Fields() []accesstypes.Field
	KeySet() KeySet
}

// QuerySetDiff compares two QuerySetComparer objects for equality. It checks resource, fields, and primary keys.
func QuerySetDiff(opts ...cmp.Option) func(a, b QuerySetComparer) string {
	return func(a, b QuerySetComparer) string {
		if a.Resource() != b.Resource() {
			return fmt.Sprintf("Resource() mismatch (-want +got):\n- %s\n+ %s", a.Resource(), b.Resource())
		}

		if diff := cmp.Diff(a.Fields(), b.Fields(), cmpopts.SortSlices(func(x, y accesstypes.Field) bool { return x < y })); diff != "" {
			return fmt.Sprintf("Fields mismatch (-want +got):\n%s", diff)
		}

		aKeyData, bKeyData := a.KeySet().KeyMap(), b.KeySet().KeyMap()
		if diff := cmp.Diff(
			slices.Collect(maps.Keys(aKeyData)),
			slices.Collect(maps.Keys(bKeyData)),
			cmpopts.SortSlices(func(x, y accesstypes.Field) bool { return x < y })); diff != "" {
			return fmt.Sprintf("Query Fields mismatch (-want +got):\n%s", diff)
		}

		for k, v := range aKeyData {
			if diff := cmp.Diff(v, bKeyData[k], opts...); diff != "" {
				return fmt.Sprintf("Query Value mismatch for field %s, (-want +got):\n%s", k, diff)
			}
		}

		return ""
	}
}
