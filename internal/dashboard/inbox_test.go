package dashboard

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func inboxFailure(at time.Time) observe.Event {
	failed := true
	return observe.Event{
		Agent: "codex", Kind: "tool.result", IsError: &failed, SessionID: "private-session",
		TimeStatus: "source", OccurredAt: at.Format(time.RFC3339Nano), ObservationPhase: "history",
		Source:       observe.Source{Kind: "jsonl", Path: "private-path", ReaderID: "private-reader", Generation: 1, Offset: 30, EndOffset: 50},
		RecordDigest: sha256.Sum256([]byte("private-output")),
	}
}

func markInboxReady(s *Store, e observe.Event) {
	s.Apply(observe.Event{Agent: e.Agent, Kind: "source.ready", Source: e.Source, AgentContext: e.AgentContext})
}

func TestInboxIdentityAcrossReads(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	failure := inboxFailure(now)
	read := func(e observe.Event, prefix string) (*Store, inboxItem) {
		t.Helper()
		s := NewStore(false)
		first := e
		first.Source.Offset, first.Source.EndOffset = 0, 30
		first.Kind = "record.ignored"
		first.RecordDigest = sha256.Sum256([]byte(prefix))
		s.ApplyBatch([]observe.Event{first, e})
		if f := s.menu(now, 1); len(f.Inbox) != 0 || f.Omitted != 1 {
			t.Fatal("persisted intermediate indexing state")
		}
		markInboxReady(s, e)
		f := s.menu(now, 1)
		if len(f.Inbox) != 1 || f.Omitted != 0 || len(f.Inbox[0].ID) != 32 || f.Inbox[0].Live {
			t.Fatal("expected a single historical finding")
		}
		return s, f.Inbox[0]
	}
	s, initial := read(failure, "prefix")
	restarted := failure
	restarted.Source.ReaderID = "different"
	restarted.Source.Generation = 2
	_, reloaded := read(restarted, "prefix")
	if initial.ID != reloaded.ID || initial.Source != reloaded.Source || initial.Target == reloaded.Target {
		t.Fatal("restart must preserve identity and refresh the shortcut")
	}
	_, changed := read(restarted, "PREFIX")
	if changed.ID == initial.ID {
		t.Fatal("rewritten prefix reused review state")
	}
	restarted.RecordDigest = sha256.Sum256([]byte("different-output"))
	restarted.ObservationPhase = "replacement_history"
	s.Apply(restarted)
	markInboxReady(s, restarted)
	if f := s.menu(now, 1); len(f.Inbox) != 1 || f.Inbox[0].ID == initial.ID || f.Inbox[0].Live {
		t.Fatal("replacement must reopen silently")
	}

	// Additional nonfailure records cannot change the frozen failure identity.
	later := restarted
	later.Kind = "message.user"
	later.Source.Offset, later.Source.EndOffset = 50, 70
	later.RecordDigest = sha256.Sum256([]byte("more work"))
	old := s.menu(now, 1).Inbox[0]
	s.Apply(later)
	if s.menu(now, 1).Inbox[0] != old {
		t.Fatal("unrelated append reopened the review")
	}
	later.Kind = "tool.result"
	later.Source.Offset, later.Source.EndOffset = 70, 90
	later.RecordDigest = restarted.RecordDigest
	later.ObservationPhase = "update"
	s.Apply(later)
	f := s.menu(now, 1)
	if len(f.Inbox) != 1 || f.Inbox[0].ID == old.ID || !f.Inbox[0].Live {
		t.Fatal("same-time retry was not distinguished")
	}
	// A second result block within one native record has no second digest.
	later.RecordDigest = [32]byte{}
	later.Source.BlockIndex = 1
	s.Apply(later)
	if s.menu(now, 1).Inbox[0].ID == f.Inbox[0].ID {
		t.Fatal("collapsed different blocks of one record")
	}
}

func TestInboxWaitsForReplayBoundary(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	a, b := inboxFailure(now.Add(-time.Minute)), inboxFailure(now)
	a.Source.Offset, a.Source.EndOffset = 0, 30
	s := NewStore(false)
	s.ApplyBatch([]observe.Event{a, b})
	markInboxReady(s, b)
	reviewed := s.menu(now, 1).Inbox[0].ID

	for _, scenario := range []string{"rotation", "initial read recovery"} {
		t.Run(scenario, func(t *testing.T) {
			store, first, last := s, a, b
			if scenario == "rotation" {
				first.Source.Generation++
				last.Source.Generation++
				first.ObservationPhase, last.ObservationPhase = "replacement_history", "replacement_history"
				store.Apply(observe.Event{Agent: first.Agent, Kind: "source.replaced", Source: first.Source})
			} else {
				store = NewStore(false)
			}
			store.Apply(first)
			if scenario == "initial read recovery" {
				for _, kind := range []string{"source.unavailable", "source.available"} {
					store.Apply(observe.Event{Agent: first.Agent, Kind: kind, Source: first.Source})
				}
			}
			checkWaiting := func() {
				t.Helper()
				f := store.menu(now, 1)
				if len(f.Inbox) != 0 || f.Omitted != 1 || f.Count != 1 || len(f.Items) != 1 {
					t.Fatal("partial replay must affect the menu only")
				}
			}
			checkWaiting()
			store.Apply(last)
			checkWaiting()
			markInboxReady(store, last)
			f := store.menu(now, 1)
			if f.Omitted != 0 || len(f.Inbox) != 1 || f.Inbox[0].ID != reviewed || f.Inbox[0].Live {
				t.Fatal("complete replay must preserve the reviewed finding")
			}
		})
	}
}

func TestInboxWindowAndNotificationEligibility(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, phase := range []string{"history", "discovered_history", "replacement_history", "update", ""} {
		s := NewStore(false)
		e := inboxFailure(now)
		e.ObservationPhase = phase
		e.AgentContext.ParentThreadID = "private-parent"
		s.Apply(e)
		markInboxReady(s, e)
		at := func(duration time.Duration) menuFrame { return s.menu(now.Add(duration), 1) }
		if row := at(5 * time.Minute).Inbox[0]; !row.Worker || row.Live != (phase == "update") {
			t.Fatalf("incorrect eligibility for %q", phase)
		}
		if at(5*time.Minute + time.Nanosecond).Inbox[0].Live {
			t.Fatal("stale failure may not alert")
		}
		if f := at(7 * 24 * time.Hour); len(f.Inbox) != 1 || len(f.Items) != 0 || f.Count != 0 {
			t.Fatal("inbox should outlast menu")
		}
		if f := at(7*24*time.Hour + time.Nanosecond); len(f.Inbox) != 0 || f.Omitted != 0 {
			t.Fatal("seven day cutoff not applied")
		}
		if f := at(-time.Nanosecond); len(f.Inbox) != 0 || f.Undated != 1 {
			t.Fatal("future record admitted")
		}
		e.PartialRecord = true
		s.Apply(e)
		if f := at(0); len(f.Inbox) != 0 || f.Omitted != 1 {
			t.Fatal("partial record inherited review identity")
		}
	}
}

func TestInboxBoundAndPrivacy(t *testing.T) {
	s := NewStore(false)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 204; i++ {
		e := inboxFailure(now.Add(-time.Duration(i/2) * time.Second))
		e.Agent = "claude"
		e.Source.Path = fmt.Sprintf("private-project/private-parent/subagents/%d", i)
		s.Apply(e)
		markInboxReady(s, e)
	}
	f := s.menu(now, 1)
	if len(f.Inbox) != 200 || f.Omitted != 4 || f.Count != 204 || len(f.Items) != 5 || !slices.Equal(f.Inbox, s.menu(now, 1).Inbox) {
		t.Fatal("incorrect bound, unstable ordering or changed menu")
	}
	for i, row := range f.Inbox {
		if row.At != now.Unix()-int64(i/2) || !row.Worker || i%2 == 1 && row.Source <= f.Inbox[i-1].Source {
			t.Fatal("unexpected row order or worker status")
		}
	}
	f.URL = "http://127.0.0.1:65535/#token=" + strings.Repeat("a", 64)
	wire, err := json.Marshal(f)
	if err != nil || len(wire)+1 >= 64<<10 || strings.Contains(string(wire), "private-") {
		t.Fatal("unsafe or oversized frame")
	}
	public, err := json.Marshal(s.Snapshot())
	if err != nil || strings.Contains(string(public), f.Inbox[0].ID) {
		t.Fatal("private review ID appeared in dashboard API")
	}
}
