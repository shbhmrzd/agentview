package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shbhmrzd/agentview/internal/verify"
)

func TestVerifyCurrentRequiresBoundIdentity(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("CODEX_HOME", filepath.Join(root, "codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(root, "claude"))
	t.Setenv("CLAUDE_CODE_SESSION_ID", "unrelated-claude")
	t.Setenv("CODEX_THREAD_ID", "private-codex")
	args := []string{"--current", "--agent", "codex", "--include-content", "--json"}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--current", "--include-content"}, "--agent"},
		{[]string{"--current", "--agent", "claude"}, "--include-content"},
		{append(args, "--session=private-codex"), "--session"},
		{append(args, "--session="), "--session"},
		{append(args, "--dir="), "--dir"},
		{append(args, "--file", verifyFixture), "--file"},
		{append(args, "--related", verifyFixture), "--related"},
	} {
		if msg := runVerifyCase(t, 2, tc.args...); !strings.Contains(msg, tc.want) {
			t.Fatalf("%v: %s", tc.args, msg)
		}
	}
	for _, id := range []string{"", " ", " id", "a\nb", "--file", "../private", "a/b", "x y", strings.Repeat("x", 257)} {
		t.Setenv("CODEX_THREAD_ID", id)
		msg := runVerifyCase(t, 2, args...)
		if !strings.Contains(msg, "CODEX_THREAD_ID") || strings.Contains(msg, "private") {
			t.Fatalf("unsafe or unclear identity error %q", msg)
		}
	}
	// A scan failure can contain the provider store's path. Even the diagnostic
	// from this agent-facing mode must stay safe to paste into a conversation.
	t.Setenv("CODEX_THREAD_ID", "private-codex")
	if err := os.WriteFile(os.Getenv("CODEX_HOME"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if msg := runVerifyCase(t, 1, args...); strings.Contains(msg, root) || strings.Contains(msg, "private-codex") {
		t.Fatalf("private scan error: %q", msg)
	}
}

func TestVerifyCurrentSnapshotLimits(t *testing.T) {
	root := t.TempDir()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", root)
	t.Setenv("CODEX_THREAD_ID", "cart")
	dir := filepath.Join(root, "sessions")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../../tests/browser/fixtures/timeline/rollout-cart.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "rollout-private.jsonl")
	data = bytes.ReplaceAll(data, []byte("/demo/cart"), []byte(cwd))
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	check := func(exit int, want string) {
		t.Helper()
		var out, errOut bytes.Buffer
		code := run(context.Background(), []string{"verify", "--current", "--agent", "codex", "--include-content", "--summary", "--json"}, &out, &errOut)
		if code != exit || out.Len() != 0 || !strings.Contains(errOut.String(), want) || !strings.Contains(errOut.String(), "No verification report") {
			t.Fatalf("unexpected result %d %q %q", code, out.String(), errOut.String())
		}
		for _, secret := range []string{root, cwd, "rollout-private", "cart", "worker-", "--file"} {
			if strings.Contains(errOut.String(), secret) {
				t.Fatalf("leaked %q", secret)
			}
		}
	}
	if err := os.Truncate(file, verify.MaxSourceBytes+1); err != nil {
		t.Fatal(err)
	}
	check(1, "32 MiB")
	// Count limits are selection errors. Discovery wraps them with manual
	// file selection advice that the current-session skill must not follow.
	if err := os.Truncate(file, int64(len(data))); err != nil {
		t.Fatal(err)
	}
	worker, err := os.ReadFile("../../tests/browser/fixtures/timeline/rollout-tests.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i <= maxVerifyRelated; i++ {
		id := fmt.Sprintf("worker-%d", i)
		src := bytes.ReplaceAll(worker, []byte("tests"), []byte(id))
		src = bytes.ReplaceAll(src, []byte("/demo/cart"), []byte(cwd))
		if err := os.WriteFile(filepath.Join(dir, "rollout-"+id+".jsonl"), src, 0600); err != nil {
			t.Fatal(err)
		}
	}
	check(2, "too many related sessions")
}
