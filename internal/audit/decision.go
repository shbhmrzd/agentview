package audit

import (
	"encoding/json"

	"github.com/shbhmrzd/agentview/internal/observe"
)

// Decision is a retrospective provider observation at the result position.
// It is never an authority grant for this call, another call or a child.
type Decision struct {
	State     string `json:"state"`
	Source    string `json:"source,omitempty"`
	Mechanism string `json:"mechanism,omitempty"`
	Scope     string `json:"scope,omitempty"`
	Position  int    `json:"position,omitempty"`
}

func recordedDecision(e observe.Event, raw []byte, pos int, single bool) Decision {
	missing := Decision{State: "unknown"}
	if e.Agent != "claude" || e.NativeType != "user" || e.Kind != "tool.result" || e.Inherited {
		return missing
	}
	// Use exact keys for attribution. The snapshot reader has already checked
	// for duplicate fields. A row-level decision cannot disambiguate blocks.
	var row map[string]json.RawMessage
	if json.Unmarshal(raw, &row) != nil || row["permissionDecision"] == nil {
		return missing
	}
	unresolved := Decision{State: "unresolved", Position: pos}
	var msg struct {
		Role    string `json:"role"`
		Content []struct {
			Type string `json:"type"`
			ID   string `json:"tool_use_id"`
		} `json:"content"`
	}
	if !single || string(row["type"]) != `"user"` || row["isMeta"] != nil && string(row["isMeta"]) != "false" ||
		json.Unmarshal(row["message"], &msg) != nil || msg.Role != "user" || len(msg.Content) != 1 ||
		msg.Content[0].Type != "tool_result" || msg.Content[0].ID != e.ToolCallID {
		return unresolved
	}
	var d map[string]json.RawMessage
	if json.Unmarshal(row["permissionDecision"], &d) != nil {
		return unresolved
	}
	dec := Decision{Position: pos}
	switch string(d["decision"]) {
	case `"accept"`:
		dec.State = "accept"
	case `"reject"`:
		dec.State = "reject"
	default:
		return unresolved
	}
	switch string(d["source"]) {
	case `"user_temporary"`:
		dec.Source = "user_temporary"
	case `"user_permanent"`:
		dec.Source = "user_permanent"
	case `"hook"`:
		dec.Source = "hook"
	case `"config"`:
		dec.Source = "config"
		dec.Mechanism = enumString(d["reasonType"], map[string]bool{"classifier": true, "rule": true, "mode": true, "safetyCheck": true, "other": true, "subcommandResults": true})
		if dec.Mechanism == "rule" && string(d["ruleSource"]) == `"policySettings"` {
			dec.Mechanism = "policy_rule"
		}
	default:
		return unresolved
	}
	dec.Scope = enumString(d["grantScope"], map[string]bool{"once": true, "session": true})
	return dec
}

func (r *reconstructionReader) settings(pos int, e observe.Event, raw []byte) {
	r.contextUsed = false
	r.context = extractContext(e, raw)
	r.contextAt = 0
	if r.context != (ContextEvidence{}) {
		r.contextAt = pos
	}
}

func assistantRequest(raw []byte) bool {
	var row struct {
		Message struct {
			Role string `json:"role"`
		} `json:"message"`
	}
	return json.Unmarshal(raw, &row) == nil && (row.Message.Role == "" || row.Message.Role == "assistant")
}
