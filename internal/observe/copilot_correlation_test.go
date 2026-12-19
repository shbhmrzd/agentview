package observe

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCopilotInterleavedFixture(t *testing.T) {
	for _, content := range []bool{false, true} {
		info, _ := LookupAdapter("copilot")
		reader, err := NewSourceReader(info, "../../testdata/copilot-interleaved.synthetic.jsonl", DefaultMaxRecordBytes)
		if err != nil {
			t.Fatal(err)
		}
		batch, err := reader.ReadBatch()
		if err != nil {
			t.Fatal(err)
		}
		n, _ := NewNormalizer("copilot", content)
		var events []Event
		for _, r := range batch.Records {
			events = append(events, n.Normalize(r, time.Time{})...)
		}
		n.Close()
		if len(events) != 16 {
			t.Fatalf("unexpected events: %d", len(events))
		}
		for i, e := range events {
			if e.SessionID != "copilot-interleaved" || e.SessionKey != events[0].SessionKey {
				t.Fatalf("participant was treated as a different session: %+v", e)
			}
			if e.NativeAgentID != "" && (e.WorkingDirectory != "" || e.AgentContext.Model != "") {
				t.Fatalf("child inherited root metadata: %+v", e)
			}
			if i == 10 || i == 14 {
				if !slices.Equal(e.PrecedingCalls, []string{"same"}) {
					t.Fatalf("missing result on %d: %+v", i, e)
				}
			} else if len(e.PrecedingCalls) > 0 {
				t.Fatalf("crossed participants on %d: %+v", i, e)
			}
		}
		for result, request := range map[int]int{8: 6, 12: 3} {
			e := events[result]
			if e.Call == nil || e.Call.Status != "paired" || e.Call.Request == nil || e.Call.Request.ID != events[request].ID ||
				e.Call.Request.NativeAgentID != e.NativeAgentID || e.ToolName != events[request].ToolName ||
				e.Call.DurationMS == nil || *e.Call.DurationMS != int64(result-request)*1000 {
				t.Fatalf("wrong call or interval: %+v", e.Call)
			}
		}
		if !events[8].Failed() || events[12].Failed() || events[5].Kind != "subagent.started" ||
			events[11].Kind != "subagent.completed" || events[11].Call != nil || events[11].ToolCallID != "same" {
			t.Fatal("child failure, lifecycle, and parent completion got conflated")
		}
		encoded, err := json.Marshal(events)
		if err != nil || bytes.Contains(encoded, []byte("OMITTED_")) || content != bytes.Contains(encoded, []byte("SYNTHETIC_")) {
			t.Fatal("unexpected content or metadata projection")
		}
	}
}

const (
	copilotStart      = `{"type":"session.start","data":{"sessionId":"session"}}`
	copilotRequest    = `{"type":"assistant.message","data":{"content":"","toolRequests":[{"toolCallId":"id","name":"view"}]}}`
	copilotExecution  = `{"type":"tool.execution_start","data":{"toolCallId":"id","toolName":"view","turnId":"1"}}`
	copilotCompletion = `{"type":"tool.execution_complete","data":{"toolCallId":"id","success":true}}`
	copilotReply      = `{"type":"assistant.message","data":{"content":"reply"}}`
)

func copilotSequence(t *testing.T) func(string) Event {
	t.Helper()
	n, _ := NewNormalizer("copilot", false)
	t.Cleanup(n.Close)
	var offset int64
	return func(raw string) Event {
		t.Helper()
		offset += int64(len(raw)) + 1
		events := n.Normalize(Record{Data: []byte(raw), Source: Source{Generation: 1, EndOffset: offset}}, time.Time{})
		if len(events) != 1 {
			t.Fatalf("unexpected block count: %d", len(events))
		}
		return events[0]
	}
}

func TestCopilotNoFollowupAcrossUncertainBoundaries(t *testing.T) {
	for name, boundary := range map[string]string{
		"new prompt":    `{"type":"user.message","data":{"content":"another"}}`,
		"turn end":      `{"type":"assistant.turn_end","data":{"turnId":"1"}}`,
		"turn start":    `{"type":"assistant.turn_start","data":{"turnId":"2"}}`,
		"checkpoint":    `{"type":"assistant.message","checkpoint":true,"data":{"content":"copy"}}`,
		"resume":        `{"type":"session.resume","data":{}}`,
		"start":         copilotStart,
		"other session": strings.Replace(copilotStart, `"session"`, `"different"`, 1),
		"gap":           `{"type":"unknown","data":{}}`,
		"malformed":     `{"type":"tool.execution_complete","data":{"success":true}}`,
	} {
		t.Run(name, func(t *testing.T) {
			apply := copilotSequence(t)
			apply(copilotStart)
			apply(copilotRequest)
			apply(boundary)
			if e := apply(copilotCompletion); e.Call == nil || e.Call.Request != nil || e.Call.DurationMS != nil {
				t.Fatalf("crossed boundary: %+v", e.Call)
			}
			if e := apply(copilotReply); len(e.PrecedingCalls) != 0 {
				t.Fatal("unpaired result became a follow-up")
			}
			apply = copilotSequence(t)
			apply(copilotStart)
			apply(copilotRequest)
			apply(copilotCompletion)
			for _, raw := range []string{boundary, copilotReply} {
				if e := apply(raw); len(e.PrecedingCalls) != 0 {
					t.Fatalf("follow-up crossed boundary: %+v", e)
				}
			}
		})
	}
}

func TestCopilotMalformedParticipantCannotStandInForRoot(t *testing.T) {
	for _, value := range []string{`null`, `""`, `" "`, `"child\n"`, `" child"`, `123`, `"a","agentId":"b"`, `"a\u0000b"`, `"` + strings.Repeat("x", 4097) + `"`} {
		apply := copilotSequence(t)
		apply(copilotStart)
		apply(copilotRequest)
		raw := `{"agentId":` + value + `,` + copilotCompletion[1:]
		if e := apply(raw); e.Kind != "record.invalid" || e.Call != nil || e.NativeAgentID != "" {
			t.Fatalf("invalid participant became a root result: %+v", e)
		}
		if e := apply(copilotCompletion); e.Call.Request != nil {
			t.Fatal("matched across invalid identity")
		}
	}
	apply := copilotSequence(t)
	apply(copilotStart)
	apply(copilotRequest)
	legacy := strings.Replace(copilotCompletion, `"success"`, `"parentToolCallId":"task","success"`, 1)
	if e := apply(legacy); e.Kind != "record.invalid" || e.EvidenceGap == "" {
		t.Fatalf("legacy parent reference treated as identity: %+v", e)
	}
}

func TestCopilotUnmatchedRepeatedAndContradictoryCalls(t *testing.T) {
	for name, sequence := range map[string][]string{
		"missing session":      {copilotRequest, copilotCompletion},
		"no request":           {copilotStart, copilotExecution, copilotCompletion},
		"reused":               {copilotStart, copilotRequest, copilotRequest, copilotCompletion},
		"duplicate completion": {copilotStart, copilotRequest, copilotCompletion, copilotCompletion},
		"replayed request":     {copilotStart, `{"checkpoint":true,` + copilotRequest[1:], copilotCompletion},
		"replayed result":      {copilotStart, copilotRequest, `{"checkpoint":true,` + copilotCompletion[1:]},
		"duplicate start":      {copilotStart, copilotRequest, copilotExecution, copilotExecution, copilotCompletion},
		"contradictory name":   {copilotStart, copilotRequest, strings.Replace(copilotExecution, "view", "edit", 1), copilotCompletion},
		"wrong turn":           {copilotStart, copilotRequest, copilotExecution, strings.Replace(copilotCompletion, `"success"`, `"turnId":"2","success"`, 1)},
		"invalid replacement":  {copilotStart, `{"type":"session.start","data":{}}`, copilotRequest, copilotCompletion},
		"resume mismatch":      {copilotStart, `{"type":"session.resume","data":{"sessionId":"other"}}`, copilotRequest, copilotCompletion},
	} {
		t.Run(name, func(t *testing.T) {
			apply := copilotSequence(t)
			var last Event
			for _, raw := range sequence {
				last = apply(raw)
			}
			if last.Call == nil || last.Call.Request != nil || last.Call.DurationMS != nil {
				t.Fatalf("unexpected match: %+v", last.Call)
			}
			if e := apply(copilotReply); len(e.PrecedingCalls) != 0 {
				t.Fatal("unverified result attached to answer")
			}
		})
	}
}

func TestCopilotParticipantBoundariesDoNotConsumeOtherResults(t *testing.T) {
	apply := copilotSequence(t)
	child := func(raw string) string { return `{"agentId":"child",` + raw[1:] }
	apply(copilotStart)
	apply(copilotRequest)
	apply(child(copilotRequest))
	apply(child(`{"type":"assistant.turn_end","data":{"turnId":"1"}}`))
	if e := apply(child(copilotCompletion)); e.Call.Request != nil {
		t.Fatal("matched across child turn end")
	}
	if e := apply(copilotCompletion); e.Call.Status != "paired" {
		t.Fatal("child boundary broke root request")
	}
	for _, raw := range []string{child(copilotReply), child(copilotReply)} {
		if len(apply(raw).PrecedingCalls) > 0 {
			t.Fatal("child consumed root result")
		}
	}
	if !slices.Equal(apply(copilotReply).PrecedingCalls, []string{"id"}) || len(apply(copilotReply).PrecedingCalls) > 0 {
		t.Fatal("expected one root follow-up")
	}
}

func TestCopilotSharedBudgetAndGenerationReset(t *testing.T) {
	budget := NewEvidenceBudget(1024 * 1024)
	n, _ := NewNormalizerWithOptions("copilot", NormalizerOptions{EvidenceBudget: budget})
	apply := func(generation int64, raw string) Event {
		return n.Normalize(Record{Source: Source{Generation: generation}, Data: []byte(raw)}, time.Time{})[0]
	}
	apply(1, copilotStart)
	for i := 0; i <= maxPendingCalls; i++ {
		header := fmt.Sprintf(`{"agentId":"participant-%d",`, i)
		apply(1, header+copilotRequest[1:])
		e := apply(1, header+copilotCompletion[1:])
		if e.Call.Status != "paired" || (i == maxPendingCalls) != (e.EvidenceGap != "") {
			t.Fatalf("shared retention failed: %+v", e)
		}
	}
	if len(n.calls.copilotResults) != maxPendingCalls || budget.Used() > budget.limit {
		t.Fatal("unbounded participant queues")
	}
	apply(2, copilotStart)
	if budget.Used() != 0 || len(apply(2, `{"agentId":"participant-0",`+copilotReply[1:]).PrecedingCalls) != 0 {
		t.Fatal("follow-ups survived generation replacement")
	}
	n.Close()
	if budget.Used() != 0 {
		t.Fatal("retained charges after closing")
	}
}

func TestCopilotResumeReusesNoOldEvidence(t *testing.T) {
	apply := copilotSequence(t)
	apply(copilotStart)
	apply(copilotRequest)
	apply(`{"type":"session.resume","data":{"context":{"cwd":"/new"}}}`)
	if e := apply(copilotRequest); e.Call.Status != "ambiguous" {
		t.Fatal("old identity forgotten")
	}
	if e := apply(copilotCompletion); e.Call.Request != nil {
		t.Fatal("resumed old ID was paired")
	}
	next := func(row string) string { return strings.Replace(row, `"id"`, `"next"`, 1) }
	apply(next(copilotRequest))
	failed := apply(`{"type":"subagent.failed","data":{"toolCallId":"next","agentName":"reviewer","agentDisplayName":"private","error":"private"}}`)
	encoded, _ := json.Marshal(failed)
	if failed.Kind != "subagent.failed" || !failed.Failed() || failed.Call != nil || bytes.Contains(encoded, []byte("private")) {
		t.Fatal("lifecycle error treated as a tool payload")
	}
	if e := apply(next(copilotCompletion)); e.Call.Status != "paired" || e.WorkingDirectory != "/new" {
		t.Fatal("new post-resume call lost")
	}
	if e := apply(copilotReply); !slices.Equal(e.PrecedingCalls, []string{"next"}) {
		t.Fatal("old results leaked across resume")
	}
}

func TestCopilotStartTurnConstrainsTheNextAnswer(t *testing.T) {
	apply := copilotSequence(t)
	apply(copilotStart)
	apply(copilotRequest)
	apply(copilotExecution)
	if e := apply(copilotCompletion); e.Call.Status != "paired" {
		t.Fatal("start was not corroborating evidence")
	}
	reply := strings.Replace(copilotReply, `"content"`, `"turnId":"2","content"`, 1)
	if e := apply(reply); len(e.PrecedingCalls) != 0 {
		t.Fatal("turn evidence discarded")
	}
}
