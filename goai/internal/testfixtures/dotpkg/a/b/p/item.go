package p

// Item lives under a/b/p, whose full component key spells like that of the Item under ../../../a.b/p.
type Item struct {
	B bool `json:"b"`
}
