package evidence

import (
	"context"
	"testing"
)

func e03Ref(kind Kind, source, id string) Ref {
	return Ref{Kind: kind, Key: Key{Source: source, Generation: 1, ID: id}}
}

func e03Record(ref Ref, seq uint64, body Body) Record {
	return Record{Envelope: Envelope{Scope: "scope", Key: ref.Key, ObservedSeq: seq, Kind: string(ref.Kind), ContentID: ref.Key.ID}, Version: 1, Body: body}
}

func e03Input(records []Record, relations []Relation, cutoff uint64) ValidatedInput {
	return ValidatedInput{Snapshot: Snapshot{Boundary: Boundary{Scope: "scope", KnownThrough: cutoff}}, Records: records, Relations: relations}
}

func TestE03IdentityAndScope(t *testing.T) {
	ctx := context.Background()
	actor1 := e03Ref(KindActor, "producer-a", "actor-1")
	actor2 := e03Ref(KindActor, "producer-a", "actor-2")
	// Two records claim the same native identity in one producer namespace.
	identity := e03Ref(KindActor, "native", "shared")
	records := []Record{
		e03Record(actor1, 1, ActorBody{Identity: identity, Role: "worker"}),
		e03Record(actor2, 2, ActorBody{Identity: identity, Role: "worker"}),
	}
	g, err := ResolveLinks(ctx, e03Input(records, nil, 2))
	if err != nil {
		t.Fatal(err)
	}
	if g.Lookup(identity).Qualification != LinkAmbiguous {
		t.Fatalf("duplicate identity should be withheld, got %#v", g.Lookup(identity))
	}

	// The same textual native ID in another session/source is a separate identity.
	other := e03Ref(KindActor, "native-other-session", "shared")
	records = append(records, e03Record(other, 2, ActorBody{Identity: other, Role: "worker"}))
	g, err = ResolveLinks(ctx, e03Input(records[2:], nil, 2))
	if err != nil {
		t.Fatal(err)
	}
	if g.Lookup(other).Qualification != LinkDirect {
		t.Fatalf("distinct source identity not resolved: %#v", g.Lookup(other))
	}
}

func TestE03TaskSliceAndContextOnlyLinks(t *testing.T) {
	task := e03Ref(KindTask, "producer", "task")
	prA := e03Ref(KindArtifact, "host", "pr-a")
	prB := e03Ref(KindArtifact, "host", "pr-b")
	attempt := e03Ref(KindAttempt, "runner", "attempt-a")
	action := e03Ref(KindAction, "tool", "action-a")
	records := []Record{
		e03Record(task, 1, TaskBody{MemberRefs: []Ref{prA, prB, action}}),
		e03Record(prA, 1, ArtifactBody{ArtifactKind: "pr", Resource: prA}),
		e03Record(prB, 1, ArtifactBody{ArtifactKind: "pr", Resource: prB}),
		e03Record(attempt, 1, AttemptBody{Action: action, State: ExecutionConfirmed}),
		e03Record(action, 1, ActionBody{Task: &task}),
	}
	rel := Relation{Envelope: Envelope{Scope: "scope", Key: Key{Source: "links", Generation: 1, ID: "context"}, ObservedSeq: 2, Kind: "relation", ContentID: "context"}, From: prA, To: prB, Kind: "related", Basis: RelationBasis("declaration"), Version: 1}
	g, err := ResolveLinks(context.Background(), e03Input(records, []Relation{rel}, 2))
	if err != nil {
		t.Fatal(err)
	}
	slice, err := SliceTask(context.Background(), g, task)
	if err != nil {
		t.Fatal(err)
	}
	if !slice.Contains(prA) || !slice.Contains(prB) || !slice.Contains(action) {
		t.Fatalf("explicit members missing: %#v", slice)
	}
	if slice.Contains(attempt) {
		t.Fatal("attempt was transferred through contextual PR link")
	}
	if g.Related(prA, prB).Qualification != LinkDeclared {
		t.Fatalf("contextual link not preserved: %#v", g.Related(prA, prB))
	}
}

func TestE03CyclesAndRejectedEdgeTraversal(t *testing.T) {
	task := e03Ref(KindTask, "p", "task")
	d1 := e03Ref(KindDelegation, "p", "d1")
	d2 := e03Ref(KindDelegation, "p", "d2")
	child1 := e03Ref(KindActor, "child", "one")
	child2 := e03Ref(KindActor, "child", "two")
	records := []Record{
		e03Record(task, 1, TaskBody{MemberRefs: []Ref{d1}}),
		e03Record(d1, 1, DelegationBody{Parent: task, Launch: d2, Task: task, Child: &child1}),
		e03Record(d2, 1, DelegationBody{Parent: task, Launch: d1, Task: task, Child: &child2}),
	}
	g, err := ResolveLinks(context.Background(), e03Input(records, nil, 2))
	if err != nil {
		t.Fatal(err)
	}
	if !g.HasRejectedCycle() {
		t.Fatal("delegation cycle not rejected")
	}
	slice, err := SliceTask(context.Background(), g, task)
	if err != nil {
		t.Fatal(err)
	}
	if slice.Contains(child1) || slice.Contains(child2) {
		t.Fatal("traversed past rejected delegation cycle")
	}
}

func TestE03LateRelationAndDeliveryLineage(t *testing.T) {
	parent := e03Ref(KindActor, "p", "parent")
	child := e03Ref(KindActor, "c", "child")
	ret := e03Ref(KindObservation, "c", "return")
	assignment := e03Ref(KindDelegation, "p", "assignment")
	records := []Record{
		e03Record(assignment, 1, DelegationBody{Parent: parent, Child: &child}),
		e03Record(parent, 1, ActorBody{Identity: parent, Role: "parent"}),
		e03Record(child, 1, ActorBody{Identity: child, Role: "worker"}),
		e03Record(ret, 1, ObservationBody{Producer: child, Outcome: "done"}),
	}
	relation := Relation{Envelope: Envelope{Scope: "scope", Key: Key{Source: "links", Generation: 1, ID: "return"}, ObservedSeq: 3, Kind: "relation", ContentID: "return"}, From: assignment, To: ret, Kind: "returned", Basis: RelationBasis("declaration"), Version: 1, Sources: []Ref{child}}
	g, err := ResolveLinks(context.Background(), e03Input(records, []Relation{relation}, 2))
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Relations()) != 0 {
		t.Fatal("late relationship changed historical graph")
	}
	g, err = ResolveLinks(context.Background(), e03Input(records, []Relation{relation}, 3))
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Incoming(ret)) != 1 || len(g.Outgoing(assignment)) != 1 || len(g.Lineages(ret)) != 1 {
		t.Fatalf("return lineage not retained: %#v", g.Lineages(ret))
	}
}
