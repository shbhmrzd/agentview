package evidence

import "testing"

func TestE06WarmP95NearestRankBoundary(t *testing.T) {
	values := []int64{100, 200, 300, 400, 500, 600, 700, 800, 900, 1000, 1100, 1200, 1300, 1400, 1500, 1600, 1700, 1800, 3000, 9000}
	in := MetricAssessmentInput{Requirement: MetricRequirement{Metric: MetricWarmP95, Bound: 3000, Operator: MetricLessThan,
		Unit: "ms", SampleCount: 20, Population: "warm", Procedure: "nearest_rank_p95"}, Measurement: MetricMeasurement{Values: values,
		Unit: "ms", SampleCount: 20, Procedure: "nearest_rank_p95", Population: "warm", Environment: "env-a", Workload: "case-set-a"},
		ExpectedEnvironment: "env-a", ExpectedWorkload: "case-set-a"}
	got := AssessMetric(in)
	if got.State != AssessmentContradicted || got.Value == nil || *got.Value != 3000 {
		t.Fatalf("strict p95 boundary = %#v; want miss at 3000ms (19th of 20)", got)
	}
	in.Measurement.Values[18] = 2990
	got = AssessMetric(in)
	if got.State != AssessmentSupported || got.Value == nil || *got.Value != 2990 {
		t.Fatalf("p95 below strict bound = %#v; want supported", got)
	}
}

func TestE06MetricMissingAndMismatchedInputsStayUnknown(t *testing.T) {
	base := MetricAssessmentInput{Requirement: MetricRequirement{Metric: MetricWarmP95, Bound: 3000, Operator: MetricLessThan,
		Unit: "ms", SampleCount: 20, Population: "warm", Procedure: "nearest_rank_p95"}, Measurement: MetricMeasurement{Values: []int64{1, 2, 3},
		Unit: "ms", SampleCount: 20, Procedure: "nearest_rank_p95", Population: "warm", Environment: "env-a", Workload: "load-a"},
		ExpectedEnvironment: "env-a", ExpectedWorkload: "load-a"}
	if got := AssessMetric(base); got.State != AssessmentUnknown || got.Value != nil {
		t.Fatalf("insufficient samples = %#v", got)
	}
	base.Measurement.Values = make([]int64, 20)
	base.Measurement.Unit = "seconds"
	if got := AssessMetric(base); got.State != AssessmentUnknown {
		t.Fatalf("wrong unit = %#v", got)
	}
	base.Measurement.Unit = "ms"
	base.Measurement.Workload = "different"
	if got := AssessMetric(base); got.State != AssessmentUnknown {
		t.Fatalf("different workload = %#v", got)
	}
}
