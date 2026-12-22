package evidence

import (
	"context"
	"slices"
	"testing"
)

func TestE03TypedLookupAndProofQualification(t *testing.T) {
	a := e03Ref(KindAttempt, "runner", "a")
	o := e03Ref(KindObservation, "runner", "o")
	records := []Record{e03Record(a, 1, AttemptBody{State: ExecutionConfirmed}), e03Record(o, 1, ObservationBody{Producer: a})}
	rels := []Relation{{Envelope: Envelope{Scope: "scope", Key: Key{Source: "rel", Generation: 1, ID: "r"}, ObservedSeq: 1, Kind: "relation", ContentID: "r"}, From: a, To: o, Kind: RelationAnswered, Basis: RelationBasis("declaration"), Version: 1}}
	g, err := ResolveLinks(context.Background(), e03Input(records, rels, 1))
	if err != nil {
		t.Fatal(err)
	}
	if got := g.Related(a, o); got.Qualification != LinkDeclared {
		t.Fatalf("forward relation: %#v", got)
	}
	if got := g.Related(o, a); got.Qualification != LinkRejected {
		t.Fatalf("reverse lookup created causal edge: %#v", got)
	}
	if g.Related(a, o).ProofEligible() {
		t.Fatal("declaration must not prove an answered result")
	}
}

func TestE03SharedPrincipalWithholdsActorLinks(t *testing.T) {
	principal := e03Ref(KindGrant, "service", "same-principal")
	a := e03Ref(KindActor, "worker-a", "actor")
	b := e03Ref(KindActor, "worker-b", "actor")
	records := []Record{e03Record(a, 1, ActorBody{Identity: a, Role: "worker", Service: &principal}), e03Record(b, 1, ActorBody{Identity: b, Role: "worker", Service: &principal})}
	g, err := ResolveLinks(context.Background(), e03Input(records, nil, 1))
	if err != nil {
		t.Fatal(err)
	}
	if g.Lookup(a).Qualification != LinkAmbiguous || g.Lookup(b).Qualification != LinkAmbiguous {
		t.Fatal("shared principal must not resolve either worker")
	}
}

func TestE03RelationCycleAndLateAcquisition(t *testing.T) {
	a, b := e03Ref(KindDelegation, "p", "a"), e03Ref(KindDelegation, "p", "b")
	records := []Record{e03Record(a, 1, DelegationBody{}), e03Record(b, 1, DelegationBody{})}
	mk := func(id string, from, to Ref, seq uint64) Relation {
		return Relation{Envelope: Envelope{Scope: "scope", Key: Key{Source: "rel", Generation: 1, ID: id}, ObservedSeq: seq, Kind: "relation", ContentID: id}, From: from, To: to, Kind: RelationLaunched, Basis: RelationBasis("native_tool"), Version: 1}
	}
	rels := []Relation{mk("ab", a, b, 1), mk("ba", b, a, 1), mk("late", a, a, 2)}
	g, err := ResolveLinks(context.Background(), e03Input(records, rels, 1))
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Relations()) != 2 {
		t.Fatalf("late relation visible: %#v", g.Relations())
	}
	for _, link := range g.Relations() {
		if link.Qualification != LinkRejected {
			t.Fatalf("cycle edge accepted: %#v", link)
		}
	}
}

func TestE03IncompleteMembershipIsWithheld(t *testing.T) {
	task := e03Ref(KindTask, "p", "task")
	missing := e03Ref(KindAttempt, "runner", "not-collected")
	g, err := ResolveLinks(context.Background(), e03Input([]Record{e03Record(task, 1, TaskBody{MemberRefs: []Ref{missing}})}, nil, 1))
	if err != nil {
		t.Fatal(err)
	}
	slice, err := SliceTask(context.Background(), g, task)
	if err != nil {
		t.Fatal(err)
	}
	if slice.Contains(missing) || !slices.Contains(slice.Gaps, missing) {
		t.Fatalf("missing membership was silently accepted: %#v", slice)
	}
}
