package workspace

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Report describes one bounded observation, not an atomic filesystem snapshot.
type Report struct {
	SchemaVersion    int        `json:"schema_version"`
	Kind             string     `json:"kind"`
	ObservedAt       time.Time  `json:"observed_at"`
	Base             Base       `json:"base"`
	Coverage         string     `json:"coverage"`
	Total            int        `json:"total"`
	Worktrees        []Worktree `json:"worktrees"`
	InputFingerprint string     `json:"input_fingerprint,omitempty"`
}

type Base struct {
	Ref *string `json:"ref"`
	OID *string `json:"oid"`
}

// Worktree keys are scoped to a single report. Missing counts remain null.
type Worktree struct {
	Key      string   `json:"key"`
	Current  bool     `json:"current"`
	Branch   *string  `json:"branch"`
	Head     string   `json:"head"`
	OID      *string  `json:"oid"`
	Locked   bool     `json:"locked"`
	Prunable bool     `json:"prunable"`
	Path     *string  `json:"path"`
	State    string   `json:"state"`
	Changes  *Changes `json:"changes"`
	Ahead    *int     `json:"ahead"`
	Behind   *int     `json:"behind"`
	Gaps     []string `json:"gaps"`
	Action   string   `json:"action"`
}

func (w Worktree) priority() int {
	switch w.Action {
	case "resolve_conflicts":
		return 1
	case "inspect_checkout":
		return 2
	case "review_changes":
		return 3
	case "compare_commits":
		return 4
	}
	return 5
}

// Next ranks the full inventory, preferring current only within ties.
func (r Report) Next() *Worktree {
	var best *Worktree
	for i := range r.Worktrees {
		w := &r.Worktrees[i]
		if w.Action != "none" && (best == nil || w.priority() < best.priority()) {
			best = w
		}
	}
	return best
}

func (w *Worktree) classify() {
	w.Action = "none"
	switch {
	case w.Changes == nil:
		w.State, w.Action = "unknown", "inspect_checkout"
	case w.Changes.Conflicts > 0:
		w.State, w.Action = "conflicted", "resolve_conflicts"
	case *w.Changes != (Changes{}):
		w.State, w.Action = "changed", "review_changes"
	default:
		w.State = "clean"
		if w.Ahead != nil && *w.Ahead > 0 {
			w.Action = "compare_commits"
		}
	}
	slices.Sort(w.Gaps)
	w.Gaps = slices.Compact(w.Gaps)
}

func (w *Worktree) label(value string) *string {
	if !utf8.ValidString(value) {
		w.Gaps = append(w.Gaps, "metadata_encoding")
		return nil
	}
	return &value
}

type result struct {
	row          Worktree
	root, branch string
}

func assemble(at time.Time, base Base, results []result) Report {
	r := Report{SchemaVersion: 1, Kind: "workspace_status", ObservedAt: at.UTC(), Base: base, Coverage: "complete", Total: len(results), Worktrees: make([]Worktree, len(results))}
	slices.SortFunc(results, func(a, b result) int {
		if a.row.Current != b.row.Current {
			if a.row.Current {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(a.row.priority(), b.row.priority()), strings.Compare(a.branch, b.branch), strings.Compare(a.root, b.root))
	})
	for i, res := range results {
		res.row.Key = "w" + strconv.Itoa(i+1)
		if len(res.row.Gaps) > 0 {
			r.Coverage = "partial"
		}
		r.Worktrees[i] = res.row
	}
	return r
}
