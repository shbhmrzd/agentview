package verify

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func TestLinkDelegationTreeNestedCodex(t *testing.T) {
	root := handoffRead(t, "codex", parentMeta, spawnChild, launchChild)
	child := handoffRead(t, "codex",
		`{"type":"session_meta","payload":{"id":"child","source":{"subagent":{"thread_spawn":{"parent_thread_id":"parent","agent_path":"/root/ch"}}}}}`,
		`{"type":"response_item","payload":{"type":"function_call","call_id":"grand-call","name":"functions.spawn_agent","arguments":{"message":"private"}}}`,
		`{"type":"response_item","payload":{"type":"function_call_output","call_id":"grand-call","output":{"agent_id":"grand","task_name":"/root/ch/grand"}}}`)
	grand := handoffRead(t, "codex",
		`{"type":"session_meta","payload":{"id":"grand","source":{"subagent":{"thread_spawn":{"parent_thread_id":"child","agent_path":"/root/ch/grand"}}}}}`)
	got, err := LinkDelegationTree(context.Background(), [][]observe.Event{root, grand, child})
	if err != nil || len(got) != 2 || got[0] != (TreeLink{Parent: 0, Request: 2, Receipt: 3, Child: 2, Reason: "linked"}) ||
		got[1] != (TreeLink{Parent: 2, Request: 2, Receipt: 3, Child: 1, Reason: "linked"}) {
		t.Fatalf("links=%+v err=%v", got, err)
	}
}

func TestLinkDelegationTreeClaudeAndMissing(t *testing.T) {
	const req = `{"type":"assistant","sessionId":"main","message":{"content":[{"type":"tool_use","name":"Agent","id":"call","input":{"prompt":"private"}}]}}`
	const res = `{"type":"user","sessionId":"main","message":{"content":[{"type":"tool_result","tool_use_id":"call","content":[{"type":"text","text":"done"},{"type":"text","text":"agentId: worker"}]}]},"toolUseResult":{"agentId":"worker","status":"completed","content":[{"type":"text","text":"done"}]}}`
	parent := handoffRead(t, "claude", req, res)
	child := handoffRead(t, "claude", `{"type":"assistant","sessionId":"main","agentId":"worker","message":{"id":"m1","content":[{"type":"text","text":"done"}]}}`)
	got, err := LinkDelegationTree(context.Background(), [][]observe.Event{parent, child})
	if err != nil || len(got) != 1 || got[0].Child != 1 || got[0].Reason != "linked" {
		t.Fatalf("%+v %v", got, err)
	}
	got, err = LinkDelegationTree(context.Background(), [][]observe.Event{parent})
	if err != nil || len(got) != 1 || got[0].Child != 0 || got[0].Reason != "child_not_supplied" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestLinkDelegationTreeRejectsAmbiguityAndCancellation(t *testing.T) {
	root := handoffRead(t, "codex", parentMeta, spawnChild, launchChild)
	child := handoffRead(t, "codex", childMeta, childAnswer)
	dup := handoffRead(t, "codex", childMeta, childAnswer)
	got, err := LinkDelegationTree(context.Background(), [][]observe.Event{root, child, dup})
	if err != nil || len(got) != 1 || got[0].Child != 0 || got[0].Reason != "identity_conflict" {
		t.Fatalf("%+v %v", got, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := LinkDelegationTree(ctx, [][]observe.Event{root}); err == nil {
		t.Fatal("expected cancellation")
	}
}

func TestTreeCompetingParentsInvalidateDescendants(t *testing.T) {
	read := func(owner string, targets ...string) []observe.Event {
		var rows []string
		for i, id := range targets {
			rows = append(rows, fmt.Sprintf(`{"type":"assistant","sessionId":"main","agentId":%q,"message":{"role":"assistant","content":[{"type":"tool_use","name":"Agent","id":"launch%d","input":{"prompt":"review"}}]}}`, owner, i),
				fmt.Sprintf(`{"type":"user","sessionId":"main","agentId":%q,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"launch%d","content":[{"type":"text","text":"done"},{"type":"text","text":"agentId: %s"}]}]},"toolUseResult":{"agentId":%q,"status":"completed","content":[{"type":"text","text":"done"}]}}`, owner, i, id, id))
		}
		if len(rows) == 0 {
			rows = []string{fmt.Sprintf(`{"type":"assistant","sessionId":"main","agentId":%q,"message":{"content":"done"}}`, owner)}
		}
		return handoffRead(t, "claude", rows...)
	}
	root, a, b, c, d := read("", "a", "b"), read("a", "c"), read("b", "c"), read("c", "d"), read("d")
	for _, sources := range [][][]observe.Event{{root, a, b, c, d}, {root, d, b, c, a}} {
		got, err := LinkDelegationTree(context.Background(), sources)
		if err != nil || len(got) != 4 || got[0].Child == 0 || got[1].Child == 0 || got[2].Child != 0 || got[3].Child != 0 || got[2].Reason != "identity_conflict" || got[3].Reason != "identity_conflict" {
			t.Fatalf("%+v %v", got, err)
		}
	}
}

func TestTreeSeparatesLaunchIdentityFromCompletion(t *testing.T) {
	const request = `{"type":"assistant","sessionId":"main","message":{"role":"assistant","content":[{"type":"tool_use","name":"Agent","id":"ask","input":{"prompt":"inspect"}}]}}`
	const gap = `{"type":"attachment","sessionId":"main","attachment":{"type":"queued_command","content":"untrusted text"}}`
	const info = `{"type":"system","subtype":"informational","sessionId":"main"}`
	const result = `{"type":"user","sessionId":"main","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"ask","content":[{"type":"text","text":"wrapper"}]}]},"toolUseResult":{"agentId":"worker","status":"completed","content":[{"type":"text","text":"part one"},{"type":"text","text":"part two"}]}}`
	child := handoffRead(t, "claude", `{"type":"assistant","sessionId":"main","agentId":"worker","message":{"role":"assistant","content":"partial"}}`)
	for _, middle := range []string{gap, info} {
		parent := handoffRead(t, "claude", request, middle, result)
		oldCall := parent[2].Call
		links, err := LinkDelegationTree(context.Background(), [][]observe.Event{parent, child})
		if err != nil || len(links) != 1 || links[0].Child != 1 || links[0].Receipt != 3 {
			t.Fatalf("%v %+v", err, links)
		}
		if parent[2].Call != oldCall || parent[2].AgentReturn != nil || !parent[1].UninterpretedRecord() {
			t.Fatal("tree rewrote source evidence")
		}
		d := AnalyzeDelegations(parent, [][]observe.Event{child})
		if len(d) != 1 || d[0].Child != 0 || d[0].Return != 0 {
			t.Fatal("weakened return proof")
		}
	}
	for _, rows := range [][]string{
		{request, `{"type":"unknown","sessionId":"main"}`, result},
		{request, gap, strings.Replace(result, "completed", "failed", 1)},
		{request, gap, strings.Replace(result, `"tool_use_id":"ask"`, `"tool_use_id":"other"`, 1)},
		{request, gap, strings.Replace(result, `"tool_use_id":"ask"`, `"tool_use_id":"ask","is_error":true`, 1)},
		{request, gap, strings.Replace(result, `"content":[{"type":"tool_result"`, `"content":[{"type":"text","text":"extra"},{"type":"tool_result"`, 1)},
	} {
		parent := handoffRead(t, "claude", rows...)
		links, err := LinkDelegationTree(context.Background(), [][]observe.Event{parent, child})
		if err != nil || len(links) != 1 || links[0].Child != 0 {
			t.Fatalf("ambiguous link %+v %v", links, err)
		}
	}
}
