// Package tilde lives in a directory whose name is not valid in a component key.
package tilde

type Item struct {
	T int `json:"t"`
}

// Ωitem has a name sanitizing changes too, so its type name is already hashed.
type Ωitem struct {
	W int `json:"w"`
}
