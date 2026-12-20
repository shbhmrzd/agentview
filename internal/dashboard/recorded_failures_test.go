package dashboard

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func TestRecordedFailureEligibility(t *testing.T) {
	yes, no := true, false
	for _, tc := range []struct {
		name  string
		event observe.Event
		want  bool
	}{
		{"process exit", observe.Event{Kind: "tool.result", Outcome: &observe.Outcome{Status: "failure"}}, true},
		{"api failure", observe.Event{Kind: "api.error", IsError: &yes}, true},
		{"hook failure", observe.Event{Kind: "hook.summary", IsError: &yes}, true},
		{"success", observe.Event{Kind: "tool.result", IsError: &no}, false},
		{"unknown", observe.Event{Kind: "tool.result", Outcome: &observe.Outcome{Status: "unknown"}}, false},
		{"unflagged", observe.Event{Kind: "api.error"}, false},
		{"other kind", observe.Event{Kind: "subagent.failed", IsError: &yes}, false},
		{"inherited", observe.Event{Agent: "codex", Kind: "tool.result", IsError: &yes, Inherited: true}, false},
		{"checkpoint replay", observe.Event{Agent: "copilot", Kind: "tool.result", IsError: &yes, CheckpointReplay: &yes}, false},
		{"current participant", observe.Event{Agent: "copilot", Kind: "tool.result", IsError: &yes, CheckpointReplay: &no}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := tc.event
			e.Source.Path = "session"
			store := NewStore(false)
			store.Apply(e)
			m := store.Snapshot().Sessions[0].Metrics
			if (m.FailureEvidence == 1) != tc.want || (m.LastFailureKind == e.Kind) != tc.want {
				t.Fatalf("unexpected metrics: %+v", m)
			}
			if (historyQuery{Kind: "recorded-failures"}).matches(e) != tc.want {
				t.Fatal("inventory and recorded-failures query disagree")
			}
			if (historyQuery{Kind: "failures"}).matches(e) != e.Failed() {
				t.Fatal("broader failures query changed")
			}
		})
	}
}

func TestRecordedFailureSourceOrderAndReset(t *testing.T) {
	for _, agent := range []string{"claude", "rovo"} {
		t.Run(agent, func(t *testing.T) {
			store := NewStore(false)
			e := sample("session")
			e.Agent = agent
			failed := true
			e.IsError = &failed
			e.Kind, e.TimeStatus, e.OccurredAt = "api.error", "source", "2026-12-19T10:30:00Z"
			store.Apply(e)
			e.Kind, e.OccurredAt = "hook.summary", "2026-12-19T10:20:00Z"
			store.Apply(e)
			latest := store.Snapshot().Sessions[0].Metrics
			if latest.FailureEvidence != 2 || latest.LastFailureKind != e.Kind || latest.LastFailureAt != e.OccurredAt {
				t.Fatalf("did not follow source order: %+v", latest)
			}
			e.Kind, e.TimeStatus, e.OccurredAt = "tool.result", "missing", ""
			store.Apply(e)
			e.IsError = nil
			e.Kind = "turn.ended"
			store.Apply(e)
			m := store.Snapshot().Sessions[0].Metrics
			if m.FailureEvidence != 3 || m.LastFailureKind != "tool.result" || m.LastFailureAt != "" {
				t.Fatalf("missing timestamp inherited another time: %+v", m)
			}
			b, err := json.Marshal(m)
			if err != nil || strings.Contains(string(b), "last_failure_at") {
				t.Fatalf("expected omitted timestamp: %s (%v)", b, err)
			}
			if agent == "rovo" {
				e.Kind = "snapshot.updated"
				e.Source.Revision = "new"
			} else {
				e.Source.Generation++
				e.Kind = "source.truncated"
			}
			store.Apply(e)
			m = store.Snapshot().Sessions[0].Metrics
			if m.FailureEvidence != 0 || m.LastFailureKind != "" || m.LastFailureAt != "" {
				t.Fatalf("replacement retained failure evidence: %+v", m)
			}
		})
	}
}

func TestRecordedFailuresMetadataHistory(t *testing.T) {
	const when = "2026-12-19T10:00:00Z"
	data := lookupMeta + lookupRequest + strings.Replace(lookupResult, "{", `{"timestamp":"`+when+`",`, 1)
	s, _, _ := lookupFixture(t, "codex", data, false)
	inventory := s.Store.Snapshot()
	m := inventory.Sessions[0].Metrics
	if m.FailureEvidence != 1 || m.LastFailureKind != "tool.result" || m.LastFailureAt != when {
		t.Fatalf("unexpected inventory: %+v", m)
	}
	page := outlineRequest(t, s, "kind=recorded-failures", 200)
	if !page.Searching || len(page.Events) != 1 || !page.Events[0].Error || page.Events[0].Kind != m.LastFailureKind || page.Events[0].Time != when {
		t.Fatalf("unexpected failure history: %+v", page)
	}
	for _, v := range []any{inventory, page} {
		b, err := json.Marshal(v)
		if err != nil || strings.Contains(string(b), "SECRET_") {
			t.Fatalf("metadata privacy: %s (%v)", b, err)
		}
	}
}
