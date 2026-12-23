package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/shbhmrzd/agentview/internal/audit"
)

func TestDelegatedAuditCLI(t *testing.T) {
	const dir = "../../examples/audit/tree/"
	root := []string{"audit", "--reconstruct", "--agent", "codex", "--session", "demo-root", "--file", dir + "root.jsonl"}
	related := []string{"--related", dir + "reviewer.jsonl", "--related", dir + "publisher.jsonl"}
	bundle := []string{"--evidence", dir + "evidence.json"}
	invoke := func(want int, parts ...[]string) string {
		t.Helper()
		var args []string
		for _, p := range parts {
			args = append(args, p...)
		}
		var out, errs bytes.Buffer
		code := run(context.Background(), args, &out, &errs)
		if code != want || code != 0 && out.Len() != 0 || code == 0 && errs.Len() != 0 {
			t.Fatalf("code %d, out=%q err=%q", code, out.String(), errs.String())
		}
		both := out.String() + errs.String()
		for _, s := range []string{dir, "demo-root", "demo-publisher", "demo-wiki", "publishing-bot", "event-17", "draft-v2", "timeout", "private-path"} {
			if strings.Contains(both, s) {
				t.Fatalf("leaked %q", s)
			}
		}
		return both
	}
	text := invoke(0, root, related, bundle)
	raw := invoke(0, root, related, bundle, []string{"--json"})
	for _, s := range []string{"ReadDraft", "PublishDraft", "Proofread", "release notes"} {
		if strings.Contains(text+raw, s) {
			t.Fatal("revealed a tool or instruction without consent")
		}
	}
	for _, s := range []string{"S2 #4", "explicit deny at S0 #3", "S0 #3 → S1 #2", "reported a change", "decision unknown"} {
		if !strings.Contains(text, s) {
			t.Fatalf("missing %s in %s", s, text)
		}
	}
	var tree audit.TreeReport
	if err := json.Unmarshal([]byte(raw), &tree); err != nil || len(tree.Nodes) != 3 || len(tree.Links) != 2 || len(tree.Nodes[2].Calls) != 2 {
		t.Fatal(err, raw)
	}
	c := tree.Nodes[2].Calls[1]
	if c.Scope.Status != "outside_scope" || c.Service != "reported_changed" || c.Decision.State != "unknown" || c.Result != 5 {
		t.Fatal(c)
	}
	revealed := invoke(0, root, related, bundle, []string{"--include-content"})
	if !strings.Contains(revealed, "PublishDraft") || !strings.Contains(revealed, "Proofread") {
		t.Fatal(revealed)
	}
	unknown := invoke(0, root, related)
	if !strings.Contains(unknown, "Scope unknown 3") || strings.Contains(unknown, "reported a change") {
		t.Fatal(unknown)
	}
	missing := invoke(0, root, related[2:], []string{"--include-content"})
	if !strings.Contains(missing, "S1 unlinked") || strings.Contains(missing, "PublishDraft") {
		t.Fatal(missing)
	}
	invoke(1, root, related[2:], related[:2], bundle)
	invoke(1, root, related, []string{"--evidence", "private-path"})
	invoke(1, root, related, related)
	invoke(2, root, bundle)
	invoke(2, root, related, bundle, bundle)
	invoke(2, root, []string{"--related", ""})
	invoke(2, []string{"audit", "--inventory", "--file", "a", "--agent", "codex", "--session", "x"}, related)
	invoke(2, []string{"audit", "--policy", "a", "--file", "a"}, related)
}
