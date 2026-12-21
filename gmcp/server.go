// Package gmcp serves Model Context Protocol tools that forward to ghttp handler functions and optional skills.
//
// Options.Skills publishes SKILL.md files and their resources. Caller.SkillVisible controls access to each group.
//
// A handler task declares one tool per REST function through MCPIndex, MCPGet, MCPPost, MCPPut, MCPPatch, or
// MCPDelete. Server.Bind derives each tool's input schema and REST mapping from its input type, and every tool call is
// dispatched in process as the request a REST client would send, so routes, acceptances, and handlers stay the only
// owners of permissions, validation, and responses.
package gmcp

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"sync/atomic"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/extensions/skills"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yetiz-org/gone/channel"
	"github.com/yetiz-org/gone/ghttp"
)

// DefaultIDPattern accepts URL unreserved characters and cannot form a "." or ".." path segment.
const DefaultIDPattern = `^[0-9A-Za-z_~-][0-9A-Za-z._~-]*$`

// Options configures a Server.
type Options struct {
	// Skills enables skill discovery and resource reads when set.
	Skills *Skills
	// Instructions is returned to clients in the initialize result.
	Instructions string
	// Allows reports whether an MCP access token may call method on the canonical route path. Bind panics for a tool
	// it rejects, so a misconfigured token scope fails at startup. Nil skips the check. To derive a token scope from
	// the bound tools instead, use Server.Tools.
	Allows func(path string, method string) (allowed bool)
	// ToolParam, when set, is the params key under which every forwarded request carries its tool name, so
	// acceptances, handlers, and audit can tell MCP calls apart. Network requests cannot set params.
	ToolParam string
	// IDPattern restricts ID values and every path ID; it must be valid in both RE2 and ECMA-262. Empty uses
	// DefaultIDPattern.
	IDPattern string
	// MaxBodyBytes limits encoded request bodies of forwarded calls, JSON or multipart/form-data; zero disables the
	// limit.
	MaxBodyBytes int64
	// MaxRequestBodyBytes limits the body of one MCP HTTP request. Zero uses mcp.DefaultMaxRequestBodyBytes (4 MiB),
	// and a negative value disables the limit. A larger request is rejected with 413 and invalid_argument. Base64 makes
	// a file argument about 4/3 of the file size.
	MaxRequestBodyBytes int64
	// MaxResponseBodyBytes bounds the internal REST response before it is retained or decoded. Zero uses 2 MiB.
	MaxResponseBodyBytes int64
	// MaxOutputBytes bounds the encoded JSON of adjusted tool output. Zero uses 5 MiB.
	MaxOutputBytes int64
	// MaxSchemaBytes bounds one output schema at Bind. Zero uses 256 KiB.
	MaxSchemaBytes int64
	// MaxResponseBytes bounds a buffered JSON response and each SSE event, independently of stream lifetime.
	// Zero uses 16 MiB.
	MaxResponseBytes int64
	// MaxBatchCalls explicitly permits legacy batches of up to this many elements, including notifications.
	// Zero rejects all batches before SDK fan-out. Negative values are invalid.
	MaxBatchCalls int
	// MaxConcurrentCalls bounds tool calls and, with live groups, skill requests. Zero uses 32; overflow fails without queueing.
	MaxConcurrentCalls int
	// MaxConcurrentSubscriptions bounds open subscriptions/listen requests across requests; each holds its connection
	// until the client cancels it. Zero uses 1024; overflow fails without queueing.
	MaxConcurrentSubscriptions int
	// Gateway, when set, lists only its public tools plus the "tools" discovery and "query" call tools.
	Gateway *Gateway
}

// Caller is the authenticated MCP HTTP request whose credentials forwarded tools reuse.
type Caller struct {
	// Request is the outer request; its Authorization header, every X-Forwarded-For line in order, Host, and remote
	// address are forwarded.
	Request *ghttp.Request
	// HandlerContext is the outer handler context passed to ghttp.DispatchHandler.Dispatch.
	HandlerContext channel.HandlerContext
	// Language, when set, is sent as Accept-Language on forwarded requests.
	Language string
	// ToolVisible, when set, reports whether tools/list shows the bound tool to this caller; the list result then has
	// cache scope private. With Options.Gateway it filters the listed public tools and the tools found by discovery.
	// It does not authorize calls: tools/call and the gateway query still forward every bound tool, and the REST route
	// authorizes each call. Nil lists every tool.
	ToolVisible func(tool BoundTool) (visible bool)
	// SkillVisible authorizes discovery and reads by group. Nil allows every group.
	SkillVisible func(group string) (visible bool)
}

// Server owns one MCP server, its stateless Streamable HTTP transport, and the tools bound from a ghttp route.
type Server struct {
	_Options     Options
	_IDPattern   *regexp.Regexp
	_IDInvariant *regexp.Regexp
	_TypeSchemas map[reflect.Type]*jsonschema.Schema
	_SDK         *mcp.Server
	_Handler     *mcp.StreamableHTTPHandler
	_Catalog     []*mcp.Tool
	_Bound       atomic.Bool
	_Tools       atomic.Pointer[[]BoundTool]
	_LiveSkills  bool
	_InFlight    chan struct{}
	_Listening   chan struct{}
}

func (s *Server) _AdmitMessages(body []byte) (admitted bool) {
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return true
	}

	if body[0] != '[' {
		return true
	}

	if s._Options.MaxBatchCalls == 0 {
		return false
	}

	decoder := jsontext.NewDecoder(bytes.NewReader(body))
	if _, err := decoder.ReadToken(); err != nil {
		return false
	}

	count := 0
	for decoder.PeekKind() != ']' {
		if count == s._Options.MaxBatchCalls {
			return false
		}

		_, err := decoder.ReadValue()
		if err != nil {
			return false
		}

		count++
	}

	_, err := decoder.ReadToken()
	return err == nil && count > 0 && decoder.PeekKind() == 0
}

func (s *Server) _ValidID(value string) (valid bool) {
	return s._IDInvariant.MatchString(value) && (s._Options.IDPattern == DefaultIDPattern || s._IDPattern.MatchString(value))
}

// BoundTool is one tool Bind registered and the REST request it forwards.
type BoundTool struct {
	// Name is the tool name.
	Name string
	// Method is the forwarded HTTP method.
	Method string
	// Path is the canonical route path, as in the ghttp.RouteEntry passed to Bind and the path Options.Allows receives.
	Path string
}

type _CallerKey struct{}

// New creates a Server identified by implementation. It panics for an invalid IDPattern, output limit, call limit, or skills configuration.
func New(implementation *mcp.Implementation, options Options) (server *Server) {
	if options.IDPattern == "" {
		options.IDPattern = DefaultIDPattern
	}

	for _, setting := range []struct {
		value    *int64
		fallback int64
	}{
		{&options.MaxResponseBodyBytes, 2 << 20}, {&options.MaxOutputBytes, 5 << 20},
		{&options.MaxSchemaBytes, 256 << 10}, {&options.MaxResponseBytes, 16 << 20},
	} {
		if *setting.value < 0 || *setting.value == math.MaxInt64 {
			panic("gmcp: byte limits must be finite and non-negative")
		}

		if *setting.value == 0 {
			*setting.value = setting.fallback
		}
	}

	if options.MaxRequestBodyBytes == 0 {
		options.MaxRequestBodyBytes = mcp.DefaultMaxRequestBodyBytes
	}

	if options.MaxBatchCalls < 0 || options.MaxConcurrentCalls < 0 || options.MaxConcurrentSubscriptions < 0 {
		panic("gmcp: call limits must be non-negative")
	}

	if options.MaxConcurrentCalls == 0 {
		options.MaxConcurrentCalls = 32
	}

	if options.MaxConcurrentSubscriptions == 0 {
		options.MaxConcurrentSubscriptions = 1024
	}

	dataURL := &jsonschema.Schema{Type: "string", Pattern: _DataURLPattern, Description: _InputDataURLDescription}
	idSchema := &jsonschema.Schema{Type: "string", MinLength: new(1), Pattern: options.IDPattern}

	sdkOptions := &mcp.ServerOptions{Instructions: options.Instructions}
	if options.Skills != nil {
		sdkOptions.Capabilities = &mcp.ServerCapabilities{Logging: &mcp.LoggingCapabilities{}, Resources: &mcp.ResourceCapabilities{}}
		sdkOptions.Capabilities.AddExtension(skills.ExtensionID, map[string]any{"directoryRead": options.Skills.DirectoryRead})
	}

	server = &Server{
		_Options:     options,
		_IDPattern:   regexp.MustCompile("^(?:" + options.IDPattern + ")$"),
		_IDInvariant: regexp.MustCompile(DefaultIDPattern),
		_InFlight:    make(chan struct{}, options.MaxConcurrentCalls),
		_Listening:   make(chan struct{}, options.MaxConcurrentSubscriptions),
		_TypeSchemas: map[reflect.Type]*jsonschema.Schema{
			reflect.TypeFor[ID]():      idSchema,
			reflect.TypeFor[Date]():    {Type: "string", Description: "Date in YYYY-MM-DD form.", Pattern: `^\d{4}-\d{2}-\d{2}$`},
			reflect.TypeFor[DataURL](): dataURL,
			reflect.TypeFor[File](): {
				Type: "object", Description: "File to upload.", Required: []string{"filename", "data"},
				Properties: map[string]*jsonschema.Schema{
					"filename": {Type: "string", MinLength: new(1), Description: "File name without a directory, such as receipt.png."},
					"data":     dataURL,
				},
				AdditionalProperties: &jsonschema.Schema{Not: &jsonschema.Schema{}},
			},
		},
		_SDK: mcp.NewServer(implementation, sdkOptions),
	}

	if options.Skills != nil {
		server._RegisterSkills(options.Skills)
	}

	server._SDK.AddReceivingMiddleware(server._ErrorMiddleware)
	if options.Gateway != nil {
		server._SDK.AddReceivingMiddleware(server._GatewayMiddleware)
	} else {
		server._SDK.AddReceivingMiddleware(server._VisibleMiddleware)
	}

	server._SDK.AddReceivingMiddleware(server._BudgetMiddleware)

	server._Handler = mcp.NewStreamableHTTPHandler(func(request *http.Request) *mcp.Server {
		return server._SDK
	}, &mcp.StreamableHTTPOptions{
		Stateless: true, JSONResponse: true, PropagateRequestCancellation: true, MaxRequestBodyBytes: options.MaxRequestBodyBytes,
	})
	return server
}

// Bind registers the tools declared by the handler tasks of entries and forwards their calls through dispatcher.
// Call it once, after the route is complete and before Serve. It panics on an invalid declaration, a duplicate tool
// name, a tool that Options.Allows rejects, or an unknown gateway public tool, so misconfiguration fails at startup.
func (s *Server) Bind(dispatcher *ghttp.DispatchHandler, entries []ghttp.RouteEntry) {
	if !s._Bound.CompareAndSwap(false, true) {
		panic("gmcp: Bind called more than once")
	}

	names := map[string]string{}
	bound := []BoundTool{}
	register := func(entry ghttp.RouteEntry, tool Tool, method string, index bool) {
		if tool._Definition == nil || tool._Register == nil {
			panic(fmt.Sprintf("gmcp: %s declares a tool that NewTool did not build", entry.Path))
		}

		name := tool._Definition.Name
		if declared, exists := names[name]; exists {
			panic(fmt.Sprintf("gmcp: tool %q is declared by %s and %s", name, declared, entry.Path))
		}

		if s._Options.Gateway != nil && (name == _ToolsName || name == _QueryName) {
			panic(fmt.Sprintf("gmcp: tool name %q is reserved by the gateway", name))
		}

		if s._Options.Allows != nil && !s._Options.Allows(entry.Path, method) {
			panic(fmt.Sprintf("gmcp: tool %q cannot %s %s with the MCP token scope", name, method, entry.Path))
		}

		if tool._InputType.Kind() != reflect.Struct {
			panic(fmt.Sprintf("gmcp: tool %q input %s is not a struct; use struct{} for a tool without input", name, tool._InputType))
		}

		input := s._NewInput(tool._InputType)
		input._Check(name, entry.Path, method, index)
		names[name] = entry.Path
		route := &_Route{
			_Server: s, _Dispatcher: dispatcher, _Node: entry.Node, _Path: entry.Path, _Name: name,
			_Method: method, _Index: index, _Input: input,
		}

		tool._Definition.InputSchema = input._Schema
		if tool._Definition.OutputSchema == nil {
			tool._Definition.OutputSchema = _NewOutput(tool._OutputType)
		}

		resolved, defaults, err := s._ResolveOutput(tool._Definition.OutputSchema)
		if err != nil {
			panic(fmt.Sprintf("gmcp: tool %q output schema: %v", name, err))
		}

		route._ResolvedOutput, route._OutputDefaults = resolved, defaults
		route._OutputPointer = tool._OutputType.Kind() == reflect.Pointer

		tool._Definition.Annotations = route._Annotations(tool._Definition.Annotations)
		tool._Register(s, route)
		s._Catalog = append(s._Catalog, tool._Definition)
		bound = append(bound, BoundTool{Name: name, Method: method, Path: entry.Path})
	}

	for _, entry := range entries {
		task := entry.Node.HandlerTask()
		if declarer, ok := task.(IndexTool); ok {
			register(entry, declarer.MCPIndex(), http.MethodGet, true)
		}

		if declarer, ok := task.(GetTool); ok {
			register(entry, declarer.MCPGet(), http.MethodGet, false)
		}

		if declarer, ok := task.(PostTool); ok {
			register(entry, declarer.MCPPost(), http.MethodPost, false)
		}

		if declarer, ok := task.(PutTool); ok {
			register(entry, declarer.MCPPut(), http.MethodPut, false)
		}

		if declarer, ok := task.(PatchTool); ok {
			register(entry, declarer.MCPPatch(), http.MethodPatch, false)
		}

		if declarer, ok := task.(DeleteTool); ok {
			register(entry, declarer.MCPDelete(), http.MethodDelete, false)
		}
	}

	if s._Options.Gateway != nil {
		s._BindGateway(names)
	}

	s._Tools.Store(&bound)
}

// Tools returns the forwarding tools Bind registered, in registration order, as a new slice; it is safe to call
// concurrently with Serve. It returns nil before Bind completes, and an empty slice when Bind registered no tool. The
// gateway discovery and query tools are not included because they forward no REST request.
func (s *Server) Tools() (tools []BoundTool) {
	registered := s._Tools.Load()
	if registered == nil {
		return nil
	}

	return slices.Clone(*registered)
}

// Serve handles one MCP HTTP request with the stateless Streamable HTTP transport. The caller must already have
// authenticated the request, and writer must be the raw response writer (see ghttp RawMode). SDK error texts are
// replaced with public error categories before they reach the client.
func (s *Server) Serve(writer http.ResponseWriter, caller Caller) {
	if caller.Request == nil || caller.HandlerContext == nil {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(http.StatusInternalServerError)
		_, _ = writer.Write(_PublicError{Category: _InternalError}._JSON())
		return
	}

	request := caller.Request.Request()
	if request.Method == http.MethodPost {
		reader := request.Body
		if reader == nil {
			reader = http.NoBody
		}

		var source io.Reader = reader
		limit := s._Options.MaxRequestBodyBytes
		if limit > 0 && limit < math.MaxInt64 {
			source = io.LimitReader(reader, limit+1)
		}

		body, err := io.ReadAll(source)
		_ = reader.Close()
		if err != nil || limit > 0 && int64(len(body)) > limit {
			status := http.StatusRequestEntityTooLarge
			if err != nil {
				status = http.StatusBadRequest
			}

			writer.Header().Set("Content-Type", "application/json")
			writer.WriteHeader(status)
			_, _ = writer.Write(_PublicError{Category: _InvalidArgument}._JSON())
			return
		}

		if !s._AdmitMessages(body) {
			writer.Header().Set("Content-Type", "application/json")
			writer.WriteHeader(http.StatusBadRequest)
			_, _ = writer.Write(_PublicError{Category: _InvalidArgument}._JSON())
			return
		}

		request = request.Clone(request.Context())
		request.Body = io.NopCloser(bytes.NewReader(body))
	}

	ctx, cancel := context.WithCancel(request.Context())
	defer cancel()
	request = request.WithContext(ctx)
	request = request.WithContext(context.WithValue(request.Context(), _CallerKey{}, &caller))
	response := &_ResponseWriter{_Writer: writer, _Limit: s._Options.MaxResponseBytes, _Cancel: cancel}
	defer response._Finish()
	s._Handler.ServeHTTP(response, request)
}

// _VisibleMiddleware keeps only the tools the caller's ToolVisible shows in each tools/list page, in declaration
// order with the SDK cursor, and marks the page cache scope private; other methods and callers without ToolVisible
// pass through.
func (s *Server) _VisibleMiddleware(next mcp.MethodHandler) (handler mcp.MethodHandler) {
	return func(ctx context.Context, method string, request mcp.Request) (result mcp.Result, err error) {
		result, err = next(ctx, method, request)
		if method != "tools/list" || err != nil {
			return result, err
		}

		listed := s._Listed(ctx)
		page, ok := result.(*mcp.ListToolsResult)
		if listed == nil || !ok || page == nil {
			return result, err
		}

		filtered := *page
		filtered.Tools = slices.DeleteFunc(slices.Clone(page.Tools), func(tool *mcp.Tool) bool {
			return tool == nil || !listed(tool.Name)
		})

		filtered.CacheScope = "private"
		return &filtered, nil
	}
}

// _Listed returns whether the ToolVisible of the caller in ctx shows the tool named name; a name that is not a bound
// tool, such as a gateway tool, is shown. It returns nil when ctx has no caller or the caller has no ToolVisible.
func (s *Server) _Listed(ctx context.Context) (listed func(name string) bool) {
	caller, ok := ctx.Value(_CallerKey{}).(*Caller)
	if !ok || caller.ToolVisible == nil {
		return nil
	}

	tools := s.Tools()
	return func(name string) bool {
		index := slices.IndexFunc(tools, func(tool BoundTool) bool {
			return tool.Name == name
		})

		return index < 0 || caller.ToolVisible(tools[index])
	}
}

// _AddTool preserves generic input validation while owning bounded output construction and application error marks.
// Go 1.27.3 cannot link a generic method instantiated with a struct tag containing "[".
func _AddTool[In, Out any](s *Server, tool *mcp.Tool, handler mcp.ToolHandlerFor[In, Out]) {
	var outputRoute *_Route
	if reflect.TypeFor[Out]() != reflect.TypeFor[any]() {
		if tool.OutputSchema == nil {
			tool.OutputSchema = _NewOutput(reflect.TypeFor[Out]())
		}

		resolved, defaults, err := s._ResolveOutput(tool.OutputSchema)
		if err != nil {
			panic(fmt.Sprintf("gmcp: tool %q output schema: %v", tool.Name, err))
		}

		outputRoute = &_Route{_Server: s, _ResolvedOutput: resolved, _OutputDefaults: defaults, _OutputPointer: reflect.TypeFor[Out]().Kind() == reflect.Pointer}
	}
	mcp.AddTool(s._SDK, tool, func(ctx context.Context, request *mcp.CallToolRequest, input In) (result *mcp.CallToolResult, sdkOutput any, err error) {
		var output Out
		result, output, err = handler(ctx, request, input)
		if err == nil && (result == nil || !result.IsError) {
			if outputRoute != nil && any(output) != nil {
				result, err = outputRoute._Output(output)
				if err != nil {
					return nil, nil, &_ToolError{_Category: _InternalError}
				}
			}

			return result, nil, nil
		}

		if err == nil {
			err = result.GetError()
		}

		if toolError, ok := errors.AsType[*_ToolError](err); ok {
			return nil, nil, toolError
		}

		return nil, nil, &_ToolError{_Category: _InternalError}
	})
}
