package dashboard

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func TestHistoryToolContext(t *testing.T) {
	const request = `{"type":"response_item","payload":{"type":"function_call","call_id":"c","name":"exec_command","arguments":"{}"}}`
	const result = `{"type":"response_item","payload":{"type":"function_call_output","call_id":"c","output":"ok"}}`
	const meta = `{"type":"session_meta","payload":{"id":"s","cwd":"/initial"}}`
	const turn = `{"type":"turn_context","payload":{"turn_id":"one","cwd":"/turn-one"}}`
	const claudeRequest = `{"type":"assistant","cwd":"/work","message":{"content":[{"type":"tool_use","name":"Bash","id":"c","input":{}}]}}`
	const claudeResult = `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"c","content":"ok"}]}}`
	for _, tc := range []struct {
		name, agent string
		rows, want  []string
	}{
		{"session and turn", "codex", []string{meta, request, turn, result}, []string{"/initial", "/turn-one"}},
		{"first turn", "codex", []string{meta, `{"type":"event_msg","payload":{"type":"task_started","turn_id":"one"}}`, request}, []string{"/initial"}},
		{"unidentified new turn", "codex", []string{meta, turn, `{"type":"event_msg","payload":{"type":"turn_started"}}`, request}, []string{""}},
		{"new turn", "codex", []string{meta, turn, `{"type":"event_msg","payload":{"type":"turn_started","turn_id":"two"}}`, request}, []string{""}},
		{"turn ended", "codex", []string{meta, turn, `{"type":"event_msg","payload":{"type":"task_complete"}}`, request}, []string{""}},
		{"missing cwd", "codex", []string{meta, `{"type":"turn_context","payload":{}}`, request}, []string{""}},
		{"gap", "codex", []string{meta, turn, "{", request}, []string{""}},
		{"own row only", "claude", []string{claudeRequest, claudeResult}, []string{"/work", ""}},
		{"result row", "claude", []string{claudeRequest, strings.Replace(claudeResult, `"message"`, `"cwd":"/next","message"`, 1)}, []string{"/work", "/next"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, content := range []bool{false, true} {
				n, err := observe.NewNormalizer(tc.agent, content)
				if err != nil {
					t.Fatal(err)
				}
				defer n.Close()
				h := historyRead{query: historyQuery{Kind: "tool."}}
				count := 0
				for _, row := range tc.rows {
					for _, e := range n.Normalize(observe.Record{Data: []byte(row)}, time.Time{}) {
						wire, err := json.Marshal(e)
						if err != nil || strings.Contains(string(wire), "/turn-one") || !content && e.RecordCWD != "" {
							t.Fatalf("unexpected directory outside history: %s (%v)", wire, err)
						}
						if live, _ := displayEvent(e); live.ContextCWD != "" {
							t.Fatal("context exposed in live view")
						}
						entry, ok := h.entry(e)
						if !ok {
							continue
						}
						if count >= len(tc.want) {
							t.Fatalf("unexpected tool entry: %+v", entry)
						}
						want := tc.want[count]
						if !content {
							want = ""
						}
						if entry.ContextCWD != want || entry.Request != nil && entry.Request.ContextCWD != "" {
							t.Fatalf("content=%v: want %q, got %+v", content, want, entry)
						}
						count++
					}
				}
				if count != len(tc.want) {
					t.Fatalf("got %d tools, want %d", count, len(tc.want))
				}
			}
		})
	}
}
