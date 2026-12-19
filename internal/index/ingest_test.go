package index

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func writeTranscript(t *testing.T, src Source, data []byte) {
	t.Helper()
	if err := os.WriteFile(src.Path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestIndexFileResumesAtCompleteRecord(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "claude.synthetic.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.SplitAfterN(data, []byte("\n"), 4)
	prefix := len(lines[0]) + len(lines[1])
	end := prefix + len(lines[2])
	dir := filepath.Join(t.TempDir(), "index")
	src := Source{Provider: "claude", Scope: "local", Path: filepath.Join(t.TempDir(), "session.jsonl")}
	first := Checkpoint{Generation: 1, Through: int64(prefix), Digest: sha256.Sum256(data[:prefix])}
	t.Run("request and incomplete result", func(t *testing.T) {
		s := openTestStore(t, dir)
		writeTranscript(t, src, data[:prefix+20])
		got, err := s.IndexFile(t.Context(), src)
		if err != nil || got != (Report{Checkpoint: first, Indexed: 3, Pending: true}) {
			t.Fatalf("initial index = %+v, %v", got, err)
		}
		assertStored(t, s, src, first, 3)
	})

	ctx := t.Context()
	writeTranscript(t, src, data[:end])
	s := openTestStore(t, dir)
	if err := s.Verify(ctx, src, first); err != nil {
		t.Fatalf("append invalidated committed prefix: %v", err)
	}
	final := Checkpoint{Generation: 1, Through: int64(end), Digest: sha256.Sum256(data[:end])}
	for _, want := range []int{1, 0} {
		got, err := s.IndexFile(ctx, src)
		if err != nil || got != (Report{Checkpoint: final, Indexed: want}) {
			t.Fatalf("resume = %+v, %v, want %d new events", got, err, want)
		}
		assertStored(t, s, src, final, 4)
	}
	if err := s.Verify(ctx, src, first); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale checkpoint verification = %v", err)
	}
	hits, err := s.Search(ctx, Query{Tool: "bash", FailuresOnly: true, Limit: 10})
	if err != nil || len(hits) != 1 || hits[0].Request == nil || *hits[0].Request != (Position{Offset: int64(len(lines[0])), Block: 1}) {
		t.Fatalf("request not linked across restart: %+v, %v", hits, err)
	}
	if !hits[0].OccurredAt.Equal(time.Date(2026, 11, 12, 12, 0, 3, 0, time.UTC)) {
		t.Fatalf("unexpected recorded time: %v", hits[0].OccurredAt)
	}
}

func TestIndexFileRetainsGenerations(t *testing.T) {
	ctx := t.Context()
	s := openTestStore(t, filepath.Join(t.TempDir(), "index"))
	src := Source{Provider: "claude", Scope: "local", Path: filepath.Join(t.TempDir(), "session.jsonl")}
	line := []byte(`{"type":"user","message":{"content":"abc"}}` + "\n")
	writeTranscript(t, src, line)
	first, err := s.IndexFile(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	writeTranscript(t, src, bytes.ReplaceAll(line, []byte("abc"), []byte("xyz")))
	if err := s.Verify(ctx, src, first.Checkpoint); !errors.Is(err, observe.ErrPrefixChanged) {
		t.Fatalf("same-size rewrite verification = %v", err)
	}
	assertStored(t, s, src, first.Checkpoint, 1)
	second, err := s.IndexFile(ctx, src)
	if err != nil || second.Reset != "source.rewritten" || second.Checkpoint.Generation != 2 || second.Indexed != 1 {
		t.Fatalf("rewrite = %+v, %v", second, err)
	}
	writeTranscript(t, src, []byte("{"))
	empty := Checkpoint{Generation: 3, Digest: sha256.Sum256(nil)}
	got, err := s.IndexFile(ctx, src)
	if err != nil || got != (Report{Checkpoint: empty, Reset: "source.truncated", Pending: true}) {
		t.Fatalf("truncation = %+v, %v", got, err)
	}
	if err := os.Rename(src.Path, src.Path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := s.Verify(ctx, src, empty); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing source verification = %v", err)
	}
	if got, err := s.IndexFile(ctx, src); !errors.Is(err, os.ErrNotExist) || got.Checkpoint != empty {
		t.Fatalf("missing = %+v, %v", got, err)
	}
	assertStored(t, s, src, empty, 2)
}

func TestIndexFileMetadataOnly(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "index")
	s := openTestStore(t, dir)
	src := Source{Provider: "claude", Scope: "local", Path: filepath.Join(t.TempDir(), "session.jsonl")}
	const line = `{"type":"assistant","sessionId":"PRIVATE_session","cwd":"/PRIVATE_project","message":{"content":[{"type":"text","text":"PRIVATE_text"},{"type":"tool_use","id":"PRIVATE_id","name":"PRIVATE_tool","input":{"cmd":"PRIVATE_cmd"}}]}}`
	writeTranscript(t, src, []byte(line+"\n"))
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.IndexFile(canceled, src); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled index = %v", err)
	}
	snapshot := src
	snapshot.Provider = "rovo"
	if _, err := s.IndexFile(ctx, snapshot); err == nil {
		t.Fatal("accepted a snapshot as JSONL")
	}
	assertStored(t, s, src, Checkpoint{}, 0)
	if _, err := s.IndexFile(ctx, src); err != nil {
		t.Fatal(err)
	}
	hits, err := s.Search(ctx, Query{Tool: "other", ProjectKey: ProjectKey("/PRIVATE_project"), Limit: 10})
	if err != nil || len(hits) != 1 || !hits[0].OccurredAt.IsZero() {
		t.Fatalf("metadata = %+v, %v", hits, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil || bytes.Contains(data, []byte("PRIVATE_")) {
			t.Fatalf("metadata privacy check failed in %s: %v", entry.Name(), err)
		}
	}
}
