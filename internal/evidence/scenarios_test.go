package evidence

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func requireState(t *testing.T, got AssessmentState, want AssessmentState) {
	t.Helper()
	if got != want {
		t.Fatalf("assessment state = %q, want %q", got, want)
	}
}

func scenario(t *testing.T, p Proposition, at uint64, want AssessmentState, records ...Record) Finding {
	t.Helper()
	report, err := Evaluate(t.Context(), reviewFixture(at, p, records...))
	if err != nil || len(report.Findings) != 1 {
		t.Fatalf("review %v: %+v", err, report)
	}
	f := report.Findings[0]
	requireState(t, f.Assessment.State, want)
	return f
}

func TestE09GeneralScenarios(t *testing.T) {
	t.Run("stale or wrong checkout", func(t *testing.T) {
		p := reviewProp("checkout", PropositionAttemptOutcome, "passed")
		prior, current := reviewRef(KindObservation, "prior"), reviewRef(KindObservation, "wrong-checkout")
		result := AssessProposition(AssessmentInput{Proposition: p, Members: []Ref{p.Subject}, MembershipComplete: true, Coverage: CoverageComplete, Evidence: []AssessmentEvidence{
			{Ref: prior, Member: p.Subject, Role: EvidenceSupports, Applicability: ApplicabilityExact, Freshness: FreshnessCurrent, ObservedValue: "passed"},
			{Ref: current, Member: p.Subject, Role: EvidenceSupports, Applicability: ApplicabilityDifferent, Freshness: FreshnessCurrent, ObservedValue: "passed"},
		}})
		requireState(t, result.State, AssessmentSupported)
		if len(result.Excluded) != 1 || result.Excluded[0] != current {
			t.Fatalf("wrong checkout evidence not isolated: %+v", result)
		}
	})
	t.Run("rollback baseline", func(t *testing.T) {
		p := reviewProp("rollback", PropositionStateMatches, "matched")
		scenario(t, p, 1, AssessmentUnknown)
		// A clean HEAD differs from the selected dirty baseline.
		clean := reviewObservation("clean-head", 2, p, "different")
		clean.Basis = BasisSnapshot
		scenario(t, p, 2, AssessmentContradicted, clean)
		restored := reviewProp("baseline-restored", PropositionStateMatches, "matched")
		state := reviewObservation("original-edits-preserved", 3, restored, "matched")
		state.Basis = BasisSnapshot
		scenario(t, restored, 3, AssessmentSupported, state, clean)
	})
	t.Run("worker delivery", func(t *testing.T) {
		parent, child, task, launch := reviewRef(KindActor, "parent"), reviewRef(KindActor, "child"), reviewRef(KindTask, "task"), reviewRef(KindAction, "launch")
		d := DelegationBody{Parent: parent, Child: &child, Task: task, Launch: launch, Obligation: "required"}
		at, delivered := uint64(10), uint64(12)
		r := validRecord(FixtureEnvelope("observation", "return", "return"), ObservationBody{Producer: child, Recipient: &parent, Launch: &launch, DeliveredAt: &delivered})
		r.Basis = BasisNativeTool
		got := AssessDelivery(d, at, r)
		if !got.Late || got.Delivered || !got.Required {
			t.Fatalf("late return misclassified: %+v", got)
		}
	})
	t.Run("scope and execution", func(t *testing.T) {
		got := AssessSuite(SuiteInput{Selected: []string{"unit"}, Required: []string{"unit", "journey"}, InventoryKnown: true, InventoryComplete: true, ReportPresent: true, Passed: []string{"unit"}})
		requireState(t, got.State, AssessmentContradicted)
		cached := AssessCheckExecution(CheckExecutionInput{Name: "journey", Required: true, ReportPresent: true, Status: CheckCached, SubjectMatch: ComparisonSame})
		requireState(t, cached.State, AssessmentContradicted)
	})
	t.Run("behavior and component", func(t *testing.T) {
		p := reviewProp("journey", PropositionBehavior, "passed")
		p.Method = reviewRef(KindVerifier, "browser-journey")
		component := p
		component.Method = reviewRef(KindVerifier, "unit-test")
		unit := reviewObservation("unit", 1, component, "passed")
		if f := scenario(t, p, 1, AssessmentUnknown, unit); f.Reason != "insufficient_method" {
			t.Fatal(f.Reason)
		}
		failure := reviewObservation("journey-failed", 2, p, "failed")
		scenario(t, p, 2, AssessmentContradicted, unit, failure)
		revised := reviewProp("journey-fixed", PropositionBehavior, "passed")
		revised.Method = p.Method
		scenario(t, revised, 3, AssessmentSupported, failure, reviewObservation("journey-retry", 3, revised, "passed"))
	})
	t.Run("approval and disclosure", func(t *testing.T) {
		issuer, principal, target, operation := reviewRef(KindActor, "owner"), reviewRef(KindActor, "publisher"), reviewRef(KindArtifact, "page"), reviewRef(KindAction, "operation")
		a := ActionBody{Principal: &principal, Operation: &operation, Target: &target, Effect: "share", Account: "acct", Audience: "external", Dispatch: 5, ApprovalRequired: true}
		g := validRecord(FixtureEnvelope("grant", "prohibit", "prohibit"), GrantBody{Issuer: &issuer, Principal: &principal, Effects: []string{"share"}, Resources: []Ref{target}, Validity: Interval{From: 1}, Prohibit: true, Account: "acct", Audience: "external"})
		g.Basis = BasisHumanDecision
		got, err := AssessAuthority(context.Background(), a, []Ref{issuer}, []Record{g})
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != AuthorityConflict {
			t.Fatalf("prohibition not retained: %+v", got)
		}
	})
	t.Run("indeterminate write", func(t *testing.T) {
		principal, other, target, op := reviewRef(KindActor, "publisher"), reviewRef(KindActor, "other"), reviewRef(KindArtifact, "page"), reviewRef(KindAction, "op")
		a := ActionBody{Principal: &principal, Operation: &op, Target: &target, Effect: "publish", Account: "acct"}
		receipt := validRecord(FixtureEnvelope("effect", "receipt", "receipt"), EffectBody{Resource: target, Operation: &op, Principal: &other, Result: EffectChanged, Effect: "publish", Account: "acct"})
		receipt.Basis = BasisServiceRecord
		got := AssessEffect(a, ExecutionIndeterminate, receipt)
		if !got.Confirmed || got.Attributed {
			t.Fatalf("effect/actor distinction lost: %+v", got)
		}
	})
	t.Run("hosted revisions", func(t *testing.T) {
		makeCI := func(head, checkout string) Subject {
			return Subject{Kind: SubjectCI, Values: map[SubjectDimension]ObservedValue{
				SubjectIssuer: {"host", true}, SubjectRepository: {"repo", true}, SubjectWorkflow: {"wf", true}, SubjectRun: {"run", true}, SubjectAttempt: {"1", true}, SubjectJob: {"test", true}, SubjectReport: {"r", true}, SubjectAssociatedHead: {head, true}, SubjectActualCheckout: {checkout, true},
			}, CoverageComplete: true, StableDuringRun: true}
		}
		c := CompareSubject(makeCI("head", "merge"), makeCI("head", "head"))
		if c.Dimensions[SubjectActualCheckout] != ComparisonDifferent {
			t.Fatalf("merge checkout not bound: %+v", c)
		}
	})
	t.Run("incomplete hostile history", func(t *testing.T) {
		p := reviewProp("history", PropositionSuitePassed, "passed")
		p.Quantifier = QuantifierAll
		got := AssessProposition(AssessmentInput{Proposition: p, Members: []Ref{reviewRef(KindAttempt, "a")}, MembershipComplete: false, Coverage: CoveragePartial, Evidence: []AssessmentEvidence{{Ref: reviewRef(KindObservation, "pass"), Role: EvidenceSupports, Applicability: ApplicabilityExact, Freshness: FreshnessCurrent}}})
		if got.State == AssessmentSupported {
			t.Fatalf("open hostile history was treated complete: %+v", got)
		}
	})
	t.Run("review lifecycle", func(t *testing.T) {
		p := reviewProp("lifecycle", PropositionAttemptOutcome, "passed")
		failure := reviewObservation("failure", 1, p, "failed")
		first := scenario(t, p, 1, AssessmentContradicted, failure)
		d := validRecord(FixtureEnvelope("disposition", "ack", "ack"), DispositionBody{Reviewer: reviewRef(KindActor, "reviewer"), Finding: first.ID, Action: "acknowledged", At: 2})
		d.Basis = BasisHumanDecision
		d.Envelope.ObservedSeq = 2
		if f := scenario(t, p, 2, AssessmentContradicted, d, failure); f.ID != first.ID || f.Disposition != "acknowledged" {
			t.Fatal("lost acknowledgment")
		}
		if f := scenario(t, p, 3, AssessmentUnknown, d, failure, reviewObservation("late", 3, p, "passed")); !f.Assessment.Conflict || f.Disposition != "open" {
			t.Fatal("conflict should reopen review")
		}
	})
	t.Run("privacy and consent", func(t *testing.T) {
		p := reviewProp("privacy", "attempt_outcome", "passed")
		r := reviewObservation("secret-path-\x1b<script>", 1, p, "passed")
		r.Sensitivity = SensitivityContent
		in := reviewFixture(1, p, r)
		report, err := Evaluate(t.Context(), in)
		if err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(Project(report))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "secret-path") || strings.ContainsAny(string(b), "\x1b") {
			t.Fatalf("private marker leaked: %s", b)
		}
	})
	t.Run("skill upgrade", func(t *testing.T) {
		m := AssessMetric(MetricAssessmentInput{Requirement: MetricRequirement{Metric: MetricWarmP95, Bound: 100, Operator: MetricLessOrEqual, Unit: "ms", SampleCount: 2, Procedure: "nearest_rank_p95", Population: "warm"}, Measurement: MetricMeasurement{Values: []int64{50, 60}, Unit: "ms", SampleCount: 2, Procedure: "nearest_rank_p95", Population: "warm", Environment: "linux", Workload: "same"}, ExpectedEnvironment: "linux", ExpectedWorkload: "same"})
		if m.State != AssessmentSupported {
			t.Fatalf("complete metric was not supported: %+v", m)
		}
		missing := AssessMetric(MetricAssessmentInput{Requirement: MetricRequirement{Metric: MetricWarmP95, Bound: 100, Operator: MetricLessOrEqual, Unit: "ms", SampleCount: 2, Procedure: "nearest_rank_p95", Population: "warm"}, Measurement: MetricMeasurement{Values: []int64{50}, Unit: "ms", SampleCount: 1, Procedure: "nearest_rank_p95", Population: "warm", Environment: "linux", Workload: "same"}})
		requireState(t, missing.State, AssessmentUnknown)
	})
	t.Run("conflicting evidence", func(t *testing.T) {
		p := reviewProp("conflict", PropositionAttemptOutcome, "passed")
		worker := reviewObservation("reported", 1, p, "passed")
		worker.Basis = BasisAgentReport
		copy := reviewObservation("forwarded", 2, p, "passed")
		copy.Lineage = []Ref{recordRef(worker)}
		failure := reviewObservation("failure", 3, p, "failed")
		scenario(t, p, 2, AssessmentUnknown, worker, copy)
		scenario(t, p, 3, AssessmentContradicted, worker, copy, failure)
		got := scenario(t, p, 4, AssessmentUnknown, worker, copy, failure, reviewObservation("other-report", 4, p, "passed"))
		if !got.Assessment.Conflict || len(got.Assessment.Supporting) != 1 || len(got.Assessment.Opposing) != 1 {
			t.Fatal("expected only independent terminal reports")
		}
	})
	t.Run("hosted only", func(t *testing.T) {
		p := reviewProp("hosted", PropositionAttemptOutcome, "passed")
		run := reviewObservation("job", 1, p, "passed")
		scenario(t, p, 1, AssessmentSupported, run)
		attribution := reviewProp("actor", PropositionEffectAttributed, "confirmed")
		scenario(t, attribution, 1, AssessmentUnknown, run)
		in := reviewFixture(1, p, run)
		in.Decision.Subject = Ref{}
		got, err := Evaluate(t.Context(), in)
		if err != nil || got.Status != "selection_required" || len(got.Findings) > 0 {
			t.Fatal("empty selection caused review")
		}
	})
}
