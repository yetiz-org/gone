package goai

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
)

// _LocalResp1 through _LocalResp5 each return a function-local type named _Resp; reflection gives the five one package
// path and one string.
func _LocalResp1() (typ reflect.Type) {
	type _Resp struct {
		A int `json:"a"`
	}

	return reflect.TypeFor[_Resp]()
}

func _LocalResp2() (typ reflect.Type) {
	type _Resp struct {
		B string `json:"b"`
	}

	return reflect.TypeFor[_Resp]()
}

func _LocalResp3() (typ reflect.Type) {
	type _Resp struct {
		C bool `json:"c"`
	}

	return reflect.TypeFor[_Resp]()
}

func _LocalResp4() (typ reflect.Type) {
	type _Resp struct {
		D float64 `json:"d"`
	}

	return reflect.TypeFor[_Resp]()
}

func _LocalResp5() (typ reflect.Type) {
	type _Resp struct {
		E []int `json:"e"`
	}

	return reflect.TypeFor[_Resp]()
}

// Function-local types that reflection spells alike still get distinct keys, each holding its own schema.
func TestFunctionLocalTypesWithOneNameKeepDistinctKeys(t *testing.T) {
	typs := []reflect.Type{_LocalResp1(), _LocalResp2(), _LocalResp3(), _LocalResp4(), _LocalResp5()}
	shapes, keys := _ReflectShapes(t, typs)

	_AssertDistinctKeys(t, keys, "function-local types")
	for i, typ := range typs {
		alone, _ := _ReflectShapes(t, []reflect.Type{typ})
		assert.Equal(t, alone[0], shapes[i], "type %d", i+1)
	}
}
