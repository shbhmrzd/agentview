package verify

import (
	"bytes"
	"strings"
	"testing"

	"github.com/shbhmrzd/agentview/internal/observe"
)

func TestScopeTransitionEvidence(t *testing.T) {
	pair := func(id, command string, off int64, failed bool, output string) []observe.Event {
		src := observe.Source{Path: "/test", Generation: 1, Offset: off, EndOffset: off + 1}
		c := observe.Event{Agent: "claude", SessionKey: "s", Kind: "tool.requested", ToolName: "Bash", ToolCallID: id, Source: src, Content: `{"command":"` + command + `"}`, ContentCaptured: true, WorkingDirectory: "/w"}
		src.Offset++
		src.EndOffset++
		r := observe.Event{Agent: "claude", SessionKey: "s", Kind: "tool.result", ToolName: "Bash", ToolCallID: id, Source: src, IsError: &failed, Content: output, ContentCaptured: true, Call: &observe.CallEvidence{Status: "paired", Request: &c}}
		return []observe.Event{c, r}
	}
	fail := pair("a", "go test ./...", 1, true, "FAIL")
	const pass = "ok  pkg  0.23s"
	for _, tc := range []struct {
		cmd  string
		want bool
	}{
		{"go test ./pkg", true}, {"go test ./... -run=TestOne", true}, {"go test ./... -skip=TestOne", true},
		{"go test -short ./...", true}, {"go test -short=false ./...", false}, {"go test -count=1 ./...", false},
		{"go test ./... -skip=.", false}, {"go test ./pkg -skip=.", false},
		{"go test ./...", false}, {"go test -tags=other ./...", false}, {"CI=1 go test ./pkg", false},
		{"go test ../other", false}, {"go build ./pkg", false}, {"go test ./pkg || true", false},
	} {
		focused := pair("b", tc.cmd, 5, false, pass)
		v := Analyze(append(fail, focused...))
		if (len(v.ScopeTransitions) == 1) != tc.want {
			t.Errorf("%s: %+v", tc.cmd, v.ScopeTransitions)
		}
	}
	empty := pair("empty", "go test ./... -run Missing", 5, false, pass+" [no tests to run]")
	if v := Analyze(append(fail, empty...)); len(v.ScopeTransitions) != 0 {
		t.Fatal("credited empty run")
	}
	subset := pair("b", "go test ./pkg", 5, false, pass)
	for _, tc := range []struct {
		out  string
		want bool
	}{{pass, true}, {"ok  pkg  (cached)", false}, {"? pkg [no test files]", false}} {
		broad := pair("c", "go test ./...", 8, false, tc.out)
		v := Analyze(append(append(fail, subset...), broad...))
		if len(v.ScopeTransitions) != 1 {
			t.Fatal(v.ScopeTransitions)
		}
		tr := v.ScopeTransitions[0]
		if tr.Failure.Offset != 2 || tr.FocusedPass.Offset != 6 || (tr.MatchingPass != nil) != tc.want {
			t.Fatal(tr)
		}
		var b bytes.Buffer
		if err := WriteText(&b, v); err != nil || !strings.Contains(b.String(), "Focused pass") {
			t.Fatal(err, b.String())
		}
	}
	uncached := pair("count", "go test -count=1 ./...", 9, false, pass)
	first := pair("start", "go test -count=1 ./...", 1, true, "FAIL")
	if v := Analyze(append(append(first, subset...), uncached...)); len(v.ScopeTransitions) != 1 || v.ScopeTransitions[0].MatchingPass == nil {
		t.Fatalf("count=1: %+v", v.ScopeTransitions)
	}
	interleaved := pair("f", "go test ./...", 1, true, "FAIL")
	interleaved[1].Source.Offset = 7
	if len(Analyze(append(interleaved, subset...)).ScopeTransitions) != 0 {
		t.Fatal("overlapping attempts")
	}
	for _, kind := range []string{"message.user", "context.compacted", "record.invalid"} {
		boundary := observe.Event{Kind: kind, Source: observe.Source{Generation: 1, Offset: 3}}
		if len(Analyze(append(append(fail, boundary), subset...)).ScopeTransitions) != 0 {
			t.Fatal(kind)
		}
	}
}
