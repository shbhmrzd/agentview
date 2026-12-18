package observe

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

const MaxSnapshotParts = 254

// SnapshotWindow opts into bounded, non-private part selection. Nil preserves
// the original prefix projection, including its ignored-record diagnostics.
type SnapshotWindow struct {
	Mode   string // first or recent; mutually exclusive with Cursor
	Limit  int    // 0 selects the default or the cursor's original page size
	Cursor string
	cursor *snapshotCursor
}

// SnapshotCoverage describes this selection, not complete execution history.
// Omitted counts exclude private parts; indices address the original snapshot.
type SnapshotCoverage struct {
	TotalParts           int    `json:"total_parts"`
	ExcludedPrivateParts int    `json:"excluded_private_parts"`
	ReturnedParts        int    `json:"returned_parts"`
	StartIndex           int    `json:"start_index"`
	EndIndex             int    `json:"end_index_exclusive"`
	OmittedBefore        int    `json:"omitted_before"`
	OmittedAfter         int    `json:"omitted_after"`
	Limit                int    `json:"limit"`
	PairingScope         string `json:"pairing_scope"`
	PreviousCursor       string `json:"previous_cursor,omitempty"`
	NextCursor           string `json:"next_cursor,omitempty"`
}

type snapshotCursor struct {
	Version   int    `json:"v"`
	Source    string `json:"source"`
	Revision  string `json:"revision"`
	Offset    int    `json:"offset"`
	Direction string `json:"direction"`
	Limit     int    `json:"limit"`
}

func normalizeSnapshotWindow(input *SnapshotWindow) (*SnapshotWindow, error) {
	if input == nil {
		return nil, nil
	}
	w := *input
	w.cursor = nil
	if w.Cursor != "" {
		if w.Mode != "" || len(w.Cursor) > 1024 {
			return nil, fmt.Errorf("use either a snapshot window or a cursor")
		}
		data, err := base64.RawURLEncoding.DecodeString(w.Cursor)
		var cursor snapshotCursor
		if err != nil || json.Unmarshal(data, &cursor) != nil || cursor.Version != 1 || !snapshotDigest(cursor.Source) || !snapshotDigest(cursor.Revision) || cursor.Offset < 0 || cursor.Offset > MaxRecordBytes || (cursor.Direction != "before" && cursor.Direction != "after") || cursor.Limit < 1 || cursor.Limit > MaxSnapshotParts {
			return nil, fmt.Errorf("invalid snapshot cursor; start a new window")
		}
		if w.Limit != 0 && w.Limit != cursor.Limit {
			return nil, fmt.Errorf("snapshot cursor page size cannot change; start a new window")
		}
		w.Limit, w.cursor = cursor.Limit, &cursor
	} else {
		if w.Mode != "first" && w.Mode != "recent" {
			return nil, fmt.Errorf("snapshot window must be first or recent")
		}
		if w.Limit == 0 {
			w.Limit = MaxSnapshotParts
		}
	}
	if w.Limit < 1 || w.Limit > MaxSnapshotParts {
		return nil, fmt.Errorf("snapshot limit must be between 1 and %d", MaxSnapshotParts)
	}
	return &w, nil
}

func snapshotDigest(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size
}

func snapshotSourceKey(base Event) string {
	sum := sha256.Sum256([]byte(base.Agent + "\x00" + base.Scope + "\x00" + base.Source.Path))
	return hex.EncodeToString(sum[:])
}

func privateRovoPart(part rovoPart) bool {
	return part.Kind == "system-prompt" || part.Kind == "thinking"
}

func rovoWindow(snapshot rovoSnapshot, base Event, w *SnapshotWindow) (*SnapshotCoverage, int, int, string) {
	coverage := &SnapshotCoverage{Limit: w.Limit, PairingScope: "selected_window"}
	for _, message := range snapshot.Messages {
		for _, part := range message.Parts {
			coverage.TotalParts++
			if privateRovoPart(part) {
				coverage.ExcludedPrivateParts++
			}
		}
	}
	total := coverage.TotalParts - coverage.ExcludedPrivateParts
	start, end := 0, min(total, w.Limit)
	if w.Mode == "recent" {
		start, end = max(0, total-w.Limit), total
	}
	source := snapshotSourceKey(base)
	if cursor := w.cursor; cursor != nil {
		if cursor.Source != source || cursor.Revision != base.Source.Revision {
			return nil, 0, 0, "snapshot.cursor_stale"
		}
		if cursor.Offset > total {
			return nil, 0, 0, "snapshot.cursor_invalid"
		}
		if cursor.Direction == "before" {
			start, end = max(0, cursor.Offset-w.Limit), cursor.Offset
		} else {
			start, end = cursor.Offset, min(total, cursor.Offset+w.Limit)
		}
	}
	coverage.ReturnedParts, coverage.OmittedBefore, coverage.OmittedAfter = end-start, start, total-end
	// Empty selections have an empty range at the end of the physical document.
	coverage.StartIndex, coverage.EndIndex = coverage.TotalParts, coverage.TotalParts
	encode := func(offset int, direction string) string {
		data, _ := json.Marshal(snapshotCursor{Version: 1, Source: source, Revision: base.Source.Revision, Offset: offset, Direction: direction, Limit: w.Limit})
		return base64.RawURLEncoding.EncodeToString(data)
	}
	if start > 0 {
		coverage.PreviousCursor = encode(start, "before")
	}
	if end < total {
		coverage.NextCursor = encode(end, "after")
	}
	return coverage, start, end, ""
}
