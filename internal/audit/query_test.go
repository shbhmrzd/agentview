package audit

import (
	"context"
	"strings"
	"testing"

	"github.com/shbhmrzd/agentview/internal/investigation"
)

const queryCodex = `{"type":"session_meta","payload":{"id":"s"}}
{"type":"response_item","payload":{"type":"function_call","name":"run","call_id":"c","arguments":"{\"query\":\"secret\"}"}}
`
const queryClaude = `{"type":"assistant","sessionId":"s","message":{"role":"assistant","content":[{"type":"text","text":"secret"},{"type":"tool_use","name":"run","id":"c","input":{"query":"secret"}}]}}
{"type":"user","sessionId":"s","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"c","is_error":false,"content":"private"}]}}
`

func TestCompareQuery(t *testing.T) {
	q := []byte("secret")
	receipt := investigation.Receipt{SessionID: "s", CallID: "c", QuerySHA256: investigation.Digest(q)}
	for _, tc := range []struct{ agent, source, want string }{
		{"codex", queryCodex, "matched"},
		{"codex", strings.Replace(strings.Replace(queryCodex, `"payload":{"id":"s"}`, `"ordinal":0,"payload":{"id":"s","parent_thread_id":"root","forked_from_id":"root","subagent_history_start_ordinal":2,"source":{"subagent":{"thread_spawn":{"parent_thread_id":"root","agent_path":"/root/review"}}}}`, 1), `"type":"response_item"`, `"type":"response_item","ordinal":1`, 1), "inherited"},
		{"claude", queryClaude, "matched"},
		{"claude", strings.Replace(queryClaude, `"query":"secret"`, `"query":"secret","args":{}`, 1), "unsupported_arguments"},
		{"claude", strings.Replace(queryClaude, `"query":"secret"`, `"query":"secret "`, 1), "statement_mismatch"},
		{"claude", strings.Replace(queryClaude, `"is_error":false`, `"is_error":true`, 1), "conflicting_result"},
		{"claude", strings.Replace(queryClaude, `"type":"user"`, `"type":"user","permissionDecision":{"source":"hook","decision":"reject"}`, 1), "conflicting_result"},
		{"codex", strings.Replace(queryCodex, `\"query\"`, `\"query\":\"x\",\"query\"`, 1), "unsupported_arguments"},
		{"codex", strings.Replace(queryCodex, "function_call", "custom_tool_call", 1), "unsupported_arguments"},
	} {
		s := QuerySelection{Agent: tc.agent, Session: "s", Tool: "run", Request: 2, File: auditFile(t, tc.source)}
		got, err := CompareQuery(context.Background(), s, q, receipt)
		if err != nil || got.Status != tc.want || tc.agent == "claude" && got.Result != 3 || tc.agent == "codex" && got.Outcome != "unobserved" {
			t.Errorf("%s got %+v err %v want %s", tc.agent, got, err, tc.want)
		}
	}
}

func TestQueryBinding(t *testing.T) {
	q := []byte("secret")
	s := QuerySelection{Agent: "codex", Session: "s", Tool: "run", Request: 2, File: auditFile(t, queryCodex)}
	r := investigation.Receipt{SessionID: "s", CallID: "c", QuerySHA256: investigation.Digest(q)}
	check := func(want string) {
		t.Helper()
		got, err := CompareQuery(context.Background(), s, q, r)
		if err != nil || got.Status != want {
			t.Fatalf("%+v %v, want %s", got, err, want)
		}
	}
	s.Request = 1
	check("not_request")
	s.Request = 9
	check("request_not_found")
	s.Request = 2
	s.Tool = "other"
	check("tool_mismatch")
	s.Tool = "run"
	r.SessionID = "other"
	check("identity_mismatch")
	r.SessionID = "s"
	r.CallID = "other"
	check("identity_mismatch")
	r.CallID = ""
	check("missing_binding")
	r.CallID = "c"
	r.QuerySHA256 = "other"
	check("receipt_query_mismatch")
	r.QuerySHA256 = investigation.Digest(q)
	for _, raw := range []string{queryCodex + strings.SplitN(queryCodex, "\n", 2)[1], strings.TrimSpace(queryCodex), strings.Replace(queryCodex, `"id":"s"`, `"id":"other"`, 1)} {
		s.File = auditFile(t, raw)
		if v, err := CompareQuery(context.Background(), s, q, r); err == nil || v.Status != "" {
			t.Fatalf("accepted unstable or ambiguous input %+v", v)
		}
	}
}
