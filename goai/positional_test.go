package goai

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The positional slots of each directive are validated before anything is applied; a rejected directive warns and
// leaves the earlier values in place.
func TestParseOpenAPIDocCommentValidatesPositionalSlots(t *testing.T) {
	const prefix = "@goai.endpoint POST /x\n@goai.summary Keep\n"
	for _, tc := range []struct {
		_Line   string
		_Accept bool
	}{
		{_Line: `@goai.response 200 "OK."`, _Accept: true},
		{_Line: `@goai.response default "OK."`, _Accept: true},
		{_Line: `@goai.response 4XX "Client error."`, _Accept: true},
		{_Line: `@goai.response 529 "Overloaded."`, _Accept: true},
		{_Line: `@goai.response "OK" example=1`},
		{_Line: `@goai.response 600 "Out of range."`},
		{_Line: `@goai.response 20 "Too short."`},
		{_Line: `@goai.response 6XX "Out of range."`},
		{_Line: `@goai.header 200 X-Trace string`, _Accept: true},
		{_Line: `@goai.header 200 X-Trace required`},
		{_Line: `@goai.param query 1=1 string required "Not an option: the key is not an identifier."`, _Accept: true},
		{_Line: `@goai.header OK X-Trace string`},
		{_Line: `@goai.requestBody required application/json;charset=utf-8 string`, _Accept: true},
		{_Line: `@goai.requestBody required application/x-www-form-urlencoded object "Form."`, _Accept: true},
		{_Line: `@goai.requestBody required json object`},
		{_Line: `@goai.requestBody required mediaType=application/json object`},
		{_Line: `@goai.requestBody required "Attachment file." mediaType=multipart/form-data`},
		{_Line: `@goai.requestBody required example=a/b object`},
		{_Line: `@goai.endpoint GET /v1/{name=messages/*}`, _Accept: true},
		{_Line: `@goai.endpoint get /x?y=1`, _Accept: true},
		{_Line: `@goai.endpoint.response GET /v1/{name=messages/*} 200 "ok"`, _Accept: true},
		{_Line: `@goai.endpoint FETCH /x`},
		{_Line: `@goai.endpoint GET "/a b"`},
		{_Line: `@goai.endpoint GET x`},
		{_Line: `@goai.endpoint.summary Say hello world`},
		{_Line: `@goai.endpoint.response 200 OK 404 Not found`},
		{_Line: `@goai.deprecated use "v2`, _Accept: true},
		{_Line: `@goai.extension x-note say "hi`, _Accept: true},
		{_Line: `@goai.tag "Two`, _Accept: true},
		{_Line: `@goai.security OAuth2 "scope`, _Accept: true},
		{_Line: `@goai.response.description 200 Says "hi`, _Accept: true},
		{_Line: `@goai.param query q string required "unclosed`, _Accept: true},
		{_Line: `@goai.requestBody required "application/json" object`, _Accept: true},
		{_Line: `@goai.param query "my q" string required "d"`, _Accept: true},
		{_Line: `@goai.param query q "string" required "d"`, _Accept: true},
		{_Line: `@goai.requestBody required application/json "Foo" "desc"`, _Accept: true},
		{_Line: `@goai.header 200 X-Rate "string" "d"`, _Accept: true},
		{_Line: `@goai.response "200" "OK"`, _Accept: true},
		{_Line: `@goai.security "Bearer Auth"`, _Accept: true},
		{_Line: `@goai.link 200 next https://example.com/openapi.yaml#/paths/~1x/get?v=1 "d"`, _Accept: true},
		{_Line: `@goai.link 200 next #/paths/~1x/get?v=1`, _Accept: true},
		{_Line: `@goai.response 400 Invalid filter [a-z mediaType=application/json`, _Accept: true},
		{_Line: `@goai.response 400 Use {id placeholder`, _Accept: true},
		{_Line: `@goai.response 400 Pass ?q="term to search`, _Accept: true},
		{_Line: `@goai.param query q string required Use [a-z for letters`, _Accept: true},
		{_Line: `@goai.requestBody required application/json "Some desc" example=1`},
		{_Line: `@goai.response "4 00" "Spaced status."`},
		{_Line: `@goai.requestBody required "application/ json" object "Spaced media."`},
		{_Line: `@goai.param query q "string x" required "Spaced type."`},
		{_Line: `@goai.requestBody required application/json "Pair[int, string]" "desc"`, _Accept: true},
		{_Line: `@goai.param query q "Pair[int, string]" required "d"`, _Accept: true},
		{_Line: `@goai.requestBody required application/json #/components/schemas/AnyJSON "d"`, _Accept: true},
		{_Line: `@goai.requestBody required application/json array:string "d"`, _Accept: true},
		{_Line: `@goai.requestBody required application/json $ref:#/components/schemas/AnyJSON "d"`, _Accept: true},
		{_Line: `@goai.requestBody required application/json "map[string][]*pkg.Item" "d"`, _Accept: true},
		{_Line: `@goai.requestBody required "application/json; charset=utf-8" object "Body"`, _Accept: true},
		{_Line: `@goai.requestBody required application/json "Created."`},
		{_Line: `@goai.header 200 X-Trace "Trace."`},
		{_Line: `@goai.header 200 X-Trace "a+b" "Not a type."`},
		{_Line: `@goai.requestBody required application/json array:Created. "d"`},
		{_Line: `@goai.requestBody required application/json ref: "d"`},
		{_Line: `@goai.requestBody required application/json "#/components/schemas/Any JSON" "d"`},
		{_Line: `@goai.requestBody required "text/x=y; q=1" object "Equals in the base."`},
		{_Line: `@goai.param "" q string required`},
		{_Line: `@goai.requestBody required application/json optional`},
		{_Line: `@goai.param path id string required "ID."`, _Accept: true},
		{_Line: `@goai.param query q string deprecated`},
		{_Line: `@goai.param query q=1 string required`},
		{_Line: `@goai.link 200 next listItems "Next page."`, _Accept: true},
		{_Line: `@goai.link OK next listItems`},
		{_Line: `@goai.link 200 next deprecated`, _Accept: true},
		{_Line: `@goai.param query deprecated boolean optional "Filter."`, _Accept: true},
		{_Line: `@goai.header 200 optional string`, _Accept: true},
		{_Line: `@goai.example response 200 application/json named "Named." "v"`, _Accept: true},
		{_Line: `@goai.example response OK application/json named "Named." "v"`},
		{_Line: `@goai.example request json named "Named." "v"`},
		{_Line: `@goai.response.description 200 More text.`, _Accept: true},
		{_Line: `@goai.response.description OK More text.`},
		{_Line: `@goai.header.description 200 X-Trace More text.`, _Accept: true},
		{_Line: `@goai.header.description OK X-Trace More text.`},
	} {
		t.Run(tc._Line, func(t *testing.T) {
			doc, ok := _ParseOpenAPIDocComment(prefix+tc._Line, "Post")
			require.True(t, ok)

			assert.Equal(t, "Keep", doc.Operation.Summary)
			if tc._Accept {
				assert.Empty(t, doc._Warnings)

				return
			}

			require.Len(t, doc._Warnings, 1)
			assert.Regexp(t, `\((malformed|unclosed_quote)\)`, doc._Warnings[0].Error())
			assert.Empty(t, doc.Operation.Parameters)
			assert.Nil(t, doc.Operation.RequestBody)
			assert.Empty(t, doc.Operation.Responses)
		})
	}
}

// Every known directive either has a positional slot table, directly or per branch, or is listed as taking none.
func TestEveryDirectiveHasPositionalSlotsOrNone(t *testing.T) {
	slotted := func(name string) (found bool) {
		for key := range _DirectiveSlots {
			if key == name || strings.HasPrefix(key, name+" ") {
				return true
			}
		}

		return false
	}

	for name := range _DirectiveNames {
		assert.True(t, slotted(name) || _UnslottedDirectives[name], name)
	}

	for target := range _DescriptionTargets {
		name := target + ".description"
		assert.True(t, slotted(name) || _UnslottedDirectives[name], name)
	}
}

// A line that starts with the directive prefix but names nothing is reported as unknown, without its text; a name
// separated from the prefix by blank space still applies, as it always has, and prose that only mentions the prefix
// mid-line stays silent.
func TestParseOpenAPIDocCommentWarnsOnDetachedDirectiveNames(t *testing.T) {
	const prefix = "@goai.endpoint POST /x\n@goai.summary Keep\n"
	for _, line := range []string{"@goai.", "@goai.   "} {
		t.Run(line, func(t *testing.T) {
			doc, ok := _ParseOpenAPIDocComment(prefix+line, "Post")
			require.True(t, ok)

			require.Len(t, doc._Warnings, 1)
			assert.Equal(t, "ignored unknown @goai directive (unknown_directive)", doc._Warnings[0].Error())
			assert.Equal(t, "Keep", doc.Operation.Summary)
			assert.Empty(t, doc.Operation.Responses)
		})
	}

	doc, ok := _ParseOpenAPIDocComment(prefix+"@goai. response 200 \"x\"\n@goai.\tsummary Spaced", "Post")
	require.True(t, ok)
	assert.Empty(t, doc._Warnings)
	assert.Contains(t, doc.Operation.Responses, "200")
	assert.Equal(t, "Spaced", doc.Operation.Summary)

	doc, ok = _ParseOpenAPIDocComment(prefix+"See the @goai.response directive for details.", "Post")
	require.True(t, ok)
	assert.Empty(t, doc._Warnings)
}

// An extension without a value still emits an empty string, as before the slot checks.
func TestParseOpenAPIDocCommentExtensionWithoutValueIsEmpty(t *testing.T) {
	doc, ok := _ParseOpenAPIDocComment("@goai.endpoint POST /x\n@goai.extension x-flag", "Post")
	require.True(t, ok)

	assert.Empty(t, doc._Warnings)
	assert.Equal(t, map[string]any{"x-flag": ""}, doc.Operation.Extensions)
}

// Splitting stays linear: a long line full of option-like quotes once took tens of seconds.
func TestSplitDirectiveFieldsStaysFastOnLongQuoteLines(t *testing.T) {
	line := strings.Repeat(`a=a"`, 200_000)
	start := time.Now()
	_SplitDirectiveFieldsWithQuotes(line)
	assert.Less(t, time.Since(start), time.Second)
}

// A quoted slot token applies as its unquoted text, an unbalanced bracket or leading quote in a description stays
// literal text, and a description word containing "=", even one with a non-ASCII key or an unclosed quote, starts the
// options without a warning, each as before the slot checks.
func TestParseOpenAPIDocCommentAppliesQuotedSlotsAndLiteralDescriptions(t *testing.T) {
	const prefix = "@goai.endpoint POST /x\n@goai.summary Keep\n"
	parse := func(t *testing.T, line string) (op Operation) {
		doc, ok := _ParseOpenAPIDocComment(prefix+line, "Post")
		require.True(t, ok)
		require.Empty(t, doc._Warnings)

		return doc.Operation
	}

	param := func(t *testing.T, line string) (p *Parameter) {
		op := parse(t, line)
		require.Len(t, op.Parameters, 1)

		return op.Parameters[0]
	}

	p := param(t, `@goai.param query "my q" string required "d"`)
	assert.Equal(t, "my q", p.Name)
	assert.Equal(t, "string", p.Schema.Type)
	p = param(t, `@goai.param query q "string" required "d"`)
	assert.Equal(t, "string", p.Schema.Type)
	assert.Equal(t, "d", p.Description)
	assert.Equal(t, "Foo", parse(t, `@goai.requestBody required application/json "Foo" "desc"`).RequestBody.Content["application/json"].Schema.Type)
	assert.Contains(t, parse(t, `@goai.requestBody required "application/json" object`).RequestBody.Content, "application/json")
	assert.Equal(t, "string", parse(t, `@goai.header 200 X-Rate "string" "d"`).Responses["200"].Headers["X-Rate"].Schema.Type)
	assert.Equal(t, "OK", parse(t, `@goai.response "200" "OK"`).Responses["200"].Description)
	security := parse(t, `@goai.security "Bearer Auth"`).Security
	require.NotNil(t, security)
	assert.Equal(t, []map[string][]string{{"Bearer Auth": nil}}, *security)
	assert.Equal(t, "https://example.com/openapi.yaml#/paths/~1x/get?v=1", parse(t, `@goai.link 200 next https://example.com/openapi.yaml#/paths/~1x/get?v=1 "d"`).Responses["200"].Links["next"].OperationRef)
	assert.Equal(t, "#/paths/~1x/get?v=1", parse(t, `@goai.link 200 next #/paths/~1x/get?v=1`).Responses["200"].Links["next"].OperationRef)

	assert.Equal(t, "Invalid filter", parse(t, `@goai.response 400 Invalid filter [a-z mediaType=application/json`).Responses["400"].Description)
	assert.Equal(t, "Use {id placeholder", parse(t, `@goai.response 400 Use {id placeholder`).Responses["400"].Description)
	assert.Equal(t, "Pass", parse(t, `@goai.response 400 Pass ?q="term to search`).Responses["400"].Description)
	assert.Equal(t, "Use [a-z for letters", param(t, `@goai.param query q string required Use [a-z for letters`).Description)
	assert.Equal(t, "unclosed", param(t, `@goai.param query q string required "unclosed`).Description)
	assert.Empty(t, param(t, `@goai.param query q string required café=1 résumé="unclosed`).Description)
	assert.Equal(t, "café=1", param(t, `@goai.param query café=1 string required "d"`).Name)
}

// An option value whose double quote or JSON never closes skips the directive as unclosed_quote.
func TestParseOpenAPIDocCommentWarnsOnUnclosedOptionValues(t *testing.T) {
	for _, line := range []string{
		`@goai.param query q string optional example="not closed`,
		`@goai.param query q string optional example={"a":1`,
		`@goai.param query q string optional enum=[1,2`,
	} {
		doc, ok := _ParseOpenAPIDocComment("@goai.endpoint POST /x\n"+line, "Post")
		require.True(t, ok)

		require.Len(t, doc._Warnings, 1, line)
		assert.Equal(t, "ignored @goai.param directive (unclosed_quote)", doc._Warnings[0].Error(), line)
		assert.Empty(t, doc.Operation.Parameters, line)
	}
}

// A quoted generic type with blank space resolves through the docstring schema builder, as it did before the slot
// checks.
func TestParseOpenAPIDocCommentResolvesQuotedGenericType(t *testing.T) {
	const source = "package p\ntype Pair[K any, V any] struct { Key K `json:\"key\"`; Value V `json:\"value\"` }\n"
	ctx := &_DocParseContext{_SchemaBuilder: _ASTSchemaBuilderFromSource(t, "example.test/p", source)}
	doc, ok := _ParseOpenAPIDocCommentWithContext("@goai.endpoint POST /x\n@goai.requestBody required application/json \"Pair[int, string]\" \"desc\"", "Post", ctx)
	require.True(t, ok)

	assert.Empty(t, doc._Warnings)
	assert.Equal(t, "#/components/schemas/p.Pair.int.string", doc.Operation.RequestBody.Content["application/json"].Schema.Ref)
}

// Parsing and building stay linear in the number of distinct warnings: each one is checked against a set of the
// messages already kept rather than the whole list, which still drops a repeated one.
func TestManyDistinctWarningsStayFast(t *testing.T) {
	var text strings.Builder
	text.WriteString("@goai.endpoint GET /x\n@goai.summary Keep\n")
	for i := range 40_000 {
		fmt.Fprintf(&text, "@goai.response[%d] x\n", i)
	}

	text.WriteString("@goai.response[0] x\n")

	start := time.Now()
	doc, ok := _ParseOpenAPIDocComment(text.String(), "Get")
	require.True(t, ok)
	require.Len(t, doc._Warnings, 40_000)
	assert.Less(t, time.Since(start), 2*time.Second, "parse")

	start = time.Now()
	built := Build([]OperationCandidate{
		{Path: "/x", Method: "GET", Handler: &_DocstringTestHandler{}, HandlerMethod: "Get"},
		{Path: "/y", Method: "GET", Handler: &_DocstringTestHandler{}, HandlerMethod: "Get"},
	}, nil, BuildOptions{
		OperationDocExtractor: func(handler any, methodName string) (extracted *OperationDoc, found bool) { return doc, true },
	})
	require.Len(t, built._Warnings, 40_000)
	assert.Less(t, time.Since(start), 2*time.Second, "build")
}

// An empty quoted token keeps its position, so it fills, and fails, the slot it stands in instead of shifting the
// later tokens into it; an empty quoted description still adds nothing, as before.
func TestParseOpenAPIDocCommentKeepsEmptyQuotedTokenInItsSlot(t *testing.T) {
	const prefix = "@goai.endpoint POST /x\n@goai.response 201 \"Kept.\"\n"
	for _, line := range []string{`@goai.header 201 "" "Trace" string`, `@goai.response "" 201 "OK"`, `@goai.param query "" string required`, `@goai.param query "   " string required`} {
		doc, ok := _ParseOpenAPIDocComment(prefix+line, "Post")
		require.True(t, ok)

		require.Len(t, doc._Warnings, 1, line)
		assert.Contains(t, doc._Warnings[0].Error(), "(malformed)", line)
		assert.Equal(t, map[string]*Response{"201": {Description: "Kept."}}, doc.Operation.Responses, line)
		assert.Empty(t, doc.Operation.Parameters, line)
	}

	for withEmpty, without := range map[string]string{
		`@goai.response 200 ""`:                              `@goai.response 200`,
		`@goai.param query q string required "" "Filter."`:   `@goai.param query q string required "Filter."`,
		`@goai.header 201 X-Trace string "" "Trace."`:        `@goai.header 201 X-Trace string "Trace."`,
		`@goai.example response 201 application/json n "" 1`: `@goai.example response 201 application/json n 1`,
	} {
		want, _ := _ParseOpenAPIDocComment(prefix+without, "Post")
		doc, _ := _ParseOpenAPIDocComment(prefix+withEmpty, "Post")
		assert.Equal(t, want, doc, withEmpty)
	}
}

// The type slot checks the whole type grammar: value expressions are rejected at any depth, and legal type forms
// still apply.
func TestParseOpenAPIDocCommentTypeSlotChecksTheWholeExpression(t *testing.T) {
	for _, token := range []string{`a+b`, `(a+b)`, `*(a+b)`, `Box[1]`, `(1+2)`, `*42`, `Foo[1]`, `array:(123)`, `f().T`, `[N]int`, `map[string][1+1]int`, `chan [1+1]int`, `struct{ A [1+1]int }`, `func(...[N]int)`, `[]*Box[1]`, `map[string, int]`} {
		doc, ok := _ParseOpenAPIDocComment("@goai.endpoint POST /x\n@goai.param query q \""+token+"\" required \"label\"", "Post")
		require.True(t, ok, token)

		require.Len(t, doc._Warnings, 1, token)
		assert.Empty(t, doc.Operation.Parameters, token)
	}

	for _, token := range []string{`(*T)`, `[3]int`, `map[string][]T`, `Box[A, B]`, `a.b.T`, `array:[]int`, `func(int) string`, `func(...int)`, `struct{ A []int }`} {
		doc, ok := _ParseOpenAPIDocComment("@goai.endpoint POST /x\n@goai.param query q \""+token+"\" required \"label\"", "Post")
		require.True(t, ok, token)

		assert.Empty(t, doc._Warnings, token)
		require.Len(t, doc.Operation.Parameters, 1, token)
	}
}

// A quoted method or path in an endpoint-scoped directive scopes it exactly as the unquoted form does, and the rest of
// the line reaches the directive as written.
func TestParseOpenAPIDocCommentAcceptsQuotedScopedEndpoint(t *testing.T) {
	const prefix = "@goai.endpoint GET /x\n@goai.summary Keep\n"
	plain, ok := _ParseOpenAPIDocComment(prefix+`@goai.endpoint.response GET /x 200 "OK, done." x-a="b c"`, "Get")
	require.True(t, ok)
	require.Empty(t, plain._Warnings)
	for _, line := range []string{
		`@goai.endpoint.response "GET" /x 200 "OK, done." x-a="b c"`,
		`@goai.endpoint.response GET "/x" 200 "OK, done." x-a="b c"`,
		`@goai.endpoint.response "GET" "/x" 200 "OK, done." x-a="b c"`,
	} {
		doc, ok := _ParseOpenAPIDocComment(prefix+line, "Get")
		require.True(t, ok, line)

		assert.Empty(t, doc._Warnings, line)
		assert.Equal(t, plain.EndpointOperations, doc.EndpointOperations, line)
	}
}

// Every directive that takes its first field and keeps the rest as written reads a quoted first field the way it reads
// the unquoted one.
func TestParseOpenAPIDocCommentReadsQuotedFirstFieldLikeUnquoted(t *testing.T) {
	const prefix = "@goai.endpoint GET /probe\n@goai.summary Keep\n"
	for plain, quotedLines := range map[string][]string{
		`@goai.endpoint.response GET /probe 207 Multi`: {`@goai.endpoint.response "GET" /probe 207 Multi`, `@goai.endpoint.response GET "/probe" 207 Multi`, `@goai.endpoint.response "GET" "/probe" 207 Multi`},
		`@goai.extension x-v true`:                     {`@goai.extension "x-v" true`},
		`@goai.callback event {}`:                      {`@goai.callback "event" {}`},
	} {
		want, ok := _ParseOpenAPIDocComment(prefix+plain, "Get")
		require.True(t, ok, plain)
		require.Empty(t, want._Warnings, plain)
		for _, line := range quotedLines {
			doc, ok := _ParseOpenAPIDocComment(prefix+line, "Get")
			require.True(t, ok, line)

			assert.Empty(t, doc._Warnings, line)
			assert.Equal(t, want.Operation, doc.Operation, line)
			assert.Equal(t, want.EndpointOperations, doc.EndpointOperations, line)
		}
	}
}

// An example directive must name a branch its slot table has; an empty or unknown branch word skips it, in the plain,
// endpoint-scoped, and indexed forms alike, whatever follows.
func TestParseOpenAPIDocCommentRejectsExampleWithoutBranch(t *testing.T) {
	const prefix = "@goai.endpoint GET /probe\n@goai.summary Keep\n@goai.response 200 \"OK.\"\n"
	want, ok := _ParseOpenAPIDocComment(prefix, "Get")
	require.True(t, ok)
	for _, line := range []string{
		`@goai.example "" response BAD application/json n example=1`,
		`@goai.example "" response 200 application/json n example=1`,
		`@goai.example "" response BAD text/plain n example=2`,
		`@goai.example "" request application/json n example=1`,
		`@goai.example "" request badmedia n example=1`,
		`@goai.example "" param query q n example=2`,
		`@goai.example.description "" response BAD application/json n text`,
		`@goai.example.description "" response 200 text/plain n text`,
		`@goai.endpoint.example GET /probe "" response BAD text/plain n example=2`,
		`@goai.endpoint.example GET /probe "" response 200 text/plain n example=2`,
		`@goai.example[0] "" response 200 text/plain n example=2`,
		`@goai.example responses 200 text/plain n example=2`,
	} {
		doc, ok := _ParseOpenAPIDocComment(prefix+line, "Get")
		require.True(t, ok, line)

		require.Len(t, doc._Warnings, 1, line)
		assert.Contains(t, doc._Warnings[0].Error(), "(malformed)", line)
		assert.Equal(t, want.Operation, doc.Operation, line)
		assert.Equal(t, want.EndpointOperations, doc.EndpointOperations, line)
	}

	// The slot table names exactly the branches the apply switches handle.
	for _, name := range []string{"example", "example.description"} {
		var branches []string
		for key := range _DirectiveSlots {
			if branch, found := strings.CutPrefix(key, name+" "); found {
				branches = append(branches, branch)
			}
		}

		assert.ElementsMatch(t, []string{"param", "request", "response"}, branches, name)
	}
}
