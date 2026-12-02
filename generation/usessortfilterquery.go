package generation

import (
	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/generation/parser"
	"github.com/impulseframework/impulse/generation/parser/genlang"
)

// A view (@virtual) may give a second query beside Subquery, its sort-filter query
// (SortFilterSubquery), which works out the columns its fields mark
// @usesSortFilterQuery for every row at once. The library reads it where a list has to
// know a marked column for every row (resource.SortFilterSubqueryer); the generator
// records the marks, writes them as the view's SortFilterQueryFields, holds the marks
// and the method to each other, and reads the tables of both queries for the view's
// live pages (resolveVirtualPublished). It finds the method by its name alone, on either
// receiver form: the receiver and the signature are the compiler's to check, by the line
// the view's generated file carries (resourceFileTemplate).

// sortFilterSubqueryMethodName is the method a view's sort-filter query is read from.
const sortFilterSubqueryMethodName = "SortFilterSubquery"

// declareSortFilterQuery records each field's @usesSortFilterQuery on a view. A field
// of the view's key is refused, naming the struct and the field: every list's order
// ends with the key, so every list would read the sort-filter query.
func declareSortFilterQuery(pStruct *parser.Struct, fields []*resourceField, annotations genlang.StructAnnotations) error {
	var errs []error
	for i, structField := range pStruct.Fields() {
		if !annotations.Fields[i].Has(usesSortFilterQueryKeyword) {
			continue
		}
		for _, field := range fields {
			if field.Field != structField {
				continue
			}
			if field.IsPrimaryKey {
				errs = append(errs, errors.Newf("struct %s field %s: @%s on a field of the key; every list's order ends with the key, so every list would read the sort-filter query and none the view's own; write the view's query that way, or remove the annotation", pStruct.Name(), structField.Name(), usesSortFilterQueryKeyword))

				continue
			}
			field.sortFilterQuery = true
		}
	}

	if len(errs) > 0 {
		return errors.Wrapf(errors.Join(errs...), "@%s annotation error", usesSortFilterQueryKeyword)
	}

	return nil
}

// rejectSortFilterQuery refuses @usesSortFilterQuery on a field of a struct that is not
// a view: only a view has a query to write a second way.
func rejectSortFilterQuery(pStruct *parser.Struct, annotations genlang.StructAnnotations, kind string) error {
	var errs []error
	for i, field := range pStruct.Fields() {
		if annotations.Fields[i].Has(usesSortFilterQueryKeyword) {
			errs = append(errs, errors.Newf("struct %s field %s: @%s is only valid on a field of a view (@%s), which has a query to write a second way; this %s has none, so remove the annotation", pStruct.Name(), field.Name(), usesSortFilterQueryKeyword, virtualKeyword, kind))
		}
	}

	if len(errs) > 0 {
		return errors.Wrapf(errors.Join(errs...), "@%s annotation error", usesSortFilterQueryKeyword)
	}

	return nil
}

// SortFilterQueryFields lists the fields the view marks @usesSortFilterQuery, in the
// struct's order: the view's generated SortFilterQueryFields names them. Empty on a
// view that marks none, which gets no such method.
func (r *resourceInfo) SortFilterQueryFields() []*resourceField {
	var fields []*resourceField
	for _, field := range r.Fields {
		if field.sortFilterQuery {
			fields = append(fields, field)
		}
	}

	return fields
}

// resolveSortFilterQueries holds each view's marks and its SortFilterSubquery method to
// each other, once the views' packages are loaded: a view that marks a field has the
// method, and a view with the method marks a field. A view whose package was not loaded
// is left to resolvePublished, which refuses it.
func (c *client) resolveSortFilterQueries(resources []*resourceInfo) error {
	var errs []error
	for _, res := range resources {
		if !res.IsVirtual {
			continue
		}
		if c.loadedPackages[res.PackageName()] == nil {
			continue
		}
		hasMethod, marked := c.hasSortFilterQuery(res), res.SortFilterQueryFields()
		switch {
		case len(marked) > 0 && !hasMethod:
			errs = append(errs, errors.Newf("struct %s: field %s is marked @%s and %s has no %s method; write the method beside %s, returning the view's query with the marked columns worked out for every row at once, or remove the annotation", res.Name(), marked[0].Name(), usesSortFilterQueryKeyword, res.Name(), sortFilterSubqueryMethodName, subqueryMethodName))
		case len(marked) == 0 && hasMethod:
			errs = append(errs, errors.Newf("struct %s: the %s method is read only where a list has to know a field marked @%s for every row, and %s marks none; mark the fields the query works out for every row at once, or remove the method", res.Name(), sortFilterSubqueryMethodName, usesSortFilterQueryKeyword, res.Name()))
		}
	}
	if len(errs) > 0 {
		return errors.Wrapf(errors.Join(errs...), "@%s annotation error", usesSortFilterQueryKeyword)
	}

	return nil
}

// hasSortFilterQuery reports whether the view gives a sort-filter query: its package
// declares a SortFilterSubquery method on the struct. The method is found by name; the
// view's generated file holds its receiver and signature to resource.SortFilterSubqueryer,
// so one the library could not call fails to compile.
func (c *client) hasSortFilterQuery(res *resourceInfo) bool {
	pkg := c.loadedPackages[res.PackageName()]

	return pkg != nil && methodDecl(pkg, res.Name(), sortFilterSubqueryMethodName) != nil
}
