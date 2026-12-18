//go:build darwin || linux

package observe

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRovoDirectoryRejectsInvalidWindowBeforeDiscovery(t *testing.T) {
	for _, window := range []*SnapshotWindow{{Mode: "unknown"}, {Mode: "recent", Limit: 255}, {Cursor: "invalid"}} {
		_, err := NewDirectory(DirectoryOptions{Agent: "rovo", Root: t.TempDir(), History: "all", MaxRecordBytes: DefaultMaxRecordBytes, Normalizer: NormalizerOptions{SnapshotWindow: window}})
		if err == nil {
			t.Fatal("invalid window accepted for an empty directory")
		}
	}
}

func TestRovoDirectoryMetadataSafetyAndHistoryNone(t *testing.T) {
	for _, capture := range []bool{false, true} {
		root, _ := filepath.EvalSymlinks(t.TempDir())
		path := filepath.Join(root, "native", "session_context.json")
		dirWrite(t, path, windowHistory(2).Data, false)
		dirWrite(t, filepath.Join(root, "wrong.json"), windowHistory(2).Data, false)
		metadata := filepath.Join(filepath.Dir(path), "metadata.json")
		dirWrite(t, metadata, []byte(`{"title":"METADATA_SECRET","workspace_path":"/sidecar","fork_data":{"parent_id":"fork"},"private_config":"DO_NOT_COPY"}`), false)
		d := dirTest(t, root, "rovo", "none", false)
		d.options.Normalizer.IncludeContent = capture
		defer func() {
			for _, s := range d.order {
				s.normalizer.Close()
			}
		}()
		var events []Event
		scan := func(initial bool) {
			t.Helper()
			events = nil
			if err := d.scan(context.Background(), initial, dirCollect(&events)); err != nil {
				t.Fatal(err)
			}
			dirDrain(t, d, &events)
		}
		scan(true)
		if len(d.order) != 1 {
			t.Fatal("matched a non-session filename")
		}
		for _, e := range events {
			if e.Kind == "snapshot.updated" || strings.HasPrefix(e.Kind, "message.") {
				t.Fatal("initial history not suppressed")
			}
		}
		var observed *SourceMetadata
		for _, e := range events {
			if e.Metadata != nil {
				observed = e.Metadata
				if e.WorkingDirectory != "/sidecar" || e.AgentContext.ParentThreadID != "" {
					t.Fatal("metadata fallback/lineage")
				}
			}
		}
		if observed == nil || observed.Status != "available" || (observed.Title == "METADATA_SECRET") != capture {
			t.Fatalf("metadata privacy: %+v", observed)
		}
		encoded, _ := json.Marshal(events)
		if strings.Contains(string(encoded), "DO_NOT_COPY") {
			t.Fatal("metadata allowlist bypass")
		}
		for _, bad := range []string{`null`, `{"title":5}`, `{"title":"` + strings.Repeat("x", 65536) + `"}`} {
			dirWrite(t, metadata, []byte(bad), false)
			scan(false)
			if len(events) != 1 || events[0].Metadata == nil || events[0].Metadata.Status != "invalid" {
				t.Fatal("invalid metadata accepted")
			}
		}
		if err := os.Remove(metadata); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, metadata); err != nil {
			t.Fatal(err)
		}
		scan(false)
		if len(events) != 1 || events[0].Metadata.Status != "unavailable" {
			t.Fatal("metadata symlink followed")
		}
		if err := os.Remove(metadata); err != nil {
			t.Fatal(err)
		}
		scan(false)
		if len(events) != 1 || events[0].Metadata.Status != "missing" {
			t.Fatal("missing metadata hidden")
		}
		// New files are backfilled; existing replacements use snapshot_update, never update.
		dirWrite(t, path, windowHistory(3).Data, false)
		dirWrite(t, filepath.Join(root, "new", "nested", "session_context.json"), windowHistory(1).Data, false)
		scan(false)
		old, newCount := 0, 0
		for _, e := range events {
			if strings.HasPrefix(e.Kind, "message.") {
				if e.Source.Path == path {
					old++
					if e.ObservationPhase != "snapshot_update" {
						t.Fatal("replacement interpreted as new execution")
					}
				} else {
					newCount++
					if e.ObservationPhase != "discovered_history" {
						t.Fatal("new file history not labelled")
					}
				}
			}
		}
		if old != 3 || newCount != 1 {
			t.Fatalf("replacement/discovery counts %d/%d", old, newCount)
		}
	}
}
