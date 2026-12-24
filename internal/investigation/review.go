package investigation

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math/big"
	"time"

	"github.com/shbhmrzd/agentview/internal/queryresult"
)

// Report describes consistency among supplied artifacts, never authenticity,
// execution by a particular agent or the correctness of the query itself.
type Report struct {
	Version          int      `json:"version"`
	Verdict          string   `json:"verdict"`
	Provenance       string   `json:"provenance"`
	Issues           []string `json:"issues"`
	RunStatus        string   `json:"run_status"`
	ResultStatus     string   `json:"result_status"`
	Rows             int      `json:"rows"`
	ExpectedDatasets int      `json:"expected_datasets"`
	Details          *Details `json:"details,omitempty"`
}

type Details struct {
	Plan         Plan     `json:"plan"`
	Receipt      *Receipt `json:"receipt,omitempty"`
	QuerySHA256  string   `json:"query_sha256"`
	ResultSHA256 string   `json:"result_sha256,omitempty"`
	Observed     string   `json:"observed,omitempty"`
}

// Digest binds exact bytes, including whitespace, parameters in the statement,
// and line endings. Neither query parsing nor execution is needed.
func Digest(data []byte) string {
	d := sha256.Sum256(data)
	return hex.EncodeToString(d[:])
}

// Review compares a parsed plan and optional parsed run record with the
// statement and optional CSV export. A nil export means no file was supplied.
func Review(p Plan, query []byte, run *Receipt, csv []byte, reveal bool) (Report, error) {
	if len(query) == 0 || len(query) > 1<<20 {
		return Report{}, errors.New("expected a nonempty query up to 1 MiB")
	}
	r := Report{Version: 1, Verdict: "insufficient_evidence", Provenance: "supplied_unverified", Issues: []string{}, RunStatus: "missing", ResultStatus: "missing", ExpectedDatasets: len(p.Datasets)}
	queryHash := Digest(query)
	if p.QuerySHA256 != queryHash {
		r.issue("plan_query_mismatch")
	}
	var sample queryresult.Sample
	if csv != nil {
		var err error
		sample, err = queryresult.Inspect(csv, p.Metric)
		if err != nil {
			return Report{}, err
		}
		r.ResultStatus = sample.Status
		r.Rows = sample.Rows
	}
	if reveal {
		r.Details = &Details{Plan: p, Receipt: run, QuerySHA256: queryHash, ResultSHA256: sample.SHA256, Observed: sample.Value}
	}
	if run == nil {
		r.issue("missing_receipt")
	} else {
		r.RunStatus = run.Status
		r.compareRun(p, *run, queryHash, sample.SHA256)
	}
	if r.ResultStatus != "observed" {
		r.issue("result_" + r.ResultStatus)
	}
	if len(r.Issues) > 0 {
		return r, nil
	}
	// Parsing decimals as exact rationals keeps large counts and tiny changes
	// distinct, while accepting equivalent spellings such as 2 and 2.00.
	if !ValidDecimal(p.Claim) || !ValidDecimal(sample.Value) {
		return Report{}, errors.New("invalid numeric claim or observation")
	}
	expected, _ := new(big.Rat).SetString(p.Claim)
	observed, _ := new(big.Rat).SetString(sample.Value)
	if expected.Cmp(observed) == 0 {
		r.Verdict = "consistent"
	} else {
		r.Verdict = "contradicted"
	}
	return r, nil
}
func (r *Report) issue(code string) { r.Issues = append(r.Issues, code) }

func (r *Report) compareRun(p Plan, run Receipt, queryHash, resultHash string) {
	if run.Status != "succeeded" {
		r.issue("run_not_succeeded")
	}
	if run.FinishedAt == "" {
		r.issue("missing_finish")
	}
	if run.Complete == nil {
		r.issue("unknown_completeness")
	} else if !*run.Complete {
		r.issue("incomplete_export")
	}
	if p.Source != "" && p.Source != run.Source {
		r.issue("source_mismatch")
	}
	if run.Principal == "" {
		r.issue("missing_principal")
	} else if p.Principal != "" && p.Principal != run.Principal {
		r.issue("principal_mismatch")
	}
	if run.QuerySHA256 == "" {
		r.issue("missing_run_query")
	} else if run.QuerySHA256 != queryHash {
		r.issue("run_query_mismatch")
	}
	if run.ResultSHA256 == "" {
		r.issue("missing_result_digest")
	} else if resultHash != "" && run.ResultSHA256 != resultHash {
		r.issue("result_digest_mismatch")
	}
	if run.Unit == "" {
		r.issue("missing_unit")
	} else if run.Unit != p.Unit {
		r.issue("unit_mismatch")
	}
	r.compareDatasets(p.Datasets, run.Datasets)
	if run.Window.Start == "" {
		r.issue("missing_window")
		return
	}
	// The query's coverage interval and the engine's execution timestamps are
	// independent. Offsets representing the same instants are equivalent.
	start, _ := parseTimestamp(run.Window.Start)
	end, _ := parseTimestamp(run.Window.End)
	expectedStart, _ := parseTimestamp(p.Window.Start)
	expectedEnd, _ := parseTimestamp(p.Window.End)
	if !start.Equal(expectedStart) || !end.Equal(expectedEnd) {
		r.issue("window_mismatch")
	}
	started, _ := time.Parse(time.RFC3339Nano, run.StartedAt)
	if started.Before(end) {
		r.issue("window_open_at_start")
	}
}

func (r *Report) compareDatasets(plan, run []Dataset) {
	if len(run) == 0 {
		r.issue("missing_datasets")
		return
	}
	snapshots := make(map[string]string, len(run))
	for _, d := range run {
		snapshots[d.Name] = d.Snapshot
	}
	changed := len(plan) != len(run)
	missing, stale := false, false
	for _, d := range plan {
		s, ok := snapshots[d.Name]
		switch {
		case !ok:
			changed = true
		case s == "":
			missing = true
		case d.Snapshot != s:
			stale = true
		}
	}
	if changed {
		r.issue("dataset_set_mismatch")
	}
	if missing {
		r.issue("missing_snapshot")
	}
	if stale {
		r.issue("snapshot_mismatch")
	}
}
