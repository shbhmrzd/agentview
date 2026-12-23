package investigation

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func reviewInputs() (Plan, []byte, Receipt, []byte) {
	q := []byte("private statement\n")
	csv := []byte("private-metric,other\r\n9007199254740993,private-row\r\n")
	ds := []Dataset{{Name: "private-a", Snapshot: "v3"}, {Name: "private-b", Snapshot: "v2"}}
	p := Plan{Version: 1, Source: "private-engine", Principal: "private-user", QuerySHA256: Digest(q), Datasets: ds, Window: Window{Start: "2026-02-01T00:00:00Z", End: "2026-02-02T00:00:00Z"}, Metric: "private-metric", Claim: "9007199254740993.00", Unit: "count"}
	yes := true
	r := Receipt{Version: 1, Source: p.Source, Principal: p.Principal, RunID: "private-run", Status: "succeeded", Complete: &yes, StartedAt: p.Window.End, FinishedAt: "2026-02-02T00:00:07Z", Datasets: []Dataset{ds[1], ds[0]}, Window: Window{Start: "2026-02-01T01:00:00+01:00", End: p.Window.End}, QuerySHA256: p.QuerySHA256, ResultSHA256: Digest(csv), Unit: p.Unit}
	return p, q, r, csv
}

func TestReviewExactMetricAndPrivacy(t *testing.T) {
	p, q, r, csv := reviewInputs()
	report, err := Review(p, q, &r, csv, false)
	if err != nil || report.Verdict != "consistent" || len(report.Issues) > 0 || report.Provenance != "supplied_unverified" {
		t.Fatal(report, err)
	}
	data, _ := json.Marshal(report)
	for _, v := range []string{"private", "9007", p.QuerySHA256, r.ResultSHA256, "2026"} {
		if strings.Contains(string(data), v) {
			t.Fatal("private field in summary")
		}
	}
	p.Claim = "9007199254740992.99999999"
	report, err = Review(p, q, &r, csv, true)
	if err != nil || report.Verdict != "contradicted" || report.Details.Observed != "9007199254740993" {
		t.Fatal(report, err)
	}
	data, _ = json.Marshal(report)
	if strings.Contains(string(data), "private-row") || strings.Contains(string(data), "private statement") {
		t.Fatal("raw content in details")
	}
}

func TestReviewGapsPrecedeNumericConclusion(t *testing.T) {
	for issue, change := range map[string]func(*Receipt){
		"missing_principal":      func(r *Receipt) { r.Principal = "" },
		"principal_mismatch":     func(r *Receipt) { r.Principal = "other" },
		"source_mismatch":        func(r *Receipt) { r.Source = "other" },
		"missing_window":         func(r *Receipt) { r.Window = Window{} },
		"window_mismatch":        func(r *Receipt) { r.Window.Start = "2026-02-01T01:00:01+01:00" },
		"missing_datasets":       func(r *Receipt) { r.Datasets = nil },
		"dataset_set_mismatch":   func(r *Receipt) { r.Datasets[1].Name = "other" },
		"missing_snapshot":       func(r *Receipt) { r.Datasets[0].Snapshot = "" },
		"snapshot_mismatch":      func(r *Receipt) { r.Datasets[0].Snapshot = "v0" },
		"unit_mismatch":          func(r *Receipt) { r.Unit = "bytes" },
		"missing_unit":           func(r *Receipt) { r.Unit = "" },
		"run_query_mismatch":     func(r *Receipt) { r.QuerySHA256 = Digest([]byte("private statement")) },
		"missing_run_query":      func(r *Receipt) { r.QuerySHA256 = "" },
		"missing_result_digest":  func(r *Receipt) { r.ResultSHA256 = "" },
		"result_digest_mismatch": func(r *Receipt) { r.ResultSHA256 = Digest([]byte("other")) },
		"incomplete_export":      func(r *Receipt) { *r.Complete = false },
		"unknown_completeness":   func(r *Receipt) { r.Complete = nil },
		"missing_finish":         func(r *Receipt) { r.FinishedAt = "" },
		"run_not_succeeded":      func(r *Receipt) { r.Status = "failed" },
		"window_open_at_start":   func(r *Receipt) { r.StartedAt = "2026-02-01T23:59:59Z" },
	} {
		t.Run(issue, func(t *testing.T) {
			p, q, r, csv := reviewInputs()
			change(&r)
			for _, claim := range []string{p.Claim, "7"} {
				p.Claim = claim
				a, err := Review(p, q, &r, csv, false)
				if err != nil || a.Verdict != "insufficient_evidence" || !slices.Contains(a.Issues, issue) {
					t.Fatal(a, err)
				}
			}
		})
	}
}

func TestReviewUnusableArtifacts(t *testing.T) {
	p, q, r, _ := reviewInputs()
	got, err := Review(p, append(q, ' '), nil, nil, false)
	if err != nil || got.Verdict != "insufficient_evidence" || !slices.Equal(got.Issues, []string{"plan_query_mismatch", "missing_receipt", "result_missing"}) {
		t.Fatal(got, err)
	}
	for _, s := range []string{"private-metric\n", "other\n1\n", "private-metric\n1\n2\n", "private-metric\nNA\n"} {
		r.ResultSHA256 = Digest([]byte(s))
		got, err = Review(p, q, &r, []byte(s), false)
		if err != nil || got.Verdict != "insufficient_evidence" || len(got.Issues) != 1 {
			t.Fatal(got, err)
		}
	}
}
