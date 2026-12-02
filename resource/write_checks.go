package resource

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"cloud.google.com/go/spanner"
	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/accesstypes/condition"
	"google.golang.org/api/iterator"
)

// This file renders the write rules of the ABAC design plan (§05, Evaluation)
// — the three stages, applied in order:
//
//	stage 1 (static gate) is the permission check itself: every touched column
//	must be covered by some grant, and a Denied answer is Forbidden with no
//	query run;
//	stage 2 (fold) is the engine's: a column covered by an unconditional grant
//	is settled and never reaches the carried decisions — a mutation with no
//	carried conditions buffers with no check query, byte-identical to RBAC;
//	stage 3 (live check) runs here: inside the transaction, one check-SELECT
//	returns one boolean per covering-set group — OR within a group's payload,
//	AND across groups — and any false (or NULL) group aborts the mutation as
//	Forbidden, naming the failing group's resources. Nothing commits.
//
// Image binding is the pinned contract: the check never reads the target
// row's post-write state. Insert has one image — the proposed values, bound
// as parameters, with no target-row FROM. Update overlays proposed parameters
// on the existing row's columns (new.attr reads the overlay; an unqualified
// attribute reads the pre-image). Delete is a plain read of the existing row,
// and its condition arrives on the base-resource decision — the delete's
// footprint is the whole row, so the base decision is the condition's sole
// carrier, exactly where reads treat it as the gate alone.

// writeCheckGroup is one covering-set group of the mutation's live check.
type writeCheckGroup struct {
	// resources names the group's field scope for the Forbidden message.
	resources []accesstypes.Resource

	// expr is the group's payload: the any-of combination of its covering
	// grants' conditions.
	expr condition.Expr

	// source keys group identity (the payload's verbatim text).
	source string
}

// writeConditionGroups assembles the mutation's live-check groups from the
// carried decisions, or nothing when stage 2 settled every touched column.
func (p *PatchSet[Resource]) writeConditionGroups() ([]writeCheckGroup, error) {
	q := p.querySet
	if q.resourceSet == nil || len(q.conditionalDecisions) == 0 {
		return nil, nil
	}

	if p.patchType == DeletePatchType {
		decision, ok := q.conditionalDecisions[q.resourceSet.BaseResource()]
		if !ok {
			return nil, nil
		}

		expr, err := conditionalExpr(q.resourceSet.BaseResource(), decision)
		if err != nil {
			return nil, err
		}

		return []writeCheckGroup{{
			resources: []accesstypes.Resource{q.resourceSet.BaseResource()},
			expr:      expr,
			source:    expr.String(),
		}}, nil
	}

	bySource := make(map[string]int)
	var groups []writeCheckGroup
	for _, field := range p.Fields() {
		if !q.resourceSet.PermissionRequired(field, q.requiredPermission) {
			continue
		}
		res := q.resourceSet.Resource(field)
		decision, ok := q.conditionalDecisions[res]
		if !ok {
			continue
		}

		expr, err := conditionalExpr(res, decision)
		if err != nil {
			return nil, err
		}

		source := expr.String()
		idx, ok := bySource[source]
		if !ok {
			idx = len(groups)
			bySource[source] = idx
			groups = append(groups, writeCheckGroup{expr: expr, source: source})
		}
		groups[idx].resources = append(groups[idx].resources, res)
	}

	if len(groups) == 0 {
		return nil, nil
	}

	// The upsert has two possible images (the row may or may not exist), and
	// the design pins check semantics for insert, update, and delete only —
	// fail closed rather than guess.
	if p.patchType == CreateOrUpdatePatchType {
		return nil, errors.Newf("conditional grants cannot enforce an insert-or-update mutation on %s; use a create or update operation", q.Resource())
	}

	slices.SortFunc(groups, func(a, b writeCheckGroup) int { return strings.Compare(a.source, b.source) })

	return groups, nil
}

// enforceWriteConditions runs stage 3 for one mutation inside its
// transaction — the check-SELECT evaluated against the transaction's
// consistent snapshot — plus the mutation's structural-tenancy obligation
// (design plan §06): a partitioned update or delete locates its row within
// the tenant predicate (a cross-tenant key is NotFound), and a partitioned
// insert, or an update that moves its row along a join path, proves its image
// belongs to the partition. An image that does not is answered NotFound
// before any conditional group is read; then any failing conditional
// group aborts the mutation as Forbidden; nothing commits. One failed group is
// answered NotFound instead: on a table whose rows each belong to one account
// (Bindings.Account), an update or a delete whose group is the condition every
// account holds its own rows under and nothing else (AccountCondition) names
// another person's row, and is answered as a read of that row is, as for a row
// that is not there. No carried conditions and no partition — no query.
func (p *PatchSet[Resource]) enforceWriteConditions(ctx context.Context, txn ReadWriteTransaction) error {
	groups, err := p.writeConditionGroups()
	if err != nil {
		return err
	}
	tenancy, err := p.mutationTenancy()
	if err != nil {
		return err
	}
	if len(groups) == 0 && !tenancy.needsQuery() {
		return nil
	}
	if txn.DBType() != SpannerDBType {
		return errors.Newf("conditional grant and tenancy enforcement is not implemented for %s", txn.DBType())
	}

	stmt, err := p.writeCheckStatement(txn.DBType(), groups, tenancy)
	if err != nil {
		return err
	}

	it := txn.SpannerReadOnlyTransaction().Query(ctx, stmt.SpannerStatement())
	defer it.Stop()

	row, err := it.Next()
	if err != nil {
		if errors.Is(err, iterator.Done) {
			// Update and delete locate the target row; no row is NotFound,
			// kept distinguishable from a failing condition's Forbidden.
			return recordNotFound[Resource](p.PrimaryKey().RowID())
		}

		return errors.Wrap(err, "spanner.RowIterator.Next()")
	}

	// The tenancy term is read before any group: a row the write names that is
	// not in the request's partition is answered as no row, whatever a
	// condition of a grant reads through it.
	if tenancy.pathTerm() {
		var inPartition spanner.NullBool
		if err := row.Column(len(groups), &inPartition); err != nil {
			return errors.Wrap(err, "spanner.Row.Column()")
		}
		if !inPartition.Valid || !inPartition.Bool {
			// The proposed foreign key does not land in the request's
			// partition: the referenced row does not exist in this
			// partition's world.
			return referencedNotFound(p.Resource(), tenancy.hopTable())
		}
	}

	for i, group := range groups {
		var passed spanner.NullBool
		if err := row.Column(i, &passed); err != nil {
			return errors.Wrap(err, "spanner.Row.Column()")
		}
		if !passed.Valid || !passed.Bool {
			if p.anotherPersonsRow(group) {
				return recordNotFound[Resource](p.PrimaryKey().RowID())
			}

			return p.groupRefused(ctx, txn, group, tenancy)
		}
	}

	return nil
}

// anotherPersonsRow reports whether a failed group names another person's row of a table
// whose rows each belong to one account: the write is an update or a delete, the
// resource's bindings in the whole application carry an account column, read as
// stampAccountKey reads them, and the group is the condition every account holds its own
// rows under and nothing else (AccountCondition).
func (p *PatchSet[Resource]) anotherPersonsRow(group writeCheckGroup) bool {
	if p.patchType != UpdatePatchType && p.patchType != DeletePatchType {
		return false
	}
	q := p.querySet
	if q.collection == nil || q.resourceSet == nil || group.source != AccountCondition {
		return false
	}
	bindings, ok := q.collection.Bindings(accesstypes.GlobalPermissionScope, q.resourceSet.BaseResource())

	return ok && bindings.Account != nil
}

// groupRefused is the answer to a write whose live check failed the group: the value's
// (valueRefused) where a value the write sends is what the group's condition read and
// the row would take another, and the row's (conditionRefused) where the stored row
// refuses the write whatever it sends. A delete sends no value and is told the row's. A
// create has one image, so every attribute its condition reads is a value it sends. An
// update sends the values its condition reads under new. for a column the patch sets;
// the condition with each of those taken as passing (condition.FailOpen) is the bound,
// and the value is blamed where the bound is TRUE or holds for the stored row. A write
// that fails both ways is told the row's. It is asked only once a group has failed, so a
// write that is accepted runs no statement of its own.
func (p *PatchSet[Resource]) groupRefused(ctx context.Context, txn ReadWriteTransaction, group writeCheckGroup, tenancy *mutationTenancy) error {
	q := p.querySet
	bindings, _ := q.collection.Bindings(q.collection.Scope(q.Resource()), q.Resource())
	attributes := make(map[string]AttributeData, len(bindings.Attributes))
	for _, attr := range bindings.Attributes {
		attributes[attr.Name] = attr
	}

	columns := make(map[string]bool)
	switch p.patchType {
	case CreatePatchType:
		for _, name := range condition.Bindings(group.expr) {
			if attr, ok := attributes[name]; ok {
				columns[attr.Column] = true
			}
		}
	case UpdatePatchType:
		proposed, err := p.proposedValues(txn.DBType(), false)
		if err != nil {
			return err
		}
		sent := make(map[string]bool)
		for _, name := range condition.PostImageBindings(group.expr) {
			attr, ok := attributes[name]
			if !ok {
				continue
			}
			if _, set := proposed.values[attr.Column]; set {
				sent[name] = true
				columns[attr.Column] = true
			}
		}
		if len(sent) == 0 {
			return q.conditionRefused(group.resources)
		}

		bound := condition.FailOpen(group.expr, func(atom condition.Expr) bool {
			left, ok := atomLeft(atom)

			return !ok || !left.PostImage || !sent[left.Name]
		})
		holds, err := p.boundHolds(ctx, txn, group, bound, tenancy)
		if err != nil {
			return err
		}
		if !holds {
			return q.conditionRefused(group.resources)
		}
	default:
		return q.conditionRefused(group.resources)
	}

	atFault := p.fieldsAtFault(txn.DBType(), columns)
	if len(atFault) == 0 {
		return q.conditionRefused(group.resources)
	}

	return q.valueRefused(group.resources, atFault)
}

// boundHolds answers whether the stored row would take the update with every value it
// sends that the group's condition reads taken as passing: TRUE where the bound is the
// constant TRUE, and otherwise the bound asked with one more check-SELECT in the same
// transaction, rendered as the group's own with the update's tenancy, so the row is
// located as the check located it and a new. reference the patch does not set still
// reads the stored column.
func (p *PatchSet[Resource]) boundHolds(ctx context.Context, txn ReadWriteTransaction, group writeCheckGroup, bound condition.Expr, tenancy *mutationTenancy) (bool, error) {
	if truth, ok := bound.(condition.Truth); ok {
		return truth.Value, nil
	}

	stmt, err := p.writeCheckStatement(txn.DBType(), []writeCheckGroup{{resources: group.resources, expr: bound, source: bound.String()}}, tenancy)
	if err != nil {
		return false, err
	}

	it := txn.SpannerReadOnlyTransaction().Query(ctx, stmt.SpannerStatement())
	defer it.Stop()

	row, err := it.Next()
	if err != nil {
		if errors.Is(err, iterator.Done) {
			return false, recordNotFound[Resource](p.PrimaryKey().RowID())
		}

		return false, errors.Wrap(err, "spanner.RowIterator.Next()")
	}

	var holds spanner.NullBool
	if err := row.Column(0, &holds); err != nil {
		return false, errors.Wrap(err, "spanner.Row.Column()")
	}

	return holds.Valid && holds.Bool, nil
}

// fieldsAtFault answers the fields of the write whose column is one of columns, each as
// the resource a refusal names it by: the patch's fields in their order, then, on a
// create, its key parts.
func (p *PatchSet[Resource]) fieldsAtFault(dbType DBType, columns map[string]bool) []accesstypes.Resource {
	q := p.querySet
	fieldMap := q.rMeta.dbFieldMap(dbType)
	fields := slices.Clone(p.Fields())
	if p.patchType == CreatePatchType {
		for _, part := range p.PrimaryKey().Parts() {
			fields = append(fields, part.Key)
		}
	}

	var atFault []accesstypes.Resource
	for _, field := range fields {
		if meta, ok := fieldMap[field]; ok && columns[meta.ColumnName] {
			atFault = append(atFault, q.resourceSet.Resource(field))
		}
	}

	return atFault
}

// atomLeft is the reference an atom of a condition reads on its left: a comparison's, a
// membership test's or a null test's. Any other node has none.
func atomLeft(atom condition.Expr) (condition.Ref, bool) {
	switch n := atom.(type) {
	case condition.Comparison:
		return n.Left, true
	case condition.In:
		return n.Left, true
	case condition.NullTest:
		return n.Left, true
	default:
		return condition.Ref{}, false
	}
}

// writeCheckStatement renders one mutation's check-SELECT: one boolean term
// per group, the proposed values bound as parameters (the post-write overlay
// for updates, the whole image for inserts), and — for update and delete —
// the target row located by primary key WITHIN the tenant predicate when the
// request is partitioned (design plan §06): a cross-tenant key finds no row.
// Insert has no target-row FROM; a partitioned insert over a join-path
// binding, or an update that sets the foreign key the path leaves through,
// appends the proposed image's tenancy EXISTS as the last term.
func (p *PatchSet[Resource]) writeCheckStatement(dbType DBType, groups []writeCheckGroup, tenancy *mutationTenancy) (*Statement, error) {
	q := p.querySet
	if q.collection == nil {
		return nil, errors.Newf("resource %s carries conditional decisions but no generated collection is wired to render them", q.Resource())
	}

	gen := newSQLGenerator(Spanner)
	registry := newParamRegistry()

	insert := p.patchType == CreatePatchType
	proposed, err := p.proposedValues(dbType, insert)
	if err != nil {
		return nil, err
	}

	bindings, _ := q.collection.Bindings(q.collection.Scope(q.Resource()), q.Resource())
	_, partitioned := q.scope.Domain()
	outer := string(q.Resource())
	if insert {
		outer = ""
	}
	lctx := &loweringContext{
		outer:       outer,
		bindings:    bindings,
		collection:  q.collection,
		partitioned: partitioned,
		proposed:    proposed,
		insertImage: insert,
	}

	terms := make([]string, 0, len(groups)+1)
	for i, group := range groups {
		sql, err := lowerToSQL(group.expr, lctx, gen, registry)
		if err != nil {
			return nil, err
		}
		terms = append(terms, fmt.Sprintf("(%s) AS g%d", sql, i+1))
	}

	if tenancy.pathTerm() {
		sql, err := pathTenancyTerm(tenancy, lctx, gen, registry)
		if err != nil {
			return nil, errors.Wrapf(err, "resource %s", q.Resource())
		}
		terms = append(terms, fmt.Sprintf("(%s) AS zzTenancy", sql))
	}

	where := &Statement{Params: map[string]any{}}
	var sql string
	if insert {
		sql = "SELECT " + strings.Join(terms, ", ")
	} else {
		var err error
		where, _, err = q.where(dbType, nil, nil, nil, "", "")
		if err != nil {
			return nil, errors.Wrap(err, "QuerySet.where()")
		}

		if tenancy.locatesRow() {
			tenancySQL, err := q.tenancyPredicate(dbType, registry)
			if err != nil {
				return nil, err
			}
			if tenancySQL != "" {
				where.SQL += " AND " + tenancySQL
			}
		}

		if len(terms) == 0 {
			// Pure-RBAC partitioned mutation: the query only locates the row
			// within the tenant predicate.
			terms = append(terms, "TRUE AS g0")
		}

		sql = fmt.Sprintf("SELECT %s FROM %s %s", strings.Join(terms, ", "), q.Resource(), where.SQL)
	}

	if err := p.mergeCheckParams(registry, where.Params); err != nil {
		return nil, err
	}

	return &Statement{SQL: sql, Params: where.Params}, nil
}

// proposedValues assembles the mutation's proposed image — the touched
// columns' values, plus the keys for an insert, where the whole image is
// proposed. Deletes touch nothing. Values bind as parameters lazily, on first
// reference by a condition. A secret field is left out of the image: the patch
// holds its value as it was given, which is sealed only on its way into its
// column and is never bound into a statement.
func (p *PatchSet[Resource]) proposedValues(dbType DBType, insert bool) (*proposedOverlay, error) {
	if p.patchType == DeletePatchType {
		return nil, nil
	}

	fieldMap := p.querySet.rMeta.dbFieldMap(dbType)
	values := make(map[string]any, p.Len())

	add := func(field accesstypes.Field, value any) error {
		meta, ok := fieldMap[field]
		if !ok {
			return errors.Newf("field %s not found in db struct", field)
		}
		values[meta.ColumnName] = value

		return nil
	}

	for _, field := range p.Fields() {
		if p.querySet.rMeta.secret(field) {
			continue
		}
		if err := add(field, p.Get(field)); err != nil {
			return nil, err
		}
	}
	if insert {
		for _, part := range p.PrimaryKey().Parts() {
			if err := add(part.Key, part.Value); err != nil {
				return nil, err
			}
		}
	}

	return newProposedOverlay(values), nil
}

// mergeCheckParams folds the lowered fragments' bound values and referenced
// reserved parameters into the statement's parameter map. Proposed-value
// parameters surface in the referenced set under their bound names and are
// already present, so only the reserved vocabulary resolves here.
func (p *PatchSet[Resource]) mergeCheckParams(registry *paramRegistry, params map[string]any) error {
	for _, param := range registry.boundParams() {
		if _, ok := params[param.Name]; ok {
			return errors.Newf("named parameter collision: %s check statement already contains named parameter %q", p.Resource(), param.Name)
		}
		params[param.Name] = param.Value
	}
	for _, name := range registry.referencedNames() {
		if strings.HasPrefix(name, "_") {
			// A proposed-value overlay parameter, bound above.
			continue
		}
		value, err := p.querySet.namedParamValue(name)
		if err != nil {
			return err
		}
		params[name] = value
	}

	return nil
}
