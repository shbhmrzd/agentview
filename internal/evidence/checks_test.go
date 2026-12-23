package evidence

import "testing"

func TestE06NamedCheckExecutionRequiresFreshReport(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   CheckExecutionInput
		want AssessmentState
	}{
		{"fresh pass", CheckExecutionInput{Name: "named-test", Required: true, ReportPresent: true, Status: CheckPassed, SubjectMatch: ComparisonSame}, AssessmentSupported},
		{"fresh failure still executed", CheckExecutionInput{Name: "named-test", Required: true, ReportPresent: true, Status: CheckFailed, SubjectMatch: ComparisonSame}, AssessmentSupported},
		{"explicit skip", CheckExecutionInput{Name: "named-test", Required: true, ReportPresent: true, Status: CheckSkipped, SubjectMatch: ComparisonSame}, AssessmentContradicted},
		{"cached result", CheckExecutionInput{Name: "named-test", Required: true, ReportPresent: true, Status: CheckCached, SubjectMatch: ComparisonSame}, AssessmentContradicted},
		{"missing named report", CheckExecutionInput{Name: "named-test", Required: true, Status: CheckPassed, SubjectMatch: ComparisonSame}, AssessmentUnknown},
		{"stale pass", CheckExecutionInput{Name: "named-test", Required: true, ReportPresent: true, Status: CheckPassed, SubjectMatch: ComparisonDifferent}, AssessmentUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := AssessCheckExecution(tc.in)
			if got.State != tc.want {
				t.Fatalf("check assessment = %#v; want %s", got, tc.want)
			}
		})
	}
}

func TestE06EmptyOrUnknownSuiteDoesNotPass(t *testing.T) {
	empty := AssessSuite(SuiteInput{Selected: []string{}, InventoryKnown: true, InventoryComplete: true, ReportPresent: true})
	if empty.State != AssessmentUnknown {
		t.Fatalf("empty suite = %#v; must not pass vacuously", empty)
	}
	unknown := AssessSuite(SuiteInput{Selected: []string{"case-a"}, InventoryKnown: false, ReportPresent: true})
	if unknown.State != AssessmentUnknown {
		t.Fatalf("unknown inventory = %#v", unknown)
	}
	missing := AssessSuite(SuiteInput{Selected: []string{"case-a"}, InventoryKnown: true, InventoryComplete: true, ReportPresent: false})
	if missing.State != AssessmentUnknown {
		t.Fatalf("missing report = %#v", missing)
	}
	partial := AssessSuite(SuiteInput{Selected: []string{"case-a"}, Required: []string{"case-a", "case-b"},
		InventoryKnown: true, InventoryComplete: true, ReportPresent: true, Passed: []string{"case-a"}})
	if partial.State != AssessmentContradicted {
		t.Fatalf("known required omission = %#v", partial)
	}
}
