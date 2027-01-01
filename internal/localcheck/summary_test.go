package localcheck

import "testing"

func TestSummaryRequiresOneConsistentFinalReport(t *testing.T) {
	const start = "Running 172 tests using 1 worker\n"
	const end = "  172 passed (2.4m)\n"
	for _, tc := range []struct {
		scope Scope
		text  string
		want  Summary
	}{
		{Browser, start + "  ✓ 1 example\n" + end, Summary{Passed: 172}},
		{Browser, "Running 1 test using 1 worker\r\n  1 passed (400ms)\r\n", Summary{Passed: 1}},
		{Browser, start + end + end, Summary{}},
		{Browser, start + start + end, Summary{}},
		{Browser, start + "171 passed (2m)", Summary{}},
		{Browser, start + "1 failed\n" + end, Summary{}},
		{Browser, start + "1 skipped\n" + end, Summary{}},
		{Browser, start + "1 flaky\n" + end, Summary{}},
		{Browser, start + end + "more output", Summary{}},
		{Browser, "No tests found\n" + start + end, Summary{}},
		{Browser, "Running 0 tests using 1 worker\n0 passed (1s)", Summary{}},
		{Browser, ciMarker, Summary{}},
		{CI, start + end, Summary{}},
		{CI, "Running tests\n" + ciMarker + "\n", Summary{CICompleted: true}},
		{CI, "FAIL\n" + ciMarker, Summary{}},
		{CI, ciMarker + "\n" + ciMarker, Summary{}},
		{CI, "CI passed.", Summary{}},
	} {
		if got := summarize(tc.scope, tc.text, ""); got != tc.want {
			t.Errorf("%s %q: %+v, want %+v", tc.scope, tc.text, got, tc.want)
		}
	}
}
