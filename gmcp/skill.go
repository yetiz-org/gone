package gmcp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/extensions/skills"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	kklogger "github.com/yetiz-org/goth-kklogger"
	"go.yaml.in/yaml/v3"
)

// Skills configures the MCP Skills extension. Different groups may publish independent versions of a skill.
// The first visible group declaring a name supplies the whole skill, including all its files.
type Skills struct {
	Groups        []SkillGroup
	DirectoryRead bool
}

// SkillGroup associates a source with an internal visibility key and a cache lifetime.
type SkillGroup struct {
	Name   string
	Source SkillSource
	TTL    time.Duration
	// Live reads the source on each request. Otherwise New validates and snapshots it once.
	Live bool
}

// SkillSource exposes slash-separated file paths relative to the group root.
// Each top-level directory contains a SKILL.md. Live sources must support concurrent calls.
type SkillSource interface {
	Paths(ctx context.Context) (paths []string, err error)
	Read(ctx context.Context, name string) (data []byte, err error)
}

type _SkillFS struct{ _Root fs.FS }

// SkillFS adapts a trusted filesystem of skill directories, skipping dot files and directories.
func SkillFS(root fs.FS) (source SkillSource) {
	if root == nil {
		panic("gmcp: SkillFS needs a filesystem")
	}
	return &_SkillFS{_Root: root}
}

func (f *_SkillFS) Paths(ctx context.Context) (paths []string, err error) {
	err = fs.WalkDir(f._Root, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if name != "." && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fs.ErrInvalid
		}
		paths = append(paths, name)
		return nil
	})
	return paths, err
}

func (f *_SkillFS) Read(ctx context.Context, name string) (data []byte, err error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return fs.ReadFile(f._Root, name)
}

const _SkillPrefix = "skill://"

var (
	_SkillPath    = regexp.MustCompile(`^[\pL\pN_~-][\pL\pN._~-]*(/[\pL\pN_~-][\pL\pN._~-]*)*$`)
	_SkillName    = regexp.MustCompile(`^[\pL\pN]+(-[\pL\pN]+)*$`)
	_InvalidSkill = &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "Invalid skill request."}
)

func (s *Server) _RegisterSkills(config *Skills) {
	if len(config.Groups) == 0 {
		panic("gmcp: skills need at least one group")
	}
	catalog := &_SkillCatalog{}
	names := map[string]bool{}
	for _, group := range config.Groups {
		if strings.TrimSpace(group.Name) == "" || names[group.Name] || group.Source == nil || group.TTL < 0 || group.TTL.Milliseconds() > int64(^uint(0)>>1) {
			panic(fmt.Sprintf("gmcp: invalid skill group %q", group.Name))
		}
		names[group.Name] = true
		snapshot := &_SkillSnapshot{_Group: group}
		if group.Live {
			s._LiveSkills = true
		} else {
			snapshot._Index(context.Background())
			for _, dir := range snapshot._Dirs {
				snapshot._Entry(context.Background(), dir)
			}
			for _, file := range snapshot._Files {
				result := &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{file}, Cacheable: snapshot._Cache(true)}
				if _, err := s._EncodeOutput(result, s._Options.MaxResponseBytes); err != nil {
					panic("gmcp: skill resource exceeds response limit: " + file.URI)
				}
			}
		}
		catalog._Groups = append(catalog._Groups, snapshot)
	}
	handlers := &skills.Handlers{List: catalog._List, Get: catalog._Get}
	if config.DirectoryRead {
		handlers.ReadDirectory = catalog._Directory
	}
	if err := skills.AddHandlers(s._SDK, handlers, nil); err != nil {
		panic(err)
	}
	s._SDK.AddReceivingMiddleware(catalog._ReadMiddleware)
}

// A static snapshot is immutable after New. Live snapshots belong to a single request.
type _SkillSnapshot struct {
	_Group   SkillGroup
	_Paths   []string
	_Files   map[string]*mcp.ResourceContents
	_Dirs    []string
	_Entries map[string]*skills.Skill
}

func (s *_SkillSnapshot) _Reject(name, reason string) {
	if !s._Group.Live {
		panic(fmt.Sprintf("gmcp: skill group %q path %q: %s", s._Group.Name, name, reason))
	}
	kklogger.WarnJ("gmcp:SkillSnapshot.Load#skip!invalid", map[string]any{"group": s._Group.Name, "path": name, "reason": reason})
}

func (s *_SkillSnapshot) _Index(ctx context.Context) {
	paths, err := s._Group.Source.Paths(ctx)
	if err != nil || len(paths) == 0 {
		s._Reject("", "empty or unavailable source")
		return
	}
	s._Files = map[string]*mcp.ResourceContents{}
	listed := make(map[string]bool, len(paths))
	s._Entries = map[string]*skills.Skill{}
	for _, file := range paths {
		if listed[file] || !_SkillPath.MatchString(file) || !strings.Contains(file, "/") {
			s._Reject(file, "invalid or duplicate path")
			continue
		}
		listed[file] = true
	}

files:
	for file := range listed {
		root, _, _ := strings.Cut(file, "/")
		if !listed[root+"/SKILL.md"] {
			s._Reject(file, "missing top-level SKILL.md")
			continue
		}
		for dir := path.Dir(file); dir != "."; dir = path.Dir(dir) {
			if listed[dir] {
				s._Reject(file, "file used as directory")
				continue files
			}
		}

		s._Paths = append(s._Paths, file)
		if dir, ok := strings.CutSuffix(file, "/SKILL.md"); ok {
			name := path.Base(dir)
			if !_SkillName.MatchString(name) || strings.ToLower(name) != name || utf8.RuneCountInString(name) > 64 {
				s._Reject(file, "invalid skill name")
				continue
			}
			s._Dirs = append(s._Dirs, dir)
		}
	}
	slices.Sort(s._Paths)
	slices.Sort(s._Dirs)

	names := map[string]bool{}
	s._Dirs = slices.DeleteFunc(s._Dirs, func(dir string) bool {
		name := path.Base(dir)
		if names[name] {
			s._Reject(dir, "duplicate skill name")
			return true
		}
		names[name] = true
		return false
	})
}

func (s *_SkillSnapshot) _Read(ctx context.Context, name string) (file *mcp.ResourceContents) {
	file, ok := s._Files[name]
	if ok || ctx.Err() != nil {
		return file
	}
	data, err := s._Group.Source.Read(ctx, name)
	if err != nil {
		s._Files[name] = nil
		s._Reject(name, "read failed")
		return nil
	}
	file = &mcp.ResourceContents{URI: _SkillPrefix + name}
	if utf8.Valid(data) {
		file.Text = string(data)
	} else {
		file.Blob = bytes.Clone(data)
	}
	s._Files[name] = file
	return file
}

func (s *_SkillSnapshot) _Entry(ctx context.Context, dir string) (entry *skills.Skill) {
	if entry, ok := s._Entries[dir]; ok {
		return entry
	}
	limits := skills.BaselineLimits()
	prefix := dir + "/"
	start, _ := slices.BinarySearch(s._Paths, prefix)
	end := start
	for end < len(s._Paths) && strings.HasPrefix(s._Paths[end], prefix) {
		end++
		if end-start > limits.MaxResourcesPerSkill {
			s._Reject(dir, "too many files")
			return nil
		}
	}
	files := s._Paths[start:end]
	resources := make([]*skills.Resource, 0, len(files))
	var markdown []byte
	var total int64
	for _, name := range files {
		file := s._Read(ctx, name)
		if file == nil {
			return nil
		}
		data := file.Blob
		if data == nil {
			data = []byte(file.Text)
		}
		size := int64(len(data))
		total += size
		if total > limits.MaxTotalSize {
			s._Reject(dir, "skill too large")
			return nil
		}
		if name == dir+"/SKILL.md" {
			markdown = data
		}
		resources = append(resources, &skills.Resource{URI: file.URI, Size: size, Digest: fmt.Sprintf("sha256:%x", sha256.Sum256(data))})
	}
	entry = &skills.Skill{URI: _SkillPrefix + dir + "/SKILL.md", Resources: skills.StaticResources(resources...)}
	entry.Frontmatter = s._Frontmatter(markdown)
	if skills.VerifySkillMD(entry, markdown) != nil {
		s._Reject(dir, "invalid SKILL.md")
		return nil
	}
	s._Entries[dir] = entry
	return entry
}

// The SDK verifies but does not expose its YAML parser. Keep date scalars in their original spelling.
func (s *_SkillSnapshot) _Frontmatter(data []byte) (fields map[string]any) {
	body, ok := bytes.CutPrefix(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")), []byte("---\n"))
	if !ok {
		return nil
	}
	header, _, ok := bytes.Cut(body, []byte("\n---\n"))
	if !ok {
		header, ok = bytes.CutSuffix(body, []byte("\n---"))
	}
	var doc yaml.Node
	if !ok || yaml.Unmarshal(header, &doc) != nil {
		return nil
	}
	var preserve func(*yaml.Node)
	preserve = func(n *yaml.Node) {
		if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!timestamp" {
			n.Tag = "!!str"
		}
		for _, child := range n.Content {
			preserve(child)
		}
	}
	preserve(&doc)
	if doc.Decode(&fields) != nil {
		return nil
	}
	return fields
}

func (s *_SkillSnapshot) _Cache(private bool) (cache mcp.Cacheable) {
	cache = mcp.Cacheable{TTLMs: int(s._Group.TTL.Milliseconds()), CacheScope: "public"}
	if private {
		cache.CacheScope = "private"
	}
	return cache
}

// Resolve names from visible paths before reading content. An invalid entry cannot expose a later
// group's files under the same name, and a nested skill reserves its own name too.
type _SkillView struct {
	_Owners  map[string]*_SkillSnapshot
	_Cache   mcp.Cacheable
	_Private bool
}

type _SkillCatalog struct {
	_Groups []*_SkillSnapshot
}

func (c *_SkillCatalog) _View(ctx context.Context) (view _SkillView) {
	caller := ctx.Value(_CallerKey{}).(*Caller)
	view._Private = caller.SkillVisible != nil
	view._Owners = map[string]*_SkillSnapshot{}
	first := true
	names := map[string]bool{}
	for _, snapshot := range c._Groups {
		group := snapshot._Group
		if ctx.Err() != nil {
			break
		}
		if view._Private && !caller.SkillVisible(group.Name) {
			continue
		}
		cache := snapshot._Cache(view._Private)
		if first || cache.TTLMs < view._Cache.TTLMs {
			view._Cache = cache
		}
		first = false
		if group.Live {
			snapshot = &_SkillSnapshot{_Group: group}
			snapshot._Index(ctx)
		}
		for _, dir := range snapshot._Dirs {
			root, _, nested := strings.Cut(dir, "/")
			name := path.Base(dir)
			if names[name] || nested && view._Owners[root] != snapshot {
				continue
			}
			names[name] = true
			view._Owners[dir] = snapshot
		}
	}
	if first && view._Private {
		view._Cache.CacheScope = "private"
	}
	return view
}

func (c *_SkillCatalog) _List(ctx context.Context, req *skills.ListSkillsRequest) (result *skills.ListSkillsResult, err error) {
	if req.Params.Cursor != "" {
		return nil, _InvalidSkill
	}
	view := c._View(ctx)
	result = &skills.ListSkillsResult{Cacheable: view._Cache}
	for _, dir := range slices.Sorted(maps.Keys(view._Owners)) {
		if entry := view._Owners[dir]._Entry(ctx, dir); entry != nil {
			result.Skills = append(result.Skills, entry)
		}
	}
	return result, ctx.Err()
}

func (c *_SkillCatalog) _Get(ctx context.Context, req *skills.GetSkillRequest) (result *skills.GetSkillResult, err error) {
	uri, ok := strings.CutPrefix(req.Params.URI, _SkillPrefix)
	dir, valid := strings.CutSuffix(uri, "/SKILL.md")
	if !ok || !valid || !_SkillPath.MatchString(dir) {
		return nil, _InvalidSkill
	}
	view := c._View(ctx)
	owner := view._Owners[dir]
	if owner == nil {
		return nil, _InvalidSkill
	}
	entry := owner._Entry(ctx, dir)
	if entry == nil {
		return nil, _InvalidSkill
	}
	return &skills.GetSkillResult{Skill: entry, Cacheable: owner._Cache(view._Private)}, nil
}

func (c *_SkillCatalog) _Resolve(ctx context.Context, uri string) (owner *_SkillSnapshot, name string, cache mcp.Cacheable) {
	name, ok := strings.CutPrefix(uri, _SkillPrefix)
	if !ok || !_SkillPath.MatchString(name) {
		return nil, "", cache
	}
	root, _, _ := strings.Cut(name, "/")
	view := c._View(ctx)
	owner = view._Owners[root]
	if owner != nil {
		cache = owner._Cache(view._Private)
	}
	return owner, name, cache
}

func (c *_SkillCatalog) _ReadMiddleware(next mcp.MethodHandler) (handler mcp.MethodHandler) {
	return func(ctx context.Context, method string, req mcp.Request) (result mcp.Result, err error) {
		if method != "resources/read" {
			return next(ctx, method, req)
		}
		request := req.(*mcp.ReadResourceRequest)
		if request.Params == nil {
			return nil, _InvalidSkill
		}
		owner, name, cache := c._Resolve(ctx, request.Params.URI)
		if owner == nil {
			return nil, _InvalidSkill
		}
		if _, listed := slices.BinarySearch(owner._Paths, name); !listed {
			return nil, _InvalidSkill
		}
		file := owner._Read(ctx, name)
		if file == nil {
			return nil, _InvalidSkill
		}
		return &mcp.ReadResourceResult{Cacheable: cache, Contents: []*mcp.ResourceContents{file}}, nil
	}
}

func (c *_SkillCatalog) _Directory(ctx context.Context, req *skills.ReadDirectoryRequest) (result *skills.ReadDirectoryResult, err error) {
	if req.Params.Cursor != "" {
		return nil, _InvalidSkill
	}
	owner, dir, cache := c._Resolve(ctx, req.Params.URI)
	if owner == nil {
		return nil, _InvalidSkill
	}
	children := map[string]*mcp.Resource{}
	for _, file := range owner._Paths {
		rel, ok := strings.CutPrefix(file, dir+"/")
		if !ok {
			continue
		}
		child, _, nested := strings.Cut(rel, "/")
		mime := ""
		if nested {
			mime = "inode/directory"
		}
		if children[child] != nil {
			continue
		}
		children[child] = &mcp.Resource{Name: child, URI: req.Params.URI + "/" + child, MIMEType: mime}
	}
	if len(children) == 0 {
		return nil, _InvalidSkill
	}
	result = &skills.ReadDirectoryResult{Cacheable: cache}
	for _, name := range slices.Sorted(maps.Keys(children)) {
		result.Resources = append(result.Resources, children[name])
	}
	return result, nil
}
