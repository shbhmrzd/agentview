package verify

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func TestCargoTestEvidenceMatchesCLI(t *testing.T) {
	const pass = "test result: ok. 1 passed; 0 failed; 0 ignored; 0 measured; 0 filtered out; finished in 0.00s"
	const empty = "test result: ok. 0 passed; 0 failed; 0 ignored"
	req := observe.Event{Agent: "codex", Kind: "tool.requested", ToolName: "exec_command",
		ContentCaptured: true, Content: `{"cmd":"cargo test --workspace"}`}
	for _, tc := range []struct {
		text, want string
	}{
		{"running 1 test\n" + pass + "\n\n   Doc-tests cart\nrunning 0 tests\n" + empty, OutcomePass},
		{strings.Replace(pass, "ok", "\x1b[32mok\x1b[0m", 1) + "\r\n", OutcomePass},
		{empty, OutcomeRanNoTests},
		{"Finished `test` profile", OutcomeNotResult},
		{pass + "\ntest result: FAILED. 0 passed; 1 failed; 0 ignored", OutcomeAmbiguous},
		{pass + "\nerror[E0308]: mismatched types", OutcomeAmbiguous},
		{pass + "\nerror: could not compile cart", OutcomeAmbiguous},
		{pass + "\nrunning 2 tests\n", OutcomeAmbiguous},
		{pass + "\ntest result: ok. 3 passed; 0 failed; ...", OutcomeAmbiguous},
		{pass + "\ntest checkout ... FAILED", OutcomeAmbiguous},
	} {
		raw, err := json.Marshal(map[string]any{"exit_code": 0, "output": tc.text})
		if err != nil {
			t.Fatal(err)
		}
		r := observe.Event{Agent: "codex", Kind: "tool.result", ToolName: req.ToolName,
			Call: &observe.CallEvidence{Status: "paired", Request: &req}, Outcome: &observe.Outcome{Status: "success"},
			ContentCaptured: true, Content: string(raw)}
		e := RecordedTestEvidence(&r)
		if e == nil || e.Runner != "Cargo" {
			t.Fatalf("lost evidence for %q", tc.text)
		}
		got := OutcomeNotResult
		switch {
		case e.Conflict || e.Failed > 0:
			got = OutcomeAmbiguous
		case e.OK > 0:
			got = OutcomePass
		case e.NoTests > 0:
			got = OutcomeRanNoTests
		}
		check := Check{Scope: Scope{Tool: "cargo test"}}
		applyCheckResult(&check, false, tc.text, false)
		if got != tc.want || check.Outcome != tc.want {
			t.Errorf("%q: dashboard %q, CLI %q, want %q", tc.text, got, check.Outcome, tc.want)
		}
	}
}

func TestCargoTestEvidenceBoundaries(t *testing.T) {
	req := observe.Event{Kind: "tool.requested", Agent: "claude", ToolName: "Bash", ContentCaptured: true}
	for _, cmd := range []string{"cargo check", "cargo clippy", "cargo test --no-run", "cargo test -- --list",
		"cargo test --unknown", "cargo test && true", "cargo test | cat", "cargo test $FILTER", "cargo test -p"} {
		req.Content = `{"command":"` + cmd + `"}`
		if RecordedTestEvidence(&req) != nil {
			t.Errorf("unexpected test evidence for %q", cmd)
		}
	}
	req.Content = `{"command":"cargo test","command":"cargo test --lib"}`
	if RecordedTestEvidence(&req) != nil {
		t.Fatal("duplicate command accepted")
	}
	req.Content = `{"command":"cargo test -p cart total -- --exact"}`
	if e := RecordedTestEvidence(&req); e == nil || e.Runner != "Cargo" || e.OK != 0 {
		t.Fatalf("unexpected request projection: %+v", e)
	}
	const pass = "test result: ok. 1 passed; 0 failed; 0 ignored"
	for _, change := range []func(*observe.Event){
		func(e *observe.Event) { e.ContentCaptured = false },
		func(e *observe.Event) { e.Inherited = true },
		func(e *observe.Event) { e.PartialRecord = true },
		func(e *observe.Event) { e.ContentClipped = true },
		func(e *observe.Event) { e.Call.Request.ContentClipped = true },
		func(e *observe.Event) { e.Call.Status = "ambiguous" },
		func(e *observe.Event) { e.Content += "\nOutput truncated" },
		func(e *observe.Event) { e.Content += "\n[Request interrupted by user]" },
		func(e *observe.Event) { e.Content += strings.Repeat(" ", 65536) },
	} {
		q := req
		r := observe.Event{Kind: "tool.result", Agent: req.Agent, ToolName: req.ToolName, ContentCaptured: true,
			Content: pass, Call: &observe.CallEvidence{Status: "paired", Request: &q}}
		change(&r)
		if RecordedTestEvidence(&r) != nil {
			t.Fatal("incomplete evidence accepted")
		}
	}
}
