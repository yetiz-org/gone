package ghttp

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
)

// skipHandlerRegister, when set to a non-zero value, instructs SetEndpoint
// to skip calling HandlerTask.Register on each registered handler.
//
// Spec/documentation tooling (goai) flips this on so that handlers whose
// Register() boots a database, cache, or other live resource can be walked
// in environments where those resources are unavailable. The flag is opt-in
// — production code paths must leave it at zero.
var skipHandlerRegister int32

// SetSkipHandlerRegister toggles the global skip flag. Returns the previous
// value so callers can restore it.
func SetSkipHandlerRegister(skip bool) bool {
	var newVal int32
	if skip {
		newVal = 1
	}

	prev := atomic.SwapInt32(&skipHandlerRegister, newVal)

	return prev != 0
}

// SkipHandlerRegister reports whether handler registration is currently
// being skipped.
func SkipHandlerRegister() bool {
	return atomic.LoadInt32(&skipHandlerRegister) != 0
}

type _SimpleNode struct {
	_Node
}

// _SimpleNodeWrapper wraps a node with custom parameter name for specific route context
type _SimpleNodeWrapper struct {
	RouteNode
	customName    string
	paramKey      string
	wrappedParent RouteNode
}

func (w *_SimpleNodeWrapper) Name() string {
	return w.customName
}

func (w *_SimpleNodeWrapper) Parent() RouteNode {
	if w.wrappedParent != nil {
		return w.wrappedParent
	}
	return w.RouteNode.Parent()
}

func (n *_SimpleNode) path() string {
	rtn := ""
	var current RouteNode = n
	if current.RouteType() == RouteTypeRootEndPoint {
		return "/"
	}

	for {
		switch current.RouteType() {
		case RouteTypeRootEndPoint:
			rtn = fmt.Sprintf("/%s", rtn)
		case RouteTypeEndPoint:
			rtn = fmt.Sprintf("%s/:%s/%s", current.Name(), current.Name(), rtn)
		case RouteTypeRecursiveEndPoint:
			rtn = fmt.Sprintf("%s/%s*", current.Name(), rtn)
		case RouteTypeGroup:
			rtn = fmt.Sprintf("%s/%s", current.Name(), rtn)
		}

		if current.Parent() == nil {
			break
		}

		current = current.Parent()
	}

	return strings.TrimRight(rtn, "/")
}

// endpointParamMapping stores custom parameter names for a specific endpoint path.
// nodeToParamKey is the fully-assembled "[gone-http]<name>" or "[gone-http]p:<name>"
// string, resolved once at registration so the router hot path avoids fmt.Sprintf.
type endpointParamMapping struct {
	node            RouteNode
	nodeToParamName map[string]string
	nodeToParamKey  map[string]string
}

type SimpleRoute struct {
	root             RouteNode
	endpointMappings map[string]*endpointParamMapping // Key is the normalized endpoint path
	endpointPaths    map[RouteNode]string
	endpointPatterns map[string]struct{}
}

func NewSimpleRoute() *SimpleRoute {
	return &SimpleRoute{
		root: &_SimpleNode{
			_Node: _Node{
				parent:    nil,
				name:      "",
				paramKey:  defaultParamKey(""),
				resources: map[string]RouteNode{},
				routeType: RouteTypeRootEndPoint,
			},
		},
		endpointMappings: make(map[string]*endpointParamMapping),
		endpointPaths:    make(map[RouteNode]string),
		endpointPatterns: make(map[string]struct{}),
	}
}

func (r *SimpleRoute) traverse(node RouteNode, result map[string]int) {
	if len(node.Resources()) > 0 {
		for _, n := range node.Resources() {
			r.traverse(n, result)
		}
	}

	switch node.RouteType() {
	case RouteTypeRootEndPoint, RouteTypeEndPoint:
		result[node.(*_SimpleNode).path()] = 1
	case RouteTypeRecursiveEndPoint:
		result[node.(*_SimpleNode).path()] = 1
	}
}

func (r *SimpleRoute) String() string {
	traverse := map[string]int{}
	r.traverse(r.root, traverse)
	var paths []string
	for path := range traverse {
		paths = append(paths, path)
	}

	slices.Sort(paths)
	marshal, _ := json.Marshal(paths)
	return string(marshal)
}

// RouteEntries returns the endpoint nodes registered in the route tree.
func (r *SimpleRoute) RouteEntries() []RouteEntry {
	if r.root == nil {
		return nil
	}

	var entries []RouteEntry
	var walk func(node RouteNode)
	walk = func(node RouteNode) {
		switch node.RouteType() {
		case RouteTypeRootEndPoint, RouteTypeEndPoint, RouteTypeRecursiveEndPoint:
			path := routeNodePath(node)
			if stored, ok := r.endpointPaths[node]; ok {
				path = stored
			}
			entries = append(entries, RouteEntry{Path: path, Node: node})
		}

		names := make([]string, 0, len(node.Resources()))
		for name := range node.Resources() {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			walk(node.Resources()[name])
		}
	}

	walk(r.root)
	slices.SortFunc(entries, func(a RouteEntry, b RouteEntry) int {
		return strings.Compare(a.Path, b.Path)
	})
	return entries
}

func (r *SimpleRoute) SetRoot(handler HandlerTask, acceptances ...Acceptance) *SimpleRoute {
	r.panicOnDuplicateEndpoint("/")
	r.root.(*_SimpleNode).handler = handler
	r.setEndpointAcceptances(r.root, acceptances)
	r.endpointPaths[r.root] = "/"
	return r
}

func (r *SimpleRoute) SetGroup(path string, acceptances ...Acceptance) *SimpleRoute {
	path = strings.TrimLeft(strings.TrimRight(path, "/"), "/")
	if path == "" {
		r.appendGroupAcceptances(r.root, acceptances)
		return r
	}

	current := r.root
	parts := strings.Split(path, "/")
	partsLen := len(parts)
	for idx, part := range parts {
		// Skip parameter placeholders (both :param and {param} syntax)
		if isParamPlaceholder(part) {
			continue
		}

		if v, f := current.Resources()[part]; f {
			current = v
			if idx+1 == partsLen {
				r.appendGroupAcceptances(current, acceptances)
			}
		} else {
			node := &_SimpleNode{
				_Node: _Node{
					parent:    current,
					name:      part,
					paramKey:  defaultParamKey(part),
					resources: map[string]RouteNode{},
					routeType: RouteTypeGroup,
				},
			}

			if idx+1 == partsLen {
				r.appendGroupAcceptances(node, acceptances)
			}

			current.Resources()[part] = node
			current = node
		}
	}

	return r
}

func (r *SimpleRoute) SetEndpoint(path string, handler HandlerTask, acceptances ...Acceptance) (route *SimpleRoute) {
	path = strings.TrimLeft(strings.TrimRight(path, "/"), "/")
	if path == "" {
		r.panicOnDuplicateEndpoint("/")
		r.root.(*_SimpleNode).handler = handler
		r.setEndpointAcceptances(r.root, acceptances)
		r.endpointPaths[r.root] = "/"
		return r
	}

	current := r.root
	parts := strings.Split(path, "/")
	partsLen := len(parts)

	mapping := &endpointParamMapping{
		nodeToParamName: make(map[string]string),
		nodeToParamKey:  make(map[string]string),
	}
	hasCustomParams := false

	for idx, part := range parts {
		paramName := extractParamName(part)
		if paramName != "" {
			isBraceParam := strings.HasPrefix(part, "{") && strings.HasSuffix(part, "}")

			// Brace syntax always uses explicit param name; colon syntax keeps _id requirement
			if isBraceParam {
				nodeName := current.(*_SimpleNode).name
				mapping.nodeToParamName[nodeName] = paramName
				mapping.nodeToParamKey[nodeName] = "[gone-http]p:" + paramName
				hasCustomParams = true
			} else if strings.HasSuffix(paramName, "_id") {
				nodeName := current.(*_SimpleNode).name
				mapping.nodeToParamName[nodeName] = paramName
				mapping.nodeToParamKey[nodeName] = "[gone-http]" + paramName
				hasCustomParams = true
			}

			current.(*_SimpleNode).routeType = RouteTypeEndPoint
			if idx+1 == partsLen {
				r.panicOnDuplicateEndpoint(path)
				current.(*_SimpleNode).handler = handler
				r.setEndpointAcceptances(current, acceptances)
				r.endpointPaths[current] = "/" + path
			}

			continue
		}

		if part == "*" {
			r.panicOnDuplicateEndpoint(path)
			if wildcardNode, ok := current.Resources()["*"]; ok {
				wildcardNode.(*_SimpleNode).routeType = RouteTypeRecursiveEndPoint
				wildcardNode.(*_SimpleNode).handler = handler
				r.setEndpointAcceptances(wildcardNode, acceptances)
				r.endpointPaths[wildcardNode] = "/" + path
				return r
			}

			wildcardNode := r.newSimpleNode(current, "*", RouteTypeRecursiveEndPoint)
			wildcardNode.handler = handler
			r.setEndpointAcceptances(wildcardNode, acceptances)
			current.Resources()["*"] = wildcardNode
			r.endpointPaths[wildcardNode] = "/" + path
			return r
		}

		if v, f := current.Resources()[part]; f {
			current = v
			if idx+1 == partsLen {
				r.panicOnDuplicateEndpoint(path)
				if current.RouteType() == RouteTypeGroup {
					current.(*_SimpleNode).routeType = RouteTypeEndPoint
					current.(*_SimpleNode).handler = handler
					r.setEndpointAcceptances(current, acceptances)
					r.endpointPaths[current] = "/" + path
				}
			}
		} else {
			node := r.newSimpleNode(current, part, RouteTypeGroup)

			if idx+1 == partsLen {
				r.panicOnDuplicateEndpoint(path)
				node.routeType = RouteTypeEndPoint
				node.handler = handler
				r.setEndpointAcceptances(node, acceptances)
				r.endpointPaths[node] = "/" + path
			}

			current.Resources()[part] = node
			current = node
			if idx+1 == partsLen {
				r.endpointPaths[current] = "/" + path
			}
		}
	}

	if hasCustomParams {
		mapping.node = current
		r.endpointMappings[path] = mapping
	}

	if current.RouteType() != RouteTypeGroup {
		r.endpointPaths[current] = "/" + path
	}

	if handler != nil && !SkipHandlerRegister() {
		handler.Register()
	}

	return r
}

func (r *SimpleRoute) newSimpleNode(parent RouteNode, name string, routeType RouteType) *_SimpleNode {
	return &_SimpleNode{
		_Node: _Node{
			parent:    parent,
			name:      name,
			paramKey:  defaultParamKey(name),
			resources: map[string]RouteNode{},
			routeType: routeType,
		},
	}
}

func (r *SimpleRoute) panicOnDuplicateEndpoint(path string) {
	key := canonicalEndpointPattern(path)
	if _, ok := r.endpointPatterns[key]; ok {
		panic(fmt.Sprintf("ghttp: duplicate endpoint %q", path))
	}

	r.endpointPatterns[key] = struct{}{}
}

func canonicalEndpointPattern(path string) string {
	path = strings.TrimLeft(strings.TrimRight(path, "/"), "/")
	if path == "" {
		return "/"
	}

	parts := strings.Split(path, "/")
	for i, part := range parts {
		if isParamPlaceholder(part) {
			parts[i] = ":"
		}
	}
	return strings.Join(parts, "/")
}

func (r *SimpleRoute) appendGroupAcceptances(node RouteNode, acceptances []Acceptance) {
	routeNodeCore(node).appendGroupAcceptances(acceptances)
}

func (r *SimpleRoute) setEndpointAcceptances(node RouteNode, acceptances []Acceptance) {
	routeNodeCore(node).setEndpointAcceptances(acceptances)
}

func (r *SimpleRoute) FindNode(path string) RouteNode {
	routeNode, _, _ := r.RouteNode(path)
	return routeNode
}

func (r *SimpleRoute) RouteNode(path string) (node RouteNode, parameters map[string]any, isLast bool) {
	path = strings.TrimLeft(strings.TrimRight(path, "/"), "/")
	params := map[string]any{}
	if path == "" {
		return r.root, nil, true
	}

	parts := strings.Split(path, "/")
	nodeLens := len(parts)
	current := r.root
	next := r.root
	defer func() {
		if node == nil {
			return
		}

		mapping := r.findBestMatchingMapping(node, parts)
		if mapping == nil {
			return
		}

		node = r.wrapNodeChainIfNeeded(node, mapping, parameters)
	}()

	for idx, part := range parts {
		next = current.Resources()[part]

		switch current.RouteType() {
		case RouteTypeRootEndPoint, RouteTypeEndPoint:
			if idx+1 == nodeLens {
				if next == nil {
					if current == r.root && part != "" {
						return nil, nil, false
					} else {
						paramKey := current.(*_SimpleNode).paramKey
						params[paramKey] = part
						return current, params, false
					}
				} else {
					return next, params, true
				}
			} else {
				if next == nil {
					if _, f := current.Resources()[parts[idx+1]]; f {
						paramKey := current.(*_SimpleNode).paramKey
						params[paramKey] = part
						continue
					} else if wildcardNode, hasWildcard := current.Resources()["*"]; hasWildcard && current != r.root {
						// The endpoint takes one id segment, so a deeper path belongs to its wildcard.
						params["*"] = strings.Join(parts[idx:], "/")
						return wildcardNode, params, false
					} else {
						return nil, nil, false
					}
				} else {
					current = next
				}
			}
		case RouteTypeRecursiveEndPoint:
			if next == nil {
				params[current.Name()] = part
			}

			return current, params, false
		case RouteTypeGroup:
			if next == nil {
				if wildcardNode, hasWildcard := current.Resources()["*"]; hasWildcard {
					wildcardValue := strings.Join(parts[idx:], "/")
					params["*"] = wildcardValue
					return wildcardNode, params, false
				}
				return nil, nil, false
			}

			current = next
		}
	}

	if current.RouteType() == RouteTypeGroup {
		return nil, nil, false
	}

	return current, params, current == next
}

func (r *SimpleRoute) findBestMatchingMapping(node RouteNode, pathParts []string) (mapping *endpointParamMapping) {
	if len(r.endpointMappings) == 0 {
		return nil
	}

	for current := node; current != nil; current = current.Parent() {
		bestParts := 0
		for path, candidate := range r.endpointMappings {
			if candidate.node != current || !r.pathMatchesEndpoint(pathParts, path) {
				continue
			}

			if parts := strings.Count(path, "/") + 1; parts > bestParts {
				mapping, bestParts = candidate, parts
			}
		}
		if mapping != nil {
			return mapping
		}
		if path, ok := r.endpointPaths[current]; ok && r.pathMatchesEndpoint(pathParts, path) {
			return nil
		}
	}

	return nil
}

func (r *SimpleRoute) pathMatchesEndpoint(pathParts []string, endpointPath string) (matched bool) {
	current := r.root
	i := 0
	for patternPart := range strings.SplitSeq(strings.TrimPrefix(endpointPath, "/"), "/") {
		if i >= len(pathParts) {
			return false
		}

		next := current.Resources()[pathParts[i]]
		if isParamPlaceholder(patternPart) {
			if next != nil {
				return false
			}
		} else {
			if pathParts[i] != patternPart || next == nil {
				return false
			}

			current = next
		}

		i++
	}

	return true
}

// extractParamName extracts parameter name from :param or {param} syntax
// Returns empty string if not a parameter placeholder
func extractParamName(part string) string {
	if after, ok := strings.CutPrefix(part, ":"); ok {
		return after
	}
	if strings.HasPrefix(part, "{") && strings.HasSuffix(part, "}") {
		return strings.TrimSuffix(strings.TrimPrefix(part, "{"), "}")
	}
	return ""
}

// isParamPlaceholder checks if a path part is a parameter placeholder (:param or {param})
func isParamPlaceholder(part string) bool {
	return strings.HasPrefix(part, ":") || (strings.HasPrefix(part, "{") && strings.HasSuffix(part, "}"))
}

func (r *SimpleRoute) wrapNodeChainIfNeeded(node RouteNode, mapping *endpointParamMapping, parameters map[string]any) (wrappedNode RouteNode) {
	if mapping == nil || len(mapping.nodeToParamName) == 0 {
		return node
	}

	paramKey := node.(*_SimpleNode).paramKey
	value, exists := parameters[paramKey]
	if exists {
		delete(parameters, paramKey)
	}

	var wrappedParent RouteNode
	if node.Parent() != nil {
		wrappedParent = r.wrapNodeChainIfNeeded(node.Parent(), mapping, parameters)
	}

	if key, ok := mapping.nodeToParamKey[node.Name()]; ok {
		paramKey = key
	}
	if exists {
		parameters[paramKey] = value
	}
	if paramName, ok := mapping.nodeToParamName[node.Name()]; ok {
		customName := paramName
		if before, ok0 := strings.CutSuffix(paramName, "_id"); ok0 {
			customName = before
		}

		return &_SimpleNodeWrapper{
			RouteNode:     node,
			customName:    customName,
			paramKey:      mapping.nodeToParamKey[node.Name()],
			wrappedParent: wrappedParent,
		}
	}

	if wrappedParent != node.Parent() {
		return &_SimpleNodeWrapper{
			RouteNode:     node,
			customName:    node.Name(),
			paramKey:      paramKey,
			wrappedParent: wrappedParent,
		}
	}

	return node
}
