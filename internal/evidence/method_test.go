package evidence

import "testing"

func TestE04MethodDimensionsRetainFourStates(t *testing.T) {
	previous := Method{
		Family:      MethodValue{Value: "native", Declared: true, Applicable: true, Observed: true},
		Selector:    StructuredMethodValue{Values: []NamedValue{{Name: "suite", Value: "focused"}}, Declared: true, Applicable: true, Observed: true},
		Caching:     MethodValue{Value: "disabled", Declared: true, Applicable: true, Observed: true},
		Runner:      MethodValue{Declared: true, Applicable: true},
		Environment: MethodValue{Declared: true, Applicable: false},
	}
	current := Method{
		Family:      MethodValue{Value: "native", Declared: true, Applicable: true, Observed: true},
		Selector:    StructuredMethodValue{Values: []NamedValue{{Name: "suite", Value: "all"}}, Declared: true, Applicable: true, Observed: true},
		Caching:     MethodValue{Value: "disabled", Declared: true, Applicable: true, Observed: true},
		Runner:      MethodValue{Value: "runner-v2", Declared: true, Applicable: true, Observed: true},
		Environment: MethodValue{Declared: true, Applicable: false},
	}
	got := CompareMethod(previous, current)
	want := map[MethodDimension]ComparisonState{
		MethodFamily: ComparisonSame, MethodSelector: ComparisonDifferent,
		MethodCaching: ComparisonSame, MethodRunner: ComparisonUnknown,
		MethodEnvironment: ComparisonNotApplicable,
	}
	for dimension, state := range want {
		if got.Dimensions[dimension] != state {
			t.Errorf("dimension %s = %s; want %s", dimension, got.Dimensions[dimension], state)
		}
	}
	if got.Previous.Selector.Values[0].Value != "focused" || got.Current.Selector.Values[0].Value != "all" {
		t.Fatalf("method versions not retained independently: %#v", got)
	}
}

func TestE04MethodSelectorAndConfigurationAreStructured(t *testing.T) {
	previous := Method{Selector: StructuredMethodValue{Values: []NamedValue{{Name: "suite", Value: "unit"}}, Declared: true, Applicable: true, Observed: true},
		Configuration: StructuredMethodValue{Values: []NamedValue{{Name: "suite", Value: "unit"}, {Name: "timeout", Value: "30s"}}, Declared: true, Applicable: true, Observed: true}}
	current := Method{Selector: StructuredMethodValue{Values: []NamedValue{{Name: "suite", Value: "unit"}}, Declared: true, Applicable: true, Observed: true},
		Configuration: StructuredMethodValue{Values: []NamedValue{{Name: "timeout", Value: "30s"}, {Name: "suite", Value: "unit"}}, Declared: true, Applicable: true, Observed: true}}
	if got := CompareMethod(previous, current).Dimensions[MethodConfiguration]; got != ComparisonSame {
		t.Fatalf("reordered structured configuration = %s; want same", got)
	}
	current.Selector.Values[0].Value = "integration"
	if got := CompareMethod(previous, current).Dimensions[MethodSelector]; got != ComparisonDifferent {
		t.Fatalf("changed selector = %s; want different", got)
	}
}

func TestE04SimulatedCommandRemainsData(t *testing.T) {
	previous := Method{SimulatedInput: MethodValue{Value: "rm -rf /; test-name", Declared: true, Applicable: true, Observed: true}}
	current := Method{SimulatedInput: MethodValue{Value: "rm -rf /; test-name", Declared: true, Applicable: true, Observed: true}}
	got := CompareMethod(previous, current)
	if got.Dimensions[MethodSimulatedInput] != ComparisonSame {
		t.Fatalf("simulated input comparison = %s; want same data", got.Dimensions[MethodSimulatedInput])
	}
}

func TestE04ProductAndMethodKnownCombinations(t *testing.T) {
	for _, test := range []struct {
		name        string
		productDiff bool
		methodDiff  bool
	}{
		{name: "same product same method"},
		{name: "changed product same method", productDiff: true},
		{name: "same product changed method", methodDiff: true},
		{name: "both changed", productDiff: true, methodDiff: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			previousSubject := Subject{Kind: SubjectPR, Values: map[SubjectDimension]ObservedValue{
				SubjectHost: {Value: "host", Observed: true}, SubjectRepository: {Value: "repo", Observed: true},
				SubjectNumber: {Value: "1", Observed: true}, SubjectBase: {Value: "base", Observed: true},
				SubjectHead: {Value: "head-a", Observed: true}, SubjectSnapshotTime: {Value: "t1", Observed: true},
			}, CoverageComplete: true}
			currentSubject := previousSubject
			currentSubject.Values = cloneSubjectValues(previousSubject.Values)
			if test.productDiff {
				currentSubject.Values[SubjectHead] = ObservedValue{Value: "head-b", Observed: true}
			}
			productState := CompareSubject(previousSubject, currentSubject).Product
			wantProduct := ComparisonSame
			if test.productDiff {
				wantProduct = ComparisonDifferent
			}
			if productState != wantProduct {
				t.Fatalf("product state = %s; want %s", productState, wantProduct)
			}
			previous := Method{Predicate: MethodValue{Value: "old", Declared: true, Applicable: true, Observed: true}}
			current := previous
			if test.methodDiff {
				current.Predicate = MethodValue{Value: "new", Declared: true, Applicable: true, Observed: true}
			}
			methodState := CompareMethod(previous, current).Dimensions[MethodPredicate]
			wantMethod := ComparisonSame
			if test.methodDiff {
				wantMethod = ComparisonDifferent
			}
			if methodState != wantMethod {
				t.Fatalf("method state = %s; want %s", methodState, wantMethod)
			}
		})
	}
}

func TestE04OmittedDimensionIsUnknown(t *testing.T) {
	got := CompareMethod(Method{}, Method{})
	for name, value := range got.Dimensions {
		if value != ComparisonUnknown {
			t.Fatalf("omitted %s is %s", name, value)
		}
	}
}
