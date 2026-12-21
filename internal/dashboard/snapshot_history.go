package dashboard

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"time"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func (s *Server) snapshotPage(ctx context.Context, session Session, cursor string, content bool) ([]observe.Event, error) {
	window := &observe.SnapshotWindow{Mode: "recent", Limit: maxSessionEvents}
	if cursor != "" {
		window = &observe.SnapshotWindow{Cursor: cursor}
	}
	// A provider can have multiple roots, even with the same session ID.
	// Match by path component and let ReadSnapshotWindow recheck symlinks.
	for _, root := range s.options.Roots {
		if root.Agent != session.Agent {
			continue
		}
		rel, err := filepath.Rel(root.Path, session.Path)
		if err == nil && rel != "." && filepath.IsLocal(rel) {
			return observe.ReadSnapshotWindow(ctx, root.Path, session.Path, session.Agent, observe.NormalizerOptions{
				IncludeContent: content, EvidenceBudget: s.evidenceBudget, SnapshotWindow: window,
			}, s.options.MaxRecordBytes)
		}
	}
	return nil, errors.New("snapshot outside configured roots")
}

func validSnapshotPage(w http.ResponseWriter, events []observe.Event, err error) bool {
	if errors.Is(err, observe.ErrSnapshotSelection) {
		writeAPIError(w, 400, "invalid_cursor", "Invalid snapshot cursor. Refresh to start a new read.", "refresh")
		return false
	}
	if err != nil || len(events) == 0 {
		writeAPIError(w, 503, "snapshot_unavailable", "Snapshot could not be read safely. The last displayed view is retained.", "refresh")
		return false
	}
	if events[0].Kind == "snapshot.updated" && events[0].SnapshotCoverage != nil {
		return true
	}
	code := events[0].Kind
	message := "Snapshot is incomplete, unsupported, or exceeds the byte limit. The last displayed view is retained."
	if code == "snapshot.cursor_stale" || code == "snapshot.cursor_invalid" {
		message = "Saved snapshot changed or this page belongs to another source. Refresh to start a new read."
	}
	writeAPIError(w, 409, code, message, "refresh")
	return false
}

func (s *Server) snapshotHistory(ctx context.Context, w http.ResponseWriter, r *http.Request, session Session) {
	for _, key := range []string{"query", "kind", "call", "after_call", "anchor", "child", "answer"} {
		if value := r.URL.Query().Get(key); value != "" && !(key == "kind" && value == "all") {
			writeAPIError(w, 400, "snapshot_query_unavailable", "Snapshot filters apply to the displayed page. Use Earlier/Later page to explore more history.", "refresh")
			return
		}
	}
	cursor := r.URL.Query().Get("cursor")
	if len(cursor) > 1024 {
		writeAPIError(w, 400, "invalid_cursor", "Snapshot cursor exceeds the supported limit.", "refresh")
		return
	}
	events, err := s.snapshotPage(ctx, session, cursor, s.options.IncludeContent)
	if !validSnapshotPage(w, events, err) {
		return
	}
	boundary := events[0]
	coverage := boundary.SnapshotCoverage
	result := historyPage{Events: []Entry{}, Diagnostics: map[string]int{}, ReadAt: boundary.ObservedAt, Source: boundary.Source,
		SnapshotCoverage: coverage, Previous: coverage.PreviousCursor, Next: coverage.NextCursor,
		Page:     1 + (coverage.OmittedBefore+coverage.Limit-1)/coverage.Limit,
		Coverage: "Selected saved snapshot window; not newly executed activity. Cursors are tied to this source and byte revision. Tool pairing covers this window only. Payload display is capped at 8 KiB per entry; private parts stay excluded. Metadata is observed separately. Every page validates the complete bounded snapshot."}
	for _, e := range events[1:] {
		if entry, ok := displayEvent(e); ok {
			result.Events = append(result.Events, entry)
		} else if e.UninterpretedRecord() {
			result.Diagnostics[e.Kind]++
		}
	}
	result.Scanned = coverage.ReturnedParts
	// A hostile source can put large strings in metadata as well as content.
	// Preserve a hard response bound rather than silently dropping page items.
	encoded, err := json.Marshal(result)
	if err != nil || len(encoded) > 2*1024*1024 {
		writeAPIError(w, 413, "snapshot_page_limit", "Snapshot page metadata exceeds the dashboard response limit. Use the CLI to inspect this source.", "refresh")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(encoded)
}

func (s *Server) snapshotExport(w http.ResponseWriter, r *http.Request, session Session) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	events, err := s.snapshotPage(ctx, session, "", false)
	if !validSnapshotPage(w, events, err) {
		return
	}
	c := *events[0].SnapshotCoverage
	c.PreviousCursor, c.NextCursor = "", ""
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Content-Disposition", `attachment; filename="agentview-evidence.jsonl"`)
	enc := json.NewEncoder(w)
	redactor := exportRedactor{salt: rand.Text()}
	if enc.Encode(map[string]any{"type": "manifest", "schema_version": 1, "scope": "selected current snapshot window", "snapshot_coverage": c, "redaction": "Content, titles, paths, metadata and cursors omitted; identifiers and revision aliased. Snapshot positions are not execution offsets."}) != nil {
		return
	}
	complete := c.OmittedBefore == 0 && c.OmittedAfter == 0
	for _, event := range events[1:] {
		if event.UninterpretedRecord() {
			complete = false
		}
		if enc.Encode(redactor.event(event)) != nil {
			return
		}
	}
	_ = enc.Encode(map[string]any{"type": "coverage", "scope": "current snapshot's non-private parts", "complete": complete, "records": c.ReturnedParts, "omitted_before": c.OmittedBefore, "omitted_after": c.OmittedAfter})
}
