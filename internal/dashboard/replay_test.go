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
