package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shbhmrzd/agentview/internal/audit"
)

func TestReconstructCLI(t *testing.T) {
	base := []string{"audit", "--reconstruct", "--agent", "claude", "--file", "../../examples/audit/delegation.jsonl", "--session", "handoff-demo"}
	invoke := func(want int, args ...string) string {
		t.Helper()
		var out, errs bytes.Buffer
		code := run(context.Background(), args, &out, &errs)
		if code != want || code != 0 && out.Len() != 0 || code == 0 && errs.Len() != 0 {
			t.Fatalf("code %d out %q err %q", code, out.String(), errs.String())
		}
		text := out.String() + errs.String()
		for _, secret := range []string{"synthetic-private", "Synthetic private result", "handoff-demo", "private-file", "private-id"} {
			if strings.Contains(text, secret) {
				t.Fatal("unexpected private data in output")
			}
		}
		return text
	}
	plain := invoke(0, base...)
	for _, want := range []string{"Preceding user message #1", "#2 delegation", "result #3", "Permission accepted", "Permission rejected", "policy rule at #5", "Permission unknown"} {
		if !strings.Contains(plain, want) {
			t.Fatal(plain)
		}
	}
	raw := invoke(0, append(base, "--json")...)
	for _, secret := range []string{"migration", "PublishReport", "Edit", "Return findings"} {
		if strings.Contains(plain+raw, secret) {
			t.Fatal("preview before opt-in")
		}
	}
	var report audit.Reconstruction
	if err := json.Unmarshal([]byte(raw), &report); err != nil || len(report.Calls) != 3 || report.Calls[1].Decision.State != "reject" || report.Calls[0].Result != 3 || report.Calls[2].Result != 0 {
		t.Fatalf("%s %v", raw, err)
	}
	for _, extra := range [][]string{{"--include-content"}, {"--include-content", "--json"}} {
		shown := invoke(0, append(base, extra...)...)
		if !strings.Contains(shown, "Keep the report local") || !strings.Contains(shown, "Return findings only") || !strings.Contains(shown, "PublishReport") {
			t.Fatal(shown)
		}
	}
	for _, bad := range [][]string{{"--inventory"}, {"--policy", "private-file"}, {"--session", ""}, {"--agent", ""}, {"trailing"}} {
		invoke(2, append(base, bad...)...)
	}
	invoke(1, append(base, "--session", "private-id")...)
	invoke(1, append(base, "--file", "private-file")...)
	invoke(2, "audit", "--include-content", "--policy", "private-file", "--file", "private-file")
	invoke(2, "audit", "--include-content", "--inventory", "--agent", "claude", "--session", "private-id", "--file", "private-file")
	path := filepath.Join(t.TempDir(), "private-file")
	data := `{"type":"session_meta","payload":{"id":"private-id"}}
{"type":"turn_context","payload":{"approval_policy":"never","sandbox_policy":{"type":"read-only"}}}
{"type":"response_item","payload":{"type":"message","role":"user","content":"test\u001b[0m\nsafely"}}
{"type":"response_item","payload":{"type":"function_call","call_id":"q","name":"exec_command","arguments":"{\"sandbox_permissions\":\"require_escalated\",\"cmd\":\"synthetic-private\"}"}}
`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	codex := invoke(0, "audit", "--reconstruct", "--agent", "codex", "--session", "private-id", "--file", path, "--include-content")
	if !strings.Contains(codex, "Elevated access requested") || !strings.Contains(codex, "Permission unknown") || !strings.Contains(codex, "sandbox read-only") || strings.Contains(codex, "\x1b") || strings.Contains(codex, "\nsafely") {
		t.Fatal(codex)
	}
}

func TestReconstructSummaryKeepsLaterDenials(t *testing.T) {
	r := audit.Reconstruction{Instructions: []audit.Candidate{{Position: 1}}, Gaps: []int{2}}
	for i := 3; i < 25; i++ {
		r.Calls = append(r.Calls, audit.RecordedCall{Request: i, Kind: "tool", Decision: audit.Decision{State: "unknown"}})
	}
	r.Calls[21].Decision = audit.Decision{State: "reject", Position: 25}
	r.Calls[21].EarlierUser = 1
	s := reconstructionSummary(r, false)
	if !strings.Contains(s, "#24 tool") || !strings.Contains(s, "gap prevents linking") || !strings.Contains(s, "Showing 12 of 22") || strings.Contains(s, "Preceding user message #1") {
		t.Fatal(s)
	}
}

func TestReconstructionRejectsConflictingActor(t *testing.T) {
	path := filepath.Join(t.TempDir(), "actor.jsonl")
	input := `{"type":"assistant","sessionId":"s","message":{"role":"user","content":[{"type":"tool_use","name":"Agent","id":"a","input":{"prompt":"private text"}}]}}
`
	if err := os.WriteFile(path, []byte(input), 0600); err != nil {
		t.Fatal(err)
	}
	var out, errs bytes.Buffer
	code := run(context.Background(), []string{"audit", "--reconstruct", "--file", path, "--session", "s", "--agent", "claude", "--include-content"}, &out, &errs)
	if code == 0 || out.Len() != 0 || strings.Contains(errs.String(), "private text") {
		t.Fatalf("code %d out %q err %q", code, out.String(), errs.String())
	}
}
