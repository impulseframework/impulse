package generation

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ettle/strcase"
	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/generation/parser"
	"github.com/impulseframework/impulse/resource"
	"golang.org/x/tools/go/packages"
)

type typescriptGenerator struct {
	*client
	genPermission         bool
	genMetadata           bool
	genEnums              bool
	typescriptDestination string
	rc                    *resource.GeneratedCollection
	routerResources       []accesstypes.Resource
	// tokenIssuers are the descriptor's tokens blocks by session outlet, for the outlets
	// whose Auth issues tokens for the application's machine outlets (tokenIssuers);
	// tokensOn picks the target outlet's.
	tokenIssuers map[string]*tsAPITokens
	// manualRegistrations are the declared registrations with no generated handler;
	// each carries its own outlet membership for the outlet filter.
	manualRegistrations []ManualRegistration
	// domainRouteSegment/domainRouteParam mirror the resourceGenerator's route pair so
	// TypeScript route metadata can render the domain segment of domain-scoped routes.
	domainRouteSegment string
	domainRouteParam   string
	// domainWord mirrors the resourceGenerator's word for a tenant, which the client's
	// descriptor carries beside the route pair (domainRoute.word).
	domainWord tenantWordData
	// tenantCreation mirrors the resourceGenerator's decision whether the create-your-tenant
	// route is generated (validateTenantCreation). The target's own parse of the tenant
	// record cannot make it: the decision reads the outlets' auths, which this generator
	// does not know.
	tenantCreation tenantCreation
	// tenantDirectories says the package declares a tenant's directories record,
	// whichever outlets serve it: the outlet filter notes it before it drops the records
	// off the target outlet (applyOutletFilter), since the create-your-tenant route takes
	// a directory wherever it is served.
	tenantDirectories bool
	// directoryRolePicker mirrors the resourceGenerator's choice of the list the role of
	// the method that opens a tenant to its directory is picked from: the roles that
	// exist in one tenant, of the auth whose generated identity client judges the role
	// (directoryRolePicker). The target's own parse cannot make the choice: it reads
	// the outlets' auths. Empty where the program writes no such method, and in a
	// generator built on its own, whose client then takes the role as text.
	directoryRolePicker string
	// outletName is the router outlet this target serves (ForOutlet): every emitted
	// file is filtered to the outlet's members. Empty means the default outlet
	// (resolveOptions fills the name in; targetOutlet covers directly constructed
	// generators in tests).
	outletName string
	// outletExcluded are the collection resource names owned exclusively by other
	// outlets — the parsed resources, computed resources, RPC methods, and manual
	// registrations that are not on the target outlet — which the constants output
	// omits.
	outletExcluded []accesstypes.Resource
	// outletExcludedTables are the excluded resource and computed-resource names,
	// for enum filtering: an @enumerate type whose table belongs exclusively to
	// other outlets is not emitted.
	outletExcludedTables map[string]struct{}
}

// targetOutlet is the router outlet this target serves (ForOutlet), defaulting to
// the default outlet.
func (t *typescriptGenerator) targetOutlet() string {
	if t.outletName == "" {
		return defaultOutletName
	}

	return t.outletName
}

// excludeFromOutlet reports whether the member is off the target outlet, recording
// an excluded member's collection resource name — and, for table-backed kinds, its
// table name for enum filtering — so the collection-derived outputs drop the same
// registrations the parsed sets drop.
func (t *typescriptGenerator) excludeFromOutlet(m *outletMembership, resourceName string, isTable bool) bool {
	if m.OnOutlet(t.targetOutlet()) {
		return false
	}

	t.outletExcluded = append(t.outletExcluded, accesstypes.Resource(resourceName))
	if isTable {
		t.outletExcludedTables[resourceName] = struct{}{}
	}

	return true
}

// validateOutletMemberReferences rejects a member that references a resource excluded
// from the target outlet — a method's declared transition root, the resource of the row a
// method names (@target), a resource whose rows offer a method (@callerEnters(Row, ...)),
// or the resource a declared @enumerate names on a method's, resource's, or computed
// resource's field.
// The emitted metadata names such a resource through the Resources constant, which
// the filtered constants file no longer declares; silently narrowing the metadata in
// this client alone would misrepresent the member, so the mismatch fails generation
// with the fix instead. (A key's inferred enumeration is not a declaration and
// degrades to its plain type; see resourceFieldsTypescriptType.)
func (t *typescriptGenerator) validateOutletMemberReferences(resources []*resourceInfo, computedResources []*computedResource) error {
	excluded := func(name string) bool {
		return slices.Contains(t.outletExcluded, accesstypes.Resource(name))
	}
	enumerates := func(kind, member, field, enumerated string) error {
		return errors.Newf("outlet %q: %s %s field %s enumerates %s, which is not on the outlet; attach %s to the outlet via @%s, or drop the @enumerate annotation", t.targetOutlet(), kind, member, field, enumerated, enumerated, outletKeyword)
	}

	for _, method := range t.rpcMethods {
		if tr := method.Transition; tr != nil && excluded(tr.RootResource) {
			return errors.Newf("outlet %q: RPC method %s declares a transition on %s, which is not on the outlet; a client cannot carry a transition whose resource it does not emit — attach %s to the outlet via @%s, or move the method off it", t.targetOutlet(), method.Name(), tr.RootResource, tr.RootResource, outletKeyword)
		}
		if target := method.Target; target != nil && excluded(target.RootResource) {
			return errors.Newf("outlet %q: RPC method %s names a row of %s (@%s), which is not on the outlet: the method's metadata names the resource, and this client does not emit it. Attach %s to the outlet via @%s, or move the method off it", t.targetOutlet(), method.Name(), target.RootResource, targetKeyword, target.RootResource, outletKeyword)
		}
		for _, row := range method.OfferedOn {
			if excluded(row.RootResource) {
				return errors.Newf("outlet %q: RPC method %s is offered on the rows of %s (@%s), which is not on the outlet: the method's metadata names the resource, and this client does not emit it. Attach %s to the outlet via @%s, or move the method off it", t.targetOutlet(), method.Name(), row.RootResource, callerEntersKeyword, row.RootResource, outletKeyword)
			}
		}
		for _, field := range method.Fields {
			if field.IsEnumerated() && excluded(field.EnumeratedResource()) {
				return enumerates("RPC method", method.Name(), field.Name(), field.EnumeratedResource())
			}
		}
	}
	for _, res := range resources {
		for _, field := range res.Fields {
			if field.HasDeclaredEnumeration() && excluded(field.EnumeratedResource()) {
				return enumerates("resource", t.pluralize(res.Name()), field.Name(), field.EnumeratedResource())
			}
		}
	}
	for _, res := range computedResources {
		for _, field := range res.Fields {
			if field.IsEnumerated && excluded(field.EnumeratedResource()) {
				return enumerates("computed resource", t.pluralize(res.Name()), field.Name(), field.EnumeratedResource())
			}
		}
	}

	return nil
}

// applyOutletFilter narrows the parsed sets to the target outlet's members. Every
// member on another outlet falls away here — resources, computed resources, and
// RPC methods — and is recorded so the collection-derived constants drop the same
// registrations; the surviving members' cross-outlet references are then validated.
// A key's inferred enumeration resolves against the outlet's members only, so a key
// into a resource on another outlet degrades to its plain type instead of referencing
// a Resources constant the filtered output no longer declares; a declared enumeration
// is a statement about the field and fails generation instead.
func (t *typescriptGenerator) applyOutletFilter(resources []*resourceInfo, computedResources []*computedResource) ([]*resourceInfo, []*computedResource, error) {
	t.outletExcludedTables = make(map[string]struct{})
	// The methods that turn the tenant record's directory-only switch are served with
	// the record, and the one that takes a tenant's directory, the ones that say how a
	// tenant admits its directory's people and the ones of its word for its directory's
	// second factor with the directories record, so each leaves the outlet's constants
	// with its record.
	// The action of the create-your-tenant route needs nothing here: the collection
	// marks it an action no role is given, and such an action is in no outlet's
	// constants (resource.CollectionResource.NoRole).
	var tenant *resourceInfo
	for _, res := range resources {
		if res.IsTenant {
			tenant = res
		}
	}
	for _, res := range resources {
		if res.IsTenantDirectory {
			t.tenantDirectories = true
		}
		if res.declaresDirectoryOnly() && !res.OnOutlet(t.targetOutlet()) {
			for _, method := range directoryOnlyMethodsOf(res.Name()) {
				t.outletExcluded = append(t.outletExcluded, accesstypes.Resource(method.Name))
			}
		}
		if tenant != nil && res.IsTenantDirectory && !res.OnOutlet(t.targetOutlet()) {
			for _, method := range directoryTakeMethodsOf(tenant.Name()) {
				t.outletExcluded = append(t.outletExcluded, accesstypes.Resource(method.Name))
			}
		}
		if tenant != nil && res.IsTenantDirectory && res.DirectoryDefaultSeatField != nil && !res.OnOutlet(t.targetOutlet()) {
			for _, method := range directoryRoleMethodsOf(tenant.Name()) {
				t.outletExcluded = append(t.outletExcluded, accesstypes.Resource(method.Name))
			}
		}
		if tenant != nil && res.IsTenantDirectory && res.DirectorySecondFactorField != nil && !res.OnOutlet(t.targetOutlet()) {
			for _, method := range directoryFactorMethodsOf(tenant.Name()) {
				t.outletExcluded = append(t.outletExcluded, accesstypes.Resource(method.Name))
			}
		}
	}
	resources = slices.DeleteFunc(resources, func(res *resourceInfo) bool {
		return t.excludeFromOutlet(&res.outletMembership, t.pluralize(res.Name()), true)
	})
	computedResources = slices.DeleteFunc(computedResources, func(res *computedResource) bool {
		return t.excludeFromOutlet(&res.outletMembership, t.pluralize(res.Name()), true)
	})
	t.rpcMethods = slices.DeleteFunc(t.rpcMethods, func(method *rpcMethodInfo) bool {
		return t.excludeFromOutlet(&method.outletMembership, method.Name(), false)
	})

	if err := t.validateOutletMemberReferences(resources, computedResources); err != nil {
		return nil, nil, err
	}

	t.excludeManualRegistrations(resources, computedResources)

	t.routerResources = slices.DeleteFunc(slices.Clone(t.routerResources), func(res accesstypes.Resource) bool {
		return slices.Contains(t.outletExcluded, res)
	})

	return resources, computedResources, nil
}

// excludeManualRegistrations drops the manual registrations off the target outlet
// from the collection-derived constants. Exclusion is by resource name, so a name
// the outlet still claims — through a surviving member or a manual registration on
// the outlet — stays even when another registration on it is off the outlet.
func (t *typescriptGenerator) excludeManualRegistrations(resources []*resourceInfo, computedResources []*computedResource) {
	claimed := make(map[accesstypes.Resource]struct{}, len(resources)+len(computedResources)+len(t.rpcMethods)+len(t.manualRegistrations))
	for _, res := range resources {
		claimed[accesstypes.Resource(t.pluralize(res.Name()))] = struct{}{}
	}
	for _, res := range computedResources {
		claimed[accesstypes.Resource(t.pluralize(res.Name()))] = struct{}{}
	}
	for _, method := range t.rpcMethods {
		claimed[accesstypes.Resource(method.Name())] = struct{}{}
	}
	for _, reg := range t.manualRegistrations {
		m := outletMembership{OutletNames: reg.Outlets}
		if m.OnOutlet(t.targetOutlet()) {
			claimed[reg.Resource] = struct{}{}
		}
	}

	for _, reg := range t.manualRegistrations {
		if _, ok := claimed[reg.Resource]; ok || slices.Contains(t.outletExcluded, reg.Resource) {
			continue
		}
		t.outletExcluded = append(t.outletExcluded, reg.Resource)
	}
}

// parseResources parses the resource and virtual-resource packages, returning the parsed
// resources alongside the resources package, whose named types the enum generation
// consumes.
func (t *typescriptGenerator) parseResources(packageMap map[string]*packages.Package) ([]*resourceInfo, *parser.Package, error) {
	pkg := packageMap[t.resource.Package()]
	if pkg == nil {
		return nil, nil, errors.Newf("no packages found in %q", t.resource.Dir())
	}
	resourcesPkg := parser.ParsePackage(pkg)
	if err := t.registerEnumerations(resourcesPkg.NamedTypes); err != nil {
		return nil, nil, err
	}
	if err := t.registerFeatures(resourcesPkg.Constants); err != nil {
		return nil, nil, err
	}

	resources, err := t.structsToResources(resourcesPkg.Structs, t.validateStructNameMatchesFile(pkg, true), validateNoPermTags, validateConditionsTags, validateMaskingTags)
	if err != nil {
		return nil, nil, err
	}

	if t.genVirtualResources {
		pkg := packageMap[t.virtual.Package()]
		virtualStructs := parser.ParsePackage(pkg).Structs
		virtualResources, err := t.structsToVirtualResources(virtualStructs, t.validateStructNameMatchesFile(pkg, true), validateNoPermTags, validateConditionsTags, validateMaskingTags)
		if err != nil {
			return nil, nil, err
		}

		resources = append(resources, virtualResources...)
		sortResources(resources)
	}

	identityResources, err := t.identityResources(packageMap, pkg)
	if err != nil {
		return nil, nil, err
	}
	if err := t.resolveRunSubjectSets(slices.Concat(resources, identityResources)); err != nil {
		return nil, nil, err
	}
	// A declaration of an auth's generated management that serves no route has nothing
	// for a browser: it is declared for the methods' own reads and writes.
	identityResources = slices.DeleteFunc(identityResources, func(res *resourceInfo) bool {
		return len(resourceEndpoints(res)) == 0
	})
	if len(identityResources) > 0 {
		resources = append(resources, identityResources...)
		sortResources(resources)
	}

	return resources, resourcesPkg, nil
}

// parseRPCMethods parses the methods a browser client may carry into the target: the
// application's RPC package and the methods of every auth's generated management, in
// name order, the scheduled ones apart.
func (t *typescriptGenerator) parseRPCMethods(packageMap map[string]*packages.Package) error {
	if !t.hasRPC() {
		return nil
	}
	methods, err := t.identityMethods(packageMap, packageMap[t.resource.Package()])
	if err != nil {
		return err
	}
	if t.genRPCMethods {
		pkg := packageMap[t.rpc.Package()]
		own, err := t.structsToRPCMethods(parser.ParsePackage(pkg).Structs, t.validateStructNameMatchesFile(pkg, false), validateNoPermTags, validateConditionsTags, validateMaskingTags)
		if err != nil {
			return err
		}
		methods = append(methods, own...)
	}
	sortMethods(methods)
	// A scheduled method is Cloud Scheduler's to call, never a browser's: the
	// client carries the methods a person calls alone.
	t.rpcMethods, t.scheduledMethods = splitScheduled(methods)

	return t.validateRPCPickerSources(t.rpcMethods)
}

func (t *typescriptGenerator) Generate() error {
	log.Println("Starting TypescriptGenerator Generation")

	begin := time.Now()

	packageMap, err := parser.LoadPackages(t.loadPackages...)
	if err != nil {
		return errors.Wrap(err, "parser.LoadPackages()")
	}
	t.notePackages(packageMap)

	resources, resourcesPkg, err := t.parseResources(packageMap)
	if err != nil {
		return err
	}

	// Every package parses against the whole application before the outlet filter
	// runs: an RPC method's transition root, target, or enumerated field resolves by
	// name against the parsed resources, and a method on another outlet may name a
	// resource on another outlet. Only the members that survive the filter have
	// references worth validating (validateOutletMemberReferences).
	var computedResources []*computedResource
	if t.genComputedResources {
		pkg := packageMap[t.computed.Package()]
		compStructs := parser.ParsePackage(pkg).Structs
		computedResources, err = t.structsToCompResources(compStructs, t.validateStructNameMatchesFile(pkg, true), validateNoPermTags, validateConditionsTags, validateMaskingTags)
		if err != nil {
			return err
		}
	}

	// The computed resources of an auth's generated management, declared beside its
	// methods.
	generated, err := t.identityComputedResources(packageMap, packageMap[t.resource.Package()])
	if err != nil {
		return err
	}
	if len(generated) > 0 {
		computedResources = append(computedResources, generated...)
		slices.SortStableFunc(computedResources, func(a, b *computedResource) int {
			return strings.Compare(a.Name(), b.Name())
		})
	}

	// A field-scope @enumerate may name a computed resource, so the declarations
	// resolve only now, against every kind, before the filter narrows the sets.
	if err := t.resolveParsedEnumerations(resources, computedResources); err != nil {
		return err
	}
	// A field's @roleOf reads its auth's role file, as the Go target's does, so the
	// metadata lists the roles the field may hold.
	if err := t.resolveRoleFields(resources, computedResources); err != nil {
		return err
	}
	if err := t.validatePickerSources(resources, computedResources); err != nil {
		return err
	}

	// A view's @rowsOf names a table-backed resource, refusing a view of either kind,
	// so it too resolves against every kind before the filter narrows the sets.
	if err := t.resolveViewDeclarations(resources, computedResources); err != nil {
		return err
	}

	if err := t.parseRPCMethods(packageMap); err != nil {
		return err
	}

	resources, computedResources, err = t.applyOutletFilter(resources, computedResources)
	if err != nil {
		return err
	}

	if err := t.resolveTypescriptTypes(resources, computedResources); err != nil {
		return err
	}

	// The target directory may not exist on a first generate into a fresh
	// application; nothing else in the pipeline creates it.
	if err := os.MkdirAll(t.typescriptDestination, 0o750); err != nil {
		return errors.Wrap(err, "os.MkdirAll()")
	}

	// The target's generated files are the ones opening with the generation header;
	// whichever this run does not rewrite go in the stale sweep at the end of the run.
	if t.genMetadata || t.genPermission || t.genEnums {
		t.output.registerOutput(t.typescriptDestination, headerComment)
	}

	if err := t.runTypescriptMetadataGeneration(); err != nil {
		return err
	}

	if err := t.runTypescriptPermissionGeneration(); err != nil {
		return err
	}

	if err := t.runTypescriptEnumGeneration(resourcesPkg.NamedTypes); err != nil {
		return err
	}

	log.Printf("Finished Typescript generation in %s\n", time.Since(begin))

	return nil
}

// resolveParsedEnumerations resolves every field-scope @enumerate against the resources
// this target parsed, of every kind and on every outlet. The targets of one generation
// share a client, and the target before this one left it holding its own outlet's
// members; a name resolves against the client's sets, so they are this target's before
// any name is looked up. Resolved against the earlier target's members, a field of this
// outlet that names a resource of this outlet alone was refused as naming a resource
// that does not exist.
func (t *typescriptGenerator) resolveParsedEnumerations(resources []*resourceInfo, computedResources []*computedResource) error {
	t.resources = resources
	t.computedResources = computedResources

	if err := t.resolveFieldEnumerations(resources, computedResources); err != nil {
		return err
	}

	// The name fields read the enumerations resolved above, as the Go target's do, so
	// the row types and the metadata name the fields the handlers serve.
	return t.resolveNameFields(resources)
}

func (t *typescriptGenerator) runTypescriptEnumGeneration(namedTypes []*parser.NamedType) error {
	if !t.genEnums {
		return nil
	}

	if err := t.generateEnums(namedTypes); err != nil {
		return errors.Wrap(err, "generateEnums")
	}

	return nil
}

func (t *typescriptGenerator) runTypescriptPermissionGeneration() error {
	if !t.genPermission {
		return nil
	}
	begin := time.Now()

	log.Println("Starting typescript resource permission generation...")

	routerData := t.rc.TypescriptDataExcluding(t.outletExcluded...)

	piiResourceFields := make(map[accesstypes.Resource]map[accesstypes.Tag]bool, len(t.resources)+len(t.computedResources))
	for _, res := range t.resources {
		for _, field := range res.Fields {
			if field.IsPII() {
				if _, ok := piiResourceFields[accesstypes.Resource(t.pluralize(res.Name()))]; !ok {
					piiResourceFields[accesstypes.Resource(t.pluralize(res.Name()))] = make(map[accesstypes.Tag]bool)
				}
				piiResourceFields[accesstypes.Resource(t.pluralize(res.Name()))][accesstypes.Tag(caser.ToCamel(field.Name()))] = true
			}
		}
	}

	for _, res := range t.computedResources {
		for _, field := range res.Fields {
			if field.IsPII() {
				if _, ok := piiResourceFields[accesstypes.Resource(t.pluralize(res.Name()))]; !ok {
					piiResourceFields[accesstypes.Resource(t.pluralize(res.Name()))] = make(map[accesstypes.Tag]bool)
				}
				piiResourceFields[accesstypes.Resource(t.pluralize(res.Name()))][accesstypes.Tag(caser.ToCamel(field.Name()))] = true
			}
		}
	}

	// A name field whose pointed-to name is PII is PII itself: its constant joins the
	// resource's PII names, so a filter by it travels as one by that name does.
	nameFields := make(tsNameFields)
	for _, res := range t.resources {
		resourceName := accesstypes.Resource(t.pluralize(res.Name()))
		for _, name := range res.NameFields {
			tag := accesstypes.Tag(name.WireName())
			nameFields[resourceName] = append(nameFields[resourceName], tag)
			if !name.IsPII() {
				continue
			}
			if _, ok := piiResourceFields[resourceName]; !ok {
				piiResourceFields[resourceName] = make(map[accesstypes.Tag]bool)
			}
			piiResourceFields[resourceName][tag] = true
		}
	}

	templateData := tsConstantsData{
		File:          t,
		Data:          routerData,
		RPCMethods:    t.rpcMethods,
		ManualMethods: t.manualMethods(routerData.Methods),
		PIIMap:        piiResourceFields,
		NameFields:    nameFields,
	}

	output, err := t.generateTemplateOutput(typescriptConstantsTemplate, typescriptConstantsTemplate, templateData)
	if err != nil {
		return errors.Wrap(err, "c.generateTemplateOutput()")
	}

	destinationFilePath := filepath.Join(t.typescriptDestination, generatedTypescriptFileName("constants"))
	if err := t.output.writeGeneratedFile(destinationFilePath, output); err != nil {
		return errors.Wrap(err, "generatedOutput.writeGeneratedFile()")
	}

	log.Printf("Generated Permissions in %s: %s\n", time.Since(begin), destinationFilePath)

	return nil
}

func (t *typescriptGenerator) runTypescriptMetadataGeneration() error {
	if !t.genMetadata {
		return nil
	}

	if err := t.generateTypescriptMetadata(); err != nil {
		return errors.Wrap(err, "generateTypescriptResources")
	}

	return nil
}

func (t *typescriptGenerator) generateTypescriptMetadata() error {
	begin := time.Now()
	log.Println("Starting typescript metadata generation...")

	if err := t.generateResourceMetadata(); err != nil {
		return errors.Wrap(err, "generateResourceMetadata()")
	}

	if err := t.generateMethodMetadata(); err != nil {
		return errors.Wrap(err, "generateMethodMetadata()")
	}

	if err := t.generateAPIClient(); err != nil {
		return errors.Wrap(err, "generateAPIClient()")
	}

	log.Printf("Generated typescript metadata in %s\n", time.Since(begin))

	return nil
}

func (t *typescriptGenerator) generateResourceMetadata() error {
	begin := time.Now()
	log.Println("Starting resource metadata generation...")
	hasDomainScoped := anyDomainScoped(t.resources, t.computedResources)

	output, err := t.generateTemplateOutput(typescriptResourcesTemplate, typescriptResourcesTemplate, tsResourcesData{
		File:              t,
		Resources:         t.resources,
		ComputedResources: t.computedResources,
		ConsolidatedRoute: t.ConsolidatedRoute,
		GenPrefix:         genPrefix,
		DomainRoutePrefix: fmt.Sprintf("%s/{%s}", t.domainRouteSegment, t.domainRouteParam),
		DomainRouteParam:  t.domainRouteParam,
		DomainRoutePath:   domainRoutePath(t.domainRouteSegment, t.domainRouteParam),
		HasDomainScoped:   hasDomainScoped,
		Workflows:         t.assembleWorkflows(),
		FeatureFlags:      t.servesFeatureFlags(),
	})
	if err != nil {
		return errors.Wrap(err, "generateTemplateOutput()")
	}

	destinationFilePath := filepath.Join(t.typescriptDestination, generatedTypescriptFileName("resources"))
	if err := t.output.writeGeneratedFile(destinationFilePath, output); err != nil {
		return errors.Wrap(err, "generatedOutput.writeGeneratedFile()")
	}

	log.Printf("Generated resource metadata in %s: %s\n", time.Since(begin), destinationFilePath)

	return nil
}

// anyDomainScoped says whether the metadata serves anything under the tenant segment: a
// table, virtual or computed resource annotated @permissionScope(domain), or a user
// surface's tenant partition. The domain route exports (DomainRouteParam, DomainRoutePath)
// are emitted exactly then, as the client's domainRoute is.
func anyDomainScoped(resources []*resourceInfo, computed []*computedResource) bool {
	for _, res := range resources {
		if res.IsDomainScoped() {
			return true
		}
	}
	for _, res := range computed {
		if res.IsDomainScoped() {
			return true
		}
	}

	return false
}

// domainRoutePath is the tenant segment pair as the browser's router matches it
// ("stations/:stationID"): the route every tenant-scoped page of the console lives
// under, with the parameter the console's tenant guard reads the tenant from. The
// API's pair writes the parameter in braces; the router writes it with a colon.
func domainRoutePath(segment, param string) string {
	return fmt.Sprintf("%s/:%s", segment, param)
}

func (t *typescriptGenerator) generateMethodMetadata() error {
	begin := time.Now()
	log.Println("Starting method metadata generation...")

	output, err := t.generateTemplateOutput(typescriptMethodsTemplate, typescriptMethodsTemplate, tsMethodsData{
		File:         t,
		RPCMethods:   t.rpcMethods,
		GenPrefix:    genPrefix,
		FeatureFlags: t.servesFeatureFlags(),
		TenantOwn:    t.tenantOwnClientData(),
	})
	if err != nil {
		return errors.Wrap(err, "generateTemplateOutput()")
	}

	destinationFilePath := filepath.Join(t.typescriptDestination, generatedTypescriptFileName("methods"))
	if err := t.output.writeGeneratedFile(destinationFilePath, output); err != nil {
		return errors.Wrap(err, "generatedOutput.writeGeneratedFile()")
	}

	log.Printf("Generated methods metadata in %s: %s\n", time.Since(begin), destinationFilePath)

	return nil
}

func (t *typescriptGenerator) generateEnums(namedTypes []*parser.NamedType) error {
	begin := time.Now()
	log.Println("Starting enum generation...")

	enumMap, enumTables, err := t.retrieveDatabaseEnumValues(namedTypes)
	if err != nil {
		return err
	}

	// An @enumerate type whose table belongs exclusively to other outlets is not
	// this client's to enumerate; a table the generator cannot attribute to an
	// outlet (schema-only, no parsed resource) always stays.
	for typeName, tableName := range enumTables {
		if _, gone := t.outletExcludedTables[tableName]; gone {
			delete(enumMap, typeName)
		}
	}

	output, err := t.generateTemplateOutput("typescriptEnumsTemplate", typescriptEnumsTemplate, tsEnumsData{
		Source:     t.resource.Dir(),
		NamedTypes: namedTypes,
		EnumMap:    enumMap,
	})
	if err != nil {
		return errors.Wrap(err, "generateTemplateOutput()")
	}

	destinationFilePath := filepath.Join(t.typescriptDestination, generatedTypescriptFileName("enums"))
	if err := t.output.writeGeneratedFile(destinationFilePath, output); err != nil {
		return errors.Wrap(err, "generatedOutput.writeGeneratedFile()")
	}

	log.Printf("Generated enums in %s: %s\n", time.Since(begin), destinationFilePath)

	return nil
}

// resolveTypescriptTypes types every field the target renders before anything does:
// computed and RPC fields from their walked wire types, table and view fields on the
// column path, keeping the resources the collection registers. Every field that
// resolves to no type is reported in one run.
func (t *typescriptGenerator) resolveTypescriptTypes(resources []*resourceInfo, computedResources []*computedResource) error {
	var errs []error
	for _, res := range computedResources {
		if err := computedFieldsTypescriptType(res); err != nil {
			errs = append(errs, err)
		}
	}
	t.computedResources = computedResources

	t.resources = make([]*resourceInfo, 0, len(resources))
	for _, res := range resources {
		if t.rc.ResourceExists(accesstypes.Resource(t.pluralize(res.Name()))) {
			if err := t.resourceFieldsTypescriptType(res); err != nil {
				errs = append(errs, err)
			}
			t.resources = append(t.resources, res)
		}
	}

	for _, rpcMethod := range t.rpcMethods {
		if err := rpcFieldsTypescriptType(rpcMethod); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return errors.Wrapf(errors.Join(errs...), "encountered %d TypeScript type errors", len(errs))
	}

	return nil
}

// resourceFieldsTypescriptType resolves a table or view resource's field types on the
// column path: the leaf a field's Go type reaches (the built-in table, a @typescript
// declaration, a NullEnum's argument, a named basic type), or the interface derived
// from the struct it holds, rendered in the resource's namespace. A field that reaches
// neither fails generation naming the field, the type, and the fix; every such field
// in the resource is reported together. A key's picker resolves afterwards, on the
// resolved type, as before.
func (t *typescriptGenerator) resourceFieldsTypescriptType(res *resourceInfo) error {
	plural := t.pluralize(res.Name())
	// One walker per resource: a struct two of its columns hold is one interface.
	walker := newColumnWalker(t.leaves())
	var errs []error
	for _, field := range res.Fields {
		path := plural + "." + field.Name()
		class, err := t.leaves().classifyColumn(field.GoType())
		if err != nil {
			errs = append(errs, columnTypeRefusal(path, err))

			continue
		}
		// The classifier read one pointer through; a pointer to a slice the client
		// would decode natively is refused, since the client cannot, on either
		// nullability.
		if err := t.leaves().refusePointerToSlice(field.GoType(), field.SpannerType, class); err != nil {
			errs = append(errs, columnTypeRefusal(path, err))

			continue
		}
		switch {
		case class.Derive != nil:
			shape, err := walker.walkColumn(class.Derive, path)
			if err != nil {
				errs = append(errs, err)

				continue
			}
			field.setColumnType(plural+"."+shape.TypescriptName(), objectDisplayType, nil, class.Slice)
		default:
			field.setColumnType(class.Leaf.TS, class.Leaf.DisplayType(), class.Leaf.Import, class.Slice)
		}

		t.resolveKeyEnumeration(field)
	}
	res.ColumnShapes = walker.Shapes()

	if len(errs) > 0 {
		return errors.Wrapf(errors.Join(errs...), "resource %s", plural)
	}

	return nil
}

// columnTypeRefusal is the message for a column type that reaches no TypeScript type:
// the field's path, the classifier's finding, and the fix. A refusal that names its
// own fix (a database/sql Null wrapper, which no application can annotate; a pointer to
// a slice, which the client cannot read) is reported as it stands.
func columnTypeRefusal(path string, cause error) error {
	var own *ownFixRefusal
	if errors.As(cause, &own) {
		return errors.Newf("%s: %s", path, own.Error())
	}

	return errors.Newf("%s: %s; declare the type's TypeScript form with @%s(Name, from: %q) on its declaration, or use a struct for a derived interface", path, errors.Cause(cause).Error(), typescriptKeyword, "module")
}

// resolveKeyEnumeration marks a key's picker source on a resolved field.
func (t *typescriptGenerator) resolveKeyEnumeration(field *resourceField) {
	// A declared enumeration names the picker's source itself and is resolved
	// already (resolveFieldEnumerations); the schema's foreign key adds nothing.
	if field.HasDeclaredEnumeration() {
		return
	}
	if !field.IsForeignKey {
		return
	}
	// A key into an @enumerate table renders from the generated values: the set is
	// fixed at generation time, so the picker needs neither a request nor a List
	// grant, even when a struct also exposes the table as a read-only resource.
	if typeName, ok := t.enumerationOf(field.ReferencedResource); ok {
		if _, gone := t.outletExcludedTables[field.ReferencedResource]; !gone {
			field.IsEnumerated = true
			field.Enumeration = typeName
			field.EnumerationValues = t.enumValues[field.ReferencedResource]

			return
		}
	}
	// A picker writes the key of the row picked. A foreign key to another column of the
	// table (a code, a case number) holds that column's value, so it is typed in.
	if t.referencesOutsideKey(field) {
		return
	}
	if slices.Contains(t.routerResources, accesstypes.Resource(field.ReferencedResource)) {
		field.IsEnumerated = true
	}
}

// computedFieldsTypescriptType types a computed resource's fields from their walked
// wire types. Every field carries one: the walk ran at extraction and refused what it
// could not type, so a field without one is a construction error.
func computedFieldsTypescriptType(res *computedResource) error {
	for _, field := range res.Fields {
		if field.wire == nil {
			return errors.Newf("computed resource %s field %s: no wire type; the field was not walked", res.Name(), field.Name())
		}
		field.typescriptType = field.wire.TypescriptDisplayType()
	}

	return nil
}

// rpcFieldsTypescriptType types an RPC method's request fields from their walked wire
// types; see computedFieldsTypescriptType.
func rpcFieldsTypescriptType(method *rpcMethodInfo) error {
	for _, field := range method.Fields {
		if field.wire == nil {
			return errors.Newf("RPC method %s field %s: no wire type; the field was not walked", method.Name(), field.Name())
		}
		field.typescriptType = field.wire.TypescriptDisplayType()
	}

	return nil
}

// servesFeatureFlags reports whether the collection carries the library's flags
// resource: the run generated routes, so every session outlet serves FeatureFlags and
// SetFeature.
func (t *typescriptGenerator) servesFeatureFlags() bool {
	return t.rc != nil && t.rc.ResourceExists(resource.FeatureFlagsResource)
}

// featureNameOf is the flag a gate names, empty for no gate.
func featureNameOf(gate *featureGate) string {
	if gate == nil {
		return ""
	}

	return string(gate.Name)
}

// manualMethods returns the Execute registrations the collection carries without a
// parsed RPC struct behind them — @manualAddResource(Execute) declarations on
// hand-written handlers — so the Methods constants name every Execute-gated
// resource, not only the generated ones.
func (t *typescriptGenerator) manualMethods(methods []accesstypes.Resource) []accesstypes.Resource {
	manual := make([]accesstypes.Resource, 0, len(methods))
	for _, method := range methods {
		if slices.ContainsFunc(t.rpcMethods, func(m *rpcMethodInfo) bool { return m.Name() == string(method) }) {
			continue
		}
		manual = append(manual, method)
	}

	return manual
}

// generateAPIClient emits zz_gen_api.ts: the typed client surface over the generated
// API for the @impulseframework/resource runtime — the descriptor (routes, scopes, keys,
// operations), per-resource create/patch shapes and key tuples, and the Api type
// that places global handles on the client root and domain-scoped handles under
// domain(...).
func (t *typescriptGenerator) generateAPIClient() error {
	begin := time.Now()
	log.Println("Starting API client generation...")

	output, err := t.generateTemplateOutput("typescriptAPITemplate", typescriptAPITemplate, t.apiClientData())
	if err != nil {
		return errors.Wrap(err, "generateTemplateOutput()")
	}

	destinationFilePath := filepath.Join(t.typescriptDestination, generatedTypescriptFileName("api"))
	if err := t.output.writeGeneratedFile(destinationFilePath, output); err != nil {
		return errors.Wrap(err, "generatedOutput.writeGeneratedFile()")
	}

	log.Printf("Generated API client in %s: %s\n", time.Since(begin), destinationFilePath)

	return nil
}

// The client descriptor's operation names and sort directions.
const (
	opList   = "list"
	opRead   = "read"
	opCreate = "create"
	opPatch  = "patch"
	opRemove = "remove"
	// opPatchOrAdd and opAddOrSkip name the builders of the batch's patch-or-add and
	// add-or-skip operations in the client file.
	opPatchOrAdd = "patchOrAdd"
	opAddOrSkip  = "addOrSkip"

	sortAsc  = "asc"
	sortDesc = "desc"
)

// apiClientData assembles the client template's payload from the parsed resources,
// computed resources, and RPC methods on the target outlet.
func (t *typescriptGenerator) apiClientData() *tsAPIData {
	data := &tsAPIData{
		File:               t,
		GenPrefix:          genPrefix,
		DomainRouteSegment: t.domainRouteSegment,
		DomainRouteParam:   t.domainRouteParam,
		DomainWord:         t.domainWord,
		// A client is only generated for a session-serving outlet (validateOutlets),
		// and every session outlet serves the live routes.
		Live:           true,
		Features:       t.featureDeclarations,
		TenantCreation: t.tenantCreationClientData(),
	}

	outlet := t.targetOutlet()
	for _, res := range t.resources {
		if !res.OnOutlet(outlet) || res.RoutingDisabled() {
			continue
		}
		data.Resources = append(data.Resources, t.apiResource(res))
	}
	for _, res := range t.computedResources {
		if !res.OnOutlet(outlet) || res.RoutingDisabled() {
			continue
		}
		data.Resources = append(data.Resources, t.apiComputedResource(res))
	}
	for _, method := range t.rpcMethods {
		if !method.OnOutlet(outlet) || method.SuppressHandler {
			continue
		}
		apiMethod := &tsAPIMethod{
			Name:     method.Name(),
			Property: strcase.ToCamel(method.Name()),
			Route:    strcase.ToKebab(method.Name()),
			Scope:    method.PermissionScope,
			Answers:  method.Answers(),
			Statuses: method.Statuses,
			Feature:  featureNameOf(method.Feature),
		}
		if method.Upload != nil {
			apiMethod.UploadMaxBytes = method.Upload.MaxBytes
		}
		data.Methods = append(data.Methods, apiMethod)
	}
	// The library's flags resource and method, served on every session outlet of an
	// application that generates routes, carried exactly as the generated ones are.
	if t.servesFeatureFlags() {
		data.Resources = append(data.Resources, featureFlagsAPIResource())
		data.Methods = append(data.Methods, setFeatureAPIMethod())
	}
	// The methods the generator writes in the tenant's scope beside the tenant record's
	// declaration (the directory-only switch's, and the ones that say how a tenant
	// admits its directory's people), served where the outlet serves their record,
	// carried as a generated one is.
	for _, own := range t.tenantOwnClientData() {
		data.Methods = append(data.Methods, tenantOwnAPIMethod(own.Name))
	}
	// The generated management of the auths the outlet serves it for, named from the
	// resources and the methods gathered above.
	data.Identity = t.identityOn(data)
	// The token routes the outlet serves when its Auth issues tokens for the
	// application's machine outlets, carried for the token page and the device page.
	data.Tokens = t.tokensOn()

	for _, res := range data.Resources {
		if res.Consolidated {
			data.ConsolidatedRoute = t.ConsolidatedRoute
		}
		if res.AcrossTenants {
			data.HasAcrossTenants = true
		}
		data.noteScope(res.Scope)
	}
	for _, method := range data.Methods {
		data.noteScope(method.Scope)
	}

	return data
}

func (d *tsAPIData) noteScope(scope accesstypes.PermissionScope) {
	if scope == accesstypes.DomainPermissionScope {
		d.HasDomainScoped = true
		d.HasDomain = true
	} else {
		d.HasGlobal = true
	}
}

func (t *typescriptGenerator) apiResource(res *resourceInfo) *tsAPIResource {
	plural := t.pluralize(res.Name())
	out := &tsAPIResource{
		Name:         plural,
		Property:     strcase.ToCamel(plural),
		Route:        strcase.ToKebab(plural),
		Scope:        res.PermissionScope,
		Consolidated: res.IsConsolidated,
		PageDefault:  pageDefault(res.PageDefault),
		PageMax:      res.PageMax,
		Order:        apiOrder(res.DeclaredOrder),
		Files:        fileSegments(res.Files, res.ReadHandlerDisabled()),
		Feature:      featureNameOf(res.Feature),

		AcrossTenants:    res.ListsAcrossTenants,
		BelongsToAccount: res.AccountBinding != nil,
	}

	for _, field := range res.PrimaryKeys() {
		out.Keys = append(out.Keys, newTSAPIField(field, false))
	}

	if !res.ListHandlerDisabled() {
		out.Operations = append(out.Operations, opList)
	}
	if !res.ReadHandlerDisabled() {
		out.Operations = append(out.Operations, opRead)
	}
	// A virtual resource is a read-only view: the router registers no PATCH for it.
	if res.IsVirtual {
		return out
	}

	if !res.ClientCreateDisabled() {
		out.Operations = append(out.Operations, opCreate)
		out.HasCreate = true
		for _, field := range res.Fields {
			switch {
			case field.IsPrimaryKey:
				// A server-generated key is never supplied; any other key is.
				if !res.PrimaryKeyIsGeneratedUUID() {
					out.CreateFields = append(out.CreateFields, newTSAPIField(field, true))
				}
			case field.IsOutputOnly():
				// Server-owned: the wire cannot write it.
			default:
				out.CreateFields = append(out.CreateFields, newTSAPIField(field, field.IsRequired()))
			}
		}
	}
	if !res.UpdateHandlerDisabled() {
		out.Operations = append(out.Operations, opPatch)
		out.HasPatch = true
		for _, field := range res.Fields {
			if field.IsPrimaryKey || field.IsOutputOnly() || field.IsImmutable() {
				continue
			}
			out.PatchFields = append(out.PatchFields, newTSAPIField(field, false))
		}
	}
	if !res.DeleteHandlerDisabled() {
		out.Operations = append(out.Operations, opRemove)
	}
	if res.IsConsolidated && (out.HasCreate || out.HasPatch || !res.DeleteHandlerDisabled()) {
		out.Operations = append(out.Operations, "batch")
		// The two operations that decide from whether the row is there exist where the
		// client names the row: a server-made id names none that may or may not be
		// there. Update-or-create needs both a create and an update to turn into, and
		// one value that serves both (PatchOrAddRefusal).
		if !res.PrimaryKeyIsGeneratedUUID() && out.HasCreate {
			if out.HasPatch && res.PatchOrAddRefusal() == "" {
				out.Operations = append(out.Operations, opPatchOrAdd)
			}
			out.Operations = append(out.Operations, opAddOrSkip)
		}
	}

	return out
}

// newTSAPIField renders a resource field for a write shape of the client file. A
// nullable column takes an explicit null on the wire, which clears it, so its type says
// so; a key is never nullable, and a nullable boolean's value type carries its own null.
func newTSAPIField(field *resourceField, required bool) *tsAPIField {
	fieldType := field.TypescriptDataType()

	return &tsAPIField{
		Name:     strcase.ToCamel(field.Name()),
		Type:     fieldType,
		Required: required,
		Nullable: field.IsNullable && !field.IsPrimaryKey && fieldType != nullBooleanTSType,
		Import:   field.tsImport,
	}
}

// apiOrder renders a declared @order for the descriptor: the JSON name of each field
// and its direction, in the declared sequence; nil when nothing is declared.
func apiOrder(declared []resource.SortField) []*tsAPISort {
	if len(declared) == 0 {
		return nil
	}

	order := make([]*tsAPISort, 0, len(declared))
	for _, sf := range declared {
		direction := sortAsc
		if sf.Direction == resource.SortDescending {
			direction = sortDesc
		}
		order = append(order, &tsAPISort{Field: strcase.ToCamel(sf.Field), Direction: direction})
	}

	return order
}

// pageDefault resolves an undeclared default page to the generator-wide size, so
// the descriptor always states the page a limit-less request receives.
func pageDefault(declared uint64) uint64 {
	if declared == 0 {
		return resource.DefaultPageSize
	}

	return declared
}

func (t *typescriptGenerator) apiComputedResource(res *computedResource) *tsAPIResource {
	plural := t.pluralize(res.Name())
	out := &tsAPIResource{
		Name:        plural,
		Property:    strcase.ToCamel(plural),
		Route:       strcase.ToKebab(plural),
		Scope:       res.PermissionScope,
		PageDefault: pageDefault(res.PageDefault),
		PageMax:     res.PageMax,
		Order:       apiOrder(res.DeclaredOrder),
		Files:       fileSegments(res.Files, res.ReadHandlerDisabled()),
		Feature:     featureNameOf(res.Feature),
	}
	for _, field := range res.PrimaryKeys() {
		out.Keys = append(out.Keys, &tsAPIField{Name: strcase.ToCamel(field.Name()), Type: field.TypescriptDataType()})
	}
	if !res.SuppressListHandler {
		out.Operations = append(out.Operations, opList)
	}
	if !res.ReadHandlerDisabled() {
		out.Operations = append(out.Operations, opRead)
	}

	return out
}
