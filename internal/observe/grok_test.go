package observe

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestGrokPhysicalUpdates(t *testing.T) {
	for _, capture := range []bool{false, true} {
		events := fixtureEvents(t, "grok", capture)
		want := []string{"message.user", "record.ignored", "tool.requested", "tool.updated", "tool.updated", "tool.result", "message.assistant", "usage.snapshot", "turn.ended"}
		if len(events) != len(want) {
			t.Fatalf("events = %v", events)
		}
		for i, e := range events {
			if e.Kind != want[i] || e.NativeID != fmt.Sprintf("grok-session-%d", i+1) || e.SessionID != "grok-session" || e.TurnID != "p1" {
				t.Fatalf("event %d: %+v", i, e)
			}
		}
		raw, _ := json.Marshal(events)
		if strings.Contains(string(raw), "HIDDEN_") || strings.Contains(string(raw), "SYNTHETIC_REASONING") || !capture && strings.Contains(string(raw), "PRIVATE_") {
			t.Fatal("projected private fields")
		}
		req, result, reply, turn := events[2], events[5], events[6], events[8]
		if req.ToolName != "run_terminal_cmd" || req.Call.Status != "pending" || events[3].Outcome != nil || events[4].Call != nil ||
			result.Call.Status != "paired" || result.Call.Request.ID != req.ID || !result.Failed() || result.Outcome.NativeStatus != "failed" ||
			result.OccurredAt != "2025-01-01T00:00:05Z" || reply.MessageID != "msg-1" || len(reply.PrecedingCalls) != 1 || reply.PrecedingCalls[0] != "call-1" {
			t.Fatalf("tool evidence: %+v %+v %+v", req, result, reply)
		}
		if capture && (req.Content != `{"command":"PRIVATE_INPUT"}` || !req.ContentClipped || !result.Call.Request.ContentClipped || result.Content != "PRIVATE_OUTPUT FAIL" || reply.Content != "PRIVATE_REPLY") {
			t.Fatal("unexpected visible evidence")
		}
		if events[7].Usage != nil || !strings.Contains(events[7].Detail, "72 of 1024") ||
			turn.UsageBasis != "grok_prompt_totals" || *turn.Usage.Input != 80 || *turn.Usage.Cached != 20 || *turn.Usage.CacheWrite != 4 || *turn.Usage.Total != 90 {
			t.Fatal("mixed usage scopes")
		}
	}
}

func grokRead(t *testing.T) func(generation int64, session, eventID, method, update string) Event {
	t.Helper()
	n, err := NewNormalizer("grok", true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(n.Close)
	var offset int64
	return func(generation int64, session, eventID, method, update string) Event {
		line := fmt.Sprintf(`{"method":%q,"params":{"sessionId":%q,"_meta":{"eventId":%q},"update":%s}}`, method, session, eventID, update)
		offset++
		return n.Normalize(Record{Source: Source{Kind: "jsonl", Generation: generation, Offset: offset}, Data: []byte(line)}, time.Time{})[0]
	}
}

func TestGrokForkRewindAndDuplicates(t *testing.T) {
	const acp = "session/update"
	const xai = "_x.ai/session/update"
	const request = `{"sessionUpdate":"tool_call","title":"hidden","toolCallId":"c","status":"pending"}`
	const completed = `{"sessionUpdate":"tool_call_update","toolCallId":"c","status":"completed"}`
	const text = `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"copied"}}`
	const rewind = `{"sessionUpdate":"rewind_marker","target_prompt_index":0,"created_at":"2026-01-01"}`
	for _, tc := range []struct{ session, id, method, update, kind string }{
		{"s", "s-2", xai, rewind, "record.rewind"},
		{"s", "parent-id-42", acp, text, "record.origin_mismatch"},
		{"other", "other-1", acp, text, "record.invalid"},
		{"s", "s-2", acp, `{"sessionUpdate":"future_tool"}`, "record.unsupported"},
	} {
		read := grokRead(t)
		read(1, "s", "s-1", acp, request)
		gap := read(1, tc.session, tc.id, tc.method, tc.update)
		if gap.Kind != tc.kind || gap.ContentCaptured || !gap.UninterpretedRecord() {
			t.Fatalf("missing gap: %+v", gap)
		}
		if e := read(1, "s", "s-3", acp, completed); e.Call.Status == "paired" || e.Call.Request != nil {
			t.Fatalf("paired across gap: %+v", e)
		}
	}
	read := grokRead(t)
	read(1, "s", "s-1", acp, request)
	if e := read(1, "s", "s-2", acp, request); e.Call.Status != "ambiguous" {
		t.Fatalf("reused request: %+v", e)
	}
	if e := read(1, "s", "s-3", acp, completed); e.Call.Status != "ambiguous" || e.Call.Request != nil {
		t.Fatal("ambiguous result linked")
	}
	read(2, "other", "other-1", acp, request)
	if e := read(2, "other", "other-2", acp, completed); e.Call.Status != "paired" || e.Outcome.NativeStatus != "completed" || e.ContentCaptured {
		t.Fatal("bad reset or invented output")
	}
	if e := read(2, "other", "other-3", acp, completed); e.Call.Status != "duplicate_result" {
		t.Fatal("duplicate result linked")
	}
	read(2, "other", "other-4", xai, rewind)
	if e := read(2, "other", "other-5", acp, text); len(e.PrecedingCalls) > 0 {
		t.Fatal("reply crossed a rewind")
	}
}

func TestGrokPrivateUnsupportedAndIncompleteEvidence(t *testing.T) {
	read := grokRead(t)
	for _, update := range []string{
		`{"sessionUpdate":"agent_thought_chunk","sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"SECRET"}}`,
		`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","annotations":{"audience":["assistant"]},"text":"SECRET"}}`,
		`{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"<fork-context>SECRET</fork-context> request"}}`,
		`{"sessionUpdate":"tool_call","kind":"think","toolCallId":"c","title":"SECRET","rawInput":{"command":"SECRET"}}`,
		`{"sessionUpdate":"tool_call_update","toolCallId":"c","status":"finished","rawOutput":"SECRET"}`,
		`{"sessionUpdate":"tool_call_update","status":"failed","rawOutput":"SECRET"}`,
		`{"sessionUpdate":"tool_call","toolCallId":"c","title":"SECRET","status":"completed"}`,
	} {
		e := read(1, "s", "s-1", "session/update", update)
		raw, _ := json.Marshal(e)
		if !e.UninterpretedRecord() || strings.Contains(string(raw), "SECRET") || e.Outcome != nil {
			t.Fatalf("unexpected projection: %s", raw)
		}
	}
	legacy := read(1, "s", "", "session/update", `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"legacy"}}`)
	if legacy.EvidenceGap == "" || legacy.TimeStatus != "missing" || legacy.OccurredAt != "" {
		t.Fatal("invented ownership or timestamp")
	}
	partial := read(1, "s", "s-2", "_x.ai/session/update", `{"sessionUpdate":"turn_completed","prompt_id":"p","stop_reason":"cancelled","usage":{"inputTokens":0,"usageIsIncomplete":true}}`)
	if partial.UsageBasis != "grok_prompt_partial" || *partial.Usage.Input != 0 || partial.Usage.Total != nil || partial.Outcome != nil {
		t.Fatal("inferred usage or outcome")
	}
}

func TestGrokReplayInterruptsPairing(t *testing.T) {
	n, err := NewNormalizer("grok", true)
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	line := func(raw string) Event {
		return n.Normalize(Record{Source: Source{Kind: "jsonl", Generation: 1}, Data: []byte(raw)}, time.Time{})[0]
	}
	request := line(`{"method":"session/update","params":{"sessionId":"s","_meta":{"eventId":"s-1","isReplay":false},"update":{"sessionUpdate":"tool_call","title":"tool","toolCallId":"c"}}}`)
	replay := line(`{"method":"session/update","params":{"sessionId":"s","_meta":{"eventId":"s-2","isReplay":true},"update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"replayed prompt"}}}}`)
	result := line(`{"method":"session/update","params":{"sessionId":"s","_meta":{"eventId":"s-3"},"update":{"sessionUpdate":"tool_call_update","toolCallId":"c","status":"completed"}}}`)
	if request.Kind != "tool.requested" || replay.Kind != "record.replay" || replay.ContentCaptured || replay.Content != "" || result.Call.Request != nil || result.Call.Status == "paired" {
		t.Fatal("replay exposed content or joined calls across a replay boundary")
	}
}

func TestGrokResultTextRequiresVisibleUniqueRequest(t *testing.T) {
	const visible = `{"sessionUpdate":"tool_call","toolCallId":"c","title":"run","kind":"execute"}`
	const think = `{"sessionUpdate":"tool_call","toolCallId":"c","title":"hidden","kind":"think"}`
	const plan = `{"sessionUpdate":"tool_call","toolCallId":"c","title":"hidden","_meta":{"x.ai/tool":{"kind":"plan"}}}`
	const terminal = `{"sessionUpdate":"tool_call_update","toolCallId":"c","status":"completed","content":[{"type":"content","content":{"type":"text","text":"PRIVATE_RESULT"}}]}`
	for _, tc := range []struct {
		name   string
		prefix []string
	}{
		{"orphan", nil},
		{"think", []string{think}},
		{"plan", []string{plan}},
		{"top_level_plan", []string{`{"sessionUpdate":"tool_call","toolCallId":"c","title":"hidden","kind":"plan"}`}},
		{"duplicate_metadata", []string{`{"sessionUpdate":"tool_call","toolCallId":"c","title":"hidden","_meta":{"x.ai/tool":{"kind":"plan","kind":"read"}}}`}},
		{"ambiguous", []string{visible, visible}},
		{"private_then_visible", []string{think, visible}},
		{"visible_then_private", []string{visible, plan}},
		{"duplicate", []string{visible, terminal}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			read := grokRead(t)
			for i, update := range tc.prefix {
				read(1, "s", fmt.Sprintf("s-%d", i+1), "session/update", update)
			}
			e := read(1, "s", "s-4", "session/update", terminal)
			raw, err := json.Marshal(e)
			if err != nil || e.Kind != "tool.result" || e.Call == nil || e.Call.Request != nil || e.Outcome == nil || e.Outcome.NativeStatus != "completed" || e.ContentCaptured || e.Content != "" || strings.Contains(string(raw), "PRIVATE_RESULT") {
				t.Fatal("untrusted tool update leaked text or lost status")
			}
		})
	}
}

func TestGrokPrivateCallIDsUseSharedBudget(t *testing.T) {
	budget := NewEvidenceBudget(identityCharge)
	n, err := NewNormalizerWithOptions("grok", NormalizerOptions{EvidenceBudget: budget, IncludeContent: true})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 10 {
		raw := fmt.Sprintf(`{"method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"tool_call","kind":"think","title":"hidden","toolCallId":"c%d"}}}`, i)
		e := n.Normalize(Record{Source: Source{Kind: "jsonl", Generation: 1, Offset: int64(i)}, Data: []byte(raw)}, time.Time{})[0]
		if e.Kind != "record.private" || budget.Used() != identityCharge || e.ContentCaptured || len(n.calls.seen) != 1 {
			t.Fatal("hidden request escaped its bounded identity budget")
		}
	}
	n.Close()
	if budget.Used() != 0 {
		t.Fatal("private call reservations survived closing the reader")
	}
}
