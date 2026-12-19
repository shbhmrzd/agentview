package dashboard

import (
	"encoding/hex"
	"strings"

	"github.com/shbhmrzd/agentview/internal/observe"
)

// The navigation key never conflates the root with a child literally named
// "root". Only an observed actor, not a display name or parentId, selects a lane.
type Participant struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

func copilotMarker(e observe.Event) bool {
	return e.Agent == "copilot" && (strings.HasPrefix(e.Kind, "subagent.") || e.Kind == "record.invalid")
}

func copilotParticipant(e observe.Event) string {
	if e.Agent != "copilot" {
		return ""
	}
	if e.SessionID == "" || e.UninterpretedRecord() {
		return "unknown"
	}
	if e.NativeAgentID == "" {
		return "root"
	}
	return sourceID("copilot-participant", e.NativeAgentID)
}

func (s *Session) recordParticipant(entry Entry) {
	for _, p := range s.Participants {
		if p.Key == entry.Participant {
			return
		}
	}
	if len(s.Participants) >= 32 {
		s.ParticipantsLimited = true
		return
	}
	label := entry.NativeAgentID
	if runes := []rune(label); len(runes) > 64 {
		label = string(runes[:56]) + "…" + entry.Participant[:6]
	}
	s.Participants = append(s.Participants, Participant{Key: entry.Participant, Label: label})
}

func validParticipantQuery(agent string, q historyQuery) bool {
	if agent != "copilot" {
		return q.Participant == ""
	}
	if q.Call != "" && q.AfterCall != "" || q.outline() || q.Anchor != "" || q.Answer != "" || q.Child != "" {
		return false
	}
	if (q.Call != "" || q.AfterCall != "") && (q.Participant == "" || q.Participant == "unknown") {
		return false
	}
	switch q.Participant {
	case "", "root", "unknown":
		return true
	default:
		if len(q.Participant) != 32 {
			return false
		}
		_, err := hex.DecodeString(q.Participant)
		return err == nil
	}
}

func (r exportRedactor) callAlias(e observe.Event, id string) string {
	if e.Agent != "copilot" || id == "" {
		return r.alias(id)
	}
	scope := copilotParticipant(e)
	if strings.HasPrefix(e.Kind, "subagent.") {
		// Lifecycle references identify a delegation. Its parent participant
		// cannot be recovered from the emitter's lane alone.
		scope = "delegation:" + scope
	}
	return r.alias(e.SessionKey + "\x00" + scope + "\x00" + id)
}
