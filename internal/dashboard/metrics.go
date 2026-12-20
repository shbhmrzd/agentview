package dashboard

import (
	"math/big"

	"github.com/shbhmrzd/agentview/internal/observe"
)

// Metrics describe records in the currently indexed source generation. They
// are not execution outcomes or cross-source billing totals.
type Metrics struct {
	FailureEvidence    uint64                 `json:"failure_evidence"`
	LastFailureKind    string                 `json:"last_failure_kind,omitempty"`
	LastFailureAt      string                 `json:"last_failure_at,omitempty"`
	UnsupportedRecords uint64                 `json:"unsupported_records"`
	UnknownOutcomes    uint64                 `json:"unknown_outcomes"`
	ReportedStats      *observe.ReportedStats `json:"reported_stats,omitempty"`
	Compactions        uint64                 `json:"compactions"`
	HookErrors         uint64                 `json:"hook_errors"`
	APIErrors          uint64                 `json:"api_errors"`
	InheritedRecords   uint64                 `json:"inherited_records"`
	Messages           uint64                 `json:"messages"`
	ToolCalls          uint64                 `json:"tool_calls"`
	ToolResults        uint64                 `json:"tool_results"`
	ReportedErrors     uint64                 `json:"reported_errors"`
	Turns              uint64                 `json:"turns"`
	LastTurn           string                 `json:"last_turn"`
	Usage              *observe.TokenUsage    `json:"usage,omitempty"`
	UsageBasis         string                 `json:"usage_basis,omitempty"`
	UsageAt            string                 `json:"usage_at,omitempty"`
	Partial            bool                   `json:"partial"`
	Tools              map[string]ToolMetric  `json:"tools"`
	claude             *claudeUsage
}

type ToolMetric struct {
	Calls   uint64 `json:"calls"`
	Results uint64 `json:"results"`
	Errors  uint64 `json:"errors"`
	Timed   uint64 `json:"timed"`
	TotalMS int64  `json:"total_ms"`
}

const maxClaudeMessages = 10000

// Each accepted usage snapshot replaces all four fields for its message.
// Keep exact sums so a later correction can recover from int64 overflow.
type claudeUsage struct {
	latest   map[string][4]int64 // input, cache read, cache write, output. -1 means missing.
	reported [4]int
	sums     [4]big.Int
	limited  bool
}

func (m *Metrics) applyClaudeUsage(e observe.Event) {
	if m.claude == nil {
		m.claude = &claudeUsage{latest: make(map[string][4]int64)}
	}
	c := m.claude
	if c.limited {
		return
	}
	old, replaced := c.latest[e.UsageID]
	if e.UsageID == "" || !replaced && len(c.latest) >= maxClaudeMessages {
		// No subsequent replacement can account for a message we lost.
		m.claude = &claudeUsage{limited: true}
		m.Partial = true
		m.Usage, m.UsageBasis, m.UsageAt = nil, "", ""
		return
	}
	messages := len(c.latest)
	if !replaced {
		messages++
	}
	var latest [4]int64
	var values [4]*int64
	var amount, total big.Int
	complete := true
	for i, next := range [4]*int64{e.Usage.Input, e.Usage.Cached, e.Usage.CacheWrite, e.Usage.Output} {
		sum := &c.sums[i]
		if replaced && old[i] >= 0 {
			sum.Sub(sum, amount.SetInt64(old[i]))
			c.reported[i]--
		}
		latest[i] = -1
		if next != nil && *next >= 0 {
			latest[i] = *next
			sum.Add(sum, amount.SetInt64(*next))
			c.reported[i]++
		}
		if c.reported[i] != messages || !sum.IsInt64() {
			complete = false
			continue
		}
		n := sum.Int64()
		values[i] = &n
		total.Add(&total, sum)
	}
	c.latest[e.UsageID] = latest
	m.Usage = &observe.TokenUsage{Input: values[0], Cached: values[1], CacheWrite: values[2], Output: values[3]}
	if complete && total.IsInt64() {
		n := total.Int64()
		m.Usage.Total = &n
	}
	m.UsageBasis, m.UsageAt = "claude_message_totals", e.OccurredAt
}

// recordedFailure defines the evidence counted in the inventory and in its
// matching history search. Other views can still inspect replayed failures.
func recordedFailure(e observe.Event) bool {
	if e.Inherited || (e.Agent == "copilot" && e.CheckpointReplay != nil && *e.CheckpointReplay) {
		return false
	}
	switch e.Kind {
	case "tool.result", "api.error", "hook.summary":
		return e.Failed()
	}
	return false
}

func (m *Metrics) apply(e observe.Event) *int64 {
	if e.Inherited {
		m.InheritedRecords++
		return nil
	}
	if m.Tools == nil {
		m.Tools = make(map[string]ToolMetric)
	}
	if e.Kind == "message.user" || e.Kind == "message.assistant" {
		m.Messages++
	}
	if recordedFailure(e) {
		m.FailureEvidence++
		// Source order wins even when clocks move backwards. A missing or
		// invalid timestamp must clear the previous record's time.
		m.LastFailureKind = e.Kind
		m.LastFailureAt = ""
		if e.TimeStatus == "source" {
			m.LastFailureAt = e.OccurredAt
		}
	}
	if e.Call != nil && e.Call.Status != "paired" && e.Call.Status != "pending" {
		m.Partial = true
	}
	if e.Stats != nil {
		copy := *e.Stats
		m.ReportedStats = &copy
	}
	switch e.Kind {
	case "record.unsupported":
		m.UnsupportedRecords++
	case "context.compacted":
		m.Compactions++
	case "hook.summary":
		if e.IsError != nil && *e.IsError {
			m.HookErrors++
		}
	case "api.error":
		m.APIErrors++
	case "turn.started":
		m.Turns++
		m.LastTurn = "started"
	case "turn.ended":
		m.LastTurn = "ended"
	case "turn.interrupted":
		m.LastTurn = "interrupted"
	case "record.oversized", "record.invalid", "record.excess_blocks":
		m.Partial = true
	}
	if e.Usage != nil {
		if e.UsageBasis == "claude_message" {
			m.applyClaudeUsage(e)
		} else if e.UsageBasis == "codex_thread_cumulative" || m.UsageBasis != "codex_thread_cumulative" {
			copy := *e.Usage
			m.Usage, m.UsageBasis, m.UsageAt = &copy, e.UsageBasis, e.OccurredAt
		}
	}
	if e.Kind == "tool.requested" {
		m.ToolCalls++
		name := e.ToolName
		if name == "" {
			name = "unnamed"
		}
		if _, ok := m.Tools[name]; !ok && len(m.Tools) >= 64 {
			name = "other"
		}
		metric := m.Tools[name]
		metric.Calls++
		m.Tools[name] = metric

	}
	if e.Kind == "tool.result" {
		m.ToolResults++
		if e.IsError == nil && (e.Outcome == nil || e.Outcome.Status == "unknown") {
			m.UnknownOutcomes++
		}
		if (e.IsError != nil && *e.IsError) || (e.Outcome != nil && e.Outcome.Status == "failure") {
			m.ReportedErrors++
		}
		if e.Call == nil || e.Call.Status != "paired" || e.Call.Request == nil {
			return nil
		}
		name := e.Call.Request.ToolName
		if name == "" {
			name = "unnamed"
		}
		if _, ok := m.Tools[name]; !ok {
			name = "other"
		}
		metric := m.Tools[name]
		metric.Results++
		if (e.IsError != nil && *e.IsError) || (e.Outcome != nil && e.Outcome.Status == "failure") {
			metric.Errors++
		}
		duration := e.Call.DurationMS
		if duration != nil {
			metric.Timed++
			metric.TotalMS += *duration
		}
		m.Tools[name] = metric
		return duration
	}
	return nil
}

func (m Metrics) copy() Metrics {
	m.claude = nil
	if m.Usage != nil {
		usage := *m.Usage
		m.Usage = &usage
	}
	tools := make(map[string]ToolMetric, len(m.Tools))
	for key, metric := range m.Tools {
		tools[key] = metric
	}
	m.Tools = tools
	return m
}

func (m Metrics) summary() Metrics {
	m.claude, m.Tools = nil, nil
	if m.Usage != nil {
		usage := *m.Usage
		m.Usage = &usage
	}
	return m
}
