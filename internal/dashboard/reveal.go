package dashboard

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/shbhmrzd/agentview/internal/observe"
)

var (
	errRevealChanged     = errors.New("selection changed")
	errRevealLimit       = errors.New("content limit exceeded")
	errRevealUnavailable = errors.New("source unavailable")
)

type revealPage struct {
	Events   []Entry `json:"events"`
	Coverage string  `json:"coverage"`
	Previous string  `json:"previous,omitempty"`
}

type revealSelection struct {
	ID        string `json:"id"`
	Ref       string `json:"ref"`
	Agent     string `json:"agent"`
	SessionID string `json:"session_id"`
	Previous  string `json:"previous,omitempty"`
	Focus     string `json:"focus,omitempty"`
}

// This public reference identifies the selection. Only the private pipe
// carries the additional credential required to read content.
func revealRef(v *Session) string {
	if v.Status != "watching" || v.SessionID == "" || len(v.SessionID) > 512 {
		return ""
	}
	switch v.Agent {
	case "rovo":
		if v.SnapshotRevision == "" {
			return ""
		}
	case "claude", "codex":
		if v.ReaderID == "" || v.records == (recordFingerprint{}) {
			return ""
		}
	default:
		return ""
	}
	return sourceID(v.ID, fmt.Sprintf("%q/%d/%q/%q/%q/%q", v.ReaderID, v.Generation, v.SessionID, v.Context.AgentID, v.Context.ParentThreadID, v.SnapshotRevision))
}

func (s *Server) reveal(w http.ResponseWriter, r *http.Request) {
	if r.Host != s.authority || r.Header.Get("Origin") != "http://"+s.authority ||
		!strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") ||
		subtle.ConstantTimeCompare([]byte(r.Header.Get("X-AgentView-Reveal")), []byte(s.revealKey)) != 1 {
		http.Error(w, "native approval required", 403)
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		http.Error(w, "expected JSON", 415)
		return
	}
	var selection revealSelection
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
	if err != nil || r.URL.RawQuery != "" || !decodeRequest(data, &selection) || !reviewKey.MatchString(selection.ID) ||
		!reviewKey.MatchString(selection.Ref) || selection.SessionID == "" || len(selection.SessionID) > 512 || len(selection.Previous) > 4096 || len(selection.Focus) > 512 || selection.Focus != "" && (selection.Previous != "" || selection.Agent == "rovo") {
		http.Error(w, "invalid selection", 400)
		return
	}
	v, _, found := s.Store.Session(selection.ID)
	if !found || selection.Agent != v.Agent || selection.SessionID != v.SessionID || selection.Ref != revealRef(&v) {
		http.Error(w, "selection changed", 409)
		return
	}
	select {
	case s.historySlots <- struct{}{}:
		defer func() { <-s.historySlots }()
	default:
		http.Error(w, "reader busy", 429)
		return
	}
	// Allow this single approved request to finish its bounded scan even
	// when the dashboard uses a shorter default HTTP write deadline.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(50 * time.Second))
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	var page revealPage
	if v.Agent == "rovo" {
		page, err = s.revealRovo(ctx, v, selection.Previous)
	} else {
		page, err = s.revealJSONL(ctx, v, selection.Previous, selection.Focus)
	}
	switch {
	case errors.Is(err, errRevealLimit):
		http.Error(w, "content limit exceeded", 413)
		return
	case errors.Is(err, errRevealChanged):
		http.Error(w, "selection changed", 409)
		return
	case err != nil || ctx.Err() != nil:
		http.Error(w, "content unavailable", 503)
		return
	}
	encoded, err := json.Marshal(page)
	if err != nil || len(encoded) > 2<<20 {
		http.Error(w, "response limit exceeded", 413)
		return
	}
	latest, _, ok := s.Store.Session(selection.ID)
	if !ok || revealRef(&latest) != selection.Ref || (latest.records != v.records && (v.Agent == "rovo" || selection.Previous != "" || latest.recordEnd <= v.recordEnd)) {
		http.Error(w, "selection changed", 409)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(encoded)
}

// A disclosure is a separate read, never a switch on the shared normalizer.
// Do not return the observer's nested event graph or transcript paths.
func revealEntry(e observe.Event) (Entry, bool) {
	switch e.Kind {
	case "message.user", "message.assistant", "tool.requested", "tool.started", "tool.result":
	default:
		return Entry{}, false
	}
	if e.Inherited || e.PartialRecord || !e.ContentCaptured || strings.TrimSpace(e.Content) == "" {
		return Entry{}, false
	}
	// Use only the fields rendered in the temporary view, even if the main
	// dashboard later adds further context to a display entry.
	call := e.Call
	e.Call = nil
	item, ok := displayEvent(e)
	if !ok {
		return Entry{}, false
	}
	row := Entry{ID: item.ID, Kind: item.Kind, Time: item.Time, TimeStatus: item.TimeStatus, Tool: item.Tool, CallID: item.CallID, Content: item.Content, Captured: item.Captured, Clipped: item.Clipped, Error: item.Error}
	if call != nil {
		row.CorrelationStatus = call.Status
	}
	if e.Kind == "tool.result" && call != nil && call.Status == "paired" && call.Request != nil {
		// Correlation is scoped to the session in this decoder. Its compact
		// request projection retains source identity, but drops session IDs.
		req := *call.Request
		a, b := req.Source, e.Source
		if req.Kind == "tool.requested" && req.ToolCallID != "" && req.ToolCallID == e.ToolCallID &&
			a.Path == b.Path && a.Generation == b.Generation && a.ReaderID == b.ReaderID && a.Revision == b.Revision {
			req.Call = nil
			if input, ok := revealEntry(req); ok {
				row.Request = &input
			}
		}
	}
	return row, true
}

const revealPageSize = 100

// The approved reader streams batches through a fixed ring. A long-running
// session can exceed the ordinary dashboard lookup budget. Keep a separate
// ceiling for this single-source read and retain the event and response caps.
const revealMaxBytes = 512 << 20

// Bind the backwards offset to the exact source and frozen byte history.
// No page contents or open readers are retained between requests.
func revealCursor(v Session, end int) string {
	n := strconv.Itoa(end)
	return n + "." + sourceID(revealRef(&v), fmt.Sprintf("%x:%s", v.records, n))
}

func (s *Server) revealJSONL(ctx context.Context, v Session, previous, focus string) (revealPage, error) {
	var root string
	for _, candidate := range s.options.Roots {
		rel, err := filepath.Rel(candidate.Path, v.Path)
		if candidate.Agent == v.Agent && err == nil && filepath.IsLocal(rel) {
			root = candidate.Path
			break
		}
	}
	const maxEvents = 250000
	const maxBytes = revealMaxBytes
	end := maxEvents
	if previous != "" {
		n, _, _ := strings.Cut(previous, ".")
		offset, err := strconv.Atoi(n)
		if err != nil || offset <= 0 || offset >= maxEvents || revealCursor(v, offset) != previous {
			return revealPage{}, errRevealChanged
		}
		end = offset
	}
	before, err := os.Lstat(v.Path)
	if root == "" || err != nil || !before.Mode().IsRegular() {
		return revealPage{}, errRevealUnavailable
	}
	if before.Size() > maxBytes {
		return revealPage{}, errRevealLimit
	}
	// Freeze an initial read at the last complete record the observer saw.
	// Every emitted record must match the approved ordered fingerprint.
	// A new append may advance the live reader during a long private read.
	if v.recordEnd <= 0 || v.recordEnd > before.Size() {
		return revealPage{}, errRevealChanged
	}
	owner := expectedOwner(v, historyQuery{})
	var sum recordFingerprint
	var ring [revealPageSize]Entry
	var visible, scanned, skipped int
	var focused []Entry
	var requests, results int
	var conflict bool
	options := observe.NormalizerOptions{IncludeContent: true, OutlineAnchorScope: "reveal", EvidenceBudget: observe.NewEvidenceBudget(8 << 20)}
	limited, err := observe.ReadHistory(ctx, root, v.Path, v.Agent, options, s.options.MaxRecordBytes, v.recordEnd, func(e observe.Event) {
		scanned++
		if conflict || scanned > maxEvents {
			return
		}
		sum.add(&e)
		if e.Inherited {
			skipped++
			return
		}
		row, show := revealEntry(e)
		if owner.conflict(e, strings.HasPrefix(e.Kind, "message.") || strings.HasPrefix(e.Kind, "tool.")) {
			conflict = true
			return
		}
		if e.UninterpretedRecord() || e.PartialRecord {
			skipped++
		}
		// Exclude synthetic Claude prompts using the same policy as the outline.
		if !show || (e.Agent == "claude" && e.Kind == "message.user" && e.OutlineAnchor == "") {
			return
		}
		if focus != "" && row.CallID == focus {
			switch row.Kind {
			case "tool.requested":
				requests++
			case "tool.result":
				results++
			}
			if len(focused) < 3 {
				focused = append(focused, row)
			}
		}
		if visible < end {
			ring[visible%len(ring)] = row
		}
		visible++
	})
	if scanned > maxEvents {
		return revealPage{}, errRevealLimit
	}
	if err != nil {
		return revealPage{}, errRevealUnavailable
	}
	after, err := os.Lstat(v.Path)
	if err != nil || !os.SameFile(before, after) || after.Size() < before.Size() ||
		(before.Size() == after.Size() && !before.ModTime().Equal(after.ModTime())) ||
		conflict || sum != v.records || previous != "" && (end >= visible || limited || after.Size() != before.Size()) {
		return revealPage{}, errRevealChanged
	}
	suffix := ""
	if limited || after.Size() > before.Size() {
		suffix = " · Frozen at the last observed record. Newer bytes are outside this view."
	}
	// Only display a focused result after verifying the entire history.
	// Reused IDs must never silently pick one of several different calls.
	if focus != "" {
		if requests > 1 || results > 1 || len(focused) == 0 {
			return revealPage{Events: []Entry{}, Coverage: "No unique readable match for the inspected call. Close the inspector and reveal the session to browse recent events."}, nil
		}
		return revealPage{Events: focused, Coverage: "Inspected call only · Close the inspector and reveal again to browse recent events." + suffix}, nil
	}
	end = min(end, visible)
	start := max(0, end-len(ring))
	page := revealPage{Events: make([]Entry, 0, end-start)}
	for i := start; i < end; i++ {
		page.Events = append(page.Events, ring[i%len(ring)])
	}
	if start > 0 {
		page.Previous = revealCursor(v, start)
	}
	page.Coverage = fmt.Sprintf("%d of %d message and tool events · %d earlier · %d later · %d inherited, partial or unrecognized events omitted", end-start, visible, start, visible-end, skipped) + suffix
	return page, nil
}
