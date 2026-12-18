package p

// Item lives under a path segment with a dot, so its full component key spells like that of an Item under a/b/p.
type Item struct {
	AB string `json:"ab"`
}
