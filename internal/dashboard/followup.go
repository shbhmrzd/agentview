package dashboard

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"strings"

	"github.com/shbhmrzd/agentview/internal/observe"
)

// Hash the full decoded answer before display excerpts are taken. Hashes are
// content-derived evidence and must never be emitted in metadata-only mode.
func answerHash(e observe.Event) string {
	if !e.ContentCaptured || e.ContentClipped || e.PartialRecord || e.Inherited || strings.TrimSpace(e.Content) == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(e.Content))
	return hex.EncodeToString(sum[:])
}

// This is a navigation window, not evidence of acknowledgement or causality.
// It is read from the parent's own source, never ordered by cross-file clocks.
type parentFollowup struct {
	parentID, parentPath, childID, childPath, hash string
	remaining                                      int
}

func (s *Server) newParentFollowup(parent Session, q historyQuery) (*parentFollowup, error) {
	if !s.options.IncludeContent {
		return nil, fmt.Errorf("Parent follow-up matching requires --include-content; no answer fingerprints are retained in metadata-only mode.")
	}
	digest, err := hex.DecodeString(q.Answer)
	if err != nil || len(digest) != sha256.Size || q.Child == "" || q.Text != "" || q.Kind != "" || q.Call != "" || q.AfterCall != "" {
		return nil, fmt.Errorf("Select a child answer to search for its parent follow-up.")
	}
	s.Store.mu.RLock()
	defer s.Store.mu.RUnlock()
	child := s.Store.sessions[q.Child]
	if child == nil || parent.Agent != "codex" || child.Agent != parent.Agent || child.ID == parent.ID || child.SessionID == "" || parent.SessionID == "" || child.Context.ParentThreadID != parent.SessionID {
		return nil, fmt.Errorf("A recorded Codex child and its parent source are required. Other return formats are not yet supported.")
	}
	parents, children, paths := 0, 0, 0
	for _, candidate := range s.Store.sessions {
		if candidate.Agent != parent.Agent {
			continue
		}
		if candidate.SessionID == parent.SessionID {
			parents++
		}
		if candidate.SessionID == child.SessionID {
			children++
		}
		if candidate.Context.ParentThreadID == parent.SessionID && candidate.Context.AgentPath == child.Context.AgentPath {
			paths++
		}
	}
	if parents != 1 || children != 1 {
		return nil, fmt.Errorf("Parent or child identity has multiple observed sources; no unique follow-up link can be selected.")
	}
	childPath := child.Context.AgentPath
	if paths != 1 {
		childPath = "" // Native IDs remain usable when a task path is ambiguous.
	}
	parentPath := parent.Context.AgentPath
	// Native CLI root metadata can omit agent_path while its child records both
	// an explicit parent_thread_id and a canonical task path. Resolve the path
	// only inside this uniquely identified parent source, never across families.
	if parentPath == "" && childPath != "" && strings.HasPrefix(childPath, "/") && path.Clean(childPath) == childPath && childPath != "/" {
		parentPath = path.Dir(childPath)
	}
	return &parentFollowup{parentID: parent.SessionID, parentPath: parentPath, childID: child.SessionID, childPath: childPath, hash: strings.ToLower(q.Answer)}, nil
}

func (f *parentFollowup) matchesAnswer(e observe.Event) bool {
	if answerHash(e) == f.hash {
		return true
	}
	// Codex CLI 0.149.0 wraps native final returns. Require the complete anchored
	// header to agree with the structured envelope; never search arbitrary prose
	// for a Payload marker, trim the answer, or unwrap recursively. Keep the raw
	// return intact for display/provenance and fingerprint only its exact payload.
	c := e.Communication
	prefix := "Message Type: FINAL_ANSWER\nTask name: " + c.Recipient + "\nSender: " + c.Author + "\nPayload:\n"
	payload, ok := strings.CutPrefix(e.Content, prefix)
	if !ok {
		return false
	}
	e.Content = payload
	return answerHash(e) == f.hash
}

func (f *parentFollowup) match(e observe.Event) string {
	if e.Inherited || e.SessionID != f.parentID {
		return ""
	}
	if e.Kind == "agent.message" {
		f.remaining = 0 // An intervening incoming message ends the prior window.
		c := e.Communication
		if c != nil && (c.Author == f.childID || f.childPath != "" && c.Author == f.childPath) &&
			(c.Recipient == f.parentID || f.parentPath != "" && c.Recipient == f.parentPath) && f.matchesAnswer(e) {
			f.remaining = 3
			return "child_return"
		}
		return ""
	}
	if e.Kind == "message.user" || strings.HasPrefix(e.Kind, "turn.") || e.Kind == "context.compacted" || strings.HasPrefix(e.Kind, "record.") && e.Kind != "record.ignored" {
		f.remaining = 0
	}
	if f.remaining > 0 && (e.Kind == "message.assistant" || e.Kind == "tool.requested" || e.Kind == "tool.result") {
		f.remaining--
		return "parent_continuation"
	}
	return ""
}
