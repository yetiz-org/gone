# goai — OpenAPI 3.0.3 generator for the gone framework

`goai` walks a `gone-framework` route tree and emits an OpenAPI 3.0.3 YAML
document that downstream tooling (Swagger UI, Redoc, Spectral, code
generators) can consume directly.

It is intentionally additive to `ghttp`: nothing in this package mutates
existing route or handler types, so adopting goai costs nothing for code
that does not register with it. Operations that *do* register with
`goai.Register` get fully fleshed-out request/response schemas; the rest
appear with auto-discovered paths and method shapes only.

---

## Why goai

| Existing pain                                                 | goai's answer                                                                   |
| ------------------------------------------------------------- | ------------------------------------------------------------------------------- |
| Hand-edited OpenAPI files drift from the route tree           | `Walk` reflects the live route tree → drift is detectable on every CI run.      |
| Code-first generators force handlers into a particular shape  | goai is **opt-in**; handlers stay vanilla `ghttp.HandlerTask` types.            |
| Generators clobber hand-tuned prose, examples, and `x-*` tags | `Merge3Way` keeps hand-tuned content; auto-discovered entries fill gaps only.   |
| Per-environment specs (public vs. internal) need rebuilds     | `Profile` + `Selector` scope the same route tree to multiple output buckets.   |

---

## OpenAPI 3.0.3 coverage

Every Object defined by [OpenAPI 3.0.3](https://spec.openapis.org/oas/v3.0.3)
has a Go counterpart in `openapi.go`:

| Spec object                 | Go type                  | Notes                                                                |
| --------------------------- | ------------------------ | -------------------------------------------------------------------- |
| OpenAPI Object              | `Document`               | Root, with `Extensions` for `x-*` keys.                              |
| Info Object                 | `Info`                   | Includes `termsOfService`, `contact`, `license`.                     |
| Contact Object              | `Contact`                |                                                                      |
| License Object              | `License`                |                                                                      |
| Server Object               | `Server`                 | Supports `variables`.                                                |
| Server Variable Object      | `ServerVariable`         |                                                                      |
| Components Object           | `Components`             | All nine sub-maps: schemas, responses, parameters, examples, requestBodies, headers, securitySchemes, links, callbacks. |
| Paths Object                | `map[string]*PathItem`   | Map keyed by URL template.                                            |
| Path Item Object            | `PathItem`               | Includes `$ref`, `servers`, all eight HTTP verbs.                    |
| Operation Object            | `Operation`              | Includes `externalDocs`, `callbacks`, `servers`.                     |
| External Documentation      | `ExternalDocumentation`  |                                                                      |
| Parameter Object            | `Parameter`              | Includes `deprecated`, `allowEmptyValue`, `explode`, `allowReserved`, `examples`, `content`. |
| Request Body Object         | `RequestBody`            |                                                                      |
| Media Type Object           | `MediaType`              | Includes multi-`examples` and `encoding`; non-empty `examples` replaces `example` on emit, as OAS 3.0.3 makes them exclusive. |
| Encoding Object             | `Encoding`               |                                                                      |
| Responses Object            | `map[string]*Response`   |                                                                      |
| Response Object             | `Response`               | Includes `links`.                                                    |
| Callback Object             | `Callback`               | Modeled as `map[string]*PathItem`.                                   |
| Example Object              | `Example`                |                                                                      |
| Link Object                 | `Link`                   |                                                                      |
| Header Object               | `Header`                 | Mirrors the parameter shape (no `name`/`in`).                        |
| Tag Object                  | `Tag`                    | Includes `externalDocs`.                                             |
| Reference Object            | `$ref` field on Schema   |                                                                      |
| Schema Object               | `Schema`                 | Full validation surface — see [Schema reference](#schema-reference). |
| Discriminator Object        | `Discriminator`          |                                                                      |
| XML Object                  | `XML`                    |                                                                      |
| Security Scheme Object      | `SecurityScheme`         | apiKey, http, oauth2, openIdConnect.                                 |
| OAuth Flows Object          | `OAuthFlows`             | implicit, password, clientCredentials, authorizationCode.            |
| OAuth Flow Object           | `OAuthFlow`              |                                                                      |
| Security Requirement Object | `[]map[string][]string`  |                                                                      |
| **Specification Extensions** | `Extensions map[string]any` (inline yaml) | Available on every object that allows `x-*` per the spec. |

> If a downstream validator (Spectral, Redocly Lint) flags any spec field
> goai cannot emit, that is a bug — please open an issue.

---

## Installation

`goai` lives inside the `gone` module. Use it from any project that already
imports `gone`:

```go
import "github.com/yetiz-org/gone/goai"
```

There is no separate Go module. A CLI binary `goai` (in
[`cmd/goai`](./cmd/goai)) provides `emit`, `merge`, `lint`, and
`version` subcommands. Route walking still requires a project-side
binary that imports the project's handler package at compile time
(typically `cmd/goaispec`); `goai emit` is a convenience wrapper that
locates and runs it. See [Quick start](#quick-start) below.

---

## Quick start

### 1. Build a route tree

```go
route := ghttp.NewSimpleRoute()
route.SetEndpoint("/hello", &HelloHandler{})
route.SetEndpoint("/api/v1/me", &MeHandler{})
```

### 2. Generate the spec from a CLI

Add a `cmd/goaispec/main.go` to your project:

```go
package main

import (
    "github.com/yetiz-org/gone/ghttp"
    "github.com/yetiz-org/gone/goai"
    "myproject/handlers"
)

func main() {
    goai.RunCLI(
        func() ghttp.RouteEntriesProvider { return handlers.NewAppRoute() },
        goai.RunOptions{
            Title:         "My API",
            Version:       "1.0.0",
            DefaultOutput: "docs/openapi/openapi.generated.yaml",
            Servers: []goai.Server{
                {URL: "https://api.example.com"},
            },
        },
    )
}
```

Run it:

```bash
go run ./cmd/goaispec               # writes to DefaultOutput
go run ./cmd/goaispec -o /tmp/x.yaml
go run ./cmd/goaispec -o -          # writes to stdout
goai emit --root . -o /tmp/x.yaml   # delegates to ./cmd/goaispec; -o is forwarded
```

### 3. Serve the spec at runtime

```go
route.SetEndpoint("/openapi.yaml", goai.Handler(route,
    goai.WithRuntimeBuildOptions(goai.BuildOptions{
        Title:   "My API",
        Version: "1.0.0",
    }),
    goai.WithRuntimeCacheTTL(30*time.Second),
))
```

Now `GET /openapi.yaml` returns the live spec.

See the [`examples/`](./examples) directory for runnable code. Each
sub-directory is a self-contained `main.go`:

| Path                          | What it shows                                                       |
| ----------------------------- | ------------------------------------------------------------------- |
| `examples/quickstart/`        | Minimum viable pipeline: route → Walk → Build → EmitYAML.           |
| `examples/customschema/`      | `goai.Register` + struct tags (`goai:"..."`) for typed schemas.     |
| `examples/docstring/`         | Handler doc comments with `@goai.*` OpenAPI directives.              |
| `examples/full/`              | Every `RunOptions` field, including License, ServerVariables.       |
| `examples/runtime/`           | Mounting the runtime handler at `/openapi.yaml`.                    |
| `examples/merge/`             | Three-way merge with a hand-tuned baseline.                         |

Run any of them:

```bash
go run ./goai/examples/quickstart
go run ./goai/examples/docstring
go run ./goai/examples/full -o -
go run ./goai/examples/merge
```

---

## Core concepts

### The pipeline

```
route (RouteEntriesProvider)
        │
        ▼
   goai.Walk         → []OperationCandidate     (one per discovered HTTP op)
        │
        ▼
   goai.Build        → *Document                (filtered by optional Profile)
        │
        ▼
   goai.EmitYAML     → []byte                   (deterministic, 2-space indent)
        │
   (optional) goai.Merge3Way
        │
        ▼
        file / stdout / runtime response
```

`RunCLI` is a thin wrapper around the pipeline that adds flag parsing,
output handling, and three-way merge. Use it from project-side `main.go`
binaries; call the lower-level functions directly for non-CLI use cases
(tests, code generation, runtime serving).

### Walker rules

`goai.Walk` reflects on each handler to decide which operations to emit:

- A handler-method counts as **implemented** when its source location is
  *not* `<autogenerated>`. This catches both direct definitions on the
  leaf type and hand-written overrides of an embedded default — without
  forcing you to register every method explicitly.
- A method the handler only inherits from an embedded type is **not**
  implemented, even when a project base type (itself embedding
  `ghttp.DefaultHTTPHandlerTask`) declares it. Project bases commonly
  declare every verb as a "method not allowed" stub, which reflection
  cannot tell apart from a real shared implementation. To document an
  inherited method, declare it on the leaf type. Registering the HTTP
  method, as in `goai.Register(&Leaf{}, "POST", ...)`, also emits it on
  the bare path, but only when no method the leaf declares already maps
  to that HTTP method (a declared `Index` covers GET). Once a handler has
  any registration, only its registered methods are emitted.
- The walker emits one operation per (path, HTTP method).
- `Index` and `Get` distinguish collection vs. item endpoints: a handler
  that defines BOTH `Index` and at least one of `Get`/`Patch`/`Put`/
  `Delete` is "collection-style", and the item-level methods get an
  appended `/{id}` path. Handlers with only item-level methods (e.g. a
  `/me` resource that only defines `Get`) emit on the bare path.

### Acceptance-driven security and parameters

Acceptances on a route node can implement these optional interfaces:

- `goai.SecurityProvider` — declare an `(scheme, scopes)` requirement.
  The walker collects every provider on the route's acceptance chain and
  attaches them to each operation.
- `goai.MethodAwareSecurityProvider` — method-specific variant of
  `SecurityProvider`. An empty scheme exempts only that acceptance for the
  method; active sibling and Spec requirements remain. A nonempty result
  takes precedence over static-provider or classifier inference for that
  acceptance.
- `goai.PathParamInjector` — declare path parameters this acceptance
  injects into the request (e.g. an `OrgScope` acceptance that prepends
  `/{organization_id}`).
- `goai.PathAwareParamInjector` — path-aware variant for acceptances reused
  under multiple route subtrees.
- `goai.EmissionAwareParamInjector` — receives `EmissionContext` so an
  injector can distinguish collection vs. item-level operations.
- `goai.ProfileScope` — declare which output profiles the operation
  belongs to (e.g. `mgmt-only`).
- `goai.ItemIDProvider` — let a handler override the generated item
  placeholder name instead of the default `<last-segment>_id`.
- `goai.Hidden` — drop framework-internal handlers from generated specs.

Use these when documenting cross-cutting middleware behavior. For
per-handler overrides, prefer `goai.Register` or `SpecProvider`.

Acceptance requirements are combined with **AND** in one OpenAPI security
requirement; repeated uses of the same scheme union their scopes. Spec
`WithSecurity` entries remain **OR** alternatives, each combined with the
acceptance requirements, including classifier-derived siblings. When an
acceptance's static `SecurityProvider` advertises a scheme but its
method-aware result is empty, the operation emits `security: []` only when
no acceptance or Spec requirements remain.
Doc-comment security fills an unset operation only; it cannot replace
acceptance/Spec security or an explicit empty override.

After upgrading, regenerate OpenAPI artifacts and reload their downstream
consumers. If using `Merge3Way`, review and update existing explicit
operation security in the curated spec: it takes precedence over newly
generated security.

### Per-handler customization

Two equivalent paths:

**`goai.Register` (recommended for most cases):**

```go
goai.Register(handler.HandlerInvoices, "Post",
    (*CreateInvoiceRequest)(nil),
    (*CreateInvoiceResponse)(nil),
    goai.WithSummary("Create a new invoice"),
    goai.WithTag("Invoice"),
    goai.WithExample("application/json", exampleRequest),
    goai.WithResponse("201", "Invoice created.", goai.WithResponseExample(exampleResponse)),
    goai.WithSecurity("OAuth2", "invoices:write"),
)
```

**`SpecProvider` interface (when registration is awkward, e.g. inside a
codegen-managed file):**

```go
// Catch-all: applies to every HTTP method on this handler.
func (h *MeHandler) GOAISpec() goai.Spec {
    return goai.NewSpec(
        goai.WithTag("User"),
        goai.WithSecurity("OAuth2", "openid"),
    )
}

// Per-method override: only the Get() method gets this Spec, overriding
// whatever GOAISpec returned. Method names mirror the handler struct's
// HTTP method functions (Get → GOAIGetSpec, Post → GOAIPostSpec, ...).
func (h *MeHandler) GOAIGetSpec() goai.Spec {
    return goai.NewSpec(
        goai.WithSummary("Get the current user"),
        goai.WithTag("User"),
        goai.WithSecurity("OAuth2", "openid"),
    )
}
```

Available per-method providers: `IndexSpecProvider`, `GetSpecProvider`,
`HeadSpecProvider`, `CreateSpecProvider`, `PostSpecProvider`, `PatchSpecProvider`,
`PutSpecProvider`, `DeleteSpecProvider`, `OptionsSpecProvider`,
`TraceSpecProvider`. Implement only the ones whose Go method the handler
exposes.

The walker prefers `Register`. The `SpecProvider` family runs only when no
registry entry exists for that handler+method. Per-method providers take
precedence over the catch-all `SpecProvider` when both are implemented.

### Doc-comment fallback

Use doc-comment fallback when endpoint metadata belongs beside the handler
but should still be source-controlled as OpenAPI. The extractor reads only
namespaced `@goai.*` directives from the handler struct and method Go doc
comments; all other comment text remains private implementation
documentation and never flows into the generated yaml.

```go
goai.RunCLI(factory, goai.RunOptions{
    OperationDocExtractor: goai.DefaultOperationDocExtractor(),
})
```

or in `goai.yaml`:

```yaml
enableDocstringExtraction: true
docstringBuildTags:
  - api
```

Directive format:

| Directive | Shape |
| --- | --- |
| `@goai.endpoint` | `METHOD /path` |
| `@goai.endpoint.<directive>` | `METHOD /path <directive payload>` |
| `@goai.<directive>[index]` | `<directive payload>` scoped to the zero-based `@goai.endpoint` index |
| `@goai.summary` | `summary text` |
| `@goai.description` | `description line`; repeat to append lines |
| `@goai.fragment` | `name` of a fragment registered with `RegisterFragment`; inserts its text into the description at this position |
| `@goai.operationId` | `operation.id` |
| `@goai.tag` | `TagName`; repeat for multiple tags |
| `@goai.deprecated` | no arguments |
| `@goai.param` | `<in> <name> <type> <required\|optional> ["description"] [schemaType=GoStruct] [goType=GoStruct] [key=value...]` |
| `@goai.requestBody` | `<required\|optional> <mediaType> <type> ["description"] [schemaType=GoStruct] [goType=GoStruct] [key=value...]` |
| `@goai.response` | `<status> "description" [mediaType=...] [type=...] [schemaType=GoStruct] [goType=GoStruct] [schema=...] [example=...]` |
| `@goai.header` | `<status> <name> <type> ["description"] [required] [schemaType=GoStruct] [goType=GoStruct] [key=value...]` |
| `@goai.link` | `<status> <name> <operationId\|operationRef> "description" [parameters=...] [requestBody=...] [server=...] [x-...]` |
| `@goai.example` | `param <in> <name> <exampleName> "summary" <json-value>` |
| `@goai.example` | `request <mediaType> <exampleName> "summary" <json-value>` |
| `@goai.example` | `response <status> <mediaType> <exampleName> "summary" <json-value>` |
| `@goai.example` | `response <status> <mediaType> <exampleName> example={<Example Object>}` |
| `@goai.security` | `<scheme> [scope...]`, or `none` for explicit no security |
| `@goai.server` | `<url> "description"` |
| `@goai.externalDocs` | `<url> "description"` |
| `@goai.callback` | `<name> <compact-json-callback-object>` |
| `@goai.extension` | `<x-key> <json-value>` |
| `@goai.param.description` | `<in> <name> description line`; repeat to append lines |
| `@goai.requestBody.description` | `description line`; repeat to append lines |
| `@goai.response.description` | `<status> description line`; repeat to append lines |
| `@goai.header.description` | `<status> <name> description line`; repeat to append lines |
| `@goai.link.description` | `<status> <name> description line`; repeat to append lines |
| `@goai.example.description` | `param <in> <name> <exampleName> description line`; repeat to append lines |
| `@goai.example.description` | `request <mediaType> <exampleName> description line`; repeat to append lines |
| `@goai.example.description` | `response <status> <mediaType> <exampleName> description line`; repeat to append lines |
| `@goai.server.description` | `<url> description line`; repeat to append lines |
| `@goai.externalDocs.description` | `description line`; repeat to append lines |
| `@goai.schemaName` | Type doc comment only: stable `components.schemas` key for that struct |

For common scalar fields, use directive tokens. For the full OpenAPI object
surface, use compact JSON values on `schema=...`, `example=...`,
`@goai.callback`, and `@goai.extension`; JSON may contain quoted strings
with spaces, but each structured value must stay on one directive line.
A double-quoted `example=` or `default=` value, such as
`example="hello world"` or `default="123"`, is a JSON string: it may
contain spaces and stays a string whatever the schema type. A double-quoted
text option (`summary=`, `description=`, `externalValue=`, `style=`,
`format=`, `mediaType=`, `contentType=`, `content=`, `operationId=`,
`operationRef=`) stands for the text it quotes.

goai skips a directive that is unknown (for example a misspelled
`@goai.paramm`, or a line that names nothing after the prefix, such as
`@goai.`), empty (`@goai.summary` with no text), missing required fields, or
left with an option value whose double quote or JSON never closes
(`example="...`, `schema={...`, `enum=[...`). An unbalanced `[`, `{`, or
leading `"` among description words is literal text, so
`@goai.response 400 Use {id placeholder` keeps its description. For the
slot checks below and the unclosed check, an option is a token whose key,
before the first `=`, matches `[A-Za-z_][A-Za-z0-9_.-]*`, so a URL with a query
string fills a slot. In description text, as before, the first unquoted word
containing `=` still starts the options. Blank space between the
prefix and the name is tolerated, so `@goai. response 200 "OK."` still applies.
Only `param`, `requestBody`, `response`, `header`, `link`, `example`,
`callback`, `server`, and `externalDocs` are checked for an unclosed quote,
because only their parsers read quoted fields or JSON; other directives and
every `*.description` line take quotes literally. A mention of `@goai.` in the
middle of a comment line is prose, not a directive. Before a directive changes
anything, its leading positional tokens must fit its slot table, so a
description or an option never stands in for a missing token. A quoted token
fills a slot when its unquoted text fits the slot's class, so
`@goai.param query "my q" string required` and `@goai.response "200" "OK"`
apply. Blank space may appear only in a plain slot, a type such as
`"Pair[int, string]"`, or the parameters of a media type. Each slot has one class:

| Class | Accepts |
| --- | --- |
| status | `default`, three digits starting 1-5, or `1XX` to `5XX` |
| requirement | `required`, `optional`, `true`, `false`, `yes`, or `no`, in any case |
| media | its part before the first `;` contains `/` and neither `=` nor blank space, so `application/json;charset=utf-8` and `"application/json; charset=utf-8"` are legal and `mediaType=application/json` is not |
| method | `GET`, `PUT`, `POST`, `DELETE`, `OPTIONS`, `HEAD`, `PATCH`, or `TRACE`, in any case |
| path | a token starting with `/` without blank space; anything else may follow, so `/v1/{name=messages/*}` and `/x?y=1` are legal |
| type | a type spelling that is not an option or a bare flag word (`required`, `optional`, `deprecated`, `allowEmptyValue`, `allowReserved`): a Go type expression, which covers OpenAPI type words such as `object` and `string`, a `#/` reference, a `$ref:` or `ref:` target, or `array:` followed by a type spelling. A description such as `"Created."` is not a type, but a one-word description such as `Desc` reads as a type name, quoted or not |
| plain | not empty or only blank space, and not an option; an empty quoted token `""` keeps its position and fails the slot; a flag word is a valid name here, so a parameter may be named `deprecated`, and an operation reference such as `#/paths/~1x/get?v=1` is legal |

| Directive | Slots |
| --- | --- |
| `endpoint`, and the method and path of every `endpoint.*` form | method, path |
| `param` | plain (location), plain (name), type, requirement |
| `requestBody` | requirement, media, type |
| `response` | status |
| `header` | status, plain (name), type |
| `link` | status, plain (name), plain (operation) |
| `security`, `callback`, `extension` | plain |
| `example param` | plain (location), plain (name), plain (example name) |
| `example request` | media, plain (example name) |
| `example response` | status, media, plain (example name) |
| `param.description` | plain, plain |
| `response.description` | status |
| `header.description`, `link.description` | status, plain |
| `example.description` | as `example`, by its first token |

`summary`, `description`, `operationId`, `tag`, `deprecated`, `fragment`,
`server`, `externalDocs`, and the `operation`, `requestBody`, `server`, and
`externalDocs` description lines have no slot table: they take free text, a
list, or a URL that may contain `=`. `@goai.extension x-flag` with no value
emits `x-flag: ""`. Whatever an earlier directive set stays in place. Each skipped directive becomes a warning that names the handler
method, the directive kind when it is known, and a reason
(`unknown_directive`, `empty_payload`, `unclosed_quote`, or `malformed`), but
never the directive's text. A doc comment whose every directive is skipped
contributes nothing to the operation and still reports its warnings.
Warnings are deduplicated by handler method, directive kind, and reason, so
two identical problems in one method appear once. `Document.Warnings()`
returns them after `Build`; `RunCLI` and `RunCLIFromConfig` print each one
once to stderr as a `goai: warning:` line. Warnings never fail generation.
An unregistered or empty `@goai.fragment` stays a fatal error; its message
names the handler method (`goai: <handler>.<Method>: unknown docstring
fragment`) but not the fragment name.

#### Values known only at startup

Some allowed values and description text come from data the program assembles
at startup, such as the invoice statuses a billing package loads from configuration. Register them once during package
initialization instead of copying them into every tag and docstring:

```go
type InvoiceStatus string

func init() {
    goai.RegisterEnum(func() []InvoiceStatus { return billing.InvoiceStatuses() })
    goai.RegisterFragment("refund-policy", func() string { return billing.RefundPolicyMarkdown() })
}
```

```go
type CreateInvoiceRequest struct {
    Status InvoiceStatus `json:"status"` // enum comes from RegisterEnum
}

// Create creates an invoice.
//
// @goai.endpoint POST /invoices
// @goai.description Creates an invoice.
// @goai.fragment refund-policy
// @goai.param query notify_on InvoiceStatus optional "Send a notification when the invoice reaches this status."
// @goai.requestBody required application/json object "Invoice." schemaType=CreateInvoiceRequest
func (h *InvoiceHandler) Create(ctx channel.HandlerContext, req *ghttp.Request, resp *ghttp.Response, params map[string]any) ghttp.ErrorResponse {
    return nil
}
```

- `RegisterEnum[T]` applies to every schema built for the named string or
  integer type `T` (`int`, `int32`, `int64`, `uint`, `uint32`, or `uint64`
  kind), from reflection or from docstring source: struct fields,
  `schemaType=`, `@goai.param` types, and pointer or slice elements of `T`.
  An explicit `enum=` on a tag or directive replaces the registered values
  for that one schema, and an empty `enum=` keeps them; without a
  registration, tags keep appending as before.
- `@goai.fragment <name>` inserts the registered text where the directive
  appears among `@goai.description` lines. Struct tags cannot reference
  fragments.
- goai calls each source while it prepares a build, including every runtime
  `Handler` rebuild, and never reuses the result in a later build, so a
  document shows the values current when it was built. Within one build goai
  reuses the result where it can, but docstring extraction may call a source
  once per documented handler method; the number of calls is not part of the API.
  Parallel profile assembly never calls the sources. Keep
  sources deterministic and safe for concurrent use; when one is expensive or
  performs I/O, cache it yourself, e.g. `RegisterEnum(sync.OnceValue(load))`.
  Fragment text is inserted exactly as registered, blank lines and
  indentation included.
  A used enum without values, or an unregistered fragment name, makes
  `Document.Err` non-nil; `EmitYAML`, `RunCLI`, `RunCLIFromConfig`, and the
  runtime `Handler` then fail instead of emitting an incomplete spec.
- Registration panics on a nil source, a duplicate registration, an unnamed
  type such as plain `string`, or a fragment name containing blank space.

Conventions:

- Only lines starting with `@goai.` are parsed.
- `@goai.endpoint` documents and validates intent; the walked route method
  and path topology remain authoritative. When a declared endpoint has the
  same method and same static path segments as a walked route but different
  path parameter names, goai emits the docstring endpoint path as the
  canonical OpenAPI path. Use this to preserve public contract names such as
  `{id}` or semantic names such as `{file_type}` without changing runtime
  routing.
- Repeat `@goai.endpoint` when one handler method is mounted on multiple
  route paths. These endpoint lines are the only docstring declarations that
  decide which walked routes may receive method-level operation metadata.
- Use `@goai.<directive>[index]` when metadata belongs only to one declared
  endpoint. The index is zero-based and follows the order of repeated
  `@goai.endpoint` lines, for example `@goai.summary[0] List customer invoices`,
  `@goai.description[0] Returns invoices billed to one customer.`, and
  `@goai.param[1] query include string optional "Related resources"`.
  Plain directives such as `@goai.summary` remain shared by every declared
  endpoint. The indexed form works for operation-level directives such as
  summary, description, operationId, tags, deprecated, params, request bodies,
  responses, headers, links, examples, security, servers, external docs,
  callbacks, extensions, and nested description directives.
- Use the longer `@goai.endpoint.<directive> METHOD /path ...` form when the
  endpoint index would be unclear or fragile. Endpoint-scoped directives do not
  declare routes by themselves; the method and path must also appear in a
  `@goai.endpoint` line. Scoped operation metadata is merged only into matching
  route candidates, so one endpoint's variables or operation metadata do not
  leak into another endpoint that uses the same handler method.
- Put shared operation metadata such as tags and security on the handler
  struct doc comment; put `@goai.endpoint`, summary, operationId,
  parameters, request bodies, responses, examples, and per-method overrides
  on the handler method doc comment.
- Quote descriptions when they contain spaces.
- `type` may be a scalar OpenAPI schema type, `array:<itemType>`, or a
  `$ref`/`ref:` target. Use `schema={...}` for full Schema Object fields.
  Use `schemaType=SomeStruct` or `goType=SomeStruct` to reference a Go
  struct in the same package. Use `schemaType=packageAlias.SomeStruct` or
  `goType=packageAlias.SomeStruct` for an imported package; the alias must
  match the handler source import name. Type aliases that point to imported
  structs are resolved to the imported struct component. goai emits resolved
  structs under `components.schemas` and uses a `$ref`. Imported component
  names include the full import path, so same short names from different
  packages do not collapse into the wrong schema. Generic structs such as
  `Page[Item]` are supported. A generic instantiation keeps its readable key
  (`page.Page.models.User`) when that spelling is lossless: it survives
  sanitizing unchanged and its type arguments use only identifiers,
  selectors, pointers, slices, maps, and generic instantiations of those.
  Otherwise (non-ASCII names, struct literals, arrays with a length, chan,
  func, or interface arguments, an argument whose type or import path segment
  is named `ptr`, `array`, or `map`, or an import path with a dot in a segment
  after the first, as in `a/b.c/p`) the key also ends in `.` plus the first 12
  hex characters of the SHA-256 of the type's full identity, so distinct types
  never share a key. The same rule applies on both paths, so one type gets one
  key in every doc. A key whose package directory holds characters a key cannot
  (for example `til~de`) becomes its sanitized form plus the same hash. Reflection and docstrings may then emit separate
  components for one such type, but never share a wrong one. A non-generic
  type keeps its name unless sanitizing changes it (for example a non-ASCII
  name); then its key is the sanitized name plus `.` and the same 12-character
  hash of its package path and name on both paths, so reflection and
  docstrings still share its component. Docstrings of different handler
  methods that name different types alike (for example import paths
  `a/dot.x` and `a/dot/x`, `Box[*int]` and `Box[ptr[int]]`, or
  `@goai.schemaName Café` and `@goai.schemaName Cafè`) get separate keys: the
  later one gets `.` plus the hash of its type identity. A name a reflected
  type already holds is shared with a docstring schema of the same type; one
  of a different type, such as `p.Item` from `a.b/p` and from `a/b/p`, gives
  the docstring schema that hash instead, and a reflected type built after a
  docstring schema of a different type moves off its name the same way.
  Explicit `schema={...}` wins over struct resolution.
- Structs can choose their public component key. For docstring extraction,
  put `@goai.schemaName PublicName` on the struct type doc comment. For
  reflection-based `WithResponseSchema`, implement `GOAISchemaName() string`
  on the struct type. Custom names are sanitized and still checked for
  collisions during the build.
- When docstring schema structs live behind custom Go build tags, pass those
  tags through `docstringBuildTags` in `goai.yaml` or use
  `DefaultOperationDocExtractorWithBuildTags("tag")`. The default extractor
  also honors `GOFLAGS=-tags=...`.
- `x-*` options on parameters, responses, headers, and request bodies become
  Specification Extensions.
- Explicit Spec values, route-derived path parameters, generated request /
  response schemas, and acceptance-derived security win. Doc-comment
  metadata only fills gaps.

Example:

```go
// Google keeps shared OpenAPI metadata for all Google auth operations.
//
// @goai.tag Auth
// @goai.security none
type Google struct { ... }

// Get handles Google OAuth callback implementation details.
// Keep cache, redirect, and retry notes here for maintainers only.
//
// @goai.endpoint GET /api/v1/auth/google
// @goai.summary Handle Google OAuth callback
// @goai.description Verifies the returned state token, exchanges the code with Google,
// @goai.description and redirects the browser back to the application.
// @goai.operationId auth.googleCallback
// @goai.param query code string required "Authorization code returned by Google."
// @goai.param query state string required "CSRF state token returned with the redirect."
// @goai.response 302 "Redirects to the application callback URL."
// @goai.response 400 "Invalid OAuth callback payload." mediaType=application/json schemaType=OAuthError
// @goai.example response 400 application/json invalidState example={"summary":"Invalid state","description":"State token failed validation.","value":{"error":"invalid_state"}}
func (h *Google) Get(...) ghttp.ErrorResponse { ... }
```

becomes:

```yaml
/api/v1/auth/google:
  get:
    summary: Handle Google OAuth callback
    description: |
      Verifies the returned state token, exchanges the code with Google,
      and redirects the browser back to the application.
    operationId: auth.googleCallback
    tags:
      - Auth
    parameters:
      - name: code
        in: query
        description: Authorization code returned by Google.
        required: true
        schema:
          type: string
      - name: state
        in: query
        description: CSRF state token returned with the redirect.
        required: true
        schema:
          type: string
    responses:
      "302":
        description: Redirects to the application callback URL.
      "400":
        description: Invalid OAuth callback payload.
    security: []
```

### Per-status responses

Spec carries a `responses` map for non-success status codes. Use
`WithResponse` for distinct status codes, with optional schema or example:

```go
goai.NewSpec(
    goai.WithSummary("Get user profile"),
    goai.WithSuccessDescription("User profile"),
    goai.WithResponse("400", "Invalid request",
        goai.WithResponseSchema(reflect.TypeOf((*ErrorEnvelope)(nil)))),
    goai.WithResponse("404", "User not found"),
)
```

The matching success-status entry merges with the operation's
auto-generated success response so a registered response Go-type is
preserved alongside the spec-supplied description / examples / headers.
`WithSuccessDescription` is a shorthand when the only customisation is
the success description.

### Profile filtering

`Profile` selects a subset of operations for a given output bucket. The
canonical use case is splitting one OpenAPI document into several
audience-specific outputs (e.g. public, internal, admin).

Operations are assigned to a profile by either:

1. Implementing `ProfileScope.GOAIProfileScope()` on the handler or an
   acceptance to declare profile names directly.
2. Configuring `Profile.Include` / `Profile.Exclude` Selectors that
   match path globs, package prefixes, or OpenAPI tags.

`goai` ships no built-in path → profile rules; project-specific path
conventions are configured by the caller.

Pass the `*Profile` to `Build` to filter the output.

### Config-driven multi-output

For projects that emit more than one OpenAPI document, keep generation
policy in `goai.yaml` and call `RunCLIFromConfig` from the project-side
binary. The route tree is walked once. Selected profiles are always emitted
in `Config.ProfileNames` lexical order; repeatable `-profile` flags select a
set and do not change that order. A single output target always runs
sequentially. When more than one target is selected and the effective
worker count is greater than 1,
provider/docstring/schema-name metadata is resolved serially, then each
profile assembles from an owned clone. Workers produce YAML only; the
owner writes files, stdout, stderr diagnostics, and performs at most one
`Exit`. Successful files from earlier lexical targets are kept if a later
target fails; targets after the first failure are not written.

Metadata providers, classifiers, and extractors must be deterministic and
side-effect-free. goai may cache and reuse their results during serial
preparation; invocation count and order are not part of the API contract.
Parallel workers never invoke these callbacks.

The file is not required when a project has one output and can express the
policy directly in Go with `RunCLI` / `RunOptions`. Prefer `goai.yaml` when
non-code owners need to adjust metadata, when the project emits multiple
profiles, or when generation policy includes servers, security schemes,
base-spec merging, path exclusions, and docstring extraction settings.

```go
func main() {
    goai.RunCLIFromConfig(
        "goai.yaml",
        func() ghttp.RouteEntriesProvider { return handlers.NewAppRoute() },
        goai.WithArgs(os.Args[1:]),
    )
}
```

The standalone helper forwards config-runner flags after `-args`:

```bash
goai emit --root . -args -profile public -concurrency 2
```

`goai emit` does not parse `-profile` or `-concurrency` itself. It locates
the project binary and forwards everything after `-args` verbatim. These
flags take effect because the project binary passes them to
`RunCLIFromConfig` with `WithArgs`.

`RunCLIFromConfig` ignores ambient `os.Args` unless `WithArgs` is provided.
`WithArgs(nil)` is an explicit empty argv. Repeatable case-sensitive
`-profile` selects a subset; duplicates, unknown names, and empty names
are usage errors (exit 2). `-o` is valid only when exactly one target is
selected. Duplicate resolved output paths and multiple targets writing to
stdout fail before the route factory runs (config errors, exit 1). Other
generation failures also exit 1.

Effective concurrency is CLI `-concurrency` > `WithConcurrency` > YAML
`concurrency` > built-in 1. Absent or `0` means 1; an explicit option or
CLI `0` is a presence bit that overrides lower layers and then defaults
to 1. Negative values are invalid.

Minimal `goai.yaml`:

```yaml
title: My API
version: 1.0.0
baseSpecPath: docs/openapi/openapi.yaml
restrictToBaseSpecPaths: false
excludePaths:
  - /static/**
  - /debug/**
enableDocstringExtraction: true
docstringBuildTags:
  - api

profiles:
  public:
    include:
      paths: ["/api/v1/**"]
      tags: ["Public"]
    exclude:
      paths: ["/api/v1/internal/**"]
  internal:
    include:
      profiles: ["internal"]
  all: {}

output:
  public: docs/openapi/openapi.public.yaml
  internal: docs/openapi/openapi.internal.yaml
  all: docs/openapi/openapi.yaml
```

See [`examples/config/goai.yaml`](./examples/config/goai.yaml) for a
commented sample that documents the available fields and relative-path
behavior. Relative paths in `goai.yaml` are resolved from the directory that
contains the config file, so `baseSpecPath: openapi.yaml` next to
`goai.yaml` and `baseSpecPath: docs/openapi/openapi.yaml` at the project
root are both valid.

Config metadata and build fields map to the corresponding `RunOptions` /
`BuildOptions` behavior: `title`, `description`, `version`,
`termsOfService`, `contact`, `license`, `externalDocs`, `servers`, `tags`,
`security`, `securitySchemes`, `defaultOutput`, `baseSpecPath`,
`restrictToBaseSpecPaths`, `excludePaths`, `enableDocstringExtraction`, and
`docstringBuildTags`. `profiles` and `output` control config-driven targets;
`concurrency` is the `RunCLIFromConfig` profile-worker limit.

When `profiles` / `output` are omitted, the default buckets are `public`,
`mgmt`, `internal`, and `all`, with output files
`openapi.public.yaml`, `openapi.mgmt.yaml`, `openapi.internal.yaml`, and
`openapi.yaml`. Selectors can match `paths`, `packages`, OpenAPI `tags`,
or declared `profiles` from `ProfileScope.GOAIProfileScope()`. Include
selectors combine non-empty fields with logical AND; exclude selectors
drop an operation when any field matches. An operation whose
`ProfileScope` declares a profile's name joins that profile without
matching its include selector; exclude still applies. A profile named
`all` with no selectors accepts every operation, and with an include
selector it filters like any other profile.

`restrictToBaseSpecPaths: true` turns a base spec into the endpoint
registry: walked routes absent from `baseSpecPath` are excluded. This is
useful when endpoints should not become public documentation until the
curated OpenAPI file already lists them. `excludePaths` is a framework
blocklist applied before per-profile filtering.

### Three-way merge

`goai.Merge3Way(generated, existing, nil)` overlays the generator
output onto a hand-tuned baseline:

| Section                          | Merge policy                                                                      |
| -------------------------------- | --------------------------------------------------------------------------------- |
| `info`, `servers`, `security`, `externalDocs` | Existing wins verbatim.                                              |
| `tags`                           | Union — existing order preserved, generated tags missing from existing appended.  |
| `paths`                          | Union by path key, then by method — existing operations and path-level fields win; absent operation security is filled from generated output; generated operations missing from an existing path and new paths are appended. |
| `components.*` (every sub-map)   | Union by name — existing entries kept; generated entries fill gaps only.          |

This is the canonical pattern when the project keeps a curated
`docs/openapi/openapi.yaml` as the source of truth (rich descriptions,
examples, `x-*` extensions) and wants the generator to *augment* without
overwriting hand-tuned prose. See [`examples/merge`](./examples/merge).

---

## API reference

### Top-level types

| Type             | Purpose                                                               |
| ---------------- | --------------------------------------------------------------------- |
| `RouteFactory`   | `func() ghttp.RouteEntriesProvider`. Used by `RunCLI`.                |
| `RunOptions`     | Project-side configuration for `RunCLI`.                              |
| `BuildOptions`   | Lower-level configuration for `Build`. Used by `RunCLI` and `Handler`. |
| `Config`         | `goai.yaml` schema used by `RunCLIFromConfig`.                         |
| `ConfigProfile`  | On-disk include/exclude selector pair for one profile.                 |
| `Spec`           | Per-operation metadata produced by Options. Immutable.                |
| `Option`         | `func(*Spec)`. Mutates a Spec during `NewSpec` / `Register`.          |
| `ResponseSpec`   | Per-status response metadata declared through `WithResponse`.          |
| `ResponseOption` | `func(*ResponseSpec)`. Mutates a `ResponseSpec`.                       |
| `Profile`        | Named output bucket with Include/Exclude selectors.                   |
| `Selector`       | Path / package / tag / profile rule set.                              |
| `Classifier`     | Path → tag and acceptance-typename → security mapping.                |
| `OperationDoc`   | Parsed `@goai.*` metadata for one handler method.                      |
| `Document`       | Built OpenAPI document; `Err()` reports build problems that block emission. |
| `OperationDocExtractor` | Hook used by Build/RunCLI for doc-comment fallback.            |
| `LintReport`     | Result from `LintYAML`, including errors and path/operation counts.    |

### Functional Options

| Option                                  | Effect                                                                  |
| --------------------------------------- | ----------------------------------------------------------------------- |
| `WithSummary(s)`                        | Sets `summary`.                                                         |
| `WithDescription(s)`                    | Sets `description`.                                                     |
| `WithOperationID(s)`                    | Sets `operationId` (defaults to `package + handler + method`).          |
| `WithTag(tags...)`                      | Appends to `tags`.                                                      |
| `WithExample(mediaType, value)`         | Single request-body example for a media-type.                           |
| `WithExampleObject(mediaType, name, *Example)` | Named request-body Example object — supports summary/externalValue. |
| `WithRequestMediaType(mt)`              | Override the default `application/json` for the request body.           |
| `WithRequestDescription(s)`             | Sets `requestBody.description`.                                         |
| `WithSuccessDescription(s)`             | Overrides the conventional success response description.                |
| `WithResponse(status, description, opts...)` | Adds or customizes a response status, including `default`.        |
| `WithResponseSchema(type)`              | Response option: build schema from a Go type.                           |
| `WithResponseSchemaPrebuilt(schema)`    | Response option: use a prebuilt schema verbatim.                        |
| `WithResponseMediaType(mt)`             | Response option: override response media type.                          |
| `WithResponseExample(value)`            | Response option: attach a single inline example.                        |
| `WithResponseExampleObject(name, ex)`   | Response option: attach a named Example object.                         |
| `WithResponseHeader(HeaderDef)`         | Response option: attach a response header to that status.               |
| `WithDeprecated()`                      | Marks the operation deprecated.                                         |
| `WithSecurity(scheme, scopes...)`       | Adds an OR alternative combined with acceptance requirements.            |
| `WithHeader(HeaderDef)`                 | Documents a request or response header.                                 |
| `WithParam(PathParam)`                  | Documents an extra path/query/header parameter.                         |
| `WithExternalDocs(url, description)`    | Operation-level externalDocs.                                           |
| `WithCallback(name, Callback)`          | Operation-level callback under `callbacks.<name>`.                      |
| `WithOperationServer(Server)`           | Adds an operation-level server override.                                |

`RunCLIFromConfig` options:

| Option                                  | Effect                                                                  |
| --------------------------------------- | ----------------------------------------------------------------------- |
| `WithArgs(args)`                        | Supplies argv. Ambient `os.Args` are ignored without it. `nil` is empty argv. |
| `WithConcurrency(n)`                    | Explicit profile-emission worker limit; explicit `0` overrides YAML then defaults to 1. |
| `WithClassifier(c)`                     | Fallback classifier for handlers without Spec/Security providers.       |

### Schema reference

Validation constraints can be declared via the `goai` struct tag. Tokens
are separated by `;`, key/value pairs by `=`. Unknown keys are silently
ignored.

```go
type CreateInvoiceRequest struct {
    Title      string   `json:"title" goai:"description=The invoice title;example=Annual subscription;minLength=1;maxLength=200"`
    FiscalYear int      `json:"fiscal_year" goai:"description=Fiscal year the invoice belongs to;example=2026;minimum=1900;maximum=2100"`
    Labels     []string `json:"labels,omitempty" goai:"example=[\"subscription\",\"annual\"];minItems=1;uniqueItems=true"`
}
```

| Tag key            | Schema field         | Type                | Notes                                                  |
| ------------------ | -------------------- | ------------------- | ------------------------------------------------------ |
| `title`            | `title`              | string              |                                                        |
| `description`,`desc` | `description`      | string              |                                                        |
| `example`          | `example`            | typed value         | Parsed by schema type: string stays string; integer, number, boolean, array, and object become OpenAPI example values. |
| `default`          | `default`            | typed value         | Parsed by schema type, like `example`.                 |
| `format`           | `format`             | string              | `date-time`, `uuid`, `email`, ...                      |
| `enum`             | `enum`               | comma-separated     | `enum=red,green,blue`; each item parsed by schema type. |
| `pattern`          | `pattern`            | regex string        |                                                        |
| `minLength`,`maxLength` | string bounds   | unsigned int        |                                                        |
| `minimum`,`maximum`     | numeric bounds  | float               |                                                        |
| `exclusiveMinimum`,`exclusiveMaximum` | bool flags | `=true` / bare key |                                                |
| `multipleOf`       | numeric multiple     | float               |                                                        |
| `minItems`,`maxItems` | array bounds      | unsigned int        |                                                        |
| `uniqueItems`      | array uniqueness     | bool                |                                                        |
| `minProperties`,`maxProperties` | object bounds | unsigned int   |                                                        |
| `nullable`         | OAS-3.0 nullable     | bool                | Pointer types are auto-nullable; tag overrides.        |
| `deprecated`       | property deprecation | bool                |                                                        |
| `readOnly`,`writeOnly` | request/response visibility | bool        |                                                        |

The reflection layer also recognises:

- `*T` → `nullable: true`.
- `time.Time` → `string`/`date-time`.
- `[]byte` → `string`/`byte` (base64-encoded).
- Embedded structs and struct pointers without a `json` name are flattened, as in `encoding/json`: an outer field wins over an embedded field with the same name, and fields reached through an embedded pointer are not required. An embedded struct with `json:"name"` stays a nested property.
- `json:"-"` is honored (field skipped).
- `json:"name,omitempty"` controls the property name and required flag.

### CLI flags (RunCLI)

| Flag      | Default                  | Effect                                                |
| --------- | ------------------------ | ----------------------------------------------------- |
| `-o`      | `RunOptions.DefaultOutput` | Output path. `-` writes to stdout.                  |
| `-title` | `RunOptions.Title`       | Override `info.title`.                                |
| `-version` | `RunOptions.Version`   | Override `info.version`.                              |

Tests can drive `RunCLI` without spawning a subprocess by supplying
`Args`, `Stdout`, `Stderr`, and `Exit` on `RunOptions`.

### CLI subcommands

The standalone `goai` binary is a thin project helper plus two pure file
utilities:

| Command | Effect |
| ------- | ------ |
| `goai emit --root <dir> [-o <file>] [-args ...]` | Finds `<root>/cmd/goaispec`, `<root>/cmd/goaiprobe`, or `<root>/goaispec`, then runs `go run` against the first match. `-o`, resolved against the current directory rather than `--root`, becomes the delegate binary's `-o`; anything after `-args` is forwarded verbatim. |
| `goai merge --generated <file> --existing <file> [-o <file>]` | Runs `Merge3Way` without walking routes. Existing hand-tuned content wins on overlap. `-o -` writes to stdout. |
| `goai lint <file>` | Runs `LintYAML`: yaml parse, OpenAPI 3.x, non-empty `info.title`/`info.version`, and at least one valid path mapping. |
| `goai version` | Prints the bundled package version. |
| `goai help` | Prints CLI usage. |

Examples:

```bash
goai emit --root . -o docs/openapi.generated.yaml -args -title "My API"
goai merge --generated docs/openapi.generated.yaml --existing docs/openapi.yaml -o docs/openapi.merged.yaml
goai lint docs/openapi.yaml
goai version
```

### Runtime handler

`goai.Handler(route, opts...)` returns a `ghttp.HandlerTask` that responds
to GET with the generated YAML.

| Option                           | Effect                                                       |
| -------------------------------- | ------------------------------------------------------------ |
| `WithRuntimeProfile(name)`       | Pick which profile to emit. Default `"all"`.                 |
| `WithRuntimeBuildOptions(opts)`  | Override `BuildOptions` (Title, Servers, Tags, ...).         |
| `WithRuntimeCacheTTL(d)`         | Cache the bytes for `d` between rebuilds. `0` disables cache. |

Mount it like any other `ghttp` endpoint:

```go
route.SetEndpoint("/openapi.yaml", goai.Handler(route))
```

---

## Recipes

### Add per-environment specs

```go
profile := goai.Profile{
    Name:    "internal",
    Include: goai.Selector{Paths: []string{"/api/v1/internal/**", "/api/v1/webhooks/**"}},
}

candidates := goai.Walk(route)
doc := goai.Build(candidates, &profile, goai.BuildOptions{
    Title:   "Internal API",
    Version: "1.0.0",
})
```

### Mark an endpoint deprecated

```go
goai.Register(archivedHandler, "Get",
    nil, (*ArchivedResponse)(nil),
    goai.WithDeprecated(),
    goai.WithDescription("Deprecated. Use /v2/foo instead."),
)
```

### Document a callback

```go
goai.Register(orderHandler, "Post",
    (*PlaceOrderRequest)(nil), (*PlaceOrderResponse)(nil),
    goai.WithCallback("orderShipped", goai.Callback{
        "{$request.body#/callbackUrl}": &goai.PathItem{
            Post: &goai.Operation{
                Summary:  "Server-to-callback URL when the order ships.",
                Responses: map[string]*goai.Response{
                    "200": {Description: "Acknowledged"},
                },
            },
        },
    }),
)
```

### Layer hand-tuned content

Keep the curated `docs/openapi/openapi.yaml` checked in. Have the
generator merge onto it instead of overwriting:

```go
goai.RunCLI(
    factory,
    goai.RunOptions{
        DefaultOutput: "docs/openapi/openapi.generated.yaml",
        BaseSpecPath:  "docs/openapi/openapi.yaml",   // ← merge target
        // ... other options
    },
)
```

---

## Logging

goai uses the project standard `kklogger` for any runtime warnings
(e.g. `Register` called with a nil handler). Logger names follow the
pattern `goai:Struct.Method#section!action`.

---

## Scope

- The schema builder reads only the goai-specific `goai:"..."` tag; it
  does not consult `validate:"..."` tags from `go-playground/validator`.

---

## License

Same license as the parent `gone` module. See the repository root.
