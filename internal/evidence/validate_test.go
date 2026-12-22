package evidence

import (
	"reflect"
	"testing"
)

func TestE02BoundaryAndLinkReplay(t *testing.T) {
	task := Ref{KindTask, FixtureEnvelope("task", "t", "t").Key}
	member := Ref{KindActor, FixtureEnvelope("actor", "a", "a").Key}
	link := Relation{Envelope: FixtureEnvelope("relation", "r", "link"), Version: 1, Kind: RelationMember, From: task, To: member, Basis: "declaration"}
	replay := link
	replay.Envelope.ObservedSeq = 2
	in := FixtureReviewInput(2)
	in.Limits = Limits{MaxRelations: 2, MaxSources: 1}
	future := link
	future.Envelope.ObservedSeq = 3
	future.Version = 0
	in.Relations = []Relation{future, replay, link}
	v, err := ValidateInput(t.Context(), in)
	if err != nil || !reflect.DeepEqual(v.Relations, []Relation{link}) {
		t.Fatalf("replay or future error: %v %+v", err, v)
	}
	in.Relations[1].Blocker = "conflict"
	v, err = ValidateInput(t.Context(), in)
	if err != nil || len(v.Relations) != 0 || !reflect.DeepEqual(v.Snapshot.Gaps, []Gap{{link.Envelope.Key, "identity_conflict"}}) {
		t.Fatalf("typed link collision %v %+v", err, v)
	}
	in.Relations[1].Envelope.Key.Source = "different"
	if _, err := ValidateInput(t.Context(), in); err == nil {
		t.Fatal("ignored source limit")
	}
}

func TestE02RecordAndLinkCannotShareIdentity(t *testing.T) {
	task := Ref{KindTask, FixtureEnvelope("task", "t", "t").Key}
	member := Ref{KindActor, FixtureEnvelope("actor", "a", "a").Key}
	in := FixtureReviewInput(2, validRecord(FixtureEnvelope("actor", "a", "a"), ActorBody{Identity: member, Role: "worker"}))
	in.Relations = []Relation{{Envelope: FixtureEnvelope("relation", "a", "a"), Version: 1, Kind: RelationMember, From: task, To: member, Basis: "declaration"}}
	v, err := ValidateInput(t.Context(), in)
	if err != nil || len(v.Records)+len(v.Relations)+len(v.Snapshot.Records) != 0 || len(v.Snapshot.Gaps) != 1 {
		t.Fatalf("cross-kind conflict %+v %v", v, err)
	}
}
