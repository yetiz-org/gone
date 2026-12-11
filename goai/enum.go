package goai

import (
	"fmt"
	"reflect"
	"slices"
	"sync"
)

// _EnumSources maps "<import path>.<type name>" to the value source registered by RegisterEnum.
var (
	_EnumMu      sync.RWMutex
	_EnumSources = map[string]func() []any{}
)

// RegisterEnum declares the allowed values of the named scalar type T. Every schema goai builds for T lists them as
// its enum, whether the schema comes from reflection (Register, WithResponseSchema) or from docstring source
// (schemaType=, @goai.param types, struct fields of documented types), including pointer and slice elements of T.
//
// goai calls values while it prepares each build, including every rebuild of the runtime Handler, and never reuses
// the result in a later build, so a document lists the values current when it was built. Within one build goai reuses
// the result where it can; the number of calls is not part of the API, and no call happens when no schema uses T.
// values must be deterministic, free of side effects, and safe for concurrent use. When computing the values is
// expensive or performs I/O, cache them yourself, for example RegisterEnum(sync.OnceValue(load)) for values that never
// change while the process runs.
//
// An explicit enum on a goai struct tag or directive option replaces the registered values for that one schema. A
// document that uses T while values returns nothing does not emit; Document.Err reports why.
//
// Call RegisterEnum during package initialization, before any document is built. It panics when values is nil,
// when T is not a named type declared in a package, or when T is already registered.
func RegisterEnum[T ~string | ~int | ~int32 | ~int64 | ~uint | ~uint32 | ~uint64](values func() []T) {
	t := reflect.TypeFor[T]()
	if values == nil {
		panic(fmt.Sprintf("goai: RegisterEnum for %s needs a values function", t))
	}

	if t.Name() == "" || t.PkgPath() == "" {
		panic(fmt.Sprintf("goai: RegisterEnum needs a named type declared in a package, got %s", t))
	}

	key := t.PkgPath() + "." + t.Name()
	_EnumMu.Lock()
	defer _EnumMu.Unlock()
	if _, exists := _EnumSources[key]; exists {
		panic(fmt.Sprintf("goai: RegisterEnum called twice for %s", key))
	}

	_EnumSources[key] = func() []any {
		list := values()
		converted := make([]any, 0, len(list))
		for _, value := range list {
			v := reflect.ValueOf(value)
			switch v.Kind() {
			case reflect.String:
				converted = append(converted, v.String())
			case reflect.Int, reflect.Int32, reflect.Int64:
				converted = append(converted, v.Int())
			default:
				converted = append(converted, v.Uint())
			}
		}

		return converted
	}
}

// _ApplyRegisteredEnum sets schema.Enum to the values registered for the named type pkgPath.name and marks them as
// registered. values memoizes the converted values by key for one build, so each source runs at most once per memo;
// a nil memo calls the source every time. It changes nothing for an unregistered type and returns an error when the
// registered source yields no value.
func _ApplyRegisteredEnum(schema *Schema, pkgPath string, name string, values map[string][]any) (err error) {
	if schema == nil || pkgPath == "" || name == "" {
		return nil
	}

	key := pkgPath + "." + name
	list, ok := values[key]
	if !ok {
		_EnumMu.RLock()
		source, registered := _EnumSources[key]
		_EnumMu.RUnlock()
		if !registered {
			return nil
		}

		list = source()
		if values != nil {
			values[key] = list
		}
	}

	if len(list) == 0 {
		return fmt.Errorf("goai: enum registered for %s has no values", key)
	}

	schema.Enum = slices.Clone(list)
	schema._RegisteredEnum = true
	return nil
}
