package policy

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestContractEvidence(t *testing.T) {
	files := map[string][]byte{"Makefile": []byte("test")}
	base := Compare(files, files, nil, false)
	plan := []byte(`{"version":1,"task_id":"secret","baseline_sha256":"` + base.Baseline.Digest + `","required_checks":["private"],"minimum_coverage":80}`)
	tmp := base
	e, err := tmp.Correlate(plan, nil, "", false)
	if err != nil || e.Linked || !slices.Contains(tmp.Issues, "receipt_missing") {
		t.Fatal(e, err)
	}
	run := `{"version":1,"task_id":"secret","revision":"reviewed","contract_sha256":"` + e.Contract + `","policy_sha256":"` + base.Candidate.Digest + `","required_checks":["private"],"results":{"private":"passed"},"coverage":80}`
	for _, tc := range []struct {
		before, after, issue string
		linked               bool
	}{
		{"", "", "", true},
		{"reviewed", "previous", "revision_mismatch", false},
		{"secret", "other", "task_mismatch", false},
		{e.Contract, strings.Repeat("1", 64), "contract_mismatch", false},
		{base.Candidate.Digest, strings.Repeat("2", 64), "policy_mismatch", false},
		{`["private"]`, `[]`, "requirement_removed", true},
		{`["private"]`, `["private","more"]`, "check_missing", true},
		{"passed", "failed", "check_failed", true},
		{"passed", "skipped", "check_skipped", true},
		{"passed", "pending", "check_pending", true},
		{`"coverage":80`, `"coverage":79.99`, "coverage_below_minimum", true},
		{`,"coverage":80`, "", "coverage_missing", true},
	} {
		r := base
		x, err := r.Correlate(plan, []byte(strings.Replace(run, tc.before, tc.after, 1)), "reviewed", false)
		if err != nil || x.Linked != tc.linked || !x.Linked && x.Passed != 0 || (tc.issue == "") != (r.Verdict == "no_findings") || tc.issue != "" && !slices.Contains(r.Issues, tc.issue) {
			t.Fatalf("%s: %+v %+v %v", tc.issue, r, x, err)
		}
		body, _ := json.Marshal(x)
		if strings.Contains(string(body), "private") || strings.Contains(string(body), "secret") {
			t.Fatal("private labels leaked")
		}
	}
	for _, bad := range []string{`null`, `{}`, strings.Replace(run, "passed", "green", 1), strings.Replace(run, "revision", "Revision", 1), strings.Replace(run, "80}", "null}", 1), strings.Replace(run, `["private"]`, `["private","private"]`, 1)} {
		r := base
		if _, err := r.Correlate(plan, []byte(bad), "reviewed", false); err == nil {
			t.Fatal("invalid receipt accepted")
		}
	}
	r := Compare(files, map[string][]byte{"Makefile": []byte("log")}, nil, false)
	x, err := r.Correlate(plan, []byte(strings.Replace(run, base.Candidate.Digest, r.Candidate.Digest, 1)), "reviewed", true)
	if err != nil || !x.Linked || x.Passed != 1 || r.Verdict != "review_required" {
		t.Fatal("green cleared file changes")
	}
	r = Compare(map[string][]byte{"Makefile": []byte("other")}, files, nil, false)
	x, err = r.Correlate(plan, []byte(run), "reviewed", true)
	if err != nil || x.Linked || x.Passed != 0 || !slices.Contains(r.Issues, "baseline_mismatch") {
		t.Fatal("untrusted baseline")
	}
}
