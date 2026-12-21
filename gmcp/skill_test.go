package gmcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/extensions/skills"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yetiz-org/gone/channel"
	"github.com/yetiz-org/gone/ghttp"
)

// _InvoiceSkills holds two top-level skills, one nested skill, a CRLF reference, a binary file, and a dot-file that
// SkillFS skips.
var _InvoiceSkills = fstest.MapFS{
	".DS_Store":                            {Data: []byte{0}},
	"invoice-export/SKILL.md":              {Data: []byte("---\nname: invoice-export\ndescription: Export invoices to CSV.\nreleased: 2026-01-02\nmetadata:\n  owner: billing\n---\n# Invoice Export\n\nRead [the format](references/format.md).\n")},
	"invoice-export/references/format.md":  {Data: []byte("# Format\r\n\r\nColumns: number, customer, total.\r\n")},
	"invoice-export/logo.bin":              {Data: []byte{0xff, 0x00, 0xfe}},
	"invoice-export/draft-review/SKILL.md": {Data: []byte("---\nname: draft-review\ndescription: Review an invoice draft.\n---\nCheck the totals.\n")},
	"item-import/SKILL.md":                 {Data: []byte("---\nname: item-import\ndescription: Import items from CSV.\n---\nMap the columns.\n")},
}

// _RenderedSkills is a skill source that renders its files from memory and counts reads per path.
type _RenderedSkills struct {
	_Files    map[string]string
	_PathsErr error
	_Missing  string
	_Panic    bool
	_Mutex    sync.Mutex
	_Reads    map[string]int
}

func (r *_RenderedSkills) Paths(ctx context.Context) (paths []string, err error) {
	if r._PathsErr != nil {
		return nil, r._PathsErr
	}

	for name := range r._Files {
		paths = append(paths, name)
	}

	return paths, nil
}

func (r *_RenderedSkills) Read(ctx context.Context, name string) (data []byte, err error) {
	r._Mutex.Lock()
	defer r._Mutex.Unlock()
	if r._Reads == nil {
		r._Reads = map[string]int{}
	}

	r._Reads[name]++
	if r._Panic {
		panic("private source failure")
	}
	content, ok := r._Files[name]
	if !ok || name == r._Missing {
		return nil, fs.ErrNotExist
	}

	return []byte(content), nil
}

func (r *_RenderedSkills) _ReadCounts() (reads map[string]int) {
	r._Mutex.Lock()
	defer r._Mutex.Unlock()
	reads = r._Reads
	r._Reads = nil
	return reads
}

// _SkillEndpoint serves server over HTTP through Serve with a caller whose skill visibility is visible.
func _SkillEndpoint(t *testing.T, server *Server, visible func(group string) bool) (endpoint string) {
	t.Helper()
	httpServer := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		ch := &channel.DefaultChannel{}
		ch.Init()
		ctx := channel.NewMockHandlerContext()
		ctx.On("Channel").Return(ch)
		server.Serve(writer, Caller{Request: ghttp.WrapRequest(ch, request), HandlerContext: ctx, SkillVisible: visible})
	}))

	t.Cleanup(httpServer.Close)
	return httpServer.URL
}

// _SkillSession connects an SDK client with the Skills methods to endpoint at protocol version.
func _SkillSession(t *testing.T, endpoint string, version string) (session *mcp.ClientSession) {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	require.NoError(t, skills.AddMethods(client), "skills methods should register")
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: endpoint}, &mcp.ClientSessionOptions{ProtocolVersion: version})
	require.NoError(t, err, "client should connect")
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// _PostSkillRPC sends one JSON-RPC request to endpoint as a 2025-11-25 client and returns the response body.
func _PostSkillRPC(t *testing.T, endpoint string, method string, params any) (body []byte) {
	t.Helper()
	payload, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	require.NoError(t, err, "request should encode")
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, endpoint, bytes.NewReader(payload))
	require.NoError(t, err, "request should build")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	request.Header.Set("MCP-Protocol-Version", "2025-11-25")
	response, err := http.DefaultClient.Do(request)
	require.NoError(t, err, "request should complete")
	defer response.Body.Close()
	body, err = io.ReadAll(response.Body)
	require.NoError(t, err, "response should read")
	return body
}

// _RPCErrorCode returns the JSON-RPC error code of body, or zero for a result.
func _RPCErrorCode(t *testing.T, body []byte) (code int) {
	t.Helper()
	var envelope struct {
		Error *struct {
			Code int `json:"code"`
		} `json:"error"`
	}

	require.NoError(t, json.Unmarshal(body, &envelope), "response should be JSON")
	if envelope.Error == nil {
		return 0
	}

	return envelope.Error.Code
}

// _VerifySkill reads every file of the skill at uri and checks it against the entry skills/get returned, as a client
// does before loading it.
func _VerifySkill(t *testing.T, session *mcp.ClientSession, uri string) (entry *skills.Skill) {
	t.Helper()
	result, err := skills.Get(t.Context(), session, &skills.GetSkillParams{URI: uri})
	require.NoError(t, err, "skills/get %s", uri)
	files, static := result.Skill.Resources.List()
	require.True(t, static, "%s should publish digests", uri)
	for _, file := range files {
		read, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: file.URI})
		require.NoError(t, err, "resources/read %s", file.URI)
		require.Len(t, read.Contents, 1)
		data := []byte(read.Contents[0].Text)
		if read.Contents[0].Blob != nil {
			data = read.Contents[0].Blob
		}

		require.NoError(t, skills.VerifyResource(result.Skill, file.URI, data), "%s should match its digest", file.URI)
		if file.URI == uri {
			require.NoError(t, skills.VerifySkillMD(result.Skill, data), "%s should match its frontmatter", uri)
		}
	}

	return result.Skill
}

func _ListSkillURIs(t *testing.T, session *mcp.ClientSession) (uris []string, page *skills.ListSkillsResult) {
	t.Helper()
	page, err := skills.ListPage(t.Context(), session, nil, nil)
	require.NoError(t, err, "skills/list should succeed")
	uris = []string{}
	for _, entry := range page.Skills {
		uris = append(uris, entry.URI)
	}

	return uris, page
}

func TestServerServesSkills(t *testing.T) {
	server := New(&mcp.Implementation{Name: "test", Version: "1"}, Options{Skills: &Skills{DirectoryRead: true, Groups: []SkillGroup{
		{Name: "billing", Source: SkillFS(_InvoiceSkills), TTL: 5 * time.Minute},
	}}})

	endpoint := _SkillEndpoint(t, server, nil)
	for _, version := range []string{"2026-07-28", "2025-11-25"} {
		t.Run(version, func(t *testing.T) {
			session := _SkillSession(t, endpoint, version)
			capabilities := session.InitializeResult().Capabilities
			assert.NotNil(t, capabilities.Logging, "skills should keep the default logging capability")
			assert.NotNil(t, capabilities.Resources, "the skills extension needs the resources capability")
			assert.Equal(t, map[string]any{"directoryRead": true}, capabilities.Extensions[skills.ExtensionID])

			uris, page := _ListSkillURIs(t, session)
			assert.Equal(t, []string{"skill://invoice-export/SKILL.md", "skill://invoice-export/draft-review/SKILL.md", "skill://item-import/SKILL.md"}, uris)
			if version == "2026-07-28" {
				assert.Equal(t, 300000, page.TTLMs, "the list should carry the group TTL")
				assert.Equal(t, "public", page.CacheScope, "without SkillVisible every caller sees the same list")
			}

			for _, uri := range uris {
				_VerifySkill(t, session, uri)
			}

			export := _VerifySkill(t, session, "skill://invoice-export/SKILL.md")
			assert.Equal(t, "2026-01-02", export.Frontmatter["released"], "a YAML date should stay as written")
			files, _ := export.Resources.List()
			var listed []string
			for _, file := range files {
				listed = append(listed, file.URI)
			}
			assert.ElementsMatch(t, []string{
				"skill://invoice-export/SKILL.md", "skill://invoice-export/logo.bin",
				"skill://invoice-export/references/format.md", "skill://invoice-export/draft-review/SKILL.md",
			}, listed)

			logo, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "skill://invoice-export/logo.bin"})
			require.NoError(t, err)
			assert.Equal(t, []byte{0xff, 0x00, 0xfe}, logo.Contents[0].Blob, "a binary file should be a blob")

			directory, err := skills.ReadDirectory(t.Context(), session, &skills.ReadDirectoryParams{URI: "skill://invoice-export"})
			require.NoError(t, err, "resources/directory/read should succeed")
			children := map[string]string{}
			for _, child := range directory.Resources {
				children[child.URI] = child.MIMEType
			}

			assert.Equal(t, map[string]string{
				"skill://invoice-export/SKILL.md":     "",
				"skill://invoice-export/draft-review": "inode/directory",
				"skill://invoice-export/logo.bin":     "",
				"skill://invoice-export/references":   "inode/directory",
			}, children)
		})
	}

	_, err := skills.ListPage(t.Context(), _SkillSession(t, endpoint, "2026-07-28"), &skills.ListSkillsParams{Cursor: "next"}, nil)
	assert.Error(t, err, "the list is one page, so a cursor is invalid")
}

func TestServerWithoutSkillsKeepsCapabilities(t *testing.T) {
	envelope := _Request(t, New(&mcp.Implementation{Name: "test", Version: "1"}, Options{}), "initialize", map[string]any{
		"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "test", "version": "1"},
	})

	var result struct {
		Capabilities json.RawMessage `json:"capabilities"`
	}

	require.NoError(t, json.Unmarshal(envelope.Result, &result))
	assert.JSONEq(t, `{"logging":{}}`, string(result.Capabilities), "a server without skills should advertise what it did before")

	session := _SkillSession(t, _SkillEndpoint(t, New(&mcp.Implementation{Name: "test", Version: "1"}, Options{Skills: &Skills{Groups: []SkillGroup{
		{Name: "billing", Source: SkillFS(_InvoiceSkills)},
	}}}), nil), "2026-07-28")

	assert.Equal(t, map[string]any{"directoryRead": false}, session.InitializeResult().Capabilities.Extensions[skills.ExtensionID])
	_, err := skills.ReadDirectory(t.Context(), session, &skills.ReadDirectoryParams{URI: "skill://invoice-export"})
	assert.Error(t, err, "directory reads need DirectoryRead")
}

func TestServerSkillVisibility(t *testing.T) {
	admin := fstest.MapFS{"ledger-close/SKILL.md": {Data: []byte("---\nname: ledger-close\ndescription: Close the monthly ledger.\n---\nClose it.\n")}}
	server := New(&mcp.Implementation{Name: "test", Version: "1"}, Options{Skills: &Skills{DirectoryRead: true, Groups: []SkillGroup{
		{Name: "billing", Source: SkillFS(_InvoiceSkills)},
		{Name: "admin", Source: SkillFS(admin)},
	}}})

	everyone := _SkillEndpoint(t, server, nil)
	uris, page := _ListSkillURIs(t, _SkillSession(t, everyone, "2026-07-28"))
	assert.Contains(t, uris, "skill://ledger-close/SKILL.md", "nil SkillVisible should show every group")
	assert.Equal(t, "public", page.CacheScope)

	allowed := _SkillEndpoint(t, server, func(group string) bool { return true })
	_, page = _ListSkillURIs(t, _SkillSession(t, allowed, "2026-07-28"))
	assert.Equal(t, "private", page.CacheScope, "a filtering caller should get a private list")

	member := _SkillEndpoint(t, server, func(group string) bool { return group == "billing" })
	session := _SkillSession(t, member, "2026-07-28")
	uris, page = _ListSkillURIs(t, session)
	assert.NotContains(t, uris, "skill://ledger-close/SKILL.md", "a hidden group should not be listed")
	assert.Equal(t, "private", page.CacheScope)
	_VerifySkill(t, session, "skill://invoice-export/SKILL.md")

	for _, request := range []struct {
		method string
		hidden map[string]any
		absent map[string]any
	}{
		{skills.MethodGet, map[string]any{"uri": "skill://ledger-close/SKILL.md"}, map[string]any{"uri": "skill://ledger-open/SKILL.md"}},
		{"resources/read", map[string]any{"uri": "skill://ledger-close/SKILL.md"}, map[string]any{"uri": "skill://ledger-open/SKILL.md"}},
		{skills.MethodReadDirectory, map[string]any{"uri": "skill://ledger-close"}, map[string]any{"uri": "skill://ledger-open"}},
	} {
		hidden := _PostSkillRPC(t, member, request.method, request.hidden)
		assert.Equal(t, -32602, _RPCErrorCode(t, hidden), "%s of a hidden skill should be invalid params", request.method)
		assert.Equal(t, string(_PostSkillRPC(t, member, request.method, request.absent)), string(hidden), "%s should not tell a hidden skill from a missing one", request.method)
		assert.Zero(t, _RPCErrorCode(t, _PostSkillRPC(t, everyone, request.method, request.hidden)), "%s should serve a visible skill", request.method)
	}
}

func TestServerSkillGroupVariants(t *testing.T) {
	group := func(name string, live bool) SkillGroup {
		return SkillGroup{Name: name, Live: live, Source: SkillFS(fstest.MapFS{
			"export/SKILL.md":             {Data: []byte("---\nname: export\ndescription: Export for " + name + "\n---\n" + name)},
			"export/format.md":            {Data: []byte(name)},
			"export/" + name + "/only.md": {Data: []byte(name)},
		})}
	}

	for _, test := range []struct {
		name          string
		first, second SkillGroup
		visible       func(string) bool
		want, other   string
	}{
		{"only A", group("A", false), group("B", false), func(name string) bool { return name == "A" }, "A", "B"},
		{"only B", group("A", false), group("B", false), func(name string) bool { return name == "B" }, "B", "A"},
		{"both", group("A", false), group("B", false), func(string) bool { return true }, "A", "B"},
		{"reversed", group("B", false), group("A", false), nil, "B", "A"},
		{"live first", group("B", true), group("A", false), nil, "B", "A"},
		{"static first", group("A", false), group("B", true), nil, "A", "B"},
		{"both live", group("A", true), group("B", true), nil, "A", "B"},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := New(&mcp.Implementation{Name: "test", Version: "1"}, Options{Skills: &Skills{
				DirectoryRead: true, Groups: []SkillGroup{test.first, test.second},
			}})
			session := _SkillSession(t, _SkillEndpoint(t, server, test.visible), "2026-07-28")
			uris, page := _ListSkillURIs(t, session)
			require.Equal(t, []string{"skill://export/SKILL.md"}, uris)
			entry := _VerifySkill(t, session, uris[0])
			assert.Equal(t, "Export for "+test.want, entry.Frontmatter.Description())
			assert.Equal(t, page.Skills[0], entry)
			read, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "skill://export/format.md"})
			require.NoError(t, err)
			assert.Equal(t, test.want, read.Contents[0].Text)
			dir, err := skills.ReadDirectory(t.Context(), session, &skills.ReadDirectoryParams{URI: "skill://export"})
			require.NoError(t, err)
			var children []string
			for _, child := range dir.Resources {
				children = append(children, child.Name)
			}
			assert.ElementsMatch(t, []string{"SKILL.md", "format.md", test.want}, children)

			missing := "skill://export/" + test.other
			_, err = session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: missing + "/only.md"})
			assert.Error(t, err, "missing files must not fall through to the other group")
			_, err = skills.ReadDirectory(t.Context(), session, &skills.ReadDirectoryParams{URI: missing})
			assert.Error(t, err, "missing directories must not fall through to the other group")
		})
	}
}

func TestServerNestedSkillNames(t *testing.T) {
	const markdown = "---\nname: draft-review\ndescription: Standalone review.\n---\n"
	standalone := SkillFS(fstest.MapFS{"draft-review/SKILL.md": {Data: []byte(markdown)}})
	server := New(&mcp.Implementation{Name: "test", Version: "1"}, Options{Skills: &Skills{Groups: []SkillGroup{
		{Name: "billing", Source: SkillFS(_InvoiceSkills)},
		{Name: "review", Source: standalone},
	}}})
	all := _SkillSession(t, _SkillEndpoint(t, server, nil), "2026-07-28")
	review := _SkillSession(t, _SkillEndpoint(t, server, func(name string) bool { return name == "review" }), "2026-07-28")
	uris, _ := _ListSkillURIs(t, all)
	assert.Contains(t, uris, "skill://invoice-export/draft-review/SKILL.md")
	assert.NotContains(t, uris, "skill://draft-review/SKILL.md")
	uris, _ = _ListSkillURIs(t, review)
	require.Equal(t, []string{"skill://draft-review/SKILL.md"}, uris)
	_VerifySkill(t, review, uris[0])

	live := New(&mcp.Implementation{Name: "test", Version: "1"}, Options{Skills: &Skills{Groups: []SkillGroup{
		{Name: "billing", Live: true, Source: &_RenderedSkills{_Files: map[string]string{
			"invoice-export/SKILL.md":              string(_InvoiceSkills["invoice-export/SKILL.md"].Data),
			"invoice-export/draft-review/SKILL.md": string(_InvoiceSkills["invoice-export/draft-review/SKILL.md"].Data),
			"draft-review/SKILL.md":                markdown,
		}}},
	}}})
	session := _SkillSession(t, _SkillEndpoint(t, live, nil), "2026-07-28")
	uris, _ = _ListSkillURIs(t, session)
	assert.Equal(t, []string{"skill://draft-review/SKILL.md", "skill://invoice-export/SKILL.md"}, uris)
}

func TestServerLiveSkills(t *testing.T) {
	reports := &_RenderedSkills{_Files: map[string]string{
		"invoice-export/SKILL.md": "---\nname: invoice-export\ndescription: A live copy that a static group already owns.\n---\n",
		"parent/SKILL.md":         "---\nname: parent\ndescription: Parent report.\n---\nSee shared.\n",
		"parent/shared/SKILL.md":  "---\nname: shared\ndescription: Shared report section.\n---\nShared.\n",
		"parent/notes.md":         "Notes.\n",
		"broken/SKILL.md":         "no frontmatter\n",
	}}

	extra := &_RenderedSkills{_Files: map[string]string{
		"shared/SKILL.md":      "---\nname: shared\ndescription: A later skill whose name a nested skill owns.\n---\n",
		"broken/SKILL.md":      "---\nname: broken\ndescription: A later valid skill whose name a broken skill owns.\n---\n",
		"extra-skill/SKILL.md": "---\nname: extra-skill\ndescription: Extra report.\n---\n",
	}}

	failing := &_RenderedSkills{_PathsErr: errors.New("source unavailable")}
	server := New(&mcp.Implementation{Name: "test", Version: "1"}, Options{Skills: &Skills{Groups: []SkillGroup{
		{Name: "billing", Source: SkillFS(_InvoiceSkills)},
		{Name: "failing", Source: failing, Live: true},
		{Name: "reports", Source: reports, Live: true},
		{Name: "extra", Source: extra, Live: true},
	}}})

	endpoint := _SkillEndpoint(t, server, nil)
	session := _SkillSession(t, endpoint, "2026-07-28")
	reports._ReadCounts()
	uris, _ := _ListSkillURIs(t, session)
	assert.Equal(t, []string{
		"skill://extra-skill/SKILL.md", "skill://invoice-export/SKILL.md", "skill://invoice-export/draft-review/SKILL.md",
		"skill://item-import/SKILL.md", "skill://parent/SKILL.md", "skill://parent/shared/SKILL.md",
	}, uris, "duplicates of earlier names and broken skills should be left out")

	for name, count := range reports._ReadCounts() {
		assert.Equal(t, 1, count, "one request should read %s once", name)
	}

	for _, uri := range []string{"skill://parent/SKILL.md", "skill://parent/shared/SKILL.md", "skill://extra-skill/SKILL.md"} {
		assert.False(t, _VerifySkill(t, session, uri).Resources.IsDynamic(), "a live skill should publish digests")
	}

	static := _VerifySkill(t, session, "skill://invoice-export/SKILL.md")
	assert.Equal(t, "Export invoices to CSV.", static.Frontmatter.Description(), "a static name should not be taken by a live group")

	for _, uri := range []string{"skill://shared/SKILL.md", "skill://broken/SKILL.md"} {
		assert.Equal(t, -32602, _RPCErrorCode(t, _PostSkillRPC(t, endpoint, skills.MethodGet, map[string]any{"uri": uri})), "%s should not resolve", uri)
	}

	assert.Equal(t, -32602, _RPCErrorCode(t, _PostSkillRPC(t, endpoint, "resources/read", map[string]any{"uri": "skill://shared/SKILL.md"})),
		"a nested skill owns its name, so a later top-level skill of that name should not resolve")

	read, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "skill://broken/SKILL.md"})
	require.NoError(t, err, "the group that owns a name serves its files even when its entry is invalid")
	assert.Equal(t, "no frontmatter\n", read.Contents[0].Text, "no response should mix groups")
}

func TestServerSkillsRejectHostileURIs(t *testing.T) {
	source := &_RenderedSkills{_Files: map[string]string{"audit-report/SKILL.md": "---\nname: audit-report\ndescription: Audit report.\n---\n"}}
	server := New(&mcp.Implementation{Name: "test", Version: "1"}, Options{Skills: &Skills{DirectoryRead: true, Groups: []SkillGroup{
		{Name: "reports", Source: source, Live: true},
	}}})

	endpoint := _SkillEndpoint(t, server, nil)
	for _, uri := range []string{
		"skill://audit-report/../../etc/passwd", "skill://audit-report/%2e%2e/secret", "skill://audit-report/SKILL%2Emd",
		"skill://user@audit-report/SKILL.md", "skill://audit-report:80/SKILL.md", "skill://AUDIT-REPORT/SKILL.md",
		"skill://audit-report/SKILL.md?q=1", "skill://audit-report/SKILL.md#f", "skill://audit-report/", "skill://",
		"skill://audit-report//SKILL.md", "skill://audit-report/.hidden", "skill:audit-report/SKILL.md", "file:///etc/passwd",
	} {
		for _, method := range []string{"resources/read", skills.MethodGet, skills.MethodReadDirectory} {
			assert.Equal(t, -32602, _RPCErrorCode(t, _PostSkillRPC(t, endpoint, method, map[string]any{"uri": uri})), "%s %q", method, uri)
		}
	}

	assert.Empty(t, source._ReadCounts(), "no hostile URI should reach the source")
}

func TestServerLiveSkillsShareCallBudget(t *testing.T) {
	source := &_RenderedSkills{_Files: map[string]string{"audit-report/SKILL.md": "---\nname: audit-report\ndescription: Audit report.\n---\n"}}
	live := New(&mcp.Implementation{Name: "test", Version: "1"}, Options{MaxConcurrentCalls: 1, Skills: &Skills{DirectoryRead: true, Groups: []SkillGroup{
		{Name: "reports", Source: source, Live: true},
	}}})
	endpoint := _SkillEndpoint(t, live, nil)
	file := map[string]any{"uri": "skill://audit-report/SKILL.md"}
	for method, params := range map[string]map[string]any{
		skills.MethodList: {}, skills.MethodGet: file, "resources/read": file, skills.MethodReadDirectory: {"uri": "skill://audit-report"},
	} {
		live._InFlight <- struct{}{}
		assert.NotZero(t, _RPCErrorCode(t, _PostSkillRPC(t, endpoint, method, params)), method)
		<-live._InFlight
		assert.Zero(t, _RPCErrorCode(t, _PostSkillRPC(t, endpoint, method, params)), method)
	}
	source._Panic = true
	body := _PostSkillRPC(t, endpoint, "resources/read", file)
	assert.NotZero(t, _RPCErrorCode(t, body))
	assert.Contains(t, string(body), "internal_error")
	assert.NotContains(t, string(body), "private source failure")
	source._Panic = false
	assert.Zero(t, _RPCErrorCode(t, _PostSkillRPC(t, endpoint, "resources/read", file)))

	static := New(&mcp.Implementation{Name: "test", Version: "1"}, Options{MaxConcurrentCalls: 1, Skills: &Skills{Groups: []SkillGroup{
		{Name: "billing", Source: SkillFS(_InvoiceSkills)},
	}}})

	static._InFlight <- struct{}{}
	assert.Zero(t, _RPCErrorCode(t, _PostSkillRPC(t, _SkillEndpoint(t, static, nil), skills.MethodList, map[string]any{})), "static skills should not use the call budget")
}

func TestNewRejectsInvalidSkills(t *testing.T) {
	skill := func(frontmatter string) (file *fstest.MapFile) {
		return &fstest.MapFile{Data: []byte("---\n" + frontmatter + "\n---\nBody.\n")}
	}

	valid := "name: invoice-export\ndescription: Export invoices."
	many := fstest.MapFS{"invoice-export/SKILL.md": skill(valid)}
	for index := range 512 {
		many["invoice-export/references/"+strings.Repeat("a", 1+index/26)+string(rune('a'+index%26))+".md"] = &fstest.MapFile{Data: []byte("x")}
	}

	for name, options := range map[string]Options{
		"no group":            {Skills: &Skills{}},
		"unnamed group":       {Skills: &Skills{Groups: []SkillGroup{{Source: SkillFS(_InvoiceSkills)}}}},
		"duplicate group":     {Skills: &Skills{Groups: []SkillGroup{{Name: "a", Source: SkillFS(_InvoiceSkills)}, {Name: "a", Source: SkillFS(fstest.MapFS{"item-export/SKILL.md": skill("name: item-export\ndescription: Export items.")})}}}},
		"nil source":          {Skills: &Skills{Groups: []SkillGroup{{Name: "a"}}}},
		"negative TTL":        {Skills: &Skills{Groups: []SkillGroup{{Name: "a", Source: SkillFS(_InvoiceSkills), TTL: -time.Second}}}},
		"empty group":         {Skills: &Skills{Groups: []SkillGroup{{Name: "a", Source: SkillFS(fstest.MapFS{})}}}},
		"root SKILL.md":       {Skills: &Skills{Groups: []SkillGroup{{Name: "a", Source: SkillFS(fstest.MapFS{"SKILL.md": skill(valid)})}}}},
		"invalid skill name":  {Skills: &Skills{Groups: []SkillGroup{{Name: "a", Source: SkillFS(fstest.MapFS{"Invoice_Export/SKILL.md": skill("name: Invoice_Export\ndescription: Export.")})}}}},
		"invalid nested name": {Skills: &Skills{Groups: []SkillGroup{{Name: "a", Source: SkillFS(fstest.MapFS{"invoice-export/SKILL.md": skill(valid), "invoice-export/Draft/SKILL.md": skill("name: Draft\ndescription: Draft.")})}}}},
		"file outside skills": {Skills: &Skills{Groups: []SkillGroup{{Name: "a", Source: SkillFS(fstest.MapFS{"invoice-export/SKILL.md": skill(valid), "notes/readme.md": {Data: []byte("x")}})}}}},
		"duplicate within group": {Skills: &Skills{Groups: []SkillGroup{
			{Name: "a", Source: SkillFS(fstest.MapFS{
				"invoice-export/SKILL.md":             skill(valid),
				"item-import/SKILL.md":                skill("name: item-import\ndescription: Import."),
				"item-import/invoice-export/SKILL.md": skill(valid),
			})},
		}}},
		"name mismatch":       {Skills: &Skills{Groups: []SkillGroup{{Name: "a", Source: SkillFS(fstest.MapFS{"invoice-export/SKILL.md": skill("name: item-export\ndescription: Export.")})}}}},
		"missing description": {Skills: &Skills{Groups: []SkillGroup{{Name: "a", Source: SkillFS(fstest.MapFS{"invoice-export/SKILL.md": skill("name: invoice-export")})}}}},
		"invalid YAML":        {Skills: &Skills{Groups: []SkillGroup{{Name: "a", Source: SkillFS(fstest.MapFS{"invoice-export/SKILL.md": skill("name: [invoice-export")})}}}},
		"symlink":             {Skills: &Skills{Groups: []SkillGroup{{Name: "a", Source: SkillFS(fstest.MapFS{"invoice-export/SKILL.md": skill(valid), "invoice-export/link.md": {Data: []byte("invoice-export/SKILL.md"), Mode: fs.ModeSymlink}})}}}},
		"too many files":      {Skills: &Skills{Groups: []SkillGroup{{Name: "a", Source: SkillFS(many)}}}},
		"read over response":  {MaxResponseBytes: 512, Skills: &Skills{Groups: []SkillGroup{{Name: "a", Source: SkillFS(fstest.MapFS{"invoice-export/SKILL.md": skill(valid), "invoice-export/data.txt": {Data: bytes.Repeat([]byte("x"), 1024)}})}}}},
		"source error":        {Skills: &Skills{Groups: []SkillGroup{{Name: "a", Source: &_RenderedSkills{_PathsErr: errors.New("unavailable")}}}}},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Panics(t, func() { New(&mcp.Implementation{Name: "test", Version: "1"}, options) })
		})
	}
}

func TestServerLiveSkillReadFailure(t *testing.T) {
	source := &_RenderedSkills{_Missing: "parent/child/data", _Files: map[string]string{
		"parent/SKILL.md":       "---\nname: parent\ndescription: Parent.\n---\n",
		"parent/child/SKILL.md": "---\nname: child\ndescription: Child.\n---\n",
		"parent/child/data":     "temporarily unavailable",
	}}
	server := New(&mcp.Implementation{Name: "test", Version: "1"}, Options{Skills: &Skills{Groups: []SkillGroup{{Name: "reports", Source: source, Live: true}}}})
	session := _SkillSession(t, _SkillEndpoint(t, server, nil), "2026-07-28")
	uris, _ := _ListSkillURIs(t, session)
	assert.Empty(t, uris, "a failed resource invalidates both manifests")
	assert.Equal(t, 1, source._ReadCounts()[source._Missing])
	source._Missing = ""
	uris, _ = _ListSkillURIs(t, session)
	assert.Len(t, uris, 2, "a later request should retry")
}

func TestServerLiveSkillAccess(t *testing.T) {
	source := &_RenderedSkills{_Files: map[string]string{
		"report/SKILL.md": "---\nname: report\ndescription: Report.\n---\n",
		"report/data":     "original",
	}}
	server := New(&mcp.Implementation{Name: "test", Version: "1"}, Options{Skills: &Skills{DirectoryRead: true, Groups: []SkillGroup{
		{Name: "reports", Source: source, Live: true, TTL: time.Minute},
	}}})
	endpoint := _SkillEndpoint(t, server, func(group string) bool { return group == "reports" })
	session := _SkillSession(t, endpoint, "2026-07-28")
	ctx := t.Context()
	get, err := skills.Get(ctx, session, &skills.GetSkillParams{URI: "skill://report/SKILL.md"})
	require.NoError(t, err)
	directory, err := skills.ReadDirectory(ctx, session, &skills.ReadDirectoryParams{URI: "skill://report"})
	require.NoError(t, err)
	source._ReadCounts()
	params := &mcp.ReadResourceParams{URI: "skill://report/data"}
	read, err := session.ReadResource(ctx, params)
	require.NoError(t, err)
	for _, cache := range []mcp.Cacheable{get.Cacheable, directory.Cacheable, read.Cacheable} {
		assert.Equal(t, mcp.Cacheable{TTLMs: 60000, CacheScope: "private"}, cache)
	}
	assert.Equal(t, map[string]int{"report/data": 1}, source._ReadCounts())
	assert.NoError(t, skills.VerifyResource(get.Skill, params.URI, []byte(read.Contents[0].Text)))
	delete(source._Files, "report/data")

	// A new session bypasses the previous read’s one-minute client cache.
	_, err = _SkillSession(t, endpoint, "2026-07-28").ReadResource(ctx, params)
	require.Error(t, err)
	assert.Empty(t, source._ReadCounts(), "a removed path must not reach Read")
	assert.Equal(t, -32602, _RPCErrorCode(t, _PostSkillRPC(t, endpoint, skills.MethodReadDirectory, map[string]any{"uri": "skill://report", "cursor": "next"})))
}

func TestServerLiveSkillFileConflict(t *testing.T) {
	source := &_RenderedSkills{_Files: map[string]string{
		"report/SKILL.md":      "---\nname: report\ndescription: Report.\n---\n",
		"report/data":          "file",
		"report/data/SKILL.md": "---\nname: data\ndescription: Data.\n---\n",
		"report/data/sub/file": "unreachable",
	}}
	server := New(&mcp.Implementation{Name: "test", Version: "1"}, Options{Skills: &Skills{DirectoryRead: true, Groups: []SkillGroup{{Name: "reports", Source: source, Live: true}}}})
	session := _SkillSession(t, _SkillEndpoint(t, server, nil), "2026-07-28")
	uris, page := _ListSkillURIs(t, session)
	require.Equal(t, []string{"skill://report/SKILL.md"}, uris)
	files, _ := page.Skills[0].Resources.List()
	assert.Len(t, files, 2)
	_, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "skill://report/data/sub/file"})
	assert.Error(t, err)
	assert.Zero(t, source._ReadCounts()["report/data/sub/file"])
	directory, err := skills.ReadDirectory(t.Context(), session, &skills.ReadDirectoryParams{URI: "skill://report"})
	require.NoError(t, err)
	require.Len(t, directory.Resources, 2)
	assert.Equal(t, "skill://report/data", directory.Resources[1].URI)
	assert.Empty(t, directory.Resources[1].MIMEType)
}
