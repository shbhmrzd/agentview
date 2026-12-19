package dashboard

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func TestHistoryOwnerChecksEveryRecord(t *testing.T) {
	child := func(id string) string {
		return strings.ReplaceAll(lookupClaude, `"sessionId":`, `"agentId":"`+id+`","sessionId":`)
	}
	const checkThenEdit = `{"type":"assistant","sessionId":"first-owner","message":{"content":[{"type":"tool_use","id":"check","name":"Bash","input":{"command":"go test ./..."}}]}}
{"type":"user","sessionId":"first-owner","message":{"content":[{"type":"tool_result","tool_use_id":"check","content":"ok","is_error":false}]}}
{"type":"assistant","sessionId":"second-owner","message":{"content":[{"type":"tool_use","id":"edit","name":"Edit","input":{"file_path":"test.go"}}]}}
{"type":"user","sessionId":"second-owner","message":{"content":[{"type":"tool_result","tool_use_id":"edit","content":"ok","is_error":false}]}}
`
	const boundary = `{"type":"session_meta","ordinal":0,"payload":{"id":"child","parent_thread_id":"parent","subagent_history_start_ordinal":2}}` + "\n"
	const inherited = `{"type":"session_meta","ordinal":1,"payload":{"id":"parent"}}` + "\n"
	for _, tc := range []struct {
		name, agent, data string
		conflict          bool
	}{
		{"one source", "codex", lookupCodex, false},
		{"hidden second owner", "codex", lookupCodex + strings.Replace(lookupMeta, "native-session", "private-owner", 1), true},
		{"missing owner", "codex", lookupRequest + lookupResult, true},
		{"explicit inherited metadata", "codex", boundary + inherited + strings.Replace(lookupRequest, `"type"`, `"ordinal":2,"type"`, 1), false},
		{"missing ownership ordinal", "codex", boundary + lookupRequest, true},
		{"check and edit in different sessions", "claude", checkThenEdit, true},
		{"one child", "claude", child("private-owner"), false},
		{"same session different children", "claude", child("private-owner") + child("second-owner"), true},
		{"missing child owner", "claude", child("private-owner") + lookupClaude, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _ := lookupFixture(t, tc.agent, tc.data, false)
			page := outlineRequest(t, s, "", 200)
			if page.OwnerConflict != tc.conflict || len(page.Events) == 0 {
				t.Fatalf("conflict %v, events %d", page.OwnerConflict, len(page.Events))
			}
			raw, err := json.Marshal(page)
			if err != nil || strings.Contains(string(raw), "private-owner") || strings.Contains(string(raw), "first-owner") {
				t.Fatal("history exposed private owner fields")
			}
		})
	}
}

func TestHistoryOwnerConflictPersistsAcrossPagesAndRetries(t *testing.T) {
	const message = `{"type":"response_item","payload":{"type":"message","role":"user","content":"message"}}` + "\n"
	page := lookupMeta + strings.Repeat(message, 199)
	s, _, _ := lookupFixture(t, "codex", page+strings.Replace(lookupMeta, "native-session", "other", 1)+strings.Repeat(message, 200), true)
	first := outlineRequest(t, s, "", 200)
	if first.OwnerConflict || first.Next == "" {
		t.Fatal("first page should have a consistent owner")
	}
	second := outlineRequest(t, s, "cursor="+first.Next, 200)
	if !second.OwnerConflict || second.Next == "" || !outlineRequest(t, s, "cursor="+first.Next, 200).OwnerConflict ||
		!outlineRequest(t, s, "cursor="+second.Next, 200).OwnerConflict {
		t.Fatal("later pages lost a hidden change of owner")
	}
	if outlineRequest(t, s, "kind=message.", 200).OwnerConflict {
		t.Fatal("ownership analysis should be limited to unfiltered reads")
	}

	s, session, _ := lookupFixture(t, "codex", page+message, true)
	first = outlineRequest(t, s, "", 200)
	s.Store.Apply(observe.Event{Agent: "codex", SessionID: "replacement", Source: observe.Source{Path: session.Path, ReaderID: session.ReaderID, Generation: session.Generation}})
	if !outlineRequest(t, s, "cursor="+first.Next, 200).OwnerConflict {
		t.Fatal("mixed the new inventory owner into an existing read")
	}
}
