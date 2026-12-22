package evidence

import (
	"context"
	"reflect"
	"testing"
)

func TestE03UniqueOutcomeRefsUsesOnlyExplicitLineage(t *testing.T) {
	original := e03Ref(KindObservation, "worker", "original")
	copyRef := e03Ref(KindObservation, "parent", "copied")
	independent := e03Ref(KindObservation, "worker", "independent")
	summary := e03Ref(KindObservation, "parent", "summary")
	records := []Record{
		e03Record(original, 1, ObservationBody{Producer: e03Ref(KindActor, "worker", "actor"), Outcome: "pass"}),
		e03Record(copyRef, 2, ObservationBody{Producer: e03Ref(KindActor, "parent", "actor"), Outcome: "pass"}),
		e03Record(independent, 3, ObservationBody{Producer: e03Ref(KindActor, "worker", "actor"), Outcome: "pass"}),
		e03Record(summary, 4, ObservationBody{Producer: e03Ref(KindActor, "parent", "actor"), Outcome: "combined"}),
	}
	records[1].Lineage = []Ref{original}
	records[3].Lineage = []Ref{original, independent}
	g, err := ResolveLinks(context.Background(), e03Input(records, nil, 4))
	if err != nil {
		t.Fatal(err)
	}
	want := []Ref{summary, independent, original}
	if got := g.UniqueOutcomeRefs(); !reflect.DeepEqual(got, want) {
		t.Fatalf("unique outcomes = %#v, want %#v", got, want)
	}
}

func TestE03OutcomeCopyDoesNotCollapseDelivery(t *testing.T) {
	task := e03Ref(KindTask, "parent", "task")
	parent := e03Ref(KindActor, "parent", "actor")
	child := e03Ref(KindActor, "worker", "actor")
	del := e03Ref(KindDelegation, "parent", "delegation")
	original := e03Ref(KindObservation, "worker", "original")
	copyRef := e03Ref(KindObservation, "parent", "copy")
	records := []Record{
		e03Record(task, 1, TaskBody{}),
		e03Record(parent, 1, ActorBody{Identity: parent, Role: "parent"}),
		e03Record(child, 1, ActorBody{Identity: child, Role: "worker"}),
		e03Record(del, 1, DelegationBody{Parent: parent, Launch: del, Task: task, Child: &child}),
		e03Record(original, 1, ObservationBody{Producer: child, Outcome: "done"}),
		e03Record(copyRef, 2, ObservationBody{Producer: child, Outcome: "done"}),
	}
	records[5].Lineage = []Ref{original}
	link := Relation{Envelope: Envelope{Scope: "scope", Key: Key{Source: "links", Generation: 1, ID: "returned"}, ObservedSeq: 2, Kind: "relation", ContentID: "returned"}, From: del, To: copyRef, Kind: RelationReturned, Basis: RelationBasis("native_tool"), Version: 1, Sources: []Ref{child}}
	// A distinct launch key is represented by the delegation's native launch ref.
	dlaunch := e03Ref(KindAction, "parent", "launch")
	records[3].Body = DelegationBody{Parent: parent, Launch: dlaunch, Task: task, Child: &child}
	launchRec := e03Record(dlaunch, 1, ActionBody{Task: &task})
	records = append(records, launchRec)
	body := records[5].Body.(ObservationBody)
	body.Launch = &dlaunch
	body.Recipient = &parent
	records[5].Body = body
	g, err := ResolveLinks(context.Background(), e03Input(records, []Relation{link}, 2))
	if err != nil {
		t.Fatal(err)
	}
	if got := g.UniqueOutcomeRefs(); !reflect.DeepEqual(got, []Ref{original}) {
		t.Fatalf("unique outcomes = %#v", got)
	}
	if got := g.Related(del, copyRef); got.Qualification != LinkDirect {
		t.Fatalf("delivery relation was lost or collapsed: %#v", got)
	}
}
