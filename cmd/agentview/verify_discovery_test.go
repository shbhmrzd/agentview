package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerifyCandidatesAreWorkspaceScoped(t *testing.T) {
	root := t.TempDir()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	put := func(file, session, dir, parent string) {
		t.Helper()
		row := fmt.Sprintf(`{"type":"session_meta","payload":{"cwd":%q,"id":%q,"parent_thread_id":%q}}`+"\n", dir, session, parent)
		if err := os.WriteFile(filepath.Join(root, "rollout-"+file+".jsonl"), []byte(row), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put("a", "primary", cwd, "")
	put("b", "worker", cwd, "primary")
	put("c", "unrelated", cwd+"-different", "")
	put("d", "other", cwd+"-different", "unrelated")
	if err := os.Symlink(filepath.Join(root, "rollout-a.jsonl"), filepath.Join(root, "rollout-link.jsonl")); err != nil {
		t.Fatal(err)
	}
	list := []string{"--dir", root, "--agent", "codex", "--json"}
	var choices struct {
		Sessions []verifyChoice `json:"sessions"`
	}
	raw := runVerifyCase(t, 0, list...)
	if err := json.Unmarshal([]byte(raw), &choices); err != nil || len(choices.Sessions) != 1 || choices.Sessions[0].Session != "primary" || choices.Sessions[0].Modified == "" {
		t.Fatalf("wrong inventory %s", raw)
	}
	args := append(list, "--include-content")
	raw = runVerifyCase(t, 0, args...)
	var r verifySummary
	if err := json.Unmarshal([]byte(raw), &r); err != nil || len(r.Related) != 1 || r.Related[0].Relationship != "unlinked" {
		t.Fatalf("incorrect child link without a launch: %s", raw)
	}
	runVerifyCase(t, 2, append(args, "--session", "unrelated")...)
	put("duplicate", "primary", cwd+"-other", "")
	msg := runVerifyCase(t, 2, append(args, "--session", "primary")...)
	if !strings.Contains(msg, "duplicate") {
		t.Fatalf("unexpected diagnostic: %s", msg)
	}
}

func TestVerifyClaudeDiscoveryAndCoverage(t *testing.T) {
	root := t.TempDir()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	write := func(file, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, file), []byte(body+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("p.jsonl", fmt.Sprintf(`{"type":"user","sessionId":"p","cwd":%q,"message":{"role":"user","content":"PRIVATE"}}`, cwd))
	if err := os.MkdirAll(filepath.Join(root, "p", "subagents"), 0700); err != nil {
		t.Fatal(err)
	}
	write("p/subagents/agent-child.jsonl", fmt.Sprintf(`{"type":"assistant","sessionId":"c","agentId":"worker","cwd":%q,"message":{"role":"assistant","content":"PRIVATE"}}`, cwd))
	write("bad.jsonl", "{")
	s := runVerifyCase(t, 0, "--agent", "claude", "--dir", root, "--session", "p", "--include-content", "--json")
	var r verifySummary
	if err := json.Unmarshal([]byte(s), &r); err != nil || r.Skipped != 1 || len(r.Related) != 1 || r.Related[0].Relationship != "unlinked" || strings.Contains(s, "PRIVATE") {
		t.Fatalf("coverage or privacy: %s", s)
	}
	runVerifyCase(t, 2, "--dir", root)
	runVerifyCase(t, 2, "--agent", "claude", "--dir", root, "--file", verifyFixture, "--include-content")
	runVerifyCase(t, 2, "--agent", "claude", "--dir", root, "--session", "p")
}

func TestVerifyCoverageDistinguishesExclusions(t *testing.T) {
	root := t.TempDir()
	for name, record := range map[string]string{
		"fork":    `{"type":"session_meta","payload":{"id":"f","cwd":"/p","forked_from_id":"abc"}}`,
		"helper":  `{"type":"session_meta","payload":{"id":"h","cwd":"/p","source":{"subagent":{"other":"review"}}}}`,
		"unknown": `{}`,
	} {
		if err := os.WriteFile(filepath.Join(root, "rollout-"+name+".jsonl"), []byte(record+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{"--agent", "codex", "--dir", root}
	var results struct {
		Skipped int `json:"skipped"`
		Forks   int `json:"excluded_forks"`
		Helpers int `json:"excluded_helpers"`
	}
	raw := runVerifyCase(t, 0, append(args, "--json")...)
	if err := json.Unmarshal([]byte(raw), &results); err != nil || results.Skipped != 1 || results.Forks != 1 || results.Helpers != 1 {
		t.Fatal(raw)
	}
	if text := runVerifyCase(t, 0, args...); !strings.Contains(text, "1 missing usable metadata") {
		t.Fatal(text)
	}
}
