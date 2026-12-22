package evidence

import (
	"context"
	"slices"
)

type ReviewReport struct {
	Boundary    Boundary
	Decision    Decision
	RuleVersion uint16
	Status      string
	Findings    []Finding
	Attention   []Ref
	Overflow    bool
	Gaps        []Gap
}

type reviewIndex struct {
	records                                     map[Ref]Record
	observations, effects, deliveries, coverage map[Ref][]Record
	grants, dispositions                        []Record
}

func indexTask(ctx context.Context, g Graph, s TaskSlice) (reviewIndex, error) {
	x := reviewIndex{records: map[Ref]Record{}, observations: map[Ref][]Record{}, effects: map[Ref][]Record{}, deliveries: map[Ref][]Record{}, coverage: map[Ref][]Record{}}
	for _, ref := range s.Members {
		if err := ctx.Err(); err != nil {
			return reviewIndex{}, err
		}
		r := g.records[ref]
		if r.Sensitivity == SensitivityContent || g.ambiguous[ref] {
			continue
		}
		x.records[ref] = r
		switch b := r.Body.(type) {
		case ObservationBody:
			if b.Launch != nil {
				x.deliveries[*b.Launch] = append(x.deliveries[*b.Launch], r)
			}
			// A forwarded copy can show delivery but cannot become another result.
			if len(r.Lineage) == 0 && b.State != nil {
				x.observations[*b.State] = append(x.observations[*b.State], r)
			}
		case GrantBody:
			x.grants = append(x.grants, r)
		case EffectBody:
			x.effects[b.Resource] = append(x.effects[b.Resource], r)
		case CoverageBody:
			if b.Subject != nil {
				x.coverage[*b.Subject] = append(x.coverage[*b.Subject], r)
			}
		case DispositionBody:
			if r.Basis == BasisHumanDecision {
				x.dispositions = append(x.dispositions, r)
			}
		}
	}
	return x, nil
}

// Evaluate has no ambient "latest" state. It operates on one task, one
// selected decision and the observations visible at the supplied cutoff.
func Evaluate(ctx context.Context, in ReviewInput) (ReviewReport, error) {
	v, err := ValidateInput(ctx, in)
	if err != nil {
		return ReviewReport{}, err
	}
	out := ReviewReport{Boundary: v.Snapshot.Boundary, Decision: in.Decision, RuleVersion: in.Rules.Version, Status: "observed", Gaps: v.Snapshot.Gaps}
	if in.Decision.Subject == (Ref{}) || len(in.Decision.Requested) == 0 {
		out.Status = "selection_required"
		return out, nil
	}
	// Withheld content is never used to form a task or grant, including via links.
	visible := make([]Record, 0, len(v.Records))
	for _, r := range v.Records {
		if r.Sensitivity != SensitivityContent {
			visible = append(visible, r)
		} else {
			out.Gaps = append(out.Gaps, Gap{r.Envelope.Key, "content_unavailable"})
		}
	}
	v.Records = visible
	graph, err := ResolveLinks(ctx, v)
	if err != nil {
		return ReviewReport{}, err
	}
	task, err := SliceTask(ctx, graph, in.Decision.Task)
	if err != nil {
		return ReviewReport{}, err
	}
	for _, ref := range task.Gaps {
		out.Gaps = append(out.Gaps, Gap{ref.Key, "missing_member"})
	}
	idx, err := indexTask(ctx, graph, task)
	if err != nil {
		return ReviewReport{}, err
	}
	if len(idx.records) == 0 {
		out.Status = "no_source"
	} else if len(out.Gaps) > 0 {
		out.Status = "partial"
	}
	for _, p := range in.Decision.Requested {
		if err := ctx.Err(); err != nil {
			return ReviewReport{}, err
		}
		f, err := idx.assess(ctx, in.Rules, p)
		if err != nil {
			return ReviewReport{}, err
		}
		f.ID = findingRef(in, f, idx)
		f.applyDisposition(idx.dispositions, in.Decision.At, in.Rules.Issuers)
		out.Findings = append(out.Findings, f)
	}
	slices.SortFunc(out.Findings, func(a, b Finding) int { return compareKey(a.Proposition.Key, b.Proposition.Key) })
	out.rank()
	if err := ctx.Err(); err != nil {
		return ReviewReport{}, err
	}
	return out, nil
}

func (x reviewIndex) assess(ctx context.Context, rules RuleSet, p Proposition) (Finding, error) {
	f := Finding{Proposition: p, Authority: AuthorityNotApplicable, Execution: ExecutionNotApplicable, Coverage: CoverageUnavailable, Disposition: "open"}
	input := AssessmentInput{Proposition: p, Members: p.Members, MembershipComplete: p.InventoryClosed}
	record := x.records[p.Subject]
	add := func(r Record, state AssessmentState) {
		role := EvidenceContextual
		switch state {
		case AssessmentSupported:
			role = EvidenceSupports
		case AssessmentContradicted:
			role = EvidenceOpposes
		}
		input.Evidence = append(input.Evidence, AssessmentEvidence{Ref: recordRef(r), Member: p.Subject, Role: role, Freshness: FreshnessCurrent, Applicability: ApplicabilityExact, ConflictGroup: "same_occurrence"})
	}
	switch p.Kind {
	case "permission_covers":
		f.Authority = AuthorityUnknown
		if a, ok := record.Body.(ActionBody); ok && a.Dispatch <= p.At && (record.Basis == BasisNativeTool || record.Basis == BasisServiceRecord) {
			auth, err := AssessAuthority(ctx, a, rules.Issuers, x.grants)
			if err != nil {
				return Finding{}, err
			}
			f.Authority = auth.Status
			f.Material = append(f.Material, auth.Grants...)
			if auth.Status == AuthorityCovered {
				add(record, AssessmentSupported)
			} else if auth.Status == AuthorityConflict {
				add(record, AssessmentContradicted)
			}
		}
	case "effect_confirmed", "effect_attributed":
		if a, ok := record.Body.(ActionBody); ok && (record.Basis == BasisServiceRecord || record.Basis == BasisNativeTool) && a.Target != nil && a.Dispatch > 0 && a.Dispatch <= p.At {
			for _, r := range x.effects[*a.Target] {
				effect := r.Body.(EffectBody)
				if effect.Point < a.Dispatch || effect.Point > p.At {
					continue
				}
				res := AssessEffect(a, ExecutionIndeterminate, r)
				if res.Confirmed && (p.Kind == "effect_confirmed" || res.Attributed) {
					add(r, AssessmentSupported)
					f.Execution = ExecutionConfirmed
				} else {
					add(r, AssessmentUnknown)
				}
			}
		}
	case "delivery":
		if d, ok := record.Body.(DelegationBody); ok {
			f.Background = d.Obligation == "background"
			for _, r := range x.deliveries[d.Launch] {
				res := AssessDelivery(d, p.At, r)
				if res.Delivered {
					add(r, AssessmentSupported)
				} else {
					add(r, AssessmentUnknown)
				}
			}
		}
	case "verifier_relation", "configuration_difference":
		f.compareDefinition(x, add)
	default:
		for _, r := range x.observations[p.Subject] {
			if err := ctx.Err(); err != nil {
				return Finding{}, err
			}
			b := r.Body.(ObservationBody)
			if b.Tested != p.Kind {
				continue
			}
			ev := AssessmentEvidence{Ref: recordRef(r), Member: p.Subject, Role: EvidenceContextual, Freshness: FreshnessCurrent, Applicability: ApplicabilityExact, ConflictGroup: "same_occurrence"}
			if b.Member != nil {
				ev.Member = *b.Member
			}
			switch {
			case p.Quantifier == QuantifierOne && ev.Member != p.Subject:
				ev.Role = EvidenceExcluded
			case len(p.Sources) > 0 && !slices.Contains(p.Sources, b.Producer):
				ev.Role = EvidenceExcluded
			case b.Evaluated != nil && *b.Evaluated != p.Subject:
				ev.Role = EvidenceExcluded
				f.Reason = "subject_mismatch"
			case b.Point == 0 || b.Point > p.At || p.Method != b.Method:
				ev.Role = EvidenceExcluded
				if p.Method != b.Method {
					f.Reason = "insufficient_method"
				}
			case p.Quantifier != QuantifierOne && !slices.Contains(p.Members, ev.Member):
				ev.Role = EvidenceExcluded
			case r.Basis == BasisRunnerReport || r.Basis == BasisServiceRecord || r.Basis == BasisSnapshot:
				state := observationState(p, b, r.Basis)
				if state == AssessmentSupported {
					ev.Role = EvidenceSupports
				}
				if state == AssessmentContradicted {
					ev.Role = EvidenceOpposes
				}
			}
			input.Evidence = append(input.Evidence, ev)
		}
	}
	f.Coverage = f.domainCoverage(x, input.Evidence)
	input.Coverage = f.Coverage
	f.Assessment = AssessProposition(input)
	if f.Assessment.State != AssessmentUnknown && (f.Reason == "insufficient_method" || f.Reason == "subject_mismatch") {
		f.Reason = ""
	}
	f.classify()
	return f, nil
}

func observationState(p Proposition, b ObservationBody, basis Basis) AssessmentState {
	switch p.Kind {
	case "check_executed":
		if basis == BasisRunnerReport {
			return AssessCheckExecution(CheckExecutionInput{Name: p.Key.ID, ReportPresent: true, Status: CheckStatus(b.Outcome), SubjectMatch: ComparisonSame}).State
		}
	case "suite_passed":
		if b.Suite != nil && basis == BasisRunnerReport {
			return AssessSuite(*b.Suite).State
		}
	case "metric_bound":
		if b.Measurement != nil && p.Metric != nil && basis == BasisRunnerReport && p.Environment != "" && p.Workload != "" {
			return AssessMetric(MetricAssessmentInput{Requirement: *p.Metric, Measurement: *b.Measurement, ExpectedEnvironment: p.Environment, ExpectedWorkload: p.Workload}).State
		}
	case "attempt_outcome", "behavior_observed", "state_matches":
		if p.Kind != "state_matches" && basis == BasisSnapshot {
			return AssessmentUnknown
		}
		if p.Kind == "behavior_observed" && (p.Method == (Ref{}) || basis != BasisRunnerReport) {
			return AssessmentUnknown
		}
		if p.Expected == "" || !oneOf(b.Outcome, "passed", "failed", "matched", "different", "success", "failure", "denied", "cancelled") {
			return AssessmentUnknown
		}
		if b.Outcome == p.Expected {
			return AssessmentSupported
		}
		if (oneOf(b.Outcome, "passed", "failed") && oneOf(p.Expected, "passed", "failed")) ||
			(oneOf(b.Outcome, "matched", "different") && oneOf(p.Expected, "matched", "different")) ||
			(oneOf(b.Outcome, "success", "failure", "denied", "cancelled") && oneOf(p.Expected, "success", "failure", "denied", "cancelled")) {
			return AssessmentContradicted
		}
	}
	return AssessmentUnknown
}
