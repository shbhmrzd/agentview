package dashboard

import (
	"encoding/json"
	"math"
	"strconv"
	"testing"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func claudeReport(id string, usage observe.TokenUsage) observe.Event {
	return observe.Event{
		Agent: "claude", Kind: "usage.snapshot", UsageID: id, UsageBasis: "claude_message",
		Usage: &usage, Source: observe.Source{Path: "session", Generation: 1},
	}
}

func TestClaudeUsageCoverageAndRecovery(t *testing.T) {
	s := NewStore(false)
	first := observe.TokenUsage{Input: counter(10), Cached: counter(3), CacheWrite: counter(0), Output: counter(8)}
	s.Apply(claudeReport("a", first))
	full := s.Snapshot().Sessions[0].Metrics
	// A later snapshot of the same message retracts an earlier reading.
	s.Apply(claudeReport("a", observe.TokenUsage{Input: counter(10)}))
	check := func(want string) {
		t.Helper()
		metrics := s.Snapshot().Sessions[0].Metrics
		got, err := json.Marshal(metrics.Usage)
		if err != nil || string(got) != want || metrics.Partial || metrics.UsageBasis != "claude_message_totals" {
			t.Fatalf("usage %s, want %s (partial %t, basis %q, err %v)", got, want, metrics.Partial, metrics.UsageBasis, err)
		}
	}
	check(`{"input_tokens":10}`)
	if full.Usage.Total == nil || *full.Usage.Total != 21 || full.claude != nil {
		t.Fatal("an earlier snapshot changed or retained internal per-message state")
	}
	second := observe.TokenUsage{Input: counter(5), Cached: counter(0), Output: counter(4)}
	s.Apply(claudeReport("b", second))
	check(`{"input_tokens":15}`)
	s.Apply(claudeReport("a", first))
	s.Apply(claudeReport("a", first))
	check(`{"input_tokens":15,"cached_input_tokens":3,"output_tokens":12}`)
	second.CacheWrite = counter(0)
	s.Apply(claudeReport("b", second))
	check(`{"input_tokens":15,"cached_input_tokens":3,"cache_write_input_tokens":0,"output_tokens":12,"total_tokens":30}`)
	first.Input, first.Output = nil, counter(0)
	s.Apply(claudeReport("a", first))
	check(`{"cached_input_tokens":3,"cache_write_input_tokens":0,"output_tokens":4}`)
}

func TestClaudeUsageOverflowAndRecovery(t *testing.T) {
	var m Metrics
	add := func(id string, input, output int64) {
		m.apply(claudeReport(id, observe.TokenUsage{
			Input: counter(input), Cached: counter(0), CacheWrite: counter(0), Output: counter(output),
		}))
	}
	add("a", math.MaxInt64, 1)
	if m.Usage.Input == nil || *m.Usage.Input != math.MaxInt64 || m.Usage.Total != nil {
		t.Fatal("combined total overflow must preserve individual counters")
	}
	add("b", math.MaxInt64, 1)
	add("c", 7, 0) // The input sum now exceeds even uint64.
	if m.Usage.Input != nil || m.Usage.Total != nil || m.Usage.Output == nil || *m.Usage.Output != 2 {
		t.Fatal("overflowed counter must stay unavailable without hiding output")
	}
	add("a", 4, 0)
	add("b", 1, 2)
	if m.Usage.Input == nil || *m.Usage.Input != 12 || m.Usage.Total == nil || *m.Usage.Total != 14 {
		t.Fatal("corrected counters did not recover")
	}
}

func TestClaudeUsageMessageLimit(t *testing.T) {
	var m Metrics
	for i := range maxClaudeMessages {
		m.apply(claudeReport(strconv.Itoa(i), observe.TokenUsage{Input: counter(1)}))
	}
	m.apply(claudeReport("0", observe.TokenUsage{Input: counter(2)}))
	if m.Partial || m.Usage.Input == nil || *m.Usage.Input != maxClaudeMessages+1 {
		t.Fatal("replacement at the limit lost coverage")
	}
	m.apply(claudeReport("extra", observe.TokenUsage{Input: counter(3)}))
	m.apply(claudeReport("0", observe.TokenUsage{Input: counter(4)}))
	if !m.Partial || m.Usage != nil || m.UsageAt != "" || m.UsageBasis != "" {
		t.Fatal("incomplete registry exposed stale usage")
	}
}
