package audit

import (
	"fmt"
	"strings"
)

// Position identifies a launch request in the root or a related source file.
type Position struct {
	Source  int `json:"source"`
	Request int `json:"request"`
}

// ScopeRule defines the tool and delegation-depth boundary for one launch.
type ScopeRule struct {
	Position
	Allow    []string `json:"allow"`
	Deny     []string `json:"deny"`
	MaxDepth int      `json:"max_depth"`
}

// ScopeResult reports whether all known launch scopes contain a tool request.
// within_scope is an assessment only; it does not grant permission.
type ScopeResult struct {
	Status   string    `json:"status"`
	Reason   string    `json:"reason"`
	Boundary *Position `json:"boundary,omitempty"`
}

// ScopeIndex stores validated rules keyed by their launch position.
type ScopeIndex struct {
	rules map[Position]scopeRule
}

type scopeRule struct {
	allow    map[string]struct{}
	deny     map[string]struct{}
	maxDepth int
}

const maxScopeItems = 4096
const maxScopeNameLength = 256
const maxScopeDepth = 32

// NewScopeIndex validates and indexes parent-launch scope rules.
func NewScopeIndex(rules []ScopeRule) (*ScopeIndex, error) {
	if len(rules) > maxScopeItems {
		return nil, fmt.Errorf("too many scope rules")
	}
	index := &ScopeIndex{rules: make(map[Position]scopeRule, len(rules))}
	entries := 0
	for _, rule := range rules {
		if !validPosition(rule.Position) {
			return nil, fmt.Errorf("invalid scope position")
		}
		if _, exists := index.rules[rule.Position]; exists {
			return nil, fmt.Errorf("duplicate scope position")
		}
		if rule.MaxDepth < 1 || rule.MaxDepth > maxScopeDepth {
			return nil, fmt.Errorf("invalid max depth")
		}
		if len(rule.Allow) == 0 {
			return nil, fmt.Errorf("allow list is empty")
		}
		entries += len(rule.Allow) + len(rule.Deny)
		if entries > maxScopeItems {
			return nil, fmt.Errorf("too many scope entries")
		}
		allow, err := normalizeToolList(rule.Allow)
		if err != nil {
			return nil, fmt.Errorf("invalid allow list: %w", err)
		}
		deny, err := normalizeToolList(rule.Deny)
		if err != nil {
			return nil, fmt.Errorf("invalid deny list: %w", err)
		}
		for tool := range allow {
			if _, overlaps := deny[tool]; overlaps {
				return nil, fmt.Errorf("allow and deny lists overlap")
			}
		}
		index.rules[rule.Position] = scopeRule{allow: allow, deny: deny, maxDepth: rule.MaxDepth}
	}
	return index, nil
}

func validPosition(p Position) bool {
	return p.Source >= 0 && p.Source <= maxScopeDepth && p.Request >= 1 && p.Request <= 100000
}

func normalizeToolList(names []string) (map[string]struct{}, error) {
	result := make(map[string]struct{}, len(names))
	for _, raw := range names {
		name := strings.TrimSpace(raw)
		if name == "" || name != raw || len(name) > maxScopeNameLength || strings.Contains(name, "*") || strings.ContainsRune(name, '\x00') {
			return nil, fmt.Errorf("invalid tool name")
		}
		if _, exists := result[name]; exists {
			return nil, fmt.Errorf("duplicate tool name")
		}
		result[name] = struct{}{}
	}
	return result, nil
}

// Assess evaluates a root-first launch path against every known parent scope.
func (s *ScopeIndex) Assess(path []Position, tool string) ScopeResult {
	unknown := ScopeResult{Status: "unknown", Reason: "invalid_path"}
	if s == nil || len(path) == 0 || len(path) > maxScopeDepth {
		return unknown
	}
	name := strings.TrimSpace(tool)
	if name == "" || name != tool || len(name) > maxScopeNameLength || strings.Contains(name, "*") || strings.ContainsRune(name, '\x00') {
		return ScopeResult{Status: "unknown", Reason: "invalid_tool"}
	}
	seen := make(map[Position]struct{}, len(path))
	seenSources := make(map[int]struct{}, len(path))
	if path[0].Source != 0 {
		return unknown
	}
	for _, p := range path {
		if !validPosition(p) {
			return unknown
		}
		if _, exists := seen[p]; exists {
			return unknown
		}
		seen[p] = struct{}{}
		if _, exists := seenSources[p.Source]; exists {
			return unknown
		}
		seenSources[p.Source] = struct{}{}
	}
	var firstOutside *ScopeResult
	var firstMissing *Position
	for i, p := range path {
		rule, exists := s.rules[p]
		if !exists {
			if firstMissing == nil {
				boundary := p
				firstMissing = &boundary
			}
			continue
		}
		reason := ""
		if _, denied := rule.deny[name]; denied {
			reason = "explicit_deny"
		} else if _, allowed := rule.allow[name]; !allowed {
			reason = "tool_not_listed"
		} else if len(path)-i > rule.maxDepth {
			reason = "depth_exceeded"
		}
		if reason != "" && firstOutside == nil {
			boundary := p
			result := ScopeResult{Status: "outside_scope", Reason: reason, Boundary: &boundary}
			firstOutside = &result
		}
	}
	if firstOutside != nil {
		return *firstOutside
	}
	if firstMissing != nil {
		return ScopeResult{Status: "unknown", Reason: "missing_scope", Boundary: firstMissing}
	}
	return ScopeResult{Status: "within_scope", Reason: "all_scopes_match"}
}
