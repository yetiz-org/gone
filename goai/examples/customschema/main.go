// Customschema example: register Go types with goai.Register so that the
// generated spec carries fully fleshed-out request and response schemas,
// then drive validation constraints via the `goai:"..."` struct tag.
//
//	go run ./goai/examples/customschema
//
// What this example shows:
//   - goai.Register links a (handler, method) pair to Go types that
//     describe the request / response payloads.
//   - The `goai:"..."` struct tag adds OpenAPI metadata (description,
//     example, format, validation constraints) to fields without forking
//     the Go type definition.
//   - Functional options on goai.Register (WithSummary, WithTag,
//     WithExample for the request body, WithResponse with
//     WithResponseExample for a response, WithExternalDocs, ...) shape the
//     resulting Operation.
package main

import (
	"fmt"
	"os"

	"github.com/yetiz-org/gone/channel"
	"github.com/yetiz-org/gone/ghttp"
	"github.com/yetiz-org/gone/goai"
)

// CreateInvoiceRequest is the request payload for POST /invoices.
type CreateInvoiceRequest struct {
	Title      string   `json:"title" goai:"description=The invoice title;example=Annual subscription;minLength=1;maxLength=200"`
	Customer   string   `json:"customer" goai:"description=Billed customer name;example=Example Corp"`
	FiscalYear int      `json:"fiscal_year" goai:"description=Fiscal year the invoice belongs to;minimum=1900;maximum=2100;example=2026"`
	Labels     []string `json:"labels,omitempty" goai:"description=Free-form labels;minItems=1;uniqueItems=true"`
	TaxExempt  bool     `json:"tax_exempt" goai:"description=Whether the invoice is exempt from tax"`
}

// CreateInvoiceResponse is the response payload for POST /invoices.
type CreateInvoiceResponse struct {
	ID        string `json:"id" goai:"description=Server-assigned invoice identifier;example=inv_01J0..."`
	Title     string `json:"title"`
	Customer  string `json:"customer"`
	CreatedAt string `json:"created_at" goai:"format=date-time;example=2026-04-26T12:00:00Z"`
}

// InvoiceHandler implements POST /invoices.
type InvoiceHandler struct {
	ghttp.DefaultHTTPHandlerTask
}

func (h *InvoiceHandler) Post(ctx channel.HandlerContext, req *ghttp.Request, resp *ghttp.Response, params map[string]any) ghttp.ErrorResponse {
	resp.JsonResponse(CreateInvoiceResponse{
		ID:        "inv_demo",
		Title:     "Demo",
		Customer:  "Anonymous",
		CreatedAt: "2026-04-26T12:00:00Z",
	})

	return nil
}

func main() {
	prev := ghttp.SetSkipHandlerRegister(true)
	defer ghttp.SetSkipHandlerRegister(prev)

	invoiceHandler := &InvoiceHandler{}

	// Register links the handler-method pair to typed request/response.
	// Use typed-nil pointers so reflect can extract the element type even
	// when callers do not have a concrete value handy.
	goai.Register(invoiceHandler, "Post",
		(*CreateInvoiceRequest)(nil),
		(*CreateInvoiceResponse)(nil),
		goai.WithSummary("Create a new invoice"),
		goai.WithDescription("Creates a new invoice record. The server assigns an immutable identifier."),
		goai.WithTag("Invoice"),
		goai.WithOperationID("invoices.create"),
		goai.WithExample("application/json", map[string]any{
			"title":       "Annual subscription",
			"customer":    "Example Corp",
			"fiscal_year": 2026,
			"labels":      []string{"subscription", "annual"},
			"tax_exempt":  false,
		}),
		// WithExample describes the request body; response examples go on WithResponse.
		goai.WithResponse("201", "Invoice created.", goai.WithResponseExample(map[string]any{
			"id":         "inv_01J0...",
			"title":      "Annual subscription",
			"customer":   "Example Corp",
			"created_at": "2026-04-26T12:00:00Z",
		})),
		goai.WithExternalDocs(
			"https://example.com/docs/invoices",
			"Detailed invoice lifecycle documentation",
		),
		goai.WithSecurity("OAuth2", "invoices:write"),
	)

	route := ghttp.NewSimpleRoute()
	route.SetEndpoint("/invoices", invoiceHandler)

	candidates := goai.Walk(route)
	doc := goai.Build(candidates, nil, goai.BuildOptions{
		Title:       "Invoice Service API",
		Description: "Demonstrates goai.Register + struct tags.",
		Version:     "1.0.0",
		Servers: []goai.Server{
			{URL: "https://api.example.com", Description: "Production"},
		},
		Tags: []goai.Tag{
			{Name: "Invoice", Description: "Invoice billing operations"},
		},
	})

	doc.Components.SecuritySchemes["OAuth2"] = &goai.SecurityScheme{
		Type:        "oauth2",
		Description: "OAuth 2.0 Authorization Code with PKCE",
		Flows: &goai.OAuthFlows{
			AuthorizationCode: &goai.OAuthFlow{
				AuthorizationURL: "https://api.example.com/authorize",
				TokenURL:         "https://api.example.com/oauth/token",
				Scopes: map[string]string{
					"invoices:read":  "Read invoice metadata",
					"invoices:write": "Create and modify invoices",
				},
			},
		},
	}

	body, err := goai.EmitYAML(doc)
	if err != nil {
		fmt.Fprintln(os.Stderr, "emit failed:", err)
		os.Exit(1)
	}

	if _, err := os.Stdout.Write(body); err != nil {
		fmt.Fprintln(os.Stderr, "write failed:", err)
		os.Exit(1)
	}
}
