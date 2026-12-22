package evidence

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

func TestE01CutoffScopeAndConflict(t *testing.T) {
	k1 := Key{Source: "source-a", Generation: 1, ID: "k1"}
	k2 := Key{Source: "source-a", Generation: 1, ID: "k2"}
	input := []Envelope{
		{Scope: "scope-a", Key: k1, ObservedSeq: 1, Kind: "event", ContentID: "body-1"},
		{Scope: "scope-a", Key: k2, ObservedSeq: 2, Kind: "event", ContentID: "body-2"},
		{Scope: "scope-a", Key: k2, ObservedSeq: 3, Kind: "event", ContentID: "different-body"},
		{Scope: "scope-b", Key: k1, ObservedSeq: 4, Kind: "event", ContentID: "other-scope"},
	}

	early, err := SelectSnapshot(context.Background(), Boundary{Scope: "scope-a", KnownThrough: 2, MaxRecords: 10}, input)
	if err != nil {
		t.Fatalf("early cutoff: %v", err)
	}
	wantEarly := []Envelope{input[0], input[1]}
	if !reflect.DeepEqual(early.Records, wantEarly) || len(early.Gaps) != 0 {
		t.Fatalf("early cutoff = records %#v gaps %#v; want %#v and no gaps", early.Records, early.Gaps, wantEarly)
	}

	late, err := SelectSnapshot(context.Background(), Boundary{Scope: "scope-a", KnownThrough: 3, MaxRecords: 10}, input)
	if err != nil {
		t.Fatalf("late cutoff: %v", err)
	}
	if !reflect.DeepEqual(late.Records, []Envelope{input[0]}) {
		t.Fatalf("late records = %#v; want only k1", late.Records)
	}
	wantGap := []Gap{{Key: k2, Reason: "identity_conflict"}}
	if !reflect.DeepEqual(late.Gaps, wantGap) {
		t.Fatalf("late gaps = %#v; want %#v", late.Gaps, wantGap)
	}
	reversed := []Envelope{input[3], input[2], input[1], input[0]}
	for _, want := range []Snapshot{early, late} {
		got, err := SelectSnapshot(t.Context(), want.Boundary, reversed)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("replay at %d: %+v %v, want %+v", want.Boundary.KnownThrough, got, err, want)
		}
	}
}

func TestE01ReplayAndDistinctIdentity(t *testing.T) {
	replay := Envelope{Scope: "scope-a", Key: Key{Source: "source-a", Generation: 1, ID: "same"}, ObservedSeq: 1, Kind: "event", ContentID: "body"}
	laterReplay := replay
	laterReplay.ObservedSeq = 4
	otherGeneration := replay
	otherGeneration.Key.Generation = 2
	otherGeneration.ObservedSeq = 2
	otherGeneration.ContentID = "generation-two"
	input := []Envelope{laterReplay, otherGeneration, replay}

	got, err := SelectSnapshot(context.Background(), Boundary{Scope: "scope-a", KnownThrough: 4, MaxRecords: 10}, input)
	if err != nil {
		t.Fatalf("SelectSnapshot: %v", err)
	}
	want := []Envelope{replay, otherGeneration}
	if !reflect.DeepEqual(got.Records, want) || len(got.Gaps) != 0 {
		t.Fatalf("snapshot = records %#v gaps %#v; want %#v and no gaps", got.Records, got.Gaps, want)
	}
}

func TestE01StableOrderAndInputsUnchanged(t *testing.T) {
	input := []Envelope{
		{Scope: "scope-a", Key: Key{Source: "z", Generation: 1, ID: "b"}, ObservedSeq: 2, Kind: "event", ContentID: "z2"},
		{Scope: "scope-a", Key: Key{Source: "a", Generation: 1, ID: "z"}, ObservedSeq: 1, Kind: "event", ContentID: "a1"},
		{Scope: "scope-a", Key: Key{Source: "a", Generation: 1, ID: "a"}, ObservedSeq: 2, Kind: "event", ContentID: "a2"},
	}
	before := append([]Envelope(nil), input...)
	reversed := []Envelope{input[2], input[1], input[0]}
	b := Boundary{Scope: "scope-a", KnownThrough: 2, MaxRecords: 10}

	first, err := SelectSnapshot(context.Background(), b, input)
	if err != nil {
		t.Fatalf("first order: %v", err)
	}
	second, err := SelectSnapshot(context.Background(), b, reversed)
	if err != nil {
		t.Fatalf("reversed order: %v", err)
	}
	want := []Envelope{input[1], input[2], input[0]}
	if !reflect.DeepEqual(first.Records, want) || !reflect.DeepEqual(second.Records, want) {
		t.Fatalf("records differ from stable order: first %#v second %#v want %#v", first.Records, second.Records, want)
	}
	if !reflect.DeepEqual(input, before) {
		t.Fatalf("input mutated: got %#v want %#v", input, before)
	}
}

func TestE01LimitsCountSelectedOccurrences(t *testing.T) {
	first := Envelope{Scope: "scope-a", Key: Key{Source: "source-a", Generation: 1, ID: "k"}, ObservedSeq: 1, Kind: "event", ContentID: "body"}
	replay := first
	replay.ObservedSeq = 2
	input := []Envelope{first, replay}

	_, err := SelectSnapshot(context.Background(), Boundary{Scope: "scope-a", KnownThrough: 2, MaxRecords: 1}, input)
	if err == nil {
		t.Fatal("expected selected replay occurrence to count against MaxRecords")
	}
	_, err = SelectSnapshot(context.Background(), Boundary{Scope: "scope-a", KnownThrough: 2, MaxRecords: 2}, input)
	if err != nil {
		t.Fatalf("limit equal to selected occurrence count: %v", err)
	}
}

func TestE01RejectsMalformedBoundaryWithoutEchoingValues(t *testing.T) {
	secret := "private-canary-do-not-echo"
	input := []Envelope{{Scope: "scope-a", Key: Key{Source: secret, Generation: 1, ID: secret}, ObservedSeq: 1, Kind: "event", ContentID: secret}}
	boundaries := []Boundary{
		{Scope: "scope-a", KnownThrough: 0, MaxRecords: 1},
		{Scope: "scope-a", KnownThrough: 1, MaxRecords: 0},
		{Scope: "scope-a", KnownThrough: 1, MaxRecords: 50001},
		{Scope: "", KnownThrough: 1, MaxRecords: 1},
	}
	for _, boundary := range boundaries {
		_, err := SelectSnapshot(context.Background(), boundary, input)
		if err == nil {
			t.Fatalf("expected invalid boundary error for %#v", boundary)
		}
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("error leaked supplied value: %q", err)
		}
	}
}

func TestE01Cancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	input := []Envelope{{Scope: "scope-a", Key: Key{Source: "source-a", Generation: 1, ID: "k"}, ObservedSeq: 1, Kind: "event", ContentID: "body"}}
	got, err := SelectSnapshot(ctx, Boundary{Scope: "scope-a", KnownThrough: 1, MaxRecords: 10}, input)
	if err == nil {
		t.Fatal("expected cancellation error")
	}
	if len(got.Records) != 0 || len(got.Gaps) != 0 {
		t.Fatalf("cancelled selection returned partial snapshot: %#v", got)
	}
}

func TestE01ScopeLinksAndQuarantine(t *testing.T) {
	b := Boundary{"a", 3, 6}
	e := Envelope{"a", Key{"agent", 1, "call"}, 1, "request", "payload"}
	retry := e
	retry.Key.ID = "retry"
	link := Envelope{"a", Key{"links", 1, "parent"}, 4, "relation", "link"}
	other := e
	other.Scope = "b"
	other.ContentID = "unrelated"
	input := []Envelope{other, e, retry, link}
	got, err := SelectSnapshot(t.Context(), b, input)
	if err != nil || !reflect.DeepEqual(got.Records, []Envelope{e, retry}) || len(got.Gaps) != 0 {
		t.Fatalf("scoped review: %+v %v", got, err)
	}
	b.KnownThrough = 4
	collision := e
	collision.Kind = "result"
	input = append(input, collision, e)
	got, err = SelectSnapshot(t.Context(), b, input)
	if err != nil || !reflect.DeepEqual(got.Records, []Envelope{retry, link}) || !reflect.DeepEqual(got.Gaps, []Gap{{e.Key, "identity_conflict"}}) {
		t.Fatalf("quarantine: %+v %v", got, err)
	}
}

func TestE01PartitionBeforeValidation(t *testing.T) {
	const secret = "private-canary"
	e := Envelope{"a", Key{secret, 1, ""}, 2, "relation", secret}
	b := Boundary{"a", 1, 1}
	if _, err := SelectSnapshot(t.Context(), b, []Envelope{e}); err != nil {
		t.Fatal("future malformed body affected review")
	}
	b.KnownThrough = 2
	other := e
	other.Scope = "b"
	if _, err := SelectSnapshot(t.Context(), b, []Envelope{other}); err != nil {
		t.Fatal("unrelated malformed record affected review")
	}
	if _, err := SelectSnapshot(t.Context(), b, []Envelope{e}); err == nil || strings.Contains(err.Error(), secret) {
		t.Fatal("expected a safe error for the missing identity")
	}
	e.ObservedSeq = 0
	if _, err := SelectSnapshot(t.Context(), b, []Envelope{e}); err == nil {
		t.Fatal("cannot partition a missing sequence")
	}
}
