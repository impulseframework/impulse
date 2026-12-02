// Package generation provides tools for generating resource-driven API boilerplate
// in Go & TypeScript based on Go structures and a Spanner DB schema.
//
// The complete reference for the comment annotations (@resource, @suppress, …) and
// struct tags the generator recognizes lives in the resource module's README.md
// (rendered on pkg.go.dev and GitHub).
package generation

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	// The generator renders Go and TypeScript source from its templates; html/template's
	// escaping would corrupt that output, so text/template is the right package here.
	// nosemgrep: go.lang.security.audit.xss.import-text-template.import-text-template
	"text/template"
	"unicode/utf8"

	"github.com/ettle/strcase"
	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/generation/internal/cache"
	"github.com/impulseframework/impulse/generation/internal/gomod"
	"github.com/impulseframework/impulse/generation/parser"
	"github.com/impulseframework/impulse/generation/parser/genlang"
	"github.com/impulseframework/impulse/internal/apptree"
	"github.com/impulseframework/impulse/resource"
	"github.com/impulseframework/impulse/resource/live"
	"golang.org/x/tools/go/packages"
)

var caser = strcase.NewCaser(false, nil, nil)

type client struct {
	loadPackages []string
	resource     packageDir
	// types are the application packages WithTypes names: loaded with the run, and
	// written into for the generated method pairs alone (storage.go, jsonmethods.go).
	types             []packageDir
	resources         []*resourceInfo
	computedResources []*computedResource
	rpcMethods        []*rpcMethodInfo
	// scheduledMethods are the @schedule methods, apart from rpcMethods: Cloud Scheduler
	// calls them under the scheduled prefix, and nothing that reads the methods a person
	// calls (an outlet, a permission, a browser client) sees them.
	scheduledMethods []*rpcMethodInfo
	// identityTree is the tree the generated management of every declared auth is
	// written into (GenerateIdentity), empty when the run generates none, and identity
	// the instances derived for the run, one per auth (prepareIdentity). Their
	// declarations and methods join resources and rpcMethods, each marked with its
	// instance, for the resource run and for every TypeScript target alike.
	identityTree packageDir
	identity     []*identityInstance
	// authStores are where each auth the program declares on an outlet keeps its groups
	// and the roles held on records (readAuthStores), read once a run, whether or not it
	// generates the auth's management: a who: may name the set of a person's groups of
	// any of them, and the columns that name a group are found by it (nameGroupColumns),
	// in every extraction of the run, a TypeScript target's among them.
	authStores []resource.RecordRoleStoreData
	// imports are the import paths WithImports names beyond what the run derives: the
	// escape hatch, each use of it a generator gap.
	imports []string
	// module is the main module, recorded from the resources package when the run loads
	// it: the output packages' import paths are its path plus their directory.
	module *packages.Module
	// modulePathRoot is the main module's path as go.mod states it, known before any
	// package is loaded: the import paths of the sources a run writes ahead of its load
	// (the generated management of an auth) are derived from it.
	modulePathRoot string
	// moduleRoot is the main module's directory, the root of the application's tree: a
	// run reads the application's auths from it (treeAuthNames). A generator built with
	// none, as a test builds one, reads no tree.
	moduleRoot string
	// treeAuths are the auth packages of the application's tree, read once a run.
	treeAuths     []string
	treeAuthsRead bool
	// outputs are the packages the run writes generated files into (the handlers and the
	// routes), whose import paths are derived from the module.
	outputs             []packageDir
	rpc                 packageDir
	computed            packageDir
	virtual             packageDir
	migrationSourceURLs []string
	tableMap            map[string]*tableMetadata
	enumValues          map[string][]*enumData
	// enumerateTables maps an enum table's name to the named type whose @enumerate
	// declares it (registerEnumerations). A table named here is an enumeration: its
	// rows are the program's constants, so a struct backing it is read-only and a
	// foreign key into it renders from the generated values, not from a resource.
	enumerateTables map[string]string
	// features are the feature flag declarations the resources package's
	// resource.Feature constants make, by constant (registerFeatures); every
	// @feature resolves against them. featureDeclarations is the same set in constant
	// order, what Features() lists.
	features            map[string]resource.FeatureDeclaration
	featureDeclarations []resource.FeatureDeclaration
	pluralOverrides     map[string]string
	// loadedPackages are the packages the run loaded, by package name, so the
	// @typescript reader finds a type's declaration without loading its package again.
	loadedPackages map[string]*packages.Package
	// leafResolver resolves Go types to TypeScript leaves for every path: the built-in
	// table and the @typescript declarations read through tsDecls. Built on first use.
	leafResolver *leafResolver
	tsDecls      *typescriptDecls
	consolidateConfig
	genRPCMethods          bool
	genComputedResources   bool
	genVirtualResources    bool
	spannerEmulatorVersion string
	// generatorVersion is the version of the generator in the running binary
	// (generatorVersion), which the saved schema is keyed on beside the emulator's.
	generatorVersion string
	FileWriter
	// output records the directories the run writes generated files into and the files
	// it wrote, for the atomic writes and the stale sweep at the end of the run.
	output   generatedOutput
	genCache *cache.Cache
}

func newClient(ctx context.Context, resourcePackageDir string, migrationSourceURL []string, opts []option) (_ *client, err error) {
	modInfo, err := gomod.Info()
	if err != nil {
		return nil, errors.Wrap(err, "gomod.Info()")
	}

	if err := os.Chdir(modInfo.AbsolutePath); err != nil {
		return nil, errors.Wrap(err, "os.Chdir()")
	}

	// The cache holds a lock on the package's cache until it is closed, and other
	// generators over the package wait for it, so a client that fails here closes it.
	gCache, err := cache.New(genCacheDir)
	if err != nil {
		return nil, errors.Wrap(err, "cache.New()")
	}
	defer func() {
		if err != nil {
			closeAfterFailure(gCache.Close, "cache.Cache.Close()")
		}
	}()

	c := &client{
		migrationSourceURLs: migrationSourceURL,
		genCache:            gCache,
		modulePathRoot:      modInfo.PackageName,
		moduleRoot:          modInfo.AbsolutePath,
	}
	if err := resolveOptions(c, opts); err != nil {
		return nil, err
	}
	// The emulator's image is named by this version, and there is no default: an image
	// with no tag is refused by the container runtime, and the moving tag would read
	// the schema with whatever emulator a machine last pulled.
	if c.spannerEmulatorVersion == "" {
		return nil, errors.New("no Spanner emulator version is set: the generator reads the schema through the emulator, so set the version to run with WithSpannerEmulatorVersion()")
	}

	c.loadPackages = append(c.loadPackages, resourcePackageDir)
	c.resource = packageDir(resourcePackageDir)
	c.migrationSourceURLs = migrationSourceURL
	// A test names the generator's version to stand for another build of it.
	if c.generatorVersion == "" {
		c.generatorVersion = runningGeneratorVersion()
	}

	if c.spannerEmulatorVersion == latestEmulatorVersion {
		log.Printf("\x1b[33mThe Spanner emulator version is %q, so the schema cache cannot tell when the image behind it changes. Pin a version with WithSpannerEmulatorVersion() so every run reads the schema with the same emulator.\x1b[39m\n", latestEmulatorVersion)
	}

	isSchemaClean, err := c.isSchemaClean()
	if err != nil {
		return nil, err
	}

	switch {
	case isSchemaClean:
		if loaded, err := c.loadAllCachedData(); err != nil {
			return nil, err
		} else if loaded {
			break
		}

		fallthrough
	default:
		for _, migrationSource := range migrationSourceURL {
			hashedMigrationSourceURL, err := hashString(migrationSource)
			if err != nil {
				return nil, err
			}
			migrationCachePath := filepath.Join("migrations", fmt.Sprintf("%x", hashedMigrationSourceURL))

			if err := c.genCache.DeleteSubpath(migrationCachePath); err != nil {
				return nil, errors.Wrap(err, "cache.Cache.DeleteSubpath()")
			}
		}

		// The schemas saved for these migrations go with them, those read by other
		// emulator and generator versions included, so the entry this run saves is the
		// only one left.
		schemaCachePath, err := c.spannerSchemaCachePath()
		if err != nil {
			return nil, err
		}
		if err := c.genCache.DeleteSubpath(schemaCachePath); err != nil {
			return nil, errors.Wrap(err, "cache.Cache.DeleteSubpath()")
		}

		if err := c.runSpanner(ctx, c.spannerEmulatorVersion, migrationSourceURL); err != nil {
			return nil, err
		}
	}

	return c, nil
}

func (c *client) Close() error {
	if err := c.genCache.Close(); err != nil {
		return errors.Wrap(err, "cache.Cache.Close()")
	}

	return nil
}

// closeAfterFailure closes what a constructor opened when the construction failed. The
// construction's failure is the one answered, so a failure to close is logged.
func closeAfterFailure(closeFn func() error, name string) {
	if err := closeFn(); err != nil {
		log.Print(errors.Wrap(err, name))
	}
}

func (c *client) HasNullBoolean() bool {
	for _, res := range c.resources {
		if res.HasNullBool() {
			return true
		}
	}

	return false
}

// notePackages records the packages a run loaded, for the @typescript reader and the
// import resolution, and the main module from the resources package among them.
func (c *client) notePackages(packageMap map[string]*packages.Package) {
	c.loadedPackages = packageMap
	c.tsDecls = nil
	c.leafResolver = nil
	if resources := packageMap[c.resource.Package()]; resources != nil && resources.Module != nil {
		c.module = resources.Module
	}
}

// treeAuthNames lists the auth packages in the application's tree by name, in name
// order, by the rule impulse check finds an auth package by (apptree.AuthPackages): a
// package directly under an auth directory that constructs a session Auth. The tree is
// read once a run. A generator with no module root reads none.
func (c *client) treeAuthNames() ([]string, error) {
	if c.moduleRoot == "" || c.treeAuthsRead {
		return c.treeAuths, nil
	}
	names, err := apptree.AuthPackages(c.moduleRoot)
	if err != nil {
		return nil, errors.Wrap(err, "apptree.AuthPackages()")
	}
	c.treeAuths, c.treeAuthsRead = names, true

	return names, nil
}

// leaves is the run's leaf resolver: the built-in table and the @typescript
// declarations, read from the loaded packages and, for a type declared elsewhere, from
// its package on first sight.
func (c *client) leaves() *leafResolver {
	if c.leafResolver == nil {
		if c.tsDecls == nil {
			c.tsDecls = newTypescriptDecls(c.loadedPackages)
		}
		c.leafResolver = newLeafResolver(c.tsDecls.declFor, c.tsDecls.rhsFor)
	}

	return c.leafResolver
}

// ResourceTypeImports lists the imports the resources file needs: the @typescript
// declarations behind every table, view, and computed field on this outlet, grouped
// per module.
func (c *client) ResourceTypeImports() []tsImportGroup {
	var imports []*tsImport
	for _, res := range c.resources {
		for _, field := range res.Fields {
			imports = append(imports, field.tsImport)
		}
		for _, shape := range res.ColumnShapes {
			imports = append(imports, shape.TypescriptImports()...)
		}
	}
	for _, res := range c.computedResources {
		imports = append(imports, res.Shape.TypescriptImports()...)
	}

	return groupImports(imports)
}

// MethodTypeImports lists the imports the methods file needs: the @typescript
// declarations behind every request and result field on this outlet, grouped per
// module.
func (c *client) MethodTypeImports() []tsImportGroup {
	var imports []*tsImport
	for _, method := range c.rpcMethods {
		imports = append(imports, method.Request.TypescriptImports()...)
		imports = append(imports, method.Result.TypescriptImports()...)
	}

	return groupImports(imports)
}

func (c *client) hasRPCMethodWithEnumeratedResource() bool {
	for _, rpcMethod := range c.rpcMethods {
		if rpcMethod.hasEnumeratedResource() {
			return true
		}
	}

	return false
}

func (c *client) hasRPCMethods() bool {
	return len(c.rpcMethods) > 0
}

// hasRPCMethodWithTarget reports whether a method runs against a row (@target, a
// transition's target included) or, naming no row, is offered on the rows of resources
// (@callerEnters(Row, ...)): its metadata names the rows' resources, so the methods file
// imports the resource names.
func (c *client) hasRPCMethodWithTarget() bool {
	for _, rpcMethod := range c.rpcMethods {
		if rpcMethod.Target != nil || len(rpcMethod.OfferedOn) != 0 {
			return true
		}
	}

	return false
}

// localPackageImports renders the import block the templates share, one quoted path per
// line: every import path the run derives (importPaths). The import fixer then keeps the
// ones each file references.
func (c *client) localPackageImports() string {
	paths := c.importPaths()
	if len(paths) == 0 {
		return ""
	}

	return `"` + strings.Join(paths, "\"\n\t\"") + `"`
}

// importPaths are the import paths generated code may reference, sorted: every package
// the run loaded (its path from the type checker: the resources package and the RPC,
// virtual, computed and WithTypes packages), the output packages (the module path plus
// their directory), and the paths WithImports names. Standard-library paths WithImports
// names are left out: goimports resolves them natively into the standard-library group,
// and rendering them here would put them in the local group, where format-on-save
// reorders them (generated output must be a fixed point of format-on-save).
func (c *client) importPaths() []string {
	set := map[string]bool{}
	for _, pkg := range c.loadedPackages {
		if pkg != nil && pkg.PkgPath != "" {
			set[pkg.PkgPath] = true
		}
	}
	for _, dir := range c.outputs {
		if p, ok := c.outputPath(dir); ok {
			set[p] = true
		}
	}
	for _, p := range c.imports {
		if isStandardLibrary(p) {
			continue
		}
		set[p] = true
	}
	if len(set) == 0 {
		return nil
	}
	paths := make([]string, 0, len(set))
	for p := range set {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	return paths
}

// outputPath is an output package's import path: the module path plus the package
// directory, known once the run has loaded the resources package. The run works from
// the module root (newClient changes into it), so a relative directory is relative to
// the module; an absolute one is taken relative to the module directory. A directory
// outside the module has no path here.
func (c *client) outputPath(dir packageDir) (string, bool) {
	if c.module == nil || c.module.Path == "" || dir == "" {
		return "", false
	}
	rel := filepath.Clean(dir.Dir())
	if filepath.IsAbs(rel) {
		var err error
		if rel, err = filepath.Rel(c.module.Dir, rel); err != nil {
			return "", false
		}
	}
	if rel == "." {
		return c.module.Path, true
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}

	return c.module.Path + "/" + filepath.ToSlash(rel), true
}

// isStandardLibrary reports whether an import path is the standard library's: its first
// element carries no dot.
func isStandardLibrary(importPath string) bool {
	root, _, _ := strings.Cut(importPath, "/")

	return !strings.Contains(root, ".")
}

// fixerImports seeds the import fixer: every loaded package under its type-checked name
// (authoritative), and every output package under its directory's base name, which is
// its package name by construction (the templates write package {{ .Package }} from it).
func (c *client) fixerImports() []fixerImport {
	var imports []fixerImport
	for name, pkg := range c.loadedPackages {
		if pkg != nil && pkg.PkgPath != "" {
			pkgName := pkg.Name
			if pkgName == "" {
				pkgName = name
			}
			imports = append(imports, fixerImport{name: pkgName, path: pkg.PkgPath})
		}
	}
	for _, dir := range c.outputs {
		if p, ok := c.outputPath(dir); ok {
			imports = append(imports, fixerImport{name: dir.Package(), path: p})
		}
	}
	sort.Slice(imports, func(i, j int) bool {
		return imports[i].path < imports[j].path
	})

	return imports
}

func (t *tableMetadata) addSchemaResult(result *informationSchemaResult) {
	column, ok := t.Columns[result.ColumnName]
	if !ok {
		column = columnMeta{
			OrdinalPosition:    result.OrdinalPosition - 1, // SQL is 1-indexed. For consistency with JavaScript & Go we translate to 0-indexed
			KeyOrdinalPosition: result.KeyOrdinalPosition - 1,
		}
	}

	if result.IsPrimaryKey {
		t.PkCount++
		column.IsPrimaryKey = true
	}

	if result.IsForeignKey {
		column.IsForeignKey = true

		if result.ReferencedTable != nil {
			column.ReferencedTable = *result.ReferencedTable
		}

		if result.ReferencedColumn != nil {
			column.ReferencedColumn = *result.ReferencedColumn
		}
	}

	column.IsNullable = result.IsNullable
	column.HasDefault = result.HasDefault
	column.Default = valueOrEmpty(result.ColumnDefault)
	column.SpannerType = result.SpannerType
	column.GenerationExpression = valueOrEmpty(result.GenerationExpression)

	t.Columns[result.ColumnName] = column
}

// addIndexResult folds one row of the index query into the table's index list: rows
// arrive grouped by index, key columns in ordinal order, and a row with no ordinal
// position is a stored column.
func (t *tableMetadata) addIndexResult(result *indexSchemaResult) {
	if len(t.Indexes) == 0 || t.Indexes[len(t.Indexes)-1].Name != result.IndexName {
		t.Indexes = append(t.Indexes, indexMeta{
			Name:         result.IndexName,
			PrimaryKey:   result.IndexType == primaryKeyIndexType,
			Search:       result.IndexType == searchIndexType,
			Unique:       result.IsUnique,
			NullFiltered: result.IsNullFiltered,
			Managed:      result.IsManaged,
		})
	}

	index := &t.Indexes[len(t.Indexes)-1]
	if result.OrdinalPosition == nil {
		index.Storing = append(index.Storing, result.ColumnName)

		return
	}

	index.Key = append(index.Key, indexColumn{
		Column:     result.ColumnName,
		Descending: result.ColumnOrdering != nil && *result.ColumnOrdering == descendingOrdering,
	})
}

// addForeignKeyResult folds one row of the foreign key query into the table's foreign
// keys: rows arrive grouped by constraint, its columns in constraint order.
func (t *tableMetadata) addForeignKeyResult(result *foreignKeySchemaResult) {
	if len(t.ForeignKeys) == 0 || t.ForeignKeys[len(t.ForeignKeys)-1].Name != result.ConstraintName {
		t.ForeignKeys = append(t.ForeignKeys, foreignKeyMeta{
			Name:            result.ConstraintName,
			ReferencedTable: valueOrEmpty(result.ReferencedTable),
			DeleteRule:      valueOrEmpty(result.DeleteRule),
		})
	}

	foreignKey := &t.ForeignKeys[len(t.ForeignKeys)-1]
	foreignKey.Columns = append(foreignKey.Columns, result.ColumnName)
	if result.ReferencedColumn == nil {
		// A column with no match leaves the constraint unresolved as a whole.
		foreignKey.ReferencedTable = ""

		return
	}
	foreignKey.ReferencedColumns = append(foreignKey.ReferencedColumns, *result.ReferencedColumn)
}

// deriveIndexFlags sets the per-column index flags from the index composition. A
// column that leads some index, the PRIMARY_KEY index and Spanner's managed
// foreign-key indexes included, is indexed: a filter on it alone has a seek path, a
// read of the index from a known key prefix. A trailing key column and a stored column
// are not: a predicate on either alone scans the index, so the tag they would carry
// would promise a path the schema does not give. Whether a trailing column has one
// with the tenant bound before it is a resource-level fact (deriveTenantIndexFlags).
// A column that is the whole key of a unique index, the primary key included,
// identifies a row on its own. Null filtering does not disqualify: such an index still
// enforces one row per non-null value, and the subject subquery compares by equality,
// which never matches NULL. A search index gives no column a seek: its key is its
// token columns, which no field carries, and its partition column, which the search
// functions bind (search.go). The index list is the fact the schema read records and
// the cache keeps; the flags are derived from it on every read and every cache load,
// never trusted from storage, so a cache an earlier generator wrote cannot carry a flag
// this one no longer derives.
func (t *tableMetadata) deriveIndexFlags() {
	for name, column := range t.Columns {
		column.IsIndex, column.IsUniqueIndex = false, false
		t.Columns[name] = column
	}

	for _, index := range t.Indexes {
		if len(index.Key) == 0 || index.Search {
			continue
		}
		leading := index.Key[0].Column
		column, ok := t.Columns[leading]
		if !ok {
			continue
		}
		column.IsIndex = true
		if index.Unique && len(index.Key) == 1 {
			column.IsUniqueIndex = true
		}
		t.Columns[leading] = column
	}
}

// deriveColumnReferences sets the table and column a column references, for every column
// that a foreign key of its table holds. The column query answers, for each column, the
// largest table name and the largest column name among everything the column leads to,
// each taken on its own, and one step on: exact where a column leads to one table and
// column, but for a tenant column in a key of its own and in keys of two columns, or
// carried in a key of two columns to such a column, a table and a column that may not
// belong together. Each column is read from the whole foreign keys alone
// (columnReference), never from another column's reference, so the order the tables are
// visited in changes nothing. Only foreign keys the read matched column by column count:
// a column no such key holds keeps what the query read. Like the index flags, it runs on
// every read and every cache load, so a cache an earlier generator wrote cannot carry the
// query's answer.
func deriveColumnReferences(tableMap map[string]*tableMetadata) {
	for name, table := range tableMap {
		for column, meta := range table.Columns {
			if len(table.resolvedKeysHolding(column)) == 0 {
				continue
			}
			meta.ReferencedTable, meta.ReferencedColumn = columnReference(tableMap, name, column)
			table.Columns[column] = meta
		}
	}
}

// tableColumn is one column of one table.
type tableColumn struct {
	table, column string
}

// columnReference is the table and column that a column of the named table references,
// read from its foreign keys. The column reads its own foreign key (ownReference). Where
// the column that key names is only carried along in foreign keys of several columns, the
// read goes on through that column's own key, however many tables it is carried through,
// and stops where a table and column come round again. Then, where the column it has
// reached is held by a foreign key of its table, one step on, as the query goes, and never
// two. A column whose every foreign key pairs it with itself references nothing. The
// column is held by at least one resolved foreign key.
func columnReference(tableMap map[string]*tableMetadata, name, column string) (referencedTable, referencedColumn string) {
	if tableMap[name].pairsOnlyWithItself(name, column) {
		return "", ""
	}
	referencedTable, referencedColumn = tableMap[name].ownReference(name, column)
	seen := map[tableColumn]bool{{name, column}: true}
	for {
		next, ok := tableMap[referencedTable]
		if !ok || !next.onlyCarried(referencedColumn) {
			break
		}
		seen[tableColumn{referencedTable, referencedColumn}] = true
		carriedTable, carriedColumn := next.ownReference(referencedTable, referencedColumn)
		if seen[tableColumn{carriedTable, carriedColumn}] {
			return referencedTable, referencedColumn
		}
		referencedTable, referencedColumn = carriedTable, carriedColumn
	}
	if next, ok := tableMap[referencedTable]; ok && len(next.resolvedKeysHolding(referencedColumn)) > 0 {
		referencedTable, referencedColumn = next.ownReference(referencedTable, referencedColumn)
	}

	return referencedTable, referencedColumn
}

// heldColumn is one foreign key that holds a column, with the column's position in it.
type heldColumn struct {
	key      *foreignKeyMeta
	position int
}

// pairsWithItself reports whether the foreign key, one of the named table's, pairs the
// column it holds with that same column: a key to the table's own rows that leads back to
// the column.
func (h heldColumn) pairsWithItself(table string) bool {
	return h.key.ReferencedTable == table && h.key.ReferencedColumns[h.position] == h.key.Columns[h.position]
}

// resolvedKeysHolding is the table's foreign keys that hold the column and that the read
// matched column by column: each names a referenced table and as many referenced columns
// as it has columns.
func (t *tableMetadata) resolvedKeysHolding(column string) []heldColumn {
	var held []heldColumn
	for i := range t.ForeignKeys {
		key := &t.ForeignKeys[i]
		if key.ReferencedTable == "" || len(key.ReferencedColumns) != len(key.Columns) {
			continue
		}
		if position := slices.Index(key.Columns, column); position >= 0 {
			held = append(held, heldColumn{key: key, position: position})
		}
	}

	return held
}

// pairsOnlyWithItself reports whether every resolved foreign key of the named table that
// holds the column pairs it with itself.
func (t *tableMetadata) pairsOnlyWithItself(name, column string) bool {
	return !slices.ContainsFunc(t.resolvedKeysHolding(column), func(h heldColumn) bool {
		return !h.pairsWithItself(name)
	})
}

// onlyCarried reports whether the column is held by resolved foreign keys of the table and
// every one of them has several columns: the column is carried along beside others, with
// no foreign key of its own.
func (t *tableMetadata) onlyCarried(column string) bool {
	held := t.resolvedKeysHolding(column)

	return len(held) > 0 && !slices.ContainsFunc(held, func(h heldColumn) bool {
		return len(h.key.Columns) == 1
	})
}

// ownReference is the table and column that a column of the named table references by
// its own foreign key: among the table's resolved foreign keys that hold it, the one with
// the fewest columns, the first by name among equals. A key that pairs the column with
// itself is passed over when another holds the column, since it leads back to the column.
// The column is held by at least one resolved foreign key.
func (t *tableMetadata) ownReference(name, column string) (referencedTable, referencedColumn string) {
	held := t.resolvedKeysHolding(column)
	others := slices.DeleteFunc(slices.Clone(held), func(h heldColumn) bool {
		return h.pairsWithItself(name)
	})
	if len(others) > 0 {
		held = others
	}
	own := slices.MinFunc(held, func(a, b heldColumn) int {
		if byLength := cmp.Compare(len(a.key.Columns), len(b.key.Columns)); byLength != 0 {
			return byLength
		}

		return strings.Compare(a.key.Name, b.key.Name)
	})

	return own.key.ReferencedTable, own.key.ReferencedColumns[own.position]
}

func (c *client) tableMetadataFor(resourceName string) (*tableMetadata, error) {
	table, ok := c.tableMap[c.pluralize(resourceName)]
	if !ok {
		return nil, errors.Newf("table %q not found in database", c.pluralize(resourceName))
	}

	return table, nil
}

func (c *client) templateFuncs() map[string]any {
	templateFuncs := map[string]any{
		"Pluralize": c.pluralize,
		"GoCamel":   strcase.ToGoCamel,
		"GoCamelConcat": func(parts ...string) string {
			return strcase.ToGoCamel(strings.Join(parts, ""))
		},
		"Camel":                        strcase.ToCamel,
		"Pascal":                       strcase.ToPascal,
		"Kebab":                        strcase.ToKebab,
		"DisplayType":                  renderDisplayType,
		"Add":                          func(a, b int) int { return a + b },
		"EnumerationLiteral":           enumerationLiteral,
		"FormatResourceInterfaceTypes": c.formatResourceInterfaceTypes,
		"FormatRPCInterfaceTypes":      formatRPCInterfaceTypes,
		"PrivateType": func(s string) string {
			r, runeWidth := utf8.DecodeRuneInString(s)
			lowerFirst := strings.ToLower(string(r))

			return lowerFirst + s[runeWidth:]
		},
		"SanitizeIdentifier":      sanitizeEnumIdentifier,
		"TypescriptMethodImports": typescriptMethodImports,
		"TypescriptNamespace":     typescriptNamespace,
		"TypescriptNamespaceOf":   typescriptNamespaceOf,
		"TypescriptConstImports":  typescriptConsImports,
		"PermissionConstant":      permissionConstant,
		"ScopeConstant":           scopeConstant,
		"MaskingConstant":         maskingConstant,
		"ClassConstant":           classConstantName,
		"BindingHops":             bindingHopsLiteral,
		"SubjectParts":            subjectPartsLiteral,
		"SubjectDomain":           subjectDomainLiteral,
		// The feature flag routes under an outlet's prefix and the read route's
		// parameter, from the resource package's constants, so the routes, the router
		// tests and the TypeScript descriptor spell them once.
		"FeaturesRoute": func() string {
			return resource.FeaturesRoute
		},
		"FeatureFlagsRoute": func() string {
			return resource.FeatureFlagsRoute
		},
		"SetFeatureRoute": func() string {
			return resource.SetFeatureRoute
		},
		"FeatureFlagChangesRoute": func() string {
			return resource.FeatureFlagChangesRoute
		},
		// The header a request asks a method's warning with, from the resource package's
		// constant, so the frames' refusal spells it as the frame reads it.
		"WarningHeader": func() string {
			return resource.WarningHeader
		},
		"FeatureFlagNameParam": func() string {
			return string(resource.FeatureFlagNameParam)
		},
		// RouteHandler pairs a route with the file's resource package for the routes
		// template's handler expression, which names the gate's constant.
		"RouteHandler": func(resourcePackage string, route *generatedRoute) routeHandlerData {
			return routeHandlerData{Route: route, ResourcePackage: resourcePackage}
		},
		// The live routes under an outlet's prefix, from the live package's constants,
		// so the routes, the router tests and the TypeScript descriptor spell them once.
		"LiveRenewRoute": func() string {
			return live.RenewRoute
		},
		"LiveUnsubscribeRoute": func() string {
			return live.UnsubscribeRoute
		},
		"LiveTokenRoute": func() string {
			return live.TokenRoute
		},
	}

	return templateFuncs
}

// bindingHopsLiteral renders a binding path as its Path field literal, or
// nothing for a column binding — shared by every binding kind the collection
// template emits.
func bindingHopsLiteral(path []resource.BindingHop) string {
	if len(path) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString(", Path: []resource.BindingHop{")
	for i, hop := range path {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "{Table: %q, JoinColumn: %q, Column: %q}", hop.Table, hop.JoinColumn, hop.Column)
	}
	b.WriteString("}")

	return b.String()
}

// subjectPartsLiteral renders the two parts a subject set's definition may write,
// who: and where:, as the trailing fields of its SubjectBindingData literal. A set
// that writes neither renders nothing, so its literal is the one it has always had.
func subjectPartsLiteral(who []resource.SubjectWhoData, where *resource.SubjectWhereData) string {
	var b strings.Builder
	if len(who) > 0 {
		b.WriteString(", Who: []resource.SubjectWhoData{")
		for i, test := range who {
			if i > 0 {
				b.WriteString(", ")
			}
			fmt.Fprintf(&b, "{Column: %q", test.Column)
			if test.Set != "" {
				fmt.Fprintf(&b, ", Set: %q", test.Set)
			}
			b.WriteString("}")
		}
		b.WriteString("}")
	}
	if where != nil {
		fmt.Fprintf(&b, ", Where: &resource.SubjectWhereData{Condition: %q, Columns: []resource.SubjectColumnData{", where.Condition)
		for i, column := range where.Columns {
			if i > 0 {
				b.WriteString(", ")
			}
			fmt.Fprintf(&b, "{Name: %q, Column: %q, Type: %q}", column.Name, column.Column, column.Type)
		}
		b.WriteString("}}")
	}

	return b.String()
}

// subjectDomainLiteral renders a subject set's own way to a row's tenant as the
// trailing Domain field of its SubjectBindingData literal. A set that names none
// renders nothing, so its literal is the one it has always had.
func subjectDomainLiteral(domain *resource.DomainBindingData) string {
	if domain == nil {
		return ""
	}

	return fmt.Sprintf(", Domain: &resource.DomainBindingData{Column: %q%s}", domain.Column, bindingHopsLiteral(domain.Path))
}

// permissionConstant renders a permission as its accesstypes constant when one exists,
// falling back to a typed conversion for permissions outside the standard set.
func permissionConstant(p accesstypes.Permission) string {
	switch p {
	case accesstypes.Create:
		return "accesstypes.Create"
	case accesstypes.Read:
		return "accesstypes.Read"
	case accesstypes.List:
		return "accesstypes.List"
	case accesstypes.Update:
		return "accesstypes.Update"
	case accesstypes.Delete:
		return "accesstypes.Delete"
	case accesstypes.Execute:
		return "accesstypes.Execute"
	case accesstypes.NullPermission:
		return "accesstypes.NullPermission"
	default:
		return fmt.Sprintf("accesstypes.Permission(%q)", string(p))
	}
}

// scopeConstant renders a permission scope as its accesstypes constant when one exists.
// maskingConstant renders a masking behavior as the resource package constant
// that names it.
func maskingConstant(m resource.Masking) string {
	switch m {
	case resource.MaskingPositional:
		return "resource.MaskingPositional"
	case resource.MaskingConcealing:
		return "resource.MaskingConcealing"
	default:
		return fmt.Sprintf("resource.Masking(%q)", string(m))
	}
}

func scopeConstant(s accesstypes.PermissionScope) string {
	switch s {
	case accesstypes.GlobalPermissionScope:
		return "accesstypes.GlobalPermissionScope"
	case accesstypes.DomainPermissionScope:
		return "accesstypes.DomainPermissionScope"
	default:
		return fmt.Sprintf("accesstypes.PermissionScope(%q)", string(s))
	}
}

func (c *client) generateTemplateOutput(templateName, fileTemplate string, data any) ([]byte, error) {
	tmpl, err := template.New(templateName).Funcs(c.templateFuncs()).Parse(fileTemplate)
	if err != nil {
		return nil, errors.Wrap(err, "template.Parse()")
	}

	buf := bytes.NewBuffer([]byte{})
	if err := tmpl.Execute(buf, data); err != nil {
		return nil, errors.Wrap(err, "tmpl.Execute()")
	}

	return buf.Bytes(), nil
}

// writeFormattedGoFile renders a Go file template and formats the result fully in memory,
// only writing destinationPath once the content is known good, so a template or format
// error cannot leave behind an empty or partial generated file.
func (c *client) writeFormattedGoFile(destinationPath, templateName, fileTemplate string, data any) error {
	output, err := c.generateTemplateOutput(templateName, fileTemplate, data)
	if err != nil {
		return errors.Wrap(err, "generateTemplateOutput()")
	}

	formattedOutput, err := c.formatGoBytes(destinationPath, templateName, output, data)
	if err != nil {
		return err
	}

	if err := c.output.writeGeneratedFile(destinationPath, formattedOutput); err != nil {
		return errors.Wrap(err, "generatedOutput.writeGeneratedFile()")
	}

	return nil
}

// formatGoBytes formats rendered Go source. The file's import block is resolved
// locally, never through goimports' import resolution (which shells out to the go
// command and can scan the module cache, costing upwards of a second per file): the
// fixer knows the derived packages (loaded and written), the WithImports paths and the
// type imports the template payload declares when it implements typeImporter, which
// scopes resolution to exactly the parsed types the file renders — two resources may
// use same-named packages from different paths without affecting each other's files.
// A referenced qualifier none of those resolve is a generation error naming the file,
// the template and the qualifier: the gap is reproduced in a resource/generation test
// and closed, and WithImports names the path until it is.
func (c *client) formatGoBytes(destinationPath, templateName string, output []byte, data any) ([]byte, error) {
	var typeImports []fixerImport
	if importer, ok := data.(typeImporter); ok {
		typeImports = importer.typeImports()
	}

	fixer := newImportFixer(append(c.fixerImports(), typeImports...), c.imports)
	fixed, unknown, err := fixer.fix(destinationPath, output)
	if err != nil {
		return nil, errors.Wrapf(err, "import resolution for %s (template %s)", destinationPath, templateName)
	}
	if len(unknown) > 0 {
		return nil, errors.Newf("import resolution for %s (template %s) cannot resolve qualifier(s) %v: the generator derives every import path from the packages it loads and writes; a path beyond those is a generator gap to file, and WithImports names it until it is fixed", destinationPath, templateName, unknown)
	}

	return c.formatBytes(destinationPath, fixed)
}

// retrieveDatabaseEnumValues resolves every @enumerate named type against the schema's
// enum values, returning the values keyed by type name alongside each type's table
// name (the TypeScript generator's outlet filter matches tables to resources).
func (c *client) retrieveDatabaseEnumValues(namedTypes []*parser.NamedType) (values map[string][]*enumData, tables map[string]string, err error) {
	enumMap := make(map[string][]*enumData)
	enumTables := make(map[string]string)
	for _, namedType := range namedTypes {
		scanner := genlang.NewScanner(resourceKeywords())
		annotations, err := scanner.ScanNamedType(namedType)
		if err != nil {
			return nil, nil, errors.Wrap(err, "scanner.ScanNamedType()")
		}

		var tableName string
		if annotations.Named.Has(enumerateKeyword) {
			tableName = string(annotations.Named.Get(enumerateKeyword))
		} else {
			continue
		}

		if t := namedType.TypeName(); t != stringGoType {
			return nil, nil, errors.Newf("cannot enumerate type %q, underlying type must be %q, found %q", namedType.Name(), stringGoType, t)
		}

		data, ok := c.enumValues[tableName]
		if !ok {
			return nil, nil, errors.Newf("cannot enumerate type %q, tableName %q has no values or does not exist", namedType.Name(), tableName)
		}

		enumMap[namedType.Name()] = data
		enumTables[namedType.Name()] = tableName
	}

	return enumMap, enumTables, nil
}

// registerEnumerations records which tables the package's @enumerate types name, so
// resource extraction and TypeScript metadata can treat a foreign key into one, or a
// struct backing one, as an enumeration. It reads the same declarations enum
// generation does and must run before structsToResources.
func (c *client) registerEnumerations(namedTypes []*parser.NamedType) error {
	_, tables, err := c.retrieveDatabaseEnumValues(namedTypes)
	if err != nil {
		return errors.Wrap(err, "retrieveDatabaseEnumValues()")
	}
	c.enumerateTables = make(map[string]string, len(tables))
	for typeName, tableName := range tables {
		c.enumerateTables[tableName] = typeName
	}

	return nil
}

// enumerationOf returns the @enumerate type behind a table, and whether there is one.
func (c *client) enumerationOf(tableName string) (string, bool) {
	typeName, ok := c.enumerateTables[tableName]

	return typeName, ok
}

// pluralize returns the plural form of value: an explicit override if one is
// configured (see WithPluralOverrides), otherwise standard English suffix rules —
// consonant+y becomes "ies", vowel+z doubles the z ("Quizzes"), a sibilant ending
// (s, x, z, ch, sh) takes "es", and everything else takes "s". Names these rules
// get wrong belong in the project's WithPluralOverrides. It is read-only and safe
// to call from concurrent generation phases.
func (c *client) pluralize(value string) string {
	if plural, ok := c.pluralOverrides[value]; ok {
		return plural
	}

	toLower := strings.ToLower(value)
	switch {
	case strings.HasSuffix(toLower, "y") && len(toLower) > 1 && !isVowel(toLower[len(toLower)-2]):
		return value[:len(value)-1] + "ies"
	case strings.HasSuffix(toLower, "z") && len(toLower) > 1 && isVowel(toLower[len(toLower)-2]):
		return value + "zes"
	case strings.HasSuffix(toLower, "s"), strings.HasSuffix(toLower, "x"), strings.HasSuffix(toLower, "z"),
		strings.HasSuffix(toLower, "ch"), strings.HasSuffix(toLower, "sh"):
		return value + "es"
	default:
		return value + "s"
	}
}

func isVowel(b byte) bool {
	switch b {
	case 'a', 'e', 'i', 'o', 'u':
		return true
	default:
		return false
	}
}

// removeGeneratedFiles removes the previous run's stale output from directory: the
// generated files there, by method, that this run did not write (written holds the
// paths it did). A generated file is a .go, .ts, .dot or .json file; nothing else is
// read or touched. It runs after the run has written everything, so a package compiling
// against the tree during the run never misses a file. A directory that does not exist
// holds nothing to remove. It answers the paths of the files it removed.
func removeGeneratedFiles(directory string, method generatedFileDeleteMethod, written map[string]struct{}) ([]string, error) {
	log.Printf("removing stale generated files in directory %q...", directory)
	dir, err := os.Open(directory)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.Wrap(err, "os.Open()")
	}
	defer dir.Close()

	files, err := dir.Readdirnames(0)
	if err != nil {
		return nil, errors.Wrap(err, "dir.Readdirnames()")
	}

	if err := dir.Close(); err != nil {
		return nil, errors.Wrap(err, "dir.Close()")
	}

	var removed []string
	for _, f := range files {
		if !strings.HasSuffix(f, ".go") && !strings.HasSuffix(f, ".ts") && !strings.HasSuffix(f, ".dot") && !strings.HasSuffix(f, ".json") {
			continue
		}
		if _, ok := written[filepath.Join(directory, f)]; ok {
			continue
		}

		stale, err := isStaleGeneratedFile(directory, f, method)
		if err != nil {
			return removed, err
		}
		if !stale {
			continue
		}
		if err := os.Remove(filepath.Join(directory, f)); err != nil {
			return removed, errors.Wrap(err, "os.Remove()")
		}
		removed = append(removed, filepath.Join(directory, f))
	}

	return removed, nil
}

// isStaleGeneratedFile reports whether a file the run did not write is one the generator
// owns in its directory, by the directory's method: named with the generated prefix,
// opening with the generation header, or named as a method's file is.
func isStaleGeneratedFile(directory, file string, method generatedFileDeleteMethod) (bool, error) {
	switch method {
	case prefix:
		return strings.HasPrefix(file, genPrefix), nil
	case headerComment:
		content, err := os.ReadFile(filepath.Join(directory, file))
		if err != nil {
			return false, errors.Wrap(err, "os.ReadFile()")
		}

		return bytes.HasPrefix(content, []byte(generationHeader)), nil
	case methodFiles:
		return slices.Contains(methodFileNames, file), nil
	default:
		return false, nil
	}
}

func formatInterfaceTypes(types []string) string {
	var rows []string
	var rowLen int
	for i, t := range types {
		rowLen += len(t)
		if i == 0 || rowLen > 80 {
			rowLen = len(t)
			rows = append(rows, t)
		} else {
			rows[len(rows)-1] += " | " + t
		}
	}

	if len(rows) == 0 {
		return ""
	}

	return "\t" + strings.Join(rows, " |\n\t")
}

func (c *client) formatResourceInterfaceTypes(resources []*resourceInfo, computedResources []*computedResource) string {
	names := make([]string, 0, len(resources)+len(computedResources))
	for _, res := range resources {
		names = append(names, fmt.Sprintf("%s.%s", c.resourcesDirOf(res).Package(), res.Name()))
	}

	for _, res := range computedResources {
		names = append(names, fmt.Sprintf("%s.%s", c.computedDirOf(res).Package(), res.Name()))
	}

	return formatInterfaceTypes(names)
}

func formatRPCInterfaceTypes(rpcMethods []*rpcMethodInfo) string {
	names := make([]string, 0, len(rpcMethods))
	for _, rpcMethod := range rpcMethods {
		names = append(names, rpcMethod.Name())
	}

	return formatInterfaceTypes(names)
}

// Returns slice of applicable handler types for a given resource.
// Every resource starts with a List handler.
// Views do not have Read handlers.
// Consolidated resources do not have Patch handlers.
// Ignored handler types are filtered out.
// resourceEndpoints is the handler set a resource generates before suppression: a
// list for every resource; a keyed read for a table and for a view that declares
// its @primarykey (a view with no key has no read identity); a patch for a table
// outside the consolidated handler.
func resourceEndpoints(res *resourceInfo) []HandlerType {
	handlerTypes := []HandlerType{ListHandler}

	if res.HasPrimaryKey() {
		handlerTypes = append(handlerTypes, ReadHandler)
	}
	if !res.IsVirtual && !res.IsConsolidated {
		handlerTypes = append(handlerTypes, PatchHandler)
	}

	handlerTypes = slices.DeleteFunc(handlerTypes, func(ht HandlerType) bool {
		return slices.Contains(res.SuppressedHandlers, ht)
	})

	return handlerTypes
}

func hasConsolidatedHandler(res *resourceInfo) bool {
	if res.IsConsolidated {
		return !slices.Contains(res.SuppressedHandlers, PatchHandler)
	}

	return false
}

func sanitizeEnumIdentifier(name string) string {
	var result []byte
	for _, b := range []byte(name) {
		switch {
		case startStandaloneNumber(result, b):
			result = append(result, 'N', b)
		case alphaFollowingNumber(result, b):
			result = append(result, '_', b)
		case isAlphaNumeric(b):
			result = append(result, b)
		case b == '`' || b == '\'':
		default:
			result = append(result, '_')
		}
	}

	return caser.ToPascal(string(result))
}

func typescriptMethodImports(t *typescriptGenerator) string {
	pkgs := make([]string, 0, 2)
	own := t.tenantOwnClientData()
	if t.hasRPCMethods() || t.servesFeatureFlags() || len(own) > 0 {
		pkgs = append(pkgs, "Methods")
	}
	picks := slices.ContainsFunc(own, func(method *tsTenantOwnMethod) bool {
		return slices.ContainsFunc(method.Fields, func(field tsTenantOwnField) bool { return field.Enumerated != "" })
	})
	if t.hasRPCMethodWithEnumeratedResource() || t.hasRPCMethodWithTarget() || picks {
		pkgs = append(pkgs, "Resources")
	}

	return strings.Join(pkgs, ", ")
}

func typescriptConsImports(t *typescriptGenerator, d *resource.TypescriptData) string {
	pkgs := make([]string, 0, 2)
	if len(d.ResourceTags) > 0 || len(t.rpcMethods) > 0 {
		pkgs = append(pkgs, "FieldName")
	}
	if len(t.rpcMethods) > 0 || t.servesFeatureFlags() || len(t.tenantOwnClientData()) > 0 {
		pkgs = append(pkgs, "Method")
	}
	if len(d.Permissions) > 0 {
		pkgs = append(pkgs, "Permission")
	}
	if len(d.Resources) > 0 {
		pkgs = append(pkgs, "Resource")
	}

	return strings.Join(pkgs, ", ")
}

func startStandaloneNumber(result []byte, b byte) bool {
	if len(result) == 0 && ('0' <= b && b <= '9') {
		return true
	}

	if len(result) < 2 {
		return false
	}

	return bytes.HasSuffix(result, []byte("_")) && ('0' <= b && b <= '9') && ('0' <= result[len(result)-2] && result[len(result)-2] <= '9')
}

func alphaFollowingNumber(result []byte, b byte) bool {
	if len(result) == 0 {
		return false
	}

	prev := result[len(result)-1]

	return ('0' <= prev && prev <= '9') && (('a' <= b && b <= 'z') || ('A' <= b && b <= 'Z'))
}

func isAlphaNumeric(b byte) bool {
	return ('a' <= b && b <= 'z') || ('A' <= b && b <= 'Z') || ('0' <= b && b <= '9')
}
