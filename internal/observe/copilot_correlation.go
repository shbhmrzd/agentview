package observe

import (
	"crypto/sha256"
	"strings"
)

// The reader's seen set and retention limits are shared by all participants.
// SessionKey is a digest. Copilot IDs reject control characters, including NUL.
func copilotCallKey(e *Event) [32]byte {
	return sha256.Sum256([]byte(e.SessionKey + "\x00" + e.NativeAgentID + "\x00" + e.ToolCallID))
}

// Keep only paired result IDs, never a child transcript or a per-agent cache.
type copilotResult struct {
	participant [32]byte
	id, turn    string
}

func (r copilotResult) charge() int64 { return int64(128 + len(r.id) + len(r.turn)) }

func (c *CallTracker) copilotResult(e *Event, startTurn string) {
	if e.Call.Status != "paired" {
		c.takeCopilotResults(e, false)
		return
	}
	r := copilotResult{participant: sha256.Sum256([]byte(e.NativeAgentID)), id: e.ToolCallID, turn: e.TurnID}
	if r.turn == "" {
		r.turn = e.Call.Request.TurnID
	}
	if r.turn == "" {
		r.turn = startTurn
	}
	if len(c.copilotResults) >= maxPendingCalls || !c.reserve(r.charge()) {
		e.EvidenceGap = "Result omitted from follow-up by the shared correlation budget"
		return
	}
	r.id, r.turn = strings.Clone(r.id), strings.Clone(r.turn)
	c.copilotResults = append(c.copilotResults, r)
	c.resultCharge += r.charge()
}

func conflictingTurns(a, b string) bool { return a != "" && b != "" && a != b }

func (c *CallTracker) takeCopilotResults(e *Event, attach bool) {
	participant := sha256.Sum256([]byte(e.NativeAgentID))
	keep := c.copilotResults[:0]
	for _, r := range c.copilotResults {
		if r.participant != participant {
			keep = append(keep, r)
			continue
		}
		if attach && !conflictingTurns(r.turn, e.TurnID) {
			e.PrecedingCalls = append(e.PrecedingCalls, r.id)
		}
		c.release(r.charge())
		c.resultCharge -= r.charge()
	}
	clear(c.copilotResults[len(keep):])
	c.copilotResults = keep
}

// Returns true for events that must not enter the single-participant queue.
// A gap or checkpoint can hide changes to any participant. A user/turn
// boundary, in contrast, is scoped to the emitting participant.
func (c *CallTracker) copilotBoundary(e *Event) bool {
	if e.UninterpretedRecord() || e.CheckpointReplay != nil && *e.CheckpointReplay ||
		e.SessionKey == "" || e.Kind == "session.metadata" || (e.Kind == "session.context" && e.NativeType == "session.resume") {
		c.interruptPending()
		if e.Kind == "tool.requested" || e.Kind == "tool.result" {
			e.Call = &CallEvidence{Status: "missing", Detail: "No verified session or this is a replay checkpoint"}
		}
		return true
	}
	switch e.Kind {
	case "message.user", "turn.started", "turn.ended":
		c.takeCopilotResults(e, false)
		for key, p := range c.pending {
			if p.request.NativeAgentID == e.NativeAgentID {
				c.remove(key)
				c.seen[key] = "interrupted"
			}
		}
	case "record.ignored":
		if e.NativeType == "assistant.message" {
			c.takeCopilotResults(e, false)
		}
	case "message.assistant":
		c.takeCopilotResults(e, true)
	case "tool.requested":
		// An assistant message containing only tool requests is a boundary
		// too. A later text message is no longer the next assistant message.
		c.takeCopilotResults(e, false)
		return false
	case "tool.started", "tool.result":
		c.copilotExecution(e)
		return e.Kind == "tool.started"
	}
	return true
}

func (c *CallTracker) copilotExecution(e *Event) {
	key := copilotCallKey(e)
	pending, exists := c.pending[key]
	if !exists {
		// Start is not a request. A later request reusing its ID cannot
		// establish which action a subsequent completion belonged to.
		if e.Kind == "tool.started" {
			if _, seen := c.seen[key]; !seen {
				c.remember(key)
			}
		}
		return
	}
	mismatch := conflictingTurns(pending.request.TurnID, e.TurnID) || conflictingTurns(pending.startTurn, e.TurnID)
	if e.Kind == "tool.started" {
		mismatch = mismatch || pending.started || e.ToolName != pending.request.ToolName
	}
	if mismatch {
		c.seen[key] = "ambiguous"
		c.remove(key)
		e.EvidenceGap = "Conflicting execution evidence for this participant and call ID"
		return
	}
	if e.Kind != "tool.started" {
		return
	}
	charge := int64(len(e.TurnID))
	if !c.reserve(charge) {
		c.seen[key] = "evicted"
		c.remove(key)
		return
	}
	pending.started, pending.startTurn = true, e.TurnID
	pending.charge += charge
	c.pending[key] = pending
}
