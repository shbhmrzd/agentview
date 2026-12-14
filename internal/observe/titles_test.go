package observe

import (
	"testing"
	"time"
)

func TestClaudeAITitleAndAgentName(t *testing.T) {
	for _, content := range []bool{false, true} {
		n, _ := NewNormalizer("claude", content)
		e := n.Normalize(Record{Data: []byte(`{"type":"ai-title","sessionId":"s","aiTitle":"generated title"}`)}, time.Now())[0]
		if e.Kind != "session.title" || e.TitleSource != "ai" || e.ContentCaptured != content {
			t.Fatalf("ai-title: %+v", e)
		}
		if content && e.SessionTitle != "generated title" || !content && (e.SessionTitle != "" || e.Content != "") {
			t.Fatalf("ai-title content policy: %+v", e)
		}
		custom := n.Normalize(Record{Data: []byte(`{"type":"custom-title","customTitle":"mine"}`)}, time.Now())[0]
		if custom.TitleSource != "custom" {
			t.Fatalf("custom-title source: %+v", custom)
		}
		// agent-name mirrors custom-title; it is known bookkeeping, not an
		// unrecognized record type.
		name := n.Normalize(Record{Data: []byte(`{"type":"agent-name","sessionId":"s","agentName":"mine"}`)}, time.Now())[0]
		if name.Kind != "record.ignored" || name.Content != "" {
			t.Fatalf("agent-name: %+v", name)
		}
	}
}

func TestCodexNonSpawnSubagentKind(t *testing.T) {
	n, _ := NewNormalizer("codex", false)
	meta := n.Normalize(Record{Source: Source{Path: "fixture", Generation: 1}, Data: []byte(`{"type":"session_meta","payload":{"id":"child","parent_thread_id":"root","source":{"subagent":{"other":"guardian"}}}}`)}, time.Now())[0]
	if meta.AgentContext.SubagentKind != "guardian" || meta.AgentContext.ParentThreadID != "root" || meta.AgentContext.Name != "" {
		t.Fatalf("guardian child: %+v", meta.AgentContext)
	}
	n, _ = NewNormalizer("codex", false)
	spawned := n.Normalize(Record{Source: Source{Path: "fixture", Generation: 1}, Data: []byte(`{"type":"session_meta","payload":{"id":"child","source":{"subagent":{"thread_spawn":{"parent_thread_id":"root","agent_nickname":"Reviewer"}}}}}`)}, time.Now())[0]
	if spawned.AgentContext.SubagentKind != "" || spawned.AgentContext.Name != "Reviewer" {
		t.Fatalf("spawned child: %+v", spawned.AgentContext)
	}
}
