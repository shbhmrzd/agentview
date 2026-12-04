package dashboard

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func outlineFixture(t *testing.T, agent, data string, capture bool) (*Server, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "rollout-example.jsonl")
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := NewServer(Options{Roots: []Root{{Agent: agent, Path: root}}, IncludeContent: capture, Poll: time.Second, MaxRecordBytes: 8192}, "127.0.0.1:7433")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	s.Store.Apply(observe.Event{Agent: agent, Source: observe.Source{Path: path, Generation: 1}})
	return s, path
}

func outlineRequest(t *testing.T, s *Server, query string, status int) historyPage {
	t.Helper()
	r := httptest.NewRequest("GET", "http://"+s.authority+"/api/history?id="+s.Store.Snapshot().Sessions[0].ID+"&"+query, nil)
	r.Header.Set("Authorization", "Bearer "+s.token)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("status %d, want %d: %s", w.Code, status, w.Body.String())
	}
	var page historyPage
	if status == 200 {
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
	}
	return page
}

func TestPromptOutlineJumpsToExactOccurrenceAndContinues(t *testing.T) {
	message := func(role, text string) string {
		return `{"type":"response_item","payload":{"type":"message","role":"` + role + `","content":"` + text + `"}}` + "\n"
	}
	repeat := message("user", "Check the changes")
	reply := message("assistant", "progress")
	first := `{"type":"session_meta","payload":{"id":"run","subagent_history_start_ordinal":8}}` + "\n" +
		`{"type":"response_item","ordinal":3,"payload":{"type":"message","role":"user","content":"inherited"}}` + "\n" +
		message("user", "<environment_context>bootstrap") + repeat
	call := `{"type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"call","arguments":"earlier request"}}` + "\n"
	result := `{"type":"response_item","payload":{"type":"function_call_output","call_id":"call","output":"later result"}}` + "\n"
	data := first + strings.Repeat(reply, 5100) + call + repeat + result + strings.Repeat(reply, 220)
	s, _ := outlineFixture(t, "codex", data, true)
	page := outlineRequest(t, s, "kind=prompts", 200)
	entries := page.Events
	for page.Next != "" {
		page = outlineRequest(t, s, "cursor="+page.Next, 200)
		entries = append(entries, page.Events...)
	}
	if len(entries) != 2 || entries[0].Content != "Check the changes" || entries[1].Content != entries[0].Content || entries[1].PromptAnchor == "" || entries[0].PromptAnchor == entries[1].PromptAnchor {
		t.Fatalf("incorrect outline: %+v", entries)
	}
	anchor := entries[1].PromptAnchor
	page = outlineRequest(t, s, "anchor="+anchor, 200)
	if len(page.Events) != 0 || !page.Searching || page.Next == "" {
		t.Fatal("jump must scan the earlier pages without displaying unrelated records")
	}
	for len(page.Events) == 0 && page.Next != "" {
		page = outlineRequest(t, s, "cursor="+page.Next, 200)
	}
	if page.Searching || page.Query.Anchor != anchor || len(page.Events) < 2 || page.Events[0].PromptAnchor != anchor || page.Events[1].Request == nil || page.Events[1].Request.Content != "earlier request" {
		t.Fatal("jump lost the exact target, surrounding history or previous tool-call context")
	}
	page = outlineRequest(t, s, "cursor="+page.Next, 200)
	if page.Query.Anchor != anchor || page.Searching || len(page.Events) == 0 || page.Events[0].Content != "progress" {
		t.Fatal("ordinary history did not continue after the jump")
	}
}

func TestPromptOutlineRejectsChangedRecordAndHidesGeneratedClaudeMessages(t *testing.T) {
	data := strings.Join([]string{
		`{"type":"user","isMeta":true,"message":{"content":"metadata"}}`,
		`{"type":"user","isCompactSummary":true,"message":{"content":"generated summary"}}`,
		`{"type":"user","promptSource":"system","message":{"content":"background notification"}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"call","content":"tool output"}]}}`,
		`{"type":"user","message":{"content":[{"type":"text","text":"A real prompt"},{"type":"text","text":"More details"}]}}`,
	}, "\n") + "\n"
	s, path := outlineFixture(t, "claude", data, true)
	outline := outlineRequest(t, s, "kind=prompts", 200)
	if len(outline.Events) != 1 || outline.Events[0].Content != "A real prompt" {
		t.Fatalf("unexpected Claude prompts: %+v", outline.Events)
	}
	query := "anchor=" + outline.Events[0].PromptAnchor
	page := outlineRequest(t, s, query, 200)
	if len(page.Events) != 2 || page.Events[1].Content != "More details" {
		t.Fatal("multi-block user prompt did not open in full")
	}
	// The displayed label and byte range are identical after this rewrite.
	if err := os.WriteFile(path, []byte(strings.Replace(data, "More details", "New details!", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	outlineRequest(t, s, query, 409)
	hidden, _ := outlineFixture(t, "claude", data, false)
	outlineRequest(t, hidden, "kind=prompts", 400)
	outlineRequest(t, hidden, query, 400)
}

func TestFailureOutlineJumpsAcrossPagesToExactEvidence(t *testing.T) {
	prompt := `{"type":"response_item","payload":{"type":"message","role":"user","content":"Review the changes"}}` + "\n"
	ignored := `{"type":"response_item","payload":{"type":"reasoning"}}` + "\n"
	call := func(id, tool, cmd string) string {
		args, _ := json.Marshal(map[string]string{"cmd": cmd, "workdir": "/recorded/project"})
		record, _ := json.Marshal(map[string]any{"type": "response_item", "payload": map[string]string{"type": "function_call", "name": tool, "call_id": id, "arguments": string(args)}})
		return string(record) + "\n"
	}
	result := func(id, output string) string {
		record, _ := json.Marshal(map[string]any{"type": "response_item", "payload": map[string]string{"type": "function_call_output", "call_id": id, "output": output}})
		return string(record) + "\n"
	}
	secret := "private raw failure output"
	fail := "Process exited with code 3\nOutput:\n" + secret
	data := prompt + call("a", "exec_command", "go test") + result("a", fail) +
		call("ok", "exec_command", "go test") + result("ok", "Process exited with code 0\nOutput:\nFAIL") +
		call("unknown", "exec_command", "go test") + result("unknown", "tests failed") +
		call("outer", "functions.exec", "unexecuted args") + result("outer", "Script completed\nProcess exited with code 1") +
		prompt + strings.Repeat(ignored, 5100) + call("b", "exec_command", "go test") + result("b", fail) +
		call("wrapper", "functions.exec", "not a shell command") + result("wrapper", "Script failed\n"+secret)
	s, _ := outlineFixture(t, "codex", data, true)
	page := outlineRequest(t, s, "kind=outline", 200)
	if page.Next == "" {
		t.Fatal("expected a cursor between the second prompt and its failure")
	}
	events := page.Events
	for page.Next != "" {
		page = outlineRequest(t, s, "cursor="+page.Next, 200)
		events = append(events, page.Events...)
	}
	if len(events) != 5 || events[0].PromptAnchor == "" || events[2].PromptAnchor == "" || events[0].PromptAnchor == events[2].PromptAnchor {
		t.Fatalf("unexpected outline: %+v", events)
	}
	for _, i := range []int{1, 3} {
		item := events[i]
		if item.Kind != "tool.result" || !item.Error || item.Tool != "exec_command" || item.Content != "go test" || item.Workdir != "/recorded/project" || item.FailureAnchor == "" || item.PromptAnchor != "" || item.ParentPromptAnchor != events[i-1].PromptAnchor || item.Outcome == nil || item.Outcome.ExitCode == nil || *item.Outcome.ExitCode != 3 || item.Request != nil {
			t.Fatalf("wrong failure summary at %d: %+v", i, item)
		}
	}
	if item := events[4]; item.Tool != "functions.exec" || item.Content != "" || item.Workdir != "" || item.FailureAnchor == "" || item.ParentPromptAnchor != events[2].PromptAnchor {
		t.Fatalf("outer script is a failed tool, but its arguments are not a shell invocation: %+v", item)
	}
	anchor := events[3].FailureAnchor
	if anchor == events[1].FailureAnchor {
		t.Fatal("duplicate failure labels must preserve occurrence identity")
	}
	page = outlineRequest(t, s, "anchor="+anchor, 200)
	if len(page.Events) != 0 || !page.Searching || page.Next == "" {
		t.Fatal("jump returned an earlier result")
	}
	for page.Next != "" && len(page.Events) == 0 {
		page = outlineRequest(t, s, "cursor="+page.Next, 200)
	}
	if len(page.Events) < 2 || page.Events[0].FailureAnchor != anchor || page.Events[0].CallID != "b" || page.Events[0].Content != fail || page.Events[0].Request == nil || !page.Events[0].Error || page.Events[1].CallID != "wrapper" {
		t.Fatalf("jump did not restore raw evidence and surrounding history: %+v", page.Events)
	}
	// Replacing just the paired request at the same offset must invalidate a
	// failure jump even when the result bytes and position are identical.
	original := prompt + call("b", "exec_command", "go test") + result("b", fail)
	revised, path := outlineFixture(t, "codex", original, true)
	pair := outlineRequest(t, revised, "kind=outline", 200).Events
	if len(pair) != 2 || pair[1].FailureAnchor == "" {
		t.Fatal("expected a paired failure")
	}
	if err := os.WriteFile(path, []byte(strings.Replace(original, "go test", "go list", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	outlineRequest(t, revised, "anchor="+pair[1].FailureAnchor, 409)
}

func TestFailureOutlineLeavesGapsAndUnpairedResultsUnattributed(t *testing.T) {
	result := func(id string) string {
		return `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"` + id + `","is_error":true,"content":"private result"}]}}` + "\n"
	}
	call := func(id string) string {
		return `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","id":"` + id + `","input":{"command":"go test","description":"private description"}}]}}` + "\n"
	}
	prompt := `{"type":"user","message":{"content":"Run checks"}}` + "\n"
	data := result("orphan") + prompt + call("ambiguous") + call("ambiguous") + result("ambiguous") +
		`{"type":"unknown-record"}` + "\n" + call("known") + result("known") + prompt + result("missing") +
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"not-error","content":"error: secret"}]}}` + "\n"
	s, _ := outlineFixture(t, "claude", data, true)
	page := outlineRequest(t, s, "kind=outline", 200)
	if len(page.Events) != 6 || page.Diagnostics["record.unsupported:unknown-record"] != 1 {
		t.Fatalf("unexpected entries or diagnostic gap: %+v", page)
	}
	events := page.Events
	if events[0].ParentPromptAnchor != "" || events[0].Content != "" || events[2].ParentPromptAnchor != events[1].PromptAnchor || events[2].Content != "" || events[2].Tool != "" {
		t.Fatal("orphan or ambiguous result was attributed a shell command")
	}
	if events[3].ParentPromptAnchor != "" || events[3].Content != "go test" || events[3].Workdir != "" || events[3].Outcome == nil || events[3].Outcome.Basis != "native_is_error" || events[5].ParentPromptAnchor != events[4].PromptAnchor {
		t.Fatal("diagnostic gap or native Claude evidence was lost")
	}
	for _, row := range []Entry{events[0], events[2], events[3], events[5]} {
		if !row.Error || row.FailureAnchor == "" || row.Request != nil {
			t.Fatalf("failed result lacks evidence or leaked the request: %+v", row)
		}
	}
	legacy := outlineRequest(t, s, "kind=prompts", 200)
	if len(legacy.Events) != 2 || legacy.Events[0].PromptAnchor != events[1].PromptAnchor || legacy.Events[1].PromptAnchor != events[4].PromptAnchor {
		t.Fatal("prompt-only history changed")
	}
	hidden, _ := outlineFixture(t, "claude", data, false)
	outlineRequest(t, hidden, "kind=outline", 400)
	outlineRequest(t, hidden, "anchor="+events[2].FailureAnchor, 400)
	outlineRequest(t, s, "kind=outline&query=go", 400)
}

func TestFailureOutlineDoesNotPairAcrossSessionOrRecordGap(t *testing.T) {
	prompt := `{"type":"user","sessionId":"first","message":{"content":"Run the tests"}}` + "\n"
	request := `{"type":"assistant","sessionId":"first","message":{"content":[{"type":"tool_use","name":"Bash","id":"reused","input":{"command":"wrong command"}}]}}` + "\n"
	result := `{"type":"user","sessionId":"first","message":{"content":[{"type":"tool_result","tool_use_id":"reused","is_error":true,"content":"actual error"}]}}` + "\n"
	for _, tc := range []struct{ name, data string }{
		{"different native session", prompt + request + strings.Replace(result, "first", "second", 1)},
		{"unrecognized record", prompt + request + `{"type":"unknown-record"}` + "\n" + result},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := outlineFixture(t, "claude", tc.data, true)
			entries := outlineRequest(t, s, "kind=outline", 200).Events
			if len(entries) != 2 || !entries[1].Error || entries[1].Content != "" || entries[1].Workdir != "" || entries[1].Tool != "" || entries[1].ParentPromptAnchor != "" {
				t.Fatalf("attributed failure to unrelated evidence: %+v", entries)
			}
			jump := outlineRequest(t, s, "anchor="+entries[1].FailureAnchor, 200).Events
			if len(jump) != 1 || jump[0].Content != "actual error" || jump[0].Request != nil || !jump[0].Error || jump[0].CorrelationStatus == "paired" {
				t.Fatalf("jump restored unrelated evidence: %+v", jump)
			}
		})
	}
}
