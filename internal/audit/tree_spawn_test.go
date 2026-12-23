package audit

import (
	"context"
	"strings"
	"testing"
)

func TestTreeRequiresCompleteSpawnBoundary(t *testing.T) {
	const parent = `{"type":"session_meta","payload":{"id":"root"}}
{"type":"response_item","payload":{"type":"function_call_output","id":"item-only","output":"unrelated"}}
{"type":"response_item","payload":{"type":"function_call","name":"spawn_agent","call_id":"launch","arguments":"{\"task_name\":\"review\"}"}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":"launch","output":"{\"task_name\":\"/root/review\"}"}}
`
	const child = `{"type":"session_meta","ordinal":0,"payload":{"id":"child","parent_thread_id":"root","forked_from_id":"root","agent_path":"/root/review","subagent_history_start_ordinal":3,"source":{"subagent":{"thread_spawn":{"parent_thread_id":"root","agent_path":"/root/review"}}}}}
{"type":"session_meta","ordinal":1,"payload":{"id":"root"}}
{"type":"response_item","ordinal":2,"payload":{"type":"function_call","name":"Copied","call_id":"same","arguments":"{}"}}
{"type":"response_item","ordinal":3,"payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"a"},{"type":"input_text","text":"b"}]}}
{"type":"response_item","ordinal":4,"payload":{"type":"function_call","name":"Local","call_id":"same","arguments":"{}"}}
`
	run := func(t *testing.T, data string) TreeReport {
		t.Helper()
		r, err := Tree(context.Background(), "codex", auditFile(t, parent), "root", []string{auditFile(t, data)}, "", true)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := run(t, child)
	if len(r.Nodes) != 2 || len(r.Nodes[0].Gaps) != 1 || r.Nodes[0].Gaps[0] != 2 || len(r.Nodes[1].Calls) != 1 || r.Nodes[1].Calls[0].Tool != "Local" || r.Nodes[1].Calls[0].Scope.Status != "unknown" {
		t.Fatalf("expected local work only, with unrelated gap retained: %+v", r)
	}
	// Top-level and nested parent IDs must agree even without copied context.
	plain := `{"type":"session_meta","payload":{"id":"child","parent_thread_id":"root","agent_path":"/root/review","source":{"subagent":{"thread_spawn":{"parent_thread_id":"other"}}}}}` + "\n"
	if r := run(t, plain); len(r.Unlinked) != 1 {
		t.Fatal("linked conflicting parent IDs in ordinary thread")
	}
	for name, pair := range map[string][2]string{
		"invalid fork":       {`"forked_from_id":"root"`, `"forked_from_id":"elsewhere"`},
		"non-launch":         {`"thread_spawn"`, `"unknown"`},
		"conflicting author": {`"thread_spawn":{"parent_thread_id":"root"`, `"thread_spawn":{"parent_thread_id":"unknown"`},
		"conflicting path":   {`"agent_path":"/root/review"`, `"agent_path":"/root/other"`},
		"missing ordinal":    {`"ordinal":4,`, ``},
		"jump":               {`"ordinal":4`, `"ordinal":5`},
		"regression":         {`"ordinal":3`, `"ordinal":2`},
		"missing boundary":   {`"subagent_history_start_ordinal":3,`, ``},
		"past end":           {`"subagent_history_start_ordinal":3`, `"subagent_history_start_ordinal":5`},
	} {
		t.Run(name, func(t *testing.T) {
			data := strings.Replace(child, pair[0], pair[1], 1)
			if data == child {
				t.Fatal("bad fixture")
			}
			if name == "missing boundary" {
				// Remove independent blockers so only the fork evidence is tested.
				data = strings.Replace(data, `"type":"session_meta","ordinal":1`, `"type":"world_state","ordinal":1`, 1)
				data = strings.Replace(data, `"call_id":"same"`, `"call_id":"copied"`, 1)
			}
			r := run(t, data)
			if len(r.Nodes) != 1 || len(r.Unlinked) != 1 {
				t.Fatalf("unexpected child attribution: %+v", r)
			}
		})
	}
}
