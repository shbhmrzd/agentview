//go:build darwin || linux

package observe

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func copilotLog(id, marker string) []byte {
	return []byte(`{"type":"session.start","data":{"sessionId":"` + id + `"}}` + "\n" + `{"type":"user.message","data":{"content":"` + marker + `"}}` + "\n")
}

func TestCopilotDirectoryAcceptsOnlyMatchingSessionLogs(t *testing.T) {
	root := t.TempDir()
	good := filepath.Join(root, "Only-Session", "events.jsonl")
	dirWrite(t, good, copilotLog("Only-Session", "VISIBLE"), false)
	for _, path := range []string{"events.jsonl", "Only-Session/workspace.yaml", "Only-Session/logs.jsonl", "Only-Session/events.jsonl.bak", "Only-Session/checkpoints/other/events.jsonl", ".hidden/events.jsonl", "cache/nested/events.jsonl"} {
		dirWrite(t, filepath.Join(root, path), copilotLog(filepath.Base(filepath.Dir(path)), "DO_NOT_PROJECT"), false)
	}
	for name, raw := range map[string]string{
		"mismatch":   string(copilotLog("MISMATCH", "DO_NOT_PROJECT")),
		"cache":      "{}\n",
		"malformed":  "{bad\n",
		"first":      "{}\n" + string(copilotLog("first", "DO_NOT_PROJECT")),
		"child":      `{"type":"session.start","agentId":"a","data":{"sessionId":"child"}}` + "\n",
		"checkpoint": `{"type":"session.start","checkpoint":true,"data":{"sessionId":"checkpoint"}}` + "\n",
		"oversized":  strings.Repeat(" ", maxCopilotHeader) + string(copilotLog("oversized", "DO_NOT_PROJECT")),
		"empty":      "",
		"partial":    `{"type":"session.start","data":{"sessionId":"partial"}}`,
	} {
		dirWrite(t, filepath.Join(root, name, "events.jsonl"), []byte(raw), false)
	}
	outside := t.TempDir()
	dirWrite(t, filepath.Join(outside, "linked-dir", "events.jsonl"), copilotLog("linked-dir", "DO_NOT_PROJECT"), false)
	dirWrite(t, filepath.Join(outside, "events.jsonl"), copilotLog("linked-file", "DO_NOT_PROJECT"), false)
	if err := os.Symlink(filepath.Join(outside, "linked-dir"), filepath.Join(root, "linked-dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "linked-file"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "events.jsonl"), filepath.Join(root, "linked-file", "events.jsonl")); err != nil {
		t.Fatal(err)
	}
	d := dirTest(t, root, "copilot", "all", true)
	var events []Event
	if err := d.Run(t.Context(), time.Second, dirCollect(&events)); err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(events)
	if len(d.order) != 1 || !strings.Contains(string(encoded), "VISIBLE") || strings.Contains(string(encoded), "DO_NOT_PROJECT") ||
		!strings.Contains(string(encoded), "2 incomplete, 7 unsupported") || !strings.Contains(string(encoded), "directory.copilot_coverage") {
		t.Fatalf("unexpected admission: %s", encoded)
	}
	if d.options.Normalizer.EvidenceBudget.Used() != 0 {
		t.Fatal("observation leaked evidence budget")
	}
}

func TestCopilotHeaderAdmissionRecoveryAndGenerations(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "demo", "events.jsonl")
	first := copilotLog("demo", "FIRST")
	dirWrite(t, path, first[:16], false)
	d := dirTest(t, root, "copilot", "none", false)
	step := func(initial bool) []Event {
		t.Helper()
		var events []Event
		if err := d.scan(context.Background(), initial, dirCollect(&events)); err != nil {
			t.Fatal(err)
		}
		dirDrain(t, d, &events)
		return events
	}
	if e := step(true); len(e) != 1 || e[0].Kind != "directory.copilot_coverage" || !strings.Contains(e[0].Detail, "1 incomplete") {
		t.Fatalf("missing header warning: %+v", e)
	}
	if e := step(false); len(e) != 0 {
		t.Fatal("repeated unchanged warnings")
	}
	dirWrite(t, path, first[16:], true)
	next := step(false)
	if len(next) != 5 || next[0].Kind != "source.discovered" || next[1].Kind != "directory.copilot_coverage" || !strings.Contains(next[1].Detail, "0 incomplete") ||
		next[3].Content != "FIRST" || next[3].ObservationPhase != "discovered_history" || next[4].Kind != "source.ready" {
		t.Fatalf("completion: %+v", next)
	}
	dirWrite(t, path, copilotLog("different", "DO_NOT_PROJECT"), false)
	bad := step(false)
	if len(bad) != 2 || bad[0].Kind != "directory.copilot_coverage" || bad[1].Kind != "source.unavailable" {
		t.Fatalf("mismatch exposed: %+v", bad)
	}
	dirWrite(t, path, copilotLog("demo", "RECOVERED"), false)
	restored := step(false)
	last := restored[len(restored)-1]
	if last.SessionID != "demo" || last.Source.Generation != 2 || last.Content != "RECOVERED" || last.ObservationPhase != "replacement_history" {
		t.Fatalf("wrong recovery boundary: %+v", restored)
	}
	dirWrite(t, path, copilotLog("other", "DO_NOT_PROJECT"), true)
	if e := step(false); len(e) != 2 || e[0].Kind != "record.invalid" || e[1].Kind != "record.invalid" || e[1].ContentCaptured || e[1].SessionID != "" {
		t.Fatalf("switched session mid-source: %+v", e)
	}
	dirWrite(t, path, copilotLog("demo", "AFTER_TRUNCATION"), false)
	if e := step(false); len(e) != 3 || e[0].Kind != "source.truncated" || e[2].Source.Generation != 3 || e[2].Content != "AFTER_TRUNCATION" {
		t.Fatalf("truncation: %+v", e)
	}
}

func TestCopilotRevalidatesBeforeReadingAndHonorsSmallerHeaderLimit(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "sample", "events.jsonl")
	dirWrite(t, path, copilotLog("sample", "DO_NOT_PROJECT"), false)
	d := dirTest(t, root, "copilot", "all", false)
	var events []Event
	if err := d.scan(t.Context(), true, dirCollect(&events)); err != nil {
		t.Fatal(err)
	}
	dirWrite(t, path, copilotLog("other", "DO_NOT_PROJECT"), false)
	dirDrain(t, d, &events)
	if len(events) != 2 || events[1].Kind != "source.unavailable" {
		t.Fatalf("read from stale inventory: %+v", events)
	}
	dirWrite(t, path, copilotLog("sample", "DO_NOT_PROJECT"), false)
	d = dirTest(t, root, "copilot", "all", true)
	d.options.MaxRecordBytes = 16
	events = nil
	if err := d.Run(t.Context(), time.Second, dirCollect(&events)); err != nil {
		t.Fatal(err)
	}
	if len(d.order) != 0 || len(events) == 0 || !strings.Contains(events[0].Detail, "1 unsupported") {
		t.Fatalf("ignored byte bound: %+v", events)
	}
}
