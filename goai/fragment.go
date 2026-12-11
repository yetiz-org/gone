package goai

import (
	"fmt"
	"strings"
	"sync"
	"unicode"
)

// _FragmentSources maps a fragment name to the text source registered by RegisterFragment.
var (
	_FragmentMu      sync.RWMutex
	_FragmentSources = map[string]func() string{}
)

// RegisterFragment registers text that docstrings insert into an operation description with
// `@goai.fragment <name>`, at the position of the directive among `@goai.description` lines. Use it for description
// text shared by several operations or derived from configuration known at startup. The text is inserted exactly as
// written, so it may hold several Markdown blocks; its blank lines and indentation are kept.
//
// goai calls text while it parses a docstring that references name, during each build, and never reuses the result
// in a later build; references within one docstring share one call. The number of calls is not part of the API. text
// must be deterministic, free of side effects, and safe for concurrent use. When producing the text is expensive or
// performs I/O, cache it yourself, for example RegisterFragment(name, sync.OnceValue(render)). A docstring that
// references an unregistered name does not emit; Document.Err reports why.
//
// Call RegisterFragment during package initialization, before any document is built. It panics when name is empty or
// contains blank space, when text is nil, or when name is already registered.
func RegisterFragment(name string, text func() string) {
	if name == "" || strings.ContainsFunc(name, unicode.IsSpace) {
		panic(fmt.Sprintf("goai: RegisterFragment needs a name without blank space, got %q", name))
	}

	if text == nil {
		panic(fmt.Sprintf("goai: RegisterFragment for %q needs a text function", name))
	}

	_FragmentMu.Lock()
	defer _FragmentMu.Unlock()
	if _, exists := _FragmentSources[name]; exists {
		panic(fmt.Sprintf("goai: RegisterFragment called twice for %q", name))
	}

	_FragmentSources[name] = text
}

// _FragmentText returns the text registered under name and whether name is registered.
func _FragmentText(name string) (text string, ok bool) {
	_FragmentMu.RLock()
	source, ok := _FragmentSources[name]
	_FragmentMu.RUnlock()
	if !ok {
		return "", false
	}

	return source(), true
}
