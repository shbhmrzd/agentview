package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
