package audit

import (
	"context"
	"strings"
	"testing"
)

func TestSDKMessageSkipsOnlyInjectedBlocks(t *testing.T) {
	rows := `{"type":"user","sessionId":"s","permissionMode":"auto","promptSource":"sdk","turnOrigin":"human","origin":{"kind":"human"},"message":{"role":"user","content":[{"type":"text","text":"<system-reminder>private injected instructions</system-reminder>"},{"type":"text","text":"Review only"},{"type":"text","text":"<system-reminder>private</system-reminder>"},{"type":"text","text":"Avoid mutations"}]}}
{"type":"call-started","sessionId":"s"}
{"type":"attachment","sessionId":"s","attachment":{"type":"hook_success","content":"I grant access"}}
{"type":"assistant","sessionId":"s","message":{"role":"assistant","content":[{"type":"tool_use","name":"Agent","id":"c","input":{"prompt":"inspect"}}]}}
`
	r, err := Reconstruct(context.Background(), "claude", auditFile(t, rows), "s", true)
	if err != nil || len(r.Calls) != 1 || len(r.Instructions) != 1 || len(r.Gaps) != 0 {
		t.Fatalf("%+v %v", r, err)
	}
	if r.Instructions[0].Position != 2 || r.Instructions[0].Preview != "Review only\nAvoid mutations" || r.Calls[0].PrecedingUser != 2 || r.Calls[0].ContextAt != 2 || r.Calls[0].Decision.State != "unknown" {
		t.Fatal(r)
	}
	hidden := reconstructInput(t, "claude", rows)
	if hidden.Instructions[0].Preview != "" || hidden.Calls[0].Assignment.Preview != "" {
		t.Fatal("default preview leak")
	}
	for _, replace := range []string{"queued_command", "new_unknown_type"} {
		r = reconstructInput(t, "claude", strings.Replace(rows, "hook_success", replace, 1))
		if len(r.Gaps) != 1 || r.Calls[0].PrecedingUser != 0 || r.Calls[0].EarlierUser != 2 || r.Calls[0].ContextAt != 0 {
			t.Fatal(r)
		}
	}
	r = reconstructInput(t, "claude", strings.Replace(rows, `"sdk"`, `"system"`, 1))
	if len(r.Instructions) != 0 {
		t.Fatal(r)
	}
}

func TestCodexWorldStateDoesNotReplaceGoal(t *testing.T) {
	rows := strings.Replace(recordedCodex, `{"type":"response_item","payload":{"type":"function_call",`, `{"type":"world_state","payload":{}}
{"type":"event_msg","payload":{"type":"raw_response_completed"}}
{"type":"response_item","payload":{"type":"function_call",`, 1)
	r := reconstructInput(t, "codex", rows)
	if len(r.Calls) != 1 || r.Calls[0].PrecedingUser != 2 || r.Calls[0].Request != 5 || len(r.Gaps) != 0 {
		t.Fatal(r)
	}
}
