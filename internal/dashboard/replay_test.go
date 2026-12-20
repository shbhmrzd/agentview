package dashboard

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func TestReplayReturnsCarryStateWithoutPrivateHandbackFields(t *testing.T) {
	for _, tc := range []struct {
		capture bool
		state   string
		want    string
	}{
		{true, "completed", "completed"},
		{true, "async_launched", "async_launched"},
		{false, "completed", ""},
		{true, "unrecognized-private", ""},
	} {
		entry, ok := displayEvent(observe.Event{
			Kind: "tool.result", ContentCaptured: tc.capture, Inherited: true,
			AgentReturn: &observe.AgentReturn{Status: tc.state, Content: "private-return", CallID: "private-call"},
		})
		data, err := json.Marshal(entry)
		if err != nil || !ok || !entry.Inherited || entry.ReturnState != tc.want || strings.Contains(string(data), "private") {
			t.Fatalf("unexpected replay projection for %v", tc)
		}
	}
}

func TestClaudeReturnHashInFrozenHistoryOnly(t *testing.T) {
	base := observe.Event{Agent: "claude", Kind: "tool.result", ToolName: "Agent", ContentCaptured: true,
		RelatedAgentIDs: []string{"review"}, Call: &observe.CallEvidence{Status: "paired"},
		Content: "outer receipt", AgentReturn: &observe.AgentReturn{Status: "completed", Content: "Reviewed\n"}}
	want := answerHash(observe.Event{ContentCaptured: true, Content: "Reviewed\n"})
	var history historyRead
	if entry, ok := history.entry(base); !ok || entry.ReturnHash != want || want == "" {
		t.Fatal("validated answer was not matched independently of the receipt")
	}
	if entry, _ := displayEvent(base); entry.ReturnHash != "" {
		t.Fatal("exposed hash in live activity")
	}
	for _, change := range []func(*observe.Event){
		func(e *observe.Event) { e.ContentCaptured = false },
		func(e *observe.Event) { e.ContentClipped = true },
		func(e *observe.Event) { e.Inherited = true },
		func(e *observe.Event) { e.PartialRecord = true },
		func(e *observe.Event) { e.Call = nil },
		func(e *observe.Event) { e.AgentReturn = nil },
		func(e *observe.Event) { e.RelatedAgentIDs = []string{"x", "y"} },
		func(e *observe.Event) {
			e.AgentReturn = &observe.AgentReturn{Status: "async_launched", Content: "Reviewed\n"}
		},
	} {
		e := base
		change(&e)
		if entry, _ := history.entry(e); entry.ReturnHash != "" {
			t.Fatal("ambiguous or unavailable return exposed")
		}
	}
}
