package dashboard

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/shbhmrzd/agentview/internal/observe"
)

// A history reader has its own generation and occurrence IDs. Compare the
// ordered record bytes and positions instead, including ignored records. This
// rejects a same-size rewrite even if the live reader has not polled yet.
type recordFingerprint [sha256.Size]byte

func (sum *recordFingerprint) add(e *observe.Event) {
	if e.RecordDigest == [sha256.Size]byte{} {
		return // source notices, diagnostics and subsequent blocks
	}
	var buf [2*sha256.Size + 16]byte
	copy(buf[:], sum[:])
	copy(buf[sha256.Size:], e.RecordDigest[:])
	binary.BigEndian.PutUint64(buf[2*sha256.Size:], uint64(e.Source.Offset))
	binary.BigEndian.PutUint64(buf[2*sha256.Size+8:], uint64(e.Source.EndOffset))
	*sum = sha256.Sum256(buf[:])
}

type investigationResult struct {
	Status  string `json:"status"`
	Detail  string `json:"detail,omitempty"`
	Request *Entry `json:"request,omitempty"`
	Result  *Entry `json:"result,omitempty"`
}

func lookupGap(status, detail string) investigationResult {
	return investigationResult{Status: status, Detail: detail}
}

// Recheck scope independently of the browser. A duplicate can arrive while
// a user is inspecting a trace, including between inventory polls.
func (s *Store) lookupCurrent(session Session) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	current := s.sessions[session.ID]
	if current == nil || current.SessionID != session.SessionID ||
		current.ReaderID != session.ReaderID || current.Generation != session.Generation ||
		current.records != session.records || current.Status != "watching" {
		return false
	}
	for _, candidate := range s.sessions {
		if candidate.ID != session.ID && candidate.Agent == session.Agent && candidate.SessionID == session.SessionID {
			return false
		}
	}
	return true
}

func (s *Server) investigation(w http.ResponseWriter, r *http.Request) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	generation, genErr := strconv.ParseInt(q.Get("generation"), 10, 64)
	digest, hashErr := hex.DecodeString(q.Get("call"))
	if err != nil || len(q) != 4 || len(q["id"]) != 1 || q.Get("id") == "" ||
		len(q["reader"]) != 1 || len(q["generation"]) != 1 ||
		genErr != nil || generation < 1 || len(q["call"]) != 1 || hashErr != nil || len(digest) != sha256.Size {
		writeAPIError(w, 400, "invalid_query", "Expected a source, reader, generation and call digest.", "refresh")
		return
	}
	stale := func() {
		writeAPIError(w, 409, "source_changed", "Source identity, coverage or contents changed. Refresh the investigation.", "refresh")
	}
	session, _, ok := s.Store.Session(q.Get("id"))
	if !ok || session.Generation != generation {
		stale()
		return
	}
	if session.Agent != "codex" && session.Agent != "claude" {
		writeJSON(w, lookupGap("unsupported", "Native tool lookup requires a Claude Code or Codex JSONL source."))
		return
	}
	if session.ReaderID == "" || session.ReaderID != q.Get("reader") || session.SessionID == "" || !s.Store.lookupCurrent(session) {
		stale()
		return
	}
	select {
	case s.historySlots <- struct{}{}:
		defer func() { <-s.historySlots }()
	default:
		writeAPIError(w, 429, "reader_busy", "History reader busy. Retry shortly.", "retry")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	var root string
	for _, candidate := range s.options.Roots {
		if candidate.Agent == session.Agent {
			root = candidate.Path
			break
		}
	}
	before, err := os.Lstat(session.Path)
	if root == "" || err != nil || !before.Mode().IsRegular() {
		writeAPIError(w, 503, "source_unavailable", "Source unavailable. Restore it and refresh.", "refresh")
		return
	}
	const maxBytes = 64 << 20
	if before.Size() > maxBytes {
		writeJSON(w, lookupGap("incomplete", "This source exceeds the 64 MiB lookup limit."))
		return
	}

	options := observe.NormalizerOptions{IncludeContent: s.options.IncludeContent, EvidenceBudget: s.evidenceBudget}
	pager, err := observe.NewHistoryPager(root, session.Path, session.Agent, options, s.options.MaxRecordBytes)
	if err != nil {
		writeAPIError(w, 503, "source_unavailable", "Source unavailable. Restore it and refresh.", "refresh")
		return
	}
	defer pager.Close()
	found, stable := scanCall(ctx, pager, session, [sha256.Size]byte(digest))
	after, err := os.Lstat(session.Path)
	if !stable || err != nil || !os.SameFile(before, after) || before.Size() != after.Size() ||
		!before.ModTime().Equal(after.ModTime()) || !s.Store.lookupCurrent(session) {
		stale()
		return
	}
	writeJSON(w, found)
}

// Scan the entire frozen source before returning evidence. A later reuse of
// either ID invalidates an apparently unique match. Only the normalizer can
// establish a pair, even if we saw exactly one request and one result.
func scanCall(ctx context.Context, pager *observe.HistoryPager, session Session, digest [sha256.Size]byte) (investigationResult, bool) {
	var sum recordFingerprint
	var request, result *Entry
	var scanned int
	for {
		events, more, err := pager.Next(ctx, 200)
		if err != nil {
			if ctx.Err() != nil {
				return lookupGap("incomplete", "Lookup interrupted before reaching the end of the source."), true
			}
			return investigationResult{}, false
		}
		scanned += len(events)
		if scanned > 100000 {
			return lookupGap("incomplete", "This source exceeds the 100,000 event lookup limit."), true
		}
		for i := range events {
			e := &events[i]
			sum.add(e)
			if e.Inherited {
				continue
			}
			if e.SessionID != "" && e.SessionID != session.SessionID ||
				e.Agent == "codex" && strings.HasPrefix(e.NativeType, "session_meta:") && e.NativeID != session.SessionID {
				return lookupGap("ambiguous", "Multiple session identities were recorded in this source."), true
			}
			if e.PartialRecord || e.UninterpretedRecord() {
				return lookupGap("incomplete", "An incomplete or uninterpreted record prevents verifying call uniqueness."), true
			}
			if e.Kind != "tool.requested" && e.Kind != "tool.result" {
				continue
			}
			if e.SessionID == "" || e.ToolCallID == "" {
				return lookupGap("incomplete", "A tool record is missing a session or call ID."), true
			}
			if e.AgentContext.HistoryStartOrdinal != nil && e.SourceOrdinal == nil {
				return lookupGap("incomplete", "A tool record lacks the ordinal needed to exclude inherited history."), true
			}
			if sha256.Sum256([]byte(e.ToolCallID)) != digest {
				continue
			}
			if (e.Kind == "tool.requested" && request != nil) || (e.Kind == "tool.result" && result != nil) {
				return lookupGap("ambiguous", "The source contains a repeated request or result ID."), true
			}
			entry, _ := displayEvent(*e)
			if e.Kind == "tool.requested" {
				request = &entry
			} else {
				result = &entry
			}
		}
		if !more {
			break
		}
	}
	if sum != session.records {
		return investigationResult{}, false
	}
	if request == nil && result == nil {
		return lookupGap("missing", "No matching call ID was found in the recorded session."), true
	}
	if request == nil || result == nil || result.CorrelationStatus != "paired" ||
		result.Request == nil || result.Request.ID != request.ID {
		return lookupGap("incomplete", "The source does not establish a unique request and result pair."), true
	}
	request.CorrelationStatus = result.CorrelationStatus
	result.Request = nil // The separate request carries the longer, bounded preview.
	return investigationResult{Status: "matched", Request: request, Result: result}, true
}
