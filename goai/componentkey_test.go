package goai

import (
	"fmt"
	"go/parser"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yetiz-org/gone/ghttp"
	dotx "github.com/yetiz-org/gone/goai/internal/testfixtures/dot.x"
	slashx "github.com/yetiz-org/gone/goai/internal/testfixtures/dot/x"
	abp "github.com/yetiz-org/gone/goai/internal/testfixtures/dotpkg/a.b/p"
	absp "github.com/yetiz-org/gone/goai/internal/testfixtures/dotpkg/a/b/p"
	qp "github.com/yetiz-org/gone/goai/internal/testfixtures/dotpkg/q/p"
	"github.com/yetiz-org/gone/goai/internal/testfixtures/lookalike"
	lookalikeptr "github.com/yetiz-org/gone/goai/internal/testfixtures/lookalike/ptr"
	othertilde "github.com/yetiz-org/gone/goai/internal/testfixtures/other/til~de"
	tilde "github.com/yetiz-org/gone/goai/internal/testfixtures/til~de"
	tildep "github.com/yetiz-org/gone/goai/internal/testfixtures/til~de/p"
	"gopkg.in/yaml.v3"
)

// _KeySourceDecls declares, for the docstring parser, the seed types schema_test.go declares for reflection.
const _KeySourceDecls = "type _Α int\ntype _Β string\ntype _Γ bool\ntype _Δ float64\n" +
	"type _CollisionBox[T any] struct { Value T `json:\"value\"` }\n" +
	"type _Ωbox struct { V int `json:\"v\"` }\ntype _Ψbox struct { V string `json:\"v\"` }\n"

// _KeyLookalikeDecls declares generic types named like the words readable keys spell pointers and slices with.
const _KeyLookalikeDecls = "type ptr[T any] struct { P T `json:\"p\"` }\ntype array[T any] struct { A T `json:\"a\"` }\n"

// _KeySeedImports imports, for the docstring parser, the packages whose types seed reflection by import path.
const _KeySeedImports = "import ab \"github.com/yetiz-org/gone/goai/internal/testfixtures/dotpkg/a.b/p\"\n" +
	"import abs \"github.com/yetiz-org/gone/goai/internal/testfixtures/dotpkg/a/b/p\"\n" +
	"import lp \"github.com/yetiz-org/gone/goai/internal/testfixtures/lookalike/ptr\"\n"

// _Ωbox and _Ψbox are non-generic structs whose names sanitize alike.
type _Ωbox struct {
	V int `json:"v"`
}

type _Ψbox struct {
	V string `json:"v"`
}

// _KeySeed is one seed type spelled for both schema paths.
type _KeySeed struct {
	_Expr string
	_Type reflect.Type
}

// _KeySeedGroups hold types whose readable names collide or lose information, so that building them together must
// keep every one apart.
var _KeySeedGroups = map[string][]_KeySeed{
	"greek": {
		{_Expr: "_CollisionBox[_Α]", _Type: reflect.TypeFor[_CollisionBox[_Α]]()},
		{_Expr: "_CollisionBox[_Β]", _Type: reflect.TypeFor[_CollisionBox[_Β]]()},
		{_Expr: "_CollisionBox[_Γ]", _Type: reflect.TypeFor[_CollisionBox[_Γ]]()},
	},
	"accented fields": {
		{_Expr: "_CollisionBox[struct{ É int }]", _Type: reflect.TypeFor[_CollisionBox[struct{ É int }]]()},
		{_Expr: "_CollisionBox[struct{ È int }]", _Type: reflect.TypeFor[_CollisionBox[struct{ È int }]]()},
		{_Expr: "_CollisionBox[struct{ Ê int }]", _Type: reflect.TypeFor[_CollisionBox[struct{ Ê int }]]()},
	},
	"tags": {
		{_Expr: "_CollisionBox[struct{ Field int `json:\"a+b\"` }]", _Type: reflect.TypeFor[_CollisionBox[struct {
			Field int `json:"a+b"`
		}]]()},
		{_Expr: "_CollisionBox[struct{ Field int `json:\"a=b\"` }]", _Type: reflect.TypeFor[_CollisionBox[struct {
			Field int `json:"a=b"`
		}]]()},
		{_Expr: "_CollisionBox[struct{ Field int `json:\"a!b\"` }]", _Type: reflect.TypeFor[_CollisionBox[struct {
			Field int `json:"a!b"`
		}]]()},
	},
	"tag position": {
		{_Expr: "_CollisionBox[struct{ A int `json:\"id\"`; B string }]", _Type: reflect.TypeFor[_CollisionBox[struct {
			A int `json:"id"`
			B string
		}]]()},
		{_Expr: "_CollisionBox[struct{ A int; B string `json:\"id\"` }]", _Type: reflect.TypeFor[_CollisionBox[struct {
			A int
			B string `json:"id"`
		}]]()},
	},
	"non-generic names": {
		{_Expr: "_Ωbox", _Type: reflect.TypeFor[_Ωbox]()},
		{_Expr: "_Ψbox", _Type: reflect.TypeFor[_Ψbox]()},
	},
	"array lengths": {
		{_Expr: "_CollisionBox[[3]int]", _Type: reflect.TypeFor[_CollisionBox[[3]int]]()},
		{_Expr: "_CollisionBox[[4]int]", _Type: reflect.TypeFor[_CollisionBox[[4]int]]()},
	},
	"generics named ptr and array": {
		{_Expr: "_CollisionBox[*int]", _Type: reflect.TypeFor[_CollisionBox[*int]]()},
		{_Expr: "_CollisionBox[ptr[int]]", _Type: reflect.TypeFor[_CollisionBox[lookalike.PtrInt]]()},
		{_Expr: "_CollisionBox[[]int]", _Type: reflect.TypeFor[_CollisionBox[[]int]]()},
		{_Expr: "_CollisionBox[array[int]]", _Type: reflect.TypeFor[_CollisionBox[lookalike.ArrayInt]]()},
	},
	"package paths that dot alike": {
		{_Expr: "_CollisionBox[ab.Item]", _Type: reflect.TypeFor[_CollisionBox[abp.Item]]()},
		{_Expr: "_CollisionBox[abs.Item]", _Type: reflect.TypeFor[_CollisionBox[absp.Item]]()},
	},
}

// _Permutations returns every ordering of items.
func _Permutations[T any](items []T) (orders [][]T) {
	if len(items) <= 1 {
		return [][]T{slices.Clone(items)}
	}

	for i := range items {
		rest := append(slices.Clone(items[:i]), items[i+1:]...)
		for _, tail := range _Permutations(rest) {
			orders = append(orders, append([]T{items[i]}, tail...))
		}
	}

	return orders
}

// _Plain converts v to plain YAML values.
func _Plain(t *testing.T, v any) (plain any) {
	t.Helper()
	raw, err := yaml.Marshal(v)
	require.NoError(t, err)
	require.NoError(t, yaml.Unmarshal(raw, &plain))

	return plain
}

// _Structural replaces every components ref in value with the schema it names, recursively, so schemas stored under
// different keys compare by shape.
func _Structural(t *testing.T, value any, schemas map[string]any, stack []string) (resolved any) {
	t.Helper()
	switch v := value.(type) {
	case map[string]any:
		if ref, ok := v["$ref"].(string); ok && len(v) == 1 {
			name, found := strings.CutPrefix(ref, "#/components/schemas/")
			require.True(t, found, ref)
			require.Contains(t, schemas, name, "ref %s does not resolve", ref)
			if slices.Contains(stack, name) {
				return map[string]any{"$cycle": len(stack) - slices.Index(stack, name)}
			}

			return _Structural(t, schemas[name], schemas, append(stack, name))
		}

		out := map[string]any{}
		for key, item := range v {
			out[key] = _Structural(t, item, schemas, stack)
		}

		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = _Structural(t, item, schemas, stack)
		}

		return out
	default:
		return v
	}
}

// _ReflectShapes builds typs with one schema builder and returns each type's structural schema and component key.
func _ReflectShapes(t *testing.T, typs []reflect.Type) (shapes []any, keys []string) {
	components := NewComponents()
	b := newSchemaBuilder(components)
	refs := make([]*Schema, 0, len(typs))
	for _, typ := range typs {
		refs = append(refs, b.build(typ))
	}

	schemas, _ := _Plain(t, components.Schemas).(map[string]any)
	for _, ref := range refs {
		shapes = append(shapes, _Structural(t, _Plain(t, ref), schemas, nil))
		keys = append(keys, ref.Ref)
	}

	return shapes, keys
}

// _ASTShapes builds exprs with one docstring schema builder for pkg and returns each structural schema and key.
func _ASTShapes(t *testing.T, pkg string, source string, exprs []string) (shapes []any, keys []string) {
	builder := _ASTSchemaBuilderFromSource(t, pkg, source)
	refs := make([]*Schema, 0, len(exprs))
	for _, expr := range exprs {
		ref, ok := builder._SchemaForTypeName(expr)
		require.True(t, ok, expr)
		refs = append(refs, ref)
	}

	schemas, _ := _Plain(t, builder._Components).(map[string]any)
	for _, ref := range refs {
		shapes = append(shapes, _Structural(t, _Plain(t, ref), schemas, nil))
		keys = append(keys, ref.Ref)
	}

	return shapes, keys
}

// _AssertDistinctKeys checks that distinct seed types never share a component key and that every key is valid.
func _AssertDistinctKeys(t *testing.T, keys []string, label string) {
	t.Helper()
	assert.Len(t, slices.Compact(slices.Sorted(slices.Values(keys))), len(keys), "%s: %v", label, keys)
	for _, key := range keys {
		assert.Regexp(t, `^#/components/schemas/[a-zA-Z0-9._-]+$`, key, label)
	}
}

func TestSchemaKeysKeepSeedTypesApartInEveryOrder(t *testing.T) {
	for group, seeds := range _KeySeedGroups {
		t.Run(group, func(t *testing.T) {
			isolatedReflect := map[string]any{}
			isolatedAST := map[string]any{}
			reflectKeys := map[string]string{}
			astKeys := map[string]string{}
			source := "package p\n" + _KeySeedImports + _KeySourceDecls + _KeyLookalikeDecls
			for _, seed := range seeds {
				shapes, keys := _ReflectShapes(t, []reflect.Type{seed._Type})
				isolatedReflect[seed._Expr], reflectKeys[seed._Expr] = shapes[0], keys[0]
				shapes, keys = _ASTShapes(t, "example.test/p", source, []string{seed._Expr})
				isolatedAST[seed._Expr], astKeys[seed._Expr] = shapes[0], keys[0]
			}

			for _, order := range _Permutations(seeds) {
				typs := make([]reflect.Type, 0, len(order))
				exprs := make([]string, 0, len(order))
				for _, seed := range order {
					typs = append(typs, seed._Type)
					exprs = append(exprs, seed._Expr)
				}

				// A key is a function of the type alone, so building together never moves it to a fallback key.
				shapes, keys := _ReflectShapes(t, typs)
				_AssertDistinctKeys(t, keys, "reflection")
				for i, expr := range exprs {
					assert.Equal(t, isolatedReflect[expr], shapes[i], "reflection %v: %s", exprs, expr)
					assert.Equal(t, reflectKeys[expr], keys[i], "reflection key %v: %s", exprs, expr)
				}

				shapes, keys = _ASTShapes(t, "example.test/p", source, exprs)
				_AssertDistinctKeys(t, keys, "AST")
				for i, expr := range exprs {
					assert.Equal(t, isolatedAST[expr], shapes[i], "AST %v: %s", exprs, expr)
					assert.Equal(t, astKeys[expr], keys[i], "AST key %v: %s", exprs, expr)
				}
			}
		})
	}
}

// _KeyDocMethod is one handler method whose doc references exprs, built by its own docstring schema builder over
// source in package pkg, as the default extractor builds each method doc.
type _KeyDocMethod struct {
	_Pkg    string
	_Source string
	_Exprs  []string
	_Scoped bool
}

// _KeyDocShapes builds methods through Build and EmitYAML and returns the structural schema of every response, keyed
// by method index and expression.
func _KeyDocShapes(t *testing.T, methods []_KeyDocMethod) (shapes map[string]any) {
	candidates, extractor := _KeyDocInputs(t, methods)
	doc := Build(candidates, nil, BuildOptions{OperationDocExtractor: extractor})
	require.NoError(t, doc.Err())
	out, err := EmitYAML(doc)
	require.NoError(t, err)

	return _EmittedResponseShapes(t, out, methods)
}

// _KeyDocInputs returns the candidates for methods and the extractor that parses each method's doc with its own
// docstring schema builder; the extractor documents no other handler.
func _KeyDocInputs(t *testing.T, methods []_KeyDocMethod) (candidates []OperationCandidate, extractor OperationDocExtractor) {
	texts := map[string]string{}
	for i, method := range methods {
		name := fmt.Sprintf("M%d", i)
		path := fmt.Sprintf("/m%d", i)
		var text strings.Builder
		fmt.Fprintf(&text, "@goai.endpoint GET %s\n", path)
		scope := ""
		if method._Scoped {
			fmt.Fprintf(&text, "@goai.endpoint GET %s/alt\n", path)
			scope = ".endpoint"
			path += "/alt"
		}

		for j, expr := range method._Exprs {
			prefix := ""
			if method._Scoped {
				prefix = "GET " + path + " "
			}

			fmt.Fprintf(&text, "@goai%s.response %s%d \"R.\" schemaType=%s\n", scope, prefix, 200+j, expr)
		}

		texts[name] = text.String()
		candidates = append(candidates, OperationCandidate{Path: path, Method: "GET", Handler: &_DocstringTestHandler{}, HandlerMethod: name})
		if method._Scoped {
			candidates = append(candidates, OperationCandidate{Path: strings.TrimSuffix(path, "/alt"), Method: "GET", Handler: &_DocstringTestHandler{}, HandlerMethod: name})
		}
	}

	extractor = func(handler any, methodName string) (doc *OperationDoc, ok bool) {
		if _, documented := handler.(*_DocstringTestHandler); !documented {
			return nil, false
		}

		var index int
		_, err := fmt.Sscanf(methodName, "M%d", &index)
		require.NoError(t, err)
		method := methods[index]
		ctx := &_DocParseContext{_SchemaBuilder: _ASTSchemaBuilderFromSource(t, method._Pkg, method._Source)}

		return _ParseOpenAPIDocCommentWithContext(texts[methodName], methodName, ctx)
	}

	return candidates, extractor
}

// _EmittedResponseShapes decodes emitted YAML and resolves every documented response of methods.
func _EmittedResponseShapes(t *testing.T, out []byte, methods []_KeyDocMethod) (shapes map[string]any) {
	var emitted map[string]any
	require.NoError(t, yaml.Unmarshal(out, &emitted))
	components, _ := emitted["components"].(map[string]any)
	schemas, _ := components["schemas"].(map[string]any)
	paths, _ := emitted["paths"].(map[string]any)
	shapes = map[string]any{}
	for i, method := range methods {
		path := fmt.Sprintf("/m%d", i)
		if method._Scoped {
			path += "/alt"
		}

		item, _ := paths[path].(map[string]any)
		get, _ := item["get"].(map[string]any)
		responses, _ := get["responses"].(map[string]any)
		for j, expr := range method._Exprs {
			response, _ := responses[fmt.Sprint(200+j)].(map[string]any)
			content, _ := response["content"].(map[string]any)
			media, _ := content["application/json"].(map[string]any)
			require.NotNil(t, media["schema"], "%s %s", path, expr)
			shapes[fmt.Sprintf("%d %s", i, expr)] = _Structural(t, media["schema"], schemas, nil)
		}
	}

	return shapes
}

func TestBuildKeepsDocstringSeedTypesApartAcrossMethods(t *testing.T) {
	first := "package p\nimport m \"github.com/yetiz-org/gone/goai/internal/testfixtures/collision/first/models\"\n" + _KeySourceDecls
	second := "package p\nimport m \"github.com/yetiz-org/gone/goai/internal/testfixtures/collision/second/models\"\n" + _KeySourceDecls
	const pageImport = "import page \"github.com/yetiz-org/gone/goai/internal/testfixtures/generic/page\"\n"
	dotted := "package goai\n" + pageImport + "import x \"github.com/yetiz-org/gone/goai/internal/testfixtures/dot.x\"\n"
	slashed := "package goai\n" + pageImport + "import x \"github.com/yetiz-org/gone/goai/internal/testfixtures/dot/x\"\n"
	lookalikes := "package p\n" + _KeySourceDecls + _KeyLookalikeDecls +
		"// @goai.schemaName Café\ntype CafeA struct { A int `json:\"a\"` }\n" +
		"// @goai.schemaName Cafè\ntype CafeB struct { B string `json:\"b\"` }\n"
	scenarios := map[string][]_KeyDocMethod{
		"shared third type": {
			{_Pkg: "example.test/p", _Source: first, _Exprs: []string{"_CollisionBox[_Α]", "_CollisionBox[_Γ]"}},
			{_Pkg: "example.test/p", _Source: first, _Exprs: []string{"_CollisionBox[_Β]", "_CollisionBox[_Γ]"}},
		},
		"rename chain": {
			{_Pkg: "example.test/p", _Source: first, _Exprs: []string{"_CollisionBox[_Α]"}},
			{_Pkg: "example.test/p", _Source: first, _Exprs: []string{"_CollisionBox[_Β]", "_CollisionBox[_Γ]"}},
		},
		"rename chain in a package sorting after p": {
			{_Pkg: "z.test/p", _Source: "package p\n" + _KeySourceDecls, _Exprs: []string{"_CollisionBox[_Α]"}},
			{_Pkg: "z.test/p", _Source: "package p\n" + _KeySourceDecls, _Exprs: []string{"_CollisionBox[_Β]", "_CollisionBox[_Γ]"}},
		},
		"endpoint scoped": {
			{_Pkg: "example.test/p", _Source: first, _Exprs: []string{"_CollisionBox[_Α]", "_CollisionBox[_Γ]"}, _Scoped: true},
			{_Pkg: "example.test/p", _Source: first, _Exprs: []string{"_CollisionBox[_Γ]", "_CollisionBox[_Β]"}, _Scoped: true},
		},
		"packages around p": {
			{_Pkg: "a.test/p", _Source: "package p\ntype Item struct { A int `json:\"a\"` }\n" + _KeySourceDecls, _Exprs: []string{"Item", "_CollisionBox[Item]"}},
			{_Pkg: "z.test/p", _Source: "package p\ntype Item struct { Z string `json:\"z\"` }\n" + _KeySourceDecls, _Exprs: []string{"Item", "_CollisionBox[Item]"}},
		},
		"import alias inside a struct": {
			{_Pkg: "example.test/p", _Source: first, _Exprs: []string{"_CollisionBox[struct{ U m.User }]"}},
			{_Pkg: "example.test/p", _Source: second, _Exprs: []string{"_CollisionBox[struct{ U m.User }]"}},
		},
		"import paths that dot alike": {
			{_Pkg: "github.com/yetiz-org/gone/goai", _Source: dotted, _Exprs: []string{"page.Page[x.T]"}},
			{_Pkg: "github.com/yetiz-org/gone/goai", _Source: slashed, _Exprs: []string{"page.Page[x.T]"}},
		},
		"pointer versus a generic named ptr": {
			{_Pkg: "example.test/p", _Source: lookalikes, _Exprs: []string{"_CollisionBox[*int]"}},
			{_Pkg: "example.test/p", _Source: lookalikes, _Exprs: []string{"_CollisionBox[ptr[int]]"}},
		},
		"slice versus a generic named array": {
			{_Pkg: "example.test/p", _Source: lookalikes, _Exprs: []string{"_CollisionBox[[]int]"}},
			{_Pkg: "example.test/p", _Source: lookalikes, _Exprs: []string{"_CollisionBox[array[int]]"}},
		},
		"schema names that sanitize alike": {
			{_Pkg: "example.test/p", _Source: lookalikes, _Exprs: []string{"CafeA"}},
			{_Pkg: "example.test/p", _Source: lookalikes, _Exprs: []string{"CafeB"}},
		},
		"tag position": {
			{_Pkg: "example.test/p", _Source: first, _Exprs: []string{"_CollisionBox[struct{ A int `json:\"id\"`; B string }]"}},
			{_Pkg: "example.test/p", _Source: first, _Exprs: []string{"_CollisionBox[struct{ A int; B string `json:\"id\"` }]"}},
		},
	}

	for name, methods := range scenarios {
		t.Run(name, func(t *testing.T) {
			isolated := map[string]any{}
			for i, method := range methods {
				for _, expr := range method._Exprs {
					alone := _KeyDocShapes(t, []_KeyDocMethod{{_Pkg: method._Pkg, _Source: method._Source, _Exprs: []string{expr}}})
					isolated[fmt.Sprintf("%d %s", i, expr)] = alone["0 "+expr]
				}
			}

			for _, order := range _Permutations([]int{0, 1}) {
				ordered := make([]_KeyDocMethod, 0, len(order))
				for _, index := range order {
					method := methods[index]
					method._Exprs = slices.Clone(method._Exprs)
					ordered = append(ordered, method)
				}

				for _, typeOrder := range [][]_KeyDocMethod{ordered, _ReversedExprs(ordered)} {
					shapes := _KeyDocShapes(t, typeOrder)
					for position, method := range typeOrder {
						for _, expr := range method._Exprs {
							assert.Equal(t, isolated[fmt.Sprintf("%d %s", order[position], expr)], shapes[fmt.Sprintf("%d %s", position, expr)], "%v: method %d %s", order, order[position], expr)
						}
					}
				}
			}
		})
	}
}

// _ReversedExprs returns methods with each method's expressions in reverse order.
func _ReversedExprs(methods []_KeyDocMethod) (reversed []_KeyDocMethod) {
	for _, method := range methods {
		method._Exprs = slices.Clone(method._Exprs)
		slices.Reverse(method._Exprs)
		reversed = append(reversed, method)
	}

	return reversed
}

// _CollisionDocShapes maps each response of the _CollisionDoc fixtures to the seed type it documents.
var _CollisionDocShapes = map[string]string{
	"/alpha 200": "_CollisionBox[_Α]",
	"/alpha 400": "_CollisionBox[_Γ]",
	"/beta 200":  "_CollisionBox[_Β]",
	"/beta 400":  "_CollisionBox[_Γ]",
	"/delta 200": "_CollisionBox[_Δ]",
}

// _AssertCollisionDocShapes checks every _CollisionDoc response found in out against its type built alone.
func _AssertCollisionDocShapes(t *testing.T, out []byte, label string) (checked int) {
	t.Helper()
	var emitted map[string]any
	require.NoError(t, yaml.Unmarshal(out, &emitted))
	components, _ := emitted["components"].(map[string]any)
	schemas, _ := components["schemas"].(map[string]any)
	paths, _ := emitted["paths"].(map[string]any)
	for key, expr := range _CollisionDocShapes {
		path, status, _ := strings.Cut(key, " ")
		item, ok := paths[path].(map[string]any)
		if !ok {
			continue
		}

		get, _ := item["get"].(map[string]any)
		responses, _ := get["responses"].(map[string]any)
		response, _ := responses[status].(map[string]any)
		content, _ := response["content"].(map[string]any)
		media, _ := content["application/json"].(map[string]any)
		alone, _ := _ASTShapes(t, "github.com/yetiz-org/gone/goai", "package goai\n"+_KeySourceDecls, []string{expr})
		assert.Equal(t, alone[0], _Structural(t, media["schema"], schemas, nil), "%s %s", label, key)
		checked++
	}

	return checked
}

func TestDefaultExtractorKeepsSeedTypesApartInEveryMethodOrder(t *testing.T) {
	handlers := []OperationCandidate{
		{Path: "/alpha", Method: "GET", Handler: &_CollisionDocAlpha{}, HandlerMethod: "Get"},
		{Path: "/beta", Method: "GET", Handler: &_CollisionDocBeta{}, HandlerMethod: "Get"},
		{Path: "/delta", Method: "GET", Handler: &_CollisionDocDelta{}, HandlerMethod: "Get"},
	}
	for _, order := range _Permutations(handlers) {
		doc := Build(order, nil, BuildOptions{OperationDocExtractor: DefaultOperationDocExtractor()})
		out, err := EmitYAML(doc)
		require.NoError(t, err)
		assert.Equal(t, len(_CollisionDocShapes), _AssertCollisionDocShapes(t, out, order[0].Path))
	}
}

func TestRunCLIFromConfigKeepsSeedTypesApartAcrossProfiles(t *testing.T) {
	factory := func() ghttp.RouteEntriesProvider {
		route := ghttp.NewSimpleRoute()
		route.SetEndpoint("/alpha", &_CollisionDocAlpha{})
		route.SetEndpoint("/beta", &_CollisionDocBeta{})
		route.SetEndpoint("/delta", &_CollisionDocDelta{})

		return route
	}

	for _, concurrency := range []int{1, 2} {
		dir := t.TempDir()
		_WriteGoaiYAML(t, dir, "title: API\nversion: 1.0.0\nenableDocstringExtraction: true\nprofiles:\n  a:\n    include:\n      paths: [/alpha, /delta]\n  b:\n    include:\n      paths: [/beta, /delta]\noutput:\n  a: a.yaml\n  b: b.yaml\n")
		var stderr strings.Builder

		code := _RunCLIFromConfig(dir, factory, io.Discard, &stderr, WithConcurrency(concurrency))

		require.Zero(t, code, stderr.String())
		checked := 0
		for _, name := range []string{"a.yaml", "b.yaml"} {
			out, err := os.ReadFile(filepath.Join(dir, name))
			require.NoError(t, err)
			checked += _AssertCollisionDocShapes(t, out, name)
		}

		assert.Equal(t, 6, checked)
	}
}

// A package-based rename whose target is another schema of the same doc must neither overwrite that schema nor
// redirect its refs: every rename is decided first and applied in one pass.
func TestMergeOperationDocSchemasRenamesInOnePass(t *testing.T) {
	components := NewComponents()
	schemaBld := newSchemaBuilder(components)
	components.Schemas["p.Item"] = &Schema{Type: "object", Properties: map[string]*Schema{"other": {Type: "boolean"}}}
	schemaBld.pkgOfName["p.Item"] = "other.test/p"
	ref := func(name string) (schema *Schema) { return &Schema{Ref: "#/components/schemas/" + name} }
	doc := &OperationDoc{
		Operation: Operation{Responses: map[string]*Response{
			"200": {Content: map[string]*MediaType{"application/json": {Schema: ref("p.Item")}}},
			"201": {Content: map[string]*MediaType{"application/json": {Schema: ref("a.test.p.Item")}}},
		}},
		Schemas: map[string]*Schema{
			"p.Item":        {Type: "object", Properties: map[string]*Schema{"a": {Type: "integer"}}},
			"a.test.p.Item": {Type: "object", Properties: map[string]*Schema{"z": {Type: "string"}}},
		},
		SchemaPackages: map[string]string{"p.Item": "a.test/p", "a.test.p.Item": "a.test/p"},
	}

	_MergeOperationDocSchemas(schemaBld, doc)

	schemas, _ := _Plain(t, components.Schemas).(map[string]any)
	shape := func(status string) (resolved any) {
		return _Structural(t, _Plain(t, doc.Operation.Responses[status].Content["application/json"].Schema), schemas, nil)
	}

	assert.Equal(t, _Plain(t, &Schema{Type: "object", Properties: map[string]*Schema{"a": {Type: "integer"}}}), shape("200"))
	assert.Equal(t, _Plain(t, &Schema{Type: "object", Properties: map[string]*Schema{"z": {Type: "string"}}}), shape("201"))
	assert.Equal(t, _Plain(t, &Schema{Type: "object", Properties: map[string]*Schema{"other": {Type: "boolean"}}}), _Structural(t, schemas["p.Item"], schemas, nil))
}

// A non-generic type whose name sanitizing changes gets the same hashed key from reflection and from docstrings, so
// both paths still share one component for it.
func TestDocstringAndReflectionShareLossyNonGenericKey(t *testing.T) {
	Reset()
	defer Reset()

	handler := &_DocstringTestHandler{}
	Register(handler, "GET", nil, (*_Ωbox)(nil))
	extractor := func(handler any, methodName string) (*OperationDoc, bool) {
		if methodName != "Post" {
			return nil, false
		}

		ctx := &_DocParseContext{_SchemaBuilder: _ASTSchemaBuilderFromSource(t, "github.com/yetiz-org/gone/goai", "package goai\n"+_KeySourceDecls)}

		return _ParseOpenAPIDocCommentWithContext("@goai.endpoint POST /docs\n@goai.response 200 \"R.\" schemaType=_Ωbox", methodName, ctx)
	}

	doc := Build([]OperationCandidate{
		{Path: "/reflected", Method: "GET", Handler: handler, HandlerMethod: "Get"},
		{Path: "/docs", Method: "POST", Handler: handler, HandlerMethod: "Post"},
	}, nil, BuildOptions{OperationDocExtractor: extractor})
	_, err := EmitYAML(doc)
	require.NoError(t, err)

	reflected := doc.Paths["/reflected"].Get.Responses["200"].Content["application/json"].Schema.Ref
	documented := doc.Paths["/docs"].Post.Responses["200"].Content["application/json"].Schema.Ref
	assert.Equal(t, reflected, documented)
	assert.Regexp(t, `^#/components/schemas/goai\.__box\.[0-9a-f]{12}$`, reflected)
	assert.Len(t, doc.Components.Schemas, 1)
}

// _KeyReflectHandler serves the reflected operations of mixed reflection-plus-docstring builds.
type _KeyReflectHandler struct {
	ghttp.DefaultHTTPHandlerTask
}

// _KeyReflectVerbs are the methods, each answering 200, that reflected types register under, one type each, with the
// operation each sets.
var _KeyReflectVerbs = []struct {
	_Verb      string
	_Operation func(item *PathItem) (op *Operation)
}{
	{_Verb: "GET", _Operation: func(item *PathItem) (op *Operation) { return item.Get }},
	{_Verb: "PUT", _Operation: func(item *PathItem) (op *Operation) { return item.Put }},
	{_Verb: "PATCH", _Operation: func(item *PathItem) (op *Operation) { return item.Patch }},
	{_Verb: "OPTIONS", _Operation: func(item *PathItem) (op *Operation) { return item.Options }},
	{_Verb: "HEAD", _Operation: func(item *PathItem) (op *Operation) { return item.Head }},
	{_Verb: "TRACE", _Operation: func(item *PathItem) (op *Operation) { return item.Trace }},
}

// _MixedKeyShapes builds reflected types, each the registered response of one operation, together with doc methods,
// the reflected operations first when reflectFirst is set. It returns the structural schema and the ref of every
// response, keyed like _KeyDocShapes for docs and "r<index>" for reflected types.
func _MixedKeyShapes(t *testing.T, reflected []reflect.Type, methods []_KeyDocMethod, reflectFirst bool) (shapes map[string]any, refs map[string]string) {
	Reset()
	defer Reset()

	var reflectCandidates []OperationCandidate
	for i, typ := range reflected {
		Register(&_KeyReflectHandler{}, _KeyReflectVerbs[i]._Verb, nil, reflect.Zero(reflect.PointerTo(typ)).Interface())
		reflectCandidates = append(reflectCandidates, OperationCandidate{Path: fmt.Sprintf("/r%d", i), Method: _KeyReflectVerbs[i]._Verb, Handler: &_KeyReflectHandler{}, HandlerMethod: "Get"})
	}

	docCandidates, extractor := _KeyDocInputs(t, methods)
	candidates := append(slices.Clone(docCandidates), reflectCandidates...)
	if reflectFirst {
		candidates = append(slices.Clone(reflectCandidates), docCandidates...)
	}

	doc := Build(candidates, nil, BuildOptions{OperationDocExtractor: extractor})
	require.NoError(t, doc.Err())
	out, err := EmitYAML(doc)
	require.NoError(t, err)
	shapes = _EmittedResponseShapes(t, out, methods)
	schemas, _ := _Plain(t, doc.Components.Schemas).(map[string]any)
	refs = map[string]string{}
	for i, verb := range _KeyReflectVerbs[:len(reflected)] {
		schema := verb._Operation(doc.Paths[fmt.Sprintf("/r%d", i)]).Responses["200"].Content["application/json"].Schema
		shapes[fmt.Sprintf("r%d", i)] = _Structural(t, _Plain(t, schema), schemas, nil)
		refs[fmt.Sprintf("r%d", i)] = schema.Ref
	}

	for i, method := range methods {
		path := fmt.Sprintf("/m%d", i)
		if method._Scoped {
			path += "/alt"
		}

		for j, expr := range method._Exprs {
			refs[fmt.Sprintf("%d %s", i, expr)] = doc.Paths[path].Get.Responses[fmt.Sprint(200+j)].Content["application/json"].Schema.Ref
		}
	}

	return shapes, refs
}

// A doc schema whose key a reflected type of a different type holds moves to a hashed key, and a reflected type never
// lands on a key a doc schema of a different type holds, in either build order; the same type still shares one key.
func TestBuildKeepsReflectedAndDocstringTypesApart(t *testing.T) {
	const goaiPkg = "github.com/yetiz-org/gone/goai"
	const fixtures = goaiPkg + "/internal/testfixtures"
	lookalikes := "package goai\n" + _KeySourceDecls + _KeyLookalikeDecls
	slashed := "package goai\nimport x \"" + fixtures + "/dot/x\"\n" + _KeySourceDecls
	for name, scenario := range map[string]struct {
		_Reflected []reflect.Type
		_Methods   []_KeyDocMethod
		_Shared    map[string]string
	}{
		"pointer versus a generic named ptr": {
			_Reflected: []reflect.Type{reflect.TypeFor[_CollisionBox[*int]]()},
			_Methods:   []_KeyDocMethod{{_Pkg: goaiPkg, _Source: lookalikes, _Exprs: []string{"_CollisionBox[ptr[int]]"}}},
		},
		"package paths that dot alike": {
			_Reflected: []reflect.Type{reflect.TypeFor[qp.Item](), reflect.TypeFor[abp.Item]()},
			_Methods:   []_KeyDocMethod{{_Pkg: fixtures + "/dotpkg/a/b/p", _Source: "package p\ntype Item struct { B bool `json:\"b\"` }\n", _Exprs: []string{"Item"}}},
		},
		"package paths that dot alike, the doc taking the full key": {
			_Reflected: []reflect.Type{reflect.TypeFor[abp.Item]()},
			_Methods: []_KeyDocMethod{
				{_Pkg: fixtures + "/dotpkg/q/p", _Source: "package p\ntype Item struct { Q int `json:\"q\"` }\n", _Exprs: []string{"Item"}},
				{_Pkg: fixtures + "/dotpkg/a/b/p", _Source: "package p\ntype Item struct { B bool `json:\"b\"` }\n", _Exprs: []string{"Item"}},
			},
		},
		"package paths with characters a key cannot hold": {
			_Reflected: []reflect.Type{reflect.TypeFor[qp.Item](), reflect.TypeFor[tildep.Item](), reflect.TypeFor[tilde.Item](), reflect.TypeFor[othertilde.Item]()},
			_Methods: []_KeyDocMethod{
				{_Pkg: fixtures + "/dotpkg/q/p", _Source: "package p\ntype Item struct { Q int `json:\"q\"` }\n", _Exprs: []string{"Item"}},
				{_Pkg: fixtures + "/til~de/p", _Source: "package p\ntype Item struct { TP int `json:\"tp\"` }\n", _Exprs: []string{"Item"}},
				{_Pkg: fixtures + "/til~de", _Source: "package tilde\ntype Item struct { T int `json:\"t\"` }\n", _Exprs: []string{"Item"}},
				{_Pkg: fixtures + "/other/til~de", _Source: "package tilde\ntype Item struct { O string `json:\"o\"` }\n", _Exprs: []string{"Item"}},
			},
			_Shared: map[string]string{"r0": "0 Item", "r1": "1 Item", "r2": "2 Item", "r3": "3 Item"},
		},
		"a schema name that spells a reflected type's key": {
			_Reflected: []reflect.Type{reflect.TypeFor[qp.Item]()},
			_Methods:   []_KeyDocMethod{{_Pkg: fixtures + "/dotpkg/q/p", _Source: "package p\n// @goai.schemaName p.Item\ntype Other struct { O string `json:\"o\"` }\n", _Exprs: []string{"Other"}}},
		},
		"function-local types named like documented top-level types": {
			_Reflected: []reflect.Type{_LocalItem(), _LocalNode()},
			_Methods: []_KeyDocMethod{{_Pkg: goaiPkg, _Source: "package goai\ntype _Item struct { A int `json:\"a\"` }\n" +
				"type _Node struct { Next *_Node `json:\"next\"`; A int `json:\"a\"` }\n", _Exprs: []string{"_Item", "_Node"}}},
		},
		"function-local types differing only in a constraint": {
			_Reflected: []reflect.Type{_LocalBoundary(), _LocalConstrained()},
			_Methods: []_KeyDocMethod{{_Pkg: goaiPkg, _Source: "package goai\ntype _Boundary struct { Code string `json:\"code\" goai:\"maxLength=16\"` }\n" +
				"type _Constrained struct { A string `json:\"a\" goai:\"minLength=1\"` }\n", _Exprs: []string{"_Boundary", "_Constrained"}}},
		},
		"function-local types missing one constraint of the documented type": {
			_Reflected: []reflect.Type{_LocalMinLength(), _LocalPattern(), _LocalReadOnly(), _LocalWriteOnly(), _LocalDeprecated()},
			_Methods: []_KeyDocMethod{{_Pkg: goaiPkg, _Source: "package goai\n" +
				"type _MinLength struct { A string `json:\"a\" goai:\"minLength=3\"` }\n" +
				"type _Pattern struct { A string `json:\"a\" goai:\"pattern=abc\"` }\n" +
				"type _ReadOnly struct { A string `json:\"a\" goai:\"readOnly=true\"` }\n" +
				"type _WriteOnly struct { A string `json:\"a\" goai:\"writeOnly=true\"` }\n" +
				"type _Deprecated struct { A string `json:\"a\" goai:\"deprecated=true\"` }\n",
				_Exprs: []string{"_MinLength", "_Pattern", "_ReadOnly", "_WriteOnly", "_Deprecated"}}},
		},
		"a recursive function-local type through a generic component": {
			_Reflected: []reflect.Type{_LocalTree()},
			_Methods:   []_KeyDocMethod{{_Pkg: goaiPkg, _Source: "package goai\ntype _Tree struct { A int `json:\"a\"` }\n", _Exprs: []string{"_Tree"}}},
		},
		"a function-local text type named like a documented struct": {
			_Reflected: []reflect.Type{_LocalTextItem()},
			_Methods:   []_KeyDocMethod{{_Pkg: goaiPkg, _Source: "package goai\ntype _TextItem struct { A int `json:\"a\"` }\n", _Exprs: []string{"_TextItem"}}},
		},
		"a function-local struct named like a documented text type": {
			_Reflected: []reflect.Type{_LocalTextDoc()},
			_Methods: []_KeyDocMethod{{_Pkg: goaiPkg, _Source: "package goai\ntype _TextDoc struct { v int }\n" +
				"func (_TextDoc) MarshalText() ([]byte, error) { return nil, nil }\n", _Exprs: []string{"_TextDoc"}}},
		},
		"the same text type": {
			_Reflected: []reflect.Type{reflect.TypeFor[_TextMarshalerSchemaID]()},
			_Methods: []_KeyDocMethod{{_Pkg: goaiPkg, _Source: "package goai\ntype _TextMarshalerSchemaID struct { value uint64 }\n" +
				"func (_TextMarshalerSchemaID) MarshalText() ([]byte, error) { return nil, nil }\n", _Exprs: []string{"_TextMarshalerSchemaID"}}},
			_Shared: map[string]string{"r0": "0 _TextMarshalerSchemaID"},
		},
		"the same constrained type": {
			_Reflected: []reflect.Type{_LocalBoundary()},
			_Methods:   []_KeyDocMethod{{_Pkg: goaiPkg, _Source: "package goai\ntype _Boundary struct { Code string `json:\"code\" goai:\"maxLength=8\"` }\n", _Exprs: []string{"_Boundary"}}},
			_Shared:    map[string]string{"r0": "0 _Boundary"},
		},
		"the same recursive type": {
			_Reflected: []reflect.Type{reflect.TypeFor[_KeyNode]()},
			_Methods: []_KeyDocMethod{{_Pkg: goaiPkg, _Source: "package goai\n// _KeyNode links nodes.\n" +
				"type _KeyNode struct { Next *_KeyNode `json:\"next\"`; V int `json:\"v\"` }\n", _Exprs: []string{"_KeyNode"}}},
			_Shared: map[string]string{"r0": "0 _KeyNode"},
		},
		"the same types": {
			_Reflected: []reflect.Type{reflect.TypeFor[_CollisionBox[*int]](), reflect.TypeFor[_CollisionBox[slashx.T]](), reflect.TypeFor[qp.Item](), reflect.TypeFor[_CollisionBox[abp.Item]]()},
			_Methods: []_KeyDocMethod{
				{_Pkg: goaiPkg, _Source: lookalikes, _Exprs: []string{"_CollisionBox[*int]"}},
				{_Pkg: goaiPkg, _Source: slashed, _Exprs: []string{"_CollisionBox[x.T]"}},
				{_Pkg: fixtures + "/dotpkg/q/p", _Source: "package p\ntype Item struct { Q int `json:\"q\"` }\n", _Exprs: []string{"Item"}},
				{_Pkg: goaiPkg, _Source: "package goai\n" + _KeySeedImports + _KeySourceDecls, _Exprs: []string{"_CollisionBox[ab.Item]"}},
			},
			_Shared: map[string]string{"r0": "0 _CollisionBox[*int]", "r1": "1 _CollisionBox[x.T]", "r2": "2 Item", "r3": "3 _CollisionBox[ab.Item]"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			isolated := map[string]any{}
			for i, typ := range scenario._Reflected {
				alone, _ := _MixedKeyShapes(t, []reflect.Type{typ}, nil, true)
				isolated[fmt.Sprintf("r%d", i)] = alone["r0"]
			}

			for i, method := range scenario._Methods {
				for _, expr := range method._Exprs {
					alone := _KeyDocShapes(t, []_KeyDocMethod{{_Pkg: method._Pkg, _Source: method._Source, _Exprs: []string{expr}}})
					isolated[fmt.Sprintf("%d %s", i, expr)] = alone["0 "+expr]
				}
			}

			for _, reflectFirst := range []bool{true, false} {
				shapes, refs := _MixedKeyShapes(t, scenario._Reflected, scenario._Methods, reflectFirst)
				for label, shape := range isolated {
					assert.Equal(t, shape, shapes[label], "reflectFirst=%v: %s", reflectFirst, label)
				}

				for reflected, documented := range scenario._Shared {
					assert.Equal(t, refs[reflected], refs[documented], "reflectFirst=%v: %s", reflectFirst, documented)
				}

				keys := slices.Collect(maps.Values(refs))
				if scenario._Shared == nil {
					_AssertDistinctKeys(t, keys, fmt.Sprintf("reflectFirst=%v", reflectFirst))
				}

				for _, key := range keys {
					assert.Regexp(t, `^#/components/schemas/[a-zA-Z0-9._-]+$`, key, "reflectFirst=%v", reflectFirst)
				}
			}
		})
	}
}

// _KeyPair is a generic type with two parameters, for identities of multi-argument instantiations.
type _KeyPair[K comparable, V any] struct {
	Key   K `json:"key"`
	Value V `json:"value"`
}

// The docstring identity of a type argument spells it exactly as reflect does, so equal identities mean the same type;
// a spelling reflect never produces stays apart from every reflected identity.
func TestSchemaExprIdentitySpellsTypeArgumentsAsReflect(t *testing.T) {
	const pkg = "github.com/yetiz-org/gone/goai"
	imports := map[string]string{"x": pkg + "/internal/testfixtures/dot.x", "y": pkg + "/internal/testfixtures/dot/x"}
	identity := func(t *testing.T, base string, exprs ...string) (spelled string) {
		args := make([]_ASTSchemaArg, 0, len(exprs))
		for _, expr := range exprs {
			parsed, err := parser.ParseExpr(expr)
			require.NoError(t, err, expr)
			args = append(args, _ASTSchemaArg{_Expr: parsed, _Imports: imports})
		}

		_, spelled, _ = _SchemaExprComponentSuffix(args, nil, pkg)

		return base + "[" + spelled + "]"
	}

	for expr, typ := range map[string]reflect.Type{
		"*int":                 reflect.TypeFor[_CollisionBox[*int]](),
		"[]byte":               reflect.TypeFor[_CollisionBox[[]byte]](),
		"[3]rune":              reflect.TypeFor[_CollisionBox[[3]rune]](),
		"map[string]any":       reflect.TypeFor[_CollisionBox[map[string]any]](),
		"x.T":                  reflect.TypeFor[_CollisionBox[dotx.T]](),
		"*y.T":                 reflect.TypeFor[_CollisionBox[*slashx.T]](),
		"_CollisionBox[_Ωbox]": reflect.TypeFor[_CollisionBox[_CollisionBox[_Ωbox]]](),
		"struct{}":             reflect.TypeFor[_CollisionBox[struct{}]](),
		"struct{ A int `json:\"a\"`; B, C string }": reflect.TypeFor[_CollisionBox[struct {
			A    int `json:"a"`
			B, C string
		}]](),
		"chan error": reflect.TypeFor[_CollisionBox[chan error]](),
	} {
		assert.Equal(t, typ.Name(), identity(t, "_CollisionBox", expr), expr)
	}

	assert.Equal(t, reflect.TypeFor[_KeyPair[string, *dotx.T]]().Name(), identity(t, "_KeyPair", "string", "*x.T"))
	for expr, typ := range map[string]reflect.Type{
		"func(int) string": reflect.TypeFor[_CollisionBox[func(int) string]](),
		"struct{ _Ωbox }":  reflect.TypeFor[_CollisionBox[struct{ _Ωbox }]](),
		"[0x3]int":         reflect.TypeFor[_CollisionBox[[0x3]int]](),
		"interface{ M() }": reflect.TypeFor[_CollisionBox[interface{ M() }]](),
	} {
		assert.NotEqual(t, typ.Name(), identity(t, "_CollisionBox", expr), expr)
	}
}

// A type argument whose readable spelling names a generic or package ptr, array, or map, or an import path segment
// after the first with a dot, could spell like another type, so both paths hash it; other keys stay readable.
func TestLookalikeTypeArgumentsAreHashedOnBothPaths(t *testing.T) {
	hashed := `\.[0-9a-f]{12}$`
	for _, typ := range []reflect.Type{
		reflect.TypeFor[_CollisionBox[lookalike.PtrInt]](),
		reflect.TypeFor[_CollisionBox[lookalike.ArrayInt]](),
		reflect.TypeFor[_CollisionBox[abp.Item]](),
		reflect.TypeFor[_CollisionBox[lookalikeptr.T]](),
	} {
		assert.Regexp(t, hashed, _ComponentTypeName(typ), typ.Name())
	}

	for _, typ := range []reflect.Type{
		reflect.TypeFor[_CollisionBox[*int]](),
		reflect.TypeFor[_CollisionBox[map[string][]int]](),
		reflect.TypeFor[_CollisionBox[absp.Item]](),
	} {
		assert.NotRegexp(t, hashed, _ComponentTypeName(typ), typ.Name())
	}

	source := "package p\n" + _KeySeedImports + _KeySourceDecls + _KeyLookalikeDecls
	for expr, lossy := range map[string]bool{
		"_CollisionBox[ptr[int]]":              true,
		"_CollisionBox[map[string]array[int]]": true,
		"_CollisionBox[ab.Item]":               true,
		"_CollisionBox[lp.T]":                  true,
		"_CollisionBox[*int]":                  false,
		"_CollisionBox[map[string][]int]":      false,
		"_CollisionBox[abs.Item]":              false,
	} {
		_, keys := _ASTShapes(t, "example.test/p", source, []string{expr})
		if lossy {
			assert.Regexp(t, hashed, keys[0], expr)
		} else {
			assert.NotRegexp(t, hashed, keys[0], expr)
		}
	}
}

// A package directory with characters a component key cannot hold gives a sanitized key plus the hash of the type's
// identity, the same from reflection and from docstrings, on the short key, the full key, and the docstring parser's
// fallback key.
func TestComponentKeysWithInvalidPackageCharactersAreHashedAlike(t *testing.T) {
	const fixtures = "github.com/yetiz-org/gone/goai/internal/testfixtures"
	hash := func(pkg string, name string) (suffix string) { return "." + _IdentityHash(pkg+"\x00"+name) }

	_, keys := _ReflectShapes(t, []reflect.Type{reflect.TypeFor[tilde.Item]()})
	assert.Equal(t, []string{"#/components/schemas/til_de.Item" + hash(fixtures+"/til~de", "Item")}, keys)
	_, keys = _ReflectShapes(t, []reflect.Type{reflect.TypeFor[qp.Item](), reflect.TypeFor[tildep.Item]()})
	assert.Equal(t, "#/components/schemas/"+strings.ReplaceAll(fixtures, "/", ".")+".til_de.p.Item"+hash(fixtures+"/til~de/p", "Item"), keys[1])

	_, keys = _ASTShapes(t, fixtures+"/til~de", "package tilde\ntype Item struct { T int `json:\"t\"` }\n", []string{"Item"})
	assert.Equal(t, []string{"#/components/schemas/til_de.Item" + hash(fixtures+"/til~de", "Item")}, keys)

	_, keys = _ReflectShapes(t, []reflect.Type{reflect.TypeFor[tilde.Ωitem]()})
	assert.Equal(t, []string{"#/components/schemas/til_de._item" + hash(fixtures+"/til~de", "Ωitem")}, keys, "one hash, not two")
	_, keys = _ASTShapes(t, fixtures+"/til~de", "package tilde\ntype Ωitem struct { W int `json:\"w\"` }\n", []string{"Ωitem"})
	assert.Equal(t, []string{"#/components/schemas/til_de._item" + hash(fixtures+"/til~de", "Ωitem")}, keys, "one hash, not two")

	// A doc moving to its full key past a schema without a package, as a custom extractor stores, hashes its identity.
	schemaBld := newSchemaBuilder(NewComponents())
	schemaBld.components.Schemas["p.Item"] = &Schema{Type: "object"}
	identity := fixtures + "/til~de/p\x00Item"
	assert.Equal(t, strings.ReplaceAll(fixtures, "/", ".")+".til_de.p.Item."+_IdentityHash(identity), _OperationDocSchemaComponentName(schemaBld, "p.Item", fixtures+"/til~de/p", identity))

	lookalikes := "package p\n" + _KeySourceDecls + "// @goai.schemaName Café\ntype CafeA struct { A int `json:\"a\"` }\n" +
		"// @goai.schemaName Cafè\ntype CafeB struct { B string `json:\"b\"` }\n"
	_, keys = _ASTShapes(t, fixtures+"/til~de/p", lookalikes, []string{"CafeA", "CafeB"})
	_AssertDistinctKeys(t, keys, "AST fallback")
}

// One type gets one key in every doc, whatever other types a doc names alongside it, so docs share its component.
func TestBuildGivesOneTypeOneKeyAcrossDocs(t *testing.T) {
	source := "package p\n" + _KeySourceDecls + _KeyLookalikeDecls
	methods := []_KeyDocMethod{
		{_Pkg: "example.test/p", _Source: source, _Exprs: []string{"_CollisionBox[ptr[int]]"}},
		{_Pkg: "example.test/p", _Source: source, _Exprs: []string{"_CollisionBox[*int]", "_CollisionBox[ptr[int]]"}},
	}
	for _, order := range _Permutations([]int{0, 1}) {
		ordered := []_KeyDocMethod{methods[order[0]], methods[order[1]]}
		for _, typeOrder := range [][]_KeyDocMethod{ordered, _ReversedExprs(ordered)} {
			_, refs := _MixedKeyShapes(t, nil, typeOrder, true)
			assert.Equal(t, refs["0 _CollisionBox[ptr[int]]"], refs["1 _CollisionBox[ptr[int]]"], "%v", order)
		}
	}
}

// Docs naming one documented type share one key even after a function-local type of the same spelling took the
// type's name first, however many docs name it, scoped to an endpoint or not, and in either reflection order.
func TestBuildGivesOneDocTypeOneKeyAfterReflectedShadow(t *testing.T) {
	const goaiPkg = "github.com/yetiz-org/gone/goai"
	const source = "package goai\ntype _Boundary struct { Code string `json:\"code\" goai:\"maxLength=16\"` }\n"
	methods := []_KeyDocMethod{
		{_Pkg: goaiPkg, _Source: source, _Exprs: []string{"_Boundary"}},
		{_Pkg: goaiPkg, _Source: source, _Exprs: []string{"_Boundary"}},
		{_Pkg: goaiPkg, _Source: source, _Exprs: []string{"_Boundary"}, _Scoped: true},
	}
	for _, reflectFirst := range []bool{true, false} {
		shapes, refs := _MixedKeyShapes(t, []reflect.Type{_LocalBoundary()}, methods, reflectFirst)
		assert.NotEqual(t, refs["r0"], refs["0 _Boundary"], "reflectFirst=%v", reflectFirst)
		assert.Equal(t, refs["0 _Boundary"], refs["1 _Boundary"], "reflectFirst=%v", reflectFirst)
		assert.Equal(t, refs["0 _Boundary"], refs["2 _Boundary"], "reflectFirst=%v", reflectFirst)
		assert.NotEqual(t, shapes["r0"], shapes["0 _Boundary"], "reflectFirst=%v", reflectFirst)
	}
}

// _Interleaved is a top-level type that reflection and docs both name, next to a function-local type of the same
// spelling and another shape.
type _Interleaved struct {
	Code string `json:"code" goai:"maxLength=16"`
}

// _LocalInterleaved returns a function-local type spelled like _Interleaved with a different maxLength.
func _LocalInterleaved() (typ reflect.Type) {
	type _Interleaved struct {
		Code string `json:"code" goai:"maxLength=8"`
	}

	return reflect.TypeFor[_Interleaved]()
}

// _LocalInterleavedWide returns another function-local type spelled like _Interleaved, with a third maxLength.
func _LocalInterleavedWide() (typ reflect.Type) {
	type _Interleaved struct {
		Code string `json:"code" goai:"maxLength=12"`
	}

	return reflect.TypeFor[_Interleaved]()
}

// _InterleavedMethods are three docs naming the top-level _Interleaved, the last scoped to an endpoint.
func _InterleavedMethods() (methods []_KeyDocMethod) {
	const source = "package goai\ntype _Interleaved struct { Code string `json:\"code\" goai:\"maxLength=16\"` }\n"

	return []_KeyDocMethod{
		{_Pkg: "github.com/yetiz-org/gone/goai", _Source: source, _Exprs: []string{"_Interleaved"}},
		{_Pkg: "github.com/yetiz-org/gone/goai", _Source: source, _Exprs: []string{"_Interleaved"}},
		{_Pkg: "github.com/yetiz-org/gone/goai", _Source: source, _Exprs: []string{"_Interleaved"}, _Scoped: true},
	}
}

// _InterleavedRefs builds reflected types, operation ri responding with reflected[i], and methods, operation mi, in
// order, and returns each operation's response ref with the number of components whose key holds _Interleaved.
func _InterleavedRefs(t *testing.T, reflected []reflect.Type, methods []_KeyDocMethod, order []string) (refs map[string]string, related int) {
	Reset()
	defer Reset()

	docCandidates, extractor := _KeyDocInputs(t, methods)
	byToken := map[string][]OperationCandidate{}
	for i, typ := range reflected {
		Register(&_KeyReflectHandler{}, _KeyReflectVerbs[i]._Verb, nil, reflect.Zero(reflect.PointerTo(typ)).Interface())
		byToken[fmt.Sprintf("r%d", i)] = []OperationCandidate{{Path: fmt.Sprintf("/r%d", i), Method: _KeyReflectVerbs[i]._Verb, Handler: &_KeyReflectHandler{}, HandlerMethod: "Get"}}
	}

	for _, candidate := range docCandidates {
		token := "m" + strings.TrimSuffix(strings.TrimPrefix(candidate.Path, "/m"), "/alt")
		byToken[token] = append(byToken[token], candidate)
	}

	var candidates []OperationCandidate
	for _, token := range order {
		candidates = append(candidates, byToken[token]...)
	}

	doc := Build(candidates, nil, BuildOptions{OperationDocExtractor: extractor})
	require.NoError(t, doc.Err())
	refs = map[string]string{}
	for i := range reflected {
		op := _KeyReflectVerbs[i]._Operation(doc.Paths[fmt.Sprintf("/r%d", i)])
		require.NotNil(t, op, "r%d", i)
		refs[fmt.Sprintf("r%d", i)] = op.Responses["200"].Content["application/json"].Schema.Ref
	}

	for i, method := range methods {
		path := fmt.Sprintf("/m%d", i)
		if method._Scoped {
			path += "/alt"
		}

		refs[fmt.Sprintf("m%d", i)] = doc.Paths[path].Get.Responses["200"].Content["application/json"].Schema.Ref
	}

	for key := range doc.Components.Schemas {
		if strings.Contains(key, "_Interleaved") {
			related++
		}
	}

	return refs, related
}

// One documented type shares one key with every doc and with the reflected type it is, in every order reflected and
// documented operations interleave in, while a function-local type of its spelling keeps its own key.
func TestBuildGivesOneTypeOneKeyAcrossInterleavedOperations(t *testing.T) {
	reflected := []reflect.Type{_LocalInterleaved(), reflect.TypeFor[_Interleaved]()}
	tokens := []string{"r0", "r1", "m0", "m1", "m2"}
	for _, permutation := range _Permutations([]int{0, 1, 2, 3, 4}) {
		order := make([]string, 0, len(permutation))
		for _, index := range permutation {
			order = append(order, tokens[index])
		}

		refs, related := _InterleavedRefs(t, reflected, _InterleavedMethods(), order)
		assert.NotEqual(t, refs["r0"], refs["r1"], "%v", order)
		for _, method := range []string{"m0", "m1", "m2"} {
			assert.Equal(t, refs["r1"], refs[method], "%v %s", order, method)
		}

		assert.Equal(t, 2, related, "%v", order)
	}
}

// A doc never takes over a name a type of its spelling but another shape settled on, while its docs still share one
// key.
func TestBuildKeepsDocTypeOffAnotherShapesName(t *testing.T) {
	reflected := []reflect.Type{_LocalInterleaved(), _LocalInterleavedWide()}
	for _, order := range [][]string{{"r0", "r1", "m0", "m1", "m2"}, {"r0", "m0", "r1", "m1", "m2"}} {
		refs, related := _InterleavedRefs(t, reflected, _InterleavedMethods(), order)
		for _, method := range []string{"m0", "m1", "m2"} {
			assert.Equal(t, refs["m0"], refs[method], "%v %s", order, method)
			assert.NotEqual(t, refs["r0"], refs[method], "%v %s", order, method)
			assert.NotEqual(t, refs["r1"], refs[method], "%v %s", order, method)
		}

		assert.NotEqual(t, refs["r0"], refs["r1"], "%v", order)
		assert.Equal(t, 3, related, "%v", order)
	}
}

// _LocalInterleavedExample returns a function-local type spelled like _Interleaved with the documented constraint but
// another example.
func _LocalInterleavedExample() (typ reflect.Type) {
	type _Interleaved struct {
		Code string `json:"code" goai:"maxLength=16;example=local"`
	}

	return reflect.TypeFor[_Interleaved]()
}

// A doc never takes over the name of a type of its spelling that differs only in an example, so its own example
// stays; its docs still share one key.
func TestBuildKeepsDocTypeOffAnotherExamplesName(t *testing.T) {
	const source = "package goai\ntype _Interleaved struct { Code string `json:\"code\" goai:\"maxLength=16;example=public\"` }\n"
	methods := []_KeyDocMethod{
		{_Pkg: "github.com/yetiz-org/gone/goai", _Source: source, _Exprs: []string{"_Interleaved"}},
		{_Pkg: "github.com/yetiz-org/gone/goai", _Source: source, _Exprs: []string{"_Interleaved"}},
		{_Pkg: "github.com/yetiz-org/gone/goai", _Source: source, _Exprs: []string{"_Interleaved"}, _Scoped: true},
	}
	reflected := []reflect.Type{_LocalInterleaved(), _LocalInterleavedExample()}
	for _, order := range [][]string{{"r0", "r1", "m0", "m1", "m2"}, {"m2", "m1", "m0", "r1", "r0"}, {"r0", "m0", "r1", "m1", "m2"}} {
		refs, related := _InterleavedRefs(t, reflected, methods, order)
		for _, method := range []string{"m0", "m1", "m2"} {
			assert.Equal(t, refs["m0"], refs[method], "%v %s", order, method)
			assert.NotEqual(t, refs["r0"], refs[method], "%v %s", order, method)
			assert.NotEqual(t, refs["r1"], refs[method], "%v %s", order, method)
		}

		assert.Equal(t, 3, related, "%v", order)
	}
}

// A doc schema of another type, whose schema name spells the documented type's key, never shares that type's key.
func TestBuildKeepsRenamedDocTypeOffDocumentedTypesName(t *testing.T) {
	const source = "package goai\ntype _Interleaved struct { Code string `json:\"code\" goai:\"maxLength=16\"` }\n" +
		"// @goai.schemaName github.com.yetiz-org.gone.goai._Interleaved\ntype _Other struct { Code string `json:\"code\" goai:\"maxLength=16\"` }\n"
	methods := []_KeyDocMethod{
		{_Pkg: "github.com/yetiz-org/gone/goai", _Source: source, _Exprs: []string{"_Other"}},
		{_Pkg: "github.com/yetiz-org/gone/goai", _Source: source, _Exprs: []string{"_Interleaved"}},
		{_Pkg: "github.com/yetiz-org/gone/goai", _Source: source, _Exprs: []string{"_Interleaved"}, _Scoped: true},
	}
	for _, order := range [][]string{{"r0", "m0", "m1", "m2"}, {"r0", "m1", "m0", "m2"}} {
		refs, _ := _InterleavedRefs(t, []reflect.Type{_LocalInterleaved()}, methods, order)
		assert.NotEqual(t, refs["m0"], refs["m1"], "%v", order)
		assert.Equal(t, refs["m1"], refs["m2"], "%v", order)
		assert.NotEqual(t, refs["r0"], refs["m0"], "%v", order)
		assert.NotEqual(t, refs["r0"], refs["m1"], "%v", order)
	}
}

// A doc schema without an identity, as a custom extractor builds it, keeps sharing the key a reflected type of its
// package holds.
func TestMergeOperationDocSchemasWithoutIdentityShareReflectedKey(t *testing.T) {
	const pkg = "github.com/yetiz-org/gone/goai/internal/testfixtures/dotpkg/q/p"
	schemaBld := newSchemaBuilder(NewComponents())
	require.Equal(t, "#/components/schemas/p.Item", schemaBld.build(reflect.TypeFor[qp.Item]()).Ref)
	doc := &OperationDoc{
		Operation:      Operation{Responses: map[string]*Response{"200": {Content: map[string]*MediaType{"application/json": {Schema: &Schema{Ref: "#/components/schemas/p.Item"}}}}}},
		Schemas:        map[string]*Schema{"p.Item": {Type: "object"}},
		SchemaPackages: map[string]string{"p.Item": pkg},
	}

	_MergeOperationDocSchemas(schemaBld, doc)

	assert.Equal(t, "#/components/schemas/p.Item", doc.Operation.Responses["200"].Content["application/json"].Schema.Ref)
}

// _KeyNode is a top-level recursive type that the docstring parser and reflection both build.
type _KeyNode struct {
	Next *_KeyNode `json:"next"`
	V    int       `json:"v"`
}

// _LocalItem returns a function-local type named like a top-level type a doc declares in the same package, with the
// same field name but another type; reflection gives both one package path and name.
func _LocalItem() (typ reflect.Type) {
	type _Item struct {
		A string `json:"a"`
	}

	return reflect.TypeFor[_Item]()
}

// _LocalNode returns a recursive function-local type named like a documented recursive top-level type.
func _LocalNode() (typ reflect.Type) {
	type _Node struct {
		Next *_Node `json:"next"`
		B    string `json:"b"`
	}

	return reflect.TypeFor[_Node]()
}

// A reflected type that may not share a docstring schema's name settles on its own name once, so every later build of
// it refers to that name.
func TestReflectedTypeSplitFromDocSchemaKeepsOneName(t *testing.T) {
	const name = "goai._Item"
	schemaBld := newSchemaBuilder(NewComponents())
	schemaBld.components.Schemas[name] = &Schema{Type: "object", Properties: map[string]*Schema{"a": {Type: "integer", Format: "int32"}}}
	schemaBld.pkgOfName[name] = "github.com/yetiz-org/gone/goai"
	schemaBld._DocIdentityOfName[name] = "github.com/yetiz-org/gone/goai\x00_Item"

	first := schemaBld.build(_LocalItem())
	second := schemaBld.build(_LocalItem())

	assert.NotEqual(t, "#/components/schemas/"+name, first.Ref)
	assert.Equal(t, first.Ref, second.Ref)
	assert.Len(t, schemaBld.components.Schemas, 2)
}

// Two schemas that differ only by enum or default describe different values, so they never share a component.
func TestShapeComparerTellsEnumAndDefaultApart(t *testing.T) {
	compare := &_ShapeComparer{_Left: func(string) (schema *Schema) { return nil }, _Right: func(string) (schema *Schema) { return nil }}
	base := func() (schema *Schema) {
		return &Schema{Type: "object", Properties: map[string]*Schema{"kind": {Type: "string"}}}
	}

	same := base()
	assert.True(t, compare._Same(base(), same))

	enumLeft, enumRight := base(), base()
	enumLeft.Properties["kind"].Enum = []any{"a", "b"}
	enumRight.Properties["kind"].Enum = []any{"c"}
	assert.False(t, compare._Same(enumLeft, enumRight), "enum values must tell the shapes apart")

	defaultLeft, defaultRight := base(), base()
	defaultLeft.Properties["kind"].Default = "a"
	assert.False(t, compare._Same(defaultLeft, defaultRight), "a default must tell the shapes apart")
}

// _LocalBoundary returns a function-local type whose only difference from the documented top-level _Boundary is its
// maxLength.
func _LocalBoundary() (typ reflect.Type) {
	type _Boundary struct {
		Code string `json:"code" goai:"maxLength=8"`
	}

	return reflect.TypeFor[_Boundary]()
}

// _LocalConstrained returns a function-local type whose only difference from the documented top-level _Constrained is
// its minLength.
func _LocalConstrained() (typ reflect.Type) {
	type _Constrained struct {
		A string `json:"a" goai:"minLength=8"`
	}

	return reflect.TypeFor[_Constrained]()
}

// Schemas that differ in any field, a constraint, an annotation, or an example alike, describe different types; a
// Schema field added later is compared too.
func TestShapeComparerComparesEveryField(t *testing.T) {
	differ := func(field reflect.StructField) (value reflect.Value) {
		switch field.Type.Kind() {
		case reflect.String:
			return reflect.ValueOf("x").Convert(field.Type)
		case reflect.Bool:
			return reflect.ValueOf(true)
		case reflect.Pointer:
			return reflect.New(field.Type.Elem())
		case reflect.Slice:
			slice := reflect.MakeSlice(field.Type, 1, 1)
			if field.Type.Elem().Kind() == reflect.Pointer {
				slice.Index(0).Set(reflect.New(field.Type.Elem().Elem()))
			} else {
				slice.Index(0).Set(reflect.ValueOf("x").Convert(field.Type.Elem()))
			}

			return slice
		case reflect.Map:
			mapped := reflect.MakeMap(field.Type)
			value := reflect.New(field.Type.Elem()).Elem()
			if field.Type.Elem().Kind() == reflect.Pointer {
				value = reflect.New(field.Type.Elem().Elem())
			} else {
				value.Set(reflect.ValueOf("x"))
			}

			mapped.SetMapIndex(reflect.ValueOf("x-k"), value)

			return mapped
		default:
			return reflect.ValueOf("x")
		}
	}

	comparer := &_ShapeComparer{_Left: func(string) (schema *Schema) { return nil }, _Right: func(string) (schema *Schema) { return nil }, _Assumed: map[[2]string]bool{}}
	for i := range reflect.TypeFor[Schema]().NumField() {
		field := reflect.TypeFor[Schema]().Field(i)
		if !field.IsExported() {
			continue
		}

		changed := &Schema{}
		reflect.ValueOf(changed).Elem().Field(i).Set(differ(field))
		assert.False(t, comparer._Same(&Schema{}, changed), field.Name)
	}

	assert.True(t, comparer._Same(&Schema{Required: []string{"a", "b"}}, &Schema{Required: []string{"b", "a"}}), "required order")
	assert.False(t, comparer._Same(&Schema{AdditionalProperties: true}, &Schema{AdditionalProperties: &Schema{}}), "additionalProperties")
	assert.False(t, comparer._Same(&Schema{AdditionalProperties: &Schema{}}, &Schema{AdditionalProperties: true}), "additionalProperties")
	assert.False(t, comparer._Same(&Schema{AdditionalProperties: []*Schema{{}}}, &Schema{AdditionalProperties: true}), "a schema list against a bool")
	assert.False(t, comparer._Same(&Schema{AdditionalProperties: map[string]*Schema{"a": {}}}, &Schema{AdditionalProperties: true}), "a schema map against a bool")

	// Child schemas compare by the targets each side's refs resolve to, not by how the refs are spelled.
	byRef := func(targets map[string]*Schema) (lookup func(ref string) (schema *Schema)) {
		return func(ref string) (schema *Schema) { return targets[ref] }
	}
	resolved := &_ShapeComparer{
		_Left:    byRef(map[string]*Schema{"#/components/schemas/a": {Type: "string"}, "#/components/schemas/b": {Type: "integer"}}),
		_Right:   byRef(map[string]*Schema{"#/components/schemas/a": {Type: "integer"}, "#/components/schemas/c": {Type: "integer"}}),
		_Assumed: map[[2]string]bool{},
	}
	assert.False(t, resolved._Same(&Schema{AdditionalProperties: &Schema{Ref: "#/components/schemas/a"}}, &Schema{AdditionalProperties: &Schema{Ref: "#/components/schemas/a"}}), "one name, different targets")
	assert.True(t, resolved._Same(&Schema{AdditionalProperties: &Schema{Ref: "#/components/schemas/b"}}, &Schema{AdditionalProperties: &Schema{Ref: "#/components/schemas/c"}}), "different names, one shape")
}

// _LocalMinLength through _LocalDeprecated return function-local types with one plain string field, named like the
// top-level types a doc declares with one constraint each.
func _LocalMinLength() (typ reflect.Type) {
	type _MinLength struct {
		A string `json:"a"`
	}

	return reflect.TypeFor[_MinLength]()
}

func _LocalPattern() (typ reflect.Type) {
	type _Pattern struct {
		A string `json:"a"`
	}

	return reflect.TypeFor[_Pattern]()
}

func _LocalReadOnly() (typ reflect.Type) {
	type _ReadOnly struct {
		A string `json:"a"`
	}

	return reflect.TypeFor[_ReadOnly]()
}

func _LocalWriteOnly() (typ reflect.Type) {
	type _WriteOnly struct {
		A string `json:"a"`
	}

	return reflect.TypeFor[_WriteOnly]()
}

func _LocalDeprecated() (typ reflect.Type) {
	type _Deprecated struct {
		A string `json:"a"`
	}

	return reflect.TypeFor[_Deprecated]()
}

// _LocalTree returns a recursive function-local type whose recursion runs through a generic component, built while it
// is, named like a documented top-level type of another shape.
func _LocalTree() (typ reflect.Type) {
	type _Tree struct {
		Kids []_CollisionBox[*_Tree] `json:"kids"`
	}

	return reflect.TypeFor[_Tree]()
}

// _LocalTextItem returns a function-local type that encodes as text, named like a documented top-level struct.
func _LocalTextItem() (typ reflect.Type) {
	type _TextItem struct {
		_TextMarshalerSchemaID
	}

	return reflect.TypeFor[_TextItem]()
}

// _LocalTextDoc returns a function-local struct named like a documented top-level type that encodes as text.
func _LocalTextDoc() (typ reflect.Type) {
	type _TextDoc struct {
		A int `json:"a"`
	}

	return reflect.TypeFor[_TextDoc]()
}
