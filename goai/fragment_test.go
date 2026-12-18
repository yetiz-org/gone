package goai

import (
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func init() {
	RegisterFragment("goai-test-limits", func() string { return "\n### Limits\n- `size` at most 5 MiB.\n" })
	RegisterFragment("goai-test-indented", func() string { return "\n\n    go run ./cmd\n  - nested\n\n" })
	RegisterFragment("goai-test-counted", func() string {
		_CountedFragmentTestCalls.Add(1)
		return "Counted."
	})
}

// _CountedFragmentTestCalls counts how often the goai-test-counted fragment source runs.
var _CountedFragmentTestCalls atomic.Int32

func TestParseOpenAPIDocCommentInsertsFragment(t *testing.T) {
	doc, ok := _ParseOpenAPIDocComment(`
@goai.description Uploads one file.
@goai.fragment goai-test-limits
@goai.description Retries are safe.
`, "Post")
	require.True(t, ok)
	assert.Empty(t, doc._Errors)
	assert.Equal(t, "Uploads one file.\n\n### Limits\n- `size` at most 5 MiB.\n\nRetries are safe.", doc.Operation.Description)
}

func TestParseOpenAPIDocCommentKeepsFragmentIndentation(t *testing.T) {
	doc, ok := _ParseOpenAPIDocComment(`
@goai.description Run it with:
@goai.fragment goai-test-indented
`, "Post")
	require.True(t, ok)
	assert.Equal(t, "Run it with:\n\n\n    go run ./cmd\n  - nested\n\n", doc.Operation.Description, "blank lines keep the indented block separate from the paragraph")
}

func TestFragmentSourceRunsOncePerDocstringContext(t *testing.T) {
	for range 2 {
		before := _CountedFragmentTestCalls.Load()
		doc, ok := _ParseOpenAPIDocCommentWithContext(`
@goai.fragment goai-test-counted
@goai.fragment goai-test-counted
`, "Post", &_DocParseContext{})
		require.True(t, ok)
		assert.Equal(t, "Counted.\nCounted.", doc.Operation.Description)
		assert.Equal(t, int32(1), _CountedFragmentTestCalls.Load()-before, "a new context reads the text again, once")
	}
}

func TestEmitYAMLFailsOnUnknownFragment(t *testing.T) {
	handler := &_DocstringTestHandler{}
	doc := Build([]OperationCandidate{{Path: "/fragment", Method: "POST", Handler: handler, HandlerMethod: "Post"}}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (*OperationDoc, bool) {
			return _ParseOpenAPIDocComment(`
@goai.endpoint POST /fragment
@goai.description Uploads one file.
@goai.endpoint.fragment POST /fragment goai-test-missing
`, methodName)
		},
	})

	require.Error(t, doc.Err())
	assert.Contains(t, doc.Err().Error(), "_DocstringTestHandler.Post: unknown docstring fragment")
	assert.NotContains(t, doc.Err().Error(), "goai-test-missing")
	_, err := EmitYAML(doc)
	require.Error(t, err)
}

func TestRegisterFragmentRejectsInvalidRegistrations(t *testing.T) {
	text := func() string { return "text" }
	assert.Panics(t, func() { RegisterFragment("", text) }, "empty name")
	assert.Panics(t, func() { RegisterFragment("two words", text) }, "name with whitespace")
	assert.Panics(t, func() { RegisterFragment("goai-test-nil", nil) }, "nil source")
	assert.Panics(t, func() { RegisterFragment("goai-test-limits", text) }, "duplicate registration")
}
