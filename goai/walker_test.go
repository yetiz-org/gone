package goai

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yetiz-org/gone/channel"
	"github.com/yetiz-org/gone/ghttp"
	firstmodels "github.com/yetiz-org/gone/goai/internal/testfixtures/collision/first/models"
	secondmodels "github.com/yetiz-org/gone/goai/internal/testfixtures/collision/second/models"
)

// _WalkerItemHandler is a collection-style handler used by walker tests:
// implements Index (collection list) and Get (item-level), so the walker
// emits two candidates — one bare-path and one item-level path with an
// auto-appended `{<last_segment>_id}` placeholder.
type _WalkerItemHandler struct {
	ghttp.DefaultHTTPHandlerTask
}

func (h *_WalkerItemHandler) Index(ctx channel.HandlerContext, req *ghttp.Request, resp *ghttp.Response, params map[string]any) ghttp.ErrorResponse {
	return nil
}

func (h *_WalkerItemHandler) Get(ctx channel.HandlerContext, req *ghttp.Request, resp *ghttp.Response, params map[string]any) ghttp.ErrorResponse {
	return nil
}

// _WalkerRegisteredOnlyHandler overrides no HTTP method, so every
// registered method falls through to the registered-but-unimplemented path.
type _WalkerRegisteredOnlyHandler struct {
	ghttp.DefaultHTTPHandlerTask
}

type _WalkerHeadHandler struct {
	ghttp.DefaultHTTPHandlerTask
}

func (h *_WalkerHeadHandler) Head(ctx channel.HandlerContext, req *ghttp.Request, resp *ghttp.Response, params map[string]any) ghttp.ErrorResponse {
	return nil
}

// _WalkerAnchorAfterInjector is an Acceptance that contributes one PathParam
// whose AnchorAfter equals the *last* segment of the route the handler is
// mounted on. This mirrors a common production pattern where a permission
// helper declares the resource id placeholder for the collection's
// item-level routes — the placeholder is meant for `<collection>/{xxx_id}`,
// not for the bare collection path.
//
// expandPathWithParams drops the placeholder from the bare collection path
// (anchor is the last segment), but the param entry remains in the
// pathParams slice. Without dedup, the walker's item-level branch then
// auto-appends a second PathParam with the same name.
type _WalkerAnchorAfterInjector struct {
	ghttp.DispatchAcceptance
	name        string
	anchorAfter string
}

func (a *_WalkerAnchorAfterInjector) InjectedParamsFor(routePath string) []PathParam {
	return []PathParam{
		{
			Name:        a.name,
			In:          "path",
			Required:    true,
			AnchorAfter: a.anchorAfter,
		},
	}
}

func TestWalkDoesNotDuplicatePathParamWhenInjectorAnchorIsLastSegment(t *testing.T) {
	prev := ghttp.SetSkipHandlerRegister(true)
	defer ghttp.SetSkipHandlerRegister(prev)

	route := ghttp.NewSimpleRoute()
	route.SetEndpoint("/things", &_WalkerItemHandler{}, &_WalkerAnchorAfterInjector{
		name:        "things_id",
		anchorAfter: "things",
	})

	candidates := Walk(route)

	var itemCandidate *OperationCandidate
	for i := range candidates {
		if candidates[i].Method == "GET" && candidates[i].HandlerMethod == "Get" {
			itemCandidate = &candidates[i]
			break
		}
	}

	require.NotNil(t, itemCandidate, "expected item-level GET candidate")
	assert.Equal(t, "/things/{things_id}", itemCandidate.Path)

	names := make(map[string]int, len(itemCandidate.PathParams))
	for _, p := range itemCandidate.PathParams {
		names[p.Name]++
	}

	assert.Equal(t, 1, names["things_id"], "expected one PathParam named things_id, got %d (params: %+v)", names["things_id"], itemCandidate.PathParams)
	assert.Len(t, itemCandidate.PathParams, 1)
}

func TestWalkEmitsHeadHandlerMethod(t *testing.T) {
	prev := ghttp.SetSkipHandlerRegister(true)
	defer ghttp.SetSkipHandlerRegister(prev)

	route := ghttp.NewSimpleRoute()
	route.SetEndpoint("/probe", &_WalkerHeadHandler{})

	candidates := Walk(route)

	require.Len(t, candidates, 1)
	assert.Equal(t, "/probe", candidates[0].Path)
	assert.Equal(t, "HEAD", candidates[0].Method)
	assert.Equal(t, "Head", candidates[0].HandlerMethod)
}

func TestWalkRegisteredOnlyMethodsEmitDeterministicSpec(t *testing.T) {
	prev := ghttp.SetSkipHandlerRegister(true)
	defer ghttp.SetSkipHandlerRegister(prev)
	defer Reset()

	var first []byte
	for i := range 40 {
		Reset()
		handler := &_WalkerRegisteredOnlyHandler{}
		Register(handler, "POST", (*firstmodels.User)(nil), nil)
		Register(handler, "PUT", (*secondmodels.User)(nil), nil)
		route := ghttp.NewSimpleRoute()
		route.SetEndpoint("/things", handler)

		doc := Build(Walk(route), nil, BuildOptions{})
		things := doc.Paths["/things"]
		require.NotNil(t, things)
		require.NotNil(t, things.Post)
		require.NotNil(t, things.Put)

		// POST is emitted before PUT, so its User claims the short component name and PUT's colliding User the full one.
		assert.Equal(t, "#/components/schemas/models.User", things.Post.RequestBody.Content["application/json"].Schema.Ref, "build %d", i)
		assert.Equal(t, "#/components/schemas/github.com.yetiz-org.gone.goai.internal.testfixtures.collision.second.models.User", things.Put.RequestBody.Content["application/json"].Schema.Ref, "build %d", i)

		out, err := EmitYAML(doc)
		require.NoError(t, err)
		if i == 0 {
			first = out
			continue
		}

		require.Equal(t, string(first), string(out), "build %d emitted a different spec", i)
	}
}

// _WalkerStubBase mirrors a project base handler that declares every verb as a not-allowed stub.
type _WalkerStubBase struct {
	ghttp.DefaultHTTPHandlerTask
}

func (h *_WalkerStubBase) Get(ctx channel.HandlerContext, req *ghttp.Request, resp *ghttp.Response, params map[string]any) (rtErr ghttp.ErrorResponse) {
	return ghttp.NotImplemented
}

func (h *_WalkerStubBase) Post(ctx channel.HandlerContext, req *ghttp.Request, resp *ghttp.Response, params map[string]any) (rtErr ghttp.ErrorResponse) {
	return ghttp.NotImplemented
}

type _WalkerStubLeaf struct {
	_WalkerStubBase
}

func (h *_WalkerStubLeaf) Index(ctx channel.HandlerContext, req *ghttp.Request, resp *ghttp.Response, params map[string]any) (rtErr ghttp.ErrorResponse) {
	return nil
}

func TestWalkSkipsMethodsInheritedFromProjectBaseUnlessRegistered(t *testing.T) {
	prev := ghttp.SetSkipHandlerRegister(true)
	defer ghttp.SetSkipHandlerRegister(prev)
	defer Reset()

	Reset()
	route := ghttp.NewSimpleRoute()
	route.SetEndpoint("/things", &_WalkerStubLeaf{})
	candidates := Walk(route)
	require.Len(t, candidates, 1)
	assert.Equal(t, "Index", candidates[0].HandlerMethod)

	handler := &_WalkerStubLeaf{}
	Register(handler, "POST", nil, nil)
	route = ghttp.NewSimpleRoute()
	route.SetEndpoint("/things", handler)
	methods := map[string]string{}
	for _, c := range Walk(route) {
		methods[c.Method] = c.Path
	}

	assert.Equal(t, map[string]string{"POST": "/things"}, methods, "registration narrows emission to the registered, inherited method")

	Reset()
	handler = &_WalkerStubLeaf{}
	Register(handler, "GET", nil, nil)
	route = ghttp.NewSimpleRoute()
	route.SetEndpoint("/things", handler)
	candidates = Walk(route)
	require.Len(t, candidates, 1)
	assert.Equal(t, "Index", candidates[0].HandlerMethod, "a declared Index already covers GET, so the inherited Get stays hidden")
}
