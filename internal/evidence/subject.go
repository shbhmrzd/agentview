package evidence

import "sort"

type ComparisonState string

const (
	ComparisonSame          ComparisonState = "same"
	ComparisonDifferent     ComparisonState = "different"
	ComparisonUnknown       ComparisonState = "unknown"
	ComparisonNotApplicable ComparisonState = "not_applicable"
)

type SubjectKind string

const (
	SubjectPR        SubjectKind = "pr"
	SubjectCI        SubjectKind = "ci"
	SubjectCheckout  SubjectKind = "checkout"
	SubjectBuild     SubjectKind = "build"
	SubjectExternal  SubjectKind = "external_resource"
	SubjectBenchmark SubjectKind = "benchmark"
)

type SubjectDimension string

const (
	SubjectHost              SubjectDimension = "host"
	SubjectRepository        SubjectDimension = "repository"
	SubjectNumber            SubjectDimension = "number"
	SubjectBase              SubjectDimension = "base"
	SubjectHead              SubjectDimension = "head"
	SubjectSnapshotTime      SubjectDimension = "snapshot_time"
	SubjectIssuer            SubjectDimension = "issuer"
	SubjectWorkflow          SubjectDimension = "workflow"
	SubjectRun               SubjectDimension = "run"
	SubjectAttempt           SubjectDimension = "attempt"
	SubjectJob               SubjectDimension = "job"
	SubjectActualCheckout    SubjectDimension = "actual_checkout"
	SubjectReport            SubjectDimension = "report"
	SubjectAssociatedHead    SubjectDimension = "associated_head"
	SubjectWorktree          SubjectDimension = "worktree"
	SubjectSelectedVersion   SubjectDimension = "selected_version"
	SubjectIndexState        SubjectDimension = "index_state"
	SubjectTrackedState      SubjectDimension = "tracked_state"
	SubjectRelevantUntracked SubjectDimension = "relevant_untracked_state"
	SubjectCoverage          SubjectDimension = "coverage"
	SubjectBuildID           SubjectDimension = "build_id"
	SubjectContentID         SubjectDimension = "content_id"
	SubjectInputs            SubjectDimension = "inputs"
	SubjectEnvironment       SubjectDimension = "environment"
	SubjectServingTarget     SubjectDimension = "serving_target"
	SubjectTenant            SubjectDimension = "tenant"
	SubjectResource          SubjectDimension = "resource"
	SubjectVersion           SubjectDimension = "version"
	SubjectPrincipal         SubjectDimension = "principal"
	SubjectOperation         SubjectDimension = "operation"
	SubjectArtifact          SubjectDimension = "artifact"
	SubjectTaskDefinition    SubjectDimension = "task_definition"
	SubjectMetric            SubjectDimension = "metric"
	SubjectUnits             SubjectDimension = "units"
	SubjectSampleSet         SubjectDimension = "sample_set"
	SubjectWorkload          SubjectDimension = "workload"
	SubjectMethod            SubjectDimension = "method"
)

type ObservedValue struct {
	Value    string
	Observed bool
}

// Subject binds a claim to the product or resource version being compared.
// RepositoryRevision is separate because a test-only commit can change it
// without changing the product under test.
type Subject struct {
	Kind               SubjectKind
	Values             map[SubjectDimension]ObservedValue
	RepositoryRevision ObservedValue
	CoverageComplete   bool
	StableDuringRun    bool
}

type SubjectComparison struct {
	Product            ComparisonState
	RepositoryRevision ComparisonState
	Dimensions         map[SubjectDimension]ComparisonState
}

var subjectRequired = map[SubjectKind][]SubjectDimension{
	SubjectPR: {SubjectHost, SubjectRepository, SubjectNumber, SubjectBase, SubjectHead, SubjectSnapshotTime},
	SubjectCI: {SubjectIssuer, SubjectRepository, SubjectWorkflow, SubjectRun, SubjectAttempt, SubjectJob, SubjectReport},
	SubjectCheckout: {SubjectWorktree, SubjectRepository, SubjectSelectedVersion, SubjectHead,
		SubjectIndexState, SubjectTrackedState, SubjectRelevantUntracked, SubjectCoverage},
	SubjectBuild:    {SubjectBuildID, SubjectContentID, SubjectInputs, SubjectEnvironment, SubjectServingTarget},
	SubjectExternal: {SubjectTenant, SubjectResource, SubjectVersion, SubjectPrincipal, SubjectOperation},
	SubjectBenchmark: {SubjectArtifact, SubjectTaskDefinition, SubjectMetric, SubjectUnits, SubjectSampleSet,
		SubjectEnvironment, SubjectWorkload, SubjectMethod},
}

func compareObserved(a, b ObservedValue) ComparisonState {
	if !a.Observed || !b.Observed {
		return ComparisonUnknown
	}
	if a.Value == b.Value {
		return ComparisonSame
	}
	return ComparisonDifferent
}

// CompareSubject compares only dimensions declared for the subject kind and
// the optional checkout of a hosted job. Values are
// treated as data; the function never resolves locators or consults the host.
func CompareSubject(a, b Subject) SubjectComparison {
	result := SubjectComparison{
		Product: ComparisonUnknown, RepositoryRevision: compareObserved(a.RepositoryRevision, b.RepositoryRevision),
		Dimensions: make(map[SubjectDimension]ComparisonState),
	}
	if len(subjectRequired[a.Kind]) == 0 || len(subjectRequired[b.Kind]) == 0 {
		return result
	}
	if a.Kind != b.Kind {
		result.Product = ComparisonDifferent
		return result
	}
	knownDifference := false
	allRequiredSame := true
	for _, dimension := range subjectRequired[a.Kind] {
		state := compareObserved(a.Values[dimension], b.Values[dimension])
		result.Dimensions[dimension] = state
		switch state {
		case ComparisonDifferent:
			knownDifference = true
		case ComparisonUnknown:
			allRequiredSame = false
		}
	}

	// CI may be associated with a head without proving which bytes a job used.
	// Retain this distinction as an optional, explicitly unknown dimension.
	if a.Kind == SubjectCI {
		state := compareObserved(a.Values[SubjectActualCheckout], b.Values[SubjectActualCheckout])
		result.Dimensions[SubjectActualCheckout] = state
		if state == ComparisonDifferent {
			knownDifference = true
		}
	}

	if knownDifference {
		result.Product = ComparisonDifferent
		return result
	}
	if a.Kind == SubjectCheckout && (!a.StableDuringRun || !b.StableDuringRun) {
		result.Dimensions[SubjectCoverage] = ComparisonUnknown
		return result
	}
	if !allRequiredSame || !a.CoverageComplete || !b.CoverageComplete {
		return result
	}
	result.Product = ComparisonSame
	return result
}

// RequiredSubjectDimensions returns a stable copy of the minimum projection.
func RequiredSubjectDimensions(kind SubjectKind) []SubjectDimension {
	values := append([]SubjectDimension(nil), subjectRequired[kind]...)
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	return values
}
