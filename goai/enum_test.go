package goai

import (
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yetiz-org/gone/ghttp"
	"github.com/yetiz-org/gone/goai/internal/testfixtures/enumfixture"
)

type _EnumTestKind string

type _EnumTestLevel int

type _EmptyEnumTestKind string

type _UnregisteredEnumTestKind string

type _CountedEnumTestKind string

type _CountedEnumTestHolder struct {
	First  _CountedEnumTestKind   `json:"first"`
	Second []_CountedEnumTestKind `json:"second"`
}

type _EmptyEnumTestHandler struct {
	ghttp.DefaultHTTPHandlerTask
}

type _CountedEnumTestHandler struct {
	ghttp.DefaultHTTPHandlerTask
}

// _CountedEnumTestCalls counts how often the _CountedEnumTestKind source runs, and _CountedEnumTestValue is the
// value it returns, so tests can observe both call counts and freshness across builds.
var (
	_CountedEnumTestCalls atomic.Int32
	_CountedEnumTestValue atomic.Value
)

type _EnumTestHolder struct {
	Kind     _EnumTestKind             `json:"kind"`
	Optional *_EnumTestKind            `json:"optional"`
	Kinds    []_EnumTestKind           `json:"kinds"`
	Narrowed _EnumTestKind             `json:"narrowed" goai:"enum=alpha"`
	Level    _EnumTestLevel            `json:"level"`
	Plain    _UnregisteredEnumTestKind `json:"plain"`
	Tagged   _UnregisteredEnumTestKind `json:"tagged" goai:"enum=x,y"`
}

type _EmptyEnumTestHolder struct {
	Kind _EmptyEnumTestKind `json:"kind"`
}

func init() {
	RegisterEnum(func() []_EnumTestKind { return []_EnumTestKind{"alpha", "beta"} })
	RegisterEnum(func() []_EnumTestLevel { return []_EnumTestLevel{1, 2} })
	RegisterEnum(func() []_EmptyEnumTestKind { return nil })
	RegisterEnum(func() []enumfixture.Kind { return []enumfixture.Kind{"song", "album"} })
	_CountedEnumTestValue.Store("one")
	RegisterEnum(func() []_CountedEnumTestKind {
		_CountedEnumTestCalls.Add(1)
		return []_CountedEnumTestKind{_CountedEnumTestKind(_CountedEnumTestValue.Load().(string))}
	})
}

func TestSchemaBuilderUsesRegisteredEnum(t *testing.T) {
	b := newSchemaBuilder(nil)
	ref := b.build(reflect.TypeFor[_EnumTestHolder]())
	require.NotNil(t, ref)
	holder := b.components.Schemas[strings.TrimPrefix(ref.Ref, "#/components/schemas/")]
	require.NotNil(t, holder)

	assert.Equal(t, []any{"alpha", "beta"}, holder.Properties["kind"].Enum)
	assert.Equal(t, []any{"alpha", "beta"}, holder.Properties["optional"].Enum)
	assert.True(t, holder.Properties["optional"].Nullable)
	assert.Equal(t, []any{"alpha", "beta"}, holder.Properties["kinds"].Items.Enum)
	assert.Equal(t, []any{"alpha"}, holder.Properties["narrowed"].Enum, "an explicit tag enum replaces the registered values")
	assert.Equal(t, []any{int64(1), int64(2)}, holder.Properties["level"].Enum)
	assert.Empty(t, holder.Properties["plain"].Enum)
	assert.Equal(t, []any{"x", "y"}, holder.Properties["tagged"].Enum)
	assert.Empty(t, b.errs)
}

func TestASTSchemaBuilderUsesRegisteredEnum(t *testing.T) {
	builder := _DocstringPackageASTBuilderFromSource(t, `package goai

import "github.com/yetiz-org/gone/goai/internal/testfixtures/enumfixture"

type _EnumTestKind string

type _EnumTestHolder struct {
	Kind     _EnumTestKind   `+"`"+`json:"kind"`+"`"+`
	Optional *_EnumTestKind  `+"`"+`json:"optional"`+"`"+`
	Kinds    []_EnumTestKind `+"`"+`json:"kinds"`+"`"+`
	Narrowed _EnumTestKind   `+"`"+`json:"narrowed" goai:"enum=alpha"`+"`"+`
	Imported enumfixture.Kind `+"`"+`json:"imported"`+"`"+`
}
`)
	doc, ok := _ParseOpenAPIDocCommentWithContext(`
@goai.param query kind enumfixture.Kind required "Imported kind."
@goai.param query narrowed enumfixture.Kind optional "Narrowed kind." enum=song
@goai.response 200 OK schemaType=_EnumTestHolder
@goai.response 201 Created schemaType=enumfixture.Holder
`, "Get", &_DocParseContext{_SchemaBuilder: builder})
	require.True(t, ok)
	assert.Empty(t, doc._Errors)

	params := map[string]*Parameter{}
	for _, param := range doc.Operation.Parameters {
		params[param.Name] = param
	}

	require.Contains(t, params, "kind")
	assert.Equal(t, []any{"song", "album"}, params["kind"].Schema.Enum)
	require.Contains(t, params, "narrowed")
	assert.Equal(t, []any{"song"}, params["narrowed"].Schema.Enum, "an explicit option enum replaces the registered values")

	holder := doc.Schemas[strings.TrimPrefix(doc.Operation.Responses["200"].Content["application/json"].Schema.Ref, "#/components/schemas/")]
	require.NotNil(t, holder)
	assert.Equal(t, []any{"alpha", "beta"}, holder.Properties["kind"].Enum)
	assert.Equal(t, []any{"alpha", "beta"}, holder.Properties["optional"].Enum)
	assert.Equal(t, []any{"alpha", "beta"}, holder.Properties["kinds"].Items.Enum)
	assert.Equal(t, []any{"alpha"}, holder.Properties["narrowed"].Enum)
	assert.Equal(t, []any{"song", "album"}, holder.Properties["imported"].Enum)

	imported := doc.Schemas[strings.TrimPrefix(doc.Operation.Responses["201"].Content["application/json"].Schema.Ref, "#/components/schemas/")]
	require.NotNil(t, imported)
	assert.Equal(t, []any{"song", "album"}, imported.Properties["kind"].Enum)
	assert.Equal(t, []any{"song", "album"}, imported.Properties["kinds"].Items.Enum)
}

func TestEmitYAMLFailsWhenRegisteredEnumHasNoValues(t *testing.T) {
	handler := &_DocstringTestHandler{}
	reflected := Build([]OperationCandidate{{Path: "/empty", Method: "GET", Handler: handler, HandlerMethod: "Get"}}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return nil, false
		},
	})
	require.NoError(t, reflected.Err())

	builder := _DocstringPackageASTBuilderFromSource(t, `package goai

type _EmptyEnumTestKind string

type _EmptyEnumTestHolder struct {
	Kind _EmptyEnumTestKind `+"`"+`json:"kind"`+"`"+`
}
`)
	doc := Build([]OperationCandidate{{Path: "/empty", Method: "GET", Handler: handler, HandlerMethod: "Get"}}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return _ParseOpenAPIDocCommentWithContext(`
@goai.endpoint GET /empty
@goai.response 200 OK schemaType=_EmptyEnumTestHolder
`, methodName, &_DocParseContext{_SchemaBuilder: builder})
		},
	})

	require.Error(t, doc.Err())
	assert.Contains(t, doc.Err().Error(), "_EmptyEnumTestKind")
	_, err := EmitYAML(doc)
	require.Error(t, err)

	b := newSchemaBuilder(nil)
	b.build(reflect.TypeFor[_EmptyEnumTestHolder]())
	require.Len(t, b.errs, 1)
	assert.Contains(t, b.errs[0].Error(), "_EmptyEnumTestKind")
}

func TestRegisteredEnumSourceRunsOncePerBuild(t *testing.T) {
	handler := &_CountedEnumTestHandler{}
	Register(handler, "POST", (*_CountedEnumTestHolder)(nil), nil)
	candidates := []OperationCandidate{{Path: "/counted", Method: "POST", Handler: handler, HandlerMethod: "Post"}}
	for _, value := range []string{"one", "two"} {
		_CountedEnumTestValue.Store(value)
		before := _CountedEnumTestCalls.Load()
		doc := Build(candidates, nil, BuildOptions{})
		require.NoError(t, doc.Err())
		assert.Equal(t, int32(1), _CountedEnumTestCalls.Load()-before, "prepare resolves the values once and assembly reuses them")

		holder := doc.Components.Schemas[strings.TrimPrefix(doc.Paths["/counted"].Post.RequestBody.Content["application/json"].Schema.Ref, "#/components/schemas/")]
		require.NotNil(t, holder)
		assert.Equal(t, []any{value}, holder.Properties["first"].Enum, "each build reads the current values")
		assert.Equal(t, []any{value}, holder.Properties["second"].Items.Enum)
	}

	builder := _DocstringPackageASTBuilderFromSource(t, `package goai

type _CountedEnumTestKind string
`)
	before := _CountedEnumTestCalls.Load()
	doc, ok := _ParseOpenAPIDocCommentWithContext(`
@goai.param query first _CountedEnumTestKind required "First."
@goai.param query second _CountedEnumTestKind required "Second."
`, "Get", &_DocParseContext{_SchemaBuilder: builder})
	require.True(t, ok)
	assert.Equal(t, int32(1), _CountedEnumTestCalls.Load()-before, "one docstring extraction shares one call")
	assert.Equal(t, []any{"two"}, doc.Operation.Parameters[1].Schema.Enum)
}

func TestBuildReportsReflectedEnumWithoutValues(t *testing.T) {
	handler := &_EmptyEnumTestHandler{}
	Register(handler, "POST", (*_EmptyEnumTestHolder)(nil), nil)
	doc := Build([]OperationCandidate{{Path: "/empty-reflected", Method: "POST", Handler: handler, HandlerMethod: "Post"}}, nil, BuildOptions{})

	require.Error(t, doc.Err())
	assert.Contains(t, doc.Err().Error(), "_EmptyEnumTestKind")
}

func TestRegisterEnumRejectsInvalidRegistrations(t *testing.T) {
	assert.Panics(t, func() { RegisterEnum[_UnregisteredEnumTestKind](nil) }, "nil source")
	assert.Panics(t, func() { RegisterEnum(func() []string { return []string{"a"} }) }, "unnamed type")
	assert.Panics(t, func() { RegisterEnum(func() []_EnumTestKind { return []_EnumTestKind{"again"} }) }, "duplicate registration")
}
