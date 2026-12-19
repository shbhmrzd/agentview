package observe

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type grokDecoder struct{ decoderState }

func grokInfo() AdapterInfo {
	a := jsonlInfo("grok")
	a.Capabilities.History = "partial"
	a.Capabilities.Usage = "partial"
	return a
}

// The disk protocol discriminates private thought chunks from visible text.
// Read exact keys and reject duplicate discriminants instead of letting a
// second key (or a case variant) replace the original in a Go struct.
type grokFields map[string]json.RawMessage

func grokObject(raw []byte) grokFields {
	if !json.Valid(raw) {
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return nil
	}
	f := grokFields{}
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		var value json.RawMessage
		if err != nil || !ok || f[name] != nil || len(f) >= 128 || d.Decode(&value) != nil {
			return nil
		}
		f[name] = value
	}
	return f
}

func (f grokFields) str(key string) string {
	var s string
	_ = json.Unmarshal(f[key], &s)
	return s
}

func (f grokFields) id(key string) string {
	s := f.str(key)
	if len(s) > 1024 || strings.TrimSpace(s) == "" || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return ""
	}
	return s
}

func (n *grokDecoder) Decode(r Record, base Event) []Event {
	return []Event{n.update(r.Data, base)}
}

// updates.jsonl is a physical append log. A fork rewrites params.sessionId
// and the envelope timestamp, but copies the original event IDs. A rewind
// leaves prior bytes in place. See docs/grok.md for pinned wire contracts.
func (n *grokDecoder) update(raw []byte, e Event) Event {
	row := grokObject(raw)
	method := row.str("method")
	if method != "session/update" && method != "_x.ai/session/update" {
		if method == "" {
			return invalid(e)
		}
		return unsupported(e)
	}
	p := grokObject(row["params"])
	u := grokObject(p["update"])
	session, typ := p.id("sessionId"), u.id("sessionUpdate")
	if session == "" || typ == "" {
		return invalid(e)
	}
	e.NativeType = method + ":" + typ
	if n.sessionID != "" && session != n.sessionID {
		e.Kind, e.Detail = "record.invalid", "Conflicting session IDs in one source generation. Content omitted."
		e.SessionID = ""
		return e
	}
	n.sessionID, e.SessionID = session, session
	if stamp := row["timestamp"]; stamp != nil {
		seconds, err := strconv.ParseUint(string(stamp), 10, 64)
		switch {
		case err != nil || seconds > 253402300799:
			e.TimeStatus = "invalid"
		case seconds > 0:
			setTimestamp(&e, time.Unix(int64(seconds), 0).UTC().Format(time.RFC3339))
		}
	}
	meta := grokObject(p["_meta"])
	if p["_meta"] != nil && string(p["_meta"]) != "null" && meta == nil {
		return invalid(e)
	}
	e.NativeID, e.TurnID = meta.id("eventId"), meta.id("promptId")
	if replay := meta["isReplay"]; replay != nil {
		switch string(replay) {
		case "true":
			e.Kind, e.Detail = "record.replay", "Provider marked this record as replayed. Content omitted and pairing interrupted."
			return e
		case "false":
		default:
			return invalid(e)
		}
	}
	split := strings.LastIndexByte(e.NativeID, '-')
	if split > 0 {
		if _, err := strconv.ParseUint(e.NativeID[split+1:], 10, 64); err != nil {
			split = -1
		}
	}
	switch {
	case split <= 0:
		e.EvidenceGap = "Event origin unavailable. This physical record may be copied history."
	case e.NativeID[:split] != session:
		e.Kind = "record.origin_mismatch"
		e.Detail = "Event ID belongs to another session. Possible inherited history omitted."
		return e
	}
	if method == "_x.ai/session/update" {
		return grokExtension(e, u, typ)
	}
	switch typ {
	case "user_message_chunk", "agent_message_chunk":
		text, ok := grokText(u["content"])
		if !ok {
			return unsupported(e)
		}
		e.Kind = "message.assistant"
		if typ == "user_message_chunk" {
			e.Kind = "message.user"
			if strings.Contains(text, "<fork-context>") || strings.Contains(text, "<resume-context>") {
				e.Kind, e.Detail = "record.context", "Injected fork or resume context may be present. Chunk omitted."
				return e
			}
		}
		e.MessageID = u.id("messageId")
		n.content(&e, text)
	case "agent_thought_chunk":
		return ignored(e)
	case "tool_call", "tool_call_update":
		return n.tool(e, u, typ)
	case "usage_update":
		used, err := strconv.ParseUint(string(u["used"]), 10, 64)
		size, sizeErr := strconv.ParseUint(string(u["size"]), 10, 64)
		if err != nil || sizeErr != nil {
			return invalid(e)
		}
		e.Kind = "usage.snapshot"
		e.Detail = fmt.Sprintf("Reported context usage: %d of %d tokens. No consumption total inferred.", used, size)
	default:
		return unsupported(e)
	}
	return e
}

func grokText(raw []byte) (string, bool) {
	f := grokObject(raw)
	if f.str("type") != "text" || (f["annotations"] != nil && string(f["annotations"]) != "null") {
		return "", false
	}
	var text *string
	if json.Unmarshal(f["text"], &text) != nil || text == nil {
		return "", false
	}
	return *text, true
}

func (n *grokDecoder) tool(e Event, u grokFields, typ string) Event {
	e.ToolCallID = u.id("toolCallId")
	if e.ToolCallID == "" {
		return invalid(e)
	}
	outer := grokObject(u["_meta"])
	meta := grokObject(outer["x.ai/tool"])
	// Reject ambiguous metadata, including duplicate discriminants.
	if (u["_meta"] != nil && string(u["_meta"]) != "null" && outer == nil) ||
		(outer["x.ai/tool"] != nil && meta == nil) {
		return invalid(e)
	}
	for _, kind := range []string{u.str("kind"), meta.str("kind")} {
		if kind == "think" || kind == "plan" {
			e.Kind, e.Detail = "record.private", "Private tool activity omitted."
			return e
		}
	}
	// A title may be a command line or file path. It is not a tool name.
	if string(meta["version"]) == "1" {
		e.ToolName = meta.id("name")
	}
	status := u.str("status")
	if status == "" && u["status"] != nil && string(u["status"]) != "null" {
		return invalid(e)
	}
	switch status {
	case "", "pending", "in_progress":
		if typ == "tool_call" {
			if u.str("title") == "" {
				return invalid(e)
			}
			e.Kind = "tool.requested"
		} else {
			e.Kind = "tool.updated"
			e.Detail = "Tool update only. No terminal result recorded here."
		}
		if status != "" {
			e.Detail = "Recorded tool status: " + status + "."
		}
		if typ == "tool_call" && n.includeContent && e.ToolName != "" {
			field := map[string]string{"read": "path", "execute": "command"}[meta.str("kind")]
			input := grokObject(u["rawInput"])
			if field != "" && input.str(field) != "" {
				projected, _ := json.Marshal(map[string]string{field: input.str(field)})
				n.content(&e, string(projected))
				e.ContentClipped = len(input) > 1
			}
		}
	case "completed", "failed":
		// A pre-collapsed terminal ToolCall could reuse a pending ID. Never
		// manufacture two events or match it to a different pending request.
		if typ != "tool_call_update" {
			return unsupported(e)
		}
		e.Kind = "tool.result"
		failed := status == "failed"
		e.IsError = &failed
		e.Outcome = flagOutcome(e.IsError)
		e.Outcome.Basis, e.Outcome.NativeStatus = "acp_tool_status", status
		// Only one visible text block. Raw output, diffs and other attachments
		// have no general privacy-safe projection.
		if n.includeContent {
			blocks := json.NewDecoder(bytes.NewReader(u["content"]))
			var first json.RawMessage
			if start, err := blocks.Token(); err == nil && start == json.Delim('[') && blocks.More() && blocks.Decode(&first) == nil && !blocks.More() {
				block := grokObject(first)
				if text, ok := grokText(block["content"]); ok && block.str("type") == "content" {
					n.content(&e, text)
				}
			}
			if !e.ContentCaptured {
				e.Detail = "No supported single text result available."
			}
		}
	default:
		return unsupported(e)
	}
	return e
}

func grokExtension(e Event, u grokFields, typ string) Event {
	switch typ {
	case "rewind_marker":
		target, err := strconv.ParseUint(string(u["target_prompt_index"]), 10, 64)
		if err != nil {
			return invalid(e)
		}
		// A record gap interrupts pending requests and following replies. Do
		// not pretend earlier observations describe the current replay branch.
		e.Kind = "record.rewind"
		e.Detail = fmt.Sprintf("Rewind to prompt index %d. Earlier records may be discarded history. Pairing interrupted.", target)
	case "compaction_checkpoint":
		e.Kind, e.Detail = "context.compacted", "Compaction checkpoint recorded. No sidecar read."
	case "reasoning_completed":
		return ignored(e)
	case "turn_completed":
		e.Kind, e.TurnID = "turn.ended", u.id("prompt_id")
		if e.TurnID == "" || u.str("stop_reason") == "" {
			return invalid(e)
		}
		if raw := u["usage"]; raw != nil && string(raw) != "null" {
			var counts struct {
				Input     *int64 `json:"inputTokens"`
				Output    *int64 `json:"outputTokens"`
				Cached    *int64 `json:"cachedReadTokens"`
				Created   *int64 `json:"cacheCreationTokens"`
				Reasoning *int64 `json:"reasoningTokens"`
				Total     *int64 `json:"totalTokens"`
				Partial   bool   `json:"usageIsIncomplete"`
			}
			err := json.Unmarshal(raw, &counts)
			usage := &TokenUsage{Input: counts.Input, Output: counts.Output, Cached: counts.Cached, CacheWrite: counts.Created, Reasoning: counts.Reasoning, Total: counts.Total}
			if err != nil || !usage.valid() {
				e.Detail = "Turn usage unavailable or invalid."
			} else {
				e.Usage, e.UsageBasis = usage, "grok_prompt_totals"
				if counts.Partial {
					e.UsageBasis = "grok_prompt_partial"
				}
			}
		}
	default:
		return unsupported(e)
	}
	return e
}
