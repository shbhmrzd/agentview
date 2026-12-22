package handoff

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func physicalDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func writeSession(t *testing.T, root, name, contents string) string {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func codexMeta(id, dir, extra string) string {
	return fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"cwd":%q%s}}`+"\n", id, dir, extra)
}

func claudeRow(id, dir, extra string) string {
	return fmt.Sprintf(`{"type":"user","sessionId":%q,"cwd":%q,"message":{"role":"user","content":"private prompt"}%s}`+"\n", id, dir, extra)
}

func TestSelectConsentAndInitialRevision(t *testing.T) {
	checkout, root := physicalDir(t), physicalDir(t)
	fixture, err := os.ReadFile("../../testdata/verify/a1_pass_then_patch.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	head := strings.Repeat("a", 40)
	first, rest, _ := strings.Cut(string(fixture), "\n")
	if !strings.Contains(first, "session_meta") {
		t.Fatal("fixture lacks initial metadata")
	}
	session := codexMeta("verify-demo", checkout, `,"git":{"commit_hash":"`+head+`"}`) +
		strings.ReplaceAll(rest, "/demo/project", checkout)
	writeSession(t, root, "rollout-example.jsonl", session)
	metadata := Select(context.Background(), "codex", "verify-demo", root, checkout, head, false)
	if metadata.Selection != "selected" || metadata.Gap != "content_not_authorized" || metadata.Checks != nil || metadata.NoCheckAfterEdit {
		t.Fatalf("metadata mode: %+v", metadata)
	}
	content := Select(context.Background(), "codex", "verify-demo", root, checkout, strings.Repeat("b", 40), true)
	if content.Selection != "selected" || content.Gap != "" || content.Revision != "different" || !content.NoCheckAfterEdit ||
		len(content.Checks) != 1 || content.Checks[0] != (Check{"go_test", "pass", 1}) {
		t.Fatalf("content mode: %+v", content)
	}

	// A corrupt tail must be invisible to metadata-only selection. Content
	// verification sees the malformed record and withholds otherwise valid results.
	writeSession(t, root, "rollout-example.jsonl", session+"{malformed\n")
	metadata = Select(context.Background(), "codex", "verify-demo", root, checkout, head, false)
	if metadata.Selection != "selected" || metadata.Gap != "content_not_authorized" || metadata.Checks != nil || metadata.NoCheckAfterEdit {
		t.Fatalf("metadata mode with corrupt tail: %+v", metadata)
	}
	content = Select(context.Background(), "codex", "verify-demo", root, checkout, head, true)
	if content.Gap != "content_unavailable" || content.Checks != nil || content.NoCheckAfterEdit {
		t.Fatalf("content mode with corrupt tail: %+v", content)
	}
}

func TestSelectFailClosed(t *testing.T) {
	checkout, second := physicalDir(t), physicalDir(t)
	alias := filepath.Join(second, "alias")
	if err := os.Symlink(checkout, alias); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name, provider, transcript, duplicate, gap string
	}{
		{"other-checkout", "codex", codexMeta("selected", second, ""), "", "checkout_mismatch"},
		{"cwd-alias", "codex", codexMeta("selected", alias, ""), "", "checkout_mismatch"},
		{"cwd-parent-component", "claude", claudeRow("selected", checkout+"/nested/..", ""), "", "checkout_mismatch"},
		{"duplicate-other-directory", "codex", codexMeta("selected", checkout, ""), codexMeta("selected", second, ""), "ambiguous_source"},
		{"copy-marked-fork", "codex", codexMeta("selected", checkout, ""), codexMeta("selected", checkout, `,"forked_from_id":"previous"`), "ambiguous_source"},
		{"standalone-fork", "codex", codexMeta("selected", checkout, `,"forked_from_id":"previous"`), "", "invalid_source"},
		{"claude-sidechain", "claude", claudeRow("selected", checkout, `,"isSidechain":true`), "", "invalid_source"},
		{"claude-mixed-owner", "claude", claudeRow("selected", checkout, "") + claudeRow("different", checkout, ""), "", "invalid_source"},
		{"claude-mixed-helper", "claude", claudeRow("selected", checkout, "") + claudeRow("selected", checkout, `,"isSidechain":true`), "", "invalid_source"},
		{"codex-repeated-meta", "codex", codexMeta("selected", checkout, "") + codexMeta("selected", checkout, ""), "", "invalid_source"},
		{"codex-inherited", "codex", codexMeta("selected", checkout, `,"subagent_history_start_ordinal":3`), "", "invalid_source"},
		{"corrupt-discovery", "codex", codexMeta("selected", checkout, ""), "{malformed\n", "incomplete_scan"},
		{"unfinished-tail", "codex", codexMeta("selected", checkout, "") + "{", "", "content_unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := physicalDir(t)
			writeSession(t, root, "rollout-one.jsonl", tc.transcript)
			if tc.duplicate != "" {
				writeSession(t, root, "rollout-duplicate.jsonl", tc.duplicate)
			}
			result := Select(context.Background(), tc.provider, "selected", root, checkout, "", true)
			if result.Gap != tc.gap || result.Checks != nil {
				t.Fatalf("wanted %s, got %+v", tc.gap, result)
			}
		})
	}
}

func TestSelectAliases(t *testing.T) {
	checkout, root := physicalDir(t), physicalDir(t)
	path := writeSession(t, root, "rollout-one.jsonl", codexMeta("selected", checkout, ""))
	alias := filepath.Join(root, "rollout-alias.jsonl")
	if err := os.Symlink(path, alias); err != nil {
		t.Fatal(err)
	}
	result := Select(context.Background(), "codex", "selected", root, checkout, "", false)
	if result.Selection != "selected" {
		t.Fatalf("symlink under root should be skipped: %+v", result)
	}
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(path, alias); err != nil {
		t.Fatal(err)
	}
	result = Select(context.Background(), "codex", "selected", root, checkout, "", false)
	if result.Gap != "ambiguous_source" {
		t.Fatalf("hard link must not hide a duplicate path: %+v", result)
	}
}

func TestSelectKeepsClaudeChildrenOutOfParentSummary(t *testing.T) {
	checkout, root := physicalDir(t), physicalDir(t)
	writeSession(t, root, "selected.jsonl", claudeRow("selected", checkout, ""))
	writeSession(t, root, "selected/subagents/agent-child.jsonl", claudeRow("selected", checkout, `,"isSidechain":true,"agentId":"child"`))
	result := Select(context.Background(), "claude", "selected", root, checkout, "", true)
	if result.Selection != "selected" || result.Gap != "no_recorded_checks" || result.Checks != nil {
		t.Fatalf("direct child must stay out of parent summary: %+v", result)
	}
}

func TestSelectOmitsChecksFromOtherWorkingDirectories(t *testing.T) {
	checkout, root, other := physicalDir(t), physicalDir(t), physicalDir(t)
	fixture, err := os.ReadFile("../../testdata/verify/a1_pass_then_patch.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, _ := strings.Cut(string(fixture), "\n")
	session := codexMeta("verify-demo", checkout, "") + strings.ReplaceAll(rest, "/demo/project", other)
	writeSession(t, root, "rollout-other.jsonl", session)
	result := Select(context.Background(), "codex", "verify-demo", root, checkout, "", true)
	if result.Selection != "selected" || result.Gap != "no_recorded_checks" || result.Checks != nil {
		t.Fatalf("other working directory must stay out of parent summary: %+v", result)
	}
}
