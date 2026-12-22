package evidence

import "sort"

type MethodDimension string

const (
	MethodFamily             MethodDimension = "family"
	MethodImplementation     MethodDimension = "implementation"
	MethodSelector           MethodDimension = "selector"
	MethodFlags              MethodDimension = "flags"
	MethodPredicate          MethodDimension = "predicate"
	MethodSimulatedInput     MethodDimension = "simulated_input"
	MethodFixtureSequence    MethodDimension = "fixture_publication_sequence"
	MethodToolVersions       MethodDimension = "tool_versions"
	MethodDependencyVersions MethodDimension = "dependency_versions"
	MethodConfiguration      MethodDimension = "configuration"
	MethodEnvironment        MethodDimension = "environment"
	MethodCaching            MethodDimension = "caching"
	MethodRunner             MethodDimension = "runner"
)

type MethodValue struct {
	Value      string
	Declared   bool
	Applicable bool
	Observed   bool
}

type NamedValue struct {
	Name  string
	Value string
}

type StructuredMethodValue struct {
	Values     []NamedValue
	Declared   bool
	Applicable bool
	Observed   bool
}

type Method struct {
	Family             MethodValue
	Implementation     MethodValue
	Selector           StructuredMethodValue
	Flags              MethodValue
	Predicate          MethodValue
	SimulatedInput     MethodValue
	FixtureSequence    MethodValue
	ToolVersions       MethodValue
	DependencyVersions MethodValue
	Configuration      StructuredMethodValue
	Environment        MethodValue
	Caching            MethodValue
	Runner             MethodValue
}

type MethodComparison struct {
	Previous   Method
	Current    Method
	Dimensions map[MethodDimension]ComparisonState
}

func compareMethodValue(a, b MethodValue) ComparisonState {
	if !a.Declared || !b.Declared {
		return ComparisonUnknown
	}
	if !a.Applicable && !b.Applicable {
		return ComparisonNotApplicable
	}
	if a.Applicable != b.Applicable {
		return ComparisonDifferent
	}
	if !a.Observed || !b.Observed {
		return ComparisonUnknown
	}
	if a.Value == b.Value {
		return ComparisonSame
	}
	return ComparisonDifferent
}

func compareStructuredMethodValue(a, b StructuredMethodValue) ComparisonState {
	if !a.Declared || !b.Declared {
		return ComparisonUnknown
	}
	if !a.Applicable && !b.Applicable {
		return ComparisonNotApplicable
	}
	if a.Applicable != b.Applicable {
		return ComparisonDifferent
	}
	if !a.Observed || !b.Observed {
		return ComparisonUnknown
	}
	return CompareNamedValues(a.Values, b.Values)
}

func methodDimensions(m Method) map[MethodDimension]MethodValue {
	return map[MethodDimension]MethodValue{
		MethodFamily: m.Family, MethodImplementation: m.Implementation,
		MethodFlags: m.Flags, MethodPredicate: m.Predicate, MethodSimulatedInput: m.SimulatedInput,
		MethodFixtureSequence: m.FixtureSequence, MethodToolVersions: m.ToolVersions,
		MethodDependencyVersions: m.DependencyVersions,
		MethodEnvironment:        m.Environment, MethodCaching: m.Caching, MethodRunner: m.Runner,
	}
}

func CompareMethod(previous, current Method) MethodComparison {
	left, right := methodDimensions(previous), methodDimensions(current)
	result := MethodComparison{Previous: previous, Current: current, Dimensions: make(map[MethodDimension]ComparisonState, len(left))}
	for dimension, value := range left {
		result.Dimensions[dimension] = compareMethodValue(value, right[dimension])
	}
	result.Dimensions[MethodSelector] = compareStructuredMethodValue(previous.Selector, current.Selector)
	result.Dimensions[MethodConfiguration] = compareStructuredMethodValue(previous.Configuration, current.Configuration)
	return result
}

// CompareNamedValues compares structured declarations without modifying the
// input slices. Duplicate names are preserved and therefore remain visible.
func CompareNamedValues(previous, current []NamedValue) ComparisonState {
	left := append([]NamedValue(nil), previous...)
	right := append([]NamedValue(nil), current...)
	less := func(values []NamedValue) func(i, j int) bool {
		return func(i, j int) bool {
			if values[i].Name != values[j].Name {
				return values[i].Name < values[j].Name
			}
			return values[i].Value < values[j].Value
		}
	}
	sort.Slice(left, less(left))
	sort.Slice(right, less(right))
	if len(left) != len(right) {
		return ComparisonDifferent
	}
	for i := range left {
		if left[i] != right[i] {
			return ComparisonDifferent
		}
	}
	return ComparisonSame
}
