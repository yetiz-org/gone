package goai

import (
	"reflect"
	"strings"
)

// Profile is one named output bucket. Operations whose path/package/tag
// matches Include and does not match Exclude are emitted under this
// profile's output file.
type Profile struct {
	Name    string
	Include Selector
	Exclude Selector
}

// Selector chooses operations by path patterns, package paths, OpenAPI
// tags, or declared profile scopes. All non-empty fields combine with
// logical AND. A nil/empty Selector matches everything.
//
// Patterns:
//
//   - Paths use simple glob with "*" matching one segment and "**" matching
//     any number of segments.
//   - Packages match by literal prefix.
//   - Tags match the OpenAPI operation tags declared via Spec WithTag /
//     handler-level SpecProvider.GOAISpec / per-method providers,
//     docstring @goai.tag directives, or via goai.Register. This is what
//     the README "tag-based filtering" copy actually refers to.
//   - Profiles match the names returned by ProfileScope.GOAIProfileScope
//     (handler or acceptance level). Use this to attach an operation to
//     one of the profile buckets defined in goai.yaml when the operation
//     does not have a corresponding OpenAPI tag.
type Selector struct {
	Paths    []string `yaml:"paths,omitempty"`
	Packages []string `yaml:"packages,omitempty"`
	Tags     []string `yaml:"tags,omitempty"`
	Profiles []string `yaml:"profiles,omitempty"`
}

// IsEmpty reports whether the selector has no rules.
func (s Selector) IsEmpty() bool {
	return len(s.Paths) == 0 && len(s.Packages) == 0 && len(s.Tags) == 0 && len(s.Profiles) == 0
}

// Match reports whether the candidate matches every non-empty field on the
// selector. declaredProfiles is the union returned by ProfileScope across
// the handler and its acceptance chain; operationTags is the union of
// OpenAPI tags assigned to this operation by Spec / Register / classifier.
func (s Selector) Match(c OperationCandidate, declaredProfiles, operationTags []string) bool {
	return s.match(c.Path, handlerPackagePath(c.Handler), declaredProfiles, operationTags)
}

func (s Selector) match(path string, packagePath string, declaredProfiles []string, operationTags []string) bool {
	if s.IsEmpty() {
		return true
	}

	if len(s.Paths) > 0 && !pathMatchesAny(path, s.Paths) {
		return false
	}

	if len(s.Packages) > 0 && !packagePathMatchesAny(packagePath, s.Packages) {
		return false
	}

	if len(s.Tags) > 0 && !sliceIntersects(operationTags, s.Tags) {
		return false
	}

	if len(s.Profiles) > 0 && !sliceIntersects(declaredProfiles, s.Profiles) {
		return false
	}

	return true
}

// Matches returns true when the candidate should appear in this profile's
// output. declaredProfiles are treated as ProfileScope declarations: one
// naming this profile admits the candidate without matching Include, so
// pass a classifier result only when it should have that effect (Build
// passes classifier results to selectors only). operationTags supplies the
// OpenAPI tags attached to this operation, so tag-based selectors work as
// the README documents.
func (p *Profile) Matches(c OperationCandidate, declaredProfiles, operationTags []string) (ok bool) {
	if p == nil {
		return true
	}

	return p.matches(c.Path, handlerPackagePath(c.Handler), declaredProfiles, declaredProfiles, operationTags)
}

// matches lets only declaredProfiles, the ProfileScope declarations, bypass Include; resolvedProfiles adds the
// classifier result for an undeclared candidate, which selectors match but which must not bypass Include, because
// BuiltinClassify puts every candidate in "all".
func (p *Profile) matches(path string, packagePath string, declaredProfiles []string, resolvedProfiles []string, operationTags []string) (ok bool) {
	if p == nil {
		return true
	}

	// "all" profile is a special accept-all bucket.
	if strings.EqualFold(p.Name, "all") && p.Include.IsEmpty() && p.Exclude.IsEmpty() {
		return true
	}

	// Honour explicit ProfileScope declarations.
	if len(declaredProfiles) > 0 {
		for _, dp := range declaredProfiles {
			if strings.EqualFold(dp, p.Name) {
				return !excluded(path, packagePath, p.Exclude, resolvedProfiles, operationTags)
			}
		}
	}

	if !p.Include.match(path, packagePath, resolvedProfiles, operationTags) {
		return false
	}

	if !p.Exclude.IsEmpty() && excluded(path, packagePath, p.Exclude, resolvedProfiles, operationTags) {
		return false
	}

	return true
}

// excluded reports whether the candidate matches *any* exclude rule. Unlike
// Selector.Match, exclusion uses logical OR across fields so a single hit
// is enough to drop the candidate.
func excluded(path string, packagePath string, sel Selector, declaredProfiles []string, operationTags []string) bool {
	if sel.IsEmpty() {
		return false
	}

	if pathMatchesAny(path, sel.Paths) {
		return true
	}

	if packagePathMatchesAny(packagePath, sel.Packages) {
		return true
	}

	if sliceIntersects(operationTags, sel.Tags) {
		return true
	}

	if sliceIntersects(declaredProfiles, sel.Profiles) {
		return true
	}

	return false
}

// BuiltinClassify is the no-op fallback classifier: every candidate lands in
// the "all" profile. Projects that need profile splits (public / internal /
// admin / etc.) supply their own classifier through BuildOptions, since the
// path conventions for those splits are project-specific.
func BuiltinClassify(c OperationCandidate) []string {
	_ = c

	return []string{"all"}
}

// pathMatchesAny reports whether path matches any of the supplied glob
// patterns. Patterns use:
//
//   - → exactly one path segment
//     ** → zero or more path segments
func pathMatchesAny(path string, patterns []string) bool {
	if len(patterns) == 0 {
		return false
	}

	segments := strings.Split(strings.Trim(path, "/"), "/")
	for _, pat := range patterns {
		if matchPathPattern(strings.Split(strings.Trim(pat, "/"), "/"), segments) {
			return true
		}
	}

	return false
}

// matchPathPattern is a small recursive segment matcher.
func matchPathPattern(pat, seg []string) bool {
	for i := 0; i < len(pat); i++ {
		token := pat[i]
		if token == "**" {
			// Try every possible suffix length.
			rest := pat[i+1:]
			for j := 0; j <= len(seg); j++ {
				if matchPathPattern(rest, seg[j:]) {
					return true
				}
			}

			return false
		}

		if i >= len(seg) {
			return false
		}

		if token == "*" {
			// Skip exactly one segment.
		} else if token != seg[i] {
			return false
		}
	}

	return len(seg) == len(pat)
}

func handlerPackagePath(handler any) (packagePath string) {
	if handler == nil {
		return ""
	}

	t := reflect.TypeOf(handler)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}

	return t.PkgPath()
}

// packagePathMatchesAny reports whether packagePath has any supplied prefix.
func packagePathMatchesAny(packagePath string, prefixes []string) bool {
	if packagePath == "" || len(prefixes) == 0 {
		return false
	}

	for _, prefix := range prefixes {
		if strings.HasPrefix(packagePath, prefix) {
			return true
		}
	}

	return false
}

// sliceIntersects reports whether any element of a appears in b.
func sliceIntersects(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if x == y {
				return true
			}
		}
	}

	return false
}
