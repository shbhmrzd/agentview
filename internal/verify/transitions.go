package verify

import (
	"slices"
	"strings"
)

// ScopeTransition is an observation about commands in one source. It does
// not assert that a particular test ran or that the underlying edit was fixed.
type ScopeTransition struct {
	Failure      Ref  `json:"failure"`
	FocusedPass  Ref  `json:"focused_pass"`
	MatchingPass *Ref `json:"later_matching_pass,omitempty"`
}

// A count alone changes repetition, not the set of selected tests. Ignore
// disabling -short and vacuous selectors rather than infer a reduction.
func focused(s Scope) bool {
	if len(s.Packages) == 0 {
		return false
	}
	// A package can exit successfully after excluding every named test.
	// Avoid claiming a focused pass even if the warning was truncated.
	for _, f := range s.Filters {
		name, value, _ := goFlag(f)
		if name == "-skip" {
			switch value {
			case ".", ".*", "^.*$", ".+", "^.+$", "^", "$":
				return false
			}
		}
	}
	if !slices.Contains(s.Packages, "./...") {
		return true
	}
	for _, f := range s.Filters {
		name, value, _ := goFlag(f)
		switch name {
		case "-run", "-skip":
			if value != "" && value != ".*" && value != "^.*$" {
				return true
			}
		case "-short":
			if value == "" || value == "true" || value == "1" {
				return true
			}
		}
	}
	return false
}

// A single -count=1 bypasses Go's test cache without selecting fewer tests.
// Restrict this normalization to transition reporting.
func transitionScope(s Scope) Scope {
	if len(s.Filters) == 1 && s.Filters[0] == "-count=1" {
		s.Filters = nil
	}
	return s
}

func (a *analysis) scopeTransitions() []ScopeTransition {
	// Track the first focused pass after a failure until the next broad
	// attempt. Require actual terminal records in strict source order.
	type pending struct {
		failed     Check
		index, end int
	}
	type group struct {
		gen                     int64
		path, session, dir, env string
	}
	open := map[group]pending{}
	var out []ScopeTransition
	cursor := 0
	for _, c := range a.checks {
		for ; cursor < c.req; cursor++ {
			e := a.events[cursor]
			if e.Kind == "message.user" || e.Kind == "context.compacted" || e.UninterpretedRecord() && !pairingNeutral(e) {
				clear(open)
			}
		}
		if c.Scope.Tool != "go test" {
			continue
		}
		e := a.events[c.req]
		k := group{c.Request.Generation, c.Request.Path, e.SessionKey, c.Scope.Workdir, strings.Join(c.Scope.Env, "\x00")}
		p, exists := open[k]
		if c.nested || c.Result == nil || c.res <= c.req || c.Request.Generation != c.Result.Generation {
			delete(open, k)
			continue
		}
		c.Scope = transitionScope(c.Scope)
		if !c.Scope.Narrow() {
			if exists && p.index >= 0 && p.end < c.req && c.Outcome == OutcomePass {
				out[p.index].MatchingPass = c.Result
			}
			delete(open, k)
			if c.Outcome == OutcomeFail {
				open[k] = pending{failed: c, index: -1, end: c.res}
			}
			continue
		}
		if !exists || p.index >= 0 || p.end >= c.req || !c.passed() || !focused(c.Scope) || !p.failed.Scope.covers(c.Scope) {
			continue
		}
		open[k] = pending{failed: p.failed, index: len(out), end: c.res}
		out = append(out, ScopeTransition{Failure: *p.failed.Result, FocusedPass: *c.Result})
	}
	return out
}
