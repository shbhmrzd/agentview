package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func initReviewRepo(t *testing.T) (repoDir string, sessionRoot string) {
	t.Helper()
	repoDir = t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repoDir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", "main")
	wfDir := filepath.Join(repoDir, ".github", "workflows")
	if err := os.MkdirAll(wfDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "ci.yml"), []byte("name: CI\non: [push]\npermissions:\n  contents: read\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: pytest\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "app.py"), []byte("x = 1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".")
	runGit("commit", "-m", "initial")

	sessionRoot = t.TempDir()
	return repoDir, sessionRoot
}

func writeCodexPytestSession(t *testing.T, root, sessionID, cwd string, editAfterPass bool) {
	t.Helper()
	dir := filepath.Join(root, "2026", "12", "31")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	lines := []string{
		`{"timestamp":"2026-12-31T10:00:00Z","type":"session_meta","payload":{"id":"` + sessionID + `","cwd":` + jsonQuote(cwd) + `}}`,
		`{"timestamp":"2026-12-31T10:00:01Z","type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"c1","arguments":"{\"cmd\":\"pytest\"}"}}`,
		`{"timestamp":"2026-12-31T10:00:02Z","type":"response_item","payload":{"type":"function_call_output","call_id":"c1","output":"{\"exit_code\":0,\"output\":\"=== 6 passed in 0.12s ===\"}"}}`,
	}
	if editAfterPass {
		lines = append(lines,
			`{"timestamp":"2026-12-31T10:00:03Z","type":"response_item","payload":{"type":"custom_tool_call","name":"apply_patch","call_id":"c2","input":"*** Begin Patch\n*** Update File: app.py\n@@\n-x = 1\n+x = 2\n*** End Patch"}}`,
			`{"timestamp":"2026-12-31T10:00:04Z","type":"response_item","payload":{"type":"custom_tool_call_output","call_id":"c2","output":"{\"exit_code\":0,\"output\":\"Success\"}"}}`,
		)
	}
	lines = append(lines, `{"timestamp":"2026-12-31T10:00:05Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Done."}]}}`)
	if err := os.WriteFile(filepath.Join(dir, "rollout-"+sessionID+".jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
}

func jsonQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestReviewDetectsPolicyDriftAndStalePytest(t *testing.T) {
	repoDir, sessionRoot := initReviewRepo(t)
	writeCodexPytestSession(t, sessionRoot, "sess-1", repoDir, true)

	// Widen workflow permissions in working tree.
	wf := filepath.Join(repoDir, ".github", "workflows", "ci.yml")
	if err := os.WriteFile(wf, []byte("name: CI\non: [push]\npermissions:\n  contents: write\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: pytest\n"), 0644); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{
		"review", "--repo", repoDir, "--agent", "codex", "--dir", sessionRoot, "--include-content", "--json", "--require-clean",
	}, &out, &errOut)
	if code != 3 {
		t.Fatalf("expected exit 3 with --require-clean on hold, got %d (stderr=%s stdout=%s)", code, errOut.String(), out.String())
	}
	var report reviewReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out.String())
	}
	if report.Verdict != "hold" {
		t.Fatalf("expected hold verdict, got %s", report.Verdict)
	}
	if report.Policy.Status != "changed" || len(report.Policy.Changes) != 1 {
		t.Fatalf("expected 1 policy change, got %+v", report.Policy)
	}
	if report.Verification.Status != "analyzed" || report.Verification.StaleChecks != 1 {
		t.Fatalf("expected 1 stale pytest check, got %+v", report.Verification)
	}

	// Verify human-readable text output is concise and includes both findings.
	out.Reset()
	errOut.Reset()
	code = run(context.Background(), []string{
		"review", "--repo", repoDir, "--agent", "codex", "--dir", sessionRoot, "--include-content",
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("expected exit 0 without --require-clean, got %d: %s", code, errOut.String())
	}
	text := out.String()
	for _, want := range []string{"AgentView Review · HOLD", "[HOLD] Policy/test definition changed", "[HOLD] Stale check · pytest", "Next "} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in review output:\n%s", want, text)
		}
	}
}

func TestReviewCleanCheckoutWithPassingCheck(t *testing.T) {
	repoDir, sessionRoot := initReviewRepo(t)
	writeCodexPytestSession(t, sessionRoot, "sess-clean", repoDir, false)

	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{
		"review", "--repo", repoDir, "--agent", "codex", "--dir", sessionRoot, "--include-content", "--json", "--require-clean",
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("expected clean exit 0, got %d (stderr=%s stdout=%s)", code, errOut.String(), out.String())
	}
	var report reviewReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Verdict != "clean" || report.Verification.PassingAfterEdit != 1 {
		t.Fatalf("expected clean verdict with 1 passing check, got %+v", report)
	}
}

func TestReviewLatestResolvesMultipleSessions(t *testing.T) {
	repoDir, sessionRoot := initReviewRepo(t)
	writeCodexPytestSession(t, sessionRoot, "sess-a", repoDir, true)
	writeCodexPytestSession(t, sessionRoot, "sess-b", repoDir, false)

	// Without --latest, review still succeeds with check verdict and lists candidates.
	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{
		"review", "--repo", repoDir, "--agent", "codex", "--dir", sessionRoot, "--include-content", "--json",
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d: %s", code, errOut.String())
	}
	var report reviewReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Verification.Status != "ambiguous_sessions" || len(report.Verification.Candidates) != 2 {
		t.Fatalf("expected 2 ambiguous candidates, got %+v", report.Verification)
	}

	// With --latest, one session is analyzed cleanly.
	out.Reset()
	code = run(context.Background(), []string{
		"review", "--repo", repoDir, "--agent", "codex", "--dir", sessionRoot, "--include-content", "--latest", "--json",
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("expected exit 0 with --latest, got %d: %s", code, errOut.String())
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Verification.Status != "analyzed" {
		t.Fatalf("expected analyzed status with --latest, got %+v", report.Verification)
	}
}
