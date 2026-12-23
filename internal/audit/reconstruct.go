package audit

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/shbhmrzd/agentview/internal/action"
	"github.com/shbhmrzd/agentview/internal/observe"
)

// A candidate is user-role text observed near a request, never an authenticated grant.
type Candidate struct {
	Position int    `json:"position"`
	Preview  string `json:"preview,omitempty"`
	Clipped  bool   `json:"clipped,omitempty"`
}

type RecordedCall struct {
	// Only a canonical operation is public. Never serialize raw arguments or targets.
	Operation string `json:"operation,omitempty"`
	intent    action.Intent
	// EarlierUser is a navigation hint across incomplete coverage, never an attribution.
	EarlierUser   int             `json:"earlier_user_before_gap,omitempty"`
	Decision      Decision        `json:"decision"`
	Context       ContextEvidence `json:"context"`
	ContextAt     int             `json:"context_at,omitempty"`
	Tool          string          `json:"tool,omitempty"`
	Request       int             `json:"request"`
	PrecedingUser int             `json:"preceding_user,omitempty"`
	Kind          string          `json:"kind"`
	Assignment    *Candidate      `json:"assignment,omitempty"`
	Result        int             `json:"result,omitempty"`
	Outcome       string          `json:"outcome"`
}

type Reconstruction struct {
	GitHub       *GitHubEvidence `json:"github,omitempty"`
	Version      int             `json:"version"`
	Positions    int             `json:"positions"`
	Gaps         []int           `json:"gaps"`
	Instructions []Candidate     `json:"instructions"`
	Calls        []RecordedCall  `json:"calls"`
}

type reconstructionReader struct {
	report      Reconstruction
	reveal      bool
	anchor      int
	earlier     int
	turn        string
	pending     map[string]int
	context     ContextEvidence
	contextAt   int
	contextUsed bool
}

func (r *reconstructionReader) candidate(pos int, text string) *Candidate {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	c := &Candidate{Position: pos}
	if r.reveal {
		const limit = 240
		end := 0
		for i := 0; i < limit && end < len(text); i++ {
			_, n := utf8.DecodeRuneInString(text[end:])
			end += n
		}
		c.Preview = strings.Clone(text[:end])
		c.Clipped = end < len(text)
	}
	return c
}

// Reconstruct joins a single frozen transcript in native order. The existing
// session reader rejects duplicate, unmatched and cross-session tool IDs.
func Reconstruct(ctx context.Context, agent, path, session string, reveal bool) (Reconstruction, error) {
	r := reconstructionReader{
		report: Reconstruction{Version: 1, Instructions: []Candidate{}, Calls: []RecordedCall{}, Gaps: []int{}},
		reveal: reveal, pending: make(map[string]int),
	}
	src, err := readSession(ctx, agent, path, session, r.row)
	if err != nil {
		return Reconstruction{}, err
	}
	r.report.Positions = src.Positions
	return r.report, nil
}

func (r *reconstructionReader) boundary() {
	r.earlier = 0
	r.anchor = 0
	r.turn = ""
	r.context = ContextEvidence{}
	r.contextAt = 0
}

func (r *reconstructionReader) row(first int, events []observe.Event, raw []byte) error {
	if len(events) > 0 && events[0].Kind != "record.invalid" && !unambiguous(raw) {
		return errors.New("ambiguous or excessively nested transcript row")
	}
	// Bound re-decoding work for large multi-block records.
	if len(events) > 1 && len(raw) > maxAuditBytes/len(events) {
		return errors.New("multi-block row exceeds reconstruction budget")
	}
	for i, e := range events {
		pos := first + i
		if e.Inherited {
			r.boundary()
			continue
		}
		if e.Agent == "claude" && e.Kind == "record.unsupported" && e.NativeType == "mode" {
			r.context = ContextEvidence{}
			r.contextAt = 0
			continue
		}
		if bookkeeping(e) {
			continue
		}
		if e.UninterpretedRecord() || e.Kind == "context.compacted" {
			r.report.Gaps = append(r.report.Gaps, pos)
			prev := r.earlier
			if r.anchor != 0 {
				prev = r.anchor
			}
			r.boundary()
			if e.Kind != "context.compacted" && e.NativeType != "event_msg:thread_goal_updated" {
				r.earlier = prev
			}
			continue
		}
		if e.SessionID == "" {
			continue
		}
		if e.Kind == "record.ignored" && strings.HasPrefix(e.NativeType, "session_meta:") {
			return errors.New("repeated source identity prevents reconstruction")
		}
		if e.Kind == "turn.ended" || e.Kind == "turn.interrupted" || e.Kind == "turn.started" || e.TurnID != "" && r.turn != "" && r.turn != e.TurnID {
			r.boundary()
		}
		if e.TurnID != "" {
			r.turn = e.TurnID
		}
		switch e.Kind {
		case "session.context":
			r.settings(pos, e, raw)
		case "message.user":
			// One candidate per native message. A child can receive an assignment
			// through a user-role message, which cannot establish who requested it.
			if e.AgentContext.ParentThreadID != "" || e.AgentContext.AgentID != "" || e.AgentContext.SubagentKind != "" {
				continue
			}
			obj := extractObjective(e, raw)
			if obj.Kind == "user" {
				r.earlier = 0
				if e.Agent == "claude" {
					r.settings(pos, e, raw)
				} else if r.contextAt != 0 && (r.anchor > r.contextAt || r.contextUsed) {
					r.context = ContextEvidence{}
					r.contextAt = 0
				}
				r.anchor = 0
				if c := r.candidate(pos, obj.Text); c != nil {
					r.report.Instructions = append(r.report.Instructions, *c)
					r.anchor = pos
				}
			}
		case "tool.requested":
			if e.Agent == "claude" && (e.NativeType != "assistant" || !assistantRequest(raw)) {
				return errors.New("unexpected Claude tool request origin")
			}
			call := RecordedCall{EarlierUser: r.earlier, Decision: Decision{State: "unknown"}, Context: r.context, ContextAt: r.contextAt, Request: pos, PrecedingUser: r.anchor, Kind: "tool", Outcome: "unobserved"}
			call.intent = action.Recognize(e.ToolName, e.Content)
			if e.ContentClipped && call.intent.Operation != "" {
				call.intent = action.Intent{Operation: action.Unknown}
			}
			call.Operation = call.intent.Operation
			r.contextUsed = true
			if r.reveal {
				call.Tool = e.ToolName
			}
			if e.Agent == "codex" && e.ToolName == "exec_command" {
				call.Context.Elevation = extractContext(e, raw).Elevation
			}
			if e.ToolName == "Task" || e.ToolName == "Agent" || e.ToolName == "spawn_agent" || e.ToolName == "collaboration.spawn_agent" {
				if obj := extractObjective(e, raw); obj.Kind == "delegation" {
					call.Kind = "delegation"
					call.Assignment = r.candidate(pos, obj.Text)
				}
			}
			r.pending[e.ToolCallID] = len(r.report.Calls)
			r.report.Calls = append(r.report.Calls, call)
		case "tool.result":
			k, ok := r.pending[e.ToolCallID]
			if !ok {
				return errors.New("result lacks an unambiguous request")
			}
			call := &r.report.Calls[k]
			delete(r.pending, e.ToolCallID)
			call.Result = pos
			call.Decision = recordedDecision(e, raw, pos, len(events) == 1)
			call.Outcome = "unknown"
			if e.IsError != nil {
				if *e.IsError {
					call.Outcome = "error"
				} else {
					call.Outcome = "no_error_flagged"
				}
			}
		}
	}
	return nil
}

// These provider records can sit between an instruction and a request.
// Their contents never establish an objective, permission or tool outcome.
func bookkeeping(e observe.Event) bool {
	if e.Kind != "record.unsupported" {
		return false
	}
	if e.Agent == "codex" {
		switch e.NativeType {
		case "event_msg:raw_response_completed", "world_state:", "world_state", "response_item:additional_tools":
			return true
		}
	}
	if e.Agent == "claude" {
		switch e.NativeType {
		case "call-started", "api-request-route", "denial-counts", "file-history-delta", "file-history-snapshot", "pr-link", "relocated":
			return true
		case "attachment":
			switch e.NativeSubtype {
			case "total_tokens_reminder", "sandbox_instructions", "skill_listing", "mcp_instructions_delta", "compact_file_reference", "credential_org", "instructions", "model", "environment", "date", "date_change", "deferred_tools_record", "deferred_tools_delta", "silent_turn_reminder", "hook_success":
				return true
			}
		}
	}
	return false
}
