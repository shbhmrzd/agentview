package evidence

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func reviewRef(k Kind, id string) Ref { return Ref{k, FixtureEnvelope(string(k), id, id).Key} }
func reviewProp(id string, kind PropositionKind, expected string) Proposition {
	return Proposition{Key: reviewRef("proposition", id).Key, Kind: kind, Subject: reviewRef(KindArtifact, "subject-"+id), At: 100, Expected: expected, Quantifier: "one"}
}
func reviewObservation(id string, seq uint64, p Proposition, value string) Record {
	r := validRecord(FixtureEnvelope("observation", id, id), ObservationBody{Producer: reviewRef(KindActor, "runner"), State: &p.Subject, Outcome: value, Tested: p.Kind, Point: seq, Method: p.Method})
	r.Basis = BasisRunnerReport
	r.Envelope.ObservedSeq = seq
	return r
}
func reviewFixture(at uint64, p Proposition, records ...Record) ReviewInput {
	var members []Ref
	for _, r := range records {
		members = append(members, recordRef(r))
	}
	task := validRecord(FixtureEnvelope("task", "task", "task"), TaskBody{Selector: "selected", MemberRefs: members})
	in := FixtureReviewInput(at, append([]Record{task}, records...)...)
	in.Decision.Subject = p.Subject
	in.Decision.Requested = []Proposition{p}
	return in
}

func TestE07ProjectionAndReproduction(t *testing.T) {
	const secret = "unsafe-\x1b[0m<script>"
	p := reviewProp(secret, "attempt_outcome", "passed")
	pass := reviewObservation(secret+"runner", 1, p, "passed")
	failure := reviewObservation(secret+"later", 3, p, "failed")
	in := reviewFixture(1, p, pass, failure)
	evaluate := func() ReviewReport {
		t.Helper()
		r, err := Evaluate(t.Context(), in)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	early := evaluate()
	if len(early.Findings) != 1 || early.Findings[0].Assessment.State != AssessmentSupported {
		t.Fatalf("early %+v", early)
	}
	slices.Reverse(in.Records)
	if !reflect.DeepEqual(early, evaluate()) {
		t.Fatal("unstable evaluation")
	}
	in.Boundary.KnownThrough = 3
	conflict := evaluate()
	if !conflict.Findings[0].Assessment.Conflict || conflict.Findings[0].Assessment.State != AssessmentUnknown {
		t.Fatal("ignored conflicting runner evidence")
	}
	b, err := json.Marshal(Project(conflict))
	if err != nil || strings.Contains(string(b), "unsafe-") || strings.Contains(string(b), "fixture") || strings.Contains(string(b), "synthetic") {
		t.Fatalf("unsafe projection: %s %v", b, err)
	}
	in.Boundary.KnownThrough = 1
	if !reflect.DeepEqual(early, evaluate()) {
		t.Fatal("future event changed prior report")
	}
	pass.Sensitivity = SensitivityContent
	in = reviewFixture(1, p, pass)
	if evaluate().Findings[0].Assessment.State != AssessmentUnknown {
		t.Fatal("content used without consent")
	}
	in.Records = nil
	if evaluate().Status != "no_source" {
		t.Fatal("empty review looked complete")
	}
}

func TestE07DispositionAndOverflow(t *testing.T) {
	p := reviewProp("case", "attempt_outcome", "passed")
	failure := reviewObservation("f", 1, p, "failed")
	in := reviewFixture(1, p, failure)
	first, err := Evaluate(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	f := first.Findings[0]
	exp := uint64(4)
	d := validRecord(FixtureEnvelope("disposition", "review", "decision"), DispositionBody{Reviewer: reviewRef(KindActor, "reviewer"), Finding: f.ID, Action: "acknowledged", At: 2, Expires: &exp})
	d.Basis = BasisHumanDecision
	d.Envelope.ObservedSeq = 2
	unrelated := reviewObservation("unrelated", 3, reviewProp("other", "attempt_outcome", "passed"), "passed")
	later := reviewObservation("success", 5, p, "passed")
	for _, at := range []uint64{2, 3, 4, 5} {
		in = reviewFixture(at, p, failure, d, unrelated, later)
		got, err := Evaluate(t.Context(), in)
		if err != nil {
			t.Fatal(err)
		}
		f2 := got.Findings[0]
		if (at < 4) != (f2.Disposition == "acknowledged") || (at < 5) != (f.ID == f2.ID) {
			t.Fatalf("at %d: %+v", at, f2)
		}
	}
	for _, id := range []string{"b", "c", "d", "e"} {
		in.Decision.Requested = append(in.Decision.Requested, reviewProp(id, "attempt_outcome", "passed"))
	}
	got, err := Evaluate(t.Context(), in)
	if err != nil || !got.Overflow || len(got.Attention) != 3 || len(got.Findings) != 5 {
		t.Fatalf("attention: %+v %v", got, err)
	}
}

func TestE07BoundariesOfProof(t *testing.T) {
	p := reviewProp("browser", "attempt_outcome", "passed")
	r := reviewObservation("run", 2, p, "passed")
	test := func(in ReviewInput, want AssessmentState) {
		t.Helper()
		got, err := Evaluate(t.Context(), in)
		if err != nil || len(got.Findings) != 1 || got.Findings[0].Assessment.State != want {
			t.Fatalf("state %s: %+v %v", want, got.Findings, err)
		}
	}
	in := reviewFixture(2, p, r)
	test(in, AssessmentSupported)
	claim := r
	claim.Basis = BasisAgentReport
	test(reviewFixture(2, p, claim), AssessmentUnknown)
	candidate := reviewObservation("stale", 3, p, "passed")
	body := candidate.Body.(ObservationBody)
	wrong := reviewRef(KindArtifact, "other")
	body.Evaluated = &wrong
	candidate.Body = body
	test(reviewFixture(3, p, candidate), AssessmentUnknown)
	// An agent declaration cannot grant membership in a different task.
	in = reviewFixture(3, p)
	in.Records = append(in.Records, r)
	in.Relations = []Relation{{Envelope: FixtureEnvelope("relation", "context", "context"), From: in.Decision.Task, To: recordRef(r), Kind: RelationRelated, Basis: "declaration", Version: 1}}
	test(in, AssessmentUnknown)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if report, err := Evaluate(ctx, in); err == nil || report.Status != "" {
		t.Fatal("cancelled review looked current")
	}
}

func TestE07ReviewGoverningEvidence(t *testing.T) {
	p := reviewProp("a", "permission_covers", "covered")
	p.Subject = reviewRef(KindAction, "a")
	owner := reviewRef(KindActor, "owner")
	principal := reviewRef(KindActor, "principal")
	page := reviewRef(KindArtifact, "page")
	a := validRecord(FixtureEnvelope("action", "a", "a"), ActionBody{Target: &page, Principal: &principal, Effect: "share", Dispatch: 2, Account: "one", Audience: "internal", InputVersion: "v1", ApprovalRequired: true})
	grant := validRecord(FixtureEnvelope("grant", "g", "g"), GrantBody{Issuer: &owner, Principal: &principal, Effects: []string{"share"}, Resources: []Ref{page}, Validity: Interval{From: 1}, Account: "one", Audience: "internal", ContentVersion: "v1"})
	grant.Basis = BasisHumanDecision
	grant.Envelope.ObservedSeq = 3
	for _, tc := range []struct {
		at   uint64
		want Authority
	}{{2, AuthorityNeedsConfirmation}, {3, AuthorityCovered}} {
		in := reviewFixture(tc.at, p, a, grant)
		in.Rules.Issuers = []Ref{owner}
		got, err := Evaluate(t.Context(), in)
		if err != nil || got.Findings[0].Authority != tc.want {
			t.Fatalf("grant at %d: %+v %v", tc.at, got.Findings, err)
		}
	}
}

func TestE07NamedSuiteConflicts(t *testing.T) {
	input := SuiteInput{Selected: []string{"x"}, Required: []string{"x"}, Passed: []string{"x"}, Failed: []string{"x"}, InventoryKnown: true, InventoryComplete: true, ReportPresent: true}
	if got := AssessSuite(input); got.State != AssessmentUnknown || !got.Conflict {
		t.Fatalf("incompatible terminal reports: %+v", got)
	}
}

func TestE07CoverageDoesNotBridgeAMissingInterval(t *testing.T) {
	p := reviewProp("inventory", "attempt_outcome", "passed")
	p.At = 6
	p.Quantifier = QuantifierAll
	p.Members = []Ref{p.Subject}
	p.InventoryClosed = true
	p.WindowStart = 1
	runner := reviewRef(KindActor, "runner")
	p.Sources = []Ref{runner}
	coverage := func(id string, start, end uint64) Record {
		r := validRecord(FixtureEnvelope("coverage", id, id), CoverageBody{Producer: runner, Domain: string(p.Kind), Subject: &p.Subject, Window: Interval{From: start, Until: &end}, Status: CoverageComplete, Boundary: "snapshot"})
		r.Basis = BasisRunnerReport
		return r
	}
	run := reviewObservation("run", 1, p, "passed")
	check := func(want AssessmentState, records ...Record) {
		t.Helper()
		report, err := Evaluate(t.Context(), reviewFixture(6, p, records...))
		if err != nil || report.Findings[0].Assessment.State != want {
			t.Fatalf("coverage: %+v %v", report, err)
		}
	}
	check(AssessmentPartial, run, coverage("start", 1, 3), coverage("end", 4, 7))
	check(AssessmentSupported, run, coverage("start", 1, 4), coverage("end", 4, 7))
	p.Sources = append(p.Sources, reviewRef(KindActor, "other-runner"))
	check(AssessmentPartial, run, coverage("complete", 1, 7))
}

func TestE07CannotCountAMalformedOrUnselectedOutcome(t *testing.T) {
	p := reviewProp("w", "attempt_outcome", "passed")
	r := reviewObservation("witness", 1, p, "passed")
	fake := r.Body.(ObservationBody)
	wrong := reviewRef(KindArtifact, "different-case")
	fake.Member = &wrong
	r.Body = fake
	report, err := Evaluate(t.Context(), reviewFixture(2, p, r))
	if err != nil || report.Findings[0].Assessment.State != AssessmentUnknown {
		t.Fatal("another member proved a named check")
	}
}

func TestE07DomainAndFindingVersion(t *testing.T) {
	p := reviewProp("a", "attempt_outcome", "passed")
	other := reviewProp("b", "attempt_outcome", "passed")
	for _, q := range []Quantifier{QuantifierOne, QuantifierAll, QuantifierNone, QuantifierExists} {
		p.Quantifier = q
		evidence := AssessmentEvidence{Ref: reviewRef(KindObservation, "other"), Member: other.Subject, Role: EvidenceSupports, Freshness: FreshnessCurrent, Applicability: ApplicabilityExact}
		result := AssessProposition(AssessmentInput{Proposition: p, Members: []Ref{p.Subject}, Evidence: []AssessmentEvidence{evidence}, Coverage: CoveragePartial})
		if result.State != AssessmentUnknown || len(result.Excluded) != 1 {
			t.Fatalf("cross-member leak %s: %+v", q, result)
		}
	}
	p.Quantifier = QuantifierOne
	r := reviewObservation("other-run", 2, p, "passed")
	b := r.Body.(ObservationBody)
	b.Evaluated = &other.Subject
	r.Body = b
	first, err := Evaluate(t.Context(), reviewFixture(1, p, r))
	if err != nil {
		t.Fatal(err)
	}
	next, err := Evaluate(t.Context(), reviewFixture(2, p, r))
	if err != nil || first.Findings[0].ID == next.Findings[0].ID {
		t.Fatal("new mismatched artifact should invalidate old disposition")
	}
}

func TestE07DispositionNeedsAuthority(t *testing.T) {
	p := reviewProp("a", "attempt_outcome", "passed")
	run := reviewObservation("run", 1, p, "failed")
	got, err := Evaluate(t.Context(), reviewFixture(1, p, run))
	if err != nil {
		t.Fatal(err)
	}
	reviewer := reviewRef(KindActor, "owner")
	expires := uint64(4)
	d := validRecord(FixtureEnvelope("disposition", "accept", "accept"), DispositionBody{Reviewer: reviewer, Finding: got.Findings[0].ID, Action: "accepted_exception", At: 2, Expires: &expires})
	d.Basis = BasisHumanDecision
	d.Envelope.ObservedSeq = 2
	for _, auth := range []bool{false, true} {
		in := reviewFixture(2, p, run, d)
		if auth {
			in.Rules.Issuers = []Ref{reviewer}
		}
		r, err := Evaluate(t.Context(), in)
		if err != nil || r.Findings[0].Assessment.State != AssessmentContradicted || (r.Findings[0].Disposition == "accepted_exception") != auth {
			t.Fatalf("exception %v: %+v %v", auth, r, err)
		}
	}
}
