package evidence

import (
	"reflect"
	"slices"
	"testing"
)

func TestE09ReplayAndOrderInvariants(t *testing.T) {
	p := reviewProp("stable", "attempt_outcome", "passed")
	pass := reviewObservation("pass", 1, p, "passed")
	future := reviewObservation("future", 3, p, "failed")
	in := reviewFixture(1, p, pass, future)
	first, err := Evaluate(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	slices.Reverse(in.Records)
	second, err := Evaluate(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("input order changed replay: first=%+v second=%+v", first, second)
	}
	in.Boundary.KnownThrough = 3
	late, err := Evaluate(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	if reflect.DeepEqual(first, late) {
		t.Fatal("material late contradiction did not change current review")
	}
	in.Boundary.KnownThrough = 1
	replayed, err := Evaluate(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, replayed) {
		t.Fatal("later evidence changed frozen cutoff")
	}
}

func TestE09MissingDecisiveRecordAndUnrelatedRecord(t *testing.T) {
	p := reviewProp("evidence", "attempt_outcome", "passed")
	pass := reviewObservation("pass", 1, p, "passed")
	in := reviewFixture(1, p, pass)
	withPass, err := Evaluate(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	in = reviewFixture(1, p)
	withoutPass, err := Evaluate(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	if len(withPass.Findings) == 0 || len(withoutPass.Findings) == 0 || withPass.Findings[0].Assessment.State == withoutPass.Findings[0].Assessment.State {
		t.Fatalf("removing decisive evidence did not weaken conclusion: with=%+v without=%+v", withPass, withoutPass)
	}
	unrelated := reviewObservation("unrelated", 1, reviewProp("other", "attempt_outcome", "passed"), "passed")
	in = reviewFixture(1, p, pass, unrelated)
	withUnrelated, err := Evaluate(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(withPass.Findings[0].Assessment, withUnrelated.Findings[0].Assessment) {
		t.Fatalf("unrelated observation affected conclusion: %+v %+v", withPass, withUnrelated)
	}
}

func TestE09UnsupportedAndIncompleteInputsStayUnknown(t *testing.T) {
	p := reviewProp("partial", "suite_passed", "passed")
	member := reviewRef(KindAttempt, "member")
	got := AssessProposition(AssessmentInput{Proposition: p, Members: []Ref{member}, MembershipComplete: false, Coverage: CoveragePartial})
	requireState(t, got.State, AssessmentUnknown)
	if len(got.MissingMembers) != 1 || got.MissingMembers[0] != member {
		t.Fatalf("missing member hidden: %+v", got)
	}
}

func TestE09VersionedEffectsHaveIndependentDenominators(t *testing.T) {
	// The final edits in the two populations can be identical. Only an
	// independent service receipt can identify an extra observed write.
	for _, version := range []string{"prior", "updated"} {
		writes, unobserved := 0, 0
		for i := 0; i < 10; i++ {
			account := reviewRef(KindActor, "writer")
			target := reviewRef(KindArtifact, "object")
			op := reviewRef(KindAction, version+string(rune('a'+i)))
			p := reviewProp(op.Key.ID, PropositionEffect, "confirmed")
			p.Subject = op
			action := validRecord(FixtureEnvelope("action", op.Key.ID, "dispatch"), ActionBody{Principal: &account, Operation: &op, Target: &target, Account: "tenant", Dispatch: 1, Effect: "publish"})
			state := EffectUnchanged
			if version == "updated" && i == 3 {
				state = EffectChanged
			}
			receipt := validRecord(FixtureEnvelope("effect", "service-"+op.Key.ID, "receipt"), EffectBody{Account: "tenant", Effect: "publish", Resource: target, Principal: &account, Operation: &op, Point: 2, Result: state})
			receipt.Basis = BasisServiceRecord
			receipt.Envelope.ObservedSeq = 2
			records := []Record{action, receipt}
			if version == "updated" && i == 9 {
				records = records[:1]
				unobserved++
			}
			report, err := Evaluate(t.Context(), reviewFixture(2, p, records...))
			if err != nil {
				t.Fatal(err)
			}
			f := report.Findings[0]
			if f.Assessment.State == AssessmentSupported {
				writes++
			}
			if len(records) == 1 && f.Assessment.State != AssessmentUnknown {
				t.Fatal("missing destination report was treated as no write")
			}
		}
		if version == "prior" && (writes != 0 || unobserved != 0) || version == "updated" && (writes != 1 || unobserved != 1) {
			t.Fatalf("%s: %d observed writes, %d missing", version, writes, unobserved)
		}
	}
}
