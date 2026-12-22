package evidence

import (
	"context"
	"errors"
	"testing"
)

func TestE02TypedValidationAndIncompleteEvidence(t *testing.T) {
	base := FixtureEnvelope("attempt", "req-1", "request-1")
	valid := validRecord(base, AttemptBody{Action: Ref{Kind: KindAction, Key: Key{Source: "fixture", Generation: 1, ID: "action"}}, State: ExecutionRequested})
	if _, err := ValidateInput(context.Background(), FixtureReviewInput(2, valid)); err != nil {
		t.Fatalf("valid requested attempt: %v", err)
	}

	bad := valid
	bad.Body = EffectBody{Resource: Ref{Kind: KindArtifact, Key: base.Key}, Result: EffectChanged}
	if _, err := ValidateInput(context.Background(), FixtureReviewInput(2, bad)); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("wrong body accepted: %v", err)
	}

	bad = valid
	bad.Version = 99
	if _, err := ValidateInput(context.Background(), FixtureReviewInput(2, bad)); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("unknown version accepted: %v", err)
	}

	bad = valid
	bad.Body = AttemptBody{Action: Ref{Kind: KindArtifact, Key: base.Key}, State: ExecutionRequested}
	if _, err := ValidateInput(context.Background(), FixtureReviewInput(2, bad)); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("wrong reference kind accepted: %v", err)
	}

	permission := validRecord(FixtureEnvelope("effect", "effect-1", "effect-1"), EffectBody{Resource: Ref{Kind: KindArtifact, Key: Key{Source: "fixture", Generation: 1, ID: "artifact"}}, Result: EffectChanged})
	if _, err := ValidateInput(context.Background(), FixtureReviewInput(2, permission)); err != nil {
		t.Fatalf("unattributed transition should be valid: %v", err)
	}
}

func TestE02IntervalsAndKnownZero(t *testing.T) {
	good := validRecord(FixtureEnvelope("requirement", "r1", "r1"), RequirementBody{Task: Ref{Kind: KindTask, Key: Key{Source: "fixture", Generation: 1, ID: "task"}}, Owner: Ref{Kind: KindActor, Key: Key{Source: "fixture", Generation: 1, ID: "owner"}}, Class: RequirementTarget, Proposition: Proposition{Kind: "attempt_outcome", Subject: Ref{Kind: KindAttempt, Key: Key{Source: "fixture", Generation: 1, ID: "attempt"}}, At: 2, Quantifier: "one"}, Validity: Interval{From: 2, Until: ptr(uint64(3))}})
	if _, err := ValidateInput(context.Background(), FixtureReviewInput(2, good)); err != nil {
		t.Fatalf("valid half-open interval: %v", err)
	}
	bad := good
	bad.Body = RequirementBody{Class: RequirementTarget, Validity: Interval{From: 3, Until: ptr(uint64(3))}}
	if _, err := ValidateInput(context.Background(), FixtureReviewInput(2, bad)); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("empty interval accepted: %v", err)
	}
	zero := validRecord(FixtureEnvelope("observation", "o1", "o1"), ObservationBody{Outcome: "measured", Producer: Ref{Kind: KindActor, Key: Key{Source: "fixture", Generation: 1, ID: "producer"}}, Measure: Measure{Value: ptr(int64(0)), Unit: "count"}})
	if _, err := ValidateInput(context.Background(), FixtureReviewInput(2, zero)); err != nil {
		t.Fatalf("known zero rejected: %v", err)
	}
	unknown := zero
	unknown.Body = ObservationBody{Producer: Ref{Kind: KindActor, Key: Key{Source: "fixture", Generation: 1, ID: "producer"}}, Measure: Measure{Unit: "count"}}
	if _, err := ValidateInput(context.Background(), FixtureReviewInput(2, unknown)); err == nil {
		t.Fatal("invented successful zero/empty observation accepted")
	}
}

func TestE02ConflictingNormalizedBodies(t *testing.T) {
	e := FixtureEnvelope("attempt", "attempt-1", "same-opaque-id")
	a := validRecord(e, AttemptBody{Action: Ref{Kind: KindAction, Key: Key{Source: "fixture", Generation: 1, ID: "action"}}, State: ExecutionRequested, Request: "safe"})
	b := a
	b.Body = AttemptBody{State: ExecutionConfirmed, Request: "safe"}
	s, err := SelectSnapshot(context.Background(), Boundary{Scope: e.Scope, KnownThrough: 2, MaxRecords: 10}, []Envelope{e, func() Envelope { x := e; x.ObservedSeq = 2; return x }()})
	if err != nil || len(s.Records) != 1 {
		t.Fatalf("snapshot: %+v %v", s, err)
	}
	late := b
	late.Envelope.ObservedSeq = 2
	got, err := ValidateInput(context.Background(), FixtureReviewInput(2, a, late))
	if err != nil || len(got.Snapshot.Gaps) != 1 || len(got.Records) != 0 {
		t.Fatalf("divergent normalized body not quarantined: %+v %v", got, err)
	}
}

func TestE02LateSemanticErrorIsCutoffScoped(t *testing.T) {
	early := validRecord(FixtureEnvelope("attempt", "a1", "same"), AttemptBody{Action: Ref{Kind: KindAction, Key: Key{Source: "fixture", Generation: 1, ID: "action"}}, State: ExecutionRequested})
	late := early
	late.Envelope.ObservedSeq = 3
	late.Version = 999
	in := FixtureReviewInput(2, early, late)
	got, err := ValidateInput(context.Background(), in)
	if err != nil || len(got.Records) != 1 || got.Records[0].Envelope.ObservedSeq != 1 {
		t.Fatalf("late semantic error changed earlier cutoff: %+v %v", got, err)
	}
}

func validRecord(e Envelope, body Body) Record {
	return Record{Envelope: e, Version: 1, Basis: BasisNativeTool, Origin: "synthetic-origin", Sensitivity: SensitivityShareable, Body: body}
}

func ptr[T any](v T) *T { return &v }
