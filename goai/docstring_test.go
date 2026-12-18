package goai

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yetiz-org/gone/channel"
	"github.com/yetiz-org/gone/ghttp"
	firstmodels "github.com/yetiz-org/gone/goai/internal/testfixtures/collision/first/models"
	secondmodels "github.com/yetiz-org/gone/goai/internal/testfixtures/collision/second/models"
	aliasschema "github.com/yetiz-org/gone/goai/internal/testfixtures/docaliasschema"
	"github.com/yetiz-org/gone/goai/internal/testfixtures/docschemafixture"
)

type _DocstringTestHandler struct {
	ghttp.DefaultHTTPHandlerTask
}

type _DocMergeRequest struct {
	Name string `json:"name"`
}

type _DocMergeResponse struct {
	ID string `json:"id"`
}

type _NullableRefHolder struct {
	Item *_DocMergeResponse `json:"item"`
}

type _ResponseSpecError struct {
	Message string `json:"message"`
}

type _CustomSchemaNameResponse struct {
	ID string `json:"id"`
}

func (_CustomSchemaNameResponse) GOAISchemaName() string {
	return "PublicCustomResponse"
}

func TestImportPackageNamePrefersModuleDirWithoutGoList(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/mod\n\ngo 1.26\n"), 0o644))

	pkgDir := filepath.Join(root, "pkg", "foo")
	require.NoError(t, os.MkdirAll(pkgDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(pkgDir, "foo.go"), []byte("package custompkg\n\ntype T struct{}\n"), 0o644))

	fakeBin := filepath.Join(root, "bin")
	require.NoError(t, os.MkdirAll(fakeBin, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(fakeBin, "go"), []byte("#!/bin/sh\nsleep 2\nexit 1\n"), 0o755))

	t.Setenv("GO111MODULE", "on")
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))

	done := make(chan string, 1)
	go func() {
		done <- _ImportPackageName("example.com/mod/pkg/foo", root, nil, &sync.Map{})
	}()

	select {
	case got := <-done:
		assert.Equal(t, "custompkg", got)
	case <-time.After(200 * time.Millisecond):
		t.Fatal("_ImportPackageName invoked go list before checking the local module directory")
	}
}

func TestImportPackageNameUsesBaseForExternalImportWithoutGoList(t *testing.T) {
	root := t.TempDir()
	fakeBin := filepath.Join(root, "bin")
	require.NoError(t, os.MkdirAll(fakeBin, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(fakeBin, "go"), []byte("#!/bin/sh\nsleep 2\nexit 1\n"), 0o755))

	t.Setenv("GO111MODULE", "on")
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))

	done := make(chan string, 1)
	go func() {
		done <- _ImportPackageName("github.com/aws/aws-sdk-go-v2/config", root, nil, &sync.Map{})
	}()

	select {
	case got := <-done:
		assert.Equal(t, "config", got)
	case <-time.After(200 * time.Millisecond):
		t.Fatal("_ImportPackageName invoked go list for an external package alias")
	}
}

func TestImportPackageNameCachesParsedPackage(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/mod\n\ngo 1.26\n"), 0o644))

	pkgDir := filepath.Join(root, "pkg", "cached")
	require.NoError(t, os.MkdirAll(pkgDir, 0o755))
	source := filepath.Join(pkgDir, "schema.go")
	require.NoError(t, os.WriteFile(source, []byte("package custompkg\n\ntype T struct{}\n"), 0o644))

	cache := &sync.Map{}
	require.Equal(t, "custompkg", _ImportPackageName("example.com/mod/pkg/cached", root, nil, cache))
	require.NoError(t, os.Remove(source))
	for range 19 {
		assert.Equal(t, "custompkg", _ImportPackageName("example.com/mod/pkg/cached", root, nil, cache))
	}
}

// _DocstringSpecHandler keeps common OpenAPI metadata on the handler type.
//
// @goai.tag Organization
// @goai.security OrganizationToken read
type _DocstringSpecHandler struct {
	ghttp.DefaultHTTPHandlerTask
}

// Get returns a handler-level tagged operation.
//
// @goai.endpoint GET /orgs
// @goai.summary List organizations
func (h *_DocstringSpecHandler) Get(ctx channel.HandlerContext, req *ghttp.Request, resp *ghttp.Response, params map[string]any) ghttp.ErrorResponse {
	return nil
}

type _DocstringSchemaResponse struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty" goai:"description=Organization name"`
}

// _DocstringCustomNameResponse has a stable public component name.
//
// @goai.schemaName PublicDocstringResponse
type _DocstringCustomNameResponse struct {
	ID string `json:"id"`
}

type _DocstringPage[T any] struct {
	Data  T   `json:"data"`
	Items []T `json:"items,omitempty"`
}

type _DocstringEnvelope[T any] struct {
	Page _DocstringPage[T] `json:"page"`
}

type _DocstringFirstCollisionUser = firstmodels.User

type _DocstringSecondCollisionUser = secondmodels.User

type _DocstringAliasPackageResponse = aliasschema.SharedResponse

type _DocstringAliasResponse = docschemafixture.SharedResponse

type _DocstringSchemaHandler struct {
	ghttp.DefaultHTTPHandlerTask
}

// _DocstringTagOverrideHandler keeps a default tag on the handler type.
//
// @goai.tag Organization
type _DocstringTagOverrideHandler struct {
	ghttp.DefaultHTTPHandlerTask
}

// _DocstringTagFallbackHandler keeps fallback OpenAPI tags on the handler
// type for operations that do not have endpoint-matched method docs.
//
// @goai.tag Organization
type _DocstringTagFallbackHandler struct {
	ghttp.DefaultHTTPHandlerTask
}

// _DocstringEndpointOnStructHandler keeps a misleading endpoint directive on
// the handler type; endpoint directives must stay method-local.
//
// @goai.endpoint GET /wrong
// @goai.tag StructOnly
type _DocstringEndpointOnStructHandler struct {
	ghttp.DefaultHTTPHandlerTask
}

// Get returns a response documented with a Go struct schema.
//
// @goai.endpoint GET /schema
// @goai.response 200 "Schema response." schemaType=_DocstringSchemaResponse
func (h *_DocstringSchemaHandler) Get(ctx channel.HandlerContext, req *ghttp.Request, resp *ghttp.Response, params map[string]any) ghttp.ErrorResponse {
	return nil
}

// Get repeats the handler-level tag.
//
// @goai.endpoint GET /tag-override
// @goai.tag Organization
func (h *_DocstringTagOverrideHandler) Get(ctx channel.HandlerContext, req *ghttp.Request, resp *ghttp.Response, params map[string]any) ghttp.ErrorResponse {
	return nil
}

// Post overrides the handler-level tag.
//
// @goai.endpoint POST /tag-override
// @goai.tag Management
func (h *_DocstringTagOverrideHandler) Post(ctx channel.HandlerContext, req *ghttp.Request, resp *ghttp.Response, params map[string]any) ghttp.ErrorResponse {
	return nil
}

// Get intentionally has no endpoint directive.
func (h *_DocstringTagFallbackHandler) Get(ctx channel.HandlerContext, req *ghttp.Request, resp *ghttp.Response, params map[string]any) ghttp.ErrorResponse {
	return nil
}

// Get has no endpoint directive, so the struct-level endpoint must not leak.
//
// @goai.summary Missing endpoint
func (h *_DocstringEndpointOnStructHandler) Get(ctx channel.HandlerContext, req *ghttp.Request, resp *ghttp.Response, params map[string]any) ghttp.ErrorResponse {
	return nil
}

// Get keeps runtime implementation notes out of generated docs.
// It can mention cache warming, retries, or debug behavior privately.
//
// @goai.endpoint GET /items/{id}
// @goai.summary Runtime extracted user
// @goai.description Loaded through the default AST extractor.
// @goai.param query q string optional "Runtime query."
func (h *_DocstringTestHandler) Get(ctx channel.HandlerContext, req *ghttp.Request, resp *ghttp.Response, params map[string]any) ghttp.ErrorResponse {
	return nil
}

func TestParseOpenAPIDocCommentExtractsNamespacedDirectives(t *testing.T) {
	text := `Get keeps internal implementation notes out of generated docs.

@goai.endpoint GET /api/v1/me
@goai.summary Fetch current user
@goai.description Returns the profile visible to the current token.
@goai.description Internal implementation notes stay outside directive lines.
@goai.operationId me.get
@goai.tag User
@goai.tag Internal
@goai.deprecated
@goai.param path organizations_id string required "Encrypted organization ID."
@goai.param query l integer optional "Page size." format=int32 example=50 style=form explode=true allowReserved x-param-audience=partner
@goai.example param query l default "Default page size" 50
@goai.requestBody required application/json object "Update payload." schema={"type":"object","required":["name"],"properties":{"name":{"type":"string"}}} example={"name":"Alice"}
@goai.response 200 "Current user profile." mediaType=application/json schema={"type":"object","properties":{"id":{"type":"string"}}}
@goai.example response 200 application/json success "Successful response" {"id":"usr_1"}
@goai.header 200 X-Request-ID string "Request trace ID." required deprecated allowEmptyValue allowReserved style=simple explode=false example=req_123 examples={"default":{"summary":"Request ID","value":"req_123"}} content=application/json
@goai.response 400 "Invalid request."
@goai.example response 400 application/json rich example={"summary":"Bad request","description":"Detailed error","value":{"message":"bad request"},"x-origin":"goai"}
@goai.link 200 nextOperation users.list "List users." parameters={"id":"$response.body#/id"} requestBody={"cursor":"$response.body#/nextCursor"} server={"url":"https://api.example.com"} x-link-tier=public
@goai.security OAuth2 profile email
@goai.security ApiKey
@goai.server https://api.example.com "Production API"
@goai.externalDocs https://example.com/docs/me "User docs"
@goai.callback onEvent {"{$request.body#/callbackUrl}":{"post":{"responses":{"200":{"description":"Callback accepted."}}}}}
@goai.extension x-operation-tier "internal"
`

	doc, ok := _ParseOpenAPIDocComment(text, "Get")
	require.True(t, ok)
	require.NotNil(t, doc)

	assert.Equal(t, "GET", doc.Endpoint.Method)
	assert.Equal(t, "/api/v1/me", doc.Endpoint.Path)

	op := &doc.Operation
	assert.Equal(t, "Fetch current user", op.Summary)
	assert.Equal(t, "Returns the profile visible to the current token.\nInternal implementation notes stay outside directive lines.", op.Description)
	assert.Equal(t, "me.get", op.OperationID)
	assert.Equal(t, []string{"User", "Internal"}, op.Tags)
	assert.True(t, op.Deprecated)

	require.Len(t, op.Parameters, 2)
	pathParam := op.Parameters[0]
	assert.Equal(t, "organizations_id", pathParam.Name)
	assert.Equal(t, "path", pathParam.In)
	assert.Equal(t, "Encrypted organization ID.", pathParam.Description)
	assert.True(t, pathParam.Required)
	require.NotNil(t, pathParam.Schema)
	assert.Equal(t, "string", pathParam.Schema.Type)

	queryParam := op.Parameters[1]
	assert.Equal(t, "l", queryParam.Name)
	assert.Equal(t, "query", queryParam.In)
	assert.Equal(t, "Page size.", queryParam.Description)
	require.NotNil(t, queryParam.Schema)
	assert.Equal(t, "integer", queryParam.Schema.Type)
	assert.Equal(t, "int32", queryParam.Schema.Format)
	assert.Equal(t, float64(50), queryParam.Example)
	require.NotNil(t, queryParam.Explode)
	assert.True(t, *queryParam.Explode)
	assert.True(t, queryParam.AllowReserved)
	assert.Equal(t, "partner", queryParam.Extensions["x-param-audience"])
	require.Contains(t, queryParam.Examples, "default")
	assert.Equal(t, "Default page size", queryParam.Examples["default"].Summary)
	assert.Equal(t, float64(50), queryParam.Examples["default"].Value)

	require.NotNil(t, op.RequestBody)
	assert.Equal(t, "Update payload.", op.RequestBody.Description)
	assert.True(t, op.RequestBody.Required)
	reqMedia := op.RequestBody.Content["application/json"]
	require.NotNil(t, reqMedia)
	require.NotNil(t, reqMedia.Schema)
	assert.Equal(t, "object", reqMedia.Schema.Type)
	assert.Equal(t, []string{"name"}, reqMedia.Schema.Required)
	assert.Equal(t, "string", reqMedia.Schema.Properties["name"].Type)
	assert.Equal(t, map[string]any{"name": "Alice"}, reqMedia.Example)

	require.Contains(t, op.Responses, "200")
	resp200 := op.Responses["200"]
	assert.Equal(t, "Current user profile.", resp200.Description)
	require.Contains(t, resp200.Content, "application/json")
	assert.Equal(t, "object", resp200.Content["application/json"].Schema.Type)
	require.Contains(t, resp200.Content["application/json"].Examples, "success")
	assert.Equal(t, "Successful response", resp200.Content["application/json"].Examples["success"].Summary)
	assert.Equal(t, map[string]any{"id": "usr_1"}, resp200.Content["application/json"].Examples["success"].Value)
	require.Contains(t, resp200.Headers, "X-Request-ID")
	assert.Equal(t, "Request trace ID.", resp200.Headers["X-Request-ID"].Description)
	assert.True(t, resp200.Headers["X-Request-ID"].Required)
	assert.True(t, resp200.Headers["X-Request-ID"].Deprecated)
	assert.True(t, resp200.Headers["X-Request-ID"].AllowEmptyValue)
	assert.True(t, resp200.Headers["X-Request-ID"].AllowReserved)
	assert.Equal(t, "simple", resp200.Headers["X-Request-ID"].Style)
	require.NotNil(t, resp200.Headers["X-Request-ID"].Explode)
	assert.False(t, *resp200.Headers["X-Request-ID"].Explode)
	assert.Equal(t, "req_123", resp200.Headers["X-Request-ID"].Example)
	require.Contains(t, resp200.Headers["X-Request-ID"].Examples, "default")
	assert.Equal(t, "Request ID", resp200.Headers["X-Request-ID"].Examples["default"].Summary)
	require.Contains(t, resp200.Headers["X-Request-ID"].Content, "application/json")
	require.Contains(t, resp200.Links, "nextOperation")
	link := resp200.Links["nextOperation"]
	assert.Equal(t, "users.list", link.OperationID)
	assert.Equal(t, map[string]any{"id": "$response.body#/id"}, link.Parameters)
	assert.Equal(t, map[string]any{"cursor": "$response.body#/nextCursor"}, link.RequestBody)
	require.NotNil(t, link.Server)
	assert.Equal(t, "https://api.example.com", link.Server.URL)
	assert.Equal(t, "public", link.Extensions["x-link-tier"])

	require.Contains(t, op.Responses, "400")
	assert.Equal(t, "Invalid request.", op.Responses["400"].Description)
	require.Contains(t, op.Responses["400"].Content, "application/json")
	require.Contains(t, op.Responses["400"].Content["application/json"].Examples, "rich")
	richExample := op.Responses["400"].Content["application/json"].Examples["rich"]
	assert.Equal(t, "Bad request", richExample.Summary)
	assert.Equal(t, "Detailed error", richExample.Description)
	assert.Equal(t, map[string]any{"message": "bad request"}, richExample.Value)
	assert.Equal(t, "goai", richExample.Extensions["x-origin"])

	require.NotNil(t, op.Security)
	require.Len(t, *op.Security, 2)
	assert.Equal(t, []string{"profile", "email"}, (*op.Security)[0]["OAuth2"])
	assert.Contains(t, (*op.Security)[1], "ApiKey")
	assert.Empty(t, (*op.Security)[1]["ApiKey"])
	require.Len(t, op.Servers, 1)
	assert.Equal(t, "https://api.example.com", op.Servers[0].URL)
	assert.Equal(t, "Production API", op.Servers[0].Description)
	require.NotNil(t, op.ExternalDocs)
	assert.Equal(t, "https://example.com/docs/me", op.ExternalDocs.URL)
	assert.Equal(t, "User docs", op.ExternalDocs.Description)
	require.Contains(t, op.Callbacks, "onEvent")
	assert.Equal(t, "Callback accepted.", op.Callbacks["onEvent"]["{$request.body#/callbackUrl}"].Post.Responses["200"].Description)
	assert.Equal(t, "internal", op.Extensions["x-operation-tier"])
}

func TestParseOpenAPIDocCommentKeepsMultipleEndpointDirectives(t *testing.T) {
	text := `
@goai.endpoint GET /api/v1/items/{items_id}
@goai.endpoint GET /mgmt/v1/items/{items_id}
@goai.endpoint.param GET /api/v1/items/{items_id} path items_id string required "Item ID."
@goai.summary Get item
`

	doc, ok := _ParseOpenAPIDocCommentWithContext(text, "Get", nil)
	require.True(t, ok)
	require.NotNil(t, doc)

	assert.Equal(t, OperationEndpoint{Method: "GET", Path: "/mgmt/v1/items/{items_id}"}, doc.Endpoint)
	assert.Equal(t, []OperationEndpoint{
		{Method: "GET", Path: "/api/v1/items/{items_id}"},
		{Method: "GET", Path: "/mgmt/v1/items/{items_id}"},
	}, doc.Endpoints)
	require.Len(t, doc.EndpointOperations, 1)
	assert.Equal(t, OperationEndpoint{Method: "GET", Path: "/api/v1/items/{items_id}"}, doc.EndpointOperations[0].Endpoint)
	require.Len(t, doc.EndpointOperations[0].Operation.Parameters, 1)
	assert.Equal(t, "items_id", doc.EndpointOperations[0].Operation.Parameters[0].Name)
}

func TestParseOpenAPIDocCommentIgnoresInvalidEndpointScopedDirective(t *testing.T) {
	text := `
@goai.endpoint.unknown GET /ghost ignored
@goai.summary Ghost operation
`

	doc, ok := _ParseOpenAPIDocCommentWithContext(text, "Get", nil)
	require.True(t, ok)
	require.NotNil(t, doc)

	assert.Empty(t, doc.Endpoints)
	assert.Empty(t, doc.EndpointOperations)
	assert.Equal(t, "Ghost operation", doc.Operation.Summary)
}

func TestParseOpenAPIDocCommentExtractsEndpointScopedOperationDirectives(t *testing.T) {
	text := `
@goai.endpoint POST /items/{items_id}
@goai.endpoint.summary POST /items/{items_id} Create item
@goai.endpoint.description POST /items/{items_id} Creates an item.
@goai.endpoint.tag POST /items/{items_id} ScopedItems
@goai.endpoint.security POST /items/{items_id} OAuth2 items:write
@goai.endpoint.requestBody POST /items/{items_id} required application/json object "Payload."
@goai.endpoint.response POST /items/{items_id} 201 "Created" mediaType=application/json type=object
`

	doc, ok := _ParseOpenAPIDocCommentWithContext(text, "Create", nil)
	require.True(t, ok)
	require.NotNil(t, doc)
	require.Len(t, doc.EndpointOperations, 1)

	op := doc.EndpointOperations[0].Operation
	assert.Equal(t, "Create item", op.Summary)
	assert.Equal(t, "Creates an item.", op.Description)
	assert.Equal(t, []string{"ScopedItems"}, op.Tags)
	require.NotNil(t, op.Security)
	assert.Equal(t, []map[string][]string{{"OAuth2": {"items:write"}}}, *op.Security)
	require.NotNil(t, op.RequestBody)
	assert.True(t, op.RequestBody.Required)
	assert.Equal(t, "Payload.", op.RequestBody.Description)
	require.Contains(t, op.RequestBody.Content, "application/json")
	assert.Equal(t, "object", op.RequestBody.Content["application/json"].Schema.Type)
	require.Contains(t, op.Responses, "201")
	assert.Equal(t, "Created", op.Responses["201"].Description)
	require.Contains(t, op.Responses["201"].Content, "application/json")
	assert.Equal(t, "object", op.Responses["201"].Content["application/json"].Schema.Type)
}

func TestParseOpenAPIDocCommentExtractsEndpointIndexedOperationDirectives(t *testing.T) {
	text := `
@goai.endpoint GET /items/{items_id}/details
@goai.endpoint GET /items/{items_id}
@goai.summary Shared item
@goai.description Shared item description.
@goai.summary[0] Get item details
@goai.description[0] Returns item details.
@goai.description[0] Includes detail-only fields.
@goai.param[0] query include_audit boolean optional "Include audit fields."
@goai.response[0] 400 "Bad Request" mediaType=application/json type=object
@goai.response.description[0] 400 Detail validation failed.
@goai.tag[0] ItemDetails
@goai.summary[1] Get item
@goai.description[1] Returns the base item.
@goai.response[1] 200 "OK" mediaType=application/json type=object
@goai.security[1] OAuth2 items:read
@goai.endpoint.summary GET /items/{items_id} Get item by path
`

	doc, ok := _ParseOpenAPIDocCommentWithContext(text, "Get", nil)
	require.True(t, ok)
	require.NotNil(t, doc)
	require.Len(t, doc.EndpointOperations, 2)

	first := doc.EndpointOperations[0]
	assert.Equal(t, OperationEndpoint{Method: "GET", Path: "/items/{items_id}/details"}, first.Endpoint)
	assert.Equal(t, "Get item details", first.Operation.Summary)
	assert.Equal(t, "Returns item details.\nIncludes detail-only fields.", first.Operation.Description)
	assert.Equal(t, []string{"ItemDetails"}, first.Operation.Tags)
	assert.Equal(t, "Include audit fields.", _FindParameter(t, first.Operation.Parameters, "query", "include_audit").Description)
	require.Contains(t, first.Operation.Responses, "400")
	assert.Equal(t, "Bad Request\nDetail validation failed.", first.Operation.Responses["400"].Description)

	second := doc.EndpointOperations[1]
	assert.Equal(t, OperationEndpoint{Method: "GET", Path: "/items/{items_id}"}, second.Endpoint)
	assert.Equal(t, "Get item by path", second.Operation.Summary)
	assert.Equal(t, "Returns the base item.", second.Operation.Description)
	require.Contains(t, second.Operation.Responses, "200")
	assert.Equal(t, "OK", second.Operation.Responses["200"].Description)
	require.NotNil(t, second.Operation.Security)
	assert.Equal(t, []map[string][]string{{"OAuth2": {"items:read"}}}, *second.Operation.Security)
}

func TestParseOpenAPIDocCommentIgnoresOutOfRangeEndpointIndexedDirective(t *testing.T) {
	text := `
@goai.endpoint GET /items/{items_id}
@goai.summary Shared item
@goai.summary[1] Missing endpoint
`

	doc, ok := _ParseOpenAPIDocCommentWithContext(text, "Get", nil)
	require.True(t, ok)
	require.NotNil(t, doc)
	assert.Equal(t, "Shared item", doc.Operation.Summary)
	assert.Empty(t, doc.EndpointOperations)
}

func TestDefaultOperationDocExtractorReadsNamespacedDirectives(t *testing.T) {
	extractor := DefaultOperationDocExtractor()

	doc, ok := extractor(&_DocstringTestHandler{}, "Get")
	require.True(t, ok)
	require.NotNil(t, doc)

	assert.Equal(t, "GET", doc.Endpoint.Method)
	assert.Equal(t, "/items/{id}", doc.Endpoint.Path)
	assert.Equal(t, "Runtime extracted user", doc.Operation.Summary)
	assert.Equal(t, "Loaded through the default AST extractor.", doc.Operation.Description)
	require.Len(t, doc.Operation.Parameters, 1)
	assert.Equal(t, "q", doc.Operation.Parameters[0].Name)
	assert.Equal(t, "query", doc.Operation.Parameters[0].In)
	assert.Equal(t, "Runtime query.", doc.Operation.Parameters[0].Description)
}

func TestDefaultOperationDocExtractorReadsHandlerStructDirectives(t *testing.T) {
	extractor := DefaultOperationDocExtractor()

	doc, ok := extractor(&_DocstringSpecHandler{}, "Get")
	require.True(t, ok)
	require.NotNil(t, doc)

	assert.Equal(t, "GET", doc.Endpoint.Method)
	assert.Equal(t, "/orgs", doc.Endpoint.Path)
	assert.Equal(t, "List organizations", doc.Operation.Summary)
	assert.Equal(t, []string{"Organization"}, doc.Operation.Tags)
	require.NotNil(t, doc.Operation.Security)
	require.Len(t, *doc.Operation.Security, 1)
	assert.Equal(t, []string{"read"}, (*doc.Operation.Security)[0]["OrganizationToken"])
}

func TestDefaultOperationDocExtractorDeduplicatesRepeatedTags(t *testing.T) {
	extractor := DefaultOperationDocExtractor()

	doc, ok := extractor(&_DocstringTagOverrideHandler{}, "Get")
	require.True(t, ok)
	require.NotNil(t, doc)

	assert.Equal(t, []string{"Organization"}, doc.Operation.Tags)
}

func TestDefaultOperationDocExtractorMethodTagsOverrideHandlerTags(t *testing.T) {
	extractor := DefaultOperationDocExtractor()

	doc, ok := extractor(&_DocstringTagOverrideHandler{}, "Post")
	require.True(t, ok)
	require.NotNil(t, doc)

	assert.Equal(t, []string{"Management"}, doc.Operation.Tags)
}

func TestDefaultOperationDocExtractorKeepsEndpointMethodLocal(t *testing.T) {
	extractor := DefaultOperationDocExtractor()

	doc, ok := extractor(&_DocstringEndpointOnStructHandler{}, "Get")
	require.True(t, ok)
	require.NotNil(t, doc)

	assert.Empty(t, doc.Endpoint.Method)
	assert.Empty(t, doc.Endpoint.Path)
	assert.Equal(t, []string{"StructOnly"}, doc.Operation.Tags)
}

func TestBuildOperationUsesDocstringResponseSchemaType(t *testing.T) {
	handler := &_DocstringSchemaHandler{}
	doc := Build([]OperationCandidate{
		{
			Path:          "/schema",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
	}, nil, BuildOptions{
		OperationDocExtractor: DefaultOperationDocExtractor(),
	})

	op := doc.Paths["/schema"].Get
	require.NotNil(t, op)
	resp200 := op.Responses["200"]
	require.NotNil(t, resp200)
	mt := resp200.Content["application/json"]
	require.NotNil(t, mt)
	require.NotNil(t, mt.Schema)
	require.NotEmpty(t, mt.Schema.Ref)

	componentName := strings.TrimPrefix(mt.Schema.Ref, "#/components/schemas/")
	schema := doc.Components.Schemas[componentName]
	require.NotNil(t, schema)
	assert.Equal(t, "object", schema.Type)
	require.Contains(t, schema.Properties, "id")
	assert.Equal(t, "string", schema.Properties["id"].Type)
	require.Contains(t, schema.Properties, "name")
	assert.Equal(t, "Organization name", schema.Properties["name"].Description)
	assert.NotContains(t, schema.Required, "name")
}

func TestBuildOperationUsesDocstringSchemaTypeAcrossSchemaHolders(t *testing.T) {
	handler := &_DocstringSchemaHandler{}
	doc := Build([]OperationCandidate{
		{
			Path:          "/schema",
			Method:        "POST",
			Handler:       handler,
			HandlerMethod: "Post",
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return _ParseOpenAPIDocCommentWithContext(`
@goai.endpoint POST /schema
@goai.param query filter object optional "Filter." schemaType=_DocstringSchemaResponse
@goai.requestBody required application/json object "Payload." schemaType=_DocstringSchemaResponse
@goai.response 201 "Created." goType=_DocstringSchemaResponse
@goai.header 400 X-Error object "Error metadata." schemaType=_DocstringSchemaResponse
`, methodName, &_DocParseContext{
				_SchemaBuilder: _DocstringPackageASTBuilder(t),
			})
		},
	})

	op := doc.Paths["/schema"].Post
	require.NotNil(t, op)

	param := _FindParameter(t, op.Parameters, "query", "filter")
	require.NotNil(t, param.Schema)
	assert.True(t, strings.HasPrefix(param.Schema.Ref, "#/components/schemas/"))

	require.NotNil(t, op.RequestBody)
	reqMT := op.RequestBody.Content["application/json"]
	require.NotNil(t, reqMT)
	require.NotNil(t, reqMT.Schema)
	assert.Equal(t, param.Schema.Ref, reqMT.Schema.Ref)

	resp201 := op.Responses["201"]
	require.NotNil(t, resp201)
	respMT := resp201.Content["application/json"]
	require.NotNil(t, respMT)
	require.NotNil(t, respMT.Schema)
	assert.Equal(t, param.Schema.Ref, respMT.Schema.Ref)

	resp400 := op.Responses["400"]
	require.NotNil(t, resp400)
	header := resp400.Headers["X-Error"]
	require.NotNil(t, header)
	require.NotNil(t, header.Schema)
	assert.Equal(t, param.Schema.Ref, header.Schema.Ref)

	componentName := strings.TrimPrefix(param.Schema.Ref, "#/components/schemas/")
	require.Contains(t, doc.Components.Schemas, componentName)
}

func TestBuildOperationUsesDocstringSchemaNameFromTypeDoc(t *testing.T) {
	handler := &_DocstringSchemaHandler{}
	doc := Build([]OperationCandidate{
		{
			Path:          "/schema",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return _ParseOpenAPIDocCommentWithContext(`
@goai.endpoint GET /schema
@goai.response 200 "Named response." schemaType=_DocstringCustomNameResponse
`, methodName, &_DocParseContext{
				_SchemaBuilder: _DocstringPackageASTBuilder(t),
			})
		},
	})

	op := doc.Paths["/schema"].Get
	require.NotNil(t, op)
	mt := op.Responses["200"].Content["application/json"]
	require.NotNil(t, mt)
	require.NotNil(t, mt.Schema)
	assert.Equal(t, "#/components/schemas/PublicDocstringResponse", mt.Schema.Ref)

	schema := doc.Components.Schemas["PublicDocstringResponse"]
	require.NotNil(t, schema)
	require.Contains(t, schema.Properties, "id")
}

func TestBuildOperationUsesDocstringGenericSchemaType(t *testing.T) {
	handler := &_DocstringSchemaHandler{}
	doc := Build([]OperationCandidate{
		{
			Path:          "/schema",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return _ParseOpenAPIDocCommentWithContext(`
@goai.endpoint GET /schema
@goai.response 200 "Paged response." schemaType=_DocstringPage[_DocstringSchemaResponse]
`, methodName, &_DocParseContext{
				_SchemaBuilder: _DocstringPackageASTBuilder(t),
			})
		},
	})

	op := doc.Paths["/schema"].Get
	require.NotNil(t, op)
	mt := op.Responses["200"].Content["application/json"]
	require.NotNil(t, mt)
	require.NotNil(t, mt.Schema)
	require.NotEmpty(t, mt.Schema.Ref)

	pageName := strings.TrimPrefix(mt.Schema.Ref, "#/components/schemas/")
	pageSchema := doc.Components.Schemas[pageName]
	require.NotNil(t, pageSchema)
	require.Contains(t, pageSchema.Properties, "data")
	dataSchema := pageSchema.Properties["data"]
	require.NotNil(t, dataSchema)
	require.NotEmpty(t, dataSchema.Ref)

	itemName := strings.TrimPrefix(dataSchema.Ref, "#/components/schemas/")
	require.Contains(t, doc.Components.Schemas, itemName)
	require.Contains(t, pageSchema.Properties, "items")
	require.NotNil(t, pageSchema.Properties["items"].Items)
	assert.Equal(t, dataSchema.Ref, pageSchema.Properties["items"].Items.Ref)
}

func TestBuildOperationUsesDocstringForwardedGenericSchemaType(t *testing.T) {
	handler := &_DocstringSchemaHandler{}
	doc := Build([]OperationCandidate{
		{
			Path:          "/schema",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return _ParseOpenAPIDocCommentWithContext(`
@goai.endpoint GET /schema
@goai.response 200 "Envelope response." schemaType=_DocstringEnvelope[_DocstringSchemaResponse]
`, methodName, &_DocParseContext{
				_SchemaBuilder: _DocstringPackageASTBuilder(t),
			})
		},
	})

	op := doc.Paths["/schema"].Get
	require.NotNil(t, op)
	mt := op.Responses["200"].Content["application/json"]
	require.NotNil(t, mt)
	require.NotNil(t, mt.Schema)
	require.NotEmpty(t, mt.Schema.Ref)

	envelopeName := strings.TrimPrefix(mt.Schema.Ref, "#/components/schemas/")
	envelopeSchema := doc.Components.Schemas[envelopeName]
	require.NotNil(t, envelopeSchema)
	pageSchemaRef := envelopeSchema.Properties["page"].Ref
	require.NotEmpty(t, pageSchemaRef)

	pageName := strings.TrimPrefix(pageSchemaRef, "#/components/schemas/")
	pageSchema := doc.Components.Schemas[pageName]
	require.NotNil(t, pageSchema)
	dataSchema := pageSchema.Properties["data"]
	require.NotNil(t, dataSchema)
	require.NotEmpty(t, dataSchema.Ref)
	assert.NotContains(t, dataSchema.Ref, ".T")
}

func TestBuildOperationUsesDocstringImportedSchemaType(t *testing.T) {
	handler := &_DocstringSchemaHandler{}
	doc := Build([]OperationCandidate{
		{
			Path:          "/schema",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return _ParseOpenAPIDocCommentWithContext(`
@goai.endpoint GET /schema
@goai.response 200 "Imported response." schemaType=docschemafixture.SharedResponse
`, methodName, &_DocParseContext{
				_SchemaBuilder: _DocstringPackageASTBuilder(t),
			})
		},
	})

	op := doc.Paths["/schema"].Get
	require.NotNil(t, op)
	mt := op.Responses["200"].Content["application/json"]
	require.NotNil(t, mt)
	require.NotNil(t, mt.Schema)
	assert.Equal(t, "#/components/schemas/github.com.yetiz-org.gone.goai.internal.testfixtures.docschemafixture.SharedResponse", mt.Schema.Ref)

	schema := doc.Components.Schemas["github.com.yetiz-org.gone.goai.internal.testfixtures.docschemafixture.SharedResponse"]
	require.NotNil(t, schema)
	require.Contains(t, schema.Properties, "id")
	require.Contains(t, schema.Properties, "source")
}

func TestBuildOperationUsesDocstringImportedDefaultErrorResponseSchemaMetadata(t *testing.T) {
	handler := &_DocstringSchemaHandler{}
	schemaBuilder := _DocstringPackageASTBuilderFromSource(t, `package docstringsource

import "github.com/yetiz-org/gone/erresponse"

type Handler struct{}
`)

	doc := Build([]OperationCandidate{
		{
			Path:          "/schema",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return _ParseOpenAPIDocCommentWithContext(`
@goai.endpoint GET /schema
@goai.response 401 "Unauthorized." schemaType=erresponse.DefaultErrorResponse
`, methodName, &_DocParseContext{
				_SchemaBuilder: schemaBuilder,
			})
		},
	})

	op := doc.Paths["/schema"].Get
	require.NotNil(t, op)
	mt := op.Responses["401"].Content["application/json"]
	require.NotNil(t, mt)
	require.NotNil(t, mt.Schema)
	assert.Equal(t, "#/components/schemas/erresponse.DefaultErrorResponse", mt.Schema.Ref)

	schema := doc.Components.Schemas["erresponse.DefaultErrorResponse"]
	require.NotNil(t, schema)
	statusCode := schema.Properties["status_code"]
	require.NotNil(t, statusCode)
	assert.Equal(t, "HTTP status code", statusCode.Description)
	assert.Equal(t, int64(401), statusCode.Example)

	errorName := schema.Properties["error"]
	require.NotNil(t, errorName)
	assert.Equal(t, "Error code", errorName.Description)
	assert.Equal(t, "invalid_token", errorName.Example)
}

func TestBuildOperationUsesDocOnlySchemaTypeImportFromSiblingPackageFile(t *testing.T) {
	handler := &_DocstringSchemaHandler{}

	fset := token.NewFileSet()
	primary, err := parser.ParseFile(fset, "handler.go", `package docstringsource

type Handler struct{}
`, parser.ParseComments)
	require.NoError(t, err)

	sibling, err := parser.ParseFile(fset, "errors.go", `package docstringsource

import "github.com/yetiz-org/gone/erresponse"

var _ = erresponse.ServerError
`, parser.ParseComments)
	require.NoError(t, err)

	schemaBuilder := _NewASTSchemaBuilderWithPrimaryFile(
		[]*ast.File{primary, sibling},
		"github.com/yetiz-org/gone/goai",
		".",
		nil,
		primary,
	)

	doc := Build([]OperationCandidate{
		{
			Path:          "/schema",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return _ParseOpenAPIDocCommentWithContext(`
@goai.endpoint GET /schema
@goai.response 401 "Unauthorized." mediaType=application/json schemaType=erresponse.DefaultErrorResponse
`, methodName, &_DocParseContext{
				_SchemaBuilder: schemaBuilder,
			})
		},
	})

	op := doc.Paths["/schema"].Get
	require.NotNil(t, op)
	mt := op.Responses["401"].Content["application/json"]
	require.NotNil(t, mt)
	require.NotNil(t, mt.Schema)
	assert.Equal(t, "#/components/schemas/erresponse.DefaultErrorResponse", mt.Schema.Ref)
	assert.Empty(t, mt.Schema.Type)
	require.Contains(t, doc.Components.Schemas, "erresponse.DefaultErrorResponse")
}

func TestSchemaFromNormalizesRawSchemaRefSiblings(t *testing.T) {
	schema := _SchemaFrom("object", map[string]string{
		"schema": `{"type":"object","properties":{"request":{"$ref":"#/components/schemas/Request","description":"Request payload"}}}`,
	})

	require.NotNil(t, schema)
	request := schema.Properties["request"]
	require.NotNil(t, request)
	assert.Empty(t, request.Ref)
	require.Len(t, request.AllOf, 1)
	assert.Equal(t, "#/components/schemas/Request", request.AllOf[0].Ref)
	assert.Equal(t, "Request payload", request.Description)
}

func TestSchemaFromDoesNotWrapRefForNoOpNullableOption(t *testing.T) {
	schema := _SchemaFrom("#/components/schemas/Request", map[string]string{
		"nullable": "false",
	})

	require.NotNil(t, schema)
	assert.Equal(t, "#/components/schemas/Request", schema.Ref)
	assert.Empty(t, schema.AllOf)
	assert.False(t, schema.Nullable)
}

func TestSchemaFromWrapsRefForOutputNullableOptionOnce(t *testing.T) {
	schema := _SchemaFrom("#/components/schemas/Request", map[string]string{
		"nullable": "true",
	})

	require.NotNil(t, schema)
	assert.Empty(t, schema.Ref)
	require.Len(t, schema.AllOf, 1)
	assert.Equal(t, "#/components/schemas/Request", schema.AllOf[0].Ref)
	assert.True(t, schema.Nullable)
}

func TestASTSchemaBuilderRecursiveEmbeddedPointers(t *testing.T) {
	for _, tc := range []struct {
		name   string
		source string
		want   string
	}{
		{name: "self", source: "type Node struct { *Node; Value string }", want: "object"},
		{name: "mutual", source: "type Node struct { *Peer; Value string }; type Peer struct { *Node; Other bool }", want: "object"},
		{name: "promoted method after cycle", source: "type Node struct { *Node; ID }; type ID struct{}; func (ID) MarshalText() ([]byte, error) { return nil, nil }", want: "string"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			builder := _ASTSchemaBuilderFromSource(t, "example.test/p", "package p\n"+tc.source)
			doc, ok := _ParseOpenAPIDocCommentWithContext("@goai.response 200 OK schemaType=Node", "Get", &_DocParseContext{_SchemaBuilder: builder})
			require.True(t, ok)
			response := doc.Operation.Responses["200"].Content["application/json"].Schema
			require.NotNil(t, response)
			component := doc.Schemas[strings.TrimPrefix(response.Ref, "#/components/schemas/")]
			require.NotNil(t, component)
			assert.Equal(t, tc.want, component.Type)
			if tc.want == "object" {
				require.Contains(t, component.Properties, "Value")
				assert.Equal(t, "string", component.Properties["Value"].Type)
			}
		})
	}
}

func TestASTSchemaBuilderUsesStringSchemaForStructPromotingTextMarshaler(t *testing.T) {
	builder := _ASTSchemaBuilderFromSource(t, "example.test/p", `package p

import "time"

// @goai.schemaName PublicTimeOfDay
type TimeOfDay struct {
	time.Time
}
`)

	schema, ok := builder._SchemaForTypeName("TimeOfDay")
	require.True(t, ok)
	assert.Equal(t, "#/components/schemas/PublicTimeOfDay", schema.Ref)

	component := builder._Components["PublicTimeOfDay"]
	require.NotNil(t, component)
	assert.Equal(t, "string", component.Type)
	assert.Empty(t, component.Format)
}

func TestASTSchemaBuilderUsesStringSchemaForStructPromotingAliasedTimeTextMarshaler(t *testing.T) {
	builder := _ASTSchemaBuilderFromSource(t, "example.test/p", `package p

import tm "time"

// @goai.schemaName PublicTimeOfDay
type TimeOfDay struct {
	tm.Time
}
`)

	schema, ok := builder._SchemaForTypeName("TimeOfDay")
	require.True(t, ok)
	assert.Equal(t, "#/components/schemas/PublicTimeOfDay", schema.Ref)

	component := builder._Components["PublicTimeOfDay"]
	require.NotNil(t, component)
	assert.Equal(t, "string", component.Type)
	assert.Empty(t, component.Format)
}

func TestASTSchemaBuilderUsesStringSchemaForTextMarshalerStruct(t *testing.T) {
	builder := _ASTSchemaBuilderFromSource(t, "example.test/p", `package p

// @goai.schemaName PublicTimeOfDay
type TimeOfDay struct{}

func (t TimeOfDay) MarshalText() ([]byte, error) {
	return []byte("00:00:00"), nil
}
`)

	schema, ok := builder._SchemaForTypeName("TimeOfDay")
	require.True(t, ok)
	assert.Equal(t, "#/components/schemas/PublicTimeOfDay", schema.Ref)

	component := builder._Components["PublicTimeOfDay"]
	require.NotNil(t, component)
	assert.Equal(t, "string", component.Type)
	assert.Empty(t, component.Format)
}

func TestASTSchemaBuilderIgnoresInvalidMarshalTextSignature(t *testing.T) {
	builder := _ASTSchemaBuilderFromSource(t, "example.test/p", `package p

// @goai.schemaName PublicID
type ID struct {
	Value string `+"`json:\"value\"`"+`
}

func (id ID) MarshalText() string {
	return id.Value
}
`)

	schema, ok := builder._SchemaForTypeName("ID")
	require.True(t, ok)
	assert.Equal(t, "#/components/schemas/PublicID", schema.Ref)

	component := builder._Components["PublicID"]
	require.NotNil(t, component)
	assert.Equal(t, "object", component.Type)
	require.Contains(t, component.Properties, "value")
	assert.Equal(t, "string", component.Properties["value"].Type)
}

func TestASTSchemaBuilderSkipsGoaiDashField(t *testing.T) {
	builder := _ASTSchemaBuilderFromSource(t, "example.test/p", `package p

// @goai.schemaName PublicSkip
type Skip struct {
	ID      string `+"`json:\"id\"`"+`
	Skipped Inner  `+"`json:\"skipped\" goai:\"-\"`"+`
	Embedded `+"`goai:\"-\"`"+`
}

type Inner struct {
	Time  string `+"`json:\"time\"`"+`
	Valid bool   `+"`json:\"valid\"`"+`
}

type Embedded struct {
	Secret string `+"`json:\"secret\"`"+`
}
`)

	schema, ok := builder._SchemaForTypeName("Skip")
	require.True(t, ok)
	assert.Equal(t, "#/components/schemas/PublicSkip", schema.Ref)

	component := builder._Components["PublicSkip"]
	require.NotNil(t, component)
	require.Contains(t, component.Properties, "id")
	assert.NotContains(t, component.Properties, "skipped")
	assert.NotContains(t, component.Required, "skipped")

	// A `goai:"-"` embedded field is skipped before flattening, so its
	// promoted fields never appear.
	assert.NotContains(t, component.Properties, "secret")

	// Skipping before _SchemaFromExpr means the field's type is never
	// registered as a component when nothing else references it.
	for name := range builder._Components {
		assert.NotContains(t, name, "Inner")
		assert.NotContains(t, name, "Embedded")
	}
}

func TestASTSchemaBuilderIgnoresMultiValueMarshalTextSignature(t *testing.T) {
	builder := _ASTSchemaBuilderFromSource(t, "example.test/p", `package p

// @goai.schemaName PublicID
type ID struct {
	Value string `+"`json:\"value\"`"+`
}

func (id ID) MarshalText() (a, b []byte, err error) {
	return nil, nil, nil
}
`)

	schema, ok := builder._SchemaForTypeName("ID")
	require.True(t, ok)
	assert.Equal(t, "#/components/schemas/PublicID", schema.Ref)

	component := builder._Components["PublicID"]
	require.NotNil(t, component)
	assert.Equal(t, "object", component.Type)
	require.Contains(t, component.Properties, "value")
	assert.Equal(t, "string", component.Properties["value"].Type)
}

func TestASTSchemaBuilderIgnoresMultiValueMarshalTextSignatureInOneResultField(t *testing.T) {
	builder := _ASTSchemaBuilderFromSource(t, "example.test/p", `package p

// @goai.schemaName PublicID
type ID struct {
	Value string `+"`json:\"value\"`"+`
}

func (id ID) MarshalText() (a, b []byte) {
	return nil, nil
}
`)

	schema, ok := builder._SchemaForTypeName("ID")
	require.True(t, ok)
	assert.Equal(t, "#/components/schemas/PublicID", schema.Ref)

	component := builder._Components["PublicID"]
	require.NotNil(t, component)
	assert.Equal(t, "object", component.Type)
	require.Contains(t, component.Properties, "value")
	assert.Equal(t, "string", component.Properties["value"].Type)
}

func TestASTSchemaBuilderUsesValueSchemaForJSONValueWrapper(t *testing.T) {
	builder := _ASTSchemaBuilderFromSource(t, "example.test/p", `package p

type Optional[T any] struct {
	Set bool
	Value *T
}

func (o *Optional[T]) UnmarshalJSON(data []byte) error {
	return nil
}
`)

	schema, ok := builder._SchemaForTypeName("Optional[string]")
	require.True(t, ok)
	assert.Equal(t, "string", schema.Type)
	assert.True(t, schema.Nullable)
	assert.Empty(t, schema.Ref)
}

func TestASTSchemaBuilderTypesEmbeddedJSONValueWrapperAsValue(t *testing.T) {
	builder := _ASTSchemaBuilderFromSource(t, "example.test/p", "package p\n"+
		"import \"github.com/yetiz-org/gone/goai/internal/testfixtures/embedfixture\"\n"+
		"type W struct { Set bool; Value string `json:\"value\"` }\n"+
		"func (w *W) UnmarshalJSON(data []byte) (rtErr error) { return nil }\n"+
		"type Local struct { W }\n"+
		"type LocalPointer struct { *W }\n"+
		"type Imported struct { embedfixture.Wrapper }\n"+
		"type ImportedPointer struct { *embedfixture.Wrapper }\n"+
		"type LocalWithField struct { W; Z string `json:\"z\"` }\n"+
		"type LocalPointerWithField struct { *W; Z string `json:\"z\"` }\n"+
		"type ImportedWithField struct { embedfixture.Wrapper; Z string `json:\"z\"` }\n"+
		"type ImportedPointerWithField struct { *embedfixture.Wrapper; Z string `json:\"z\"` }\n")

	names := []string{"Local", "LocalPointer", "Imported", "ImportedPointer", "LocalWithField", "LocalPointerWithField", "ImportedWithField", "ImportedPointerWithField"}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			ref, ok := builder._SchemaForTypeName(name)
			require.True(t, ok)
			schema := builder._Components[strings.TrimPrefix(ref.Ref, "#/components/schemas/")]
			require.NotNil(t, schema)
			if !strings.HasSuffix(name, "WithField") {
				assert.Equal(t, "string", schema.Type)
				assert.True(t, schema.Nullable)
				assert.Empty(t, schema.Properties)
				assert.Empty(t, schema.Required)

				return
			}

			require.Len(t, schema.Properties, 1)
			assert.Equal(t, "string", schema.Properties["z"].Type)
			assert.Equal(t, []string{"z"}, schema.Required)
		})
	}

	// The wrapper is typed in place, so it leaves no component of its own behind.
	var components []string
	for name := range builder._Components {
		components = append(components, name[strings.LastIndex(name, ".")+1:])
	}

	assert.ElementsMatch(t, names, components)
}

func TestASTSchemaBuilderRegistersNoComponentForDroppedEmbeddedValue(t *testing.T) {
	source := "package p\n" +
		"type Inner struct { A string `json:\"a\"` }\n" +
		"type WS struct { Set bool; Value Inner `json:\"value\"` }\n" +
		"func (w *WS) UnmarshalJSON(data []byte) (rtErr error) { return nil }\n" +
		"type D1 struct { WS; Z string `json:\"z\"` }\n" +
		"type D2 struct { *WS; Z string `json:\"z\"` }\n" +
		"type D3 struct { WS }\n"

	for _, tc := range []struct {
		_Name       string
		_Components []string
	}{
		{_Name: "D1", _Components: []string{"D1"}},
		{_Name: "D2", _Components: []string{"D2"}},
		{_Name: "D3", _Components: []string{"D3", "Inner"}},
	} {
		t.Run(tc._Name, func(t *testing.T) {
			builder := _ASTSchemaBuilderFromSource(t, "example.test/p", source)
			ref, ok := builder._SchemaForTypeName(tc._Name)
			require.True(t, ok)
			schema := builder._Components[strings.TrimPrefix(ref.Ref, "#/components/schemas/")]
			require.NotNil(t, schema)
			if tc._Name == "D3" {
				assert.True(t, schema.Nullable)
				require.Len(t, schema.AllOf, 1)
				assert.Equal(t, "#/components/schemas/p.Inner", schema.AllOf[0].Ref)
			} else {
				require.Len(t, schema.Properties, 1)
				assert.Contains(t, schema.Properties, "z")
				assert.Equal(t, []string{"z"}, schema.Required)
			}

			var components []string
			for name := range builder._Components {
				components = append(components, name[strings.LastIndex(name, ".")+1:])
			}

			assert.ElementsMatch(t, tc._Components, components)
		})
	}
}

func TestASTSchemaBuilderDoesNotRequireJSONValueWrapperFields(t *testing.T) {
	builder := _ASTSchemaBuilderFromSource(t, "example.test/p", `package p

type Optional[T any] struct {
	Set bool
	Value *T
}

func (o *Optional[T]) UnmarshalJSON(data []byte) error {
	return nil
}

// @goai.schemaName PublicPatchRequest
type PatchRequest struct {
	Name Optional[string] `+"`json:\"name\"`"+`
	Count Optional[int] `+"`json:\"count\"`"+`
}
`)

	schema, ok := builder._SchemaForTypeName("PatchRequest")
	require.True(t, ok)
	assert.Equal(t, "#/components/schemas/PublicPatchRequest", schema.Ref)

	component := builder._Components["PublicPatchRequest"]
	require.NotNil(t, component)
	assert.Empty(t, component.Required)
	require.Contains(t, component.Properties, "name")
	assert.Equal(t, "string", component.Properties["name"].Type)
	assert.True(t, component.Properties["name"].Nullable)
	require.Contains(t, component.Properties, "count")
	assert.Equal(t, "integer", component.Properties["count"].Type)
	assert.True(t, component.Properties["count"].Nullable)
}

func TestASTSchemaBuilderIgnoresInvalidUnmarshalJSONSignature(t *testing.T) {
	builder := _ASTSchemaBuilderFromSource(t, "example.test/p", `package p

// @goai.schemaName PublicOptional
type Optional[T any] struct {
	Set bool
	Value *T `+"`json:\"value\"`"+`
}

func (o *Optional[T]) UnmarshalJSON() error {
	return nil
}
`)

	schema, ok := builder._SchemaForTypeName("Optional[string]")
	require.True(t, ok)
	assert.Equal(t, "#/components/schemas/PublicOptional.string", schema.Ref)

	component := builder._Components["PublicOptional.string"]
	require.NotNil(t, component)
	assert.Equal(t, "object", component.Type)
	require.Contains(t, component.Properties, "value")
	assert.Equal(t, "string", component.Properties["value"].Type)
}

func TestASTSchemaBuilderIgnoresMultiValueUnmarshalJSONSignature(t *testing.T) {
	builder := _ASTSchemaBuilderFromSource(t, "example.test/p", `package p

// @goai.schemaName PublicOptional
type Optional[T any] struct {
	Set bool
	Value *T `+"`json:\"value\"`"+`
}

func (o *Optional[T]) UnmarshalJSON(a, b []byte) error {
	return nil
}
`)

	schema, ok := builder._SchemaForTypeName("Optional[string]")
	require.True(t, ok)
	assert.Equal(t, "#/components/schemas/PublicOptional.string", schema.Ref)

	component := builder._Components["PublicOptional.string"]
	require.NotNil(t, component)
	assert.Equal(t, "object", component.Type)
	require.Contains(t, component.Properties, "value")
	assert.Equal(t, "string", component.Properties["value"].Type)
}

func TestBuildOperationUsesDocstringAliasImportedGenericSchemaType(t *testing.T) {
	handler := &_DocstringSchemaHandler{}
	doc := Build([]OperationCandidate{
		{
			Path:          "/schema",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return _ParseOpenAPIDocCommentWithContext(`
@goai.endpoint GET /schema
@goai.response 200 "Alias imported generic response." schemaType=aliasschema.Page[aliasschema.SharedResponse]
`, methodName, &_DocParseContext{
				_SchemaBuilder: _DocstringPackageASTBuilder(t),
			})
		},
	})

	op := doc.Paths["/schema"].Get
	require.NotNil(t, op)
	mt := op.Responses["200"].Content["application/json"]
	require.NotNil(t, mt)
	require.NotNil(t, mt.Schema)
	require.NotEmpty(t, mt.Schema.Ref)

	pageName := strings.TrimPrefix(mt.Schema.Ref, "#/components/schemas/")
	pageSchema := doc.Components.Schemas[pageName]
	require.NotNil(t, pageSchema)
	dataSchema := pageSchema.Properties["data"]
	require.NotNil(t, dataSchema)
	assert.Equal(t, "#/components/schemas/github.com.yetiz-org.gone.goai.internal.testfixtures.docaliasschema.SharedResponse", dataSchema.Ref)

	schema := doc.Components.Schemas["github.com.yetiz-org.gone.goai.internal.testfixtures.docaliasschema.SharedResponse"]
	require.NotNil(t, schema)
	require.Contains(t, schema.Properties, "id")
}

func TestBuildOperationUsesDocstringAliasToImportedSchemaType(t *testing.T) {
	handler := &_DocstringSchemaHandler{}
	doc := Build([]OperationCandidate{
		{
			Path:          "/schema",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return _ParseOpenAPIDocCommentWithContext(`
@goai.endpoint GET /schema
@goai.response 200 "Alias response." schemaType=_DocstringAliasResponse
`, methodName, &_DocParseContext{
				_SchemaBuilder: _DocstringPackageASTBuilder(t),
			})
		},
	})

	op := doc.Paths["/schema"].Get
	require.NotNil(t, op)
	mt := op.Responses["200"].Content["application/json"]
	require.NotNil(t, mt)
	require.NotNil(t, mt.Schema)
	assert.Equal(t, "#/components/schemas/github.com.yetiz-org.gone.goai.internal.testfixtures.docschemafixture.SharedResponse", mt.Schema.Ref)

	schema := doc.Components.Schemas["github.com.yetiz-org.gone.goai.internal.testfixtures.docschemafixture.SharedResponse"]
	require.NotNil(t, schema)
	require.Contains(t, schema.Properties, "id")
	require.Contains(t, schema.Properties, "source")
}

func TestBuildOperationUsesDocstringImportedSchemaTypeWithSameShortPackageName(t *testing.T) {
	handler := &_DocstringSchemaHandler{}
	doc := Build([]OperationCandidate{
		{
			Path:          "/schema",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return _ParseOpenAPIDocCommentWithContext(`
@goai.endpoint GET /schema
@goai.requestBody required application/json object "First user." schemaType=firstmodels.User
@goai.response 200 "Second user." schemaType=secondmodels.User
`, methodName, &_DocParseContext{
				_SchemaBuilder: _DocstringPackageASTBuilder(t),
			})
		},
	})

	firstName := "github.com.yetiz-org.gone.goai.internal.testfixtures.collision.first.models.User"
	secondName := "github.com.yetiz-org.gone.goai.internal.testfixtures.collision.second.models.User"
	require.Contains(t, doc.Components.Schemas, firstName)
	require.Contains(t, doc.Components.Schemas, secondName)
	assert.Contains(t, doc.Components.Schemas[firstName].Properties, "first_id")
	assert.Contains(t, doc.Components.Schemas[secondName].Properties, "second_id")

	op := doc.Paths["/schema"].Get
	require.NotNil(t, op)
	reqMT := op.RequestBody.Content["application/json"]
	require.NotNil(t, reqMT)
	assert.Equal(t, "#/components/schemas/"+firstName, reqMT.Schema.Ref)

	respMT := op.Responses["200"].Content["application/json"]
	require.NotNil(t, respMT)
	assert.Equal(t, "#/components/schemas/"+secondName, respMT.Schema.Ref)
}

func TestBuildOperationDoesNotGuessPackageNameWhenAliasMissing(t *testing.T) {
	handler := &_DocstringSchemaHandler{}
	doc := Build([]OperationCandidate{
		{
			Path:          "/schema",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return _ParseOpenAPIDocCommentWithContext(`
@goai.endpoint GET /schema
@goai.response 200 "Unknown alias." schemaType=models.User
`, methodName, &_DocParseContext{
				_SchemaBuilder: _DocstringPackageASTBuilder(t),
			})
		},
	})

	op := doc.Paths["/schema"].Get
	require.NotNil(t, op)
	mt := op.Responses["200"].Content["application/json"]
	require.NotNil(t, mt)
	require.NotNil(t, mt.Schema)
	assert.Empty(t, mt.Schema.Ref)
	assert.Equal(t, "models.User", mt.Schema.Type)
}

func TestDocstringSchemaTypeDoesNotResolveCurrentPackageSelector(t *testing.T) {
	builder := _ASTSchemaBuilderFromSource(t, "example.test/models", `package models

type User struct {
	ID string `+"`json:\"id\"`"+`
}
`)

	schema, ok := builder._SchemaForTypeName("models.User")

	assert.False(t, ok)
	assert.Nil(t, schema)
}

func TestDocstringSchemaTypeRespectsTimeImportAlias(t *testing.T) {
	builder := _DocstringPackageASTBuilderFromSource(t, `package goai

import time "github.com/yetiz-org/gone/goai/internal/testfixtures/timeshadow"
`)

	schema, ok := builder._SchemaForTypeName("time.Time")

	require.True(t, ok)
	require.NotNil(t, schema)
	assert.Equal(t, "#/components/schemas/github.com.yetiz-org.gone.goai.internal.testfixtures.timeshadow.Time", schema.Ref)
	component := builder._Components["github.com.yetiz-org.gone.goai.internal.testfixtures.timeshadow.Time"]
	require.NotNil(t, component)
	assert.Contains(t, component.Properties, "value")
}

func TestDocstringSchemaTypeUsesDeclaredPackageNameForUnaliasedImport(t *testing.T) {
	builder := _DocstringPackageASTBuilderFromSource(t, `package goai

import "github.com/yetiz-org/gone/goai/internal/testfixtures/pkgname/schema-v1"
`)

	schema, ok := builder._SchemaForTypeName("schema.User")

	require.True(t, ok)
	require.NotNil(t, schema)
	assert.Equal(t, "#/components/schemas/github.com.yetiz-org.gone.goai.internal.testfixtures.pkgname.schema-v1.User", schema.Ref)
}

func TestDocstringImportedGenericSchemaTypeUsesImportPathInComponentName(t *testing.T) {
	first := _DocstringPackageASTBuilderFromSource(t, `package goai

import (
	models "github.com/yetiz-org/gone/goai/internal/testfixtures/collision/first/models"
	page "github.com/yetiz-org/gone/goai/internal/testfixtures/generic/page"
)
`)
	second := _DocstringPackageASTBuilderFromSource(t, `package goai

import (
	models "github.com/yetiz-org/gone/goai/internal/testfixtures/collision/second/models"
	page "github.com/yetiz-org/gone/goai/internal/testfixtures/generic/page"
)
`)

	firstSchema, ok := first._SchemaForTypeName("page.Page[models.User]")
	require.True(t, ok)
	secondSchema, ok := second._SchemaForTypeName("page.Page[models.User]")
	require.True(t, ok)

	require.NotEmpty(t, firstSchema.Ref)
	require.NotEmpty(t, secondSchema.Ref)
	assert.NotEqual(t, firstSchema.Ref, secondSchema.Ref)
	assert.Contains(t, firstSchema.Ref, "collision.first.models.User")
	assert.Contains(t, secondSchema.Ref, "collision.second.models.User")

	firstPage := first._Components[strings.TrimPrefix(firstSchema.Ref, "#/components/schemas/")]
	require.NotNil(t, firstPage)
	firstData := firstPage.Properties["data"]
	require.NotNil(t, firstData)
	assert.Contains(t, firstData.Ref, "collision.first.models.User")

	secondPage := second._Components[strings.TrimPrefix(secondSchema.Ref, "#/components/schemas/")]
	require.NotNil(t, secondPage)
	secondData := secondPage.Properties["data"]
	require.NotNil(t, secondData)
	assert.Contains(t, secondData.Ref, "collision.second.models.User")
}

func TestDocstringSourceImportAliasWinsOverInheritedSelfAlias(t *testing.T) {
	builder := _DocstringPackageASTBuilderFromSource(t, `package goai

import models "github.com/yetiz-org/gone/goai/internal/testfixtures/selfalias/box"
`)

	schema, ok := builder._SchemaForTypeName("models.Box")

	require.True(t, ok)
	require.NotNil(t, schema)
	box := builder._Components[strings.TrimPrefix(schema.Ref, "#/components/schemas/")]
	require.NotNil(t, box)
	data := box.Properties["data"]
	require.NotNil(t, data)
	assert.Contains(t, data.Ref, "collision.second.models.User")
	assert.NotContains(t, data.Ref, "selfalias.box.User")
}

func TestDocstringForwardedImportedGenericArgKeepsSourceImports(t *testing.T) {
	first := _DocstringPackageASTBuilderFromSource(t, `package goai

import (
	models "github.com/yetiz-org/gone/goai/internal/testfixtures/collision/first/models"
	outer "github.com/yetiz-org/gone/goai/internal/testfixtures/generic/outer"
)
`)
	second := _DocstringPackageASTBuilderFromSource(t, `package goai

import (
	models "github.com/yetiz-org/gone/goai/internal/testfixtures/collision/second/models"
	outer "github.com/yetiz-org/gone/goai/internal/testfixtures/generic/outer"
)
`)

	firstSchema, ok := first._SchemaForTypeName("outer.Envelope[models.User]")
	require.True(t, ok)
	secondSchema, ok := second._SchemaForTypeName("outer.Envelope[models.User]")
	require.True(t, ok)

	firstEnvelope := first._Components[strings.TrimPrefix(firstSchema.Ref, "#/components/schemas/")]
	require.NotNil(t, firstEnvelope)
	firstPageRef := firstEnvelope.Properties["page"].Ref
	require.NotEmpty(t, firstPageRef)
	firstPage := first._Components[strings.TrimPrefix(firstPageRef, "#/components/schemas/")]
	require.NotNil(t, firstPage)
	assert.Contains(t, firstPage.Properties["data"].Ref, "collision.first.models.User")

	secondEnvelope := second._Components[strings.TrimPrefix(secondSchema.Ref, "#/components/schemas/")]
	require.NotNil(t, secondEnvelope)
	secondPageRef := secondEnvelope.Properties["page"].Ref
	require.NotEmpty(t, secondPageRef)
	secondPage := second._Components[strings.TrimPrefix(secondPageRef, "#/components/schemas/")]
	require.NotNil(t, secondPage)
	assert.Contains(t, secondPage.Properties["data"].Ref, "collision.second.models.User")
}

func TestParseOpenAPIDocCommentIgnoresUnmarkedHandlerComments(t *testing.T) {
	text := `Get GET /api/v1/me
Internal note: this handler depends on token cache warming.
Do not expose this operational detail.

Query parameters:
  - debug: internal only
`

	doc, ok := _ParseOpenAPIDocComment(text, "Get")
	assert.False(t, ok)
	assert.Nil(t, doc)
}

func TestParseOpenAPIDocCommentKeepsJSONValuesWithSpacesIntact(t *testing.T) {
	text := `Get documents a JSON schema with spaces.

@goai.endpoint GET /errors
@goai.response 400 "Invalid request." mediaType=application/json schema={"type":"object","description":"bad request payload","properties":{"message":{"type":"string","example":"bad request"}}} example={"message":"bad request"}
`

	doc, ok := _ParseOpenAPIDocComment(text, "Get")
	require.True(t, ok)
	require.NotNil(t, doc)

	resp := doc.Operation.Responses["400"]
	require.NotNil(t, resp)
	mt := resp.Content["application/json"]
	require.NotNil(t, mt)
	require.NotNil(t, mt.Schema)
	assert.Equal(t, "bad request payload", mt.Schema.Description)
	assert.Equal(t, "bad request", mt.Schema.Properties["message"].Example)
	assert.Equal(t, map[string]any{"message": "bad request"}, mt.Example)
}

func TestParseOpenAPIDocCommentUnquotesJSONStringDefaultAndEnum(t *testing.T) {
	doc, ok := _ParseOpenAPIDocComment(`
@goai.param query s string optional "Sort." default="+email"
@goai.param query u string optional "Sort." default="-updated_at"
@goai.param query q string optional "Quoted." enum="a","b"
@goai.param query n integer optional "Count." default=20
@goai.param query f boolean optional "Flag." default=false
@goai.param query e string optional "Word." enum=true
@goai.param query v string optional "Version." enum=3.8,4.3
`, "Get")
	require.True(t, ok)
	params := map[string]*Parameter{}
	for _, param := range doc.Operation.Parameters {
		params[param.Name] = param
	}

	for _, name := range []string{"s", "u", "q", "n", "f", "e", "v"} {
		require.Contains(t, params, name)
		require.NotNil(t, params[name].Schema, name)
	}

	assert.Equal(t, "+email", params["s"].Schema.Default)
	assert.Equal(t, "-updated_at", params["u"].Schema.Default)
	assert.Equal(t, []any{"a", "b"}, params["q"].Schema.Enum)
	assert.Equal(t, int64(20), params["n"].Schema.Default)
	assert.Equal(t, false, params["f"].Schema.Default)
	assert.Equal(t, []any{"true"}, params["e"].Schema.Enum)
	assert.Equal(t, []any{"3.8", "4.3"}, params["v"].Schema.Enum)
}

func TestParseOpenAPIDocCommentKeepsRequestExampleBeforeRequestBody(t *testing.T) {
	text := `Post documents a request example before the request body.

@goai.endpoint POST /items
@goai.example request application/json default "Default request" {"name":"Alice"}
@goai.requestBody required application/json object "Create payload." schema={"type":"object","properties":{"name":{"type":"string"}}}
`

	doc, ok := _ParseOpenAPIDocComment(text, "Post")
	require.True(t, ok)
	require.NotNil(t, doc)
	require.NotNil(t, doc.Operation.RequestBody)

	mt := doc.Operation.RequestBody.Content["application/json"]
	require.NotNil(t, mt)
	require.NotNil(t, mt.Schema)
	assert.Equal(t, "object", mt.Schema.Type)
	require.Contains(t, mt.Examples, "default")
	assert.Equal(t, "Default request", mt.Examples["default"].Summary)
	assert.Equal(t, map[string]any{"name": "Alice"}, mt.Examples["default"].Value)
}

func TestParseOpenAPIDocCommentWrapsExampleOptionPayloadAsValue(t *testing.T) {
	text := `Post documents an example option payload.

@goai.endpoint POST /items
@goai.requestBody required application/json object "Create payload." schema={"type":"object","properties":{"name":{"type":"string"}}}
@goai.example request application/json default example={"name":"Alice"}
`

	doc, ok := _ParseOpenAPIDocComment(text, "Post")
	require.True(t, ok)
	require.NotNil(t, doc)
	require.NotNil(t, doc.Operation.RequestBody)

	mt := doc.Operation.RequestBody.Content["application/json"]
	require.NotNil(t, mt)
	require.Contains(t, mt.Examples, "default")
	assert.Equal(t, map[string]any{"name": "Alice"}, mt.Examples["default"].Value)
	assert.Empty(t, mt.Examples["default"].Extensions)
}

func TestParseOpenAPIDocCommentKeepsParamExampleBeforeParam(t *testing.T) {
	text := `Get documents a parameter example before the parameter.

@goai.endpoint GET /items/{id}
@goai.example param path id default "Default ID" "item_1"
@goai.param path id string required "Item ID." deprecated allowEmptyValue allowReserved style=simple
`

	doc, ok := _ParseOpenAPIDocComment(text, "Get")
	require.True(t, ok)
	require.NotNil(t, doc)
	require.Len(t, doc.Operation.Parameters, 1)

	param := doc.Operation.Parameters[0]
	assert.Equal(t, "id", param.Name)
	assert.Equal(t, "path", param.In)
	assert.Equal(t, "Item ID.", param.Description)
	assert.True(t, param.Required)
	assert.True(t, param.Deprecated)
	assert.True(t, param.AllowEmptyValue)
	assert.True(t, param.AllowReserved)
	assert.Equal(t, "simple", param.Style)
	require.NotNil(t, param.Schema)
	assert.Equal(t, "string", param.Schema.Type)
	require.Contains(t, param.Examples, "default")
	assert.Equal(t, "Default ID", param.Examples["default"].Summary)
	assert.Equal(t, "item_1", param.Examples["default"].Value)
}

func TestParseOpenAPIDocCommentAppendsTargetDescriptions(t *testing.T) {
	text := `Post documents multi-line descriptions on nested OpenAPI objects.

@goai.endpoint POST /items
@goai.param query q string optional "Search query."
@goai.param.description query q Supports partial matching.
@goai.param.description query q Multiple words are treated as AND.
@goai.requestBody required application/json object "Create payload."
@goai.requestBody.description Includes item metadata.
@goai.requestBody.description Unknown fields are ignored.
@goai.response 400 "Invalid request."
@goai.response.description 400 Returned when validation fails.
@goai.response.description 400 Field-level errors are included.
@goai.header 400 X-Request-ID string "Request trace ID."
@goai.header.description 400 X-Request-ID Use this value when reporting issues.
@goai.header.description 400 X-Request-ID It is stable for one request.
@goai.link 400 retry items.retry "Retry failed item."
@goai.link.description 400 retry The client may retry after fixing the payload.
@goai.example.description param query q default Query example description before value.
@goai.example param query q default "Default query" "alice"
@goai.example.description param query q default Query example description after value.
@goai.example request application/json default "Default body" {"name":"Alice"}
@goai.example.description request application/json default Body example description.
@goai.example response 400 application/json invalid "Invalid response" {"message":"bad request"}
@goai.example.description response 400 application/json invalid Shows the standard error envelope.
@goai.example.description response 400 application/json invalid The message is localized by clients.
@goai.server https://api.example.com "Production API"
@goai.server.description https://api.example.com Primary production region.
@goai.externalDocs https://docs.example.com/items "Item docs"
@goai.externalDocs.description Read before integrating item writes.
`

	doc, ok := _ParseOpenAPIDocComment(text, "Post")
	require.True(t, ok)
	require.NotNil(t, doc)

	query := _FindParameter(t, doc.Operation.Parameters, "query", "q")
	assert.Equal(t, "Search query.\nSupports partial matching.\nMultiple words are treated as AND.", query.Description)
	require.NotNil(t, doc.Operation.RequestBody)
	assert.Equal(t, "Create payload.\nIncludes item metadata.\nUnknown fields are ignored.", doc.Operation.RequestBody.Description)

	resp400 := doc.Operation.Responses["400"]
	require.NotNil(t, resp400)
	assert.Equal(t, "Invalid request.\nReturned when validation fails.\nField-level errors are included.", resp400.Description)
	header := resp400.Headers["X-Request-ID"]
	require.NotNil(t, header)
	assert.Equal(t, "Request trace ID.\nUse this value when reporting issues.\nIt is stable for one request.", header.Description)
	link := resp400.Links["retry"]
	require.NotNil(t, link)
	assert.Equal(t, "Retry failed item.\nThe client may retry after fixing the payload.", link.Description)
	paramExample := query.Examples["default"]
	require.NotNil(t, paramExample)
	assert.Equal(t, "Query example description before value.\nQuery example description after value.", paramExample.Description)
	requestExample := doc.Operation.RequestBody.Content["application/json"].Examples["default"]
	require.NotNil(t, requestExample)
	assert.Equal(t, "Body example description.", requestExample.Description)
	example := resp400.Content["application/json"].Examples["invalid"]
	require.NotNil(t, example)
	assert.Equal(t, "Shows the standard error envelope.\nThe message is localized by clients.", example.Description)

	require.Len(t, doc.Operation.Servers, 1)
	assert.Equal(t, "Production API\nPrimary production region.", doc.Operation.Servers[0].Description)
	require.NotNil(t, doc.Operation.ExternalDocs)
	assert.Equal(t, "Item docs\nRead before integrating item writes.", doc.Operation.ExternalDocs.Description)
}

func TestParseOpenAPIDocCommentKeepsDescriptionsBeforeStructuralDirectives(t *testing.T) {
	text := `Post documents descriptions before structural directives.

@goai.endpoint POST /items
@goai.param.description query q Search query preface.
@goai.param query q string optional "Search query."
@goai.requestBody.description Create payload preface.
@goai.requestBody required application/json object "Create payload."
@goai.response.description 400 Invalid request preface.
@goai.response 400 "Invalid request."
@goai.header.description 400 X-Request-ID Request trace preface.
@goai.header 400 X-Request-ID string "Request trace ID."
@goai.link.description 400 retry Retry preface.
@goai.link 400 retry items.retry "Retry failed item."
@goai.server.description https://api.example.com Production preface.
@goai.server https://api.example.com "Production API"
@goai.externalDocs.description Docs preface.
@goai.externalDocs https://docs.example.com/items "Item docs"
`

	doc, ok := _ParseOpenAPIDocComment(text, "Post")
	require.True(t, ok)
	require.NotNil(t, doc)

	query := _FindParameter(t, doc.Operation.Parameters, "query", "q")
	assert.Equal(t, "Search query preface.\nSearch query.", query.Description)
	require.NotNil(t, doc.Operation.RequestBody)
	assert.Equal(t, "Create payload preface.\nCreate payload.", doc.Operation.RequestBody.Description)

	resp400 := doc.Operation.Responses["400"]
	require.NotNil(t, resp400)
	assert.Equal(t, "Invalid request preface.\nInvalid request.", resp400.Description)
	assert.Equal(t, "Request trace preface.\nRequest trace ID.", resp400.Headers["X-Request-ID"].Description)
	assert.Equal(t, "Retry preface.\nRetry failed item.", resp400.Links["retry"].Description)
	require.Len(t, doc.Operation.Servers, 1)
	assert.Equal(t, "Production preface.\nProduction API", doc.Operation.Servers[0].Description)
	require.NotNil(t, doc.Operation.ExternalDocs)
	assert.Equal(t, "Docs preface.\nItem docs", doc.Operation.ExternalDocs.Description)
}

func TestParseOpenAPIDocCommentDoesNotDuplicateStructuralDescriptions(t *testing.T) {
	text := `Get repeats structural directives to add more content.

@goai.endpoint GET /items
@goai.response 200 "OK" mediaType=application/json type=object
@goai.response 200 "OK" mediaType=text/plain type=string
@goai.server https://api.example.com "Production API"
@goai.server https://api.example.com "Production API"
`

	doc, ok := _ParseOpenAPIDocComment(text, "Get")
	require.True(t, ok)
	require.NotNil(t, doc)

	resp200 := doc.Operation.Responses["200"]
	require.NotNil(t, resp200)
	assert.Equal(t, "OK", resp200.Description)
	require.Contains(t, resp200.Content, "application/json")
	require.Contains(t, resp200.Content, "text/plain")
	require.Len(t, doc.Operation.Servers, 1)
	assert.Equal(t, "Production API", doc.Operation.Servers[0].Description)
}

func TestDocstringCacheParsePackageHonorsBuildConstraints(t *testing.T) {
	dir := t.TempDir()
	activePath := filepath.Join(dir, "active.go")
	ignoredPath := filepath.Join(dir, "ignored.go")
	customPath := filepath.Join(dir, "custom.go")

	require.NoError(t, os.WriteFile(activePath, []byte("package p\n\ntype Active struct{}\n"), 0o644))
	require.NoError(t, os.WriteFile(ignoredPath, []byte("//go:build goai_never\n\npackage p\n\ntype Ignored struct{}\n"), 0o644))
	require.NoError(t, os.WriteFile(customPath, []byte("//go:build goai_custom\n\npackage p\n\ntype Custom struct{}\n"), 0o644))

	cache := &_DocstringCache{
		fset:     token.NewFileSet(),
		files:    map[string]*ast.File{},
		packages: map[string][]*ast.File{},
	}
	files := cache._ParsePackage(activePath, "p")
	require.Len(t, files, 1)

	builder := _NewASTSchemaBuilder(files, "example.test/p")
	assert.Contains(t, builder._TypeSpecs, "Active")
	assert.NotContains(t, builder._TypeSpecs, "Ignored")
	assert.NotContains(t, builder._TypeSpecs, "Custom")

	customCache := &_DocstringCache{
		fset:      token.NewFileSet(),
		files:     map[string]*ast.File{},
		packages:  map[string][]*ast.File{},
		buildTags: []string{"goai_custom"},
	}
	customFiles := customCache._ParsePackage(activePath, "p")
	customBuilder := _NewASTSchemaBuilder(customFiles, "example.test/p")
	assert.Contains(t, customBuilder._TypeSpecs, "Custom")
}

func TestMergeOperationDocSchemasPromotesCollidingShortComponentName(t *testing.T) {
	components := NewComponents()
	components.Schemas["models.User"] = &Schema{
		Type: "object",
		Properties: map[string]*Schema{
			"base": {Type: "string"},
		},
	}

	schemaBld := newSchemaBuilder(components)
	schemaBld.pkgOfName["models.User"] = "example.com/base/models"

	doc := &OperationDoc{
		Schemas: map[string]*Schema{
			"models.User": {
				Type: "object",
				Properties: map[string]*Schema{
					"id": {Type: "string"},
				},
			},
		},
		SchemaPackages: map[string]string{
			"models.User": "example.com/current/models",
		},
		Operation: Operation{
			Responses: map[string]*Response{
				"200": {
					Content: map[string]*MediaType{
						"application/json": {
							Schema: &Schema{Ref: "#/components/schemas/models.User"},
						},
					},
				},
			},
		},
	}

	_MergeOperationDocSchemas(schemaBld, doc)

	promotedName := "example.com.current.models.User"
	require.Contains(t, components.Schemas, promotedName)
	assert.Contains(t, components.Schemas["models.User"].Properties, "base")
	assert.Contains(t, components.Schemas[promotedName].Properties, "id")
	assert.Equal(t, "#/components/schemas/"+promotedName, doc.Operation.Responses["200"].Content["application/json"].Schema.Ref)
	assert.Equal(t, "example.com/current/models", schemaBld.pkgOfName[promotedName])
}

func TestSchemaBuilderUsesGOAISchemaName(t *testing.T) {
	components := NewComponents()
	schemaBld := newSchemaBuilder(components)

	schema := schemaBld.build(reflect.TypeOf(_CustomSchemaNameResponse{}))

	require.NotNil(t, schema)
	assert.Equal(t, "#/components/schemas/PublicCustomResponse", schema.Ref)
	require.Contains(t, components.Schemas, "PublicCustomResponse")
	assert.Contains(t, components.Schemas["PublicCustomResponse"].Properties, "id")
}

func TestBuildOperationAppliesOpenAPIDocFallbackWithoutOverridingSpec(t *testing.T) {
	Reset()
	defer Reset()

	handler := &_DocstringTestHandler{}
	Register(handler, "Get", nil, nil,
		WithSummary("Spec summary"),
		WithParam(PathParam{
			Name:        "q",
			In:          "query",
			Description: "Spec query.",
			Required:    false,
		}),
		WithSuccessDescription("Spec success."),
	)

	docOp := &OperationDoc{
		Endpoint: OperationEndpoint{Method: "GET", Path: "/items/{id}"},
		Operation: Operation{
			Summary:     "Doc summary",
			Description: "Doc description.",
			Parameters: []*Parameter{
				{
					Name:        "id",
					In:          "path",
					Description: "Doc ID.",
					Schema:      &Schema{Type: "string"},
				},
				{
					Name:        "q",
					In:          "query",
					Description: "Doc query.",
					Required:    true,
					Schema:      &Schema{Type: "string"},
					Content: map[string]*MediaType{
						"application/json": {Schema: &Schema{Type: "string"}},
					},
					AllowReserved: true,
				},
				{
					Name:        "l",
					In:          "query",
					Description: "Doc limit.",
					Schema:      &Schema{Type: "integer", Format: "int32"},
				},
			},
			Responses: map[string]*Response{
				"200": {Description: "Doc success."},
				"404": {Description: "Not found."},
			},
		},
	}

	doc := Build([]OperationCandidate{
		{
			Path:          "/items/{id}",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
			PathParams: []PathParam{
				{
					Name:        "id",
					In:          "path",
					Required:    true,
					Description: "Route ID.",
				},
			},
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return docOp, true
		},
	})

	op := doc.Paths["/items/{id}"].Get
	require.NotNil(t, op)

	assert.Equal(t, "Spec summary", op.Summary)
	assert.Equal(t, "Doc description.", op.Description)

	require.Len(t, op.Parameters, 3)
	assert.Equal(t, "Route ID.", _FindParameter(t, op.Parameters, "path", "id").Description)
	query := _FindParameter(t, op.Parameters, "query", "q")
	assert.Equal(t, "Spec query.", query.Description)
	assert.False(t, query.Required)
	assert.False(t, query.AllowReserved)
	require.NotNil(t, query.Schema)
	assert.Empty(t, query.Content)
	assert.Equal(t, "Doc limit.", _FindParameter(t, op.Parameters, "query", "l").Description)

	require.Contains(t, op.Responses, "200")
	assert.Equal(t, "Spec success.", op.Responses["200"].Description)
	require.Contains(t, op.Responses, "404")
	assert.Equal(t, "Not found.", op.Responses["404"].Description)
}

func TestBuildOperationIgnoresDocFallbackWhenEndpointDoesNotMatch(t *testing.T) {
	handler := &_DocstringTestHandler{}
	doc := Build([]OperationCandidate{
		{
			Path:          "/items/{id}",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return &OperationDoc{
				Endpoint:  OperationEndpoint{Method: "POST", Path: "/wrong"},
				Operation: Operation{Summary: "Wrong endpoint doc"},
			}, true
		},
	})

	op := doc.Paths["/items/{id}"].Get
	require.NotNil(t, op)
	assert.Empty(t, op.Summary)
}

func TestBuildOperationMatchesAnyDeclaredDocstringEndpoint(t *testing.T) {
	handler := &_DocstringTestHandler{}
	docOp := &OperationDoc{
		Endpoint: OperationEndpoint{Method: "GET", Path: "/mgmt/v1/projects/{projects_id}"},
		Endpoints: []OperationEndpoint{
			{Method: "GET", Path: "/api/v1/organizations/{organizations_id}/projects/{projects_id}"},
			{Method: "GET", Path: "/mgmt/v1/projects/{projects_id}"},
		},
		EndpointOperations: []OperationEndpointDoc{
			{
				Endpoint: OperationEndpoint{Method: "GET", Path: "/api/v1/organizations/{organizations_id}/projects/{projects_id}"},
				Operation: Operation{
					Summary:     "Get organization project",
					Description: "Returns one project in the organization scope.",
					Parameters: []*Parameter{
						{
							Name:        "organizations_id",
							In:          "path",
							Description: "Organization ID.",
							Schema:      &Schema{Type: "string"},
						},
					},
				},
			},
			{
				Endpoint: OperationEndpoint{Method: "GET", Path: "/mgmt/v1/projects/{projects_id}"},
				Operation: Operation{
					Summary:     "Get management project",
					Description: "Returns one project in the management scope.",
				},
			},
		},
		Operation: Operation{
			Summary:     "Get item",
			Description: "Returns an item.",
			Parameters: []*Parameter{
				{
					Name:        "projects_id",
					In:          "path",
					Description: "Project ID.",
					Schema:      &Schema{Type: "string"},
				},
				{
					Name:        "include",
					In:          "query",
					Description: "Related resources to include.",
					Schema:      &Schema{Type: "string"},
				},
			},
		},
	}

	doc := Build([]OperationCandidate{
		{
			Path:          "/api/v1/organizations/{organizations_id}/projects/{projects_id}",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
			PathParams: []PathParam{
				{Name: "organizations_id", Required: true, Description: "Route organization ID."},
				{Name: "projects_id", Required: true, Description: "Route project ID."},
			},
		},
		{
			Path:          "/mgmt/v1/projects/{projects_id}",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
			PathParams: []PathParam{
				{Name: "projects_id", Required: true, Description: "Route project ID."},
			},
		},
		{
			Path:          "/internal/v1/projects/{projects_id}",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
			PathParams: []PathParam{
				{Name: "projects_id", Required: true, Description: "Route project ID."},
			},
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return docOp, true
		},
	})

	apiOp := doc.Paths["/api/v1/organizations/{organizations_id}/projects/{projects_id}"].Get
	require.NotNil(t, apiOp)
	assert.Equal(t, "Get organization project", apiOp.Summary)
	assert.Equal(t, "Returns an item.\n\nReturns one project in the organization scope.", apiOp.Description)
	assert.Equal(t, "Route organization ID.", _FindParameter(t, apiOp.Parameters, "path", "organizations_id").Description)
	assert.Equal(t, "Route project ID.", _FindParameter(t, apiOp.Parameters, "path", "projects_id").Description)
	assert.Equal(t, "Related resources to include.", _FindParameter(t, apiOp.Parameters, "query", "include").Description)

	mgmtOp := doc.Paths["/mgmt/v1/projects/{projects_id}"].Get
	require.NotNil(t, mgmtOp)
	assert.Equal(t, "Get management project", mgmtOp.Summary)
	assert.Equal(t, "Returns an item.\n\nReturns one project in the management scope.", mgmtOp.Description)
	assert.Equal(t, "Route project ID.", _FindParameter(t, mgmtOp.Parameters, "path", "projects_id").Description)
	assert.Nil(t, _FindOperationParameter(mgmtOp.Parameters, "path", "organizations_id"))
	assert.Equal(t, "Related resources to include.", _FindParameter(t, mgmtOp.Parameters, "query", "include").Description)

	internalOp := doc.Paths["/internal/v1/projects/{projects_id}"].Get
	require.NotNil(t, internalOp)
	assert.Empty(t, internalOp.Summary)
	assert.Empty(t, internalOp.Description)
	assert.Nil(t, _FindOperationParameter(internalOp.Parameters, "query", "include"))
}

func TestBuildUsesDocstringEndpointPathAsCanonicalPath(t *testing.T) {
	handler := &_DocstringTestHandler{}
	docOp := &OperationDoc{
		Endpoint: OperationEndpoint{Method: "GET", Path: "/api/v1/organizations/{organizations_id}/documents/{file_type}"},
		Operation: Operation{
			Summary:     "Get organization document",
			Description: "Returns one document file by type.",
			Parameters: []*Parameter{
				{
					Name:        "file_type",
					In:          "path",
					Description: "Document file type.",
					Schema:      &Schema{Type: "string"},
				},
			},
		},
	}

	doc := Build([]OperationCandidate{
		{
			Path:          "/api/v1/organizations/{organizations_id}/documents/{documents_id}",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
			PathParams: []PathParam{
				{Name: "organizations_id", Required: true, Description: "Route organization ID."},
				{Name: "documents_id", Required: true, Description: "Route document ID."},
			},
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return docOp, true
		},
	})

	assert.NotContains(t, doc.Paths, "/api/v1/organizations/{organizations_id}/documents/{documents_id}")
	require.Contains(t, doc.Paths, "/api/v1/organizations/{organizations_id}/documents/{file_type}")

	op := doc.Paths["/api/v1/organizations/{organizations_id}/documents/{file_type}"].Get
	require.NotNil(t, op)
	assert.Equal(t, "Get organization document", op.Summary)
	assert.Equal(t, "Returns one document file by type.", op.Description)
	assert.NotNil(t, _FindOperationParameter(op.Parameters, "path", "organizations_id"))
	assert.Equal(t, "Document file type.", _FindParameter(t, op.Parameters, "path", "file_type").Description)
	assert.Nil(t, _FindOperationParameter(op.Parameters, "path", "documents_id"))
}

func TestBuildCachesDocstringExtractionPerHandlerMethod(t *testing.T) {
	handler := &_DocstringTestHandler{}
	calls := 0

	doc := Build([]OperationCandidate{
		{
			Path:          "/items/{items_id}",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
			PathParams: []PathParam{
				{Name: "items_id", Required: true, Description: "Generated item identifier."},
			},
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			calls++

			return &OperationDoc{
				Endpoint: OperationEndpoint{Method: "GET", Path: "/items/{id}"},
				Operation: Operation{
					Summary: "Get item",
					Tags:    []string{"Items"},
					Parameters: []*Parameter{
						{
							Name:        "id",
							In:          "path",
							Description: "Item ID.",
							Schema:      &Schema{Type: "string"},
						},
					},
				},
			}, true
		},
	})

	require.Contains(t, doc.Paths, "/items/{id}")
	op := doc.Paths["/items/{id}"].Get
	require.NotNil(t, op)
	assert.Equal(t, "Get item", op.Summary)
	assert.Equal(t, []string{"Items"}, op.Tags)
	assert.Equal(t, "Item ID.", _FindParameter(t, op.Parameters, "path", "id").Description)
	assert.Equal(t, 1, calls)
}

func TestBuildCanonicalPathDoesNotMergeEquivalentEndpointOverrides(t *testing.T) {
	handler := &_DocstringTestHandler{}
	docText := `
@goai.endpoint GET /items/{id}
@goai.endpoint GET /items/{slug}
@goai.summary List item
@goai.summary[0] Get item by ID
@goai.param[0] path id string required "Item ID."
@goai.summary[1] Get item by slug
@goai.param[1] path slug string required "Item slug."
`

	doc := Build([]OperationCandidate{
		{
			Path:          "/items/{items_id}",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
			PathParams: []PathParam{
				{Name: "items_id", Required: true, Description: "Generated item identifier."},
			},
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return _ParseOpenAPIDocCommentWithContext(docText, methodName, nil)
		},
	})

	require.Contains(t, doc.Paths, "/items/{id}")
	op := doc.Paths["/items/{id}"].Get
	require.NotNil(t, op)
	assert.Equal(t, "Get item by ID", op.Summary)
	assert.Equal(t, "Item ID.", _FindParameter(t, op.Parameters, "path", "id").Description)
	assert.Nil(t, _FindOperationParameter(op.Parameters, "path", "slug"))
}

func TestBuildCanonicalPathCanInsertAndRemovePathParams(t *testing.T) {
	handler := &_DocstringTestHandler{}
	docText := `
@goai.endpoint GET /api/v1/organizations/{organizations_id}/invoices/{invoices_id}/assets
@goai.summary List invoice assets
@goai.param path invoices_id string required "Invoice ID."
`

	doc := Build([]OperationCandidate{
		{
			Path:          "/api/v1/organizations/{organizations_id}/invoices/assets/{assets_id}",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
			PathParams: []PathParam{
				{Name: "organizations_id", Required: true, Description: "Route organization ID."},
				{Name: "assets_id", Required: true, Description: "Generated asset ID."},
			},
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return _ParseOpenAPIDocCommentWithContext(docText, methodName, nil)
		},
	})

	require.Contains(t, doc.Paths, "/api/v1/organizations/{organizations_id}/invoices/{invoices_id}/assets")
	op := doc.Paths["/api/v1/organizations/{organizations_id}/invoices/{invoices_id}/assets"].Get
	require.NotNil(t, op)
	assert.Equal(t, "List invoice assets", op.Summary)
	assert.NotNil(t, _FindOperationParameter(op.Parameters, "path", "organizations_id"))
	assert.Equal(t, "Invoice ID.", _FindParameter(t, op.Parameters, "path", "invoices_id").Description)
	assert.Nil(t, _FindOperationParameter(op.Parameters, "path", "assets_id"))
}

func TestBuildRemovesPathParamsWhenPathTemplateHasNoParams(t *testing.T) {
	handler := &_DocstringTestHandler{}
	docText := `
@goai.endpoint GET /api/v1/organizations
@goai.summary List organizations
@goai.param path organizations_id string required "Organization ID."
@goai.param query limit integer optional "Page size."
`

	doc := Build([]OperationCandidate{
		{
			Path:          "/api/v1/organizations",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
			PathParams: []PathParam{
				{Name: "organizations_id", Required: true, Description: "Injected organization ID."},
				{Name: "projects_id", Required: true, Description: "Injected project ID."},
			},
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return _ParseOpenAPIDocCommentWithContext(docText, methodName, nil)
		},
	})

	op := doc.Paths["/api/v1/organizations"].Get
	require.NotNil(t, op)
	assert.Equal(t, "List organizations", op.Summary)
	assert.Nil(t, _FindOperationParameter(op.Parameters, "path", "organizations_id"))
	assert.Nil(t, _FindOperationParameter(op.Parameters, "path", "projects_id"))
	assert.Equal(t, "Page size.", _FindParameter(t, op.Parameters, "query", "limit").Description)
}

func TestBuildRemovesSpecPathParamsWhenPathTemplateHasNoParams(t *testing.T) {
	Reset()
	defer Reset()

	handler := &_DocstringTestHandler{}
	Register(handler, "GET", nil, nil,
		WithParam(PathParam{Name: "organizations_id", Required: true, Description: "Organization ID."}),
		WithParam(PathParam{Name: "limit", In: "query", Description: "Page size."}),
	)

	doc := Build([]OperationCandidate{
		{
			Path:          "/api/v1/organizations",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
	}, nil, BuildOptions{})

	op := doc.Paths["/api/v1/organizations"].Get
	require.NotNil(t, op)
	assert.Nil(t, _FindOperationParameter(op.Parameters, "path", "organizations_id"))
	assert.Equal(t, "Page size.", _FindParameter(t, op.Parameters, "query", "limit").Description)
}

func TestBuildAddsTypeToNullableRefSchemas(t *testing.T) {
	Reset()
	defer Reset()

	handler := &_DocstringTestHandler{}
	Register(handler, "GET", nil, (*_NullableRefHolder)(nil))

	doc := Build([]OperationCandidate{
		{
			Path:          "/items/{id}",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
			PathParams: []PathParam{
				{Name: "id", Required: true},
			},
		},
	}, nil, BuildOptions{})

	op := doc.Paths["/items/{id}"].Get
	require.NotNil(t, op)
	holderRef := op.Responses["200"].Content["application/json"].Schema.Ref
	require.NotEmpty(t, holderRef)
	holder := doc.Components.Schemas[strings.TrimPrefix(holderRef, "#/components/schemas/")]
	require.NotNil(t, holder)
	item := holder.Properties["item"]
	require.NotNil(t, item)
	assert.True(t, item.Nullable)
	assert.Equal(t, "object", item.Type)
	require.Len(t, item.AllOf, 1)
	assert.NotEmpty(t, item.AllOf[0].Ref)
}

func TestBuildRemovesDefaultPostCreatedResponseWhenDocDeclaresOK(t *testing.T) {
	handler := &_DocstringTestHandler{}
	doc := Build([]OperationCandidate{
		{
			Path:          "/items",
			Method:        "POST",
			Handler:       handler,
			HandlerMethod: "Post",
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return _ParseOpenAPIDocCommentWithContext(`
@goai.endpoint POST /items
@goai.response 200 "OK." mediaType=application/json schema={"type":"object","properties":{"id":{"type":"string"}}}
@goai.response 400 "Invalid request." mediaType=application/json schema={"type":"object"}
`, methodName, nil)
		},
	})

	op := doc.Paths["/items"].Post
	require.NotNil(t, op)
	require.Contains(t, op.Responses, "200")
	assert.Equal(t, "OK.", op.Responses["200"].Description)
	assert.NotContains(t, op.Responses, "201")
	require.Contains(t, op.Responses, "400")
}

func TestBuildRemovesDefaultPostCreatedResponseWithRegisteredResponseTypeWhenDocDeclaresOK(t *testing.T) {
	Reset()
	defer Reset()

	handler := &_DocstringTestHandler{}
	Register(handler, "POST", (*_DocMergeRequest)(nil), (*_DocMergeResponse)(nil))

	doc := Build([]OperationCandidate{
		{
			Path:          "/items",
			Method:        "POST",
			Handler:       handler,
			HandlerMethod: "Post",
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return _ParseOpenAPIDocCommentWithContext(`
@goai.endpoint POST /items
@goai.response 200 "OK." mediaType=application/json schemaType=_DocMergeResponse
`, methodName, nil)
		},
	})

	op := doc.Paths["/items"].Post
	require.NotNil(t, op)
	require.Contains(t, op.Responses, "200")
	assert.Equal(t, "OK.", op.Responses["200"].Description)
	assert.NotContains(t, op.Responses, "201")
}

func TestBuildOperationAppliesEndpointIndexedDocstringDirectives(t *testing.T) {
	handler := &_DocstringTestHandler{}
	docText := `
@goai.endpoint GET /api/v1/organizations/{organizations_id}/invoices/items/{items_id}
@goai.endpoint GET /api/v1/organizations/{organizations_id}/items/{items_id}
@goai.summary Get item
@goai.description Returns an item.
@goai.summary[0] Get invoice item
@goai.description[0] Returns an item through the invoice-scoped route.
@goai.param[0] query include_invoice_context boolean optional "Include invoice context."
@goai.summary[1] Get organization item
@goai.description[1] Returns an item through the organization-scoped route.
@goai.param[1] query include_usage boolean optional "Include usage context."
`

	doc := Build([]OperationCandidate{
		{
			Path:          "/api/v1/organizations/{organizations_id}/invoices/items/{items_id}",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
		{
			Path:          "/api/v1/organizations/{organizations_id}/items/{items_id}",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return _ParseOpenAPIDocCommentWithContext(docText, methodName, nil)
		},
	})

	invoiceOp := doc.Paths["/api/v1/organizations/{organizations_id}/invoices/items/{items_id}"].Get
	require.NotNil(t, invoiceOp)
	assert.Equal(t, "Get invoice item", invoiceOp.Summary)
	assert.Equal(t, "Returns an item.\n\nReturns an item through the invoice-scoped route.", invoiceOp.Description)
	assert.Equal(t, "Include invoice context.", _FindParameter(t, invoiceOp.Parameters, "query", "include_invoice_context").Description)
	assert.Nil(t, _FindOperationParameter(invoiceOp.Parameters, "query", "include_usage"))

	orgOp := doc.Paths["/api/v1/organizations/{organizations_id}/items/{items_id}"].Get
	require.NotNil(t, orgOp)
	assert.Equal(t, "Get organization item", orgOp.Summary)
	assert.Equal(t, "Returns an item.\n\nReturns an item through the organization-scoped route.", orgOp.Description)
	assert.Equal(t, "Include usage context.", _FindParameter(t, orgOp.Parameters, "query", "include_usage").Description)
	assert.Nil(t, _FindOperationParameter(orgOp.Parameters, "query", "include_invoice_context"))
}

func TestBuildProfileIgnoresEndpointScopedTagsWhenDocstringEndpointDoesNotMatch(t *testing.T) {
	handler := &_DocstringTestHandler{}
	doc := Build([]OperationCandidate{
		{
			Path:          "/undocumented",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
	}, &Profile{
		Name:    "documented",
		Include: Selector{Tags: []string{"Documented"}},
	}, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return &OperationDoc{
				Endpoints: []OperationEndpoint{
					{Method: "GET", Path: "/documented"},
				},
				Operation: Operation{
					Tags: []string{"Documented"},
				},
			}, true
		},
	})

	assert.NotContains(t, doc.Paths, "/undocumented")
}

func TestBuildProfileUsesOnlyMatchingEndpointScopedTags(t *testing.T) {
	handler := &_DocstringTestHandler{}
	doc := Build([]OperationCandidate{
		{
			Path:          "/documented",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
		{
			Path:          "/undocumented",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
	}, &Profile{
		Name:    "documented",
		Include: Selector{Tags: []string{"Documented"}},
	}, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return &OperationDoc{
				Endpoints: []OperationEndpoint{
					{Method: "GET", Path: "/documented"},
					{Method: "GET", Path: "/undocumented"},
				},
				EndpointOperations: []OperationEndpointDoc{
					{
						Endpoint:  OperationEndpoint{Method: "GET", Path: "/documented"},
						Operation: Operation{Tags: []string{"Documented"}},
					},
				},
			}, true
		},
	})

	assert.Contains(t, doc.Paths, "/documented")
	assert.NotContains(t, doc.Paths, "/undocumented")
}

func TestBuildOperationDoesNotTreatEndpointScopedMetadataAsEndpointDeclaration(t *testing.T) {
	handler := &_DocstringTestHandler{}
	doc := Build([]OperationCandidate{
		{
			Path:          "/ghost",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return &OperationDoc{
				EndpointOperations: []OperationEndpointDoc{
					{
						Endpoint: OperationEndpoint{Method: "GET", Path: "/ghost"},
						Operation: Operation{
							Summary: "Ghost operation",
							Tags:    []string{"Ghost"},
						},
					},
				},
			}, true
		},
	})

	op := doc.Paths["/ghost"].Get
	require.NotNil(t, op)
	assert.Empty(t, op.Summary)
	assert.Empty(t, op.Tags)
}

func TestBuildOperationMergesOnlyMatchingEndpointScopedSchemas(t *testing.T) {
	handler := &_DocstringTestHandler{}
	doc := Build([]OperationCandidate{
		{
			Path:          "/mgmt/v1/projects/{projects_id}",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
			PathParams: []PathParam{
				{Name: "projects_id", Required: true},
			},
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return &OperationDoc{
				Endpoints: []OperationEndpoint{
					{Method: "GET", Path: "/api/v1/projects/{projects_id}"},
					{Method: "GET", Path: "/mgmt/v1/projects/{projects_id}"},
				},
				EndpointOperations: []OperationEndpointDoc{
					{
						Endpoint: OperationEndpoint{Method: "GET", Path: "/api/v1/projects/{projects_id}"},
						Operation: Operation{
							Responses: map[string]*Response{
								"200": {
									Description: "API response.",
									Content: map[string]*MediaType{
										"application/json": {
											Schema: &Schema{Ref: "#/components/schemas/APIProjectResponse"},
										},
									},
								},
							},
						},
						Schemas: map[string]*Schema{
							"APIProjectResponse": {Type: "object"},
						},
					},
				},
			}, true
		},
	})

	require.NotNil(t, doc.Components)
	// Fan-out emits BOTH /api/v1/... and /mgmt/v1/... so the schema scoped
	// to the /api/v1/... endpoint lands in Components alongside the
	// candidate's own path.
	assert.Contains(t, doc.Components.Schemas, "APIProjectResponse")
	assert.Contains(t, doc.Paths, "/api/v1/projects/{projects_id}")
	assert.Contains(t, doc.Paths, "/mgmt/v1/projects/{projects_id}")
}

func TestBuildFansOutSingleCandidateAcrossDeclaredEndpointVariants(t *testing.T) {
	handler := &_DocstringTestHandler{}
	docText := `
@goai.endpoint GET /api/v1/items/{items_id}/children
@goai.endpoint GET /api/v1/items/{items_id}/children/{children_id}
@goai.endpoint GET /api/v1/items/{items_id}/children/{children_id}/leaves/{leaves_id}
@goai.summary List or fetch child resources
@goai.description Walks the parent-child-leaf tree.
@goai.param path items_id string required "Item id."
@goai.summary[0] List children
@goai.description[0] Returns every child of the item.
@goai.operationId[0] items.children.index
@goai.summary[1] Fetch one child
@goai.description[1] Returns one child by id.
@goai.operationId[1] items.children.get
@goai.param[1] path children_id string required "Child id."
@goai.summary[2] Fetch one leaf
@goai.description[2] Returns a leaf node under a specific child.
@goai.operationId[2] items.children.leaves.get
@goai.param[2] path children_id string required "Owning child id."
@goai.param[2] path leaves_id string required "Leaf id."
`

	doc := Build([]OperationCandidate{
		{
			Path:          "/api/v1/items/children",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return _ParseOpenAPIDocCommentWithContext(docText, methodName, nil)
		},
	})

	v0 := doc.Paths["/api/v1/items/{items_id}/children"].Get
	require.NotNil(t, v0)
	assert.Equal(t, "items.children.index", v0.OperationID)
	assert.Equal(t, "List children", v0.Summary)
	assert.Equal(t, "Walks the parent-child-leaf tree.\n\nReturns every child of the item.", v0.Description)
	assert.Equal(t, "Item id.", _FindParameter(t, v0.Parameters, "path", "items_id").Description)
	assert.Nil(t, _FindOperationParameter(v0.Parameters, "path", "children_id"))
	assert.Nil(t, _FindOperationParameter(v0.Parameters, "path", "leaves_id"))

	v1 := doc.Paths["/api/v1/items/{items_id}/children/{children_id}"].Get
	require.NotNil(t, v1)
	assert.Equal(t, "items.children.get", v1.OperationID)
	assert.Equal(t, "Fetch one child", v1.Summary)
	assert.Equal(t, "Walks the parent-child-leaf tree.\n\nReturns one child by id.", v1.Description)
	assert.Equal(t, "Item id.", _FindParameter(t, v1.Parameters, "path", "items_id").Description)
	assert.Equal(t, "Child id.", _FindParameter(t, v1.Parameters, "path", "children_id").Description)
	assert.Nil(t, _FindOperationParameter(v1.Parameters, "path", "leaves_id"))

	v2 := doc.Paths["/api/v1/items/{items_id}/children/{children_id}/leaves/{leaves_id}"].Get
	require.NotNil(t, v2)
	assert.Equal(t, "items.children.leaves.get", v2.OperationID)
	assert.Equal(t, "Fetch one leaf", v2.Summary)
	assert.Equal(t, "Walks the parent-child-leaf tree.\n\nReturns a leaf node under a specific child.", v2.Description)
	assert.Equal(t, "Item id.", _FindParameter(t, v2.Parameters, "path", "items_id").Description)
	assert.Equal(t, "Owning child id.", _FindParameter(t, v2.Parameters, "path", "children_id").Description)
	assert.Equal(t, "Leaf id.", _FindParameter(t, v2.Parameters, "path", "leaves_id").Description)
}

func TestBuildMergesCommonAndIndexedDescription(t *testing.T) {
	handler := &_DocstringTestHandler{}
	docText := `
@goai.endpoint GET /a
@goai.endpoint GET /b
@goai.description Shared preamble.
@goai.description[0] Variant A tail.
@goai.description[1] Variant B tail.
`

	doc := Build([]OperationCandidate{
		{
			Path:          "/a",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return _ParseOpenAPIDocCommentWithContext(docText, methodName, nil)
		},
	})

	require.Contains(t, doc.Paths, "/a")
	require.Contains(t, doc.Paths, "/b")
	assert.Equal(t, "Shared preamble.\n\nVariant A tail.", doc.Paths["/a"].Get.Description)
	assert.Equal(t, "Shared preamble.\n\nVariant B tail.", doc.Paths["/b"].Get.Description)
}

func TestBuildKeepsBaseDescriptionWhenIndexedDescriptionAbsent(t *testing.T) {
	handler := &_DocstringTestHandler{}
	docText := `
@goai.endpoint GET /only
@goai.description Shared only.
`

	doc := Build([]OperationCandidate{
		{
			Path:          "/only",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return _ParseOpenAPIDocCommentWithContext(docText, methodName, nil)
		},
	})

	require.Contains(t, doc.Paths, "/only")
	assert.Equal(t, "Shared only.", doc.Paths["/only"].Get.Description)
}

func TestBuildDoesNotFanOutWhenMultipleCandidatesShareHandlerMethod(t *testing.T) {
	handler := &_DocstringTestHandler{}
	docText := `
@goai.endpoint GET /a
@goai.endpoint GET /b
@goai.summary[0] A
@goai.summary[1] B
`

	doc := Build([]OperationCandidate{
		{
			Path:          "/a",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
		{
			Path:          "/b",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return _ParseOpenAPIDocCommentWithContext(docText, methodName, nil)
		},
	})

	require.Contains(t, doc.Paths, "/a")
	require.Contains(t, doc.Paths, "/b")
	assert.Equal(t, "A", doc.Paths["/a"].Get.Summary)
	assert.Equal(t, "B", doc.Paths["/b"].Get.Summary)
}

func TestBuildOperationIgnoresDocFallbackWithoutEndpointDirective(t *testing.T) {
	handler := &_DocstringTestHandler{}
	doc := Build([]OperationCandidate{
		{
			Path:          "/items/{id}",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return &OperationDoc{Operation: Operation{Summary: "Missing endpoint doc"}}, true
		},
	})

	op := doc.Paths["/items/{id}"].Get
	require.NotNil(t, op)
	assert.Empty(t, op.Summary)
}

func TestBuildOperationUsesHandlerDocTagsWithoutEndpointDirective(t *testing.T) {
	handler := &_DocstringTagFallbackHandler{}
	doc := Build([]OperationCandidate{
		{
			Path:          "/fallback",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
	}, nil, BuildOptions{
		OperationDocExtractor: DefaultOperationDocExtractor(),
	})

	op := doc.Paths["/fallback"].Get
	require.NotNil(t, op)
	assert.Equal(t, []string{"Organization"}, op.Tags)
}

func TestBuildProfileMatchesHandlerDocTagsWithoutEndpointDirective(t *testing.T) {
	handler := &_DocstringTagFallbackHandler{}
	doc := Build([]OperationCandidate{
		{
			Path:          "/fallback",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
	}, &Profile{
		Name:    "organizations",
		Include: Selector{Tags: []string{"Organization"}},
	}, BuildOptions{
		OperationDocExtractor: DefaultOperationDocExtractor(),
	})

	require.Contains(t, doc.Paths, "/fallback")
	op := doc.Paths["/fallback"].Get
	require.NotNil(t, op)
	assert.Equal(t, []string{"Organization"}, op.Tags)
}

func TestBuildOperationMergesDocExamplesIntoGeneratedContent(t *testing.T) {
	Reset()
	defer Reset()

	handler := &_DocstringTestHandler{}
	Register(handler, "POST", (*_DocMergeRequest)(nil), (*_DocMergeResponse)(nil))

	doc := Build([]OperationCandidate{
		{
			Path:          "/items",
			Method:        "POST",
			Handler:       handler,
			HandlerMethod: "Post",
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return &OperationDoc{
				Endpoint: OperationEndpoint{Method: "POST", Path: "/items"},
				Operation: Operation{
					RequestBody: &RequestBody{
						Content: map[string]*MediaType{
							"application/json": {
								Example: map[string]any{"name": "Alice"},
							},
						},
					},
					Responses: map[string]*Response{
						"201": {
							Content: map[string]*MediaType{
								"application/json": {
									Examples: map[string]*Example{
										"created": {
											Summary: "Created item",
											Value:   map[string]any{"id": "item_1"},
										},
									},
								},
							},
						},
					},
				},
			}, true
		},
	})

	op := doc.Paths["/items"].Post
	require.NotNil(t, op)
	require.NotNil(t, op.RequestBody)
	reqJSON := op.RequestBody.Content["application/json"]
	require.NotNil(t, reqJSON)
	require.NotNil(t, reqJSON.Schema)
	assert.Equal(t, map[string]any{"name": "Alice"}, reqJSON.Example)

	respJSON := op.Responses["201"].Content["application/json"]
	require.NotNil(t, respJSON)
	require.NotNil(t, respJSON.Schema)
	require.Contains(t, respJSON.Examples, "created")
	assert.Equal(t, "Created item", respJSON.Examples["created"].Summary)
	assert.Equal(t, map[string]any{"id": "item_1"}, respJSON.Examples["created"].Value)
}

func TestBuildOperationMergesDocResponseHeadersAndLinksByName(t *testing.T) {
	Reset()
	defer Reset()

	specCallback := Callback{
		"{$request.body#/specCallbackUrl}": {
			Post: &Operation{
				Responses: map[string]*Response{
					"200": {Description: "Spec callback accepted."},
				},
			},
		},
	}
	handler := &_DocstringTestHandler{}
	Register(handler, "GET", nil, nil,
		WithCallback("specCallback", specCallback),
		WithResponse("400", "Spec bad request.",
			WithResponseHeader(HeaderDef{
				Name:        "X-Error-Code",
				Description: "Spec error code.",
				Example:     "spec_error",
			}),
		),
	)

	doc := Build([]OperationCandidate{
		{
			Path:          "/items/{id}",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
			SecurityRefs: []SecurityRef{
				{Scheme: "RouteAuth", Scopes: []string{"read"}},
			},
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return &OperationDoc{
				Endpoint: OperationEndpoint{Method: "GET", Path: "/items/{id}"},
				Operation: Operation{
					Security: &[]map[string][]string{
						{"DocAuth": {}},
					},
					Callbacks: map[string]Callback{
						"specCallback": {
							"{$request.body#/docOverrideUrl}": {
								Post: &Operation{
									Responses: map[string]*Response{
										"200": {Description: "Doc override ignored."},
									},
								},
							},
						},
						"docCallback": {
							"{$request.body#/docCallbackUrl}": {
								Post: &Operation{
									Responses: map[string]*Response{
										"200": {Description: "Doc callback accepted."},
									},
								},
							},
						},
					},
					Responses: map[string]*Response{
						"400": {
							Description: "Doc bad request.",
							Headers: map[string]*Header{
								"X-Error-Code": {
									Description: "Doc error code.",
									Example:     "doc_error",
									Style:       "simple",
									Content: map[string]*MediaType{
										"application/json": {Schema: &Schema{Type: "string"}},
									},
									Examples: map[string]*Example{
										"doc": {
											Summary: "Doc error code",
											Value:   "doc_error",
										},
									},
								},
								"X-Request-ID": {
									Description: "Doc request trace.",
									Example:     "req_123",
								},
							},
							Links: map[string]*Link{
								"retry": {
									OperationID: "items.retry",
									Description: "Retry failed item.",
								},
							},
						},
					},
				},
			}, true
		},
	})

	op := doc.Paths["/items/{id}"].Get
	require.NotNil(t, op)
	require.NotNil(t, op.Security)
	require.Len(t, *op.Security, 1)
	assert.Contains(t, (*op.Security)[0], "RouteAuth")
	assert.NotContains(t, (*op.Security)[0], "DocAuth")

	resp400 := op.Responses["400"]
	require.NotNil(t, resp400)
	assert.Equal(t, "Spec bad request.", resp400.Description)
	require.Contains(t, resp400.Headers, "X-Error-Code")
	assert.Equal(t, "Spec error code.", resp400.Headers["X-Error-Code"].Description)
	assert.Equal(t, "spec_error", resp400.Headers["X-Error-Code"].Example)
	assert.Equal(t, "simple", resp400.Headers["X-Error-Code"].Style)
	require.NotNil(t, resp400.Headers["X-Error-Code"].Schema)
	assert.Empty(t, resp400.Headers["X-Error-Code"].Content)
	require.Contains(t, resp400.Headers["X-Error-Code"].Examples, "doc")
	assert.Equal(t, "Doc error code", resp400.Headers["X-Error-Code"].Examples["doc"].Summary)
	require.Contains(t, resp400.Headers, "X-Request-ID")
	assert.Equal(t, "Doc request trace.", resp400.Headers["X-Request-ID"].Description)
	assert.Equal(t, "req_123", resp400.Headers["X-Request-ID"].Example)
	require.Contains(t, resp400.Links, "retry")
	assert.Equal(t, "items.retry", resp400.Links["retry"].OperationID)
	assert.Equal(t, "Retry failed item.", resp400.Links["retry"].Description)
	require.Contains(t, op.Callbacks, "specCallback")
	assert.Equal(t, specCallback, op.Callbacks["specCallback"])
	require.Contains(t, op.Callbacks, "docCallback")
	assert.Equal(t, "Doc callback accepted.", op.Callbacks["docCallback"]["{$request.body#/docCallbackUrl}"].Post.Responses["200"].Description)
}

func TestBuildOperationKeepsSpecHeaderParameterBeforeDocFallback(t *testing.T) {
	Reset()
	defer Reset()

	handler := &_DocstringTestHandler{}
	Register(handler, "GET", nil, nil,
		WithHeader(HeaderDef{
			In:          "header",
			Name:        "X-Trace",
			Description: "Spec trace header.",
			Required:    true,
			Example:     "spec_trace",
		}),
	)

	doc := Build([]OperationCandidate{
		{
			Path:          "/items/{id}",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return &OperationDoc{
				Endpoint: OperationEndpoint{Method: "GET", Path: "/items/{id}"},
				Operation: Operation{
					Parameters: []*Parameter{
						{
							Name:        "X-Trace",
							In:          "header",
							Description: "Doc trace header.",
							Schema:      &Schema{Type: "string"},
							Example:     "doc_trace",
						},
						{
							Name:        "X-Debug",
							In:          "header",
							Description: "Doc debug header.",
							Schema:      &Schema{Type: "string"},
						},
					},
				},
			}, true
		},
	})

	op := doc.Paths["/items/{id}"].Get
	require.NotNil(t, op)
	assert.Equal(t, 1, _CountParameters(op.Parameters, "header", "X-Trace"))
	trace := _FindParameter(t, op.Parameters, "header", "X-Trace")
	assert.Equal(t, "Spec trace header.", trace.Description)
	assert.True(t, trace.Required)
	assert.Equal(t, "spec_trace", trace.Example)
	debug := _FindParameter(t, op.Parameters, "header", "X-Debug")
	assert.Equal(t, "Doc debug header.", debug.Description)
}

func TestBuildOperationUsesDocSchemaInsteadOfDefaultPlaceholderSchema(t *testing.T) {
	handler := &_DocstringTestHandler{}
	doc := Build([]OperationCandidate{
		{
			Path:          "/items",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return &OperationDoc{
				Endpoint: OperationEndpoint{Method: "GET", Path: "/items"},
				Operation: Operation{
					Responses: map[string]*Response{
						"200": {
							Content: map[string]*MediaType{
								"application/json": {
									Schema: &Schema{Type: "array", Items: &Schema{Type: "string"}},
								},
							},
						},
					},
				},
			}, true
		},
	})

	op := doc.Paths["/items"].Get
	require.NotNil(t, op)
	assert.Equal(t, "OK", op.Responses["200"].Description)
	mt := op.Responses["200"].Content["application/json"]
	require.NotNil(t, mt)
	require.NotNil(t, mt.Schema)
	assert.Equal(t, "array", mt.Schema.Type)
	require.NotNil(t, mt.Schema.Items)
	assert.Equal(t, "string", mt.Schema.Items.Type)
}

func TestBuildOperationDedupesDuplicateSecurityRefs(t *testing.T) {
	Reset()
	defer Reset()

	handler := &_DocstringTestHandler{}
	Register(handler, "GET", nil, nil,
		WithSecurity("OAuth2"),
		WithSecurity("OAuth2"),
		WithSecurity("OAuth2", "read"),
		WithSecurity("OAuth2", "read"),
	)

	doc := Build([]OperationCandidate{
		{
			Path:          "/items",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
			SecurityRefs: []SecurityRef{
				{Scheme: "OAuth2"},
				{Scheme: "OAuth2"},
			},
		},
	}, nil, BuildOptions{})

	op := doc.Paths["/items"].Get
	require.NotNil(t, op)
	require.NotNil(t, op.Security)
	require.Len(t, *op.Security, 2)
	assert.Empty(t, (*op.Security)[0]["OAuth2"])
	assert.Equal(t, []string{"read"}, (*op.Security)[1]["OAuth2"])
}

func TestBuildOperationDedupesDocstringSecurityRequirements(t *testing.T) {
	handler := &_DocstringTestHandler{}
	docText := `
@goai.endpoint GET /items
@goai.security OAuth2
@goai.security OAuth2
@goai.security OAuth2 read
@goai.security OAuth2 read
`

	doc := Build([]OperationCandidate{
		{
			Path:          "/items",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return _ParseOpenAPIDocCommentWithContext(docText, methodName, nil)
		},
	})

	op := doc.Paths["/items"].Get
	require.NotNil(t, op)
	require.NotNil(t, op.Security)
	require.Len(t, *op.Security, 2)
	assert.Empty(t, (*op.Security)[0]["OAuth2"])
	assert.Equal(t, []string{"read"}, (*op.Security)[1]["OAuth2"])
}

func TestBuildOperationAppliesResponseSpecOptions(t *testing.T) {
	Reset()
	defer Reset()

	handler := &_DocstringTestHandler{}
	Register(handler, "GET", nil, (*_DocMergeResponse)(nil),
		WithResponse("200", "Documented success.",
			WithResponseExampleObject("ok", &Example{
				Summary: "Successful response",
				Value:   map[string]any{"id": "item_1"},
			}),
		),
		WithResponse("400", "",
			WithResponseSchema(reflect.TypeOf((*_ResponseSpecError)(nil))),
			WithResponseHeader(HeaderDef{
				Name:        "X-Error-Code",
				Description: "Stable error code.",
				Required:    true,
				Example:     "invalid_request",
			}),
			WithResponseExampleObject("bad", &Example{
				Summary: "Bad request",
				Value:   map[string]any{"message": "bad request"},
			}),
		),
		WithResponse("418", "",
			WithResponseMediaType("application/problem+json"),
			WithResponseSchemaPrebuilt(&Schema{
				Ref:         "#/components/schemas/TeapotError",
				Description: "Teapot error.",
			}),
			WithResponseExample(map[string]any{"teapot": true}),
		),
	)

	doc := Build([]OperationCandidate{
		{
			Path:          "/items/{id}",
			Method:        "GET",
			Handler:       handler,
			HandlerMethod: "Get",
		},
	}, nil, BuildOptions{})

	op := doc.Paths["/items/{id}"].Get
	require.NotNil(t, op)

	resp200 := op.Responses["200"]
	require.NotNil(t, resp200)
	assert.Equal(t, "Documented success.", resp200.Description)
	mt200 := resp200.Content["application/json"]
	require.NotNil(t, mt200)
	require.NotNil(t, mt200.Schema)
	assert.NotEmpty(t, mt200.Schema.Ref)
	require.Contains(t, mt200.Examples, "ok")
	assert.Equal(t, "Successful response", mt200.Examples["ok"].Summary)

	resp400 := op.Responses["400"]
	require.NotNil(t, resp400)
	assert.Equal(t, "Bad Request", resp400.Description)
	require.Contains(t, resp400.Headers, "X-Error-Code")
	assert.True(t, resp400.Headers["X-Error-Code"].Required)
	assert.Equal(t, "invalid_request", resp400.Headers["X-Error-Code"].Example)
	mt400 := resp400.Content["application/json"]
	require.NotNil(t, mt400)
	require.NotNil(t, mt400.Schema)
	assert.NotEmpty(t, mt400.Schema.Ref)
	require.Contains(t, mt400.Examples, "bad")
	assert.Equal(t, map[string]any{"message": "bad request"}, mt400.Examples["bad"].Value)

	resp418 := op.Responses["418"]
	require.NotNil(t, resp418)
	assert.Equal(t, "I'm a teapot", resp418.Description)
	mt418 := resp418.Content["application/problem+json"]
	require.NotNil(t, mt418)
	require.NotNil(t, mt418.Schema)
	assert.Empty(t, mt418.Schema.Ref)
	require.Len(t, mt418.Schema.AllOf, 1)
	assert.Equal(t, "#/components/schemas/TeapotError", mt418.Schema.AllOf[0].Ref)
	assert.Equal(t, "Teapot error.", mt418.Schema.Description)
	assert.Equal(t, map[string]any{"teapot": true}, mt418.Example)
}

func TestBuildOperationUsesMethodDefaultForEmptySuccessResponseSpecDescription(t *testing.T) {
	Reset()
	defer Reset()

	handler := &_DocstringTestHandler{}
	Register(handler, "DELETE", nil, nil,
		WithResponse("204", "",
			WithResponseHeader(HeaderDef{
				Name:        "X-Deleted",
				Description: "Deletion marker.",
				Example:     "true",
			}),
		),
	)

	doc := Build([]OperationCandidate{
		{
			Path:          "/items/{id}",
			Method:        "DELETE",
			Handler:       handler,
			HandlerMethod: "Delete",
		},
	}, nil, BuildOptions{})

	op := doc.Paths["/items/{id}"].Delete
	require.NotNil(t, op)
	resp204 := op.Responses["204"]
	require.NotNil(t, resp204)
	assert.Equal(t, "No Content", resp204.Description)
	require.Contains(t, resp204.Headers, "X-Deleted")
	assert.Equal(t, "Deletion marker.", resp204.Headers["X-Deleted"].Description)
	assert.Equal(t, "true", resp204.Headers["X-Deleted"].Example)
}

func _FindParameter(t *testing.T, params []*Parameter, in, name string) *Parameter {
	t.Helper()

	for _, p := range params {
		if p.In == in && p.Name == name {
			return p
		}
	}

	t.Fatalf("parameter %s:%s not found", in, name)
	return nil
}

func _CountParameters(params []*Parameter, in, name string) int {
	count := 0
	for _, p := range params {
		if p.In == in && p.Name == name {
			count++
		}
	}

	return count
}

func _DocstringPackageAST(t *testing.T) []*ast.File {
	t.Helper()

	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok)

	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, filepath.Dir(file), nil, parser.ParseComments)
	require.NoError(t, err)
	require.Contains(t, pkgs, "goai")

	files := make([]*ast.File, 0, len(pkgs["goai"].Files))
	for _, file := range pkgs["goai"].Files {
		files = append(files, file)
	}

	return files
}

func _DocstringPackageASTBuilder(t *testing.T) *_ASTSchemaBuilder {
	t.Helper()

	_, path, _, ok := runtime.Caller(0)
	require.True(t, ok)

	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, filepath.Dir(path), nil, parser.ParseComments)
	require.NoError(t, err)
	require.Contains(t, pkgs, "goai")

	files := make([]*ast.File, 0, len(pkgs["goai"].Files))
	var primary *ast.File
	for filePath, file := range pkgs["goai"].Files {
		files = append(files, file)
		if filepath.Clean(filePath) == filepath.Clean(path) {
			primary = file
		}
	}
	require.NotNil(t, primary)

	return _NewASTSchemaBuilderWithPrimaryFile(
		files,
		"github.com/yetiz-org/gone/goai",
		filepath.Dir(path),
		nil,
		primary,
	)
}

func _DocstringPackageASTBuilderFromSource(t *testing.T, source string) *_ASTSchemaBuilder {
	t.Helper()

	return _ASTSchemaBuilderFromSource(t, "github.com/yetiz-org/gone/goai", source)
}

func _ASTSchemaBuilderFromSource(t *testing.T, pkgPath string, source string) *_ASTSchemaBuilder {
	t.Helper()

	_, path, _, ok := runtime.Caller(0)
	require.True(t, ok)

	fset := token.NewFileSet()
	primary, err := parser.ParseFile(fset, filepath.Join(filepath.Dir(path), "docstring_source_test.go"), source, parser.ParseComments)
	require.NoError(t, err)

	return _NewASTSchemaBuilderWithPrimaryFile(
		[]*ast.File{primary},
		pkgPath,
		filepath.Dir(path),
		nil,
		primary,
	)
}

func TestASTSchemaBuilderTypesByteAndRuneLikeReflection(t *testing.T) {
	builder := _ASTSchemaBuilderFromSource(t, "example.test/p", "package p\ntype Flags struct { B byte `json:\"b\"`; R rune `json:\"r\"` }\n")
	ref, ok := builder._SchemaForTypeName("Flags")
	require.True(t, ok)
	flags := builder._Components[strings.TrimPrefix(ref.Ref, "#/components/schemas/")]
	require.NotNil(t, flags)

	type Flags struct {
		B byte `json:"b"`
		R rune `json:"r"`
	}

	components := NewComponents()
	reflected := components.Schemas[strings.TrimPrefix(newSchemaBuilder(components).build(reflect.TypeFor[Flags]()).Ref, "#/components/schemas/")]
	require.NotNil(t, reflected)
	for _, name := range []string{"b", "r"} {
		require.Contains(t, flags.Properties, name)
		assert.Equal(t, reflected.Properties[name], flags.Properties[name], name)
	}
}

func TestASTSchemaBuilderNamesGenericComponentsPerTypeArgument(t *testing.T) {
	builder := _ASTSchemaBuilderFromSource(t, "example.test/p", "package p\ntype Page[T any] struct { Items []T `json:\"items\"` }\n")
	args := []string{"map[string]int", "map[string]string", "[]int", "map[string][]int", "func()", "interface{}"}
	var lines []string
	for i, arg := range args {
		lines = append(lines, fmt.Sprintf("@goai.response %d OK schemaType=Page[%s]", 200+i, arg))
	}

	doc, ok := _ParseOpenAPIDocCommentWithContext(strings.Join(lines, "\n"), "Get", &_DocParseContext{_SchemaBuilder: builder})
	require.True(t, ok)
	refs := map[string]string{}
	for i, arg := range args {
		resp := doc.Operation.Responses[strconv.Itoa(200+i)]
		require.NotNil(t, resp, arg)
		ref := resp.Content["application/json"].Schema.Ref
		require.NotEmpty(t, ref, arg)
		assert.NotContains(t, refs, ref, "%s shares a component with %s", arg, refs[ref])
		refs[ref] = arg
	}

	page := doc.Schemas[strings.TrimPrefix(doc.Operation.Responses["200"].Content["application/json"].Schema.Ref, "#/components/schemas/")]
	require.NotNil(t, page)
	assert.Equal(t, "integer", page.Properties["items"].Items.AdditionalProperties.(*Schema).Type)
}

func TestParseOpenAPIDocCommentKeepsQuotedDescriptionsContainingOptionSyntax(t *testing.T) {
	doc, ok := _ParseOpenAPIDocComment(`
@goai.param query q string required "Use filter=active to narrow results." example=x
@goai.response 200 "Use ?limit=10 to page." type=string
@goai.response 400 "required" type=string
`, "Get")
	require.True(t, ok)
	require.Len(t, doc.Operation.Parameters, 1)
	assert.Equal(t, "Use filter=active to narrow results.", doc.Operation.Parameters[0].Description)
	assert.Equal(t, "x", doc.Operation.Parameters[0].Example)
	assert.Equal(t, "Use ?limit=10 to page.", doc.Operation.Responses["200"].Description)
	assert.Equal(t, "string", doc.Operation.Responses["200"].Content["application/json"].Schema.Type)
	assert.Equal(t, "required", doc.Operation.Responses["400"].Description)
}

func TestParseOpenAPIDocCommentIgnoredDirectivesLeaveNoPartialObjects(t *testing.T) {
	doc, ok := _ParseOpenAPIDocComment(`
@goai.summary Keep the document parsed.
@goai.example param query q name
@goai.example request application/json name
@goai.example response 200 application/json name
@goai.requestBody.description
@goai.externalDocs.description
`, "Get")
	require.True(t, ok)
	assert.Empty(t, doc.Operation.Parameters)
	assert.Nil(t, doc.Operation.RequestBody)
	assert.Empty(t, doc.Operation.Responses)
	assert.Nil(t, doc.Operation.ExternalDocs)
}

func TestParseOpenAPIDocCommentQuotedOptionValueKeepsSpaces(t *testing.T) {
	doc, ok := _ParseOpenAPIDocComment(`@goai.endpoint GET /x
@goai.param query q string required "Filter, as a=b pairs." example="hello world" default="123"
@goai.param query n integer optional "Count." default="7"
@goai.response 200 "OK." mediaType=application/json type=object example={"a":"x= y","b":1}`, "Get")
	require.True(t, ok)

	q := _FindParameter(t, doc.Operation.Parameters, "query", "q")
	assert.Equal(t, "Filter, as a=b pairs.", q.Description)
	assert.Equal(t, "hello world", q.Example)
	assert.Equal(t, "123", q.Schema.Default)
	assert.Equal(t, "7", _FindParameter(t, doc.Operation.Parameters, "query", "n").Schema.Default, "a quoted default stays a string")
	assert.Equal(t, map[string]any{"a": "x= y", "b": float64(1)}, doc.Operation.Responses["200"].Content["application/json"].Example)
}

func TestParseOpenAPIDocCommentAcceptsDirectivesWithoutDescription(t *testing.T) {
	doc, ok := _ParseOpenAPIDocComment(`@goai.endpoint POST /x
@goai.param query q string required
@goai.param query empty string optional ""
@goai.requestBody required application/json object
@goai.header 200 X-Trace string`, "Post")
	require.True(t, ok)

	q := _FindParameter(t, doc.Operation.Parameters, "query", "q")
	assert.True(t, q.Required)
	assert.Empty(t, q.Description)
	assert.False(t, _FindParameter(t, doc.Operation.Parameters, "query", "empty").Required)
	require.NotNil(t, doc.Operation.RequestBody)
	assert.True(t, doc.Operation.RequestBody.Required)
	assert.Contains(t, doc.Operation.RequestBody.Content, "application/json")
	require.Contains(t, doc.Operation.Responses, "200")
	assert.Contains(t, doc.Operation.Responses["200"].Headers, "X-Trace")
	assert.Empty(t, doc._Warnings)
}

func TestParseOpenAPIDocCommentDecodesQuotedPlainTextOptions(t *testing.T) {
	doc, ok := _ParseOpenAPIDocComment(`@goai.endpoint GET /x
@goai.example response 200 application/json named "Positional" "v" description="two words" summary="say \"hi\"" externalValue="https://example.com/x?a=b" x-meta={"a":"b c"} x-code="12"
@goai.param query q string required "Query." style="form" example="42"
@goai.response 201 "Created." mediaType="text/plain" type=string`, "Get")
	require.True(t, ok)

	named := doc.Operation.Responses["200"].Content["application/json"].Examples["named"]
	require.NotNil(t, named)
	assert.Equal(t, "two words", named.Description)
	assert.Equal(t, `say "hi"`, named.Summary)
	assert.Equal(t, "https://example.com/x?a=b", named.ExternalValue)
	assert.Equal(t, map[string]any{"a": "b c"}, named.Extensions["x-meta"])
	assert.Equal(t, "12", named.Extensions["x-code"], "a quoted number stays a string")
	q := _FindParameter(t, doc.Operation.Parameters, "query", "q")
	assert.Equal(t, "form", q.Style)
	assert.Equal(t, "42", q.Example, "typed values keep their quoted-string meaning")
	assert.Contains(t, doc.Operation.Responses["201"].Content, "text/plain")
}

func TestParseOpenAPIDocCommentRejectsEmptyAndMalformedDirectivesWithWarnings(t *testing.T) {
	const prefix = "@goai.endpoint GET /x\n@goai.summary Keep\n@goai.operationId keep\n@goai.tag Kept\n"
	for _, tc := range []struct {
		_Name string
		_Line string
	}{
		{_Name: "empty summary", _Line: "@goai.summary"},
		{_Name: "empty operationId", _Line: "@goai.operationId   "},
		{_Name: "empty tag", _Line: "@goai.tag"},
		{_Name: "empty description", _Line: "@goai.description"},
		{_Name: "example with an unclosed summary quote and no value", _Line: `@goai.example response 200 application/json named "Unclosed summary 1`},
		{_Name: "unclosed param option quote", _Line: `@goai.param query q string optional example="not closed`},
		{_Name: "missing requirement token", _Line: "@goai.param query q string"},
		{_Name: "short link", _Line: "@goai.link 200"},
		{_Name: "unknown directive", _Line: "@goai.paramm query q string required"},
		{_Name: "param description in the requirement slot", _Line: `@goai.param query q string "Filter" example=1`},
		{_Name: "param option in the requirement slot", _Line: "@goai.param query q string example=1"},
		{_Name: "param unknown requirement token", _Line: `@goai.param query q string maybe "Filter"`},
		{_Name: "requestBody description in the type slot", _Line: `@goai.requestBody required application/json "Some body." example={"a":1}`},
		{_Name: "requestBody option in the type slot", _Line: "@goai.requestBody required application/json schemaType=Foo"},
		{_Name: "requestBody unknown requirement token", _Line: "@goai.requestBody maybe application/json object"},
		{_Name: "header description in the type slot", _Line: `@goai.header 200 X-Trace "Request trace." required`},
		{_Name: "header option in the type slot", _Line: "@goai.header 200 X-Trace example=1"},
	} {
		t.Run(tc._Name, func(t *testing.T) {
			doc, ok := _ParseOpenAPIDocComment(prefix+tc._Line, "Get")
			require.True(t, ok)

			require.Len(t, doc._Warnings, 1)
			assert.Equal(t, "Keep", doc.Operation.Summary)
			assert.Equal(t, "keep", doc.Operation.OperationID)
			assert.Equal(t, []string{"Kept"}, doc.Operation.Tags)
			assert.Empty(t, doc.Operation.Parameters)
			assert.Nil(t, doc.Operation.RequestBody)
			assert.Empty(t, doc.Operation.Responses)
			assert.Empty(t, doc.Operation.Extensions)
			assert.Empty(t, doc.Operation.Description)
			assert.NoError(t, errors.Join(doc._Errors...))
		})
	}
}

// A field that opens with an apostrophe, as in English prose, is not an unclosed quote, so the directive still applies.
func TestParseOpenAPIDocCommentLeadingApostropheIsNotAnUnclosedQuote(t *testing.T) {
	doc, ok := _ParseOpenAPIDocComment("@goai.endpoint GET /x\n@goai.response 200 Returns '90s records", "Get")
	require.True(t, ok)

	assert.Empty(t, doc._Warnings)
	assert.Contains(t, doc.Operation.Responses, "200")
}

// An empty fragment name stays a fatal unknown-fragment problem, as before warnings existed, instead of a warning.
func TestParseOpenAPIDocCommentEmptyFragmentStaysAnError(t *testing.T) {
	doc, ok := _ParseOpenAPIDocComment("@goai.endpoint GET /x\n@goai.fragment", "Get")
	require.True(t, ok)

	assert.Empty(t, doc._Warnings)
	assert.ErrorContains(t, errors.Join(doc._Errors...), "unknown docstring fragment")
}

func TestParseOpenAPIDocCommentKeepsWarningsWhenNothingParses(t *testing.T) {
	doc, ok := _ParseOpenAPIDocComment("@goai.link 200\n@goai.summary", "Get")
	assert.False(t, ok, "a doc with no valid directive yields no operation")
	require.NotNil(t, doc)
	assert.Len(t, doc._Warnings, 2)
	assert.Empty(t, doc.Endpoints)

	doc, ok = _ParseOpenAPIDocComment("Get returns plain prose without directives.", "Get")
	assert.False(t, ok)
	assert.Nil(t, doc)
}

func TestParseOpenAPIDocCommentAcceptsEveryRequirementSynonym(t *testing.T) {
	doc, ok := _ParseOpenAPIDocComment(`@goai.endpoint POST /x
@goai.param query a string required
@goai.param query b string optional "B."
@goai.param query c string TRUE example=1
@goai.param query d string false
@goai.param query e string Yes
@goai.param query f string no "F." example=2
@goai.requestBody optional application/json object "Body."
@goai.header 200 X-Trace string "Trace." required`, "Post")
	require.True(t, ok)

	assert.Empty(t, doc._Warnings)
	required := map[string]bool{}
	for _, param := range doc.Operation.Parameters {
		required[param.Name] = param.Required
	}

	assert.Equal(t, map[string]bool{"a": true, "b": false, "c": true, "d": false, "e": true, "f": false}, required)
	require.NotNil(t, doc.Operation.RequestBody)
	assert.False(t, doc.Operation.RequestBody.Required)
	assert.Contains(t, doc.Operation.Responses["200"].Headers, "X-Trace")

	onlyBad, ok := _ParseOpenAPIDocComment("@goai.param query q string example=1", "Post")
	assert.False(t, ok)
	require.NotNil(t, onlyBad)
	assert.Len(t, onlyBad._Warnings, 1)
}
