package dashboard

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func TestRovoSnapshotRootSelection(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(home, ".rovo", "sessions")
	legacy := filepath.Join(home, ".rovodev", "sessions")
	other := current + "-copy"
	snapshot := func(root string) Session {
		return Session{Agent: "rovo", CaptureMode: "snapshot_observation", SessionID: "native-rovo",
			Path: filepath.Join(root, "same", "session_context.json")}
	}
	for _, root := range []string{current, legacy, other} {
		path := snapshot(root).Path
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		// Identical IDs and revisions in different roots must still have distinct cursors.
		if err := os.WriteFile(path, []byte(rovoHistory(maxSessionEvents+1)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := NewServer(Options{
		Roots: []Root{{Agent: "codex", Path: other}, {Agent: "rovo", Path: current}, {Agent: "rovo", Path: legacy}},
		Poll:  time.Second, MaxRecordBytes: observe.DefaultMaxRecordBytes, IncludeContent: true,
	}, "127.0.0.1:7433")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)

	var previous string
	for _, root := range []string{current, legacy} {
		session := snapshot(root)
		w := httptest.NewRecorder()
		s.history(w, httptest.NewRequest("GET", "/api/history", nil), session)
		var page historyPage
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &page) != nil || page.Source.Path != session.Path ||
			len(page.Events) != maxSessionEvents || page.Previous == "" {
			t.Fatalf("missing or misrouted snapshot in %s (HTTP %d)", root, w.Code)
		}
		older, err := s.snapshotPage(t.Context(), session, page.Previous, true)
		if err != nil || len(older) != 2 || older[1].Content != "PUBLIC_000" {
			t.Fatalf("could not page back in %s: %v", root, err)
		}
		if previous != "" {
			cross, err := s.snapshotPage(t.Context(), session, previous, true)
			if err != nil || len(cross) != 1 || cross[0].Kind != "snapshot.cursor_stale" {
				t.Fatal("cursor was not bound to its original root")
			}
		}
		previous = page.Previous
		w = httptest.NewRecorder()
		s.export(w, httptest.NewRequest("GET", "/api/export", nil), session)
		body := w.Body.String()
		if w.Code != 200 || !strings.Contains(body, `"type":"coverage"`) ||
			strings.Contains(body, "PUBLIC_") || strings.Contains(body, root) {
			t.Fatalf("expected a redacted snapshot export from %s (HTTP %d)", root, w.Code)
		}
	}

	// Neither a matching string prefix nor another agent's root grants access.
	if _, err := s.snapshotPage(t.Context(), snapshot(other), "", true); err == nil {
		t.Fatal("read a source outside the configured Rovo roots")
	}
	t.Run("replaced directory", func(t *testing.T) {
		link := filepath.Dir(snapshot(legacy).Path)
		if err := os.Rename(link, link+".old"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Dir(snapshot(current).Path), link); err != nil {
			t.Skipf("cannot create a symlink: %v", err)
		}
		if _, err := s.snapshotPage(t.Context(), snapshot(legacy), "", true); err == nil {
			t.Fatal("followed a replaced session directory into a different Rovo root")
		}
	})
}
