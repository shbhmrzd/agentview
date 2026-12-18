package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func TestSnapshotCLIWindowsCursorsAndByteLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "context.json")
	document := `{"id":"session","message_history":[{"kind":"response","parts":[` + strings.Repeat(`{"part_kind":"thinking","content":"NEVER_SHOW_PRIVATE"},{"part_kind":"text","content":"older"},`, 300) + `{"part_kind":"text","content":"latest"}]}]}`
	if err := os.WriteFile(path, []byte(document), 0600); err != nil {
		t.Fatal(err)
	}
	inspect := func(extra ...string) ([]observe.Event, string, int) {
		t.Helper()
		var out, errOut bytes.Buffer
		args := append([]string{"inspect", "--agent", "rovo", "--file", path, "--format", "jsonl"}, extra...)
		code := run(context.Background(), args, &out, &errOut)
		if strings.Contains(out.String(), "NEVER_SHOW_PRIVATE") {
			t.Fatal("private content leaked")
		}
		var events []observe.Event
		decoder := json.NewDecoder(&out)
		for decoder.More() {
			var event observe.Event
			if err := decoder.Decode(&event); err != nil {
				t.Fatal(err)
			}
			events = append(events, event)
		}
		return events, errOut.String(), code
	}
	events, stderr, code := inspect("--snapshot-window", "recent", "--snapshot-limit", "2", "--include-content")
	if code != 0 || len(events) != 3 || events[2].Content != "latest" || events[0].SnapshotCoverage == nil {
		t.Fatalf("recent window failed: code=%d stderr=%s", code, stderr)
	}
	cursor := events[0].SnapshotCoverage.PreviousCursor
	events, stderr, code = inspect("--snapshot-cursor", cursor)
	if code != 0 || len(events) != 3 || events[0].SnapshotCoverage.ReturnedParts != 2 || events[1].ContentCaptured {
		t.Fatalf("cursor/metadata default failed: code=%d stderr=%s", code, stderr)
	}
	bounded, _, code := inspect("--snapshot-window", "recent", "--max-record-bytes", "64", "--include-content")
	if code != 0 || len(bounded) != 1 || bounded[0].Kind != "snapshot.oversized" || bounded[0].ContentCaptured {
		t.Fatal("recent window bypassed whole-document byte limit")
	}
	_, _, code = inspect("--snapshot-cursor", cursor, "--max-record-bytes", "64")
	if code != 1 {
		t.Fatal("unavailable cursor page reported success")
	}
	var text, textErr bytes.Buffer
	if code := run(context.Background(), []string{"inspect", "--agent", "rovo", "--file", path, "--snapshot-window", "recent", "--snapshot-limit", "2", "--format", "text"}, &text, &textErr); code != 0 || !strings.Contains(text.String(), "299 earlier") || !strings.Contains(text.String(), "300 private parts excluded") || !strings.Contains(text.String(), "--snapshot-cursor") {
		t.Fatalf("coverage not visible in text mode: %s %s", text.String(), textErr.String())
	}
	before, err := os.ReadFile(path)
	if err != nil || string(before) != document {
		t.Fatal("inspection modified source")
	}
	if err := os.WriteFile(path, []byte(`{"id":"session","message_history":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	events, stderr, code = inspect("--snapshot-cursor", cursor, "--include-content")
	if code != 1 || len(events) != 1 || events[0].Kind != "snapshot.cursor_stale" || !strings.Contains(stderr, "new snapshot window") {
		t.Fatal("stale page accepted after pruning")
	}
}

func TestSnapshotCLIRejectsInapplicableFlags(t *testing.T) {
	for _, args := range [][]string{
		{"inspect", "--agent", "claude", "--file", "unused", "--snapshot-window", "recent"},
		{"inspect", "--agent", "claude", "--dir", "unused", "--snapshot-window", "recent"},
		{"follow", "--agent", "rovo", "--file", "unused", "--snapshot-cursor", "cursor"},
		{"inspect", "--agent", "rovo", "--file", "unused", "--snapshot-limit", "2"},
		{"inspect", "--agent", "rovo", "--file", "unused", "--snapshot-window", "recent", "--snapshot-limit", "255"},
		{"inspect", "--agent", "rovo", "--file", "unused", "--snapshot-window", "recent", "--snapshot-cursor", "cursor"},
	} {
		var out, errOut bytes.Buffer
		if code := run(context.Background(), args, &out, &errOut); code != 2 || out.Len() != 0 {
			t.Fatalf("invalid selection flags accepted: %v code=%d stderr=%s", args, code, errOut.String())
		}
	}
}
