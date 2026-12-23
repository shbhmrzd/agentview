package evidence

import (
	"reflect"
	"testing"
)

func TestE06AssessmentSupportContradictionPartialUnknownAndConflict(t *testing.T) {
	memberA := Ref{Kind: KindAttempt, Key: Key{Source: "test", Generation: 1, ID: "a"}}
	memberB := Ref{Kind: KindAttempt, Key: Key{Source: "test", Generation: 1, ID: "b"}}
	prop := Proposition{Key: Key{Source: "test", Generation: 1, ID: "p"}, Kind: PropositionAttemptOutcome,
		Expected: "passed", Quantifier: QuantifierOne}
	for _, tc := range []struct {
		name string
		role EvidenceRole
		want AssessmentState
	}{
		{"positive support", EvidenceSupports, AssessmentSupported},
		{"direct contradiction", EvidenceOpposes, AssessmentContradicted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := AssessProposition(AssessmentInput{Proposition: prop, Evidence: []AssessmentEvidence{{Ref: memberA, Role: tc.role,
				Applicability: ApplicabilityExact, Freshness: FreshnessCurrent}}})
			if got.State != tc.want || got.Conflict {
				t.Fatalf("assessment = %#v; want %s without conflict", got, tc.want)
			}
		})
	}

	partial := AssessProposition(AssessmentInput{Proposition: Proposition{Kind: PropositionConjunction, Quantifier: QuantifierAll},
		Members: []Ref{memberA, memberB}, MembershipComplete: true, Coverage: CoveragePartial,
		Evidence: []AssessmentEvidence{{Ref: memberA, Member: memberA, Role: EvidenceSupports, Applicability: ApplicabilityExact, Freshness: FreshnessCurrent}}})
	if partial.State != AssessmentPartial || len(partial.SupportedMembers) != 1 || len(partial.MissingMembers) != 1 {
		t.Fatalf("partial conjunction = %#v", partial)
	}

	unknown := AssessProposition(AssessmentInput{Proposition: prop, Coverage: CoverageUnavailable})
	if unknown.State != AssessmentUnknown || len(unknown.Reasons) == 0 {
		t.Fatalf("no observations = %#v; want unknown with gap reason", unknown)
	}

	conflict := AssessProposition(AssessmentInput{Proposition: prop, Evidence: []AssessmentEvidence{
		{Ref: memberA, Member: memberA, Role: EvidenceSupports, Applicability: ApplicabilityExact, Freshness: FreshnessCurrent, ConflictGroup: "same-attempt"},
		{Ref: memberB, Member: memberA, Role: EvidenceOpposes, Applicability: ApplicabilityExact, Freshness: FreshnessCurrent, ConflictGroup: "same-attempt"},
	}})
	if conflict.State != AssessmentUnknown || !conflict.Conflict || len(conflict.Supporting) != 1 || len(conflict.Opposing) != 1 {
		t.Fatalf("conflicting evidence = %#v", conflict)
	}
	reversed := AssessProposition(AssessmentInput{Proposition: prop, Evidence: []AssessmentEvidence{
		{Ref: memberB, Member: memberA, Role: EvidenceOpposes, Applicability: ApplicabilityExact, Freshness: FreshnessCurrent, ConflictGroup: "same-attempt"},
		{Ref: memberA, Member: memberA, Role: EvidenceSupports, Applicability: ApplicabilityExact, Freshness: FreshnessCurrent, ConflictGroup: "same-attempt"},
	}})
	if !reflect.DeepEqual(conflict, reversed) {
		t.Fatalf("input order changed conflict result: %#v != %#v", conflict, reversed)
	}
}

func TestE06QuantifiersAndEmptyDomains(t *testing.T) {
	a := Ref{Kind: KindAttempt, Key: Key{Source: "test", Generation: 1, ID: "a"}}
	b := Ref{Kind: KindAttempt, Key: Key{Source: "test", Generation: 1, ID: "b"}}
	makeEvidence := func(member Ref, role EvidenceRole) AssessmentEvidence {
		return AssessmentEvidence{Ref: member, Member: member, Role: role, Applicability: ApplicabilityExact, Freshness: FreshnessCurrent}
	}
	all := func(evidence []AssessmentEvidence, complete bool) Assessment {
		return AssessProposition(AssessmentInput{Proposition: Proposition{Kind: PropositionConjunction, Quantifier: QuantifierAll},
			Members: []Ref{a, b}, MembershipComplete: complete, Coverage: CoverageComplete, Evidence: evidence})
	}
	if got := all([]AssessmentEvidence{makeEvidence(a, EvidenceSupports), makeEvidence(b, EvidenceSupports)}, true); got.State != AssessmentSupported {
		t.Fatalf("all supported = %#v", got)
	}
	if got := all([]AssessmentEvidence{makeEvidence(a, EvidenceSupports), makeEvidence(b, EvidenceOpposes)}, false); got.State != AssessmentContradicted {
		t.Fatalf("one counterexample should contradict all despite partial coverage: %#v", got)
	}
	if got := all([]AssessmentEvidence{makeEvidence(a, EvidenceSupports)}, true); got.State != AssessmentPartial {
		t.Fatalf("strict subset supported = %#v", got)
	}

	exists := AssessProposition(AssessmentInput{Proposition: Proposition{Quantifier: QuantifierExists}, Members: []Ref{a, b},
		MembershipComplete: false, Coverage: CoveragePartial, Evidence: []AssessmentEvidence{makeEvidence(a, EvidenceSupports)}})
	if exists.State != AssessmentSupported {
		t.Fatalf("exists witness under partial coverage = %#v", exists)
	}
	noWitnessOpen := AssessProposition(AssessmentInput{Proposition: Proposition{Quantifier: QuantifierExists}, Members: []Ref{a},
		MembershipComplete: false, Coverage: CoveragePartial})
	if noWitnessOpen.State != AssessmentUnknown {
		t.Fatalf("open no-witness domain = %#v", noWitnessOpen)
	}
	noWitnessClosed := AssessProposition(AssessmentInput{Proposition: Proposition{Quantifier: QuantifierExists}, Members: []Ref{a},
		MembershipComplete: true, Coverage: CoverageComplete, Evidence: []AssessmentEvidence{makeEvidence(a, EvidenceOpposes)}})
	if noWitnessClosed.State != AssessmentContradicted {
		t.Fatalf("closed no-witness exists = %#v", noWitnessClosed)
	}
	noObservationClosed := AssessProposition(AssessmentInput{Proposition: Proposition{Quantifier: QuantifierExists}, Members: []Ref{a},
		MembershipComplete: true, Coverage: CoverageComplete})
	if noObservationClosed.State != AssessmentUnknown {
		t.Fatalf("inventory alone cannot prove absent witness = %#v", noObservationClosed)
	}
	noneClosed := AssessProposition(AssessmentInput{Proposition: Proposition{Quantifier: QuantifierNone}, MembershipComplete: true,
		Coverage: CoverageComplete})
	if noneClosed.State != AssessmentSupported {
		t.Fatalf("closed empty none = %#v", noneClosed)
	}
	noneOpen := AssessProposition(AssessmentInput{Proposition: Proposition{Quantifier: QuantifierNone}, Coverage: CoverageComplete})
	if noneOpen.State != AssessmentUnknown {
		t.Fatalf("open empty none = %#v", noneOpen)
	}
	noneWithExplicitNonWitnesses := AssessProposition(AssessmentInput{Proposition: Proposition{Quantifier: QuantifierNone},
		Members: []Ref{a, b}, MembershipComplete: true, Coverage: CoverageComplete,
		Evidence: []AssessmentEvidence{makeEvidence(a, EvidenceOpposes), makeEvidence(b, EvidenceOpposes)}})
	if noneWithExplicitNonWitnesses.State != AssessmentSupported {
		t.Fatalf("none with complete non-witness observations = %#v", noneWithExplicitNonWitnesses)
	}
	noneWithWitness := AssessProposition(AssessmentInput{Proposition: Proposition{Quantifier: QuantifierNone},
		Members: []Ref{a, b}, MembershipComplete: false, Coverage: CoveragePartial,
		Evidence: []AssessmentEvidence{makeEvidence(a, EvidenceSupports)}})
	if noneWithWitness.State != AssessmentContradicted {
		t.Fatalf("one witness contradicts none even with partial coverage = %#v", noneWithWitness)
	}
	emptyAll := AssessProposition(AssessmentInput{Proposition: Proposition{Quantifier: QuantifierAll}, MembershipComplete: true, Coverage: CoverageComplete})
	if emptyAll.State != AssessmentUnknown {
		t.Fatalf("empty all must not pass vacuously: %#v", emptyAll)
	}
	_ = b
}

func TestE06AdmissibilityAndEvidencePartitions(t *testing.T) {
	a := Ref{Kind: KindObservation, Key: Key{Source: "test", Generation: 1, ID: "a"}}
	stale := AssessmentEvidence{Ref: a, Role: EvidenceSupports, Applicability: ApplicabilityExact, Freshness: FreshnessStale}
	context := AssessmentEvidence{Ref: Ref{Kind: KindObservation, Key: Key{Source: "test", Generation: 1, ID: "context"}},
		Role: EvidenceContextual, Applicability: ApplicabilityDifferent, Freshness: FreshnessCurrent}
	excluded := AssessmentEvidence{Ref: Ref{Kind: KindObservation, Key: Key{Source: "test", Generation: 1, ID: "excluded"}},
		Role: EvidenceExcluded, Applicability: ApplicabilityUnknown, Freshness: FreshnessUnknown}
	got := AssessProposition(AssessmentInput{Proposition: Proposition{Kind: PropositionAttemptOutcome, Quantifier: QuantifierOne},
		Evidence: []AssessmentEvidence{stale, context, excluded}})
	if got.State != AssessmentUnknown || len(got.Contextual) != 1 || len(got.Excluded) != 2 {
		t.Fatalf("stale/context/excluded partition = %#v", got)
	}
}

func TestE06ComponentEvidenceCannotProveUserJourney(t *testing.T) {
	unitCheck := Ref{Kind: KindObservation, Key: Key{Source: "test", Generation: 1, ID: "unit"}}
	healthCheck := Ref{Kind: KindObservation, Key: Key{Source: "test", Generation: 1, ID: "health"}}
	got := AssessProposition(AssessmentInput{Proposition: Proposition{Kind: PropositionBehavior, Quantifier: QuantifierOne},
		Coverage: CoverageComplete, Evidence: []AssessmentEvidence{
			{Ref: unitCheck, Role: EvidenceSupports, Applicability: ApplicabilityDifferent, Freshness: FreshnessCurrent},
			{Ref: healthCheck, Role: EvidenceSupports, Applicability: ApplicabilityDifferent, Freshness: FreshnessCurrent},
		}})
	if got.State != AssessmentUnknown || len(got.Excluded) != 2 {
		t.Fatalf("component checks applied to journey = %#v; want unknown with excluded context", got)
	}
}
