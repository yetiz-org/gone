package goai_test

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/yetiz-org/gone/goai"
)

// OperationEndpointDoc keeps its released shape, so callers' unkeyed composite literals still compile.
func TestOperationEndpointDocKeepsItsReleasedFields(t *testing.T) {
	typ := reflect.TypeFor[goai.OperationEndpointDoc]()
	names := make([]string, 0, typ.NumField())
	for field := range typ.Fields() {
		names = append(names, field.Name)
	}

	assert.Equal(t, []string{"Endpoint", "Operation", "Schemas", "SchemaPackages"}, names)
	assert.Equal(t, 4, typ.NumField())
}
