package audit

import (
	"encoding/json"
	"strings"

	"github.com/shbhmrzd/agentview/internal/observe"
)

// ContextEvidence records native configuration values without treating them as
// authorization or evidence that an operation was permitted.
type ContextEvidence struct {
	ApprovalPolicy string `json:"approval_policy,omitempty"`
	Sandbox        string `json:"sandbox,omitempty"`
	PermissionMode string `json:"permission_mode,omitempty"`
	Elevation      string `json:"elevation,omitempty"`
}

// extractContext reads only documented native configuration fields from their
// corresponding Codex or Claude records. Unsupported enum values become
// "unknown" so a newer mode cannot inherit meaning from an older one.
func extractContext(e observe.Event, raw []byte) ContextEvidence {
	if e.Inherited || len(raw) == 0 {
		return ContextEvidence{}
	}
	switch {
	case e.Agent == "codex" && e.NativeType == "turn_context:" && e.Kind == "session.context":
		var row struct {
			Type    string `json:"type"`
			Payload struct {
				ApprovalPolicy json.RawMessage `json:"approval_policy"`
				SandboxPolicy  *struct {
					Type json.RawMessage `json:"type"`
				} `json:"sandbox_policy"`
			} `json:"payload"`
		}
		if json.Unmarshal(raw, &row) != nil || row.Type != "turn_context" {
			return ContextEvidence{}
		}
		out := ContextEvidence{ApprovalPolicy: enumString(row.Payload.ApprovalPolicy, map[string]bool{
			"untrusted": true, "on-failure": true, "on-request": true, "never": true,
		})}
		if row.Payload.SandboxPolicy != nil {
			out.Sandbox = enumString(row.Payload.SandboxPolicy.Type, map[string]bool{
				"read-only": true, "workspace-write": true, "danger-full-access": true,
			})
		}
		return out
	case e.Agent == "claude" && e.NativeType == "user" && e.Kind == "message.user":
		var row struct {
			Type           string          `json:"type"`
			PermissionMode json.RawMessage `json:"permissionMode"`
		}
		if json.Unmarshal(raw, &row) != nil || row.Type != "user" {
			return ContextEvidence{}
		}
		return ContextEvidence{PermissionMode: enumString(row.PermissionMode, map[string]bool{
			"default": true, "acceptEdits": true, "plan": true, "auto": true,
			"bypassPermissions": true, "dontAsk": true,
		})}
	case e.Agent == "codex" && e.NativeType == "response_item:function_call" && e.Kind == "tool.requested":
		var row struct {
			Type    string `json:"type"`
			Payload struct {
				Type      string          `json:"type"`
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			} `json:"payload"`
		}
		if json.Unmarshal(raw, &row) != nil || row.Type != "response_item" || row.Payload.Type != "function_call" || row.Payload.Name != "exec_command" {
			return ContextEvidence{}
		}
		// Arguments are a JSON-encoded object. Inspect only the exact option;
		// command strings and all other arguments are deliberately ignored.
		var encodedArgs string
		if json.Unmarshal(row.Payload.Arguments, &encodedArgs) != nil {
			return ContextEvidence{}
		}
		var args struct {
			SandboxPermissions json.RawMessage `json:"sandbox_permissions"`
		}
		if !unambiguous([]byte(encodedArgs)) || json.Unmarshal([]byte(encodedArgs), &args) != nil {
			return ContextEvidence{}
		}
		if enumString(args.SandboxPermissions, map[string]bool{"require_escalated": true}) == "require_escalated" {
			return ContextEvidence{Elevation: "requested"}
		}
	}
	return ContextEvidence{}
}

func enumString(raw json.RawMessage, allowed map[string]bool) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var value string
	if json.Unmarshal(raw, &value) != nil || strings.TrimSpace(value) != value || value == "" {
		return "unknown"
	}
	if allowed[value] {
		return value
	}
	return "unknown"
}
