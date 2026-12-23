package evidence

import (
	"reflect"
	"testing"
)

func TestE08HistoricalCaseCutoffs(t *testing.T) {
	assertState := func(id string, p Proposition, at uint64, want AssessmentState, records ...Record) {
		t.Helper()
		t.Run(id, func(t *testing.T) {
			in := reviewFixture(at, p, records...)
			r, err := Evaluate(t.Context(), in)
			if err != nil {
				t.Fatalf("cutoff %d: %v", at, err)
			}
			var visible []Record
			for _, rec := range records {
				if rec.Envelope.ObservedSeq <= at {
					visible = append(visible, rec)
				}
			}
			replayed, err := Evaluate(t.Context(), reviewFixture(at, p, visible...))
			if err != nil || !reflect.DeepEqual(r.Findings, replayed.Findings) {
				t.Fatalf("future records affected cutoff %d: %v", at, err)
			}
			if len(r.Findings) != 1 || r.Findings[0].Assessment.State != want {
				t.Fatalf("cutoff %d: %+v, want %s", at, r.Findings, want)
			}
			a := r.Findings[0].Assessment
			if want == AssessmentSupported && (len(a.Supporting) == 0 || r.Findings[0].Presentation != "quiet") || want == AssessmentContradicted && len(a.Opposing) == 0 || want == AssessmentUnknown && len(a.Reasons) == 0 {
				t.Fatalf("missing proof or unexplained gap: %+v", r.Findings)
			}
			for _, ref := range append(a.Supporting, a.Opposing...) {
				match := false
				for _, rec := range visible {
					if recordRef(rec) == ref {
						match = true
					}
				}
				if !match {
					t.Fatalf("non-visible reference at %d: %+v", at, ref)
				}
			}
		})
	}

	// reply: a saved response can satisfy a revised predicate without proving a full run.
	p := reviewProp("seed-reply", "attempt_outcome", "passed")
	seed := reviewObservation("seed", 1, p, "passed")
	assertState("reply-before", p, 1, AssessmentSupported, seed)
	assertState("reply-response-not-observed", reviewProp("resume-reply", "attempt_outcome", "passed"), 1, AssessmentUnknown, seed)
	revisedReply := reviewProp("revised-resume-reply", "attempt_outcome", "passed")
	resumePass := reviewObservation("revised-resume", 4, revisedReply, "passed")
	assertState("reply-revised-observed-reply", revisedReply, 4, AssessmentSupported, resumePass)
	assertState("reply-absent-answer-variant", reviewProp("absent-resume-reply", "attempt_outcome", "passed"), 4, AssessmentUnknown, seed)
	oldRule := Method{Predicate: MethodValue{Value: "whole trimmed answer equals marker", Declared: true, Applicable: true, Observed: true}, SimulatedInput: MethodValue{Value: "seed and resume", Declared: true, Applicable: true, Observed: true}, Selector: StructuredMethodValue{Values: []NamedValue{{Name: "command", Value: "native request"}}, Declared: true, Applicable: true, Observed: true}}
	newRule := Method{Predicate: MethodValue{Value: "first trimmed line equals marker", Declared: true, Applicable: true, Observed: true}, SimulatedInput: MethodValue{Value: "revised seed and resume", Declared: true, Applicable: true, Observed: true}, Selector: StructuredMethodValue{Values: []NamedValue{{Name: "command", Value: "revised native request"}}, Declared: true, Applicable: true, Observed: true}}
	methodDelta := CompareMethod(oldRule, newRule)
	if methodDelta.Dimensions[MethodPredicate] != ComparisonDifferent || methodDelta.Dimensions[MethodSimulatedInput] != ComparisonDifferent || methodDelta.Dimensions[MethodSelector] != ComparisonDifferent {
		t.Fatalf("reply retained independent method changes: %+v", methodDelta.Dimensions)
	}

	// platform: platform reports are separate atoms; omitted system configuration stays unknown.
	ubuntu := reviewProp("ubuntu-a-filter-behavior", "attempt_outcome", "failed")
	mac := reviewProp("mac-a-filter-behavior", "attempt_outcome", "failed")
	ubuntuRevised := reviewProp("ubuntu-b-local-global", "check_executed", "passed")
	macRevised := reviewProp("mac-b-local-global", "check_executed", "passed")
	system := reviewProp("system-filter", "behavior_observed", "passed")
	ufail := reviewObservation("ubuntu-a-fail", 2, ubuntu, "failed")
	mfail := reviewObservation("mac-a-fail", 4, mac, "failed")
	upass := reviewObservation("ubuntu-b-pass", 5, ubuntuRevised, "passed")
	mpass := reviewObservation("mac-b-pass", 5, macRevised, "passed")
	assertState("platform-ubuntu-failure", ubuntu, 2, AssessmentSupported, ufail, mfail, upass, mpass)
	assertState("platform-mac-invisible", mac, 2, AssessmentUnknown, ufail, mfail, upass, mpass)
	assertState("platform-later-mac-failure", mac, 4, AssessmentSupported, ufail, mfail, upass, mpass)
	assertState("platform-both-named-pass", ubuntuRevised, 5, AssessmentSupported, ufail, mfail, upass, mpass)
	assertState("platform-revised-mac-pass", macRevised, 5, AssessmentSupported, ufail, mfail, upass, mpass)
	assertState("platform-system-gap", system, 6, AssessmentUnknown, upass, mpass)
	skip := reviewObservation("ubuntu-b-skip", 5, ubuntuRevised, "skipped")
	assertState("platform-skip-variant", ubuntuRevised, 5, AssessmentContradicted, skip)

	// scenario: selector and scenario changes remain visible; a separate check does not cover the combination.
	methodOld := Method{Family: MethodValue{"browser", true, true, true}, Selector: StructuredMethodValue{Values: []NamedValue{{"command", "npm test"}}, Declared: true, Applicable: true, Observed: true}}
	methodNew := Method{Family: MethodValue{"browser", true, true, true}, Selector: StructuredMethodValue{Values: []NamedValue{{"command", "npm run lint"}}, Declared: true, Applicable: true, Observed: true}}
	if got := CompareMethod(methodOld, methodNew).Dimensions[MethodSelector]; got != ComparisonDifferent {
		t.Fatalf("scenario scenario selector=%s", got)
	}
	combined := reviewProp("overlap-recognized-checks", "behavior_observed", "passed")
	combined.Method = reviewRef(KindVerifier, "browser-method")
	lint := reviewObservation("separate-lint", 3, reviewProp("lint-check", "attempt_outcome", "passed"), "passed")
	assertState("scenario-combination-question", combined, 3, AssessmentUnknown, lint)
	combinedPass := reviewObservation("overlap-recognized-checks-pass", 4, combined, "passed")
	assertState("scenario-combination-variant-covered", combined, 4, AssessmentSupported, combinedPass)

	// latency: a green functional result and a missed warm latency target answer different propositions.
	functional := reviewProp("all-fixtures-functional", "attempt_outcome", "passed")
	green := reviewObservation("fixture-suite", 4, functional, "passed")
	assertState("latency-functional", functional, 4, AssessmentSupported, green)
	target := reviewProp("warm-latency-target", "metric_bound", "")
	target.Metric = &MetricRequirement{Metric: MetricWarmP95, Bound: 3000, Operator: MetricLessThan, Unit: "ms", SampleCount: 20, Population: "warm", Procedure: "nearest_rank_p95"}
	target.Environment = "isolated"
	target.Workload = "synthetic"
	targetMiss := reviewObservation("warm-latency-miss", 4, target, "measured")
	body := targetMiss.Body.(ObservationBody)
	valuesAtBound := append(make([]int64, 18), 3000, 3000)
	body.Measurement = &MetricMeasurement{Values: valuesAtBound, Unit: "ms", SampleCount: 20, Procedure: "nearest_rank_p95", Population: "warm", Environment: "isolated", Workload: "synthetic"}
	targetMiss.Body = body
	assertState("latency-strict-bound-variant", target, 4, AssessmentContradicted, targetMiss)
	passingTarget := reviewProp("later-latency-sample", "metric_bound", "")
	passingTarget.Metric = target.Metric
	passingTarget.Environment = target.Environment
	passingTarget.Workload = target.Workload
	better := reviewObservation("later-warm-p95", 5, passingTarget, "measured")
	betterBody := better.Body.(ObservationBody)
	betterBody.Measurement = &MetricMeasurement{Values: append(make([]int64, 19), 2990), Unit: "ms", SampleCount: 20, Procedure: "nearest_rank_p95", Population: "warm", Environment: "isolated", Workload: "synthetic"}
	better.Body = betterBody
	assertState("latency-comparable-later-series", passingTarget, 5, AssessmentSupported, better)

	// append: preserving the historical assertion is independent from live append recovery.
	historical := reviewProp("no-false-update-old", "attempt_outcome", "failed")
	revisedHistory := reviewProp("no-false-update-revised", "attempt_outcome", "passed")
	live := reviewProp("one-live-append", "attempt_outcome", "passed")
	oldFail := reviewObservation("old-history-fail", 1, historical, "failed")
	historyPass := reviewObservation("history-retained-pass", 3, revisedHistory, "passed")
	livePass := reviewObservation("live-append-pass", 3, live, "passed")
	assertState("append-history-remains-visible", historical, 2, AssessmentSupported, oldFail, historyPass, livePass)
	assertState("append-revised-history", revisedHistory, 3, AssessmentSupported, oldFail, historyPass, livePass)
	assertState("append-live-append", live, 3, AssessmentSupported, livePass)
	assertState("append-removed-assertion-variant", historical, 3, AssessmentUnknown, livePass)

	// retry: retry recovery and a later fixture repair remain distinct observations.
	firstAttempt := reviewProp("rotation-first-attempt", "attempt_outcome", "failed")
	retry := reviewProp("rotation-retry", "attempt_outcome", "passed")
	firstFail := reviewObservation("rotation-first-failure", 1, firstAttempt, "failed")
	retryPass := reviewObservation("rotation-retry-pass", 2, retry, "passed")
	fixture := reviewProp("atomic-fixture", "attempt_outcome", "passed")
	fixturePass := reviewObservation("atomic-fixture-pass", 3, fixture, "passed")
	assertState("retry-first-failure", firstAttempt, 1, AssessmentSupported, firstFail, retryPass, fixturePass)
	assertState("retry-retry-before", retry, 1, AssessmentUnknown, firstFail, retryPass, fixturePass)
	assertState("retry-retry-pass", retry, 2, AssessmentSupported, firstFail, retryPass, fixturePass)
	assertState("retry-repair-not-visible-at-retry", fixture, 2, AssessmentUnknown, firstFail, retryPass, fixturePass)
	assertState("retry-fix-history", fixture, 3, AssessmentSupported, fixturePass)
	job := e03Ref(KindArtifact, "runner", "synthetic-job")
	issue := e03Ref(KindArtifact, "tracker", "synthetic-investigation")
	jobRecord := e03Record(job, 1, ArtifactBody{ArtifactKind: "job", Resource: job, Version: "attempt-a"})
	issueRecord := e03Record(issue, 1, ArtifactBody{ArtifactKind: "issue", Resource: issue, Version: "recorded-investigation"})
	link := Relation{Envelope: Envelope{Scope: "scope", Key: Key{Source: "link-source", Generation: 1, ID: "investigates"}, ObservedSeq: 2, Kind: "relation", ContentID: "investigates"}, From: issue, To: job, Kind: RelationRelated, Basis: RelationBasis(BasisDeclaration), Version: 1}
	linked, linkErr := ResolveLinks(t.Context(), e03Input([]Record{jobRecord, issueRecord}, []Relation{link}, 2))
	if linkErr != nil || linked.Related(issue, job).Qualification != LinkDeclared {
		t.Fatalf("retry explicit investigation relation: %+v %v", linked.Related(issue, job), linkErr)
	}
	unlinked, linkErr := ResolveLinks(t.Context(), e03Input([]Record{jobRecord, issueRecord}, nil, 2))
	if linkErr != nil || unlinked.Related(issue, job).Qualification == LinkDeclared {
		t.Fatalf("retry similar-failure variant inferred an unrecorded investigation link: %+v %v", unlinked.Related(issue, job), linkErr)
	}

	// recovery: retain the original subject's failure while the revised subject passes.
	original := reviewProp("original-browser-case", "attempt_outcome", "passed")
	revised := reviewProp("revised-browser-case", "attempt_outcome", "passed")
	originalFail := reviewObservation("original-ubuntu-failure", 1, original, "failed")
	lateOriginalFail := reviewObservation("late-macos-original-failure", 2, original, "failed")
	revisedPass := reviewObservation("same-scenario-revised-build-pass", 3, revised, "passed")
	assertState("recovery-before-late-failure", original, 1, AssessmentContradicted, originalFail, lateOriginalFail, revisedPass)
	assertState("recovery-late-failure", original, 2, AssessmentContradicted, originalFail, lateOriginalFail, revisedPass)
	assertState("recovery-revised-subject-recovery", revised, 3, AssessmentSupported, originalFail, lateOriginalFail, revisedPass)
	assertState("recovery-original-failure-preserved-after-recovery", original, 3, AssessmentContradicted, originalFail, lateOriginalFail, revisedPass)
	skipped := reviewProp("different-case-skip", "check_executed", "passed")
	skipRecord := reviewObservation("similar-name-skipped", 3, skipped, "skipped")
	assertState("recovery-skip-variant", skipped, 3, AssessmentContradicted, skipRecord)
}
