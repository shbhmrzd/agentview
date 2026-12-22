package evidence

import "testing"

func TestE03NativePairRequiresUniqueParticipants(t *testing.T) {
	task := e03Ref(KindTask, "p", "task")
	a := e03Ref(KindAttempt, "p", "a")
	o := e03Ref(KindObservation, "p", "o")
	worker := e03Ref(KindActor, "p", "actor")
	call := NativeCall{Task: task, Participant: worker, Session: "s", ID: "1"}
	records := []Record{e03Record(a, 1, AttemptBody{Call: &call}), e03Record(o, 2, ObservationBody{Call: &call, Attempt: &a, Producer: worker, Outcome: "passed"})}
	link := Relation{Envelope: Envelope{"scope", Key{"p", 1, "r"}, 3, "relation", "r"}, From: a, To: o, Kind: RelationAnswered, Basis: "native_tool"}
	check := func(want LinkQualification) {
		t.Helper()
		g, err := ResolveLinks(t.Context(), e03Input(records, []Relation{link}, 4))
		if err != nil || g.Related(a, o).Qualification != want {
			t.Fatalf("got %+v, %v want %s", g.Related(a, o), err, want)
		}
	}
	check(LinkDirect)
	extra := call
	records = append(records, e03Record(e03Ref(KindAttempt, "p", "b"), 4, AttemptBody{Call: &extra}))
	check(LinkAmbiguous)
	extra.Session = "different"
	check(LinkDirect)
	extra = call
	records[2].Envelope.Key.Generation++
	check(LinkDirect)
	link.Kind = RelationReturned
	check(LinkRejected)
}

func TestE03DelegationLoop(t *testing.T) {
	a := e03Ref(KindActor, "p", "a")
	b := e03Ref(KindActor, "p", "b")
	task := e03Ref(KindTask, "p", "task")
	d := e03Ref(KindDelegation, "p", "d")
	e := e03Ref(KindDelegation, "p", "e")
	records := []Record{e03Record(task, 1, TaskBody{MemberRefs: []Ref{d, e}}), e03Record(d, 1, DelegationBody{Parent: a, Child: &b, Task: task}), e03Record(e, 2, DelegationBody{Parent: b, Child: &a, Task: task})}
	g, err := ResolveLinks(t.Context(), e03Input(records, nil, 3))
	if err != nil || !g.HasRejectedCycle() {
		t.Fatalf("accepted parent loop %v", err)
	}
	s, err := SliceTask(t.Context(), g, task)
	if err != nil || s.Contains(d) || s.Contains(e) {
		t.Fatalf("loop leaked into slice %+v %v", s, err)
	}
}
