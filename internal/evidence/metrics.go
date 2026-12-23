package evidence

import (
	"sort"
)

type MetricKind string

const MetricWarmP95 MetricKind = "warm_p95"

type MetricOperator string

const (
	MetricLessThan    MetricOperator = "<"
	MetricLessOrEqual MetricOperator = "<="
)

type MetricRequirement struct {
	Metric      MetricKind
	Bound       int64
	Operator    MetricOperator
	Unit        string
	SampleCount int
	Population  string
	Procedure   string
}

type MetricMeasurement struct {
	Values      []int64
	Unit        string
	SampleCount int
	Procedure   string
	Population  string
	Environment string
	Workload    string
}

type MetricAssessmentInput struct {
	Requirement         MetricRequirement
	Measurement         MetricMeasurement
	ExpectedEnvironment string
	ExpectedWorkload    string
}

type MetricAssessment struct {
	State   AssessmentState
	Value   *int64
	Reasons []AssessmentReason
}

func AssessMetric(input MetricAssessmentInput) MetricAssessment {
	result := MetricAssessment{State: AssessmentUnknown}
	requirement, measurement := input.Requirement, input.Measurement
	if requirement.Metric != MetricWarmP95 || requirement.Unit == "" || measurement.Unit != requirement.Unit ||
		measurement.SampleCount != requirement.SampleCount || len(measurement.Values) != requirement.SampleCount ||
		requirement.SampleCount < 1 || requirement.Procedure != "nearest_rank_p95" || measurement.Procedure != requirement.Procedure ||
		requirement.Population != "warm" || measurement.Population != requirement.Population || measurement.Environment == "" || measurement.Workload == "" ||
		(input.ExpectedEnvironment != "" && input.ExpectedEnvironment != measurement.Environment) ||
		(input.ExpectedWorkload != "" && input.ExpectedWorkload != measurement.Workload) {
		result.Reasons = []AssessmentReason{ReasonCoverageMissing}
		return result
	}
	values := append([]int64(nil), measurement.Values...)
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	rank := len(values) - len(values)/20
	if rank < 1 || rank > len(values) {
		result.Reasons = []AssessmentReason{ReasonCoverageMissing}
		return result
	}
	value := values[rank-1]
	result.Value = &value
	switch requirement.Operator {
	case MetricLessThan:
		if value < requirement.Bound {
			result.State = AssessmentSupported
		} else {
			result.State = AssessmentContradicted
		}
	case MetricLessOrEqual:
		if value <= requirement.Bound {
			result.State = AssessmentSupported
		} else {
			result.State = AssessmentContradicted
		}
	default:
		result.Value = nil
		result.Reasons = []AssessmentReason{ReasonAmbiguousClaim}
	}
	return result
}
