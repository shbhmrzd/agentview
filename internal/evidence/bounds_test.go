package evidence

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func boundKey(source, id string) Key { return Key{Source: source, Generation: 1, ID: id} }
func boundRecord(source, id string, seq uint64) Record {
	k := boundKey(source, id)
	return Record{Envelope: Envelope{Scope: "bounds", Key: k, ObservedSeq: seq, Kind: string(KindTask), ContentID: id}, Version: 1, Basis: BasisSnapshot, Origin: "synthetic", Sensitivity: SensitivityShareable, Body: TaskBody{}}
}
func boundInput() ReviewInput {
	task := Ref{Kind: KindTask, Key: boundKey("decision", "task")}
	return ReviewInput{Boundary: Boundary{Scope: "bounds", KnownThrough: 2, MaxRecords: 50000}, Decision: Decision{Task: task, Purpose: PurposeReview, At: 1, EvaluationVersion: 1}, Rules: RuleSet{Version: 1}}
}

func TestE10RecordAndRelationCeilings(t *testing.T) {
	in := boundInput()
	in.Records = make([]Record, 50000)
	for i := range in.Records {
		in.Records[i] = boundRecord("source-0", fmt.Sprintf("r-%d", i), 1)
	}
	if _, err := ValidateInput(t.Context(), in); err != nil {
		t.Fatalf("at 50,000 selected records: %v", err)
	}
	in.Records = append(in.Records, boundRecord("source-0", "r-over", 1))
	if _, err := ValidateInput(t.Context(), in); !errors.Is(err, errLimit) {
		t.Fatalf("50,001 selected records error=%v, want limit", err)
	}

	in = boundInput()
	in.Boundary.MaxRecords = 1
	in.Records = []Record{boundRecord("records", "task", 1)}
	in.Relations = make([]Relation, 100000)
	from := Ref{Kind: KindTask, Key: boundKey("refs", "from")}
	to := Ref{Kind: KindActor, Key: boundKey("refs", "to")}
	for i := range in.Relations {
		id := fmt.Sprintf("rel-%d", i)
		in.Relations[i] = Relation{Envelope: Envelope{Scope: "bounds", Key: boundKey("relation-source", id), ObservedSeq: 1, Kind: "relation", ContentID: id}, From: from, To: to, Kind: RelationRelated, Basis: RelationBasis(BasisDeclaration), Version: 1}
	}
	if _, err := ValidateInput(t.Context(), in); err != nil {
		t.Fatalf("at 100,000 relations: %v", err)
	}
	in.Relations = append(in.Relations, Relation{Envelope: Envelope{Scope: "bounds", Key: boundKey("relation-source", "over"), ObservedSeq: 1, Kind: "relation", ContentID: "over"}, From: from, To: to, Kind: RelationRelated, Basis: RelationBasis(BasisDeclaration), Version: 1})
	if _, err := ValidateInput(t.Context(), in); !errors.Is(err, errLimit) {
		t.Fatalf("100,001 relations error=%v, want limit", err)
	}
}

func TestE10SourceAtomAndDepthCeilings(t *testing.T) {
	in := boundInput()
	in.Boundary.MaxRecords = 1
	in.Records = []Record{boundRecord("record-source", "task", 1)}
	from := Ref{Kind: KindTask, Key: boundKey("refs", "from")}
	to := Ref{Kind: KindActor, Key: boundKey("refs", "to")}
	for i := 0; i < 255; i++ {
		id := fmt.Sprintf("source-%d", i)
		in.Relations = append(in.Relations, Relation{Envelope: Envelope{Scope: "bounds", Key: boundKey(id, "rel"), ObservedSeq: 1, Kind: "relation", ContentID: id}, From: from, To: to, Kind: RelationRelated, Basis: RelationBasis(BasisDeclaration), Version: 1})
	}
	if _, err := ValidateInput(t.Context(), in); err != nil {
		t.Fatalf("at 256 sources: %v", err)
	}
	in.Relations = append(in.Relations, Relation{Envelope: Envelope{Scope: "bounds", Key: boundKey("source-255", "rel"), ObservedSeq: 1, Kind: "relation", ContentID: "extra"}, From: from, To: to, Kind: RelationRelated, Basis: RelationBasis(BasisDeclaration), Version: 1})
	if _, err := ValidateInput(t.Context(), in); !errors.Is(err, errLimit) {
		t.Fatalf("257 sources error=%v, want limit", err)
	}

	in = boundInput()
	in.Boundary.MaxRecords = 1
	in.Records = []Record{boundRecord("record-source", "task", 1)}
	for i := 0; i < 1024; i++ {
		key := boundKey("atoms", fmt.Sprintf("a-%d", i))
		subject := Ref{Kind: KindTask, Key: boundKey("subject", fmt.Sprintf("s-%d", i))}
		in.Decision.Requested = append(in.Decision.Requested, Proposition{Key: key, Kind: "attempt_outcome", Subject: subject, At: 1, Quantifier: "one"})
	}
	if _, err := ValidateInput(t.Context(), in); err != nil {
		t.Fatalf("at 1,024 requested atoms: %v", err)
	}
	in.Decision.Requested = append(in.Decision.Requested, Proposition{Key: boundKey("atoms", "overflow"), Kind: "attempt_outcome", Subject: Ref{Kind: KindTask, Key: boundKey("subject", "overflow")}, At: 1, Quantifier: "one"})
	if _, err := ValidateInput(t.Context(), in); !errors.Is(err, errLimit) {
		t.Fatalf("1,025 atoms error=%v, want limit", err)
	}

	for _, levels := range []int{32, 33} {
		g := delegationChain(levels)
		_, err := ResolveLinks(t.Context(), g)
		if levels == 32 && err != nil {
			t.Fatalf("32 delegation levels: %v", err)
		}
		if levels == 33 && !errors.Is(err, errGraphLimit) {
			t.Fatalf("33 delegation levels error=%v, want bounded traversal", err)
		}
	}
}

func delegationChain(levels int) ValidatedInput {
	task := Ref{Kind: KindTask, Key: boundKey("task", "task")}
	records := []Record{boundRecord("task", "task", 1)}
	parent := Ref{Kind: KindActor, Key: boundKey("actor", "root")}
	for i := 0; i < levels; i++ {
		child := Ref{Kind: KindActor, Key: boundKey("actor", fmt.Sprintf("child-%d", i))}
		launch := Ref{Kind: KindAction, Key: boundKey("launch", fmt.Sprintf("launch-%d", i))}
		key := boundKey("delegation", fmt.Sprintf("d-%d", i))
		e := Envelope{Scope: "bounds", Key: key, ObservedSeq: uint64(i + 1), Kind: string(KindDelegation), ContentID: key.ID}
		records = append(records, Record{Envelope: e, Version: 1, Basis: BasisNativeTool, Origin: "synthetic", Sensitivity: SensitivityShareable, Body: DelegationBody{Parent: parent, Launch: launch, Task: task, Child: &child, Obligation: "required", Dependency: "required"}})
		parent = child
	}
	return ValidatedInput{Snapshot: Snapshot{Boundary: Boundary{Scope: "bounds", KnownThrough: uint64(levels + 1), MaxRecords: 50000}}, Records: records}
}

func TestE10CancellationIsNotAResult(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ValidateInput(ctx, boundInput()); !errors.Is(err, context.Canceled) {
		t.Fatalf("ValidateInput cancellation=%v", err)
	}
	if _, err := ResolveLinks(ctx, ValidatedInput{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("ResolveLinks cancellation=%v", err)
	}
}
