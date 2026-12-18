package goai

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestBuildDocOnlyResponseWithoutDescriptionUsesStatusDefault(t *testing.T) {
	doc, ok := _ParseOpenAPIDocComment("@goai.endpoint GET /x\n@goai.response 404 type=string", "Get")
	require.True(t, ok)

	built := Build([]OperationCandidate{{Path: "/x", Method: "GET", Handler: &_DocstringTestHandler{}, HandlerMethod: "Get"}}, nil, BuildOptions{
		OperationDocExtractor: func(any, string) (*OperationDoc, bool) { return doc, true },
	})

	require.Contains(t, built.Paths["/x"].Get.Responses, "404")
	assert.Equal(t, "Not Found", built.Paths["/x"].Get.Responses["404"].Description)
}

func TestBuildHeadersWithoutExampleEmitNoExample(t *testing.T) {
	Reset()
	defer Reset()

	handler := &_DocstringTestHandler{}
	Register(handler, "GET", nil, nil,
		WithHeader(HeaderDef{Name: "X-Request", In: "header", Description: "Request header."}),
		WithHeader(HeaderDef{Name: "X-Success", In: "response", Description: "Success header."}),
		WithHeader(HeaderDef{Name: "X-Trace", In: "response", Description: "Trace header.", Example: "abc"}),
		WithResponse("429", "Slow down.", WithResponseHeader(HeaderDef{Name: "Retry-After", Description: "Seconds."})),
	)
	built := Build([]OperationCandidate{{Path: "/x", Method: "GET", Handler: handler, HandlerMethod: "Get"}}, nil, BuildOptions{})

	op := built.Paths["/x"].Get
	require.Len(t, op.Parameters, 1)
	assert.Nil(t, op.Parameters[0].Example)
	assert.Nil(t, op.Responses["200"].Headers["X-Success"].Example)
	assert.Equal(t, "abc", op.Responses["200"].Headers["X-Trace"].Example)
	assert.Nil(t, op.Responses["429"].Headers["Retry-After"].Example)
}

func TestOAuthFlowAlwaysEmitsScopes(t *testing.T) {
	out, err := yaml.Marshal(&OAuthFlow{TokenURL: "https://auth.example.com/token"})
	require.NoError(t, err)
	assert.Contains(t, string(out), "scopes: {}")
}

func TestBuildAllProfileWithIncludeHonorsSelector(t *testing.T) {
	handler := &_DocstringTestHandler{}
	candidates := []OperationCandidate{
		{Path: "/api/a", Method: "GET", Handler: handler, HandlerMethod: "Get"},
		{Path: "/internal/b", Method: "GET", Handler: handler, HandlerMethod: "Get"},
		{Path: "/internal/declared", Method: "GET", Handler: handler, HandlerMethod: "Get", Profiles: []string{"all"}},
	}

	filtered := Build(candidates, &Profile{Name: "all", Include: Selector{Paths: []string{"/api/**"}}}, BuildOptions{})
	assert.Contains(t, filtered.Paths, "/api/a")
	assert.NotContains(t, filtered.Paths, "/internal/b")
	assert.Contains(t, filtered.Paths, "/internal/declared", "an explicit ProfileScope declaration still bypasses Include")

	everything := Build(candidates, &Profile{Name: "all"}, BuildOptions{})
	assert.Len(t, everything.Paths, 3)
}

func TestBuildClassifierProfilesDoNotBypassInclude(t *testing.T) {
	handler := &_DocstringTestHandler{}
	candidates := []OperationCandidate{
		{Path: "/api/a", Method: "GET", Handler: handler, HandlerMethod: "Get"},
		{Path: "/internal/b", Method: "GET", Handler: handler, HandlerMethod: "Get"},
	}
	opts := BuildOptions{Classifier: func(OperationCandidate) []string { return []string{"public"} }}

	byPath := Build(candidates, &Profile{Name: "public", Include: Selector{Paths: []string{"/api/**"}}}, opts)
	assert.Contains(t, byPath.Paths, "/api/a")
	assert.NotContains(t, byPath.Paths, "/internal/b")

	byScope := Build(candidates, &Profile{Name: "public", Include: Selector{Profiles: []string{"public"}}}, opts)
	assert.Len(t, byScope.Paths, 2, "selectors still see classifier profiles")
}

func TestEmitYAMLMediaTypeNeverCarriesExampleAndExamples(t *testing.T) {
	Reset()
	defer Reset()

	handler := &_DocstringTestHandler{}
	Register(handler, "POST", (*_DocstringSchemaResponse)(nil), nil,
		WithExample("application/json", map[string]any{"id": "inline"}),
		WithExampleObject("application/json", "named", &Example{Value: map[string]any{"id": "named"}}),
	)
	doc, ok := _ParseOpenAPIDocComment(`@goai.endpoint POST /x
@goai.response 200 "OK." mediaType=application/json type=string example=inline
@goai.example response 200 application/json named "Named" "named"`, "Post")
	require.True(t, ok)

	built := Build([]OperationCandidate{{Path: "/x", Method: "POST", Handler: handler, HandlerMethod: "Post"}}, nil, BuildOptions{
		OperationDocExtractor: func(any, string) (*OperationDoc, bool) { return doc, true },
	})
	out, err := EmitYAML(built)
	require.NoError(t, err)

	var emitted struct {
		Paths map[string]map[string]struct {
			RequestBody struct {
				Content map[string]map[string]any `yaml:"content"`
			} `yaml:"requestBody"`
			Responses map[string]struct {
				Content map[string]map[string]any `yaml:"content"`
			} `yaml:"responses"`
		} `yaml:"paths"`
	}
	require.NoError(t, yaml.Unmarshal(out, &emitted))
	post := emitted.Paths["/x"]["post"]
	for name, media := range map[string]map[string]any{
		"request":  post.RequestBody.Content["application/json"],
		"response": post.Responses["200"].Content["application/json"],
	} {
		require.Contains(t, media, "examples", name)
		assert.NotContains(t, media, "example", name)
	}
}

func TestBuildSpecExamplesDescribeRequestBodyOnly(t *testing.T) {
	Reset()
	defer Reset()

	handler := &_DocstringTestHandler{}
	Register(handler, "POST", (*_DocstringSchemaResponse)(nil), (*_DocstringSchemaResponse)(nil),
		WithExample("application/json", map[string]any{"id": "request"}),
		WithExampleObject("application/json", "named", &Example{Value: map[string]any{"id": "request"}}),
	)
	built := Build([]OperationCandidate{{Path: "/x", Method: "POST", Handler: handler, HandlerMethod: "Post"}}, nil, BuildOptions{})

	op := built.Paths["/x"].Post
	request := op.RequestBody.Content["application/json"]
	assert.Equal(t, map[string]any{"id": "request"}, request.Example)
	assert.Contains(t, request.Examples, "named")
	response := op.Responses["201"].Content["application/json"]
	require.NotNil(t, response.Schema)
	assert.Nil(t, response.Example)
	assert.Empty(t, response.Examples)
}
