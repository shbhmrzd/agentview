package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runVerifyCase(t *testing.T, want int, args ...string) string {
	t.Helper()
	var out, stderr bytes.Buffer
	if got := run(context.Background(), append([]string{"verify"}, args...), &out, &stderr); got != want {
		t.Fatalf("%v: exit %d, want %d: %s %s", args, got, want, stderr.String(), out.String())
	}
	if want != 0 {
		if out.Len() != 0 {
			t.Fatalf("partial report on failure: %s", out.String())
		}
		return stderr.String()
	}
	return out.String()
}

func TestVerifyWithRelated(t *testing.T) {
	const base = "../../tests/browser/fixtures/timeline/"
	args := []string{"--agent", "codex", "--include-content", "--file", base + "rollout-cart.jsonl", "--related", base + "rollout-tests.jsonl", "--related", "codex:" + base + "rollout-pricing.jsonl", "--related", "claude:../../testdata/verify/claude_basis_cached.jsonl"}
	raw := runVerifyCase(t, 0, append(args, "--json")...)
	var report verifySummary
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.FollowUps) < 2 || len(report.Related) != 3 || len(report.Delegations) != 2 || report.Delegations[0].Status != "returned" || report.Delegations[0].Child != 2 || report.Delegations[1].Status != "acknowledged" || report.Delegations[1].Child != 1 || report.Related[2].Relationship != "unlinked" {
		t.Fatalf("incorrect returns: %s", raw)
	}
	if len(report.Parent.Checks) != 1 || report.Parent.Checks[0].Outcome != "pass" || !report.Parent.Checks[0].Narrow || len(report.Related[0].Checks) != 1 || report.Related[0].Checks[0].Outcome != "fail" {
		t.Fatalf("child and parent results mixed: %s", raw)
	}
	text := runVerifyCase(t, 0, args...)
	for _, secret := range []string{"/demo", "TestFreeDelivery", "rollout-cart", "400 cent", "--run", "./cart", "FINAL_ANSWER"} {
		if strings.Contains(raw+text, secret) {
			t.Fatalf("private value %q leaked", secret)
		}
	}
	for _, marker := range []string{"returned", "acknowledged", "unlinked", "narrow scope", "go test"} {
		if !strings.Contains(text, marker) {
			t.Fatalf("missing %s: %s", marker, text)
		}
	}
}

func TestVerifyRelatedBoundaries(t *testing.T) {
	args := []string{"--agent", "codex", "--file", verifyFixture, "--include-content"}
	for _, value := range []string{"claude:", "other:source.jsonl"} {
		runVerifyCase(t, 2, append(args, "--related", value)...)
	}
	for _, value := range []string{verifyFixture, "does-not-exist.jsonl"} {
		runVerifyCase(t, 1, append(args, "--related", value)...)
	}
	for i := 0; i <= maxVerifyRelated; i++ {
		args = append(args, "--related", "absent")
	}
	runVerifyCase(t, 2, args...)
}

func TestVerifySummarySuppressesPrivateInput(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "secret-path.jsonl")
	data, err := os.ReadFile(verifyFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--agent", "codex", "--include-content", "--summary", "--file", path}
	for _, s := range []string{runVerifyCase(t, 0, args...), runVerifyCase(t, 0, append(args, "--json")...)} {
		if strings.Contains(s, dir) || strings.Contains(s, "/demo") || strings.Contains(s, "./...") || strings.Contains(s, "secret-path") {
			t.Errorf("private output: %s", s)
		}
	}
}

func TestVerifySummaryPreservesMultiLanguageTools(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rollout-py.jsonl")
	content := strings.Join([]string{
		`{"timestamp":"2026-12-31T10:00:00Z","type":"session_meta","payload":{"id":"py-1","cwd":"/demo"}}`,
		`{"timestamp":"2026-12-31T10:00:01Z","type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"c1","arguments":"{\"cmd\":\"pytest\"}"}}`,
		`{"timestamp":"2026-12-31T10:00:02Z","type":"response_item","payload":{"type":"function_call_output","call_id":"c1","output":"{\"exit_code\":0,\"output\":\"=== 4 passed in 0.08s ===\"}"}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	raw := runVerifyCase(t, 0, "--agent", "codex", "--include-content", "--summary", "--json", "--file", path)
	var report verifySummary
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Parent.Checks) != 1 || report.Parent.Checks[0].Tool != "pytest" || report.Parent.Checks[0].Outcome != "pass" {
		t.Fatalf("expected pytest pass in summary (not unclassified), got: %s", raw)
	}
}

func TestCargoSummaryRetainsUnmatchedFailure(t *testing.T) {
	const records = `{"type":"session_meta","payload":{"id":"rust","cwd":"/demo"}}
{"type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"a","arguments":"{\"cmd\":\"cargo test --manifest-path hidden-worker/Cargo.toml\"}"}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":"a","output":"{\"exit_code\":101,\"output\":\"test result: FAILED. 0 passed; 1 failed; 0 ignored\"}"}}
{"type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"b","arguments":"{\"cmd\":\"cargo test --manifest-path hidden-app/Cargo.toml\"}"}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":"b","output":"{\"exit_code\":0,\"output\":\"test result: ok. 1 passed; 0 failed; 0 ignored\"}"}}
`
	for _, same := range []bool{false, true} {
		path := filepath.Join(t.TempDir(), "rollout-rust.jsonl")
		data := records
		if same {
			data = strings.Replace(data, "hidden-app", "hidden-worker", 1)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		args := []string{"--agent", "codex", "--include-content", "--summary", "--file", path}
		raw := runVerifyCase(t, 0, append(args, "--json")...)
		text := runVerifyCase(t, 0, args...)
		if strings.Contains(raw+text, "hidden-") || strings.Contains(raw+text, "Cargo.toml") {
			t.Fatal("summary exposed a manifest path")
		}
		var s verifySummary
		if err := json.Unmarshal([]byte(raw), &s); err != nil {
			t.Fatal(err)
		}
		checks := s.Parent.Checks
		r := reviewReport{Verification: reviewVerification{Summary: &s}}
		addVerificationFindings(&r)
		if same {
			if len(checks) != 1 || checks[0].Outcome != "pass" || len(r.Findings) != 0 {
				t.Fatalf("matched retry did not recover: %s %+v", raw, r.Findings)
			}
		} else if len(checks) != 2 || checks[0].Outcome != "fail" || checks[1].Outcome != "pass" ||
			len(r.Findings) != 1 || r.Findings[0].Code != "failing_check" || r.Findings[0].Severity != "hold" {
			t.Fatalf("different manifest cleared failure: %s %+v", raw, r.Findings)
		}
	}
}
