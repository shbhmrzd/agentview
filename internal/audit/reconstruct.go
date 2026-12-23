package audit

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/shbhmrzd/agentview/internal/observe"
)

// A candidate is user-role text observed near a request, never an authenticated grant.
type Candidate struct {
	Position int    `json:"position"`
	Preview  string `json:"preview,omitempty"`
	Clipped  bool   `json:"clipped,omitempty"`
}

type RecordedCall struct {
	Request       int        `json:"request"`
	PrecedingUser int        `json:"preceding_user,omitempty"`
	Kind          string     `json:"kind"`
	Assignment    *Candidate `json:"assignment,omitempty"`
	Result        int        `json:"result,omitempty"`
	Outcome       string     `json:"outcome"`
}

type Reconstruction struct {
	Version      int            `json:"version"`
	Positions    int            `json:"positions"`
	Gaps         []int          `json:"gaps"`
	Instructions []Candidate    `json:"instructions"`
	Calls        []RecordedCall `json:"calls"`
}

type reconstructionReader struct {
	report  Reconstruction
	reveal  bool
	anchor  int
	turn    string
	pending map[string]int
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
	r.anchor = 0
	r.turn = ""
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
		if e.NativeType == "event_msg:raw_response_completed" || e.NativeType == "denial-counts" {
			continue
		}
		if e.UninterpretedRecord() || e.Kind == "context.compacted" {
			r.report.Gaps = append(r.report.Gaps, pos)
			r.boundary()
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
		case "message.user":
			// One candidate per native message. A child can receive an assignment
			// through a user-role message, which cannot establish who requested it.
			if i != 0 || e.AgentContext.ParentThreadID != "" || e.AgentContext.AgentID != "" || e.AgentContext.SubagentKind != "" {
				continue
			}
			obj := extractObjective(e, raw)
			if obj.Kind == "user" {
				r.anchor = 0
				if c := r.candidate(pos, obj.Text); c != nil {
					r.report.Instructions = append(r.report.Instructions, *c)
					r.anchor = pos
				}
			}
		case "tool.requested":
			call := RecordedCall{Request: pos, PrecedingUser: r.anchor, Kind: "tool", Outcome: "unobserved"}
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
