package verify

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shbhmrzd/agentview/internal/observe"
)

// Use the real JSONL reader and provider decoders. No synthesized correlation
// fields or result statuses are injected into the evidence.
func handoffRead(t *testing.T, agent string, rows ...string) []observe.Event {
	t.Helper()
	path := filepath.Join(t.TempDir(), "private.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(rows, "\n")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return readHandoffFile(t, agent, path)
}

func readHandoffFile(t *testing.T, agent, path string) []observe.Event {
	t.Helper()
	events, err := ReadSource(context.Background(), agent, path, observe.DefaultMaxRecordBytes, "local")
	if err != nil {
		t.Fatal(err)
	}
	return events
}

func TestDelegationTimelineFixture(t *testing.T) {
	read := func(name string) []observe.Event {
		return readHandoffFile(t, "codex", filepath.Join("..", "..", "tests", "browser", "fixtures", "timeline", "rollout-"+name+".jsonl"))
	}
	parent, pricing, tests := read("cart"), read("pricing"), read("tests")
	// The pricing worker's exact answer was delivered despite clock skew.
	// The tests worker finished its own transcript but has no return in cart.
	got := AnalyzeDelegations(parent, [][]observe.Event{tests, pricing})
	if len(got) != 2 || got[0] != (Delegation{Request: 5, Receipt: 6, Child: 2, Return: 11, Status: "returned", Reason: "matching_terminal_answer"}) ||
		got[1] != (Delegation{Request: 7, Receipt: 8, Child: 1, Status: "acknowledged", Reason: "no_matching_return"}) {
		t.Fatalf("links %+v", got)
	}
	// Omitting a child file cannot promote a receipt or message to a return.
	for _, d := range AnalyzeDelegations(parent, nil) {
		if d.Status != "acknowledged" || d.Reason != "child_not_supplied" || d.Return != 0 || d.Child != 0 {
			t.Fatal(d)
		}
	}
}

const (
	parentMeta  = `{"type":"session_meta","payload":{"id":"parent"}}`
	childMeta   = `{"type":"session_meta","payload":{"id":"child","source":{"subagent":{"thread_spawn":{"parent_thread_id":"parent","agent_path":"/root/ch"}}}}}`
	spawnChild  = `{"type":"response_item","payload":{"type":"function_call","call_id":"secret-call","name":"functions.spawn_agent","arguments":{"message":"secret prompt"}}}`
	launchChild = `{"type":"response_item","payload":{"type":"function_call_output","call_id":"secret-call","output":{"agent_id":"child","task_name":"/root/ch"}}}`
	childAnswer = `{"type":"response_item","payload":{"type":"message","role":"assistant","content":"secret reply"}}`
	childFinal  = `{"type":"response_item","payload":{"type":"agent_message","author":"/root/ch","recipient":"/root","content":"Message Type: FINAL_ANSWER\nTask name: /root\nSender: /root/ch\nPayload:\nsecret reply"}}`
)

func TestDelegationCodexReceiptAndReturn(t *testing.T) {
	parent := handoffRead(t, "codex", parentMeta, spawnChild, launchChild, childFinal)
	child := handoffRead(t, "codex", childMeta, childAnswer, `{"type":"event_msg","payload":{"type":"turn_complete"}}`)
	got := AnalyzeDelegations(parent, [][]observe.Event{child})
	if len(got) != 1 || got[0].Status != "returned" || got[0].Return != 4 || got[0].Child != 1 {
		t.Fatalf("links %+v", got)
	}
	encoded, err := json.Marshal(got)
	if err != nil || strings.Contains(string(encoded), "secret") || strings.Contains(string(encoded), "private") || strings.Contains(string(encoded), "/root") {
		t.Fatalf("report %s, %v", encoded, err)
	}
}

func TestDelegationCodexUncertainty(t *testing.T) {
	worker := []string{childMeta, childAnswer}
	launch := []string{parentMeta, spawnChild, launchChild, childFinal}
	after := func(line string) []string {
		return append([]string{parentMeta, spawnChild, launchChild, childFinal}, line)
	}
	for _, tc := range []struct {
		name          string
		parent, child []string
		status        string
		linked        bool
	}{
		{"no receipt", launch[:2], worker, "unconfirmed", false},
		{"no return", launch[:3], worker, "acknowledged", true},
		{"message from someone else", []string{parentMeta, spawnChild, launchChild, strings.ReplaceAll(childFinal, "/root/ch", "/root/other")}, worker, "acknowledged", true},
		{"wrong parent endpoint", []string{parentMeta, spawnChild, launchChild, strings.ReplaceAll(childFinal, `"/root"`, `"/other"`)}, worker, "ambiguous", true},
		{"ordinary assistant answer", []string{parentMeta, spawnChild, launchChild, childAnswer}, worker, "acknowledged", true},
		{"early answer", []string{parentMeta, spawnChild, childFinal, launchChild}, worker, "ambiguous", true},
		{"duplicate answer", after(childFinal), worker, "ambiguous", true},
		{"child continued", launch, []string{childMeta, childAnswer, strings.Replace(childAnswer, "secret", "new", 1)}, "ambiguous", true},
		{"identical child answers", launch, []string{childMeta, childAnswer, childAnswer}, "ambiguous", true},
		{"trailing whitespace differs", launch, []string{childMeta, strings.Replace(childAnswer, "reply", "reply ", 1)}, "ambiguous", true},
		{"duplicate request", after(spawnChild), worker, "ambiguous", false},
		{"duplicate result", after(launchChild), worker, "ambiguous", false},
		{"failed launch", []string{parentMeta, spawnChild, strings.Replace(launchChild, `"output":`, `"is_error":true,"output":`, 1), childFinal}, worker, "failed", false},
		{"conflicting receipt IDs", []string{parentMeta, spawnChild, strings.Replace(launchChild, `"task_name"`, `"agentId":"other","task_name"`, 1), childFinal}, worker, "ambiguous", false},
		{"duplicate JSON key", []string{parentMeta, spawnChild, strings.Replace(launchChild, `"agent_id"`, `"agent_id":"other","agent_id"`, 1), childFinal}, worker, "ambiguous", false},
		{"path conflicts", launch, []string{strings.Replace(childMeta, "/root/ch", "/root/no", 1), childAnswer}, "ambiguous", false},
		{"unrelated transcript", launch, []string{strings.Replace(childMeta, `"parent"`, `"different"`, 1), childAnswer}, "ambiguous", false},
		{"fork", launch, []string{strings.Replace(childMeta, `"id"`, `"forked_from_id":"parent","id"`, 1), childAnswer}, "ambiguous", false},
		{"missing history", launch, []string{childMeta, `not a record`, childAnswer}, "ambiguous", false},
		{"resumed", after(`{"type":"response_item","payload":{"type":"function_call","call_id":"b","name":"collaboration.followup_task","arguments":{"target":"ch"}}}`), worker, "ambiguous", false},
		{"overlapping worker", append(launch, strings.Replace(spawnChild, "secret-call", "Y", 1), strings.Replace(launchChild, "secret-call", "Y", 1)), worker, "ambiguous", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := handoffRead(t, "codex", tc.parent...)
			c := handoffRead(t, "codex", tc.child...)
			got := AnalyzeDelegations(p, [][]observe.Event{c})
			if len(got) == 0 {
				t.Fatal("missing launch")
			}
			for _, d := range got {
				if d.Status != tc.status || (d.Child > 0) != tc.linked || d.Return != 0 {
					t.Fatalf("%+v", got)
				}
			}
		})
	}
}

func TestDelegationClaude(t *testing.T) {
	const req = `{"type":"assistant","sessionId":"main","message":{"content":[{"type":"tool_use","name":"Agent","id":"call","input":{"prompt":"review"}}]}}`
	const result = `{"type":"user","sessionId":"main","message":{"content":[{"type":"tool_result","tool_use_id":"call","content":[{"type":"text","text":"done"},{"type":"text","text":"agentId: worker"}]}]},"toolUseResult":{"agentId":"worker","status":"completed","content":[{"type":"text","text":"done"}]}}`
	const answer = `{"type":"assistant","sessionId":"main","agentId":"worker","message":{"id":"m1","usage":{"input_tokens":12,"output_tokens":2},"content":[{"type":"text","text":"done"}]}}`
	const notification = `{"type":"user","sessionId":"main","origin":{"kind":"task-notification","producer":"session-task"},"promptSource":"system","turnOrigin":"task_notification","message":{"content":"<task-notification>\n<task-id>worker</task-id>\n<tool-use-id>call</tool-use-id>\n<status>completed</status>\n<summary>Finished</summary>\n<note>A task-notification fires each time this agent stops with no live background children of its own. The user can send it another message and resume it, so the same task-id may notify more than once.</note>\n<result>done</result>\n<usage><subagent_tokens>10</subagent_tokens><tool_uses>0</tool_uses><duration_ms>20</duration_ms></usage>\n</task-notification>"}}`
	async := strings.Replace(result, "completed", "async_launched", 1)
	read := func(rows ...string) []observe.Event { return handoffRead(t, "claude", rows...) }
	child := read(answer)
	for _, tc := range []struct {
		name     string
		parent   []string
		children [][]observe.Event
		status   string
		end      int
	}{
		{"completed", []string{req, result}, [][]observe.Event{child}, "returned", 2},
		{"Task", []string{strings.Replace(req, "Agent", "Task", 1), result}, [][]observe.Event{child}, "returned", 2},
		{"child changed", []string{req, result}, [][]observe.Event{read(answer, strings.Replace(answer, "done", "other", 1))}, "ambiguous", 0},
		{"duplicate transcript", []string{req, result}, [][]observe.Event{child, child}, "ambiguous", 0},
		{"wrong session", []string{req, result}, [][]observe.Event{read(strings.Replace(answer, "main", "other", 1))}, "ambiguous", 0},
		{"receipt disagreement", []string{req, strings.Replace(result, "done", "different", 1)}, [][]observe.Event{child}, "ambiguous", 0},
		{"only async launch", []string{req, async}, [][]observe.Event{child}, "acknowledged", 0},
		{"async confirmed", []string{req, async, notification}, [][]observe.Event{child}, "returned", 3},
		{"untrusted notification", []string{req, async, strings.Replace(notification, "session-task", "other", 1)}, [][]observe.Event{child}, "acknowledged", 0},
		{"wrong notification", []string{req, async, strings.Replace(notification, "worker", "other", 1)}, [][]observe.Event{child}, "ambiguous", 0},
		{"multiple notifications", []string{req, async, notification, notification}, [][]observe.Event{child}, "ambiguous", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := AnalyzeDelegations(read(tc.parent...), tc.children)
			if len(got) != 1 || got[0].Status != tc.status || got[0].Return != tc.end {
				t.Fatalf("%+v", got)
			}
		})
	}
}

func TestDelegationSourceIntegrity(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(p, c []observe.Event)
	}{
		{"different scope", func(p, c []observe.Event) {
			for i := range c {
				c[i].Scope = "different"
			}
		}},
		{"generation changed", func(p, c []observe.Event) { c[1].Source.Generation++ }},
		{"identity changed", func(p, c []observe.Event) { c[1].SessionID = "elsewhere" }},
		{"clipped result", func(p, c []observe.Event) { p[2].ContentClipped = true }},
		{"lost parent owner", func(p, c []observe.Event) { p[0].AgentContext.ForkedFromID = "a-fork" }},
		{"reordered records", func(p, c []observe.Event) { p[2], p[3] = p[3], p[2] }},
		{"incomplete child", func(p, c []observe.Event) { c[1].PartialRecord = true }},
		{"uncaptured receipt", func(p, c []observe.Event) { p[2].ContentCaptured = false }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent := handoffRead(t, "codex", parentMeta, spawnChild, launchChild, childFinal)
			child := handoffRead(t, "codex", childMeta, childAnswer)
			tc.change(parent, child)
			got := AnalyzeDelegations(parent, [][]observe.Event{child})
			if len(got) != 1 || got[0].Status != "ambiguous" || got[0].Child != 0 || got[0].Return != 0 {
				t.Fatalf("unexpected link %+v", got)
			}
		})
	}
}

func TestDelegationExcludesInheritedWork(t *testing.T) {
	parent := handoffRead(t, "codex", parentMeta, spawnChild, launchChild, childFinal)
	child := handoffRead(t, "codex", childMeta, childAnswer)
	parent[1].Inherited = true
	if got := AnalyzeDelegations(parent, [][]observe.Event{child}); len(got) != 0 {
		t.Fatalf("counted inherited request %+v", got)
	}
	parent[1].Inherited = false
	child[1].Inherited = true
	if got := AnalyzeDelegations(parent, [][]observe.Event{child}); len(got) != 1 || got[0].Return != 0 {
		t.Fatalf("used inherited answer %+v", got)
	}
}
