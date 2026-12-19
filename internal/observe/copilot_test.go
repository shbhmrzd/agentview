package observe

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestCopilotFixtureSessionMetadata(t *testing.T) {
	for _, capture := range []bool{false, true} {
		events := fixtureEvents(t, "copilot", capture)
		for _, e := range events {
			if e.WorkingDirectory != "/workspace/example" || e.AgentContext.Model != "example-model" {
				t.Fatalf("missing session metadata on %s: %+v", e.Kind, e)
			}
		}
		encoded, err := json.Marshal(events)
		if err != nil || bytes.Contains(encoded, []byte("OMITTED_")) {
			t.Fatalf("unexpected workspace or tool details: %s, %v", encoded, err)
		}
		if !capture && (bytes.Contains(encoded, []byte("Run the synthetic test")) || bytes.Contains(encoded, []byte("go test"))) {
			t.Fatal("metadata-only capture retained prompt or command")
		}
	}
}

func TestCopilotRootContextTransitions(t *testing.T) {
	n, err := NewNormalizer("copilot", false)
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	for _, step := range []struct {
		raw, kind, cwd, model string
	}{
		{`{"type":"session.start","data":{"sessionId":"s","context":{"cwd":"/one"},"selectedModel":"first"}}`, "session.metadata", "/one", "first"},
		{`{"type":"session.model_change","data":{"newModel":"second"}}`, "session.context", "/one", "second"},
		{`{"type":"session.context_changed","data":{"cwd":"/two"}}`, "session.context", "/two", "second"},
		{`{"type":"session.model_change","agentId":"child","data":{"newModel":"other"}}`, "record.ignored", "", ""},
		{`{"type":"assistant.message","agentId":"child","data":{"content":"answer"}}`, "message.assistant", "", ""},
		{`{"type":"assistant.turn_end","data":{}}`, "turn.ended", "/two", "second"},
		{`{"type":"session.model_deselected","data":{"previousModel":"second"}}`, "session.context", "/two", ""},
		{`{"type":"session.resume","data":{"context":{"cwd":"/three"},"selectedModel":"third"}}`, "session.context", "/three", "third"},
		{`{"type":"session.resume","data":{}}`, "session.context", "", ""},
		{`{"type":"session.start","data":{"sessionId":"s","context":{"cwd":"/four"},"selectedModel":"fourth"}}`, "session.metadata", "/four", "fourth"},
	} {
		events := n.Normalize(Record{Source: Source{Generation: 1}, Data: []byte(step.raw)}, time.Time{})
		if len(events) != 1 || events[0].SessionID != "s" || events[0].Kind != step.kind || events[0].WorkingDirectory != step.cwd || events[0].AgentContext.Model != step.model {
			t.Fatalf("%s: unexpected events %+v", step.raw, events)
		}
	}
	events := n.Normalize(Record{Source: Source{Generation: 2}, Data: []byte(`{"type":"user.message","data":{"content":"new"}}`)}, time.Time{})
	if events[0].SessionID != "" || events[0].WorkingDirectory != "" || events[0].AgentContext.Model != "" {
		t.Fatalf("replacement inherited context: %+v", events[0])
	}
}

func TestCopilotOptionalMetadataIsIndependent(t *testing.T) {
	n, err := NewNormalizer("copilot", true)
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	for _, tc := range []struct{ fields, cwd, model string }{
		{`"context":{"cwd":"/work"},"selectedModel":{"name":"SECRET"}`, "/work", ""},
		{`"context":["SECRET"],"selectedModel":"valid"`, "", "valid"},
		{`"context":{"cwd":false},"selectedModel":null`, "", ""},
		{`"context":{"cwd":"\u001b[2JSECRET"},"selectedModel":"SECRET\n"`, "", ""},
		{`"context":{"cwd":"` + strings.Repeat("x", 4097) + `"},"selectedModel":"` + strings.Repeat("x", 257) + `"`, "", ""},
	} {
		raw := `{"type":"session.start","data":{"sessionId":"s",` + tc.fields + `}}`
		got := n.Normalize(Record{Data: []byte(raw)}, time.Time{})[0]
		if got.Kind != "session.metadata" || got.SessionID != "s" || got.WorkingDirectory != tc.cwd || got.AgentContext.Model != tc.model {
			t.Fatalf("malformed optional fields corrupted context: %+v", got)
		}
		if data, err := json.Marshal(got); err != nil || bytes.Contains(data, []byte("SECRET")) {
			t.Fatalf("unselected metadata leaked: %s, %v", data, err)
		}
	}
}
