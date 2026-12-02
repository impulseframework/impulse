package generation

import (
	"bytes"
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ettle/strcase"
	"github.com/go-playground/errors/v5"
)

// generateMethodHandlers writes the handler of every method that serves one, and of every
// scheduled method.
func (r *resourceGenerator) generateMethodHandlers() error {
	if !r.hasRPC() {
		return nil
	}
	rpcMethods := make([]*rpcMethodInfo, 0, len(r.rpcMethods))
	for _, rpcMethod := range r.rpcMethods {
		if !rpcMethod.SuppressHandler {
			rpcMethods = append(rpcMethods, rpcMethod)
		}
	}
	if err := forEachGo(rpcMethods, r.generateRPCHandler); err != nil {
		return err
	}

	return forEachGo(r.scheduledMethods, r.generateScheduledHandler)
}

func (r *resourceGenerator) runHandlerGeneration() error {
	r.output.registerOutput(r.handler.Dir(), prefix)

	if err := r.generateResourceInterfaces(); err != nil {
		return errors.Wrap(err, "generateResourceInterfaces()")
	}

	if err := r.generateDomainGuard(); err != nil {
		return errors.Wrap(err, "generateDomainGuard()")
	}

	if err := r.generateTenantFiles(); err != nil {
		return err
	}

	if err := r.generateDecoders(); err != nil {
		return errors.Wrap(err, "generateDecoders()")
	}

	if err := r.generateAppContract(); err != nil {
		return errors.Wrap(err, "generateAppContract()")
	}

	if err := r.generatePermissions(); err != nil {
		return errors.Wrap(err, "generatePermissions()")
	}

	if err := r.generateLive(); err != nil {
		return errors.Wrap(err, "generateLive()")
	}
	if err := r.generateLiveDerivations(); err != nil {
		return errors.Wrap(err, "generateLiveDerivations()")
	}
	if err := r.generateNameViews(); err != nil {
		return errors.Wrap(err, "generateNameViews()")
	}
	if err := r.generateNamedRowSources(); err != nil {
		return errors.Wrap(err, "generateNamedRowSources()")
	}

	if err := r.generateFeatures(); err != nil {
		return errors.Wrap(err, "generateFeatures()")
	}
	if err := r.generateIdentityDelegates(); err != nil {
		return errors.Wrap(err, "generateIdentityDelegates()")
	}

	if err := forEachGo(r.resources, r.generateHandlers); err != nil {
		return err
	}

	if err := r.generateMethodHandlers(); err != nil {
		return err
	}

	if err := forEachGo(r.computedResources, r.generateComputedResourceHandler); err != nil {
		return err
	}

	consolidatedResources := r.consolidatedPatchResources()

	// One consolidated dispatcher per outlet with members: each outlet's bundle
	// carries exactly the consolidated resources attached to it.
	for _, outlet := range r.allOutlets() {
		var members []*resourceInfo
		for _, res := range consolidatedResources {
			if res.OnOutlet(outlet.name) {
				members = append(members, res)
			}
		}
		if len(members) == 0 {
			continue
		}
		if err := r.generateConsolidatedPatchHandler(outlet, members); err != nil {
			return errors.Wrap(err, "generateConsolidatedPatchHandler()")
		}
	}

	return nil
}

// generateTenantFiles emits the handler package's files of the tenant record, each where
// the program serves it: the roster, the create-your-tenant route, the tenant's own
// methods of its directory, and the read of its sign-in settings.
func (r *resourceGenerator) generateTenantFiles() error {
	steps := []struct {
		name string
		run  func() error
	}{
		{name: "generateTenants()", run: r.generateTenants},
		{name: "generateTenantCreation()", run: r.generateTenantCreation},
		{name: "generateDirectoryOnly()", run: r.generateDirectoryOnly},
		{name: "generateDirectoryRole()", run: r.generateDirectoryRole},
		{name: "generateDirectoryFactor()", run: r.generateDirectoryFactor},
		{name: "generateDirectoryTake()", run: r.generateDirectoryTake},
		{name: "generateTenantSignInSettings()", run: r.generateTenantSignInSettings},
	}
	for _, step := range steps {
		if err := step.run(); err != nil {
			return errors.Wrap(err, step.name)
		}
	}

	return nil
}

// consolidatedPatchResources returns the resources served by the consolidated patch
// handler. Domain-scoped resources participate with domain-embedded operation paths
// (/{segment}/{domain}/{resource}/...); the tenant record (@tenant), whose route name is
// the domain route segment, shares the dispatcher's descent case, branching on path
// depth: its single key (checked at capture) keeps its operations at depth 2 or less
// and the descents at depth 3 or more.
func (r *resourceGenerator) consolidatedPatchResources() []*resourceInfo {
	var consolidated []*resourceInfo
	for _, res := range r.resources {
		if !res.IsConsolidated {
			continue
		}
		consolidated = append(consolidated, res)
	}

	return consolidated
}

// generateDomainGuard emits the application's DomainGuard middleware whenever anything
// is domain-scoped — same gate as the router's Domain const, and the tenant record is
// then declared (resolveTenantRecord), so the roster the guard asks exists. Emission
// does not depend on routing suppression: an application that registers a
// domain-scoped handler manually wraps it in DomainGuard itself.
func (r *resourceGenerator) generateDomainGuard() error {
	if !r.hasDomainScoped() {
		return nil
	}

	begin := time.Now()
	destinationFilePath := filepath.Join(r.handler.Dir(), generatedGoFileName(domainGuardOutputName))

	if err := r.writeFormattedGoFile(destinationFilePath, "domainGuardTemplate", domainGuardTemplate, &domainGuardData{
		Source:              r.resource.Dir(),
		Package:             r.handler.Package(),
		LocalPackageImports: r.localPackageImports(),
		ApplicationName:     r.applicationName,
		ReceiverName:        r.receiverName,
		Word:                strings.ToLower(r.domainWord.One),
		ConcealedDomains:    r.concealedDomains,
	}); err != nil {
		return errors.Wrap(err, "writeFormattedGoFile()")
	}
	log.Printf("Generated domain guard file in %s: %s", time.Since(begin), destinationFilePath)

	return nil
}

// handlerFeatures reports which application methods the generated handlers draw on,
// scanning the same suppression-aware gates the handler generators emit under. It is
// the shared basis for the generated decoder constructors and the app contract.
type handlerFeatures struct {
	hasQuery    bool
	hasPatch    bool
	hasRPC      bool
	hasComputed bool
	// hasTargetedRPC reports a non-suppressed @target-bearing method: its
	// handler decodes through the targeted constructor, which carries a
	// conditional Execute decision to the frame instead of refusing it.
	hasTargetedRPC bool
	// hasFileDecoder and hasComputedFileDecoder report routed @file declarations on
	// table or view resources and on computed resources whose read route is served:
	// each emits its decoder constructor.
	hasFileDecoder         bool
	hasComputedFileDecoder bool
	// rpcPackage qualifies the generated Method union; set iff hasRPC.
	rpcPackage string
}

func (r *resourceGenerator) handlerFeatures(home *handlerHome) handlerFeatures {
	var f handlerFeatures
	for _, res := range r.resourcesOf(home) {
		for _, ht := range resourceEndpoints(res) {
			switch ht {
			case ListHandler, ReadHandler:
				f.hasQuery = true
			case PatchHandler:
				f.hasPatch = true
			default: // resourceEndpoints returns concrete handler types only.
			}
		}
		if hasConsolidatedHandler(res) {
			f.hasPatch = true
		}
		if !res.RoutingDisabled() && !res.ReadHandlerDisabled() && len(res.Files) > 0 {
			f.hasFileDecoder = true
		}
	}
	for _, res := range r.computedOf(home) {
		if !res.ReadHandlerDisabled() || !res.SuppressListHandler {
			f.hasComputed = true
		}
		if !res.RoutingDisabled() && !res.ReadHandlerDisabled() && len(res.Files) > 0 {
			f.hasComputedFileDecoder = true
		}
	}
	for _, rpcMethod := range r.methodsOf(home) {
		if !rpcMethod.SuppressHandler {
			f.hasRPC = true
			f.rpcPackage = home.rpc.Package()
			if rpcMethod.Target != nil {
				f.hasTargetedRPC = true
			}
		}
	}

	return f
}

// generateDecoders emits the decoder constructors generated handlers call: shims over
// the resource library's Must* constructors, constrained to the generated closed
// unions (Resourcer, Method). Each constructor is emitted only when a generated
// handler calls it.
func (r *resourceGenerator) generateDecoders() error {
	for _, home := range r.homes() {
		if err := r.generateHomeDecoders(home); err != nil {
			return err
		}
	}

	return nil
}

// generateHomeDecoders writes one home's decoder constructors: the application's, or an
// instance's over its own unions and its Handlers type.
func (r *resourceGenerator) generateHomeDecoders(home *handlerHome) error {
	f := r.handlerFeatures(home)
	if !f.hasQuery && !f.hasComputed && !f.hasPatch && !f.hasRPC && !f.hasFileDecoder && !f.hasComputedFileDecoder {
		return nil
	}

	begin := time.Now()
	destinationFilePath := filepath.Join(home.dir.Dir(), generatedGoFileName(decodersOutputName))

	if err := r.writeFormattedGoFile(destinationFilePath, "decodersTemplate", decodersTemplate, &decodersFileData{
		Source:                  home.resources.Dir(),
		Package:                 home.dir.Package(),
		LocalPackageImports:     r.localPackageImports(),
		ApplicationName:         home.applicationName,
		ReceiverName:            home.receiverName,
		RPCPackage:              f.rpcPackage,
		RouterPackage:           r.router.Package(),
		NameViews:               r.nameViewsOf(home),
		NamedRowSources:         namedRowSourcesCall(home),
		HasQueryDecoder:         f.hasQuery,
		HasComputedQueryDecoder: f.hasComputed,
		HasPatchDecoder:         f.hasPatch,
		HasRPCDecoder:           f.hasRPC,
		HasCollection:           r.genRoutes,
		HasTargetedRPCDecoder:   f.hasTargetedRPC,
		HasFileDecoder:          f.hasFileDecoder,
		HasComputedFileDecoder:  f.hasComputedFileDecoder,
	}); err != nil {
		return errors.Wrap(err, "writeFormattedGoFile()")
	}
	log.Printf("Generated decoders file in %s: %s", time.Since(begin), destinationFilePath)

	return nil
}

// generateAppContract emits the compile-time assertions for the methods the generated
// code draws from the application type: interfaces where the generator knows the
// signature, method expressions for RPCClient and ComputedClient, whose return types
// are application-owned. Each feature's block is emitted only while that feature
// generates a caller, so dropping a feature leaves the methods it drew on visibly
// unasserted on the next regeneration.
func (r *resourceGenerator) generateAppContract() error {
	f := r.handlerFeatures(r.homeOf(nil))

	begin := time.Now()
	destinationFilePath := filepath.Join(r.handler.Dir(), generatedGoFileName(appContractOutputName))

	if err := r.writeFormattedGoFile(destinationFilePath, "appContractTemplate", appContractTemplate, &appContractData{
		Source:              r.resource.Dir(),
		Package:             r.handler.Package(),
		LocalPackageImports: r.localPackageImports(),
		ApplicationName:     r.applicationName,
		HasValidator:        f.hasPatch || f.hasRPC,
		HasDomainScoped:     r.hasDomainScoped(),
		HasRPC:              f.hasRPC,
		HasComputed:         f.hasComputed,
		ConcealedDomains:    r.concealedDomains,
	}); err != nil {
		return errors.Wrap(err, "writeFormattedGoFile()")
	}
	log.Printf("Generated app contract file in %s: %s", time.Since(begin), destinationFilePath)

	return nil
}

// generatePermissions emits the application's PermissionDigest and UserDomains
// handlers — delegations to the library-owned handlers — on every application with a
// session-serving outlet, wiring nothing. Under a generated route table whose outlets
// all carry bearer tokens the file is not written: no route would serve them.
func (r *resourceGenerator) generatePermissions() error {
	if !r.anyOutletServesSessions() {
		log.Printf("No outlet serves sessions: no permissions file")

		return nil
	}
	begin := time.Now()
	destinationFilePath := filepath.Join(r.handler.Dir(), generatedGoFileName(permissionsOutputName))

	if err := r.writeFormattedGoFile(destinationFilePath, "permissionsTemplate", permissionsTemplate, &permissionsData{
		Source:                 r.resource.Dir(),
		Package:                r.handler.Package(),
		ApplicationName:        r.applicationName,
		ReceiverName:           r.receiverName,
		RoutePrefix:            r.routePrefix,
		DefaultServesSessions:  r.allOutlets()[0].servesSessions,
		HasExtraSessionOutlets: slices.ContainsFunc(r.extraOutlets, func(outlet routerOutlet) bool { return outlet.servesSessions }),
		LocalPackageImports:    r.localPackageImports(),
		ResourcePackage:        r.resource.Package(),
		RouterPackage:          r.router.Package(),
		TenantNames:            r.namesTenants(),
		DirectoryNamers:        r.closedTenantNamers(),
		ListsAcrossTenants:     r.listsAcrossTenants(),
	}); err != nil {
		return errors.Wrap(err, "writeFormattedGoFile()")
	}
	log.Printf("Generated permissions file in %s: %s", time.Since(begin), destinationFilePath)

	return nil
}

// generateLive emits the application's live route handlers — LiveRenew,
// LiveUnsubscribe and LiveToken — as delegations to the library-owned handlers over
// the application's LiveService, on every application with a session-serving outlet,
// wiring only the service. Under a generated route table whose outlets all carry
// bearer tokens the file is not written: no route would serve them.
func (r *resourceGenerator) generateLive() error {
	if !r.anyOutletServesSessions() {
		log.Printf("No outlet serves sessions: no live file")

		return nil
	}
	begin := time.Now()
	destinationFilePath := filepath.Join(r.handler.Dir(), generatedGoFileName(liveOutputName))

	extraSessionOutlets := slices.ContainsFunc(r.extraOutlets, func(outlet routerOutlet) bool {
		return outlet.servesSessions
	})
	if err := r.writeFormattedGoFile(destinationFilePath, "liveTemplate", liveTemplate, &permissionsData{
		Source:                 r.resource.Dir(),
		Package:                r.handler.Package(),
		ApplicationName:        r.applicationName,
		ReceiverName:           r.receiverName,
		RoutePrefix:            r.routePrefix,
		DefaultServesSessions:  r.allOutlets()[0].servesSessions,
		HasExtraSessionOutlets: extraSessionOutlets,
		LocalPackageImports:    r.localPackageImports(),
		RouterPackage:          r.router.Package(),
		ListsAcrossTenants:     r.listsAcrossTenants(),
	}); err != nil {
		return errors.Wrap(err, "writeFormattedGoFile()")
	}
	log.Printf("Generated live file in %s: %s", time.Since(begin), destinationFilePath)

	return nil
}

// generateLiveDerivations writes the live derivations next to the resources, one file
// per package holding published virtual or computed resources with that package's
// LiveDerivations, one per auth whose generated management declares published resources
// of its own (a tenant's lists, the lists of how a person signs in), in the auth's
// handlers package, and the handler package's assembly of them, liveDerivations, which
// the generated handlers hand to every publish, an auth's management's included. A
// package with no published resource gets no file, and the stale sweep removes one an
// earlier run wrote: the computed package joins the sweep here, by header, since nothing
// else writes into it.
func (r *resourceGenerator) generateLiveDerivations() error {
	begin := time.Now()
	if r.computed != "" {
		r.output.registerOutput(r.computed.Dir(), headerComment)
	}
	packages, err := r.liveDerivationsByPackage()
	if err != nil {
		return err
	}
	fileName := generatedGoFileName(liveDerivationsOutputName)
	values := make([]string, 0, len(packages))
	authRecords := false
	for _, pkg := range packages {
		destinationFilePath := filepath.Join(pkg.dir.Dir(), fileName)
		data := &liveDerivationsPackageData{
			Source:             r.resource.Dir(),
			Package:            pkg.dir.Package(),
			ResourcesQualifier: packageQualifier(pkg.dir, r.resource),
			Resources:          pkg.Resources,
		}
		if pkg.instance != nil {
			authRecords = true
			data.Source = fmt.Sprintf("Auth(%q)", pkg.instance.importPath)
			data.Auth = pkg.instance.auth
			data.TypesQualifier = packageQualifier(pkg.dir, pkg.instance.resources)
		}
		if err := r.writeFormattedGoFile(destinationFilePath, "liveDerivationsPackageTemplate", liveDerivationsPackageTemplate, data); err != nil {
			return errors.Wrap(err, "writeFormattedGoFile()")
		}
		log.Printf("Generated live derivations file in %s: %s", time.Since(begin), destinationFilePath)
		values = append(values, packageQualifier(r.handler, pkg.dir)+liveDerivationsValueName)
	}
	destinationFilePath := filepath.Join(r.handler.Dir(), fileName)
	if err := r.writeFormattedGoFile(destinationFilePath, "liveDerivationsTemplate", liveDerivationsTemplate, &liveDerivationsAssemblyData{
		Source:      r.resource.Dir(),
		Package:     r.handler.Package(),
		Values:      values,
		AuthRecords: authRecords,
		Unpublished: r.unpublishedTables(),
	}); err != nil {
		return errors.Wrap(err, "writeFormattedGoFile()")
	}
	log.Printf("Generated live derivations assembly in %s: %s", time.Since(begin), destinationFilePath)

	// An instance's handlers package gets no assembly of its own: its handlers publish
	// with the application's, handed to them where the application constructs them
	// (identityDelegatesTemplate), so a view of the application's that reads the auth's
	// tables is told of a change the auth's management commits. What the package may
	// hold is the record of the instance's own published resources (a tenant's lists,
	// the lists of how a person signs in), one of the values the application's assembly
	// merges.
	return nil
}

// generateNameViews writes the name views: one file per package holding views that
// declare what their rows are known by (@name) with that package's NameViews, the
// application's virtual resources package and the handlers package of each auth whose
// generated management declares such views, and the handler package's merge of them,
// nameViews, which the application's generated query decoders are handed. A package
// with no such view gets no file, and the stale sweep removes one an earlier run wrote.
func (r *resourceGenerator) generateNameViews() error {
	begin := time.Now()
	fileName := generatedGoFileName(nameViewsOutputName)
	packages := r.nameViewsByPackage()
	values := make([]string, 0, len(packages))
	for _, pkg := range packages {
		destinationFilePath := filepath.Join(pkg.dir.Dir(), fileName)
		data := &nameViewsPackageData{Source: r.resource.Dir(), Package: pkg.dir.Package(), Views: pkg.Views}
		if pkg.instance != nil {
			data.Source = fmt.Sprintf("Auth(%q)", pkg.instance.importPath)
		}
		if err := r.writeFormattedGoFile(destinationFilePath, "nameViewsPackageTemplate", nameViewsPackageTemplate, data); err != nil {
			return errors.Wrap(err, "writeFormattedGoFile()")
		}
		log.Printf("Generated name views file in %s: %s", time.Since(begin), destinationFilePath)
		values = append(values, packageQualifier(r.handler, pkg.dir)+nameViewsValueName)
	}
	destinationFilePath := filepath.Join(r.handler.Dir(), fileName)
	if err := r.writeFormattedGoFile(destinationFilePath, "nameViewsTemplate", nameViewsTemplate, &nameViewsAssemblyData{
		Source:  r.resource.Dir(),
		Package: r.handler.Package(),
		Values:  values,
	}); err != nil {
		return errors.Wrap(err, "writeFormattedGoFile()")
	}
	log.Printf("Generated name views assembly in %s: %s", time.Since(begin), destinationFilePath)

	return nil
}

// anyOutletServesSessions reports whether an outlet serves sessions, which the
// generated PermissionDigest, UserDomains and live handlers exist for. Without a
// generated route table the default outlet counts as serving them: the application's
// own router mounts the handlers where it will.
func (r *resourceGenerator) anyOutletServesSessions() bool {
	return slices.ContainsFunc(r.allOutlets(), func(outlet *routerOutlet) bool { return outlet.servesSessions })
}

func (r *resourceGenerator) generateHandlers(res *resourceInfo) error {
	handlerTypes := resourceEndpoints(res)

	handlerData := make([][]byte, 0, len(handlerTypes)+len(res.Files)+2)
	for _, handlerTyp := range handlerTypes {
		data, err := r.handlerContent(handlerTyp, res)
		if err != nil {
			return errors.Wrap(err, "handlerContent()")
		}

		handlerData = append(handlerData, data)
	}
	// The list across tenants is the list asked without the tenant's segment, so its
	// handler follows the resource's own.
	if res.ListsAcrossTenants {
		data, err := r.acrossTenantsHandlerContent(res)
		if err != nil {
			return errors.Wrap(err, "acrossTenantsHandlerContent()")
		}

		handlerData = append(handlerData, data)
	}
	// A record's change history hangs under the read route, so its handler follows the
	// resource's own.
	if servesChangeHistory(res) {
		data, err := r.changeHistoryHandlerContent(res)
		if err != nil {
			return errors.Wrap(err, "changeHistoryHandlerContent()")
		}

		handlerData = append(handlerData, data)
	}
	// The @file routes hang under the read route, so their handlers live in the same
	// file as the resource's; a resource whose routing is off, or whose read is
	// suppressed, generates none: its @file columns then only name the keys the
	// release and the orphaned-file cleanup read.
	if !res.RoutingDisabled() && !res.ReadHandlerDisabled() {
		for _, file := range res.Files {
			data, err := r.fileHandlerContent(res, file)
			if err != nil {
				return errors.Wrap(err, "fileHandlerContent()")
			}

			handlerData = append(handlerData, data)
		}
	}

	if len(handlerData) > 0 {
		begin := time.Now()
		home := r.homeOf(res.identity)
		fileName := generatedGoFileName(fileStem(r.pluralize(res.Name())))
		destinationFilePath := filepath.Join(home.dir.Dir(), fileName)

		if err := r.writeFormattedGoFile(destinationFilePath, "handlers", handlerHeaderTemplate, &handlersFileData{
			Source:              home.resources.Dir(),
			LocalPackageImports: r.localPackageImports(),
			Handlers:            string(bytes.Join(handlerData, []byte("\n\n"))),
			Package:             home.dir.Package(),
			resource:            res,
		}); err != nil {
			return errors.Wrap(err, "writeFormattedGoFile()")
		}
		log.Printf("Generated handler file in %s: %s", time.Since(begin), destinationFilePath)
	}

	return nil
}

func (r *resourceGenerator) generateConsolidatedPatchHandler(outlet *routerOutlet, resources []*resourceInfo) error {
	begin := time.Now()
	outputName := consolidatedHandlerOutputName
	if outlet.name != defaultOutletName {
		outputName += "_" + strcase.ToSnake(outlet.name)
	}
	fileName := generatedGoFileName(outputName)
	destinationFilePath := filepath.Join(r.handler.Dir(), fileName)

	domainPatternPrefix := fmt.Sprintf("/%s/{%s}", r.domainRouteSegment, r.domainRouteParam)
	var globalCases, domainCases []consolidatedCaseData
	var segmentCase *consolidatedCaseData
	for _, res := range resources {
		c := consolidatedCaseData{
			resourceInfo:             res,
			ResourcePackage:          r.resource.Package(),
			ReceiverName:             r.receiverName,
			KindsFrom:                r.tenantKindSources(res),
			RecordKinds:              r.recordKindsHanding(res),
			RequiresDisabled:         r.tenantDisabledRequirement(res),
			DirectoryRemovalRecorder: r.directoryRemovalRecorder(res),
		}
		switch {
		case res.IsDomainScoped():
			c.DomainPatternPrefix = domainPatternPrefix
			domainCases = append(domainCases, c)
		case res.IsTenant:
			// The tenant record shares the descent case's name, so its case branches
			// on path depth (one key, checked at capture, keeps its operations at
			// depth 2 or less and the descents at depth 3 or more).
			segmentCase = &c
		default:
			globalCases = append(globalCases, c)
		}
	}
	if segmentCase != nil && len(domainCases) == 0 {
		// Without domain-scoped consolidated resources there is no descent case to
		// share; the segment-named resource dispatches like any other global case.
		globalCases = append(globalCases, *segmentCase)
		segmentCase = nil
	}

	if err := r.writeFormattedGoFile(destinationFilePath, "consolidatedPatchHandler", consolidatedPatchTemplate, &consolidatedPatchData{
		Source:              r.resource.Dir(),
		LocalPackageImports: r.localPackageImports(),
		Resources:           resources,
		GlobalCases:         globalCases,
		DomainCases:         domainCases,
		SegmentCase:         segmentCase,
		HasTenant:           slices.ContainsFunc(resources, func(res *resourceInfo) bool { return res.SignalsTenants() }),
		TakesRowsUnder:      slices.ContainsFunc(resources, func(res *resourceInfo) bool { return res.TakesRowsUnder() }),
		DomainRouteSegment:  r.domainRouteSegment,
		DomainPatternPrefix: domainPatternPrefix,
		Package:             r.handler.Package(),
		ResourcePackage:     r.resource.Package(),
		ApplicationName:     r.applicationName,
		ReceiverName:        r.receiverName,
		HandlerName:         fmt.Sprintf("Patch%sResources", outlet.suffix()),
		ConcealedDomains:    r.concealedDomains,
	}); err != nil {
		return errors.Wrap(err, "writeFormattedGoFile()")
	}

	log.Printf("Generated consolidated handler file in %s: %s", time.Since(begin), destinationFilePath)

	return nil
}

func (r *resourceGenerator) handlerContent(handler HandlerType, res *resourceInfo) ([]byte, error) {
	home := r.homeOf(res.identity)
	output, err := r.generateTemplateOutput("handler", handler.template(), handlerContentData{
		ResourcePackage:          home.resources.Package(),
		Resource:                 res,
		VirtualResourcesPackage:  home.views.Package(),
		ApplicationName:          home.applicationName,
		ReceiverName:             home.receiverName,
		KindsFrom:                r.tenantKindSources(res),
		RecordKinds:              r.recordKindsHanding(res),
		RequiresDisabled:         r.tenantDisabledRequirement(res),
		Home:                     home,
		DirectoryRemovalRecorder: r.directoryRemovalRecorder(res),
	})
	if err != nil {
		return nil, errors.Wrap(err, "generateTemplateOutput()")
	}

	return output, nil
}

// fileHandlerContent renders one @file route's handler for a table or view resource.
func (r *resourceGenerator) fileHandlerContent(res *resourceInfo, file *fileRoute) ([]byte, error) {
	output, err := r.generateTemplateOutput("fileHandler", fileHandlerTemplate, fileHandlerData{
		handlerContentData: handlerContentData{
			ResourcePackage:         r.resource.Package(),
			Resource:                res,
			VirtualResourcesPackage: r.virtual.Package(),
			ApplicationName:         r.applicationName,
			ReceiverName:            r.receiverName,
		},
		File: file,
	})
	if err != nil {
		return nil, errors.Wrap(err, "generateTemplateOutput()")
	}

	return output, nil
}

func (c *client) handlerName(structName string, handlerType HandlerType) string {
	var functionName string
	switch handlerType {
	case ListHandler:
		functionName = c.pluralize(structName)
	case ReadHandler:
		functionName = structName
	case PatchHandler:
		functionName = "Patch" + c.pluralize(structName)
	default:
		panic(fmt.Sprintf("unexpected HandlerType: %q", handlerType))
	}

	return functionName
}
