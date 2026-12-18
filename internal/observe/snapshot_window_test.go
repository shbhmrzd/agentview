package observe

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func windowRecord(data string) Record {
	sum := sha256.Sum256([]byte(data))
	return Record{Data: []byte(data), Source: Source{Kind: "snapshot", Path: "/example/context.json", Generation: 1, Revision: hex.EncodeToString(sum[:])}}
}

func windowHistory(count int) Record {
	var messages []string
	for i := 0; i < count; i++ {
		messages = append(messages, fmt.Sprintf(`{"kind":"response","parts":[{"part_kind":"thinking","content":"PRIVATE_WINDOW_REASONING"},{"part_kind":"text","content":"PUBLIC_WINDOW_%03d"}]}`, i))
	}
	return windowRecord(`{"id":"window-session","message_history":[` + strings.Join(messages, ",") + `]}`)
}

func windowEvents(t *testing.T, r Record, capture bool, window *SnapshotWindow) []Event {
	t.Helper()
	n, err := NewNormalizerWithOptions("rovo", NormalizerOptions{IncludeContent: capture, SnapshotWindow: window})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	events := n.Normalize(r, time.Unix(0, 0))
	encoded, err := json.Marshal(events)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "PRIVATE_WINDOW_") || !capture && strings.Contains(string(encoded), "PUBLIC_WINDOW_") {
		t.Fatal("snapshot selection exposed excluded content")
	}
	return events
}

func windowCoverage(t *testing.T, events []Event) *SnapshotCoverage {
	t.Helper()
	if len(events) == 0 || events[0].Kind != "snapshot.updated" || events[0].SnapshotCoverage == nil {
		t.Fatalf("missing selection coverage: %+v", events)
	}
	c := events[0].SnapshotCoverage
	if len(events) != 1+c.ReturnedParts || c.ReturnedParts > MaxSnapshotParts || c.TotalParts != c.ExcludedPrivateParts+c.OmittedBefore+c.ReturnedParts+c.OmittedAfter || c.PairingScope != "selected_window" {
		t.Fatalf("incorrect bounded coverage: %+v, events=%d", c, len(events))
	}
	for _, e := range events[1:] {
		if e.Source.ItemIndex == nil || e.NativeID != "" || e.Source.Kind != "snapshot" || e.CaptureMode != "snapshot_observation" || e.ExecutionState != "unknown" || e.SnapshotCoverage != nil {
			t.Fatal("invalid snapshot part provenance")
		}
	}
	return c
}

func TestSnapshotWindowRecentAndDefaultCompatibility(t *testing.T) {
	r := windowHistory(600)
	for _, capture := range []bool{false, true} {
		events := windowEvents(t, r, capture, &SnapshotWindow{Mode: "recent", Limit: 3})
		c := windowCoverage(t, events)
		if c.TotalParts != 1200 || c.ExcludedPrivateParts != 600 || c.OmittedBefore != 597 || c.OmittedAfter != 0 || c.StartIndex != 1195 || c.EndIndex != 1200 || c.PreviousCursor == "" || c.NextCursor != "" {
			t.Fatalf("latest messages hidden: %+v", c)
		}
		for i, e := range events[1:] {
			if *e.Source.ItemIndex != 1195+i*2 || capture && e.Content != fmt.Sprintf("PUBLIC_WINDOW_%03d", 597+i) {
				t.Fatal("recent selection lost original order/position/content")
			}
		}
	}
	legacy := windowEvents(t, r, false, nil)
	if len(legacy) != 256 || legacy[0].SnapshotCoverage != nil || legacy[255].Kind != "record.excess_blocks" {
		t.Fatal("legacy prefix default changed")
	}
	first := windowEvents(t, r, false, &SnapshotWindow{Mode: "first", Limit: 3})
	windowCoverage(t, first)
	for i := 1; i <= 3; i++ {
		if first[i].ID != legacy[i*2].ID {
			t.Fatal("snapshot occurrence changed when private parts were skipped")
		}
	}
}

func TestSnapshotWindowBidirectionalPagesAndStableIDs(t *testing.T) {
	r := windowHistory(7)
	events := windowEvents(t, r, true, &SnapshotWindow{Mode: "recent", Limit: 3})
	seen := map[string]bool{}
	positions := map[int]string{}
	for {
		c := windowCoverage(t, events)
		for _, e := range events[1:] {
			if seen[e.ID] {
				t.Fatal("overlapping backward pages or colliding occurrence IDs")
			}
			seen[e.ID] = true
			positions[*e.Source.ItemIndex] = e.ID
		}
		if c.PreviousCursor == "" {
			if c.ReturnedParts != 1 || c.OmittedBefore != 0 {
				t.Fatal("uneven first page must not overlap the next page")
			}
			break
		}
		events = windowEvents(t, r, true, &SnapshotWindow{Cursor: c.PreviousCursor})
	}
	if len(seen) != 7 {
		t.Fatalf("lost history: saw %d messages", len(seen))
	}
	for {
		c := windowCoverage(t, events)
		for _, e := range events[1:] {
			if positions[*e.Source.ItemIndex] != e.ID {
				t.Fatal("identity changed with navigation direction")
			}
		}
		if c.NextCursor == "" {
			break
		}
		events = windowEvents(t, r, true, &SnapshotWindow{Cursor: c.NextCursor})
	}
}

func TestSnapshotWindowCursorRejectsReplacementPruningAndOtherSources(t *testing.T) {
	r := windowHistory(7)
	first := windowEvents(t, r, false, &SnapshotWindow{Mode: "first", Limit: 3})
	cursor := windowCoverage(t, first).NextCursor
	for _, change := range []string{"append", "prune", "empty", "path", "scope"} {
		t.Run(change, func(t *testing.T) {
			changed := r
			options := NormalizerOptions{IncludeContent: true, SnapshotWindow: &SnapshotWindow{Cursor: cursor}}
			switch change {
			case "append":
				changed = windowHistory(8)
			case "prune":
				changed = windowHistory(6)
			case "empty":
				changed = windowHistory(0)
			case "path":
				changed.Source.Path = "/example/other.json"
			case "scope":
				options.Scope = "other-host"
			}
			n, err := NewNormalizerWithOptions("rovo", options)
			if err != nil {
				t.Fatal(err)
			}
			defer n.Close()
			events := n.Normalize(changed, time.Time{})
			if len(events) != 1 || events[0].Kind != "snapshot.cursor_stale" || events[0].ContentCaptured || events[0].SnapshotCoverage != nil {
				t.Fatal("stale cursor returned a page")
			}
		})
	}
	// No server-side cursor cache or retained transcript is needed for paging.
	again := windowEvents(t, r, false, &SnapshotWindow{Cursor: cursor})
	windowCoverage(t, again)
}

func TestSnapshotWindowPairingIsLocalAndPrivateOnlyHistories(t *testing.T) {
	r := windowRecord(`{"id":"session","message_history":[
{"kind":"response","parts":[{"part_kind":"tool-call","tool_name":"bash","tool_call_id":"call","args":{"command":"PUBLIC_WINDOW_command"}}]},
{"kind":"request","parts":[{"part_kind":"tool-return","tool_name":"bash","tool_call_id":"call","outcome":"success","content":"PUBLIC_WINDOW_result"}]},
{"kind":"response","parts":[{"part_kind":"text","content":"PUBLIC_WINDOW_answer"}]}]}`)
	for _, capture := range []bool{false, true} {
		partial := windowEvents(t, r, capture, &SnapshotWindow{Mode: "recent", Limit: 2})
		windowCoverage(t, partial)
		if partial[1].Call == nil || partial[1].Call.Status != "missing" || partial[1].Call.Request != nil || partial[1].EvidenceGap == "" {
			t.Fatal("result acquired an unseen request")
		}
		complete := windowEvents(t, r, capture, &SnapshotWindow{Mode: "recent", Limit: 3})
		windowCoverage(t, complete)
		if complete[2].Call == nil || complete[2].Call.Status != "paired" || complete[2].Call.Request.ID != complete[1].ID || complete[2].EvidenceGap != "" {
			t.Fatal("complete window lost paired request/result")
		}
	}
	for _, r := range []Record{windowHistory(0), windowRecord(`{"id":"session","message_history":[{"kind":"response","parts":[` + strings.Repeat(`{"part_kind":"thinking","content":"PRIVATE_WINDOW_REASONING"},`, 600) + `{"part_kind":"thinking","content":"PRIVATE_WINDOW_REASONING"}]}]}`)} {
		for _, mode := range []string{"first", "recent"} {
			events := windowEvents(t, r, true, &SnapshotWindow{Mode: mode})
			c := windowCoverage(t, events)
			if len(events) != 1 || c.NextCursor != "" || c.PreviousCursor != "" || c.OmittedBefore+c.OmittedAfter != 0 {
				t.Fatal("empty/publicly empty history did not clear the window")
			}
		}
	}
}

func TestSnapshotWindowValidationAndUnknownParts(t *testing.T) {
	for _, selection := range []*SnapshotWindow{{}, {Mode: "all"}, {Mode: "recent", Limit: -1}, {Mode: "first", Limit: 255}, {Cursor: "broken"}, {Cursor: strings.Repeat("a", 1025)}, {Mode: "first", Cursor: "x"}} {
		if _, err := NewNormalizerWithOptions("rovo", NormalizerOptions{SnapshotWindow: selection}); err == nil {
			t.Fatalf("invalid selection accepted: %+v", selection)
		}
	}
	if _, err := NewNormalizerWithOptions("claude", NormalizerOptions{SnapshotWindow: &SnapshotWindow{Mode: "recent"}}); err == nil {
		t.Fatal("snapshot flags changed JSONL selection")
	}
	r := windowHistory(3)
	first := windowEvents(t, r, false, &SnapshotWindow{Mode: "first", Limit: 1})
	cursor := windowCoverage(t, first).NextCursor
	if _, err := NewNormalizerWithOptions("rovo", NormalizerOptions{SnapshotWindow: &SnapshotWindow{Cursor: cursor, Limit: 2}}); err == nil {
		t.Fatal("cursor page size silently changed")
	}
	data, _ := base64.RawURLEncoding.DecodeString(cursor)
	var invalid snapshotCursor
	_ = json.Unmarshal(data, &invalid)
	invalid.Offset = 99
	data, _ = json.Marshal(invalid)
	bad := windowEvents(t, r, false, &SnapshotWindow{Cursor: base64.RawURLEncoding.EncodeToString(data)})
	if len(bad) != 1 || bad[0].Kind != "snapshot.cursor_invalid" {
		t.Fatal("out-of-range cursor returned history")
	}
	unknown := windowRecord(`{"id":"session","message_history":[{"kind":"response","parts":[{"part_kind":"future-part","content":"PRIVATE_WINDOW_UNKNOWN"},{"part_kind":"text","content":"PUBLIC_WINDOW_after"}]}]}`)
	events := windowEvents(t, unknown, true, &SnapshotWindow{Mode: "first", Limit: 1})
	c := windowCoverage(t, events)
	if events[1].Kind != "record.unsupported" || c.OmittedAfter != 1 {
		t.Fatal("unknown part disappeared instead of bounded diagnostics")
	}
}
