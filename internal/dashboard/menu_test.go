package dashboard

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func TestMenuCoverage(t *testing.T) {
	now := time.Now()
	s := NewStore(false)
	check := func(want string) {
		t.Helper()
		if got := s.menu(now, 2).Status; got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
	}
	check("indexing")
	a, b := Root{Agent: "codex", Path: "one", Status: "watching"}, Root{Agent: "claude", Path: "two", Status: "indexing"}
	s.SetRoot(a)
	s.SetRoot(b)
	check("indexing")
	b.Status = "unavailable"
	s.SetRoot(b)
	check("partial")
	a.Status = "unavailable"
	s.SetRoot(a)
	check("unavailable")
	a.Status = "watching"
	b.Status = "watching"
	s.SetRoot(a)
	s.SetRoot(b)
	check("ready")
	s.sessions["test"] = &Session{Agent: "codex", Status: "degraded"}
	check("partial")
	s.sessions["test"].Status = "watching"
	s.sessions["test"].Metrics.Partial = true
	check("partial")
	s.sessions["test"].Metrics.Partial = false
	s.diagnostics["dashboard.session_limit"]++
	check("partial")
}

func TestMenuCountsFailureSourcesAndBoundsRows(t *testing.T) {
	s := NewStore(false)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	root := Root{Agent: "codex", Path: "private-path", Status: "watching"}
	s.SetRoot(root)
	raw, _ := json.Marshal(s.menu(now, 1))
	if !strings.Contains(string(raw), `"items":[]`) {
		t.Fatalf("empty menu: %s", raw)
	}
	failed := true
	ev := observe.Event{Agent: "codex", Kind: "tool.result", IsError: &failed, TimeStatus: "source", SessionID: "private-session", Source: observe.Source{Generation: 1, ReaderID: "private-reader"}}
	send := func(i int, at string) {
		ev.Source.Path = fmt.Sprintf("private-path/%d", i)
		ev.OccurredAt = at
		s.Apply(ev)
	}
	for i := 0; i < 7; i++ {
		send(i, now.Add(-time.Duration(i)*time.Minute).Format(time.RFC3339Nano))
	}
	send(7, now.Add(-24*time.Hour).Format(time.RFC3339Nano))
	send(8, now.Add(-24*time.Hour-time.Nanosecond).Format(time.RFC3339Nano))
	send(9, "")
	send(10, "not a timestamp")
	send(11, now.Add(time.Second).Format(time.RFC3339Nano))
	ev.Inherited = true
	send(12, now.Format(time.RFC3339Nano))
	ev.Inherited = false
	f := s.menu(now, 1)
	if f.Count != 8 || f.Undated != 3 || len(f.Items) != 5 || f.Sources != 13 {
		t.Fatalf("unexpected frame: %+v", f)
	}
	for i, it := range f.Items {
		if it.At != now.Unix()-int64(i)*60 || it.Kind != "tool" || len(it.Target) != 32 {
			t.Fatalf("row %d: %+v", i, it)
		}
	}
	raw, _ = json.Marshal(f)
	if strings.Contains(string(raw), "private-") {
		t.Fatalf("private data in %s", raw)
	}
	target := f.Items[0].Target
	var match bool
	for _, v := range s.Snapshot().Sessions {
		if v.MenuTarget == target && v.Path == "private-path/0" {
			match = true
		}
	}
	if !match {
		t.Fatal("dashboard cannot resolve shortcut")
	}
	// Later passes are not evidence that an older failure ceased to exist.
	ok := false
	ev.IsError = &ok
	send(0, now.Format(time.RFC3339Nano))
	if s.menu(now, 1).Items[0].Target != target {
		t.Fatal("pass changed failure target")
	}
	ev.IsError = &failed
	send(0, now.Format(time.RFC3339Nano))
	newer := s.menu(now, 1)
	if newer.Count != 8 || newer.Items[0].Target == target {
		t.Fatal("same-time retry should replace shortcut without double counting")
	}
	ev.Source.Generation++
	send(0, now.Format(time.RFC3339Nano))
	if s.menu(now, 1).Items[0].Target == target {
		t.Fatal("source replacement reused target")
	}
	beforeRestart := s.menu(now, 1).Items[0].Target
	ev.Source.ReaderID = "new-reader"
	ev.Kind = "source.ready"
	send(0, now.Format(time.RFC3339Nano))
	if s.menu(now, 1).Items[0].Target == beforeRestart {
		t.Fatal("reader change reused target")
	}
	ev.Kind = "tool.result"
	send(0, "")
	if got := s.menu(now, 1); got.Count != 7 || got.Undated != 4 {
		t.Fatal("undated last failure should supersede a dated failure")
	}
}

func TestDesktopIndexingByProvider(t *testing.T) {
	roots := []Root{{Agent: "rovo", Path: "one"}, {Agent: "rovo", Path: "two"}, {Agent: "codex", Path: "three"}}
	s := Snapshot{Roots: append([]Root(nil), roots[:1]...)}
	s.Roots[0].Status = "watching"
	if !desktopIndexing(roots, s)["rovo"] {
		t.Fatal("second store has not reported")
	}
	s.Roots = append(s.Roots, roots[1:]...)
	s.Roots[1].Status, s.Roots[2].Status = "indexing", "watching"
	s.Sessions = []Session{{Agent: "codex", Status: "indexing"}}
	if !desktopIndexing(roots, s)["rovo"] {
		t.Fatal("second store still indexing")
	}
	s.Roots[1].Status = "missing"
	if got := desktopIndexing(roots, s); len(got) != 1 || !got["codex"] {
		t.Fatalf("only Codex pending: %v", got)
	}
	s.Sessions[0].Status = "watching"
	if got := desktopIndexing(roots, s); len(got) != 0 {
		t.Fatalf("complete: %v", got)
	}
}
