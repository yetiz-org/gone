package goai

import (
	"crypto/sha256"
	"encoding"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// SchemaNameProvider lets a struct type choose its OpenAPI component schema
// name when goai builds schemas from reflection.
//
// GOAISchemaName must be deterministic. goai may call it during metadata
// preparation and then reuse the returned name while assembling documents;
// it must not be invoked inside parallel profile workers. Do not mutate
// provider state or shared example values during generation.
type SchemaNameProvider interface {
	GOAISchemaName() string
}

// schemaBuilder converts Go reflect types into OpenAPI schemas while
// deduplicating named struct types into the shared Components.Schemas map.
type schemaBuilder struct {
	components *Components
	visiting   map[reflect.Type]string // type → component name; tracks recursion
	typeOfName map[string]reflect.Type
	// pkgOfName tracks "<canonical component key> → <full pkg path>" so we
	// can detect collisions between same-typename structs that live in
	// different packages but share the same last package segment (e.g.
	// foo/admin.User vs bar/admin.User both want "admin.User"). On
	// collision we mangle the second occurrence using the full pkg path
	// to keep $ref pointers honest.
	pkgOfName map[string]string
	// resolvedSchemaNames caches SchemaNameProvider results keyed by Go
	// type. freezeSchemaNames makes assemble reuse those names without
	// calling GOAISchemaName again.
	resolvedSchemaNames map[reflect.Type]string
	freezeSchemaNames   bool
	// errs collects build problems, such as a registered enum without values, for the document being assembled.
	errs []error
	// enumValues memoizes registered enum values for one build; assembly starts from the values prepare resolved, so
	// parallel profile assemblies do not call the registered sources again.
	enumValues map[string][]any
	// _DocIdentityOfName maps a component name to the identity of the docstring schema stored under it, so a doc
	// schema of a different type with the same name gets its own name.
	_DocIdentityOfName map[string]string
	// _DocCheckedName maps a reflected type whose name a docstring schema held to the name it settled on after the
	// two shapes were compared: the shared name, or its own.
	_DocCheckedName map[reflect.Type]string
	// _BuiltNames lists, in order, the components buildStruct stored, so a caller finds those one build added.
	_BuiltNames []string
}

// newSchemaBuilder returns a builder writing into the supplied components.
func newSchemaBuilder(components *Components) (builder *schemaBuilder) {
	if components == nil {
		components = NewComponents()
	}

	return &schemaBuilder{
		components:          components,
		visiting:            map[reflect.Type]string{},
		typeOfName:          map[string]reflect.Type{},
		pkgOfName:           map[string]string{},
		resolvedSchemaNames: map[reflect.Type]string{},
		enumValues:          map[string][]any{},
		_DocIdentityOfName:  map[string]string{},
		_DocCheckedName:     map[reflect.Type]string{},
	}
}

// build converts t into a Schema. Named struct types become $ref entries
// pointing into Components.Schemas; primitives, slices, maps and unnamed
// struct types are inlined.
func (b *schemaBuilder) build(t reflect.Type) *Schema {
	if t == nil {
		return nil
	}

	// Pointer is treated as nullable wrapper around the element type.
	if t.Kind() == reflect.Pointer {
		inner := b.build(t.Elem())
		if inner == nil {
			return nil
		}

		if inner.Ref != "" {
			// Cannot mark a $ref nullable directly in OpenAPI 3.0; wrap it.
			return &Schema{
				Nullable: true,
				AllOf:    []*Schema{inner},
			}
		}

		inner.Nullable = true

		return inner
	}

	// time.Time → string/date-time without recursing into struct fields.
	if t == reflect.TypeOf(time.Time{}) {
		return &Schema{Type: "string", Format: "date-time"}
	}

	switch t.Kind() {
	case reflect.Bool:
		return &Schema{Type: "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32:
		return b.registeredEnum(t, &Schema{Type: "integer", Format: "int32"})
	case reflect.Int64:
		return b.registeredEnum(t, &Schema{Type: "integer", Format: "int64"})
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32:
		return b.registeredEnum(t, &Schema{Type: "integer", Format: "int32"})
	case reflect.Uint64:
		return b.registeredEnum(t, &Schema{Type: "integer", Format: "int64"})
	case reflect.Float32:
		return &Schema{Type: "number", Format: "float"}
	case reflect.Float64:
		return &Schema{Type: "number", Format: "double"}
	case reflect.String:
		return b.registeredEnum(t, &Schema{Type: "string"})
	case reflect.Slice, reflect.Array:
		// []byte → base64-encoded string.
		if t.Elem().Kind() == reflect.Uint8 {
			return &Schema{Type: "string", Format: "byte"}
		}

		return &Schema{Type: "array", Items: b.build(t.Elem())}
	case reflect.Map:
		// OpenAPI maps are modelled as object with additionalProperties.
		valueSchema := b.build(t.Elem())

		return &Schema{Type: "object", AdditionalProperties: valueSchema}
	case reflect.Struct:
		if schema := b.jsonValueWrapperSchema(t); schema != nil {
			return schema
		}

		if schema := b.textMarshalerStructSchema(t); schema != nil {
			return schema
		}

		return b.buildStruct(t)
	case reflect.Interface:
		// Empty interface → free-form object.
		return &Schema{}
	default:
		return &Schema{}
	}
}

// registeredEnum fills schema, the scalar schema of t, with the enum registered for t and records a problem when the
// registered source yields no value.
func (b *schemaBuilder) registeredEnum(t reflect.Type, schema *Schema) (filled *Schema) {
	if err := _ApplyRegisteredEnum(schema, t.PkgPath(), t.Name(), b.enumValues); err != nil {
		b.errs = _AppendUniqueErrors(b.errs, err)
	}

	return schema
}

func (b *schemaBuilder) jsonValueWrapperSchema(t reflect.Type) *Schema {
	if !typeImplementsJSONUnmarshaler(t) {
		return nil
	}

	setField, ok := t.FieldByName("Set")
	if !ok || setField.Type.Kind() != reflect.Bool {
		return nil
	}

	valueField, ok := t.FieldByName("Value")
	if !ok {
		return nil
	}

	schema := b.build(valueField.Type)
	if schema == nil {
		return nil
	}

	if schema.Ref != "" {
		return &Schema{
			Nullable: true,
			AllOf:    []*Schema{schema},
		}
	}

	schema.Nullable = true

	return schema
}

func (b *schemaBuilder) textMarshalerStructSchema(t reflect.Type) *Schema {
	if t == reflect.TypeOf(time.Time{}) || !typeImplementsTextMarshaler(t) {
		return nil
	}

	name := b.componentName(t)
	if name == "" {
		return &Schema{Type: "string"}
	}

	if _, exists := b.components.Schemas[name]; !exists {
		b.components.Schemas[name] = &Schema{Type: "string"}
		b._BuiltNames = append(b._BuiltNames, name)
	} else if b._DocIdentityOfName[name] != "" && b._DocCheckedName[t] == "" {
		name = b._ShareOrSplitDocName(t, name, func() (text *Schema) { return &Schema{Type: "string"} })
	}

	return &Schema{Ref: "#/components/schemas/" + name}
}

// _EmbeddedValueSchema returns the schema of an embedded struct that encodes as one JSON value instead of promoting
// its fields, or nil. It registers no component for t, so a promoted struct leaves no orphan schema behind.
func (b *schemaBuilder) _EmbeddedValueSchema(t reflect.Type) (schema *Schema) {
	if t == reflect.TypeFor[time.Time]() {
		return &Schema{Type: "string", Format: "date-time"}
	}

	return b.jsonValueWrapperSchema(t)
}

// _StructSchemaWithDepths is structSchema that also returns the embedding depth of each promoted property, which an
// embedding struct needs to let the shallowest promoted field win. promoting holds the embedded struct types of this
// object's promotion chain only, so a self-embedding pointer stops while a regular field still builds its own object.
func (b *schemaBuilder) _StructSchemaWithDepths(t reflect.Type, promoting map[reflect.Type]bool) (schema *Schema, depths map[string]int) {
	props := map[string]*Schema{}
	var promoted []_PromotedStruct
	directRequired := map[string]bool{}
	var required []string
	var embeddedSchemas []*Schema

	for i := range t.NumField() {
		field := t.Field(i)
		embedded := field.Type
		if embedded.Kind() == reflect.Pointer {
			embedded = embedded.Elem()
		}

		// As in encoding/json, an embedded struct of an unexported type stays, since its fields may be exported.
		if !field.IsExported() && !(field.Anonymous && embedded.Kind() == reflect.Struct) {
			continue
		}

		// Exclude before flattening so hidden embedded fields stay private.
		jsonTag := field.Tag.Get("json")
		if field.Tag.Get("goai") == "-" || jsonTag == "-" {
			continue
		}

		// An untagged embedded struct or struct pointer promotes its fields, as in encoding/json.
		if tagName, _ := splitJSONTag(jsonTag, ""); field.Anonymous && tagName == "" && embedded.Kind() == reflect.Struct {
			if inner := b._EmbeddedValueSchema(embedded); inner != nil {
				embeddedSchemas = append(embeddedSchemas, inner)

				continue
			}

			// A type already being promoted only repeats shallower fields, which win anyway.
			if promoting[embedded] {
				continue
			}

			promoting[embedded] = true
			inner, innerDepths := b._StructSchemaWithDepths(embedded, promoting)
			delete(promoting, embedded)
			valueEmbed := embedded == field.Type
			promoted = append(promoted, _PromotedStruct{_Schema: inner, _Depths: innerDepths, _ValueEmbed: valueEmbed})
			if valueEmbed {
				required = append(required, inner.Required...)
			}

			continue
		}

		name, omitempty := splitJSONTag(jsonTag, field.Name)
		fieldSchema := b.build(field.Type)
		if fieldSchema == nil {
			continue
		}

		if desc := field.Tag.Get("goai"); desc != "" {
			applyGoaiTag(fieldSchema, desc)
		}

		// The later of two direct fields with the same JSON name replaces the earlier, so it alone decides required.
		props[name] = fieldSchema
		directRequired[name] = !omitempty && field.Type.Kind() != reflect.Pointer
		if directRequired[name] {
			required = append(required, name)
		}
	}

	required, depths = _PromoteEmbeddedFields(props, promoted, required, directRequired)
	if len(props) == 0 && len(required) == 0 && len(embeddedSchemas) == 1 {
		return embeddedSchemas[0], depths
	}

	return &Schema{Type: "object", Properties: props, Required: required}, depths
}

// _FullComponentName returns t's full component key. When a different type already holds that key, because
// sanitizing spells distinct generic instantiations alike, it appends a hash of t's identity. Names are assigned first
// come, so the keys are reproducible for a fixed input order.
func (b *schemaBuilder) _FullComponentName(t reflect.Type) (name string) {
	free := func(candidate string) (ok bool) {
		owner, claimed := b.typeOfName[candidate]

		return (!claimed || owner == t) && !b._NameHeldByOther(candidate, t.PkgPath()+"\x00"+t.Name())
	}

	name = fullSchemaComponentName(t)
	if free(name) {
		return name
	}

	// Types reflection cannot tell apart, such as same-named function-local types of one package, share the package
	// path and string the hash covers, so a numeric suffix keeps them apart; only their keys depend on build order.
	hashed := name + "." + _IdentityHash(t.PkgPath()+"\x00"+t.String())
	name = hashed
	for n := 2; !free(name); n++ {
		name = hashed + "." + strconv.Itoa(n)
	}

	return name
}

func typeImplementsTextMarshaler(t reflect.Type) bool {
	textMarshaler := reflect.TypeOf((*encoding.TextMarshaler)(nil)).Elem()

	return t.Implements(textMarshaler) || reflect.PointerTo(t).Implements(textMarshaler)
}

func typeImplementsJSONUnmarshaler(t reflect.Type) bool {
	jsonUnmarshaler := reflect.TypeOf((*json.Unmarshaler)(nil)).Elem()

	return t.Implements(jsonUnmarshaler) || reflect.PointerTo(t).Implements(jsonUnmarshaler)
}

// buildStruct registers (if not already) and returns either a $ref to a
// named component or an inline object schema for anonymous structs.
func (b *schemaBuilder) buildStruct(t reflect.Type) (schema *Schema) {
	name := b.componentName(t)

	if name != "" {
		// Recursion guard: a type being built refers to the name it is being built under.
		if building, recursing := b.visiting[t]; recursing {
			return &Schema{Ref: "#/components/schemas/" + building}
		}

		if existing, ok := b.components.Schemas[name]; ok && existing != nil {
			if b._DocIdentityOfName[name] != "" && b._DocCheckedName[t] == "" {
				name = b._ShareOrSplitDocName(t, name, func() (object *Schema) { return b.structSchema(t) })
			}

			return &Schema{Ref: "#/components/schemas/" + name}
		}

		b.visiting[t] = name
		schema = b.structSchema(t)
		b.components.Schemas[name] = schema
		b._BuiltNames = append(b._BuiltNames, name)
		delete(b.visiting, t)

		return &Schema{Ref: "#/components/schemas/" + name}
	}

	return b.structSchema(t)
}

// structSchema builds the actual object Schema for a struct type, walking
// exported fields and respecting `json` and `goai` struct tags.
func (b *schemaBuilder) structSchema(t reflect.Type) (schema *Schema) {
	schema, _ = b._StructSchemaWithDepths(t, map[reflect.Type]bool{})

	return schema
}

// _PromotedStruct is the schema of an untagged embedded struct whose properties its embedding struct promotes.
type _PromotedStruct struct {
	_Schema *Schema
	// _Depths holds the depth within _Schema of each property it promoted from its own embeds; a direct field of
	// _Schema is absent, meaning depth 0.
	_Depths map[string]int
	// _ValueEmbed is false for a pointer embed, whose fields are never required.
	_ValueEmbed bool
}

// _PromoteEmbeddedFields adds the properties promoted from embedded structs, in declaration order, to props, which
// holds the direct fields, and returns required without duplicates plus the depth of each promoted property. As in
// encoding/json, a direct field shadows promoted fields with the same JSON name and a shallower promoted field shadows
// a deeper one; the later declaration wins at equal depth. Only the shadowing field decides whether its name is
// required.
func _PromoteEmbeddedFields(props map[string]*Schema, promoted []_PromotedStruct, required []string, directRequired map[string]bool) (merged []string, depths map[string]int) {
	depths = map[string]int{}
	winners := map[string]_PromotedStruct{}
	for _, embed := range promoted {
		for name := range embed._Schema.Properties {
			depth := embed._Depths[name] + 1
			if _, direct := props[name]; direct {
				continue
			}

			if shallowest, seen := depths[name]; seen && shallowest < depth {
				continue
			}

			depths[name] = depth
			winners[name] = embed
		}
	}

	for _, name := range required {
		isRequired := directRequired[name]
		if winner, ok := winners[name]; ok {
			isRequired = winner._ValueEmbed && slices.Contains(winner._Schema.Required, name)
		}

		if isRequired && !slices.Contains(merged, name) {
			merged = append(merged, name)
		}
	}

	for name, winner := range winners {
		props[name] = winner._Schema.Properties[name]
	}

	return merged, depths
}

// componentName returns the canonical Components.Schemas key for a struct
// type, or empty for anonymous types. The default format is
// "<pkgPath last segment>.<TypeName>" because it produces compact, readable
// keys for the common case where each leaf package owns a distinct set of
// types. When a same-named type from a different package would collide
// with an already-recorded short key, the colliding type's full pkg path
// (with "/" replaced by ".") is used instead, so $ref pointers always
// resolve to the intended Go type.
//
// componentName is a method on schemaBuilder because collision tracking
// must be scoped to a single Build pass — using a package-level map would
// leak state across independent Build calls.
func (b *schemaBuilder) componentName(t reflect.Type) (name string) {
	if t.Name() == "" {
		return ""
	}

	if checked := b._DocCheckedName[t]; checked != "" {
		return checked
	}

	pkg := t.PkgPath()
	short := b.schemaComponentBaseName(t)
	if pkg == "" {
		return b.uniqueComponentName(short, t)
	}

	return b.uniqueComponentName(short, t)
}

func (b *schemaBuilder) uniqueComponentName(name string, t reflect.Type) (unique string) {
	if name == "" {
		return ""
	}

	pkg := t.PkgPath()
	if existing, seen := b.typeOfName[name]; seen {
		if existing == t {
			return name
		}

		full := b._FullComponentName(t)
		b.typeOfName[full] = t
		b.pkgOfName[full] = pkg

		return full
	}

	if existing, seen := b.pkgOfName[name]; seen && existing != pkg {
		full := b._FullComponentName(t)
		b.typeOfName[full] = t
		b.pkgOfName[full] = pkg

		return full
	}

	if _, exists := b.components.Schemas[name]; exists {
		existingPkg := b.pkgOfName[name]
		if existingPkg == "" || existingPkg != pkg || b._NameHeldByOther(name, t.PkgPath()+"\x00"+t.Name()) {
			full := b._FullComponentName(t)
			b.typeOfName[full] = t
			b.pkgOfName[full] = pkg

			return full
		}
	}

	b.typeOfName[name] = t
	b.pkgOfName[name] = pkg

	return name
}

func (b *schemaBuilder) schemaComponentBaseName(t reflect.Type) (name string) {
	if name := b.lookupSchemaName(t); name != "" {
		return name
	}

	if t.PkgPath() == "" {
		return _ComponentTypeName(t)
	}

	return _ComponentKey(shortPkgName(t.PkgPath())+"."+_ComponentTypeName(t), t.PkgPath()+"\x00"+t.Name())
}

func (b *schemaBuilder) lookupSchemaName(t reflect.Type) (name string) {
	if t == nil || t.Name() == "" {
		return ""
	}

	if b != nil && b.resolvedSchemaNames != nil {
		if name, ok := b.resolvedSchemaNames[t]; ok {
			return name
		}
	}

	if b != nil && b.freezeSchemaNames {
		return ""
	}

	name = schemaNameFromProvider(t)
	if b != nil && b.resolvedSchemaNames != nil {
		b.resolvedSchemaNames[t] = name
	}

	return name
}

// _NameHeldByOther reports whether a type other than the one with identity, reflected or documented, holds name.
// identity is spelled as the docstring parser records it, PkgPath()+"\x00"+Name() for a reflected type; equal
// identities name the same type, which shares the name.
func (b *schemaBuilder) _NameHeldByOther(name string, identity string) (held bool) {
	if holder := b.typeOfName[name]; holder != nil && holder.PkgPath()+"\x00"+holder.Name() != identity {
		return true
	}

	docIdentity := b._DocIdentityOfName[name]

	return docIdentity != "" && docIdentity != identity
}

// _ShareOrSplitDocName decides, for t, whose name a docstring schema of an equal identity holds, whether the two are
// one type: equal identities across the two paths do not prove it, because a function-local type spells like a
// top-level type of its package. Every path that hands a reflected type a component goes through it. It builds t's
// schema with build under a placeholder name, so a recursive reference does not yet commit to a name, and shares name
// when the shapes match; otherwise t gets a distinct name. Either way the placeholder references in t's schema and in
// every component built meanwhile are rewritten to the result.
func (b *schemaBuilder) _ShareOrSplitDocName(t reflect.Type, name string, build func() (schema *Schema)) (settled string) {
	built := len(b._BuiltNames)
	placeholder := "#/components/schemas/\x00" + name
	b.visiting[t] = strings.TrimPrefix(placeholder, "#/components/schemas/")
	schema := build()
	delete(b.visiting, t)

	comparer := &_ShapeComparer{_Right: b._SchemaOfRef, _Assumed: map[[2]string]bool{}}
	comparer._Left = func(ref string) (target *Schema) {
		if ref == placeholder {
			return schema
		}

		return b._SchemaOfRef(ref)
	}

	settled = name
	if !comparer._Same(schema, b.components.Schemas[name]) {
		if b.typeOfName[name] == t {
			delete(b.typeOfName, name)
		}

		settled = b._DistinctComponentName(fullSchemaComponentName(t), "reflect", t.PkgPath()+"\x00"+t.Name(), nil)
		b.typeOfName[settled] = t
		b.pkgOfName[settled] = t.PkgPath()
		b.components.Schemas[settled] = schema
	}

	refs := map[string]string{placeholder: "#/components/schemas/" + settled}
	_RewriteSchemaRef(schema, refs)
	for _, key := range b._BuiltNames[built:] {
		_RewriteSchemaRef(b.components.Schemas[key], refs)
	}

	if settled != name {
		b._BuiltNames = append(b._BuiltNames, settled)
	}

	b._DocCheckedName[t] = settled

	return settled
}

// _SchemaOfRef returns the component a ref names, or nil.
func (b *schemaBuilder) _SchemaOfRef(ref string) (schema *Schema) {
	name, found := strings.CutPrefix(ref, "#/components/schemas/")
	if !found {
		return nil
	}

	return b.components.Schemas[name]
}

// _DistinctComponentName returns full when no component, reflected type, or docstring schema holds it, then full plus
// the hash of source and identity, then that plus a numeric suffix, so a type that may not share a held name gets one
// of its own whichever path builds it. A candidate reuse accepts, one this type already settled on, is returned
// instead of a later free one: candidates are only ever taken, so the one it settled on still comes first.
func (b *schemaBuilder) _DistinctComponentName(full string, source string, identity string, reuse func(candidate string) (same bool)) (name string) {
	usable := func(candidate string) (ok bool) {
		_, exists := b.components.Schemas[candidate]
		if !exists && b.typeOfName[candidate] == nil && b._DocIdentityOfName[candidate] == "" {
			return true
		}

		return reuse != nil && reuse(candidate)
	}

	if usable(full) {
		return full
	}

	hashed := full + "." + _IdentityHash(source+"\x00"+identity)
	name = hashed
	for n := 2; !usable(name); n++ {
		name = hashed + "." + strconv.Itoa(n)
	}

	return name
}

func schemaNameFromProvider(t reflect.Type) string {
	if t == nil || t.Name() == "" {
		return ""
	}

	providerType := reflect.TypeOf((*SchemaNameProvider)(nil)).Elem()
	pointerType := reflect.PointerTo(t)
	if !pointerType.Implements(providerType) {
		return ""
	}

	provider := reflect.New(t).Interface().(SchemaNameProvider)

	return _SanitizeComponentName(strings.TrimSpace(provider.GOAISchemaName()))
}

func fullSchemaComponentName(t reflect.Type) (name string) {
	if t.PkgPath() == "" {
		return _ComponentTypeName(t)
	}

	return _ComponentKey(strings.ReplaceAll(t.PkgPath(), "/", ".")+"."+_ComponentTypeName(t), t.PkgPath()+"\x00"+t.Name())
}

// _ComponentTypeName spells a generic instantiation's name, which embeds its type arguments' import paths and
// brackets, the way the docstring parser names the same instantiation ("Page[[]*a/b.User]" becomes
// "Page.array.ptr.a.b.User"). When that spelling loses information, because sanitizing changed it or an array length
// was dropped, it appends a hash of the type's identity, so distinct types never share a key. A non-generic name
// stays unchanged unless sanitizing changes it; then it gets the same hash, of the package path and name, that the
// docstring parser appends, so both paths still share one component.
func _ComponentTypeName(t reflect.Type) (name string) {
	name = t.Name()
	if !strings.Contains(name, "[") {
		if sanitized := _SanitizeComponentName(name); sanitized != name {
			return sanitized + "." + _IdentityHash(t.PkgPath()+"\x00"+name)
		}

		return name
	}

	lengthDropped := false
	var out strings.Builder
	for i := 0; i < len(name); i++ {
		next := byte(0)
		if i+1 < len(name) {
			next = name[i+1]
		}

		switch c := name[i]; {
		case c == '[' && next == ']':
			out.WriteString("array.")
			i++
		case c == '[' && next >= '0' && next <= '9':
			out.WriteString("array.")
			i += strings.IndexByte(name[i:], ']')
			lengthDropped = true
		case c == '*':
			out.WriteString("ptr.")
		case c == '[' || c == '/' || c == ',':
			out.WriteByte('.')
		case c == ']':
			// A closing bracket followed by a type, as in a map key or array length, separates; one that ends
			// a type argument list does not.
			if next != 0 && next != ']' && next != ',' {
				out.WriteByte('.')
			}
		default:
			out.WriteByte(c)
		}
	}

	readable := out.String()
	name = _SanitizeComponentName(readable)
	if name != readable || lengthDropped || _HasLookalikeTypeArgument(t.Name()) {
		name += "." + _IdentityHash(t.PkgPath()+"\x00"+t.Name())
	}

	return name
}

// _HasLookalikeTypeArgument reports whether a reflected generic name has a package-qualified type argument that the
// docstring parser would also hash: one whose type or path segment is named like a lookalike word, or whose path has a
// dot in a segment after the first. A bare word such as map is a builtin, which reflect never qualifies.
func _HasLookalikeTypeArgument(name string) (lossy bool) {
	tokens := strings.FieldsFunc(name, func(r rune) (separator bool) { return strings.ContainsRune("[]*, ", r) })
	for _, token := range tokens {
		lastDot := strings.LastIndexByte(token, '.')
		if lastDot < 0 {
			continue
		}

		if _LookalikeWords[token[lastDot+1:]] || _LossyImportPath(token[:lastDot]) {
			return true
		}
	}

	return false
}

// _ComponentKey returns key, or, when sanitizing changes it, as a package directory with characters a component key
// cannot hold does, the sanitized key plus the hash of identity, the type's package path and name, so the key stays
// valid and unique. Both schema paths pass the same identity, so they share the key. A key whose type name already
// ends in that hash keeps one.
func _ComponentKey(key string, identity string) (valid string) {
	sanitized := _SanitizeComponentName(key)
	if sanitized == key {
		return key
	}

	hash := "." + _IdentityHash(identity)
	if strings.HasSuffix(sanitized, hash) {
		return sanitized
	}

	return sanitized + hash
}

// _ShapeComparer compares two schemas by everything they emit. It compares every exported Schema field, so a field
// added later is compared by default: both schema paths read titles, descriptions, examples, and constraints from the
// same goai tags, so any difference means a different type. Child schemas go through the comparer, which follows each
// side's $refs through its own lookup, so one type referenced under different names on the two schema paths still
// compares equal; every other field must be deeply equal.
type _ShapeComparer struct {
	_Left  func(ref string) (schema *Schema)
	_Right func(ref string) (schema *Schema)
	// _Assumed holds the ref pairs being compared, so a recursive type compares equal to itself.
	_Assumed map[[2]string]bool
}

// _Same reports whether left, read through c._Left, and right, read through c._Right, describe the same values.
// Unexported fields are bookkeeping, not part of the schema, and are skipped.
func (c *_ShapeComparer) _Same(left *Schema, right *Schema) (same bool) {
	if left == nil || right == nil {
		return left == right
	}

	leftValue, rightValue := reflect.ValueOf(left).Elem(), reflect.ValueOf(right).Elem()
	for i := range leftValue.NumField() {
		field := leftValue.Type().Field(i)
		if !field.IsExported() {
			continue
		}

		if !c._SameField(field.Name, leftValue.Field(i).Interface(), rightValue.Field(i).Interface()) {
			return false
		}
	}

	return true
}

// _SameField compares the values of the Schema field name on both sides.
func (c *_ShapeComparer) _SameField(name string, left any, right any) (same bool) {
	switch leftTyped := left.(type) {
	case *Schema:
		rightTyped, ok := right.(*Schema)

		return ok && c._Same(leftTyped, rightTyped)
	case []*Schema:
		rightTyped, ok := right.([]*Schema)

		return ok && c._SameList(leftTyped, rightTyped)
	case map[string]*Schema:
		rightTyped, ok := right.(map[string]*Schema)
		if !ok || len(leftTyped) != len(rightTyped) {
			return false
		}

		for key, child := range leftTyped {
			other, ok := rightTyped[key]
			if !ok || !c._Same(child, other) {
				return false
			}
		}

		return true
	}

	switch name {
	case "Ref":
		return left == "" && right == "" || c._SameRef(left.(string), right.(string))
	case "Required":
		// Each path lists required properties in its own order.
		return slices.Equal(slices.Sorted(slices.Values(left.([]string))), slices.Sorted(slices.Values(right.([]string))))
	default:
		return reflect.DeepEqual(left, right)
	}
}

// _SameRef reports whether the targets of two refs describe the same values; a target neither side can resolve
// compares by name.
func (c *_ShapeComparer) _SameRef(left string, right string) (same bool) {
	if left == "" || right == "" {
		return false
	}

	pair := [2]string{left, right}
	if c._Assumed[pair] {
		return true
	}

	leftTarget, rightTarget := c._Left(left), c._Right(right)
	if leftTarget == nil && rightTarget == nil {
		return left == right
	}

	c._Assumed[pair] = true

	return c._Same(leftTarget, rightTarget)
}

// _SameList reports whether two schema lists match item by item.
func (c *_ShapeComparer) _SameList(left []*Schema, right []*Schema) (same bool) {
	if len(left) != len(right) {
		return false
	}

	for i := range left {
		if !c._Same(left[i], right[i]) {
			return false
		}
	}

	return true
}

// _IdentityHash returns the first 12 hex characters of the SHA-256 of identity, the suffix that keeps a lossy
// component name unique.
func _IdentityHash(identity string) (hash string) {
	sum := sha256.Sum256([]byte(identity))

	return hex.EncodeToString(sum[:])[:12]
}

// shortPkgName returns the last "/"-separated segment of pkg, which is the
// idiomatic Go package import name for non-vanity paths.
func shortPkgName(pkg string) string {
	if idx := strings.LastIndex(pkg, "/"); idx >= 0 {
		return pkg[idx+1:]
	}

	return pkg
}

// splitJSONTag returns the JSON name and omitempty flag from a struct tag.
func splitJSONTag(tag, fallback string) (string, bool) {
	if tag == "" {
		return fallback, false
	}

	parts := strings.Split(tag, ",")
	name := parts[0]
	if name == "" {
		name = fallback
	}

	for _, p := range parts[1:] {
		if p == "omitempty" {
			return name, true
		}
	}

	return name, false
}

// applyGoaiTag parses `goai:"..."` annotations, e.g.:
//
//	goai:"description=The invoice title;example=Annual subscription;minLength=1;maxLength=200"
//
// Tokens are separated by ';'; key=value pairs by '='. Unknown keys are
// silently ignored to keep the tag forward compatible.
//
// Supported keys (mirror the OpenAPI 3.0.3 Schema Object):
//
//   - title             — schema title.
//   - description, desc — schema description.
//   - example           — example value parsed according to the schema type.
//   - default           — default value parsed according to the schema type.
//   - format            — format hint (date-time, uuid, email, ...).
//   - enum              — comma-separated allowed values, each parsed according
//     to the schema type; an empty value keeps the registered enum.
//   - pattern           — regex constraint for strings.
//   - minLength,
//     maxLength         — string length bounds.
//   - minimum, maximum  — numeric bounds (parsed as float64).
//   - exclusiveMinimum,
//     exclusiveMaximum  — boolean flags toggling inclusive→exclusive bounds.
//   - multipleOf        — numeric multiple constraint.
//   - minItems, maxItems, uniqueItems
//     — array constraints.
//   - minProperties,
//     maxProperties     — object constraints.
//   - readOnly,
//     writeOnly         — request/response visibility flags.
//   - deprecated        — marks the property deprecated.
//   - nullable          — marks the property nullable (OpenAPI 3.0 only).
func applyGoaiTag(s *Schema, tag string) {
	for _, segment := range strings.Split(tag, ";") {
		segment = strings.TrimSpace(segment)
		if segment == "" {
			continue
		}

		kv := strings.SplitN(segment, "=", 2)
		key := strings.TrimSpace(kv[0])
		var value string
		if len(kv) == 2 {
			value = strings.TrimSpace(kv[1])
		}

		switch key {
		case "title":
			if value != "" {
				prepareSchemaRefForSiblings(s)
			}
			s.Title = value
		case "description", "desc":
			if value != "" {
				prepareSchemaRefForSiblings(s)
			}
			s.Description = value
		case "example":
			if value != "" {
				prepareSchemaRefForSiblings(s)
			}
			s.Example = parseSchemaExample(s, value)
		case "default":
			if value != "" {
				prepareSchemaRefForSiblings(s)
			}
			s.Default = parseSchemaExample(s, value)
		case "format":
			if value != "" {
				prepareSchemaRefForSiblings(s)
			}
			s.Format = value
		case "enum":
			if value == "" {
				continue
			}

			prepareSchemaRefForSiblings(s)
			if s._RegisteredEnum {
				s.Enum, s._RegisteredEnum = nil, false
			}

			for v := range strings.SplitSeq(value, ",") {
				s.Enum = append(s.Enum, parseSchemaExample(s, v))
			}
		case "nullable":
			if parsed := boolFlag(value); parsed {
				prepareSchemaRefForSiblings(s)
				s.Nullable = parsed
			} else {
				s.Nullable = parsed
			}
		case "deprecated":
			if parsed := boolFlag(value); parsed {
				prepareSchemaRefForSiblings(s)
				s.Deprecated = parsed
			} else {
				s.Deprecated = parsed
			}
		case "readOnly":
			if parsed := boolFlag(value); parsed {
				prepareSchemaRefForSiblings(s)
				s.ReadOnly = parsed
			} else {
				s.ReadOnly = parsed
			}
		case "writeOnly":
			if parsed := boolFlag(value); parsed {
				prepareSchemaRefForSiblings(s)
				s.WriteOnly = parsed
			} else {
				s.WriteOnly = parsed
			}
		case "uniqueItems":
			if parsed := boolFlag(value); parsed {
				prepareSchemaRefForSiblings(s)
				s.UniqueItems = parsed
			} else {
				s.UniqueItems = parsed
			}
		case "exclusiveMinimum":
			if parsed := boolFlag(value); parsed {
				prepareSchemaRefForSiblings(s)
				s.ExclusiveMinimum = parsed
			} else {
				s.ExclusiveMinimum = parsed
			}
		case "exclusiveMaximum":
			if parsed := boolFlag(value); parsed {
				prepareSchemaRefForSiblings(s)
				s.ExclusiveMaximum = parsed
			} else {
				s.ExclusiveMaximum = parsed
			}
		case "pattern":
			if value != "" {
				prepareSchemaRefForSiblings(s)
			}
			s.Pattern = value
		case "minLength":
			if parsed := parseUint(value); parsed != nil {
				prepareSchemaRefForSiblings(s)
				s.MinLength = parsed
			} else {
				s.MinLength = parsed
			}
		case "maxLength":
			if parsed := parseUint(value); parsed != nil {
				prepareSchemaRefForSiblings(s)
				s.MaxLength = parsed
			} else {
				s.MaxLength = parsed
			}
		case "minItems":
			if parsed := parseUint(value); parsed != nil {
				prepareSchemaRefForSiblings(s)
				s.MinItems = parsed
			} else {
				s.MinItems = parsed
			}
		case "maxItems":
			if parsed := parseUint(value); parsed != nil {
				prepareSchemaRefForSiblings(s)
				s.MaxItems = parsed
			} else {
				s.MaxItems = parsed
			}
		case "minProperties":
			if parsed := parseUint(value); parsed != nil {
				prepareSchemaRefForSiblings(s)
				s.MinProperties = parsed
			} else {
				s.MinProperties = parsed
			}
		case "maxProperties":
			if parsed := parseUint(value); parsed != nil {
				prepareSchemaRefForSiblings(s)
				s.MaxProperties = parsed
			} else {
				s.MaxProperties = parsed
			}
		case "minimum":
			if parsed := parseFloat(value); parsed != nil {
				prepareSchemaRefForSiblings(s)
				s.Minimum = parsed
			} else {
				s.Minimum = parsed
			}
		case "maximum":
			if parsed := parseFloat(value); parsed != nil {
				prepareSchemaRefForSiblings(s)
				s.Maximum = parsed
			} else {
				s.Maximum = parsed
			}
		case "multipleOf":
			if parsed := parseFloat(value); parsed != nil {
				prepareSchemaRefForSiblings(s)
				s.MultipleOf = parsed
			} else {
				s.MultipleOf = parsed
			}
		}
	}
}

func prepareSchemaRefForSiblings(s *Schema) {
	if s == nil || s.Ref == "" {
		return
	}

	ref := s.Ref
	s.Ref = ""
	s.AllOf = append([]*Schema{{Ref: ref}}, s.AllOf...)
}

func normalizeSchemaRefSiblings(s *Schema) {
	if s == nil {
		return
	}

	if s.Ref != "" && schemaHasRefSiblings(s) {
		prepareSchemaRefForSiblings(s)
	}

	normalizeSchemaRefSiblings(s.Items)
	normalizeSchemaRefSiblings(s.Not)
	for _, item := range s.OneOf {
		normalizeSchemaRefSiblings(item)
	}
	for _, item := range s.AllOf {
		normalizeSchemaRefSiblings(item)
	}
	for _, item := range s.AnyOf {
		normalizeSchemaRefSiblings(item)
	}
	for _, prop := range s.Properties {
		normalizeSchemaRefSiblings(prop)
	}
	if additional, ok := s.AdditionalProperties.(*Schema); ok {
		normalizeSchemaRefSiblings(additional)
	}
}

func normalizeDocumentSchemas(doc *Document) {
	if doc == nil {
		return
	}

	for _, item := range doc.Paths {
		normalizePathItemSchemas(item, doc.Components)
	}

	if doc.Components == nil {
		return
	}

	for _, schema := range doc.Components.Schemas {
		normalizeSchemaForDocument(schema, doc.Components)
	}
	for _, response := range doc.Components.Responses {
		normalizeResponseSchemas(response, doc.Components)
	}
	for _, parameter := range doc.Components.Parameters {
		normalizeParameterSchemas(parameter, doc.Components)
	}
	for _, requestBody := range doc.Components.RequestBodies {
		normalizeRequestBodySchemas(requestBody, doc.Components)
	}
	for _, header := range doc.Components.Headers {
		normalizeHeaderSchemas(header, doc.Components)
	}
}

func normalizePathItemSchemas(item *PathItem, components *Components) {
	if item == nil {
		return
	}

	for _, parameter := range item.Parameters {
		normalizeParameterSchemas(parameter, components)
	}
	for _, op := range []*Operation{item.Get, item.Put, item.Post, item.Delete, item.Options, item.Head, item.Patch, item.Trace} {
		normalizeOperationSchemas(op, components)
	}
}

func normalizeOperationSchemas(op *Operation, components *Components) {
	if op == nil {
		return
	}

	normalizeOperationSecurity(op)
	for _, parameter := range op.Parameters {
		normalizeParameterSchemas(parameter, components)
	}
	normalizeRequestBodySchemas(op.RequestBody, components)
	for _, response := range op.Responses {
		normalizeResponseSchemas(response, components)
	}
	for _, callback := range op.Callbacks {
		for _, item := range callback {
			normalizePathItemSchemas(item, components)
		}
	}
}

func normalizeOperationSecurity(op *Operation) {
	if op == nil || op.Security == nil {
		return
	}

	security := dedupeSecurityRequirements(*op.Security)
	op.Security = &security
}

func dedupeSecurityRefs(refs []SecurityRef) []SecurityRef {
	if len(refs) < 2 {
		return refs
	}

	out := make([]SecurityRef, 0, len(refs))
	seen := map[string]struct{}{}
	for _, ref := range refs {
		key := securityRequirementKey(ref.Scheme, ref.Scopes)
		if _, ok := seen[key]; ok {
			continue
		}

		seen[key] = struct{}{}
		out = append(out, ref)
	}

	return out
}

func dedupeSecurityRequirements(requirements []map[string][]string) []map[string][]string {
	if len(requirements) < 2 {
		return requirements
	}

	out := make([]map[string][]string, 0, len(requirements))
	seen := map[string]struct{}{}
	for _, requirement := range requirements {
		key := securityRequirementMapKey(requirement)
		if _, ok := seen[key]; ok {
			continue
		}

		seen[key] = struct{}{}
		out = append(out, requirement)
	}

	return out
}

func securityRequirementMapKey(requirement map[string][]string) string {
	if len(requirement) == 0 {
		return ""
	}

	parts := make([]string, 0, len(requirement))
	for scheme, scopes := range requirement {
		parts = append(parts, securityRequirementKey(scheme, scopes))
	}
	sort.Strings(parts)

	return strings.Join(parts, "|")
}

func securityRequirementKey(scheme string, scopes []string) string {
	sortedScopes := append([]string(nil), scopes...)
	sort.Strings(sortedScopes)

	return scheme + "\x00" + strings.Join(sortedScopes, "\x00")
}

func normalizeRequestBodySchemas(requestBody *RequestBody, components *Components) {
	if requestBody == nil {
		return
	}

	normalizeMediaTypeSchemas(requestBody.Content, components)
}

func normalizeResponseSchemas(response *Response, components *Components) {
	if response == nil {
		return
	}

	normalizeMediaTypeSchemas(response.Content, components)
	for _, header := range response.Headers {
		normalizeHeaderSchemas(header, components)
	}
}

func normalizeParameterSchemas(parameter *Parameter, components *Components) {
	if parameter == nil {
		return
	}

	normalizeSchemaForDocument(parameter.Schema, components)
	normalizeMediaTypeSchemas(parameter.Content, components)
}

func normalizeHeaderSchemas(header *Header, components *Components) {
	if header == nil {
		return
	}

	normalizeSchemaForDocument(header.Schema, components)
	normalizeMediaTypeSchemas(header.Content, components)
}

func normalizeMediaTypeSchemas(content map[string]*MediaType, components *Components) {
	for _, mediaType := range content {
		if mediaType == nil {
			continue
		}

		normalizeSchemaForDocument(mediaType.Schema, components)
	}
}

func normalizeSchemaForDocument(s *Schema, components *Components) {
	if s == nil {
		return
	}

	normalizeSchemaRefSiblings(s)
	applyNullableRefType(s, components)
	normalizeSchemaForDocument(s.Items, components)
	normalizeSchemaForDocument(s.Not, components)
	for _, item := range s.OneOf {
		normalizeSchemaForDocument(item, components)
	}
	for _, item := range s.AllOf {
		normalizeSchemaForDocument(item, components)
	}
	for _, item := range s.AnyOf {
		normalizeSchemaForDocument(item, components)
	}
	for _, prop := range s.Properties {
		normalizeSchemaForDocument(prop, components)
	}
	if additional, ok := s.AdditionalProperties.(*Schema); ok {
		normalizeSchemaForDocument(additional, components)
	}
}

func applyNullableRefType(s *Schema, components *Components) {
	if s == nil || !s.Nullable || s.Type != "" || len(s.AllOf) != 1 || s.AllOf[0] == nil || s.AllOf[0].Ref == "" {
		return
	}

	if typ := schemaTypeForRef(s.AllOf[0].Ref, components, map[string]bool{}); typ != "" {
		s.Type = typ
	}
}

func schemaTypeForRef(ref string, components *Components, seen map[string]bool) string {
	const prefix = "#/components/schemas/"
	if components == nil || !strings.HasPrefix(ref, prefix) {
		return ""
	}

	name := strings.TrimPrefix(ref, prefix)
	if seen[name] {
		return ""
	}
	seen[name] = true

	schema := components.Schemas[name]
	if schema == nil {
		return ""
	}

	if schema.Type != "" {
		return schema.Type
	}
	if schema.Ref != "" {
		return schemaTypeForRef(schema.Ref, components, seen)
	}
	if len(schema.Properties) > 0 || len(schema.Required) > 0 || schema.AdditionalProperties != nil {
		return "object"
	}
	if schema.Items != nil {
		return "array"
	}
	if len(schema.AllOf) == 1 && schema.AllOf[0] != nil && schema.AllOf[0].Ref != "" {
		return schemaTypeForRef(schema.AllOf[0].Ref, components, seen)
	}

	return ""
}

func cloneSchema(schema *Schema) *Schema {
	if schema == nil {
		return nil
	}

	clone := *schema
	clone.Enum = append([]any(nil), schema.Enum...)
	clone.OneOf = cloneSchemaSlice(schema.OneOf)
	clone.AllOf = cloneSchemaSlice(schema.AllOf)
	clone.AnyOf = cloneSchemaSlice(schema.AnyOf)
	clone.Not = cloneSchema(schema.Not)
	clone.Properties = cloneSchemaMap(schema.Properties)
	clone.Required = append([]string(nil), schema.Required...)
	clone.Items = cloneSchema(schema.Items)
	if additional, ok := schema.AdditionalProperties.(*Schema); ok {
		clone.AdditionalProperties = cloneSchema(additional)
	}
	if schema.Discriminator != nil {
		discriminator := *schema.Discriminator
		if schema.Discriminator.Mapping != nil {
			discriminator.Mapping = make(map[string]string, len(schema.Discriminator.Mapping))
			for key, value := range schema.Discriminator.Mapping {
				discriminator.Mapping[key] = value
			}
		}

		clone.Discriminator = &discriminator
	}

	if schema.XML != nil {
		xml := *schema.XML
		xml.Extensions = cloneAnyMap(schema.XML.Extensions)
		clone.XML = &xml
	}

	if schema.ExternalDocs != nil {
		docs := *schema.ExternalDocs
		docs.Extensions = cloneAnyMap(schema.ExternalDocs.Extensions)
		clone.ExternalDocs = &docs
	}

	clone.Extensions = cloneAnyMap(schema.Extensions)

	return &clone
}

func cloneAnyMap(values map[string]any) (cloned map[string]any) {
	if values == nil {
		return nil
	}

	cloned = make(map[string]any, len(values))
	for key, value := range values {
		cloned[key] = value
	}

	return cloned
}

func cloneSchemaSlice(schemas []*Schema) []*Schema {
	if len(schemas) == 0 {
		return nil
	}

	out := make([]*Schema, len(schemas))
	for i, schema := range schemas {
		out[i] = cloneSchema(schema)
	}

	return out
}

func cloneSchemaMap(schemas map[string]*Schema) map[string]*Schema {
	if len(schemas) == 0 {
		return nil
	}

	out := make(map[string]*Schema, len(schemas))
	for name, schema := range schemas {
		out[name] = cloneSchema(schema)
	}

	return out
}

func schemaHasRefSiblings(s *Schema) bool {
	return s.Title != "" ||
		s.Type != "" ||
		s.Format != "" ||
		s.Description != "" ||
		s.MultipleOf != nil ||
		s.Maximum != nil ||
		s.ExclusiveMaximum ||
		s.Minimum != nil ||
		s.ExclusiveMinimum ||
		s.MaxLength != nil ||
		s.MinLength != nil ||
		s.Pattern != "" ||
		s.MaxItems != nil ||
		s.MinItems != nil ||
		s.UniqueItems ||
		s.MaxProperties != nil ||
		s.MinProperties != nil ||
		len(s.Enum) > 0 ||
		s.Default != nil ||
		len(s.OneOf) > 0 ||
		len(s.AllOf) > 0 ||
		len(s.AnyOf) > 0 ||
		s.Not != nil ||
		len(s.Properties) > 0 ||
		len(s.Required) > 0 ||
		s.AdditionalProperties != nil ||
		s.Items != nil ||
		s.Nullable ||
		s.Discriminator != nil ||
		s.ReadOnly ||
		s.WriteOnly ||
		s.XML != nil ||
		s.ExternalDocs != nil ||
		s.Example != nil ||
		s.Deprecated ||
		len(s.Extensions) > 0
}

// parseSchemaExample converts the text of an example, default, or enum item by the schema type, keeping the raw text
// when it does not parse as that type. The struct tag and docstring paths share it so both type values the same way.
func parseSchemaExample(s *Schema, value string) any {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}

	if s == nil {
		return value
	}

	switch s.Type {
	case "boolean":
		if v, ok := parseExampleBool(value); ok {
			return v
		}
	case "integer":
		if v, err := strconv.ParseInt(value, 10, 64); err == nil {
			return v
		}

		if v, err := strconv.ParseUint(value, 10, 64); err == nil {
			return v
		}
	case "number":
		if v, err := strconv.ParseFloat(value, 64); err == nil {
			return v
		}
	case "object", "array":
		var v any
		if err := json.Unmarshal([]byte(value), &v); err == nil {
			return v
		}
	case "string":
		return value
	default:
		var v any
		if err := json.Unmarshal([]byte(value), &v); err == nil {
			return v
		}
	}

	return value
}

func parseExampleBool(value string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "true":
		return true, true
	case "false":
		return false, true
	default:
		return false, false
	}
}

// boolFlag returns true for the empty string and the literal "true";
// anything else (including "false") returns false. The empty case lets
// callers write `goai:"deprecated"` as a shorthand for `deprecated=true`.
func boolFlag(value string) bool {
	return value == "" || value == "true"
}

// parseUint returns a *uint64 for in-range decimal digit strings, nil otherwise.
// Using a pointer type lets the caller distinguish "constraint absent" from
// "constraint == 0" — both of which are meaningful in OpenAPI.
func parseUint(value string) (parsed *uint64) {
	n, err := strconv.ParseUint(value, 10, 64)
	if err != nil {
		return nil
	}

	return new(n)
}

// parseFloat returns a *float64 for numeric strings, nil otherwise. Accepts
// optional leading '-', a single decimal point, and ASCII digits.
func parseFloat(value string) *float64 {
	if value == "" {
		return nil
	}

	negative := false
	i := 0
	if value[0] == '-' {
		negative = true
		i = 1
	} else if value[0] == '+' {
		i = 1
	}

	if i >= len(value) {
		return nil
	}

	var intPart float64
	var fracPart float64
	var fracDiv float64 = 1
	sawDigit := false
	sawDot := false
	for ; i < len(value); i++ {
		c := value[i]
		switch {
		case c >= '0' && c <= '9':
			if sawDot {
				fracPart = fracPart*10 + float64(c-'0')
				fracDiv *= 10
			} else {
				intPart = intPart*10 + float64(c-'0')
			}

			sawDigit = true
		case c == '.' && !sawDot:
			sawDot = true
		default:
			return nil
		}
	}

	if !sawDigit {
		return nil
	}

	v := intPart + fracPart/fracDiv
	if negative {
		v = -v
	}

	return &v
}
