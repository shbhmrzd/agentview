package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func initReviewRepo(t *testing.T) (repoDir string, sessionRoot string) {
	t.Helper()
	isolatedGitHome(t)
	repoDir = t.TempDir()
	fixtureGit(t, repoDir, "init", "-b", "main")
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
	fixtureGit(t, repoDir, "add", ".")
	fixtureGit(t, repoDir, "commit", "-m", "initial")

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

func TestReviewPolicyPathsWithoutTranscriptContent(t *testing.T) {
	repoDir, sessionRoot := initReviewRepo(t)
	writeCodexPytestSession(t, sessionRoot, "sess-policy", repoDir, true)
	if err := os.WriteFile(filepath.Join(repoDir, ".gitignore"), []byte("/test-results/\n"), 0644); err != nil {
		t.Fatal(err)
	}
	fixtureGit(t, repoDir, "add", ".gitignore")
	fixtureGit(t, repoDir, "commit", "-m", "ignore generated fixtures")
	const name = "test-results/generated\nfixture/Makefile"
	full := filepath.Join(repoDir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte("all:\n\t@echo HIDDEN_BUILD_CONTENT\n"), 0644); err != nil {
		t.Fatal(err)
	}
	invoke := func(flags ...string) string {
		t.Helper()
		args := []string{"review", "--repo", repoDir, "--agent", "codex", "--dir", sessionRoot, "--require-clean"}
		var out, stderr bytes.Buffer
		if code := run(t.Context(), append(args, flags...), &out, &stderr); code != 3 {
			t.Fatalf("expected hold for %v, got %d: %s %s", flags, code, &stderr, &out)
		}
		if strings.Contains(out.String(), "HIDDEN_BUILD_CONTENT") || strings.Contains(out.String(), repoDir) {
			t.Fatal("review printed file contents or an absolute checkout path")
		}
		return out.String()
	}
	for _, paths := range []bool{false, true} {
		flags := []string{"--json"}
		if paths {
			flags = append(flags, "--policy-paths")
		}
		raw := invoke(flags...)
		var r reviewReport
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			t.Fatal(err)
		}
		if r.Workspace.State != "clean" || r.Verdict != "hold" || len(r.Policy.Changes) != 1 ||
			r.Verification.Status != "content_disabled" || r.Verification.Summary != nil || len(r.Verification.Candidates) != 1 {
			t.Fatalf("unexpected policy or verification scope: %s", raw)
		}
		if paths && r.Policy.Changes[0].Path != name || !paths && strings.Contains(raw, "generated") {
			t.Fatalf("unexpected path visibility: %s", raw)
		}
	}
	if text := invoke(); !strings.Contains(text, "--policy-paths") || strings.Contains(text, "generated") {
		t.Fatalf("expected redacted guidance: %s", text)
	}
	for _, flag := range []string{"--policy-paths", "--include-content"} {
		text := invoke(flag)
		if !strings.Contains(text, `"test-results/generated\nfixture/Makefile"`) || strings.Contains(text, name) {
			t.Fatalf("expected one quoted path: %s", text)
		}
		if strings.Contains(text, "Stale check") != (flag == "--include-content") {
			t.Fatalf("unexpected verification scope: %s", text)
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

func TestReviewFilterConfigPreventsCleanVerdict(t *testing.T) {
	repoDir, sessionRoot := initReviewRepo(t)
	writeCodexPytestSession(t, sessionRoot, "sess-filter", repoDir, false)
	fixtureGit(t, repoDir, "config", "filter.demo.clean", "cat")

	var out, errOut bytes.Buffer
	code := run(t.Context(), []string{
		"review", "--repo", repoDir, "--agent", "codex", "--dir", sessionRoot, "--include-content", "--json", "--require-clean",
	}, &out, &errOut)
	if code != 3 {
		t.Fatalf("expected exit 3 for incomplete coverage, got %d: %s %s", code, &errOut, &out)
	}
	var report reviewReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Verdict != "check" || !slices.Contains(report.Workspace.Gaps, "filter_config") || report.Verification.PassingAfterEdit != 1 {
		t.Fatalf("expected filter gap despite passing check, got %s", &out)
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

func TestReviewCodexLineageDriftAndContentDisabled(t *testing.T) {
	repoDir, sessionRoot := initReviewRepo(t)
	dir := filepath.Join(sessionRoot, "2026", "12", "31")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	lines := []string{
		`{"timestamp":"2026-12-31T10:00:00Z","type":"session_meta","payload":{"id":"sess-drift","cwd":` + jsonQuote(repoDir) + `,"cli_version":"0.153.4","git":{"branch":"feat/test"}}}`,
		`{"timestamp":"2026-12-31T10:00:01Z","type":"response_item","payload":{"type":"function_call","name":"spawn_agent","call_id":"sp1","arguments":"{\"message\":\"check tests\"}"}}`,
		`{"timestamp":"2026-12-31T10:00:02Z","type":"response_item","payload":{"type":"function_call_output","call_id":"sp1","output":"{\"agent_id\":\"child-1\"}"}}`,
		`{"timestamp":"2026-12-31T10:00:03Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"All tests pass."}]}}`,
	}
	if err := os.WriteFile(filepath.Join(dir, "rollout-drift.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}

	// Without --include-content, review stays metadata-only and notes the gap.
	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{
		"review", "--repo", repoDir, "--agent", "codex", "--dir", sessionRoot, "--json",
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("metadata-only review exit %d: %s", code, errOut.String())
	}
	var metaReport reviewReport
	if err := json.Unmarshal(out.Bytes(), &metaReport); err != nil {
		t.Fatal(err)
	}
	if metaReport.Verification.Status != "content_disabled" {
		t.Fatalf("expected content_disabled without --include-content, got %+v", metaReport.Verification)
	}
	if strings.Contains(out.String(), `"passing_by_edit"`) {
		t.Fatal("metadata-only review reported check timing without consent")
	}

	// With --include-content, Codex >= 0.137 delegation without linked child emits an explicit lineage drift gap.
	out.Reset()
	errOut.Reset()
	code = run(context.Background(), []string{
		"review", "--repo", repoDir, "--agent", "codex", "--dir", sessionRoot, "--include-content", "--json",
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("content review exit %d: %s", code, errOut.String())
	}
	var report reviewReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	foundDriftGap := false
	for _, g := range report.CoverageGaps {
		if strings.Contains(g, "Codex 0.153.4") && strings.Contains(g, "spawn-agent lineage") {
			foundDriftGap = true
		}
	}
	if !foundDriftGap {
		t.Fatalf("expected Codex >= 0.137 lineage drift coverage gap, got %v", report.CoverageGaps)
	}
}

func TestReviewAggregatesRepeatedEmptyChecks(t *testing.T) {
	repoDir, sessionRoot := initReviewRepo(t)
	dir := filepath.Join(sessionRoot, "2026", "12", "31")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	lines := []string{
		`{"timestamp":"2026-12-31T10:00:00Z","type":"session_meta","payload":{"id":"sess-empty","cwd":` + jsonQuote(repoDir) + `}}`,
		`{"timestamp":"2026-12-31T10:00:01Z","type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"c1","arguments":"{\"cmd\":\"pytest tests/a.py\"}"}}`,
		`{"timestamp":"2026-12-31T10:00:02Z","type":"response_item","payload":{"type":"function_call_output","call_id":"c1","output":"{\"exit_code\":0,\"output\":\"=== no tests ran in 0.01s ===\"}"}}`,
		`{"timestamp":"2026-12-31T10:00:03Z","type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"c2","arguments":"{\"cmd\":\"pytest tests/b.py\"}"}}`,
		`{"timestamp":"2026-12-31T10:00:04Z","type":"response_item","payload":{"type":"function_call_output","call_id":"c2","output":"{\"exit_code\":0,\"output\":\"=== no tests ran in 0.01s ===\"}"}}`,
		`{"timestamp":"2026-12-31T10:00:05Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Done."}]}}`,
	}
	if err := os.WriteFile(filepath.Join(dir, "rollout-empty.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{
		"review", "--repo", repoDir, "--agent", "codex", "--dir", sessionRoot, "--include-content", "--json",
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("review exit %d: %s", code, errOut.String())
	}
	var report reviewReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	emptyFindings := 0
	for _, f := range report.Findings {
		if f.Code == "ran_no_tests" {
			emptyFindings++
			if !strings.Contains(f.Summary, "2 checks executed 0 tests") {
				t.Fatalf("expected aggregated count in summary, got %q", f.Summary)
			}
		}
	}
	if emptyFindings != 1 {
		t.Fatalf("expected repeated ran_no_tests warnings collapsed into 1 finding, got %d (%+v)", emptyFindings, report.Findings)
	}
}
