package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shbhmrzd/agentview/internal/verify"
)

const timelineRoot = "../../tests/browser/fixtures/timeline/"

func TestLargeSummaryMatchesExistingEvidence(t *testing.T) {
	for _, args := range [][]string{
		{"--agent", "codex", "--file", timelineRoot + "rollout-cart.jsonl", "--related", timelineRoot + "rollout-tests.jsonl", "--related", timelineRoot + "rollout-pricing.jsonl"},
		{"--agent", "claude", "--file", "../../testdata/verify/claude_basis_cached.jsonl"},
		{"--agent", "codex", "--file", "../../testdata/verify/trailing_activity_codex.jsonl"},
	} {
		for _, format := range [][]string{nil, {"--json"}} {
			base := append(append([]string{"--include-content"}, args...), format...)
			want := runVerifyCase(t, 0, append(base, "--summary")...)
			if got := runVerifyCase(t, 0, append(base, "--large-summary")...); got != want {
				t.Fatalf("%q summary changed:\n%s\nwant\n%s", args, got, want)
			}
		}
	}
}

func TestLargeSummaryRefusesPartialReports(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret-name.jsonl")
	args := []string{"--large-summary", "--agent", "codex", "--file", path, "--json"}
	runVerifyCase(t, 2, args...)
	args = append(args, "--include-content")
	data, err := os.ReadFile(timelineRoot + "rollout-cart.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	for _, tail := range []string{`{"unfinished":`, "{\n", `{"type":"session_meta","payload":{"id":"wrong"}}` + "\n"} {
		if err := os.WriteFile(path, append(bytes.Clone(data), tail...), 0600); err != nil {
			t.Fatal(err)
		}
		if msg := runVerifyCase(t, 1, args...); strings.Contains(msg, "secret-name") || !strings.Contains(msg, "incomplete") {
			t.Fatalf("unsafe or unclear error: %s", msg)
		}
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	runVerifyCase(t, 1, append(args, "--max-record-bytes", "64")...)
	runVerifyCase(t, 1, append(args, "--related", path)...)
	runVerifyCase(t, 1, append(args, "--related", "../../testdata/codex.synthetic.jsonl")...)
	if err := os.Truncate(path, verify.MaxLargeSourceBytes+1); err != nil {
		t.Fatal(err)
	}
	if msg := runVerifyCase(t, 1, args...); !strings.Contains(msg, "256 MiB") {
		t.Fatal(msg)
	}
	if err := os.Truncate(path, verify.MaxSourceBytes+1); err != nil {
		t.Fatal(err)
	}
	if msg := runVerifyCase(t, 1, "--summary", "--agent", "codex", "--include-content", "--file", path); !strings.Contains(msg, "32 MiB") {
		t.Fatal(msg)
	}
}

func TestLargeCurrentAndDiscovery(t *testing.T) {
	root := t.TempDir()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", root)
	t.Setenv("CODEX_THREAD_ID", "cart")
	dir := filepath.Join(root, "sessions")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"rollout-cart.jsonl", "rollout-tests.jsonl"} {
		raw, err := os.ReadFile(timelineRoot + name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), bytes.ReplaceAll(raw, []byte("/demo/cart"), []byte(cwd)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{"--agent", "codex", "--include-content", "--json", "--large-summary"}
	current := runVerifyCase(t, 0, append(args, "--current")...)
	if current != runVerifyCase(t, 0, append(args, "--dir", dir, "--session", "cart")...) || !strings.Contains(current, `"relationship":"child"`) {
		t.Fatal("current and explicit discovery must preserve the same worker link")
	}
	t.Setenv("CODEX_THREAD_ID", "other")
	runVerifyCase(t, 2, append(args, "--current")...)
	t.Setenv("CODEX_THREAD_ID", "cart")
	if err := os.Truncate(filepath.Join(dir, "rollout-cart.jsonl"), verify.MaxLargeSourceBytes+1); err != nil {
		t.Fatal(err)
	}
	msg := runVerifyCase(t, 1, append(args, "--current")...)
	if strings.Contains(msg, root) || strings.Contains(msg, "cart") || !strings.Contains(msg, "No verification report") {
		t.Fatalf("current error: %s", msg)
	}
}

func TestLargeSummaryCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out, diag bytes.Buffer
	code := run(ctx, []string{"verify", "--large-summary", "--agent", "codex", "--file", timelineRoot + "rollout-cart.jsonl", "--include-content"}, &out, &diag)
	if code != 1 || out.Len() != 0 {
		t.Fatalf("cancelled summary: %d %q", code, &out)
	}
}
