package dashboard

import (
	"strings"

	"github.com/shbhmrzd/agentview/internal/observe"
)

// Keep the initial live owner private and separate from the history reader's
// own generation. Only the conflict flag leaves the server.
type historyOwner struct {
	agent, session, child, parent, reader string
	generation                            int64
}

func expectedOwner(s Session, q historyQuery) historyOwner {
	if q.active() || q.Anchor != "" || (s.Agent != "codex" && s.Agent != "claude") {
		return historyOwner{}
	}
	return historyOwner{agent: s.Agent, session: s.SessionID, child: s.Context.AgentID,
		parent: s.Context.ParentThreadID, reader: s.ReaderID, generation: s.Generation}
}

func (o historyOwner) conflict(e observe.Event, visible bool) bool {
	if o.agent == "" || e.Inherited {
		return false
	}
	if e.Agent != o.agent || e.Kind == "record.ownership_unknown" || o.session == "" ||
		(e.SessionID != "" || visible) && e.SessionID != o.session {
		return true
	}
	if o.agent == "codex" {
		// A second metadata row leaves the decoder's session unchanged.
		// Inspect its native ID even when the row itself is hidden.
		return strings.HasPrefix(e.NativeType, "session_meta:") && e.NativeID != o.session ||
			visible && (e.AgentContext.ParentThreadID != o.parent ||
				e.AgentContext.HistoryStartOrdinal != nil && e.SourceOrdinal == nil)
	}
	// Claude children can share the parent's session ID. A tool's returned
	// agent ID identifies the recipient, never the owner of this record.
	return o.parent != "" && o.child == "" ||
		(e.NativeAgentID != "" || visible) && e.NativeAgentID != o.child
}
