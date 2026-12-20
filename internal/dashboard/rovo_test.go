package dashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func rovoHistory(count int) string {
	var messages []string
	for i := 0; i < count; i++ {
		messages = append(messages, fmt.Sprintf(`{"kind":"response","parts":[{"part_kind":"thinking","content":"EXCLUDED_PRIVATE"},{"part_kind":"text","content":"PUBLIC_%03d"}]}`, i))
	}
	return `{"id":"native-rovo","workspace_path":"/demo/context","fork_data":{"parent_id":"not-a-spawn"},"is_subagent":true,"message_history":[` + strings.Join(messages, ",") + `]}`
}

func TestRovoDashboardReplacementHistoryAndRecovery(t *testing.T) {
	for _, content := range []bool{false, true} {
		t.Run(fmt.Sprint(content), func(t *testing.T) {
			root, _ := filepath.EvalSymlinks(t.TempDir())
			path := filepath.Join(root, "one", "session_context.json")
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			write := func(path, data string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			replace := func(data string) {
				t.Helper()
				write(path+".tmp", data)
				if err := os.Rename(path+".tmp", path); err != nil {
					t.Fatal(err)
				}
			}
			data := rovoHistory(245)
			write(path, data)
			metadata := filepath.Join(filepath.Dir(path), "metadata.json")
			write(metadata, `{"title":"SECRET_TITLE","workspace_path":"/demo/sidecar","fork_data":{"parent_id":"not-a-spawn"}}`)
			s, err := NewServer(Options{Roots: []Root{{Agent: "rovo", Path: root}}, IncludeContent: content, Poll: 100 * time.Millisecond, MaxRecordBytes: observe.DefaultMaxRecordBytes}, "127.0.0.1:7433")
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() { defer close(done); s.Watch(ctx) }()
			defer func() { cancel(); <-done; s.Close() }()
			id := sourceID("rovo", path)
			wait := func(check func(Session, []Entry) bool) Session {
				t.Helper()
				deadline := time.Now().Add(5 * time.Second)
				for time.Now().Before(deadline) {
					item, entries, ok := s.Store.Session(id)
					if ok && check(item, entries) {
						return item
					}
					time.Sleep(10 * time.Millisecond)
				}
				item, entries, _ := s.Store.Session(id)
				t.Fatalf("condition timed out: status=%s revision=%s entries=%d", item.Status, item.SnapshotRevision, len(entries))
				return Session{}
			}
			request := func(endpoint string) *httptest.ResponseRecorder {
				t.Helper()
				r := httptest.NewRequest("GET", "http://"+s.authority+endpoint, nil)
				r.Header.Set("Authorization", "Bearer "+s.token)
				w := httptest.NewRecorder()
				s.Handler().ServeHTTP(w, r)
				return w
			}
			first := wait(func(s Session, e []Entry) bool { return s.Status == "watching" && s.Metadata != nil && len(e) == 120 })
			if first.LiveCount != 0 || first.LastUpdateAt != "" || first.SnapshotUpdatedAt != "" || first.Directory != "/demo/context" || first.Context.ParentThreadID != "" || first.GroupID != "" {
				t.Fatalf("incorrect identity/activity: %+v", first)
			}
			if (first.Title == "SECRET_TITLE") != content || first.Metrics.Messages != 120 || !first.Metrics.Partial {
				t.Fatalf("title/window metrics: %+v", first)
			}
			fetchPage := func(cursor string) historyPage {
				t.Helper()
				w := request("/api/history?id=" + id + "&cursor=" + url.QueryEscape(cursor))
				if w.Code != 200 {
					t.Fatalf("history %d: %s", w.Code, w.Body.String())
				}
				if strings.Contains(w.Body.String(), "EXCLUDED_PRIVATE") || strings.Contains(w.Body.String(), "PUBLIC_") != content {
					t.Fatal("history privacy")
				}
				var p historyPage
				if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
					t.Fatal(err)
				}
				return p
			}
			p := fetchPage("")
			if len(p.Events) != 120 || p.SnapshotCoverage.OmittedBefore != 125 || p.Previous == "" || p.Next != "" {
				t.Fatalf("recent coverage %+v", p.SnapshotCoverage)
			}
			older := fetchPage(p.Previous)
			if older.SnapshotCoverage.OmittedBefore != 5 || older.Next == "" {
				t.Fatal("backward cursor")
			}
			oldest := fetchPage(older.Previous)
			if len(oldest.Events) != 5 || oldest.Previous != "" {
				t.Fatal("oldest page")
			}
			if fetchPage(older.Next).Events[0].ID != p.Events[0].ID {
				t.Fatal("forward cursor identity changed")
			}
			for _, query := range []string{"&cursor=invalid", "&query=PUBLIC", "&call=test", "&kind=recorded-failures"} {
				if w := request("/api/history?id=" + id + query); w.Code != 400 {
					t.Fatalf("invalid query: %s = %d", query, w.Code)
				}
			}
			export := request("/api/export?id=" + id)
			if export.Code != 200 {
				t.Fatal(export.Body.String())
			}
			for _, secret := range []string{"SECRET_TITLE", "PUBLIC_", "EXCLUDED_PRIVATE", root, "native-rovo", first.SnapshotRevision, "previous_cursor"} {
				if strings.Contains(export.Body.String(), secret) {
					t.Fatalf("export leaked %s", secret)
				}
			}
			if !strings.Contains(export.Body.String(), `"complete":false`) || !strings.Contains(export.Body.String(), `"item_index"`) {
				t.Fatal("export coverage/provenance missing")
			}
			// A metadata-only save must update the title without replaying the snapshot.
			_, initialEntries, _ := s.Store.Session(id)
			initialSequence := initialEntries[0].Sequence
			write(metadata, `{"title":"NEW_TITLE","workspace_path":"/demo/other"}`)
			wait(func(s Session, _ []Entry) bool { return s.Metadata != nil && s.Metadata.Workspace == "/demo/other" })
			current, entries, _ := s.Store.Session(id)
			if current.SnapshotRevision != first.SnapshotRevision || current.SnapshotUpdatedAt != "" || entries[0].Sequence != initialSequence {
				t.Fatal("metadata replayed history")
			}
			if current.Directory != "/demo/context" {
				t.Fatal("sidecar overrode context workspace")
			}
			// Identical bytes in a new inode are not a new revision.
			seq := entries[0].Sequence
			replace(data)
			time.Sleep(250 * time.Millisecond)
			current, entries, _ = s.Store.Session(id)
			if current.Generation != first.Generation || entries[0].Sequence != seq {
				t.Fatal("same bytes replayed")
			}
			for _, bad := range []string{`{"id":`, strings.Repeat("x", observe.DefaultMaxRecordBytes+1), `{"id":"x","message_history":null}`} {
				replace(bad)
				wait(func(s Session, e []Entry) bool { return s.Status == "degraded" && len(e) == 120 })
				current, entries, _ = s.Store.Session(id)
				if current.SnapshotRevision != first.SnapshotRevision || entries[0].Sequence != seq {
					t.Fatal("invalid save discarded accepted view")
				}
				if w := request("/api/history?id=" + id); w.Code != 409 {
					t.Fatalf("invalid history status %d", w.Code)
				}
			}
			// A pruned valid snapshot replaces rather than appends; stale pages fail.
			replace(rovoHistory(3))
			next := wait(func(s Session, e []Entry) bool { return s.Status == "watching" && len(e) == 3 })
			if next.Metrics.Messages != 3 || next.LiveCount != 0 || next.LastUpdateAt != "" || next.SnapshotUpdatedAt == "" || next.Generation != first.Generation+1 {
				t.Fatal("pruning accumulated execution metrics")
			}
			if w := request("/api/history?id=" + id + "&cursor=" + url.QueryEscape(p.Previous)); w.Code != 409 || !strings.Contains(w.Body.String(), "snapshot.cursor_stale") {
				t.Fatal("stale cursor accepted")
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			wait(func(s Session, e []Entry) bool { return s.Status == "unavailable" && len(e) == 3 })
			replace(rovoHistory(3))
			wait(func(s Session, e []Entry) bool { return s.Status == "watching" && len(e) == 3 })
			current, _, _ = s.Store.Session(id)
			if current.Generation != next.Generation {
				t.Fatal("reappearance replayed same snapshot")
			}
			// Empty accepted snapshots clear prior messages. New sources are discovered.
			replace(rovoHistory(0))
			wait(func(s Session, e []Entry) bool {
				return s.Status == "watching" && len(e) == 0 && s.Metrics.Messages == 0
			})
			other := filepath.Join(root, "two")
			if err := os.Mkdir(other, 0700); err != nil {
				t.Fatal(err)
			}
			write(filepath.Join(other, "session_context.json"), rovoHistory(1))
			deadline := time.Now().Add(5 * time.Second)
			for len(s.Store.Snapshot().Sessions) != 2 && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			if len(s.Store.Snapshot().Sessions) != 2 {
				t.Fatal("new source not discovered")
			}
		})
	}
}

func TestRovoSnapshotToolPairsAndEviction(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	path := filepath.Join(root, "session_context.json")
	raw := `{"id":"tools","message_history":[{"kind":"response","parts":[{"part_kind":"tool-call","tool_name":"bash","tool_call_id":"call","args":{"command":"PAYLOAD"}}]},{"kind":"request","parts":[{"part_kind":"tool-return","tool_name":"bash","tool_call_id":"call","content":"RESULT","outcome":"denied"}]}]}`
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	for _, content := range []bool{false, true} {
		events, err := observe.ReadSnapshotWindow(context.Background(), root, path, "rovo", observe.NormalizerOptions{IncludeContent: content, SnapshotWindow: &observe.SnapshotWindow{Mode: "recent", Limit: 120}}, observe.DefaultMaxRecordBytes)
		if err != nil {
			t.Fatal(err)
		}
		store := NewStore(content)
		store.ApplyBatch(events)
		_, entries, _ := store.Session(sourceID("rovo", path))
		if len(entries) != 2 || entries[1].Request == nil || entries[1].Outcome.NativeStatus != "denied" || !entries[1].Error {
			t.Fatal("payload/result/native outcome not paired")
		}
		encoded, _ := json.Marshal(entries)
		if strings.Contains(string(encoded), "PAYLOAD") != content || strings.Contains(string(encoded), "RESULT") != content {
			t.Fatal("pair content policy")
		}
		// Global cache pressure reports an explicit evidence gap for snapshot views.
		for i := 0; i < maxLiveEvents; i++ {
			store.Apply(observe.Event{Agent: "codex", Kind: "message.user", ObservationPhase: "update", Source: observe.Source{Path: "other", Generation: 1}})
		}
		item, entries, _ := store.Session(sourceID("rovo", path))
		if len(entries) != 0 || item.SnapshotEvicted != 2 || item.SnapshotCount != 0 || !item.Metrics.Partial {
			t.Fatal("silent snapshot eviction")
		}
	}
}
