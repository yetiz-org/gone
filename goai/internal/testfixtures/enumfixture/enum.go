// Package enumfixture declares named scalar types that goai enum registration tests resolve from source in another package.
package enumfixture

// Kind is a named string type whose allowed values the goai tests register.
type Kind string

// Holder carries Kind fields so docstring schemaType references exercise registered enums from an imported package.
type Holder struct {
	Kind  Kind   `json:"kind"`
	Kinds []Kind `json:"kinds"`
}
