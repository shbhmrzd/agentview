package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shbhmrzd/agentview/internal/observe"
	"github.com/shbhmrzd/agentview/internal/verify"
)

func reviewCoverage(t *testing.T, repo, root string, flags ...string) (reviewReport, int) {
	t.Helper()
	var out, diag bytes.Buffer
	args := []string{"review", "--repo", repo, "--agent", "codex", "--dir", root, "--require-clean", "--json"}
	code := run(t.Context(), append(args, flags...), &out, &diag)
	var report reviewReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("review exit %d: %v: %s %s", code, err, &diag, &out)
	}
	return report, code
}

func TestReviewWorkerCoverageBoundary(t *testing.T) {
	repo, root := initReviewRepo(t)
	writeCodexPytestSession(t, root, "parent", repo, false)
	worker := func(i int) string {
		return filepath.Join(root, fmt.Sprintf("rollout-worker-%02d.jsonl", i))
	}
	write := func(i int, extra string) {
		t.Helper()
		meta := fmt.Sprintf(`{"type":"session_meta","payload":{"id":"worker-%02d","cwd":%s,"parent_thread_id":"parent"}}`, i, jsonQuote(repo))
		if err := os.WriteFile(worker(i), []byte(meta+"\n"+extra), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= maxVerifyRelated; i++ {
		write(i, "")
	}
	report, code := reviewCoverage(t, repo, root, "--include-content")
	if code != 0 || report.Verdict != "clean" || report.Verification.Summary == nil || len(report.Verification.Summary.Related) != maxVerifyRelated {
		t.Fatalf("exact limit: exit %d, verdict %s, gaps %v", code, report.Verdict, report.CoverageGaps)
	}
	write(maxVerifyRelated+1, `{"type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"bad","arguments":"{\"cmd\":\"pytest\"}"}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":"bad","output":"{\"exit_code\":1,\"output\":\"=== 1 failed in 0.12s ===\"}"}}
`)
	report, code = reviewCoverage(t, repo, root, "--include-content", "--latest")
	if code != 3 || report.Verdict != "check" || report.Verification.Summary != nil || !strings.Contains(strings.Join(report.CoverageGaps, " "), "33 worker candidates exceed the maximum of 32") {
		t.Fatalf("33rd worker: exit %d, verdict %s, failures %d, gaps %v", code, report.Verdict, report.Verification.FailingChecks, report.CoverageGaps)
	}
	var text, diag bytes.Buffer
	if code := run(t.Context(), []string{"review", "--repo", repo, "--agent", "codex", "--dir", root, "--include-content"}, &text, &diag); code != 0 ||
		!strings.Contains(text.String(), "Coverage gaps") || !strings.Contains(text.String(), "maximum of 32") || strings.Contains(text.String(), root) {
		t.Fatalf("text review: exit %d: %s %s", code, &diag, &text)
	}
	// Prove the last worker really contains a failure when in bounds.
	if err := os.Remove(worker(1)); err != nil {
		t.Fatal(err)
	}
	report, code = reviewCoverage(t, repo, root, "--include-content")
	if code != 3 || report.Verdict != "hold" || report.Verification.FailingChecks != 1 {
		t.Fatalf("in-bounds failure: exit %d, verdict %s, failures %d", code, report.Verdict, report.Verification.FailingChecks)
	}
}

func TestReviewDuplicateParentAcrossWorkspaces(t *testing.T) {
	repo, root := initReviewRepo(t)
	writeCodexPytestSession(t, root, "copied", repo, false)
	writeCodexPytestSession(t, filepath.Join(root, "copy"), "copied", t.TempDir(), true)
	for _, flag := range []string{"--latest", "--session=copied"} {
		report, code := reviewCoverage(t, repo, root, "--include-content", flag)
		if code != 3 || report.Verdict != "check" || report.Verification.Summary != nil || !strings.Contains(report.Verification.Reason, "duplicate") {
			t.Fatalf("%s selected duplicate identity: exit %d, verdict %s, gaps %v", flag, code, report.Verdict, report.CoverageGaps)
		}
	}
	report, code := reviewCoverage(t, repo, root)
	if code != 3 || report.Verification.Status != "content_disabled" || len(report.Verification.Candidates) != 1 || report.Verification.Summary != nil {
		t.Fatalf("unexpected metadata-only review: %+v", report.Verification)
	}
	if err := os.Remove(filepath.Join(repo, ".github", "workflows", "ci.yml")); err != nil {
		t.Fatal(err)
	}
	report, code = reviewCoverage(t, repo, root, "--include-content")
	if code != 3 || report.Verdict != "hold" || report.Policy.Status != "changed" || report.Verification.Status != "error" {
		t.Fatalf("verification gap hid policy change: %+v", report)
	}
}

func TestReviewIncompleteInventory(t *testing.T) {
	repo, root := t.TempDir(), t.TempDir()
	writeCodexPytestSession(t, root, "parent", repo, false)
	var inventory verify.Inventory
	if err := inventory.AddRoot(t.Context(), "codex", root); err != nil || len(inventory.Sources) != 1 {
		t.Fatalf("discover parent: %v, %d matches", err, len(inventory.Sources))
	}
	review := func(content bool) reviewVerification {
		return reviewInventory(t.Context(), repo, reviewOptions{content: content, latest: true, maxRecord: observe.DefaultMaxRecordBytes}, inventory)
	}
	inventory.Omitted = 2
	if v := review(false); v.Status != "content_disabled" || len(v.Candidates) != 1 || !strings.Contains(v.Reason, "omitted 2") {
		t.Fatalf("metadata list lost omission: %+v", v)
	}
	if v := review(true); v.Status != "error" || v.Summary != nil || !strings.Contains(v.Reason, "omitted 2") {
		t.Fatalf("selected from incomplete inventory: %+v", v)
	}
	inventory.Omitted = 0
	// Preserve the original file snapshot but contradict the selected ID.
	inventory.Sources[0].ID = "different"
	if v := review(true); v.Status != "error" || v.Summary != nil || !strings.Contains(v.Reason, "identity") {
		t.Fatalf("accepted a different session: %+v", v)
	}
	inventory.Sources[0].ID = "parent"
	writeCodexPytestSession(t, root, "parent", repo, true)
	if v := review(true); v.Status != "error" || v.Summary != nil || !strings.Contains(v.Reason, "changed") {
		t.Fatalf("accepted a changed source: %+v", v)
	}
}
