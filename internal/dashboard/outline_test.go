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
