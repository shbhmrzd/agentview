package evidence

import (
	"reflect"
	"testing"
)

func TestE08HistoricalReplayStableAtEachCutoff(t *testing.T) {
	p := reviewProp("synthetic-attempt", "attempt_outcome", "passed")
	earlyPass := reviewObservation("attempt-pass", 1, p, "passed")
	laterConflict := reviewObservation("same-attempt-conflict", 3, p, "failed")
	in := reviewFixture(1, p, earlyPass, laterConflict)
	first, err := Evaluate(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Findings) != 1 || first.Findings[0].Assessment.State != AssessmentSupported {
		t.Fatalf("cutoff 1: %+v", first)
	}
	in.Boundary.KnownThrough = 3
	later, err := Evaluate(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	if len(later.Findings) != 1 || later.Findings[0].Assessment.State != AssessmentUnknown || !later.Findings[0].Assessment.Conflict {
		t.Fatalf("cutoff 3 conflict: %+v", later)
	}
	in.Boundary.KnownThrough = 1
	replayed, err := Evaluate(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, replayed) {
		t.Fatalf("later evidence changed frozen cutoff: first=%+v replay=%+v", first, replayed)
	}
	in.Records[0], in.Records[1] = in.Records[1], in.Records[0]
	shuffled, err := Evaluate(t.Context(), in)
	if err != nil || !reflect.DeepEqual(first, shuffled) {
		t.Fatalf("physical order changed replay: %+v %v", shuffled, err)
	}
}

func TestE08MethodChangeVariantRemainsScoped(t *testing.T) {
	old := Method{Family: MethodValue{Value: "browser", Declared: true, Applicable: true, Observed: true}, Selector: StructuredMethodValue{Values: []NamedValue{{Name: "request", Value: "generic retry"}}, Declared: true, Applicable: true, Observed: true}}
	new := Method{Family: MethodValue{Value: "browser", Declared: true, Applicable: true, Observed: true}, Selector: StructuredMethodValue{Values: []NamedValue{{Name: "request", Value: "recognized check"}}, Declared: true, Applicable: true, Observed: true}}
	c := CompareMethod(old, new)
	if c.Dimensions[MethodFamily] != ComparisonSame || c.Dimensions[MethodSelector] != ComparisonDifferent {
		t.Fatalf("method comparison widened beyond changed selector: %+v", c.Dimensions)
	}
	unknown := Method{Family: MethodValue{Value: "browser", Declared: true, Applicable: true, Observed: true}}
	if CompareMethod(old, unknown).Dimensions[MethodSelector] != ComparisonUnknown {
		t.Fatal("missing selector should not imply unchanged method")
	}
}
