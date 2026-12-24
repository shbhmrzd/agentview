package collection

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/shbhmrzd/agentview/internal/investigation"
)

type archive struct {
	receipt, result []byte
	calls           []string
	fail            string
}

func (a *archive) get(kind string, data []byte) ([]byte, error) {
	a.calls = append(a.calls, kind)
	if a.fail == kind {
		return nil, errors.New("private service details")
	}
	return data, nil
}
func (a *archive) Receipt(context.Context, Source) ([]byte, error) {
	return a.get("receipt", a.receipt)
}
func (a *archive) Result(context.Context, Source) ([]byte, error) { return a.get("result", a.result) }

func example(t *testing.T) (Source, investigation.Plan, []byte, *archive) {
	t.Helper()
	read := func(name string) []byte {
		b, err := os.ReadFile("../../examples/investigation/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	p, err := investigation.ParsePlan(read("plan.json"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSource("https://example.invalid/runs", "demo-17")
	if err != nil {
		t.Fatal(err)
	}
	return s, p, read("query.sql"), &archive{receipt: read("receipt.json"), result: read("result.csv")}
}

func TestCollectionProvenance(t *testing.T) {
	for _, reveal := range []bool{true, false} {
		s, p, q, a := example(t)
		v, err := collect(context.Background(), a, s, p, q, reveal)
		if err != nil || v.Verdict != "consistent" || v.Provenance != "collected_https" || !v.Collection.ResultFetched || v.Receipt.RunID != s.RunID() || !slices.Equal(a.calls, []string{"receipt", "result"}) {
			t.Fatal(v, err)
		}
		if _, err := time.Parse(time.RFC3339Nano, v.Collection.CollectedAt); err != nil {
			t.Fatal(err)
		}
		if reveal && v.Collection.ReceiptSHA256 != investigation.Digest(a.receipt) {
			t.Fatal("receipt fingerprint")
		}
		data, _ := json.Marshal(v)
		if bytes.Contains(data, q) || bytes.Contains(data, []byte("example.invalid")) {
			t.Fatal("unexpected raw content")
		}
		if !reveal {
			for _, value := range []string{p.Source, p.Principal, s.RunID(), p.Metric, p.QuerySHA256, investigation.Digest(a.receipt)} {
				if bytes.Contains(data, []byte(value)) {
					t.Error("private report field")
				}
			}
		}
		p.Claim = "9"
		v, err = collect(context.Background(), a, s, p, q, reveal)
		if err != nil || v.Verdict != "contradicted" {
			t.Fatal(v, err)
		}
		a.result = []byte("rejected\n9\n")
		v, err = collect(context.Background(), a, s, p, q, reveal)
		if err != nil || v.Verdict != "insufficient_evidence" || !slices.Contains(v.Issues, "result_digest_mismatch") {
			t.Fatal(v, err)
		}
	}
}

func TestCollectionStopsBeforeExport(t *testing.T) {
	for _, tc := range []struct{ from, to, issue string }{
		{"example-engine", "different", "source_mismatch"},
		{"read-only-analyst", "other", "principal_mismatch"},
		{"succeeded", "failed", "run_not_succeeded"},
		{"true", "false", "incomplete_export"},
		{"snapshot-20260402", "stale", "snapshot_mismatch"},
		{"2026-04-01T00", "2026-04-01T23", "window_mismatch"},
		{"3b148a28", "00000000", "run_query_mismatch"},
	} {
		s, p, q, a := example(t)
		a.receipt = bytes.Replace(a.receipt, []byte(tc.from), []byte(tc.to), 1)
		v, err := collect(context.Background(), a, s, p, q, false)
		if err != nil || v.Verdict != "insufficient_evidence" || !slices.Contains(v.Issues, tc.issue) || v.Collection.ResultFetched || !slices.Equal(a.calls, []string{"receipt"}) {
			t.Errorf("%s: %+v %v %v", tc.issue, v, err, a.calls)
		}
	}
}

func TestCollectionErrorsNeverYieldVerdicts(t *testing.T) {
	for _, tc := range []string{"principal", "source", "query", "cancel", "receipt", "result", "invalid", "wrong run", "bad csv"} {
		s, p, q, a := example(t)
		ctx, cancel := context.WithCancel(context.Background())
		expected := 0
		switch tc {
		case "principal":
			p.Principal = ""
		case "source":
			p.Source = ""
		case "query":
			q = []byte("different")
		case "cancel":
			cancel()
		case "receipt":
			a.fail = tc
			expected = 1
		case "result":
			a.fail = tc
			expected = 2
		case "invalid":
			a.receipt = []byte("private service details")
			expected = 1
		case "wrong run":
			s, _ = NewSource("https://example.invalid", "other")
			expected = 1
		case "bad csv":
			a.result = []byte("a,a\n1,2\n")
			expected = 2
		}
		v, err := collect(ctx, a, s, p, q, false)
		cancel()
		if err == nil || v.Verdict != "" || len(a.calls) != expected || bytes.Contains([]byte(err.Error()), []byte("private")) {
			t.Errorf("%s: %+v %v %v", tc, v, err, a.calls)
		}
	}
}
