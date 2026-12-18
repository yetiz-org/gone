package goai

import (
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// BuildOptions tunes Build behaviour.
type BuildOptions struct {
	Title          string
	Description    string
	Version        string
	TermsOfService string
	Contact        *Contact
	License        *License
	Servers        []Server
	Tags           []Tag
	GlobalSecurity []map[string][]string
	// ExternalDocs populates the top-level Document.ExternalDocs.
	ExternalDocs *ExternalDocumentation
	// Classifier returns the set of profile names a candidate belongs to
	// when the candidate did not declare any via ProfileScope. nil means
	// "use BuiltinClassify".
	Classifier func(c OperationCandidate) []string
	// TagSecurityClassifier supplies missing tags and per-acceptance security
	// metadata. Active requirements combine with Spec security; method-aware
	// exemptions suppress only their own fallback. nil uses DefaultClassifier.
	TagSecurityClassifier *Classifier
	// SuppressEmptySchemas, when true, omits the application/json content
	// block on responses where the registered response type is nil. This
	// produces tighter yaml for operations without registered response types.
	SuppressEmptySchemas bool
	// OperationDocExtractor, when non-nil, is consulted as a fallback
	// source for operation-level OpenAPI metadata. Explicit Spec values,
	// route-derived parameters, generated schemas, and acceptance-derived
	// security always win; docstring content fills gaps.
	//
	// Use DefaultOperationDocExtractor() to enable the built-in AST-based
	// implementation. nil disables the fallback.
	OperationDocExtractor OperationDocExtractor
}

// Build assembles a single OpenAPI Document from candidates that match the
// supplied profile. profile may be nil, in which case all candidates pass.
// Provider, docstring, and schema-name callbacks run during preparation;
// assembly uses those prepared values only.
func Build(candidates []OperationCandidate, profile *Profile, opts BuildOptions) (doc *Document) {
	return _AssembleDocument(_PrepareOperationCandidates(candidates, profile, opts), profile, opts)
}

func _AssembleDocument(prepared _PreparedSet, profile *Profile, opts BuildOptions) (doc *Document) {
	if opts.Title == "" {
		opts.Title = "API"
	}

	if opts.Version == "" {
		opts.Version = "0.0.0"
	}

	doc = &Document{
		OpenAPI: "3.0.3",
		Info: Info{
			Title:          opts.Title,
			Description:    opts.Description,
			TermsOfService: opts.TermsOfService,
			Contact:        opts.Contact,
			License:        opts.License,
			Version:        opts.Version,
		},
		Servers:      opts.Servers,
		Tags:         opts.Tags,
		Paths:        map[string]*PathItem{},
		Components:   NewComponents(),
		Security:     opts.GlobalSecurity,
		ExternalDocs: opts.ExternalDocs,
	}

	schemaBld := newSchemaBuilder(doc.Components)
	schemaBld.resolvedSchemaNames = prepared.SchemaNames
	schemaBld.freezeSchemaNames = true
	if prepared.EnumValues != nil {
		schemaBld.enumValues = maps.Clone(prepared.EnumValues)
	}

	failed := map[string]bool{}
	for _, preparedOp := range prepared.Operations {
		ec := preparedOp.Candidate
		if profile != nil && !profile.matches(ec.Path, preparedOp.PackagePath, ec.Profiles, preparedOp.ResolvedProfiles, preparedOp.Tags) {
			continue
		}

		ensurePathItem(doc, ec.Path)
		op := buildOperation(preparedOp, schemaBld, opts.SuppressEmptySchemas)
		doc.Paths[ec.Path].SetOperation(ec.Method, op)
		if preparedOp.OperationDoc != nil {
			doc._Errors = _AppendUniqueErrorsSeen(doc._Errors, failed, preparedOp.OperationDoc._Errors...)
		}
	}

	doc._Errors = _AppendUniqueErrorsSeen(doc._Errors, failed, schemaBld.errs...)
	doc._Warnings = slices.Clone(prepared._Warnings)
	normalizeDocumentSchemas(doc)

	return doc
}

type operationDocCacheKey struct {
	handlerType reflect.Type
	handlerPtr  uintptr
	methodName  string
}

type operationDocCacheEntry struct {
	doc *OperationDoc
	ok  bool
}

func cachedOperationDocExtractor(extractor OperationDocExtractor) OperationDocExtractor {
	if extractor == nil {
		return nil
	}

	cache := map[operationDocCacheKey]operationDocCacheEntry{}
	return func(handler any, methodName string) (*OperationDoc, bool) {
		key := operationDocCacheKey{
			handlerType: reflect.TypeOf(handler),
			handlerPtr:  operationDocHandlerPointer(handler),
			methodName:  methodName,
		}
		if entry, ok := cache[key]; ok {
			return entry.doc, entry.ok
		}

		doc, ok := extractor(handler, methodName)
		cache[key] = operationDocCacheEntry{doc: doc, ok: ok}

		return doc, ok
	}
}

func operationDocHandlerPointer(handler any) uintptr {
	if handler == nil {
		return 0
	}

	v := reflect.ValueOf(handler)
	switch v.Kind() {
	case reflect.Chan, reflect.Func, reflect.Map, reflect.Pointer, reflect.Slice, reflect.UnsafePointer:
		if v.IsNil() {
			return 0
		}

		return v.Pointer()
	default:
		return 0
	}
}

// ensurePathItem inserts an empty PathItem under the given path if missing.
func ensurePathItem(doc *Document, path string) {
	if _, ok := doc.Paths[path]; !ok {
		doc.Paths[path] = &PathItem{}
	}
}

// buildOperation assembles a single Operation from prepared metadata.
// It must not invoke Handler, Acceptance, SpecProvider, docstring, or
// SchemaNameProvider callbacks.
func buildOperation(p _PreparedOperation, schemaBld *schemaBuilder, suppressEmpty bool) (op *Operation) {
	c := _CandidateWithPathTemplateParams(p.Candidate)
	spec := p.Spec
	op = &Operation{
		OperationID: p.SynthesizedOperationID,
	}

	if id := spec.OperationID(); id != "" {
		op.OperationID = id
	}

	op.Summary = spec.Summary()
	op.Description = spec.Description()
	op.Tags = append([]string(nil), p.Tags...)
	if len(op.Tags) == 0 {
		op.Tags = _DeduplicateStrings(spec.Tags())
	}

	op.Deprecated = spec.Deprecated()
	op.ExternalDocs = spec.ExternalDocs()
	op.Callbacks = spec.Callbacks()
	op.Servers = spec.OperationServers()

	operationDoc := p.OperationDoc
	operationDocOp := p.OperationDocOp
	operationDocMatches := p.OperationDocMatches

	// Path parameters
	for _, param := range c.PathParams {
		op.Parameters = append(op.Parameters, paramFromPathParam(param, "path"))
	}

	// Extra parameters from spec
	for _, extra := range spec.ExtraParams() {
		in := extra.In
		if in == "" {
			in = "path"
		}

		if in == "path" {
			if _, ok := _PathParamNamesForCandidate(c)[extra.Name]; !ok {
				continue
			}
		}

		op.Parameters = append(op.Parameters, paramFromPathParam(extra, in))
	}

	// Request body
	if p.HasRegistryEntry && p.ReqType != nil {
		schema := schemaBld.build(p.ReqType)
		if schema != nil {
			mediaType := spec.RequestMediaType()
			if mediaType == "" {
				mediaType = "application/json"
			}

			mt := &MediaType{Schema: schema}
			if ex, ok := spec.Examples()[mediaType]; ok {
				mt.Example = ex
			}

			if bucket, ok := spec.MultiExamples()[mediaType]; ok && len(bucket) > 0 {
				mt.Examples = bucket
			}

			op.RequestBody = &RequestBody{
				Description: spec.RequestDescription(),
				Required:    true,
				Content:     map[string]*MediaType{mediaType: mt},
			}
		}
	}

	// Responses
	op.Responses = map[string]*Response{}

	successCode := successStatus(c.Method)
	successDescription := spec.SuccessDescription()
	if successDescription == "" {
		successDescription = _DefaultSuccessDescription(c.Method)
	}

	successResp := &Response{Description: successDescription}
	needsDefaultSuccessContent := !suppressEmpty
	if p.HasRegistryEntry && p.RespType != nil {
		needsDefaultSuccessContent = false
		schema := schemaBld.build(p.RespType)
		if schema != nil {
			successResp.Content = map[string]*MediaType{"application/json": {Schema: schema}}
		}
	}

	op.Responses[successCode] = successResp

	// Apply per-status responses declared via WithResponse. When the
	// status matches the operation's success code, the spec entry
	// merges into the already-built successResp so any registered
	// response Go-type is preserved alongside the spec-supplied
	// description / examples / headers. Other status codes are emitted
	// as fresh Response values.
	for status, rs := range spec.Responses() {
		if rs == nil {
			continue
		}

		_ApplyResponseSpec(op, status, rs, schemaBld)
	}

	op.Security = p._SecurityRequirements()

	// Headers from Spec.ExtraHeaders must exist before doc fallback so
	// doc parameters and response headers can only fill missing names.
	_ApplySpecExtraHeaders(op, successResp, spec)

	if operationDocMatches {
		_MergeOperationDocSchemasForCandidate(schemaBld, operationDoc, operationDocOp, c)
		_MergeOperationDocFallback(op, operationDocOp, spec, c)
		_RemoveDefaultSuccessResponseWhenDocDeclaresAlternateSuccess(op, operationDocOp, spec, c.Method)
	}

	if needsDefaultSuccessContent && len(successResp.Content) == 0 {
		successResp.Content = map[string]*MediaType{
			"application/json": {Schema: &Schema{Type: "object"}},
		}
	}

	return op
}

func _RemoveDefaultSuccessResponseWhenDocDeclaresAlternateSuccess(op *Operation, docOp *Operation, spec Spec, method string) {
	if op == nil || docOp == nil || len(docOp.Responses) == 0 {
		return
	}

	defaultStatus := successStatus(method)
	if docOp.Responses[defaultStatus] != nil || !_OperationDocHasAlternateSuccessResponse(docOp.Responses, defaultStatus) {
		return
	}

	resp := op.Responses[defaultStatus]
	if resp == nil || !_IsDefaultResponseDescription(defaultStatus, resp.Description) || len(resp.Headers) > 0 {
		return
	}

	if _SpecHasResponseDescription(spec, defaultStatus, method) {
		return
	}
	if rs := spec.Responses()[defaultStatus]; rs != nil {
		return
	}

	delete(op.Responses, defaultStatus)
}

func _OperationDocHasAlternateSuccessResponse(responses map[string]*Response, defaultStatus string) bool {
	for status := range responses {
		if status == defaultStatus {
			continue
		}

		if len(status) == 3 && status[0] == '2' {
			return true
		}
	}

	return false
}

// perMethodSpec dispatches to the matching per-Go-method SpecProvider
// implementation. handlerMethod is the Go method name reported by the
// walker (Index/Get/Head/Create/Post/Patch/Put/Delete/Options/Trace). Returns
// (spec, true) when the handler implements the corresponding interface;
// otherwise (Spec{}, false).
func perMethodSpec(handler any, handlerMethod string) (Spec, bool) {
	switch handlerMethod {
	case "Index":
		if d, ok := handler.(IndexSpecProvider); ok {
			return d.GOAIIndexSpec(), true
		}
	case "Get":
		if d, ok := handler.(GetSpecProvider); ok {
			return d.GOAIGetSpec(), true
		}
	case "Head":
		if d, ok := handler.(HeadSpecProvider); ok {
			return d.GOAIHeadSpec(), true
		}
	case "Create":
		if d, ok := handler.(CreateSpecProvider); ok {
			return d.GOAICreateSpec(), true
		}
	case "Post":
		if d, ok := handler.(PostSpecProvider); ok {
			return d.GOAIPostSpec(), true
		}
	case "Patch":
		if d, ok := handler.(PatchSpecProvider); ok {
			return d.GOAIPatchSpec(), true
		}
	case "Put":
		if d, ok := handler.(PutSpecProvider); ok {
			return d.GOAIPutSpec(), true
		}
	case "Delete":
		if d, ok := handler.(DeleteSpecProvider); ok {
			return d.GOAIDeleteSpec(), true
		}
	case "Options":
		if d, ok := handler.(OptionsSpecProvider); ok {
			return d.GOAIOptionsSpec(), true
		}
	case "Trace":
		if d, ok := handler.(TraceSpecProvider); ok {
			return d.GOAITraceSpec(), true
		}
	}

	return Spec{}, false
}

// synthesiseOperationID returns a stable operation id based on the handler
// type, the Go method name (Index/Get/Post/...), and the HTTP method. Using
// HandlerMethod keeps Index and Get distinct on collection-style handlers
// even though both surface as HTTP GET.
func synthesiseOperationID(c OperationCandidate) string {
	if c.Handler == nil {
		return ""
	}

	t := reflect.TypeOf(c.Handler)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}

	pkg := t.PkgPath()
	last := pkg
	if idx := strings.LastIndex(pkg, "/"); idx >= 0 {
		last = pkg[idx+1:]
	}

	suffix := c.HandlerMethod
	if suffix == "" {
		suffix = titleCase(strings.ToLower(c.Method))
	}

	return fmt.Sprintf("%s%s%s", last, t.Name(), suffix)
}

// paramFromPathParam adapts our PathParam into the OpenAPI Parameter shape.
func paramFromPathParam(p PathParam, in string) *Parameter {
	if in == "" {
		in = "path"
	}

	param := &Parameter{
		Name:        p.Name,
		In:          in,
		Description: p.Description,
		Required:    p.Required || in == "path",
		Style:       p.Style,
		Schema:      &Schema{Type: "string"},
	}

	if p.Example != "" {
		param.Example = p.Example
	}

	return param
}

func _ApplySpecExtraHeaders(op *Operation, successResp *Response, spec Spec) {
	for _, h := range spec.ExtraHeaders() {
		if h.In == "header" {
			param := &Parameter{
				Name:        h.Name,
				In:          "header",
				Description: h.Description,
				Required:    h.Required,
				Schema:      &Schema{Type: "string"},
			}
			if h.Example != "" {
				param.Example = h.Example
			}

			op.Parameters = append(op.Parameters, param)

			continue
		}

		if successResp.Headers == nil {
			successResp.Headers = map[string]*Header{}
		}

		successResp.Headers[h.Name] = _HeaderFromDef(h)
	}
}

// _HeaderFromDef converts a declared response header, leaving example unset when the declaration has none so no empty
// example is emitted.
func _HeaderFromDef(h HeaderDef) (header *Header) {
	header = &Header{
		Description: h.Description,
		Required:    h.Required,
		Schema:      &Schema{Type: "string"},
	}
	if h.Example != "" {
		header.Example = h.Example
	}

	return header
}

// successStatus returns the conventional success code for a method.
func successStatus(method string) string {
	switch method {
	case "POST":
		return "201"
	case "DELETE":
		return "204"
	default:
		return "200"
	}
}

// _DefaultSuccessDescription maps HTTP method to a generic OpenAPI response
// description used when the operation Spec did not supply one via
// WithSuccessDescription.
func _DefaultSuccessDescription(method string) string {
	switch method {
	case "POST":
		return "Created"
	case "DELETE":
		return "No Content"
	default:
		return "OK"
	}
}

// _DefaultDescriptionForStatus returns a sensible OpenAPI response
// description for an HTTP status code when WithResponse callers leave
// the description empty. Recognised numeric codes use the standard
// reason phrase from net/http.StatusText. The OpenAPI "default" key
// renders as "Default response". Anything unrecognised falls back to
// "OK" so the emitted yaml stays valid even on bespoke status keys.
func _DefaultDescriptionForStatus(status string) string {
	switch status {
	case "":
		return "OK"
	case "default":
		return "Default response"
	}

	if code, err := strconv.Atoi(status); err == nil {
		if text := http.StatusText(code); text != "" {
			return text
		}
	}

	return "OK"
}

// _ApplyResponseSpec merges a Spec-declared ResponseSpec into op.Responses
// under the given status code. When the status matches an existing
// response (typically the auto-generated success response), the merge
// preserves any registered response type by only overriding the
// description and content when the spec supplies them. New status codes
// produce a fresh Response value.
func _ApplyResponseSpec(op *Operation, status string, rs *ResponseSpec, schemaBld *schemaBuilder) {
	if op.Responses == nil {
		op.Responses = map[string]*Response{}
	}

	resp := op.Responses[status]
	if resp == nil {
		resp = &Response{}
		op.Responses[status] = resp
	}

	if rs.Description != "" {
		resp.Description = rs.Description
	}

	if resp.Description == "" {
		resp.Description = _DefaultDescriptionForStatus(status)
	}

	mediaType := rs.MediaType
	if mediaType == "" {
		mediaType = "application/json"
	}

	// Precedence: WithResponseSchemaPrebuilt (hand-authored $ref / inline)
	// beats WithResponseSchema (synthesised from Go type). Callers who want
	// the Go-type schema should not also call WithResponseSchemaPrebuilt.
	var schema *Schema
	switch {
	case rs.Schema != nil:
		schema = cloneSchema(rs.Schema)
	case rs.SchemaType != nil && schemaBld != nil:
		schema = schemaBld.build(rs.SchemaType)
	}

	if schema != nil || rs.Example != nil || len(rs.Examples) > 0 {
		if resp.Content == nil {
			resp.Content = map[string]*MediaType{}
		}

		mt := resp.Content[mediaType]
		if mt == nil {
			mt = &MediaType{}
			resp.Content[mediaType] = mt
		}

		if schema != nil {
			normalizeSchemaRefSiblings(schema)
			mt.Schema = schema
		}

		if rs.Example != nil {
			mt.Example = rs.Example
		}

		if len(rs.Examples) > 0 {
			if mt.Examples == nil {
				mt.Examples = map[string]*Example{}
			}

			for name, ex := range rs.Examples {
				mt.Examples[name] = ex
			}
		}
	}

	if len(rs.Headers) > 0 {
		if resp.Headers == nil {
			resp.Headers = map[string]*Header{}
		}

		for _, h := range rs.Headers {
			resp.Headers[h.Name] = _HeaderFromDef(h)
		}
	}
}

func _MergeOperationDocFallback(op *Operation, docOp *Operation, spec Spec, c OperationCandidate) {
	if op == nil || docOp == nil {
		return
	}

	if spec.OperationID() == "" && docOp.OperationID != "" {
		op.OperationID = docOp.OperationID
	}

	if op.Summary == "" {
		op.Summary = docOp.Summary
	}

	if op.Description == "" {
		op.Description = docOp.Description
	}

	if len(spec.Tags()) == 0 && len(docOp.Tags) > 0 {
		op.Tags = _DeduplicateStrings(docOp.Tags)
	}

	if !spec.Deprecated() && docOp.Deprecated {
		op.Deprecated = true
	}

	if spec.ExternalDocs() == nil && op.ExternalDocs == nil {
		op.ExternalDocs = docOp.ExternalDocs
	}

	_MergeCallbacksFallback(op, docOp.Callbacks)

	if len(spec.OperationServers()) == 0 && len(op.Servers) == 0 && len(docOp.Servers) > 0 {
		op.Servers = append([]Server(nil), docOp.Servers...)
	}

	_MergeOperationDocParameters(op, docOp.Parameters, _PathParamNamesForCandidate(c))
	_MergeOperationDocRequestBody(op, docOp.RequestBody)
	_MergeOperationDocResponses(op, docOp.Responses, spec, c.Method)

	if op.Security == nil && docOp.Security != nil {
		op.Security = _CloneSecurityRequirements(docOp.Security)
	}

	if len(docOp.Extensions) > 0 {
		if op.Extensions == nil {
			op.Extensions = map[string]any{}
		}

		for key, value := range docOp.Extensions {
			if _, exists := op.Extensions[key]; !exists {
				op.Extensions[key] = value
			}
		}
	}
}

func _DeduplicateStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}

	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" {
			continue
		}

		if _, exists := seen[value]; exists {
			continue
		}

		seen[value] = struct{}{}
		out = append(out, value)
	}

	if len(out) == 0 {
		return nil
	}

	return out
}

// _MergeOperationDocSchemas adds doc's schemas to the build's components. It decides every rename against the state
// before this doc, then rewrites doc's names and refs in one pass, so a rename never lands on, or is renamed again
// by, another of doc's own schemas.
func _MergeOperationDocSchemas(schemaBld *schemaBuilder, doc *OperationDoc) {
	if schemaBld == nil || schemaBld.components == nil || doc == nil || len(doc.Schemas) == 0 {
		return
	}

	if schemaBld.components.Schemas == nil {
		schemaBld.components.Schemas = map[string]*Schema{}
	}

	names := make([]string, 0, len(doc.Schemas))
	for name := range doc.Schemas {
		names = append(names, name)
	}
	sort.Strings(names)

	renames := map[string]string{}
	taken := map[string]bool{}
	for _, name := range names {
		target := _OperationDocSchemaComponentName(schemaBld, name, doc.SchemaPackages[name], doc._SchemaIdentities[name])

		// A name the same type holds stays shared; one a different type holds, reflected or documented, does not. A
		// schema without an identity, from a custom extractor, keeps sharing.
		if identity := doc._SchemaIdentities[name]; identity != "" && schemaBld._NameHeldByOther(target, identity) {
			target += "." + _IdentityHash(identity)
		}

		// Equal identities do not prove one type: a function-local type reflection registers spells like a top-level
		// type a doc declares, so a reflected holder shares its name only with a schema of the same shape.
		if identity := doc._SchemaIdentities[name]; identity != "" && schemaBld.typeOfName[target] != nil && !_SameDocSchemaShape(schemaBld, doc, name, target) {
			// A distinct name this type already settled on, by another doc or by the reflected type it is, is shared:
			// every holder of the candidate spells this identity and the candidate has this schema's shape.
			sameDocType := func(candidate string) (same bool) {
				docIdentity, holder := schemaBld._DocIdentityOfName[candidate], schemaBld.typeOfName[candidate]
				if docIdentity == "" && holder == nil || docIdentity != "" && docIdentity != identity ||
					holder != nil && holder.PkgPath()+"\x00"+holder.Name() != identity {
					return false
				}

				return _SameDocSchemaShape(schemaBld, doc, name, candidate)
			}
			target = schemaBld._DistinctComponentName(_ComponentKey(_FullOperationDocSchemaComponentName(name, doc.SchemaPackages[name]), identity), "doc", identity, sameDocType)
		}

		if target != name {
			renames[name] = target
		}
	}

	for _, name := range names {
		if _, renamed := renames[name]; !renamed {
			taken[name] = true
		}
	}

	for _, name := range names {
		target, renamed := renames[name]
		if !renamed {
			continue
		}

		if taken[target] {
			target += "." + _IdentityHash(doc.SchemaPackages[name]+"\x00"+name)
			renames[name] = target
		}

		taken[target] = true
	}

	_RenameOperationDocSchemaRefs(doc, renames)
	for _, name := range slices.Sorted(maps.Keys(doc.Schemas)) {
		if _, exists := schemaBld.components.Schemas[name]; !exists {
			schemaBld.components.Schemas[name] = doc.Schemas[name]
			if identity := doc._SchemaIdentities[name]; identity != "" {
				schemaBld._DocIdentityOfName[name] = identity
			}
		}

		if pkg := doc.SchemaPackages[name]; pkg != "" {
			schemaBld.pkgOfName[name] = pkg
		}
	}
}

// _SameDocSchemaShape reports whether doc's schema name, whose refs name doc's own schemas before any rename, describes
// the same values as the component target holds.
func _SameDocSchemaShape(schemaBld *schemaBuilder, doc *OperationDoc, name string, target string) (same bool) {
	comparer := &_ShapeComparer{_Right: schemaBld._SchemaOfRef, _Assumed: map[[2]string]bool{}}
	comparer._Left = func(ref string) (schema *Schema) {
		if local, found := strings.CutPrefix(ref, "#/components/schemas/"); found && doc.Schemas[local] != nil {
			return doc.Schemas[local]
		}

		return schemaBld._SchemaOfRef(ref)
	}

	return comparer._Same(doc.Schemas[name], schemaBld.components.Schemas[target])
}

func _MergeOperationDocSchemasForCandidate(schemaBld *schemaBuilder, doc *OperationDoc, op *Operation, c OperationCandidate) {
	if schemaBld == nil || schemaBld.components == nil || doc == nil || op == nil {
		return
	}

	selectedEndpoint, ok := _OperationDocEndpointForCandidate(doc, c)
	if !ok {
		return
	}

	tmp := &OperationDoc{
		Operation:         *op,
		Schemas:           _CloneSchemaMap(doc.Schemas),
		SchemaPackages:    _CloneSchemaPackageMap(doc.SchemaPackages),
		_SchemaIdentities: maps.Clone(doc._SchemaIdentities),
	}
	for _, endpointOperation := range doc.EndpointOperations {
		if !_OperationEndpointEqual(endpointOperation.Endpoint, selectedEndpoint) {
			continue
		}

		tmp.Schemas = _MergeSchemaMaps(tmp.Schemas, endpointOperation.Schemas)
		if len(endpointOperation.SchemaPackages) > 0 && tmp.SchemaPackages == nil {
			tmp.SchemaPackages = map[string]string{}
		}
		for name, pkg := range endpointOperation.SchemaPackages {
			tmp.SchemaPackages[name] = pkg
		}
	}

	_MergeOperationDocSchemas(schemaBld, tmp)
	*op = tmp.Operation
}

// _OperationDocSchemaComponentName picks the component name for a doc schema. Names are a function of the type's
// lossless identity, so the same name in the same package is the same type and is shared; only a name another
// package holds moves to the full package path.
func _OperationDocSchemaComponentName(schemaBld *schemaBuilder, name string, pkg string, identity string) (target string) {
	if pkg == "" {
		return name
	}

	// A schema without an identity, from a custom extractor, hashes its package and name instead.
	if identity == "" {
		identity = pkg + "\x00" + name
	}

	if existingPkg, seen := schemaBld.pkgOfName[name]; seen && existingPkg != pkg {
		return _ComponentKey(_FullOperationDocSchemaComponentName(name, pkg), identity)
	}

	if _, exists := schemaBld.components.Schemas[name]; exists {
		existingPkg := schemaBld.pkgOfName[name]
		if existingPkg == "" || existingPkg != pkg {
			return _ComponentKey(_FullOperationDocSchemaComponentName(name, pkg), identity)
		}
	}

	return name
}

func _FullOperationDocSchemaComponentName(name string, pkg string) string {
	if pkg == "" {
		return name
	}

	typeName := name
	shortPrefix := shortPkgName(pkg) + "."
	if strings.HasPrefix(name, shortPrefix) {
		typeName = strings.TrimPrefix(name, shortPrefix)
	}

	return strings.ReplaceAll(pkg, "/", ".") + "." + typeName
}

// _RenameOperationDocSchemaRefs applies every old-to-new name in renames to doc's schemas, packages, and refs at
// once; each ref is looked up once, so a renamed ref is never renamed again.
func _RenameOperationDocSchemaRefs(doc *OperationDoc, renames map[string]string) {
	if len(renames) == 0 {
		return
	}

	schemas := make(map[string]*Schema, len(doc.Schemas))
	packages := make(map[string]string, len(doc.SchemaPackages))
	refs := make(map[string]string, len(renames))
	for name, schema := range doc.Schemas {
		newName := name
		if renamed, ok := renames[name]; ok {
			newName = renamed
			refs["#/components/schemas/"+name] = "#/components/schemas/" + renamed
		}

		schemas[newName] = schema
	}

	for name, pkg := range doc.SchemaPackages {
		if renamed, ok := renames[name]; ok {
			name = renamed
		}

		packages[name] = pkg
	}

	identities := make(map[string]string, len(doc._SchemaIdentities))
	for name, identity := range doc._SchemaIdentities {
		if renamed, ok := renames[name]; ok {
			name = renamed
		}

		identities[name] = identity
	}

	doc.Schemas = schemas
	doc.SchemaPackages = packages
	doc._SchemaIdentities = identities
	_RewriteSchemaRefsInOperation(&doc.Operation, refs)
	for _, schema := range doc.Schemas {
		_RewriteSchemaRef(schema, refs)
	}
}

func _RewriteSchemaRefsInOperation(op *Operation, refs map[string]string) {
	if op == nil {
		return
	}

	for _, param := range op.Parameters {
		if param == nil {
			continue
		}

		_RewriteSchemaRef(param.Schema, refs)
		_RewriteSchemaRefsInMediaTypes(param.Content, refs)
	}

	if op.RequestBody != nil {
		_RewriteSchemaRefsInMediaTypes(op.RequestBody.Content, refs)
	}

	for _, resp := range op.Responses {
		if resp == nil {
			continue
		}

		_RewriteSchemaRefsInMediaTypes(resp.Content, refs)
		for _, header := range resp.Headers {
			if header == nil {
				continue
			}

			_RewriteSchemaRef(header.Schema, refs)
			_RewriteSchemaRefsInMediaTypes(header.Content, refs)
		}
	}

	for _, callback := range op.Callbacks {
		for _, pathItem := range callback {
			_RewriteSchemaRefsInPathItem(pathItem, refs)
		}
	}
}

func _RewriteSchemaRefsInPathItem(item *PathItem, refs map[string]string) {
	if item == nil {
		return
	}

	_RewriteSchemaRefsInOperation(item.Get, refs)
	_RewriteSchemaRefsInOperation(item.Put, refs)
	_RewriteSchemaRefsInOperation(item.Post, refs)
	_RewriteSchemaRefsInOperation(item.Delete, refs)
	_RewriteSchemaRefsInOperation(item.Options, refs)
	_RewriteSchemaRefsInOperation(item.Head, refs)
	_RewriteSchemaRefsInOperation(item.Patch, refs)
	_RewriteSchemaRefsInOperation(item.Trace, refs)
	for _, param := range item.Parameters {
		if param == nil {
			continue
		}

		_RewriteSchemaRef(param.Schema, refs)
		_RewriteSchemaRefsInMediaTypes(param.Content, refs)
	}
}

func _RewriteSchemaRefsInMediaTypes(content map[string]*MediaType, refs map[string]string) {
	for _, mt := range content {
		if mt == nil {
			continue
		}

		_RewriteSchemaRef(mt.Schema, refs)
	}
}

func _RewriteSchemaRef(schema *Schema, refs map[string]string) {
	if schema == nil {
		return
	}

	if newRef, ok := refs[schema.Ref]; ok {
		schema.Ref = newRef
	}

	_RewriteSchemaRef(schema.Items, refs)
	_RewriteSchemaRef(schema.Not, refs)
	for _, item := range schema.OneOf {
		_RewriteSchemaRef(item, refs)
	}
	for _, item := range schema.AllOf {
		_RewriteSchemaRef(item, refs)
	}
	for _, item := range schema.AnyOf {
		_RewriteSchemaRef(item, refs)
	}
	for _, prop := range schema.Properties {
		_RewriteSchemaRef(prop, refs)
	}
	if additional, ok := schema.AdditionalProperties.(*Schema); ok {
		_RewriteSchemaRef(additional, refs)
	}
}

func _OperationDocMatches(doc *OperationDoc, c OperationCandidate) bool {
	_, ok := _OperationDocEndpointForCandidate(doc, c)
	return ok
}

func _OperationDocHasEndpointDirectives(doc *OperationDoc) bool {
	return len(_OperationDocEndpoints(doc)) > 0
}

func _OperationDocOperationForCandidate(doc *OperationDoc, c OperationCandidate) *Operation {
	if doc == nil {
		return nil
	}

	if !_OperationDocHasEndpointDirectives(doc) {
		return &doc.Operation
	}

	selectedEndpoint, ok := _OperationDocEndpointForCandidate(doc, c)
	if !ok {
		return nil
	}

	operation := _CloneOperation(doc.Operation)
	for _, endpointOperation := range doc.EndpointOperations {
		if !_OperationEndpointEqual(endpointOperation.Endpoint, selectedEndpoint) {
			continue
		}

		_MergeEndpointOperationOverride(&operation, &endpointOperation.Operation)
	}

	return &operation
}

func _OperationDocEndpoints(doc *OperationDoc) []OperationEndpoint {
	if doc == nil {
		return nil
	}

	endpoints := append([]OperationEndpoint(nil), doc.Endpoints...)
	if len(endpoints) > 0 {
		return endpoints
	}

	if doc.Endpoint.Method != "" && doc.Endpoint.Path != "" {
		return []OperationEndpoint{doc.Endpoint}
	}

	return nil
}

func _CanonicalizeCandidatePathFromDocstring(c OperationCandidate, docExtractor OperationDocExtractor) OperationCandidate {
	if docExtractor == nil {
		return c
	}

	doc, ok := docExtractor(c.Handler, c.HandlerMethod)
	if !ok {
		return c
	}

	endpoint, ok := _OperationDocEndpointForCandidate(doc, c)
	if !ok || endpoint.Path == "" || endpoint.Path == c.Path {
		return c
	}

	return _CandidateWithCanonicalPath(c, endpoint.Path)
}

// _ExpandCandidateFromDocstringEndpoints fans out a single walker candidate
// into one OperationCandidate per distinct `@goai.endpoint` directive that
// matches the candidate's HTTP method. This supports handlers that serve
// multiple URL variants under one route node — e.g. `/resource`,
// `/resource/{id}`, `/resource/{id}/sub` collapsed onto one leaf via gone's
// nodeId capture — so each variant emits its own OpenAPI operation with its
// own operationId, summary, description, and indexed param overrides.
//
// Fan-out fires only when the walker produced exactly one candidate for this
// (handler, HTTP method, Go method) group and the docstring declares two or
// more endpoints with the same HTTP method. Other shapes preserve legacy
// single-emission behaviour so callers that register multiple routes and
// match each route to a scoped operation by exact path keep working.
func _ExpandCandidateFromDocstringEndpoints(c OperationCandidate, docExtractor OperationDocExtractor, soleCandidate bool) []OperationCandidate {
	if docExtractor == nil {
		return []OperationCandidate{c}
	}

	doc, ok := docExtractor(c.Handler, c.HandlerMethod)
	if !ok {
		return []OperationCandidate{c}
	}

	matching := _OperationDocEndpointsForMethod(doc, c.Method)
	if !soleCandidate || len(matching) <= 1 {
		return []OperationCandidate{_CanonicalizeCandidatePathFromDocstring(c, docExtractor)}
	}

	out := make([]OperationCandidate, 0, len(matching))
	for _, endpoint := range matching {
		if endpoint.Path == "" {
			continue
		}

		out = append(out, _CandidateWithCanonicalPath(c, endpoint.Path))
	}

	if len(out) == 0 {
		return []OperationCandidate{c}
	}

	return out
}

func _OperationDocEndpointsForMethod(doc *OperationDoc, method string) []OperationEndpoint {
	endpoints := _OperationDocEndpoints(doc)
	if len(endpoints) == 0 {
		return nil
	}

	out := make([]OperationEndpoint, 0, len(endpoints))
	for _, endpoint := range endpoints {
		if strings.EqualFold(endpoint.Method, method) {
			out = append(out, endpoint)
		}
	}

	return out
}

type _CandidateGroupKey struct {
	HandlerType reflect.Type
	HandlerPtr  uintptr
	HTTPMethod  string
	GoMethod    string
}

func _CandidateGroupKeyFor(c OperationCandidate) _CandidateGroupKey {
	return _CandidateGroupKey{
		HandlerType: reflect.TypeOf(c.Handler),
		HandlerPtr:  operationDocHandlerPointer(c.Handler),
		HTTPMethod:  c.Method,
		GoMethod:    c.HandlerMethod,
	}
}

func _CountCandidateGroups(candidates []OperationCandidate) map[_CandidateGroupKey]int {
	if len(candidates) == 0 {
		return nil
	}

	out := make(map[_CandidateGroupKey]int, len(candidates))
	for _, c := range candidates {
		out[_CandidateGroupKeyFor(c)]++
	}

	return out
}

func _OperationDocEndpointForCandidate(doc *OperationDoc, c OperationCandidate) (OperationEndpoint, bool) {
	if doc == nil {
		return OperationEndpoint{}, false
	}

	endpoints := _OperationDocEndpoints(doc)
	if len(endpoints) == 0 {
		return OperationEndpoint{}, false
	}

	for _, endpoint := range endpoints {
		if !strings.EqualFold(endpoint.Method, c.Method) {
			continue
		}

		if endpoint.Path == c.Path {
			return endpoint, true
		}
	}

	for _, endpoint := range endpoints {
		if !strings.EqualFold(endpoint.Method, c.Method) {
			continue
		}

		if _PathTemplatesEquivalent(endpoint.Path, c.Path) {
			return endpoint, true
		}
	}

	return OperationEndpoint{}, false
}

func _CandidateWithCanonicalPath(c OperationCandidate, path string) OperationCandidate {
	renames := _PathTemplateParamRenameMap(c.Path, path)
	c.Path = path

	canonicalNames := map[string]struct{}{}
	for _, name := range _PathTemplateParamNames(path) {
		canonicalNames[name] = struct{}{}
	}

	seen := map[string]struct{}{}
	params := append([]PathParam(nil), c.PathParams...)
	filtered := make([]PathParam, 0, len(params))
	for i := range params {
		if name, ok := renames[params[i].Name]; ok {
			params[i].Name = name
			params[i].Description = ""
			params[i].Style = ""
			params[i].Example = ""
		}

		if _, ok := canonicalNames[params[i].Name]; !ok {
			continue
		}

		seen[params[i].Name] = struct{}{}
		filtered = append(filtered, params[i])
	}

	for _, name := range _PathTemplateParamNames(path) {
		if _, ok := seen[name]; ok {
			continue
		}

		// Leave Description empty so a downstream `_MergeOperationDocFallback`
		// pass (driven by `@goai.param` directives) can supply the real
		// description. The previous "Resource identifier" placeholder was
		// non-empty and blocked that fallback.
		filtered = append(filtered, PathParam{
			Name:     name,
			In:       "path",
			Required: true,
		})
	}

	c.PathParams = filtered
	return c
}

func _CandidateWithPathTemplateParams(c OperationCandidate) OperationCandidate {
	return _CandidateWithCanonicalPath(c, c.Path)
}

func _PathTemplateParamRenameMap(from string, to string) map[string]string {
	fromParams := _PathTemplateParamNames(from)
	toParams := _PathTemplateParamNames(to)
	if len(fromParams) == 0 || len(fromParams) != len(toParams) {
		return nil
	}

	renames := map[string]string{}
	for i, fromName := range fromParams {
		toName := toParams[i]
		if fromName == "" || toName == "" || fromName == toName {
			continue
		}

		renames[fromName] = toName
	}

	if len(renames) == 0 {
		return nil
	}

	return renames
}

func _PathTemplatesEquivalent(a string, b string) bool {
	return reflect.DeepEqual(_PathTemplateStaticSegments(a), _PathTemplateStaticSegments(b))
}

func _PathTemplateStaticSegments(path string) []string {
	trimmed := strings.Trim(path, "/")
	if trimmed == "" {
		return nil
	}

	segments := strings.Split(trimmed, "/")
	parts := make([]string, 0, len(segments))
	for _, segment := range segments {
		if strings.HasPrefix(segment, "{") && strings.HasSuffix(segment, "}") {
			continue
		}

		parts = append(parts, segment)
	}

	return parts
}

func _CloneOperation(op Operation) Operation {
	clone := op
	clone.Tags = append([]string(nil), op.Tags...)
	clone.Parameters = append([]*Parameter(nil), op.Parameters...)
	clone.Servers = append([]Server(nil), op.Servers...)

	if op.Responses != nil {
		clone.Responses = make(map[string]*Response, len(op.Responses))
		for status, response := range op.Responses {
			clone.Responses[status] = response
		}
	}

	if op.Callbacks != nil {
		clone.Callbacks = make(map[string]Callback, len(op.Callbacks))
		for name, callback := range op.Callbacks {
			clone.Callbacks[name] = callback
		}
	}

	if op.Extensions != nil {
		clone.Extensions = make(map[string]any, len(op.Extensions))
		for key, value := range op.Extensions {
			clone.Extensions[key] = value
		}
	}

	return clone
}

func _CloneSchemaMap(schemas map[string]*Schema) map[string]*Schema {
	if len(schemas) == 0 {
		return nil
	}

	clone := make(map[string]*Schema, len(schemas))
	for name, schema := range schemas {
		clone[name] = schema
	}

	return clone
}

func _CloneSchemaPackageMap(packages map[string]string) map[string]string {
	if len(packages) == 0 {
		return nil
	}

	clone := make(map[string]string, len(packages))
	for name, pkg := range packages {
		clone[name] = pkg
	}

	return clone
}

func _MergeSchemaMaps(dst map[string]*Schema, src map[string]*Schema) map[string]*Schema {
	if len(src) == 0 {
		return dst
	}

	if dst == nil {
		dst = map[string]*Schema{}
	}
	for name, schema := range src {
		dst[name] = schema
	}

	return dst
}

func _MergeEndpointOperationOverride(base *Operation, scoped *Operation) {
	if base == nil || scoped == nil {
		return
	}

	if scoped.OperationID != "" {
		base.OperationID = scoped.OperationID
	}
	if scoped.Summary != "" {
		base.Summary = scoped.Summary
	}
	if scoped.Description != "" {
		// Description merges as common-then-scoped: an un-indexed
		// `@goai.description` line shared across all endpoint variants
		// acts as the common preamble, and `@goai.description[N]` lines
		// append the variant-specific tail. This avoids forcing authors
		// to repeat the same boilerplate (permissions table, behaviour
		// list) inside every indexed scope.
		if base.Description != "" {
			base.Description = base.Description + "\n\n" + scoped.Description
		} else {
			base.Description = scoped.Description
		}
	}
	if len(scoped.Tags) > 0 {
		base.Tags = _DeduplicateStrings(scoped.Tags)
	}
	if scoped.Deprecated {
		base.Deprecated = true
	}
	if scoped.ExternalDocs != nil {
		base.ExternalDocs = scoped.ExternalDocs
	}
	if len(scoped.Callbacks) > 0 {
		if base.Callbacks == nil {
			base.Callbacks = map[string]Callback{}
		}
		for name, callback := range scoped.Callbacks {
			base.Callbacks[name] = callback
		}
	}
	if len(scoped.Servers) > 0 {
		base.Servers = append([]Server(nil), scoped.Servers...)
	}
	if len(scoped.Parameters) > 0 {
		base.Parameters = _MergeDocParameterOverrides(base.Parameters, scoped.Parameters)
	}
	if scoped.RequestBody != nil {
		base.RequestBody = scoped.RequestBody
	}
	if len(scoped.Responses) > 0 {
		if base.Responses == nil {
			base.Responses = map[string]*Response{}
		}
		for status, response := range scoped.Responses {
			base.Responses[status] = response
		}
	}
	if scoped.Security != nil {
		base.Security = scoped.Security
	}
	if len(scoped.Extensions) > 0 {
		if base.Extensions == nil {
			base.Extensions = map[string]any{}
		}
		for key, value := range scoped.Extensions {
			base.Extensions[key] = value
		}
	}
}

func _MergeDocParameterOverrides(base []*Parameter, scoped []*Parameter) []*Parameter {
	out := append([]*Parameter(nil), base...)
	for _, scopedParam := range scoped {
		if scopedParam == nil {
			continue
		}

		replaced := false
		for i, existing := range out {
			if existing == nil {
				continue
			}
			if existing.In == scopedParam.In && existing.Name == scopedParam.Name {
				out[i] = scopedParam
				replaced = true
				break
			}
		}

		if !replaced {
			out = append(out, scopedParam)
		}
	}

	return out
}

func _PathParamNamesForCandidate(c OperationCandidate) map[string]struct{} {
	names := map[string]struct{}{}
	for _, name := range _PathTemplateParamNames(c.Path) {
		names[name] = struct{}{}
	}

	return names
}

func _PathTemplateParamNames(path string) []string {
	if path == "" {
		return nil
	}

	names := []string{}
	for {
		start := strings.IndexByte(path, '{')
		if start < 0 {
			return names
		}

		path = path[start+1:]
		end := strings.IndexByte(path, '}')
		if end < 0 {
			return names
		}

		name := strings.TrimSpace(path[:end])
		if name != "" {
			names = append(names, name)
		}

		path = path[end+1:]
	}
}

func _MergeOperationDocParameters(op *Operation, params []*Parameter, pathParamNames map[string]struct{}) {
	for _, docParam := range params {
		if docParam == nil {
			continue
		}

		if docParam.In == "path" {
			if _, ok := pathParamNames[docParam.Name]; !ok {
				continue
			}
		}

		existing := _FindOperationParameter(op.Parameters, docParam.In, docParam.Name)
		if existing == nil {
			op.Parameters = append(op.Parameters, docParam)

			continue
		}

		_MergeParameterFallback(existing, docParam)
	}
}

func _FindOperationParameter(params []*Parameter, in, name string) *Parameter {
	for _, p := range params {
		if p == nil {
			continue
		}

		if p.In == in && p.Name == name {
			return p
		}
	}

	return nil
}

func _MergeParameterFallback(dst *Parameter, src *Parameter) {
	if dst.Description == "" {
		dst.Description = src.Description
	}

	if dst.Style == "" {
		dst.Style = src.Style
	}

	if dst.Explode == nil {
		dst.Explode = src.Explode
	}

	if dst.Schema == nil && len(dst.Content) == 0 {
		dst.Schema = src.Schema
	}

	if dst.Example == nil {
		dst.Example = src.Example
	}

	if len(dst.Examples) == 0 && len(src.Examples) > 0 {
		dst.Examples = src.Examples
	}

	if len(dst.Content) == 0 && len(src.Content) > 0 && dst.Schema == nil {
		dst.Content = src.Content
	} else {
		_MergeMediaTypesFallback(dst.Content, src.Content)
	}

	if len(src.Extensions) > 0 {
		if dst.Extensions == nil {
			dst.Extensions = map[string]any{}
		}

		for key, value := range src.Extensions {
			if _, exists := dst.Extensions[key]; !exists {
				dst.Extensions[key] = value
			}
		}
	}
}

func _MergeOperationDocRequestBody(op *Operation, docBody *RequestBody) {
	if docBody == nil {
		return
	}

	if op.RequestBody == nil {
		op.RequestBody = docBody

		return
	}

	if op.RequestBody.Description == "" {
		op.RequestBody.Description = docBody.Description
	}

	if !op.RequestBody.Required {
		op.RequestBody.Required = docBody.Required
	}

	if len(op.RequestBody.Content) == 0 && len(docBody.Content) > 0 {
		op.RequestBody.Content = docBody.Content
	} else {
		_MergeMediaTypesFallback(op.RequestBody.Content, docBody.Content)
	}

	if len(docBody.Extensions) > 0 {
		if op.RequestBody.Extensions == nil {
			op.RequestBody.Extensions = map[string]any{}
		}

		for key, value := range docBody.Extensions {
			if _, exists := op.RequestBody.Extensions[key]; !exists {
				op.RequestBody.Extensions[key] = value
			}
		}
	}
}

func _MergeOperationDocResponses(op *Operation, docResponses map[string]*Response, spec Spec, method string) {
	if len(docResponses) == 0 {
		return
	}

	if op.Responses == nil {
		op.Responses = map[string]*Response{}
	}

	for status, docResp := range docResponses {
		if docResp == nil {
			continue
		}

		resp := op.Responses[status]
		if resp == nil {
			// OpenAPI requires a response description, as for spec-declared responses.
			if docResp.Description == "" {
				docResp.Description = _DefaultDescriptionForStatus(status)
			}

			op.Responses[status] = docResp

			continue
		}

		if docResp.Description != "" && !_SpecHasResponseDescription(spec, status, method) && _IsDefaultResponseDescription(status, resp.Description) {
			resp.Description = docResp.Description
		}

		_MergeResponseFallback(resp, docResp)
	}
}

func _SpecHasResponseDescription(spec Spec, status string, method string) bool {
	if status == successStatus(method) && spec.SuccessDescription() != "" {
		return true
	}

	if rs := spec.Responses()[status]; rs != nil && rs.Description != "" {
		return true
	}

	return false
}

func _IsDefaultResponseDescription(status string, description string) bool {
	return description == "" || description == _DefaultDescriptionForStatus(status)
}

func _MergeResponseFallback(dst *Response, src *Response) {
	if dst.Description == "" {
		dst.Description = src.Description
	}

	_MergeHeadersFallback(dst, src)

	if len(dst.Content) == 0 && len(src.Content) > 0 {
		dst.Content = src.Content
	} else {
		_MergeMediaTypesFallback(dst.Content, src.Content)
	}

	_MergeLinksFallback(dst, src)

	if len(src.Extensions) > 0 {
		if dst.Extensions == nil {
			dst.Extensions = map[string]any{}
		}

		for key, value := range src.Extensions {
			if _, exists := dst.Extensions[key]; !exists {
				dst.Extensions[key] = value
			}
		}
	}
}

func _MergeHeadersFallback(dst *Response, src *Response) {
	if len(src.Headers) == 0 {
		return
	}

	if dst.Headers == nil {
		dst.Headers = map[string]*Header{}
	}

	for name, header := range src.Headers {
		existing := dst.Headers[name]
		if existing == nil {
			dst.Headers[name] = header

			continue
		}

		_MergeHeaderFallback(existing, header)
	}
}

func _MergeHeaderFallback(dst *Header, src *Header) {
	if dst.Description == "" {
		dst.Description = src.Description
	}

	if dst.Style == "" {
		dst.Style = src.Style
	}

	if dst.Explode == nil {
		dst.Explode = src.Explode
	}

	if dst.Schema == nil && len(dst.Content) == 0 {
		dst.Schema = src.Schema
	}

	if dst.Example == nil {
		dst.Example = src.Example
	}

	if len(dst.Examples) == 0 && len(src.Examples) > 0 {
		dst.Examples = src.Examples
	}

	if len(dst.Content) == 0 && len(src.Content) > 0 && dst.Schema == nil {
		dst.Content = src.Content
	} else {
		_MergeMediaTypesFallback(dst.Content, src.Content)
	}

	if len(src.Extensions) > 0 {
		if dst.Extensions == nil {
			dst.Extensions = map[string]any{}
		}

		for key, value := range src.Extensions {
			if _, exists := dst.Extensions[key]; !exists {
				dst.Extensions[key] = value
			}
		}
	}
}

func _MergeCallbacksFallback(op *Operation, docCallbacks map[string]Callback) {
	if len(docCallbacks) == 0 {
		return
	}

	if op.Callbacks == nil {
		op.Callbacks = map[string]Callback{}
	}

	for name, callback := range docCallbacks {
		if _, exists := op.Callbacks[name]; !exists {
			op.Callbacks[name] = callback
		}
	}
}

func _MergeLinksFallback(dst *Response, src *Response) {
	if len(src.Links) == 0 {
		return
	}

	if dst.Links == nil {
		dst.Links = map[string]*Link{}
	}

	for name, link := range src.Links {
		if _, exists := dst.Links[name]; !exists {
			dst.Links[name] = link
		}
	}
}

func _MergeMediaTypesFallback(dst map[string]*MediaType, src map[string]*MediaType) {
	if len(dst) == 0 || len(src) == 0 {
		return
	}

	for mediaType, srcMT := range src {
		if srcMT == nil {
			continue
		}

		dstMT := dst[mediaType]
		if dstMT == nil {
			dst[mediaType] = srcMT

			continue
		}

		_MergeMediaTypeFallback(dstMT, srcMT)
	}
}

func _MergeMediaTypeFallback(dst *MediaType, src *MediaType) {
	if dst.Schema == nil {
		dst.Schema = src.Schema
	}

	if dst.Example == nil {
		dst.Example = src.Example
	}

	if len(dst.Examples) == 0 && len(src.Examples) > 0 {
		dst.Examples = src.Examples
	} else if len(src.Examples) > 0 {
		if dst.Examples == nil {
			dst.Examples = map[string]*Example{}
		}

		for name, ex := range src.Examples {
			if _, exists := dst.Examples[name]; !exists {
				dst.Examples[name] = ex
			}
		}
	}

	if len(dst.Encoding) == 0 && len(src.Encoding) > 0 {
		dst.Encoding = src.Encoding
	}

	if len(src.Extensions) > 0 {
		if dst.Extensions == nil {
			dst.Extensions = map[string]any{}
		}

		for key, value := range src.Extensions {
			if _, exists := dst.Extensions[key]; !exists {
				dst.Extensions[key] = value
			}
		}
	}
}

// titleCase capitalises the first byte of an ASCII string.
func titleCase(s string) string {
	if s == "" {
		return s
	}

	if s[0] >= 'a' && s[0] <= 'z' {
		return string(s[0]-('a'-'A')) + s[1:]
	}

	return s
}
