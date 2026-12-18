---
name: goai-docstring
description: Use when documenting gone framework Go handlers, handler receiver methods, request or response DTO structs, or OpenAPI metadata with goai doc comments, @goai directives, goai struct tags, schemaType, requestBody, response, param, and generated spec checks.
---

# Goai Docstring

## Overview

goai docstrings are OpenAPI metadata embedded in Go comments. Only `@goai.*` directives are parsed; ordinary comments remain private source documentation. The default extractor reads handler receiver method comments plus the handler type doc; package-level functions are not parsed. Do not use swaggo annotations such as `@Summary`, `@Param`, `@Success`, `@Failure`, `@Router`, `@Accept`, or `@Produce`.

## When to Use

- Adding or reviewing OpenAPI docs for `ghttp` handlers.
- Writing handler struct comments, handler receiver method comments, DTO structs, or `goai:"..."` schema tags.
- Checking generated `goai` YAML for route, schema, request, response, parameter, tag, security, or example drift.

Do not use when the project documents operations through `goai.Register` or `SpecProvider` only.

## Placement

| Location | Put Here |
| --- | --- |
| Handler struct doc | Shared `@goai.tag`, `@goai.security`, `@goai.server`, `@goai.externalDocs`. |
| Handler receiver method doc | `@goai.endpoint`, summary, description, operationId, param, requestBody, response, examples, links, callbacks, and endpoint-scoped overrides. |
| DTO struct doc | Go type comment plus optional `@goai.schemaName PublicComponentName` or `@goai.componentName PublicComponentName`. |
| DTO fields | `json` tags and `goai:"description=...;example=...;minLength=...;maximum=..."` schema metadata. |

Route walking remains authoritative for method and path topology. `@goai.endpoint METHOD /path` documents and validates intent; when its static path segments match a walked route but path parameter names differ, goai emits the docstring endpoint path as the canonical OpenAPI path. Use this for public contract names such as `{id}` or semantic names such as `{file_type}` without changing runtime routing. When one handler method is mounted on multiple paths, repeat `@goai.endpoint` for every documented route and use `@goai.endpoint.<directive> METHOD /path ...` for metadata that belongs to only one of those declared endpoints. Endpoint-scoped directives do not declare routes by themselves.

## Quick Reference

| Need | Directive |
| --- | --- |
| Operation | `@goai.endpoint POST /v1/invoices` |
| Endpoint-scoped override | `@goai.endpoint.param GET /v1/customers/{customer_id}/invoices path customer_id string required "Customer ID."` |
| Summary | `@goai.summary Create an invoice` |
| Description | repeat `@goai.description ...` lines |
| Query/path/header param | `@goai.param query limit integer optional "Page size." default=25` |
| JSON request body | `@goai.requestBody required application/json object "Invoice payload." schemaType=CreateInvoiceRequest` |
| JSON response | `@goai.response 201 "Invoice created." mediaType=application/json schemaType=CreateInvoiceResponse` |
| Error response | `@goai.response 400 "Invalid invoice payload." mediaType=application/json schemaType=ErrorResponse` |
| Header | `@goai.header 201 X-Request-ID string "Request trace ID." required` |
| Example | `@goai.example response 201 application/json created example={"summary":"Created","value":{"id":"inv_123"}}` |
| Security | `@goai.security OAuth2 invoices:write` or `@goai.security none` |
| Link/callback/extension | `@goai.link ...`, `@goai.callback name {...}`, `@goai.extension x-key {...}` |
| Registered description text | `@goai.fragment refund-policy` |
| Long descriptions | repeat `@goai.requestBody.description`, `@goai.response.description`, `@goai.header.description`, `@goai.link.description`, `@goai.example.description`, `@goai.server.description`, `@goai.externalDocs.description` |

Use `schemaType=SomeStruct` for local DTOs and `schemaType=alias.SomeStruct` for imported DTOs. Generics such as `Page[Item]` and `alias.Page[alias.Item]` are supported. The alias must match the handler file import alias. Explicit `schema={...}` wins over struct resolution. Use compact one-line JSON for `schema=...`, `example=...`, callbacks, and extensions.

## Values Known at Startup

For enum values or description text that only exist when the program starts, register them during package initialization:

```go
func init() {
	goai.RegisterEnum(func() []InvoiceStatus { return billing.InvoiceStatuses() })
	goai.RegisterFragment("refund-policy", func() string { return billing.RefundPolicyMarkdown() })
}
```

`RegisterEnum[T]` fills `enum` on every schema built for the named string or integer type `T`, including `schemaType=` structs, `@goai.param` types, and pointer or slice elements; an explicit `enum=` replaces those values for that one schema. `@goai.fragment <name>` inserts the registered text where it appears among `@goai.description` lines; struct tags cannot use fragments. A used enum without values or an unregistered fragment name makes `Document.Err` non-nil, and `EmitYAML`, `RunCLI`, `RunCLIFromConfig`, and the runtime `Handler` then fail instead of emitting an incomplete spec.

## Multiple Endpoints

Use repeated `@goai.endpoint` lines when the same method serves multiple API paths. Put only truly shared metadata on the normal directives. Put path-specific metadata, including summary, description, params, request bodies, responses, and nested descriptions, on `@goai.<directive>[index]`.

```go
// Index lists invoices.
//
// @goai.endpoint GET /v1/customers/{customer_id}/invoices
// @goai.endpoint GET /v1/invoices
// @goai.summary[0] List a customer's invoices
// @goai.description[0] Returns the invoices billed to one customer.
// @goai.summary[1] List invoices
// @goai.description[1] Returns invoices across all customers.
// @goai.operationId[0] billing.listCustomerInvoices
// @goai.operationId[1] billing.listInvoices
// @goai.param query limit integer optional "Page size."
// @goai.param[0] path customer_id string required "Customer ID."
// @goai.response 200 "OK" mediaType=application/json schemaType=InvoiceListResponse
func (h *BillingHandler) Index(ctx channel.HandlerContext, req *ghttp.Request, resp *ghttp.Response, params map[string]any) ghttp.ErrorResponse {
	return nil
}
```

In this example `summary[0]`, `description[0]`, `operationId[0]`, and `param[0]` apply only to the first declared endpoint, while `summary[1]`, `description[1]`, and `operationId[1]` apply only to the second. Give each endpoint its own `operationId[index]`; otherwise every endpoint of the method gets the same generated operationId. Plain `@goai.summary` or `@goai.description` remains shared by all declared endpoints. Use the longer `@goai.endpoint.<directive> METHOD /path ...` form when the endpoint index would be unclear.

## Struct Tags

Supported `goai:"..."` keys: `title`, `description`/`desc`, `example`, `default`, `format`, `enum`, `pattern`, `minLength`, `maxLength`, `minimum`, `maximum`, `exclusiveMinimum`, `exclusiveMaximum`, `multipleOf`, `minItems`, `maxItems`, `uniqueItems`, `minProperties`, `maxProperties`, `readOnly`, `writeOnly`, `deprecated`, `nullable`.

Prefer adding `example=...` to DTO fields whenever the OpenAPI contract has a clear representative value. Struct tag examples are parsed by the generated schema type: string values stay strings, integers become JSON numbers, number fields become JSON numbers, booleans become JSON booleans, and array/object examples must be compact JSON.

Unknown keys are silently ignored, so typo checks must inspect generated YAML, not just Go source.

## Example

```go
// CreateInvoiceRequest is the request body for POST /v1/invoices.
//
// @goai.schemaName CreateInvoiceRequest
type CreateInvoiceRequest struct {
	CustomerID  string `json:"customer_id" goai:"description=Stable customer identifier;example=cus_123;minLength=1"`
	AmountCents int    `json:"amount_cents" goai:"description=Invoice amount in cents;example=1200;minimum=1"`
	CallbackURL string `json:"callback_url,omitempty" goai:"description=Webhook URL called after creation;example=https://example.com/callback;format=uri"`
}

// CreateInvoiceResponse is returned after an invoice is created.
type CreateInvoiceResponse struct {
	ID     string `json:"id" goai:"description=Created invoice identifier;example=inv_123"`
	Status string `json:"status" goai:"description=Initial invoice status;enum=pending,paid,void"`
}

// BillingHandler keeps shared OpenAPI metadata for billing operations.
//
// @goai.tag Billing
// @goai.security OAuth2 invoices:write
type BillingHandler struct {
	ghttp.DefaultHTTPHandlerTask
}

// Create creates an invoice for a customer.
//
// @goai.endpoint POST /v1/invoices
// @goai.summary Create an invoice
// @goai.description Creates an invoice and optionally registers a creation callback.
// @goai.operationId billing.createInvoice
// @goai.requestBody required application/json object "Invoice payload." schemaType=CreateInvoiceRequest
// @goai.response 201 "Invoice created." mediaType=application/json schemaType=CreateInvoiceResponse
// @goai.response 400 "Invalid invoice payload." mediaType=application/json schemaType=ErrorResponse
// @goai.example response 201 application/json created example={"summary":"Created","value":{"id":"inv_123","status":"pending"}}
func (h *BillingHandler) Create(ctx channel.HandlerContext, req *ghttp.Request, resp *ghttp.Response, params map[string]any) ghttp.ErrorResponse {
	return nil
}
```

## Check Before Completing

- Every parsed line starts with `@goai.`; no swaggo annotation remains.
- Shared metadata is on the handler struct; endpoint-specific metadata is on the method.
- Every mounted route that should receive method-level docs has its own `@goai.endpoint METHOD /path` line.
- Endpoint-specific metadata uses `@goai.<directive>[index]` when the endpoint order is clear; the index is zero-based and follows the repeated `@goai.endpoint` lines.
- Use `@goai.endpoint.<directive> METHOD /path ...` only when the endpoint index would be unclear; it must repeat the exact method and path from a declared `@goai.endpoint` line.
- Each request/response body references the full DTO with `schemaType` or explicit `schema`, not a single JSON field as a body param.
- Path params in `@goai.param path ... required` match the route template names.
- If the generated route uses implementation-derived names but the public API contract uses names such as `{id}` or `{file_type}`, write the public names in `@goai.endpoint`; goai will canonicalize matching route candidates to those names.
- Path params that exist on only one mounted endpoint use `@goai.param[index]` or long-form `@goai.endpoint.param`, not shared `@goai.param`.
- DTO fields have correct `json` tags; optional fields use `omitempty` only when optional in the API.
- DTO field constraints use supported `goai:"..."` keys only; add representative examples where useful, and remember unknown keys are ignored.
- Every `@goai.fragment` name is registered with `goai.RegisterFragment`, and every `goai.RegisterEnum` source used by the spec returns at least one value; otherwise generation fails with `Document.Err`.
- Docstring extraction is enabled with `OperationDocExtractor: goai.DefaultOperationDocExtractor()` or `enableDocstringExtraction: true` in `goai.yaml`.
- `goai.yaml` is optional for simple single-output generators because `goai.RunCLI` can receive `RunOptions` directly. Prefer `goai.yaml` with `RunCLIFromConfig` when the project needs multiple profile outputs, base-spec merge settings, security schemes, servers, path exclusions, or non-code-owned generation policy.
- Generate the spec, then inspect YAML for path, method, operationId, tags, security, requestBody, responses, examples, and component schema names.

## Verification

For this repo's smoke test:

```bash
go run ./goai/examples/docstring > /tmp/goai-docstring.yaml
rg -n "operationId: books.list|BookPage|requestBody|responses:" /tmp/goai-docstring.yaml
```

For a project handler, run its goai generator, for example `go run ./cmd/goaispec -o /tmp/openapi.yaml` or `goai emit --root . -o /tmp/openapi.yaml`, then inspect the exact generated operation and component schema.

## Common Mistakes

| Mistake | Fix |
| --- | --- |
| Writing `@Summary`, `@Param`, `@Router`, `@Success`. | Replace with `@goai.summary`, `@goai.param`, `@goai.endpoint`, `@goai.response`. |
| Documenting a JSON body field as `@goai.param body customer_id ...`. | Use one `@goai.requestBody ... schemaType=RequestDTO`. |
| Putting all directives on the method. | Move shared tag/security/server docs to the handler struct. |
| Using `@goai.endpoint.param` without a matching `@goai.endpoint` line. | Add the endpoint declaration; scoped directives are overrides, not route declarations. |
| Putting a path param shared across one handler method but absent from some mounted routes on `@goai.param`. | Move it to `@goai.endpoint.param METHOD /path ...` for only the route that has that path variable. |
| Relying on Go field comments for schema descriptions. | Add `goai:"description=..."` tags to DTO fields. |
| Placing docs on package-level helper functions. | Put parsed directives on the handler receiver method. |
| Expecting a verb the handler only inherits from a project base type to appear in the spec. | goai emits only methods declared on the handler type; declare the method on the handler. `goai.Register(&Leaf{}, "POST", ...)` also emits an inherited method, but only when no declared method already covers that HTTP method (a declared `Index` covers GET). |
| Misspelling `goai` tag keys. | Check generated YAML because unknown keys are ignored. |
| Misspelling a directive (`@goai.paramm`), leaving it empty, leaving out its required fields, or leaving a quote open. | Read the generator's `goai: warning:` lines, which name the handler method and directive kind; it skips the directive without failing the run. |
| Assuming comments changed routing or status codes. | Check actual route registration and handler response behavior. |
