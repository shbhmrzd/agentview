package audit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/shbhmrzd/agentview/internal/investigation"
	"github.com/shbhmrzd/agentview/internal/observe"
)

// QuerySelection identifies one normalized tool request. A name alone cannot
// identify a call, and positional proximity is never a join key.
type QuerySelection struct {
	Agent, File, Session, Tool string
	Request                    int
}

type QueryRequest struct {
	Request  int    `json:"request"`
	Status   string `json:"status"`
	Result   int    `json:"result,omitempty"`
	Outcome  string `json:"outcome"`
	Decision string `json:"decision"`
}

// CompareQuery checks the declared receipt binding separately from the
// numeric review. Matching client identifiers cannot prove execution.
func CompareQuery(ctx context.Context, s QuerySelection, query []byte, run investigation.Receipt) (QueryRequest, error) {
	if s.Request < 1 || strings.TrimSpace(s.Tool) == "" || len(query) == 0 {
		return QueryRequest{}, errors.New("select a query, tool and positive request position")
	}
	r := reconstructionReader{pending: make(map[string]int)}
	out := QueryRequest{Request: s.Request, Status: "request_not_found", Outcome: "unobserved", Decision: "unknown"}
	_, err := readSession(ctx, s.Agent, s.File, s.Session, func(first int, events []observe.Event, raw []byte) error {
		if err := r.row(first, events, raw); err != nil {
			return err
		}
		i := s.Request - first
		if i < 0 || i >= len(events) {
			return nil
		}
		e := events[i]
		switch {
		case e.Inherited:
			out.Status = "inherited"
		case e.Kind != "tool.requested" || e.SessionID != s.Session:
			out.Status = "not_request"
		case e.ToolName != s.Tool:
			out.Status = "tool_mismatch"
		case run.SessionID == "" || run.CallID == "" || run.QuerySHA256 == "":
			out.Status = "missing_binding"
		case run.SessionID != s.Session || run.CallID != e.ToolCallID:
			out.Status = "identity_mismatch"
		case run.QuerySHA256 != investigation.Digest(query):
			out.Status = "receipt_query_mismatch"
		default:
			statement, ok := queryStatement(raw, e)
			switch {
			case !ok:
				out.Status = "unsupported_arguments"
			case !bytes.Equal([]byte(statement), query):
				out.Status = "statement_mismatch"
			default:
				out.Status = "matched"
			}
		}
		return nil
	})
	if err != nil {
		return QueryRequest{}, err
	}
	for _, call := range r.report.Calls {
		if call.Request != s.Request {
			continue
		}
		out.Result, out.Outcome, out.Decision = call.Result, call.Outcome, call.Decision.State
		if out.Status == "matched" && (call.Outcome == "error" || call.Decision.State == "reject" || call.Decision.State == "unresolved") {
			out.Status = "conflicting_result"
		}
		return out, nil
	}
	if out.Status == "matched" {
		return QueryRequest{}, errors.New("request could not be reconstructed")
	}
	return out, nil
}

// Re-read the exact block. Normalized display text can be clipped or
// unwrapped, and shell strings or extra arguments can change the query.
func queryStatement(raw []byte, e observe.Event) (string, bool) {
	type object = map[string]json.RawMessage
	var row, body object
	if !utf8.Valid(raw) || json.Unmarshal(raw, &row) != nil {
		return "", false
	}
	same := func(raw json.RawMessage, value string) bool {
		var text string
		return json.Unmarshal(raw, &text) == nil && text == value && !strings.ContainsRune(text, utf8.RuneError)
	}
	var input []byte
	switch e.Agent {
	case "codex":
		var args string
		if string(row["type"]) != `"response_item"` || json.Unmarshal(row["payload"], &body) != nil || string(body["type"]) != `"function_call"` || body["role"] != nil && string(body["role"]) != `"assistant"` ||
			!same(body["name"], e.ToolName) || !same(body["call_id"], e.ToolCallID) ||
			json.Unmarshal(body["arguments"], &args) != nil {
			return "", false
		}
		input = []byte(args)
	case "claude":
		var blocks []object
		i := e.Source.BlockIndex
		if string(row["type"]) != `"assistant"` || json.Unmarshal(row["message"], &body) != nil || string(body["role"]) != `"assistant"` ||
			!same(row["sessionId"], e.SessionID) || json.Unmarshal(body["content"], &blocks) != nil ||
			i < 0 || i >= len(blocks) || string(blocks[i]["type"]) != `"tool_use"` ||
			!same(blocks[i]["name"], e.ToolName) || !same(blocks[i]["id"], e.ToolCallID) {
			return "", false
		}
		input = blocks[i]["input"]
	default:
		return "", false
	}
	var params map[string]string
	if !unambiguous(input) || json.Unmarshal(input, &params) != nil || len(params) != 1 {
		return "", false
	}
	q := params["query"]
	// The JSON decoder substitutes U+FFFD for malformed surrogate escapes.
	return q, q != "" && !strings.ContainsRune(q, utf8.RuneError)
}
