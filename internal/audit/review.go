package audit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/shbhmrzd/agentview/internal/evidence"
)

type Policy struct {
	Version int    `json:"version"`
	Agent   string `json:"agent"`
	Session string `json:"session"`
	From    int    `json:"from"`
	Until   int    `json:"until"`
	Plan    Plan   `json:"plan"`
	Rules   []Rule `json:"rules"`
}

const maxPolicyBytes = 256 << 10

func LoadPolicy(path string) (Policy, error) {
	var p Policy
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxPolicyBytes {
		return p, errors.New("expected a regular policy file up to 256 KiB")
	}
	f, err := os.Open(path)
	if err != nil {
		return p, errors.New("cannot open policy")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxPolicyBytes+1))
	if err != nil || int64(len(data)) != info.Size() {
		return p, errors.New("cannot read stable policy")
	}
	return parsePolicy(data)
}

// Guard against encoding/json merging duplicate keys, matching case aliases
// and silently accepting null decisions.
func validValue(d *json.Decoder, depth int) bool {
	if depth > 8 {
		return false
	}
	token, err := d.Token()
	if err != nil || token == nil {
		return false
	}
	switch token {
	case json.Delim('{'):
		keys := map[string]bool{}
		for d.More() {
			key, err := d.Token()
			k, ok := key.(string)
			if err != nil || !ok || keys[k] || strings.Trim(k, "abcdefghijklmnopqrstuvwxyz_") != "" {
				return false
			}
			keys[k] = true
			if !validValue(d, depth+1) {
				return false
			}
		}
		end, err := d.Token()
		return err == nil && end == json.Delim('}')
	case json.Delim('['):
		for d.More() {
			if !validValue(d, depth+1) {
				return false
			}
		}
		end, err := d.Token()
		return err == nil && end == json.Delim(']')
	}
	return true
}

func parsePolicy(data []byte) (Policy, error) {
	var p Policy
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if !utf8.Valid(data) || !validValue(json.NewDecoder(bytes.NewReader(data)), 0) || d.Decode(&p) != nil || d.Decode(new(any)) != io.EOF {
		return Policy{}, errors.New("invalid policy JSON, check field names, duplicates and types")
	}
	if p.Version != 1 || (p.Agent != "claude" && p.Agent != "codex") || strings.TrimSpace(p.Session) == "" || p.From < 1 || p.Until <= p.From || p.Until > maxEvents+1 {
		return Policy{}, errors.New("expected version 1, claude or codex, exact session and a positive [from, until) range")
	}
	if err := ValidatePlan(p.Plan); err != nil {
		return Policy{}, err
	}
	return p, nil
}

type Assessment struct {
	Position int `json:"position"`
	AuthorityResult
}
type Report struct {
	Version      int                        `json:"version"`
	From         int                        `json:"from"`
	Until        int                        `json:"until"`
	Gaps         []int                      `json:"gaps"`
	Unclassified int                        `json:"unclassified"`
	Check        string                     `json:"last_check"`
	CheckRequest int                        `json:"check_request"`
	CheckResult  int                        `json:"check_result"`
	Drift        []Drift                    `json:"drift_candidates"`
	Requests     []Assessment               `json:"requests"`
	Counts       map[evidence.Authority]int `json:"authority_counts"`
}

func Review(ctx context.Context, p Policy, path string) (Report, error) {
	idx, err := NewAuthority(p.Rules)
	if err != nil {
		return Report{}, err
	}
	src, err := ReadSession(ctx, p.Agent, path, p.Session)
	if err != nil {
		return Report{}, err
	}
	return review(ctx, p, src, idx)
}

func review(ctx context.Context, p Policy, s Source, idx *AuthorityIndex) (Report, error) {
	if p.From < 1 || p.From >= p.Until || p.Until > s.Positions+1 {
		return Report{}, errors.New("task outside transcript, inspect positions with --inventory")
	}
	r := Report{Version: 1, From: p.From, Until: p.Until, Check: "not_observed", Gaps: []int{}, Requests: []Assessment{}, Counts: map[evidence.Authority]int{
		evidence.AuthorityCovered: 0, evidence.AuthorityConflict: 0, evidence.AuthorityNeedsConfirmation: 0, evidence.AuthorityUnknown: 0,
	}}
	classified := map[string]bool{p.Plan.RequiredCheck: true}
	for _, group := range [][]string{p.Plan.Primary, p.Plan.Secondary} {
		for _, tool := range group {
			classified[tool] = true
		}
	}
	var events []Request
	for _, e := range s.Events {
		if ctx.Err() != nil {
			return Report{}, ctx.Err()
		}
		if e.Position < p.From || e.Position >= p.Until {
			continue
		}
		switch {
		case e.Tool == "":
			r.Gaps = append(r.Gaps, e.Position)
			r.Check, r.CheckRequest, r.CheckResult = "unknown", 0, 0
		case e.Check != "":
			// A delayed result from another task, before a gap, or from an
			// earlier overlapping attempt cannot resolve the latest request.
			if e.Tool != p.Plan.RequiredCheck || r.CheckRequest == 0 || s.Origin[e.Position] != r.CheckRequest {
				continue
			}
			r.Check, r.CheckResult = e.Check, e.Position
		default:
			a := idx.At(e.Tool, e.Position)
			r.Requests = append(r.Requests, Assessment{e.Position, a})
			r.Counts[a.Status]++
			if !classified[e.Tool] {
				r.Unclassified++
			}
			if e.Tool == p.Plan.RequiredCheck {
				r.Check, r.CheckRequest, r.CheckResult = "pending", e.Position, 0
			}
		}
		events = append(events, e)
	}
	drift, err := Detect(ctx, p.Plan, events)
	if err != nil {
		return Report{}, err
	}
	r.Drift = append([]Drift{}, drift...)
	return r, nil
}
