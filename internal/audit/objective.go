package audit

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/shbhmrzd/agentview/internal/observe"
)

type objective struct {
	Kind string
	Text string
}

// extractObjective recovers only explicitly recorded user text or delegation
// prompts. The raw row is used to validate provider-native provenance.
func extractObjective(e observe.Event, raw []byte) objective {
	if e.Inherited || len(raw) == 0 || e.Kind == "record.invalid" || e.Kind == "record.ignored" || e.Kind == "record.unsupported" {
		return objective{}
	}
	if e.Agent == "codex" {
		return extractCodexObjective(e, raw)
	}
	if e.Agent == "claude" {
		return extractClaudeObjective(e, raw)
	}
	return objective{}
}

func extractCodexObjective(e observe.Event, raw []byte) objective {
	var row struct {
		Type    string `json:"type"`
		Payload struct {
			Type      string          `json:"type"`
			Name      string          `json:"name"`
			CallID    string          `json:"call_id"`
			Arguments json.RawMessage `json:"arguments"`
			Role      string          `json:"role"`
			Content   json.RawMessage `json:"content"`
		} `json:"payload"`
	}
	if json.Unmarshal(raw, &row) != nil {
		return objective{}
	}
	if row.Type == "response_item" && row.Payload.Type == "message" && e.Kind == "message.user" {
		if row.Payload.Role == "user" {
			return userContent(row.Payload.Content, "input_text", e.Source.BlockIndex)
		}
	}
	if row.Type != "response_item" || e.Kind != "tool.requested" || row.Payload.Type != "function_call" || !codexSpawn(row.Payload.Name) || e.ToolName != row.Payload.Name || e.ToolCallID != row.Payload.CallID {
		return objective{}
	}
	return objective{"delegation", delegatedText(row.Payload.Arguments)}
}

func codexSpawn(name string) bool {
	return name == "spawn_agent" || name == "collaboration.spawn_agent"
}

func extractClaudeObjective(e observe.Event, raw []byte) objective {
	var row struct {
		Type    string `json:"type"`
		Message struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"message"`
		IsMeta       bool   `json:"isMeta"`
		IsSummary    bool   `json:"isCompactSummary"`
		PromptSource string `json:"promptSource"`
		TurnOrigin   string `json:"turnOrigin"`
		Origin       struct {
			Kind string `json:"kind"`
		} `json:"origin"`
	}
	if json.Unmarshal(raw, &row) != nil || row.IsMeta || row.IsSummary || row.PromptSource == "system" || row.TurnOrigin == "task_notification" || row.Origin.Kind == "task-notification" {
		return objective{}
	}
	if row.Type != "user" && row.Type != "assistant" {
		return objective{}
	}
	if row.Message.Role != "" && row.Message.Role != row.Type {
		return objective{}
	}
	if row.Type == "user" && e.Kind == "message.user" {
		return userContent(row.Message.Content, "text", e.Source.BlockIndex)
	}
	var blocks []struct {
		Type string `json:"type"`

		ID    string          `json:"id"`
		Name  string          `json:"name"`
		Input json.RawMessage `json:"input"`
	}
	if json.Unmarshal(row.Message.Content, &blocks) != nil {
		return objective{}
	}
	i := e.Source.BlockIndex
	if i < 0 || i >= len(blocks) {
		return objective{}
	}
	b := blocks[i]
	if row.Type == "assistant" && e.Kind == "tool.requested" && b.Type == "tool_use" && (b.Name == "Task" || b.Name == "Agent") && b.Name == e.ToolName && b.ID == e.ToolCallID {
		return objective{"delegation", promptText(b.Input)}
	}
	return objective{}
}

func userContent(raw json.RawMessage, kind string, index int) objective {
	var text string
	if json.Unmarshal(raw, &text) != nil {
		var blocks []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(raw, &blocks) != nil {
			return objective{}
		}
		var parts []string
		first := -1
		for i, b := range blocks {
			switch b.Type {
			case kind:
				if injectedBlock(b.Text) || strings.TrimSpace(b.Text) == "" {
					continue
				}
				if first < 0 {
					first = i
				}
				parts = append(parts, b.Text)
			case "image", "input_image": // no textual instruction
			default:
				return objective{}
			}
		}
		if first != index {
			return objective{}
		}
		text = strings.Join(parts, "\n")
	}
	if injectedBlock(text) {
		return objective{}
	}
	return objective{"user", text}
}

func injectedBlock(text string) bool {
	trimmed := strings.TrimSpace(text)
	for _, prefix := range []string{"<command-name>", "<teammate-message", "<environment_context>", "<subagent_notification>", "<task-notification>", "<system-reminder>", "<local-command-", "<permissions instructions>", "# AGENTS.md instructions", "[Subagent hand-back]"} {
		if strings.HasPrefix(trimmed, prefix) {
			return true
		}
	}
	return false
}

func delegatedText(raw json.RawMessage) string {
	var encoded string
	if json.Unmarshal(raw, &encoded) != nil {
		return ""
	}
	return assignment([]byte(encoded), "message")
}

func promptText(raw json.RawMessage) string { return assignment(raw, "prompt") }

func assignment(data []byte, key string) string {
	if !unambiguous(data) {
		return ""
	}
	var input map[string]json.RawMessage
	if json.Unmarshal(data, &input) != nil || input["resume"] != nil {
		return ""
	}
	var text string
	if json.Unmarshal(input[key], &text) != nil {
		return ""
	}
	return text
}

// encoding/json accepts duplicate keys and case aliases. Reject those
// collisions before attributing an instruction or decision to a call.
func unambiguous(data []byte) bool {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var value func(int) bool
	value = func(depth int) bool {
		if depth > 64 {
			return false
		}
		t, err := d.Token()
		if err != nil {
			return false
		}
		if t != json.Delim('{') && t != json.Delim('[') {
			return true
		}
		seen := map[string]bool{}
		for d.More() {
			if t == json.Delim('{') {
				name, err := d.Token()
				k, ok := name.(string)
				k = strings.ToLower(k)
				if err != nil || !ok || seen[k] {
					return false
				}
				seen[k] = true
			}
			if !value(depth + 1) {
				return false
			}
		}
		_, err = d.Token()
		return err == nil
	}
	return json.Valid(data) && value(0)
}
