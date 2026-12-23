package audit

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

const recordedClaude = `{"type":"user","sessionId":"s","message":{"role":"user","content":"Review private-module"}}
{"type":"assistant","sessionId":"s","message":{"role":"assistant","content":[{"type":"tool_use","name":"Task","id":"a","input":{"prompt":"Review private-one"}},{"type":"tool_use","name":"Agent","id":"b","input":{"prompt":"Review private-two"}}]}}
{"type":"user","sessionId":"s","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"b","is_error":true,"content":"private-error"}]}}
{"type":"user","sessionId":"s","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":"private-grant"}]}}
`

func TestReconstructParallelDelegations(t *testing.T) {
	path := auditFile(t, recordedClaude)
	for _, reveal := range []bool{false, true} {
		r, err := Reconstruct(context.Background(), "claude", path, "s", reveal)
		if err != nil || len(r.Calls) != 2 || len(r.Instructions) != 1 {
			t.Fatalf("report %+v %v", r, err)
		}
		for i, c := range r.Calls {
			if c.Request != 2+i || c.PrecedingUser != 1 || c.Result != 5-i || c.Kind != "delegation" || c.Assignment == nil || c.Assignment.Position != c.Request {
				t.Fatal(c)
			}
		}
		if r.Calls[1].Outcome != "error" || r.Calls[0].Outcome != "unknown" {
			t.Fatal(r)
		}
		raw, _ := json.Marshal(r)
		if strings.Contains(string(raw), "private-error") || strings.Contains(string(raw), "private-grant") || !reveal && strings.Contains(string(raw), "private-") {
			t.Fatal("report disclosed hidden data")
		}
		if reveal && (r.Calls[0].Assignment.Preview != "Review private-one" || r.Calls[1].Assignment.Preview != "Review private-two") {
			t.Fatal(r)
		}
	}
}

const recordedCodex = `{"type":"session_meta","payload":{"id":"s"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Check the migration"}]}}
{"type":"response_item","payload":{"type":"function_call","name":"spawn_agent","call_id":"a","arguments":"{\"message\":\"review schema\"}"}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":"a","output":"{\"agent_id\":\"private-agent\"}"}}
`

func TestReconstructCodexBoundaries(t *testing.T) {
	input := recordedCodex + `{"type":"event_msg","payload":{"type":"turn_complete"}}
{"type":"response_item","payload":{"type":"function_call","name":"spawn_agent","call_id":"b","arguments":"{}"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":"Next task"}}
{"type":"mystery","payload":{}}
{"type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"d","arguments":"{\"cmd\":\"spawn_agent\"}"}}
`
	r, err := Reconstruct(context.Background(), "codex", auditFile(t, input), "s", true)
	if err != nil || len(r.Calls) != 3 || len(r.Instructions) != 2 || len(r.Gaps) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	c := r.Calls[0]
	if c.PrecedingUser != 2 || c.Assignment == nil || c.Assignment.Preview != "review schema" || c.Result != 4 {
		t.Fatal(c)
	}
	if r.Calls[1].Kind != "delegation" || r.Calls[1].Assignment != nil || r.Calls[1].PrecedingUser != 0 || r.Calls[2].Kind != "tool" || r.Calls[2].PrecedingUser != 0 {
		t.Fatal(r)
	}
}

func TestReconstructBoundsAndSnapshot(t *testing.T) {
	input := strings.Replace(recordedCodex, "review schema", strings.Repeat("界", 250), 1)
	r, err := Reconstruct(context.Background(), "codex", auditFile(t, input), "s", true)
	if err != nil || len(r.Calls) != 1 || r.Calls[0].Assignment == nil || !r.Calls[0].Assignment.Clipped || r.Calls[0].Assignment.Preview != strings.Repeat("界", 240) {
		t.Fatalf("%+v %v", r, err)
	}
	for _, tail := range []string{"{", strings.Split(recordedCodex, "\n")[2] + "\n", strings.Split(recordedCodex, "\n")[0] + "\n"} {
		r, err = Reconstruct(context.Background(), "codex", auditFile(t, input+tail), "s", true)
		if err == nil || r.Positions != 0 || len(r.Calls) != 0 {
			t.Fatal("returned an ambiguous or partial snapshot")
		}
	}
}

func TestReconstructDoesNotPromoteInjectedOrAmbiguousObjectives(t *testing.T) {
	for _, bad := range []string{
		`"isMeta":true,`, `"isCompactSummary":true,`, `"promptSource":"system",`, `"origin":{"kind":"task-notification"},`,
	} {
		input := strings.Replace(recordedClaude, `"type":"user",`, `"type":"user",`+bad, 1)
		r, err := Reconstruct(context.Background(), "claude", auditFile(t, input), "s", true)
		if err != nil || len(r.Instructions) != 0 || len(r.Calls) != 2 || r.Calls[0].PrecedingUser != 0 {
			t.Fatalf("%+v %v", r, err)
		}
	}
	input := strings.Replace(recordedCodex, `\"message\":\"review schema\"`, `\"message\":\"review schema\",\"message\":\"publish\"`, 1)
	r, err := Reconstruct(context.Background(), "codex", auditFile(t, input), "s", true)
	if err != nil || len(r.Calls) != 1 || r.Calls[0].Assignment != nil {
		t.Fatalf("%+v %v", r, err)
	}
	input = strings.Replace(recordedClaude, `"id":"a"`, `"id":"x","id":"a"`, 1)
	if _, err := Reconstruct(context.Background(), "claude", auditFile(t, input), "s", true); err == nil {
		t.Fatal("duplicate ID field accepted")
	}
}

func TestReconstructChildPromptIsNotUserAuthority(t *testing.T) {
	input := strings.Replace(recordedCodex, `"id":"s"`, `"id":"s","parent_thread_id":"parent"`, 1)
	r, err := Reconstruct(context.Background(), "codex", auditFile(t, input), "s", true)
	if err != nil || len(r.Instructions) != 0 || len(r.Calls) != 1 || r.Calls[0].PrecedingUser != 0 {
		t.Fatalf("%+v %v", r, err)
	}
}
