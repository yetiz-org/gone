package goai

import (
	"encoding/json"
	"go/parser"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yetiz-org/gone/channel"
	"github.com/yetiz-org/gone/erresponse"
	"github.com/yetiz-org/gone/ghttp"
	firstmodels "github.com/yetiz-org/gone/goai/internal/testfixtures/collision/first/models"
	secondmodels "github.com/yetiz-org/gone/goai/internal/testfixtures/collision/second/models"
	"github.com/yetiz-org/gone/goai/internal/testfixtures/embedfixture"
	"github.com/yetiz-org/gone/goai/internal/testfixtures/generic/page"
)

type _TextMarshalerSchemaID struct {
	value uint64
}

func (_TextMarshalerSchemaID) MarshalText() ([]byte, error) {
	return []byte("txt_123"), nil
}

type _OptionalSchemaValue[T any] struct {
	Set   bool
	Value *T
}

func (o *_OptionalSchemaValue[T]) UnmarshalJSON(data []byte) error {
	o.Set = true
	if string(data) == "null" {
		o.Value = nil
		return nil
	}

	var value T
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}

	o.Value = &value
	return nil
}

func TestApplyGoaiTagParsesExampleBySchemaType(t *testing.T) {
	tests := []struct {
		name     string
		schema   *Schema
		tag      string
		expected any
	}{
		{
			name:     "string example remains string",
			schema:   &Schema{Type: "string"},
			tag:      "example=100",
			expected: "100",
		},
		{
			name:     "integer example becomes number",
			schema:   &Schema{Type: "integer", Format: "int64"},
			tag:      "example=1704240000",
			expected: int64(1704240000),
		},
		{
			name:     "number example becomes float",
			schema:   &Schema{Type: "number", Format: "double"},
			tag:      "example=12.34",
			expected: 12.34,
		},
		{
			name:     "boolean example becomes bool",
			schema:   &Schema{Type: "boolean"},
			tag:      "example=true",
			expected: true,
		},
		{
			name: "object example becomes object",
			schema: &Schema{
				Type: "object",
				Properties: map[string]*Schema{
					"name": {Type: "string"},
				},
			},
			tag: "example={\"name\":\"Alice\"}",
			expected: map[string]any{
				"name": "Alice",
			},
		},
		{
			name: "array example becomes array",
			schema: &Schema{
				Type:  "array",
				Items: &Schema{Type: "string"},
			},
			tag:      "example=[\"TWN\",\"USA\"]",
			expected: []any{"TWN", "USA"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			applyGoaiTag(tt.schema, tt.tag)

			assert.Equal(t, tt.expected, tt.schema.Example)
		})
	}
}

func TestApplyGoaiTagWrapsRefBeforeAddingSiblingFields(t *testing.T) {
	schema := &Schema{Ref: "#/components/schemas/Referenced"}

	applyGoaiTag(schema, "description=Referenced field;example=abc")

	assert.Empty(t, schema.Ref)
	require.Len(t, schema.AllOf, 1)
	assert.Equal(t, "#/components/schemas/Referenced", schema.AllOf[0].Ref)
	assert.Equal(t, "Referenced field", schema.Description)
	assert.Equal(t, "abc", schema.Example)
}

func TestApplyGoaiTagDoesNotWrapRefForNoOpOptions(t *testing.T) {
	schema := &Schema{Ref: "#/components/schemas/Referenced"}

	applyGoaiTag(schema, "nullable=false;deprecated=false;minLength=not-a-number")

	assert.Equal(t, "#/components/schemas/Referenced", schema.Ref)
	assert.Empty(t, schema.AllOf)
	assert.False(t, schema.Nullable)
	assert.False(t, schema.Deprecated)
	assert.Nil(t, schema.MinLength)
}

func TestSchemaBuilderUsesStringSchemaForEmbeddedTextMarshalerStruct(t *testing.T) {
	type TimeOfDay struct {
		time.Time
	}

	components := NewComponents()
	builder := newSchemaBuilder(components)

	ref := builder.build(reflect.TypeOf(TimeOfDay{}))

	require.NotNil(t, ref)
	assert.Equal(t, "#/components/schemas/goai.TimeOfDay", ref.Ref)
	schema := components.Schemas["goai.TimeOfDay"]
	require.NotNil(t, schema)
	assert.Equal(t, "string", schema.Type)
	assert.Empty(t, schema.Format)
}

func TestSchemaBuilderUsesStringSchemaForTextMarshalerStruct(t *testing.T) {
	components := NewComponents()
	builder := newSchemaBuilder(components)

	ref := builder.build(reflect.TypeOf(_TextMarshalerSchemaID{}))

	require.NotNil(t, ref)
	assert.Equal(t, "#/components/schemas/goai._TextMarshalerSchemaID", ref.Ref)
	schema := components.Schemas["goai._TextMarshalerSchemaID"]
	require.NotNil(t, schema)
	assert.Equal(t, "string", schema.Type)
}

func TestSchemaBuilderUsesValueSchemaForJSONValueWrapper(t *testing.T) {
	components := NewComponents()
	builder := newSchemaBuilder(components)

	schema := builder.build(reflect.TypeOf(_OptionalSchemaValue[string]{}))

	require.NotNil(t, schema)
	assert.Equal(t, "string", schema.Type)
	assert.True(t, schema.Nullable)
	assert.Empty(t, components.Schemas)
}

func TestSchemaBuilderUsesDefaultErrorResponseSchemaMetadata(t *testing.T) {
	components := NewComponents()
	builder := newSchemaBuilder(components)

	schema := builder.build(reflect.TypeOf(erresponse.DefaultErrorResponse{}))

	require.NotNil(t, schema)
	assert.Equal(t, "#/components/schemas/erresponse.DefaultErrorResponse", schema.Ref)

	errorSchema := components.Schemas["erresponse.DefaultErrorResponse"]
	require.NotNil(t, errorSchema)

	statusCode := errorSchema.Properties["status_code"]
	require.NotNil(t, statusCode)
	assert.Equal(t, "HTTP status code", statusCode.Description)
	assert.Equal(t, int64(401), statusCode.Example)

	errorName := errorSchema.Properties["error"]
	require.NotNil(t, errorName)
	assert.Equal(t, "Error code", errorName.Description)
	assert.Equal(t, "invalid_token", errorName.Example)

	errorDescription := errorSchema.Properties["error_description"]
	require.NotNil(t, errorDescription)
	assert.Equal(t, "Error description", errorDescription.Description)
	assert.Equal(t, "insufficient authentication", errorDescription.Example)

	data := errorSchema.Properties["data"]
	require.NotNil(t, data)
	assert.Equal(t, "Additional error data", data.Description)
}

func TestSchemaBuilderSkipsGoaiDashField(t *testing.T) {
	type GoaiSkipInner struct {
		Time  time.Time `json:"time"`
		Valid bool      `json:"valid"`
	}
	type GoaiSkipEmbedded struct {
		Secret string `json:"secret"`
	}
	type GoaiSkipOuter struct {
		ID               int           `json:"id"`
		Skipped          GoaiSkipInner `json:"skipped" goai:"-"`
		GoaiSkipEmbedded `goai:"-"`
	}

	components := NewComponents()
	builder := newSchemaBuilder(components)

	ref := builder.build(reflect.TypeOf(GoaiSkipOuter{}))
	require.NotNil(t, ref)
	require.Equal(t, "#/components/schemas/goai.GoaiSkipOuter", ref.Ref)

	schema := components.Schemas["goai.GoaiSkipOuter"]
	require.NotNil(t, schema)
	assert.Contains(t, schema.Properties, "id")
	assert.NotContains(t, schema.Properties, "skipped")
	assert.NotContains(t, schema.Required, "skipped")

	// A `goai:"-"` embedded field is skipped before flattening, so its
	// promoted fields never appear.
	assert.NotContains(t, schema.Properties, "secret")

	// Skipping happens before build(), so the field's type is never
	// registered as a component when nothing else references it.
	assert.NotContains(t, components.Schemas, "goai.GoaiSkipInner")
	assert.NotContains(t, components.Schemas, "goai.GoaiSkipEmbedded")
}

func TestSchemaBuildersSkipJSONDashEmbeddedField(t *testing.T) {
	type Secret struct {
		Token string `json:"token" goai:"description=Private token"`
	}
	type Visible struct {
		Public string `json:"public"`
	}
	type Payload struct {
		Secret `json:"-"`
		Visible
		ID string `json:"id"`
	}

	for _, kind := range []string{"reflection", "AST"} {
		t.Run(kind, func(t *testing.T) {
			var schemas map[string]*Schema
			var ref *Schema
			if kind == "reflection" {
				components := NewComponents()
				ref = newSchemaBuilder(components).build(reflect.TypeFor[Payload]())
				schemas = components.Schemas
			} else {
				builder := _ASTSchemaBuilderFromSource(t, "example.test/p", "package p\n"+
					"type Secret struct { Token string `json:\"token\" goai:\"description=Private token\"` }\n"+
					"type Visible struct { Public string `json:\"public\"` }\n"+
					"type Payload struct { Secret `json:\"-\"`; Visible; ID string `json:\"id\"` }\n")
				var ok bool
				ref, ok = builder._SchemaForTypeName("Payload")
				require.True(t, ok)
				schemas = builder._Components
			}

			require.NotNil(t, ref)
			payload := schemas[strings.TrimPrefix(ref.Ref, "#/components/schemas/")]
			require.NotNil(t, payload)
			assert.ElementsMatch(t, []string{"id", "public"}, payload.Required)
			require.Len(t, payload.Properties, 2)
			assert.Contains(t, payload.Properties, "id")
			assert.Contains(t, payload.Properties, "public")
			for name := range schemas {
				assert.NotEqual(t, "Secret", name[strings.LastIndex(name, ".")+1:])
			}
		})
	}
}

type EmbedTestNode struct {
	*EmbedTestPeer
	V string `json:"v"`
}

type EmbedTestPeer struct {
	*EmbedTestNode
	W string `json:"w"`
}

type EmbedCycleBase struct {
	ID   string           `json:"id"`
	Next *EmbedCycleChild `json:"next"`
}

type EmbedCycleChild struct {
	EmbedCycleBase
}

type EmbedCycleRoot struct {
	EmbedCycleBase
}

type EmbedGeneric[T any] struct {
	V T `json:"v"`
}

type EmbedGenericOuter struct {
	EmbedGeneric[int]
	Z string `json:"z"`
}

type EmbedGenericPointerOuter struct {
	*EmbedGeneric[int]
	Z string `json:"z"`
}

type EmbedGenericForward[T any] struct {
	EmbedGeneric[T]
}

type EmbedGenericNullableOuter struct {
	EmbedGeneric[*int]
	Z string `json:"z"`
}

type EmbedPair[A, B any] struct {
	First  A `json:"first"`
	Second B `json:"second"`
}

type EmbedPairOuter struct {
	EmbedPair[*int, string]
}

func TestSchemaBuildersPromoteEmbeddedFieldsLikeEncodingJSON(t *testing.T) {
	type Local struct {
		Name string `json:"name"`
	}
	type Numbered struct {
		ID int `json:"id"`
		N  int `json:"n"`
	}
	type Link struct {
		*Link
		V string `json:"v"`
	}
	type Imported struct {
		embedfixture.Base
		Z string `json:"z"`
	}
	type Pointer struct {
		*Local
		Z string `json:"z"`
	}
	type Tagged struct {
		Local `json:"local"`
		Z     string `json:"z"`
	}
	type ShadowFirst struct {
		ID string `json:"id,omitempty"`
		Numbered
	}
	type ShadowLast struct {
		Numbered
		ID string `json:"id,omitempty"`
	}
	type Chain struct {
		Link
	}
	type Stamped struct {
		At struct{ time.Time } `json:"at"`
	}
	type _Hidden struct {
		ID string `json:"id"`
	}
	type _Label string
	type Unexported struct {
		_Hidden
		Z string `json:"z"`
	}
	type UnexportedPointer struct {
		*_Hidden
		Z string `json:"z"`
	}
	type UnexportedTagged struct {
		_Hidden `json:"h"`
		Z       string `json:"z"`
	}
	type UnexportedTaggedPointer struct {
		*_Hidden `json:"h"`
		Z        string `json:"z"`
	}
	type UnexportedScalar struct {
		_Label
		Z string `json:"z"`
	}
	type UnexportedScalarTagged struct {
		_Label `json:"l"`
		Z      string `json:"z"`
	}
	type Deep struct {
		ID string `json:"id"`
	}
	type Mid struct {
		Deep
	}
	type _Mid struct {
		Deep
	}
	type Shallow struct {
		ID int `json:"id,omitempty"`
	}
	type ShallowThenDeep struct {
		Shallow
		Mid
	}
	type ShallowThenDeepPointer struct {
		Shallow
		*Mid
	}
	type ShallowThenUnexportedDeep struct {
		Shallow
		_Mid
	}
	type ShallowThenUnexportedDeepPointer struct {
		Shallow
		*_Mid
	}
	type ShallowThenImportedDeep struct {
		Shallow
		embedfixture.Nested
	}
	type ShallowThenImportedDeepPointer struct {
		Shallow
		*embedfixture.Nested
	}
	type DeepThenShallow struct {
		Mid
		Shallow
	}
	type ShallowPointerThenDeep struct {
		*Shallow
		Mid
	}
	type RequiredShallow struct {
		ID int `json:"id"`
	}
	type RequiredShallowThenDeep struct {
		RequiredShallow
		Mid
	}
	type RequiredShallowPointerThenDeep struct {
		*RequiredShallow
		Mid
	}
	type MidShallow struct {
		Shallow
	}
	type Top struct {
		Mid
	}
	type DepthTwoThenThree struct {
		MidShallow
		Top
	}

	source := "package p\n" +
		"import \"github.com/yetiz-org/gone/goai/internal/testfixtures/embedfixture\"\n" +
		"import \"time\"\n" +
		"type Local struct { Name string `json:\"name\"` }\n" +
		"type Numbered struct { ID int `json:\"id\"`; N int `json:\"n\"` }\n" +
		"type Link struct { *Link; V string `json:\"v\"` }\n" +
		"type Imported struct { embedfixture.Base; Z string `json:\"z\"` }\n" +
		"type Pointer struct { *Local; Z string `json:\"z\"` }\n" +
		"type Tagged struct { Local `json:\"local\"`; Z string `json:\"z\"` }\n" +
		"type ShadowFirst struct { ID string `json:\"id,omitempty\"`; Numbered }\n" +
		"type ShadowLast struct { Numbered; ID string `json:\"id,omitempty\"` }\n" +
		"type Chain struct { Link }\n" +
		"type EmbedTestNode struct { *EmbedTestPeer; V string `json:\"v\"` }\n" +
		"type EmbedTestPeer struct { *EmbedTestNode; W string `json:\"w\"` }\n" +
		"type Stamped struct { At struct{ time.Time } `json:\"at\"` }\n" +
		"type _Hidden struct { ID string `json:\"id\"` }\n" +
		"type _Label string\n" +
		"type Unexported struct { _Hidden; Z string `json:\"z\"` }\n" +
		"type UnexportedPointer struct { *_Hidden; Z string `json:\"z\"` }\n" +
		"type UnexportedTagged struct { _Hidden `json:\"h\"`; Z string `json:\"z\"` }\n" +
		"type UnexportedTaggedPointer struct { *_Hidden `json:\"h\"`; Z string `json:\"z\"` }\n" +
		"type UnexportedScalar struct { _Label; Z string `json:\"z\"` }\n" +
		"type UnexportedScalarTagged struct { _Label `json:\"l\"`; Z string `json:\"z\"` }\n" +
		"type Deep struct { ID string `json:\"id\"` }\n" +
		"type Mid struct { Deep }\n" +
		"type _Mid struct { Deep }\n" +
		"type Shallow struct { ID int `json:\"id,omitempty\"` }\n" +
		"type ShallowThenDeep struct { Shallow; Mid }\n" +
		"type ShallowThenDeepPointer struct { Shallow; *Mid }\n" +
		"type ShallowThenUnexportedDeep struct { Shallow; _Mid }\n" +
		"type ShallowThenUnexportedDeepPointer struct { Shallow; *_Mid }\n" +
		"type ShallowThenImportedDeep struct { Shallow; embedfixture.Nested }\n" +
		"type ShallowThenImportedDeepPointer struct { Shallow; *embedfixture.Nested }\n" +
		"type DeepThenShallow struct { Mid; Shallow }\n" +
		"type ShallowPointerThenDeep struct { *Shallow; Mid }\n" +
		"type RequiredShallow struct { ID int `json:\"id\"` }\n" +
		"type RequiredShallowThenDeep struct { RequiredShallow; Mid }\n" +
		"type RequiredShallowPointerThenDeep struct { *RequiredShallow; Mid }\n" +
		"type MidShallow struct { Shallow }\n" +
		"type Top struct { Mid }\n" +
		"type DepthTwoThenThree struct { MidShallow; Top }\n" +
		"type EmbedGeneric[T any] struct { V T `json:\"v\"` }\n" +
		"type EmbedGenericOuter struct { EmbedGeneric[int]; Z string `json:\"z\"` }\n" +
		"type EmbedGenericPointerOuter struct { *EmbedGeneric[int]; Z string `json:\"z\"` }\n" +
		"type EmbedGenericNullableOuter struct { EmbedGeneric[*int]; Z string `json:\"z\"` }\n" +
		"type EmbedPair[A, B any] struct { First A `json:\"first\"`; Second B `json:\"second\"` }\n" +
		"type EmbedPairOuter struct { EmbedPair[*int, string] }\n"

	for _, tc := range []struct {
		_Name       string
		_Typ        reflect.Type
		_Types      map[string]string
		_Required   []string
		_Components []string
	}{
		{_Name: "Imported", _Typ: reflect.TypeFor[Imported](), _Types: map[string]string{"id": "string", "z": "string"}, _Required: []string{"id", "z"}, _Components: []string{"Imported"}},
		{_Name: "Pointer", _Typ: reflect.TypeFor[Pointer](), _Types: map[string]string{"name": "string", "z": "string"}, _Required: []string{"z"}, _Components: []string{"Pointer"}},
		{_Name: "Tagged", _Typ: reflect.TypeFor[Tagged](), _Types: map[string]string{"local": "", "z": "string"}, _Required: []string{"local", "z"}, _Components: []string{"Local", "Tagged"}},
		{_Name: "ShadowFirst", _Typ: reflect.TypeFor[ShadowFirst](), _Types: map[string]string{"id": "string", "n": "integer"}, _Required: []string{"n"}, _Components: []string{"ShadowFirst"}},
		{_Name: "ShadowLast", _Typ: reflect.TypeFor[ShadowLast](), _Types: map[string]string{"id": "string", "n": "integer"}, _Required: []string{"n"}, _Components: []string{"ShadowLast"}},
		{_Name: "Link", _Typ: reflect.TypeFor[Link](), _Types: map[string]string{"v": "string"}, _Required: []string{"v"}, _Components: []string{"Link"}},
		{_Name: "Chain", _Typ: reflect.TypeFor[Chain](), _Types: map[string]string{"v": "string"}, _Required: []string{"v"}, _Components: []string{"Chain"}},
		{_Name: "EmbedTestNode", _Typ: reflect.TypeFor[EmbedTestNode](), _Types: map[string]string{"v": "string", "w": "string"}, _Required: []string{"v"}, _Components: []string{"EmbedTestNode"}},
		{_Name: "Stamped", _Typ: reflect.TypeFor[Stamped](), _Types: map[string]string{"at": "string"}, _Required: []string{"at"}, _Components: []string{"Stamped"}},
		{_Name: "Unexported", _Typ: reflect.TypeFor[Unexported](), _Types: map[string]string{"id": "string", "z": "string"}, _Required: []string{"id", "z"}, _Components: []string{"Unexported"}},
		{_Name: "UnexportedPointer", _Typ: reflect.TypeFor[UnexportedPointer](), _Types: map[string]string{"id": "string", "z": "string"}, _Required: []string{"z"}, _Components: []string{"UnexportedPointer"}},
		{_Name: "UnexportedTagged", _Typ: reflect.TypeFor[UnexportedTagged](), _Types: map[string]string{"h": "", "z": "string"}, _Required: []string{"h", "z"}, _Components: []string{"_Hidden", "UnexportedTagged"}},
		{_Name: "UnexportedTaggedPointer", _Typ: reflect.TypeFor[UnexportedTaggedPointer](), _Types: map[string]string{"h": "", "z": "string"}, _Required: []string{"z"}, _Components: []string{"_Hidden", "UnexportedTaggedPointer"}},
		{_Name: "UnexportedScalar", _Typ: reflect.TypeFor[UnexportedScalar](), _Types: map[string]string{"z": "string"}, _Required: []string{"z"}, _Components: []string{"UnexportedScalar"}},
		{_Name: "UnexportedScalarTagged", _Typ: reflect.TypeFor[UnexportedScalarTagged](), _Types: map[string]string{"z": "string"}, _Required: []string{"z"}, _Components: []string{"UnexportedScalarTagged"}},
		{_Name: "ShallowThenDeep", _Typ: reflect.TypeFor[ShallowThenDeep](), _Types: map[string]string{"id": "integer"}, _Components: []string{"ShallowThenDeep"}},
		{_Name: "ShallowThenDeepPointer", _Typ: reflect.TypeFor[ShallowThenDeepPointer](), _Types: map[string]string{"id": "integer"}, _Components: []string{"ShallowThenDeepPointer"}},
		{_Name: "ShallowThenUnexportedDeep", _Typ: reflect.TypeFor[ShallowThenUnexportedDeep](), _Types: map[string]string{"id": "integer"}, _Components: []string{"ShallowThenUnexportedDeep"}},
		{_Name: "ShallowThenUnexportedDeepPointer", _Typ: reflect.TypeFor[ShallowThenUnexportedDeepPointer](), _Types: map[string]string{"id": "integer"}, _Components: []string{"ShallowThenUnexportedDeepPointer"}},
		{_Name: "ShallowThenImportedDeep", _Typ: reflect.TypeFor[ShallowThenImportedDeep](), _Types: map[string]string{"id": "integer"}, _Components: []string{"ShallowThenImportedDeep"}},
		{_Name: "ShallowThenImportedDeepPointer", _Typ: reflect.TypeFor[ShallowThenImportedDeepPointer](), _Types: map[string]string{"id": "integer"}, _Components: []string{"ShallowThenImportedDeepPointer"}},
		{_Name: "DeepThenShallow", _Typ: reflect.TypeFor[DeepThenShallow](), _Types: map[string]string{"id": "integer"}, _Components: []string{"DeepThenShallow"}},
		{_Name: "ShallowPointerThenDeep", _Typ: reflect.TypeFor[ShallowPointerThenDeep](), _Types: map[string]string{"id": "integer"}, _Components: []string{"ShallowPointerThenDeep"}},
		{_Name: "RequiredShallowThenDeep", _Typ: reflect.TypeFor[RequiredShallowThenDeep](), _Types: map[string]string{"id": "integer"}, _Required: []string{"id"}, _Components: []string{"RequiredShallowThenDeep"}},
		{_Name: "RequiredShallowPointerThenDeep", _Typ: reflect.TypeFor[RequiredShallowPointerThenDeep](), _Types: map[string]string{"id": "integer"}, _Components: []string{"RequiredShallowPointerThenDeep"}},
		{_Name: "DepthTwoThenThree", _Typ: reflect.TypeFor[DepthTwoThenThree](), _Types: map[string]string{"id": "integer"}, _Components: []string{"DepthTwoThenThree"}},
		{_Name: "EmbedGenericOuter", _Typ: reflect.TypeFor[EmbedGenericOuter](), _Types: map[string]string{"v": "integer", "z": "string"}, _Required: []string{"v", "z"}, _Components: []string{"EmbedGenericOuter"}},
		{_Name: "EmbedGenericPointerOuter", _Typ: reflect.TypeFor[EmbedGenericPointerOuter](), _Types: map[string]string{"v": "integer", "z": "string"}, _Required: []string{"z"}, _Components: []string{"EmbedGenericPointerOuter"}},
		{_Name: "EmbedGenericNullableOuter", _Typ: reflect.TypeFor[EmbedGenericNullableOuter](), _Types: map[string]string{"v": "integer", "z": "string"}, _Required: []string{"z"}, _Components: []string{"EmbedGenericNullableOuter"}},
		{_Name: "EmbedPairOuter", _Typ: reflect.TypeFor[EmbedPairOuter](), _Types: map[string]string{"first": "integer", "second": "string"}, _Required: []string{"second"}, _Components: []string{"EmbedPairOuter"}},
	} {
		for _, kind := range []string{"reflection", "AST"} {
			t.Run(tc._Name+"/"+kind, func(t *testing.T) {
				var schemas map[string]*Schema
				var ref *Schema
				if kind == "reflection" {
					components := NewComponents()
					ref = newSchemaBuilder(components).build(tc._Typ)
					schemas = components.Schemas
				} else {
					builder := _ASTSchemaBuilderFromSource(t, "example.test/p", source)
					var ok bool
					ref, ok = builder._SchemaForTypeName(tc._Name)
					require.True(t, ok)
					schemas = builder._Components
				}

				require.NotNil(t, ref)
				schema := schemas[strings.TrimPrefix(ref.Ref, "#/components/schemas/")]
				require.NotNil(t, schema)
				require.Len(t, schema.Properties, len(tc._Types))
				for name, typ := range tc._Types {
					require.Contains(t, schema.Properties, name)
					assert.Equal(t, typ, schema.Properties[name].Type, name)
				}

				assert.ElementsMatch(t, tc._Required, schema.Required)
				var names []string
				for name := range schemas {
					names = append(names, name[strings.LastIndex(name, ".")+1:])
				}

				assert.ElementsMatch(t, tc._Components, names)
			})
		}
	}
}

func TestSchemaBuildersUnsignedConstraintBounds(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value string
		want  *uint64
	}{
		{name: "absent", value: "", want: nil},
		{name: "zero", value: "0", want: new(uint64(0))},
		{name: "maximum", value: "18446744073709551615", want: new(^uint64(0))},
		{name: "overflow", value: "18446744073709551616", want: nil},
		{name: "long overflow", value: "184467440737095516160000000000000000000000", want: nil},
		{name: "syntax", value: "1x", want: nil},
		{name: "sign", value: "+1", want: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lengthTag := `json:"text" goai:"minLength=` + tc.value + `;maxLength=` + tc.value + `"`
			itemsTag := `json:"items" goai:"minItems=` + tc.value + `;maxItems=` + tc.value + `"`
			propertiesTag := `json:"object" goai:"minProperties=` + tc.value + `;maxProperties=` + tc.value + `"`
			for _, kind := range []string{"reflection", "AST"} {
				t.Run(kind, func(t *testing.T) {
					var payload *Schema
					if kind == "reflection" {
						typ := reflect.StructOf([]reflect.StructField{
							{Name: "Text", Type: reflect.TypeFor[string](), Tag: reflect.StructTag(lengthTag)},
							{Name: "Items", Type: reflect.TypeFor[[]string](), Tag: reflect.StructTag(itemsTag)},
							{Name: "Object", Type: reflect.TypeFor[map[string]string](), Tag: reflect.StructTag(propertiesTag)},
						})
						payload = newSchemaBuilder(NewComponents()).build(typ)
					} else {
						builder := _ASTSchemaBuilderFromSource(t, "example.test/p", "package p\ntype Payload struct { Text string `"+lengthTag+"`; Items []string `"+itemsTag+"`; Object map[string]string `"+propertiesTag+"` }")
						ref, ok := builder._SchemaForTypeName("Payload")
						require.True(t, ok)
						payload = builder._Components[strings.TrimPrefix(ref.Ref, "#/components/schemas/")]
					}

					require.NotNil(t, payload)
					text := payload.Properties["text"]
					items := payload.Properties["items"]
					object := payload.Properties["object"]
					require.NotNil(t, text)
					require.NotNil(t, items)
					require.NotNil(t, object)
					for _, got := range []*uint64{text.MinLength, text.MaxLength, items.MinItems, items.MaxItems, object.MinProperties, object.MaxProperties} {
						assert.Equal(t, tc.want, got)
					}
				})
			}
		})
	}
}

func TestSchemaBuildersLaterDuplicateDirectFieldDecidesRequired(t *testing.T) {
	requiredTag, optionalTag := `json:"x"`, `json:"x,omitempty"`
	for _, tc := range []struct {
		_Name     string
		_First    reflect.StructField
		_Second   reflect.StructField
		_Typ      string
		_Required []string
	}{
		{_Name: "RequiredThenOptional", _First: reflect.StructField{Name: "Required", Type: reflect.TypeFor[string](), Tag: reflect.StructTag(requiredTag)}, _Second: reflect.StructField{Name: "Optional", Type: reflect.TypeFor[int](), Tag: reflect.StructTag(optionalTag)}, _Typ: "integer"},
		{_Name: "OptionalThenRequired", _First: reflect.StructField{Name: "Optional", Type: reflect.TypeFor[int](), Tag: reflect.StructTag(optionalTag)}, _Second: reflect.StructField{Name: "Required", Type: reflect.TypeFor[string](), Tag: reflect.StructTag(requiredTag)}, _Typ: "string", _Required: []string{"x"}},
	} {
		for _, kind := range []string{"reflection", "AST"} {
			t.Run(tc._Name+"/"+kind, func(t *testing.T) {
				var payload *Schema
				if kind == "reflection" {
					payload = newSchemaBuilder(NewComponents()).build(reflect.StructOf([]reflect.StructField{tc._First, tc._Second}))
				} else {
					field := func(f reflect.StructField) string { return f.Name + " " + f.Type.Name() + " `" + string(f.Tag) + "`" }
					builder := _ASTSchemaBuilderFromSource(t, "example.test/p", "package p\ntype Payload struct { "+field(tc._First)+"; "+field(tc._Second)+" }\n")
					ref, ok := builder._SchemaForTypeName("Payload")
					require.True(t, ok)
					payload = builder._Components[strings.TrimPrefix(ref.Ref, "#/components/schemas/")]
				}

				require.NotNil(t, payload)
				require.Len(t, payload.Properties, 1)
				assert.Equal(t, tc._Typ, payload.Properties["x"].Type)
				assert.ElementsMatch(t, tc._Required, payload.Required)
			})
		}
	}
}

func TestSchemaBuildersPromoteEmbeddedStructReachedAgainThroughRegularField(t *testing.T) {
	source := "package p\n" +
		"type EmbedCycleBase struct { ID string `json:\"id\"`; Next *EmbedCycleChild `json:\"next\"` }\n" +
		"type EmbedCycleChild struct { EmbedCycleBase }\n" +
		"type EmbedCycleRoot struct { EmbedCycleBase }\n"
	types := map[string]reflect.Type{"EmbedCycleChild": reflect.TypeFor[EmbedCycleChild](), "EmbedCycleRoot": reflect.TypeFor[EmbedCycleRoot]()}
	for _, order := range [][]string{{"EmbedCycleChild", "EmbedCycleRoot"}, {"EmbedCycleRoot", "EmbedCycleChild"}} {
		for _, kind := range []string{"reflection", "AST"} {
			t.Run(order[0]+"First/"+kind, func(t *testing.T) {
				refs := map[string]string{}
				var schemas map[string]*Schema
				if kind == "reflection" {
					components := NewComponents()
					builder := newSchemaBuilder(components)
					for _, name := range order {
						refs[name] = builder.build(types[name]).Ref
					}

					schemas = components.Schemas
				} else {
					builder := _ASTSchemaBuilderFromSource(t, "example.test/p", source)
					for _, name := range order {
						ref, ok := builder._SchemaForTypeName(name)
						require.True(t, ok)
						refs[name] = ref.Ref
					}

					schemas = builder._Components
				}

				for _, name := range order {
					schema := schemas[strings.TrimPrefix(refs[name], "#/components/schemas/")]
					require.NotNil(t, schema, name)
					require.Len(t, schema.Properties, 2, name)
					assert.Equal(t, "string", schema.Properties["id"].Type, name)
					require.Len(t, schema.Properties["next"].AllOf, 1, name)
					assert.Equal(t, refs["EmbedCycleChild"], schema.Properties["next"].AllOf[0].Ref, name)
					assert.Equal(t, []string{"id"}, schema.Required, name)
				}
			})
		}
	}
}

func TestSchemaBuildersBindGenericTypeArguments(t *testing.T) {
	source := "package p\n" +
		"type EmbedGeneric[T any] struct { V T `json:\"v\"` }\n" +
		"type EmbedGenericForward[T any] struct { EmbedGeneric[T] }\n"
	for _, tc := range []struct {
		_Name     string
		_Typ      reflect.Type
		_Required []string
	}{
		{_Name: "EmbedGenericForward[int]", _Typ: reflect.TypeFor[EmbedGenericForward[int]](), _Required: []string{"v"}},
		{_Name: "EmbedGenericForward[*int]", _Typ: reflect.TypeFor[EmbedGenericForward[*int]]()},
		{_Name: "EmbedGeneric[*int]", _Typ: reflect.TypeFor[EmbedGeneric[*int]]()},
	} {
		for _, kind := range []string{"reflection", "AST"} {
			t.Run(tc._Name+"/"+kind, func(t *testing.T) {
				var schemas map[string]*Schema
				var ref *Schema
				if kind == "reflection" {
					components := NewComponents()
					ref = newSchemaBuilder(components).build(tc._Typ)
					schemas = components.Schemas
				} else {
					builder := _ASTSchemaBuilderFromSource(t, "example.test/p", source)
					var ok bool
					ref, ok = builder._SchemaForTypeName(tc._Name)
					require.True(t, ok)
					schemas = builder._Components
				}

				require.NotNil(t, ref)
				schema := schemas[strings.TrimPrefix(ref.Ref, "#/components/schemas/")]
				require.NotNil(t, schema)
				require.Len(t, schema.Properties, 1)
				assert.Equal(t, "integer", schema.Properties["v"].Type)
				assert.ElementsMatch(t, tc._Required, schema.Required)
				assert.Len(t, schemas, 1)
			})
		}
	}
}

func TestSchemaBuilderGenericComponentNamesAreValidKeys(t *testing.T) {
	validKey := regexp.MustCompile(`^[a-zA-Z0-9.\-_]+$`)
	components := NewComponents()
	b := newSchemaBuilder(components)
	first := b.build(reflect.TypeFor[page.Page[firstmodels.User]]())
	second := b.build(reflect.TypeFor[page.Page[*secondmodels.User]]())

	require.NotEqual(t, first.Ref, second.Ref)
	for _, ref := range []string{first.Ref, second.Ref} {
		name := strings.TrimPrefix(ref, "#/components/schemas/")
		assert.Regexp(t, validKey, name)
		require.NotNil(t, components.Schemas[name], ref)
	}

	for name := range components.Schemas {
		assert.Regexp(t, validKey, name)
	}

	sliceOfPointers := b.build(reflect.TypeFor[page.Page[[]*firstmodels.User]]())
	pointerToSlice := b.build(reflect.TypeFor[page.Page[*[]firstmodels.User]]())
	assert.NotEqual(t, sliceOfPointers.Ref, pointerToSlice.Ref)

	// Array lengths do not reach the schema, so instantiations differing only by length share a short key and the
	// second falls back to the full key.
	threeInts := b.build(reflect.TypeFor[page.Page[[3]int]]())
	fourInts := b.build(reflect.TypeFor[page.Page[[4]int]]())
	assert.NotEqual(t, threeInts.Ref, fourInts.Ref)
	assert.NotNil(t, components.Schemas[strings.TrimPrefix(fourInts.Ref, "#/components/schemas/")])

	ast := _DocstringPackageASTBuilderFromSource(t, `package goai

import (
	models "github.com/yetiz-org/gone/goai/internal/testfixtures/collision/first/models"
	page "github.com/yetiz-org/gone/goai/internal/testfixtures/generic/page"
)
`)
	astRef, ok := ast._SchemaForTypeName("page.Page[models.User]")
	require.True(t, ok)
	const typeName = "Page.github.com.yetiz-org.gone.goai.internal.testfixtures.collision.first.models.User"
	assert.True(t, strings.HasSuffix(astRef.Ref, "."+typeName), astRef.Ref)
	assert.Equal(t, "#/components/schemas/page."+typeName, first.Ref)
}

type _Α int
type _Β string
type _Γ bool

type _CollisionBox[T any] struct {
	Value T `json:"value"`
}

func TestSchemaBuildersKeepGenericInstancesWhoseNamesSanitizeAlike(t *testing.T) {
	const source = "package p\ntype _Α int\ntype _Β string\ntype _Γ bool\ntype _CollisionBox[T any] struct { Value T `json:\"value\"` }\n"
	want := map[string]string{"_Α": "integer", "_Β": "string", "_Γ": "boolean"}
	reflected := map[string]reflect.Type{
		"_Α": reflect.TypeFor[_CollisionBox[_Α]](),
		"_Β": reflect.TypeFor[_CollisionBox[_Β]](),
		"_Γ": reflect.TypeFor[_CollisionBox[_Γ]](),
	}

	build := func(t *testing.T, kind string, order []string) (keys map[string]string) {
		keys = map[string]string{}
		var schemas map[string]*Schema
		refs := map[string]*Schema{}
		if kind == "reflection" {
			components := NewComponents()
			b := newSchemaBuilder(components)
			for _, arg := range order {
				refs[arg] = b.build(reflected[arg])
			}
			schemas = components.Schemas
		} else {
			builder := _ASTSchemaBuilderFromSource(t, "example.test/p", source)
			for _, arg := range order {
				ref, ok := builder._SchemaForTypeName("_CollisionBox[" + arg + "]")
				require.True(t, ok)
				refs[arg] = ref
			}
			schemas = builder._Components
		}

		for arg, ref := range refs {
			key := strings.TrimPrefix(ref.Ref, "#/components/schemas/")
			require.NotNil(t, schemas[key], "%s %s", kind, arg)
			assert.Equal(t, want[arg], schemas[key].Properties["value"].Type, "%s %s", kind, arg)
			keys[arg] = key
		}

		return keys
	}

	for _, kind := range []string{"reflection", "AST"} {
		t.Run(kind, func(t *testing.T) {
			first := build(t, kind, []string{"_Α", "_Β", "_Γ"})
			assert.Len(t, slices.Compact(slices.Sorted(maps.Values(first))), 3)
			assert.Equal(t, first, build(t, kind, []string{"_Α", "_Β", "_Γ"}), "repeated builds keep their keys")
			build(t, kind, []string{"_Γ", "_Β", "_Α"})
		})
	}

	t.Run("anonymous struct arguments", func(t *testing.T) {
		components := NewComponents()
		b := newSchemaBuilder(components)
		for _, typ := range []reflect.Type{
			reflect.TypeFor[_CollisionBox[struct{ É int }]](),
			reflect.TypeFor[_CollisionBox[struct{ È int }]](),
			reflect.TypeFor[_CollisionBox[struct{ Ê int }]](),
		} {
			ref := b.build(typ)
			box := components.Schemas[strings.TrimPrefix(ref.Ref, "#/components/schemas/")]
			require.NotNil(t, box)
			field := typ.Field(0).Type.Field(0).Name
			assert.Contains(t, box.Properties["value"].Properties, field, typ.String())
		}
	})

	t.Run("ASCII struct tags", func(t *testing.T) {
		components := NewComponents()
		b := newSchemaBuilder(components)
		for name, typ := range map[string]reflect.Type{
			"a+b": reflect.TypeFor[_CollisionBox[struct {
				Field int `json:"a+b"`
			}]](),
			"a=b": reflect.TypeFor[_CollisionBox[struct {
				Field int `json:"a=b"`
			}]](),
			"a!b": reflect.TypeFor[_CollisionBox[struct {
				Field int `json:"a!b"`
			}]](),
		} {
			ref := b.build(typ)
			box := components.Schemas[strings.TrimPrefix(ref.Ref, "#/components/schemas/")]
			require.NotNil(t, box)
			assert.Contains(t, box.Properties["value"].Properties, name)
		}
	})
}

type _CollisionDocAlpha struct {
	ghttp.DefaultHTTPHandlerTask
}

// Get returns a box of _Α; its 400 box type is shared with _CollisionDocBeta.
//
// @goai.endpoint GET /alpha
// @goai.response 200 "Alpha." schemaType=_CollisionBox[_Α]
// @goai.response 400 "Shared." schemaType=_CollisionBox[_Γ]
func (h *_CollisionDocAlpha) Get(ctx channel.HandlerContext, req *ghttp.Request, resp *ghttp.Response, params map[string]any) (errResp ghttp.ErrorResponse) {
	return nil
}

type _CollisionDocBeta struct {
	ghttp.DefaultHTTPHandlerTask
}

// Get returns a box of _Β; its 400 box type is shared with _CollisionDocAlpha.
//
// @goai.endpoint GET /beta
// @goai.response 200 "Beta." schemaType=_CollisionBox[_Β]
// @goai.response 400 "Shared." schemaType=_CollisionBox[_Γ]
func (h *_CollisionDocBeta) Get(ctx channel.HandlerContext, req *ghttp.Request, resp *ghttp.Response, params map[string]any) (errResp ghttp.ErrorResponse) {
	return nil
}

type _Δ float64

type _CollisionDocDelta struct {
	ghttp.DefaultHTTPHandlerTask
}

// Get returns a box of _Δ, a third type whose box name sanitizes like the others.
//
// @goai.endpoint GET /delta
// @goai.response 200 "Delta." schemaType=_CollisionBox[_Δ]
func (h *_CollisionDocDelta) Get(ctx channel.HandlerContext, req *ghttp.Request, resp *ghttp.Response, params map[string]any) (errResp ghttp.ErrorResponse) {
	return nil
}

func TestBuildKeepsDocstringSchemasOfDifferentMethodsApart(t *testing.T) {
	alpha := OperationCandidate{Path: "/alpha", Method: "GET", Handler: &_CollisionDocAlpha{}, HandlerMethod: "Get"}
	beta := OperationCandidate{Path: "/beta", Method: "GET", Handler: &_CollisionDocBeta{}, HandlerMethod: "Get"}
	delta := OperationCandidate{Path: "/delta", Method: "GET", Handler: &_CollisionDocDelta{}, HandlerMethod: "Get"}
	for _, candidates := range [][]OperationCandidate{{alpha, beta, delta}, {delta, beta, alpha}} {
		doc := Build(candidates, nil, BuildOptions{OperationDocExtractor: DefaultOperationDocExtractor()})
		_, err := EmitYAML(doc)
		require.NoError(t, err)

		valueType := func(path, status string) (ref string, typ string) {
			ref = doc.Paths[path].Get.Responses[status].Content["application/json"].Schema.Ref
			box := doc.Components.Schemas[strings.TrimPrefix(ref, "#/components/schemas/")]
			require.NotNil(t, box, ref)

			return ref, box.Properties["value"].Type
		}

		_, alphaType := valueType("/alpha", "200")
		_, betaType := valueType("/beta", "200")
		_, deltaType := valueType("/delta", "200")
		alphaShared, sharedType := valueType("/alpha", "400")
		betaShared, _ := valueType("/beta", "400")
		assert.Equal(t, "integer", alphaType, candidates[0].Path)
		assert.Equal(t, "string", betaType, candidates[0].Path)
		assert.Equal(t, "boolean", sharedType, candidates[0].Path)
		assert.Equal(t, "number", deltaType, candidates[0].Path)
		assert.Equal(t, alphaShared, betaShared, "one type used by both methods shares one component")
	}
}

// One type spelled through two import aliases keeps one identity, so the docs that spell it differently share its
// component instead of splitting it.
func TestSchemaExprIdentityIgnoresImportAliases(t *testing.T) {
	aliased, err := parser.ParseExpr("tm.Duration")
	require.NoError(t, err)
	plain, err := parser.ParseExpr("time.Duration")
	require.NoError(t, err)

	aliasedName, aliasedIdentity, _ := _SchemaExprComponentSuffix([]_ASTSchemaArg{{_Expr: aliased, _Imports: map[string]string{"tm": "time"}}}, nil, "")
	plainName, plainIdentity, _ := _SchemaExprComponentSuffix([]_ASTSchemaArg{{_Expr: plain, _Imports: map[string]string{"time": "time"}}}, nil, "")
	assert.Equal(t, plainName, aliasedName)
	assert.Equal(t, plainIdentity, aliasedIdentity, "one type spelled through two aliases must keep one identity")
}

func TestASTSchemaBuilderKeepsStructArgumentsWithDifferentTagsApart(t *testing.T) {
	const box = "package p\ntype Box[T any] struct{ Value T }\n"
	for _, tags := range [][2]string{{"a+b", "a=b"}, {"a=b", "a+b"}} {
		source := box + "type Outer struct{ A Box[struct{ Field int `json:\"" + tags[0] + "\"` }]; B Box[struct{ Field int `json:\"" + tags[1] + "\"` }] }\n"
		builder := _ASTSchemaBuilderFromSource(t, "example.test/p", source)
		ref, ok := builder._SchemaForTypeName("Outer")
		require.True(t, ok)
		outer := builder._Components[strings.TrimPrefix(ref.Ref, "#/components/schemas/")]
		require.NotNil(t, outer)
		for field, tag := range map[string]string{"A": tags[0], "B": tags[1]} {
			fieldBox := builder._Components[strings.TrimPrefix(outer.Properties[field].Ref, "#/components/schemas/")]
			require.NotNil(t, fieldBox, field)
			assert.Contains(t, fieldBox.Properties["Value"].Properties, tag, "%v field %s", tags, field)
		}
	}

	for _, order := range [][]string{{"a+b", "a=b", "a!b"}, {"a!b", "a=b", "a+b"}} {
		builder := _ASTSchemaBuilderFromSource(t, "example.test/p", box)
		for _, tag := range order {
			ref, ok := builder._SchemaForTypeName("Box[struct{ Field int `json:\"" + tag + "\"` }]")
			require.True(t, ok)
			fieldBox := builder._Components[strings.TrimPrefix(ref.Ref, "#/components/schemas/")]
			require.NotNil(t, fieldBox, tag)
			assert.Contains(t, fieldBox.Properties["Value"].Properties, tag, "%v", order)
		}
	}
}
