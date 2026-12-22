// Package handoff projects one workspace observation into portable evidence.
package handoff

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/shbhmrzd/agentview/internal/workspace"
)

// Evidence is the projection input for an explicit session selection. Its
// strings are enum values, never labels, native identifiers or diagnostic text.
type Evidence struct {
	Selection        string
	Provider         string
	Revision         string
	Gap              string
	Checks           []Check
	NoCheckAfterEdit bool
}

// Check summarizes recorded results by tool family without command arguments.
type Check struct {
	Scope   string `json:"scope"`
	Outcome string `json:"outcome"`
	Count   int    `json:"count"`
}

type Brief struct {
	Kind          string         `json:"kind"`
	SchemaVersion int            `json:"schema_version"`
	ObservedAt    time.Time      `json:"observed_at"`
	AgeSeconds    int64          `json:"age_seconds"`
	Workspace     workspaceFacts `json:"workspace"`
	Selection     selectionFacts `json:"selection"`
	Sources       []sourceFacts  `json:"sources"`
	NextAction    string         `json:"next_action"`
	Refresh       string         `json:"refresh"`
}

type workspaceFacts struct {
	Alias          string   `json:"alias"`
	Git            gitFacts `json:"git"`
	OtherWorktrees int      `json:"other_worktrees"`
	OthersChanged  int      `json:"other_worktrees_changed"`
	OthersUnknown  int      `json:"other_worktrees_unknown"`
}

type gitFacts struct {
	Head    string   `json:"head"`
	State   string   `json:"state"`
	Changes *changes `json:"changes"`
	Ahead   *int     `json:"ahead"`
	Behind  *int     `json:"behind"`
	Gaps    []string `json:"gaps"`
}

type changes struct {
	Staged           int `json:"staged"`
	Unstaged         int `json:"unstaged"`
	UntrackedEntries int `json:"untracked_entries"`
	Conflicts        int `json:"conflicts"`
}

type selectionFacts struct {
	State    string `json:"state"`
	Provider string `json:"provider,omitempty"`
	Gap      string `json:"gap,omitempty"`
}

type sourceFacts struct {
	Alias            string  `json:"alias"`
	WorktreeAlias    string  `json:"worktree_alias"`
	Provider         string  `json:"provider"`
	Association      string  `json:"association"`
	Verification     string  `json:"verification"`
	Revision         string  `json:"initial_revision"`
	Checks           []Check `json:"checks"`
	NoCheckAfterEdit bool    `json:"no_check_after_edit,omitempty"`
}

const refresh = "Refresh this brief with agentview resume in the intended checkout before relying on it."

// Build emits only enumerated facts, counts, and aliases generated here.
func Build(r workspace.Report, e Evidence) (Brief, error) {
	var current *workspace.Worktree
	for i := range r.Worktrees {
		if r.Worktrees[i].Current {
			if current != nil {
				return Brief{}, errors.New("handoff requires exactly one selected worktree")
			}
			current = &r.Worktrees[i]
		}
	}
	if current == nil {
		return Brief{}, errors.New("handoff requires exactly one selected worktree")
	}

	b := Brief{
		Kind: "handoff", SchemaVersion: 1, ObservedAt: r.ObservedAt.UTC(),
		AgeSeconds: int64(max(0, time.Since(r.ObservedAt)) / time.Second),
		Workspace:  workspaceFacts{Alias: "w1", Git: projectGit(*current)},
		Sources:    []sourceFacts{},
		Refresh:    refresh,
	}
	for i := range r.Worktrees {
		w := &r.Worktrees[i]
		if w == current {
			continue
		}
		b.Workspace.OtherWorktrees++
		switch c := projectChanges(w.Changes); {
		case c == nil:
			b.Workspace.OthersUnknown++
		case *c != (changes{}):
			b.Workspace.OthersChanged++
		}
	}

	if e.Selection == "selected" && slices.Contains(current.Gaps, "identity_changed") {
		e.Selection, e.Gap = "unavailable", "checkout_changed"
	}
	b.Selection, b.Sources = projectEvidence(e, b.Workspace.Alias)
	b.NextAction = b.nextAction()
	return b, nil
}

func projectGit(w workspace.Worktree) gitFacts {
	facts := gitFacts{
		Head: "unknown", State: "unknown", Changes: projectChanges(w.Changes),
		Ahead: copyCount(w.Ahead), Behind: copyCount(w.Behind), Gaps: []string{},
	}
	switch w.Head {
	case "branch", "detached", "unborn":
		facts.Head = w.Head
	}
	switch c := facts.Changes; {
	case c == nil:
	case c.Conflicts > 0:
		facts.State = "conflicted"
	case *c != (changes{}):
		facts.State = "changed"
	default:
		facts.State = "clean"
	}
	for _, gap := range w.Gaps {
		switch gap {
		case "comparison_failed", "filter_config", "identity_changed", "metadata_encoding",
			"missing_base", "output_limit", "prunable", "shallow", "status_unreadable",
			"timeout", "unavailable", "unborn", "unrelated":
		default:
			gap = "unknown_gap"
		}
		facts.Gaps = append(facts.Gaps, gap)
	}
	slices.Sort(facts.Gaps)
	facts.Gaps = slices.Compact(facts.Gaps)
	return facts
}

func projectChanges(c *workspace.Changes) *changes {
	if c == nil || min(c.Staged, c.Unstaged, c.UntrackedEntries, c.Conflicts) < 0 {
		return nil
	}
	return &changes{c.Staged, c.Unstaged, c.UntrackedEntries, c.Conflicts}
}

func copyCount(count *int) *int {
	if count == nil || *count < 0 {
		return nil
	}
	n := *count
	return &n
}

func projectEvidence(e Evidence, worktree string) (selectionFacts, []sourceFacts) {
	sources := []sourceFacts{}
	if e.Selection == "not_requested" || (e.Selection == "" && e.Gap == "" && e.Provider == "") {
		return selectionFacts{State: "not_requested"}, sources
	}
	selection := selectionFacts{State: "unavailable", Gap: safeGap(e.Gap)}
	switch e.Provider {
	case "claude", "codex":
		selection.Provider = e.Provider
	}
	if selection.Gap == "" && e.Selection != "selected" {
		selection.Gap = "selection_required"
	}
	if selection.Gap == "" && selection.Provider == "" {
		selection.Gap = "unsupported_provider"
	}
	if e.Selection != "selected" || selection.Provider == "" {
		return selection, sources
	}
	switch selection.Gap {
	case "", "content_not_authorized", "content_unavailable", "no_recorded_checks":
	default:
		return selection, sources
	}
	source := sourceFacts{
		Alias: "s1", WorktreeAlias: worktree, Provider: selection.Provider,
		Association: "user_associated", Verification: "recorded_session_only",
		Revision: "unknown", Checks: []Check{},
	}
	if selection.Gap == "" || selection.Gap == "no_recorded_checks" {
		switch e.Revision {
		case "matches", "different":
			source.Revision = e.Revision
		}
	}
	if selection.Gap == "" {
		for _, check := range e.Checks {
			if !safeCheck(check) {
				selection.Gap = "content_unavailable"
				source.Revision = "unknown"
				source.Checks = []Check{}
				break
			}
			source.Checks = append(source.Checks, check)
		}
		if selection.Gap == "" && len(source.Checks) == 0 {
			selection.Gap = "no_recorded_checks"
		}
	}
	if selection.Gap == "" || selection.Gap == "no_recorded_checks" {
		source.NoCheckAfterEdit = e.NoCheckAfterEdit
	}
	selection.State = "selected"
	return selection, append(sources, source)
}

func safeGap(gap string) string {
	switch gap {
	case "", "unsupported_provider", "missing_source", "incomplete_scan", "ambiguous_source",
		"invalid_source", "checkout_mismatch", "source_changed", "content_not_authorized",
		"content_unavailable", "no_recorded_checks", "checkout_changed", "checkout_unavailable",
		"source_limit", "selection_required":
		return gap
	default:
		return "invalid_source"
	}
}

func safeCheck(check Check) bool {
	switch check.Scope {
	case "go_test", "go_build", "go_vet":
	default:
		return false
	}
	switch check.Outcome {
	case "pass", "pass_cached", "fail", "no_tests", "unknown":
		return check.Count > 0
	default:
		return false
	}
}

func (b Brief) nextAction() string {
	w := b.Workspace
	switch w.Git.State {
	case "conflicted":
		return "Resolve the Git conflicts in the selected checkout."
	case "unknown":
		return "Inspect the selected checkout with agentview status --paths."
	}
	for _, source := range b.Sources {
		if source.Revision == "different" {
			return "Rerun the relevant checks on the selected checkout's current revision."
		}
		if slices.ContainsFunc(source.Checks, func(c Check) bool { return c.Outcome == "fail" }) {
			return "Investigate the recorded failures in the selected checkout."
		}
		if source.NoCheckAfterEdit {
			return "Rerun the relevant checks after the most recent recorded edit."
		}
	}
	switch b.Selection.Gap {
	case "content_not_authorized", "no_recorded_checks":
		return "Run the relevant checks in the selected checkout if verification is needed."
	case "":
	default:
		return "Confirm the intended checkout and session before using session evidence."
	}
	if w.Git.State == "changed" {
		return "Review the changes in the selected checkout."
	}
	if w.OthersChanged > 0 {
		return "Use agentview status --paths to locate the other worktrees with changes."
	}
	if len(w.Git.Gaps) > 0 || w.OthersUnknown > 0 {
		return "Use agentview status --paths to inspect the Git observation gaps."
	}
	return "Confirm the objective for the selected checkout."
}

func (b Brief) Text() string {
	var out strings.Builder
	w, g := b.Workspace, b.Workspace.Git
	fmt.Fprintf(&out, "Handoff for %s\nObserved %s (%ds old at generation)\n", w.Alias, b.ObservedAt.Format(time.RFC3339), b.AgeSeconds)
	fmt.Fprintf(&out, "Git state: %s (HEAD: %s)\n", g.State, g.Head)
	if c := g.Changes; c != nil {
		fmt.Fprintf(&out, "Staged: %d, unstaged: %d, untracked entries: %d, conflicts: %d\n", c.Staged, c.Unstaged, c.UntrackedEntries, c.Conflicts)
	}
	if g.Ahead != nil && g.Behind != nil {
		fmt.Fprintf(&out, "Local comparison base: %d ahead, %d behind\n", *g.Ahead, *g.Behind)
	}
	if len(g.Gaps) > 0 {
		fmt.Fprintf(&out, "Git gaps: %s\n", strings.Join(g.Gaps, ", "))
	}
	if w.OtherWorktrees > 0 {
		fmt.Fprintf(&out, "Other worktrees: %d (%d with changes, %d unknown)\n", w.OtherWorktrees, w.OthersChanged, w.OthersUnknown)
	}

	switch b.Selection.State {
	case "not_requested":
		out.WriteString("Git only. No session selected.\n")
	case "unavailable":
		out.WriteString("Git only. Session association unavailable.\n")
	}
	if b.Selection.Gap != "" {
		fmt.Fprintf(&out, "Session gap: %s\n", b.Selection.Gap)
	}
	for _, source := range b.Sources {
		fmt.Fprintf(&out, "User-associated %s session %s for %s. Verification: recorded session only.\n", source.Provider, source.Alias, source.WorktreeAlias)
		switch source.Revision {
		case "matches":
			out.WriteString("Initial session revision matches observed HEAD. Dirty-file equality remains unknown.\n")
		case "different":
			out.WriteString("Initial session revision differs from observed HEAD.\n")
		default:
			out.WriteString("Initial session revision is unknown.\n")
		}
		if source.NoCheckAfterEdit {
			out.WriteString("No check result was established after the most recent recorded edit.\n")
		}
		for _, check := range source.Checks {
			fmt.Fprintf(&out, "%s: %s (%d)\n", strings.ReplaceAll(check.Scope, "_", " "), strings.ReplaceAll(check.Outcome, "_", " "), check.Count)
		}
	}
	fmt.Fprintf(&out, "Next step: %s\n%s\n", b.NextAction, b.Refresh)
	return out.String()
}
