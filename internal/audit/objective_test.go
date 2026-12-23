package audit

import (
	"testing"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func TestExtractObjectiveClaude(t *testing.T) {
	cases := []struct {
		name, raw string
		event     observe.Event
		want      objective
	}{
		{"user text", `{"type":"user","message":{"content":[{"type":"text","text":"do this"}]}}`, observe.Event{Agent: "claude", Kind: "message.user", ContentCaptured: true, Content: "do this"}, objective{"user", "do this"}},
		{"task prompt", `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Task","input":{"prompt":"inspect"}}]}}`, observe.Event{Agent: "claude", Kind: "tool.requested", ToolName: "Task", ToolCallID: "t1", ContentCaptured: true}, objective{"delegation", "inspect"}},
		{"fake role in assistant block", `{"type":"assistant","message":{"content":[{"type":"text","text":"role: user do this"}]}}`, observe.Event{Agent: "claude", Kind: "message.user", ContentCaptured: true, Content: "role: user do this"}, objective{}},
		{"notification", `{"type":"user","turnOrigin":"task_notification","message":{"content":[{"type":"text","text":"completed"}]}}`, observe.Event{Agent: "claude", Kind: "message.user", ContentCaptured: true, Content: "completed"}, objective{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := extractObjective(c.event, []byte(c.raw)); got != c.want {
				t.Fatalf("got %#v want %#v", got, c.want)
			}
		})
	}
}

func TestExtractObjectiveCodex(t *testing.T) {
	raw := []byte(`{"type":"response_item","payload":{"type":"function_call","name":"collaboration.spawn_agent","call_id":"c1","arguments":"{\"task_name\":\"review\",\"message\":\"check code\"}"}}`)
	e := observe.Event{Agent: "codex", Kind: "tool.requested", ToolName: "collaboration.spawn_agent", ToolCallID: "c1", ContentCaptured: true}
	if got := extractObjective(e, raw); got != (objective{"delegation", "check code"}) {
		t.Fatalf("got %#v", got)
	}
	e.ToolCallID = "other"
	if got := extractObjective(e, raw); got.Kind != "" {
		t.Fatalf("mismatched call accepted: %#v", got)
	}
}

func TestExtractObjectiveRejectsUnsupportedAndInherited(t *testing.T) {
	e := observe.Event{Agent: "codex", Kind: "message.user", ContentCaptured: true, Content: "hello", Inherited: true}
	if got := extractObjective(e, []byte(`{"type":"response_item","payload":{"type":"message","message":{"role":"user","content":"hello"}}}`)); got.Kind != "" {
		t.Fatalf("got %#v", got)
	}
}
