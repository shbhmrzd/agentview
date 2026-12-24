package policy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode"
)

type contract struct {
	Version  int      `json:"version"`
	Task     string   `json:"task_id"`
	Baseline string   `json:"baseline_sha256"`
	Required []string `json:"required_checks"`
	Minimum  *float64 `json:"minimum_coverage"`
}

type receipt struct {
	Version  int               `json:"version"`
	Task     string            `json:"task_id"`
	Revision string            `json:"revision"`
	Contract string            `json:"contract_sha256"`
	Policy   string            `json:"policy_sha256"`
	Required []string          `json:"required_checks"`
	Results  map[string]string `json:"results"`
	Coverage *float64          `json:"coverage"`
}

type CheckGap struct {
	Check  string `json:"check,omitempty"`
	Reason string `json:"reason"`
}

type Evidence struct {
	Contract string     `json:"contract_sha256"`
	Required int        `json:"required"`
	Linked   bool       `json:"linked"`
	Passed   int        `json:"passed"`
	Gaps     []CheckGap `json:"gaps"`
}

func validLabel(s string) bool {
	return s != "" && len(s) <= 256 && strings.TrimSpace(s) == s && strings.IndexFunc(s, unicode.IsControl) < 0
}

func validList(l []string) bool {
	if l == nil || len(l) > 256 {
		return false
	}
	seen := map[string]bool{}
	for _, s := range l {
		if !validLabel(s) || seen[s] {
			return false
		}
		seen[s] = true
	}
	return true
}

func validHash(s string) bool {
	_, err := hex.DecodeString(s)
	return err == nil && len(s) == 64 && strings.ToLower(s) == s
}

func validPercent(v *float64) bool { return v == nil || *v >= 0 && *v <= 100 }

// Reject case aliases and explicit nulls before Go's permissive struct decode.
func decodeFields(data []byte, dest any, allowed ...string) bool {
	var raw map[string]json.RawMessage
	if !strictJSON(data) || json.Unmarshal(data, &raw) != nil {
		return false
	}
	for k, v := range raw {
		if !slices.Contains(allowed, k) || bytes.Equal(v, []byte("null")) {
			return false
		}
	}
	return json.Unmarshal(data, dest) == nil
}

// Correlate relates a protected task contract to a separately obtained
// observation. Matching fields do not authenticate the issuer. Never credit
// results from another task, contract, policy snapshot or revision.
func (r *Report) Correlate(plan, run []byte, revision string, reveal bool) (Evidence, error) {
	var p contract
	if !decodeFields(plan, &p, "version", "task_id", "baseline_sha256", "required_checks", "minimum_coverage") || p.Version != 1 || !validLabel(p.Task) || !validHash(p.Baseline) || !validList(p.Required) || len(p.Required) == 0 || !validPercent(p.Minimum) {
		return Evidence{}, errors.New("invalid verification contract")
	}
	digest := sha256.Sum256(plan)
	e := Evidence{Contract: hex.EncodeToString(digest[:]), Required: len(p.Required), Gaps: []CheckGap{}}
	if p.Baseline != r.Baseline.Digest {
		r.flag("baseline_mismatch")
	}
	if run == nil {
		r.flag("receipt_missing")
		return e, nil
	}
	var v receipt
	if !decodeFields(run, &v, "version", "task_id", "revision", "contract_sha256", "policy_sha256", "required_checks", "results", "coverage") || v.Version != 1 || !validLabel(v.Task) || !validLabel(v.Revision) || !validHash(v.Contract) || !validHash(v.Policy) || !validList(v.Required) || v.Results == nil || len(v.Results) > 512 || !validPercent(v.Coverage) || !validLabel(revision) {
		return Evidence{}, errors.New("invalid verification receipt or expected revision")
	}
	for k, status := range v.Results {
		if !validLabel(k) || !slices.Contains([]string{"passed", "failed", "skipped", "cancelled", "pending", "unknown"}, status) {
			return Evidence{}, errors.New("invalid check result")
		}
	}
	if v.Revision != revision {
		r.flag("revision_mismatch")
	}
	if v.Task != p.Task {
		r.flag("task_mismatch")
	}
	if v.Contract != e.Contract {
		r.flag("contract_mismatch")
	}
	if v.Policy != r.Candidate.Digest {
		r.flag("policy_mismatch")
	}
	if v.Revision != revision || v.Task != p.Task || v.Contract != e.Contract || v.Policy != r.Candidate.Digest || p.Baseline != r.Baseline.Digest {
		return e, nil
	}
	e.Linked = true
	gap := func(name, reason string) {
		r.flag(reason)
		g := CheckGap{Reason: reason}
		if reveal {
			g.Check = name
		}
		e.Gaps = append(e.Gaps, g)
	}
	for _, name := range p.Required {
		if !slices.Contains(v.Required, name) {
			gap(name, "requirement_removed")
		}
	}
	// Additional service requirements are binding too.
	checks := slices.Concat(p.Required, v.Required)
	slices.Sort(checks)
	checks = slices.Compact(checks)
	e.Required = len(checks)
	for _, name := range checks {
		switch state := v.Results[name]; state {
		case "passed":
			e.Passed++
		case "":
			gap(name, "check_missing")
		default:
			gap(name, "check_"+state)
		}
	}
	if p.Minimum != nil {
		if v.Coverage == nil {
			r.flag("coverage_missing")
		} else if *v.Coverage < *p.Minimum {
			r.flag("coverage_below_minimum")
		}
	}
	return e, nil
}
