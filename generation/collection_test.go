package generation

import (
	"errors"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/generation/parser"
	"github.com/impulseframework/impulse/generation/parser/genlang"
	"github.com/impulseframework/impulse/resource"
	"golang.org/x/tools/go/packages"
)

func loadCollectionFixture(t *testing.T) *parser.Package {
	t.Helper()

	return loadFixture(t, "collectionfixture")
}

// loadFixture answers a parse of the named fixture package, the caller's own to change,
// over a package loaded once for the whole test process: a load starts the go command
// and type checks the package, and the tests of this package ask for the same forty
// fixtures several hundred times. The loaded package itself is handed to nobody.
// parser.ParsePackage writes into a loaded package's syntax (a declaration's doc comment
// is copied to its type), and the generator does the same through parser.TypeSpecOf and
// parser.TypeDocs, so each parse here is made under the fixture's lock, and a test that
// hands a loaded package to the generator loads its own with loadFixturePackage.
func loadFixture(t *testing.T, name string) *parser.Package {
	t.Helper()

	kept := keptFixture(name)
	if kept.err != nil {
		t.Fatal(kept.err)
	}

	kept.parsing.Lock()
	defer kept.parsing.Unlock()

	return parser.ParsePackage(kept.loaded)
}

// keptFixtureLoad is one fixture package loaded once for the whole test process, or the
// failure of that load, with the lock each parse of the package is made under.
type keptFixtureLoad struct {
	once    sync.Once
	loaded  *packages.Package
	err     error
	parsing sync.Mutex
}

// keptFixtureLoads holds each fixture's kept load by the fixture's name.
var (
	keptFixtureLoadsMu sync.Mutex
	keptFixtureLoads   = make(map[string]*keptFixtureLoad)
)

// keptFixture answers the named fixture's kept load, loading the fixture at the first call
// for its name in the test process. A call for the name that arrives while that load runs
// waits for it. The load reports to no test: each caller judges the kept failure itself.
func keptFixture(name string) *keptFixtureLoad {
	keptFixtureLoadsMu.Lock()
	kept, ok := keptFixtureLoads[name]
	if !ok {
		kept = &keptFixtureLoad{}
		keptFixtureLoads[name] = kept
	}
	keptFixtureLoadsMu.Unlock()

	kept.once.Do(func() {
		kept.loaded, kept.err = findAndLoadFixture(name)
	})

	return kept
}

// loadCollectionFixturePackage returns the collection fixture's loaded package
// alongside its parse, for validators that read file positions.
func loadCollectionFixturePackage(t *testing.T) (loaded *packages.Package, parsed *parser.Package) {
	t.Helper()

	return loadFixturePackage(t, "collectionfixture")
}

func loadFixturePackage(t *testing.T, name string) (loaded *packages.Package, parsed *parser.Package) {
	t.Helper()

	pkg, err := findAndLoadFixture(name)
	if err != nil {
		t.Fatal(err)
	}

	return pkg, parser.ParsePackage(pkg)
}

// findAndLoadFixture loads the named fixture package from this package's testdata, for
// loadFixture's kept load and for loadFixturePackage's load of every call.
func findAndLoadFixture(name string) (*packages.Package, error) {
	// Other tests in the package chdir to the module root (client construction does),
	// so resolve the fixture relative to this source file, not the working directory.
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		return nil, errors.New("runtime.Caller() failed")
	}
	cwd, err := os.Getwd()
	if err != nil {
		return nil, fmt.Errorf("os.Getwd() error = %w", err)
	}
	fixtureDir, err := filepath.Rel(cwd, filepath.Join(filepath.Dir(thisFile), "testdata", name))
	if err != nil {
		return nil, fmt.Errorf("filepath.Rel() error = %w", err)
	}

	pkgs, err := parser.LoadPackages(fixtureDir)
	if err != nil {
		return nil, fmt.Errorf("parser.LoadPackages() error = %w", err)
	}
	pkg := pkgs[name]
	if pkg == nil {
		return nil, fmt.Errorf("fixture package %s not loaded", name)
	}

	return pkg, nil
}

func fixtureStructs(pkg *parser.Package) map[string]*parser.Struct {
	structs := make(map[string]*parser.Struct)
	for _, s := range pkg.Structs {
		structs[s.Name()] = s
	}

	return structs
}

func fixtureResource(t *testing.T, structs map[string]*parser.Struct, name string, mutate func(*resourceInfo)) *resourceInfo {
	t.Helper()

	s := structs[name]
	if s == nil {
		t.Fatalf("struct %q not found in fixture package", name)
	}

	res := &resourceInfo{
		TypeInfo: s.TypeInfo,
		PkCount:  1,
	}
	for _, f := range s.Fields() {
		res.Fields = append(res.Fields, &resourceField{
			Field:        f,
			Parent:       res,
			IsPrimaryKey: f.Name() == "ID",
		})
	}
	if mutate != nil {
		mutate(res)
	}

	return res
}

func fixtureComputedResource(t *testing.T, structs map[string]*parser.Struct, name string) *computedResource {
	t.Helper()

	s := structs[name]
	if s == nil {
		t.Fatalf("struct %q not found in fixture package", name)
	}

	res := &computedResource{Struct: s}
	for _, f := range s.Fields() {
		res.Fields = append(res.Fields, &computedField{Field: f, IsPrimaryKey: f.Name() == "ID"})
	}

	return res
}

// collectionFixtureGenerator builds the resourceGenerator both computeCollectionData
// tests share: the same resources, computed resources, RPC methods, and manual
// registrations, differing only in whether route generation is enabled.
func collectionFixtureGenerator(t *testing.T) *resourceGenerator {
	t.Helper()

	structs := fixtureStructs(loadCollectionFixture(t))

	r := &resourceGenerator{client: &client{
		genComputedResources: true,
		genRPCMethods:        true,
	}}
	r.resources = []*resourceInfo{
		fixtureResource(t, structs, "Fossil", func(res *resourceInfo) {
			res.IsConsolidated = true
			res.SuppressedRoutes = []RouteType{AllRoutes}
		}),
		fixtureResource(t, structs, "Gadget", func(res *resourceInfo) {
			res.IsVirtual = true
			res.PermissionScope = accesstypes.DomainPermissionScope
		}),
		fixtureResource(t, structs, "Ledger", func(res *resourceInfo) {
			res.SuppressedHandlers = []HandlerType{ListHandler, ReadHandler, PatchHandler}
			res.ManualAddResourceSets = []HandlerType{ListHandler, ReadHandler}
		}),
		fixtureResource(t, structs, "Relic", func(res *resourceInfo) {
			res.SuppressedRoutes = []RouteType{AllRoutes}
		}),
		fixtureResource(t, structs, "Vault", func(res *resourceInfo) {
			res.SuppressedHandlers = []HandlerType{ListHandler, ReadHandler, PatchHandler}
			res.ManualAddResourceSets = []HandlerType{ListHandler}
			res.PermissionScope = accesstypes.DomainPermissionScope
			fields := map[string]*resourceField{}
			for _, f := range res.Fields {
				fields[f.Name()] = f
			}
			res.DomainBinding = &domainBinding{Anchor: fields["ID"]}
			res.SubjectValues = []*subjectBinding{
				{Name: "vaultLimit", Anchor: fields["ID"], ValueField: fields["Name"], Type: "string", Scalar: true},
			}
		}),
		fixtureResource(t, structs, "Sprocket", func(res *resourceInfo) {
			res.IsConsolidated = true
			fields := map[string]*resourceField{}
			for _, f := range res.Fields {
				fields[f.Name()] = f
			}
			res.Attributes = []*attributeBinding{
				{Name: "sprocketName", Anchor: fields["Name"]},
				{Name: "linkedGadget", Anchor: fields["ID"], Path: []bindingHop{{Table: "Gadgets", JoinColumn: "Id", Column: "Name"}}},
			}
			res.SubjectSets = []*subjectBinding{
				{Name: "ownedSprockets", Anchor: fields["ID"], ValueField: fields["Name"], Type: "string"},
			}
		}),
		fixtureResource(t, structs, "Widget", nil),
		fixtureResource(t, structs, "Beacon", func(res *resourceInfo) {
			res.DeclaredOrder = []resource.SortField{{Field: "Deadline", Direction: resource.SortAscending}}
			for _, f := range res.Fields {
				if f.Name() == "Name" {
					f.IsIndex = true
				}
			}
		}),
	}
	r.computedResources = []*computedResource{
		fixtureComputedResource(t, structs, "Summary"),
		fixtureComputedResource(t, structs, "Digest"),
	}
	r.rpcMethods = []*rpcMethodInfo{
		{Struct: structs["DoSomething"], PermissionScope: accesstypes.DomainPermissionScope},
		{Struct: structs["HiddenMethod"], SuppressHandler: true},
	}
	r.manualRegistrations = []ManualRegistration{
		{Permission: accesstypes.Execute, Resource: "UploadThings"},
		{Scope: accesstypes.DomainPermissionScope, Permission: accesstypes.Read, Resource: "ScopedThings"},
	}

	return r
}

// Test_computeCollectionData pins the static permission computation against the exact
// registrations the generated handlers perform at runtime, across the fixture's field
// tag shapes and resource kinds. Without route generation no generated wiring exists,
// so only the manual declarations are collected.
func Test_computeCollectionData(t *testing.T) {
	t.Parallel()

	// The writes of a record that carries a subject value or a subject set are classed
	// access, whether or not a route is generated for them.
	accessWrites := []resource.WriteClassData{
		{Permission: accesstypes.Create, Classes: []accesstypes.ActionClass{accesstypes.ClassAccess}},
		{Permission: accesstypes.Update, Classes: []accesstypes.ActionClass{accesstypes.ClassAccess}},
		{Permission: accesstypes.Delete, Classes: []accesstypes.ActionClass{accesstypes.ClassAccess}},
	}
	tests := []struct {
		name      string
		genRoutes bool
		want      resource.CollectionData
	}{
		{
			name:      "with route generation",
			genRoutes: true,
			want: resource.CollectionData{Resources: []resource.CollectionResource{
				{
					// @permissionScope(domain) on an RPC method.
					Name:        "DoSomething",
					Scope:       accesstypes.DomainPermissionScope,
					Permissions: []accesstypes.Permission{accesstypes.Execute},
				},
				{
					// @permissionScope(domain) on a generated (virtual) resource; the view
					// declares its key, so it serves a keyed read beside its list.
					Name:        "Gadgets",
					Scope:       accesstypes.DomainPermissionScope,
					Permissions: []accesstypes.Permission{accesstypes.List, accesstypes.Read},
					Tags: []resource.TagData{
						{Name: "id"},
						{Name: "name", Permissions: []accesstypes.Permission{accesstypes.List, accesstypes.Read}},
					},
				},
				{
					Name:        "ScopedThings",
					Scope:       accesstypes.DomainPermissionScope,
					Permissions: []accesstypes.Permission{accesstypes.Read},
				},
				{
					// @permissionScope(domain) with a manual Set.
					Name:        "Vaults",
					Scope:       accesstypes.DomainPermissionScope,
					Permissions: []accesstypes.Permission{accesstypes.List},
					Tags: []resource.TagData{
						{Name: "id"},
						{Name: "name", Permissions: []accesstypes.Permission{accesstypes.List}},
					},
					Domain:        &resource.DomainBindingData{Column: "Id"},
					SubjectValues: []resource.SubjectBindingData{{Name: "vaultLimit", UserColumn: "Id", Column: "Name", Type: resource.AttributeTypeString}},
					WriteClasses:  accessWrites,
				},
				{
					// A listed resource carries its list's order and query keys, and a
					// positional field's masking rides its tag.
					Name:        "Beacons",
					Scope:       accesstypes.GlobalPermissionScope,
					Permissions: []accesstypes.Permission{accesstypes.Create, accesstypes.Delete, accesstypes.List, accesstypes.Read, accesstypes.Update},
					Tags: []resource.TagData{
						{Name: "deadline", Permissions: []accesstypes.Permission{accesstypes.Create, accesstypes.List, accesstypes.Read, accesstypes.Update}, Masking: resource.MaskingPositional},
						{Name: "id"},
						{Name: "name", Permissions: []accesstypes.Permission{accesstypes.Create, accesstypes.List, accesstypes.Read, accesstypes.Update}},
					},
					Order:     []accesstypes.Tag{"deadline"},
					QueryKeys: []accesstypes.Tag{"name"},
					// The fixture's tables declare no nullable column and no default, so a
					// create must be given every field its request carries.
					RequiredTags: []accesstypes.Tag{"deadline", "name"},
				},
				{
					// A key-less computed resource is a whole read-only list: List only, no
					// read registration, no key tag.
					Name:        "Digests",
					Scope:       accesstypes.GlobalPermissionScope,
					Computed:    true,
					Permissions: []accesstypes.Permission{accesstypes.List},
					Tags: []resource.TagData{
						{Name: "total", Permissions: []accesstypes.Permission{accesstypes.List}},
					},
				},
				{
					// The library's feature flags resource, registered on every application
					// that generates routes: List and Read over its wire fields, listed by name.
					Name:        "FeatureFlags",
					Scope:       accesstypes.GlobalPermissionScope,
					Permissions: []accesstypes.Permission{accesstypes.List, accesstypes.Read},
					Tags: []resource.TagData{
						{Name: "description", Permissions: []accesstypes.Permission{accesstypes.List, accesstypes.Read}},
						{Name: "enabled", Permissions: []accesstypes.Permission{accesstypes.List, accesstypes.Read}},
						{Name: "name"},
						{Name: "updatedAt", Permissions: []accesstypes.Permission{accesstypes.List, accesstypes.Read}},
						{Name: "updatedBy", Permissions: []accesstypes.Permission{accesstypes.List, accesstypes.Read}},
					},
					Order: []accesstypes.Tag{"name"},
				},
				{
					// Consolidated and routing-disabled: no list/read routes, but the shared
					// consolidated patch handler still registers it.
					Name:        "Fossils",
					Scope:       accesstypes.GlobalPermissionScope,
					Permissions: []accesstypes.Permission{accesstypes.Create, accesstypes.Delete, accesstypes.Update},
					Tags: []resource.TagData{
						{Name: "name", Permissions: []accesstypes.Permission{accesstypes.Create, accesstypes.Update}},
					},
					RequiredTags: []accesstypes.Tag{"name"},
				},
				{
					// All handlers suppressed (hand-written), Sets declared via
					// @manualAddResourceSet.
					Name:        "Ledgers",
					Scope:       accesstypes.GlobalPermissionScope,
					Permissions: []accesstypes.Permission{accesstypes.List, accesstypes.Read},
					Tags: []resource.TagData{
						{Name: "id"},
						{Name: "total", Permissions: []accesstypes.Permission{accesstypes.List, accesstypes.Read}},
					},
				},
				{
					// The library's flip, registered beside the flags resource.
					Name:        "SetFeature",
					Scope:       accesstypes.GlobalPermissionScope,
					Permissions: []accesstypes.Permission{accesstypes.Execute},
				},
				{
					Name:        "Sprockets",
					Scope:       accesstypes.GlobalPermissionScope,
					Permissions: []accesstypes.Permission{accesstypes.Create, accesstypes.Delete, accesstypes.List, accesstypes.Read, accesstypes.Update},
					Tags: []resource.TagData{
						{Name: "id"},
						{Name: "name", Permissions: []accesstypes.Permission{accesstypes.Create, accesstypes.List, accesstypes.Read, accesstypes.Update}},
					},
					Attributes: []resource.AttributeData{
						{Name: "linkedGadget", Column: "Id", Path: []resource.BindingHop{{Table: "Gadgets", JoinColumn: "Id", Column: "Name"}}},
						{Name: "sprocketName", Column: "Name"},
					},
					SubjectSets:  []resource.SubjectBindingData{{Name: "ownedSprockets", UserColumn: "Id", Column: "Name", Type: resource.AttributeTypeString}},
					WriteClasses: accessWrites,
					RequiredTags: []accesstypes.Tag{"name"},
				},
				{
					Name:        "Summaries",
					Scope:       accesstypes.GlobalPermissionScope,
					Computed:    true,
					Permissions: []accesstypes.Permission{accesstypes.List, accesstypes.Read},
					Tags: []resource.TagData{
						{Name: "id"},
						{Name: "total", Permissions: []accesstypes.Permission{accesstypes.List, accesstypes.Read}},
					},
				},
				{
					Name:        "UploadThings",
					Scope:       accesstypes.GlobalPermissionScope,
					Permissions: []accesstypes.Permission{accesstypes.Execute},
				},
				{
					Name:        "Widgets",
					Scope:       accesstypes.GlobalPermissionScope,
					Permissions: []accesstypes.Permission{accesstypes.Create, accesstypes.Delete, accesstypes.List, accesstypes.Read, accesstypes.Update},
					Tags: []resource.TagData{
						{Name: "code", Permissions: []accesstypes.Permission{accesstypes.Create, accesstypes.List, accesstypes.Read}},
						{Name: "derived", Permissions: []accesstypes.Permission{accesstypes.List, accesstypes.Read}},
						{Name: "id"},
						{Name: "listedName", Permissions: []accesstypes.Permission{accesstypes.Create, accesstypes.List, accesstypes.Read, accesstypes.Update}},
						{Name: "name", Permissions: []accesstypes.Permission{accesstypes.Create, accesstypes.List, accesstypes.Read, accesstypes.Update}},
						{Name: "secret", Permissions: []accesstypes.Permission{accesstypes.Create, accesstypes.Update}},
					},
					ImmutableTags: []accesstypes.Tag{"code"},
					// The derived field is the server's, so it is not among them.
					RequiredTags: []accesstypes.Tag{"code", "listedName", "name", "secret"},
				},
			}},
		},
		{
			name: "without route generation",
			want: resource.CollectionData{Resources: []resource.CollectionResource{
				{
					Name:        "ScopedThings",
					Scope:       accesstypes.DomainPermissionScope,
					Permissions: []accesstypes.Permission{accesstypes.Read},
				},
				{
					Name:        "Vaults",
					Scope:       accesstypes.DomainPermissionScope,
					Permissions: []accesstypes.Permission{accesstypes.List},
					Tags: []resource.TagData{
						{Name: "id"},
						{Name: "name", Permissions: []accesstypes.Permission{accesstypes.List}},
					},
					Domain:        &resource.DomainBindingData{Column: "Id"},
					SubjectValues: []resource.SubjectBindingData{{Name: "vaultLimit", UserColumn: "Id", Column: "Name", Type: resource.AttributeTypeString}},
					WriteClasses:  accessWrites,
				},
				{
					Name:        "Ledgers",
					Scope:       accesstypes.GlobalPermissionScope,
					Permissions: []accesstypes.Permission{accesstypes.List, accesstypes.Read},
					Tags: []resource.TagData{
						{Name: "id"},
						{Name: "total", Permissions: []accesstypes.Permission{accesstypes.List, accesstypes.Read}},
					},
				},
				{
					// Bindings register independently of routing: the vocabulary
					// describes the data model, not the generated handlers.
					Name:  "Sprockets",
					Scope: accesstypes.GlobalPermissionScope,
					Attributes: []resource.AttributeData{
						{Name: "linkedGadget", Column: "Id", Path: []resource.BindingHop{{Table: "Gadgets", JoinColumn: "Id", Column: "Name"}}},
						{Name: "sprocketName", Column: "Name"},
					},
					SubjectSets:  []resource.SubjectBindingData{{Name: "ownedSprockets", UserColumn: "Id", Column: "Name", Type: resource.AttributeTypeString}},
					WriteClasses: accessWrites,
				},
				{
					Name:        "UploadThings",
					Scope:       accesstypes.GlobalPermissionScope,
					Permissions: []accesstypes.Permission{accesstypes.Execute},
				},
			}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := collectionFixtureGenerator(t)
			r.genRoutes = tt.genRoutes

			got, err := r.computeCollectionData()
			if err != nil {
				t.Fatalf("computeCollectionData() error = %v", err)
			}

			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("computeCollectionData() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// Test_collectionTemplate renders the generated collection file and requires it to be
// valid Go that reconstructs the same CollectionData it was rendered from.
func Test_collectionTemplate(t *testing.T) {
	t.Parallel()

	data := resource.CollectionData{Resources: []resource.CollectionResource{
		{
			Name:        "Widgets",
			Scope:       accesstypes.GlobalPermissionScope,
			Permissions: []accesstypes.Permission{accesstypes.List, accesstypes.Read},
			Tags: []resource.TagData{
				{Name: "id", Permissions: []accesstypes.Permission{accesstypes.List}},
				{Name: "name"},
			},
			ImmutableTags: []accesstypes.Tag{"code"},
			Attributes: []resource.AttributeData{
				{Name: "owner", Column: "OwnerId", Type: resource.AttributeTypeString},
				{Name: "shipClass", Column: "ShipId", Type: resource.AttributeTypeString, Path: []resource.BindingHop{{Table: "Ships", JoinColumn: "Id", Column: "Class"}}},
			},
			Domain:      &resource.DomainBindingData{Column: "StationId"},
			SubjectSets: []resource.SubjectBindingData{{Name: "crews", UserColumn: "UserId", Column: "CrewId", Type: resource.AttributeTypeString}},
			SubjectValues: []resource.SubjectBindingData{
				{Name: "approvalLimit", UserColumn: "UserId", Column: "Limit", Type: resource.AttributeTypeNumber},
				{Name: "homeSector", UserColumn: "UserId", Column: "StationId", Type: resource.AttributeTypeString, Path: []resource.BindingHop{{Table: "Stations", JoinColumn: "Id", Column: "Sector"}}},
			},
		},
		{
			Name:        "DoSomething",
			Scope:       accesstypes.DomainPermissionScope,
			Permissions: []accesstypes.Permission{accesstypes.Execute},
		},
		{
			Name:        "Missions",
			Scope:       accesstypes.DomainPermissionScope,
			Permissions: []accesstypes.Permission{accesstypes.List},
			Tags: []resource.TagData{
				{Name: "deadline", Permissions: []accesstypes.Permission{accesstypes.List}, Masking: resource.MaskingPositional},
				{Name: "fee", Permissions: []accesstypes.Permission{accesstypes.List}},
				{Name: "id"},
			},
			Order:     []accesstypes.Tag{"deadline"},
			QueryKeys: []accesstypes.Tag{"fee", "id"},
		},
		{
			Name:        "Tasks",
			Scope:       accesstypes.DomainPermissionScope,
			Permissions: []accesstypes.Permission{accesstypes.Create},
			Tags: []resource.TagData{
				{Name: "done", Permissions: []accesstypes.Permission{accesstypes.Create}},
				{Name: "instructions", Permissions: []accesstypes.Permission{accesstypes.Create}},
			},
			RequiredTags: []accesstypes.Tag{"done", "instructions"},
		},
	}}

	r := &resourceGenerator{client: &client{}}
	output, err := r.generateTemplateOutput("collectionTemplate", collectionTemplate, &collectionFileData{
		Source:  "pkg/resources",
		Package: "router",
		Data:    data,
	})
	if err != nil {
		t.Fatalf("generateTemplateOutput() error = %v", err)
	}

	formatted, err := format.Source(output)
	if err != nil {
		t.Fatalf("rendered collection file is not valid Go: %v\n%s", err, output)
	}

	// gofmt aligns struct-literal fields, so collapse space runs before matching.
	normalized := strings.Join(strings.Fields(string(formatted)), " ")
	for _, want := range []string{
		"package router",
		`"sync"`,
		"var generatedCollection = sync.OnceValue(func() *resource.GeneratedCollection {",
		"func Collection() *resource.GeneratedCollection { return generatedCollection() }",
		"func Collection() *resource.GeneratedCollection {",
		"resource.MustNewGeneratedCollection(resource.CollectionData{",
		`Name: "Widgets",`,
		"Scope: accesstypes.GlobalPermissionScope,",
		"Permissions: []accesstypes.Permission{accesstypes.List, accesstypes.Read},",
		`{Name: "id", Permissions: []accesstypes.Permission{accesstypes.List}},`,
		`{Name: "name"},`,
		`ImmutableTags: []accesstypes.Tag{"code"},`,
		"Scope: accesstypes.DomainPermissionScope,",
		"Permissions: []accesstypes.Permission{accesstypes.Execute},",
		`{Name: "owner", Column: "OwnerId", Type: "string"},`,
		`{Name: "shipClass", Column: "ShipId", Type: "string", Path: []resource.BindingHop{{Table: "Ships", JoinColumn: "Id", Column: "Class"}}},`,
		`Domain: &resource.DomainBindingData{Column: "StationId"},`,
		`SubjectSets: []resource.SubjectBindingData{ {Name: "crews", UserColumn: "UserId", Column: "CrewId", Type: "string"}, },`,
		`SubjectValues: []resource.SubjectBindingData{ {Name: "approvalLimit", UserColumn: "UserId", Column: "Limit", Type: "number"}, {Name: "homeSector", UserColumn: "UserId", Column: "StationId", Type: "string", Path: []resource.BindingHop{{Table: "Stations", JoinColumn: "Id", Column: "Sector"}}}, },`,
		`{Name: "deadline", Permissions: []accesstypes.Permission{accesstypes.List}, Masking: resource.MaskingPositional},`,
		`{Name: "fee", Permissions: []accesstypes.Permission{accesstypes.List}},`,
		`Order: []accesstypes.Tag{"deadline"},`,
		`QueryKeys: []accesstypes.Tag{"fee", "id"},`,
		`RequiredTags: []accesstypes.Tag{"done", "instructions"},`,
	} {
		if !strings.Contains(normalized, want) {
			t.Errorf("rendered collection file missing %q:\n%s", want, formatted)
		}
	}
}

// Test_manualRegistrationsFromConstants pins @manualAddResource extraction: doc-comment
// and line-comment placement, explicit scope, and that unannotated constants (dormant
// declarations) contribute nothing.
func Test_manualRegistrationsFromConstants(t *testing.T) {
	t.Parallel()

	pkg := loadCollectionFixture(t)

	got, err := manualRegistrationsFromConstants(pkg.Constants)
	if err != nil {
		t.Fatalf("manualRegistrationsFromConstants() error = %v", err)
	}

	// An absent scope stays empty; the global default applies at registration. An
	// absent @outlet leaves Outlets empty: the default outlet.
	want := []ManualRegistration{
		{Permission: accesstypes.Execute, Resource: "ManualThings", Outlets: []string{"portal"}},
		{Scope: accesstypes.DomainPermissionScope, Permission: accesstypes.Read, Resource: "ScopedThings"},
		{Permission: accesstypes.Execute, Resource: "UploadThings"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("manualRegistrationsFromConstants() mismatch (-want +got):\n%s", diff)
	}
}

func Test_parseManualAddResourceArgs(t *testing.T) {
	t.Parallel()

	pkg := loadCollectionFixture(t)
	var constant *parser.Constant
	for _, c := range pkg.Constants {
		if c.Name() == "DormantThing" {
			constant = c
		}
	}
	if constant == nil {
		t.Fatal("DormantThing constant not found in fixture")
	}

	tests := []struct {
		name    string
		arg     string
		want    ManualRegistration
		wantErr bool
	}{
		{
			name: "permission only leaves the scope empty for the app-wide default",
			arg:  "Execute",
			want: ManualRegistration{Permission: accesstypes.Execute, Resource: "DormantThings"},
		},
		{
			name: "permission with scope",
			arg:  "Read, domain",
			want: ManualRegistration{Scope: accesstypes.DomainPermissionScope, Permission: accesstypes.Read, Resource: "DormantThings"},
		},
		{name: "unknown scope", arg: "Read, bogus", wantErr: true},
		{name: "empty permission", arg: "", wantErr: true},
		{name: "too many arguments", arg: "Read, domain, extra", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := parseManualAddResourceArgs(constant, tt.arg)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseManualAddResourceArgs() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("parseManualAddResourceArgs() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// Test_optionDependencies pins GenerateTypescript's option resolution: repeatable once
// per target directory, duplicate directories rejected, and routeless runs resolve —
// whether their requested outputs have a permission source is validated at Generate
// time (see Test_validateTypescriptTargets).
func Test_optionDependencies(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		options     []ResourceOption
		wantTargets int
		wantErr     bool
	}{
		{
			name:        "typescript with routes is valid",
			options:     []ResourceOption{GenerateRoutes("pkg/router", "api"), GenerateTypescript("gui/src")},
			wantTargets: 1,
		},
		{
			name:        "typescript without routes resolves",
			options:     []ResourceOption{GenerateTypescript("gui/src", GenerateEnums())},
			wantTargets: 1,
		},
		{
			name: "typescript-specific options are accepted",
			options: []ResourceOption{
				GenerateRoutes("pkg/router", "api"),
				GenerateTypescript("gui/src", GenerateMetadata(), GeneratePermissions(), GenerateEnums()),
			},
			wantTargets: 1,
		},
		{
			name: "repeated calls collect one target per destination",
			options: []ResourceOption{
				GenerateTypescript("apps/admin/gui/src", GenerateEnums()),
				GenerateTypescript("apps/portal/gui/src", GenerateEnums()),
				GenerateTypescript("apps/partner/gui/src", GenerateEnums()),
			},
			wantTargets: 3,
		},
		{
			name: "duplicate destinations are an error",
			options: []ResourceOption{
				GenerateTypescript("gui/src", GenerateEnums()),
				GenerateTypescript("gui/src", GenerateMetadata()),
			},
			wantErr: true,
		},
		{
			name: "duplicate destinations differing only in path form are an error",
			options: []ResourceOption{
				GenerateTypescript("gui/src", GenerateEnums()),
				GenerateTypescript("gui/src/", GenerateEnums()),
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := &resourceGenerator{client: &client{}}
			opts := make([]option, 0, len(tt.options))
			for _, opt := range tt.options {
				opts = append(opts, opt)
			}

			err := resolveOptions(r, opts)
			if (err != nil) != tt.wantErr {
				t.Fatalf("resolveOptions() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && len(r.typescriptTargets) != tt.wantTargets {
				t.Errorf("len(typescriptTargets) = %d, want %d", len(r.typescriptTargets), tt.wantTargets)
			}
		})
	}
}

// Test_validateTypescriptTargets pins the routeless rule: enums-only targets carry no
// requirement, while GeneratePermissions/GenerateMetadata need a permission source —
// GenerateRoutes or at least one manual declaration (WithManualResources /
// @manualAddResource / @manualAddResourceSet) — because the collection they render is
// otherwise empty.
func Test_validateTypescriptTargets(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name                string
		genRoutes           bool
		tsOptions           []TSOption
		manualRegistrations []ManualRegistration
		manualSets          []HandlerType
		wantErr             bool
	}{
		{
			name:      "enums-only without routes is valid",
			tsOptions: []TSOption{GenerateEnums()},
		},
		{
			name:      "permissions without routes or manual declarations is an error",
			tsOptions: []TSOption{GeneratePermissions()},
			wantErr:   true,
		},
		{
			name:      "metadata without routes or manual declarations is an error",
			tsOptions: []TSOption{GenerateMetadata()},
			wantErr:   true,
		},
		{
			name:      "permissions with routes is valid",
			genRoutes: true,
			tsOptions: []TSOption{GeneratePermissions(), GenerateMetadata()},
		},
		{
			name:                "permissions with a manual registration is valid",
			tsOptions:           []TSOption{GeneratePermissions()},
			manualRegistrations: []ManualRegistration{{Permission: accesstypes.Execute, Resource: "UploadThings"}},
		},
		{
			name:       "permissions with a manual resource Set is valid",
			tsOptions:  []TSOption{GeneratePermissions(), GenerateMetadata()},
			manualSets: []HandlerType{ListHandler},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := &resourceGenerator{client: &client{}}
			r.genRoutes = tt.genRoutes
			r.typescriptTargets = []typescriptTarget{{destination: "gui/src", options: tt.tsOptions}}
			r.manualRegistrations = tt.manualRegistrations
			r.resources = []*resourceInfo{{ManualAddResourceSets: tt.manualSets}}

			if err := r.validateTypescriptTargets(); (err != nil) != tt.wantErr {
				t.Errorf("validateTypescriptTargets() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

// Test_applyManualAddResourceSetDirectives pins @manualAddResourceSet argument parsing.
// Conflicts with generated handlers are validated separately in
// validateManualAddResourceSets, so parsing succeeds regardless of suppression state.
func Test_applyManualAddResourceSetDirectives(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		args    []string
		want    []HandlerType
		wantErr bool
	}{
		{
			name: "single handler",
			args: []string{"listHandler"},
			want: []HandlerType{ListHandler},
		},
		{
			name: "comma list",
			args: []string{"listHandler, readHandler"},
			want: []HandlerType{ListHandler, ReadHandler},
		},
		{
			name: "repeated annotations",
			args: []string{"listHandler", "readHandler"},
			want: []HandlerType{ListHandler, ReadHandler},
		},
		{
			name: "allHandlers expands",
			args: []string{"allHandlers"},
			want: []HandlerType{ListHandler, ReadHandler, PatchHandler},
		},
		{
			name:    "duplicate declaration is an error",
			args:    []string{"listHandler", "listHandler"},
			wantErr: true,
		},
		{
			name:    "unknown argument is an error",
			args:    []string{"bogusHandler"},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			res := &resourceInfo{}
			err := applyManualAddResourceSetDirectives(res, slices.Values(tt.args))
			if (err != nil) != tt.wantErr {
				t.Fatalf("applyManualAddResourceSetDirectives() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if diff := cmp.Diff(tt.want, res.ManualAddResourceSets); diff != "" {
				t.Errorf("ManualAddResourceSets mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// Test_validateManualAddResourceSets pins the conflict validation between
// @manualAddResourceSet declarations and the generated route wiring.
func Test_validateManualAddResourceSets(t *testing.T) {
	t.Parallel()

	structs := fixtureStructs(loadCollectionFixture(t))

	tests := []struct {
		name      string
		genRoutes bool
		mutate    func(*resourceInfo)
		wantErr   bool
	}{
		{
			name:      "declaration for a generated handler conflicts",
			genRoutes: true,
			mutate: func(res *resourceInfo) {
				res.ManualAddResourceSets = []HandlerType{ListHandler}
			},
			wantErr: true,
		},
		{
			name:      "suppressed handler does not conflict",
			genRoutes: true,
			mutate: func(res *resourceInfo) {
				res.SuppressedHandlers = []HandlerType{ListHandler}
				res.ManualAddResourceSets = []HandlerType{ListHandler}
			},
		},
		{
			name:      "routing-disabled resource does not conflict",
			genRoutes: true,
			mutate: func(res *resourceInfo) {
				res.SuppressedRoutes = []RouteType{AllRoutes}
				res.ManualAddResourceSets = []HandlerType{ListHandler, ReadHandler, PatchHandler}
			},
		},
		{
			name:      "patch on a consolidated resource is rejected",
			genRoutes: true,
			mutate: func(res *resourceInfo) {
				res.IsConsolidated = true
				res.SuppressedHandlers = []HandlerType{ListHandler, ReadHandler}
				res.ManualAddResourceSets = []HandlerType{PatchHandler}
			},
			wantErr: true,
		},
		{
			name:      "patch on a routing-disabled consolidated resource is still rejected",
			genRoutes: true,
			mutate: func(res *resourceInfo) {
				res.IsConsolidated = true
				res.SuppressedRoutes = []RouteType{AllRoutes}
				res.ManualAddResourceSets = []HandlerType{PatchHandler}
			},
			wantErr: true,
		},
		{
			name:      "without GenerateRoutes nothing conflicts",
			genRoutes: false,
			mutate: func(res *resourceInfo) {
				res.ManualAddResourceSets = []HandlerType{ListHandler, ReadHandler, PatchHandler}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := &resourceGenerator{client: &client{}}
			r.genRoutes = tt.genRoutes
			r.resources = []*resourceInfo{fixtureResource(t, structs, "Widget", tt.mutate)}

			if err := r.validateManualAddResourceSets(); (err != nil) != tt.wantErr {
				t.Errorf("validateManualAddResourceSets() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

// Test_manualAddResourceSet_annotationResolution pins the end-to-end path: the fixture
// struct's @suppress, @manualAddResourceSet, and @permissionScope doc comments scan and
// resolve into the resourceInfo the static computation consumes.
func Test_manualAddResourceSet_annotationResolution(t *testing.T) {
	t.Parallel()

	structs := fixtureStructs(loadCollectionFixture(t))

	tests := []struct {
		name           string
		structName     string
		wantManualSets []HandlerType
		wantSuppressed []HandlerType
		wantScope      accesstypes.PermissionScope // empty defaults to global
	}{
		{
			name:           "declared Sets with the default scope",
			structName:     "Ledger",
			wantManualSets: []HandlerType{ListHandler, ReadHandler},
			wantSuppressed: []HandlerType{ListHandler, ReadHandler, PatchHandler},
		},
		{
			name:           "declared Set with an explicit domain scope",
			structName:     "Vault",
			wantManualSets: []HandlerType{ListHandler},
			wantSuppressed: []HandlerType{ListHandler, ReadHandler, PatchHandler},
			wantScope:      accesstypes.DomainPermissionScope,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := structs[tt.structName]
			if s == nil {
				t.Fatalf("struct %q not found in fixture package", tt.structName)
			}

			annotations, err := genlang.NewScanner(resourceKeywords()).ScanStruct(s)
			if err != nil {
				t.Fatalf("ScanStruct() error = %v", err)
			}

			res := &resourceInfo{TypeInfo: s.TypeInfo}
			if err := resolveResourceAnnotations(res, annotations); err != nil {
				t.Fatalf("resolveResourceAnnotations() error = %v", err)
			}

			if diff := cmp.Diff(tt.wantManualSets, res.ManualAddResourceSets); diff != "" {
				t.Errorf("ManualAddResourceSets mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantSuppressed, res.SuppressedHandlers); diff != "" {
				t.Errorf("SuppressedHandlers mismatch (-want +got):\n%s", diff)
			}
			if res.PermissionScope != tt.wantScope {
				t.Errorf("PermissionScope = %q, want %q", res.PermissionScope, tt.wantScope)
			}
		})
	}
}

// Test_parsePermissionScopeAnnotation pins @permissionScope argument validation.
func Test_parsePermissionScopeAnnotation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		arg     string
		want    accesstypes.PermissionScope
		wantErr bool
	}{
		{arg: "global", want: accesstypes.GlobalPermissionScope},
		{arg: "domain", want: accesstypes.DomainPermissionScope},
		{arg: " domain ", want: accesstypes.DomainPermissionScope},
		{arg: "tenant", wantErr: true},
		{arg: "", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.arg, func(t *testing.T) {
			t.Parallel()

			got, err := parsePermissionScopeAnnotation(genlang.Arg(tt.arg))
			if (err != nil) != tt.wantErr {
				t.Fatalf("parsePermissionScopeAnnotation(%q) error = %v, wantErr %v", tt.arg, err, tt.wantErr)
			}
			if !tt.wantErr && got != tt.want {
				t.Errorf("parsePermissionScopeAnnotation(%q) = %q, want %q", tt.arg, got, tt.want)
			}
		})
	}
}

// Test_requiredOnCreate pins which fields the collection is told a create must be given:
// a column that takes no NULL and that nothing but the client fills. A key, a nullable
// column, a column with a default, a field a default_create_fn fills and a field the
// server owns are not among them, and a view has none.
func Test_requiredOnCreate(t *testing.T) {
	t.Parallel()

	structs := fixtureStructs(loadFixture(t, "secretfixture"))
	field := func(res *resourceInfo, name string) *resourceField {
		for _, f := range res.Fields {
			if f.Name() == name {
				return f
			}
		}
		t.Fatalf("field %s not found in the fixture", name)

		return nil
	}

	tests := []struct {
		name   string
		mutate func(*resourceInfo)
		want   []accesstypes.Tag
	}{
		{
			// Lockbox: ID (the key), Name, Combination, Hint, Manifest, each NOT NULL here.
			name: "every column that takes no NULL, the key aside",
			want: []accesstypes.Tag{"name", "combination", "hint", "manifest"},
		},
		{
			name:   "a nullable column is not required",
			mutate: func(res *resourceInfo) { field(res, "Manifest").IsNullable = true },
			want:   []accesstypes.Tag{"name", "combination", "hint"},
		},
		{
			name:   "a column with a default is not required",
			mutate: func(res *resourceInfo) { field(res, "Name").HasDefault = true },
			want:   []accesstypes.Tag{"combination", "hint", "manifest"},
		},
		{
			name:   "a field the server owns is not the client's to give",
			mutate: func(res *resourceInfo) { field(res, "Name").IsState = true },
			want:   []accesstypes.Tag{"combination", "hint", "manifest"},
		},
		{
			name:   "a view takes no create",
			mutate: func(res *resourceInfo) { res.IsVirtual = true },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := requiredOnCreate(fixtureResource(t, structs, "Lockbox", tt.mutate))
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("requiredOnCreate() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// permissionFixtureConstants loads the fixture of permissions declared with no resource
// and returns a function handing over the constants named, in the fixture's order: each
// test reads the constants it names alone, since the fixture holds the declarations the
// generator refuses beside the ones it takes.
func permissionFixtureConstants(t *testing.T) func(names ...string) []*parser.Constant {
	t.Helper()

	pkg := loadFixture(t, "permissionfixture")

	return func(names ...string) []*parser.Constant {
		t.Helper()

		var constants []*parser.Constant
		for _, c := range pkg.Constants {
			if slices.Contains(names, c.Name()) {
				constants = append(constants, c)
			}
		}
		if len(constants) != len(names) {
			t.Fatalf("the fixture holds %d of the constants %v", len(constants), names)
		}

		return constants
	}
}

// Test_manualPermissionsFromConstants pins the declaration of a permission with no
// resource: @manualAddPermission on an accesstypes.Permission constant declares the
// constant's value, in the constants' order; a constant without it declares nothing; and
// the declarations that say nothing an application could mean are refused where they
// are written, each with what to do. An annotation of a resource's constant on a
// permission's constant is one of them, with the declaration beside it or without.
func Test_manualPermissionsFromConstants(t *testing.T) {
	t.Parallel()

	named := permissionFixtureConstants(t)

	got, err := manualPermissionsFromConstants(named("ExportReports", "Dormant", "ApproveBudgets", "Worded", "Reports"))
	if err != nil {
		t.Fatalf("manualPermissionsFromConstants() error = %v", err)
	}
	if diff := cmp.Diff([]accesstypes.Permission{"ExportReports", "ApproveBudgets"}, got); diff != "" {
		t.Errorf("manualPermissionsFromConstants() mismatch (-want +got):\n%s", diff)
	}

	refused := []struct {
		name      string
		constants []string
		wantErr   string
	}{
		{
			name:      "the permission another constant declares",
			constants: []string{"ExportReports", "ExportAgain"},
			wantErr:   `constant "ExportAgain": @manualAddPermission declares the permission ExportReports, which an earlier constant already declares: remove one of the two`,
		},
		{
			name:      "a permission with no name",
			constants: []string{"Nameless"},
			wantErr:   `constant "Nameless": @manualAddPermission declares the constant's value as a permission, and the value is empty: give the constant the permission's name`,
		},
		{
			name:      "a class beside the declaration",
			constants: []string{"Classed"},
			wantErr:   `constant "Classed": @manualAddPermission declares a permission with no resource and stands alone, so @class beside it says nothing: remove it (a resource is registered with @manualAddResource on an accesstypes.Resource constant)`,
		},
		{
			name:      "an outlet beside the declaration",
			constants: []string{"Mounted"},
			wantErr:   `constant "Mounted": @manualAddPermission declares a permission with no resource and stands alone, so @outlet beside it says nothing: remove it (a resource is registered with @manualAddResource on an accesstypes.Resource constant)`,
		},
		{
			name:      "a constant that is no permission's",
			constants: []string{"Untyped"},
			wantErr:   `constant "Untyped": @manualAddPermission declares the constant's value as a permission, and the constant's type is untyped string, so it declares nothing: give the constant the type accesstypes.Permission`,
		},
		{
			name:      "a resource's registration on a permission's constant that declares nothing",
			constants: []string{"Strayed"},
			wantErr:   `constant "Strayed": @manualAddResource registers a permission on a resource, and this constant is a permission, so it says nothing here: write it on the resource's constant, one of type accesstypes.Resource, or remove it (a permission that no resource registers is declared with @manualAddPermission alone)`,
		},
		{
			name:      "an outlet on a permission's constant that declares nothing",
			constants: []string{"Outside"},
			wantErr:   `constant "Outside": @outlet names the outlets a route registered by hand is mounted under, and this constant is a permission, so it says nothing here: write it on the resource's constant, one of type accesstypes.Resource, or remove it (a permission that no resource registers is declared with @manualAddPermission alone)`,
		},
		{
			name:      "a class on a permission's constant that declares nothing",
			constants: []string{"Marked"},
			wantErr:   `constant "Marked": @class marks an action registered by hand, and this constant is a permission, so it says nothing here: write it on the resource's constant, one of type accesstypes.Resource, or remove it (a permission that no resource registers is declared with @manualAddPermission alone)`,
		},
		{
			name:      "a resource registered on a permission's constant",
			constants: []string{"Registered"},
			wantErr:   `constant "Registered": @manualAddPermission declares a permission with no resource and stands alone, so @manualAddResource beside it says nothing: remove it (a resource is registered with @manualAddResource on an accesstypes.Resource constant)`,
		},
	}
	for _, tt := range refused {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := manualPermissionsFromConstants(named(tt.constants...))
			if err == nil || !strings.HasSuffix(err.Error(), tt.wantErr) {
				t.Fatalf("manualPermissionsFromConstants() = %v, error = %v, want the error %q", got, err, tt.wantErr)
			}
		})
	}

	// The declaration on a resource's constant is refused where the resources'
	// registrations are read, which is where a resource's constant is scanned.
	wantErr := `constant "Ledgers": @manualAddPermission declares a permission with no resource, and this constant is a resource: put it on a constant of type accesstypes.Permission, or register a permission on this resource with @manualAddResource(<permission>)`
	if got, err := manualRegistrationsFromConstants(named("Ledgers")); err == nil || !strings.HasSuffix(err.Error(), wantErr) {
		t.Errorf("manualRegistrationsFromConstants() = %v, error = %v, want the error %q", got, err, wantErr)
	}
}

// Test_readManualDeclarations_constantType pins the type a constant's annotation is
// read on: a constant of an alias of accesstypes.Resource registers, as one of
// accesstypes.Resource does, and one of an alias of accesstypes.Permission declares; a
// registration on a constant of any other type, a type declared over
// accesstypes.Resource and an untyped string among them, is refused with the type to
// give it. A line that starts with a longer word than the annotation's name, and the
// name inside a line of prose, are read as nothing.
func Test_readManualDeclarations_constantType(t *testing.T) {
	t.Parallel()

	named := permissionFixtureConstants(t)

	read := []struct {
		name              string
		constant          string
		wantRegistrations []ManualRegistration
		wantPermissions   []accesstypes.Permission
	}{
		{
			name:              "a registration on a constant of an alias of accesstypes.Resource",
			constant:          "Aliased",
			wantRegistrations: []ManualRegistration{{Permission: accesstypes.Read, Resource: "Aliased"}},
		},
		{
			name:            "a declaration on a constant of an alias of accesstypes.Permission",
			constant:        "AliasedExport",
			wantPermissions: []accesstypes.Permission{"AliasedExport"},
		},
		{
			name:     "a line that starts with a longer word on a constant of another type",
			constant: "SetWorded",
		},
		{
			name:     "the annotation's name inside a line of prose on a constant of another type",
			constant: "Prosed",
		},
	}
	for _, tt := range read {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := &resourceGenerator{client: &client{}}
			if err := r.readManualDeclarations(named(tt.constant)); err != nil {
				t.Fatalf("readManualDeclarations() error = %v", err)
			}
			if diff := cmp.Diff(tt.wantRegistrations, r.manualRegistrations); diff != "" {
				t.Errorf("the registrations mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantPermissions, r.manualPermissions); diff != "" {
				t.Errorf("the declared permissions mismatch (-want +got):\n%s", diff)
			}
		})
	}

	refusal := func(constant, typeName string) string {
		return fmt.Sprintf("constant %q: @manualAddResource registers a permission on a resource, and the constant's type is %s, so it registers nothing: "+
			"give the constant the type accesstypes.Resource (a type declared over accesstypes.Resource is another type; an alias of it is read as accesstypes.Resource)",
			constant, typeName)
	}
	refused := []struct {
		name     string
		constant string
		wantErr  string
	}{
		{
			name:     "a registration on a constant of a type declared over accesstypes.Resource",
			constant: "Declared",
			wantErr:  refusal("Declared", "github.com/impulseframework/impulse/generation/testdata/permissionfixture.DeclaredResource"),
		},
		{
			name:     "a registration on an untyped constant",
			constant: "UntypedRegistered",
			wantErr:  refusal("UntypedRegistered", "untyped string"),
		},
	}
	for _, tt := range refused {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := &resourceGenerator{client: &client{}}
			if err := r.readManualDeclarations(named(tt.constant)); err == nil || !strings.HasSuffix(err.Error(), tt.wantErr) {
				t.Errorf("readManualDeclarations() error = %v, want the error %q", err, tt.wantErr)
			}
		})
	}
}

// Test_annotationInLooseComment pins that generation refuses an annotation's line in a
// comment of the resources package that is no constant's (a blank line parts it from the
// declaration below it, or no declaration follows it), since it would be read by
// nothing: the comment's position and the line are said, and of several comments, the
// first. Prose that names the annotation inside a line, and a line that starts with
// another annotation's name, are taken.
func Test_annotationInLooseComment(t *testing.T) {
	t.Parallel()

	loaded, _ := loadFixturePackage(t, "permissionfixture")
	comments := parser.LooseComments(loaded)
	starting := func(t *testing.T, prefix string) []*parser.LooseComment {
		t.Helper()

		for _, c := range comments {
			if strings.HasPrefix(c.Text(), prefix) {
				return []*parser.LooseComment{c}
			}
		}
		t.Fatalf("the fixture holds no loose comment starting %q", prefix)

		return nil
	}
	refusal := func(position, line string) string {
		return fmt.Sprintf("%s: the comment holds the line %q and is no constant's: a blank line parts it from the declaration below it, or none follows it. "+
			"An annotation is read from the comment directly above its constant: close the gap, or, if the line is prose, start it with another word", position, line)
	}

	tests := []struct {
		name    string
		prefix  string
		wantErr string
	}{
		{
			name:    "a registration a blank line parts from its constant",
			prefix:  "@manualAddResource(Read)",
			wantErr: refusal("fixture.go:221", "@manualAddResource(Read)"),
		},
		{
			name:    "a declaration a blank line parts from its constant inside a group",
			prefix:  "@manualAddPermission",
			wantErr: refusal("fixture.go:227", "@manualAddPermission"),
		},
		{
			name:    "a declaration in a comment no declaration follows",
			prefix:  "The fixture ends",
			wantErr: refusal("fixture.go:254", "@manualAddPermission"),
		},
		{
			name:   "prose that names the registration inside a line",
			prefix: "This prose",
		},
		{
			name:   "a line that starts with another annotation's name",
			prefix: "@manualAddResourceSet(",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := annotationInLooseComment(starting(t, tt.prefix))
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("annotationInLooseComment() error = %v", err)
				}

				return
			}
			if err == nil || !strings.HasSuffix(err.Error(), tt.wantErr) {
				t.Errorf("annotationInLooseComment() error = %v, want the error %q", err, tt.wantErr)
			}
		})
	}

	if err := annotationInLooseComment(comments); err == nil || !strings.HasSuffix(err.Error(), refusal("fixture.go:221", "@manualAddResource(Read)")) {
		t.Errorf("annotationInLooseComment() over every loose comment error = %v, want the first comment's", err)
	}
}

// Test_readManualDeclarations_annotationAboveAConstGroup pins that an annotation in the
// comment above a const group, which nothing reads, is refused with where to write it:
// any line that starts with @ above a group of resources' or permissions' constants, and
// a declaration of a permission above a group of any constants. The first constant of
// the group and the first such line are said. Prose above a group, another word after
// the @ above constants no annotation is read on, and the comment above a single
// constant are taken as before.
func Test_readManualDeclarations_annotationAboveAConstGroup(t *testing.T) {
	t.Parallel()

	named := permissionFixtureConstants(t)
	refusal := func(constant, line string) string {
		return fmt.Sprintf("constant %q: the comment above its const group holds the line %q, and nothing reads an annotation there: "+
			"an annotation is read from the comment of the constant it stands above. "+
			"Write the line above each constant it is meant for, inside the group; if the line is prose, start it with another word", constant, line)
	}

	refused := []struct {
		name      string
		constants []string
		wantErr   string
	}{
		{
			name:      "a declaration above a group of two permissions",
			constants: []string{"GroupedExport", "GroupedApprove"},
			wantErr:   refusal("GroupedExport", "@manualAddPermission"),
		},
		{
			name:      "a registration above a group of two resources",
			constants: []string{"GroupedLedgers", "GroupedJournals"},
			wantErr:   refusal("GroupedLedgers", "@manualAddResource(Read)"),
		},
		{
			name:      "a misspelled registration above a group of resources",
			constants: []string{"MisspelledAccounts", "MisspelledBudgets"},
			wantErr:   refusal("MisspelledAccounts", "@manualAddResurce(Read)"),
		},
		{
			name:      "a declaration above a group of two untyped constants",
			constants: []string{"UntypedFirst", "UntypedSecond"},
			wantErr:   refusal("UntypedFirst", "@manualAddPermission"),
		},
		{
			name:      "a registration above a group of two untyped constants",
			constants: []string{"UntypedLedgers", "UntypedJournals"},
			wantErr:   refusal("UntypedLedgers", "@manualAddResource(Read)"),
		},
		{
			name:      "a declaration above a group of one permission that has a comment of its own",
			constants: []string{"LoneExport"},
			wantErr:   refusal("LoneExport", "@manualAddPermission"),
		},
	}
	for _, tt := range refused {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := &resourceGenerator{client: &client{}}
			if err := r.readManualDeclarations(named(tt.constants...)); err == nil || !strings.HasSuffix(err.Error(), tt.wantErr) {
				t.Errorf("readManualDeclarations() error = %v, want the error %q", err, tt.wantErr)
			}
		})
	}

	taken := []struct {
		name            string
		constants       []string
		wantPermissions []accesstypes.Permission
	}{
		{
			name:            "prose above a group and a declaration above each constant inside it",
			constants:       []string{"SettledExport", "SettledApprove"},
			wantPermissions: []accesstypes.Permission{"SettledExport", "SettledApprove"},
		},
		{
			name:      "another word after the @ above a group of untyped constants",
			constants: []string{"LabelFirst", "LabelSecond"},
		},
		{
			name:            "a declaration above a single constant with no parentheses",
			constants:       []string{"SingleExport"},
			wantPermissions: []accesstypes.Permission{"SingleExport"},
		},
	}
	for _, tt := range taken {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := &resourceGenerator{client: &client{}}
			if err := r.readManualDeclarations(named(tt.constants...)); err != nil {
				t.Fatalf("readManualDeclarations() error = %v", err)
			}
			if diff := cmp.Diff(tt.wantPermissions, r.manualPermissions); diff != "" {
				t.Errorf("the declared permissions mismatch (-want +got):\n%s", diff)
			}
			if len(r.manualRegistrations) != 0 {
				t.Errorf("the registrations = %v, want none", r.manualRegistrations)
			}
		})
	}

	t.Run("the comment of a group and of a single constant", func(t *testing.T) {
		t.Parallel()

		constants := named("GroupedExport", "SingleExport")
		grouped, single := constants[0], constants[1]
		wantGroup := "GroupedExport and GroupedApprove carry the declaration in the comment above their\ngroup, where nothing reads it.\n\n@manualAddPermission\n"
		if got := grouped.GroupComments(); got != wantGroup {
			t.Errorf("GroupComments() of a grouped constant = %q, want %q", got, wantGroup)
		}
		if got := grouped.Comments(); got != "" {
			t.Errorf("Comments() of a grouped constant = %q, want none", got)
		}
		if got := single.GroupComments(); got != "" {
			t.Errorf("GroupComments() of a single constant = %q, want none", got)
		}
		if got := single.Comments(); !strings.Contains(got, "@manualAddPermission") {
			t.Errorf("Comments() of a single constant = %q, want its own comment", got)
		}
	})
}

// Test_computeCollectionData_oneScopePerName pins that the collection the generator
// computes registers a name in one scope. A constant that registers a permission for the
// whole application and another for a tenant, a registration made by hand for the whole
// application under the name of a tenant's resource, and one for a tenant under the name
// of a resource that registers no permission of its own are each refused, naming the
// resource, what each scope registers and what to write. The collection finds a
// resource's scope by its name alone (resource.GeneratedCollection.Scope), so a name of
// two scopes was answered with either, one run to the next. A name registered twice in
// one scope is one resource, as it was.
func Test_computeCollectionData_oneScopePerName(t *testing.T) {
	t.Parallel()

	const whatToWrite = `: a name is of one scope, which a role's grant and a check find by the name alone. ` +
		`Register both in one scope, written with @permissionScope on a struct and as the second argument of @manualAddResource on a constant, ` +
		`or give one of the two a name of its own`

	t.Run("a constant that registers in both scopes", func(t *testing.T) {
		t.Parallel()

		r := &resourceGenerator{client: &client{}}
		if err := r.readManualDeclarations(permissionFixtureConstants(t)("Divided")); err != nil {
			t.Fatalf("readManualDeclarations() error = %v", err)
		}

		wantErr := `"Divided" is registered for the whole application (Read) and for a tenant (Update)` + whatToWrite
		if _, err := r.computeCollectionData(); err == nil || !strings.HasSuffix(err.Error(), wantErr) {
			t.Errorf("computeCollectionData() error = %v, want the error %q", err, wantErr)
		}
	})

	// The fixture's Vaults is a tenant's resource that registers List, its ScopedThings
	// a tenant's registration made by hand, and its Sprockets a resource of the whole
	// application that, with no route generated, registers no permission and declares
	// what a condition reads.
	tests := []struct {
		name    string
		add     ManualRegistration
		wantErr string
	}{
		{
			name:    "a registration for the whole application under the name of a tenant's resource",
			add:     ManualRegistration{Permission: accesstypes.Read, Resource: "Vaults"},
			wantErr: `"Vaults" is registered for the whole application (Read) and for a tenant (List)` + whatToWrite,
		},
		{
			name:    "a registration for a tenant under the name of a resource that registers no permission",
			add:     ManualRegistration{Scope: accesstypes.DomainPermissionScope, Permission: accesstypes.Read, Resource: "Sprockets"},
			wantErr: `"Sprockets" is registered for the whole application and for a tenant (Read)` + whatToWrite,
		},
		{
			name: "a second registration in the scope the name is registered in",
			add:  ManualRegistration{Scope: accesstypes.DomainPermissionScope, Permission: accesstypes.Update, Resource: "ScopedThings"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := collectionFixtureGenerator(t)
			r.manualRegistrations = append(r.manualRegistrations, tt.add)

			_, err := r.computeCollectionData()
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("computeCollectionData() error = %v, want none", err)
				}

				return
			}
			if err == nil || !strings.HasSuffix(err.Error(), tt.wantErr) {
				t.Errorf("computeCollectionData() error = %v, want the error %q", err, tt.wantErr)
			}
		})
	}
}

// Test_computeCollectionData_noDotInAManualName pins that a resource registered by hand,
// by a constant's @manualAddResource or by WithManualResources, is refused a name with
// a dot: a dot separates a resource from one of its fields, so the name would be read
// as a field of another resource and would answer for it. The same registration under
// a name without one is taken.
func Test_computeCollectionData_noDotInAManualName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		add     ManualRegistration
		wantErr string
	}{
		{
			name: "a name with a dot",
			add:  ManualRegistration{Permission: accesstypes.Read, Resource: "Vaults.name"},
			wantErr: `manual registration for resource "Vaults.name": a resource's name holds no dot. ` +
				`A dot separates a resource from one of its fields, so this name would be read as a field of another resource and would answer for it. ` +
				`Give the registration a name without a dot; a field's permissions are registered with its resource`,
		},
		{
			name: "the same registration under a name without a dot",
			add:  ManualRegistration{Permission: accesstypes.Read, Resource: "VaultNames"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := collectionFixtureGenerator(t)
			r.manualRegistrations = append(r.manualRegistrations, tt.add)

			_, err := r.computeCollectionData()
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("computeCollectionData() error = %v, want none", err)
				}

				return
			}
			if err == nil || !strings.HasSuffix(err.Error(), tt.wantErr) {
				t.Errorf("computeCollectionData() error = %v, want the error %q", err, tt.wantErr)
			}
		})
	}
}

// Test_computeCollectionData_declaredPermissions pins where a declared permission goes,
// from the annotation on: the generator reads it off the resources package's constants
// beside the resources registered by hand, computes it into the collection, sorted, so
// the generated collection lists it with no resource, and writes it into the collection
// file, which an application that declares none is written without.
func Test_computeCollectionData_declaredPermissions(t *testing.T) {
	t.Parallel()

	r := &resourceGenerator{client: &client{}}
	if err := r.readManualDeclarations(permissionFixtureConstants(t)("ExportReports", "Dormant", "ApproveBudgets", "Reports")); err != nil {
		t.Fatalf("readManualDeclarations() error = %v", err)
	}

	data, err := r.computeCollectionData()
	if err != nil {
		t.Fatalf("computeCollectionData() error = %v", err)
	}
	if diff := cmp.Diff([]accesstypes.Permission{"ApproveBudgets", "ExportReports"}, data.Permissions); diff != "" {
		t.Errorf("computeCollectionData() permissions mismatch (-want +got):\n%s", diff)
	}

	collection, err := resource.NewGeneratedCollection(data)
	if err != nil {
		t.Fatalf("resource.NewGeneratedCollection() error = %v", err)
	}
	want := map[accesstypes.Permission][]accesstypes.Resource{"ApproveBudgets": nil, "ExportReports": nil, accesstypes.Read: {"Reports"}}
	if diff := cmp.Diff(want, collection.List()); diff != "" {
		t.Errorf("the generated collection's List() mismatch (-want +got):\n%s", diff)
	}

	render := func(t *testing.T, data resource.CollectionData) string {
		t.Helper()

		output, err := r.generateTemplateOutput("collectionTemplate", collectionTemplate, &collectionFileData{Source: "pkg/resources", Package: "router", Data: data})
		if err != nil {
			t.Fatalf("generateTemplateOutput() error = %v", err)
		}
		formatted, err := format.Source(output)
		if err != nil {
			t.Fatalf("rendered collection file is not valid Go: %v\n%s", err, output)
		}

		return strings.Join(strings.Fields(string(formatted)), " ")
	}
	// The declared permissions are the collection data's last entry, after the
	// resources, and the one thing a collection file that declares some holds beyond
	// the file of the same application declaring none.
	const (
		declared = ` Permissions: []accesstypes.Permission{accesstypes.Permission("ApproveBudgets"), accesstypes.Permission("ExportReports")},`
		closing  = ` }) }) // Collection returns`
	)
	with := render(t, data)
	data.Permissions = nil
	without := render(t, data)
	head, tail, found := strings.Cut(without, closing)
	if !found || strings.Contains(without, "ApproveBudgets") {
		t.Fatalf("a collection file with no declared permission names one, or does not close its data with %q:\n%s", closing, without)
	}
	if want := head + declared + closing + tail; with != want {
		t.Errorf("rendered collection file mismatch (-want +got):\n%s", cmp.Diff(want, with))
	}
}
