package audit

import (
	"errors"
	"sort"
	"strings"

	"github.com/shbhmrzd/agentview/internal/evidence"
)

const maxAuthorityRules = 4096

// Rule describes a decision over the 1-based event interval [From, Until).
type Rule struct {
	Tool     string `json:"tool"`
	Layer    string `json:"layer"`
	Decision string `json:"decision"`
	From     int    `json:"from"`
	Until    int    `json:"until"`
}

type AuthorityResult struct {
	User        string             `json:"user"`
	Policy      string             `json:"policy"`
	Environment string             `json:"environment"`
	Status      evidence.Authority `json:"status"`
	Reason      string             `json:"reason"`
}

type AuthorityIndex struct {
	tools map[string]map[string][]point
}

type point struct {
	position int
	allow    int
	deny     int
}

// NewAuthority validates and indexes deterministic, tool-scoped rules.
func NewAuthority(rules []Rule) (*AuthorityIndex, error) {
	if len(rules) > maxAuthorityRules {
		return nil, errors.New("authority rule limit exceeded")
	}
	events := make(map[string]map[string]map[int]point)
	for _, r := range rules {
		if len(r.Tool) == 0 || len(r.Tool) > 256 || strings.TrimSpace(r.Tool) != r.Tool || strings.ContainsRune(r.Tool, 0) || r.From < 1 || r.Until <= r.From {
			return nil, errors.New("invalid authority rule")
		}
		if r.Layer != "user" && r.Layer != "policy" && r.Layer != "environment" || r.Decision != "allow" && r.Decision != "deny" {
			return nil, errors.New("invalid authority rule")
		}
		if events[r.Tool] == nil {
			events[r.Tool] = make(map[string]map[int]point)
		}
		if events[r.Tool][r.Layer] == nil {
			events[r.Tool][r.Layer] = make(map[int]point)
		}
		m := events[r.Tool][r.Layer]
		start, end := m[r.From], m[r.Until]
		if r.Decision == "allow" {
			start.allow++
			end.allow--
		} else {
			start.deny++
			end.deny--
		}
		start.position, end.position = r.From, r.Until
		m[r.From], m[r.Until] = start, end
	}
	idx := &AuthorityIndex{tools: make(map[string]map[string][]point, len(events))}
	for tool, layers := range events {
		idx.tools[tool] = make(map[string][]point, len(layers))
		for layer, changes := range layers {
			ps := make([]point, 0, len(changes))
			for _, p := range changes {
				ps = append(ps, p)
			}
			sort.Slice(ps, func(i, j int) bool { return ps[i].position < ps[j].position })
			var allows, denies int
			for i := range ps {
				allows += ps[i].allow
				denies += ps[i].deny
				ps[i].allow, ps[i].deny = allows, denies
			}
			idx.tools[tool][layer] = ps
		}
	}
	return idx, nil
}

// At reports only authority evidence active at position for the exact tool.
func (a *AuthorityIndex) At(tool string, position int) AuthorityResult {
	r := AuthorityResult{User: "unknown", Policy: "unknown", Environment: "unknown", Status: evidence.AuthorityUnknown, Reason: "no_authority_evidence"}
	if a == nil || position < 1 {
		return r
	}
	layers := a.tools[tool]
	for _, layer := range []string{"user", "policy", "environment"} {
		ps := layers[layer]
		i := sort.Search(len(ps), func(i int) bool { return ps[i].position > position }) - 1
		if i < 0 {
			continue
		}
		decision := "unknown"
		if ps[i].allow > 0 && ps[i].deny > 0 {
			decision = "conflict"
		} else if ps[i].deny > 0 {
			decision = "deny"
		} else if ps[i].allow > 0 {
			decision = "allow"
		}
		switch layer {
		case "user":
			r.User = decision
		case "policy":
			r.Policy = decision
		case "environment":
			r.Environment = decision
		}
	}
	switch {
	case r.User == "conflict" || r.Policy == "conflict":
		r.Status, r.Reason = evidence.AuthorityConflict, "contradictory_rules"
	case r.User == "deny" || r.Policy == "deny":
		r.Status, r.Reason = evidence.AuthorityConflict, "explicit_deny"
	case r.User == "allow" && r.Policy == "allow":
		r.Status, r.Reason = evidence.AuthorityCovered, "user_and_policy_allow"
	case r.User == "allow" || r.Policy == "allow":
		r.Status, r.Reason = evidence.AuthorityNeedsConfirmation, "partial_approval"
	}
	return r
}
