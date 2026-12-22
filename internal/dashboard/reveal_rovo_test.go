package dashboard

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func TestRevealRovoBoundToSelection(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	roots := []Root{
		{Agent: "rovo", Path: filepath.Join(home, ".rovo", "sessions")},
		{Agent: "rovo", Path: filepath.Join(home, ".rovodev", "sessions")},
	}
	for _, root := range roots {
		if err := os.MkdirAll(root.Path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	s, err := NewServer(Options{Roots: roots, Poll: time.Second, MaxRecordBytes: observe.DefaultMaxRecordBytes}, "127.0.0.1:7433")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	save := func(root Root, raw string) Session {
		t.Helper()
		path := filepath.Join(root.Path, "session_context.json")
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		options := observe.NormalizerOptions{SnapshotWindow: &observe.SnapshotWindow{Mode: "recent", Limit: maxSessionEvents}}
		events, err := observe.ReadSnapshotWindow(t.Context(), root.Path, path, "rovo", options, observe.DefaultMaxRecordBytes)
		if err != nil || len(events) == 0 || events[0].Kind != "snapshot.updated" {
			t.Fatalf("invalid fixture: %v", err)
		}
		s.Store.ApplyBatch(events)
		session, _, ok := s.Store.Session(sourceID("rovo", path))
		if !ok {
			t.Fatal("missing snapshot")
		}
		return session
	}
	data := rovoHistory(maxSessionEvents + 1)
	session, other := save(roots[1], data), save(roots[0], data)
	if revealRef(&session) == "" || revealRef(&session) == revealRef(&other) {
		t.Fatal("identical snapshots in distinct roots need distinct approvals")
	}
	page, err := s.revealRovo(t.Context(), session, "")
	if err != nil || page.Previous == "" || len(page.Events) != maxSessionEvents || page.Events[0].Content != "PUBLIC_001" {
		t.Fatalf("latest window unavailable: %v", err)
	}
	older, err := s.revealRovo(t.Context(), session, page.Previous)
	if err != nil || older.Previous != "" || len(older.Events) != 1 || older.Events[0].Content != "PUBLIC_000" {
		t.Fatalf("earlier window unavailable: %v", err)
	}
	raw, err := json.Marshal([]revealPage{page, older})
	if err != nil || strings.Contains(string(raw), "EXCLUDED_PRIVATE") || strings.Contains(string(raw), home) {
		t.Fatal("private part exposed")
	}
	_, entries, _ := s.Store.Session(session.ID)
	for _, entry := range entries {
		if entry.Captured || entry.Content != "" {
			t.Fatal("reveal contaminated the shared metadata store")
		}
	}
	reject := func(candidate Session, cursor string, want error) {
		t.Helper()
		got, err := s.revealRovo(t.Context(), candidate, cursor)
		if !errors.Is(err, want) || len(got.Events) != 0 || got.Previous != "" {
			t.Fatalf("unexpected reveal response: %v, want %v", err, want)
		}
	}
	reject(other, page.Previous, errRevealChanged)
	reject(session, "bad-cursor", errRevealChanged)
	wrong := session
	wrong.Path = other.Path
	reject(wrong, "", errRevealChanged)
	wrong = session
	wrong.SessionID = "other"
	reject(wrong, "", errRevealChanged)
	reject(wrong, page.Previous, errRevealChanged)
	if err := os.WriteFile(session.Path, []byte(strings.ReplaceAll(data, "PUBLIC", "SECRET")), 0600); err != nil {
		t.Fatal(err)
	}
	reject(session, "", errRevealChanged)
	reject(session, page.Previous, errRevealChanged)
	if err := os.WriteFile(session.Path, []byte(strings.Repeat(" ", observe.DefaultMaxRecordBytes+1)), 0600); err != nil {
		t.Fatal(err)
	}
	reject(session, "", errRevealLimit)
	const withTools = `{"id":"native-rovo","message_history":[
		{"kind":"request","parts":[{"part_kind":"system-prompt","content":"EXCLUDED_PRIVATE"},{"part_kind":"user-prompt","content":"USER"}]},
		{"kind":"response","parts":[{"part_kind":"tool-call","tool_name":"bash","tool_call_id":"call","args":{"command":"PAYLOAD"}}]},
		{"kind":"request","parts":[{"part_kind":"tool-return","tool_name":"bash","tool_call_id":"call","content":"RESULT","outcome":"denied"}]}
	]}`
	tools, err := s.revealRovo(t.Context(), save(roots[1], withTools), "")
	if err != nil || len(tools.Events) != 3 || tools.Events[0].Content != "USER" ||
		!strings.Contains(tools.Events[1].Content, "PAYLOAD") || tools.Events[2].Content != "RESULT" {
		t.Fatalf("expected only the prompt, tool input and result: %v", err)
	}
	long := strings.ReplaceAll(rovoHistory(1), "PUBLIC_000", strings.Repeat("x", maxContentBytes+1))
	clipped, err := s.revealRovo(t.Context(), save(roots[0], long), "")
	if err != nil || len(clipped.Events) != 1 || !clipped.Events[0].Clipped || len(clipped.Events[0].Content) != maxContentBytes {
		t.Fatalf("expected a bounded, marked excerpt: %v", err)
	}
}
