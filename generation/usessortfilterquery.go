package generation

import (
	"go/types"
	"slices"
	"strings"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/generation/parser"
	"github.com/impulseframework/impulse/generation/parser/genlang"
)

// A view (@virtual) gives the columns its fields mark @usesSortFilterQuery, each costly
// to know for every row when its own query works it out a row at a time, in one of two
// forms, told by what it writes (sortFilterForm), never both. In the usual form it
// declares sort-filter queries the library joins, each once on the struct
// (@sortFilterQuery(HoursQuery, on: ID)), each a method of the view, and each marked
// field names its query (@usesSortFilterQuery(HoursQuery)): the generator records the
// declarations, holds them to their marks and their methods, writes them as the view's
// SortFilterQueries (resource.SortFilterQuery), and reads the tables of the view's own
// query and of each declared query for its live pages (resolveVirtualPublished). In the
// other form the view gives one whole second query (SortFilterSubquery) and marks each
// field with no query named: the generator records the marks, writes them as the view's
// SortFilterQueryFields, holds the marks and the method to each other, and reads the
// tables of both queries. The library reads either where a list has to know a marked
// column for every row. The generator finds each method by its name alone, on either
// receiver form: the receiver and the signature are the compiler's to check, by the
// lines the view's generated file carries (resourceFileTemplate).

// sortFilterForm is the way a view gives the columns it marks @usesSortFilterQuery.
type sortFilterForm int

const (
	// noSortFilterForm is a view that marks no field and declares no query.
	noSortFilterForm sortFilterForm = iota
	// wholeSortFilterForm is a view that marks its fields with no query named, and gives
	// one whole second query (SortFilterSubquery).
	wholeSortFilterForm
	// joinedSortFilterForm is a view that declares sort-filter queries the library joins
	// (@sortFilterQuery), or marks a field with a query's name.
	joinedSortFilterForm
)

// sortFilterDecl is what a view writes of its sort-filter queries: its form, and, in the
// joined form, the queries it declares in the order written.
type sortFilterDecl struct {
	sortFilterForm    sortFilterForm
	sortFilterQueries []*sortFilterQueryDecl
}

// sortFilterQueryDecl is one sort-filter query the library joins that a view declares
// (@sortFilterQuery): the view's method that gives it, the fields whose columns it is
// joined on, by their Go names in the order written, and the fields marked for it
// (@usesSortFilterQuery(Method)), in the struct's order.
type sortFilterQueryDecl struct {
	Method string
	On     []string
	Fields []*resourceField
}

// The argument of @sortFilterQuery that names the fields a query is joined on.
const sortFilterQueryOnArgKey = "on"

// sortFilterQueryArgSpec is @sortFilterQuery's argument shape: the method's name, then
// on: and one or more of the view's fields.
func sortFilterQueryArgSpec() *genlang.ArgSpec {
	return &genlang.ArgSpec{Positional: 1, Keys: []string{sortFilterQueryOnArgKey}, Required: []string{sortFilterQueryOnArgKey}, Multi: []string{sortFilterQueryOnArgKey}}
}

// usesSortFilterQueryArgSpec is @usesSortFilterQuery's argument shape: the method of one
// of the struct's declarations, or none for a whole second query's mark.
func usesSortFilterQueryArgSpec() *genlang.ArgSpec {
	return &genlang.ArgSpec{Positional: 1, OptionalPositional: true}
}

// The refusals of a view's sort-filter queries the library joins, each a format string
// that says what is refused, then what to do. Each names the struct first.
const (
	// notAViewMark names the struct and the field.
	notAViewMark = "%s is not a view, so its field %s cannot be marked @" + usesSortFilterQueryKeyword + ". Remove the annotation."
	// notAViewDeclaration names the struct.
	notAViewDeclaration = "%s is not a view, so it cannot declare a sort-filter query. Remove the @" + sortFilterQueryKeyword + " annotation."
	// mixedSortFilterForms names the struct.
	mixedSortFilterForms = "%s mixes the two kinds of sort-filter query, which cannot be mixed. Use one kind or the other."
	// sortFilterQueryDeclaredTwice names the struct and the method.
	sortFilterQueryDeclaredTwice = "%s declares the sort-filter query %s twice. Declare it once."
	// sortFilterQueryJoinedOnNoField names the struct, the method, the name after on:, the struct.
	sortFilterQueryJoinedOnNoField = "%s joins the sort-filter query %s on %s, which is not a field of %s. After on:, name fields of the view."
	// sortFilterQueryNamedAsField names the struct and the method.
	sortFilterQueryNamedAsField = "%s declares a sort-filter query named %s, which is also one of its fields. Give the query another name."
	// sortFilterQueryUndeclared names the struct, the method, the field.
	sortFilterQueryUndeclared = "%s does not declare the sort-filter query %s, which its field %s names. Declare it with @" + sortFilterQueryKeyword + ", or correct the name."
	// sortFilterQueryOnKey names the struct and the field.
	sortFilterQueryOnKey = "%s cannot mark its key field %s @" + usesSortFilterQueryKeyword + ". Remove the annotation."
	// sortFilterQueryNoEmptyValue names the struct, the field, the field's type, the type.
	sortFilterQueryNoEmptyValue = "%s cannot mark its field %s @" + usesSortFilterQueryKeyword + ", because %s has no empty value. Make the field a pointer (*%s), or remove the annotation."
	// sortFilterQueryUnmarked names the struct, the method, the method.
	sortFilterQueryUnmarked = "%s declares the sort-filter query %s and marks no field for it. Mark a field @" + usesSortFilterQueryKeyword + "(%s), or remove the declaration."
	// sortFilterQueryMethodless names the struct, the method, the struct, the method.
	sortFilterQueryMethodless = "%s declares the sort-filter query %s and has no method of that name. Write func (%s) %s() (query string, params map[string]any), or correct the name."
)

// sortFilterSubqueryMethodName is the method a view's sort-filter query is read from.
const sortFilterSubqueryMethodName = "SortFilterSubquery"

// declareSortFilterQueries records how a view gives the columns it marks
// @usesSortFilterQuery, its form told by what it writes. A view that mixes the two forms,
// a mark with no query named beside a declaration or a mark that names a query, is
// refused with the one sentence that says so, and nothing else of it is reported. A view
// of the whole form has its marks recorded (declareSortFilterQuery), and a view of the
// joined form its declarations and their marks (declareJoinedSortFilterQueries).
func declareSortFilterQueries(pStruct *parser.Struct, res *resourceInfo, annotations genlang.StructAnnotations) error {
	marks, err := sortFilterMarks(pStruct, annotations)
	if err != nil {
		return errors.Wrapf(err, "@%s annotation error", usesSortFilterQueryKeyword)
	}
	decls, err := sortFilterDeclarations(pStruct, annotations)
	if err != nil {
		return errors.Wrapf(err, "@%s annotation error", usesSortFilterQueryKeyword)
	}

	bare := slices.ContainsFunc(marks, func(mark sortFilterMark) bool { return mark.method == "" })
	named := slices.ContainsFunc(marks, func(mark sortFilterMark) bool { return mark.method != "" })
	switch {
	case bare && (named || len(decls) > 0):
		return errors.Wrapf(errors.Newf(mixedSortFilterForms, pStruct.Name()), "@%s annotation error", usesSortFilterQueryKeyword)
	case bare:
		res.sortFilterForm = wholeSortFilterForm

		return declareSortFilterQuery(pStruct, res.Fields, annotations)
	case named || len(decls) > 0:
		res.sortFilterForm = joinedSortFilterForm

		return declareJoinedSortFilterQueries(pStruct, res, decls, marks)
	default:
		return nil
	}
}

// sortFilterMark is one field's @usesSortFilterQuery: the field, and the method of the
// query its mark names, "" where it names none.
type sortFilterMark struct {
	field  *parser.Field
	method string
}

// sortFilterMarks reads the struct's @usesSortFilterQuery marks, one for each field that
// carries one, in the struct's order.
func sortFilterMarks(pStruct *parser.Struct, annotations genlang.StructAnnotations) ([]sortFilterMark, error) {
	var marks []sortFilterMark
	for i, field := range pStruct.Fields() {
		if !annotations.Fields[i].Has(usesSortFilterQueryKeyword) {
			continue
		}
		mark := sortFilterMark{field: field}
		if arg := annotations.Fields[i].Get(usesSortFilterQueryKeyword); arg != "" {
			invocations, err := arg.ParseInvocations(usesSortFilterQueryArgSpec())
			if err != nil {
				return nil, errors.Wrapf(err, "struct %s field %s: @%s", pStruct.Name(), field.Name(), usesSortFilterQueryKeyword)
			}
			if len(invocations) > 0 && len(invocations[0].Positional) > 0 {
				mark.method = strings.TrimSpace(invocations[0].Positional[0])
			}
		}
		marks = append(marks, mark)
	}

	return marks, nil
}

// sortFilterDeclarations reads the struct's @sortFilterQuery declarations as written,
// in order: each one's method, and the fields after on: in the order written.
func sortFilterDeclarations(pStruct *parser.Struct, annotations genlang.StructAnnotations) ([]*sortFilterQueryDecl, error) {
	if !annotations.Struct.Has(sortFilterQueryKeyword) {
		return nil, nil
	}
	invocations, err := annotations.Struct.Get(sortFilterQueryKeyword).ParseInvocations(sortFilterQueryArgSpec())
	if err != nil {
		return nil, errors.Wrapf(err, "struct %s: @%s", pStruct.Name(), sortFilterQueryKeyword)
	}
	decls := make([]*sortFilterQueryDecl, 0, len(invocations))
	for _, invocation := range invocations {
		decl := &sortFilterQueryDecl{Method: strings.TrimSpace(invocation.Positional[0])}
		for _, on := range invocation.List(sortFilterQueryOnArgKey) {
			decl.On = append(decl.On, strings.TrimSpace(on))
		}
		decls = append(decls, decl)
	}

	return decls, nil
}

// declareJoinedSortFilterQueries holds a view's declarations of sort-filter queries the
// library joins to its fields and its marks, and records each declaration with the
// fields marked for it. It refuses, each fault once: a query declared twice; one joined
// on a name that is no field of the struct; one named as a field, since Go gives no
// struct a method and a field of one name; a mark that names a query the struct does not
// declare; a mark on a field of the key, since every list's order ends with the key and
// every list would join the query; a mark on a field whose type has no empty value and
// takes no NULL (joinedFieldReadsNoRow), which a row the query gives nothing for could
// not read; and a declaration no field is marked for.
func declareJoinedSortFilterQueries(pStruct *parser.Struct, res *resourceInfo, decls []*sortFilterQueryDecl, marks []sortFilterMark) error {
	fieldNames := make([]string, 0, len(pStruct.Fields()))
	for _, field := range pStruct.Fields() {
		fieldNames = append(fieldNames, field.Name())
	}

	var errs []error
	byMethod := make(map[string]*sortFilterQueryDecl, len(decls))
	var reported []string
	for _, decl := range decls {
		if _, twice := byMethod[decl.Method]; twice {
			if !slices.Contains(reported, decl.Method) {
				errs = append(errs, errors.Newf(sortFilterQueryDeclaredTwice, pStruct.Name(), decl.Method))
				reported = append(reported, decl.Method)
			}

			continue
		}
		byMethod[decl.Method] = decl
		for _, on := range decl.On {
			if !slices.Contains(fieldNames, on) {
				errs = append(errs, errors.Newf(sortFilterQueryJoinedOnNoField, pStruct.Name(), decl.Method, on, pStruct.Name()))
			}
		}
		if slices.Contains(fieldNames, decl.Method) {
			errs = append(errs, errors.Newf(sortFilterQueryNamedAsField, pStruct.Name(), decl.Method))
		}
	}

	markedFor := make(map[string]bool, len(decls))
	for _, mark := range marks {
		field := res.fieldOf(mark.field)
		if field == nil {
			continue
		}
		name := mark.method
		markedFor[name] = true
		decl, declared := byMethod[name]
		switch {
		case !declared:
			errs = append(errs, errors.Newf(sortFilterQueryUndeclared, pStruct.Name(), name, field.Name()))
		case field.IsPrimaryKey:
			errs = append(errs, errors.Newf(sortFilterQueryOnKey, pStruct.Name(), field.Name()))
		case !joinedFieldReadsNoRow(field):
			errs = append(errs, errors.Newf(sortFilterQueryNoEmptyValue, pStruct.Name(), field.Name(), field.Type(), field.Type()))
		default:
			field.sortFilterQueryName = name
			decl.Fields = append(decl.Fields, field)
		}
	}
	for _, decl := range decls {
		if byMethod[decl.Method] == decl && !markedFor[decl.Method] {
			errs = append(errs, errors.Newf(sortFilterQueryUnmarked, pStruct.Name(), decl.Method, decl.Method))
		}
	}

	if len(errs) > 0 {
		return errors.Wrapf(errors.Join(errs...), "@%s annotation error", usesSortFilterQueryKeyword)
	}
	for _, decl := range decls {
		if byMethod[decl.Method] == decl {
			res.sortFilterQueries = append(res.sortFilterQueries, decl)
		}
	}

	return nil
}

// joinedFieldReadsNoRow reports whether a field a joined query works out reads a value
// where the query gives no row for the view's row: the empty value of a bool, a number
// or a text, the library's IFNULL, or NULL where the field takes it, a pointer, a slice
// or a struct UnwrappedNullType knows. A time or a date that is not a pointer has
// neither.
func joinedFieldReadsNoRow(field *resourceField) bool {
	if field.IsPointer() || field.IsSlice() || field.UnwrappedNullType() != nil {
		return true
	}
	basic, ok := types.Unalias(field.GoType()).Underlying().(*types.Basic)

	return ok && basic.Info()&(types.IsBoolean|types.IsInteger|types.IsFloat|types.IsString) != 0
}

// fieldOf returns the resource's field over the struct's field, nil where it has none.
func (r *resourceInfo) fieldOf(structField *parser.Field) *resourceField {
	for _, field := range r.Fields {
		if field.Field == structField {
			return field
		}
	}

	return nil
}

// SortFilterQueries lists the sort-filter queries the library joins that the view
// declares, in the order written, each with the fields marked for it: the view's
// generated SortFilterQueries names them. Empty on a view that declares none, which gets
// no such method.
func (r *resourceInfo) SortFilterQueries() []*sortFilterQueryDecl {
	return r.sortFilterQueries
}

// sortFilterMethods names the methods the view's sort-filter queries are read from,
// beside Subquery: each declared query's in the joined form, SortFilterSubquery where the
// view gives a whole second query, and none otherwise.
func (c *client) sortFilterMethods(res *resourceInfo) []string {
	if res.sortFilterForm == joinedSortFilterForm {
		methods := make([]string, 0, len(res.sortFilterQueries))
		for _, decl := range res.sortFilterQueries {
			methods = append(methods, decl.Method)
		}

		return methods
	}
	if c.hasSortFilterQuery(res) {
		return []string{sortFilterSubqueryMethodName}
	}

	return nil
}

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
// a view, and @sortFilterQuery on the struct: only a view has a query to join a
// sort-filter query to, or to write a second way. A mark with no query named is refused
// in the words of a whole second query's mark, one that names a query in the words of
// the joined queries.
func rejectSortFilterQuery(pStruct *parser.Struct, annotations genlang.StructAnnotations, kind string) error {
	var errs []error
	if annotations.Struct.Has(sortFilterQueryKeyword) {
		errs = append(errs, errors.Newf(notAViewDeclaration, pStruct.Name()))
	}
	for i, field := range pStruct.Fields() {
		if !annotations.Fields[i].Has(usesSortFilterQueryKeyword) {
			continue
		}
		if annotations.Fields[i].Get(usesSortFilterQueryKeyword) != "" {
			errs = append(errs, errors.Newf(notAViewMark, pStruct.Name(), field.Name()))

			continue
		}
		errs = append(errs, errors.Newf("struct %s field %s: @%s is only valid on a field of a view (@%s), which has a query to write a second way; this %s has none, so remove the annotation", pStruct.Name(), field.Name(), usesSortFilterQueryKeyword, virtualKeyword, kind))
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

// resolveSortFilterQueries holds each view's sort-filter queries to its methods, once the
// views' packages are loaded. A view of the joined form has a method for each query it
// declares, and no SortFilterSubquery method, which would mix the two forms. Otherwise a
// view that marks a field has the SortFilterSubquery method, and a view with the method
// marks a field. A view whose package was not loaded is left to resolvePublished, which
// refuses it.
func (c *client) resolveSortFilterQueries(resources []*resourceInfo) error {
	var errs []error
	for _, res := range resources {
		if !res.IsVirtual {
			continue
		}
		pkg := c.loadedPackages[res.PackageName()]
		if pkg == nil {
			continue
		}
		if res.sortFilterForm == joinedSortFilterForm {
			if c.hasSortFilterQuery(res) {
				errs = append(errs, errors.Newf(mixedSortFilterForms, res.Name()))

				continue
			}
			for _, decl := range res.sortFilterQueries {
				if methodDecl(pkg, res.Name(), decl.Method) == nil {
					errs = append(errs, errors.Newf(sortFilterQueryMethodless, res.Name(), decl.Method, res.Name(), decl.Method))
				}
			}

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
