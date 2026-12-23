package audit

import (
	"encoding/json"
	"testing"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func TestExtractCodexContextEnums(t *testing.T) {
	e := observe.Event{Agent: "codex", NativeType: "turn_context:", Kind: "session.context"}
	raw := []byte(`{"type":"turn_context","payload":{"approval_policy":"on-request","sandbox_policy":{"type":"workspace-write"}}}`)
	got := extractContext(e, raw)
	if got.ApprovalPolicy != "on-request" || got.Sandbox != "workspace-write" {
		t.Fatalf("unexpected context: %+v", got)
	}
}

func TestExtractClaudePermissionMode(t *testing.T) {
	e := observe.Event{Agent: "claude", NativeType: "user", Kind: "message.user"}
	got := extractContext(e, []byte(`{"type":"user","permissionMode":"plan","message":{"content":"ignored"}}`))
	if got.PermissionMode != "plan" {
		t.Fatalf("unexpected mode: %+v", got)
	}
	auto := extractContext(e, []byte(`{"type":"user","permissionMode":"auto"}`))
	if auto.PermissionMode != "auto" {
		t.Fatalf("unexpected Claude auto mode: %+v", auto)
	}
}

func TestExtractEscalationIsRequest(t *testing.T) {
	e := observe.Event{Agent: "codex", NativeType: "response_item:function_call", Kind: "tool.requested"}
	raw := []byte(`{"type":"response_item","payload":{"type":"function_call","name":"exec_command","arguments":"{\"cmd\":\"ignored\",\"sandbox_permissions\":\"require_escalated\"}"}}`)
	got := extractContext(e, raw)
	if got.Elevation != "requested" {
		t.Fatalf("unexpected evidence: %+v", got)
	}
	encoded, err := json.Marshal(got)
	if err != nil || string(encoded) != `{"elevation":"requested"}` {
		t.Fatalf("unexpected JSON encoding: %s, %v", encoded, err)
	}
}

func TestUnknownNativeModesStayExplicit(t *testing.T) {
	e := observe.Event{Agent: "codex", NativeType: "turn_context:", Kind: "session.context"}
	got := extractContext(e, []byte(`{"type":"turn_context","payload":{"approval_policy":"future-policy","sandbox_policy":{"type":"future-sandbox"}}}`))
	if got.ApprovalPolicy != "unknown" || got.Sandbox != "unknown" {
		t.Fatalf("unrecognized values must remain explicit: %+v", got)
	}
}

func TestRejectsMisplacedOrNonNativeEvidence(t *testing.T) {
	cases := []struct {
		name string
		e    observe.Event
		raw  string
	}{
		{"inherited", observe.Event{Agent: "codex", NativeType: "turn_context:", Kind: "session.context", Inherited: true}, `{"type":"turn_context","payload":{"approval_policy":"never"}}`},
		{"assistant text", observe.Event{Agent: "codex", NativeType: "message", Kind: "message.assistant"}, `{"text":"approval_policy=never"}`},
		{"tool result", observe.Event{Agent: "codex", NativeType: "response_item:function_call_output", Kind: "tool.result"}, `{"output":"require_escalated"}`},
		{"wrong claude row", observe.Event{Agent: "claude", NativeType: "assistant", Kind: "message.assistant"}, `{"type":"assistant","permissionMode":"bypassPermissions"}`},
		{"arbitrary tool", observe.Event{Agent: "codex", NativeType: "response_item:function_call", Kind: "tool.requested"}, `{"type":"response_item","payload":{"type":"function_call","name":"other","arguments":"{\"sandbox_permissions\":\"require_escalated\"}"}}`},
		{"nonexact option", observe.Event{Agent: "codex", NativeType: "response_item:function_call", Kind: "tool.requested"}, `{"type":"response_item","payload":{"type":"function_call","name":"exec_command","arguments":"{\"sandbox_permissions\":\"require_escalated_extra\"}"}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := extractContext(tc.e, []byte(tc.raw)); got != (ContextEvidence{}) {
				t.Fatalf("unexpected evidence: %+v", got)
			}
		})
	}
}

func TestMalformedOrWrongShapeDoesNotExtract(t *testing.T) {
	e := observe.Event{Agent: "codex", NativeType: "turn_context:", Kind: "session.context"}
	for _, raw := range []string{`not json`, `{"type":"turn_context","payload":{"approval_policy":17}}`, `{"type":"other","payload":{"approval_policy":"never"}}`} {
		if got := extractContext(e, []byte(raw)); raw == `{"type":"turn_context","payload":{"approval_policy":17}}` {
			if got.ApprovalPolicy != "unknown" {
				t.Fatalf("malformed enum should be unknown: %+v", got)
			}
		} else if got != (ContextEvidence{}) {
			t.Fatalf("raw %q: unexpected evidence %+v", raw, got)
		}
	}
}
