package generation

import (
	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/generation/parser"
	"github.com/impulseframework/impulse/generation/parser/genlang"
)

// A view (@virtual) may give a second query beside Subquery, its whole-list query
// (WholeListSubquery), which works out the columns its fields mark @wholeListQuery for
// the whole list at once. The library reads it where a list has to know a marked column
// for every row (resource.WholeListSubqueryer); the generator records the marks, writes
// them as the view's WholeListFields, holds the marks and the method to each other, and
// reads the tables of both queries for the view's live pages (resolveVirtualPublished).

// wholeListSubqueryMethodName is the method a view's whole-list query is read from.
const wholeListSubqueryMethodName = "WholeListSubquery"

// declareWholeListQuery records each field's @wholeListQuery on a view. A field of the
// view's key is refused, naming the struct and the field: every list's order ends with
// the key, so every list would read the whole-list query.
func declareWholeListQuery(pStruct *parser.Struct, fields []*resourceField, annotations genlang.StructAnnotations) error {
	var errs []error
	for i, structField := range pStruct.Fields() {
		if !annotations.Fields[i].Has(wholeListQueryKeyword) {
			continue
		}
		for _, field := range fields {
			if field.Field != structField {
				continue
			}
			if field.IsPrimaryKey {
				errs = append(errs, errors.Newf("struct %s field %s: @%s on a field of the key; every list's order ends with the key, so every list would read the whole-list query and none the view's own; write the view's query that way, or remove the annotation", pStruct.Name(), structField.Name(), wholeListQueryKeyword))

				continue
			}
			field.wholeListQuery = true
		}
	}

	if len(errs) > 0 {
		return errors.Wrapf(errors.Join(errs...), "@%s annotation error", wholeListQueryKeyword)
	}

	return nil
}

// rejectWholeListQuery refuses @wholeListQuery on a field of a struct that is not a view:
// only a view has a query to write a second way.
func rejectWholeListQuery(pStruct *parser.Struct, annotations genlang.StructAnnotations, kind string) error {
	var errs []error
	for i, field := range pStruct.Fields() {
		if annotations.Fields[i].Has(wholeListQueryKeyword) {
			errs = append(errs, errors.Newf("struct %s field %s: @%s is only valid on a field of a view (@%s), which has a query to write a second way; this %s has none, so remove the annotation", pStruct.Name(), field.Name(), wholeListQueryKeyword, virtualKeyword, kind))
		}
	}

	if len(errs) > 0 {
		return errors.Wrapf(errors.Join(errs...), "@%s annotation error", wholeListQueryKeyword)
	}

	return nil
}

// WholeListFields lists the fields the view marks @wholeListQuery, in the struct's order:
// the view's generated WholeListFields names them. Empty on a view that marks none, which
// gets no such method.
func (r *resourceInfo) WholeListFields() []*resourceField {
	var fields []*resourceField
	for _, field := range r.Fields {
		if field.wholeListQuery {
			fields = append(fields, field)
		}
	}

	return fields
}

// resolveWholeListQueries holds each view's marks and its WholeListSubquery method to
// each other, once the views' packages are loaded: a view that marks a field has the
// method, and a view with the method marks a field. A view whose package was not loaded
// is left to resolvePublished, which refuses it.
func (c *client) resolveWholeListQueries(resources []*resourceInfo) error {
	var errs []error
	for _, res := range resources {
		if !res.IsVirtual {
			continue
		}
		if c.loadedPackages[res.PackageName()] == nil {
			continue
		}
		hasMethod, marked := c.hasWholeListQuery(res), res.WholeListFields()
		switch {
		case len(marked) > 0 && !hasMethod:
			errs = append(errs, errors.Newf("struct %s: field %s is marked @%s and %s has no %s method; write the method beside %s, returning the view's query with the marked columns worked out for the whole list at once, or remove the annotation", res.Name(), marked[0].Name(), wholeListQueryKeyword, res.Name(), wholeListSubqueryMethodName, subqueryMethodName))
		case len(marked) == 0 && hasMethod:
			errs = append(errs, errors.Newf("struct %s: the %s method is read only where a list has to know a field marked @%s for every row, and %s marks none; mark the fields the query works out for the whole list at once, or remove the method", res.Name(), wholeListSubqueryMethodName, wholeListQueryKeyword, res.Name()))
		}
	}
	if len(errs) > 0 {
		return errors.Wrapf(errors.Join(errs...), "@%s annotation error", wholeListQueryKeyword)
	}

	return nil
}

// hasWholeListQuery reports whether the view gives a whole-list query: its package
// declares a WholeListSubquery method on the struct.
func (c *client) hasWholeListQuery(res *resourceInfo) bool {
	pkg := c.loadedPackages[res.PackageName()]

	return pkg != nil && methodDecl(pkg, res.Name(), wholeListSubqueryMethodName) != nil
}
