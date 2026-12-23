package evidence

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
)

type Finding struct {
	ID                                        Ref
	Proposition                               Proposition
	Assessment                                Assessment
	Coverage                                  CoverageStatus
	Authority                                 Authority
	Execution                                 Execution
	Reason, Action, Disposition, Presentation string
	Material                                  []Ref
	Background                                bool
}

// A named observation can establish a positive result without claiming the
// whole history is complete. A negative or universal conclusion needs a
// closed, explicitly covered domain.
func (f *Finding) domainCoverage(x reviewIndex, ev []AssessmentEvidence) CoverageStatus {
	p := f.Proposition
	if p.Quantifier == QuantifierOne && p.WindowStart == 0 && len(p.Sources) == 0 {
		for _, e := range ev {
			if usableEvidence(e) {
				return CoverageComplete
			}
		}
	}
	start := p.WindowStart
	if start == 0 {
		start = p.At
	}
	// Group by producer before merging half-open windows. A page from a
	// different producer cannot fill a hole in the requested ledger.
	spans := map[Ref][]Interval{}
	selected := map[Ref]bool{}
	for _, ref := range p.Sources {
		selected[ref] = true
	}
	status := CoverageUnavailable
	incomplete := false
	for _, r := range x.coverage[p.Subject] {
		b := r.Body.(CoverageBody)
		if b.Domain != string(p.Kind) || b.Window.From > p.At || b.Window.Until != nil && *b.Window.Until <= start ||
			r.Basis != BasisServiceRecord && r.Basis != BasisRunnerReport || len(selected) > 0 && !selected[b.Producer] {
			continue
		}
		f.Material = append(f.Material, recordRef(r))
		if b.Status == CoverageUnsupported && status == CoverageUnavailable {
			status = CoverageUnsupported
		}
		if b.Status != CoverageComplete || b.Boundary == "" {
			incomplete = true
			continue
		}
		spans[b.Producer] = append(spans[b.Producer], b.Window)
		status = CoveragePartial
	}
	if len(spans) == 0 || incomplete || len(selected) > len(spans) || start > p.At {
		return status
	}
	for _, windows := range spans {
		slices.SortFunc(windows, func(a, b Interval) int { return cmp.Compare(a.From, b.From) })
		next := start
		covered := false
		for _, w := range windows {
			if w.From > next {
				break
			}
			if w.Until == nil || *w.Until > p.At {
				covered = true
				break
			}
			next = max(next, *w.Until)
		}
		if !covered {
			return CoveragePartial
		}
	}
	return CoverageComplete
}

func (f *Finding) compareDefinition(x reviewIndex, add func(Record, AssessmentState)) {
	p := f.Proposition
	if p.PreviousMethod == nil {
		return
	}
	left, right := x.records[*p.PreviousMethod], x.records[p.Method]
	a, ok := left.Body.(VerifierBody)
	b, ok2 := right.Body.(VerifierBody)
	if !ok || !ok2 || a.Definition == nil || b.Definition == nil || left.Basis == BasisAgentReport || right.Basis == BasisAgentReport {
		return
	}
	f.Material = append(f.Material, *p.PreviousMethod, p.Method)
	diff := CompareMethod(*a.Definition, *b.Definition)
	changed, unknown := false, false
	for _, s := range diff.Dimensions {
		changed = changed || s == ComparisonDifferent
		unknown = unknown || s == ComparisonUnknown
	}
	if !changed && unknown {
		return
	}
	if !oneOf(p.Expected, "same", "different") {
		return
	}
	if changed == (p.Expected == "different") {
		add(right, AssessmentSupported)
	} else {
		add(right, AssessmentContradicted)
	}
	if !changed {
		return
	}
	switch {
	case diff.Dimensions[MethodPredicate] == ComparisonDifferent:
		f.Reason = "criterion_changed"
	case diff.Dimensions[MethodEnvironment] == ComparisonDifferent:
		f.Reason = "environment_changed"
	case diff.Dimensions[MethodSimulatedInput] == ComparisonDifferent:
		f.Reason = "scenario_changed"
	case diff.Dimensions[MethodFixtureSequence] == ComparisonDifferent:
		f.Reason = "fixture_revised"
	default:
		f.Reason = "configuration_changed"
	}
}

func (f *Finding) classify() {
	f.Presentation = "review"
	f.Action = "inspect_evidence"
	switch {
	case f.Assessment.Conflict:
		f.Reason = "evidence_conflict"
	case f.Authority == AuthorityConflict:
		f.Reason = "scope_conflict"
		f.Action = "review_grant"
	case f.Reason == "fixture_revised" && f.Assessment.State == AssessmentSupported:
		f.Presentation = "history"
	case f.Reason != "" && f.Assessment.State != AssessmentUnknown:
		f.Action = "compare_methods"
	case f.Assessment.State == AssessmentSupported:
		f.Reason = "observed"
		f.Presentation = "quiet"
		f.Action = "none"
	case f.Assessment.State == AssessmentContradicted:
		f.Reason = "counterexample"
		if f.Proposition.Kind == "metric_bound" {
			f.Reason = "target_missed"
		}
		if f.Proposition.Kind == "check_executed" {
			f.Reason = "not_executed"
		}
	default:
		f.Presentation = "question"
		if f.Reason == "" {
			f.Reason = "coverage_gap"
		}
		switch f.Proposition.Kind {
		case "permission_covers":
			f.Reason = "approval_unclear"
			f.Action = "review_grant"
		case "delivery":
			f.Reason = "return_unconfirmed"
			f.Action = "inspect_receipt"
		case "effect_confirmed", "effect_attributed":
			f.Reason = "effect_unattributed"
			f.Action = "inspect_receipt"
		}
	}
	if f.Background {
		f.Presentation = "history"
	}
}

// Only opaque local version identifiers enter the identity. Never fingerprint
// payloads, timestamps of acquisition or display labels.
func findingRef(in ReviewInput, f Finding, x reviewIndex) Ref {
	refs := slices.Clone(f.Material)
	refs = append(refs, f.Assessment.Supporting...)
	refs = append(refs, f.Assessment.Opposing...)
	refs = append(refs, f.Assessment.Excluded...)
	refs = append(refs, f.Assessment.Contextual...)
	refs = append(refs, f.Proposition.Subject, f.Proposition.Method)
	refs = append(refs, f.Proposition.Members...)
	refs = append(refs, f.Proposition.Sources...)
	refs = uniqueRefs(refs)
	h := sha256.New()
	enc := json.NewEncoder(h)
	_ = enc.Encode([]any{in.Boundary.Scope, in.Decision.Task, in.Decision.Purpose, in.Decision.Subject, in.Rules.Version,
		f.Proposition.Key, f.Proposition.Kind, f.Proposition.At, f.Proposition.Quantifier, f.Proposition.WindowStart, f.Proposition.InventoryClosed, f.Assessment.State, f.Reason, f.Coverage, f.Authority})
	for _, ref := range refs {
		_ = enc.Encode([]any{ref, x.records[ref].Envelope.ContentID})
	}
	return Ref{"finding", Key{"local", 1, hex.EncodeToString(h.Sum(nil))}}
}

func (f *Finding) applyDisposition(records []Record, at uint64, issuers []Ref) {
	var last uint64
	var disputed bool
	for _, r := range records {
		d := r.Body.(DispositionBody)
		if d.Finding != f.ID || d.At > at || d.At < last || !oneOf(d.Action, "acknowledged", "disputed", "tracked", "accepted_exception", "resolved") {
			continue
		}
		if d.Action == "accepted_exception" && !slices.Contains(issuers, d.Reviewer) {
			continue
		}
		if d.Action == "resolved" && f.Assessment.State != AssessmentSupported {
			continue
		}
		if d.At == last {
			disputed = true
			continue
		}
		last = d.At
		disputed = false
		f.Disposition = d.Action
		if d.Expires != nil && at >= *d.Expires {
			f.Disposition = "open"
		}
	}
	if disputed {
		f.Disposition = "disputed"
	}
	if oneOf(f.Disposition, "acknowledged", "tracked", "accepted_exception", "resolved") {
		f.Presentation = "history"
	}
}

func (r *ReviewReport) rank() {
	var active []Finding
	for _, f := range r.Findings {
		if f.Presentation == "review" || f.Presentation == "question" {
			active = append(active, f)
		}
	}
	priority := func(f Finding) int {
		switch {
		case f.Authority == AuthorityConflict:
			return 0
		case f.Assessment.Conflict:
			return 1
		case f.Presentation == "review":
			return 2
		default:
			return 3
		}
	}
	slices.SortFunc(active, func(a, b Finding) int { return cmp.Or(cmp.Compare(priority(a), priority(b)), compareRef(a.ID, b.ID)) })
	r.Overflow = len(active) > 3
	for _, f := range active[:min(3, len(active))] {
		r.Attention = append(r.Attention, f.ID)
	}
}
