package p

// Item shares its package name and type name with the Item in ../../dotpkg/q/p, and its full key spells a directory
// name that is not valid in a component key.
type Item struct {
	TP int `json:"tp"`
}
