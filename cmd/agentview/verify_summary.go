package main

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/shbhmrzd/agentview/internal/observe"
	"github.com/shbhmrzd/agentview/internal/verify"
)

// Only fixed vocabulary and positions leave this view. The detailed one-file
// report remains available separately for inspecting commands and paths.
type verifySummary struct {
	Forks       int                 `json:"excluded_forks,omitempty"`
	Helpers     int                 `json:"excluded_helpers,omitempty"`
	Skipped     int                 `json:"skipped_sources,omitempty"`
	FollowUps   []string            `json:"follow_ups"`
	Version     int                 `json:"schema_version"`
	Kind        string              `json:"kind"`
	Parent      sourceSummary       `json:"parent"`
	Related     []sourceSummary     `json:"related"`
	Delegations []verify.Delegation `json:"delegations"`
	Limits      []string            `json:"limits"`
}
type sourceSummary struct {
	Agent        string         `json:"agent"`
	Relationship string         `json:"relationship"`
	LastEdit     *int64         `json:"last_edit_offset,omitempty"`
	Checks       []scopeSummary `json:"scopes"`
	Gaps         map[string]int `json:"gaps"`
}
type scopeSummary struct {
	Revision        *verify.RevisionComparison `json:"revision,omitempty"`
	Tool            string                     `json:"tool"`
	Narrow          bool                       `json:"narrow"`
	Status          string                     `json:"status"`
	Outcome         string                     `json:"outcome"`
	Relation        string                     `json:"relation_to_edit"`
	Request         int64                      `json:"request_offset"`
	Result          *int64                     `json:"result_offset,omitempty"`
	ViaBroaderScope bool                       `json:"via_broader_scope,omitempty"`
	PossibleChange  bool                       `json:"possible_change_after_check,omitempty"`
	LaterUnresolved bool                       `json:"later_unresolved_attempt,omitempty"`
}

func summarizeSource(agent, relationship string, events, parent []observe.Event) sourceSummary {
	report := verify.Analyze(events)
	s := sourceSummary{Agent: agent, Relationship: relationship, Checks: []scopeSummary{}, Gaps: map[string]int{}}
	if report.LastEdit != nil {
		s.LastEdit = &report.LastEdit.Request.Offset
	}
	for _, g := range report.Gaps {
		s.Gaps[g.Type] = g.Count
	}
	var attempts []verify.Check
	for _, row := range report.Scopes {
		if len(row.Checks) == 0 {
			continue
		}
		idx := -1
		for j, c := range row.Checks {
			if !c.ViaBroaderScope {
				idx = j
			}
			if c.Latest && !c.ViaBroaderScope {
				break
			}
		}
		if idx < 0 {
			continue
		}
		c := row.Checks[idx]
		tool := "unclassified"
		if verify.IsRecognizedTool(row.Scope.Tool) {
			tool = row.Scope.Tool
		}
		status := row.Status
		if c.Relation == "ordering_not_established" {
			status = "ordering_not_established"
		}
		check := scopeSummary{Tool: tool, Narrow: row.Narrow, Status: status, Outcome: c.Outcome, Relation: c.Relation, Request: c.Request.Offset, PossibleChange: row.UnseenChangeAfter, ViaBroaderScope: c.ViaBroaderScope}
		for _, other := range row.Checks[idx+1:] {
			if !other.ViaBroaderScope && (other.Outcome == verify.OutcomeAmbiguous || other.Outcome == verify.OutcomeNotResult) {
				check.LaterUnresolved = true
			}
		}
		if c.Result != nil {
			check.Result = &c.Result.Offset
		}
		s.Checks = append(s.Checks, check)
		attempts = append(attempts, c.Check)
	}
	if relationship == "child" {
		for i, rev := range verify.CompareRevisions(parent, events, attempts) {
			s.Checks[i].Revision = &rev
		}
	}
	return s
}

func summarizeVerification(files []verifyFile, sources [][]observe.Event) verifySummary {
	s := verifySummary{Version: 1, Kind: "verification_summary", Related: []sourceSummary{}, Limits: []string{
		"Recorded evidence only. No task completion verdict.",
		"Each source stands alone. A child check cannot clear a parent gap.",
		"Recognized checks are Go, Python (pytest), Rust (cargo), JS/TS (npm/pnpm/yarn/node/vitest/jest/playwright), and JVM (mvn/gradle). Missing evidence does not prove failure.",
	}}
	s.Parent = summarizeSource(files[0].agent, "parent", sources[0], nil)
	s.Delegations = verify.AnalyzeDelegations(sources[0], sources[1:])
	if s.Delegations == nil {
		s.Delegations = []verify.Delegation{}
	}
	linked := make(map[int]bool)
	for _, d := range s.Delegations {
		if d.Child > 0 && d.Status != "ambiguous" {
			linked[d.Child] = true
		}
	}
	for i := 1; i < len(sources); i++ {
		relationship := "unlinked"
		if linked[i] {
			relationship = "child"
		}
		s.Related = append(s.Related, summarizeSource(files[i].agent, relationship, sources[i], sources[0]))
	}
	s.FollowUps = followUps(s)
	return s
}

func writeVerifySummary(w io.Writer, s verifySummary, asJSON bool) error {
	if asJSON {
		return json.NewEncoder(w).Encode(s)
	}
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	words := func(s string) string { return strings.ReplaceAll(s, "_", " ") }
	show := func(label string, src sourceSummary) {
		line("%s (%s)", label, src.Agent)
		if src.LastEdit != nil {
			line("  Last supported edit at byte %d", *src.LastEdit)
		}
		if src.Gaps["analysis_limit"] > 0 {
			line("  Check results withheld because the analysis exceeded its limits")
		} else if len(src.Checks) == 0 {
			line("  No recognized checks")
		}
		for _, c := range src.Checks {
			detail := ""
			if c.Narrow {
				detail += " · narrow scope"
			}
			if c.ViaBroaderScope {
				detail += " · via broader check"
			}
			if c.PossibleChange {
				detail += " · possible later change"
			}
			if c.LaterUnresolved {
				detail += " · later attempt unresolved"
			}
			if c.Outcome == verify.OutcomePassCached {
				detail += " · cached"
			}
			label := words(c.Status)
			switch c.Status {
			case verify.PassingAfterLastEdit:
				label = "passed after last edit"
			case verify.PassingNoEditRecorded:
				label = "passed, no edit recorded"
			case verify.FailingLatest:
				label = "latest check failed"
			case verify.PassingPredatesEdit:
				label = "passed before a later edit"
			case verify.FailingPredatesEditNoRerun:
				label = "failed before a later edit, no rerun"
			case verify.OnlyAmbiguous:
				label = "outcome unclear"
			}
			line("  %s · %s%s · byte %d", c.Tool, label, detail, c.Request)
			if c.Revision != nil {
				line("    Recorded revision %s · %s", words(c.Revision.Status), c.Revision.Reason)
			}
		}
		if len(src.Gaps) > 0 {
			for _, k := range slices.Sorted(maps.Keys(src.Gaps)) {
				line("  %d × %s", src.Gaps[k], words(k))
			}
		}
	}
	for _, item := range s.FollowUps {
		line("• %s", item)
	}
	show("Primary source", s.Parent)
	for _, d := range s.Delegations {
		target := "no linked source"
		if d.Child > 0 {
			target = fmt.Sprintf("source +%d", d.Child)
		}
		line("  Delegation at event %d → %s · %s (%s)", d.Request, target, words(d.Status), words(d.Reason))
	}
	for i, source := range s.Related {
		show(fmt.Sprintf("Source +%d · %s", i+1, source.Relationship), source)
	}
	for _, l := range s.Limits {
		line("%s", l)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// Recommendations are observations about missing evidence. They never grant
// a pass to another scope, infer user intent, or execute the suggested action.
func followUps(s verifySummary) []string {
	seen := map[string]bool{}
	items := []string{}
	note := func(text string) {
		if !seen[text] {
			seen[text] = true
			items = append(items, text)
		}
	}
	for _, d := range s.Delegations {
		if d.Status != "returned" {
			note("Check the unresolved delegation before relying on its answer.")
		}
	}
	for _, src := range append([]sourceSummary{s.Parent}, s.Related...) {
		if src.Gaps["analysis_limit"] > 0 || src.Gaps["partial_record"] > 0 || src.Gaps["oversized_record"] > 0 || src.Gaps["uninterpreted_record"] > 0 {
			note("Inspect the gaps before relying on this incomplete history.")
		}
		if src.LastEdit != nil && len(src.Checks) == 0 {
			note("Look for a check covering the last recorded edit.")
		}
		for _, c := range src.Checks {
			switch c.Status {
			case verify.FailingLatest:
				note("Inspect the failed check in its own source.")
			case verify.FailingPredatesEditNoRerun, verify.PassingPredatesEdit:
				note("Look for a rerun of the same scope after the edit.")
			case verify.RanNoTests:
				note("Check test selection. A command ran without exercising tests.")
			case verify.OnlyAmbiguous, "ordering_not_established":
				note("Confirm the command outcome and its order relative to edits.")
			}
			if c.PossibleChange || c.LaterUnresolved {
				note("Check for later changes or an unresolved attempt.")
			}
		}
	}
	return items
}
