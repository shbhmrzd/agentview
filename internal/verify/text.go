package verify

import (
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

var statusLabels = map[string]string{
	PassingAfterLastEdit:       "passing check after last edit",
	PassingNoEditRecorded:      "passing check, no supported edit recorded",
	FailingLatest:              "latest check failing",
	PassingPredatesEdit:        "passing check predates later edit",
	FailingPredatesEditNoRerun: "failing check predates later edit, no rerun",
	RanNoTests:                 "ran no tests",
	OnlyAmbiguous:              "outcome not established",
}

const maxGapPositions = 5

// WriteText prints a compact, grouped report. Transcript-derived strings are
// quoted so commands and paths cannot inject terminal controls.
func WriteText(w io.Writer, r Report) error {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	line("Checks after last edit: %s source %s", r.Source.Agent, quote(r.Source.Path))
	line("One source only; parent and child agent sources are not combined.")
	if r.Anchor.Kind == "end_of_source" {
		line("Anchor: end of source (%s), byte %d", r.Anchor.Reason, r.Anchor.Ref.Offset)
		if r.Anchor.Message != nil {
			line("  Last assistant message at %s is followed by tool activity, so it is not the anchor.", span(*r.Anchor.Message))
		}
	} else {
		kind := map[string]string{"message.assistant": "assistant message", "agent.message": "agent message"}[r.Anchor.Kind]
		line("Anchor: last recorded %s, %s", kind, span(r.Anchor.Ref))
	}
	if len(r.Gaps) == 1 && r.Gaps[0].Type == "analysis_limit" {
		line("%s (%s).", r.Gaps[0].Description, r.Gaps[0].Items[0].Detail)
		_, err := io.WriteString(w, b.String())
		return err
	}
	if r.LastEdit == nil {
		line("Last supported edit: none recorded before the anchor")
	} else {
		line("Last supported edit: %s", editText(*r.LastEdit))
	}
	if r.NoCheckAfterLastEdit {
		line("No recognized check with an established outcome after the last edit.")
	}
	for _, change := range r.ScopeTransitions {
		line("Focused pass at %s after wider failure at %s.", span(change.FocusedPass), span(change.Failure))
		if change.MatchingPass != nil {
			line("  A later uncached pass matched the wider scope at %s. Check edit timing below.", span(*change.MatchingPass))
		} else {
			line("  This pass alone cannot clear the wider failure. Check the full run and any later edits.")
		}
	}
	if len(r.Scopes) == 0 {
		line("Checks by scope: no recognized go test, go build or go vet check before the anchor.")
	} else {
		line("Checks by scope:")
	}
	for _, row := range r.Scopes {
		label := statusLabels[row.Status]
		extra := ""
		if len(row.Annotations) > 0 {
			extra = " [" + strings.ReplaceAll(strings.Join(row.Annotations, ", "), "_", " ") + "; dependencies unknown, ranked lower]"
		}
		if row.UnseenChangeAfter {
			extra += " [a possible file change follows the latest check; see highlighted gaps]"
		}
		line("  %s: %s%s", label, scopeText(row.Scope), extra)
		for _, c := range row.Checks {
			outcome := strings.ReplaceAll(c.Outcome, "_", " ")
			if c.ExitCode != nil {
				outcome += fmt.Sprintf(", exit %d", *c.ExitCode)
			}
			if c.OutcomeBasis != "" {
				outcome += " (" + c.OutcomeBasis + ")"
			}
			if c.Reason != "" {
				outcome += ": " + c.Reason
			}
			notes := []string{strings.ReplaceAll(c.Relation, "_", " ")}
			if c.ViaBroaderScope {
				notes = append(notes, "via broader scope")
			}
			for _, n := range c.Notes {
				notes = append(notes, strings.ReplaceAll(n, "_", " "))
			}
			marker := "-"
			if c.Latest {
				marker = "*"
			}
			result := "no result"
			if c.Result != nil {
				result = "result " + span(*c.Result)
			}
			line("    %s %s; %s; request %s, %s; %s", marker, quote(c.Command), outcome, span(c.Request), result, strings.Join(notes, ", "))
		}
	}
	failed, unknown := 0, 0
	for _, e := range r.Edits {
		switch e.Status {
		case "failed":
			failed++
		case "outcome_unknown":
			unknown++
		}
	}
	line("Supported edits: %d recorded (%d failed and not counted, %d possible with unknown outcome)", len(r.Edits), failed, unknown)
	for _, e := range r.Edits {
		if e.Status != "tool_success" {
			line("  %s", editText(e))
		}
	}
	if n := len(r.IgnoredRecordTypes); n > 0 {
		types := make([]string, 0, n)
		total := 0
		for t, count := range r.IgnoredRecordTypes {
			types = append(types, t)
			total += count
		}
		sort.Slice(types, func(i, j int) bool {
			if r.IgnoredRecordTypes[types[i]] != r.IgnoredRecordTypes[types[j]] {
				return r.IgnoredRecordTypes[types[i]] > r.IgnoredRecordTypes[types[j]]
			}
			return types[i] < types[j]
		})
		for i, t := range types {
			types[i] = fmt.Sprintf("%s %d", quote(t), r.IgnoredRecordTypes[t])
		}
		line("Ignored records that cannot carry a command or edit: %d (%s)", total, strings.Join(types, ", "))
	}
	if len(r.ContextCompactions) > 0 {
		var spans []string
		for _, c := range r.ContextCompactions {
			spans = append(spans, span(c))
		}
		line("Context compactions: %d at %s", len(r.ContextCompactions), strings.Join(spans, ", "))
	}
	window := "after the last supported edit"
	if r.LastEdit == nil {
		window = "no supported edit recorded, so every gap"
	}
	if len(r.Gaps) == 0 {
		line("Evidence gaps: none of the supported gap types were recorded.")
	} else {
		line("Evidence gaps (* highlighted: %s):", window)
	}
	for _, g := range r.Gaps {
		var positions []string
		for i, item := range g.Items {
			if i == maxGapPositions {
				positions = append(positions, "…")
				break
			}
			p := span(item.Ref)
			if item.Highlighted {
				p = "*" + p
			}
			if item.Detail != "" {
				p += " " + quote(item.Detail)
			}
			positions = append(positions, p)
		}
		line("  %s: %d (%d highlighted): %s", g.Description, g.Count, g.HighlightedCount, strings.Join(positions, "; "))
	}
	line("Limits: %s", strings.Join(r.Limits, " "))
	_, err := io.WriteString(w, b.String())
	return err
}

func span(r Ref) string {
	s := fmt.Sprintf("bytes %d-%d", r.Offset, r.EndOffset)
	if r.Generation > 1 {
		s += fmt.Sprintf(" (generation %d)", r.Generation)
	}
	return s
}

func scopeText(s Scope) string {
	where := " in " + quote(s.Workdir)
	if s.Workdir == "" {
		where = " (working directory not recorded)"
	}
	if s.Command != "" {
		return s.Tool + " via " + quote(s.Command) + where
	}
	parts := append([]string{s.Tool}, s.Packages...)
	parts = append(parts, s.Filters...)
	text := quote(strings.Join(parts, " "))
	if len(s.Env) > 0 {
		text += " env " + quote(strings.Join(s.Env, " "))
	}
	return text + where
}

func editText(e Edit) string {
	paths := "paths unknown"
	if len(e.Paths) > 0 {
		quoted := make([]string, len(e.Paths))
		for i, p := range e.Paths {
			quoted[i] = quote(p)
		}
		paths = strings.Join(quoted, ", ")
	}
	status := map[string]string{"tool_success": "tool reported success", "failed": "failed, not counted", "outcome_unknown": "possible edit, outcome unknown"}[e.Status]
	if e.OutcomeBasis != "" {
		status += ", " + e.OutcomeBasis
	}
	if e.Reason != "" {
		status += ": " + e.Reason
	}
	result := "no result"
	if e.Result != nil {
		result = "result " + span(*e.Result)
	}
	return fmt.Sprintf("%s %s (%s), request %s, %s", e.Tool, paths, status, span(e.Request), result)
}

func quote(s string) string {
	if r := []rune(s); len(r) > 200 {
		s = string(r[:199]) + "…"
	}
	return strconv.QuoteToASCII(s)
}
