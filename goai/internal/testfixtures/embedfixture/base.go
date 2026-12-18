// Package embedfixture declares structs that goai schema tests embed from another package.
package embedfixture

import "encoding/json/v2"

// Base is embedded by test structs to check that its fields are promoted like encoding/json does.
type Base struct {
	ID string `json:"id"`
}

// Nested reaches Base's fields one embedding level deeper, so a shallower field with the same JSON name wins.
type Nested struct {
	Base
}

// Wrapper is a JSON value wrapper: it encodes as its Value, so a struct embedding it does not promote its fields.
type Wrapper struct {
	Set   bool
	Value string `json:"value"`
}

// UnmarshalJSON records that the value was present.
func (w *Wrapper) UnmarshalJSON(data []byte) (rtErr error) {
	w.Set = true

	return json.Unmarshal(data, &w.Value)
}
