package lookalike

// ptr and array are generic types named like the words a readable component key spells pointers and slices with.
type ptr[T any] struct {
	P T `json:"p"`
}

type array[T any] struct {
	A T `json:"a"`
}

// PtrInt and ArrayInt export the lookalike instantiations for reflection.
type (
	PtrInt   = ptr[int]
	ArrayInt = array[int]
)
