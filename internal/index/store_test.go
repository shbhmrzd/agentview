package index

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func openTestStore(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func assertStored(t *testing.T, s *Store, src Source, want Checkpoint, rows int) {
	t.Helper()
	if got, err := s.Progress(t.Context(), src); err != nil || got != want {
		t.Fatalf("progress = %+v, %v, want %+v", got, err, want)
	}
	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM events").Scan(&count); err != nil || count != rows {
		t.Fatalf("stored events = %d, %v, want %d", count, err, rows)
	}
}

func TestResumeAfterLostAcknowledgement(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	ctx := t.Context()
	src := Source{Provider: "claude", Scope: "local", Path: filepath.Join(dir, "session.jsonl")}
	request := Position{Offset: 2, Block: 1}
	batch := Batch{Through: 4, Digest: sha256.Sum256([]byte("q\na\n")), Events: []Event{
		{Position: Position{}, End: 2, Kind: "message.user"},
		{Position: Position{Offset: 2}, End: 4, Kind: "message.assistant"},
		{Position: request, End: 4, Kind: "tool.requested"},
	}}
	t.Run("commit before acknowledgement", func(t *testing.T) {
		s := openTestStore(t, dir)
		assertStored(t, s, src, Checkpoint{}, 0)
		if _, err := s.Apply(t.Context(), src, Checkpoint{}, batch); err != nil {
			t.Fatal(err)
		}
	})

	s := openTestStore(t, dir)
	want := Checkpoint{Generation: 1, Through: batch.Through, Digest: batch.Digest}
	if _, err := s.Apply(ctx, src, Checkpoint{}, batch); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale retry = %v, want ErrConflict", err)
	}
	assertStored(t, s, src, want, 3)

	result := Batch{Through: 6, Digest: sha256.Sum256([]byte("q\na\nr\n")), Events: []Event{
		{Position: Position{Offset: 4}, End: 6, Kind: "tool.result", Request: &request, Failed: true},
	}}
	if _, err := s.Apply(ctx, src, want, result); err != nil {
		t.Fatal(err)
	}
	assertStored(t, s, src, Checkpoint{Generation: 1, Through: 6, Digest: result.Digest}, 4)
	var got Position
	err := s.db.QueryRow("SELECT request_offset, request_block FROM events WHERE kind = 'tool.result'").Scan(&got.Offset, &got.Block)
	if err != nil || got != request {
		t.Fatalf("request = %+v, %v, want %+v", got, err, request)
	}
}

func TestFailedWritesPreserveCommittedBoundary(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	ctx := t.Context()
	s := openTestStore(t, dir)
	src := Source{Provider: "claude", Scope: "local", Path: filepath.Join(dir, "session.jsonl")}
	first := Batch{Through: 2, Digest: sha256.Sum256([]byte("q\n")), Events: []Event{{End: 2, Kind: "message.user"}}}
	cp, err := s.Apply(ctx, src, Checkpoint{}, first)
	if err != nil {
		t.Fatal(err)
	}
	next := Batch{Through: 4, Digest: sha256.Sum256([]byte("q\na\n")), Events: []Event{
		{Position: Position{Offset: 2}, End: 4, Kind: "message.assistant"},
		{Position: Position{Offset: 2, Block: 1}, End: 4, Kind: "tool.requested"},
	}}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.Apply(canceled, src, cp, next); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled write = %v", err)
	}
	assertStored(t, s, src, cp, 1)

	missing := Batch{Through: 4, Digest: next.Digest, Events: []Event{
		{Position: Position{Offset: 2}, End: 4, Kind: "tool.result", Request: &Position{Block: 1}},
	}}
	if _, err := s.Apply(ctx, src, cp, missing); err == nil {
		t.Fatal("accepted a link to a missing request")
	}
	missing.Events[0].Request = &Position{}
	if _, err := s.Apply(ctx, src, cp, missing); err == nil {
		t.Fatal("accepted a link to a user message")
	}
	assertStored(t, s, src, cp, 1)

	_, err = s.db.Exec(`CREATE TRIGGER fail_second_block BEFORE INSERT ON events
		WHEN NEW.block = 1 BEGIN SELECT RAISE(ABORT, 'forced write failure'); END`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(ctx, src, cp, next); err == nil || !strings.Contains(err.Error(), "forced write failure") {
		t.Fatalf("expected failure during second insert, got %v", err)
	}
	assertStored(t, s, src, cp, 1)
}

func TestRewriteRequiresExplicitNewGeneration(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	ctx := t.Context()
	s := openTestStore(t, dir)
	src := Source{Provider: "codex", Scope: "local", Path: filepath.Join(dir, "session.jsonl")}
	b := Batch{Through: 2, Digest: sha256.Sum256([]byte("q\n")), Events: []Event{{End: 2, Kind: "message.user"}}}
	cp, err := s.Apply(ctx, src, Checkpoint{}, b)
	if err != nil {
		t.Fatal(err)
	}
	b.Digest = sha256.Sum256([]byte("Q\n"))
	if _, err := s.Apply(ctx, src, cp, b); err == nil {
		t.Fatal("accepted changed digest at committed position")
	}
	assertStored(t, s, src, cp, 1)
	b.Reset = "source.rewritten"
	if _, err := s.Apply(ctx, src, cp, b); err != nil {
		t.Fatal(err)
	}
	want := Checkpoint{Generation: 2, Through: b.Through, Digest: b.Digest}
	assertStored(t, s, src, want, 2)

	// The same path under another provider starts its own history.
	other := src
	other.Provider = "claude"
	assertStored(t, s, other, Checkpoint{}, 2)
	b.Reset = ""
	if _, err := s.Apply(ctx, other, Checkpoint{}, b); err != nil {
		t.Fatal(err)
	}
	assertStored(t, s, other, Checkpoint{Generation: 1, Through: 2, Digest: b.Digest}, 3)
	assertStored(t, s, src, want, 3)
}

func TestPrivateDatabaseRejectsFutureSchema(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	t.Run("create future version", func(t *testing.T) {
		s := openTestStore(t, dir)
		for _, path := range []string{dir, filepath.Join(dir, "index.sqlite")} {
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm()&0077 != 0 {
				t.Errorf("%s is accessible outside the owner, mode %v", path, info.Mode())
			}
		}
		if _, err := s.db.Exec("PRAGMA user_version = 999"); err != nil {
			t.Fatal(err)
		}
	})
	if s, err := Open(t.Context(), dir); err == nil {
		s.Close()
		t.Fatal("reopened a newer index schema")
	}
}
