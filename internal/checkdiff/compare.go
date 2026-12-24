package checkdiff

import (
	"cmp"
	"slices"
)

// Totals count test identities. A package or suite can also fail independently.
type Totals struct {
	Passed     int  `json:"passed"`
	Failed     int  `json:"failed"`
	Skipped    int  `json:"skipped"`
	Unknown    int  `json:"unknown"`
	RunFailed  bool `json:"run_failed"`
	Incomplete bool `json:"incomplete"`
}
type Change struct {
	Kind   string `json:"kind"`
	Before Status `json:"before"`
	After  Status `json:"after"`
	Test   *ID    `json:"test,omitempty"`
}

type Report struct {
	Verdict   string         `json:"verdict"`
	Baseline  Totals         `json:"baseline"`
	Candidate Totals         `json:"candidate"`
	Issues    []string       `json:"issues"`
	Changes   map[string]int `json:"changes"`
	Examples  []Change       `json:"examples"`
	Omitted   int            `json:"omitted"`
}

func totals(run Run) Totals {
	t := Totals{RunFailed: run.Failed, Incomplete: run.Incomplete}
	for _, s := range run.Tests {
		switch s {
		case Passed:
			t.Passed++
		case Failed:
			t.Failed++
			t.RunFailed = true
		case Skipped:
			t.Skipped++
		default:
			t.Unknown++
			t.Incomplete = true
		}
	}
	return t
}

const absent Status = "absent"

func change(before, after Status) string {
	switch {
	case before == Failed && after == absent:
		return "failure_missing"
	case before == Failed && after == Skipped:
		return "failure_skipped"
	case before == Failed && after == Passed:
		return "failure_now_passing"
	case before == Failed && after == Failed:
		return "still_failing"
	case after == Failed:
		return "new_failure"
	case after == absent:
		return "test_missing"
	case after == Skipped && before != Skipped:
		return "newly_skipped"
	case after == Unknown || before == Unknown:
		return "unknown_result"
	case before == absent:
		return "test_added"
	case before == Skipped && after == Passed:
		return "skip_now_passing"
	default:
		return ""
	}
}

// Prioritize loss of failure evidence over added or recovered tests. The
// preview cap must never affect totals, the verdict or strict exit status.
var priority = []string{"failure_missing", "failure_skipped", "still_failing", "new_failure", "test_missing", "newly_skipped", "unknown_result", "failure_now_passing", "skip_now_passing", "test_added"}

func Compare(before, after Run, reveal bool) Report {
	b, c := totals(before), totals(after)
	r := Report{Baseline: b, Candidate: c, Issues: []string{}, Examples: []Change{}, Changes: make(map[string]int)}
	ids := make([]ID, 0, len(before.Tests)+len(after.Tests))
	for id := range before.Tests {
		ids = append(ids, id)
	}
	for id := range after.Tests {
		if _, ok := before.Tests[id]; !ok {
			ids = append(ids, id)
		}
	}
	slices.SortFunc(ids, func(a, b ID) int {
		return cmp.Or(cmp.Compare(a.Suite, b.Suite), cmp.Compare(a.Class, b.Class), cmp.Compare(a.Name, b.Name))
	})
	const limit = 100
	samples := map[string][]Change{}
	for _, id := range ids {
		from, ok := before.Tests[id]
		if !ok {
			from = absent
		}
		to, ok := after.Tests[id]
		if !ok {
			to = absent
		}
		kind := change(from, to)
		if kind == "" {
			continue
		}
		r.Changes[kind]++
		if len(samples[kind]) >= limit {
			continue
		}
		x := Change{Kind: kind, Before: from, After: to}
		if reveal {
			x.Test = &id
		}
		samples[kind] = append(samples[kind], x)
	}
	for _, kind := range priority {
		n := min(limit-len(r.Examples), len(samples[kind]))
		r.Examples = append(r.Examples, samples[kind][:n]...)
		r.Omitted += r.Changes[kind] - n
	}
	if b.Incomplete {
		r.Issues = append(r.Issues, "baseline_incomplete")
	}
	if c.Incomplete {
		r.Issues = append(r.Issues, "candidate_incomplete")
	}
	if b.Passed+b.Failed == 0 {
		r.Issues = append(r.Issues, "no_baseline_tests_executed")
	}
	if c.Passed+c.Failed == 0 {
		r.Issues = append(r.Issues, "no_candidate_tests_executed")
	}
	if b.RunFailed && b.Failed == 0 {
		r.Issues = append(r.Issues, "baseline_failure_unattributed")
	}
	if c.RunFailed {
		r.Issues = append(r.Issues, "candidate_failed")
	}
	for _, kind := range []string{"failure_missing", "failure_skipped", "test_missing", "newly_skipped"} {
		if r.Changes[kind] > 0 {
			r.Issues = append(r.Issues, kind)
		}
	}
	r.Verdict = "no_findings"
	if len(r.Issues) > 0 {
		r.Verdict = "review_required"
	}
	return r
}
