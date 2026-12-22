package evidence

// Projection is the only view intended for sharing. Integers are positions
// within this report. They are never local occurrence or reviewer identifiers.
type Projection struct {
	Status        string
	Purpose       Purpose
	Cutoff        uint64
	Retrospective bool
	Version       uint16
	GapCount      int
	Items         []ProjectedFinding
	Attention     []int
	Overflow      bool
}

type ProjectedFinding struct {
	Kind                                       PropositionKind
	State                                      AssessmentState
	Conflict                                   bool
	Reason, Action, Presentation, Disposition  string
	Authority                                  Authority
	Execution                                  Execution
	Coverage                                   CoverageStatus
	Supporting, Opposing, Contextual, Excluded []int
}

func Project(r ReviewReport) Projection {
	out := Projection{Cutoff: r.Boundary.KnownThrough, Retrospective: r.Decision.Retrospective, Version: r.RuleVersion, GapCount: len(r.Gaps), Overflow: r.Overflow}
	if validPurpose(r.Decision.Purpose) {
		out.Purpose = r.Decision.Purpose
	}
	if oneOf(r.Status, "observed", "partial", "selection_required", "no_source") {
		out.Status = r.Status
	}
	aliases := map[Ref]int{}
	local := func(refs []Ref) []int {
		var ids []int
		for _, ref := range refs {
			if aliases[ref] == 0 {
				aliases[ref] = len(aliases) + 1
			}
			ids = append(ids, aliases[ref])
		}
		return ids
	}
	positions := map[Ref]int{}
	for i, f := range r.Findings {
		positions[f.ID] = i + 1
		a := f.Assessment
		p := ProjectedFinding{Conflict: a.Conflict, Supporting: local(a.Supporting), Opposing: local(a.Opposing), Contextual: local(a.Contextual), Excluded: local(a.Excluded)}
		if knownProposition(f.Proposition.Kind) {
			p.Kind = f.Proposition.Kind
		}
		if oneOf(string(a.State), "supported", "contradicted", "partial", "unknown") {
			p.State = a.State
		}
		if oneOf(f.Reason, "observed", "scope_conflict", "evidence_conflict", "target_missed", "not_executed", "coverage_gap", "return_unconfirmed", "approval_unclear", "effect_unattributed", "insufficient_method", "counterexample", "criterion_changed", "scenario_changed", "environment_changed", "configuration_changed", "fixture_revised", "scenario_recovered", "subject_mismatch", "input_changed") {
			p.Reason = f.Reason
		}
		if oneOf(f.Action, "none", "inspect_evidence", "review_grant", "inspect_receipt", "compare_methods") {
			p.Action = f.Action
		}
		if oneOf(f.Presentation, "quiet", "review", "question", "history") {
			p.Presentation = f.Presentation
		}
		if oneOf(f.Disposition, "open", "acknowledged", "disputed", "tracked", "resolved", "accepted_exception") {
			p.Disposition = f.Disposition
		}
		if oneOf(string(f.Authority), "covered", "conflict", "unknown", "needs_confirmation", "not_applicable") {
			p.Authority = f.Authority
		}
		if validExecution(f.Execution) {
			p.Execution = f.Execution
		}
		if oneOf(string(f.Coverage), "complete", "partial", "unsupported", "unavailable") {
			p.Coverage = f.Coverage
		}
		out.Items = append(out.Items, p)
	}
	for _, ref := range r.Attention {
		if pos := positions[ref]; pos != 0 && len(out.Attention) < 3 {
			out.Attention = append(out.Attention, pos)
		}
	}
	return out
}
